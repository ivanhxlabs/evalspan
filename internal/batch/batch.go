// Package batch owns one confirmed batch: it creates the batch folder, records
// each launch before it starts, runs the adapter, saves its output unchanged
// and grades the checks.
//
// A batch folder holds:
//
//	format.json        the folder's format version
//	lock               held by the batch owner while it runs
//	plan.json          the resolved plan
//	plan-source.json   the plan file exactly as read
//	cases/ALIAS.json   each suite file exactly as read
//	launches.jsonl     one line before each launch and one after it
//	attempts/N/        request.json, harness-output, events.jsonl, adapter-stderr
//	grades.jsonl       one line per grade
//	result.json        what `show` reads
package batch

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ivanhxlabs/evalspan/internal/adapter"
	"github.com/ivanhxlabs/evalspan/internal/check"
	"github.com/ivanhxlabs/evalspan/internal/events"
	"github.com/ivanhxlabs/evalspan/internal/home"
	"github.com/ivanhxlabs/evalspan/internal/plan"
	"github.com/ivanhxlabs/evalspan/internal/strictjson"
)

// FormatVersion is the format of a batch folder.
const FormatVersion = 1

// attemptTimeout is the plan's default attemptSeconds.
const attemptTimeout = 600 * time.Second

// maxAdapterStderr bounds what is kept of an adapter's stderr.
const maxAdapterStderr = 1 << 20

// maxEvents bounds the events kept from one attempt.
const maxEvents = 256 << 20

const batchesDir = "batches"

var idPattern = regexp.MustCompile(`^b-[0-9]{8}-[0-9]{6}-[0-9a-f]{8}$`)

// ValidID reports whether id can name a batch.
func ValidID(id string) bool { return idPattern.MatchString(id) }

// NewID makes a batch ID.
func NewID(now time.Time) (string, error) {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return "b-" + now.UTC().Format("20060102-150405") + "-" + hex.EncodeToString(b[:]), nil
}

// Launch is one planned launch: one trial of one case on one target.
type Launch struct {
	Target       plan.Target
	Registration adapter.Registration
	Case         plan.Case
	Trial        int
}

// Result is a batch's outcome, as `run` and `show` report it.
type Result struct {
	Batch       string       `json:"batch"`
	Folder      string       `json:"folder"`
	Format      int          `json:"format"`
	Status      string       `json:"status"`
	Outcome     string       `json:"outcome"`
	ExitCode    int          `json:"exitCode"`
	Counts      Counts       `json:"counts"`
	Evaluations []Evaluation `json:"evaluations"`
}

// Counts are the denominators behind the outcome.
type Counts struct {
	PlannedTrials    int `json:"plannedTrials"`
	CompletedTrials  int `json:"completedTrials"`
	IncompleteTrials int `json:"incompleteTrials"`
	SetAside         int `json:"setAside"`
	Checks           int `json:"checks"`
	Passed           int `json:"passed"`
	Failed           int `json:"failed"`
	Inconclusive     int `json:"inconclusive"`
	GraderErrors     int `json:"graderErrors"`
}

// Evaluation is one target's results.
type Evaluation struct {
	Target  string  `json:"target"`
	Adapter string  `json:"adapter"`
	Model   string  `json:"model"`
	Trials  []Trial `json:"trials"`
}

// Trial is one trial's results.
type Trial struct {
	Asked         string         `json:"asked"`
	Case          string         `json:"case"`
	CaseName      string         `json:"caseName,omitempty"`
	Trial         int            `json:"trial"`
	Attempt       int            `json:"attempt"`
	Status        string         `json:"status"`
	Problem       string         `json:"problem,omitempty"`
	Answer        *string        `json:"answer"`
	ReportedModel *string        `json:"reportedModel"`
	Events        map[string]int `json:"events"`
	Findings      []Finding      `json:"findings"`
}

// Finding is what one check concluded about one trial, led by what was
// expected and what was seen.
type Finding struct {
	Expected string        `json:"expected"`
	Seen     string        `json:"seen"`
	Check    string        `json:"check"`
	Type     string        `json:"type"`
	Category string        `json:"category"`
	Outcome  check.Outcome `json:"outcome"`
	Reason   string        `json:"reason"`
	Matches  *int          `json:"matches,omitempty"`
}

// Expected says in plain words what a check requires.
func Expected(r check.Regex) string {
	pattern := "/" + r.Pattern + "/" + r.Flags
	switch r.Match {
	case "not_contains":
		return "the final answer doesn't match " + pattern
	case "contains":
		return "the final answer matches " + pattern
	default:
		return fmt.Sprintf("the final answer matches %s exactly %d times", pattern, r.Count())
	}
}

// Owner runs one batch. Create it with Begin.
type Owner struct {
	ID     string
	folder *home.Folder
	unlock func()
	reg    *home.Folder
	getenv func(string) string
	next   int
}

// Begin creates the batch folder and saves the plan and exact copies of the
// cases, before anything launches.
func Begin(h *home.Folder, p *plan.Plan, getenv func(string) string) (*Owner, error) {
	id, err := NewID(time.Now())
	if err != nil {
		return nil, err
	}
	// The next write makes EvalSpan's folder 0700 again.
	if err := h.MakePrivate(); err != nil {
		return nil, err
	}
	batches, err := h.Sub(batchesDir, true, false)
	if err != nil {
		return nil, err
	}
	defer func() { _ = batches.Close() }()
	folder, err := batches.Sub(id, true, true)
	if err != nil {
		return nil, err
	}
	o := &Owner{ID: id, folder: folder, reg: h, getenv: getenv}
	if o.unlock, err = folder.Lock(); err != nil {
		_ = folder.Close()
		return nil, err
	}
	resolved, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		o.Close()
		return nil, err
	}
	format, _ := json.Marshal(map[string]int{"format": FormatVersion})
	writes := []struct {
		name string
		data []byte
	}{
		{"format.json", append(format, '\n')},
		{"plan.json", append(resolved, '\n')},
		{"plan-source.json", p.Source},
	}
	for _, w := range writes {
		if err := folder.WriteFile(w.name, w.data); err != nil {
			o.Close()
			return nil, err
		}
	}
	cases, err := folder.Sub("cases", true, true)
	if err != nil {
		o.Close()
		return nil, err
	}
	defer func() { _ = cases.Close() }()
	for _, s := range p.Suites {
		if err := cases.WriteFile(s.Alias+".json", s.Source); err != nil {
			o.Close()
			return nil, err
		}
	}
	if err := folder.AppendFile("launches.jsonl", nil); err != nil {
		o.Close()
		return nil, err
	}
	return o, nil
}

// Close releases the batch.
func (o *Owner) Close() {
	if o.unlock != nil {
		o.unlock()
		o.unlock = nil
	}
	_ = o.folder.Close()
}

// request is what an adapter's `run` reads on stdin.
type request struct {
	Contract      int      `json:"contract"`
	Batch         string   `json:"batch"`
	Case          string   `json:"case"`
	Trial         int      `json:"trial"`
	Attempt       int      `json:"attempt"`
	Prompt        string   `json:"prompt"`
	Model         string   `json:"model"`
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

// Run launches one trial and grades it. An error means EvalSpan itself
// failed; an adapter that misbehaves is reported in the trial.
func (o *Owner) Run(l Launch) (Trial, error) {
	o.next++
	n := o.next
	t := Trial{Case: l.Case.Ref(), CaseName: l.Case.Name, Trial: l.Trial, Attempt: n, Asked: l.Case.Prompt, Events: map[string]int{}}
	record := launchRecord{Attempt: n, Phase: "starting", Target: l.Target.Name, Adapter: l.Registration.Name, Case: l.Case.Ref(), Trial: l.Trial}
	if err := o.log(record); err != nil {
		return t, err
	}
	dir, err := o.folder.Sub("attempts", true, false)
	if err != nil {
		return t, err
	}
	defer func() { _ = dir.Close() }()
	attempt, err := dir.Sub(strconv.Itoa(n), true, true)
	if err != nil {
		return t, err
	}
	defer func() { _ = attempt.Close() }()

	output, err := attempt.CreateFile("harness-output")
	if err != nil {
		return t, err
	}
	_ = output.Close()
	req, _ := json.Marshal(request{
		Contract: events.ContractVersion, Batch: o.ID, Case: l.Case.Ref(), Trial: l.Trial, Attempt: n,
		Prompt: l.Case.Prompt, Model: l.Target.Model, Tools: []string{}, HarnessOutput: attempt.Path("harness-output"),
	})
	req = append(req, '\n')
	if err := attempt.WriteFile("request.json", req); err != nil {
		return t, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), attemptTimeout)
	defer cancel()
	cmd := adapter.Command(ctx, l.Registration, o.getenv, "run")
	cmd.Stdin = bytes.NewReader(req)
	// Events are kept in memory and saved after the adapter exits, so a
	// failure to save them is EvalSpan's, never the adapter's.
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
	// The adapter may have replaced the file it was given; keep it private.
	if err := attempt.MakeFilePrivate("harness-output"); err != nil {
		problems = append(problems, fmt.Sprintf("the harness output wasn't saved where EvalSpan asked: %v", err))
	}

	trace, readErr := events.Read(bytes.NewReader(captured.buf.Bytes()))
	t.Events = trace.Counts
	if trace.Model != "" {
		model := trace.Model
		t.ReportedModel = &model
	}
	t.Answer = trace.Answer
	if readErr != nil {
		problems = append(problems, fmt.Sprintf("adapter %q broke the event contract: %v", l.Registration.Name, readErr))
	}
	adapterError := len(problems) != 0
	switch {
	case adapterError:
		t.Status = "adapter error"
	case !trace.Ended:
		t.Status = "cut off"
		problems = append(problems, "the adapter's output ended without an end event")
	case trace.EndStatus != "completed" || trace.Captured == nil || !*trace.Captured:
		t.Status = "incomplete"
		problems = append(problems, fmt.Sprintf("the harness ended %s (%s)", trace.EndStatus, trace.EndReason))
		if trace.Captured == nil {
			problems = append(problems, "the adapter didn't report whether output was captured to the end")
		} else if !*trace.Captured {
			problems = append(problems, "its output wasn't captured to the end")
		}
	default:
		t.Status = "completed"
	}
	// Model exclusion is independent of how the attempt ended.
	if trace.Model != "" && trace.Model != l.Target.Model {
		t.Status = "set aside"
		problems = append(problems, fmt.Sprintf("the trial ran on model %s, and the plan named %s", trace.Model, l.Target.Model))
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
		f := Finding{Check: c.Name, Type: c.Type, Category: c.Category, Expected: Expected(c)}
		if adapterError {
			// An adapter error never fails the skill: its evidence isn't trusted.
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

func (o *Owner) log(r launchRecord) error {
	r.Time = time.Now().UTC().Format(time.RFC3339Nano)
	line, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return o.folder.AppendFile("launches.jsonl", append(line, '\n'))
}

// Finish works out the outcome and saves the result.
func (o *Owner) Finish(evals []Evaluation, planned int) (Result, error) {
	r := Result{Batch: o.ID, Folder: o.folder.Dir, Format: FormatVersion, Status: "finished", Evaluations: evals}
	r.summarize(planned)
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return r, err
	}
	return r, o.folder.WriteFile("result.json", append(data, '\n'))
}

func (r *Result) summarize(planned int) {
	r.Counts = Counts{PlannedTrials: planned}
	for _, e := range r.Evaluations {
		for _, t := range e.Trials {
			switch t.Status {
			case "completed":
				r.Counts.CompletedTrials++
			case "set aside":
				r.Counts.SetAside++
				continue // its findings stay in the trial and out of the counts
			default:
				r.Counts.IncompleteTrials++
			}
			for _, f := range t.Findings {
				r.Counts.Checks++
				switch f.Outcome {
				case check.Passed:
					r.Counts.Passed++
				case check.Failed:
					r.Counts.Failed++
				case check.Inconclusive:
					r.Counts.Inconclusive++
				case check.GraderError:
					r.Counts.GraderErrors++
				}
			}
		}
	}
	failed := r.Counts.Failed > 0
	incomplete := r.Counts.IncompleteTrials > 0 || r.Counts.SetAside > 0 || r.Counts.Inconclusive > 0 || r.Counts.GraderErrors > 0 ||
		r.Counts.CompletedTrials+r.Counts.IncompleteTrials+r.Counts.SetAside < planned
	switch {
	case failed && incomplete:
		r.Outcome, r.ExitCode = "failed and incomplete", 4
	case failed:
		r.Outcome, r.ExitCode = "failed", 1
	case incomplete:
		r.Outcome, r.ExitCode = "incomplete", 3
	default:
		r.Outcome, r.ExitCode = "passed", 0
	}
}

// ErrNotFound means no batch has that ID.
var ErrNotFound = errors.New("no such batch")

// Load reads a saved batch's result.
func Load(h *home.Folder, id string) (Result, error) {
	if h == nil || !ValidID(id) {
		return Result{}, ErrNotFound
	}
	batches, err := h.Sub(batchesDir, false, false)
	if errors.Is(err, os.ErrNotExist) {
		return Result{}, ErrNotFound
	}
	if err != nil {
		return Result{}, err
	}
	defer func() { _ = batches.Close() }()
	folder, err := batches.Sub(id, false, false)
	if errors.Is(err, os.ErrNotExist) {
		return Result{}, ErrNotFound
	}
	if err != nil {
		return Result{}, err
	}
	defer func() { _ = folder.Close() }()
	data, err := folder.ReadFile("result.json")
	if errors.Is(err, os.ErrNotExist) {
		return Result{}, ErrUnfinished
	}
	if err != nil {
		return Result{}, err
	}
	var r Result
	if err := strictjson.DecodeRecord(data, &r); err != nil {
		return Result{}, fmt.Errorf("the result of batch %s can't be read: %w", id, err)
	}
	if r.Format != FormatVersion {
		return Result{}, fmt.Errorf("batch %s has format %d, which this EvalSpan can't read", id, r.Format)
	}
	if err := r.validate(id); err != nil {
		return Result{}, fmt.Errorf("invalid result of batch %s: %w", id, err)
	}
	return r, nil
}

func (r Result) validate(id string) error {
	if r.Batch != id || !filepath.IsAbs(r.Folder) || filepath.Base(r.Folder) != id || r.Status != "finished" || len(r.Evaluations) == 0 {
		return errors.New("expected a finished batch with the requested ID and evaluations")
	}
	targets := map[string]bool{}
	attempt := 0
	for _, e := range r.Evaluations {
		if e.Target == "" || targets[e.Target] || e.Adapter == "" || e.Model == "" || len(e.Trials) == 0 {
			return errors.New("invalid or duplicate evaluation")
		}
		targets[e.Target] = true
		trials := map[string]int{}
		for _, t := range e.Trials {
			attempt++
			trials[t.Case]++
			if t.Case == "" || t.Asked == "" || t.Trial != trials[t.Case] || t.Attempt != attempt || len(t.Findings) == 0 {
				return fmt.Errorf("invalid trial at attempt %d", attempt)
			}
			for kind, count := range t.Events {
				if kind == "" || count < 1 {
					return fmt.Errorf("invalid event count at attempt %d", attempt)
				}
			}
			if t.Answer != nil && t.Events["message"] == 0 || t.ReportedModel != nil && t.Events["settings"] == 0 {
				return fmt.Errorf("missing evidence at attempt %d", attempt)
			}
			switch t.Status {
			case "completed", "incomplete":
				if t.Events["start"] != 1 || t.Events["end"] != 1 {
					return fmt.Errorf("missing start or end at attempt %d", attempt)
				}
			case "cut off":
				if t.Events["end"] != 0 {
					return fmt.Errorf("unexpected end at attempt %d", attempt)
				}
			case "adapter error", "set aside":
			default:
				return fmt.Errorf("invalid status at attempt %d", attempt)
			}
			wrongModel := t.ReportedModel != nil && *t.ReportedModel != e.Model
			if wrongModel != (t.Status == "set aside") || (t.Status != "completed" && t.Problem == "") {
				return fmt.Errorf("inconsistent status at attempt %d", attempt)
			}
			checks := map[string]bool{}
			for _, f := range t.Findings {
				if f.Check == "" || checks[f.Check] || f.Expected == "" || f.Seen == "" || f.Reason == "" ||
					f.Type != "regex" || f.Category == "" || f.Matches != nil && *f.Matches < 0 {
					return fmt.Errorf("invalid finding at attempt %d", attempt)
				}
				checks[f.Check] = true
				switch f.Outcome {
				case check.Passed, check.Failed, check.GraderError:
					if t.Answer == nil || t.Status == "adapter error" {
						return fmt.Errorf("unsupported finding at attempt %d", attempt)
					}
				case check.Inconclusive:
				default:
					return fmt.Errorf("invalid finding outcome at attempt %d", attempt)
				}
			}
		}
	}
	counts, outcome, exit := r.Counts, r.Outcome, r.ExitCode
	r.summarize(attempt)
	if counts != r.Counts || outcome != r.Outcome || exit != r.ExitCode {
		return errors.New("summary doesn't match the saved trials")
	}
	return nil
}

// ErrUnfinished means the batch has no result yet.
var ErrUnfinished = errors.New("the batch has no result yet")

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
	return len(p), nil // Keep draining, so the adapter never blocks.
}
