package pi

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/harness"
	"github.com/ivanhxlabs/evalspan/internal/strictjson"
)

func ExtractToolCalls(harnessOutput []byte) ([]harness.ObservedTool, bool) {
	var order []string
	byID := map[string]*harness.ObservedTool{}
	var anon []harness.ObservedTool
	malformed := false

	objectJSON := func(raw json.RawMessage) (json.RawMessage, string) {
		trimmed := bytes.TrimSpace(raw)
		if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
			return nil, ""
		}
		if trimmed[0] == '{' {
			return trimmed, ""
		}
		malformed = true
		return nil, string(trimmed)
	}

	upsert := func(id, name string, input json.RawMessage) *harness.ObservedTool {
		obj, rawStr := objectJSON(input)
		if id == "" {
			anon = append(anon, harness.ObservedTool{Name: name, Input: obj, RawInput: rawStr})
			return &anon[len(anon)-1]
		}
		cur, ok := byID[id]
		if !ok {
			cur = &harness.ObservedTool{ID: id, Name: name, Input: obj, RawInput: rawStr}
			byID[id] = cur
			order = append(order, id)
			return cur
		}
		if cur.Name == "" && name != "" {
			cur.Name = name
		}
		if len(cur.Input) == 0 && len(obj) > 0 {
			cur.Input = obj
		}
		if cur.RawInput == "" && rawStr != "" {
			cur.RawInput = rawStr
		}
		return cur
	}

	recordResult := func(id, name string, isError bool, text string) {
		if id == "" {
			return
		}
		cur := upsert(id, name, nil)
		if text != "" {
			if cur.Output == "" {
				cur.Output = text
			} else if !strings.Contains(cur.Output, text) {
				cur.Output += "\n" + text
			}
		}
		if isError {
			cur.Failed = true
		} else {
			cur.Succeeded = true
		}
	}

	decodeTextParts := func(raw json.RawMessage) (string, bool) {
		var parts []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if err := strictjson.DecodeOpen(raw, &parts); err != nil {
			return "", false
		}
		var b strings.Builder
		for _, p := range parts {
			if p.Text != "" {
				if b.Len() > 0 {
					b.WriteByte('\n')
				}
				b.WriteString(p.Text)
			}
		}
		return b.String(), true
	}

	extractText := func(raw json.RawMessage) string {
		trimmed := bytes.TrimSpace(raw)
		if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
			return ""
		}
		if trimmed[0] == '"' {
			var s string
			if err := strictjson.DecodeOpen(trimmed, &s); err != nil {
				malformed = true
				return ""
			}
			return s
		}
		if trimmed[0] == '[' {
			if s, ok := decodeTextParts(trimmed); ok {
				return s
			}
			malformed = true
			return string(trimmed)
		}
		var obj struct {
			Content json.RawMessage `json:"content"`
		}
		if err := strictjson.DecodeOpen(trimmed, &obj); err == nil && len(obj.Content) > 0 {
			if s, ok := decodeTextParts(obj.Content); ok {
				return s
			}
			malformed = true
		} else if err != nil {
			malformed = true
		}
		return string(trimmed)
	}

	inspectMessage := func(raw json.RawMessage) {
		if len(bytes.TrimSpace(raw)) == 0 {
			return
		}
		var m struct {
			Role       string          `json:"role"`
			ToolCallID string          `json:"toolCallId"`
			ToolName   string          `json:"toolName"`
			IsError    bool            `json:"isError"`
			Content    json.RawMessage `json:"content"`
		}
		if err := strictjson.DecodeOpen(raw, &m); err != nil {
			malformed = true
			return
		}
		switch m.Role {
		case "assistant":
			trimmedContent := bytes.TrimSpace(m.Content)
			if len(trimmedContent) == 0 || trimmedContent[0] != '[' {
				return
			}
			var parts []struct {
				Type      string          `json:"type"`
				ID        string          `json:"id"`
				Name      string          `json:"name"`
				Arguments json.RawMessage `json:"arguments"`
			}
			if err := strictjson.DecodeOpen(trimmedContent, &parts); err != nil {
				malformed = true
				return
			}
			for _, p := range parts {
				if p.Type == "toolCall" && p.Name != "" {
					upsert(p.ID, p.Name, p.Arguments)
				}
			}
		case "toolResult":
			recordResult(m.ToolCallID, m.ToolName, m.IsError, extractText(m.Content))
		}
	}

	for line := range bytes.Lines(harnessOutput) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var rec struct {
			Type       string            `json:"type"`
			ToolCallID string            `json:"toolCallId"`
			ToolName   string            `json:"toolName"`
			Args       json.RawMessage   `json:"args"`
			Result     json.RawMessage   `json:"result"`
			IsError    bool              `json:"isError"`
			Message    json.RawMessage   `json:"message"`
			Messages   []json.RawMessage `json:"messages"`
		}
		if err := strictjson.DecodeOpen(line, &rec); err != nil {
			malformed = true
			continue
		}
		switch rec.Type {
		case "tool_execution_start":
			if rec.ToolName != "" {
				upsert(rec.ToolCallID, rec.ToolName, rec.Args)
			}
		case "tool_execution_end":
			recordResult(rec.ToolCallID, rec.ToolName, rec.IsError, extractText(rec.Result))
		case "message_end":
			inspectMessage(rec.Message)
		case "agent_end":
			for _, rawMsg := range rec.Messages {
				inspectMessage(rawMsg)
			}
		}
	}

	out := make([]harness.ObservedTool, 0, len(order)+len(anon))
	for _, id := range order {
		out = append(out, *byID[id])
	}
	out = append(out, anon...)
	return out, malformed
}
