package trial

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"syscall"
	"time"

	"github.com/ivanhxlabs/evalspan/internal/capture"
	"github.com/ivanhxlabs/evalspan/internal/fileio"
	"github.com/ivanhxlabs/evalspan/internal/plan"
)

const MaxSetupOutput = 1 << 20

type SetupOutput struct {
	Bytes     []byte
	Truncated bool
}

func (f *Folders) setupSnapshot(s *plan.Setup) (*os.File, error) {
	const name = "setup"
	out, err := f.root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o400)
	if err != nil {
		return nil, err
	}
	script, err := fileio.OpenRegular(f.root, name)
	if err != nil {
		return nil, errors.Join(err, f.root.Remove(name), out.Close())
	}
	if err := f.root.Remove(name); err != nil {
		return nil, errors.Join(err, out.Close(), script.Close())
	}
	written, writeErr := out.Stat()
	opened, readErr := script.Stat()
	if err := errors.Join(writeErr, readErr); err != nil {
		return nil, errors.Join(err, out.Close(), script.Close())
	}
	if !os.SameFile(written, opened) {
		return nil, errors.Join(errors.New("setup snapshot was replaced"), out.Close(), script.Close())
	}
	if err := errors.Join(s.CopyVerified(out), out.Close()); err != nil {
		return nil, errors.Join(err, script.Close())
	}
	return script, nil
}

func (f *Folders) RunSetup(parent context.Context, s *plan.Setup, getenv func(string) string) (result SetupOutput, err error) {
	if s == nil {
		return SetupOutput{}, nil
	}
	script, err := f.setupSnapshot(s)
	if err != nil {
		return SetupOutput{}, fmt.Errorf("setup script %s: %w", s.Entry, err)
	}
	defer func() { err = errors.Join(err, script.Close()) }()
	if err := f.verify(); err != nil {
		return SetupOutput{}, err
	}
	ctx, cancel := context.WithTimeout(parent, plan.SetupLimit)
	defer cancel()
	cmd := exec.Command("/bin/bash", "/dev/fd/3")
	cmd.ExtraFiles = []*os.File{script}
	cmd.Dir = f.Workspace
	cmd.Env = []string{"HOME=" + f.Home, "TMPDIR=" + f.Root, "TERM=dumb", "PATH=" + getenv("PATH")}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	out := &capture.Buffer{Limit: MaxSetupOutput}
	err = runGroup(ctx, cmd, out)
	result = SetupOutput{Bytes: out.Bytes(), Truncated: out.Truncated}
	if err != nil {
		return result, fmt.Errorf("setup script %s: %w", s.Entry, err)
	}
	return result, nil
}

func runGroup(ctx context.Context, cmd *exec.Cmd, output io.Writer) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	cmd.Stdout, cmd.Stderr = w, w
	if err := cmd.Start(); err != nil {
		return errors.Join(err, w.Close())
	}
	closeErr := w.Close()
	drained := make(chan error, 1)
	go func() {
		_, err := io.Copy(output, r)
		drained <- err
	}()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var waitErr error
	select {
	case waitErr = <-done:
	case <-ctx.Done():
		waitErr = ctx.Err()
		if errors.Is(waitErr, context.DeadlineExceeded) {
			waitErr = fmt.Errorf("didn't finish within %d seconds: %w", int(plan.SetupLimit.Seconds()), waitErr)
		}
		waitErr = errors.Join(waitErr, killGroup(cmd.Process.Pid))
		var exit *exec.ExitError
		if err := <-done; err != nil && !errors.As(err, &exit) {
			waitErr = errors.Join(waitErr, err)
		}
	}
	killErr := killGroupUntilGone(cmd.Process.Pid, 5*time.Second)
	deadlineErr := r.SetReadDeadline(time.Now().Add(2 * time.Second))
	if deadlineErr != nil {
		deadlineErr = errors.Join(deadlineErr, r.Close())
	}
	return errors.Join(waitErr, killErr, closeErr, deadlineErr, <-drained)
}

func killGroupUntilGone(pid int, limit time.Duration) error {
	for deadline := time.Now().Add(limit); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		err := syscall.Kill(-pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return nil
		}
		if err != nil && !errors.Is(err, syscall.EPERM) {
			return fmt.Errorf("terminate setup process group: %w", err)
		}
	}
	return fmt.Errorf("setup process group still had members %s after it was killed", limit)
}

func killGroup(pid int) error {
	err := syscall.Kill(-pid, syscall.SIGKILL)
	if errors.Is(err, syscall.ESRCH) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("terminate setup process group: %w", err)
	}
	return nil
}
