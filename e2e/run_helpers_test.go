package e2e

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type replayAdapter struct {
	*scriptedAdapter
	requests string
}

func (s *sandbox) newReplayAdapter(name string, events []string, harnessOutput string, exit int) *replayAdapter {
	s.t.Helper()
	a := &replayAdapter{scriptedAdapter: s.newScriptedAdapter(name, validDescribe)}
	a.requests = filepath.Join(s.dir, "adapters", name, "requests.jsonl")
	a.setRun(events, harnessOutput, exit)
	return a
}

func (a *replayAdapter) setRun(events []string, harnessOutput string, exit int) {
	a.s.t.Helper()
	a.setRunWith(events, map[string]any{"harnessOutput": harnessOutput, "exit": exit})
}

func (a *replayAdapter) setRunWith(events []string, run map[string]any) {
	a.s.t.Helper()
	run["events"] = rawEvents(events)
	a.setFixtureRuns(nil, run)
}

func rawEvents(events []string) []any {
	raw := make([]any, len(events))
	for i, line := range events {
		if json.Valid([]byte(line)) {
			raw[i] = json.RawMessage(line)
		} else {
			raw[i] = line
		}
	}
	return raw
}

func (a *replayAdapter) setFixtureRuns(runs []map[string]any, fallback map[string]any) {
	a.s.t.Helper()
	fx := map[string]any{"describe": json.RawMessage(validDescribe)}
	if len(runs) > 0 {
		fx["runs"] = runs
	}
	if fallback != nil {
		fx["run"] = fallback
	}
	encoded, err := json.Marshal(fx)
	if err != nil {
		a.s.t.Fatal(err)
	}
	a.writeFixture(string(encoded))
}

func (a *replayAdapter) command() []string {
	return append(a.scriptedAdapter.command(), "--requests", a.requests)
}

func (a *replayAdapter) register(name string) {
	a.s.t.Helper()
	args := append([]string{"adapter", "register", name}, a.command()...)
	env, res := a.s.runJSON(args...)
	if res.exit != 0 || !env.OK {
		a.s.t.Fatalf("register %s: exit %d\n%s%s", name, res.exit, res.stdout, res.stderr)
	}
}

func (a *replayAdapter) runs() int {
	a.s.t.Helper()
	data, err := os.ReadFile(a.log)
	if errors.Is(err, os.ErrNotExist) {
		return 0
	}
	if err != nil {
		a.s.t.Fatal(err)
	}
	return strings.Count(string(data), "run\n")
}

func (a *replayAdapter) requestsSent() []string {
	a.s.t.Helper()
	data, err := os.ReadFile(a.requests)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		a.s.t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
}

func answerEvents(answer string) []string {
	return answerEventsFor("replay-model-1", "low", answer)
}

func answerEventsFor(model, effort, answer string) []string {
	text, _ := json.Marshal(answer)
	m, _ := json.Marshal(model)
	e, _ := json.Marshal(effort)
	return []string{
		`{"type":"start","contract":1,"adapter":{"name":"scripted","version":"0.3.1"},"harness":{"name":"Replay Harness","version":"7.2.0"}}`,
		`{"type":"settings","model":` + string(m) + `,"effort":` + string(e) + `,"tools":[],"skills":[],"permissionMode":"default","invokedSkills":[]}`,
		`{"type":"message","agent":"caller","text":` + string(text) + `,"final":true}`,
		`{"type":"usage","inputTokens":12,"outputTokens":7,"cost":0,"estimated":false}`,
		`{"type":"end","status":"completed","reason":"finished","captured":true,"blindSpots":[]}`,
	}
}

func (s *sandbox) writeSuite(rel, content string) string {
	s.t.Helper()
	s.writeFile(rel, content, 0o600)
	return rel
}

func (s *sandbox) writePlan(rel, content string) string {
	s.t.Helper()
	return s.writeFile(rel, content, 0o600)
}

const oneCaseSuite = `{
  "version": 1,
  "evals": [
    {
      "id": 7,
      "name": "names the capital",
      "prompt": "What is the capital of the invented country Veloria?",
      "checks": [
        {"name": "names-capital", "type": "regex", "pattern": "Port Amsel"}
      ]
    }
  ]
}`

func planFor(suite, adapterName string) string {
	return `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "` + suite + `"}},
  "targets": {"main": {"adapter": "` + adapterName + `", "model": "replay-model-1"}}
}`
}

type runResult struct {
	rawData     json.RawMessage
	Batch       string         `json:"batch"`
	Outcome     string         `json:"outcome"`
	ExitCode    int            `json:"exitCode"`
	Folder      string         `json:"folder"`
	Counts      map[string]int `json:"counts"`
	Evaluations []struct {
		ID     string        `json:"id"`
		Target string        `json:"target"`
		Model  string        `json:"model"`
		Trials []resultTrial `json:"trials"`
	} `json:"evaluations"`
}

type resultTrial struct {
	Case              string          `json:"case"`
	Trial             int             `json:"trial"`
	Setup             int             `json:"setup"`
	Attempt           json.RawMessage `json:"attempt"`
	Status            string          `json:"status"`
	Problem           string          `json:"problem"`
	LimitReached      string          `json:"limitReached"`
	Asked             string          `json:"asked"`
	Answer            *string         `json:"answer"`
	ReportedModel     *string         `json:"reportedModel"`
	Events            map[string]int  `json:"events"`
	Usage             json.RawMessage `json:"usage"`
	CostUnknown       *string         `json:"costUnknown"`
	Created           json.RawMessage `json:"created"`
	Deleted           json.RawMessage `json:"deleted"`
	NotSaved          json.RawMessage `json:"notSaved"`
	InvokedSkills     []string        `json:"invokedSkills"`
	LaunchCheckSkills *[]string       `json:"launchCheckSkills"`
	Refusals          []resultRefusal `json:"refusals"`
	Findings          []resultFinding `json:"findings"`
}

type resultRefusal struct {
	Request     *string `json:"request"`
	Tool        *string `json:"tool"`
	Agent       *string `json:"agent"`
	Actor       *string `json:"actor"`
	Enforcement string  `json:"enforcement"`
}

type builtInTrial struct {
	resultTrial
	Effort       *string `json:"effort"`
	EffortSource *string `json:"effortSource"`
	Usage        *struct {
		InputTokens  *int64   `json:"inputTokens"`
		OutputTokens *int64   `json:"outputTokens"`
		Cost         *float64 `json:"cost"`
		Estimated    *bool    `json:"estimated"`
	} `json:"usage"`
}

func (s *sandbox) runBuiltIn(planPath string) (confirmedOutput, builtInTrial) {
	s.t.Helper()
	res := s.runAnswering("y\n", "--json", "1", "run", planPath)
	env := parseEnvelope(s.t, res.commandOutput)
	if !env.OK {
		s.t.Fatalf("run failed: exit %d\n%s\n%s", res.exit, res.stdout, res.stderr)
	}
	var data struct {
		Evaluations []struct {
			Trials []builtInTrial `json:"trials"`
		} `json:"evaluations"`
	}
	decodeData(s.t, env, &data)
	if len(data.Evaluations) != 1 || len(data.Evaluations[0].Trials) != 1 {
		s.t.Fatalf("want one trial, got %s", env.Data)
	}
	return res, data.Evaluations[0].Trials[0]
}

type resultMatchedRequest struct {
	Request *string `json:"request"`
	Agent   *string `json:"agent"`
	Actor   *string `json:"actor"`
	Tool    string  `json:"tool"`
	Refused bool    `json:"refused"`
}

type resultFinding struct {
	Check    string                 `json:"check"`
	Type     string                 `json:"type"`
	Category string                 `json:"category"`
	Actor    string                 `json:"actor"`
	Reads    string                 `json:"reads"`
	Expected string                 `json:"expected"`
	Seen     string                 `json:"seen"`
	Outcome  string                 `json:"outcome"`
	Reason   string                 `json:"reason"`
	Matches  *int                   `json:"matches"`
	Requests []resultMatchedRequest `json:"requests"`
}

func decodeResult(t *testing.T, stdout string) runResult {
	t.Helper()
	env := parseEnvelope(t, commandOutput{stdout: stdout})
	var r runResult
	decodeData(t, env, &r)
	r.rawData = env.Data
	return r
}

func (s *sandbox) showResult(batch string) runResult {
	s.t.Helper()
	env, res := s.runJSON("show", batch)
	if res.exit != 0 || !env.OK {
		s.t.Fatalf("show %s: exit %d\n%s%s", batch, res.exit, res.stdout, res.stderr)
	}
	return decodeResult(s.t, res.stdout)
}

func (r runResult) onlyTrial(t *testing.T) resultTrial {
	t.Helper()
	if len(r.Evaluations) != 1 || len(r.Evaluations[0].Trials) != 1 {
		t.Fatalf("want one evaluation with one trial, got %+v", r)
	}
	return r.Evaluations[0].Trials[0]
}

func (s *sandbox) runAndShowBuiltIn(planPath string) usageRun {
	s.t.Helper()
	res := s.runAnswering("y\n", "--json", "1", "run", planPath)
	r := decodeResult(s.t, res.stdout)
	trial := r.onlyTrial(s.t)
	plain := s.showMatchesRun(r, res, planPath)
	return usageRun{exit: res.exit, trial: trial, plain: plain}
}

func (got usageRun) checkStatus(t *testing.T, status string) {
	t.Helper()
	wantExit := 3
	if status == "completed" {
		wantExit = 0
	}
	if got.exit != wantExit || got.trial.Status != status {
		t.Errorf("exit %d, status %q; want exit %d, status %q", got.exit, got.trial.Status, wantExit, status)
	}
}

type usageCase struct {
	name, json, plain, status string
	reason                    bool
}

func (c usageCase) check(t *testing.T, got usageRun) {
	t.Helper()
	got.checkStatus(t, c.status)
	if string(got.trial.Usage) != c.json {
		t.Errorf("usage %s, want %s", got.trial.Usage, c.json)
	}
	if c.reason != (got.trial.CostUnknown != nil) || got.trial.CostUnknown != nil && strings.TrimSpace(*got.trial.CostUnknown) == "" {
		t.Errorf("cost unknown %v, want a reason: %v", got.trial.CostUnknown, c.reason)
	}
	if !strings.Contains(got.plain, c.plain) {
		t.Errorf("plain result lacks %q:\n%s", c.plain, got.plain)
	}
}

type keptUsageCase struct {
	name, status string
	warned       bool
}

func (c keptUsageCase) check(t *testing.T, got usageRun, kept string, costKnown bool) {
	t.Helper()
	got.checkStatus(t, c.status)
	if string(got.trial.Usage) != kept || costKnown != (got.trial.CostUnknown == nil) {
		t.Errorf("usage %s, want %s; cost unknown %v, want cost known: %v", got.trial.Usage, kept, got.trial.CostUnknown, costKnown)
	}
	if strings.Contains(got.trial.Problem, incompleteUsage) != c.warned || strings.Contains(got.plain, incompleteUsage) != c.warned {
		t.Errorf("problem %q, want warned %v\n%s", got.trial.Problem, c.warned, got.plain)
	}
}
