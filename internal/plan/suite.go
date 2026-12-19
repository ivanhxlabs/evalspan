package plan

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/ivanhxlabs/evalspan/internal/check"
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
	Files           json.RawMessage    `json:"files" built:"no"`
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
	Pattern    *string         `json:"pattern"`
	Flags      *string         `json:"flags"`
	Match      *string         `json:"match"`
	Target     *string         `json:"target"`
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

var checkTypes = []string{"regex", "tool_used", "tool_order", "file_exists", "llm"}

var categories = []string{"correctness", "activation", "adherence", "authorization", "efficiency"}

type Case struct {
	Suite       string            `json:"suite"`
	ID          int64             `json:"id"`
	Name        string            `json:"name,omitempty"`
	Prompt      string            `json:"prompt"`
	Runs        int               `json:"runs"`
	Setup       string            `json:"setup"`
	SetupScript []byte            `json:"-"`
	Env         map[string]string `json:"-"`
	EnvNames    []string          `json:"env"`
	Checks      []check.Regex     `json:"checks"`
}

// Keep the checked bytes across confirmation and all repetitions. A later
// replacement of the suite's script must not change what Bash runs.
func readSetup(dir, rel string) ([]byte, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	f, err := root.OpenFile(rel, os.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	return io.ReadAll(f)
}

var envName = regexp.MustCompile(`^EVAL_[A-Z0-9_]*$`)

func (c Case) Ref() string { return c.Suite + ":" + strconv.FormatInt(c.ID, 10) }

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
		if nc.Setup != nil {
			script := *nc.Setup
			if script == "" || filepath.IsAbs(script) || slices.Contains(strings.Split(script, "/"), "..") {
				return fail(`%s: "setup" must be a path inside the suite's folder, not %q`, at, script)
			}
			resolved, err := filepath.EvalSymlinks(filepath.Join(dir, script))
			if err != nil {
				return fail(`%s: can't read the setup script %q: %v`, at, script, err)
			}
			realDir, err := filepath.EvalSymlinks(dir)
			if err != nil {
				return fail(`%s: can't resolve the suite's folder: %v`, at, err)
			}
			rel, err := filepath.Rel(realDir, resolved)
			if err != nil || !filepath.IsLocal(rel) {
				return fail(`%s: the setup script %q resolves to %s, outside the suite's folder`, at, script, resolved)
			}
			c.SetupScript, err = readSetup(realDir, rel)
			if err != nil {
				return fail(`%s: can't read the setup script %q: %v`, at, script, err)
			}
			c.Setup = resolved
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
	case slices.Contains(checkTypes, typ):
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
		if !slices.Contains(categories, *rc.Category) {
			return fail("unknown category %q; the categories are %s", *rc.Category, strings.Join(categories, ", "))
		}
		category = *rc.Category
	}
	if rc.Target != nil && *rc.Target != "last_message" {
		return check.Regex{}, &Error{Code: "check_field_not_built", Message: fmt.Sprintf("%s: only target \"last_message\" is built in this EvalSpan yet", at), Field: "target"}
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
	r, err := check.NewRegex(*rc.Name, category, *rc.Pattern, flags, match)
	if err != nil {
		return fail("%v", err)
	}
	return r, nil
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
