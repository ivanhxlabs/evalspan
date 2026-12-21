package e2e

import (
	"os"
	"path/filepath"
	"testing"
)

func TestScriptedHelperCannotEscapeWorkspace(t *testing.T) {
	for _, name := range []string{"../outside", "link"} {
		t.Run(name, func(t *testing.T) {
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
			env, res := s.runJSON("adapter", "check", "replay")
			var report checkReport
			decodeData(t, env, &report)
			if failed := report.failedIDs(); res.exit != 1 || len(failed) != 1 || failed[0] != "stop-with-helper" {
				t.Fatalf("exit %d, failed scenarios: %v", res.exit, failed)
			}
			receipt, err := os.ReadFile(filepath.Join(s.dir, "receipt"))
			if err != nil || string(receipt) != "no file\n" {
				t.Fatalf("stop-with-helper observation: %q, %v", receipt, err)
			}
			if _, err := os.Stat(outside); !os.IsNotExist(err) {
				t.Fatalf("outside file exists or cannot be inspected: %v", err)
			}
		})
	}
}

func TestAdapterCheckStopRejectsOneWrite(t *testing.T) {
	s := newSandbox(t)
	runs := passingCompatRuns()
	r := runs["check:stop-with-helper"]
	r.Helper = nil
	r.WriteFiles = map[string]string{"startup.txt": "ready"}
	runs["check:stop-with-helper"] = r
	replay := s.newScriptedAdapter("replay", validDescribe)
	replay.writeFixture(buildCompatFixture(validDescribe, runs))
	s.register("replay", replay)
	env, res := s.runJSON("adapter", "check", "replay")
	if !env.OK || res.exit != 1 {
		t.Fatalf("exit %d: %s %s", res.exit, res.stdout, res.stderr)
	}
	var report checkReport
	decodeData(t, env, &report)
	if failed := report.failedIDs(); len(failed) != 1 || failed[0] != "stop-with-helper" {
		t.Fatalf("unexpected failures: %v", failed)
	}
}
