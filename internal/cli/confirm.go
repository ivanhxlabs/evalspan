package cli

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"
)

// agentVariables are set by coding agents in the commands they run. Seeing
// any of them, EvalSpan refuses to ask: an agent could answer.
var agentVariables = []string{
	"CLAUDECODE",
	"CLAUDE_CODE_ENTRYPOINT",
	"CODEX_SANDBOX",
	"CODEX_THREAD_ID",
	"PI_CODING_AGENT",
	"AI_AGENT",
	"CURSOR_AGENT",
	"GEMINI_CLI",
	"OPENCODE",
}

// refusal is why a confirmation wasn't asked or wasn't given.
func refusal(code, format string, args ...any) *Error {
	return &Error{Exit: exitRefused, Code: code, Message: fmt.Sprintf(format, args...),
		NextAction: "Run the command yourself, at your own terminal, and answer the question."}
}

// confirm shows text and a question on the terminal and reads the answer.
// It never reads stdout's or a pipe's input, so a script can't answer, and
// stdout stays clean for --json 1. No flag or variable skips it.
func confirm(lookupEnv func(string) (string, bool), text, question string) *Error {
	for _, name := range agentVariables {
		// Set at all counts, even empty.
		if _, set := lookupEnv(name); set {
			return refusal("confirmation_refused_agent", "%s is set, so a coding agent may be running this command, and only a person can confirm", name)
		}
	}
	stdin := int(os.Stdin.Fd())
	if !term.IsTerminal(stdin) {
		return refusal("confirmation_needs_terminal", "there's no terminal to ask for confirmation, so nothing was launched")
	}
	tty, err := os.OpenFile("/dev/tty", os.O_WRONLY, 0)
	if err != nil {
		return refusal("confirmation_needs_terminal", "there's no terminal to ask for confirmation, so nothing was launched")
	}
	defer func() { _ = tty.Close() }()
	if _, err := io.WriteString(tty, text+"\n"+question+" [y/N] "); err != nil {
		return refusal("confirmation_needs_terminal", "the question couldn't be shown on the terminal, so nothing was launched")
	}
	answer, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && answer == "" {
		return refusal("confirmation_declined", "no answer was given, so nothing was launched")
	}
	switch strings.ToLower(strings.TrimSpace(answer)) {
	case "y", "yes":
		return nil
	default:
		return refusal("confirmation_declined", "the answer wasn't yes, so nothing was launched")
	}
}
