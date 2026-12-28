package stats

import "math"

type ReliabilityDelta struct {
	K              *int     `json:"k"`
	PassRate       *float64 `json:"passRate"`
	PassRateReason *string  `json:"passRateReason"`
	PassAll        *float64 `json:"passAll"`
	PassAllReason  *string  `json:"passAllReason"`
	PassAny        *float64 `json:"passAny"`
	PassAnyReason  *string  `json:"passAnyReason"`
}

type CaseComparisonStatistics struct {
	Baseline                ReliabilityStats `json:"baseline"`
	Candidate               ReliabilityStats `json:"candidate"`
	Delta                   ReliabilityDelta `json:"delta"`
	BaselineStability       *StabilityLabel  `json:"baselineStability"`
	BaselineStabilityReason *string          `json:"baselineStabilityReason"`
}

type SuiteComparisonDelta struct {
	ReliabilityDelta
	Consistency       *float64 `json:"consistency"`
	ConsistencyReason *string  `json:"consistencyReason"`
}

type TagComparisonStatistics struct {
	Tag       string               `json:"tag"`
	CaseCount int                  `json:"caseCount"`
	Baseline  SuiteSummaryStats    `json:"baseline"`
	Candidate SuiteSummaryStats    `json:"candidate"`
	Delta     SuiteComparisonDelta `json:"delta"`
}

type UsageMetricDelta struct {
	Baseline        *float64 `json:"baseline"`
	Candidate       *float64 `json:"candidate"`
	Delta           *float64 `json:"delta"`
	BaselineTotal   *float64 `json:"baselineTotal"`
	CandidateTotal  *float64 `json:"candidateTotal"`
	TotalDelta      *float64 `json:"totalDelta"`
	BaselineTrials  int      `json:"baselineTrials"`
	CandidateTrials int      `json:"candidateTrials"`
	Estimated       *bool    `json:"estimated"`
	UnknownReason   *string  `json:"unknownReason"`
}

type UsageComparison struct {
	InputTokens     UsageMetricDelta `json:"inputTokens"`
	OutputTokens    UsageMetricDelta `json:"outputTokens"`
	WallTimeSeconds UsageMetricDelta `json:"wallTimeSeconds"`
	Cost            UsageMetricDelta `json:"cost"`
}

type CompareCaseInput struct {
	Case      string
	Tags      []string
	Baseline  CaseInput
	Candidate CaseInput
}

func stabilityPtr(s StabilityLabel) *StabilityLabel {
	return &s
}

func BaselineStability(b CaseInput) (*StabilityLabel, *string) {
	if b.PassedTrials > 0 && b.FailedTrials > 0 {
		return stabilityPtr(StabilityFlaky), nil
	}
	decided := b.DecidedTrials()
	if decided == 0 {
		return nil, strPtr(NoDecidedTrialsReason)
	}
	if decided < 2 {
		return nil, strPtr(NeedsTwoTrialsReason)
	}
	if b.UndecidedTrials > 0 {
		return nil, strPtr(UndecidedBaselineReason)
	}
	return stabilityPtr(StabilityStable), nil
}

func ComputeCaseComparison(in CompareCaseInput) CaseComparisonStatistics {
	base := ComputeCaseReliability(in.Baseline)
	cand := ComputeCaseReliability(in.Candidate)
	delta := ReliabilityDelta{}

	if base.PassRate != nil && cand.PassRate != nil {
		d := NormalizeZero(*cand.PassRate - *base.PassRate)
		delta.PassRate = &d
	} else {
		delta.PassRateReason = strPtr(MissingSideTrialsReason)
	}

	baseN := in.Baseline.DecidedTrials()
	candN := in.Candidate.DecidedTrials()
	switch {
	case baseN == 0 || candN == 0:
		delta.PassAllReason = strPtr(MissingSideTrialsReason)
		delta.PassAnyReason = strPtr(MissingSideTrialsReason)
	case baseN < 2 || candN < 2:
		delta.PassAllReason = strPtr(NeedsTwoTrialsReason)
		delta.PassAnyReason = strPtr(NeedsTwoTrialsReason)
	default:
		k := min(baseN, candN)
		delta.K = &k
		dAll := NormalizeZero(PassAll(candN, in.Candidate.PassedTrials, k) - PassAll(baseN, in.Baseline.PassedTrials, k))
		dAny := NormalizeZero(PassAny(candN, in.Candidate.PassedTrials, k) - PassAny(baseN, in.Baseline.PassedTrials, k))
		delta.PassAll = &dAll
		delta.PassAny = &dAny
	}

	stab, stabReason := BaselineStability(in.Baseline)
	return CaseComparisonStatistics{
		Baseline:                base,
		Candidate:               cand,
		Delta:                   delta,
		BaselineStability:       stab,
		BaselineStabilityReason: stabReason,
	}
}

func ComputeSuiteComparisonDelta(pairs []CompareCaseInput) SuiteComparisonDelta {
	delta := SuiteComparisonDelta{}
	if len(pairs) == 0 {
		delta.PassRateReason = strPtr(NoComparedCasesReason)
		delta.PassAllReason = strPtr(NoComparedCasesReason)
		delta.PassAnyReason = strPtr(NoComparedCasesReason)
		delta.ConsistencyReason = strPtr(NoComparedCasesReason)
		return delta
	}

	jointPairs := make([]CompareCaseInput, 0, len(pairs))
	jointBase := make([]CaseInput, 0, len(pairs))
	jointCand := make([]CaseInput, 0, len(pairs))
	var sumPairedRate float64
	minJointN := 0
	for _, p := range pairs {
		bn := p.Baseline.DecidedTrials()
		cn := p.Candidate.DecidedTrials()
		if bn == 0 || cn == 0 {
			continue
		}
		jointPairs = append(jointPairs, p)
		jointBase = append(jointBase, p.Baseline)
		jointCand = append(jointCand, p.Candidate)
		sumPairedRate += float64(p.Candidate.PassedTrials)/float64(cn) - float64(p.Baseline.PassedTrials)/float64(bn)
		pairMin := min(bn, cn)
		if minJointN == 0 || pairMin < minJointN {
			minJointN = pairMin
		}
	}

	if len(jointPairs) == 0 {
		delta.PassRateReason = strPtr(MissingSideTrialsReason)
		delta.PassAllReason = strPtr(MissingSideTrialsReason)
		delta.PassAnyReason = strPtr(MissingSideTrialsReason)
		delta.ConsistencyReason = strPtr(MissingSideTrialsReason)
		return delta
	}

	dRate := NormalizeZero(sumPairedRate / float64(len(jointPairs)))
	delta.PassRate = &dRate
	if minJointN < 2 {
		delta.PassAllReason = strPtr(NeedsTwoTrialsReason)
		delta.PassAnyReason = strPtr(NeedsTwoTrialsReason)
	} else {
		k := minJointN
		delta.K = &k
		var sumAll, sumAny float64
		for _, p := range jointPairs {
			bn := p.Baseline.DecidedTrials()
			cn := p.Candidate.DecidedTrials()
			sumAll += PassAll(cn, p.Candidate.PassedTrials, k) - PassAll(bn, p.Baseline.PassedTrials, k)
			sumAny += PassAny(cn, p.Candidate.PassedTrials, k) - PassAny(bn, p.Baseline.PassedTrials, k)
		}
		dAll := NormalizeZero(sumAll / float64(len(jointPairs)))
		dAny := NormalizeZero(sumAny / float64(len(jointPairs)))
		delta.PassAll = &dAll
		delta.PassAny = &dAny
	}

	baseICC, baseICCReason := ICC11(jointBase)
	candICC, candICCReason := ICC11(jointCand)
	if baseICC != nil && candICC != nil {
		dc := NormalizeZero(*candICC - *baseICC)
		delta.Consistency = &dc
	} else {
		delta.ConsistencyReason = consistencyDeltaReason(baseICCReason, candICCReason)
	}

	return delta
}

func consistencyDeltaReason(baseReason, candReason *string) *string {
	if (baseReason != nil && *baseReason == NeedsTwoTrialsReason) || (candReason != nil && *candReason == NeedsTwoTrialsReason) {
		return strPtr(NeedsTwoTrialsReason)
	}
	if baseReason != nil && *baseReason != "" {
		return strPtr(*baseReason)
	}
	if candReason != nil && *candReason != "" {
		return strPtr(*candReason)
	}
	return strPtr(MissingSideTrialsReason)
}

func ComputeTagComparisons(pairs []CompareCaseInput) []TagComparisonStatistics {
	tagOrder, byTag := groupByTag(pairs, func(p CompareCaseInput) []string { return p.Tags })
	out := make([]TagComparisonStatistics, 0, len(tagOrder))
	for _, tag := range tagOrder {
		group := byTag[tag]
		baseInputs := make([]CaseInput, 0, len(group))
		candInputs := make([]CaseInput, 0, len(group))
		for _, p := range group {
			baseInputs = append(baseInputs, p.Baseline)
			candInputs = append(candInputs, p.Candidate)
		}
		baseSuite := ComputeSuiteSummary(baseInputs)
		candSuite := ComputeSuiteSummary(candInputs)
		out = append(out, TagComparisonStatistics{
			Tag:       tag,
			CaseCount: len(group),
			Baseline:  baseSuite,
			Candidate: candSuite,
			Delta:     ComputeSuiteComparisonDelta(group),
		})
	}
	return out
}

func CompareSingleTrialNotice(pairs []CompareCaseInput) *string {
	for _, p := range pairs {
		if p.Baseline.Trials == 1 || p.Baseline.DecidedTrials() == 1 || p.Candidate.Trials == 1 || p.Candidate.DecidedTrials() == 1 {
			return strPtr(SingleTrialCompareNotice)
		}
	}
	return nil
}

const usageOverflowReason = "usage totaled outside representable range"

type TrialUsage struct {
	InputTokens     *float64
	OutputTokens    *float64
	WallTimeSeconds *float64
	Cost            *float64
	Estimated       *bool
	CostUnknown     *string
	Incomplete      bool
}

func ComputeUsageComparison(baseTrials, candTrials []TrialUsage) UsageComparison {
	return UsageComparison{
		InputTokens:     compareUsageScalar(baseTrials, candTrials, func(u TrialUsage) *float64 { return u.InputTokens }, "input tokens were not reported on all compared trials", "the reported usage may be incomplete", false),
		OutputTokens:    compareUsageScalar(baseTrials, candTrials, func(u TrialUsage) *float64 { return u.OutputTokens }, "output tokens were not reported on all compared trials", "the reported usage may be incomplete", false),
		WallTimeSeconds: compareUsageScalar(baseTrials, candTrials, func(u TrialUsage) *float64 { return u.WallTimeSeconds }, "wall time was not recorded for all compared trials", "wall time may be incomplete because not all compared trials completed", false),
		Cost:            compareUsageScalar(baseTrials, candTrials, func(u TrialUsage) *float64 { return u.Cost }, "cost was not reported on all compared trials", "the reported usage may be incomplete", true),
	}
}

func compareUsageScalar(baseTrials, candTrials []TrialUsage, pick func(TrialUsage) *float64, fallbackMissing, incompleteReason string, trackEstimated bool) UsageMetricDelta {
	out := UsageMetricDelta{
		BaselineTrials:  len(baseTrials),
		CandidateTrials: len(candTrials),
	}
	if len(baseTrials) == 0 || len(candTrials) == 0 {
		out.UnknownReason = strPtr(NoComparedCasesReason)
		return out
	}

	sumSide := func(trials []TrialUsage) (mean, total *float64, est *bool, missingReason string) {
		var sum float64
		allKnown := true
		anyTrue := false
		anyNil := false
		for _, tr := range trials {
			if tr.Incomplete {
				allKnown = false
				if missingReason == "" {
					missingReason = incompleteReason
				}
				continue
			}
			v := pick(tr)
			if v == nil || *v < 0 {
				allKnown = false
				if missingReason == "" && trackEstimated && tr.CostUnknown != nil && *tr.CostUnknown != "" {
					missingReason = *tr.CostUnknown
				}
				continue
			}
			if math.IsNaN(*v) || math.IsInf(*v, 0) {
				allKnown = false
				if missingReason == "" {
					missingReason = usageOverflowReason
				}
				continue
			}
			sum += *v
			if math.IsNaN(sum) || math.IsInf(sum, 0) {
				allKnown = false
				if missingReason == "" {
					missingReason = usageOverflowReason
				}
				continue
			}
			if trackEstimated {
				switch {
				case tr.Estimated == nil:
					anyNil = true
				case *tr.Estimated:
					anyTrue = true
				}
			}
		}
		if !allKnown {
			if missingReason == "" {
				missingReason = fallbackMissing
			}
			return nil, nil, nil, missingReason
		}
		t := NormalizeZero(sum)
		m := NormalizeZero(sum / float64(len(trials)))
		if math.IsNaN(m) || math.IsInf(m, 0) {
			return nil, nil, nil, usageOverflowReason
		}
		if trackEstimated {
			if anyTrue {
				v := true
				est = &v
			} else if !anyNil {
				v := false
				est = &v
			}
		}
		return &m, &t, est, ""
	}

	bMean, bTotal, bEst, bMiss := sumSide(baseTrials)
	cMean, cTotal, cEst, cMiss := sumSide(candTrials)
	out.Baseline = bMean
	out.BaselineTotal = bTotal
	out.Candidate = cMean
	out.CandidateTotal = cTotal

	if trackEstimated && bMean != nil && cMean != nil {
		if (bEst != nil && *bEst) || (cEst != nil && *cEst) {
			v := true
			out.Estimated = &v
		} else if bEst != nil && cEst != nil {
			v := false
			out.Estimated = &v
		}
	}

	if bMean != nil && cMean != nil {
		dm := NormalizeZero(*cMean - *bMean)
		out.Delta = &dm
		if len(baseTrials) == len(candTrials) {
			dt := NormalizeZero(*cTotal - *bTotal)
			out.TotalDelta = &dt
		}
		return out
	}
	if bMiss != "" {
		out.UnknownReason = strPtr(bMiss)
	} else if cMiss != "" {
		out.UnknownReason = strPtr(cMiss)
	} else {
		out.UnknownReason = strPtr(fallbackMissing)
	}
	return out
}
