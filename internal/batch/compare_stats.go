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
	Baseline          stats.SuiteSummaryStats         `json:"baseline"`
	Candidate         stats.SuiteSummaryStats         `json:"candidate"`
	Delta             stats.SuiteComparisonDelta      `json:"delta"`
	Tags              []stats.TagComparisonStatistics `json:"tags"`
	Usage             stats.UsageComparison           `json:"usage"`
	Activation        *ActivationComparison           `json:"activation"`
	SingleTrialNotice *string                         `json:"singleTrialNotice"`
}

func readLaunchDurations(folder *home.Folder, batchID string) (map[int]float64, string, error) {
	durations := map[int]float64{}
	if folder == nil {
		return durations, "", nil
	}
	data, err := readEvidenceFile(folder, "launches.jsonl")
	if errors.Is(err, os.ErrNotExist) || len(data) == 0 {
		return durations, "", nil
	}
	if err != nil {
		return nil, "", err
	}
	endsWithNewline := data[len(data)-1] == '\n'
	rawLines := bytes.Split(data, []byte("\n"))
	if endsWithNewline {
		rawLines = rawLines[:len(rawLines)-1]
	}
	starts := map[int]time.Time{}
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
		switch rec.Phase {
		case "starting":
			starts[rec.Attempt] = ts
		case "finished":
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
			if t.Usage.InputTokens != nil {
				v := float64(*t.Usage.InputTokens)
				item.InputTokens = &v
			}
			if t.Usage.OutputTokens != nil {
				v := float64(*t.Usage.OutputTokens)
				item.OutputTokens = &v
			}
			if t.Usage.Cost != nil {
				v := *t.Usage.Cost
				item.Cost = &v
			}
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
