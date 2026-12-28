package compat

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"sort"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/adapter"
	"github.com/ivanhxlabs/evalspan/internal/claudecode"
	"github.com/ivanhxlabs/evalspan/internal/codexcli"
	"github.com/ivanhxlabs/evalspan/internal/harness"
	"github.com/ivanhxlabs/evalspan/internal/home"
	"github.com/ivanhxlabs/evalspan/internal/pi"
	"github.com/ivanhxlabs/evalspan/internal/strictjson"
)

const checksFile = "adapter-checks.json"

const checksVersion = 1

type store struct {
	Version int      `json:"version"`
	Checks  []Record `json:"checks"`
}

type UnreadableError struct {
	Path string
	Err  error
}

func (e *UnreadableError) Error() string {
	return fmt.Sprintf("can't read the adapter compatibility checks in %s: %v", e.Path, e.Err)
}

func (e *UnreadableError) Unwrap() error { return e.Err }

func Load(folder *home.Folder) ([]Record, error) {
	if folder == nil {
		return nil, nil
	}
	path := folder.Path(checksFile)
	f, err := folder.OpenFile(checksFile)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, &UnreadableError{Path: path, Err: err}
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil, &UnreadableError{Path: path, Err: err}
	}
	if !info.Mode().IsRegular() {
		return nil, &UnreadableError{Path: path, Err: errors.New("not a regular file")}
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return nil, &UnreadableError{Path: path, Err: err}
	}
	var st store
	if err := strictjson.DecodeRecord(data, &st); err != nil {
		return nil, &UnreadableError{Path: path, Err: err}
	}
	if st.Version != checksVersion {
		return nil, &UnreadableError{Path: path, Err: fmt.Errorf("format version %d isn't supported", st.Version)}
	}
	if st.Checks == nil {
		return nil, &UnreadableError{Path: path, Err: errors.New("missing checks list")}
	}
	seen := map[string]bool{}
	for _, rec := range st.Checks {
		if err := validateRecord(rec); err != nil {
			return nil, &UnreadableError{Path: path, Err: err}
		}
		if seen[rec.Name] {
			return nil, &UnreadableError{Path: path, Err: fmt.Errorf("duplicate check for adapter %q", rec.Name)}
		}
		seen[rec.Name] = true
	}
	sort.Slice(st.Checks, func(i, j int) bool { return st.Checks[i].Name < st.Checks[j].Name })
	return st.Checks, nil
}

func validateRecord(rec Record) error {
	if !adapter.ValidName(rec.Name) && !adapter.IsBuiltIn(rec.Name) {
		return fmt.Errorf("invalid adapter name %q", rec.Name)
	}
	if rec.BuiltIn != adapter.IsBuiltIn(rec.Name) {
		return fmt.Errorf("builtIn doesn't match adapter %q", rec.Name)
	}
	for _, pair := range []struct{ field, value string }{
		{"adapter.name", rec.Adapter.Name},
		{"adapter.version", rec.Adapter.Version},
		{"harness.name", rec.Harness.Name},
		{"harness.version", rec.Harness.Version},
		{"system.os", rec.System.OS},
		{"system.arch", rec.System.Arch},
		{"checkedAt", rec.CheckedAt},
	} {
		if strings.TrimSpace(pair.value) == "" {
			return fmt.Errorf("check for %q is missing %s", rec.Name, pair.field)
		}
	}
	specs := ScenarioSpecs()
	if len(rec.Scenarios) != len(specs) {
		return fmt.Errorf("check for %q has %d scenarios, want %d", rec.Name, len(rec.Scenarios), len(specs))
	}
	expected := make(map[string]ScenarioSpec, len(specs))
	for _, spec := range specs {
		expected[spec.ID] = spec
	}
	seen := map[string]bool{}
	for _, s := range rec.Scenarios {
		spec, ok := expected[s.ID]
		if !ok || seen[s.ID] || s.Kind != spec.Kind || s.Tool != spec.Tool || strings.TrimSpace(s.Reason) == "" {
			return fmt.Errorf("check for %q has an invalid scenario %q", rec.Name, s.ID)
		}
		if !validScenarioRequired(rec.BuiltIn, rec.Name, spec, s.Required) {
			return fmt.Errorf("check for %q has unexpected required flag on scenario %q", rec.Name, s.ID)
		}
		if s.Required {
			if s.Status != StatusPassed && s.Status != StatusFailed {
				return fmt.Errorf("check for %q has invalid status %q on required scenario %q", rec.Name, s.Status, s.ID)
			}
		} else if s.Status != StatusNotRequired {
			return fmt.Errorf("check for %q has invalid status %q on optional scenario %q", rec.Name, s.Status, s.ID)
		}
		seen[s.ID] = true
	}
	counts, passed := summarize(rec.Scenarios)
	if counts != rec.Counts || passed != rec.Passed {
		return fmt.Errorf("check for %q has inconsistent counts or pass status", rec.Name)
	}
	return nil
}

func builtInSpec(name string) (harness.Spec, bool) {
	switch name {
	case claudecode.Name:
		return claudecode.Spec, true
	case pi.Name:
		return pi.Spec, true
	case codexcli.Name:
		return codexcli.Spec, true
	default:
		return harness.Spec{}, false
	}
}

func validScenarioRequired(builtIn bool, name string, spec ScenarioSpec, required bool) bool {
	if !builtIn {
		return required == (spec.Kind != "translate")
	}
	if required {
		return true
	}
	h, ok := builtInSpec(name)
	if !ok {
		return false
	}
	if (spec.Kind == "tool-allowed" || spec.Kind == "tool-refused") && slices.Contains(h.UnavailableTools, spec.Tool) {
		return true
	}
	if spec.Kind == "agent-links" && !slices.Contains(h.Capabilities, "agents") {
		return true
	}
	return false
}

func Find(records []Record, name string) (*Record, bool) {
	for i := range records {
		if records[i].Name == name {
			rec := records[i]
			return &rec, true
		}
	}
	return nil, false
}

func Save(folder *home.Folder, reg *adapter.Registration, rec Record) error {
	if err := validateRecord(rec); err != nil {
		return err
	}
	if err := folder.MakePrivate(); err != nil {
		return err
	}
	unlock, err := folder.Lock()
	if err != nil {
		return err
	}
	defer unlock()
	if reg != nil {
		regs, err := adapter.Load(folder)
		if err != nil {
			return err
		}
		if !reg.Matches(regs) {
			return adapter.ErrNotRegistered
		}
	}
	records, err := Load(folder)
	if err != nil {
		return err
	}
	replaced := false
	for i := range records {
		if records[i].Name == rec.Name {
			records[i] = rec
			replaced = true
			break
		}
	}
	if !replaced {
		records = append(records, rec)
	}
	sort.Slice(records, func(i, j int) bool { return records[i].Name < records[j].Name })
	return writeStore(folder, records)
}

func RemoveUnlocked(folder *home.Folder, name string) error {
	if folder == nil {
		return nil
	}
	records, err := Load(folder)
	if err != nil {
		return err
	}
	for i := range records {
		if records[i].Name == name {
			return writeStore(folder, slices.Delete(records, i, i+1))
		}
	}
	return nil
}

func writeStore(folder *home.Folder, records []Record) error {
	if records == nil {
		records = []Record{}
	}
	data, err := json.MarshalIndent(store{Version: checksVersion, Checks: records}, "", "  ")
	if err != nil {
		return err
	}
	return folder.WriteFile(checksFile, append(data, '\n'))
}
