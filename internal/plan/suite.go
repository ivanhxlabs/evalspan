package plan

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ivanhxlabs/evalspan/internal/check"
	"github.com/ivanhxlabs/evalspan/internal/fileio"
	"github.com/ivanhxlabs/evalspan/internal/strictjson"
)

const suiteVersion = 1

type nativeSuite struct {
	Version *int          `json:"version"`
	Cases   *[]nativeCase `json:"evals"`
}

type nativeCase struct {
	ID              *int64             `json:"id"`
	Prompt          *string            `json:"prompt"`
	Checks          *[]rawCheck        `json:"checks"`
	Runs            *int               `json:"runs"`
	Name            *string            `json:"name"`
	Description     *string            `json:"description"`
	ExpectedOutcome *string            `json:"expected_outcome"`
	Tags            *[]string          `json:"tags"`
	Files           *[]string          `json:"files"`
	Setup           *string            `json:"setup"`
	SkillName       json.RawMessage    `json:"skill_name" built:"no"`
	AppendSystem    json.RawMessage    `json:"append_system_prompt" built:"no"`
	AllowedTools    json.RawMessage    `json:"allowed_tools" built:"no"`
	DisallowedTools json.RawMessage    `json:"disallowed_tools" built:"no"`
	Env             *map[string]string `json:"env"`
	AddDirs         json.RawMessage    `json:"add_dirs" built:"no"`
	MaxTurns        json.RawMessage    `json:"max_turns" built:"no"`
	TimeoutSeconds  json.RawMessage    `json:"timeout_seconds" built:"no"`
	History         json.RawMessage    `json:"history" built:"no"`
}

type rawCheck struct {
	Name       *string         `json:"name"`
	Type       *string         `json:"type"`
	Category   *string         `json:"category"`
	Pattern    *string         `json:"pattern" only:"regex"`
	Flags      *string         `json:"flags" only:"regex"`
	Match      *string         `json:"match" only:"regex"`
	Target     json.RawMessage `json:"target" only:"regex"`
	Weight     *float64        `json:"weight"`
	Arm        *string         `json:"arm"`
	Actor      json.RawMessage `json:"actor" built:"no"`
	Result     *string         `json:"result" only:"tool_used"`
	Tool       *string         `json:"tool" only:"tool_used"`
	InputMatch *string         `json:"input_match" only:"tool_used"`
	Min        *int            `json:"min" only:"tool_used"`
	Max        *int            `json:"max" only:"tool_used"`
	Before     json.RawMessage `json:"before" only:"tool_order"`
	After      json.RawMessage `json:"after" only:"tool_order"`
	Path       *string         `json:"path" only:"file_exists"`
	Exists     *bool           `json:"exists" only:"file_exists"`
	Criteria   json.RawMessage `json:"criteria" only:"llm"`
	Focus      json.RawMessage `json:"focus" only:"llm"`
}

var checkTypes = []string{"regex", "tool_used", "tool_order", "file_exists", "llm"}

type CaseBlocker struct {
	Field  string `json:"field"`
	Reason string `json:"reason"`
}

type Case struct {
	Suite              string            `json:"suite"`
	ID                 int64             `json:"id"`
	Key                string            `json:"key,omitempty"`
	Name               string            `json:"name,omitempty"`
	Description        string            `json:"description,omitempty"`
	ExpectedOutcome    string            `json:"expectedOutcome,omitempty"`
	Tags               []string          `json:"tags,omitempty"`
	Prompt             string            `json:"prompt"`
	PinnedModel        string            `json:"pinnedModel,omitempty"`
	Runs               int               `json:"runs"`
	RunsSet            bool              `json:"-"`
	MaxTurns           *int              `json:"maxTurns,omitempty"`
	MaxTurnsSet        bool              `json:"-"`
	TimeoutSeconds     *int              `json:"timeoutSeconds,omitempty"`
	TimeoutSet         bool              `json:"-"`
	Plugins            []string          `json:"plugins,omitempty"`
	AllowedTools       *[]string         `json:"allowedTools,omitempty"`
	DisallowedTools    []string          `json:"disallowedTools,omitempty"`
	AppendSystemPrompt string            `json:"appendSystemPrompt,omitempty"`
	AddDirs            []string          `json:"addDirs,omitempty"`
	HistoryFile        string            `json:"historyFile,omitempty"`
	Blockers           []CaseBlocker     `json:"-"`
	Inputs             []Input           `json:"inputs"`
	Setup              *Setup            `json:"setup"`
	Env                map[string]string `json:"-"`
	EnvNames           []string          `json:"env"`
	Checks             []check.Check     `json:"checks"`
}

const SetupLimit = 120 * time.Second

type Setup struct {
	Entry string `json:"entry"`
	Root  string `json:"root"`
	Path  string `json:"path"`
	info  os.FileInfo
}

func openSource(dir, entry, previewed string) (*os.Root, string, error) {
	path, err := within(dir, entry)
	if err != nil {
		return nil, "", err
	}
	if path != previewed {
		return nil, "", fmt.Errorf("%q now resolves to %s, not %s as previewed", entry, path, previewed)
	}
	base, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, "", err
	}
	rel, err := filepath.Rel(base, path)
	if err != nil {
		return nil, "", err
	}
	root, err := os.OpenRoot(base)
	return root, rel, err
}

func (s Setup) Open() (*os.File, error) {
	root, rel, err := openSource(s.Root, s.Entry, s.Path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	file, err := fileio.OpenRegular(root, rel)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err == nil && !unchanged(s.info, info) {
		err = fmt.Errorf("%q changed after preview", s.Entry)
	}
	if err != nil {
		return nil, errors.Join(err, file.Close())
	}
	return file, nil
}

func unchanged(before, now os.FileInfo) bool {
	return before != nil && os.SameFile(before, now) && before.Mode() == now.Mode() &&
		(before.IsDir() || before.Size() == now.Size() && before.ModTime().Equal(now.ModTime()))
}

var envName = regexp.MustCompile(`^EVAL_[A-Z0-9_]*$`)

func (c Case) Ref() string {
	if c.Key != "" {
		return c.Suite + ":" + c.Key
	}
	return c.Suite + ":" + strconv.FormatInt(c.ID, 10)
}

func readSuite(alias, where, dir string, data []byte) ([]Case, error) {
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
	if s.Cases == nil || len(*s.Cases) == 0 {
		return fail(`"evals" must list at least one case`)
	}
	var cases []Case
	seen := map[int64]bool{}
	for i, nc := range *s.Cases {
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
		runsSet := false
		if nc.Runs != nil {
			if *nc.Runs < 1 {
				return fail(`%s: "runs" must be at least 1`, at)
			}
			runs = *nc.Runs
			runsSet = true
		}
		if nc.Checks == nil || len(*nc.Checks) == 0 {
			return fail(`%s needs at least one entry in "checks"`, at)
		}
		c := Case{Suite: alias, ID: *nc.ID, Prompt: *nc.Prompt, Runs: runs, RunsSet: runsSet, Inputs: []Input{}}
		if nc.Name != nil {
			c.Name = *nc.Name
		}
		if nc.Files != nil {
			for _, entry := range *nc.Files {
				in, err := readInput(dir, entry)
				if err != nil {
					return fail("%s: input %v", at, err)
				}
				c.Inputs = append(c.Inputs, in)
			}
			if err := checkInputs(c); err != nil {
				return fail("%v", err)
			}
		}
		if nc.Setup != nil {
			script, err := within(dir, *nc.Setup)
			if err != nil {
				return fail("%s: setup script %v", at, err)
			}
			info, err := os.Lstat(script)
			if err != nil {
				return fail("%s: setup script %v", at, err)
			}
			if !info.Mode().IsRegular() {
				return fail("%s: setup script %q isn't a file", at, *nc.Setup)
			}
			c.Setup = &Setup{Entry: *nc.Setup, Root: dir, Path: script, info: info}
		}
		if nc.Env != nil {
			for name, value := range *nc.Env {
				if !envName.MatchString(name) {
					return fail(`%s: "env" can only name EVAL_ variables in capitals, digits and underscores, not %q`, at, name)
				}
				if strings.ContainsRune(value, 0) {
					return fail(`%s: "env" variable %q contains a NUL byte`, at, name)
				}
			}
			c.Env = *nc.Env
			c.EnvNames = slices.Sorted(maps.Keys(c.Env))
		}
		names := map[string]bool{}
		for j, rc := range *nc.Checks {
			chk, err := readCheck(rc, fmt.Sprintf("%s, check %d", at, j+1), true)
			if err != nil {
				var e *Error
				if errors.As(err, &e) {
					e.Message = where + ": " + e.Message
					return nil, e
				}
				return fail("%v", err)
			}
			if names[chk.Info().Name] {
				return fail("%s has two checks named %q", at, chk.Info().Name)
			}
			names[chk.Info().Name] = true
			c.Checks = append(c.Checks, chk)
		}
		cases = append(cases, c)
	}
	return cases, nil
}

func readCheck(rc rawCheck, at string, allowResult bool) (check.Check, error) {
	fail := func(format string, args ...any) (check.Check, error) {
		return nil, &Error{Code: "case_invalid", Message: at + ": " + fmt.Sprintf(format, args...)}
	}
	notBuilt := func(field, format string, args ...any) (check.Check, error) {
		return nil, &Error{Code: "check_field_not_built", Message: at + ": " + fmt.Sprintf(format, args...), Field: field}
	}
	if rc.Name == nil || strings.TrimSpace(*rc.Name) == "" {
		return fail(`needs a nonblank "name"`)
	}
	at = fmt.Sprintf("%s (%q)", at, *rc.Name)
	if rc.Type == nil {
		return fail(`needs a "type"`)
	}
	typ := *rc.Type
	if typ == "llm" && rc.Focus != nil {
		var focusName string
		if err := strictjson.Decode(rc.Focus, &focusName); err == nil && focusName == "mock_calls" {
			return fail(`target "mock_calls" isn't supported by EvalSpan`)
		}
	}
	switch {
	case typ == "regex", typ == "file_exists", typ == "tool_used", typ == "tool_order":
	case slices.Contains(checkTypes, typ):
		return nil, &Error{Code: "check_type_not_built", Message: fmt.Sprintf("%s: check type %q isn't built in this EvalSpan yet", at, typ), Field: typ}
	default:
		return fail("unknown check type %q; the types are %s", typ, strings.Join(checkTypes, ", "))
	}
	if f := unbuilt(rc); f != "" {
		return notBuilt(f, "check field %q isn't built in this EvalSpan yet", f)
	}
	if f, owner := foreignField(rc, typ); f != "" {
		return fail("field %q belongs to %s checks, not %s", f, owner, typ)
	}
	category := "correctness"
	switch typ {
	case "tool_used":
		if rc.Tool != nil && *rc.Tool == "Skill" {
			category = "activation"
		} else {
			category = "adherence"
		}
	case "tool_order":
		category = "adherence"
	}
	if rc.Category != nil {
		if !check.ValidCategory(*rc.Category) {
			return fail("unknown category %q; the categories are %s", *rc.Category, strings.Join(check.Categories, ", "))
		}
		category = *rc.Category
	}
	weight := 1.0
	if rc.Weight != nil {
		if !check.ValidWeight(*rc.Weight) {
			return fail(`"weight" must be a finite number between %g and %g`, check.MinWeight, check.MaxWeight)
		}
		weight = *rc.Weight
	}
	arm := ""
	if rc.Arm != nil {
		if !check.ValidArm(*rc.Arm) {
			return fail("unknown arm %q; use %s", *rc.Arm, strings.Join(check.Arms, " or "))
		}
		arm = *rc.Arm
	}
	switch typ {
	case "file_exists":
		if rc.Path == nil {
			return fail(`needs a "path"`)
		}
		exists := true
		if rc.Exists != nil {
			exists = *rc.Exists
		}
		f, err := check.NewFileExists(*rc.Name, category, weight, arm, *rc.Path, exists)
		if err != nil {
			return fail("%v", err)
		}
		return f, nil
	case "tool_used":
		if rc.Tool == nil {
			return fail(`needs a "tool"`)
		}
		minCount := 1
		if rc.Min != nil {
			minCount = *rc.Min
		}
		tu, err := check.NewToolUsed(check.ToolUsedOptions{
			Name:       *rc.Name,
			Category:   category,
			Weight:     weight,
			Arm:        arm,
			Tool:       *rc.Tool,
			InputMatch: rc.InputMatch,
			Min:        minCount,
			Max:        rc.Max,
			Result:     rc.Result,
		})
		if err != nil {
			return fail("%v", err)
		}
		return tu, nil
	case "tool_order":
		if rc.Before == nil {
			return fail(`needs a "before"`)
		}
		if rc.After == nil {
			return fail(`needs an "after"`)
		}
		before, err := parseToolEndpoint(rc.Before, "before", allowResult)
		if err != nil {
			return fail("%v", err)
		}
		after, err := parseToolEndpoint(rc.After, "after", allowResult)
		if err != nil {
			return fail("%v", err)
		}
		return check.NewToolOrder(*rc.Name, category, weight, arm, before, after), nil
	}
	var target check.Target
	if rc.Target != nil {
		var name string
		var object struct {
			Source *string `json:"source"`
			Path   *string `json:"path"`
		}
		nameErr := strictjson.Decode(rc.Target, &name)
		objectErr := strictjson.Decode(rc.Target, &object)
		switch {
		case string(rc.Target) == "null":
			return fail(`"target" must be a string or an object, not null`)
		case nameErr == nil:
			if name == "mock_calls" {
				return fail(`target "mock_calls" isn't supported by EvalSpan`)
			}
			if name == "files" {
				return notBuilt("target", "target %q isn't built in this EvalSpan yet", name)
			}
			switch name {
			case "last_message":
			case "trace":
				target.Trace = true
			default:
				return fail(`unknown target %q; use "last_message", "trace" or {"source": "file", "path": PATH}`, name)
			}
		case objectErr == nil:
			if object.Source != nil && *object.Source == "mock_calls" {
				return fail(`target "mock_calls" isn't supported by EvalSpan`)
			}
			if object.Source == nil || *object.Source != "file" {
				return fail(`a target object needs "source": "file"`)
			}
			if object.Path == nil || *object.Path == "" {
				return fail(`a file target needs a nonempty "path"`)
			}
			target.File = *object.Path
		default:
			return fail("target: %v", objectErr)
		}
	}
	if rc.Pattern == nil {
		return fail(`needs a "pattern"`)
	}
	flags, match := "", "contains"
	if rc.Flags != nil {
		flags = *rc.Flags
	}
	if rc.Match != nil {
		match = *rc.Match
	}
	r, err := check.NewRegex(check.RegexOptions{Name: *rc.Name, Category: category, Weight: weight, Arm: arm, Pattern: *rc.Pattern, Flags: flags, Match: match, Target: target})
	if err != nil {
		return fail("%v", err)
	}
	return r, nil
}

func parseToolEndpoint(raw json.RawMessage, field string, allowResult bool) (check.ToolMatcher, error) {
	if string(raw) == "null" {
		return check.ToolMatcher{}, fmt.Errorf(`%q must be a tool name or an object, not null`, field)
	}
	var name string
	if err := strictjson.Decode(raw, &name); err == nil {
		m, err := check.NewToolMatcher(name, nil, nil)
		if err != nil {
			return check.ToolMatcher{}, fmt.Errorf("%s: %w", field, err)
		}
		return m, nil
	}
	if allowResult {
		var obj struct {
			Tool       *string `json:"tool"`
			InputMatch *string `json:"input_match"`
			Result     *string `json:"result"`
		}
		if err := strictjson.Decode(raw, &obj); err != nil {
			return check.ToolMatcher{}, fmt.Errorf("%s: %w", field, err)
		}
		if obj.Tool == nil {
			return check.ToolMatcher{}, fmt.Errorf(`%s needs a "tool"`, field)
		}
		m, err := check.NewToolMatcher(*obj.Tool, obj.InputMatch, obj.Result)
		if err != nil {
			return check.ToolMatcher{}, fmt.Errorf("%s: %w", field, err)
		}
		return m, nil
	}
	var obj struct {
		Tool       *string `json:"tool"`
		InputMatch *string `json:"input_match"`
	}
	if err := strictjson.Decode(raw, &obj); err != nil {
		return check.ToolMatcher{}, fmt.Errorf("%s: %w", field, err)
	}
	if obj.Tool == nil {
		return check.ToolMatcher{}, fmt.Errorf(`%s needs a "tool"`, field)
	}
	m, err := check.NewToolMatcher(*obj.Tool, obj.InputMatch, nil)
	if err != nil {
		return check.ToolMatcher{}, fmt.Errorf("%s: %w", field, err)
	}
	return m, nil
}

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

func within(dir, entry string) (string, error) {
	if err := check.CheckRelative(entry, false); err != nil {
		return "", err
	}
	full := filepath.Join(dir, filepath.FromSlash(entry))
	real, err := filepath.EvalSymlinks(full)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("%q doesn't exist", entry)
		}
		return "", fmt.Errorf("%q can't be read: %w", entry, err)
	}
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	if rel, err := filepath.Rel(realDir, real); err != nil || !filepath.IsLocal(rel) {
		return "", fmt.Errorf("%q leaves the suite's folder through a link", entry)
	}
	return real, nil
}

func overlaps(a, b string) bool {
	return a == b || strings.HasPrefix(b, a+"/") || strings.HasPrefix(a, b+"/")
}

func checkInputs(c Case) error {
	for i, a := range c.Inputs {
		for _, b := range c.Inputs[i+1:] {
			if overlaps(a.To, b.To) {
				return fmt.Errorf("case %s: inputs %q and %q collide at %q in the workspace", c.Ref(), a.Entry, b.Entry, shorter(a.To, b.To))
			}
		}
	}
	return nil
}

func shorter(a, b string) string {
	if len(a) <= len(b) {
		return a
	}
	return b
}
