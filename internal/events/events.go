package events

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/adapter"
	"github.com/ivanhxlabs/evalspan/internal/strictjson"
)

const MaxLineBytes = 64 << 20

const Caller = "caller"

type validator func(json.RawMessage) error

var schemas = map[string]map[string]validator{
	"start": {
		"contract": integer,
		"adapter":  nameVersion,
		"harness":  nameVersion,
	},
	"settings": {
		"model":          text,
		"effort":         text,
		"tools":          texts,
		"skills":         texts,
		"permissionMode": text,
		"invokedSkills":  texts,
	},
	"agent": {
		"id":        text,
		"name":      text,
		"createdBy": text,
	},
	"request": {
		"id":         text,
		"agent":      text,
		"tool":       text,
		"input":      object,
		"equivalent": equivalent,
	},
	"result": {
		"request": text,
		"status":  oneOf("succeeded", "failed"),
	},
	"refusal": {
		"request": text,
	},
	"message": {
		"agent": text,
		"text":  text,
		"final": boolean,
	},
	"usage": {
		"inputTokens":  integer,
		"outputTokens": integer,
		"cost":         number,
		"estimated":    boolean,
	},
	"end": {
		"status":     oneOf("completed", "failed", "stopped"),
		"reason":     text,
		"captured":   boolean,
		"blindSpots": texts,
	},
}

type Summary struct {
	Contract         int
	Adapter, Harness adapter.Version
	Counts           map[string]int
	Answer           *string
	Model            string
	Settings         *Settings
	Usage            *Usage
	Agents           []Agent
	Messages         []Message
	Requests         []Request
	Results          []Result
	Refusals         []Refusal
	BlindSpots       *[]string
	Ended            bool
	EndStatus        string
	EndReason        string
	EndDetails       json.RawMessage
	Captured         *bool
}

type Agent struct {
	Seq       int
	ID        *string
	Name      *string
	CreatedBy *string
}

type Message struct {
	Seq   int
	Agent *string
	Text  *string
	Final *bool
}

type Request struct {
	Seq             int
	ID              *string
	Agent           *string
	Tool            *string
	Input           json.RawMessage
	EquivalentTool  *string
	EquivalentInput json.RawMessage
	MissingInput    []string
}

func (r Request) HasMissingInput() bool { return len(r.MissingInput) > 0 }

type Result struct {
	Seq     int
	Request *string
	Status  *string
}

type Refusal struct {
	Seq     int
	Request *string
}

type Settings struct {
	Model          *string         `json:"model"`
	Effort         *string         `json:"effort"`
	Tools          *[]string       `json:"tools"`
	Skills         *[]string       `json:"skills"`
	PermissionMode *string         `json:"permissionMode"`
	InvokedSkills  *[]string       `json:"invokedSkills"`
	Details        json.RawMessage `json:"details,omitempty"`
}

type Usage struct {
	InputTokens  *int64   `json:"inputTokens"`
	OutputTokens *int64   `json:"outputTokens"`
	Cost         *float64 `json:"cost"`
	Estimated    *bool    `json:"estimated"`
}

func (u Usage) WithNormalizedCost() Usage {
	if u.Cost != nil && *u.Cost == 0 {
		zero := 0.0
		u.Cost = &zero
	}
	return u
}

type Error struct {
	Line    int
	Message string
	Err     error
}

func (e *Error) Unwrap() error { return e.Err }

var ErrUsageRange = errors.New("total exceeds the supported range")

func (e *Error) Error() string {
	if e.Line == 0 {
		return e.Message
	}
	return fmt.Sprintf("event on line %d %s", e.Line, e.Message)
}

func Read(r io.Reader) (Summary, error) {
	summary := Summary{Counts: map[string]int{}}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), MaxLineBytes)
	requests := map[string]bool{}
	answerUnknown := false
	line := 0
	for sc.Scan() {
		line++
		fail := func(format string, args ...any) (Summary, error) {
			return summary, &Error{Line: line, Message: fmt.Sprintf(format, args...)}
		}
		raw := sc.Bytes()
		if len(bytes.TrimSpace(raw)) == 0 {
			return fail("is blank")
		}
		if summary.Ended {
			return fail("comes after the end event")
		}
		var fields map[string]json.RawMessage
		if err := strictjson.Decode(raw, &fields); err != nil {
			return fail("isn't a valid event: %v", err)
		}
		if fields == nil {
			return fail("isn't a JSON object")
		}
		var kind string
		if err := json.Unmarshal(fields["type"], &kind); err != nil || fields["type"] == nil {
			return fail(`has no "type" string`)
		}
		schema, ok := schemas[kind]
		if !ok {
			return fail("has unknown type %q", kind)
		}
		if kind == "start" && line != 1 || kind != "start" && line == 1 {
			if kind == "start" {
				return fail("is a second start event")
			}
			return fail("is %q, and the first event must be start", kind)
		}
		missing, err := readMissing(fields["missing"], schema)
		if err != nil {
			return fail("(%s) %v", kind, err)
		}
		if d, ok := fields["details"]; ok {
			if err := object(d); err != nil {
				return fail(`(%s) field "details" %v`, kind, err)
			}
		}
		for name, value := range fields {
			if name == "type" || name == "missing" || name == "details" {
				continue
			}
			check, ok := schema[name]
			if !ok {
				return fail("(%s) has unknown field %q", kind, name)
			}
			if missing[name] {
				return fail("(%s) has field %q and also lists it as missing", kind, name)
			}
			if err := check(value); err != nil {
				return fail("(%s) field %q %v", kind, name, err)
			}
		}
		for _, name := range slices.Sorted(maps.Keys(schema)) {
			if _, ok := fields[name]; !ok && !missing[name] {
				return fail("(%s) leaves out field %q without listing it in \"missing\"", kind, name)
			}
		}
		summary.Counts[kind]++

		var event struct {
			Contract                   *int
			Adapter, Harness           adapter.Version
			Model, ID, Name, CreatedBy *string
			Request, Text, Tool        *string
			Agent                      *string
			Status, Reason             string
			Final                      bool
			Captured                   *bool
			Input                      json.RawMessage
			Equivalent                 *struct {
				Tool    *string         `json:"tool"`
				Input   json.RawMessage `json:"input"`
				Missing *[]string       `json:"missing"`
			}
			BlindSpots *[]string `json:"blindSpots"`
		}
		if err := json.Unmarshal(raw, &event); err != nil {
			return fail("(%s) cannot decode event: %v", kind, err)
		}
		switch kind {
		case "settings":
			var st Settings
			if err := json.Unmarshal(raw, &st); err != nil {
				return fail("(settings) cannot decode event: %v", err)
			}
			if summary.Settings == nil {
				summary.Settings = &st
			} else if err := summary.Settings.merge(st); err != nil {
				return fail("(settings) %v", err)
			}
		case "usage":
			var u Usage
			if err := json.Unmarshal(raw, &u); err != nil {
				return fail("(usage) cannot decode event: %v", err)
			}
			total, err := addUsage(summary.Usage, u.WithNormalizedCost())
			if err != nil {
				summary.Usage = nil
				return summary, &Error{Line: line, Message: fmt.Sprintf("(usage) %v", err), Err: err}
			}
			summary.Usage = total
		}
		switch kind {
		case "start":
			summary.Adapter, summary.Harness = event.Adapter, event.Harness
			if event.Contract != nil {
				summary.Contract = *event.Contract
			}
			if event.Contract != nil && *event.Contract != adapter.ContractVersion {
				return fail("(start) reports contract %d, and this EvalSpan speaks only %d", *event.Contract, adapter.ContractVersion)
			}
		case "settings":
			if event.Model != nil {
				m := *event.Model
				if m == "" {
					return fail("(settings) reports an empty model")
				}
				if summary.Model != "" && summary.Model != m {
					previous := summary.Model
					summary.Model = ""
					return fail("(settings) reports conflicting models %q and %q", previous, m)
				}
				summary.Model = m
			}
		case "agent":
			if event.ID != nil && *event.ID == Caller {
				summary.Answer = nil
				return fail("(agent) uses reserved id %q", Caller)
			}
			summary.Agents = append(summary.Agents, Agent{Seq: line, ID: event.ID, Name: event.Name, CreatedBy: event.CreatedBy})
		case "request":
			if event.ID != nil {
				id := *event.ID
				if requests[id] {
					return fail("(request) repeats request id %q", id)
				}
				requests[id] = true
			}
			r := Request{Seq: line, ID: event.ID, Agent: event.Agent, Tool: event.Tool, Input: event.Input}
			if event.Equivalent != nil {
				r.EquivalentTool = event.Equivalent.Tool
				r.EquivalentInput = event.Equivalent.Input
				if event.Equivalent.Missing != nil {
					for _, m := range *event.Equivalent.Missing {
						if m == "input" || strings.HasPrefix(m, "input.") {
							r.MissingInput = append(r.MissingInput, m)
						}
					}
				}
			}
			if missing["input"] && !r.HasMissingInput() {
				r.MissingInput = append(r.MissingInput, "input")
			}
			summary.Requests = append(summary.Requests, r)
		case "result":
			if event.Request != nil && !requests[*event.Request] {
				return fail("(result) answers request %q, which no earlier request event has", *event.Request)
			}
			var status *string
			if !missing["status"] {
				s := event.Status
				status = &s
			}
			summary.Results = append(summary.Results, Result{Seq: line, Request: event.Request, Status: status})
		case "refusal":
			if event.Request != nil && !requests[*event.Request] {
				return fail("(refusal) answers request %q, which no earlier request event has", *event.Request)
			}
			summary.Refusals = append(summary.Refusals, Refusal{Seq: line, Request: event.Request})
		case "message":
			var finalPtr *bool
			if !missing["final"] {
				f := event.Final
				finalPtr = &f
			}
			summary.Messages = append(summary.Messages, Message{Seq: line, Agent: event.Agent, Text: event.Text, Final: finalPtr})
			agentName := ""
			if event.Agent != nil {
				agentName = *event.Agent
			}
			mayBeCaller := missing["agent"] || agentName == Caller
			mayBeFinal := missing["final"] || event.Final
			if mayBeCaller && mayBeFinal && (missing["agent"] || missing["final"] || missing["text"]) {
				answerUnknown = true
				summary.Answer = nil
			}
			if !answerUnknown && event.Final && agentName == Caller && event.Text != nil {
				if summary.Answer != nil && *summary.Answer != *event.Text {
					summary.Answer = nil
					return fail("(message) reports conflicting final answers from the caller")
				}
				summary.Answer = event.Text
			}
		case "end":
			summary.Ended = true
			summary.EndStatus = event.Status
			summary.EndReason = event.Reason
			summary.EndDetails = fields["details"]
			summary.Captured = event.Captured
			summary.BlindSpots = event.BlindSpots
		}
	}
	if err := sc.Err(); err != nil {
		if errors.Is(err, bufio.ErrTooLong) {
			return summary, &Error{Line: line + 1, Message: fmt.Sprintf("is longer than %d bytes", MaxLineBytes)}
		}
		return summary, &Error{Message: fmt.Sprintf("events couldn't be read: %v", err)}
	}
	return summary, nil
}

func (s *Settings) merge(later Settings) error {
	if err := mergeField("effort", &s.Effort, later.Effort); err != nil {
		return err
	}
	if err := mergeField("tools", &s.Tools, later.Tools); err != nil {
		return err
	}
	if err := mergeField("skills", &s.Skills, later.Skills); err != nil {
		return err
	}
	if err := mergeField("permissionMode", &s.PermissionMode, later.PermissionMode); err != nil {
		return err
	}
	if err := mergeField("invokedSkills", &s.InvokedSkills, later.InvokedSkills); err != nil {
		return err
	}
	if s.Model == nil {
		s.Model = later.Model
	}
	if err := mergeDetails(&s.Details, later.Details); err != nil {
		return err
	}
	return nil
}

func mergeDetails(have *json.RawMessage, later json.RawMessage) error {
	if len(bytes.TrimSpace(later)) == 0 {
		return nil
	}
	if len(bytes.TrimSpace(*have)) == 0 {
		*have = slices.Clone(later)
		return nil
	}
	var baseMap, nextMap map[string]json.RawMessage
	if err := strictjson.DecodeOpen(*have, &baseMap); err != nil {
		return fmt.Errorf("invalid details: %w", err)
	}
	if err := strictjson.DecodeOpen(later, &nextMap); err != nil {
		return fmt.Errorf("invalid details: %w", err)
	}
	for k, v := range nextMap {
		if prev, exists := baseMap[k]; exists && (k == "deniedReads" || k == "contextFiles" || k == "history" || k == "historyFile") {
			var a, b any
			if err := strictjson.DecodeOpen(prev, &a); err != nil {
				return fmt.Errorf("invalid details.%s: %w", k, err)
			}
			if err := strictjson.DecodeOpen(v, &b); err != nil {
				return fmt.Errorf("invalid details.%s: %w", k, err)
			}
			ab, err := json.Marshal(a)
			if err != nil {
				return fmt.Errorf("invalid details.%s: %w", k, err)
			}
			bb, err := json.Marshal(b)
			if err != nil {
				return fmt.Errorf("invalid details.%s: %w", k, err)
			}
			if !bytes.Equal(ab, bb) {
				return fmt.Errorf("reports conflicting details.%s", k)
			}
			continue
		}
		baseMap[k] = v
	}
	merged, err := json.Marshal(baseMap)
	if err != nil {
		return fmt.Errorf("invalid details: %w", err)
	}
	*have = merged
	return nil
}

func mergeField[T any](name string, have **T, later *T) error {
	if later == nil {
		return nil
	}
	if *have == nil {
		*have = later
		return nil
	}
	a, _ := json.Marshal(*have)
	b, _ := json.Marshal(later)
	if !bytes.Equal(a, b) {
		return fmt.Errorf("reports conflicting %s %s and %s", name, a, b)
	}
	return nil
}

func addUsage(total *Usage, u Usage) (*Usage, error) {
	if total == nil {
		return &u, nil
	}
	sum := Usage{}
	var err error
	if sum.InputTokens, err = addTokens(total.InputTokens, u.InputTokens); err != nil {
		return nil, err
	}
	if sum.OutputTokens, err = addTokens(total.OutputTokens, u.OutputTokens); err != nil {
		return nil, err
	}
	if total.Cost != nil && u.Cost != nil {
		c := *total.Cost + *u.Cost
		if math.IsInf(c, 0) || math.IsNaN(c) {
			return nil, fmt.Errorf("cost %w", ErrUsageRange)
		}
		sum.Cost = &c
	}
	switch {
	case total.Estimated != nil && *total.Estimated:
		sum.Estimated = total.Estimated
	case u.Estimated != nil && *u.Estimated:
		sum.Estimated = u.Estimated
	case total.Estimated != nil && u.Estimated != nil:
		sum.Estimated = total.Estimated
	}
	return &sum, nil
}

func addTokens(a, b *int64) (*int64, error) {
	if a == nil || b == nil {
		return nil, nil
	}
	if *a > math.MaxInt64-*b {
		return nil, fmt.Errorf("token %w", ErrUsageRange)
	}
	n := *a + *b
	return &n, nil
}

func readMissing(raw json.RawMessage, schema map[string]validator) (map[string]bool, error) {
	out := map[string]bool{}
	if raw == nil {
		return out, nil
	}
	var names []string
	if err := json.Unmarshal(raw, &names); err != nil || names == nil {
		return nil, errors.New(`field "missing" must be a list of field names`)
	}
	for _, n := range names {
		if _, ok := schema[n]; !ok {
			return nil, fmt.Errorf("lists %q as missing, which isn't a field of this event", n)
		}
		if out[n] {
			return nil, fmt.Errorf("lists %q as missing twice", n)
		}
		out[n] = true
	}
	return out, nil
}

func text(v json.RawMessage) error {
	var s *string
	if json.Unmarshal(v, &s) != nil || s == nil {
		return errors.New("must be a string")
	}
	return nil
}

func texts(v json.RawMessage) error {
	var s []*string
	if json.Unmarshal(v, &s) != nil || s == nil || slices.Contains(s, nil) {
		return errors.New("must be a list of strings")
	}
	return nil
}

func boolean(v json.RawMessage) error {
	var b *bool
	if json.Unmarshal(v, &b) != nil || b == nil {
		return errors.New("must be true or false")
	}
	return nil
}

func number(v json.RawMessage) error {
	var n *float64
	if json.Unmarshal(v, &n) != nil || n == nil || *n < 0 {
		return errors.New("must be a number, zero or more")
	}
	return nil
}

func integer(v json.RawMessage) error {
	var n *int64
	if json.Unmarshal(v, &n) != nil || n == nil || *n < 0 {
		return errors.New("must be a whole number, zero or more")
	}
	return nil
}

func object(v json.RawMessage) error {
	var m map[string]any
	if err := strictjson.Decode(v, &m); err != nil {
		return fmt.Errorf("invalid object: %w", err)
	}
	if m == nil {
		return errors.New("must be an object")
	}
	return nil
}

func oneOf(values ...string) validator {
	return func(v json.RawMessage) error {
		var s string
		if json.Unmarshal(v, &s) != nil || !slices.Contains(values, s) {
			return fmt.Errorf("must be one of %s", strings.Join(values, ", "))
		}
		return nil
	}
}

func nameVersion(v json.RawMessage) error {
	var nv struct {
		Name    *string `json:"name"`
		Version *string `json:"version"`
	}
	if err := strictjson.Decode(v, &nv); err != nil {
		return err
	}
	if nv.Name == nil || nv.Version == nil {
		return errors.New(`must have "name" and "version"`)
	}
	return nil
}

func equivalent(v json.RawMessage) error {
	var eq struct {
		Tool    *string         `json:"tool"`
		Input   json.RawMessage `json:"input"`
		Missing *[]string       `json:"missing"`
	}
	if err := strictjson.Decode(v, &eq); err != nil {
		return err
	}
	missing := map[string]bool{}
	hasPartialInput := false
	if eq.Missing != nil {
		for _, name := range *eq.Missing {
			rest, isInputField := strings.CutPrefix(name, "input.")
			if name != "tool" && name != "input" && (!isInputField || rest == "") {
				return fmt.Errorf(`lists %q as missing, which isn't a valid equivalent field`, name)
			}
			if missing[name] {
				return fmt.Errorf("lists %q as missing twice", name)
			}
			missing[name] = true
			if isInputField {
				hasPartialInput = true
			}
		}
	}
	if eq.Tool != nil && missing["tool"] {
		return errors.New(`has field "tool" and also lists it as missing`)
	}
	if eq.Tool == nil && !missing["tool"] {
		return errors.New(`leaves out field "tool" without listing it in "missing"`)
	}
	if eq.Tool != nil && strings.TrimSpace(*eq.Tool) == "" {
		return errors.New(`field "tool" must be nonblank`)
	}
	if eq.Input != nil && missing["input"] {
		return errors.New(`has field "input" and also lists it as missing`)
	}
	if hasPartialInput && eq.Input == nil {
		return errors.New(`lists partial input fields as missing while "input" is absent`)
	}
	if eq.Input == nil && !missing["input"] {
		return errors.New(`leaves out field "input" without listing it in "missing"`)
	}
	if eq.Input != nil {
		return object(eq.Input)
	}
	return nil
}
