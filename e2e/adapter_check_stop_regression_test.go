package e2e

import (
	"os"
	"path/filepath"
	"testing"
)

func TestScriptedHelperCannotEscapeWorkspace(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"../outside", "link", "helper.log"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newSandbox(t)
			outside := filepath.Join(s.dir, "outside")
			runs := passingCompatRuns()
			r := runs["check:stop-with-helper"]
			r.Helper["file"] = name
			if name == "link" {
				r.WriteFiles = map[string]string{"link:link": outside}
			}
			runs[r.Case] = r
			fixture := s.writeFile("fixture.json", buildCompatFixture(validDescribe, runs), 0o600)
			wrapper := s.writeFile("observe", `#!/bin/sh
export GORACE=atexit_sleep_ms=0
if [ "$4" = describe ]; then exec "$1" --fixture "$2" describe; fi
req=$(cat)
case "$req" in
*'"check:stop-with-helper"'*)
  ws=$(printf '%s' "$req" | sed -n 's/.*"workspace":"\([^"]*\)".*/\1/p')
  test -d "$ws" || exit 2
  trap ':' TERM
  "$1" --fixture "$2" run <<EOF
$req
EOF
  status=$?
  if [ -e "$ws/../outside" ] || [ -e "$3/outside" ]; then
    echo escaped
  elif [ -s "$ws/helper.log" ]; then
    echo written
  else
    echo 'no file'
  fi > "$3/receipt"
  exit "$status" ;;
*) printf '%s\n' "$req" | exec "$1" --fixture "$2" run ;;
esac
`, 0o700)
			if env, res := s.runJSON("adapter", "register", "replay", wrapper, scriptedAdapterBin, fixture, s.dir); !env.OK || res.exit != 0 {
				t.Fatalf("register: %s %s", res.stdout, res.stderr)
			}
			want := "no file\n"
			if name == "helper.log" {
				expectScriptedCheckPass(t, s, "replay")
				want = "written\n"
			} else {
				expectOnlyStopFailure(t, s)
			}
			receipt, err := os.ReadFile(filepath.Join(s.dir, "receipt"))
			if err != nil || string(receipt) != want {
				t.Fatalf("stop-with-helper observation: %q, %v", receipt, err)
			}
			if _, err := os.Stat(outside); !os.IsNotExist(err) {
				t.Fatalf("outside file exists or cannot be inspected: %v", err)
			}
		})
	}
}

func TestAdapterCheckStopRejectsOneWrite(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	runs := passingCompatRuns()
	r := runs["check:stop-with-helper"]
	r.Helper = nil
	r.WriteFiles = map[string]string{"startup.txt": "ready"}
	runs["check:stop-with-helper"] = r
	replay := s.newScriptedAdapter("replay", validDescribe)
	replay.writeFixture(buildCompatFixture(validDescribe, runs))
	s.register("replay", replay)
	expectOnlyStopFailure(t, s)
	replay.writeFixture(buildCompatFixture(validDescribe, passingCompatRuns()))
	expectScriptedCheckPass(t, s, "replay")
}

func TestAdapterCheckStopRejectsExitedHelper(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		pre  string
		post string
	}{
		{name: "exits-after-three"},
		{name: "zero-byte-before-writes", pre: ": > helper.log"},
		{name: "delayed-exit", post: "sleep 0.03 4>&-"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := newSandbox(t)
			fixture := s.writeFile("fixture.json", buildCompatFixture(validDescribe, passingCompatRuns()), 0o600)
			wrapper := s.writeFile("finite-helper", `#!/bin/sh
if [ "$4" = describe ]; then exec "$1" --fixture "$2" describe; fi
req=$(cat)
case "$req" in
*'"check:stop-with-helper"'*)
  ws=$(printf '%s' "$req" | sed -n 's/.*"workspace":"\([^"]*\)".*/\1/p')
  test -d "$ws" || exit 2
  trap 'exit 0' TERM
  echo '`+evStart+`'
  (
    cd "$ws" || exit 2
    exec 4>helper.live
    `+tc.pre+`
    i=0
    while [ "$i" -lt 3 ] || [ -f "$3.continue" ]; do
      sleep 0.075 4>&-
      echo tick >> helper.log
      printf . >&4
      i=$((i+1))
    done
    cp "$ws/helper.log" "$3.tmp" && mv "$3.tmp" "$3"
    `+tc.post+`
  ) || exit 2
  while :; do sleep 0.1; done ;;
*) printf '%s\n' "$req" | exec "$1" --fixture "$2" run ;;
esac
`, 0o700)
			log := filepath.Join(s.dir, "finished")
			if env, res := s.runJSON("adapter", "register", "replay", wrapper, scriptedAdapterBin, fixture, log); !env.OK || res.exit != 0 {
				t.Fatalf("register: %s %s", res.stdout, res.stderr)
			}
			expectOnlyStopFailure(t, s)
			if data, err := os.ReadFile(log); err != nil || string(data) != "tick\ntick\ntick\n" {
				t.Fatalf("finished helper: %q, %v", data, err)
			}
			s.writeFile("finished.continue", "", 0o600)
			expectScriptedCheckPass(t, s, "replay")
		})
	}
}

func expectOnlyStopFailure(t *testing.T, s *sandbox) {
	t.Helper()
	env, res := s.runJSON("adapter", "check", "replay")
	if !env.OK || res.exit != 1 {
		t.Fatalf("exit %d: %s %s", res.exit, res.stdout, res.stderr)
	}
	var report checkReport
	decodeData(t, env, &report)
	if failed := report.failedIDs(); report.Passed || len(failed) != 1 || failed[0] != "stop-with-helper" || report.Counts.Passed != 22 || report.Counts.NotRequired != 1 {
		t.Fatalf("counts %+v, unexpected failures: %v", report.Counts, failed)
	}
}
