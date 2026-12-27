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
  preview PLAN [--case SUITE:ID]... [--target NAME]... [--skill NAME]... [--agent NAME]...
                                        Show offline what a plan would run
  run PLAN [--case SUITE:ID]... [--target NAME]... [--skill NAME]... [--agent NAME]...
                                        Show the preview, ask you to confirm, then run it

Read:
  show ID                               Open a batch's result again

Adapters:
  adapter list                          List registered adapters and what each describes
  adapter register NAME PROGRAM [ARG...]  Register PROGRAM, run with ARGs, as adapter NAME
  adapter remove NAME                   Remove a registered adapter
  adapter check NAME                    Check an adapter offline against the fake model service

Options:
  --json 1   Write one versioned JSON object to stdout
  --help     Show this help
`

type Env struct {
	Getenv    func(string) string
	LookupEnv func(string) (string, bool)
	Stdin     io.Reader
	Stdout    io.Writer
	Stderr    io.Writer
}

func OSEnv() Env {
	return Env{Getenv: os.Getenv, LookupEnv: os.LookupEnv, Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr}
}

type commandLine struct {
	json        bool
	help        bool
	cases       []string
	targets     []string
	skills      []string
	agents      []string
	words       []string
	passthrough []string
	parseErr    *Error
}

func Main(args []string, env Env) (code int) {
	if len(args) > 0 && args[0] == "adapter-exec" {
		return adapterExecMain(args[1:], env)
	}
	req := parse(args)
	if len(req.words) > 0 && req.words[0] == "adapter-exec" {
		_, _ = fmt.Fprintln(env.Stderr, "evalspan: adapter-exec takes no flags")
		return exitInvalid
	}
	out := output{json: req.json, stdout: env.Stdout, stderr: env.Stderr}
	action := ""
	defer func() {
		if r := recover(); r != nil {
			out.diagnosticf("evalspan: internal error: %v\n%s", r, debug.Stack())
			code = out.failure(action, internal("internal_error", "EvalSpan failed unexpectedly. This is a bug in EvalSpan"))
		}
	}()

	if req.parseErr != nil {
		return out.failure("", req.parseErr)
	}
	if req.help || len(req.words) == 0 {
		if len(req.words) == 0 && !req.help {
			out.diagnosticf("%s", usage)
			return out.failure("", invalid("missing_command", "no command given"))
		}
		return out.success("help", map[string]string{"usage": usage}, usage)
	}

	table, key, args, name := commands, req.words[0], req.words[1:], req.words[0]
	if key == "adapter" {
		if len(args) == 0 {
			return out.failure("", usageError("missing_command", "adapter needs a command: list, register, remove or check"))
		}
		table, key, args, name = adapterCommands, args[0], args[1:], "adapter "+args[0]
	}
	cmd, ok := table[key]
	if !ok {
		return out.failure("", usageError("unknown_command", "unknown command %q", name))
	}
	if name != "preview" && name != "run" {
		if len(req.cases) > 0 {
			return out.failure("", usageError("invalid_flag", "--case is only supported by preview and run"))
		}
		if len(req.targets) > 0 {
			return out.failure("", usageError("invalid_flag", "--target is only supported by preview and run"))
		}
		if len(req.skills) > 0 {
			return out.failure("", usageError("invalid_flag", "--skill is only supported by preview and run"))
		}
		if len(req.agents) > 0 {
			return out.failure("", usageError("invalid_flag", "--agent is only supported by preview and run"))
		}
	}
	action = strings.Replace(name, " ", ".", 1)
	return cmd(commandContext{env: env, out: out, action: action, args: args, passthrough: req.passthrough, cases: req.cases, targets: req.targets, skills: req.skills, agents: req.agents})
}

var commands = map[string]func(commandContext) int{
	"preview": previewCommand,
	"run":     runCommand,
	"show":    showCommand,
}

func usageError(code, format string, args ...any) *Error {
	e := invalid(code, format, args...)
	e.NextAction = "Run evalspan --help for the commands."
	return e
}

type commandContext struct {
	env         Env
	out         output
	action      string
	args        []string
	passthrough []string
	cases       []string
	targets     []string
	skills      []string
	agents      []string
}

func (c commandContext) fail(e *Error) int { return c.out.failure(c.action, e) }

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
		case arg == "--case" || strings.HasPrefix(arg, "--case="):
			val, ok := flagValue(args, &i, "--case", setErr)
			if ok {
				req.cases = append(req.cases, val)
			}
		case arg == "--target" || strings.HasPrefix(arg, "--target="):
			val, ok := flagValue(args, &i, "--target", setErr)
			if ok {
				req.targets = append(req.targets, val)
			}
		case arg == "--skill" || strings.HasPrefix(arg, "--skill="):
			val, ok := flagValue(args, &i, "--skill", setErr)
			if ok {
				req.skills = append(req.skills, val)
			}
		case arg == "--agent" || strings.HasPrefix(arg, "--agent="):
			val, ok := flagValue(args, &i, "--agent", setErr)
			if ok {
				req.agents = append(req.agents, val)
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

func takesProgram(words []string) bool {
	return len(words) == 3 && words[0] == "adapter" && words[1] == "register"
}

func flagValue(args []string, i *int, flag string, setErr func(*Error)) (string, bool) {
	arg := args[*i]
	val := strings.TrimPrefix(arg, flag+"=")
	if arg == flag {
		if *i+1 >= len(args) || args[*i+1] == "-h" || strings.HasPrefix(args[*i+1], "--") {
			setErr(usageError("invalid_flag", "%s needs a value", flag))
			return "", false
		}
		*i++
		val = args[*i]
	}
	if strings.TrimSpace(val) == "" {
		setErr(usageError("invalid_flag", "%s can't be blank", flag))
		return "", false
	}
	return val, true
}
