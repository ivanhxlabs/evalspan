package plan

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/check"
	"github.com/ivanhxlabs/evalspan/internal/strictjson"
)

// suiteVersion is the only native suite format.
const suiteVersion = 1

// nativeSuite is a native suite file as written.
type nativeSuite struct {
	Version *int          `json:"version"`
	Evals   *[]nativeCase `json:"evals"`
}

// nativeCase is one case as written. Fields the spec defines but this
// EvalSpan doesn't build yet are kept raw so they can be refused by name: a
// raw value present in the file is never nil, even when it is null.
type nativeCase struct {
	ID              *int64          `json:"id"`
	Prompt          *string         `json:"prompt"`
	Checks          *[]rawCheck     `json:"checks"`
	Runs            *int            `json:"runs"`
	Name            *string         `json:"name"`
	Description     *string         `json:"description"`
	ExpectedOutcome *string         `json:"expected_outcome"`
	Tags            *[]string       `json:"tags"`
	Files           json.RawMessage `json:"files" built:"no"`
	Setup           json.RawMessage `json:"setup" built:"no"`
	SkillName       json.RawMessage `json:"skill_name" built:"no"`
	AppendSystem    json.RawMessage `json:"append_system_prompt" built:"no"`
	AllowedTools    json.RawMessage `json:"allowed_tools" built:"no"`
	DisallowedTools json.RawMessage `json:"disallowed_tools" built:"no"`
	Env             json.RawMessage `json:"env" built:"no"`
	AddDirs         json.RawMessage `json:"add_dirs" built:"no"`
	MaxTurns        json.RawMessage `json:"max_turns" built:"no"`
	TimeoutSeconds  json.RawMessage `json:"timeout_seconds" built:"no"`
	History         json.RawMessage `json:"history" built:"no"`
}

// rawCheck holds every field any check type can have.
type rawCheck struct {
	Name       *string         `json:"name"`
	Type       *string         `json:"type"`
	Category   *string         `json:"category"`
	Pattern    *string         `json:"pattern"`
	Flags      *string         `json:"flags"`
	Match      *string         `json:"match"`
	Target     json.RawMessage `json:"target"`
	Weight     json.RawMessage `json:"weight" built:"no"`
	Arm        json.RawMessage `json:"arm" built:"no"`
	Actor      json.RawMessage `json:"actor" built:"no"`
	Result     json.RawMessage `json:"result" built:"no"`
	Tool       json.RawMessage `json:"tool" only:"tool_used"`
	InputMatch json.RawMessage `json:"input_match" only:"tool_used"`
	Min        json.RawMessage `json:"min" only:"tool_used"`
	Max        json.RawMessage `json:"max" only:"tool_used"`
	Before     json.RawMessage `json:"before" only:"tool_order"`
	After      json.RawMessage `json:"after" only:"tool_order"`
	Path       json.RawMessage `json:"path" only:"file_exists"`
	Exists     json.RawMessage `json:"exists" only:"file_exists"`
	Criteria   json.RawMessage `json:"criteria" only:"llm"`
	Focus      json.RawMessage `json:"focus" only:"llm"`
}

// checkTypes are the five types the spec defines. Only regex is built.
var checkTypes = []string{"regex", "tool_used", "tool_order", "file_exists", "llm"}

var categories = []string{"correctness", "activation", "adherence", "authorization", "efficiency"}

// Case is one resolved case.
type Case struct {
	Suite  string        `json:"suite"`
	ID     int64         `json:"id"`
	Name   string        `json:"name,omitempty"`
	Prompt string        `json:"prompt"`
	Runs   int           `json:"runs"`
	Checks []check.Regex `json:"checks"`
}

// Ref is the case's reference, SUITE:ID.
func (c Case) Ref() string { return c.Suite + ":" + strconv.FormatInt(c.ID, 10) }

// readSuite reads a native suite strictly. where names the file in errors.
func readSuite(alias, where string, data []byte) ([]Case, error) {
	fail := func(format string, args ...any) ([]Case, error) {
		return nil, &Error{Code: "case_invalid", Message: where + ": " + fmt.Sprintf(format, args...)}
	}
	var s nativeSuite
	if err := strictjson.Decode(data, &s); err != nil {
		return fail("%v", err)
	}
	if s.Version == nil {
		return fail(`missing "version"`)
	}
	if *s.Version != suiteVersion {
		return fail("suite version %d isn't supported; use %d", *s.Version, suiteVersion)
	}
	if s.Evals == nil || len(*s.Evals) == 0 {
		return fail(`"evals" must list at least one case`)
	}
	var cases []Case
	seen := map[int64]bool{}
	for i, nc := range *s.Evals {
		at := fmt.Sprintf("$.evals[%d]", i)
		if f := unbuilt(nc); f != "" {
			return nil, &Error{Code: "case_field_not_built", Message: fmt.Sprintf("%s: case field %q at %s isn't built in this EvalSpan yet", where, f, at), Field: f}
		}
		if nc.ID == nil {
			return fail(`missing "id" at %s`, at)
		}
		if seen[*nc.ID] {
			return fail("case id %d appears twice", *nc.ID)
		}
		seen[*nc.ID] = true
		at = fmt.Sprintf("case %s:%d", alias, *nc.ID)
		if nc.Prompt == nil || strings.TrimSpace(*nc.Prompt) == "" {
			return fail(`%s needs a nonblank "prompt"`, at)
		}
		runs := 1
		if nc.Runs != nil {
			if *nc.Runs < 1 {
				return fail(`%s: "runs" must be at least 1`, at)
			}
			runs = *nc.Runs
		}
		if nc.Checks == nil || len(*nc.Checks) == 0 {
			return fail(`%s needs at least one entry in "checks"`, at)
		}
		c := Case{Suite: alias, ID: *nc.ID, Prompt: *nc.Prompt, Runs: runs}
		if nc.Name != nil {
			c.Name = *nc.Name
		}
		names := map[string]bool{}
		for j, rc := range *nc.Checks {
			chk, err := readCheck(rc, fmt.Sprintf("%s, check %d", at, j+1))
			if err != nil {
				var e *Error
				if errors.As(err, &e) {
					e.Message = where + ": " + e.Message
					return nil, e
				}
				return fail("%v", err)
			}
			if names[chk.Name] {
				return fail("%s has two checks named %q", at, chk.Name)
			}
			names[chk.Name] = true
			c.Checks = append(c.Checks, chk)
		}
		cases = append(cases, c)
	}
	return cases, nil
}

func readCheck(rc rawCheck, at string) (check.Regex, error) {
	fail := func(format string, args ...any) (check.Regex, error) {
		return check.Regex{}, &Error{Code: "case_invalid", Message: at + ": " + fmt.Sprintf(format, args...)}
	}
	if rc.Name == nil || strings.TrimSpace(*rc.Name) == "" {
		return fail(`needs a nonblank "name"`)
	}
	at = fmt.Sprintf("%s (%q)", at, *rc.Name)
	if rc.Type == nil {
		return fail(`needs a "type"`)
	}
	typ := *rc.Type
	switch {
	case typ == "regex":
	case contains(checkTypes, typ):
		return check.Regex{}, &Error{Code: "check_type_not_built", Message: fmt.Sprintf("%s: check type %q isn't built in this EvalSpan yet", at, typ), Field: typ}
	default:
		return fail("unknown check type %q; the types are %s", typ, strings.Join(checkTypes, ", "))
	}
	if f := unbuilt(rc); f != "" {
		return check.Regex{}, &Error{Code: "check_field_not_built", Message: fmt.Sprintf("%s: check field %q isn't built in this EvalSpan yet", at, f), Field: f}
	}
	if f, owner := foreignField(rc, typ); f != "" {
		return fail("field %q belongs to %s checks, not %s", f, owner, typ)
	}
	category := "correctness"
	if rc.Category != nil {
		if !contains(categories, *rc.Category) {
			return fail("unknown category %q; the categories are %s", *rc.Category, strings.Join(categories, ", "))
		}
		category = *rc.Category
	}
	if rc.Target != nil {
		var target string
		if err := json.Unmarshal(rc.Target, &target); err != nil || target != "last_message" {
			return check.Regex{}, &Error{Code: "check_field_not_built", Message: fmt.Sprintf("%s: only target \"last_message\" is built in this EvalSpan yet", at), Field: "target"}
		}
	}
	if rc.Pattern == nil {
		return fail(`needs a "pattern"`)
	}
	flags, match := "", ""
	if rc.Flags != nil {
		flags = *rc.Flags
	}
	if rc.Match != nil {
		match = *rc.Match
	}
	r, err := check.NewRegex(*rc.Name, category, *rc.Pattern, flags, match)
	if err != nil {
		return fail("%v", err)
	}
	return r, nil
}

// unbuilt returns the JSON name of the first field present that is marked
// as not built.
func unbuilt(v any) string {
	rv := reflect.ValueOf(v)
	for i := range rv.NumField() {
		f := rv.Type().Field(i)
		if f.Tag.Get("built") == "no" && !rv.Field(i).IsNil() {
			return jsonName(f)
		}
	}
	return ""
}

// foreignField returns a present field that belongs to another check type.
func foreignField(rc rawCheck, typ string) (field, owner string) {
	rv := reflect.ValueOf(rc)
	for i := range rv.NumField() {
		f := rv.Type().Field(i)
		if only := f.Tag.Get("only"); only != "" && only != typ && !rv.Field(i).IsNil() {
			return jsonName(f), only
		}
	}
	return "", ""
}

func jsonName(f reflect.StructField) string {
	name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
	return name
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
