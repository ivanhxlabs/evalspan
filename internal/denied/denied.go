package denied

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/home"
	"github.com/ivanhxlabs/evalspan/internal/plan"
)

var harnessFolders = []string{".claude", ".claude.json", ".codex", ".pi"}

var harnessHomes = []string{"CLAUDE_CONFIG_DIR", "CODEX_HOME", "PI_CODING_AGENT_DIR"}

type HomeError struct{ Path string }

func (e *HomeError) Error() string {
	return fmt.Sprintf("%s resolves to your home or a folder holding it, and a trial is never denied your whole home; name the files inside it instead", e.Path)
}

func Paths(p *plan.Plan, getenv func(string) string) ([]string, error) {
	realHome, err := home.RealPath(getenv("HOME"))
	if err != nil {
		return nil, err
	}
	var out []string
	add := func(path string) error {
		real, err := home.RealPath(path)
		if err != nil {
			return err
		}
		if within(realHome, real) {
			return &HomeError{Path: path}
		}
		if !slices.Contains(out, real) {
			out = append(out, real)
		}
		return nil
	}
	if err := add(p.Path); err != nil {
		return nil, err
	}
	for _, suitePath := range p.SuitePaths() {
		file, err := home.RealPath(suitePath)
		if err != nil {
			return nil, err
		}
		info, err := os.Lstat(file)
		if err != nil {
			return nil, err
		}
		sources := p.SuiteExtraPaths(suitePath)
		var toDeny []string
		if info.IsDir() {
			if !within(realHome, file) {
				toDeny = []string{file}
			} else if len(sources) > 0 {
				toDeny = sources
			} else {
				toDeny = []string{file}
			}
		} else {
			fileFolder := filepath.Dir(file)
			if !within(realHome, fileFolder) {
				toDeny = append(toDeny, fileFolder)
			} else {
				toDeny = append(toDeny, file)
			}
			if len(sources) > 0 {
				linkFolder, err := home.RealPath(filepath.Dir(suitePath))
				if err != nil {
					return nil, err
				}
				if !within(realHome, linkFolder) {
					toDeny = append(toDeny, linkFolder)
				} else {
					toDeny = append(toDeny, sources...)
				}
			}
		}
		for _, source := range toDeny {
			if err := add(source); err != nil {
				return nil, err
			}
		}
	}
	for _, f := range p.PrivateFiles {
		if err := add(f); err != nil {
			return nil, err
		}
	}
	for _, s := range p.SkillPaths() {
		if err := add(s); err != nil {
			return nil, err
		}
	}
	for _, a := range p.AgentPaths() {
		if err := add(a); err != nil {
			return nil, err
		}
	}
	for _, o := range p.OverlayPaths() {
		if err := add(o); err != nil {
			return nil, err
		}
		if err := addOverlayRepository(o, realHome, add); err != nil {
			return nil, fmt.Errorf("command overlay %q repository: %w", o, err)
		}
	}
	if err := add(filepath.Join(realHome, ".evalspan")); err != nil {
		return nil, err
	}
	if dir := getenv(home.EnvVar); filepath.IsAbs(dir) {
		if err := add(dir); err != nil {
			return nil, err
		}
	}
	folders := slices.Clone(harnessFolders)
	if runtime.GOOS == "darwin" {
		folders = append(folders, "Library/Keychains")
	}
	for _, rel := range folders {
		if err := addExisting(add, filepath.Join(realHome, rel)); err != nil {
			return nil, err
		}
	}
	for _, name := range harnessHomes {
		if dir := getenv(name); filepath.IsAbs(dir) {
			if err := addExisting(add, dir); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

func addExisting(add func(string) error, path string) error {
	if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	return add(path)
}

func within(folder, path string) bool {
	return folder == path || strings.HasPrefix(folder, strings.TrimSuffix(path, "/")+"/")
}
