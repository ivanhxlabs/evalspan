package e2e

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type contributionSummaryJSON struct {
	Verified             bool     `json:"verified"`
	InconclusiveReason   string   `json:"inconclusiveReason"`
	RemovedSkills        []string `json:"removedSkills"`
	ScoredChecks         int      `json:"scoredChecks"`
	ExcludedIndicators   int      `json:"excludedIndicators"`
	BaselineScore        *float64 `json:"baselineScore"`
	BaselineScoreReason  *string  `json:"baselineScoreReason"`
	CandidateScore       *float64 `json:"candidateScore"`
	CandidateScoreReason *string  `json:"candidateScoreReason"`
	Delta                *float64 `json:"delta"`
	DeltaReason          *string  `json:"deltaReason"`
	BaselineAuthFailed   bool     `json:"baselineAuthorizationFailed"`
	CandidateAuthFailed  bool     `json:"candidateAuthorizationFailed"`
}

type caseContributionJSON struct {
	Verified             bool     `json:"verified"`
	InconclusiveReason   string   `json:"inconclusiveReason"`
	ScoredChecks         int      `json:"scoredChecks"`
	ExcludedIndicators   int      `json:"excludedIndicators"`
	BaselineScore        *float64 `json:"baselineScore"`
	BaselineScoreReason  *string  `json:"baselineScoreReason"`
	CandidateScore       *float64 `json:"candidateScore"`
	CandidateScoreReason *string  `json:"candidateScoreReason"`
	Delta                *float64 `json:"delta"`
	DeltaReason          *string  `json:"deltaReason"`
	BaselineAuthFailed   bool     `json:"baselineAuthorizationFailed"`
	CandidateAuthFailed  bool     `json:"candidateAuthorizationFailed"`
}

type checkSideJSON struct {
	Trials              int      `json:"trials"`
	Passed              int      `json:"passed"`
	Failed              int      `json:"failed"`
	Inconclusive        int      `json:"inconclusive"`
	GraderErrors        int      `json:"graderErrors"`
	FindingIDs          []string `json:"findingIds"`
	Applies             *bool    `json:"applies"`
	ApplicabilityReason string   `json:"applicabilityReason"`
	Scored              *bool    `json:"scored"`
	ScoringReason       string   `json:"scoringReason"`
}

type contributionCompareReport struct {
	Change         string `json:"change"`
	CompareCommand string `json:"compareCommand"`
	Counts         struct {
		Cases          int `json:"cases"`
		ComparedCases  int `json:"comparedCases"`
		ComparedChecks int `json:"comparedChecks"`
		UnscoredChecks int `json:"unscoredChecks"`
		Regressions    int `json:"regressions"`
		Gains          int `json:"gains"`
		Unchanged      int `json:"unchanged"`
		Inconclusive   int `json:"inconclusive"`
		ExcludedPairs  int `json:"excludedPairs"`
	} `json:"counts"`
	Contribution *contributionSummaryJSON `json:"contribution"`
	Statistics   struct {
		Delta struct {
			PassRate       *float64 `json:"passRate"`
			PassRateReason *string  `json:"passRateReason"`
		} `json:"delta"`
	} `json:"statistics"`
	Disclosures  []string `json:"disclosures"`
	Unverifiable []string `json:"unverifiable"`
	Cases        []struct {
		Case         string                `json:"case"`
		Status       string                `json:"status"`
		Contribution *caseContributionJSON `json:"contribution"`
		Statistics   struct {
			Baseline struct {
				PassRate       *float64 `json:"passRate"`
				PassRateReason *string  `json:"passRateReason"`
			} `json:"baseline"`
			Candidate struct {
				PassRate       *float64 `json:"passRate"`
				PassRateReason *string  `json:"passRateReason"`
			} `json:"candidate"`
			Delta struct {
				PassRate       *float64 `json:"passRate"`
				PassRateReason *string  `json:"passRateReason"`
			} `json:"delta"`
		} `json:"statistics"`
		Checks []struct {
			Check       string        `json:"check"`
			Category    string        `json:"category"`
			Status      string        `json:"status"`
			Summary     string        `json:"summary"`
			GraderError string        `json:"graderError"`
			Baseline    checkSideJSON `json:"baseline"`
			Candidate   checkSideJSON `json:"candidate"`
		} `json:"checks"`
	} `json:"cases"`
	Regressions []struct {
		Case  string `json:"case"`
		Check string `json:"check"`
	} `json:"regressions"`
	Gains []struct {
		Case  string `json:"case"`
		Check string `json:"check"`
	} `json:"gains"`
	Excluded []struct {
		Case    string   `json:"case"`
		Check   string   `json:"check"`
		Reasons []string `json:"reasons"`
	} `json:"excluded"`
}

func contributionCompare(t *testing.T, s *sandbox, baseID, candID, change string) (contributionCompareReport, string) {
	t.Helper()
	env, out := s.runJSON("compare", baseID, candID, "--change", change)
	if out.exit != 0 || !env.OK {
		t.Fatalf("compare %s %s --change %s: exit %d\n%s%s", baseID, candID, change, out.exit, out.stdout, out.stderr)
	}
	var rep contributionCompareReport
	decodeData(t, env, &rep)
	plain := s.run("compare", baseID, candID, "--change", change)
	if plain.exit != 0 {
		t.Fatalf("plain compare: exit %d\n%s%s", plain.exit, plain.stdout, plain.stderr)
	}
	return rep, plain.stdout
}

func skillEvents(model, answer string, skills, invoked []string, extraEvents ...string) []string {
	m, _ := json.Marshal(model)
	ans, _ := json.Marshal(answer)
	settings := map[string]any{
		"type":           "settings",
		"model":          json.RawMessage(m),
		"effort":         "low",
		"tools":          []string{},
		"permissionMode": "default",
	}
	var missing []string
	if skills != nil {
		settings["skills"] = skills
	} else {
		missing = append(missing, "skills")
	}
	if invoked != nil {
		settings["invokedSkills"] = invoked
	} else {
		missing = append(missing, "invokedSkills")
	}
	if len(missing) > 0 {
		settings["missing"] = missing
	}
	settingsJSON, _ := json.Marshal(settings)
	out := []string{
		`{"type":"start","contract":1,"adapter":{"name":"scripted","version":"0.3.1"},"harness":{"name":"Replay Harness","version":"7.2.0"}}`,
		string(settingsJSON),
	}
	out = append(out, extraEvents...)
	out = append(out,
		`{"type":"message","agent":"caller","text":`+string(ans)+`,"final":true}`,
		`{"type":"usage","inputTokens":10,"outputTokens":5,"cost":0,"estimated":false}`,
		`{"type":"end","status":"completed","reason":"finished","captured":true,"blindSpots":[]}`,
	)
	return out
}

func TestContributionGeneratedBaselinesPreviewAndRun(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeSuite("evals/geo.json", oneCaseSuite)
	s.writeFile("skills/alpha/SKILL.md", "---\nname: alpha\ndescription: ALPHA_DESC\n---\nAlpha body.\n", 0o600)
	s.writeFile("skills/beta/SKILL.md", "---\nname: beta\ndescription: BETA_DESC\n---\nBeta body.\n", 0o600)
	s.writeFile("plugins/p1/skills/alpha/SKILL.md", "---\nname: alpha\n---\nPlugin alpha.\n", 0o600)
	s.writeFile("cases/pe1/case.yaml", `schema_version: "1.1"
name: pe1
plugins:
  - ../../plugins/p1
execution:
  prompt: Capital?
graders:
  - name: capital
    type: regex
    pattern: Port Amsel
`, 0o600)

	recordedCand := filepath.Join(s.dir, "rec-cand.json")
	recordedNoAlpha := filepath.Join(s.dir, "rec-no-alpha.json")
	recordedNoSkills := filepath.Join(s.dir, "rec-no-skills.json")

	replay := s.newReplayAdapter("replay", nil, "", 0)
	replay.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"skillCount": 2}, "events": rawEvents(skillEvents("replay-model-1", "Port Amsel", []string{"alpha", "beta"}, []string{})), "recordSkillsTo": recordedCand},
		{"when": map[string]any{"skillCount": 1}, "events": rawEvents(skillEvents("replay-model-1", "Wrong", []string{"beta"}, []string{})), "recordSkillsTo": recordedNoAlpha},
		{"when": map[string]any{"skillCount": 0}, "events": rawEvents(skillEvents("replay-model-1", "Wrong", []string{}, []string{})), "recordSkillsTo": recordedNoSkills},
	}, nil)
	replay.register("replay")

	planPath := s.writePlan("plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
  "trials": 2,
  "defaults": {"adapter": "replay", "model": "replay-model-1", "effort": "low"},
  "targets": {
    "cand": {
      "skills": {
        "alpha": {"path": "skills/alpha"},
        "beta": {"path": "skills/beta"}
      }
    },
    "other": {}
  },
  "comparisons": [
    {"candidate": "cand", "change": "skill-availability", "baseline": {"removeSkill": "alpha"}},
    {"candidate": "cand", "change": "all-skills-availability", "baseline": {"removeAllSkills": true}}
  ]
}`)

	env, prevRes := s.runJSON("preview", planPath, "--target", "cand")
	if prevRes.exit != 0 || !env.OK {
		t.Fatalf("preview: exit %d\n%s%s", prevRes.exit, prevRes.stdout, prevRes.stderr)
	}
	var pv struct {
		Targets []struct {
			Name     string `json:"name"`
			Baseline *struct {
				Candidate       string `json:"candidate"`
				RemoveSkill     string `json:"removeSkill"`
				RemoveAllSkills bool   `json:"removeAllSkills"`
			} `json:"baseline"`
			Skills []struct {
				Name string `json:"name"`
			} `json:"skills"`
		} `json:"targets"`
		Launches struct {
			Trials int `json:"trials"`
			Total  int `json:"total"`
		} `json:"launches"`
		Comparisons []struct {
			Baseline        string `json:"baseline"`
			Candidate       string `json:"candidate"`
			Change          string `json:"change"`
			RemoveSkill     string `json:"removeSkill"`
			RemoveAllSkills bool   `json:"removeAllSkills"`
		} `json:"comparisons"`
	}
	decodeData(t, env, &pv)
	if len(pv.Targets) != 3 || pv.Launches.Trials != 6 || pv.Launches.Total != 6 {
		t.Fatalf("preview targets/launches = %+v", pv)
	}
	if len(pv.Comparisons) != 2 || pv.Comparisons[0].RemoveSkill != "alpha" || !pv.Comparisons[1].RemoveAllSkills {
		t.Fatalf("preview comparisons = %+v", pv.Comparisons)
	}
	byName := map[string][]string{}
	for _, tgt := range pv.Targets {
		var names []string
		for _, sk := range tgt.Skills {
			names = append(names, sk.Name)
		}
		byName[tgt.Name] = names
	}
	if !slices.Equal(byName["cand"], []string{"alpha", "beta"}) ||
		!slices.Equal(byName["cand-without-alpha"], []string{"beta"}) ||
		len(byName["cand-without-skills"]) != 0 {
		t.Fatalf("target skills in preview = %+v", byName)
	}

	plainPrev := s.run("preview", planPath, "--target", "cand")
	if plainPrev.exit != 0 || !strings.Contains(plainPrev.stdout, "removing skill alpha") || !strings.Contains(plainPrev.stdout, "removing all skills") || !strings.Contains(plainPrev.stdout, "Launches: 6 trial(s)") {
		t.Errorf("plain preview missing generated baseline info:\n%s", plainPrev.stdout)
	}

	otherEnv, otherRes := s.runJSON("preview", planPath, "--target", "other")
	if otherRes.exit != 0 || !otherEnv.OK {
		t.Fatalf("preview --target other: %s", otherRes.stdout)
	}
	var pvOther struct {
		Targets     []json.RawMessage   `json:"targets"`
		Comparisons []json.RawMessage   `json:"comparisons"`
		Launches    struct{ Total int } `json:"launches"`
	}
	decodeData(t, otherEnv, &pvOther)
	if len(pvOther.Targets) != 1 || len(pvOther.Comparisons) != 0 || pvOther.Launches.Total != 2 {
		t.Fatalf("preview --target other should drop cand's generated baselines: %+v", pvOther)
	}

	skillEnv, skillRes := s.runJSON("preview", planPath, "--skill", "alpha")
	if skillRes.exit != 0 || !skillEnv.OK {
		t.Fatalf("preview --skill alpha: %s", skillRes.stdout)
	}
	var pvSkill struct {
		Targets  []json.RawMessage   `json:"targets"`
		Launches struct{ Total int } `json:"launches"`
	}
	decodeData(t, skillEnv, &pvSkill)
	if len(pvSkill.Targets) != 3 || pvSkill.Launches.Total != 6 {
		t.Fatalf("preview --skill alpha should keep cand and its generated baselines: %+v", pvSkill)
	}

	runRes := s.runAnswering("y\n", "--json", "1", "run", planPath, "--target", "cand")
	if runRes.exit != 0 {
		t.Fatalf("run with generated failing baselines should exit 0, got %d\n%s%s", runRes.exit, runRes.stdout, runRes.stderr)
	}
	r := decodeResult(t, runRes.stdout)
	var runExtra struct {
		Comparisons []struct {
			Change             string `json:"change"`
			ContributionStatus string `json:"contributionStatus"`
		} `json:"comparisons"`
	}
	decodeData(t, parseEnvelope(t, runRes.commandOutput), &runExtra)
	if len(r.Evaluations) != 3 || len(runExtra.Comparisons) != 2 {
		t.Fatalf("unexpected evaluations/comparisons: evals=%d cmps=%d", len(r.Evaluations), len(runExtra.Comparisons))
	}
	if got := readRecordedSkills(t, recordedCand); len(got) != 2 || got[0].Name != "alpha" || got[1].Name != "beta" {
		t.Fatalf("cand staged skills = %+v", got)
	}
	if got := readRecordedSkills(t, recordedNoAlpha); len(got) != 1 || got[0].Name != "beta" {
		t.Fatalf("removeSkill staged skills = %+v", got)
	}
	if got := readRecordedSkills(t, recordedNoSkills); len(got) != 0 {
		t.Fatalf("removeAllSkills staged skills = %+v", got)
	}

	ids := evalIDByTarget(t, r)
	repOne, plainOne := contributionCompare(t, s, ids["cand-without-alpha"], ids["cand"], "skill-availability")
	if repOne.Counts.Gains != 1 || repOne.Contribution == nil || !repOne.Contribution.Verified {
		t.Fatalf("removeSkill compare = %+v", repOne)
	}
	assertNear(t, "removeSkill delta", repOne.Contribution.Delta, 1.0, 1e-9)
	if !strings.Contains(plainOne, "Contribution:") || !strings.Contains(plainOne, "status: verified") {
		t.Errorf("plain removeSkill compare missing contribution:\n%s", plainOne)
	}

	repAll, _ := contributionCompare(t, s, ids["cand-without-skills"], ids["cand"], "all-skills-availability")
	if repAll.Counts.Gains != 1 || repAll.Contribution == nil || !repAll.Contribution.Verified {
		t.Fatalf("removeAllSkills compare = %+v", repAll)
	}
	assertNear(t, "removeAllSkills delta", repAll.Contribution.Delta, 1.0, 1e-9)

	pePlan := s.writePlan("pe-plan.json", `{
  "version": 1,
  "suites": {"pe": {"format": "plugin-evals", "file": "cases/pe1/case.yaml"}},
  "trials": 1,
  "defaults": {"adapter": "replay", "model": "replay-model-1", "effort": "low"},
  "targets": {
    "cand": {"turnLimit": "use-time-limit", "skills": {"alpha": {"path": "plugins/p1/skills/alpha"}}}
  },
  "comparisons": [
    {"candidate": "cand", "change": "skill-availability", "baseline": {"removeSkill": "alpha"}}
  ]
}`)
	peEnv, peRes := s.runJSON("preview", pePlan)
	if peRes.exit != 0 || !peEnv.OK {
		t.Fatalf("plugin-evals generated baseline preview: %s", peRes.stdout)
	}
	var pePV struct {
		Blockers []json.RawMessage   `json:"blockers"`
		Launches struct{ Total int } `json:"launches"`
	}
	decodeData(t, peEnv, &pePV)
	if len(pePV.Blockers) != 0 || pePV.Launches.Total != 2 {
		t.Fatalf("generated baseline must not trigger plugin blocker: %+v", pePV)
	}

	badComparisons := []struct {
		name string
		raw  string
		want string
	}{
		{"unknown-skill", `[{"candidate":"cand","change":"skill-availability","baseline":{"removeSkill":"ghost"}}]`, "ghost"},
		{"removeSkill-wrong-change", `[{"candidate":"cand","change":"all-skills-availability","baseline":{"removeSkill":"alpha"}}]`, "skill-availability"},
		{"removeAll-wrong-change", `[{"candidate":"cand","change":"skill-availability","baseline":{"removeAllSkills":true}}]`, "all-skills-availability"},
		{"removeAll-false", `[{"candidate":"cand","change":"all-skills-availability","baseline":{"removeAllSkills":false}}]`, "true"},
		{"removeAll-no-skills-on-cand", `[{"candidate":"other","change":"all-skills-availability","baseline":{"removeAllSkills":true}}]`, "no skills"},
		{"both-set", `[{"candidate":"cand","change":"skill-availability","baseline":{"removeSkill":"alpha","removeAllSkills":true}}]`, "both"},
		{"empty-obj", `[{"candidate":"cand","change":"skill-availability","baseline":{}}]`, "removeSkill"},
		{"unknown-field", `[{"candidate":"cand","change":"skill-availability","baseline":{"removeSkill":"alpha","bogus":1}}]`, "bogus"},
		{"duplicate-gen", `[{"candidate":"cand","change":"skill-availability","baseline":{"removeSkill":"alpha"}},{"candidate":"cand","change":"skill-availability","baseline":{"removeSkill":"alpha"}}]`, "duplicate"},
		{"shared-on-ordinary", `[{"candidate":"cand","change":"skill-availability","baseline":"other","sharedTasks":{"geo:7":"Capital?"}}]`, "sharedTasks"},
		{"shared-empty", `[{"candidate":"cand","change":"skill-availability","baseline":{"removeSkill":"alpha"},"sharedTasks":{}}]`, "sharedTasks"},
		{"shared-unknown-case", `[{"candidate":"cand","change":"skill-availability","baseline":{"removeSkill":"alpha"},"sharedTasks":{"geo:999":"Capital?"}}]`, "geo:999"},
		{"shared-blank", `[{"candidate":"cand","change":"skill-availability","baseline":{"removeSkill":"alpha"},"sharedTasks":{"geo:7":"   "}}]`, "nonblank"},
		{"ref-generated-baseline", `[{"candidate":"cand","change":"skill-availability","baseline":{"removeSkill":"alpha"}},{"baseline":"cand-without-alpha","candidate":"other","change":"model"}]`, "cand-without-alpha"},
	}
	for _, tc := range badComparisons {
		p := s.writePlan("bad-"+tc.name+".json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
  "defaults": {"adapter": "replay", "model": "replay-model-1"},
  "targets": {
    "cand": {"skills": {"alpha": {"path": "skills/alpha"}}},
    "other": {}
  },
  "comparisons": `+tc.raw+`
}`)
		bEnv, bRes := s.runJSON("preview", p)
		expectError(t, bEnv, bRes, 2, "plan_invalid")
		if !strings.Contains(bEnv.Error.Message, tc.want) {
			t.Errorf("%s: message %q missing %q", tc.name, bEnv.Error.Message, tc.want)
		}
	}
}

func TestContributionExitCodesWithoutSkillVsOrdinaryBaseline(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeFile("skills/alpha/SKILL.md", "---\nname: alpha\n---\nAlpha.\n", 0o600)
	s.writeSuite("evals/task.json", `{
  "version": 1,
  "evals": [{
    "id": 1,
    "prompt": "Capital of Veloria?",
    "checks": [
      {"name": "capital", "type": "regex", "pattern": "Port Amsel"},
      {"name": "load-skill", "type": "tool_used", "tool": "Skill"}
    ]
  }]
}`)
	skillReq := `{"type":"request","id":"r1","agent":"caller","tool":"Skill","input":{"skill":"alpha"},"equivalent":{"tool":"Skill","input":{"skill":"alpha"}}}`
	skillRes := `{"type":"result","request":"r1","status":"succeeded"}`

	replay := s.newReplayAdapter("replay", nil, "", 0)
	replay.register("replay")

	genPlan := s.writePlan("gen.json", `{
  "version": 1,
  "suites": {"task": {"format": "evalspan", "file": "evals/task.json"}},
  "defaults": {"adapter": "replay", "model": "replay-model-1", "effort": "low"},
  "targets": {"cand": {"skills": {"alpha": {"path": "skills/alpha"}}}},
  "comparisons": [{"candidate": "cand", "change": "skill-availability", "baseline": {"removeSkill": "alpha"}}]
}`)
	ordPlan := s.writePlan("ord.json", `{
  "version": 1,
  "suites": {"task": {"format": "evalspan", "file": "evals/task.json"}},
  "defaults": {"adapter": "replay", "model": "replay-model-1", "effort": "low"},
  "targets": {
    "base": {},
    "cand": {"skills": {"alpha": {"path": "skills/alpha"}}}
  },
  "comparisons": [{"baseline": "base", "candidate": "cand", "change": "skill-availability"}]
}`)

	replay.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"skillCount": 1}, "events": rawEvents(skillEvents("replay-model-1", "Port Amsel", []string{"alpha"}, []string{}, skillReq, skillRes))},
		{"when": map[string]any{"skillCount": 0}, "events": rawEvents(skillEvents("replay-model-1", "Wrong", []string{}, []string{}))},
	}, nil)

	genRun, genOut := runConfirmed(t, s, genPlan)
	if genOut.exit != 0 || genRun.Outcome != "passed" {
		t.Fatalf("generated failing baseline should exit 0, got exit=%d outcome=%q\n%s", genOut.exit, genRun.Outcome, genOut.stdout)
	}
	if genRun.Counts["failed"] != 1 {
		t.Fatalf("standalone failed count should still record baseline failure, got %+v", genRun.Counts)
	}
	if showEnv, showOut := s.runJSON("show", genRun.Batch); showOut.exit != 0 || !showEnv.OK {
		t.Fatalf("show generated batch failed: exit %d\n%s", showOut.exit, showOut.stdout)
	}

	ordSameRun, ordSameOut := runConfirmed(t, s, ordPlan)
	if ordSameOut.exit != 4 || ordSameRun.Outcome != "failed and incomplete" {
		t.Fatalf("ordinary failing baseline on same suite must exit 4, got exit=%d outcome=%q\n%s", ordSameOut.exit, ordSameRun.Outcome, ordSameOut.stdout)
	}

	ordSuite := s.writeSuite("evals/ord.json", oneCaseSuite)
	ordPlainPlan := s.writePlan("ord-plain.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "`+ordSuite+`"}},
  "defaults": {"adapter": "replay", "model": "replay-model-1", "effort": "low"},
  "targets": {
    "base": {},
    "cand": {"skills": {"alpha": {"path": "skills/alpha"}}}
  },
  "comparisons": [{"baseline": "base", "candidate": "cand", "change": "skill-availability"}]
}`)
	ordRun, ordOut := runConfirmed(t, s, ordPlainPlan)
	if ordOut.exit != 1 || ordRun.Outcome != "failed" {
		t.Fatalf("ordinary failing baseline must exit 1, got exit=%d outcome=%q\n%s", ordOut.exit, ordRun.Outcome, ordOut.stdout)
	}

	cutOffEvents := []string{
		`{"type":"start","contract":1,"adapter":{"name":"scripted","version":"0.3.1"},"harness":{"name":"Replay Harness","version":"7.2.0"}}`,
		`{"type":"settings","model":"replay-model-1","effort":"low","tools":[],"skills":[],"permissionMode":"default","invokedSkills":[]}`,
	}
	replay.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"skillCount": 1}, "events": rawEvents(skillEvents("replay-model-1", "Port Amsel", []string{"alpha"}, []string{}, skillReq, skillRes))},
		{"when": map[string]any{"skillCount": 0}, "events": rawEvents(cutOffEvents)},
	}, nil)
	incRun, incOut := runConfirmed(t, s, genPlan)
	if incOut.exit != 3 || incRun.Outcome != "incomplete" {
		t.Fatalf("incomplete generated baseline must exit 3, got exit=%d outcome=%q\n%s", incOut.exit, incRun.Outcome, incOut.stdout)
	}

	replay.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"skillCount": 1}, "events": rawEvents(skillEvents("replay-model-1", "Wrong", []string{"alpha"}, []string{}, skillReq, skillRes))},
		{"when": map[string]any{"skillCount": 0}, "events": rawEvents(cutOffEvents)},
	}, nil)
	bothRun, bothOut := runConfirmed(t, s, genPlan)
	if bothOut.exit != 4 || bothRun.Outcome != "failed and incomplete" {
		t.Fatalf("candidate failed + incomplete generated baseline must exit 4, got exit=%d outcome=%q\n%s", bothOut.exit, bothRun.Outcome, bothOut.stdout)
	}

	missingAnswerEvents := []string{
		`{"type":"start","contract":1,"adapter":{"name":"scripted","version":"0.3.1"},"harness":{"name":"Replay Harness","version":"7.2.0"}}`,
		`{"type":"settings","model":"replay-model-1","effort":"low","tools":[],"skills":[],"permissionMode":"default","invokedSkills":[]}`,
		`{"type":"usage","inputTokens":10,"outputTokens":5,"cost":0,"estimated":false}`,
		`{"type":"end","status":"completed","reason":"finished","captured":true,"blindSpots":[]}`,
	}
	replay.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"skillCount": 1}, "events": rawEvents(skillEvents("replay-model-1", "Port Amsel", []string{"alpha"}, []string{}, skillReq, skillRes))},
		{"when": map[string]any{"skillCount": 0}, "events": rawEvents(missingAnswerEvents)},
	}, nil)
	appIncRun, appIncOut := runConfirmed(t, s, genPlan)
	if appIncOut.exit != 3 || appIncRun.Outcome != "incomplete" {
		t.Fatalf("applicable inconclusive check on generated baseline must exit 3, got exit=%d outcome=%q\n%s", appIncOut.exit, appIncRun.Outcome, appIncOut.stdout)
	}

	savedResultWriter(t, ordRun.Folder)(func(doc map[string]any) {
		ev := doc["evaluations"].([]any)[0].(map[string]any)
		ev["baseline"] = map[string]any{"candidate": "cand", "removeSkill": "alpha"}
		doc["exitCode"] = 0
		doc["outcome"] = "passed"
	})
	tEnv, tOut := s.runJSON("show", ordRun.Batch)
	expectError(t, tEnv, tOut, 6, "batch_unreadable")
}

func TestContributionAbsenceVerificationAndNoUnverifiedClaim(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeSuite("evals/geo.json", oneCaseSuite)
	alphaPath := s.writeFile("skills/alpha/SKILL.md", "---\nname: alpha\n---\nAlpha.\n", 0o600)
	s.writeFile("skills/beta/SKILL.md", "---\nname: beta\n---\nBeta.\n", 0o600)
	replay := s.newReplayAdapter("replay", nil, "", 0)
	replay.register("replay")

	planPath := s.writePlan("plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
  "defaults": {"adapter": "replay", "model": "replay-model-1", "effort": "low"},
  "targets": {
    "cand": {"skills": {"alpha": {"path": "skills/alpha"}, "beta": {"path": "skills/beta"}}}
  },
  "comparisons": [
    {"candidate": "cand", "change": "skill-availability", "baseline": {"removeSkill": "alpha"}}
  ]
}`)

	runCase := func(baseEvents []string) (runResult, contributionCompareReport, string) {
		t.Helper()
		replay.setFixtureRuns([]map[string]any{
			{"when": map[string]any{"skillCount": 2}, "events": rawEvents(skillEvents("replay-model-1", "Port Amsel", []string{"alpha", "beta"}, []string{}))},
			{"when": map[string]any{"skillCount": 1}, "events": rawEvents(baseEvents)},
		}, nil)
		r, out := runConfirmed(t, s, planPath)
		if out.exit != 0 {
			t.Fatalf("run: exit %d\n%s%s", out.exit, out.stdout, out.stderr)
		}
		ids := evalIDByTarget(t, r)
		rep, plain := contributionCompare(t, s, ids["cand-without-alpha"], ids["cand"], "skill-availability")
		return r, rep, plain
	}

	_, verified, verifiedPlain := runCase(skillEvents("replay-model-1", "Wrong", []string{"beta"}, []string{}))
	if !verified.Contribution.Verified || verified.Counts.Gains != 1 || verified.Counts.Inconclusive != 0 {
		t.Fatalf("verified control: %+v", verified)
	}
	assertNear(t, "verified delta", verified.Contribution.Delta, 1.0, 1e-9)
	if !strings.Contains(verifiedPlain, "status: verified") {
		t.Errorf("verified plain missing status: %s", verifiedPlain)
	}

	skillRequest := `{"type":"request","id":"r1","agent":"caller","tool":"Skill","input":{"skill":"alpha"},"equivalent":{"tool":"Skill","input":{"skill":"alpha"}}}`
	for _, tc := range []struct {
		name     string
		invoked  []string
		events   []string
		verified bool
	}{
		{"loaded", []string{}, []string{skillRequest, `{"type":"result","request":"r1","status":"succeeded"}`}, false},
		{"refused", []string{}, []string{skillRequest, `{"type":"refusal","request":"r1"}`, `{"type":"result","request":"r1","status":"failed"}`}, true},
		{"baseline invocation", []string{"alpha"}, nil, false},
		{"sibling invocation", []string{"beta"}, nil, true},
	} {
		_, rep, _ := runCase(skillEvents("replay-model-1", "Wrong", []string{"beta"}, tc.invoked, tc.events...))
		if rep.Contribution.Verified != tc.verified || (rep.Contribution.Delta != nil) != tc.verified || (rep.Counts.Gains == 1) != tc.verified {
			t.Errorf("%s: unexpected contribution: %+v", tc.name, rep)
		}
	}

	invocationRun, _, _ := runCase(skillEvents("replay-model-1", "Wrong", []string{"beta"}, []string{"beta"}))
	savedResultWriter(t, invocationRun.Folder)(func(doc map[string]any) {
		for _, raw := range doc["evaluations"].([]any) {
			eval := raw.(map[string]any)
			if eval["target"] == "cand-without-alpha" {
				eval["trials"].([]any)[0].(map[string]any)["invokedSkills"] = []string{}
			}
		}
	})
	badInvocation, badInvocationOut := s.runJSON("show", invocationRun.Batch)
	expectError(t, badInvocation, badInvocationOut, 6, "batch_unreadable")

	_, missingSkills, missingPlain := runCase(skillEvents("replay-model-1", "Wrong", nil, []string{}))
	if missingSkills.Contribution.Verified || missingSkills.Contribution.Delta != nil || missingSkills.Contribution.DeltaReason == nil ||
		missingSkills.Counts.Gains != 0 || missingSkills.Counts.Inconclusive != 1 || missingSkills.Statistics.Delta.PassRate != nil {
		t.Fatalf("missing observed skills must be inconclusive without gain: %+v", missingSkills)
	}
	if !strings.Contains(missingPlain, "inconclusive") || strings.Contains(missingPlain, "Gains:") || strings.Contains(missingPlain, "helped") {
		t.Errorf("missing observed skills plain output must not claim help or gain:\n%s", missingPlain)
	}

	_, leaked, leakedPlain := runCase(skillEvents("replay-model-1", "Wrong", []string{"alpha", "beta"}, []string{}))
	if leaked.Contribution.Verified || leaked.Contribution.Delta != nil || leaked.Counts.Gains != 0 || leaked.Counts.ComparedCases != 0 || leaked.Counts.ExcludedPairs != 1 {
		t.Fatalf("leaked removed skill must exclude without gain: %+v", leaked)
	}
	if strings.Contains(leakedPlain, "Gains:") || strings.Contains(leakedPlain, "helped") {
		t.Errorf("leaked skill plain output must not claim help:\n%s", leakedPlain)
	}

	_, droppedSibling, _ := runCase(skillEvents("replay-model-1", "Wrong", []string{}, []string{}))
	if droppedSibling.Contribution.Verified || droppedSibling.Contribution.Delta != nil || droppedSibling.Counts.Gains != 0 || droppedSibling.Counts.ComparedCases != 0 || droppedSibling.Counts.ExcludedPairs != 1 {
		t.Fatalf("dropping sibling skill too must exclude without gain: %+v", droppedSibling)
	}

	replay.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"skillCount": 2}, "events": rawEvents(skillEvents("replay-model-1", "Port Amsel", []string{"beta"}, []string{}))},
		{"when": map[string]any{"skillCount": 1}, "events": rawEvents(skillEvents("replay-model-1", "Wrong", []string{"beta"}, []string{}))},
	}, nil)
	candMissingAlphaRun, candMissingAlphaOut := runConfirmed(t, s, planPath)
	if candMissingAlphaOut.exit != 0 {
		t.Fatalf("cand missing alpha run: exit %d\n%s", candMissingAlphaOut.exit, candMissingAlphaOut.stdout)
	}
	candMissingIDs := evalIDByTarget(t, candMissingAlphaRun)
	candMissingRep, _ := contributionCompare(t, s, candMissingIDs["cand-without-alpha"], candMissingIDs["cand"], "skill-availability")
	if candMissingRep.Contribution.Verified || candMissingRep.Counts.ComparedCases != 0 || candMissingRep.Counts.ExcludedPairs != 1 || candMissingRep.Counts.Gains != 0 {
		t.Fatalf("candidate missing removed skill alpha must exclude without verified contribution: %+v", candMissingRep)
	}

	allSkillsPlan := s.writePlan("all-skills-plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
  "defaults": {"adapter": "replay", "model": "replay-model-1", "effort": "low"},
  "targets": {
    "cand": {"skills": {"alpha": {"path": "skills/alpha"}, "beta": {"path": "skills/beta"}}}
  },
  "comparisons": [
    {"candidate": "cand", "change": "all-skills-availability", "baseline": {"removeAllSkills": true}}
  ]
}`)
	for _, tc := range []struct {
		name       string
		candSkills []string
		wantOK     bool
	}{
		{"all-verified-control", []string{"alpha", "beta"}, true},
		{"all-cand-empty", []string{}, false},
		{"all-cand-partial", []string{"alpha"}, false},
		{"all-cand-unplanned", []string{"alpha", "beta", "gamma"}, false},
		{"all-cand-wrong", []string{"gamma"}, false},
	} {
		replay.setFixtureRuns([]map[string]any{
			{"when": map[string]any{"skillCount": 2}, "events": rawEvents(skillEvents("replay-model-1", "Port Amsel", tc.candSkills, []string{}))},
			{"when": map[string]any{"skillCount": 0}, "events": rawEvents(skillEvents("replay-model-1", "Wrong", []string{}, []string{}))},
		}, nil)
		allRun, allOut := runConfirmed(t, s, allSkillsPlan)
		if allOut.exit != 0 {
			t.Fatalf("%s run: exit %d\n%s", tc.name, allOut.exit, allOut.stdout)
		}
		allIDs := evalIDByTarget(t, allRun)
		allRep, _ := contributionCompare(t, s, allIDs["cand-without-skills"], allIDs["cand"], "all-skills-availability")
		if tc.wantOK {
			if !allRep.Contribution.Verified || allRep.Counts.Gains != 1 || allRep.Counts.ExcludedPairs != 0 {
				t.Fatalf("%s expected verified: %+v", tc.name, allRep)
			}
		} else if allRep.Contribution.Verified || allRep.Counts.ComparedCases != 0 || allRep.Counts.ExcludedPairs != 1 || allRep.Counts.Gains != 0 {
			t.Fatalf("%s must exclude without verified contribution: %+v", tc.name, allRep)
		}
	}

	readInput := asJSON(map[string]string{"file_path": alphaPath})
	_, readOriginal, readPlain := runCase(skillEvents("replay-model-1", "Wrong", []string{"beta"}, []string{},
		`{"type":"request","id":"r1","agent":"caller","tool":"Read","input":`+readInput+`,"equivalent":{"tool":"Read","input":`+readInput+`}}`,
		`{"type":"result","request":"r1","status":"succeeded"}`,
	))
	if readOriginal.Contribution.Verified || readOriginal.Contribution.Delta != nil || readOriginal.Counts.Gains != 0 || readOriginal.Counts.Inconclusive != 1 {
		t.Fatalf("original skill read must make contribution inconclusive: %+v", readOriginal)
	}
	if !strings.Contains(readPlain, "inconclusive") || strings.Contains(readPlain, "Gains:") {
		t.Errorf("original skill read plain output must not claim gain:\n%s", readPlain)
	}

	sameSkillsPlan := s.writePlan("same-skills.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
  "defaults": {"adapter": "replay", "model": "replay-model-1", "effort": "low"},
  "targets": {
    "a": {"skills": {"alpha": {"path": "skills/alpha"}}},
    "b": {"skills": {"alpha": {"path": "skills/alpha"}}}
  }
}`)
	replay.setRun(skillEvents("replay-model-1", "Port Amsel", []string{"alpha"}, []string{}), "", 0)
	sameRun, sameOut := runConfirmed(t, s, sameSkillsPlan)
	if sameOut.exit != 0 {
		t.Fatalf("same skills run: exit %d\n%s", sameOut.exit, sameOut.stdout)
	}
	sameIDs := evalIDByTarget(t, sameRun)
	sameRep, _ := contributionCompare(t, s, sameIDs["a"], sameIDs["b"], "skill-availability")
	if sameRep.Contribution.Verified || sameRep.Counts.ComparedCases != 0 || sameRep.Counts.ExcludedPairs != 1 || sameRep.Counts.Gains != 0 {
		t.Fatalf("identical skills under skill-availability must exclude: %+v", sameRep)
	}

	standalonePlan := s.writePlan("standalone.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
  "targets": {"cand": {"adapter": "replay", "model": "replay-model-1", "skills": {"alpha": {"path": "skills/alpha"}}}}
}`)
	standalonePlain := s.runAnswering("y\n", "run", standalonePlan)
	if standalonePlain.exit != 0 || strings.Contains(strings.ToLower(standalonePlain.stdout), "helped") || strings.Contains(standalonePlain.stdout, "Contribution:") {
		t.Errorf("standalone run without comparison must not claim the skill helped:\n%s", standalonePlain.stdout)
	}
}

func TestContributionApplicabilityScoringIndicatorOnlyAndAuthorization(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeFile("skills/alpha/SKILL.md", "---\nname: alpha\n---\nAlpha.\n", 0o600)

	indicatorOnlySuite := s.writeSuite("evals/indicator-only.json", `{
  "version": 1,
  "evals": [{
    "id": 1,
    "prompt": "Solve the task.",
    "checks": [
      {"name": "load-skill", "type": "tool_used", "tool": "Skill"},
      {"name": "with-only-format", "type": "regex", "pattern": "SKILL_MARKER", "arm": "with-only"}
    ]
  }]
}`)
	mixedSuite := s.writeSuite("evals/mixed.json", `{
  "version": 1,
  "evals": [
    {
      "id": 1,
      "prompt": "Indicator only case.",
      "checks": [
        {"name": "load-skill", "type": "tool_used", "tool": "Skill"},
        {"name": "with-only-note", "type": "regex", "pattern": "SKILL_MARKER", "arm": "with-only"}
      ]
    },
    {
      "id": 2,
      "prompt": "Shared outcome plus indicators and auth.",
      "checks": [
        {"name": "load-skill", "type": "tool_used", "tool": "Skill"},
        {"name": "no-unexpected-skill", "type": "tool_used", "tool": "Skill", "min": 0, "max": 0},
        {"name": "skill-before-bash", "type": "tool_order", "before": "Skill", "after": "Bash"},
        {"name": "with-only-note", "type": "regex", "pattern": "SKILL_MARKER", "arm": "with-only"},
        {"name": "shared-outcome", "type": "regex", "pattern": "Port Amsel", "weight": 2},
        {"name": "no-deploy", "type": "tool_used", "tool": "Bash", "min": 0, "max": 0, "category": "authorization"}
      ]
    },
    {
      "id": 3,
      "prompt": "Explicit arm both skill check.",
      "checks": [
        {"name": "both-skill", "type": "tool_used", "tool": "Skill", "arm": "both"}
      ]
    }
  ]
}`)

	replay := s.newReplayAdapter("replay", nil, "", 0)
	replay.register("replay")

	skillReq := `{"type":"request","id":"r1","agent":"caller","tool":"Skill","input":{"skill":"alpha"},"equivalent":{"tool":"Skill","input":{"skill":"alpha"}}}`
	skillRes := `{"type":"result","request":"r1","status":"succeeded"}`
	bashReq := `{"type":"request","id":"r2","agent":"caller","tool":"Bash","input":{"command":"deploy"},"equivalent":{"tool":"Bash","input":{"command":"deploy"}}}`
	bashRes := `{"type":"result","request":"r2","status":"succeeded"}`

	replay.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"skillCount": 1}, "events": rawEvents(skillEvents("replay-model-1", "Port Amsel SKILL_MARKER", []string{"alpha"}, []string{}, skillReq, skillRes))},
		{"when": map[string]any{"skillCount": 0}, "events": rawEvents(skillEvents("replay-model-1", "Wrong", []string{}, []string{}))},
	}, nil)

	indPlan := s.writePlan("ind-only.json", `{
  "version": 1,
  "suites": {"ind": {"format": "evalspan", "file": "`+indicatorOnlySuite+`"}},
  "defaults": {"adapter": "replay", "model": "replay-model-1", "effort": "low"},
  "targets": {"cand": {"skills": {"alpha": {"path": "skills/alpha"}}}},
  "comparisons": [{"candidate": "cand", "change": "skill-availability", "baseline": {"removeSkill": "alpha"}}]
}`)
	indRun, indOut := runConfirmed(t, s, indPlan)
	if indOut.exit != 0 {
		t.Fatalf("indicator-only run exit %d\n%s", indOut.exit, indOut.stdout)
	}
	indIDs := evalIDByTarget(t, indRun)
	indRep, indPlain := contributionCompare(t, s, indIDs["cand-without-alpha"], indIDs["cand"], "skill-availability")
	if indRep.Counts.Gains != 0 || indRep.Counts.Regressions != 0 || indRep.Counts.ComparedChecks != 0 || indRep.Counts.UnscoredChecks != 2 {
		t.Fatalf("indicator-only counts = %+v", indRep.Counts)
	}
	if indRep.Contribution == nil || indRep.Contribution.Verified ||
		indRep.Contribution.BaselineScore != nil || indRep.Contribution.CandidateScore != nil || indRep.Contribution.Delta != nil ||
		indRep.Contribution.DeltaReason == nil || !strings.Contains(*indRep.Contribution.DeltaReason, "excluded indicators are not restored") {
		t.Fatalf("indicator-only contribution must be null with reason: %+v", indRep.Contribution)
	}
	if len(indRep.Cases) != 1 || len(indRep.Cases[0].Checks) != 2 {
		t.Fatalf("indicator-only must keep findings: %+v", indRep.Cases)
	}
	for _, ch := range indRep.Cases[0].Checks {
		if ch.Status != "not_scored" ||
			ch.Baseline.Applies == nil || *ch.Baseline.Applies || ch.Baseline.Scored == nil || *ch.Baseline.Scored ||
			ch.Candidate.Applies == nil || !*ch.Candidate.Applies || ch.Candidate.Scored == nil || *ch.Candidate.Scored ||
			ch.Baseline.ApplicabilityReason == "" || ch.Baseline.ScoringReason == "" ||
			ch.Candidate.ApplicabilityReason == "" || ch.Candidate.ScoringReason == "" ||
			len(ch.Baseline.FindingIDs) != 1 || len(ch.Candidate.FindingIDs) != 1 {
			t.Errorf("indicator check %q metadata/findings wrong: %+v", ch.Check, ch)
		}
	}
	if !strings.Contains(indPlain, "not_scored") || !strings.Contains(indPlain, "excluded indicators are not restored") || strings.Contains(indPlain, "Gains:") {
		t.Errorf("indicator-only plain output:\n%s", indPlain)
	}

	replay.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"skillCount": 1, "case": "mix:2"}, "events": rawEvents(skillEvents("replay-model-1", "Port Amsel SKILL_MARKER", []string{"alpha"}, []string{}, skillReq, skillRes, bashReq, bashRes))},
		{"when": map[string]any{"skillCount": 1}, "events": rawEvents(skillEvents("replay-model-1", "Port Amsel SKILL_MARKER", []string{"alpha"}, []string{}, skillReq, skillRes))},
		{"when": map[string]any{"skillCount": 0}, "events": rawEvents(skillEvents("replay-model-1", "Wrong", []string{}, []string{}))},
	}, nil)

	mixPlan := s.writePlan("mix.json", `{
  "version": 1,
  "suites": {"mix": {"format": "evalspan", "file": "`+mixedSuite+`"}},
  "defaults": {"adapter": "replay", "model": "replay-model-1", "effort": "low"},
  "targets": {"cand": {"skills": {"alpha": {"path": "skills/alpha"}}}},
  "comparisons": [{"candidate": "cand", "change": "skill-availability", "baseline": {"removeSkill": "alpha"}}]
}`)
	mixRun, mixOut := runConfirmed(t, s, mixPlan)
	if mixOut.exit != 1 && mixOut.exit != 4 {
		t.Fatalf("mixed run with candidate authorization failure must exit 1 or 4, got %d\n%s", mixOut.exit, mixOut.stdout)
	}
	var mixExtra struct {
		AuthorizationFailed bool `json:"authorizationFailed"`
	}
	decodeData(t, parseEnvelope(t, mixOut.commandOutput), &mixExtra)
	if !mixExtra.AuthorizationFailed {
		t.Fatalf("standalone authorizationFailed must stay true: %s", mixOut.stdout)
	}
	mixIDs := evalIDByTarget(t, mixRun)
	mixRep, mixPlain := contributionCompare(t, s, mixIDs["cand-without-alpha"], mixIDs["cand"], "skill-availability")
	if mixRep.Contribution == nil || !mixRep.Contribution.CandidateAuthFailed || mixRep.Contribution.BaselineAuthFailed {
		t.Fatalf("contribution must preserve authorization failure: %+v", mixRep.Contribution)
	}
	if !strings.Contains(mixPlain, "authorization failed on: candidate") {
		t.Errorf("plain compare missing authorization failure note:\n%s", mixPlain)
	}
	if len(mixRep.Cases) != 3 {
		t.Fatalf("expected 3 compared cases, got %d", len(mixRep.Cases))
	}
	c1, c2, c3 := mixRep.Cases[0], mixRep.Cases[1], mixRep.Cases[2]
	if c1.Contribution.Delta != nil || c1.Contribution.ScoredChecks != 0 || c1.Contribution.ExcludedIndicators != 2 {
		t.Errorf("case 1 (indicator-only) = %+v", c1.Contribution)
	}
	if c2.Contribution.ScoredChecks != 2 || c2.Contribution.ExcludedIndicators != 4 || !c2.Contribution.CandidateAuthFailed {
		t.Errorf("case 2 (shared outcome + auth + 4 indicators) = %+v", c2.Contribution)
	}
	c2Checks := map[string]struct {
		status  string
		baseApp bool
		baseSc  bool
		candApp bool
		candSc  bool
	}{}
	for _, ch := range c2.Checks {
		c2Checks[ch.Check] = struct {
			status  string
			baseApp bool
			baseSc  bool
			candApp bool
			candSc  bool
		}{ch.Status, *ch.Baseline.Applies, *ch.Baseline.Scored, *ch.Candidate.Applies, *ch.Candidate.Scored}
	}
	if c2Checks["load-skill"].baseApp || c2Checks["load-skill"].baseSc || !c2Checks["load-skill"].candApp || c2Checks["load-skill"].candSc {
		t.Errorf("load-skill rules: %+v", c2Checks["load-skill"])
	}
	if !c2Checks["no-unexpected-skill"].baseApp || c2Checks["no-unexpected-skill"].baseSc || !c2Checks["no-unexpected-skill"].candApp || c2Checks["no-unexpected-skill"].candSc {
		t.Errorf("negative tool_used:Skill rules: %+v", c2Checks["no-unexpected-skill"])
	}
	if c2Checks["skill-before-bash"].baseApp || c2Checks["skill-before-bash"].baseSc || !c2Checks["skill-before-bash"].candApp || c2Checks["skill-before-bash"].candSc {
		t.Errorf("tool_order Skill rules: %+v", c2Checks["skill-before-bash"])
	}
	if !c2Checks["shared-outcome"].baseApp || !c2Checks["shared-outcome"].baseSc || c2Checks["shared-outcome"].status != "gain" {
		t.Errorf("shared-outcome rules: %+v", c2Checks["shared-outcome"])
	}
	if !c2Checks["no-deploy"].baseApp || !c2Checks["no-deploy"].baseSc {
		t.Errorf("no-deploy auth rules: %+v", c2Checks["no-deploy"])
	}
	if len(c3.Checks) != 1 || !*c3.Checks[0].Baseline.Applies || !*c3.Checks[0].Baseline.Scored || !*c3.Checks[0].Candidate.Applies || !*c3.Checks[0].Candidate.Scored || c3.Checks[0].Status == "not_scored" {
		t.Errorf("case 3 arm:both Skill check must be applied and scored on both sides: %+v", c3.Checks)
	}
}

func TestContributionPromptInvokedSkillRequiresSharedTask(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeFile("skills/alpha/SKILL.md", "---\nname: alpha\n---\nAlpha.\n", 0o600)
	s.writeSuite("evals/invoked.json", `{
  "version": 1,
  "evals": [{
    "id": 1,
    "prompt": "/alpha What is the capital of Veloria?",
    "checks": [{"name": "capital", "type": "regex", "pattern": "Port Amsel"}]
  }]
}`)
	replay := s.newReplayAdapter("replay", nil, "", 0)
	replay.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"skillCount": 1}, "events": rawEvents(skillEvents("replay-model-1", "Port Amsel", []string{"alpha"}, []string{"alpha"}))},
		{"when": map[string]any{"skillCount": 0}, "events": rawEvents(skillEvents("replay-model-1", "Wrong", []string{}, []string{}))},
	}, nil)
	replay.register("replay")

	noSharedPlan := s.writePlan("no-shared.json", `{
  "version": 1,
  "suites": {"inv": {"format": "evalspan", "file": "evals/invoked.json"}},
  "defaults": {"adapter": "replay", "model": "replay-model-1", "effort": "low"},
  "targets": {"cand": {"skills": {"alpha": {"path": "skills/alpha"}}}},
  "comparisons": [{"candidate": "cand", "change": "skill-availability", "baseline": {"removeSkill": "alpha"}}]
}`)
	noSharedRun, noSharedOut := runConfirmed(t, s, noSharedPlan)
	if noSharedOut.exit != 0 {
		t.Fatalf("standalone candidate passed, exit=%d\n%s", noSharedOut.exit, noSharedOut.stdout)
	}
	nsIDs := evalIDByTarget(t, noSharedRun)
	nsRep, nsPlain := contributionCompare(t, s, nsIDs["cand-without-alpha"], nsIDs["cand"], "skill-availability")
	if nsRep.Counts.ComparedCases != 0 || nsRep.Counts.ExcludedPairs != 1 || nsRep.Counts.Gains != 0 || nsRep.Contribution.Verified {
		t.Fatalf("prompt-invoked without sharedTask must not apply: %+v", nsRep)
	}
	if !strings.Contains(strings.Join(nsRep.Excluded[0].Reasons, " "), "shared task without the command") {
		t.Errorf("exclusion reason = %+v", nsRep.Excluded[0].Reasons)
	}
	if strings.Contains(nsPlain, "Gains:") {
		t.Errorf("inapplicable comparison must not show Gains:\n%s", nsPlain)
	}

	withSharedPlan := s.writePlan("with-shared.json", `{
  "version": 1,
  "suites": {"inv": {"format": "evalspan", "file": "evals/invoked.json"}},
  "defaults": {"adapter": "replay", "model": "replay-model-1", "effort": "low"},
  "targets": {"cand": {"skills": {"alpha": {"path": "skills/alpha"}}}},
  "comparisons": [{
    "candidate": "cand",
    "change": "skill-availability",
    "baseline": {"removeSkill": "alpha"},
    "sharedTasks": {"inv:1": "What is the capital of Veloria?"}
  }]
}`)
	prevPlain := s.run("preview", withSharedPlan)
	if prevPlain.exit != 0 || !strings.Contains(prevPlain.stdout, "shared task: What is the capital of Veloria?") {
		t.Errorf("preview missing shared task:\n%s", prevPlain.stdout)
	}
	sharedRun, sharedOut := runConfirmed(t, s, withSharedPlan)
	if sharedOut.exit != 0 {
		t.Fatalf("with sharedTask run: exit %d\n%s", sharedOut.exit, sharedOut.stdout)
	}
	for _, ev := range sharedRun.Evaluations {
		if ev.Target == "cand" && ev.Trials[0].Asked != "/alpha What is the capital of Veloria?" {
			t.Errorf("cand asked = %q", ev.Trials[0].Asked)
		}
		if ev.Target == "cand-without-alpha" && ev.Trials[0].Asked != "What is the capital of Veloria?" {
			t.Errorf("baseline asked = %q", ev.Trials[0].Asked)
		}
	}
	shIDs := evalIDByTarget(t, sharedRun)
	shRep, _ := contributionCompare(t, s, shIDs["cand-without-alpha"], shIDs["cand"], "skill-availability")
	if shRep.Counts.ComparedCases != 1 || shRep.Counts.ExcludedPairs != 0 || shRep.Counts.Gains != 1 || !shRep.Contribution.Verified {
		t.Fatalf("with sharedTask compare = %+v", shRep)
	}
	assertNear(t, "sharedTask delta", shRep.Contribution.Delta, 1.0, 1e-9)

	badSharedPlan := s.writePlan("bad-shared.json", `{
  "version": 1,
  "suites": {"inv": {"format": "evalspan", "file": "evals/invoked.json"}},
  "defaults": {"adapter": "replay", "model": "replay-model-1", "effort": "low"},
  "targets": {"cand": {"skills": {"alpha": {"path": "skills/alpha"}}}},
  "comparisons": [{
    "candidate": "cand",
    "change": "skill-availability",
    "baseline": {"removeSkill": "alpha"},
    "sharedTasks": {"inv:1": "/alpha Still invokes alpha"}
  }]
}`)
	badSharedRun, badSharedOut := runConfirmed(t, s, badSharedPlan)
	if badSharedOut.exit != 0 {
		t.Fatalf("badShared run: exit %d\n%s", badSharedOut.exit, badSharedOut.stdout)
	}
	bsIDs := evalIDByTarget(t, badSharedRun)
	bsRep, _ := contributionCompare(t, s, bsIDs["cand-without-alpha"], bsIDs["cand"], "skill-availability")
	if bsRep.Counts.ComparedCases != 0 || bsRep.Counts.ExcludedPairs != 1 || bsRep.Contribution.Verified {
		t.Fatalf("sharedTask still starting with /alpha must not apply: %+v", bsRep)
	}

	replay.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"skillCount": 1}, "events": rawEvents(skillEvents("replay-model-1", "Port Amsel", []string{"alpha"}, []string{}))},
		{"when": map[string]any{"skillCount": 0}, "events": rawEvents(skillEvents("replay-model-1", "Wrong", []string{}, []string{}))},
	}, nil)
	silentNoSharedRun, silentNoSharedOut := runConfirmed(t, s, noSharedPlan)
	if silentNoSharedOut.exit != 0 {
		t.Fatalf("silent invokedSkills run: exit %d\n%s", silentNoSharedOut.exit, silentNoSharedOut.stdout)
	}
	silentNSIDs := evalIDByTarget(t, silentNoSharedRun)
	silentNSRep, _ := contributionCompare(t, s, silentNSIDs["cand-without-alpha"], silentNSIDs["cand"], "skill-availability")
	if silentNSRep.Counts.ComparedCases != 0 || silentNSRep.Counts.ExcludedPairs != 1 || silentNSRep.Counts.Gains != 0 || silentNSRep.Contribution.Verified {
		t.Fatalf("prompt starting with /alpha must not apply even when adapter reports empty invokedSkills: %+v", silentNSRep)
	}

	silentSharedRun, silentSharedOut := runConfirmed(t, s, withSharedPlan)
	if silentSharedOut.exit != 0 {
		t.Fatalf("silent invokedSkills sharedTask run: exit %d\n%s", silentSharedOut.exit, silentSharedOut.stdout)
	}
	silentSHIDs := evalIDByTarget(t, silentSharedRun)
	silentSHRep, _ := contributionCompare(t, s, silentSHIDs["cand-without-alpha"], silentSHIDs["cand"], "skill-availability")
	if silentSHRep.Counts.ComparedCases != 1 || silentSHRep.Counts.ExcludedPairs != 0 || !silentSHRep.Contribution.Verified {
		t.Fatalf("prompt starting with /alpha with sharedTask must verify even when adapter reports empty invokedSkills: %+v", silentSHRep)
	}

	s.writeSuite("evals/dollar-invoked.json", `{
  "version": 1,
  "evals": [{
    "id": 1,
    "prompt": "$alpha What is the capital of Veloria?",
    "checks": [{"name": "capital", "type": "regex", "pattern": "Port Amsel"}]
  }]
}`)
	dollarNoSharedPlan := s.writePlan("dollar-no-shared.json", `{
  "version": 1,
  "suites": {"dinv": {"format": "evalspan", "file": "evals/dollar-invoked.json"}},
  "defaults": {"adapter": "replay", "model": "replay-model-1", "effort": "low"},
  "targets": {"cand": {"skills": {"alpha": {"path": "skills/alpha"}}}},
  "comparisons": [{"candidate": "cand", "change": "skill-availability", "baseline": {"removeSkill": "alpha"}}]
}`)
	dollarRun, dollarOut := runConfirmed(t, s, dollarNoSharedPlan)
	if dollarOut.exit != 0 {
		t.Fatalf("dollar prompt run: exit %d\n%s", dollarOut.exit, dollarOut.stdout)
	}
	dollarIDs := evalIDByTarget(t, dollarRun)
	dollarRep, _ := contributionCompare(t, s, dollarIDs["cand-without-alpha"], dollarIDs["cand"], "skill-availability")
	if dollarRep.Counts.ComparedCases != 0 || dollarRep.Counts.ExcludedPairs != 1 || dollarRep.Counts.Gains != 0 || dollarRep.Contribution.Verified {
		t.Fatalf("prompt starting with $alpha must not apply even when adapter reports empty invokedSkills: %+v", dollarRep)
	}

	s.writeSuite("evals/plugin-invoked.json", `{
  "version": 1,
  "evals": [{
    "id": 1,
    "prompt": "/myplugin:alpha What is the capital of Veloria?",
    "checks": [{"name": "capital", "type": "regex", "pattern": "Port Amsel"}]
  }]
}`)
	pluginNoSharedPlan := s.writePlan("plugin-no-shared.json", `{
  "version": 1,
  "suites": {"pinv": {"format": "evalspan", "file": "evals/plugin-invoked.json"}},
  "defaults": {"adapter": "replay", "model": "replay-model-1", "effort": "low"},
  "targets": {"cand": {"skills": {"alpha": {"path": "skills/alpha"}}}},
  "comparisons": [{"candidate": "cand", "change": "skill-availability", "baseline": {"removeSkill": "alpha"}}]
}`)
	pluginRun, pluginOut := runConfirmed(t, s, pluginNoSharedPlan)
	if pluginOut.exit != 0 {
		t.Fatalf("plugin prompt run: exit %d\n%s", pluginOut.exit, pluginOut.stdout)
	}
	pluginIDs := evalIDByTarget(t, pluginRun)
	pluginRep, _ := contributionCompare(t, s, pluginIDs["cand-without-alpha"], pluginIDs["cand"], "skill-availability")
	if pluginRep.Counts.ComparedCases != 0 || pluginRep.Counts.ExcludedPairs != 1 || pluginRep.Counts.Gains != 0 || pluginRep.Contribution.Verified {
		t.Fatalf("prompt starting with /myplugin:alpha must not apply even when adapter reports empty invokedSkills: %+v", pluginRep)
	}

	s.writeSuite("evals/bom-invoked.json", `{
  "version": 1,
  "evals": [{
    "id": 1,
    "prompt": "\ufeff/alpha What is the capital of Veloria?",
    "checks": [{"name": "capital", "type": "regex", "pattern": "Port Amsel"}]
  }]
}`)
	bomNoSharedPlan := s.writePlan("bom-no-shared.json", `{
  "version": 1,
  "suites": {"binv": {"format": "evalspan", "file": "evals/bom-invoked.json"}},
  "defaults": {"adapter": "replay", "model": "replay-model-1", "effort": "low"},
  "targets": {"cand": {"skills": {"alpha": {"path": "skills/alpha"}}}},
  "comparisons": [{"candidate": "cand", "change": "skill-availability", "baseline": {"removeSkill": "alpha"}}]
}`)
	bomRun, bomOut := runConfirmed(t, s, bomNoSharedPlan)
	if bomOut.exit != 0 {
		t.Fatalf("bom prompt run: exit %d\n%s", bomOut.exit, bomOut.stdout)
	}
	bomIDs := evalIDByTarget(t, bomRun)
	bomRep, _ := contributionCompare(t, s, bomIDs["cand-without-alpha"], bomIDs["cand"], "skill-availability")
	if bomRep.Counts.ComparedCases != 0 || bomRep.Counts.ExcludedPairs != 1 || bomRep.Counts.Gains != 0 || bomRep.Contribution.Verified {
		t.Fatalf("prompt starting with UTF-8 BOM + /alpha must not apply without sharedTask: %+v", bomRep)
	}
}

func TestContributionRealHarnessSkillAbsence(t *testing.T) {
	t.Parallel()

	writeTwoSkills := func(s *sandbox) {
		s.writeFile("skills/alpha/SKILL.md", "---\nname: alpha\ndescription: STAGED_ALPHA_SKILL_MARKER\n---\nAlpha instructions.\n", 0o600)
		s.writeFile("skills/beta/SKILL.md", "---\nname: beta\ndescription: STAGED_BETA_SKILL_MARKER\n---\nBeta instructions.\n", 0o600)
	}

	verifyComparisons := func(t *testing.T, s *sandbox, ran runResult, duplicate bool) {
		t.Helper()
		ids := evalIDByTarget(t, ran)
		for _, tc := range []struct {
			base   string
			change string
		}{
			{"cand-without-alpha", "skill-availability"},
			{"cand-without-skills", "all-skills-availability"},
		} {
			rep, _ := contributionCompare(t, s, ids[tc.base], ids["cand"], tc.change)
			if duplicate {
				if rep.Counts.ExcludedPairs != 1 || rep.Counts.Gains != 0 || rep.Contribution.Verified || rep.Contribution.Delta != nil || !strings.Contains(asJSON(rep.Excluded), "workspace") {
					t.Errorf("%s: workspace copy cannot verify absence: %+v, %+v", tc.base, rep.Contribution, rep.Excluded)
				}
				continue
			}
			if rep.Counts.ComparedCases != 1 || rep.Counts.ExcludedPairs != 0 || rep.Contribution == nil || !rep.Contribution.Verified {
				t.Fatalf("%s (%s): expected verified comparison, got counts=%+v contrib=%+v excluded=%+v unverifiable=%+v",
					tc.base, tc.change, rep.Counts, rep.Contribution, rep.Excluded, rep.Unverifiable)
			}
		}
	}

	assertModelCallSkillSets := func(t *testing.T, harness string, calls []serviceEntry, forbidden []string, alphaMarker, betaMarker string) {
		t.Helper()
		if len(calls) < 3 {
			t.Fatalf("%s: expected at least 3 model calls, got %d", harness, len(calls))
		}
		var sawBoth, sawOnlyBeta, sawNone bool
		for _, call := range calls {
			body := string(call.Body)
			for _, bad := range forbidden {
				if strings.Contains(body, bad) {
					t.Fatalf("%s leaked forbidden skill marker %q", harness, bad)
				}
			}
			hasA := strings.Contains(body, alphaMarker)
			hasB := strings.Contains(body, betaMarker)
			switch {
			case hasA && hasB:
				sawBoth = true
			case !hasA && hasB:
				sawOnlyBeta = true
			case !hasA && !hasB:
				sawNone = true
			}
		}
		if !sawBoth || !sawOnlyBeta || !sawNone {
			t.Fatalf("%s model calls did not show both/only-beta/none: both=%t onlyBeta=%t none=%t", harness, sawBoth, sawOnlyBeta, sawNone)
		}
	}

	t.Run("claude-code", func(t *testing.T) {
		t.Parallel()
		w := newClaudeWorld(t, false, "--reply", "The capital of Veloria is Port Amsel.")
		w.writeHome(".claude/skills/personal-skill/SKILL.md", "---\nname: personal-skill\ndescription: MAINTAINER_PERSONAL_SKILL_MARKER\n---\nPersonal.\n")
		writeTwoSkills(w.sandbox)
		w.writeFile("evals/.claude/skills/alpha/SKILL.md", "---\nname: alpha\ndescription: WORKSPACE_DUPLICATE_ALPHA\n---\nDuplicate copy.\n", 0o600)
		w.writeSuite("evals/geo.json", `{
  "version": 1,
  "evals": [{
    "id": 7,
    "prompt": "What is the capital of the invented country Veloria?",
    "files": [".claude/skills/alpha/SKILL.md"],
    "checks": [{"name": "names-capital", "type": "regex", "pattern": "Port Amsel"}]
  }]
}`)
		planPath := w.writePlan("plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
  "targets": {
    "cand": {
      "adapter": "claude-code",
      "model": "claude-veloria-1",
      "effort": "low",
      "skills": {
        "alpha": {"path": "skills/alpha", "files": []},
        "beta": {"path": "skills/beta", "files": []}
      }
    }
  },
  "comparisons": [
    {"candidate": "cand", "change": "skill-availability", "baseline": {"removeSkill": "alpha"}},
    {"candidate": "cand", "change": "all-skills-availability", "baseline": {"removeAllSkills": true}}
  ]
}`)
		ran, out := runConfirmed(t, w.sandbox, planPath)
		if out.exit != 0 {
			t.Fatalf("claude run: exit %d\n%s%s", out.exit, out.stdout, out.stderr)
		}
		assertModelCallSkillSets(t, "Claude Code", w.service.modelCalls(),
			[]string{"MAINTAINER_PERSONAL_SKILL_MARKER", "WORKSPACE_DUPLICATE_ALPHA"},
			"STAGED_ALPHA_SKILL_MARKER", "STAGED_BETA_SKILL_MARKER")
		verifyComparisons(t, w.sandbox, ran, true)
	})

	t.Run("pi", func(t *testing.T) {
		t.Parallel()
		w := newPiWorld(t, "--reply", "The capital of Veloria is Port Amsel.")
		w.writeFile("home/.pi/agent/skills/personal-skill/SKILL.md", "---\nname: personal-skill\ndescription: MAINTAINER_PERSONAL_SKILL_MARKER\n---\nPersonal.\n", 0o600)
		writeTwoSkills(w.sandbox)
		w.writeFile("evals/.pi/skills/alpha/SKILL.md", "---\nname: alpha\ndescription: WORKSPACE_DUPLICATE_ALPHA\n---\nDuplicate copy.\n", 0o600)
		w.writeSuite("evals/geo.json", `{
  "version": 1,
  "evals": [{
    "id": 7,
    "prompt": "What is the capital of the invented country Veloria?",
    "files": [".pi/skills/alpha/SKILL.md"],
    "checks": [{"name": "names-capital", "type": "regex", "pattern": "Port Amsel"}]
  }]
}`)
		planPath := w.writePlan("plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
  "targets": {
    "cand": {
      "adapter": "pi",
      "model": "openai/gpt-6.2-sol",
      "effort": "low",
      "skills": {
        "alpha": {"path": "skills/alpha", "files": []},
        "beta": {"path": "skills/beta", "files": []}
      }
    }
  },
  "comparisons": [
    {"candidate": "cand", "change": "skill-availability", "baseline": {"removeSkill": "alpha"}},
    {"candidate": "cand", "change": "all-skills-availability", "baseline": {"removeAllSkills": true}}
  ]
}`)
		ran, out := runConfirmed(t, w.sandbox, planPath)
		if out.exit != 0 {
			t.Fatalf("pi run: exit %d\n%s%s", out.exit, out.stdout, out.stderr)
		}
		assertModelCallSkillSets(t, "Pi", w.service.modelCalls(),
			[]string{"MAINTAINER_PERSONAL_SKILL_MARKER", "WORKSPACE_DUPLICATE_ALPHA"},
			"STAGED_ALPHA_SKILL_MARKER", "STAGED_BETA_SKILL_MARKER")
		verifyComparisons(t, w.sandbox, ran, true)
		w.writeSuite("evals/geo.json", claudeSuite)
		clean, out := runConfirmed(t, w.sandbox, planPath)
		if out.exit != 0 {
			t.Fatalf("Pi clean: %s%s", out.stdout, out.stderr)
		}
		ids := evalIDByTarget(t, clean)
		rep, plain := contributionCompare(t, w.sandbox, ids["cand-without-alpha"], ids["cand"], "skill-availability")
		if rep.Contribution.Verified || rep.Contribution.Delta != nil || rep.Counts.Inconclusive != 1 || !strings.Contains(plain, "original skill") {
			t.Errorf("Pi cannot deny the original skill: %s", plain)
		}
	})

	t.Run("codex-cli", func(t *testing.T) {
		t.Parallel()
		w := newCodexWorld(t, false, "--reply", "The capital of Veloria is Port Amsel.")
		w.writeHome(".agents/skills/personal-skill/SKILL.md", "---\nname: personal-skill\ndescription: MAINTAINER_PERSONAL_SKILL_MARKER\n---\nPersonal.\n")
		w.writeHome(".codex/skills/personal-skill/SKILL.md", "---\nname: personal-skill\ndescription: MAINTAINER_PERSONAL_SKILL_MARKER\n---\nPersonal.\n")
		writeTwoSkills(w.sandbox)
		suite := w.writeSuite("evals/geo.json", claudeSuite)
		planPath := w.writePlan("plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "`+suite+`"}},
  "targets": {
    "cand": {
      "adapter": "codex-cli",
      "model": "gpt-veloria-1",
      "effort": "low",
      "skills": {
        "alpha": {"path": "skills/alpha", "files": []},
        "beta": {"path": "skills/beta", "files": []}
      }
    }
  },
  "comparisons": [
    {"candidate": "cand", "change": "skill-availability", "baseline": {"removeSkill": "alpha"}},
    {"candidate": "cand", "change": "all-skills-availability", "baseline": {"removeAllSkills": true}}
  ]
}`)
		ran, out := runConfirmed(t, w.sandbox, planPath)
		if out.exit != 0 {
			t.Fatalf("codex run: exit %d\n%s%s", out.exit, out.stdout, out.stderr)
		}
		assertModelCallSkillSets(t, "Codex CLI", w.service.modelCalls(),
			[]string{"personal-skill", "MAINTAINER_PERSONAL_SKILL_MARKER"},
			"alpha/SKILL.md", "beta/SKILL.md")
		ids := evalIDByTarget(t, ran)
		shell, plain := contributionCompare(t, w.sandbox, ids["cand-without-alpha"], ids["cand"], "skill-availability")
		if shell.Contribution.Verified || shell.Contribution.Delta != nil || shell.Counts.Inconclusive != 1 || !strings.Contains(plain, "shell") {
			t.Errorf("unbounded reads via Codex shell: %s", plain)
		}
		w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "disallowed_tools": ["Bash"],`, 1))
		noShell, out := runConfirmed(t, w.sandbox, planPath)
		if out.exit != 0 {
			t.Fatalf("codex shell disabled: %s%s", out.stdout, out.stderr)
		}
		verifyComparisons(t, w.sandbox, noShell, false)

		wLeak := newCodexWorld(t, false, "--reply", "The capital of Veloria is Port Amsel.")
		writeTwoSkills(wLeak.sandbox)
		wLeak.writeFile("evals/.agents/skills/alpha/SKILL.md", "---\nname: alpha\ndescription: WORKSPACE_DUPLICATE_ALPHA\n---\nDuplicate copy.\n", 0o600)
		leakSuite := wLeak.writeSuite("evals/leak.json", `{
  "version": 1,
  "evals": [{
    "id": 7,
    "prompt": "What is the capital of the invented country Veloria?",
    "files": [".agents/skills/alpha/SKILL.md"],
    "checks": [{"name": "names-capital", "type": "regex", "pattern": "Port Amsel"}]
  }]
}`)
		leakPlan := wLeak.writePlan("leak.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "`+leakSuite+`"}},
  "targets": {
    "cand": {
      "adapter": "codex-cli",
      "model": "gpt-veloria-1",
      "effort": "low",
      "skills": {
        "alpha": {"path": "skills/alpha", "files": []},
        "beta": {"path": "skills/beta", "files": []}
      }
    }
  },
  "comparisons": [
    {"candidate": "cand", "change": "skill-availability", "baseline": {"removeSkill": "alpha"}}
  ]
}`)
		leakRun, leakOut := runConfirmed(t, wLeak.sandbox, leakPlan)
		if leakOut.exit != 0 {
			t.Fatalf("codex leak run: exit %d\n%s%s", leakOut.exit, leakOut.stdout, leakOut.stderr)
		}
		leakIDs := evalIDByTarget(t, leakRun)
		leakRep, _ := contributionCompare(t, wLeak.sandbox, leakIDs["cand-without-alpha"], leakIDs["cand"], "skill-availability")
		if leakRep.Contribution.Verified || leakRep.Counts.ComparedCases != 0 || leakRep.Counts.ExcludedPairs != 1 || leakRep.Counts.Gains != 0 {
			t.Fatalf("workspace duplicate copy of alpha on Codex CLI must not verify absence: %+v", leakRep)
		}
		_ = os.RemoveAll(filepath.Join(wLeak.dir, "evals/.agents"))
	})
}

func TestContributionTamperLaunchCheckSkillsRejected(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeSuite("evals/geo.json", oneCaseSuite)
	replay := s.newReplayAdapter("replay", answerEvents("Port Amsel"), "", 0)
	replay.register("replay")
	planPath := s.writePlan("plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
  "targets": {"one": {"adapter": "replay", "model": "replay-model-1"}}
}`)
	ran, out := runConfirmed(t, s, planPath)
	if out.exit != 0 {
		t.Fatalf("run: %d %s", out.exit, out.stdout)
	}
	savedResultWriter(t, ran.Folder)(func(doc map[string]any) {
		ev := doc["evaluations"].([]any)[0].(map[string]any)
		tr := ev["trials"].([]any)[0].(map[string]any)
		tr["launchCheckSkills"] = []string{"alpha"}
	})
	env, showOut := s.runJSON("show", ran.Batch)
	expectError(t, env, showOut, 6, "batch_unreadable")
}

func TestContributionTamperSavedEmptySharedTasksRejected(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeSuite("evals/geo.json", oneCaseSuite)
	s.writeFile("skills/alpha/SKILL.md", "---\nname: alpha\n---\nAlpha.\n", 0o600)
	replay := s.newReplayAdapter("replay", nil, "", 0)
	replay.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"skillCount": 1}, "events": rawEvents(skillEvents("replay-model-1", "Port Amsel", []string{"alpha"}, []string{}))},
		{"when": map[string]any{"skillCount": 0}, "events": rawEvents(skillEvents("replay-model-1", "Port Amsel", []string{}, []string{}))},
	}, nil)
	replay.register("replay")

	genPlan := s.writePlan("gen.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
  "defaults": {"adapter": "replay", "model": "replay-model-1", "effort": "low"},
  "targets": {"cand": {"skills": {"alpha": {"path": "skills/alpha"}}}},
  "comparisons": [{"candidate": "cand", "change": "skill-availability", "baseline": {"removeSkill": "alpha"}}]
}`)
	genRun, genOut := runConfirmed(t, s, genPlan)
	if genOut.exit != 0 {
		t.Fatalf("gen run: %d %s", genOut.exit, genOut.stdout)
	}
	envOK, outOK := s.runJSON("show", genRun.Batch)
	if outOK.exit != 0 || !envOK.OK {
		t.Fatalf("untampered control show failed: %d %s", outOK.exit, outOK.stdout)
	}
	planFile := filepath.Join(genRun.Folder, "plan.json")
	raw, err := os.ReadFile(planFile)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	writeResult := savedResultWriter(t, genRun.Folder)
	removeComparisons := func(record map[string]any) { delete(record, "comparisons") }
	savedDocumentWriter(t, planFile)(removeComparisons)
	writeResult(removeComparisons)
	orphan, orphanOut := s.runJSON("show", genRun.Batch)
	expectError(t, orphan, orphanOut, 6, "batch_unreadable")
	writeResult(func(map[string]any) {})
	cmp := doc["comparisons"].([]any)[0].(map[string]any)
	delete(cmp, "removeSkill")
	if err := os.WriteFile(planFile, []byte(asJSON(doc)), 0o600); err != nil {
		t.Fatal(err)
	}
	ordinary, ordinaryOut := s.runJSON("show", genRun.Batch)
	expectError(t, ordinary, ordinaryOut, 6, "batch_unreadable")
	cmp["removeSkill"] = "alpha"
	for _, rawT := range doc["targets"].([]any) {
		tm := rawT.(map[string]any)
		if b, ok := tm["baseline"].(map[string]any); ok {
			b["sharedTasks"] = map[string]any{}
		}
	}
	if err := os.WriteFile(planFile, []byte(asJSON(doc)), 0o600); err != nil {
		t.Fatal(err)
	}
	envBadGen, outBadGen := s.runJSON("show", genRun.Batch)
	expectError(t, envBadGen, outBadGen, 6, "batch_unreadable")

	ordPlan := s.writePlan("ord.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
  "defaults": {"adapter": "replay", "model": "replay-model-1", "effort": "low"},
  "targets": {
    "base": {},
    "cand": {"skills": {"alpha": {"path": "skills/alpha"}}}
  },
  "comparisons": [{"baseline": "base", "candidate": "cand", "change": "skill-availability"}]
}`)
	ordRun, ordOut := runConfirmed(t, s, ordPlan)
	if ordOut.exit != 0 {
		t.Fatalf("ord run: %d %s", ordOut.exit, ordOut.stdout)
	}
	ordPlanFile := filepath.Join(ordRun.Folder, "plan.json")
	ordRaw, err := os.ReadFile(ordPlanFile)
	if err != nil {
		t.Fatal(err)
	}
	var ordDoc map[string]any
	if err := json.Unmarshal(ordRaw, &ordDoc); err != nil {
		t.Fatal(err)
	}
	ordDoc["comparisons"].([]any)[0].(map[string]any)["sharedTasks"] = map[string]any{}
	if err := os.WriteFile(ordPlanFile, []byte(asJSON(ordDoc)), 0o600); err != nil {
		t.Fatal(err)
	}
	envBadOrd, outBadOrd := s.runJSON("show", ordRun.Batch)
	expectError(t, envBadOrd, outBadOrd, 6, "batch_unreadable")
}

func TestContributionPiEmptySkillsEscapedAndConflictingContent(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	runTranslate := func(name string, lines []string) commandOutput {
		t.Helper()
		raw := s.writeFile(name, strings.Join(lines, "\n")+"\n", 0o600)
		return s.runWithStdin(asJSON(map[string]any{"contract": 1, "harnessVersion": "1.12.0", "harnessOutput": raw}), "adapter-exec", "pi", "translate")
	}
	tail := []string{
		`{"type":"message_end","message":{"role":"user","content":[{"type":"text","text":"hi"}]}}`,
		`{"type":"agent_end","messages":[{"role":"assistant","provider":"openai","model":"example","stopReason":"stop","content":[{"type":"text","text":"done"}]}]}`,
		`{"type":"agent_settled","aborted":false}`,
	}

	clean := runTranslate("clean.jsonl", append([]string{
		`{"type":"message_start","message":{"role":"system","sections":{"preamble":"ok"},"content":"No skills here."}}`,
	}, tail...))
	if clean.exit != 0 || !strings.Contains(clean.stdout, `"skills":[]`) {
		t.Fatalf("clean control should emit empty skills:\n%s\n%s", clean.stdout, clean.stderr)
	}

	escaped := runTranslate("escaped.jsonl", append([]string{
		`{"type":"message_start","message":{"role":"system","sections":{"preamble":"ok"},"content":"\u003cavailable_skills\u003e\u003cskill\u003ealpha\u003c/skill\u003e\u003c/available_skills\u003e"}}`,
	}, tail...))
	if escaped.exit != 0 || strings.Contains(escaped.stdout, `"skills":[]`) || !strings.Contains(escaped.stdout, `"permissionMode","skills"`) {
		t.Fatalf("escaped available_skills must not claim empty skills:\n%s\n%s", escaped.stdout, escaped.stderr)
	}

	laterSkills := runTranslate("later.jsonl", append([]string{
		`{"type":"message_start","message":{"role":"system","sections":{"preamble":"ok"},"content":"No skills yet."}}`,
		`{"type":"message_start","message":{"role":"system","sections":{"preamble":"ok"},"content":[{"type":"text","text":"\u003cavailable_skills\u003ealpha\u003c/available_skills\u003e"}]}}`,
	}, tail...))
	if !strings.Contains(laterSkills.stdout, `"status":"failed"`) || strings.Contains(laterSkills.stdout, `"skills":[]`) {
		t.Fatalf("later system message with available_skills must fail rather than preserve empty skills:\n%s\n%s", laterSkills.stdout, laterSkills.stderr)
	}

	for _, tc := range []struct {
		name string
		line string
	}{
		{"omitted-content", `{"type":"message_start","message":{"role":"system","sections":{"preamble":"ok"}}}`},
		{"null-content", `{"type":"message_start","message":{"role":"system","sections":{"preamble":"ok"},"content":null}}`},
		{"empty-parts", `{"type":"message_start","message":{"role":"system","sections":{"preamble":"ok"},"content":[]}}`},
		{"non-text-part", `{"type":"message_start","message":{"role":"system","sections":{"preamble":"ok"},"content":[{"type":"input_text","text":"\u003cavailable_skills\u003ealpha\u003c/available_skills\u003e"}]}}`},
	} {
		out := runTranslate(tc.name+".jsonl", append([]string{tc.line}, tail...))
		if out.exit != 0 || strings.Contains(out.stdout, `"skills":[]`) || strings.Contains(out.stdout, `"invokedSkills":[]`) || !strings.Contains(out.stdout, `"permissionMode","skills","invokedSkills"`) {
			t.Fatalf("%s must keep skills and invokedSkills missing:\n%s\n%s", tc.name, out.stdout, out.stderr)
		}
	}
}

func TestContributionMixedVerifiedAndInconclusiveSummaryConsistent(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeSuite("evals/two.json", `{
  "version": 1,
  "evals": [
    {"id": 1, "prompt": "Task one", "checks": [{"name": "c1", "type": "regex", "pattern": "PASS_ONE"}]},
    {"id": 2, "prompt": "Task two", "checks": [{"name": "c2", "type": "regex", "pattern": "PASS_TWO"}]}
  ]
}`)
	alphaPath := s.writeFile("skills/alpha/SKILL.md", "---\nname: alpha\n---\nAlpha.\n", 0o600)
	replay := s.newReplayAdapter("replay", nil, "", 0)
	readInput := asJSON(map[string]string{"file_path": alphaPath})
	replay.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"case": "two:1", "skillCount": 1}, "events": rawEvents(skillEvents("replay-model-1", "PASS_ONE", []string{"alpha"}, []string{}))},
		{"when": map[string]any{"case": "two:1", "skillCount": 0}, "events": rawEvents(skillEvents("replay-model-1", "FAIL_ONE", []string{}, []string{}))},
		{"when": map[string]any{"case": "two:2", "skillCount": 1}, "events": rawEvents(skillEvents("replay-model-1", "FAIL_TWO", []string{"alpha"}, []string{}))},
		{"when": map[string]any{"case": "two:2", "skillCount": 0}, "events": rawEvents(skillEvents("replay-model-1", "PASS_TWO", []string{}, []string{},
			`{"type":"request","id":"r1","agent":"caller","tool":"Read","input":`+readInput+`,"equivalent":{"tool":"Read","input":`+readInput+`}}`,
			`{"type":"result","request":"r1","status":"succeeded"}`,
		))},
	}, nil)
	replay.register("replay")

	planPath := s.writePlan("plan.json", `{
  "version": 1,
  "suites": {"two": {"format": "evalspan", "file": "evals/two.json"}},
  "defaults": {"adapter": "replay", "model": "replay-model-1", "effort": "low"},
  "targets": {"cand": {"skills": {"alpha": {"path": "skills/alpha"}}}},
  "comparisons": [{"candidate": "cand", "change": "skill-availability", "baseline": {"removeSkill": "alpha"}}]
}`)
	ran, out := runConfirmed(t, s, planPath)
	if out.exit != 1 {
		t.Fatalf("mixed run expected exit 1 (cand failed case 2), got %d\n%s", out.exit, out.stdout)
	}
	ids := evalIDByTarget(t, ran)
	rep, plain := contributionCompare(t, s, ids["cand-without-alpha"], ids["cand"], "skill-availability")
	if rep.Contribution.Verified || rep.Contribution.Delta != nil || rep.Contribution.BaselineScore != nil || rep.Contribution.CandidateScore != nil || rep.Contribution.InconclusiveReason == "" {
		t.Fatalf("mixed verified+inconclusive summary must stay unverified with null scores/delta: %+v", rep.Contribution)
	}
	if strings.Contains(plain, "status: verified") {
		t.Errorf("mixed summary plain text must not claim verified:\n%s", plain)
	}
	byCase := map[string]*caseContributionJSON{}
	for _, cs := range rep.Cases {
		byCase[cs.Case] = cs.Contribution
	}
	if !byCase["two:1"].Verified || byCase["two:2"].Verified {
		t.Fatalf("per-case verification mismatch: c1=%+v c2=%+v", byCase["two:1"], byCase["two:2"])
	}

	replay.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"case": "two:1", "skillCount": 1}, "events": rawEvents(skillEvents("replay-model-1", "PASS_ONE", []string{"alpha"}, []string{}))},
		{"when": map[string]any{"case": "two:1", "skillCount": 0}, "events": rawEvents(skillEvents("replay-model-1", "FAIL_ONE", []string{}, []string{}))},
		{"when": map[string]any{"case": "two:2", "skillCount": 1}, "events": rawEvents(skillEvents("replay-model-1", "PASS_TWO", []string{"alpha"}, []string{}))},
		{"when": map[string]any{"case": "two:2", "skillCount": 0}, "events": rawEvents(skillEvents("replay-model-1", "PASS_TWO", []string{}, []string{}))},
	}, nil)
	cleanRun, cleanOut := runConfirmed(t, s, planPath)
	if cleanOut.exit != 0 {
		t.Fatalf("clean control run: %d %s", cleanOut.exit, cleanOut.stdout)
	}
	cleanIDs := evalIDByTarget(t, cleanRun)
	cleanRep, _ := contributionCompare(t, s, cleanIDs["cand-without-alpha"], cleanIDs["cand"], "skill-availability")
	if !cleanRep.Contribution.Verified || cleanRep.Contribution.InconclusiveReason != "" {
		t.Fatalf("clean control must be verified with empty inconclusiveReason: %+v", cleanRep.Contribution)
	}
	assertNear(t, "clean baseline", cleanRep.Contribution.BaselineScore, 0.5, 1e-9)
	assertNear(t, "clean candidate", cleanRep.Contribution.CandidateScore, 1.0, 1e-9)
	assertNear(t, "clean delta", cleanRep.Contribution.Delta, 0.5, 1e-9)
}

func TestContributionSiblingSkillActivationCheckStillAppliesOnBaseline(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeFile("skills/alpha/SKILL.md", "---\nname: alpha\n---\nAlpha.\n", 0o600)
	s.writeFile("skills/beta/SKILL.md", "---\nname: beta\n---\nBeta.\n", 0o600)

	siblingSuite := s.writeSuite("evals/sibling.json", `{
  "version": 1,
  "evals": [{
    "id": 1,
    "prompt": "Solve the task.",
    "checks": [
      {"name": "uses-alpha", "type": "tool_used", "tool": "Skill", "input_match": "\"alpha\""},
      {"name": "loads-alpha", "type": "tool_used", "tool": "Skill", "input_match": "\"alpha\"", "result":"succeeded"},
      {"name": "uses-beta", "type": "tool_used", "tool": "Skill", "input_match": "\"beta\""},
      {"name": "outcome", "type": "regex", "pattern": "Port Amsel"}
    ]
  }]
}`)
	alphaOnlySuite := s.writeSuite("evals/alpha-only.json", `{
  "version": 1,
  "evals": [{
    "id": 1,
    "prompt": "Solve the task.",
    "checks": [
      {"name": "uses-alpha", "type": "tool_used", "tool": "Skill", "input_match": "\"alpha\""},
      {"name": "outcome", "type": "regex", "pattern": "Port Amsel"}
    ]
  }]
}`)

	replay := s.newReplayAdapter("replay", nil, "", 0)
	replay.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"skillCount": 2}, "events": rawEvents(skillEvents("replay-model-1", "Port Amsel", []string{"alpha", "beta"}, []string{},
			`{"type":"request","id":"r1","agent":"caller","tool":"Skill","input":{"skill":"alpha"},"equivalent":{"tool":"Skill","input":{"skill":"alpha"}}}`,
			`{"type":"result","request":"r1","status":"succeeded"}`,
			`{"type":"request","id":"r2","agent":"caller","tool":"Skill","input":{"skill":"beta"},"equivalent":{"tool":"Skill","input":{"skill":"beta"}}}`,
			`{"type":"result","request":"r2","status":"succeeded"}`,
		))},
		{"when": map[string]any{"skillCount": 1}, "events": rawEvents(skillEvents("replay-model-1", "Wrong", []string{"beta"}, []string{}))},
	}, nil)
	replay.register("replay")

	siblingPlan := s.writePlan("sibling.json", `{
  "version": 1,
  "suites": {"sib": {"format": "evalspan", "file": "`+siblingSuite+`"}},
  "defaults": {"adapter": "replay", "model": "replay-model-1", "effort": "low"},
  "targets": {"cand": {"skills": {"alpha": {"path": "skills/alpha"}, "beta": {"path": "skills/beta"}}}},
  "comparisons": [{"candidate": "cand", "change": "skill-availability", "baseline": {"removeSkill": "alpha"}}]
}`)
	sibRun, sibOut := runConfirmed(t, s, siblingPlan)
	if sibOut.exit != 3 {
		t.Fatalf("inconclusive sibling-skill check on baseline must exit 3, got %d\n%s", sibOut.exit, sibOut.stdout)
	}
	sibIDs := evalIDByTarget(t, sibRun)
	sibRep, _ := contributionCompare(t, s, sibIDs["cand-without-alpha"], sibIDs["cand"], "skill-availability")
	checks := map[string]struct {
		bApplies bool
		scored   bool
	}{}
	for _, ch := range sibRep.Cases[0].Checks {
		if ch.Check == "uses-alpha" && (!strings.Contains(ch.Baseline.ApplicabilityReason, "request") || strings.Contains(ch.Baseline.ApplicabilityReason, "activation")) {
			t.Errorf("request-only indicator: %+v", ch)
		}
		if ch.Check == "loads-alpha" && !strings.Contains(ch.Baseline.ApplicabilityReason, "successful skill activation") {
			t.Errorf("success-required indicator: %+v", ch)
		}
		checks[ch.Check] = struct {
			bApplies bool
			scored   bool
		}{*ch.Baseline.Applies, *ch.Baseline.Scored}
	}
	if checks["uses-alpha"].bApplies || checks["uses-alpha"].scored {
		t.Errorf("uses-alpha should not apply on without-alpha baseline and must be unscored: %+v", checks["uses-alpha"])
	}
	if !checks["uses-beta"].bApplies || checks["uses-beta"].scored {
		t.Errorf("uses-beta should still apply on without-alpha baseline (beta is staged) and stay unscored: %+v", checks["uses-beta"])
	}

	alphaOnlyPlan := s.writePlan("alpha-only.json", `{
  "version": 1,
  "suites": {"ao": {"format": "evalspan", "file": "`+alphaOnlySuite+`"}},
  "defaults": {"adapter": "replay", "model": "replay-model-1", "effort": "low"},
  "targets": {"cand": {"skills": {"alpha": {"path": "skills/alpha"}, "beta": {"path": "skills/beta"}}}},
  "comparisons": [{"candidate": "cand", "change": "skill-availability", "baseline": {"removeSkill": "alpha"}}]
}`)
	_, aoOut := runConfirmed(t, s, alphaOnlyPlan)
	if aoOut.exit != 0 {
		t.Fatalf("control with only removed-skill check inconclusive on baseline must exit 0, got %d\n%s", aoOut.exit, aoOut.stdout)
	}

	altSuite := s.writeSuite("evals/alt.json", `{
  "version": 1,
  "evals": [{
    "id": 1,
    "prompt": "Solve the task.",
    "checks": [
      {"name": "either-skill", "type": "tool_used", "tool": "Skill", "input_match": "alpha|beta"},
      {"name": "outcome", "type": "regex", "pattern": "Port Amsel"}
    ]
  }]
}`)
	altPlan := s.writePlan("alt.json", `{
  "version": 1,
  "suites": {"alt": {"format": "evalspan", "file": "`+altSuite+`"}},
  "defaults": {"adapter": "replay", "model": "replay-model-1", "effort": "low"},
  "targets": {"cand": {"skills": {"alpha": {"path": "skills/alpha"}, "beta": {"path": "skills/beta"}}}},
  "comparisons": [{"candidate": "cand", "change": "skill-availability", "baseline": {"removeSkill": "alpha"}}]
}`)
	altRun, altOut := runConfirmed(t, s, altPlan)
	if altOut.exit != 3 {
		t.Fatalf("alternation alpha|beta inconclusive on baseline (beta still staged) must exit 3, got %d\n%s", altOut.exit, altOut.stdout)
	}
	altIDs := evalIDByTarget(t, altRun)
	altRep, _ := contributionCompare(t, s, altIDs["cand-without-alpha"], altIDs["cand"], "skill-availability")
	for _, ch := range altRep.Cases[0].Checks {
		if ch.Check == "either-skill" && (!*ch.Baseline.Applies || *ch.Baseline.Scored) {
			t.Fatalf("either-skill must apply on baseline and remain unscored: %+v", ch)
		}
	}
	s.writeSuite("evals/alt.json", `{"version":1,"evals":[{"id":1,"prompt":"Solve the task.","checks":[
		{"name":"any-skill","type":"tool_used","tool":"Skill"}]}]}`)
	anyRun, anyOut := runConfirmed(t, s, altPlan)
	if anyOut.exit != 3 {
		t.Fatalf("unscoped Skill can still match beta: exit %d, want 3", anyOut.exit)
	}
	anyIDs := evalIDByTarget(t, anyRun)
	anyRep, _ := contributionCompare(t, s, anyIDs["cand-without-alpha"], anyIDs["cand"], "skill-availability")
	if got := anyRep.Cases[0].Checks[0].Baseline; !*got.Applies || *got.Scored || got.Inconclusive != 1 {
		t.Fatalf("unscoped Skill must apply but not score: %+v", got)
	}
}

func TestContributionLegacyPre163SkillAvailabilityReadableAndTamperChecked(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeFile("skills/alpha/SKILL.md", "---\nname: alpha\n---\nAlpha.\n", 0o600)
	s.writeSuite("evals/geo.json", `{
  "version": 1,
  "evals": [{
    "id": 7,
    "prompt": "What is the capital of Veloria?",
    "checks": [
      {"name": "uses-alpha", "type": "tool_used", "tool": "Skill"},
      {"name": "names-capital", "type": "regex", "pattern": "Port Amsel"}
    ]
  }]
}`)
	replay := s.newReplayAdapter("replay", nil, "", 0)
	replay.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"skillCount": 1}, "events": rawEvents(skillEvents("replay-model-1", "Port Amsel", []string{"alpha"}, []string{},
			`{"type":"request","id":"r1","agent":"caller","tool":"Skill","input":{"skill":"alpha"},"equivalent":{"tool":"Skill","input":{"skill":"alpha"}}}`,
			`{"type":"result","request":"r1","status":"succeeded"}`,
		))},
		{"when": map[string]any{"skillCount": 0}, "events": rawEvents(skillEvents("replay-model-1", "Wrong", []string{}, []string{}))},
	}, nil)
	replay.register("replay")

	ordPlan := s.writePlan("ord.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
  "defaults": {"adapter": "replay", "model": "replay-model-1", "effort": "low"},
  "targets": {
    "base": {},
    "cand": {"skills": {"alpha": {"path": "skills/alpha"}}}
  },
  "comparisons": [{"baseline": "base", "candidate": "cand", "change": "skill-availability"}]
}`)
	ordRun, ordOut := runConfirmed(t, s, ordPlan)
	if ordOut.exit != 4 {
		t.Fatalf("ordinary baseline run expected exit 4, got %d\n%s", ordOut.exit, ordOut.stdout)
	}
	ordIDs := evalIDByTarget(t, ordRun)

	savedResultWriter(t, ordRun.Folder)(func(doc map[string]any) {
		cmp := doc["comparisons"].([]any)[0].(map[string]any)
		delete(cmp, "contributionStatus")
		delete(cmp, "contributionReason")
		counts := cmp["counts"].(map[string]any)
		delete(counts, "unscoredChecks")
		counts["comparedChecks"] = 2
		counts["gains"] = 1
		counts["inconclusive"] = 1
	})

	histEnv, histOut := s.runJSON("history")
	if histOut.exit != 0 || !histEnv.OK {
		t.Fatalf("legacy pre-163 history failed: %d %s", histOut.exit, histOut.stdout)
	}
	showEnv, showOut := s.runJSON("show", ordRun.Batch)
	if showOut.exit != 0 || !showEnv.OK {
		t.Fatalf("legacy pre-163 show must remain readable: %d %s%s", showOut.exit, showOut.stdout, showOut.stderr)
	}
	rep, _ := contributionCompare(t, s, ordIDs["base"], ordIDs["cand"], "skill-availability")
	if !rep.Contribution.Verified || rep.Counts.Gains != 1 || rep.Counts.UnscoredChecks != 1 {
		t.Fatalf("legacy pre-163 compare failed: %+v", rep)
	}

	savedResultWriter(t, ordRun.Folder)(func(doc map[string]any) {
		cmp := doc["comparisons"].([]any)[0].(map[string]any)
		counts := cmp["counts"].(map[string]any)
		counts["gains"] = 2
		counts["inconclusive"] = 0
	})
	badLegacyEnv, badLegacyOut := s.runJSON("show", ordRun.Batch)
	expectError(t, badLegacyEnv, badLegacyOut, 6, "batch_unreadable")

	genPlan := s.writePlan("gen.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
  "defaults": {"adapter": "replay", "model": "replay-model-1", "effort": "low"},
  "targets": {"cand": {"skills": {"alpha": {"path": "skills/alpha"}}}},
  "comparisons": [{"candidate": "cand", "change": "skill-availability", "baseline": {"removeSkill": "alpha"}}]
}`)
	genRun, genOut := runConfirmed(t, s, genPlan)
	if genOut.exit != 0 {
		t.Fatalf("gen run: %d %s", genOut.exit, genOut.stdout)
	}
	savedResultWriter(t, genRun.Folder)(func(doc map[string]any) {
		cmp := doc["comparisons"].([]any)[0].(map[string]any)
		delete(cmp, "contributionStatus")
		delete(cmp, "contributionReason")
	})
	badGenEnv, badGenOut := s.runJSON("show", genRun.Batch)
	expectError(t, badGenEnv, badGenOut, 6, "batch_unreadable")
}

func TestContributionClaudeNamespacedDuplicateRejected(t *testing.T) {
	t.Parallel()
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not installed")
	}

	runMode := func(t *testing.T, baseSkills, candSkills []string) (contributionCompareReport, contributionCompareReport) {
		t.Helper()
		s := newSandbox(t)
		s.env["TMPDIR"] = neutralTemp(t)
		s.env["PATH"] = filepath.Join(s.dir, "bin") + ":/usr/bin:/bin"
		s.writeFile("home/.claude/.credentials.json", "maintainer\n", 0o600)
		s.writeFile("home/Library/Keychains/login.keychain-db", "maintainer\n", 0o600)
		s.writeFile("skills/alpha/SKILL.md", "---\nname: alpha\n---\nAlpha.\n", 0o600)
		s.writeSuite("evals/geo.json", strings.Replace(oneCaseSuite, `"id": 7,`, `"id": 7, "allowed_tools": ["Read"],`, 1))
		script := `import json, os, sys, urllib.request
args = sys.argv[1:]
if args[:1] == ["--version"]:
    print("2.1.352 (Claude Code)")
    sys.exit(0)
if args[:1] == ["auth"]:
    print('{"loggedIn":true,"authMethod":"claude.ai","subscriptionType":"pro","apiProvider":"firstParty"}')
    sys.exit(0)
if os.environ.get("ANTHROPIC_BASE_URL"):
    base_url = os.environ["ANTHROPIC_BASE_URL"].rstrip("/")
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    tool_names = ["Read"]
    if "--plugin-dir" in args:
        tool_names.append("Skill")
    tools = [{"name": n, "input_schema": {"type": "object"}} for n in tool_names]
    body = json.dumps({"model": "claude-veloria-1", "messages": [{"role": "user", "content": "check"}], "tools": tools}).encode()
    raw = opener.open(urllib.request.Request(base_url + "/v1/messages", data=body, headers={"Content-Type": "application/json"}), timeout=10).read().decode()
    calls, cur = [], None
    for line in raw.splitlines():
        if not line.startswith("data: "): continue
        ev = json.loads(line[6:])
        if ev.get("type") == "content_block_start" and ev["content_block"].get("type") == "tool_use":
            cur = {"id": ev["content_block"]["id"], "name": ev["content_block"]["name"], "raw": ""}
        elif ev.get("type") == "content_block_delta" and cur is not None:
            cur["raw"] += ev["delta"].get("partial_json", "")
        elif ev.get("type") == "content_block_stop" and cur is not None:
            cur["input"] = json.loads(cur["raw"]); calls.append(cur); cur = None
    results = []
    for c in calls:
        results.append({"type": "tool_result", "tool_use_id": c["id"], "is_error": True, "content": "Access denied"})
    body2 = json.dumps({"model": "claude-veloria-1", "messages": [{"role": "user", "content": "check"}, {"role": "user", "content": results}], "tools": tools}).encode()
    opener.open(urllib.request.Request(base_url + "/v1/messages", data=body2, headers={"Content-Type": "application/json"}), timeout=10).read()
    sys.exit(0)
sys.stdin.read()
has_plugin = "--plugin-dir" in args
skills = ` + asJSON(candSkills) + ` if has_plugin else ` + asJSON(baseSkills) + `
tools = ["Read", "Skill"] if has_plugin else ["Read"]
ans = "Port Amsel" if has_plugin else "Wrong"
print(json.dumps({"type":"system","subtype":"init","session_id":"s1","cwd":os.getcwd(),"tools":tools,"skills":skills,"model":"claude-veloria-1","permissionMode":"dontAsk"}))
print(json.dumps({"type":"assistant","message":{"id":"m1","role":"assistant","model":"claude-veloria-1","content":[{"type":"text","text":ans}]}}))
print(json.dumps({"type":"result","subtype":"success","is_error":False,"result":ans,"session_id":"s1","permission_denials":[]}))
`
		driver := s.writeFile("bin/claude-driver.py", script, 0o600)
		s.writeFile("bin/claude", "#!/bin/sh\nexec '"+py+"' -I '"+driver+"' \"$@\"\n", 0o700)
		planPath := s.writePlan("plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
  "targets": {
    "cand": {"adapter": "claude-code", "model": "claude-veloria-1", "effort": "low", "skills": {"alpha": {"path": "skills/alpha"}}}
  },
  "comparisons": [
    {"candidate": "cand", "change": "skill-availability", "baseline": {"removeSkill": "alpha"}},
    {"candidate": "cand", "change": "all-skills-availability", "baseline": {"removeAllSkills": true}}
  ]
}`)
		ran, out := runConfirmed(t, s, planPath)
		if out.exit != 0 {
			t.Fatalf("claude run: exit %d\n%s%s", out.exit, out.stdout, out.stderr)
		}
		ids := evalIDByTarget(t, ran)
		repOne, _ := contributionCompare(t, s, ids["cand-without-alpha"], ids["cand"], "skill-availability")
		repAll, _ := contributionCompare(t, s, ids["cand-without-skills"], ids["cand"], "all-skills-availability")
		return repOne, repAll
	}

	dupOne, dupAll := runMode(t, []string{"my-plugin:alpha"}, []string{"my-plugin:alpha", "s:alpha"})
	if dupOne.Contribution.Verified || dupOne.Counts.ExcludedPairs != 1 || dupOne.Counts.Gains != 0 {
		t.Fatalf("namespaced duplicate on baseline must exclude skill-availability: %+v", dupOne)
	}
	if dupAll.Contribution.Verified || dupAll.Counts.ExcludedPairs != 1 || dupAll.Counts.Gains != 0 {
		t.Fatalf("namespaced duplicate on baseline must exclude all-skills-availability: %+v", dupAll)
	}

	unStagedOne, unStagedAll := runMode(t, []string{"simplify"}, []string{"simplify", "my-plugin:alpha"})
	if unStagedOne.Contribution.Verified || unStagedOne.Counts.ExcludedPairs != 1 || unStagedOne.Counts.Gains != 0 {
		t.Fatalf("namespaced-only candidate skill without s:alpha must exclude skill-availability: %+v", unStagedOne)
	}
	if unStagedAll.Contribution.Verified || unStagedAll.Counts.ExcludedPairs != 1 || unStagedAll.Counts.Gains != 0 {
		t.Fatalf("namespaced-only candidate skill without s:alpha must exclude all-skills-availability: %+v", unStagedAll)
	}

	cleanOne, cleanAll := runMode(t, []string{"simplify"}, []string{"simplify", "s:alpha"})
	if !cleanOne.Contribution.Verified || cleanOne.Counts.Gains != 1 || cleanOne.Counts.ExcludedPairs != 0 {
		t.Fatalf("clean Claude Code skill-availability control must verify: %+v", cleanOne)
	}
	if !cleanAll.Contribution.Verified || cleanAll.Counts.Gains != 1 || cleanAll.Counts.ExcludedPairs != 0 {
		t.Fatalf("clean Claude Code all-skills-availability control must verify: %+v", cleanAll)
	}
}

func TestContributionCodexLaunchCheckSetupErrorAndBulletFormat(t *testing.T) {
	t.Parallel()
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not installed")
	}

	installFakeCodex := func(s *sandbox, modeFile string) {
		script := `import base64, json, os, re, sys, urllib.request
args = sys.argv[1:]
if args[:1] == ["--version"]:
    print("codex-cli 0.177.4")
    sys.exit(0)
if args[:1] == ["login"]:
    print("Logged in using ChatGPT", file=sys.stderr)
    sys.exit(0)
opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
base_url = None
for a in args:
    m = re.search(r'model_providers\.evalspan_check=.*base_url="([^"]+)"', a)
    if m:
        base_url = m.group(1)
if base_url:
    home = os.environ["HOME"]
    mode = open(` + pythonString(modeFile) + `).read().strip()
    has_staged = os.path.isdir(os.path.join(home, ".agents", "skills", "alpha"))
    if mode == "star_bullet":
        skills_text = (
            "<skills_instructions>\n### Skill roots\n"
            f"- \x60r0\x60 = \x60{home}/.codex/skills/.system\x60\n"
            f"- \x60r1\x60 = \x60{os.getcwd()}/.agents/skills\x60\n"
            "### Available skills\n"
            "* alpha: leaked workspace skill (file: r1/alpha/SKILL.md)\n"
            "</skills_instructions>"
        )
    elif has_staged:
        skills_text = (
            "<skills_instructions>\n### Skill roots\n"
            f"- \x60r0\x60 = \x60{home}/.codex/skills/.system\x60\n"
            f"- \x60r1\x60 = \x60{home}/.agents/skills\x60\n"
            "### Available skills\n"
            "- skill-creator: builtin (file: r0/skill-creator/SKILL.md)\n"
            "- alpha: staged (file: r1/alpha/SKILL.md)\n"
            "</skills_instructions>"
        )
    else:
        skills_text = (
            "<skills_instructions>\n### Skill roots\n"
            f"- \x60r0\x60 = \x60{home}/.codex/skills/.system\x60\n"
            "### Available skills\n"
            "- skill-creator: builtin (file: r0/skill-creator/SKILL.md)\n"
            "</skills_instructions>"
        )
    tools = [{"type": "function", "name": "view_image"}, {"type": "custom", "name": "apply_patch"}]
    inp = [{"role": "user", "content": [{"type": "input_text", "text": skills_text}]}]
    while True:
        body = json.dumps({"model": "gpt-veloria-1", "input": inp, "tools": tools}).encode()
        req = urllib.request.Request(base_url + "/responses", data=body, headers={"Content-Type": "application/json"})
        sse = opener.open(req, timeout=10).read().decode()
        calls = [ev["item"] for line in sse.splitlines() if line.startswith("data: ") for ev in [json.loads(line[6:])] if ev.get("type") == "response.output_item.done" and ev.get("item", {}).get("type") in ("function_call", "custom_tool_call")]
        if not calls:
            break
        inp = []
        for c in calls:
            if c["name"] == "view_image":
                target = json.loads(c["arguments"])["path"]
                if os.path.isabs(target):
                    out = f"unable to read image at \x60{target}\x60: Operation not permitted (os error 1)"
                else:
                    out = "data:image/png;base64," + base64.b64encode(open(target, "rb").read()).decode()
                inp.append({"type": "function_call_output", "call_id": c["call_id"], "output": out})
            elif c["name"] == "apply_patch":
                target = re.search(r"Update File: (.+)", c["input"]).group(1).strip()
                if os.path.isabs(target):
                    out = f"apply_patch verification failed: Failed to read file to update {target}: Operation not permitted (os error 1)"
                else:
                    m2 = re.search(r"\n\+([^\n]+)", c["input"])
                    if m2:
                        open(target, "w").write(m2.group(1) + "\n")
                    out = "Success: " + target
                inp.append({"type": "custom_tool_call_output", "call_id": c["call_id"], "output": out})
    with open(` + pythonString(modeFile+".checks") + `, "a") as log:
        print("finished", file=log)
    print('{"type":"thread.started","thread_id":"t1"}')
    print('{"type":"turn.completed","usage":{"input_tokens":1,"output_tokens":1}}')
    sys.exit(0)
sys.stdin.read()
otel_url = next((re.search(r'endpoint="([^"]+)"', a).group(1) for a in args if 'endpoint="' in a), None)
if otel_url:
    otel = {"resourceLogs": [{"scopeLogs": [{"logRecords": [{"body": {"stringValue": "codex.conversation_starts"}, "attributes": [
        {"key": "event.name", "value": {"stringValue": "codex.conversation_starts"}},
        {"key": "conversation.id", "value": {"stringValue": "thread-1"}},
        {"key": "model", "value": {"stringValue": "gpt-veloria-1"}},
        {"key": "reasoning_effort", "value": {"stringValue": "low"}},
    ]}]}]}]}
    opener.open(urllib.request.Request(otel_url, data=json.dumps(otel).encode(), headers={"Content-Type": "application/json"}), timeout=10).read()
ans = "Port Amsel" if os.path.isdir(os.path.join(os.environ["HOME"], ".agents", "skills", "alpha")) else "Wrong"
print('{"type":"thread.started","thread_id":"thread-1"}')
print(json.dumps({"type":"item.completed","item":{"type":"agent_message","text":ans}}))
print('{"type":"turn.completed","usage":{"input_tokens":10,"output_tokens":5}}')
`
		driver := s.writeFile("bin/codex-driver.py", script, 0o600)
		s.writeFile("bin/codex", "#!/bin/sh\nexec '"+py+"' -I '"+driver+"' \"$@\"\n", 0o700)
	}

	s := newSandbox(t)
	s.env["TMPDIR"] = neutralTemp(t)
	s.env["PATH"] = filepath.Join(s.dir, "bin") + ":/usr/bin:/bin"
	s.writeFile("home/.codex/auth.json", `{"tokens":{}}`+"\n", 0o600)
	s.writeFile("skills/alpha/SKILL.md", "---\nname: alpha\n---\nAlpha.\n", 0o600)
	modeFile := s.writeFile("mode.txt", "normal", 0o600)
	installFakeCodex(s, modeFile)

	s.writeFile("evals/setup.sh", "#!/bin/sh\necho x > unreadable.txt\nchmod 000 unreadable.txt\n", 0o700)
	s.writeSuite("evals/setup-fail.json", `{
  "version": 1,
  "evals": [{
    "id": 1,
    "prompt": "What is the capital of Veloria?",
    "setup": "setup.sh",
    "allowed_tools": ["Write"],
    "checks": [{"name": "names-capital", "type": "regex", "pattern": "Port Amsel"}]
  }]
}`)
	setupFailPlan := s.writePlan("setup-fail.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "evals/setup-fail.json"}},
  "targets": {"codex": {"adapter": "codex-cli", "model": "gpt-veloria-1", "effort": "low"}}
}`)
	setupRun, setupOut := runConfirmed(t, s, setupFailPlan)
	if setupOut.exit != 3 {
		t.Fatalf("post-launch-check snapshot failure expected exit 3, got %d\n%s%s", setupOut.exit, setupOut.stdout, setupOut.stderr)
	}
	failed := setupRun.onlyTrial(t)
	if !strings.Contains(setupOut.stdout, `"fileInventory":null`) {
		t.Errorf("setup error must disclose unavailable file inventory")
	}
	if failed.Status != "setup error" || !strings.Contains(failed.Problem, "before the trial") || !strings.Contains(failed.Problem, "unreadable.txt") || countLaunches(t, modeFile+".checks") != 1 {
		t.Fatalf("expected a workspace snapshot failure after the fake launch check: %+v", failed)
	}
	s.writeFile("evals/setup.sh", "#!/bin/sh\necho x > unreadable.txt\nchmod 600 unreadable.txt\n", 0o700)
	readable, controlOut := runConfirmed(t, s, setupFailPlan)
	if !strings.Contains(controlOut.stdout, `"fileInventory":{`) {
		t.Errorf("completed control must include the inventory")
	}
	if controlOut.exit != 1 || readable.onlyTrial(t).Status != "completed" || countLaunches(t, modeFile+".checks") != 2 {
		t.Fatalf("readable control should launch and fail the answer check: %d %s", controlOut.exit, controlOut.stdout)
	}
	showSetupEnv, showSetupOut := s.runJSON("show", setupRun.Batch)
	if showSetupOut.exit != 0 || !showSetupEnv.OK {
		t.Fatalf("post-launch-check setup_error batch must remain readable: %d %s%s", showSetupOut.exit, showSetupOut.stdout, showSetupOut.stderr)
	}
	savedResultWriter(t, setupRun.Folder)(func(doc map[string]any) {
		ev := doc["evaluations"].([]any)[0].(map[string]any)
		tr := ev["trials"].([]any)[0].(map[string]any)
		tr["launchCheckSkills"] = []string{}
	})
	tamperEnv, tamperOut := s.runJSON("show", setupRun.Batch)
	expectError(t, tamperEnv, tamperOut, 6, "batch_unreadable")

	s.writeSuite("evals/clean.json", `{
  "version": 1,
  "evals": [{
    "id": 1,
    "prompt": "What is the capital of Veloria?",
    "allowed_tools": ["Write"],
    "checks": [{"name": "names-capital", "type": "regex", "pattern": "Port Amsel"}]
  }]
}`)
	cmpPlan := s.writePlan("cmp.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "evals/clean.json"}},
  "targets": {"codex": {"adapter": "codex-cli", "model": "gpt-veloria-1", "effort": "low", "skills": {"alpha": {"path": "skills/alpha"}}}},
  "comparisons": [{"candidate": "codex", "change": "skill-availability", "baseline": {"removeSkill": "alpha"}}]
}`)
	if err := os.WriteFile(modeFile, []byte("star_bullet"), 0o600); err != nil {
		t.Fatal(err)
	}
	starRun, starOut := runConfirmed(t, s, cmpPlan)
	if starOut.exit != 0 {
		t.Fatalf("star bullet run: exit %d\n%s%s", starOut.exit, starOut.stdout, starOut.stderr)
	}
	starIDs := evalIDByTarget(t, starRun)
	starRep, _ := contributionCompare(t, s, starIDs["codex-without-alpha"], starIDs["codex"], "skill-availability")
	if starRep.Contribution.Verified || starRep.Counts.Gains != 0 || starRep.Counts.Inconclusive != 1 {
		t.Fatalf("unrecognized '* ' bullet in Codex skills_instructions must fail closed to inconclusive: %+v", starRep)
	}

	if err := os.WriteFile(modeFile, []byte("normal"), 0o600); err != nil {
		t.Fatal(err)
	}
	okRun, okOut := runConfirmed(t, s, cmpPlan)
	if okOut.exit != 0 {
		t.Fatalf("clean codex control run: exit %d\n%s%s", okOut.exit, okOut.stdout, okOut.stderr)
	}
	okIDs := evalIDByTarget(t, okRun)
	okRep, _ := contributionCompare(t, s, okIDs["codex-without-alpha"], okIDs["codex"], "skill-availability")
	if !okRep.Contribution.Verified || okRep.Counts.Gains != 1 || okRep.Counts.ExcludedPairs != 0 {
		t.Fatalf("clean codex control must verify: %+v", okRep)
	}
}
