package harness

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/ivanhxlabs/evalspan/internal/capture"
	"github.com/ivanhxlabs/evalspan/internal/fileio"
)

const StatusTimeout = 30 * time.Second

const MaxCommandOutput = 1 << 20

type Problem struct {
	Code    string
	Message string
}

func (p *Problem) Error() string { return p.Message }

type SignIn struct {
	LoggedIn    bool   `json:"loggedIn"`
	Method      string `json:"method,omitempty"`
	Billing     string `json:"billing"`
	APIProvider string `json:"apiProvider,omitempty"`
}

const BillingNotReported = "billing type not reported"

func FindZsh(harness string) (string, error) {
	for _, candidate := range []string{"/bin/zsh", "/usr/bin/zsh"} {
		if unix.Access(candidate, unix.X_OK) == nil {
			return candidate, nil
		}
	}
	return "", &Problem{Code: "zsh_not_found", Message: "zsh isn't installed at /bin/zsh or /usr/bin/zsh, and a trial starts " + harness + " from the trial home's zsh environment"}
}

func Env(getenv func(string) string, allowed []string, home string) []string {
	env := []string{"HOME=" + home}
	for _, k := range allowed {
		if v := getenv(k); v != "" {
			env = append(env, k+"="+v)
		}
	}
	return env
}

func Version(program, command string, env []string, pattern *regexp.Regexp) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), StatusTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, "--version")
	cmd.Env = env
	cmd.Dir = "/"
	cmd.WaitDelay = 2 * time.Second
	version := &capture.Buffer{Limit: MaxCommandOutput, OnTruncate: cancel}
	cmd.Stdout = version
	err := cmd.Run()
	switch {
	case version.Truncated:
		return "", &Problem{Code: "harness_unusable", Message: fmt.Sprintf("%s --version printed more than %d bytes", command, MaxCommandOutput)}
	case err != nil:
		return "", &Problem{Code: "harness_unusable", Message: fmt.Sprintf("%s --version failed: %v", command, err)}
	}
	out := strings.TrimSpace(string(version.Bytes()))
	m := pattern.FindStringSubmatch(out)
	if m == nil {
		return "", &Problem{Code: "harness_unusable", Message: fmt.Sprintf("%s --version printed %.80q, not a version", command, out)}
	}
	return m[1], nil
}

type Home struct {
	Dir     string
	root    *os.Root
	harness string
	links   []homeLink
}

type homeLink struct {
	parent *os.Root
	path   string
	target string
}

func NewHome(dir string, root *os.Root, harness string) *Home {
	return &Home{Dir: dir, root: root, harness: harness}
}

func (t *Home) Mkdir(rel string) error {
	if err := t.root.Mkdir(rel, 0o700); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return t.pathTaken(rel)
		}
		return err
	}
	return nil
}

func (t *Home) ClearExceptLinks(rel string) error {
	dir, err := t.root.OpenRoot(rel)
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	if err := fileio.VerifyDirectory(filepath.Join(t.Dir, rel), dir); err != nil {
		return err
	}
	entries, err := fs.ReadDir(dir.FS(), ".")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if l, ok := t.link(filepath.Join(t.Dir, rel, entry.Name())); ok {
			if target, err := l.parent.Readlink(entry.Name()); err != nil || target != l.target {
				return errors.Join(fmt.Errorf("%s isn't the link EvalSpan made any more", l.path), err)
			}
			continue
		}
		if err := dir.RemoveAll(entry.Name()); err != nil {
			return err
		}
	}
	for _, l := range t.links {
		if filepath.Dir(l.path) == filepath.Join(t.Dir, rel) {
			if _, err := l.parent.Readlink(filepath.Base(l.path)); err != nil {
				return fmt.Errorf("%s is gone: %w", l.path, err)
			}
		}
	}
	return nil
}

func (t *Home) link(path string) (homeLink, bool) {
	for _, l := range t.links {
		if l.path == path {
			return l, true
		}
	}
	return homeLink{}, false
}

func (t *Home) Link(rel, target string) error {
	dir, name := filepath.Dir(rel), filepath.Base(rel)
	if dir != "." {
		if err := t.root.Mkdir(dir, 0o700); errors.Is(err, fs.ErrExist) {
			info, err := t.root.Lstat(dir)
			if err != nil {
				return err
			}
			if !info.IsDir() {
				return t.pathTaken(dir)
			}
		} else if err != nil {
			return err
		}
	}
	parent, err := t.root.OpenRoot(dir)
	if err != nil {
		return err
	}
	if err := fileio.VerifyDirectory(filepath.Join(t.Dir, dir), parent); err != nil {
		return errors.Join(err, parent.Close())
	}
	if err := parent.Symlink(target, name); err != nil {
		if errors.Is(err, fs.ErrExist) {
			err = t.pathTaken(rel)
		}
		return errors.Join(err, parent.Close())
	}
	t.links = append(t.links, homeLink{parent: parent, path: filepath.Join(t.Dir, rel), target: target})
	return nil
}

func (t *Home) pathTaken(rel string) *Problem {
	return &Problem{Code: "signin_path_taken", Message: fmt.Sprintf("the case's setup already created %s in the trial home, so the sign-in wasn't linked and %s wasn't started", rel, t.harness)}
}

func (l homeLink) remove() error {
	if err := fileio.VerifyDirectory(filepath.Dir(l.path), l.parent); err != nil {
		return err
	}
	name := filepath.Base(l.path)
	target, err := l.parent.Readlink(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil || target != l.target {
		return errors.Join(fmt.Errorf("%s isn't the link EvalSpan made any more, so it was left alone", l.path), err)
	}
	return l.parent.Remove(name)
}

func (t *Home) Unlink() error {
	var errs []error
	for _, l := range t.links {
		errs = append(errs, l.remove(), l.parent.Close())
	}
	t.links = nil
	return errors.Join(errs...)
}

func Launch(ctx context.Context, zsh, dir string, env []string, program string, args ...string) *exec.Cmd {
	all := append([]string{"-c", `exec "$@"`, "launch", program}, args...)
	cmd := exec.CommandContext(ctx, zsh, all...) //nolint:gosec // G204: the trial starts the maintainer's harness from the trial's shell environment.
	cmd.Dir = dir
	cmd.Env = env
	cmd.SysProcAttr = &unix.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return unix.Kill(-cmd.Process.Pid, unix.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second
	return cmd
}

func Stream(cmd *exec.Cmd, name string, saved io.Writer, line func([]byte)) (scanErr, waitErr error) {
	reader, writer, err := os.Pipe()
	if err != nil {
		return err, nil
	}
	cmd.Stdout = writer
	if err := cmd.Start(); err != nil {
		return nil, errors.Join(err, writer.Close(), reader.Close())
	}
	closeErr := writer.Close()
	scanned := make(chan error, 1)
	go func() {
		stream := io.TeeReader(reader, saved)
		sc := bufio.NewScanner(stream)
		sc.Buffer(make([]byte, 0, 64<<10), 64<<20)
		for sc.Scan() {
			line(sc.Bytes())
		}
		err := sc.Err()
		if errors.Is(err, bufio.ErrTooLong) {
			_, drainErr := io.Copy(io.Discard, stream)
			err = errors.Join(err, drainErr)
		}
		scanned <- err
	}()
	waitErr = cmd.Wait()
	var groupErr error
	if err := cmd.Cancel(); err == nil {
		groupErr = fmt.Errorf("the %s process group still had members after exit", name)
	} else if !errors.Is(err, unix.ESRCH) {
		groupErr = fmt.Errorf("terminate %s process group: %w", name, err)
	}
	deadlineErr := reader.SetReadDeadline(time.Now().Add(cmd.WaitDelay))
	if deadlineErr != nil {
		deadlineErr = errors.Join(deadlineErr, reader.Close())
	}
	scanErr = errors.Join(closeErr, groupErr, deadlineErr, <-scanned)
	if deadlineErr == nil {
		scanErr = errors.Join(scanErr, reader.Close())
	}
	return scanErr, waitErr
}
