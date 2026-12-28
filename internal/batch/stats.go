package batch

import (
	"slices"

	"github.com/ivanhxlabs/evalspan/internal/check"
	"github.com/ivanhxlabs/evalspan/internal/stats"
)

type trialDecision int

const (
	trialUndecided trialDecision = iota
	trialPassed
	trialFailed
	trialSetAside
)

func classifyTrial(t Trial, allowedChecks map[string]bool) trialDecision {
	if t.Status == SetAside {
		return trialSetAside
	}
	seen := 0
	allPassed := true
	for _, f := range t.Findings {
		if allowedChecks != nil && !allowedChecks[f.Check] {
			continue
		}
		seen++
		if f.Outcome == check.Failed {
			return trialFailed
		}
		if f.Outcome != check.Passed {
			allPassed = false
		}
	}
	if seen == 0 || t.Status != Completed || !allPassed {
		return trialUndecided
	}
	return trialPassed
}

func recordTrialDecision(entry *stats.CaseInput, d trialDecision) {
	switch d {
	case trialSetAside:
		entry.SetAsideTrials++
	case trialPassed:
		entry.PassedTrials++
	case trialFailed:
		entry.FailedTrials++
	default:
		entry.UndecidedTrials++
	}
}

func groupTrialsBySuite(trials []Trial, capacity int) map[string][]Trial {
	bySuite := make(map[string][]Trial, capacity)
	for _, t := range trials {
		if suite, ok := trialSuite(t.Case); ok {
			bySuite[suite] = append(bySuite[suite], t)
		}
	}
	return bySuite
}

func caseInputsFromTrials(trials []Trial, caseTags map[string][]string) []stats.CaseInput {
	byCase := map[string]*stats.CaseInput{}
	order := []string{}
	for _, t := range trials {
		entry, ok := byCase[t.Case]
		if !ok {
			tags := t.Tags
			if len(tags) == 0 && caseTags != nil {
				tags = caseTags[t.Case]
			}
			entry = &stats.CaseInput{
				Case:     t.Case,
				CaseName: t.CaseName,
				Tags:     slices.Clone(tags),
			}
			byCase[t.Case] = entry
			order = append(order, t.Case)
		}
		entry.Trials++
		recordTrialDecision(entry, classifyTrial(t, nil))
	}
	out := make([]stats.CaseInput, 0, len(order))
	for _, ref := range order {
		out = append(out, *byCase[ref])
	}
	return out
}

func computeEvaluationStatistics(trials []Trial, caseTags map[string][]string) *stats.EvaluationStatistics {
	st := stats.ComputeEvaluation(caseInputsFromTrials(trials, caseTags))
	return &st
}

func (r *Result) populateStatistics(caseTags map[string][]string) {
	for i := range r.Evaluations {
		e := &r.Evaluations[i]
		e.Statistics = computeEvaluationStatistics(e.Trials, caseTags)
		bySuite := groupTrialsBySuite(e.Trials, len(e.Suites))
		for j := range e.Suites {
			e.Suites[j].Statistics = computeEvaluationStatistics(bySuite[e.Suites[j].Suite], caseTags)
		}
	}
}
