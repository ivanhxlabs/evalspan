package e2e

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestPlanComparisonsValidationAndPreview(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newReplayAdapter("replay", answerEvents("Port Amsel"), "", 0)
	replay.register("replay")
	s.writeSuite("evals/geo.json", oneCaseSuite)
	s.writeFile("skills/v1/SKILL.md", "---\nname: helper\n---\nVersion 1\n", 0o600)
	s.writeFile("skills/v2/SKILL.md", "---\nname: helper\n---\nVersion 2\n", 0o600)

	validPlan := s.writePlan("plan.json", `{
	  "version": 1,
	  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
	  "defaults": {"adapter": "replay", "model": "replay-model-1"},
	  "targets": {
	    "alpha": {"skills": {"helper": {"path": "skills/v1"}}},
	    "beta": {"skills": {"helper": {"path": "skills/v2"}}}
	  },
	  "comparisons": [
	    {"baseline": "alpha", "candidate": "beta", "change": "skill-revision"}
	  ]
	}`)

	env, res := s.runJSON("preview", validPlan)
	if res.exit != 0 || !env.OK {
		t.Fatalf("preview valid plan: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
	}
	var pv struct {
		Comparisons []struct {
			Baseline  string `json:"baseline"`
			Candidate string `json:"candidate"`
			Change    string `json:"change"`
		} `json:"comparisons"`
	}
	decodeData(t, env, &pv)
	if len(pv.Comparisons) != 1 || pv.Comparisons[0].Baseline != "alpha" || pv.Comparisons[0].Candidate != "beta" || pv.Comparisons[0].Change != "skill-revision" {
		t.Fatalf("preview comparisons = %+v", pv.Comparisons)
	}
	plain := s.run("preview", validPlan)
	if plain.exit != 0 || !strings.Contains(plain.stdout, "alpha") || !strings.Contains(plain.stdout, "beta") || !strings.Contains(plain.stdout, "skill-revision") {
		t.Errorf("plain preview missing comparison:\n%s", plain.stdout)
	}

	filteredEnv, filteredRes := s.runJSON("preview", validPlan, "--target", "alpha")
	if filteredRes.exit != 0 || !filteredEnv.OK {
		t.Fatalf("preview --target alpha: exit %d\n%s", filteredRes.exit, filteredRes.stdout)
	}
	var pvFiltered struct {
		Comparisons []json.RawMessage `json:"comparisons"`
	}
	decodeData(t, filteredEnv, &pvFiltered)
	if len(pvFiltered.Comparisons) != 0 {
		t.Errorf("preview --target alpha kept comparison without candidate: %+v", pvFiltered.Comparisons)
	}

	bothEnv, bothRes := s.runJSON("preview", validPlan, "--target", "alpha", "--target", "beta")
	if bothRes.exit != 0 || !bothEnv.OK {
		t.Fatalf("preview --target alpha --target beta: exit %d\n%s", bothRes.exit, bothRes.stdout)
	}
	var pvBoth struct {
		Comparisons []json.RawMessage `json:"comparisons"`
	}
	decodeData(t, bothEnv, &pvBoth)
	if len(pvBoth.Comparisons) != 1 {
		t.Errorf("preview both targets comparisons = %d, want 1", len(pvBoth.Comparisons))
	}

	checkBad := func(name, comparisonsJSON, wantCode, wantSub string) {
		t.Helper()
		p := s.writePlan("bad-"+name+".json", `{
		  "version": 1,
		  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
		  "defaults": {"adapter": "replay", "model": "replay-model-1"},
		  "targets": {
		    "alpha": {},
		    "beta": {}
		  },
		  "comparisons": `+comparisonsJSON+`
		}`)
		e, r := s.runJSON("preview", p)
		expectError(t, e, r, 2, wantCode)
		if !strings.Contains(e.Error.Message, wantSub) {
			t.Errorf("%s error message %q missing %q", name, e.Error.Message, wantSub)
		}
	}

	checkBad("null", `null`, "plan_invalid", "comparisons")
	checkBad("unknown-base", `[{"baseline":"missing","candidate":"beta","change":"model"}]`, "plan_invalid", "missing")
	checkBad("unknown-cand", `[{"baseline":"alpha","candidate":"missing","change":"model"}]`, "plan_invalid", "missing")
	checkBad("same-target", `[{"baseline":"alpha","candidate":"alpha","change":"model"}]`, "plan_invalid", "different")
	checkBad("bad-change", `[{"baseline":"alpha","candidate":"beta","change":"magic"}]`, "plan_invalid", "magic")
	checkBad("duplicate", `[{"baseline":"alpha","candidate":"beta","change":"model"},{"baseline":"alpha","candidate":"beta","change":"model"}]`, "plan_invalid", "duplicate")
	checkBad("unknown-field", `[{"baseline":"alpha","candidate":"beta","change":"model","winner":"beta"}]`, "plan_invalid", "winner")
	checkBad("remove-skill-missing", `[{"baseline":{"removeSkill":"helper"},"candidate":"beta","change":"skill-availability"}]`, "plan_invalid", "helper")
}

type compareReport struct {
	Change         string   `json:"change"`
	Tags           []string `json:"tags"`
	CompareCommand string   `json:"compareCommand"`
	Baseline       struct {
		Batch        string `json:"batch"`
		EvaluationID string `json:"evaluationId"`
		Target       string `json:"target"`
		Adapter      string `json:"adapter"`
		Model        string `json:"model"`
	} `json:"baseline"`
	Candidate struct {
		Batch        string `json:"batch"`
		EvaluationID string `json:"evaluationId"`
		Target       string `json:"target"`
		Adapter      string `json:"adapter"`
		Model        string `json:"model"`
	} `json:"candidate"`
	Counts struct {
		Cases          int `json:"cases"`
		ComparedCases  int `json:"comparedCases"`
		ComparedChecks int `json:"comparedChecks"`
		Regressions    int `json:"regressions"`
		Gains          int `json:"gains"`
		Unchanged      int `json:"unchanged"`
		Inconclusive   int `json:"inconclusive"`
		ExcludedPairs  int `json:"excludedPairs"`
	} `json:"counts"`
	Changed []struct {
		Field     string          `json:"field"`
		Summary   string          `json:"summary"`
		Baseline  json.RawMessage `json:"baseline"`
		Candidate json.RawMessage `json:"candidate"`
		Case      string          `json:"case"`
	} `json:"changed"`
	Fixed []struct {
		Case    string `json:"case"`
		Field   string `json:"field"`
		Summary string `json:"summary"`
	} `json:"fixed"`
	Unverifiable []string `json:"unverifiable"`
	Disclosures  []string `json:"disclosures"`
	Cases        []struct {
		Case              string   `json:"case"`
		CaseName          string   `json:"caseName"`
		Tags              []string `json:"tags"`
		Status            string   `json:"status"`
		BaselineTrialIDs  []string `json:"baselineTrialIds"`
		CandidateTrialIDs []string `json:"candidateTrialIds"`
		Checks            []struct {
			Check    string `json:"check"`
			Category string `json:"category"`
			Status   string `json:"status"`
			Summary  string `json:"summary"`
			Baseline struct {
				Trials       int      `json:"trials"`
				Passed       int      `json:"passed"`
				Failed       int      `json:"failed"`
				Inconclusive int      `json:"inconclusive"`
				FindingIDs   []string `json:"findingIds"`
			} `json:"baseline"`
			Candidate struct {
				Trials       int      `json:"trials"`
				Passed       int      `json:"passed"`
				Failed       int      `json:"failed"`
				Inconclusive int      `json:"inconclusive"`
				FindingIDs   []string `json:"findingIds"`
			} `json:"candidate"`
		} `json:"checks"`
		ExcludedChecks []struct {
			Case    string   `json:"case"`
			Check   string   `json:"check"`
			Reasons []string `json:"reasons"`
		} `json:"excludedChecks"`
		Disclosures []string `json:"disclosures"`
	} `json:"cases"`
	Regressions []struct {
		Case              string   `json:"case"`
		Check             string   `json:"check"`
		Status            string   `json:"status"`
		BaselineTrialIDs  []string `json:"baselineTrialIds"`
		CandidateTrialIDs []string `json:"candidateTrialIds"`
	} `json:"regressions"`
	Gains []struct {
		Case              string   `json:"case"`
		Check             string   `json:"check"`
		Status            string   `json:"status"`
		BaselineTrialIDs  []string `json:"baselineTrialIds"`
		CandidateTrialIDs []string `json:"candidateTrialIds"`
	} `json:"gains"`
	Excluded []struct {
		Case    string   `json:"case"`
		Check   string   `json:"check"`
		Reasons []string `json:"reasons"`
	} `json:"excluded"`
}

func eventsWithSettings(harnessName, harnessVer, model, effort string, details map[string]any, answer string) []string {
	return eventsWithSettingsSkills(harnessName, harnessVer, model, effort, []string{}, details, answer)
}

func eventsWithSettingsSkills(harnessName, harnessVer, model, effort string, skills []string, details map[string]any, answer string) []string {
	m, _ := json.Marshal(model)
	e, _ := json.Marshal(effort)
	hName, _ := json.Marshal(harnessName)
	hVer, _ := json.Marshal(harnessVer)
	ans, _ := json.Marshal(answer)
	settings := map[string]any{
		"type":           "settings",
		"model":          json.RawMessage(m),
		"effort":         json.RawMessage(e),
		"tools":          []string{},
		"skills":         skills,
		"permissionMode": "default",
		"invokedSkills":  []string{},
	}
	if model == "" {
		delete(settings, "model")
		settings["missing"] = []string{"model"}
	}
	if details != nil {
		settings["details"] = details
	}
	settingsJSON, _ := json.Marshal(settings)
	return []string{
		`{"type":"start","contract":1,"adapter":{"name":"scripted","version":"0.3.1"},"harness":{"name":` + string(hName) + `,"version":` + string(hVer) + `}}`,
		string(settingsJSON),
		`{"type":"message","agent":"caller","text":` + string(ans) + `,"final":true}`,
		`{"type":"usage","inputTokens":10,"outputTokens":5,"cost":0,"estimated":false}`,
		`{"type":"end","status":"completed","reason":"finished","captured":true,"blindSpots":[]}`,
	}
}

func evalIDByTarget(t *testing.T, r runResult) map[string]string {
	t.Helper()
	out := make(map[string]string, len(r.Evaluations))
	for _, ev := range r.Evaluations {
		if ev.ID == "" {
			t.Fatalf("evaluation %q has empty ID", ev.Target)
		}
		out[ev.Target] = ev.ID
	}
	return out
}

func snapshotDirTree(t *testing.T, root string) map[string]string {
	t.Helper()
	snap := map[string]string{}
	if _, err := os.Stat(root); os.IsNotExist(err) {
		return snap
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	err = fs.WalkDir(r.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			snap[p] = "dir"
			return nil
		}
		data, err := r.ReadFile(p)
		if err != nil {
			return err
		}
		snap[p] = string(data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

func TestCompareChangeKindsAndControls(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)

	suite := `{
	  "version": 1,
	  "evals": [
	    {"id": 1, "name": "capital", "tags": ["geo", "smoke"], "prompt": "Capital?", "checks": [{"name": "capital", "type": "regex", "pattern": "Port Amsel"}]},
	    {"id": 2, "name": "river", "tags": ["hydro"], "prompt": "River?", "checks": [{"name": "river", "type": "regex", "pattern": "River Orin"}]}
	  ]
	}`
	s.writeSuite("evals/geo.json", suite)
	s.writeFile("skills/v1/SKILL.md", "---\nname: helper\n---\nVersion 1\n", 0o600)
	s.writeFile("skills/v2/SKILL.md", "---\nname: helper\n---\nVersion 2\n", 0o600)
	s.writeFile("agents/v1.md", "---\nname: verifier\n---\nAgent v1\n", 0o600)
	s.writeFile("agents/v2.md", "---\nname: verifier\n---\nAgent v2\n", 0o600)

	adapterA := s.newReplayAdapter("replay-a", nil, "", 0)
	adapterA.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"case": "geo:1", "model": "replay-model-1", "effort": "low", "skillCount": 2}, "events": rawEvents(eventsWithSettingsSkills("Harness A", "1.0.0", "replay-model-1", "low", []string{"extra", "helper"}, nil, "Port Amsel"))},
		{"when": map[string]any{"case": "geo:2", "model": "replay-model-1", "effort": "low", "skillCount": 2}, "events": rawEvents(eventsWithSettingsSkills("Harness A", "1.0.0", "replay-model-1", "low", []string{"extra", "helper"}, nil, "Wrong River"))},
		{"when": map[string]any{"case": "geo:1", "model": "replay-model-1", "effort": "low", "skillCount": 1}, "events": rawEvents(eventsWithSettingsSkills("Harness A", "1.0.0", "replay-model-1", "low", []string{"helper"}, nil, "Port Amsel"))},
		{"when": map[string]any{"case": "geo:2", "model": "replay-model-1", "effort": "low", "skillCount": 1}, "events": rawEvents(eventsWithSettingsSkills("Harness A", "1.0.0", "replay-model-1", "low", []string{"helper"}, nil, "Wrong River"))},
		{"when": map[string]any{"case": "geo:1", "model": "replay-model-1", "effort": "low"}, "events": rawEvents(eventsWithSettings("Harness A", "1.0.0", "replay-model-1", "low", nil, "Port Amsel"))},
		{"when": map[string]any{"case": "geo:2", "model": "replay-model-1", "effort": "low"}, "events": rawEvents(eventsWithSettings("Harness A", "1.0.0", "replay-model-1", "low", nil, "Wrong River"))},
		{"when": map[string]any{"case": "geo:1", "model": "replay-model-2", "effort": "low", "skillCount": 1}, "events": rawEvents(eventsWithSettingsSkills("Harness A", "1.0.0", "replay-model-2", "low", []string{"helper"}, nil, "Wrong Capital"))},
		{"when": map[string]any{"case": "geo:2", "model": "replay-model-2", "effort": "low", "skillCount": 1}, "events": rawEvents(eventsWithSettingsSkills("Harness A", "1.0.0", "replay-model-2", "low", []string{"helper"}, nil, "River Orin"))},
		{"when": map[string]any{"case": "geo:1", "model": "replay-model-2", "effort": "low"}, "events": rawEvents(eventsWithSettings("Harness A", "1.0.0", "replay-model-2", "low", nil, "Wrong Capital"))},
		{"when": map[string]any{"case": "geo:2", "model": "replay-model-2", "effort": "low"}, "events": rawEvents(eventsWithSettings("Harness A", "1.0.0", "replay-model-2", "low", nil, "River Orin"))},
		{"when": map[string]any{"case": "geo:1", "model": "replay-model-1", "effort": "high"}, "events": rawEvents(eventsWithSettings("Harness A", "1.0.0", "replay-model-1", "high", nil, "Wrong Capital"))},
		{"when": map[string]any{"case": "geo:2", "model": "replay-model-1", "effort": "high"}, "events": rawEvents(eventsWithSettings("Harness A", "1.0.0", "replay-model-1", "high", nil, "River Orin"))},
	}, nil)
	adapterA.register("replay-a")

	adapterB := s.newReplayAdapter("replay-b", nil, "", 0)
	adapterB.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"case": "geo:1", "model": "replay-model-1", "effort": "low", "skillCount": 1}, "events": rawEvents(eventsWithSettingsSkills("Harness B", "2.0.0", "replay-model-1", "low", []string{"helper"}, nil, "Wrong Capital"))},
		{"when": map[string]any{"case": "geo:2", "model": "replay-model-1", "effort": "low", "skillCount": 1}, "events": rawEvents(eventsWithSettingsSkills("Harness B", "2.0.0", "replay-model-1", "low", []string{"helper"}, nil, "River Orin"))},
		{"when": map[string]any{"case": "geo:1", "model": "replay-model-2", "effort": "low", "skillCount": 1}, "events": rawEvents(eventsWithSettingsSkills("Harness B", "2.0.0", "replay-model-2", "low", []string{"helper"}, nil, "Wrong Capital"))},
		{"when": map[string]any{"case": "geo:2", "model": "replay-model-2", "effort": "low", "skillCount": 1}, "events": rawEvents(eventsWithSettingsSkills("Harness B", "2.0.0", "replay-model-2", "low", []string{"helper"}, nil, "River Orin"))},
	}, nil)
	adapterB.register("replay-b")

	s.writeFile("skills/extra/SKILL.md", "---\nname: extra\n---\nExtra skill\n", 0o600)

	planBase := s.writePlan("plan-base.json", `{
	  "version": 1,
	  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
	  "defaults": {"adapter": "replay-a", "model": "replay-model-1", "effort": "low"},
	  "targets": {
	    "skill-v1": {"skills": {"helper": {"path": "skills/v1"}}},
	    "two-skills": {"skills": {"helper": {"path": "skills/v1"}, "extra": {"path": "skills/extra"}}},
	    "skill-v2-same-model": {"adapter": "replay-a", "skills": {"helper": {"path": "skills/v2"}}},
	    "skill-v2-diff-model": {"model": "replay-model-2", "skills": {"helper": {"path": "skills/v2"}}},
	    "no-skill": {},
	    "agent-v1": {"agents": {"verifier": {"definition": "agents/v1.md", "allow": ["Read"]}}},
	    "agent-v2": {"agents": {"verifier": {"definition": "agents/v2.md", "allow": ["Read"]}}},
	    "agent-v2-diff-effort": {"effort": "high", "agents": {"verifier": {"definition": "agents/v2.md", "allow": ["Read"]}}},
	    "model-2": {"model": "replay-model-2", "skills": {"helper": {"path": "skills/v1"}}},
	    "harness-b": {"adapter": "replay-b", "skills": {"helper": {"path": "skills/v1"}}},
	    "harness-b-diff-model": {"adapter": "replay-b", "model": "replay-model-2", "skills": {"helper": {"path": "skills/v1"}}}
	  }
	}`)
	baseRes, baseOut := runConfirmed(t, s, planBase)
	if baseOut.exit != 1 {
		t.Fatalf("base run exit %d, want 1\n%s%s", baseOut.exit, baseOut.stdout, baseOut.stderr)
	}
	ids := evalIDByTarget(t, baseRes)

	adapterA.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"case": "geo:1"}, "events": rawEvents(eventsWithSettings("Harness A", "1.0.0", "replay-model-1", "low", map[string]any{
			"contextFiles": []map[string]string{{"path": "AGENTS.md", "sha256": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}},
		}, "Wrong Capital"))},
		{"when": map[string]any{"case": "geo:2"}, "events": rawEvents(eventsWithSettings("Harness A", "1.0.0", "replay-model-1", "low", map[string]any{
			"contextFiles": []map[string]string{{"path": "AGENTS.md", "sha256": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}},
		}, "River Orin"))},
	}, nil)
	planCtx := s.writePlan("plan-ctx.json", `{
	  "version": 1,
	  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
	  "defaults": {"adapter": "replay-a", "model": "replay-model-1", "effort": "low"},
	  "targets": {
	    "ctx-only": {},
	    "ctx-with-skill-v2": {"skills": {"helper": {"path": "skills/v2"}}},
	    "ctx-diff-model": {"model": "replay-model-2"}
	  }
	}`)
	adapterA.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"case": "geo:1", "model": "replay-model-1"}, "events": rawEvents(eventsWithSettings("Harness A", "1.0.0", "replay-model-1", "low", map[string]any{
			"contextFiles": []map[string]string{{"path": "AGENTS.md", "sha256": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}},
		}, "Wrong Capital"))},
		{"when": map[string]any{"case": "geo:2", "model": "replay-model-1"}, "events": rawEvents(eventsWithSettings("Harness A", "1.0.0", "replay-model-1", "low", map[string]any{
			"contextFiles": []map[string]string{{"path": "AGENTS.md", "sha256": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}},
		}, "River Orin"))},
		{"when": map[string]any{"case": "geo:1", "model": "replay-model-2"}, "events": rawEvents(eventsWithSettings("Harness A", "1.0.0", "replay-model-2", "low", map[string]any{
			"contextFiles": []map[string]string{{"path": "AGENTS.md", "sha256": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}},
		}, "Wrong Capital"))},
		{"when": map[string]any{"case": "geo:2", "model": "replay-model-2"}, "events": rawEvents(eventsWithSettings("Harness A", "1.0.0", "replay-model-2", "low", map[string]any{
			"contextFiles": []map[string]string{{"path": "AGENTS.md", "sha256": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}},
		}, "River Orin"))},
	}, nil)
	ctxRes, ctxOut := runConfirmed(t, s, planCtx)
	if ctxOut.exit != 1 {
		t.Fatalf("ctx run exit %d, want 1\n%s%s", ctxOut.exit, ctxOut.stdout, ctxOut.stderr)
	}
	ctxIDs := evalIDByTarget(t, ctxRes)

	adapterA.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"case": "geo:1", "skillCount": 1}, "events": rawEvents(eventsWithSettingsSkills("Harness A", "1.0.0", "replay-model-1", "low", []string{"helper"}, nil, "Wrong Capital"))},
		{"when": map[string]any{"case": "geo:2", "skillCount": 1}, "events": rawEvents(eventsWithSettingsSkills("Harness A", "1.0.0", "replay-model-1", "low", []string{"helper"}, nil, "River Orin"))},
	}, nil)
	s.writeFile("skills/v2/guide.md", "Staged guidance\n", 0o600)
	planSkillV2 := s.writePlan("plan-skill-v2.json", `{
	  "version": 1,
	  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
	  "defaults": {"adapter": "replay-a", "model": "replay-model-1", "effort": "low"},
	  "targets": {
	    "skill-v2": {"skills": {"helper": {"path": "skills/v2", "files":["guide.md"]}}}
	  }
	}`)
	sv2Res, sv2Out := runConfirmed(t, s, planSkillV2)
	if sv2Out.exit != 1 {
		t.Fatalf("skill-v2 run exit %d, want 1\n%s", sv2Out.exit, sv2Out.stdout)
	}
	sv2ID := evalIDByTarget(t, sv2Res)["skill-v2"]

	beforeSnap := snapshotDirTree(t, s.env["EVALSPAN_HOME"])
	runsBeforeA := adapterA.runs()
	runsBeforeB := adapterB.runs()

	runCompare := func(baseID, candID, change string, extra ...string) (compareReport, string) {
		t.Helper()
		args := append([]string{"compare", baseID, candID, "--change", change}, extra...)
		env, res := s.runJSON(args...)
		if res.exit != 0 || !env.OK || env.Action != "compare" {
			t.Fatalf("compare %s %s --change %s: exit %d\n%s%s", baseID, candID, change, res.exit, res.stdout, res.stderr)
		}
		var rep compareReport
		decodeData(t, env, &rep)
		plain := s.run(args...)
		if plain.exit != 0 {
			t.Fatalf("plain compare %s: exit %d\n%s", change, plain.exit, plain.stderr)
		}
		lower := strings.ToLower(plain.stdout)
		for _, forbidden := range []string{"winner", "recommend", "adopt", "hold"} {
			if strings.Contains(lower, forbidden) {
				t.Errorf("plain compare %s contains forbidden word %q:\n%s", change, forbidden, plain.stdout)
			}
		}
		return rep, plain.stdout
	}

	contextReport, contextText := runCompare(ids["skill-v1"], sv2ID, "context-delivery")
	if len(contextReport.Changed) == 0 || contextReport.Changed[0].Field != "skills" || !strings.Contains(contextText, "guide.md") {
		t.Fatalf("missing staged file change: %s", contextText)
	}
	for _, raw := range []json.RawMessage{contextReport.Changed[0].Baseline, contextReport.Changed[0].Candidate} {
		var skills []struct {
			SHA256 string `json:"sha256"`
		}
		if err := json.Unmarshal(raw, &skills); err != nil {
			t.Fatal(err)
		}
		if len(skills) != 1 || len(skills[0].SHA256) != 64 || !strings.Contains(contextText, skills[0].SHA256) {
			t.Errorf("missing skill revision %s: %s", raw, contextText)
		}
	}
	_, unchanged := runCompare(ids["skill-v1"], ids["skill-v1"], "context-delivery")
	if strings.Contains(unchanged, "revised:") {
		t.Errorf("unchanged skill shown as revised: %s", unchanged)
	}

	rep, plain := runCompare(ids["skill-v1"], sv2ID, "skill-revision")
	if rep.Counts.ComparedCases != 2 || rep.Counts.Regressions != 1 || rep.Counts.Gains != 1 || rep.Counts.ExcludedPairs != 0 {
		t.Errorf("skill-revision counts = %+v", rep.Counts)
	}
	if len(rep.Regressions) != 1 || rep.Regressions[0].Case != "geo:1" || rep.Regressions[0].Check != "capital" || len(rep.Regressions[0].BaselineTrialIDs) == 0 || len(rep.Regressions[0].CandidateTrialIDs) == 0 {
		t.Errorf("skill-revision regressions = %+v", rep.Regressions)
	}
	if len(rep.Gains) != 1 || rep.Gains[0].Case != "geo:2" || rep.Gains[0].Check != "river" {
		t.Errorf("skill-revision gains = %+v", rep.Gains)
	}
	hasProviderNote := false
	for _, note := range rep.Unverifiable {
		if strings.Contains(strings.ToLower(note), "provider") && strings.Contains(note, "replay-model-1") {
			hasProviderNote = true
		}
	}
	if !hasProviderNote {
		t.Errorf("skill-revision missing provider note in unverifiable: %+v", rep.Unverifiable)
	}
	if !strings.Contains(plain, "Regressions") || !strings.Contains(plain, "Gains") || !strings.Contains(plain, ids["skill-v1"]) || !strings.Contains(plain, sv2ID) {
		t.Errorf("skill-revision plain output incomplete:\n%s", plain)
	}

	ctrlSkillModel, _ := runCompare(ids["skill-v1"], ids["skill-v2-diff-model"], "skill-revision")
	if ctrlSkillModel.Change != "skill-revision" || ctrlSkillModel.Counts.ComparedCases != 0 || ctrlSkillModel.Counts.ExcludedPairs != 2 {
		t.Errorf("skill-revision + model control = %+v", ctrlSkillModel.Counts)
	}
	if !strings.Contains(strings.Join(ctrlSkillModel.Excluded[0].Reasons, " "), "model") {
		t.Errorf("skill-revision + model control reason = %+v", ctrlSkillModel.Excluded[0].Reasons)
	}

	ctrlSkillCtx, _ := runCompare(ids["skill-v1"], ctxIDs["ctx-with-skill-v2"], "skill-revision")
	if ctrlSkillCtx.Counts.ComparedCases != 0 || ctrlSkillCtx.Counts.ExcludedPairs != 2 || !strings.Contains(strings.Join(ctrlSkillCtx.Excluded[0].Reasons, " "), "contextFiles") {
		t.Errorf("skill-revision + contextFiles control = counts %+v excluded %+v", ctrlSkillCtx.Counts, ctrlSkillCtx.Excluded)
	}

	ctrlAvailCtx, _ := runCompare(ids["skill-v1"], ctxIDs["ctx-only"], "skill-availability")
	if ctrlAvailCtx.Counts.ComparedCases != 0 || ctrlAvailCtx.Counts.ExcludedPairs != 2 || !strings.Contains(strings.Join(ctrlAvailCtx.Excluded[0].Reasons, " "), "contextFiles") {
		t.Errorf("skill-availability + contextFiles control = counts %+v excluded %+v", ctrlAvailCtx.Counts, ctrlAvailCtx.Excluded)
	}

	availOK, _ := runCompare(ids["skill-v1"], ids["no-skill"], "skill-availability")
	if availOK.Counts.ComparedCases != 2 || availOK.Counts.ExcludedPairs != 0 {
		t.Errorf("skill-availability clean = counts %+v excluded %+v", availOK.Counts, availOK.Excluded)
	}

	allAvailOK, _ := runCompare(ids["two-skills"], ids["no-skill"], "all-skills-availability")
	if allAvailOK.Counts.ComparedCases != 2 || allAvailOK.Counts.ExcludedPairs != 0 {
		t.Errorf("all-skills-availability clean = counts %+v excluded %+v", allAvailOK.Counts, allAvailOK.Excluded)
	}
	allAvailCtrlPartial, _ := runCompare(ids["two-skills"], ids["skill-v1"], "all-skills-availability")
	if allAvailCtrlPartial.Counts.ComparedCases != 0 || allAvailCtrlPartial.Counts.ExcludedPairs != 2 {
		t.Errorf("all-skills-availability partial control = counts %+v excluded %+v", allAvailCtrlPartial.Counts, allAvailCtrlPartial.Excluded)
	}
	allAvailCtrlCtx, _ := runCompare(ids["two-skills"], ctxIDs["ctx-only"], "all-skills-availability")
	if allAvailCtrlCtx.Counts.ComparedCases != 0 || allAvailCtrlCtx.Counts.ExcludedPairs != 2 || !strings.Contains(strings.Join(allAvailCtrlCtx.Excluded[0].Reasons, " "), "contextFiles") {
		t.Errorf("all-skills-availability contextFiles control = counts %+v excluded %+v", allAvailCtrlCtx.Counts, allAvailCtrlCtx.Excluded)
	}

	agentOK, _ := runCompare(ids["agent-v1"], ids["agent-v2"], "agent-definition")
	if agentOK.Counts.ComparedCases != 2 || agentOK.Counts.ExcludedPairs != 0 {
		t.Errorf("agent-definition clean = counts %+v excluded %+v", agentOK.Counts, agentOK.Excluded)
	}
	agentCtrl, _ := runCompare(ids["agent-v1"], ids["agent-v2-diff-effort"], "agent-definition")
	if agentCtrl.Counts.ComparedCases != 0 || agentCtrl.Counts.ExcludedPairs != 2 || !strings.Contains(strings.Join(agentCtrl.Excluded[0].Reasons, " "), "effort") {
		t.Errorf("agent-definition + effort control = counts %+v excluded %+v", agentCtrl.Counts, agentCtrl.Excluded)
	}

	modelOK, _ := runCompare(ids["skill-v1"], ids["model-2"], "model")
	if modelOK.Counts.ComparedCases != 2 || modelOK.Counts.Regressions != 1 || modelOK.Counts.Gains != 1 || modelOK.Counts.ExcludedPairs != 0 {
		t.Errorf("model clean = counts %+v excluded %+v", modelOK.Counts, modelOK.Excluded)
	}
	modelCtrl, _ := runCompare(ids["skill-v1"], ids["skill-v2-diff-model"], "model")
	if modelCtrl.Counts.ComparedCases != 0 || modelCtrl.Counts.ExcludedPairs != 2 || !strings.Contains(strings.Join(modelCtrl.Excluded[0].Reasons, " "), "skill") {
		t.Errorf("model + skill control = counts %+v excluded %+v", modelCtrl.Counts, modelCtrl.Excluded)
	}

	harnessOK, _ := runCompare(ids["skill-v1"], ids["harness-b"], "harness")
	if harnessOK.Counts.ComparedCases != 2 || harnessOK.Counts.Regressions != 1 || harnessOK.Counts.Gains != 1 || harnessOK.Counts.ExcludedPairs != 0 {
		t.Errorf("harness clean = counts %+v excluded %+v", harnessOK.Counts, harnessOK.Excluded)
	}
	harnessCtrl, _ := runCompare(ids["skill-v1"], ids["harness-b-diff-model"], "harness")
	if harnessCtrl.Counts.ComparedCases != 0 || harnessCtrl.Counts.ExcludedPairs != 2 || !strings.Contains(strings.Join(harnessCtrl.Excluded[0].Reasons, " "), "model") {
		t.Errorf("harness + model control = counts %+v excluded %+v", harnessCtrl.Counts, harnessCtrl.Excluded)
	}

	ctxDeliveryOK, _ := runCompare(ids["skill-v1"], ctxIDs["ctx-only"], "context-delivery")
	if ctxDeliveryOK.Counts.ComparedCases != 2 || ctxDeliveryOK.Counts.Regressions != 1 || ctxDeliveryOK.Counts.Gains != 1 || ctxDeliveryOK.Counts.ExcludedPairs != 0 {
		t.Errorf("context-delivery clean = counts %+v excluded %+v", ctxDeliveryOK.Counts, ctxDeliveryOK.Excluded)
	}
	hasSkillsDiff, hasCtxDiff := false, false
	for _, ch := range ctxDeliveryOK.Changed {
		if ch.Field == "skills" {
			hasSkillsDiff = true
		}
		if ch.Field == "contextFiles" {
			hasCtxDiff = true
		}
	}
	if !hasSkillsDiff || !hasCtxDiff {
		t.Errorf("context-delivery changed = %+v, want both skills and contextFiles", ctxDeliveryOK.Changed)
	}
	ctxDeliveryCtrl, _ := runCompare(ids["skill-v1"], ctxIDs["ctx-diff-model"], "context-delivery")
	if ctxDeliveryCtrl.Counts.ComparedCases != 0 || ctxDeliveryCtrl.Counts.ExcludedPairs != 2 || !strings.Contains(strings.Join(ctxDeliveryCtrl.Excluded[0].Reasons, " "), "model") {
		t.Errorf("context-delivery + model control = counts %+v excluded %+v", ctxDeliveryCtrl.Counts, ctxDeliveryCtrl.Excluded)
	}

	fullOK, _ := runCompare(ids["skill-v1"], ctxIDs["ctx-diff-model"], "full-configuration")
	if fullOK.Counts.ComparedCases != 2 || fullOK.Counts.Regressions != 1 || fullOK.Counts.Gains != 1 || fullOK.Counts.ExcludedPairs != 0 {
		t.Errorf("full-configuration = counts %+v excluded %+v", fullOK.Counts, fullOK.Excluded)
	}

	afterSnap := snapshotDirTree(t, s.env["EVALSPAN_HOME"])
	if len(beforeSnap) != len(afterSnap) {
		t.Fatalf("compare modified EVALSPAN_HOME file count: %d -> %d", len(beforeSnap), len(afterSnap))
	}
	for k, v := range beforeSnap {
		if afterSnap[k] != v {
			t.Errorf("compare modified %s", k)
		}
	}
	if adapterA.runs() != runsBeforeA || adapterB.runs() != runsBeforeB {
		t.Errorf("compare launched an adapter: A %d->%d, B %d->%d", runsBeforeA, adapterA.runs(), runsBeforeB, adapterB.runs())
	}
}

func TestCompareTagSlicingAndInvalidArguments(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)

	missingEnv, missingRes := s.runJSON("compare", "evaluation-20260101-000001-00000001-0123456789abcdef", "evaluation-20260101-000001-00000001-fedcba9876543210", "--change", "model")
	expectError(t, missingEnv, missingRes, 2, "not_found")
	if _, err := os.Stat(s.env["EVALSPAN_HOME"]); !os.IsNotExist(err) {
		t.Errorf("compare created EVALSPAN_HOME on missing home: %v", err)
	}

	suite := `{
	  "version": 1,
	  "evals": [
	    {"id": 1, "tags": ["smoke", "--geo"], "prompt": "Capital?", "checks": [{"name": "capital", "type": "regex", "pattern": "Port Amsel"}]},
	    {"id": 2, "tags": ["hydro", "river's name"], "prompt": "River?", "checks": [{"name": "river", "type": "regex", "pattern": "River Orin"}]},
	    {"id": 3, "tags": ["extra"], "prompt": "Peak?", "checks": [{"name": "peak", "type": "regex", "pattern": "Mount Kestrel"}]}
	  ]
	}`
	s.writeSuite("evals/geo.json", suite)
	adapter := s.newReplayAdapter("replay", nil, "", 0)
	adapter.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"case": "geo:1", "model": "replay-model-1"}, "events": rawEvents(answerEventsFor("replay-model-1", "low", "Port Amsel"))},
		{"when": map[string]any{"case": "geo:2", "model": "replay-model-1"}, "events": rawEvents(answerEventsFor("replay-model-1", "low", "Wrong"))},
		{"when": map[string]any{"case": "geo:3", "model": "replay-model-1"}, "events": rawEvents(answerEventsFor("replay-model-1", "low", "Mount Kestrel"))},
		{"when": map[string]any{"case": "geo:1", "model": "replay-model-2"}, "events": rawEvents(answerEventsFor("replay-model-2", "low", "Wrong"))},
		{"when": map[string]any{"case": "geo:2", "model": "replay-model-2"}, "events": rawEvents(answerEventsFor("replay-model-2", "low", "River Orin"))},
		{"when": map[string]any{"case": "geo:3", "model": "replay-model-2"}, "events": rawEvents(answerEventsFor("replay-model-2", "low", "Mount Kestrel"))},
	}, nil)
	adapter.register("replay")

	planPath := s.writePlan("plan.json", `{
	  "version": 1,
	  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
	  "defaults": {"adapter": "replay", "effort": "low"},
	  "targets": {
	    "alpha": {"model": "replay-model-1"},
	    "beta": {"model": "replay-model-2"}
	  }
	}`)
	ran, out := runConfirmed(t, s, planPath)
	if out.exit != 1 {
		t.Fatalf("run exit %d, want 1\n%s", out.exit, out.stdout)
	}
	ids := evalIDByTarget(t, ran)
	beforeSnap := snapshotDirTree(t, s.env["EVALSPAN_HOME"])

	envOne, resOne := s.runJSON("compare", ids["alpha"], ids["beta"], "--change", "model", "--tag", "smoke")
	if resOne.exit != 0 || !envOne.OK {
		t.Fatalf("compare --tag smoke: exit %d\n%s", resOne.exit, resOne.stdout)
	}
	var repOne compareReport
	decodeData(t, envOne, &repOne)
	if repOne.Counts.Cases != 1 || repOne.Counts.Regressions != 1 || repOne.Counts.Gains != 0 || len(repOne.Cases) != 1 || repOne.Cases[0].Case != "geo:1" {
		t.Errorf("compare --tag smoke = %+v", repOne)
	}

	envTwo, resTwo := s.runJSON("compare", ids["alpha"], ids["beta"], "--change", "model", "--tag", "smoke", "--tag", "hydro")
	if resTwo.exit != 0 || !envTwo.OK {
		t.Fatalf("compare --tag smoke --tag hydro: exit %d\n%s", resTwo.exit, resTwo.stdout)
	}
	var repTwo compareReport
	decodeData(t, envTwo, &repTwo)
	if repTwo.Counts.Cases != 2 || repTwo.Counts.Regressions != 1 || repTwo.Counts.Gains != 1 {
		t.Errorf("compare --tag smoke --tag hydro = %+v", repTwo.Counts)
	}

	flagEnv, flagRes := s.runJSON("compare", ids["alpha"], ids["beta"], "--change", "model", "--tag=--geo", "--tag=river's name")
	if flagRes.exit != 0 {
		t.Fatal(flagRes.stdout)
	}
	var flagged, replayed compareReport
	decodeData(t, flagEnv, &flagged)
	replay := s.runProgram("/bin/sh", "-c", `bin=$1; evalspan() { "$bin" --json 1 "$@"; }; `+flagged.CompareCommand, "sh", evalspanBin)
	if replay.exit != 0 {
		t.Fatalf("replay %q: %s %s", flagged.CompareCommand, replay.stdout, replay.stderr)
	}
	decodeData(t, parseEnvelope(t, replay), &replayed)
	if replayed.Counts != repTwo.Counts || replayed.CompareCommand != flagged.CompareCommand {
		t.Errorf("replay: %+v", replayed)
	}

	envNone, resNone := s.runJSON("compare", ids["alpha"], ids["beta"], "--change", "model", "--tag", "nonexistent")
	if resNone.exit != 0 || !envNone.OK {
		t.Fatalf("compare --tag nonexistent: exit %d\n%s", resNone.exit, resNone.stdout)
	}
	var repNone compareReport
	decodeData(t, envNone, &repNone)
	if repNone.Counts.Cases != 0 || repNone.Counts.ComparedCases != 0 {
		t.Errorf("compare --tag nonexistent = %+v", repNone.Counts)
	}

	afterSnap := snapshotDirTree(t, s.env["EVALSPAN_HOME"])
	if len(beforeSnap) != len(afterSnap) {
		t.Fatalf("compare --tag modified EVALSPAN_HOME")
	}
	for k, v := range beforeSnap {
		if afterSnap[k] != v {
			t.Errorf("compare --tag modified %s", k)
		}
	}

	noChangeEnv, noChangeRes := s.runJSON("compare", ids["alpha"], ids["beta"])
	expectError(t, noChangeEnv, noChangeRes, 2, "invalid_flag")
	dupChangeEnv, dupChangeRes := s.runJSON("compare", ids["alpha"], ids["beta"], "--change", "model", "--change", "harness")
	expectError(t, dupChangeEnv, dupChangeRes, 2, "invalid_flag")
	badChangeEnv, badChangeRes := s.runJSON("compare", ids["alpha"], ids["beta"], "--change", "bogus")
	expectError(t, badChangeEnv, badChangeRes, 2, "invalid_flag")
	batchIDEnv, batchIDRes := s.runJSON("compare", ran.Batch, ids["beta"], "--change", "model")
	expectError(t, batchIDEnv, batchIDRes, 2, "invalid_arguments")
}

func TestCompareCheckVersionsMissingModelAndInconclusive(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeFile("skills/v1/SKILL.md", "---\nname: helper\n---\nVersion 1\n", 0o600)
	s.writeFile("skills/v2/SKILL.md", "---\nname: helper\n---\nVersion 2\n", 0o600)

	adapter := s.newReplayAdapter("replay", nil, "", 0)
	adapter.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"case": "geo:1"}, "events": rawEvents(eventsWithSettings("Harness A", "1.0.0", "replay-model-1", "low", nil, "Port Amsel"))},
	}, nil)
	adapter.register("replay")

	s.writeSuite("evals/v1.json", `{
	  "version": 1,
	  "evals": [{"id": 1, "prompt": "Capital?", "checks": [
	    {"name": "stable", "type": "regex", "pattern": "Port Amsel"},
	    {"name": "edited", "type": "regex", "pattern": "Port Amsel"}
	  ]}]
	}`)
	plan1 := s.writePlan("plan1.json", `{
	  "version": 1,
	  "suites": {"geo": {"format": "evalspan", "file": "evals/v1.json"}},
	  "targets": {"alpha": {"adapter": "replay", "model": "replay-model-1", "effort": "low", "skills": {"helper": {"path": "skills/v1"}}}}
	}`)
	r1, out1 := runConfirmed(t, s, plan1)
	if out1.exit != 0 {
		t.Fatalf("run1 exit %d\n%s", out1.exit, out1.stdout)
	}

	s.writeSuite("evals/v2.json", `{
	  "version": 1,
	  "evals": [{"id": 1, "prompt": "Capital?", "checks": [
	    {"name": "stable", "type": "regex", "pattern": "Port Amsel"},
	    {"name": "edited", "type": "regex", "pattern": "Amsel City"}
	  ]}]
	}`)
	plan2 := s.writePlan("plan2.json", `{
	  "version": 1,
	  "suites": {"geo": {"format": "evalspan", "file": "evals/v2.json"}},
	  "targets": {"beta": {"adapter": "replay", "model": "replay-model-1", "effort": "low", "skills": {"helper": {"path": "skills/v2"}}}}
	}`)
	r2, out2 := runConfirmed(t, s, plan2)
	if out2.exit != 1 {
		t.Fatalf("run2 exit %d\n%s", out2.exit, out2.stdout)
	}

	for _, kind := range []string{"skill-revision", "full-configuration"} {
		env, res := s.runJSON("compare", r1.Evaluations[0].ID, r2.Evaluations[0].ID, "--change", kind)
		if res.exit != 0 || !env.OK {
			t.Fatalf("compare %s: exit %d\n%s", kind, res.exit, res.stdout)
		}
		var rep compareReport
		decodeData(t, env, &rep)
		if rep.Counts.ComparedCases != 1 || rep.Counts.ComparedChecks != 1 || rep.Counts.Regressions != 0 || rep.Counts.ExcludedPairs != 1 {
			t.Errorf("%s check version mismatch counts = %+v, excluded = %+v", kind, rep.Counts, rep.Excluded)
		}
		if len(rep.Excluded) != 1 || rep.Excluded[0].Check != "edited" {
			t.Errorf("%s excluded = %+v, want check edited", kind, rep.Excluded)
		}
	}

	adapter.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"case": "geo:1"}, "events": rawEvents(eventsWithSettings("Harness A", "1.0.0", "", "low", nil, "Port Amsel"))},
	}, nil)
	planNoModel := s.writePlan("plan-nomodel.json", `{
	  "version": 1,
	  "suites": {"geo": {"format": "evalspan", "file": "evals/v1.json"}},
	  "targets": {"nomodel": {"adapter": "replay", "model": "replay-model-1", "effort": "low", "skills": {"helper": {"path": "skills/v2"}}}}
	}`)
	rNoModel, outNoModel := runConfirmed(t, s, planNoModel)
	if outNoModel.exit != 0 {
		t.Fatalf("nomodel run exit %d\n%s", outNoModel.exit, outNoModel.stdout)
	}

	envCtrlNoModel, resCtrlNoModel := s.runJSON("compare", r1.Evaluations[0].ID, rNoModel.Evaluations[0].ID, "--change", "skill-revision")
	if resCtrlNoModel.exit != 0 || !envCtrlNoModel.OK {
		t.Fatalf("compare nomodel controlled: exit %d\n%s", resCtrlNoModel.exit, resCtrlNoModel.stdout)
	}
	var repNoModel compareReport
	decodeData(t, envCtrlNoModel, &repNoModel)
	if repNoModel.Counts.ComparedCases != 0 || repNoModel.Counts.ExcludedPairs != 1 || !strings.Contains(strings.ToLower(strings.Join(repNoModel.Excluded[0].Reasons, " ")), "no reported model") {
		t.Errorf("nomodel controlled = counts %+v excluded %+v", repNoModel.Counts, repNoModel.Excluded)
	}

	envFullNoModel, resFullNoModel := s.runJSON("compare", r1.Evaluations[0].ID, rNoModel.Evaluations[0].ID, "--change", "full-configuration")
	if resFullNoModel.exit != 0 || !envFullNoModel.OK {
		t.Fatalf("compare nomodel full: exit %d\n%s", resFullNoModel.exit, resFullNoModel.stdout)
	}
	var repFullNoModel compareReport
	decodeData(t, envFullNoModel, &repFullNoModel)
	if repFullNoModel.Counts.ComparedCases != 1 || repFullNoModel.Counts.ExcludedPairs != 0 {
		t.Errorf("nomodel full-configuration = counts %+v excluded %+v", repFullNoModel.Counts, repFullNoModel.Excluded)
	}

	adapter.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"case": "geo:1"}, "events": rawEvents([]string{
			`{"type":"start","contract":1,"adapter":{"name":"scripted","version":"0.3.1"},"harness":{"name":"Harness A","version":"1.0.0"}}`,
			`{"type":"settings","model":"replay-model-1","effort":"low","tools":[],"skills":[],"permissionMode":"default","invokedSkills":[]}`,
		})},
	}, nil)
	rCutOff, outCutOff := runConfirmed(t, s, planNoModel)
	if outCutOff.exit != 3 {
		t.Fatalf("cutoff run exit %d, want 3\n%s", outCutOff.exit, outCutOff.stdout)
	}
	envInc, resInc := s.runJSON("compare", r1.Evaluations[0].ID, rCutOff.Evaluations[0].ID, "--change", "skill-revision")
	if resInc.exit != 0 || !envInc.OK {
		t.Fatalf("compare cutoff: exit %d\n%s", resInc.exit, resInc.stdout)
	}
	var repInc compareReport
	decodeData(t, envInc, &repInc)
	if repInc.Counts.Regressions != 0 || repInc.Counts.Gains != 0 || repInc.Counts.Inconclusive != 2 {
		t.Errorf("cutoff compare = counts %+v (must be inconclusive, never regression)", repInc.Counts)
	}
}

func TestCompareDeniedFoldersAndEarlierConversation(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeFile("skills/v1/SKILL.md", "---\nname: helper\n---\nVersion 1\n", 0o600)
	s.writeFile("skills/v2/SKILL.md", "---\nname: helper\n---\nVersion 2\n", 0o600)
	s.writeSuite("evals/geo.json", oneCaseSuite)

	adapter := s.newReplayAdapter("replay", nil, "", 0)
	adapter.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"case": "geo:7"}, "events": rawEvents(eventsWithSettings("Harness A", "1.0.0", "replay-model-1", "low", map[string]any{
			"deniedReads": []string{"/denied/suite", "/denied/skill-v1"},
			"history":     "conv-1",
		}, "Port Amsel"))},
	}, nil)
	adapter.register("replay")

	p1 := s.writePlan("p1.json", `{
	  "version": 1,
	  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
	  "targets": {"base": {"adapter": "replay", "model": "replay-model-1", "effort": "low", "skills": {"helper": {"path": "skills/v1"}}}}
	}`)
	r1, out1 := runConfirmed(t, s, p1)
	if out1.exit != 0 {
		t.Fatalf("p1 run exit %d\n%s", out1.exit, out1.stdout)
	}

	adapter.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"case": "geo:7"}, "events": rawEvents(eventsWithSettings("Harness A", "1.0.0", "replay-model-1", "low", map[string]any{
			"deniedReads": []string{"/denied/suite", "/denied/skill-v2"},
			"history":     "conv-1",
		}, "Port Amsel"))},
	}, nil)
	p2 := s.writePlan("p2.json", `{
	  "version": 1,
	  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
	  "targets": {"cand": {"adapter": "replay", "model": "replay-model-1", "effort": "low", "skills": {"helper": {"path": "skills/v2"}}}}
	}`)
	r2, out2 := runConfirmed(t, s, p2)
	if out2.exit != 0 {
		t.Fatalf("p2 run exit %d\n%s", out2.exit, out2.stdout)
	}

	env, res := s.runJSON("compare", r1.Evaluations[0].ID, r2.Evaluations[0].ID, "--change", "skill-revision")
	if res.exit != 0 || !env.OK {
		t.Fatalf("compare denied+history: exit %d\n%s", res.exit, res.stdout)
	}
	var rep compareReport
	decodeData(t, env, &rep)
	if rep.Counts.ComparedCases != 1 || rep.Counts.ExcludedPairs != 0 {
		t.Errorf("deniedReads diff should not exclude pair: counts %+v excluded %+v", rep.Counts, rep.Excluded)
	}
	hasDeniedChange := false
	for _, ch := range rep.Changed {
		if ch.Field == "deniedReads" {
			hasDeniedChange = true
		}
	}
	if !hasDeniedChange {
		t.Errorf("expected deniedReads in changed: %+v", rep.Changed)
	}
	plainDenied := s.run("compare", r1.Evaluations[0].ID, r2.Evaluations[0].ID, "--change", "skill-revision")
	if plainDenied.exit != 0 || !strings.Contains(plainDenied.stdout, "/denied/skill-v1") || !strings.Contains(plainDenied.stdout, "/denied/skill-v2") {
		t.Errorf("plain deniedReads diff missing exact paths:\n%s", plainDenied.stdout)
	}

	r1SameDenied, outSameDenied := runConfirmed(t, s, p1)
	if outSameDenied.exit != 0 {
		t.Fatalf("same denied run exit %d\n%s", outSameDenied.exit, outSameDenied.stdout)
	}
	envSameDenied, resSameDenied := s.runJSON("compare", r2.Evaluations[0].ID, r1SameDenied.Evaluations[0].ID, "--change", "skill-revision")
	if resSameDenied.exit != 0 || !envSameDenied.OK {
		t.Fatalf("compare same deniedReads control: exit %d\n%s", resSameDenied.exit, resSameDenied.stdout)
	}
	var repSameDenied compareReport
	decodeData(t, envSameDenied, &repSameDenied)
	for _, ch := range repSameDenied.Changed {
		if ch.Field == "deniedReads" {
			t.Errorf("matching deniedReads should be fixed, not changed: %+v", repSameDenied.Changed)
		}
	}
	hasDeniedFixed := false
	for _, fx := range repSameDenied.Fixed {
		if fx.Field == "deniedReads" {
			hasDeniedFixed = true
		}
	}
	if !hasDeniedFixed {
		t.Errorf("matching deniedReads missing from fixed: %+v", repSameDenied.Fixed)
	}
	hasConvDisclosure := false
	for _, d := range rep.Disclosures {
		if strings.Contains(strings.ToLower(d), "earlier") {
			hasConvDisclosure = true
		}
	}
	if !hasConvDisclosure {
		t.Errorf("expected earlier conversation disclosure in %+v", rep.Disclosures)
	}

	adapter.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"case": "geo:7"}, "events": rawEvents(eventsWithSettings("Harness A", "1.0.0", "replay-model-1", "low", map[string]any{
			"deniedReads": []string{"/denied/suite", "/denied/skill-v2"},
			"history":     "conv-2",
		}, "Port Amsel"))},
	}, nil)
	r3, out3 := runConfirmed(t, s, p2)
	if out3.exit != 0 {
		t.Fatalf("p3 run exit %d\n%s", out3.exit, out3.stdout)
	}
	envDiffHist, resDiffHist := s.runJSON("compare", r1.Evaluations[0].ID, r3.Evaluations[0].ID, "--change", "full-configuration")
	if resDiffHist.exit != 0 || !envDiffHist.OK {
		t.Fatalf("compare diff history: exit %d\n%s", resDiffHist.exit, resDiffHist.stdout)
	}
	var repDiffHist compareReport
	decodeData(t, envDiffHist, &repDiffHist)
	hasHistChange := false
	for _, ch := range repDiffHist.Changed {
		if ch.Field == "history" {
			hasHistChange = true
		}
	}
	if !hasHistChange {
		t.Errorf("expected history in changed: %+v", repDiffHist.Changed)
	}
}

func TestRunPlanComparisonsAndShowChangeFilter(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeFile("skills/v1/SKILL.md", "---\nname: helper\n---\nVersion 1\n", 0o600)
	s.writeFile("skills/v2/SKILL.md", "---\nname: helper\n---\nVersion 2\n", 0o600)

	suite := `{
	  "version": 1,
	  "evals": [
	    {"id": 1, "name": "reg", "prompt": "Capital?", "checks": [{"name": "capital", "type": "regex", "pattern": "Port Amsel"}]},
	    {"id": 2, "name": "gain", "prompt": "River?", "checks": [{"name": "river", "type": "regex", "pattern": "River Orin"}]},
	    {"id": 3, "name": "same", "prompt": "Peak?", "checks": [{"name": "peak", "type": "regex", "pattern": "Mount Kestrel"}]}
	  ]
	}`
	s.writeSuite("evals/geo.json", suite)

	adapterBase := s.newReplayAdapter("replay-base", nil, "", 0)
	adapterBase.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"case": "geo:1"}, "events": rawEvents(eventsWithSettings("Harness A", "1.0.0", "replay-model-1", "low", nil, "Port Amsel"))},
		{"when": map[string]any{"case": "geo:2"}, "events": rawEvents(eventsWithSettings("Harness A", "1.0.0", "replay-model-1", "low", nil, "Wrong River"))},
		{"when": map[string]any{"case": "geo:3"}, "events": rawEvents(eventsWithSettings("Harness A", "1.0.0", "replay-model-1", "low", nil, "Mount Kestrel"))},
	}, nil)
	adapterBase.register("replay-base")

	adapterCand := s.newReplayAdapter("replay-cand", nil, "", 0)
	adapterCand.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"case": "geo:1"}, "events": rawEvents(eventsWithSettings("Harness A", "1.0.0", "replay-model-1", "low", nil, "Wrong Capital"))},
		{"when": map[string]any{"case": "geo:2"}, "events": rawEvents(eventsWithSettings("Harness A", "1.0.0", "replay-model-1", "low", nil, "River Orin"))},
		{"when": map[string]any{"case": "geo:3"}, "events": rawEvents(eventsWithSettings("Harness A", "1.0.0", "replay-model-1", "low", nil, "Mount Kestrel"))},
	}, nil)
	adapterCand.register("replay-cand")

	adapterOther := s.newReplayAdapter("replay-other", nil, "", 0)
	adapterOther.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"case": "geo:1"}, "events": rawEvents(eventsWithSettings("Harness A", "1.0.0", "replay-model-1", "low", nil, "Wrong Capital"))},
		{"when": map[string]any{"case": "geo:2"}, "events": rawEvents(eventsWithSettings("Harness A", "1.0.0", "replay-model-1", "low", nil, "Wrong River"))},
		{"when": map[string]any{"case": "geo:3"}, "events": rawEvents(eventsWithSettings("Harness A", "1.0.0", "replay-model-1", "low", nil, "Mount Kestrel"))},
	}, nil)
	adapterOther.register("replay-other")

	planPath := s.writePlan("plan.json", `{
	  "version": 1,
	  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
	  "defaults": {"model": "replay-model-1", "effort": "low"},
	  "targets": {
	    "base": {"adapter": "replay-base", "skills": {"helper": {"path": "skills/v1"}}},
	    "cand": {"adapter": "replay-cand", "skills": {"helper": {"path": "skills/v2"}}},
	    "other": {"adapter": "replay-other", "skills": {"helper": {"path": "skills/v1"}}}
	  },
	  "comparisons": [
	    {"baseline": "base", "candidate": "cand", "change": "skill-revision"}
	  ]
	}`)

	plainRes := s.runAnswering("y\n", "run", planPath)
	if plainRes.exit != 1 {
		t.Fatalf("plain run exit %d, want 1\nstdout:\n%s\nstderr:\n%s", plainRes.exit, plainRes.stdout, plainRes.stderr)
	}
	if !strings.Contains(plainRes.stdout, "Comparisons:") || !strings.Contains(plainRes.stdout, "evalspan compare ") || !strings.Contains(plainRes.stdout, "--change skill-revision") {
		t.Errorf("plain run summary missing comparison summary/command:\n%s", plainRes.stdout)
	}

	jsonRes := s.runAnswering("y\n", "--json", "1", "run", planPath)
	if jsonRes.exit != 1 {
		t.Fatalf("json run exit %d, want 1\n%s", jsonRes.exit, jsonRes.stdout)
	}
	env := parseEnvelope(t, jsonRes.commandOutput)
	var ran struct {
		Batch       string `json:"batch"`
		Folder      string `json:"folder"`
		Evaluations []struct {
			ID     string `json:"id"`
			Target string `json:"target"`
		} `json:"evaluations"`
		Comparisons []struct {
			Change         string `json:"change"`
			CompareCommand string `json:"compareCommand"`
			Baseline       struct {
				EvaluationID string `json:"evaluationId"`
				Target       string `json:"target"`
			} `json:"baseline"`
			Candidate struct {
				EvaluationID string `json:"evaluationId"`
				Target       string `json:"target"`
			} `json:"candidate"`
			Counts struct {
				Regressions   int `json:"regressions"`
				Gains         int `json:"gains"`
				ExcludedPairs int `json:"excludedPairs"`
			} `json:"counts"`
		} `json:"comparisons"`
	}
	decodeData(t, env, &ran)
	if len(ran.Comparisons) != 1 {
		t.Fatalf("run comparisons = %+v, want 1", ran.Comparisons)
	}
	cmp := ran.Comparisons[0]
	if cmp.Change != "skill-revision" || cmp.Counts.Regressions != 0 || cmp.Counts.Gains != 0 || cmp.Counts.ExcludedPairs != 3 {
		t.Fatalf("different adapters under skill-revision should exclude all 3 pairs: %+v", cmp)
	}

	sameAdapter := s.newReplayAdapter("replay-same", nil, "", 0)
	sameAdapter.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"case": "geo:1", "model": "replay-model-1"}, "events": rawEvents(eventsWithSettings("Harness A", "1.0.0", "replay-model-1", "low", nil, "Port Amsel"))},
		{"when": map[string]any{"case": "geo:2", "model": "replay-model-1"}, "events": rawEvents(eventsWithSettings("Harness A", "1.0.0", "replay-model-1", "low", nil, "Wrong River"))},
		{"when": map[string]any{"case": "geo:3", "model": "replay-model-1"}, "events": rawEvents(eventsWithSettings("Harness A", "1.0.0", "replay-model-1", "low", nil, "Mount Kestrel"))},
		{"when": map[string]any{"case": "geo:1", "model": "replay-model-2"}, "events": rawEvents(eventsWithSettings("Harness A", "1.0.0", "replay-model-2", "low", nil, "Wrong Capital"))},
		{"when": map[string]any{"case": "geo:2", "model": "replay-model-2"}, "events": rawEvents(eventsWithSettings("Harness A", "1.0.0", "replay-model-2", "low", nil, "River Orin"))},
		{"when": map[string]any{"case": "geo:3", "model": "replay-model-2"}, "events": rawEvents(eventsWithSettings("Harness A", "1.0.0", "replay-model-2", "low", nil, "Mount Kestrel"))},
		{"when": map[string]any{"case": "geo:1", "model": "replay-model-3"}, "events": rawEvents(eventsWithSettings("Harness A", "1.0.0", "replay-model-3", "low", nil, "Wrong Capital"))},
		{"when": map[string]any{"case": "geo:2", "model": "replay-model-3"}, "events": rawEvents(eventsWithSettings("Harness A", "1.0.0", "replay-model-3", "low", nil, "Wrong River"))},
		{"when": map[string]any{"case": "geo:3", "model": "replay-model-3"}, "events": rawEvents(eventsWithSettings("Harness A", "1.0.0", "replay-model-3", "low", nil, "Mount Kestrel"))},
	}, nil)
	sameAdapter.register("replay-same")

	modelPlan := s.writePlan("plan-model.json", `{
	  "version": 1,
	  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
	  "defaults": {"adapter": "replay-same", "effort": "low"},
	  "targets": {
	    "base": {"model": "replay-model-1"},
	    "cand": {"model": "replay-model-2"},
	    "other": {"model": "replay-model-3"}
	  },
	  "comparisons": [
	    {"baseline": "base", "candidate": "cand", "change": "model"}
	  ]
	}`)
	modelRes := s.runAnswering("y\n", "--json", "1", "run", modelPlan)
	if modelRes.exit != 1 {
		t.Fatalf("model run exit %d, want 1\n%s", modelRes.exit, modelRes.stdout)
	}
	modelEnv := parseEnvelope(t, modelRes.commandOutput)
	decodeData(t, modelEnv, &ran)
	if len(ran.Comparisons) != 1 {
		t.Fatalf("model run comparisons = %+v", ran.Comparisons)
	}
	cmp = ran.Comparisons[0]
	if cmp.Change != "model" || cmp.Counts.Regressions != 1 || cmp.Counts.Gains != 1 || cmp.Counts.ExcludedPairs != 0 {
		t.Fatalf("model comparison summary = %+v", cmp)
	}
	wantCmd := "evalspan compare " + cmp.Baseline.EvaluationID + " " + cmp.Candidate.EvaluationID + " --change model"
	if cmp.CompareCommand != wantCmd {
		t.Errorf("compareCommand = %q, want %q", cmp.CompareCommand, wantCmd)
	}

	directEnv, directRes := s.runJSON("compare", cmp.Baseline.EvaluationID, cmp.Candidate.EvaluationID, "--change", "model")
	if directRes.exit != 0 || !directEnv.OK {
		t.Fatalf("direct compare: exit %d\n%s", directRes.exit, directRes.stdout)
	}
	var directRep compareReport
	decodeData(t, directEnv, &directRep)
	if directRep.Counts.Regressions != cmp.Counts.Regressions || directRep.Counts.Gains != cmp.Counts.Gains || directRep.Counts.ExcludedPairs != cmp.Counts.ExcludedPairs {
		t.Errorf("direct compare %+v != run summary %+v", directRep.Counts, cmp.Counts)
	}

	showEnv, showRes := s.runJSON("show", ran.Batch, "--change", "model")
	if showRes.exit != 0 || !showEnv.OK {
		t.Fatalf("show --change model: exit %d\n%s", showRes.exit, showRes.stdout)
	}
	var fv struct {
		Findings []struct {
			Target string `json:"target"`
			Case   string `json:"case"`
			Check  string `json:"check"`
		} `json:"findings"`
	}
	decodeData(t, showEnv, &fv)
	if len(fv.Findings) != 4 {
		t.Fatalf("show --change model findings = %+v, want 4 (geo:1 & geo:2 on base & cand)", fv.Findings)
	}
	for _, f := range fv.Findings {
		if f.Target == "other" || f.Case == "geo:3" {
			t.Errorf("show --change model leaked unrelated finding %+v", f)
		}
	}

	candEnv, candRes := s.runJSON("show", cmp.Candidate.EvaluationID, "--change", "model")
	if candRes.exit != 0 || !candEnv.OK {
		t.Fatalf("show cand --change model: exit %d\n%s", candRes.exit, candRes.stdout)
	}
	decodeData(t, candEnv, &fv)
	if len(fv.Findings) != 2 {
		t.Errorf("show cand --change model = %+v, want 2", fv.Findings)
	}

	wrongChangeEnv, wrongChangeRes := s.runJSON("show", ran.Batch, "--change", "skill-revision")
	if wrongChangeRes.exit != 0 || !wrongChangeEnv.OK {
		t.Fatalf("show --change skill-revision: exit %d\n%s", wrongChangeRes.exit, wrongChangeRes.stdout)
	}
	decodeData(t, wrongChangeEnv, &fv)
	if len(fv.Findings) != 0 {
		t.Errorf("show --change skill-revision on model batch = %+v, want 0", fv.Findings)
	}

	resultPath := filepath.Join(ran.Folder, "result.json")
	origResult, err := os.ReadFile(resultPath)
	if err != nil {
		t.Fatal(err)
	}
	tampered := strings.Replace(string(origResult), `"regressions": 1`, `"regressions": 0`, 1)
	if tampered == string(origResult) {
		t.Fatalf("could not tamper regressions in result.json")
	}
	if err := os.WriteFile(resultPath, []byte(tampered), 0o600); err != nil {
		t.Fatal(err)
	}
	tampEnv, tampRes := s.runJSON("show", ran.Batch)
	expectError(t, tampEnv, tampRes, 6, "batch_unreadable")
	if err := os.WriteFile(resultPath, origResult, 0o600); err != nil {
		t.Fatal(err)
	}
	okEnv, okRes := s.runJSON("show", ran.Batch)
	if okRes.exit != 0 || !okEnv.OK {
		t.Fatalf("show after restoring result.json: exit %d\n%s", okRes.exit, okRes.stdout)
	}
}

func TestComparisonDifferenceNeverChangesExitCode(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeFile("skills/v1/SKILL.md", "---\nname: helper\n---\nVersion 1\n", 0o600)
	s.writeFile("skills/v2/SKILL.md", "---\nname: helper\n---\nVersion 2\n", 0o600)
	s.writeSuite("evals/geo.json", oneCaseSuite)

	adapter := s.newReplayAdapter("replay", nil, "", 0)
	adapter.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"model": "replay-model-1"}, "events": rawEvents(answerEventsFor("replay-model-1", "low", "Port Amsel"))},
		{"when": map[string]any{"model": "replay-model-2"}, "events": rawEvents(answerEventsFor("replay-model-2", "low", "Port Amsel"))},
	}, nil)
	adapter.register("replay")

	excludedPlan := s.writePlan("plan-excluded.json", `{
	  "version": 1,
	  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
	  "defaults": {"adapter": "replay", "effort": "low"},
	  "targets": {
	    "base": {"model": "replay-model-1", "skills": {"helper": {"path": "skills/v1"}}},
	    "cand": {"model": "replay-model-2", "skills": {"helper": {"path": "skills/v2"}}}
	  },
	  "comparisons": [
	    {"baseline": "base", "candidate": "cand", "change": "skill-revision"}
	  ]
	}`)
	res := s.runAnswering("y\n", "--json", "1", "run", excludedPlan)
	if res.exit != 0 {
		t.Fatalf("run with excluded comparison pairs exited %d, want 0\n%s%s", res.exit, res.stdout, res.stderr)
	}
	env := parseEnvelope(t, res.commandOutput)
	var ran struct {
		Batch       string `json:"batch"`
		Comparisons []struct {
			Counts struct {
				ExcludedPairs int `json:"excludedPairs"`
			} `json:"counts"`
		} `json:"comparisons"`
	}
	decodeData(t, env, &ran)
	if len(ran.Comparisons) != 1 || ran.Comparisons[0].Counts.ExcludedPairs != 1 {
		t.Fatalf("excluded plan comparisons = %+v", ran.Comparisons)
	}

	showEnv, showRes := s.runJSON("show", ran.Batch, "--change", "skill-revision")
	if showRes.exit != 0 || !showEnv.OK {
		t.Fatalf("show excluded --change: exit %d\n%s", showRes.exit, showRes.stdout)
	}
	var fv struct {
		Findings []json.RawMessage `json:"findings"`
	}
	decodeData(t, showEnv, &fv)
	if len(fv.Findings) != 0 {
		t.Errorf("show --change matched excluded pair: %+v", fv.Findings)
	}
	adapter.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"model": "replay-model-1"}, "events": rawEvents(answerEventsFor("replay-model-1", "low", "Port Amsel"))},
		{"when": map[string]any{"model": "replay-model-2"}, "events": rawEvents(answerEventsFor("replay-model-2", "low", "Wrong"))},
	}, nil)
	failed, out := runConfirmed(t, s, excludedPlan)
	if out.exit != 1 || failed.Outcome != "failed" {
		t.Fatalf("failed candidate: exit %d %s", out.exit, out.stdout)
	}
	decodeData(t, parseEnvelope(t, out.commandOutput), &ran)
	if len(ran.Comparisons) != 1 || ran.Comparisons[0].Counts.ExcludedPairs != 1 {
		t.Errorf("failed run exclusion: %+v", ran.Comparisons)
	}
}

func TestCompareMultiTrialMissingCaseAndUnsafeHome(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeSuite("evals/base.json", `{
	  "version": 1,
	  "evals": [
	    {"id": 1, "runs": 3, "prompt": "Capital?", "checks": [{"name": "capital", "type": "regex", "pattern": "Port Amsel"}]},
	    {"id": 2, "runs": 1, "prompt": "Only in base?", "checks": [{"name": "only", "type": "regex", "pattern": "Yes"}]}
	  ]
	}`)
	s.writeSuite("evals/cand.json", `{
	  "version": 1,
	  "evals": [
	    {"id": 1, "runs": 3, "prompt": "Capital?", "checks": [{"name": "capital", "type": "regex", "pattern": "Port Amsel"}]}
	  ]
	}`)

	adapter := s.newReplayAdapter("replay", nil, "", 0)
	adapter.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"case": "geo:1", "trial": 1, "model": "replay-model-1"}, "events": rawEvents(answerEventsFor("replay-model-1", "low", "Port Amsel"))},
		{"when": map[string]any{"case": "geo:1", "trial": 2, "model": "replay-model-1"}, "events": rawEvents(answerEventsFor("replay-model-1", "low", "Port Amsel"))},
		{"when": map[string]any{"case": "geo:1", "trial": 3, "model": "replay-model-1"}, "events": rawEvents(answerEventsFor("replay-model-1", "low", "Wrong"))},
		{"when": map[string]any{"case": "geo:2", "model": "replay-model-1"}, "events": rawEvents(answerEventsFor("replay-model-1", "low", "Yes"))},
		{"when": map[string]any{"case": "geo:1", "trial": 1, "model": "replay-model-2"}, "events": rawEvents(answerEventsFor("replay-model-2", "low", "Port Amsel"))},
		{"when": map[string]any{"case": "geo:1", "trial": 2, "model": "replay-model-2"}, "events": rawEvents(answerEventsFor("replay-model-2", "low", "Wrong"))},
		{"when": map[string]any{"case": "geo:1", "trial": 3, "model": "replay-model-2"}, "events": rawEvents(answerEventsFor("replay-model-2", "low", "Wrong"))},
	}, nil)
	adapter.register("replay")

	pBase := s.writePlan("p-base.json", `{
	  "version": 1,
	  "suites": {"geo": {"format": "evalspan", "file": "evals/base.json"}},
	  "targets": {"alpha": {"adapter": "replay", "model": "replay-model-1", "effort": "low"}}
	}`)
	rBase, outBase := runConfirmed(t, s, pBase)
	if outBase.exit != 1 {
		t.Fatalf("base run exit %d\n%s", outBase.exit, outBase.stdout)
	}
	pCand := s.writePlan("p-cand.json", `{
	  "version": 1,
	  "suites": {"geo": {"format": "evalspan", "file": "evals/cand.json"}},
	  "targets": {"beta": {"adapter": "replay", "model": "replay-model-2", "effort": "low"}}
	}`)
	rCand, outCand := runConfirmed(t, s, pCand)
	if outCand.exit != 1 {
		t.Fatalf("cand run exit %d\n%s", outCand.exit, outCand.stdout)
	}

	env, res := s.runJSON("compare", rBase.Evaluations[0].ID, rCand.Evaluations[0].ID, "--change", "model")
	if res.exit != 0 || !env.OK {
		t.Fatalf("multi-trial compare: exit %d\n%s", res.exit, res.stdout)
	}
	var rep compareReport
	decodeData(t, env, &rep)
	if rep.Counts.Cases != 2 || rep.Counts.ComparedCases != 1 || rep.Counts.Regressions != 1 || rep.Counts.ExcludedPairs != 1 {
		t.Errorf("multi-trial compare counts = %+v, excluded = %+v", rep.Counts, rep.Excluded)
	}
	if len(rep.Cases) != 1 || len(rep.Cases[0].BaselineTrialIDs) != 3 || len(rep.Cases[0].CandidateTrialIDs) != 3 {
		t.Errorf("multi-trial trial IDs = %+v", rep.Cases)
	}
	if len(rep.Excluded) != 1 || rep.Excluded[0].Case != "geo:2" {
		t.Errorf("expected geo:2 excluded, got %+v", rep.Excluded)
	}

	if err := os.Chmod(rBase.Folder, 0o777); err != nil {
		t.Fatal(err)
	}
	unsafeEnv, unsafeRes := s.runJSON("compare", rBase.Evaluations[0].ID, rCand.Evaluations[0].ID, "--change", "model")
	expectError(t, unsafeEnv, unsafeRes, 2, "home_writable_by_others")
	if err := os.Chmod(rBase.Folder, 0o700); err != nil {
		t.Fatal(err)
	}
}

func TestCompareStrictDecodingAndReviewFixes(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeSuite("evals/geo.json", oneCaseSuite)
	adapter := s.newReplayAdapter("replay", answerEventsFor("replay-model-1", "low", "Port Amsel"), "", 0)
	adapter.register("replay")

	dupBaselinePlan := s.writePlan("dup-baseline.json", `{
	  "version": 1,
	  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
	  "defaults": {"adapter": "replay", "model": "replay-model-1"},
	  "targets": {"alpha": {}, "beta": {}},
	  "comparisons": [{"baseline": {"removeSkill": "a", "removeSkill": "b"}, "candidate": "beta", "change": "skill-availability"}]
	}`)
	dupEnv, dupRes := s.runJSON("preview", dupBaselinePlan)
	expectError(t, dupEnv, dupRes, 2, "plan_invalid")

	validPlan := s.writePlan("plan.json", `{
	  "version": 1,
	  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
	  "defaults": {"adapter": "replay", "model": "replay-model-1", "effort": "low"},
	  "targets": {"alpha": {}, "beta": {}}
	}`)
	ran, out := runConfirmed(t, s, validPlan)
	if out.exit != 0 {
		t.Fatalf("run exit %d\n%s", out.exit, out.stdout)
	}
	ids := evalIDByTarget(t, ran)

	eventsPath := filepath.Join(ran.Folder, "attempts", "1", "events.jsonl")
	origEvents, err := os.ReadFile(eventsPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(eventsPath, []byte("{corrupt\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	corruptEnv, corruptRes := s.runJSON("compare", ids["alpha"], ids["beta"], "--change", "skill-revision")
	expectError(t, corruptEnv, corruptRes, 6, "batch_unreadable")
	if err := os.WriteFile(eventsPath, origEvents, 0o600); err != nil {
		t.Fatal(err)
	}

	nullDetailAdapter := s.newReplayAdapter("replay-null", eventsWithSettings("Harness A", "1.0.0", "replay-model-1", "low", map[string]any{
		"contextFiles": nil,
	}, "Port Amsel"), "", 0)
	nullDetailAdapter.register("replay-null")
	nullPlan := s.writePlan("plan-null.json", `{
	  "version": 1,
	  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
	  "targets": {
	    "base": {"adapter": "replay", "model": "replay-model-1", "effort": "low"},
	    "gamma": {"adapter": "replay-null", "model": "replay-model-1", "effort": "low"}
	  },
	  "comparisons": [{"baseline": "base", "candidate": "gamma", "change": "context-delivery"}]
	}`)
	rNull, outNull := runConfirmed(t, s, nullPlan)
	if outNull.exit != 3 {
		t.Fatalf("null detail run exit %d, want 3\n%s", outNull.exit, outNull.stdout)
	}
	nullIDs := evalIDByTarget(t, rNull)
	nullEnv, nullRes := s.runJSON("compare", nullIDs["base"], nullIDs["gamma"], "--change", "context-delivery")
	if nullRes.exit != 0 || !nullEnv.OK {
		t.Fatalf("compare adapter-error null detail: exit %d\n%s", nullRes.exit, nullRes.stdout)
	}
	var nullRep compareReport
	decodeData(t, nullEnv, &nullRep)
	if nullRep.Counts.ComparedCases != 0 || nullRep.Counts.ExcludedPairs != 1 || !strings.Contains(strings.ToLower(strings.Join(nullRep.Excluded[0].Reasons, " ")), "adapter error") {
		t.Errorf("null detail adapter error must exclude pair: counts %+v excluded %+v", nullRep.Counts, nullRep.Excluded)
	}

	tamperedNullEvents := strings.Replace(string(origEvents), `"invokedSkills":[]}`, `"invokedSkills":[],"details":{"contextFiles":null}}`, 1)
	if tamperedNullEvents == string(origEvents) {
		t.Fatalf("could not inject null contextFiles into saved events.jsonl")
	}
	if err := os.WriteFile(eventsPath, []byte(tamperedNullEvents), 0o600); err != nil {
		t.Fatal(err)
	}
	tamperNullEnv, tamperNullRes := s.runJSON("compare", ids["alpha"], ids["beta"], "--change", "context-delivery")
	expectError(t, tamperNullEnv, tamperNullRes, 6, "batch_unreadable")
	if err := os.WriteFile(eventsPath, origEvents, 0o600); err != nil {
		t.Fatal(err)
	}

	undocAdapter := s.newReplayAdapter("replay-undoc", eventsWithSettings("Harness A", "1.0.0", "replay-model-1", "low", map[string]any{
		"conversationHistory": "should-be-ignored",
	}, "Port Amsel"), "", 0)
	undocAdapter.register("replay-undoc")
	undocPlan := s.writePlan("plan-undoc.json", `{
	  "version": 1,
	  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
	  "targets": {"delta": {"adapter": "replay-undoc", "model": "replay-model-1", "effort": "low"}}
	}`)
	rUndoc, outUndoc := runConfirmed(t, s, undocPlan)
	if outUndoc.exit != 0 {
		t.Fatalf("undoc run exit %d\n%s", outUndoc.exit, outUndoc.stdout)
	}
	undocEnv, undocRes := s.runJSON("compare", ids["alpha"], rUndoc.Evaluations[0].ID, "--change", "full-configuration")
	if undocRes.exit != 0 || !undocEnv.OK {
		t.Fatalf("compare undoc: exit %d\n%s", undocRes.exit, undocRes.stdout)
	}
	var undocRep compareReport
	decodeData(t, undocEnv, &undocRep)
	for _, ch := range undocRep.Changed {
		if ch.Field == "history" {
			t.Errorf("undocumented conversationHistory should not be treated as history: %+v", undocRep.Changed)
		}
	}
}

func TestCompareCorrectnessReviewFixes(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeSuite("evals/v1.json", `{
	  "version": 1,
	  "evals": [{"id": 1, "prompt": "Capital?", "checks": [
	    {"name": "capital", "type": "regex", "pattern": "Port Amsel"}
	  ]}]
	}`)
	s.writeSuite("evals/v2.json", `{
	  "version": 1,
	  "evals": [{"id": 1, "prompt": "Capital?", "checks": [
	    {"name": "capital", "type": "regex", "pattern": "Amsel City"}
	  ]}]
	}`)

	adapter := s.newReplayAdapter("replay", nil, "", 0)
	adapter.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"model": "replay-model-1"}, "events": rawEvents([]string{
			`{"type":"start","contract":1,"adapter":{"name":"scripted","version":"0.3.1"},"harness":{"name":"Harness A","version":"1.0.0"}}`,
			`{"type":"settings","model":"replay-model-1","tools":[],"skills":[],"permissionMode":"default","invokedSkills":[],"effort":"low"}`,
			`{"type":"message","agent":"caller","text":"Port Amsel","final":true}`,
			`{"type":"usage","inputTokens":10,"outputTokens":5,"cost":0,"estimated":false}`,
			`{"type":"end","status":"completed","reason":"finished","captured":true,"blindSpots":[]}`,
		})},
		{"when": map[string]any{"model": "replay-model-2"}, "events": rawEvents([]string{
			`{"type":"start","contract":1,"adapter":{"name":"scripted","version":"0.3.1"},"harness":{"name":"Harness A","version":"1.0.0"}}`,
			`{"type":"settings","model":"replay-model-2","tools":[],"skills":[],"permissionMode":"default","invokedSkills":[],"effort":"low"}`,
			`{"type":"message","agent":"caller","text":"Wrong","final":true}`,
			`{"type":"usage","inputTokens":10,"outputTokens":5,"cost":0,"estimated":false}`,
			`{"type":"end","status":"completed","reason":"finished","captured":true,"blindSpots":[]}`,
		})},
	}, nil)
	adapter.register("replay")

	cmpPlan := s.writePlan("plan-cmp.json", `{
	  "version": 1,
	  "suites": {"geo": {"format": "evalspan", "file": "evals/v1.json"}},
	  "defaults": {"adapter": "replay"},
	  "targets": {
	    "base": {"model": "replay-model-1"},
	    "cand": {"model": "replay-model-2"}
	  },
	  "comparisons": [
	    {"baseline": "base", "candidate": "cand", "change": "model"}
	  ]
	}`)
	ran, out := runConfirmed(t, s, cmpPlan)
	if out.exit != 1 {
		t.Fatalf("run exit %d\n%s", out.exit, out.stdout)
	}
	ids := evalIDByTarget(t, ran)

	gradesPath := filepath.Join(ran.Folder, "grades.jsonl")
	f, err := os.OpenFile(gradesPath, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(`{"attempt":2,"target":"cand","case":"geo:1","trial":1,"check":"capital","assessor":"maintainer","outcome":"failed","reason":"reviewed","time":"2026-12-28T13:00:00Z"}` + "\n"); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	showAfterGrade, showAfterRes := s.runJSON("show", ran.Batch)
	if showAfterRes.exit != 0 || !showAfterGrade.OK {
		t.Fatalf("show after appending human grade failed: exit %d\n%s", showAfterRes.exit, showAfterRes.stdout)
	}
	cmpAfterGrade, cmpAfterRes := s.runJSON("compare", ids["base"], ids["cand"], "--change", "model")
	if cmpAfterRes.exit != 0 || !cmpAfterGrade.OK {
		t.Fatalf("compare after appending human grade failed: exit %d\n%s", cmpAfterRes.exit, cmpAfterRes.stdout)
	}
	var cmpAfterRep compareReport
	decodeData(t, cmpAfterGrade, &cmpAfterRep)
	if cmpAfterRep.Counts.ComparedCases != 1 || cmpAfterRep.Counts.Regressions != 1 || cmpAfterRep.Counts.ExcludedPairs != 0 {
		t.Errorf("compare after human grade must match show --change: counts %+v excluded %+v", cmpAfterRep.Counts, cmpAfterRep.Excluded)
	}

	adapter.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"model": "replay-model-1"}, "events": rawEvents([]string{
			`{"type":"start","contract":1,"adapter":{"name":"scripted","version":"0.3.1"},"harness":{"name":"Harness A","version":"1.0.0"}}`,
			`{"type":"settings","model":"replay-model-1","tools":[],"skills":["extra-observed"],"permissionMode":"default","invokedSkills":[],"effort":"low"}`,
			`{"type":"message","agent":"caller","text":"Port Amsel","final":true}`,
			`{"type":"usage","inputTokens":10,"outputTokens":5,"cost":0,"estimated":false}`,
			`{"type":"end","status":"completed","reason":"finished","captured":true,"blindSpots":[]}`,
		})},
	}, nil)
	obsPlan := s.writePlan("plan-obs.json", `{
	  "version": 1,
	  "suites": {"geo": {"format": "evalspan", "file": "evals/v1.json"}},
	  "targets": {"obs": {"adapter": "replay", "model": "replay-model-1"}}
	}`)
	rObs, outObs := runConfirmed(t, s, obsPlan)
	if outObs.exit != 0 {
		t.Fatalf("obs run exit %d\n%s", outObs.exit, outObs.stdout)
	}
	obsEnv, obsRes := s.runJSON("compare", ids["base"], rObs.Evaluations[0].ID, "--change", "skill-revision")
	if obsRes.exit != 0 || !obsEnv.OK {
		t.Fatalf("compare obs skills: exit %d\n%s", obsRes.exit, obsRes.stdout)
	}
	var obsRep compareReport
	decodeData(t, obsEnv, &obsRep)
	if obsRep.Counts.ComparedCases != 0 || obsRep.Counts.ExcludedPairs != 1 {
		t.Errorf("observed skills difference with empty plan skills must exclude on skill-revision: counts %+v excluded %+v", obsRep.Counts, obsRep.Excluded)
	}

	errAdapter := s.newReplayAdapter("replay-err", []string{`{"type":"not-valid"}`}, "", 1)
	errAdapter.register("replay-err")
	errPlan := s.writePlan("plan-err.json", `{
	  "version": 1,
	  "suites": {"geo": {"format": "evalspan", "file": "evals/v1.json"}},
	  "targets": {"erred": {"adapter": "replay-err", "model": "replay-model-1"}}
	}`)
	rErr, outErr := runConfirmed(t, s, errPlan)
	if outErr.exit != 3 {
		t.Fatalf("err run exit %d, want 3\n%s", outErr.exit, outErr.stdout)
	}
	errEnv, errRes := s.runJSON("compare", ids["base"], rErr.Evaluations[0].ID, "--change", "harness")
	if errRes.exit != 0 || !errEnv.OK {
		t.Fatalf("compare adapter error: exit %d\n%s", errRes.exit, errRes.stdout)
	}
	var errRep compareReport
	decodeData(t, errEnv, &errRep)
	if errRep.Counts.ExcludedPairs != 1 {
		t.Fatalf("adapter error pair should be excluded: %+v", errRep.Counts)
	}
	reasons := strings.ToLower(strings.Join(errRep.Excluded[0].Reasons, " "))
	if !strings.Contains(reasons, "adapter error") || strings.Contains(reasons, "no reported model") {
		t.Errorf("adapter error exclusion should blame adapter error, not no reported model: %+v", errRep.Excluded[0].Reasons)
	}

	adapter.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"model": "replay-model-1"}, "events": rawEvents([]string{
			`{"type":"start","contract":1,"adapter":{"name":"scripted","version":"0.3.1"},"harness":{"name":"Harness A","version":"1.0.0"}}`,
			`{"type":"settings","model":"replay-model-1","tools":[],"skills":[],"permissionMode":"default","invokedSkills":[],"effort":"low"}`,
			`{"type":"message","agent":"caller","text":"Port Amsel","final":true}`,
			`{"type":"usage","inputTokens":10,"outputTokens":5,"cost":0,"estimated":false}`,
			`{"type":"end","status":"completed","reason":"finished","captured":true,"blindSpots":[]}`,
		})},
	}, nil)
	v2Plan := s.writePlan("plan-v2.json", `{
	  "version": 1,
	  "suites": {"geo": {"format": "evalspan", "file": "evals/v2.json"}},
	  "targets": {"v2": {"adapter": "replay", "model": "replay-model-1"}}
	}`)
	rV2, outV2 := runConfirmed(t, s, v2Plan)
	if outV2.exit != 1 {
		t.Fatalf("v2 run exit %d\n%s", outV2.exit, outV2.stdout)
	}
	plainChk := s.run("compare", ids["base"], rV2.Evaluations[0].ID, "--change", "skill-revision")
	if plainChk.exit != 0 {
		t.Fatalf("plain check version mismatch exit %d\n%s", plainChk.exit, plainChk.stderr)
	}
	if strings.Contains(plainChk.stdout, "--change full-configuration") {
		t.Errorf("check-version-only exclusion should not suggest --change full-configuration:\n%s", plainChk.stdout)
	}
	if !strings.Contains(plainChk.stdout, "trial-") {
		t.Errorf("plain excluded pair should show trial links:\n%s", plainChk.stdout)
	}

	evPath := filepath.Join(rObs.Folder, "attempts", "1", "events.jsonl")
	if err := os.Remove(evPath); err != nil {
		t.Fatal(err)
	}
	missEvEnv, missEvRes := s.runJSON("compare", ids["base"], rObs.Evaluations[0].ID, "--change", "skill-revision")
	if missEvRes.exit != 0 || !missEvEnv.OK {
		t.Fatalf("compare missing events.jsonl: exit %d\n%s", missEvRes.exit, missEvRes.stdout)
	}
	var missEvRep compareReport
	decodeData(t, missEvEnv, &missEvRep)
	if missEvRep.Counts.ComparedCases != 0 || missEvRep.Counts.ExcludedPairs != 1 {
		t.Errorf("missing events.jsonl on controlled comparison must exclude pair: counts %+v excluded %+v", missEvRep.Counts, missEvRep.Excluded)
	}
	for _, fx := range missEvRep.Fixed {
		if fx.Field == "contextFiles" {
			t.Errorf("missing events.jsonl must not claim contextFiles stayed fixed: %+v", fx)
		}
	}
}

func TestCompareBlastRadiusFixesAndControls(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeSuite("evals/one.json", `{
	  "version": 1,
	  "evals": [{"id": 1, "prompt": "Capital?", "checks": [
	    {"name": "capital", "type": "regex", "pattern": "Port Amsel"}
	  ]}]
	}`)
	s.writeSuite("evals/three.json", `{
	  "version": 1,
	  "evals": [{"id": 1, "prompt": "Capital?", "runs": 3, "checks": [
	    {"name": "capital", "type": "regex", "pattern": "Port Amsel"}
	  ]}]
	}`)
	s.writeSuite("evals/two.json", `{
	  "version": 1,
	  "evals": [{"id": 1, "prompt": "Capital?", "runs": 2, "checks": [
	    {"name": "capital", "type": "regex", "pattern": "Port Amsel"}
	  ]}]
	}`)
	s.writeFile("skills/alpha/SKILL.md", "---\nname: alpha\ndescription: alpha\n---\nUse Port Amsel.\n", 0o600)

	claudeLike := s.newReplayAdapter("claude-like", []string{
		`{"type":"start","contract":1,"adapter":{"name":"claude-like","version":"1.0.0"},"harness":{"name":"Claude Code","version":"1.0.0"}}`,
		`{"type":"settings","model":"replay-model-1","effort":"high","tools":["Read"],"skills":[],"permissionMode":"default","invokedSkills":[]}`,
		`{"type":"message","agent":"caller","text":"Port Amsel","final":true}`,
		`{"type":"usage","inputTokens":10,"outputTokens":5,"cost":0,"estimated":false}`,
		`{"type":"end","status":"completed","reason":"finished","captured":true,"blindSpots":[]}`,
	}, "", 0)
	claudeLike.register("claude-like")

	codexLike := s.newReplayAdapter("codex-like", []string{
		`{"type":"start","contract":1,"adapter":{"name":"codex-like","version":"1.0.0"},"harness":{"name":"Codex CLI","version":"1.0.0"}}`,
		`{"type":"settings","model":"replay-model-1","effort":"high","missing":["tools","skills","permissionMode","invokedSkills"]}`,
		`{"type":"message","agent":"caller","text":"Wrong","final":true}`,
		`{"type":"usage","inputTokens":10,"outputTokens":5,"cost":0,"estimated":false}`,
		`{"type":"end","status":"completed","reason":"finished","captured":true,"blindSpots":[]}`,
	}, "", 0)
	codexLike.register("codex-like")

	sameHarnessOmit := s.newReplayAdapter("same-harness-omit", nil, "", 0)
	sameHarnessOmit.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"model": "replay-model-1"}, "events": rawEvents([]string{
			`{"type":"start","contract":1,"adapter":{"name":"same-harness-omit","version":"1.0.0"},"harness":{"name":"Shared","version":"1.0.0"}}`,
			`{"type":"settings","model":"replay-model-1","effort":"high","tools":["Read"],"skills":[],"permissionMode":"default","invokedSkills":[]}`,
			`{"type":"message","agent":"caller","text":"Port Amsel","final":true}`,
			`{"type":"usage","inputTokens":10,"outputTokens":5,"cost":0,"estimated":false}`,
			`{"type":"end","status":"completed","reason":"finished","captured":true,"blindSpots":[]}`,
		})},
		{"when": map[string]any{"model": "replay-model-2"}, "events": rawEvents([]string{
			`{"type":"start","contract":1,"adapter":{"name":"same-harness-omit","version":"1.0.0"},"harness":{"name":"Shared","version":"1.0.0"}}`,
			`{"type":"settings","model":"replay-model-2","effort":"high","tools":["Read"],"permissionMode":"default","invokedSkills":[],"missing":["skills"]}`,
			`{"type":"message","agent":"caller","text":"Port Amsel","final":true}`,
			`{"type":"usage","inputTokens":10,"outputTokens":5,"cost":0,"estimated":false}`,
			`{"type":"end","status":"completed","reason":"finished","captured":true,"blindSpots":[]}`,
		})},
	}, nil)
	sameHarnessOmit.register("same-harness-omit")

	harnessPlan := s.writePlan("plan-harness.json", `{
	  "version": 1,
	  "suites": {"geo": {"format": "evalspan", "file": "evals/one.json"}},
	  "defaults": {"effort": "high"},
	  "targets": {
	    "claude": {"adapter": "claude-like", "model": "replay-model-1"},
	    "codex": {"adapter": "codex-like", "model": "replay-model-1"},
	    "m1": {"adapter": "same-harness-omit", "model": "replay-model-1"},
	    "m2": {"adapter": "same-harness-omit", "model": "replay-model-2"}
	  }
	}`)
	rHarness, outHarness := runConfirmed(t, s, harnessPlan)
	if outHarness.exit != 1 {
		t.Fatalf("harness run exit %d\n%s", outHarness.exit, outHarness.stdout)
	}
	hIDs := evalIDByTarget(t, rHarness)

	hEnv, hRes := s.runJSON("compare", hIDs["claude"], hIDs["codex"], "--change", "harness")
	if hRes.exit != 0 || !hEnv.OK {
		t.Fatalf("compare harness claude vs codex: exit %d\n%s", hRes.exit, hRes.stdout)
	}
	var hRep compareReport
	decodeData(t, hEnv, &hRep)
	if hRep.Counts.ComparedCases != 1 || hRep.Counts.Regressions != 1 || hRep.Counts.ExcludedPairs != 0 {
		t.Errorf("harness compare with asymmetric observed skills must compare: counts %+v excluded %+v", hRep.Counts, hRep.Excluded)
	}
	if !slices.Contains(hRep.Unverifiable, "observed skills were reported on only one evaluation") {
		t.Errorf("harness compare missing observed-skills unverifiable note: %+v", hRep.Unverifiable)
	}

	mCtrlEnv, mCtrlRes := s.runJSON("compare", hIDs["m1"], hIDs["m2"], "--change", "model")
	if mCtrlRes.exit != 0 || !mCtrlEnv.OK {
		t.Fatalf("compare model missing-skills control: exit %d\n%s", mCtrlRes.exit, mCtrlRes.stdout)
	}
	var mCtrlRep compareReport
	decodeData(t, mCtrlEnv, &mCtrlRep)
	if mCtrlRep.Counts.ComparedCases != 0 || mCtrlRep.Counts.ExcludedPairs != 1 {
		t.Errorf("model compare with one-sided observed skills must still exclude: counts %+v excluded %+v", mCtrlRep.Counts, mCtrlRep.Excluded)
	}

	undecAdapter := s.newReplayAdapter("undec", nil, "", 0)
	undecAdapter.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"model": "replay-model-1", "trial": 1}, "events": rawEvents(eventsWithSettings("Harness A", "1.0.0", "replay-model-1", "high", nil, "Port Amsel"))},
		{"when": map[string]any{"model": "replay-model-1", "trial": 2}, "events": rawEvents(eventsWithSettings("Harness A", "1.0.0", "replay-model-1", "high", nil, "Port Amsel"))},
		{"when": map[string]any{"model": "replay-model-1", "trial": 3}, "events": rawEvents(eventsWithSettings("Harness A", "1.0.0", "replay-model-1", "high", nil, "Wrong"))},
		{"when": map[string]any{"model": "replay-model-2", "trial": 1}, "events": rawEvents(eventsWithSettings("Harness A", "1.0.0", "replay-model-2", "high", nil, "Port Amsel"))},
		{"when": map[string]any{"model": "replay-model-2", "trial": 2}, "events": rawEvents([]string{
			`{"type":"start","contract":1,"adapter":{"name":"scripted","version":"0.3.1"},"harness":{"name":"Harness A","version":"1.0.0"}}`,
			`{"type":"settings","model":"replay-model-2","effort":"high","tools":[],"skills":[],"permissionMode":"default","invokedSkills":[]}`,
		})},
		{"when": map[string]any{"model": "replay-model-2", "trial": 3}, "events": rawEvents([]string{
			`{"type":"start","contract":1,"adapter":{"name":"scripted","version":"0.3.1"},"harness":{"name":"Harness A","version":"1.0.0"}}`,
			`{"type":"settings","model":"replay-model-2","effort":"high","tools":[],"skills":[],"permissionMode":"default","invokedSkills":[]}`,
		})},
		{"when": map[string]any{"model": "replay-model-3", "trial": 1}, "events": rawEvents(eventsWithSettings("Harness A", "1.0.0", "replay-model-3", "high", nil, "Port Amsel"))},
		{"when": map[string]any{"model": "replay-model-3", "trial": 2}, "events": rawEvents(eventsWithSettings("Harness A", "1.0.0", "replay-model-3", "high", nil, "Port Amsel"))},
		{"when": map[string]any{"model": "replay-model-3", "trial": 3}, "events": rawEvents(eventsWithSettings("Harness A", "1.0.0", "replay-model-3", "high", nil, "Port Amsel"))},
		{"when": map[string]any{"model": "replay-model-4", "trial": 1}, "events": rawEvents(eventsWithSettings("Harness A", "1.0.0", "replay-model-4", "high", nil, "Wrong"))},
		{"when": map[string]any{"model": "replay-model-4", "trial": 2}, "events": rawEvents(eventsWithSettings("Harness A", "1.0.0", "replay-model-4", "high", nil, "Wrong"))},
		{"when": map[string]any{"model": "replay-model-4", "trial": 3}, "events": rawEvents([]string{
			`{"type":"start","contract":1,"adapter":{"name":"scripted","version":"0.3.1"},"harness":{"name":"Harness A","version":"1.0.0"}}`,
			`{"type":"settings","model":"replay-model-4","effort":"high","tools":[],"skills":[],"permissionMode":"default","invokedSkills":[]}`,
		})},
	}, nil)
	undecAdapter.register("undec")

	undecPlan := s.writePlan("plan-undec.json", `{
	  "version": 1,
	  "suites": {"geo": {"format": "evalspan", "file": "evals/three.json"}},
	  "defaults": {"adapter": "undec", "effort": "high"},
	  "targets": {
	    "base-2of3": {"model": "replay-model-1"},
	    "cand-1p-2inc": {"model": "replay-model-2"},
	    "base-3of3": {"model": "replay-model-3"},
	    "cand-2f-1inc": {"model": "replay-model-4"}
	  }
	}`)
	rUndec, outUndec := runConfirmed(t, s, undecPlan)
	if outUndec.exit != 4 {
		t.Fatalf("undec run exit %d, want 4\n%s", outUndec.exit, outUndec.stdout)
	}
	uIDs := evalIDByTarget(t, rUndec)

	ambigEnv, ambigRes := s.runJSON("compare", uIDs["base-2of3"], uIDs["cand-1p-2inc"], "--change", "model")
	if ambigRes.exit != 0 || !ambigEnv.OK {
		t.Fatalf("compare ambiguous undecided: exit %d\n%s", ambigRes.exit, ambigRes.stdout)
	}
	var ambigRep compareReport
	decodeData(t, ambigEnv, &ambigRep)
	if ambigRep.Counts.Gains != 0 || ambigRep.Counts.Regressions != 0 || ambigRep.Counts.Inconclusive != 1 {
		t.Errorf("2/3 vs 1p+2inc must be inconclusive, never gain: counts %+v", ambigRep.Counts)
	}

	guarEnv, guarRes := s.runJSON("compare", uIDs["base-3of3"], uIDs["cand-2f-1inc"], "--change", "model")
	if guarRes.exit != 0 || !guarEnv.OK {
		t.Fatalf("compare guaranteed regression: exit %d\n%s", guarRes.exit, guarRes.stdout)
	}
	var guarRep compareReport
	decodeData(t, guarEnv, &guarRep)
	if guarRep.Counts.Regressions != 1 || guarRep.Counts.Inconclusive != 0 {
		t.Errorf("3/3 vs 0p+2f+1inc must be a guaranteed regression: counts %+v", guarRep.Counts)
	}

	driftAdapter := s.newReplayAdapter("drift", nil, "", 0)
	driftAdapter.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"model": "replay-model-1", "trial": 1}, "events": rawEvents([]string{
			`{"type":"start","contract":1,"adapter":{"name":"drift","version":"1.0.0"},"harness":{"name":"Harness A","version":"1.0.0"}}`,
			`{"type":"settings","model":"replay-model-1","effort":"high","tools":["Read","Write"],"skills":["alpha"],"permissionMode":"default","invokedSkills":[]}`,
			`{"type":"message","agent":"caller","text":"Port Amsel","final":true}`,
			`{"type":"usage","inputTokens":10,"outputTokens":5,"cost":0,"estimated":false}`,
			`{"type":"end","status":"completed","reason":"finished","captured":true,"blindSpots":[]}`,
		})},
		{"when": map[string]any{"model": "replay-model-1", "trial": 2}, "events": rawEvents([]string{
			`{"type":"start","contract":1,"adapter":{"name":"drift","version":"1.0.0"},"harness":{"name":"Harness A","version":"1.0.0"}}`,
			`{"type":"settings","model":"replay-model-1","effort":"high","tools":["Read"],"skills":[],"invokedSkills":[],"missing":["permissionMode"]}`,
			`{"type":"message","agent":"caller","text":"Port Amsel","final":true}`,
			`{"type":"usage","inputTokens":10,"outputTokens":5,"cost":0,"estimated":false}`,
			`{"type":"end","status":"completed","reason":"finished","captured":true,"blindSpots":[]}`,
		})},
		{"when": map[string]any{"model": "replay-model-2"}, "events": rawEvents([]string{
			`{"type":"start","contract":1,"adapter":{"name":"drift","version":"1.0.0"},"harness":{"name":"Harness A","version":"1.0.0"}}`,
			`{"type":"settings","model":"replay-model-2","effort":"high","tools":["Read","Write"],"skills":["alpha"],"permissionMode":"default","invokedSkills":[]}`,
			`{"type":"message","agent":"caller","text":"Port Amsel","final":true}`,
			`{"type":"usage","inputTokens":10,"outputTokens":5,"cost":0,"estimated":false}`,
			`{"type":"end","status":"completed","reason":"finished","captured":true,"blindSpots":[]}`,
		})},
	}, nil)
	driftAdapter.register("drift")

	driftPlan := s.writePlan("plan-drift.json", `{
	  "version": 1,
	  "suites": {"geo": {"format": "evalspan", "file": "evals/two.json"}},
	  "defaults": {"adapter": "drift", "effort": "high"},
	  "targets": {
	    "base": {"model": "replay-model-1"},
	    "cand": {"model": "replay-model-2"}
	  }
	}`)
	rDrift, outDrift := runConfirmed(t, s, driftPlan)
	if outDrift.exit != 0 {
		t.Fatalf("drift run exit %d\n%s", outDrift.exit, outDrift.stdout)
	}
	drIDs := evalIDByTarget(t, rDrift)
	drEnv, drRes := s.runJSON("compare", drIDs["base"], drIDs["cand"], "--change", "model")
	if drRes.exit != 0 || !drEnv.OK {
		t.Fatalf("compare drift: exit %d\n%s", drRes.exit, drRes.stdout)
	}
	var drRep compareReport
	decodeData(t, drEnv, &drRep)
	if drRep.Counts.ComparedCases != 0 || drRep.Counts.ExcludedPairs != 1 {
		t.Errorf("multi-trial tool/skill/permissionMode drift must exclude: counts %+v excluded %+v", drRep.Counts, drRep.Excluded)
	}
	for _, fx := range drRep.Fixed {
		if fx.Field == "tools" || fx.Field == "permissionMode" || fx.Field == "skills" {
			t.Errorf("drifting field %q must not be reported as fixed: %+v", fx.Field, fx)
		}
	}

	leakAdapter := s.newReplayAdapter("leak", nil, "", 0)
	leakAdapter.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"model": "replay-model-1"}, "events": rawEvents([]string{
			`{"type":"start","contract":1,"adapter":{"name":"leak","version":"1.0.0"},"harness":{"name":"Harness A","version":"1.0.0"}}`,
			`{"type":"settings","model":"replay-model-1","effort":"high","tools":["Read"],"skills":["alpha"],"permissionMode":"default","invokedSkills":[]}`,
			`{"type":"message","agent":"caller","text":"Port Amsel","final":true}`,
			`{"type":"usage","inputTokens":10,"outputTokens":5,"cost":0,"estimated":false}`,
			`{"type":"end","status":"completed","reason":"finished","captured":true,"blindSpots":[]}`,
		})},
	}, nil)
	leakAdapter.register("leak")

	leakPlan := s.writePlan("plan-leak.json", `{
	  "version": 1,
	  "suites": {"geo": {"format": "evalspan", "file": "evals/one.json"}},
	  "defaults": {"adapter": "leak", "model": "replay-model-1", "effort": "high"},
	  "targets": {
	    "no-skill": {},
	    "with-alpha": {"skills": {"alpha": {"path": "skills/alpha"}}}
	  }
	}`)
	rLeak, outLeak := runConfirmed(t, s, leakPlan)
	if outLeak.exit != 0 {
		t.Fatalf("leak run exit %d\n%s", outLeak.exit, outLeak.stdout)
	}
	lkIDs := evalIDByTarget(t, rLeak)
	for _, kind := range []string{"skill-availability", "all-skills-availability"} {
		lkEnv, lkRes := s.runJSON("compare", lkIDs["no-skill"], lkIDs["with-alpha"], "--change", kind)
		if lkRes.exit != 0 || !lkEnv.OK {
			t.Fatalf("compare %s leak: exit %d\n%s", kind, lkRes.exit, lkRes.stdout)
		}
		var lkRep compareReport
		decodeData(t, lkEnv, &lkRep)
		if lkRep.Counts.ComparedCases != 0 || lkRep.Counts.ExcludedPairs != 1 {
			t.Errorf("%s must exclude when skill-less side observed leaked skill: counts %+v excluded %+v", kind, lkRep.Counts, lkRep.Excluded)
		}
	}

	setAsideAdapter := s.newReplayAdapter("setaside", nil, "", 0)
	setAsideAdapter.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"model": "replay-model-1"}, "events": rawEvents(eventsWithSettings("Harness A", "1.0.0", "wrong-model", "high", nil, "Port Amsel"))},
		{"when": map[string]any{"model": "replay-model-2"}, "events": rawEvents(eventsWithSettings("Harness A", "1.0.0", "replay-model-2", "high", nil, "Port Amsel"))},
	}, nil)
	setAsideAdapter.register("setaside")

	saPlan := s.writePlan("plan-setaside.json", `{
	  "version": 1,
	  "suites": {"geo": {"format": "evalspan", "file": "evals/one.json"}},
	  "defaults": {"adapter": "setaside", "effort": "high"},
	  "targets": {
	    "base": {"model": "replay-model-1"},
	    "cand": {"model": "replay-model-2"}
	  }
	}`)
	rSA, outSA := runConfirmed(t, s, saPlan)
	if outSA.exit != 3 {
		t.Fatalf("setaside run exit %d, want 3\n%s", outSA.exit, outSA.stdout)
	}
	saIDs := evalIDByTarget(t, rSA)
	saPlain := s.run("compare", saIDs["base"], saIDs["cand"], "--change", "model")
	if saPlain.exit != 0 {
		t.Fatalf("compare setaside plain: exit %d\n%s", saPlain.exit, saPlain.stderr)
	}
	if strings.Contains(saPlain.stdout, "events.jsonl") || strings.Contains(saPlain.stdout, "--change full-configuration") {
		t.Errorf("all-set-aside exclusion should not emit bogus events.jsonl reason or full-configuration hint:\n%s", saPlain.stdout)
	}

	multiSettingsAdapter := s.newReplayAdapter("multiset", nil, "", 0)
	multiSettingsAdapter.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"model": "replay-model-1"}, "events": rawEvents([]string{
			`{"type":"start","contract":1,"adapter":{"name":"multiset","version":"1.0.0"},"harness":{"name":"Harness A","version":"1.0.0"}}`,
			`{"type":"settings","model":"replay-model-1","effort":"high","missing":["tools","skills","permissionMode","invokedSkills"]}`,
			`{"type":"settings","tools":["Read"],"skills":[],"permissionMode":"default","invokedSkills":[],"missing":["model","effort"],"details":{"contextFiles":["CLAUDE.md"]}}`,
			`{"type":"message","agent":"caller","text":"Port Amsel","final":true}`,
			`{"type":"usage","inputTokens":10,"outputTokens":5,"cost":0,"estimated":false}`,
			`{"type":"end","status":"completed","reason":"finished","captured":true,"blindSpots":[]}`,
		})},
		{"when": map[string]any{"model": "replay-model-2"}, "events": rawEvents([]string{
			`{"type":"start","contract":1,"adapter":{"name":"multiset","version":"1.0.0"},"harness":{"name":"Harness A","version":"1.0.0"}}`,
			`{"type":"settings","model":"replay-model-2","effort":"high","tools":["Read"],"skills":[],"permissionMode":"default","invokedSkills":[]}`,
			`{"type":"message","agent":"caller","text":"Port Amsel","final":true}`,
			`{"type":"usage","inputTokens":10,"outputTokens":5,"cost":0,"estimated":false}`,
			`{"type":"end","status":"completed","reason":"finished","captured":true,"blindSpots":[]}`,
		})},
	}, nil)
	multiSettingsAdapter.register("multiset")

	msPlan := s.writePlan("plan-multiset.json", `{
	  "version": 1,
	  "suites": {"geo": {"format": "evalspan", "file": "evals/one.json"}},
	  "defaults": {"adapter": "multiset", "effort": "high"},
	  "targets": {
	    "base": {"model": "replay-model-1"},
	    "cand": {"model": "replay-model-2"}
	  }
	}`)
	rMS, outMS := runConfirmed(t, s, msPlan)
	if outMS.exit != 0 {
		t.Fatalf("multiset run exit %d\n%s", outMS.exit, outMS.stdout)
	}
	msIDs := evalIDByTarget(t, rMS)
	msEnv, msRes := s.runJSON("compare", msIDs["base"], msIDs["cand"], "--change", "model")
	if msRes.exit != 0 || !msEnv.OK {
		t.Fatalf("compare multiset model: exit %d\n%s", msRes.exit, msRes.stdout)
	}
	var msRep compareReport
	decodeData(t, msEnv, &msRep)
	if msRep.Counts.ComparedCases != 0 || msRep.Counts.ExcludedPairs != 1 || !strings.Contains(strings.Join(msRep.Excluded[0].Reasons, " "), "contextFiles") {
		t.Errorf("second settings event details.contextFiles must exclude on --change model: counts %+v excluded %+v", msRep.Counts, msRep.Excluded)
	}

	msCtrlEnv, msCtrlRes := s.runJSON("compare", msIDs["base"], msIDs["cand"], "--change", "full-configuration")
	if msCtrlRes.exit != 0 || !msCtrlEnv.OK {
		t.Fatalf("compare multiset full-configuration: exit %d\n%s", msCtrlRes.exit, msCtrlRes.stdout)
	}
	var msCtrlRep compareReport
	decodeData(t, msCtrlEnv, &msCtrlRep)
	if msCtrlRep.Counts.ComparedCases != 1 || msCtrlRep.Counts.ExcludedPairs != 0 {
		t.Errorf("full-configuration control must compare: counts %+v excluded %+v", msCtrlRep.Counts, msCtrlRep.Excluded)
	}

	histPlan := s.writePlan("plan-hist.json", `{
	  "version": 1,
	  "suites": {"geo": {"format": "evalspan", "file": "evals/one.json"}},
	  "defaults": {"adapter": "claude-like", "effort": "high"},
	  "targets": {
	    "a": {"model": "replay-model-1"},
	    "b": {"adapter": "codex-like", "model": "replay-model-1"}
	  },
	  "comparisons": [{"baseline": "a", "candidate": "b", "change": "harness"}]
	}`)
	rHist, outHist := runConfirmed(t, s, histPlan)
	if outHist.exit != 1 {
		t.Fatalf("hist plan run exit %d\n%s", outHist.exit, outHist.stdout)
	}
	if err := os.Remove(filepath.Join(rHist.Folder, "attempts", "1", "events.jsonl")); err != nil {
		t.Fatal(err)
	}
	histEnv, histRes := s.runJSON("history")
	if histRes.exit != 0 || !histEnv.OK {
		t.Fatalf("history exit %d\n%s", histRes.exit, histRes.stdout)
	}
	var histData struct {
		Batches []struct {
			ID     string `json:"id"`
			Status string `json:"status"`
		} `json:"batches"`
	}
	decodeData(t, histEnv, &histData)
	foundFinished := false
	for _, b := range histData.Batches {
		if b.ID == rHist.Batch && b.Status == "finished" {
			foundFinished = true
		}
	}
	if !foundFinished {
		t.Errorf("history should keep batch finished without reading events.jsonl: %+v", histData.Batches)
	}
	showMissingEvEnv, showMissingEvRes := s.runJSON("show", rHist.Batch)
	expectError(t, showMissingEvEnv, showMissingEvRes, 6, "batch_unreadable")
}
