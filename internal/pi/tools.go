package pi

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"

	"github.com/ivanhxlabs/evalspan/internal/harness"
	"github.com/ivanhxlabs/evalspan/internal/strictjson"
)

func ExtractToolCalls(harnessOutput io.Reader) ([]harness.ObservedTool, bool, error) {
	var calls []harness.ObservedTool
	byID := map[string]int{}
	malformed := false
	remaining := 64 << 20
	recordRequest := func(id, name string, args json.RawMessage) {
		if id == "" || name == "" || len(args) == 0 || args[0] != '{' {
			malformed = true
			return
		}
		if i, ok := byID[id]; ok {
			if calls[i].Name == name && bytes.Equal(calls[i].Input, args) {
				return
			}
			malformed = true
		}
		size := len(id) + len(name) + len(args)
		if size > remaining || len(calls) >= 65536 {
			malformed = true
			return
		}
		remaining -= size
		byID[id] = len(calls)
		calls = append(calls, harness.ObservedTool{ID: id, Name: name, Input: args})
	}
	recordResult := func(id string, isError *bool) {
		i, ok := byID[id]
		if !ok || isError == nil {
			malformed = true
			return
		}
		call := &calls[i]
		if call.Failed && !*isError || call.Succeeded && *isError {
			malformed = true
			return
		}
		call.Failed, call.Succeeded = *isError, !*isError
	}
	inspectMessage := func(raw json.RawMessage) {
		var m struct {
			Role       string          `json:"role"`
			ToolCallID string          `json:"toolCallId"`
			IsError    *bool           `json:"isError"`
			Content    json.RawMessage `json:"content"`
		}
		if err := strictjson.DecodeOpen(raw, &m); err != nil || m.Role == "" {
			malformed = true
			return
		}
		switch m.Role {
		case "assistant":
			var parts []struct {
				Type      string          `json:"type"`
				ID        string          `json:"id"`
				Name      string          `json:"name"`
				Arguments json.RawMessage `json:"arguments"`
			}
			if err := strictjson.DecodeOpen(m.Content, &parts); err != nil || parts == nil {
				malformed = true
				return
			}
			for _, p := range parts {
				if p.Type == "toolCall" {
					recordRequest(p.ID, p.Name, p.Arguments)
				}
			}
		case "toolResult":
			recordResult(m.ToolCallID, m.IsError)
		}
	}

	scanner := bufio.NewScanner(harnessOutput)
	scanner.Buffer(make([]byte, 64<<10), 64<<20)
	for scanner.Scan() {
		var rec struct {
			Type       string            `json:"type"`
			ToolCallID string            `json:"toolCallId"`
			ToolName   string            `json:"toolName"`
			Args       json.RawMessage   `json:"args"`
			IsError    *bool             `json:"isError"`
			Message    json.RawMessage   `json:"message"`
			Messages   []json.RawMessage `json:"messages"`
		}
		if err := strictjson.DecodeOpen(scanner.Bytes(), &rec); err != nil || rec.Type == "" {
			malformed = true
			continue
		}
		switch rec.Type {
		case "tool_execution_start":
			recordRequest(rec.ToolCallID, rec.ToolName, rec.Args)
		case "tool_execution_end":
			recordResult(rec.ToolCallID, rec.IsError)
		case "message_end":
			inspectMessage(rec.Message)
		case "agent_end":
			for _, rawMsg := range rec.Messages {
				inspectMessage(rawMsg)
			}
		}
	}
	if errors.Is(scanner.Err(), bufio.ErrTooLong) {
		return calls, true, nil
	}
	return calls, malformed, scanner.Err()
}
