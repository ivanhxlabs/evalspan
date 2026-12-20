package e2e

import (
	"strings"
	"testing"
)

const (
	evStart    = `{"type":"start","contract":1,"adapter":{"name":"scripted","version":"0.3.1"},"harness":{"name":"Replay Harness","version":"7.2.0"}}`
	evSettings = `{"type":"settings","model":"replay-model-1","effort":"low","tools":["Read"],"skills":[],"permissionMode":"default","invokedSkills":[]}`
	evAgent    = `{"type":"agent","id":"a-1","name":"verifier","createdBy":"r-1"}`
	evRequest  = `{"type":"request","id":"r-1","agent":"caller","tool":"read_file","input":{"path":"notes.txt"},"equivalent":{"tool":"Read","input":{"file_path":"notes.txt"}}}`
	evResult   = `{"type":"result","request":"r-1","status":"succeeded"}`
	evRefusal  = `{"type":"refusal","request":"r-1"}`
	evAnswer   = `{"type":"message","agent":"caller","text":"Port Amsel","final":true}`
	evUsage    = `{"type":"usage","inputTokens":12,"outputTokens":7,"cost":0.002,"estimated":true}`
	evEnd      = `{"type":"end","status":"completed","reason":"finished","captured":true,"blindSpots":[]}`
)

type eventOutput struct {
	confirmedOutput
	sandbox *sandbox
	plan    string
}

func runEvents(t *testing.T, events []string, adapterExit int) (resultTrial, runResult, eventOutput) {
	t.Helper()
	s := newSandbox(t)
	replay := s.newReplayAdapter("replay", events, "", adapterExit)
	replay.register("replay")
	planPath := s.writePlan("plan.json", planFor(s.writeSuite("evals/geo.json", oneCaseSuite), "replay"))
	res := s.runAnswering("y\n", "--json", "1", "run", planPath)
	r := decodeResult(t, res.stdout)
	return r.onlyTrial(t), r, eventOutput{confirmedOutput: res, sandbox: s, plan: planPath}
}

var allNineEvents = []string{evStart, evSettings, evAgent, evRequest, evResult, evRefusal, evAnswer, evUsage, evEnd}

func TestAllNineEventKindsAreAcceptedAndSaved(t *testing.T) {
	t.Parallel()
	trial, r, res := runEvents(t, allNineEvents, 0)
	if res.exit != 0 || trial.Status != "completed" {
		t.Fatalf("exit %d, trial %+v", res.exit, trial)
	}
	for _, kind := range []string{"start", "settings", "agent", "request", "result", "refusal", "message", "usage", "end"} {
		if trial.Events[kind] != 1 {
			t.Errorf("event %q counted %d times, want 1: %v", kind, trial.Events[kind], trial.Events)
		}
	}
	if r.Outcome != "passed" {
		t.Errorf("outcome %q", r.Outcome)
	}
	faulty := append(append([]string{}, allNineEvents[:len(allNineEvents)-1]...), `{"type":"thought","text":"hm"}`, evEnd)
	trial, _, res = runEvents(t, faulty, 0)
	if res.exit != 3 || trial.Status != "adapter error" {
		t.Errorf("one unknown event among the nine: exit %d, trial %+v", res.exit, trial)
	}
}

func TestExternalSettingsDetailsBelongToTheAdapter(t *testing.T) {
	t.Parallel()
	settings := strings.TrimSuffix(evSettings, "}") + `,"details":{"effortSource":{"source":"explicit"}}}`
	trial, _, res := runEvents(t, []string{evStart, settings, evAnswer, evEnd}, 0)
	if res.exit != 0 || trial.Status != "completed" {
		t.Fatalf("exit %d, trial %+v", res.exit, trial)
	}
}

func TestEventsAreReadStrictly(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		events []string
		says   string
	}{
		{"conflicting models", []string{evStart, strings.Replace(evSettings, "model-1", "model-2", 1), evSettings, evAnswer, evEnd}, "conflicting models"},
		{"conflicting effort", []string{evStart, evSettings, strings.Replace(evSettings, `"effort":"low"`, `"effort":"high"`, 1), evAnswer, evEnd}, "conflicting effort"},
		{"conflicting tools", []string{evStart, evSettings, strings.Replace(evSettings, `["Read"]`, `["Read","Bash"]`, 1), evAnswer, evEnd}, "conflicting tools"},
		{"conflicting skills", []string{evStart, evSettings, strings.Replace(evSettings, `"skills":[]`, `"skills":["notes"]`, 1), evAnswer, evEnd}, "conflicting skills"},
		{"conflicting permission mode", []string{evStart, evSettings, strings.Replace(evSettings, `"default"`, `"plan"`, 1), evAnswer, evEnd}, "conflicting permissionMode"},
		{"conflicting answers", []string{evStart, strings.Replace(evAnswer, "Port Amsel", "Lindmark", 1), evAnswer, evEnd}, "conflicting final answers"},
		{"unknown event", []string{evStart, `{"type":"thought","text":"hm"}`, evAnswer, evEnd}, `unknown type "thought"`},
		{"unpaired surrogate", []string{evStart, `"{\"type\":\"message\",\"agent\":\"caller\",\"text\":\"\\ud800\",\"final\":true}"`, evEnd}, "unpaired UTF-16"},
		{"nested number out of range", []string{evStart, `{"type":"refusal","request":"r-1","details":{"n":1e999}}`, evEnd}, "1e999"},
		{"unknown field", []string{evStart, `{"type":"message","agent":"caller","text":"Port Amsel","final":true,"mood":"calm"}`, evEnd}, `unknown field "mood"`},
		{"field left out", []string{evStart, `{"type":"message","agent":"caller","text":"Port Amsel"}`, evEnd}, `leaves out field "final"`},
		{"duplicate key", []string{evStart, `{"type":"message","agent":"caller","agent":"caller","text":"Port Amsel","final":true}`, evEnd}, `duplicate key "agent"`},
		{"missing names a field it sends", []string{evStart, `{"type":"message","agent":"caller","text":"Port Amsel","final":true,"missing":["text"]}`, evEnd}, `also lists it as missing`},
		{"missing names an unknown field", []string{evStart, evAnswer, `{"type":"end","status":"completed","reason":"done","captured":true,"blindSpots":[],"missing":["mood"]}`}, `"mood" as missing`},
		{"not JSON", []string{evStart, `{"type":"message",`, evEnd}, `line 2`},
		{"wrong type", []string{evStart, `{"type":"message","agent":"caller","text":"Port Amsel","final":"yes"}`, evEnd}, `"final"`},
		{"result for no request", []string{evStart, evResult, evAnswer, evEnd}, `"r-1"`},
		{"no start first", []string{evAnswer, evEnd}, `first event must be start`},
		{"event after end", []string{evStart, evAnswer, evEnd, evUsage}, `after the end`},
		{"unknown end status", []string{evStart, evAnswer, `{"type":"end","status":"great","reason":"x","captured":true,"blindSpots":[]}`}, `"status"`},
	}
	t.Run("no fault", func(t *testing.T) {
		t.Parallel()
		for _, events := range [][]string{allNineEvents, {evStart, evSettings, evAnswer, evEnd}, {evStart, evSettings, evSettings, evAnswer, evEnd}} {
			trial, r, res := runEvents(t, events, 0)
			if res.exit != 0 || r.Outcome != "passed" || trial.Status != "completed" || len(trial.Findings) != 1 || trial.Findings[0].Outcome != "passed" {
				t.Errorf("exit %d outcome %q, trial %+v", res.exit, r.Outcome, trial)
			}
		}
	})
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			trial, r, res := runEvents(t, tc.events, 0)
			if res.exit != 3 || r.Outcome != "incomplete" {
				t.Errorf("exit %d outcome %q, want 3 incomplete", res.exit, r.Outcome)
			}
			if trial.Status != "adapter error" || !strings.Contains(trial.Problem, tc.says) {
				t.Errorf("status %q, problem %q; want it to say %q", trial.Status, trial.Problem, tc.says)
			}
			if len(trial.Findings) != 1 || trial.Findings[0].Check != "names-capital" || trial.Findings[0].Outcome != "inconclusive" {
				t.Errorf("findings %+v, want names-capital inconclusive", trial.Findings)
			}
		})
	}
}

func TestALaterSettingsEventFillsAFieldTheFirstLeftOut(t *testing.T) {
	t.Parallel()
	noEffort := strings.Replace(evSettings, `"effort":"low"`, `"missing":["effort"]`, 1)
	for _, tc := range []struct {
		name   string
		events []string
		effort string
	}{
		{"filled later", []string{evStart, noEffort, evSettings, evAnswer, evEnd}, `"effort":"low"`},
		{"never reported (control)", []string{evStart, noEffort, noEffort, evAnswer, evEnd}, `"effort":null`},
	} {
		trial, _, res := runEvents(t, tc.events, 0)
		if res.exit != 0 || trial.Status != "completed" || !strings.Contains(res.stdout, tc.effort) {
			t.Errorf("%s: exit %d, trial %+v\n%s", tc.name, res.exit, trial, res.stdout)
		}
	}
}

func TestUnknownEstimateStatusStaysUnknown(t *testing.T) {
	t.Parallel()
	unknown := strings.Replace(evUsage, `"estimated":true`, `"missing":["estimated"]`, 1)
	notEstimated := strings.Replace(evUsage, `"estimated":true`, `"estimated":false`, 1)
	for _, tc := range []struct {
		name        string
		usage       []string
		json, plain string
	}{
		{"unknown", []string{unknown}, `"estimated":null`, "$0.002 (estimate status unknown)"},
		{"estimated (control)", []string{evUsage}, `"estimated":true`, "$0.002 (estimated)"},
		{"estimated beside unknown", []string{evUsage, unknown}, `"estimated":true`, "$0.004 (estimated)"},
		{"not estimated beside unknown", []string{notEstimated, unknown}, `"estimated":null`, "$0.004 (estimate status unknown)"},
	} {
		events := append(append([]string{evStart, evSettings, evAnswer}, tc.usage...), evEnd)
		got := runAndShowUsage(t, events)
		if got.exit != 0 || !strings.Contains(string(got.trial.Usage), tc.json) || !strings.Contains(got.plain, tc.plain) {
			t.Errorf("%s: exit %d, usage: %s\nplain: %s", tc.name, got.exit, got.trial.Usage, got.plain)
		}
	}
}

func TestAGapListedInMissingIsAccepted(t *testing.T) {
	t.Parallel()
	settings := `{"type":"settings","model":"replay-model-1","tools":[],"skills":[],"permissionMode":"default","invokedSkills":[],"missing":["effort"]}`
	usage := `{"type":"usage","inputTokens":12,"outputTokens":7,"estimated":false,"missing":["cost"]}`
	trial, _, res := runEvents(t, []string{evStart, settings, evAnswer, usage, evEnd}, 0)
	if res.exit != 0 || trial.Status != "completed" {
		t.Errorf("exit %d, trial %+v", res.exit, trial)
	}
	settings = strings.Replace(settings, `,"missing":["effort"]`, "", 1)
	trial, _, res = runEvents(t, []string{evStart, settings, evAnswer, usage, evEnd}, 0)
	if res.exit != 3 || trial.Status != "adapter error" || !strings.Contains(trial.Problem, `"effort"`) {
		t.Errorf("unlisted gap: exit %d, trial %+v", res.exit, trial)
	}
}

func TestMissingCaptureIsNotAnObservedFailure(t *testing.T) {
	t.Parallel()
	missing := strings.Replace(evEnd, `"captured":true`, `"missing":["captured"]`, 1)
	trial, _, res := runEvents(t, []string{evStart, evAnswer, missing}, 0)
	if res.exit != 3 || trial.Status != "incomplete" || !strings.Contains(trial.Problem, "didn't report whether") {
		t.Errorf("missing: exit %d, trial %+v", res.exit, trial)
	}
	trial, _, res = runEvents(t, []string{evStart, evAnswer, strings.Replace(evEnd, "true", "false", 1)}, 0)
	if res.exit != 3 || !strings.Contains(trial.Problem, "wasn't captured") {
		t.Errorf("false: exit %d, trial %+v", res.exit, trial)
	}
}

func TestAnAdapterThatFailsIsNeverAFailedCheck(t *testing.T) {
	t.Parallel()
	trial, r, res := runEvents(t, []string{evStart, `{"type":"message","agent":"caller","text":"Lindmark","final":true}`, evEnd}, 9)
	if res.exit != 3 || trial.Status != "adapter error" || !strings.Contains(trial.Problem, "status 9") || r.Counts["failed"] != 0 {
		t.Errorf("exit %d, trial %+v, counts %v", res.exit, trial, r.Counts)
	}
	trial, _, res = runEvents(t, []string{evStart, `{"type":"message","agent":"caller","text":"Lindmark","final":true}`, evEnd}, 0)
	if res.exit != 1 || trial.Findings[0].Outcome != "failed" {
		t.Errorf("exit %d, trial %+v", res.exit, trial)
	}
}

func TestOutputCutOffIsIncomplete(t *testing.T) {
	t.Parallel()
	trial, r, res := runEvents(t, []string{evStart, evSettings}, 0)
	if res.exit != 3 || trial.Status != "cut off" || r.Outcome != "incomplete" {
		t.Errorf("exit %d, trial %+v", res.exit, trial)
	}
	if f := trial.Findings[0]; f.Outcome != "inconclusive" {
		t.Errorf("finding %+v, want inconclusive", f)
	}
	trial, r, res = runEvents(t, []string{evStart, evSettings, evAnswer, evEnd}, 0)
	if res.exit != 0 || trial.Status != "completed" || r.Outcome != "passed" || len(trial.Findings) != 1 || trial.Findings[0].Outcome != "passed" {
		t.Errorf("completed with an answer and an end: exit %d, trial %+v", res.exit, trial)
	}
}

func TestATrialOnAnotherModelIsSetAside(t *testing.T) {
	t.Parallel()
	other := strings.Replace(evSettings, "replay-model-1", "replay-model-2", 1)
	trial, r, res := runEvents(t, []string{evStart, other, evAnswer, evEnd}, 0)
	if trial.ReportedModel == nil || *trial.ReportedModel != "replay-model-2" || trial.Answer == nil {
		t.Errorf("reported model %v, answer %v", trial.ReportedModel, trial.Answer)
	}
	if res.exit != 3 || trial.Status != "set aside" || r.Counts["passed"] != 0 || r.Counts["failed"] != 0 || r.Counts["setAside"] != 1 {
		t.Errorf("exit %d, status %q, counts %v", res.exit, trial.Status, r.Counts)
	}
	wrong := strings.Replace(evAnswer, "Port Amsel", "Lindmark", 1)
	for _, events := range [][]string{{evStart, other, wrong, evEnd}, {evStart, other, wrong}, {evStart, other, evAnswer}, {evStart, other, wrong, strings.Replace(evEnd, "true", "false", 1)}} {
		trial, r, res = runEvents(t, events, 0)
		if res.exit != 3 || trial.Status != "set aside" || r.Counts["checks"] != 0 || r.Counts["setAside"] != 1 {
			t.Errorf("exit %d, trial %+v, counts %v", res.exit, trial, r.Counts)
		}
		if len(events) == 3 && !strings.Contains(trial.Problem, "without an end event") {
			t.Errorf("missing cutoff: %s", trial.Problem)
		}
	}
	trial, r, res = runEvents(t, []string{evStart, evSettings, evAnswer, evEnd}, 0)
	if res.exit != 0 || trial.Status != "completed" || r.Counts["passed"] != 1 {
		t.Errorf("planned model: exit %d, status %q, counts %v", res.exit, trial.Status, r.Counts)
	}
}

func TestAFinalAnswerFromAnUnreportedAgentDecidesNothing(t *testing.T) {
	t.Parallel()
	unknown := `{"type":"message","text":"Port Amsel","final":true,"missing":["agent"]}`
	trial, _, res := runEvents(t, []string{evStart, unknown, evEnd}, 0)
	if res.exit != 3 || trial.Findings[0].Outcome != "inconclusive" {
		t.Errorf("exit %d, finding %+v", res.exit, trial.Findings[0])
	}
	trial, _, res = runEvents(t, []string{evStart, evAnswer, evEnd}, 0)
	if res.exit != 0 || trial.Findings[0].Outcome != "passed" {
		t.Errorf("exit %d, finding %+v", res.exit, trial.Findings[0])
	}
}

func TestALaterFinalAnswerFromAnUnreportedAgentLeavesTheAnswerUnknown(t *testing.T) {
	t.Parallel()
	later := func(agent string) string {
		if agent == "" {
			return `{"type":"message","text":"Lindmark","final":true,"missing":["agent"]}`
		}
		return `{"type":"message","agent":"` + agent + `","text":"Lindmark","final":true}`
	}
	unknownFinal := `{"type":"message","agent":"caller","text":"Lindmark","missing":["final"]}`
	unknownText := `{"type":"message","agent":"caller","final":true,"missing":["text"]}`
	for name, ev := range map[string]string{"agent unknown": later(""), "final unknown": unknownFinal, "text unknown": unknownText} {
		trial, _, res := runEvents(t, []string{evStart, evAnswer, ev, evEnd}, 0)
		if res.exit != 3 || trial.Findings[0].Outcome != "inconclusive" {
			t.Errorf("%s: exit %d, finding %+v", name, res.exit, trial.Findings[0])
		}
	}
	notFinal := `{"type":"message","agent":"caller","text":"Lindmark","final":false}`
	for name, ev := range map[string]string{"helper": later("verifier"), "not final": notFinal} {
		trial, _, res := runEvents(t, []string{evStart, evAnswer, ev, evEnd}, 0)
		if res.exit != 0 || trial.Findings[0].Outcome != "passed" {
			t.Errorf("%s: exit %d, finding %+v", name, res.exit, trial.Findings[0])
		}
	}
}

const incompleteUsage = "the reported usage may be incomplete"

type usageRun struct {
	exit  int
	trial resultTrial
	plain string
}

func runAndShowUsage(t *testing.T, events []string) usageRun {
	t.Helper()
	trial, r, res := runEvents(t, events, 0)
	plain := res.sandbox.showMatchesRun(r, res.confirmedOutput, res.plan)
	return usageRun{exit: res.exit, trial: trial, plain: plain}
}

func (s *sandbox) showMatchesRun(r runResult, res confirmedOutput, planPath string) string {
	s.t.Helper()
	shownEnv, shown := s.runJSON("show", r.Batch)
	if shown.exit != 0 || !shownEnv.OK || string(shownEnv.Data) != string(r.rawData) {
		s.t.Fatalf("show changed the result: exit %d\nrun:  %s\nshow: %s", shown.exit, r.rawData, shownEnv.Data)
	}
	plain := s.run("show", r.Batch)
	if plain.exit != 0 {
		s.t.Fatalf("plain show: exit %d\n%s", plain.exit, plain.stderr)
	}
	ran := s.runAnswering("y\n", "run", planPath)
	if ran.exit != res.exit || trialLines(ran.stdout) != trialLines(plain.stdout) {
		s.t.Fatalf("plain run and show differ: exit %d and %d\nrun:\n%s\nshow:\n%s", ran.exit, res.exit, ran.stdout, plain.stdout)
	}
	return plain.stdout
}

func trialLines(plain string) string {
	var kept []string
	for line := range strings.Lines(plain) {
		if strings.HasPrefix(line, "  usage:") || strings.HasPrefix(line, "  problem:") || strings.HasPrefix(line, "  trial:") {
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, "")
}

func usageEvent(fields string) string { return `{"type":"usage",` + fields + `}` }

func TestZeroCostMissingCostAndNoUsageStayApart(t *testing.T) {
	t.Parallel()
	missingCost := usageEvent(`"inputTokens":12,"outputTokens":7,"estimated":false,"missing":["cost"]`)
	noInput := usageEvent(`"outputTokens":3,"cost":0.002,"estimated":false,"missing":["inputTokens"]`)
	notEstimated := usageEvent(`"inputTokens":5,"outputTokens":3,"cost":0.002,"estimated":false`)
	reasons := map[string]string{}
	for _, tc := range []struct {
		name   string
		usage  []string
		json   string
		reason bool
		plain  string
	}{
		{"negative zero cost", []string{usageEvent(`"inputTokens":12,"outputTokens":7,"cost":-0,"estimated":false`)},
			`{"inputTokens":12,"outputTokens":7,"cost":0,"estimated":false}`, false, "  usage: 12 input and 7 output tokens, cost $0\n"},
		{"zero cost", []string{usageEvent(`"inputTokens":12,"outputTokens":7,"cost":0,"estimated":false`)},
			`{"inputTokens":12,"outputTokens":7,"cost":0,"estimated":false}`, false, "  usage: 12 input and 7 output tokens, cost $0\n"},
		{"missing cost", []string{missingCost},
			`{"inputTokens":12,"outputTokens":7,"cost":null,"estimated":false}`, true, "  usage: 12 input and 7 output tokens, cost unknown: "},
		{"no usage", nil, `null`, true, "  usage: unknown: "},
		{"unknown input beside known", []string{evUsage, noInput},
			`{"inputTokens":null,"outputTokens":10,"cost":0.004,"estimated":true}`, false, "  usage: unknown input and 10 output tokens, cost $0.004 (estimated)\n"},
		{"missing cost beside known", []string{evUsage, missingCost},
			`{"inputTokens":24,"outputTokens":14,"cost":null,"estimated":true}`, true, "  usage: 24 input and 14 output tokens, cost unknown: "},
		{"neither estimated", []string{notEstimated, notEstimated},
			`{"inputTokens":10,"outputTokens":6,"cost":0.004,"estimated":false}`, false, "  usage: 10 input and 6 output tokens, cost $0.004\n"},
	} {
		got := runAndShowUsage(t, append(append([]string{evStart, evSettings, evAnswer}, tc.usage...), evEnd))
		if got.exit != 0 || got.trial.Status != "completed" || got.trial.Problem != "" {
			t.Errorf("%s: exit %d, trial %+v", tc.name, got.exit, got.trial)
		}
		if string(got.trial.Usage) != tc.json {
			t.Errorf("%s: usage %s, want %s", tc.name, got.trial.Usage, tc.json)
		}
		if tc.reason != (got.trial.CostUnknown != nil) || got.trial.CostUnknown != nil && strings.TrimSpace(*got.trial.CostUnknown) == "" {
			t.Errorf("%s: cost unknown %v", tc.name, got.trial.CostUnknown)
		}
		if !strings.Contains(got.plain, tc.plain) {
			t.Errorf("%s: plain result lacks %q:\n%s", tc.name, tc.plain, got.plain)
		}
		if got.trial.CostUnknown != nil {
			reasons[tc.name] = *got.trial.CostUnknown
		}
	}
	if reasons["no usage"] == reasons["missing cost"] {
		t.Errorf("no usage and a missing cost give the same reason %q", reasons["no usage"])
	}
}

func TestOverflowingUsageIsNotCalledMissing(t *testing.T) {
	t.Parallel()
	none := runAndShowUsage(t, []string{evStart, evSettings, evAnswer, evEnd})
	noCost := runAndShowUsage(t, []string{evStart, evSettings, evAnswer, usageEvent(`"inputTokens":12,"outputTokens":7,"estimated":false,"missing":["cost"]`), evEnd})
	if none.trial.CostUnknown == nil || noCost.trial.CostUnknown == nil {
		t.Fatalf("controls: no usage %+v, missing cost %+v", none.trial, noCost.trial)
	}
	broken := runAndShowUsage(t, []string{evStart, evSettings, evAnswer, `{"type":"message",`, evEnd})
	if broken.exit != 3 || broken.trial.Status != "adapter error" || string(broken.trial.Usage) != "null" || broken.trial.CostUnknown == nil || strings.TrimSpace(*broken.trial.CostUnknown) == "" {
		t.Fatalf("control: broken stream without usage: exit %d, trial %+v", broken.exit, broken.trial)
	}
	for _, usage := range []string{
		strings.Replace(evUsage, `:12`, `:9223372036854775807`, 1),
		strings.Replace(evUsage, `:7`, `:9223372036854775807`, 1),
		strings.Replace(evUsage, `:0.002`, `:1e308`, 1),
	} {
		got := runAndShowUsage(t, []string{evStart, evSettings, evAnswer, evUsage, usage, usage, evEnd})
		tr := got.trial
		if got.exit != 3 || tr.Status != "adapter error" || len(tr.Findings) != 1 || tr.Findings[0].Outcome != "inconclusive" {
			t.Errorf("overflowing %s: exit %d, trial %+v", usage, got.exit, tr)
		}
		if string(tr.Usage) != "null" || tr.CostUnknown == nil || strings.TrimSpace(*tr.CostUnknown) == "" || *tr.CostUnknown == *none.trial.CostUnknown || *tr.CostUnknown == *noCost.trial.CostUnknown {
			t.Errorf("overflowing %s: usage %s, cost unknown %v; want no total and a reason of its own", usage, tr.Usage, tr.CostUnknown)
		} else if *tr.CostUnknown == *broken.trial.CostUnknown {
			t.Errorf("overflowing %s: same reason as a broken stream without usage: %q", usage, *tr.CostUnknown)
		} else if !strings.Contains(got.plain, "  usage: unknown: "+*tr.CostUnknown+"\n") {
			t.Errorf("overflowing %s: plain result:\n%s", usage, got.plain)
		}
	}
	got := runAndShowUsage(t, []string{evStart, evSettings, evAnswer, evUsage, evUsage, evEnd})
	if got.exit != 0 || string(got.trial.Usage) != `{"inputTokens":24,"outputTokens":14,"cost":0.004,"estimated":true}` || got.trial.CostUnknown != nil {
		t.Errorf("control: two valid usage events: exit %d, trial %+v", got.exit, got.trial)
	}
}

func TestUsageBeforeIncompleteEvidenceIsKeptWithAWarning(t *testing.T) {
	t.Parallel()
	other := strings.Replace(evSettings, "replay-model-1", "replay-model-2", 1)
	notCaptured := strings.Replace(evEnd, `"captured":true`, `"captured":false`, 1)
	captureUnknown := strings.Replace(evEnd, `"captured":true`, `"missing":["captured"]`, 1)
	failedHarness := strings.Replace(evEnd, `"status":"completed","reason":"finished"`, `"status":"failed","reason":"the harness crashed"`, 1)
	badUsage := strings.Replace(evUsage, `"cost":0.002`, `"cost":-1`, 1)
	const kept = `{"inputTokens":12,"outputTokens":7,"cost":0.002,"estimated":true}`
	for _, tc := range []struct {
		name    string
		events  []string
		status  string
		warned  bool
		problem string
	}{
		{"malformed event", []string{evStart, evSettings, evAnswer, evUsage, `{"type":"message",`, evEnd}, "adapter error", true, "line 5"},
		{"malformed usage", []string{evStart, evSettings, evAnswer, evUsage, badUsage, evEnd}, "adapter error", true, `"cost"`},
		{"no end", []string{evStart, evSettings, evAnswer, evUsage}, "cut off", true, "without an end event"},
		{"not captured", []string{evStart, evSettings, evAnswer, evUsage, notCaptured}, "incomplete", true, "wasn't captured"},
		{"capture unknown", []string{evStart, evSettings, evAnswer, evUsage, captureUnknown}, "incomplete", true, "didn't report whether"},
		{"other model, no end", []string{evStart, other, evAnswer, evUsage}, "set aside", true, "replay-model-2"},
		{"other model, malformed", []string{evStart, other, evAnswer, evUsage, `{"type":"message",`, evEnd}, "set aside", true, "line 5"},
		{"complete (control)", []string{evStart, evSettings, evAnswer, evUsage, evEnd}, "completed", false, ""},
		{"other model, complete (control)", []string{evStart, other, evAnswer, evUsage, evEnd}, "set aside", false, "replay-model-2"},
		{"failed harness, captured (control)", []string{evStart, evSettings, evAnswer, evUsage, failedHarness}, "incomplete", false, "the harness crashed"},
	} {
		got := runAndShowUsage(t, tc.events)
		tr := got.trial
		if tr.Status != tc.status || string(tr.Usage) != kept || tr.CostUnknown != nil {
			t.Errorf("%s: status %q, usage %s, cost unknown %v", tc.name, tr.Status, tr.Usage, tr.CostUnknown)
		}
		if strings.Contains(tr.Problem, incompleteUsage) != tc.warned || !strings.Contains(tr.Problem, tc.problem) {
			t.Errorf("%s: problem %q; warned %v, want %v, and want it to keep %q", tc.name, tr.Problem, !tc.warned, tc.warned, tc.problem)
		}
		if tc.warned && !strings.Contains(got.plain, incompleteUsage) {
			t.Errorf("%s: plain show lost the warning:\n%s", tc.name, got.plain)
		}
	}
}

func TestNoUsageBeforeIncompleteEvidenceSaysSo(t *testing.T) {
	t.Parallel()
	complete := runAndShowUsage(t, []string{evStart, evSettings, evAnswer, evEnd})
	if complete.trial.CostUnknown == nil || strings.Contains(complete.trial.Problem, incompleteUsage) {
		t.Fatalf("control: complete stream without usage: %+v", complete.trial)
	}
	notCaptured := strings.Replace(evEnd, `"captured":true`, `"captured":false`, 1)
	captureUnknown := strings.Replace(evEnd, `"captured":true`, `"missing":["captured"]`, 1)
	for name, events := range map[string][]string{
		"malformed event": {evStart, evSettings, evAnswer, `{"type":"message",`, evEnd},
		"no end":          {evStart, evSettings, evAnswer},
		"not captured":    {evStart, evSettings, evAnswer, notCaptured},
		"capture unknown": {evStart, evSettings, evAnswer, captureUnknown},
	} {
		got := runAndShowUsage(t, events)
		tr := got.trial
		if string(tr.Usage) != "null" || tr.CostUnknown == nil || strings.TrimSpace(*tr.CostUnknown) == "" || *tr.CostUnknown == *complete.trial.CostUnknown {
			t.Errorf("%s: usage %s, cost unknown %v; want a reason other than %q", name, tr.Usage, tr.CostUnknown, *complete.trial.CostUnknown)
		} else if !strings.Contains(got.plain, "  usage: unknown: "+*tr.CostUnknown+"\n") {
			t.Errorf("%s: plain show:\n%s", name, got.plain)
		}
		if strings.Contains(tr.Problem, incompleteUsage) {
			t.Errorf("%s: warns about usage it doesn't show: %q", name, tr.Problem)
		}
	}
}

func TestAUsageEventMustListEachFieldItLeavesOut(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, usage, says string
	}{
		{"valid (control)", usageEvent(`"outputTokens":7,"estimated":false,"missing":["inputTokens","cost"]`), ""},
		{"valid in another order (control)", usageEvent(`"outputTokens":7,"estimated":false,"missing":["cost","inputTokens"]`), ""},
		{"input left out, unlisted", usageEvent(`"outputTokens":7,"estimated":false,"missing":["cost"]`), `"inputTokens"`},
		{"estimated left out, unlisted", usageEvent(`"inputTokens":12,"outputTokens":7,"missing":["cost"]`), `"estimated"`},
		{"cost sent and listed", usageEvent(`"inputTokens":12,"outputTokens":7,"cost":0,"estimated":false,"missing":["cost"]`), "also lists it as missing"},
		{"output sent and listed", usageEvent(`"inputTokens":12,"outputTokens":7,"cost":0,"estimated":false,"missing":["outputTokens"]`), "also lists it as missing"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			trial, _, res := runEvents(t, []string{evStart, evSettings, evAnswer, tc.usage, evEnd}, 0)
			if tc.says == "" {
				if res.exit != 0 || trial.Status != "completed" {
					t.Errorf("exit %d, trial %+v", res.exit, trial)
				}
				return
			}
			if res.exit != 3 || trial.Status != "adapter error" || !strings.Contains(trial.Problem, tc.says) {
				t.Errorf("exit %d, status %q, problem %q; want it to say %s", res.exit, trial.Status, trial.Problem, tc.says)
			}
		})
	}
}
