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
)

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
	if !strings.Contains(res.terminal, strings.TrimSpace(preview.stdout)) {
		t.Errorf("the terminal didn't show the preview.\npreview:\n%s\nterminal:\n%s", preview.stdout, res.terminal)
	}
	if !strings.Contains(res.terminal, "Launch 1 trials now? [y/N]") {
		t.Errorf("no question on the terminal:\n%s", res.terminal)
	}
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
	preview := s.run("preview", path)
	if preview.exit != 0 {
		t.Fatalf("preview: exit %d\n%s", preview.exit, preview.stderr)
	}
	res := s.runAnswering("yes\n", "--json", "1", "run", path)
	r := decodeResult(t, res.stdout)
	trial := r.onlyTrial(t)
	if res.exit != 0 || trial.Answer == nil || *trial.Answer != answer || !strings.Contains(trial.Asked, "\x1b[2J") {
		t.Fatalf("exit %d, trial %+v", res.exit, trial)
	}
	show := s.run("show", r.Batch)
	for _, text := range []string{preview.stdout, res.terminal, show.stdout} {
		if strings.ContainsAny(text, "\x1b\r\u009b\u202e") || !strings.Contains(text, `Veloria\x1b[2J`) || !strings.Contains(text, `Port Amsel\x1b`) {
			t.Errorf("unexpected display: %q", text)
		}
	}
	for _, text := range []string{preview.stdout, res.terminal} {
		if !strings.Contains(text, `name\r\n`) {
			t.Errorf("case name not escaped: %q", text)
		}
	}
	if !strings.Contains(show.stdout, `\x1b[2J\r\u009b\u202e`) {
		t.Errorf("answer not escaped: %q", show.stdout)
	}

	baseExpanded := len(preview.stdout) + strings.Count(preview.stdout, "\n")
	target := ((baseExpanded+len("yes\r\n"))/1024+1)*1024 - 1
	for _, pad := range []int{target - baseExpanded, target - baseExpanded - len("yes\r\n")} {
		paddedSuite := strings.Replace(suite, `Veloria\u001b[2J`, `Veloria\u001b[2J`+strings.Repeat("x", pad), 1)
		s.writeSuite("geo.json", paddedSuite)
		padded := s.runAnswering("yes\n", "--json", "1", "run", path)
		if padded.exit != 0 {
			t.Fatalf("boundary pad=%d: exit %d\n%s%s", pad, padded.exit, padded.stdout, padded.stderr)
		}
		if strings.ContainsAny(padded.terminal, "\x1b\r\u009b\u202e") || !strings.Contains(padded.terminal, `name\r\n`) || !strings.Contains(padded.terminal, `Veloria\x1b[2J`) || !strings.Contains(padded.terminal, `Port Amsel\x1b`) {
			t.Errorf("boundary pad=%d unexpected terminal display: %q", pad, padded.terminal)
		}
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
	res = s.run("run", planPath)
	if res.exit != 5 || res.stdout != "" || !strings.Contains(res.stderr, "terminal") {
		t.Errorf("plain: exit %d, stdout %q, stderr %q", res.exit, res.stdout, res.stderr)
	}
	if res := s.runAnswering("y\n", "--json", "1", "run", planPath); res.exit != 0 || replay.runs() != 1 {
		t.Errorf("answered yes at a terminal: exit %d, launches %d", res.exit, replay.runs())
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
	s.writePlan("plan.json", planFor("evals/geo.json", "replay"))
	for _, v := range []string{"EVALSPAN_CONFIRM", "EVALSPAN_YES", "CI"} {
		delete(s.env, v)
	}
	if res := s.runAnswering("y\n", "--json", "1", "run", planPath); res.exit != 0 || replay.runs() != 1 {
		t.Errorf("answered yes at a terminal: exit %d, launches %d", res.exit, replay.runs())
	}
}

func TestTheAnswerComesFromTheTerminalThatAsked(t *testing.T) {
	t.Parallel()
	res, launches := runWithTwoTerminals(t, "n\n", "y\n")
	expectError(t, parseEnvelope(t, res), res, 5, "confirmation_declined")
	if launches != 0 {
		t.Errorf("launches %d, want 0", launches)
	}
	res, launches = runWithTwoTerminals(t, "y\n", "n\n")
	if res.exit != 0 || launches != 1 {
		t.Errorf("swapped: exit %d, launches %d; stdout %s", res.exit, launches, res.stdout)
	}
}

func runWithTwoTerminals(t *testing.T, asking, other string) (commandOutput, int) {
	t.Helper()
	s, replay, planPath := confirmSetup(t)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, evalspanBin, "--json", "1", "run", planPath) //nolint:gosec // G204: evalspanBin is the executable TestMain built.
	cmd.Env = s.environ()
	cmd.Dir = s.dir
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	terminal, tty, err := openPTY()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = terminal.Close() }()
	otherTerminal, otherTTY, err := openPTY()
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
