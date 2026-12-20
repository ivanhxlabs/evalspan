package pi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/harness"
	"github.com/ivanhxlabs/evalspan/internal/strictjson"
)

type translator struct {
	out       *json.Encoder
	writeErr  error
	streamErr error
	messages  []message
	aborted   bool
}

type message struct {
	Role                  string          `json:"role"`
	Provider              string          `json:"provider"`
	Model                 string          `json:"model"`
	ThinkingLevel         string          `json:"thinkingLevel"`
	ProviderThinkingLevel string          `json:"providerThinkingLevel"`
	StopReason            string          `json:"stopReason"`
	Content               json.RawMessage `json:"content"`
	Usage                 *usage          `json:"usage"`
}

type usage struct {
	Input      *int64 `json:"input"`
	Output     *int64 `json:"output"`
	CacheRead  *int64 `json:"cacheRead"`
	CacheWrite *int64 `json:"cacheWrite"`
	Cost       struct {
		Total             *float64 `json:"total"`
		TotalFromProvider bool     `json:"totalFromProvider"`
	} `json:"cost"`
}

func newTranslator(version, _ string, out io.Writer) harness.Stream {
	t := &translator{out: json.NewEncoder(out)}
	t.emit(map[string]any{"type": "start", "contract": 1, "adapter": map[string]string{"name": Name, "version": AdapterVersion}, "harness": map[string]string{"name": "Pi", "version": version}})
	return t
}

func (t *translator) emit(event map[string]any) {
	if t.writeErr == nil {
		t.writeErr = t.out.Encode(event)
	}
}

func (t *translator) Line(raw []byte) {
	if t.streamErr != nil {
		return
	}
	var record struct {
		Type     string    `json:"type"`
		Messages []message `json:"messages"`
		Aborted  bool      `json:"aborted"`
	}
	if err := strictjson.DecodeOpen(raw, &record); err != nil || record.Type == "" {
		t.streamErr = errors.New("invalid Pi stream record")
		return
	}
	switch record.Type {
	case "agent_end":
		if t.messages != nil || len(record.Messages) == 0 {
			t.streamErr = errors.New("expected one Pi agent_end with messages")
			return
		}
		t.messages = record.Messages
	case "agent_settled":
		t.aborted = record.Aborted
	}
}

func (t *translator) Finish(ctxErr, scanErr, waitErr error) error {
	end := map[string]any{"type": "end", "blindSpots": []string{}, "captured": false, "status": "failed"}
	switch {
	case ctxErr != nil:
		end["status"], end["reason"] = "stopped", ctxErr.Error()
	case t.streamErr != nil || scanErr != nil || waitErr != nil:
		end["reason"] = fmt.Sprintf("Pi output incomplete: %v", errors.Join(t.streamErr, scanErr, waitErr))
	case t.aborted:
		end["status"], end["reason"] = "stopped", "Pi aborted the trial"
	case len(t.messages) == 0:
		end["reason"] = "Pi ended without agent_end"
	default:
		last := t.messages[len(t.messages)-1]
		if last.Role != "assistant" || last.StopReason != "stop" {
			end["reason"] = "Pi ended without a completed assistant reply"
			break
		}
		if err := t.reply(last); err != nil {
			return err
		}
		end["status"], end["reason"], end["captured"] = "completed", "completed", true
	}
	t.emit(end)
	return t.writeErr
}

func (t *translator) reply(last message) error {
	var parts []struct {
		Type string  `json:"type"`
		Text *string `json:"text"`
	}
	if err := json.Unmarshal(last.Content, &parts); err != nil {
		return errors.New("invalid Pi assistant content")
	}
	var texts []string
	for _, p := range parts {
		if p.Type == "text" && p.Text != nil {
			texts = append(texts, *p.Text)
		}
	}
	if len(texts) == 0 {
		return errors.New("no final answer text in Pi's reply")
	}
	settings := map[string]any{"type": "settings"}
	missing := []string{"tools", "skills", "permissionMode", "invokedSkills"}
	if last.Provider != "" && last.Model != "" {
		settings["model"] = last.Provider + "/" + last.Model
	} else {
		missing = append(missing, "model")
	}
	effort := last.ProviderThinkingLevel
	if effort == "" {
		effort = last.ThinkingLevel
	}
	if effort != "" {
		settings["effort"] = effort
	} else {
		missing = append(missing, "effort")
	}
	settings["missing"] = missing
	t.emit(settings)
	for _, m := range t.messages {
		if m.Role != "assistant" {
			continue
		}
		if m.Model != last.Model || m.Provider != last.Provider {
			return errors.New("conflicting Pi assistant models")
		}
		if err := t.usage(m.Usage); err != nil {
			return err
		}
	}
	t.emit(map[string]any{"type": "message", "agent": "caller", "text": strings.Join(texts, "\n"), "final": true})
	return t.writeErr
}

func (t *translator) usage(u *usage) error {
	if u == nil {
		u = &usage{}
	}
	event := map[string]any{"type": "usage"}
	var missing []string
	if u.Input != nil {
		count := *u.Input
		for _, extra := range []*int64{u.CacheRead, u.CacheWrite} {
			if extra != nil {
				if count < 0 || *extra < 0 || count > math.MaxInt64-*extra {
					return errors.New("invalid Pi input token count")
				}
				count += *extra
			}
		}
		event["inputTokens"] = count
	} else {
		missing = append(missing, "inputTokens")
	}
	if u.Output != nil {
		event["outputTokens"] = *u.Output
	} else {
		missing = append(missing, "outputTokens")
	}
	if u.Cost.Total != nil {
		event["cost"], event["estimated"] = *u.Cost.Total, !u.Cost.TotalFromProvider
	} else {
		missing = append(missing, "cost", "estimated")
	}
	if len(missing) > 0 {
		event["missing"] = missing
	}
	t.emit(event)
	return t.writeErr
}
