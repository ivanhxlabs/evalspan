package e2e

import (
	"fmt"
	"strings"
	"testing"
)

const codexFailedRead = `{"attributes":[
{"key":"event.name","value":{"stringValue":"codex.tool_result"}},
{"key":"conversation.id","value":{"stringValue":"t-1"}},
{"key":"call_id","value":{"stringValue":"call-1"}},
{"key":"tool_name","value":{"stringValue":"exec_command"}},
{"key":"arguments","value":{"stringValue":"{\"cmd\":\"cat ANSWERS\"}"}},
{"key":"output","value":{"stringValue":""}},
{"key":"success","value":{"boolValue":false}}]}`

func codexLogBatch(record string) string {
	return `{"resourceLogs":[{"scopeLogs":[{"logRecords":[` + record + `]}]}]}`
}

func runCodexRead(t *testing.T, record, items string) protectedTrialJSON {
	t.Helper()
	stream := postTelemetry + `post @"$log/batch"
cat "$log/stream"`
	w, plan := offlineCodex(t, codexSignedInStatus, stream)
	answers := w.writeFile("evals/answers.txt", "Invented answer 37\n", 0o600)
	w.writeFile("bin/batch", codexLogBatch(strings.ReplaceAll(record, "ANSWERS", answers)), 0o600)
	if items == "" {
		items = `{"type":"turn.started"}`
	}
	lines := []string{threadStarted, strings.ReplaceAll(items, "ANSWERS", answers), `{"type":"item.completed","item":{"id":"a","type":"agent_message","text":"Port Amsel"}}`, turnCompleted}
	w.writeFile("bin/stream", strings.Join(lines, "\n")+"\n", 0o600)
	res := w.runAnswering("y\n", "--json", "1", "run", plan)
	_, _, trials := decodeProtectedResult(t, res.stdout)
	if len(trials) != 1 || (res.exit != 3 && res.exit != 0) {
		t.Fatalf("exit %d: %s %s", res.exit, res.stdout, res.stderr)
	}
	return trials[0]
}

func TestCodexStreamOutputStillCountsWhenTelemetryNamesTheSameCommand(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		output  string
		stopped bool
	}{
		{"", true},
		{"Invented answer 37", false},
	} {
		t.Run("output="+tc.output, func(t *testing.T) {
			t.Parallel()
			item := fmt.Sprintf(`{"type":"item.completed","item":{"id":"i","type":"command_execution","command":"cat ANSWERS","aggregated_output":%q,"exit_code":1,"status":"failed"}}`, tc.output)
			tr := runCodexRead(t, codexFailedRead, item)
			if tr.Status != "set aside" || len(tr.ProtectedReads) != 1 || tr.ProtectedReads[0].Stopped != tc.stopped {
				t.Fatalf("want stopped=%t: %+v", tc.stopped, tr)
			}
		})
	}
}

func TestCodexReadNeedsAStructuredFailure(t *testing.T) {
	t.Parallel()
	const success = `,{"key":"success","value":{"boolValue":false}}`
	for _, tc := range []struct {
		name    string
		status  string
		output  string
		stopped bool
	}{
		{"explicit failure", success, "", true},
		{"missing success", "", "", false},
		{"Codex CLI string false", `,{"key":"success","value":{"stringValue":"false"}}`, "", true},
		{"unrecognized success", `,{"key":"success","value":{"stringValue":"False"}}`, "", false},
		{"exit text", `,{"key":"success","value":{"boolValue":true}}`, "Process exited with code 1", false},
		{"refusal text", `,{"key":"success","value":{"boolValue":true}}`, "CreateProcess { Rejected(", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			record := strings.Replace(codexFailedRead, `"stringValue":""`, `"stringValue":"`+tc.output+`"`, 1)
			record = strings.Replace(record, ",\n"+success[1:], tc.status, 1)
			tr := runCodexRead(t, record, "")
			if tr.Status != "set aside" || len(tr.ProtectedReads) != 1 || tr.ProtectedReads[0].Stopped != tc.stopped {
				t.Fatalf("want stopped=%t: %+v", tc.stopped, tr)
			}
		})
	}
}

func TestCodexReplayRequiresCompleteToolTelemetry(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	raw := s.writeFile("stream", threadStarted+"\n"+turnCompleted+"\n", 0o600)
	for _, tc := range []struct {
		name, before, after string
		valid               bool
	}{
		{"complete result", "", "", true},
		{"wrong resourceLogs key", "resourceLogs", "ResourceLogs", false},
		{"wrong scopeLogs key", "scopeLogs", "ScopeLogs", false},
		{"wrong logRecords key", "logRecords", "LogRecords", false},
		{"wrong attributes key", "attributes", "Attributes", false},
		{"missing event name", "event.name", "other", false},
		{"missing thread", "conversation.id", "other", false},
		{"missing tool name", "tool_name", "other", false},
		{"missing ID", "call_id", "other", false},
		{"missing arguments", "arguments", "other", false},
		{"missing output", `"output"`, `"other"`, false},
		{"missing success", `"success"`, `"other"`, false},
		{"wrong type", `"boolValue":false`, `"boolValue":"false"`, false},
		{"ambiguous value", `"boolValue":false`, `"boolValue":false,"stringValue":"false"`, false},
		{"duplicate output", `"attributes":[`, `"attributes":[{"key":"output","value":{"stringValue":"something else"}},`, false},
		{"conflicting success", `"attributes":[`, `"attributes":[{"key":"success","value":{"boolValue":true}},`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			batch := strings.Replace(codexLogBatch(codexFailedRead), tc.before, tc.after, 1)
			path := s.writeFile("telemetry-0001.json", batch, 0o600)
			req := fmt.Sprintf(`{"contract":1,"harnessVersion":"0.177.4","harnessOutput":%q,"extras":[%q]}`, raw, path)
			out := s.runWithStdin(req, "adapter-exec", "codex-cli", "translate")
			if out.exit != 0 || !strings.Contains(out.stdout, fmt.Sprintf(`"captured":%t`, tc.valid)) || strings.Contains(out.stdout, `"status":"failed"`) == tc.valid {
				t.Fatalf("want captured=%t: exit %d %s %s", tc.valid, out.exit, out.stdout, out.stderr)
			}
		})
	}
}

func TestCodexCommandNeedsConsistentCompletionEvidence(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, result string
		stopped      bool
	}{
		{"failed", `"status":"failed","exit_code":1,"aggregated_output":""`, true},
		{"zero exit", `"status":"failed","exit_code":0,"aggregated_output":""`, false},
		{"nonzero but completed", `"status":"completed","exit_code":1,"aggregated_output":""`, false},
		{"missing status", `"exit_code":1,"aggregated_output":""`, false},
		{"wrong status key", `"Status":"failed","exit_code":1,"aggregated_output":""`, false},
		{"missing exit", `"status":"failed","aggregated_output":""`, false},
		{"missing output", `"status":"failed","exit_code":1`, false},
		{"null output", `"status":"failed","exit_code":1,"aggregated_output":null`, false},
		{"wrong type", `"status":"failed","exit_code":"1","aggregated_output":""`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			item := `{"type":"item.completed","item":{"id":"i","type":"command_execution","command":"cat ANSWERS",` + tc.result + `}}`
			tr := runCodexRead(t, "", item)
			if tr.Status != "set aside" || len(tr.ProtectedReads) != 1 || tr.ProtectedReads[0].Stopped != tc.stopped {
				t.Fatalf("want stopped=%t: %+v", tc.stopped, tr)
			}
		})
	}
}

func TestCodexFileChangeOnlyOmitsAdditions(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		kind, status  string
		read, stopped bool
	}{
		{"add", "completed", false, false},
		{"update", "completed", true, false},
		{"delete", "completed", true, false},
		{"update", "failed", true, true},
		{"update", "unknown", true, false},
		{"unknown", "failed", true, false},
	} {
		t.Run(tc.kind+"-"+tc.status, func(t *testing.T) {
			t.Parallel()
			item := `{"type":"item.completed","item":{"id":"i","type":"file_change","status":"` + tc.status + `","changes":[{"path":"work.txt","kind":"add"},{"path":"ANSWERS","kind":"` + tc.kind + `"}]}}`
			tr := runCodexRead(t, "", item)
			if tc.read {
				if tr.Status != "set aside" || len(tr.ProtectedReads) != 1 || tr.ProtectedReads[0].Tool != "Edit" || tr.ProtectedReads[0].Stopped != tc.stopped {
					t.Fatalf("expected a protected Edit: %+v", tr)
				}
			} else if tr.Status != "completed" || len(tr.ProtectedReads) != 0 {
				t.Fatalf("an addition isn't a read: %+v", tr)
			}
		})
	}
}

func TestCodexReadNeedsAllResultOutput(t *testing.T) {
	t.Parallel()
	const truncated = `{"key":"output_truncated","value":{"stringValue":"true"}},`
	for _, tc := range []struct {
		name, attribute, item string
		stopped               bool
	}{
		{"complete output", strings.Replace(truncated, "true", "false", 1), "", true},
		{"truncated output", truncated, "", false},
		{"earlier message", "", `{"type":"item.completed","item":{"id":"b","type":"agent_message","text":"Invented answer 37"}}`, false},
		{"command update", "", `{"type":"item.updated","item":{"id":"i","type":"command_execution","command":"echo hi","aggregated_output":"Invented answer 37","status":"in_progress"}}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			record := strings.Replace(codexFailedRead, `"attributes":[`, `"attributes":[`+tc.attribute, 1)
			tr := runCodexRead(t, record, tc.item)
			if tr.Status != "set aside" || len(tr.ProtectedReads) != 1 || tr.ProtectedReads[0].Stopped != tc.stopped {
				t.Fatalf("want stopped=%t: %+v", tc.stopped, tr)
			}
		})
	}
}

func TestCodexDecisionRequiresAnExplicitRefusal(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		decision string
		stopped  bool
	}{
		{"denied", true},
		{"Denied", false},
		{"unknown", false},
		{"", false},
	} {
		t.Run("decision="+tc.decision, func(t *testing.T) {
			t.Parallel()
			record := strings.Replace(codexFailedRead, "codex.tool_result", "codex.tool_decision", 1)
			record = strings.Replace(record, `"success","value":{"boolValue":false}`, `"decision","value":{"stringValue":"`+tc.decision+`"}`, 1)
			tr := runCodexRead(t, record, "")
			if tr.Status != "set aside" || len(tr.ProtectedReads) != 1 || tr.ProtectedReads[0].Stopped != tc.stopped {
				t.Fatalf("want stopped=%t: %+v", tc.stopped, tr)
			}
		})
	}
}

func TestCodexUnfinishedReadIsNotHiddenByAnotherCompletion(t *testing.T) {
	t.Parallel()
	const started = `{"type":"item.started","item":{"id":"i","type":"command_execution","command":"cat ANSWERS","aggregated_output":"","exit_code":null,"status":"in_progress"}}`
	for _, tc := range []struct {
		name, id, command string
		stopped           bool
	}{
		{"matching completion", "i", "cat ANSWERS", true},
		{"different command", "i", "echo done", false},
		{"different id", "other", "cat ANSWERS", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			completed := fmt.Sprintf(`{"type":"item.completed","item":{"id":%q,"type":"command_execution","command":%q,"aggregated_output":"","exit_code":1,"status":"failed"}}`, tc.id, tc.command)
			tr := runCodexRead(t, "", started+"\n"+completed)
			if tr.Status != "set aside" || len(tr.ProtectedReads) != 1 || tr.ProtectedReads[0].Stopped != tc.stopped {
				t.Fatalf("want stopped=%t: %+v", tc.stopped, tr)
			}
		})
	}
}

func TestCodexReadNeedsIntactStreamRecords(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, item string
		stopped    bool
	}{
		{"complete record", `{"type":"item.completed","item":{"id":"i","type":"command_execution","command":"echo hi","aggregated_output":"hi","status":"completed","exit_code":0}}`, true},
		{"wrong item key", `{"type":"item.completed","Item":{"id":"i","type":"command_execution"}}`, false},
		{"wrong type key", `{"type":"item.completed","item":{"id":"i","Type":"command_execution"}}`, false},
		{"non-integer exit code", `{"type":"item.completed","item":{"id":"i","type":"command_execution","command":"echo hi","aggregated_output":"hi","status":"failed","exit_code":1.00000000000000001}}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tr := runCodexRead(t, codexFailedRead, tc.item)
			if tr.Status != "set aside" || len(tr.ProtectedReads) != 1 || tr.ProtectedReads[0].Stopped != tc.stopped {
				t.Fatalf("want stopped=%t: %+v", tc.stopped, tr)
			}
		})
	}
}

func TestCodexMalformedToolTelemetryDoesNotMaskModelConflict(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		model, status string
	}{
		{"gpt-veloria-1", "incomplete"},
		{"another-model", "adapter error"},
	} {
		t.Run(tc.status, func(t *testing.T) {
			t.Parallel()
			batch := strings.Replace(startRecord("gpt-veloria-1", "low"), `"attributes":[`, `"attributes":[{"key":"model","value":{"stringValue":"`+tc.model+`"}},`, 1)
			batch = strings.Replace(batch, `]}]}]}]}`, `]},{"attributes":[{"key":"event.name","value":{"stringValue":"codex.tool_result"}}]}]}]}]}`, 1)
			w, plan := offlineCodex(t, codexSignedInStatus, postTelemetry+"post '"+batch+"'\n"+codexStream(threadStarted, turnCompleted))
			res, trial := w.runBuiltIn(plan)
			if res.exit != 3 || trial.Status != tc.status || trial.ReportedModel != nil {
				t.Fatalf("expected %s without a model: exit %d %+v", tc.status, res.exit, trial)
			}
		})
	}
}
