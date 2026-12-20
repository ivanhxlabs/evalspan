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
	all       []message
	settled   bool
	aborted   bool
}

type message struct {
	Role                  string          `json:"role"`
	Provider              string          `json:"provider"`
	Model                 string          `json:"model"`
	ResponseModel         string          `json:"responseModel"`
	ThinkingLevel         string          `json:"thinkingLevel"`
	ProviderThinkingLevel string          `json:"providerThinkingLevel"`
	StopReason            string          `json:"stopReason"`
	Content               json.RawMessage `json:"content"`
	Usage                 *usage          `json:"usage"`
}

func (m message) reportedModel() string {
	model := m.ResponseModel
	if model == "" {
		model = m.Model
	}
	if m.Provider == "" || model == "" {
		return ""
	}
	return m.Provider + "/" + model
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
		if len(record.Messages) == 0 {
			t.streamErr = errors.New("a Pi agent_end has no messages")
			return
		}
		t.messages, t.settled = record.Messages, false
		t.all = append(t.all, record.Messages...)
	case "agent_settled":
		t.settled, t.aborted = true, record.Aborted
	}
}

func (t *translator) Finish(ctxErr, scanErr, waitErr error) error {
	var last *message
	for i := range t.messages {
		if t.messages[i].Role == "assistant" {
			last = &t.messages[i]
		}
	}
	model := ""
	for _, m := range t.all {
		if reported := m.reportedModel(); m.Role == "assistant" && reported != "" {
			if model != "" && model != reported {
				return fmt.Errorf("conflicting Pi assistant models %s and %s", model, reported)
			}
			model = reported
		}
	}
	if last != nil {
		t.settings(*last, model)
		for _, m := range t.all {
			if m.Role == "assistant" {
				if err := t.usage(m.Usage); err != nil {
					return err
				}
			}
		}
	}
	end := map[string]any{"type": "end", "blindSpots": []string{}, "captured": false, "status": "failed"}
	switch {
	case ctxErr != nil:
		end["status"], end["reason"] = "stopped", ctxErr.Error()
	case t.streamErr != nil || scanErr != nil || waitErr != nil:
		end["reason"] = fmt.Sprintf("Pi output incomplete: %v", errors.Join(t.streamErr, scanErr, waitErr))
	case last == nil:
		end["reason"] = "Pi ended without an assistant reply"
	case !t.settled:
		end["reason"] = "Pi's output ended before it settled"
	case t.aborted:
		end["status"], end["reason"], end["captured"] = "stopped", "Pi aborted the trial", true
	case last.StopReason != "stop":
		end["reason"], end["captured"] = "Pi's reply ended with "+last.StopReason, true
	default:
		answer, err := finalText(last.Content)
		if err != nil {
			end["reason"], end["captured"] = err.Error(), true
			break
		}
		t.emit(map[string]any{"type": "message", "agent": "caller", "text": answer, "final": true})
		end["status"], end["reason"], end["captured"] = "completed", "completed", true
	}
	t.emit(end)
	return t.writeErr
}

func finalText(content json.RawMessage) (string, error) {
	var parts []struct {
		Type          string  `json:"type"`
		Text          *string `json:"text"`
		TextSignature string  `json:"textSignature"`
	}
	if err := json.Unmarshal(content, &parts); err != nil {
		return "", errors.New("the final reply from Pi is unreadable")
	}
	byPhase := map[string][]string{}
	for _, p := range parts {
		if p.Type != "text" {
			continue
		}
		if p.Text == nil {
			return "", errors.New("a text part of Pi's final reply has no text")
		}
		phase := textPhase(p.TextSignature)
		byPhase[phase] = append(byPhase[phase], *p.Text)
	}
	texts := byPhase["final_answer"]
	if texts == nil {
		texts = byPhase[""]
	}
	answer := strings.TrimSpace(strings.Join(texts, ""))
	if answer == "" {
		return "", errors.New("the final reply from Pi has no answer text")
	}
	return answer, nil
}

func textPhase(signature string) string {
	var parsed struct {
		V     int    `json:"v"`
		ID    string `json:"id"`
		Phase string `json:"phase"`
	}
	if !strings.HasPrefix(signature, "{") || json.Unmarshal([]byte(signature), &parsed) != nil || parsed.V != 1 || parsed.ID == "" {
		return ""
	}
	if parsed.Phase == "commentary" || parsed.Phase == "final_answer" {
		return parsed.Phase
	}
	return ""
}

func (t *translator) settings(last message, model string) {
	settings := map[string]any{"type": "settings"}
	missing := []string{"tools", "skills", "permissionMode", "invokedSkills"}
	if model != "" {
		settings["model"] = model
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
