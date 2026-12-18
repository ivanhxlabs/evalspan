// Package events reads the events an adapter prints for one attempt, one JSON
// object per line, strictly: an unknown event or field, or a field left out
// without being named in `missing`, is an adapter error.
package events

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/strictjson"
)

// ContractVersion is the adapter contract the events follow.
const ContractVersion = 1

// maxLine bounds one event.
const maxLine = 64 << 20

// Caller is the agent name of the agent that received the prompt.
const Caller = "caller"

type validator func(json.RawMessage) error

// schemas lists each kind's fields. Every field is required unless the
// event names it in `missing`.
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

// Trace is what EvalSpan learned from an attempt's events.
type Trace struct {
	Counts map[string]int
	// Answer is the caller's final answer, nil when none was reported.
	Answer *string
	// Model is the model the adapter reported, empty when not reported.
	Model string
	// Ended is true when an end event arrived. Without one the output was
	// cut off.
	Ended     bool
	EndStatus string
	EndReason string
	Captured  *bool // nil when the adapter listed it in missing
}

// Error is an adapter that broke the contract.
type Error struct {
	Line    int
	Message string
}

func (e *Error) Error() string {
	if e.Line == 0 {
		return e.Message
	}
	return fmt.Sprintf("event on line %d %s", e.Line, e.Message)
}

// Read reads every event. A trace is returned with the error too, holding
// what was read before it.
func Read(r io.Reader) (Trace, error) {
	t := Trace{Counts: map[string]int{}}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), maxLine)
	requests := map[string]bool{}
	// answerUnknown is set once a message may have been the caller's final
	// answer without saying so, and no later message can settle it.
	answerUnknown := false
	line := 0
	for sc.Scan() {
		line++
		fail := func(format string, args ...any) (Trace, error) {
			return t, &Error{Line: line, Message: fmt.Sprintf(format, args...)}
		}
		raw := sc.Bytes()
		if len(bytes.TrimSpace(raw)) == 0 {
			return fail("is blank")
		}
		if t.Ended {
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
		t.Counts[kind]++

		// The schema above checked the full event. Decode just the fields
		// used by the trace, keeping listed gaps distinct from zero values.
		var event struct {
			Contract                 *int
			Model, ID, Request, Text *string
			Agent, Status, Reason    string
			Final                    bool
			Captured                 *bool
		}
		if err := json.Unmarshal(raw, &event); err != nil {
			return fail("(%s) cannot decode event: %v", kind, err)
		}
		switch kind {
		case "start":
			if event.Contract != nil && *event.Contract != ContractVersion {
				return fail("(start) reports contract %d, and this EvalSpan speaks only %d", *event.Contract, ContractVersion)
			}
		case "settings":
			if event.Model != nil {
				m := *event.Model
				if m == "" {
					return fail("(settings) reports an empty model")
				}
				if t.Model != "" && t.Model != m {
					previous := t.Model
					t.Model = "" // Neither report is authoritative.
					return fail("(settings) reports conflicting models %q and %q", previous, m)
				}
				t.Model = m
			}
		case "request":
			if event.ID != nil {
				id := *event.ID
				if requests[id] {
					return fail("(request) repeats request id %q", id)
				}
				requests[id] = true
			}
		case "result", "refusal":
			if event.Request != nil && !requests[*event.Request] {
				return fail("(%s) answers request %q, which no earlier request event has", kind, *event.Request)
			}
		case "message":
			mayBeCaller := missing["agent"] || event.Agent == Caller
			mayBeFinal := missing["final"] || event.Final
			if mayBeCaller && mayBeFinal && (missing["agent"] || missing["final"] || missing["text"]) {
				answerUnknown = true
				t.Answer = nil
			}
			if !answerUnknown && event.Final && event.Agent == Caller && event.Text != nil {
				if t.Answer != nil && *t.Answer != *event.Text {
					t.Answer = nil
					return fail("(message) reports conflicting final answers from the caller")
				}
				t.Answer = event.Text
			}
		case "end":
			t.Ended = true
			t.EndStatus = event.Status
			t.EndReason = event.Reason
			t.Captured = event.Captured
		}
	}
	if err := sc.Err(); err != nil {
		if errors.Is(err, bufio.ErrTooLong) {
			return t, &Error{Line: line + 1, Message: fmt.Sprintf("is longer than %d bytes", maxLine)}
		}
		return t, &Error{Message: fmt.Sprintf("events couldn't be read: %v", err)}
	}
	return t, nil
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

// object accepts a JSON object. Its keys are checked for duplicates at
// every depth.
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
		Tool  *string         `json:"tool"`
		Input json.RawMessage `json:"input"`
	}
	if err := strictjson.Decode(v, &eq); err != nil {
		return err
	}
	if eq.Tool == nil || eq.Input == nil {
		return errors.New(`must have "tool" and "input"`)
	}
	return object(eq.Input)
}
