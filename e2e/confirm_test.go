package e2e

import (
	"bytes"
	"context"
	"io"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
)

// confirmSetup registers an adapter that would pass, and writes a plan.
func confirmSetup(t *testing.T) (*sandbox, *replayAdapter, string) {
	t.Helper()
	s := newSandbox(t)
	replay := s.newReplayAdapter("replay", answerEvents("Port Amsel"), "", 0)
	replay.register("replay")
	return s, replay, s.writePlan("plan.json", planFor(s.writeSuite("evals/geo.json", oneCaseSuite), "replay"))
}

func TestRunShowsThePreviewAndAsksOnTheTerminal(t *testing.T) {
	t.Parallel()
	s, replay, planPath := confirmSetup(t)

	preview := s.run("preview", planPath)
	if preview.exit != 0 {
		t.Fatalf("preview: exit %d\n%s", preview.exit, preview.stderr)
	}
	res := s.runAnswering("y\n", "--json", "1", "run", planPath)
	if res.exit != 0 {
		t.Fatalf("run: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
	}
	// The terminal showed the same preview, then the question.
	if !strings.Contains(res.terminal, strings.TrimSpace(preview.stdout)) {
		t.Errorf("the terminal didn't show the preview.\npreview:\n%s\nterminal:\n%s", preview.stdout, res.terminal)
	}
	if !strings.Contains(res.terminal, "Launch 1 trials now? [y/N]") {
		t.Errorf("no question on the terminal:\n%s", res.terminal)
	}
	// Neither reached stdout, which holds only the JSON result.
	if strings.Contains(res.stdout, "[y/N]") || strings.Contains(res.stdout, "Plan ") {
		t.Errorf("the question reached stdout: %s", res.stdout)
	}
	decodeResult(t, res.stdout)
	if replay.runs() != 1 {
		t.Errorf("launches = %d, want 1", replay.runs())
	}
}

func TestRunWithoutAConfirmationLaunchesNothing(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		answer string
		env    map[string]string
		code   string
	}{
		{name: "answer no", answer: "n\n", code: "confirmation_declined"},
		{name: "EOF", answer: "\x04", code: "confirmation_declined"},
		{name: "unfinished yes", answer: "yes\x04\x04", code: "confirmation_declined"},
		{name: "empty answer", answer: "\n", code: "confirmation_declined"},
		{name: "other answer", answer: "sure\n", code: "confirmation_declined"},
		{name: "CLAUDECODE set", answer: "y\n", env: map[string]string{"CLAUDECODE": "1"}, code: "confirmation_refused_agent"},
		{name: "CLAUDECODE set and empty", answer: "y\n", env: map[string]string{"CLAUDECODE": ""}, code: "confirmation_refused_agent"},
		{name: "CODEX_SANDBOX set", answer: "y\n", env: map[string]string{"CODEX_SANDBOX": "seatbelt"}, code: "confirmation_refused_agent"},
		{name: "PI_CODING_AGENT set", answer: "y\n", env: map[string]string{"PI_CODING_AGENT": "true"}, code: "confirmation_refused_agent"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s, replay, planPath := confirmSetup(t)
			for k, v := range tc.env {
				s.env[k] = v
			}
			res := s.runAnswering(tc.answer, "--json", "1", "run", planPath)
			env := parseEnvelope(t, res.commandOutput)
			expectError(t, env, res.commandOutput, 5, tc.code)
			if replay.runs() != 0 {
				t.Errorf("the adapter ran %d times", replay.runs())
			}
			if batchLine.MatchString(res.stderr) {
				t.Errorf("a batch was started: %s", res.stderr)
			}
		})
	}
	// Control: the same command answered yes, with none of those variables,
	// launches.
	s, replay, planPath := confirmSetup(t)
	if res := s.runAnswering("y\n", "run", planPath); res.exit != 0 || replay.runs() != 1 {
		t.Errorf("answered yes: exit %d, launches %d", res.exit, replay.runs())
	}
}

func TestTerminalControlsAreEscapedOnlyForDisplay(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	answer := "Port Amsel\x1b[2J\r\u009b\u202e"
	replay := s.newReplayAdapter("replay", answerEvents(answer), "", 0)
	replay.register("replay")
	suite := strings.NewReplacer("Veloria", `Veloria\u001b[2J`, "names the capital", `name\r\n`, "Port Amsel", `Port Amsel\u001b`).Replace(oneCaseSuite)
	path := s.writePlan("plan.json", planFor(s.writeSuite("geo.json", suite), "replay"))
	res := s.runAnswering("yes\n", "--json", "1", "run", path)
	r := decodeResult(t, res.stdout)
	trial := r.onlyTrial(t)
	if res.exit != 0 || trial.Answer == nil || *trial.Answer != answer || !strings.Contains(trial.Asked, "\x1b[2J") {
		t.Fatalf("exit %d, trial %+v", res.exit, trial)
	}
	show := s.run("show", r.Batch)
	for _, text := range []string{res.terminal, show.stdout} {
		if strings.ContainsAny(text, "\x1b\r\u009b\u202e") || !strings.Contains(text, `Veloria\x1b[2J`) || !strings.Contains(text, `Port Amsel\x1b`) {
			t.Errorf("unexpected display: %q", text)
		}
	}
	if !strings.Contains(show.stdout, `\x1b[2J\r\u009b\u202e`) {
		t.Errorf("answer not escaped: %q", show.stdout)
	}
}

func TestRunWithoutATerminalIsRefused(t *testing.T) {
	t.Parallel()
	s, replay, planPath := confirmSetup(t)
	env, res := s.runJSON("run", planPath)
	expectError(t, env, res, 5, "confirmation_needs_terminal")
	if replay.runs() != 0 {
		t.Errorf("the adapter ran %d times", replay.runs())
	}
	// Plain output says why on stderr and nothing on stdout.
	res = s.run("run", planPath)
	if res.exit != 5 || res.stdout != "" || !strings.Contains(res.stderr, "terminal") {
		t.Errorf("plain: exit %d, stdout %q, stderr %q", res.exit, res.stdout, res.stderr)
	}
}

func TestNothingSkipsTheQuestion(t *testing.T) {
	t.Parallel()
	s, replay, planPath := confirmSetup(t)
	for _, flag := range []string{"--yes", "-y", "--confirm", "--no-confirm", "--force"} {
		env, res := s.runJSON("run", planPath, flag)
		expectError(t, env, res, 2, "unknown_flag")
	}
	for _, v := range []string{"EVALSPAN_CONFIRM", "EVALSPAN_YES", "CI"} {
		s.env[v] = "1"
	}
	env, res := s.runJSON("run", planPath)
	expectError(t, env, res, 5, "confirmation_needs_terminal")
	// A plan setting for it is refused by name.
	s.writePlan("plan.json", `{"version": 1, "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
	  "targets": {"main": {"adapter": "replay", "model": "replay-model-1"}}, "confirm": false}`)
	env, res = s.runJSON("run", planPath)
	expectError(t, env, res, 2, "plan_invalid")
	if !strings.Contains(env.Error.Message, `"confirm"`) {
		t.Errorf("the error doesn't name the field: %s", env.Error.Message)
	}
	if replay.runs() != 0 {
		t.Errorf("the adapter ran %d times", replay.runs())
	}
}

func TestTheAnswerComesFromTheTerminalThatAsked(t *testing.T) {
	t.Parallel()
	// The command's own terminal answers no, while its stdin is another
	// terminal that answers yes. Only the terminal that asked counts.
	res, launches := runWithTwoTerminals(t, "n\n", "y\n")
	expectError(t, parseEnvelope(t, res), res, 5, "confirmation_declined")
	if launches != 0 {
		t.Errorf("launches %d, want 0", launches)
	}
	// Control: the answers swapped, the asking terminal's yes launches.
	res, launches = runWithTwoTerminals(t, "y\n", "n\n")
	if res.exit != 0 || launches != 1 {
		t.Errorf("swapped: exit %d, launches %d; stdout %s", res.exit, launches, res.stdout)
	}
}

// runWithTwoTerminals runs evalspan with asking as its controlling terminal
// and stdin, a second terminal, typing other.
func runWithTwoTerminals(t *testing.T, asking, other string) (commandOutput, int) {
	t.Helper()
	s, replay, planPath := confirmSetup(t)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, evalspanBin, "--json", "1", "run", planPath)
	cmd.Env = s.environ()
	cmd.Dir = s.dir
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	terminal, tty, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = terminal.Close() }()
	otherTerminal, otherTTY, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = otherTerminal.Close() }()
	cmd.Stdin = otherTTY
	cmd.Stderr = tty
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 2}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	_ = tty.Close()
	_ = otherTTY.Close()
	if _, err := io.WriteString(otherTerminal, other); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(terminal, asking); err != nil {
		t.Fatal(err)
	}
	res, err := waitInTerminal(ctx, cmd, terminal, 2*time.Second)
	if err != nil {
		t.Fatalf("%v\n%s", err, res.stdout)
	}
	return commandOutput{stdout: stdout.String(), exit: res.exit}, replay.runs()
}
