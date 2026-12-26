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

type pluginYAMLGrader struct {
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

type pluginMDGrader struct {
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

func readPluginEvalsSuite(alias, relFile, suitePath string) ([]Case, []SuiteSource, []os.FileInfo, error) {
	info, err := os.Stat(suitePath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil, nil, &Error{Code: "case_unreadable", Message: fmt.Sprintf("can't read suite %q at %s: no such file", alias, relFile)}
		}
		return nil, nil, nil, &Error{Code: "case_unreadable", Message: fmt.Sprintf("can't read suite %q at %s: %v", alias, relFile, err)}
	}
	if !info.IsDir() {
		if !info.Mode().IsRegular() {
			return nil, nil, nil, &Error{Code: "case_unreadable", Message: fmt.Sprintf("can't read suite %q at %s: not a regular file or folder", alias, relFile)}
		}
		base := filepath.Base(suitePath)
		if base != "case.yaml" && base != "prompt.md" {
			return nil, nil, nil, &Error{Code: "case_invalid", Message: fmt.Sprintf("suite %q (%s): a plugin-evals suite must point to case.yaml, prompt.md, or a folder of cases", alias, relFile)}
		}
		caseDir := filepath.Dir(suitePath)
		if err := rejectSharedMocks(filepath.Dir(caseDir), relFile); err != nil {
			return nil, nil, nil, err
		}
		c, sources, protected, err := readPluginEvalsCase(alias, relFile, caseDir, "")
		if err != nil {
			return nil, nil, nil, err
		}
		return []Case{c}, sources, protected, nil
	}

	if err := rejectMocksDir(suitePath, relFile); err != nil {
		return nil, nil, nil, err
	}
	isCase, err := hasCaseFile(suitePath, relFile)
	if err != nil {
		return nil, nil, nil, err
	}
	if isCase {
		if err := rejectSharedMocks(filepath.Dir(suitePath), relFile); err != nil {
			return nil, nil, nil, err
		}
		c, sources, protected, err := readPluginEvalsCase(alias, relFile, suitePath, "")
		if err != nil {
			return nil, nil, nil, err
		}
		return []Case{c}, sources, protected, nil
	}

	caseDirs, err := discoverPluginEvalsCases(suitePath, relFile)
	if err != nil {
		return nil, nil, nil, err
	}
	if len(caseDirs) == 0 {
		return nil, nil, nil, &Error{Code: "case_invalid", Message: fmt.Sprintf("%s: no plugin-evals cases found", relFile)}
	}
	var cases []Case
	var allSources []SuiteSource
	var allProtected []os.FileInfo
	seen := map[string]bool{}
	for _, relDir := range caseDirs {
		dir := filepath.Join(suitePath, filepath.FromSlash(relDir))
		where := path.Join(filepath.ToSlash(relFile), relDir)
		c, sources, protected, err := readPluginEvalsCase(alias, where, dir, relDir)
		if err != nil {
			return nil, nil, nil, err
		}
		if seen[c.Key] {
			return nil, nil, nil, &Error{Code: "case_invalid", Message: fmt.Sprintf("%s: duplicate case name %q in suite %q", relFile, c.Key, alias)}
		}
		seen[c.Key] = true
		cases = append(cases, c)
		allSources = append(allSources, sources...)
		allProtected = append(allProtected, protected...)
	}
	return cases, allSources, allProtected, nil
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
	visited := map[string]bool{realRoot: true}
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
			if name == "mocks" {
				return &Error{Code: "case_invalid", Message: fmt.Sprintf("%s: mock answers in %q folder aren't supported by EvalSpan", where, childRel)}
			}
			info, err := os.Lstat(childPath)
			if err != nil {
				return &Error{Code: "case_unreadable", Message: fmt.Sprintf("%s: %v", where, err)}
			}
			realChild := childPath
			if info.Mode()&os.ModeSymlink != 0 {
				realChild, err = filepath.EvalSymlinks(childPath)
				if err != nil {
					return &Error{Code: "case_unreadable", Message: fmt.Sprintf("%s: %q can't be read: %v", where, childRel, err)}
				}
				r, err := filepath.Rel(realRoot, realChild)
				if err != nil || !filepath.IsLocal(r) {
					return &Error{Code: "case_invalid", Message: fmt.Sprintf("%s: %q leaves the suite's folder through a link", where, childRel)}
				}
				info, err = os.Stat(realChild)
				if err != nil {
					return &Error{Code: "case_unreadable", Message: fmt.Sprintf("%s: %v", where, err)}
				}
			} else {
				realChild, err = filepath.EvalSymlinks(childPath)
				if err != nil {
					return &Error{Code: "case_unreadable", Message: fmt.Sprintf("%s: %v", where, err)}
				}
			}
			if !info.IsDir() {
				continue
			}
			if visited[realChild] {
				return &Error{Code: "case_invalid", Message: fmt.Sprintf("%s: %q creates a symlink cycle", where, childRel)}
			}
			visited[realChild] = true
			isCase, err := hasCaseFile(childPath, where)
			if err != nil {
				return err
			}
			if isCase {
				dirs = append(dirs, childRel)
				continue
			}
			if err := walk(childPath, childRel); err != nil {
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

func rejectMocksDir(dir, where string) error {
	_, err := os.Lstat(filepath.Join(dir, "mocks"))
	if err == nil {
		return &Error{Code: "case_invalid", Message: fmt.Sprintf(`%s: mock answers in a "mocks" folder aren't supported by EvalSpan`, where)}
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return &Error{Code: "case_unreadable", Message: fmt.Sprintf("%s: can't inspect mocks folder: %v", where, err)}
	}
	return nil
}

func rejectSharedMocks(parentDir, where string) error {
	mocksDir := filepath.Join(parentDir, "mocks")
	info, err := os.Lstat(mocksDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return &Error{Code: "case_unreadable", Message: fmt.Sprintf("%s: can't inspect mocks folder: %v", where, err)}
	}
	if info.Mode()&os.ModeSymlink != 0 {
		info, err = os.Stat(mocksDir)
		if err != nil {
			return &Error{Code: "case_unreadable", Message: fmt.Sprintf("%s: can't inspect mocks folder: %v", where, err)}
		}
	}
	if info.IsDir() {
		return &Error{Code: "case_invalid", Message: fmt.Sprintf(`%s: mock answers in a "mocks" folder aren't supported by EvalSpan`, where)}
	}
	return nil
}

func readPluginEvalsCase(alias, where, caseDir, sourcePrefix string) (Case, []SuiteSource, []os.FileInfo, error) {
	fail := func(format string, args ...any) (Case, []SuiteSource, []os.FileInfo, error) {
		return Case{}, nil, nil, &Error{Code: "case_invalid", Message: where + ": " + fmt.Sprintf(format, args...)}
	}
	if err := rejectMocksDir(caseDir, where); err != nil {
		return Case{}, nil, nil, err
	}

	var sources []SuiteSource
	var protected []os.FileInfo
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
		return data, true, nil
	}

	yamlBytes, hasYAML, err := readCaseFile("case.yaml")
	if err != nil {
		return Case{}, nil, nil, err
	}
	mdBytes, hasMD, err := readCaseFile("prompt.md")
	if err != nil {
		return Case{}, nil, nil, err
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
		if *yc.SchemaVersion != pluginEvalsSchemaVersion {
			return fail("case.yaml: schema_version %q isn't supported; use %q", *yc.SchemaVersion, pluginEvalsSchemaVersion)
		}
		if yc.Name == nil || !validCaseName(*yc.Name) {
			return fail(`case.yaml: needs a nonblank "name"`)
		}
		if yc.Runs != nil && *yc.Runs < 1 {
			return fail(`case.yaml: "runs" must be at least 1`)
		}
		if err := checkNonBlankList(yc.Tags, "tags"); err != nil {
			return fail("case.yaml: %v", err)
		}
		if err := checkNonBlankList(yc.Plugins, "plugins"); err != nil {
			return fail("case.yaml: %v", err)
		}
		if yc.Execution != nil {
			if err := validatePluginExecution(yc.Execution); err != nil {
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
		if fm.SchemaVersion != nil && *fm.SchemaVersion != pluginEvalsSchemaVersion {
			return fail("prompt.md: schema_version %q isn't supported; use %q", *fm.SchemaVersion, pluginEvalsSchemaVersion)
		}
		if fm.Name != nil && !validCaseName(*fm.Name) {
			return fail(`prompt.md: "name" must be nonblank`)
		}
		if fm.Runs != nil && *fm.Runs < 1 {
			return fail(`prompt.md: "runs" must be at least 1`)
		}
		if err := checkNonBlankList(fm.Tags, "tags"); err != nil {
			return fail("prompt.md: %v", err)
		}
		if err := checkNonBlankList(fm.Plugins, "plugins"); err != nil {
			return fail("prompt.md: %v", err)
		}
		if fm.Model != nil && strings.TrimSpace(*fm.Model) == "" {
			return fail(`prompt.md: "model" can't be blank`)
		}
		if fm.MaxTurns != nil && *fm.MaxTurns < 1 {
			return fail(`prompt.md: "max_turns" must be at least 1`)
		}
		if fm.TimeoutSeconds != nil && *fm.TimeoutSeconds < 1 {
			return fail(`prompt.md: "timeout_seconds" must be at least 1`)
		}
		if err := checkNonBlankList(fm.AllowedTools, "allowed_tools"); err != nil {
			return fail("prompt.md: %v", err)
		}
		if err := checkNonBlankList(fm.DisallowedTools, "disallowed_tools"); err != nil {
			return fail("prompt.md: %v", err)
		}
		if err := validateEnvMap(fm.Env); err != nil {
			return fail("prompt.md: %v", err)
		}
	}

	effectiveName := ""
	if hasYAML && yc.Name != nil {
		effectiveName = *yc.Name
	}
	if hasMD && fm.Name != nil {
		effectiveName = *fm.Name
	}
	if effectiveName == "" {
		effectiveName = filepath.Base(caseDir)
	}
	if !validCaseName(effectiveName) {
		return fail(`case needs a nonblank "name"`)
	}
	at := fmt.Sprintf("case %s:%s", alias, effectiveName)

	prompt := ""
	if hasYAML && yc.Execution != nil && yc.Execution.Prompt != nil {
		prompt = *yc.Execution.Prompt
	}
	if hasMD && strings.TrimSpace(mdBody) != "" {
		prompt = strings.TrimSpace(mdBody)
	}
	if strings.TrimSpace(prompt) == "" {
		return fail(`%s needs a nonblank "prompt"`, at)
	}

	description := ""
	if hasYAML && yc.Description != nil {
		description = *yc.Description
	}
	if hasMD && fm.Description != nil {
		description = *fm.Description
	}

	expectedOutcome := ""
	if hasYAML && yc.ExpectedOutcome != nil {
		expectedOutcome = *yc.ExpectedOutcome
	}
	if hasMD && fm.ExpectedOutcome != nil {
		expectedOutcome = *fm.ExpectedOutcome
	}

	var tags []string
	if hasYAML && yc.Tags != nil {
		tags = slices.Clone(*yc.Tags)
	}
	if hasMD && fm.Tags != nil {
		tags = slices.Clone(*fm.Tags)
	}

	var plugins []string
	if hasYAML && yc.Plugins != nil {
		plugins = slices.Clone(*yc.Plugins)
	}
	if hasMD && fm.Plugins != nil {
		plugins = slices.Clone(*fm.Plugins)
	}

	runs := pluginEvalsDefaultRuns
	runsSet := false
	if hasYAML && yc.Runs != nil {
		runs = *yc.Runs
		runsSet = true
	}
	if hasMD && fm.Runs != nil {
		runs = *fm.Runs
		runsSet = true
	}

	pinnedModel := ""
	if hasYAML && yc.Execution != nil && yc.Execution.Model != nil {
		pinnedModel = *yc.Execution.Model
	}
	if hasMD && fm.Model != nil {
		pinnedModel = *fm.Model
	}

	maxTurnsVal := pluginEvalsDefaultMaxTurns
	maxTurnsSet := false
	if hasYAML && yc.Execution != nil && yc.Execution.MaxTurns != nil {
		maxTurnsVal = *yc.Execution.MaxTurns
		maxTurnsSet = true
	}
	if hasMD && fm.MaxTurns != nil {
		maxTurnsVal = *fm.MaxTurns
		maxTurnsSet = true
	}

	timeoutVal := pluginEvalsDefaultTimeoutSeconds
	timeoutSet := false
	if hasYAML && yc.Execution != nil && yc.Execution.TimeoutSeconds != nil {
		timeoutVal = *yc.Execution.TimeoutSeconds
		timeoutSet = true
	}
	if hasMD && fm.TimeoutSeconds != nil {
		timeoutVal = *fm.TimeoutSeconds
		timeoutSet = true
	}

	var allowedTools *[]string
	if hasYAML && yc.Execution != nil && yc.Execution.AllowedTools != nil {
		cloned := slices.Clone(*yc.Execution.AllowedTools)
		allowedTools = &cloned
	}
	if hasMD && fm.AllowedTools != nil {
		cloned := slices.Clone(*fm.AllowedTools)
		allowedTools = &cloned
	}

	var disallowedTools []string
	if hasYAML && yc.Execution != nil && yc.Execution.DisallowedTools != nil {
		disallowedTools = appendUnique(disallowedTools, *yc.Execution.DisallowedTools)
	}
	if hasMD && fm.DisallowedTools != nil {
		disallowedTools = appendUnique(disallowedTools, *fm.DisallowedTools)
	}

	appendSystem := ""
	if hasYAML && yc.Execution != nil && yc.Execution.AppendSystemPrompt != nil {
		appendSystem = *yc.Execution.AppendSystemPrompt
	}
	if hasMD && fm.AppendSystemPrompt != nil {
		appendSystem = *fm.AppendSystemPrompt
	}

	var env map[string]string
	if hasYAML && yc.Execution != nil && yc.Execution.Env != nil {
		env = maps.Clone(*yc.Execution.Env)
	}
	if hasMD && fm.Env != nil {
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
	if hasYAML && yc.Graders != nil {
		for i, raw := range *yc.Graders {
			chk, err := readPluginYAMLGrader(raw, fmt.Sprintf("%s, grader %d", at, i+1))
			if err != nil {
				var pe *Error
				if errors.As(err, &pe) {
					pe.Message = where + ": " + pe.Message
					return Case{}, nil, nil, pe
				}
				return fail("%v", err)
			}
			if names[chk.Info().Name] {
				return fail("%s has two checks named %q", at, chk.Info().Name)
			}
			names[chk.Info().Name] = true
			checks = append(checks, chk)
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
		entries, err := os.ReadDir(resolvedGraders)
		if err != nil {
			return Case{}, nil, nil, &Error{Code: "case_unreadable", Message: fmt.Sprintf("%s: can't read graders folder: %v", where, err)}
		}
		for _, entry := range entries {
			if !strings.HasSuffix(entry.Name(), ".md") {
				continue
			}
			rel := "graders/" + entry.Name()
			data, ok, err := readCaseFile(rel)
			if err != nil {
				return Case{}, nil, nil, err
			}
			if !ok {
				continue
			}
			stem := strings.TrimSuffix(entry.Name(), ".md")
			if strings.TrimSpace(stem) == "" {
				return fail("%s: grader file %q has a blank name", at, rel)
			}
			chk, err := readPluginMDGrader(data, stem, fmt.Sprintf("%s, %s", at, rel))
			if err != nil {
				var pe *Error
				if errors.As(err, &pe) {
					pe.Message = where + ": " + pe.Message
					return Case{}, nil, nil, pe
				}
				return fail("%v", err)
			}
			if names[chk.Info().Name] {
				return fail("%s has two checks named %q", at, chk.Info().Name)
			}
			names[chk.Info().Name] = true
			checks = append(checks, chk)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return Case{}, nil, nil, &Error{Code: "case_unreadable", Message: fmt.Sprintf("%s: can't read graders folder: %v", where, err)}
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
	return c, sources, protected, nil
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

func readPluginYAMLGrader(raw json.RawMessage, at string) (check.Check, error) {
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, &Error{Code: "case_invalid", Message: at + ": grader must be an object, not null"}
	}
	if err := rejectUnsupportedPluginCheck(raw, at); err != nil {
		return nil, err
	}
	var g pluginYAMLGrader
	if err := strictjson.Decode(raw, &g); err != nil {
		return nil, &Error{Code: "case_invalid", Message: at + ": " + err.Error()}
	}
	return readCheck(rawCheck{
		Name:       g.Name,
		Type:       g.Type,
		Weight:     g.Weight,
		Arm:        g.Arm,
		Pattern:    g.Pattern,
		Flags:      g.Flags,
		Match:      g.Match,
		Target:     g.Target,
		Tool:       g.Tool,
		InputMatch: g.InputMatch,
		Min:        g.Min,
		Max:        g.Max,
		Before:     g.Before,
		After:      g.After,
		Path:       g.Path,
		Exists:     g.Exists,
		Criteria:   g.Criteria,
		Focus:      g.Focus,
	}, at, false)
}

func readPluginMDGrader(data []byte, stem, at string) (check.Check, error) {
	if !utf8.Valid(data) {
		return nil, &Error{Code: "case_invalid", Message: at + ": not valid UTF-8"}
	}
	rawFM, hasFM, _, err := splitFrontmatter(string(data))
	if err != nil {
		return nil, &Error{Code: "case_invalid", Message: at + ": " + err.Error()}
	}
	if !hasFM {
		return nil, &Error{Code: "case_invalid", Message: at + `: grader file needs YAML frontmatter with a "type"`}
	}
	rawJSON, err := strictyaml.ToJSON([]byte(rawFM), false)
	if err != nil {
		return nil, &Error{Code: "case_invalid", Message: at + ": " + err.Error()}
	}
	if err := rejectUnsupportedPluginCheck(rawJSON, at); err != nil {
		return nil, err
	}
	var g pluginMDGrader
	if err := strictjson.Decode(rawJSON, &g); err != nil {
		return nil, &Error{Code: "case_invalid", Message: at + ": " + err.Error()}
	}
	name := stem
	return readCheck(rawCheck{
		Name:       &name,
		Type:       g.Type,
		Weight:     g.Weight,
		Arm:        g.Arm,
		Pattern:    g.Pattern,
		Flags:      g.Flags,
		Match:      g.Match,
		Target:     g.Target,
		Tool:       g.Tool,
		InputMatch: g.InputMatch,
		Min:        g.Min,
		Max:        g.Max,
		Before:     g.Before,
		After:      g.After,
		Path:       g.Path,
		Exists:     g.Exists,
		Criteria:   g.Criteria,
		Focus:      g.Focus,
	}, at, false)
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

func validatePluginExecution(ex *pluginExecution) error {
	if ex.Model != nil && strings.TrimSpace(*ex.Model) == "" {
		return errors.New(`"execution.model" can't be blank`)
	}
	if ex.MaxTurns != nil && *ex.MaxTurns < 1 {
		return errors.New(`"execution.max_turns" must be at least 1`)
	}
	if ex.TimeoutSeconds != nil && *ex.TimeoutSeconds < 1 {
		return errors.New(`"execution.timeout_seconds" must be at least 1`)
	}
	if err := checkNonBlankList(ex.AllowedTools, "execution.allowed_tools"); err != nil {
		return err
	}
	if err := checkNonBlankList(ex.DisallowedTools, "execution.disallowed_tools"); err != nil {
		return err
	}
	return validateEnvMap(ex.Env)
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

func appendUnique(dst, src []string) []string {
	for _, item := range src {
		if !slices.Contains(dst, item) {
			dst = append(dst, item)
		}
	}
	return dst
}
