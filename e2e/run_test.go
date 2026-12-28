package e2e

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"
)

var batchLine = regexp.MustCompile(`(?m)^Batch (b-[0-9]{8}-[0-9]{6}-[0-9a-f]{8})$`)

func TestRunOneCaseAndSeeItsFinding(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newReplayAdapter("replay", answerEvents("The capital of Veloria is Port Amsel."), "raw harness bytes\n", 0)
	replay.register("replay")
	suite := s.writeSuite("evals/geo.json", oneCaseSuite)
	planPath := s.writePlan("plan.json", planFor(suite, "replay"))

	res := s.runAnswering("y\n", "--json", "1", "run", planPath)
	if res.exit != 0 {
		t.Fatalf("run: exit %d\nstdout: %s\nstderr: %s\nterminal: %s", res.exit, res.stdout, res.stderr, res.terminal)
	}
	m := batchLine.FindStringSubmatch(res.stderr)
	if m == nil {
		t.Fatalf("no batch ID on stderr: %q", res.stderr)
	}
	r := decodeResult(t, res.stdout)
	if r.Batch != m[1] || r.Outcome != "passed" {
		t.Errorf("result batch %q outcome %q, stderr named %q", r.Batch, r.Outcome, m[1])
	}
	trial := r.onlyTrial(t)
	if trial.Case != "geo:7" || trial.Status != "completed" || len(trial.Findings) != 1 {
		t.Fatalf("trial = %+v", trial)
	}
	f := trial.Findings[0]
	if f.Check != "names-capital" || f.Outcome != "passed" ||
		!strings.Contains(trial.Asked, "Veloria") || !strings.Contains(f.Expected, "Port Amsel") ||
		!strings.Contains(f.Seen, "The capital of Veloria is Port Amsel.") {
		t.Errorf("finding = %+v, asked %q", f, trial.Asked)
	}
	if replay.runs() != 1 {
		t.Errorf("the adapter ran %d times, want 1", replay.runs())
	}

	env, shown := s.runJSON("show", r.Batch)
	if shown.exit != 0 {
		t.Fatalf("show: exit %d\n%s%s", shown.exit, shown.stdout, shown.stderr)
	}
	var again runResult
	decodeData(t, env, &again)
	if again.Batch != r.Batch || again.Outcome != "passed" || again.onlyTrial(t).Findings[0].Outcome != "passed" {
		t.Errorf("show = %s", shown.stdout)
	}

	replay.setRun(answerEvents("The capital of Veloria is Lindmark."), "", 0)
	res = s.runAnswering("y\n", "--json", "1", "run", planPath)
	r = decodeResult(t, res.stdout)
	if res.exit != 1 || r.Outcome != "failed" || r.onlyTrial(t).Findings[0].Outcome != "failed" {
		t.Errorf("non-matching answer: exit %d, %s", res.exit, res.stdout)
	}
}

func TestShowWithAnUnknownIDIsAnError(t *testing.T) {
	t.Parallel()
	s, _, planPath := confirmSetup(t)
	ran := decodeResult(t, s.runAnswering("y\n", "--json", "1", "run", planPath).stdout)
	env, res := s.runJSON("show", "b-20260101-000000-00000000")
	expectError(t, env, res, 2, "not_found")
	env, res = s.runJSON("show", "../../etc")
	expectError(t, env, res, 2, "not_found")
	env, res = s.runJSON("show", ran.Batch)
	var shown runResult
	decodeData(t, env, &shown)
	if res.exit != 0 || shown.Batch != ran.Batch {
		t.Errorf("a real batch: exit %d, shown %q, want %q", res.exit, shown.Batch, ran.Batch)
	}
}

func TestTheAdapterGetsOneJSONRequestOnStdin(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newReplayAdapter("replay", answerEvents("Port Amsel"), "", 0)
	replay.register("replay")
	planPath := s.writePlan("plan.json", planFor(s.writeSuite("evals/geo.json", oneCaseSuite), "replay"))

	refused := s.runAnswering("n\n", "--json", "1", "run", planPath)
	if refused.exit != 5 || replay.requestsSent() != nil {
		t.Fatalf("refused run: exit %d, requests %q", refused.exit, replay.requestsSent())
	}
	res := s.runAnswering("y\n", "--json", "1", "run", planPath)
	if res.exit != 0 {
		t.Fatalf("run: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
	}
	sent := replay.requestsSent()
	if len(sent) != 1 {
		t.Fatalf("requests = %q, want one line", sent)
	}
	var req struct {
		Contract      int             `json:"contract"`
		Effort        json.RawMessage `json:"effort"`
		Prompt        string          `json:"prompt"`
		Model         string          `json:"model"`
		HarnessOutput string          `json:"harnessOutput"`
	}
	if err := json.Unmarshal([]byte(sent[0]), &req); err != nil {
		t.Fatalf("request isn't JSON: %v: %s", err, sent[0])
	}
	if req.Contract != 1 || req.Effort != nil || !strings.Contains(req.Prompt, "Veloria") || req.Model != "replay-model-1" || req.HarnessOutput == "" {
		t.Errorf("request = %s", sent[0])
	}
}

func TestThePlainResultLeadsWithWhatWasAskedExpectedAndSeen(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newReplayAdapter("replay", answerEvents("The capital of Veloria is Lindmark."), "", 0)
	replay.register("replay")
	planPath := s.writePlan("plan.json", planFor(s.writeSuite("evals/geo.json", oneCaseSuite), "replay"))
	res := s.runAnswering("y\n", "run", planPath)
	if res.exit != 1 {
		t.Fatalf("run: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
	}
	history := s.run("history")
	fields := strings.Fields(history.stdout)
	if history.exit != 0 || len(fields) == 0 || fields[0] != batchLine.FindStringSubmatch(res.stderr)[1] {
		t.Fatalf("plain history: %s", history.stdout)
	}
	shown := s.run("show", fields[0])
	for _, kind := range []string{"evaluation", "trial", "finding"} {
		id := regexp.MustCompile(kind + `-[0-9]{8}-[0-9]{6}-[0-9a-f]{8}-[0-9a-f]{16}`).FindString(shown.stdout)
		if id == "" || strings.Contains(res.stdout, id) {
			t.Fatalf("expected %s ID only in show, run=%s show=%s", kind, res.stdout, shown.stdout)
		}
		if detail := s.run("show", id); detail.exit != 0 || !strings.Contains(detail.stdout, "names-capital") || !strings.Contains(detail.stdout, "FAILED") {
			t.Errorf("opening %s: %s%s", id, detail.stdout, detail.stderr)
		}
	}
	for _, out := range []string{res.stdout, shown.stdout} {
		asked := strings.Index(out, "asked: What is the capital")
		expected := strings.Index(out, "expected: the final answer matches /Port Amsel/")
		seen := strings.Index(out, "seen: the final answer: The capital of Veloria is Lindmark.")
		verdict := strings.Index(out, "FAILED")
		if asked < 0 || expected < 0 || seen < 0 || verdict < 0 {
			t.Fatalf("missing a part:\n%s", out)
		}
		if asked > expected || expected > seen || seen > verdict {
			t.Errorf("want asked, expected, seen, then the verdict:\n%s", out)
		}
	}
}
