package e2e

import (
	"bytes"
	"errors"
	"io"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
)

// runInTerminal runs program with a pseudo-terminal as its stdin, stdout and
// stderr, as when a maintainer types the command, and types input into it.
// Confirmations go through here. The environment is the sandbox's, built from
// scratch, so variables that coding agents set, such as CLAUDECODE, are
// absent unless a test sets them.
func (s *sandbox) runInTerminal(input string, program string, args ...string) commandOutput {
	s.t.Helper()
	cmd := exec.Command(program, args...)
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

	var out bytes.Buffer
	copied := make(chan struct{})
	go func() {
		// Reading ends with EIO on Linux once the command exits.
		_, _ = io.Copy(&out, terminal)
		close(copied)
	}()

	waited := make(chan error, 1)
	go func() { waited <- cmd.Wait() }()
	var waitErr error
	select {
	case waitErr = <-waited:
	case <-time.After(30 * time.Second):
		_ = cmd.Process.Signal(syscall.SIGKILL)
		s.t.Fatalf("%s didn't finish in the terminal; output so far:\n%s", program, out.String())
	}
	select {
	case <-copied:
	case <-time.After(2 * time.Second):
	}

	exit := 0
	if waitErr != nil {
		var exitErr *exec.ExitError
		if !errors.As(waitErr, &exitErr) {
			s.t.Fatalf("wait for %s: %v", program, waitErr)
		}
		exit = exitErr.ExitCode()
	}
	// A terminal mixes stdout and stderr, and turns "\n" into "\r\n".
	return commandOutput{stdout: strings.ReplaceAll(out.String(), "\r\n", "\n"), exit: exit}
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

	// The sandbox passes no coding agent's variable, even when the tests run
	// inside one.
	for _, kv := range s.environ() {
		if strings.HasPrefix(kv, "CLAUDECODE=") {
			t.Errorf("the sandbox passes %s", kv)
		}
	}
}
