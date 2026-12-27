package e2e

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type manifestPluginPreview struct {
	Pairings []struct {
		Plugins []struct {
			Entry          string   `json:"entry"`
			Name           string   `json:"name"`
			IncludedSkills []string `json:"includedSkills"`
			LeftOutSkills  []string `json:"leftOutSkills"`
			LeftOutAgents  []string `json:"leftOutAgents"`
			Loaded         bool     `json:"loaded"`
		} `json:"plugins"`
	} `json:"pairings"`
	Blockers []struct {
		Case   string `json:"case"`
		Target string `json:"target"`
		Field  string `json:"field"`
	} `json:"blockers"`
}

func TestPluginEvalsManifestCustomSkillsDiscovery(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeFile("plugins/custom/.claude-plugin/plugin.json", `{"name":"custom-plugin","skills":"./extra-skills/"}`, 0o600)
	s.writeFile("plugins/custom/hooks/hooks.json", `{"marker":"CUSTOM_HOOK_MARKER"}`, 0o600)
	s.writeFile("plugins/custom/skills/alpha/SKILL.md", "---\nname: alpha\ndescription: Default alpha\n---\nAlpha body.\n", 0o600)
	s.writeFile("plugins/custom/extra-skills/beta/SKILL.md", "Beta body without frontmatter name.\n", 0o600)
	s.writeFile("plugins/custom/direct-skill/SKILL.md", "---\nname: direct-one\ndescription: Direct skill\n---\nDirect body.\n", 0o600)
	s.writeFile("plugins/custom/direct-skill/nested/SKILL.md", "---\nname: nested-hidden\ndescription: Nested skill\n---\nNested body.\n", 0o600)
	if err := os.MkdirAll(filepath.Join(s.dir, "plugins/custom/empty-skills"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("skills/alpha", filepath.Join(s.dir, "plugins/custom/alias-alpha")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../skills/alpha", filepath.Join(s.dir, "plugins/custom/extra-skills/link-alpha")); err != nil {
		t.Fatal(err)
	}
	s.writeFile("evals/custom/case.yaml", `schema_version: "1.1"
name: custom-skills-case
runs: 1
plugins:
  - ../../plugins/custom
execution:
  prompt: Answer Veloria.
graders:
  - name: names-capital
    type: regex
    pattern: Port Amsel
`, 0o600)

	recordedPath := filepath.Join(s.dir, "recorded-custom-skills.json")
	replay := s.newReplayAdapter("replay", nil, "", 0)
	replay.setRunWith(answerEvents("Port Amsel"), map[string]any{
		"harnessOutput":  "ok",
		"recordSkillsTo": recordedPath,
	})
	replay.register("replay")

	makePlan := func(name, skillsJSON string) string {
		return s.writePlan(name, `{
  "version": 1,
  "suites": {"pe": {"format": "plugin-evals", "file": "evals/custom/case.yaml"}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1", "turnLimit": "use-time-limit"`+skillsJSON+`}}
}`)
	}

	noSkillsPlan := makePlan("string-manifest.json", "")
	var pStr manifestPluginPreview
	decodeData(t, mustPreview(t, s, noSkillsPlan), &pStr)
	if len(pStr.Blockers) != 1 || len(pStr.Pairings) != 1 || len(pStr.Pairings[0].Plugins) != 1 {
		t.Fatalf("string manifest preview = %+v", pStr)
	}
	pl := pStr.Pairings[0].Plugins[0]
	if pl.Name != "custom-plugin" || pl.Loaded || !slices.Equal(pl.LeftOutSkills, []string{"alpha", "beta"}) {
		t.Fatalf("string manifest plugin = %+v", pl)
	}

	s.writeFile("plugins/custom/.claude-plugin/plugin.json", `{"name":"custom-plugin","skills":["./extra-skills/","./direct-skill","./empty-skills","./skills/","./alias-alpha"]}`, 0o600)
	var pArr manifestPluginPreview
	decodeData(t, mustPreview(t, s, noSkillsPlan), &pArr)
	pl = pArr.Pairings[0].Plugins[0]
	if !slices.Equal(pl.LeftOutSkills, []string{"alpha", "beta", "direct-one"}) {
		t.Fatalf("array manifest deduplicated skills = %+v, want [alpha beta direct-one]", pl.LeftOutSkills)
	}
	plain := s.run("preview", noSkillsPlan)
	if plain.exit != 0 || !strings.Contains(plain.stdout, "left-out skills: alpha, beta, direct-one") {
		t.Fatalf("plain preview = exit %d:\n%s", plain.exit, plain.stdout)
	}

	if env, res := s.runJSON("preview", noSkillsPlan, "--skill", "beta"); res.exit != 0 || !env.OK {
		t.Fatalf("--skill beta failed: %+v", res)
	}
	envNested, resNested := s.runJSON("preview", noSkillsPlan, "--skill", "nested-hidden")
	expectError(t, envNested, resNested, 2, "selection_empty")

	nestedPlan := makePlan("nested.json", `, "skills": {"nested": {"path": "plugins/custom/direct-skill/nested"}}`)
	var pNested manifestPluginPreview
	decodeData(t, mustPreview(t, s, nestedPlan), &pNested)
	if len(pNested.Blockers) != 1 || pNested.Blockers[0].Field != "plugins" || len(pNested.Pairings[0].Plugins[0].IncludedSkills) != 0 {
		t.Fatalf("nested skill inside direct skill folder must not satisfy blocker: %+v", pNested)
	}
	if ran := s.runAnswering("y\n", "--json", "1", "run", nestedPlan); ran.exit != 5 || replay.runs() != 0 {
		t.Fatalf("nested skill run: exit %d, runs %d", ran.exit, replay.runs())
	}

	directPlan := makePlan("direct.json", `, "skills": {"direct-one": {"path": "plugins/custom/direct-skill", "files": []}}`)
	var pDirect manifestPluginPreview
	decodeData(t, mustPreview(t, s, directPlan), &pDirect)
	if len(pDirect.Blockers) != 0 {
		t.Fatalf("direct skill should unblock: %+v", pDirect.Blockers)
	}
	pl = pDirect.Pairings[0].Plugins[0]
	if !slices.Equal(pl.IncludedSkills, []string{"direct-one"}) || !slices.Equal(pl.LeftOutSkills, []string{"alpha", "beta"}) || pl.Loaded {
		t.Fatalf("direct skill plugin = %+v", pl)
	}
	if ran := s.runAnswering("y\n", "--json", "1", "run", directPlan); ran.exit != 0 || replay.runs() != 1 {
		t.Fatalf("direct skill run: exit %d, runs %d\n%s%s", ran.exit, replay.runs(), ran.stdout, ran.stderr)
	}
	got := readRecordedSkills(t, recordedPath)
	if len(got) != 1 || got[0].Name != "direct-one" || len(got[0].Files) != 1 {
		t.Fatalf("staged skills = %+v", got)
	}
	if !strings.Contains(got[0].Files["SKILL.md"], "Direct body.") || strings.Contains(got[0].Files["SKILL.md"], "Nested") || strings.Contains(got[0].Files["SKILL.md"], "CUSTOM_HOOK_MARKER") {
		t.Fatalf("unexpected staged SKILL.md = %q", got[0].Files["SKILL.md"])
	}

	s.writeFile("plugins/rootdot/.claude-plugin/plugin.json", `{"name":"dot-plugin","skills":"."}`, 0o600)
	s.writeFile("plugins/rootdot/SKILL.md", "Root dot skill without frontmatter.\n", 0o600)
	s.writeFile("plugins/rootdot/sub/SKILL.md", "---\nname: sub-hidden\n---\nHidden.\n", 0o600)
	s.writeFile("evals/rootdot/case.yaml", `schema_version: "1.1"
name: rootdot-case
runs: 1
plugins:
  - ../../plugins/rootdot
execution:
  prompt: Answer Veloria.
graders:
  - name: names-capital
    type: regex
    pattern: Port Amsel
`, 0o600)
	dotPlan := s.writePlan("rootdot.json", `{
  "version": 1,
  "suites": {"pe": {"format": "plugin-evals", "file": "evals/rootdot/case.yaml"}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1", "turnLimit": "use-time-limit", "skills": {"dot": {"path": "plugins/rootdot", "files": []}}}}
}`)
	for _, dotDecl := range []string{`"."`, `"./"`, `["."]`, `["./"]`} {
		s.writeFile("plugins/rootdot/.claude-plugin/plugin.json", `{"name":"dot-plugin","skills":`+dotDecl+`}`, 0o600)
		var pDot manifestPluginPreview
		decodeData(t, mustPreview(t, s, dotPlan), &pDot)
		if len(pDot.Blockers) != 0 {
			t.Fatalf("skills=%s blockers = %+v", dotDecl, pDot.Blockers)
		}
		plDot := pDot.Pairings[0].Plugins[0]
		if !slices.Equal(plDot.IncludedSkills, []string{"dot-plugin"}) || len(plDot.LeftOutSkills) != 0 {
			t.Fatalf("skills=%s plugin = %+v", dotDecl, plDot)
		}
	}

	if err := os.Remove(filepath.Join(s.dir, "plugins/rootdot/SKILL.md")); err != nil {
		t.Fatal(err)
	}
	s.writeFile("plugins/rootdot/.claude-plugin/plugin.json", `{"name":"dot-plugin","skills":"."}`, 0o600)
	dotChildPlan := s.writePlan("rootdot-child.json", `{
  "version": 1,
  "suites": {"pe": {"format": "plugin-evals", "file": "evals/rootdot/case.yaml"}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1", "turnLimit": "use-time-limit"}}
}`)
	var pDotChild manifestPluginPreview
	decodeData(t, mustPreview(t, s, dotChildPlan), &pDotChild)
	if !slices.Equal(pDotChild.Pairings[0].Plugins[0].LeftOutSkills, []string{"sub-hidden"}) {
		t.Fatalf("skills='.' without root SKILL.md should scan direct children: %+v", pDotChild.Pairings[0].Plugins[0])
	}
}

func TestPluginEvalsRootSkillFallback(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeFile("plugins/solo/.claude-plugin/plugin.json", `{"name":"solo-plugin"}`, 0o600)
	s.writeFile("plugins/solo/SKILL.md", "Solo root skill without frontmatter.\n", 0o600)
	s.writeFile("plugins/solo/nested/SKILL.md", "---\nname: nested-skip\n---\nNested.\n", 0o600)
	s.writeFile("plugins/bare/SKILL.md", "Bare root skill without manifest.\n", 0o600)
	s.writeFile("evals/solo/case.yaml", `schema_version: "1.1"
name: solo-case
runs: 1
plugins:
  - ../../plugins/solo
execution:
  prompt: Answer Veloria.
graders:
  - name: names-capital
    type: regex
    pattern: Port Amsel
`, 0o600)
	s.writeFile("evals/bare/case.yaml", `schema_version: "1.1"
name: bare-case
runs: 1
plugins:
  - ../../plugins/bare
execution:
  prompt: Answer Veloria.
graders:
  - name: names-capital
    type: regex
    pattern: Port Amsel
`, 0o600)

	recordedPath := filepath.Join(s.dir, "recorded-root-skill.json")
	replay := s.newReplayAdapter("replay", nil, "", 0)
	replay.setRunWith(answerEvents("Port Amsel"), map[string]any{
		"harnessOutput":  "ok",
		"recordSkillsTo": recordedPath,
	})
	replay.register("replay")

	soloPlan := s.writePlan("solo.json", `{
  "version": 1,
  "suites": {"pe": {"format": "plugin-evals", "file": "evals/solo/case.yaml"}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1", "turnLimit": "use-time-limit", "skills": {"solo": {"path": "plugins/solo", "files": []}}}}
}`)
	var pSolo manifestPluginPreview
	decodeData(t, mustPreview(t, s, soloPlan), &pSolo)
	if len(pSolo.Blockers) != 0 {
		t.Fatalf("root SKILL.md fallback blockers = %+v", pSolo.Blockers)
	}
	pl := pSolo.Pairings[0].Plugins[0]
	if !slices.Equal(pl.IncludedSkills, []string{"solo-plugin"}) || len(pl.LeftOutSkills) != 0 || pl.Loaded {
		t.Fatalf("solo plugin preview = %+v", pl)
	}
	if ran := s.runAnswering("y\n", "--json", "1", "run", soloPlan); ran.exit != 0 || replay.runs() != 1 {
		t.Fatalf("solo run: exit %d, runs %d\n%s%s", ran.exit, replay.runs(), ran.stdout, ran.stderr)
	}
	got := readRecordedSkills(t, recordedPath)
	if len(got) != 1 || len(got[0].Files) != 1 || !strings.Contains(got[0].Files["SKILL.md"], "Solo root skill") {
		t.Fatalf("solo staged skills = %+v", got)
	}

	barePlan := s.writePlan("bare.json", `{
  "version": 1,
  "suites": {"pe": {"format": "plugin-evals", "file": "evals/bare/case.yaml"}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1", "turnLimit": "use-time-limit"}}
}`)
	var pBare manifestPluginPreview
	decodeData(t, mustPreview(t, s, barePlan), &pBare)
	if !slices.Equal(pBare.Pairings[0].Plugins[0].LeftOutSkills, []string{"bare"}) {
		t.Fatalf("bare plugin root skill fallback = %+v", pBare.Pairings[0].Plugins[0])
	}

	s.writeFile("plugins/solo/.claude-plugin/plugin.json", `{"name":"solo-plugin","skills":[]}`, 0o600)
	var pEmpty manifestPluginPreview
	decodeData(t, mustPreview(t, s, soloPlan), &pEmpty)
	pl = pEmpty.Pairings[0].Plugins[0]
	if len(pEmpty.Blockers) != 1 || len(pl.IncludedSkills) != 0 || len(pl.LeftOutSkills) != 0 {
		t.Fatalf("skills: [] must not auto-discover root SKILL.md: %+v", pEmpty)
	}
	if ran := s.runAnswering("y\n", "--json", "1", "run", soloPlan); ran.exit != 5 || replay.runs() != 1 {
		t.Fatalf("skills: [] control run: exit %d, runs %d", ran.exit, replay.runs())
	}

	s.writeFile("plugins/solo/.claude-plugin/plugin.json", `{"name":"solo-plugin"}`, 0o600)
	if err := os.MkdirAll(filepath.Join(s.dir, "plugins/solo/skills"), 0o700); err != nil {
		t.Fatal(err)
	}
	var pWithSkillsDir manifestPluginPreview
	decodeData(t, mustPreview(t, s, soloPlan), &pWithSkillsDir)
	pl = pWithSkillsDir.Pairings[0].Plugins[0]
	if len(pWithSkillsDir.Blockers) != 1 || len(pl.IncludedSkills) != 0 || len(pl.LeftOutSkills) != 0 {
		t.Fatalf("present default skills/ folder must suppress root SKILL.md fallback: %+v", pWithSkillsDir)
	}
}

func TestPluginEvalsManifestCustomAgentsDiscovery(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeFile("plugins/agents/.claude-plugin/plugin.json", `{"name":"agents-plugin"}`, 0o600)
	s.writeFile("plugins/agents/skills/alpha/SKILL.md", "---\nname: alpha\n---\nAlpha.\n", 0o600)
	s.writeFile("plugins/agents/agents/default-only.md", "---\nname: default-only\n---\nDefault.\n", 0o600)
	s.writeFile("plugins/agents/custom-agents/reviewer.md", "---\nname: custom-reviewer\n---\nReview.\n", 0o600)
	s.writeFile("plugins/agents/custom-agents/fallback.md", "No frontmatter name.\n", 0o600)
	s.writeFile("plugins/agents/custom-agents/dup.md", "---\nname: custom-reviewer\n---\nDuplicate name.\n", 0o600)
	s.writeFile("evals/agents/case.yaml", `schema_version: "1.1"
name: custom-agents-case
runs: 1
plugins:
  - ../../plugins/agents
execution:
  prompt: Answer Veloria.
graders:
  - name: names-capital
    type: regex
    pattern: Port Amsel
`, 0o600)

	replay := s.newReplayAdapter("replay", nil, "", 0)
	replay.register("replay")
	planPath := s.writePlan("agents.json", `{
  "version": 1,
  "suites": {"pe": {"format": "plugin-evals", "file": "evals/agents/case.yaml"}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1", "turnLimit": "use-time-limit"}}
}`)

	var pDefault manifestPluginPreview
	decodeData(t, mustPreview(t, s, planPath), &pDefault)
	if !slices.Equal(pDefault.Pairings[0].Plugins[0].LeftOutAgents, []string{"default-only"}) {
		t.Fatalf("default agents = %+v", pDefault.Pairings[0].Plugins[0].LeftOutAgents)
	}

	s.writeFile("plugins/agents/.claude-plugin/plugin.json", `{"name":"agents-plugin","agents":"./custom-agents/reviewer.md"}`, 0o600)
	var pStr manifestPluginPreview
	decodeData(t, mustPreview(t, s, planPath), &pStr)
	if !slices.Equal(pStr.Pairings[0].Plugins[0].LeftOutAgents, []string{"custom-reviewer"}) {
		t.Fatalf("string agents = %+v, want [custom-reviewer]", pStr.Pairings[0].Plugins[0].LeftOutAgents)
	}

	s.writeFile("plugins/agents/.claude-plugin/plugin.json", `{"name":"agents-plugin","agents":["./custom-agents/reviewer.md","./custom-agents/fallback.md","./custom-agents/dup.md"]}`, 0o600)
	var pArr manifestPluginPreview
	decodeData(t, mustPreview(t, s, planPath), &pArr)
	if !slices.Equal(pArr.Pairings[0].Plugins[0].LeftOutAgents, []string{"custom-reviewer", "fallback"}) {
		t.Fatalf("array agents = %+v, want [custom-reviewer fallback]", pArr.Pairings[0].Plugins[0].LeftOutAgents)
	}
	plain := s.run("preview", planPath)
	if plain.exit != 0 || !strings.Contains(plain.stdout, "left-out agents: custom-reviewer, fallback") {
		t.Fatalf("plain preview = exit %d:\n%s", plain.exit, plain.stdout)
	}

	s.writeFile("plugins/agents/.claude-plugin/plugin.json", `{"name":"agents-plugin","agents":[]}`, 0o600)
	var pEmpty manifestPluginPreview
	decodeData(t, mustPreview(t, s, planPath), &pEmpty)
	if len(pEmpty.Pairings[0].Plugins[0].LeftOutAgents) != 0 {
		t.Fatalf("empty agents must replace default agents/: %+v", pEmpty.Pairings[0].Plugins[0].LeftOutAgents)
	}
}

func TestPluginEvalsManifestInvalidPaths(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeFile("outside/escape-skill/SKILL.md", "---\nname: escaped\n---\nOutside.\n", 0o600)
	s.writeFile("outside/escape-agent.md", "---\nname: escaped-agent\n---\nOutside.\n", 0o600)
	s.writeFile("plugins/strict/extra/good/SKILL.md", "---\nname: good\n---\nGood.\n", 0o600)
	s.writeFile("plugins/strict/bad-fm/SKILL.md", "---\nname: [broken\n---\nBroken.\n", 0o600)
	s.writeFile("plugins/strict/README.md", "Regular file.\n", 0o600)
	s.writeFile("plugins/strict/custom/good.md", "---\nname: good-agent\n---\nGood.\n", 0o600)
	s.writeFile("plugins/strict/custom/.md", "Blank stem without frontmatter.\n", 0o600)
	s.writeFile("plugins/strict/custom/named/.md", "---\nname: dot-named\n---\nNamed dot md.\n", 0o600)
	s.writeFile("plugins/strict/custom/bad-fm.md", "---\nname: [broken\n---\nBroken.\n", 0o600)
	s.writeFile("plugins/strict/custom/note.txt", "Not markdown.\n", 0o600)
	if err := os.MkdirAll(filepath.Join(s.dir, "plugins/strict/custom/dir.md"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(s.dir, "plugins/strict/with-escape-child"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../../outside/escape-skill", filepath.Join(s.dir, "plugins/strict/with-escape-child/out")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../outside/escape-skill", filepath.Join(s.dir, "plugins/strict/escape-skill-link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../outside/escape-agent.md", filepath.Join(s.dir, "plugins/strict/escape-agent-link.md")); err != nil {
		t.Fatal(err)
	}
	authPath := s.writeHome(".codex/auth.json", `{"tokens":{"access_token":"invented-token"}}`)
	if err := os.MkdirAll(filepath.Join(s.dir, "plugins/strict/signin-skill"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(authPath, filepath.Join(s.dir, "plugins/strict/signin-skill/SKILL.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(authPath, filepath.Join(s.dir, "plugins/strict/custom/signin-agent.md")); err != nil {
		t.Fatal(err)
	}

	s.writeFile("evals/strict/case.yaml", `schema_version: "1.1"
name: strict-manifest-case
runs: 1
plugins:
  - ../../plugins/strict
execution:
  prompt: Answer Veloria.
graders:
  - name: names-capital
    type: regex
    pattern: Port Amsel
`, 0o600)
	replay := s.newReplayAdapter("replay", nil, "", 0)
	replay.register("replay")
	planPath := s.writePlan("strict.json", `{
  "version": 1,
  "suites": {"pe": {"format": "plugin-evals", "file": "evals/strict/case.yaml"}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1", "turnLimit": "use-time-limit"}}
}`)

	cases := []struct {
		name        string
		manifest    string
		wantMention string
	}{
		{"missing skills path", `{"skills":"./does-not-exist"}`, "./does-not-exist"},
		{"missing agents path", `{"agents":"./custom/missing.md"}`, "./custom/missing.md"},
		{"skills missing ./ prefix", `{"skills":"extra"}`, "extra"},
		{"skills absolute path", `{"skills":"/tmp"}`, "/tmp"},
		{"agents missing ./ prefix", `{"agents":"custom/good.md"}`, "custom/good.md"},
		{"agents dot", `{"agents":"."}`, `"."`},
		{"agents dot slash", `{"agents":"./"}`, `"./"`},
		{"skills parent traversal", `{"skills":"./../outside"}`, "./../outside"},
		{"skills inner parent traversal", `{"skills":"./extra/../extra"}`, "./extra/../extra"},
		{"agents parent traversal", `{"agents":"./../outside/escape-agent.md"}`, "./../outside/escape-agent.md"},
		{"skills double slash", `{"skills":"./extra//good"}`, "./extra//good"},
		{"skills inner dot", `{"skills":"./extra/./good"}`, "./extra/./good"},
		{"skills double trailing slash", `{"skills":"./extra//"}`, "./extra//"},
		{"skills leading double slash", `{"skills":".//extra"}`, ".//extra"},
		{"skills dot-slash-dot", `{"skills":"./."}`, "./."},
		{"skills dot-slash-dot-slash", `{"skills":"././"}`, "././"},
		{"agents double slash", `{"agents":"./custom//good.md"}`, "./custom//good.md"},
		{"agents inner dot", `{"agents":"./custom/./good.md"}`, "./custom/./good.md"},
		{"skills backslash", `{"skills":"./extra\\good"}`, ""},
		{"agents backslash", `{"agents":"./custom\\good.md"}`, ""},
		{"skills NUL byte", `{"skills":"./extra\u0000"}`, ""},
		{"agents NUL byte", `{"agents":"./custom/good\u0000.md"}`, ""},
		{"skills escaping symlink", `{"skills":"./escape-skill-link"}`, "./escape-skill-link"},
		{"skills child escaping symlink", `{"skills":"./with-escape-child"}`, ""},
		{"agents escaping symlink", `{"agents":"./escape-agent-link.md"}`, "./escape-agent-link.md"},
		{"skills null", `{"skills":null}`, ""},
		{"skills number", `{"skills":123}`, ""},
		{"skills bool", `{"skills":true}`, ""},
		{"skills object", `{"skills":{}}`, ""},
		{"skills array with null", `{"skills":[null]}`, ""},
		{"skills array with number", `{"skills":[123]}`, ""},
		{"agents null", `{"agents":null}`, ""},
		{"agents number", `{"agents":42}`, ""},
		{"agents array with null", `{"agents":[null]}`, ""},
		{"skills empty string", `{"skills":""}`, ""},
		{"skills array empty string", `{"skills":[""]}`, ""},
		{"agents empty string", `{"agents":""}`, ""},
		{"agents array empty string", `{"agents":[""]}`, ""},
		{"skills regular file", `{"skills":"./README.md"}`, "./README.md"},
		{"agents directory", `{"agents":"./custom"}`, "./custom"},
		{"agents directory named .md", `{"agents":"./custom/dir.md"}`, "./custom/dir.md"},
		{"agents non-md file", `{"agents":"./custom/note.txt"}`, "./custom/note.txt"},
		{"skills sign-in file", `{"skills":"./signin-skill"}`, ""},
		{"agents sign-in file", `{"agents":"./custom/signin-agent.md"}`, ""},
		{"skills malformed frontmatter", `{"skills":"./bad-fm"}`, ""},
		{"agents malformed frontmatter", `{"agents":"./custom/bad-fm.md"}`, ""},
		{"agents blank stem without frontmatter", `{"agents":"./custom/.md"}`, "./custom/.md"},
		{"duplicate manifest key", `{"skills":"./extra","skills":"./extra"}`, ""},
	}
	for _, tc := range cases {
		s.writeFile("plugins/strict/.claude-plugin/plugin.json", tc.manifest, 0o600)
		env, res := s.runJSON("preview", planPath)
		expectError(t, env, res, 2, "case_invalid")
		if tc.wantMention != "" && !strings.Contains(env.Error.Message, tc.wantMention) {
			t.Errorf("%s: error message %q does not mention %q", tc.name, env.Error.Message, tc.wantMention)
		}
	}

	s.writeFile("plugins/strict/.claude-plugin/plugin.json", `{"name":"strict-ok","skills":"./extra/","agents":["./custom/good.md","./custom/named/.md"]}`, 0o600)
	var pOK manifestPluginPreview
	decodeData(t, mustPreview(t, s, planPath), &pOK)
	pl := pOK.Pairings[0].Plugins[0]
	if pl.Name != "strict-ok" || !slices.Equal(pl.LeftOutSkills, []string{"good"}) || !slices.Equal(pl.LeftOutAgents, []string{"dot-named", "good-agent"}) {
		t.Fatalf("valid control preview = %+v", pl)
	}
}
