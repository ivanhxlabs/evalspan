package denied

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/home"
	"github.com/ivanhxlabs/evalspan/internal/plan"
)

var harnessFolders = []string{".claude", ".claude.json", ".codex", ".pi"}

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
		if !slices.Contains(out, real) {
			out = append(out, real)
		}
		return nil
	}
	if err := add(p.Path); err != nil {
		return nil, err
	}
	for _, s := range p.Suites {
		folder, err := home.RealPath(filepath.Dir(s.Path))
		if err != nil {
			return nil, err
		}
		if within(realHome, folder) {
			folder = s.Path
		}
		if err := add(folder); err != nil {
			return nil, err
		}
	}
	for _, f := range p.PrivateFiles {
		if err := add(f); err != nil {
			return nil, err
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
	if dir := getenv("CODEX_HOME"); filepath.IsAbs(dir) {
		if err := addExisting(add, dir); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func addExisting(add func(string) error, path string) error {
	if _, err := os.Lstat(path); err != nil {
		return nil
	}
	return add(path)
}

func within(folder, path string) bool {
	return folder == path || strings.HasPrefix(folder, strings.TrimSuffix(path, "/")+"/")
}
