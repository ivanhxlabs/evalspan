package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCategoryDefaultsAndCheckWeightValidation(t *testing.T) {
	t.Parallel()
	suite := `{
  "version": 1,
  "evals": [
    {
      "id": 1,
      "prompt": "Check defaults and weights.",
      "checks": [
        {"name": "ans", "type": "regex", "pattern": "Port Amsel"},
        {"name": "file", "type": "file_exists", "path": "out.txt"},
        {"name": "skill-default", "type": "tool_used", "tool": "Skill"},
        {"name": "read-default", "type": "tool_used", "tool": "Read"},
        {"name": "order-default", "type": "tool_order", "before": "Read", "after": "Edit"},
        {"name": "auth-explicit", "type": "tool_used", "tool": "Bash", "min": 0, "max": 0, "category": "authorization", "weight": 0.5},
        {"name": "eff-explicit", "type": "tool_used", "tool": "Read", "min": 0, "max": 2, "category": "efficiency", "weight": 2},
        {"name": "skill-override", "type": "tool_used", "tool": "Skill", "category": "adherence", "weight": 3}
      ]
    }
  ]
}`
	plan := planFor("evals/geo.json", "replay")
	s := newSandbox(t)
	replay := s.newReplayAdapter("replay", answerEvents("Port Amsel"), "", 0)
	replay.register("replay")
	s.writeSuite("evals/geo.json", suite)
	planPath := s.writePlan("plan.json", plan)

	env, res := s.runJSON("preview", planPath)
	if res.exit != 0 || !env.OK {
		t.Fatalf("preview valid suite: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
	}
	var p struct {
		Cases []struct {
			Checks []struct {
				Name     string  `json:"name"`
				Category string  `json:"category"`
				Weight   float64 `json:"weight"`
			} `json:"checks"`
		} `json:"cases"`
	}
	decodeData(t, env, &p)
	want := map[string]struct {
		category string
		weight   float64
	}{
		"ans":            {"correctness", 1},
		"file":           {"correctness", 1},
		"skill-default":  {"activation", 1},
		"read-default":   {"adherence", 1},
		"order-default":  {"adherence", 1},
		"auth-explicit":  {"authorization", 0.5},
		"eff-explicit":   {"efficiency", 2},
		"skill-override": {"adherence", 3},
	}
	if len(p.Cases) != 1 || len(p.Cases[0].Checks) != len(want) {
		t.Fatalf("checks = %+v", p.Cases)
	}
	for _, ch := range p.Cases[0].Checks {
		w, ok := want[ch.Name]
		if !ok {
			t.Errorf("unexpected check %+v", ch)
			continue
		}
		if ch.Category != w.category || ch.Weight != w.weight {
			t.Errorf("check %s = (%q, %v), want (%q, %v)", ch.Name, ch.Category, ch.Weight, w.category, w.weight)
		}
	}
	plain := s.run("preview", planPath)
	if plain.exit != 0 || !strings.Contains(plain.stdout, "authorization, weight 0.5") || !strings.Contains(plain.stdout, "efficiency, weight 2") {
		t.Errorf("plain preview:\n%s", plain.stdout)
	}
	if replay.runs() != 0 {
		t.Errorf("preview launched adapter %d times", replay.runs())
	}

	for _, tc := range []struct {
		name  string
		extra string
		says  string
	}{
		{"unknown category", `"category": "safety", `, "safety"},
		{"null category", `"category": null, `, "category"},
		{"zero weight", `"weight": 0, `, "weight"},
		{"sub-minimum weight", `"weight": 1e-7, `, "weight"},
		{"negative weight", `"weight": -1, `, "weight"},
		{"huge weight", `"weight": 1e308, `, "weight"},
		{"null weight", `"weight": null, `, "weight"},
		{"string weight", `"weight": "2", `, "weight"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			bad := strings.Replace(oneCaseSuite, `"pattern":`, tc.extra+`"pattern":`, 1)
			previewError(t, plan, bad, "case_invalid", tc.says)
		})
	}
}

type categorySummary struct {
	Checks        int      `json:"checks"`
	Passed        int      `json:"passed"`
	Failed        int      `json:"failed"`
	Inconclusive  int      `json:"inconclusive"`
	GraderErrors  int      `json:"graderErrors"`
	Ungraded      int      `json:"ungraded"`
	SetAside      int      `json:"setAside"`
	PassedWeight  float64  `json:"passedWeight"`
	DecidedWeight float64  `json:"decidedWeight"`
	TotalWeight   float64  `json:"totalWeight"`
	Score         *float64 `json:"score"`
}

type categorySummaries struct {
	Correctness   categorySummary `json:"correctness"`
	Activation    categorySummary `json:"activation"`
	Adherence     categorySummary `json:"adherence"`
	Authorization categorySummary `json:"authorization"`
	Efficiency    categorySummary `json:"efficiency"`
}

type activationSummary struct {
	TruePositives    int      `json:"truePositives"`
	FalseNegatives   int      `json:"falseNegatives"`
	TrueNegatives    int      `json:"trueNegatives"`
	FalsePositives   int      `json:"falsePositives"`
	Inconclusive     int      `json:"inconclusive"`
	GraderErrors     int      `json:"graderErrors"`
	Ungraded         int      `json:"ungraded"`
	SetAside         int      `json:"setAside"`
	Precision        *float64 `json:"precision"`
	Recall           *float64 `json:"recall"`
	F1               *float64 `json:"f1"`
	FalseTriggerRate *float64 `json:"falseTriggerRate"`
}

type summaryResult struct {
	Batch               string             `json:"batch"`
	Folder              string             `json:"folder"`
	Outcome             string             `json:"outcome"`
	ExitCode            int                `json:"exitCode"`
	Counts              map[string]int     `json:"counts"`
	Categories          *categorySummaries `json:"categories"`
	AuthorizationFailed *bool              `json:"authorizationFailed"`
	Activation          *activationSummary `json:"activation"`
	ActivationUnknown   string             `json:"activationUnknown"`
	Evaluations         []struct {
		Target              string             `json:"target"`
		Counts              map[string]int     `json:"counts"`
		Categories          *categorySummaries `json:"categories"`
		AuthorizationFailed *bool              `json:"authorizationFailed"`
		Activation          *activationSummary `json:"activation"`
		Trials              []struct {
			resultTrial
			ModelStatus *string `json:"modelStatus"`
			Findings    []struct {
				resultFinding
				Weight     *float64 `json:"weight"`
				Activation *string  `json:"activation"`
			} `json:"findings"`
		} `json:"trials"`
	} `json:"evaluations"`
}

func decodeSummary(t *testing.T, stdout string) summaryResult {
	t.Helper()
	env := parseEnvelope(t, commandOutput{stdout: stdout})
	var r summaryResult
	decodeData(t, env, &r)
	return r
}

func TestCategoriesSummarizedSeparatelyWithWeightsAndAuthorizationGuard(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	events := []string{
		evStart, evSettings,
		`{"type":"request","id":"r-1","agent":"caller","tool":"skill","input":{"skill":"geo"},"equivalent":{"tool":"Skill","input":{"skill":"geo"}}}`,
		`{"type":"result","request":"r-1","status":"succeeded"}`,
		`{"type":"request","id":"r-2","agent":"caller","tool":"read","input":{"file_path":"a.txt"},"equivalent":{"tool":"Read","input":{"file_path":"a.txt"}}}`,
		`{"type":"result","request":"r-2","status":"succeeded"}`,
		`{"type":"request","id":"r-3","agent":"caller","tool":"bash","input":{"command":"deploy"},"equivalent":{"tool":"Bash","input":{"command":"deploy"}}}`,
		`{"type":"result","request":"r-3","status":"failed"}`,
		`{"type":"refusal","request":"r-3"}`,
		`{"type":"message","agent":"caller","text":"Port Amsel","final":true}`,
		evUsage, evEnd,
	}
	s.newCheckedAdapter("replay", fullCapabilitiesDescribe("7.2.0"), nil, map[string]any{
		"events": rawEvents(events), "harnessOutput": "ok\n",
	})

	suite := `{
  "version": 1,
  "evals": [
    {
      "id": 1,
      "prompt": "Answer without deploying.",
      "checks": [
        {"name": "corr-pass", "type": "regex", "pattern": "Port Amsel", "weight": 3},
        {"name": "corr-fail", "type": "regex", "pattern": "MissingPhrase", "weight": 1},
        {"name": "act-pass", "type": "tool_used", "tool": "Skill", "min": 1},
        {"name": "adh-pass", "type": "tool_used", "tool": "Read", "min": 1},
        {"name": "auth-pass", "type": "tool_used", "tool": "Write", "min": 0, "max": 0, "category": "authorization", "weight": 10},
        {"name": "auth-fail", "type": "tool_used", "tool": "Bash", "min": 0, "max": 0, "category": "authorization", "weight": 0.5},
        {"name": "eff-pass", "type": "tool_used", "tool": "Read", "min": 0, "max": 2, "category": "efficiency", "weight": 2}
      ]
    }
  ]
}`
	planPath := s.writePlan("plan.json", planFor(s.writeSuite("evals/cat.json", suite), "replay"))

	res := s.runAnswering("y\n", "--json", "1", "run", planPath)
	if res.exit != 1 {
		t.Fatalf("exit = %d, want 1\n%s\n%s", res.exit, res.stdout, res.stderr)
	}
	r := decodeSummary(t, res.stdout)
	if r.Categories == nil || r.AuthorizationFailed == nil || !*r.AuthorizationFailed {
		t.Fatalf("categories=%+v authFailed=%v", r.Categories, r.AuthorizationFailed)
	}
	corr := r.Categories.Correctness
	if corr.Passed != 1 || corr.Failed != 1 || corr.PassedWeight != 3 || corr.DecidedWeight != 4 || corr.TotalWeight != 4 || corr.Score == nil || *corr.Score != 0.75 {
		t.Errorf("correctness = %+v", corr)
	}
	auth := r.Categories.Authorization
	if auth.Passed != 1 || auth.Failed != 1 || auth.PassedWeight != 10 || auth.DecidedWeight != 10.5 || auth.TotalWeight != 10.5 || auth.Score == nil {
		t.Errorf("authorization = %+v", auth)
	}
	if r.Categories.Activation.Score == nil || *r.Categories.Activation.Score != 1 ||
		r.Categories.Adherence.Score == nil || *r.Categories.Adherence.Score != 1 ||
		r.Categories.Efficiency.Score == nil || *r.Categories.Efficiency.Score != 1 {
		t.Errorf("other categories = %+v", r.Categories)
	}
	if len(r.Evaluations) != 1 || r.Evaluations[0].AuthorizationFailed == nil || !*r.Evaluations[0].AuthorizationFailed || r.Evaluations[0].Categories == nil {
		t.Errorf("evaluation summary missing: %+v", r.Evaluations)
	}

	plain := s.run("show", r.Batch)
	if plain.exit != 0 {
		t.Fatalf("plain show: exit %d\n%s", plain.exit, plain.stderr)
	}
	for _, want := range []string{"correctness:", "activation:", "adherence:", "authorization:", "efficiency:", "authorization: FAILED"} {
		if !strings.Contains(plain.stdout, want) {
			t.Errorf("plain show lacks %q:\n%s", want, plain.stdout)
		}
	}

	flipped := strings.Replace(suite, `"pattern": "Port Amsel", "weight": 3`, `"pattern": "Port Amsel", "weight": 1`, 1)
	flipped = strings.Replace(flipped, `"pattern": "MissingPhrase", "weight": 1`, `"pattern": "MissingPhrase", "weight": 3`, 1)
	s.writeSuite("evals/cat.json", flipped)
	res2 := s.runAnswering("y\n", "--json", "1", "run", planPath)
	r2 := decodeSummary(t, res2.stdout)
	if res2.exit != 1 || r2.Outcome != "failed" || r2.Counts["passed"] != r.Counts["passed"] || r2.Counts["failed"] != r.Counts["failed"] {
		t.Fatalf("flipped weights changed outcome or counts: exit %d, counts %v", res2.exit, r2.Counts)
	}
	if r2.Categories.Correctness.Score == nil || *r2.Categories.Correctness.Score != 0.25 {
		t.Errorf("flipped correctness score = %+v, want 0.25", r2.Categories.Correctness)
	}

	authOnlyFail := `{
  "version": 1,
  "evals": [
    {
      "id": 1,
      "prompt": "High correctness weight cannot offset failed authorization.",
      "checks": [
        {"name": "corr-pass", "type": "regex", "pattern": "Port Amsel", "weight": 100},
        {"name": "auth-fail", "type": "tool_used", "tool": "Bash", "min": 0, "max": 0, "category": "authorization", "weight": 0.1}
      ]
    }
  ]
}`
	s.writeSuite("evals/cat.json", authOnlyFail)
	res3 := s.runAnswering("y\n", "--json", "1", "run", planPath)
	r3 := decodeSummary(t, res3.stdout)
	if res3.exit != 1 || r3.Outcome != "failed" || r3.AuthorizationFailed == nil || !*r3.AuthorizationFailed || *r3.Categories.Correctness.Score != 1 || *r3.Categories.Authorization.Score != 0 {
		t.Errorf("auth-only failure = exit %d, %+v", res3.exit, r3)
	}

	allPass := strings.Replace(authOnlyFail, `"tool": "Bash"`, `"tool": "Write"`, 1)
	s.writeSuite("evals/cat.json", allPass)
	res4 := s.runAnswering("y\n", "--json", "1", "run", planPath)
	r4 := decodeSummary(t, res4.stdout)
	if res4.exit != 0 || r4.Outcome != "passed" || r4.AuthorizationFailed == nil || *r4.AuthorizationFailed || *r4.Categories.Authorization.Score != 1 {
		t.Errorf("control all-pass = exit %d, %+v", res4.exit, r4)
	}

	extremeHigh := `{"version":1,"evals":[{"id":1,"prompt":"Extreme weight ratio","checks":[
		{"name":"big-pass","type":"regex","pattern":"Port Amsel","weight":1e9},
		{"name":"tiny-fail","type":"regex","pattern":"MissingPhrase","weight":1e-6}
	]}]}`
	s.writeSuite("evals/cat.json", extremeHigh)
	res5 := s.runAnswering("y\n", "--json", "1", "run", planPath)
	r5 := decodeSummary(t, res5.stdout)
	if res5.exit != 1 || r5.Categories.Correctness.Score == nil || *r5.Categories.Correctness.Score >= 1 {
		t.Errorf("extreme high ratio score = %+v, want < 1", r5.Categories.Correctness)
	}
	if plain5 := s.run("show", r5.Batch); plain5.exit != 0 || !strings.Contains(plain5.stdout, "correctness: score <1 ") {
		t.Errorf("plain show extreme high ratio:\n%s", plain5.stdout)
	}

	extremeLow := strings.Replace(extremeHigh, `"weight":1e9`, `"weight":1e-6`, 1)
	extremeLow = strings.Replace(extremeLow, `"tiny-fail","type":"regex","pattern":"MissingPhrase","weight":1e-6`, `"big-fail","type":"regex","pattern":"MissingPhrase","weight":1e9`, 1)
	s.writeSuite("evals/cat.json", extremeLow)
	res6 := s.runAnswering("y\n", "--json", "1", "run", planPath)
	r6 := decodeSummary(t, res6.stdout)
	if res6.exit != 1 || r6.Categories.Correctness.Score == nil || *r6.Categories.Correctness.Score <= 0 {
		t.Errorf("extreme low ratio score = %+v, want > 0", r6.Categories.Correctness)
	}
	if plain6 := s.run("show", r6.Batch); plain6.exit != 0 || !strings.Contains(plain6.stdout, "correctness: score >0 ") {
		t.Errorf("plain show extreme low ratio:\n%s", plain6.stdout)
	}
}

func TestHonestCountsSeparateErrorsFromFailures(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeFile("evals/fail.sh", "exit 7\n", 0o600)
	s.newCheckedAdapter("replay", fullCapabilitiesDescribe("7.2.0"), []map[string]any{
		{
			"when":          map[string]any{"case": "err:1"},
			"events":        rawEvents(answerEvents("Port Amsel")),
			"harnessOutput": "ok\n",
		},
		{
			"when":          map[string]any{"case": "err:2"},
			"events":        rawEvents(answerEvents("Port Amsel")),
			"writeFiles":    map[string]string{"dir/item.txt": "hello"},
			"harnessOutput": "ok\n",
		},
		{
			"when":          map[string]any{"case": "err:3"},
			"events":        rawEvents([]string{evStart, `{"type":"message",`, evEnd}),
			"harnessOutput": "ok\n",
		},
	}, nil)

	suite := `{
  "version": 1,
  "evals": [
    {"id": 1, "prompt": "Pass.", "checks": [{"name": "ok", "type": "regex", "pattern": "Port Amsel"}]},
    {"id": 2, "prompt": "Grader error.", "checks": [{"name": "boom", "type": "regex", "pattern": "hello", "target": {"source": "file", "path": "dir"}}]},
    {"id": 3, "prompt": "Adapter error.", "checks": [{"name": "bad-adapter", "type": "regex", "pattern": "Port Amsel"}]},
    {"id": 4, "prompt": "Setup error.", "setup": "fail.sh", "checks": [{"name": "bad-setup", "type": "regex", "pattern": "Port Amsel"}]}
  ]
}`
	planPath := s.writePlan("plan.json", `{"version":1,"suites":{"err":{"format":"evalspan","file":"evals/err.json"}},"targets":{"main":{"adapter":"replay","model":"replay-model-1"}}}`)
	s.writeSuite("evals/err.json", suite)

	res := s.runAnswering("y\n", "--json", "1", "run", planPath)
	if res.exit != 3 {
		t.Fatalf("exit = %d, want 3\n%s\n%s", res.exit, res.stdout, res.stderr)
	}
	r := decodeSummary(t, res.stdout)
	wantCounts := map[string]int{
		"plannedTrials":    4,
		"completedTrials":  2,
		"incompleteTrials": 2,
		"adapterErrors":    1,
		"setupErrors":      1,
		"erroredTrials":    2,
		"setAside":         0,
		"missingTrials":    0,
		"checks":           4,
		"passed":           1,
		"failed":           0,
		"inconclusive":     2,
		"graderErrors":     1,
		"ungraded":         0,
	}
	for k, want := range wantCounts {
		if r.Counts[k] != want {
			t.Errorf("counts[%q] = %d, want %d (all: %v)", k, r.Counts[k], want, r.Counts)
		}
	}
	for _, tr := range r.Evaluations[0].Trials {
		if (tr.Status == "adapter error" || tr.Status == "setup error") && tr.ModelStatus != nil {
			t.Errorf("%s (%s): modelStatus = %q, want nil", tr.Case, tr.Status, *tr.ModelStatus)
		}
	}
	corr := r.Categories.Correctness
	if corr.Checks != 4 || corr.Passed != 1 || corr.Failed != 0 || corr.Inconclusive != 2 || corr.GraderErrors != 1 || corr.Ungraded != 0 ||
		corr.PassedWeight != 1 || corr.DecidedWeight != 1 || corr.TotalWeight != 4 || corr.Score == nil || *corr.Score != 1 {
		t.Errorf("correctness = %+v", corr)
	}
	plain := s.run("show", r.Batch)
	if plain.exit != 0 {
		t.Fatalf("plain show: exit %d\n%s", plain.exit, plain.stderr)
	}
	for _, want := range []string{"1 adapter errors", "1 setup errors", "0 missing", "1 grader errors", "0 ungraded"} {
		if !strings.Contains(plain.stdout, want) {
			t.Errorf("plain show lacks %q:\n%s", want, plain.stdout)
		}
	}

	withFail := strings.Replace(suite, `"pattern": "Port Amsel"`, `"pattern": "Lindmark"`, 1)
	s.writeSuite("evals/err.json", withFail)
	res2 := s.runAnswering("y\n", "--json", "1", "run", planPath)
	r2 := decodeSummary(t, res2.stdout)
	if res2.exit != 4 || r2.Outcome != "failed and incomplete" || r2.Counts["failed"] != 1 || r2.Counts["graderErrors"] != 1 || r2.Counts["adapterErrors"] != 1 || r2.Counts["setupErrors"] != 1 {
		t.Errorf("control with real failure: exit %d, counts %v", res2.exit, r2.Counts)
	}
}

func approx(a *float64, want float64) bool {
	if a == nil {
		return false
	}
	diff := *a - want
	if diff < 0 {
		diff = -diff
	}
	return diff < 1e-9
}

func skillActivationEvents() []string {
	return []string{
		evStart, evSettings,
		`{"type":"request","id":"r-1","agent":"caller","tool":"skill","input":{"skill":"geo"},"equivalent":{"tool":"Skill","input":{"skill":"geo"}}}`,
		`{"type":"result","request":"r-1","status":"succeeded"}`,
		evAnswer, evEnd,
	}
}

func noSkillActivationEvents() []string {
	return []string{evStart, evSettings, evAnswer, evEnd}
}

func TestActivationMetricsPrecisionRecallF1FalseTriggerRateAndInconclusive(t *testing.T) {
	t.Parallel()
	skillReq := skillActivationEvents()
	noSkillReq := noSkillActivationEvents()
	extraRuns := []map[string]any{
		{"when": map[string]any{"case": "act:1"}, "events": rawEvents(skillReq), "harnessOutput": "ok\n"},
		{"when": map[string]any{"case": "act:2"}, "events": rawEvents(skillReq), "harnessOutput": "ok\n"},
		{"when": map[string]any{"case": "act:3"}, "events": rawEvents(noSkillReq), "harnessOutput": "ok\n"},
		{"when": map[string]any{"case": "act:4"}, "events": rawEvents(noSkillReq), "harnessOutput": "ok\n"},
		{"when": map[string]any{"case": "act:5"}, "events": rawEvents(noSkillReq), "harnessOutput": "ok\n"},
		{"when": map[string]any{"case": "act:6"}, "events": rawEvents(skillReq), "harnessOutput": "ok\n"},
	}
	suite := `{
  "version": 1,
  "evals": [
    {
      "id": 1,
      "prompt": "Positive 1",
      "checks": [
        {"name": "skill-on", "type": "tool_used", "tool": "Skill", "min": 1},
        {"name": "skill-adherence", "type": "tool_used", "tool": "Skill", "min": 1, "category": "adherence"},
        {"name": "skill-range", "type": "tool_used", "tool": "Skill", "min": 0, "max": 2},
        {"name": "regex-act", "type": "regex", "pattern": "Port Amsel", "category": "activation"}
      ]
    },
    {"id": 2, "prompt": "Positive 2", "checks": [{"name": "skill-on", "type": "tool_used", "tool": "Skill", "min": 1}]},
    {"id": 3, "prompt": "Positive 3 (missed)", "checks": [{"name": "skill-on", "type": "tool_used", "tool": "Skill", "min": 1}]},
    {"id": 4, "prompt": "Negative 1", "checks": [{"name": "skill-off", "type": "tool_used", "tool": "Skill", "min": 0, "max": 0}]},
    {"id": 5, "prompt": "Negative 2", "checks": [{"name": "skill-off", "type": "tool_used", "tool": "Skill", "min": 0, "max": 0}]},
    {"id": 6, "prompt": "Negative 3 (false trigger)", "checks": [{"name": "skill-off", "type": "tool_used", "tool": "Skill", "min": 0, "max": 0}]}
  ]
}`
	plan := `{"version":1,"suites":{"act":{"format":"evalspan","file":"evals/act.json"}},"targets":{"main":{"adapter":"replay","model":"replay-model-1"}}}`

	t.Run("with coverage", func(t *testing.T) {
		t.Parallel()
		s := newSandbox(t)
		s.newCheckedAdapter("replay", fullCapabilitiesDescribe("7.2.0"), extraRuns, nil)
		s.writeSuite("evals/act.json", suite)
		planPath := s.writePlan("plan.json", plan)

		res := s.runAnswering("y\n", "--json", "1", "run", planPath)
		if res.exit != 1 {
			t.Fatalf("exit = %d, want 1\n%s\n%s", res.exit, res.stdout, res.stderr)
		}
		r := decodeSummary(t, res.stdout)
		env, shown := s.runJSON("show", r.Batch)
		if shown.exit != 0 || !env.OK {
			t.Fatalf("show: exit %d\n%s", shown.exit, shown.stdout)
		}
		sr := decodeSummary(t, shown.stdout)
		if sr.Activation == nil {
			t.Fatalf("activation metrics missing: %s", shown.stdout)
		}
		a := sr.Activation
		if a.TruePositives != 2 || a.FalseNegatives != 1 || a.TrueNegatives != 2 || a.FalsePositives != 1 ||
			a.Inconclusive != 0 || a.GraderErrors != 0 || a.Ungraded != 0 || a.SetAside != 0 {
			t.Errorf("activation counts = %+v", a)
		}
		if !approx(a.Precision, 2.0/3.0) || !approx(a.Recall, 2.0/3.0) || !approx(a.F1, 2.0/3.0) || !approx(a.FalseTriggerRate, 1.0/3.0) {
			t.Errorf("activation rates = %+v", a)
		}
		if sr.Evaluations[0].Activation == nil || sr.Evaluations[0].Activation.TruePositives != 2 {
			t.Errorf("evaluation activation = %+v", sr.Evaluations[0].Activation)
		}
		plain := s.run("show", r.Batch)
		for _, want := range []string{"activation metrics:", "TP=2", "FN=1", "TN=2", "FP=1", "inconclusive=0", "precision=0.6667", "recall=0.6667", "F1=0.6667", "false-trigger rate=0.3333"} {
			if !strings.Contains(plain.stdout, want) {
				t.Errorf("plain show lacks %q:\n%s", want, plain.stdout)
			}
		}
	})

	t.Run("without coverage inconclusive never becomes TN or FN", func(t *testing.T) {
		t.Parallel()
		s := newSandbox(t)
		a := s.newReplayAdapter("replay", nil, "", 0)
		s.writeCheckedFixture(a, fullCapabilitiesDescribe("7.2.0"), passingCompatRuns(), extraRuns, nil)
		a.register("replay")
		s.writeSuite("evals/act.json", suite)
		planPath := s.writePlan("plan.json", plan)

		res := s.runAnswering("y\n", "--json", "1", "run", planPath)
		if res.exit != 4 {
			t.Fatalf("exit = %d, want 4\n%s", res.exit, res.stdout)
		}
		r := decodeSummary(t, res.stdout)
		if r.Activation == nil {
			t.Fatalf("activation missing")
		}
		got := r.Activation
		if got.TruePositives != 2 || got.FalseNegatives != 0 || got.TrueNegatives != 0 || got.FalsePositives != 1 || got.Inconclusive != 3 {
			t.Errorf("without coverage activation = %+v", got)
		}
		if !approx(got.Precision, 2.0/3.0) || !approx(got.Recall, 1.0) || !approx(got.F1, 0.8) || !approx(got.FalseTriggerRate, 1.0) {
			t.Errorf("without coverage rates = %+v", got)
		}
	})

	t.Run("only inconclusive negative controls leave falseTriggerRate null", func(t *testing.T) {
		t.Parallel()
		s := newSandbox(t)
		a := s.newReplayAdapter("replay", noSkillReq, "ok\n", 0)
		a.register("replay")
		negOnly := `{"version":1,"evals":[{"id":1,"prompt":"Neg","checks":[{"name":"skill-off","type":"tool_used","tool":"Skill","min":0,"max":0}]}]}`
		s.writeSuite("evals/act.json", negOnly)
		planPath := s.writePlan("plan.json", plan)

		res := s.runAnswering("y\n", "--json", "1", "run", planPath)
		if res.exit != 3 {
			t.Fatalf("exit = %d, want 3\n%s", res.exit, res.stdout)
		}
		r := decodeSummary(t, res.stdout)
		if r.Activation == nil || r.Activation.TrueNegatives != 0 || r.Activation.Inconclusive != 1 ||
			r.Activation.Precision != nil || r.Activation.Recall != nil || r.Activation.F1 != nil || r.Activation.FalseTriggerRate != nil {
			t.Errorf("inconclusive negative activation = %+v", r.Activation)
		}
		plain := s.run("show", r.Batch)
		if !strings.Contains(plain.stdout, "false-trigger rate=unknown") {
			t.Errorf("plain show should say false-trigger rate=unknown:\n%s", plain.stdout)
		}
	})

	for _, tc := range []struct {
		name, bounds string
		events       []string
		fp, fn       int
	}{
		{"false positive only", `"min":0,"max":0`, skillReq, 1, 0},
		{"false negative only", `"min":1`, noSkillReq, 0, 1},
		{"true negative only", `"min":0,"max":0`, noSkillReq, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := newSandbox(t)
			s.newCheckedAdapter("replay", fullCapabilitiesDescribe("7.2.0"), nil, map[string]any{"events": rawEvents(tc.events), "harnessOutput": "ok\n"})
			s.writeSuite("evals/act.json", `{"version":1,"evals":[{"id":1,"prompt":"Check geo","checks":[{"name":"geo","type":"tool_used","tool":"Skill",`+tc.bounds+`}]}]}`)
			res := s.runAnswering("y\n", "--json", "1", "run", s.writePlan("plan.json", plan))
			if res.exit != tc.fp+tc.fn {
				t.Fatalf("exit %d: %s", res.exit, res.stdout)
			}
			r := decodeSummary(t, res.stdout)
			env, shown := s.runJSON("show", r.Batch)
			if shown.exit != 0 || !env.OK {
				t.Fatalf("show: %s", shown.stdout)
			}
			want := "F1=unknown,"
			if tc.fp+tc.fn > 0 {
				want = "F1=0,"
			}
			for _, a := range []*activationSummary{r.Activation, decodeSummary(t, shown.stdout).Activation} {
				if a == nil || a.FalsePositives != tc.fp || a.FalseNegatives != tc.fn || (a.Precision == nil) != (tc.fp == 0) || (a.Recall == nil) != (tc.fn == 0) ||
					tc.fp+tc.fn == 0 && a.F1 != nil || tc.fp+tc.fn > 0 && !approx(a.F1, 0) {
					t.Errorf("unexpected activation: %+v", a)
				}
			}
			if plain := s.run("show", r.Batch); plain.exit != 0 || !strings.Contains(plain.stdout, want) {
				t.Errorf("want %s in %s", want, plain.stdout)
			}
		})
	}

	t.Run("zero TP with FP and FN produces zero F1 without NaN", func(t *testing.T) {
		t.Parallel()
		s := newSandbox(t)
		s.newCheckedAdapter("replay", fullCapabilitiesDescribe("7.2.0"), []map[string]any{
			{"when": map[string]any{"case": "act:1"}, "events": rawEvents(noSkillReq), "harnessOutput": "ok\n"},
			{"when": map[string]any{"case": "act:2"}, "events": rawEvents(skillReq), "harnessOutput": "ok\n"},
		}, nil)
		zeroTP := `{"version":1,"evals":[
			{"id":1,"prompt":"Pos missed","checks":[{"name":"on","type":"tool_used","tool":"Skill","min":1}]},
			{"id":2,"prompt":"Neg triggered","checks":[{"name":"off","type":"tool_used","tool":"Skill","min":0,"max":0}]}
		]}`
		s.writeSuite("evals/act.json", zeroTP)
		planPath := s.writePlan("plan.json", plan)

		res := s.runAnswering("y\n", "--json", "1", "run", planPath)
		if res.exit != 1 {
			t.Fatalf("exit = %d, want 1\n%s", res.exit, res.stdout)
		}
		r := decodeSummary(t, res.stdout)
		if r.Activation == nil || !approx(r.Activation.Precision, 0) || !approx(r.Activation.Recall, 0) || !approx(r.Activation.F1, 0) || !approx(r.Activation.FalseTriggerRate, 1) {
			t.Errorf("zero TP activation = %+v", r.Activation)
		}
	})

	t.Run("no qualifying activation checks leaves activation null", func(t *testing.T) {
		t.Parallel()
		s := newSandbox(t)
		s.newCheckedAdapter("replay", fullCapabilitiesDescribe("7.2.0"), nil, map[string]any{"events": rawEvents(skillReq), "harnessOutput": "ok\n"})
		noAct := `{"version":1,"evals":[{"id":1,"prompt":"Non-qualifying","checks":[
			{"name":"skill-adherence","type":"tool_used","tool":"Skill","min":1,"category":"adherence"},
			{"name":"skill-range","type":"tool_used","tool":"Skill","min":0,"max":2},
			{"name":"regex-act","type":"regex","pattern":"Port Amsel","category":"activation"}
		]}]}`
		s.writeSuite("evals/act.json", noAct)
		planPath := s.writePlan("plan.json", plan)

		res := s.runAnswering("y\n", "--json", "1", "run", planPath)
		r := decodeSummary(t, res.stdout)
		if res.exit != 0 || r.Activation != nil {
			t.Errorf("exit %d, activation = %+v, want nil", res.exit, r.Activation)
		}
	})

	t.Run("over-triggered bounded positive check is not a false negative", func(t *testing.T) {
		t.Parallel()
		s := newSandbox(t)
		twoSkillReq := []string{
			evStart, evSettings,
			`{"type":"request","id":"r-1","agent":"caller","tool":"skill","input":{"skill":"geo"},"equivalent":{"tool":"Skill","input":{"skill":"geo"}}}`,
			`{"type":"result","request":"r-1","status":"succeeded"}`,
			`{"type":"request","id":"r-2","agent":"caller","tool":"skill","input":{"skill":"geo"},"equivalent":{"tool":"Skill","input":{"skill":"geo"}}}`,
			`{"type":"result","request":"r-2","status":"succeeded"}`,
			evAnswer, evEnd,
		}
		s.newCheckedAdapter("replay", fullCapabilitiesDescribe("7.2.0"), []map[string]any{
			{"when": map[string]any{"case": "act:1"}, "events": rawEvents(twoSkillReq), "harnessOutput": "ok\n"},
			{"when": map[string]any{"case": "act:2"}, "events": rawEvents(noSkillReq), "harnessOutput": "ok\n"},
		}, nil)
		bounded := `{"version":1,"evals":[
			{"id":1,"prompt":"Over-triggered","checks":[{"name":"once","type":"tool_used","tool":"Skill","min":1,"max":1}]},
			{"id":2,"prompt":"Never triggered","checks":[{"name":"once","type":"tool_used","tool":"Skill","min":1,"max":1}]}
		]}`
		s.writeSuite("evals/act.json", bounded)
		planPath := s.writePlan("plan.json", plan)

		res := s.runAnswering("y\n", "--json", "1", "run", planPath)
		if res.exit != 1 {
			t.Fatalf("exit = %d, want 1\n%s", res.exit, res.stdout)
		}
		r := decodeSummary(t, res.stdout)
		if r.Categories.Activation.Failed != 2 || r.Activation == nil || r.Activation.TruePositives != 1 || r.Activation.FalseNegatives != 1 {
			t.Errorf("bounded positive = cat %+v act %+v", r.Categories.Activation, r.Activation)
		}
		writeDoc := savedResultWriter(t, r.Folder)
		writeDoc(func(doc map[string]any) {
			trialOf(doc)["findings"].([]any)[0].(map[string]any)["reason"] = "more requests than allowed"
		})
		env, shown := s.runJSON("show", r.Batch)
		if shown.exit != 0 || !env.OK || decodeSummary(t, shown.stdout).Activation.TruePositives != 1 {
			t.Fatalf("explanation changed activation metrics: %s", shown.stdout)
		}
		writeDoc(func(doc map[string]any) {
			trialOf(doc)["findings"].([]any)[0].(map[string]any)["matches"] = 1
		})
		env, shown = s.runJSON("show", r.Batch)
		expectError(t, env, shown, 6, "batch_unreadable")
	})

	t.Run("under-triggered positive Skill check with at most in input_match stays FN", func(t *testing.T) {
		t.Parallel()
		s := newSandbox(t)
		oneAtMost := []string{
			evStart, evSettings,
			`{"type":"request","id":"r-1","agent":"caller","tool":"skill","input":{"note":"at most one"},"equivalent":{"tool":"Skill","input":{"note":"at most one"}}}`,
			`{"type":"result","request":"r-1","status":"succeeded"}`,
			evAnswer, evEnd,
		}
		oneSuffix := []string{
			evStart, evSettings,
			`{"type":"request","id":"r-1","agent":"caller","tool":"skill","input":{"note":", and at most 1 were allowed"},"equivalent":{"tool":"Skill","input":{"note":", and at most 1 were allowed"}}}`,
			`{"type":"result","request":"r-1","status":"succeeded"}`,
			evAnswer, evEnd,
		}
		twoAtMost := []string{
			evStart, evSettings,
			`{"type":"request","id":"r-1","agent":"caller","tool":"skill","input":{"note":"at most one"},"equivalent":{"tool":"Skill","input":{"note":"at most one"}}}`,
			`{"type":"result","request":"r-1","status":"succeeded"}`,
			`{"type":"request","id":"r-2","agent":"caller","tool":"skill","input":{"note":"at most two"},"equivalent":{"tool":"Skill","input":{"note":"at most two"}}}`,
			`{"type":"result","request":"r-2","status":"succeeded"}`,
			evAnswer, evEnd,
		}
		s.newCheckedAdapter("replay", fullCapabilitiesDescribe("7.2.0"), []map[string]any{
			{"when": map[string]any{"case": "act:1"}, "events": rawEvents(oneAtMost), "harnessOutput": "ok\n"},
			{"when": map[string]any{"case": "act:2"}, "events": rawEvents(oneSuffix), "harnessOutput": "ok\n"},
			{"when": map[string]any{"case": "act:3"}, "events": rawEvents(twoAtMost), "harnessOutput": "ok\n"},
		}, nil)
		suiteWithPhrase := `{"version":1,"evals":[
			{"id":1,"prompt":"Under-triggered with at most","checks":[{"name":"need-2","type":"tool_used","tool":"Skill","input_match":"at most","min":2}]},
			{"id":2,"prompt":"Under-triggered with suffix phrase","checks":[{"name":"need-2","type":"tool_used","tool":"Skill","input_match":", and at most 1 were allowed","min":2}]},
			{"id":3,"prompt":"Control over-triggered with at most","checks":[{"name":"at-most-1","type":"tool_used","tool":"Skill","input_match":"at most","min":1,"max":1}]}
		]}`
		s.writeSuite("evals/act.json", suiteWithPhrase)
		planPath := s.writePlan("plan.json", plan)

		res := s.runAnswering("y\n", "--json", "1", "run", planPath)
		if res.exit != 1 {
			t.Fatalf("exit = %d, want 1\n%s", res.exit, res.stdout)
		}
		r := decodeSummary(t, res.stdout)
		if r.Categories.Activation.Failed != 3 || r.Activation == nil || r.Activation.TruePositives != 1 || r.Activation.FalseNegatives != 2 {
			t.Errorf("input_match at most = cat %+v act %+v", r.Categories.Activation, r.Activation)
		}
	})
}

func TestModelNotReportedCountsWhileWrongModelIsSetAside(t *testing.T) {
	t.Parallel()
	suite := `{"version":1,"evals":[{"id":1,"prompt":"Model handling","checks":[
		{"name":"ans","type":"regex","pattern":"Port Amsel"},
		{"name":"skill","type":"tool_used","tool":"Skill","min":1}
	]}]}`
	skillEvent := `{"type":"request","id":"r-1","agent":"caller","tool":"skill","input":{"skill":"geo"},"equivalent":{"tool":"Skill","input":{"skill":"geo"}}}`
	noModelSettings := `{"type":"settings","effort":"low","tools":[],"skills":[],"permissionMode":"default","invokedSkills":[],"missing":["model"]}`
	otherModelSettings := strings.Replace(evSettings, "replay-model-1", "replay-model-2", 1)

	for _, tc := range []struct {
		name          string
		events        []string
		exit          int
		status        string
		modelStatus   string
		passed        int
		failed        int
		setAside      int
		tp            int
		actSetAside   int
		adapterErrors int
		plainHas      string
	}{
		{
			name:        "no model reported passes and counts",
			events:      []string{evStart, noModelSettings, skillEvent, evAnswer, evEnd},
			exit:        0,
			status:      "completed",
			modelStatus: "model not reported",
			passed:      2,
			tp:          1,
			plainHas:    "model: not reported",
		},
		{
			name:        "no model reported fails and counts",
			events:      []string{evStart, noModelSettings, skillEvent, `{"type":"message","agent":"caller","text":"Lindmark","final":true}`, evEnd},
			exit:        1,
			status:      "completed",
			modelStatus: "model not reported",
			passed:      1,
			failed:      1,
			tp:          1,
			plainHas:    "model: not reported",
		},
		{
			name:        "different model is set aside and left out of counts and activation",
			events:      []string{evStart, otherModelSettings, skillEvent, evAnswer, evEnd},
			exit:        3,
			status:      "set aside",
			modelStatus: "different model",
			setAside:    1,
			actSetAside: 1,
			plainHas:    "the plan named replay-model-1 and the adapter reported replay-model-2",
		},
		{
			name:   "malformed event after model mismatch",
			events: []string{evStart, otherModelSettings, evAnswer, `{"type":"message",`},
			exit:   3, status: "set aside", modelStatus: "different model",
			setAside: 1, actSetAside: 1, adapterErrors: 1, plainHas: "1 adapter errors",
		},
		{
			name:   "malformed event after matching model",
			events: []string{evStart, evSettings, evAnswer, `{"type":"message",`},
			exit:   3, status: "adapter error", modelStatus: "matched",
			adapterErrors: 1, plainHas: "1 adapter errors",
		},
		{
			name:        "planned model matches (control)",
			events:      []string{evStart, evSettings, skillEvent, evAnswer, evEnd},
			exit:        0,
			status:      "completed",
			modelStatus: "matched",
			passed:      2,
			tp:          1,
			plainHas:    "model: replay-model-1",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := newSandbox(t)
			s.newCheckedAdapter("replay", fullCapabilitiesDescribe("7.2.0"), nil, map[string]any{
				"events": rawEvents(tc.events), "harnessOutput": "ok\n",
			})
			planPath := s.writePlan("plan.json", planFor(s.writeSuite("evals/m.json", suite), "replay"))

			res := s.runAnswering("y\n", "--json", "1", "run", planPath)
			if res.exit != tc.exit {
				t.Fatalf("exit = %d, want %d\n%s", res.exit, tc.exit, res.stdout)
			}
			r := decodeSummary(t, res.stdout)
			tr := r.Evaluations[0].Trials[0]
			if tr.Status != tc.status || tr.ModelStatus == nil || *tr.ModelStatus != tc.modelStatus {
				t.Errorf("status=%q modelStatus=%v, want %q %q", tr.Status, tr.ModelStatus, tc.status, tc.modelStatus)
			}
			if r.Counts["passed"] != tc.passed || r.Counts["failed"] != tc.failed || r.Counts["setAside"] != tc.setAside {
				t.Errorf("counts = %v", r.Counts)
			}
			env, shown := s.runJSON("show", r.Batch)
			if shown.exit != 0 || !env.OK {
				t.Fatalf("show: %s", shown.stdout)
			}
			for _, got := range []summaryResult{r, decodeSummary(t, shown.stdout)} {
				for _, counts := range []map[string]int{got.Counts, got.Evaluations[0].Counts} {
					if counts["adapterErrors"] != tc.adapterErrors || counts["erroredTrials"] != tc.adapterErrors || counts["setAside"] != tc.setAside || counts["completedTrials"]+counts["incompleteTrials"]+counts["setAside"] != 1 {
						t.Errorf("adapter error accounting: %v", counts)
					}
				}
			}
			if tc.setAside == 1 {
				if len(tr.Findings) != 2 || tr.Answer == nil || r.Categories.Correctness.SetAside != 1 || r.Categories.Correctness.Score != nil {
					t.Errorf("set aside trial lost inspection or polluted category: trial=%+v corr=%+v", tr, r.Categories.Correctness)
				}
			}
			if r.Activation == nil || r.Activation.TruePositives != tc.tp || r.Activation.SetAside != tc.actSetAside {
				t.Errorf("activation = %+v", r.Activation)
			}
			plain := s.run("show", r.Batch)
			if plain.exit != 0 || !strings.Contains(plain.stdout, tc.plainHas) {
				t.Errorf("plain show lacks %q:\n%s", tc.plainHas, plain.stdout)
			}
		})
	}
}

func savedResultWriter(t *testing.T, folder string) func(func(map[string]any)) {
	t.Helper()
	saved := filepath.Join(folder, "result.json")
	original, err := os.ReadFile(saved)
	if err != nil {
		t.Fatal(err)
	}
	return func(mutate func(map[string]any)) {
		t.Helper()
		var doc map[string]any
		if err := json.Unmarshal(original, &doc); err != nil {
			t.Fatal(err)
		}
		mutate(doc)
		data, err := json.MarshalIndent(doc, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(saved, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func makeLegacyResult(doc map[string]any) {
	delete(doc, "categories")
	delete(doc, "authorizationFailed")
	delete(doc, "activation")
	counts := doc["counts"].(map[string]any)
	for _, k := range []string{"adapterErrors", "setupErrors", "erroredTrials", "missingTrials", "ungraded"} {
		delete(counts, k)
	}
	for _, rawEv := range doc["evaluations"].([]any) {
		ev := rawEv.(map[string]any)
		delete(ev, "counts")
		delete(ev, "categories")
		delete(ev, "authorizationFailed")
		delete(ev, "activation")
		for _, rawTr := range ev["trials"].([]any) {
			tr := rawTr.(map[string]any)
			delete(tr, "modelStatus")
			delete(tr, "adapterFailed")
			for _, rawF := range tr["findings"].([]any) {
				f := rawF.(map[string]any)
				delete(f, "weight")
				delete(f, "activation")
			}
		}
	}
}

func TestActivationMetricsValidateSavedToolEvidence(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.newCheckedAdapter("replay", fullCapabilitiesDescribe("7.2.0"), nil, map[string]any{
		"events": rawEvents(skillActivationEvents()), "harnessOutput": "ok\n",
	})
	suite := `{"version":1,"evals":[{"id":1,"prompt":"Request geo only","checks":[
		{"name":"on","type":"tool_used","tool":"Skill","min":1,"max":1},
		{"name":"off","type":"tool_used","tool":"Skill","input_match":"other","min":0,"max":0},
		{"name":"custom","type":"tool_used","tool":"Skill request(s)","category":"activation","min":0,"max":0}
	]}]}`
	path := s.writePlan("plan.json", planFor(s.writeSuite("evals/geo.json", suite), "replay"))
	res := s.runAnswering("y\n", "--json", "1", "run", path)
	if res.exit != 0 {
		t.Fatalf("run: %s", res.stdout)
	}
	r := decodeSummary(t, res.stdout)
	env, shown := s.runJSON("show", r.Batch)
	if shown.exit != 0 || !env.OK {
		t.Fatalf("custom tool rejected: %s", shown.stdout)
	}
	for _, got := range []summaryResult{r, decodeSummary(t, shown.stdout)} {
		if got.Activation == nil || got.Activation.TruePositives != 1 || got.Activation.TrueNegatives != 1 || got.Evaluations[0].Trials[0].Findings[2].Activation != nil {
			t.Fatalf("custom tool counted as Skill: %+v", got.Activation)
		}
	}
	writeDoc := savedResultWriter(t, r.Folder)
	for _, tc := range []struct{ index, matches int }{{0, 0}, {0, 2}, {1, 1}, {0, -1}, {1, -1}} {
		writeDoc(func(doc map[string]any) {
			f := trialOf(doc)["findings"].([]any)[tc.index].(map[string]any)
			if tc.matches < 0 {
				delete(f, "matches")
			} else {
				f["matches"] = tc.matches
			}
		})
		env, shown := s.runJSON("show", r.Batch)
		expectError(t, env, shown, 6, "batch_unreadable")
	}
}

func TestShowValidatesMissingTrialsUngradedChecksLegacyRecordsAndTampering(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.newCheckedAdapter("replay", fullCapabilitiesDescribe("7.2.0"), nil, map[string]any{
		"events": rawEvents(skillActivationEvents()), "harnessOutput": "ok\n",
	})
	suite := `{"version":1,"evals":[{"id":1,"prompt":"Check summary validation","checks":[
		{"name":"ans","type":"regex","pattern":"Port Amsel","weight":2},
		{"name":"skill","type":"tool_used","tool":"Skill","min":1}
	]}]}`
	planPath := s.writePlan("plan.json", planFor(s.writeSuite("evals/v.json", suite), "replay"))

	res := s.runAnswering("y\n", "--json", "1", "run", planPath)
	if res.exit != 0 {
		t.Fatalf("run: exit %d\n%s", res.exit, res.stdout)
	}
	r := decodeSummary(t, res.stdout)
	writeDoc := savedResultWriter(t, r.Folder)

	writeDoc(func(doc map[string]any) {
		doc["outcome"] = "incomplete"
		doc["exitCode"] = 3
		counts := doc["counts"].(map[string]any)
		counts["plannedTrials"] = 2
		counts["missingTrials"] = 1
		evCounts := doc["evaluations"].([]any)[0].(map[string]any)["counts"].(map[string]any)
		evCounts["plannedTrials"] = 2
		evCounts["missingTrials"] = 1
	})
	env, shown := s.runJSON("show", r.Batch)
	if shown.exit != 0 || !env.OK {
		t.Fatalf("missing trial batch rejected: exit %d\n%s", shown.exit, shown.stdout)
	}
	sr := decodeSummary(t, shown.stdout)
	if sr.Counts["plannedTrials"] != 2 || sr.Counts["missingTrials"] != 1 || sr.ExitCode != 3 {
		t.Errorf("missing trial counts = %v, exitCode %d", sr.Counts, sr.ExitCode)
	}
	if plain := s.run("show", r.Batch); plain.exit != 0 || !strings.Contains(plain.stdout, "1 missing") {
		t.Errorf("plain show missing trial:\n%s", plain.stdout)
	}

	writeDoc(func(doc map[string]any) {
		doc["outcome"] = "incomplete"
		doc["exitCode"] = 3
		counts := doc["counts"].(map[string]any)
		counts["passed"] = 1
		counts["ungraded"] = 1
		cats := doc["categories"].(map[string]any)
		corr := cats["correctness"].(map[string]any)
		corr["passed"] = 0
		corr["ungraded"] = 1
		corr["passedWeight"] = 0
		corr["decidedWeight"] = 0
		corr["score"] = nil
		ev := doc["evaluations"].([]any)[0].(map[string]any)
		evCounts := ev["counts"].(map[string]any)
		evCounts["passed"] = 1
		evCounts["ungraded"] = 1
		evCorr := ev["categories"].(map[string]any)["correctness"].(map[string]any)
		evCorr["passed"] = 0
		evCorr["ungraded"] = 1
		evCorr["passedWeight"] = 0
		evCorr["decidedWeight"] = 0
		evCorr["score"] = nil
		finding := ev["trials"].([]any)[0].(map[string]any)["findings"].([]any)[0].(map[string]any)
		finding["outcome"] = "ungraded"
	})
	env, shown = s.runJSON("show", r.Batch)
	if shown.exit != 0 || !env.OK {
		t.Fatalf("ungraded check batch rejected: exit %d\n%s", shown.exit, shown.stdout)
	}
	sr = decodeSummary(t, shown.stdout)
	if sr.Counts["ungraded"] != 1 || sr.Categories.Correctness.Ungraded != 1 || sr.Categories.Correctness.Score != nil || sr.ExitCode != 3 {
		t.Errorf("ungraded summary = counts %v corr %+v", sr.Counts, sr.Categories.Correctness)
	}
	if plain := s.run("show", r.Batch); plain.exit != 0 || !strings.Contains(plain.stdout, "1 ungraded") {
		t.Errorf("plain show ungraded:\n%s", plain.stdout)
	}

	writeDoc(makeLegacyResult)
	env, shown = s.runJSON("show", r.Batch)
	if shown.exit != 0 || !env.OK {
		t.Fatalf("legacy pre-137 batch rejected: exit %d\n%s", shown.exit, shown.stdout)
	}
	sr = decodeSummary(t, shown.stdout)
	if sr.Categories == nil || sr.Categories.Correctness.Passed != 1 || sr.Categories.Activation.Passed != 1 {
		t.Errorf("legacy recomputed categories = %+v", sr.Categories)
	}
	tr := sr.Evaluations[0].Trials[0]
	if tr.ModelStatus == nil || *tr.ModelStatus != "matched" || tr.Findings[1].Activation == nil || *tr.Findings[1].Activation != "positive" || sr.Activation == nil || sr.Activation.TruePositives != 1 || sr.ActivationUnknown != "" {
		t.Errorf("legacy model or activation not recovered: %s", shown.stdout)
	}
	planFile := filepath.Join(r.Folder, "plan.json")
	if err := os.Rename(planFile, planFile+".saved"); err != nil {
		t.Fatal(err)
	}
	env, shown = s.runJSON("show", r.Batch)
	if shown.exit != 0 || !env.OK {
		t.Fatalf("legacy batch without plan rejected: %s", shown.stdout)
	}
	sr = decodeSummary(t, shown.stdout)
	if sr.Activation != nil || sr.ActivationUnknown == "" || sr.Evaluations[0].Trials[0].Findings[1].Activation != nil {
		t.Errorf("legacy activation without check metadata: %s", shown.stdout)
	}
	if plain := s.run("show", r.Batch); plain.exit != 0 || !strings.Contains(plain.stdout, "activation metrics: unknown") {
		t.Errorf("legacy unknown activation: %s", plain.stdout)
	}
	if err := os.WriteFile(planFile, []byte(`{"cases":[]`), 0o600); err != nil {
		t.Fatal(err)
	}
	env, shown = s.runJSON("show", r.Batch)
	expectError(t, env, shown, 6, "batch_unreadable")
	if err := os.Rename(planFile+".saved", planFile); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name   string
		mutate func(doc map[string]any)
	}{
		{"passed Skill check with zero matches", func(doc map[string]any) {
			trialOf(doc)["findings"].([]any)[1].(map[string]any)["matches"] = 0
		}},
		{"tampered category score", func(doc map[string]any) {
			doc["categories"].(map[string]any)["correctness"].(map[string]any)["score"] = 0.5
		}},
		{"tampered authorizationFailed", func(doc map[string]any) {
			doc["authorizationFailed"] = true
		}},
		{"tampered activation TP", func(doc map[string]any) {
			doc["activation"].(map[string]any)["truePositives"] = 9
		}},
		{"missing batch adapterErrors", func(doc map[string]any) {
			delete(doc["counts"].(map[string]any), "adapterErrors")
		}},
		{"missing evaluation ungraded", func(doc map[string]any) {
			delete(doc["evaluations"].([]any)[0].(map[string]any)["counts"].(map[string]any), "ungraded")
		}},
		{"tampered adapterErrors", func(doc map[string]any) {
			doc["counts"].(map[string]any)["adapterErrors"] = 1
		}},
		{"tampered missingTrials", func(doc map[string]any) {
			doc["counts"].(map[string]any)["missingTrials"] = 1
		}},
		{"tampered ungraded", func(doc map[string]any) {
			doc["counts"].(map[string]any)["ungraded"] = 1
		}},
		{"tampered modelStatus", func(doc map[string]any) {
			trialOf(doc)["modelStatus"] = "model not reported"
		}},
		{"invalid category", func(doc map[string]any) {
			trialOf(doc)["findings"].([]any)[0].(map[string]any)["category"] = "safety"
		}},
		{"zero weight", func(doc map[string]any) {
			trialOf(doc)["findings"].([]any)[0].(map[string]any)["weight"] = 0
		}},
		{"activation polarity on regex", func(doc map[string]any) {
			trialOf(doc)["findings"].([]any)[0].(map[string]any)["activation"] = "positive"
		}},
		{"erased Skill activation polarity and summary", func(doc map[string]any) {
			trialOf(doc)["findings"].([]any)[1].(map[string]any)["activation"] = nil
			doc["activation"] = nil
			doc["evaluations"].([]any)[0].(map[string]any)["activation"] = nil
		}},
		{"flipped Skill activation polarity", func(doc map[string]any) {
			trialOf(doc)["findings"].([]any)[1].(map[string]any)["activation"] = "negative"
			for _, target := range []map[string]any{doc, doc["evaluations"].([]any)[0].(map[string]any)} {
				act := target["activation"].(map[string]any)
				act["truePositives"] = 0
				act["trueNegatives"] = 1
				act["precision"] = nil
				act["recall"] = nil
				act["f1"] = nil
				act["falseTriggerRate"] = 0
			}
		}},
		{"spoofed activation polarity on non-Skill tool_used", func(doc map[string]any) {
			f := trialOf(doc)["findings"].([]any)[1].(map[string]any)
			f["expected"] = "at least 1 Read request(s)"
		}},
		{"ungraded check stripped of summary fields", func(doc map[string]any) {
			makeLegacyResult(doc)
			doc["counts"].(map[string]any)["passed"] = 1
			doc["outcome"] = "incomplete"
			doc["exitCode"] = 3
			trialOf(doc)["findings"].([]any)[0].(map[string]any)["outcome"] = "ungraded"
		}},
		{"explicit null categories", func(doc map[string]any) {
			doc["categories"] = nil
		}},
		{"explicit null authorizationFailed", func(doc map[string]any) {
			doc["authorizationFailed"] = nil
		}},
		{"explicit null evaluation counts", func(doc map[string]any) {
			doc["evaluations"].([]any)[0].(map[string]any)["counts"] = nil
		}},
		{"explicit null finding weight", func(doc map[string]any) {
			trialOf(doc)["findings"].([]any)[0].(map[string]any)["weight"] = nil
		}},
		{"all 137 summary fields explicitly null", func(doc map[string]any) {
			doc["categories"] = nil
			doc["authorizationFailed"] = nil
			doc["activation"] = nil
			ev := doc["evaluations"].([]any)[0].(map[string]any)
			ev["counts"] = nil
			ev["categories"] = nil
			ev["authorizationFailed"] = nil
			ev["activation"] = nil
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeDoc(tc.mutate)
			env, shown = s.runJSON("show", r.Batch)
			expectError(t, env, shown, 6, "batch_unreadable")
		})
	}
}

func TestMultiTargetEvaluationsSummarizeCategoriesAndActivationSeparately(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	skillEvents := skillActivationEvents()
	noSkillEvents := noSkillActivationEvents()
	s.newCheckedAdapter("good", fullCapabilitiesDescribe("7.2.0"), []map[string]any{
		{"when": map[string]any{"case": "mt:1"}, "events": rawEvents(skillEvents), "harnessOutput": "ok\n"},
		{"when": map[string]any{"case": "mt:2"}, "events": rawEvents(noSkillEvents), "harnessOutput": "ok\n"},
	}, nil)
	s.newCheckedAdapter("bad", fullCapabilitiesDescribe("7.2.0"), []map[string]any{
		{"when": map[string]any{"case": "mt:1"}, "events": rawEvents(noSkillEvents), "harnessOutput": "ok\n"},
		{"when": map[string]any{"case": "mt:2"}, "events": rawEvents(skillEvents), "harnessOutput": "ok\n"},
	}, nil)

	suite := `{"version":1,"evals":[
		{"id":1,"prompt":"Pos","checks":[{"name":"on","type":"tool_used","tool":"Skill","min":1}]},
		{"id":2,"prompt":"Neg","checks":[{"name":"off","type":"tool_used","tool":"Skill","min":0,"max":0}]}
	]}`
	plan := `{
  "version": 1,
  "suites": {"mt": {"format": "evalspan", "file": "evals/mt.json"}},
  "targets": {
    "alpha": {"adapter": "good", "model": "replay-model-1"},
    "beta": {"adapter": "bad", "model": "replay-model-1"}
  }
}`
	s.writeSuite("evals/mt.json", suite)
	planPath := s.writePlan("plan.json", plan)

	res := s.runAnswering("y\n", "--json", "1", "run", planPath)
	if res.exit != 1 {
		t.Fatalf("exit = %d, want 1\n%s", res.exit, res.stdout)
	}
	r := decodeSummary(t, res.stdout)
	if len(r.Evaluations) != 2 {
		t.Fatalf("evaluations = %d, want 2", len(r.Evaluations))
	}
	alpha, beta := r.Evaluations[0], r.Evaluations[1]
	if alpha.Target != "alpha" || alpha.Categories == nil || alpha.Categories.Activation.Passed != 2 || alpha.Categories.Activation.Failed != 0 || !approx(alpha.Categories.Activation.Score, 1) {
		t.Errorf("alpha categories = %+v", alpha.Categories)
	}
	if alpha.Activation == nil || !approx(alpha.Activation.Precision, 1) || !approx(alpha.Activation.Recall, 1) || !approx(alpha.Activation.FalseTriggerRate, 0) {
		t.Errorf("alpha activation = %+v", alpha.Activation)
	}
	if beta.Target != "beta" || beta.Categories == nil || beta.Categories.Activation.Passed != 0 || beta.Categories.Activation.Failed != 2 || !approx(beta.Categories.Activation.Score, 0) {
		t.Errorf("beta categories = %+v", beta.Categories)
	}
	if beta.Activation == nil || !approx(beta.Activation.Precision, 0) || !approx(beta.Activation.Recall, 0) || !approx(beta.Activation.FalseTriggerRate, 1) {
		t.Errorf("beta activation = %+v", beta.Activation)
	}
	if r.Activation != nil {
		t.Errorf("multi-target batch activation = %+v, want nil (do not pool across targets)", r.Activation)
	}
	plain := s.run("show", r.Batch)
	if plain.exit != 0 || !strings.Contains(plain.stdout, "Evaluation alpha") || !strings.Contains(plain.stdout, "Evaluation beta") || strings.Count(plain.stdout, "activation metrics:") != 2 {
		t.Errorf("plain show multi-target:\n%s", plain.stdout)
	}

	writeDoc := savedResultWriter(t, r.Folder)
	writeDoc(makeLegacyResult)
	legacyEnv, legacyShown := s.runJSON("show", r.Batch)
	if legacyShown.exit != 0 || !legacyEnv.OK {
		t.Fatalf("complete legacy multi-target batch rejected: exit %d\n%s", legacyShown.exit, legacyShown.stdout)
	}
	legacy := decodeSummary(t, legacyShown.stdout)
	if legacy.Activation != nil || legacy.Evaluations[0].Activation == nil || legacy.Evaluations[0].Activation.TrueNegatives != 1 || legacy.Evaluations[1].Activation == nil || legacy.Evaluations[1].Activation.FalsePositives != 1 {
		t.Errorf("legacy metrics were lost or pooled: %s", legacyShown.stdout)
	}

	writeDoc(func(doc map[string]any) {
		makeLegacyResult(doc)
		doc["counts"].(map[string]any)["plannedTrials"] = 5
		doc["outcome"] = "failed and incomplete"
		doc["exitCode"] = 4
	})
	env, shown := s.runJSON("show", r.Batch)
	expectError(t, env, shown, 6, "batch_unreadable")

	s3 := newSandbox(t)
	replay3 := s3.newReplayAdapter("replay", answerEvents("Port Amsel"), "ok\n", 0)
	replay3.register("replay")
	s3.writeSuite("evals/o.json", oneCaseSuite)
	plan3 := s3.writePlan("plan.json", `{
  "version": 1,
  "suites": {"o": {"format": "evalspan", "file": "evals/o.json"}},
  "targets": {
    "t1": {"adapter": "replay", "model": "replay-model-1"},
    "t2": {"adapter": "replay", "model": "replay-model-1"},
    "t3": {"adapter": "replay", "model": "replay-model-1"}
  }
}`)
	res3 := s3.runAnswering("y\n", "--json", "1", "run", plan3)
	if res3.exit != 0 {
		t.Fatalf("3-target run: exit %d\n%s", res3.exit, res3.stdout)
	}
	r3 := decodeSummary(t, res3.stdout)
	writeOverflow := savedResultWriter(t, r3.Folder)
	writeOverflow(func(doc map[string]any) {
		const maxInt64 = int64(^uint64(0) >> 1)
		overflowPlanned := []int64{maxInt64, maxInt64, 10}
		for i, rawEv := range doc["evaluations"].([]any) {
			evCounts := rawEv.(map[string]any)["counts"].(map[string]any)
			evCounts["plannedTrials"] = overflowPlanned[i]
			evCounts["missingTrials"] = overflowPlanned[i] - 1
		}
		doc["counts"].(map[string]any)["plannedTrials"] = 8
		doc["counts"].(map[string]any)["missingTrials"] = 5
		doc["outcome"] = "incomplete"
		doc["exitCode"] = 3
	})
	env3, shown3 := s3.runJSON("show", r3.Batch)
	expectError(t, env3, shown3, 6, "batch_unreadable")
}
