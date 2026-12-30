package e2e

import (
	"strings"
	"testing"
)

func TestRegexCreatedPathsRejectsNonUTF8Filenames(t *testing.T) {
	t.Parallel()
	const checks = `{"name":"absence","type":"regex","target":"files","pattern":"^draft$","flags":"m","match":"not_contains"}`
	for _, tc := range []struct {
		name    string
		mode    string
		outcome string
		created string
		exit    int
	}{
		{"non-utf8", "bad", "grader error", `null`, 3},
		{"utf8", "good", "passed", `["ok.txt"]`, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := newSandbox(t)
			replay := s.newReplayAdapter("replay", answerEvents("Port Amsel"), "", 0)
			wrapper := s.writeFile("adapter.sh", `#!/bin/sh
export GORACE=atexit_sleep_ms=0
if [ "$4" = describe ]; then exec "$1" --fixture "$2" describe; fi
req=$(cat)
ws=$(printf '%s' "$req" | sed -n 's/.*"workspace":"\([^"]*\)".*/\1/p')
test -d "$ws" || exit 2
if [ "$3" = bad ]; then
  printf 'a' > "$ws/$(printf '\200')"
  printf 'b' > "$ws/$(printf '\201')"
else
  printf 'ok' > "$ws/ok.txt"
fi
printf '%s\n' "$req" | exec "$1" --fixture "$2" run
`, 0o700)
			if env, res := s.runJSON("adapter", "register", "replay", wrapper, scriptedAdapterBin, replay.fixture, tc.mode); !env.OK || res.exit != 0 {
				t.Fatalf("register: %s %s", res.stdout, res.stderr)
			}
			s.writeSuite("evals/geo.json", suiteWith("", checks))
			plan := s.writePlan("plan.json", planFor("evals/geo.json", "replay"))
			r, res := runConfirmed(t, s, plan)
			if res.exit != tc.exit {
				t.Fatalf("run: exit %d, want %d\n%s%s", res.exit, tc.exit, res.stdout, res.stderr)
			}
			for _, result := range []runResult{r, s.showResult(r.Batch)} {
				tr := result.onlyTrial(t)
				if string(tr.Created) != tc.created {
					t.Fatalf("created = %s, want %s", tr.Created, tc.created)
				}
				if f := tr.Findings[0]; f.Outcome != tc.outcome {
					t.Fatalf("got %+v, want %s", f, tc.outcome)
				}
				if tc.created == `null` && !strings.Contains(tr.Problem, "UTF-8") {
					t.Fatalf("problem = %q, want UTF-8 mention", tr.Problem)
				}
			}
		})
	}
}
