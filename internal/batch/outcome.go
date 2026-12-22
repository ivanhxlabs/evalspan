package batch

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/check"
	"github.com/ivanhxlabs/evalspan/internal/events"
	"github.com/ivanhxlabs/evalspan/internal/usage"
)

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

type Evaluation struct {
	Target  string  `json:"target"`
	Adapter string  `json:"adapter"`
	Model   string  `json:"model"`
	Trials  []Trial `json:"trials"`
}

type Trial struct {
	Asked         string         `json:"asked"`
	Case          string         `json:"case"`
	CaseName      string         `json:"caseName,omitempty"`
	Trial         int            `json:"trial"`
	Attempt       int            `json:"attempt"`
	Status        TrialStatus    `json:"status"`
	Problem       string         `json:"problem,omitempty"`
	Answer        *string        `json:"answer"`
	ReportedModel *string        `json:"reportedModel"`
	Effort        *string        `json:"effort" added:"122"`
	EffortSource  *string        `json:"effortSource" added:"122"`
	DeniedReads   *[]string      `json:"deniedReads" added:"125"`
	Usage         *events.Usage  `json:"usage" added:"122"`
	CostUnknown   *string        `json:"costUnknown" added:"122"`
	Events        map[string]int `json:"events"`
	Created       *[]string      `json:"created"`
	Deleted       *[]string      `json:"deleted"`
	NotSaved      *[]string      `json:"notSaved"`
	InvokedSkills *[]string      `json:"invokedSkills" added:"139"`
	Refusals      *[]Refusal     `json:"refusals" added:"139"`
	Findings      []Finding      `json:"findings"`
}

type Refusal struct {
	Request     *string `json:"request"`
	Tool        *string `json:"tool"`
	Enforcement string  `json:"enforcement"`
}

type TrialStatus string

const (
	Completed    TrialStatus = "completed"
	AdapterError TrialStatus = "adapter error"
	CutOff       TrialStatus = "cut off"
	Incomplete   TrialStatus = "incomplete"
	SetAside     TrialStatus = "set aside"
	SetupError   TrialStatus = "setup error"
)

type Finding struct {
	Expected string           `json:"expected"`
	Seen     string           `json:"seen"`
	Check    string           `json:"check"`
	Type     string           `json:"type"`
	Category string           `json:"category"`
	Reads    check.Capability `json:"reads"`
	Outcome  check.Outcome    `json:"outcome"`
	Reason   string           `json:"reason"`
	Matches  *int             `json:"matches,omitempty"`
}

func (r *Result) summarize(planned int) {
	r.Counts = Counts{PlannedTrials: planned}
	for _, e := range r.Evaluations {
		for _, t := range e.Trials {
			switch t.Status {
			case Completed:
				r.Counts.CompletedTrials++
			case SetAside:
				r.Counts.SetAside++
				continue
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

func (t Trial) supports(f Finding) bool {
	switch f.Type {
	case "file_exists":
		if f.Reads != check.Files || f.Matches != nil {
			return false
		}
	case "tool_used":
		if f.Reads != check.Requests {
			return false
		}
	case "tool_order":
		if f.Reads != check.Requests || f.Matches != nil {
			return false
		}
	case "regex":
		if f.Reads != check.Answer && f.Reads != check.Files && f.Reads != check.Trace {
			return false
		}
	default:
		return false
	}
	if f.Matches != nil && f.Outcome != check.Passed && f.Outcome != check.Failed {
		return false
	}
	if t.Status == AdapterError || t.Status == SetupError || f.Reads == check.Answer && t.Answer == nil {
		return f.Outcome == check.Inconclusive
	}
	if f.Reads == check.Files && t.Created == nil {
		return f.Outcome == check.GraderError || t.Status == SetAside && f.Outcome == check.Inconclusive
	}
	switch f.Outcome {
	case check.Passed, check.Failed:
		return true
	case check.GraderError:
		return f.Type != "file_exists"
	case check.Inconclusive:
		return t.Status == SetAside || f.Type != "file_exists"
	default:
		return false
	}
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
			if t.EffortSource != nil && t.Effort == nil || t.Answer != nil && t.Events["message"] == 0 || (t.ReportedModel != nil || t.Effort != nil) && t.Events["settings"] == 0 || t.Usage != nil && t.Events["usage"] == 0 {
				return fmt.Errorf("missing evidence at attempt %d", attempt)
			}
			if err := usage.Check(t.Usage, t.CostUnknown); err != nil {
				return fmt.Errorf("invalid usage at attempt %d: %w", attempt, err)
			}
			switch t.Status {
			case Completed, Incomplete:
				if t.Events["start"] != 1 || t.Events["end"] != 1 {
					return fmt.Errorf("missing start or end at attempt %d", attempt)
				}
			case CutOff:
				if t.Events["end"] != 0 {
					return fmt.Errorf("unexpected end at attempt %d", attempt)
				}
			case SetupError:
				if t.Created != nil || t.Deleted != nil || t.NotSaved != nil || len(t.Events) != 0 {
					return fmt.Errorf("unexpected trial evidence after setup failure at attempt %d", attempt)
				}
			case AdapterError, SetAside:
			default:
				return fmt.Errorf("invalid status at attempt %d", attempt)
			}
			wrongModel := t.ReportedModel != nil && *t.ReportedModel != e.Model
			if wrongModel != (t.Status == SetAside) || (t.Status != Completed && t.Problem == "") {
				return fmt.Errorf("inconsistent status at attempt %d", attempt)
			}
			if (t.Created == nil) != (t.Deleted == nil) || (t.Created == nil) != (t.NotSaved == nil) {
				return fmt.Errorf("created, deleted and notSaved must all be lists or all be null at attempt %d", attempt)
			}
			for _, list := range []struct {
				field string
				paths *[]string
			}{
				{"created", t.Created},
				{"deleted", t.Deleted},
				{"notSaved", t.NotSaved},
			} {
				if list.paths != nil && !validPathList(*list.paths) {
					return fmt.Errorf("invalid %s at attempt %d", list.field, attempt)
				}
			}
			if t.InvokedSkills != nil && (t.Events["settings"] == 0 || t.Status == AdapterError || t.Status == SetupError) {
				return fmt.Errorf("missing prompt invocation evidence at attempt %d", attempt)
			}
			if t.Refusals != nil {
				if len(*t.Refusals) > 0 && (t.Events["refusal"] == 0 || t.Status == AdapterError || t.Status == SetupError) {
					return fmt.Errorf("missing refusal evidence at attempt %d", attempt)
				}
				for _, ref := range *t.Refusals {
					if strings.TrimSpace(ref.Enforcement) == "" {
						return fmt.Errorf("invalid refusal at attempt %d", attempt)
					}
				}
			}
			checks := map[string]bool{}
			for _, f := range t.Findings {
				validType := f.Type == "regex" || f.Type == "file_exists" || f.Type == "tool_used" || f.Type == "tool_order"
				validReads := f.Reads == check.Answer || f.Reads == check.Files || f.Reads == check.Trace || f.Reads == check.Requests
				if f.Check == "" || checks[f.Check] || f.Expected == "" || f.Seen == "" || f.Reason == "" ||
					!validType || f.Category == "" || !validReads || f.Matches != nil && *f.Matches < 0 {
					return fmt.Errorf("invalid finding at attempt %d", attempt)
				}
				checks[f.Check] = true
				if !t.supports(f) {
					return fmt.Errorf("unsupported finding at attempt %d", attempt)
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

func validPathList(names []string) bool {
	previous := ""
	for _, name := range names {
		if !fs.ValidPath(name) || name == "." || name <= previous {
			return false
		}
		previous = name
	}
	return true
}
