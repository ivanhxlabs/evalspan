// Package plan reads a plan and the native suites it names into one resolved
// form. Reading is strict: an unknown field or a duplicate key is an error
// that names it, and a setting or check type this EvalSpan doesn't build yet
// is refused by name, never ignored.
package plan

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/strictjson"
)

// planVersion is the only plan format.
const planVersion = 1

// Error is a plan or case that can't be used. Code is stable; Field names
// the setting, field or check type at fault when there is one.
type Error struct {
	Code    string
	Message string
	Field   string
}

func (e *Error) Error() string { return e.Message }

// file is a plan as written.
type file struct {
	Version     *int                    `json:"version"`
	Suites      *map[string]suiteEntry  `json:"suites"`
	Targets     *map[string]targetEntry `json:"targets"`
	Trials      *int                    `json:"trials"`
	Defaults    json.RawMessage         `json:"defaults" built:"no"`
	Judge       json.RawMessage         `json:"judge" built:"no"`
	Comparisons json.RawMessage         `json:"comparisons" built:"no"`
	Exceptions  json.RawMessage         `json:"exceptions" built:"no"`
	Mappings    json.RawMessage         `json:"mappings" built:"no"`
	Limits      json.RawMessage         `json:"limits" built:"no"`
	Policy      json.RawMessage         `json:"policy" built:"no"`
}

type suiteEntry struct {
	Format       *string         `json:"format"`
	File         *string         `json:"file"`
	Cases        *[]int64        `json:"cases"`
	Destinations json.RawMessage `json:"destinations" built:"no"`
}

type targetEntry struct {
	Adapter   *string         `json:"adapter"`
	Model     *string         `json:"model"`
	Effort    json.RawMessage `json:"effort" built:"no"`
	Skills    json.RawMessage `json:"skills" built:"no"`
	Agents    json.RawMessage `json:"agents" built:"no"`
	TurnLimit json.RawMessage `json:"turnLimit" built:"no"`
}

// Plan is a resolved plan.
type Plan struct {
	Path    string   `json:"path"`
	Trials  *int     `json:"trials,omitempty"`
	Suites  []Suite  `json:"suites"`
	Targets []Target `json:"targets"`
	Cases   []Case   `json:"cases"`
}

// Suite is a suite the plan names, with its file's exact bytes.
type Suite struct {
	Alias  string `json:"alias"`
	Format string `json:"format"`
	File   string `json:"file"`
	Source []byte `json:"-"`
}

// Target is a named adapter and model.
type Target struct {
	Name    string `json:"name"`
	Adapter string `json:"adapter"`
	Model   string `json:"model"`
}

// TrialsFor is how many trials a case gets: the plan's value, or the case's
// own runs.
func (p *Plan) TrialsFor(c Case) int {
	if p.Trials != nil {
		return *p.Trials
	}
	return c.Runs
}

// Read reads the plan at path and every suite it names.
func Read(path string) (*Plan, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	data, err := readRegular(abs)
	if err != nil {
		return nil, &Error{Code: "plan_unreadable", Message: fmt.Sprintf("can't read the plan %s: %v", path, err)}
	}
	fail := func(format string, args ...any) (*Plan, error) {
		return nil, &Error{Code: "plan_invalid", Message: fmt.Sprintf("plan %s: ", path) + fmt.Sprintf(format, args...)}
	}
	notBuilt := func(field, where string) (*Plan, error) {
		return nil, &Error{Code: "plan_setting_not_built", Field: field,
			Message: fmt.Sprintf("plan %s: setting %q%s isn't built in this EvalSpan yet", path, field, where)}
	}
	var f file
	if err := strictjson.Decode(data, &f); err != nil {
		return fail("%v", err)
	}
	if f.Version == nil {
		return fail(`missing "version"`)
	}
	if *f.Version != planVersion {
		return fail("plan version %d isn't supported; use %d", *f.Version, planVersion)
	}
	if field := unbuilt(f); field != "" {
		return notBuilt(field, "")
	}
	if f.Suites == nil || len(*f.Suites) == 0 {
		return fail(`"suites" must name at least one suite`)
	}
	if f.Targets == nil || len(*f.Targets) == 0 {
		return fail(`"targets" must name at least one target`)
	}
	if f.Trials != nil && *f.Trials < 1 {
		return fail(`"trials" must be at least 1`)
	}
	p := &Plan{Path: abs, Trials: f.Trials}
	dir := filepath.Dir(abs)

	folded := map[string]string{}
	for _, alias := range sortedKeys(*f.Suites) {
		entry := (*f.Suites)[alias]
		if !validName(alias) {
			return fail("suite alias %q must be letters, digits, hyphens and underscores", alias)
		}
		// Each suite's copy is saved under its alias, and a disk may ignore case.
		if other, ok := folded[strings.ToLower(alias)]; ok {
			return fail("suite aliases %q and %q differ only in case", other, alias)
		}
		folded[strings.ToLower(alias)] = alias
		if field := unbuilt(entry); field != "" {
			return notBuilt(field, fmt.Sprintf(" in suite %q", alias))
		}
		if entry.Format == nil {
			return fail(`suite %q needs a "format"`, alias)
		}
		switch *entry.Format {
		case "evalspan":
		case "plugin-evals":
			return nil, &Error{Code: "plan_setting_not_built", Field: "plugin-evals",
				Message: fmt.Sprintf("plan %s: suite %q has format \"plugin-evals\", which isn't built in this EvalSpan yet", path, alias)}
		default:
			return fail(`suite %q has unknown format %q; use "evalspan" or "plugin-evals"`, alias, *entry.Format)
		}
		if entry.File == nil || *entry.File == "" {
			return fail(`suite %q needs a "file"`, alias)
		}
		if filepath.IsAbs(*entry.File) {
			return fail("suite %q: file %q must be relative to the plan", alias, *entry.File)
		}
		suitePath := filepath.Join(dir, *entry.File)
		source, err := readRegular(suitePath)
		if err != nil {
			return nil, &Error{Code: "case_unreadable", Message: fmt.Sprintf("plan %s: can't read suite %q at %s: %v", path, alias, *entry.File, err)}
		}
		cases, err := readSuite(alias, *entry.File, source)
		if err != nil {
			return nil, err
		}
		if entry.Cases != nil {
			if len(*entry.Cases) == 0 {
				return fail(`suite %q: "cases" lists no case`, alias)
			}
			byID := map[int64]Case{}
			for _, c := range cases {
				byID[c.ID] = c
			}
			var selected []Case
			picked := map[int64]bool{}
			for _, id := range *entry.Cases {
				c, ok := byID[id]
				if !ok {
					return fail("suite %q has no case with id %d", alias, id)
				}
				if picked[id] {
					return fail("suite %q lists case %d twice in \"cases\"", alias, id)
				}
				picked[id] = true
				selected = append(selected, c)
			}
			cases = selected
		}
		p.Suites = append(p.Suites, Suite{Alias: alias, Format: *entry.Format, File: *entry.File, Source: source})
		p.Cases = append(p.Cases, cases...)
	}

	for _, name := range sortedKeys(*f.Targets) {
		entry := (*f.Targets)[name]
		if !validName(name) {
			return fail("target name %q must be letters, digits, hyphens and underscores", name)
		}
		if field := unbuilt(entry); field != "" {
			return notBuilt(field, fmt.Sprintf(" on target %q", name))
		}
		if entry.Adapter == nil || strings.TrimSpace(*entry.Adapter) == "" {
			return fail(`target %q needs an "adapter"`, name)
		}
		if entry.Model == nil || strings.TrimSpace(*entry.Model) == "" {
			return fail(`target %q needs a "model"`, name)
		}
		p.Targets = append(p.Targets, Target{Name: name, Adapter: *entry.Adapter, Model: *entry.Model})
	}
	return p, nil
}

// readRegular reads a regular file, following links as the maintainer's
// own path would.
func readRegular(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, errors.New("no such file")
		}
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	return os.ReadFile(path)
}

func validName(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for _, r := range s {
		letter := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z'
		if !letter && (r < '0' || r > '9') && r != '-' && r != '_' {
			return false
		}
	}
	return true
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
