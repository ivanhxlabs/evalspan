package e2e

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// replayAdapter is a scripted adapter that also replays one attempt for
// `run`, and records each request EvalSpan sent it.
type replayAdapter struct {
	*scriptedAdapter
	requests string
}

// newReplayAdapter writes a fixture with validDescribe and a run that prints
// events, writes harnessOutput and exits with exit.
func (s *sandbox) newReplayAdapter(name string, events []string, harnessOutput string, exit int) *replayAdapter {
	s.t.Helper()
	a := &replayAdapter{scriptedAdapter: s.newScriptedAdapter(name, validDescribe)}
	a.requests = filepath.Join(s.dir, "adapters", name, "requests.jsonl")
	a.setRun(events, harnessOutput, exit)
	return a
}

func (a *replayAdapter) setRun(events []string, harnessOutput string, exit int) {
	a.s.t.Helper()
	var raw []json.RawMessage
	for _, e := range events {
		if json.Valid([]byte(e)) {
			raw = append(raw, json.RawMessage(e))
		} else {
			// Printed verbatim by the adapter.
			quoted, _ := json.Marshal(e)
			raw = append(raw, quoted)
		}
	}
	run, err := json.Marshal(map[string]any{"harnessOutput": harnessOutput, "events": raw, "exit": exit})
	if err != nil {
		a.s.t.Fatal(err)
	}
	rel, _ := filepath.Rel(a.s.dir, a.fixture)
	a.s.writeFile(rel, `{"describe": `+validDescribe+`, "run": `+string(run)+`}`, 0o600)
}

func (a *replayAdapter) command() []string {
	return append(a.scriptedAdapter.command(), "--requests", a.requests)
}

// register registers the adapter under name.
func (a *replayAdapter) register(name string) {
	a.s.t.Helper()
	args := append([]string{"adapter", "register", name}, a.command()...)
	env, res := a.s.runJSON(args...)
	if res.exit != 0 || !env.OK {
		a.s.t.Fatalf("register %s: exit %d\n%s%s", name, res.exit, res.stdout, res.stderr)
	}
}

// runs is how many times `run` was started.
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

// requestsSent are the requests the adapter read on stdin, one per launch.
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

// Invented events for one attempt that ends normally with answer as the
// caller's final answer.
func answerEvents(answer string) []string {
	text, _ := json.Marshal(answer)
	return []string{
		`{"type":"start","contract":1,"adapter":{"name":"scripted","version":"0.3.1"},"harness":{"name":"Replay Harness","version":"7.2.0"}}`,
		`{"type":"settings","model":"replay-model-1","effort":"low","tools":[],"skills":[],"permissionMode":"default","invokedSkills":[]}`,
		`{"type":"message","agent":"caller","text":` + string(text) + `,"final":true}`,
		`{"type":"usage","inputTokens":12,"outputTokens":7,"cost":0,"estimated":false}`,
		`{"type":"end","status":"completed","reason":"finished","captured":true,"blindSpots":[]}`,
	}
}

// writeSuite writes a native suite and returns its path relative to the
// sandbox.
func (s *sandbox) writeSuite(rel, content string) string {
	s.t.Helper()
	s.writeFile(rel, content, 0o600)
	return rel
}

// writePlan writes a plan in the sandbox and returns its path.
func (s *sandbox) writePlan(rel, content string) string {
	s.t.Helper()
	return s.writeFile(rel, content, 0o600)
}

// oneCaseSuite is an invented native suite with one case and one regex check
// on the final answer.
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

// planFor is a plan that runs suite on one target with adapter.
func planFor(suite, adapterName string) string {
	return `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "` + suite + `"}},
  "targets": {"main": {"adapter": "` + adapterName + `", "model": "replay-model-1"}}
}`
}

// runResult is the part of a batch result the tests read.
type runResult struct {
	Batch       string         `json:"batch"`
	Outcome     string         `json:"outcome"`
	ExitCode    int            `json:"exitCode"`
	Folder      string         `json:"folder"`
	Counts      map[string]int `json:"counts"`
	Evaluations []struct {
		Target string        `json:"target"`
		Model  string        `json:"model"`
		Trials []resultTrial `json:"trials"`
	} `json:"evaluations"`
}

type resultTrial struct {
	Case          string          `json:"case"`
	Status        string          `json:"status"`
	Problem       string          `json:"problem"`
	Asked         string          `json:"asked"`
	Answer        *string         `json:"answer"`
	ReportedModel *string         `json:"reportedModel"`
	Events        map[string]int  `json:"events"`
	Findings      []resultFinding `json:"findings"`
}

type resultFinding struct {
	Check    string `json:"check"`
	Expected string `json:"expected"`
	Seen     string `json:"seen"`
	Outcome  string `json:"outcome"`
	Reason   string `json:"reason"`
}

func decodeResult(t *testing.T, stdout string) runResult {
	t.Helper()
	env := parseEnvelope(t, commandOutput{stdout: stdout})
	var r runResult
	decodeData(t, env, &r)
	return r
}

// onlyTrial returns the single trial in a one-trial result.
func (r runResult) onlyTrial(t *testing.T) resultTrial {
	t.Helper()
	if len(r.Evaluations) != 1 || len(r.Evaluations[0].Trials) != 1 {
		t.Fatalf("want one evaluation with one trial, got %+v", r)
	}
	return r.Evaluations[0].Trials[0]
}
