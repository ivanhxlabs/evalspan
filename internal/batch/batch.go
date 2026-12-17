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
	"io"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"time"

	"github.com/ivanhxlabs/evalspan/internal/adapter"
	"github.com/ivanhxlabs/evalspan/internal/check"
	"github.com/ivanhxlabs/evalspan/internal/events"
	"github.com/ivanhxlabs/evalspan/internal/home"
	"github.com/ivanhxlabs/evalspan/internal/plan"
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
	stderr io.Writer
	next   int
}

// Begin creates the batch folder and saves the plan and exact copies of the
// cases, before anything launches.
func Begin(h *home.Folder, p *plan.Plan, planSource []byte, getenv func(string) string, stderr io.Writer) (*Owner, error) {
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
	o := &Owner{ID: id, folder: folder, reg: h, getenv: getenv, stderr: stderr}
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
		{"plan-source.json", planSource},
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

// Folder is the batch folder's path.
func (o *Owner) Folder() string { return o.folder.Dir }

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

// ErrNotRegistered means an adapter's registration changed after the
// preview, so it wasn't run.
var ErrNotRegistered = adapter.ErrNotRegistered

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

	problem := ""
	regErr, startErr := adapter.StartRegistered(o.reg, l.Registration, cmd)
	switch {
	case regErr != nil && errors.Is(regErr, adapter.ErrNotRegistered):
		problem = fmt.Sprintf("adapter %q was removed or changed after the preview, so it wasn't run", l.Registration.Name)
	case regErr != nil:
		return t, regErr
	case startErr != nil:
		problem = fmt.Sprintf("adapter %q couldn't start: %v", l.Registration.Name, startErr)
	default:
		waitErr := cmd.Wait()
		var exitErr *exec.ExitError
		switch {
		case ctx.Err() != nil:
			problem = fmt.Sprintf("adapter %q didn't finish within %s", l.Registration.Name, attemptTimeout)
		case errors.As(waitErr, &exitErr):
			code := exitErr.ExitCode()
			record.ExitCode = &code
			problem = fmt.Sprintf("adapter %q exited with status %d", l.Registration.Name, code)
		case waitErr != nil:
			problem = fmt.Sprintf("adapter %q failed: %v", l.Registration.Name, waitErr)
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
	if captured.overflow && problem == "" {
		problem = fmt.Sprintf("adapter %q printed more than %d bytes of events", l.Registration.Name, maxEvents)
	}
	// The adapter may have replaced the file it was given; keep it private.
	if err := attempt.MakeFilePrivate("harness-output"); err != nil && problem == "" {
		problem = fmt.Sprintf("the harness output wasn't saved where EvalSpan asked: %v", err)
	}

	trace, readErr := events.Read(bytes.NewReader(captured.buf.Bytes()))
	t.Events = trace.Counts
	if trace.Model != "" {
		model := trace.Model
		t.ReportedModel = &model
	}
	t.Answer = trace.Answer
	if problem == "" && readErr != nil {
		problem = fmt.Sprintf("adapter %q broke the event contract: %v", l.Registration.Name, readErr)
	}
	switch {
	case problem != "":
		t.Status = "adapter error"
		t.Problem = problem
	case !trace.Ended:
		t.Status = "cut off"
		t.Problem = "the adapter's output ended without an end event"
	case trace.EndStatus != "completed" || !trace.Captured:
		t.Status = "incomplete"
		t.Problem = fmt.Sprintf("the harness ended %s (%s)", trace.EndStatus, trace.EndReason)
		if !trace.Captured {
			t.Problem += ", and its output wasn't captured to the end"
		}
	case trace.Model != l.Target.Model && trace.Model != "":
		// Kept as evidence, but neither a pass nor a fail.
		t.Status = "set aside"
		t.Problem = fmt.Sprintf("the trial ran on model %s, and the plan named %s", trace.Model, l.Target.Model)
	default:
		t.Status = "completed"
	}
	record.Phase = "finished"
	record.Problem = t.Problem
	if err := o.log(record); err != nil {
		return t, err
	}

	for _, c := range l.Case.Checks {
		f := Finding{Check: c.Name, Type: c.Type, Category: c.Category, Expected: Expected(c)}
		if t.Status == "adapter error" {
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
	r.Counts.PlannedTrials = planned
	for _, e := range evals {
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
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return r, err
	}
	return r, o.folder.WriteFile("result.json", append(data, '\n'))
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
	if err := json.Unmarshal(data, &r); err != nil {
		return Result{}, fmt.Errorf("the result of batch %s can't be read: %w", id, err)
	}
	if r.Format != FormatVersion {
		return Result{}, fmt.Errorf("batch %s has format %d, which this EvalSpan can't read", id, r.Format)
	}
	return r, nil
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
