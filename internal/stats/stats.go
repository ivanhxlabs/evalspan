package stats

import (
	"math"
	"slices"
)

type StabilityLabel string

const (
	NeedsTwoTrialsReason                     = "needs at least 2 trials per case"
	NoDecidedTrialsReason                    = "no decided trials"
	NeedTwoCasesReason                       = "needs at least 2 cases with at least 2 decided trials each"
	ZeroVarianceReason                       = "zero variance across all trials"
	UndecidedBaselineReason                  = "baseline has undecided trials"
	MissingSideTrialsReason                  = "missing decided trials on baseline or candidate"
	NoComparedCasesReason                    = "no compared cases"
	DirichletCategoricalLabel                = "bayesian-dirichlet-categorical"
	SingleTrialShowNotice                    = "single-trial limits: passAll, passAny and consistency need at least 2 trials per case"
	SingleTrialCompareNotice                 = "single-trial limits: passAll, passAny, baseline stability and consistency need at least 2 trials per case"
	StabilityStable           StabilityLabel = "stable"
	StabilityFlaky            StabilityLabel = "flaky"
)

type CredibleInterval struct {
	Level  float64 `json:"level"`
	Lower  float64 `json:"lower"`
	Upper  float64 `json:"upper"`
	Method string  `json:"method"`
}

type ReliabilityStats struct {
	Trials          int               `json:"trials"`
	DecidedTrials   int               `json:"decidedTrials"`
	PassedTrials    int               `json:"passedTrials"`
	FailedTrials    int               `json:"failedTrials"`
	UndecidedTrials int               `json:"undecidedTrials"`
	SetAsideTrials  int               `json:"setAsideTrials"`
	K               *int              `json:"k"`
	PassRate        *float64          `json:"passRate"`
	PassRateCI      *CredibleInterval `json:"passRateCI"`
	PassRateReason  *string           `json:"passRateReason"`
	PassAll         *float64          `json:"passAll"`
	PassAllReason   *string           `json:"passAllReason"`
	PassAny         *float64          `json:"passAny"`
	PassAnyReason   *string           `json:"passAnyReason"`
}

type SuiteSummaryStats struct {
	CaseCount        int `json:"caseCount"`
	DecidedCaseCount int `json:"decidedCaseCount"`
	ReliabilityStats
	Consistency       *float64 `json:"consistency"`
	ConsistencyReason *string  `json:"consistencyReason"`
}

type CaseStatistics struct {
	Case     string   `json:"case"`
	CaseName string   `json:"caseName,omitempty"`
	Tags     []string `json:"tags,omitempty"`
	ReliabilityStats
}

type TagStatistics struct {
	Tag              string `json:"tag"`
	CaseCount        int    `json:"caseCount"`
	DecidedCaseCount int    `json:"decidedCaseCount"`
	ReliabilityStats
}

type EvaluationStatistics struct {
	Suite             SuiteSummaryStats `json:"suite"`
	Cases             []CaseStatistics  `json:"cases"`
	Tags              []TagStatistics   `json:"tags"`
	SingleTrialNotice *string           `json:"singleTrialNotice"`
}

type CaseInput struct {
	Case            string
	CaseName        string
	Tags            []string
	Trials          int
	PassedTrials    int
	FailedTrials    int
	UndecidedTrials int
	SetAsideTrials  int
}

func (c CaseInput) DecidedTrials() int {
	return c.PassedTrials + c.FailedTrials
}

func groupByTag[T any](items []T, tagsOf func(T) []string) ([]string, map[string][]T) {
	order := []string{}
	byTag := map[string][]T{}
	for _, item := range items {
		seen := map[string]bool{}
		for _, tag := range tagsOf(item) {
			if seen[tag] {
				continue
			}
			seen[tag] = true
			if _, ok := byTag[tag]; !ok {
				order = append(order, tag)
			}
			byTag[tag] = append(byTag[tag], item)
		}
	}
	slices.Sort(order)
	return order, byTag
}

func ComputeEvaluation(cases []CaseInput) EvaluationStatistics {
	caseStats := make([]CaseStatistics, 0, len(cases))
	hasSingleTrial := false

	for _, c := range cases {
		if c.Trials == 1 || c.DecidedTrials() == 1 {
			hasSingleTrial = true
		}
		caseStats = append(caseStats, CaseStatistics{
			Case:             c.Case,
			CaseName:         c.CaseName,
			Tags:             slices.Clone(c.Tags),
			ReliabilityStats: ComputeCaseReliability(c),
		})
	}

	tagOrder, byTag := groupByTag(cases, func(c CaseInput) []string { return c.Tags })
	tagStats := make([]TagStatistics, 0, len(tagOrder))
	for _, tag := range tagOrder {
		agg := ComputeSuiteSummary(byTag[tag])
		tagStats = append(tagStats, TagStatistics{
			Tag:              tag,
			CaseCount:        agg.CaseCount,
			DecidedCaseCount: agg.DecidedCaseCount,
			ReliabilityStats: agg.ReliabilityStats,
		})
	}

	var notice *string
	if hasSingleTrial {
		notice = strPtr(SingleTrialShowNotice)
	}
	return EvaluationStatistics{
		Suite:             ComputeSuiteSummary(cases),
		Cases:             caseStats,
		Tags:              tagStats,
		SingleTrialNotice: notice,
	}
}

func ComputeCaseReliability(c CaseInput) ReliabilityStats {
	decided := c.DecidedTrials()
	r := ReliabilityStats{
		Trials:          c.Trials,
		DecidedTrials:   decided,
		PassedTrials:    c.PassedTrials,
		FailedTrials:    c.FailedTrials,
		UndecidedTrials: c.UndecidedTrials,
		SetAsideTrials:  c.SetAsideTrials,
	}
	if decided == 0 {
		r.PassRateReason = strPtr(NoDecidedTrialsReason)
		r.PassAllReason = strPtr(NoDecidedTrialsReason)
		r.PassAnyReason = strPtr(NoDecidedTrialsReason)
		return r
	}
	rate := NormalizeZero(float64(c.PassedTrials) / float64(decided))
	r.PassRate = &rate
	r.PassRateCI = BayesianCI95(c.PassedTrials, decided)
	if decided < 2 {
		r.PassAllReason = strPtr(NeedsTwoTrialsReason)
		r.PassAnyReason = strPtr(NeedsTwoTrialsReason)
		return r
	}
	k := decided
	r.K = &k
	pa := NormalizeZero(PassAll(decided, c.PassedTrials, k))
	py := NormalizeZero(PassAny(decided, c.PassedTrials, k))
	r.PassAll = &pa
	r.PassAny = &py
	return r
}

func ComputeSuiteSummary(cases []CaseInput) SuiteSummaryStats {
	out := SuiteSummaryStats{
		CaseCount: len(cases),
	}
	repeated := make([]CaseInput, 0, len(cases))
	minDecided := 0
	for _, c := range cases {
		decided := c.DecidedTrials()
		out.Trials += c.Trials
		out.DecidedTrials += decided
		out.PassedTrials += c.PassedTrials
		out.FailedTrials += c.FailedTrials
		out.UndecidedTrials += c.UndecidedTrials
		out.SetAsideTrials += c.SetAsideTrials
		if decided >= 2 {
			repeated = append(repeated, c)
		}
		if decided > 0 {
			out.DecidedCaseCount++
			if minDecided == 0 || decided < minDecided {
				minDecided = decided
			}
		}
	}

	if out.DecidedTrials == 0 {
		out.PassRateReason = strPtr(NoDecidedTrialsReason)
		out.PassAllReason = strPtr(NoDecidedTrialsReason)
		out.PassAnyReason = strPtr(NoDecidedTrialsReason)
		out.ConsistencyReason = strPtr(NoDecidedTrialsReason)
		return out
	}

	rate := NormalizeZero(float64(out.PassedTrials) / float64(out.DecidedTrials))
	out.PassRate = &rate
	out.PassRateCI = BayesianCI95(out.PassedTrials, out.DecidedTrials)

	out.Consistency, out.ConsistencyReason = ICC11(repeated)
	if minDecided < 2 {
		out.PassAllReason = strPtr(NeedsTwoTrialsReason)
		out.PassAnyReason = strPtr(NeedsTwoTrialsReason)
		return out
	}

	k := minDecided
	out.K = &k
	var sumPassAll, sumPassAny float64
	for _, c := range repeated {
		d := c.DecidedTrials()
		sumPassAll += PassAll(d, c.PassedTrials, k)
		sumPassAny += PassAny(d, c.PassedTrials, k)
	}
	pa := NormalizeZero(sumPassAll / float64(len(repeated)))
	py := NormalizeZero(sumPassAny / float64(len(repeated)))
	out.PassAll = &pa
	out.PassAny = &py
	return out
}

func PassAll(decided, passed, k int) float64 {
	if k <= 0 || decided <= 0 || passed <= 0 {
		return 0
	}
	if passed >= decided {
		return 1
	}
	return clamp01(math.Pow(float64(passed)/float64(decided), float64(k)))
}

func PassAny(decided, passed, k int) float64 {
	if k <= 0 || decided <= 0 || passed <= 0 {
		return 0
	}
	if decided-passed < k {
		return 1
	}
	prod := 1.0
	for i := decided - passed + 1; i <= decided; i++ {
		prod *= 1.0 - float64(k)/float64(i)
	}
	return clamp01(1.0 - prod)
}

func ICC11(repeated []CaseInput) (*float64, *string) {
	if len(repeated) == 0 {
		return nil, strPtr(NeedsTwoTrialsReason)
	}
	if len(repeated) < 2 {
		return nil, strPtr(NeedTwoCasesReason)
	}
	g := float64(len(repeated))
	var totalN, totalC, sumN2 float64
	for _, c := range repeated {
		n := float64(c.DecidedTrials())
		totalN += n
		totalC += float64(c.PassedTrials)
		sumN2 += n * n
	}
	grandMean := totalC / totalN
	var ssb, ssw float64
	for _, c := range repeated {
		n := float64(c.DecidedTrials())
		p := float64(c.PassedTrials)
		diff := p/n - grandMean
		ssb += n * diff * diff
		ssw += p * (n - p) / n
	}
	msb := ssb / (g - 1)
	msw := ssw / (totalN - g)
	k0 := (totalN - sumN2/totalN) / (g - 1)
	denom := msb + (k0-1)*msw
	if denom == 0 {
		return nil, strPtr(ZeroVarianceReason)
	}
	v := NormalizeZero((msb - msw) / denom)
	return &v, nil
}

func BayesianCI95(passed, decided int) *CredibleInterval {
	if decided <= 0 || passed < 0 || passed > decided {
		return nil
	}
	a := float64(passed) + 1.0
	b := float64(decided-passed) + 1.0
	return &CredibleInterval{
		Level:  0.95,
		Lower:  NormalizeZero(betaQuantile(0.025, a, b)),
		Upper:  NormalizeZero(betaQuantile(0.975, a, b)),
		Method: DirichletCategoricalLabel,
	}
}

func betaQuantile(q, a, b float64) float64 {
	if q <= 0 {
		return 0
	}
	if q >= 1 {
		return 1
	}
	if b == 1 {
		return clamp01(math.Exp(math.Log(q) / a))
	}
	if a == 1 {
		return clamp01(1.0 - math.Exp(math.Log(1.0-q)/b))
	}
	lo, hi := 0.0, 1.0
	for range 64 {
		mid := 0.5 * (lo + hi)
		if betaInc(a, b, mid) < q {
			lo = mid
		} else {
			hi = mid
		}
	}
	return clamp01(0.5 * (lo + hi))
}

func betaInc(a, b, x float64) float64 {
	if x <= 0 {
		return 0
	}
	if x >= 1 {
		return 1
	}
	lgAB, _ := math.Lgamma(a + b)
	lgA, _ := math.Lgamma(a)
	lgB, _ := math.Lgamma(b)
	bt := math.Exp(lgAB - lgA - lgB + a*math.Log(x) + b*math.Log(1.0-x))
	if x < (a+1.0)/(a+b+2.0) {
		return clamp01(bt * betaCF(a, b, x) / a)
	}
	return clamp01(1.0 - bt*betaCF(b, a, 1.0-x)/b)
}

func betaCF(a, b, x float64) float64 {
	const (
		maxIter = 200
		eps     = 3e-15
		fpMin   = 1e-300
	)
	qab := a + b
	qap := a + 1.0
	qam := a - 1.0
	c := 1.0
	d := 1.0 - qab*x/qap
	if math.Abs(d) < fpMin {
		d = fpMin
	}
	d = 1.0 / d
	h := d
	for m := 1; m <= maxIter; m++ {
		mf := float64(m)
		m2 := 2.0 * mf
		aa := mf * (b - mf) * x / ((qam + m2) * (a + m2))
		d = 1.0 + aa*d
		if math.Abs(d) < fpMin {
			d = fpMin
		}
		c = 1.0 + aa/c
		if math.Abs(c) < fpMin {
			c = fpMin
		}
		d = 1.0 / d
		h *= d * c

		aa = -(a + mf) * (qab + mf) * x / ((a + m2) * (qap + m2))
		d = 1.0 + aa*d
		if math.Abs(d) < fpMin {
			d = fpMin
		}
		c = 1.0 + aa/c
		if math.Abs(c) < fpMin {
			c = fpMin
		}
		d = 1.0 / d
		del := d * c
		h *= del
		if math.Abs(del-1.0) < eps {
			break
		}
	}
	return h
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func NormalizeZero(v float64) float64 {
	if v == 0 {
		return 0
	}
	return v
}

func strPtr(s string) *string {
	return &s
}

func equalPtr[T comparable](a, b *T) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func equalMetric(a, b *float64) bool {
	if a == nil || b == nil {
		return a == b
	}
	const roundingTolerance = 1e-13
	return math.Abs(*a-*b) <= roundingTolerance
}

func equalInterval(a, b *CredibleInterval) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Level == b.Level && a.Method == b.Method &&
		equalMetric(&a.Lower, &b.Lower) && equalMetric(&a.Upper, &b.Upper)
}

func equalReliability(a, b ReliabilityStats) bool {
	return a.Trials == b.Trials &&
		a.DecidedTrials == b.DecidedTrials &&
		a.PassedTrials == b.PassedTrials &&
		a.FailedTrials == b.FailedTrials &&
		a.UndecidedTrials == b.UndecidedTrials &&
		a.SetAsideTrials == b.SetAsideTrials &&
		equalPtr(a.K, b.K) &&
		equalMetric(a.PassRate, b.PassRate) &&
		equalInterval(a.PassRateCI, b.PassRateCI) &&
		equalPtr(a.PassRateReason, b.PassRateReason) &&
		equalMetric(a.PassAll, b.PassAll) &&
		equalPtr(a.PassAllReason, b.PassAllReason) &&
		equalMetric(a.PassAny, b.PassAny) &&
		equalPtr(a.PassAnyReason, b.PassAnyReason)
}

func equalSuiteSummary(a, b SuiteSummaryStats) bool {
	return a.CaseCount == b.CaseCount &&
		a.DecidedCaseCount == b.DecidedCaseCount &&
		equalReliability(a.ReliabilityStats, b.ReliabilityStats) &&
		equalMetric(a.Consistency, b.Consistency) &&
		equalPtr(a.ConsistencyReason, b.ConsistencyReason)
}

func EqualEvaluation(a, b *EvaluationStatistics) bool {
	if a == nil || b == nil {
		return a == b
	}
	if !equalSuiteSummary(a.Suite, b.Suite) || !equalPtr(a.SingleTrialNotice, b.SingleTrialNotice) {
		return false
	}
	if len(a.Cases) != len(b.Cases) || len(a.Tags) != len(b.Tags) {
		return false
	}
	for i := range a.Cases {
		ca, cb := a.Cases[i], b.Cases[i]
		if ca.Case != cb.Case || ca.CaseName != cb.CaseName || !slices.Equal(ca.Tags, cb.Tags) || !equalReliability(ca.ReliabilityStats, cb.ReliabilityStats) {
			return false
		}
	}
	for i := range a.Tags {
		ta, tb := a.Tags[i], b.Tags[i]
		if ta.Tag != tb.Tag || ta.CaseCount != tb.CaseCount || ta.DecidedCaseCount != tb.DecidedCaseCount || !equalReliability(ta.ReliabilityStats, tb.ReliabilityStats) {
			return false
		}
	}
	return true
}
