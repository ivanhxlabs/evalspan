package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestPairingLimitAppliesAfterFiltersBeforeAdapterChecks(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newReplayAdapter("replay", answerEvents("Port Amsel"), "", 0)
	replay.register("replay")
	var cases, targets []string
	for i := range 250 {
		cases = append(cases, `{"id":`+strconv.Itoa(i+1)+`,"prompt":"Capital?","checks":[{"name":"capital","type":"regex","pattern":"Port Amsel"}]}`)
	}
	for i := range 401 {
		targets = append(targets, `"t`+strconv.Itoa(i)+`":{}`)
	}
	s.writeSuite("geo.json", `{"version":1,"evals":[`+strings.Join(cases, ",")+`]}`)
	path := s.writePlan("plan.json", `{
	  "version": 1,
	  "suites": {"geo": {"format": "evalspan", "file": "geo.json"}},
	  "defaults": {"adapter": "replay", "model": "replay-model-1"},
	  "targets": {`+strings.Join(targets, ",")+`}
	}`)
	before := replay.launches()
	for _, command := range []string{"preview", "run"} {
		env, res := s.runJSON(command, path)
		expectError(t, env, res, 2, "plan_invalid")
	}
	if replay.launches() != before {
		t.Fatal("oversized selection launched the adapter")
	}
	env, res := s.runJSON("preview", path, "--target", "t0")
	if res.exit != 0 || !env.OK {
		t.Fatalf("filtered preview: exit %d: %s%s", res.exit, res.stdout, res.stderr)
	}
}

func TestMultiSuiteAndTargetPairingsAndCaseIdentity(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newReplayAdapter("replay", nil, "", 0)
	replay.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"case": "geo:7", "model": "replay-model-1"}, "events": rawEvents(answerEventsFor("replay-model-1", "low", "Port Amsel"))},
		{"when": map[string]any{"case": "geo:7", "model": "replay-model-2"}, "events": rawEvents(answerEventsFor("replay-model-2", "low", "Port Amsel"))},
		{"when": map[string]any{"case": "geo:12", "model": "replay-model-1"}, "events": rawEvents(answerEventsFor("replay-model-1", "low", "River Orin"))},
		{"when": map[string]any{"case": "geo:12", "model": "replay-model-2"}, "events": rawEvents(answerEventsFor("replay-model-2", "low", "River Orin"))},
		{"when": map[string]any{"case": "math:7", "model": "replay-model-1"}, "events": rawEvents(answerEventsFor("replay-model-1", "low", "Sum is 42"))},
		{"when": map[string]any{"case": "math:7", "model": "replay-model-2"}, "events": rawEvents(answerEventsFor("replay-model-2", "low", "Sum is 42"))},
	}, nil)
	replay.register("replay")

	geoSuite := `{
	  "version": 1,
	  "evals": [
	    {"id": 7, "name": "capital", "prompt": "Capital of Veloria?", "checks": [{"name": "capital", "type": "regex", "pattern": "Port Amsel"}]},
	    {"id": 12, "name": "river", "prompt": "River of Veloria?", "runs": 2, "checks": [{"name": "river", "type": "regex", "pattern": "River Orin"}]}
	  ]
	}`
	mathSuite := `{
	  "version": 1,
	  "evals": [
	    {"id": 7, "name": "sum", "prompt": "What is 20 + 22?", "checks": [{"name": "sum", "type": "regex", "pattern": "42"}]}
	  ]
	}`
	s.writeSuite("suites/geo/cases.json", geoSuite)
	s.writeSuite("suites/math/cases.json", mathSuite)
	planPath := s.writePlan("plans/nested/plan.json", `{
	  "version": 1,
	  "suites": {
	    "geo": {"format": "evalspan", "file": "../../suites/geo/cases.json"},
	    "math": {"format": "evalspan", "file": "../../suites/math/cases.json"}
	  },
	  "targets": {
	    "alpha": {"adapter": "replay", "model": "replay-model-1"},
	    "beta": {"adapter": "replay", "model": "replay-model-2"}
	  }
	}`)

	env, res := s.runJSON("preview", planPath)
	if res.exit != 0 {
		t.Fatalf("preview: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
	}
	var p struct {
		Pairings []struct {
			Target string `json:"target"`
			Case   string `json:"case"`
			Trials int    `json:"trials"`
		} `json:"pairings"`
		Launches struct {
			Trials int `json:"trials"`
			Total  int `json:"total"`
		} `json:"launches"`
	}
	decodeData(t, env, &p)
	wantPairings := []string{
		"alpha:geo:7:1", "alpha:geo:12:2", "alpha:math:7:1",
		"beta:geo:7:1", "beta:geo:12:2", "beta:math:7:1",
	}
	var gotPairings []string
	for _, pair := range p.Pairings {
		gotPairings = append(gotPairings, pair.Target+":"+pair.Case+":"+strconv.Itoa(pair.Trials))
	}
	if !slices.Equal(gotPairings, wantPairings) || p.Launches.Trials != 8 || p.Launches.Total != 8 {
		t.Fatalf("pairings = %v (want %v), launches = %+v", gotPairings, wantPairings, p.Launches)
	}

	plain := s.run("preview", planPath)
	for _, want := range []string{
		"geo:7 on alpha: 1 trial(s)",
		"geo:12 on alpha: 2 trial(s)",
		"math:7 on alpha: 1 trial(s)",
		"geo:7 on beta: 1 trial(s)",
		"geo:12 on beta: 2 trial(s)",
		"math:7 on beta: 1 trial(s)",
		"Launches: 8 trial(s), 0 judge vote(s), 8 in total",
	} {
		if !strings.Contains(plain.stdout, want) {
			t.Errorf("plain preview lacks %q:\n%s", want, plain.stdout)
		}
	}

	ran := s.runAnswering("y\n", "--json", "1", "run", planPath)
	if ran.exit != 0 {
		t.Fatalf("run: exit %d\n%s%s", ran.exit, ran.stdout, ran.stderr)
	}
	r := decodeResult(t, ran.stdout)
	if r.Counts["plannedTrials"] != 8 || r.Counts["completedTrials"] != 8 || r.Counts["passed"] != 8 || replay.runs() != 8 {
		t.Fatalf("counts = %v, runs = %d", r.Counts, replay.runs())
	}
	if len(r.Evaluations) != 2 || r.Evaluations[0].Target != "alpha" || r.Evaluations[1].Target != "beta" {
		t.Fatalf("evaluations = %+v", r.Evaluations)
	}

	reorderedGeo := `{
	  "version": 1,
	  "evals": [
	    {"id": 12, "name": "river", "prompt": "River of Veloria?", "runs": 2, "checks": [{"name": "river", "type": "regex", "pattern": "River Orin"}]},
	    {"id": 7, "name": "capital", "prompt": "Capital of Veloria?", "checks": [{"name": "capital", "type": "regex", "pattern": "Port Amsel"}]}
	  ]
	}`
	s.writeSuite("suites/geo/cases.json", reorderedGeo)
	env2, res2 := s.runJSON("preview", planPath)
	if res2.exit != 0 {
		t.Fatalf("reordered preview: exit %d\n%s", res2.exit, res2.stdout)
	}
	var p2 struct {
		Cases []struct {
			Case   string `json:"case"`
			Prompt string `json:"prompt"`
		} `json:"cases"`
	}
	decodeData(t, env2, &p2)
	byRef := map[string]string{}
	for _, cs := range p2.Cases {
		byRef[cs.Case] = cs.Prompt
	}
	if byRef["geo:7"] != "Capital of Veloria?" || byRef["geo:12"] != "River of Veloria?" || byRef["math:7"] != "What is 20 + 22?" {
		t.Errorf("identities after moving case in file = %v", byRef)
	}

	absPlan := s.writePlan("plans/abs.json", `{
	  "version": 1,
	  "suites": {"geo": {"format": "evalspan", "file": "`+filepath.Join(s.dir, "suites/geo/cases.json")+`"}},
	  "targets": {"alpha": {"adapter": "replay", "model": "replay-model-1"}}
	}`)
	envAbs, resAbs := s.runJSON("preview", absPlan)
	expectError(t, envAbs, resAbs, 2, "plan_invalid")
}

func TestMatchedRunReplaysMalformedEventVerbatim(t *testing.T) {
	t.Parallel()
	s, replay, path := confirmSetup(t)
	replay.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"trial": 1}, "events": rawEvents([]string{evStart, `{"type":"message",`, evEnd})},
	}, map[string]any{"events": rawEvents(answerEvents("Port Amsel"))})
	ran := s.runAnswering("y\n", "--json", "1", "run", path)
	trial := decodeResult(t, ran.stdout).onlyTrial(t)
	if ran.exit != 3 || trial.Status != "adapter error" || replay.runs() != 1 {
		t.Fatalf("exit %d, trial status %q, runs %d", ran.exit, trial.Status, replay.runs())
	}

	replay.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"trial": 1}, "events": rawEvents(answerEvents("Port Amsel"))},
	}, map[string]any{"events": rawEvents(answerEvents("Lindmark"))})
	control := s.runAnswering("y\n", "--json", "1", "run", path)
	controlTrial := decodeResult(t, control.stdout).onlyTrial(t)
	if control.exit != 0 || controlTrial.Status != "completed" || controlTrial.Answer == nil || *controlTrial.Answer != "Port Amsel" || replay.runs() != 2 {
		t.Fatalf("valid-event control: exit %d, trial %+v, runs %d", control.exit, controlTrial, replay.runs())
	}
}

func TestScriptedAdapterMatchesOnlyOmittedFieldsAsWildcards(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newReplayAdapter("replay", nil, "", 0)
	wrong := rawEvents(answerEvents("Lindmark"))
	replay.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"case": ""}, "events": wrong},
		{"when": map[string]any{"trial": 0}, "events": wrong},
		{"when": map[string]any{"model": ""}, "events": wrong},
		{"when": map[string]any{"effort": ""}, "events": rawEvents(answerEvents("Port Amsel (default)"))},
		{"when": map[string]any{"case": "geo:7", "trial": 1, "model": "replay-model-1", "effort": "high"},
			"events": rawEvents(answerEventsFor("replay-model-1", "high", "Port Amsel (high)"))},
	}, nil)
	replay.register("replay")
	s.writeSuite("geo.json", oneCaseSuite)
	path := s.writePlan("plan.json", `{
	  "version": 1,
	  "suites": {"geo": {"format": "evalspan", "file": "geo.json"}},
	  "defaults": {"adapter": "replay", "model": "replay-model-1"},
	  "targets": {"default": {}, "high": {"effort": "high"}}
	}`)
	ran := s.runAnswering("y\n", "--json", "1", "run", path)
	if ran.exit != 0 {
		t.Fatalf("run: exit %d\n%s%s", ran.exit, ran.stdout, ran.stderr)
	}
	r := decodeResult(t, ran.stdout)
	if len(r.Evaluations) != 2 || replay.runs() != 2 {
		t.Fatalf("evaluations = %d, runs = %d", len(r.Evaluations), replay.runs())
	}
	for _, ev := range r.Evaluations {
		if len(ev.Trials) != 1 || ev.Trials[0].Answer == nil || *ev.Trials[0].Answer != "Port Amsel ("+ev.Target+")" {
			t.Errorf("wrong replay for %s: %+v", ev.Target, ev.Trials)
		}
	}
}

func TestDefaultsFillMissingFieldsAndTargetValuesReplaceThem(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	first := s.newReplayAdapter("first", nil, "", 0)
	first.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"model": "replay-model-1", "effort": "high"}, "events": rawEvents(answerEventsFor("replay-model-1", "high", "Port Amsel"))},
		{"when": map[string]any{"model": "replay-model-1", "effort": "low"}, "events": rawEvents(answerEventsFor("replay-model-1", "low", "Port Amsel"))},
	}, nil)
	first.register("first")

	second := s.newReplayAdapter("second", nil, "", 0)
	second.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"model": "second-model-1", "effort": "high"}, "events": rawEvents(answerEventsFor("second-model-1", "high", "Port Amsel"))},
	}, nil)
	second.register("second")

	s.writeSuite("evals/geo.json", oneCaseSuite)
	planPath := s.writePlan("plan.json", `{
	  "version": 1,
	  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
	  "defaults": {
	    "adapter": "first",
	    "model": "replay-model-1",
	    "effort": "high"
	  },
	  "targets": {
	    "alpha": {},
	    "beta": {"effort": "low"},
	    "gamma": {"adapter": "second", "model": "second-model-1"}
	  }
	}`)

	env, res := s.runJSON("preview", planPath)
	if res.exit != 0 {
		t.Fatalf("preview: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
	}
	var p struct {
		Targets []struct {
			Name    string            `json:"name"`
			Adapter string            `json:"adapter"`
			Model   string            `json:"model"`
			Effort  string            `json:"effort"`
			Sources map[string]string `json:"sources"`
		} `json:"targets"`
		Launches struct {
			Total int `json:"total"`
		} `json:"launches"`
	}
	decodeData(t, env, &p)
	if len(p.Targets) != 3 || p.Launches.Total != 3 {
		t.Fatalf("preview targets = %+v, launches = %+v", p.Targets, p.Launches)
	}
	want := []struct {
		name, adapter, model, effort string
		sources                      map[string]string
	}{
		{"alpha", "first", "replay-model-1", "high", map[string]string{"adapter": "defaults", "model": "defaults", "effort": "defaults"}},
		{"beta", "first", "replay-model-1", "low", map[string]string{"adapter": "defaults", "model": "defaults", "effort": "target"}},
		{"gamma", "second", "second-model-1", "high", map[string]string{"adapter": "target", "model": "target", "effort": "defaults"}},
	}
	for i, w := range want {
		got := p.Targets[i]
		if got.Name != w.name || got.Adapter != w.adapter || got.Model != w.model || got.Effort != w.effort {
			t.Errorf("target[%d] = %+v, want %+v", i, got, w)
		}
		for k, src := range w.sources {
			if got.Sources[k] != src {
				t.Errorf("target %s source[%s] = %q, want %q", got.Name, k, got.Sources[k], src)
			}
		}
	}

	plain := s.run("preview", planPath)
	for _, line := range []string{
		"sources: adapter (defaults), model (defaults), effort (defaults)",
		"sources: adapter (defaults), model (defaults), effort (target)",
		"sources: adapter (target), model (target), effort (defaults)",
	} {
		if !strings.Contains(plain.stdout, line) {
			t.Errorf("plain preview lacks %q:\n%s", line, plain.stdout)
		}
	}

	ran := s.runAnswering("y\n", "--json", "1", "run", planPath)
	if ran.exit != 0 {
		t.Fatalf("run: exit %d\n%s%s", ran.exit, ran.stdout, ran.stderr)
	}
	if first.runs() != 2 || second.runs() != 1 {
		t.Fatalf("first runs = %d, second runs = %d", first.runs(), second.runs())
	}
	var firstEfforts []string
	for _, line := range first.requestsSent() {
		var req struct {
			Model  string `json:"model"`
			Effort string `json:"effort"`
		}
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			t.Fatal(err)
		}
		firstEfforts = append(firstEfforts, req.Model+":"+req.Effort)
	}
	if !slices.Equal(firstEfforts, []string{"replay-model-1:high", "replay-model-1:low"}) {
		t.Errorf("first adapter received %v", firstEfforts)
	}
	secondReqs := second.requestsSent()
	if len(secondReqs) != 1 || !strings.Contains(secondReqs[0], `"model":"second-model-1"`) || !strings.Contains(secondReqs[0], `"effort":"high"`) {
		t.Errorf("second adapter received %v", secondReqs)
	}
}

func TestDefaultsValidationAndShortModelNames(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newReplayAdapter("replay", answerEvents("Port Amsel"), "", 0)
	replay.register("replay")
	noEffortDescribe := strings.Replace(validDescribe, `[{"name": "effort", "values": ["low", "high"]}]`, `[]`, 1)
	plainAdapter := s.newScriptedAdapter("no-effort", noEffortDescribe)
	s.register("no-effort", plainAdapter)
	emptyEffortDescribe := strings.Replace(validDescribe, `["low", "high"]`, `[]`, 1)
	emptyEffortAdapter := s.newScriptedAdapter("empty-effort", emptyEffortDescribe)
	s.register("empty-effort", emptyEffortAdapter)
	openEffortDescribe := strings.Replace(validDescribe, `[{"name": "effort", "values": ["low", "high"]}]`, `[{"name": "effort"}]`, 1)
	openEffortAdapter := s.newScriptedAdapter("open-effort", openEffortDescribe)
	s.register("open-effort", openEffortAdapter)
	s.writeSuite("evals/geo.json", oneCaseSuite)

	checkErr := func(name, content, code, wantMsg string) {
		t.Helper()
		p := s.writePlan(name+".json", content)
		env, res := s.runJSON("preview", p)
		expectError(t, env, res, 2, code)
		if !strings.Contains(env.Error.Message, wantMsg) {
			t.Errorf("%s: message %q lacks %q", name, env.Error.Message, wantMsg)
		}
	}

	checkErr("short-from-defaults", `{
	  "version": 1,
	  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
	  "defaults": {"adapter": "replay", "model": "swift"},
	  "targets": {"alpha": {}}
	}`, "plan_model_short_name", "full model name")

	overridden := s.writePlan("short-overridden.json", `{
	  "version": 1,
	  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
	  "defaults": {"adapter": "replay", "model": "swift"},
	  "targets": {"alpha": {"model": "replay-model-1"}}
	}`)
	if env, res := s.runJSON("preview", overridden); res.exit != 0 || !env.OK {
		t.Errorf("target overriding short default model failed: exit %d\n%s", res.exit, res.stdout)
	}

	checkErr("turn-limit-in-defaults", `{
	  "version": 1,
	  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
	  "defaults": {"turnLimit": "use-time-limit"},
	  "targets": {"alpha": {"adapter": "replay", "model": "replay-model-1"}}
	}`, "plan_invalid", "turnLimit")

	for _, unbuilt := range []struct{ field, val string }{
		{"skills", `{}`},
		{"agents", `{}`},
		{"contextFiles", `[]`},
	} {
		checkErr("unbuilt-"+unbuilt.field, `{
		  "version": 1,
		  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
		  "defaults": {"`+unbuilt.field+`": `+unbuilt.val+`},
		  "targets": {"alpha": {"adapter": "replay", "model": "replay-model-1"}}
		}`, "plan_setting_not_built", unbuilt.field)
	}

	checkErr("null-defaults", `{
	  "version": 1,
	  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
	  "defaults": null,
	  "targets": {"alpha": {"adapter": "replay", "model": "replay-model-1"}}
	}`, "plan_invalid", "defaults")

	checkErr("null-target-effort", `{
	  "version": 1,
	  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
	  "defaults": {"effort": "high"},
	  "targets": {"alpha": {"adapter": "replay", "model": "replay-model-1", "effort": null}}
	}`, "plan_invalid", "effort")

	checkErr("blank-default-effort", `{
	  "version": 1,
	  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
	  "defaults": {"effort": "  "},
	  "targets": {"alpha": {"adapter": "replay", "model": "replay-model-1"}}
	}`, "plan_invalid", "effort")

	checkErr("unknown-default-field", `{
	  "version": 1,
	  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
	  "defaults": {"mode": "fast"},
	  "targets": {"alpha": {"adapter": "replay", "model": "replay-model-1"}}
	}`, "plan_invalid", `"mode"`)

	checkErr("bad-effort-value", `{
	  "version": 1,
	  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
	  "defaults": {"effort": "max"},
	  "targets": {"alpha": {"adapter": "replay", "model": "replay-model-1"}}
	}`, "plan_invalid", "max")

	checkErr("unsupported-effort", `{
	  "version": 1,
	  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
	  "defaults": {"effort": "low"},
	  "targets": {"alpha": {"adapter": "no-effort", "model": "replay-model-1"}}
	}`, "plan_invalid", "effort")

	checkErr("empty-effort-values", `{
	  "version": 1,
	  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
	  "targets": {"alpha": {"adapter": "empty-effort", "model": "replay-model-1", "effort": "low"}}
	}`, "plan_invalid", "effort")

	openEffortPlan := s.writePlan("open-effort.json", `{
	  "version": 1,
	  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
	  "targets": {"alpha": {"adapter": "open-effort", "model": "replay-model-1", "effort": "custom"}}
	}`)
	if env, res := s.runJSON("preview", openEffortPlan); res.exit != 0 || !env.OK {
		t.Errorf("open effort setting failed: exit %d\n%s", res.exit, res.stdout)
	}

	if replay.runs() != 0 {
		t.Errorf("preview launched adapter %d times", replay.runs())
	}
}

func TestHyphenPrefixedFilters(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newReplayAdapter("replay", answerEvents("Port Amsel"), "", 0)
	replay.register("replay")
	s.writeSuite("geo.json", `{
	  "version": 1,
	  "evals": [
	    {"id": 7, "prompt": "Capital of Veloria?", "checks": [{"name": "capital", "type": "regex", "pattern": "Port Amsel"}]},
	    {"id": 12, "prompt": "River of Veloria?", "checks": [{"name": "river", "type": "regex", "pattern": "River Orin"}]}
	  ]
	}`)
	path := s.writePlan("plan.json", `{
	  "version": 1,
	  "suites": {"-geo": {"format": "evalspan", "file": "geo.json"}},
	  "targets": {
	    "-alpha": {"adapter": "replay", "model": "replay-model-1"},
	    "-beta": {"adapter": "replay", "model": "replay-model-1"}
	  }
	}`)
	for _, args := range [][]string{
		{"--case", "-geo:7", "--target", "-beta"},
		{"--case=-geo:7", "--target=-beta"},
	} {
		env, res := s.runJSON(append([]string{"preview", path}, args...)...)
		if res.exit != 0 || !env.OK {
			t.Errorf("preview %v: exit %d: %s%s", args, res.exit, res.stdout, res.stderr)
			continue
		}
		var p struct {
			Pairings []struct {
				Target string `json:"target"`
				Case   string `json:"case"`
			} `json:"pairings"`
			Launches struct {
				Total int `json:"total"`
			} `json:"launches"`
		}
		decodeData(t, env, &p)
		var got []string
		for _, pair := range p.Pairings {
			got = append(got, pair.Target+"/"+pair.Case)
		}
		if !slices.Equal(got, []string{"-beta/-geo:7"}) || p.Launches.Total != 1 {
			t.Errorf("preview %v: pairings = %v (total %d), want [-beta/-geo:7]", args, got, p.Launches.Total)
		}
	}
	for _, option := range []string{"-h", "--help", "--", "--unknown", "--case=-geo:7"} {
		env, res := s.runJSON("preview", path, "--target", option)
		expectError(t, env, res, 2, "invalid_flag")
	}
	env, res := s.runJSON("preview", path, "--target", "-beta", "--unknown")
	expectError(t, env, res, 2, "unknown_flag")
}

func TestCaseAndTargetFilters(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	first := s.newReplayAdapter("first", nil, "", 0)
	first.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"case": "geo:7"}, "events": rawEvents(answerEvents("Port Amsel"))},
		{"when": map[string]any{"case": "geo:12"}, "events": rawEvents(answerEvents("River Orin"))},
		{"when": map[string]any{"case": "math:7"}, "events": rawEvents(answerEvents("42"))},
	}, nil)
	first.register("first")

	second := s.newReplayAdapter("second", answerEvents("Port Amsel"), "", 0)
	second.register("second")

	s.writeSuite("evals/geo.json", `{
	  "version": 1,
	  "evals": [
	    {"id": 7, "prompt": "Capital of Veloria?", "checks": [{"name": "capital", "type": "regex", "pattern": "Port Amsel"}]},
	    {"id": 12, "prompt": "River of Veloria?", "checks": [{"name": "river", "type": "regex", "pattern": "River Orin"}]}
	  ]
	}`)
	s.writeSuite("evals/math.json", `{
	  "version": 1,
	  "evals": [
	    {"id": 7, "prompt": "What is 20 + 22?", "checks": [{"name": "sum", "type": "regex", "pattern": "42"}]}
	  ]
	}`)
	planPath := s.writePlan("plan.json", `{
	  "version": 1,
	  "suites": {
	    "geo": {"format": "evalspan", "file": "evals/geo.json"},
	    "math": {"format": "evalspan", "file": "evals/math.json"}
	  },
	  "defaults": {"adapter": "first", "model": "replay-model-1"},
	  "targets": {
	    "alpha": {},
	    "beta": {},
	    "gamma": {"adapter": "second"}
	  }
	}`)

	pairingsOf := func(args ...string) ([]string, int) {
		t.Helper()
		env, res := s.runJSON(append([]string{"preview", planPath}, args...)...)
		if res.exit != 0 {
			t.Fatalf("preview %v: exit %d\n%s%s", args, res.exit, res.stdout, res.stderr)
		}
		var p struct {
			Pairings []struct {
				Target string `json:"target"`
				Case   string `json:"case"`
			} `json:"pairings"`
			Launches struct {
				Total int `json:"total"`
			} `json:"launches"`
		}
		decodeData(t, env, &p)
		var out []string
		for _, pair := range p.Pairings {
			out = append(out, pair.Target+"/"+pair.Case)
		}
		return out, p.Launches.Total
	}

	got, total := pairingsOf("--case", "geo:7", "--case", "math:7")
	want := []string{"alpha/geo:7", "alpha/math:7", "beta/geo:7", "beta/math:7", "gamma/geo:7", "gamma/math:7"}
	if !slices.Equal(got, want) || total != 6 {
		t.Errorf("repeated --case = %v (total %d), want %v", got, total, want)
	}

	got, total = pairingsOf("--case=geo:7", "--case=geo:7", "--case", "missing:99")
	want = []string{"alpha/geo:7", "beta/geo:7", "gamma/geo:7"}
	if !slices.Equal(got, want) || total != 3 {
		t.Errorf("duplicate and partial-match --case = %v (total %d), want %v", got, total, want)
	}

	got, total = pairingsOf("--target", "alpha", "--target=gamma")
	want = []string{"alpha/geo:7", "alpha/geo:12", "alpha/math:7", "gamma/geo:7", "gamma/geo:12", "gamma/math:7"}
	if !slices.Equal(got, want) || total != 6 {
		t.Errorf("repeated --target = %v (total %d), want %v", got, total, want)
	}

	got, total = pairingsOf("--case", "geo:12", "--case", "math:7", "--target", "alpha", "--target", "gamma")
	want = []string{"alpha/geo:12", "alpha/math:7", "gamma/geo:12", "gamma/math:7"}
	if !slices.Equal(got, want) || total != 4 {
		t.Errorf("combined --case and --target = %v (total %d), want %v", got, total, want)
	}

	secondLaunchesBefore := second.launches()
	ran := s.runAnswering("y\n", "--json", "1", "run", "--case", "geo:7", "--target", "alpha", planPath)
	if ran.exit != 0 {
		t.Fatalf("filtered run: exit %d\n%s%s", ran.exit, ran.stdout, ran.stderr)
	}
	r := decodeResult(t, ran.stdout)
	if r.Counts["plannedTrials"] != 1 || r.Counts["passed"] != 1 || len(r.Evaluations) != 1 || r.Evaluations[0].Target != "alpha" || r.onlyTrial(t).Case != "geo:7" {
		t.Fatalf("filtered run result = %+v", r)
	}
	if first.runs() != 1 || second.launches() != secondLaunchesBefore {
		t.Errorf("first runs = %d, second launches delta = %d", first.runs(), second.launches()-secondLaunchesBefore)
	}

	casesEntries, err := os.ReadDir(filepath.Join(r.Folder, "cases"))
	if err != nil {
		t.Fatalf("read saved cases dir: %v", err)
	}
	var savedCaseFiles []string
	for _, e := range casesEntries {
		savedCaseFiles = append(savedCaseFiles, e.Name())
	}
	if !slices.Equal(savedCaseFiles, []string{"geo.json"}) {
		t.Errorf("saved cases dir = %v, want [geo.json]", savedCaseFiles)
	}
	savedPlanBytes, err := os.ReadFile(filepath.Join(r.Folder, "plan.json"))
	if err != nil {
		t.Fatalf("read saved plan.json: %v", err)
	}
	var savedPlan struct {
		Suites  []struct{ Alias string } `json:"suites"`
		Targets []struct{ Name string }  `json:"targets"`
		Cases   []struct{ Suite string } `json:"cases"`
	}
	if err := json.Unmarshal(savedPlanBytes, &savedPlan); err != nil {
		t.Fatal(err)
	}
	if len(savedPlan.Suites) != 1 || savedPlan.Suites[0].Alias != "geo" ||
		len(savedPlan.Targets) != 1 || savedPlan.Targets[0].Name != "alpha" ||
		len(savedPlan.Cases) != 1 || savedPlan.Cases[0].Suite != "geo" {
		t.Errorf("saved plan.json = %+v", savedPlan)
	}

	s.writeSuite("suites/geo/cases.json", `{
	  "version": 1,
	  "evals": [{"id": 7, "prompt": "Capital?", "checks": [{"name": "capital", "type": "regex", "pattern": "Port Amsel"}]}]
	}`)
	s.writeSuite("suites/math/cases.json", `{
	  "version": 1,
	  "evals": [{"id": 7, "prompt": "Sum?", "checks": [{"name": "sum", "type": "regex", "pattern": "42"}]}]
	}`)
	binDir := filepath.Join(s.dir, "fakebin")
	s.writeFile("fakebin/claude", "#!/bin/sh\ncase \"$1\" in\n--version) echo '2.1.352 (Claude Code)' ;;\nauth) echo '{\"loggedIn\":true,\"authMethod\":\"oauth\",\"apiProvider\":\"firstParty\",\"subscriptionType\":\"pro\"}' ;;\n*) exit 1 ;;\nesac\n", 0o700)
	s.env["PATH"] = binDir + ":" + s.env["PATH"]
	claudeMultiPlan := s.writePlan("claude-multi.json", `{
	  "version": 1,
	  "suites": {
	    "geo": {"format": "evalspan", "file": "suites/geo/cases.json"},
	    "math": {"format": "evalspan", "file": "suites/math/cases.json"}
	  },
	  "targets": {"claude": {"adapter": "claude-code", "model": "claude-veloria-1"}}
	}`)
	envDenied, resDenied := s.runJSON("preview", claudeMultiPlan, "--case", "geo:7")
	if resDenied.exit != 0 {
		t.Fatalf("filtered claude preview: exit %d\n%s%s", resDenied.exit, resDenied.stdout, resDenied.stderr)
	}
	var deniedData struct {
		Denied []string `json:"denied"`
	}
	decodeData(t, envDenied, &deniedData)
	mathDir, err := filepath.EvalSymlinks(filepath.Join(s.dir, "suites/math"))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(deniedData.Denied, mathDir) {
		t.Errorf("filtered claude preview omitted unselected suite folder %s from denied %v", mathDir, deniedData.Denied)
	}

	for _, emptyArgs := range [][]string{
		{"--case", "missing:1"},
		{"--target", "missing"},
		{"--case", "geo:7", "--target", "missing"},
		{"--case", "missing:1", "--target", "alpha"},
	} {
		env, res := s.runJSON(append([]string{"preview", planPath}, emptyArgs...)...)
		expectError(t, env, res, 2, "selection_empty")
		ranEmpty := s.runAnswering("y\n", append([]string{"--json", "1", "run", planPath}, emptyArgs...)...)
		expectError(t, parseEnvelope(t, ranEmpty.commandOutput), ranEmpty.commandOutput, 2, "selection_empty")
	}
	if first.runs() != 1 {
		t.Errorf("empty selections launched %d extra runs", first.runs()-1)
	}

	for _, bad := range []struct {
		name string
		args []string
	}{
		{"missing --case value", []string{"preview", planPath, "--case"}},
		{"--case followed by --target", []string{"preview", planPath, "--case", "--target", "alpha"}},
		{"empty --case=", []string{"preview", planPath, "--case="}},
		{"blank --case", []string{"preview", planPath, "--case", "  "}},
		{"missing --target value", []string{"preview", planPath, "--target"}},
		{"--target followed by --case", []string{"preview", planPath, "--target", "--case", "geo:7"}},
		{"empty --target=", []string{"preview", planPath, "--target="}},
		{"blank --target", []string{"preview", planPath, "--target", "  "}},
		{"--case on adapter list", []string{"adapter", "list", "--case", "geo:7"}},
		{"--target on show", []string{"show", r.Batch, "--target", "alpha"}},
	} {
		t.Run(bad.name, func(t *testing.T) {
			env, res := s.runJSON(bad.args...)
			expectError(t, env, res, 2, "invalid_flag")
		})
	}

	swallowed := s.run("preview", planPath, "--case", "--json", "1")
	expectError(t, parseEnvelope(t, swallowed), swallowed, 2, "invalid_flag")
}

func TestTrialsOverrideAndMultipleTrialsAreShownOneByOne(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newReplayAdapter("replay", nil, "", 0)
	replay.setFixtureRuns([]map[string]any{
		{"when": map[string]any{"case": "geo:7", "trial": 2}, "events": rawEvents(answerEvents("The capital of Veloria is Lindmark."))},
	}, map[string]any{"events": rawEvents(answerEvents("The capital of Veloria is Port Amsel."))})
	replay.register("replay")

	s.writeSuite("evals/geo.json", `{
	  "version": 1,
	  "evals": [
	    {"id": 7, "name": "capital", "prompt": "Capital of Veloria?", "checks": [{"name": "names-capital", "type": "regex", "pattern": "Port Amsel"}]},
	    {"id": 12, "name": "river", "prompt": "River of Veloria?", "runs": 3, "checks": [{"name": "names-river", "type": "regex", "pattern": "River Orin"}]}
	  ]
	}`)

	noPlanTrials := s.writePlan("no-trials.json", `{
	  "version": 1,
	  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
	  "targets": {"main": {"adapter": "replay", "model": "replay-model-1"}}
	}`)
	var p struct {
		Cases []struct {
			Case         string `json:"case"`
			Trials       int    `json:"trials"`
			TrialsSource string `json:"trialsSource"`
		} `json:"cases"`
		Launches struct {
			Total int `json:"total"`
		} `json:"launches"`
	}
	decodeData(t, mustPreview(t, s, noPlanTrials), &p)
	if len(p.Cases) != 2 ||
		p.Cases[0].Case != "geo:7" || p.Cases[0].Trials != 1 || p.Cases[0].TrialsSource != "default" ||
		p.Cases[1].Case != "geo:12" || p.Cases[1].Trials != 3 || p.Cases[1].TrialsSource != "case" ||
		p.Launches.Total != 4 {
		t.Fatalf("without plan trials: %+v", p)
	}

	overridePlan := s.writePlan("override-trials.json", `{
	  "version": 1,
	  "trials": 2,
	  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
	  "targets": {"main": {"adapter": "replay", "model": "replay-model-1"}}
	}`)
	decodeData(t, mustPreview(t, s, overridePlan), &p)
	if len(p.Cases) != 2 ||
		p.Cases[0].Trials != 2 || p.Cases[0].TrialsSource != "plan" ||
		p.Cases[1].Trials != 2 || p.Cases[1].TrialsSource != "plan" ||
		p.Launches.Total != 4 {
		t.Fatalf("with plan trials 2: %+v", p)
	}
	plainPreview := s.run("preview", overridePlan)
	if !strings.Contains(plainPreview.stdout, "2 trial(s) per target (from plan)") {
		t.Errorf("plain preview didn't disclose trials source:\n%s", plainPreview.stdout)
	}

	threeTrials := s.writePlan("three-trials.json", `{
	  "version": 1,
	  "trials": 3,
	  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json", "cases": [7]}},
	  "targets": {"main": {"adapter": "replay", "model": "replay-model-1"}}
	}`)
	ran := s.runAnswering("y\n", "--json", "1", "run", threeTrials)
	if ran.exit != 1 {
		t.Fatalf("mixed 3-trial run: exit %d, want 1\n%s%s", ran.exit, ran.stdout, ran.stderr)
	}
	r := decodeResult(t, ran.stdout)
	if r.Outcome != "failed" || r.Counts["plannedTrials"] != 3 || r.Counts["completedTrials"] != 3 || r.Counts["passed"] != 2 || r.Counts["failed"] != 1 {
		t.Fatalf("mixed 3-trial summary = outcome %q counts %v", r.Outcome, r.Counts)
	}
	trials := r.Evaluations[0].Trials
	if len(trials) != 3 {
		t.Fatalf("got %d trials, want 3", len(trials))
	}
	wantOutcomes := []string{"passed", "failed", "passed"}
	wantSeen := []string{"Port Amsel", "Lindmark", "Port Amsel"}
	for i, tr := range trials {
		if tr.Case != "geo:7" || len(tr.Findings) != 1 || tr.Findings[0].Outcome != wantOutcomes[i] || !strings.Contains(tr.Findings[0].Seen, wantSeen[i]) {
			t.Errorf("trial[%d] = %+v, want outcome %s seen %s", i, tr, wantOutcomes[i], wantSeen[i])
		}
	}

	plainShow := s.run("show", r.Batch)
	if plainShow.exit != 0 {
		t.Fatalf("show: exit %d\n%s", plainShow.exit, plainShow.stderr)
	}
	idx1 := strings.Index(plainShow.stdout, "geo:7 on main, trial 1")
	idx2 := strings.Index(plainShow.stdout, "geo:7 on main, trial 2")
	idx3 := strings.Index(plainShow.stdout, "geo:7 on main, trial 3")
	if idx1 < 0 || idx2 <= idx1 || idx3 <= idx2 {
		t.Fatalf("plain show didn't list trials 1, 2, 3 in order:\n%s", plainShow.stdout)
	}
	if !strings.Contains(plainShow.stdout[idx1:idx2], "PASSED") ||
		!strings.Contains(plainShow.stdout[idx2:idx3], "FAILED") ||
		!strings.Contains(plainShow.stdout[idx3:], "PASSED") {
		t.Errorf("plain show didn't show per-trial findings:\n%s", plainShow.stdout)
	}

	replay.setRun(answerEvents("The capital of Veloria is Port Amsel."), "", 0)
	passedRun := s.runAnswering("y\n", "--json", "1", "run", threeTrials)
	if passedRun.exit != 0 {
		t.Fatalf("all-pass control: exit %d\n%s", passedRun.exit, passedRun.stdout)
	}
	pr := decodeResult(t, passedRun.stdout)
	if pr.Outcome != "passed" || pr.Counts["passed"] != 3 || pr.Counts["failed"] != 0 || len(pr.Evaluations[0].Trials) != 3 {
		t.Errorf("all-pass control: %+v", pr)
	}
}
