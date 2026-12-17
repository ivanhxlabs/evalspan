// Package adapter keeps the adapter registrations and talks to adapters.
//
// A registration binds a name to a program and its arguments. It lives in
// EvalSpan's own folder, outside any project, so a project file can name an
// adapter but never register one. An unregistered adapter is never run.
package adapter

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"
	"sort"

	"github.com/ivanhxlabs/evalspan/internal/home"
	"github.com/ivanhxlabs/evalspan/internal/strictjson"
)

// BuiltIn names the adapters EvalSpan ships. Nobody can register or remove
// them.
var BuiltIn = []string{"claude-code", "codex-cli", "pi"}

// registryFile holds the registrations inside EvalSpan's folder.
const registryFile = "adapters.json"

// registryVersion is the format of registryFile.
const registryVersion = 1

var namePattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,63}$`)

// Registration binds a name to a program and its arguments.
type Registration struct {
	Name    string   `json:"name"`
	Program string   `json:"program"`
	Args    []string `json:"args"`
}

type registry struct {
	Version  int            `json:"version"`
	Adapters []Registration `json:"adapters"`
}

// IsBuiltIn reports whether name is reserved for a built-in adapter.
func IsBuiltIn(name string) bool {
	return slices.Contains(BuiltIn, name)
}

// ValidName reports whether name can be registered: lowercase letters, digits
// and hyphens, starting with a letter, at most 64 characters.
func ValidName(name string) bool {
	return namePattern.MatchString(name)
}

// UnreadableError means the saved registrations can't be read.
type UnreadableError struct {
	Path string
	Err  error
}

func (e *UnreadableError) Error() string {
	return fmt.Sprintf("can't read the adapter registrations in %s: %v", e.Path, e.Err)
}

func (e *UnreadableError) Unwrap() error { return e.Err }

// Load reads the registrations, sorted by name. A folder that doesn't exist
// yet (nil) has none.
func Load(folder *home.Folder) ([]Registration, error) {
	if folder == nil {
		return nil, nil
	}
	path := folder.Path(registryFile)
	// Never follow a project-supplied link or block opening a FIFO. Check
	// the opened file, not a path that could change before the read.
	f, err := folder.OpenFile(registryFile)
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
	var r registry
	if err := strictjson.Decode(data, &r); err != nil {
		return nil, &UnreadableError{Path: path, Err: err}
	}
	if r.Version != registryVersion {
		return nil, &UnreadableError{Path: path, Err: fmt.Errorf("format version %d isn't supported", r.Version)}
	}
	if r.Adapters == nil {
		return nil, &UnreadableError{Path: path, Err: errors.New("missing adapters list")}
	}
	seen := map[string]bool{}
	for _, reg := range r.Adapters {
		if !ValidName(reg.Name) || IsBuiltIn(reg.Name) || seen[reg.Name] || !filepath.IsAbs(reg.Program) || reg.Args == nil {
			return nil, &UnreadableError{Path: path, Err: fmt.Errorf("invalid registration %q", reg.Name)}
		}
		seen[reg.Name] = true
	}
	sort.Slice(r.Adapters, func(i, j int) bool { return r.Adapters[i].Name < r.Adapters[j].Name })
	return r.Adapters, nil
}

// Find returns the registration for name.
func Find(regs []Registration, name string) (Registration, bool) {
	for _, r := range regs {
		if r.Name == name {
			return r, true
		}
	}
	return Registration{}, false
}

// ErrAlreadyRegistered means a registration with that name exists.
var ErrAlreadyRegistered = errors.New("already registered")

// ErrNotRegistered means no registration has that name.
var ErrNotRegistered = errors.New("not registered")

// loadLocked holds the folder lock until the caller finishes its update or launch.
func loadLocked(h *home.Folder) ([]Registration, func(), error) {
	unlock, err := h.Lock()
	if err != nil {
		return nil, nil, err
	}
	regs, err := Load(h)
	if err != nil {
		unlock()
		return nil, nil, err
	}
	return regs, unlock, nil
}

// lockRegistration keeps Remove from invalidating a list entry between
// checking it and starting the program. A name may have been reused.
func lockRegistration(h *home.Folder, reg Registration) (func(), error) {
	regs, unlock, err := loadLocked(h)
	if err != nil {
		return nil, err
	}
	current, ok := Find(regs, reg.Name)
	if !ok || current.Program != reg.Program || !slices.Equal(current.Args, reg.Args) {
		unlock()
		return nil, ErrNotRegistered
	}
	return unlock, nil
}

// Add saves a new registration.
func Add(h *home.Folder, reg Registration) error {
	// Registration may start with write and search permission only. Restore
	// owner read access before opening the directory for the lock.
	if err := h.MakePrivate(); err != nil {
		return err
	}
	regs, unlock, err := loadLocked(h)
	if err != nil {
		return err
	}
	defer unlock()
	if _, ok := Find(regs, reg.Name); ok {
		return ErrAlreadyRegistered
	}
	regs = append(regs, reg)
	sort.Slice(regs, func(i, j int) bool { return regs[i].Name < regs[j].Name })
	return save(h, regs)
}

// Remove deletes a registration and returns it.
func Remove(h *home.Folder, name string) (Registration, error) {
	if h == nil {
		return Registration{}, ErrNotRegistered // No folder yet.
	}
	regs, unlock, err := loadLocked(h)
	if err != nil {
		return Registration{}, err
	}
	defer unlock()
	for i, reg := range regs {
		if reg.Name == name {
			return reg, save(h, slices.Delete(regs, i, i+1))
		}
	}
	return Registration{}, ErrNotRegistered
}

// save replaces the registrations while the caller holds the folder lock.
func save(h *home.Folder, regs []Registration) error {
	data, err := json.MarshalIndent(registry{Version: registryVersion, Adapters: regs}, "", "  ")
	if err != nil {
		return err
	}
	return h.WriteFile(registryFile, append(data, '\n'))
}
