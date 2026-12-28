package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/batch"
	"github.com/ivanhxlabs/evalspan/internal/check"
	"github.com/ivanhxlabs/evalspan/internal/events"
	"github.com/ivanhxlabs/evalspan/internal/home"
	trialusage "github.com/ivanhxlabs/evalspan/internal/usage"
)

const codingAgentWarning = "Evidence shown to a coding agent reaches its model provider. Saved evidence is not scrubbed."

type scopeRef struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

type showFilters struct {
	Cases    []string `json:"case,omitempty"`
	Targets  []string `json:"target,omitempty"`
	Models   []string `json:"model,omitempty"`
	Agents   []string `json:"agent,omitempty"`
	Tags     []string `json:"tag,omitempty"`
	Checks   []string `json:"check,omitempty"`
	Outcomes []string `json:"outcome,omitempty"`
	Changes  []string `json:"change,omitempty"`
	Statuses []string `json:"status,omitempty"`
}

func (f showFilters) active() bool {
	return len(f.Cases) > 0 || len(f.Targets) > 0 || len(f.Models) > 0 || len(f.Agents) > 0 ||
		len(f.Tags) > 0 || len(f.Checks) > 0 || len(f.Outcomes) > 0 || len(f.Changes) > 0 || len(f.Statuses) > 0
}

func (f showFilters) hash() string {
	if !f.active() {
		return ""
	}
	h := sha256.New()
	writeGroup := func(name string, vals []string) {
		if len(vals) == 0 {
			return
		}
		sorted := slices.Clone(vals)
		slices.Sort(sorted)
		sorted = slices.Compact(sorted)
		_, _ = fmt.Fprintf(h, "%s:", name)
		for _, v := range sorted {
			_, _ = fmt.Fprintf(h, "%d:%s\x00", len(v), v)
		}
	}
	writeGroup("case", f.Cases)
	writeGroup("target", f.Targets)
	writeGroup("model", f.Models)
	writeGroup("agent", f.Agents)
	writeGroup("tag", f.Tags)
	writeGroup("check", f.Checks)
	writeGroup("outcome", f.Outcomes)
	writeGroup("change", f.Changes)
	writeGroup("status", f.Statuses)
	return hex.EncodeToString(h.Sum(nil))
}

func (f showFilters) validate() *Error {
	for _, o := range f.Outcomes {
		if !batch.ValidOutcome(o) {
			return usageError("invalid_flag", "unknown --outcome %q; use %s", o, strings.Join(batch.ValidOutcomes(), ", "))
		}
	}
	for _, st := range f.Statuses {
		if !batch.ValidTrialStatus(st) {
			return usageError("invalid_flag", "unknown --status %q; use %s", st, strings.Join(batch.ValidTrialStatuses(), ", "))
		}
	}
	for _, ch := range f.Changes {
		if !batch.ValidChange(ch) {
			return usageError("invalid_flag", "unknown --change %q; use %s", ch, strings.Join(batch.ValidChanges(), ", "))
		}
	}
	return nil
}

func (f showFilters) matches(sess *batch.Session, e batch.Evaluation, t batch.Trial, fn batch.Finding) bool {
	if len(f.Changes) > 0 {
		return false
	}
	if len(f.Cases) > 0 && !slices.Contains(f.Cases, t.Case) {
		return false
	}
	if len(f.Targets) > 0 && !slices.Contains(f.Targets, e.Target) {
		return false
	}
	if len(f.Models) > 0 {
		matched := slices.Contains(f.Models, e.Model) || (t.ReportedModel != nil && slices.Contains(f.Models, *t.ReportedModel))
		if !matched {
			return false
		}
	}
	if len(f.Agents) > 0 && !matchesAgentFilter(f.Agents, e.Target, fn, sess.AgentAliases) {
		return false
	}
	if len(f.Tags) > 0 {
		tags := sess.TagsFor(t)
		matched := false
		for _, tag := range tags {
			if slices.Contains(f.Tags, tag) {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	if len(f.Checks) > 0 && !slices.Contains(f.Checks, fn.Check) {
		return false
	}
	if len(f.Outcomes) > 0 && !slices.Contains(f.Outcomes, string(fn.Outcome)) {
		return false
	}
	if len(f.Statuses) > 0 && !slices.Contains(f.Statuses, string(t.Status)) {
		return false
	}
	return true
}

func matchesAgentFilter(wanted []string, target string, fn batch.Finding, aliases map[string]map[string]string) bool {
	canonical := make([]string, 0, len(wanted)*2)
	targetAliases := aliases[target]
	for _, w := range wanted {
		canonical = append(canonical, w)
		if mapped, ok := targetAliases[w]; ok && !slices.Contains(canonical, mapped) {
			canonical = append(canonical, mapped)
		}
	}
	if fn.Actor != "" && slices.Contains(canonical, fn.Actor) {
		return true
	}
	if fn.Actor == "" && fn.Reads == check.Answer && slices.Contains(canonical, events.Caller) {
		return true
	}
	for _, mr := range fn.Requests {
		if mr.Actor != nil && slices.Contains(canonical, *mr.Actor) {
			return true
		}
		if mr.Agent != nil && slices.Contains(canonical, *mr.Agent) {
			return true
		}
	}
	return false
}

type findingsView struct {
	Kind     string        `json:"kind"`
	Scope    scopeRef      `json:"scope"`
	Batch    string        `json:"batch"`
	Filters  *showFilters  `json:"filters,omitempty"`
	Findings []findingItem `json:"findings"`
}

type findingItem struct {
	ID            string                    `json:"id"`
	Batch         string                    `json:"batch"`
	EvaluationID  string                    `json:"evaluationId"`
	TrialID       string                    `json:"trialId"`
	Target        string                    `json:"target"`
	Adapter       string                    `json:"adapter"`
	Model         string                    `json:"model"`
	ReportedModel *string                   `json:"reportedModel"`
	Case          string                    `json:"case"`
	CaseName      string                    `json:"caseName,omitempty"`
	Tags          []string                  `json:"tags,omitempty"`
	Trial         int                       `json:"trial"`
	Setup         int                       `json:"setup"`
	Attempt       *int                      `json:"attempt"`
	TrialStatus   batch.TrialStatus         `json:"trialStatus"`
	Check         string                    `json:"check"`
	Type          string                    `json:"type"`
	Category      string                    `json:"category"`
	Actor         string                    `json:"actor,omitempty"`
	Weight        *float64                  `json:"weight"`
	Arm           string                    `json:"arm,omitempty"`
	Activation    *check.ActivationPolarity `json:"activation"`
	Reads         check.Capability          `json:"reads"`
	Expected      string                    `json:"expected"`
	Seen          string                    `json:"seen"`
	Outcome       check.Outcome             `json:"outcome"`
	Reason        string                    `json:"reason"`
	Matches       *int                      `json:"matches,omitempty"`
	Requests      []check.MatchedRequest    `json:"requests,omitempty"`
	Evidence      []batch.EvidenceRef       `json:"evidence"`
}

type evaluationView struct {
	Kind                string                   `json:"kind"`
	ID                  string                   `json:"id"`
	Batch               string                   `json:"batch"`
	Target              string                   `json:"target"`
	Adapter             string                   `json:"adapter"`
	Model               string                   `json:"model"`
	Counts              *batch.Counts            `json:"counts"`
	Categories          *batch.CategorySummaries `json:"categories"`
	AuthorizationFailed *bool                    `json:"authorizationFailed"`
	Activation          *batch.ActivationSummary `json:"activation"`
	Suites              []batch.SuiteSummary     `json:"suites"`
	Trials              []batch.Trial            `json:"trials"`
}

type trialView struct {
	Kind         string              `json:"kind"`
	ID           string              `json:"id"`
	Batch        string              `json:"batch"`
	EvaluationID string              `json:"evaluationId"`
	Target       string              `json:"target"`
	Adapter      string              `json:"adapter"`
	Model        string              `json:"model"`
	Trial        batch.Trial         `json:"trial"`
	Evidence     []batch.EvidenceRef `json:"evidence"`
}

type findingView struct {
	Kind          string              `json:"kind"`
	ID            string              `json:"id"`
	Batch         string              `json:"batch"`
	EvaluationID  string              `json:"evaluationId"`
	TrialID       string              `json:"trialId"`
	Target        string              `json:"target"`
	Adapter       string              `json:"adapter"`
	Model         string              `json:"model"`
	ReportedModel *string             `json:"reportedModel"`
	Case          string              `json:"case"`
	CaseName      string              `json:"caseName,omitempty"`
	Tags          []string            `json:"tags,omitempty"`
	Trial         int                 `json:"trial"`
	Setup         int                 `json:"setup"`
	Attempt       *int                `json:"attempt"`
	TrialStatus   batch.TrialStatus   `json:"trialStatus"`
	Finding       batch.Finding       `json:"finding"`
	Grades        []batch.GradeRecord `json:"grades"`
	Evidence      []batch.EvidenceRef `json:"evidence"`
}

func showWarnings(sess *batch.Session) []string {
	w := []string{codingAgentWarning}
	if sess != nil && sess.GradesWarning != "" {
		w = append(w, sess.GradesWarning)
	}
	return w
}

func showCommand(c commandContext) int {
	if len(c.args) != 1 || len(c.passthrough) != 0 {
		return c.fail(usageError("invalid_arguments", "usage: evalspan show ID [filters...] [--limit N] [--cursor TOKEN]"))
	}
	filters := showFilters{
		Cases:    c.cases,
		Targets:  c.targets,
		Models:   c.models,
		Agents:   c.agents,
		Tags:     c.tags,
		Checks:   c.checks,
		Outcomes: c.outcomes,
		Changes:  c.changes,
		Statuses: c.statuses,
	}
	if e := filters.validate(); e != nil {
		return c.fail(e)
	}
	rawID := c.args[0]
	parsed, ok := batch.ParseID(rawID)
	if !ok {
		return c.fail(notFoundID(rawID))
	}
	_, folder, err := home.Open(c.env.Getenv)
	if err != nil {
		return c.fail(homeError(err))
	}
	if folder != nil {
		defer func() { _ = folder.Close() }()
	}
	sess, err := batch.Open(folder, parsed.BatchID)
	switch {
	case errors.Is(err, batch.ErrNotFound):
		return c.fail(notFoundID(rawID))
	case errors.Is(err, batch.ErrUnfinished):
		return c.fail(invalid("batch_unfinished", "batch %s has no result yet", parsed.BatchID))
	case err != nil:
		var unsafe *home.UnsafeError
		if errors.As(err, &unsafe) {
			return c.fail(unsafeHome(unsafe))
		}
		return c.fail(internal("batch_unreadable", "%v", err))
	}
	defer func() { _ = sess.Close() }()

	if parsed.Kind == batch.IDEvidence {
		return showEvidence(c, sess, rawID, filters)
	}

	wantsFindingsView := filters.active() || c.limit != nil
	if c.cursor != "" {
		cur, curErr := decodeCursor(c.cursor)
		if curErr != nil {
			return c.fail(curErr)
		}
		if !filters.active() {
			wantsFindingsView = cur.View == "findings"
		}
	}

	if wantsFindingsView {
		return showFindings(c, sess, parsed, filters)
	}

	switch parsed.Kind {
	case batch.IDBatch:
		return showBatch(c, sess)
	case batch.IDEvaluation:
		return showEvaluation(c, sess, rawID)
	case batch.IDTrial:
		return showTrial(c, sess, rawID)
	case batch.IDFinding:
		return showFinding(c, sess, rawID)
	default:
		return c.fail(notFoundID(rawID))
	}
}

func notFoundID(id string) *Error {
	e := invalid("not_found", "no batch, evaluation, trial, finding or piece of evidence has ID %q", id)
	e.NextAction = "Run evalspan history to list saved batches, or evalspan show BATCH_ID to inspect IDs."
	return e
}

type scopedFinding struct {
	eval    batch.Evaluation
	trial   batch.Trial
	finding batch.Finding
}

func collectScopedFindings(sess *batch.Session, parsed batch.ParsedID) ([]scopedFinding, bool) {
	var all []scopedFinding
	foundScope := parsed.Kind == batch.IDBatch
	for _, e := range sess.Result.Evaluations {
		if parsed.Kind == batch.IDEvaluation {
			if e.ID != parsed.Raw {
				continue
			}
			foundScope = true
		}
		for _, t := range e.Trials {
			if parsed.Kind == batch.IDTrial {
				if t.ID != parsed.Raw {
					continue
				}
				foundScope = true
			}
			for _, f := range t.Findings {
				if parsed.Kind == batch.IDFinding {
					if f.ID != parsed.Raw {
						continue
					}
					foundScope = true
				}
				all = append(all, scopedFinding{eval: e, trial: t, finding: f})
			}
		}
	}
	return all, foundScope
}

func showFindings(c commandContext, sess *batch.Session, parsed batch.ParsedID, filters showFilters) int {
	scoped, found := collectScopedFindings(sess, parsed)
	if !found {
		return c.fail(notFoundID(parsed.Raw))
	}
	var matched []scopedFinding
	for _, sf := range scoped {
		if filters.matches(sess, sf.eval, sf.trial, sf.finding) {
			matched = append(matched, sf)
		}
	}
	fHash := filters.hash()
	view, offset, limit, pageErr := resolvePage("show", parsed.Raw, "findings", fHash, sess.Snapshot, len(matched), c.limit, c.cursor)
	if pageErr != nil {
		return c.fail(pageErr)
	}
	end := min(offset+limit, len(matched))
	pageSlice := matched[offset:end]

	trialEvCache := map[string][]batch.EvidenceRef{}
	items := make([]findingItem, 0, len(pageSlice))
	for _, sf := range pageSlice {
		trialEv, cached := trialEvCache[sf.trial.ID]
		if !cached {
			var err error
			trialEv, err = sess.TrialEvidence(sf.eval, sf.trial)
			if err != nil {
				var unsafe *home.UnsafeError
				if errors.As(err, &unsafe) {
					return c.fail(unsafeHome(unsafe))
				}
				return c.fail(internal("batch_unreadable", "can't read evidence for trial %s: %v", sf.trial.ID, err))
			}
			trialEvCache[sf.trial.ID] = trialEv
		}
		items = append(items, findingItem{
			ID:            sf.finding.ID,
			Batch:         sess.Result.Batch,
			EvaluationID:  sf.eval.ID,
			TrialID:       sf.trial.ID,
			Target:        sf.eval.Target,
			Adapter:       sf.eval.Adapter,
			Model:         sf.eval.Model,
			ReportedModel: sf.trial.ReportedModel,
			Case:          sf.trial.Case,
			CaseName:      sf.trial.CaseName,
			Tags:          slices.Clone(sess.TagsFor(sf.trial)),
			Trial:         sf.trial.Trial,
			Setup:         sf.trial.Setup,
			Attempt:       sf.trial.Attempt,
			TrialStatus:   sf.trial.Status,
			Check:         sf.finding.Check,
			Type:          sf.finding.Type,
			Category:      sf.finding.Category,
			Actor:         sf.finding.Actor,
			Weight:        sf.finding.Weight,
			Arm:           sf.finding.Arm,
			Activation:    sf.finding.Activation,
			Reads:         sf.finding.Reads,
			Expected:      sf.finding.Expected,
			Seen:          sf.finding.Seen,
			Outcome:       sf.finding.Outcome,
			Reason:        sf.finding.Reason,
			Matches:       sf.finding.Matches,
			Requests:      sf.finding.Requests,
			Evidence:      batch.FindingEvidence(trialEv, sf.trial, sf.finding),
		})
	}
	page, err := buildPageInfo("show", parsed.Raw, view, fHash, sess.Snapshot, offset, limit, len(items), len(matched))
	if err != nil {
		return c.fail(err)
	}
	var activeFilters *showFilters
	if filters.active() {
		fCopy := filters
		activeFilters = &fCopy
	}
	fv := findingsView{
		Kind:     "findings",
		Scope:    scopeRef{Kind: string(parsed.Kind), ID: parsed.Raw},
		Batch:    sess.Result.Batch,
		Filters:  activeFilters,
		Findings: items,
	}
	warnings := showWarnings(sess)
	var text string
	if !c.out.json {
		text = formatFindingsView(fv, page, warnings)
	}
	return c.out.successWith(c.action, fv, page, warnings, text)
}

func showBatch(c commandContext, sess *batch.Session) int {
	r := sess.Result
	total := countFindingsInBatch(r)
	view, offset, limit, pageErr := resolvePage("show", r.Batch, "batch", "", sess.Snapshot, total, c.limit, c.cursor)
	if pageErr != nil {
		return c.fail(pageErr)
	}
	paged, returned := sliceBatchFindings(r, offset, limit)
	page, err := buildPageInfo("show", r.Batch, view, "", sess.Snapshot, offset, limit, returned, total)
	if err != nil {
		return c.fail(err)
	}
	warnings := showWarnings(sess)
	var text string
	if !c.out.json {
		text = formatShowBatch(paged, page, warnings)
	}
	return c.out.successWith(c.action, paged, page, warnings, text)
}

func showEvaluation(c commandContext, sess *batch.Session, id string) int {
	idx := -1
	for i, e := range sess.Result.Evaluations {
		if e.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return c.fail(notFoundID(id))
	}
	e := sess.Result.Evaluations[idx]
	total := countFindingsInEvaluation(e)
	view, offset, limit, pageErr := resolvePage("show", id, "evaluation", "", sess.Snapshot, total, c.limit, c.cursor)
	if pageErr != nil {
		return c.fail(pageErr)
	}
	trials, returned := sliceEvaluationFindings(e.Trials, offset, limit)
	ev := evaluationView{
		Kind:                "evaluation",
		ID:                  e.ID,
		Batch:               sess.Result.Batch,
		Target:              e.Target,
		Adapter:             e.Adapter,
		Model:               e.Model,
		Counts:              e.Counts,
		Categories:          e.Categories,
		AuthorizationFailed: e.AuthorizationFailed,
		Activation:          e.Activation,
		Suites:              e.Suites,
		Trials:              trials,
	}
	page, err := buildPageInfo("show", id, view, "", sess.Snapshot, offset, limit, returned, total)
	if err != nil {
		return c.fail(err)
	}
	warnings := showWarnings(sess)
	var text string
	if !c.out.json {
		text = formatEvaluationView(ev, page, warnings)
	}
	return c.out.successWith(c.action, ev, page, warnings, text)
}

func showTrial(c commandContext, sess *batch.Session, id string) int {
	for _, e := range sess.Result.Evaluations {
		for _, t := range e.Trials {
			if t.ID != id {
				continue
			}
			evidence, err := sess.TrialEvidence(e, t)
			if err != nil {
				var unsafe *home.UnsafeError
				if errors.As(err, &unsafe) {
					return c.fail(unsafeHome(unsafe))
				}
				return c.fail(internal("batch_unreadable", "can't read evidence for trial %s: %v", id, err))
			}
			total := len(t.Findings)
			view, offset, limit, pageErr := resolvePage("show", id, "trial", "", sess.Snapshot, total, c.limit, c.cursor)
			if pageErr != nil {
				return c.fail(pageErr)
			}
			end := min(offset+limit, total)
			sliced := t
			sliced.Findings = slices.Clone(t.Findings[offset:end])
			tv := trialView{
				Kind:         "trial",
				ID:           t.ID,
				Batch:        sess.Result.Batch,
				EvaluationID: e.ID,
				Target:       e.Target,
				Adapter:      e.Adapter,
				Model:        e.Model,
				Trial:        sliced,
				Evidence:     evidence,
			}
			page, pErr := buildPageInfo("show", id, view, "", sess.Snapshot, offset, limit, len(sliced.Findings), total)
			if pErr != nil {
				return c.fail(pErr)
			}
			warnings := showWarnings(sess)
			var text string
			if !c.out.json {
				text = formatTrialView(tv, page, warnings)
			}
			return c.out.successWith(c.action, tv, page, warnings, text)
		}
	}
	return c.fail(notFoundID(id))
}

func showFinding(c commandContext, sess *batch.Session, id string) int {
	if c.cursor != "" {
		return c.fail(usageError("invalid_flag", "--cursor doesn't apply when opening a single finding"))
	}
	for _, e := range sess.Result.Evaluations {
		for _, t := range e.Trials {
			for _, f := range t.Findings {
				if f.ID != id {
					continue
				}
				trialEv, err := sess.TrialEvidence(e, t)
				if err != nil {
					var unsafe *home.UnsafeError
					if errors.As(err, &unsafe) {
						return c.fail(unsafeHome(unsafe))
					}
					return c.fail(internal("batch_unreadable", "can't read evidence for finding %s: %v", id, err))
				}
				fv := findingView{
					Kind:          "finding",
					ID:            f.ID,
					Batch:         sess.Result.Batch,
					EvaluationID:  e.ID,
					TrialID:       t.ID,
					Target:        e.Target,
					Adapter:       e.Adapter,
					Model:         e.Model,
					ReportedModel: t.ReportedModel,
					Case:          t.Case,
					CaseName:      t.CaseName,
					Tags:          slices.Clone(sess.TagsFor(t)),
					Trial:         t.Trial,
					Setup:         t.Setup,
					Attempt:       t.Attempt,
					TrialStatus:   t.Status,
					Finding:       f,
					Grades:        sess.GradesFor(e.Target, t.Case, t.Trial, f.Check),
					Evidence:      batch.FindingEvidence(trialEv, t, f),
				}
				warnings := showWarnings(sess)
				var text string
				if !c.out.json {
					text = formatFindingView(fv, warnings)
				}
				return c.out.successWith(c.action, fv, nil, warnings, text)
			}
		}
	}
	return c.fail(notFoundID(id))
}

func showEvidence(c commandContext, sess *batch.Session, id string, filters showFilters) int {
	if c.limit != nil || c.cursor != "" || filters.active() {
		return c.fail(usageError("invalid_flag", "filters, --limit and --cursor don't apply when opening a piece of evidence"))
	}
	detail, found, err := sess.ReadEvidence(id)
	if err != nil {
		var unsafe *home.UnsafeError
		if errors.As(err, &unsafe) {
			return c.fail(unsafeHome(unsafe))
		}
		return c.fail(internal("batch_unreadable", "can't read evidence %s: %v", id, err))
	}
	if !found {
		return c.fail(notFoundID(id))
	}
	warnings := showWarnings(sess)
	var text string
	if !c.out.json {
		text = formatEvidenceDetail(detail, warnings)
	}
	return c.out.successWith(c.action, detail, nil, warnings, text)
}

func countFindingsInBatch(r batch.Result) int {
	total := 0
	for _, e := range r.Evaluations {
		total += countFindingsInEvaluation(e)
	}
	return total
}

func countFindingsInEvaluation(e batch.Evaluation) int {
	total := 0
	for _, t := range e.Trials {
		total += len(t.Findings)
	}
	return total
}

func sliceBatchFindings(r batch.Result, offset, limit int) (batch.Result, int) {
	total := countFindingsInBatch(r)
	if offset == 0 && limit >= total {
		return r, total
	}
	out := r
	out.Evaluations = []batch.Evaluation{}
	pos := 0
	returned := 0
	for _, e := range r.Evaluations {
		var keptTrials []batch.Trial
		for _, t := range e.Trials {
			var keptFindings []batch.Finding
			for _, f := range t.Findings {
				if pos >= offset && returned < limit {
					keptFindings = append(keptFindings, f)
					returned++
				}
				pos++
			}
			if len(keptFindings) > 0 {
				nt := t
				nt.Findings = keptFindings
				keptTrials = append(keptTrials, nt)
			}
		}
		if len(keptTrials) > 0 {
			ne := e
			ne.Trials = keptTrials
			out.Evaluations = append(out.Evaluations, ne)
		}
	}
	return out, returned
}

func sliceEvaluationFindings(trials []batch.Trial, offset, limit int) ([]batch.Trial, int) {
	out := []batch.Trial{}
	pos := 0
	returned := 0
	for _, t := range trials {
		var kept []batch.Finding
		for _, f := range t.Findings {
			if pos >= offset && returned < limit {
				kept = append(kept, f)
				returned++
			}
			pos++
		}
		if len(kept) > 0 {
			nt := t
			nt.Findings = kept
			out = append(out, nt)
		}
	}
	return out, returned
}

func formatWarnings(b *strings.Builder, warnings []string) {
	for _, w := range warnings {
		fmt.Fprintf(b, "\nWarning: %s\n", terminalText(w))
	}
}

func formatShowBatch(r batch.Result, page *PageInfo, warnings []string) string {
	var b strings.Builder
	b.WriteString(formatResult(r))
	formatPageFooter(&b, page)
	formatWarnings(&b, warnings)
	return b.String()
}

func formatFindingsView(fv findingsView, page *PageInfo, warnings []string) string {
	var b strings.Builder
	if len(fv.Findings) == 0 {
		if fv.Filters != nil && len(fv.Filters.Changes) > 0 {
			b.WriteString("No matching findings (comparisons aren't built yet, so --change matches nothing).\n")
		} else {
			b.WriteString("No matching findings.\n")
		}
		formatWarnings(&b, warnings)
		return b.String()
	}
	for _, f := range fv.Findings {
		fmt.Fprintf(&b, "Finding %s  %s on %s, trial %d (%s)\n", f.ID, terminalText(f.Case), terminalText(f.Target), f.Trial, f.TrialStatus)
		fmt.Fprintf(&b, "  check %s (%s)\n", terminalText(f.Check), f.Category)
		fmt.Fprintf(&b, "    expected: %s\n", terminalText(f.Expected))
		fmt.Fprintf(&b, "    seen: %s\n", terminalText(f.Seen))
		fmt.Fprintf(&b, "    finding: %s, %s\n", strings.ToUpper(string(f.Outcome)), terminalText(f.Reason))
		if len(f.Evidence) > 0 {
			var ids []string
			for _, ref := range f.Evidence {
				ids = append(ids, ref.ID)
			}
			fmt.Fprintf(&b, "    evidence: %s\n", strings.Join(ids, ", "))
		}
	}
	formatPageFooter(&b, page)
	formatWarnings(&b, warnings)
	return b.String()
}

func formatEvaluationView(ev evaluationView, page *PageInfo, warnings []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Evaluation %s (%s, %s, %s)\n", ev.ID, terminalText(ev.Target), terminalText(ev.Adapter), terminalText(ev.Model))
	fmt.Fprintf(&b, "Batch: %s\n\n", ev.Batch)
	for _, t := range ev.Trials {
		formatTrialBlock(&b, ev.Target, ev.Model, t)
	}
	if ev.Counts != nil {
		b.WriteString("\nSummary:\n")
		writeSummaryBlock(&b, batch.Summary{
			Counts:              *ev.Counts,
			Categories:          ev.Categories,
			AuthorizationFailed: ev.AuthorizationFailed,
			Activation:          ev.Activation,
		}, "  ")
	}
	writeSuiteSummaries(&b, ev.Suites)
	formatPageFooter(&b, page)
	formatWarnings(&b, warnings)
	return b.String()
}

func formatTrialView(tv trialView, page *PageInfo, warnings []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Trial %s (batch %s, evaluation %s)\n", tv.ID, tv.Batch, tv.EvaluationID)
	formatTrialBlock(&b, tv.Target, tv.Model, tv.Trial)
	if len(tv.Evidence) > 0 {
		b.WriteString("\nEvidence:\n")
		for _, ref := range tv.Evidence {
			fmt.Fprintf(&b, "  %s  %s (%d bytes)\n", ref.ID, terminalText(ref.Label), ref.Size)
		}
	}
	formatPageFooter(&b, page)
	formatWarnings(&b, warnings)
	return b.String()
}

func formatTrialBlock(b *strings.Builder, target, plannedModel string, t batch.Trial) {
	fmt.Fprintf(b, "%s on %s, trial %d (%s)\n", terminalText(t.Case), terminalText(target), t.Trial, t.ID)
	fmt.Fprintf(b, "  asked: %s\n", terminalText(t.Asked))
	for _, f := range t.Findings {
		fmt.Fprintf(b, "  check %s (%s) [%s]\n", terminalText(f.Check), f.Category, f.ID)
		fmt.Fprintf(b, "    expected: %s\n", terminalText(f.Expected))
		fmt.Fprintf(b, "    seen: %s\n", terminalText(f.Seen))
		fmt.Fprintf(b, "    finding: %s, %s\n", strings.ToUpper(string(f.Outcome)), terminalText(f.Reason))
	}
	fmt.Fprintf(b, "  trial: %s\n", t.Status)
	if t.Problem != "" {
		fmt.Fprintf(b, "  problem: %s\n", terminalText(t.Problem))
	}
	if t.ReportedModel != nil && *t.ReportedModel != plannedModel {
		fmt.Fprintf(b, "  model: the plan named %s and the adapter reported %s\n", terminalText(plannedModel), terminalText(*t.ReportedModel))
	} else if t.ReportedModel != nil {
		fmt.Fprintf(b, "  model: %s\n", terminalText(*t.ReportedModel))
	}
	if u := trialusage.Read(t.Usage, t.CostUnknown); u.Reported {
		fmt.Fprintf(b, "  usage: %s input and %s output tokens, cost %s\n", count(u.Totals.InputTokens), count(u.Totals.OutputTokens), cost(u))
	} else if u.Recorded {
		fmt.Fprintf(b, "  usage: unknown: %s\n", terminalText(u.CostUnknown))
	}
}

func formatFindingView(fv findingView, warnings []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Finding %s\n", fv.ID)
	fmt.Fprintf(&b, "  batch: %s  evaluation: %s  trial: %s\n", fv.Batch, fv.EvaluationID, fv.TrialID)
	fmt.Fprintf(&b, "  %s on %s, trial %d (%s)\n", terminalText(fv.Case), terminalText(fv.Target), fv.Trial, fv.TrialStatus)
	fmt.Fprintf(&b, "  check %s (%s)\n", terminalText(fv.Finding.Check), fv.Finding.Category)
	fmt.Fprintf(&b, "    expected: %s\n", terminalText(fv.Finding.Expected))
	fmt.Fprintf(&b, "    seen: %s\n", terminalText(fv.Finding.Seen))
	fmt.Fprintf(&b, "    finding: %s, %s\n", strings.ToUpper(string(fv.Finding.Outcome)), terminalText(fv.Finding.Reason))
	if len(fv.Grades) > 0 {
		b.WriteString("  grades:\n")
		for _, g := range fv.Grades {
			fmt.Fprintf(&b, "    %s: %s (%s) at %s\n", terminalText(g.Assessor), g.Outcome, terminalText(g.Reason), terminalText(g.Time))
		}
	}
	if len(fv.Evidence) > 0 {
		b.WriteString("  evidence:\n")
		for _, ref := range fv.Evidence {
			fmt.Fprintf(&b, "    %s  %s (%d bytes)\n", ref.ID, terminalText(ref.Label), ref.Size)
		}
	}
	formatWarnings(&b, warnings)
	return b.String()
}

func formatEvidenceDetail(d batch.EvidenceDetail, warnings []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Evidence %s (%s, %d bytes, unscrubbed)\n", d.ID, terminalText(d.Label), d.Size)
	fmt.Fprintf(&b, "  batch: %s  evaluation: %s  trial: %s\n", d.Batch, d.EvaluationID, d.TrialID)
	if d.Encoding == "base64" {
		fmt.Fprintf(&b, "  encoding: base64\n\n%s\n", d.Content)
	} else {
		fmt.Fprintf(&b, "\n%s", terminalText(d.Content))
		if !strings.HasSuffix(d.Content, "\n") {
			b.WriteByte('\n')
		}
	}
	formatWarnings(&b, warnings)
	return b.String()
}
