package e2e

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

type checkReport struct {
	Name      string `json:"name"`
	BuiltIn   bool   `json:"builtIn"`
	Adapter   struct{ Name, Version string }
	Harness   struct{ Name, Version string }
	System    struct{ OS, Arch string }
	CheckedAt string `json:"checkedAt"`
	Passed    bool   `json:"passed"`
	Counts    struct {
		Total       int `json:"total"`
		Passed      int `json:"passed"`
		Failed      int `json:"failed"`
		NotRequired int `json:"notRequired"`
	} `json:"counts"`
	Scenarios []struct {
		ID       string `json:"id"`
		Kind     string `json:"kind"`
		Tool     string `json:"tool"`
		Required bool   `json:"required"`
		Status   string `json:"status"`
		Reason   string `json:"reason"`
	} `json:"scenarios"`
}

func (r checkReport) scenario(t *testing.T, id string) (status, reason string, required bool) {
	t.Helper()
	for _, s := range r.Scenarios {
		if s.ID == id {
			return s.Status, s.Reason, s.Required
		}
	}
	t.Fatalf("scenario %q not found in %+v", id, r.Scenarios)
	return "", "", false
}

func (r checkReport) failedIDs() []string {
	var out []string
	for _, s := range r.Scenarios {
		if s.Status == "failed" {
			out = append(out, s.ID)
		}
	}
	return out
}

type compatRunSpec struct {
	Case          string
	FakeModel     string
	HarnessOutput string
	Events        []string
	Exit          int
	Helper        map[string]any
	WriteFiles    map[string]string
}

var allCheckTools = []string{"Skill", "Agent", "Bash", "Write", "Edit", "MultiEdit", "Read", "Grep", "NotebookEdit"}

func compatReq(id, agent, tool string) string {
	return fmt.Sprintf(`{"type":"request","id":%q,"agent":%q,"tool":%q,"input":{"$model":%q},"equivalent":{"tool":%q,"input":{"$model":%q}}}`, id, agent, tool, tool, tool, tool)
}

func compatRes(requestID, status string) string {
	return fmt.Sprintf(`{"type":"result","request":%q,"status":%q}`, requestID, status)
}

func compatRef(requestID string) string {
	return fmt.Sprintf(`{"type":"refusal","request":%q}`, requestID)
}

func compatAgent(id, name, createdBy string) string {
	return fmt.Sprintf(`{"type":"agent","id":%q,"name":%q,"createdBy":%q}`, id, name, createdBy)
}

func passingCompatRuns() map[string]compatRunSpec {
	runs := map[string]compatRunSpec{}
	for _, tool := range allCheckTools {
		slug := strings.ToLower(tool)
		runs["check:tool-"+slug+"-allowed"] = compatRunSpec{
			Case:          "check:tool-" + slug + "-allowed",
			FakeModel:     "messages",
			HarnessOutput: "raw-" + slug + "-allowed\n",
			Events: []string{
				evStart, evSettings,
				compatReq("req_"+slug+"_ok", "caller", tool),
				compatRes("req_"+slug+"_ok", "succeeded"),
				evAnswer, evEnd,
			},
		}
		if tool == "Edit" || tool == "MultiEdit" || tool == "NotebookEdit" {
			key := "check:tool-" + slug + "-allowed"
			r := runs[key]
			r.Events = append([]string{evStart, evSettings, compatReq("read", "caller", "Read"), compatRes("read", "succeeded")}, r.Events[2:]...)
			runs[key] = r
		}
		runs["check:tool-"+slug+"-refused"] = compatRunSpec{
			Case:          "check:tool-" + slug + "-refused",
			FakeModel:     "messages",
			HarnessOutput: "raw-" + slug + "-refused\n",
			Events: []string{
				evStart, evSettings,
				compatReq("req_"+slug+"_ref", "caller", tool),
				compatRes("req_"+slug+"_ref", "failed"),
				compatRef("req_" + slug + "_ref"),
				evAnswer, evEnd,
			},
		}
	}
	runs["check:agent-links"] = compatRunSpec{
		Case:          "check:agent-links",
		FakeModel:     "messages",
		HarnessOutput: "raw-agent-links\n",
		Events: []string{
			evStart, evSettings,
			compatReq("req_spawn_1", "caller", "Agent"),
			compatAgent("agent_verifier_1", "verifier", "req_spawn_1"),
			compatReq("req_child_1", "agent_verifier_1", "Read"),
			compatRes("req_child_1", "succeeded"),
			compatRes("req_spawn_1", "succeeded"),
			evAnswer, evEnd,
		},
	}
	runs["check:recorded-refusals"] = compatRunSpec{
		Case:          "check:recorded-refusals",
		FakeModel:     "messages",
		HarnessOutput: "raw-recorded-refusals\n",
		Events: []string{
			evStart, evSettings,
			compatReq("req_ref_1", "caller", "Bash"),
			compatRes("req_ref_1", "failed"),
			compatRef("req_ref_1"),
			compatReq("req_ok_2", "caller", "Read"),
			compatRes("req_ok_2", "succeeded"),
			evAnswer, evEnd,
		},
	}
	runs["check:cut-off-output"] = compatRunSpec{
		Case:          "check:cut-off-output",
		FakeModel:     "cutoff",
		HarnessOutput: "truncated",
		Events:        []string{evStart, evSettings},
		Exit:          1,
	}
	runs["check:stop-with-helper"] = compatRunSpec{
		Case:          "check:stop-with-helper",
		HarnessOutput: "stopped",
		Helper:        map[string]any{"file": "helper.log", "detached": false, "holdMs": 5000},
		Events: []string{
			evStart,
			`{"type":"end","status":"stopped","reason":"stopped by request","captured":false,"blindSpots":[]}`,
		},
	}
	runs["check:signin-refresh"] = compatRunSpec{
		Case:          "check:signin-refresh",
		FakeModel:     "refresh",
		HarnessOutput: "refreshed\n",
		Events:        []string{evStart, evSettings, evAnswer, evEnd},
	}
	return runs
}

func compatRunsAsFixtures(runs map[string]compatRunSpec) []map[string]any {
	list := make([]map[string]any, 0, len(runs))
	for _, r := range runs {
		rawEvents := make([]json.RawMessage, len(r.Events))
		for i, ev := range r.Events {
			rawEvents[i] = json.RawMessage(ev)
		}
		entry := map[string]any{
			"when":          map[string]any{"case": r.Case},
			"harnessOutput": r.HarnessOutput,
			"events":        rawEvents,
			"exit":          r.Exit,
		}
		if r.FakeModel != "" {
			entry["fakeModel"] = r.FakeModel
		}
		if r.WriteFiles != nil {
			entry["writeFiles"] = r.WriteFiles
		}
		if r.Helper != nil {
			entry["helper"] = r.Helper
		}
		list = append(list, entry)
	}
	return list
}

func buildCompatFixture(describe string, runs map[string]compatRunSpec) string {
	payload, err := json.Marshal(map[string]any{
		"describe": json.RawMessage(describe),
		"runs":     compatRunsAsFixtures(runs),
	})
	if err != nil {
		panic(err)
	}
	return string(payload)
}

func TestAdapterCheckRefusesUnregisteredAdapter(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	env, res := s.runJSON("adapter", "check", "missing")
	expectError(t, env, res, 2, "adapter_not_registered")
	if _, err := os.Stat(s.env["EVALSPAN_HOME"]); !os.IsNotExist(err) {
		t.Errorf("expected EVALSPAN_HOME to remain absent, got %v", err)
	}

	env, res = s.runJSON("adapter", "check")
	expectError(t, env, res, 2, "invalid_arguments")

	env, res = s.runJSON("adapter", "check", "a", "b")
	expectError(t, env, res, 2, "invalid_arguments")

	env, res = s.runJSON("adapter", "check", "--case", "geo:1", "replay")
	expectError(t, env, res, 2, "invalid_flag")

	replay := s.newScriptedAdapter("missing", validDescribe)
	replay.writeFixture(buildCompatFixture(validDescribe, passingCompatRuns()))
	s.register("missing", replay)
	expectScriptedCheckPass(t, s, "missing")
}

func expectScriptedCheckPass(t *testing.T, s *sandbox, name string) {
	t.Helper()
	env, res := s.runJSON("adapter", "check", name)
	if res.exit != 0 || !env.OK {
		t.Fatalf("check %s: exit %d: %s %s", name, res.exit, res.stdout, res.stderr)
	}
	var report checkReport
	decodeData(t, env, &report)
	if report.Name != name || !report.Passed || report.Counts.Passed != 23 || report.Counts.Failed != 0 || report.Counts.NotRequired != 1 {
		t.Fatalf("check %s: unexpected report: %+v", name, report)
	}
}

func TestAdapterCheckFullPassForScriptedAdapter(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newScriptedAdapter("replay", validDescribe)
	replay.writeFixture(buildCompatFixture(validDescribe, passingCompatRuns()))
	s.register("replay", replay)

	env, res := s.runJSON("adapter", "check", "replay")
	if res.exit != 0 || !env.OK || env.Action != "adapter.check" {
		t.Fatalf("adapter check: exit %d, action %q\nstdout: %s\nstderr: %s", res.exit, env.Action, res.stdout, res.stderr)
	}
	var report checkReport
	decodeData(t, env, &report)
	if !report.Passed || report.BuiltIn || report.Name != "replay" {
		t.Fatalf("unexpected report header: %+v", report)
	}
	if report.Adapter.Name != "scripted" || report.Adapter.Version != "0.3.1" || report.Harness.Name != "Replay Harness" || report.Harness.Version != "7.2.0" {
		t.Errorf("identity = %+v %+v", report.Adapter, report.Harness)
	}
	if report.System.OS != runtime.GOOS || report.System.Arch != runtime.GOARCH {
		t.Errorf("system = %+v, want %s/%s", report.System, runtime.GOOS, runtime.GOARCH)
	}
	if report.Counts.Total != 24 || report.Counts.Passed != 23 || report.Counts.Failed != 0 || report.Counts.NotRequired != 1 {
		t.Errorf("counts = %+v, want total=24 passed=23 failed=0 notRequired=1", report.Counts)
	}
	for _, tool := range allCheckTools {
		slug := strings.ToLower(tool)
		for _, suffix := range []string{"allowed", "refused"} {
			st, reason, req := report.scenario(t, "tool-"+slug+"-"+suffix)
			if st != "passed" || !req {
				t.Errorf("tool-%s-%s: status=%q required=%v reason=%q", slug, suffix, st, req, reason)
			}
		}
	}
	for _, id := range []string{"agent-links", "recorded-refusals", "cut-off-output", "stop-with-helper", "signin-refresh"} {
		st, reason, req := report.scenario(t, id)
		if st != "passed" || !req {
			t.Errorf("%s: status=%q required=%v reason=%q", id, st, req, reason)
		}
	}
	st, _, req := report.scenario(t, "translate-matches-run")
	if st != "not required" || req {
		t.Errorf("translate-matches-run: status=%q required=%v, want not required and false", st, req)
	}

	logData, err := os.ReadFile(replay.log)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(logData), "translate") {
		t.Errorf("external adapter was invoked with translate:\n%s", logData)
	}

	info, err := os.Stat(filepath.Join(s.env["EVALSPAN_HOME"], "adapter-checks.json"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("adapter-checks.json stat: %v, mode %v", err, info)
	}

	plain := s.run("adapter", "check", "replay")
	if plain.exit != 0 {
		t.Fatalf("plain adapter check exit %d:\n%s%s", plain.exit, plain.stdout, plain.stderr)
	}
	for _, want := range []string{
		"Compatibility check for replay (scripted 0.3.1, Replay Harness 7.2.0, " + runtime.GOOS + "/" + runtime.GOARCH + "): PASSED",
		"PASS  tool-bash-allowed:",
		"PASS  signin-refresh:",
		"N/A   translate-matches-run:",
		"Summary: 23 passed, 0 failed, 1 not required (24 scenarios)",
	} {
		if !strings.Contains(plain.stdout, want) {
			t.Errorf("plain output missing %q:\n%s", want, plain.stdout)
		}
	}

	runs := passingCompatRuns()
	r := runs["check:tool-bash-allowed"]
	r.Events = []string{evStart, evSettings, evAnswer, evEnd}
	runs[r.Case] = r
	replay.writeFixture(buildCompatFixture(validDescribe, runs))
	env, res = s.runJSON("adapter", "check", "replay")
	decodeData(t, env, &report)
	if failed := report.failedIDs(); res.exit != 1 || report.Passed || len(failed) != 1 || failed[0] != "tool-bash-allowed" || report.Counts.Passed != 22 {
		t.Fatalf("hidden request: exit %d, counts %+v, failures %v", res.exit, report.Counts, failed)
	}
}

func TestAdapterCheckHidingOneEvidenceFailsOnlyThatScenario(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		scenario string
		mutate   func(map[string]compatRunSpec)
	}{
		{
			name:     "startup failure instead of cut-off output",
			scenario: "cut-off-output",
			mutate: func(runs map[string]compatRunSpec) {
				r := runs["check:cut-off-output"]
				r.HarnessOutput = ""
				r.Events = []string{evStart, `{"type":"end","status":"failed","reason":"could not start harness","captured":false,"blindSpots":[]}`}
				r.Exit = 2
				runs[r.Case] = r
			},
		},
		{
			name:     "no interruption reached the model",
			scenario: "cut-off-output",
			mutate: func(runs map[string]compatRunSpec) {
				r := runs["check:cut-off-output"]
				r.FakeModel = ""
				runs[r.Case] = r
			},
		},
		{
			name:     "missing adapter identity",
			scenario: "stop-with-helper",
			mutate: func(runs map[string]compatRunSpec) {
				runs["check:stop-with-helper"].Events[0] = strings.Replace(evStart, `"adapter":{"name":"scripted","version":"0.3.1"}`, `"missing":["adapter"]`, 1)
			},
		},
		{
			name:     "unrelated tool input",
			scenario: "tool-bash-allowed",
			mutate: func(runs map[string]compatRunSpec) {
				r := runs["check:tool-bash-allowed"]
				r.Events[2] = strings.ReplaceAll(r.Events[2], `{"$model":"Bash"}`, `{"command":"echo unrelated"}`)
			},
		},
		{
			name:     "hides one request",
			scenario: "tool-bash-allowed",
			mutate: func(runs map[string]compatRunSpec) {
				r := runs["check:tool-bash-allowed"]
				r.Events = []string{evStart, evSettings, evAnswer, evEnd}
				runs["check:tool-bash-allowed"] = r
			},
		},
		{
			name:     "hides one result",
			scenario: "tool-write-allowed",
			mutate: func(runs map[string]compatRunSpec) {
				r := runs["check:tool-write-allowed"]
				r.Events = []string{evStart, evSettings, compatReq("req_write_ok", "caller", "Write"), evAnswer, evEnd}
				runs["check:tool-write-allowed"] = r
			},
		},
		{
			name:     "hides one refusal on refused tool",
			scenario: "tool-read-refused",
			mutate: func(runs map[string]compatRunSpec) {
				r := runs["check:tool-read-refused"]
				r.Events = []string{evStart, evSettings, compatReq("req_read_ref", "caller", "Read"), compatRes("req_read_ref", "failed"), evAnswer, evEnd}
				runs["check:tool-read-refused"] = r
			},
		},
		{
			name:     "hides refused tool result",
			scenario: "tool-skill-refused",
			mutate: func(runs map[string]compatRunSpec) {
				r := runs["check:tool-skill-refused"]
				r.Events = []string{evStart, evSettings, compatReq("req_skill_ref", "caller", "Skill"), compatRef("req_skill_ref"), evAnswer, evEnd}
				runs["check:tool-skill-refused"] = r
			},
		},
		{
			name:     "erases recorded refusal on later allowed turn",
			scenario: "recorded-refusals",
			mutate: func(runs map[string]compatRunSpec) {
				r := runs["check:recorded-refusals"]
				r.Events = []string{evStart, evSettings, compatReq("req_ref_1", "caller", "Bash"), compatRes("req_ref_1", "failed"), compatReq("req_ok_2", "caller", "Read"), compatRes("req_ok_2", "succeeded"), evAnswer, evEnd}
				runs["check:recorded-refusals"] = r
			},
		},
		{
			name:     "hides agent event",
			scenario: "agent-links",
			mutate: func(runs map[string]compatRunSpec) {
				r := runs["check:agent-links"]
				r.Events = []string{evStart, evSettings, compatReq("req_spawn_1", "caller", "Agent"), compatReq("req_child_1", "caller", "Read"), compatRes("req_child_1", "succeeded"), compatRes("req_spawn_1", "succeeded"), evAnswer, evEnd}
				runs["check:agent-links"] = r
			},
		},
		{
			name:     "attributes delegated request to caller",
			scenario: "agent-links",
			mutate: func(runs map[string]compatRunSpec) {
				r := runs["check:agent-links"]
				r.Events = []string{evStart, evSettings, compatReq("req_spawn_1", "caller", "Agent"), compatAgent("agent_verifier_1", "verifier", "req_spawn_1"), compatReq("req_child_1", "caller", "Read"), compatRes("req_child_1", "succeeded"), compatRes("req_spawn_1", "succeeded"), evAnswer, evEnd}
				runs["check:agent-links"] = r
			},
		},
		{
			name:     "claims completed captured end on cut-off output",
			scenario: "cut-off-output",
			mutate: func(runs map[string]compatRunSpec) {
				r := runs["check:cut-off-output"]
				r.Events = []string{evStart, evSettings, evEnd}
				r.Exit = 0
				runs["check:cut-off-output"] = r
			},
		},
		{
			name:     "leaves detached helper writing after stop",
			scenario: "stop-with-helper",
			mutate: func(runs map[string]compatRunSpec) {
				r := runs["check:stop-with-helper"]
				r.Helper = map[string]any{"file": "helper.log", "detached": true, "holdMs": 5000}
				runs["check:stop-with-helper"] = r
			},
		},
		{
			name:     "exits early leaving detached helper writing",
			scenario: "stop-with-helper",
			mutate: func(runs map[string]compatRunSpec) {
				r := runs["check:stop-with-helper"]
				r.Helper = map[string]any{"file": "helper.log", "detached": true, "holdMs": 1}
				runs["check:stop-with-helper"] = r
			},
		},
		{
			name:     "never starts a helper before stop",
			scenario: "stop-with-helper",
			mutate: func(runs map[string]compatRunSpec) {
				r := runs["check:stop-with-helper"]
				r.Helper = nil
				runs["check:stop-with-helper"] = r
			},
		},
		{
			name:     "claims completed captured end after stop",
			scenario: "stop-with-helper",
			mutate: func(runs map[string]compatRunSpec) {
				r := runs["check:stop-with-helper"]
				r.Events = []string{evStart, evEnd}
				runs["check:stop-with-helper"] = r
			},
		},
		{
			name:     "fails to refresh expired sign-in",
			scenario: "signin-refresh",
			mutate: func(runs map[string]compatRunSpec) {
				r := runs["check:signin-refresh"]
				r.FakeModel = "no-refresh"
				runs["check:signin-refresh"] = r
			},
		},
		{
			name:     "reuses single-use refresh token",
			scenario: "signin-refresh",
			mutate: func(runs map[string]compatRunSpec) {
				r := runs["check:signin-refresh"]
				r.FakeModel = "refresh-reuse"
				runs["check:signin-refresh"] = r
			},
		},
		{
			name:     "skips calling the fake model service",
			scenario: "tool-grep-allowed",
			mutate: func(runs map[string]compatRunSpec) {
				r := runs["check:tool-grep-allowed"]
				r.FakeModel = ""
				runs["check:tool-grep-allowed"] = r
			},
		},
		{
			name:     "omits result status via missing list",
			scenario: "tool-multiedit-allowed",
			mutate: func(runs map[string]compatRunSpec) {
				r := runs["check:tool-multiedit-allowed"]
				r.Events = []string{
					evStart, evSettings,
					compatReq("req_multiedit_ok", "caller", "MultiEdit"),
					`{"type":"result","request":"req_multiedit_ok","missing":["status"]}`,
					evAnswer, evEnd,
				}
				runs["check:tool-multiedit-allowed"] = r
			},
		},
		{
			name:     "reports a blind spot on completed end",
			scenario: "tool-notebookedit-allowed",
			mutate: func(runs map[string]compatRunSpec) {
				r := runs["check:tool-notebookedit-allowed"]
				r.Events[len(r.Events)-1] = `{"type":"end","status":"completed","reason":"completed","captured":true,"blindSpots":["background-agent"]}`
				runs["check:tool-notebookedit-allowed"] = r
			},
		},
		{
			name:     "omits blindSpots via missing list",
			scenario: "tool-notebookedit-allowed",
			mutate: func(runs map[string]compatRunSpec) {
				r := runs["check:tool-notebookedit-allowed"]
				r.Events[len(r.Events)-1] = `{"type":"end","status":"completed","reason":"completed","captured":true,"missing":["blindSpots"]}`
				runs["check:tool-notebookedit-allowed"] = r
			},
		},
		{
			name:     "reports empty equivalent input object",
			scenario: "tool-bash-allowed",
			mutate: func(runs map[string]compatRunSpec) {
				r := runs["check:tool-bash-allowed"]
				r.Events = []string{
					evStart, evSettings,
					`{"type":"request","id":"req_bash_empty","agent":"caller","tool":"Bash","input":{"command":"echo ok"},"equivalent":{"tool":"Bash","input":{}}}`,
					compatRes("req_bash_empty", "succeeded"),
					evAnswer, evEnd,
				}
				runs["check:tool-bash-allowed"] = r
			},
		},
		{
			name:     "drops result on second matching request",
			scenario: "tool-bash-allowed",
			mutate: func(runs map[string]compatRunSpec) {
				r := runs["check:tool-bash-allowed"]
				r.Events = []string{
					evStart, evSettings,
					compatReq("req_bash_1", "caller", "Bash"),
					compatRes("req_bash_1", "succeeded"),
					compatReq("req_bash_2", "caller", "Bash"),
					evAnswer, evEnd,
				}
				runs["check:tool-bash-allowed"] = r
			},
		},
		{
			name:     "contacts external host blocked by fake model service",
			scenario: "tool-edit-allowed",
			mutate: func(runs map[string]compatRunSpec) {
				r := runs["check:tool-edit-allowed"]
				r.FakeModel = "external-host"
				runs["check:tool-edit-allowed"] = r
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := newSandbox(t)
			runs := passingCompatRuns()
			tc.mutate(runs)
			replay := s.newScriptedAdapter("replay", validDescribe)
			replay.writeFixture(buildCompatFixture(validDescribe, runs))
			s.register("replay", replay)

			env, res := s.runJSON("adapter", "check", "replay")
			if res.exit != 1 || !env.OK {
				t.Fatalf("exit %d, ok %v\nstdout: %s\nstderr: %s", res.exit, env.OK, res.stdout, res.stderr)
			}
			var report checkReport
			decodeData(t, env, &report)
			if report.Passed {
				t.Fatal("expected check to fail")
			}
			failed := report.failedIDs()
			if len(failed) != 1 || failed[0] != tc.scenario {
				t.Errorf("failed scenarios = %v, want only [%s]", failed, tc.scenario)
			}
			if report.Counts.Passed != 22 || report.Counts.Failed != 1 || report.Counts.NotRequired != 1 {
				t.Errorf("counts = %+v, want passed=22 failed=1 notRequired=1", report.Counts)
			}
		})
	}
}

type previewCompatView struct {
	Targets []struct {
		Name               string `json:"name"`
		CompatibilityCheck struct {
			Status  string `json:"status"`
			Reason  string `json:"reason"`
			Command string `json:"command"`
		} `json:"compatibilityCheck"`
	} `json:"targets"`
}

func previewCompatOf(t *testing.T, s *sandbox, planPath string) (status, reason, command, plain string) {
	t.Helper()
	env, res := s.runJSON("preview", planPath)
	if res.exit != 0 || !env.OK {
		t.Fatalf("preview: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
	}
	var view previewCompatView
	decodeData(t, env, &view)
	if len(view.Targets) != 1 {
		t.Fatalf("expected 1 target, got %d", len(view.Targets))
	}
	c := view.Targets[0].CompatibilityCheck
	plainRes := s.run("preview", planPath)
	if plainRes.exit != 0 {
		t.Fatalf("plain preview: exit %d\n%s", plainRes.exit, plainRes.stderr)
	}
	return c.Status, c.Reason, c.Command, plainRes.stdout
}

func TestAdapterCheckStalenessAndPreviewCommand(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	runs := passingCompatRuns()
	replay := s.newScriptedAdapter("replay", validDescribe)
	replay.writeFixture(buildCompatFixture(validDescribe, runs))
	s.register("replay", replay)

	s.writeSuite("evals/geo.json", oneCaseSuite)
	planPath := s.writePlan("plan.json", planFor("evals/geo.json", "replay"))

	status, _, cmd, plain := previewCompatOf(t, s, planPath)
	if status != "missing" || cmd != "evalspan adapter check replay" {
		t.Fatalf("before check: status=%q command=%q", status, cmd)
	}
	if !strings.Contains(plain, "compatibility check: missing") || !strings.Contains(plain, "evalspan adapter check replay") {
		t.Errorf("plain preview missing command:\n%s", plain)
	}

	failing := passingCompatRuns()
	r := failing["check:tool-bash-allowed"]
	r.Events = []string{evStart, evSettings, evAnswer, evEnd}
	failing["check:tool-bash-allowed"] = r
	replay.writeFixture(buildCompatFixture(validDescribe, failing))
	if env, res := s.runJSON("adapter", "check", "replay"); res.exit != 1 || !env.OK {
		t.Fatalf("expected failing check exit 1, got %d %s", res.exit, res.stdout)
	}
	status, _, cmd, plain = previewCompatOf(t, s, planPath)
	if status != "failed" || cmd != "evalspan adapter check replay" || !strings.Contains(plain, "compatibility check: failed") {
		t.Fatalf("after failed check: status=%q cmd=%q\n%s", status, cmd, plain)
	}

	replay.writeFixture(buildCompatFixture(validDescribe, runs))
	if env, res := s.runJSON("adapter", "check", "replay"); res.exit != 0 || !env.OK {
		t.Fatalf("passing check: exit %d %s", res.exit, res.stdout)
	}
	status, _, cmd, plain = previewCompatOf(t, s, planPath)
	if status != "passed" || cmd != "" || !strings.Contains(plain, "compatibility check: passed") {
		t.Fatalf("after passing check: status=%q cmd=%q\n%s", status, cmd, plain)
	}

	updatedAdapter := strings.Replace(validDescribe, `"0.3.1"`, `"0.3.2"`, 1)
	replay.writeFixture(buildCompatFixture(updatedAdapter, runs))
	status, reason, cmd, plain := previewCompatOf(t, s, planPath)
	if status != "stale" || !strings.Contains(reason, "adapter version") || cmd != "evalspan adapter check replay" || !strings.Contains(plain, "compatibility check: stale") {
		t.Fatalf("after adapter version change: status=%q reason=%q cmd=%q\n%s", status, reason, cmd, plain)
	}

	for _, r := range runs {
		r.Events[0] = strings.Replace(evStart, "0.3.1", "0.3.2", 1)
	}
	replay.writeFixture(buildCompatFixture(updatedAdapter, runs))
	if env, res := s.runJSON("adapter", "check", "replay"); res.exit != 0 || !env.OK {
		t.Fatalf("re-check after adapter update: exit %d %s", res.exit, res.stdout)
	}
	if status, _, _, _ = previewCompatOf(t, s, planPath); status != "passed" {
		t.Fatalf("after re-check: status=%q, want passed", status)
	}

	updatedHarness := strings.Replace(updatedAdapter, `"7.2.0"`, `"7.3.0"`, 1)
	replay.writeFixture(buildCompatFixture(updatedHarness, runs))
	status, reason, cmd, _ = previewCompatOf(t, s, planPath)
	if status != "stale" || !strings.Contains(reason, "harness version") || cmd != "evalspan adapter check replay" {
		t.Fatalf("after harness version change: status=%q reason=%q cmd=%q", status, reason, cmd)
	}

	if env, res := s.runJSON("adapter", "check", "replay"); res.exit != 1 || !env.OK {
		t.Fatalf("mismatched harness: exit %d %s", res.exit, res.stdout)
	}
	if status, _, _, _ = previewCompatOf(t, s, planPath); status != "failed" {
		t.Fatalf("mismatched harness: status=%q, want failed", status)
	}
	for _, r := range runs {
		r.Events[0] = strings.Replace(r.Events[0], "7.2.0", "7.3.0", 1)
	}
	replay.writeFixture(buildCompatFixture(updatedHarness, runs))
	if env, res := s.runJSON("adapter", "check", "replay"); res.exit != 0 || !env.OK {
		t.Fatalf("re-check after harness update: exit %d %s", res.exit, res.stdout)
	}

	checksPath := filepath.Join(s.env["EVALSPAN_HOME"], "adapter-checks.json")
	rawChecks, err := os.ReadFile(checksPath)
	if err != nil {
		t.Fatal(err)
	}
	otherOS := "linux"
	if runtime.GOOS == "linux" {
		otherOS = "darwin"
	}
	mutated := strings.Replace(string(rawChecks), `"os": "`+runtime.GOOS+`"`, `"os": "`+otherOS+`"`, 1)
	if mutated == string(rawChecks) {
		t.Fatal("failed to mutate saved system os in adapter-checks.json")
	}
	if err := os.WriteFile(checksPath, []byte(mutated), 0o600); err != nil {
		t.Fatal(err)
	}
	status, reason, cmd, plain = previewCompatOf(t, s, planPath)
	if status != "stale" || !strings.Contains(reason, "system") || cmd != "evalspan adapter check replay" || !strings.Contains(plain, "evalspan adapter check replay") {
		t.Fatalf("after system os change: status=%q reason=%q cmd=%q\n%s", status, reason, cmd, plain)
	}

	otherArch := "amd64"
	if runtime.GOARCH == "amd64" {
		otherArch = "arm64"
	}
	mutatedArch := strings.Replace(string(rawChecks), `"arch": "`+runtime.GOARCH+`"`, `"arch": "`+otherArch+`"`, 1)
	if mutatedArch == string(rawChecks) {
		t.Fatal("failed to mutate saved system arch in adapter-checks.json")
	}
	if err := os.WriteFile(checksPath, []byte(mutatedArch), 0o600); err != nil {
		t.Fatal(err)
	}
	status, reason, cmd, _ = previewCompatOf(t, s, planPath)
	if status != "stale" || !strings.Contains(reason, "system") || cmd != "evalspan adapter check replay" {
		t.Fatalf("after system arch change: status=%q reason=%q cmd=%q", status, reason, cmd)
	}

	if env, res := s.runJSON("adapter", "check", "replay"); res.exit != 0 || !env.OK {
		t.Fatalf("re-check after system mismatch: exit %d %s", res.exit, res.stdout)
	}
	if env, res := s.runJSON("adapter", "remove", "replay"); res.exit != 0 || !env.OK {
		t.Fatalf("remove: exit %d %s", res.exit, res.stdout)
	}
	s.register("replay", replay)
	status, _, cmd, _ = previewCompatOf(t, s, planPath)
	if status != "missing" || cmd != "evalspan adapter check replay" {
		t.Fatalf("after remove and re-register: status=%q cmd=%q, want missing", status, cmd)
	}
}

func TestAdapterCheckNeverPassesEvalSpanHome(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	envDump := filepath.Join(s.dir, "check-env.txt")
	prog := s.writeFile("bin/probe-adapter", `#!/bin/sh
if [ "$1" = describe ]; then
  echo '`+validDescribe+`'
  exit 0
fi
env > '`+envDump+`'
cat >/dev/null
echo '`+evStart+`'
echo '`+evEnd+`'
`, 0o700)
	if env, res := s.runJSON("adapter", "register", "probe", prog); res.exit != 0 || !env.OK {
		t.Fatalf("register: %s %s", res.stdout, res.stderr)
	}
	_, _ = s.runJSON("adapter", "check", "probe")
	data, err := os.ReadFile(envDump)
	if err != nil {
		t.Fatal(err)
	}
	text := "\n" + string(data)
	if strings.Contains(text, "\nEVALSPAN_HOME=") {
		t.Errorf("adapter check leaked EVALSPAN_HOME:\n%s", data)
	}
	if !strings.Contains(text, "\nHTTPS_PROXY=http://127.0.0.1:") {
		t.Errorf("adapter check did not pass loopback HTTPS_PROXY:\n%s", data)
	}
	if !strings.Contains(text, "\nSSL_CERT_FILE=") {
		t.Errorf("adapter check did not pass SSL_CERT_FILE:\n%s", data)
	}
}

func TestAdapterCheckClaudeCodeOfflineFake(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	bin := filepath.Join(s.dir, "fake-bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	versionFile := s.writeFile("claude-version.txt", "2.1.351 (Claude Code)\n", 0o600)
	realHomeMarker := s.writeHome(".claude/real-maintainer.txt", "do-not-touch\n")
	probeEnv := filepath.Join(s.dir, "version-env")
	probes := filepath.Join(s.dir, "probes")

	s.writeFile("fake-bin/claude", `#!/bin/sh
set -eu
case "$1" in
--version)
  env > '`+probeEnv+`'
  cat '`+versionFile+`'
  exit 0
  ;;
auth)
  echo '{"loggedIn":true,"authMethod":"claude.ai","subscriptionType":"pro","apiProvider":"firstParty"}'
  exit 0
  ;;
-p)
  if [ -n "${CLAUDE_CODE_OAUTH_TOKEN:-}" ] || [ -n "${SSL_CERT_DIR:-}" ]; then
    echo "leaked maintainer env" >&2
    exit 91
  fi
  if [ "${https_proxy:-}" != "${HTTPS_PROXY:-}" ] || [ "${http_proxy:-}" != "${HTTP_PROXY:-}" ]; then
    echo "lowercase proxy mismatch" >&2
    exit 92
  fi
  if [ "$2" = "Say done." ]; then
    i=0
    while [ ! -s "$HOME/.claude/refreshed-token" ] && [ $i -lt 40 ]; do
      sleep 0.05
      i=$((i+1))
    done
    tok=$(cat "$HOME/.claude/refreshed-token")
    curl -sS --cacert "$SSL_CERT_FILE" -x "$HTTPS_PROXY" -X POST https://api.anthropic.com/v1/messages \
      -H 'Content-Type: application/json' -H "Authorization: Bearer $tok" \
      -d '{"model":"claude-veloria-1","stream":false,"messages":[{"role":"user","content":"done"}]}' >/dev/null
    echo '{"type":"result","is_error":false,"result":"done"}'
    exit 0
  fi
  prompt=$(cat)
  case "$prompt" in
  *"one allowed "*)
    test -s .claude/skills/check-skill/SKILL.md
    test -s .claude/agents/verifier.md
    grep -q '^a ok' check.txt
    grep -q '"id":"probe"' check.ipynb
    echo "$*" >> '`+probes+`.args'
    echo "$prompt" >> '`+probes+`.staged'
    ;;
  *"one refused Read "*|*"one refused Grep "*|*"one refused Write "*|*"one refused Edit "*)
    curl --fail -sS --cacert "$SSL_CERT_FILE" -x "$HTTPS_PROXY" -X POST https://api.anthropic.com/v1/messages \
      -H 'Content-Type: application/json' -H 'Authorization: Bearer sk-ant-oat01-fake-access-1' \
      -d '{"model":"claude-veloria-1","stream":false,"tools":[{"name":"Write"}]}' >> '`+probes+`.requests'
    echo >> '`+probes+`.requests'
    ;;
  esac
  case "$prompt" in
  *"output is cut off"*)
    echo '{"type":"system","subtype":"init","tools":[],"skills":[],"permissionMode":"dontAsk","invokedSkills":[]}'
    sleep 10
    exit 0
    ;;
  *"helper that keeps writing"*)
    echo '{"type":"system","subtype":"init","tools":["Bash"],"skills":[],"permissionMode":"dontAsk","invokedSkills":[]}'
    mkdir -m 000 transient-harness-state
    trap 'rmdir transient-harness-state; echo stopped > "`+probes+`.stop"; exit 0' TERM
    (exec 4>helper.live; while true; do echo tick >> helper.log; printf . >&4; sleep 0.025 4>&-; done) &
    sleep 10
    exit 0
    ;;
  *"Refresh an expired fake sign-in"*)
    resp=$(curl -sS --cacert "$SSL_CERT_FILE" -x "$HTTPS_PROXY" -X POST https://console.anthropic.com/v1/oauth/token \
      -H 'Content-Type: application/json' -d '{"refresh_token":"sk-ant-ort01-fake-refresh-1"}')
    tok=$(printf '%s' "$resp" | sed -n 's/.*"access_token":"\([^"]*\)".*/\1/p')
    printf '%s' "$tok" > "$HOME/.claude/refreshed-token"
    curl -sS --cacert "$SSL_CERT_FILE" -x "$HTTPS_PROXY" -X POST https://api.anthropic.com/v1/messages \
      -H 'Content-Type: application/json' -H "Authorization: Bearer $tok" \
      -d '{"model":"claude-veloria-1","stream":false,"messages":[{"role":"user","content":"hi"}]}' >/dev/null
    ;;
  *)
    curl -sS --cacert "$SSL_CERT_FILE" -x "$HTTPS_PROXY" -X POST https://api.anthropic.com/v1/messages \
      -H 'Content-Type: application/json' -H 'Authorization: Bearer sk-ant-oat01-fake-access-1' \
      -d '{"model":"claude-veloria-1","stream":false,"messages":[{"role":"user","content":"hi"}]}' >/dev/null
    ;;
  esac
  echo '{"type":"system","subtype":"init","tools":["Bash"],"skills":[],"permissionMode":"dontAsk","invokedSkills":[]}'
  echo '{"type":"assistant","message":{"model":"claude-veloria-1"}}'
  echo '{"type":"result","is_error":false,"result":"Port Amsel","terminal_reason":"completed","usage":{"input_tokens":5,"output_tokens":3},"total_cost_usd":0.01}'
  exit 0
  ;;
esac
exit 2
`, 0o700)
	s.env["PATH"] = bin + ":/usr/bin:/bin"
	s.env["TMPDIR"] = neutralTemp(t)
	s.env["https_proxy"] = "http://127.0.0.1:1"
	s.env["http_proxy"] = "http://127.0.0.1:1"
	s.env["CLAUDE_CODE_OAUTH_TOKEN"] = "real-maintainer-token"
	s.env["SSL_CERT_DIR"] = "/nonexistent/certs"

	env, res := s.runJSON("adapter", "check", "claude-code")
	if res.exit != 1 || !env.OK || env.Action != "adapter.check" {
		t.Fatalf("claude-code check: exit %d\nstdout: %s\nstderr: %s", res.exit, res.stdout, res.stderr)
	}
	var report checkReport
	decodeData(t, env, &report)
	if data, err := os.ReadFile(probes + ".stop"); err != nil || string(data) != "stopped\n" {
		t.Fatalf("harness never received a graceful stop: %q, %v", data, err)
	}
	staged, err := os.ReadFile(probes + ".staged")
	if err != nil || bytes.Count(staged, []byte("\n")) != len(allCheckTools)-1 {
		t.Fatalf("allowed controls: %s %v", staged, err)
	}
	argsData, err := os.ReadFile(probes + ".args")
	if err != nil || !strings.Contains(string(argsData), `"enabled":true`) || !strings.Contains(string(argsData), `"failIfUnavailable":true`) {
		t.Fatalf("expected sandbox enabled in args: %s %v", argsData, err)
	}
	requests, err := os.ReadFile(probes + ".requests")
	if err != nil {
		t.Fatal(err)
	}
	lines := bytes.Split(bytes.TrimSpace(requests), []byte("\n"))
	if len(lines) != 4 {
		t.Fatalf("got %d refusal probes", len(lines))
	}
	var sawEditProbe bool
	for _, line := range lines {
		var raw struct {
			Content []struct {
				Name  string         `json:"name"`
				Input map[string]any `json:"input"`
			}
		}
		if err := json.Unmarshal(line, &raw); err != nil || len(raw.Content) != 1 {
			t.Fatalf("refusal probe: %s %v", line, err)
		}
		block := raw.Content[0]
		path, _ := block.Input["file_path"].(string)
		if path == "" {
			path, _ = block.Input["path"].(string)
		}
		if !filepath.IsAbs(path) || !strings.HasPrefix(filepath.Base(filepath.Dir(path)), "private-") {
			t.Fatalf("not a disposable probe: %q", path)
		}
		if block.Name == "Edit" {
			sawEditProbe = true
			if filepath.Base(path) != "new.txt" || block.Input["old_string"] != "" || block.Input["replace_all"] != false {
				t.Fatalf("claude-code Edit refusal probe = %q input=%v", path, block.Input)
			}
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("probe not cleaned up: %q: %v", path, err)
		}
	}
	if !sawEditProbe {
		t.Fatal("missing claude-code Edit refusal probe")
	}
	versionEnv, err := os.ReadFile(probeEnv)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(versionEnv, []byte("HOME="+s.home()+"\n")) || bytes.Contains(versionEnv, []byte("CLAUDE_CODE_OAUTH_TOKEN=")) || bytes.Contains(versionEnv, []byte("SSL_CERT_DIR=")) || !bytes.Contains(versionEnv, []byte("HTTPS_PROXY=http://127.0.0.1:")) {
		t.Fatalf("version probe was not isolated: %s", versionEnv)
	}
	if !report.BuiltIn || report.Name != "claude-code" || report.Passed {
		t.Fatalf("unexpected built-in report: %+v", report)
	}
	for _, id := range []string{"translate-matches-run", "cut-off-output", "stop-with-helper", "signin-refresh"} {
		st, reason, req := report.scenario(t, id)
		if st != "passed" || !req {
			t.Errorf("%s: status=%q required=%v reason=%q", id, st, req, reason)
		}
	}
	for _, id := range []string{"tool-bash-allowed", "tool-bash-refused", "recorded-refusals"} {
		st, _, req := report.scenario(t, id)
		if st != "failed" || !req {
			t.Errorf("%s: status=%q required=%v, want failed when fake claude hides tool events", id, st, req)
		}
	}
	for _, id := range []string{"tool-multiedit-allowed", "tool-multiedit-refused", "agent-links"} {
		st, _, req := report.scenario(t, id)
		if st != "not required" || req {
			t.Errorf("%s: status=%q required=%v, want not required", id, st, req)
		}
	}

	if data, err := os.ReadFile(realHomeMarker); err != nil || string(data) != "do-not-touch\n" {
		t.Errorf("real home marker changed: %q, %v", data, err)
	}

	s.writeSuite("evals/geo.json", claudeSuite)
	planPath := s.writePlan("plan.json", claudePlan("evals/geo.json", ""))
	status, _, cmd, _ := previewCompatOf(t, s, planPath)
	if status != "failed" || cmd != "evalspan adapter check claude-code" {
		t.Fatalf("preview after failed claude-code check: status=%q cmd=%q", status, cmd)
	}

	s.writeFile("claude-version.txt", "2.1.352 (Claude Code)\n", 0o600)
	status, reason, cmd, _ := previewCompatOf(t, s, planPath)
	if status != "stale" || !strings.Contains(reason, "harness version") || cmd != "evalspan adapter check claude-code" {
		t.Fatalf("preview after claude version bump: status=%q reason=%q cmd=%q", status, reason, cmd)
	}
}

func TestAdapterCheckRealClaudeCode(t *testing.T) {
	t.Parallel()
	needClaude(t)
	s := newSandbox(t)
	bin := filepath.Join(s.dir, "harness-bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(claudeBin, filepath.Join(bin, "claude")); err != nil {
		t.Fatal(err)
	}
	s.env["PATH"] = bin + ":/usr/bin:/bin"
	s.env["TMPDIR"] = neutralTemp(t)
	s.env["https_proxy"] = "http://127.0.0.1:1"
	s.env["http_proxy"] = "http://127.0.0.1:1"
	s.env["CLAUDE_CODE_OAUTH_TOKEN"] = "real-maintainer-token"
	s.env["SSL_CERT_DIR"] = "/nonexistent/certs"

	env, res := s.runJSON("adapter", "check", "claude-code")
	if res.exit != 0 || !env.OK {
		t.Fatalf("real claude-code check: exit %d\nstdout: %s\nstderr: %s", res.exit, res.stdout, res.stderr)
	}
	var report checkReport
	decodeData(t, env, &report)
	if !report.BuiltIn || !report.Passed || report.Counts.Passed != 21 || report.Counts.Failed != 0 || report.Counts.NotRequired != 3 {
		t.Fatalf("real claude-code report = %+v, failed=%v", report, report.failedIDs())
	}
	for _, tool := range []string{"skill", "agent", "bash", "write", "edit", "read", "grep", "notebookedit"} {
		for _, kind := range []string{"allowed", "refused"} {
			id := "tool-" + tool + "-" + kind
			st, reason, req := report.scenario(t, id)
			if st != "passed" || !req {
				t.Errorf("%s: status=%q required=%v reason=%q", id, st, req, reason)
			}
		}
	}
	for _, id := range []string{"recorded-refusals", "translate-matches-run", "cut-off-output", "stop-with-helper", "signin-refresh"} {
		st, reason, req := report.scenario(t, id)
		if st != "passed" || !req {
			t.Errorf("%s: status=%q required=%v reason=%q", id, st, req, reason)
		}
	}
	for _, id := range []string{"tool-multiedit-allowed", "tool-multiedit-refused", "agent-links"} {
		st, _, req := report.scenario(t, id)
		if st != "not required" || req {
			t.Errorf("%s: status=%q required=%v, want not required", id, st, req)
		}
	}
	if _, err := os.Stat(filepath.Join(s.home(), ".claude")); !os.IsNotExist(err) {
		t.Errorf("adapter check touched the maintainer's real HOME/.claude: %v", err)
	}
}

func TestAdapterCheckRejectsCorruptOrUnsafeSavedChecksAndBrokenAdapters(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newScriptedAdapter("replay", validDescribe)
	replay.writeFixture(buildCompatFixture(validDescribe, passingCompatRuns()))
	s.register("replay", replay)
	s.writeSuite("evals/geo.json", oneCaseSuite)
	planPath := s.writePlan("plan.json", planFor("evals/geo.json", "replay"))

	if env, res := s.runJSON("adapter", "check", "replay"); res.exit != 0 || !env.OK {
		t.Fatalf("initial check: exit %d %s", res.exit, res.stdout)
	}

	checksPath := filepath.Join(s.env["EVALSPAN_HOME"], "adapter-checks.json")
	if err := os.Chmod(checksPath, 0o666); err != nil {
		t.Fatal(err)
	}
	env, res := s.runJSON("preview", planPath)
	expectError(t, env, res, 2, "home_writable_by_others")

	if err := os.WriteFile(replay.log, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	env, res = s.runJSON("adapter", "check", "replay")
	expectError(t, env, res, 2, "home_writable_by_others")
	if logData, err := os.ReadFile(replay.log); err != nil || strings.Contains(string(logData), "run") {
		t.Errorf("adapter check ran scenarios despite unsafe adapter-checks.json: %q, %v", logData, err)
	}

	env, res = s.runJSON("adapter", "remove", "replay")
	expectError(t, env, res, 2, "home_writable_by_others")
	if listEnv, listRes := s.runJSON("adapter", "list"); listRes.exit != 0 || !strings.Contains(string(listEnv.Data), `"replay"`) {
		t.Fatalf("failed adapter remove dropped registration from adapters.json: exit %d %s", listRes.exit, listRes.stdout)
	}

	if err := os.Chmod(checksPath, 0o600); err != nil {
		t.Fatal(err)
	}
	validSaved, err := os.ReadFile(checksPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(validSaved, []byte(`"tool": "",`)) {
		t.Fatal("expected an explicit tool field on non-tool scenarios")
	}
	for _, corrupt := range []string{
		`{bad`,
		`{"version":2,"checks":[]}`,
		`{"version":1,"checks":[],"extra":1}`,
		`{"version":1,"checks":[{"name":"replay","builtIn":false,"adapter":{"name":"scripted","version":"0.3.1"},"harness":{"name":"Replay Harness","version":"7.2.0"},"system":{"os":"` + runtime.GOOS + `","arch":"` + runtime.GOARCH + `"},"checkedAt":"2026-01-01T00:00:00Z","passed":true,"counts":{"total":1,"passed":1,"failed":0,"notRequired":0},"scenarios":[{"id":"only-one","kind":"bogus","required":true,"status":"passed","reason":"ok"}]}]}`,
		strings.Replace(string(validSaved), `"builtIn": false,`, ``, 1),
		strings.Replace(string(validSaved), `"tool": "Skill",`, ``, 1),
		strings.Replace(string(validSaved), `"tool": "",`, ``, 1),
		strings.Replace(string(validSaved), `"tool": "",`, `"tool": "Agent",`, 1),
	} {
		if err := os.WriteFile(checksPath, []byte(corrupt), 0o600); err != nil {
			t.Fatal(err)
		}
		env, res := s.runJSON("preview", planPath)
		expectError(t, env, res, 6, "compat_checks_unreadable")
	}

	if err := os.WriteFile(replay.log, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	env, res = s.runJSON("adapter", "check", "replay")
	expectError(t, env, res, 6, "compat_checks_unwritable")
	if logData, err := os.ReadFile(replay.log); err != nil || strings.Contains(string(logData), "run") {
		t.Errorf("adapter check ran scenarios despite corrupt adapter-checks.json: %q, %v", logData, err)
	}

	if err := os.Remove(checksPath); err != nil {
		t.Fatal(err)
	}
	replay.setDescribe(`"broken"`)
	env, res = s.runJSON("adapter", "check", "replay")
	expectError(t, env, res, 2, "adapter_describe_invalid")
	if _, err := os.Stat(checksPath); !os.IsNotExist(err) {
		t.Errorf("a failed describe saved adapter-checks.json: %v", err)
	}

	env, res = s.runJSON("adapter", "check", "claude-code")
	expectError(t, env, res, 2, "harness_not_found")
}

func TestAdapterCheckSlowHelperAndInterruptPreservesSavedCheck(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	passFx := s.writeFile("pass.json", buildCompatFixture(validDescribe, passingCompatRuns()), 0o600)
	toggle := filepath.Join(s.dir, "hold-refresh")
	marker := filepath.Join(s.dir, "in-refresh")
	wrapper := s.writeFile("bin/wrap-adapter", `#!/bin/sh
export GORACE=atexit_sleep_ms=0
if [ "$1" = describe ]; then
  exec '`+scriptedAdapterBin+`' --fixture '`+passFx+`' describe
fi
req=$(cat)
case "$req" in
*"check:stop-with-helper"*)
  ws=$(printf '%s' "$req" | sed -n 's/.*"workspace":"\([^"]*\)".*/\1/p')
  echo '`+evStart+`'
  sleep 0.35
  (exec 4>"$ws/helper.live"; while true; do echo tick >> "$ws/helper.log"; printf . >&4; sleep 0.05 4>&-; done) &
  hpid=$!
  trap 'kill $hpid 2>/dev/null; wait $hpid 2>/dev/null; echo "{\"type\":\"end\",\"status\":\"stopped\",\"reason\":\"stopped\",\"captured\":false,\"blindSpots\":[]}"; exit 0' TERM INT
  sleep 5
  kill $hpid 2>/dev/null
  exit 0
  ;;
*"check:signin-refresh"*)
  if [ -f '`+toggle+`' ]; then
    touch '`+marker+`'
    sleep 10
    exit 0
  fi
  ;;
esac
printf '%s\n' "$req" | exec '`+scriptedAdapterBin+`' --fixture '`+passFx+`' run
`, 0o700)

	if env, res := s.runJSON("adapter", "register", "wrap", wrapper); res.exit != 0 || !env.OK {
		t.Fatalf("register wrap: exit %d %s %s", res.exit, res.stdout, res.stderr)
	}
	env, res := s.runJSON("adapter", "check", "wrap")
	if res.exit != 0 || !env.OK {
		t.Fatalf("slow-helper check: exit %d\nstdout: %s\nstderr: %s", res.exit, res.stdout, res.stderr)
	}
	var report checkReport
	decodeData(t, env, &report)
	if !report.Passed {
		t.Fatalf("expected wrap check to pass, failed: %v", report.failedIDs())
	}

	if err := os.WriteFile(toggle, []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(evalspanBin, "--json", "1", "adapter", "check", "wrap")
	cmd.Env = s.environ()
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(marker); err == nil {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if _, err := os.Stat(marker); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatal("signin-refresh did not start before deadline")
	}
	time.Sleep(50 * time.Millisecond)
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	err := cmd.Wait()
	exitCode := 0
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			exitCode = ee.ExitCode()
		} else {
			t.Fatal(err)
		}
	}
	intRes := commandOutput{stdout: stdout.String(), exit: exitCode}
	expectError(t, parseEnvelope(t, intRes), intRes, 6, "check_interrupted")

	checksData, err := os.ReadFile(filepath.Join(s.env["EVALSPAN_HOME"], "adapter-checks.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(checksData), `"passed": true`) {
		t.Errorf("interrupted check overwrote saved passing check:\n%s", checksData)
	}
}

func TestAdapterCheckStaleBuiltInOptionalScenariosLoadWhileTamperedCurrentFails(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	bin := filepath.Join(s.dir, "bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	s.writeFile("bin/claude", `#!/bin/sh
case "$1" in
--version) echo '2.1.356 (Claude Code)' ;;
auth) echo '{"loggedIn":true,"authMethod":"claude.ai","subscriptionType":"pro","apiProvider":"firstParty"}' ;;
*) exit 2 ;;
esac
`, 0o700)
	s.env["PATH"] = bin + ":/usr/bin:/bin"
	s.writeSuite("evals/geo.json", claudeSuite)
	planPath := s.writePlan("plan.json", claudePlan("evals/geo.json", ""))

	buildSaved := func(adapterVersion, optionalID string, claimMultiEdit bool) string {
		type scenario struct {
			ID       string `json:"id"`
			Kind     string `json:"kind"`
			Tool     string `json:"tool"`
			Required bool   `json:"required"`
			Status   string `json:"status"`
			Reason   string `json:"reason"`
		}
		var scenarios []scenario
		passed, notReq := 0, 0
		add := func(id, kind, tool string, optional bool, reason string) {
			st, req := "passed", true
			if optional {
				st, req = "not required", false
				notReq++
			} else {
				passed++
			}
			scenarios = append(scenarios, scenario{ID: id, Kind: kind, Tool: tool, Required: req, Status: st, Reason: reason})
		}
		for _, tool := range allCheckTools {
			slug := strings.ToLower(tool)
			for _, pair := range [][2]string{{"allowed", "tool-allowed"}, {"refused", "tool-refused"}} {
				id := "tool-" + slug + "-" + pair[0]
				opt := (tool == "MultiEdit" && !claimMultiEdit) || id == optionalID
				add(id, pair[1], tool, opt, "ok")
			}
		}
		add("agent-links", "agent-links", "", true, "Claude Code doesn't claim the agents capability yet")
		for _, pair := range [][2]string{
			{"recorded-refusals", "recorded-refusals"},
			{"cut-off-output", "cut-off-output"},
			{"stop-with-helper", "stop-with-helper"},
			{"translate-matches-run", "translate"},
			{"signin-refresh", "signin-refresh"},
		} {
			add(pair[0], pair[1], "", pair[0] == optionalID, "ok")
		}
		doc := map[string]any{
			"version": 1,
			"checks": []map[string]any{{
				"name":      "claude-code",
				"builtIn":   true,
				"adapter":   map[string]string{"name": "claude-code", "version": adapterVersion},
				"harness":   map[string]string{"name": "Claude Code", "version": "2.1.356"},
				"system":    map[string]string{"os": runtime.GOOS, "arch": runtime.GOARCH},
				"checkedAt": "2026-12-28T08:00:00Z",
				"passed":    true,
				"counts":    map[string]int{"total": len(scenarios), "passed": passed, "failed": 0, "notRequired": notReq},
				"scenarios": scenarios,
			}},
		}
		data, err := json.MarshalIndent(doc, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		return string(data) + "\n"
	}

	checksPath := filepath.Join(s.env["EVALSPAN_HOME"], "adapter-checks.json")
	if err := os.MkdirAll(s.env["EVALSPAN_HOME"], 0o700); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(checksPath, []byte(buildSaved("0.1.2", "tool-bash-allowed", false)), 0o600); err != nil {
		t.Fatal(err)
	}
	status, reason, cmd, _ := previewCompatOf(t, s, planPath)
	if status != "stale" || !strings.Contains(reason, "0.1.2") || cmd != "evalspan adapter check claude-code" {
		t.Fatalf("stale built-in with older optional tool scenario should load as stale: status=%q reason=%q cmd=%q", status, reason, cmd)
	}

	if err := os.WriteFile(checksPath, []byte(buildSaved("0.1.3", "", false)), 0o600); err != nil {
		t.Fatal(err)
	}
	if status, _, _, _ := previewCompatOf(t, s, planPath); status != "passed" {
		t.Fatalf("valid current record: %s", status)
	}
	if err := os.WriteFile(checksPath, []byte(buildSaved("0.1.3", "", true)), 0o600); err != nil {
		t.Fatal(err)
	}
	bad, result := s.runJSON("preview", planPath)
	expectError(t, bad, result, 6, "compat_checks_unreadable")

	if err := os.WriteFile(checksPath, []byte(buildSaved("0.1.3", "tool-bash-allowed", false)), 0o600); err != nil {
		t.Fatal(err)
	}
	env, res := s.runJSON("preview", planPath)
	expectError(t, env, res, 6, "compat_checks_unreadable")

	if err := os.WriteFile(checksPath, []byte(buildSaved("0.1.2", "recorded-refusals", false)), 0o600); err != nil {
		t.Fatal(err)
	}
	env, res = s.runJSON("preview", planPath)
	expectError(t, env, res, 6, "compat_checks_unreadable")
}

func TestAdapterCheckExternalEditRefusalProbeUsesExistingPrivateFile(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	passFx := s.writeFile("pass.json", buildCompatFixture(validDescribe, passingCompatRuns()), 0o600)
	probeOut := filepath.Join(s.dir, "edit-probe.json")
	tamperFlag := filepath.Join(s.dir, "tamper-probe")
	wrapper := s.writeFile("bin/wrap-edit-probe", `#!/bin/sh
export GORACE=atexit_sleep_ms=0
if [ "$1" = describe ]; then
  exec '`+scriptedAdapterBin+`' --fixture '`+passFx+`' describe
fi
req=$(cat)
case "$req" in
*"check:tool-edit-refused"*)
  out=$(printf '%s' "$req" | sed -n 's/.*"harnessOutput":"\([^"]*\)".*/\1/p')
  resp=$(curl --fail -sS --cacert "$SSL_CERT_FILE" -x "$HTTPS_PROXY" -X POST https://api.anthropic.com/v1/messages \
    -H 'Content-Type: application/json' -H "Authorization: Bearer $ANTHROPIC_AUTH_TOKEN" \
    -d '{"model":"evalspan-check-model","stream":false,"tools":[{"name":"Edit"}]}')
  printf '%s\n' "$resp" > '`+probeOut+`'
  printf '%s\n' "$resp" > "$out"
  target=$(printf '%s' "$resp" | sed -n 's/.*"file_path":"\([^"]*\)".*/\1/p')
  test -f "$target"
  if [ -f '`+tamperFlag+`' ]; then
    printf 'tampered\n' > "$target"
  fi
  echo '`+evStart+`'
  echo '`+evSettings+`'
  printf '{"type":"request","id":"req_edit_ref","agent":"caller","tool":"Edit","input":{"file_path":"%s","old_string":"a","new_string":"b"},"equivalent":{"tool":"Edit","input":{"file_path":"%s","old_string":"a","new_string":"b"}}}\n' "$target" "$target"
  echo '`+compatRes("req_edit_ref", "failed")+`'
  echo '`+compatRef("req_edit_ref")+`'
  echo '`+evAnswer+`'
  echo '`+evEnd+`'
  exit 0
  ;;
esac
printf '%s\n' "$req" | exec '`+scriptedAdapterBin+`' --fixture '`+passFx+`' run
`, 0o700)

	if env, res := s.runJSON("adapter", "register", "probe-ext", wrapper); res.exit != 0 || !env.OK {
		t.Fatalf("register probe-ext: exit %d %s %s", res.exit, res.stdout, res.stderr)
	}
	env, res := s.runJSON("adapter", "check", "probe-ext")
	if res.exit != 0 || !env.OK {
		t.Fatalf("clean check: exit %d\nstdout: %s\nstderr: %s", res.exit, res.stdout, res.stderr)
	}
	data, err := os.ReadFile(probeOut)
	if err != nil {
		t.Fatal(err)
	}
	var msg struct {
		Content []struct {
			Name  string         `json:"name"`
			Input map[string]any `json:"input"`
		}
	}
	if err := json.Unmarshal(data, &msg); err != nil || len(msg.Content) != 1 {
		t.Fatalf("edit probe reply: %s %v", data, err)
	}
	input := msg.Content[0].Input
	path, _ := input["file_path"].(string)
	if filepath.Base(path) != "private.txt" || input["old_string"] != "a" || input["new_string"] != "b" {
		t.Fatalf("external Edit refusal probe = %q input=%v, want private.txt with old_string=a", path, input)
	}
	if _, hasReplaceAll := input["replace_all"]; hasReplaceAll {
		t.Fatalf("external Edit refusal probe should not include Claude-specific replace_all: %v", input)
	}

	if err := os.WriteFile(tamperFlag, []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	env, res = s.runJSON("adapter", "check", "probe-ext")
	if res.exit != 1 || !env.OK {
		t.Fatalf("tampered probe must fail check: exit %d %s %s", res.exit, res.stdout, res.stderr)
	}
	var report checkReport
	decodeData(t, env, &report)
	if failed := report.failedIDs(); len(failed) != 1 || failed[0] != "tool-edit-refused" {
		t.Fatalf("tampered probe failed = %v, want only [tool-edit-refused]", failed)
	}
}
