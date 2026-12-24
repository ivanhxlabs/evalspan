package claudecode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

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
	pendingMessage *string
	streamErr      error
	result         *streamResult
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
	text := *t.pendingMessage
	t.pendingMessage = nil
	t.emitMessage(text, false)
}

func parseAssistantContent(raw json.RawMessage) (string, bool, error) {
	if len(raw) == 0 {
		return "", false, nil
	}
	var blocks []json.RawMessage
	if err := json.Unmarshal(raw, &blocks); err != nil || blocks == nil {
		return "", false, errors.New("a Claude Code assistant message.content must be a JSON array")
	}
	var buf strings.Builder
	hasToolUse := false
	for _, blockRaw := range blocks {
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(blockRaw, &obj); err != nil || obj == nil {
			return "", false, errors.New("each Claude Code assistant message.content block must be a JSON object")
		}
		rawType, ok := obj["type"]
		if !ok {
			return "", false, errors.New("a Claude Code assistant content block is missing its type field")
		}
		var blockType *string
		if err := json.Unmarshal(rawType, &blockType); err != nil || blockType == nil || *blockType == "" {
			return "", false, errors.New("a Claude Code assistant content block has a non-string or empty type")
		}
		switch *blockType {
		case "text":
			rawText, ok := obj["text"]
			if !ok {
				return "", false, errors.New("a Claude Code assistant text block is missing its text field")
			}
			var s *string
			if err := json.Unmarshal(rawText, &s); err != nil || s == nil {
				return "", false, errors.New("a Claude Code assistant text block has a non-string text field")
			}
			buf.WriteString(*s)
		case "tool_use", "server_tool_use":
			hasToolUse = true
		}
	}
	return buf.String(), hasToolUse, nil
}

func (t *translator) Line(raw []byte) {
	if t.streamErr != nil {
		return
	}
	var head struct {
		Type    string `json:"type"`
		Subtype string `json:"subtype"`
		Message *struct {
			Model   string          `json:"model"`
			Content json.RawMessage `json:"content"`
		} `json:"message"`
		ParentToolUseID *string `json:"parent_tool_use_id"`
	}
	if err := strictjson.DecodeOpen(raw, &head); err != nil {
		t.streamErr = fmt.Errorf("invalid Claude Code stream record: %w", err)
		return
	}
	switch {
	case head.Type == "":
		t.streamErr = errors.New("a Claude Code stream record has no type")
	case head.Type == "system" && head.Subtype == "init":
		var init map[string]json.RawMessage
		if err := json.Unmarshal(raw, &init); err != nil {
			t.streamErr = fmt.Errorf("invalid Claude Code settings: %w", err)
			return
		}
		t.init = init
	case head.Type == "user" && head.ParentToolUseID == nil:
		t.flushPendingMessage()
	case head.Type == "assistant" && head.Message != nil && head.ParentToolUseID == nil:
		m := head.Message.Model
		if m == "<synthetic>" {
			break
		}
		text, hasToolUse, err := parseAssistantContent(head.Message.Content)
		if err != nil {
			t.streamErr = err
			return
		}
		if m != "" {
			if t.model != "" && t.model != m {
				t.modelConflict = fmt.Errorf("conflicting Claude Code replies from both %s and %s", t.model, m)
			}
			t.model = m
		}
		hasText := strings.TrimSpace(text) != ""
		if hasText || hasToolUse {
			t.flushPendingMessage()
		}
		if hasText {
			if hasToolUse {
				t.emitMessage(text, false)
			} else {
				t.pendingMessage = &text
			}
		}
	case head.Type == "result":
		t.result = nil
		var r streamResult
		if err := json.Unmarshal(raw, &r); err != nil {
			t.streamErr = fmt.Errorf("invalid Claude Code result: %w", err)
			return
		}
		if r.IsError == nil {
			t.streamErr = errors.New("a Claude Code result needs a boolean is_error")
			return
		}
		if !*r.IsError && r.Result != nil {
			if t.answer != nil && *t.answer != *r.Result {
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
			if t.pendingMessage != nil && *t.pendingMessage != *r.Result {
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
