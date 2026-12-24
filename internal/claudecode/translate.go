package claudecode

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode"

	"github.com/ivanhxlabs/evalspan/internal/harness"
	"github.com/ivanhxlabs/evalspan/internal/strictjson"
	"github.com/ivanhxlabs/evalspan/internal/usage"
)

type translator struct {
	out            io.Writer
	harnessVersion string
	effort         string
	deniedReads    []string
	err            error

	init           map[string]json.RawMessage
	model          string
	modelConflict  error
	answerConflict error
	answer         *string
	pendingMessage *pendingMessage
	streamErr      error
	result         *streamResult
}

type pendingPart struct {
	text      string
	separated bool
}

type pendingMessage struct {
	id        string
	parts     []pendingPart
	separated bool
}

func (p *pendingMessage) text() string {
	var b strings.Builder
	for i, part := range p.parts {
		if i > 0 && part.separated {
			cur := b.String()
			switch {
			case strings.HasSuffix(cur, "\n\n") || strings.HasPrefix(part.text, "\n\n"):
			case strings.HasSuffix(cur, "\n") || strings.HasPrefix(part.text, "\n"):
				b.WriteByte('\n')
			default:
				b.WriteString("\n\n")
			}
		}
		b.WriteString(part.text)
	}
	return b.String()
}

func firstNonSpace(s string) int {
	for i, r := range s {
		if !unicode.IsSpace(r) {
			return i
		}
	}
	return len(s)
}

func (p *pendingMessage) matches(result string) bool {
	if len(p.parts) == 0 {
		return false
	}
	first := p.parts[0].text
	if !strings.HasPrefix(result, first) {
		return false
	}
	s := result[len(first):]
	for _, part := range p.parts[1:] {
		pIdx := firstNonSpace(part.text)
		wp, rest := part.text[:pIdx], part.text[pIdx:]
		sIdx := firstNonSpace(s)
		ws, tail := s[:sIdx], s[sIdx:]
		if !strings.HasSuffix(ws, wp) || !strings.HasPrefix(tail, rest) {
			return false
		}
		s = tail[len(rest):]
	}
	return s == ""
}

type streamResult struct {
	IsError    *bool                 `json:"is_error"`
	Result     *string               `json:"result"`
	TotalCost  *float64              `json:"total_cost_usd"`
	Terminal   string                `json:"terminal_reason"`
	ModelUsage map[string]modelUsage `json:"modelUsage"`
	Usage      struct {
		InputTokens         *int64 `json:"input_tokens"`
		OutputTokens        *int64 `json:"output_tokens"`
		CacheCreationTokens *int64 `json:"cache_creation_input_tokens"`
		CacheReadTokens     *int64 `json:"cache_read_input_tokens"`
	} `json:"usage"`
}

type modelUsage struct {
	CostBasis string `json:"costBasis"`
}

func (r *streamResult) costBasis() string {
	var basis string
	seen := false
	for _, usage := range r.ModelUsage {
		if seen && basis != usage.CostBasis {
			return "mixed"
		}
		basis, seen = usage.CostBasis, true
	}
	if basis == "" {
		return "unknown"
	}
	return basis
}

func newTranslator(harnessVersion string, req harness.Request, out io.Writer) harness.Stream {
	denied := req.VerbatimDeniedReads
	if denied == nil {
		denied = DeniedReads(req)
	}
	t := &translator{out: out, harnessVersion: harnessVersion, effort: req.Effort, deniedReads: denied}
	t.start()
	return t
}

func (t *translator) emit(v map[string]any) {
	if t.err != nil {
		return
	}
	data, err := json.Marshal(v)
	if err != nil {
		t.err = err
		return
	}
	_, t.err = t.out.Write(append(data, '\n'))
}

func (t *translator) start() {
	t.emit(map[string]any{
		"type": "start", "contract": 1,
		"adapter": map[string]string{"name": Name, "version": AdapterVersion},
		"harness": map[string]string{"name": "Claude Code", "version": t.harnessVersion},
	})
}

func (t *translator) emitMessage(text string, final bool) {
	t.emit(map[string]any{"type": "message", "agent": "caller", "text": text, "final": final})
}

func (t *translator) flushPendingMessage() {
	if t.pendingMessage == nil {
		return
	}
	text := t.pendingMessage.text()
	t.pendingMessage = nil
	t.emitMessage(text, false)
}

type assistantContent struct {
	preTool       []string
	trailing      string
	hasToolUse    bool
	hasOtherBlock bool
}

func isJSONNull(raw json.RawMessage) bool {
	return len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

func decodeOptionalString(raw json.RawMessage) (*string, error) {
	if isJSONNull(raw) {
		return nil, nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, err
	}
	return &s, nil
}

func decodeStreamResult(record map[string]json.RawMessage) (streamResult, error) {
	var r streamResult
	if raw, ok := record["is_error"]; ok && !isJSONNull(raw) {
		var b bool
		if err := json.Unmarshal(raw, &b); err != nil {
			return r, fmt.Errorf("invalid Claude Code result: %w", err)
		}
		r.IsError = &b
	}
	if r.IsError == nil {
		return r, errors.New("a Claude Code result needs a boolean is_error")
	}
	if raw, ok := record["result"]; ok {
		s, err := decodeOptionalString(raw)
		if err != nil {
			return r, fmt.Errorf("invalid Claude Code result: %w", err)
		}
		r.Result = s
	}
	if raw, ok := record["total_cost_usd"]; ok && !isJSONNull(raw) {
		var cost float64
		if err := json.Unmarshal(raw, &cost); err != nil {
			return r, fmt.Errorf("invalid Claude Code result: %w", err)
		}
		r.TotalCost = &cost
	}
	if raw, ok := record["terminal_reason"]; ok {
		s, err := decodeOptionalString(raw)
		if err != nil {
			return r, fmt.Errorf("invalid Claude Code result: %w", err)
		}
		if s != nil {
			r.Terminal = *s
		}
	}
	if raw, ok := record["modelUsage"]; ok && !isJSONNull(raw) {
		var mu map[string]map[string]json.RawMessage
		if err := json.Unmarshal(raw, &mu); err != nil {
			return r, fmt.Errorf("invalid Claude Code result: %w", err)
		}
		r.ModelUsage = make(map[string]modelUsage, len(mu))
		for k, entry := range mu {
			var basis string
			if cb, ok := entry["costBasis"]; ok {
				s, err := decodeOptionalString(cb)
				if err != nil {
					return r, fmt.Errorf("invalid Claude Code result: %w", err)
				}
				if s != nil {
					basis = *s
				}
			}
			r.ModelUsage[k] = modelUsage{CostBasis: basis}
		}
	}
	if raw, ok := record["usage"]; ok && !isJSONNull(raw) {
		var u map[string]json.RawMessage
		if err := json.Unmarshal(raw, &u); err != nil {
			return r, fmt.Errorf("invalid Claude Code result: %w", err)
		}
		decodeInt := func(key string, dst **int64) error {
			v, ok := u[key]
			if !ok || isJSONNull(v) {
				return nil
			}
			var n int64
			if err := json.Unmarshal(v, &n); err != nil {
				return fmt.Errorf("invalid Claude Code result: %w", err)
			}
			*dst = &n
			return nil
		}
		for _, field := range []struct {
			key string
			dst **int64
		}{
			{"input_tokens", &r.Usage.InputTokens},
			{"output_tokens", &r.Usage.OutputTokens},
			{"cache_creation_input_tokens", &r.Usage.CacheCreationTokens},
			{"cache_read_input_tokens", &r.Usage.CacheReadTokens},
		} {
			if err := decodeInt(field.key, field.dst); err != nil {
				return r, err
			}
		}
	}
	return r, nil
}

func parseAssistantContent(raw json.RawMessage) (assistantContent, error) {
	if len(raw) == 0 {
		return assistantContent{}, nil
	}
	var blocks []json.RawMessage
	if err := json.Unmarshal(raw, &blocks); err != nil || blocks == nil {
		return assistantContent{}, errors.New("a Claude Code assistant message.content must be a JSON array")
	}
	var out assistantContent
	var buf strings.Builder
	for _, blockRaw := range blocks {
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(blockRaw, &obj); err != nil || obj == nil {
			return assistantContent{}, errors.New("each Claude Code assistant message.content block must be a JSON object")
		}
		rawType, ok := obj["type"]
		if !ok {
			return assistantContent{}, errors.New("a Claude Code assistant content block is missing its type field")
		}
		var blockType *string
		if err := json.Unmarshal(rawType, &blockType); err != nil || blockType == nil || *blockType == "" {
			return assistantContent{}, errors.New("a Claude Code assistant content block has a non-string or empty type")
		}
		switch *blockType {
		case "text":
			rawText, ok := obj["text"]
			if !ok {
				return assistantContent{}, errors.New("a Claude Code assistant text block is missing its text field")
			}
			var s *string
			if err := json.Unmarshal(rawText, &s); err != nil || s == nil {
				return assistantContent{}, errors.New("a Claude Code assistant text block has a non-string text field")
			}
			buf.WriteString(*s)
		case "tool_use", "server_tool_use", "mcp_tool_use":
			out.hasToolUse = true
			if seg := buf.String(); strings.TrimSpace(seg) != "" {
				out.preTool = append(out.preTool, seg)
			}
			buf.Reset()
		default:
			out.hasOtherBlock = true
		}
	}
	out.trailing = buf.String()
	return out, nil
}

func (t *translator) Line(raw []byte) {
	if t.streamErr != nil {
		return
	}
	var record map[string]json.RawMessage
	if err := strictjson.DecodeOpen(raw, &record); err != nil {
		t.streamErr = fmt.Errorf("invalid Claude Code stream record: %w", err)
		return
	}
	if record == nil {
		t.streamErr = errors.New("a Claude Code stream record has no type")
		return
	}
	rawType, ok := record["type"]
	if !ok {
		t.streamErr = errors.New("a Claude Code stream record has no type")
		return
	}
	recordType, err := decodeOptionalString(rawType)
	if err != nil {
		t.streamErr = fmt.Errorf("invalid Claude Code stream record: %w", err)
		return
	}
	if recordType == nil || *recordType == "" {
		t.streamErr = errors.New("a Claude Code stream record has no type")
		return
	}
	switch *recordType {
	case "system":
		subtype, err := decodeOptionalString(record["subtype"])
		if err != nil {
			t.streamErr = fmt.Errorf("invalid Claude Code stream record: %w", err)
			return
		}
		if subtype != nil && *subtype == "init" {
			t.init = record
		}
	case "user":
		parent, err := decodeOptionalString(record["parent_tool_use_id"])
		if err != nil {
			t.streamErr = fmt.Errorf("invalid Claude Code stream record: %w", err)
			return
		}
		if parent == nil {
			t.flushPendingMessage()
		}
	case "assistant":
		parent, err := decodeOptionalString(record["parent_tool_use_id"])
		if err != nil {
			t.streamErr = fmt.Errorf("invalid Claude Code stream record: %w", err)
			return
		}
		if parent != nil {
			break
		}
		rawMsg, ok := record["message"]
		if !ok || isJSONNull(rawMsg) {
			break
		}
		var msg map[string]json.RawMessage
		if err := json.Unmarshal(rawMsg, &msg); err != nil || msg == nil {
			t.streamErr = fmt.Errorf("invalid Claude Code stream record: %w", err)
			return
		}
		msgIDPtr, err := decodeOptionalString(msg["id"])
		if err != nil {
			t.streamErr = fmt.Errorf("invalid Claude Code stream record: %w", err)
			return
		}
		msgID := ""
		if msgIDPtr != nil {
			msgID = *msgIDPtr
		}
		modelPtr, err := decodeOptionalString(msg["model"])
		if err != nil {
			t.streamErr = fmt.Errorf("invalid Claude Code stream record: %w", err)
			return
		}
		m := ""
		if modelPtr != nil {
			m = *modelPtr
		}
		if m == "<synthetic>" {
			break
		}
		if m != "" && t.model != "" && t.model != m {
			t.modelConflict = fmt.Errorf("conflicting Claude Code replies from both %s and %s", t.model, m)
		}
		content, err := parseAssistantContent(msg["content"])
		if err != nil {
			t.streamErr = err
			return
		}
		if m != "" {
			t.model = m
		}
		hasTrailing := strings.TrimSpace(content.trailing) != ""
		samePending := msgID != "" && t.pendingMessage != nil && t.pendingMessage.id == msgID
		switch {
		case content.hasToolUse || len(content.preTool) > 0:
			t.flushPendingMessage()
			for _, seg := range content.preTool {
				t.emitMessage(seg, false)
			}
			if hasTrailing {
				t.pendingMessage = &pendingMessage{id: msgID, parts: []pendingPart{{text: content.trailing}}}
			}
		case hasTrailing && samePending:
			t.pendingMessage.parts = append(t.pendingMessage.parts, pendingPart{text: content.trailing, separated: t.pendingMessage.separated})
			t.pendingMessage.separated = false
		case hasTrailing:
			t.flushPendingMessage()
			t.pendingMessage = &pendingMessage{id: msgID, parts: []pendingPart{{text: content.trailing}}}
		case samePending && content.hasOtherBlock:
			t.pendingMessage.separated = true
		}
	case "result":
		t.result = nil
		r, err := decodeStreamResult(record)
		if err != nil {
			t.streamErr = err
			return
		}
		if !*r.IsError && r.Result != nil {
			if t.answer != nil && *t.answer != *r.Result {
				t.answerConflict = errors.New("conflicting final answers from the Claude Code caller")
			}
			if t.pendingMessage != nil && !t.pendingMessage.matches(*r.Result) {
				t.answerConflict = errors.New("conflicting final answers from the Claude Code caller")
			}
			t.answer = r.Result
		}
		t.result = &r
	}
}

func (t *translator) sendSettings() {
	s := map[string]any{"type": "settings"}
	var missing []string
	for _, key := range []string{"tools", "skills", "permissionMode", "invokedSkills"} {
		if value := t.init[key]; value != nil && string(value) != "null" {
			s[key] = value
		} else {
			missing = append(missing, key)
		}
	}
	if t.model != "" && t.modelConflict == nil {
		s["model"] = t.model
	} else {
		missing = append(missing, "model")
	}
	details := map[string]any{"deniedReads": t.deniedReads}
	if t.effort != "" {
		s["effort"] = t.effort
		details["effortSource"] = "requested; Claude Code doesn't report the effort it applied"
	} else {
		missing = append(missing, "effort")
	}
	s["details"] = details
	if len(missing) > 0 {
		s["missing"] = missing
	}
	t.emit(s)
}

func (t *translator) Finish(ctxErr, scanErr, waitErr error) error {
	t.finish(ctxErr, scanErr, waitErr)
	return t.err
}

func (t *translator) finish(ctxErr, scanErr, waitErr error) {
	t.sendSettings()
	conflict := errors.Join(t.modelConflict, t.answerConflict)
	if r := t.result; r != nil && t.streamErr == nil && scanErr == nil {
		in, err := usage.InputTokens(r.Usage.InputTokens, r.Usage.CacheReadTokens, r.Usage.CacheCreationTokens)
		if err != nil {
			t.flushPendingMessage()
			t.err = errors.Join(t.err, err)
			return
		}
		if ctxErr == nil && conflict == nil && !*r.IsError && r.Result != nil {
			if t.pendingMessage != nil && !t.pendingMessage.matches(*r.Result) {
				conflict = errors.Join(conflict, errors.New("conflicting final answers from the Claude Code caller"))
				t.flushPendingMessage()
			} else {
				t.pendingMessage = nil
				t.emitMessage(*r.Result, true)
			}
		} else {
			t.flushPendingMessage()
		}
		u := usage.Event{InputTokens: in, OutputTokens: r.Usage.OutputTokens, Cost: r.TotalCost}
		if r.TotalCost != nil {
			estimated := true
			u.Estimated = &estimated
			u.Details = map[string]any{"costSource": "Claude Code's total_cost_usd, its own estimate from list prices", "costBasis": r.costBasis()}
		}
		t.emit(u.Encode())
	} else {
		t.flushPendingMessage()
	}
	if conflict != nil {
		t.err = errors.Join(t.err, conflict, scanErr, t.streamErr)
		return
	}
	end := map[string]any{"type": "end", "blindSpots": []string{}}
	switch {
	case errors.Is(ctxErr, context.Canceled):
		end["status"], end["reason"], end["captured"] = "stopped", "the attempt was interrupted", false
	case ctxErr != nil:
		end["status"], end["reason"], end["captured"] = "stopped", "the attempt reached its time limit", false
	case scanErr != nil:
		end["status"], end["reason"], end["captured"] = "failed", fmt.Sprintf("the output couldn't be read: %v", errors.Join(scanErr, waitErr)), false
	case t.streamErr != nil:
		end["status"], end["reason"], end["captured"] = "failed", t.streamErr.Error(), false
	case t.result == nil:
		reason := "Claude Code ended without a result"
		if waitErr != nil {
			reason = fmt.Sprintf("Claude Code ended without a result: %v", waitErr)
		}
		end["status"], end["reason"], end["captured"] = "failed", reason, false
	case *t.result.IsError:
		reason := "Claude Code reported an error"
		if t.result.Result != nil {
			reason += ": " + *t.result.Result
		}
		end["status"], end["reason"], end["captured"] = "failed", reason, true
	case waitErr != nil:
		end["status"], end["reason"], end["captured"] = "failed", fmt.Sprintf("Claude Code exited with an error after its result: %v", waitErr), true
	default:
		end["status"], end["reason"], end["captured"] = "completed", t.result.Terminal, true
		if end["reason"] == "" {
			end["reason"] = "completed"
		}
	}
	t.emit(end)
}
