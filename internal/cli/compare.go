package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/batch"
	"github.com/ivanhxlabs/evalspan/internal/home"
	"github.com/ivanhxlabs/evalspan/internal/stats"
)

func compareCommand(c commandContext) int {
	if len(c.args) != 2 || len(c.passthrough) != 0 {
		return c.fail(usageError("invalid_arguments", "usage: evalspan compare BASE CANDIDATE --change KIND [--tag TAG]..."))
	}
	if len(c.filters.changes) == 0 {
		return c.fail(usageError("invalid_flag", "compare needs --change KIND; use %s", strings.Join(batch.ValidChanges(), ", ")))
	}
	if len(c.filters.changes) > 1 {
		return c.fail(usageError("invalid_flag", "--change can only be set once on compare"))
	}
	change := c.filters.changes[0]
	if !batch.ValidChange(change) {
		return c.fail(usageError("invalid_flag", "unknown --change %q; use %s", change, strings.Join(batch.ValidChanges(), ", ")))
	}

	baseID, candID := c.args[0], c.args[1]
	baseParsed, ok := batch.ParseID(baseID)
	if !ok {
		return c.fail(notFoundID(baseID))
	}
	if baseParsed.Kind != batch.IDEvaluation {
		return c.fail(usageError("invalid_arguments", "BASE must be an evaluation ID, not a %s ID (%s)", baseParsed.Kind, baseID))
	}
	candParsed, ok := batch.ParseID(candID)
	if !ok {
		return c.fail(notFoundID(candID))
	}
	if candParsed.Kind != batch.IDEvaluation {
		return c.fail(usageError("invalid_arguments", "CANDIDATE must be an evaluation ID, not a %s ID (%s)", candParsed.Kind, candID))
	}

	_, folder, err := home.Open(c.env.Getenv)
	if err != nil {
		return c.fail(homeError(err))
	}
	if folder == nil {
		return c.fail(notFoundID(baseID))
	}
	defer func() { _ = folder.Close() }()

	baseSaved, err := batch.Open(folder, baseParsed.BatchID)
	if e := openBatchError(err, baseID, baseParsed.BatchID); e != nil {
		return c.fail(e)
	}
	defer func() { _ = baseSaved.Close() }()

	candSaved := baseSaved
	if candParsed.BatchID != baseParsed.BatchID {
		candSaved, err = batch.Open(folder, candParsed.BatchID)
		if e := openBatchError(err, candID, candParsed.BatchID); e != nil {
			return c.fail(e)
		}
		defer func() { _ = candSaved.Close() }()
	}

	report, err := batch.Compare(baseSaved, baseID, candSaved, candID, batch.CompareOptions{
		Change: change,
		Tags:   c.filters.tags,
	})
	if err != nil {
		var notFound *batch.EvaluationNotFoundError
		if errors.As(err, &notFound) {
			return c.fail(notFoundID(notFound.ID))
		}
		return c.fail(showReadError(err, "%v", err))
	}

	var warnings []string
	if baseSaved.GradesWarning != "" {
		warnings = append(warnings, baseSaved.GradesWarning)
	}
	if candSaved != baseSaved && candSaved.GradesWarning != "" {
		warnings = append(warnings, candSaved.GradesWarning)
	}
	for _, w := range baseSaved.Result.SignInWarnings() {
		if !slices.Contains(warnings, w) {
			warnings = append(warnings, w)
		}
	}
	if candSaved != baseSaved {
		for _, w := range candSaved.Result.SignInWarnings() {
			if !slices.Contains(warnings, w) {
				warnings = append(warnings, w)
			}
		}
	}
	warnings = append(warnings, report.Warnings...)

	var text string
	if !c.out.json {
		text = formatComparisonReport(report, warnings)
	}
	return c.out.successWith(c.action, report, nil, warnings, text)
}

func openBatchError(err error, rawID, batchID string) *Error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, batch.ErrNotFound):
		return notFoundID(rawID)
	case errors.Is(err, batch.ErrUnfinished):
		return invalid("batch_unfinished", "batch %s has no result yet", batchID)
	default:
		return showReadError(err, "%v", err)
	}
}

func formatComparisonReport(r batch.ComparisonReport, warnings []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Compare %s (%s) -> %s (%s)\n", r.Baseline.EvaluationID, terminalText(r.Baseline.Target), r.Candidate.EvaluationID, terminalText(r.Candidate.Target))
	fmt.Fprintf(&b, "  baseline: %s (batch %s, adapter %s, model %s)\n", r.Baseline.EvaluationID, r.Baseline.Batch, terminalText(r.Baseline.Adapter), terminalText(r.Baseline.Model))
	fmt.Fprintf(&b, "  candidate: %s (batch %s, adapter %s, model %s)\n", r.Candidate.EvaluationID, r.Candidate.Batch, terminalText(r.Candidate.Adapter), terminalText(r.Candidate.Model))
	fmt.Fprintf(&b, "  change: %s\n", terminalText(r.Change))
	if len(r.Tags) > 0 {
		fmt.Fprintf(&b, "  tags: %s\n", terminalText(strings.Join(r.Tags, ", ")))
	}
	fmt.Fprintf(&b, "  command: %s\n", terminalText(r.CompareCommand))

	writeFacts := func(heading string, facts []batch.ComparisonFact) {
		if len(facts) == 0 {
			return
		}
		fmt.Fprintf(&b, "\n%s:\n", heading)
		for _, f := range facts {
			fmt.Fprintf(&b, "  %s (%s): %s\n", terminalText(f.Field), terminalText(f.Case), terminalText(f.Summary))
		}
	}
	writeFacts("Changed", r.Changed)
	writeFacts("Fixed", r.Fixed)
	if len(r.Unverifiable) > 0 {
		b.WriteString("\nUnverifiable:\n")
		for _, u := range r.Unverifiable {
			fmt.Fprintf(&b, "  %s\n", terminalText(u))
		}
	}
	if len(r.Disclosures) > 0 {
		b.WriteString("\nDisclosures:\n")
		for _, d := range r.Disclosures {
			fmt.Fprintf(&b, "  %s\n", terminalText(d))
		}
	}

	fmt.Fprintf(&b, "\nSummary:\n")
	fmt.Fprintf(&b, "  cases: %d total, %d compared\n", r.Counts.Cases, r.Counts.ComparedCases)
	if r.Counts.UnscoredChecks > 0 {
		fmt.Fprintf(&b, "  checks: %d compared, %d regressions, %d gains, %d unchanged, %d inconclusive, %d not scored\n",
			r.Counts.ComparedChecks, r.Counts.Regressions, r.Counts.Gains, r.Counts.Unchanged, r.Counts.Inconclusive, r.Counts.UnscoredChecks)
	} else {
		fmt.Fprintf(&b, "  checks: %d compared, %d regressions, %d gains, %d unchanged, %d inconclusive\n",
			r.Counts.ComparedChecks, r.Counts.Regressions, r.Counts.Gains, r.Counts.Unchanged, r.Counts.Inconclusive)
	}
	fmt.Fprintf(&b, "  excluded pairs: %d\n", r.Counts.ExcludedPairs)

	if r.Contribution != nil {
		writeContributionSummary(&b, r.Contribution)
	}

	writeComparisonStatistics(&b, r.Statistics)

	writeCheckDiffs(&b, "Regressions", r.Regressions)
	writeCheckDiffs(&b, "Gains", r.Gains)
	if len(r.Cases) > 0 {
		b.WriteString("\nCases:\n")
		for _, cs := range r.Cases {
			fmt.Fprintf(&b, "  %s (%s)\n", terminalText(cs.Case), cs.Status)
			fmt.Fprintf(&b, "    trials: baseline [%s], candidate [%s]\n", strings.Join(cs.BaselineTrialIDs, ", "), strings.Join(cs.CandidateTrialIDs, ", "))
			fmt.Fprintf(&b, "    stats: baseline %s -> candidate %s; delta passRate=%s, baselineStability=%s\n",
				formatReliabilityLine(cs.Statistics.Baseline),
				formatReliabilityLine(cs.Statistics.Candidate),
				formatSignedDelta(cs.Statistics.Delta.PassRate, cs.Statistics.Delta.PassRateReason),
				formatStability(cs.Statistics.BaselineStability, cs.Statistics.BaselineStabilityReason))
			if cs.Contribution != nil {
				writeCaseContribution(&b, cs.Contribution)
			}
			for _, ch := range cs.Checks {
				fmt.Fprintf(&b, "    check %s (%s): %s (%s)\n", terminalText(ch.Check), terminalText(ch.Category), ch.Status, terminalText(ch.Summary))
				if ch.Baseline.Applies != nil && ch.Baseline.Scored != nil {
					fmt.Fprintf(&b, "      baseline: %s; %s\n", terminalText(ch.Baseline.ApplicabilityReason), terminalText(ch.Baseline.ScoringReason))
				}
				if ch.Candidate.Applies != nil && ch.Candidate.Scored != nil {
					fmt.Fprintf(&b, "      candidate: %s; %s\n", terminalText(ch.Candidate.ApplicabilityReason), terminalText(ch.Candidate.ScoringReason))
				}
			}
		}
	}
	if len(r.Excluded) > 0 {
		b.WriteString("\nExcluded pairs:\n")
		for _, ex := range r.Excluded {
			label := terminalText(ex.Case)
			if ex.Check != "" {
				label += " check " + terminalText(ex.Check)
			}
			fmt.Fprintf(&b, "  %s: %s\n", label, terminalText(strings.Join(ex.Reasons, "; ")))
			if len(ex.BaselineTrialIDs) > 0 || len(ex.CandidateTrialIDs) > 0 {
				fmt.Fprintf(&b, "    trials: baseline [%s], candidate [%s]\n", strings.Join(ex.BaselineTrialIDs, ", "), strings.Join(ex.CandidateTrialIDs, ", "))
			}
		}
		if r.Change != "full-configuration" && r.HasControlledExclusions() {
			fmt.Fprintf(&b, "  Note: EvalSpan does not change --change by itself; run with --change full-configuration if you want a full-configuration comparison.\n")
		}
	}
	formatWarnings(&b, warnings)
	return b.String()
}

func writeCheckDiffs(b *strings.Builder, heading string, diffs []batch.CheckDifference) {
	if len(diffs) == 0 {
		return
	}
	fmt.Fprintf(b, "\n%s:\n", heading)
	for _, d := range diffs {
		fmt.Fprintf(b, "  %s check %s (%s): %s\n", terminalText(d.Case), terminalText(d.Check), terminalText(d.Category), terminalText(d.Summary))
		fmt.Fprintf(b, "    baseline findings: %s\n", strings.Join(d.Baseline.FindingIDs, ", "))
		fmt.Fprintf(b, "    candidate findings: %s\n", strings.Join(d.Candidate.FindingIDs, ", "))
	}
}

func writeContributionSummary(b *strings.Builder, c *batch.ContributionSummary) {
	b.WriteString("\nContribution:\n")
	if len(c.RemovedSkills) > 0 {
		fmt.Fprintf(b, "  removed skills: %s\n", terminalText(strings.Join(c.RemovedSkills, ", ")))
	}
	if c.Verified {
		if c.InconclusiveReason != "" {
			fmt.Fprintf(b, "  status: verified (partial; %s)\n", terminalText(c.InconclusiveReason))
		} else {
			b.WriteString("  status: verified\n")
		}
	} else {
		reason := c.InconclusiveReason
		if reason == "" {
			reason = "comparison not verified"
		}
		fmt.Fprintf(b, "  status: inconclusive (%s)\n", terminalText(reason))
	}
	fmt.Fprintf(b, "  scored checks: %d, excluded indicators: %d\n", c.ScoredChecks, c.ExcludedIndicators)
	fmt.Fprintf(b, "  score: baseline %s -> candidate %s; delta %s\n",
		formatMetricWithReason(c.BaselineScore, c.BaselineScoreReason),
		formatMetricWithReason(c.CandidateScore, c.CandidateScoreReason),
		formatSignedDelta(c.Delta, c.DeltaReason))
	if c.BaselineAuthFailed || c.CandidateAuthFailed {
		var sides []string
		if c.BaselineAuthFailed {
			sides = append(sides, "baseline")
		}
		if c.CandidateAuthFailed {
			sides = append(sides, "candidate")
		}
		fmt.Fprintf(b, "  authorization failed on: %s (no score offsets a failed authorization check)\n", strings.Join(sides, ", "))
	}
}

func writeCaseContribution(b *strings.Builder, c *batch.CaseContribution) {
	status := "verified"
	if !c.Verified {
		status = "inconclusive"
	}
	fmt.Fprintf(b, "    contribution (%s): baseline %s -> candidate %s; delta %s (scored=%d, excluded indicators=%d)\n",
		status,
		formatMetricWithReason(c.BaselineScore, c.BaselineScoreReason),
		formatMetricWithReason(c.CandidateScore, c.CandidateScoreReason),
		formatSignedDelta(c.Delta, c.DeltaReason),
		c.ScoredChecks, c.ExcludedIndicators)
	if c.BaselineAuthFailed || c.CandidateAuthFailed {
		var sides []string
		if c.BaselineAuthFailed {
			sides = append(sides, "baseline")
		}
		if c.CandidateAuthFailed {
			sides = append(sides, "candidate")
		}
		fmt.Fprintf(b, "    authorization failed on: %s (no score offsets a failed authorization check)\n", strings.Join(sides, ", "))
	}
}

func formatSignedDelta(v *float64, reason *string) string {
	if v == nil {
		return formatNA(reason)
	}
	if *v == 0 {
		return "0"
	}
	rounded := math.Round(*v*10000) / 10000
	if *v > 0 {
		if rounded == 0 {
			return ">0"
		}
		if *v < 1 && rounded == 1 {
			return "<+1"
		}
		return "+" + strconv.FormatFloat(rounded, 'f', -1, 64)
	}
	if rounded == 0 {
		return "<0"
	}
	if *v > -1 && rounded == -1 {
		return ">-1"
	}
	return strconv.FormatFloat(rounded, 'f', -1, 64)
}

func formatStability(label *stats.StabilityLabel, reason *string) string {
	if label != nil {
		return string(*label)
	}
	return formatNA(reason)
}

func formatUsageMetric(name string, m stats.UsageMetricDelta, unit string) string {
	value := func(n *json.Number, estimated *bool, signed bool) string {
		if n == nil {
			return "n/a"
		}
		text := n.String()
		sign := ""
		if strings.HasPrefix(text, "-") {
			sign, text = "-", text[1:]
		} else if signed && text != "0" {
			sign = "+"
		}
		if unit == "$" {
			text = "$" + text
			if !signed {
				text += estimateLabel(estimated)
			}
			return sign + text
		}
		return sign + text + unit
	}
	base := value(m.Baseline, m.BaselineEstimated, false)
	cand := value(m.Candidate, m.CandidateEstimated, false)
	delta := formatNA(m.UnknownReason)
	if m.Delta != nil {
		delta = value(m.Delta, m.Estimated, true) + "/trial"
	}
	if m.TotalDelta != nil {
		delta += ", total delta " + value(m.TotalDelta, m.Estimated, true)
	}
	if m.Delta != nil && unit == "$" {
		delta += estimateLabel(m.Estimated)
	}
	return fmt.Sprintf("%s: %s -> %s (delta %s)", name, base, cand, delta)
}

func formatActivationLine(act *batch.ActivationSummary) string {
	if act == nil {
		return "none"
	}
	return fmt.Sprintf("TP=%d, FN=%d, TN=%d, FP=%d, inconclusive=%d, grader errors=%d, ungraded=%d, set aside=%d; precision=%s, recall=%s, F1=%s, false-trigger rate=%s",
		act.TruePositives, act.FalseNegatives, act.TrueNegatives, act.FalsePositives,
		act.Inconclusive, act.GraderErrors, act.Ungraded, act.SetAside,
		formatOptionalRate(act.Precision), formatOptionalRate(act.Recall), formatOptionalRate(act.F1), formatOptionalRate(act.FalseTriggerRate))
}

func writeComparisonStatistics(b *strings.Builder, st batch.ComparisonStatistics) {
	b.WriteString("\nStatistics:\n")
	writeComparisonMetrics(b, st.ComparisonMetrics)
	if len(st.Suites) > 1 {
		for _, suite := range st.Suites {
			fmt.Fprintf(b, "\nSuite %s:\n", terminalText(suite.Suite))
			writeComparisonMetrics(b, suite.ComparisonMetrics)
		}
	}
	if st.SingleTrialNotice != nil && *st.SingleTrialNotice != "" {
		fmt.Fprintf(b, "  note: %s\n", terminalText(*st.SingleTrialNotice))
	}
}

func writeComparisonMetrics(b *strings.Builder, st batch.ComparisonMetrics) {
	fmt.Fprintf(b, "  baseline: %s, consistency(ICC)=%s\n",
		formatReliabilityLine(st.Baseline.ReliabilityStats),
		formatMetricWithReason(st.Baseline.Consistency, st.Baseline.ConsistencyReason))
	fmt.Fprintf(b, "  candidate: %s, consistency(ICC)=%s\n",
		formatReliabilityLine(st.Candidate.ReliabilityStats),
		formatMetricWithReason(st.Candidate.Consistency, st.Candidate.ConsistencyReason))
	kLabel := "k"
	if st.Delta.K != nil {
		kLabel = strconv.Itoa(*st.Delta.K)
	}
	fmt.Fprintf(b, "  delta (candidate - baseline): passRate=%s, passAll(pass^%s)=%s, passAny(pass@%s)=%s, consistency(ICC)=%s\n",
		formatSignedDelta(st.Delta.PassRate, st.Delta.PassRateReason),
		kLabel, formatSignedDelta(st.Delta.PassAll, st.Delta.PassAllReason),
		kLabel, formatSignedDelta(st.Delta.PassAny, st.Delta.PassAnyReason),
		formatSignedDelta(st.Delta.Consistency, st.Delta.ConsistencyReason))
	if len(st.Tags) > 0 {
		b.WriteString("  Tags:\n")
		for _, tg := range st.Tags {
			fmt.Fprintf(b, "    %s (%d case(s)): baseline %s -> candidate %s; delta passRate=%s\n",
				terminalText(tg.Tag), tg.CaseCount,
				formatReliabilityLine(tg.Baseline.ReliabilityStats),
				formatReliabilityLine(tg.Candidate.ReliabilityStats),
				formatSignedDelta(tg.Delta.PassRate, tg.Delta.PassRateReason))
		}
	}
	b.WriteString("  Usage deltas (candidate - baseline):\n")
	fmt.Fprintf(b, "    %s\n", formatUsageMetric("inputTokens", st.Usage.InputTokens, ""))
	fmt.Fprintf(b, "    %s\n", formatUsageMetric("outputTokens", st.Usage.OutputTokens, ""))
	fmt.Fprintf(b, "    %s\n", formatUsageMetric("wallTimeSeconds", st.Usage.WallTimeSeconds, "s"))
	fmt.Fprintf(b, "    %s\n", formatUsageMetric("cost", st.Usage.Cost, "$"))
	if st.Activation != nil {
		b.WriteString("  Activation:\n")
		fmt.Fprintf(b, "    baseline: %s\n", formatActivationLine(st.Activation.Baseline))
		fmt.Fprintf(b, "    candidate: %s\n", formatActivationLine(st.Activation.Candidate))
		fmt.Fprintf(b, "    deltas: precision=%s, recall=%s, F1=%s, false-trigger rate=%s\n",
			formatSignedDelta(st.Activation.PrecisionDelta, nil),
			formatSignedDelta(st.Activation.RecallDelta, nil),
			formatSignedDelta(st.Activation.F1Delta, nil),
			formatSignedDelta(st.Activation.FalseTriggerRateDelta, nil))
	}
}
