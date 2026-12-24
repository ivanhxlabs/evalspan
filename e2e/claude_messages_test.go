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
			agent, _ := m["agent"].(string)
			text, _ := m["text"].(string)
			final, _ := m["final"].(bool)
			res.messages = append(res.messages, wireMessage{Agent: agent, Text: text, Final: final})
		case "end":
			status, _ := m["status"].(string)
			reason, _ := m["reason"].(string)
			captured, _ := m["captured"].(bool)
			res.end = &wireEnd{Status: status, Reason: reason, Captured: captured}
		}
	}
	return res
}

func runAndShowClaudeStream(t *testing.T, lines ...string) (confirmedOutput, resultTrial, resultTrial) {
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
	streamPath := s.writeFile("stream.jsonl", strings.Join(lines, "\n")+"\n", 0o600)
	s.writeFile("bin/claude", `#!/bin/sh
set -eu
case "$1" in
--version) echo '2.1.352 (Claude Code)'; exit 0 ;;
esac
cat >/dev/null
cat '`+streamPath+`'
`, 0o700)
	env, regRes := s.runJSON("adapter", "register", "claude-replay", evalspanBin, "adapter-exec", "claude-code")
	if regRes.exit != 0 || !env.OK {
		t.Fatalf("register claude-replay: exit %d\n%s\n%s", regRes.exit, regRes.stdout, regRes.stderr)
	}
	suitePath := s.writeSuite("evals/geo.json", claudeSuite)
	planPath := s.writePlan("plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": `+strconv.Quote(suitePath)+`}},
  "targets": {"claude": {"adapter": "claude-replay", "model": "claude-veloria-1"}}
}`)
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
		if _, err := os.Stat("/bin/zsh"); os.IsNotExist(err) {
			if _, err := os.Stat("/usr/bin/zsh"); os.IsNotExist(err) {
				t.Skip("zsh isn't installed")
			}
		}
		s := newSandbox(t)
		bin := filepath.Join(s.dir, "bin")
		s.env["PATH"] = bin + ":/usr/bin:/bin"
		s.env["TMPDIR"] = neutralTemp(t)
		stream := []string{
			`{"type":"system","subtype":"init","tools":["Read"],"skills":[],"permissionMode":"dontAsk","invokedSkills":[]}`,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"model":"claude-veloria-1","content":[{"type":"text","text":"Checking file."}]}}`,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"model":"claude-veloria-1","content":[{"type":"tool_use","id":"toolu_1","name":"Read","input":{"file_path":"a.txt"}}]}}`,
			`{"type":"user","parent_tool_use_id":null,"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"Port Amsel"}]}}`,
			`{"type":"assistant","parent_tool_use_id":null,"message":{"model":"claude-veloria-1","content":[{"type":"text","text":"Port Amsel"}]}}`,
			`{"type":"result","is_error":false,"result":"Port Amsel","terminal_reason":"completed","usage":{"input_tokens":7,"output_tokens":4},"total_cost_usd":0.01}`,
		}
		streamPath := s.writeFile("stream.jsonl", strings.Join(stream, "\n")+"\n", 0o600)
		s.writeFile("bin/claude", `#!/bin/sh
set -eu
case "$1" in
--version) echo '2.1.352 (Claude Code)'; exit 0 ;;
esac
cat >/dev/null
cat '`+streamPath+`'
`, 0o700)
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

func TestClaudeCodeCallerMessagesStrictContentDecoding(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		content string
	}{
		{"null-content", `null`},
		{"string-content", `"plain text"`},
		{"object-content", `{"type":"text","text":"Port Amsel"}`},
		{"number-content", `42`},
		{"string-entry", `["Port Amsel"]`},
		{"null-entry", `[null]`},
		{"number-entry", `[123]`},
		{"text-block-missing-text", `[{"type":"text"}]`},
		{"text-block-null-text", `[{"type":"text","text":null}]`},
		{"text-block-number-text", `[{"type":"text","text":123}]`},
		{"text-block-wrong-case-text", `[{"type":"text","Text":"Port Amsel"}]`},
		{"block-number-type", `[{"type":123}]`},
		{"block-null-type", `[{"type":null}]`},
		{"block-missing-type", `[{"text":"Port Amsel"}]`},
		{"block-wrong-case-type", `[{"Type":"text","text":"Port Amsel"}]`},
		{"block-empty-type", `[{"type":""}]`},
	} {
		t.Run("reject-"+tc.name, func(t *testing.T) {
			t.Parallel()
			stream := []string{
				`{"type":"assistant","parent_tool_use_id":null,"message":{"model":"claude-veloria-1","content":` + tc.content + `}}`,
				`{"type":"result","is_error":false,"result":"Port Amsel","terminal_reason":"completed"}`,
			}
			tr := translateClaudeStream(t, stream...)
			if tr.out.exit != 0 || tr.end == nil || tr.end.Status != "failed" || tr.end.Captured {
				t.Fatalf("malformed %s should fail stream cleanly: exit %d end=%+v stderr=%q", tc.name, tr.out.exit, tr.end, tr.out.stderr)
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
		if runOut.exit != 3 || showTrial.Status != "incomplete" || showTrial.Answer != nil || showTrial.Findings[0].Outcome != "inconclusive" {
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
		if _, err := os.Stat("/bin/zsh"); os.IsNotExist(err) {
			if _, err := os.Stat("/usr/bin/zsh"); os.IsNotExist(err) {
				t.Skip("zsh isn't installed")
			}
		}
		s := newSandbox(t)
		bin := filepath.Join(s.dir, "bin")
		s.env["PATH"] = bin + ":/usr/bin:/bin"
		s.env["TMPDIR"] = neutralTemp(t)
		readyFile := filepath.Join(s.dir, "emitted")
		s.writeFile("bin/claude", `#!/bin/sh
set -eu
case "$1" in
--version) echo '2.1.352 (Claude Code)'; exit 0 ;;
esac
cat >/dev/null
echo '{"type":"assistant","parent_tool_use_id":null,"message":{"model":"claude-veloria-1","content":[{"type":"text","text":"Working before stop."}]}}'
touch '`+readyFile+`'
trap 'exit 0' TERM
sleep 15
`, 0o700)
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
