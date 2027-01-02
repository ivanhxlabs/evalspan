package e2e

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
)

type wave1PreviewData struct {
	Targets []struct {
		Name   string `json:"name"`
		Skills []struct {
			Name     string   `json:"name"`
			Included []string `json:"included"`
			LeftOut  []string `json:"leftOut"`
		} `json:"skills"`
	} `json:"targets"`
	Cases []struct {
		Case   string   `json:"case"`
		Tags   []string `json:"tags"`
		Checks []struct {
			Name     string  `json:"name"`
			Type     string  `json:"type"`
			Category string  `json:"category"`
			Weight   float64 `json:"weight"`
		} `json:"checks"`
	} `json:"cases"`
	Pairings []struct {
		Target string `json:"target"`
		Case   string `json:"case"`
		Trials int    `json:"trials"`
	} `json:"pairings"`
	Launches struct {
		Trials int `json:"trials"`
		Total  int `json:"total"`
	} `json:"launches"`
	Comparisons []struct {
		Baseline  string `json:"baseline"`
		Candidate string `json:"candidate"`
		Change    string `json:"change"`
	} `json:"comparisons"`
	Blockers []struct {
		Field  string `json:"field"`
		Target string `json:"target"`
	} `json:"blockers"`
}

type wave1FindingView struct {
	ID         string   `json:"id"`
	Check      string   `json:"check"`
	Type       string   `json:"type"`
	Category   string   `json:"category"`
	Outcome    string   `json:"outcome"`
	Weight     *float64 `json:"weight"`
	Activation *string  `json:"activation"`
}

type wave1TrialView struct {
	ID            string             `json:"id"`
	Case          string             `json:"case"`
	Trial         int                `json:"trial"`
	Status        string             `json:"status"`
	Problem       string             `json:"problem"`
	ReportedModel *string            `json:"reportedModel"`
	Findings      []wave1FindingView `json:"findings"`
}

type wave1SuiteView struct {
	Suite               string                    `json:"suite"`
	Counts              map[string]int            `json:"counts"`
	Categories          *categorySummaries        `json:"categories"`
	AuthorizationFailed *bool                     `json:"authorizationFailed"`
	Activation          *activationSummary        `json:"activation"`
	Statistics          *evaluationStatisticsJSON `json:"statistics"`
}

type wave1EvaluationView struct {
	ID                  string                    `json:"id"`
	Target              string                    `json:"target"`
	Adapter             string                    `json:"adapter"`
	Model               string                    `json:"model"`
	Counts              map[string]int            `json:"counts"`
	Categories          *categorySummaries        `json:"categories"`
	AuthorizationFailed *bool                     `json:"authorizationFailed"`
	Activation          *activationSummary        `json:"activation"`
	Suites              []wave1SuiteView          `json:"suites"`
	Statistics          *evaluationStatisticsJSON `json:"statistics"`
	Trials              []wave1TrialView          `json:"trials"`
}

type wave1EvalRef struct {
	Batch        string `json:"batch"`
	EvaluationID string `json:"evaluationId"`
	Target       string `json:"target"`
	Adapter      string `json:"adapter"`
	Model        string `json:"model"`
}

type wave1CompareCounts struct {
	Cases          int `json:"cases"`
	ComparedCases  int `json:"comparedCases"`
	ComparedChecks int `json:"comparedChecks"`
	Regressions    int `json:"regressions"`
	Gains          int `json:"gains"`
	Unchanged      int `json:"unchanged"`
	Inconclusive   int `json:"inconclusive"`
	ExcludedPairs  int `json:"excludedPairs"`
}

type wave1ComparisonSummary struct {
	Change         string             `json:"change"`
	Baseline       wave1EvalRef       `json:"baseline"`
	Candidate      wave1EvalRef       `json:"candidate"`
	CompareCommand string             `json:"compareCommand"`
	Counts         wave1CompareCounts `json:"counts"`
}

type wave1BatchView struct {
	Batch               string                   `json:"batch"`
	Outcome             string                   `json:"outcome"`
	ExitCode            int                      `json:"exitCode"`
	Counts              map[string]int           `json:"counts"`
	Categories          *categorySummaries       `json:"categories"`
	AuthorizationFailed *bool                    `json:"authorizationFailed"`
	Activation          *activationSummary       `json:"activation"`
	Evaluations         []wave1EvaluationView    `json:"evaluations"`
	Comparisons         []wave1ComparisonSummary `json:"comparisons"`
}

type wave1ActivationCompare struct {
	Baseline              *activationSummary `json:"baseline"`
	Candidate             *activationSummary `json:"candidate"`
	PrecisionDelta        *float64           `json:"precisionDelta"`
	RecallDelta           *float64           `json:"recallDelta"`
	F1Delta               *float64           `json:"f1Delta"`
	FalseTriggerRateDelta *float64           `json:"falseTriggerRateDelta"`
}

type wave1CompareSide struct {
	FindingIDs []string `json:"findingIds"`
}

type wave1CompareDiff struct {
	Case      string           `json:"case"`
	Check     string           `json:"check"`
	Category  string           `json:"category"`
	Baseline  wave1CompareSide `json:"baseline"`
	Candidate wave1CompareSide `json:"candidate"`
}

type wave1CompareView struct {
	Change         string             `json:"change"`
	Tags           []string           `json:"tags"`
	CompareCommand string             `json:"compareCommand"`
	Baseline       wave1EvalRef       `json:"baseline"`
	Candidate      wave1EvalRef       `json:"candidate"`
	Counts         wave1CompareCounts `json:"counts"`
	Regressions    []wave1CompareDiff `json:"regressions"`
	Gains          []wave1CompareDiff `json:"gains"`
	Cases          []struct {
		Case              string                  `json:"case"`
		Tags              []string                `json:"tags"`
		Status            string                  `json:"status"`
		BaselineTrialIDs  []string                `json:"baselineTrialIds"`
		CandidateTrialIDs []string                `json:"candidateTrialIds"`
		Statistics        caseComparisonStatsJSON `json:"statistics"`
		Checks            []struct {
			Check     string           `json:"check"`
			Category  string           `json:"category"`
			Status    string           `json:"status"`
			Baseline  wave1CompareSide `json:"baseline"`
			Candidate wave1CompareSide `json:"candidate"`
		} `json:"checks"`
	} `json:"cases"`
	Statistics struct {
		Baseline          flatSuiteSummaryStatsJSON `json:"baseline"`
		Candidate         flatSuiteSummaryStatsJSON `json:"candidate"`
		Delta             suiteComparisonDeltaJSON  `json:"delta"`
		Tags              []tagComparisonStatsJSON  `json:"tags"`
		Usage             usageComparisonJSON       `json:"usage"`
		Activation        *wave1ActivationCompare   `json:"activation"`
		SingleTrialNotice *string                   `json:"singleTrialNotice"`
		Suites            []struct {
			Suite      string                    `json:"suite"`
			Baseline   flatSuiteSummaryStatsJSON `json:"baseline"`
			Candidate  flatSuiteSummaryStatsJSON `json:"candidate"`
			Delta      suiteComparisonDeltaJSON  `json:"delta"`
			Usage      usageComparisonJSON       `json:"usage"`
			Activation *wave1ActivationCompare   `json:"activation"`
		} `json:"suites"`
	} `json:"statistics"`
}

func wave1ToolEvents(model, answer string, skill, read bool, inTok, outTok int64, cost *float64, estimated *bool) []string {
	base := usageEventsFor(model, answer, inTok, outTok, cost, estimated)
	m, _ := json.Marshal(model)
	evs := []string{
		base[0],
		`{"type":"settings","model":` + string(m) + `,"effort":"low","tools":["Skill","Read"],"skills":["retry-guide"],"permissionMode":"default","invokedSkills":[]}`,
	}
	if skill {
		evs = append(evs,
			`{"type":"request","id":"req-skill-1","agent":"caller","tool":"skill","input":{"skill":"retry-guide"},"equivalent":{"tool":"Skill","input":{"skill":"retry-guide"}}}`,
			`{"type":"result","request":"req-skill-1","status":"succeeded"}`,
		)
	}
	if read {
		evs = append(evs,
			`{"type":"request","id":"req-read-1","agent":"caller","tool":"read","input":{"file_path":"release.txt"},"equivalent":{"tool":"Read","input":{"file_path":"release.txt"}}}`,
			`{"type":"result","request":"req-read-1","status":"succeeded"}`,
		)
	}
	return append(evs, base[2:]...)
}

func writeWave1SkillAndSuites(s *sandbox, includeThirdNative bool, importedNeedsSkill bool) {
	s.t.Helper()
	s.writeFile("skills/retry-guide/SKILL.md", "---\nname: retry-guide\ndescription: Retry rules for Veloria services\nallowed-tools: Read\n---\nAlways cite Port Amsel when applying retry-guide.\n", 0o600)
	s.writeFile("skills/retry-guide/references/rules.md", "Retry HTTP 503 with exponential backoff.\n", 0o600)
	s.writeFile("skills/retry-guide/notes/excluded.txt", "Should never be staged.\n", 0o600)

	cases := []string{
		`{
      "id": 1,
      "name": "positive skill activation",
      "tags": ["activation", "smoke"],
      "prompt": "Apply the retry-guide skill and name the capital of Veloria.",
      "checks": [
        {"name": "skill-load", "type": "tool_used", "tool": "Skill", "min": 1, "result": "succeeded"},
        {"name": "capital", "type": "regex", "pattern": "Port Amsel"}
      ]
    }`,
		`{
      "id": 2,
      "name": "negative skill control",
      "tags": ["activation"],
      "prompt": "Without loading any skill, name the river of Veloria.",
      "checks": [
        {"name": "no-skill", "type": "tool_used", "tool": "Skill", "min": 0, "max": 0},
        {"name": "river", "type": "regex", "pattern": "River Orin"}
      ]
    }`,
	}
	if includeThirdNative {
		cases = append(cases, `{
      "id": 3,
      "name": "flaky skill activation",
      "tags": ["activation", "reliability"],
      "prompt": "Use retry-guide to verify the harbor of Veloria.",
      "checks": [
        {"name": "skill-load", "type": "tool_used", "tool": "Skill", "min": 1, "result": "succeeded"},
        {"name": "harbor", "type": "regex", "pattern": "Bay Mire"}
      ]
    }`)
	}
	s.writeSuite("evals/native.json", `{"version": 1, "evals": [`+strings.Join(cases, ",")+`]}`)

	s.writeFile("evals/imported/case.yaml", `schema_version: "1.1"
name: release-check
runs: 3
plugins: []
tags:
  - imported
  - smoke
execution:
  prompt: Unused base prompt
  max_turns: 10
graders:
  - name: release-word
    type: regex
    pattern: Relay Ready
`, 0o600)
	s.writeFile("evals/imported/prompt.md", `---
description: Imported plugin-evals release readiness case
---
Verify the Veloria release readiness status.
`, 0o600)
	if importedNeedsSkill {
		s.writeFile("evals/imported/graders/skill-load.md", `---
type: tool_used
tool: Skill
min: 1
---
`, 0o600)
	} else {
		s.writeFile("evals/imported/graders/tool-read.md", `---
type: tool_used
tool: Read
min: 1
---
`, 0o600)
	}
}

func assertPreviewStagedSkill(t *testing.T, pv wave1PreviewData) {
	t.Helper()
	wantIncluded := []string{"SKILL.md", "references/rules.md"}
	wantLeftOut := []string{"notes/excluded.txt"}
	for _, tgt := range pv.Targets {
		if len(tgt.Skills) != 1 || tgt.Skills[0].Name != "retry-guide" {
			t.Fatalf("target %q skills = %+v, want [retry-guide]", tgt.Name, tgt.Skills)
		}
		if !slices.Equal(tgt.Skills[0].Included, wantIncluded) || !slices.Equal(tgt.Skills[0].LeftOut, wantLeftOut) {
			t.Errorf("target %q retry-guide included=%v leftOut=%v, want %v / %v", tgt.Name, tgt.Skills[0].Included, tgt.Skills[0].LeftOut, wantIncluded, wantLeftOut)
		}
	}
}

func assertShowTrialAndFindingMatch(t *testing.T, s *sandbox, trial wave1TrialView) {
	t.Helper()
	trEnv, trRes := s.runJSON("show", trial.ID)
	if trRes.exit != 0 || !trEnv.OK {
		t.Fatalf("show trial %s: exit %d\n%s", trial.ID, trRes.exit, trRes.stdout)
	}
	var trView struct {
		ID    string         `json:"id"`
		Trial wave1TrialView `json:"trial"`
	}
	decodeData(t, trEnv, &trView)
	if trView.ID != trial.ID || trView.Trial.ID != trial.ID || trView.Trial.Case != trial.Case || trView.Trial.Status != trial.Status || !reflect.DeepEqual(trView.Trial.Findings, trial.Findings) {
		t.Fatalf("show trial %s = %+v, want %+v", trial.ID, trView, trial)
	}

	firstFinding := trial.Findings[0]
	fnEnv, fnRes := s.runJSON("show", firstFinding.ID)
	if fnRes.exit != 0 || !fnEnv.OK {
		t.Fatalf("show finding %s: exit %d\n%s", firstFinding.ID, fnRes.exit, fnRes.stdout)
	}
	var fnSingle struct {
		ID      string           `json:"id"`
		Finding wave1FindingView `json:"finding"`
	}
	decodeData(t, fnEnv, &fnSingle)
	if fnSingle.ID != firstFinding.ID || fnSingle.Finding.ID != firstFinding.ID || fnSingle.Finding.Category != firstFinding.Category || fnSingle.Finding.Outcome != firstFinding.Outcome {
		t.Fatalf("show finding %s = %+v, want %+v", firstFinding.ID, fnSingle, firstFinding)
	}
}

func assertSingleTrialSchema(t *testing.T, path string, multi, single any) {
	t.Helper()
	switch before := multi.(type) {
	case map[string]any:
		after, ok := single.(map[string]any)
		if !ok || len(before) != len(after) {
			t.Fatalf("%s: statistics object changed shape", path)
		}
		if _, reliability := before["passRate"]; reliability {
			for _, key := range []string{"k", "passAll", "passAny"} {
				if _, present := after[key]; !present {
					t.Fatalf("%s.%s absent", path, key)
				}
			}
		}
		for key, value := range before {
			got, present := after[key]
			if !present {
				t.Fatalf("%s.%s absent", path, key)
			}
			switch key {
			case "case", "tag", "suite":
				if name, ok := value.(string); ok && got != name {
					t.Fatalf("%s.%s = %v, want %s", path, key, got, name)
				}
			case "k", "passAll", "passAny", "consistency", "baselineStability":
				if got != nil || key != "k" && after[key+"Reason"] != "needs at least 2 trials per case" {
					t.Errorf("%s.%s = %v, reason %v", path, key, got, after[key+"Reason"])
				}
			}
			assertSingleTrialSchema(t, path+"."+key, value, got)
		}
	case []any:
		after, ok := single.([]any)
		if !ok || len(before) != len(after) {
			t.Fatalf("%s: statistics array changed shape", path)
		}
		for i := range before {
			assertSingleTrialSchema(t, fmt.Sprintf("%s[%d]", path, i), before[i], after[i])
		}
	}
}

func assertWave1SingleTrial(t *testing.T, show3, show1, compare3, compare1 envelope) wave1CompareView {
	t.Helper()
	type entry struct {
		Case       string         `json:"case"`
		Suite      string         `json:"suite"`
		Statistics map[string]any `json:"statistics"`
	}
	type view struct {
		Statistics map[string]any `json:"statistics"`
		Cases      []entry        `json:"cases"`
		Suites     []entry        `json:"suites"`
	}
	for _, pair := range []struct {
		label         string
		multi, single envelope
	}{{"show", show3, show1}, {"compare", compare3, compare1}} {
		var multi, single view
		decodeData(t, pair.multi, &multi)
		decodeData(t, pair.single, &single)
		if len(multi.Statistics) == 0 || len(multi.Suites) != len(single.Suites) || len(multi.Cases) != len(single.Cases) {
			t.Fatalf("%s: missing statistics, cases or suites", pair.label)
		}
		assertSingleTrialSchema(t, pair.label+".statistics", multi.Statistics, single.Statistics)
		before, after := slices.Concat(multi.Suites, multi.Cases), slices.Concat(single.Suites, single.Cases)
		if len(before) == 0 {
			t.Fatalf("%s: no statistics entries", pair.label)
		}
		for i, old := range before {
			if len(old.Statistics) == 0 || old.Case != after[i].Case || old.Suite != after[i].Suite {
				t.Fatalf("%s: missing or mismatched statistics entry %d", pair.label, i)
			}
			assertSingleTrialSchema(t, pair.label+"."+old.Suite+old.Case, old.Statistics, after[i].Statistics)
		}
	}
	var shown wave1EvaluationView
	decodeData(t, show1, &shown)
	assertShowSingleTrialNulls(t, "show", shown.Statistics)
	var cmp1 wave1CompareView
	decodeData(t, compare1, &cmp1)
	if cmp1.Statistics.SingleTrialNotice == nil || !strings.Contains(*cmp1.Statistics.SingleTrialNotice, "single-trial limits:") {
		t.Errorf("1-trial compare singleTrialNotice = %v", cmp1.Statistics.SingleTrialNotice)
	}
	for _, cs := range cmp1.Cases {
		s := cs.Statistics
		if s.BaselineStability != nil || s.BaselineStabilityReason == nil || *s.BaselineStabilityReason != "needs at least 2 trials per case" {
			t.Errorf("%s: expected null baseline stability with single-trial reason", cs.Case)
		}
	}
	return cmp1
}

func assertShowSingleTrialNulls(t *testing.T, label string, st *evaluationStatisticsJSON) {
	t.Helper()
	const needTwo = "needs at least 2 trials per case"
	if st == nil || st.SingleTrialNotice == nil || !strings.Contains(*st.SingleTrialNotice, "single-trial limits:") {
		t.Fatalf("%s single-trial statistics/notice = %+v", label, st)
	}
	if st.Suite.K != nil {
		t.Errorf("%s suite.k = %v, want nil", label, *st.Suite.K)
	}
	assertNilWithReason(t, label+" suite.passAll", st.Suite.PassAll, st.Suite.PassAllReason, needTwo)
	assertNilWithReason(t, label+" suite.passAny", st.Suite.PassAny, st.Suite.PassAnyReason, needTwo)
	assertNilWithReason(t, label+" suite.consistency", st.Suite.Consistency, st.Suite.ConsistencyReason, needTwo)
	for _, cs := range st.Cases {
		if cs.K != nil {
			t.Errorf("%s %s k = %v, want nil", label, cs.Case, *cs.K)
		}
		assertNilWithReason(t, label+" "+cs.Case+" passAll", cs.PassAll, cs.PassAllReason, needTwo)
		assertNilWithReason(t, label+" "+cs.Case+" passAny", cs.PassAny, cs.PassAnyReason, needTwo)
	}
}

func assertActivationMetrics(t *testing.T, label string, got *activationSummary, tp, fn, tn, fp, inc int, wantP, wantR, wantF1, wantFTR *float64) {
	t.Helper()
	if got == nil {
		t.Fatalf("%s activation = nil", label)
	}
	if got.TruePositives != tp || got.FalseNegatives != fn || got.TrueNegatives != tn || got.FalsePositives != fp || got.Inconclusive != inc {
		t.Errorf("%s counts = (TP=%d FN=%d TN=%d FP=%d inc=%d), want (%d,%d,%d,%d,%d)",
			label, got.TruePositives, got.FalseNegatives, got.TrueNegatives, got.FalsePositives, got.Inconclusive, tp, fn, tn, fp, inc)
	}
	checkOpt := func(name string, actual, want *float64) {
		t.Helper()
		if want == nil {
			if actual != nil {
				t.Errorf("%s.%s = %v, want nil", label, name, *actual)
			}
			return
		}
		assertNear(t, label+"."+name, actual, *want, 1e-6)
	}
	checkOpt("precision", got.Precision, wantP)
	checkOpt("recall", got.Recall, wantR)
	checkOpt("f1", got.F1, wantF1)
	checkOpt("falseTriggerRate", got.FalseTriggerRate, wantFTR)
}

func assertUncheckedActivation(t *testing.T, s *sandbox, change string, base, cand wave1EvaluationView) {
	t.Helper()
	for _, ev := range []wave1EvaluationView{base, cand} {
		env, res := s.runJSON("show", ev.ID)
		if res.exit != 0 || !env.OK {
			t.Fatalf("show unchecked %s: %s", ev.ID, res.stdout)
		}
		var shown wave1EvaluationView
		decodeData(t, env, &shown)
		if shown.ID != ev.ID || !reflect.DeepEqual(shown.Activation, ev.Activation) || !reflect.DeepEqual(shown.Trials, ev.Trials) {
			t.Fatalf("unchecked show disagreed with run for %s: %+v", ev.ID, shown.Activation)
		}
		inc := 0
		for _, tr := range shown.Trials {
			for _, f := range tr.Findings {
				if f.Check != "skill-load" && f.Check != "no-skill" {
					continue
				}
				polarity := "positive"
				if f.Check == "no-skill" {
					polarity = "negative"
				}
				if f.Category != "activation" || f.Activation == nil || *f.Activation != polarity {
					t.Fatalf("unchecked %s: wrong activation category: %+v", tr.ID, f)
				}
				if f.Outcome == "inconclusive" {
					inc++
				}
			}
		}
		if inc != ev.Activation.Inconclusive {
			t.Errorf("unchecked %s: %d inconclusive activation findings, want %d", ev.ID, inc, ev.Activation.Inconclusive)
		}
		if base.ID == cand.ID {
			break
		}
	}
	env, res := s.runJSON("compare", base.ID, cand.ID, "--change", change)
	if res.exit != 0 || !env.OK {
		t.Fatalf("compare unchecked: %s", res.stdout)
	}
	var cmp wave1CompareView
	decodeData(t, env, &cmp)
	a := cmp.Statistics.Activation
	if a == nil || !reflect.DeepEqual(a.Baseline, base.Activation) || !reflect.DeepEqual(a.Candidate, cand.Activation) {
		t.Fatalf("unchecked compare disagreed with run: %+v", a)
	}
}

func assertCappedFindings(t *testing.T, batch wave1BatchView, want map[string]string) {
	t.Helper()
	if len(batch.Evaluations) != 1 || len(batch.Evaluations[0].Trials) != 1 {
		t.Fatalf("expected one capped trial: %+v", batch.Counts)
	}
	trial := batch.Evaluations[0].Trials[0]
	if trial.Status != "incomplete" || !strings.Contains(trial.Problem, "turn limit") {
		t.Fatalf("expected incomplete trial naming turn limit: %+v", trial)
	}
	got := map[string]string{}
	for _, f := range trial.Findings {
		got[f.Check] = f.Outcome
	}
	if len(trial.Findings) != len(want) || !reflect.DeepEqual(got, want) {
		t.Errorf("%s findings = %+v, want %v", trial.Case, trial.Findings, want)
	}
}

func assertWave1Trials(t *testing.T, pv wave1PreviewData, ran wave1BatchView, targets, cases []string) {
	t.Helper()
	want := map[string]int{}
	for _, target := range targets {
		for _, cs := range cases {
			want[target+"|"+cs] = 3
		}
	}
	planned := map[string]int{}
	for _, p := range pv.Pairings {
		planned[p.Target+"|"+p.Case] = p.Trials
	}
	if len(pv.Pairings) != len(want) || !reflect.DeepEqual(planned, want) {
		t.Fatalf("preview pairings = %+v, want %v", pv.Pairings, want)
	}
	completed := map[string][]int{}
	ids := map[string]bool{}
	for _, ev := range ran.Evaluations {
		for _, tr := range ev.Trials {
			if tr.Status != "completed" || tr.ID == "" || ids[tr.ID] || len(tr.Findings) != 2 {
				t.Fatalf("missing, duplicate or incomplete trial: %+v", tr)
			}
			ids[tr.ID] = true
			key := ev.Target + "|" + tr.Case
			completed[key] = append(completed[key], tr.Trial)
			for _, f := range tr.Findings {
				if f.ID == "" || ids[f.ID] || f.Outcome != "passed" && f.Outcome != "failed" {
					t.Fatalf("missing, duplicate or undecided finding: %+v", f)
				}
				ids[f.ID] = true
			}
		}
	}
	if len(completed) != len(want) || len(ran.Evaluations) != len(targets) {
		t.Fatalf("unexpected case/target matrix: %v", completed)
	}
	for key := range want {
		slices.Sort(completed[key])
		if !slices.Equal(completed[key], []int{1, 2, 3}) {
			t.Fatalf("%s completed trials = %v, want 1,2,3", key, completed[key])
		}
	}
}

func assertWave1FindingIDs(t *testing.T, s *sandbox, batch, change string, base, cand wave1EvaluationView, cmp wave1CompareView, categories, changes map[string]string) {
	t.Helper()
	if cmp.Baseline.EvaluationID != base.ID || cmp.Candidate.EvaluationID != cand.ID || cmp.Change != change {
		t.Fatalf("wrong comparison: %s %+v -> %+v", cmp.Change, cmp.Baseline, cmp.Candidate)
	}
	var changedIDs []string
	index := func(ev wave1EvaluationView) map[string][]string {
		ids := map[string][]string{}
		for _, tr := range ev.Trials {
			if tr.Findings[0].Check == tr.Findings[1].Check {
				t.Fatalf("duplicate check on %s", tr.ID)
			}
			for _, f := range tr.Findings {
				key := tr.Case + "|" + f.Check
				if cat, ok := categories[key]; !ok || cat != f.Category {
					t.Fatalf("%s unexpected finding: %+v", key, f)
				}
				ids[key] = append(ids[key], f.ID)
				if changes[key] != "" {
					changedIDs = append(changedIDs, f.ID)
				}
			}
		}
		return ids
	}
	left, right := index(base), index(cand)
	checkIDs := func(key string, baseline, candidate []string) {
		t.Helper()
		for _, side := range []struct{ got, want []string }{{baseline, left[key]}, {candidate, right[key]}} {
			slices.Sort(side.got)
			slices.Sort(side.want)
			if len(side.want) != 3 || !slices.Equal(side.got, side.want) {
				t.Errorf("%s finding IDs = %v, want %v", key, side.got, side.want)
			}
		}
	}
	seen := map[string]bool{}
	for _, cs := range cmp.Cases {
		for _, ch := range cs.Checks {
			key := cs.Case + "|" + ch.Check
			status := changes[key]
			if status == "" {
				status = "unchanged"
			}
			if seen[key] || ch.Status != status || ch.Category != categories[key] {
				t.Fatalf("unexpected or duplicate comparison %s: %+v, want %s", key, ch, status)
			}
			seen[key] = true
			checkIDs(key, ch.Baseline.FindingIDs, ch.Candidate.FindingIDs)
		}
	}
	if len(seen) != len(categories) {
		t.Fatalf("compared checks = %v, want %v", seen, categories)
	}
	diffs := map[string]string{}
	for status, entries := range map[string][]wave1CompareDiff{"gain": cmp.Gains, "regression": cmp.Regressions} {
		for _, d := range entries {
			key := d.Case + "|" + d.Check
			if diffs[key] != "" || d.Category != categories[key] {
				t.Fatalf("unexpected or duplicate %s: %+v", status, d)
			}
			diffs[key] = status
			checkIDs(key, d.Baseline.FindingIDs, d.Candidate.FindingIDs)
		}
	}
	if !reflect.DeepEqual(diffs, changes) {
		t.Errorf("comparison differences = %v, want %v", diffs, changes)
	}
	env, res := s.runJSON("show", batch, "--change", change)
	if res.exit != 0 || !env.OK {
		t.Fatalf("show --change %s: exit %d\n%s", change, res.exit, res.stdout)
	}
	var shown struct {
		Findings []wave1FindingView `json:"findings"`
	}
	decodeData(t, env, &shown)
	var got []string
	for _, f := range shown.Findings {
		got = append(got, f.ID)
	}
	slices.Sort(got)
	slices.Sort(changedIDs)
	if !slices.Equal(got, changedIDs) {
		t.Errorf("show --change %s IDs = %v, want %v", change, got, changedIDs)
	}
}

func evalByTarget(t *testing.T, b wave1BatchView) map[string]wave1EvaluationView {
	t.Helper()
	out := map[string]wave1EvaluationView{}
	for _, ev := range b.Evaluations {
		if _, ok := out[ev.Target]; ok || ev.ID == "" {
			t.Fatalf("duplicate target or missing evaluation ID: %q, %q", ev.Target, ev.ID)
		}
		out[ev.Target] = ev
	}
	return out
}

func TestClaudeCodeEnforcesPluginEvalsMaxTurns(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	binDir := filepath.Join(s.dir, "fakebin")
	s.writeFile("fakebin/claude", `#!/bin/sh
case "$1" in
--version) echo "2.1.352 (Claude Code)"; exit 0 ;;
auth) echo '{"loggedIn":true,"authMethod":"claude.ai","subscriptionType":"pro","apiProvider":"firstParty"}'; exit 0 ;;
*) exit 2 ;;
esac
`, 0o700)
	s.writeFile("fakebin/pi", `#!/bin/sh
case "$1" in
--version) echo "1.10.0"; exit 0 ;;
--list-models) printf 'provider model context max-out thinking images\nopenai replay-model-1 128000 16384 yes no\n'; exit 0 ;;
auth) echo '{"status":"ready","provider":"openai","authType":"api_key"}'; exit 0 ;;
*) exit 2 ;;
esac
`, 0o700)
	s.env["PATH"] = binDir + ":/usr/bin:/bin"
	s.writeHome(".claude/.credentials.json", `{}`)
	s.writeHome(".pi/agent/auth.json", `{"openai":{"type":"api_key","key":"invented"}}`)

	s.writeFile("pe/case.yaml", `schema_version: "1.1"
name: release-check
runs: 3
plugins: []
execution:
  prompt: Confirm the release status.
  max_turns: 4
graders:
  - name: status-word
    type: regex
    pattern: Port Amsel
`, 0o600)

	ccPlan := s.writePlan("plan-cc.json", `{
  "version": 1,
  "suites": {"pe": {"format": "plugin-evals", "file": "pe/case.yaml"}},
  "targets": {"claude": {"adapter": "claude-code", "model": "claude-veloria-1"}}
}`)
	env, res := s.runJSON("preview", ccPlan)
	if res.exit != 0 || !env.OK {
		t.Fatalf("claude-code preview: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
	}
	var pv wave1PreviewData
	decodeData(t, env, &pv)
	if len(pv.Blockers) != 0 {
		t.Fatalf("claude-code preview blockers = %+v, want none", pv.Blockers)
	}

	rejectPlan := s.writePlan("plan-cc-turnlimit.json", `{
  "version": 1,
  "suites": {"pe": {"format": "plugin-evals", "file": "pe/case.yaml"}},
  "targets": {"claude": {"adapter": "claude-code", "model": "claude-veloria-1", "turnLimit": "use-time-limit"}}
}`)
	badEnv, badRes := s.runJSON("preview", rejectPlan)
	expectError(t, badEnv, badRes, 2, "plan_invalid")
	if !strings.Contains(badEnv.Error.Message, "turnLimit") || !strings.Contains(badEnv.Error.Message, "enforces turn limits") {
		t.Errorf("turnLimit rejection message = %q", badEnv.Error.Message)
	}

	piPlan := s.writePlan("plan-pi.json", `{
  "version": 1,
  "suites": {"pe": {"format": "plugin-evals", "file": "pe/case.yaml"}},
  "targets": {"pi": {"adapter": "pi", "model": "openai/replay-model-1"}}
}`)
	piEnv, piRes := s.runJSON("preview", piPlan)
	if piRes.exit != 0 || !piEnv.OK {
		t.Fatalf("pi preview: exit %d\n%s%s", piRes.exit, piRes.stdout, piRes.stderr)
	}
	pv.Blockers = nil
	decodeData(t, piEnv, &pv)
	if len(pv.Blockers) != 1 || pv.Blockers[0].Field != "max_turns" || pv.Blockers[0].Target != "pi" {
		t.Fatalf("pi control blockers = %+v, want max_turns blocker", pv.Blockers)
	}

	descOut := s.run("adapter-exec", "claude-code", "describe")
	if descOut.exit != 0 {
		t.Fatalf("claude-code describe: exit=%d stderr=%q", descOut.exit, descOut.stderr)
	}
	var ccDesc struct {
		Adapter struct {
			Version string `json:"version"`
		} `json:"adapter"`
	}
	if err := json.Unmarshal([]byte(descOut.stdout), &ccDesc); err != nil {
		t.Fatalf("decode claude-code describe: %v", err)
	}
	if ccDesc.Adapter.Version != "0.1.4" {
		t.Fatalf("claude-code adapter version = %q, want 0.1.4", ccDesc.Adapter.Version)
	}

	for _, isErr := range []bool{false, true} {
		rawFile := s.writeFile("raw/max-turns-"+strconv.FormatBool(isErr)+".jsonl", strings.Join([]string{
			`{"type":"system","subtype":"init","tools":["Read"],"skills":[],"permissionMode":"dontAsk","invokedSkills":[]}`,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"m1","model":"claude-veloria-1","content":[{"type":"text","text":"Partial answer"}]}}`,
			`{"type":"result","subtype":"error_max_turns","is_error":` + strconv.FormatBool(isErr) + `,"result":"Partial answer"}`,
		}, "\n")+"\n", 0o600)
		trEnv := s.runWithStdin(`{"contract":1,"harnessVersion":"2.1.352","harnessOutput":`+strconv.Quote(rawFile)+`}`, "adapter-exec", "claude-code", "translate")
		tr := parseTranslatedTools(t, trEnv)
		if tr.out.exit != 0 || tr.end == nil || tr.end.Status != "stopped" || !tr.end.Captured || len(tr.blindSpots) != 0 || !strings.Contains(tr.end.Reason, "turn limit") {
			t.Fatalf("error_max_turns (is_error=%t) translate: exit=%d end=%+v stdout=%s", isErr, tr.out.exit, tr.end, tr.out.stdout)
		}
		for _, msg := range tr.messages {
			if msg.Final {
				t.Errorf("error_max_turns (is_error=%t) emitted final message %+v", isErr, msg)
			}
		}
	}

	for _, between := range [][]string{nil, {`{"type":"assistant","message":{"model":"claude-veloria-1","content":[{"type":"text","text":"Final"}]}}`}} {
		lines := []string{`{"type":"result","subtype":"error_max_turns","is_error":false,"result":"Partial"}`}
		lines = append(lines, between...)
		lines = append(lines, `{"type":"result","subtype":"success","is_error":false,"result":"Final"}`)
		tr := translateClaudeTools(t, lines...)
		if tr.out.exit != 0 || tr.end == nil || tr.end.Status != "failed" || tr.end.Captured {
			t.Fatalf("contradictory results restored coverage: %s", tr.out.stdout)
		}
		for _, msg := range tr.messages {
			if msg.Final {
				t.Errorf("contradictory results emitted final message %+v", msg)
			}
		}
	}

	nullSubtype := translateClaudeTools(t,
		`{"type":"system","subtype":"init","tools":["Read"],"skills":[],"permissionMode":"dontAsk","invokedSkills":[]}`,
		`{"type":"result","subtype":null,"is_error":false,"result":"Port Amsel"}`,
	)
	if nullSubtype.out.exit != 0 || nullSubtype.end == nil || nullSubtype.end.Status != "failed" || nullSubtype.end.Captured || !strings.Contains(nullSubtype.end.Reason, "subtype") {
		t.Fatalf("null result subtype must fail strictly: exit=%d end=%+v", nullSubtype.out.exit, nullSubtype.end)
	}

	trOK := translateClaudeTools(t,
		`{"type":"system","subtype":"init","tools":["Read"],"skills":[],"permissionMode":"dontAsk","invokedSkills":[]}`,
		`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"m1","model":"claude-veloria-1","content":[{"type":"text","text":"Port Amsel"}]}}`,
		`{"type":"result","subtype":"success","is_error":false,"result":"Port Amsel"}`,
	)
	if trOK.out.exit != 0 || trOK.end == nil || trOK.end.Status != "completed" {
		t.Fatalf("success control translate: exit=%d end=%+v", trOK.out.exit, trOK.end)
	}

	work := filepath.Join(s.dir, "exec-work")
	homeDir := filepath.Join(s.dir, "exec-home")
	outFile := s.writeFile("exec-out.jsonl", "", 0o600)
	argsLog := filepath.Join(s.dir, "exec-args.log")
	s.writeFile("fakebin/claude", `#!/bin/sh
case "$1" in
--version) echo "2.1.352 (Claude Code)"; exit 0 ;;
-p)
  printf '%s\n' "$*" >> `+strconv.Quote(argsLog)+`
  cat >/dev/null
  echo '{"type":"system","subtype":"init","tools":["Read"],"skills":[],"permissionMode":"dontAsk","invokedSkills":[]}'
  echo '{"type":"assistant","parent_tool_use_id":null,"message":{"id":"m1","model":"claude-veloria-1","content":[{"type":"text","text":"Port Amsel"}]}}'
  echo '{"type":"result","subtype":"success","is_error":false,"result":"Port Amsel"}'
  exit 0 ;;
*) exit 2 ;;
esac
`, 0o700)
	s.writeFile("exec-work/keep", "ok", 0o600)
	s.writeFile("exec-home/.claude/keep", "ok", 0o600)

	runReq := func(maxTurns *int, extrasDir string) string {
		req := map[string]any{
			"contract": 1, "batch": "b-1", "case": "pe:release-check", "trial": 1, "attempt": 1,
			"prompt": "Go.", "model": "claude-veloria-1", "tools": []string{},
			"workspace": work, "home": homeDir, "harnessOutput": outFile,
		}
		if maxTurns != nil {
			req["builtIn"] = map[string]any{"maxTurns": *maxTurns, "extrasDir": extrasDir}
		}
		b, err := json.Marshal(req)
		if err != nil {
			t.Fatal(err)
		}
		return string(b) + "\n"
	}
	four := 4
	runWithTurns := s.runWithStdin(runReq(&four, ""), "adapter-exec", "claude-code", "run")
	if runWithTurns.exit != 0 {
		t.Fatalf("adapter-exec claude-code run with maxTurns=4: exit=%d stderr=%q stdout=%s", runWithTurns.exit, runWithTurns.stderr, runWithTurns.stdout)
	}
	runWithoutTurns := s.runWithStdin(runReq(nil, ""), "adapter-exec", "claude-code", "run")
	if runWithoutTurns.exit != 0 {
		t.Fatalf("adapter-exec claude-code run without maxTurns: exit=%d stderr=%q stdout=%s", runWithoutTurns.exit, runWithoutTurns.stderr, runWithoutTurns.stdout)
	}
	logged := readTrimmed(t, argsLog)
	lines := strings.Split(logged, "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], "--max-turns 4") || strings.Contains(lines[1], "--max-turns") {
		t.Fatalf("claude args log = %q, want first with --max-turns 4 and second without", logged)
	}

	for _, bad := range []int{0, 201} {
		v := bad
		resBad := s.runWithStdin(runReq(&v, ""), "adapter-exec", "claude-code", "run")
		if resBad.exit != 2 || !strings.Contains(resBad.stderr, "builtIn.maxTurns") {
			t.Errorf("maxTurns=%d exit=%d stderr=%q, want exit 2 naming builtIn.maxTurns", bad, resBad.exit, resBad.stderr)
		}
	}
	nullMaxTurnsReq := `{"contract":1,"batch":"b-1","case":"pe:release-check","trial":1,"attempt":1,"prompt":"Go.","model":"claude-veloria-1","tools":[],"workspace":` + strconv.Quote(work) + `,"home":` + strconv.Quote(homeDir) + `,"harnessOutput":` + strconv.Quote(outFile) + `,"builtIn":{"maxTurns":null}}` + "\n"
	nullMaxTurnsRes := s.runWithStdin(nullMaxTurnsReq, "adapter-exec", "claude-code", "run")
	if nullMaxTurnsRes.exit != 2 || !strings.Contains(nullMaxTurnsRes.stderr, "builtIn.maxTurns") {
		t.Errorf("maxTurns=null exit=%d stderr=%q, want exit 2 naming builtIn.maxTurns", nullMaxTurnsRes.exit, nullMaxTurnsRes.stderr)
	}
	for _, tc := range []struct{ adapter, model string }{
		{"pi", "openai/replay-model-1"},
		{"codex-cli", "gpt-5.4"},
	} {
		reqBody, _ := json.Marshal(map[string]any{
			"contract": 1, "batch": "b-1", "case": "pe:release-check", "trial": 1, "attempt": 1,
			"prompt": "Go.", "model": tc.model, "tools": []string{},
			"workspace": work, "home": homeDir, "harnessOutput": outFile,
			"builtIn": map[string]any{"maxTurns": 4},
		})
		badRes := s.runWithStdin(string(reqBody)+"\n", "adapter-exec", tc.adapter, "run")
		if badRes.exit != 2 || !strings.Contains(badRes.stderr, "builtIn.maxTurns") {
			t.Errorf("%s with builtIn.maxTurns exit=%d stderr=%q, want exit 2 naming builtIn.maxTurns", tc.adapter, badRes.exit, badRes.stderr)
		}
	}

	for _, tc := range []struct {
		exitCode   int
		wantStatus string
		wantReason string
	}{
		{0, "stopped", "turn limit"},
		{1, "stopped", "turn limit"},
		{2, "failed", "after reaching its turn limit"},
		{137, "failed", "after reaching its turn limit"},
	} {
		s.writeFile("fakebin/claude", `#!/bin/sh
case "$1" in
--version) echo "2.1.352 (Claude Code)"; exit 0 ;;
-p)
  cat >/dev/null
  echo '{"type":"system","subtype":"init","tools":["Read"],"skills":[],"permissionMode":"dontAsk","invokedSkills":[]}'
  echo '{"type":"assistant","parent_tool_use_id":null,"message":{"id":"m1","model":"claude-veloria-1","content":[{"type":"text","text":"Partial"}]}}'
  echo '{"type":"result","subtype":"error_max_turns","is_error":true,"errors":["Reached maximum number of turns (1)"]}'
  exit `+strconv.Itoa(tc.exitCode)+` ;;
*) exit 2 ;;
esac
`, 0o700)
		one := 1
		extras := t.TempDir()
		outRes := s.runWithStdin(runReq(&one, extras), "adapter-exec", "claude-code", "run")
		tr := parseTranslatedTools(t, outRes)
		if tr.out.exit != 0 || tr.end == nil || tr.end.Status != tc.wantStatus || !tr.end.Captured || !strings.Contains(tr.end.Reason, tc.wantReason) {
			t.Fatalf("error_max_turns exit=%d: adapter exit=%d end=%+v, want status=%q containing %q", tc.exitCode, tr.out.exit, tr.end, tc.wantStatus, tc.wantReason)
		}
		req := `{"contract":1,"harnessVersion":"2.1.352","harnessOutput":` + strconv.Quote(outFile) + `,"extras":[` + strconv.Quote(filepath.Join(extras, "claude-exit.json")) + `]}`
		offline := newSandbox(t)
		offline.env["PATH"] = ""
		rebuilt := parseTranslatedTools(t, offline.runWithStdin(req, "adapter-exec", "claude-code", "translate"))
		if rebuilt.out.exit != 0 || !reflect.DeepEqual(rebuilt.end, tr.end) || !reflect.DeepEqual(rebuilt.messages, tr.messages) {
			t.Fatalf("exit %d: run=%s translate=%s stderr=%s", tc.exitCode, tr.out.stdout, rebuilt.out.stdout, rebuilt.out.stderr)
		}
	}
	for _, invalid := range []string{`{}`, `{"exitCode":null}`, `{"exitCode":256}`, `{"exitCode":2,"exitCode":1}`, `{"exitCode":1,"extra":false}`} {
		path := s.writeFile("invalid/claude-exit.json", invalid, 0o600)
		req := `{"contract":1,"harnessVersion":"2.1.352","harnessOutput":` + strconv.Quote(outFile) + `,"extras":[` + strconv.Quote(path) + `]}`
		if got := s.runWithStdin(req, "adapter-exec", "claude-code", "translate"); got.exit != 2 || got.stdout != "" {
			t.Errorf("invalid exit evidence %s: exit=%d stdout=%s", invalid, got.exit, got.stdout)
		}
	}
}

func TestWave1EndToEndOfflineWorkflowAndControls(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	writeWave1SkillAndSuites(s, true, false)

	costBase := floatPtr(0.01)
	costCand := floatPtr(0.03)
	estFalse := boolPtr(false)
	estTrue := boolPtr(true)

	fixtureRuns := []map[string]any{
		{"when": map[string]any{"model": "replay-model-1", "case": "native:1"}, "events": rawEvents(wave1ToolEvents("replay-model-1", "Port Amsel", true, false, 100, 20, costBase, estFalse)), "harnessOutput": "ok\n"},
		{"when": map[string]any{"model": "replay-model-1", "case": "native:2"}, "events": rawEvents(wave1ToolEvents("replay-model-1", "River Orin", true, false, 100, 20, costBase, estFalse)), "harnessOutput": "ok\n"},
		{"when": map[string]any{"model": "replay-model-1", "case": "native:3", "trial": 1}, "events": rawEvents(wave1ToolEvents("replay-model-1", "Bay Mire", true, false, 100, 20, costBase, estFalse)), "harnessOutput": "ok\n"},
		{"when": map[string]any{"model": "replay-model-1", "case": "native:3", "trial": 2}, "events": rawEvents(wave1ToolEvents("replay-model-1", "Bay Mire", true, false, 100, 20, costBase, estFalse)), "harnessOutput": "ok\n"},
		{"when": map[string]any{"model": "replay-model-1", "case": "native:3", "trial": 3}, "events": rawEvents(wave1ToolEvents("replay-model-1", "Wrong", false, false, 100, 20, costBase, estFalse)), "harnessOutput": "ok\n"},
		{"when": map[string]any{"model": "replay-model-1", "case": "imported:release-check"}, "events": rawEvents(wave1ToolEvents("replay-model-1", "Relay Ready", false, true, 100, 20, costBase, estFalse)), "harnessOutput": "ok\n"},

		{"when": map[string]any{"model": "replay-model-2", "case": "native:1", "trial": 1}, "events": rawEvents(wave1ToolEvents("replay-model-2", "Port Amsel", true, false, 150, 40, costCand, estTrue)), "harnessOutput": "ok\n"},
		{"when": map[string]any{"model": "replay-model-2", "case": "native:1", "trial": 2}, "events": rawEvents(wave1ToolEvents("replay-model-2", "Port Amsel", false, false, 150, 40, costCand, estTrue)), "harnessOutput": "ok\n"},
		{"when": map[string]any{"model": "replay-model-2", "case": "native:1", "trial": 3}, "events": rawEvents(wave1ToolEvents("replay-model-2", "Port Amsel", false, false, 150, 40, costCand, estTrue)), "harnessOutput": "ok\n"},
		{"when": map[string]any{"model": "replay-model-2", "case": "native:2", "trial": 1}, "events": rawEvents(wave1ToolEvents("replay-model-2", "River Orin", false, false, 150, 40, costCand, estTrue)), "harnessOutput": "ok\n"},
		{"when": map[string]any{"model": "replay-model-2", "case": "native:2", "trial": 2}, "events": rawEvents(wave1ToolEvents("replay-model-2", "River Orin", false, false, 150, 40, costCand, estTrue)), "harnessOutput": "ok\n"},
		{"when": map[string]any{"model": "replay-model-2", "case": "native:2", "trial": 3}, "events": rawEvents(wave1ToolEvents("replay-model-2", "River Orin", true, false, 150, 40, costCand, estTrue)), "harnessOutput": "ok\n"},
		{"when": map[string]any{"model": "replay-model-2", "case": "native:3"}, "events": rawEvents(wave1ToolEvents("replay-model-2", "Bay Mire", true, false, 150, 40, costCand, estTrue)), "harnessOutput": "ok\n"},
		{"when": map[string]any{"model": "replay-model-2", "case": "imported:release-check"}, "events": rawEvents(wave1ToolEvents("replay-model-2", "Relay Ready", false, true, 150, 40, costCand, estTrue)), "harnessOutput": "ok\n"},
	}

	replay := s.newCheckedAdapter("replay", fullCapabilitiesDescribe("7.2.0"), fixtureRuns, nil)

	writePlanWithTrials := func(name, adapterName string, trials int) string {
		return s.writePlan(name, `{
  "version": 1,
  "suites": {
    "native": {"format": "evalspan", "file": "evals/native.json"},
    "imported": {"format": "plugin-evals", "file": "evals/imported"}
  },
  "trials": `+strconv.Itoa(trials)+`,
  "defaults": {
    "skills": {
      "retry-guide": {
        "path": "skills/retry-guide",
        "files": ["references/rules.md"]
      }
    }
  },
  "targets": {
    "base": {"adapter": "`+adapterName+`", "model": "replay-model-1", "turnLimit": "use-time-limit"},
    "cand": {"adapter": "`+adapterName+`", "model": "replay-model-2", "turnLimit": "use-time-limit"}
  },
  "comparisons": [
    {"baseline": "base", "candidate": "cand", "change": "model"}
  ]
}`)
	}

	plan3 := writePlanWithTrials("plan-3.json", "replay", 3)

	pvEnv, pvRes := s.runJSON("preview", plan3)
	if pvRes.exit != 0 || !pvEnv.OK {
		t.Fatalf("preview: exit %d\n%s%s", pvRes.exit, pvRes.stdout, pvRes.stderr)
	}
	var pv wave1PreviewData
	decodeData(t, pvEnv, &pv)
	if len(pv.Blockers) != 0 || pv.Launches.Trials != 24 || pv.Launches.Total != 24 || len(pv.Pairings) != 8 || len(pv.Comparisons) != 1 {
		t.Fatalf("preview summary = %+v", pv)
	}
	assertPreviewStagedSkill(t, pv)
	previewCats := map[string]string{}
	for _, cs := range pv.Cases {
		for _, ch := range cs.Checks {
			previewCats[cs.Case+"|"+ch.Name] = ch.Category
		}
	}
	wantCats := map[string]string{
		"native:1|skill-load":                 "activation",
		"native:1|capital":                    "correctness",
		"native:2|no-skill":                   "activation",
		"native:2|river":                      "correctness",
		"native:3|skill-load":                 "activation",
		"native:3|harbor":                     "correctness",
		"imported:release-check|release-word": "correctness",
		"imported:release-check|tool-read":    "adherence",
	}
	if !reflect.DeepEqual(previewCats, wantCats) {
		t.Fatalf("preview categories = %v, want %v", previewCats, wantCats)
	}

	runRes := s.runAnswering("y\n", "--json", "1", "run", plan3)
	if runRes.exit != 1 {
		t.Fatalf("run exit = %d, want 1\n%s%s", runRes.exit, runRes.stdout, runRes.stderr)
	}
	runEnv := parseEnvelope(t, runRes.commandOutput)
	var ran wave1BatchView
	decodeData(t, runEnv, &ran)
	if !strings.Contains(runRes.stderr, ran.Batch) {
		t.Errorf("run stderr %q did not name batch %s", runRes.stderr, ran.Batch)
	}
	if ran.ExitCode != runRes.exit || ran.Outcome != "failed" || ran.Counts["plannedTrials"] != pv.Launches.Trials || ran.Counts["completedTrials"] != 24 || ran.Counts["passed"] != 40 || ran.Counts["failed"] != 8 || ran.Counts["inconclusive"] != 0 {
		t.Fatalf("run summary mismatch: exit=%d outcome=%q counts=%v", ran.ExitCode, ran.Outcome, ran.Counts)
	}
	if ran.Activation != nil {
		t.Errorf("multi-target batch activation = %+v, want nil", ran.Activation)
	}
	if len(ran.Comparisons) != 1 || ran.Comparisons[0].Counts.Regressions != 1 || ran.Comparisons[0].Counts.Gains != 3 || ran.Comparisons[0].Counts.ExcludedPairs != 0 {
		t.Fatalf("run comparisons = %+v", ran.Comparisons)
	}

	evals := evalByTarget(t, ran)
	baseEv := evals["base"]
	candEv := evals["cand"]
	if baseEv.ID == "" || candEv.ID == "" {
		t.Fatalf("missing evaluation IDs: %+v", ran.Evaluations)
	}

	assertActivationMetrics(t, "run base", baseEv.Activation, 5, 1, 0, 3, 0, floatPtr(5.0/8.0), floatPtr(5.0/6.0), floatPtr(5.0/7.0), floatPtr(1.0))
	assertActivationMetrics(t, "run cand", candEv.Activation, 4, 2, 2, 1, 0, floatPtr(4.0/5.0), floatPtr(4.0/6.0), floatPtr(8.0/11.0), floatPtr(1.0/3.0))

	if len(baseEv.Suites) != 2 || baseEv.Suites[0].Suite != "imported" || baseEv.Suites[1].Suite != "native" {
		t.Fatalf("base suites = %+v, want [imported, native]", baseEv.Suites)
	}
	if baseEv.Suites[0].Activation != nil || baseEv.Suites[1].Activation == nil {
		t.Fatalf("suite activation split = imported:%+v native:%+v", baseEv.Suites[0].Activation, baseEv.Suites[1].Activation)
	}

	homeBefore := snapshotDirTree(t, s.env["EVALSPAN_HOME"])
	runsBefore := replay.runs()

	histEnv, histRes := s.runJSON("history")
	if histRes.exit != 0 || !histEnv.OK {
		t.Fatalf("history: exit %d\n%s%s", histRes.exit, histRes.stdout, histRes.stderr)
	}
	var hist historyData
	decodeData(t, histEnv, &hist)
	if len(hist.Batches) != 1 || hist.Batches[0].ID != ran.Batch || hist.Batches[0].Status != "finished" || hist.Batches[0].Outcome != ran.Outcome || hist.Batches[0].ExitCode == nil || *hist.Batches[0].ExitCode != ran.ExitCode || !reflect.DeepEqual(hist.Batches[0].Counts, ran.Counts) {
		t.Fatalf("history entry = %+v, want agreement with run %+v", hist.Batches, ran.Counts)
	}

	showBatchEnv, showBatchRes := s.runJSON("show", ran.Batch)
	if showBatchRes.exit != 0 || !showBatchEnv.OK {
		t.Fatalf("show batch: exit %d\n%s%s", showBatchRes.exit, showBatchRes.stdout, showBatchRes.stderr)
	}
	var shown wave1BatchView
	decodeData(t, showBatchEnv, &shown)
	if shown.ExitCode != ran.ExitCode || !reflect.DeepEqual(shown.Counts, ran.Counts) || !reflect.DeepEqual(shown.Categories, ran.Categories) || !reflect.DeepEqual(shown.Comparisons, ran.Comparisons) {
		t.Fatalf("show batch disagreed with run:\nshow=%+v\nrun=%+v", shown, ran)
	}
	assertWave1Trials(t, pv, ran, []string{"base", "cand"}, []string{"native:1", "native:2", "native:3", "imported:release-check"})
	if !reflect.DeepEqual(ran.Evaluations, shown.Evaluations) {
		t.Fatal("show changed the run's evaluations, trials or findings")
	}

	showBaseEnv, showBaseRes := s.runJSON("show", baseEv.ID)
	if showBaseRes.exit != 0 || !showBaseEnv.OK {
		t.Fatalf("show base eval: exit %d\n%s%s", showBaseRes.exit, showBaseRes.stdout, showBaseRes.stderr)
	}
	var showBase wave1EvaluationView
	decodeData(t, showBaseEnv, &showBase)
	if showBase.ID != baseEv.ID || !reflect.DeepEqual(showBase.Counts, baseEv.Counts) || !reflect.DeepEqual(showBase.Categories, baseEv.Categories) || !reflect.DeepEqual(showBase.Activation, baseEv.Activation) {
		t.Fatalf("show evaluation disagreed with run evaluation")
	}

	stBase := showBase.Statistics
	if stBase == nil || stBase.SingleTrialNotice != nil {
		t.Fatalf("base statistics = %+v", stBase)
	}
	assertNear(t, "base suite passRate", stBase.Suite.PassRate, 8.0/12.0, 1e-6)
	assertCI(t, "base suite passRateCI", stBase.Suite.PassRateCI, 0.385738, 0.861421, 1e-4)
	assertNear(t, "base suite passAll", stBase.Suite.PassAll, 31.0/54.0, 1e-6)
	assertNear(t, "base suite passAny", stBase.Suite.PassAny, 0.75, 1e-6)
	assertNear(t, "base suite ICC", stBase.Suite.Consistency, 0.7, 1e-6)

	assertShowTrialAndFindingMatch(t, s, baseEv.Trials[0])

	cmpEnv, cmpRes := s.runJSON("compare", baseEv.ID, candEv.ID, "--change", "model")
	if cmpRes.exit != 0 || !cmpEnv.OK {
		t.Fatalf("compare: exit %d\n%s%s", cmpRes.exit, cmpRes.stdout, cmpRes.stderr)
	}
	var cmp wave1CompareView
	decodeData(t, cmpEnv, &cmp)
	if cmp.Counts != ran.Comparisons[0].Counts {
		t.Fatalf("compare counts = %+v, run summary counts = %+v", cmp.Counts, ran.Comparisons[0].Counts)
	}
	if cmp.Statistics.SingleTrialNotice != nil {
		t.Errorf("3-trial compare singleTrialNotice = %q, want nil", *cmp.Statistics.SingleTrialNotice)
	}
	assertNear(t, "cmp base passRate", cmp.Statistics.Baseline.PassRate, 8.0/12.0, 1e-6)
	assertNear(t, "cmp cand passRate", cmp.Statistics.Candidate.PassRate, 9.0/12.0, 1e-6)
	assertCI(t, "cmp cand passRateCI", cmp.Statistics.Candidate.PassRateCI, 0.461868, 0.909080, 1e-4)
	assertNear(t, "cmp delta passRate", cmp.Statistics.Delta.PassRate, 1.0/12.0, 1e-6)
	assertNear(t, "cmp base passAll", cmp.Statistics.Baseline.PassAll, 31.0/54.0, 1e-6)
	assertNear(t, "cmp cand passAll", cmp.Statistics.Candidate.PassAll, 7.0/12.0, 1e-6)
	assertNear(t, "cmp base passAny", cmp.Statistics.Baseline.PassAny, 0.75, 1e-6)
	assertNear(t, "cmp cand passAny", cmp.Statistics.Candidate.PassAny, 1.0, 1e-6)
	assertNear(t, "cmp delta passAny", cmp.Statistics.Delta.PassAny, 0.25, 1e-6)
	assertNear(t, "cmp base ICC", cmp.Statistics.Baseline.Consistency, 0.7, 1e-6)
	assertNear(t, "cmp cand ICC", cmp.Statistics.Candidate.Consistency, 5.0/23.0, 1e-6)
	assertNear(t, "cmp delta ICC", cmp.Statistics.Delta.Consistency, 5.0/23.0-0.7, 1e-6)

	if cmp.Statistics.Activation == nil {
		t.Fatalf("compare missing activation statistics")
	}
	assertActivationMetrics(t, "cmp base", cmp.Statistics.Activation.Baseline, 5, 1, 0, 3, 0, floatPtr(5.0/8.0), floatPtr(5.0/6.0), floatPtr(5.0/7.0), floatPtr(1.0))
	assertActivationMetrics(t, "cmp cand", cmp.Statistics.Activation.Candidate, 4, 2, 2, 1, 0, floatPtr(4.0/5.0), floatPtr(4.0/6.0), floatPtr(8.0/11.0), floatPtr(1.0/3.0))
	assertNear(t, "cmp precisionDelta", cmp.Statistics.Activation.PrecisionDelta, 4.0/5.0-5.0/8.0, 1e-6)
	assertNear(t, "cmp recallDelta", cmp.Statistics.Activation.RecallDelta, 4.0/6.0-5.0/6.0, 1e-6)
	assertNear(t, "cmp f1Delta", cmp.Statistics.Activation.F1Delta, 8.0/11.0-5.0/7.0, 1e-6)
	assertNear(t, "cmp falseTriggerRateDelta", cmp.Statistics.Activation.FalseTriggerRateDelta, 1.0/3.0-1.0, 1e-6)

	wantStability := map[string]struct {
		label string
		delta float64
	}{
		"imported:release-check": {"stable", 0.0},
		"native:1":               {"stable", -2.0 / 3.0},
		"native:2":               {"stable", 2.0 / 3.0},
		"native:3":               {"flaky", 1.0 / 3.0},
	}
	assertWave1FindingIDs(t, s, ran.Batch, "model", baseEv, candEv, cmp, wantCats, map[string]string{
		"native:1|skill-load": "regression", "native:2|no-skill": "gain", "native:3|skill-load": "gain", "native:3|harbor": "gain",
	})
	for _, cs := range cmp.Cases {
		w, ok := wantStability[cs.Case]
		if !ok {
			t.Fatalf("unexpected compared case %q", cs.Case)
		}
		if cs.Statistics.BaselineStability == nil || *cs.Statistics.BaselineStability != w.label {
			t.Errorf("%s baselineStability = %v, want %q", cs.Case, cs.Statistics.BaselineStability, w.label)
		}
		assertNear(t, cs.Case+" delta.passRate", cs.Statistics.Delta.PassRate, w.delta, 1e-6)
	}

	revEnv, revRes := s.runJSON("compare", candEv.ID, baseEv.ID, "--change", "model")
	if revRes.exit != 0 || !revEnv.OK {
		t.Fatalf("reverse compare: exit %d\n%s", revRes.exit, revRes.stdout)
	}
	var revCmp wave1CompareView
	decodeData(t, revEnv, &revCmp)
	assertNear(t, "reverse delta passRate", revCmp.Statistics.Delta.PassRate, -1.0/12.0, 1e-6)
	assertNear(t, "reverse inputTokens delta", revCmp.Statistics.Usage.InputTokens.Delta, -50.0, 1e-6)

	tagEnv, tagRes := s.runJSON("compare", baseEv.ID, candEv.ID, "--change", "model", "--tag", "smoke")
	if tagRes.exit != 0 || !tagEnv.OK {
		t.Fatalf("compare --tag smoke: exit %d\n%s", tagRes.exit, tagRes.stdout)
	}
	var tagCmp wave1CompareView
	decodeData(t, tagEnv, &tagCmp)
	if tagCmp.Counts.Cases != 2 || tagCmp.Counts.Regressions != 1 || tagCmp.Counts.Gains != 0 {
		t.Fatalf("compare --tag smoke counts = %+v, want 2 cases, 1 regression, 0 gains", tagCmp.Counts)
	}

	plainShow3 := s.run("show", ran.Batch)
	plainCmp3 := s.run("compare", baseEv.ID, candEv.ID, "--change", "model")
	if plainShow3.exit != 0 || plainCmp3.exit != 0 {
		t.Fatalf("plain 3-trial show/compare failed: show=%d cmp=%d", plainShow3.exit, plainCmp3.exit)
	}
	if strings.Contains(plainShow3.stdout, "single-trial limits:") || strings.Contains(plainCmp3.stdout, "single-trial limits:") {
		t.Errorf("3-trial plain output should not print single-trial notice")
	}
	assertNoRecommendationWords(t, "plain 3-trial show", plainShow3.stdout)
	assertNoRecommendationWords(t, "plain 3-trial compare", plainCmp3.stdout)

	if replay.runs() != runsBefore {
		t.Errorf("read-only commands launched adapter: %d -> %d", runsBefore, replay.runs())
	}
	if homeAfter := snapshotDirTree(t, s.env["EVALSPAN_HOME"]); !reflect.DeepEqual(homeBefore, homeAfter) {
		t.Errorf("read-only commands modified EVALSPAN_HOME")
	}

	unchecked := s.newReplayAdapter("unchecked", nil, "", 0)
	unchecked.setFixtureRuns(fixtureRuns, nil)
	unchecked.register("unchecked")
	uncheckedPlan := writePlanWithTrials("plan-unchecked.json", "unchecked", 3)
	uncRes := s.runAnswering("y\n", "--json", "1", "run", uncheckedPlan)
	if uncRes.exit != 4 {
		t.Fatalf("unchecked control exit = %d, want 4\n%s%s", uncRes.exit, uncRes.stdout, uncRes.stderr)
	}
	var uncBatch wave1BatchView
	decodeData(t, parseEnvelope(t, uncRes.commandOutput), &uncBatch)
	uncEvals := evalByTarget(t, uncBatch)
	assertActivationMetrics(t, "unchecked base", uncEvals["base"].Activation, 5, 0, 0, 3, 1, floatPtr(5.0/8.0), floatPtr(1.0), floatPtr(10.0/13.0), floatPtr(1.0))
	assertActivationMetrics(t, "unchecked cand", uncEvals["cand"].Activation, 4, 0, 0, 1, 4, floatPtr(4.0/5.0), floatPtr(1.0), floatPtr(8.0/9.0), floatPtr(1.0))

	assertUncheckedActivation(t, s, "model", uncEvals["base"], uncEvals["cand"])

	plan1 := writePlanWithTrials("plan-1.json", "replay", 1)
	run1Res := s.runAnswering("y\n", "--json", "1", "run", plan1)
	if run1Res.exit != 1 {
		t.Fatalf("1-trial control run exit = %d, want 1\n%s%s", run1Res.exit, run1Res.stdout, run1Res.stderr)
	}
	var ran1 wave1BatchView
	decodeData(t, parseEnvelope(t, run1Res.commandOutput), &ran1)
	evals1 := evalByTarget(t, ran1)
	show1Env, show1Res := s.runJSON("show", evals1["base"].ID)
	cmp1Env, cmp1Res := s.runJSON("compare", evals1["base"].ID, evals1["cand"].ID, "--change", "model")
	if show1Res.exit != 0 || !show1Env.OK || cmp1Res.exit != 0 || !cmp1Env.OK {
		t.Fatalf("1-trial show/compare failed: show=%d cmp=%d", show1Res.exit, cmp1Res.exit)
	}

	cmp1 := assertWave1SingleTrial(t, showBaseEnv, show1Env, cmpEnv, cmp1Env)
	for _, cs := range cmp1.Cases {
		if cs.Case == "native:1" {
			assertCI(t, "1-trial 1/1 CI", cs.Statistics.Baseline.PassRateCI, 0.1581, 0.9874, 1e-3)
		}
		if cs.Case == "native:2" {
			assertCI(t, "1-trial 0/1 CI", cs.Statistics.Baseline.PassRateCI, 0.0126, 0.8419, 1e-3)
		}
	}
	plainShow1 := s.run("show", ran1.Batch)
	plainCmp1 := s.run("compare", evals1["base"].ID, evals1["cand"].ID, "--change", "model")
	if strings.Count(plainShow1.stdout, "single-trial limits:") != 1 || strings.Count(plainCmp1.stdout, "single-trial limits:") != 1 {
		t.Errorf("1-trial plain notice count: show=%d cmp=%d\nshow:\n%s\ncmp:\n%s",
			strings.Count(plainShow1.stdout, "single-trial limits:"), strings.Count(plainCmp1.stdout, "single-trial limits:"), plainShow1.stdout, plainCmp1.stdout)
	}

	unequalSuite := `{
  "version": 1,
  "evals": [
    {"id": 1, "runs": 5, "prompt": "Five trials", "checks": [{"name": "c", "type": "regex", "pattern": "Port Amsel"}]},
    {"id": 2, "runs": 2, "prompt": "Two trials", "checks": [{"name": "c", "type": "regex", "pattern": "River Orin"}]}
  ]
}`
	s.writeSuite("evals/unequal.json", unequalSuite)
	s.newCheckedAdapter("unequal", fullCapabilitiesDescribe("7.2.0"), []map[string]any{
		{"when": map[string]any{"case": "uq:1", "trial": 1}, "events": rawEvents(answerEvents("Port Amsel")), "harnessOutput": "ok\n"},
		{"when": map[string]any{"case": "uq:1", "trial": 2}, "events": rawEvents(answerEvents("Port Amsel")), "harnessOutput": "ok\n"},
		{"when": map[string]any{"case": "uq:1"}, "events": rawEvents(answerEvents("Wrong")), "harnessOutput": "ok\n"},
		{"when": map[string]any{"case": "uq:2"}, "events": rawEvents(answerEvents("Wrong")), "harnessOutput": "ok\n"},
	}, nil)
	uqPlan := s.writePlan("plan-unequal.json", `{
  "version": 1,
  "suites": {"uq": {"format": "evalspan", "file": "evals/unequal.json"}},
  "targets": {"main": {"adapter": "unequal", "model": "replay-model-1"}}
}`)
	uqRun := s.runAnswering("y\n", "--json", "1", "run", uqPlan)
	if uqRun.exit != 1 {
		t.Fatalf("unequal run exit = %d, want 1\n%s", uqRun.exit, uqRun.stdout)
	}
	var uqBatch wave1BatchView
	decodeData(t, parseEnvelope(t, uqRun.commandOutput), &uqBatch)
	uqStats := uqBatch.Evaluations[0].Statistics
	if uqStats == nil || uqStats.Suite.K == nil || *uqStats.Suite.K != 2 {
		t.Fatalf("unequal stats = %+v", uqStats)
	}
	assertNear(t, "unequal unbiased passAny", uqStats.Suite.PassAny, 0.35, 1e-6)
	assertNear(t, "unequal passAll", uqStats.Suite.PassAll, 0.08, 1e-6)
}

func assertWave1ClaudeLaunches(t *testing.T, spy string, want map[string][]int) {
	t.Helper()
	checks := map[string]string{}
	got := map[string][]int{}
	for _, l := range readSpyLaunches(t, spy) {
		if !strings.HasPrefix(l.args, "-p ") {
			continue
		}
		if l.env["ANTHROPIC_BASE_URL"] != "" {
			if _, exists := checks[l.cwd]; exists {
				t.Fatalf("duplicate launch check in %s", l.cwd)
			}
			checks[l.cwd] = l.args
			continue
		}
		if checks[l.cwd] != l.args || !strings.Contains(l.args, "--plugin-dir ") {
			t.Fatalf("expected matching check and trial with staged skill: check=%q trial=%q", checks[l.cwd], l.args)
		}
		delete(checks, l.cwd)
		limit := 0
		args := strings.Fields(l.args)
		for i, arg := range args {
			if arg == "--max-turns" {
				if limit != 0 || i+1 == len(args) {
					t.Fatalf("invalid turn limit in %q", l.args)
				}
				var err error
				limit, err = strconv.Atoi(args[i+1])
				if err != nil || limit <= 0 {
					t.Fatalf("invalid turn limit in %q", l.args)
				}
			}
		}
		got[l.input] = append(got[l.input], limit)
	}
	if len(checks) != 0 || !reflect.DeepEqual(got, want) {
		t.Errorf("unpaired launch checks: %v; limits by case = %v, want %v", checks, got, want)
	}
}

func TestWave1EndToEndMultiSuiteScriptedAndClaudeCode(t *testing.T) {
	t.Parallel()
	needClaude(t)

	turnsPath := filepath.Join(t.TempDir(), "turns.json")
	if err := os.WriteFile(turnsPath, []byte(`[[{"id":"toolu_skill_1","name":"Skill","input":{"skill":"retry-guide"}}]]`), 0o600); err != nil {
		t.Fatal(err)
	}
	w := newClaudeWorld(t, false, "--reply", "Port Amsel. River Orin. Relay Ready.", "--tool-calls", turnsPath)

	writeWave1SkillAndSuites(w.sandbox, false, true)

	wNoCompat := newClaudeWorld(t, false, "--reply", "River Orin.")
	writeWave1SkillAndSuites(wNoCompat.sandbox, false, true)
	negOnlyPlan := wNoCompat.writePlan("plan-neg.json", `{
  "version": 1,
  "suites": {"native": {"format": "evalspan", "file": "evals/native.json"}},
  "targets": {"claude": {"adapter": "claude-code", "model": "claude-veloria-1", "skills": {"retry-guide": {"path": "skills/retry-guide", "files": ["references/rules.md"]}}}}
}`)
	uncheckRes := wNoCompat.runAnswering("y\n", "--json", "1", "run", negOnlyPlan, "--case", "native:2")
	if uncheckRes.exit != 3 {
		t.Fatalf("unchecked claude-code negative control exit = %d, want 3\n%s%s", uncheckRes.exit, uncheckRes.stdout, uncheckRes.stderr)
	}
	var uncheckBatch wave1BatchView
	decodeData(t, parseEnvelope(t, uncheckRes.commandOutput), &uncheckBatch)
	unchecked := evalByTarget(t, uncheckBatch)["claude"]
	assertActivationMetrics(t, "unchecked claude-code neg", unchecked.Activation, 0, 0, 0, 0, 1, nil, nil, nil, nil)
	assertUncheckedActivation(t, wNoCompat.sandbox, "full-configuration", unchecked, unchecked)

	if checkEnv, checkRes := w.runJSON("adapter", "check", "claude-code"); checkRes.exit != 0 || !checkEnv.OK {
		t.Fatalf("adapter check claude-code: exit=%d stdout=%s stderr=%s", checkRes.exit, checkRes.stdout, checkRes.stderr)
	}
	spyLog := w.spyOnClaude()
	if err := os.Mkdir(spyLog+".prompts", 0o700); err != nil {
		t.Fatal(err)
	}

	costBase := floatPtr(0.01)
	estFalse := boolPtr(false)
	scriptedRuns := []map[string]any{
		{"when": map[string]any{"case": "native:1"}, "events": rawEvents(wave1ToolEvents("claude-veloria-1", "Port Amsel", true, false, 100, 20, costBase, estFalse)), "harnessOutput": "ok\n"},
		{"when": map[string]any{"case": "native:2", "trial": 1}, "events": rawEvents(wave1ToolEvents("claude-veloria-1", "River Orin", false, false, 100, 20, costBase, estFalse)), "harnessOutput": "ok\n"},
		{"when": map[string]any{"case": "native:2", "trial": 2}, "events": rawEvents(wave1ToolEvents("claude-veloria-1", "River Orin", false, false, 100, 20, costBase, estFalse)), "harnessOutput": "ok\n"},
		{"when": map[string]any{"case": "native:2", "trial": 3}, "events": rawEvents(wave1ToolEvents("claude-veloria-1", "River Orin", true, false, 100, 20, costBase, estFalse)), "harnessOutput": "ok\n"},
		{"when": map[string]any{"case": "imported:release-check"}, "events": rawEvents(wave1ToolEvents("claude-veloria-1", "Relay Ready", true, false, 100, 20, costBase, estFalse)), "harnessOutput": "ok\n"},
	}
	replay := w.newCheckedAdapter("replay", fullCapabilitiesDescribe("7.2.0"), scriptedRuns, nil)

	writeCombinedPlan := func(name string, trials int) string {
		return w.writePlan(name, `{
  "version": 1,
  "suites": {
    "native": {"format": "evalspan", "file": "evals/native.json"},
    "imported": {"format": "plugin-evals", "file": "evals/imported"}
  },
  "trials": `+strconv.Itoa(trials)+`,
  "defaults": {
    "skills": {
      "retry-guide": {
        "path": "skills/retry-guide",
        "files": ["references/rules.md"]
      }
    }
  },
  "targets": {
    "scripted": {"adapter": "replay", "model": "claude-veloria-1", "turnLimit": "use-time-limit"},
    "claude": {"adapter": "claude-code", "model": "claude-veloria-1"}
  },
  "comparisons": [
    {"baseline": "scripted", "candidate": "claude", "change": "full-configuration"}
  ]
}`)
	}

	plan3 := writeCombinedPlan("plan-combined-3.json", 3)
	pvEnv, pvRes := w.runJSON("preview", plan3)
	if pvRes.exit != 0 || !pvEnv.OK {
		t.Fatalf("combined preview: exit %d\n%s%s", pvRes.exit, pvRes.stdout, pvRes.stderr)
	}
	var pv wave1PreviewData
	decodeData(t, pvEnv, &pv)
	if len(pv.Blockers) != 0 || pv.Launches.Trials != 18 || pv.Launches.Total != 18 || len(pv.Pairings) != 6 || len(pv.Comparisons) != 1 {
		t.Fatalf("combined preview = %+v", pv)
	}
	assertPreviewStagedSkill(t, pv)
	previewCats := map[string]string{}
	for _, cs := range pv.Cases {
		for _, ch := range cs.Checks {
			previewCats[cs.Case+"|"+ch.Name] = ch.Category
		}
	}

	runRes := w.runAnswering("y\n", "--json", "1", "run", plan3)
	if runRes.exit != 1 {
		t.Fatalf("combined run exit = %d, want 1\n%s%s", runRes.exit, runRes.stdout, runRes.stderr)
	}
	var ran wave1BatchView
	decodeData(t, parseEnvelope(t, runRes.commandOutput), &ran)
	if !strings.Contains(runRes.stderr, ran.Batch) {
		t.Errorf("run stderr %q missing batch %s", runRes.stderr, ran.Batch)
	}
	if ran.ExitCode != runRes.exit || ran.Outcome != "failed" || ran.Counts["plannedTrials"] != 18 || ran.Counts["completedTrials"] != 18 || ran.Counts["passed"] != 32 || ran.Counts["failed"] != 4 || ran.Counts["inconclusive"] != 0 {
		t.Fatalf("combined counts = %v", ran.Counts)
	}

	evals := evalByTarget(t, ran)
	scEv := evals["scripted"]
	ccEv := evals["claude"]
	assertActivationMetrics(t, "scripted", scEv.Activation, 6, 0, 2, 1, 0, floatPtr(6.0/7.0), floatPtr(1.0), floatPtr(12.0/13.0), floatPtr(1.0/3.0))
	assertActivationMetrics(t, "claude", ccEv.Activation, 6, 0, 0, 3, 0, floatPtr(6.0/9.0), floatPtr(1.0), floatPtr(0.8), floatPtr(1.0))

	if len(w.service.modelCalls()) == 0 {
		t.Fatalf("fake-model recorded no model calls")
	}
	toolIssued := 0
	for _, entry := range w.service.entries() {
		if entry.Kind == "tools" {
			toolIssued++
		}
	}
	if toolIssued < 9 {
		t.Errorf("fake-model issued tools %d times, want at least 9 (one per Claude Code trial)", toolIssued)
	}
	assertWave1ClaudeLaunches(t, spyLog, map[string][]int{
		"Apply the retry-guide skill and name the capital of Veloria.": {0, 0, 0},
		"Without loading any skill, name the river of Veloria.":        {0, 0, 0},
		"Verify the Veloria release readiness status.":                 {10, 10, 10},
	})

	homeBefore := snapshotDirTree(t, w.env["EVALSPAN_HOME"])
	runsBefore := replay.runs()
	spyBefore, err := os.ReadFile(spyLog)
	if err != nil {
		t.Fatal(err)
	}

	histEnv, histRes := w.runJSON("history")
	if histRes.exit != 0 || !histEnv.OK {
		t.Fatalf("history: exit %d\n%s", histRes.exit, histRes.stdout)
	}
	var hist historyData
	decodeData(t, histEnv, &hist)
	if len(hist.Batches) != 1 || hist.Batches[0].ID != ran.Batch || hist.Batches[0].Status != "finished" || hist.Batches[0].Outcome != ran.Outcome || hist.Batches[0].ExitCode == nil || *hist.Batches[0].ExitCode != ran.ExitCode || !reflect.DeepEqual(hist.Batches[0].Counts, ran.Counts) {
		t.Fatalf("history = %+v", hist.Batches)
	}

	showEnv, showRes := w.runJSON("show", ran.Batch)
	if showRes.exit != 0 || !showEnv.OK {
		t.Fatalf("show batch: exit %d\n%s", showRes.exit, showRes.stdout)
	}
	var shown wave1BatchView
	decodeData(t, showEnv, &shown)
	assertWave1Trials(t, pv, ran, []string{"scripted", "claude"}, []string{"native:1", "native:2", "imported:release-check"})
	if shown.ExitCode != ran.ExitCode || !reflect.DeepEqual(ran.Evaluations, shown.Evaluations) || !reflect.DeepEqual(shown.Counts, ran.Counts) || !reflect.DeepEqual(shown.Categories, ran.Categories) || !reflect.DeepEqual(shown.Comparisons, ran.Comparisons) {
		t.Fatalf("show batch disagreed with run")
	}

	showCCEnv, showCCRes := w.runJSON("show", ccEv.ID)
	if showCCRes.exit != 0 || !showCCEnv.OK {
		t.Fatalf("show claude eval: exit %d\n%s", showCCRes.exit, showCCRes.stdout)
	}
	var showCC wave1EvaluationView
	decodeData(t, showCCEnv, &showCC)
	if showCC.ID != ccEv.ID || !reflect.DeepEqual(showCC.Counts, ccEv.Counts) || !reflect.DeepEqual(showCC.Categories, ccEv.Categories) || !reflect.DeepEqual(showCC.Activation, ccEv.Activation) {
		t.Fatalf("show claude eval disagreed with run")
	}
	assertShowTrialAndFindingMatch(t, w.sandbox, ccEv.Trials[0])

	cmpEnv, cmpRes := w.runJSON("compare", scEv.ID, ccEv.ID, "--change", "full-configuration")
	if cmpRes.exit != 0 || !cmpEnv.OK {
		t.Fatalf("compare scripted->claude: exit %d\n%s%s", cmpRes.exit, cmpRes.stdout, cmpRes.stderr)
	}
	var cmp wave1CompareView
	decodeData(t, cmpEnv, &cmp)
	if cmp.Counts != ran.Comparisons[0].Counts || cmp.Counts.Cases != 3 || cmp.Counts.ComparedCases != 3 || cmp.Counts.Regressions != 1 || cmp.Counts.Gains != 0 || cmp.Counts.ExcludedPairs != 0 {
		t.Fatalf("combined compare counts = %+v, run = %+v", cmp.Counts, ran.Comparisons[0].Counts)
	}
	assertWave1FindingIDs(t, w.sandbox, ran.Batch, "full-configuration", scEv, ccEv, cmp, previewCats, map[string]string{"native:2|no-skill": "regression"})

	assertNear(t, "combined base passRate", cmp.Statistics.Baseline.PassRate, 8.0/9.0, 1e-6)
	assertCI(t, "combined base passRateCI", cmp.Statistics.Baseline.PassRateCI, 0.554984, 0.974789, 1e-4)
	assertNear(t, "combined cand passRate", cmp.Statistics.Candidate.PassRate, 6.0/9.0, 1e-6)
	assertCI(t, "combined cand passRateCI", cmp.Statistics.Candidate.PassRateCI, 0.347547, 0.878448, 1e-4)
	assertNear(t, "combined delta passRate", cmp.Statistics.Delta.PassRate, -2.0/9.0, 1e-6)
	assertActivationMetrics(t, "combined cmp base", cmp.Statistics.Activation.Baseline, 6, 0, 2, 1, 0, floatPtr(6.0/7.0), floatPtr(1.0), floatPtr(12.0/13.0), floatPtr(1.0/3.0))
	assertActivationMetrics(t, "combined cmp cand", cmp.Statistics.Activation.Candidate, 6, 0, 0, 3, 0, floatPtr(6.0/9.0), floatPtr(1.0), floatPtr(0.8), floatPtr(1.0))

	ctrlEnv, ctrlRes := w.runJSON("compare", scEv.ID, ccEv.ID, "--change", "model")
	if ctrlRes.exit != 0 || !ctrlEnv.OK {
		t.Fatalf("controlled exclusion compare: exit %d\n%s", ctrlRes.exit, ctrlRes.stdout)
	}
	var ctrlCmp wave1CompareView
	decodeData(t, ctrlEnv, &ctrlCmp)
	if ctrlCmp.Counts.ComparedCases != 0 || ctrlCmp.Counts.ExcludedPairs != 3 {
		t.Fatalf("cross-harness --change model must exclude all 3 pairs: %+v", ctrlCmp.Counts)
	}

	if replay.runs() != runsBefore {
		t.Errorf("read-only commands launched replay adapter")
	}
	if spyAfter, err := os.ReadFile(spyLog); err != nil || string(spyAfter) != string(spyBefore) {
		t.Errorf("read-only commands launched claude")
	}
	if homeAfter := snapshotDirTree(t, w.env["EVALSPAN_HOME"]); !reflect.DeepEqual(homeBefore, homeAfter) {
		t.Errorf("read-only commands modified EVALSPAN_HOME")
	}

	plan1 := writeCombinedPlan("plan-combined-1.json", 1)
	run1Res := w.runAnswering("y\n", "--json", "1", "run", plan1)
	if run1Res.exit != 1 {
		t.Fatalf("combined 1-trial control exit = %d, want 1\n%s%s", run1Res.exit, run1Res.stdout, run1Res.stderr)
	}
	var ran1 wave1BatchView
	decodeData(t, parseEnvelope(t, run1Res.commandOutput), &ran1)
	evals1 := evalByTarget(t, ran1)
	show1CCEnv, show1CCRes := w.runJSON("show", evals1["claude"].ID)
	cmp1Env, cmp1Res := w.runJSON("compare", evals1["scripted"].ID, evals1["claude"].ID, "--change", "full-configuration")
	if show1CCRes.exit != 0 || !show1CCEnv.OK || cmp1Res.exit != 0 || !cmp1Env.OK {
		t.Fatalf("combined 1-trial show/compare: show=%d cmp=%d", show1CCRes.exit, cmp1Res.exit)
	}
	assertWave1SingleTrial(t, showCCEnv, show1CCEnv, cmpEnv, cmp1Env)

	twoTurnsPath := filepath.Join(t.TempDir(), "two-turns.json")
	if err := os.WriteFile(twoTurnsPath, []byte(`[[{"id":"toolu_s_1","name":"Skill","input":{"skill":"retry-guide"}}],[{"id":"toolu_s_2","name":"Skill","input":{"skill":"retry-guide"}}]]`), 0o600); err != nil {
		t.Fatal(err)
	}
	wMaxTurns := newClaudeWorld(t, false, "--reply", "Port Amsel.", "--tool-calls", twoTurnsPath)
	wMaxTurns.env["EVALSPAN_HOME"] = w.env["EVALSPAN_HOME"]
	capSpy := wMaxTurns.spyOnClaude()
	if err := os.Mkdir(capSpy+".prompts", 0o700); err != nil {
		t.Fatal(err)
	}
	wMaxTurns.writeFile("skills/retry-guide/SKILL.md", "---\nname: retry-guide\ndescription: Retry rules\nallowed-tools: Read\n---\nRetry rules.\n", 0o600)
	wMaxTurns.writeFile("pe-cap/case.yaml", `schema_version: "1.1"
name: capped-turns
runs: 1
plugins: []
execution:
  prompt: Apply retry-guide.
  max_turns: 1
graders:
  - name: no-bash
    type: tool_used
    tool: Bash
    min: 0
    max: 0
  - name: final-answer
    type: regex
    pattern: Port Amsel
`, 0o600)
	capPlan := wMaxTurns.writePlan("plan-cap.json", `{
  "version": 1,
  "suites": {"pe": {"format": "plugin-evals", "file": "pe-cap/case.yaml"}},
  "targets": {"claude": {"adapter": "claude-code", "model": "claude-veloria-1", "skills": {"retry-guide": {"path": "skills/retry-guide"}}}}
}`)
	capRes := wMaxTurns.runAnswering("y\n", "--json", "1", "run", capPlan)
	if capRes.exit != 3 {
		t.Fatalf("claude max_turns=1 hit exit = %d, want 3\n%s%s", capRes.exit, capRes.stdout, capRes.stderr)
	}
	assertWave1ClaudeLaunches(t, capSpy, map[string][]int{"Apply retry-guide.": {1}})
	var capBatch wave1BatchView
	decodeData(t, parseEnvelope(t, capRes.commandOutput), &capBatch)
	assertCappedFindings(t, capBatch, map[string]string{"no-bash": "inconclusive", "final-answer": "inconclusive"})

	wMaxTurns.writeFile("pe-cap-viol/case.yaml", `schema_version: "1.1"
name: capped-violation
runs: 1
plugins: []
execution:
  prompt: Apply retry-guide.
  max_turns: 1
graders:
  - name: no-skill
    type: tool_used
    tool: Skill
    min: 0
    max: 0
  - name: no-bash
    type: tool_used
    tool: Bash
    min: 0
    max: 0
  - name: final-answer
    type: regex
    pattern: Port Amsel
`, 0o600)
	capViolPlan := wMaxTurns.writePlan("plan-cap-viol.json", `{
  "version": 1,
  "suites": {"pe": {"format": "plugin-evals", "file": "pe-cap-viol/case.yaml"}},
  "targets": {"claude": {"adapter": "claude-code", "model": "claude-veloria-1", "skills": {"retry-guide": {"path": "skills/retry-guide"}}}}
}`)
	capViolRes := wMaxTurns.runAnswering("y\n", "--json", "1", "run", capViolPlan)
	if capViolRes.exit != 4 {
		t.Fatalf("claude max_turns=1 violation control exit = %d, want 4\n%s%s", capViolRes.exit, capViolRes.stdout, capViolRes.stderr)
	}
	assertWave1ClaudeLaunches(t, capSpy, map[string][]int{"Apply retry-guide.": {1, 1}})
	var capViolBatch wave1BatchView
	decodeData(t, parseEnvelope(t, capViolRes.commandOutput), &capViolBatch)
	assertCappedFindings(t, capViolBatch, map[string]string{"no-skill": "failed", "no-bash": "inconclusive", "final-answer": "inconclusive"})
}
