package claudecode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/ivanhxlabs/evalspan/internal/events"
	"github.com/ivanhxlabs/evalspan/internal/harness"
	"github.com/ivanhxlabs/evalspan/internal/strictjson"
	"github.com/ivanhxlabs/evalspan/internal/trial"
	"github.com/ivanhxlabs/evalspan/internal/usage"
)

type translator struct {
	out            io.Writer
	harnessVersion string
	prompt         string
	promptOmitted  bool
	effort         string
	deniedReads    []string
	stagedSkills   []trial.StagedSkill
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

const (
	maxMessageText  = events.MaxLineBytes - len(`{"agent":"caller","final":false,"text":"","type":"message"}`) - 1
	maxMessageParts = 1 << 20
)

var errMessageTooLarge = fmt.Errorf("a Claude Code caller message exceeds the %d-byte event limit", events.MaxLineBytes)

func escapedTextBytes(s string) int {
	n := len(s)
	for _, r := range s {
		switch r {
		case '"', '\\', '\b', '\f', '\n', '\r', '\t':
			n++
		case '<', '>', '&':
			n += 5
		case '\u2028', '\u2029':
			n += 3
		default:
			if r < 0x20 {
				n += 5
			}
		}
	}
	return n
}

type pendingPart struct {
	text     string
	newlines int
}

type pendingMessage struct {
	id           string
	parts        []pendingPart
	separated    bool
	escapedBytes int
	textBytes    int
}

func (p *pendingMessage) appendText(text string) error {
	if len(p.parts) >= maxMessageParts {
		return fmt.Errorf("a Claude Code caller message exceeds %d fragments", maxMessageParts)
	}
	newlines := 0
	if p.separated {
		prev := p.parts[len(p.parts)-1].text
		switch {
		case strings.HasSuffix(prev, "\n\n") || strings.HasPrefix(text, "\n\n"):
		case strings.HasSuffix(prev, "\n") || strings.HasPrefix(text, "\n"):
			newlines = 1
		default:
			newlines = 2
		}
	}
	size := escapedTextBytes(text) + 2*newlines
	if size > maxMessageText-p.escapedBytes {
		return errMessageTooLarge
	}
	p.parts = append(p.parts, pendingPart{text: text, newlines: newlines})
	p.separated = false
	p.escapedBytes += size
	p.textBytes += len(text) + newlines
	return nil
}

func (p *pendingMessage) text() string {
	if len(p.parts) == 1 {
		return p.parts[0].text
	}
	var b strings.Builder
	b.Grow(p.textBytes)
	for _, part := range p.parts {
		b.WriteString("\n\n"[:part.newlines])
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
	t := &translator{
		out:            out,
		harnessVersion: harnessVersion,
		prompt:         req.Prompt,
		promptOmitted:  req.PromptOmitted,
		effort:         req.Effort,
		deniedReads:    denied,
		stagedSkills:   slices.Clone(req.Skills),
	}
	t.start()
	return t
}

func (t *translator) emit(v map[string]any) {
	if t.err != nil {
		return
	}
	t.err = json.NewEncoder(t.out).Encode(v)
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

func (t *translator) addText(id, text string) error {
	if id == "" || t.pendingMessage == nil || t.pendingMessage.id != id {
		t.flushPendingMessage()
		p := &pendingMessage{id: id}
		if err := p.appendText(text); err != nil {
			return err
		}
		t.pendingMessage = p
		return nil
	}
	return t.pendingMessage.appendText(text)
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
	hasOtherBlock bool
}

func decodeField(raw json.RawMessage, path string, dst any) error {
	if len(raw) == 0 {
		return nil
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

func decodeStreamResult(record map[string]json.RawMessage) (streamResult, error) {
	var r streamResult
	if err := decodeField(record["is_error"], "is_error", &r.IsError); err != nil {
		return r, err
	}
	if r.IsError == nil {
		return r, errors.New("is_error must be a boolean")
	}
	var models map[string]map[string]json.RawMessage
	var tokens map[string]json.RawMessage
	for _, field := range []struct {
		key string
		dst any
	}{
		{"result", &r.Result},
		{"total_cost_usd", &r.TotalCost},
		{"terminal_reason", &r.Terminal},
		{"modelUsage", &models},
		{"usage", &tokens},
	} {
		if err := decodeField(record[field.key], field.key, field.dst); err != nil {
			return r, err
		}
	}
	r.ModelUsage = make(map[string]modelUsage, len(models))
	for model, entry := range models {
		var usage modelUsage
		if err := decodeField(entry["costBasis"], "modelUsage."+model+".costBasis", &usage.CostBasis); err != nil {
			return r, err
		}
		r.ModelUsage[model] = usage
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
		if err := decodeField(tokens[field.key], "usage."+field.key, field.dst); err != nil {
			return r, err
		}
	}
	return r, nil
}

func parseAssistantContent(raw json.RawMessage) (assistantContent, error) {
	if len(raw) == 0 {
		return assistantContent{}, nil
	}
	var blocks []json.RawMessage
	if err := json.Unmarshal(raw, &blocks); err != nil {
		return assistantContent{}, fmt.Errorf("a Claude Code assistant message.content must be a JSON array: %w", err)
	}
	if blocks == nil {
		return assistantContent{}, errors.New("a Claude Code assistant message.content must be a JSON array")
	}
	var out assistantContent
	var buf strings.Builder
	for i, blockRaw := range blocks {
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(blockRaw, &obj); err != nil {
			return assistantContent{}, fmt.Errorf("the Claude Code message.content[%d] block must be a JSON object: %w", i, err)
		}
		if obj == nil {
			return assistantContent{}, errors.New("each Claude Code assistant message.content block must be a JSON object")
		}
		rawType, ok := obj["type"]
		if !ok {
			return assistantContent{}, errors.New("a Claude Code assistant content block is missing its type field")
		}
		var blockType *string
		if err := json.Unmarshal(rawType, &blockType); err != nil {
			return assistantContent{}, fmt.Errorf("the Claude Code message.content[%d] block has a non-string or empty type: %w", i, err)
		}
		if blockType == nil || *blockType == "" {
			return assistantContent{}, errors.New("a Claude Code assistant content block has a non-string or empty type")
		}
		switch *blockType {
		case "text":
			rawText, ok := obj["text"]
			if !ok {
				return assistantContent{}, errors.New("a Claude Code assistant text block is missing its text field")
			}
			var s *string
			if err := json.Unmarshal(rawText, &s); err != nil {
				return assistantContent{}, fmt.Errorf("the Claude Code message.content[%d] block has a non-string text field: %w", i, err)
			}
			if s == nil {
				return assistantContent{}, errors.New("a Claude Code assistant text block has a non-string text field")
			}
			buf.WriteString(*s)
		case "tool_use", "server_tool_use", "mcp_tool_use":
			out.preTool = append(out.preTool, buf.String())
			buf.Reset()
		default:
			out.hasOtherBlock = true
		}
	}
	out.trailing = buf.String()
	return out, nil
}

func (t *translator) Line(raw []byte) {
	if t.streamErr != nil || t.err != nil {
		return
	}
	var record map[string]json.RawMessage
	if err := strictjson.DecodeOpen(raw, &record); err != nil {
		t.streamErr = fmt.Errorf("invalid Claude Code stream record: %w", err)
		return
	}
	var recordType, subtype, m string
	var parent *string
	var msg map[string]json.RawMessage
	for _, field := range []struct {
		key string
		dst any
	}{
		{"type", &recordType},
		{"subtype", &subtype},
		{"parent_tool_use_id", &parent},
		{"message", &msg},
	} {
		if err := decodeField(record[field.key], field.key, field.dst); err != nil {
			t.streamErr = fmt.Errorf("invalid Claude Code stream record: %w", err)
			return
		}
	}
	if err := decodeField(msg["model"], "message.model", &m); err != nil {
		t.streamErr = fmt.Errorf("invalid Claude Code stream record: %w", err)
		return
	}
	switch recordType {
	case "":
		t.streamErr = errors.New("a Claude Code stream record has no type")
	case "system":
		if subtype == "init" {
			t.init = record
		}
	case "user":
		if parent == nil {
			if msg == nil {
				t.streamErr = errors.New("a Claude Code user turn needs a message object")
				return
			}
			t.result = nil
			t.flushPendingMessage()
		}
	case "assistant":
		if parent != nil || msg == nil || m == "<synthetic>" {
			break
		}
		if m != "" {
			if t.model != "" && t.model != m {
				t.modelConflict = fmt.Errorf("conflicting Claude Code replies from both %s and %s", t.model, m)
			}
			t.model = m
		}
		var msgID string
		if err := decodeField(msg["id"], "message.id", &msgID); err != nil {
			t.streamErr = fmt.Errorf("invalid Claude Code stream record: %w", err)
			return
		}
		content, err := parseAssistantContent(msg["content"])
		if err != nil {
			t.streamErr = err
			return
		}
		if t.result != nil {
			t.result = nil
			t.flushPendingMessage()
		}
		for _, seg := range content.preTool {
			if strings.TrimSpace(seg) != "" {
				if err := t.addText(msgID, seg); err != nil {
					t.streamErr = err
					return
				}
			}
			t.flushPendingMessage()
		}
		if strings.TrimSpace(content.trailing) != "" {
			t.streamErr = t.addText(msgID, content.trailing)
		} else if content.hasOtherBlock && msgID != "" && t.pendingMessage != nil && t.pendingMessage.id == msgID {
			t.pendingMessage.separated = true
		}
	case "result":
		t.result = nil
		r, err := decodeStreamResult(record)
		if err != nil {
			t.streamErr = fmt.Errorf("invalid Claude Code result.%w", err)
			return
		}
		if !*r.IsError && r.Result != nil {
			if escapedTextBytes(*r.Result) > maxMessageText+1 {
				t.streamErr = errMessageTooLarge
				return
			}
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
	for _, key := range []string{"tools", "skills", "permissionMode"} {
		if value := t.init[key]; value != nil && string(value) != "null" {
			s[key] = value
		} else {
			missing = append(missing, key)
		}
	}
	if value := t.init["invokedSkills"]; value != nil && string(value) != "null" {
		s["invokedSkills"] = value
	} else if !t.promptOmitted {
		if invoked, ok := detectPromptInvokedSkills(t.prompt, t.init["skills"], t.stagedSkills); ok {
			s["invokedSkills"] = invoked
		} else {
			missing = append(missing, "invokedSkills")
		}
	} else {
		missing = append(missing, "invokedSkills")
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

func detectPromptInvokedSkills(prompt string, rawInitSkills json.RawMessage, staged []trial.StagedSkill) ([]string, bool) {
	if len(staged) == 0 || len(rawInitSkills) == 0 || string(rawInitSkills) == "null" {
		return nil, false
	}
	var initSkills []string
	if err := strictjson.Decode(rawInitSkills, &initSkills); err != nil {
		return nil, false
	}
	trimmed := strings.TrimLeftFunc(prompt, unicode.IsSpace)
	if !strings.HasPrefix(trimmed, "/") {
		return []string{}, true
	}
	fields := strings.Fields(trimmed)
	if len(fields) == 0 {
		return []string{}, true
	}
	cmd := strings.TrimPrefix(fields[0], "/")
	if cmd == "" {
		return []string{}, true
	}
	for _, sk := range staged {
		canonical := sk.FrontmatterName
		if canonical == "" {
			canonical = sk.Name
		}
		pluginName := ""
		if sk.Dir != "" {
			pluginName = filepath.Base(skillPluginDir(sk.Dir, ""))
		}
		var offered []string
		for _, entry := range initSkills {
			if entry == canonical || entry == "s:"+canonical || (pluginName != "" && entry == pluginName+":"+canonical) {
				offered = append(offered, entry)
			}
		}
		if len(offered) == 0 {
			continue
		}
		if cmd == canonical || slices.Contains(offered, cmd) {
			return []string{canonical}, true
		}
	}
	return []string{}, true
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
			t.pendingMessage = nil
			t.emitMessage(*r.Result, true)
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
