package e2e

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type credibleIntervalJSON struct {
	Level  float64 `json:"level"`
	Lower  float64 `json:"lower"`
	Upper  float64 `json:"upper"`
	Method string  `json:"method"`
}

type reliabilityStatsJSON struct {
	Trials          int                   `json:"trials"`
	DecidedTrials   int                   `json:"decidedTrials"`
	PassedTrials    int                   `json:"passedTrials"`
	FailedTrials    int                   `json:"failedTrials"`
	UndecidedTrials int                   `json:"undecidedTrials"`
	SetAsideTrials  int                   `json:"setAsideTrials"`
	K               *int                  `json:"k"`
	PassRate        *float64              `json:"passRate"`
	PassRateCI      *credibleIntervalJSON `json:"passRateCI"`
	PassRateReason  *string               `json:"passRateReason"`
	PassAll         *float64              `json:"passAll"`
	PassAllReason   *string               `json:"passAllReason"`
	PassAny         *float64              `json:"passAny"`
	PassAnyReason   *string               `json:"passAnyReason"`
}

type flatSuiteSummaryStatsJSON struct {
	CaseCount        int `json:"caseCount"`
	DecidedCaseCount int `json:"decidedCaseCount"`
	reliabilityStatsJSON
	Consistency       *float64 `json:"consistency"`
	ConsistencyReason *string  `json:"consistencyReason"`
}

type caseStatsJSON struct {
	Case     string   `json:"case"`
	CaseName string   `json:"caseName"`
	Tags     []string `json:"tags"`
	reliabilityStatsJSON
}

type tagStatsJSON struct {
	Tag              string `json:"tag"`
	CaseCount        int    `json:"caseCount"`
	DecidedCaseCount int    `json:"decidedCaseCount"`
	reliabilityStatsJSON
}

type evaluationStatisticsJSON struct {
	Suite             flatSuiteSummaryStatsJSON `json:"suite"`
	Cases             []caseStatsJSON           `json:"cases"`
	Tags              []tagStatsJSON            `json:"tags"`
	SingleTrialNotice *string                   `json:"singleTrialNotice"`
}

func assertNear(t *testing.T, name string, got *float64, want, tol float64) {
	t.Helper()
	if got == nil {
		t.Fatalf("%s = nil, want %.6f", name, want)
	}
	if math.Abs(*got-want) > tol {
		t.Errorf("%s = %.8f, want %.8f (tol %.1e)", name, *got, want, tol)
	}
}

func assertCI(t *testing.T, name string, got *credibleIntervalJSON, wantLow, wantHigh, tol float64) {
	t.Helper()
	if got == nil {
		t.Fatalf("%s = nil, want [%.6f, %.6f]", name, wantLow, wantHigh)
	}
	if got.Level != 0.95 {
		t.Errorf("%s.level = %v, want 0.95", name, got.Level)
	}
	if got.Method != "bayesian-dirichlet-categorical" {
		t.Errorf("%s.method = %q, want bayesian-dirichlet-categorical", name, got.Method)
	}
	if math.Abs(got.Lower-wantLow) > tol || math.Abs(got.Upper-wantHigh) > tol {
		t.Errorf("%s = [%.6f, %.6f], want [%.6f, %.6f] (tol %.1e)", name, got.Lower, got.Upper, wantLow, wantHigh, tol)
	}
}

func assertNilWithReason(t *testing.T, name string, got *float64, reason *string, wantReason string) {
	t.Helper()
	if got != nil {
		t.Errorf("%s = %v, want nil", name, *got)
	}
	if reason == nil || *reason != wantReason {
		gotStr := "<nil>"
		if reason != nil {
			gotStr = *reason
		}
		t.Errorf("%s reason = %q, want %q", name, gotStr, wantReason)
	}
}

func jsonKeys(t *testing.T, raw json.RawMessage) []string {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("unmarshal object keys: %v\n%s", err, raw)
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func assertNoRecommendationWords(t *testing.T, label, text string) {
	t.Helper()
	lower := strings.ToLower(text)
	for _, banned := range []string{"winner", "recommend", "adopt", "hold"} {
		if strings.Contains(lower, banned) {
			t.Errorf("%s contains forbidden advice word %q:\n%s", label, banned, text)
		}
	}
}

func TestShowStatisticsMultiTrialReliabilityIntervalsAndICC(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	suite := `{
  "version": 1,
  "evals": [
    {
      "id": 1,
      "name": "stable pass",
      "tags": ["geo", "smoke"],
      "prompt": "Capital of Veloria?",
      "checks": [{"name": "capital", "type": "regex", "pattern": "Port Amsel"}]
    },
    {
      "id": 2,
      "name": "stable fail",
      "tags": ["geo"],
      "prompt": "River of Veloria?",
      "checks": [{"name": "river", "type": "regex", "pattern": "River Sol"}]
    },
    {
      "id": 3,
      "name": "flaky case",
      "tags": ["hydro"],
      "prompt": "Harbor of Veloria?",
      "checks": [{"name": "harbor", "type": "regex", "pattern": "Bay Mire"}]
    }
  ]
}`
	s.writeSuite("evals/geo.json", suite)

	replay := s.newReplayAdapter("replay", answerEvents("wrong"), "", 0)
	replay.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"case": "geo:1"}, "events": rawEvents(answerEvents("Port Amsel")), "harnessOutput": "ok\n"},
		{"when": map[string]any{"case": "geo:2"}, "events": rawEvents(answerEvents("Wrong")), "harnessOutput": "ok\n"},
		{"when": map[string]any{"case": "geo:3", "trial": 1}, "events": rawEvents(answerEvents("Bay Mire")), "harnessOutput": "ok\n"},
		{"when": map[string]any{"case": "geo:3", "trial": 2}, "events": rawEvents(answerEvents("Bay Mire")), "harnessOutput": "ok\n"},
		{"when": map[string]any{"case": "geo:3", "trial": 3}, "events": rawEvents(answerEvents("Wrong")), "harnessOutput": "ok\n"},
	}, map[string]any{"events": rawEvents(answerEvents("Wrong")), "harnessOutput": "ok\n"})
	replay.register("replay")

	planPath := s.writePlan("plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
  "trials": 3,
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1"}}
}`)

	res := s.runAnswering("y\n", "--json", "1", "run", planPath)
	if res.exit != 1 {
		t.Fatalf("run exit = %d, want 1\n%s%s", res.exit, res.stdout, res.stderr)
	}
	ran := decodeResult(t, res.stdout)
	runsBefore := replay.runs()

	showEnv, showRes := s.runJSON("show", ran.Batch)
	if showRes.exit != 0 || !showEnv.OK {
		t.Fatalf("show batch: exit %d\n%s%s", showRes.exit, showRes.stdout, showRes.stderr)
	}
	var batchView struct {
		Evaluations []struct {
			ID         string                    `json:"id"`
			Statistics *evaluationStatisticsJSON `json:"statistics"`
			Suites     []struct {
				Suite      string                    `json:"suite"`
				Statistics *evaluationStatisticsJSON `json:"statistics"`
			} `json:"suites"`
		} `json:"evaluations"`
	}
	decodeData(t, showEnv, &batchView)
	if len(batchView.Evaluations) != 1 || batchView.Evaluations[0].Statistics == nil {
		t.Fatalf("missing evaluation statistics in show batch:\n%s", showRes.stdout)
	}
	st := batchView.Evaluations[0].Statistics
	if st.SingleTrialNotice != nil {
		t.Errorf("singleTrialNotice = %q, want nil for 3-trial run", *st.SingleTrialNotice)
	}
	if st.Suite.CaseCount != 3 || st.Suite.DecidedCaseCount != 3 || st.Suite.Trials != 9 || st.Suite.DecidedTrials != 9 || st.Suite.PassedTrials != 5 || st.Suite.FailedTrials != 4 {
		t.Fatalf("suite counts = %+v", st.Suite)
	}
	if st.Suite.K == nil || *st.Suite.K != 3 {
		t.Errorf("suite k = %v, want 3", st.Suite.K)
	}
	assertNear(t, "suite.passRate", st.Suite.PassRate, 5.0/9.0, 1e-6)
	assertCI(t, "suite.passRateCI", st.Suite.PassRateCI, 0.262378, 0.812914, 1e-4)
	assertNear(t, "suite.passAll", st.Suite.PassAll, (1.0+0.0+8.0/27.0)/3.0, 1e-6)
	assertNear(t, "suite.passAny", st.Suite.PassAny, 2.0/3.0, 1e-6)
	assertNear(t, "suite.consistency", st.Suite.Consistency, 2.0/3.0, 1e-6)

	if len(st.Cases) != 3 {
		t.Fatalf("cases len = %d, want 3", len(st.Cases))
	}
	assertNear(t, "geo:1 passRate", st.Cases[0].PassRate, 1.0, 1e-6)
	assertCI(t, "geo:1 passRateCI", st.Cases[0].PassRateCI, 0.397635, 0.993691, 1e-4)
	assertNear(t, "geo:1 passAll", st.Cases[0].PassAll, 1.0, 1e-6)
	assertNear(t, "geo:1 passAny", st.Cases[0].PassAny, 1.0, 1e-6)

	assertNear(t, "geo:2 passRate", st.Cases[1].PassRate, 0.0, 1e-6)
	assertCI(t, "geo:2 passRateCI", st.Cases[1].PassRateCI, 0.006309, 0.602365, 1e-4)
	assertNear(t, "geo:2 passAll", st.Cases[1].PassAll, 0.0, 1e-6)
	assertNear(t, "geo:2 passAny", st.Cases[1].PassAny, 0.0, 1e-6)

	assertNear(t, "geo:3 passRate", st.Cases[2].PassRate, 2.0/3.0, 1e-6)
	assertCI(t, "geo:3 passRateCI", st.Cases[2].PassRateCI, 0.194120, 0.932414, 1e-4)
	assertNear(t, "geo:3 passAll", st.Cases[2].PassAll, 8.0/27.0, 1e-6)
	assertNear(t, "geo:3 passAny", st.Cases[2].PassAny, 1.0, 1e-6)

	if len(st.Tags) != 3 || st.Tags[0].Tag != "geo" || st.Tags[1].Tag != "hydro" || st.Tags[2].Tag != "smoke" {
		t.Fatalf("tags = %+v, want [geo hydro smoke]", st.Tags)
	}
	assertNear(t, "tag geo passRate", st.Tags[0].PassRate, 0.5, 1e-6)
	assertNear(t, "tag geo passAll", st.Tags[0].PassAll, 0.5, 1e-6)
	assertNear(t, "tag geo passAny", st.Tags[0].PassAny, 0.5, 1e-6)
	if st.Tags[0].Trials != 6 || st.Tags[0].CaseCount != 2 {
		t.Errorf("tag geo counts = %+v", st.Tags[0])
	}
	assertNear(t, "tag hydro passRate", st.Tags[1].PassRate, 2.0/3.0, 1e-6)
	assertNear(t, "tag smoke passRate", st.Tags[2].PassRate, 1.0, 1e-6)

	evalEnv, evalRes := s.runJSON("show", batchView.Evaluations[0].ID)
	if evalRes.exit != 0 || !evalEnv.OK {
		t.Fatalf("show evaluation: exit %d\n%s", evalRes.exit, evalRes.stdout)
	}
	var evalView struct {
		Statistics *evaluationStatisticsJSON `json:"statistics"`
	}
	decodeData(t, evalEnv, &evalView)
	if evalView.Statistics == nil {
		t.Fatalf("show evaluation missing statistics:\n%s", evalRes.stdout)
	}
	assertNear(t, "eval view passRate", evalView.Statistics.Suite.PassRate, 5.0/9.0, 1e-6)
	assertNear(t, "eval view consistency", evalView.Statistics.Suite.Consistency, 2.0/3.0, 1e-6)

	plainBatch := s.run("show", ran.Batch)
	if plainBatch.exit != 0 {
		t.Fatalf("plain show batch: exit %d\n%s", plainBatch.exit, plainBatch.stderr)
	}
	for _, want := range []string{"passRate", "passAll", "passAny", "consistency", "tags:", "geo (2 case(s)):", "hydro (1 case(s)):", "smoke (1 case(s)):"} {
		if !strings.Contains(plainBatch.stdout, want) {
			t.Errorf("plain show batch missing %q:\n%s", want, plainBatch.stdout)
		}
	}
	if strings.Contains(plainBatch.stdout, "single-trial") {
		t.Errorf("3-trial plain show unexpectedly printed single-trial notice:\n%s", plainBatch.stdout)
	}
	assertNoRecommendationWords(t, "plain show batch", plainBatch.stdout)
	assertNoRecommendationWords(t, "json show batch", showRes.stdout)
	if replay.runs() != runsBefore {
		t.Errorf("show launched adapter: %d -> %d", runsBefore, replay.runs())
	}

	unequalSuite := `{
  "version": 1,
  "evals": [
    {
      "id": 1,
      "runs": 5,
      "prompt": "Case 1",
      "checks": [{"name": "c1", "type": "regex", "pattern": "PASS"}]
    },
    {
      "id": 2,
      "runs": 2,
      "prompt": "Case 2",
      "checks": [{"name": "c2", "type": "regex", "pattern": "PASS"}]
    }
  ]
}`
	s.writeSuite("evals/unequal.json", unequalSuite)
	replay.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"case": "u:1", "trial": 1}, "events": rawEvents(answerEvents("PASS")), "harnessOutput": "ok\n"},
		{"when": map[string]any{"case": "u:1", "trial": 2}, "events": rawEvents(answerEvents("PASS")), "harnessOutput": "ok\n"},
	}, map[string]any{"events": rawEvents(answerEvents("FAIL")), "harnessOutput": "ok\n"})
	unequalPlan := s.writePlan("unequal-plan.json", `{
  "version": 1,
  "suites": {"u": {"format": "evalspan", "file": "evals/unequal.json"}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1"}}
}`)
	uRes := s.runAnswering("y\n", "--json", "1", "run", unequalPlan)
	if uRes.exit != 1 {
		t.Fatalf("unequal run exit = %d\n%s", uRes.exit, uRes.stdout)
	}
	uRan := decodeResult(t, uRes.stdout)
	uEnv, uShow := s.runJSON("show", uRan.Batch)
	if uShow.exit != 0 || !uEnv.OK {
		t.Fatalf("unequal show: %s", uShow.stdout)
	}
	var uBatch struct {
		Evaluations []struct {
			Statistics *evaluationStatisticsJSON `json:"statistics"`
		} `json:"evaluations"`
	}
	decodeData(t, uEnv, &uBatch)
	ust := uBatch.Evaluations[0].Statistics
	if ust.Suite.K == nil || *ust.Suite.K != 2 {
		t.Fatalf("unequal suite k = %v, want 2", ust.Suite.K)
	}
	assertNear(t, "unequal suite unbiased passAny at k=2", ust.Suite.PassAny, 0.35, 1e-6)
	assertNear(t, "unequal suite passAll at k=2", ust.Suite.PassAll, 0.08, 1e-6)
	if len(ust.Tags) != 0 {
		t.Errorf("untagged suite tags = %+v, want []", ust.Tags)
	}

	replay.setFixtureRuns(nil, map[string]any{"events": rawEvents(answerEvents("PASS")), "harnessOutput": "ok\n"})
	zeroVarPlan := s.writePlan("zerovar-plan.json", `{
  "version": 1,
  "suites": {"u": {"format": "evalspan", "file": "evals/unequal.json"}},
  "trials": 3,
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1"}}
}`)
	zvRes := s.runAnswering("y\n", "--json", "1", "run", zeroVarPlan)
	if zvRes.exit != 0 {
		t.Fatalf("zero-var run exit = %d\n%s", zvRes.exit, zvRes.stdout)
	}
	zvRan := decodeResult(t, zvRes.stdout)
	zvEnv, zvShow := s.runJSON("show", zvRan.Batch)
	if zvShow.exit != 0 || !zvEnv.OK {
		t.Fatalf("zero-var show: %s", zvShow.stdout)
	}
	var zvBatch struct {
		Evaluations []struct {
			Statistics *evaluationStatisticsJSON `json:"statistics"`
		} `json:"evaluations"`
	}
	decodeData(t, zvEnv, &zvBatch)
	zvSt := zvBatch.Evaluations[0].Statistics
	if zvSt.Suite.Consistency != nil || zvSt.Suite.ConsistencyReason == nil || *zvSt.Suite.ConsistencyReason == "" {
		t.Errorf("zero-variance consistency = %v (reason %v), want nil with reason", zvSt.Suite.Consistency, zvSt.Suite.ConsistencyReason)
	}
}

func TestShowStatisticsSingleTrialConstantSchemaAndHonesty(t *testing.T) {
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
		{"when": map[string]any{"case": "s:1"}, "events": rawEvents(answerEvents("PASS")), "harnessOutput": "ok\n"},
		{"when": map[string]any{"case": "s:2"}, "events": rawEvents(answerEvents("FAIL")), "harnessOutput": "ok\n"},
	}, nil)
	replay.register("replay")

	p1 := s.writePlan("p1.json", `{
  "version": 1,
  "suites": {"s": {"format": "evalspan", "file": "evals/s.json"}},
  "trials": 1,
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1"}}
}`)
	p3 := s.writePlan("p3.json", `{
  "version": 1,
  "suites": {"s": {"format": "evalspan", "file": "evals/s.json"}},
  "trials": 3,
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1"}}
}`)

	r1 := decodeResult(t, s.runAnswering("y\n", "--json", "1", "run", p1).stdout)
	r3 := decodeResult(t, s.runAnswering("y\n", "--json", "1", "run", p3).stdout)

	env1, out1 := s.runJSON("show", r1.Batch)
	env3, out3 := s.runJSON("show", r3.Batch)
	if out1.exit != 0 || out3.exit != 0 {
		t.Fatalf("show failed: %d / %d", out1.exit, out3.exit)
	}
	var raw1, raw3 struct {
		Evaluations []struct {
			Statistics json.RawMessage `json:"statistics"`
		} `json:"evaluations"`
	}
	decodeData(t, env1, &raw1)
	decodeData(t, env3, &raw3)

	if !slices.Equal(jsonKeys(t, raw1.Evaluations[0].Statistics), jsonKeys(t, raw3.Evaluations[0].Statistics)) {
		t.Fatalf("top-level statistics keys differ between trials=1 and trials=3: %v vs %v",
			jsonKeys(t, raw1.Evaluations[0].Statistics), jsonKeys(t, raw3.Evaluations[0].Statistics))
	}
	var split1, split3 struct {
		Suite json.RawMessage   `json:"suite"`
		Cases []json.RawMessage `json:"cases"`
		Tags  []json.RawMessage `json:"tags"`
	}
	if err := json.Unmarshal(raw1.Evaluations[0].Statistics, &split1); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw3.Evaluations[0].Statistics, &split3); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(jsonKeys(t, split1.Suite), jsonKeys(t, split3.Suite)) {
		t.Errorf("suite keys differ: %v vs %v", jsonKeys(t, split1.Suite), jsonKeys(t, split3.Suite))
	}
	if !slices.Equal(jsonKeys(t, split1.Cases[0]), jsonKeys(t, split3.Cases[0])) {
		t.Errorf("case keys differ: %v vs %v", jsonKeys(t, split1.Cases[0]), jsonKeys(t, split3.Cases[0]))
	}
	if !slices.Equal(jsonKeys(t, split1.Tags[0]), jsonKeys(t, split3.Tags[0])) {
		t.Errorf("tag keys differ: %v vs %v", jsonKeys(t, split1.Tags[0]), jsonKeys(t, split3.Tags[0]))
	}

	var st1 evaluationStatisticsJSON
	if err := json.Unmarshal(raw1.Evaluations[0].Statistics, &st1); err != nil {
		t.Fatal(err)
	}
	const wantReason = "needs at least 2 trials per case"
	assertNear(t, "t1 case1 passRate", st1.Cases[0].PassRate, 1.0, 1e-6)
	assertCI(t, "t1 case1 wide CI", st1.Cases[0].PassRateCI, 0.158114, 0.987421, 1e-4)
	assertNilWithReason(t, "t1 case1 passAll", st1.Cases[0].PassAll, st1.Cases[0].PassAllReason, wantReason)
	assertNilWithReason(t, "t1 case1 passAny", st1.Cases[0].PassAny, st1.Cases[0].PassAnyReason, wantReason)
	if st1.Cases[0].K != nil {
		t.Errorf("t1 case1 k = %v, want nil", *st1.Cases[0].K)
	}
	assertNear(t, "t1 case2 passRate", st1.Cases[1].PassRate, 0.0, 1e-6)
	assertCI(t, "t1 case2 wide CI", st1.Cases[1].PassRateCI, 0.012579, 0.841886, 1e-4)

	assertNear(t, "t1 suite passRate", st1.Suite.PassRate, 0.5, 1e-6)
	assertCI(t, "t1 suite CI", st1.Suite.PassRateCI, 0.094299, 0.905701, 1e-4)
	assertNilWithReason(t, "t1 suite passAll", st1.Suite.PassAll, st1.Suite.PassAllReason, wantReason)
	assertNilWithReason(t, "t1 suite passAny", st1.Suite.PassAny, st1.Suite.PassAnyReason, wantReason)
	assertNilWithReason(t, "t1 suite consistency", st1.Suite.Consistency, st1.Suite.ConsistencyReason, wantReason)
	if st1.SingleTrialNotice == nil || !strings.Contains(*st1.SingleTrialNotice, "at least 2 trials per case") {
		t.Errorf("t1 singleTrialNotice = %v, want notice containing %q", st1.SingleTrialNotice, "at least 2 trials per case")
	}

	plain1 := s.run("show", r1.Batch)
	if plain1.exit != 0 {
		t.Fatalf("plain show t1: exit %d\n%s", plain1.exit, plain1.stderr)
	}
	if count := strings.Count(plain1.stdout, "single-trial"); count != 1 {
		t.Errorf("plain show t1 single-trial notice count = %d, want 1:\n%s", count, plain1.stdout)
	}
	if !strings.Contains(plain1.stdout, wantReason) {
		t.Errorf("plain show t1 missing %q:\n%s", wantReason, plain1.stdout)
	}

	s.writeSuite("evals/s2.json", suite)
	pMulti1 := s.writePlan("pmulti1.json", `{
  "version": 1,
  "suites": {
    "s1": {"format": "evalspan", "file": "evals/s.json"},
    "s2": {"format": "evalspan", "file": "evals/s2.json"}
  },
  "trials": 1,
  "targets": {
    "alpha": {"adapter": "replay", "model": "replay-model-1"},
    "beta": {"adapter": "replay", "model": "replay-model-1"}
  }
}`)
	rMulti1 := decodeResult(t, s.runAnswering("y\n", "--json", "1", "run", pMulti1).stdout)
	plainMulti1 := s.run("show", rMulti1.Batch)
	if plainMulti1.exit != 0 {
		t.Fatalf("plain show multi-target multi-suite t1: exit %d\n%s", plainMulti1.exit, plainMulti1.stderr)
	}
	if count := strings.Count(plainMulti1.stdout, "single-trial"); count != 1 {
		t.Errorf("plain show multi-target multi-suite t1 single-trial notice count = %d, want 1:\n%s", count, plainMulti1.stdout)
	}
	plainEvalMulti1 := s.run("show", rMulti1.Evaluations[0].ID)
	if plainEvalMulti1.exit != 0 {
		t.Fatalf("plain show eval multi-suite t1: exit %d\n%s", plainEvalMulti1.exit, plainEvalMulti1.stderr)
	}
	if count := strings.Count(plainEvalMulti1.stdout, "single-trial"); count != 1 {
		t.Errorf("plain show eval multi-suite t1 single-trial notice count = %d, want 1:\n%s", count, plainEvalMulti1.stdout)
	}
}

func TestShowStatisticsUndecidedSetAsideAndTamperValidation(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	suite := `{
  "version": 1,
  "evals": [
    {
      "id": 1,
      "prompt": "Case 1",
      "tags": ["partial"],
      "checks": [{"name": "c1", "type": "regex", "pattern": "PASS"}]
    },
    {
      "id": 2,
      "prompt": "Case 2",
      "checks": [{"name": "c2", "type": "regex", "pattern": "PASS"}]
    }
  ]
}`
	s.writeSuite("evals/inc.json", suite)
	cutOffEvents := []string{
		`{"type":"start","contract":1,"adapter":{"name":"scripted","version":"0.3.1"},"harness":{"name":"Replay Harness","version":"7.2.0"}}`,
		`{"type":"settings","model":"replay-model-1","effort":"low","tools":[],"skills":[],"permissionMode":"default","invokedSkills":[]}`,
	}
	replay := s.newReplayAdapter("replay", cutOffEvents, "", 0)
	replay.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"case": "inc:1", "trial": 1}, "events": rawEvents(answerEvents("PASS")), "harnessOutput": "ok\n"},
		{"when": map[string]any{"case": "inc:1", "trial": 2}, "events": rawEvents(cutOffEvents), "harnessOutput": "cut\n"},
		{"when": map[string]any{"case": "inc:1", "trial": 3}, "events": rawEvents(answerEventsFor("other-model", "low", "PASS")), "harnessOutput": "ok\n"},
		{"when": map[string]any{"case": "inc:2"}, "events": rawEvents(cutOffEvents), "harnessOutput": "cut\n"},
	}, nil)
	replay.register("replay")

	planPath := s.writePlan("plan.json", `{
  "version": 1,
  "suites": {"inc": {"format": "evalspan", "file": "evals/inc.json"}},
  "trials": 3,
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1"}}
}`)
	ranRes := s.runAnswering("y\n", "--json", "1", "run", planPath)
	if ranRes.exit != 3 {
		t.Fatalf("run exit = %d, want 3\n%s", ranRes.exit, ranRes.stdout)
	}
	ran := decodeResult(t, ranRes.stdout)
	env, shown := s.runJSON("show", ran.Batch)
	if shown.exit != 0 || !env.OK {
		t.Fatalf("show: %s", shown.stdout)
	}
	var view struct {
		Evaluations []struct {
			Statistics *evaluationStatisticsJSON `json:"statistics"`
		} `json:"evaluations"`
	}
	decodeData(t, env, &view)
	st := view.Evaluations[0].Statistics
	if st == nil {
		t.Fatalf("missing statistics in show output:\n%s", shown.stdout)
	}
	if st.Cases[0].DecidedTrials != 1 || st.Cases[0].PassedTrials != 1 || st.Cases[0].UndecidedTrials != 1 || st.Cases[0].SetAsideTrials != 1 {
		t.Errorf("inc:1 counts = %+v", st.Cases[0])
	}
	id := ran.Evaluations[0].ID
	for _, args := range [][]string{{"show", id}, {"compare", id, id, "--change", "model"}} {
		plain := s.run(args...)
		_, tag, found := strings.Cut(plain.stdout, "partial (1 case(s)):")
		line, _, _ := strings.Cut(tag, "\n")
		if plain.exit != 0 || !found || !strings.Contains(line, "(1/1 decided), 3 total, 1 undecided, 1 set aside") {
			t.Errorf("%s missing partial tag counts: %s", args, plain.stdout)
		}
	}
	assertNear(t, "inc:1 passRate", st.Cases[0].PassRate, 1.0, 1e-6)
	assertNilWithReason(t, "inc:1 passAll", st.Cases[0].PassAll, st.Cases[0].PassAllReason, "needs at least 2 trials per case")
	if st.Cases[1].DecidedTrials != 0 || st.Cases[1].UndecidedTrials != 3 {
		t.Errorf("inc:2 counts = %+v", st.Cases[1])
	}
	if st.Cases[1].PassRate != nil || st.Cases[1].PassRateCI != nil || st.Cases[1].PassAll != nil || st.Cases[1].PassAny != nil {
		t.Errorf("all-undecided case must have nil rates/CI: %+v", st.Cases[1])
	}

	resultPath := filepath.Join(ran.Folder, "result.json")
	origDisk, err := os.ReadFile(resultPath)
	if err != nil {
		t.Fatal(err)
	}
	tampered := strings.Replace(string(env.Data), `"passRate":1`, `"passRate":0.5`, 1)
	if tampered == string(env.Data) {
		t.Fatalf("could not find passRate to tamper in %s", env.Data)
	}
	if err := os.WriteFile(resultPath, []byte(tampered), 0o600); err != nil {
		t.Fatal(err)
	}
	tampEnv, tampRes := s.runJSON("show", ran.Batch)
	expectError(t, tampEnv, tampRes, 6, "batch_unreadable")
	if err := os.WriteFile(resultPath, origDisk, 0o600); err != nil {
		t.Fatal(err)
	}
	var nullStatsDoc map[string]any
	if err := json.Unmarshal(origDisk, &nullStatsDoc); err != nil {
		t.Fatal(err)
	}
	nullStatsDoc["evaluations"].([]any)[0].(map[string]any)["statistics"] = nil
	nullStatsBytes, err := json.MarshalIndent(nullStatsDoc, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(resultPath, nullStatsBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	nullEnv, nullRes := s.runJSON("show", ran.Batch)
	expectError(t, nullEnv, nullRes, 6, "batch_unreadable")
	if err := os.WriteFile(resultPath, origDisk, 0o600); err != nil {
		t.Fatal(err)
	}
	var legacyDoc map[string]any
	if err := json.Unmarshal(origDisk, &legacyDoc); err != nil {
		t.Fatal(err)
	}
	for _, rawEv := range legacyDoc["evaluations"].([]any) {
		ev := rawEv.(map[string]any)
		delete(ev, "statistics")
		for _, rawSuite := range ev["suites"].([]any) {
			delete(rawSuite.(map[string]any), "statistics")
		}
	}
	legacyBytes, err := json.MarshalIndent(legacyDoc, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(resultPath, legacyBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	legEnv, legRes := s.runJSON("show", ran.Batch)
	if legRes.exit != 0 || !legEnv.OK {
		t.Fatalf("legacy show without saved statistics: exit %d\n%s", legRes.exit, legRes.stdout)
	}
	var legView struct {
		Evaluations []struct {
			Statistics *evaluationStatisticsJSON `json:"statistics"`
		} `json:"evaluations"`
	}
	decodeData(t, legEnv, &legView)
	if legView.Evaluations[0].Statistics == nil || legView.Evaluations[0].Statistics.Cases[0].DecidedTrials != 1 {
		t.Errorf("legacy recomputed statistics = %+v", legView.Evaluations[0].Statistics)
	}
	if err := os.WriteFile(resultPath, origDisk, 0o600); err != nil {
		t.Fatal(err)
	}
	okEnv, okRes := s.runJSON("show", ran.Batch)
	if okRes.exit != 0 || !okEnv.OK {
		t.Fatalf("control show after restore: %s", okRes.stdout)
	}
}

func TestShowStatisticsSingleTrialNoticeZeroDecidedAndPartialStripTampering(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	suite := `{
  "version": 1,
  "evals": [
    {
      "id": 1,
      "prompt": "Case 1",
      "checks": [{"name": "c1", "type": "regex", "pattern": "PASS"}]
    },
    {
      "id": 2,
      "prompt": "Case 2",
      "checks": [{"name": "c2", "type": "regex", "pattern": "PASS"}]
    }
  ]
}`
	s.writeSuite("evals/z.json", suite)
	cutOff := []string{
		`{"type":"start","contract":1,"adapter":{"name":"scripted","version":"0.3.1"},"harness":{"name":"Replay Harness","version":"7.2.0"}}`,
		`{"type":"settings","model":"model-a","effort":"low","tools":[],"skills":[],"permissionMode":"default","invokedSkills":[]}`,
	}
	cutOffB := []string{
		`{"type":"start","contract":1,"adapter":{"name":"scripted","version":"0.3.1"},"harness":{"name":"Replay Harness","version":"7.2.0"}}`,
		`{"type":"settings","model":"model-b","effort":"low","tools":[],"skills":[],"permissionMode":"default","invokedSkills":[]}`,
	}
	replay := s.newReplayAdapter("replay", cutOff, "", 0)
	replay.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"model": "model-a", "case": "z:1"}, "events": rawEvents(answerEventsFor("model-a", "low", "PASS")), "harnessOutput": "ok\n"},
		{"when": map[string]any{"model": "model-a", "case": "z:2"}, "events": rawEvents(cutOff), "harnessOutput": ""},
		{"when": map[string]any{"model": "model-b", "case": "z:1"}, "events": rawEvents(answerEventsFor("model-b", "low", "PASS")), "harnessOutput": "ok\n"},
		{"when": map[string]any{"model": "model-b", "case": "z:2", "trial": 1}, "events": rawEvents(answerEventsFor("model-b", "low", "PASS")), "harnessOutput": "ok\n"},
		{"when": map[string]any{"model": "model-b", "case": "z:2"}, "events": rawEvents(cutOffB), "harnessOutput": ""},
	}, nil)
	replay.register("replay")

	planPath := s.writePlan("plan.json", `{
  "version": 1,
  "suites": {"z": {"format": "evalspan", "file": "evals/z.json"}},
  "trials": 3,
  "targets": {
    "zero": {"adapter": "replay", "model": "model-a"},
    "one": {"adapter": "replay", "model": "model-b"}
  }
}`)
	ran := decodeResult(t, s.runAnswering("y\n", "--json", "1", "run", planPath).stdout)
	ids := evalIDByTarget(t, ran)

	zeroEnv, zeroRes := s.runJSON("show", ids["zero"])
	if zeroRes.exit != 0 || !zeroEnv.OK {
		t.Fatalf("show zero-decided eval: %s", zeroRes.stdout)
	}
	var zeroEval struct {
		Statistics *evaluationStatisticsJSON `json:"statistics"`
	}
	decodeData(t, zeroEnv, &zeroEval)
	if zeroEval.Statistics.SingleTrialNotice != nil {
		t.Errorf("3-trial eval with 0-decided case emitted singleTrialNotice = %q, want nil", *zeroEval.Statistics.SingleTrialNotice)
	}
	zeroPlain := s.run("show", ids["zero"])
	if zeroPlain.exit != 0 || strings.Contains(zeroPlain.stdout, "single-trial") {
		t.Errorf("plain show zero-decided eval unexpectedly printed single-trial notice:\n%s", zeroPlain.stdout)
	}

	oneEnv, oneRes := s.runJSON("show", ids["one"])
	if oneRes.exit != 0 || !oneEnv.OK {
		t.Fatalf("show one-decided control eval: %s", oneRes.stdout)
	}
	var oneEval struct {
		Statistics *evaluationStatisticsJSON `json:"statistics"`
	}
	decodeData(t, oneEnv, &oneEval)
	if oneEval.Statistics.SingleTrialNotice == nil {
		t.Errorf("control eval with 1 decided trial missing singleTrialNotice")
	}

	resultPath := filepath.Join(ran.Folder, "result.json")
	orig, err := os.ReadFile(resultPath)
	if err != nil {
		t.Fatal(err)
	}

	var partialEval map[string]any
	if err := json.Unmarshal(orig, &partialEval); err != nil {
		t.Fatal(err)
	}
	delete(partialEval["evaluations"].([]any)[0].(map[string]any), "statistics")
	b, _ := json.MarshalIndent(partialEval, "", "  ")
	if err := os.WriteFile(resultPath, b, 0o600); err != nil {
		t.Fatal(err)
	}
	partEnv, partRes := s.runJSON("show", ran.Batch)
	expectError(t, partEnv, partRes, 6, "batch_unreadable")

	var partialSuite map[string]any
	if err := json.Unmarshal(orig, &partialSuite); err != nil {
		t.Fatal(err)
	}
	delete(partialSuite["evaluations"].([]any)[0].(map[string]any)["suites"].([]any)[0].(map[string]any), "statistics")
	b, _ = json.MarshalIndent(partialSuite, "", "  ")
	if err := os.WriteFile(resultPath, b, 0o600); err != nil {
		t.Fatal(err)
	}
	psEnv, psRes := s.runJSON("show", ran.Batch)
	expectError(t, psEnv, psRes, 6, "batch_unreadable")

	var allStripped map[string]any
	if err := json.Unmarshal(orig, &allStripped); err != nil {
		t.Fatal(err)
	}
	for _, rawEv := range allStripped["evaluations"].([]any) {
		ev := rawEv.(map[string]any)
		delete(ev, "statistics")
		for _, rawSuite := range ev["suites"].([]any) {
			delete(rawSuite.(map[string]any), "statistics")
		}
	}
	b, _ = json.MarshalIndent(allStripped, "", "  ")
	if err := os.WriteFile(resultPath, b, 0o600); err != nil {
		t.Fatal(err)
	}
	legEnv, legRes := s.runJSON("show", ran.Batch)
	if legRes.exit != 0 || !legEnv.OK {
		t.Fatalf("all-stripped legacy control failed: %s", legRes.stdout)
	}
}
