package e2e

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestAddDirsCannotIncludeEvalSpanStorage(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.env["EVALSPAN_HOME"] = filepath.Join(s.dir, "refs/evalspan-home")
	s.env["PATH"] = s.dir + "/bin:/usr/bin:/bin"
	s.writeFile("bin/claude", `#!/bin/sh
case "$1" in
--version) echo '2.1.352 (Claude Code)' ;;
auth) echo '{"loggedIn":true,"authMethod":"claude.ai","subscriptionType":"pro","apiProvider":"firstParty"}' ;;
*) exit 2 ;;
esac
`, 0o700)
	s.writeHome(".claude/.credentials.json", `{}`)
	for _, dir := range []string{"home/.evalspan", "home/.evalspan-notes", "refs/evalspan-home", "refs/evalspan-home-other"} {
		s.writeFile(dir+"/batches/sample/note.txt", "Example note\n", 0o600)
	}
	s.writeFile("refs/evalspan-home/batches/locked/note.txt", "Unreadable note\n", 0o000)
	if err := os.Symlink("home/.evalspan/batches/sample", filepath.Join(s.dir, "alias")); err != nil {
		t.Fatal(err)
	}
	plan := s.writePlan("plan.json", claudePlan("geo.json", ""))
	setFolder := func(entry string) {
		s.writeSuite("geo.json", strings.Replace(oneCaseSuite, `"id": 7,`, `"id": 7, "add_dirs": ["`+entry+`"],`, 1))
	}
	for _, tc := range []struct{ entry, control string }{
		{"home/.evalspan", "home/.evalspan-notes"},
		{"refs/evalspan-home", "refs/evalspan-home-other"},
		{"refs", "refs/evalspan-home-other"},
		{"home/.evalspan/batches/sample", "home/.evalspan-notes/batches/sample"},
		{"refs/evalspan-home/batches/sample", "refs/evalspan-home-other/batches/sample"},
		{"alias", "home/.evalspan-notes/batches/sample"},
		{"refs/evalspan-home/batches/locked", "refs/evalspan-home-other/batches/sample"},
	} {
		t.Run(tc.entry, func(t *testing.T) {
			setFolder(tc.control)
			var preview struct {
				Cases    []struct{ AddDirs []string }
				Blockers []struct{ Field string }
			}
			decodeData(t, mustPreview(t, s, plan), &preview)
			if len(preview.Blockers) != 0 || len(preview.Cases) != 1 || !slices.Equal(preview.Cases[0].AddDirs, []string{tc.control}) {
				t.Fatalf("expected ordinary folder %q without blockers: %+v", tc.control, preview)
			}

			setFolder(tc.entry)
			for _, action := range []string{"preview", "run"} {
				env, res := s.runJSON(action, plan)
				expectError(t, env, res, 2, "plan_invalid")
				for _, want := range []string{"geo:7", "add_dirs", `"` + tc.entry + `"`, "EvalSpan's folder"} {
					if !strings.Contains(env.Error.Message, want) {
						t.Errorf("%s error %q does not name %q", action, env.Error.Message, want)
					}
				}
			}
		})
	}
}
