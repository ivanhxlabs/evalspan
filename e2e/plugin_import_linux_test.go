package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPluginEvalsFilesystemIdentities(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.newReplayAdapter("replay", nil, "", 0).register("replay")
	s.writeFile("cases/valid/prompt.md", "Capital?", 0o600)
	s.writeFile("cases/valid/graders/answer.md", "---\ntype: regex\npattern: Amsel\n---\n", 0o600)
	plan := s.writePlan("plan.json", pluginEvalsPlan("cases"))
	mustPreview(t, s, plan)
	for _, rel := range []string{"cases/valid", "cases/valid/graders/answer.md"} {
		original := filepath.Join(s.dir, rel)
		invalid := filepath.Join(filepath.Dir(original), "\xff"+filepath.Base(original))
		if err := os.Rename(original, invalid); err != nil {
			t.Fatal(err)
		}
		env, out := s.runJSON("preview", plan)
		expectError(t, env, out, 2, "case_invalid")
		if !strings.Contains(env.Error.Message, "UTF-8") {
			t.Fatal(env.Error.Message)
		}
		if err := os.Rename(invalid, original); err != nil {
			t.Fatal(err)
		}
	}
}
