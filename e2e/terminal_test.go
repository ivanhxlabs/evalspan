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

// runInTerminal runs program with a pseudo-terminal as its stdin, stdout and
// stderr, as when a maintainer types the command, and types input into it.
// Confirmations go through here. The environment is the sandbox's, built from
// scratch, so variables that coding agents set, such as CLAUDECODE, are
// absent unless a test sets them.
func (s *sandbox) runInTerminal(input string, program string, args ...string) commandOutput {
	s.t.Helper()
	ctx, cancel := context.WithTimeout(s.t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Env = s.environ()
	cmd.Dir = s.dir
	terminal, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 40, Cols: 120})
	if err != nil {
		s.t.Fatalf("start %s in a terminal: %v", program, err)
	}
	defer func() { _ = terminal.Close() }()

	if input != "" {
		if _, err := io.WriteString(terminal, input); err != nil {
			s.t.Fatalf("type into the terminal: %v", err)
		}
	}

	res, err := waitInTerminal(ctx, cmd, terminal, 2*time.Second)
	if err != nil {
		s.t.Fatalf("%s in the terminal: %v\noutput so far:\n%s", program, err, res.stdout)
	}
	return res
}

func waitInTerminal(ctx context.Context, cmd *exec.Cmd, terminal *os.File, drain time.Duration) (commandOutput, error) {
	// On macOS the PTY master is a blocking descriptor. Give Go a
	// nonblocking duplicate so a deadline can interrupt a pending read
	// even when a descendant keeps the slave open after the command exits.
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
	// A terminal mixes stdout and stderr, and turns "\n" into "\r\n".
	res := commandOutput{stdout: strings.ReplaceAll(out.String(), "\r\n", "\n")}
	if err := ctx.Err(); err != nil {
		return res, err
	}
	// Linux returns EIO at end of file when the last slave closes.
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
	s := newSandbox(t)
	ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", "echo started; exec sleep 10")
	cmd.Env = s.environ()
	terminal, err := pty.Start(cmd)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = terminal.Close() }()
	res, err := waitInTerminal(ctx, cmd, terminal, time.Second)
	if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(res.stdout, "started") {
		t.Errorf("command timeout: output %q, error %v", res.stdout, err)
	}
	// Hold the slave open ourselves instead of relying on a descendant
	// surviving the session leader's exit (which differs across systems).
	master, slave, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = master.Close() }()
	defer func() { _ = slave.Close() }()
	cmd = exec.CommandContext(t.Context(), "/bin/sh", "-c", "echo done")
	cmd.Env, cmd.Stdout = s.environ(), slave
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	res, err = waitInTerminal(t.Context(), cmd, master, 50*time.Millisecond)
	if !errors.Is(err, os.ErrDeadlineExceeded) || !strings.Contains(res.stdout, "done") {
		t.Errorf("drain timeout: output %q, error %v", res.stdout, err)
	}
}

// The helper is what later confirmation tests rely on, so check that the
// command really gets a terminal and the typed answer.
func TestTerminalHelperGivesTheCommandATerminal(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	probe := `if [ -t 0 ] && [ -t 1 ]; then read answer; echo "terminal:$answer"; else echo "no terminal"; exit 9; fi`

	res := s.runInTerminal("yes\n", "/bin/sh", "-c", probe)
	if res.exit != 0 || !strings.Contains(res.stdout, "terminal:yes") {
		t.Errorf("in the terminal: exit %d, output %q", res.exit, res.stdout)
	}

	// Control: without the helper there is no terminal.
	res = s.runProgram("/bin/sh", "-c", probe)
	if res.exit != 9 || !strings.Contains(res.stdout, "no terminal") {
		t.Errorf("without a terminal: exit %d, output %q", res.exit, res.stdout)
	}
}

// confirmedOutput is what a maintainer sees after a command that asks on the
// terminal: the terminal's text, and stdout and stderr kept apart.
type confirmedOutput struct {
	commandOutput
	terminal string
}

// runAnswering runs evalspan with a pseudo-terminal as its stdin and
// controlling terminal, and types answer into it. Stdout and stderr stay
// pipes, so a test can see that the question never reaches stdout.
func (s *sandbox) runAnswering(answer string, args ...string) confirmedOutput {
	s.t.Helper()
	ctx, cancel := context.WithTimeout(s.t.Context(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, evalspanBin, args...)
	cmd.Env = s.environ()
	cmd.Dir = s.dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	terminal, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 40, Cols: 120})
	if err != nil {
		s.t.Fatalf("start evalspan in a terminal: %v", err)
	}
	defer func() { _ = terminal.Close() }()
	if answer != "" {
		if _, err := io.WriteString(terminal, answer); err != nil {
			s.t.Fatalf("type into the terminal: %v", err)
		}
	}
	res, err := waitInTerminal(ctx, cmd, terminal, 2*time.Second)
	if err != nil {
		s.t.Fatalf("evalspan in the terminal: %v\nterminal so far:\n%s\nstderr: %s", err, res.stdout, stderr.String())
	}
	return confirmedOutput{
		commandOutput: commandOutput{stdout: stdout.String(), stderr: stderr.String(), exit: res.exit},
		terminal:      res.stdout,
	}
}
