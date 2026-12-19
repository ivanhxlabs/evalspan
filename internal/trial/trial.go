package trial

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/ivanhxlabs/evalspan/internal/plan"
)

var hiddenWords = []string{"evalspan", "trial", "eval"}

type Folders struct {
	Root      string
	Home      string
	Workspace string
	before    map[string]bool
}

func Build(c plan.Case, getenv func(string) string) (*Folders, error) {
	base := getenv("TMPDIR")
	if base == "" || !filepath.IsAbs(base) || mentionsEvaluation(base) {
		base = "/tmp"
	}
	root, err := os.MkdirTemp(base, "")
	if err != nil {
		return nil, fmt.Errorf("can't create the trial's folders: %w", err)
	}
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	f := &Folders{Root: root, Home: filepath.Join(root, "home"), Workspace: filepath.Join(root, "work")}
	for _, dir := range []string{f.Home, f.Workspace} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			f.Remove()
			return nil, err
		}
	}
	for _, in := range c.Inputs {
		if err := copyInput(in, f.Workspace); err != nil {
			f.Remove()
			return nil, fmt.Errorf("can't copy input %q into the workspace: %w", in.Entry, err)
		}
	}
	return f, nil
}

func mentionsEvaluation(p string) bool {
	lower := strings.ToLower(p)
	for _, w := range hiddenWords {
		if strings.Contains(lower, w) {
			return true
		}
	}
	return false
}

func (f *Folders) Remove() {
	if root, err := os.OpenRoot(f.Root); err == nil {
		_ = fs.WalkDir(root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
			if err == nil && d.IsDir() {
				_ = root.Chmod(p, 0o700)
			}
			return nil
		})
		_ = root.Close()
	}
	_ = os.RemoveAll(f.Root)
}

func copyInput(in plan.Input, workspace string) error {
	src, err := os.OpenRoot(in.Root)
	if err != nil {
		return err
	}
	defer func() { _ = src.Close() }()
	dst, err := os.OpenRoot(workspace)
	if err != nil {
		return err
	}
	defer func() { _ = dst.Close() }()
	entry, to := filepath.FromSlash(in.Entry), filepath.FromSlash(in.To)
	if err := dst.MkdirAll(filepath.Dir(to), 0o700); err != nil {
		return err
	}
	info, err := src.Stat(entry)
	if err != nil {
		return err
	}
	if info.IsDir() != in.Dir {
		return fmt.Errorf("%s changed between a file and a folder after the preview", in.Entry)
	}
	if !in.Dir {
		return copyFile(src, entry, dst, to)
	}
	return fs.WalkDir(src.FS(), filepath.ToSlash(entry), func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(entry, filepath.FromSlash(p))
		if err != nil {
			return err
		}
		target := filepath.Join(to, rel)
		switch {
		case d.IsDir():
			return dst.MkdirAll(target, 0o700)
		case d.Type().IsRegular():
			return copyFile(src, filepath.FromSlash(p), dst, target)
		default:
			return fmt.Errorf("%s is neither a file nor a folder", p)
		}
	})
}

func copyFile(src *os.Root, from string, dst *os.Root, to string) error {
	in, err := src.Open(from)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s isn't a regular file", from)
	}
	out, err := dst.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm()&0o700|0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

const MaxSetupOutput = 1 << 20

type SetupOutput struct {
	Bytes     []byte
	Truncated bool
}

func (f *Folders) RunSetup(s *plan.Setup, getenv func(string) string) (SetupOutput, error) {
	if s == nil {
		return SetupOutput{}, nil
	}
	if err := s.Recheck(); err != nil {
		return SetupOutput{}, fmt.Errorf("setup script %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), plan.SetupLimit)
	defer cancel()
	cmd := exec.Command("/bin/bash", s.Path) //nolint:gosec // G204: the setup script the case names, which the maintainer confirmed in the preview.
	cmd.Dir = f.Workspace
	cmd.Env = []string{"HOME=" + f.Home, "TMPDIR=" + f.Root, "TERM=dumb", "PATH=" + getenv("PATH")}
	cmd.Stdin = nil
	out := &capped{limit: MaxSetupOutput}
	cmd.Stdout, cmd.Stderr = out, out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Start(); err != nil {
		return SetupOutput{}, fmt.Errorf("setup script %s couldn't start: %w", s.Entry, err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var waitErr error
	timedOut := false
	select {
	case waitErr = <-done:
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	case <-ctx.Done():
		timedOut = true
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		waitErr = <-done
	}
	result := SetupOutput{Bytes: out.buf.Bytes(), Truncated: out.overflow}
	var exitErr *exec.ExitError
	switch {
	case timedOut:
		return result, fmt.Errorf("setup script %s didn't finish within %d seconds", s.Entry, int(plan.SetupLimit.Seconds()))
	case errors.As(waitErr, &exitErr):
		return result, fmt.Errorf("setup script %s exited with status %d", s.Entry, exitErr.ExitCode())
	case waitErr != nil && !errors.Is(waitErr, exec.ErrWaitDelay):
		return result, fmt.Errorf("setup script %s failed: %w", s.Entry, waitErr)
	}
	return result, nil
}

func (f *Folders) Before() error {
	files, err := f.list()
	if err != nil {
		return err
	}
	f.before = map[string]bool{}
	for _, p := range files {
		f.before[p] = true
	}
	return nil
}

func (f *Folders) Created() ([]string, error) {
	files, err := f.list()
	if err != nil {
		return nil, err
	}
	created := []string{}
	for _, p := range files {
		if !f.before[p] {
			created = append(created, p)
		}
	}
	return created, nil
}

func (f *Folders) list() ([]string, error) {
	var files []string
	err := filepath.WalkDir(f.Workspace, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(f.Workspace, p)
		if err != nil {
			return err
		}
		files = append(files, filepath.ToSlash(rel))
		return nil
	})
	slices.Sort(files)
	return files, err
}

type capped struct {
	buf      bytes.Buffer
	limit    int
	overflow bool
}

func (c *capped) Write(p []byte) (int, error) {
	room := c.limit - c.buf.Len()
	if len(p) > room {
		c.overflow = true
	}
	if room > 0 {
		c.buf.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}
