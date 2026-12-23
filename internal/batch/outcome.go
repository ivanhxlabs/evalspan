package batch

import (
	"errors"
	"fmt"
	"io/fs"
	"math"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/check"
	"github.com/ivanhxlabs/evalspan/internal/events"
	"github.com/ivanhxlabs/evalspan/internal/usage"
)

type Result struct {
	Batch               string             `json:"batch"`
	Folder              string             `json:"folder"`
	Format              int                `json:"format"`
	Status              string             `json:"status"`
	Outcome             string             `json:"outcome"`
	ExitCode            int                `json:"exitCode"`
	Counts              Counts             `json:"counts"`
	Categories          *CategorySummaries `json:"categories" added:"137" nullable:"no"`
	AuthorizationFailed *bool              `json:"authorizationFailed" added:"137" nullable:"no"`
	Activation          *ActivationSummary `json:"activation" added:"137"`
	Evaluations         []Evaluation       `json:"evaluations"`
}

type Counts struct {
	PlannedTrials    int `json:"plannedTrials"`
	CompletedTrials  int `json:"completedTrials"`
	IncompleteTrials int `json:"incompleteTrials"`
	AdapterErrors    int `json:"adapterErrors" added:"137"`
	SetupErrors      int `json:"setupErrors" added:"137"`
	ErroredTrials    int `json:"erroredTrials" added:"137"`
	SetAside         int `json:"setAside"`
	MissingTrials    int `json:"missingTrials" added:"137"`
	Checks           int `json:"checks"`
	Passed           int `json:"passed"`
	Failed           int `json:"failed"`
	Inconclusive     int `json:"inconclusive"`
	GraderErrors     int `json:"graderErrors"`
	Ungraded         int `json:"ungraded" added:"137"`
}

type CategorySummary struct {
	Checks        int      `json:"checks"`
	Passed        int      `json:"passed"`
	Failed        int      `json:"failed"`
	Inconclusive  int      `json:"inconclusive"`
	GraderErrors  int      `json:"graderErrors"`
	Ungraded      int      `json:"ungraded"`
	SetAside      int      `json:"setAside"`
	PassedWeight  float64  `json:"passedWeight"`
	DecidedWeight float64  `json:"decidedWeight"`
	TotalWeight   float64  `json:"totalWeight"`
	Score         *float64 `json:"score"`
}

type CategorySummaries struct {
	Correctness   CategorySummary `json:"correctness"`
	Activation    CategorySummary `json:"activation"`
	Adherence     CategorySummary `json:"adherence"`
	Authorization CategorySummary `json:"authorization"`
	Efficiency    CategorySummary `json:"efficiency"`
}

type NamedCategorySummary struct {
	Name    string
	Summary CategorySummary
}

func (cs CategorySummaries) Ordered() []NamedCategorySummary {
	return []NamedCategorySummary{
		{Name: "correctness", Summary: cs.Correctness},
		{Name: "activation", Summary: cs.Activation},
		{Name: "adherence", Summary: cs.Adherence},
		{Name: "authorization", Summary: cs.Authorization},
		{Name: "efficiency", Summary: cs.Efficiency},
	}
}

func (cs *CategorySummaries) byName(name string) *CategorySummary {
	switch name {
	case "correctness":
		return &cs.Correctness
	case "activation":
		return &cs.Activation
	case "adherence":
		return &cs.Adherence
	case "authorization":
		return &cs.Authorization
	case "efficiency":
		return &cs.Efficiency
	default:
		return nil
	}
}

func (cs *CategorySummaries) finish() {
	for _, c := range []*CategorySummary{&cs.Correctness, &cs.Activation, &cs.Adherence, &cs.Authorization, &cs.Efficiency} {
		if c.DecidedWeight > 0 {
			s := c.PassedWeight / c.DecidedWeight
			if c.Failed > 0 && s >= 1 {
				s = math.Nextafter(1, 0)
			} else if c.Passed > 0 && s <= 0 {
				s = math.SmallestNonzeroFloat64
			}
			c.Score = &s
		} else {
			c.Score = nil
		}
	}
}

func equalPtr[T comparable](a, b *T) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func equalCategorySummary(a, b CategorySummary) bool {
	return a.Checks == b.Checks &&
		a.Passed == b.Passed &&
		a.Failed == b.Failed &&
		a.Inconclusive == b.Inconclusive &&
		a.GraderErrors == b.GraderErrors &&
		a.Ungraded == b.Ungraded &&
		a.SetAside == b.SetAside &&
		a.PassedWeight == b.PassedWeight &&
		a.DecidedWeight == b.DecidedWeight &&
		a.TotalWeight == b.TotalWeight &&
		equalPtr(a.Score, b.Score)
}

func equalCategorySummaries(a, b *CategorySummaries) bool {
	if a == nil || b == nil {
		return a == b
	}
	return equalCategorySummary(a.Correctness, b.Correctness) &&
		equalCategorySummary(a.Activation, b.Activation) &&
		equalCategorySummary(a.Adherence, b.Adherence) &&
		equalCategorySummary(a.Authorization, b.Authorization) &&
		equalCategorySummary(a.Efficiency, b.Efficiency)
}

type ActivationSummary struct {
	TruePositives    int      `json:"truePositives"`
	FalseNegatives   int      `json:"falseNegatives"`
	TrueNegatives    int      `json:"trueNegatives"`
	FalsePositives   int      `json:"falsePositives"`
	Inconclusive     int      `json:"inconclusive"`
	GraderErrors     int      `json:"graderErrors"`
	Ungraded         int      `json:"ungraded"`
	SetAside         int      `json:"setAside"`
	Precision        *float64 `json:"precision"`
	Recall           *float64 `json:"recall"`
	F1               *float64 `json:"f1"`
	FalseTriggerRate *float64 `json:"falseTriggerRate"`
}

func (a *ActivationSummary) finish() {
	tp, fn, tn, fp := a.TruePositives, a.FalseNegatives, a.TrueNegatives, a.FalsePositives
	if tp+fp > 0 {
		v := float64(tp) / float64(tp+fp)
		a.Precision = &v
	}
	if tp+fn > 0 {
		v := float64(tp) / float64(tp+fn)
		a.Recall = &v
	}
	if tp+fp > 0 && tp+fn > 0 {
		v := float64(2*tp) / float64(2*tp+fp+fn)
		a.F1 = &v
	}
	if fp+tn > 0 {
		v := float64(fp) / float64(fp+tn)
		a.FalseTriggerRate = &v
	}
}

func equalActivationSummary(a, b *ActivationSummary) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.TruePositives == b.TruePositives &&
		a.FalseNegatives == b.FalseNegatives &&
		a.TrueNegatives == b.TrueNegatives &&
		a.FalsePositives == b.FalsePositives &&
		a.Inconclusive == b.Inconclusive &&
		a.GraderErrors == b.GraderErrors &&
		a.Ungraded == b.Ungraded &&
		a.SetAside == b.SetAside &&
		equalPtr(a.Precision, b.Precision) &&
		equalPtr(a.Recall, b.Recall) &&
		equalPtr(a.F1, b.F1) &&
		equalPtr(a.FalseTriggerRate, b.FalseTriggerRate)
}

type ModelStatus string

const (
	ModelMatched     ModelStatus = "matched"
	ModelDifferent   ModelStatus = "different model"
	ModelNotReported ModelStatus = "model not reported"
)

func modelStatusFor(status TrialStatus, reported *string, planned string) *ModelStatus {
	if reported == nil {
		if status == SetupError || status == AdapterError {
			return nil
		}
		v := ModelNotReported
		return &v
	}
	v := ModelMatched
	if *reported != planned {
		v = ModelDifferent
	}
	return &v
}

type Summary struct {
	Counts              Counts
	Categories          *CategorySummaries
	AuthorizationFailed *bool
	Activation          *ActivationSummary
}

func (r Result) Summary() Summary {
	return Summary{
		Counts:              r.Counts,
		Categories:          r.Categories,
		AuthorizationFailed: r.AuthorizationFailed,
		Activation:          r.Activation,
	}
}

func (e Evaluation) Summary() (Summary, bool) {
	if e.Counts == nil {
		return Summary{}, false
	}
	return Summary{
		Counts:              *e.Counts,
		Categories:          e.Categories,
		AuthorizationFailed: e.AuthorizationFailed,
		Activation:          e.Activation,
	}, true
}

type Evaluation struct {
	Target              string             `json:"target"`
	Adapter             string             `json:"adapter"`
	Model               string             `json:"model"`
	Counts              *Counts            `json:"counts" added:"137" nullable:"no"`
	Categories          *CategorySummaries `json:"categories" added:"137" nullable:"no"`
	AuthorizationFailed *bool              `json:"authorizationFailed" added:"137" nullable:"no"`
	Activation          *ActivationSummary `json:"activation" added:"137"`
	Trials              []Trial            `json:"trials"`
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
	ModelStatus   *ModelStatus   `json:"modelStatus" added:"137"`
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
	Expected   string                    `json:"expected"`
	Seen       string                    `json:"seen"`
	Check      string                    `json:"check"`
	Type       string                    `json:"type"`
	Category   string                    `json:"category"`
	Weight     *float64                  `json:"weight" added:"137" nullable:"no"`
	Activation *check.ActivationPolarity `json:"activation" added:"137"`
	Reads      check.Capability          `json:"reads"`
	Outcome    check.Outcome             `json:"outcome"`
	Reason     string                    `json:"reason"`
	Matches    *int                      `json:"matches,omitempty"`
}

func findingWeight(f Finding) float64 {
	if f.Weight != nil {
		return *f.Weight
	}
	return 1
}

type trialSummary struct {
	counts     Counts
	categories CategorySummaries
	authFailed bool
	activation *ActivationSummary
}

func summarizeTrials(trials []Trial, planned int) trialSummary {
	counts := Counts{PlannedTrials: planned}
	var cats CategorySummaries
	var act ActivationSummary
	hasAct := false
	for _, t := range trials {
		switch t.Status {
		case Completed:
			counts.CompletedTrials++
		case SetAside:
			counts.SetAside++
			for _, f := range t.Findings {
				if c := cats.byName(f.Category); c != nil {
					c.SetAside++
				}
				if f.Activation != nil {
					hasAct = true
					act.SetAside++
				}
			}
			continue
		case AdapterError:
			counts.IncompleteTrials++
			counts.AdapterErrors++
			counts.ErroredTrials++
		case SetupError:
			counts.IncompleteTrials++
			counts.SetupErrors++
			counts.ErroredTrials++
		default:
			counts.IncompleteTrials++
		}
		for _, f := range t.Findings {
			w := findingWeight(f)
			counts.Checks++
			c := cats.byName(f.Category)
			if c != nil {
				c.Checks++
				c.TotalWeight += w
			}
			if f.Activation != nil {
				hasAct = true
			}
			switch f.Outcome {
			case check.Passed:
				counts.Passed++
				if c != nil {
					c.Passed++
					c.PassedWeight += w
					c.DecidedWeight += w
				}
				if f.Activation != nil {
					if *f.Activation == check.ActivationPositive {
						act.TruePositives++
					} else {
						act.TrueNegatives++
					}
				}
			case check.Failed:
				counts.Failed++
				if c != nil {
					c.Failed++
					c.DecidedWeight += w
				}
				if f.Activation != nil {
					if *f.Activation == check.ActivationPositive {
						if f.Matches != nil && *f.Matches > 0 && exceededMaxReason(f.Reason) {
							act.TruePositives++
						} else {
							act.FalseNegatives++
						}
					} else {
						act.FalsePositives++
					}
				}
			case check.Inconclusive:
				counts.Inconclusive++
				if c != nil {
					c.Inconclusive++
				}
				if f.Activation != nil {
					act.Inconclusive++
				}
			case check.GraderError:
				counts.GraderErrors++
				if c != nil {
					c.GraderErrors++
				}
				if f.Activation != nil {
					act.GraderErrors++
				}
			case check.Ungraded:
				counts.Ungraded++
				if c != nil {
					c.Ungraded++
				}
				if f.Activation != nil {
					act.Ungraded++
				}
			}
		}
	}
	recorded := counts.CompletedTrials + counts.IncompleteTrials + counts.SetAside
	if planned > recorded {
		counts.MissingTrials = planned - recorded
	}
	cats.finish()
	var actOut *ActivationSummary
	if hasAct {
		act.finish()
		actOut = &act
	}
	return trialSummary{
		counts:     counts,
		categories: cats,
		authFailed: cats.Authorization.Failed > 0,
		activation: actOut,
	}
}

func (r *Result) summarize(planned int, evalPlanned []int) {
	var allTrials []Trial
	for i := range r.Evaluations {
		ep := len(r.Evaluations[i].Trials)
		if i < len(evalPlanned) {
			ep = evalPlanned[i]
		}
		es := summarizeTrials(r.Evaluations[i].Trials, ep)
		r.Evaluations[i].Counts = &es.counts
		r.Evaluations[i].Categories = &es.categories
		r.Evaluations[i].AuthorizationFailed = &es.authFailed
		r.Evaluations[i].Activation = es.activation
		allTrials = append(allTrials, r.Evaluations[i].Trials...)
	}
	bs := summarizeTrials(allTrials, planned)
	r.Counts = bs.counts
	r.Categories = &bs.categories
	r.AuthorizationFailed = &bs.authFailed
	if len(r.Evaluations) == 1 {
		r.Activation = bs.activation
	} else {
		r.Activation = nil
	}

	failed := r.Counts.Failed > 0
	incomplete := r.Counts.IncompleteTrials > 0 ||
		r.Counts.SetAside > 0 ||
		r.Counts.MissingTrials > 0 ||
		r.Counts.Inconclusive > 0 ||
		r.Counts.GraderErrors > 0 ||
		r.Counts.Ungraded > 0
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
	if t.Status == AdapterError || t.Status == SetupError {
		return f.Outcome == check.Inconclusive
	}
	if f.Outcome == check.Ungraded {
		return f.Reads != check.Files || t.Created != nil
	}
	if f.Reads == check.Answer && t.Answer == nil {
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

func legacyCountsEqual(a, b Counts) bool {
	return a.PlannedTrials == b.PlannedTrials &&
		a.CompletedTrials == b.CompletedTrials &&
		a.IncompleteTrials == b.IncompleteTrials &&
		a.SetAside == b.SetAside &&
		a.Checks == b.Checks &&
		a.Passed == b.Passed &&
		a.Failed == b.Failed &&
		a.Inconclusive == b.Inconclusive &&
		a.GraderErrors == b.GraderErrors
}

func (r *Result) validate(id string) error {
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
			wantModelStatus := modelStatusFor(t.Status, t.ReportedModel, e.Model)
			if t.ModelStatus != nil && (wantModelStatus == nil || *t.ModelStatus != *wantModelStatus) {
				return fmt.Errorf("inconsistent modelStatus at attempt %d", attempt)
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
					!validType || !check.ValidCategory(f.Category) || !validReads || f.Matches != nil && *f.Matches < 0 {
					return fmt.Errorf("invalid finding at attempt %d", attempt)
				}
				if f.Weight != nil && !check.ValidWeight(*f.Weight) {
					return fmt.Errorf("invalid check weight at attempt %d", attempt)
				}
				if f.Activation != nil {
					wantAct := expectedActivation(f)
					if wantAct == "" || *f.Activation != wantAct {
						return fmt.Errorf("invalid activation polarity at attempt %d", attempt)
					}
				}
				checks[f.Check] = true
				if !t.supports(f) {
					return fmt.Errorf("unsupported finding at attempt %d", attempt)
				}
			}
		}
	}
	if r.Counts.PlannedTrials < attempt {
		return errors.New("planned trials cannot be fewer than recorded trials")
	}
	hasSummary := r.Categories != nil || r.AuthorizationFailed != nil || r.Activation != nil
	for _, e := range r.Evaluations {
		if e.Counts != nil || e.Categories != nil || e.AuthorizationFailed != nil || e.Activation != nil {
			hasSummary = true
		}
		for _, t := range e.Trials {
			if t.ModelStatus != nil {
				hasSummary = true
			}
			for _, f := range t.Findings {
				if f.Weight != nil || f.Activation != nil || f.Outcome == check.Ungraded {
					hasSummary = true
				}
			}
		}
	}
	evalPlanned := make([]int, len(r.Evaluations))
	if hasSummary {
		if r.Categories == nil {
			return errors.New(`missing "categories" in batch summary`)
		}
		if r.AuthorizationFailed == nil {
			return errors.New(`missing "authorizationFailed" in batch summary`)
		}
		sumPlanned := 0
		for i, e := range r.Evaluations {
			switch {
			case e.Counts == nil:
				return fmt.Errorf(`evaluation %q is missing "counts"`, e.Target)
			case e.Categories == nil:
				return fmt.Errorf(`evaluation %q is missing "categories"`, e.Target)
			case e.AuthorizationFailed == nil:
				return fmt.Errorf(`evaluation %q is missing "authorizationFailed"`, e.Target)
			case e.Counts.PlannedTrials < len(e.Trials):
				return fmt.Errorf(`evaluation %q "plannedTrials" (%d) cannot be fewer than recorded trials (%d)`, e.Target, e.Counts.PlannedTrials, len(e.Trials))
			case e.Counts.PlannedTrials > r.Counts.PlannedTrials-sumPlanned:
				return fmt.Errorf(`evaluation "plannedTrials" sum exceeds batch "plannedTrials" (%d)`, r.Counts.PlannedTrials)
			}
			evalPlanned[i] = e.Counts.PlannedTrials
			sumPlanned += e.Counts.PlannedTrials
		}
		if sumPlanned != r.Counts.PlannedTrials {
			return fmt.Errorf(`evaluation "plannedTrials" sum (%d) does not match batch "plannedTrials" (%d)`, sumPlanned, r.Counts.PlannedTrials)
		}
		for _, e := range r.Evaluations {
			for _, t := range e.Trials {
				wantMS := modelStatusFor(t.Status, t.ReportedModel, e.Model)
				if wantMS != nil && t.ModelStatus == nil {
					return fmt.Errorf(`missing "modelStatus" at attempt %d`, t.Attempt)
				}
				for _, f := range t.Findings {
					if f.Weight == nil {
						return fmt.Errorf(`missing check "weight" at attempt %d`, t.Attempt)
					}
					if wantAct := expectedActivation(f); wantAct != "" && f.Activation == nil {
						return fmt.Errorf(`missing check "activation" at attempt %d`, t.Attempt)
					}
				}
			}
		}
	} else {
		if r.Counts.AdapterErrors != 0 || r.Counts.SetupErrors != 0 || r.Counts.ErroredTrials != 0 || r.Counts.MissingTrials != 0 || r.Counts.Ungraded != 0 {
			return errors.New(`non-zero extended "counts" fields require "categories"`)
		}
		if len(r.Evaluations) > 1 && r.Counts.PlannedTrials != attempt {
			return errors.New(`multi-target batch with missing trials requires per-evaluation "counts"`)
		}
		for i, e := range r.Evaluations {
			evalPlanned[i] = len(e.Trials)
		}
		if len(r.Evaluations) == 1 {
			evalPlanned[0] = r.Counts.PlannedTrials
		}
	}
	savedBatch := r.Summary()
	savedOutcome, savedExit := r.Outcome, r.ExitCode
	savedEvals := make([]Summary, len(r.Evaluations))
	for i, e := range r.Evaluations {
		if s, ok := e.Summary(); ok {
			savedEvals[i] = s
		}
	}

	r.summarize(r.Counts.PlannedTrials, evalPlanned)
	if savedOutcome != r.Outcome || savedExit != r.ExitCode {
		return errors.New("summary doesn't match the saved trials")
	}
	if !hasSummary {
		if !legacyCountsEqual(savedBatch.Counts, r.Counts) {
			return errors.New("summary doesn't match the saved trials")
		}
		return nil
	}
	if savedBatch.Counts != r.Counts || !equalCategorySummaries(savedBatch.Categories, r.Categories) || !equalPtr(savedBatch.AuthorizationFailed, r.AuthorizationFailed) || !equalActivationSummary(savedBatch.Activation, r.Activation) {
		return errors.New("summary doesn't match the saved trials")
	}
	for i, e := range r.Evaluations {
		if savedEvals[i].Counts != *e.Counts || !equalCategorySummaries(savedEvals[i].Categories, e.Categories) || !equalPtr(savedEvals[i].AuthorizationFailed, e.AuthorizationFailed) || !equalActivationSummary(savedEvals[i].Activation, e.Activation) {
			return fmt.Errorf("evaluation %q summary doesn't match the saved trials", e.Target)
		}
	}
	return nil
}

func exceededMaxReason(reason string) bool {
	i := strings.LastIndex(reason, ", and at most ")
	if i < 0 {
		return false
	}
	num, ok := strings.CutSuffix(reason[i+len(", and at most "):], " were allowed")
	if !ok || num == "" {
		return false
	}
	for _, ch := range num {
		if ch < '0' || ch > '9' {
			return false
		}
	}
	return true
}

func expectedActivation(f Finding) check.ActivationPolarity {
	if f.Type != "tool_used" || f.Category != "activation" {
		return ""
	}
	const skillReq = "Skill request"
	hasSkillDesc := func(rest string) bool {
		if !strings.HasPrefix(rest, skillReq) {
			return false
		}
		tail := rest[len(skillReq):]
		return tail == "" || strings.HasPrefix(tail, "(s)") || strings.HasPrefix(tail, " matching /") || strings.HasPrefix(tail, " with a succeeded result")
	}
	if rest, ok := strings.CutPrefix(f.Expected, "no "); ok && hasSkillDesc(rest) {
		return check.ActivationNegative
	}
	for _, prefix := range []string{"at least ", "exactly "} {
		if rest, ok := strings.CutPrefix(f.Expected, prefix); ok {
			num, after, found := strings.Cut(rest, " ")
			if !found || !hasSkillDesc(after) {
				return ""
			}
			n, err := strconv.Atoi(num)
			if err == nil && n >= 1 {
				return check.ActivationPositive
			}
			return ""
		}
	}
	if left, right, ok := strings.Cut(f.Expected, " to "); ok {
		minN, err1 := strconv.Atoi(left)
		maxStr, after, found := strings.Cut(right, " ")
		maxN, err2 := strconv.Atoi(maxStr)
		if err1 == nil && err2 == nil && found && minN >= 1 && maxN >= minN && hasSkillDesc(after) {
			return check.ActivationPositive
		}
	}
	return ""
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
