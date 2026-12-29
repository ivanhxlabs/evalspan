package e2e

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

type wireMessage struct {
	Agent string
	Text  string
	Final bool
}

type wireEnd struct {
	Status   string
	Reason   string
	Captured bool
}

type translatedStream struct {
	out      commandOutput
	rawLines []map[string]any
	messages []wireMessage
	end      *wireEnd
}

func translateClaudeStream(t *testing.T, lines ...string) translatedStream {
	t.Helper()
	s := newSandbox(t)
	s.env["PATH"] = ""
	rawPath := s.writeFile("raw/claude.jsonl", strings.Join(lines, "\n")+"\n", 0o600)
	req := `{"contract":1,"harnessVersion":"2.1.352","harnessOutput":` + strconv.Quote(rawPath) + `}`
	out := s.runWithStdin(req, "adapter-exec", "claude-code", "translate")
	return parseTranslatedStream(t, out)
}

func parseTranslatedStream(t *testing.T, out commandOutput) translatedStream {
	t.Helper()
	res := translatedStream{out: out}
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
		case "message":
			agent, okAgent := m["agent"].(string)
			text, okText := m["text"].(string)
			final, okFinal := m["final"].(bool)
			if !okAgent || !okText || !okFinal || len(m) != 4 {
				t.Fatalf("event line %d malformed message event: %s", i+1, line)
			}
			res.messages = append(res.messages, wireMessage{Agent: agent, Text: text, Final: final})
		case "end":
			status, okStatus := m["status"].(string)
			reason, okReason := m["reason"].(string)
			captured, okCaptured := m["captured"].(bool)
			if !okStatus || !okReason || !okCaptured {
				t.Fatalf("event line %d malformed end event: %s", i+1, line)
			}
			res.end = &wireEnd{Status: status, Reason: reason, Captured: captured}
		}
	}
	return res
}

func newFakeClaudeSandbox(t *testing.T, promptBody string) *sandbox {
	t.Helper()
	if _, err := os.Stat("/bin/zsh"); os.IsNotExist(err) {
		if _, err := os.Stat("/usr/bin/zsh"); os.IsNotExist(err) {
			t.Skip("zsh isn't installed")
		}
	}
	s := newSandbox(t)
	bin := filepath.Join(s.dir, "bin")
	s.env["PATH"] = bin + ":/usr/bin:/bin"
	s.env["TMPDIR"] = neutralTemp(t)
	s.writeFile("bin/claude", `#!/bin/sh
set -eu
case "$1" in
--version) echo '2.1.352 (Claude Code)'; exit 0 ;;
esac
cat >/dev/null
`+promptBody+"\n", 0o700)
	return s
}

func newFakeClaudeStreamSandbox(t *testing.T, lines ...string) *sandbox {
	t.Helper()
	s := newFakeClaudeSandbox(t, `cat "${0%/*}/stream.jsonl"`)
	s.writeFile("bin/stream.jsonl", strings.Join(lines, "\n")+"\n", 0o600)
	return s
}

func registerClaudeReplayPlan(t *testing.T, s *sandbox) string {
	t.Helper()
	env, regRes := s.runJSON("adapter", "register", "claude-replay", evalspanBin, "adapter-exec", "claude-code")
	if regRes.exit != 0 || !env.OK {
		t.Fatalf("register claude-replay: exit %d\n%s\n%s", regRes.exit, regRes.stdout, regRes.stderr)
	}
	suitePath := s.writeSuite("evals/geo.json", claudeSuite)
	return s.writePlan("plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": `+strconv.Quote(suitePath)+`}},
  "targets": {"claude": {"adapter": "claude-replay", "model": "claude-veloria-1"}}
}`)
}

func runAndShowClaudeStream(t *testing.T, lines ...string) (confirmedOutput, resultTrial, resultTrial) {
	t.Helper()
	s := newFakeClaudeStreamSandbox(t, lines...)
	planPath := registerClaudeReplayPlan(t, s)
	runOut := s.runAnswering("y\n", "--json", "1", "run", planPath)
	runTrial := decodeResult(t, runOut.stdout).onlyTrial(t)
	match := batchLine.FindStringSubmatch(runOut.stderr)
	if len(match) != 2 {
		t.Fatalf("missing batch ID in stderr: %q", runOut.stderr)
	}
	showEnv, showRes := s.runJSON("show", match[1])
	if showRes.exit != 0 || !showEnv.OK {
		t.Fatalf("show %s: exit %d\n%s\n%s", match[1], showRes.exit, showRes.stdout, showRes.stderr)
	}
	showTrial := decodeResult(t, showRes.stdout).onlyTrial(t)
	return runOut, runTrial, showTrial
}

func TestClaudeCodeCallerMessagesMultiTurnAndFiltering(t *testing.T) {
	t.Parallel()

	t.Run("multi-turn-separate-and-combined-tool-use", func(t *testing.T) {
		t.Parallel()
		stream := []string{
			`{"type":"system","subtype":"init","tools":["Read"],"skills":[],"permissionMode":"dontAsk","invokedSkills":[]}`,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"model":"claude-veloria-1","content":[{"type":"text","text":"First I will inspect the file."}]}}`,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"model":"claude-veloria-1","content":[{"type":"tool_use","id":"toolu_1","name":"Read","input":{"file_path":"a.txt"}}]}}`,
			`{"type":"user","parent_tool_use_id":null,"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"data"}]}}`,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"model":"claude-veloria-1","content":[{"type":"text","text":"Checking another file."},{"type":"tool_use","id":"toolu_2","name":"Read","input":{"file_path":"b.txt"}}]}}`,
			`{"type":"user","parent_tool_use_id":null,"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_2","content":"Port Amsel"}]}}`,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"model":"claude-veloria-1","content":[{"type":"text","text":"The capital of Veloria is Port Amsel."}]}}`,
			`{"type":"result","is_error":false,"result":"The capital of Veloria is Port Amsel.","terminal_reason":"completed","usage":{"input_tokens":10,"output_tokens":5},"total_cost_usd":0.01}`,
		}
		tr := translateClaudeStream(t, stream...)
		if tr.out.exit != 0 || tr.out.stderr != "" {
			t.Fatalf("translate: exit %d stderr=%q stdout=%s", tr.out.exit, tr.out.stderr, tr.out.stdout)
		}
		want := []wireMessage{
			{Agent: "caller", Text: "First I will inspect the file.", Final: false},
			{Agent: "caller", Text: "Checking another file.", Final: false},
			{Agent: "caller", Text: "The capital of Veloria is Port Amsel.", Final: true},
		}
		if !reflect.DeepEqual(tr.messages, want) {
			t.Fatalf("messages = %+v, want %+v\nfull:\n%s", tr.messages, want, tr.out.stdout)
		}
		if tr.end == nil || tr.end.Status != "completed" || !tr.end.Captured {
			t.Fatalf("end = %+v", tr.end)
		}

		runOut, runTrial, showTrial := runAndShowClaudeStream(t, stream...)
		if runOut.exit != 0 || runTrial.Status != "completed" || showTrial.Status != "completed" {
			t.Fatalf("run/show: exit %d run=%+v show=%+v", runOut.exit, runTrial, showTrial)
		}
		if showTrial.Answer == nil || *showTrial.Answer != "The capital of Veloria is Port Amsel." {
			t.Fatalf("show answer = %v", showTrial.Answer)
		}
		if showTrial.Events["message"] != 3 {
			t.Fatalf("show message count = %d, want 3", showTrial.Events["message"])
		}
		if showTrial.Findings[0].Outcome != "passed" {
			t.Fatalf("finding = %+v", showTrial.Findings[0])
		}

		wrongStream := append([]string{}, stream[:6]...)
		wrongStream = append(wrongStream,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"model":"claude-veloria-1","content":[{"type":"text","text":"The capital of Veloria is Lindmark."}]}}`,
			`{"type":"result","is_error":false,"result":"The capital of Veloria is Lindmark.","terminal_reason":"completed","usage":{"input_tokens":10,"output_tokens":5},"total_cost_usd":0.01}`,
		)
		wrongRun, _, wrongShow := runAndShowClaudeStream(t, wrongStream...)
		if wrongRun.exit != 1 || wrongShow.Status != "completed" || wrongShow.Events["message"] != 3 ||
			wrongShow.Answer == nil || *wrongShow.Answer != "The capital of Veloria is Lindmark." || wrongShow.Findings[0].Outcome != "failed" {
			t.Fatalf("wrong-answer control: exit %d trial=%+v", wrongRun.exit, wrongShow)
		}
	})

	t.Run("join-text-blocks-and-skip-non-text-synthetic-whitespace", func(t *testing.T) {
		t.Parallel()
		stream := []string{
			`{"type":"system","subtype":"init","tools":[],"skills":[],"permissionMode":"dontAsk","invokedSkills":[]}`,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"model":"<synthetic>","content":[{"type":"text","text":"Synthetic banner"}]}}`,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"model":"claude-veloria-1","content":[{"type":"thinking","thinking":"internal thought"}]}}`,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"model":"claude-veloria-1","content":[{"type":"text","text":"   \n\t  "}]}}`,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"model":"claude-veloria-1","content":[{"type":"text","text":""}]}}`,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"content":[{"type":"text","text":"Step "},{"type":"thinking","thinking":"mid"},{"type":"text","text":"one."}]}}`,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"model":"claude-veloria-1","content":[{"type":"text","text":"Port "},{"type":"text","text":"Amsel"}]}}`,
			`{"type":"result","is_error":false,"result":"Port Amsel","terminal_reason":"completed"}`,
		}
		tr := translateClaudeStream(t, stream...)
		if tr.out.exit != 0 || tr.out.stderr != "" {
			t.Fatalf("translate: exit %d stderr=%q stdout=%s", tr.out.exit, tr.out.stderr, tr.out.stdout)
		}
		want := []wireMessage{
			{Agent: "caller", Text: "Step one.", Final: false},
			{Agent: "caller", Text: "Port Amsel", Final: true},
		}
		if !reflect.DeepEqual(tr.messages, want) {
			t.Fatalf("messages = %+v, want %+v\nfull:\n%s", tr.messages, want, tr.out.stdout)
		}

		realModelStream := append([]string{}, stream...)
		realModelStream[1] = strings.Replace(realModelStream[1], "<synthetic>", "claude-veloria-1", 1)
		trControl := translateClaudeStream(t, realModelStream...)
		wantControl := []wireMessage{
			{Agent: "caller", Text: "Synthetic banner", Final: false},
			{Agent: "caller", Text: "Step one.", Final: false},
			{Agent: "caller", Text: "Port Amsel", Final: true},
		}
		if trControl.out.exit != 0 || !reflect.DeepEqual(trControl.messages, wantControl) {
			t.Fatalf("real-model control: exit %d messages=%+v, want %+v", trControl.out.exit, trControl.messages, wantControl)
		}
	})

	t.Run("result-only-backward-compatibility", func(t *testing.T) {
		t.Parallel()
		stream := []string{
			`{"type":"system","subtype":"init","tools":[],"skills":[],"permissionMode":"dontAsk","invokedSkills":[]}`,
			`{"type":"result","is_error":false,"result":"Port Amsel","terminal_reason":"completed"}`,
		}
		tr := translateClaudeStream(t, stream...)
		if tr.out.exit != 0 || tr.out.stderr != "" {
			t.Fatalf("translate: exit %d stderr=%q", tr.out.exit, tr.out.stderr)
		}
		want := []wireMessage{{Agent: "caller", Text: "Port Amsel", Final: true}}
		if !reflect.DeepEqual(tr.messages, want) {
			t.Fatalf("messages = %+v, want %+v", tr.messages, want)
		}

		omittedControl := translateClaudeStream(t,
			`{"type":"system","subtype":"init","tools":[],"skills":[],"permissionMode":"dontAsk","invokedSkills":[]}`,
			`{"type":"result","is_error":false,"terminal_reason":"completed"}`,
		)
		if omittedControl.out.exit != 0 || len(omittedControl.messages) != 0 {
			t.Fatalf("omitted result control: exit %d messages=%+v", omittedControl.out.exit, omittedControl.messages)
		}
	})

	t.Run("delegated-assistant-records-excluded-with-caller-control", func(t *testing.T) {
		t.Parallel()
		delegated := translateClaudeStream(t,
			`{"type":"assistant","parent_tool_use_id":"toolu_agent_1","message":{"model":"claude-veloria-1","content":[{"type":"text","text":"Delegated note"}]}}`,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"model":"claude-veloria-1","content":[{"type":"text","text":"Port Amsel"}]}}`,
			`{"type":"result","is_error":false,"result":"Port Amsel","terminal_reason":"completed"}`,
		)
		if delegated.out.exit != 0 || delegated.out.stderr != "" {
			t.Fatalf("delegated: exit %d stderr=%q", delegated.out.exit, delegated.out.stderr)
		}
		wantDelegated := []wireMessage{{Agent: "caller", Text: "Port Amsel", Final: true}}
		if !reflect.DeepEqual(delegated.messages, wantDelegated) {
			t.Fatalf("delegated messages = %+v, want %+v", delegated.messages, wantDelegated)
		}

		callerControl := translateClaudeStream(t,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"model":"claude-veloria-1","content":[{"type":"text","text":"Delegated note"}]}}`,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"model":"claude-veloria-1","content":[{"type":"text","text":"Port Amsel"}]}}`,
			`{"type":"result","is_error":false,"result":"Port Amsel","terminal_reason":"completed"}`,
		)
		if callerControl.out.exit != 0 || callerControl.out.stderr != "" {
			t.Fatalf("caller control: exit %d stderr=%q", callerControl.out.exit, callerControl.out.stderr)
		}
		wantControl := []wireMessage{
			{Agent: "caller", Text: "Delegated note", Final: false},
			{Agent: "caller", Text: "Port Amsel", Final: true},
		}
		if !reflect.DeepEqual(callerControl.messages, wantControl) {
			t.Fatalf("caller control messages = %+v, want %+v", callerControl.messages, wantControl)
		}
	})

	t.Run("multi-turn-run-matches-translate", func(t *testing.T) {
		t.Parallel()
		stream := []string{
			`{"type":"system","subtype":"init","tools":["Read"],"skills":[],"permissionMode":"dontAsk","invokedSkills":[]}`,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"model":"claude-veloria-1","content":[{"type":"text","text":"Checking file."}]}}`,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"model":"claude-veloria-1","content":[{"type":"tool_use","id":"toolu_1","name":"Read","input":{"file_path":"a.txt"}}]}}`,
			`{"type":"user","parent_tool_use_id":null,"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"Port Amsel"}]}}`,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"model":"claude-veloria-1","content":[{"type":"text","text":"Port Amsel"}]}}`,
			`{"type":"result","is_error":false,"result":"Port Amsel","terminal_reason":"completed","usage":{"input_tokens":7,"output_tokens":4},"total_cost_usd":0.01}`,
		}
		s := newFakeClaudeStreamSandbox(t, stream...)
		workDir := filepath.Join(s.dir, "work")
		homeDir := filepath.Join(s.dir, "home")
		for _, d := range []string{workDir, homeDir} {
			if err := os.MkdirAll(d, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		outPath := filepath.Join(s.dir, "raw.jsonl")
		runReq, _ := json.Marshal(map[string]any{
			"contract": 1, "batch": "b-mt", "case": "geo:7", "trial": 1, "attempt": 1,
			"prompt": "hi", "model": "claude-veloria-1", "tools": []string{},
			"workspace": workDir, "home": homeDir, "harnessOutput": outPath,
		})
		runOut := s.runWithStdin(string(runReq)+"\n", "adapter-exec", "claude-code", "run")
		if runOut.exit != 0 || runOut.stderr != "" {
			t.Fatalf("run: exit %d stderr=%q stdout=%s", runOut.exit, runOut.stderr, runOut.stdout)
		}
		runParsed := parseTranslatedStream(t, runOut)
		var deniedReads []string
		for _, ev := range runParsed.rawLines {
			if ev["type"] == "settings" {
				if details, ok := ev["details"].(map[string]any); ok {
					if rawDenied, ok := details["deniedReads"].([]any); ok {
						for _, d := range rawDenied {
							if ds, ok := d.(string); ok {
								deniedReads = append(deniedReads, ds)
							}
						}
					}
				}
			}
		}
		if deniedReads == nil {
			deniedReads = []string{}
		}
		tReq, _ := json.Marshal(map[string]any{
			"contract": 1, "harnessVersion": "2.1.352", "harnessOutput": outPath, "deniedReads": deniedReads,
		})
		offline := newSandbox(t)
		offline.env["PATH"] = ""
		trOut := offline.runWithStdin(string(tReq)+"\n", "adapter-exec", "claude-code", "translate")
		if trOut.exit != 0 || trOut.stderr != "" {
			t.Fatalf("translate: exit %d stderr=%q stdout=%s", trOut.exit, trOut.stderr, trOut.stdout)
		}
		assertJSONLinesEqual(t, "claude-code multi-turn", runOut.stdout, trOut.stdout)
	})
}

func TestClaudeCodeCallerMessagesReconciliation(t *testing.T) {
	t.Parallel()

	t.Run("pre-tool-text-with-empty-result", func(t *testing.T) {
		t.Parallel()
		stream := []string{
			`{"type":"assistant","parent_tool_use_id":null,"message":{"model":"claude-veloria-1","content":[{"type":"text","text":"Running tool."}]}}`,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"model":"claude-veloria-1","content":[{"type":"tool_use","id":"toolu_1","name":"Bash","input":{"command":"true"}}]}}`,
			`{"type":"user","parent_tool_use_id":null,"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"ok"}]}}`,
			`{"type":"result","is_error":false,"result":"","terminal_reason":"completed"}`,
		}
		tr := translateClaudeStream(t, stream...)
		if tr.out.exit != 0 || tr.out.stderr != "" {
			t.Fatalf("translate: exit %d stderr=%q stdout=%s", tr.out.exit, tr.out.stderr, tr.out.stdout)
		}
		want := []wireMessage{
			{Agent: "caller", Text: "Running tool.", Final: false},
			{Agent: "caller", Text: "", Final: true},
		}
		if !reflect.DeepEqual(tr.messages, want) {
			t.Fatalf("messages = %+v, want %+v", tr.messages, want)
		}
		if tr.end == nil || tr.end.Status != "completed" || !tr.end.Captured {
			t.Fatalf("end = %+v", tr.end)
		}

		noToolConflict := translateClaudeStream(t,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"model":"claude-veloria-1","content":[{"type":"text","text":"Running tool."}]}}`,
			`{"type":"result","is_error":false,"result":"","terminal_reason":"completed"}`,
		)
		if noToolConflict.out.exit == 0 || !strings.Contains(noToolConflict.out.stderr, "conflicting final answers") {
			t.Fatalf("no-tool conflict control: exit %d stderr=%q", noToolConflict.out.exit, noToolConflict.out.stderr)
		}
	})

	for _, tc := range []struct {
		name       string
		resultLine string
	}{
		{"omitted-result-field", `{"type":"result","is_error":false,"terminal_reason":"completed"}`},
		{"null-result-field", `{"type":"result","is_error":false,"result":null,"terminal_reason":"completed"}`},
	} {
		t.Run("pre-tool-text-with-"+tc.name, func(t *testing.T) {
			t.Parallel()
			stream := []string{
				`{"type":"assistant","parent_tool_use_id":null,"message":{"model":"claude-veloria-1","content":[{"type":"text","text":"Running tool."},{"type":"tool_use","id":"toolu_1","name":"Bash","input":{"command":"true"}}]}}`,
				`{"type":"user","parent_tool_use_id":null,"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"ok"}]}}`,
				tc.resultLine,
			}
			tr := translateClaudeStream(t, stream...)
			if tr.out.exit != 0 || tr.out.stderr != "" {
				t.Fatalf("translate: exit %d stderr=%q stdout=%s", tr.out.exit, tr.out.stderr, tr.out.stdout)
			}
			want := []wireMessage{{Agent: "caller", Text: "Running tool.", Final: false}}
			if !reflect.DeepEqual(tr.messages, want) {
				t.Fatalf("messages = %+v, want %+v", tr.messages, want)
			}
			if tr.end == nil || tr.end.Status != "completed" || !tr.end.Captured {
				t.Fatalf("end = %+v", tr.end)
			}

			runOut, _, showTrial := runAndShowClaudeStream(t, stream...)
			if runOut.exit != 3 || showTrial.Status != "completed" || showTrial.Answer != nil {
				t.Fatalf("run/show: exit %d trial=%+v", runOut.exit, showTrial)
			}
			if showTrial.Events["message"] != 1 || showTrial.Findings[0].Outcome != "inconclusive" {
				t.Fatalf("events=%v finding=%+v", showTrial.Events, showTrial.Findings[0])
			}
		})

		t.Run("final-turn-text-with-"+tc.name, func(t *testing.T) {
			t.Parallel()
			stream := []string{
				`{"type":"assistant","parent_tool_use_id":null,"message":{"model":"claude-veloria-1","content":[{"type":"text","text":"Port Amsel"}]}}`,
				tc.resultLine,
			}
			tr := translateClaudeStream(t, stream...)
			if tr.out.exit != 0 || tr.out.stderr != "" {
				t.Fatalf("translate: exit %d stderr=%q stdout=%s", tr.out.exit, tr.out.stderr, tr.out.stdout)
			}
			want := []wireMessage{{Agent: "caller", Text: "Port Amsel", Final: false}}
			if !reflect.DeepEqual(tr.messages, want) {
				t.Fatalf("messages = %+v, want %+v", tr.messages, want)
			}
			runOut, _, showTrial := runAndShowClaudeStream(t, stream...)
			if runOut.exit != 3 || showTrial.Status != "completed" || showTrial.Answer != nil || showTrial.Findings[0].Outcome != "inconclusive" {
				t.Fatalf("run/show: exit %d trial=%+v", runOut.exit, showTrial)
			}
		})
	}

	t.Run("user-turn-flushes-pending-without-tool-use", func(t *testing.T) {
		t.Parallel()
		stream := []string{
			`{"type":"assistant","parent_tool_use_id":null,"message":{"model":"claude-veloria-1","content":[{"type":"text","text":"Initial thought."}]}}`,
			`{"type":"user","parent_tool_use_id":null,"message":{"role":"user","content":"Continue"}}`,
			`{"type":"result","is_error":false,"result":"Port Amsel","terminal_reason":"completed"}`,
		}
		tr := translateClaudeStream(t, stream...)
		if tr.out.exit != 0 || tr.out.stderr != "" {
			t.Fatalf("translate: exit %d stderr=%q stdout=%s", tr.out.exit, tr.out.stderr, tr.out.stdout)
		}
		want := []wireMessage{
			{Agent: "caller", Text: "Initial thought.", Final: false},
			{Agent: "caller", Text: "Port Amsel", Final: true},
		}
		if !reflect.DeepEqual(tr.messages, want) {
			t.Fatalf("messages = %+v, want %+v", tr.messages, want)
		}

		noUserConflict := translateClaudeStream(t,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"model":"claude-veloria-1","content":[{"type":"text","text":"Initial thought."}]}}`,
			`{"type":"result","is_error":false,"result":"Port Amsel","terminal_reason":"completed"}`,
		)
		if noUserConflict.out.exit == 0 || !strings.Contains(noUserConflict.out.stderr, "conflicting final answers") {
			t.Fatalf("no-user conflict control: exit %d stderr=%q", noUserConflict.out.exit, noUserConflict.out.stderr)
		}
	})

	t.Run("final-turn-conflict-and-agreeing-control", func(t *testing.T) {
		t.Parallel()
		conflictStream := []string{
			`{"type":"assistant","parent_tool_use_id":null,"message":{"model":"claude-veloria-1","content":[{"type":"text","text":"Draft Port Amsel"}]}}`,
			`{"type":"result","is_error":false,"result":"Port Amsel","terminal_reason":"completed","usage":{"input_tokens":4,"output_tokens":2},"total_cost_usd":0.01}`,
		}
		trConflict := translateClaudeStream(t, conflictStream...)
		if trConflict.out.exit == 0 || !strings.Contains(trConflict.out.stderr, "conflicting final answers") {
			t.Fatalf("conflict translate: exit %d stderr=%q stdout=%s", trConflict.out.exit, trConflict.out.stderr, trConflict.out.stdout)
		}
		wantConflictMsgs := []wireMessage{{Agent: "caller", Text: "Draft Port Amsel", Final: false}}
		if !reflect.DeepEqual(trConflict.messages, wantConflictMsgs) {
			t.Fatalf("conflict messages = %+v, want %+v", trConflict.messages, wantConflictMsgs)
		}
		if trConflict.end != nil {
			t.Fatalf("conflict should not emit end event: %+v", trConflict.end)
		}

		runConflict, _, showConflict := runAndShowClaudeStream(t, conflictStream...)
		if runConflict.exit != 3 || showConflict.Status != "adapter error" || showConflict.Answer != nil || showConflict.Findings[0].Outcome != "inconclusive" {
			t.Fatalf("conflict run/show: exit %d trial=%+v", runConflict.exit, showConflict)
		}

		agreeStream := []string{
			`{"type":"assistant","parent_tool_use_id":null,"message":{"model":"claude-veloria-1","content":[{"type":"text","text":"Port Amsel"}]}}`,
			`{"type":"result","is_error":false,"result":"Port Amsel","terminal_reason":"completed","usage":{"input_tokens":4,"output_tokens":2},"total_cost_usd":0.01}`,
		}
		trAgree := translateClaudeStream(t, agreeStream...)
		if trAgree.out.exit != 0 || trAgree.out.stderr != "" {
			t.Fatalf("agree control: exit %d stderr=%q stdout=%s", trAgree.out.exit, trAgree.out.stderr, trAgree.out.stdout)
		}
		wantAgreeMsgs := []wireMessage{{Agent: "caller", Text: "Port Amsel", Final: true}}
		if !reflect.DeepEqual(trAgree.messages, wantAgreeMsgs) {
			t.Fatalf("agree messages = %+v, want %+v", trAgree.messages, wantAgreeMsgs)
		}
		runAgree, _, showAgree := runAndShowClaudeStream(t, agreeStream...)
		if runAgree.exit != 0 || showAgree.Status != "completed" || showAgree.Answer == nil || *showAgree.Answer != "Port Amsel" || showAgree.Findings[0].Outcome != "passed" {
			t.Fatalf("agree control run/show: exit %d trial=%+v", runAgree.exit, showAgree)
		}
	})

	t.Run("repeated-results-with-assistant-text", func(t *testing.T) {
		t.Parallel()
		agree := translateClaudeStream(t,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"model":"claude-veloria-1","content":[{"type":"text","text":"Port Amsel"}]}}`,
			`{"type":"result","is_error":false,"result":"Port Amsel","terminal_reason":"completed"}`,
			`{"type":"result","is_error":false,"result":"Port Amsel","terminal_reason":"completed"}`,
		)
		if agree.out.exit != 0 || !reflect.DeepEqual(agree.messages, []wireMessage{{Agent: "caller", Text: "Port Amsel", Final: true}}) {
			t.Fatalf("agree repeated result: exit %d msgs=%+v stderr=%q", agree.out.exit, agree.messages, agree.out.stderr)
		}

		conflict := translateClaudeStream(t,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"model":"claude-veloria-1","content":[{"type":"text","text":"Port Amsel"}]}}`,
			`{"type":"result","is_error":false,"result":"Port Amsel","terminal_reason":"completed"}`,
			`{"type":"result","is_error":false,"result":"Other","terminal_reason":"completed"}`,
		)
		if conflict.out.exit == 0 || !reflect.DeepEqual(conflict.messages, []wireMessage{{Agent: "caller", Text: "Port Amsel", Final: false}}) {
			t.Fatalf("conflict repeated result: exit %d msgs=%+v stderr=%q", conflict.out.exit, conflict.messages, conflict.out.stderr)
		}

		laterErr := translateClaudeStream(t,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"model":"claude-veloria-1","content":[{"type":"text","text":"Port Amsel"}]}}`,
			`{"type":"result","is_error":false,"result":"Port Amsel","terminal_reason":"completed"}`,
			`{"type":"result","is_error":true,"result":"boom","terminal_reason":"api_error"}`,
		)
		if laterErr.out.exit != 0 || laterErr.end == nil || laterErr.end.Status != "failed" ||
			!reflect.DeepEqual(laterErr.messages, []wireMessage{{Agent: "caller", Text: "Port Amsel", Final: false}}) {
			t.Fatalf("later error result: exit %d end=%+v msgs=%+v", laterErr.out.exit, laterErr.end, laterErr.messages)
		}
	})
}

func TestClaudeCodeCallerMessagesAfterResult(t *testing.T) {
	t.Parallel()
	const reply = `{"type":"assistant","message":{"content":[{"type":"text","text":"Port Amsel"}]}}`
	const result = `{"type":"result","is_error":false,"result":"Port Amsel"}`
	const user = `{"type":"user","message":{"content":"Continue"}}`
	const delegated = `{"type":"user","parent_tool_use_id":"agent","message":{"content":"Continue"}}`
	for _, next := range []string{user, `{"type":"assistant","message":{"content":[{"type":"tool_use"}]}}`} {
		tr := translateClaudeStream(t, reply, result, next)
		if tr.out.exit != 0 || tr.end == nil || tr.end.Status != "failed" || tr.end.Captured ||
			!reflect.DeepEqual(tr.messages, []wireMessage{{Agent: "caller", Text: "Port Amsel"}}) {
			t.Errorf("after %s: exit %d end=%+v messages=%+v", next, tr.out.exit, tr.end, tr.messages)
		}
	}
	run, _, trial := runAndShowClaudeStream(t, reply, result, user)
	if run.exit != 3 || trial.Status != "incomplete" || trial.Answer != nil || trial.Events["message"] != 1 || trial.Findings[0].Outcome != "inconclusive" {
		t.Fatalf("unfinished caller turn: exit %d trial=%+v", run.exit, trial)
	}
	run, _, trial = runAndShowClaudeStream(t, reply, result, delegated)
	if run.exit != 0 || trial.Status != "completed" || trial.Answer == nil || *trial.Answer != "Port Amsel" || trial.Events["message"] != 1 || trial.Findings[0].Outcome != "passed" {
		t.Fatalf("delegated control: exit %d trial=%+v", run.exit, trial)
	}
}

func TestClaudeCodeCallerMessagesInlineTool(t *testing.T) {
	t.Parallel()
	const first = `{"type":"text","text":"Checking "}`
	const last = `{"type":"text","text":"file."}`
	const tool = `{"type":"tool_use","id":"toolu_1","name":"Read","input":{"file_path":"a.txt"}}`
	const tool2 = `{"type":"tool_use","id":"toolu_2","name":"Read","input":{"file_path":"b.txt"}}`
	const result = `{"type":"result","is_error":false,"result":"Port Amsel"}`
	reply := func(blocks ...string) string {
		return `{"type":"assistant","message":{"id":"shared","content":[` + strings.Join(blocks, ",") + `]}}`
	}
	want := []wireMessage{{Agent: "caller", Text: "Checking file."}, {Agent: "caller", Text: "Port Amsel", Final: true}}
	for _, stream := range [][]string{
		{reply(first, last, tool), result},
		{reply(first), reply(last, tool), result},
		{reply(first), reply(last), reply(tool), result},
	} {
		tr := translateClaudeStream(t, stream...)
		if tr.out.exit != 0 || tr.end == nil || tr.end.Status != "completed" || !reflect.DeepEqual(tr.messages, want) {
			t.Errorf("%v: exit %d end=%+v messages=%+v", stream, tr.out.exit, tr.end, tr.messages)
		}
	}
	separate := translateClaudeStream(t, reply(first), reply(tool, last, tool2), result)
	wantSeparate := []wireMessage{{Agent: "caller", Text: "Checking "}, {Agent: "caller", Text: "file."}, want[1]}
	if separate.out.exit != 0 || !reflect.DeepEqual(separate.messages, wantSeparate) {
		t.Fatalf("intervening tool: exit %d messages=%+v", separate.out.exit, separate.messages)
	}
}

func TestClaudeCodeCallerMessagesTurnValidation(t *testing.T) {
	t.Parallel()
	const draft = `{"type":"assistant","message":{"content":[{"type":"text","text":"Draft"}]}}`
	const result = `{"type":"result","is_error":false,"result":"Port Amsel"}`
	for _, tc := range []struct{ record, field string }{
		{`{"type":"user","message":42}`, "message"},
		{`{"type":"user","message":null}`, "message"},
		{`{"type":"user","message":{"model":42}}`, "message.model"},
		{`{"type":"user","message":{},"subtype":42}`, "subtype"},
		{`{"type":"system","parent_tool_use_id":42}`, "parent_tool_use_id"},
		{`{"type":"assistant","parent_tool_use_id":"delegated","message":42}`, "message"},
	} {
		tr := translateClaudeStream(t, draft, tc.record, result)
		if tr.out.exit != 0 || tr.end == nil || tr.end.Status != "failed" || tr.end.Captured || !strings.Contains(tr.end.Reason, tc.field) ||
			!reflect.DeepEqual(tr.messages, []wireMessage{{Agent: "caller", Text: "Draft"}}) {
			t.Errorf("%s: exit %d end=%+v messages=%+v", tc.record, tr.out.exit, tr.end, tr.messages)
		}
	}
	run, _, trial := runAndShowClaudeStream(t, draft, `{"type":"user","message":42}`, result)
	if run.exit != 3 || trial.Status != "incomplete" || trial.Answer != nil || trial.Events["message"] != 1 || trial.Findings[0].Outcome != "inconclusive" {
		t.Fatalf("malformed turn: exit %d trial=%+v", run.exit, trial)
	}
	run, _, trial = runAndShowClaudeStream(t, draft, `{"type":"user","message":{"content":"Continue"}}`, result)
	if run.exit != 0 || trial.Status != "completed" || trial.Answer == nil || *trial.Answer != "Port Amsel" || trial.Events["message"] != 2 || trial.Findings[0].Outcome != "passed" {
		t.Fatalf("valid turn: exit %d trial=%+v", run.exit, trial)
	}
}

func TestClaudeCodeCallerMessagesStrictContentDecoding(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name       string
		content    string
		wantReason string
	}{
		{"null-content", `null`, "message.content must be a JSON array"},
		{"string-content", `"plain text"`, "message.content must be a JSON array"},
		{"object-content", `{"type":"text","text":"Port Amsel"}`, "message.content must be a JSON array"},
		{"number-content", `42`, "message.content must be a JSON array"},
		{"string-entry", `["Port Amsel"]`, "block must be a JSON object"},
		{"null-entry", `[null]`, "block must be a JSON object"},
		{"number-entry", `[123]`, "block must be a JSON object"},
		{"text-block-missing-text", `[{"type":"text"}]`, "missing its text field"},
		{"text-block-null-text", `[{"type":"text","text":null}]`, "non-string text field"},
		{"text-block-number-text", `[{"type":"text","text":123}]`, "non-string text field"},
		{"text-block-wrong-case-text", `[{"type":"text","Text":"Port Amsel"}]`, "missing its text field"},
		{"block-number-type", `[{"type":123}]`, "non-string or empty type"},
		{"block-null-type", `[{"type":null}]`, "non-string or empty type"},
		{"block-missing-type", `[{"text":"Port Amsel"}]`, "missing its type field"},
		{"block-wrong-case-type", `[{"Type":"text","text":"Port Amsel"}]`, "missing its type field"},
		{"block-empty-type", `[{"type":""}]`, "non-string or empty type"},
	} {
		t.Run("reject-"+tc.name, func(t *testing.T) {
			t.Parallel()
			stream := []string{
				`{"type":"assistant","parent_tool_use_id":null,"message":{"model":"claude-veloria-1","content":` + tc.content + `}}`,
				`{"type":"result","is_error":false,"result":"Port Amsel","terminal_reason":"completed"}`,
			}
			tr := translateClaudeStream(t, stream...)
			if tr.out.exit != 0 || tr.end == nil || tr.end.Status != "failed" || tr.end.Captured || !strings.Contains(tr.end.Reason, tc.wantReason) {
				t.Fatalf("malformed %s should fail naming %q: exit %d end=%+v stderr=%q", tc.name, tc.wantReason, tr.out.exit, tr.end, tr.out.stderr)
			}
			for _, m := range tr.messages {
				if m.Final {
					t.Fatalf("malformed %s emitted final message: %+v", tc.name, m)
				}
			}
		})
	}

	t.Run("reject-in-run-and-show", func(t *testing.T) {
		t.Parallel()
		stream := []string{
			`{"type":"assistant","parent_tool_use_id":null,"message":{"model":"claude-veloria-1","content":[{"type":"text"}]}}`,
			`{"type":"result","is_error":false,"result":"Port Amsel","terminal_reason":"completed"}`,
		}
		runOut, _, showTrial := runAndShowClaudeStream(t, stream...)
		if runOut.exit != 3 || showTrial.Status != "incomplete" || showTrial.Answer != nil ||
			showTrial.Findings[0].Outcome != "inconclusive" || !strings.Contains(showTrial.Problem, "missing its text field") {
			t.Fatalf("malformed run/show: exit %d trial=%+v", runOut.exit, showTrial)
		}
	})

	t.Run("valid-content-control", func(t *testing.T) {
		t.Parallel()
		stream := []string{
			`{"type":"assistant","parent_tool_use_id":null,"message":{"model":"claude-veloria-1","content":[{"type":"text","text":"Port Amsel"}]}}`,
			`{"type":"result","is_error":false,"result":"Port Amsel","terminal_reason":"completed"}`,
		}
		tr := translateClaudeStream(t, stream...)
		if tr.out.exit != 0 || tr.end == nil || tr.end.Status != "completed" || !tr.end.Captured ||
			!reflect.DeepEqual(tr.messages, []wireMessage{{Agent: "caller", Text: "Port Amsel", Final: true}}) {
			t.Fatalf("valid control: exit %d end=%+v msgs=%+v", tr.out.exit, tr.end, tr.messages)
		}
	})

	t.Run("omitted-content-control", func(t *testing.T) {
		t.Parallel()
		stream := []string{
			`{"type":"assistant","parent_tool_use_id":null,"message":{"model":"claude-veloria-1"}}`,
			`{"type":"result","is_error":false,"result":"Port Amsel","terminal_reason":"completed"}`,
		}
		tr := translateClaudeStream(t, stream...)
		if tr.out.exit != 0 || tr.end == nil || tr.end.Status != "completed" || !tr.end.Captured ||
			!reflect.DeepEqual(tr.messages, []wireMessage{{Agent: "caller", Text: "Port Amsel", Final: true}}) {
			t.Fatalf("omitted content control: exit %d end=%+v msgs=%+v", tr.out.exit, tr.end, tr.messages)
		}
		runOut, _, showTrial := runAndShowClaudeStream(t, stream...)
		if runOut.exit != 0 || showTrial.Status != "completed" || showTrial.Answer == nil || *showTrial.Answer != "Port Amsel" {
			t.Fatalf("omitted content run/show: exit %d trial=%+v", runOut.exit, showTrial)
		}
	})
}

func TestClaudeCodeCallerMessagesFailureStopAndCutOff(t *testing.T) {
	t.Parallel()

	prefix := []string{
		`{"type":"assistant","parent_tool_use_id":null,"message":{"model":"claude-veloria-1","content":[{"type":"text","text":"First step."}]}}`,
		`{"type":"assistant","parent_tool_use_id":null,"message":{"model":"claude-veloria-1","content":[{"type":"tool_use","id":"toolu_1","name":"Read","input":{"file_path":"a.txt"}}]}}`,
		`{"type":"user","parent_tool_use_id":null,"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"ok"}]}}`,
		`{"type":"assistant","parent_tool_use_id":null,"message":{"model":"claude-veloria-1","content":[{"type":"text","text":"Second step."}]}}`,
	}
	wantNonFinal := []wireMessage{
		{Agent: "caller", Text: "First step.", Final: false},
		{Agent: "caller", Text: "Second step.", Final: false},
	}

	for _, tc := range []struct {
		name         string
		extra        []string
		wantCaptured bool
	}{
		{"result-is-error", []string{`{"type":"result","is_error":true,"result":"api failure","terminal_reason":"api_error"}`}, true},
		{"cut-off-before-result", nil, false},
		{"later-unreadable-line", []string{`{"type":"assistant","message":`}, false},
		{"later-malformed-content", []string{`{"type":"assistant","parent_tool_use_id":null,"message":{"model":"claude-veloria-1","content":"bad"}}`}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			stream := append(append([]string{}, prefix...), tc.extra...)
			tr := translateClaudeStream(t, stream...)
			if tr.out.exit != 0 || tr.out.stderr != "" {
				t.Fatalf("translate: exit %d stderr=%q", tr.out.exit, tr.out.stderr)
			}
			if !reflect.DeepEqual(tr.messages, wantNonFinal) {
				t.Fatalf("messages = %+v, want %+v", tr.messages, wantNonFinal)
			}
			if tr.end == nil || tr.end.Status != "failed" || tr.end.Captured != tc.wantCaptured {
				t.Fatalf("end = %+v, want status=failed captured=%v", tr.end, tc.wantCaptured)
			}

			runOut, _, showTrial := runAndShowClaudeStream(t, stream...)
			if runOut.exit != 3 || showTrial.Status != "incomplete" || showTrial.Answer != nil ||
				showTrial.Events["message"] != 2 || showTrial.Findings[0].Outcome != "inconclusive" {
				t.Fatalf("run/show: exit %d trial=%+v", runOut.exit, showTrial)
			}
		})
	}

	t.Run("stop-sigterm-emits-seen-text-non-final", func(t *testing.T) {
		t.Parallel()
		s := newFakeClaudeSandbox(t, `echo '{"type":"assistant","parent_tool_use_id":null,"message":{"model":"claude-veloria-1","content":[{"type":"text","text":"Working before stop."}]}}'
touch "${0%/*}/emitted"
trap 'kill "$pid" 2>/dev/null || true; exit 0' TERM
sleep 15 &
pid=$!
wait`)
		readyFile := filepath.Join(s.dir, "bin", "emitted")
		workDir := filepath.Join(s.dir, "work")
		homeDir := filepath.Join(s.dir, "home")
		for _, d := range []string{workDir, homeDir} {
			if err := os.MkdirAll(d, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		outPath := filepath.Join(s.dir, "stopped.jsonl")
		req, _ := json.Marshal(map[string]any{
			"contract": 1, "batch": "b-stop", "case": "geo:7", "trial": 1, "attempt": 1,
			"prompt": "hi", "model": "claude-veloria-1", "tools": []string{},
			"workspace": workDir, "home": homeDir, "harnessOutput": outPath,
		})
		cmd := exec.Command(evalspanBin, "adapter-exec", "claude-code", "run")
		cmd.Env = s.environ()
		cmd.Dir = s.dir
		cmd.Stdin = bytes.NewReader(append(req, '\n'))
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(readyFile); err == nil {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		if _, err := os.Stat(readyFile); err != nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			t.Fatalf("fake claude never emitted text: %v", err)
		}
		time.Sleep(50 * time.Millisecond)
		if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Fatal(err)
		}
		waitErr := cmd.Wait()
		if waitErr != nil {
			t.Fatalf("stopped adapter-exec failed: %v\nstdout: %s\nstderr: %s", waitErr, stdout.String(), stderr.String())
		}
		tr := parseTranslatedStream(t, commandOutput{stdout: stdout.String(), stderr: stderr.String()})
		want := []wireMessage{{Agent: "caller", Text: "Working before stop.", Final: false}}
		if !reflect.DeepEqual(tr.messages, want) {
			t.Fatalf("stopped messages = %+v, want %+v\nfull:\n%s", tr.messages, want, stdout.String())
		}
		if tr.end == nil || tr.end.Status != "stopped" || tr.end.Captured {
			t.Fatalf("stopped end = %+v", tr.end)
		}

		sRun := newFakeClaudeSandbox(t, `echo '{"type":"assistant","parent_tool_use_id":null,"message":{"model":"claude-veloria-1","content":[{"type":"text","text":"Working before stop."}]}}'
trap 'kill "$pid" 2>/dev/null || true; exit 0' TERM
sleep 0.05
kill -TERM "$PPID"
sleep 15 &
pid=$!
wait`)
		planPath := registerClaudeReplayPlan(t, sRun)
		runOut := sRun.runAnswering("y\n", "--json", "1", "run", planPath)
		match := batchLine.FindStringSubmatch(runOut.stderr)
		if len(match) != 2 {
			t.Fatalf("missing batch ID in stderr: %q", runOut.stderr)
		}
		showEnv, showRes := sRun.runJSON("show", match[1])
		if showRes.exit != 0 || !showEnv.OK {
			t.Fatalf("show %s: exit %d\n%s\n%s", match[1], showRes.exit, showRes.stdout, showRes.stderr)
		}
		showTrial := decodeResult(t, showRes.stdout).onlyTrial(t)
		if runOut.exit != 3 || showTrial.Status != "incomplete" || showTrial.Answer != nil ||
			showTrial.Events["message"] != 1 || showTrial.Findings[0].Outcome != "inconclusive" ||
			!strings.Contains(showTrial.Problem, "ended stopped") {
			t.Fatalf("stopped run/show: exit %d trial=%+v", runOut.exit, showTrial)
		}
	})

	t.Run("completing-control", func(t *testing.T) {
		t.Parallel()
		stream := append(append([]string{}, prefix...), `{"type":"result","is_error":false,"result":"Second step.","terminal_reason":"completed"}`)
		tr := translateClaudeStream(t, stream...)
		want := []wireMessage{
			{Agent: "caller", Text: "First step.", Final: false},
			{Agent: "caller", Text: "Second step.", Final: true},
		}
		if tr.out.exit != 0 || !reflect.DeepEqual(tr.messages, want) || tr.end == nil || tr.end.Status != "completed" || !tr.end.Captured {
			t.Fatalf("completing control: exit %d end=%+v msgs=%+v", tr.out.exit, tr.end, tr.messages)
		}
	})
}

func TestClaudeCodeCallerMessagesFieldErrors(t *testing.T) {
	t.Parallel()
	const start = `{"type":"result","is_error":false,`
	for _, tc := range []struct{ line, path string }{
		{`{"type":"assistant","message":{"id":42}}`, "message.id"},
		{start + `"result":42}`, "result.result"},
		{start + `"terminal_reason":42}`, "terminal_reason"},
		{start + `"modelUsage":{"model":{"costBasis":42}}}`, "modelUsage.model.costBasis"},
		{start + `"usage":{"input_tokens":"xyz"}}`, "usage.input_tokens"},
		{start + `"usage":{"output_tokens":"xyz"}}`, "usage.output_tokens"},
		{start + `"usage":{"cache_creation_input_tokens":"xyz"}}`, "usage.cache_creation_input_tokens"},
		{start + `"usage":{"cache_read_input_tokens":"xyz"}}`, "usage.cache_read_input_tokens"},
	} {
		tr := translateClaudeStream(t, tc.line)
		if tr.out.exit != 0 || tr.end == nil || tr.end.Status != "failed" || tr.end.Captured || !strings.Contains(tr.end.Reason, tc.path) || len(tr.messages) != 0 {
			t.Errorf("want failure naming %s: exit %d end=%+v messages=%+v", tc.path, tr.out.exit, tr.end, tr.messages)
		}
	}
	tr := translateClaudeStream(t, start+`"result":"Port Amsel","terminal_reason":"completed","modelUsage":{"model":{"costBasis":"estimate"}},"usage":{"input_tokens":1,"output_tokens":2,"cache_creation_input_tokens":3,"cache_read_input_tokens":4}}`)
	if tr.out.exit != 0 || tr.end == nil || tr.end.Status != "completed" || !reflect.DeepEqual(tr.messages, []wireMessage{{Agent: "caller", Text: "Port Amsel", Final: true}}) {
		t.Fatalf("valid fields: exit %d end=%+v messages=%+v", tr.out.exit, tr.end, tr.messages)
	}
}

func TestClaudeCodeCallerMessagesSizeLimit(t *testing.T) {
	t.Parallel()
	const lineLimit = 64 << 20
	const overhead = len(`{"agent":"caller","final":false,"text":"","type":"message"}`) + 1
	const budget = lineLimit - overhead
	fragment := func(text string) string {
		return `{"type":"assistant","message":{"id":"shared","content":[{"type":"text","text":"` + text + `"}]}}`
	}
	const result = `{"type":"result","is_error":false,"result":"Port Amsel"}`
	const tool = `{"type":"assistant","message":{"id":"shared","content":[{"type":"tool_use","id":"toolu_limit","name":"Read","input":{"file_path":"a.txt"}}]}}`
	const half = budget / 12
	first := fragment(strings.Repeat("<", half))
	last := strings.Repeat("&", half) + strings.Repeat("x", budget%12)
	for _, extra := range []string{"", "x"} {
		tr := translateClaudeStream(t, first, fragment(last+extra), tool, result)
		if tr.out.exit != 0 || tr.end == nil {
			t.Fatalf("translate: exit %d stderr=%q", tr.out.exit, tr.out.stderr)
		}
		if extra == "" {
			if tr.end.Status != "completed" || len(tr.messages) != 2 || tr.messages[0].Final || len(tr.messages[0].Text) != half*2+budget%12 ||
				!tr.messages[1].Final || tr.messages[1].Text != "Port Amsel" {
				t.Fatalf("at limit: end=%+v message count=%d", tr.end, len(tr.messages))
			}
		} else if tr.end.Status != "failed" || tr.end.Captured || !strings.Contains(tr.end.Reason, "message") || len(tr.messages) != 1 ||
			tr.messages[0].Final || len(tr.messages[0].Text) != half {
			t.Fatalf("over limit: end=%+v message count=%d", tr.end, len(tr.messages))
		}
	}
}

func TestClaudeCodeCallerMessagesModelEvidence(t *testing.T) {
	t.Parallel()
	const first = `{"type":"assistant","message":{"model":"claude-veloria-1","content":[{"type":"text","text":"Port Amsel"}]}}`
	const result = `{"type":"result","is_error":false,"result":"Port Amsel"}`
	const badID = `{"type":"assistant","message":{"model":"claude-other-2","id":42}}`
	const badText = `{"type":"assistant","message":{"model":"claude-other-2","content":[{"type":"text","text":42}]}}`
	for _, tc := range []struct {
		name, status, model string
		lines               []string
	}{
		{"conflict-before-invalid-id", "adapter error", "", []string{first, badID, result}},
		{"same-model-invalid-id", "incomplete", "claude-veloria-1", []string{first, strings.Replace(badID, "claude-other-2", "claude-veloria-1", 1), result}},
		{"synthetic-invalid-id", "completed", "claude-veloria-1", []string{first, strings.Replace(badID, "claude-other-2", "<synthetic>", 1), result}},
		{"wrong-model-invalid-text", "set aside", "claude-other-2", []string{badText, result}},
		{"planned-model-invalid-text", "incomplete", "claude-veloria-1", []string{strings.Replace(badText, "claude-other-2", "claude-veloria-1", 1), result}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			run, _, trial := runAndShowClaudeStream(t, tc.lines...)
			if trial.Status != tc.status || (tc.model == "") != (trial.ReportedModel == nil) || trial.ReportedModel != nil && *trial.ReportedModel != tc.model {
				t.Fatalf("want %s with model %q, got %+v", tc.status, tc.model, trial)
			}
			if tc.status == "completed" {
				if run.exit != 0 || trial.Answer == nil || *trial.Answer != "Port Amsel" || trial.Events["message"] != 1 {
					t.Fatalf("synthetic control: exit %d trial=%+v", run.exit, trial)
				}
			} else if run.exit != 3 || trial.Answer != nil {
				t.Fatalf("malformed reply: exit %d trial=%+v", run.exit, trial)
			}
		})
	}
}

func TestClaudeCodeCallerMessagesHardening(t *testing.T) {
	t.Parallel()

	t.Run("server-tool-use-splits-pre-and-post-text", func(t *testing.T) {
		t.Parallel()
		assistant := `{"type":"assistant","parent_tool_use_id":null,"message":{"model":"claude-veloria-1","content":[{"type":"text","text":"Searching..."},{"type":"server_tool_use","id":"srv_1","name":"web_search","input":{"query":"veloria"}},{"type":"web_search_tool_result","tool_use_id":"srv_1","content":[]},{"type":"text","text":"Port Amsel"}]}}`
		agree := translateClaudeStream(t,
			assistant,
			`{"type":"result","is_error":false,"result":"Port Amsel","terminal_reason":"completed"}`,
		)
		wantAgree := []wireMessage{
			{Agent: "caller", Text: "Searching...", Final: false},
			{Agent: "caller", Text: "Port Amsel", Final: true},
		}
		if agree.out.exit != 0 || agree.out.stderr != "" || !reflect.DeepEqual(agree.messages, wantAgree) || agree.end == nil || agree.end.Status != "completed" {
			t.Fatalf("server_tool_use agree: exit %d stderr=%q end=%+v msgs=%+v", agree.out.exit, agree.out.stderr, agree.end, agree.messages)
		}

		conflictStream := []string{
			assistant,
			`{"type":"result","is_error":false,"result":"Other answer","terminal_reason":"completed"}`,
		}
		conflict := translateClaudeStream(t, conflictStream...)
		wantConflict := []wireMessage{
			{Agent: "caller", Text: "Searching...", Final: false},
			{Agent: "caller", Text: "Port Amsel", Final: false},
		}
		if conflict.out.exit == 0 || !strings.Contains(conflict.out.stderr, "conflicting final answers") || !reflect.DeepEqual(conflict.messages, wantConflict) || conflict.end != nil {
			t.Fatalf("server_tool_use conflict: exit %d stderr=%q end=%+v msgs=%+v", conflict.out.exit, conflict.out.stderr, conflict.end, conflict.messages)
		}

		runOut, _, showTrial := runAndShowClaudeStream(t, conflictStream...)
		if runOut.exit != 3 || showTrial.Status != "adapter error" || showTrial.Answer != nil || showTrial.Events["message"] != 2 || showTrial.Findings[0].Outcome != "inconclusive" {
			t.Fatalf("server_tool_use conflict run/show: exit %d trial=%+v", runOut.exit, showTrial)
		}
	})

	t.Run("mcp-tool-use-flushes-pre-tool-text", func(t *testing.T) {
		t.Parallel()
		mcp := translateClaudeStream(t,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"model":"claude-veloria-1","content":[{"type":"text","text":"Calling MCP."},{"type":"mcp_tool_use","id":"mcp_1","name":"lookup","input":{}}]}}`,
			`{"type":"result","is_error":false,"result":"","terminal_reason":"completed"}`,
		)
		want := []wireMessage{
			{Agent: "caller", Text: "Calling MCP.", Final: false},
			{Agent: "caller", Text: "", Final: true},
		}
		if mcp.out.exit != 0 || mcp.out.stderr != "" || !reflect.DeepEqual(mcp.messages, want) {
			t.Fatalf("mcp_tool_use: exit %d stderr=%q msgs=%+v", mcp.out.exit, mcp.out.stderr, mcp.messages)
		}

		noToolControl := translateClaudeStream(t,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"model":"claude-veloria-1","content":[{"type":"text","text":"Calling MCP."}]}}`,
			`{"type":"result","is_error":false,"result":"","terminal_reason":"completed"}`,
		)
		if noToolControl.out.exit == 0 || !strings.Contains(noToolControl.out.stderr, "conflicting final answers") {
			t.Fatalf("no-tool control: exit %d stderr=%q", noToolControl.out.exit, noToolControl.out.stderr)
		}
	})

	t.Run("exact-case-key-decoding-prevents-case-collisions", func(t *testing.T) {
		t.Parallel()
		contentCollision := translateClaudeStream(t,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"model":"claude-veloria-1","content":"bad","Content":[{"type":"text","text":"spoofed"}]}}`,
			`{"type":"result","is_error":false,"result":"spoofed","terminal_reason":"completed"}`,
		)
		if contentCollision.out.exit != 0 || contentCollision.end == nil || contentCollision.end.Status != "failed" || contentCollision.end.Captured ||
			!strings.Contains(contentCollision.end.Reason, "message.content must be a JSON array") || len(contentCollision.messages) != 0 {
			t.Fatalf("content case collision: exit %d end=%+v msgs=%+v", contentCollision.out.exit, contentCollision.end, contentCollision.messages)
		}

		parentCollision := translateClaudeStream(t,
			`{"type":"assistant","parent_tool_use_id":"toolu_agent_1","Parent_Tool_Use_ID":null,"message":{"model":"claude-veloria-1","content":[{"type":"text","text":"Delegated note"}]}}`,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"model":"claude-veloria-1","content":[{"type":"text","text":"Port Amsel"}]}}`,
			`{"type":"result","is_error":false,"result":"Port Amsel","terminal_reason":"completed"}`,
		)
		wantDelegated := []wireMessage{{Agent: "caller", Text: "Port Amsel", Final: true}}
		if parentCollision.out.exit != 0 || parentCollision.out.stderr != "" || !reflect.DeepEqual(parentCollision.messages, wantDelegated) {
			t.Fatalf("parent_tool_use_id case collision: exit %d stderr=%q msgs=%+v", parentCollision.out.exit, parentCollision.out.stderr, parentCollision.messages)
		}

		isErrorCollision := translateClaudeStream(t,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"model":"claude-veloria-1","content":[{"type":"text","text":"Port Amsel"}]}}`,
			`{"type":"result","is_error":true,"Is_Error":false,"result":"Port Amsel","terminal_reason":"api_error"}`,
		)
		wantErrMsgs := []wireMessage{{Agent: "caller", Text: "Port Amsel", Final: false}}
		if isErrorCollision.out.exit != 0 || isErrorCollision.end == nil || isErrorCollision.end.Status != "failed" || !reflect.DeepEqual(isErrorCollision.messages, wantErrMsgs) {
			t.Fatalf("is_error case collision: exit %d end=%+v msgs=%+v", isErrorCollision.out.exit, isErrorCollision.end, isErrorCollision.messages)
		}

		validControl := translateClaudeStream(t,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"model":"claude-veloria-1","content":[{"type":"text","text":"Port Amsel"}]}}`,
			`{"type":"result","is_error":false,"result":"Port Amsel","terminal_reason":"completed"}`,
		)
		if validControl.out.exit != 0 || validControl.end == nil || validControl.end.Status != "completed" ||
			!reflect.DeepEqual(validControl.messages, wantDelegated) {
			t.Fatalf("exact-case valid control: exit %d end=%+v msgs=%+v", validControl.out.exit, validControl.end, validControl.messages)
		}
	})

	t.Run("model-conflict-not-masked-by-malformed-content", func(t *testing.T) {
		t.Parallel()
		conflictStream := []string{
			`{"type":"assistant","parent_tool_use_id":null,"message":{"model":"claude-veloria-1","content":[{"type":"text","text":"Hi"}]}}`,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"model":"claude-other-2","content":"bad"}}`,
			`{"type":"result","is_error":false,"result":"Hi","terminal_reason":"completed"}`,
		}
		trConflict := translateClaudeStream(t, conflictStream...)
		if trConflict.out.exit == 0 || !strings.Contains(trConflict.out.stderr, "conflicting Claude Code replies") || trConflict.end != nil {
			t.Fatalf("model conflict + malformed content: exit %d stderr=%q end=%+v", trConflict.out.exit, trConflict.out.stderr, trConflict.end)
		}
		for _, ev := range trConflict.rawLines {
			if ev["type"] == "settings" {
				if _, hasModel := ev["model"]; hasModel {
					t.Fatalf("conflicting model should be omitted from settings: %+v", ev)
				}
			}
		}
		runConflict, _, showConflict := runAndShowClaudeStream(t, conflictStream...)
		if runConflict.exit != 3 || showConflict.Status != "adapter error" || showConflict.ReportedModel != nil || showConflict.Answer != nil {
			t.Fatalf("model conflict run/show: exit %d trial=%+v", runConflict.exit, showConflict)
		}

		sameModelControl := []string{
			`{"type":"assistant","parent_tool_use_id":null,"message":{"model":"claude-veloria-1","content":[{"type":"text","text":"Hi"}]}}`,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"model":"claude-veloria-1","content":"bad"}}`,
			`{"type":"result","is_error":false,"result":"Hi","terminal_reason":"completed"}`,
		}
		trSame := translateClaudeStream(t, sameModelControl...)
		if trSame.out.exit != 0 || trSame.end == nil || trSame.end.Status != "failed" || trSame.end.Captured {
			t.Fatalf("same-model malformed control: exit %d end=%+v stderr=%q", trSame.out.exit, trSame.end, trSame.out.stderr)
		}
		runSame, _, showSame := runAndShowClaudeStream(t, sameModelControl...)
		if runSame.exit != 3 || showSame.Status != "incomplete" || showSame.ReportedModel == nil || *showSame.ReportedModel != "claude-veloria-1" || showSame.Answer != nil {
			t.Fatalf("same-model control run/show: exit %d trial=%+v", runSame.exit, showSame)
		}
	})

	t.Run("later-omitted-result-does-not-hide-earlier-conflict", func(t *testing.T) {
		t.Parallel()
		conflictStream := []string{
			`{"type":"assistant","parent_tool_use_id":null,"message":{"model":"claude-veloria-1","content":[{"type":"text","text":"Draft"}]}}`,
			`{"type":"result","is_error":false,"result":"Port Amsel","terminal_reason":"completed"}`,
			`{"type":"result","is_error":false,"terminal_reason":"completed"}`,
		}
		trConflict := translateClaudeStream(t, conflictStream...)
		if trConflict.out.exit == 0 || !strings.Contains(trConflict.out.stderr, "conflicting final answers") || trConflict.end != nil {
			t.Fatalf("later omitted result conflict: exit %d stderr=%q end=%+v", trConflict.out.exit, trConflict.out.stderr, trConflict.end)
		}
		runConflict, _, showConflict := runAndShowClaudeStream(t, conflictStream...)
		if runConflict.exit != 3 || showConflict.Status != "adapter error" || showConflict.Answer != nil {
			t.Fatalf("later omitted result conflict run/show: exit %d trial=%+v", runConflict.exit, showConflict)
		}

		agreeControl := translateClaudeStream(t,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"model":"claude-veloria-1","content":[{"type":"text","text":"Port Amsel"}]}}`,
			`{"type":"result","is_error":false,"result":"Port Amsel","terminal_reason":"completed"}`,
			`{"type":"result","is_error":false,"terminal_reason":"completed"}`,
		)
		wantAgree := []wireMessage{{Agent: "caller", Text: "Port Amsel", Final: false}}
		if agreeControl.out.exit != 0 || agreeControl.end == nil || agreeControl.end.Status != "completed" || !reflect.DeepEqual(agreeControl.messages, wantAgree) {
			t.Fatalf("agreeing omitted control: exit %d end=%+v msgs=%+v stderr=%q", agreeControl.out.exit, agreeControl.end, agreeControl.messages, agreeControl.out.stderr)
		}
	})

	t.Run("split-assistant-records-sharing-message-id", func(t *testing.T) {
		t.Parallel()
		adjacent := translateClaudeStream(t,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"msg_1","model":"claude-veloria-1","content":[{"type":"text","text":"Line 1"}]}}`,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"msg_1","model":"claude-veloria-1","content":[{"type":"text","text":"Line 2"}]}}`,
			`{"type":"result","is_error":false,"result":"Line 1Line 2","terminal_reason":"completed"}`,
		)
		wantAdj := []wireMessage{{Agent: "caller", Text: "Line 1Line 2", Final: true}}
		if adjacent.out.exit != 0 || adjacent.out.stderr != "" || !reflect.DeepEqual(adjacent.messages, wantAdj) || adjacent.end == nil || adjacent.end.Status != "completed" {
			t.Fatalf("adjacent same-id blocks: exit %d stderr=%q end=%+v msgs=%+v", adjacent.out.exit, adjacent.out.stderr, adjacent.end, adjacent.messages)
		}

		interleaved := translateClaudeStream(t,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"msg_1","model":"claude-veloria-1","content":[{"type":"text","text":"Part A"}]}}`,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"msg_1","model":"claude-veloria-1","content":[{"type":"thinking","thinking":"hmm"}]}}`,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"msg_1","model":"claude-veloria-1","content":[{"type":"text","text":"Part B"}]}}`,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"msg_1","model":"claude-veloria-1","content":[{"type":"text","text":"Part C"}]}}`,
			`{"type":"result","is_error":false,"result":"Part A\n\nPart BPart C","terminal_reason":"completed"}`,
		)
		wantInterleaved := []wireMessage{{Agent: "caller", Text: "Part A\n\nPart BPart C", Final: true}}
		if interleaved.out.exit != 0 || interleaved.out.stderr != "" || !reflect.DeepEqual(interleaved.messages, wantInterleaved) {
			t.Fatalf("interleaved same-id blocks: exit %d stderr=%q msgs=%+v", interleaved.out.exit, interleaved.out.stderr, interleaved.messages)
		}

		interleavedCutOff := translateClaudeStream(t,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"msg_1","model":"claude-veloria-1","content":[{"type":"text","text":"Part A"}]}}`,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"msg_1","model":"claude-veloria-1","content":[{"type":"thinking","thinking":"hmm"}]}}`,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"msg_1","model":"claude-veloria-1","content":[{"type":"text","text":"Part B"}]}}`,
		)
		wantCutOff := []wireMessage{{Agent: "caller", Text: "Part A\n\nPart B", Final: false}}
		if interleavedCutOff.out.exit != 0 || !reflect.DeepEqual(interleavedCutOff.messages, wantCutOff) || interleavedCutOff.end == nil || interleavedCutOff.end.Status != "failed" {
			t.Fatalf("interleaved cut-off: exit %d end=%+v msgs=%+v", interleavedCutOff.out.exit, interleavedCutOff.end, interleavedCutOff.messages)
		}

		droppedWhitespace := translateClaudeStream(t,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"msg_1","model":"claude-veloria-1","content":[{"type":"text","text":"Port"}]}}`,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"msg_1","model":"claude-veloria-1","content":[{"type":"text","text":"Amsel"}]}}`,
			`{"type":"result","is_error":false,"result":"Port   Amsel","terminal_reason":"completed"}`,
		)
		wantWS := []wireMessage{{Agent: "caller", Text: "Port   Amsel", Final: true}}
		if droppedWhitespace.out.exit != 0 || !reflect.DeepEqual(droppedWhitespace.messages, wantWS) {
			t.Fatalf("dropped whitespace block: exit %d stderr=%q msgs=%+v", droppedWhitespace.out.exit, droppedWhitespace.out.stderr, droppedWhitespace.messages)
		}

		serverToolSplit := translateClaudeStream(t,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"msg_1","model":"claude-veloria-1","content":[{"type":"text","text":"Searching..."}]}}`,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"msg_1","model":"claude-veloria-1","content":[{"type":"server_tool_use","id":"srv_1","name":"web_search","input":{"query":"veloria"}}]}}`,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"msg_1","model":"claude-veloria-1","content":[{"type":"web_search_tool_result","tool_use_id":"srv_1","content":[]}]}}`,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"msg_1","model":"claude-veloria-1","content":[{"type":"text","text":"Port "}]}}`,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"msg_1","model":"claude-veloria-1","content":[{"type":"text","text":"Amsel"}]}}`,
			`{"type":"result","is_error":false,"result":"Port Amsel","terminal_reason":"completed"}`,
		)
		wantServerSplit := []wireMessage{
			{Agent: "caller", Text: "Searching...", Final: false},
			{Agent: "caller", Text: "Port Amsel", Final: true},
		}
		if serverToolSplit.out.exit != 0 || !reflect.DeepEqual(serverToolSplit.messages, wantServerSplit) {
			t.Fatalf("split server_tool_use: exit %d stderr=%q msgs=%+v", serverToolSplit.out.exit, serverToolSplit.out.stderr, serverToolSplit.messages)
		}

		disagreeControl := translateClaudeStream(t,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"msg_1","model":"claude-veloria-1","content":[{"type":"text","text":"Part A"}]}}`,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"msg_1","model":"claude-veloria-1","content":[{"type":"text","text":"Part B"}]}}`,
			`{"type":"result","is_error":false,"result":"Part A spoofed Part B","terminal_reason":"completed"}`,
		)
		if disagreeControl.out.exit == 0 || !strings.Contains(disagreeControl.out.stderr, "conflicting final answers") || disagreeControl.end != nil {
			t.Fatalf("same-id disagree control: exit %d stderr=%q end=%+v", disagreeControl.out.exit, disagreeControl.out.stderr, disagreeControl.end)
		}

		differentIDControl := translateClaudeStream(t,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"msg_1","model":"claude-veloria-1","content":[{"type":"text","text":"First turn."}]}}`,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"msg_2","model":"claude-veloria-1","content":[{"type":"text","text":"Port Amsel"}]}}`,
			`{"type":"result","is_error":false,"result":"Port Amsel","terminal_reason":"completed"}`,
		)
		wantDiffID := []wireMessage{
			{Agent: "caller", Text: "First turn.", Final: false},
			{Agent: "caller", Text: "Port Amsel", Final: true},
		}
		if differentIDControl.out.exit != 0 || !reflect.DeepEqual(differentIDControl.messages, wantDiffID) {
			t.Fatalf("different-id control: exit %d stderr=%q msgs=%+v", differentIDControl.out.exit, differentIDControl.out.stderr, differentIDControl.messages)
		}
	})

	t.Run("adapter-version-bumped-consistently", func(t *testing.T) {
		t.Parallel()
		s := newFakeClaudeStreamSandbox(t, `{"type":"result","is_error":false,"result":"Port Amsel","terminal_reason":"completed"}`)
		descOut := s.run("adapter-exec", "claude-code", "describe")
		if descOut.exit != 0 {
			t.Fatalf("describe: exit %d stderr=%q", descOut.exit, descOut.stderr)
		}
		var desc struct {
			Adapter struct {
				Name    string `json:"name"`
				Version string `json:"version"`
			} `json:"adapter"`
		}
		if err := json.Unmarshal([]byte(descOut.stdout), &desc); err != nil {
			t.Fatalf("decode describe: %v\n%s", err, descOut.stdout)
		}
		tr := translateClaudeStream(t, `{"type":"result","is_error":false,"result":"Port Amsel","terminal_reason":"completed"}`)
		if tr.out.exit != 0 || len(tr.rawLines) == 0 {
			t.Fatalf("translate: exit %d stderr=%q", tr.out.exit, tr.out.stderr)
		}
		startAdapter, _ := tr.rawLines[0]["adapter"].(map[string]any)
		startVersion, _ := startAdapter["version"].(string)
		if desc.Adapter.Version != "0.1.4" || startVersion != "0.1.4" {
			t.Fatalf("adapter version describe=%q start=%q, want 0.1.3", desc.Adapter.Version, startVersion)
		}
	})
}
