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

func runEvents(t *testing.T, events []string, adapterExit int) (resultTrial, runResult, confirmedOutput) {
	t.Helper()
	s := newSandbox(t)
	replay := s.newReplayAdapter("replay", events, "", adapterExit)
	replay.register("replay")
	planPath := s.writePlan("plan.json", planFor(s.writeSuite("evals/geo.json", oneCaseSuite), "replay"))
	res := s.runAnswering("y\n", "--json", "1", "run", planPath)
	r := decodeResult(t, res.stdout)
	return r.onlyTrial(t), r, res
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

func TestUsageTotalsCannotOverflow(t *testing.T) {
	t.Parallel()
	for _, usage := range []string{
		strings.Replace(evUsage, `:12`, `:9223372036854775807`, 1),
		strings.Replace(evUsage, `:7`, `:9223372036854775807`, 1),
		strings.Replace(evUsage, `:0.002`, `:1e308`, 1),
	} {
		trial, _, res := runEvents(t, []string{evStart, evSettings, evAnswer, usage, usage, evEnd}, 0)
		if res.exit != 3 || trial.Status != "adapter error" || trial.Findings[0].Outcome != "inconclusive" {
			t.Errorf("overflowing %s: exit %d, trial %+v", usage, res.exit, trial)
		}
	}
	trial, _, res := runEvents(t, []string{evStart, evSettings, evAnswer, evUsage, evUsage, evEnd}, 0)
	if res.exit != 0 || trial.Status != "completed" || !strings.Contains(res.stdout, `"usage":{"inputTokens":24,"outputTokens":14,"cost":0.004,"estimated":true}`) {
		t.Errorf("control: two valid usage events: exit %d, trial %+v\n%s", res.exit, trial, res.stdout)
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
		s := newSandbox(t)
		events := append(append([]string{evStart, evSettings, evAnswer}, tc.usage...), evEnd)
		s.newReplayAdapter("replay", events, "", 0).register("replay")
		plan := s.writePlan("plan.json", planFor(s.writeSuite("evals/geo.json", oneCaseSuite), "replay"))
		res := s.runAnswering("y\n", "--json", "1", "run", plan)
		r := decodeResult(t, res.stdout)
		shown := s.run("show", r.Batch)
		if res.exit != 0 || !strings.Contains(res.stdout, tc.json) || shown.exit != 0 || !strings.Contains(shown.stdout, tc.plain) {
			t.Errorf("%s: JSON: %s\nplain: %s", tc.name, res.stdout, shown.stdout)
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
