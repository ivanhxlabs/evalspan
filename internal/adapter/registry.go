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

var BuiltIn = []string{"claude-code", "codex-cli", "pi"}

const registryFile = "adapters.json"

const registryVersion = 1

var namePattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,63}$`)

type Registration struct {
	Name    string   `json:"name"`
	Program string   `json:"program"`
	Args    []string `json:"args"`
}

type registry struct {
	Version  int            `json:"version"`
	Adapters []Registration `json:"adapters"`
}

func IsBuiltIn(name string) bool {
	return slices.Contains(BuiltIn, name)
}

func ValidName(name string) bool {
	return namePattern.MatchString(name)
}

type UnreadableError struct {
	Path string
	Err  error
}

func (e *UnreadableError) Error() string {
	return fmt.Sprintf("can't read the adapter registrations in %s: %v", e.Path, e.Err)
}

func (e *UnreadableError) Unwrap() error { return e.Err }

func Load(folder *home.Folder) ([]Registration, error) {
	if folder == nil {
		return nil, nil
	}
	path := folder.Path(registryFile)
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

func Find(regs []Registration, name string) (Registration, bool) {
	for _, r := range regs {
		if r.Name == name {
			return r, true
		}
	}
	return Registration{}, false
}

var ErrAlreadyRegistered = errors.New("already registered")

var ErrNotRegistered = errors.New("not registered")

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

func (reg Registration) Matches(regs []Registration) bool {
	current, ok := Find(regs, reg.Name)
	return ok && current.Program == reg.Program && slices.Equal(current.Args, reg.Args)
}

func lockRegistration(h *home.Folder, reg Registration) (func(), error) {
	regs, unlock, err := loadLocked(h)
	if err != nil {
		return nil, err
	}
	if !reg.Matches(regs) {
		unlock()
		return nil, ErrNotRegistered
	}
	return unlock, nil
}

func Add(h *home.Folder, reg Registration) error {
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

func Remove(h *home.Folder, name string) (Registration, error) {
	return RemoveWith(h, name, nil)
}

func RemoveWith(h *home.Folder, name string, beforeWrite func() error) (Registration, error) {
	if h == nil {
		return Registration{}, ErrNotRegistered
	}
	regs, unlock, err := loadLocked(h)
	if err != nil {
		return Registration{}, err
	}
	defer unlock()
	for i, reg := range regs {
		if reg.Name == name {
			if beforeWrite != nil {
				if err := beforeWrite(); err != nil {
					return Registration{}, err
				}
			}
			return reg, save(h, slices.Delete(regs, i, i+1))
		}
	}
	return Registration{}, ErrNotRegistered
}

func save(h *home.Folder, regs []Registration) error {
	data, err := json.MarshalIndent(registry{Version: registryVersion, Adapters: regs}, "", "  ")
	if err != nil {
		return err
	}
	return h.WriteFile(registryFile, append(data, '\n'))
}
