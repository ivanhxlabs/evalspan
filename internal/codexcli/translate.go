package codexcli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/harness"
	"github.com/ivanhxlabs/evalspan/internal/strictjson"
	"github.com/ivanhxlabs/evalspan/internal/usage"
)

type translator struct {
	out            io.Writer
	harnessVersion string
	deniedReads    []string
	err            error

	threadID     string
	answer       *string
	ambiguous    bool
	usage        *streamUsage
	turnEnded    bool
	failure      string
	streamErr    error
	telemetry    []startRecord
	invocations  []skillInvocationRecord
	telemetryErr error
}

type streamUsage struct {
	InputTokens  *int64 `json:"input_tokens"`
	OutputTokens *int64 `json:"output_tokens"`
}

func newTranslator(harnessVersion string, req harness.Request, out io.Writer) harness.Stream {
	denied := req.VerbatimDeniedReads
	if denied == nil {
		denied = DeniedReads(req)
	}
	t := &translator{out: out, harnessVersion: harnessVersion, deniedReads: denied}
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
		"harness": map[string]string{"name": "Codex CLI", "version": t.harnessVersion},
	})
}

func (t *translator) Line(raw []byte) {
	if t.streamErr != nil {
		return
	}
	var ev struct {
		Type     string `json:"type"`
		ThreadID string `json:"thread_id"`
		Item     *struct {
			Type string  `json:"type"`
			Text *string `json:"text"`
		} `json:"item"`
		Usage *streamUsage `json:"usage"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := strictjson.DecodeOpen(raw, &ev); err != nil {
		t.streamErr = fmt.Errorf("invalid Codex CLI stream record: %w", err)
		return
	}
	switch ev.Type {
	case "":
		t.streamErr = errors.New("a Codex CLI stream record has no type")
	case "thread.started":
		if t.threadID != "" || ev.ThreadID == "" {
			t.streamErr = errors.New("the Codex CLI stream started its thread twice or without an ID")
			return
		}
		t.threadID = ev.ThreadID
	case "item.completed":
		if ev.Item == nil || strings.TrimSpace(ev.Item.Type) == "" {
			t.streamErr = errors.New("a completed Codex CLI item has no item type")
			return
		}
		if t.turnEnded || ev.Item.Type != "agent_message" {
			break
		}
		if ev.Item.Text == nil {
			t.ambiguous = true
		}
		if t.ambiguous {
			t.answer = nil
			break
		}
		text := *ev.Item.Text
		t.answer = &text
	case "turn.completed":
		if t.turnEnded {
			t.streamErr = errors.New("the Codex CLI stream ended its turn twice")
			return
		}
		if ev.Usage == nil {
			t.streamErr = errors.New("a completed Codex CLI turn reported no usage")
			return
		}
		t.usage, t.turnEnded = ev.Usage, true
	case "turn.failed":
		if t.turnEnded {
			t.streamErr = errors.New("the Codex CLI stream ended its turn twice")
			return
		}
		t.turnEnded = true
		t.failure = "Codex CLI reported that the turn failed"
		if ev.Error != nil && ev.Error.Message != "" {
			t.failure += ": " + ev.Error.Message
		}
	}
}

func (t *translator) startEvent() (startRecord, error) {
	var started startRecord
	for _, r := range t.telemetry {
		if t.threadID == "" || r.thread != t.threadID {
			continue
		}
		if started.thread != "" && started != r {
			return startRecord{}, errors.New("conflicting models or efforts in Codex CLI start events")
		}
		started = r
	}
	return started, nil
}

func (t *translator) invokedSkills() []string {
	var invoked []string
	for _, r := range t.invocations {
		if t.threadID == "" || r.thread != t.threadID {
			continue
		}
		if r.invocationType != "explicit" || r.name == "" {
			continue
		}
		if !slices.Contains(invoked, r.name) {
			invoked = append(invoked, r.name)
		}
	}
	return invoked
}

func (t *translator) sendSettings(started startRecord) {
	s := map[string]any{"type": "settings"}
	missing := []string{"tools", "skills", "permissionMode"}
	if invoked := t.invokedSkills(); len(invoked) > 0 {
		s["invokedSkills"] = invoked
	} else {
		missing = append(missing, "invokedSkills")
	}
	details := map[string]any{"deniedReads": t.deniedReads}
	if m := started.model; m != "" {
		s["model"] = m
		details["modelSource"] = "the model Codex CLI requested, from its telemetry start event"
	} else {
		missing = append(missing, "model")
	}
	s["details"] = details
	if e := started.effort; e != "" {
		s["effort"] = e
	} else {
		missing = append(missing, "effort")
	}
	s["missing"] = missing
	t.emit(s)
}

func (t *translator) Finish(ctxErr, scanErr, waitErr error) error {
	t.finish(ctxErr, scanErr, waitErr)
	return t.err
}

func (t *translator) finish(ctxErr, scanErr, waitErr error) {
	started, conflict := t.startEvent()
	if errors.Is(t.telemetryErr, errAttributeConflict) {
		started, conflict = startRecord{}, t.telemetryErr
	}
	t.sendSettings(started)
	captured := t.turnEnded && t.streamErr == nil && scanErr == nil && ctxErr == nil && t.telemetryErr == nil && conflict == nil
	if captured && t.failure == "" && t.answer != nil {
		t.emit(map[string]any{"type": "message", "agent": "caller", "text": *t.answer, "final": true})
	}
	if t.usage != nil && t.streamErr == nil && scanErr == nil {
		u := usage.Event{
			InputTokens: t.usage.InputTokens, OutputTokens: t.usage.OutputTokens,
			Details: map[string]any{"costSource": "Codex CLI doesn't report a cost"},
		}
		t.emit(u.Encode())
	}
	if conflict != nil {
		t.err = errors.Join(t.err, conflict)
		return
	}
	end := map[string]any{"type": "end", "blindSpots": []string{}}
	switch {
	case errors.Is(ctxErr, context.Canceled):
		end["status"], end["reason"], end["captured"] = "stopped", "the attempt was interrupted", false
	case ctxErr != nil:
		end["status"], end["reason"], end["captured"] = "stopped", "the attempt reached its time limit", false
		end["details"] = harness.EndDetails{LimitReached: "time"}
	case scanErr != nil || t.telemetryErr != nil:
		end["status"], end["reason"], end["captured"] = "failed", fmt.Sprintf("the output couldn't be read: %v", errors.Join(scanErr, t.telemetryErr, waitErr)), false
	case t.streamErr != nil:
		end["status"], end["reason"], end["captured"] = "failed", t.streamErr.Error(), false
	case !t.turnEnded:
		reason := "Codex CLI ended without finishing its turn"
		if waitErr != nil {
			reason = fmt.Sprintf("%s: %v", reason, waitErr)
		}
		end["status"], end["reason"], end["captured"] = "failed", reason, false
	case t.failure != "":
		end["status"], end["reason"], end["captured"] = "failed", t.failure, true
	case waitErr != nil:
		end["status"], end["reason"], end["captured"] = "failed", fmt.Sprintf("Codex CLI exited with an error after its turn: %v", waitErr), true
	default:
		end["status"], end["reason"], end["captured"] = "completed", "completed", true
	}
	t.emit(end)
}
