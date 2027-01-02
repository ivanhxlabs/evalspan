package batch

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/builtin"
	"github.com/ivanhxlabs/evalspan/internal/check"
	"github.com/ivanhxlabs/evalspan/internal/codexcli"
	"github.com/ivanhxlabs/evalspan/internal/events"
	"github.com/ivanhxlabs/evalspan/internal/pi"
	"github.com/ivanhxlabs/evalspan/internal/plan"
	"github.com/ivanhxlabs/evalspan/internal/stats"
	"github.com/ivanhxlabs/evalspan/internal/usage"
)

type Result struct {
	Batch               string              `json:"batch"`
	Folder              string              `json:"folder"`
	Format              int                 `json:"format"`
	Status              string              `json:"status"`
	Outcome             string              `json:"outcome"`
	ExitCode            int                 `json:"exitCode"`
	Counts              Counts              `json:"counts"`
	Categories          *CategorySummaries  `json:"categories" group:"summary" nullable:"no"`
	AuthorizationFailed *bool               `json:"authorizationFailed" group:"summary" nullable:"no"`
	Activation          *ActivationSummary  `json:"activation" group:"summary"`
	ActivationUnknown   string              `json:"activationUnknown,omitempty"`
	Evaluations         []Evaluation        `json:"evaluations"`
	Comparisons         []ComparisonSummary `json:"comparisons,omitempty" added:"162"`
}

type Counts struct {
	PlannedTrials    int `json:"plannedTrials"`
	CompletedTrials  int `json:"completedTrials"`
	IncompleteTrials int `json:"incompleteTrials"`
	AdapterErrors    int `json:"adapterErrors" group:"summary"`
	SetupErrors      int `json:"setupErrors" group:"summary"`
	ErroredTrials    int `json:"erroredTrials" group:"summary"`
	SetAside         int `json:"setAside"`
	MissingTrials    int `json:"missingTrials" group:"summary"`
	Checks           int `json:"checks"`
	Passed           int `json:"passed"`
	Failed           int `json:"failed"`
	Inconclusive     int `json:"inconclusive"`
	GraderErrors     int `json:"graderErrors"`
	Ungraded         int `json:"ungraded" group:"summary"`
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

func weightedRatio(passedWeight, decidedWeight float64, passed, failed int) float64 {
	s := passedWeight / decidedWeight
	if failed > 0 && s >= 1 {
		return math.Nextafter(1, 0)
	}
	if passed > 0 && s <= 0 {
		return math.SmallestNonzeroFloat64
	}
	return stats.NormalizeZero(s)
}

func (cs *CategorySummaries) finish() {
	for _, c := range []*CategorySummary{&cs.Correctness, &cs.Activation, &cs.Adherence, &cs.Authorization, &cs.Efficiency} {
		if c.DecidedWeight > 0 {
			s := weightedRatio(c.PassedWeight, c.DecidedWeight, c.Passed, c.Failed)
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

func (a *ActivationSummary) recordFinding(f Finding) {
	if f.Activation == nil {
		return
	}
	switch f.Outcome {
	case check.Passed:
		if *f.Activation == check.ActivationPositive {
			a.TruePositives++
		} else {
			a.TrueNegatives++
		}
	case check.Failed:
		if *f.Activation == check.ActivationPositive {
			if f.Matches != nil && *f.Matches >= f.activationMin {
				a.TruePositives++
			} else {
				a.FalseNegatives++
			}
		} else {
			a.FalsePositives++
		}
	case check.Inconclusive:
		a.Inconclusive++
	case check.GraderError:
		a.GraderErrors++
	case check.Ungraded:
		a.Ungraded++
	}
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
	if denominator := 2*tp + fp + fn; denominator > 0 {
		v := float64(2*tp) / float64(denominator)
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

func (r Result) SignInWarnings() []string {
	var out []string
	for _, e := range r.Evaluations {
		for _, t := range e.Trials {
			if t.SignInWarning != "" && !slices.Contains(out, t.SignInWarning) {
				out = append(out, t.SignInWarning)
			}
		}
	}
	return out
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

type SuitePlan struct {
	Suite         string
	PlannedTrials int
}

type SuiteSummary struct {
	Suite               string                      `json:"suite"`
	Counts              Counts                      `json:"counts"`
	Categories          CategorySummaries           `json:"categories"`
	AuthorizationFailed bool                        `json:"authorizationFailed"`
	Activation          *ActivationSummary          `json:"activation"`
	Statistics          *stats.EvaluationStatistics `json:"statistics,omitempty" added:"242" nullable:"no"`
}

func (s SuiteSummary) Summary() Summary {
	cats := s.Categories
	authFailed := s.AuthorizationFailed
	return Summary{
		Counts:              s.Counts,
		Categories:          &cats,
		AuthorizationFailed: &authFailed,
		Activation:          s.Activation,
	}
}

type Evaluation struct {
	ID                  string                      `json:"id,omitempty" added:"160"`
	Target              string                      `json:"target"`
	Adapter             string                      `json:"adapter"`
	Model               string                      `json:"model"`
	TurnLimit           string                      `json:"turnLimit,omitempty" added:"134"`
	Baseline            *plan.TargetBaseline        `json:"baseline,omitempty" added:"163" nullable:"no"`
	Counts              *Counts                     `json:"counts" group:"summary" nullable:"no"`
	Categories          *CategorySummaries          `json:"categories" group:"summary" nullable:"no"`
	AuthorizationFailed *bool                       `json:"authorizationFailed" group:"summary" nullable:"no"`
	Activation          *ActivationSummary          `json:"activation" group:"summary"`
	Suites              []SuiteSummary              `json:"suites" group:"suites" nullable:"no"`
	Statistics          *stats.EvaluationStatistics `json:"statistics,omitempty" added:"242" nullable:"no"`
	Trials              []Trial                     `json:"trials"`
}

const PinnedModelDifferentNote = "a run on another model doesn't reproduce a failure specific to the pinned model"

type Trial struct {
	ID                 string          `json:"id,omitempty" added:"160"`
	Asked              string          `json:"asked"`
	Case               string          `json:"case"`
	CaseName           string          `json:"caseName,omitempty"`
	Tags               []string        `json:"tags,omitempty" added:"160"`
	Trial              int             `json:"trial"`
	Setup              int             `json:"setup"`
	Attempt            *int            `json:"attempt"`
	Status             TrialStatus     `json:"status"`
	AdapterFailed      bool            `json:"adapterFailed,omitempty"`
	Problem            string          `json:"problem,omitempty"`
	Answer             *string         `json:"answer"`
	ReportedModel      *string         `json:"reportedModel"`
	ModelStatus        *ModelStatus    `json:"modelStatus" group:"summary"`
	PinnedModel        *string         `json:"pinnedModel,omitempty" added:"132" nullable:"no"`
	PinnedModelNote    string          `json:"pinnedModelNote,omitempty" added:"132"`
	TurnLimitNote      string          `json:"turnLimitNote,omitempty" added:"134"`
	LimitReached       string          `json:"limitReached,omitempty" added:"134"`
	Effort             *string         `json:"effort" added:"122"`
	EffortSource       *string         `json:"effortSource" added:"122"`
	DeniedReads        *[]string       `json:"deniedReads" added:"125"`
	FileInventory      *FileInventory  `json:"fileInventory" added:"348"`
	LaunchCheckSkills  *[]string       `json:"launchCheckSkills,omitempty" added:"163" nullable:"no"`
	OverlayRead        string          `json:"overlayRead,omitempty" added:"241"`
	ProtectedReads     []ProtectedRead `json:"protectedReads,omitempty" added:"141"`
	SignInWarning      string          `json:"signInWarning,omitempty" added:"141"`
	OriginalSkillReads []string        `json:"originalSkillReads,omitempty" added:"141"`
	ReadNotice         string          `json:"readNotice,omitempty" added:"141"`
	Usage              *events.Usage   `json:"usage" added:"122"`
	CostUnknown        *string         `json:"costUnknown" added:"122"`
	Events             map[string]int  `json:"events"`
	Created            *[]string       `json:"created"`
	Deleted            *[]string       `json:"deleted"`
	NotSaved           *[]string       `json:"notSaved"`
	InvokedSkills      *[]string       `json:"invokedSkills" added:"139"`
	Refusals           *[]Refusal      `json:"refusals" added:"139"`
	Findings           []Finding       `json:"findings"`
}

type Refusal struct {
	Request     *string `json:"request"`
	Tool        *string `json:"tool"`
	Agent       *string `json:"agent" added:"140"`
	Actor       *string `json:"actor" added:"140"`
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
	ID            string                    `json:"id,omitempty" added:"160"`
	Expected      string                    `json:"expected"`
	Seen          string                    `json:"seen"`
	Check         string                    `json:"check"`
	Type          string                    `json:"type"`
	Category      string                    `json:"category"`
	Actor         string                    `json:"actor,omitempty" added:"140"`
	Weight        *float64                  `json:"weight" group:"summary" nullable:"no"`
	Arm           string                    `json:"arm,omitempty" added:"132"`
	Activation    *check.ActivationPolarity `json:"activation" group:"summary"`
	Reads         check.Capability          `json:"reads"`
	Outcome       check.Outcome             `json:"outcome"`
	Reason        string                    `json:"reason"`
	Matches       *int                      `json:"matches,omitempty"`
	Requests      []check.MatchedRequest    `json:"requests,omitempty" added:"140"`
	Command       *check.CommandEvidence    `json:"command,omitempty" added:"241" nullable:"no"`
	activationMin int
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
		if t.AdapterFailed {
			counts.AdapterErrors++
			counts.ErroredTrials++
		}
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
				act.recordFinding(f)
			}
			switch f.Outcome {
			case check.Passed:
				counts.Passed++
				if c != nil {
					c.Passed++
					c.PassedWeight += w
					c.DecidedWeight += w
				}
			case check.Failed:
				counts.Failed++
				if c != nil {
					c.Failed++
					c.DecidedWeight += w
				}
			case check.Inconclusive:
				counts.Inconclusive++
				if c != nil {
					c.Inconclusive++
				}
			case check.GraderError:
				counts.GraderErrors++
				if c != nil {
					c.GraderErrors++
				}
			case check.Ungraded:
				counts.Ungraded++
				if c != nil {
					c.Ungraded++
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

func trialSuite(caseRef string) (string, bool) {
	suite, id, ok := strings.Cut(caseRef, ":")
	if !ok || !plan.ValidName(suite) || id == "" {
		return "", false
	}
	return suite, true
}

func (r *Result) populateIDs() {
	for i := range r.Evaluations {
		e := &r.Evaluations[i]
		e.ID = EvaluationID(r.Batch, e.Target)
		for j := range e.Trials {
			t := &e.Trials[j]
			t.ID = TrialID(r.Batch, e.Target, t.Case, t.Trial)
			for k := range t.Findings {
				f := &t.Findings[k]
				f.ID = FindingID(r.Batch, e.Target, t.Case, t.Trial, f.Check)
			}
		}
	}
}

func (r *Result) summarize(evalSuites [][]SuitePlan, sp *savedPlan) {
	var caseTags map[string][]string
	if sp != nil {
		caseTags = sp.tags
	}
	r.populateIDs()
	var allTrials []Trial
	planned := 0
	for i := range r.Evaluations {
		evalTotal := 0
		for _, suitePlan := range evalSuites[i] {
			evalTotal += suitePlan.PlannedTrials
		}
		planned += evalTotal
		es := summarizeTrials(r.Evaluations[i].Trials, evalTotal)
		r.Evaluations[i].Counts = &es.counts
		r.Evaluations[i].Categories = &es.categories
		r.Evaluations[i].AuthorizationFailed = &es.authFailed
		r.Evaluations[i].Activation = es.activation
		bySuite := make(map[string][]Trial, len(evalSuites[i]))
		for _, t := range r.Evaluations[i].Trials {
			suite, ok := trialSuite(t.Case)
			if !ok {
				panic(fmt.Sprintf("summarize: trial has invalid case %q", t.Case))
			}
			bySuite[suite] = append(bySuite[suite], t)
		}
		evalStats := computeEvaluationStatistics(r.Evaluations[i].Trials, caseTags)
		suites := make([]SuiteSummary, 0, len(evalSuites[i]))
		for _, suitePlan := range evalSuites[i] {
			ss := summarizeTrials(bySuite[suitePlan.Suite], suitePlan.PlannedTrials)
			suiteStats := evalStats
			if len(evalSuites[i]) > 1 {
				suiteStats = computeEvaluationStatistics(bySuite[suitePlan.Suite], caseTags)
			}
			suites = append(suites, SuiteSummary{
				Statistics:          suiteStats,
				Suite:               suitePlan.Suite,
				Counts:              ss.counts,
				Categories:          ss.categories,
				AuthorizationFailed: ss.authFailed,
				Activation:          ss.activation,
			})
		}
		r.Evaluations[i].Suites = suites
		r.Evaluations[i].Statistics = evalStats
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

	failed := false
	incomplete := false
	for _, e := range r.Evaluations {
		hasIncomplete := e.Counts.IncompleteTrials > 0 ||
			e.Counts.SetAside > 0 ||
			e.Counts.MissingTrials > 0 ||
			e.Counts.GraderErrors > 0 ||
			e.Counts.Ungraded > 0
		if e.Baseline == nil {
			if e.Counts.Failed > 0 {
				failed = true
			}
			if hasIncomplete || e.Counts.Inconclusive > 0 {
				incomplete = true
			}
			continue
		}
		if hasIncomplete {
			incomplete = true
		}
		if !incomplete && e.Counts.Inconclusive > 0 {
			for _, t := range e.Trials {
				if t.Status == SetAside {
					continue
				}
				for _, f := range t.Findings {
					if f.Outcome != check.Inconclusive {
						continue
					}
					rule, err := sp.baselineRule(e.Target, t.Case, f.Check)
					if err != nil || rule.appliesWithoutSkill {
						incomplete = true
						break
					}
				}
				if incomplete {
					break
				}
			}
		}
	}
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
	case "command":
		if f.Reads != check.Files || f.Matches != nil || f.Requests != nil || f.Actor != "" {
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
	if t.AdapterFailed || t.Status == SetupError {
		return f.Outcome == check.Inconclusive
	}
	if f.Outcome == check.Ungraded {
		return f.Reads != check.Files || t.Created != nil
	}
	if f.Reads == check.Answer {
		if f.Actor == "" || f.Actor == events.Caller {
			if t.Answer == nil {
				return f.Outcome == check.Inconclusive
			}
		} else if t.Events["message"] == 0 || t.Events["agent"] == 0 {
			return f.Outcome == check.Inconclusive
		}
	}
	if f.Type == "tool_order" && f.Actor != "" && f.Actor != events.Caller && t.Events["agent"] == 0 && f.Outcome == check.Passed {
		return false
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
		return t.Status == SetAside || (f.Type != "file_exists" && f.Type != "command")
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

func (r *Result) validate(id string, loadPlan func() (*savedPlan, error)) error {
	if r.Batch != id || !filepath.IsAbs(r.Folder) || filepath.Base(r.Folder) != id || r.Status != "finished" || len(r.Evaluations) == 0 {
		return errors.New("expected a finished batch with the requested ID and evaluations")
	}
	if r.ActivationUnknown != "" {
		return errors.New("unexpected activationUnknown in saved result")
	}
	hasSummary := r.Categories != nil
	hasSuites := r.Evaluations[0].Suites != nil
	hasAnyInventory := hasFileInventory(*r)
	if hasSuites && !hasSummary {
		return errors.New(`saved "suites" requires summary fields`)
	}
	evalRecordedBySuite := make([]map[string]int, len(r.Evaluations))
	targets := map[string]bool{}
	recorded := 0
	attempt := 0
	for evalIdx := range r.Evaluations {
		e := &r.Evaluations[evalIdx]
		if e.Target == "" || targets[e.Target] || e.Adapter == "" || e.Model == "" || len(e.Trials) == 0 {
			return errors.New("invalid or duplicate evaluation")
		}
		if e.ID != "" && e.ID != EvaluationID(id, e.Target) {
			return fmt.Errorf("evaluation %q has tampered id %q", e.Target, e.ID)
		}
		if e.TurnLimit != "" && e.TurnLimit != "use-time-limit" {
			return fmt.Errorf("evaluation %q has invalid turnLimit %q", e.Target, e.TurnLimit)
		}
		targets[e.Target] = true
		recordedBySuite := map[string]int{}
		trials := map[string]int{}
		for i := range e.Trials {
			t := &e.Trials[i]
			recorded++
			trials[t.Case]++
			suite, ok := trialSuite(t.Case)
			if !ok {
				return fmt.Errorf("invalid case %q at trial %d", t.Case, recorded)
			}
			if t.Asked == "" || t.Trial != trials[t.Case] || len(t.Findings) == 0 {
				return fmt.Errorf("invalid trial at trial %d", recorded)
			}
			if t.ID != "" && t.ID != TrialID(id, e.Target, t.Case, t.Trial) {
				return fmt.Errorf("trial %d has tampered id %q", recorded, t.ID)
			}
			if t.Setup != recorded {
				return fmt.Errorf("invalid setup %d at trial %d (expected %d)", t.Setup, recorded, recorded)
			}
			if t.Status == SetupError {
				if t.Attempt != nil {
					return fmt.Errorf("setup error trial at trial %d must have null attempt, got %d", recorded, *t.Attempt)
				}
			} else {
				if t.Attempt == nil {
					return fmt.Errorf("launched trial at trial %d is missing an attempt number", recorded)
				}
				attempt++
				if *t.Attempt != attempt {
					return fmt.Errorf("invalid attempt %d at trial %d (expected %d)", *t.Attempt, recorded, attempt)
				}
			}
			recordedBySuite[suite]++
			for kind, count := range t.Events {
				if kind == "" || count < 1 {
					return fmt.Errorf("invalid event count at trial %d", recorded)
				}
			}
			if t.EffortSource != nil && t.Effort == nil || t.Answer != nil && t.Events["message"] == 0 || (t.ReportedModel != nil || t.Effort != nil) && t.Events["settings"] == 0 || t.Usage != nil && t.Events["usage"] == 0 {
				return fmt.Errorf("missing evidence at trial %d", recorded)
			}
			if err := usage.Check(t.Usage, t.CostUnknown); err != nil {
				return fmt.Errorf("invalid usage at trial %d: %w", recorded, err)
			}
			switch t.Status {
			case Completed, Incomplete:
				if t.Events["start"] != 1 || t.Events["end"] != 1 {
					return fmt.Errorf("missing start or end at trial %d", recorded)
				}
			case CutOff:
				if t.Events["end"] != 0 {
					return fmt.Errorf("unexpected end at trial %d", recorded)
				}
			case SetupError:
				if t.Created != nil || t.Deleted != nil || t.NotSaved != nil || len(t.Events) != 0 {
					return fmt.Errorf("unexpected trial evidence after setup failure at trial %d", recorded)
				}
			case AdapterError, SetAside:
			default:
				return fmt.Errorf("invalid status at trial %d", recorded)
			}
			if !hasSummary && t.Status == AdapterError {
				t.AdapterFailed = true
			}
			if t.Status != SetAside && t.AdapterFailed != (t.Status == AdapterError) {
				return fmt.Errorf("inconsistent adapter failure at trial %d", recorded)
			}
			wrongModel := t.ReportedModel != nil && *t.ReportedModel != e.Model
			setAsideReason := wrongModel || t.OverlayRead != "" || len(t.ProtectedReads) > 0
			if setAsideReason != (t.Status == SetAside) || (t.Status != Completed && t.Problem == "") {
				return fmt.Errorf("inconsistent status at trial %d", recorded)
			}
			hasUnstoppedSignIn := false
			for _, pr := range t.ProtectedReads {
				if strings.TrimSpace(pr.Path) == "" || strings.ContainsRune(pr.Path, 0) || strings.TrimSpace(pr.Reason) == "" {
					return fmt.Errorf("invalid protectedRead at trial %d", recorded)
				}
				if pr.Kind != ProtectedKindFile && pr.Kind != ProtectedKindSignIn {
					return fmt.Errorf("invalid protectedRead kind %q at trial %d", pr.Kind, recorded)
				}
				if pr.Stopped {
					spec, ok := builtin.Lookup(e.Adapter)
					if !ok || !spec.DeniesReads || t.DeniedReads == nil || !deniedPathCovered(pr.Path, *t.DeniedReads) {
						return fmt.Errorf("stopped protectedRead without matching read denial at trial %d", recorded)
					}
				}
				if pr.Kind == ProtectedKindSignIn && !pr.Stopped {
					hasUnstoppedSignIn = true
				}
			}
			if hasUnstoppedSignIn {
				if t.SignInWarning != SignInReadWarning {
					return fmt.Errorf("missing or invalid signInWarning at trial %d", recorded)
				}
			} else if t.SignInWarning != "" {
				return fmt.Errorf("unexpected signInWarning without unstopped sign-in read at trial %d", recorded)
			}
			if t.FileInventory != nil && (t.Status == SetupError || !t.FileInventory.valid()) {
				return fmt.Errorf("invalid fileInventory at trial %d", recorded)
			}
			if hasAnyInventory && t.Status != SetupError && t.FileInventory == nil {
				return fmt.Errorf("missing fileInventory at trial %d", recorded)
			}
			if t.LaunchCheckSkills != nil {
				if e.Adapter != codexcli.Name || t.Status == SetupError {
					return fmt.Errorf("unexpected launchCheckSkills at trial %d", recorded)
				}
				seenLaunchSkills := map[string]bool{}
				for _, sk := range *t.LaunchCheckSkills {
					if strings.TrimSpace(sk) == "" || strings.ContainsRune(sk, 0) || seenLaunchSkills[sk] {
						return fmt.Errorf("invalid launchCheckSkills at trial %d", recorded)
					}
					seenLaunchSkills[sk] = true
				}
			}
			if len(t.OriginalSkillReads) > 0 {
				seenSkills := map[string]bool{}
				for _, sk := range t.OriginalSkillReads {
					if strings.TrimSpace(sk) == "" || strings.ContainsRune(sk, 0) || seenSkills[sk] {
						return fmt.Errorf("invalid originalSkillReads at trial %d", recorded)
					}
					seenSkills[sk] = true
				}
			}
			if t.ReadNotice != "" && (e.Adapter != pi.Name || t.ReadNotice != PiReadLimitationNotice) {
				return fmt.Errorf("invalid readNotice at trial %d", recorded)
			}
			wantModelStatus := modelStatusFor(t.Status, t.ReportedModel, e.Model)
			if hasSummary && !equalPtr(t.ModelStatus, wantModelStatus) {
				return fmt.Errorf("inconsistent modelStatus at trial %d", recorded)
			}
			t.ModelStatus = wantModelStatus
			if t.PinnedModel != nil {
				if strings.TrimSpace(*t.PinnedModel) == "" {
					return fmt.Errorf("blank pinnedModel at trial %d", recorded)
				}
				if *t.PinnedModel == e.Model {
					if t.PinnedModelNote != "" {
						return fmt.Errorf("unexpected pinnedModelNote when pinned model matches target at trial %d", recorded)
					}
				} else if t.PinnedModelNote != PinnedModelDifferentNote {
					return fmt.Errorf("missing or invalid pinnedModelNote when pinned model differs from target at trial %d", recorded)
				}
			} else if t.PinnedModelNote != "" {
				return fmt.Errorf("unexpected pinnedModelNote without pinnedModel at trial %d", recorded)
			}
			if t.LimitReached != "" {
				if t.LimitReached != "time" && t.LimitReached != "turns" {
					return fmt.Errorf("invalid limitReached %q at trial %d", t.LimitReached, recorded)
				}
				if t.LimitReached == "turns" {
					spec, ok := builtin.Lookup(e.Adapter)
					if !ok || !spec.EnforcesTurnLimit || e.TurnLimit != "" || t.Events["end"] != 1 || (t.Status != Incomplete && t.Status != SetAside) {
						return fmt.Errorf("inconsistent limitReached %q at trial %d", t.LimitReached, recorded)
					}
				}
				if t.LimitReached == "time" && t.Status != Incomplete && t.Status != SetAside && t.Status != AdapterError {
					return fmt.Errorf("inconsistent limitReached %q at trial %d", t.LimitReached, recorded)
				}
			}
			if t.TurnLimitNote != "" && e.TurnLimit != "use-time-limit" {
				return fmt.Errorf("unexpected turnLimitNote without turnLimit on evaluation at trial %d", recorded)
			}
			sp, err := loadPlan()
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			if t.OverlayRead != "" && ((t.Events["request"] == 0 && !slices.ContainsFunc(t.ProtectedReads, func(pr ProtectedRead) bool {
				return pr.Kind == ProtectedKindFile && pr.Path == t.OverlayRead
			})) || sp == nil || !sp.hasOverlay(t.OverlayRead)) {
				return fmt.Errorf("invalid overlayRead at trial %d", recorded)
			}
			if sp != nil {
				if t.FileInventory != nil && !t.FileInventory.matchesSkills(sp) {
					return fmt.Errorf("fileInventory at trial %d does not match the saved skills", recorded)
				}
				if t.LimitReached == "turns" {
					target := sp.targetsByName[e.Target]
					if target.Adapter != e.Adapter || target.TurnLimit != nil || sp.casesByRef[t.Case].MaxTurns == nil {
						return fmt.Errorf("limitReached %q at trial %d does not match the saved plan", t.LimitReached, recorded)
					}
				}
				if target, ok := sp.targetsByName[e.Target]; ok && e.TurnLimit != "" {
					savedTL := ""
					if target.TurnLimit != nil {
						savedTL = *target.TurnLimit
					}
					if e.TurnLimit != savedTL {
						return fmt.Errorf("evaluation %q turnLimit %q does not match saved plan %q", e.Target, e.TurnLimit, savedTL)
					}
				}
				if t.TurnLimitNote != "" {
					sc, ok := sp.casesByRef[t.Case]
					if !ok || sc.MaxTurns == nil {
						return fmt.Errorf("unexpected turnLimitNote for case %q without maxTurns at trial %d", t.Case, recorded)
					}
					secs := sp.timeoutSecondsFor(sc)
					wantNote := TurnLimitNoteFor(*sc.MaxTurns, e.Adapter, secs)
					if t.TurnLimitNote != wantNote {
						return fmt.Errorf("turnLimitNote %q at trial %d does not match expected %q", t.TurnLimitNote, recorded, wantNote)
					}
				}
				wantPinned, ok := sp.pinnedModels[t.Case]
				if !ok {
					return fmt.Errorf("case %q at trial %d is not in the saved plan", t.Case, recorded)
				}
				gotPinned := ""
				if t.PinnedModel != nil {
					gotPinned = *t.PinnedModel
				}
				if gotPinned != wantPinned {
					return fmt.Errorf("pinnedModel %q at trial %d does not match saved plan %q", gotPinned, recorded, wantPinned)
				}
				if t.Tags != nil && !slices.Equal(t.Tags, sp.tags[t.Case]) {
					return fmt.Errorf("tags at trial %d do not match saved plan", recorded)
				}
			}
			if (t.Created == nil) != (t.Deleted == nil) || (t.Created == nil) != (t.NotSaved == nil) {
				return fmt.Errorf("created, deleted and notSaved must all be lists or all be null at trial %d", recorded)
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
					return fmt.Errorf("invalid %s at trial %d", list.field, recorded)
				}
			}
			if t.InvokedSkills != nil && (t.Events["settings"] == 0 || t.AdapterFailed || t.Status == SetupError) {
				return fmt.Errorf("missing prompt invocation evidence at trial %d", recorded)
			}
			if t.Refusals != nil {
				if len(*t.Refusals) > 0 && (t.Events["refusal"] == 0 || t.AdapterFailed || t.Status == SetupError) {
					return fmt.Errorf("missing refusal evidence at trial %d", recorded)
				}
				for _, ref := range *t.Refusals {
					if strings.TrimSpace(ref.Enforcement) == "" {
						return fmt.Errorf("invalid refusal at trial %d", recorded)
					}
					if err := validateAgentActor(ref.Agent, ref.Actor, t.Events["agent"]); err != nil {
						return fmt.Errorf("invalid refusal at trial %d: %w", recorded, err)
					}
				}
			}
			checks := map[string]bool{}
			for j := range t.Findings {
				f := &t.Findings[j]
				if f.ID != "" && f.ID != FindingID(id, e.Target, t.Case, t.Trial, f.Check) {
					return fmt.Errorf("check %q at trial %d has tampered id %q", f.Check, recorded, f.ID)
				}
				validType := f.Type == "regex" || f.Type == "file_exists" || f.Type == "tool_used" || f.Type == "tool_order" || f.Type == "command"
				validReads := f.Reads == check.Answer || f.Reads == check.Files || f.Reads == check.Trace || f.Reads == check.Requests
				if f.Check == "" || checks[f.Check] || f.Expected == "" || f.Seen == "" || f.Reason == "" ||
					!validType || !check.ValidCategory(f.Category) || !validReads || f.Matches != nil && *f.Matches < 0 {
					return fmt.Errorf("invalid finding at trial %d", recorded)
				}
				if f.Weight != nil && !check.ValidWeight(*f.Weight) {
					return fmt.Errorf("invalid check weight at trial %d", recorded)
				}
				if f.Arm != "" && !check.ValidArm(f.Arm) {
					return fmt.Errorf("invalid check arm %q at trial %d", f.Arm, recorded)
				}
				if f.Actor != "" && sp == nil {
					return fmt.Errorf("actor check %q at trial %d requires a saved plan", f.Check, recorded)
				}
				var savedCh savedCheck
				if sp != nil {
					var ok bool
					savedCh, ok = sp.checks[t.Case][f.Check]
					if !ok {
						return fmt.Errorf("check %q at trial %d is not in the saved plan for case %q", f.Check, recorded, t.Case)
					}
					if f.Type != savedCh.Type {
						return fmt.Errorf("check %q type at trial %d does not match saved plan", f.Check, recorded)
					}
					if f.Category != savedCh.Category {
						return fmt.Errorf("check %q category at trial %d does not match saved plan", f.Check, recorded)
					}
					if f.Arm != savedCh.Arm {
						return fmt.Errorf("check %q arm %q at trial %d does not match saved plan %q", f.Check, f.Arm, recorded, savedCh.Arm)
					}
					if f.Actor != savedCh.Actor {
						return fmt.Errorf("check %q actor %q at trial %d does not match saved plan %q", f.Check, f.Actor, recorded, savedCh.Actor)
					}
					if f.Type == "tool_used" && f.Actor != "" && (f.Outcome == check.Passed || f.Outcome == check.Failed) {
						if f.Matches == nil {
							return fmt.Errorf("missing match count on actor check %q at trial %d", f.Check, recorded)
						}
						if savedCh.matchesInRange(*f.Matches) != (f.Outcome == check.Passed) {
							return fmt.Errorf("match count contradicts actor check %q at trial %d", f.Check, recorded)
						}
						if f.Actor != events.Caller && t.Events["agent"] == 0 && f.Outcome == check.Passed && (*savedCh.Min != 0 || savedCh.Max != nil) {
							return fmt.Errorf("delegated tool_used check %q cannot pass without agent events at trial %d", f.Check, recorded)
						}
					}
				}
				if f.Actor != "" && (f.Type == "file_exists" || f.Type == "command" || f.Reads == check.Files || f.Reads == check.Trace) {
					return fmt.Errorf("invalid actor on check %q at trial %d", f.Check, recorded)
				}
				if f.Command != nil && f.Type != "command" {
					return fmt.Errorf("unexpected command evidence on check %q at trial %d", f.Check, recorded)
				}
				if f.Type == "command" && (f.Outcome == check.Passed || f.Outcome == check.Failed) && f.Command == nil {
					return fmt.Errorf("missing command evidence on %s check %q at trial %d", f.Outcome, f.Check, recorded)
				}
				if f.Command != nil {
					if f.Command.OverlaySHA256 != "" && !plan.IsValidSHA256(f.Command.OverlaySHA256) {
						return fmt.Errorf("invalid command overlaySha256 on check %q at trial %d", f.Check, recorded)
					}
					if sp != nil && f.Command.OverlaySHA256 != savedCh.OverlaySHA256 {
						return fmt.Errorf("command overlaySha256 on check %q at trial %d does not match saved plan", f.Check, recorded)
					}
					if !f.validCommandOutcome(savedCh.Unchanged) {
						return fmt.Errorf("command evidence contradicts %s finding on check %q at trial %d", f.Outcome, f.Check, recorded)
					}
				}
				if f.Actor != "" && f.Actor != events.Caller && !plan.ValidName(f.Actor) {
					return fmt.Errorf("invalid actor %q on check %q at trial %d", f.Actor, f.Check, recorded)
				}
				if f.Requests != nil && f.Type != "tool_used" && f.Type != "tool_order" {
					return fmt.Errorf("unexpected requests on check %q at trial %d", f.Check, recorded)
				}
				if f.Type == "tool_used" && (f.Requests != nil || f.Actor != "") && f.Matches != nil && len(f.Requests) != *f.Matches {
					return fmt.Errorf("requests count does not match matches on check %q at trial %d", f.Check, recorded)
				}
				if f.Actor != "" && f.Type == "tool_order" && f.Outcome == check.Passed && len(f.Requests) != 2 {
					return fmt.Errorf("missing order evidence on actor check %q at trial %d", f.Check, recorded)
				}
				if len(f.Requests) > 0 {
					if f.Type == "tool_used" && len(f.Requests) > t.Events["request"] {
						return fmt.Errorf("requests count exceeds request events on check %q at trial %d", f.Check, recorded)
					}
					if f.Type == "tool_order" && (len(f.Requests) > 2 || t.Events["request"] == 0) {
						return fmt.Errorf("invalid tool_order requests on check %q at trial %d", f.Check, recorded)
					}
					for _, mr := range f.Requests {
						if strings.TrimSpace(mr.Tool) == "" || (mr.Request != nil && strings.TrimSpace(*mr.Request) == "") {
							return fmt.Errorf("invalid matched request on check %q at trial %d", f.Check, recorded)
						}
						if mr.Refused && t.Events["refusal"] == 0 {
							return fmt.Errorf("refused matched request without refusal events on check %q at trial %d", f.Check, recorded)
						}
						if f.Actor != "" && (mr.Actor == nil || *mr.Actor != f.Actor) {
							return fmt.Errorf("matched request actor does not match check %q at trial %d", f.Check, recorded)
						}
						if err := validateAgentActor(mr.Agent, mr.Actor, t.Events["agent"]); err != nil {
							return fmt.Errorf("invalid matched request on check %q at trial %d: %w", f.Check, recorded, err)
						}
					}
				}
				if f.Activation != nil && (f.Type != "tool_used" || f.Category != "activation") {
					return fmt.Errorf("invalid activation polarity at trial %d", recorded)
				}
				checks[f.Check] = true
				if !t.supports(*f) || !hasSummary && f.Outcome == check.Ungraded {
					return fmt.Errorf("unsupported finding at trial %d", recorded)
				}
				if f.Type != "tool_used" || f.Category != "activation" || r.ActivationUnknown != "" {
					continue
				}
				sp, err := loadPlan()
				if !hasSummary && errors.Is(err, fs.ErrNotExist) {
					r.ActivationUnknown = "the legacy batch has no saved plan to identify Skill checks"
					continue
				}
				if err != nil {
					return err
				}
				if err := f.validateActivation(sp.checks[t.Case][f.Check], t.Events["request"], hasSummary); err != nil {
					return fmt.Errorf("check %q at trial %d: %w", f.Check, recorded, err)
				}
			}
			if sp != nil && len(checks) != len(sp.checks[t.Case]) {
				return fmt.Errorf("missing findings for case %q at trial %d", t.Case, recorded)
			}
		}
		evalRecordedBySuite[evalIdx] = recordedBySuite
	}
	if r.Counts.PlannedTrials < recorded {
		return errors.New("planned trials cannot be fewer than recorded trials")
	}
	evalPlanned := make([]int, len(r.Evaluations))
	if hasSummary {
		sumPlanned := 0
		for i, e := range r.Evaluations {
			switch {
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
	} else {
		if len(r.Evaluations) > 1 && r.Counts.PlannedTrials != recorded {
			return errors.New(`multi-target batch with missing trials requires per-evaluation "counts"`)
		}
		for i, e := range r.Evaluations {
			evalPlanned[i] = len(e.Trials)
		}
		if len(r.Evaluations) == 1 {
			evalPlanned[0] = r.Counts.PlannedTrials
		}
	}
	var evalSuites [][]SuitePlan
	var savedEvalSuites [][]SuiteSummary
	var err error
	if hasSuites {
		evalSuites, savedEvalSuites, err = r.validateSavedSuites(evalPlanned, evalRecordedBySuite, loadPlan)
	} else {
		evalSuites, err = r.deriveLegacySuites(evalPlanned, evalRecordedBySuite, loadPlan)
	}
	if err != nil {
		return err
	}

	savedBatch := r.Summary()
	savedOutcome, savedExit := r.Outcome, r.ExitCode
	savedEvals := make([]Summary, len(r.Evaluations))
	savedEvalStats := make([]*stats.EvaluationStatistics, len(r.Evaluations))
	for i, e := range r.Evaluations {
		if s, ok := e.Summary(); ok {
			savedEvals[i] = s
		}
		savedEvalStats[i] = e.Statistics
	}

	sp, spErr := loadPlan()
	if spErr != nil && !errors.Is(spErr, fs.ErrNotExist) {
		return spErr
	}
	for _, e := range r.Evaluations {
		if sp == nil {
			if e.Baseline != nil {
				return fmt.Errorf("evaluation %q baseline requires plan.json", e.Target)
			}
			continue
		}
		if target, ok := sp.targetsByName[e.Target]; ok {
			if !e.Baseline.Equal(target.Baseline) {
				return fmt.Errorf("evaluation %q baseline does not match saved plan", e.Target)
			}
		} else if e.Baseline != nil {
			return fmt.Errorf("evaluation %q baseline does not match saved plan", e.Target)
		}
	}
	r.summarize(evalSuites, sp)
	if savedOutcome != r.Outcome || savedExit != r.ExitCode {
		return errors.New("summary doesn't match the saved trials")
	}
	hasStats := savedEvalStats[0] != nil
	for i, e := range r.Evaluations {
		if (savedEvalStats[i] != nil) != hasStats {
			return fmt.Errorf(`incomplete statistics: evaluation %q must match the other evaluations`, e.Target)
		}
		if hasStats && !stats.EqualEvaluation(savedEvalStats[i], e.Statistics) {
			return fmt.Errorf("evaluation %q statistics don't match the saved trials", e.Target)
		}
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
		if !hasSuites {
			continue
		}
		for j, got := range e.Suites {
			saved := savedEvalSuites[i][j]
			if saved.Suite != got.Suite || saved.Counts != got.Counts || !equalCategorySummaries(&saved.Categories, &got.Categories) || saved.AuthorizationFailed != got.AuthorizationFailed || !equalActivationSummary(saved.Activation, got.Activation) {
				return fmt.Errorf("evaluation %q suite %q summary doesn't match the saved trials", e.Target, got.Suite)
			}
			if (saved.Statistics != nil) != hasStats {
				return fmt.Errorf(`incomplete statistics: evaluation %q suite %q must match the evaluation`, e.Target, got.Suite)
			}
			if hasStats && !stats.EqualEvaluation(saved.Statistics, got.Statistics) {
				return fmt.Errorf("evaluation %q suite %q statistics don't match the saved trials", e.Target, got.Suite)
			}
		}
	}
	return nil
}

func (r *Result) validateSavedSuites(evalPlanned []int, evalRecordedBySuite []map[string]int, loadPlan func() (*savedPlan, error)) ([][]SuitePlan, [][]SuiteSummary, error) {
	sp, err := loadPlan()
	if err != nil {
		return nil, nil, fmt.Errorf(`saved "suites" require plan.json: %w`, err)
	}
	if sp.emptySuite != "" {
		return nil, nil, fmt.Errorf("saved plan suite %q has no cases", sp.emptySuite)
	}
	evalSuites := make([][]SuitePlan, len(r.Evaluations))
	savedEvalSuites := make([][]SuiteSummary, len(r.Evaluations))
	for i, e := range r.Evaluations {
		if len(e.Suites) == 0 {
			return nil, nil, fmt.Errorf(`evaluation %q "suites" cannot be empty`, e.Target)
		}
		savedEvalSuites[i] = slices.Clone(e.Suites)
		plans := make([]SuitePlan, 0, len(e.Suites))
		for _, ss := range e.Suites {
			wantPlanned, ok := sp.suitePlanned[ss.Suite]
			if !ok {
				return nil, nil, fmt.Errorf("evaluation %q lists unknown suite %q not in saved plan", e.Target, ss.Suite)
			}
			if ss.Counts.PlannedTrials != wantPlanned {
				return nil, nil, fmt.Errorf(`evaluation %q suite %q "plannedTrials" (%d) does not match saved plan (%d)`, e.Target, ss.Suite, ss.Counts.PlannedTrials, wantPlanned)
			}
			plans = append(plans, SuitePlan{Suite: ss.Suite, PlannedTrials: ss.Counts.PlannedTrials})
		}
		suiteSum, err := checkSuitePlans(plans, evalRecordedBySuite[i])
		if err != nil {
			return nil, nil, fmt.Errorf("evaluation %q: %w", e.Target, err)
		}
		if len(plans) != len(sp.suites) {
			return nil, nil, fmt.Errorf("evaluation %q suites do not match saved plan suites", e.Target)
		}
		if suiteSum != evalPlanned[i] {
			return nil, nil, fmt.Errorf(`evaluation %q suite "plannedTrials" sum (%d) does not match evaluation "plannedTrials" (%d)`, e.Target, suiteSum, evalPlanned[i])
		}
		evalSuites[i] = plans
	}
	return evalSuites, savedEvalSuites, nil
}

func (r *Result) deriveLegacySuites(evalPlanned []int, evalRecordedBySuite []map[string]int, loadPlan func() (*savedPlan, error)) ([][]SuitePlan, error) {
	evalSuites := make([][]SuitePlan, len(r.Evaluations))
	for i, e := range r.Evaluations {
		recBySuite := evalRecordedBySuite[i]
		if evalPlanned[i] == len(e.Trials) {
			plans := make([]SuitePlan, 0, len(recBySuite))
			for _, alias := range slices.Sorted(maps.Keys(recBySuite)) {
				plans = append(plans, SuitePlan{Suite: alias, PlannedTrials: recBySuite[alias]})
			}
			evalSuites[i] = plans
			continue
		}
		sp, err := loadPlan()
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		if sp != nil {
			if sp.totalTrials != evalPlanned[i] {
				return nil, fmt.Errorf(`evaluation %q saved plan total (%d) does not match evaluation "plannedTrials" (%d)`, e.Target, sp.totalTrials, evalPlanned[i])
			}
			for suite, count := range recBySuite {
				plannedCount, ok := sp.suitePlanned[suite]
				if !ok || count > plannedCount {
					return nil, fmt.Errorf("evaluation %q recorded trials for suite %q do not match saved plan", e.Target, suite)
				}
			}
			evalSuites[i] = sp.suites
			continue
		}
		if len(recBySuite) == 1 {
			for alias := range recBySuite {
				evalSuites[i] = []SuitePlan{{Suite: alias, PlannedTrials: evalPlanned[i]}}
			}
			continue
		}
		return nil, fmt.Errorf(`evaluation %q has missing trials across multiple suites without saved "suites" or plan.json`, e.Target)
	}
	return evalSuites, nil
}

func validateAgentActor(agent, actor *string, agentEvents int) error {
	if agent != nil && strings.TrimSpace(*agent) == "" {
		return errors.New("blank agent")
	}
	if actor == nil {
		return nil
	}
	if strings.TrimSpace(*actor) == "" || strings.ContainsRune(*actor, 0) {
		return fmt.Errorf("invalid actor %q", *actor)
	}
	if agent == nil {
		return errors.New("actor without agent")
	}
	if *agent == events.Caller {
		if *actor != events.Caller {
			return fmt.Errorf("caller agent cannot resolve to actor %q", *actor)
		}
		return nil
	}
	if strings.EqualFold(*actor, events.Caller) {
		return fmt.Errorf("delegated agent %q cannot resolve to actor %q", *agent, *actor)
	}
	if agentEvents == 0 {
		return errors.New("delegated actor without agent events")
	}
	return nil
}

func (f Finding) validCommandOutcome(unchanged []string) bool {
	c := f.Command
	switch {
	case len(c.Tampered) > 0:
		return f.Outcome == check.Failed && c.ExitCode == nil && !c.TimedOut && c.LaunchError == "" &&
			!c.StdoutTruncated && !c.StderrTruncated && validPathList(c.Tampered) &&
			!slices.ContainsFunc(c.Tampered, func(p string) bool {
				return strings.ContainsRune(p, 0) || !matchesUnchanged(unchanged, p)
			})
	case c.LaunchError != "":
		return f.Outcome == check.GraderError && c.ExitCode == nil && !c.TimedOut && strings.TrimSpace(c.LaunchError) != ""
	case c.TimedOut:
		return f.Outcome == check.GraderError && c.ExitCode == nil
	case c.ExitCode == nil:
		return f.Outcome == check.GraderError
	case *c.ExitCode == 0:
		return f.Outcome == check.Passed
	default:
		return f.Outcome == check.Failed && *c.ExitCode > 0 && *c.ExitCode <= 255
	}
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
