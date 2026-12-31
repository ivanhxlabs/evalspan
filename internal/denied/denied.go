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

type Catalog struct {
	All             []string
	Protected       []string
	SignIn          []string
	Skills          []string
	SkillRepos      []string
	SkillRepoSkills map[string][]string
	Agents          []string
	AgentRepos      []string
}

func SkillRepositories(skillPaths []string, realHome string) (map[string][]string, error) {
	if len(skillPaths) == 0 {
		return nil, nil
	}
	if realHome == "" {
		realHome = string(filepath.Separator) + "nonexistent-evalspan-home"
	}
	owners := map[string][]string{}
	for _, s := range skillPaths {
		real, err := home.RealPath(s)
		if err != nil {
			continue
		}
		err = addRepository(real, realHome, func(repoPath string) error {
			if !slices.Contains(owners[repoPath], real) {
				owners[repoPath] = append(owners[repoPath], real)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return owners, nil
}

func Paths(p *plan.Plan, getenv func(string) string) ([]string, error) {
	cat, err := Resolve(p, getenv)
	if err != nil {
		return nil, err
	}
	return cat.All, nil
}

func Resolve(p *plan.Plan, getenv func(string) string) (Catalog, error) {
	return resolve(p, getenv, true)
}

func ResolveForDetection(p *plan.Plan, getenv func(string) string) (Catalog, error) {
	return resolve(p, getenv, false)
}

func resolve(p *plan.Plan, getenv func(string) string, strictSignIn bool) (Catalog, error) {
	realHome, err := home.RealPath(getenv("HOME"))
	if err != nil {
		return Catalog{}, err
	}
	cat := Catalog{SkillRepoSkills: map[string][]string{}}
	addTo := func(dest *[]string) func(string) (string, error) {
		return func(path string) (string, error) {
			real, err := home.RealPath(path)
			if err != nil {
				return "", err
			}
			if within(realHome, real) {
				return "", &HomeError{Path: path}
			}
			if !slices.Contains(cat.All, real) {
				cat.All = append(cat.All, real)
			}
			if dest != nil && !slices.Contains(*dest, real) {
				*dest = append(*dest, real)
			}
			return real, nil
		}
	}
	ignoreReal := func(fn func(string) (string, error)) func(string) error {
		return func(path string) error {
			_, err := fn(path)
			return err
		}
	}
	addProtected := addTo(&cat.Protected)
	addSignIn := ignoreReal(addTo(&cat.SignIn))
	addSkill := addTo(&cat.Skills)
	addSkillRepo := addTo(&cat.SkillRepos)
	addAgent := addTo(&cat.Agents)
	addAgentRepo := ignoreReal(addTo(&cat.AgentRepos))

	addProtectedWithRepo := func(label, path string) error {
		real, err := addProtected(path)
		if err != nil {
			return err
		}
		if err := addRepository(real, realHome, ignoreReal(addProtected)); err != nil {
			return fmt.Errorf("%s %q repository: %w", label, path, err)
		}
		return nil
	}

	if err := addProtectedWithRepo("plan", p.Path); err != nil {
		return Catalog{}, err
	}
	for _, suitePath := range p.SuitePaths() {
		file, err := home.RealPath(suitePath)
		if err != nil {
			return Catalog{}, err
		}
		info, err := os.Lstat(file)
		if err != nil {
			return Catalog{}, err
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
					return Catalog{}, err
				}
				if !within(realHome, linkFolder) {
					toDeny = append(toDeny, linkFolder)
				} else {
					toDeny = append(toDeny, sources...)
				}
			}
		}
		for _, source := range toDeny {
			if err := addProtectedWithRepo("suite", source); err != nil {
				return Catalog{}, err
			}
		}
	}
	for _, f := range p.PrivateFiles {
		if err := addProtectedWithRepo("private file", f); err != nil {
			return Catalog{}, err
		}
	}
	for _, s := range p.SkillPaths() {
		real, err := addSkill(s)
		if err != nil {
			return Catalog{}, err
		}
		err = addRepository(real, realHome, func(repoPath string) error {
			repoReal, err := addSkillRepo(repoPath)
			if err != nil {
				return err
			}
			if !slices.Contains(cat.SkillRepoSkills[repoReal], real) {
				cat.SkillRepoSkills[repoReal] = append(cat.SkillRepoSkills[repoReal], real)
			}
			return nil
		})
		if err != nil {
			return Catalog{}, fmt.Errorf("skill %q repository: %w", s, err)
		}
	}
	for _, a := range p.AgentPaths() {
		real, err := addAgent(a)
		if err != nil {
			return Catalog{}, err
		}
		if err := addRepository(real, realHome, addAgentRepo); err != nil {
			return Catalog{}, fmt.Errorf("agent %q repository: %w", a, err)
		}
	}
	for _, o := range p.OverlayPaths() {
		if err := addProtectedWithRepo("command overlay", o); err != nil {
			return Catalog{}, err
		}
	}
	if _, err := addProtected(filepath.Join(realHome, ".evalspan")); err != nil {
		return Catalog{}, err
	}
	if dir := getenv(home.EnvVar); filepath.IsAbs(dir) {
		if _, err := addProtected(dir); err != nil {
			return Catalog{}, err
		}
	}
	folders := slices.Clone(harnessFolders)
	if runtime.GOOS == "darwin" {
		folders = append(folders, "Library/Keychains")
	}
	for _, rel := range folders {
		if err := addExisting(addSignIn, filepath.Join(realHome, rel)); err != nil && strictSignIn {
			return Catalog{}, err
		}
	}
	for _, name := range harnessHomes {
		if dir := getenv(name); filepath.IsAbs(dir) {
			if err := addExisting(addSignIn, dir); err != nil && strictSignIn {
				return Catalog{}, err
			}
		}
	}
	return cat, nil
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
