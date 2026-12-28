package cli

import (
	"errors"
	"fmt"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/batch"
	"github.com/ivanhxlabs/evalspan/internal/home"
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

	if len(r.Changed) > 0 {
		b.WriteString("\nChanged:\n")
		for _, f := range r.Changed {
			if f.Case != "" {
				fmt.Fprintf(&b, "  %s (%s): %s\n", terminalText(f.Field), terminalText(f.Case), terminalText(f.Summary))
			} else {
				fmt.Fprintf(&b, "  %s: %s\n", terminalText(f.Field), terminalText(f.Summary))
			}
		}
	}
	if len(r.Fixed) > 0 {
		b.WriteString("\nFixed:\n")
		for _, f := range r.Fixed {
			fmt.Fprintf(&b, "  %s: %s\n", terminalText(f.Field), terminalText(f.Summary))
		}
	}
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
	fmt.Fprintf(&b, "  checks: %d compared, %d regressions, %d gains, %d unchanged, %d inconclusive\n",
		r.Counts.ComparedChecks, r.Counts.Regressions, r.Counts.Gains, r.Counts.Unchanged, r.Counts.Inconclusive)
	fmt.Fprintf(&b, "  excluded pairs: %d\n", r.Counts.ExcludedPairs)

	if len(r.Regressions) > 0 {
		b.WriteString("\nRegressions:\n")
		for _, d := range r.Regressions {
			fmt.Fprintf(&b, "  %s check %s (%s): %s\n", terminalText(d.Case), terminalText(d.Check), d.Category, terminalText(d.Summary))
			fmt.Fprintf(&b, "    baseline findings: %s\n", strings.Join(d.Baseline.FindingIDs, ", "))
			fmt.Fprintf(&b, "    candidate findings: %s\n", strings.Join(d.Candidate.FindingIDs, ", "))
		}
	}
	if len(r.Gains) > 0 {
		b.WriteString("\nGains:\n")
		for _, d := range r.Gains {
			fmt.Fprintf(&b, "  %s check %s (%s): %s\n", terminalText(d.Case), terminalText(d.Check), d.Category, terminalText(d.Summary))
			fmt.Fprintf(&b, "    baseline findings: %s\n", strings.Join(d.Baseline.FindingIDs, ", "))
			fmt.Fprintf(&b, "    candidate findings: %s\n", strings.Join(d.Candidate.FindingIDs, ", "))
		}
	}
	if len(r.Cases) > 0 {
		b.WriteString("\nCases:\n")
		for _, cs := range r.Cases {
			fmt.Fprintf(&b, "  %s (%s)\n", terminalText(cs.Case), cs.Status)
			fmt.Fprintf(&b, "    trials: baseline [%s], candidate [%s]\n", strings.Join(cs.BaselineTrialIDs, ", "), strings.Join(cs.CandidateTrialIDs, ", "))
			for _, ch := range cs.Checks {
				fmt.Fprintf(&b, "    check %s (%s): %s (%s)\n", terminalText(ch.Check), ch.Category, ch.Status, terminalText(ch.Summary))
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
