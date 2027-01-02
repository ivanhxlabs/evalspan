package plan

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"

	"github.com/ivanhxlabs/evalspan/internal/check"
	"github.com/ivanhxlabs/evalspan/internal/fileio"
	"github.com/ivanhxlabs/evalspan/internal/home"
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

func (r sourceReader) readPluginEvalsSuite(alias, relFile, suitePath, planDir string, sourceRoot *string, getenv func(string) string) ([]Case, []SuiteSource, []os.FileInfo, []string, error) {
	info, err := os.Stat(suitePath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil, nil, nil, &Error{Code: "case_unreadable", Message: fmt.Sprintf("can't read suite %q at %s: no such file", alias, relFile)}
		}
		return nil, nil, nil, nil, &Error{Code: "case_unreadable", Message: fmt.Sprintf("can't read suite %q at %s: %v", alias, relFile, err)}
	}
	isFileSuite := !info.IsDir()
	isCase := isFileSuite
	if isFileSuite {
		if !info.Mode().IsRegular() {
			return nil, nil, nil, nil, &Error{Code: "case_unreadable", Message: fmt.Sprintf("can't read suite %q at %s: not a regular file or folder", alias, relFile)}
		}
		base := filepath.Base(suitePath)
		if base != "case.yaml" && base != "prompt.md" {
			return nil, nil, nil, nil, &Error{Code: "case_invalid", Message: fmt.Sprintf("suite %q (%s): a plugin-evals suite must point to case.yaml, prompt.md, or a folder of cases", alias, relFile)}
		}
		suitePath = filepath.Dir(suitePath)
	} else {
		isCase, err = hasCaseFile(suitePath, relFile)
		if err != nil {
			return nil, nil, nil, nil, err
		}
	}
	boundary, realHome, err := r.resolvePluginSearchBoundary(alias, relFile, suitePath, planDir, sourceRoot, getenv)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	if err := rejectSharedMocks(suitePath, planDir, relFile); err != nil {
		return nil, nil, nil, nil, err
	}
	if isCase {
		c, sources, protected, extraDenied, err := r.readPluginEvalsCase(alias, relFile, suitePath, "", realHome, boundary)
		if err != nil {
			return nil, nil, nil, nil, err
		}
		return []Case{c}, sources, protected, extraDenied, nil
	}

	if err := rejectMocksDir(suitePath, relFile); err != nil {
		return nil, nil, nil, nil, err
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
		c, sources, protected, _, err := r.readPluginEvalsCase(alias, where, dir, relDir, realHome, boundary)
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

func (r sourceReader) resolvePluginSearchBoundary(alias, relFile, suiteDir, planDir string, sourceRoot *string, getenv func(string) string) (PluginSearchBoundary, string, error) {
	realSuiteDir, err := home.RealPath(suiteDir)
	if err != nil {
		return PluginSearchBoundary{}, "", &Error{Code: "case_unreadable", Message: fmt.Sprintf("suite %q (%s): can't resolve suite folder: %v", alias, relFile, err)}
	}
	var realHome string
	if h := getenv("HOME"); h != "" && filepath.IsAbs(h) {
		realHome, err = home.RealPath(h)
		if err != nil {
			return PluginSearchBoundary{}, "", &Error{Code: "plan_invalid", Message: fmt.Sprintf("suite %q: can't resolve HOME: %v", alias, err)}
		}
	}
	if sourceRoot != nil {
		fail := func(format string, args ...any) (PluginSearchBoundary, string, error) {
			return PluginSearchBoundary{}, "", &Error{Code: "plan_invalid", Message: fmt.Sprintf("suite %q: sourceRoot: ", alias) + fmt.Sprintf(format, args...)}
		}
		if strings.TrimSpace(*sourceRoot) == "" {
			return fail("can't be blank")
		}
		if strings.ContainsRune(*sourceRoot, 0) {
			return fail("contains a NUL character")
		}
		if filepath.IsAbs(*sourceRoot) {
			return fail("%q must be relative to the plan", *sourceRoot)
		}
		realRoot, err := home.RealPath(planDir + "/" + *sourceRoot)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return fail("%q doesn't exist", *sourceRoot)
			}
			return fail("%q can't be resolved: %v", *sourceRoot, err)
		}
		info, err := os.Lstat(realRoot)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return fail("%q doesn't exist", *sourceRoot)
			}
			return fail("%q can't be inspected: %v", *sourceRoot, err)
		}
		if !info.IsDir() {
			return fail("%q must be a folder", *sourceRoot)
		}
		if realRoot == "/" || (realHome != "" && isSameOrAncestor(realRoot, realHome)) {
			return fail("%q resolves to your home folder or an ancestor of it", *sourceRoot)
		}
		evalPaths, err := evalspanBoundaryPaths(realHome, getenv)
		if err != nil {
			return fail("can't check EvalSpan's folder: %v", err)
		}
		for _, evPath := range evalPaths {
			if isSameOrAncestor(evPath, realRoot) || isSameOrAncestor(realRoot, evPath) {
				return fail("%q overlaps EvalSpan's folder %s", *sourceRoot, evPath)
			}
		}
		if !isSameOrAncestor(realRoot, realSuiteDir) {
			return fail("%q does not enclose suite %q", *sourceRoot, relFile)
		}
		return PluginSearchBoundary{Kind: PluginBoundarySourceRoot, Path: realRoot}, realHome, nil
	}

	anchorDir, err := firstNonSymlinkAnchor(planDir, suiteDir)
	if err != nil {
		return PluginSearchBoundary{}, "", &Error{Code: "case_unreadable", Message: fmt.Sprintf("suite %q (%s): can't inspect suite path: %v", alias, relFile, err)}
	}
	if repoRoot, found, err := r.findEnclosingGitRoot(anchorDir, realHome); err != nil {
		return PluginSearchBoundary{}, "", &Error{Code: "case_unreadable", Message: fmt.Sprintf("suite %q (%s): can't inspect repository boundary: %v", alias, relFile, err)}
	} else if found {
		return PluginSearchBoundary{Kind: PluginBoundaryRepository, Path: repoRoot}, realHome, nil
	}
	return PluginSearchBoundary{Kind: PluginBoundarySuite, Path: realSuiteDir}, realHome, nil
}

func firstNonSymlinkAnchor(planDir, suiteDir string) (string, error) {
	cleanPlan := filepath.Clean(planDir)
	cleanSuite := filepath.Clean(suiteDir)
	common := commonDirPrefix(cleanPlan, cleanSuite)
	realCommon, err := home.RealPath(common)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(common, cleanSuite)
	if err != nil {
		return "", err
	}
	if rel == "." {
		return realCommon, nil
	}
	cur := realCommon
	for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
		if part == "" || part == "." {
			continue
		}
		next := filepath.Join(cur, part)
		info, err := os.Lstat(next)
		if err != nil {
			return "", err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return cur, nil
		}
		cur = next
	}
	return cur, nil
}

func commonDirPrefix(a, b string) string {
	aParts := strings.Split(filepath.ToSlash(a), "/")
	bParts := strings.Split(filepath.ToSlash(b), "/")
	n := min(len(aParts), len(bParts))
	i := 0
	for i < n && aParts[i] == bParts[i] {
		i++
	}
	if i <= 1 {
		return "/"
	}
	return filepath.FromSlash(strings.Join(aParts[:i], "/"))
}

func evalspanBoundaryPaths(realHome string, getenv func(string) string) ([]string, error) {
	var raw []string
	if dir := getenv(home.EnvVar); filepath.IsAbs(dir) {
		raw = append(raw, dir)
	}
	if realHome != "" {
		raw = append(raw, filepath.Join(realHome, ".evalspan"))
	}
	var out []string
	for _, dir := range raw {
		realDir, err := home.RealPath(dir)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(out, realDir) {
			out = append(out, realDir)
		}
	}
	return out, nil
}

func (r sourceReader) findEnclosingGitRoot(anchorDir, realHome string) (string, bool, error) {
	for cur := anchorDir; ; cur = filepath.Dir(cur) {
		realCur, err := home.RealPath(cur)
		if err != nil {
			return "", false, err
		}
		if realCur == "/" || (realHome != "" && isSameOrAncestor(realCur, realHome)) {
			return "", false, nil
		}
		ok, err := r.isEligibleGitRoot(cur)
		if err != nil {
			return "", false, err
		}
		if ok {
			return realCur, true, nil
		}
		if filepath.Dir(cur) == cur {
			return "", false, nil
		}
	}
}

func (r sourceReader) isEligibleGitRoot(dir string) (bool, error) {
	gitPath := filepath.Join(dir, ".git")
	info, err := os.Lstat(gitPath)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	resolved := gitPath
	if info.Mode()&os.ModeSymlink != 0 {
		resolved, err = home.RealPath(gitPath)
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		info, err = os.Lstat(resolved)
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
	}
	if info.IsDir() {
		return true, nil
	}
	if !info.Mode().IsRegular() {
		return false, nil
	}
	f, err := fileio.OpenRegularPath(resolved)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	openedInfo, err := f.Stat()
	if err != nil {
		return false, errors.Join(err, f.Close())
	}
	if r.isSignIn(openedInfo) {
		return false, f.Close()
	}
	const limit = 64 << 10
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if cerr := errors.Join(err, f.Close()); cerr != nil {
		return false, cerr
	}
	if len(data) > limit {
		return false, nil
	}
	target, ok := strings.CutPrefix(strings.TrimRight(string(data), "\r\n"), "gitdir: ")
	if !ok || strings.TrimSpace(target) == "" || strings.ContainsAny(target, "\x00\r\n") {
		return false, nil
	}
	return true, nil
}

func hasEnclosingManifest(dir string) (bool, error) {
	pluginDir := filepath.Join(dir, ".claude-plugin")
	dirInfo, err := os.Lstat(pluginDir)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf(".claude-plugin: %w", err)
	}
	if dirInfo.Mode()&os.ModeSymlink != 0 {
		if _, err := withinFolder(dir, ".claude-plugin", "plugin"); err != nil {
			return false, err
		}
	}
	_, err = os.Lstat(filepath.Join(pluginDir, "plugin.json"))
	if err == nil {
		return true, nil
	}
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return false, nil
	}
	return false, fmt.Errorf(".claude-plugin/plugin.json: %w", err)
}

func (r sourceReader) findEnclosingPlugin(caseDir, realHome string, boundary PluginSearchBoundary) ([]Plugin, *PluginSelection, error) {
	realCaseDir, err := home.RealPath(caseDir)
	if err != nil {
		return nil, nil, fmt.Errorf("can't resolve case folder: %w", err)
	}
	b := boundary
	if !isSameOrAncestor(b.Path, realCaseDir) {
		return nil, &PluginSelection{
			Status:         PluginSelectionUnresolved,
			SearchBoundary: &b,
			Reason:         fmt.Sprintf("case folder resolves outside the %s search boundary %s", b.Kind, b.Path),
		}, nil
	}
	if b.Kind != PluginBoundarySourceRoot {
		for cur := realCaseDir; ; cur = filepath.Dir(cur) {
			if cur != "/" && (realHome == "" || !isSameOrAncestor(cur, realHome)) {
				ok, err := r.isEligibleGitRoot(cur)
				if err != nil {
					return nil, nil, err
				}
				if ok {
					b = PluginSearchBoundary{Kind: PluginBoundaryRepository, Path: cur}
					break
				}
			}
			if cur == b.Path || filepath.Dir(cur) == cur {
				break
			}
		}
	}
	for cur := realCaseDir; ; cur = filepath.Dir(cur) {
		found, err := hasEnclosingManifest(cur)
		if err != nil {
			return nil, nil, err
		}
		if found {
			rel, err := filepath.Rel(realCaseDir, cur)
			if err != nil {
				return nil, nil, err
			}
			entry := filepath.ToSlash(rel)
			info, err := os.Lstat(cur)
			if err != nil {
				return nil, nil, err
			}
			pl, err := r.inspectPluginDir(entry, PluginSelectionInferred, cur, info, true)
			if err != nil {
				return nil, nil, err
			}
			return []Plugin{pl}, &PluginSelection{
				Status:         PluginSelectionInferred,
				SearchBoundary: &b,
			}, nil
		}
		if cur == b.Path || filepath.Dir(cur) == cur {
			break
		}
	}
	return nil, &PluginSelection{
		Status:         PluginSelectionUnresolved,
		SearchBoundary: &b,
		Reason:         fmt.Sprintf("no enclosing .claude-plugin/plugin.json found within the %s search boundary %s", b.Kind, b.Path),
	}, nil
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
			if !utf8.ValidString(name) {
				return &Error{Code: "case_invalid", Message: fmt.Sprintf("%s: folder name %q is not valid UTF-8", where, name)}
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
		return &Error{Code: "case_unreadable", Message: fmt.Sprintf("%s: can't resolve case folder: %v", where, err)}
	}
	realPlanDir, err := filepath.EvalSymlinks(planDir)
	if err != nil {
		return &Error{Code: "case_unreadable", Message: fmt.Sprintf("%s: can't resolve plan folder: %v", where, err)}
	}
	if filepath.Base(realCaseDir) == "evals" {
		return nil
	}
	for parent := filepath.Dir(realCaseDir); parent != filepath.Dir(parent); parent = filepath.Dir(parent) {
		if filepath.Base(parent) == "evals" {
			return rejectMocksDir(parent, where)
		}
		if _, err := os.Lstat(filepath.Join(parent, ".git")); err == nil {
			break
		} else if !errors.Is(err, fs.ErrNotExist) {
			return &Error{Code: "case_unreadable", Message: fmt.Sprintf("%s: can't inspect repository boundary: %v", where, err)}
		}
		if !isSameOrAncestor(parent, realPlanDir) {
			if err := rejectMocksDir(parent, where); err != nil {
				return err
			}
		}
	}
	return nil
}

func isSameOrAncestor(dir, target string) bool {
	rel, err := filepath.Rel(dir, target)
	return err == nil && (rel == "." || filepath.IsLocal(rel))
}

func (r sourceReader) readPluginEvalsCase(alias, where, caseDir, sourcePrefix, realHome string, boundary PluginSearchBoundary) (Case, []SuiteSource, []os.FileInfo, []string, error) {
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
	readCaseFile := func(rel, deniedDir string) ([]byte, error) {
		resolved, err := within(caseDir, rel)
		if err != nil {
			code := "case_invalid"
			if errors.Is(err, fs.ErrNotExist) {
				code = "case_unreadable"
			}
			return nil, &Error{Code: code, Message: fmt.Sprintf("%s: %v", where, err)}
		}
		data, info, err := r.readRegular(resolved)
		if err != nil {
			return nil, &Error{Code: "case_unreadable", Message: fmt.Sprintf("%s: can't read %s: %v", where, rel, err)}
		}
		srcPath := rel
		if sourcePrefix != "" {
			srcPath = path.Join(sourcePrefix, rel)
		}
		sources = append(sources, SuiteSource{Path: srcPath, Data: data})
		protected = append(protected, info)
		if deniedDir == "" || !isSameOrAncestor(deniedDir, resolved) {
			addDenied(resolved)
		}
		return data, nil
	}
	readOptional := func(name string) ([]byte, bool, error) {
		if _, err := os.Lstat(filepath.Join(caseDir, name)); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil, false, nil
			}
			return nil, false, &Error{Code: "case_unreadable", Message: fmt.Sprintf("%s: can't read %s: %v", where, name, err)}
		}
		data, err := readCaseFile(name, "")
		return data, true, err
	}

	yamlBytes, hasYAML, err := readOptional("case.yaml")
	if err != nil {
		return Case{}, nil, nil, nil, err
	}
	mdBytes, hasMD, err := readOptional("prompt.md")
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
			if err := validateExecutionFields("execution.", yc.Execution.Model, yc.Execution.MaxTurns, yc.Execution.TimeoutSeconds, yc.Execution.AllowedTools, yc.Execution.DisallowedTools, yc.Execution.AppendSystemPrompt, yc.Execution.Env); err != nil {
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
	var mdPrompt *string
	if hasMD {
		if !utf8.Valid(mdBytes) {
			return fail("prompt.md: not valid UTF-8")
		}
		rawFM, hasFM, body, err := splitFrontmatter(string(mdBytes))
		if err != nil {
			return fail("prompt.md: %v", err)
		}
		mdPrompt = &body
		if hasFM {
			if err := strictyaml.DecodeOptional([]byte(rawFM), &fm); err != nil {
				return fail("prompt.md: %v", err)
			}
		}
		if err := validateCaseMetadata(fm.SchemaVersion, fm.Name, false, fm.Runs, fm.Tags, fm.Plugins); err != nil {
			return fail("prompt.md: %v", err)
		}
		if err := validateExecutionFields("", fm.Model, fm.MaxTurns, fm.TimeoutSeconds, fm.AllowedTools, fm.DisallowedTools, fm.AppendSystemPrompt, fm.Env); err != nil {
			return fail("prompt.md: %v", err)
		}
	}

	var ex pluginExecution
	if hasYAML && yc.Execution != nil {
		ex = *yc.Execution
	}

	effectiveName, _ := mergeString(yc.Name, fm.Name, filepath.Base(caseDir))
	if !utf8.ValidString(effectiveName) {
		return fail("case name %q is not valid UTF-8", effectiveName)
	}
	if !validCaseName(effectiveName) {
		return fail(`case needs a nonblank "name"`)
	}
	at := fmt.Sprintf("case %s:%s", alias, effectiveName)

	prompt, _ := mergeString(ex.Prompt, mdPrompt, "")
	if strings.TrimSpace(prompt) == "" {
		return fail(`%s needs a nonblank "prompt"`, at)
	}

	description, _ := mergeString(yc.Description, fm.Description, "")
	expectedOutcome, _ := mergeString(yc.ExpectedOutcome, fm.ExpectedOutcome, "")
	tags := mergeStringSlice(yc.Tags, fm.Tags)
	mergedPlugins := mergeOptionalSlice(yc.Plugins, fm.Plugins)
	var plugins []string
	if mergedPlugins != nil && len(*mergedPlugins) > 0 {
		plugins = *mergedPlugins
	}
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
	var addDirInputs []Input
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
			for _, rawEntry := range *yc.Context.AddDirs {
				entry, err := normalizePluginRelative(rawEntry)
				if err != nil {
					return fail("%s: add_dirs %v", at, err)
				}
				in, err := readAddDir(caseDir, entry)
				if err != nil {
					return fail("%s: add_dirs %v", at, err)
				}
				addDenied(in.From)
				addDirs = append(addDirs, in.Entry)
				addDirInputs = append(addDirInputs, in)
			}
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
			chk, err := readPluginCheck(raw, fmt.Sprintf("%s, check %d", at, i+1), "", "")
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
			if !utf8.ValidString(entry.Name()) {
				return fail("%s: check file name %q is not valid UTF-8", at, entry.Name())
			}
			if len(entry.Name()) > maxArchiveFilenameBytes {
				return fail("%s: check file name %q exceeds %d bytes", at, entry.Name(), maxArchiveFilenameBytes)
			}
			rel := "graders/" + entry.Name()
			data, err := readCaseFile(rel, resolvedGraders)
			if err != nil {
				return Case{}, nil, nil, nil, err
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

	var pluginInfos []Plugin
	var pluginSelection *PluginSelection
	switch {
	case mergedPlugins != nil && len(plugins) > 0:
		for _, entry := range plugins {
			pl, err := r.inspectPlugin(caseDir, entry)
			if err != nil {
				return fail("%s: %v", at, err)
			}
			pluginInfos = append(pluginInfos, pl)
		}
		pluginSelection = &PluginSelection{Status: PluginSelectionDeclared}
	case mergedPlugins != nil:
		pluginSelection = &PluginSelection{Status: PluginSelectionDeclaredNone}
	default:
		var err error
		pluginInfos, pluginSelection, err = r.findEnclosingPlugin(caseDir, realHome, boundary)
		if err != nil {
			return fail("%s: %v", at, err)
		}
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
		PluginSelection:    pluginSelection,
		PluginInfos:        pluginInfos,
		AllowedTools:       allowedTools,
		DisallowedTools:    disallowedTools,
		AppendSystemPrompt: appendSystem,
		AddDirs:            addDirs,
		AddDirInputs:       addDirInputs,
		HistoryFile:        historyFile,
		Inputs:             []Input{},
		Setup:              setup,
		Env:                env,
		Checks:             checks,
	}
	if err := checkAddDirs(c); err != nil {
		return fail("%v", err)
	}
	if env != nil {
		c.EnvNames = slices.Sorted(maps.Keys(env))
	}
	c.Blockers = collectCaseBlockers(c)
	return c, sources, protected, extraDenied, nil
}

func collectCaseBlockers(c Case) []CaseBlocker {
	var blockers []CaseBlocker
	if c.HistoryFile != "" {
		blockers = append(blockers, CaseBlocker{Field: "history_file", Reason: `case field "history_file" isn't applied in this EvalSpan yet`})
	}
	return blockers
}

func readPluginMDCheck(data []byte, stem, at string) (check.Check, error) {
	if !utf8.Valid(data) {
		return nil, &Error{Code: "case_invalid", Message: at + ": not valid UTF-8"}
	}
	rawFM, hasFM, body, err := splitFrontmatter(string(data))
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
	return readPluginCheck(rawJSON, at, stem, body)
}

func readPluginCheck(raw json.RawMessage, at, stem, body string) (check.Check, error) {
	if err := validatePluginCheckFields(raw, stem != ""); err != nil {
		return nil, &Error{Code: "case_invalid", Message: at + ": " + err.Error()}
	}
	var g rawCheck
	if err := strictjson.Decode(raw, &g); err != nil {
		return nil, &Error{Code: "case_invalid", Message: at + ": " + err.Error()}
	}
	if stem != "" {
		g.Name = &stem
	}
	if g.Type != nil && *g.Type == "regex" && strings.TrimSpace(body) != "" {
		pattern := strings.Trim(body, "\r\n")
		if g.Pattern != nil && *g.Pattern != pattern {
			return nil, &Error{Code: "case_invalid", Message: at + `: conflicting "pattern" in frontmatter and body`}
		}
		g.Pattern = &pattern
	}
	chk, _, err := readCheck(g, at, "", false)
	return chk, err
}

func validatePluginCheckFields(raw json.RawMessage, markdown bool) error {
	var fields map[string]json.RawMessage
	if err := strictjson.Decode(raw, &fields); err != nil {
		return err
	}
	if markdown && fields["name"] != nil {
		return errors.New(`a Markdown grader takes its "name" from the filename, not frontmatter`)
	}
	for _, field := range []string{"actor", "category", "result"} {
		if fields[field] != nil {
			return fmt.Errorf("unknown field %q in plugin-evals grader", field)
		}
	}
	if rawType := fields["type"]; rawType != nil {
		var typ string
		if err := strictjson.Decode(rawType, &typ); err != nil {
			return fmt.Errorf("type: %w", err)
		}
		if typ == "baseline" {
			return errors.New(`check type "baseline" isn't supported by EvalSpan`)
		}
		if typ == "command" {
			return errors.New(`check type "command" isn't supported in plugin-evals graders`)
		}
	}
	for _, field := range []string{"target", "focus"} {
		value := fields[field]
		if value == nil {
			continue
		}
		var source string
		if value[0] == '{' {
			var obj struct {
				Source string `json:"source"`
				Path   string `json:"path"`
			}
			if err := strictjson.Decode(value, &obj); err != nil {
				return fmt.Errorf("%s: %w", field, err)
			}
			source = obj.Source
		} else if err := strictjson.Decode(value, &source); err != nil {
			return fmt.Errorf("%s: %w", field, err)
		}
		if source == "mock_calls" {
			return errors.New(`target "mock_calls" isn't supported by EvalSpan`)
		}
	}
	return nil
}

func splitFrontmatter(src string) (fm string, hasFM bool, body string, err error) {
	first, rest, _ := strings.Cut(src, "\n")
	if strings.TrimSuffix(first, "\r") != "---" {
		return "", false, src, nil
	}
	for remaining := rest; remaining != ""; {
		line, after, _ := strings.Cut(remaining, "\n")
		if strings.TrimSuffix(line, "\r") == "---" {
			return rest[:len(rest)-len(remaining)], true, after, nil
		}
		remaining = after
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
	if runs != nil && (*runs < 1 || *runs > 50) {
		return errors.New(`"runs" must be between 1 and 50`)
	}
	if err := checkNonBlankList(tags, "tags"); err != nil {
		return err
	}
	if err := checkNonBlankList(plugins, "plugins"); err != nil {
		return err
	}
	if plugins != nil {
		for _, p := range *plugins {
			if filepath.IsAbs(p) {
				return fmt.Errorf(`"plugins" path %q must be relative to the case`, p)
			}
		}
	}
	return nil
}

func validateCaseExecutionOptions(prefix string, maxTurns, timeoutSeconds *int, appendSystem *string) error {
	if maxTurns != nil && (*maxTurns < 1 || *maxTurns > 200) {
		return fmt.Errorf(`"%smax_turns" must be between 1 and 200`, prefix)
	}
	if timeoutSeconds != nil && (*timeoutSeconds < 1 || *timeoutSeconds > 3600) {
		return fmt.Errorf(`"%stimeout_seconds" must be between 1 and 3600`, prefix)
	}
	if appendSystem != nil && strings.ContainsRune(*appendSystem, 0) {
		return fmt.Errorf(`"%sappend_system_prompt" contains a NUL character`, prefix)
	}
	return nil
}

func validateExecutionFields(prefix string, model *string, maxTurns, timeoutSeconds *int, allowedTools, disallowedTools *[]string, appendSystem *string, env *map[string]string) error {
	if model != nil && strings.TrimSpace(*model) == "" {
		return fmt.Errorf(`"%smodel" can't be blank`, prefix)
	}
	if err := validateCaseExecutionOptions(prefix, maxTurns, timeoutSeconds, appendSystem); err != nil {
		return err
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
