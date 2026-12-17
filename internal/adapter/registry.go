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
	"io/fs"
	"os"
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

var namePattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}[a-z0-9]$|^[a-z]$`)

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
// yet has none.
func Load(h home.Home) ([]Registration, error) {
	path := h.Path(registryFile)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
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
	seen := map[string]bool{}
	for _, reg := range r.Adapters {
		if !ValidName(reg.Name) || IsBuiltIn(reg.Name) || seen[reg.Name] || reg.Program == "" {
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

// Add saves a new registration. The folder must exist.
func Add(h home.Home, reg Registration) error {
	return update(h, func(regs []Registration) ([]Registration, error) {
		if _, ok := Find(regs, reg.Name); ok {
			return nil, ErrAlreadyRegistered
		}
		if reg.Args == nil {
			reg.Args = []string{}
		}
		return append(regs, reg), nil
	})
}

// Remove deletes a registration and returns it.
func Remove(h home.Home, name string) (Registration, error) {
	var removed Registration
	err := update(h, func(regs []Registration) ([]Registration, error) {
		reg, ok := Find(regs, name)
		if !ok {
			return nil, ErrNotRegistered
		}
		removed = reg
		return slices.DeleteFunc(regs, func(r Registration) bool { return r.Name == name }), nil
	})
	return removed, err
}

// update changes the registrations under the folder's lock.
func update(h home.Home, change func([]Registration) ([]Registration, error)) error {
	unlock, err := h.Lock()
	if err != nil {
		return err
	}
	defer unlock()
	regs, err := Load(h)
	if err != nil {
		return err
	}
	regs, err = change(regs)
	if err != nil {
		return err
	}
	sort.Slice(regs, func(i, j int) bool { return regs[i].Name < regs[j].Name })
	data, err := json.MarshalIndent(registry{Version: registryVersion, Adapters: regs}, "", "  ")
	if err != nil {
		return err
	}
	return h.WriteFile(registryFile, append(data, '\n'))
}
