package claudecode

import (
	"encoding/json"
	"fmt"
	"io"
)

type translator struct {
	out            io.Writer
	harnessVersion string
	plannedModel   string
	effort         string
	err            error

	settingsSent bool
	model        string
	conflict     string
	final        *string
	result       *streamResult
	lines        int
}

type streamResult struct {
	Subtype    string             `json:"subtype"`
	IsError    bool               `json:"is_error"`
	Result     *string            `json:"result"`
	TotalCost  *float64           `json:"total_cost_usd"`
	Terminal   string             `json:"terminal_reason"`
	ModelUsage map[string]modelUs `json:"modelUsage"`
	Usage      *struct {
		InputTokens         *int64 `json:"input_tokens"`
		OutputTokens        *int64 `json:"output_tokens"`
		CacheCreationTokens *int64 `json:"cache_creation_input_tokens"`
		CacheReadTokens     *int64 `json:"cache_read_input_tokens"`
	} `json:"usage"`
}

type modelUs struct {
	CostBasis string `json:"costBasis"`
}

func newTranslator(harnessVersion, model, effort string, out io.Writer) *translator {
	return &translator{out: out, harnessVersion: harnessVersion, plannedModel: model, effort: effort}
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

func (t *translator) line(raw []byte) {
	t.lines++
	var head struct {
		Type    string `json:"type"`
		Subtype string `json:"subtype"`
		Model   string `json:"model"`
		Message *struct {
			Model   string `json:"model"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"message"`
		ParentToolUseID *string `json:"parent_tool_use_id"`
	}
	if json.Unmarshal(raw, &head) != nil {
		return
	}
	switch {
	case head.Type == "assistant" && head.Message != nil && head.ParentToolUseID == nil:
		m := head.Message.Model
		if m == "" || m == "<synthetic>" {
			break
		}
		if t.model != "" && t.model != m {
			t.conflict = fmt.Sprintf("Claude Code reported replies from both %s and %s", t.model, m)
		}
		t.model = m
	case head.Type == "result":
		var r streamResult
		if json.Unmarshal(raw, &r) == nil {
			t.result = &r
			if r.Result != nil && !r.IsError {
				t.final = r.Result
			}
		}
	}
}

func (t *translator) sendSettings() {
	if t.settingsSent {
		return
	}
	t.settingsSent = true
	if t.conflict != "" {
		t.err = fmt.Errorf("%s", t.conflict)
		return
	}
	s := map[string]any{"type": "settings", "tools": []string{}, "skills": []string{}, "permissionMode": "default", "invokedSkills": []string{}}
	var missing []string
	if t.model != "" {
		s["model"] = t.model
	} else {
		missing = append(missing, "model")
	}
	if t.effort != "" {
		s["effort"] = t.effort
		s["details"] = map[string]any{"effortSource": "requested with --effort; Claude Code doesn't report the effort it applied"}
	} else {
		missing = append(missing, "effort")
	}
	if len(missing) > 0 {
		s["missing"] = missing
	}
	t.emit(s)
}

func (t *translator) finish(ctxErr, scanErr, waitErr error, stderr string) {
	t.sendSettings()
	if t.final != nil {
		t.emit(map[string]any{"type": "message", "agent": "caller", "text": *t.final, "final": true})
	}
	if r := t.result; r != nil {
		u := map[string]any{"type": "usage"}
		var missing []string
		if r.Usage != nil && r.Usage.InputTokens != nil && r.Usage.OutputTokens != nil {
			in := *r.Usage.InputTokens
			for _, extra := range []*int64{r.Usage.CacheCreationTokens, r.Usage.CacheReadTokens} {
				if extra != nil {
					in += *extra
				}
			}
			u["inputTokens"] = in
			u["outputTokens"] = *r.Usage.OutputTokens
		} else {
			missing = append(missing, "inputTokens", "outputTokens")
		}
		if r.TotalCost != nil {
			u["cost"] = *r.TotalCost
			u["estimated"] = true
			basis := ""
			for _, m := range r.ModelUsage {
				basis = m.CostBasis
			}
			u["details"] = map[string]any{"costSource": "Claude Code's total_cost_usd, its own estimate from list prices", "costBasis": basis}
		} else {
			missing = append(missing, "cost", "estimated")
		}
		if len(missing) > 0 {
			u["missing"] = missing
		}
		t.emit(u)
	}
	end := map[string]any{"type": "end", "blindSpots": []string{}}
	switch {
	case ctxErr != nil:
		end["status"], end["reason"], end["captured"] = "stopped", "the attempt reached its time limit", false
	case scanErr != nil:
		end["status"], end["reason"], end["captured"] = "failed", fmt.Sprintf("the output couldn't be read: %v", scanErr), false
	case t.result == nil:
		reason := "Claude Code ended without a result"
		if waitErr != nil {
			reason = fmt.Sprintf("Claude Code ended without a result: %v", waitErr)
		}
		if stderr != "" {
			reason += ": " + firstLine(stderr)
		}
		end["status"], end["reason"], end["captured"] = "failed", reason, false
	case t.result.IsError:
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

func firstLine(s string) string {
	for i, r := range s {
		if r == '\n' {
			return s[:i]
		}
	}
	if len(s) > 300 {
		return s[:300]
	}
	return s
}
