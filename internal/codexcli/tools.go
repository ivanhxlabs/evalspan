package codexcli

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/harness"
	"github.com/ivanhxlabs/evalspan/internal/strictjson"
)

func ExtractToolCalls(harnessOutput []byte, telemetry [][]byte) ([]harness.ObservedTool, bool) {
	var out []harness.ObservedTool
	malformed := false

	for _, blob := range telemetry {
		err := visitTelemetry(blob, func(fields map[string]string) {
			if fields["output_truncated"] == "true" {
				malformed = true
			}
			call := harness.ObservedTool{
				ID: fields["call_id"], Name: fields["tool_name"],
				RawInput: fields["arguments"], Output: fields["output"],
			}
			switch fields["event.name"] {
			case "codex.tool_result":
				call.Succeeded = fields["success"] == "true"
				call.Failed = fields["success"] == "false"
			case "codex.tool_decision":
				switch fields["decision"] {
				case "denied", "rejected", "abort":
					call.Refused, call.Failed = true, true
				case "approved":
					if call.Output == "" {
						return
					}
				}
			default:
				if call.Output == "" {
					return
				}
			}
			if args := strings.TrimSpace(call.RawInput); strings.HasPrefix(args, "{") {
				call.Input = json.RawMessage(args)
			}
			out = append(out, call)
		})
		if err != nil {
			malformed = true
		}
	}

	type streamRequest struct{ id, name, input string }
	pending := map[streamRequest]int{}
	observe := func(call harness.ObservedTool, done bool) {
		key := streamRequest{call.ID, call.Name, string(call.Input)}
		if idx, exists := pending[key]; exists {
			if done {
				out[idx], call = call, out[idx]
				delete(pending, key)
			}
			if call.Output != "" {
				out = append(out, harness.ObservedTool{Output: call.Output})
			}
			return
		}
		if !done {
			pending[key] = len(out)
		}
		out = append(out, call)
	}
	for line := range bytes.Lines(harnessOutput) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var ev map[string]json.RawMessage
		if err := strictjson.DecodeOpen(line, &ev); err != nil {
			malformed = true
			continue
		}
		var event string
		if err := strictjson.Decode(ev["type"], &event); err != nil || event == "" {
			malformed = true
			continue
		}
		done := event == "item.completed"
		if !done && event != "item.started" && event != "item.updated" {
			continue
		}
		var item map[string]json.RawMessage
		if err := strictjson.Decode(ev["item"], &item); err != nil {
			malformed = true
			continue
		}
		field := func(key string) string {
			var value string
			if raw, ok := item[key]; ok {
				if err := strictjson.Decode(raw, &value); err != nil {
					malformed = true
				}
			}
			return value
		}
		kind := field("type")
		if strings.TrimSpace(kind) == "" {
			malformed = true
		}
		if text := field("text"); text != "" {
			out = append(out, harness.ObservedTool{Output: text})
		}
		id, status := field("id"), field("status")
		switch kind {
		case "command_execution":
			command, output := field("command"), field("aggregated_output")
			input, _ := json.Marshal(map[string]string{"command": command})
			call := harness.ObservedTool{
				ID: id, Name: "command_execution", Input: input, Output: output,
			}
			if !done {
				observe(call, false)
				continue
			}
			var code int32
			err := strictjson.Decode(item["exit_code"], &code)
			if strings.TrimSpace(id) == "" || strings.TrimSpace(command) == "" || item["aggregated_output"] == nil || err != nil {
				malformed = true
			} else if status == "failed" && code != 0 {
				call.Failed = true
			} else if status == "completed" && code == 0 {
				call.Succeeded = true
			} else {
				malformed = true
			}
			observe(call, true)
		case "file_change":
			var changes []any
			if err := strictjson.Decode(item["changes"], &changes); err != nil || len(changes) == 0 || strings.TrimSpace(id) == "" || (done && status != "completed" && status != "failed") {
				malformed = true
			}
			for _, raw := range changes {
				ch, _ := raw.(map[string]any)
				path, _ := ch["path"].(string)
				if strings.TrimSpace(path) == "" {
					malformed = true
					continue
				}
				if ch["kind"] == "add" {
					continue
				}
				if ch["kind"] != "update" && ch["kind"] != "delete" {
					malformed = true
				}
				input, _ := json.Marshal(map[string]string{"file_path": path})
				observe(harness.ObservedTool{
					ID: id, Name: "Edit", Input: input,
					Succeeded: done && status == "completed", Failed: done && status == "failed",
				}, done)
			}
		}
	}
	return out, malformed || len(pending) != 0
}
