package plan

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ivanhxlabs/evalspan/internal/check"
	"github.com/ivanhxlabs/evalspan/internal/strictjson"
	"github.com/ivanhxlabs/evalspan/internal/strictyaml"
)

const (
	pluginEvalsSchemaVersion         = "1.1"
	pluginEvalsDefaultRuns           = 3
	pluginEvalsDefaultMaxTurns       = 10
	pluginEvalsDefaultTimeoutSeconds = 300
	MaxTimeoutSeconds                = 365 * 24 * 60 * 60
	maxArchiveFilenameBytes          = 230
)

type pluginCaseYAML struct {
	SchemaVersion   *string            `json:"schema_version"`
	Name            *string            `json:"name"`
	Description     *string            `json:"description"`
	ExpectedOutcome *string            `json:"expected_outcome"`
	Tags            *[]string          `json:"tags"`
	Plugins         *[]string          `json:"plugins"`
	Runs            *int               `json:"runs"`
	Execution       *pluginExecution   `json:"execution"`
	Context         *pluginContext     `json:"context"`
	Graders         *[]json.RawMessage `json:"graders"`
}

type pluginExecution struct {
	Prompt             *string            `json:"prompt"`
	Model              *string            `json:"model"`
	MaxTurns           *int               `json:"max_turns"`
	TimeoutSeconds     *int               `json:"timeout_seconds"`
	AllowedTools       *[]string          `json:"allowed_tools"`
	DisallowedTools    *[]string          `json:"disallowed_tools"`
	AppendSystemPrompt *string            `json:"append_system_prompt"`
	Env                *map[string]string `json:"env"`
}

type pluginContext struct {
	ScaffoldScript *string   `json:"scaffold_script"`
	AddDirs        *[]string `json:"add_dirs"`
	HistoryFile    *string   `json:"history_file"`
}

type pluginPromptFrontmatter struct {
	SchemaVersion      *string            `json:"schema_version"`
	Name               *string            `json:"name"`
	Description        *string            `json:"description"`
	ExpectedOutcome    *string            `json:"expected_outcome"`
	Tags               *[]string          `json:"tags"`
	Plugins            *[]string          `json:"plugins"`
	Runs               *int               `json:"runs"`
	Model              *string            `json:"model"`
	MaxTurns           *int               `json:"max_turns"`
	TimeoutSeconds     *int               `json:"timeout_seconds"`
	AllowedTools       *[]string          `json:"allowed_tools"`
	DisallowedTools    *[]string          `json:"disallowed_tools"`
	AppendSystemPrompt *string            `json:"append_system_prompt"`
	Env                *map[string]string `json:"env"`
}

type pluginYAMLCheck struct {
	Name       *string         `json:"name"`
	Type       *string         `json:"type"`
	Weight     *float64        `json:"weight"`
	Arm        *string         `json:"arm"`
	Pattern    *string         `json:"pattern"`
	Flags      *string         `json:"flags"`
	Match      *string         `json:"match"`
	Target     json.RawMessage `json:"target"`
	Tool       *string         `json:"tool"`
	InputMatch *string         `json:"input_match"`
	Min        *int            `json:"min"`
	Max        *int            `json:"max"`
	Before     json.RawMessage `json:"before"`
	After      json.RawMessage `json:"after"`
	Path       *string         `json:"path"`
	Exists     *bool           `json:"exists"`
	Criteria   json.RawMessage `json:"criteria"`
	Focus      json.RawMessage `json:"focus"`
}

type pluginMDCheck struct {
	Type       *string         `json:"type"`
	Weight     *float64        `json:"weight"`
	Arm        *string         `json:"arm"`
	Pattern    *string         `json:"pattern"`
	Flags      *string         `json:"flags"`
	Match      *string         `json:"match"`
	Target     json.RawMessage `json:"target"`
	Tool       *string         `json:"tool"`
	InputMatch *string         `json:"input_match"`
	Min        *int            `json:"min"`
	Max        *int            `json:"max"`
	Before     json.RawMessage `json:"before"`
	After      json.RawMessage `json:"after"`
	Path       *string         `json:"path"`
	Exists     *bool           `json:"exists"`
	Criteria   json.RawMessage `json:"criteria"`
	Focus      json.RawMessage `json:"focus"`
}

func (g pluginMDCheck) withName(name string) pluginYAMLCheck {
	return pluginYAMLCheck{
		Name: &name, Type: g.Type, Weight: g.Weight, Arm: g.Arm,
		Pattern: g.Pattern, Flags: g.Flags, Match: g.Match, Target: g.Target,
		Tool: g.Tool, InputMatch: g.InputMatch, Min: g.Min, Max: g.Max,
		Before: g.Before, After: g.After, Path: g.Path, Exists: g.Exists,
		Criteria: g.Criteria, Focus: g.Focus,
	}
}

func (g pluginYAMLCheck) toRawCheck() rawCheck {
	return rawCheck{
		Name: g.Name, Type: g.Type, Weight: g.Weight, Arm: g.Arm,
		Pattern: g.Pattern, Flags: g.Flags, Match: g.Match, Target: g.Target,
		Tool: g.Tool, InputMatch: g.InputMatch, Min: g.Min, Max: g.Max,
		Before: g.Before, After: g.After, Path: g.Path, Exists: g.Exists,
		Criteria: g.Criteria, Focus: g.Focus,
	}
}

func readPluginEvalsSuite(alias, relFile, suitePath, planDir string) ([]Case, []SuiteSource, []os.FileInfo, []string, error) {
	info, err := os.Stat(suitePath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil, nil, nil, &Error{Code: "case_unreadable", Message: fmt.Sprintf("can't read suite %q at %s: no such file", alias, relFile)}
		}
		return nil, nil, nil, nil, &Error{Code: "case_unreadable", Message: fmt.Sprintf("can't read suite %q at %s: %v", alias, relFile, err)}
	}
	if !info.IsDir() {
		if !info.Mode().IsRegular() {
			return nil, nil, nil, nil, &Error{Code: "case_unreadable", Message: fmt.Sprintf("can't read suite %q at %s: not a regular file or folder", alias, relFile)}
		}
		base := filepath.Base(suitePath)
		if base != "case.yaml" && base != "prompt.md" {
			return nil, nil, nil, nil, &Error{Code: "case_invalid", Message: fmt.Sprintf("suite %q (%s): a plugin-evals suite must point to case.yaml, prompt.md, or a folder of cases", alias, relFile)}
		}
		caseDir := filepath.Dir(suitePath)
		if err := rejectSharedMocks(caseDir, planDir, relFile); err != nil {
			return nil, nil, nil, nil, err
		}
		c, sources, protected, extraDenied, err := readPluginEvalsCase(alias, relFile, caseDir, "")
		if err != nil {
			return nil, nil, nil, nil, err
		}
		return []Case{c}, sources, protected, extraDenied, nil
	}

	if err := rejectMocksDir(suitePath, relFile); err != nil {
		return nil, nil, nil, nil, err
	}
	isCase, err := hasCaseFile(suitePath, relFile)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	if isCase {
		if err := rejectSharedMocks(suitePath, planDir, relFile); err != nil {
			return nil, nil, nil, nil, err
		}
		c, sources, protected, extraDenied, err := readPluginEvalsCase(alias, relFile, suitePath, "")
		if err != nil {
			return nil, nil, nil, nil, err
		}
		return []Case{c}, sources, protected, extraDenied, nil
	}

	caseDirs, err := discoverPluginEvalsCases(suitePath, relFile)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	if len(caseDirs) == 0 {
		return nil, nil, nil, nil, &Error{Code: "case_invalid", Message: fmt.Sprintf("%s: no plugin-evals cases found", relFile)}
	}
	var cases []Case
	var allSources []SuiteSource
	var allProtected []os.FileInfo
	seen := map[string]bool{}
	for _, relDir := range caseDirs {
		dir := filepath.Join(suitePath, filepath.FromSlash(relDir))
		where := path.Join(filepath.ToSlash(relFile), relDir)
		c, sources, protected, _, err := readPluginEvalsCase(alias, where, dir, relDir)
		if err != nil {
			return nil, nil, nil, nil, err
		}
		if seen[c.Key] {
			return nil, nil, nil, nil, &Error{Code: "case_invalid", Message: fmt.Sprintf("%s: duplicate case name %q in suite %q", relFile, c.Key, alias)}
		}
		seen[c.Key] = true
		cases = append(cases, c)
		allSources = append(allSources, sources...)
		allProtected = append(allProtected, protected...)
	}
	return cases, allSources, allProtected, nil, nil
}

func hasCaseFile(dir, where string) (bool, error) {
	for _, name := range []string{"case.yaml", "prompt.md"} {
		_, err := os.Lstat(filepath.Join(dir, name))
		if err == nil {
			return true, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return false, &Error{Code: "case_unreadable", Message: fmt.Sprintf("%s: can't inspect %s: %v", where, name, err)}
		}
	}
	return false, nil
}

func discoverPluginEvalsCases(root, where string) ([]string, error) {
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, &Error{Code: "case_unreadable", Message: fmt.Sprintf("%s: %v", where, err)}
	}
	inStack := map[string]bool{realRoot: true}
	var dirs []string
	var walk func(dir, rel string) error
	walk = func(dir, rel string) error {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return &Error{Code: "case_unreadable", Message: fmt.Sprintf("%s: %v", where, err)}
		}
		for _, entry := range entries {
			name := entry.Name()
			childRel := name
			if rel != "" {
				childRel = rel + "/" + name
			}
			childPath := filepath.Join(dir, name)
			info, err := os.Lstat(childPath)
			if err != nil {
				return &Error{Code: "case_unreadable", Message: fmt.Sprintf("%s: %v", where, err)}
			}
			realChild, err := filepath.EvalSymlinks(childPath)
			if err != nil {
				return &Error{Code: "case_unreadable", Message: fmt.Sprintf("%s: %q can't be read: %v", where, childRel, err)}
			}
			if info.Mode()&os.ModeSymlink != 0 {
				r, err := filepath.Rel(realRoot, realChild)
				if err != nil || !filepath.IsLocal(r) {
					return &Error{Code: "case_invalid", Message: fmt.Sprintf("%s: %q leaves the suite's folder through a link", where, childRel)}
				}
				info, err = os.Stat(realChild)
				if err != nil {
					return &Error{Code: "case_unreadable", Message: fmt.Sprintf("%s: %v", where, err)}
				}
			}
			if !info.IsDir() {
				continue
			}
			if name == "mocks" {
				return &Error{Code: "case_invalid", Message: fmt.Sprintf("%s: mock answers in %q folder aren't supported by EvalSpan", where, childRel)}
			}
			if len(name) > maxArchiveFilenameBytes {
				return &Error{Code: "case_invalid", Message: fmt.Sprintf("%s: folder name %q exceeds %d bytes", where, childRel, maxArchiveFilenameBytes)}
			}
			if inStack[realChild] {
				return &Error{Code: "case_invalid", Message: fmt.Sprintf("%s: %q creates a symlink cycle", where, childRel)}
			}
			inStack[realChild] = true
			isCase, err := hasCaseFile(childPath, where)
			if err != nil {
				delete(inStack, realChild)
				return err
			}
			if isCase {
				dirs = append(dirs, childRel)
				delete(inStack, realChild)
				continue
			}
			err = walk(childPath, childRel)
			delete(inStack, realChild)
			if err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(root, ""); err != nil {
		return nil, err
	}
	return dirs, nil
}

func isDirPath(p string) (bool, error) {
	info, err := os.Lstat(p)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		info, err = os.Stat(p)
		if err != nil {
			return false, err
		}
	}
	return info.IsDir(), nil
}

func rejectMocksDir(dir, where string) error {
	isDir, err := isDirPath(filepath.Join(dir, "mocks"))
	if err != nil {
		return &Error{Code: "case_unreadable", Message: fmt.Sprintf("%s: can't inspect mocks folder: %v", where, err)}
	}
	if isDir {
		return &Error{Code: "case_invalid", Message: fmt.Sprintf(`%s: mock answers in a "mocks" folder aren't supported by EvalSpan`, where)}
	}
	return nil
}

func rejectSharedMocks(caseDir, planDir, where string) error {
	realCaseDir, err := filepath.EvalSymlinks(caseDir)
	if err != nil {
		realCaseDir = filepath.Clean(caseDir)
	}
	realPlanDir, err := filepath.EvalSymlinks(planDir)
	if err != nil {
		realPlanDir = filepath.Clean(planDir)
	}
	for parent := filepath.Dir(realCaseDir); parent != filepath.Dir(parent); parent = filepath.Dir(parent) {
		if isSameOrAncestor(parent, realPlanDir) {
			break
		}
		if _, err := os.Lstat(filepath.Join(parent, ".git")); err == nil {
			break
		}
		if err := rejectMocksDir(parent, where); err != nil {
			return err
		}
	}
	return nil
}

func isSameOrAncestor(dir, target string) bool {
	rel, err := filepath.Rel(dir, target)
	return err == nil && (rel == "." || filepath.IsLocal(rel))
}

func readPluginEvalsCase(alias, where, caseDir, sourcePrefix string) (Case, []SuiteSource, []os.FileInfo, []string, error) {
	fail := func(format string, args ...any) (Case, []SuiteSource, []os.FileInfo, []string, error) {
		return Case{}, nil, nil, nil, &Error{Code: "case_invalid", Message: where + ": " + fmt.Sprintf(format, args...)}
	}
	if err := rejectMocksDir(caseDir, where); err != nil {
		return Case{}, nil, nil, nil, err
	}

	var sources []SuiteSource
	var protected []os.FileInfo
	var extraDenied []string
	addDenied := func(p string) {
		if p != "" && !slices.Contains(extraDenied, p) {
			extraDenied = append(extraDenied, p)
		}
	}
	readCaseFile := func(rel string) ([]byte, bool, error) {
		full := filepath.Join(caseDir, filepath.FromSlash(rel))
		if _, err := os.Lstat(full); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil, false, nil
			}
			return nil, false, &Error{Code: "case_unreadable", Message: fmt.Sprintf("%s: can't read %s: %v", where, rel, err)}
		}
		resolved, err := within(caseDir, rel)
		if err != nil {
			return nil, false, &Error{Code: "case_invalid", Message: fmt.Sprintf("%s: %v", where, err)}
		}
		data, info, err := readRegular(resolved)
		if err != nil {
			return nil, false, &Error{Code: "case_unreadable", Message: fmt.Sprintf("%s: can't read %s: %v", where, rel, err)}
		}
		srcPath := rel
		if sourcePrefix != "" {
			srcPath = path.Join(sourcePrefix, rel)
		}
		sources = append(sources, SuiteSource{Path: srcPath, Data: data})
		protected = append(protected, info)
		if !strings.Contains(rel, "/") {
			addDenied(resolved)
		}
		return data, true, nil
	}

	yamlBytes, hasYAML, err := readCaseFile("case.yaml")
	if err != nil {
		return Case{}, nil, nil, nil, err
	}
	mdBytes, hasMD, err := readCaseFile("prompt.md")
	if err != nil {
		return Case{}, nil, nil, nil, err
	}
	if !hasYAML && !hasMD {
		return fail("plugin-evals case needs case.yaml or prompt.md")
	}

	var yc pluginCaseYAML
	if hasYAML {
		if err := strictyaml.Decode(yamlBytes, &yc); err != nil {
			return fail("case.yaml: %v", err)
		}
		if yc.SchemaVersion == nil {
			return fail(`case.yaml: missing "schema_version"`)
		}
		if err := validateCaseMetadata(yc.SchemaVersion, yc.Name, true, yc.Runs, yc.Tags, yc.Plugins); err != nil {
			return fail("case.yaml: %v", err)
		}
		if yc.Execution != nil {
			if err := validateExecutionFields("execution.", yc.Execution.Model, yc.Execution.MaxTurns, yc.Execution.TimeoutSeconds, yc.Execution.AllowedTools, yc.Execution.DisallowedTools, yc.Execution.Env); err != nil {
				return fail("case.yaml: %v", err)
			}
		}
		if yc.Context != nil {
			if err := validatePluginContext(yc.Context); err != nil {
				return fail("case.yaml: %v", err)
			}
		}
	}

	var fm pluginPromptFrontmatter
	var mdBody string
	if hasMD {
		if !utf8.Valid(mdBytes) {
			return fail("prompt.md: not valid UTF-8")
		}
		rawFM, hasFM, body, err := splitFrontmatter(string(mdBytes))
		if err != nil {
			return fail("prompt.md: %v", err)
		}
		mdBody = body
		if hasFM {
			if err := strictyaml.DecodeOptional([]byte(rawFM), &fm); err != nil {
				return fail("prompt.md: %v", err)
			}
		}
		if err := validateCaseMetadata(fm.SchemaVersion, fm.Name, false, fm.Runs, fm.Tags, fm.Plugins); err != nil {
			return fail("prompt.md: %v", err)
		}
		if err := validateExecutionFields("", fm.Model, fm.MaxTurns, fm.TimeoutSeconds, fm.AllowedTools, fm.DisallowedTools, fm.Env); err != nil {
			return fail("prompt.md: %v", err)
		}
	}

	var ex pluginExecution
	if hasYAML && yc.Execution != nil {
		ex = *yc.Execution
	}

	effectiveName, _ := mergeString(yc.Name, fm.Name, filepath.Base(caseDir))
	if !validCaseName(effectiveName) {
		return fail(`case needs a nonblank "name"`)
	}
	at := fmt.Sprintf("case %s:%s", alias, effectiveName)

	var mdPrompt *string
	if hasMD && strings.TrimSpace(mdBody) != "" {
		trimmed := strings.TrimSpace(mdBody)
		mdPrompt = &trimmed
	}
	prompt, _ := mergeString(ex.Prompt, mdPrompt, "")
	if strings.TrimSpace(prompt) == "" {
		return fail(`%s needs a nonblank "prompt"`, at)
	}

	description, _ := mergeString(yc.Description, fm.Description, "")
	expectedOutcome, _ := mergeString(yc.ExpectedOutcome, fm.ExpectedOutcome, "")
	tags := mergeStringSlice(yc.Tags, fm.Tags)
	plugins := mergeStringSlice(yc.Plugins, fm.Plugins)
	runs, runsSet := mergeInt(yc.Runs, fm.Runs, pluginEvalsDefaultRuns)
	pinnedModel, _ := mergeString(ex.Model, fm.Model, "")
	maxTurnsVal, maxTurnsSet := mergeInt(ex.MaxTurns, fm.MaxTurns, pluginEvalsDefaultMaxTurns)
	timeoutVal, timeoutSet := mergeInt(ex.TimeoutSeconds, fm.TimeoutSeconds, pluginEvalsDefaultTimeoutSeconds)
	allowedTools := mergeOptionalSlice(ex.AllowedTools, fm.AllowedTools)
	appendSystem, _ := mergeString(ex.AppendSystemPrompt, fm.AppendSystemPrompt, "")

	var disallowedTools []string
	if ex.DisallowedTools != nil {
		disallowedTools = appendUnique(disallowedTools, *ex.DisallowedTools)
	}
	if fm.DisallowedTools != nil {
		disallowedTools = appendUnique(disallowedTools, *fm.DisallowedTools)
	}

	var env map[string]string
	if ex.Env != nil {
		env = maps.Clone(*ex.Env)
	}
	if fm.Env != nil {
		env = maps.Clone(*fm.Env)
	}

	var setup *Setup
	var addDirs []string
	historyFile := ""
	if hasYAML && yc.Context != nil {
		if yc.Context.ScaffoldScript != nil {
			entry, err := normalizePluginRelative(*yc.Context.ScaffoldScript)
			if err != nil {
				return fail("%s: scaffold_script %v", at, err)
			}
			script, err := within(caseDir, entry)
			if err != nil {
				return fail("%s: scaffold_script %v", at, err)
			}
			info, err := os.Lstat(script)
			if err != nil {
				return fail("%s: scaffold_script %v", at, err)
			}
			if !info.Mode().IsRegular() {
				return fail("%s: scaffold_script %q isn't a file", at, *yc.Context.ScaffoldScript)
			}
			setup = &Setup{Entry: entry, Root: caseDir, Path: script, info: info}
			addDenied(script)
		}
		if yc.Context.AddDirs != nil {
			addDirs = slices.Clone(*yc.Context.AddDirs)
		}
		if yc.Context.HistoryFile != nil {
			historyFile = *yc.Context.HistoryFile
		}
	}

	var checks []check.Check
	names := map[string]bool{}
	appendCheck := func(chk check.Check, err error) error {
		if err != nil {
			var pe *Error
			if errors.As(err, &pe) {
				pe.Message = where + ": " + pe.Message
				return pe
			}
			return &Error{Code: "case_invalid", Message: where + ": " + err.Error()}
		}
		if names[chk.Info().Name] {
			return &Error{Code: "case_invalid", Message: fmt.Sprintf("%s: %s has two checks named %q", where, at, chk.Info().Name)}
		}
		names[chk.Info().Name] = true
		checks = append(checks, chk)
		return nil
	}

	if hasYAML && yc.Graders != nil {
		for i, raw := range *yc.Graders {
			chk, err := readPluginYAMLCheck(raw, fmt.Sprintf("%s, check %d", at, i+1))
			if err := appendCheck(chk, err); err != nil {
				return Case{}, nil, nil, nil, err
			}
		}
	}

	gradersPath := filepath.Join(caseDir, "graders")
	if _, err := os.Lstat(gradersPath); err == nil {
		resolvedGraders, err := within(caseDir, "graders")
		if err != nil {
			return fail("%s: graders %v", at, err)
		}
		gInfo, err := os.Lstat(resolvedGraders)
		if err != nil {
			return fail("%s: graders %v", at, err)
		}
		if !gInfo.IsDir() {
			return fail(`%s: "graders" must be a folder`, at)
		}
		addDenied(resolvedGraders)
		entries, err := os.ReadDir(resolvedGraders)
		if err != nil {
			return Case{}, nil, nil, nil, &Error{Code: "case_unreadable", Message: fmt.Sprintf("%s: can't read graders folder: %v", where, err)}
		}
		for _, entry := range entries {
			if !strings.HasSuffix(entry.Name(), ".md") {
				continue
			}
			if len(entry.Name()) > maxArchiveFilenameBytes {
				return fail("%s: check file name %q exceeds %d bytes", at, entry.Name(), maxArchiveFilenameBytes)
			}
			rel := "graders/" + entry.Name()
			data, ok, err := readCaseFile(rel)
			if err != nil {
				return Case{}, nil, nil, nil, err
			}
			if !ok {
				continue
			}
			stem := strings.TrimSuffix(entry.Name(), ".md")
			if strings.TrimSpace(stem) == "" {
				return fail("%s: check file %q has a blank name", at, rel)
			}
			chk, err := readPluginMDCheck(data, stem, fmt.Sprintf("%s, %s", at, rel))
			if err := appendCheck(chk, err); err != nil {
				return Case{}, nil, nil, nil, err
			}
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return Case{}, nil, nil, nil, &Error{Code: "case_unreadable", Message: fmt.Sprintf("%s: can't read graders folder: %v", where, err)}
	}

	if len(checks) == 0 {
		return fail(`%s needs at least one check in "graders"`, at)
	}

	c := Case{
		Suite:              alias,
		Key:                effectiveName,
		Name:               effectiveName,
		Description:        description,
		ExpectedOutcome:    expectedOutcome,
		Tags:               tags,
		Prompt:             prompt,
		PinnedModel:        pinnedModel,
		Runs:               runs,
		RunsSet:            runsSet,
		MaxTurns:           &maxTurnsVal,
		MaxTurnsSet:        maxTurnsSet,
		TimeoutSeconds:     &timeoutVal,
		TimeoutSet:         timeoutSet,
		Plugins:            plugins,
		AllowedTools:       allowedTools,
		DisallowedTools:    disallowedTools,
		AppendSystemPrompt: appendSystem,
		AddDirs:            addDirs,
		HistoryFile:        historyFile,
		Inputs:             []Input{},
		Setup:              setup,
		Env:                env,
		Checks:             checks,
	}
	if env != nil {
		c.EnvNames = slices.Sorted(maps.Keys(env))
	}
	c.Blockers = collectCaseBlockers(c)
	return c, sources, protected, extraDenied, nil
}

func collectCaseBlockers(c Case) []CaseBlocker {
	var blockers []CaseBlocker
	add := func(field, reason string) {
		blockers = append(blockers, CaseBlocker{Field: field, Reason: reason})
	}
	if len(c.Plugins) > 0 {
		add("plugins", `case field "plugins" isn't applied in this EvalSpan yet`)
	}
	if c.AllowedTools != nil {
		add("allowed_tools", `case field "allowed_tools" isn't applied in this EvalSpan yet`)
	}
	if len(c.DisallowedTools) > 0 {
		add("disallowed_tools", `case field "disallowed_tools" isn't applied in this EvalSpan yet`)
	}
	if c.AppendSystemPrompt != "" {
		add("append_system_prompt", `case field "append_system_prompt" isn't applied in this EvalSpan yet`)
	}
	if len(c.AddDirs) > 0 {
		add("add_dirs", `case field "add_dirs" isn't applied in this EvalSpan yet`)
	}
	if c.HistoryFile != "" {
		add("history_file", `case field "history_file" isn't applied in this EvalSpan yet`)
	}
	return blockers
}

func readPluginYAMLCheck(raw json.RawMessage, at string) (check.Check, error) {
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, &Error{Code: "case_invalid", Message: at + ": check must be an object, not null"}
	}
	if err := rejectUnsupportedPluginCheck(raw, at); err != nil {
		return nil, err
	}
	var g pluginYAMLCheck
	if err := strictjson.Decode(raw, &g); err != nil {
		return nil, &Error{Code: "case_invalid", Message: at + ": " + err.Error()}
	}
	return readCheck(g.toRawCheck(), at, false)
}

func readPluginMDCheck(data []byte, stem, at string) (check.Check, error) {
	if !utf8.Valid(data) {
		return nil, &Error{Code: "case_invalid", Message: at + ": not valid UTF-8"}
	}
	rawFM, hasFM, _, err := splitFrontmatter(string(data))
	if err != nil {
		return nil, &Error{Code: "case_invalid", Message: at + ": " + err.Error()}
	}
	if !hasFM {
		return nil, &Error{Code: "case_invalid", Message: at + `: check file needs YAML frontmatter with a "type"`}
	}
	rawJSON, err := strictyaml.ToJSON([]byte(rawFM), false)
	if err != nil {
		return nil, &Error{Code: "case_invalid", Message: at + ": " + err.Error()}
	}
	if err := rejectUnsupportedPluginCheck(rawJSON, at); err != nil {
		return nil, err
	}
	var g pluginMDCheck
	if err := strictjson.Decode(rawJSON, &g); err != nil {
		return nil, &Error{Code: "case_invalid", Message: at + ": " + err.Error()}
	}
	return readCheck(g.withName(stem).toRawCheck(), at, false)
}

func rejectUnsupportedPluginCheck(raw json.RawMessage, at string) error {
	var peek map[string]json.RawMessage
	if err := strictjson.DecodeOpen(raw, &peek); err != nil {
		return nil
	}
	if rawType, ok := peek["type"]; ok {
		var typ string
		if err := strictjson.Decode(rawType, &typ); err == nil && typ == "baseline" {
			return &Error{Code: "case_invalid", Message: at + `: check type "baseline" isn't supported by EvalSpan`}
		}
	}
	for _, key := range []string{"target", "focus"} {
		rawTarget, ok := peek[key]
		if !ok {
			continue
		}
		if isMockCallsRef(rawTarget) {
			return &Error{Code: "case_invalid", Message: at + `: target "mock_calls" isn't supported by EvalSpan`}
		}
	}
	return nil
}

func isMockCallsRef(raw json.RawMessage) bool {
	var name string
	if err := strictjson.Decode(raw, &name); err == nil {
		return name == "mock_calls"
	}
	var obj struct {
		Source *string `json:"source"`
	}
	if err := strictjson.DecodeOpen(raw, &obj); err == nil && obj.Source != nil {
		return *obj.Source == "mock_calls"
	}
	return false
}

func splitFrontmatter(src string) (fm string, hasFM bool, body string, err error) {
	normalized := strings.ReplaceAll(src, "\r\n", "\n")
	if !strings.HasPrefix(normalized, "---\n") && normalized != "---" {
		return "", false, normalized, nil
	}
	if normalized == "---" {
		return "", false, "", errors.New("unterminated YAML frontmatter")
	}
	rest := normalized[len("---\n"):]
	lines := strings.Split(rest, "\n")
	for i, line := range lines {
		if line == "---" {
			return strings.Join(lines[:i], "\n"), true, strings.Join(lines[i+1:], "\n"), nil
		}
	}
	return "", false, "", errors.New("unterminated YAML frontmatter")
}

func validateCaseMetadata(schemaVersion, name *string, requireName bool, runs *int, tags, plugins *[]string) error {
	if schemaVersion != nil && *schemaVersion != pluginEvalsSchemaVersion {
		return fmt.Errorf("schema_version %q isn't supported; use %q", *schemaVersion, pluginEvalsSchemaVersion)
	}
	if requireName && (name == nil || !validCaseName(*name)) {
		return errors.New(`needs a nonblank "name"`)
	}
	if !requireName && name != nil && !validCaseName(*name) {
		return errors.New(`"name" must be nonblank`)
	}
	if runs != nil && *runs < 1 {
		return errors.New(`"runs" must be at least 1`)
	}
	if err := checkNonBlankList(tags, "tags"); err != nil {
		return err
	}
	return checkNonBlankList(plugins, "plugins")
}

func validateExecutionFields(prefix string, model *string, maxTurns, timeoutSeconds *int, allowedTools, disallowedTools *[]string, env *map[string]string) error {
	if model != nil && strings.TrimSpace(*model) == "" {
		return fmt.Errorf(`"%smodel" can't be blank`, prefix)
	}
	if maxTurns != nil && *maxTurns < 1 {
		return fmt.Errorf(`"%smax_turns" must be at least 1`, prefix)
	}
	if timeoutSeconds != nil && (*timeoutSeconds < 1 || *timeoutSeconds > MaxTimeoutSeconds) {
		return fmt.Errorf(`"%stimeout_seconds" must be between 1 and %d`, prefix, MaxTimeoutSeconds)
	}
	if err := checkNonBlankList(allowedTools, prefix+"allowed_tools"); err != nil {
		return err
	}
	if err := checkNonBlankList(disallowedTools, prefix+"disallowed_tools"); err != nil {
		return err
	}
	return validateEnvMap(env)
}

func validatePluginContext(ctx *pluginContext) error {
	if ctx.ScaffoldScript != nil && strings.TrimSpace(*ctx.ScaffoldScript) == "" {
		return errors.New(`"context.scaffold_script" can't be blank`)
	}
	if ctx.AddDirs != nil {
		for _, entry := range *ctx.AddDirs {
			if err := validateRelativePathField(entry, "context.add_dirs"); err != nil {
				return err
			}
		}
	}
	if ctx.HistoryFile != nil {
		if err := validateRelativePathField(*ctx.HistoryFile, "context.history_file"); err != nil {
			return err
		}
	}
	return nil
}

func validateRelativePathField(p, field string) error {
	if strings.TrimSpace(p) == "" {
		return fmt.Errorf("%q can't contain a blank path", field)
	}
	if _, err := normalizePluginRelative(p); err != nil {
		return fmt.Errorf("%q: %w", field, err)
	}
	return nil
}

func normalizePluginRelative(p string) (string, error) {
	if strings.HasPrefix(p, "./") && !strings.HasPrefix(p, ".//") {
		p = strings.TrimPrefix(p, "./")
	}
	if err := check.CheckRelative(p, false); err != nil {
		return "", err
	}
	return p, nil
}

func validateEnvMap(env *map[string]string) error {
	if env == nil {
		return nil
	}
	for name, value := range *env {
		if !envName.MatchString(name) {
			return fmt.Errorf(`"env" can only name EVAL_ variables in capitals, digits and underscores, not %q`, name)
		}
		if strings.ContainsRune(value, 0) {
			return fmt.Errorf(`"env" variable %q contains a NUL byte`, name)
		}
	}
	return nil
}

func checkNonBlankList(list *[]string, field string) error {
	if list == nil {
		return nil
	}
	for _, item := range *list {
		if strings.TrimSpace(item) == "" {
			return fmt.Errorf("%q can't contain a blank entry", field)
		}
		if strings.ContainsRune(item, 0) {
			return fmt.Errorf("%q contains a NUL character", field)
		}
	}
	return nil
}

func validCaseName(name string) bool {
	if strings.TrimSpace(name) == "" {
		return false
	}
	for _, r := range name {
		if r == 0 || unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func mergeString(base, override *string, fallback string) (string, bool) {
	if override != nil {
		return *override, true
	}
	if base != nil {
		return *base, true
	}
	return fallback, false
}

func mergeInt(base, override *int, fallback int) (int, bool) {
	if override != nil {
		return *override, true
	}
	if base != nil {
		return *base, true
	}
	return fallback, false
}

func mergeStringSlice(base, override *[]string) []string {
	if override != nil {
		return slices.Clone(*override)
	}
	if base != nil {
		return slices.Clone(*base)
	}
	return nil
}

func mergeOptionalSlice(base, override *[]string) *[]string {
	if override != nil {
		cloned := slices.Clone(*override)
		return &cloned
	}
	if base != nil {
		cloned := slices.Clone(*base)
		return &cloned
	}
	return nil
}

func appendUnique(dst, src []string) []string {
	for _, item := range src {
		if !slices.Contains(dst, item) {
			dst = append(dst, item)
		}
	}
	return dst
}
