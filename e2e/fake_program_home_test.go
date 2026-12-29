package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFakeProgramInsideEvalSpanFolderIsRefused(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newReplayAdapter("replay", answerEvents("Port Amsel"), "", 0)
	replay.register("replay")
	suite := s.writeSuite("evals/geo.json", oneCaseSuite)

	const script = "#!/bin/sh\necho fake-deploy\n"
	s.writeFile("fakes/deploy.sh", script, 0o700)
	s.writeFile("evalspan-home/fakes/deploy.sh", script, 0o700)
	s.writeFile("evalspan-home/fakes/locked.sh", script, 0o000)
	s.writeFile("evalspan-home-other/deploy.sh", script, 0o700)
	s.writeFile("home/.evalspan/fakes/deploy.sh", script, 0o700)
	s.writeFile("home/.evalspan-notes/deploy.sh", script, 0o700)
	if err := os.Symlink(filepath.Join(s.dir, "evalspan-home/fakes/deploy.sh"), filepath.Join(s.dir, "fakes/alias.sh")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("evalspan-home", filepath.Join(s.dir, "linked-home")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../home/.evalspan/fakes/deploy.sh", filepath.Join(s.dir, "fakes/default-alias.sh")); err != nil {
		t.Fatal(err)
	}

	preview := func(t *testing.T, name, program string) (envelope, commandOutput) {
		t.Helper()
		planPath := s.writePlan("plan-"+name+".json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "`+suite+`"}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1"}},
  "policy": {"fakes": [{"operation": "deploy release", "command": "span-deploy", "program": "`+program+`"}]}
}`)
		return s.runJSON("preview", planPath)
	}

	refused := []struct{ name, program string }{
		{"configured home", "evalspan-home/fakes/deploy.sh"},
		{"configured home through dot-dot", "fakes/../evalspan-home/fakes/deploy.sh"},
		{"file link into configured home", "fakes/alias.sh"},
		{"folder link to configured home", "linked-home/fakes/deploy.sh"},
		{"default home", "home/.evalspan/fakes/deploy.sh"},
		{"file link into default home", "fakes/default-alias.sh"},
		{"unreadable file in configured home", "evalspan-home/fakes/locked.sh"},
	}
	if _, err := os.Stat(filepath.Join(s.dir, "EVALSPAN-HOME")); err == nil {
		refused = append(refused, struct{ name, program string }{"case-folded configured home", "EVALSPAN-HOME/fakes/deploy.sh"})
	}
	for _, tc := range refused {
		t.Run("refused "+tc.name, func(t *testing.T) {
			env, res := preview(t, strings.ReplaceAll(tc.name, " ", "_"), tc.program)
			expectError(t, env, res, 2, "plan_invalid")
			if !strings.Contains(env.Error.Message, "EvalSpan's folder") || !strings.Contains(env.Error.Message, tc.program) {
				t.Errorf("message %q should name program %q and EvalSpan's folder", env.Error.Message, tc.program)
			}
		})
	}

	for _, tc := range []struct{ name, program string }{
		{"plan folder", "fakes/deploy.sh"},
		{"sibling sharing configured home prefix", "evalspan-home-other/deploy.sh"},
		{"sibling sharing default home prefix", "home/.evalspan-notes/deploy.sh"},
		{"dot-dot staying outside", "evalspan-home/../fakes/deploy.sh"},
	} {
		t.Run("allowed "+tc.name, func(t *testing.T) {
			env, res := preview(t, "ok_"+strings.ReplaceAll(tc.name, " ", "_"), tc.program)
			if res.exit != 0 || !env.OK {
				t.Fatalf("preview: exit %d\nstdout: %s\nstderr: %s", res.exit, res.stdout, res.stderr)
			}
			var data struct {
				Fakes []struct {
					Program string `json:"program"`
					SHA256  string `json:"sha256"`
				} `json:"fakes"`
			}
			decodeData(t, env, &data)
			if len(data.Fakes) != 1 || data.Fakes[0].Program != tc.program || len(data.Fakes[0].SHA256) != 64 {
				t.Errorf("fakes = %+v, want %q fingerprinted", data.Fakes, tc.program)
			}
		})
	}
}
