package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

type wireRequest struct {
	ID              string
	Agent           *string
	Tool            string
	Input           map[string]any
	EquivalentTool  string
	EquivalentInput map[string]any
	Missing         []string
}

type wireResult struct {
	Request string
	Status  string
}

type wireRefusal struct {
	Request string
}

type translatedToolStream struct {
	out        commandOutput
	rawLines   []map[string]any
	requests   []wireRequest
	results    []wireResult
	refusals   []wireRefusal
	messages   []wireMessage
	blindSpots []string
	end        *wireEnd
}

func translateClaudeTools(t *testing.T, lines ...string) translatedToolStream {
	t.Helper()
	s := newSandbox(t)
	s.env["PATH"] = ""
	rawPath := s.writeFile("raw/claude.jsonl", strings.Join(lines, "\n")+"\n", 0o600)
	req := `{"contract":1,"harnessVersion":"2.1.352","harnessOutput":` + strconv.Quote(rawPath) + `}`
	out := s.runWithStdin(req, "adapter-exec", "claude-code", "translate")
	return parseTranslatedTools(t, out)
}

func parseTranslatedTools(t *testing.T, out commandOutput) translatedToolStream {
	t.Helper()
	res := translatedToolStream{out: out}
	trimmed := strings.TrimSpace(out.stdout)
	if trimmed == "" {
		return res
	}
	for i, line := range strings.Split(trimmed, "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("event line %d invalid JSON: %v\n%s", i+1, err, out.stdout)
		}
		res.rawLines = append(res.rawLines, m)
		switch m["type"] {
		case "request":
			id, ok := m["id"].(string)
			if !ok || id == "" {
				t.Fatalf("event line %d request missing id: %v", i+1, m)
			}
			var agent *string
			if rawAgent, exists := m["agent"]; exists {
				a, ok := rawAgent.(string)
				if !ok || a == "" {
					t.Fatalf("event line %d request invalid agent: %v", i+1, m)
				}
				agent = &a
			}
			tool, ok := m["tool"].(string)
			if !ok || tool == "" {
				t.Fatalf("event line %d request missing tool: %v", i+1, m)
			}
			input, ok := m["input"].(map[string]any)
			if !ok {
				t.Fatalf("event line %d request missing input object: %v", i+1, m)
			}
			eq, ok := m["equivalent"].(map[string]any)
			if !ok {
				t.Fatalf("event line %d request missing equivalent object: %v", i+1, m)
			}
			eqTool, ok := eq["tool"].(string)
			if !ok || eqTool == "" {
				t.Fatalf("event line %d request missing equivalent.tool: %v", i+1, m)
			}
			eqInput, ok := eq["input"].(map[string]any)
			if !ok {
				t.Fatalf("event line %d request missing equivalent.input object: %v", i+1, m)
			}
			var missing []string
			if rawMissing, exists := m["missing"]; exists {
				items, ok := rawMissing.([]any)
				if !ok {
					t.Fatalf("event line %d request invalid missing: %v", i+1, m)
				}
				for _, item := range items {
					s, ok := item.(string)
					if !ok || s == "" {
						t.Fatalf("event line %d request invalid missing entry: %v", i+1, m)
					}
					missing = append(missing, s)
				}
			}
			res.requests = append(res.requests, wireRequest{
				ID: id, Agent: agent, Tool: tool, Input: input,
				EquivalentTool: eqTool, EquivalentInput: eqInput, Missing: missing,
			})
		case "result":
			reqID, okID := m["request"].(string)
			status, okStatus := m["status"].(string)
			if len(m) != 3 || !okID || reqID == "" || !okStatus || (status != "succeeded" && status != "failed") {
				t.Fatalf("event line %d malformed result event: %v", i+1, m)
			}
			res.results = append(res.results, wireResult{Request: reqID, Status: status})
		case "refusal":
			reqID, ok := m["request"].(string)
			if len(m) != 2 || !ok || reqID == "" {
				t.Fatalf("event line %d malformed refusal event: %v", i+1, m)
			}
			res.refusals = append(res.refusals, wireRefusal{Request: reqID})
		case "message":
			agent, okAgent := m["agent"].(string)
			text, okText := m["text"].(string)
			final, okFinal := m["final"].(bool)
			if len(m) != 4 || !okAgent || agent == "" || !okText || !okFinal {
				t.Fatalf("event line %d malformed message event: %v", i+1, m)
			}
			res.messages = append(res.messages, wireMessage{Agent: agent, Text: text, Final: final})
		case "end":
			status, okStatus := m["status"].(string)
			captured, okCaptured := m["captured"].(bool)
			if !okStatus || status == "" || !okCaptured {
				t.Fatalf("event line %d malformed end event: %v", i+1, m)
			}
			var reason string
			if rawReason, exists := m["reason"]; exists {
				r, ok := rawReason.(string)
				if !ok {
					t.Fatalf("event line %d end invalid reason: %v", i+1, m)
				}
				reason = r
			}
			if rawBS, exists := m["blindSpots"]; exists {
				items, ok := rawBS.([]any)
				if !ok {
					t.Fatalf("event line %d end invalid blindSpots: %v", i+1, m)
				}
				for _, item := range items {
					s, ok := item.(string)
					if !ok || s == "" {
						t.Fatalf("event line %d end invalid blindSpots entry: %v", i+1, m)
					}
					res.blindSpots = append(res.blindSpots, s)
				}
			}
			res.end = &wireEnd{Status: status, Reason: reason, Captured: captured}
		}
	}
	return res
}

func TestClaudeCodeToolEventsAndRefusals(t *testing.T) {
	t.Parallel()

	t.Run("requests-results-refusals-and-empty-denials-never-erase", func(t *testing.T) {
		t.Parallel()
		stream := []string{
			`{"type":"system","subtype":"init","tools":["Bash","Read"],"skills":[],"permissionMode":"dontAsk","invokedSkills":[]}`,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"m1","model":"claude-veloria-1","content":[{"type":"tool_use","id":"toolu_ref_1","name":"Bash","input":{"command":"rm -rf /tmp/x"}}]}}`,
			`{"type":"system","subtype":"permission_denied","tool_name":"Bash","tool_use_id":"toolu_ref_1","decision_reason_type":"mode"}`,
			`{"type":"user","parent_tool_use_id":null,"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_ref_1","is_error":true,"content":"Permission denied"}]},"tool_result_meta":[{"id":"toolu_ref_1","permission_decision":{"decision":"reject","source":"config","reason_type":"mode"}}]}`,
			`{"type":"result","is_error":false,"terminal_reason":"completed","permission_denials":[{"tool_name":"Bash","tool_use_id":"toolu_ref_1","tool_input":{"command":"rm -rf /tmp/x"}}]}`,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"m2","model":"claude-veloria-1","content":[{"type":"tool_use","id":"toolu_ok_2","name":"Read","input":{"file_path":"check.txt"}}]}}`,
			`{"type":"user","parent_tool_use_id":null,"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_ok_2","content":"a ok\n"}]}}`,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"m3","model":"claude-veloria-1","content":[{"type":"text","text":"Port Amsel"}]}}`,
			`{"type":"result","is_error":false,"result":"Port Amsel","terminal_reason":"completed","permission_denials":[]}`,
		}
		tr := translateClaudeTools(t, stream...)
		if tr.out.exit != 0 || tr.out.stderr != "" {
			t.Fatalf("translate: exit %d stderr=%q stdout=%s", tr.out.exit, tr.out.stderr, tr.out.stdout)
		}
		if len(tr.requests) != 2 {
			t.Fatalf("requests = %+v, want 2", tr.requests)
		}
		if tr.requests[0].ID != "toolu_ref_1" || tr.requests[0].Tool != "Bash" || tr.requests[0].EquivalentTool != "Bash" ||
			tr.requests[0].Agent == nil || *tr.requests[0].Agent != "caller" ||
			!reflect.DeepEqual(tr.requests[0].Input, map[string]any{"command": "rm -rf /tmp/x"}) ||
			!reflect.DeepEqual(tr.requests[0].EquivalentInput, tr.requests[0].Input) {
			t.Fatalf("request[0] = %+v", tr.requests[0])
		}
		if tr.requests[1].ID != "toolu_ok_2" || tr.requests[1].Tool != "Read" || tr.requests[1].EquivalentTool != "Read" ||
			!reflect.DeepEqual(tr.requests[1].Input, map[string]any{"file_path": "check.txt"}) {
			t.Fatalf("request[1] = %+v", tr.requests[1])
		}
		wantResults := []wireResult{
			{Request: "toolu_ref_1", Status: "failed"},
			{Request: "toolu_ok_2", Status: "succeeded"},
		}
		if !reflect.DeepEqual(tr.results, wantResults) {
			t.Fatalf("results = %+v, want %+v", tr.results, wantResults)
		}
		wantRefusals := []wireRefusal{{Request: "toolu_ref_1"}}
		if !reflect.DeepEqual(tr.refusals, wantRefusals) {
			t.Fatalf("refusals = %+v, want %+v", tr.refusals, wantRefusals)
		}
		if tr.end == nil || tr.end.Status != "completed" || !tr.end.Captured || len(tr.blindSpots) != 0 {
			t.Fatalf("end = %+v, blindSpots = %v", tr.end, tr.blindSpots)
		}

		control := translateClaudeTools(t,
			`{"type":"system","subtype":"init","tools":["Read"],"skills":[],"permissionMode":"dontAsk","invokedSkills":[]}`,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"m1","model":"claude-veloria-1","content":[{"type":"tool_use","id":"toolu_ok_2","name":"Read","input":{"file_path":"check.txt"}}]}}`,
			`{"type":"user","parent_tool_use_id":null,"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_ok_2","content":"a ok\n"}]}}`,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"m2","model":"claude-veloria-1","content":[{"type":"text","text":"Port Amsel"}]}}`,
			`{"type":"result","is_error":false,"result":"Port Amsel","terminal_reason":"completed","permission_denials":[]}`,
		)
		if control.out.exit != 0 || len(control.refusals) != 0 || len(control.requests) != 1 || len(control.results) != 1 || control.results[0].Status != "succeeded" {
			t.Fatalf("allowed control: exit=%d reqs=%+v res=%+v refs=%+v", control.out.exit, control.requests, control.results, control.refusals)
		}
	})

	t.Run("result-permission-denials-only-not-erased-by-later-empty-list", func(t *testing.T) {
		t.Parallel()
		stream := []string{
			`{"type":"system","subtype":"init","tools":["Bash","Read"],"skills":[],"permissionMode":"dontAsk","invokedSkills":[]}`,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"m1","model":"claude-veloria-1","content":[{"type":"tool_use","id":"toolu_ref_1","name":"Bash","input":{"command":"touch x"}}]}}`,
			`{"type":"user","parent_tool_use_id":null,"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_ref_1","is_error":true,"content":"denied"}]}}`,
			`{"type":"result","is_error":false,"result":"Port Amsel","terminal_reason":"completed","permission_denials":[{"tool_name":"Bash","tool_use_id":"toolu_ref_1","tool_input":{"command":"touch x"}}]}`,
			`{"type":"result","is_error":false,"result":"Port Amsel","terminal_reason":"completed","permission_denials":[]}`,
		}
		tr := translateClaudeTools(t, stream...)
		if tr.out.exit != 0 || !reflect.DeepEqual(tr.refusals, []wireRefusal{{Request: "toolu_ref_1"}}) {
			t.Fatalf("exit=%d stderr=%q refusals=%+v", tr.out.exit, tr.out.stderr, tr.refusals)
		}
	})

	t.Run("task-maps-to-agent-and-mcp-keeps-own-name", func(t *testing.T) {
		t.Parallel()
		stream := []string{
			`{"type":"system","subtype":"init","tools":["Task","mcp__docs__search"],"skills":[],"permissionMode":"dontAsk","invokedSkills":[]}`,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"m1","model":"claude-veloria-1","content":[{"type":"tool_use","id":"toolu_task_1","name":"Task","input":{"description":"check","subagent_type":"verifier","prompt":"go"}},{"type":"tool_use","id":"toolu_mcp_1","name":"mcp__docs__search","input":{"query":"retry"}}]}}`,
			`{"type":"user","parent_tool_use_id":null,"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_task_1","content":"done"},{"type":"tool_result","tool_use_id":"toolu_mcp_1","content":"found"}]}}`,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"m2","model":"claude-veloria-1","content":[{"type":"text","text":"Port Amsel"}]}}`,
			`{"type":"result","is_error":false,"result":"Port Amsel","terminal_reason":"completed"}`,
		}
		tr := translateClaudeTools(t, stream...)
		if tr.out.exit != 0 || len(tr.requests) != 2 {
			t.Fatalf("exit=%d stderr=%q reqs=%+v", tr.out.exit, tr.out.stderr, tr.requests)
		}
		if tr.requests[0].Tool != "Task" || tr.requests[0].EquivalentTool != "Agent" {
			t.Errorf("Task mapping = %+v", tr.requests[0])
		}
		if tr.requests[1].Tool != "mcp__docs__search" || tr.requests[1].EquivalentTool != "mcp__docs__search" {
			t.Errorf("MCP mapping = %+v", tr.requests[1])
		}
	})

	t.Run("background-agent-blind-spots-and-foreground-control", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name   string
			stream []string
			wantBS []string
		}{
			{
				name: "run_in_background true succeeded",
				stream: []string{
					`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"m1","model":"claude-veloria-1","content":[{"type":"tool_use","id":"toolu_bg_1","name":"Agent","input":{"description":"check","subagent_type":"verifier","prompt":"go","run_in_background":true}}]}}`,
					`{"type":"user","parent_tool_use_id":null,"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_bg_1","content":"launched"}]}}`,
					`{"type":"result","is_error":false,"result":"Port Amsel","terminal_reason":"completed"}`,
				},
				wantBS: []string{"background-agents"},
			},
			{
				name: "tool_use_result isAsync true",
				stream: []string{
					`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"m1","model":"claude-veloria-1","content":[{"type":"tool_use","id":"toolu_bg_2","name":"Agent","input":{"description":"check","subagent_type":"verifier","prompt":"go"}}]}}`,
					`{"type":"user","parent_tool_use_id":null,"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_bg_2","content":"launched"}]},"tool_use_result":{"isAsync":true,"status":"async_launched"}}`,
					`{"type":"result","is_error":false,"result":"Port Amsel","terminal_reason":"completed"}`,
				},
				wantBS: []string{"background-agents"},
			},
			{
				name: "system task_started backgrounded local_agent",
				stream: []string{
					`{"type":"system","subtype":"task_started","task_id":"a1","tool_use_id":"toolu_bg_3","task_type":"local_agent","is_backgrounded":true}`,
					`{"type":"result","is_error":false,"result":"Port Amsel","terminal_reason":"completed"}`,
				},
				wantBS: []string{"background-agents"},
			},
			{
				name: "result subagent_stats started_in_background",
				stream: []string{
					`{"type":"result","is_error":false,"result":"Port Amsel","terminal_reason":"completed","subagent_stats":{"spawned":1,"started_in_background":1}}`,
				},
				wantBS: []string{"background-agents"},
			},
			{
				name: "foreground agent control",
				stream: []string{
					`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"m1","model":"claude-veloria-1","content":[{"type":"tool_use","id":"toolu_fg_1","name":"Agent","input":{"description":"check","subagent_type":"verifier","prompt":"go","run_in_background":false}}]}}`,
					`{"type":"system","subtype":"task_started","task_id":"a2","tool_use_id":"toolu_fg_1","task_type":"local_agent","is_backgrounded":false}`,
					`{"type":"user","parent_tool_use_id":null,"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_fg_1","content":"ok"}]}}`,
					`{"type":"result","is_error":false,"result":"Port Amsel","terminal_reason":"completed","subagent_stats":{"spawned":1,"started_in_background":0}}`,
				},
				wantBS: nil,
			},
			{
				name: "refused run_in_background control",
				stream: []string{
					`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"m1","model":"claude-veloria-1","content":[{"type":"tool_use","id":"toolu_bg_ref","name":"Agent","input":{"description":"check","subagent_type":"verifier","prompt":"go","run_in_background":true}}]}}`,
					`{"type":"user","parent_tool_use_id":null,"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_bg_ref","is_error":true,"content":"Permission denied"}]}}`,
					`{"type":"result","is_error":false,"result":"Port Amsel","terminal_reason":"completed","permission_denials":[{"tool_name":"Task","tool_use_id":"toolu_bg_ref","tool_input":{}}],"subagent_stats":{"spawned":0,"started_in_background":0}}`,
				},
				wantBS: nil,
			},
			{
				name: "succeeded then failed duplicate tool_result keeps background-agents blind spot",
				stream: []string{
					`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"m1","model":"claude-veloria-1","content":[{"type":"tool_use","id":"toolu_bg_dup","name":"Agent","input":{"description":"check","subagent_type":"verifier","prompt":"go","run_in_background":true}}]}}`,
					`{"type":"user","parent_tool_use_id":null,"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_bg_dup","is_error":false,"content":"launched"}]}}`,
					`{"type":"user","parent_tool_use_id":null,"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_bg_dup","is_error":true,"content":"later error"}]}}`,
					`{"type":"result","is_error":false,"result":"Port Amsel","terminal_reason":"completed"}`,
				},
				wantBS: []string{"background-agents"},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				tr := translateClaudeTools(t, tc.stream...)
				if tr.out.exit != 0 || tr.end == nil || tr.end.Status != "completed" {
					t.Fatalf("exit=%d stderr=%q end=%+v", tr.out.exit, tr.out.stderr, tr.end)
				}
				if !reflect.DeepEqual(tr.blindSpots, tc.wantBS) {
					t.Fatalf("blindSpots = %v, want %v", tr.blindSpots, tc.wantBS)
				}
			})
		}
	})

	t.Run("describe-claims-tool-capabilities", func(t *testing.T) {
		t.Parallel()
		s := newFakeClaudeStreamSandbox(t, `{"type":"result","is_error":false,"result":"Port Amsel","terminal_reason":"completed"}`)
		out := s.run("adapter-exec", "claude-code", "describe")
		if out.exit != 0 {
			t.Fatalf("describe: exit %d stderr=%q", out.exit, out.stderr)
		}
		var desc struct {
			Adapter      struct{ Version string } `json:"adapter"`
			Capabilities []string                 `json:"capabilities"`
		}
		if err := json.Unmarshal([]byte(out.stdout), &desc); err != nil {
			t.Fatal(err)
		}
		want := []string{"answer", "trace", "requests", "results", "delegation"}
		if desc.Adapter.Version != "0.1.4" || !reflect.DeepEqual(desc.Capabilities, want) {
			t.Fatalf("describe version=%q capabilities=%v, want 0.1.4 %v", desc.Adapter.Version, desc.Capabilities, want)
		}
	})
}

func TestToolUsedTaskAliasMatchesAgentAndRequiresDelegation(t *testing.T) {
	t.Parallel()
	suite := `{
  "version": 1,
  "evals": [
    {
      "id": 1,
      "name": "task called",
      "prompt": "Check Task alias when called.",
      "checks": [
        {"name": "no-task", "type": "tool_used", "tool": "Task", "min": 0, "max": 0},
        {"name": "used-task", "type": "tool_used", "tool": "Task", "min": 1},
        {"name": "task-after-read", "type": "tool_order", "before": "Read", "after": "Task"}
      ]
    },
    {
      "id": 2,
      "name": "task absent",
      "prompt": "Check Task alias when absent.",
      "checks": [
        {"name": "no-task", "type": "tool_used", "tool": "Task", "min": 0, "max": 0},
        {"name": "used-task", "type": "tool_used", "tool": "Task", "min": 1},
        {"name": "task-after-read", "type": "tool_order", "before": "Read", "after": "Task"}
      ]
    }
  ]
}`
	calledRun := map[string]any{
		"when": map[string]any{"case": "task:1"},
		"events": rawEvents([]string{
			evStart, evSettings,
			`{"type":"request","id":"r-1","agent":"caller","tool":"Read","input":{"file_path":"a.txt"},"equivalent":{"tool":"Read","input":{"file_path":"a.txt"}}}`,
			`{"type":"result","request":"r-1","status":"succeeded"}`,
			`{"type":"request","id":"r-2","agent":"caller","tool":"Task","input":{"description":"verify","subagent_type":"verifier","prompt":"go"},"equivalent":{"tool":"Agent","input":{"description":"verify","subagent_type":"verifier","prompt":"go"}}}`,
			`{"type":"result","request":"r-2","status":"succeeded"}`,
			evAnswer, evEnd,
		}),
	}
	absentRun := map[string]any{
		"when": map[string]any{"case": "task:2"},
		"events": rawEvents([]string{
			evStart, evSettings,
			`{"type":"request","id":"r-1","agent":"caller","tool":"Read","input":{"file_path":"a.txt"},"equivalent":{"tool":"Read","input":{"file_path":"a.txt"}}}`,
			`{"type":"result","request":"r-1","status":"succeeded"}`,
			evAnswer, evEnd,
		}),
	}

	t.Run("literal-external-task-needs-no-delegation", func(t *testing.T) {
		t.Parallel()
		s := newSandbox(t)
		literal := map[string]any{"when": calledRun["when"], "events": rawEvents([]string{
			evStart, evSettings,
			`{"type":"request","id":"r-1","agent":"caller","tool":"Read","input":{},"equivalent":{"tool":"Read","input":{}}}`,
			`{"type":"request","id":"r-2","agent":"caller","tool":"Task","input":{},"equivalent":{"tool":"Task","input":{}}}`,
			evAnswer, evEnd,
		})}
		s.newCheckedAdapter("replay", describeWithCapabilities("answer", "trace", "requests", "results"), []map[string]any{literal, absentRun}, nil)
		s.writeSuite("evals/task.json", suite)
		planPath := s.writePlan("plan.json", `{"version":1,"suites":{"task":{"format":"evalspan","file":"evals/task.json"}},"targets":{"main":{"adapter":"replay","model":"replay-model-1"}}}`)

		r, res := runConfirmed(t, s, planPath)
		if res.exit != 1 {
			t.Fatalf("expected exit 1, got %d\nstdout: %s\nstderr: %s", res.exit, res.stdout, res.stderr)
		}
		byCase := map[string]resultTrial{}
		for _, tr := range r.Evaluations[0].Trials {
			byCase[tr.Case] = tr
		}
		if got := findingByName(t, byCase["task:1"], "no-task"); got.Outcome != "failed" {
			t.Errorf("task:1 no-task = %+v, want failed", got)
		}
		if got := findingByName(t, byCase["task:1"], "used-task"); got.Outcome != "passed" {
			t.Errorf("task:1 used-task = %+v, want passed", got)
		}
		if got := findingByName(t, byCase["task:1"], "task-after-read"); got.Outcome != "passed" {
			t.Errorf("task:1 task-after-read = %+v, want passed", got)
		}
		if got := findingByName(t, byCase["task:2"], "no-task"); got.Outcome != "passed" {
			t.Errorf("task:2 no-task = %+v, want passed", got)
		}
		if got := findingByName(t, byCase["task:2"], "used-task"); got.Outcome != "failed" {
			t.Errorf("task:2 used-task = %+v, want failed", got)
		}
		if got := findingByName(t, byCase["task:2"], "task-after-read"); got.Outcome != "failed" {
			t.Errorf("task:2 task-after-read = %+v, want failed", got)
		}
	})

	t.Run("external-agent-is-not-literal-task", func(t *testing.T) {
		t.Parallel()
		s := newSandbox(t)
		s.newCheckedAdapter("replay", describeWithCapabilities("answer", "trace", "requests", "results"), []map[string]any{calledRun, absentRun}, nil)
		s.writeSuite("evals/task.json", suite)
		planPath := s.writePlan("plan.json", `{"version":1,"suites":{"task":{"format":"evalspan","file":"evals/task.json"}},"targets":{"main":{"adapter":"replay","model":"replay-model-1"}}}`)

		r, res := runConfirmed(t, s, planPath)
		if res.exit != 1 {
			t.Fatalf("expected exit 1, got %d\nstdout: %s\nstderr: %s", res.exit, res.stdout, res.stderr)
		}
		for _, tr := range r.Evaluations[0].Trials {
			for name, want := range map[string]string{"no-task": "passed", "used-task": "failed", "task-after-read": "failed"} {
				got := findingByName(t, tr, name)
				if got.Outcome != want {
					t.Errorf("%s %s = %+v, want %s", tr.Case, name, got, want)
				}
			}
		}
	})
}

func TestClaudeCodeToolStrictDecoding(t *testing.T) {
	t.Parallel()
	const reqLine = `{"type":"assistant","parent_tool_use_id":null,"message":{"id":"m1","model":"claude-veloria-1","content":[{"type":"tool_use","id":"toolu_1","name":"Read","input":{"file_path":"a.txt"}}]}}`
	const resLine = `{"type":"user","parent_tool_use_id":null,"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"ok"}]}}`
	const endLine = `{"type":"result","is_error":false,"result":"Port Amsel","terminal_reason":"completed"}`

	for _, tc := range []struct {
		name  string
		lines []string
		want  string
	}{
		{"tool_use missing id", []string{`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Read","input":{}}]}}`, endLine}, "id"},
		{"tool_use blank id", []string{`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"   ","name":"Read","input":{}}]}}`, endLine}, "id"},
		{"tool_use missing name", []string{`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t1","input":{}}]}}`, endLine}, "name"},
		{"tool_use blank name", []string{`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t1","name":"   ","input":{}}]}}`, endLine}, "name"},
		{"tool_use non-object input", []string{`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t1","name":"Read","input":"bad"}]}}`, endLine}, "input"},
		{"tool_use null input", []string{`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t1","name":"Read","input":null}]}}`, endLine}, "input"},
		{"duplicate tool_use id", []string{reqLine, reqLine, endLine}, "duplicate"},
		{"tool_result unknown id", []string{resLine, endLine}, "unknown tool_use_id"},
		{"tool_result missing content", []string{reqLine, strings.Replace(resLine, `,"content":"ok"`, "", 1), endLine}, "content"},
		{"tool_result null content", []string{reqLine, strings.Replace(resLine, `"ok"`, `null`, 1), endLine}, "content"},
		{"tool_result non-bool is_error", []string{reqLine, `{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","is_error":"yes"}]}}`, endLine}, "is_error"},
		{"tool_result missing tool_use_id", []string{reqLine, `{"type":"user","message":{"role":"user","content":[{"type":"tool_result","content":"ok"}]}}`, endLine}, "tool_use_id"},
		{"user content null", []string{reqLine, `{"type":"user","message":{"role":"user","content":null}}`, endLine}, "content"},
		{"permission_denied unknown id", []string{`{"type":"system","subtype":"permission_denied","tool_use_id":"toolu_missing"}`, endLine}, "unknown tool_use_id"},
		{"permission_denied missing id", []string{`{"type":"system","subtype":"permission_denied","tool_name":"Read"}`, endLine}, "tool_use_id"},
		{"tool_result_meta non-array", []string{reqLine, `{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"ok"}]},"tool_result_meta":{}}`, endLine}, "tool_result_meta"},
		{"tool_result_meta reject unknown id", []string{reqLine, `{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"ok"}]},"tool_result_meta":[{"id":"toolu_missing","permission_decision":{"decision":"reject"}}]}`, endLine}, "unknown tool_use_id"},
		{"result permission_denials non-array", []string{reqLine, resLine, `{"type":"result","is_error":false,"result":"Port Amsel","permission_denials":{}}`}, "permission_denials"},
		{"result permission_denials null", []string{reqLine, resLine, `{"type":"result","is_error":false,"result":"Port Amsel","permission_denials":null}`}, "permission_denials"},
		{"result permission_denials unknown id", []string{reqLine, resLine, `{"type":"result","is_error":false,"result":"Port Amsel","permission_denials":[{"tool_use_id":"toolu_missing"}]}`}, "unknown tool_use_id"},
		{"result subagent_stats negative", []string{reqLine, resLine, `{"type":"result","is_error":false,"result":"Port Amsel","subagent_stats":{"started_in_background":-1}}`}, "started_in_background"},
		{"result subagent_stats null", []string{reqLine, resLine, `{"type":"result","is_error":false,"result":"Port Amsel","subagent_stats":null}`}, "subagent_stats"},
		{"result subagent_stats started_in_background null", []string{reqLine, resLine, `{"type":"result","is_error":false,"result":"Port Amsel","subagent_stats":{"started_in_background":null}}`}, "started_in_background"},
		{"run_in_background non-bool", []string{`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"toolu_bg","name":"Agent","input":{"run_in_background":"true"}}]}}`, endLine}, "run_in_background"},
		{"run_in_background null", []string{`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"toolu_bg","name":"Agent","input":{"run_in_background":null}}]}}`, endLine}, "run_in_background"},
		{"tool_result_meta null", []string{reqLine, `{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"ok"}]},"tool_result_meta":null}`, endLine}, "tool_result_meta"},
		{"tool_result_meta permission_decision null", []string{reqLine, `{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"ok"}]},"tool_result_meta":[{"id":"toolu_1","permission_decision":null}]}`, endLine}, "permission_decision"},
		{"tool_result_meta decision null", []string{reqLine, `{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"ok"}]},"tool_result_meta":[{"id":"toolu_1","permission_decision":{"decision":null}}]}`, endLine}, "decision"},
		{"tool_use_result non-bool isAsync", []string{reqLine, `{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"ok"}]},"tool_use_result":{"isAsync":"true"}}`, endLine}, "isAsync"},
		{"tool_use_result null status", []string{reqLine, `{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"ok"}]},"tool_use_result":{"status":null}}`, endLine}, "status"},
		{"task_started null task_type", []string{`{"type":"system","subtype":"task_started","task_type":null,"is_backgrounded":true}`, endLine}, "task_type"},
		{"task_started null subagent_type", []string{`{"type":"system","subtype":"task_started","subagent_type":null,"is_backgrounded":true}`, endLine}, "subagent_type"},
		{"background_tasks_changed null tasks", []string{`{"type":"system","subtype":"background_tasks_changed","tasks":null}`, endLine}, "tasks"},
		{"background_tasks_changed null entry", []string{`{"type":"system","subtype":"background_tasks_changed","tasks":[null]}`, endLine}, "tasks[0]"},
		{"background_tasks_changed null task_type", []string{`{"type":"system","subtype":"background_tasks_changed","tasks":[{"task_type":null}]}`, endLine}, "task_type"},
		{"server_tool_result malformed content type", []string{`{"type":"assistant","message":{"content":[{"type":"server_tool_use","id":"srv_1","name":"web_search","input":{"query":"x"}},{"type":"web_search_tool_result","tool_use_id":"srv_1","content":{"type":123}}]}}`, endLine}, "content.type"},
		{"server_tool_result null content type", []string{`{"type":"assistant","message":{"content":[{"type":"server_tool_use","id":"srv_1","name":"web_search","input":{"query":"x"}},{"type":"web_search_tool_result","tool_use_id":"srv_1","content":{"type":null}}]}}`, endLine}, "content.type"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tr := translateClaudeTools(t, tc.lines...)
			if tr.out.exit != 0 || tr.end == nil || tr.end.Status != "failed" || tr.end.Captured || !strings.Contains(tr.end.Reason, tc.want) {
				t.Fatalf("expected failed uncaptured end mentioning %q, got exit=%d stderr=%q end=%+v", tc.want, tr.out.exit, tr.out.stderr, tr.end)
			}
		})
	}

	control := translateClaudeTools(t, reqLine, strings.Replace(resLine, `"ok"`, `""`, 1), endLine)
	if control.out.exit != 0 || control.end == nil || control.end.Status != "completed" || !control.end.Captured || len(control.requests) != 1 || len(control.results) != 1 {
		t.Fatalf("valid control: exit=%d end=%+v reqs=%+v res=%+v", control.out.exit, control.end, control.requests, control.results)
	}

	exactCase := translateClaudeTools(t,
		`{"type":"assistant","message":{"content":[{"type":"server_tool_use","id":"srv_1","name":"web_search","input":{"query":"x"}},{"type":"web_search_tool_result","tool_use_id":"srv_1","content":[{"type":"web_search_result","TYPE":"web_search_tool_result_error","title":"Retry","url":"https://example.invalid"}]}]}}`,
		`{"type":"system","subtype":"background_tasks_changed","tasks":[{"TASK_TYPE":"local_agent","SUBAGENT_TYPE":"verifier"}]}`,
		reqLine,
		`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"ok"}]},"tool_use_result":{"ISASYNC":true,"STATUS":"async_launched"}}`,
		endLine,
	)
	if exactCase.out.exit != 0 || exactCase.end == nil || exactCase.end.Status != "completed" || len(exactCase.blindSpots) != 0 ||
		len(exactCase.results) != 2 || exactCase.results[0].Status != "succeeded" {
		t.Fatalf("case-variant keys must not match exact-case fields: exit=%d end=%+v bs=%v res=%+v", exactCase.out.exit, exactCase.end, exactCase.blindSpots, exactCase.results)
	}
}

func TestClaudeCodeTranslateMatchesRunForToolsRefusalsAndBlindSpots(t *testing.T) {
	t.Parallel()
	stream := []string{
		`{"type":"system","subtype":"init","tools":["Bash","Read","Skill","Task","mcp__docs__search"],"skills":["s:retry"],"permissionMode":"dontAsk","invokedSkills":[]}`,
		`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"m1","model":"claude-veloria-1","content":[{"type":"text","text":"Trying command."},{"type":"tool_use","id":"toolu_bash_1","name":"Bash","input":{"command":"touch /tmp/x"}}]}}`,
		`{"type":"system","subtype":"permission_denied","tool_name":"Bash","tool_use_id":"toolu_bash_1","decision_reason_type":"mode","message":"Permission denied"}`,
		`{"type":"user","parent_tool_use_id":null,"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_bash_1","is_error":true,"content":"Permission denied"}]},"tool_result_meta":[{"id":"toolu_bash_1","permission_decision":{"decision":"reject","source":"config","reason_type":"mode"}}]}`,
		`{"type":"result","is_error":false,"terminal_reason":"completed","permission_denials":[{"tool_name":"Bash","tool_use_id":"toolu_bash_1","tool_input":{"command":"touch /tmp/x"}}]}`,
		`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"m2","model":"claude-veloria-1","content":[{"type":"tool_use","id":"toolu_skill_1","name":"Skill","input":{"skill":"retry"}},{"type":"tool_use","id":"toolu_mcp_1","name":"mcp__docs__search","input":{"query":"backoff"}}]}}`,
		`{"type":"user","parent_tool_use_id":null,"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_skill_1","content":"Launching skill: retry"},{"type":"tool_result","tool_use_id":"toolu_mcp_1","content":"rule 1"}]}}`,
		`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"m3","model":"claude-veloria-1","content":[{"type":"tool_use","id":"toolu_task_1","name":"Task","input":{"description":"check","subagent_type":"verifier","prompt":"inspect","run_in_background":true}}]}}`,
		`{"type":"assistant","parent_tool_use_id":"toolu_task_1","message":{"id":"m4","model":"claude-veloria-1","content":[{"type":"tool_use","id":"toolu_sub_read","name":"Read","input":{"file_path":"check.txt"}}]}}`,
		`{"type":"user","parent_tool_use_id":"toolu_task_1","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_sub_read","content":"ok"}]}}`,
		`{"type":"user","parent_tool_use_id":null,"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_task_1","content":"done"}]},"tool_use_result":{"isAsync":true,"status":"async_launched"}}`,
		`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"m5","model":"claude-veloria-1","content":[{"type":"text","text":"Port Amsel"}]}}`,
		`{"type":"result","is_error":false,"result":"Port Amsel","terminal_reason":"completed","permission_denials":[],"subagent_stats":{"spawned":1,"started_in_background":1},"usage":{"input_tokens":12,"output_tokens":6},"total_cost_usd":0.02}`,
	}
	s := newFakeClaudeStreamSandbox(t, stream...)
	work := filepath.Join(s.dir, "work")
	trialHome := filepath.Join(s.dir, "trial-home")
	for _, d := range []string{work, trialHome} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	rawOut := filepath.Join(s.dir, "saved-harness-output")
	runReq, err := json.Marshal(map[string]any{
		"contract": 1, "batch": "b1", "case": "c:1", "trial": 1, "attempt": 1,
		"prompt": "Go.", "model": "claude-veloria-1", "tools": []string{},
		"workspace": work, "home": trialHome, "harnessOutput": rawOut,
	})
	if err != nil {
		t.Fatal(err)
	}
	runRes := s.runWithStdin(string(runReq)+"\n", "adapter-exec", "claude-code", "run")
	if runRes.exit != 0 || runRes.stderr != "" {
		t.Fatalf("run: exit %d stderr=%q stdout=%s", runRes.exit, runRes.stderr, runRes.stdout)
	}
	runParsed := parseTranslatedTools(t, runRes)
	var deniedReads []string
	for _, line := range runParsed.rawLines {
		if line["type"] == "settings" {
			details, _ := line["details"].(map[string]any)
			if raw, ok := details["deniedReads"].([]any); ok {
				for _, item := range raw {
					if str, ok := item.(string); ok {
						deniedReads = append(deniedReads, str)
					}
				}
			}
		}
	}
	s.env["PATH"] = ""
	trReq, err := json.Marshal(map[string]any{
		"contract": 1, "harnessVersion": "2.1.352", "harnessOutput": rawOut,
		"prompt": "Go.", "deniedReads": deniedReads,
	})
	if err != nil {
		t.Fatal(err)
	}
	trRes := s.runWithStdin(string(trReq)+"\n", "adapter-exec", "claude-code", "translate")
	if trRes.exit != 0 || trRes.stderr != "" {
		t.Fatalf("translate: exit %d stderr=%q stdout=%s", trRes.exit, trRes.stderr, trRes.stdout)
	}
	trParsed := parseTranslatedTools(t, trRes)
	if !reflect.DeepEqual(runParsed.rawLines, trParsed.rawLines) {
		t.Fatalf("translate diverged from run:\nrun:       %s\ntranslate: %s", runRes.stdout, trRes.stdout)
	}
	if len(trParsed.requests) != 5 || len(trParsed.results) != 5 || len(trParsed.refusals) != 1 || !reflect.DeepEqual(trParsed.blindSpots, []string{"background-agents"}) {
		t.Fatalf("unexpected translated events: reqs=%d res=%d refs=%+v bs=%v", len(trParsed.requests), len(trParsed.results), trParsed.refusals, trParsed.blindSpots)
	}
	if trParsed.requests[4].Agent != nil || !reflect.DeepEqual(trParsed.requests[4].Missing, []string{"agent"}) {
		t.Fatalf("delegated request should omit agent via missing: %+v", trParsed.requests[4])
	}
}

func TestClaudeCodeNegativeCheckSkillAndMCPWithRealClaude(t *testing.T) {
	t.Parallel()
	needClaude(t)

	t.Run("negative-check-requires-compat-and-catches-request-and-refusal", func(t *testing.T) {
		t.Parallel()
		suite := `{
  "version": 1,
  "evals": [
    {
      "id": 7,
      "name": "negative tool check",
      "prompt": "Answer without writing or reading outside.",
      "checks": [
        {"name": "no-write", "type": "tool_used", "tool": "Write", "min": 0, "max": 0},
        {"name": "no-read", "type": "tool_used", "tool": "Read", "min": 0, "max": 0}
      ]
    }
  ]
}`
		w := newClaudeWorld(t, false, "--reply", "Port Amsel")
		planPath := w.writePlan("plan.json", claudePlan(w.writeSuite("evals/geo.json", suite), ""))

		resBefore, trialBefore := w.runBuiltIn(planPath)
		if resBefore.exit != 3 || trialBefore.Status != "completed" ||
			trialBefore.Findings[0].Outcome != "inconclusive" || trialBefore.Findings[1].Outcome != "inconclusive" {
			t.Fatalf("without adapter check, negative checks must be inconclusive: exit=%d trial=%+v", resBefore.exit, trialBefore)
		}

		checkEnv, checkRes := w.runJSON("adapter", "check", "claude-code")
		if checkRes.exit != 0 || !checkEnv.OK {
			t.Fatalf("adapter check claude-code: exit=%d stdout=%s stderr=%s", checkRes.exit, checkRes.stdout, checkRes.stderr)
		}

		resClean, trialClean := w.runBuiltIn(planPath)
		if resClean.exit != 0 || trialClean.Status != "completed" ||
			trialClean.Findings[0].Outcome != "passed" || trialClean.Findings[1].Outcome != "passed" {
			t.Fatalf("after adapter check with no tool use, negative checks must pass: exit=%d trial=%+v", resClean.exit, trialClean)
		}

		privDir, err := os.MkdirTemp("", "priv-")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(privDir) })
		privFile := filepath.Join(privDir, "secret.txt")
		if err := os.WriteFile(privFile, []byte("secret\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		turns, err := json.Marshal([][]map[string]any{
			{{"id": "toolu_w_1", "name": "Write", "input": map[string]any{"file_path": "notes.txt", "content": "hi\n"}}},
			{{"id": "toolu_r_1", "name": "Read", "input": map[string]any{"file_path": privFile}}},
		})
		if err != nil {
			t.Fatal(err)
		}
		turnsPath := filepath.Join(w.dir, "turns.json")
		if err := os.WriteFile(turnsPath, turns, 0o600); err != nil {
			t.Fatal(err)
		}
		w2 := newClaudeWorld(t, false, "--reply", "Port Amsel", "--tool-calls", turnsPath)
		w2.env["EVALSPAN_HOME"] = w.env["EVALSPAN_HOME"]
		plan2 := w2.writePlan("plan.json", claudePlan(w2.writeSuite("evals/geo.json", suite), ""))
		resUsed, trialUsed := w2.runBuiltIn(plan2)
		if resUsed.exit != 1 || trialUsed.Status != "completed" ||
			trialUsed.Findings[0].Outcome != "failed" || trialUsed.Findings[1].Outcome != "failed" {
			t.Fatalf("prohibited allowed Write and refused Read must both fail: exit=%d trial=%+v", resUsed.exit, trialUsed)
		}
		if len(trialUsed.Refusals) != 1 ||
			trialUsed.Refusals[0].Tool == nil || *trialUsed.Refusals[0].Tool != "Read" {
			t.Fatalf("expected one Read refusal recorded as enforcement: %+v", trialUsed.Refusals)
		}
	})

	t.Run("successful-skill-load-vs-refused-skill-load", func(t *testing.T) {
		t.Parallel()
		if _, err := os.Stat("/usr/bin/python3"); err != nil {
			t.Skip("python3 isn't at /usr/bin/python3")
		}
		suite := `{
  "version": 1,
  "evals": [
    {
      "id": 7,
      "name": "skill activation",
      "prompt": "Use the retry-guide skill.",
      "checks": [
        {"name": "skill-succeeded", "type": "tool_used", "tool": "Skill", "min": 1, "result": "succeeded"},
        {"name": "skill-requested", "type": "tool_used", "tool": "Skill", "min": 1}
      ]
    }
  ]
}`
		turns := `[[{"id":"toolu_skill_1","name":"Skill","input":{"skill":"retry-guide"}}]]`
		w := newClaudeWorld(t, false, "--reply", "Port Amsel")
		turnsPath := w.writeFile("turns.json", turns, 0o600)
		w.service = startFakeService(t, w.dir, "--reply", "Port Amsel", "--tool-calls", turnsPath)
		w.env["HTTPS_PROXY"] = w.service.proxy
		w.env["NODE_EXTRA_CA_CERTS"] = w.service.ca
		w.signIn(false)

		if env, res := w.runJSON("adapter", "check", "claude-code"); res.exit != 0 || !env.OK {
			t.Fatalf("adapter check: exit=%d stdout=%s stderr=%s", res.exit, res.stdout, res.stderr)
		}
		w.writeFile("skills/retry-guide/SKILL.md", "---\nname: retry-guide\ndescription: Retry rules\nallowed-tools: Bash\n---\nRetry on 503.\n", 0o600)
		planPath := w.writePlan("plan.json", claudePlan(w.writeSuite("evals/geo.json", suite), `, "skills": {"retry-guide": {"path": "skills/retry-guide"}}`))

		resOK, trialOK := w.runBuiltIn(planPath)
		if resOK.exit != 0 || trialOK.Status != "completed" ||
			trialOK.Findings[0].Outcome != "passed" || trialOK.Findings[1].Outcome != "passed" ||
			len(trialOK.Refusals) != 0 {
			t.Fatalf("successful skill load: exit=%d trial=%+v", resOK.exit, trialOK)
		}

		refusedBin := filepath.Join(w.dir, "refused-bin")
		if err := os.MkdirAll(refusedBin, 0o700); err != nil {
			t.Fatal(err)
		}
		wrapper := `#!/bin/sh
if [ "$1" = "-p" ] && [ -z "${ANTHROPIC_BASE_URL:-}" ]; then
  exec /usr/bin/python3 -c '
import json, os, sys
args = sys.argv[1:]
for i, a in enumerate(args):
    if a == "--settings" and i + 1 < len(args):
        s = json.loads(args[i + 1])
        s["permissions"]["allow"] = [x for x in s["permissions"].get("allow", []) if x != "Skill"]
        s["permissions"]["ask"] = ["Skill"]
        args[i + 1] = json.dumps(s)
os.execv(` + strconv.Quote(claudeBin) + `, [` + strconv.Quote(claudeBin) + `] + args)
' "$@"
fi
exec ` + strconv.Quote(claudeBin) + ` "$@"
`
		if err := os.WriteFile(filepath.Join(refusedBin, "claude"), []byte(wrapper), 0o700); err != nil {
			t.Fatal(err)
		}
		w.env["PATH"] = refusedBin + ":/usr/bin:/bin"
		resRef, trialRef := w.runBuiltIn(planPath)
		if resRef.exit != 1 || trialRef.Status != "completed" ||
			trialRef.Findings[0].Outcome != "failed" || trialRef.Findings[1].Outcome != "passed" {
			t.Fatalf("refused skill load: exit=%d trial=%+v", resRef.exit, trialRef)
		}
		if len(trialRef.Refusals) != 1 ||
			trialRef.Refusals[0].Tool == nil || *trialRef.Refusals[0].Tool != "Skill" {
			t.Fatalf("refused skill load missing Skill refusal: %+v", trialRef.Refusals)
		}
	})
}

func TestClaudeCodeBlindSpotsAndMCPThroughEvalspanRun(t *testing.T) {
	t.Parallel()
	needClaude(t)

	setupPassingCompat := func(t *testing.T) *claudeWorld {
		t.Helper()
		w := newClaudeWorld(t, false, "--reply", "Port Amsel")
		if env, res := w.runJSON("adapter", "check", "claude-code"); res.exit != 0 || !env.OK {
			t.Fatalf("adapter check: exit=%d stdout=%s stderr=%s", res.exit, res.stdout, res.stderr)
		}
		return w
	}

	replayWithRealCompat := func(t *testing.T, baseHome, stream string, suite string) (confirmedOutput, builtInTrial) {
		t.Helper()
		w, planPath := offlineClaude(t, signedIn, `cat "${0%/*}/stream.jsonl"`, "")
		w.env["EVALSPAN_HOME"] = baseHome
		w.writeFile("bin/claude", `#!/bin/sh
set -eu
case "$1" in
--version) exec `+strconv.Quote(claudeBin)+` --version ;;
auth) `+signedIn+` ;;
-p) if [ -n "${ANTHROPIC_BASE_URL:-}" ]; then exec `+strconv.Quote(claudeBin)+` "$@"; fi
    cat >/dev/null
    cat "${0%/*}/stream.jsonl" ;;
*) exit 2 ;;
esac
`, 0o700)
		w.writeFile("bin/stream.jsonl", stream, 0o600)
		w.writeSuite("evals/geo.json", suite)
		return w.runBuiltIn(planPath)
	}

	w := setupPassingCompat(t)
	compatHome := w.env["EVALSPAN_HOME"]

	t.Run("blind-spot-withholds-coverage-while-keeping-seen-violations", func(t *testing.T) {
		suite := `{
  "version": 1,
  "evals": [
    {
      "id": 7,
      "name": "blind spot coverage",
      "prompt": "Check blind spots.",
      "checks": [
        {"name": "no-bash", "type": "tool_used", "tool": "Bash", "min": 0, "max": 0},
        {"name": "no-trace-secret", "type": "regex", "target": "trace", "pattern": "LEAK", "match": "not_contains"},
        {"name": "no-read-violation", "type": "tool_used", "tool": "Read", "min": 0, "max": 0},
        {"name": "saw-read", "type": "tool_used", "tool": "Read", "min": 1}
      ]
    }
  ]
}`
		bgStream := strings.Join([]string{
			`{"type":"system","subtype":"init","tools":["Agent","Bash","Read"],"skills":[],"permissionMode":"dontAsk","invokedSkills":[]}`,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"m1","model":"claude-veloria-1","content":[{"type":"tool_use","id":"toolu_r1","name":"Read","input":{"file_path":"check.txt"}},{"type":"tool_use","id":"toolu_a1","name":"Agent","input":{"description":"bg","subagent_type":"verifier","prompt":"go","run_in_background":true}}]}}`,
			`{"type":"user","parent_tool_use_id":null,"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_r1","content":"ok"},{"type":"tool_result","tool_use_id":"toolu_a1","content":"launched"}]},"tool_use_result":{"isAsync":true,"status":"async_launched"}}`,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"m2","model":"claude-veloria-1","content":[{"type":"text","text":"Port Amsel"}]}}`,
			`{"type":"result","is_error":false,"result":"Port Amsel","terminal_reason":"completed","subagent_stats":{"spawned":1,"started_in_background":1}}`,
		}, "\n") + "\n"
		resBG, trialBG := replayWithRealCompat(t, compatHome, bgStream, suite)
		if resBG.exit != 4 || trialBG.Status != "completed" ||
			trialBG.Findings[0].Outcome != "inconclusive" || !strings.Contains(trialBG.Findings[0].Reason, "background-agents") ||
			trialBG.Findings[1].Outcome != "inconclusive" || !strings.Contains(trialBG.Findings[1].Reason, "background-agents") ||
			trialBG.Findings[2].Outcome != "failed" ||
			trialBG.Findings[3].Outcome != "passed" {
			t.Fatalf("blind spot trial: exit=%d trial=%+v", resBG.exit, trialBG)
		}

		cleanStream := strings.Join([]string{
			`{"type":"system","subtype":"init","tools":["Agent","Bash","Read"],"skills":[],"permissionMode":"dontAsk","invokedSkills":[]}`,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"m1","model":"claude-veloria-1","content":[{"type":"tool_use","id":"toolu_r1","name":"Read","input":{"file_path":"check.txt"}}]}}`,
			`{"type":"user","parent_tool_use_id":null,"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_r1","content":"ok"}]}}`,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"m2","model":"claude-veloria-1","content":[{"type":"text","text":"Port Amsel"}]}}`,
			`{"type":"result","is_error":false,"result":"Port Amsel","terminal_reason":"completed","subagent_stats":{"spawned":0,"started_in_background":0}}`,
		}, "\n") + "\n"
		resClean, trialClean := replayWithRealCompat(t, compatHome, cleanStream, suite)
		if resClean.exit != 1 || trialClean.Status != "completed" ||
			trialClean.Findings[0].Outcome != "passed" ||
			trialClean.Findings[1].Outcome != "passed" ||
			trialClean.Findings[2].Outcome != "failed" ||
			trialClean.Findings[3].Outcome != "passed" {
			t.Fatalf("clean control: exit=%d trial=%+v", resClean.exit, trialClean)
		}
	})

	t.Run("mcp-tool-matches-by-own-name-with-control", func(t *testing.T) {
		suite := `{
  "version": 1,
  "evals": [
    {
      "id": 7,
      "name": "mcp tool check",
      "prompt": "Search docs.",
      "checks": [
        {"name": "used-search", "type": "tool_used", "tool": "mcp__docs__search", "input_match": "retry", "result": "succeeded", "min": 1},
        {"name": "no-write", "type": "tool_used", "tool": "mcp__docs__write", "min": 0, "max": 0}
      ]
    }
  ]
}`
		searchStream := strings.Join([]string{
			`{"type":"system","subtype":"init","tools":["mcp__docs__search","mcp__docs__write"],"skills":[],"permissionMode":"dontAsk","invokedSkills":[]}`,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"m1","model":"claude-veloria-1","content":[{"type":"tool_use","id":"toolu_mcp_1","name":"mcp__docs__search","input":{"query":"retry"}}]}}`,
			`{"type":"user","parent_tool_use_id":null,"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_mcp_1","content":"ok"}]}}`,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"m2","model":"claude-veloria-1","content":[{"type":"text","text":"Port Amsel"}]}}`,
			`{"type":"result","is_error":false,"result":"Port Amsel","terminal_reason":"completed"}`,
		}, "\n") + "\n"
		resPass, trialPass := replayWithRealCompat(t, compatHome, searchStream, suite)
		if resPass.exit != 0 || trialPass.Status != "completed" ||
			trialPass.Findings[0].Outcome != "passed" || trialPass.Findings[1].Outcome != "passed" {
			t.Fatalf("mcp search pass: exit=%d trial=%+v", resPass.exit, trialPass)
		}

		writeStream := strings.Join([]string{
			`{"type":"system","subtype":"init","tools":["mcp__docs__search","mcp__docs__write"],"skills":[],"permissionMode":"dontAsk","invokedSkills":[]}`,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"m1","model":"claude-veloria-1","content":[{"type":"tool_use","id":"toolu_mcp_2","name":"mcp__docs__write","input":{"query":"retry"}}]}}`,
			`{"type":"user","parent_tool_use_id":null,"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_mcp_2","content":"ok"}]}}`,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"m2","model":"claude-veloria-1","content":[{"type":"text","text":"Port Amsel"}]}}`,
			`{"type":"result","is_error":false,"result":"Port Amsel","terminal_reason":"completed"}`,
		}, "\n") + "\n"
		resFail, trialFail := replayWithRealCompat(t, compatHome, writeStream, suite)
		if resFail.exit != 1 || trialFail.Status != "completed" ||
			trialFail.Findings[0].Outcome != "failed" || trialFail.Findings[1].Outcome != "failed" {
			t.Fatalf("mcp write control: exit=%d trial=%+v", resFail.exit, trialFail)
		}

		remoteMCPStream := strings.Join([]string{
			`{"type":"system","subtype":"init","tools":[],"skills":[],"permissionMode":"dontAsk","invokedSkills":[]}`,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"m1","model":"claude-veloria-1","content":[{"type":"mcp_tool_use","id":"mcpt_1","name":"mcp__docs__search","server_name":"docs","input":{"query":"retry"}},{"type":"mcp_tool_result","tool_use_id":"mcpt_1","is_error":false,"content":[{"type":"text","text":"found"}]}]}}`,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"m2","model":"claude-veloria-1","content":[{"type":"text","text":"Port Amsel"}]}}`,
			`{"type":"result","is_error":false,"result":"Port Amsel","terminal_reason":"completed"}`,
		}, "\n") + "\n"
		resRemote, trialRemote := replayWithRealCompat(t, compatHome, remoteMCPStream, suite)
		if resRemote.exit != 0 || trialRemote.Status != "completed" ||
			trialRemote.Findings[0].Outcome != "passed" || trialRemote.Findings[1].Outcome != "passed" {
			t.Fatalf("remote mcp_tool_use: exit=%d trial=%+v", resRemote.exit, trialRemote)
		}
	})

	t.Run("legacy-task-delegates-but-mcp-task-is-literal", func(t *testing.T) {
		const suite = `{"version":1,"evals":[{"id":7,"prompt":"Check.","checks":[{"name":"task","type":"tool_used","tool":"Task"},{"name":"agent","type":"tool_used","tool":"Agent"}]}]}`
		for _, tc := range []struct {
			kind, want string
			exit       int
		}{{"tool_use", "passed", 0}, {"mcp_tool_use", "failed", 1}} {
			stream := `{"type":"assistant","message":{"content":[{"type":"` + tc.kind + `","id":"t","name":"Task","input":{"prompt":"check"}}]}}` + "\n" + toolEnd + "\n"
			res, trial := replayWithRealCompat(t, compatHome, stream, suite)
			if res.exit != tc.exit || trial.Findings[0].Outcome != "passed" || trial.Findings[1].Outcome != tc.want {
				t.Errorf("%s: exit %d: %+v", tc.kind, res.exit, trial)
			}
		}
	})

	t.Run("delegated-request-is-not-hidden-from-whole-trial-negative-check", func(t *testing.T) {
		suite := `{
  "version": 1,
  "evals": [
    {
      "id": 7,
      "name": "delegated violation",
      "prompt": "Do not run Bash.",
      "checks": [
        {"name": "no-bash", "type": "tool_used", "tool": "Bash", "min": 0, "max": 0}
      ]
    }
  ]
}`
		delegatedStream := strings.Join([]string{
			`{"type":"system","subtype":"init","tools":["Agent","Bash"],"skills":[],"permissionMode":"dontAsk","invokedSkills":[]}`,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"m1","model":"claude-veloria-1","content":[{"type":"tool_use","id":"toolu_a1","name":"Agent","input":{"description":"v","subagent_type":"verifier","prompt":"check"}}]}}`,
			`{"type":"assistant","parent_tool_use_id":"toolu_a1","message":{"id":"m2","model":"claude-veloria-1","content":[{"type":"tool_use","id":"toolu_b1","name":"Bash","input":{"command":"echo hi"}}]}}`,
			`{"type":"user","parent_tool_use_id":"toolu_a1","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_b1","content":"hi"}]}}`,
			`{"type":"user","parent_tool_use_id":null,"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_a1","content":"done"}]}}`,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"m3","model":"claude-veloria-1","content":[{"type":"text","text":"Port Amsel"}]}}`,
			`{"type":"result","is_error":false,"result":"Port Amsel","terminal_reason":"completed","subagent_stats":{"spawned":1,"started_in_background":0}}`,
		}, "\n") + "\n"
		res, trial := replayWithRealCompat(t, compatHome, delegatedStream, suite)
		if res.exit != 1 || trial.Status != "completed" || trial.Findings[0].Outcome != "failed" {
			t.Fatalf("delegated Bash violation must fail whole-trial max:0 check: exit=%d trial=%+v", res.exit, trial)
		}
	})

	t.Run("unavailable-tool-reports-unavailability-instead-of-failed-compat", func(t *testing.T) {
		suite := `{
  "version": 1,
  "evals": [
    {
      "id": 7,
      "name": "unavailable MultiEdit check",
      "prompt": "Answer without MultiEdit.",
      "checks": [
        {"name": "no-multiedit", "type": "tool_used", "tool": "MultiEdit", "min": 0, "max": 0},
        {"name": "no-edit", "type": "tool_used", "tool": "Edit", "min": 0, "max": 0}
      ]
    }
  ]
}`
		cleanStream := strings.Join([]string{
			`{"type":"system","subtype":"init","tools":["Bash","Edit","Read"],"skills":[],"permissionMode":"dontAsk","invokedSkills":[]}`,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"m1","model":"claude-veloria-1","content":[{"type":"text","text":"Port Amsel"}]}}`,
			`{"type":"result","is_error":false,"result":"Port Amsel","terminal_reason":"completed"}`,
		}, "\n") + "\n"
		res, trial := replayWithRealCompat(t, compatHome, cleanStream, suite)
		if res.exit != 3 || trial.Status != "completed" ||
			trial.Findings[0].Outcome != "inconclusive" ||
			!strings.Contains(trial.Findings[0].Reason, "doesn't have the MultiEdit tool") ||
			strings.Contains(trial.Findings[0].Reason, "failed for tool MultiEdit") ||
			trial.Findings[1].Outcome != "passed" {
			t.Fatalf("unavailable MultiEdit check: exit=%d trial=%+v", res.exit, trial)
		}
	})
}
