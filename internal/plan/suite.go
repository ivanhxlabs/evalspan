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
	Path       *string         `json:"path" only:"file_exists"`
	Exists     *bool           `json:"exists" only:"file_exists"`
	Criteria   json.RawMessage `json:"criteria" only:"llm"`
	Focus      json.RawMessage `json:"focus" only:"llm"`
}

var checkTypes = []string{"regex", "tool_used", "tool_order", "file_exists", "llm"}

var categories = []string{"correctness", "activation", "adherence", "authorization", "efficiency"}

type Case struct {
	Suite    string            `json:"suite"`
	ID       int64             `json:"id"`
	Name     string            `json:"name,omitempty"`
	Prompt   string            `json:"prompt"`
	Runs     int               `json:"runs"`
	Inputs   []Input           `json:"inputs"`
	Setup    *Setup            `json:"setup"`
	Env      map[string]string `json:"-"`
	EnvNames []string          `json:"env"`
	Checks   []check.Check     `json:"checks"`
}

type Input struct {
	Entry string `json:"entry"`
	Root  string `json:"root"`
	From  string `json:"from"`
	To    string `json:"to"`
	Dir   bool   `json:"dir"`

	previewed map[string]os.FileInfo
	protected []os.FileInfo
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
		c := Case{Suite: alias, ID: *nc.ID, Prompt: *nc.Prompt, Runs: runs, Inputs: []Input{}}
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
			chk, err := readCheck(rc, fmt.Sprintf("%s, check %d", at, j+1))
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

func readCheck(rc rawCheck, at string) (check.Check, error) {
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
	switch {
	case typ == "regex", typ == "file_exists":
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
	if rc.Category != nil {
		if !slices.Contains(categories, *rc.Category) {
			return fail("unknown category %q; the categories are %s", *rc.Category, strings.Join(categories, ", "))
		}
		category = *rc.Category
	}
	if typ == "file_exists" {
		if rc.Path == nil {
			return fail(`needs a "path"`)
		}
		exists := true
		if rc.Exists != nil {
			exists = *rc.Exists
		}
		f, err := check.NewFileExists(*rc.Name, category, *rc.Path, exists)
		if err != nil {
			return fail("%v", err)
		}
		return f, nil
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
			if name == "trace" || name == "files" {
				return notBuilt("target", "target %q isn't built in this EvalSpan yet", name)
			}
			if name != "last_message" {
				return fail(`unknown target %q; use "last_message" or {"source": "file", "path": PATH}`, name)
			}
		case objectErr == nil:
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
	r, err := check.NewRegex(check.RegexOptions{Name: *rc.Name, Category: category, Pattern: *rc.Pattern, Flags: flags, Match: match, Target: target})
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

func readInput(dir, entry string) (Input, error) {
	real, err := within(dir, entry)
	if err != nil {
		return Input{}, err
	}
	info, err := os.Lstat(real)
	if err != nil {
		return Input{}, fmt.Errorf("%q can't be read: %w", entry, err)
	}
	in := Input{Entry: entry, Root: dir, From: real, To: entry, Dir: info.IsDir(), previewed: map[string]os.FileInfo{".": info}}
	if !in.Dir && !info.Mode().IsRegular() {
		return Input{}, fmt.Errorf("%q is neither a file nor a folder", entry)
	}
	if in.Dir {
		err := filepath.WalkDir(real, func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(real, p)
			if err != nil {
				return err
			}
			if !d.IsDir() && !d.Type().IsRegular() {
				return fmt.Errorf("%q holds %q, which is neither a file nor a folder", entry, rel)
			}
			in.previewed[rel], err = d.Info()
			return err
		})
		if err != nil {
			return Input{}, err
		}
	}
	return in, nil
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

func (in Input) Open() (*os.Root, string, error) {
	return openSource(in.Root, in.Entry, in.From)
}

func (in Input) Verify(rel string, info os.FileInfo) error {
	for _, private := range in.protected {
		if os.SameFile(info, private) {
			return fmt.Errorf("input %q holds %s, which a trial must never see", in.Entry, private.Name())
		}
	}
	if !unchanged(in.previewed[rel], info) {
		return fmt.Errorf("%q changed after preview", filepath.Join(in.Entry, rel))
	}
	return nil
}

func (in Input) EntryCount() int { return len(in.previewed) }
