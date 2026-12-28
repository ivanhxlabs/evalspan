package claudecode

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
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

	init            map[string]json.RawMessage
	model           string
	modelConflict   error
	answerConflict  error
	answer          *string
	pendingMessage  *pendingMessage
	streamErr       error
	result          *streamResult
	seenRequests    map[string]bool
	reqBgAgent      map[string]bool
	reqSucceeded    map[string]bool
	reqFailed       map[string]bool
	emittedRefusals map[string]bool
	blindSpots      map[string]bool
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
	IsError             *bool                 `json:"is_error"`
	Result              *string               `json:"result"`
	TotalCost           *float64              `json:"total_cost_usd"`
	Terminal            string                `json:"terminal_reason"`
	ModelUsage          map[string]modelUsage `json:"modelUsage"`
	PermissionDenials   []string
	StartedInBackground int64
	Usage               struct {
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
		out:             out,
		harnessVersion:  harnessVersion,
		prompt:          req.Prompt,
		promptOmitted:   req.PromptOmitted,
		effort:          req.Effort,
		deniedReads:     denied,
		stagedSkills:    slices.Clone(req.Skills),
		seenRequests:    map[string]bool{},
		reqBgAgent:      map[string]bool{},
		reqSucceeded:    map[string]bool{},
		reqFailed:       map[string]bool{},
		emittedRefusals: map[string]bool{},
		blindSpots:      map[string]bool{},
	}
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
	if len(data)+1 > events.MaxLineBytes {
		t.err = fmt.Errorf("a Claude Code event exceeds the %d-byte event limit", events.MaxLineBytes)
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

type parsedRequest struct {
	id      string
	name    string
	input   json.RawMessage
	bgAgent bool
}

type parsedResult struct {
	toolUseID string
	failed    bool
}

type assistantItem struct {
	preText string
	req     *parsedRequest
	res     *parsedResult
}

type assistantContent struct {
	items         []assistantItem
	trailing      string
	hasOtherBlock bool
}

func equivalentTool(name string) string {
	if name == "Task" {
		return "Agent"
	}
	return name
}

func isAgentTask(taskType, subagentType string) bool {
	if subagentType != "" {
		return true
	}
	lower := strings.ToLower(taskType)
	return strings.Contains(lower, "agent") || strings.Contains(lower, "teammate")
}

func decodeRequiredString(obj map[string]json.RawMessage, key, label string) (string, error) {
	raw, ok := obj[key]
	if !ok {
		return "", fmt.Errorf("%s is missing its %s field", label, key)
	}
	var s *string
	if err := json.Unmarshal(raw, &s); err != nil || s == nil || strings.TrimSpace(*s) == "" {
		return "", fmt.Errorf("%s has a non-string or empty %s field", label, key)
	}
	return *s, nil
}

func decodeRequiredObject(obj map[string]json.RawMessage, key, label string) (json.RawMessage, map[string]json.RawMessage, error) {
	raw, ok := obj[key]
	if !ok {
		return nil, nil, fmt.Errorf("%s is missing its %s field", label, key)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return nil, nil, fmt.Errorf("%s has a non-object %s field", label, key)
	}
	return raw, fields, nil
}

func decodeOptionalBool(obj map[string]json.RawMessage, key, label string) (bool, error) {
	raw, ok := obj[key]
	if !ok {
		return false, nil
	}
	var b *bool
	if err := json.Unmarshal(raw, &b); err != nil || b == nil {
		return false, fmt.Errorf("%s has a non-boolean %s field", label, key)
	}
	return *b, nil
}

func decodeOptionalString(obj map[string]json.RawMessage, key, label string) (string, error) {
	raw, ok := obj[key]
	if !ok {
		return "", nil
	}
	var s *string
	if err := json.Unmarshal(raw, &s); err != nil || s == nil {
		return "", fmt.Errorf("%s has a non-string %s field", label, key)
	}
	return *s, nil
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
	if rawDenials, ok := record["permission_denials"]; ok {
		var denials []json.RawMessage
		if err := json.Unmarshal(rawDenials, &denials); err != nil || denials == nil {
			return r, errors.New("permission_denials must be a JSON array")
		}
		for i, rawEntry := range denials {
			var entry map[string]json.RawMessage
			if err := json.Unmarshal(rawEntry, &entry); err != nil || entry == nil {
				return r, fmt.Errorf("permission_denials[%d] must be a JSON object", i)
			}
			id, err := decodeRequiredString(entry, "tool_use_id", fmt.Sprintf("permission_denials[%d]", i))
			if err != nil {
				return r, err
			}
			r.PermissionDenials = append(r.PermissionDenials, id)
		}
	}
	if rawStats, ok := record["subagent_stats"]; ok {
		var stats map[string]json.RawMessage
		if err := json.Unmarshal(rawStats, &stats); err != nil || stats == nil {
			return r, errors.New("subagent_stats must be a JSON object")
		}
		if rawStarted, ok := stats["started_in_background"]; ok {
			var n *int64
			if err := json.Unmarshal(rawStarted, &n); err != nil || n == nil || *n < 0 {
				return r, errors.New("subagent_stats.started_in_background must be a non-negative integer")
			}
			r.StartedInBackground = *n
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
		label := fmt.Sprintf("the Claude Code message.content[%d] %s block", i, *blockType)
		switch {
		case *blockType == "text":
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
		case *blockType == "tool_use" || *blockType == "server_tool_use" || *blockType == "mcp_tool_use":
			id, err := decodeRequiredString(obj, "id", label)
			if err != nil {
				return assistantContent{}, err
			}
			name, err := decodeRequiredString(obj, "name", label)
			if err != nil {
				return assistantContent{}, err
			}
			rawInput, inputFields, err := decodeRequiredObject(obj, "input", label)
			if err != nil {
				return assistantContent{}, err
			}
			bgAgent := false
			if equivalentTool(name) == "Agent" {
				bg, err := decodeOptionalBool(inputFields, "run_in_background", label+".input")
				if err != nil {
					return assistantContent{}, err
				}
				bgAgent = bg
			}
			req := parsedRequest{id: id, name: name, input: rawInput, bgAgent: bgAgent}
			out.items = append(out.items, assistantItem{preText: buf.String(), req: &req})
			buf.Reset()
		case strings.HasSuffix(*blockType, "_tool_result"):
			id, err := decodeRequiredString(obj, "tool_use_id", label)
			if err != nil {
				return assistantContent{}, err
			}
			failed, err := decodeOptionalBool(obj, "is_error", label)
			if err != nil {
				return assistantContent{}, err
			}
			if !failed {
				if rawContent, ok := obj["content"]; ok {
					if trimmed := bytes.TrimSpace(rawContent); len(trimmed) > 0 && trimmed[0] == '{' {
						var contentObj map[string]json.RawMessage
						if err := json.Unmarshal(rawContent, &contentObj); err != nil || contentObj == nil {
							return assistantContent{}, fmt.Errorf("%s.content must be a valid JSON object", label)
						}
						if _, hasType := contentObj["type"]; hasType {
							contentType, err := decodeRequiredString(contentObj, "type", label+".content.type")
							if err != nil {
								return assistantContent{}, err
							}
							if strings.HasSuffix(contentType, "_error") {
								failed = true
							}
						}
					}
				}
			}
			res := parsedResult{toolUseID: id, failed: failed}
			out.items = append(out.items, assistantItem{res: &res})
			out.hasOtherBlock = true
		default:
			out.hasOtherBlock = true
		}
	}
	out.trailing = buf.String()
	return out, nil
}

func parseUserToolResults(raw json.RawMessage) ([]parsedResult, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) > 0 && trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return nil, fmt.Errorf("a Claude Code user message.content must be a JSON string or array: %w", err)
		}
		return nil, nil
	}
	var blocks []json.RawMessage
	if err := json.Unmarshal(raw, &blocks); err != nil || blocks == nil {
		return nil, errors.New("a Claude Code user message.content must be a JSON string or array")
	}
	var results []parsedResult
	for i, blockRaw := range blocks {
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(blockRaw, &obj); err != nil || obj == nil {
			return nil, fmt.Errorf("the Claude Code user message.content[%d] block must be a JSON object", i)
		}
		label := fmt.Sprintf("the Claude Code user message.content[%d] block", i)
		blockType, err := decodeRequiredString(obj, "type", label)
		if err != nil {
			return nil, err
		}
		if blockType != "tool_result" {
			continue
		}
		id, err := decodeRequiredString(obj, "tool_use_id", label)
		if err != nil {
			return nil, err
		}
		failed, err := decodeOptionalBool(obj, "is_error", label)
		if err != nil {
			return nil, err
		}
		results = append(results, parsedResult{toolUseID: id, failed: failed})
	}
	return results, nil
}

func parseToolResultMetaRefusals(raw json.RawMessage) ([]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var entries []json.RawMessage
	if err := json.Unmarshal(raw, &entries); err != nil || entries == nil {
		return nil, errors.New("a Claude Code user tool_result_meta must be a JSON array")
	}
	var refused []string
	for i, rawEntry := range entries {
		var entry map[string]json.RawMessage
		if err := json.Unmarshal(rawEntry, &entry); err != nil || entry == nil {
			return nil, fmt.Errorf("the Claude Code tool_result_meta[%d] entry must be a JSON object", i)
		}
		rawDecision, ok := entry["permission_decision"]
		if !ok {
			continue
		}
		var dec map[string]json.RawMessage
		if err := json.Unmarshal(rawDecision, &dec); err != nil || dec == nil {
			return nil, fmt.Errorf("the Claude Code tool_result_meta[%d].permission_decision must be a JSON object", i)
		}
		decision, err := decodeOptionalString(dec, "decision", fmt.Sprintf("the Claude Code tool_result_meta[%d].permission_decision", i))
		if err != nil {
			return nil, err
		}
		if decision != "reject" {
			continue
		}
		id, err := decodeRequiredString(entry, "id", fmt.Sprintf("the Claude Code tool_result_meta[%d] entry", i))
		if err != nil {
			return nil, err
		}
		refused = append(refused, id)
	}
	return refused, nil
}

func (t *translator) addBlindSpot(name string) {
	t.blindSpots[name] = true
}

func (t *translator) emitRequest(req parsedRequest, isCaller bool) {
	if t.seenRequests[req.id] {
		t.streamErr = fmt.Errorf("duplicate Claude Code tool_use id %q", req.id)
		return
	}
	t.seenRequests[req.id] = true
	if req.bgAgent {
		t.reqBgAgent[req.id] = true
	}
	ev := map[string]any{
		"type":  "request",
		"id":    req.id,
		"tool":  req.name,
		"input": req.input,
		"equivalent": map[string]any{
			"tool":  equivalentTool(req.name),
			"input": req.input,
		},
	}
	if isCaller {
		ev["agent"] = events.Caller
	} else {
		ev["missing"] = []string{"agent"}
	}
	t.emit(ev)
}

func (t *translator) emitResult(res parsedResult) {
	if !t.seenRequests[res.toolUseID] {
		t.streamErr = fmt.Errorf("a Claude Code tool_result references unknown tool_use_id %q", res.toolUseID)
		return
	}
	status := "succeeded"
	if res.failed {
		status = "failed"
		t.reqFailed[res.toolUseID] = true
	} else {
		t.reqSucceeded[res.toolUseID] = true
	}
	t.emit(map[string]any{"type": "result", "request": res.toolUseID, "status": status})
}

func (t *translator) emitRefusal(toolUseID string) {
	if !t.seenRequests[toolUseID] {
		t.streamErr = fmt.Errorf("a Claude Code refusal references unknown tool_use_id %q", toolUseID)
		return
	}
	if t.emittedRefusals[toolUseID] {
		return
	}
	t.emittedRefusals[toolUseID] = true
	t.emit(map[string]any{"type": "refusal", "request": toolUseID})
}

func (t *translator) handleSystem(subtype string, record map[string]json.RawMessage) {
	switch subtype {
	case "init":
		t.init = record
	case "permission_denied":
		id, err := decodeRequiredString(record, "tool_use_id", "a Claude Code permission_denied event")
		if err != nil {
			t.streamErr = err
			return
		}
		t.emitRefusal(id)
	case "task_started":
		bg, err := decodeOptionalBool(record, "is_backgrounded", "a Claude Code task_started event")
		if err != nil {
			t.streamErr = err
			return
		}
		taskType, err := decodeOptionalString(record, "task_type", "a Claude Code task_started event")
		if err != nil {
			t.streamErr = err
			return
		}
		subagentType, err := decodeOptionalString(record, "subagent_type", "a Claude Code task_started event")
		if err != nil {
			t.streamErr = err
			return
		}
		if bg && isAgentTask(taskType, subagentType) {
			t.addBlindSpot("background-agents")
		}
	case "background_tasks_changed":
		rawTasks, ok := record["tasks"]
		if !ok {
			return
		}
		var tasks []json.RawMessage
		if err := json.Unmarshal(rawTasks, &tasks); err != nil || tasks == nil {
			t.streamErr = errors.New("a Claude Code background_tasks_changed.tasks must be a JSON array")
			return
		}
		for i, rawTask := range tasks {
			var task map[string]json.RawMessage
			if err := json.Unmarshal(rawTask, &task); err != nil || task == nil {
				t.streamErr = fmt.Errorf("the Claude Code background_tasks_changed.tasks[%d] entry must be a JSON object", i)
				return
			}
			label := fmt.Sprintf("the Claude Code background_tasks_changed.tasks[%d] entry", i)
			taskType, err := decodeOptionalString(task, "task_type", label)
			if err != nil {
				t.streamErr = err
				return
			}
			subagentType, err := decodeOptionalString(task, "subagent_type", label)
			if err != nil {
				t.streamErr = err
				return
			}
			if isAgentTask(taskType, subagentType) {
				t.addBlindSpot("background-agents")
			}
		}
	}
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
	var recordType, subtype string
	var parent *string
	for _, field := range []struct {
		key string
		dst any
	}{
		{"type", &recordType},
		{"subtype", &subtype},
		{"parent_tool_use_id", &parent},
	} {
		if err := decodeField(record[field.key], field.key, field.dst); err != nil {
			t.streamErr = fmt.Errorf("invalid Claude Code stream record: %w", err)
			return
		}
	}
	switch recordType {
	case "":
		t.streamErr = errors.New("a Claude Code stream record has no type")
	case "system":
		t.handleSystem(subtype, record)
	case "user":
		var msg map[string]json.RawMessage
		if err := decodeField(record["message"], "message", &msg); err != nil {
			t.streamErr = fmt.Errorf("invalid Claude Code stream record: %w", err)
			return
		}
		if msg == nil {
			t.streamErr = errors.New("a Claude Code user turn needs a message object")
			return
		}
		var m string
		if err := decodeField(msg["model"], "message.model", &m); err != nil {
			t.streamErr = fmt.Errorf("invalid Claude Code stream record: %w", err)
			return
		}
		if parent == nil {
			t.result = nil
			t.flushPendingMessage()
		}
		results, err := parseUserToolResults(msg["content"])
		if err != nil {
			t.streamErr = err
			return
		}
		for _, res := range results {
			t.emitResult(res)
			if t.streamErr != nil || t.err != nil {
				return
			}
		}
		refused, err := parseToolResultMetaRefusals(record["tool_result_meta"])
		if err != nil {
			t.streamErr = err
			return
		}
		for _, id := range refused {
			t.emitRefusal(id)
			if t.streamErr != nil || t.err != nil {
				return
			}
		}
		if rawTUR, ok := record["tool_use_result"]; ok {
			if trimmed := bytes.TrimSpace(rawTUR); len(trimmed) > 0 && trimmed[0] == '{' {
				var tur map[string]json.RawMessage
				if err := json.Unmarshal(rawTUR, &tur); err != nil || tur == nil {
					t.streamErr = errors.New("a Claude Code user tool_use_result must be a valid JSON object")
					return
				}
				isAsync, err := decodeOptionalBool(tur, "isAsync", "a Claude Code user tool_use_result")
				if err != nil {
					t.streamErr = err
					return
				}
				status, err := decodeOptionalString(tur, "status", "a Claude Code user tool_use_result")
				if err != nil {
					t.streamErr = err
					return
				}
				if isAsync || status == "async_launched" {
					t.addBlindSpot("background-agents")
				}
			}
		}
	case "assistant":
		var msg map[string]json.RawMessage
		if err := decodeField(record["message"], "message", &msg); err != nil {
			t.streamErr = fmt.Errorf("invalid Claude Code stream record: %w", err)
			return
		}
		var m string
		if err := decodeField(msg["model"], "message.model", &m); err != nil {
			t.streamErr = fmt.Errorf("invalid Claude Code stream record: %w", err)
			return
		}
		if msg == nil || m == "<synthetic>" {
			break
		}
		if parent != nil {
			content, err := parseAssistantContent(msg["content"])
			if err != nil {
				t.streamErr = err
				return
			}
			for _, item := range content.items {
				if item.req != nil {
					t.emitRequest(*item.req, false)
				}
				if item.res != nil {
					t.emitResult(*item.res)
				}
				if t.streamErr != nil || t.err != nil {
					return
				}
			}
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
		for _, item := range content.items {
			if item.req != nil {
				if strings.TrimSpace(item.preText) != "" {
					if err := t.addText(msgID, item.preText); err != nil {
						t.streamErr = err
						return
					}
				}
				t.flushPendingMessage()
				t.emitRequest(*item.req, true)
			}
			if item.res != nil {
				t.emitResult(*item.res)
			}
			if t.streamErr != nil || t.err != nil {
				return
			}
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
		for _, id := range r.PermissionDenials {
			t.emitRefusal(id)
			if t.streamErr != nil || t.err != nil {
				return
			}
		}
		if r.StartedInBackground > 0 {
			t.addBlindSpot("background-agents")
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
	for id := range t.reqBgAgent {
		if !t.reqFailed[id] || t.reqSucceeded[id] {
			t.addBlindSpot("background-agents")
		}
	}
	blindSpots := []string{}
	if len(t.blindSpots) > 0 {
		blindSpots = slices.Sorted(maps.Keys(t.blindSpots))
	}
	end := map[string]any{"type": "end", "blindSpots": blindSpots}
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
