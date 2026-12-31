package batch

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/ivanhxlabs/evalspan/internal/home"
	"github.com/ivanhxlabs/evalspan/internal/stats"
	"github.com/ivanhxlabs/evalspan/internal/strictjson"
)

type ActivationComparison struct {
	Baseline              *ActivationSummary `json:"baseline"`
	Candidate             *ActivationSummary `json:"candidate"`
	PrecisionDelta        *float64           `json:"precisionDelta"`
	RecallDelta           *float64           `json:"recallDelta"`
	F1Delta               *float64           `json:"f1Delta"`
	FalseTriggerRateDelta *float64           `json:"falseTriggerRateDelta"`
}

type ComparisonStatistics struct {
	ComparisonMetrics
	Suites []SuiteComparisonStatistics `json:"suites"`
}

type SuiteComparisonStatistics struct {
	Suite string `json:"suite"`
	ComparisonMetrics
}

type ComparisonMetrics struct {
	Baseline          stats.SuiteSummaryStats         `json:"baseline"`
	Candidate         stats.SuiteSummaryStats         `json:"candidate"`
	Delta             stats.SuiteComparisonDelta      `json:"delta"`
	Tags              []stats.TagComparisonStatistics `json:"tags"`
	Usage             stats.UsageComparison           `json:"usage"`
	Activation        *ActivationComparison           `json:"activation"`
	SingleTrialNotice *string                         `json:"singleTrialNotice"`
}

type comparedCaseInput struct {
	pair                           stats.CompareCaseInput
	baseUsage, candUsage           []stats.TrialUsage
	baseActivation, candActivation *ActivationSummary
	inconclusiveReason             string
}

func comparisonMetrics(cases []comparedCaseInput) ComparisonMetrics {
	pairs := make([]stats.CompareCaseInput, 0, len(cases))
	deltaPairs := make([]stats.CompareCaseInput, 0, len(cases))
	base := make([]stats.CaseInput, 0, len(cases))
	cand := make([]stats.CaseInput, 0, len(cases))
	var baseUsage, candUsage []stats.TrialUsage
	var baseActivation, candActivation *ActivationSummary
	var inconclusiveReason string
	for _, c := range cases {
		pairs = append(pairs, c.pair)
		if c.inconclusiveReason == "" {
			deltaPairs = append(deltaPairs, c.pair)
		} else if inconclusiveReason == "" {
			inconclusiveReason = c.inconclusiveReason
		}
		base = append(base, c.pair.Baseline)
		cand = append(cand, c.pair.Candidate)
		baseUsage = append(baseUsage, c.baseUsage...)
		candUsage = append(candUsage, c.candUsage...)
		mergeActivationSummary(&baseActivation, c.baseActivation)
		mergeActivationSummary(&candActivation, c.candActivation)
	}
	delta := stats.ComputeSuiteComparisonDelta(deltaPairs)
	if len(deltaPairs) == 0 && inconclusiveReason != "" {
		clearComparisonDelta(&delta.ReliabilityDelta, inconclusiveReason)
	}
	return ComparisonMetrics{
		Baseline:          stats.ComputeSuiteSummary(base),
		Candidate:         stats.ComputeSuiteSummary(cand),
		Delta:             delta,
		Tags:              stats.ComputeTagComparisons(deltaPairs),
		Usage:             stats.ComputeUsageComparison(baseUsage, candUsage),
		Activation:        buildActivationComparison(baseActivation, candActivation),
		SingleTrialNotice: stats.CompareSingleTrialNotice(pairs),
	}
}

func clearComparisonDelta(d *stats.ReliabilityDelta, reason string) {
	r := reason
	d.PassRate = nil
	d.PassRateReason = &r
	d.PassAll = nil
	d.PassAllReason = &r
	d.PassAny = nil
	d.PassAnyReason = &r
}

func readLaunchDurations(folder *home.Folder, batchID string, evaluations []Evaluation) (map[int]float64, string, error) {
	durations := map[int]float64{}
	if folder == nil {
		return durations, "", nil
	}
	data, err := readEvidenceFile(folder, "launches.jsonl")
	if errors.Is(err, os.ErrNotExist) {
		return durations, "", nil
	}
	if err != nil {
		return nil, "", err
	}
	if len(data) == 0 {
		return durations, "", nil
	}
	endsWithNewline := data[len(data)-1] == '\n'
	rawLines := bytes.Split(data, []byte("\n"))
	if endsWithNewline {
		rawLines = rawLines[:len(rawLines)-1]
	}
	type identity struct {
		setup                    int
		target, adapter, caseRef string
		trial                    int
	}
	expected := map[int]identity{}
	for _, eval := range evaluations {
		for _, trial := range eval.Trials {
			if trial.Attempt != nil {
				expected[*trial.Attempt] = identity{trial.Setup, eval.Target, eval.Adapter, trial.Case, trial.Trial}
			}
		}
	}
	starts := map[int]time.Time{}
	finished := map[int]bool{}
	var warning string
	for i, line := range rawLines {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		if i == len(rawLines)-1 && !endsWithNewline && strictjson.IsTruncatedObject(line) {
			warning = fmt.Sprintf("ignored half-written last line in launches.jsonl for batch %s", batchID)
			break
		}
		var rec launchRecord
		if err := strictjson.DecodeRecord(line, &rec); err != nil {
			return nil, "", fmt.Errorf("launches.jsonl line %d: %w", i+1, err)
		}
		if rec.Setup < 1 || rec.Attempt < 1 {
			return nil, "", fmt.Errorf("launches.jsonl line %d: invalid setup or attempt", i+1)
		}
		ts, err := time.Parse(time.RFC3339Nano, rec.Time)
		if err != nil {
			return nil, "", fmt.Errorf("launches.jsonl line %d: invalid time %q: %w", i+1, rec.Time, err)
		}
		id := identity{rec.Setup, rec.Target, rec.Adapter, rec.Case, rec.Trial}
		if want, ok := expected[rec.Attempt]; !ok || id != want {
			return nil, "", fmt.Errorf("launches.jsonl line %d: identity does not match saved attempt %d", i+1, rec.Attempt)
		}
		switch rec.Phase {
		case "starting":
			if _, ok := starts[rec.Attempt]; ok {
				return nil, "", fmt.Errorf("launches.jsonl line %d: duplicate starting phase for attempt %d", i+1, rec.Attempt)
			}
			if finished[rec.Attempt] {
				return nil, "", fmt.Errorf("launches.jsonl line %d: starting after finished for attempt %d", i+1, rec.Attempt)
			}
			starts[rec.Attempt] = ts
		case "finished":
			if finished[rec.Attempt] {
				return nil, "", fmt.Errorf("launches.jsonl line %d: duplicate finished phase for attempt %d", i+1, rec.Attempt)
			}
			finished[rec.Attempt] = true
			if start, ok := starts[rec.Attempt]; ok && !ts.Before(start) {
				durations[rec.Attempt] = ts.Sub(start).Seconds()
			}
		default:
			return nil, "", fmt.Errorf("launches.jsonl line %d: unknown phase %q", i+1, rec.Phase)
		}
	}
	return durations, warning, nil
}

func sideCaseInput(caseRef, caseName string, tags []string, side *sideCaseData, comparedChecks map[string]bool) stats.CaseInput {
	in := stats.CaseInput{
		Case:           caseRef,
		CaseName:       caseName,
		Tags:           slices.Clone(tags),
		Trials:         len(side.countable) + side.setAside,
		SetAsideTrials: side.setAside,
	}
	for _, ot := range side.countable {
		recordTrialDecision(&in, classifyTrial(ot.trial, comparedChecks))
	}
	return in
}

func trialUsageForSide(side *sideCaseData, durations map[int]float64) []stats.TrialUsage {
	out := make([]stats.TrialUsage, 0, len(side.countable))
	for _, ot := range side.countable {
		t := ot.trial
		if t.Status != Completed {
			out = append(out, stats.TrialUsage{Incomplete: true})
			continue
		}
		item := stats.TrialUsage{CostUnknown: t.CostUnknown}
		if t.Usage != nil {
			item.InputTokens = t.Usage.InputTokens
			item.OutputTokens = t.Usage.OutputTokens
			item.Cost = t.Usage.Cost
			item.Estimated = t.Usage.Estimated
		}
		if t.Attempt != nil {
			if d, ok := durations[*t.Attempt]; ok {
				v := d
				item.WallTimeSeconds = &v
			}
		}
		out = append(out, item)
	}
	return out
}

func summarizeCompareActivation(side *sideCaseData, comparedChecks map[string]bool) *ActivationSummary {
	var act ActivationSummary
	hasAct := false
	for _, ot := range side.countable {
		for _, f := range ot.trial.Findings {
			if !comparedChecks[f.Check] || f.Activation == nil {
				continue
			}
			hasAct = true
			act.recordFinding(f)
		}
	}
	for _, t := range side.setAsideTrials {
		for _, f := range t.Findings {
			if !comparedChecks[f.Check] || f.Activation == nil {
				continue
			}
			hasAct = true
			act.SetAside++
		}
	}
	if !hasAct {
		return nil
	}
	return &act
}

func mergeActivationSummary(dst **ActivationSummary, src *ActivationSummary) {
	if src == nil {
		return
	}
	if *dst == nil {
		copyAct := *src
		*dst = &copyAct
		return
	}
	d := *dst
	d.TruePositives += src.TruePositives
	d.FalseNegatives += src.FalseNegatives
	d.TrueNegatives += src.TrueNegatives
	d.FalsePositives += src.FalsePositives
	d.Inconclusive += src.Inconclusive
	d.GraderErrors += src.GraderErrors
	d.Ungraded += src.Ungraded
	d.SetAside += src.SetAside
}

func buildActivationComparison(baseAct, candAct *ActivationSummary) *ActivationComparison {
	if baseAct == nil && candAct == nil {
		return nil
	}
	if baseAct != nil {
		baseAct.finish()
	}
	if candAct != nil {
		candAct.finish()
	}
	diffOpt := func(b, c *float64) *float64 {
		if b == nil || c == nil {
			return nil
		}
		v := stats.NormalizeZero(*c - *b)
		return &v
	}
	cmp := &ActivationComparison{
		Baseline:  baseAct,
		Candidate: candAct,
	}
	if baseAct != nil && candAct != nil {
		cmp.PrecisionDelta = diffOpt(baseAct.Precision, candAct.Precision)
		cmp.RecallDelta = diffOpt(baseAct.Recall, candAct.Recall)
		cmp.F1Delta = diffOpt(baseAct.F1, candAct.F1)
		cmp.FalseTriggerRateDelta = diffOpt(baseAct.FalseTriggerRate, candAct.FalseTriggerRate)
	}
	return cmp
}
