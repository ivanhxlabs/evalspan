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

	"github.com/ivanhxlabs/evalspan/internal/strictjson"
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

	mu             sync.Mutex
	planned        bool
	turns          [][]ResponsesCall
	offered        []OfferedTool
	firstInputText []string
	results        map[string]string
	issued         map[string]bool
	err            error
}

func StartResponsesScript(plan func([]OfferedTool) [][]ResponsesCall) (*ResponsesScript, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	s := &ResponsesScript{plan: plan, listener: l, results: map[string]string{}, issued: map[string]bool{}}
	s.server = &http.Server{Handler: http.HandlerFunc(s.serve), ReadHeaderTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second}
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

func (s *ResponsesScript) Results() (offered []OfferedTool, results map[string]string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]OfferedTool(nil), s.offered...), maps.Clone(s.results), s.err
}

func (s *ResponsesScript) Called() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.planned
}

func (s *ResponsesScript) FirstInputTexts() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.firstInputText...)
}

func extractInputTexts(input []json.RawMessage) ([]string, error) {
	var texts []string
	for _, raw := range input {
		var item map[string]json.RawMessage
		if err := strictjson.DecodeOpen(raw, &item); err != nil {
			return nil, fmt.Errorf("invalid input item: %w", err)
		}
		content := item["content"]
		if rawType, ok := item["type"]; ok {
			var typ string
			if err := strictjson.Decode(rawType, &typ); err != nil {
				return nil, fmt.Errorf("invalid input item type: %w", err)
			}
			if typ == "additional_tools" && content == nil {
				if rawRole, ok := item["role"]; ok {
					var role string
					if err := strictjson.Decode(rawRole, &role); err != nil {
						return nil, fmt.Errorf("invalid additional_tools role: %w", err)
					}
					if role != "developer" {
						return nil, errors.New("unsupported additional_tools role")
					}
				}
				continue
			}
			if typ != "message" {
				return nil, errors.New("unsupported input item type")
			}
		}
		var role string
		if err := strictjson.Decode(item["role"], &role); err != nil {
			return nil, fmt.Errorf("invalid input message role: %w", err)
		}
		if role != "user" && role != "developer" && role != "system" {
			return nil, errors.New("unsupported input message role")
		}
		if len(content) > 0 && content[0] == '"' {
			var text string
			if err := strictjson.Decode(content, &text); err != nil {
				return nil, fmt.Errorf("invalid input text: %w", err)
			}
			texts = append(texts, text)
			continue
		}
		var parts []struct {
			Type string  `json:"type"`
			Text *string `json:"text"`
		}
		if err := strictjson.Decode(content, &parts); err != nil {
			return nil, fmt.Errorf("invalid input content: %w", err)
		}
		if len(parts) == 0 {
			return nil, errors.New("missing input content")
		}
		for _, part := range parts {
			if part.Type != "input_text" || part.Text == nil {
				return nil, errors.New("invalid input text part")
			}
			texts = append(texts, *part.Text)
		}
	}
	return texts, nil
}

func extractOfferedTools(tools []json.RawMessage, input []json.RawMessage) ([]OfferedTool, error) {
	groups := [][]json.RawMessage{tools}
	for _, raw := range input {
		var item struct {
			Type    json.RawMessage `json:"type"`
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
			Tools   json.RawMessage `json:"tools"`
		}
		if err := json.Unmarshal(raw, &item); err != nil {
			return nil, fmt.Errorf("invalid input item: %w", err)
		}
		if len(item.Type) == 0 {
			content := strings.TrimSpace(string(item.Content))
			if (item.Role == "user" || item.Role == "developer" || item.Role == "system") &&
				len(content) > 0 && (content[0] == '"' || content[0] == '[') && item.Tools == nil {
				continue
			}
			return nil, errors.New("missing input item type")
		}
		var itemType string
		if err := strictjson.Decode(item.Type, &itemType); err != nil || itemType == "" {
			return nil, errors.New("missing input item type")
		}
		if itemType == "additional_tools" {
			var group []json.RawMessage
			if len(item.Tools) == 0 || string(item.Tools) == "null" || json.Unmarshal(item.Tools, &group) != nil {
				return nil, errors.New("invalid additional_tools declaration")
			}
			groups = append(groups, group)
		}
	}
	var out []OfferedTool
	for _, group := range groups {
		for _, raw := range group {
			var t struct {
				Type  string          `json:"type"`
				Name  string          `json:"name"`
				Tools json.RawMessage `json:"tools"`
			}
			if err := json.Unmarshal(raw, &t); err != nil {
				return nil, fmt.Errorf("invalid tool declaration: %w", err)
			}
			switch t.Type {
			case "tool_search", "web_search":
				continue
			case "function", "custom", "namespace":
				if strings.TrimSpace(t.Name) == "" {
					return nil, errors.New("missing tool name")
				}
			default:
				return nil, errors.New("invalid tool declaration type")
			}
			if t.Type != "namespace" {
				out = append(out, OfferedTool{Name: t.Name, Type: t.Type})
				continue
			}
			var children []json.RawMessage
			if len(t.Tools) == 0 || string(t.Tools) == "null" || json.Unmarshal(t.Tools, &children) != nil {
				return nil, errors.New("invalid namespace declaration")
			}
			for _, child := range children {
				var c struct {
					Type string `json:"type"`
					Name string `json:"name"`
				}
				if json.Unmarshal(child, &c) != nil || (c.Type != "function" && c.Type != "custom") || strings.TrimSpace(c.Name) == "" {
					return nil, errors.New("invalid namespace tool declaration")
				}
				out = append(out, OfferedTool{Namespace: t.Name, Name: c.Name, Type: c.Type})
			}
		}
	}
	return out, nil
}

func collectResponsesOutputs(input []json.RawMessage) (map[string]string, error) {
	out := map[string]string{}
	for _, raw := range input {
		var item struct {
			Type   string          `json:"type"`
			CallID string          `json:"call_id"`
			Output json.RawMessage `json:"output"`
		}
		if err := json.Unmarshal(raw, &item); err != nil {
			return nil, fmt.Errorf("invalid input item: %w", err)
		}
		if !strings.HasSuffix(item.Type, "_output") {
			continue
		}
		if item.Type != "function_call_output" && item.Type != "custom_tool_call_output" {
			return nil, errors.New("unexpected tool output type")
		}
		if item.CallID == "" || len(item.Output) == 0 || string(item.Output) == "null" {
			return nil, errors.New("invalid tool output")
		}
		text, err := decodeResponsesOutput(item.Output)
		if err != nil {
			return nil, err
		}
		if prior, ok := out[item.CallID]; ok && prior != text {
			return nil, errors.New("contradictory tool outputs")
		}
		out[item.CallID] = text
	}
	return out, nil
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

func decodeResponsesOutput(raw json.RawMessage) (string, error) {
	if raw[0] == '"' {
		var text string
		err := json.Unmarshal(raw, &text)
		return text, err
	}
	var parts []struct {
		Type     string  `json:"type"`
		Text     *string `json:"text"`
		ImageURL string  `json:"image_url"`
	}
	if err := json.Unmarshal(raw, &parts); err != nil {
		return "", fmt.Errorf("invalid tool output: %w", err)
	}
	var b strings.Builder
	for _, p := range parts {
		switch {
		case p.Type == "input_text" && p.Text != nil && p.ImageURL == "":
			b.WriteString(*p.Text)
		case p.Type == "input_image" && p.ImageURL != "" && p.Text == nil:
			b.WriteString(p.ImageURL)
		default:
			return "", errors.New("invalid tool output part")
		}
		b.WriteByte('\n')
	}
	return b.String(), nil
}

func responsesToolItem(call ResponsesCall, codeMode bool) map[string]any {
	raw, custom := call.Args.(string)
	if codeMode && (!custom || call.Tool != "exec") {
		argJSON, _ := json.Marshal(call.Args)
		js := fmt.Sprintf("const r = await tools.%s(%s); text(typeof r === 'string' ? r : (r && typeof r.output === 'string' ? r.output : JSON.stringify(r)));", call.Tool, string(argJSON))
		return map[string]any{
			"type": "custom_tool_call", "id": "fc_" + call.ID, "call_id": call.ID,
			"status": "completed", "name": "exec", "input": js,
		}
	}
	if custom {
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

func responsesEvents(id, model string, items []map[string]any, usage map[string]any) []map[string]any {
	created := map[string]any{"id": id, "status": "in_progress"}
	completed := map[string]any{"id": id, "status": "completed", "usage": usage}
	if model != "" {
		created["model"] = model
		completed["model"] = model
	}
	events := []map[string]any{
		{"type": "response.created", "response": created},
	}
	output := make([]any, 0, len(items))
	for i, item := range items {
		events = append(events, map[string]any{"type": "response.output_item.done", "output_index": i, "item": item})
		output = append(output, item)
	}
	completed["output"] = output
	events = append(events, map[string]any{
		"type":     "response.completed",
		"response": completed,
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
	body, readErr := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<20))
	s.mu.Lock()
	defer s.mu.Unlock()
	fail := func(err error) {
		if s.err == nil {
			s.err = err
		}
		http.Error(w, "invalid Responses request", http.StatusBadRequest)
	}
	if readErr != nil {
		fail(fmt.Errorf("unreadable request: %w", readErr))
		return
	}
	var req struct {
		Model *string           `json:"model"`
		Input []json.RawMessage `json:"input"`
		Tools []json.RawMessage `json:"tools"`
	}
	if err := strictjson.DecodeOpen(body, &req); err != nil {
		fail(errors.New("unreadable Responses request"))
		return
	}
	if req.Model == nil {
		fail(errors.New("missing model"))
		return
	}
	offered, err := extractOfferedTools(req.Tools, req.Input)
	if err != nil {
		fail(err)
		return
	}
	outputs, err := collectResponsesOutputs(req.Input)
	if err != nil {
		fail(err)
		return
	}
	for id, output := range outputs {
		if !s.issued[id] {
			fail(errors.New("output for unissued call"))
			return
		}
		if prior, ok := s.results[id]; ok && prior != output {
			fail(fmt.Errorf("contradictory output for %s", id))
			return
		}
	}
	maps.Copy(s.results, outputs)
	if !s.planned {
		texts, err := extractInputTexts(req.Input)
		if err != nil {
			fail(err)
			return
		}
		s.planned = true
		s.offered = offered
		s.firstInputText = texts
		if s.plan != nil {
			s.turns = s.plan(offered)
		}
	}
	nextCalls, turnIndex := nextUnansweredTurn(s.turns, func(c ResponsesCall) string { return c.ID }, s.results)
	codeMode := IsCodeMode(s.offered)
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
	_, contentType, out := eventStream(responsesEvents(fmt.Sprintf("resp_check_%d", turnIndex), *req.Model, items, usage))
	w.Header().Set("Content-Type", contentType)
	if _, err := w.Write(out); err != nil {
		s.err = fmt.Errorf("couldn't issue probe calls: %w", err)
		return
	}
	for _, call := range nextCalls {
		s.issued[call.ID] = true
	}
}
