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
	"github.com/ivanhxlabs/evalspan/internal/capture"
	"github.com/ivanhxlabs/evalspan/internal/check"
	"github.com/ivanhxlabs/evalspan/internal/claudecode"
	"github.com/ivanhxlabs/evalspan/internal/compat"
	"github.com/ivanhxlabs/evalspan/internal/events"
	"github.com/ivanhxlabs/evalspan/internal/fileio"
	"github.com/ivanhxlabs/evalspan/internal/home"
	"github.com/ivanhxlabs/evalspan/internal/plan"
	"github.com/ivanhxlabs/evalspan/internal/strictjson"
	"github.com/ivanhxlabs/evalspan/internal/trial"
	"github.com/ivanhxlabs/evalspan/internal/usage"
)

const attemptTimeout = 600 * time.Second

const maxAdapterStderr = 1 << 20

const maxEvents = 256 << 20

const maxTraceBytes = 64 << 20

type Launch struct {
	Target       plan.Target
	Registration adapter.Registration
	BuiltIn      BuiltIn
	Capabilities []string
	Compat       *compat.Record
	Case         plan.Case
	Trial        int
}

type BuiltIn func(ctx context.Context, c plan.Case, folders *trial.Folders, evidence Evidence) (Session, error)

type Session interface {
	Run(ctx context.Context, events io.Writer) error
	Close() error
}

type Evidence struct {
	HarnessOutput io.Writer
	Extra         func(name string, src io.Reader) error
}

type SetupFailure struct{ Message string }

func (e *SetupFailure) Error() string { return e.Message }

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
	Workspace     string   `json:"workspace"`
	Home          string   `json:"home"`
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

func (o *Owner) Run(parent context.Context, l Launch) (result Trial, err error) {
	if err := parent.Err(); err != nil {
		return Trial{}, err
	}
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

	folders, err := trial.Build(l.Case, o.getenv)
	if err != nil {
		return o.setupFailed(t, record, l, err, nil)
	}
	defer func() {
		if cleanupErr := folders.Remove(); cleanupErr != nil {
			if result.Problem != "" {
				cleanupErr = fmt.Errorf("%s; %w", result.Problem, cleanupErr)
			}
			err = errors.Join(err, cleanupErr)
		}
	}()
	setupOutput, setupErr := folders.RunSetup(parent, l.Case.Setup, o.getenv)
	var notes []string
	if l.Case.Setup != nil {
		if err := attempt.WriteFile("setup-output", setupOutput.Bytes); err != nil {
			return t, err
		}
	}
	if setupOutput.Truncated {
		notes = append(notes, fmt.Sprintf("setup output truncated at %d bytes", trial.MaxSetupOutput))
	}
	if err := parent.Err(); err != nil {
		if errors.Is(setupErr, err) {
			return t, setupErr
		}
		return t, errors.Join(err, setupErr)
	}
	if setupErr != nil {
		return o.setupFailed(t, record, l, setupErr, notes)
	}

	captured := &capture.Buffer{Limit: maxEvents}
	stderr := &capture.Buffer{Limit: maxAdapterStderr}
	var problems []string
	var builtInErr error
	var snapshot *trial.Snapshot
	runWithSnapshot := func(launch func() error) error {
		var err error
		snapshot, err = folders.RunWithSnapshot(launch)
		if snapshot == nil {
			return &SetupFailure{Message: err.Error()}
		}
		return err
	}
	if l.BuiltIn != nil {
		output, _, err := o.startEvidence(attempt, l, folders, n)
		if err != nil {
			return t, err
		}
		ctx, cancel := context.WithTimeout(parent, attemptTimeout)
		defer cancel()
		raw := &evidenceWriter{file: output, cancel: cancel}
		var extraErr error
		extra := func(name string, src io.Reader) error {
			if extraErr != nil {
				return extraErr
			}
			file, err := attempt.CreateFile(name)
			if err != nil {
				extraErr = err
				cancel()
				return err
			}
			w := &evidenceWriter{file: file, cancel: cancel}
			_, copyErr := io.Copy(w, src)
			extraErr = errors.Join(w.err, file.Close())
			if extraErr != nil {
				cancel()
				return extraErr
			}
			return copyErr
		}
		session, err := l.BuiltIn(ctx, l.Case, folders, Evidence{HarnessOutput: raw, Extra: extra})
		if err != nil {
			builtInErr = err
		} else {
			builtInErr = func() (err error) {
				defer func() { err = errors.Join(err, session.Close()) }()
				return runWithSnapshot(func() error { return session.Run(ctx, captured) })
			}()
		}
		saveErr := errors.Join(raw.err, output.Close(), extraErr)
		if saveErr != nil {
			return t, errors.Join(parent.Err(), builtInErr, fmt.Errorf("saving harness output: %w", saveErr))
		}
		var setup *SetupFailure
		switch {
		case parent.Err() == nil && errors.As(builtInErr, &setup):
			return o.setupFailed(t, record, l, builtInErr, notes)
		case ctx.Err() != nil:
			problems = append(problems, fmt.Sprintf("adapter %q didn't finish within %s: %v", l.Target.Adapter, attemptTimeout, builtInErr))
		case builtInErr != nil:
			problems = append(problems, fmt.Sprintf("adapter %q failed: %v", l.Target.Adapter, builtInErr))
		default:
			zero := 0
			record.ExitCode = &zero
		}
	} else {
		var launchProblems []string
		err := runWithSnapshot(func() error {
			output, req, err := o.startEvidence(attempt, l, folders, n)
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(parent, attemptTimeout)
			defer cancel()
			if err := output.Close(); err != nil {
				return err
			}
			launchProblems, err = o.runRegistered(ctx, l, folders, req, captured, stderr, &record)
			return err
		})
		if _, failed := errors.AsType[*SetupFailure](err); failed {
			return o.setupFailed(t, record, l, err, notes)
		}
		if err != nil {
			return t, err
		}
		problems = append(problems, launchProblems...)
	}
	if err := attempt.WriteFile("events.jsonl", captured.Bytes()); err != nil {
		return t, errors.Join(parent.Err(), builtInErr, err)
	}
	if err := attempt.WriteFile("adapter-stderr", stderr.Bytes()); err != nil {
		return t, errors.Join(parent.Err(), builtInErr, err)
	}
	if err := parent.Err(); err != nil {
		return t, errors.Join(err, builtInErr)
	}
	if captured.Truncated {
		problems = append(problems, fmt.Sprintf("adapter events truncated at %d bytes", maxEvents))
	}
	if err := attempt.MakeFilePrivate("harness-output"); err != nil {
		problems = append(problems, fmt.Sprintf("the harness output wasn't saved where EvalSpan asked: %v", err))
	}

	summary, readErr := events.Read(bytes.NewReader(captured.Bytes()))
	t.Events = summary.Counts
	if summary.Model != "" {
		model := summary.Model
		t.ReportedModel = &model
	}
	ms := modelStatusFor(t.ReportedModel, l.Target.Model)
	t.ModelStatus = &ms
	t.Answer = summary.Answer
	if summary.Settings != nil {
		t.Effort = summary.Settings.Effort
		if l.Target.Adapter == claudecode.Name && summary.Settings.Details != nil {
			var details struct {
				EffortSource *string   `json:"effortSource"`
				DeniedReads  *[]string `json:"deniedReads"`
			}
			if err := strictjson.Decode(summary.Settings.Details, &details); err != nil {
				readErr = errors.Join(readErr, fmt.Errorf("invalid Claude Code settings details: %w", err))
			} else {
				if t.Effort != nil {
					t.EffortSource = details.EffortSource
				}
				t.DeniedReads = details.DeniedReads
			}
		}
	}
	reportedUsage := usage.FromStream(usage.Stream{Total: summary.Usage, ReadErr: readErr, Ended: summary.Ended, Captured: summary.Captured, Truncated: captured.Truncated})
	t.Usage, t.CostUnknown = reportedUsage.Usage, reportedUsage.CostUnknown
	if readErr != nil {
		problems = append(problems, fmt.Sprintf("adapter %q broke the event contract: %v", l.Target.Adapter, readErr))
	}
	adapterError := len(problems) != 0
	refusals := []Refusal{}
	if !adapterError {
		refusals = collectRefusals(summary)
		if summary.Settings != nil {
			t.InvokedSkills = summary.Settings.InvokedSkills
		}
	}
	t.Refusals = &refusals
	switch {
	case adapterError:
		t.Status = AdapterError
		if l.BuiltIn != nil && summary.EndStatus == "failed" && summary.EndReason != "" {
			problems = append(problems, summary.EndReason)
		}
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
	if reportedUsage.MayBeIncomplete {
		problems = append(problems, usage.Incomplete)
	}
	if stderr.Truncated {
		problems = append(problems, fmt.Sprintf("adapter stderr truncated at %d bytes", maxAdapterStderr))
	}
	caps := map[check.Capability]bool{check.Files: true}
	for _, c := range l.Capabilities {
		caps[check.Capability(c)] = true
	}
	attemptCovOK, attemptCovReason := attemptCoverage(summary)
	trialIdentity := compat.Identity{
		Adapter: summary.Adapter,
		Harness: summary.Harness,
		System:  compat.CurrentSystem(),
	}
	var trace *string
	var traceErr error
	if !adapterError && needsTrace(l.Case.Checks) && caps[check.Trace] {
		trace, traceErr = readTrace(attempt)
	}
	evidence := check.Evidence{
		Capabilities: caps,
		Coverage: check.CoverageCheck{
			Trace: func() (bool, string) {
				if !attemptCovOK {
					return false, attemptCovReason
				}
				return compat.CoverageForTrace(l.Target.Adapter, l.Compat, trialIdentity)
			},
			ForTool: func(tool string) (bool, string) {
				if !attemptCovOK {
					return false, attemptCovReason
				}
				return compat.CoverageForTool(l.Target.Adapter, l.Compat, trialIdentity, tool)
			},
		},
		Answer:   t.Answer,
		Trace:    trace,
		TraceErr: traceErr,
		Requests: summary.Requests,
		Results:  check.IndexResults(summary.Results, summary.Refusals),
	}
	var listErr error
	if snapshot == nil {
		listErr = &trial.WorkspaceError{Err: errors.New("it was never recorded before the trial")}
	} else {
		changes, err := snapshot.Changes(func(path string, contents io.Reader) (bool, error) {
			return saveChangedFile(attempt, contents, path)
		})
		if _, unreadable := errors.AsType[*trial.WorkspaceError](err); unreadable {
			listErr = err
		} else if err != nil {
			return t, fmt.Errorf("can't save %w", err)
		} else {
			t.Created, t.Deleted, t.NotSaved = &changes.Created, &changes.Deleted, &changes.NotSaved
			evidence.Workspace = &check.Workspace{Root: folders.Work(), Created: changes.Created}
			for _, p := range changes.NotSaved {
				problems = append(problems, fmt.Sprintf("changed file %s not saved: over %d MiB", p, fileio.MaxWorkspaceFileSize>>20))
			}
		}
	}
	if listErr != nil {
		problems = append(problems, listErr.Error())
	}
	t.Problem = strings.Join(append(problems, notes...), "; ")
	record.Phase = "finished"
	record.Problem = t.Problem
	if err := o.log(record); err != nil {
		return t, err
	}
	return o.decideAll(t, l, func(c check.Check) check.Decision {
		switch {
		case adapterError:
			return check.Decision{Outcome: check.Inconclusive, Seen: "nothing that can be trusted: " + t.Problem,
				Reason: "the adapter broke its contract, so its evidence can't decide this check"}
		case c.Reads() == check.Files && listErr != nil:
			return check.Decision{Outcome: check.GraderError, Seen: "no workspace",
				Reason: listErr.Error()}
		default:
			return c.Decide(evidence)
		}
	})
}

func (o *Owner) startEvidence(attempt *home.Folder, l Launch, folders *trial.Folders, n int) (*os.File, []byte, error) {
	output, err := attempt.CreateFile("harness-output")
	if err != nil {
		return nil, nil, err
	}
	req, err := json.Marshal(request{
		Contract: adapter.ContractVersion, Batch: o.ID, Case: l.Case.Ref(), Trial: l.Trial, Attempt: n,
		Prompt: l.Case.Prompt, Model: l.Target.Model, Effort: l.Target.Effort, Tools: []string{}, Workspace: folders.Workspace,
		Home: folders.Home, HarnessOutput: attempt.Path("harness-output"),
	})
	if err == nil {
		req = append(req, '\n')
		err = attempt.WriteFile("request.json", req)
	}
	if err != nil {
		return nil, nil, errors.Join(err, output.Close())
	}
	return output, req, nil
}

func (o *Owner) decideAll(t Trial, l Launch, decide func(check.Check) check.Decision) (Trial, error) {
	for _, c := range l.Case.Checks {
		info := c.Info()
		d := decide(c)
		w := info.Weight
		var act *string
		if info.Activation != "" {
			v := info.Activation
			act = &v
		}
		f := Finding{Check: info.Name, Type: info.Type, Category: info.Category, Weight: &w, Activation: act, Expected: info.Expected, Reads: c.Reads(),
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

func (o *Owner) setupFailed(t Trial, record launchRecord, l Launch, cause error, notes []string) (Trial, error) {
	problem := strings.Join(append([]string{cause.Error()}, notes...), "; ")
	t.Status = SetupError
	t.Problem = problem
	ms := modelStatusFor(t.ReportedModel, l.Target.Model)
	t.ModelStatus = &ms
	emptyRefusals := []Refusal{}
	t.Refusals = &emptyRefusals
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

func attemptCoverage(summary events.Summary) (bool, string) {
	switch {
	case !summary.Ended:
		return false, "the adapter's output ended without an end event"
	case summary.EndStatus != "completed":
		return false, fmt.Sprintf("the harness ended %s (%s)", summary.EndStatus, summary.EndReason)
	case summary.Captured == nil:
		return false, "the adapter didn't report whether output was captured to the end"
	case !*summary.Captured:
		return false, "its output wasn't captured to the end"
	case summary.BlindSpots == nil:
		return false, "the end event didn't report blind spots"
	case len(*summary.BlindSpots) > 0:
		return false, fmt.Sprintf("the harness reported blind spots: %s", strings.Join(*summary.BlindSpots, ", "))
	default:
		return true, ""
	}
}

func collectRefusals(summary events.Summary) []Refusal {
	byID := map[string]events.Request{}
	for _, req := range summary.Requests {
		if req.ID != nil {
			byID[*req.ID] = req
		}
	}
	out := []Refusal{}
	seen := map[string]bool{}
	for _, ref := range summary.Refusals {
		var tool *string
		if ref.Request != nil {
			if seen[*ref.Request] {
				continue
			}
			seen[*ref.Request] = true
			if req, ok := byID[*ref.Request]; ok {
				if req.EquivalentTool != nil && strings.TrimSpace(*req.EquivalentTool) != "" {
					tool = req.EquivalentTool
				} else if req.Tool != nil && strings.TrimSpace(*req.Tool) != "" {
					tool = req.Tool
				}
			}
		}
		out = append(out, Refusal{Request: ref.Request, Tool: tool, Enforcement: "refused by harness"})
	}
	return out
}

func needsTrace(checks []check.Check) bool {
	for _, c := range checks {
		if c.Reads() == check.Trace {
			return true
		}
	}
	return false
}

func readTrace(attempt *home.Folder) (*string, error) {
	f, err := attempt.OpenFile("harness-output")
	if err != nil {
		return nil, fmt.Errorf("saved harness output couldn't be read: %w", err)
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxTraceBytes+1))
	if err != nil {
		return nil, fmt.Errorf("saved harness output couldn't be read: %w", err)
	}
	if len(data) > maxTraceBytes {
		return nil, fmt.Errorf("saved harness output is larger than %d bytes", maxTraceBytes)
	}
	s := string(data)
	return &s, nil
}

type evidenceWriter struct {
	file   *os.File
	cancel context.CancelFunc
	err    error
}

func (w *evidenceWriter) Write(p []byte) (int, error) {
	if w.err != nil {
		return 0, w.err
	}
	n, err := w.file.Write(p)
	if err != nil {
		w.err = err
		w.cancel()
	}
	return n, err
}

func (o *Owner) runRegistered(ctx context.Context, l Launch, folders *trial.Folders, req []byte, captured, stderr *capture.Buffer, record *launchRecord) ([]string, error) {
	cmd := adapter.Command(ctx, l.Registration, func(key string) string {
		switch key {
		case "HOME":
			return folders.Home
		case "TMPDIR":
			return folders.Root
		default:
			return o.getenv(key)
		}
	}, "run")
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
		case errors.Is(waitErr, exec.ErrWaitDelay):
			problems = append(problems, fmt.Sprintf("adapter %q left output pipes open after exit: %v", l.Registration.Name, waitErr))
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
