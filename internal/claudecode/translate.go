package claudecode

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/ivanhxlabs/evalspan/internal/events"
	"github.com/ivanhxlabs/evalspan/internal/fileio"
	"github.com/ivanhxlabs/evalspan/internal/harness"
	"github.com/ivanhxlabs/evalspan/internal/strictjson"
	"github.com/ivanhxlabs/evalspan/internal/trial"
	"github.com/ivanhxlabs/evalspan/internal/usage"
)

type translator struct {
	out            io.Writer
	save           func(string, io.Reader) error
	exitCode       int
	harnessVersion string
	prompt         string
	promptOmitted  bool
	effort         string
	deniedReads    []string
	stagedSkills   []trial.StagedSkill
	err            error

	init             map[string]json.RawMessage
	model            string
	modelConflict    error
	answerConflict   error
	answer           *string
	pendingMessage   *pendingMessage
	streamErr        error
	result           *streamResult
	turnLimitReached bool
	requests         map[string]*observedRequest
	blindSpots       map[string]bool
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

const resultErrorMaxTurns = "error_max_turns"

type streamResult struct {
	Subtype             string                `json:"subtype"`
	IsError             *bool                 `json:"is_error"`
	Result              *string               `json:"result"`
	TotalCost           *float64              `json:"total_cost_usd"`
	Terminal            string                `json:"terminal_reason"`
	ModelUsage          map[string]modelUsage `json:"modelUsage"`
	PermissionDenials   []permissionDenial
	StartedInBackground int64
	Usage               struct {
		InputTokens         *int64 `json:"input_tokens"`
		OutputTokens        *int64 `json:"output_tokens"`
		CacheCreationTokens *int64 `json:"cache_creation_input_tokens"`
		CacheReadTokens     *int64 `json:"cache_read_input_tokens"`
	} `json:"usage"`
}

func (r streamResult) hasFinalAnswer() bool {
	return !*r.IsError && r.Subtype != resultErrorMaxTurns && r.Result != nil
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
		save:           req.Save,
		harnessVersion: harnessVersion,
		prompt:         req.Prompt,
		promptOmitted:  req.PromptOmitted,
		effort:         req.Effort,
		deniedReads:    denied,
		stagedSkills:   slices.Clone(req.Skills),
		requests:       map[string]*observedRequest{},
		blindSpots:     map[string]bool{},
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
	id, kind, name string
	input          json.RawMessage
	fields         map[string]json.RawMessage
	bgAgent        bool
}

type parsedResult struct {
	toolUseID, kind string
	failed          bool
	content         json.RawMessage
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

func equivalentTool(kind, name string) string {
	if kind == "tool_use" && name == "Task" {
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

func decodeStreamResult(record map[string]json.RawMessage, subtype string) (streamResult, error) {
	r := streamResult{Subtype: subtype}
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
			label := fmt.Sprintf("permission_denials[%d]", i)
			id, err := decodeRequiredString(entry, "tool_use_id", label)
			if err != nil {
				return r, err
			}
			denial := permissionDenial{id: id}
			if _, ok := entry["tool_name"]; ok {
				denial.name, err = decodeRequiredString(entry, "tool_name", label)
				if err != nil {
					return r, err
				}
			}
			if _, ok := entry["tool_input"]; ok {
				_, denial.input, err = decodeRequiredObject(entry, "tool_input", label)
				if err != nil {
					return r, err
				}
			}
			r.PermissionDenials = append(r.PermissionDenials, denial)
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
			return out, fmt.Errorf("the Claude Code message.content[%d] block must be a JSON object: %w", i, err)
		}
		if obj == nil {
			return out, errors.New("each Claude Code assistant message.content block must be a JSON object")
		}
		rawType, ok := obj["type"]
		if !ok {
			return out, errors.New("a Claude Code assistant content block is missing its type field")
		}
		var blockType *string
		if err := json.Unmarshal(rawType, &blockType); err != nil {
			return out, fmt.Errorf("the Claude Code message.content[%d] block has a non-string or empty type: %w", i, err)
		}
		if blockType == nil || *blockType == "" {
			return out, errors.New("a Claude Code assistant content block has a non-string or empty type")
		}
		label := fmt.Sprintf("the Claude Code message.content[%d] %s block", i, *blockType)
		switch {
		case *blockType == "text":
			rawText, ok := obj["text"]
			if !ok {
				return out, errors.New("a Claude Code assistant text block is missing its text field")
			}
			var s *string
			if err := json.Unmarshal(rawText, &s); err != nil {
				return out, fmt.Errorf("the Claude Code message.content[%d] block has a non-string text field: %w", i, err)
			}
			if s == nil {
				return out, errors.New("a Claude Code assistant text block has a non-string text field")
			}
			buf.WriteString(*s)
		case *blockType == "tool_use" || *blockType == "server_tool_use" || *blockType == "mcp_tool_use":
			id, err := decodeRequiredString(obj, "id", label)
			if err != nil {
				return out, err
			}
			name, err := decodeRequiredString(obj, "name", label)
			if err != nil {
				return out, err
			}
			rawInput, inputFields, err := decodeRequiredObject(obj, "input", label)
			if err != nil {
				return out, err
			}
			bgAgent := false
			if *blockType == "tool_use" && equivalentTool(*blockType, name) == "Agent" {
				bg, err := decodeOptionalBool(inputFields, "run_in_background", label+".input")
				if err != nil {
					return out, err
				}
				bgAgent = bg
			}
			req := parsedRequest{id: id, kind: *blockType, name: name, input: rawInput, fields: inputFields, bgAgent: bgAgent}
			out.items = append(out.items, assistantItem{preText: buf.String(), req: &req})
			buf.Reset()
		case strings.HasSuffix(*blockType, "_tool_result"):
			id, err := decodeRequiredString(obj, "tool_use_id", label)
			if err != nil {
				return out, err
			}
			failed, err := decodeOptionalBool(obj, "is_error", label)
			if err != nil {
				return out, err
			}
			contentError, err := serverResultError(*blockType, obj["content"], label)
			if err != nil {
				return out, err
			}
			res := parsedResult{toolUseID: id, kind: *blockType, failed: failed || contentError}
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
		content := obj["content"]
		if len(content) == 0 || (content[0] != '"' && content[0] != '[') {
			return nil, fmt.Errorf("%s.content must be a string or an array", label)
		}
		results = append(results, parsedResult{toolUseID: id, kind: blockType, failed: failed, content: content})
	}
	return results, nil
}

type toolRefusal struct {
	id          string
	notExecuted bool
}

func parseToolResultMetaRefusals(raw json.RawMessage) ([]toolRefusal, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var entries []json.RawMessage
	if err := json.Unmarshal(raw, &entries); err != nil || entries == nil {
		return nil, errors.New("a Claude Code user tool_result_meta must be a JSON array")
	}
	var refused []toolRefusal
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
		kind, err := decodeOptionalString(entry, "non_execution_kind", fmt.Sprintf("the Claude Code tool_result_meta[%d] entry", i))
		if err != nil {
			return nil, err
		}
		refused = append(refused, toolRefusal{id: id, notExecuted: kind == "permission-rule"})
	}
	return refused, nil
}

func (t *translator) addBlindSpot(name string) {
	t.blindSpots[name] = true
}

func (t *translator) emitRequest(req parsedRequest, parent string) {
	if t.requests[req.id] != nil {
		t.streamErr = fmt.Errorf("duplicate Claude Code tool_use id %q", req.id)
		return
	}
	digest, err := t.inputDigest(req.kind, req.name, req.fields)
	if err != nil {
		t.streamErr = err
		return
	}
	observed := &observedRequest{kind: req.kind, name: req.name, parent: parent, background: req.bgAgent, input: digest}
	t.requests[req.id] = observed
	tool := equivalentTool(req.kind, req.name)
	eq := map[string]any{"tool": tool, "input": req.input}
	if req.kind == "tool_use" {
		var missing []string
		for _, key := range requiredToolInputs[tool] {
			value, ok := req.fields[key]
			if !ok {
				missing = append(missing, "input."+key)
			} else if (key == "edits" && value[0] != '[') || (key != "edits" && value[0] != '"') {
				t.streamErr = fmt.Errorf("invalid %s input.%s", tool, key)
				return
			}
		}
		if len(missing) > 0 {
			observed.partial = true
			eq["missing"] = missing
		}
	}
	ev := map[string]any{
		"type": "request", "id": req.id, "tool": req.name, "input": req.input, "equivalent": eq,
	}
	if parent == "" {
		ev["agent"] = events.Caller
	} else {
		ev["missing"] = []string{"agent"}
	}
	t.emit(ev)
}

func (t *translator) emitResult(res parsedResult, parent string) {
	req := t.requests[res.toolUseID]
	if req == nil {
		t.streamErr = fmt.Errorf("a Claude Code tool_result references unknown tool_use_id %q", res.toolUseID)
		return
	}
	if req.parent != parent || !req.accepts(res.kind) {
		t.streamErr = fmt.Errorf("a Claude Code %s has incompatible request or parent for tool_use_id %q", res.kind, res.toolUseID)
		return
	}
	status := "succeeded"
	if res.failed {
		status = "failed"
		req.failed = true
	} else {
		req.succeeded = true
	}
	t.emit(map[string]any{"type": "result", "request": res.toolUseID, "status": status})
}

func (t *translator) emitRefusal(toolUseID string) {
	req := t.requests[toolUseID]
	if req == nil {
		t.streamErr = fmt.Errorf("a Claude Code refusal references unknown tool_use_id %q", toolUseID)
		return
	}
	if req.refused {
		return
	}
	req.refused = true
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
		id, err := decodeOptionalString(record, "tool_use_id", "a Claude Code task_started event")
		if err != nil {
			t.streamErr = err
			return
		}
		req := t.requests[id]
		if bg && (req.delegation() || isAgentTask(taskType, subagentType) || (req == nil && taskType != "local_bash")) {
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
	subtype, err := decodeOptionalString(record, "subtype", "a Claude Code stream record")
	if err != nil {
		t.streamErr = err
		return
	}
	var recordType string
	var parent *string
	for _, field := range []struct {
		key string
		dst any
	}{
		{"type", &recordType},
		{"parent_tool_use_id", &parent},
	} {
		if err := decodeField(record[field.key], field.key, field.dst); err != nil {
			t.streamErr = fmt.Errorf("invalid Claude Code stream record: %w", err)
			return
		}
	}
	parentID := ""
	if parent != nil {
		if strings.TrimSpace(*parent) == "" {
			t.streamErr = errors.New("a Claude Code parent_tool_use_id must be nonblank")
			return
		}
		parentID = *parent
		if (recordType == "assistant" || recordType == "user") && !t.requests[parentID].delegation() {
			t.addBlindSpot("missing-delegation-parent")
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
		async, err := asyncToolResult(record, results)
		if err != nil {
			t.streamErr = err
			return
		}
		if async {
			t.addBlindSpot("background-agents")
		}
		for _, res := range results {
			t.emitResult(res, parentID)
			if t.streamErr != nil || t.err != nil {
				return
			}
		}
		refused, err := parseToolResultMetaRefusals(record["tool_result_meta"])
		if err != nil {
			t.streamErr = err
			return
		}
		for _, refusal := range refused {
			t.emitRefusal(refusal.id)
			if t.streamErr != nil || t.err != nil {
				return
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
		callerText := parent == nil && m != "<synthetic>"
		if callerText && m != "" {
			if t.model != "" && t.model != m {
				t.modelConflict = fmt.Errorf("conflicting Claude Code replies from both %s and %s", t.model, m)
			}
			t.model = m
		}
		var msgID string
		if callerText {
			if err := decodeField(msg["id"], "message.id", &msgID); err != nil {
				t.streamErr = fmt.Errorf("invalid Claude Code stream record: %w", err)
				return
			}
		}
		content, err := parseAssistantContent(msg["content"])
		if callerText && t.result != nil {
			t.result = nil
			t.flushPendingMessage()
		}
		for _, item := range content.items {
			if item.req != nil {
				if callerText && strings.TrimSpace(item.preText) != "" {
					if err := t.addText(msgID, item.preText); err != nil {
						t.streamErr = err
						return
					}
				}
				if callerText {
					t.flushPendingMessage()
				}
				t.emitRequest(*item.req, parentID)
			}
			if item.res != nil {
				t.emitResult(*item.res, parentID)
			}
			if t.streamErr != nil || t.err != nil {
				return
			}
		}
		if err != nil || !callerText {
			t.streamErr = err
			return
		}
		if strings.TrimSpace(content.trailing) != "" {
			t.streamErr = t.addText(msgID, content.trailing)
		} else if content.hasOtherBlock && msgID != "" && t.pendingMessage != nil && t.pendingMessage.id == msgID {
			t.pendingMessage.separated = true
		}
	case "result":
		t.result = nil
		r, err := decodeStreamResult(record, subtype)
		if err != nil {
			t.streamErr = fmt.Errorf("invalid Claude Code result.%w", err)
			return
		}
		for _, denial := range r.PermissionDenials {
			t.streamErr = t.recordDenial(denial)
			if t.streamErr != nil || t.err != nil {
				return
			}
		}
		if r.StartedInBackground > 0 {
			t.addBlindSpot("background-agents")
		}
		if t.turnLimitReached && subtype != resultErrorMaxTurns {
			t.streamErr = errors.New("conflicting Claude Code result after reaching the turn limit")
			return
		}
		t.turnLimitReached = subtype == resultErrorMaxTurns
		if r.hasFinalAnswer() {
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

const ExitFile = "claude-exit.json"

type processExit struct {
	Code int `json:"exitCode"`
}

func readExit(paths []string) (func(harness.Stream) error, error) {
	if len(paths) != 1 || filepath.Base(paths[0]) != ExitFile {
		return nil, fmt.Errorf("expected one Claude Code extra named %s", ExitFile)
	}
	f, err := fileio.OpenRegularPath(paths[0])
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(f, 1025))
	if err := errors.Join(err, f.Close()); err != nil {
		return nil, err
	}
	if len(data) > 1024 {
		return nil, fmt.Errorf("%s exceeds 1024 bytes", ExitFile)
	}
	var exit processExit
	if err := strictjson.DecodeRecord(data, &exit); err != nil {
		return nil, fmt.Errorf("invalid %s: %w", ExitFile, err)
	}
	if exit.Code < -1 || exit.Code > 255 {
		return nil, fmt.Errorf("invalid Claude Code exitCode %d", exit.Code)
	}
	return func(stream harness.Stream) error {
		tr, ok := stream.(*translator)
		if !ok {
			return errors.New("unexpected Claude Code stream")
		}
		tr.exitCode = exit.Code
		return nil
	}, nil
}

func (t *translator) Finish(ctxErr, scanErr, waitErr error) error {
	if waitErr != nil {
		t.exitCode = -1
		if exit, ok := errors.AsType[*exec.ExitError](waitErr); ok {
			t.exitCode = exit.ExitCode()
		}
	}
	if t.save != nil {
		data, err := json.Marshal(processExit{Code: t.exitCode})
		if err != nil {
			return err
		}
		if err := t.save(ExitFile, bytes.NewReader(data)); err != nil {
			return fmt.Errorf("save Claude Code process exit: %w", err)
		}
	}
	if waitErr == nil && t.exitCode != 0 {
		if t.exitCode == -1 {
			waitErr = errors.New("abnormal process termination")
		} else {
			waitErr = fmt.Errorf("exit status %d", t.exitCode)
		}
	}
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
		if ctxErr == nil && conflict == nil && r.hasFinalAnswer() {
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
	for _, req := range t.requests {
		if req.background && (req.succeeded || (!req.failed && !req.refused)) {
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
		end["details"] = harness.EndDetails{LimitReached: "time"}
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
	case t.result.Subtype == resultErrorMaxTurns:
		end["details"] = harness.EndDetails{LimitReached: "turns"}
		end["status"], end["reason"], end["captured"] = "stopped", "the attempt reached its turn limit", true
		if t.exitCode != 0 && t.exitCode != 1 {
			end["status"], end["reason"] = "failed", fmt.Sprintf("Claude Code exited with an error after reaching its turn limit: %v", waitErr)
		}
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

func maxTurnsExitOK(waitErr error) bool {
	if waitErr == nil {
		return true
	}
	var exitErr *exec.ExitError
	return errors.As(waitErr, &exitErr) && exitErr.ExitCode() == 1
}
