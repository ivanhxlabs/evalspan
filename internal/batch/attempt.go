package batch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/ivanhxlabs/evalspan/internal/adapter"
	"github.com/ivanhxlabs/evalspan/internal/check"
	"github.com/ivanhxlabs/evalspan/internal/events"
	"github.com/ivanhxlabs/evalspan/internal/home"
	"github.com/ivanhxlabs/evalspan/internal/plan"
	"github.com/ivanhxlabs/evalspan/internal/trial"
)

const attemptTimeout = 600 * time.Second

const maxAdapterStderr = 1 << 20

const maxEvents = 256 << 20

type Launch struct {
	Target       plan.Target
	Registration adapter.Registration
	Case         plan.Case
	Trial        int
}

type request struct {
	Contract      int      `json:"contract"`
	Batch         string   `json:"batch"`
	Case          string   `json:"case"`
	Trial         int      `json:"trial"`
	Attempt       int      `json:"attempt"`
	Prompt        string   `json:"prompt"`
	Model         string   `json:"model"`
	Tools         []string `json:"tools"`
	Workspace     string   `json:"workspace"`
	HarnessOutput string   `json:"harnessOutput"`
}

type launchRecord struct {
	Attempt  int    `json:"attempt"`
	Phase    string `json:"phase"`
	Target   string `json:"target"`
	Adapter  string `json:"adapter"`
	Case     string `json:"case"`
	Trial    int    `json:"trial"`
	Time     string `json:"time"`
	ExitCode *int   `json:"exitCode,omitempty"`
	Problem  string `json:"problem,omitempty"`
}

func (o *Owner) Run(l Launch) (Trial, error) {
	o.next++
	n := o.next
	t := Trial{Case: l.Case.Ref(), CaseName: l.Case.Name, Trial: l.Trial, Attempt: n, Asked: l.Case.Prompt, Events: map[string]int{}}
	record := launchRecord{Attempt: n, Phase: "starting", Target: l.Target.Name, Adapter: l.Registration.Name, Case: l.Case.Ref(), Trial: l.Trial}
	if err := o.log(record); err != nil {
		return t, err
	}
	dir, err := o.folder.Sub("attempts", home.CreateOrOpen)
	if err != nil {
		return t, err
	}
	defer func() { _ = dir.Close() }()
	attempt, err := dir.Sub(strconv.Itoa(n), home.CreateNew)
	if err != nil {
		return t, err
	}
	defer func() { _ = attempt.Close() }()

	folders, err := trial.Build(l.Case, o.getenv)
	if err != nil {
		return o.setupFailed(t, record, l, err.Error())
	}
	defer folders.Remove()
	setupOutput, setupErr := folders.RunSetup(l.Case.Setup, o.getenv)
	var notes []string
	if l.Case.Setup != nil {
		if err := attempt.WriteFile("setup-output", setupOutput.Bytes); err != nil {
			return t, err
		}
	}
	if setupOutput.Truncated {
		notes = append(notes, fmt.Sprintf("setup output truncated at %d bytes", trial.MaxSetupOutput))
	}
	if setupErr != nil {
		return o.setupFailed(t, record, l, strings.Join(append([]string{setupErr.Error()}, notes...), "; "))
	}
	if err := folders.Before(); err != nil {
		return o.setupFailed(t, record, l, fmt.Sprintf("the workspace couldn't be listed before the trial: %v", err))
	}

	output, err := attempt.CreateFile("harness-output")
	if err != nil {
		return t, err
	}
	_ = output.Close()
	req, _ := json.Marshal(request{
		Contract: adapter.ContractVersion, Batch: o.ID, Case: l.Case.Ref(), Trial: l.Trial, Attempt: n,
		Prompt: l.Case.Prompt, Model: l.Target.Model, Tools: []string{}, Workspace: folders.Workspace,
		HarnessOutput: attempt.Path("harness-output"),
	})
	req = append(req, '\n')
	if err := attempt.WriteFile("request.json", req); err != nil {
		return t, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), attemptTimeout)
	defer cancel()
	cmd := adapter.Command(ctx, l.Registration, o.getenv, "run")
	cmd.Stdin = bytes.NewReader(req)
	captured := &cappedBuffer{limit: maxEvents}
	cmd.Stdout = captured
	stderr := &cappedBuffer{limit: maxAdapterStderr}
	cmd.Stderr = stderr

	var problems []string
	regErr, startErr := adapter.StartRegistered(o.reg, l.Registration, cmd)
	switch {
	case regErr != nil && errors.Is(regErr, adapter.ErrNotRegistered):
		problems = append(problems, fmt.Sprintf("adapter %q was removed or changed after the preview, so it wasn't run", l.Registration.Name))
	case regErr != nil:
		return t, regErr
	case startErr != nil:
		problems = append(problems, fmt.Sprintf("adapter %q couldn't start: %v", l.Registration.Name, startErr))
	default:
		waitErr := cmd.Wait()
		var exitErr *exec.ExitError
		switch {
		case ctx.Err() != nil:
			problems = append(problems, fmt.Sprintf("adapter %q didn't finish within %s", l.Registration.Name, attemptTimeout))
		case errors.As(waitErr, &exitErr):
			code := exitErr.ExitCode()
			record.ExitCode = &code
			problems = append(problems, fmt.Sprintf("adapter %q exited with status %d", l.Registration.Name, code))
		case waitErr != nil:
			problems = append(problems, fmt.Sprintf("adapter %q failed: %v", l.Registration.Name, waitErr))
		default:
			zero := 0
			record.ExitCode = &zero
		}
	}
	if err := attempt.WriteFile("events.jsonl", captured.buf.Bytes()); err != nil {
		return t, err
	}
	if err := attempt.WriteFile("adapter-stderr", stderr.buf.Bytes()); err != nil {
		return t, err
	}
	if captured.overflow {
		problems = append(problems, fmt.Sprintf("adapter events truncated at %d bytes", maxEvents))
	}
	if err := attempt.MakeFilePrivate("harness-output"); err != nil {
		problems = append(problems, fmt.Sprintf("the harness output wasn't saved where EvalSpan asked: %v", err))
	}

	summary, readErr := events.Read(bytes.NewReader(captured.buf.Bytes()))
	t.Events = summary.Counts
	if summary.Model != "" {
		model := summary.Model
		t.ReportedModel = &model
	}
	t.Answer = summary.Answer
	if readErr != nil {
		problems = append(problems, fmt.Sprintf("adapter %q broke the event contract: %v", l.Registration.Name, readErr))
	}
	adapterError := len(problems) != 0
	switch {
	case adapterError:
		t.Status = AdapterError
	case !summary.Ended:
		t.Status = CutOff
		problems = append(problems, "the adapter's output ended without an end event")
	case summary.EndStatus != "completed" || summary.Captured == nil || !*summary.Captured:
		t.Status = Incomplete
		problems = append(problems, fmt.Sprintf("the harness ended %s (%s)", summary.EndStatus, summary.EndReason))
		if summary.Captured == nil {
			problems = append(problems, "the adapter didn't report whether output was captured to the end")
		} else if !*summary.Captured {
			problems = append(problems, "its output wasn't captured to the end")
		}
	default:
		t.Status = Completed
	}
	if summary.Model != "" && summary.Model != l.Target.Model {
		t.Status = SetAside
		problems = append(problems, fmt.Sprintf("the trial ran on model %s, and the plan named %s", summary.Model, l.Target.Model))
	}
	if stderr.overflow {
		problems = append(problems, fmt.Sprintf("adapter stderr truncated at %d bytes", maxAdapterStderr))
	}
	t.Problem = strings.Join(append(problems, notes...), "; ")
	record.Phase = "finished"
	record.Problem = t.Problem
	if err := o.log(record); err != nil {
		return t, err
	}

	evidence := check.Evidence{Answer: t.Answer}
	created, listErr := folders.Created()
	if listErr == nil {
		t.Created = &created
		evidence.Workspace = &check.Workspace{Dir: folders.Workspace, Created: created}
	}
	return o.decideAll(t, l, func(c check.Check) check.Decision {
		switch {
		case adapterError:
			return check.Decision{Outcome: check.Inconclusive, Seen: "nothing that can be trusted: " + t.Problem,
				Reason: "the adapter broke its contract, so its evidence can't decide this check"}
		case c.Reads() == check.Files && listErr != nil:
			return check.Decision{Outcome: check.GraderError, Seen: "no workspace",
				Reason: fmt.Sprintf("the workspace couldn't be compared after the trial: %v", listErr)}
		default:
			return c.Decide(evidence)
		}
	})
}

func (o *Owner) decideAll(t Trial, l Launch, decide func(check.Check) check.Decision) (Trial, error) {
	for _, c := range l.Case.Checks {
		info := c.Info()
		d := decide(c)
		f := Finding{Check: info.Name, Type: info.Type, Category: info.Category, Expected: info.Expected, Reads: c.Reads(),
			Outcome: d.Outcome, Reason: d.Reason, Matches: d.Matches, Seen: d.Seen}
		t.Findings = append(t.Findings, f)
		if err := o.grade(t.Attempt, l, f); err != nil {
			return t, err
		}
	}
	return t, nil
}

func (o *Owner) grade(attempt int, l Launch, f Finding) error {
	grade, _ := json.Marshal(map[string]any{
		"attempt": attempt, "target": l.Target.Name, "case": l.Case.Ref(), "trial": l.Trial,
		"check": f.Check, "assessor": "evalspan", "outcome": f.Outcome, "reason": f.Reason,
		"time": time.Now().UTC().Format(time.RFC3339Nano),
	})
	return o.folder.AppendFile("grades.jsonl", append(grade, '\n'))
}

func (o *Owner) setupFailed(t Trial, record launchRecord, l Launch, problem string) (Trial, error) {
	t.Status = SetupError
	t.Problem = problem
	record.Phase = "finished"
	record.Problem = problem
	if err := o.log(record); err != nil {
		return t, err
	}
	return o.decideAll(t, l, func(check.Check) check.Decision {
		return check.Decision{Outcome: check.Inconclusive, Seen: "no trial: the harness never started",
			Reason: "setup failed before the harness started, so nothing can decide this check"}
	})
}

type cappedBuffer struct {
	buf      bytes.Buffer
	limit    int
	overflow bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	room := b.limit - b.buf.Len()
	if len(p) > room {
		b.overflow = true
		if room > 0 {
			b.buf.Write(p[:room])
		}
	} else {
		b.buf.Write(p)
	}
	return len(p), nil
}
