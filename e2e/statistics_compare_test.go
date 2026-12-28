package e2e

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

type reliabilityDeltaJSON struct {
	K              *int     `json:"k"`
	PassRate       *float64 `json:"passRate"`
	PassRateReason *string  `json:"passRateReason"`
	PassAll        *float64 `json:"passAll"`
	PassAllReason  *string  `json:"passAllReason"`
	PassAny        *float64 `json:"passAny"`
	PassAnyReason  *string  `json:"passAnyReason"`
}

type caseComparisonStatsJSON struct {
	Baseline                reliabilityStatsJSON `json:"baseline"`
	Candidate               reliabilityStatsJSON `json:"candidate"`
	Delta                   reliabilityDeltaJSON `json:"delta"`
	BaselineStability       *string              `json:"baselineStability"`
	BaselineStabilityReason *string              `json:"baselineStabilityReason"`
}

type suiteComparisonDeltaJSON struct {
	reliabilityDeltaJSON
	Consistency       *float64 `json:"consistency"`
	ConsistencyReason *string  `json:"consistencyReason"`
}

type tagComparisonStatsJSON struct {
	Tag       string                    `json:"tag"`
	CaseCount int                       `json:"caseCount"`
	Baseline  flatSuiteSummaryStatsJSON `json:"baseline"`
	Candidate flatSuiteSummaryStatsJSON `json:"candidate"`
	Delta     suiteComparisonDeltaJSON  `json:"delta"`
}

type usageMetricDeltaJSON struct {
	Baseline           *float64 `json:"baseline"`
	Candidate          *float64 `json:"candidate"`
	Delta              *float64 `json:"delta"`
	BaselineTotal      *float64 `json:"baselineTotal"`
	CandidateTotal     *float64 `json:"candidateTotal"`
	TotalDelta         *float64 `json:"totalDelta"`
	BaselineTrials     int      `json:"baselineTrials"`
	CandidateTrials    int      `json:"candidateTrials"`
	Estimated          *bool    `json:"estimated"`
	BaselineEstimated  *bool    `json:"baselineEstimated"`
	CandidateEstimated *bool    `json:"candidateEstimated"`
	UnknownReason      *string  `json:"unknownReason"`
}

type usageComparisonJSON struct {
	InputTokens     usageMetricDeltaJSON `json:"inputTokens"`
	OutputTokens    usageMetricDeltaJSON `json:"outputTokens"`
	WallTimeSeconds usageMetricDeltaJSON `json:"wallTimeSeconds"`
	Cost            usageMetricDeltaJSON `json:"cost"`
}

type compareStatsReport struct {
	Cases []struct {
		Case       string                  `json:"case"`
		Tags       []string                `json:"tags"`
		Status     string                  `json:"status"`
		Statistics caseComparisonStatsJSON `json:"statistics"`
	} `json:"cases"`
	Statistics struct {
		Baseline   flatSuiteSummaryStatsJSON `json:"baseline"`
		Candidate  flatSuiteSummaryStatsJSON `json:"candidate"`
		Delta      suiteComparisonDeltaJSON  `json:"delta"`
		Tags       []tagComparisonStatsJSON  `json:"tags"`
		Usage      usageComparisonJSON       `json:"usage"`
		Activation json.RawMessage           `json:"activation"`
		Suites     []struct {
			Suite     string                    `json:"suite"`
			Baseline  flatSuiteSummaryStatsJSON `json:"baseline"`
			Candidate flatSuiteSummaryStatsJSON `json:"candidate"`
			Delta     suiteComparisonDeltaJSON  `json:"delta"`
			Usage     usageComparisonJSON       `json:"usage"`
		} `json:"suites"`
		SingleTrialNotice *string `json:"singleTrialNotice"`
	} `json:"statistics"`
}

func usageEventsFor(model, answer string, inTok, outTok int64, cost *float64, estimated *bool) []string {
	m, _ := json.Marshal(model)
	ans, _ := json.Marshal(answer)
	usageObj := map[string]any{
		"type":         "usage",
		"inputTokens":  inTok,
		"outputTokens": outTok,
	}
	var missing []string
	if cost == nil {
		missing = append(missing, "cost")
	} else {
		usageObj["cost"] = *cost
	}
	if estimated == nil {
		missing = append(missing, "estimated")
	} else {
		usageObj["estimated"] = *estimated
	}
	if len(missing) > 0 {
		usageObj["missing"] = missing
	}
	usageJSON, _ := json.Marshal(usageObj)
	return []string{
		`{"type":"start","contract":1,"adapter":{"name":"scripted","version":"0.3.1"},"harness":{"name":"Replay Harness","version":"7.2.0"}}`,
		`{"type":"settings","model":` + string(m) + `,"effort":"low","tools":[],"skills":[],"permissionMode":"default","invokedSkills":[]}`,
		`{"type":"message","agent":"caller","text":` + string(ans) + `,"final":true}`,
		string(usageJSON),
		`{"type":"end","status":"completed","reason":"finished","captured":true,"blindSpots":[]}`,
	}
}

func floatPtr(v float64) *float64 { return &v }
func boolPtr(v bool) *bool        { return &v }

func TestCompareStatisticsPairedDeltasStabilityICCAndUsageDeltas(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	suite := `{
  "version": 1,
  "evals": [
    {
      "id": 1,
      "name": "stable pass regresses",
      "tags": ["geo", "smoke"],
      "prompt": "Capital of Veloria?",
      "checks": [{"name": "capital", "type": "regex", "pattern": "Port Amsel"}]
    },
    {
      "id": 2,
      "name": "stable fail gains",
      "tags": ["geo"],
      "prompt": "River of Veloria?",
      "checks": [{"name": "river", "type": "regex", "pattern": "River Sol"}]
    },
    {
      "id": 3,
      "name": "flaky baseline improves",
      "tags": ["hydro"],
      "prompt": "Harbor of Veloria?",
      "checks": [{"name": "harbor", "type": "regex", "pattern": "Bay Mire"}]
    }
  ]
}`
	s.writeSuite("evals/geo.json", suite)

	costBase := floatPtr(0.01)
	costCand := floatPtr(0.04)
	estFalse := boolPtr(false)
	estTrue := boolPtr(true)

	replay := s.newReplayAdapter("replay", answerEvents("Wrong"), "", 0)
	replay.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"model": "model-base", "case": "geo:1"}, "events": rawEvents(usageEventsFor("model-base", "Port Amsel", 100, 20, costBase, estFalse)), "harnessOutput": "ok\n"},
		{"when": map[string]any{"model": "model-base", "case": "geo:2"}, "events": rawEvents(usageEventsFor("model-base", "Wrong", 100, 20, costBase, estFalse)), "harnessOutput": "ok\n"},
		{"when": map[string]any{"model": "model-base", "case": "geo:3", "trial": 1}, "events": rawEvents(usageEventsFor("model-base", "Bay Mire", 100, 20, costBase, estFalse)), "harnessOutput": "ok\n"},
		{"when": map[string]any{"model": "model-base", "case": "geo:3", "trial": 2}, "events": rawEvents(usageEventsFor("model-base", "Bay Mire", 100, 20, costBase, estFalse)), "harnessOutput": "ok\n"},
		{"when": map[string]any{"model": "model-base", "case": "geo:3", "trial": 3}, "events": rawEvents(usageEventsFor("model-base", "Wrong", 100, 20, costBase, estFalse)), "harnessOutput": "ok\n"},

		{"when": map[string]any{"model": "model-cand", "case": "geo:1", "trial": 1}, "events": rawEvents(usageEventsFor("model-cand", "Port Amsel", 160, 50, costCand, estTrue)), "harnessOutput": "ok\n", "delayMs": 120},
		{"when": map[string]any{"model": "model-cand", "case": "geo:1", "trial": 2}, "events": rawEvents(usageEventsFor("model-cand", "Wrong", 160, 50, costCand, estTrue)), "harnessOutput": "ok\n", "delayMs": 120},
		{"when": map[string]any{"model": "model-cand", "case": "geo:1", "trial": 3}, "events": rawEvents(usageEventsFor("model-cand", "Wrong", 160, 50, costCand, estTrue)), "harnessOutput": "ok\n", "delayMs": 120},
		{"when": map[string]any{"model": "model-cand", "case": "geo:2"}, "events": rawEvents(usageEventsFor("model-cand", "River Sol", 160, 50, costCand, estTrue)), "harnessOutput": "ok\n", "delayMs": 120},
		{"when": map[string]any{"model": "model-cand", "case": "geo:3"}, "events": rawEvents(usageEventsFor("model-cand", "Bay Mire", 160, 50, costCand, estTrue)), "harnessOutput": "ok\n", "delayMs": 120},
	}, nil)
	replay.register("replay")

	planPath := s.writePlan("plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
  "trials": 3,
  "targets": {
    "base": {"adapter": "replay", "model": "model-base"},
    "cand": {"adapter": "replay", "model": "model-cand"}
  }
}`)

	runRes := s.runAnswering("y\n", "--json", "1", "run", planPath)
	if runRes.exit != 1 {
		t.Fatalf("run exit = %d, want 1\n%s%s", runRes.exit, runRes.stdout, runRes.stderr)
	}
	ran := decodeResult(t, runRes.stdout)
	ids := evalIDByTarget(t, ran)
	homeBefore := snapshotDirTree(t, s.env["EVALSPAN_HOME"])
	runsBefore := replay.runs()

	env, cmpRes := s.runJSON("compare", ids["base"], ids["cand"], "--change", "model")
	if cmpRes.exit != 0 || !env.OK {
		t.Fatalf("compare exit = %d\n%s%s", cmpRes.exit, cmpRes.stdout, cmpRes.stderr)
	}
	var rep compareStatsReport
	decodeData(t, env, &rep)

	if rep.Statistics.SingleTrialNotice != nil {
		t.Errorf("3-trial compare singleTrialNotice = %q, want nil", *rep.Statistics.SingleTrialNotice)
	}
	if len(rep.Cases) != 3 {
		t.Fatalf("compared cases = %d, want 3", len(rep.Cases))
	}

	c0 := rep.Cases[0].Statistics
	if c0.BaselineStability == nil || *c0.BaselineStability != "stable" || c0.BaselineStabilityReason != nil {
		t.Errorf("geo:1 baselineStability = %v (reason %v), want stable", c0.BaselineStability, c0.BaselineStabilityReason)
	}
	assertNear(t, "geo:1 delta.passRate", c0.Delta.PassRate, 1.0/3.0-1.0, 1e-6)
	assertNear(t, "geo:1 delta.passAll", c0.Delta.PassAll, 1.0/27.0-1.0, 1e-6)
	assertNear(t, "geo:1 delta.passAny", c0.Delta.PassAny, 0.0, 1e-6)

	c1 := rep.Cases[1].Statistics
	if c1.BaselineStability == nil || *c1.BaselineStability != "stable" {
		t.Errorf("geo:2 baselineStability = %v, want stable (all-fail baseline)", c1.BaselineStability)
	}
	assertNear(t, "geo:2 delta.passRate", c1.Delta.PassRate, 1.0, 1e-6)
	assertNear(t, "geo:2 delta.passAll", c1.Delta.PassAll, 1.0, 1e-6)
	assertNear(t, "geo:2 delta.passAny", c1.Delta.PassAny, 1.0, 1e-6)

	c2 := rep.Cases[2].Statistics
	if c2.BaselineStability == nil || *c2.BaselineStability != "flaky" {
		t.Errorf("geo:3 baselineStability = %v, want flaky (2/3 baseline)", c2.BaselineStability)
	}
	assertNear(t, "geo:3 delta.passRate", c2.Delta.PassRate, 1.0/3.0, 1e-6)
	assertNear(t, "geo:3 delta.passAll", c2.Delta.PassAll, 1.0-8.0/27.0, 1e-6)

	assertNear(t, "suite baseline passRate", rep.Statistics.Baseline.PassRate, 5.0/9.0, 1e-6)
	assertNear(t, "suite candidate passRate", rep.Statistics.Candidate.PassRate, 7.0/9.0, 1e-6)
	assertNear(t, "suite delta passRate", rep.Statistics.Delta.PassRate, 2.0/9.0, 1e-6)
	assertNear(t, "suite baseline ICC", rep.Statistics.Baseline.Consistency, 2.0/3.0, 1e-6)
	assertNear(t, "suite candidate ICC", rep.Statistics.Candidate.Consistency, 0.5, 1e-6)
	assertNear(t, "suite delta ICC", rep.Statistics.Delta.Consistency, 0.5-2.0/3.0, 1e-6)

	if len(rep.Statistics.Tags) != 3 || rep.Statistics.Tags[0].Tag != "geo" || rep.Statistics.Tags[1].Tag != "hydro" || rep.Statistics.Tags[2].Tag != "smoke" {
		t.Fatalf("compare tags = %+v", rep.Statistics.Tags)
	}
	assertNear(t, "tag geo delta passRate", rep.Statistics.Tags[0].Delta.PassRate, 4.0/6.0-3.0/6.0, 1e-6)
	assertNear(t, "tag hydro delta passRate", rep.Statistics.Tags[1].Delta.PassRate, 1.0-2.0/3.0, 1e-6)
	assertNear(t, "tag smoke delta passRate", rep.Statistics.Tags[2].Delta.PassRate, 1.0/3.0-1.0, 1e-6)

	u := rep.Statistics.Usage
	assertNear(t, "inputTokens baseline", u.InputTokens.Baseline, 100, 1e-6)
	assertNear(t, "inputTokens candidate", u.InputTokens.Candidate, 160, 1e-6)
	assertNear(t, "inputTokens delta", u.InputTokens.Delta, 60, 1e-6)
	assertNear(t, "inputTokens totalDelta", u.InputTokens.TotalDelta, 540, 1e-6)
	assertNear(t, "outputTokens delta", u.OutputTokens.Delta, 30, 1e-6)
	assertNear(t, "cost baseline", u.Cost.Baseline, 0.01, 1e-9)
	assertNear(t, "cost candidate", u.Cost.Candidate, 0.04, 1e-9)
	assertNear(t, "cost delta", u.Cost.Delta, 0.03, 1e-9)
	assertNear(t, "cost totalDelta", u.Cost.TotalDelta, 0.27, 1e-9)
	if u.Cost.Estimated == nil || !*u.Cost.Estimated {
		t.Errorf("cost estimated = %v, want true (candidate reported estimated cost)", u.Cost.Estimated)
	}
	if u.WallTimeSeconds.Baseline == nil || u.WallTimeSeconds.Candidate == nil || u.WallTimeSeconds.Delta == nil || u.WallTimeSeconds.TotalDelta == nil {
		t.Fatalf("wallTimeSeconds has nil field: %+v", u.WallTimeSeconds)
	}
	if *u.WallTimeSeconds.Candidate < 0.10 {
		t.Errorf("wallTimeSeconds.candidate = %.4f, want >= 0.10s (delayMs=120)", *u.WallTimeSeconds.Candidate)
	}
	assertNear(t, "wallTimeSeconds delta == cand - base", u.WallTimeSeconds.Delta, *u.WallTimeSeconds.Candidate-*u.WallTimeSeconds.Baseline, 1e-9)
	assertNear(t, "wallTimeSeconds totalDelta == candTotal - baseTotal", u.WallTimeSeconds.TotalDelta, *u.WallTimeSeconds.CandidateTotal-*u.WallTimeSeconds.BaselineTotal, 1e-9)

	revEnv, revRes := s.runJSON("compare", ids["cand"], ids["base"], "--change", "model")
	if revRes.exit != 0 || !revEnv.OK {
		t.Fatalf("reverse compare exit = %d\n%s", revRes.exit, revRes.stdout)
	}
	var revRep compareStatsReport
	decodeData(t, revEnv, &revRep)
	assertNear(t, "reverse suite delta passRate", revRep.Statistics.Delta.PassRate, -2.0/9.0, 1e-6)
	assertNear(t, "reverse inputTokens delta", revRep.Statistics.Usage.InputTokens.Delta, -60, 1e-6)
	assertNear(t, "reverse cost delta", revRep.Statistics.Usage.Cost.Delta, -0.03, 1e-9)
	assertNear(t, "reverse wallTimeSeconds delta", revRep.Statistics.Usage.WallTimeSeconds.Delta, -*u.WallTimeSeconds.Delta, 1e-9)

	tagEnv, tagRes := s.runJSON("compare", ids["base"], ids["cand"], "--change", "model", "--tag", "geo")
	if tagRes.exit != 0 || !tagEnv.OK {
		t.Fatalf("compare --tag geo: %s", tagRes.stdout)
	}
	var tagRep compareStatsReport
	decodeData(t, tagEnv, &tagRep)
	if len(tagRep.Cases) != 2 || len(tagRep.Statistics.Tags) != 2 || tagRep.Statistics.Tags[0].Tag != "geo" || tagRep.Statistics.Tags[1].Tag != "smoke" {
		t.Errorf("compare --tag geo tags = %+v", tagRep.Statistics.Tags)
	}

	plain := s.run("compare", ids["base"], ids["cand"], "--change", "model")
	if plain.exit != 0 {
		t.Fatalf("plain compare: exit %d\n%s", plain.exit, plain.stderr)
	}
	for _, want := range []string{"Statistics:", "passRate", "passAll", "passAny", "consistency(ICC)", "baselineStability=stable", "baselineStability=flaky", "Usage deltas", "inputTokens", "outputTokens", "wallTimeSeconds", "cost", "Tags:"} {
		if !strings.Contains(plain.stdout, want) {
			t.Errorf("plain compare missing %q:\n%s", want, plain.stdout)
		}
	}
	if strings.Contains(plain.stdout, "single-trial") {
		t.Errorf("3-trial plain compare printed single-trial notice:\n%s", plain.stdout)
	}
	assertNoRecommendationWords(t, "plain compare", plain.stdout)
	assertNoRecommendationWords(t, "json compare", cmpRes.stdout)
	if replay.runs() != runsBefore {
		t.Errorf("compare launched adapter: %d -> %d", runsBefore, replay.runs())
	}
	if !reflect.DeepEqual(homeBefore, snapshotDirTree(t, s.env["EVALSPAN_HOME"])) {
		t.Errorf("compare modified EVALSPAN_HOME")
	}
}

func TestCompareStatisticsSingleTrialConstantSchemaAndUnknownUsage(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	suite := `{
  "version": 1,
  "evals": [
    {
      "id": 1,
      "tags": ["geo"],
      "prompt": "Case 1",
      "checks": [{"name": "c1", "type": "regex", "pattern": "PASS"}]
    },
    {
      "id": 2,
      "tags": ["hydro"],
      "prompt": "Case 2",
      "checks": [{"name": "c2", "type": "regex", "pattern": "PASS"}]
    }
  ]
}`
	s.writeSuite("evals/s.json", suite)

	replay := s.newReplayAdapter("replay", answerEvents("FAIL"), "", 0)
	replay.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"model": "model-base", "case": "s:1"}, "events": rawEvents(usageEventsFor("model-base", "PASS", 10, 5, nil, nil)), "harnessOutput": "ok\n"},
		{"when": map[string]any{"model": "model-base", "case": "s:2"}, "events": rawEvents(usageEventsFor("model-base", "FAIL", 10, 5, nil, nil)), "harnessOutput": "ok\n"},
		{"when": map[string]any{"model": "model-cand", "case": "s:1"}, "events": rawEvents(usageEventsFor("model-cand", "FAIL", 20, 8, floatPtr(0.02), boolPtr(false))), "harnessOutput": "ok\n"},
		{"when": map[string]any{"model": "model-cand", "case": "s:2"}, "events": rawEvents(usageEventsFor("model-cand", "FAIL", 20, 8, floatPtr(0.02), boolPtr(false))), "harnessOutput": "ok\n"},
	}, nil)
	replay.register("replay")

	makePlan := func(name string, trials int) string {
		return s.writePlan(name, fmt.Sprintf(`{
  "version": 1,
  "suites": {"s": {"format": "evalspan", "file": "evals/s.json"}},
  "trials": %d,
  "targets": {
    "base": {"adapter": "replay", "model": "model-base"},
    "cand": {"adapter": "replay", "model": "model-cand"}
  }
}`, trials))
	}

	r1 := decodeResult(t, s.runAnswering("y\n", "--json", "1", "run", makePlan("p1.json", 1)).stdout)
	r3 := decodeResult(t, s.runAnswering("y\n", "--json", "1", "run", makePlan("p3.json", 3)).stdout)
	ids1 := evalIDByTarget(t, r1)
	ids3 := evalIDByTarget(t, r3)

	env1, out1 := s.runJSON("compare", ids1["base"], ids1["cand"], "--change", "model")
	env3, out3 := s.runJSON("compare", ids3["base"], ids3["cand"], "--change", "model")
	if out1.exit != 0 || out3.exit != 0 {
		t.Fatalf("compare exit = %d / %d", out1.exit, out3.exit)
	}

	var raw1, raw3 struct {
		Cases []struct {
			Statistics json.RawMessage `json:"statistics"`
		} `json:"cases"`
		Statistics json.RawMessage `json:"statistics"`
	}
	decodeData(t, env1, &raw1)
	decodeData(t, env3, &raw3)

	if !slices.Equal(jsonKeys(t, raw1.Statistics), jsonKeys(t, raw3.Statistics)) {
		t.Fatalf("compare statistics keys differ: %v vs %v", jsonKeys(t, raw1.Statistics), jsonKeys(t, raw3.Statistics))
	}
	if !slices.Equal(jsonKeys(t, raw1.Cases[0].Statistics), jsonKeys(t, raw3.Cases[0].Statistics)) {
		t.Fatalf("compare case statistics keys differ: %v vs %v", jsonKeys(t, raw1.Cases[0].Statistics), jsonKeys(t, raw3.Cases[0].Statistics))
	}

	var rep1 compareStatsReport
	decodeData(t, env1, &rep1)
	const wantReason = "needs at least 2 trials per case"
	c0 := rep1.Cases[0].Statistics
	assertNear(t, "t1 c0 base passRate", c0.Baseline.PassRate, 1.0, 1e-6)
	assertCI(t, "t1 c0 base wide CI", c0.Baseline.PassRateCI, 0.158114, 0.987421, 1e-4)
	assertNear(t, "t1 c0 delta passRate", c0.Delta.PassRate, -1.0, 1e-6)
	assertNilWithReason(t, "t1 c0 base passAll", c0.Baseline.PassAll, c0.Baseline.PassAllReason, wantReason)
	assertNilWithReason(t, "t1 c0 base passAny", c0.Baseline.PassAny, c0.Baseline.PassAnyReason, wantReason)
	assertNilWithReason(t, "t1 c0 delta passAll", c0.Delta.PassAll, c0.Delta.PassAllReason, wantReason)
	assertNilWithReason(t, "t1 c0 delta passAny", c0.Delta.PassAny, c0.Delta.PassAnyReason, wantReason)
	if c0.BaselineStability != nil || c0.BaselineStabilityReason == nil || *c0.BaselineStabilityReason != wantReason {
		t.Errorf("t1 c0 baselineStability = %v (reason %v), want nil with %q", c0.BaselineStability, c0.BaselineStabilityReason, wantReason)
	}
	assertNilWithReason(t, "t1 suite base consistency", rep1.Statistics.Baseline.Consistency, rep1.Statistics.Baseline.ConsistencyReason, wantReason)
	assertNilWithReason(t, "t1 suite delta consistency", rep1.Statistics.Delta.Consistency, rep1.Statistics.Delta.ConsistencyReason, wantReason)
	if rep1.Statistics.SingleTrialNotice == nil || !strings.Contains(*rep1.Statistics.SingleTrialNotice, "at least 2 trials per case") {
		t.Errorf("t1 compare singleTrialNotice = %v", rep1.Statistics.SingleTrialNotice)
	}

	if rep1.Statistics.Usage.Cost.Baseline != nil || rep1.Statistics.Usage.Cost.Delta != nil || rep1.Statistics.Usage.Cost.UnknownReason == nil || *rep1.Statistics.Usage.Cost.UnknownReason == "" {
		t.Errorf("missing baseline cost must yield null delta with reason, got %+v", rep1.Statistics.Usage.Cost)
	}
	assertNear(t, "t1 candidate cost still reported", rep1.Statistics.Usage.Cost.Candidate, 0.02, 1e-9)

	plain1 := s.run("compare", ids1["base"], ids1["cand"], "--change", "model")
	if plain1.exit != 0 {
		t.Fatalf("plain compare t1: %s", plain1.stderr)
	}
	if count := strings.Count(plain1.stdout, "single-trial"); count != 1 {
		t.Errorf("plain compare t1 single-trial notice count = %d, want 1:\n%s", count, plain1.stdout)
	}
	assertNoRecommendationWords(t, "plain compare t1", plain1.stdout)
}

func TestCompareBaselineStabilityHandlesUndecidedAndMixedTrials(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	suite := `{
  "version": 1,
  "evals": [
    {
      "id": 1,
      "prompt": "Undecided third trial",
      "checks": [{"name": "c1", "type": "regex", "pattern": "PASS"}]
    },
    {
      "id": 2,
      "prompt": "Already flaky plus undecided",
      "checks": [{"name": "c2", "type": "regex", "pattern": "PASS"}]
    }
  ]
}`
	s.writeSuite("evals/u.json", suite)
	cutOffEvents := []string{
		`{"type":"start","contract":1,"adapter":{"name":"scripted","version":"0.3.1"},"harness":{"name":"Replay Harness","version":"7.2.0"}}`,
		`{"type":"settings","model":"model-base","effort":"low","tools":[],"skills":[],"permissionMode":"default","invokedSkills":[]}`,
	}
	replay := s.newReplayAdapter("replay", answerEvents("PASS"), "", 0)
	replay.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"model": "model-base", "case": "u:1", "trial": 1}, "events": rawEvents(answerEventsFor("model-base", "low", "PASS")), "harnessOutput": "ok\n"},
		{"when": map[string]any{"model": "model-base", "case": "u:1", "trial": 2}, "events": rawEvents(answerEventsFor("model-base", "low", "PASS")), "harnessOutput": "ok\n"},
		{"when": map[string]any{"model": "model-base", "case": "u:1", "trial": 3}, "events": rawEvents(cutOffEvents), "harnessOutput": "cut\n"},
		{"when": map[string]any{"model": "model-base", "case": "u:2", "trial": 1}, "events": rawEvents(answerEventsFor("model-base", "low", "PASS")), "harnessOutput": "ok\n"},
		{"when": map[string]any{"model": "model-base", "case": "u:2", "trial": 2}, "events": rawEvents(answerEventsFor("model-base", "low", "FAIL")), "harnessOutput": "ok\n"},
		{"when": map[string]any{"model": "model-base", "case": "u:2", "trial": 3}, "events": rawEvents(cutOffEvents), "harnessOutput": "cut\n"},
		{"when": map[string]any{"model": "model-cand"}, "events": rawEvents(answerEventsFor("model-cand", "low", "PASS")), "harnessOutput": "ok\n"},
	}, nil)
	replay.register("replay")

	planPath := s.writePlan("plan.json", `{
  "version": 1,
  "suites": {"u": {"format": "evalspan", "file": "evals/u.json"}},
  "trials": 3,
  "targets": {
    "base": {"adapter": "replay", "model": "model-base"},
    "cand": {"adapter": "replay", "model": "model-cand"}
  }
}`)
	ran := decodeResult(t, s.runAnswering("y\n", "--json", "1", "run", planPath).stdout)
	ids := evalIDByTarget(t, ran)
	env, res := s.runJSON("compare", ids["base"], ids["cand"], "--change", "model")
	if res.exit != 0 || !env.OK {
		t.Fatalf("compare exit = %d\n%s", res.exit, res.stdout)
	}
	var rep compareStatsReport
	decodeData(t, env, &rep)
	if rep.Cases[0].Statistics.BaselineStability != nil || rep.Cases[0].Statistics.BaselineStabilityReason == nil || !strings.Contains(*rep.Cases[0].Statistics.BaselineStabilityReason, "undecided") {
		t.Errorf("u:1 (2 pass + 1 cut off) must not be labeled stable, got %v (reason %v)",
			rep.Cases[0].Statistics.BaselineStability, rep.Cases[0].Statistics.BaselineStabilityReason)
	}
	if rep.Cases[1].Statistics.BaselineStability == nil || *rep.Cases[1].Statistics.BaselineStability != "flaky" {
		t.Errorf("u:2 (1 pass + 1 fail + 1 cut off) must be labeled flaky, got %v", rep.Cases[1].Statistics.BaselineStability)
	}
}

func TestCompareStatisticsEdgeCasesLaunchesZeroCostEmptyTagsAndActivation(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	suite := `{
  "version": 1,
  "evals": [
    {
      "id": 1,
      "tags": ["act"],
      "prompt": "Use the retry skill.",
      "checks": [{"name": "load-skill", "type": "tool_used", "tool": "Skill", "min": 1}]
    },
    {
      "id": 2,
      "tags": ["act"],
      "prompt": "Do not use the retry skill.",
      "checks": [{"name": "no-skill", "type": "tool_used", "tool": "Skill", "min": 0, "max": 0}]
    }
  ]
}`
	s.writeSuite("evals/act.json", suite)

	skillEvents := func(model string, used bool, cost float64) []string {
		m, _ := json.Marshal(model)
		evs := []string{
			evStart,
			`{"type":"settings","model":` + string(m) + `,"effort":"low","tools":["Skill"],"skills":[],"permissionMode":"default","invokedSkills":[]}`,
		}
		if used {
			evs = append(evs,
				`{"type":"request","id":"r1","agent":"caller","tool":"Skill","input":{"skill":"retry"},"equivalent":{"tool":"Skill","input":{"skill":"retry"}}}`,
				`{"type":"result","request":"r1","status":"succeeded"}`,
			)
		}
		evs = append(evs,
			`{"type":"message","agent":"caller","text":"done","final":true}`,
			fmt.Sprintf(`{"type":"usage","inputTokens":50,"outputTokens":10,"cost":%g,"estimated":false}`, cost),
			`{"type":"end","status":"completed","reason":"finished","captured":true,"blindSpots":[]}`,
		)
		return evs
	}

	s.newCheckedAdapter("replay", fullCapabilitiesDescribe(""), []map[string]any{
		{"when": map[string]any{"model": "model-base", "case": "act:1"}, "events": rawEvents(skillEvents("model-base", false, 0)), "harnessOutput": "ok\n"},
		{"when": map[string]any{"model": "model-base", "case": "act:2"}, "events": rawEvents(skillEvents("model-base", true, 0)), "harnessOutput": "ok\n"},
		{"when": map[string]any{"model": "model-cand", "case": "act:1"}, "events": rawEvents(skillEvents("model-cand", true, 0.05)), "harnessOutput": "ok\n"},
		{"when": map[string]any{"model": "model-cand", "case": "act:2"}, "events": rawEvents(skillEvents("model-cand", false, 0.05)), "harnessOutput": "ok\n"},
	}, nil)

	planPath := s.writePlan("plan.json", `{
  "version": 1,
  "suites": {"act": {"format": "evalspan", "file": "evals/act.json"}},
  "trials": 2,
  "targets": {
    "base": {"adapter": "replay", "model": "model-base"},
    "cand": {"adapter": "replay", "model": "model-cand"}
  }
}`)
	ran := decodeResult(t, s.runAnswering("y\n", "--json", "1", "run", planPath).stdout)
	ids := evalIDByTarget(t, ran)

	env, res := s.runJSON("compare", ids["base"], ids["cand"], "--change", "model")
	if res.exit != 0 || !env.OK {
		t.Fatalf("compare activation exit = %d\n%s", res.exit, res.stdout)
	}
	var rep compareStatsReport
	decodeData(t, env, &rep)
	assertNear(t, "zero cost baseline", rep.Statistics.Usage.Cost.Baseline, 0.0, 1e-9)
	assertNear(t, "cand cost", rep.Statistics.Usage.Cost.Candidate, 0.05, 1e-9)
	assertNear(t, "zero->0.05 cost delta", rep.Statistics.Usage.Cost.Delta, 0.05, 1e-9)
	if rep.Statistics.Usage.Cost.Estimated == nil || *rep.Statistics.Usage.Cost.Estimated {
		t.Errorf("zero->0.05 cost estimated = %v, want false", rep.Statistics.Usage.Cost.Estimated)
	}

	var actCmp struct {
		Baseline struct {
			FalseNegatives   int      `json:"falseNegatives"`
			FalsePositives   int      `json:"falsePositives"`
			Recall           *float64 `json:"recall"`
			FalseTriggerRate *float64 `json:"falseTriggerRate"`
		} `json:"baseline"`
		Candidate struct {
			TruePositives    int      `json:"truePositives"`
			TrueNegatives    int      `json:"trueNegatives"`
			Precision        *float64 `json:"precision"`
			Recall           *float64 `json:"recall"`
			F1               *float64 `json:"f1"`
			FalseTriggerRate *float64 `json:"falseTriggerRate"`
		} `json:"candidate"`
		RecallDelta           *float64 `json:"recallDelta"`
		FalseTriggerRateDelta *float64 `json:"falseTriggerRateDelta"`
	}
	if err := json.Unmarshal(rep.Statistics.Activation, &actCmp); err != nil {
		t.Fatalf("decode activation comparison: %v\n%s", err, rep.Statistics.Activation)
	}
	if actCmp.Baseline.FalseNegatives != 2 || actCmp.Baseline.FalsePositives != 2 || actCmp.Candidate.TruePositives != 2 || actCmp.Candidate.TrueNegatives != 2 {
		t.Errorf("activation counts = %+v", actCmp)
	}
	assertNear(t, "activation recallDelta", actCmp.RecallDelta, 1.0, 1e-6)
	assertNear(t, "activation falseTriggerRateDelta", actCmp.FalseTriggerRateDelta, -1.0, 1e-6)

	plainAct := s.run("compare", ids["base"], ids["cand"], "--change", "model")
	if plainAct.exit != 0 {
		t.Fatalf("plain activation compare: %s", plainAct.stderr)
	}
	for _, want := range []string{"TP=0, FN=2, TN=0, FP=2", "TP=2, FN=0, TN=2, FP=0", "inconclusive=0"} {
		if !strings.Contains(plainAct.stdout, want) {
			t.Errorf("plain activation compare missing %q:\n%s", want, plainAct.stdout)
		}
	}

	emptyEnv, emptyRes := s.runJSON("compare", ids["base"], ids["cand"], "--change", "model", "--tag", "nonexistent")
	if emptyRes.exit != 0 || !emptyEnv.OK {
		t.Fatalf("empty tag compare: %s", emptyRes.stdout)
	}
	var emptyRep compareStatsReport
	decodeData(t, emptyEnv, &emptyRep)
	assertNilWithReason(t, "empty tag delta passRate", emptyRep.Statistics.Delta.PassRate, emptyRep.Statistics.Delta.PassRateReason, "no compared cases")
	if emptyRep.Statistics.Usage.InputTokens.UnknownReason == nil || *emptyRep.Statistics.Usage.InputTokens.UnknownReason != "no compared cases" {
		t.Errorf("empty tag usage reason = %v", emptyRep.Statistics.Usage.InputTokens.UnknownReason)
	}

	launchesPath := filepath.Join(ran.Folder, "launches.jsonl")
	origLaunches, err := os.ReadFile(launchesPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(launchesPath); err != nil {
		t.Fatal(err)
	}
	noLaunchEnv, noLaunchRes := s.runJSON("compare", ids["base"], ids["cand"], "--change", "model")
	if noLaunchRes.exit != 0 || !noLaunchEnv.OK {
		t.Fatalf("compare without launches.jsonl: %s", noLaunchRes.stdout)
	}
	var noLaunchRep compareStatsReport
	decodeData(t, noLaunchEnv, &noLaunchRep)
	if noLaunchRep.Statistics.Usage.WallTimeSeconds.Delta != nil || noLaunchRep.Statistics.Usage.WallTimeSeconds.UnknownReason == nil {
		t.Errorf("missing launches.jsonl wallTimeSeconds = %+v, want nil with reason", noLaunchRep.Statistics.Usage.WallTimeSeconds)
	}

	if err := os.WriteFile(launchesPath, []byte("{corrupt\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	badEnv, badRes := s.runJSON("compare", ids["base"], ids["cand"], "--change", "model")
	expectError(t, badEnv, badRes, 6, "batch_unreadable")

	deterministicLaunches := strings.Join([]string{
		`{"setup":1,"attempt":1,"phase":"starting","target":"base","adapter":"replay","case":"act:1","trial":1,"time":"2026-01-01T00:00:00Z"}`,
		`{"setup":1,"attempt":1,"phase":"finished","target":"base","adapter":"replay","case":"act:1","trial":1,"time":"2026-01-01T00:00:01Z","exitCode":0}`,
		`{"setup":2,"attempt":2,"phase":"starting","target":"base","adapter":"replay","case":"act:1","trial":2,"time":"2026-01-01T00:00:02Z"}`,
		`{"setup":2,"attempt":2,"phase":"finished","target":"base","adapter":"replay","case":"act:1","trial":2,"time":"2026-01-01T00:00:03Z","exitCode":0}`,
		`{"setup":3,"attempt":3,"phase":"starting","target":"base","adapter":"replay","case":"act:2","trial":1,"time":"2026-01-01T00:00:04Z"}`,
		`{"setup":3,"attempt":3,"phase":"finished","target":"base","adapter":"replay","case":"act:2","trial":1,"time":"2026-01-01T00:00:05Z","exitCode":0}`,
		`{"setup":4,"attempt":4,"phase":"starting","target":"base","adapter":"replay","case":"act:2","trial":2,"time":"2026-01-01T00:00:06Z"}`,
		`{"setup":4,"attempt":4,"phase":"finished","target":"base","adapter":"replay","case":"act:2","trial":2,"time":"2026-01-01T00:00:07Z","exitCode":0}`,
		`{"setup":5,"attempt":5,"phase":"starting","target":"cand","adapter":"replay","case":"act:1","trial":1,"time":"2026-01-01T00:00:10Z"}`,
		`{"setup":5,"attempt":5,"phase":"finished","target":"cand","adapter":"replay","case":"act:1","trial":1,"time":"2026-01-01T00:00:12.5Z","exitCode":0}`,
		`{"setup":6,"attempt":6,"phase":"starting","target":"cand","adapter":"replay","case":"act:1","trial":2,"time":"2026-01-01T00:00:15Z"}`,
		`{"setup":6,"attempt":6,"phase":"finished","target":"cand","adapter":"replay","case":"act:1","trial":2,"time":"2026-01-01T00:00:17.5Z","exitCode":0}`,
		`{"setup":7,"attempt":7,"phase":"starting","target":"cand","adapter":"replay","case":"act:2","trial":1,"time":"2026-01-01T00:00:20Z"}`,
		`{"setup":7,"attempt":7,"phase":"finished","target":"cand","adapter":"replay","case":"act:2","trial":1,"time":"2026-01-01T00:00:22.5Z","exitCode":0}`,
		`{"setup":8,"attempt":8,"phase":"starting","target":"cand","adapter":"replay","case":"act:2","trial":2,"time":"2026-01-01T00:00:25Z"}`,
		`{"setup":8,"attempt":8,"phase":"finished","target":"cand","adapter":"replay","case":"act:2","trial":2,"time":"2026-01-01T00:00:27.5Z","exitCode":0}`,
	}, "\n") + "\n"
	if err := os.WriteFile(launchesPath, []byte(deterministicLaunches), 0o600); err != nil {
		t.Fatal(err)
	}
	detEnv, detRes := s.runJSON("compare", ids["base"], ids["cand"], "--change", "model")
	if detRes.exit != 0 || !detEnv.OK {
		t.Fatalf("deterministic wall-time compare: %s", detRes.stdout)
	}
	var detRep compareStatsReport
	decodeData(t, detEnv, &detRep)
	assertNear(t, "deterministic wallTime baseline", detRep.Statistics.Usage.WallTimeSeconds.Baseline, 1.0, 1e-6)
	assertNear(t, "deterministic wallTime candidate", detRep.Statistics.Usage.WallTimeSeconds.Candidate, 2.5, 1e-6)
	assertNear(t, "deterministic wallTime delta", detRep.Statistics.Usage.WallTimeSeconds.Delta, 1.5, 1e-6)
	assertNear(t, "deterministic wallTime totalDelta", detRep.Statistics.Usage.WallTimeSeconds.TotalDelta, 6.0, 1e-6)

	revDetEnv, revDetRes := s.runJSON("compare", ids["cand"], ids["base"], "--change", "model")
	if revDetRes.exit != 0 || !revDetEnv.OK {
		t.Fatalf("reverse deterministic wall-time compare: %s", revDetRes.stdout)
	}
	var revDetRep compareStatsReport
	decodeData(t, revDetEnv, &revDetRep)
	assertNear(t, "reverse deterministic wallTime delta", revDetRep.Statistics.Usage.WallTimeSeconds.Delta, -1.5, 1e-6)

	skewedLaunches := strings.Replace(deterministicLaunches, `"2026-01-01T00:00:01Z"`, `"2025-12-31T23:59:59Z"`, 1)
	if err := os.WriteFile(launchesPath, []byte(skewedLaunches), 0o600); err != nil {
		t.Fatal(err)
	}
	skewEnv, skewRes := s.runJSON("compare", ids["base"], ids["cand"], "--change", "model")
	if skewRes.exit != 0 || !skewEnv.OK {
		t.Fatalf("clock-skew wall-time compare: %s", skewRes.stdout)
	}
	var skewRep compareStatsReport
	decodeData(t, skewEnv, &skewRep)
	if skewRep.Statistics.Usage.WallTimeSeconds.Baseline != nil || skewRep.Statistics.Usage.WallTimeSeconds.Delta != nil || skewRep.Statistics.Usage.WallTimeSeconds.UnknownReason == nil {
		t.Errorf("clock-skew wallTimeSeconds = %+v, want nil with unknownReason", skewRep.Statistics.Usage.WallTimeSeconds)
	}

	if err := os.WriteFile(launchesPath, origLaunches, 0o600); err != nil {
		t.Fatal(err)
	}
	truncatedLaunches := append(slices.Clone(origLaunches), []byte(`{"setup":9,"attempt":9,"phase":"starting"`)...)
	if err := os.WriteFile(launchesPath, truncatedLaunches, 0o600); err != nil {
		t.Fatal(err)
	}
	truncEnv, truncRes := s.runJSON("compare", ids["base"], ids["cand"], "--change", "model")
	if truncRes.exit != 0 || !truncEnv.OK {
		t.Fatalf("compare with truncated last launches.jsonl line: %s", truncRes.stdout)
	}
	if !strings.Contains(string(truncEnv.Warnings), "launches.jsonl") {
		t.Errorf("compare with truncated launches.jsonl line missing warning: %s", truncEnv.Warnings)
	}
	if err := os.WriteFile(launchesPath, origLaunches, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestCompareJointlyDecidedDeltasAndMismatchedTrialTotalDelta(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	suite := `{
  "version": 1,
  "evals": [
    {
      "id": 1,
      "tags": ["g"],
      "prompt": "Case A",
      "checks": [{"name": "c1", "type": "regex", "pattern": "PASS"}]
    },
    {
      "id": 2,
      "tags": ["g"],
      "prompt": "Case B",
      "checks": [{"name": "c2", "type": "regex", "pattern": "PASS"}]
    }
  ]
}`
	s.writeSuite("evals/asym.json", suite)
	cutOffCand := []string{
		`{"type":"start","contract":1,"adapter":{"name":"scripted","version":"0.3.1"},"harness":{"name":"Replay Harness","version":"7.2.0"}}`,
		`{"type":"settings","model":"model-cand","effort":"low","tools":[],"skills":[],"permissionMode":"default","invokedSkills":[]}`,
	}
	replay := s.newReplayAdapter("replay", answerEvents("FAIL"), "", 0)
	replay.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"model": "model-base", "case": "a:1"}, "events": rawEvents(usageEventsFor("model-base", "PASS", 50, 10, floatPtr(0.01), boolPtr(false))), "harnessOutput": "ok\n"},
		{"when": map[string]any{"model": "model-base", "case": "a:2"}, "events": rawEvents(usageEventsFor("model-base", "FAIL", 50, 10, floatPtr(0.01), boolPtr(false))), "harnessOutput": "ok\n"},
		{"when": map[string]any{"model": "model-cand", "case": "a:1", "trial": 1}, "events": rawEvents(usageEventsFor("model-cand", "PASS", 50, 10, floatPtr(0.01), boolPtr(false))), "harnessOutput": "ok\n"},
		{"when": map[string]any{"model": "model-cand", "case": "a:1", "trial": 2}, "events": rawEvents(usageEventsFor("model-cand", "PASS", 50, 10, floatPtr(0.01), boolPtr(false))), "harnessOutput": "ok\n"},
		{"when": map[string]any{"model": "model-cand", "case": "a:1", "trial": 3}, "events": rawEvents(usageEventsFor("other-model", "PASS", 50, 10, floatPtr(0.01), boolPtr(false))), "harnessOutput": "ok\n"},
		{"when": map[string]any{"model": "model-cand", "case": "a:2"}, "events": rawEvents(cutOffCand), "harnessOutput": "cut\n"},
	}, nil)
	replay.register("replay")

	planPath := s.writePlan("plan.json", `{
  "version": 1,
  "suites": {"a": {"format": "evalspan", "file": "evals/asym.json"}},
  "trials": 3,
  "targets": {
    "base": {"adapter": "replay", "model": "model-base"},
    "cand": {"adapter": "replay", "model": "model-cand"}
  }
}`)
	ran := decodeResult(t, s.runAnswering("y\n", "--json", "1", "run", planPath).stdout)
	ids := evalIDByTarget(t, ran)
	env, res := s.runJSON("compare", ids["base"], ids["cand"], "--change", "model")
	if res.exit != 0 || !env.OK {
		t.Fatalf("asymmetric compare: %s", res.stdout)
	}
	var rep compareStatsReport
	decodeData(t, env, &rep)
	assertNear(t, "asymmetric suite delta passRate (jointly decided {a:1})", rep.Statistics.Delta.PassRate, 0.0, 1e-6)
	assertNear(t, "asymmetric suite delta passAll (jointly decided {a:1})", rep.Statistics.Delta.PassAll, 0.0, 1e-6)
	assertNear(t, "asymmetric suite delta passAny (jointly decided {a:1})", rep.Statistics.Delta.PassAny, 0.0, 1e-6)
	if rep.Statistics.Delta.K == nil || *rep.Statistics.Delta.K != 2 {
		t.Errorf("asymmetric suite delta k = %v, want 2", rep.Statistics.Delta.K)
	}
	assertNear(t, "asymmetric tag g delta passRate", rep.Statistics.Tags[0].Delta.PassRate, 0.0, 1e-6)

	s2 := newSandbox(t)
	s2.writeSuite("evals/one.json", oneCaseSuite)
	r2 := s2.newReplayAdapter("replay", answerEvents("Port Amsel"), "", 0)
	r2.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"model": "model-base"}, "events": rawEvents(usageEventsFor("model-base", "Port Amsel", 50, 10, floatPtr(0.01), boolPtr(false))), "harnessOutput": "ok\n"},
		{"when": map[string]any{"model": "model-cand", "trial": 1}, "events": rawEvents(usageEventsFor("model-cand", "Port Amsel", 50, 10, floatPtr(0.01), boolPtr(false))), "harnessOutput": "ok\n"},
		{"when": map[string]any{"model": "model-cand", "trial": 2}, "events": rawEvents(usageEventsFor("model-cand", "Port Amsel", 50, 10, floatPtr(0.01), boolPtr(false))), "harnessOutput": "ok\n"},
		{"when": map[string]any{"model": "model-cand", "trial": 3}, "events": rawEvents(usageEventsFor("wrong-model", "Port Amsel", 50, 10, floatPtr(0.01), boolPtr(false))), "harnessOutput": "ok\n"},
	}, nil)
	r2.register("replay")
	p2 := s2.writePlan("p2.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "evals/one.json"}},
  "trials": 3,
  "targets": {
    "base": {"adapter": "replay", "model": "model-base"},
    "cand": {"adapter": "replay", "model": "model-cand"}
  }
}`)
	ran2 := decodeResult(t, s2.runAnswering("y\n", "--json", "1", "run", p2).stdout)
	ids2 := evalIDByTarget(t, ran2)
	env2, res2 := s2.runJSON("compare", ids2["base"], ids2["cand"], "--change", "model")
	if res2.exit != 0 || !env2.OK {
		t.Fatalf("mismatched trial count compare: %s", res2.stdout)
	}
	var rep2 compareStatsReport
	decodeData(t, env2, &rep2)
	assertNear(t, "mismatched trials per-trial inputTokens delta", rep2.Statistics.Usage.InputTokens.Delta, 0.0, 1e-6)
	if rep2.Statistics.Usage.InputTokens.TotalDelta != nil {
		t.Errorf("mismatched countable trial counts must leave totalDelta nil, got %v", *rep2.Statistics.Usage.InputTokens.TotalDelta)
	}
	if rep2.Statistics.Usage.Cost.TotalDelta != nil {
		t.Errorf("mismatched countable trial counts must leave cost totalDelta nil, got %v", *rep2.Statistics.Usage.Cost.TotalDelta)
	}
}

func TestCompareStatisticsIncompleteUsageOverflowLaunchesAndFormatting(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeSuite("evals/one.json", oneCaseSuite)
	cutOffWithUsage := []string{
		`{"type":"start","contract":1,"adapter":{"name":"scripted","version":"0.3.1"},"harness":{"name":"Replay Harness","version":"7.2.0"}}`,
		`{"type":"settings","model":"model-cut","effort":"low","tools":[],"skills":[],"permissionMode":"default","invokedSkills":[]}`,
		`{"type":"message","agent":"caller","text":"Port Amsel","final":true}`,
		`{"type":"usage","inputTokens":10,"outputTokens":5,"cost":0.01,"estimated":false}`,
	}
	replay := s.newReplayAdapter("replay", answerEvents("Port Amsel"), "", 0)
	replay.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"model": "model-base"}, "events": rawEvents(usageEventsFor("model-base", "Port Amsel", 1000, 500, floatPtr(1.0), boolPtr(false))), "harnessOutput": "ok\n"},
		{"when": map[string]any{"model": "model-ok"}, "events": rawEvents(usageEventsFor("model-ok", "Port Amsel", 1000, 500, floatPtr(1.0), boolPtr(false))), "harnessOutput": "ok\n"},
		{"when": map[string]any{"model": "model-cut", "trial": 1}, "events": rawEvents(usageEventsFor("model-cut", "Port Amsel", 1000, 500, floatPtr(1.0), boolPtr(false))), "harnessOutput": "ok\n"},
		{"when": map[string]any{"model": "model-cut", "trial": 2}, "events": rawEvents(cutOffWithUsage), "harnessOutput": ""},
		{"when": map[string]any{"model": "model-huge-a"}, "events": rawEvents(usageEventsFor("model-huge-a", "Port Amsel", 10, 5, floatPtr(1e308), boolPtr(false))), "harnessOutput": "ok\n"},
		{"when": map[string]any{"model": "model-huge-b"}, "events": rawEvents(usageEventsFor("model-huge-b", "Port Amsel", 10, 5, floatPtr(1e308), boolPtr(false))), "harnessOutput": "ok\n"},
	}, nil)
	replay.register("replay")

	planPath := s.writePlan("plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "evals/one.json"}},
  "trials": 2,
  "targets": {
    "base": {"adapter": "replay", "model": "model-base"},
    "ok": {"adapter": "replay", "model": "model-ok"},
    "cut": {"adapter": "replay", "model": "model-cut"},
    "hugeA": {"adapter": "replay", "model": "model-huge-a"},
    "hugeB": {"adapter": "replay", "model": "model-huge-b"}
  },
  "comparisons": [
    {"baseline": "base", "candidate": "ok", "change": "model"}
  ]
}`)
	ran := decodeResult(t, s.runAnswering("y\n", "--json", "1", "run", planPath).stdout)
	ids := evalIDByTarget(t, ran)

	cutEnv, cutRes := s.runJSON("compare", ids["base"], ids["cut"], "--change", "model")
	if cutRes.exit != 0 || !cutEnv.OK {
		t.Fatalf("compare with cut-off partial usage: %s", cutRes.stdout)
	}
	var cutRep compareStatsReport
	decodeData(t, cutEnv, &cutRep)
	for _, metric := range []struct {
		name string
		m    usageMetricDeltaJSON
	}{
		{"inputTokens", cutRep.Statistics.Usage.InputTokens},
		{"outputTokens", cutRep.Statistics.Usage.OutputTokens},
		{"wallTimeSeconds", cutRep.Statistics.Usage.WallTimeSeconds},
		{"cost", cutRep.Statistics.Usage.Cost},
	} {
		if metric.m.Delta != nil || metric.m.Candidate != nil || metric.m.UnknownReason == nil || *metric.m.UnknownReason == "" {
			t.Errorf("cut-off partial %s must be unknown with reason, got %+v", metric.name, metric.m)
		}
	}

	okEnv, okRes := s.runJSON("compare", ids["base"], ids["ok"], "--change", "model")
	if okRes.exit != 0 || !okEnv.OK {
		t.Fatalf("control completed usage compare: %s", okRes.stdout)
	}
	var okRep compareStatsReport
	decodeData(t, okEnv, &okRep)
	assertNear(t, "control inputTokens delta", okRep.Statistics.Usage.InputTokens.Delta, 0.0, 1e-6)
	assertNear(t, "control cost delta", okRep.Statistics.Usage.Cost.Delta, 0.0, 1e-9)

	hugeEnv, hugeRes := s.runJSON("compare", ids["hugeA"], ids["hugeB"], "--change", "model")
	if hugeRes.exit != 0 || !hugeEnv.OK {
		t.Fatalf("overflow cost compare --json 1 failed: exit %d\n%s\n%s", hugeRes.exit, hugeRes.stdout, hugeRes.stderr)
	}
	var hugeRep compareStatsReport
	decodeData(t, hugeEnv, &hugeRep)
	if hugeRep.Statistics.Usage.Cost.Delta != nil || hugeRep.Statistics.Usage.Cost.UnknownReason == nil || !strings.Contains(*hugeRep.Statistics.Usage.Cost.UnknownReason, "representable") {
		t.Errorf("overflow cost = %+v, want nil with overflow reason", hugeRep.Statistics.Usage.Cost)
	}
	hugePlain := s.run("compare", ids["hugeA"], ids["hugeB"], "--change", "model")
	if hugePlain.exit != 0 || strings.Contains(hugePlain.stdout, "Inf") || strings.Contains(hugePlain.stdout, "NaN") {
		t.Errorf("overflow plain compare contains Inf/NaN or failed:\n%s", hugePlain.stdout)
	}

	launchesPath := filepath.Join(ran.Folder, "launches.jsonl")
	origLaunches, err := os.ReadFile(launchesPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(launchesPath, append(slices.Clone(origLaunches), []byte("corrupt\n")...), 0o600); err != nil {
		t.Fatal(err)
	}
	showEnv, showRes := s.runJSON("show", ran.Batch)
	if showRes.exit != 0 || !showEnv.OK {
		t.Fatalf("show on batch with comparisons must not fail on corrupt launches.jsonl: exit %d\n%s", showRes.exit, showRes.stdout)
	}
	badCmpEnv, badCmpRes := s.runJSON("compare", ids["base"], ids["ok"], "--change", "model")
	expectError(t, badCmpEnv, badCmpRes, 6, "batch_unreadable")
	if err := os.WriteFile(launchesPath, origLaunches, 0o600); err != nil {
		t.Fatal(err)
	}

	planB := s.writePlan("planB.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "evals/one.json"}},
  "trials": 2,
  "targets": {"ok": {"adapter": "replay", "model": "model-ok"}}
}`)
	ranB := decodeResult(t, s.runAnswering("y\n", "--json", "1", "run", planB).stdout)
	idsB := evalIDByTarget(t, ranB)
	launchesB := filepath.Join(ranB.Folder, "launches.jsonl")
	origLaunchesB, err := os.ReadFile(launchesB)
	if err != nil {
		t.Fatal(err)
	}
	truncLine := []byte(`{"setup":99,"attempt":99,"phase":"starting"`)
	if err := os.WriteFile(launchesPath, append(slices.Clone(origLaunches), truncLine...), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(launchesB, append(slices.Clone(origLaunchesB), truncLine...), 0o600); err != nil {
		t.Fatal(err)
	}
	crossEnv, crossRes := s.runJSON("compare", ids["base"], idsB["ok"], "--change", "model")
	if crossRes.exit != 0 || !crossEnv.OK {
		t.Fatalf("cross-batch truncated launches compare: %s", crossRes.stdout)
	}
	var crossWarnings []string
	if err := json.Unmarshal(crossEnv.Warnings, &crossWarnings); err != nil {
		t.Fatalf("decode cross warnings: %v", err)
	}
	if len(crossWarnings) != 2 || !strings.Contains(strings.Join(crossWarnings, "\n"), ran.Batch) || !strings.Contains(strings.Join(crossWarnings, "\n"), ranB.Batch) {
		t.Errorf("cross-batch truncated warnings = %q, want 2 warnings naming %s and %s", crossWarnings, ran.Batch, ranB.Batch)
	}

	s3 := newSandbox(t)
	s3.writeSuite("evals/sev.json", `{
  "version": 1,
  "evals": [
    {"id": 1, "tags": ["small"], "prompt": "P1", "checks": [{"name": "ok", "type": "regex", "pattern": "OK"}]},
    {"id": 2, "tags": ["drop"], "prompt": "P2", "checks": [{"name": "ok", "type": "regex", "pattern": "OK"}]}
  ]
}`)
	r3 := s3.newReplayAdapter("replay", answerEvents("NO"), "", 0)
	r3.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"model": "m-base", "case": "sev:1"}, "events": rawEvents(answerEventsFor("m-base", "low", "NO")), "harnessOutput": "ok\n"},
		{"when": map[string]any{"model": "m-base", "case": "sev:2"}, "events": rawEvents(answerEventsFor("m-base", "low", "OK")), "harnessOutput": "ok\n"},
		{"when": map[string]any{"model": "m-cand", "case": "sev:1", "trial": 1}, "events": rawEvents(answerEventsFor("m-cand", "low", "OK")), "harnessOutput": "ok\n"},
		{"when": map[string]any{"model": "m-cand", "case": "sev:1"}, "events": rawEvents(answerEventsFor("m-cand", "low", "NO")), "harnessOutput": "ok\n"},
		{"when": map[string]any{"model": "m-cand", "case": "sev:2", "trial": 1}, "events": rawEvents(answerEventsFor("m-cand", "low", "OK")), "harnessOutput": "ok\n"},
		{"when": map[string]any{"model": "m-cand", "case": "sev:2"}, "events": rawEvents(answerEventsFor("m-cand", "low", "NO")), "harnessOutput": "ok\n"},
	}, nil)
	r3.register("replay")
	p3 := s3.writePlan("p3.json", `{
  "version": 1,
  "suites": {"sev": {"format": "evalspan", "file": "evals/sev.json"}},
  "trials": 7,
  "targets": {
    "base": {"adapter": "replay", "model": "m-base"},
    "cand": {"adapter": "replay", "model": "m-cand"}
  }
}`)
	ran3 := decodeResult(t, s3.runAnswering("y\n", "--json", "1", "run", p3).stdout)
	ids3 := evalIDByTarget(t, ran3)
	smallTxt := s3.run("compare", ids3["base"], ids3["cand"], "--change", "model", "--tag", "small")
	revTxt := s3.run("compare", ids3["cand"], ids3["base"], "--change", "model", "--tag", "small")
	dropTxt := s3.run("compare", ids3["base"], ids3["cand"], "--change", "model", "--tag", "drop")
	if !strings.Contains(smallTxt.stdout, "passAll(pass^7)=>0") {
		t.Errorf("small positive delta formatting:\n%s", smallTxt.stdout)
	}
	if !strings.Contains(revTxt.stdout, "passAll(pass^7)=<0") {
		t.Errorf("small negative delta formatting:\n%s", revTxt.stdout)
	}
	if !strings.Contains(dropTxt.stdout, "passAll(pass^7)=>-1") {
		t.Errorf("near -1 delta formatting:\n%s", dropTxt.stdout)
	}
	for _, out := range []string{smallTxt.stdout, revTxt.stdout, dropTxt.stdout} {
		for _, bad := range []string{"+>0", "->0", "+<1", "-<1"} {
			if strings.Contains(out, bad) {
				t.Errorf("plain compare output contains malformed delta %q:\n%s", bad, out)
			}
		}
	}

	s4 := newSandbox(t)
	s4.writeSuite("evals/icc.json", `{
  "version": 1,
  "evals": [
    {"id": 1, "prompt": "C1", "checks": [{"name": "ok", "type": "regex", "pattern": "OK"}]},
    {"id": 2, "prompt": "C2", "checks": [{"name": "ok", "type": "regex", "pattern": "OK"}]},
    {"id": 3, "prompt": "C3", "checks": [{"name": "ok", "type": "regex", "pattern": "OK"}]}
  ]
}`)
	cutCand := []string{
		`{"type":"start","contract":1,"adapter":{"name":"scripted","version":"0.3.1"},"harness":{"name":"Replay Harness","version":"7.2.0"}}`,
		`{"type":"settings","model":"m-cand","effort":"low","tools":[],"skills":[],"permissionMode":"default","invokedSkills":[]}`,
	}
	r4 := s4.newReplayAdapter("replay", answerEvents("NO"), "", 0)
	r4.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"model": "m-base", "case": "icc:1"}, "events": rawEvents(answerEventsFor("m-base", "low", "OK")), "harnessOutput": "ok\n"},
		{"when": map[string]any{"model": "m-base", "case": "icc:2"}, "events": rawEvents(answerEventsFor("m-base", "low", "NO")), "harnessOutput": "ok\n"},
		{"when": map[string]any{"model": "m-base", "case": "icc:3", "trial": 1}, "events": rawEvents(answerEventsFor("m-base", "low", "OK")), "harnessOutput": "ok\n"},
		{"when": map[string]any{"model": "m-base", "case": "icc:3"}, "events": rawEvents(answerEventsFor("m-base", "low", "NO")), "harnessOutput": "ok\n"},
		{"when": map[string]any{"model": "m-cand", "case": "icc:1"}, "events": rawEvents(answerEventsFor("m-cand", "low", "OK")), "harnessOutput": "ok\n"},
		{"when": map[string]any{"model": "m-cand", "case": "icc:2"}, "events": rawEvents(answerEventsFor("m-cand", "low", "NO")), "harnessOutput": "ok\n"},
		{"when": map[string]any{"model": "m-cand", "case": "icc:3"}, "events": rawEvents(cutCand), "harnessOutput": ""},
	}, nil)
	r4.register("replay")
	p4 := s4.writePlan("p4.json", `{
  "version": 1,
  "suites": {"icc": {"format": "evalspan", "file": "evals/icc.json"}},
  "trials": 3,
  "targets": {
    "base": {"adapter": "replay", "model": "m-base"},
    "cand": {"adapter": "replay", "model": "m-cand"}
  }
}`)
	ran4 := decodeResult(t, s4.runAnswering("y\n", "--json", "1", "run", p4).stdout)
	ids4 := evalIDByTarget(t, ran4)
	iccEnv, iccRes := s4.runJSON("compare", ids4["base"], ids4["cand"], "--change", "model")
	if iccRes.exit != 0 || !iccEnv.OK {
		t.Fatalf("joint ICC compare: %s", iccRes.stdout)
	}
	var iccRep compareStatsReport
	decodeData(t, iccEnv, &iccRep)
	if iccRep.Statistics.Baseline.Consistency == nil || *iccRep.Statistics.Baseline.Consistency >= 0.99 {
		t.Errorf("baseline consistency over all 3 cases should be < 1, got %v", iccRep.Statistics.Baseline.Consistency)
	}
	assertNear(t, "joint delta consistency over {icc:1, icc:2}", iccRep.Statistics.Delta.Consistency, 0.0, 1e-6)
}
