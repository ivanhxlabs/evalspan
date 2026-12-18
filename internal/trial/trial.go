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
	dest := filepath.Join(workspace, filepath.FromSlash(in.To))
	if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
		return err
	}
	if !in.Dir {
		return copyFile(in.From, dest)
	}
	return filepath.WalkDir(in.From, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(in.From, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dest, rel)
		switch {
		case d.IsDir():
			return os.MkdirAll(target, 0o700)
		case d.Type().IsRegular():
			return copyFile(p, target)
		default:
			return fmt.Errorf("%s is neither a file nor a folder", rel)
		}
	})
}

func copyFile(from, to string) error {
	src, err := os.Open(from) //nolint:gosec // G304: copying an input the case lists, checked to sit in the suite's folder.
	if err != nil {
		return err
	}
	defer func() { _ = src.Close() }()
	info, err := src.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s isn't a regular file", from)
	}
	dst, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm()&0o700|0o600) //nolint:gosec // G304: the destination is inside the trial's new workspace.
	if err != nil {
		return err
	}
	if _, err := io.Copy(dst, src); err != nil {
		_ = dst.Close()
		return err
	}
	return dst.Close()
}

const maxSetupOutput = 1 << 20

type SetupError struct {
	Message string
	Output  []byte
}

func (e *SetupError) Error() string { return e.Message }

func (f *Folders) RunSetup(s *plan.Setup, getenv func(string) string) ([]byte, error) {
	if s == nil {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), plan.SetupLimit)
	defer cancel()
	cmd := exec.Command("/bin/bash", s.Path) //nolint:gosec // G204: the setup script the case names, which the maintainer confirmed in the preview.
	cmd.Dir = f.Workspace
	cmd.Env = []string{"HOME=" + f.Home, "TMPDIR=" + f.Root, "TERM=dumb", "PATH=" + getenv("PATH")}
	for _, k := range []string{"LANG", "LC_ALL", "LC_CTYPE", "USER", "LOGNAME", "TZ"} {
		if v := getenv(k); v != "" {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
	}
	cmd.Stdin = nil
	out := &capped{limit: maxSetupOutput}
	cmd.Stdout, cmd.Stderr = out, out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Start(); err != nil {
		return nil, &SetupError{Message: fmt.Sprintf("setup script %s couldn't start: %v", s.Entry, err)}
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
	var exitErr *exec.ExitError
	switch {
	case timedOut:
		return out.buf.Bytes(), &SetupError{Message: fmt.Sprintf("setup script %s didn't finish within %d seconds", s.Entry, int(plan.SetupLimit.Seconds())), Output: out.buf.Bytes()}
	case errors.As(waitErr, &exitErr):
		return out.buf.Bytes(), &SetupError{Message: fmt.Sprintf("setup script %s exited with status %d", s.Entry, exitErr.ExitCode()), Output: out.buf.Bytes()}
	case waitErr != nil && !errors.Is(waitErr, exec.ErrWaitDelay):
		return out.buf.Bytes(), &SetupError{Message: fmt.Sprintf("setup script %s failed: %v", s.Entry, waitErr), Output: out.buf.Bytes()}
	}
	return out.buf.Bytes(), nil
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
	buf   bytes.Buffer
	limit int
}

func (c *capped) Write(p []byte) (int, error) {
	if room := c.limit - c.buf.Len(); room > 0 {
		c.buf.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}
