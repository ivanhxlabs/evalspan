package plan

import (
	"crypto/sha256"
	"encoding/hex"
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
	"time"

	"github.com/ivanhxlabs/evalspan/internal/check"
	"github.com/ivanhxlabs/evalspan/internal/events"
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
	SkillName       *string            `json:"skill_name"`
	AppendSystem    *string            `json:"append_system_prompt"`
	AllowedTools    *[]string          `json:"allowed_tools"`
	DisallowedTools *[]string          `json:"disallowed_tools"`
	Env             *map[string]string `json:"env"`
	AddDirs         *[]string          `json:"add_dirs"`
	MaxTurns        *int               `json:"max_turns"`
	TimeoutSeconds  *int               `json:"timeout_seconds"`
	History         json.RawMessage    `json:"history" built:"no"`
}

type rawCheck struct {
	Name           *string            `json:"name"`
	Type           *string            `json:"type"`
	Category       *string            `json:"category"`
	Pattern        *string            `json:"pattern" only:"regex"`
	Flags          *string            `json:"flags" only:"regex"`
	Match          *string            `json:"match" only:"regex"`
	Target         json.RawMessage    `json:"target" only:"regex"`
	Weight         *float64           `json:"weight"`
	Arm            *string            `json:"arm"`
	Actor          *string            `json:"actor"`
	Result         *string            `json:"result" only:"tool_used"`
	Tool           *string            `json:"tool" only:"tool_used"`
	InputMatch     *string            `json:"input_match" only:"tool_used"`
	Min            *int               `json:"min" only:"tool_used"`
	Max            *int               `json:"max" only:"tool_used"`
	Before         json.RawMessage    `json:"before" only:"tool_order"`
	After          json.RawMessage    `json:"after" only:"tool_order"`
	Path           *string            `json:"path" only:"file_exists"`
	Exists         *bool              `json:"exists" only:"file_exists"`
	Argv           *[]string          `json:"argv" only:"command"`
	TimeoutSeconds *int               `json:"timeout_seconds" only:"command"`
	Overlay        *[]string          `json:"overlay" only:"command"`
	Unchanged      *[]string          `json:"unchanged" only:"command"`
	Env            *map[string]string `json:"env" only:"command"`
	Criteria       json.RawMessage    `json:"criteria" only:"llm"`
	Focus          json.RawMessage    `json:"focus" only:"llm"`
}

var checkTypes = []string{"regex", "tool_used", "tool_order", "file_exists", "command", "llm"}

type CaseBlocker struct {
	Field  string `json:"field"`
	Reason string `json:"reason"`
}

type Case struct {
	Suite              string             `json:"suite"`
	ID                 int64              `json:"id"`
	Key                string             `json:"key,omitempty"`
	Name               string             `json:"name,omitempty"`
	Description        string             `json:"description,omitempty"`
	ExpectedOutcome    string             `json:"expectedOutcome,omitempty"`
	Tags               []string           `json:"tags,omitempty"`
	SkillName          string             `json:"skillName,omitempty"`
	Prompt             string             `json:"prompt"`
	PinnedModel        string             `json:"pinnedModel,omitempty"`
	Runs               int                `json:"runs"`
	RunsSet            bool               `json:"-"`
	MaxTurns           *int               `json:"maxTurns,omitempty"`
	MaxTurnsSet        bool               `json:"-"`
	TimeoutSeconds     *int               `json:"timeoutSeconds,omitempty"`
	TimeoutSet         bool               `json:"-"`
	Plugins            []string           `json:"plugins,omitempty"`
	PluginSelection    *PluginSelection   `json:"pluginSelection,omitempty"`
	PluginInfos        []Plugin           `json:"-"`
	AllowedTools       *[]string          `json:"allowedTools,omitempty"`
	DisallowedTools    []string           `json:"disallowedTools,omitempty"`
	AppendSystemPrompt string             `json:"appendSystemPrompt,omitempty"`
	AddDirs            []string           `json:"addDirs,omitempty"`
	AddDirInputs       []Input            `json:"addDirInputs,omitempty"`
	HistoryFile        string             `json:"historyFile,omitempty"`
	Blockers           []CaseBlocker      `json:"-"`
	Inputs             []Input            `json:"inputs"`
	CommandOverlays    map[string][]Input `json:"-"`
	Setup              *Setup             `json:"setup"`
	Env                map[string]string  `json:"-"`
	EnvNames           []string           `json:"env"`
	Checks             []check.Check      `json:"checks"`
}

const SetupLimit = 120 * time.Second

type Setup struct {
	Entry  string `json:"entry"`
	Root   string `json:"root"`
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`

	info      os.FileInfo
	protected []os.FileInfo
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

func (s *Setup) protect(protected []os.FileInfo) error {
	s.protected = protected
	return s.checkProtected(s.info)
}

func (s Setup) checkProtected(info os.FileInfo) error {
	return checkProtectedFile("setup script", s.Entry, info, s.protected)
}

func (s Setup) touches(private []string, files [][]privateFile) string {
	return touchesPrivate(s.Path, []os.FileInfo{s.info}, private, files)
}

func (s *Setup) fingerprint() error {
	sum, err := s.copyAndHash(io.Discard)
	if err != nil {
		return err
	}
	s.SHA256 = sum
	return nil
}

func (s Setup) CopyVerified(dst io.Writer) error {
	sum, err := s.copyAndHash(dst)
	if err != nil {
		return err
	}
	if sum != s.SHA256 {
		return fmt.Errorf("%q changed after preview", s.Entry)
	}
	return nil
}

func (s Setup) copyAndHash(dst io.Writer) (_ string, err error) {
	root, rel, err := openSource(s.Root, s.Entry, s.Path)
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	file, err := fileio.OpenRegular(root, rel)
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	info, err := file.Stat()
	if err != nil {
		return "", err
	}
	if err := s.checkProtected(info); err != nil {
		return "", err
	}
	if !unchanged(s.info, info) {
		return "", fmt.Errorf("%q changed after preview", s.Entry)
	}
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(dst, h), file); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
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

func (c Case) ConfirmedSkillFree() bool {
	return c.PluginSelection != nil && c.PluginSelection.Status == PluginSelectionConfirmedSkillFree
}

func (c Case) IsSkillFree() bool {
	return c.PluginSelection != nil && (c.PluginSelection.Status == PluginSelectionConfirmedSkillFree || c.PluginSelection.Status == PluginSelectionDeclaredNone)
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
		if err := validateCaseExecutionOptions("", nc.MaxTurns, nc.TimeoutSeconds, nc.AppendSystem); err != nil {
			return fail("%s: %v", at, err)
		}
		if nc.MaxTurns != nil {
			mt := *nc.MaxTurns
			c.MaxTurns = &mt
			c.MaxTurnsSet = true
		}
		if nc.TimeoutSeconds != nil {
			ts := *nc.TimeoutSeconds
			c.TimeoutSeconds = &ts
			c.TimeoutSet = true
		}
		if nc.AppendSystem != nil {
			c.AppendSystemPrompt = *nc.AppendSystem
		}
		if nc.AllowedTools != nil {
			if err := checkNonBlankList(nc.AllowedTools, "allowed_tools"); err != nil {
				return fail("%s: %v", at, err)
			}
			cloned := appendUnique([]string{}, *nc.AllowedTools)
			c.AllowedTools = &cloned
		}
		if nc.DisallowedTools != nil {
			if err := checkNonBlankList(nc.DisallowedTools, "disallowed_tools"); err != nil {
				return fail("%s: %v", at, err)
			}
			c.DisallowedTools = appendUnique(nil, *nc.DisallowedTools)
		}
		if nc.AddDirs != nil {
			for _, entry := range *nc.AddDirs {
				in, err := readAddDir(dir, entry)
				if err != nil {
					return fail("%s: add_dirs %v", at, err)
				}
				c.AddDirs = append(c.AddDirs, in.Entry)
				c.AddDirInputs = append(c.AddDirInputs, in)
			}
			if err := checkAddDirs(c); err != nil {
				return fail("%v", err)
			}
		}
		if nc.Name != nil {
			c.Name = *nc.Name
		}
		if nc.Description != nil {
			c.Description = *nc.Description
		}
		if nc.ExpectedOutcome != nil {
			c.ExpectedOutcome = *nc.ExpectedOutcome
		}
		if nc.Tags != nil {
			if err := checkNonBlankList(nc.Tags, "tags"); err != nil {
				return fail("%s: %v", at, err)
			}
			c.Tags = slices.Clone(*nc.Tags)
		}
		if nc.SkillName != nil {
			if !validCaseName(*nc.SkillName) {
				return fail(`%s: "skill_name" must be nonblank`, at)
			}
			c.SkillName = *nc.SkillName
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
			if err := validateEnvMap(nc.Env); err != nil {
				return fail("%s: %v", at, err)
			}
			c.Env = *nc.Env
			c.EnvNames = slices.Sorted(maps.Keys(c.Env))
		}
		names := map[string]bool{}
		for j, rc := range *nc.Checks {
			chk, overlays, err := readCheck(rc, fmt.Sprintf("%s, check %d", at, j+1), dir, true)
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
			if len(overlays) > 0 {
				if c.CommandOverlays == nil {
					c.CommandOverlays = map[string][]Input{}
				}
				c.CommandOverlays[chk.Info().Name] = overlays
			}
			c.Checks = append(c.Checks, chk)
		}
		cases = append(cases, c)
	}
	return cases, nil
}

func readCheck(rc rawCheck, at, suiteDir string, allowResult bool) (check.Check, []Input, error) {
	fail := func(format string, args ...any) (check.Check, []Input, error) {
		return nil, nil, &Error{Code: "case_invalid", Message: at + ": " + fmt.Sprintf(format, args...)}
	}
	notBuilt := func(field, format string, args ...any) (check.Check, []Input, error) {
		return nil, nil, &Error{Code: "check_field_not_built", Message: at + ": " + fmt.Sprintf(format, args...), Field: field}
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
	case typ == "regex", typ == "file_exists", typ == "tool_used", typ == "tool_order", typ == "command":
	case slices.Contains(checkTypes, typ):
		return nil, nil, &Error{Code: "check_type_not_built", Message: fmt.Sprintf("%s: check type %q isn't built in this EvalSpan yet", at, typ), Field: typ}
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
	actor := ""
	if rc.Actor != nil {
		if strings.TrimSpace(*rc.Actor) == "" {
			return fail(`"actor" must be "caller" or a defined agent's name, not blank`)
		}
		if *rc.Actor != events.Caller && !ValidName(*rc.Actor) {
			return fail(`"actor" %q must be "caller" or an agent name (letters, digits, hyphens and underscores)`, *rc.Actor)
		}
		actor = *rc.Actor
	}
	switch typ {
	case "file_exists":
		if actor != "" {
			return fail(`"actor" isn't allowed on checks that read files`)
		}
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
		return f, nil, nil
	case "command":
		if actor != "" {
			return fail(`"actor" isn't allowed on command checks`)
		}
		if rc.Argv == nil {
			return fail(`needs an "argv"`)
		}
		timeout := check.DefaultCommandTimeoutSeconds
		if rc.TimeoutSeconds != nil {
			if *rc.TimeoutSeconds < 1 || *rc.TimeoutSeconds > check.MaxCommandTimeoutSeconds {
				return fail(`"timeout_seconds" must be between 1 and %d`, check.MaxCommandTimeoutSeconds)
			}
			timeout = *rc.TimeoutSeconds
		}
		var overlays []Input
		var overlayMeta []check.CommandOverlay
		if rc.Overlay != nil {
			for _, entry := range *rc.Overlay {
				in, err := readInput(suiteDir, entry)
				if err != nil {
					return fail("overlay %v", err)
				}
				for _, prev := range overlays {
					if overlaps(prev.Entry, in.Entry) {
						return fail("overlay %q and %q overlap at %q", prev.Entry, in.Entry, shorter(prev.Entry, in.Entry))
					}
				}
				overlays = append(overlays, in)
				overlayMeta = append(overlayMeta, check.CommandOverlay{Entry: in.Entry, Path: in.From, Dir: in.Dir, OwnerExecutable: in.OwnerExecutable})
			}
		}
		var unchanged []string
		if rc.Unchanged != nil {
			unchanged = slices.Clone(*rc.Unchanged)
		}
		var env map[string]string
		var envNames []string
		if rc.Env != nil {
			if err := validateEnvMap(rc.Env); err != nil {
				return fail("%v", err)
			}
			env = maps.Clone(*rc.Env)
			envNames = slices.Sorted(maps.Keys(env))
		}
		cmd, err := check.NewCommand(check.CommandOptions{
			Name:           *rc.Name,
			Category:       category,
			Weight:         weight,
			Arm:            arm,
			Argv:           *rc.Argv,
			TimeoutSeconds: timeout,
			Overlay:        overlayMeta,
			Unchanged:      unchanged,
			Env:            env,
			EnvNames:       envNames,
		})
		if err != nil {
			return fail("%v", err)
		}
		return cmd, overlays, nil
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
			Actor:      actor,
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
		return tu, nil, nil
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
		return check.NewToolOrder(*rc.Name, category, actor, weight, arm, before, after), nil, nil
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
			switch name {
			case "last_message":
			case "files":
				target.CreatedPaths = true
			case "trace":
				target.Trace = true
			default:
				return fail(`unknown target %q; use "last_message", "trace", "files" or {"source": "file", "path": PATH}`, name)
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
	if actor != "" {
		if target.File != "" || target.CreatedPaths {
			return fail(`"actor" isn't allowed on checks that read files`)
		}
		if target.Trace {
			return fail(`"actor" isn't allowed on trace checks`)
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
	r, err := check.NewRegex(check.RegexOptions{Name: *rc.Name, Category: category, Actor: actor, Weight: weight, Arm: arm, Pattern: *rc.Pattern, Flags: flags, Match: match, Target: target})
	if err != nil {
		return fail("%v", err)
	}
	return r, nil, nil
}

func parseToolEndpoint(raw json.RawMessage, field string, allowResult bool) (check.ToolMatcher, error) {
	if string(raw) == "null" {
		return check.ToolMatcher{}, fmt.Errorf(`%q must be a tool name or an object, not null`, field)
	}
	var obj struct {
		Tool       *string `json:"tool"`
		InputMatch *string `json:"input_match"`
		Result     *string `json:"result"`
	}
	if raw[0] == '"' {
		if err := strictjson.Decode(raw, &obj.Tool); err != nil {
			return check.ToolMatcher{}, fmt.Errorf("%s: %w", field, err)
		}
	} else if err := strictjson.Decode(raw, &obj); err != nil {
		return check.ToolMatcher{}, fmt.Errorf("%s: %w", field, err)
	}
	if !allowResult && obj.Result != nil {
		return check.ToolMatcher{}, fmt.Errorf(`%s: unknown field "result" in plugin-evals endpoint`, field)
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
	return withinFolder(dir, entry, "suite")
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

func checkAddDirs(c Case) error {
	for i, a := range c.AddDirInputs {
		for _, b := range c.AddDirInputs[i+1:] {
			if overlaps(a.To, b.To) {
				return fmt.Errorf("case %s: add_dirs %q and %q overlap at %q", c.Ref(), a.Entry, b.Entry, shorter(a.To, b.To))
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
