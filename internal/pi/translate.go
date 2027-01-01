package pi

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/harness"
	"github.com/ivanhxlabs/evalspan/internal/strictjson"
	"github.com/ivanhxlabs/evalspan/internal/trial"
	"github.com/ivanhxlabs/evalspan/internal/usage"
)

type translator struct {
	out             *json.Encoder
	writeErr        error
	streamErr       error
	stagedSkills    []trial.StagedSkill
	availableSkills []string
	skillLocations  map[string]string
	ambiguousSkills bool
	invokedSkills   []string
	sawUserMessage  bool
	pending         []message
	last            *message
	model           string
	conflict        error
	settled         bool
	aborted         bool
}

type message struct {
	Role                  string                     `json:"role"`
	Provider              string                     `json:"provider"`
	Model                 string                     `json:"model"`
	ResponseModel         string                     `json:"responseModel"`
	ThinkingLevel         string                     `json:"thinkingLevel"`
	ProviderThinkingLevel string                     `json:"providerThinkingLevel"`
	StopReason            string                     `json:"stopReason"`
	Content               json.RawMessage            `json:"content"`
	Sections              map[string]json.RawMessage `json:"sections"`
	Usage                 *messageUsage              `json:"usage"`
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

type messageUsage struct {
	Input      *int64 `json:"input"`
	Output     *int64 `json:"output"`
	CacheRead  *int64 `json:"cacheRead"`
	CacheWrite *int64 `json:"cacheWrite"`
	Cost       struct {
		Total             *float64 `json:"total"`
		TotalFromProvider bool     `json:"totalFromProvider"`
	} `json:"cost"`
}

func newTranslator(version string, req harness.Request, out io.Writer) harness.Stream {
	t := &translator{
		out:          json.NewEncoder(out),
		stagedSkills: slices.Clone(req.Skills),
	}
	t.emit(map[string]any{"type": "start", "contract": 1, "adapter": map[string]string{"name": Name, "version": AdapterVersion}, "harness": map[string]string{"name": "Pi", "version": version}})
	return t
}

func (t *translator) emit(event map[string]any) {
	if t.writeErr == nil {
		t.writeErr = t.out.Encode(event)
	}
}

func (t *translator) Line(raw []byte) {
	if t.streamErr != nil || t.writeErr != nil {
		return
	}
	var record struct {
		Type     string          `json:"type"`
		Message  json.RawMessage `json:"message"`
		Messages []message       `json:"messages"`
		Aborted  *bool           `json:"aborted"`
		Result   *struct {
			Usage *messageUsage `json:"usage"`
		} `json:"result"`
	}
	if err := strictjson.DecodeOpen(raw, &record); err != nil || record.Type == "" {
		t.streamErr = errors.New("invalid Pi stream record")
		return
	}
	switch record.Type {
	case "message_start":
		var m message
		if err := json.Unmarshal(record.Message, &m); err != nil || m.Role == "" {
			t.streamErr = errors.New("invalid Pi message_start")
			return
		}
		if err := t.observeSkillContext(m); err != nil {
			t.streamErr = err
			return
		}
	case "message_end":
		var m message
		if err := json.Unmarshal(record.Message, &m); err != nil || m.Role == "" {
			t.streamErr = errors.New("invalid Pi message_end")
			return
		}
		if err := t.observeSkillContext(m); err != nil {
			t.streamErr = err
			return
		}
		if m.Role == "assistant" {
			t.pending = append(t.pending, m)
			t.settled = false
		}
	case "agent_end":
		if len(record.Messages) == 0 {
			t.streamErr = errors.New("a Pi agent_end has no messages")
			return
		}
		t.last, t.settled = nil, false
		for i := range record.Messages {
			m := &record.Messages[i]
			if m.Role != "assistant" {
				continue
			}
			if len(t.pending) > 0 {
				finished := t.pending[0]
				if finished.Usage != nil && m.Usage != nil && !reflect.DeepEqual(finished.Usage, m.Usage) {
					t.streamErr = errors.New("the Pi agent_end disagrees with finalized message usage")
					return
				}
				if m.Usage == nil {
					m.Usage = finished.Usage
				}
				t.pending = t.pending[1:]
			}
			t.account(*m)
			t.last = m
		}
		if len(t.pending) != 0 {
			t.streamErr = errors.New("the Pi agent_end omitted a finalized assistant message")
		}
	case "compaction_end":
		var u *messageUsage
		if record.Result != nil {
			u = record.Result.Usage
		}
		if err := t.usage(u); err != nil {
			t.writeErr = err
		}
	case "agent_settled":
		if record.Aborted == nil {
			t.streamErr = errors.New("the Pi settlement didn't report whether the trial was aborted")
			return
		}
		t.settled, t.aborted = true, *record.Aborted
	}
}

func (t *translator) account(m message) {
	if err := t.usage(m.Usage); err != nil {
		t.writeErr = err
		return
	}
	if reported := m.reportedModel(); reported != "" && t.conflict == nil {
		if t.model != "" && t.model != reported {
			t.conflict = fmt.Errorf("conflicting Pi assistant models %s and %s", t.model, reported)
		}
		t.model = reported
	}
}

func (t *translator) Finish(ctxErr, scanErr, waitErr error) error {
	last := t.last
	for i := range t.pending {
		last = &t.pending[i]
		t.account(*last)
	}
	if t.conflict != nil || t.writeErr != nil {
		return errors.Join(t.conflict, t.writeErr)
	}
	if last != nil {
		t.settings(*last, t.model)
	}
	end := map[string]any{"type": "end", "blindSpots": []string{}, "captured": false, "status": "failed"}
	switch {
	case errors.Is(ctxErr, context.Canceled):
		end["status"], end["reason"] = "stopped", "the attempt was interrupted"
	case ctxErr != nil:
		end["status"], end["reason"] = "stopped", "the attempt reached its time limit"
		end["details"] = harness.EndDetails{LimitReached: "time"}
	case t.streamErr != nil || scanErr != nil || waitErr != nil:
		end["reason"] = fmt.Sprintf("Pi output incomplete: %v", errors.Join(t.streamErr, scanErr, waitErr))
	case last == nil:
		end["reason"] = "Pi ended without an assistant reply"
	case len(t.pending) != 0:
		end["reason"] = "Pi's output ended before agent_end"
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
		Type          string          `json:"type"`
		Text          *string         `json:"text"`
		TextSignature json.RawMessage `json:"textSignature"`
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
		phase, err := textPhase(p.TextSignature)
		if err != nil {
			return "", fmt.Errorf("invalid Pi text signature: %w", err)
		}
		byPhase[phase] = append(byPhase[phase], *p.Text)
	}
	texts := byPhase["final_answer"]
	if texts == nil && byPhase["commentary"] == nil {
		texts = byPhase[""]
	}
	answer := strings.TrimSpace(strings.Join(texts, ""))
	if answer == "" {
		return "", errors.New("the final reply from Pi has no answer text")
	}
	return answer, nil
}

func textPhase(raw json.RawMessage) (string, error) {
	if raw == nil {
		return "", nil
	}
	var signature string
	if err := strictjson.Decode(raw, &signature); err != nil {
		return "", err
	}
	signature = strings.TrimSpace(signature)
	if signature == "" {
		return "", errors.New("empty signature")
	}
	if !strings.HasPrefix(signature, "{") && !strings.HasPrefix(signature, "[") {
		return "", nil
	}
	var parsed struct {
		V     int     `json:"v"`
		ID    string  `json:"id"`
		Phase *string `json:"phase"`
	}
	if err := strictjson.Decode([]byte(signature), &parsed); err != nil {
		return "", err
	}
	if parsed.V != 1 || strings.TrimSpace(parsed.ID) == "" {
		return "", errors.New("expected version 1 and a nonblank ID")
	}
	if parsed.Phase == nil {
		return "", nil
	}
	if *parsed.Phase != "commentary" && *parsed.Phase != "final_answer" {
		return "", errors.New("unknown answer phase")
	}
	return *parsed.Phase, nil
}

func piSkillInventoryAmbiguous(content json.RawMessage) (bool, error) {
	trimmed := strings.TrimSpace(string(content))
	if trimmed == "" || trimmed == "null" {
		return true, nil
	}
	if strings.HasPrefix(trimmed, `"`) {
		var text string
		if err := strictjson.Decode(content, &text); err != nil {
			return false, err
		}
		return strings.Contains(text, "<available_skills>"), nil
	}
	var parts []struct {
		Type string  `json:"type"`
		Text *string `json:"text"`
	}
	if err := strictjson.DecodeOpen(content, &parts); err != nil {
		return false, err
	}
	for _, p := range parts {
		if p.Type != "text" || p.Text == nil || strings.Contains(*p.Text, "<available_skills>") {
			return true, nil
		}
	}
	return len(parts) == 0, nil
}

func (t *translator) observeEmptySkills(m message) error {
	ambiguous, err := piSkillInventoryAmbiguous(m.Content)
	if ambiguous || err != nil {
		t.availableSkills = nil
	}
	if err != nil {
		return fmt.Errorf("invalid Pi system content: %w", err)
	}
	if ambiguous {
		t.ambiguousSkills = true
		if t.skillLocations != nil {
			return errors.New("conflicting Pi skill inventories")
		}
		return nil
	}
	if len(m.Sections) == 0 {
		return nil
	}
	if t.ambiguousSkills || len(t.skillLocations) > 0 {
		return errors.New("conflicting Pi skill inventories")
	}
	t.availableSkills = []string{}
	t.skillLocations = map[string]string{}
	return nil
}

func (t *translator) observeSkillContext(m message) error {
	switch m.Role {
	case "system":
		rawSec, ok := m.Sections["skills"]
		if !ok {
			return t.observeEmptySkills(m)
		}
		t.availableSkills = nil
		var sec string
		if err := strictjson.Decode(rawSec, &sec); err != nil {
			return fmt.Errorf("invalid Pi skills section: %w", err)
		}
		if strings.TrimSpace(sec) == "" {
			return t.observeEmptySkills(m)
		}
		names, locs, err := parsePiAvailableSkills(sec)
		if err != nil {
			return err
		}
		if t.ambiguousSkills || t.skillLocations != nil && !maps.Equal(locs, t.skillLocations) {
			return errors.New("conflicting Pi skill inventories")
		}
		t.availableSkills, t.skillLocations = names, locs
	case "user":
		invoked, err := parsePiPromptInvokedSkills(m.Content)
		if err != nil {
			t.sawUserMessage = false
			return err
		}
		t.sawUserMessage = true
		for _, sk := range invoked {
			if t.matchesKnownSkill(sk.name, sk.location) && !slices.Contains(t.invokedSkills, sk.name) {
				t.invokedSkills = append(t.invokedSkills, sk.name)
			}
		}
	}
	return nil
}

func (t *translator) matchesKnownSkill(name, location string) bool {
	for _, s := range t.stagedSkills {
		if (name == s.Name || name == s.FrontmatterName) && location == filepath.Join(s.Dir, "SKILL.md") {
			return true
		}
	}
	return false
}

func parsePiAvailableSkills(section string) ([]string, map[string]string, error) {
	section = strings.TrimSpace(section)
	if strings.HasPrefix(section, "<skills>") {
		inner, ok := strings.CutSuffix(section, "</skills>")
		if !ok {
			return nil, nil, errors.New("unterminated Pi skills section")
		}
		section = strings.TrimSpace(strings.TrimPrefix(inner, "<skills>"))
	}
	const open, closeTag = "<available_skills>", "</available_skills>"
	start := strings.Index(section, open)
	if start < 0 || strings.Count(section, open) != 1 || strings.Count(section, closeTag) != 1 || !strings.HasSuffix(section, closeTag) {
		return nil, nil, errors.New("invalid Pi available_skills section")
	}
	type field struct {
		Text   string     `xml:",chardata"`
		Nested []struct{} `xml:",any"`
	}
	var inventory struct {
		Text   string     `xml:",chardata"`
		Other  []struct{} `xml:",any"`
		Skills []struct {
			Names        []field    `xml:"name"`
			Locations    []field    `xml:"location"`
			Descriptions []field    `xml:"description"`
			Text         string     `xml:",chardata"`
			Other        []struct{} `xml:",any"`
		} `xml:"skill"`
	}
	if err := xml.Unmarshal([]byte(section[start:]), &inventory); err != nil {
		return nil, nil, fmt.Errorf("invalid Pi skill inventory: %w", err)
	}
	if strings.TrimSpace(inventory.Text) != "" || len(inventory.Other) != 0 {
		return nil, nil, errors.New("unexpected content in Pi skill inventory")
	}
	names := make([]string, 0, len(inventory.Skills))
	locs := map[string]string{}
	for _, skill := range inventory.Skills {
		if len(skill.Names) != 1 || len(skill.Locations) != 1 || len(skill.Descriptions) > 1 ||
			len(skill.Names[0].Nested) != 0 || len(skill.Locations[0].Nested) != 0 ||
			(len(skill.Descriptions) == 1 && len(skill.Descriptions[0].Nested) != 0) ||
			strings.TrimSpace(skill.Text) != "" || len(skill.Other) != 0 {
			return nil, nil, errors.New("invalid Pi skill block")
		}
		name := strings.TrimSpace(skill.Names[0].Text)
		loc := strings.TrimSpace(skill.Locations[0].Text)
		if name == "" || locs[name] != "" || !filepath.IsAbs(loc) || filepath.Clean(loc) != loc {
			return nil, nil, errors.New("invalid or duplicate Pi skill name or location")
		}
		names = append(names, name)
		locs[name] = loc
	}
	return names, locs, nil
}

type piInvokedSkill struct {
	name, location string
}

func parsePiSkillExpansion(text string) (piInvokedSkill, bool) {
	rest, found := strings.CutPrefix(text, `<skill name="`)
	if !found {
		return piInvokedSkill{}, false
	}
	name, rest, found := strings.Cut(rest, `" location="`)
	if !found || strings.TrimSpace(name) == "" {
		return piInvokedSkill{}, false
	}
	location, rest, found := strings.Cut(rest, "\">\nReferences are relative to ")
	if !found || strings.TrimSpace(location) == "" {
		return piInvokedSkill{}, false
	}
	if !strings.Contains(rest, "\n</skill>") {
		return piInvokedSkill{}, false
	}
	return piInvokedSkill{name: name, location: location}, true
}

func parsePiPromptInvokedSkills(content json.RawMessage) ([]piInvokedSkill, error) {
	trimmed := strings.TrimSpace(string(content))
	if trimmed == "" || trimmed == "null" {
		return nil, errors.New("missing Pi user message content")
	}
	if strings.HasPrefix(trimmed, `"`) {
		var text string
		if err := json.Unmarshal(content, &text); err != nil {
			return nil, errors.New("invalid Pi user message content")
		}
		if sk, ok := parsePiSkillExpansion(text); ok {
			return []piInvokedSkill{sk}, nil
		}
		return nil, nil
	}
	var parts []struct {
		Type string  `json:"type"`
		Text *string `json:"text"`
	}
	if err := json.Unmarshal(content, &parts); err != nil || len(parts) == 0 {
		return nil, errors.New("invalid Pi user message content")
	}
	var out []piInvokedSkill
	for _, p := range parts {
		if p.Type != "text" || p.Text == nil {
			return nil, errors.New("invalid Pi user message part")
		}
		if sk, ok := parsePiSkillExpansion(*p.Text); ok {
			out = append(out, sk)
		}
	}
	return out, nil
}

func (t *translator) settings(last message, model string) {
	settings := map[string]any{"type": "settings"}
	missing := []string{"tools", "permissionMode"}
	if t.availableSkills != nil {
		settings["skills"] = t.availableSkills
	} else {
		missing = append(missing, "skills")
	}
	if t.sawUserMessage && (len(t.stagedSkills) > 0 || t.availableSkills != nil && len(t.availableSkills) == 0) {
		invoked := t.invokedSkills
		if invoked == nil {
			invoked = []string{}
		}
		settings["invokedSkills"] = invoked
	} else {
		missing = append(missing, "invokedSkills")
	}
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

func (t *translator) usage(u *messageUsage) error {
	if u == nil {
		u = &messageUsage{}
	}
	in, err := usage.InputTokens(u.Input, u.CacheRead, u.CacheWrite)
	if err != nil {
		return err
	}
	event := usage.Event{InputTokens: in, OutputTokens: u.Output, Cost: u.Cost.Total}
	if u.Cost.Total != nil {
		estimated := !u.Cost.TotalFromProvider
		event.Estimated = &estimated
	}
	t.emit(event.Encode())
	return t.writeErr
}
