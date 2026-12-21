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
	"github.com/ivanhxlabs/evalspan/internal/home"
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
	if len(rec.Scenarios) == 0 {
		return fmt.Errorf("check for %q has no scenarios", rec.Name)
	}
	seen := map[string]bool{}
	for _, s := range rec.Scenarios {
		if strings.TrimSpace(s.ID) == "" || seen[s.ID] || strings.TrimSpace(s.Kind) == "" || strings.TrimSpace(s.Reason) == "" {
			return fmt.Errorf("check for %q has an invalid scenario %q", rec.Name, s.ID)
		}
		if s.Status != StatusPassed && s.Status != StatusFailed && s.Status != StatusNotRequired {
			return fmt.Errorf("check for %q has unknown scenario status %q", rec.Name, s.Status)
		}
		if s.Required && s.Status == StatusNotRequired {
			return fmt.Errorf("check for %q marks required scenario %q as not required", rec.Name, s.ID)
		}
		isTool := s.Kind == "tool-allowed" || s.Kind == "tool-refused"
		if isTool && strings.TrimSpace(s.Tool) == "" {
			return fmt.Errorf("check for %q is missing tool on scenario %q", rec.Name, s.ID)
		}
		if !isTool && s.Tool != "" {
			return fmt.Errorf("check for %q has unexpected tool %q on scenario %q", rec.Name, s.Tool, s.ID)
		}
		seen[s.ID] = true
	}
	counts, passed := summarize(rec.Scenarios)
	if counts != rec.Counts || passed != rec.Passed {
		return fmt.Errorf("check for %q has inconsistent counts or pass status", rec.Name)
	}
	return nil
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

func Save(folder *home.Folder, rec Record) error {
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

func Remove(folder *home.Folder, name string) error {
	if folder == nil {
		return nil
	}
	unlock, err := folder.Lock()
	if err != nil {
		return err
	}
	defer unlock()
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
