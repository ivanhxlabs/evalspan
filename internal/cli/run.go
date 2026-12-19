package cli

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os/signal"
	"strconv"
	"strings"
	"syscall"

	"github.com/ivanhxlabs/evalspan/internal/adapter"
	"github.com/ivanhxlabs/evalspan/internal/batch"
	"github.com/ivanhxlabs/evalspan/internal/check"
	"github.com/ivanhxlabs/evalspan/internal/home"
	"github.com/ivanhxlabs/evalspan/internal/plan"
	"github.com/ivanhxlabs/evalspan/internal/trial"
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
	Trials int            `json:"trials"`
	Inputs []previewInput `json:"inputs"`
	Setup  *previewSetup  `json:"setup"`
	Checks []check.Check  `json:"checks"`
}

type previewInput struct {
	Entry       string `json:"entry"`
	Source      string `json:"source"`
	Destination string `json:"destination"`
}

const setupWarning = "runs as you, outside any sandbox, in the workspace before the harness starts"

type previewSetup struct {
	Script  string `json:"script"`
	Path    string `json:"path"`
	Runs    string `json:"runs"`
	Seconds int    `json:"timeoutSeconds"`
}

type previewTarget struct {
	Name    string           `json:"name"`
	Adapter string           `json:"adapter"`
	Model   string           `json:"model"`
	Harness *adapter.Version `json:"harness"`
	Program string           `json:"program"`
}

type previewLaunches struct {
	Trials int `json:"trials"`
	Judge  int `json:"judge"`
	Total  int `json:"total"`
}

type prepared struct {
	plan    *plan.Plan
	regs    map[string]adapter.Registration
	preview previewData
	folder  *home.Folder
	home    home.Home
}

func (p *prepared) close() {
	if p.folder != nil {
		_ = p.folder.Close()
	}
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
	for _, cs := range p.Cases {
		if err := trial.CheckDestinations(cs, c.env.Getenv); err != nil {
			if _, ok := errors.AsType[*trial.TempError](err); ok {
				return nil, internal("temporary_folder_unusable", "can't check where the inputs go: %v", err)
			}
			return nil, invalid("plan_invalid", "can't place the inputs: %v", err)
		}
	}
	h, folder, err := home.Open(c.env.Getenv)
	if err != nil {
		return nil, homeError(err)
	}
	prep := &prepared{plan: p, regs: map[string]adapter.Registration{}, folder: folder, home: h}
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
		target := previewTarget{Name: t.Name, Adapter: t.Adapter, Model: t.Model}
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
		for _, short := range *desc.ShortModelNames {
			if short == t.Model {
				e := invalid("plan_model_short_name", "target %q uses model %q, a short name that adapter %q lists; write the full model name", t.Name, t.Model, t.Adapter)
				e.Details = map[string]any{"target": t.Name, "model": t.Model}
				return nil, e
			}
		}
		harness := desc.Harness
		target.Harness = &harness
		preview.Targets = append(preview.Targets, target)
	}
	for _, cs := range p.Cases {
		previewed := previewCase{Case: cs.Ref(), Name: cs.Name, Prompt: cs.Prompt, Trials: p.TrialsFor(cs), Inputs: []previewInput{}, Checks: cs.Checks}
		for _, in := range cs.Inputs {
			previewed.Inputs = append(previewed.Inputs, previewInput{Entry: in.Entry, Source: in.From, Destination: in.To})
		}
		if cs.Setup != nil {
			previewed.Setup = &previewSetup{Script: cs.Setup.Entry, Path: cs.Setup.Path, Runs: setupWarning, Seconds: int(plan.SetupLimit.Seconds())}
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

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	var evals []batch.Evaluation
	for _, t := range pr.plan.Targets {
		ev := batch.Evaluation{Target: t.Name, Adapter: t.Adapter, Model: t.Model, Trials: []batch.Trial{}}
		for _, cs := range pr.plan.Cases {
			for i := range pr.plan.TrialsFor(cs) {
				trial, err := owner.Run(ctx, batch.Launch{Target: t, Registration: pr.regs[t.Name], Case: cs, Trial: i + 1})
				if err != nil {
					return c.fail(batchError(err))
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

func batchError(err error) *Error {
	if errors.Is(err, context.Canceled) {
		return internal("batch_interrupted", "batch interrupted: %v", err)
	}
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
		fmt.Fprintf(&b, "  harness: %s %s\n", terminalText(t.Harness.Name), terminalText(t.Harness.Version))
		fmt.Fprintf(&b, "  program: %s\n", terminalText(t.Program))
	}
	b.WriteString("\n")
	for _, cs := range p.Cases {
		title := cs.Case
		if cs.Name != "" {
			title += " (" + cs.Name + ")"
		}
		fmt.Fprintf(&b, "Case %s, %d trial(s) per target\n", terminalText(title), cs.Trials)
		fmt.Fprintf(&b, "  prompt: %s\n", terminalText(cs.Prompt))
		for _, in := range cs.Inputs {
			fmt.Fprintf(&b, "  input %s: copied to %s in the workspace\n", terminalText(in.Entry), terminalText(in.Destination))
		}
		if cs.Setup != nil {
			fmt.Fprintf(&b, "  setup script %s (%s): %s, with a %d-second limit\n", terminalText(cs.Setup.Script), terminalText(cs.Setup.Path), cs.Setup.Runs, cs.Setup.Seconds)
		}
		for _, ch := range cs.Checks {
			info := ch.Info()
			fmt.Fprintf(&b, "  check %s (%s, %s): %s\n", terminalText(info.Name), info.Type, info.Category, terminalText(info.Expected))
		}
	}
	fmt.Fprintf(&b, "\nLaunches: %d trial(s), %d judge vote(s), %d in total\n", p.Launches.Trials, p.Launches.Judge, p.Launches.Total)
	b.WriteString("Tools granted: none\n")
	scripts := 0
	for _, cs := range p.Cases {
		if cs.Setup != nil {
			scripts++
		}
	}
	if scripts > 0 {
		fmt.Fprintf(&b, "Setup scripts: %d. Each %s. Only run suites you trust.\n", scripts, setupWarning)
	} else {
		b.WriteString("Setup scripts: none\n")
	}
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
