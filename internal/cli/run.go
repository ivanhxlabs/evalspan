package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/ivanhxlabs/evalspan/internal/adapter"
	"github.com/ivanhxlabs/evalspan/internal/batch"
	"github.com/ivanhxlabs/evalspan/internal/check"
	"github.com/ivanhxlabs/evalspan/internal/claudecode"
	"github.com/ivanhxlabs/evalspan/internal/events"
	"github.com/ivanhxlabs/evalspan/internal/home"
	"github.com/ivanhxlabs/evalspan/internal/plan"
)

type previewData struct {
	Plan     string          `json:"plan"`
	Cases    []previewCase   `json:"cases"`
	Targets  []previewTarget `json:"targets"`
	Launches previewLaunches `json:"launches"`
}

type previewCase struct {
	Case   string         `json:"case"`
	Name   string         `json:"name,omitempty"`
	Prompt string         `json:"prompt"`
	Setup  *string        `json:"setup"`
	Trials int            `json:"trials"`
	Checks []previewCheck `json:"checks"`
}

type previewCheck struct {
	check.Regex
	Expected string `json:"expected"`
}

type previewTarget struct {
	Name    string             `json:"name"`
	Adapter string             `json:"adapter"`
	Model   string             `json:"model"`
	Effort  string             `json:"effort,omitempty"`
	Harness *adapter.Version   `json:"harness"`
	Program string             `json:"program"`
	SignIn  *claudecode.SignIn `json:"signIn,omitempty"`
}

type previewLaunches struct {
	Trials int `json:"trials"`
	Judge  int `json:"judge"`
	Total  int `json:"total"`
}

type prepared struct {
	plan    *plan.Plan
	regs    map[string]adapter.Registration
	builtIn map[string]batch.BuiltIn
	preview previewData
	folder  *home.Folder
	home    home.Home
}

func (p *prepared) close() {
	if p.folder != nil {
		_ = p.folder.Close()
	}
}

func trialContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
}

func prepare(c commandContext, usage string) (_ *prepared, failure *Error) {
	if len(c.args) != 1 || len(c.passthrough) != 0 {
		return nil, usageError("invalid_arguments", "usage: %s", usage)
	}
	path := c.args[0]
	p, err := plan.Read(path)
	if err != nil {
		return nil, planError(err)
	}
	h, folder, err := home.Open(c.env.Getenv)
	if err != nil {
		return nil, homeError(err)
	}
	prep := &prepared{plan: p, regs: map[string]adapter.Registration{}, builtIn: map[string]batch.BuiltIn{}, folder: folder, home: h}
	defer func() {
		if failure != nil {
			prep.close()
		}
	}()
	regs, err := adapter.Load(folder)
	if err != nil {
		return nil, registryError(err)
	}
	preview := previewData{Plan: p.Path}
	for _, t := range p.Targets {
		target := previewTarget{Name: t.Name, Adapter: t.Adapter, Model: t.Model, Effort: t.Effort}
		if t.Adapter == claudecode.Name {
			if e := checkClaudeTarget(t); e != nil {
				return nil, e
			}
			harness, err := claudecode.Find(c.env.Getenv)
			if err != nil {
				return nil, harnessError(t, err)
			}
			ctx, stop := trialContext()
			signIn, err := harness.CheckSignIn(ctx)
			stop()
			if err != nil {
				return nil, harnessError(t, err)
			}
			prep.builtIn[t.Name] = claudeLauncher(harness, t, signIn)
			target.Harness = &adapter.Version{Name: "Claude Code", Version: harness.Version}
			target.Program = harness.Program
			target.SignIn = &signIn
			preview.Targets = append(preview.Targets, target)
			continue
		}
		for _, cs := range p.Cases {
			field := ""
			switch {
			case cs.Setup != "":
				field = "setup"
			case cs.Env != nil:
				field = "env"
			}
			if field != "" {
				e := invalid("case_field_not_built", "case %s sets %q, which only the built-in claude-code adapter supports in this EvalSpan yet, and target %q uses adapter %q", cs.Ref(), field, t.Name, t.Adapter)
				e.Details = map[string]any{"name": field, "case": cs.Ref(), "target": t.Name}
				return nil, e
			}
		}
		if t.Effort != "" {
			e := invalid("plan_setting_not_built", "target %q sets \"effort\", which only the built-in claude-code adapter supports in this EvalSpan yet", t.Name)
			e.Details = map[string]any{"name": "effort"}
			return nil, e
		}
		if adapter.IsBuiltIn(t.Adapter) {
			e := invalid("adapter_not_built", "target %q names built-in adapter %q, which isn't built in this EvalSpan yet", t.Name, t.Adapter)
			e.Details = map[string]any{"target": t.Name, "adapter": t.Adapter}
			return nil, e
		}
		reg, ok := adapter.Find(regs, t.Adapter)
		if !ok {
			e := invalid("adapter_not_registered", "target %q names adapter %q, which isn't registered", t.Name, t.Adapter)
			e.Details = map[string]any{"target": t.Name, "adapter": t.Adapter}
			e.NextAction = "A plan can name an adapter but never register one. Register it yourself with: evalspan adapter register " + shellQuote(t.Adapter) + " PROGRAM [ARG...]"
			return nil, e
		}
		prep.regs[t.Name] = reg
		target.Program = strings.Join(append([]string{reg.Program}, quoteAll(reg.Args)...), " ")
		desc, err := adapter.Describe(reg, folder, c.env.Getenv, c.env.Stderr)
		if err != nil {
			if errors.Is(err, adapter.ErrNotRegistered) {
				return nil, notRegistered(t.Adapter)
			}
			var de *adapter.DescribeError
			if !errors.As(err, &de) {
				return nil, registryError(err)
			}
			return nil, describeError(err)
		}
		if e := checkShortName(t, *desc.ShortModelNames); e != nil {
			return nil, e
		}
		harness := desc.Harness
		target.Harness = &harness
		preview.Targets = append(preview.Targets, target)
	}
	for _, cs := range p.Cases {
		previewed := previewCase{Case: cs.Ref(), Name: cs.Name, Prompt: cs.Prompt, Trials: p.TrialsFor(cs)}
		if cs.Setup != "" {
			setup := cs.Setup
			previewed.Setup = &setup
		}
		for _, ch := range cs.Checks {
			previewed.Checks = append(previewed.Checks, previewCheck{Regex: ch, Expected: ch.Expected()})
		}
		preview.Cases = append(preview.Cases, previewed)
		if previewed.Trials > (math.MaxInt-preview.Launches.Trials)/len(p.Targets) {
			return nil, invalid("plan_invalid", "the total number of trial launches exceeds %d", math.MaxInt)
		}
		preview.Launches.Trials += previewed.Trials * len(p.Targets)
	}
	preview.Launches.Total = preview.Launches.Trials
	prep.preview = preview
	return prep, nil
}

func checkClaudeTarget(t plan.Target) *Error {
	if e := checkShortName(t, claudecode.ShortModelNames); e != nil {
		return e
	}
	if t.Effort != "" && !slices.Contains(claudecode.Efforts, t.Effort) {
		e := invalid("plan_invalid", "target %q sets effort %q; Claude Code accepts %s", t.Name, t.Effort, strings.Join(claudecode.Efforts, ", "))
		e.Details = map[string]any{"target": t.Name, "effort": t.Effort}
		return e
	}
	return nil
}

func checkShortName(t plan.Target, shortNames []string) *Error {
	if !slices.Contains(shortNames, t.Model) {
		return nil
	}
	e := invalid("plan_model_short_name", "target %q uses model %q, a short name that adapter %q lists; write the full model name", t.Name, t.Model, t.Adapter)
	e.Details = map[string]any{"target": t.Name, "model": t.Model}
	return e
}

func harnessError(t plan.Target, err error) *Error {
	var p *claudecode.Problem
	if !errors.As(err, &p) {
		return internal("harness_unavailable", "target %q: %v", t.Name, err)
	}
	e := invalid(p.Code, "target %q: %v", t.Name, err)
	e.Details = map[string]any{"target": t.Name, "adapter": t.Adapter}
	if p.Code == "harness_signed_out" {
		e.Exit = exitRefused
		e.NextAction = "Sign in to Claude Code yourself with claude, then preview again. EvalSpan never signs in for you."
	}
	return e
}

func planError(err error) *Error {
	var pe *plan.Error
	if !errors.As(err, &pe) {
		return internal("internal_error", "%v", err)
	}
	e := invalid(pe.Code, "%s", pe.Message)
	if pe.Field != "" {
		e.Details = map[string]any{"name": pe.Field}
	}
	return e
}

func previewCommand(c commandContext) int {
	pr, e := prepare(c, "evalspan preview PLAN")
	if e != nil {
		return c.fail(e)
	}
	defer pr.close()
	return c.out.success(c.action, pr.preview, formatPreview(pr.preview))
}

func runCommand(c commandContext) int {
	pr, e := prepare(c, "evalspan run PLAN")
	if e != nil {
		return c.fail(e)
	}
	defer pr.close()
	text := formatPreview(pr.preview)
	question := fmt.Sprintf("Launch %d trials now?", pr.preview.Launches.Total)
	if e := confirm(c.env.LookupEnv, text, question); e != nil {
		return c.fail(e)
	}
	folder := pr.folder
	if folder == nil {
		var err error
		if folder, err = pr.home.Create(); err != nil {
			return c.fail(homeError(err))
		}
		pr.folder = folder
	}
	owner, err := batch.Begin(folder, pr.plan, c.env.Getenv)
	if err != nil {
		return c.fail(batchError(err))
	}
	defer owner.Close()
	if _, err := fmt.Fprintf(c.env.Stderr, "Batch %s\n", owner.ID); err != nil {
		return c.fail(internal("batch_id_unwritable", "can't write the batch ID to stderr: %v", err))
	}

	ctx, stop := trialContext()
	defer stop()
	var evals []batch.Evaluation
	for _, t := range pr.plan.Targets {
		ev := batch.Evaluation{Target: t.Name, Adapter: t.Adapter, Model: t.Model, Trials: []batch.Trial{}}
		for _, cs := range pr.plan.Cases {
			for i := range pr.plan.TrialsFor(cs) {
				launch := batch.Launch{Target: t, Registration: pr.regs[t.Name], Case: cs, Trial: i + 1}
				launch.BuiltIn = pr.builtIn[t.Name]
				trial, err := owner.Run(ctx, launch)
				if err != nil {
					return c.fail(batchError(err))
				}
				if ctx.Err() != nil {
					return c.fail(&Error{Exit: 3, Code: "run_interrupted", Message: fmt.Sprintf("Batch %s was interrupted. %s", owner.ID, terminalText(trial.Problem))})
				}
				ev.Trials = append(ev.Trials, trial)
			}
		}
		evals = append(evals, ev)
	}
	result, err := owner.Finish(evals, pr.preview.Launches.Total)
	if err != nil {
		return c.fail(batchError(err))
	}
	if code := c.out.success(c.action, result, formatResult(result)); code != exitOK {
		return code
	}
	return result.ExitCode
}

func claudeLauncher(h *claudecode.Harness, t plan.Target, confirmed claudecode.SignIn) batch.BuiltIn {
	return func(ctx context.Context, cs plan.Case, harnessOutput, events io.Writer) (err error) {
		trial, err := h.Prepare(ctx, claudecode.Request{Prompt: cs.Prompt, Model: t.Model, Effort: t.Effort, SetupScript: cs.SetupScript, Env: cs.Env, HarnessOutput: harnessOutput})
		if err != nil {
			var p *claudecode.Problem
			if errors.As(err, &p) {
				return &batch.SetupError{Message: err.Error()}
			}
			return &batch.SetupError{Message: fmt.Sprintf("the trial home couldn't be prepared: %v", err)}
		}
		defer func() { err = errors.Join(err, trial.Close()) }()
		if trial.SignIn != confirmed {
			return &batch.SetupError{Message: "Claude Code's sign-in method or billing type changed after confirmation. Preview again before launching"}
		}
		return trial.Run(ctx, events)
	}
}

func batchError(err error) *Error {
	var unsafe *home.UnsafeError
	if errors.As(err, &unsafe) {
		return unsafeHome(unsafe)
	}
	return internal("batch_unwritable", "the batch couldn't be saved: %v", err)
}

func showCommand(c commandContext) int {
	if len(c.args) != 1 || len(c.passthrough) != 0 {
		return c.fail(usageError("invalid_arguments", "usage: evalspan show ID"))
	}
	id := c.args[0]
	_, folder, err := home.Open(c.env.Getenv)
	if err != nil {
		return c.fail(homeError(err))
	}
	if folder != nil {
		defer func() { _ = folder.Close() }()
	}
	result, err := batch.Load(folder, id)
	switch {
	case errors.Is(err, batch.ErrNotFound):
		e := invalid("not_found", "no batch has ID %q", id)
		e.NextAction = "Use the batch ID that run printed."
		return c.fail(e)
	case errors.Is(err, batch.ErrUnfinished):
		return c.fail(invalid("batch_unfinished", "batch %s has no result yet", id))
	case err != nil:
		var unsafe *home.UnsafeError
		if errors.As(err, &unsafe) {
			return c.fail(unsafeHome(unsafe))
		}
		return c.fail(internal("batch_unreadable", "%v", err))
	}
	return c.out.success(c.action, result, formatResult(result))
}

func formatPreview(p previewData) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Plan %s\n\n", terminalText(p.Plan))
	for _, t := range p.Targets {
		fmt.Fprintf(&b, "Target %s: adapter %s, model %s\n", terminalText(t.Name), terminalText(t.Adapter), terminalText(t.Model))
		if t.Effort != "" {
			fmt.Fprintf(&b, "  effort: %s\n", terminalText(t.Effort))
		}
		fmt.Fprintf(&b, "  harness: %s %s\n", terminalText(t.Harness.Name), terminalText(t.Harness.Version))
		fmt.Fprintf(&b, "  program: %s\n", terminalText(t.Program))
		if t.SignIn != nil {
			method := t.SignIn.Method
			if method == "" {
				method = "method not reported"
			}
			fmt.Fprintf(&b, "  sign-in: %s, %s\n", terminalText(method), terminalText(t.SignIn.Billing))
		}
	}
	b.WriteString("\n")
	for _, cs := range p.Cases {
		title := cs.Case
		if cs.Name != "" {
			title += " (" + cs.Name + ")"
		}
		fmt.Fprintf(&b, "Case %s, %d trial(s) per target\n", terminalText(title), cs.Trials)
		fmt.Fprintf(&b, "  prompt: %s\n", terminalText(cs.Prompt))
		if cs.Setup != nil {
			fmt.Fprintf(&b, "  setup script: %s (runs as you, outside any sandbox, before the harness starts)\n", terminalText(*cs.Setup))
		}
		for _, ch := range cs.Checks {
			fmt.Fprintf(&b, "  check %s (%s, %s): %s\n", terminalText(ch.Name), ch.Type, ch.Category, terminalText(ch.Expected))
		}
	}
	fmt.Fprintf(&b, "\nLaunches: %d trial(s), %d judge vote(s), %d in total\n", p.Launches.Trials, p.Launches.Judge, p.Launches.Total)
	b.WriteString("Tools granted: none\n")
	return b.String()
}

func formatResult(r batch.Result) string {
	var b strings.Builder
	for _, e := range r.Evaluations {
		for _, t := range e.Trials {
			fmt.Fprintf(&b, "%s on %s, trial %d\n", terminalText(t.Case), terminalText(e.Target), t.Trial)
			fmt.Fprintf(&b, "  asked: %s\n", terminalText(t.Asked))
			for _, f := range t.Findings {
				fmt.Fprintf(&b, "  check %s\n", terminalText(f.Check))
				fmt.Fprintf(&b, "    expected: %s\n", terminalText(f.Expected))
				fmt.Fprintf(&b, "    seen: %s\n", terminalText(f.Seen))
				fmt.Fprintf(&b, "    finding: %s, %s\n", strings.ToUpper(string(f.Outcome)), terminalText(f.Reason))
			}
			fmt.Fprintf(&b, "  trial: %s\n", t.Status)
			if t.Problem != "" {
				fmt.Fprintf(&b, "  problem: %s\n", terminalText(t.Problem))
			}
			if t.ReportedModel != nil && *t.ReportedModel != e.Model {
				fmt.Fprintf(&b, "  model: the plan named %s and the adapter reported %s\n", terminalText(e.Model), terminalText(*t.ReportedModel))
			} else if t.ReportedModel != nil {
				fmt.Fprintf(&b, "  model: %s\n", terminalText(*t.ReportedModel))
			} else {
				b.WriteString("  model: not reported\n")
			}
			if t.Effort != nil && t.EffortSource != nil {
				fmt.Fprintf(&b, "  effort: %s (%s)\n", terminalText(*t.Effort), terminalText(*t.EffortSource))
			} else if t.Effort != nil {
				fmt.Fprintf(&b, "  effort: %s\n", terminalText(*t.Effort))
			}
			switch {
			case t.Usage != nil && t.Usage.Cost != nil:
				fmt.Fprintf(&b, "  usage: %s input and %s output tokens, cost %s\n", count(t.Usage.InputTokens), count(t.Usage.OutputTokens), cost(t.Usage))
			case t.Usage != nil:
				fmt.Fprintf(&b, "  usage: %s input and %s output tokens, cost unknown: %s\n", count(t.Usage.InputTokens), count(t.Usage.OutputTokens), terminalText(*t.CostUnknown))
			case t.CostUnknown != nil:
				fmt.Fprintf(&b, "  usage: unknown: %s\n", terminalText(*t.CostUnknown))
			}
		}
	}
	c := r.Counts
	fmt.Fprintf(&b, "\nBatch %s: %s\n", r.Batch, r.Outcome)
	fmt.Fprintf(&b, "  trials: %d planned, %d completed, %d incomplete, %d set aside\n", c.PlannedTrials, c.CompletedTrials, c.IncompleteTrials, c.SetAside)
	fmt.Fprintf(&b, "  checks: %d passed, %d failed, %d inconclusive, %d grader errors\n", c.Passed, c.Failed, c.Inconclusive, c.GraderErrors)
	fmt.Fprintf(&b, "  open it again with: evalspan show %s\n", r.Batch)
	return b.String()
}

func count(n *int64) string {
	if n == nil {
		return "unknown"
	}
	return strconv.FormatInt(*n, 10)
}

func cost(u *events.Usage) string {
	if u.Cost == nil {
		return "unknown"
	}
	text := "$" + strconv.FormatFloat(*u.Cost, 'f', -1, 64)
	if u.Estimated == nil {
		text += " (estimate status unknown)"
	} else if *u.Estimated {
		text += " (estimated)"
	}
	return text
}

func terminalText(s string) string {
	var b strings.Builder
	for _, r := range s {
		if strconv.IsPrint(r) {
			b.WriteRune(r)
		} else {
			quoted := strconv.QuoteRune(r)
			b.WriteString(quoted[1 : len(quoted)-1])
		}
	}
	return b.String()
}
