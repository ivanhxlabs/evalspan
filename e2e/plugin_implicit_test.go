package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type implicitPluginPreview struct {
	Cases []struct {
		Case            string   `json:"case"`
		Plugins         []string `json:"plugins"`
		PluginSelection *struct {
			Status         string `json:"status"`
			SearchBoundary *struct {
				Kind string `json:"kind"`
				Path string `json:"path"`
			} `json:"searchBoundary"`
			Reason string `json:"reason"`
		} `json:"pluginSelection"`
	} `json:"cases"`
	Pairings []struct {
		Case    string `json:"case"`
		Target  string `json:"target"`
		Trials  int    `json:"trials"`
		Plugins []struct {
			Entry          string   `json:"entry"`
			Selection      string   `json:"selection"`
			Name           string   `json:"name"`
			Path           string   `json:"path"`
			Missing        bool     `json:"missing"`
			IncludedSkills []string `json:"includedSkills"`
			LeftOutSkills  []string `json:"leftOutSkills"`
			IncludedAgents []string `json:"includedAgents"`
			LeftOutAgents  []string `json:"leftOutAgents"`
			Loaded         bool     `json:"loaded"`
		} `json:"plugins"`
	} `json:"pairings"`
	Launches struct {
		Trials int `json:"trials"`
		Total  int `json:"total"`
	} `json:"launches"`
	Denied   []string `json:"denied"`
	Blockers []struct {
		Case   string `json:"case"`
		Target string `json:"target"`
		Field  string `json:"field"`
		Reason string `json:"reason"`
	} `json:"blockers"`
}

func makeGitDir(t *testing.T, dir string) {
	t.Helper()
	for _, sub := range []string{".git/objects", ".git/refs"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, ".git/HEAD"), []byte("ref: refs/heads/main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestPluginEvalsImplicitOmittedVsExplicitAndPrecedence(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	recordedPath := filepath.Join(s.dir, "recorded-skills.json")
	replay := s.newReplayAdapter("replay", nil, "", 0)
	replay.setRunWith(answerEvents("Port Amsel"), map[string]any{
		"harnessOutput":  "ok",
		"recordSkillsTo": recordedPath,
	})
	replay.register("replay")

	repoDir := filepath.Join(s.dir, "repo")
	makeGitDir(t, repoDir)
	s.writeFile("repo/.claude-plugin/plugin.json", `{"name":"enclosing-plugin"}`, 0o600)
	s.writeFile("repo/hooks/hooks.json", `{"marker":"ENCLOSING_HOOK_MARKER"}`, 0o600)
	s.writeFile("repo/skills/alpha/SKILL.md", "---\nname: alpha\n---\nAlpha instructions.\n", 0o600)
	s.writeFile("repo/skills/beta/SKILL.md", "---\nname: beta\n---\nBeta instructions.\n", 0o600)
	s.writeFile("repo/agents/verifier.md", "---\nname: verifier\n---\nVerifier.\n", 0o600)

	s.writeFile("repo/evals/omitted/case.yaml", `schema_version: "1.1"
name: omitted-case
runs: 1
execution:
  prompt: Answer Veloria.
graders:
  - name: answer
    type: regex
    pattern: Port Amsel
`, 0o600)
	s.writeFile("repo/evals/declared/case.yaml", `schema_version: "1.1"
name: declared-case
runs: 1
plugins:
  - ../..
execution:
  prompt: Answer Veloria.
graders:
  - name: answer
    type: regex
    pattern: Port Amsel
`, 0o600)
	s.writeFile("repo/evals/empty/case.yaml", `schema_version: "1.1"
name: empty-case
runs: 1
plugins: []
execution:
  prompt: Answer Veloria.
graders:
  - name: answer
    type: regex
    pattern: Port Amsel
`, 0o600)
	s.writeFile("repo/evals/fm-override-empty/case.yaml", `schema_version: "1.1"
name: fm-override-empty
runs: 1
plugins:
  - ../..
execution:
  prompt: Unused.
graders:
  - name: answer
    type: regex
    pattern: Port Amsel
`, 0o600)
	s.writeFile("repo/evals/fm-override-empty/prompt.md", `---
plugins: []
---
Answer Veloria.
`, 0o600)
	s.writeFile("repo/evals/fm-fallback/case.yaml", `schema_version: "1.1"
name: fm-fallback
runs: 1
plugins:
  - ../..
execution:
  prompt: Unused.
graders:
  - name: answer
    type: regex
    pattern: Port Amsel
`, 0o600)
	s.writeFile("repo/evals/fm-fallback/prompt.md", `---
description: Omits plugins in frontmatter
---
Answer Veloria.
`, 0o600)

	noSkillPlan := s.writePlan("no-skill.json", `{
  "version": 1,
  "suites": {"pe": {"format": "plugin-evals", "file": "repo/evals"}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1", "turnLimit": "use-time-limit"}}
}`)

	var pv implicitPluginPreview
	decodeData(t, mustPreview(t, s, noSkillPlan), &pv)
	if len(pv.Cases) != 5 {
		t.Fatalf("cases = %d, want 5", len(pv.Cases))
	}
	byCase := map[string]int{}
	for i, c := range pv.Cases {
		byCase[c.Case] = i
	}
	omitted := pv.Cases[byCase["pe:omitted-case"]]
	if len(omitted.Plugins) != 0 || omitted.PluginSelection == nil || omitted.PluginSelection.Status != "inferred" {
		t.Fatalf("omitted case = %+v", omitted)
	}
	if omitted.PluginSelection.SearchBoundary == nil || omitted.PluginSelection.SearchBoundary.Kind != "repository" || omitted.PluginSelection.SearchBoundary.Path != repoDir {
		t.Fatalf("omitted searchBoundary = %+v, want repository %s", omitted.PluginSelection.SearchBoundary, repoDir)
	}
	declared := pv.Cases[byCase["pe:declared-case"]]
	if !slices.Equal(declared.Plugins, []string{"../.."}) || declared.PluginSelection == nil || declared.PluginSelection.Status != "declared" || declared.PluginSelection.SearchBoundary != nil {
		t.Fatalf("declared case = %+v", declared)
	}
	emptyCase := pv.Cases[byCase["pe:empty-case"]]
	if len(emptyCase.Plugins) != 0 || emptyCase.PluginSelection == nil || emptyCase.PluginSelection.Status != "declared-none" || emptyCase.PluginSelection.SearchBoundary != nil {
		t.Fatalf("empty case = %+v", emptyCase)
	}
	fmEmpty := pv.Cases[byCase["pe:fm-override-empty"]]
	if len(fmEmpty.Plugins) != 0 || fmEmpty.PluginSelection == nil || fmEmpty.PluginSelection.Status != "declared-none" {
		t.Fatalf("fm-override-empty = %+v", fmEmpty)
	}
	fmFallback := pv.Cases[byCase["pe:fm-fallback"]]
	if !slices.Equal(fmFallback.Plugins, []string{"../.."}) || fmFallback.PluginSelection == nil || fmFallback.PluginSelection.Status != "declared" {
		t.Fatalf("fm-fallback = %+v", fmFallback)
	}

	pairByCase := map[string]int{}
	for i, p := range pv.Pairings {
		pairByCase[p.Case] = i
	}
	omittedPl := pv.Pairings[pairByCase["pe:omitted-case"]].Plugins
	declaredPl := pv.Pairings[pairByCase["pe:declared-case"]].Plugins
	if len(omittedPl) != 1 || len(declaredPl) != 1 {
		t.Fatalf("pairings plugins: omitted=%+v declared=%+v", omittedPl, declaredPl)
	}
	if omittedPl[0].Selection != "inferred" || declaredPl[0].Selection != "declared" {
		t.Fatalf("selection mismatch: omitted=%q declared=%q", omittedPl[0].Selection, declaredPl[0].Selection)
	}
	if omittedPl[0].Entry != "../.." || omittedPl[0].Name != "enclosing-plugin" || omittedPl[0].Path != repoDir || omittedPl[0].Loaded {
		t.Fatalf("omitted plugin = %+v", omittedPl[0])
	}
	if !slices.Equal(omittedPl[0].LeftOutSkills, []string{"alpha", "beta"}) || !slices.Equal(omittedPl[0].LeftOutAgents, []string{"verifier"}) {
		t.Fatalf("omitted gap = %+v", omittedPl[0])
	}
	if len(pv.Pairings[pairByCase["pe:empty-case"]].Plugins) != 0 || len(pv.Pairings[pairByCase["pe:fm-override-empty"]].Plugins) != 0 {
		t.Fatalf("declared-none cases must list no plugins: %+v", pv.Pairings)
	}
	if pv.Launches.Trials != 2 || len(pv.Blockers) != 3 {
		t.Fatalf("launches=%+v blockers=%+v", pv.Launches, pv.Blockers)
	}

	plain := s.run("preview", noSkillPlan)
	if plain.exit != 0 {
		t.Fatalf("plain preview: exit %d\n%s", plain.exit, plain.stderr)
	}
	for _, want := range []string{"inferred, never loaded", "declared, never loaded"} {
		if !strings.Contains(plain.stdout, want) {
			t.Errorf("plain preview missing %q:\n%s", want, plain.stdout)
		}
	}

	blockedRun := s.runAnswering("y\n", "--json", "1", "run", noSkillPlan, "--case", "pe:omitted-case")
	expectError(t, parseEnvelope(t, blockedRun.commandOutput), blockedRun.commandOutput, 5, "case_blocked")
	if replay.runs() != 0 {
		t.Fatalf("blocked inferred run launched %d times", replay.runs())
	}

	emptyRun := s.runAnswering("y\n", "--json", "1", "run", noSkillPlan, "--case", "pe:empty-case", "--case", "pe:fm-override-empty")
	if emptyRun.exit != 0 || replay.runs() != 2 {
		t.Fatalf("declared-none run: exit %d, runs %d\n%s%s", emptyRun.exit, replay.runs(), emptyRun.stdout, emptyRun.stderr)
	}

	stagedPlan := s.writePlan("staged.json", `{
  "version": 1,
  "suites": {"pe": {"format": "plugin-evals", "file": "repo/evals/omitted/case.yaml"}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1", "turnLimit": "use-time-limit", "skills": {"alpha": {"path": "repo/skills/alpha"}}}}
}`)
	var pvStaged implicitPluginPreview
	decodeData(t, mustPreview(t, s, stagedPlan), &pvStaged)
	if len(pvStaged.Blockers) != 0 || pvStaged.Launches.Trials != 1 {
		t.Fatalf("staged inferred preview = %+v", pvStaged)
	}
	if !slices.Equal(pvStaged.Pairings[0].Plugins[0].IncludedSkills, []string{"alpha"}) || !slices.Equal(pvStaged.Pairings[0].Plugins[0].LeftOutSkills, []string{"beta"}) {
		t.Fatalf("staged inferred plugin = %+v", pvStaged.Pairings[0].Plugins[0])
	}
	stagedRun := s.runAnswering("y\n", "--json", "1", "run", stagedPlan)
	if stagedRun.exit != 0 || replay.runs() != 3 {
		t.Fatalf("staged inferred run: exit %d, runs %d\n%s%s", stagedRun.exit, replay.runs(), stagedRun.stdout, stagedRun.stderr)
	}
	got := readRecordedSkills(t, recordedPath)
	if len(got) != 1 || got[0].Name != "alpha" || len(got[0].Files) != 1 || strings.Contains(got[0].Files["SKILL.md"], "ENCLOSING_HOOK_MARKER") {
		t.Fatalf("staged skills = %+v", got)
	}

	s.writeFile("native/suite.json", `{"version":1,"evals":[{"id":1,"prompt":"Answer Veloria.","checks":[{"name":"ans","type":"regex","pattern":"Port Amsel"}]}]}`, 0o600)
	nativePlan := s.writePlan("native.json", `{
  "version": 1,
  "suites": {"nat": {"format": "evalspan", "file": "native/suite.json"}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1"}}
}`)
	var pvNative implicitPluginPreview
	decodeData(t, mustPreview(t, s, nativePlan), &pvNative)
	if len(pvNative.Cases) != 1 || pvNative.Cases[0].PluginSelection != nil {
		t.Fatalf("native case must omit pluginSelection: %+v", pvNative.Cases)
	}

	emptyPluginDir := filepath.Join(s.dir, "empty-plugin")
	makeGitDir(t, emptyPluginDir)
	s.writeFile("empty-plugin/.claude-plugin/plugin.json", `{"name":"empty-plugin"}`, 0o600)
	s.writeFile("empty-plugin/evals/c1/case.yaml", `schema_version: "1.1"
name: empty-plugin-case
runs: 1
execution:
  prompt: Answer Veloria.
graders:
  - name: answer
    type: regex
    pattern: Port Amsel
`, 0o600)
	emptyPluginPlan := s.writePlan("empty-plugin.json", `{
  "version": 1,
  "suites": {"pe": {"format": "plugin-evals", "file": "empty-plugin/evals/c1/case.yaml"}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1", "turnLimit": "use-time-limit"}}
}`)
	var pvEmptyPl implicitPluginPreview
	decodeData(t, mustPreview(t, s, emptyPluginPlan), &pvEmptyPl)
	if len(pvEmptyPl.Blockers) != 1 || pvEmptyPl.Blockers[0].Field != "plugins" || pvEmptyPl.Cases[0].PluginSelection.Status != "inferred" {
		t.Fatalf("empty inferred plugin must block: %+v", pvEmptyPl)
	}
	if ran := s.runAnswering("y\n", "--json", "1", "run", emptyPluginPlan); ran.exit != 5 {
		t.Fatalf("empty inferred plugin run exit = %d, want 5", ran.exit)
	}
}

func TestPluginEvalsImplicitNearestWinsAndStrictManifests(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.newReplayAdapter("replay", nil, "", 0).register("replay")

	repoDir := filepath.Join(s.dir, "repo")
	makeGitDir(t, repoDir)
	s.writeFile("repo/.claude-plugin/plugin.json", `{broken-outer-json`, 0o600)
	s.writeFile("repo/sub/.claude-plugin/plugin.json", `{"name":"inner-plugin"}`, 0o600)
	s.writeFile("repo/sub/skills/inner-skill/SKILL.md", "---\nname: inner-skill\n---\nInner.\n", 0o600)
	s.writeFile("repo/sub/evals/c1/case.yaml", `schema_version: "1.1"
name: nested
runs: 1
execution:
  prompt: Answer Veloria.
graders:
  - name: answer
    type: regex
    pattern: Port Amsel
`, 0o600)

	planPath := s.writePlan("nested.json", `{
  "version": 1,
  "suites": {"pe": {"format": "plugin-evals", "file": "repo/sub/evals/c1/case.yaml"}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1", "turnLimit": "use-time-limit"}}
}`)

	var pv implicitPluginPreview
	decodeData(t, mustPreview(t, s, planPath), &pv)
	if len(pv.Pairings) != 1 || len(pv.Pairings[0].Plugins) != 1 {
		t.Fatalf("nested preview = %+v", pv)
	}
	pl := pv.Pairings[0].Plugins[0]
	if pl.Name != "inner-plugin" || pl.Selection != "inferred" || !slices.Equal(pl.LeftOutSkills, []string{"inner-skill"}) {
		t.Fatalf("nearer plugin must win without inspecting outer: %+v", pl)
	}

	s.writeFile("repo/.claude-plugin/plugin.json", `{"name":"outer-valid"}`, 0o600)
	s.writeFile("repo/skills/outer-skill/SKILL.md", "---\nname: outer-skill\n---\nOuter.\n", 0o600)

	innerManifest := filepath.Join(s.dir, "repo/sub/.claude-plugin/plugin.json")
	s.writeFile("outside/escape.json", `{"name":"escaped"}`, 0o600)
	authFile := s.writeHome(".codex/auth.json", `{"tokens":{"access_token":"invented-token"}}`)

	badManifests := []struct {
		name  string
		setup func()
	}{
		{"malformed JSON", func() { s.writeFile("repo/sub/.claude-plugin/plugin.json", `{not-json`, 0o600) }},
		{"non-regular directory", func() {
			if err := os.MkdirAll(innerManifest, 0o700); err != nil {
				t.Fatal(err)
			}
		}},
		{"escaping symlink", func() {
			if err := os.Symlink(filepath.Join(s.dir, "outside/escape.json"), innerManifest); err != nil {
				t.Fatal(err)
			}
		}},
		{"dangling symlink", func() {
			if err := os.Symlink(filepath.Join(s.dir, "outside/missing.json"), innerManifest); err != nil {
				t.Fatal(err)
			}
		}},
		{"sign-in file hardlink", func() {
			if err := os.Link(authFile, innerManifest); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tc := range badManifests {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.RemoveAll(innerManifest); err != nil {
				t.Fatal(err)
			}
			tc.setup()
			env, res := s.runJSON("preview", planPath)
			expectError(t, env, res, 2, "case_invalid")
		})
	}

	if os.Geteuid() != 0 {
		t.Run("unreadable manifest", func(t *testing.T) {
			if err := os.RemoveAll(innerManifest); err != nil {
				t.Fatal(err)
			}
			s.writeFile("repo/sub/.claude-plugin/plugin.json", `{"name":"locked"}`, 0o000)
			defer func() { _ = os.Chmod(innerManifest, 0o600) }()
			env, res := s.runJSON("preview", planPath)
			expectError(t, env, res, 2, "case_invalid")
		})
	}

	if err := os.RemoveAll(innerManifest); err != nil {
		t.Fatal(err)
	}
	decodeData(t, mustPreview(t, s, planPath), &pv)
	if pv.Pairings[0].Plugins[0].Name != "outer-valid" {
		t.Fatalf("removing inner manifest should resolve outer-valid, got %+v", pv.Pairings[0].Plugins)
	}
}

func TestPluginEvalsTrustedSearchBoundaries(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.newReplayAdapter("replay", nil, "", 0).register("replay")

	s.writeFile("parent/.claude-plugin/plugin.json", `{broken-outside-repo`, 0o600)
	repoDir := filepath.Join(s.dir, "parent/repo")
	makeGitDir(t, repoDir)
	s.writeFile("parent/repo/evals/c1/case.yaml", `schema_version: "1.1"
name: in-repo
runs: 1
execution:
  prompt: Answer Veloria.
graders:
  - name: answer
    type: regex
    pattern: Port Amsel
`, 0o600)
	repoPlan := s.writePlan("repo-stop.json", `{
  "version": 1,
  "suites": {"pe": {"format": "plugin-evals", "file": "parent/repo/evals/c1/case.yaml"}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1", "turnLimit": "use-time-limit"}}
}`)
	var pvRepo implicitPluginPreview
	decodeData(t, mustPreview(t, s, repoPlan), &pvRepo)
	ps := pvRepo.Cases[0].PluginSelection
	if ps == nil || ps.Status != "unresolved" || ps.SearchBoundary == nil || ps.SearchBoundary.Kind != "repository" || ps.SearchBoundary.Path != repoDir || ps.Reason == "" {
		t.Fatalf("git boundary stop = %+v", ps)
	}

	s.writeFile("parent/.claude-plugin/plugin.json", `{"name":"parent-plugin"}`, 0o600)
	s.writeFile("parent/skills/alpha/SKILL.md", "---\nname: alpha\n---\nAlpha.\n", 0o600)
	srPlan := s.writePlan("sr-override.json", `{
  "version": 1,
  "suites": {"pe": {"format": "plugin-evals", "file": "parent/repo/evals/c1/case.yaml", "sourceRoot": "parent"}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1", "turnLimit": "use-time-limit"}}
}`)
	var pvSR implicitPluginPreview
	decodeData(t, mustPreview(t, s, srPlan), &pvSR)
	if pvSR.Cases[0].PluginSelection == nil || pvSR.Cases[0].PluginSelection.Status != "inferred" ||
		pvSR.Cases[0].PluginSelection.SearchBoundary.Kind != "sourceRoot" ||
		pvSR.Cases[0].PluginSelection.SearchBoundary.Path != filepath.Join(s.dir, "parent") ||
		pvSR.Pairings[0].Plugins[0].Name != "parent-plugin" {
		t.Fatalf("sourceRoot override = %+v", pvSR)
	}

	s.writeFile("wt/main/.git/worktrees/linked/gitdir", filepath.Join(s.dir, "wt/linked/.git")+"\n", 0o600)
	s.writeFile("wt/main/.git/worktrees/linked/commondir", "../..\n", 0o600)
	makeGitDir(t, filepath.Join(s.dir, "wt/main"))
	s.writeFile("wt/.claude-plugin/plugin.json", `{broken-outside-worktree`, 0o600)
	s.writeFile("wt/linked/.git", "gitdir: "+filepath.Join(s.dir, "wt/main/.git/worktrees/linked")+"\n", 0o600)
	s.writeFile("wt/linked/.claude-plugin/plugin.json", `{"name":"worktree-plugin"}`, 0o600)
	s.writeFile("wt/linked/skills/wt-skill/SKILL.md", "---\nname: wt-skill\n---\nWT.\n", 0o600)
	s.writeFile("wt/linked/evals/c1/case.yaml", `schema_version: "1.1"
name: wt-case
runs: 1
execution:
  prompt: Answer Veloria.
graders:
  - name: answer
    type: regex
    pattern: Port Amsel
`, 0o600)
	wtPlan := s.writePlan("wt.json", `{
  "version": 1,
  "suites": {"pe": {"format": "plugin-evals", "file": "wt/linked/evals/c1/case.yaml"}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1", "turnLimit": "use-time-limit"}}
}`)
	var pvWT implicitPluginPreview
	decodeData(t, mustPreview(t, s, wtPlan), &pvWT)
	if pvWT.Cases[0].PluginSelection.Status != "inferred" || pvWT.Cases[0].PluginSelection.SearchBoundary.Kind != "repository" || pvWT.Pairings[0].Plugins[0].Name != "worktree-plugin" {
		t.Fatalf("linked worktree boundary = %+v", pvWT)
	}

	s.writeFile("wt/sym-linked/.claude-plugin/plugin.json", `{"name":"sym-worktree-plugin"}`, 0o600)
	s.writeFile("wt/sym-linked/skills/wt-skill/SKILL.md", "---\nname: wt-skill\n---\nWT.\n", 0o600)
	s.writeFile("wt/sym-linked/evals/c1/case.yaml", `schema_version: "1.1"
name: sym-wt-case
runs: 1
execution:
  prompt: Answer Veloria.
graders:
  - name: answer
    type: regex
    pattern: Port Amsel
`, 0o600)
	if err := os.Symlink(filepath.Join(s.dir, "wt/linked/.git"), filepath.Join(s.dir, "wt/sym-linked/.git")); err != nil {
		t.Fatal(err)
	}
	symWTPlan := s.writePlan("sym-wt.json", `{
  "version": 1,
  "suites": {"pe": {"format": "plugin-evals", "file": "wt/sym-linked/evals/c1/case.yaml"}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1", "turnLimit": "use-time-limit"}}
}`)
	var pvSymWT implicitPluginPreview
	decodeData(t, mustPreview(t, s, symWTPlan), &pvSymWT)
	if pvSymWT.Cases[0].PluginSelection.Status != "inferred" || pvSymWT.Cases[0].PluginSelection.SearchBoundary.Kind != "repository" || pvSymWT.Pairings[0].Plugins[0].Name != "sym-worktree-plugin" {
		t.Fatalf("symlinked .git worktree boundary = %+v", pvSymWT)
	}

	s.writeFile("norepo/.claude-plugin/plugin.json", `{broken-in-plan-dir`, 0o600)
	s.writeFile("norepo/evals/c1/case.yaml", `schema_version: "1.1"
name: no-repo-case
runs: 1
execution:
  prompt: Answer Veloria.
graders:
  - name: answer
    type: regex
    pattern: Port Amsel
`, 0o600)
	noRepoPlan := s.writeFile("norepo/plan.json", `{
  "version": 1,
  "suites": {"pe": {"format": "plugin-evals", "file": "evals"}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1", "turnLimit": "use-time-limit"}}
}`, 0o600)
	var pvNoRepo implicitPluginPreview
	decodeData(t, mustPreview(t, s, noRepoPlan), &pvNoRepo)
	suiteRoot := filepath.Join(s.dir, "norepo/evals")
	if pvNoRepo.Cases[0].PluginSelection.Status != "unresolved" ||
		pvNoRepo.Cases[0].PluginSelection.SearchBoundary.Kind != "suite" ||
		pvNoRepo.Cases[0].PluginSelection.SearchBoundary.Path != suiteRoot {
		t.Fatalf("no-repo suite boundary = %+v", pvNoRepo.Cases[0].PluginSelection)
	}

	makeGitDir(t, s.home())
	s.writeHome(".claude-plugin/plugin.json", `{broken-in-home`)
	s.writeHome("proj/c1/case.yaml", `schema_version: "1.1"
name: under-home
runs: 1
execution:
  prompt: Answer Veloria.
graders:
  - name: answer
    type: regex
    pattern: Port Amsel
`)
	homePlan := s.writePlan("home-repo.json", `{
  "version": 1,
  "suites": {"pe": {"format": "plugin-evals", "file": "home/proj/c1/case.yaml"}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1", "turnLimit": "use-time-limit"}}
}`)
	var pvHome implicitPluginPreview
	decodeData(t, mustPreview(t, s, homePlan), &pvHome)
	if pvHome.Cases[0].PluginSelection.Status != "unresolved" ||
		pvHome.Cases[0].PluginSelection.SearchBoundary.Kind != "suite" ||
		pvHome.Cases[0].PluginSelection.SearchBoundary.Path != filepath.Join(s.home(), "proj/c1") {
		t.Fatalf("home as repo must not be eligible: %+v", pvHome.Cases[0].PluginSelection)
	}

	symRepo := filepath.Join(s.dir, "symrepo")
	makeGitDir(t, symRepo)
	s.writeFile("symrepo/.claude-plugin/plugin.json", `{"name":"sym-repo-plugin"}`, 0o600)
	s.writeFile("symrepo/skills/inside/SKILL.md", "---\nname: inside\n---\nInside.\n", 0o600)
	s.writeFile("symrepo/real-inside/case.yaml", `schema_version: "1.1"
name: inside-link
runs: 1
execution:
  prompt: Answer Veloria.
graders:
  - name: answer
    type: regex
    pattern: Port Amsel
`, 0o600)
	outsideRepo := filepath.Join(s.dir, "outside-sym")
	makeGitDir(t, outsideRepo)
	s.writeFile("outside-sym/.claude-plugin/plugin.json", `{broken-outside-sym`, 0o600)
	s.writeFile("outside-sym/cases/escaped/case.yaml", `schema_version: "1.1"
name: escaped-link
runs: 1
execution:
  prompt: Answer Veloria.
graders:
  - name: answer
    type: regex
    pattern: Port Amsel
`, 0o600)
	if err := os.MkdirAll(filepath.Join(symRepo, "evals"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outsideRepo, "cases/escaped"), filepath.Join(symRepo, "evals/escaped-link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(symRepo, "real-inside"), filepath.Join(symRepo, "evals/inside-link")); err != nil {
		t.Fatal(err)
	}
	escapedPlan := s.writePlan("escaped-sym.json", `{
  "version": 1,
  "suites": {"pe": {"format": "plugin-evals", "file": "symrepo/evals/escaped-link/case.yaml"}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1", "turnLimit": "use-time-limit"}}
}`)
	var pvEsc implicitPluginPreview
	decodeData(t, mustPreview(t, s, escapedPlan), &pvEsc)
	if pvEsc.Cases[0].PluginSelection.Status != "unresolved" || pvEsc.Cases[0].PluginSelection.SearchBoundary.Kind != "repository" || pvEsc.Cases[0].PluginSelection.SearchBoundary.Path != symRepo {
		t.Fatalf("symlink leaving ceiling must stop immediately: %+v", pvEsc.Cases[0].PluginSelection)
	}
	if err := os.Symlink(outsideRepo, filepath.Join(symRepo, "evals/outside-dir-link")); err != nil {
		t.Fatal(err)
	}
	escapedDirPlan := s.writePlan("escaped-dir-sym.json", `{
  "version": 1,
  "suites": {"pe": {"format": "plugin-evals", "file": "symrepo/evals/outside-dir-link/cases/escaped/case.yaml"}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1", "turnLimit": "use-time-limit"}}
}`)
	var pvEscDir implicitPluginPreview
	decodeData(t, mustPreview(t, s, escapedDirPlan), &pvEscDir)
	if pvEscDir.Cases[0].PluginSelection.Status != "unresolved" || pvEscDir.Cases[0].PluginSelection.SearchBoundary.Kind != "repository" || pvEscDir.Cases[0].PluginSelection.SearchBoundary.Path != symRepo {
		t.Fatalf("intermediate symlink leaving ceiling must stop at repo: %+v", pvEscDir.Cases[0].PluginSelection)
	}

	insideLinkPlan := s.writePlan("inside-sym.json", `{
  "version": 1,
  "suites": {"pe": {"format": "plugin-evals", "file": "symrepo/evals/inside-link/case.yaml"}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1", "turnLimit": "use-time-limit"}}
}`)
	var pvIn implicitPluginPreview
	decodeData(t, mustPreview(t, s, insideLinkPlan), &pvIn)
	if pvIn.Cases[0].PluginSelection.Status != "inferred" || pvIn.Pairings[0].Plugins[0].Name != "sym-repo-plugin" {
		t.Fatalf("symlink inside ceiling should infer normally: %+v", pvIn)
	}

	s.writeFile("native/suite.json", `{"version":1,"evals":[{"id":1,"prompt":"Hi","checks":[{"name":"c","type":"regex","pattern":"Hi"}]}]}`, 0o600)
	s.writeFile("sibling/placeholder.txt", "x", 0o600)
	if err := os.MkdirAll(s.env["EVALSPAN_HOME"], 0o700); err != nil {
		t.Fatal(err)
	}
	s.writeFile("evalspan-home/sub/case.yaml", `schema_version: "1.1"
name: in-ev
runs: 1
execution:
  prompt: Hi.
graders:
  - name: c
    type: regex
    pattern: Hi
`, 0o600)

	badSourceRoots := []struct {
		name string
		plan string
	}{
		{"native suite", `{"version":1,"suites":{"n":{"format":"evalspan","file":"native/suite.json","sourceRoot":"native"}},"targets":{"main":{"adapter":"replay","model":"replay-model-1"}}}`},
		{"null", `{"version":1,"suites":{"pe":{"format":"plugin-evals","file":"parent/repo/evals/c1/case.yaml","sourceRoot":null}},"targets":{"main":{"adapter":"replay","model":"replay-model-1"}}}`},
		{"blank", `{"version":1,"suites":{"pe":{"format":"plugin-evals","file":"parent/repo/evals/c1/case.yaml","sourceRoot":"  "}},"targets":{"main":{"adapter":"replay","model":"replay-model-1"}}}`},
		{"absolute", `{"version":1,"suites":{"pe":{"format":"plugin-evals","file":"parent/repo/evals/c1/case.yaml","sourceRoot":"/tmp"}},"targets":{"main":{"adapter":"replay","model":"replay-model-1"}}}`},
		{"missing", `{"version":1,"suites":{"pe":{"format":"plugin-evals","file":"parent/repo/evals/c1/case.yaml","sourceRoot":"does-not-exist"}},"targets":{"main":{"adapter":"replay","model":"replay-model-1"}}}`},
		{"file not dir", `{"version":1,"suites":{"pe":{"format":"plugin-evals","file":"parent/repo/evals/c1/case.yaml","sourceRoot":"sibling/placeholder.txt"}},"targets":{"main":{"adapter":"replay","model":"replay-model-1"}}}`},
		{"resolves to HOME", `{"version":1,"suites":{"pe":{"format":"plugin-evals","file":"home/proj/c1/case.yaml","sourceRoot":"home"}},"targets":{"main":{"adapter":"replay","model":"replay-model-1"}}}`},
		{"ancestor of HOME", `{"version":1,"suites":{"pe":{"format":"plugin-evals","file":"parent/repo/evals/c1/case.yaml","sourceRoot":"."}},"targets":{"main":{"adapter":"replay","model":"replay-model-1"}}}`},
		{"overlaps EVALSPAN_HOME", `{"version":1,"suites":{"pe":{"format":"plugin-evals","file":"evalspan-home/sub/case.yaml","sourceRoot":"evalspan-home"}},"targets":{"main":{"adapter":"replay","model":"replay-model-1"}}}`},
		{"does not enclose suite", `{"version":1,"suites":{"pe":{"format":"plugin-evals","file":"parent/repo/evals/c1/case.yaml","sourceRoot":"sibling"}},"targets":{"main":{"adapter":"replay","model":"replay-model-1"}}}`},
		{"symlink suite escaping sourceRoot", `{"version":1,"suites":{"pe":{"format":"plugin-evals","file":"symrepo/evals/escaped-link/case.yaml","sourceRoot":"symrepo"}},"targets":{"main":{"adapter":"replay","model":"replay-model-1"}}}`},
	}
	for _, tc := range badSourceRoots {
		t.Run("bad-sourceRoot/"+tc.name, func(t *testing.T) {
			p := s.writePlan("bad-sr.json", tc.plan)
			env, res := s.runJSON("preview", p)
			expectError(t, env, res, 2, "plan_invalid")
		})
	}
}

func TestPluginEvalsUnresolvedSkillFreeBaselinesFiltersAndSavedBatches(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newReplayAdapter("replay", answerEvents("Port Amsel"), "", 0)
	replay.register("replay")

	s.writeFile("unresolved/c1/case.yaml", `schema_version: "1.1"
name: unres-case
runs: 1
execution:
  prompt: Answer Veloria.
graders:
  - name: answer
    type: regex
    pattern: Port Amsel
`, 0o600)
	unresPlan := s.writePlan("unres.json", `{
  "version": 1,
  "suites": {"pe": {"format": "plugin-evals", "file": "unresolved/c1/case.yaml"}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1", "turnLimit": "use-time-limit"}}
}`)
	var pvUnres implicitPluginPreview
	decodeData(t, mustPreview(t, s, unresPlan), &pvUnres)
	if pvUnres.Cases[0].PluginSelection.Status != "unresolved" || len(pvUnres.Pairings[0].Plugins) != 0 || len(pvUnres.Blockers) != 1 || pvUnres.Blockers[0].Field != "plugins" {
		t.Fatalf("unresolved preview = %+v", pvUnres)
	}
	plainUnres := s.run("preview", unresPlan)
	if plainUnres.exit != 0 || !strings.Contains(plainUnres.stdout, "unresolved") || !strings.Contains(plainUnres.stdout, filepath.Join(s.dir, "unresolved/c1")) {
		t.Fatalf("plain unresolved preview:\n%s", plainUnres.stdout)
	}
	if ran := s.runAnswering("y\n", "--json", "1", "run", unresPlan); ran.exit != 5 || replay.runs() != 0 {
		t.Fatalf("unresolved run must block: exit=%d runs=%d", ran.exit, replay.runs())
	}

	confirmedUnresPlan := s.writePlan("confirmed-unres.json", `{
  "version": 1,
  "suites": {"pe": {"format": "plugin-evals", "file": "unresolved/c1/case.yaml", "skillFreeCases": ["unres-case"]}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1", "turnLimit": "use-time-limit"}}
}`)
	var pvConf implicitPluginPreview
	decodeData(t, mustPreview(t, s, confirmedUnresPlan), &pvConf)
	if pvConf.Cases[0].PluginSelection.Status != "confirmed-skill-free" || pvConf.Cases[0].PluginSelection.Reason != "" || pvConf.Cases[0].PluginSelection.SearchBoundary == nil || len(pvConf.Blockers) != 0 {
		t.Fatalf("confirmed unresolved preview = %+v", pvConf)
	}
	if ran := s.runAnswering("y\n", "--json", "1", "run", confirmedUnresPlan); ran.exit != 0 || replay.runs() != 1 {
		t.Fatalf("confirmed unresolved run: exit=%d runs=%d\n%s%s", ran.exit, replay.runs(), ran.stdout, ran.stderr)
	}

	s.writeFile("plug/.claude-plugin/plugin.json", `{"name":"plug-one"}`, 0o600)
	s.writeFile("plug/skills/alpha/SKILL.md", "---\nname: alpha\n---\nAlpha.\n", 0o600)
	s.writeFile("plug/agents/verifier.md", "---\nname: verifier\n---\nVerifier.\n", 0o600)
	s.writeFile("plug/evals/inf/case.yaml", `schema_version: "1.1"
name: inf-case
runs: 1
execution:
  prompt: Answer Veloria.
graders:
  - name: answer
    type: regex
    pattern: Port Amsel
`, 0o600)
	s.writeFile("plug/evals/sf/case.yaml", `schema_version: "1.1"
name: sf-case
runs: 1
execution:
  prompt: Answer Veloria.
graders:
  - name: answer
    type: regex
    pattern: Port Amsel
`, 0o600)
	s.writeFile("plug/evals/none/case.yaml", `schema_version: "1.1"
name: none-case
runs: 1
plugins: []
execution:
  prompt: Answer Veloria.
graders:
  - name: answer
    type: regex
    pattern: Port Amsel
`, 0o600)
	s.writeFile("plug/evals/decl/case.yaml", `schema_version: "1.1"
name: decl-case
runs: 1
plugins:
  - ../..
execution:
  prompt: Answer Veloria.
graders:
  - name: answer
    type: regex
    pattern: Port Amsel
`, 0o600)

	plugPlan := s.writePlan("plug-sf.json", `{
  "version": 1,
  "suites": {"pe": {"format": "plugin-evals", "file": "plug/evals", "sourceRoot": "plug", "skillFreeCases": ["sf-case"]}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1", "turnLimit": "use-time-limit"}}
}`)
	var pvPlug implicitPluginPreview
	decodeData(t, mustPreview(t, s, plugPlan), &pvPlug)
	var sfPairPlugins int
	for _, p := range pvPlug.Pairings {
		if p.Case == "pe:sf-case" {
			sfPairPlugins = len(p.Plugins)
			if sfPairPlugins != 1 || p.Plugins[0].Selection != "inferred" || p.Plugins[0].Loaded {
				t.Fatalf("skillFreeCases inside enclosing plugin must still surface inferred plugin: %+v", p.Plugins)
			}
		}
	}
	if sfPairPlugins != 1 {
		t.Fatalf("missing sf-case pairing")
	}
	for _, b := range pvPlug.Blockers {
		if b.Case == "pe:sf-case" || b.Case == "pe:none-case" {
			t.Fatalf("unexpected blocker on skill-free case: %+v", b)
		}
	}

	envSkill, resSkill := s.runJSON("preview", plugPlan, "--skill", "alpha")
	if resSkill.exit != 0 || !envSkill.OK {
		t.Fatalf("--skill alpha failed: %+v", resSkill)
	}
	var pvSkill implicitPluginPreview
	decodeData(t, envSkill, &pvSkill)
	gotSkillCases := make([]string, 0, len(pvSkill.Cases))
	for _, c := range pvSkill.Cases {
		gotSkillCases = append(gotSkillCases, c.Case)
	}
	if !slices.Equal(gotSkillCases, []string{"pe:decl-case", "pe:inf-case"}) {
		t.Fatalf("--skill alpha matched %v, want [pe:decl-case pe:inf-case]", gotSkillCases)
	}

	envAgent, resAgent := s.runJSON("preview", plugPlan, "--agent", "verifier")
	if resAgent.exit != 0 || !envAgent.OK {
		t.Fatalf("--agent verifier failed: %+v", resAgent)
	}
	var pvAgent implicitPluginPreview
	decodeData(t, envAgent, &pvAgent)
	gotAgentCases := make([]string, 0, len(pvAgent.Cases))
	for _, c := range pvAgent.Cases {
		gotAgentCases = append(gotAgentCases, c.Case)
	}
	if !slices.Equal(gotAgentCases, []string{"pe:decl-case", "pe:inf-case"}) {
		t.Fatalf("--agent verifier matched %v, want [pe:decl-case pe:inf-case]", gotAgentCases)
	}

	envSF, resSF := s.runJSON("preview", plugPlan, "--skill", "alpha", "--case", "pe:sf-case")
	expectError(t, envSF, resSF, 2, "selection_empty")

	sfRun := s.runAnswering("y\n", "--json", "1", "run", plugPlan, "--case", "pe:sf-case")
	if sfRun.exit != 0 {
		t.Fatalf("skillFreeCases filtered run: exit=%d\n%s%s", sfRun.exit, sfRun.stdout, sfRun.stderr)
	}
	batchID := decodeResult(t, sfRun.stdout).Batch
	if shown := s.run("--json", "1", "show", batchID); shown.exit != 0 {
		t.Fatalf("show batch: exit=%d\n%s%s", shown.exit, shown.stdout, shown.stderr)
	}
	savedPlanPath := filepath.Join(s.env["EVALSPAN_HOME"], "batches", batchID, "plan.json")
	savedBytes, err := os.ReadFile(savedPlanPath)
	if err != nil {
		t.Fatal(err)
	}
	var rawPlan map[string]any
	if err := json.Unmarshal(savedBytes, &rawPlan); err != nil {
		t.Fatal(err)
	}
	for _, suiteAny := range rawPlan["suites"].([]any) {
		suiteMap := suiteAny.(map[string]any)
		delete(suiteMap, "sourceRoot")
		delete(suiteMap, "skillFreeCases")
	}
	for _, caseAny := range rawPlan["cases"].([]any) {
		caseMap := caseAny.(map[string]any)
		delete(caseMap, "pluginSelection")
	}
	legacyJSON, err := json.MarshalIndent(rawPlan, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(savedPlanPath, append(legacyJSON, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	if legacyShow := s.run("--json", "1", "show", batchID); legacyShow.exit != 0 {
		t.Fatalf("legacy pre-313 plan.json must remain readable: exit=%d\n%s%s", legacyShow.exit, legacyShow.stdout, legacyShow.stderr)
	}

	tamperPlan := func(name string, mutate func(map[string]any)) {
		t.Helper()
		var copyPlan map[string]any
		if err := json.Unmarshal(savedBytes, &copyPlan); err != nil {
			t.Fatal(err)
		}
		mutate(copyPlan)
		out, err := json.MarshalIndent(copyPlan, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(savedPlanPath, append(out, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
		if badShow := s.run("--json", "1", "show", batchID); badShow.exit == 0 {
			t.Fatalf("%s: tampered plan.json must fail show: %s", name, badShow.stdout)
		}
	}
	tamperPlan("bogus status", func(m map[string]any) {
		m["cases"].([]any)[0].(map[string]any)["pluginSelection"].(map[string]any)["status"] = "bogus-status"
	})
	tamperPlan("null searchBoundary", func(m map[string]any) {
		m["cases"].([]any)[0].(map[string]any)["pluginSelection"].(map[string]any)["searchBoundary"] = nil
	})
	tamperPlan("declared-none with searchBoundary", func(m map[string]any) {
		delete(m["suites"].([]any)[0].(map[string]any), "skillFreeCases")
		m["cases"].([]any)[0].(map[string]any)["pluginSelection"].(map[string]any)["status"] = "declared-none"
	})
	tamperPlan("confirmed-skill-free missing from skillFreeCases", func(m map[string]any) {
		delete(m["suites"].([]any)[0].(map[string]any), "skillFreeCases")
	})
	if err := os.WriteFile(savedPlanPath, savedBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	sfEmptyPlan := s.writePlan("plug-sf-empty.json", `{
  "version": 1,
  "suites": {"pe": {"format": "plugin-evals", "file": "plug/evals/none/case.yaml", "sourceRoot": "plug", "skillFreeCases": ["none-case"]}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1", "turnLimit": "use-time-limit"}}
}`)
	var pvSFEmpty implicitPluginPreview
	decodeData(t, mustPreview(t, s, sfEmptyPlan), &pvSFEmpty)
	if pvSFEmpty.Cases[0].PluginSelection.Status != "confirmed-skill-free" || pvSFEmpty.Cases[0].PluginSelection.SearchBoundary != nil || len(pvSFEmpty.Blockers) != 0 {
		t.Fatalf("skillFreeCases on plugins: [] = %+v", pvSFEmpty)
	}

	binDir := filepath.Join(s.dir, "fake-claude-bin")
	s.writeFile("fake-claude-bin/claude", `#!/bin/sh
case "$1" in
--version) echo "2.1.351 (Claude Code)"; exit 0 ;;
auth) echo '{"loggedIn":true,"authMethod":"claude.ai","subscriptionType":"pro","apiProvider":"firstParty"}'; exit 0 ;;
*) exit 2 ;;
esac
`, 0o700)
	origPath := s.env["PATH"]
	s.env["PATH"] = binDir + ":" + origPath
	t.Cleanup(func() { s.env["PATH"] = origPath })
	ccNoDenyPlan := s.writePlan("cc-no-deny.json", `{
  "version": 1,
  "suites": {"pe": {"format": "plugin-evals", "file": "plug/evals/inf/case.yaml", "sourceRoot": "plug"}},
  "targets": {"cc": {"adapter": "claude-code", "model": "claude-sonnet-4-6"}}
}`)
	var pvCC struct {
		Denied  []string `json:"denied"`
		Targets []struct {
			ToolsGranted string `json:"toolsGranted"`
		} `json:"targets"`
	}
	decodeData(t, mustPreview(t, s, ccNoDenyPlan), &pvCC)
	s.env["PATH"] = origPath
	plugRoot := filepath.Join(s.dir, "plug")
	if slices.Contains(pvCC.Denied, plugRoot) {
		t.Fatalf("enclosing plugin root %s must never be added to denied: %v", plugRoot, pvCC.Denied)
	}
	if !slices.Contains(pvCC.Denied, filepath.Join(plugRoot, "evals/inf")) {
		t.Fatalf("suite dir should still be denied: %v", pvCC.Denied)
	}
	if strings.Contains(pvCC.Targets[0].ToolsGranted, "Skill") {
		t.Fatalf("inferred plugin must not implicitly grant Skill: %q", pvCC.Targets[0].ToolsGranted)
	}

	genPlanInf := s.writePlan("gen-inf.json", `{
  "version": 1,
  "suites": {"pe": {"format": "plugin-evals", "file": "plug/evals/inf/case.yaml", "sourceRoot": "plug"}},
  "targets": {
    "cand": {"adapter": "replay", "model": "replay-model-1", "turnLimit": "use-time-limit", "skills": {"alpha": {"path": "plug/skills/alpha"}}},
    "zero": {"adapter": "replay", "model": "replay-model-1", "turnLimit": "use-time-limit"}
  },
  "comparisons": [
    {"candidate": "cand", "change": "skill-availability", "baseline": {"removeSkill": "alpha"}},
    {"candidate": "cand", "change": "all-skills-availability", "baseline": {"removeAllSkills": true}}
  ]
}`)
	var pvGenInf implicitPluginPreview
	decodeData(t, mustPreview(t, s, genPlanInf), &pvGenInf)
	if len(pvGenInf.Blockers) != 1 || pvGenInf.Blockers[0].Target != "zero" || pvGenInf.Blockers[0].Field != "plugins" {
		t.Fatalf("generated baseline for inferred case must not block while ordinary zero blocks: %+v", pvGenInf.Blockers)
	}

	genPlanInfRun := s.writePlan("gen-inf-run.json", `{
  "version": 1,
  "suites": {"pe": {"format": "plugin-evals", "file": "plug/evals/inf/case.yaml", "sourceRoot": "plug"}},
  "targets": {
    "cand": {"adapter": "replay", "model": "replay-model-1", "turnLimit": "use-time-limit", "skills": {"alpha": {"path": "plug/skills/alpha"}}}
  },
  "comparisons": [
    {"candidate": "cand", "change": "skill-availability", "baseline": {"removeSkill": "alpha"}},
    {"candidate": "cand", "change": "all-skills-availability", "baseline": {"removeAllSkills": true}}
  ]
}`)
	if ran := s.runAnswering("y\n", "--json", "1", "run", genPlanInfRun); ran.exit != 0 {
		t.Fatalf("generated baseline run for inferred case: exit=%d\n%s%s", ran.exit, ran.stdout, ran.stderr)
	}

	genPlanUnres := s.writePlan("gen-unres.json", `{
  "version": 1,
  "suites": {"pe": {"format": "plugin-evals", "file": "unresolved/c1/case.yaml"}},
  "targets": {
    "cand": {"adapter": "replay", "model": "replay-model-1", "turnLimit": "use-time-limit", "skills": {"alpha": {"path": "plug/skills/alpha"}}},
    "zero": {"adapter": "replay", "model": "replay-model-1", "turnLimit": "use-time-limit"}
  },
  "comparisons": [
    {"candidate": "cand", "change": "skill-availability", "baseline": {"removeSkill": "alpha"}},
    {"candidate": "cand", "change": "all-skills-availability", "baseline": {"removeAllSkills": true}}
  ]
}`)
	var pvGenUnres implicitPluginPreview
	decodeData(t, mustPreview(t, s, genPlanUnres), &pvGenUnres)
	blockedTargets := make([]string, 0, len(pvGenUnres.Blockers))
	for _, b := range pvGenUnres.Blockers {
		blockedTargets = append(blockedTargets, b.Target)
	}
	slices.Sort(blockedTargets)
	if !slices.Equal(blockedTargets, []string{"cand", "zero"}) {
		t.Fatalf("unresolved comparison blockers = %v, want [cand zero] (generated baselines must not block)", blockedTargets)
	}

	s.writeFile("native/suite.json", `{"version":1,"evals":[{"id":1,"prompt":"Hi","checks":[{"name":"c","type":"regex","pattern":"Hi"}]}]}`, 0o600)
	badSkillFree := []struct {
		name string
		plan string
	}{
		{"native suite", `{"version":1,"suites":{"n":{"format":"evalspan","file":"native/suite.json","skillFreeCases":["1"]}},"targets":{"main":{"adapter":"replay","model":"replay-model-1"}}}`},
		{"null", `{"version":1,"suites":{"pe":{"format":"plugin-evals","file":"plug/evals","sourceRoot":"plug","skillFreeCases":null}},"targets":{"main":{"adapter":"replay","model":"replay-model-1"}}}`},
		{"empty list", `{"version":1,"suites":{"pe":{"format":"plugin-evals","file":"plug/evals","sourceRoot":"plug","skillFreeCases":[]}},"targets":{"main":{"adapter":"replay","model":"replay-model-1"}}}`},
		{"blank entry", `{"version":1,"suites":{"pe":{"format":"plugin-evals","file":"plug/evals","sourceRoot":"plug","skillFreeCases":["  "]}},"targets":{"main":{"adapter":"replay","model":"replay-model-1"}}}`},
		{"duplicate", `{"version":1,"suites":{"pe":{"format":"plugin-evals","file":"plug/evals","sourceRoot":"plug","skillFreeCases":["sf-case","sf-case"]}},"targets":{"main":{"adapter":"replay","model":"replay-model-1"}}}`},
		{"unknown", `{"version":1,"suites":{"pe":{"format":"plugin-evals","file":"plug/evals","sourceRoot":"plug","skillFreeCases":["ghost"]}},"targets":{"main":{"adapter":"replay","model":"replay-model-1"}}}`},
		{"unselected", `{"version":1,"suites":{"pe":{"format":"plugin-evals","file":"plug/evals","sourceRoot":"plug","cases":["inf-case"],"skillFreeCases":["sf-case"]}},"targets":{"main":{"adapter":"replay","model":"replay-model-1"}}}`},
		{"explicit plugins", `{"version":1,"suites":{"pe":{"format":"plugin-evals","file":"plug/evals","sourceRoot":"plug","skillFreeCases":["decl-case"]}},"targets":{"main":{"adapter":"replay","model":"replay-model-1"}}}`},
	}
	for _, tc := range badSkillFree {
		t.Run("bad-skillFreeCases/"+tc.name, func(t *testing.T) {
			p := s.writePlan("bad-sf.json", tc.plan)
			env, res := s.runJSON("preview", p)
			expectError(t, env, res, 2, "plan_invalid")
		})
	}
}

func TestPluginEvalsImplicitBoundaryFilterAndSavedStrictnessEdgeCases(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newReplayAdapter("replay", answerEvents("Port Amsel"), "", 0)
	replay.register("replay")

	mkdirRel := func(rel string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(s.dir, rel), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	writeGitDir := func(rel string) {
		s.writeFile(rel+"/.git/HEAD", "ref: refs/heads/main\n", 0o600)
		mkdirRel(rel + "/.git/objects")
		mkdirRel(rel + "/.git/refs")
	}
	writeSimpleCase := func(rel, name, extra string) {
		s.writeFile(rel, `schema_version: "1.1"
name: `+name+`
runs: 1
`+extra+`execution:
  prompt: Answer Veloria.
graders:
  - name: answer
    type: regex
    pattern: Port Amsel
`, 0o600)
	}

	writeGitDir("nested/repo")
	s.writeFile("nested/repo/.claude-plugin/plugin.json", `{"name":"outer-plugin"}`, 0o600)
	writeGitDir("nested/repo/evals/subrepo")
	writeSimpleCase("nested/repo/evals/subrepo/c1/case.yaml", "inner-unres", "")
	s.writeFile("nested/repo/evals/subrepo/inner/.claude-plugin/plugin.json", `{"name":"inner-plugin"}`, 0o600)
	writeSimpleCase("nested/repo/evals/subrepo/inner/c2/case.yaml", "inner-inf", "")
	nestedFolderPlan := s.writePlan("nested/repo/plan-folder.json", `{
  "version": 1,
  "suites": {"pe": {"format": "plugin-evals", "file": "evals"}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1", "turnLimit": "use-time-limit"}}
}`)
	var pvNested implicitPluginPreview
	decodeData(t, mustPreview(t, s, nestedFolderPlan), &pvNested)
	subrepoReal := filepath.Join(s.dir, "nested/repo/evals/subrepo")
	byCase := map[string]struct {
		status   string
		kind     string
		boundary string
		plugins  int
		plugin   string
	}{}
	for i, cs := range pvNested.Cases {
		entry := struct {
			status   string
			kind     string
			boundary string
			plugins  int
			plugin   string
		}{
			status:  cs.PluginSelection.Status,
			plugins: len(pvNested.Pairings[i].Plugins),
		}
		if cs.PluginSelection.SearchBoundary != nil {
			entry.kind = cs.PluginSelection.SearchBoundary.Kind
			entry.boundary = cs.PluginSelection.SearchBoundary.Path
		}
		if len(pvNested.Pairings[i].Plugins) > 0 {
			entry.plugin = pvNested.Pairings[i].Plugins[0].Name
		}
		byCase[cs.Case] = entry
	}
	if got := byCase["pe:inner-unres"]; got.status != "unresolved" || got.kind != "repository" || got.boundary != subrepoReal || got.plugins != 0 {
		t.Fatalf("nested git case must stop at nested repo, got %+v (want boundary %s)", got, subrepoReal)
	}
	if got := byCase["pe:inner-inf"]; got.status != "inferred" || got.kind != "repository" || got.boundary != subrepoReal || got.plugin != "inner-plugin" {
		t.Fatalf("inferred case inside nested repo must report nested repo boundary, got %+v (want boundary %s)", got, subrepoReal)
	}

	nestedOverridePlan := s.writePlan("nested/repo/plan-sr.json", `{
  "version": 1,
  "suites": {"pe": {"format": "plugin-evals", "file": "evals/subrepo/c1/case.yaml", "sourceRoot": "."}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1", "turnLimit": "use-time-limit"}}
}`)
	var pvOverride implicitPluginPreview
	decodeData(t, mustPreview(t, s, nestedOverridePlan), &pvOverride)
	if pvOverride.Cases[0].PluginSelection.Status != "inferred" || pvOverride.Cases[0].PluginSelection.SearchBoundary.Kind != "sourceRoot" || pvOverride.Pairings[0].Plugins[0].Name != "outer-plugin" {
		t.Fatalf("explicit sourceRoot must override nested git boundary: %+v", pvOverride)
	}

	writeGitDir("symnested/repo")
	s.writeFile("symnested/repo/.claude-plugin/plugin.json", `{"name":"outer-sym"}`, 0o600)
	writeGitDir("symnested/repo/sub")
	writeSimpleCase("symnested/repo/sub/evals/c1/case.yaml", "sym-inner", "")
	if err := os.Symlink(filepath.Join(s.dir, "symnested/repo/sub/evals"), filepath.Join(s.dir, "symnested/repo/evals-link")); err != nil {
		t.Fatal(err)
	}
	symNestedPlan := s.writePlan("symnested/repo/plan.json", `{
  "version": 1,
  "suites": {"pe": {"format": "plugin-evals", "file": "evals-link/c1/case.yaml"}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1", "turnLimit": "use-time-limit"}}
}`)
	var pvSymNested implicitPluginPreview
	decodeData(t, mustPreview(t, s, symNestedPlan), &pvSymNested)
	if pvSymNested.Cases[0].PluginSelection.Status != "unresolved" || pvSymNested.Cases[0].PluginSelection.SearchBoundary.Path != filepath.Join(s.dir, "symnested/repo/sub") || len(pvSymNested.Pairings[0].Plugins) != 0 {
		t.Fatalf("intra-repo symlink into nested git repo must stop at nested repo: %+v", pvSymNested)
	}

	writeGitDir("symplan/repo")
	s.writeFile("symplan/repo/.claude-plugin/plugin.json", `{"name":"symplan-plugin"}`, 0o600)
	writeSimpleCase("symplan/repo/evals/c1/case.yaml", "rel-case", "")
	writeGitDir("symplan/outside")
	s.writeFile("symplan/outside/.claude-plugin/plugin.json", `{"name":"outside-plugin"}`, 0o600)
	writeSimpleCase("symplan/outside/c2/case.yaml", "escaped-case", "")
	if err := os.Symlink(filepath.Join(s.dir, "symplan/outside/c2"), filepath.Join(s.dir, "symplan/repo/evals/escaped-link")); err != nil {
		t.Fatal(err)
	}
	mkdirRel("symplan/other/plans")
	if err := os.Symlink(filepath.Join(s.dir, "symplan/other/plans"), filepath.Join(s.dir, "symplan/repo/plans")); err != nil {
		t.Fatal(err)
	}
	symPlanOK := s.writePlan("symplan/repo/plans/plan-ok.json", `{
  "version": 1,
  "suites": {"pe": {"format": "plugin-evals", "file": "../evals/c1"}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1", "turnLimit": "use-time-limit"}}
}`)
	var pvSymPlan implicitPluginPreview
	decodeData(t, mustPreview(t, s, symPlanOK), &pvSymPlan)
	if pvSymPlan.Cases[0].PluginSelection.Status != "inferred" || pvSymPlan.Cases[0].PluginSelection.SearchBoundary.Path != filepath.Join(s.dir, "symplan/repo") || pvSymPlan.Pairings[0].Plugins[0].Name != "symplan-plugin" {
		t.Fatalf("symlinked planDir with .. suite file must infer repo plugin: %+v", pvSymPlan)
	}
	symPlanEsc := s.writePlan("symplan/repo/plans/plan-esc.json", `{
  "version": 1,
  "suites": {"pe": {"format": "plugin-evals", "file": "../evals/escaped-link"}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1", "turnLimit": "use-time-limit"}}
}`)
	var pvSymPlanEsc implicitPluginPreview
	decodeData(t, mustPreview(t, s, symPlanEsc), &pvSymPlanEsc)
	if pvSymPlanEsc.Cases[0].PluginSelection.Status != "unresolved" || pvSymPlanEsc.Cases[0].PluginSelection.SearchBoundary.Path != filepath.Join(s.dir, "symplan/repo") || len(pvSymPlanEsc.Pairings[0].Plugins) != 0 {
		t.Fatalf("symlinked planDir with escaping suite symlink must stop at repo: %+v", pvSymPlanEsc)
	}

	writeGitDir("dangdir/repo")
	s.writeFile("dangdir/repo/.claude-plugin/plugin.json", `{"name":"outer-valid"}`, 0o600)
	writeSimpleCase("dangdir/repo/sub/evals/c1/case.yaml", "dang-case", "")
	if err := os.Symlink(filepath.Join(s.dir, "dangdir/missing-target"), filepath.Join(s.dir, "dangdir/repo/sub/.claude-plugin")); err != nil {
		t.Fatal(err)
	}
	dangPlan := s.writePlan("dangdir/repo/plan.json", `{
  "version": 1,
  "suites": {"pe": {"format": "plugin-evals", "file": "sub/evals/c1/case.yaml"}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1", "turnLimit": "use-time-limit"}}
}`)
	envDang, resDang := s.runJSON("preview", dangPlan)
	expectError(t, envDang, resDang, 2, "case_invalid")

	mkdirRel("dangdir/outside-meta")
	if err := os.Remove(filepath.Join(s.dir, "dangdir/repo/sub/.claude-plugin")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(s.dir, "dangdir/outside-meta"), filepath.Join(s.dir, "dangdir/repo/sub/.claude-plugin")); err != nil {
		t.Fatal(err)
	}
	envEscDir, resEscDir := s.runJSON("preview", dangPlan)
	expectError(t, envEscDir, resEscDir, 2, "case_invalid")

	s.writeFile("dangdir/repo/sub/real-meta/plugin.json", `{"name":"internal-link-plugin"}`, 0o600)
	if err := os.Remove(filepath.Join(s.dir, "dangdir/repo/sub/.claude-plugin")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real-meta", filepath.Join(s.dir, "dangdir/repo/sub/.claude-plugin")); err != nil {
		t.Fatal(err)
	}
	var pvIntLink implicitPluginPreview
	decodeData(t, mustPreview(t, s, dangPlan), &pvIntLink)
	if pvIntLink.Cases[0].PluginSelection.Status != "inferred" || pvIntLink.Pairings[0].Plugins[0].Name != "internal-link-plugin" {
		t.Fatalf("internal .claude-plugin symlink must succeed: %+v", pvIntLink)
	}

	s.writeFile("declreg/badplug/.claude-plugin", "not-a-dir\n", 0o600)
	writeSimpleCase("declreg/c1/case.yaml", "decl-reg", "plugins:\n  - ../badplug\n")
	declRegPlan := s.writePlan("declreg/plan.json", `{
  "version": 1,
  "suites": {"pe": {"format": "plugin-evals", "file": "c1/case.yaml"}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1", "turnLimit": "use-time-limit"}}
}`)
	envDeclReg, resDeclReg := s.runJSON("preview", declRegPlan)
	expectError(t, envDeclReg, resDeclReg, 2, "case_invalid")
	if err := os.Remove(filepath.Join(s.dir, "declreg/badplug/.claude-plugin")); err != nil {
		t.Fatal(err)
	}
	var pvDeclOK implicitPluginPreview
	decodeData(t, mustPreview(t, s, declRegPlan), &pvDeclOK)
	if pvDeclOK.Cases[0].PluginSelection.Status != "declared" || pvDeclOK.Pairings[0].Plugins[0].Name != "badplug" {
		t.Fatalf("declared plugin without .claude-plugin must succeed: %+v", pvDeclOK)
	}

	s.writeFile("flt/plug/.claude-plugin/plugin.json", `{"name":"flt-plug"}`, 0o600)
	s.writeFile("flt/plug/skills/alpha/SKILL.md", "---\nname: alpha\n---\nAlpha.\n", 0o600)
	s.writeFile("flt/plug/agents/verifier.md", "---\nname: verifier\n---\nVerifier.\n", 0o600)
	writeSimpleCase("flt/plug/evals/sf/case.yaml", "sf-only", "")
	writeSimpleCase("flt/plug/evals/none/case.yaml", "none-only", "plugins: []\n")
	writeSimpleCase("flt/plug/evals/inf/case.yaml", "inf-only", "")

	sfOnlySkillPlan := s.writePlan("flt/sf-skill.json", `{
  "version": 1,
  "suites": {"pe": {"format": "plugin-evals", "file": "plug/evals/sf/case.yaml", "sourceRoot": "plug", "skillFreeCases": ["sf-only"]}},
  "targets": {"t1": {"adapter": "replay", "model": "replay-model-1", "turnLimit": "use-time-limit", "skills": {"alpha": {"path": "plug/skills/alpha", "files": []}}}}
}`)
	envSFSkill, resSFSkill := s.runJSON("preview", sfOnlySkillPlan, "--skill", "alpha")
	expectError(t, envSFSkill, resSFSkill, 2, "selection_empty")

	noneOnlySkillPlan := s.writePlan("flt/none-skill.json", `{
  "version": 1,
  "suites": {"pe": {"format": "plugin-evals", "file": "plug/evals/none/case.yaml", "sourceRoot": "plug"}},
  "targets": {"t1": {"adapter": "replay", "model": "replay-model-1", "turnLimit": "use-time-limit", "skills": {"alpha": {"path": "plug/skills/alpha", "files": []}}}}
}`)
	envNoneSkill, resNoneSkill := s.runJSON("preview", noneOnlySkillPlan, "--skill", "alpha")
	expectError(t, envNoneSkill, resNoneSkill, 2, "selection_empty")

	sfOnlyAgentPlan := s.writePlan("flt/sf-agent.json", `{
  "version": 1,
  "suites": {"pe": {"format": "plugin-evals", "file": "plug/evals/sf/case.yaml", "sourceRoot": "plug", "skillFreeCases": ["sf-only"]}},
  "targets": {"t1": {"adapter": "replay", "model": "replay-model-1", "turnLimit": "use-time-limit", "agents": {"verifier": {"definition": "plug/agents/verifier.md", "allow": ["Read"]}}}}
}`)
	envSFAgent, resSFAgent := s.runJSON("preview", sfOnlyAgentPlan, "--agent", "verifier")
	expectError(t, envSFAgent, resSFAgent, 2, "selection_empty")

	infOnlyPlan := s.writePlan("flt/inf-only.json", `{
  "version": 1,
  "suites": {"pe": {"format": "plugin-evals", "file": "plug/evals/inf/case.yaml", "sourceRoot": "plug"}},
  "targets": {"t1": {"adapter": "replay", "model": "replay-model-1", "turnLimit": "use-time-limit", "skills": {"alpha": {"path": "plug/skills/alpha", "files": []}}, "agents": {"verifier": {"definition": "plug/agents/verifier.md", "allow": ["Read"]}}}}
}`)
	if env, res := s.runJSON("preview", infOnlyPlan, "--skill", "alpha"); res.exit != 0 || !env.OK {
		t.Fatalf("inferred control --skill alpha failed: %+v", res)
	}
	if env, res := s.runJSON("preview", infOnlyPlan, "--agent", "verifier"); res.exit != 0 || !env.OK {
		t.Fatalf("inferred control --agent verifier failed: %+v", res)
	}

	s.writeFile("flt/agplug/.claude-plugin/plugin.json", `{"name":"ag-only-plug"}`, 0o600)
	s.writeFile("flt/agplug/agents/verifier.md", "---\nname: verifier\n---\nVerifier.\n", 0o600)
	writeSimpleCase("flt/agplug/evals/c1/case.yaml", "ag-case", "")
	s.writeFile("flt/nat/suite.json", `{"version":1,"evals":[{"id":1,"prompt":"Answer Veloria.","checks":[{"name":"a","type":"regex","pattern":"Port Amsel"}]}]}`, 0o600)
	agPlusNatPlan := s.writePlan("flt/ag-nat.json", `{
  "version": 1,
  "suites": {
    "pe": {"format": "plugin-evals", "file": "agplug/evals/c1/case.yaml", "sourceRoot": "agplug"},
    "nat": {"format": "evalspan", "file": "nat/suite.json"}
  },
  "targets": {
    "t1": {
      "adapter": "replay",
      "model": "replay-model-1",
      "turnLimit": "use-time-limit",
      "skills": {"alpha": {"path": "plug/skills/alpha", "files": []}},
      "agents": {"verifier": {"definition": "agplug/agents/verifier.md", "allow": ["Read"]}}
    }
  }
}`)
	envAgNat, resAgNat := s.runJSON("preview", agPlusNatPlan, "--skill", "alpha")
	if resAgNat.exit != 0 || !envAgNat.OK {
		t.Fatalf("agents-only plugin must not break --skill on sibling native case: %+v", resAgNat)
	}
	var pvAgNat implicitPluginPreview
	decodeData(t, envAgNat, &pvAgNat)
	foundNat := false
	for _, c := range pvAgNat.Cases {
		if c.Case == "nat:1" {
			foundNat = true
			break
		}
	}
	if !foundNat {
		t.Fatalf("native case missing from --skill alpha preview: %+v", pvAgNat.Cases)
	}
	envAgNatMiss, resAgNatMiss := s.runJSON("preview", agPlusNatPlan, "--skill", "missing")
	expectError(t, envAgNatMiss, resAgNatMiss, 2, "selection_empty")

	sfRun := s.runAnswering("y\n", "--json", "1", "run", sfOnlySkillPlan)
	if sfRun.exit != 0 {
		t.Fatalf("sfOnly run: exit=%d\n%s%s", sfRun.exit, sfRun.stdout, sfRun.stderr)
	}
	batchID := decodeResult(t, sfRun.stdout).Batch
	savedPlanPath := filepath.Join(s.env["EVALSPAN_HOME"], "batches", batchID, "plan.json")
	savedBytes, err := os.ReadFile(savedPlanPath)
	if err != nil {
		t.Fatal(err)
	}
	checkTamper := func(name string, mutate func(map[string]any)) {
		t.Helper()
		var m map[string]any
		if err := json.Unmarshal(savedBytes, &m); err != nil {
			t.Fatal(err)
		}
		mutate(m)
		out, err := json.MarshalIndent(m, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(savedPlanPath, append(out, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
		if bad := s.run("--json", "1", "show", batchID); bad.exit == 0 {
			t.Fatalf("%s: tampered plan.json must fail show: %s", name, bad.stdout)
		}
	}
	checkTamper("skillFreeCases without pluginSelection", func(m map[string]any) {
		delete(m["cases"].([]any)[0].(map[string]any), "pluginSelection")
	})
	checkTamper("searchBoundary sourceRoot without suite.sourceRoot", func(m map[string]any) {
		delete(m["suites"].([]any)[0].(map[string]any), "sourceRoot")
	})
	checkTamper("suite.sourceRoot with repository searchBoundary", func(m map[string]any) {
		m["cases"].([]any)[0].(map[string]any)["pluginSelection"].(map[string]any)["searchBoundary"].(map[string]any)["kind"] = "repository"
	})
	checkTamper("empty skillFreeCases array on plugin-evals suite", func(m map[string]any) {
		m["suites"].([]any)[0].(map[string]any)["skillFreeCases"] = []any{}
		m["cases"].([]any)[0].(map[string]any)["pluginSelection"].(map[string]any)["status"] = "inferred"
	})
	if err := os.WriteFile(savedPlanPath, savedBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if okShow := s.run("--json", "1", "show", batchID); okShow.exit != 0 {
		t.Fatalf("restored plan.json must pass show: %s%s", okShow.stdout, okShow.stderr)
	}

	natPlan := s.writePlan("flt/nat-only.json", `{
  "version": 1,
  "suites": {"nat": {"format": "evalspan", "file": "nat/suite.json"}},
  "targets": {"t1": {"adapter": "replay", "model": "replay-model-1"}}
}`)
	natRun := s.runAnswering("y\n", "--json", "1", "run", natPlan)
	if natRun.exit != 0 {
		t.Fatalf("nat run: exit=%d\n%s%s", natRun.exit, natRun.stdout, natRun.stderr)
	}
	natBatchID := decodeResult(t, natRun.stdout).Batch
	natSavedPath := filepath.Join(s.env["EVALSPAN_HOME"], "batches", natBatchID, "plan.json")
	natSavedBytes, err := os.ReadFile(natSavedPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		key  string
		val  any
	}{
		{"native empty sourceRoot", "sourceRoot", ""},
		{"native empty skillFreeCases", "skillFreeCases", []any{}},
	} {
		var m map[string]any
		if err := json.Unmarshal(natSavedBytes, &m); err != nil {
			t.Fatal(err)
		}
		m["suites"].([]any)[0].(map[string]any)[tc.key] = tc.val
		out, err := json.MarshalIndent(m, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(natSavedPath, append(out, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
		if bad := s.run("--json", "1", "show", natBatchID); bad.exit == 0 {
			t.Fatalf("%s: tampered native plan.json must fail show: %s", tc.name, bad.stdout)
		}
	}
	if err := os.WriteFile(natSavedPath, natSavedBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if okNat := s.run("--json", "1", "show", natBatchID); okNat.exit != 0 {
		t.Fatalf("restored native plan.json must pass show: %s%s", okNat.stdout, okNat.stderr)
	}
}
