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
		Case    string `json:"case"`
		Target  string `json:"target"`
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

func writePluginCase(s *sandbox, rel, name, pluginEntry string) {
	s.writeFile(rel, "schema_version: \"1.1\"\nname: "+name+"\nruns: 1\nplugins:\n  - "+pluginEntry+"\nexecution:\n  prompt: Answer Veloria.\ngraders:\n  - name: names-capital\n    type: regex\n    pattern: Port Amsel\n", 0o600)
}

func TestPluginEvalsManifestDirectoryIdentity(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.newReplayAdapter("replay", nil, "", 0).register("replay")
	writePluginCase(s, "evals/case.yaml", "identity", "../plugin")
	s.writeFile("plugin/.claude-plugin/plugin.json", `{"skills":"./extra/ALPHA"}`, 0o600)
	entry := s.writeFile("plugin/extra/alpha/SKILL.md", "---\nname: original\n---\nBody.\n", 0o600)
	upper := filepath.Join(s.dir, "plugin/extra/ALPHA")
	if _, err := os.Stat(upper); os.IsNotExist(err) {
		if err := os.Symlink("alpha", upper); err != nil {
			t.Fatal(err)
		}
	} else if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(s.dir, "other"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(entry, filepath.Join(s.dir, "other/SKILL.md")); err != nil {
		t.Fatal(err)
	}
	plan := s.writePlan("plan.json", `{
  "version": 1,
  "suites": {"pe": {"format": "plugin-evals", "file": "evals/case.yaml"}},
  "targets": {
    "same": {"adapter":"replay","model":"replay-model-1","turnLimit":"use-time-limit","skills":{"staged":{"path":"plugin/extra/alpha"}}},
    "other": {"adapter":"replay","model":"replay-model-1","turnLimit":"use-time-limit","skills":{"copy":{"path":"other"}}}
  }
}`)
	for _, overlap := range []bool{false, true} {
		if overlap {
			if err := os.Symlink("extra", filepath.Join(s.dir, "plugin/skills")); err != nil {
				t.Fatal(err)
			}
		}
		var p manifestPluginPreview
		decodeData(t, mustPreview(t, s, plan), &p)
		if len(p.Pairings) != 2 || len(p.Blockers) != 1 || p.Blockers[0].Target != "other" || p.Blockers[0].Field != "plugins" {
			t.Fatalf("overlap=%v: preview = %+v", overlap, p)
		}
		for _, pair := range p.Pairings {
			pl := pair.Plugins[0]
			included, leftOut := []string{"original"}, []string{}
			if pair.Target == "other" {
				included, leftOut = leftOut, included
			}
			if !slices.Equal(pl.IncludedSkills, included) || !slices.Equal(pl.LeftOutSkills, leftOut) {
				t.Fatalf("overlap=%v: pairing = %+v", overlap, pair)
			}
		}
		env, res := s.runJSON("preview", plan, "--skill", "staged")
		if res.exit != 0 || !env.OK {
			t.Fatalf("--skill staged: %+v", res)
		}
		var filtered manifestPluginPreview
		decodeData(t, env, &filtered)
		if len(filtered.Pairings) != 1 || filtered.Pairings[0].Target != "same" || len(filtered.Blockers) != 0 {
			t.Fatalf("--skill staged: %+v", filtered)
		}
		env, res = s.runJSON("preview", plan, "--skill", "copy")
		expectError(t, env, res, 2, "selection_empty")
	}
}

func TestPluginEvalsPluginsSymlinkName(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.newReplayAdapter("replay", nil, "", 0).register("replay")
	writePluginCase(s, "evals/case.yaml", "alias", "../plugin")
	s.writeFile("plugin/extra/alpha/SKILL.md", "No frontmatter.\n", 0o600)
	if err := os.Mkdir(filepath.Join(s.dir, "plugin/skills"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../extra/alpha", filepath.Join(s.dir, "plugin/skills/public")); err != nil {
		t.Fatal(err)
	}
	plan := s.writePlan("plan.json", pluginEvalsPlan("evals/case.yaml"))
	for _, manifest := range []string{`{}`, `{"skills":["./extra","./extra/alpha"]}`} {
		s.writeFile("plugin/.claude-plugin/plugin.json", manifest, 0o600)
		env, res := s.runJSON("preview", plan, "--skill", "public")
		if res.exit != 0 || !env.OK {
			t.Fatalf("--skill public: %+v", res)
		}
		var p manifestPluginPreview
		decodeData(t, env, &p)
		if got := p.Pairings[0].Plugins[0].LeftOutSkills; !slices.Equal(got, []string{"public"}) {
			t.Fatalf("discovered skills = %q", got)
		}
		env, res = s.runJSON("preview", plan, "--skill", "alpha")
		expectError(t, env, res, 2, "selection_empty")
	}
}

func TestPluginEvalsPluginsAgentFilenameStems(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.newReplayAdapter("replay", nil, "", 0).register("replay")
	writePluginCase(s, "evals/case.yaml", "agent-names", "../plugin")
	s.writeFile("plugin/agents/review.md", "Review.\n", 0o600)
	s.writeFile("plugin/agents/ review.md", "Another review.\n", 0o600)
	plan := s.writePlan("plan.json", pluginEvalsPlan("evals/case.yaml"))
	for _, manifest := range []string{`{}`, `{"agents":["./agents/review.md","./agents/ review.md","./agents/  .md"]}`} {
		s.writeFile("plugin/.claude-plugin/plugin.json", manifest, 0o600)
		s.writeFile("plugin/agents/  .md", "---\nname: named\n---\nReview.\n", 0o600)
		var p manifestPluginPreview
		decodeData(t, mustPreview(t, s, plan), &p)
		if got := p.Pairings[0].Plugins[0].LeftOutAgents; !slices.Equal(got, []string{" review", "named", "review"}) {
			t.Fatalf("agents for %s = %q", manifest, got)
		}
		s.writeFile("plugin/agents/  .md", "No frontmatter.\n", 0o600)
		env, res := s.runJSON("preview", plan)
		expectError(t, env, res, 2, "case_invalid")
	}
}

func TestPluginEvalsManifestRepeatedDirectories(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.newReplayAdapter("replay", nil, "", 0).register("replay")
	writePluginCase(s, "evals/case.yaml", "overlap", "../plugin")
	s.writeFile("plugin/skills/SKILL.md", "---\nname: direct\n---\nBody.\n", 0o600)
	s.writeFile("plugin/skills/first/SKILL.md", "First.\n", 0o600)
	s.writeFile("plugin/skills/first/hidden/SKILL.md", "Nested inside a skill.\n", 0o600)
	s.writeFile("plugin/skills/group/second/SKILL.md", "Second.\n", 0o600)
	plan := s.writePlan("plan.json", pluginEvalsPlan("evals/case.yaml"))
	const manifest = "plugin/.claude-plugin/plugin.json"
	s.writeFile(manifest, `{"skills":["./skills","./skills/first","./skills/group","./skills/group/"]}`, 0o600)
	var p manifestPluginPreview
	decodeData(t, mustPreview(t, s, plan), &p)
	if got := p.Pairings[0].Plugins[0].LeftOutSkills; !slices.Equal(got, []string{"direct", "first", "second"}) {
		t.Fatalf("overlapping skills = %q", got)
	}
	s.writeFile(manifest, `{"skills":["./skills/group","./skills/group/../group"]}`, 0o600)
	env, res := s.runJSON("preview", plan)
	expectError(t, env, res, 2, "case_invalid")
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
	writePluginCase(s, "evals/custom/case.yaml", "custom-skills-case", "../../plugins/custom")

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

	envBeta, resBeta := s.runJSON("preview", noSkillsPlan, "--skill", "beta")
	if resBeta.exit != 0 || !envBeta.OK {
		t.Fatalf("--skill beta failed: %+v", resBeta)
	}
	var pBetaFilter manifestPluginPreview
	decodeData(t, envBeta, &pBetaFilter)
	if len(pBetaFilter.Pairings) != 1 || pBetaFilter.Pairings[0].Case != "pe:custom-skills-case" || pBetaFilter.Pairings[0].Target != "main" || !slices.Equal(pBetaFilter.Pairings[0].Plugins[0].LeftOutSkills, []string{"alpha", "beta", "direct-one"}) {
		t.Fatalf("--skill beta preview = %+v", pBetaFilter)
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

	betaPlan := makePlan("beta.json", `, "skills": {"beta": {"path": "plugins/custom/extra-skills/beta"}}`)
	if ran := s.runAnswering("y\n", "--json", "1", "run", betaPlan); ran.exit != 0 || replay.runs() != 2 {
		t.Fatalf("parent-folder custom skill run: exit %d, runs %d\n%s%s", ran.exit, replay.runs(), ran.stdout, ran.stderr)
	}
	got = readRecordedSkills(t, recordedPath)
	if len(got) != 1 || got[0].Name != "beta" || !strings.Contains(got[0].Files["SKILL.md"], "Beta body") {
		t.Fatalf("beta staged skills = %+v", got)
	}

	aliasPlan := makePlan("alias.json", `, "skills": {"alias": {"path": "plugins/custom/alias-alpha"}}`)
	if ran := s.runAnswering("y\n", "--json", "1", "run", aliasPlan); ran.exit != 0 || replay.runs() != 3 {
		t.Fatalf("symlink skill run: exit %d, runs %d\n%s%s", ran.exit, replay.runs(), ran.stdout, ran.stderr)
	}
	got = readRecordedSkills(t, recordedPath)
	if len(got) != 1 || got[0].Name != "alias" || !strings.Contains(got[0].Files["SKILL.md"], "Alpha body.") {
		t.Fatalf("alias staged skills = %+v", got)
	}

	s.writeFile("plugins/rootdot/.claude-plugin/plugin.json", `{"name":"dot-plugin","skills":"."}`, 0o600)
	s.writeFile("plugins/rootdot/SKILL.md", "Root dot skill without frontmatter.\n", 0o600)
	s.writeFile("plugins/rootdot/sub/SKILL.md", "---\nname: sub-hidden\n---\nHidden.\n", 0o600)
	writePluginCase(s, "evals/rootdot/case.yaml", "rootdot-case", "../../plugins/rootdot")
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
	if ran := s.runAnswering("y\n", "--json", "1", "run", dotPlan); ran.exit != 0 || replay.runs() != 4 {
		t.Fatalf("dot skill run: exit %d, runs %d\n%s%s", ran.exit, replay.runs(), ran.stdout, ran.stderr)
	}
	got = readRecordedSkills(t, recordedPath)
	if len(got) != 1 || len(got[0].Files) != 1 || !strings.Contains(got[0].Files["SKILL.md"], "Root dot skill") {
		t.Fatalf("dot staged skills = %+v", got)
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
	writePluginCase(s, "evals/solo/case.yaml", "solo-case", "../../plugins/solo")
	writePluginCase(s, "evals/bare/case.yaml", "bare-case", "../../plugins/bare")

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
	writePluginCase(s, "evals/agents/case.yaml", "custom-agents-case", "../../plugins/agents")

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

	writePluginCase(s, "evals/strict/case.yaml", "strict-manifest-case", "../../plugins/strict")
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
		{"skills missing ./ prefix", `{"skills":"extra"}`, `must start with "./"`},
		{"skills absolute path", `{"skills":"/tmp"}`, `must start with "./"`},
		{"agents missing ./ prefix", `{"agents":"custom/good.md"}`, `must start with "./"`},
		{"agents dot", `{"agents":"."}`, `must start with "./"`},
		{"agents dot slash", `{"agents":"./"}`, "is empty"},
		{"skills parent traversal", `{"skills":"./../outside"}`, ".. segment"},
		{"skills inner parent traversal", `{"skills":"./extra/../extra"}`, ".. segment"},
		{"agents parent traversal", `{"agents":"./../outside/escape-agent.md"}`, ".. segment"},
		{"skills double slash", `{"skills":"./extra//good"}`, "clean relative path"},
		{"skills inner dot", `{"skills":"./extra/./good"}`, "clean relative path"},
		{"skills double trailing slash", `{"skills":"./extra//"}`, "clean relative path"},
		{"skills leading double slash", `{"skills":".//extra"}`, "is absolute"},
		{"skills dot-slash-dot", `{"skills":"./."}`, "clean relative path"},
		{"skills dot-slash-dot-slash", `{"skills":"././"}`, "clean relative path"},
		{"agents double slash", `{"agents":"./custom//good.md"}`, "clean relative path"},
		{"agents inner dot", `{"agents":"./custom/./good.md"}`, "clean relative path"},
		{"skills backslash", `{"skills":"./extra\\good"}`, "backslash"},
		{"agents backslash", `{"agents":"./custom\\good.md"}`, "backslash"},
		{"skills NUL byte", `{"skills":"./extra\u0000"}`, "NUL character"},
		{"agents NUL byte", `{"agents":"./custom/good\u0000.md"}`, "NUL character"},
		{"skills escaping symlink", `{"skills":"./escape-skill-link"}`, "leaves the plugin's folder"},
		{"skills child escaping symlink", `{"skills":"./with-escape-child"}`, "leaves the plugin's folder"},
		{"agents escaping symlink", `{"agents":"./escape-agent-link.md"}`, "leaves the plugin's folder"},
		{"skills null", `{"skills":null}`, "not null"},
		{"skills number", `{"skills":123}`, "not number"},
		{"skills bool", `{"skills":true}`, "not bool"},
		{"skills object", `{"skills":{}}`, "not object"},
		{"skills array with null", `{"skills":[null]}`, "not null"},
		{"skills array with number", `{"skills":[123]}`, "not number"},
		{"agents null", `{"agents":null}`, "not null"},
		{"agents number", `{"agents":42}`, "not number"},
		{"agents array with null", `{"agents":[null]}`, "not null"},
		{"skills empty string", `{"skills":""}`, "path is empty"},
		{"skills array empty string", `{"skills":[""]}`, "path is empty"},
		{"agents empty string", `{"agents":""}`, "path is empty"},
		{"agents array empty string", `{"agents":[""]}`, "path is empty"},
		{"skills regular file", `{"skills":"./README.md"}`, "must be a folder"},
		{"agents directory", `{"agents":"./custom"}`, "must be a .md file"},
		{"agents directory named .md", `{"agents":"./custom/dir.md"}`, "must be a regular file"},
		{"agents non-md file", `{"agents":"./custom/note.txt"}`, "must be a .md file"},
		{"skills sign-in file", `{"skills":"./signin-skill"}`, "refusing to read a sign-in file"},
		{"agents sign-in file", `{"agents":"./custom/signin-agent.md"}`, "refusing to read a sign-in file"},
		{"skills malformed frontmatter", `{"skills":"./bad-fm/"}`, "bad-fm/SKILL.md:"},
		{"agents malformed frontmatter", `{"agents":"./custom/bad-fm.md"}`, "./custom/bad-fm.md"},
		{"agents blank stem without frontmatter", `{"agents":"./custom/.md"}`, "blank name"},
		{"duplicate manifest key", `{"skills":"./extra","skills":"./extra"}`, `duplicate key "skills"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s.writeFile("plugins/strict/.claude-plugin/plugin.json", tc.manifest, 0o600)
			env, res := s.runJSON("preview", planPath)
			expectError(t, env, res, 2, "case_invalid")
			if !strings.Contains(env.Error.Message, tc.wantMention) {
				t.Errorf("%s: error message %q does not mention %q", tc.name, env.Error.Message, tc.wantMention)
			}
		})
	}

	s.writeFile("plugins/strict/.claude-plugin/plugin.json", `{"name":"strict-ok","skills":"./extra/","agents":["./custom/good.md","./custom/named/.md"]}`, 0o600)
	var pOK manifestPluginPreview
	decodeData(t, mustPreview(t, s, planPath), &pOK)
	pl := pOK.Pairings[0].Plugins[0]
	if pl.Name != "strict-ok" || !slices.Equal(pl.LeftOutSkills, []string{"good"}) || !slices.Equal(pl.LeftOutAgents, []string{"dot-named", "good-agent"}) {
		t.Fatalf("valid control preview = %+v", pl)
	}
}
