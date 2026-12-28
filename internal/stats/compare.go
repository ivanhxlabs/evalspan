package stats

import "slices"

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
	BaselineStability       *string          `json:"baselineStability"`
	BaselineStabilityReason *string          `json:"baselineStabilityReason"`
}

type SuiteComparisonDelta struct {
	ReliabilityDelta
	PairedPassRateMean       *float64 `json:"pairedPassRateMean"`
	PairedPassRateMeanReason *string  `json:"pairedPassRateMeanReason"`
	Consistency              *float64 `json:"consistency"`
	ConsistencyReason        *string  `json:"consistencyReason"`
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

func BaselineStability(b CaseInput) (*string, *string) {
	if b.PassedTrials > 0 && b.FailedTrials > 0 {
		return StrPtr(StabilityFlaky), nil
	}
	decided := b.DecidedTrials()
	if decided == 0 {
		return nil, StrPtr(NoDecidedTrialsReason)
	}
	if decided < 2 {
		return nil, StrPtr(NeedsTwoTrialsReason)
	}
	if b.UndecidedTrials > 0 {
		return nil, StrPtr(UndecidedBaselineReason)
	}
	return StrPtr(StabilityStable), nil
}

func ComputeCaseComparison(in CompareCaseInput) CaseComparisonStatistics {
	base := ComputeCaseReliability(in.Baseline)
	cand := ComputeCaseReliability(in.Candidate)
	delta := ReliabilityDelta{}

	if base.PassRate != nil && cand.PassRate != nil {
		d := NormalizeZero(*cand.PassRate - *base.PassRate)
		delta.PassRate = &d
	} else {
		delta.PassRateReason = StrPtr(MissingSideTrialsReason)
	}

	baseN := in.Baseline.DecidedTrials()
	candN := in.Candidate.DecidedTrials()
	switch {
	case baseN == 0 || candN == 0:
		delta.PassAllReason = StrPtr(MissingSideTrialsReason)
		delta.PassAnyReason = StrPtr(MissingSideTrialsReason)
	case baseN < 2 || candN < 2:
		delta.PassAllReason = StrPtr(NeedsTwoTrialsReason)
		delta.PassAnyReason = StrPtr(NeedsTwoTrialsReason)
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

func ComputeSuiteComparisonDelta(pairs []CompareCaseInput, base, cand SuiteSummaryStats) SuiteComparisonDelta {
	delta := SuiteComparisonDelta{}
	if len(pairs) == 0 {
		delta.PassRateReason = StrPtr(NoComparedCasesReason)
		delta.PassAllReason = StrPtr(NoComparedCasesReason)
		delta.PassAnyReason = StrPtr(NoComparedCasesReason)
		delta.PairedPassRateMeanReason = StrPtr(NoComparedCasesReason)
		delta.ConsistencyReason = StrPtr(NoComparedCasesReason)
		return delta
	}

	if base.PassRate != nil && cand.PassRate != nil {
		d := NormalizeZero(*cand.PassRate - *base.PassRate)
		delta.PassRate = &d
	} else {
		delta.PassRateReason = StrPtr(MissingSideTrialsReason)
	}

	var sumPaired float64
	pairedCount := 0
	for _, p := range pairs {
		bn := p.Baseline.DecidedTrials()
		cn := p.Candidate.DecidedTrials()
		if bn > 0 && cn > 0 {
			sumPaired += float64(p.Candidate.PassedTrials)/float64(cn) - float64(p.Baseline.PassedTrials)/float64(bn)
			pairedCount++
		}
	}
	if pairedCount > 0 {
		mean := NormalizeZero(sumPaired / float64(pairedCount))
		delta.PairedPassRateMean = &mean
	} else {
		delta.PairedPassRateMeanReason = StrPtr(MissingSideTrialsReason)
	}

	switch {
	case base.DecidedTrials == 0 || cand.DecidedTrials == 0:
		delta.PassAllReason = StrPtr(MissingSideTrialsReason)
		delta.PassAnyReason = StrPtr(MissingSideTrialsReason)
	case base.K == nil || cand.K == nil:
		delta.PassAllReason = StrPtr(NeedsTwoTrialsReason)
		delta.PassAnyReason = StrPtr(NeedsTwoTrialsReason)
	default:
		k := min(*base.K, *cand.K)
		delta.K = &k
		baseAll, baseAny := meanReliabilityAtK(pairs, true, k)
		candAll, candAny := meanReliabilityAtK(pairs, false, k)
		dAll := NormalizeZero(candAll - baseAll)
		dAny := NormalizeZero(candAny - baseAny)
		delta.PassAll = &dAll
		delta.PassAny = &dAny
	}

	if base.Consistency != nil && cand.Consistency != nil {
		dc := NormalizeZero(*cand.Consistency - *base.Consistency)
		delta.Consistency = &dc
	} else {
		delta.ConsistencyReason = consistencyDeltaReason(base.ConsistencyReason, cand.ConsistencyReason)
	}

	return delta
}

func meanReliabilityAtK(pairs []CompareCaseInput, useBase bool, k int) (meanAll, meanAny float64) {
	count := 0
	for _, p := range pairs {
		side := p.Candidate
		if useBase {
			side = p.Baseline
		}
		n := side.DecidedTrials()
		if n == 0 {
			continue
		}
		meanAll += PassAll(n, side.PassedTrials, k)
		meanAny += PassAny(n, side.PassedTrials, k)
		count++
	}
	if count == 0 {
		return 0, 0
	}
	return meanAll / float64(count), meanAny / float64(count)
}

func consistencyDeltaReason(baseReason, candReason *string) *string {
	if (baseReason != nil && *baseReason == NeedsTwoTrialsReason) || (candReason != nil && *candReason == NeedsTwoTrialsReason) {
		return StrPtr(NeedsTwoTrialsReason)
	}
	if baseReason != nil && *baseReason != "" {
		return StrPtr(*baseReason)
	}
	if candReason != nil && *candReason != "" {
		return StrPtr(*candReason)
	}
	return StrPtr(MissingSideTrialsReason)
}

func ComputeTagComparisons(pairs []CompareCaseInput) []TagComparisonStatistics {
	tagOrder := []string{}
	byTag := map[string][]CompareCaseInput{}
	for _, p := range pairs {
		seen := map[string]bool{}
		for _, tag := range p.Tags {
			if seen[tag] {
				continue
			}
			seen[tag] = true
			if _, ok := byTag[tag]; !ok {
				tagOrder = append(tagOrder, tag)
			}
			byTag[tag] = append(byTag[tag], p)
		}
	}
	slices.Sort(tagOrder)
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
			Delta:     ComputeSuiteComparisonDelta(group, baseSuite, candSuite),
		})
	}
	return out
}

func CompareSingleTrialNotice(pairs []CompareCaseInput) *string {
	for _, p := range pairs {
		if (p.Baseline.Trials > 0 && p.Baseline.DecidedTrials() < 2) || (p.Candidate.Trials > 0 && p.Candidate.DecidedTrials() < 2) {
			return StrPtr(SingleTrialCompareNotice)
		}
	}
	return nil
}

type UsageSample struct {
	InputTokens     *float64
	OutputTokens    *float64
	WallTimeSeconds *float64
	Cost            *float64
	Estimated       *bool
	CostUnknown     *string
}

func ComputeUsageComparison(baseSamples, candSamples []UsageSample) UsageComparison {
	return UsageComparison{
		InputTokens:     compareUsageScalar(baseSamples, candSamples, func(u UsageSample) *float64 { return u.InputTokens }, "input tokens were not reported on all compared trials", false),
		OutputTokens:    compareUsageScalar(baseSamples, candSamples, func(u UsageSample) *float64 { return u.OutputTokens }, "output tokens were not reported on all compared trials", false),
		WallTimeSeconds: compareUsageScalar(baseSamples, candSamples, func(u UsageSample) *float64 { return u.WallTimeSeconds }, "wall time was not recorded for all compared trials", false),
		Cost:            compareUsageScalar(baseSamples, candSamples, func(u UsageSample) *float64 { return u.Cost }, "cost was not reported on all compared trials", true),
	}
}

func compareUsageScalar(baseSamples, candSamples []UsageSample, pick func(UsageSample) *float64, fallbackMissing string, trackEstimated bool) UsageMetricDelta {
	out := UsageMetricDelta{
		BaselineTrials:  len(baseSamples),
		CandidateTrials: len(candSamples),
	}
	if len(baseSamples) == 0 || len(candSamples) == 0 {
		out.UnknownReason = StrPtr(NoComparedCasesReason)
		return out
	}

	sumSide := func(samples []UsageSample) (mean, total *float64, est *bool, missingReason string) {
		var sum float64
		allKnown := true
		anyTrue := false
		anyNil := false
		for _, s := range samples {
			v := pick(s)
			if v == nil || *v < 0 {
				allKnown = false
				if missingReason == "" && trackEstimated && s.CostUnknown != nil && *s.CostUnknown != "" {
					missingReason = *s.CostUnknown
				}
				continue
			}
			sum += *v
			if trackEstimated {
				switch {
				case s.Estimated == nil:
					anyNil = true
				case *s.Estimated:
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
		m := NormalizeZero(sum / float64(len(samples)))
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

	bMean, bTotal, bEst, bMiss := sumSide(baseSamples)
	cMean, cTotal, cEst, cMiss := sumSide(candSamples)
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
		dt := NormalizeZero(*cTotal - *bTotal)
		out.Delta = &dm
		out.TotalDelta = &dt
		return out
	}
	if bMiss != "" {
		out.UnknownReason = StrPtr(bMiss)
	} else if cMiss != "" {
		out.UnknownReason = StrPtr(cMiss)
	} else {
		out.UnknownReason = StrPtr(fallbackMissing)
	}
	return out
}
