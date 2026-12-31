package codexcli

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/harness"
	"github.com/ivanhxlabs/evalspan/internal/strictjson"
)

var codexExitCodePattern = regexp.MustCompile(`(?m)(?:Process )?[Ee]xited with code (\d+)`)

func ExtractToolCalls(harnessOutput []byte, telemetry [][]byte) ([]harness.ObservedTool, bool) {
	var out []harness.ObservedTool
	seenCmds := map[string]bool{}
	malformed := false

	for _, blob := range telemetry {
		var batch struct {
			ResourceLogs []struct {
				ScopeLogs []struct {
					LogRecords []struct {
						Attributes []struct {
							Key   string `json:"key"`
							Value *struct {
								String *string `json:"stringValue"`
								Bool   *bool   `json:"boolValue"`
							} `json:"value"`
						} `json:"attributes"`
					} `json:"logRecords"`
				} `json:"scopeLogs"`
			} `json:"resourceLogs"`
		}
		if err := strictjson.DecodeOpen(blob, &batch); err != nil {
			malformed = true
			continue
		}
		for _, rl := range batch.ResourceLogs {
			for _, sl := range rl.ScopeLogs {
				for _, lr := range sl.LogRecords {
					fields := map[string]string{}
					for _, a := range lr.Attributes {
						if a.Value == nil {
							continue
						}
						if a.Value.String != nil {
							fields[a.Key] = *a.Value.String
						} else if a.Value.Bool != nil {
							if *a.Value.Bool {
								fields[a.Key] = "true"
							} else {
								fields[a.Key] = "false"
							}
						}
					}
					switch fields["event.name"] {
					case "codex.tool_result":
						toolName := fields["tool_name"]
						if toolName == "" {
							continue
						}
						args := fields["arguments"]
						output := fields["output"]
						call := harness.ObservedTool{
							ID:       fields["call_id"],
							Name:     toolName,
							RawInput: args,
							Output:   output,
						}
						if trimmed := strings.TrimSpace(args); len(trimmed) > 0 && trimmed[0] == '{' {
							call.Input = json.RawMessage(trimmed)
						}
						success := fields["success"] == "true"
						if toolName == "exec_command" || toolName == "shell_command" {
							if !success {
								call.Failed = true
							} else if m := codexExitCodePattern.FindStringSubmatch(output); m != nil && m[1] != "0" {
								call.Failed = true
							} else if strings.Contains(output, "CreateProcess {") || strings.Contains(output, "Rejected(") {
								call.Failed = true
								call.Refused = true
							} else {
								call.Succeeded = true
							}
							seenCmds[args] = true
						} else {
							if success {
								call.Succeeded = true
							} else {
								call.Failed = true
								if strings.Contains(output, "Permission denied") || strings.Contains(output, "Operation not permitted") || strings.Contains(output, "approval request failed") {
									call.Refused = true
								}
							}
						}
						out = append(out, call)
					case "codex.tool_decision":
						toolName := fields["tool_name"]
						decision := strings.ToLower(fields["decision"])
						if toolName == "" || (decision != "denied" && decision != "rejected" && decision != "abort") {
							continue
						}
						args := fields["arguments"]
						call := harness.ObservedTool{
							ID:       fields["call_id"],
							Name:     toolName,
							RawInput: args,
							Refused:  true,
							Failed:   true,
						}
						if trimmed := strings.TrimSpace(args); len(trimmed) > 0 && trimmed[0] == '{' {
							call.Input = json.RawMessage(trimmed)
						}
						out = append(out, call)
					}
				}
			}
		}
	}

	for line := range bytes.Lines(harnessOutput) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var ev struct {
			Type string `json:"type"`
			Item *struct {
				ID               string `json:"id"`
				Type             string `json:"type"`
				Command          string `json:"command"`
				AggregatedOutput string `json:"aggregated_output"`
				ExitCode         *int   `json:"exit_code"`
				Status           string `json:"status"`
				Changes          []struct {
					Path string `json:"path"`
				} `json:"changes"`
			} `json:"item"`
		}
		if err := strictjson.DecodeOpen(line, &ev); err != nil {
			malformed = true
			continue
		}
		if ev.Item == nil {
			continue
		}
		if ev.Type != "item.completed" {
			continue
		}
		switch ev.Item.Type {
		case "command_execution":
			if ev.Item.Command == "" {
				continue
			}
			input, _ := json.Marshal(map[string]string{"command": ev.Item.Command})
			if seenCmds[string(input)] {
				continue
			}
			alreadyCovered := false
			for _, existing := range out {
				if (existing.Name == "exec_command" || existing.Name == "shell_command") && strings.Contains(existing.RawInput, ev.Item.Command) {
					alreadyCovered = true
					break
				}
			}
			if alreadyCovered {
				continue
			}
			call := harness.ObservedTool{
				ID:     ev.Item.ID,
				Name:   "command_execution",
				Input:  input,
				Output: ev.Item.AggregatedOutput,
			}
			if ev.Item.ExitCode != nil && *ev.Item.ExitCode != 0 || ev.Item.Status == "failed" {
				call.Failed = true
			} else if ev.Item.ExitCode != nil && *ev.Item.ExitCode == 0 {
				call.Succeeded = true
			}
			out = append(out, call)
		case "file_change":
			for _, ch := range ev.Item.Changes {
				if ch.Path == "" {
					continue
				}
				input, _ := json.Marshal(map[string]string{"file_path": ch.Path})
				out = append(out, harness.ObservedTool{
					ID:        ev.Item.ID,
					Name:      "Write",
					Input:     input,
					Succeeded: ev.Item.Status != "failed",
					Failed:    ev.Item.Status == "failed",
				})
			}
		}
	}
	return out, malformed
}
