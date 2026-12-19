package e2e

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestAnUnusableTemporaryFolderIsNotAnInvalidPlan(t *testing.T) {
	t.Parallel()
	s, replay, planPath := workspaceSetup(t)
	s.writeSuite("evals/geo.json", suiteWith(`"files": ["fixtures/notes.txt", "other.txt"],`, ""))
	s.writePlan("plan.json", planFor("evals/geo.json", "replay"))
	missing := filepath.Join(s.dir, "missing")
	s.env["TMPDIR"] = missing
	env, res := s.runJSON("preview", planPath)
	expectError(t, env, res, 6, "temporary_folder_unusable")
	if !strings.Contains(env.Error.Message, missing) || replay.runs() != 0 {
		t.Errorf("message %q, runs %d", env.Error.Message, replay.runs())
	}
	s.env["TMPDIR"] = s.dir
	mustPreview(t, s, planPath)
}
