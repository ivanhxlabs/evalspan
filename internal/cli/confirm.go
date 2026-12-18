package cli

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"
)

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

func refusal(code, format string, args ...any) *Error {
	return &Error{Exit: exitRefused, Code: code, Message: fmt.Sprintf(format, args...),
		NextAction: "Run the command yourself, at your own terminal, and answer the question."}
}

func confirm(lookupEnv func(string) (string, bool), text, question string) *Error {
	for _, name := range agentVariables {
		if _, set := lookupEnv(name); set {
			return refusal("confirmation_refused_agent", "%s is set, so a coding agent may be running this command, and only a person can confirm", name)
		}
	}
	noTerminal := refusal("confirmation_needs_terminal", "there's no terminal to ask for confirmation, so nothing was launched")
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return noTerminal
	}
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return noTerminal
	}
	defer func() { _ = tty.Close() }()
	if !term.IsTerminal(int(tty.Fd())) {
		return noTerminal
	}
	if _, err := io.WriteString(tty, text+"\n"+question+" [y/N] "); err != nil {
		return refusal("confirmation_needs_terminal", "the question couldn't be shown on the terminal, so nothing was launched")
	}
	answer, err := bufio.NewReader(tty).ReadString('\n')
	if err != nil {
		return refusal("confirmation_declined", "no complete answer was given, so nothing was launched")
	}
	switch strings.ToLower(strings.TrimSpace(answer)) {
	case "y", "yes":
		return nil
	default:
		return refusal("confirmation_declined", "the answer wasn't yes, so nothing was launched")
	}
}
