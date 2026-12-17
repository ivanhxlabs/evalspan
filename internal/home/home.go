// Package home finds EvalSpan's own folder and keeps what EvalSpan writes
// there private: folders 0700 and files 0600, whatever the umask.
//
// The folder is ~/.evalspan, or the folder EVALSPAN_HOME names. It holds
// everything EvalSpan saves, adapter registrations included, and is never
// inside a Git repository.
package home

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// EnvVar is the variable that moves EvalSpan's folder.
const EnvVar = "EVALSPAN_HOME"

const (
	dirMode  fs.FileMode = 0o700
	fileMode fs.FileMode = 0o600
)

// InRepositoryError means the folder is inside a Git repository.
type InRepositoryError struct {
	Dir        string // EvalSpan's folder
	Repository string // the folder that holds .git
}

func (e *InRepositoryError) Error() string {
	return fmt.Sprintf("EvalSpan's folder %s is inside the Git repository at %s", e.Dir, e.Repository)
}

// RelativeError means EVALSPAN_HOME isn't an absolute path.
type RelativeError struct{ Value string }

func (e *RelativeError) Error() string {
	return fmt.Sprintf("%s must be an absolute path, not %q", EnvVar, e.Value)
}

// Home is EvalSpan's folder.
type Home struct {
	Dir string
}

// Resolve finds EvalSpan's folder from the environment without creating it.
func Resolve(getenv func(string) string) (Home, error) {
	dir := getenv(EnvVar)
	if dir != "" {
		if !filepath.IsAbs(dir) {
			return Home{}, &RelativeError{Value: dir}
		}
	} else {
		maintainerHome := getenv("HOME")
		if maintainerHome == "" || !filepath.IsAbs(maintainerHome) {
			return Home{}, errors.New("HOME isn't set to an absolute path, so EvalSpan can't find its folder")
		}
		dir = maintainerHome + "/.evalspan"
	}
	real, err := realPath(dir)
	if err != nil {
		return Home{}, err
	}
	// Refuse both a project-controlled link and a destination in a project.
	candidates := []string{real}
	if given := filepath.Clean(dir); given != real {
		candidates = append(candidates, given)
	}
	for _, start := range candidates {
		for p := start; ; p = filepath.Dir(p) {
			// A .git folder, or a .git file in a worktree or submodule. When
			// p is a file, it holds no repository.
			if _, err := os.Lstat(filepath.Join(p, ".git")); err == nil {
				return Home{}, &InRepositoryError{Dir: dir, Repository: p}
			} else if !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, unix.ENOTDIR) {
				return Home{}, err
			}
			if filepath.Dir(p) == p {
				break
			}
		}
	}
	return Home{Dir: real}, nil
}

// realPath resolves every link in path, one component at a time, so that a
// link is followed even when its target doesn't exist yet.
func realPath(path string) (string, error) {
	parts := strings.Split(path, "/")
	cur := "/"
	for hops := 0; len(parts) > 0; {
		part := parts[0]
		parts = parts[1:]
		if part == "" || part == "." {
			continue
		}
		// Resolve links before processing any following .., including in
		// the link target. A missing directory can't be traversed with .. .
		next := cur + "/" + part
		info, err := os.Lstat(next)
		if errors.Is(err, fs.ErrNotExist) && part != ".." {
			cur = filepath.Clean(next)
			continue
		}
		if err != nil {
			return "", err
		}
		if info.Mode()&fs.ModeSymlink == 0 {
			cur = filepath.Clean(next)
			continue
		}
		if hops++; hops > 40 {
			return "", &os.PathError{Op: "resolve", Path: path, Err: unix.ELOOP}
		}
		target, err := os.Readlink(next)
		if err != nil {
			return "", err
		}
		if filepath.IsAbs(target) {
			cur = "/"
		}
		parts = append(strings.Split(target, "/"), parts...)
	}
	return cur, nil
}

// Check reports an error when the folder exists but can't be used, or
// can't exist because a parent isn't a folder. A missing folder is fine.
func (h Home) Check() error {
	info, err := os.Stat(h.Dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return err
	case !info.IsDir():
		return fmt.Errorf("%s isn't a folder", h.Dir)
	}
	return nil
}

// Ensure creates the folder if needed and makes it private.
func (h Home) Ensure() error {
	if err := os.MkdirAll(h.Dir, dirMode); err != nil {
		return err
	}
	return os.Chmod(h.Dir, dirMode) //nolint:gosec // G302: a folder needs 0700 to be opened
}

// Path returns a path inside the folder.
func (h Home) Path(elem ...string) string {
	return filepath.Join(append([]string{h.Dir}, elem...)...)
}

// WriteFile replaces a file in the folder in one step, readable only by the
// maintainer. A crash leaves either the old file or the new one.
func (h Home) WriteFile(name string, data []byte) (err error) {
	tmp, err := os.CreateTemp(h.Dir, "."+name+".*.tmp")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(tmp.Name())
		}
	}()
	if err := tmp.Chmod(fileMode); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), h.Path(name))
}

// Lock holds an exclusive lock on the folder until unlock is called. The
// operating system releases it if the process dies.
func (h Home) Lock() (unlock func(), err error) {
	f, err := os.Open(h.Dir)
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("lock %s: %w", h.Dir, err)
	}
	return func() {
		_ = unix.Flock(int(f.Fd()), unix.LOCK_UN)
		_ = f.Close()
	}, nil
}
