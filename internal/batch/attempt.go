package batch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/ivanhxlabs/evalspan/internal/adapter"
	"github.com/ivanhxlabs/evalspan/internal/check"
	"github.com/ivanhxlabs/evalspan/internal/events"
	"github.com/ivanhxlabs/evalspan/internal/home"
	"github.com/ivanhxlabs/evalspan/internal/plan"
)

const attemptTimeout = 600 * time.Second

const maxAdapterStderr = 1 << 20

const maxEvents = 256 << 20

type Launch struct {
	Target       plan.Target
	Registration adapter.Registration
	BuiltIn      BuiltIn
	Case         plan.Case
	Trial        int
}

type BuiltIn func(ctx context.Context, c plan.Case, harnessOutput, events io.Writer) error

type SetupError struct{ Message string }

func (e *SetupError) Error() string { return e.Message }

type request struct {
	Contract      int      `json:"contract"`
	Batch         string   `json:"batch"`
	Case          string   `json:"case"`
	Trial         int      `json:"trial"`
	Attempt       int      `json:"attempt"`
	Prompt        string   `json:"prompt"`
	Model         string   `json:"model"`
	Effort        string   `json:"effort,omitempty"`
	Tools         []string `json:"tools"`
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
	record := launchRecord{Attempt: n, Phase: "starting", Target: l.Target.Name, Adapter: l.Target.Adapter, Case: l.Case.Ref(), Trial: l.Trial}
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

	output, err := attempt.CreateFile("harness-output")
	if err != nil {
		return t, err
	}
	if l.BuiltIn == nil {
		_ = output.Close()
	} else {
		defer func() { _ = output.Close() }()
	}
	req, _ := json.Marshal(request{
		Contract: adapter.ContractVersion, Batch: o.ID, Case: l.Case.Ref(), Trial: l.Trial, Attempt: n,
		Prompt: l.Case.Prompt, Model: l.Target.Model, Effort: l.Target.Effort, Tools: []string{}, HarnessOutput: attempt.Path("harness-output"),
	})
	req = append(req, '\n')
	if err := attempt.WriteFile("request.json", req); err != nil {
		return t, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), attemptTimeout)
	defer cancel()
	captured := &cappedBuffer{limit: maxEvents}
	stderr := &cappedBuffer{limit: maxAdapterStderr}
	var problems []string
	setupFailed := false
	if l.BuiltIn != nil {
		err := runBuiltIn(ctx, l, output, captured)
		var setup *SetupError
		switch {
		case errors.As(err, &setup):
			setupFailed = true
			problems = append(problems, setup.Message)
		case ctx.Err() != nil:
			problems = append(problems, fmt.Sprintf("adapter %q didn't finish within %s", l.Target.Adapter, attemptTimeout))
		case err != nil:
			problems = append(problems, fmt.Sprintf("adapter %q failed: %v", l.Target.Adapter, err))
		default:
			zero := 0
			record.ExitCode = &zero
		}
	} else {
		launchProblems, err := o.runRegistered(ctx, l, req, captured, stderr, &record)
		if err != nil {
			return t, err
		}
		problems = append(problems, launchProblems...)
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
	if summary.Settings != nil {
		t.Effort = summary.Settings.Effort
		if t.Effort != nil && summary.Settings.EffortSource != "" {
			source := summary.Settings.EffortSource
			t.EffortSource = &source
		}
	}
	t.Usage = summary.Usage
	switch {
	case summary.Usage == nil:
		reason := "the adapter reported no usage"
		t.CostUnknown = &reason
	case summary.Usage.Cost == nil:
		reason := "the adapter listed the cost as missing"
		t.CostUnknown = &reason
	}
	if readErr != nil {
		problems = append(problems, fmt.Sprintf("adapter %q broke the event contract: %v", l.Registration.Name, readErr))
	}
	adapterError := len(problems) != 0
	switch {
	case setupFailed:
		t.Status = SetupFailed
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
	t.Problem = strings.Join(problems, "; ")
	record.Phase = "finished"
	record.Problem = t.Problem
	if err := o.log(record); err != nil {
		return t, err
	}

	for _, c := range l.Case.Checks {
		f := Finding{Check: c.Name, Type: c.Type, Category: c.Category, Expected: c.Expected()}
		if setupFailed {
			f.Outcome = check.Inconclusive
			f.Reason = "the trial's setup failed before the harness started, so nothing can decide this check"
			f.Seen = "nothing: " + t.Problem
		} else if adapterError {
			f.Outcome = check.Inconclusive
			f.Reason = "the adapter broke its contract, so its evidence can't decide this check"
			f.Seen = "nothing that can be trusted: " + t.Problem
		} else {
			d := c.Decide(t.Answer)
			f.Outcome, f.Reason, f.Matches = d.Outcome, d.Reason, d.Matches
			if t.Answer != nil {
				f.Seen = "the final answer: " + *t.Answer
			} else {
				f.Seen = "no final answer"
			}
		}
		t.Findings = append(t.Findings, f)
		grade, _ := json.Marshal(map[string]any{
			"attempt": n, "target": l.Target.Name, "case": l.Case.Ref(), "trial": l.Trial,
			"check": c.Name, "assessor": "evalspan", "outcome": f.Outcome, "reason": f.Reason,
			"time": time.Now().UTC().Format(time.RFC3339Nano),
		})
		if err := o.folder.AppendFile("grades.jsonl", append(grade, '\n')); err != nil {
			return t, err
		}
	}
	return t, nil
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

func runBuiltIn(ctx context.Context, l Launch, output *os.File, events *cappedBuffer) error {
	err := l.BuiltIn(ctx, l.Case, output, events)
	if cerr := output.Close(); err == nil && cerr != nil {
		err = cerr
	}
	return err
}

func (o *Owner) runRegistered(ctx context.Context, l Launch, req []byte, captured, stderr *cappedBuffer, record *launchRecord) ([]string, error) {
	cmd := adapter.Command(ctx, l.Registration, o.getenv, "run")
	cmd.Stdin = bytes.NewReader(req)
	cmd.Stdout = captured
	cmd.Stderr = stderr
	var problems []string
	regErr, startErr := adapter.StartRegistered(o.reg, l.Registration, cmd)
	switch {
	case regErr != nil && errors.Is(regErr, adapter.ErrNotRegistered):
		problems = append(problems, fmt.Sprintf("adapter %q was removed or changed after the preview, so it wasn't run", l.Registration.Name))
	case regErr != nil:
		return nil, regErr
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
	return problems, nil
}
