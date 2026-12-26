package e2e

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"
)

func disableONLCR(tty *os.File) error {
	termios, err := unix.IoctlGetTermios(int(tty.Fd()), termiosGetReq)
	if err != nil {
		return fmt.Errorf("read terminal flags: %w", err)
	}
	termios.Oflag &^= unix.ONLCR
	if err := unix.IoctlSetTermios(int(tty.Fd()), termiosSetReq, termios); err != nil {
		return fmt.Errorf("clear ONLCR on terminal: %w", err)
	}
	return nil
}

func openPTY() (*os.File, *os.File, error) {
	master, slave, err := pty.Open()
	if err != nil {
		return nil, nil, err
	}
	if err := disableONLCR(slave); err != nil {
		_ = slave.Close()
		_ = master.Close()
		return nil, nil, err
	}
	return master, slave, nil
}

func startInPTY(cmd *exec.Cmd, sz *pty.Winsize) (*os.File, error) {
	master, slave, err := openPTY()
	if err != nil {
		return nil, err
	}
	defer func() { _ = slave.Close() }()
	if sz != nil {
		if err := pty.Setsize(master, sz); err != nil {
			_ = master.Close()
			return nil, err
		}
	}
	if cmd.Stdout == nil {
		cmd.Stdout = slave
	}
	if cmd.Stderr == nil {
		cmd.Stderr = slave
	}
	if cmd.Stdin == nil {
		cmd.Stdin = slave
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setsid = true
	cmd.SysProcAttr.Setctty = true
	if err := cmd.Start(); err != nil {
		_ = master.Close()
		return nil, err
	}
	return master, nil
}

func (s *sandbox) runInTerminal(input string, program string, args ...string) commandOutput {
	s.t.Helper()
	ctx, cancel := context.WithTimeout(s.t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, args...) //nolint:gosec // G204: each test names the program it runs, a binary TestMain built.
	cmd.Env = s.environ()
	cmd.Dir = s.dir
	terminal, err := startInPTY(cmd, &pty.Winsize{Rows: 40, Cols: 120})
	if err != nil {
		s.t.Fatalf("start %s in a terminal: %v", program, err)
	}
	defer func() { _ = terminal.Close() }()

	if input != "" {
		if err := typeInto(terminal, input); err != nil {
			s.t.Fatalf("type into the terminal: %v", err)
		}
	}

	res, err := waitInTerminal(ctx, cmd, terminal, 2*time.Second)
	if err != nil {
		s.t.Fatalf("%s in the terminal: %v\noutput so far:\n%s", program, err, res.stdout)
	}
	return res
}

func typeInto(terminal *os.File, input string) error {
	_, err := io.WriteString(terminal, input)
	if errors.Is(err, syscall.EIO) {
		return nil
	}
	return err
}

func waitInTerminal(ctx context.Context, cmd *exec.Cmd, terminal *os.File, drain time.Duration) (commandOutput, error) {
	fd, err := unix.FcntlInt(terminal.Fd(), unix.F_DUPFD_CLOEXEC, 0)
	if err != nil {
		return commandOutput{}, err
	}
	if err := unix.SetNonblock(fd, true); err != nil {
		_ = unix.Close(fd)
		return commandOutput{}, err
	}
	reader := os.NewFile(uintptr(fd), terminal.Name())
	defer func() { _ = reader.Close() }()
	var out bytes.Buffer
	copied := make(chan error, 1)
	go func() {
		_, err := io.Copy(&out, reader)
		copied <- err
	}()

	waitErr := cmd.Wait()
	if err := reader.SetReadDeadline(time.Now().Add(drain)); err != nil {
		return commandOutput{}, fmt.Errorf("set terminal drain deadline: %w", err)
	}
	copyErr := <-copied
	res := commandOutput{stdout: out.String()}
	if err := ctx.Err(); err != nil {
		return res, err
	}
	if copyErr != nil && !errors.Is(copyErr, syscall.EIO) {
		return res, fmt.Errorf("drain terminal: %w", copyErr)
	}
	if waitErr != nil {
		var exitErr *exec.ExitError
		if !errors.As(waitErr, &exitErr) {
			return res, waitErr
		}
		res.exit = exitErr.ExitCode()
	}
	return res, nil
}

func TestTerminalTimeouts(t *testing.T) {
	t.Parallel()
	s, replay, planPath := confirmSetup(t)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, evalspanBin, "run", planPath) //nolint:gosec // G204: evalspanBin is the executable TestMain built.
	cmd.Env = s.environ()
	cmd.Dir = s.dir
	terminal, err := startInPTY(cmd, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = terminal.Close() }()
	res, err := waitInTerminal(ctx, cmd, terminal, time.Second)
	if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(res.stdout, "[y/N]") || replay.runs() != 0 {
		t.Errorf("command timeout: output %q, error %v, launches %d", res.stdout, err, replay.runs())
	}
	master, slave, err := openPTY()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = master.Close() }()
	defer func() { _ = slave.Close() }()
	cmd = exec.CommandContext(t.Context(), evalspanBin, "--json", "1", "--help")
	cmd.Env, cmd.Dir, cmd.Stdout = s.environ(), s.dir, slave
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	res, err = waitInTerminal(t.Context(), cmd, master, 50*time.Millisecond)
	if !errors.Is(err, os.ErrDeadlineExceeded) || !strings.Contains(res.stdout, `"ok":true`) {
		t.Errorf("drain timeout: output %q, error %v", res.stdout, err)
	}
}

func TestTerminalHelperAnswersRunsConfirmation(t *testing.T) {
	t.Parallel()
	s, replay, planPath := confirmSetup(t)

	env, res := s.runJSON("run", planPath)
	expectError(t, env, res, 5, "confirmation_needs_terminal")
	if replay.runs() != 0 {
		t.Fatalf("without a terminal the adapter launched %d times", replay.runs())
	}

	if res := s.runInTerminal("y\n", evalspanBin, "--json", "1", "run", planPath); res.exit != 0 || !strings.Contains(res.stdout, "[y/N]") {
		t.Errorf("in the terminal: exit %d, output %q", res.exit, res.stdout)
	}
	if replay.runs() != 1 {
		t.Errorf("in the terminal the adapter launched %d times, want 1", replay.runs())
	}
}

func TestTerminalCaptureBoundaryAndRawCR(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	for n := 1014; n <= 1026; n++ {
		want := strings.Repeat("a", n) + "\nhello\n"
		res := s.runInTerminal("", "/bin/sh", "-c", `printf '%s' "$1"`, "boundary", want)
		if res.exit != 0 {
			t.Fatalf("n=%d: exit %d, output %q", n, res.exit, res.stdout)
		}
		if res.stdout != want {
			t.Fatalf("n=%d: captured %q (len %d), want exact %q (len %d)", n, res.stdout[max(0, len(res.stdout)-30):], len(res.stdout), want[max(0, len(want)-30):], len(want))
		}
		if strings.ContainsRune(res.stdout, '\r') {
			t.Fatalf("n=%d: stray carriage return in %q", n, res.stdout[max(0, len(res.stdout)-30):])
		}
	}

	raw := "first\r\nsecond\rthird\n"
	control := s.runInTerminal("", "/bin/sh", "-c", `printf '%s' "$1"`, "raw-cr", raw)
	if control.exit != 0 {
		t.Fatalf("raw CR control: exit %d, output %q", control.exit, control.stdout)
	}
	if control.stdout != raw {
		t.Fatalf("raw CR control: got %q, want %q", control.stdout, raw)
	}

	for n := 1014; n <= 1026; n++ {
		ttyWant := strings.Repeat("a", n) + "\nhello\n"
		ttyBoundary := s.answerProgram("y\n", nil, "/bin/sh", "-c", `printf '%s' "$1" >/dev/tty; IFS= read -r _ </dev/tty`, "tty-boundary", ttyWant)
		if ttyBoundary.exit != 0 {
			t.Fatalf("tty boundary n=%d: exit %d, terminal %q", n, ttyBoundary.exit, ttyBoundary.terminal)
		}
		if strings.ContainsRune(ttyBoundary.terminal, '\r') || !strings.Contains(ttyBoundary.terminal, ttyWant) {
			t.Fatalf("tty boundary n=%d: unexpected terminal %q", n, ttyBoundary.terminal[max(0, len(ttyBoundary.terminal)-40):])
		}
	}

	ttyControl := s.answerProgram("y\n", nil, "/bin/sh", "-c", `printf '%s' "$1" >/dev/tty; IFS= read -r _ </dev/tty`, "tty-raw-cr", raw)
	if ttyControl.exit != 0 {
		t.Fatalf("tty raw CR control: exit %d, terminal %q", ttyControl.exit, ttyControl.terminal)
	}
	if !strings.Contains(ttyControl.terminal, raw) {
		t.Fatalf("tty raw CR control: got %q, want substring %q", ttyControl.terminal, raw)
	}
}

type confirmedOutput struct {
	commandOutput
	terminal string
}

func (s *sandbox) runAnswering(answer string, args ...string) confirmedOutput {
	s.t.Helper()
	return s.answerProgram(answer, nil, evalspanBin, args...)
}

func (s *sandbox) runAnsweringWithin(limit time.Duration, answer string, args ...string) confirmedOutput {
	s.t.Helper()
	return s.answerProgramWithin(limit, answer, nil, evalspanBin, args...)
}

func (s *sandbox) answerProgram(answer string, afterAnswer func(context.Context, *os.Process) error, program string, args ...string) confirmedOutput {
	s.t.Helper()
	return s.answerProgramWithin(60*time.Second, answer, afterAnswer, program, args...)
}

func (s *sandbox) answerProgramWithin(limit time.Duration, answer string, afterAnswer func(context.Context, *os.Process) error, program string, args ...string) confirmedOutput {
	s.t.Helper()
	ctx, cancel := context.WithTimeout(s.t.Context(), limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, args...) //nolint:gosec // G204: the test runs the built CLI, optionally under a resource limit.
	cmd.Env = s.environ()
	cmd.Dir = s.dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	terminal, err := startInPTY(cmd, &pty.Winsize{Rows: 40, Cols: 120})
	if err != nil {
		s.t.Fatalf("start evalspan in a terminal: %v", err)
	}
	defer func() { _ = terminal.Close() }()
	if answer != "" {
		if err := typeInto(terminal, answer); err != nil {
			s.t.Fatalf("type into the terminal: %v", err)
		}
	}
	var res commandOutput
	done := make(chan struct{})
	go func() {
		res, err = waitInTerminal(ctx, cmd, terminal, 2*time.Second)
		cancel()
		close(done)
	}()
	var actionErr error
	if afterAnswer != nil {
		actionErr = afterAnswer(ctx, cmd.Process)
		if actionErr != nil {
			cancel()
		}
	}
	<-done
	if actionErr != nil {
		s.t.Fatalf("after confirmation: %v\nstdout: %s\nstderr: %s", errors.Join(actionErr, err), stdout.String(), stderr.String())
	}
	if err != nil {
		s.t.Fatalf("evalspan in the terminal: %v\nterminal so far:\n%s\nstderr: %s", err, res.stdout, stderr.String())
	}
	return confirmedOutput{
		commandOutput: commandOutput{stdout: stdout.String(), stderr: stderr.String(), exit: res.exit},
		terminal:      res.stdout,
	}
}
