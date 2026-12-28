package cli

import (
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"strconv"
	"strings"
)

const usage = `Usage: evalspan [--json 1] COMMAND

Run:
  preview PLAN [--case SUITE:ID]... [--target NAME]... [--skill NAME]... [--agent NAME]... [--tag TAG]...
                                        Show offline what a plan would run
  run PLAN [--case SUITE:ID]... [--target NAME]... [--skill NAME]... [--agent NAME]... [--tag TAG]...
                                        Show the preview, ask you to confirm, then run it

Read:
  history [--limit N] [--cursor TOKEN]  List saved batches and their status
  show ID [--case SUITE:ID]... [--target NAME]... [--model NAME]... [--agent NAME]... [--tag TAG]...
          [--check NAME]... [--outcome OUTCOME]... [--change KIND]... [--status STATUS]...
          [--limit N] [--cursor TOKEN]  Open a batch, evaluation, trial, finding or piece of evidence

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
	tags        []string
	models      []string
	checks      []string
	outcomes    []string
	changes     []string
	statuses    []string
	limit       *int
	cursor      string
	hasCursor   bool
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
	if e := validateCommandFlags(name, req); e != nil {
		return out.failure("", e)
	}
	action = strings.Replace(name, " ", ".", 1)
	return cmd(commandContext{
		env:         env,
		out:         out,
		action:      action,
		args:        args,
		passthrough: req.passthrough,
		cases:       req.cases,
		targets:     req.targets,
		skills:      req.skills,
		agents:      req.agents,
		tags:        req.tags,
		models:      req.models,
		checks:      req.checks,
		outcomes:    req.outcomes,
		changes:     req.changes,
		statuses:    req.statuses,
		limit:       req.limit,
		cursor:      req.cursor,
	})
}

func validateCommandFlags(name string, req commandLine) *Error {
	isRunOrPreview := name == "preview" || name == "run"
	isShow := name == "show"
	isHistory := name == "history"
	if !isRunOrPreview && !isShow {
		if len(req.cases) > 0 {
			return usageError("invalid_flag", "--case is only supported by preview, run and show")
		}
		if len(req.targets) > 0 {
			return usageError("invalid_flag", "--target is only supported by preview, run and show")
		}
		if len(req.agents) > 0 {
			return usageError("invalid_flag", "--agent is only supported by preview, run and show")
		}
		if len(req.tags) > 0 {
			return usageError("invalid_flag", "--tag is only supported by preview, run and show")
		}
	}
	if !isRunOrPreview && len(req.skills) > 0 {
		return usageError("invalid_flag", "--skill is only supported by preview and run")
	}
	if !isShow {
		if len(req.models) > 0 {
			return usageError("invalid_flag", "--model is only supported by show")
		}
		if len(req.checks) > 0 {
			return usageError("invalid_flag", "--check is only supported by show")
		}
		if len(req.outcomes) > 0 {
			return usageError("invalid_flag", "--outcome is only supported by show")
		}
		if len(req.changes) > 0 {
			return usageError("invalid_flag", "--change is only supported by show")
		}
		if len(req.statuses) > 0 {
			return usageError("invalid_flag", "--status is only supported by show")
		}
	}
	if !isShow && !isHistory {
		if req.limit != nil {
			return usageError("invalid_flag", "--limit is only supported by history and show")
		}
		if req.hasCursor {
			return usageError("invalid_flag", "--cursor is only supported by history and show")
		}
	}
	return nil
}

var commands = map[string]func(commandContext) int{
	"preview": previewCommand,
	"run":     runCommand,
	"history": historyCommand,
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
	tags        []string
	models      []string
	checks      []string
	outcomes    []string
	changes     []string
	statuses    []string
	limit       *int
	cursor      string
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
		case arg == "--tag" || strings.HasPrefix(arg, "--tag="):
			val, ok := flagValue(args, &i, "--tag", setErr)
			if ok {
				req.tags = append(req.tags, val)
			}
		case arg == "--model" || strings.HasPrefix(arg, "--model="):
			val, ok := flagValue(args, &i, "--model", setErr)
			if ok {
				req.models = append(req.models, val)
			}
		case arg == "--check" || strings.HasPrefix(arg, "--check="):
			val, ok := flagValue(args, &i, "--check", setErr)
			if ok {
				req.checks = append(req.checks, val)
			}
		case arg == "--outcome" || strings.HasPrefix(arg, "--outcome="):
			val, ok := flagValue(args, &i, "--outcome", setErr)
			if ok {
				req.outcomes = append(req.outcomes, val)
			}
		case arg == "--change" || strings.HasPrefix(arg, "--change="):
			val, ok := flagValue(args, &i, "--change", setErr)
			if ok {
				req.changes = append(req.changes, val)
			}
		case arg == "--status" || strings.HasPrefix(arg, "--status="):
			val, ok := flagValue(args, &i, "--status", setErr)
			if ok {
				req.statuses = append(req.statuses, val)
			}
		case arg == "--limit" || strings.HasPrefix(arg, "--limit="):
			val, ok := flagValue(args, &i, "--limit", setErr)
			if ok {
				if req.limit != nil {
					setErr(usageError("invalid_flag", "--limit can only be set once"))
				} else if n, err := strconv.Atoi(val); err != nil || n < minPageLimit || n > maxPageLimit {
					setErr(usageError("invalid_flag", "--limit must be an integer from %d to %d", minPageLimit, maxPageLimit))
				} else {
					req.limit = &n
				}
			}
		case arg == "--cursor" || strings.HasPrefix(arg, "--cursor="):
			val, ok := flagValue(args, &i, "--cursor", setErr)
			if ok {
				if req.hasCursor {
					setErr(usageError("invalid_flag", "--cursor can only be set once"))
				} else {
					req.cursor = val
					req.hasCursor = true
				}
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
