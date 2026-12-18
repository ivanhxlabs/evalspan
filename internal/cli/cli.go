// Package cli is EvalSpan's command line: it reads the arguments, runs one
// command and writes its result as plain text or versioned JSON.
package cli

import (
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"strings"
)

const usage = `Usage: evalspan [--json 1] COMMAND

Run:
  preview PLAN                          Show offline what a plan would run
  run PLAN                              Show the preview, ask you to confirm, then run it

Read:
  show ID                               Open a batch's result again

Adapters:
  adapter list                          List registered adapters and what each describes
  adapter register NAME PROGRAM [ARG...]  Register PROGRAM, run with ARGs, as adapter NAME
  adapter remove NAME                   Remove a registered adapter

Options:
  --json 1   Write one versioned JSON object to stdout
  --help     Show this help
`

// Env is what a command can see of the process it runs in.
type Env struct {
	Getenv    func(string) string
	LookupEnv func(string) (string, bool)
	Stdout    io.Writer
	Stderr    io.Writer
}

// OSEnv is the real process environment.
func OSEnv() Env {
	return Env{Getenv: os.Getenv, LookupEnv: os.LookupEnv, Stdout: os.Stdout, Stderr: os.Stderr}
}

// commandLine is the parsed arguments.
type commandLine struct {
	json        bool
	help        bool
	words       []string // command words and positional arguments
	passthrough []string // a program and its arguments, taken verbatim
	parseErr    *Error
}

// Main runs one command and returns its exit code.
func Main(args []string, env Env) (code int) {
	req := parse(args)
	out := output{json: req.json, stdout: env.Stdout, stderr: env.Stderr}
	action := ""
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintf(env.Stderr, "evalspan: internal error: %v\n%s", r, debug.Stack())
			code = out.failure(action, internal("internal_error", "EvalSpan failed unexpectedly. This is a bug in EvalSpan"))
		}
	}()

	if req.parseErr != nil {
		return out.failure("", req.parseErr)
	}
	if req.help || len(req.words) == 0 {
		if len(req.words) == 0 && !req.help {
			fmt.Fprint(env.Stderr, usage)
			return out.failure("", invalid("missing_command", "no command given"))
		}
		return out.success("help", map[string]string{"usage": usage}, usage)
	}

	switch req.words[0] {
	case "preview", "run", "show":
		action = req.words[0]
		cmd := map[string]func(commandContext) int{"preview": previewCommand, "run": runCommand, "show": showCommand}[action]
		return cmd(commandContext{env: env, out: out, action: action, args: req.words[1:], passthrough: req.passthrough})
	case "adapter":
		if len(req.words) < 2 {
			return out.failure("", usageError("missing_command", "adapter needs a command: list, register or remove"))
		}
		action = "adapter." + req.words[1]
		cmd, ok := adapterCommands[req.words[1]]
		if !ok {
			return out.failure("", usageError("unknown_command", "unknown command %q", "adapter "+req.words[1]))
		}
		return cmd(commandContext{env: env, out: out, action: action, args: req.words[2:], passthrough: req.passthrough})
	default:
		return out.failure("", usageError("unknown_command", "unknown command %q", req.words[0]))
	}
}

func usageError(code, format string, args ...any) *Error {
	e := invalid(code, format, args...)
	e.NextAction = "Run evalspan --help for the commands."
	return e
}

// commandContext is what a command receives.
type commandContext struct {
	env         Env
	out         output
	action      string
	args        []string
	passthrough []string
}

func (c commandContext) fail(e *Error) int { return c.out.failure(c.action, e) }

// parse reads flags anywhere before a passed-through program. `--` ends the
// flags, and for `adapter register` the program's own arguments are taken
// verbatim, so they can carry flags of their own.
func parse(args []string) commandLine {
	var req commandLine
	setErr := func(e *Error) {
		if req.parseErr == nil {
			req.parseErr = e
		}
	}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--":
			req.passthrough = append([]string{}, args[i+1:]...)
			return req
		case arg == "--json" || strings.HasPrefix(arg, "--json="):
			version := strings.TrimPrefix(arg, "--json=")
			if arg == "--json" {
				if i+1 >= len(args) {
					setErr(usageError("invalid_flag", "--json needs a version, such as --json %d", JSONVersion))
					continue
				}
				i++
				version = args[i]
			}
			req.json = true
			if version != fmt.Sprint(JSONVersion) {
				e := invalid("json_version_unsupported", "JSON output version %q isn't supported", version)
				e.Details = map[string]any{"supported": []int{JSONVersion}}
				e.NextAction = fmt.Sprintf("Use --json %d.", JSONVersion)
				req.parseErr = e
				return req
			}
		case arg == "--help" || arg == "-h":
			req.help = true
		case strings.HasPrefix(arg, "-") && arg != "-":
			setErr(usageError("unknown_flag", "unknown flag %q", arg))
		default:
			if takesProgram(req.words) {
				req.passthrough = append([]string{}, args[i:]...)
				return req
			}
			req.words = append(req.words, arg)
		}
	}
	return req
}

// takesProgram reports whether the next positional argument starts a
// program to pass through verbatim.
func takesProgram(words []string) bool {
	return len(words) == 3 && words[0] == "adapter" && words[1] == "register"
}
