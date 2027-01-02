package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestNativeCaseAcceptsPluginEvalsFieldsAndDefaults(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	binDir := s.dir + "/fakebin"
	s.writeFile("fakebin/claude", `#!/bin/sh
case "$1" in
--version) echo "2.1.352 (Claude Code)"; exit 0 ;;
auth) echo '{"loggedIn":true,"authMethod":"claude.ai","subscriptionType":"pro","apiProvider":"firstParty"}'; exit 0 ;;
*) exit 2 ;;
esac
`, 0o700)
	s.env["PATH"] = binDir + ":/usr/bin:/bin"
	s.writeHome(".claude/.credentials.json", `{}`)
	s.writeFile("evals/refdocs/guide.txt", "Guide text\n", 0o600)
	s.writeFile("evals/refdocs/sub/extra.txt", "Extra\n", 0o600)
	s.writeFile("evals/single-file.txt", "Not a folder\n", 0o600)
	s.writeFile("evals/private-dir/answer.txt", "Private\n", 0o600)
	s.writeFile("outside/file.txt", "Outside\n", 0o600)

	planPath := s.writePlan("plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
  "targets": {"claude": {"adapter": "claude-code", "model": "claude-veloria-1"}},
  "policy": {"privateFiles": ["evals/private-dir/answer.txt"]}
}`)

	s.writeSuite("evals/geo.json", `{
  "version": 1,
  "evals": [
    {
      "id": 7,
      "name": "full-case",
      "prompt": "What is the capital of Veloria?",
      "append_system_prompt": "Answer in one short sentence.",
      "allowed_tools": ["Read", "Grep"],
      "disallowed_tools": ["Bash", "Edit"],
      "env": {"EVAL_REGION": "private-region-value", "EVAL_EMPTY": ""},
      "add_dirs": ["refdocs"],
      "runs": 2,
      "max_turns": 4,
      "timeout_seconds": 45,
      "checks": [{"name": "names-capital", "type": "regex", "pattern": "Port Amsel"}]
    },
    {
      "id": 8,
      "name": "defaults-case",
      "prompt": "Name the river of Veloria.",
      "checks": [{"name": "names-river", "type": "regex", "pattern": "River Orin"}]
    }
  ]
}`)

	env, res := s.runJSON("preview", planPath)
	if res.exit != 0 || !env.OK {
		t.Fatalf("native preview: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
	}
	var p struct {
		Cases []struct {
			Case               string    `json:"case"`
			Trials             int       `json:"trials"`
			TrialsSource       string    `json:"trialsSource"`
			MaxTurns           *int      `json:"maxTurns"`
			MaxTurnsSource     string    `json:"maxTurnsSource"`
			TimeoutSeconds     *int      `json:"timeoutSeconds"`
			TimeoutSource      string    `json:"timeoutSource"`
			AllowedTools       *[]string `json:"allowedTools"`
			DisallowedTools    []string  `json:"disallowedTools"`
			AppendSystemPrompt string    `json:"appendSystemPrompt"`
			AddDirs            []string  `json:"addDirs"`
			EnvNames           []string  `json:"env"`
		} `json:"cases"`
		Blockers []struct {
			Case   string `json:"case"`
			Target string `json:"target"`
			Field  string `json:"field"`
		} `json:"blockers"`
	}
	decodeData(t, env, &p)
	if len(p.Blockers) != 0 {
		t.Fatalf("unexpected blockers on claude-code: %+v", p.Blockers)
	}
	if len(p.Cases) != 2 {
		t.Fatalf("got %d cases, want 2", len(p.Cases))
	}
	full := p.Cases[0]
	plain := s.run("preview", planPath)
	if !slices.Equal(full.EnvNames, []string{"EVAL_EMPTY", "EVAL_REGION"}) || len(p.Cases[1].EnvNames) != 0 ||
		plain.exit != 0 || !strings.Contains(plain.stdout, "EVAL_EMPTY, EVAL_REGION") ||
		strings.Contains(res.stdout+res.stderr+plain.stdout+plain.stderr, "private-region-value") {
		t.Fatalf("preview should show only the configured environment names: %s\n%s", res.stdout, plain.stdout)
	}
	if full.Trials != 2 || full.TrialsSource != "case" ||
		full.MaxTurns == nil || *full.MaxTurns != 4 || full.MaxTurnsSource != "case" ||
		full.TimeoutSeconds == nil || *full.TimeoutSeconds != 45 || full.TimeoutSource != "case" ||
		full.AppendSystemPrompt != "Answer in one short sentence." ||
		full.AllowedTools == nil || !slices.Equal(*full.AllowedTools, []string{"Read", "Grep"}) ||
		!slices.Equal(full.DisallowedTools, []string{"Bash", "Edit"}) ||
		!slices.Equal(full.AddDirs, []string{"refdocs"}) {
		t.Fatalf("full case = %+v", full)
	}
	def := p.Cases[1]
	if def.Trials != 1 || def.TrialsSource != "default" ||
		def.MaxTurns != nil || def.MaxTurnsSource != "" ||
		def.TimeoutSeconds == nil || *def.TimeoutSeconds != 600 || def.TimeoutSource != "default" ||
		def.AllowedTools != nil || len(def.DisallowedTools) != 0 ||
		def.AppendSystemPrompt != "" || len(def.AddDirs) != 0 {
		t.Fatalf("default case = %+v", def)
	}

	planWithLimit := s.writePlan("plan-limit.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
  "targets": {"claude": {"adapter": "claude-code", "model": "claude-veloria-1"}},
  "limits": {"attemptSeconds": 90},
  "policy": {"privateFiles": ["evals/private-dir/answer.txt"]}
}`)
	envLim, resLim := s.runJSON("preview", planWithLimit)
	if resLim.exit != 0 || !envLim.OK {
		t.Fatalf("plan attemptSeconds preview: exit %d\n%s%s", resLim.exit, resLim.stdout, resLim.stderr)
	}
	var pLim struct {
		Cases []struct {
			Case           string `json:"case"`
			TimeoutSeconds *int   `json:"timeoutSeconds"`
			TimeoutSource  string `json:"timeoutSource"`
		} `json:"cases"`
	}
	decodeData(t, envLim, &pLim)
	if len(pLim.Cases) != 2 ||
		pLim.Cases[0].TimeoutSeconds == nil || *pLim.Cases[0].TimeoutSeconds != 45 || pLim.Cases[0].TimeoutSource != "case" ||
		pLim.Cases[1].TimeoutSeconds == nil || *pLim.Cases[1].TimeoutSeconds != 90 || pLim.Cases[1].TimeoutSource != "plan" {
		t.Fatalf("plan attemptSeconds cases = %+v", pLim.Cases)
	}

	for _, bad := range []struct{ name, limits, code, want string }{
		{"attemptSeconds zero", `{"attemptSeconds": 0}`, "plan_invalid", "attemptSeconds"},
		{"attemptSeconds negative", `{"attemptSeconds": -5}`, "plan_invalid", "attemptSeconds"},
		{"attemptSeconds null", `{"attemptSeconds": null}`, "plan_invalid", "attemptSeconds"},
		{"attemptSeconds too large", `{"attemptSeconds": 31536001}`, "plan_invalid", "attemptSeconds"},
		{"limits null", `null`, "plan_invalid", "limits"},
		{"unbuilt concurrency", `{"attemptSeconds": 90, "concurrency": 2}`, "plan_setting_not_built", "concurrency"},
	} {
		bp := s.writePlan("bad-lim.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
  "targets": {"claude": {"adapter": "claude-code", "model": "claude-veloria-1"}},
  "limits": `+bad.limits+`
}`)
		bEnv, bRes := s.runJSON("preview", bp)
		expectError(t, bEnv, bRes, 2, bad.code)
		if !strings.Contains(bEnv.Error.Message, bad.want) {
			t.Errorf("%s: message %q doesn't name %q", bad.name, bEnv.Error.Message, bad.want)
		}
	}

	controls := []struct {
		name, field, code, want string
	}{
		{"max_turns zero", `"max_turns": 0`, "case_invalid", "max_turns"},
		{"max_turns over 200", `"max_turns": 201`, "case_invalid", "max_turns"},
		{"max_turns null", `"max_turns": null`, "case_invalid", "max_turns"},
		{"timeout_seconds zero", `"timeout_seconds": 0`, "case_invalid", "timeout_seconds"},
		{"timeout_seconds over 3600", `"timeout_seconds": 3601`, "case_invalid", "timeout_seconds"},
		{"timeout_seconds null", `"timeout_seconds": null`, "case_invalid", "timeout_seconds"},
		{"append_system_prompt null", `"append_system_prompt": null`, "case_invalid", "append_system_prompt"},
		{"append_system_prompt nul", `"append_system_prompt": "a\u0000b"`, "case_invalid", "append_system_prompt"},
		{"disallowed_tools blank", `"disallowed_tools": [" "]`, "case_invalid", "disallowed_tools"},
		{"disallowed_tools null", `"disallowed_tools": null`, "case_invalid", "disallowed_tools"},
		{"env non-eval", `"env": {"REGION": "north"}`, "case_invalid", "REGION"},
		{"add_dirs file", `"add_dirs": ["single-file.txt"]`, "case_invalid", "single-file.txt"},
		{"add_dirs escape", `"add_dirs": ["../outside"]`, "case_invalid", "outside"},
		{"add_dirs missing", `"add_dirs": ["no-such-dir"]`, "case_invalid", "no-such-dir"},
		{"add_dirs overlap", `"add_dirs": ["refdocs", "refdocs/sub"]`, "case_invalid", "refdocs"},
		{"add_dirs private", `"add_dirs": ["private-dir"]`, "case_needs_private_file", "answer.txt"},
		{"add_dirs null", `"add_dirs": null`, "case_invalid", "add_dirs"},
	}
	for _, tc := range controls {
		s.writeSuite("evals/geo.json", strings.Replace(oneCaseSuite, `"id": 7,`, `"id": 7, `+tc.field+`,`, 1))
		badEnv, badRes := s.runJSON("preview", planPath)
		expectError(t, badEnv, badRes, 2, tc.code)
		if !strings.Contains(badEnv.Error.Message, tc.want) {
			t.Errorf("%s: message %q doesn't name %q", tc.name, badEnv.Error.Message, tc.want)
		}
	}
}

func claudeRequestTools(t *testing.T, body json.RawMessage) []string {
	t.Helper()
	var req struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		t.Fatalf("decode claude request: %v", err)
	}
	out := make([]string, 0, len(req.Tools))
	for _, tool := range req.Tools {
		if tool.Name == "DeferredToolPlaceholder" {
			continue
		}
		out = append(out, tool.Name)
	}
	return out
}

func claudeToolResults(t *testing.T, body json.RawMessage) string {
	t.Helper()
	var req struct {
		Messages []struct {
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		t.Fatalf("decode claude messages: %v", err)
	}
	var out strings.Builder
	for _, m := range req.Messages {
		var blocks []struct {
			Type    string          `json:"type"`
			Content json.RawMessage `json:"content"`
		}
		if json.Unmarshal(m.Content, &blocks) != nil {
			continue
		}
		for _, b := range blocks {
			if b.Type == "tool_result" {
				out.Write(b.Content)
				out.WriteByte('\n')
			}
		}
	}
	return out.String()
}

func claudeRequestSystem(t *testing.T, body json.RawMessage) string {
	t.Helper()
	var req struct {
		System []struct {
			Text string `json:"text"`
		} `json:"system"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		t.Fatalf("decode claude system: %v", err)
	}
	var blocks []string
	for _, block := range req.System {
		blocks = append(blocks, block.Text)
	}
	return strings.Join(blocks, "\n")
}

func responsesRequestTools(t *testing.T, body json.RawMessage) []string {
	t.Helper()
	type toolDecl struct {
		Type  string `json:"type"`
		Name  string `json:"name"`
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	var req struct {
		Tools []toolDecl `json:"tools"`
		Input []struct {
			Type  string     `json:"type"`
			Tools []toolDecl `json:"tools"`
		} `json:"input"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		t.Fatalf("decode responses request: %v", err)
	}
	var out []string
	collect := func(list []toolDecl) {
		for _, tool := range list {
			if tool.Name != "" {
				out = append(out, tool.Name)
			}
			for _, child := range tool.Tools {
				if child.Name != "" {
					out = append(out, child.Name)
				}
			}
		}
	}
	collect(req.Tools)
	for _, item := range req.Input {
		if item.Type == "additional_tools" {
			collect(item.Tools)
		}
	}
	return out
}

func responsesDeveloperText(t *testing.T, body json.RawMessage) string {
	t.Helper()
	var req struct {
		Instructions string `json:"instructions"`
		Input        []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"input"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		t.Fatalf("decode responses instructions: %v", err)
	}
	var out strings.Builder
	if req.Instructions != "" {
		out.WriteString(req.Instructions)
		out.WriteByte('\n')
	}
	for _, item := range req.Input {
		if item.Role != "developer" && item.Role != "system" {
			continue
		}
		var text string
		if json.Unmarshal(item.Content, &text) == nil {
			out.WriteString(text)
			out.WriteByte('\n')
			continue
		}
		var parts []struct {
			Text string `json:"text"`
		}
		if json.Unmarshal(item.Content, &parts) == nil {
			for _, p := range parts {
				out.WriteString(p.Text)
				out.WriteByte('\n')
			}
		}
	}
	return out.String()
}

func responsesToolOutputs(t *testing.T, body json.RawMessage) string {
	t.Helper()
	var req struct {
		Input []struct {
			Type   string          `json:"type"`
			Output json.RawMessage `json:"output"`
		} `json:"input"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		t.Fatalf("decode responses tool outputs: %v", err)
	}
	var out strings.Builder
	for _, item := range req.Input {
		if item.Type == "function_call_output" || item.Type == "custom_tool_call_output" {
			out.Write(item.Output)
			out.WriteByte('\n')
		}
	}
	return out.String()
}

func TestAppendedInstructionsReachModelOnAllThreeHarnesses(t *testing.T) {
	t.Parallel()

	t.Run("claude-code", func(t *testing.T) {
		t.Parallel()
		w := newClaudeWorld(t, false, "--reply", "Port Amsel")
		planPath := w.writePlan("plan.json", claudePlan("evals/geo.json", ""))

		const marker = "- MARK-claude-append-42"
		w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "append_system_prompt": "`+marker+`",`, 1))
		res := w.runAnswering("y\n", "--json", "1", "run", planPath)
		if res.exit != 0 {
			t.Fatalf("claude with append_system_prompt: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
		}
		calls := w.service.modelCalls()
		if len(calls) != 1 {
			t.Fatalf("got %d model calls, want 1", len(calls))
		}
		sys := claudeRequestSystem(t, calls[0].Body)
		if !strings.Contains(sys, marker) {
			t.Errorf("claude system prompt missing appended instructions %q", marker)
		}

		w.writeSuite("evals/geo.json", claudeSuite)
		ctrl := w.runAnswering("y\n", "--json", "1", "run", planPath)
		if ctrl.exit != 0 {
			t.Fatalf("claude control: exit %d\n%s%s", ctrl.exit, ctrl.stdout, ctrl.stderr)
		}
		ctrlCalls := w.service.modelCalls()[len(calls):]
		if len(ctrlCalls) != 1 {
			t.Fatalf("control got %d model calls, want 1", len(ctrlCalls))
		}
		ctrlSys := claudeRequestSystem(t, ctrlCalls[0].Body)
		if strings.Contains(ctrlSys, marker) {
			t.Errorf("control unexpectedly contained appended marker %q", marker)
		}
		var instruction string
		for line := range strings.Lines(ctrlSys) {
			if strings.HasPrefix(line, "You are ") && len(strings.Fields(line)) >= 15 {
				instruction = strings.TrimSpace(line)
				break
			}
		}
		if instruction == "" || !strings.Contains(sys, instruction) {
			t.Error("appended request must retain Claude's base instruction from the control")
		}
	})

	t.Run("pi", func(t *testing.T) {
		t.Parallel()
		w := newPiWorld(t, "--reply", "Port Amsel")
		w.writeFile("README.md", "PRIVATE-WORKSPACE-FILE-CONTENT\n", 0o600)

		const marker = "MARK-pi-append-42"
		w.writeSuite("geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "append_system_prompt": "`+marker+`",`, 1))
		res := w.runAnswering("y\n", "--json", "1", "run", w.plan)
		if res.exit != 0 {
			t.Fatalf("pi with append_system_prompt: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
		}
		calls := w.service.modelCalls()
		if len(calls) != 1 {
			t.Fatalf("got %d model calls, want 1", len(calls))
		}
		dev := responsesDeveloperText(t, calls[0].Body)
		if !strings.Contains(dev, marker) {
			t.Errorf("pi instructions missing appended marker %q", marker)
		}
		if !strings.Contains(dev, "coding assistant running inside pi") {
			t.Errorf("pi base instructions appear replaced: %.300s", dev)
		}

		w.writeSuite("geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "files": ["README.md"], "append_system_prompt": "README.md",`, 1))
		pathRes := w.runAnswering("y\n", "--json", "1", "run", w.plan)
		if pathRes.exit != 0 {
			t.Fatalf("pi path-like append_system_prompt: exit %d\n%s%s", pathRes.exit, pathRes.stdout, pathRes.stderr)
		}
		pathCalls := w.service.modelCalls()[len(calls):]
		if len(pathCalls) != 1 {
			t.Fatalf("path-like test got %d model calls, want 1", len(pathCalls))
		}
		pathDev := responsesDeveloperText(t, pathCalls[0].Body)
		if !strings.Contains(pathDev, "README.md") || strings.Contains(pathDev, "PRIVATE-WORKSPACE-FILE-CONTENT") {
			t.Errorf("pi misread path-like append_system_prompt as a file: %.400s", pathDev)
		}

		w.writeSuite("geo.json", claudeSuite)
		ctrl := w.runAnswering("y\n", "--json", "1", "run", w.plan)
		if ctrl.exit != 0 {
			t.Fatalf("pi control: exit %d\n%s%s", ctrl.exit, ctrl.stdout, ctrl.stderr)
		}
		ctrlCalls := w.service.modelCalls()[len(calls)+len(pathCalls):]
		if len(ctrlCalls) != 1 {
			t.Fatalf("control got %d model calls, want 1", len(ctrlCalls))
		}
		ctrlDev := responsesDeveloperText(t, ctrlCalls[0].Body)
		if strings.Contains(ctrlDev, marker) {
			t.Errorf("pi control unexpectedly contained marker %q", marker)
		}
		if !strings.Contains(ctrlDev, "coding assistant running inside pi") {
			t.Errorf("pi control missing base instructions: %.300s", ctrlDev)
		}
	})

	t.Run("codex-cli", func(t *testing.T) {
		t.Parallel()
		w := newCodexWorld(t, false, "--reply", "Port Amsel")
		planPath := w.writePlan("plan.json", codexPlan("evals/geo.json", ""))

		const marker = "MARK-codex-append-42"
		w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "append_system_prompt": "`+marker+`",`, 1))
		res := w.runAnswering("y\n", "--json", "1", "run", planPath)
		if res.exit != 0 {
			t.Fatalf("codex with append_system_prompt: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
		}
		calls := w.service.modelCalls()
		if len(calls) != 1 {
			t.Fatalf("got %d model calls, want 1", len(calls))
		}
		dev := responsesDeveloperText(t, calls[0].Body)
		if !strings.Contains(dev, "Codex CLI") {
			t.Errorf("codex base instructions appear replaced: %.300s", dev)
		}
		if !strings.Contains(dev, marker) {
			t.Errorf("codex developer messages missing %q", marker)
		}

		w.writeSuite("evals/geo.json", claudeSuite)
		ctrl := w.runAnswering("y\n", "--json", "1", "run", planPath)
		if ctrl.exit != 0 {
			t.Fatalf("codex control: exit %d\n%s%s", ctrl.exit, ctrl.stdout, ctrl.stderr)
		}
		ctrlCalls := w.service.modelCalls()[len(calls):]
		ctrlDev := responsesDeveloperText(t, ctrlCalls[0].Body)
		if len(ctrlCalls) != 1 || strings.Contains(ctrlDev, marker) || !strings.Contains(ctrlDev, "Codex CLI") {
			t.Errorf("codex control unexpected: calls=%d hasMarker=%t hasBase=%t", len(ctrlCalls), strings.Contains(ctrlDev, marker), strings.Contains(ctrlDev, "Codex CLI"))
		}
	})
}

func TestToolAllowlistAndDisallowedToolsOnAllThreeHarnesses(t *testing.T) {
	t.Parallel()

	t.Run("claude-code", func(t *testing.T) {
		t.Parallel()
		w := newClaudeWorld(t, false, "--reply", "Port Amsel")
		planPath := w.writePlan("plan.json", claudePlan("evals/geo.json", ""))

		w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "allowed_tools": ["Read", "Grep"], "disallowed_tools": ["Grep"],`, 1))
		pv := mustPreview(t, w.sandbox, planPath)
		var preview struct {
			Targets []struct {
				ToolsGranted string `json:"toolsGranted"`
			} `json:"targets"`
		}
		decodeData(t, pv, &preview)
		if preview.Targets[0].ToolsGranted != "Read in Claude Code's sandbox" {
			t.Fatalf("claude preview toolsGranted = %q", preview.Targets[0].ToolsGranted)
		}
		res := w.runAnswering("y\n", "--json", "1", "run", planPath)
		if res.exit != 0 {
			t.Fatalf("claude Read-only run: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
		}
		calls := w.service.modelCalls()
		tools := claudeRequestTools(t, calls[0].Body)
		if !slices.Equal(tools, []string{"Read"}) {
			t.Errorf("claude offered tools = %v, want [Read]", tools)
		}

		w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "allowed_tools": [],`, 1))
		pvEmpty := mustPreview(t, w.sandbox, planPath)
		decodeData(t, pvEmpty, &preview)
		if preview.Targets[0].ToolsGranted != "" {
			t.Fatalf("claude empty allowed_tools toolsGranted = %q, want empty", preview.Targets[0].ToolsGranted)
		}
		resEmpty := w.runAnswering("y\n", "--json", "1", "run", planPath)
		if resEmpty.exit != 0 {
			t.Fatalf("claude empty allowed_tools run: exit %d\n%s%s", resEmpty.exit, resEmpty.stdout, resEmpty.stderr)
		}
		emptyCalls := w.service.modelCalls()[len(calls):]
		if got := claudeRequestTools(t, emptyCalls[0].Body); len(got) != 0 {
			t.Errorf("claude empty allowed_tools offered %v, want []", got)
		}

		w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "allowed_tools": ["Write"],`, 1))
		resWrite := w.runAnswering("y\n", "--json", "1", "run", planPath)
		if resWrite.exit != 0 {
			t.Fatalf("claude Write-only run: exit %d\n%s%s", resWrite.exit, resWrite.stdout, resWrite.stderr)
		}
		writeCalls := w.service.modelCalls()[len(calls)+len(emptyCalls):]
		if got := claudeRequestTools(t, writeCalls[0].Body); !slices.Equal(got, []string{"Write"}) {
			t.Errorf("claude Write-only offered %v, want [Write]", got)
		}

		w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "allowed_tools": ["Edit"],`, 1))
		resEdit := w.runAnswering("y\n", "--json", "1", "run", planPath)
		if resEdit.exit != 0 {
			t.Fatalf("claude Edit-only run: exit %d\n%s%s", resEdit.exit, resEdit.stdout, resEdit.stderr)
		}
		editCalls := w.service.modelCalls()[len(calls)+len(emptyCalls)+len(writeCalls):]
		if got := claudeRequestTools(t, editCalls[0].Body); !slices.Equal(got, []string{"Edit"}) {
			t.Errorf("claude Edit-only offered %v, want [Edit]", got)
		}

		w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "disallowed_tools": ["Bash", "Edit"],`, 1))
		resDeny := w.runAnswering("y\n", "--json", "1", "run", planPath)
		if resDeny.exit != 0 {
			t.Fatalf("claude disallowed_tools run: exit %d\n%s%s", resDeny.exit, resDeny.stdout, resDeny.stderr)
		}
		denyCalls := w.service.modelCalls()[len(calls)+len(emptyCalls)+len(writeCalls)+len(editCalls):]
		denyTools := claudeRequestTools(t, denyCalls[0].Body)
		if slices.Contains(denyTools, "Bash") || slices.Contains(denyTools, "Edit") || !slices.Contains(denyTools, "Read") {
			t.Errorf("claude disallowed_tools offered %v, want Read without Bash/Edit", denyTools)
		}
	})

	t.Run("claude-code-scoped-bash", func(t *testing.T) {
		t.Parallel()
		turns := filepath.Join(t.TempDir(), "turns.json")
		if err := os.WriteFile(turns, []byte(`[[{"id":"toolu_ok","name":"Bash","input":{"command":"git --version"}},{"id":"toolu_no","name":"Bash","input":{"command":"touch should_not_exist.txt && echo SHOULD_BE_REFUSED"}}]]`), 0o600); err != nil {
			t.Fatal(err)
		}
		w := newClaudeWorld(t, false, "--reply", "Port Amsel", "--tool-calls", turns)
		planPath := w.writePlan("plan.json", claudePlan("evals/geo.json", ""))
		w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "allowed_tools": ["Bash(git *)", "Bash(/bin/sh *)", "Read"],`, 1))
		res := w.runAnswering("y\n", "--json", "1", "run", planPath)
		if res.exit != 0 {
			t.Fatalf("claude scoped Bash(git *) run: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
		}
		calls := w.service.modelCalls()
		if len(calls) < 2 {
			t.Fatalf("expected 2 model calls, got %d", len(calls))
		}
		if got := claudeRequestTools(t, calls[0].Body); !slices.Equal(got, []string{"Bash", "Read"}) {
			t.Errorf("claude scoped Bash offered %v, want [Bash Read]", got)
		}
		results := claudeToolResults(t, calls[1].Body)
		if !strings.Contains(results, "git version") {
			t.Errorf("allowed git --version did not run:\n%s", results)
		}
		if strings.Contains(results, "SHOULD_BE_REFUSED") {
			t.Errorf("disallowed echo command ran despite scoped Bash rules:\n%s", results)
		}
	})

	t.Run("claude-code-scoped-file-tool-confined", func(t *testing.T) {
		t.Parallel()
		outsideDir := t.TempDir()
		outsideFile := filepath.Join(outsideDir, "outside-note.txt")
		if err := os.WriteFile(outsideFile, []byte("OUTSIDE-MARKER-8811\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		turns := filepath.Join(t.TempDir(), "turns.json")
		if err := os.WriteFile(turns, []byte(`[[{"id":"toolu_out","name":"Read","input":{"file_path":`+asJSON(outsideFile)+`}},{"id":"toolu_in","name":"Read","input":{"file_path":"in-work.txt"}}]]`), 0o600); err != nil {
			t.Fatal(err)
		}
		w := newClaudeWorld(t, false, "--reply", "Port Amsel", "--tool-calls", turns)
		w.writeFile("evals/in-work.txt", "INSIDE-MARKER-7722\n", 0o600)
		planPath := w.writePlan("plan.json", claudePlan("evals/geo.json", ""))
		w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "files": ["in-work.txt"], "allowed_tools": [`+asJSON("Read(/"+outsideDir+"/**)")+`],`, 1))
		res := w.runAnswering("y\n", "--json", "1", "run", planPath)
		if res.exit != 0 {
			t.Fatalf("claude scoped Read run: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
		}
		calls := w.service.modelCalls()
		if len(calls) < 2 {
			t.Fatalf("expected 2 model calls, got %d", len(calls))
		}
		results := claudeToolResults(t, calls[1].Body)
		if strings.Contains(results, "OUTSIDE-MARKER-8811") {
			t.Errorf("scoped Read rule bypassed trial-folder confinement:\n%s", results)
		}
		if !strings.Contains(results, "INSIDE-MARKER-7722") {
			t.Errorf("workspace Read control did not succeed:\n%s", results)
		}
	})

	t.Run("pi", func(t *testing.T) {
		t.Parallel()
		w := newPiWorld(t, "--reply", "Port Amsel")

		w.writeSuite("geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "allowed_tools": ["Read", "Edit"],`, 1))
		resAllow := w.runAnswering("y\n", "--json", "1", "run", w.plan)
		if resAllow.exit != 0 {
			t.Fatalf("pi Read+Edit control run: exit %d\n%s%s", resAllow.exit, resAllow.stdout, resAllow.stderr)
		}
		allowCalls := w.service.modelCalls()
		if got := responsesRequestTools(t, allowCalls[0].Body); !slices.Equal(got, []string{"read", "edit"}) {
			t.Errorf("pi Read+Edit control offered tools = %v, want [read edit]", got)
		}

		w.writeSuite("geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "allowed_tools": ["Read", "Edit"], "disallowed_tools": ["Edit"],`, 1))
		pv := mustPreview(t, w.sandbox, w.plan)
		var preview struct {
			Targets []struct {
				ToolsGranted string `json:"toolsGranted"`
			} `json:"targets"`
		}
		decodeData(t, pv, &preview)
		if preview.Targets[0].ToolsGranted != "read in Pi (no sandbox)" {
			t.Fatalf("pi preview toolsGranted = %q", preview.Targets[0].ToolsGranted)
		}
		res := w.runAnswering("y\n", "--json", "1", "run", w.plan)
		if res.exit != 0 {
			t.Fatalf("pi Read-only run: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
		}
		calls := w.service.modelCalls()[len(allowCalls):]
		if got := responsesRequestTools(t, calls[0].Body); !slices.Equal(got, []string{"read"}) {
			t.Errorf("pi offered tools = %v, want [read]", got)
		}

		w.writeSuite("geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "allowed_tools": [],`, 1))
		resEmpty := w.runAnswering("y\n", "--json", "1", "run", w.plan)
		if resEmpty.exit != 0 {
			t.Fatalf("pi empty allowed_tools run: exit %d\n%s%s", resEmpty.exit, resEmpty.stdout, resEmpty.stderr)
		}
		emptyCalls := w.service.modelCalls()[len(allowCalls)+len(calls):]
		if got := responsesRequestTools(t, emptyCalls[0].Body); len(got) != 0 {
			t.Errorf("pi empty allowed_tools offered %v, want []", got)
		}
	})

	t.Run("codex-cli", func(t *testing.T) {
		t.Parallel()
		w := newCodexWorld(t, false, "--reply", "Port Amsel", "--command", "(echo X > ro-probe.txt) 2>/dev/null && echo WRITE_OK || echo WRITE_BLOCKED")
		planPath := w.writePlan("plan.json", codexPlan("evals/geo.json", ""))

		w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "allowed_tools": ["Read"],`, 1))
		pv := mustPreview(t, w.sandbox, planPath)
		var preview struct {
			Targets []struct {
				ToolsGranted string `json:"toolsGranted"`
			} `json:"targets"`
		}
		decodeData(t, pv, &preview)
		if !strings.Contains(preview.Targets[0].ToolsGranted, "no tool allowlist") || !strings.Contains(preview.Targets[0].ToolsGranted, "read-only") {
			t.Fatalf("codex read-only preview toolsGranted = %q", preview.Targets[0].ToolsGranted)
		}
		resRO := w.runAnswering("y\n", "--json", "1", "run", planPath)
		if resRO.exit != 0 {
			t.Fatalf("codex Read-only run: exit %d\n%s%s", resRO.exit, resRO.stdout, resRO.stderr)
		}
		callsRO := w.service.modelCalls()
		roTools := responsesRequestTools(t, callsRO[0].Body)
		if !slices.Contains(roTools, "exec_command") && !slices.Contains(roTools, "shell_command") {
			t.Errorf("codex Read-only expected shell tool in read-only sandbox, got %v", roTools)
		}
		outsRO := w.commandOutputs()
		if len(outsRO) == 0 || !strings.Contains(outsRO[len(outsRO)-1], "WRITE_BLOCKED") || strings.Contains(outsRO[len(outsRO)-1], "WRITE_OK") {
			t.Errorf("codex Read-only did not block workspace write: %v", outsRO)
		}

		w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "allowed_tools": ["Read", "Write"],`, 1))
		resRW := w.runAnswering("y\n", "--json", "1", "run", planPath)
		if resRW.exit != 0 {
			t.Fatalf("codex Read+Write control run: exit %d\n%s%s", resRW.exit, resRW.stdout, resRW.stderr)
		}
		callsRW := w.service.modelCalls()[len(callsRO):]
		outsRW := w.commandOutputs()
		if len(outsRW) <= len(outsRO) || !strings.Contains(outsRW[len(outsRW)-1], "WRITE_OK") {
			t.Errorf("codex Read+Write control could not write workspace: %v", outsRW)
		}

		w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "disallowed_tools": ["Bash"],`, 1))
		pvNoShell := mustPreview(t, w.sandbox, planPath)
		decodeData(t, pvNoShell, &preview)
		if !strings.Contains(preview.Targets[0].ToolsGranted, "shell disabled") || !strings.Contains(preview.Targets[0].ToolsGranted, "no tool allowlist") {
			t.Fatalf("codex disallowed Bash preview toolsGranted = %q", preview.Targets[0].ToolsGranted)
		}
		resNoShell := w.runAnswering("y\n", "--json", "1", "run", planPath)
		if resNoShell.exit != 0 {
			t.Fatalf("codex disallowed Bash run: exit %d\n%s%s", resNoShell.exit, resNoShell.stdout, resNoShell.stderr)
		}
		callsNoShell := w.service.modelCalls()[len(callsRO)+len(callsRW):]
		noShellTools := responsesRequestTools(t, callsNoShell[0].Body)
		if slices.Contains(noShellTools, "exec_command") || slices.Contains(noShellTools, "shell_command") {
			t.Errorf("codex disallowed Bash still offered shell tool: %v", noShellTools)
		}
	})
}

func TestAddDirsAndEvalEnvOnAllThreeHarnesses(t *testing.T) {
	t.Parallel()

	t.Run("claude-code", func(t *testing.T) {
		t.Parallel()
		turns := filepath.Join(t.TempDir(), "turns.json")
		cmd := `dir=$(ls -d "$HOME"/../d/refdocs); cat "$dir/clue.txt"; (echo mut > "$dir/clue.txt") 2>/dev/null && echo WRITABLE || echo READONLY; (cat "$EVAL_SIBLING") 2>/dev/null && echo SIBLING_LEAKED || echo SIBLING_DENIED; echo "env=$EVAL_TOKEN"`
		if err := os.WriteFile(turns, []byte(`[[{"id":"toolu_probe","name":"Bash","input":{"command":`+asJSON(cmd)+`}}]]`), 0o600); err != nil {
			t.Fatal(err)
		}
		w := newClaudeWorld(t, false, "--reply", "Port Amsel", "--tool-calls", turns)
		sibling := w.writeFile("evals/sibling-private.txt", "SIBLING-PRIVATE-99\n", 0o600)
		w.writeFile("evals/refdocs/clue.txt", "CLUE-CLAUDE-77\n", 0o600)
		w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "allowed_tools": ["Bash", "Read"], "add_dirs": ["refdocs"], "env": {"EVAL_TOKEN": "tok-cc-9", "EVAL_SIBLING": `+asJSON(sibling)+`},`, 1))
		planPath := w.writePlan("plan.json", claudePlan("evals/geo.json", ""))

		res := w.runAnswering("y\n", "--json", "1", "run", planPath)
		if res.exit != 0 {
			t.Fatalf("claude add_dirs+env run: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
		}
		calls := w.service.modelCalls()
		if len(calls) < 2 {
			t.Fatalf("expected tool turn + result, got %d calls", len(calls))
		}
		resultBody := claudeToolResults(t, calls[1].Body)
		for _, want := range []string{"CLUE-CLAUDE-77", "READONLY", "SIBLING_DENIED", "env=tok-cc-9"} {
			if !strings.Contains(resultBody, want) {
				t.Errorf("claude tool output missing %q in:\n%s", want, resultBody)
			}
		}
		for _, bad := range []string{"WRITABLE", "SIBLING_LEAKED", "SIBLING-PRIVATE-99"} {
			if strings.Contains(resultBody, bad) {
				t.Errorf("claude tool output leaked %q:\n%s", bad, resultBody)
			}
		}
	})

	t.Run("pi", func(t *testing.T) {
		t.Parallel()
		turns := filepath.Join(t.TempDir(), "turns.json")
		cmd := `dir=$(ls -d "$HOME"/../d/refdocs); cat "$dir/clue.txt"; (echo mut > "$dir/clue.txt") 2>/dev/null && echo WRITABLE || echo READONLY; echo "env=$EVAL_TOKEN"`
		if err := os.WriteFile(turns, []byte(`[[{"id":"call_probe","name":"bash","input":{"command":`+asJSON(cmd)+`}}]]`), 0o600); err != nil {
			t.Fatal(err)
		}
		w := newPiWorld(t, "--reply", "Port Amsel", "--tool-calls", turns)
		w.writeFile("refdocs/clue.txt", "CLUE-PI-77\n", 0o600)
		w.writeSuite("geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "allowed_tools": ["Bash", "Read"], "add_dirs": ["refdocs"], "env": {"EVAL_TOKEN": "tok-pi-9"},`, 1))

		res := w.runAnswering("y\n", "--json", "1", "run", w.plan)
		if res.exit != 0 {
			t.Fatalf("pi add_dirs+env run: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
		}
		if !strings.Contains(res.terminal, "EVAL_TOKEN") || strings.Contains(res.terminal, "tok-pi-9") {
			t.Fatalf("confirmation should show environment names only: %s", res.terminal)
		}
		calls := w.service.modelCalls()
		if len(calls) < 2 {
			t.Fatalf("expected tool turn + result, got %d calls", len(calls))
		}
		if !strings.Contains(string(calls[0].Body), "/d/refdocs") {
			t.Errorf("pi first model request did not disclose staged add_dirs path")
		}
		resultBody := responsesToolOutputs(t, calls[1].Body)
		for _, want := range []string{"CLUE-PI-77", "READONLY", "env=tok-pi-9"} {
			if !strings.Contains(resultBody, want) {
				t.Errorf("pi tool output missing %q in:\n%s", want, resultBody)
			}
		}
		if strings.Contains(resultBody, "WRITABLE") {
			t.Errorf("pi staged add_dirs was writable:\n%s", resultBody)
		}
	})

	t.Run("codex-cli", func(t *testing.T) {
		t.Parallel()
		turns := filepath.Join(t.TempDir(), "turns.json")
		cmd := `dir=$(ls -d "$HOME"/../d/refdocs); cat "$dir/clue.txt"; (echo mut > "$dir/clue.txt") 2>/dev/null && echo WRITABLE || echo READONLY; (cat "$EVAL_SIBLING") 2>/dev/null && echo SIBLING_LEAKED || echo SIBLING_DENIED; echo "env=$EVAL_TOKEN"`
		if err := os.WriteFile(turns, []byte(`[[{"id":"call_probe","name":"exec_command","input":{"cmd":`+asJSON(cmd)+`,"yield_time_ms":30000}}]]`), 0o600); err != nil {
			t.Fatal(err)
		}
		w := newCodexWorld(t, false, "--reply", "Port Amsel", "--tool-calls", turns)
		sibling := w.writeFile("evals/sibling-private.txt", "SIBLING-PRIVATE-99\n", 0o600)
		w.writeFile("evals/refdocs/clue.txt", "CLUE-CODEX-77\n", 0o600)
		w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "allowed_tools": ["Read"], "add_dirs": ["refdocs"], "env": {"EVAL_TOKEN": "tok-codex-9", "EVAL_SIBLING": `+asJSON(sibling)+`},`, 1))
		planPath := w.writePlan("plan.json", codexPlan("evals/geo.json", ""))

		res := w.runAnswering("y\n", "--json", "1", "run", planPath)
		if res.exit != 0 {
			t.Fatalf("codex add_dirs+env run: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
		}
		calls := w.service.modelCalls()
		if len(calls) < 2 {
			t.Fatalf("expected tool turn + result, got %d calls", len(calls))
		}
		if !strings.Contains(string(calls[0].Body), "/d/refdocs") {
			t.Errorf("codex first model request did not disclose staged add_dirs path")
		}
		outputs := strings.Join(w.commandOutputs(), "\n")
		for _, want := range []string{"CLUE-CODEX-77", "READONLY", "SIBLING_DENIED", "env=tok-codex-9"} {
			if !strings.Contains(outputs, want) {
				t.Errorf("codex command output missing %q in:\n%s", want, outputs)
			}
		}
		for _, bad := range []string{"WRITABLE", "SIBLING_LEAKED", "SIBLING-PRIVATE-99"} {
			if strings.Contains(outputs, bad) {
				t.Errorf("codex command output leaked %q:\n%s", bad, outputs)
			}
		}
	})
}

func TestTurnLimitOptInAndReportingOnBuiltIns(t *testing.T) {
	t.Parallel()
	w := newPiWorld(t, "--reply", "Port Amsel")
	w.writeSuite("geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "max_turns": 2,`, 1))

	blockedPlan := w.writePlan("blocked.json", piPlan)
	var pv struct {
		Blockers []struct {
			Field, Target string
		}
		Targets []struct {
			TurnLimit string `json:"turnLimit"`
		}
		Pairings []struct {
			TurnLimitNote string `json:"turnLimitNote"`
		}
	}
	decodeData(t, mustPreview(t, w.sandbox, blockedPlan), &pv)
	if len(pv.Blockers) != 1 || pv.Blockers[0].Field != "max_turns" || pv.Blockers[0].Target != "local" {
		t.Fatalf("pi blocked preview = %+v", pv.Blockers)
	}
	blockedRun := w.runAnswering("y\n", "--json", "1", "run", blockedPlan)
	expectError(t, parseEnvelope(t, blockedRun.commandOutput), blockedRun.commandOutput, 5, "case_blocked")
	if len(w.service.modelCalls()) != 0 {
		t.Fatalf("blocked pi run called model %d times", len(w.service.modelCalls()))
	}

	optInPlan := w.writePlan("optin.json", strings.Replace(piPlan, `"effort":"low"`, `"effort":"low","turnLimit":"use-time-limit"`, 1))
	optInPlanWithLimit := w.writePlan("optin-limit.json", strings.Replace(
		strings.Replace(piPlan, `"effort":"low"`, `"effort":"low","turnLimit":"use-time-limit"`, 1),
		`"version":1,`, `"version":1,"limits":{"attemptSeconds":90},`, 1))
	pv.Blockers = nil
	decodeData(t, mustPreview(t, w.sandbox, optInPlanWithLimit), &pv)
	if len(pv.Blockers) != 0 || !strings.Contains(pv.Pairings[0].TurnLimitNote, "(90s)") {
		t.Fatalf("pi opt-in with plan attemptSeconds preview = %+v", pv)
	}
	pv.Blockers = nil
	decodeData(t, mustPreview(t, w.sandbox, optInPlan), &pv)
	if len(pv.Blockers) != 0 || pv.Targets[0].TurnLimit != "use-time-limit" || !strings.Contains(pv.Pairings[0].TurnLimitNote, "max_turns (2)") {
		t.Fatalf("pi opt-in preview = %+v", pv)
	}
	plainPv := w.run("preview", optInPlan)
	if !strings.Contains(plainPv.stdout, "turnLimit: use-time-limit") || !strings.Contains(plainPv.stdout, "max_turns (2)") {
		t.Errorf("plain preview missing turnLimit difference:\n%s", plainPv.stdout)
	}

	ran := w.runAnswering("y\n", "--json", "1", "run", optInPlan)
	if ran.exit != 0 {
		t.Fatalf("pi opt-in run: exit %d\n%s%s", ran.exit, ran.stdout, ran.stderr)
	}
	var runData struct {
		Batch       string `json:"batch"`
		Evaluations []struct {
			ID        string `json:"id"`
			TurnLimit string `json:"turnLimit"`
			Trials    []struct {
				TurnLimitNote string `json:"turnLimitNote"`
			} `json:"trials"`
		} `json:"evaluations"`
	}
	decodeData(t, parseEnvelope(t, ran.commandOutput), &runData)
	if runData.Evaluations[0].TurnLimit != "use-time-limit" || !strings.Contains(runData.Evaluations[0].Trials[0].TurnLimitNote, "max_turns (2)") {
		t.Fatalf("run report missing turnLimit difference: %+v", runData)
	}
	plainRun := w.runAnswering("y\n", "run", optInPlan)
	if plainRun.exit != 0 || !strings.Contains(plainRun.stdout, "turnLimit: use-time-limit") {
		t.Fatalf("single-target plain run missing evaluation-level turnLimit line (exit %d):\n%s%s", plainRun.exit, plainRun.stdout, plainRun.stderr)
	}
	plainShow := w.run("show", runData.Evaluations[0].ID)
	if plainShow.exit != 0 || !strings.Contains(plainShow.stdout, "use-time-limit") || !strings.Contains(plainShow.stdout, "max_turns (2)") {
		t.Errorf("show evaluation missing turnLimit difference:\n%s%s", plainShow.stdout, plainShow.stderr)
	}

	defaultsPlan := w.writePlan("defaults-tl.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "geo.json"}},
  "defaults": {"turnLimit": "use-time-limit"},
  "targets": {"local": {"adapter": "pi", "model": "openai/gpt-6.2-sol"}}
}`)
	defEnv, defRes := w.runJSON("preview", defaultsPlan)
	expectError(t, defEnv, defRes, 2, "plan_invalid")
}

func TestTimeAndTurnLimitsReachedAreReported(t *testing.T) {
	t.Parallel()

	t.Run("claude-code-turn-limit", func(t *testing.T) {
		t.Parallel()
		turns := filepath.Join(t.TempDir(), "turns.json")
		if err := os.WriteFile(turns, []byte(`[[{"id":"toolu_1","name":"Read","input":{"file_path":"note.txt"}}]]`), 0o600); err != nil {
			t.Fatal(err)
		}
		w := newClaudeWorld(t, false, "--reply", "Port Amsel", "--tool-calls", turns)
		w.writeFile("evals/note.txt", "hello\n", 0o600)
		planPath := w.writePlan("plan.json", claudePlan("evals/geo.json", ""))

		w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "files": ["note.txt"], "allowed_tools": ["Read"], "max_turns": 1,`, 1))
		hit := w.runAnswering("y\n", "--json", "1", "run", planPath)
		if hit.exit != 3 {
			t.Fatalf("claude max_turns=1: exit %d, want 3\n%s%s", hit.exit, hit.stdout, hit.stderr)
		}
		res := decodeResult(t, hit.stdout)
		tr := res.onlyTrial(t)
		if tr.Status != "incomplete" || tr.LimitReached != "turns" || !strings.Contains(tr.Problem, "turn limit") {
			t.Fatalf("turn limit trial = %+v", tr)
		}
		plainShow := w.run("show", res.Batch)
		if !strings.Contains(plainShow.stdout, "limit reached: turns") {
			t.Errorf("plain show missing limit reached: turns:\n%s", plainShow.stdout)
		}

		w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "files": ["note.txt"], "allowed_tools": ["Read"], "max_turns": 3,`, 1))
		ctrl := w.runAnswering("y\n", "--json", "1", "run", planPath)
		if ctrl.exit != 0 {
			t.Fatalf("claude max_turns=3 control: exit %d\n%s%s", ctrl.exit, ctrl.stdout, ctrl.stderr)
		}
		if got := decodeResult(t, ctrl.stdout).onlyTrial(t); got.Status != "completed" || got.LimitReached != "" {
			t.Fatalf("control trial = %+v", got)
		}
	})

	t.Run("claude-code-time-limit", func(t *testing.T) {
		t.Parallel()
		turns := filepath.Join(t.TempDir(), "turns.json")
		if err := os.WriteFile(turns, []byte(`[[{"id":"toolu_slow","name":"Bash","input":{"command":"sleep 5"}}]]`), 0o600); err != nil {
			t.Fatal(err)
		}
		w := newClaudeWorld(t, false, "--reply", "Port Amsel", "--tool-calls", turns)
		planPath := w.writePlan("plan.json", claudePlan("evals/geo.json", ""))

		w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "allowed_tools": ["Bash"], "timeout_seconds": 1,`, 1))
		timedOut := w.runAnswering("y\n", "--json", "1", "run", planPath)
		if timedOut.exit != 3 {
			t.Fatalf("claude timeout_seconds=1: exit %d, want 3\n%s%s", timedOut.exit, timedOut.stdout, timedOut.stderr)
		}
		res := decodeResult(t, timedOut.stdout)
		tr := res.onlyTrial(t)
		if tr.Status != "incomplete" || tr.LimitReached != "time" || !strings.Contains(tr.Problem, "time limit") {
			t.Fatalf("claude timeout trial = %+v", tr)
		}
		plainShow := w.run("show", res.Batch)
		if !strings.Contains(plainShow.stdout, "limit reached: time") {
			t.Errorf("plain show missing limit reached: time:\n%s", plainShow.stdout)
		}

		w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "allowed_tools": [], "timeout_seconds": 30,`, 1))
		ctrl := w.runAnswering("y\n", "--json", "1", "run", planPath)
		if ctrl.exit != 0 {
			t.Fatalf("claude fast control: exit %d\n%s%s", ctrl.exit, ctrl.stdout, ctrl.stderr)
		}
		if got := decodeResult(t, ctrl.stdout).onlyTrial(t); got.Status != "completed" || got.LimitReached != "" {
			t.Fatalf("claude fast control trial = %+v", got)
		}
	})

	t.Run("pi-time-limit", func(t *testing.T) {
		t.Parallel()
		turns := filepath.Join(t.TempDir(), "turns.json")
		if err := os.WriteFile(turns, []byte(`[[{"id":"call_slow","name":"bash","input":{"command":"sleep 5"}}]]`), 0o600); err != nil {
			t.Fatal(err)
		}
		w := newPiWorld(t, "--reply", "Port Amsel", "--tool-calls", turns)
		w.writeSuite("geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "allowed_tools": ["Bash"], "timeout_seconds": 1, "max_turns": 3,`, 1))
		planPath := w.writePlan("fallback.json", strings.Replace(piPlan, `"adapter":"pi"`, `"adapter":"pi","turnLimit":"use-time-limit"`, 1))
		timedOut := w.runAnswering("y\n", "--json", "1", "run", planPath)
		if timedOut.exit != 3 {
			t.Fatalf("pi timeout_seconds=1: exit %d, want 3\n%s%s", timedOut.exit, timedOut.stdout, timedOut.stderr)
		}
		res := decodeResult(t, timedOut.stdout)
		tr := res.onlyTrial(t)
		if tr.Status != "incomplete" || tr.LimitReached != "time" || !strings.Contains(tr.Problem, "time limit") {
			t.Fatalf("pi timeout trial = %+v", tr)
		}
		if saved := w.showResult(res.Batch).onlyTrial(t); saved.LimitReached != "time" {
			t.Fatalf("saved Pi timeout = %+v", saved)
		}
		savedDocumentWriter(t, filepath.Join(res.Folder, "result.json"))(func(doc map[string]any) {
			ev := doc["evaluations"].([]any)[0].(map[string]any)
			ev["trials"].([]any)[0].(map[string]any)["limitReached"] = "turns"
		})
		env, shown := w.runJSON("show", res.Batch)
		expectError(t, env, shown, 6, "batch_unreadable")

		w.writeSuite("geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "allowed_tools": [], "timeout_seconds": 30,`, 1))
		ctrl := w.runAnswering("y\n", "--json", "1", "run", w.plan)
		if ctrl.exit != 0 {
			t.Fatalf("pi fast control: exit %d\n%s%s", ctrl.exit, ctrl.stdout, ctrl.stderr)
		}
		if got := decodeResult(t, ctrl.stdout).onlyTrial(t); got.Status != "completed" || got.LimitReached != "" {
			t.Fatalf("pi fast control trial = %+v", got)
		}
	})

	t.Run("codex-cli-time-limit", func(t *testing.T) {
		t.Parallel()
		w := newCodexWorld(t, false, "--reply", "Port Amsel", "--command", "sleep 5")
		planPath := w.writePlan("plan.json", codexPlan("evals/geo.json", ""))
		w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "timeout_seconds": 1,`, 1))
		timedOut := w.runAnswering("y\n", "--json", "1", "run", planPath)
		if timedOut.exit != 3 {
			t.Fatalf("codex timeout_seconds=1: exit %d, want 3\n%s%s", timedOut.exit, timedOut.stdout, timedOut.stderr)
		}
		tr := decodeResult(t, timedOut.stdout).onlyTrial(t)
		if tr.Status != "incomplete" || tr.LimitReached != "time" || !strings.Contains(tr.Problem, "time limit") {
			t.Fatalf("codex timeout trial = %+v", tr)
		}

		planAttemptLimit := w.writePlan("plan-attempt-limit.json", strings.Replace(codexPlan("evals/geo.json", ""), `"version": 1,`, `"version": 1, "limits": {"attemptSeconds": 1},`, 1))
		w.writeSuite("evals/geo.json", claudeSuite)
		planTimedOut := w.runAnswering("y\n", "--json", "1", "run", planAttemptLimit)
		if planTimedOut.exit != 3 {
			t.Fatalf("codex plan attemptSeconds=1: exit %d, want 3\n%s%s", planTimedOut.exit, planTimedOut.stdout, planTimedOut.stderr)
		}
		ptr := decodeResult(t, planTimedOut.stdout).onlyTrial(t)
		if ptr.Status != "incomplete" || ptr.LimitReached != "time" || !strings.Contains(ptr.Problem, "time limit") {
			t.Fatalf("codex plan attemptSeconds=1 trial = %+v", ptr)
		}

		w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "disallowed_tools": ["Bash"], "timeout_seconds": 30,`, 1))
		ctrl := w.runAnswering("y\n", "--json", "1", "run", planPath)
		if ctrl.exit != 0 {
			t.Fatalf("codex fast control: exit %d\n%s%s", ctrl.exit, ctrl.stdout, ctrl.stderr)
		}
		if got := decodeResult(t, ctrl.stdout).onlyTrial(t); got.Status != "completed" || got.LimitReached != "" {
			t.Fatalf("codex fast control trial = %+v", got)
		}
	})
}

func TestCodexTurnLimitOptInAndPluginEvalsCarrySettings(t *testing.T) {
	t.Parallel()
	w := newCodexWorld(t, false, "--reply", "Port Amsel")
	w.writeFile("pe/docs/ref.txt", "REF-PLUGIN-99\n", 0o600)
	w.writeFile("pe/case.yaml", `schema_version: "1.1"
name: pe-settings
runs: 1
plugins: []
execution:
  prompt: Name the capital of Veloria.
  max_turns: 4
  timeout_seconds: 60
  allowed_tools:
    - Read
  disallowed_tools:
    - Write
  append_system_prompt: MARK-pe-append-88
  env:
    EVAL_PE_MODE: strict
context:
  add_dirs:
    - docs
graders:
  - name: names-capital
    type: regex
    pattern: Port Amsel
`, 0o600)

	blockedPlan := w.writePlan("blocked.json", `{
  "version": 1,
  "suites": {"pe": {"format": "plugin-evals", "file": "pe/case.yaml"}},
  "targets": {"codex": {"adapter": "codex-cli", "model": "gpt-veloria-1"}}
}`)
	var pv struct {
		Blockers []struct{ Field, Target string }
		Targets  []struct {
			TurnLimit    string `json:"turnLimit"`
			ToolsGranted string `json:"toolsGranted"`
		}
		Pairings []struct {
			TurnLimitNote string `json:"turnLimitNote"`
		}
	}
	decodeData(t, mustPreview(t, w.sandbox, blockedPlan), &pv)
	if len(pv.Blockers) != 1 || pv.Blockers[0].Field != "max_turns" || pv.Blockers[0].Target != "codex" {
		t.Fatalf("codex blocked preview = %+v", pv.Blockers)
	}
	blockedRun := w.runAnswering("y\n", "--json", "1", "run", blockedPlan)
	expectError(t, parseEnvelope(t, blockedRun.commandOutput), blockedRun.commandOutput, 5, "case_blocked")
	if len(w.service.modelCalls()) != 0 {
		t.Fatalf("blocked codex run called model %d times", len(w.service.modelCalls()))
	}

	optInPlan := w.writePlan("optin.json", `{
  "version": 1,
  "suites": {"pe": {"format": "plugin-evals", "file": "pe/case.yaml"}},
  "targets": {"codex": {"adapter": "codex-cli", "model": "gpt-veloria-1", "turnLimit": "use-time-limit"}}
}`)
	pv.Blockers = nil
	decodeData(t, mustPreview(t, w.sandbox, optInPlan), &pv)
	if len(pv.Blockers) != 0 || pv.Targets[0].TurnLimit != "use-time-limit" || !strings.Contains(pv.Targets[0].ToolsGranted, "no tool allowlist") || !strings.Contains(pv.Pairings[0].TurnLimitNote, "max_turns (4)") {
		t.Fatalf("codex opt-in preview = %+v", pv)
	}
	ran := w.runAnswering("y\n", "--json", "1", "run", optInPlan)
	if ran.exit != 0 {
		t.Fatalf("codex plugin-evals opt-in run: exit %d\n%s%s", ran.exit, ran.stdout, ran.stderr)
	}
	calls := w.service.modelCalls()
	if len(calls) != 1 {
		t.Fatalf("got %d model calls, want 1", len(calls))
	}
	dev := responsesDeveloperText(t, calls[0].Body)
	if !strings.Contains(dev, "MARK-pe-append-88") || !strings.Contains(dev, "/d/docs") {
		t.Errorf("codex plugin-evals developer text missing appended prompt or add_dirs:\n%.600s", dev)
	}
}

func TestExternalAdapterCountsOnlyLaunchablePairings(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newReplayAdapter("replay", answerEvents("Port Amsel"), "", 0)
	replay.register("replay")
	s.writeFile("evals/refs/note.txt", "Example\n", 0o600)
	s.writeSuite("evals/geo.json", `{"version":1,"evals":[
		{"id":1,"prompt":"Capital?","runs":2,"checks":[{"type":"regex","name":"capital","pattern":"Port Amsel"}]},
		{"id":2,"prompt":"Capital?","runs":3,"append_system_prompt":"Be brief.","disallowed_tools":["Bash"],"add_dirs":["refs"],"checks":[{"type":"regex","name":"capital","pattern":"Port Amsel"}]}
	]}`)
	plan := s.writePlan("plan.json", `{"version":1,"suites":{"geo":{"format":"evalspan","file":"evals/geo.json"}},"targets":{"main":{"adapter":"replay","model":"replay-model-1"}}}`)
	var p struct {
		Launches struct{ Trials, Total int }
		Pairings []struct{ Trials int }
		Blockers []struct{ Field string }
	}
	decodeData(t, mustPreview(t, s, plan), &p)
	if p.Launches.Total != 2 || p.Launches.Trials != 2 || len(p.Blockers) != 3 || len(p.Pairings) != 2 || p.Pairings[0].Trials != 2 || p.Pairings[1].Trials != 0 {
		t.Fatalf("blocked pairing should be counted once: %+v", p)
	}
	ran := s.runAnswering("y\n", "--json", "1", "run", plan)
	if ran.exit != 3 || !strings.Contains(ran.terminal, "Launch 2 trials now?") || replay.runs() != 2 {
		t.Fatalf("expected only the two confirmed trials: exit %d, runs %d, %s", ran.exit, replay.runs(), ran.stdout)
	}
}

func TestExternalAdapterCannotSpoofLimitReachedAndReportsOwnTimeout(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	spoofFixture := s.writeFile("spoof.json", `{
  "describe": `+validDescribe+`,
  "run": {
    "harnessOutput": "spoof\n",
    "exit": 0,
    "events": [
      {"type":"start","contract":1,"adapter":{"name":"scripted","version":"0.3.1"},"harness":{"name":"Replay Harness","version":"7.2.0"}},
      {"type":"settings","model":"replay-model-1","effort":"low","tools":[],"skills":[],"permissionMode":"default","invokedSkills":[]},
      {"type":"end","status":"stopped","reason":"the attempt reached its time limit","captured":false,"blindSpots":[],"details":{"limitReached":"time"}}
    ]
  }
}`, 0o600)
	if res := s.run("adapter", "register", "spoof", scriptedAdapterBin, "--fixture", spoofFixture); res.exit != 0 {
		t.Fatalf("register spoof: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
	}
	slowScript := s.writeFile("slow.sh", "#!/bin/sh\nif [ \"$1\" = describe ]; then printf '%s\\n' '"+strings.ReplaceAll(validDescribe, "\n", " ")+"'; exit 0; fi\nsleep 5\n", 0o700)
	if res := s.run("adapter", "register", "slow", slowScript); res.exit != 0 {
		t.Fatalf("register slow: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
	}
	s.writeSuite("evals/geo.json", strings.Replace(oneCaseSuite, `"id": 7,`, `"id": 7, "timeout_seconds": 1,`, 1))
	spoofPlan := s.writePlan("spoof-plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
  "targets": {"main": {"adapter": "spoof", "model": "replay-model-1"}}
}`)
	spoofRun := s.runAnswering("y\n", "--json", "1", "run", spoofPlan)
	if spoofRun.exit != 3 {
		t.Fatalf("spoof run: exit %d, want 3\n%s%s", spoofRun.exit, spoofRun.stdout, spoofRun.stderr)
	}
	if got := decodeResult(t, spoofRun.stdout).onlyTrial(t); got.Status != "incomplete" || got.LimitReached != "" {
		t.Fatalf("untrusted external adapter spoofed limitReached: %+v", got)
	}

	slowPlan := s.writePlan("slow-plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
  "targets": {"main": {"adapter": "slow", "model": "replay-model-1"}}
}`)
	slowRun := s.runAnswering("y\n", "--json", "1", "run", slowPlan)
	if slowRun.exit != 3 {
		t.Fatalf("slow external run: exit %d, want 3\n%s%s", slowRun.exit, slowRun.stdout, slowRun.stderr)
	}
	slowData := decodeResult(t, slowRun.stdout)
	if got := slowData.onlyTrial(t); got.Status != "adapter error" || got.LimitReached != "time" {
		t.Fatalf("slow external timeout trial = %+v, want adapter error with limitReached=time", got)
	}
	if showRes := s.run("--json", "1", "show", slowData.Batch); showRes.exit != 0 {
		t.Fatalf("show slow external batch failed: exit %d\n%s%s", showRes.exit, showRes.stdout, showRes.stderr)
	}
}

func TestCodexSingleWriteDisallowReadOnlyAndPreviewDisclosures(t *testing.T) {
	t.Parallel()

	t.Run("codex-disallow-write-enforces-readonly", func(t *testing.T) {
		t.Parallel()
		w := newCodexWorld(t, false, "--reply", "Port Amsel", "--command", "(echo X > probe.txt) 2>/dev/null && echo WRITE_OK || echo WRITE_BLOCKED")
		planPath := w.writePlan("plan.json", codexPlan("evals/geo.json", ""))

		w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "disallowed_tools": ["Write"],`, 1))
		var pv struct {
			Pairings []struct {
				ToolsGranted string `json:"toolsGranted"`
			} `json:"pairings"`
		}
		decodeData(t, mustPreview(t, w.sandbox, planPath), &pv)
		if !strings.Contains(pv.Pairings[0].ToolsGranted, "read-only") {
			t.Fatalf("codex disallowed_tools=[Write] preview = %q, want read-only", pv.Pairings[0].ToolsGranted)
		}
		res := w.runAnswering("y\n", "--json", "1", "run", planPath)
		if res.exit != 0 {
			t.Fatalf("codex disallowed_tools=[Write] run: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
		}
		outs := strings.Join(w.commandOutputs(), "\n")
		if !strings.Contains(outs, "WRITE_BLOCKED") || strings.Contains(outs, "WRITE_OK") {
			t.Fatalf("codex disallowed_tools=[Write] allowed workspace write:\n%s", outs)
		}

		w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "disallowed_tools": ["MultiEdit"],`, 1))
		decodeData(t, mustPreview(t, w.sandbox, planPath), &pv)
		if !strings.Contains(pv.Pairings[0].ToolsGranted, "read-only") {
			t.Fatalf("codex disallowed_tools=[MultiEdit] preview = %q, want read-only", pv.Pairings[0].ToolsGranted)
		}
		resMulti := w.runAnswering("y\n", "--json", "1", "run", planPath)
		if resMulti.exit != 0 {
			t.Fatalf("codex disallowed_tools=[MultiEdit] run: exit %d\n%s%s", resMulti.exit, resMulti.stdout, resMulti.stderr)
		}
		multiOuts := w.commandOutputs()
		if len(multiOuts) < 2 || !strings.Contains(multiOuts[len(multiOuts)-1], "WRITE_BLOCKED") || strings.Contains(multiOuts[len(multiOuts)-1], "WRITE_OK") {
			t.Fatalf("codex disallowed_tools=[MultiEdit] allowed workspace write:\n%v", multiOuts)
		}

		w.writeSuite("evals/geo.json", claudeSuite)
		ctrl := w.runAnswering("y\n", "--json", "1", "run", planPath)
		if ctrl.exit != 0 {
			t.Fatalf("codex writable control run: exit %d\n%s%s", ctrl.exit, ctrl.stdout, ctrl.stderr)
		}
		allOuts := w.commandOutputs()
		if len(allOuts) < 3 || !strings.Contains(allOuts[len(allOuts)-1], "WRITE_OK") {
			t.Fatalf("codex writable control did not write:\n%v", allOuts)
		}

		w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "allowed_tools": ["Bash(git *)", "WebFetch"], "disallowed_tools": ["Bash(rm *)"],`, 1))
		decodeData(t, mustPreview(t, w.sandbox, planPath), &pv)
		got := pv.Pairings[0].ToolsGranted
		if !strings.Contains(got, "command-pattern") || !strings.Contains(got, "WebFetch") {
			t.Fatalf("codex scoped/unmapped preview = %q, want command-pattern and WebFetch disclosure", got)
		}
	})

	t.Run("pi-scoped-and-unmapped-disclosures", func(t *testing.T) {
		t.Parallel()
		w := newPiWorld(t, "--reply", "Port Amsel")
		w.writeSuite("geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "allowed_tools": ["Read", "WebFetch"], "disallowed_tools": ["Bash(rm *)"],`, 1))
		var pv struct {
			Pairings []struct {
				ToolsGranted string `json:"toolsGranted"`
			} `json:"pairings"`
		}
		decodeData(t, mustPreview(t, w.sandbox, w.plan), &pv)
		got := pv.Pairings[0].ToolsGranted
		if !strings.Contains(got, "WebFetch") || !strings.Contains(got, "whole tool") {
			t.Fatalf("pi scoped/unmapped preview = %q, want WebFetch and whole tool disclosure", got)
		}
	})
}

func TestAddDirsDeniedWhenSuiteLivesInHome(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	binDir := s.dir + "/fakebin"
	s.writeFile("fakebin/claude", `#!/bin/sh
case "$1" in
--version) echo "2.1.352 (Claude Code)"; exit 0 ;;
auth) echo '{"loggedIn":true,"authMethod":"claude.ai","subscriptionType":"pro","apiProvider":"firstParty"}'; exit 0 ;;
*) exit 2 ;;
esac
`, 0o700)
	s.env["PATH"] = binDir + ":/usr/bin:/bin"
	s.writeHome(".claude/.credentials.json", `{}`)
	s.writeHome("homerefs/note.txt", "home-ref\n")
	s.writeHome("perefs/note.txt", "pe-ref\n")
	s.writeHome("geo.json", strings.Replace(oneCaseSuite, `"id": 7,`, `"id": 7, "add_dirs": ["homerefs"],`, 1))
	s.writeHome("case.yaml", `schema_version: "1.1"
name: home-pe
runs: 1
execution:
  prompt: Capital?
context:
  add_dirs:
    - perefs
graders:
  - name: c
    type: regex
    pattern: Port Amsel
`)
	planPath := s.writeHome("home-plan.json", `{
  "version": 1,
  "suites": {
    "geo": {"format": "evalspan", "file": "geo.json"},
    "pe": {"format": "plugin-evals", "file": "case.yaml"}
  },
  "targets": {"claude": {"adapter": "claude-code", "model": "claude-veloria-1"}}
}`)
	var pv struct {
		Denied []string `json:"denied"`
	}
	decodeData(t, mustPreview(t, s, planPath), &pv)
	homeReal, err := filepath.EvalSymlinks(s.home())
	if err != nil {
		t.Fatal(err)
	}
	wantNative := filepath.Join(homeReal, "homerefs")
	wantPE := filepath.Join(homeReal, "perefs")
	if !slices.Contains(pv.Denied, wantNative) || !slices.Contains(pv.Denied, wantPE) {
		t.Fatalf("denied = %v, want both %q and %q", pv.Denied, wantNative, wantPE)
	}
	if slices.Contains(pv.Denied, homeReal) {
		t.Fatalf("denied unexpectedly contains whole HOME %q: %v", homeReal, pv.Denied)
	}
}

func TestSymlinkedNativeSuiteWithAddDirsKeepsRealSuiteDenied(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	binDir := s.dir + "/fakebin"
	s.writeFile("fakebin/claude", `#!/bin/sh
case "$1" in
--version) echo "2.1.352 (Claude Code)"; exit 0 ;;
auth) echo '{"loggedIn":true,"authMethod":"claude.ai","subscriptionType":"pro","apiProvider":"firstParty"}'; exit 0 ;;
*) exit 2 ;;
esac
`, 0o700)
	s.env["PATH"] = binDir + ":/usr/bin:/bin"
	s.writeHome(".claude/.credentials.json", `{}`)

	realDir := filepath.Join(s.dir, "real-suites")
	if err := os.MkdirAll(realDir, 0o700); err != nil {
		t.Fatal(err)
	}
	realSuite := filepath.Join(realDir, "geo.json")
	writeReal := func(withAddDirs bool) {
		body := oneCaseSuite
		if withAddDirs {
			body = strings.Replace(oneCaseSuite, `"id": 7,`, `"id": 7, "add_dirs": ["refdocs"],`, 1)
		}
		if err := os.WriteFile(realSuite, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s.writeFile("proj/refdocs/note.txt", "proj-ref\n", 0o600)
	if err := os.Symlink(realSuite, filepath.Join(s.dir, "proj", "geo.json")); err != nil {
		t.Fatal(err)
	}
	projPlan := s.writePlan("proj/plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "geo.json"}},
  "targets": {"claude": {"adapter": "claude-code", "model": "claude-veloria-1"}}
}`)

	s.writeHome("refdocs/note.txt", "home-ref\n")
	if err := os.Symlink(realSuite, filepath.Join(s.home(), "geo.json")); err != nil {
		t.Fatal(err)
	}
	homePlan := s.writeHome("home-plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "geo.json"}},
  "targets": {"claude": {"adapter": "claude-code", "model": "claude-veloria-1"}}
}`)

	realDirResolved, err := filepath.EvalSymlinks(realDir)
	if err != nil {
		t.Fatal(err)
	}
	projDirResolved, err := filepath.EvalSymlinks(filepath.Join(s.dir, "proj"))
	if err != nil {
		t.Fatal(err)
	}
	homeResolved, err := filepath.EvalSymlinks(s.home())
	if err != nil {
		t.Fatal(err)
	}
	homeRefsResolved := filepath.Join(homeResolved, "refdocs")

	var pv struct {
		Denied []string `json:"denied"`
	}
	writeReal(false)
	decodeData(t, mustPreview(t, s, projPlan), &pv)
	if !slices.Contains(pv.Denied, realDirResolved) {
		t.Fatalf("control without add_dirs missing real suite dir %q: %v", realDirResolved, pv.Denied)
	}

	writeReal(true)
	decodeData(t, mustPreview(t, s, projPlan), &pv)
	if !slices.Contains(pv.Denied, realDirResolved) || !slices.Contains(pv.Denied, projDirResolved) {
		t.Fatalf("symlinked suite outside HOME with add_dirs denied = %v, want both %q and %q", pv.Denied, realDirResolved, projDirResolved)
	}

	decodeData(t, mustPreview(t, s, homePlan), &pv)
	if !slices.Contains(pv.Denied, realDirResolved) || !slices.Contains(pv.Denied, homeRefsResolved) {
		t.Fatalf("symlinked suite in HOME with add_dirs denied = %v, want both %q and %q", pv.Denied, realDirResolved, homeRefsResolved)
	}
	if slices.Contains(pv.Denied, homeResolved) {
		t.Fatalf("symlinked suite in HOME denied whole HOME %q: %v", homeResolved, pv.Denied)
	}
}

func TestCancelledToolsAndPreviewDisclosures(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	binDir := s.dir + "/fakebin"
	s.writeFile("fakebin/claude", `#!/bin/sh
case "$1" in
--version) echo "2.1.352 (Claude Code)"; exit 0 ;;
auth) echo '{"loggedIn":true,"authMethod":"claude.ai","subscriptionType":"pro","apiProvider":"firstParty"}'; exit 0 ;;
*) exit 2 ;;
esac
`, 0o700)
	s.writeFile("fakebin/pi", `#!/bin/sh
case "$1" in
--version) echo "1.10.0"; exit 0 ;;
auth) echo '{"status":"ready","provider":"openai","authType":"oauth"}'; exit 0 ;;
--list-models)
  echo "provider model context max-out thinking images"
  echo "openai gpt-6.2-sol 128000 16384 yes yes"
  exit 0
  ;;
*) exit 2 ;;
esac
`, 0o700)
	s.env["PATH"] = binDir + ":/usr/bin:/bin"
	s.writeHome(".claude/.credentials.json", `{}`)
	s.writeHome(".pi/agent/auth.json", `{}`)
	s.writeFile("skills/alpha/SKILL.md", "---\nname: alpha\ndescription: alpha\n---\nAlpha.\n", 0o600)

	planPath := s.writePlan("plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "geo.json"}},
  "targets": {
    "cc": {"adapter": "claude-code", "model": "claude-veloria-1", "skills": {"alpha": {"path": "skills/alpha", "files": []}}},
    "pi": {"adapter": "pi", "model": "openai/gpt-6.2-sol", "skills": {"alpha": {"path": "skills/alpha", "files": []}}}
  }
}`)
	type pvData struct {
		Targets []struct {
			Name         string `json:"name"`
			ToolsGranted string `json:"toolsGranted"`
		} `json:"targets"`
		Pairings []struct {
			Target       string `json:"target"`
			ToolsGranted string `json:"toolsGranted"`
		} `json:"pairings"`
	}
	grantByTarget := func(d pvData) map[string]string {
		out := map[string]string{}
		for _, p := range d.Pairings {
			out[p.Target] = p.ToolsGranted
		}
		return out
	}

	s.writeSuite("geo.json", strings.Replace(oneCaseSuite, `"id": 7,`, `"id": 7, "allowed_tools": ["Bash"], "disallowed_tools": ["Bash"],`, 1))
	var canceled pvData
	decodeData(t, mustPreview(t, s, planPath), &canceled)
	gotCanceled := grantByTarget(canceled)
	if gotCanceled["cc"] != "none" || gotCanceled["pi"] != "none" {
		t.Fatalf("canceled tools still granted skill/read: %+v", gotCanceled)
	}

	s.writeSuite("geo.json", strings.Replace(oneCaseSuite, `"id": 7,`, `"id": 7, "allowed_tools": ["Bash", "Read"], "disallowed_tools": ["Bash"],`, 1))
	var surviving pvData
	decodeData(t, mustPreview(t, s, planPath), &surviving)
	gotSurviving := grantByTarget(surviving)
	if !strings.Contains(gotSurviving["cc"], "Skill") || !strings.Contains(gotSurviving["pi"], "read") {
		t.Fatalf("surviving tool control lost Skill/read: %+v", gotSurviving)
	}

	s.writeSuite("geo.json", strings.Replace(oneCaseSuite, `"id": 7,`, `"id": 7, "allowed_tools": ["Read(sub/**)"], "disallowed_tools": ["Skill(alpha)"],`, 1))
	var scoped pvData
	decodeData(t, mustPreview(t, s, planPath), &scoped)
	gotScoped := grantByTarget(scoped)
	if !strings.Contains(gotScoped["cc"], "whole trial folders/workspace") {
		t.Fatalf("claude scoped file-tool preview missing widening disclosure: %q", gotScoped["cc"])
	}
	if !strings.Contains(gotScoped["pi"], "whole tool") {
		t.Fatalf("pi scoped Skill disallow preview missing whole-tool disclosure: %q", gotScoped["pi"])
	}

	s.writeSuite("geo.json", strings.Replace(oneCaseSuite, `"id": 7,`, `"id": 7, "allowed_tools": ["Read"],`, 1))
	var unscoped pvData
	decodeData(t, mustPreview(t, s, planPath), &unscoped)
	gotUnscoped := grantByTarget(unscoped)
	if strings.Contains(gotUnscoped["cc"], "whole trial folders/workspace") {
		t.Fatalf("claude unscoped Read unexpectedly included widening disclosure: %q", gotUnscoped["cc"])
	}
	if strings.Contains(gotUnscoped["pi"], "whole tool") {
		t.Fatalf("pi without scoped disallow unexpectedly included whole-tool disclosure: %q", gotUnscoped["pi"])
	}
}

func TestCompareTracksAttemptSecondsAndAddDirsContent(t *testing.T) {
	t.Parallel()
	w := newPiWorld(t, "--reply", "Port Amsel")
	w.writeFile("skills/geo/SKILL.md", "---\nname: geo\ndescription: geo\n---\nAnswer Port Amsel.\n", 0o600)
	w.writeFile("refdocs/clue.txt", "CLUE-V1\n", 0o600)

	writePlan := func(attemptSecs int) string {
		return w.writePlan("plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "geo.json"}},
  "limits": {"attemptSeconds": `+strings.TrimSpace(jsonInt(attemptSecs))+`},
  "targets": {
    "local": {
      "adapter": "pi",
      "model": "openai/gpt-6.2-sol",
      "effort": "low",
      "skills": {"geo": {"path": "skills/geo", "files": []}}
    }
  }
}`)
	}
	runEval := func(planPath string) string {
		res := w.runAnswering("y\n", "--json", "1", "run", planPath)
		if res.exit != 0 {
			t.Fatalf("run failed: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
		}
		var out struct {
			Evaluations []struct {
				ID string `json:"id"`
			} `json:"evaluations"`
		}
		decodeData(t, parseEnvelope(t, res.commandOutput), &out)
		return out.Evaluations[0].ID
	}
	type cmpData struct {
		Counts struct {
			ComparedCases int `json:"comparedCases"`
			ExcludedPairs int `json:"excludedPairs"`
		} `json:"counts"`
		Changed []struct {
			Field   string `json:"field"`
			Summary string `json:"summary"`
		} `json:"changed"`
	}

	compareEval := func(baseID, candID string) cmpData {
		env, res := w.runJSON("compare", baseID, candID, "--change", "skill-revision")
		if res.exit != 0 || !env.OK {
			t.Fatalf("compare %s vs %s failed: exit %d\n%s%s", baseID, candID, res.exit, res.stdout, res.stderr)
		}
		var out cmpData
		decodeData(t, env, &out)
		return out
	}

	w.writeSuite("geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "add_dirs": ["refdocs"],`, 1))
	evalBase := runEval(writePlan(30))

	w.writeFile("skills/geo/SKILL.md", "---\nname: geo\ndescription: geo\n---\nAnswer Port Amsel (v2).\n", 0o600)
	evalSame := runEval(writePlan(30))
	same := compareEval(evalBase, evalSame)
	if same.Counts.ComparedCases != 1 || same.Counts.ExcludedPairs != 0 {
		t.Fatalf("control compare (same attemptSeconds and add_dirs) = %+v", same)
	}

	w.writeFile("skills/geo/SKILL.md", "---\nname: geo\ndescription: geo\n---\nAnswer Port Amsel (v3).\n", 0o600)
	evalTimeout := runEval(writePlan(120))
	diffTimeout := compareEval(evalBase, evalTimeout)
	if diffTimeout.Counts.ComparedCases != 0 || diffTimeout.Counts.ExcludedPairs != 1 || !slices.ContainsFunc(diffTimeout.Changed, func(c struct {
		Field   string `json:"field"`
		Summary string `json:"summary"`
	}) bool {
		return c.Field == "attemptTimeout" && strings.Contains(c.Summary, "30s to 120s")
	}) {
		t.Fatalf("attemptSeconds change not caught by compare: %+v", diffTimeout)
	}

	w.writeFile("refdocs/clue.txt", "CLUE-V2-MUTATED\n", 0o600)
	w.writeFile("skills/geo/SKILL.md", "---\nname: geo\ndescription: geo\n---\nAnswer Port Amsel (v4).\n", 0o600)
	evalMutated := runEval(writePlan(30))
	diffAddDir := compareEval(evalBase, evalMutated)
	if diffAddDir.Counts.ComparedCases != 0 || diffAddDir.Counts.ExcludedPairs != 1 || !slices.ContainsFunc(diffAddDir.Changed, func(c struct {
		Field   string `json:"field"`
		Summary string `json:"summary"`
	}) bool {
		return c.Field == "addDirs" && strings.Contains(c.Summary, "refdocs")
	}) {
		t.Fatalf("add_dirs content mutation not caught by compare: %+v", diffAddDir)
	}
}

func jsonInt(v int) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestLimitReachedIgnoresUnrelatedTurnLimitErrorText(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	binDir := s.dir + "/fakebin"
	s.writeFile("fakebin/claude", `#!/bin/sh
case "$1" in
--version) echo "2.1.352 (Claude Code)"; exit 0 ;;
auth) echo '{"loggedIn":true,"authMethod":"claude.ai","subscriptionType":"pro","apiProvider":"firstParty"}'; exit 0 ;;
esac
if [ -n "$ANTHROPIC_BASE_URL" ]; then
  curl -sS -X POST "$ANTHROPIC_BASE_URL/v1/messages" \
    -H "content-type: application/json" \
    -H "x-api-key: $ANTHROPIC_API_KEY" \
    -d '{"model":"claude-veloria-1","max_tokens":16,"messages":[{"role":"user","content":"check"}],"tools":[]}' >/dev/null
  echo '{"type":"result","subtype":"success","is_error":false,"result":"ok","usage":{"input_tokens":1,"output_tokens":1}}'
  exit 0
fi
echo '{"type":"system","subtype":"init","model":"claude-veloria-1","tools":[],"permissionMode":"dontAsk"}'
if [ -f "${0%/*}/hit" ]; then
  echo '{"type":"result","subtype":"error_max_turns","is_error":true}'
else
  echo '{"type":"result","subtype":"error_during_execution","is_error":true,"result":"upstream error: turn limit exceeded on gateway","usage":{"input_tokens":1,"output_tokens":1}}'
fi
exit 0
`, 0o700)
	s.env["PATH"] = binDir + ":/usr/bin:/bin"
	s.writeHome(".claude/.credentials.json", `{}`)
	s.writeSuite("evals/geo.json", strings.Replace(oneCaseSuite, `"id": 7,`, `"id": 7, "allowed_tools": [], "max_turns": 1,`, 1))
	planPath := s.writePlan("plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
  "targets": {"claude": {"adapter": "claude-code", "model": "claude-veloria-1"}}
}`)

	ran := s.runAnswering("y\n", "--json", "1", "run", planPath)
	if ran.exit != 3 {
		t.Fatalf("expected incomplete exit 3, got %d\n%s%s", ran.exit, ran.stdout, ran.stderr)
	}
	tr := decodeResult(t, ran.stdout).onlyTrial(t)
	if tr.Status != "incomplete" || tr.LimitReached != "" {
		t.Fatalf("unrelated error with 'turn limit' falsely set limitReached: %+v", tr)
	}
	s.writeFile("fakebin/hit", "1", 0o600)
	hit := s.runAnswering("y\n", "--json", "1", "run", planPath)
	result := decodeResult(t, hit.stdout)
	if got := result.onlyTrial(t); hit.exit != 3 || got.Status != "incomplete" || got.LimitReached != "turns" {
		t.Fatalf("genuine turn limit not reported: %+v", got)
	}
	if saved := s.showResult(result.Batch).onlyTrial(t); saved.LimitReached != "turns" {
		t.Fatalf("saved turn limit = %+v", saved)
	}
	savedDocumentWriter(t, filepath.Join(result.Folder, "plan.json"))(func(doc map[string]any) {
		delete(doc["cases"].([]any)[0].(map[string]any), "maxTurns")
	})
	env, shown := s.runJSON("show", result.Batch)
	expectError(t, env, shown, 6, "batch_unreadable")
}
