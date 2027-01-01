package trial

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/ivanhxlabs/evalspan/internal/fileio"
	"github.com/ivanhxlabs/evalspan/internal/plan"
)

const (
	DefaultSkillsSubdir = "s/skills"
	CodexSkillsSubdir   = "home/.agents/skills"
)

type StagedSkill struct {
	Name            string   `json:"name"`
	FrontmatterName string   `json:"frontmatterName,omitempty"`
	Dir             string   `json:"path"`
	Use             string   `json:"use,omitempty"`
	Files           []string `json:"files"`
	SHA256          string   `json:"sha256"`
}

func (f *Folders) StageSkills(skills []plan.Skill, subdir string) ([]StagedSkill, error) {
	return f.stageSkills(skills, subdir, func(skill plan.Skill, visit func(string, io.Reader, fs.FileMode) error) error {
		return skill.Walk(func(rel string, src *os.File, mode fs.FileMode) error { return visit(rel, src, mode) })
	})
}

func (f *Folders) stageSkills(skills []plan.Skill, subdir string, walk func(plan.Skill, func(string, io.Reader, fs.FileMode) error) error) ([]StagedSkill, error) {
	if len(skills) == 0 {
		return nil, nil
	}
	if err := f.verify(); err != nil {
		return nil, err
	}
	if err := f.root.MkdirAll(subdir, 0o700); err != nil {
		return nil, fmt.Errorf("create staged skills folder: %w", err)
	}
	baseRoot, err := f.root.OpenRoot(subdir)
	if err != nil {
		return nil, fmt.Errorf("open staged skills folder: %w", err)
	}
	defer func() { _ = baseRoot.Close() }()
	basePath := filepath.Join(f.Root, filepath.FromSlash(subdir))
	if err := fileio.VerifyDirectory(basePath, baseRoot); err != nil {
		return nil, err
	}

	staged := make([]StagedSkill, 0, len(skills))
	for _, skill := range skills {
		if err := baseRoot.Mkdir(skill.Name, 0o700); err != nil {
			return nil, fmt.Errorf("stage skill %q: %w", skill.Name, err)
		}
		skillRoot, err := baseRoot.OpenRoot(skill.Name)
		if err != nil {
			return nil, fmt.Errorf("open staged skill %q: %w", skill.Name, err)
		}
		stageErr := walk(skill, func(rel string, src io.Reader, mode fs.FileMode) error {
			if dir := filepath.Dir(rel); dir != "." {
				if err := skillRoot.MkdirAll(dir, 0o700); err != nil {
					return err
				}
			}
			perm := fs.FileMode(0o600)
			if mode&0o111 != 0 {
				perm = 0o700
			}
			dst, err := skillRoot.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
			if err != nil {
				return err
			}
			n, copyErr := io.Copy(dst, io.LimitReader(src, fileio.MaxWorkspaceFileSize+1))
			if copyErr == nil && n > fileio.MaxWorkspaceFileSize {
				copyErr = fmt.Errorf("file %q exceeds %d bytes", rel, fileio.MaxWorkspaceFileSize)
			}
			return errors.Join(copyErr, dst.Close())
		})
		closeErr := skillRoot.Close()
		if err := errors.Join(stageErr, closeErr); err != nil {
			return nil, fmt.Errorf("stage skill %q: %w", skill.Name, err)
		}
		staged = append(staged, StagedSkill{
			Name:            skill.Name,
			FrontmatterName: skill.FrontmatterName,
			Dir:             filepath.Join(basePath, skill.Name),
			Use:             skill.Use,
			Files:           slices.Clone(skill.Included),
			SHA256:          skill.SHA256,
		})
	}
	if err := f.VerifyStagedSkills(skills, subdir); err != nil {
		return nil, err
	}
	return staged, nil
}

func (f *Folders) VerifyStagedSkills(skills []plan.Skill, subdir string) error {
	if err := f.verify(); err != nil {
		return err
	}
	if len(skills) == 0 && subdir != CodexSkillsSubdir {
		info, err := f.root.Lstat(subdir)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("unexpected entry at %q in the trial folder", subdir)
		}
		baseRoot, err := f.root.OpenRoot(subdir)
		if err != nil {
			return fmt.Errorf("verify staged skills: %w", err)
		}
		defer func() { _ = baseRoot.Close() }()
		return verifyOnlyEntries(filepath.Join(f.Root, filepath.FromSlash(subdir)), baseRoot, nil, "staged skills folder")
	}
	if len(skills) == 0 {
		for _, path := range []string{".agents", ".agents/skills"} {
			info, err := f.home.Lstat(path)
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if err != nil {
				return err
			}
			if !info.IsDir() {
				return fmt.Errorf("unexpected entry at %q in the trial home", path)
			}
		}
	}
	if subdir == DefaultSkillsSubdir {
		sRoot, err := f.root.OpenRoot("s")
		if err != nil {
			return fmt.Errorf("verify staged skills parent: %w", err)
		}
		sPath := filepath.Join(f.Root, "s")
		parentErr := verifyOnlyEntries(sPath, sRoot, []string{"skills"}, "staged skills parent")
		if err := errors.Join(parentErr, sRoot.Close()); err != nil {
			return err
		}
	}
	if subdir == CodexSkillsSubdir {
		agentsRoot, err := f.home.OpenRoot(".agents")
		if err != nil {
			return fmt.Errorf("verify staged skills parent: %w", err)
		}
		agentsPath := filepath.Join(f.Home, ".agents")
		parentErr := verifyOnlyEntries(agentsPath, agentsRoot, []string{"skills"}, "staged skills parent")
		if err := errors.Join(parentErr, agentsRoot.Close()); err != nil {
			return err
		}
	}
	baseRoot, err := f.root.OpenRoot(subdir)
	if err != nil {
		return fmt.Errorf("verify staged skills: %w", err)
	}
	defer func() { _ = baseRoot.Close() }()
	basePath := filepath.Join(f.Root, filepath.FromSlash(subdir))
	expectedNames := make([]string, 0, len(skills))
	for _, skill := range skills {
		expectedNames = append(expectedNames, skill.Name)
	}
	if err := verifyOnlyEntries(basePath, baseRoot, expectedNames, "staged skills folder"); err != nil {
		return err
	}

	for _, skill := range skills {
		skillRoot, err := baseRoot.OpenRoot(skill.Name)
		if err != nil {
			return fmt.Errorf("staged skill %q couldn't be read back: %w", skill.Name, err)
		}
		verifyErr := verifyOneStagedSkill(filepath.Join(basePath, skill.Name), skillRoot, skill)
		if err := errors.Join(verifyErr, skillRoot.Close()); err != nil {
			return err
		}
	}
	return nil
}

func verifyOnlyEntries(dirPath string, root *os.Root, want []string, label string) error {
	if err := fileio.VerifyDirectory(dirPath, root); err != nil {
		return err
	}
	info, err := root.Stat(".")
	if err != nil {
		return err
	}
	if info.Mode() != fs.ModeDir|0o700 {
		return fmt.Errorf("%s must have mode 0700", label)
	}
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return fmt.Errorf("read %s: %w", label, err)
	}
	got := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			return fmt.Errorf("%s holds unexpected entry %q", label, e.Name())
		}
		got = append(got, e.Name())
	}
	expected := slices.Clone(want)
	slices.Sort(expected)
	slices.Sort(got)
	if !slices.Equal(got, expected) {
		return fmt.Errorf("%s entries %v don't match expected %v", label, got, expected)
	}
	return nil
}

func verifyOneStagedSkill(skillPath string, skillRoot *os.Root, expected plan.Skill) error {
	if err := fileio.VerifyDirectory(skillPath, skillRoot); err != nil {
		return fmt.Errorf("staged skill %q: %w", expected.Name, err)
	}
	allowedDirs := map[string]bool{".": true}
	for _, rel := range expected.Included {
		parts := strings.Split(rel, "/")
		for i := 1; i < len(parts); i++ {
			allowedDirs[strings.Join(parts[:i], "/")] = true
		}
	}
	var found []plan.SkillFile
	var foundRels []string
	err := fs.WalkDir(skillRoot.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if !allowedDirs[p] {
				return fmt.Errorf("staged skill %q holds unexpected folder %q", expected.Name, p)
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			if info.Mode() != fs.ModeDir|0o700 {
				return fmt.Errorf("folder %q must have mode 0700", p)
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("staged skill %q holds %q, which isn't a regular file", expected.Name, p)
		}
		file, err := fileio.OpenRegular(skillRoot, p)
		if err != nil {
			return err
		}
		defer func() { _ = file.Close() }()
		info, err := file.Stat()
		if err != nil {
			return err
		}
		if info.Mode() != 0o600 && info.Mode() != 0o700 {
			return fmt.Errorf("file %q must have mode 0600 or 0700", p)
		}
		if st, ok := info.Sys().(*syscall.Stat_t); ok && st.Nlink != 1 {
			return fmt.Errorf("staged skill %q file %q must have exactly one hard link", expected.Name, p)
		}
		data, err := io.ReadAll(io.LimitReader(file, fileio.MaxWorkspaceFileSize+1))
		if err != nil {
			return err
		}
		if len(data) > fileio.MaxWorkspaceFileSize {
			return fmt.Errorf("staged skill %q file %q exceeds %d bytes", expected.Name, p, fileio.MaxWorkspaceFileSize)
		}
		sum := sha256.Sum256(data)
		foundRels = append(foundRels, p)
		found = append(found, plan.SkillFile{
			Rel:    p,
			SHA256: hex.EncodeToString(sum[:]),
			Exec:   info.Mode() == 0o700,
			Size:   int64(len(data)),
		})
		return nil
	})
	if err != nil {
		return fmt.Errorf("staged skill %q read-back failed: %w", expected.Name, err)
	}
	wantRels := slices.Clone(expected.Included)
	slices.Sort(wantRels)
	slices.Sort(foundRels)
	if !slices.Equal(foundRels, wantRels) {
		return fmt.Errorf("staged skill %q files %v don't match expected %v", expected.Name, foundRels, wantRels)
	}
	gotSHA := plan.ComputeSkillFingerprint(found)
	if gotSHA != expected.SHA256 {
		return fmt.Errorf("staged skill %q fingerprint %s doesn't match previewed %s (the skill changed after preview or the staged copy didn't match)", expected.Name, gotSHA, expected.SHA256)
	}
	if expected.PinnedSHA256 != "" && gotSHA != expected.PinnedSHA256 {
		return fmt.Errorf("staged skill %q fingerprint %s doesn't match pinned sha256 %s", expected.Name, gotSHA, expected.PinnedSHA256)
	}
	return nil
}

func (f *Folders) StageCheckSkill(name string, content []byte) ([]StagedSkill, error) {
	if err := f.verify(); err != nil {
		return nil, err
	}
	if err := f.root.Mkdir("s", 0o700); err != nil {
		return nil, fmt.Errorf("create staged skills parent: %w", err)
	}
	sum := sha256.Sum256(content)
	fingerprint := plan.ComputeSkillFingerprint([]plan.SkillFile{{Rel: "SKILL.md", SHA256: hex.EncodeToString(sum[:]), Size: int64(len(content))}})
	skill := plan.Skill{Name: name, FrontmatterName: name, Included: []string{"SKILL.md"}, SHA256: fingerprint}
	return f.stageSkills([]plan.Skill{skill}, DefaultSkillsSubdir, func(_ plan.Skill, visit func(string, io.Reader, fs.FileMode) error) error {
		return visit("SKILL.md", bytes.NewReader(content), 0o600)
	})
}

func (f *Folders) WriteCheckAgents(content []byte) (string, error) {
	if err := f.verify(); err != nil {
		return "", err
	}
	const name = "agents.json"
	file, err := f.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", fmt.Errorf("create check agents file: %w", err)
	}
	_, writeErr := file.Write(content)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return "", err
	}
	if err := f.verify(); err != nil {
		return "", err
	}
	return filepath.Join(f.Root, name), nil
}
