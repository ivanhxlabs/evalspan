package denied

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/fileio"
	"github.com/ivanhxlabs/evalspan/internal/home"
)

func addRepository(path, realHome string, add func(string) error) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		path = filepath.Dir(path)
	}
	seenGitDirs := map[string]bool{}
	for cur := path; ; cur = filepath.Dir(cur) {
		gitEntry := filepath.Join(cur, ".git")
		if _, err := os.Lstat(gitEntry); err == nil {
			if err := addGitAt(cur, gitEntry, realHome, add, seenGitDirs); err != nil {
				return err
			}
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if filepath.Dir(cur) == cur {
			break
		}
	}
	return nil
}

func addGitAt(rootDir, gitEntry, realHome string, add func(string) error, seenGitDirs map[string]bool) error {
	addRoot := func(root string) error {
		if within(realHome, root) {
			return nil
		}
		return add(root)
	}
	if err := addRoot(rootDir); err != nil {
		return err
	}
	realGitEntry, err := home.RealPath(gitEntry)
	if err != nil {
		return err
	}
	if err := add(realGitEntry); err != nil {
		return err
	}
	info, err := os.Lstat(realGitEntry)
	if err != nil {
		return err
	}
	gitDir := realGitEntry
	if !info.IsDir() {
		gitDir, err = gitPointer(realGitEntry, "gitdir: ")
		if err != nil {
			return err
		}
		if err := add(gitDir); err != nil {
			return err
		}
	}
	return addGitDir(gitDir, realHome, add, addRoot, seenGitDirs)
}

func addGitDir(gitDir, realHome string, add, addRoot func(string) error, seenGitDirs map[string]bool) error {
	if seenGitDirs[gitDir] {
		return nil
	}
	seenGitDirs[gitDir] = true
	commonDir := gitDir
	common := filepath.Join(gitDir, "commondir")
	if _, err := os.Lstat(common); err == nil {
		commonDir, err = gitPointer(common, "")
		if err != nil {
			return err
		}
		if err := add(commonDir); err != nil {
			return err
		}
		if filepath.Base(commonDir) == ".git" {
			if err := addRoot(filepath.Dir(commonDir)); err != nil {
				return err
			}
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if worktree, err := gitConfigWorktree(filepath.Join(commonDir, "config")); err != nil {
		return err
	} else if worktree != "" {
		if err := addRoot(worktree); err != nil {
			return err
		}
	}
	if err := addWorktrees(commonDir, addRoot); err != nil {
		return err
	}
	for ancestor := filepath.Dir(commonDir); filepath.Dir(ancestor) != ancestor; ancestor = filepath.Dir(ancestor) {
		if isGitMetadataDir(ancestor) {
			if err := add(ancestor); err != nil {
				return err
			}
			if filepath.Base(ancestor) == ".git" {
				if err := addRoot(filepath.Dir(ancestor)); err != nil {
					return err
				}
			}
			if err := addGitDir(ancestor, realHome, add, addRoot, seenGitDirs); err != nil {
				return err
			}
		}
	}
	return nil
}

func isGitMetadataDir(dir string) bool {
	for _, name := range []string{"HEAD", "objects", "refs"} {
		if _, err := os.Lstat(filepath.Join(dir, name)); err != nil {
			return false
		}
	}
	return true
}

func addWorktrees(commonDir string, addRoot func(string) error) error {
	worktrees := filepath.Join(commonDir, "worktrees")
	entries, err := os.ReadDir(worktrees)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		file, err := gitPointer(filepath.Join(worktrees, entry.Name(), "gitdir"), "")
		if err != nil {
			return err
		}
		if err := addRoot(filepath.Dir(file)); err != nil {
			return err
		}
	}
	return nil
}

func gitConfigWorktree(configPath string) (string, error) {
	f, err := fileio.OpenRegularPath(configPath)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	const limit = 64 << 10
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err := errors.Join(err, f.Close()); err != nil {
		return "", err
	}
	if len(data) > limit {
		return "", fmt.Errorf("git config %q exceeds %d bytes", configPath, limit)
	}
	inCore := false
	for line := range strings.Lines(string(data)) {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, ";") {
			continue
		}
		if strings.HasPrefix(trimmed, "[") {
			end := strings.IndexByte(trimmed, ']')
			if end > 0 {
				section := strings.TrimSpace(trimmed[1:end])
				inCore = strings.EqualFold(section, "core")
			}
			continue
		}
		if !inCore {
			continue
		}
		key, val, ok := strings.Cut(trimmed, "=")
		if !ok || !strings.EqualFold(strings.TrimSpace(key), "worktree") {
			continue
		}
		target := strings.TrimSpace(val)
		if len(target) >= 2 && target[0] == '"' && target[len(target)-1] == '"' {
			target = target[1 : len(target)-1]
		}
		if target == "" || strings.ContainsRune(target, 0) {
			return "", nil
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(configPath), target)
		}
		return home.RealPath(target)
	}
	return "", nil
}

func gitPointer(path, prefix string) (string, error) {
	f, err := fileio.OpenRegularPath(path)
	if err != nil {
		return "", err
	}
	const limit = 64 << 10
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err := errors.Join(err, f.Close()); err != nil {
		return "", err
	}
	target, ok := strings.CutPrefix(strings.TrimRight(string(data), "\r\n"), prefix)
	if !ok || target == "" || len(data) > limit || strings.ContainsAny(target, "\x00\r\n") {
		return "", fmt.Errorf("invalid Git pointer %q", path)
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(path), target)
	}
	return home.RealPath(target)
}
