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

func addOverlayRepository(path, realHome string, add func(string) error) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		path = filepath.Dir(path)
	}
	var git string
	for ; ; path = filepath.Dir(path) {
		git = filepath.Join(path, ".git")
		info, err = os.Lstat(git)
		if !errors.Is(err, fs.ErrNotExist) {
			break
		}
		if filepath.Dir(path) == path {
			return nil
		}
	}
	if err != nil {
		return err
	}
	addRoot := func(root string) error {
		if within(realHome, root) {
			return nil
		}
		return add(root)
	}
	if err := addRoot(path); err != nil {
		return err
	}
	if err := add(git); err != nil {
		return err
	}
	if !info.IsDir() {
		git, err = gitPointer(git, "gitdir: ")
		if err != nil {
			return err
		}
		if err := add(git); err != nil {
			return err
		}
	}
	common := filepath.Join(git, "commondir")
	if _, err := os.Lstat(common); err == nil {
		git, err = gitPointer(common, "")
		if err != nil {
			return err
		}
		if err := add(git); err != nil {
			return err
		}
		if filepath.Base(git) == ".git" {
			if err := addRoot(filepath.Dir(git)); err != nil {
				return err
			}
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	worktrees := filepath.Join(git, "worktrees")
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
