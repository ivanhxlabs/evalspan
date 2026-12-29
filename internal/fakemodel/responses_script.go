package fakemodel

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

type OfferedTool struct {
	Namespace string
	Name      string
	Type      string
}

type ResponsesCall struct {
	ID   string
	Tool string
	Args any
}

type ResponsesScript struct {
	plan     func([]OfferedTool) [][]ResponsesCall
	listener net.Listener
	server   *http.Server

	mu      sync.Mutex
	planned bool
	turns   [][]ResponsesCall
	offered []OfferedTool
	results map[string]string
}

func StartResponsesScript(plan func([]OfferedTool) [][]ResponsesCall) (*ResponsesScript, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	s := &ResponsesScript{plan: plan, listener: l, results: map[string]string{}}
	s.server = &http.Server{Handler: http.HandlerFunc(s.serve), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = s.server.Serve(l) }()
	return s, nil
}

func (s *ResponsesScript) URL() string { return "http://" + s.listener.Addr().String() }

func (s *ResponsesScript) Close() error {
	if err := s.server.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
		return err
	}
	return nil
}

func (s *ResponsesScript) Results() (offered []OfferedTool, results map[string]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]OfferedTool(nil), s.offered...), maps.Clone(s.results)
}

func extractOfferedTools(tools []json.RawMessage, input []json.RawMessage) []OfferedTool {
	var groups [][]json.RawMessage
	if len(tools) > 0 {
		groups = append(groups, tools)
	}
	for _, raw := range input {
		var item struct {
			Type  string            `json:"type"`
			Tools []json.RawMessage `json:"tools"`
		}
		if json.Unmarshal(raw, &item) == nil && item.Type == "additional_tools" && len(item.Tools) > 0 {
			groups = append(groups, item.Tools)
		}
	}
	var out []OfferedTool
	for _, group := range groups {
		for _, raw := range group {
			var t struct {
				Type  string `json:"type"`
				Name  string `json:"name"`
				Tools []struct {
					Type string `json:"type"`
					Name string `json:"name"`
				} `json:"tools"`
			}
			if json.Unmarshal(raw, &t) != nil {
				continue
			}
			if t.Type == "namespace" {
				for _, child := range t.Tools {
					out = append(out, OfferedTool{Namespace: t.Name, Name: child.Name, Type: child.Type})
				}
				continue
			}
			out = append(out, OfferedTool{Name: t.Name, Type: t.Type})
		}
	}
	return out
}

func IsCodeMode(offered []OfferedTool) bool {
	for _, t := range offered {
		if (t.Namespace == "" || t.Namespace == "functions") && t.Name == "exec" && t.Type == "custom" {
			return true
		}
	}
	return false
}

func nextUnansweredTurn[T any](turns [][]T, id func(T) string, outputs map[string]string) ([]T, int) {
	turnIndex := 0
	for i, turn := range turns {
		if len(turn) == 0 {
			continue
		}
		allAnswered := true
		for _, item := range turn {
			if _, ok := outputs[id(item)]; !ok {
				allAnswered = false
				break
			}
		}
		if !allAnswered {
			return turn, i
		}
		turnIndex = i + 1
	}
	return nil, turnIndex
}

func collectResponsesOutputs(input []json.RawMessage) map[string]string {
	out := map[string]string{}
	for _, raw := range input {
		var item struct {
			Type   string          `json:"type"`
			CallID string          `json:"call_id"`
			Output json.RawMessage `json:"output"`
		}
		if json.Unmarshal(raw, &item) != nil || !strings.HasSuffix(item.Type, "_output") || item.CallID == "" {
			continue
		}
		out[item.CallID] = decodeResponsesOutput(item.Output)
	}
	return out
}

func decodeResponsesOutput(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var rawParts []json.RawMessage
	if json.Unmarshal(raw, &rawParts) != nil {
		return string(raw)
	}
	var b strings.Builder
	for _, rawPart := range rawParts {
		var p struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(rawPart, &p) == nil && p.Type == "input_text" {
			var obj struct {
				Output *string `json:"output"`
			}
			if json.Unmarshal([]byte(p.Text), &obj) == nil && obj.Output != nil {
				b.WriteString(*obj.Output)
			} else {
				b.WriteString(p.Text)
			}
		} else {
			b.Write(rawPart)
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func responsesToolItem(call ResponsesCall, codeMode bool) map[string]any {
	if codeMode {
		argJSON, _ := json.Marshal(call.Args)
		js := fmt.Sprintf("const r = await tools.%s(%s); text(typeof r === 'string' ? r : (r && typeof r.output === 'string' ? r.output : JSON.stringify(r)));", call.Tool, string(argJSON))
		return map[string]any{
			"type": "custom_tool_call", "id": "fc_" + call.ID, "call_id": call.ID,
			"status": "completed", "name": "exec", "input": js,
		}
	}
	if raw, ok := call.Args.(string); ok {
		return map[string]any{
			"type": "custom_tool_call", "id": "fc_" + call.ID, "call_id": call.ID,
			"status": "completed", "name": call.Tool, "input": raw,
		}
	}
	argJSON, _ := json.Marshal(call.Args)
	return map[string]any{
		"type": "function_call", "id": "fc_" + call.ID, "call_id": call.ID,
		"status": "completed", "name": call.Tool, "arguments": string(argJSON),
	}
}

func responsesEvents(id string, items []map[string]any, usage map[string]any) []map[string]any {
	events := []map[string]any{
		{"type": "response.created", "response": map[string]any{"id": id, "status": "in_progress"}},
	}
	output := make([]any, 0, len(items))
	for i, item := range items {
		events = append(events, map[string]any{"type": "response.output_item.done", "output_index": i, "item": item})
		output = append(output, item)
	}
	events = append(events, map[string]any{
		"type": "response.completed",
		"response": map[string]any{
			"id": id, "status": "completed", "output": output, "usage": usage,
		},
	})
	for i, e := range events {
		e["sequence_number"] = i
	}
	return events
}

func (s *ResponsesScript) serve(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodConnect {
		http.Error(w, "refused by launch check fake model", http.StatusBadGateway)
		return
	}
	if r.URL.Path == "/v1/responses" && strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		status, ct, out := jsonReply(http.StatusUpgradeRequired, map[string]any{"error": map[string]any{"message": "the fake model service answers over HTTP only"}})
		w.Header().Set("Content-Type", ct)
		w.WriteHeader(status)
		_, _ = w.Write(out)
		return
	}
	if r.Method != http.MethodPost || r.URL.Path != "/v1/responses" {
		status, ct, out := jsonReply(http.StatusNotFound, map[string]any{"error": map[string]any{"message": "not served by the launch check fake model"}})
		w.Header().Set("Content-Type", ct)
		w.WriteHeader(status)
		_, _ = w.Write(out)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 64<<20))
	if err != nil {
		http.Error(w, "unreadable request", http.StatusBadRequest)
		return
	}
	var req struct {
		Model *string           `json:"model"`
		Input []json.RawMessage `json:"input"`
		Tools []json.RawMessage `json:"tools"`
	}
	if err := json.Unmarshal(body, &req); err != nil || req.Model == nil {
		http.Error(w, "unreadable request", http.StatusBadRequest)
		return
	}
	offered := extractOfferedTools(req.Tools, req.Input)
	outputs := collectResponsesOutputs(req.Input)

	s.mu.Lock()
	maps.Copy(s.results, outputs)
	if !s.planned {
		s.planned = true
		s.offered = offered
		if s.plan != nil {
			s.turns = s.plan(offered)
		}
	}
	nextCalls, turnIndex := nextUnansweredTurn(s.turns, func(c ResponsesCall) string { return c.ID }, s.results)
	codeMode := IsCodeMode(s.offered)
	s.mu.Unlock()

	var items []map[string]any
	if len(nextCalls) > 0 {
		for _, call := range nextCalls {
			items = append(items, responsesToolItem(call, codeMode))
		}
	} else {
		items = []map[string]any{{
			"type": "message", "id": fmt.Sprintf("msg_check_%d", turnIndex), "role": "assistant", "status": "completed",
			"content": []any{map[string]any{"type": "output_text", "text": "Done.", "annotations": []any{}}},
		}}
	}
	usage := map[string]any{
		"input_tokens": 1, "output_tokens": 1, "total_tokens": 2,
		"input_tokens_details":  map[string]any{"cached_tokens": 0},
		"output_tokens_details": map[string]any{"reasoning_tokens": 0},
	}
	_, contentType, out := eventStream(responsesEvents(fmt.Sprintf("resp_check_%d", turnIndex), items, usage))
	w.Header().Set("Content-Type", contentType)
	_, _ = w.Write(out)
}
