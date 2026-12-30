package fakemodel

import (
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

type ToolRequest struct {
	ID    string         `json:"id"`
	Name  string         `json:"name"`
	Input map[string]any `json:"input"`
}

type ToolResult struct {
	IsError bool
	Text    string
}

type turns struct {
	requests [][]ToolRequest
}

type messagesRequest struct {
	Model    *string `json:"model"`
	Messages []struct {
		Content json.RawMessage `json:"content"`
	} `json:"messages"`
	Tools []struct {
		Name string `json:"name"`
	} `json:"tools"`
}

func (r messagesRequest) results() (answered int, results map[string]ToolResult) {
	results = map[string]ToolResult{}
	for _, m := range r.Messages {
		var blocks []struct {
			Type      string          `json:"type"`
			ToolUseID string          `json:"tool_use_id"`
			IsError   bool            `json:"is_error"`
			Content   json.RawMessage `json:"content"`
		}
		if json.Unmarshal(m.Content, &blocks) != nil {
			continue
		}
		seen := false
		for _, b := range blocks {
			if b.Type == "tool_result" {
				seen = true
				results[b.ToolUseID] = ToolResult{IsError: b.IsError, Text: resultText(b.Content)}
			}
		}
		if seen {
			answered++
		}
	}
	return answered, results
}

func (t turns) next(r messagesRequest) (id string, requests []ToolRequest) {
	answered, _ := r.results()
	id = "msg_fake_" + strconv.Itoa(answered)
	if len(r.Tools) == 0 || answered >= len(t.requests) {
		return id, nil
	}
	return id, t.requests[answered]
}

func toolUseEvents(requests []ToolRequest) []map[string]any {
	var events []map[string]any
	for i, c := range requests {
		input, _ := json.Marshal(c.Input)
		events = append(events,
			map[string]any{"type": "content_block_start", "index": i, "content_block": map[string]any{"type": "tool_use", "id": c.ID, "name": c.Name, "input": map[string]any{}}},
			map[string]any{"type": "content_block_delta", "index": i, "delta": map[string]any{"type": "input_json_delta", "partial_json": string(input)}},
			map[string]any{"type": "content_block_stop", "index": i})
	}
	return events
}

func messageEvents(id, model string, usage map[string]any, text string, requests []ToolRequest) []map[string]any {
	events := []map[string]any{{"type": "message_start", "message": map[string]any{"id": id, "type": "message", "role": "assistant", "model": model, "content": []any{}, "stop_reason": nil, "stop_sequence": nil, "usage": usage}}}
	stop := "end_turn"
	if len(requests) > 0 {
		stop = "tool_use"
		events = append(events, toolUseEvents(requests)...)
	} else {
		events = append(events,
			map[string]any{"type": "content_block_start", "index": 0, "content_block": map[string]any{"type": "text", "text": ""}},
			map[string]any{"type": "content_block_delta", "index": 0, "delta": map[string]any{"type": "text_delta", "text": text}},
			map[string]any{"type": "content_block_stop", "index": 0})
	}
	return append(events,
		map[string]any{"type": "message_delta", "delta": map[string]any{"stop_reason": stop, "stop_sequence": nil}, "usage": usage},
		map[string]any{"type": "message_stop"})
}

type Script struct {
	turns    turns
	listener net.Listener
	server   *http.Server

	mu      sync.Mutex
	called  bool
	offered []string
	results map[string]ToolResult
}

func StartScript(requests ...[]ToolRequest) (*Script, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	s := &Script{turns: turns{requests: requests}, listener: l, results: map[string]ToolResult{}}
	s.server = &http.Server{Handler: http.HandlerFunc(s.serve), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = s.server.Serve(l) }()
	return s, nil
}

func (s *Script) URL() string { return "http://" + s.listener.Addr().String() }

func (s *Script) Close() error {
	if err := s.server.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
		return err
	}
	return nil
}

func (s *Script) Results() (offered []string, results map[string]ToolResult) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.offered...), maps.Clone(s.results)
}

func (s *Script) Called() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.called
}

func (s *Script) serve(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 64<<20))
	if err != nil || r.Method != http.MethodPost || r.URL.Path != "/v1/messages" {
		http.NotFound(w, r)
		return
	}
	var req messagesRequest
	if err := json.Unmarshal(body, &req); err != nil || req.Model == nil {
		http.Error(w, "unreadable request", http.StatusBadRequest)
		return
	}
	_, results := req.results()
	s.mu.Lock()
	s.called = true
	maps.Copy(s.results, results)
	if len(s.offered) == 0 {
		for _, t := range req.Tools {
			s.offered = append(s.offered, t.Name)
		}
	}
	s.mu.Unlock()
	usage := map[string]any{"input_tokens": 1, "output_tokens": 1}
	id, requests := s.turns.next(req)
	_, contentType, out := eventStream(messageEvents(id, *req.Model, usage, "Done.", requests))
	w.Header().Set("Content-Type", contentType)
	_, _ = w.Write(out)
}

func resultText(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &parts) != nil {
		return string(raw)
	}
	var b strings.Builder
	for _, p := range parts {
		if p.Type == "text" {
			b.WriteString(p.Text)
			b.WriteString("\n")
		}
	}
	return b.String()
}
