package cli

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/adapter"
	"github.com/ivanhxlabs/evalspan/internal/batch"
	"github.com/ivanhxlabs/evalspan/internal/home"
	"github.com/ivanhxlabs/evalspan/internal/plan"
)

// previewData is what `preview` reports and `run` shows before asking.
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
	Checks []previewCheck `json:"checks"`
}

type previewCheck struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Category string `json:"category"`
	Target   string `json:"target"`
	Pattern  string `json:"pattern"`
	Flags    string `json:"flags,omitempty"`
	Match    string `json:"match"`
	Expected string `json:"expected"`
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

// prepared is a plan checked against the registered adapters.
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

// prepare reads the plan and resolves each target's adapter. It never runs
// an adapter's `run`, and never sends anything to a model. A project file
// names an adapter, but only `adapter register` can bind it to a program.
func prepare(c commandContext, usage string) (*prepared, *Error) {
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
	pr := &prepared{plan: p, regs: map[string]adapter.Registration{}, folder: folder, home: h}
	regs, err := adapter.Load(folder)
	if err != nil {
		pr.close()
		return nil, registryError(err)
	}
	pv := previewData{Plan: p.Path}
	for _, t := range p.Targets {
		pt := previewTarget{Name: t.Name, Adapter: t.Adapter, Model: t.Model}
		if adapter.IsBuiltIn(t.Adapter) {
			pr.close()
			e := invalid("adapter_not_built", "target %q names built-in adapter %q, which isn't built in this EvalSpan yet", t.Name, t.Adapter)
			e.Details = map[string]any{"target": t.Name, "adapter": t.Adapter}
			return nil, e
		}
		reg, ok := adapter.Find(regs, t.Adapter)
		if !ok {
			pr.close()
			e := invalid("adapter_not_registered", "target %q names adapter %q, which isn't registered", t.Name, t.Adapter)
			e.Details = map[string]any{"target": t.Name, "adapter": t.Adapter}
			e.NextAction = "A plan can name an adapter but never register one. Register it yourself with: evalspan adapter register " + shellQuote(t.Adapter) + " PROGRAM [ARG...]"
			return nil, e
		}
		pr.regs[t.Name] = reg
		pt.Program = strings.Join(append([]string{reg.Program}, quoteAll(reg.Args)...), " ")
		// describe sends nothing to a model, so the preview stays offline.
		desc, err := adapter.Describe(reg, folder, c.env.Getenv, c.env.Stderr)
		if err != nil {
			pr.close()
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
				pr.close()
				e := invalid("plan_model_short_name", "target %q uses model %q, a short name that adapter %q lists; write the full model name", t.Name, t.Model, t.Adapter)
				e.Details = map[string]any{"target": t.Name, "model": t.Model}
				return nil, e
			}
		}
		harness := desc.Harness
		pt.Harness = &harness
		pv.Targets = append(pv.Targets, pt)
	}
	for _, cs := range p.Cases {
		pc := previewCase{Case: cs.Ref(), Name: cs.Name, Prompt: cs.Prompt, Trials: p.TrialsFor(cs)}
		for _, ch := range cs.Checks {
			pc.Checks = append(pc.Checks, previewCheck{
				Name: ch.Name, Type: ch.Type, Category: ch.Category, Target: ch.Target,
				Pattern: ch.Pattern, Flags: ch.Flags, Match: ch.Match, Expected: batch.Expected(ch),
			})
		}
		pv.Cases = append(pv.Cases, pc)
		if pc.Trials > (math.MaxInt-pv.Launches.Trials)/len(p.Targets) {
			pr.close()
			return nil, invalid("plan_invalid", "the total number of trial launches exceeds %d", math.MaxInt)
		}
		pv.Launches.Trials += pc.Trials * len(p.Targets)
	}
	pv.Launches.Total = pv.Launches.Trials
	pr.preview = pv
	return pr, nil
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

	var evals []batch.Evaluation
	for _, t := range pr.plan.Targets {
		ev := batch.Evaluation{Target: t.Name, Adapter: t.Adapter, Model: t.Model, Trials: []batch.Trial{}}
		for _, cs := range pr.plan.Cases {
			for i := range pr.plan.TrialsFor(cs) {
				trial, err := owner.Run(batch.Launch{Target: t, Registration: pr.regs[t.Name], Case: cs, Trial: i + 1})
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

// batchError keeps the code and advice for a folder another account can
// change, and reports anything else as EvalSpan failing to save the batch.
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
			// What was asked, expected and seen come before any verdict.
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

// Keep each untrusted value on one line, without terminal or bidi controls.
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
