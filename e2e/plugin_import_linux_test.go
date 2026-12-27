package e2e

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestPluginEvalsManifestInvalidFilenameBytes(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.newReplayAdapter("replay", nil, "", 0).register("replay")
	writePluginCase(s, "evals/case.yaml", "filenames", "../plugin")
	s.writeFile("plugin/.claude-plugin/plugin.json", `{"skills":"./extra"}`, 0o600)
	s.writeFile("plugin/extra/alpha/SKILL.md", "No frontmatter.\n", 0o600)
	s.writeFile("plugin/agents/review.md", "No frontmatter.\n", 0o600)
	plan := s.writePlan("plan.json", pluginEvalsPlan("evals/case.yaml"))
	for _, rel := range []string{"plugin/extra/alpha", "plugin/agents/review.md"} {
		original := filepath.Join(s.dir, rel)
		invalid := filepath.Join(filepath.Dir(original), "\xff"+filepath.Base(original))
		if err := os.Rename(original, invalid); err != nil {
			t.Fatal(err)
		}
		env, res := s.runJSON("preview", plan)
		expectError(t, env, res, 2, "case_invalid")
		if err := os.Rename(invalid, original); err != nil {
			t.Fatal(err)
		}
		var p manifestPluginPreview
		decodeData(t, mustPreview(t, s, plan), &p)
		pl := p.Pairings[0].Plugins[0]
		if !slices.Equal(pl.LeftOutSkills, []string{"alpha"}) || !slices.Equal(pl.LeftOutAgents, []string{"review"}) {
			t.Fatalf("restored inventory = %+v", pl)
		}
	}
}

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
