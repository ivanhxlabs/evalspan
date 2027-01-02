package batch

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/adapter"
	"github.com/ivanhxlabs/evalspan/internal/check"
	"github.com/ivanhxlabs/evalspan/internal/claudecode"
	"github.com/ivanhxlabs/evalspan/internal/denied"
	"github.com/ivanhxlabs/evalspan/internal/events"
	"github.com/ivanhxlabs/evalspan/internal/home"
	"github.com/ivanhxlabs/evalspan/internal/plan"
	"github.com/ivanhxlabs/evalspan/internal/shellarg"
	"github.com/ivanhxlabs/evalspan/internal/stats"
	"github.com/ivanhxlabs/evalspan/internal/strictjson"
)

var ErrEvaluationNotFound = errors.New("evaluation not found")

type EvaluationNotFoundError struct {
	ID string
}

func (e *EvaluationNotFoundError) Error() string {
	return fmt.Sprintf("evaluation %s not found", e.ID)
}

func (e *EvaluationNotFoundError) Is(target error) bool {
	return target == ErrEvaluationNotFound
}

type CompareOptions struct {
	Change string
	Tags   []string
}

type summaryValidation struct {
	preContributionCounts *ComparisonCounts
	preInventory          bool
}

type ComparisonSide struct {
	Batch        string `json:"batch"`
	EvaluationID string `json:"evaluationId"`
	Target       string `json:"target"`
	Adapter      string `json:"adapter"`
	Model        string `json:"model"`
}

type ComparisonCounts struct {
	Cases          int `json:"cases"`
	ComparedCases  int `json:"comparedCases"`
	ComparedChecks int `json:"comparedChecks"`
	UnscoredChecks int `json:"unscoredChecks,omitempty" added:"163"`
	Regressions    int `json:"regressions"`
	Gains          int `json:"gains"`
	Unchanged      int `json:"unchanged"`
	Inconclusive   int `json:"inconclusive"`
	ExcludedPairs  int `json:"excludedPairs"`
}

type ComparisonFact struct {
	Field     string `json:"field"`
	Summary   string `json:"summary"`
	Baseline  any    `json:"baseline,omitempty"`
	Candidate any    `json:"candidate,omitempty"`
	Case      string `json:"case,omitempty"`
}

type CheckOutcomeSummary struct {
	Trials              int      `json:"trials"`
	Passed              int      `json:"passed"`
	Failed              int      `json:"failed"`
	Inconclusive        int      `json:"inconclusive"`
	GraderErrors        int      `json:"graderErrors"`
	Ungraded            int      `json:"ungraded"`
	SetAside            int      `json:"setAside,omitempty"`
	FindingIDs          []string `json:"findingIds"`
	Applies             *bool    `json:"applies,omitempty"`
	ApplicabilityReason string   `json:"applicabilityReason,omitempty"`
	Scored              *bool    `json:"scored,omitempty"`
	ScoringReason       string   `json:"scoringReason,omitempty"`
}

type CheckCompareStatus string

const (
	CompareRegression   CheckCompareStatus = "regression"
	CompareGain         CheckCompareStatus = "gain"
	CompareUnchanged    CheckCompareStatus = "unchanged"
	CompareInconclusive CheckCompareStatus = "inconclusive"
	CompareNotScored    CheckCompareStatus = "not_scored"
)

type CaseCompareStatus string

const (
	CaseRegressed    CaseCompareStatus = "regressed"
	CaseGained       CaseCompareStatus = "gained"
	CaseMixed        CaseCompareStatus = "mixed"
	CaseUnchanged    CaseCompareStatus = "unchanged"
	CaseInconclusive CaseCompareStatus = "inconclusive"
)

type ComparedCheck struct {
	GraderError string              `json:"graderError,omitempty"`
	Check       string              `json:"check"`
	Type        string              `json:"type"`
	Category    string              `json:"category"`
	Actor       string              `json:"actor,omitempty"`
	Status      CheckCompareStatus  `json:"status"`
	Summary     string              `json:"summary"`
	Baseline    CheckOutcomeSummary `json:"baseline"`
	Candidate   CheckOutcomeSummary `json:"candidate"`
}

type CheckDifference struct {
	Case              string              `json:"case"`
	CaseName          string              `json:"caseName,omitempty"`
	Check             string              `json:"check"`
	Type              string              `json:"type"`
	Category          string              `json:"category"`
	Actor             string              `json:"actor,omitempty"`
	Status            CheckCompareStatus  `json:"status"`
	Summary           string              `json:"summary"`
	BaselineTrialIDs  []string            `json:"baselineTrialIds"`
	CandidateTrialIDs []string            `json:"candidateTrialIds"`
	Baseline          CheckOutcomeSummary `json:"baseline"`
	Candidate         CheckOutcomeSummary `json:"candidate"`
}

type ExcludedPair struct {
	Case                string   `json:"case"`
	Check               string   `json:"check,omitempty"`
	BaselineTrialIDs    []string `json:"baselineTrialIds,omitempty"`
	CandidateTrialIDs   []string `json:"candidateTrialIds,omitempty"`
	Reasons             []string `json:"reasons"`
	controlledExclusion bool
}

type ComparedCase struct {
	Case              string                         `json:"case"`
	CaseName          string                         `json:"caseName,omitempty"`
	Tags              []string                       `json:"tags,omitempty"`
	Status            CaseCompareStatus              `json:"status"`
	BaselineTrialIDs  []string                       `json:"baselineTrialIds"`
	CandidateTrialIDs []string                       `json:"candidateTrialIds"`
	Statistics        stats.CaseComparisonStatistics `json:"statistics"`
	Contribution      *CaseContribution              `json:"contribution,omitempty"`
	Checks            []ComparedCheck                `json:"checks"`
	ExcludedChecks    []ExcludedPair                 `json:"excludedChecks,omitempty"`
	Disclosures       []string                       `json:"disclosures,omitempty"`
}

type ComparisonReport struct {
	Change         string               `json:"change"`
	Tags           []string             `json:"tags,omitempty"`
	Baseline       ComparisonSide       `json:"baseline"`
	Candidate      ComparisonSide       `json:"candidate"`
	CompareCommand string               `json:"compareCommand"`
	Counts         ComparisonCounts     `json:"counts"`
	Statistics     ComparisonStatistics `json:"statistics"`
	Contribution   *ContributionSummary `json:"contribution,omitempty"`
	Changed        []ComparisonFact     `json:"changed"`
	Fixed          []ComparisonFact     `json:"fixed"`
	Unverifiable   []string             `json:"unverifiable"`
	Disclosures    []string             `json:"disclosures,omitempty"`
	Cases          []ComparedCase       `json:"cases"`
	Regressions    []CheckDifference    `json:"regressions"`
	Gains          []CheckDifference    `json:"gains"`
	Excluded       []ExcludedPair       `json:"excluded"`
	Warnings       []string             `json:"-"`
}

type ComparisonSummary struct {
	Change             string           `json:"change"`
	Baseline           ComparisonSide   `json:"baseline"`
	Candidate          ComparisonSide   `json:"candidate"`
	CompareCommand     string           `json:"compareCommand"`
	Counts             ComparisonCounts `json:"counts"`
	ContributionStatus string           `json:"contributionStatus,omitempty" added:"163"`
	ContributionReason string           `json:"contributionReason,omitempty" added:"163"`
}

func (r ComparisonReport) Summary() ComparisonSummary {
	status, reason := contributionStatusForSummary(r)
	return ComparisonSummary{
		Change:             r.Change,
		Baseline:           r.Baseline,
		Candidate:          r.Candidate,
		CompareCommand:     r.CompareCommand,
		Counts:             r.Counts,
		ContributionStatus: status,
		ContributionReason: reason,
	}
}

func (r ComparisonReport) HasControlledExclusions() bool {
	for _, ex := range r.Excluded {
		if ex.controlledExclusion {
			return true
		}
	}
	return false
}

type compareSource struct {
	batchID     string
	evaluations []Evaluation
	folder      *home.Folder
	eval        Evaluation
	plan        *savedPlan
	assessors   assessorIndex
}

func Compare(base *SavedBatch, baseEvalID string, cand *SavedBatch, candEvalID string, opts CompareOptions) (ComparisonReport, error) {
	if !plan.ValidChange(opts.Change) {
		return ComparisonReport{}, fmt.Errorf("unknown change %q", opts.Change)
	}
	baseEval, ok := findEvaluationByID(base.Result.Evaluations, baseEvalID)
	if !ok {
		return ComparisonReport{}, &EvaluationNotFoundError{ID: baseEvalID}
	}
	candEval, ok := findEvaluationByID(cand.Result.Evaluations, candEvalID)
	if !ok {
		return ComparisonReport{}, &EvaluationNotFoundError{ID: candEvalID}
	}
	baseIndex := indexAssessors(base.Grades)
	candIndex := baseIndex
	if base != cand {
		candIndex = indexAssessors(cand.Grades)
	}
	return compareSources(
		compareSource{batchID: base.Result.Batch, evaluations: base.Result.Evaluations, folder: base.folder, eval: baseEval, plan: base.savedPlan, assessors: baseIndex},
		compareSource{batchID: cand.Result.Batch, evaluations: cand.Result.Evaluations, folder: cand.folder, eval: candEval, plan: cand.savedPlan, assessors: candIndex},
		opts,
		true, summaryValidation{},
	)
}

func compareWithinBatch(folder *home.Folder, r Result, sp *savedPlan, assessors assessorIndex, spec plan.Comparison, validation summaryValidation) (ComparisonReport, error) {
	baseEval, ok := findEvaluationByTarget(r.Evaluations, spec.Baseline)
	if !ok {
		return ComparisonReport{}, fmt.Errorf("%w: target %q", ErrEvaluationNotFound, spec.Baseline)
	}
	candEval, ok := findEvaluationByTarget(r.Evaluations, spec.Candidate)
	if !ok {
		return ComparisonReport{}, fmt.Errorf("%w: target %q", ErrEvaluationNotFound, spec.Candidate)
	}
	return compareSources(
		compareSource{batchID: r.Batch, folder: folder, eval: baseEval, plan: sp, assessors: assessors},
		compareSource{batchID: r.Batch, folder: folder, eval: candEval, plan: sp, assessors: assessors},
		CompareOptions{Change: spec.Change},
		false, validation,
	)
}

func findEvaluationByID(evals []Evaluation, id string) (Evaluation, bool) {
	for _, e := range evals {
		if e.ID == id {
			return e, true
		}
	}
	return Evaluation{}, false
}

func findEvaluationByTarget(evals []Evaluation, target string) (Evaluation, bool) {
	for _, e := range evals {
		if e.Target == target {
			return e, true
		}
	}
	return Evaluation{}, false
}

type trialObservation struct {
	originalSkillReads []string
	eventsRead         bool
	model              string
	effort             *string
	adapter            adapter.Version
	harness            adapter.Version
	tools              *[]string
	skills             *[]string
	invokedSkills      *[]string
	loadedSkills       []string
	unknownSkillLoad   bool
	permissionMode     *string
	deniedReads        *[]string
	contextFiles       string
	history            historyEvidence
}

type observedTrial struct {
	trial Trial
	obs   trialObservation
}

type sideCaseData struct {
	countable      []observedTrial
	setAside       int
	setAsideTrials []Trial
	target         *savedTarget
	savedCase      *savedCase
	tags           []string
	caseName       string
	trialIDs       []string
	hasPlan        bool
	drift          settingsDrift
}

type settingsDrift struct {
	adapter, harness, effort bool
}

func markSettingsDrift(cases map[string]*sideCaseData, selected []string) {
	adapters, harnesses := map[adapter.Version]bool{}, map[adapter.Version]bool{}
	efforts := map[string]bool{}
	for _, ref := range selected {
		for _, trial := range cases[ref].countable {
			o := trial.obs
			if o.adapter.Name != "" && o.adapter.Version != "" {
				adapters[o.adapter] = true
			}
			if o.harness.Name != "" && o.harness.Version != "" {
				harnesses[o.harness] = true
			}
			if o.effort != nil {
				efforts[*o.effort] = true
			}
		}
	}
	for _, ref := range selected {
		cases[ref].drift = settingsDrift{adapter: len(adapters) > 1, harness: len(harnesses) > 1, effort: len(efforts) > 1}
	}
}

type parsedSettingsDetails struct {
	deniedReads  *[]string
	contextFiles string
	history      historyEvidence
}

func parseSettingsDetails(raw json.RawMessage) (parsedSettingsDetails, error) {
	var parsed parsedSettingsDetails
	var extra map[string]json.RawMessage
	if err := strictjson.DecodeOpen(raw, &extra); err != nil {
		return parsed, err
	}
	if rawDenied, ok := extra["deniedReads"]; ok {
		if isBlankOrNullJSON(rawDenied) {
			return parsed, errors.New(`"deniedReads" must be a list of strings, not null`)
		}
		var denied []string
		if err := strictjson.Decode(rawDenied, &denied); err != nil {
			return parsed, fmt.Errorf(`"deniedReads": %w`, err)
		}
		parsed.deniedReads = &denied
	}
	if rawCtx, ok := extra["contextFiles"]; ok {
		files, err := decodeContextFiles(rawCtx)
		if err != nil {
			return parsed, fmt.Errorf(`"contextFiles": %w`, err)
		}
		parsed.contextFiles = string(files)
	}
	if rawHist, ok := extra["history"]; ok {
		history, err := decodeHistory(rawHist)
		if err != nil {
			return parsed, fmt.Errorf(`"history": %w`, err)
		}
		parsed.history.record = string(history)
	}
	if file, ok := extra["historyFile"]; ok {
		if err := strictjson.Decode(file, &parsed.history.file); err != nil {
			return parsed, fmt.Errorf(`"historyFile": %w`, err)
		}
	}
	return parsed, nil
}

func observeTrial(src compareSource, t Trial, unknown denied.Catalog) (trialObservation, error) {
	folder := src.folder
	obs := trialObservation{
		deniedReads: t.DeniedReads,
	}
	if folder == nil || t.Attempt == nil || t.AdapterFailed || t.Status == SetupError {
		return obs, nil
	}
	attempts, err := folder.Sub("attempts", home.OpenExisting)
	if errors.Is(err, os.ErrNotExist) {
		return obs, nil
	}
	if err != nil {
		return obs, err
	}
	defer func() { _ = attempts.Close() }()
	attemptDir, err := attempts.Sub(strconv.Itoa(*t.Attempt), home.OpenExisting)
	if errors.Is(err, os.ErrNotExist) {
		return obs, nil
	}
	if err != nil {
		return obs, err
	}
	defer func() { _ = attemptDir.Close() }()
	f, size, err := openEvidenceFile(attemptDir, "events.jsonl")
	if errors.Is(err, os.ErrNotExist) {
		return obs, nil
	}
	if err != nil {
		return obs, err
	}
	defer func() { _ = f.Close() }()
	if size > maxEvents {
		return obs, fmt.Errorf("events.jsonl is larger than %d bytes", maxEvents)
	}
	limited := &io.LimitedReader{R: f, N: maxEvents + 1}
	summary, err := events.Read(limited)
	if limited.N == 0 {
		return obs, fmt.Errorf("events.jsonl is larger than %d bytes", maxEvents)
	}
	if err != nil {
		return obs, fmt.Errorf("attempt %d events.jsonl is unreadable: %w", *t.Attempt, err)
	}
	if len(unknown.Skills) > 0 {
		obs.originalSkillReads, err = trialReadOriginalSkills(attemptDir, src.eval.Adapter, summary, unknown)
		if err != nil {
			return obs, fmt.Errorf("attempt %d original skill evidence: %w", *t.Attempt, err)
		}
	}
	succeeded := make(map[string]bool)
	for _, result := range summary.Results {
		if result.Request != nil && result.Status != nil && *result.Status == check.ResultSucceeded {
			succeeded[*result.Request] = true
		}
	}
	for _, req := range summary.Requests {
		if req.EquivalentTool == nil || *req.EquivalentTool != "Skill" || req.ID == nil || !succeeded[*req.ID] {
			continue
		}
		if req.EquivalentInput == nil || slices.Contains(req.MissingInput, "input.skill") {
			obs.unknownSkillLoad = true
			continue
		}
		var input map[string]any
		if err := strictjson.DecodeOpen(req.EquivalentInput, &input); err != nil {
			return obs, fmt.Errorf("attempt %d Skill request %q: %w", *t.Attempt, *req.ID, err)
		}
		name, ok := input["skill"].(string)
		if !ok || strings.TrimSpace(name) == "" {
			obs.unknownSkillLoad = true
			continue
		}
		obs.loadedSkills = append(obs.loadedSkills, name)
	}
	obs.eventsRead = true
	obs.model = summary.Model
	if (t.ReportedModel == nil && obs.model != "") || (t.ReportedModel != nil && *t.ReportedModel != obs.model) {
		return obs, fmt.Errorf("attempt %d reported model does not match events.jsonl", *t.Attempt)
	}
	obs.adapter = summary.Adapter
	obs.harness = summary.Harness
	if summary.Settings != nil {
		obs.effort = summary.Settings.Effort
		obs.tools = summary.Settings.Tools
		obs.skills = summary.Settings.Skills
		obs.invokedSkills = summary.Settings.InvokedSkills
		obs.permissionMode = summary.Settings.PermissionMode
		if len(summary.Settings.Details) > 0 {
			parsed, err := parseSettingsDetails(summary.Settings.Details)
			if err != nil {
				return obs, fmt.Errorf("attempt %d settings details: %w", *t.Attempt, err)
			}
			if obs.deniedReads == nil {
				obs.deniedReads = parsed.deniedReads
			}
			obs.contextFiles = parsed.contextFiles
			obs.history = parsed.history
		}
	}
	if t.InvokedSkills != nil {
		if obs.invokedSkills != nil && !slices.Equal(*t.InvokedSkills, *obs.invokedSkills) {
			return obs, fmt.Errorf("attempt %d invokedSkills does not match events.jsonl", *t.Attempt)
		}
		obs.invokedSkills = t.InvokedSkills
	}
	if obs.skills == nil && t.LaunchCheckSkills != nil {
		obs.skills = t.LaunchCheckSkills
	}
	if !equalPtr(t.Effort, obs.effort) {
		return obs, fmt.Errorf("attempt %d effort does not match events.jsonl", *t.Attempt)
	}
	if obs.effort != nil && strings.TrimSpace(*obs.effort) == "" {
		obs.effort = nil
	}
	return obs, nil
}

func isBlankOrNullJSON(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null"))
}

func decodeHistory(raw json.RawMessage) (json.RawMessage, error) {
	var v any
	if err := strictjson.DecodeOpen(raw, &v); err != nil {
		return nil, err
	}
	if v == nil {
		return nil, errors.New("must not be null")
	}
	if v == "" {
		return nil, nil
	}
	return json.Marshal(v)
}

func decodeContextFiles(raw json.RawMessage) (json.RawMessage, error) {
	var entries []json.RawMessage
	if err := strictjson.Decode(raw, &entries); err != nil {
		return nil, err
	}
	if len(entries) == 0 {
		return nil, nil
	}
	files := make([]any, len(entries))
	for i, entry := range entries {
		var file struct {
			Path   string  `json:"path"`
			SHA256 *string `json:"sha256,omitempty"`
		}
		if entry[0] == '"' {
			if err := strictjson.Decode(entry, &file.Path); err != nil {
				return nil, fmt.Errorf("entry %d: %w", i, err)
			}
			files[i] = file.Path
		} else {
			if err := strictjson.Decode(entry, &file); err != nil {
				return nil, fmt.Errorf("entry %d: %w", i, err)
			}
			if file.SHA256 != nil && !plan.IsValidSHA256(*file.SHA256) {
				return nil, fmt.Errorf("entry %d has invalid sha256", i)
			}
			files[i] = file
		}
		if strings.TrimSpace(file.Path) == "" || strings.ContainsRune(file.Path, 0) {
			return nil, fmt.Errorf("entry %d needs a nonblank path without NUL", i)
		}
	}
	return json.Marshal(files)
}

func unknownSkills(src, other compareSource, change string) denied.Catalog {
	var catalog denied.Catalog
	if src.batchID == other.batchID || src.plan == nil || other.plan == nil || (change != "skill-availability" && change != "all-skills-availability") {
		return catalog
	}
	catalog.SkillRepoSkills = make(map[string][]string)
	for _, skill := range other.plan.targetsByName[other.eval.Target].Skills {
		path := skill.RealPath
		if _, known := src.plan.skillRepositories[path]; known || slices.Contains(catalog.Skills, path) {
			continue
		}
		catalog.Skills = append(catalog.Skills, path)
		for _, repo := range other.plan.skillRepositories[path] {
			catalog.SkillRepoSkills[repo] = append(catalog.SkillRepoSkills[repo], path)
		}
	}
	if len(catalog.SkillRepoSkills) > 0 {
		catalog.Skills = append(catalog.Skills, slices.Sorted(maps.Keys(src.plan.skillRepositories))...)
		catalog.SkillRepos = slices.Sorted(maps.Keys(catalog.SkillRepoSkills))
	}
	return catalog
}

func buildSideCases(src compareSource, unknown denied.Catalog) (map[string]*sideCaseData, []string, error) {
	byCase := map[string]*sideCaseData{}
	var order []string
	var targetPtr *savedTarget
	if src.plan != nil {
		if t, ok := src.plan.targetsByName[src.eval.Target]; ok {
			tCopy := t
			targetPtr = &tCopy
		}
	}
	for _, t := range src.eval.Trials {
		sc, ok := byCase[t.Case]
		if !ok {
			sc = &sideCaseData{
				target:  targetPtr,
				hasPlan: src.plan != nil,
			}
			if src.plan != nil {
				if c, found := src.plan.casesByRef[t.Case]; found {
					cCopy := c
					sc.savedCase = &cCopy
					sc.tags = slices.Clone(c.Tags)
					sc.caseName = c.Name
				}
			}
			if len(sc.tags) == 0 && len(t.Tags) > 0 {
				sc.tags = slices.Clone(t.Tags)
			}
			if sc.caseName == "" {
				sc.caseName = t.CaseName
			}
			byCase[t.Case] = sc
			order = append(order, t.Case)
		}
		sc.trialIDs = append(sc.trialIDs, t.ID)
		if t.Status == SetAside {
			sc.setAside++
			sc.setAsideTrials = append(sc.setAsideTrials, t)
			continue
		}
		obs, err := observeTrial(src, t, unknown)
		if err != nil {
			return nil, nil, err
		}
		sc.countable = append(sc.countable, observedTrial{trial: t, obs: obs})
	}
	return byCase, order, nil
}

func matchesTags(wanted []string, base, cand *sideCaseData) bool {
	if len(wanted) == 0 {
		return true
	}
	checkList := func(tags []string) bool {
		for _, tag := range tags {
			if slices.Contains(wanted, tag) {
				return true
			}
		}
		return false
	}
	return (base != nil && checkList(base.tags)) || (cand != nil && checkList(cand.tags))
}

func compareSources(baseSrc, candSrc compareSource, opts CompareOptions, includeStats bool, validation summaryValidation) (ComparisonReport, error) {
	baseCases, baseOrder, err := buildSideCases(baseSrc, unknownSkills(baseSrc, candSrc, opts.Change))
	if err != nil {
		return ComparisonReport{}, err
	}
	candCases, candOrder, err := buildSideCases(candSrc, unknownSkills(candSrc, baseSrc, opts.Change))
	if err != nil {
		return ComparisonReport{}, err
	}
	var baseDurations, candDurations map[int]float64
	var launchWarnings []string
	if includeStats {
		var baseLaunchWarn, candLaunchWarn string
		baseDurations, baseLaunchWarn, err = readLaunchDurations(baseSrc.folder, baseSrc.batchID, baseSrc.evaluations)
		if err != nil {
			return ComparisonReport{}, err
		}
		candDurations = baseDurations
		if candSrc.folder != baseSrc.folder {
			candDurations, candLaunchWarn, err = readLaunchDurations(candSrc.folder, candSrc.batchID, candSrc.evaluations)
			if err != nil {
				return ComparisonReport{}, err
			}
		}
		if baseLaunchWarn != "" {
			launchWarnings = append(launchWarnings, baseLaunchWarn)
		}
		if candLaunchWarn != "" && !slices.Contains(launchWarnings, candLaunchWarn) {
			launchWarnings = append(launchWarnings, candLaunchWarn)
		}
	}

	seenCases := map[string]bool{}
	var allCases []string
	for _, ref := range baseOrder {
		if !seenCases[ref] {
			seenCases[ref] = true
			allCases = append(allCases, ref)
		}
	}
	for _, ref := range candOrder {
		if !seenCases[ref] {
			seenCases[ref] = true
			allCases = append(allCases, ref)
		}
	}

	var selectedCases, pairedCases []string
	for _, ref := range allCases {
		b, c := baseCases[ref], candCases[ref]
		if !matchesTags(opts.Tags, b, c) {
			continue
		}
		selectedCases = append(selectedCases, ref)
		if b != nil && c != nil && len(b.countable) > 0 && len(c.countable) > 0 {
			pairedCases = append(pairedCases, ref)
		}
	}

	markSettingsDrift(baseCases, pairedCases)
	markSettingsDrift(candCases, pairedCases)
	if legacy := validation.preContributionCounts; legacy != nil {
		*legacy, err = legacyAvailabilityCounts(opts.Change, baseSrc, candSrc, selectedCases, baseCases, candCases)
		if err != nil {
			return ComparisonReport{}, err
		}
	}
	report := ComparisonReport{
		Change: opts.Change,
		Tags:   slices.Clone(opts.Tags),
		Baseline: ComparisonSide{
			Batch:        baseSrc.batchID,
			EvaluationID: baseSrc.eval.ID,
			Target:       baseSrc.eval.Target,
			Adapter:      baseSrc.eval.Adapter,
			Model:        baseSrc.eval.Model,
		},
		Candidate: ComparisonSide{
			Batch:        candSrc.batchID,
			EvaluationID: candSrc.eval.ID,
			Target:       candSrc.eval.Target,
			Adapter:      candSrc.eval.Adapter,
			Model:        candSrc.eval.Model,
		},
		CompareCommand: formatCompareCommand(baseSrc.eval.ID, candSrc.eval.ID, opts.Change, opts.Tags),
		Counts:         ComparisonCounts{Cases: len(selectedCases)},
		Changed:        []ComparisonFact{},
		Fixed:          []ComparisonFact{},
		Unverifiable:   []string{},
		Cases:          []ComparedCase{},
		Regressions:    []CheckDifference{},
		Gains:          []CheckDifference{},
		Excluded:       []ExcludedPair{},
	}

	changedSeen := map[string]bool{}
	fixedSeen := map[string]bool{}
	unverifiableSeen := map[string]bool{}
	disclosureSeen := map[string]bool{}
	var inputs []comparedCaseInput
	bySuite := map[string][]comparedCaseInput{}
	var contribBaseTotals, contribCandTotals []weightedTotals
	var removedSkills []string
	var baseAuthFailed, candAuthFailed bool
	if isSkillAvailabilityChange(opts.Change) {
		for _, caseRef := range selectedCases {
			if sideAuthorizationFailed(baseCases[caseRef]) {
				baseAuthFailed = true
			}
			if sideAuthorizationFailed(candCases[caseRef]) {
				candAuthFailed = true
			}
		}
		if baseSrc.plan != nil && candSrc.plan != nil {
			bTarget, bOK := baseSrc.plan.targetsByName[baseSrc.eval.Target]
			cTarget, cOK := candSrc.plan.targetsByName[candSrc.eval.Target]
			if bOK && cOK {
				if orient, ok := resolveAvailabilityOrientation(opts.Change, bTarget.Skills, cTarget.Skills); ok {
					removedSkills = orient.removedSkills
				}
			}
		}
	}

	addChanged := func(f ComparisonFact) {
		key := f.Field + "\x00" + f.Case + "\x00" + f.Summary
		if !changedSeen[key] {
			changedSeen[key] = true
			report.Changed = append(report.Changed, f)
		}
	}
	addFixed := func(f ComparisonFact) {
		key := f.Field + "\x00" + f.Case + "\x00" + f.Summary
		if !fixedSeen[key] {
			fixedSeen[key] = true
			report.Fixed = append(report.Fixed, f)
		}
	}
	addUnverifiable := func(note string) {
		if note != "" && !unverifiableSeen[note] {
			unverifiableSeen[note] = true
			report.Unverifiable = append(report.Unverifiable, note)
		}
	}
	addDisclosure := func(note string) {
		if note != "" && !disclosureSeen[note] {
			disclosureSeen[note] = true
			report.Disclosures = append(report.Disclosures, note)
		}
	}

	for _, caseRef := range selectedCases {
		bSide := baseCases[caseRef]
		cSide := candCases[caseRef]
		if bSide == nil {
			report.Excluded = append(report.Excluded, ExcludedPair{
				Case:              caseRef,
				CandidateTrialIDs: slices.Clone(cSide.trialIDs),
				Reasons:           []string{"case is present in candidate only"},
			})
			continue
		}
		if cSide == nil {
			report.Excluded = append(report.Excluded, ExcludedPair{
				Case:             caseRef,
				BaselineTrialIDs: slices.Clone(bSide.trialIDs),
				Reasons:          []string{"case is present in baseline only"},
			})
			continue
		}

		evalResult, err := evaluateCasePair(caseRef, opts.Change, baseSrc, candSrc, bSide, cSide, false)
		if err != nil {
			return ComparisonReport{}, err
		}
		if !validation.preInventory && evalResult.availability != nil {
			evalResult.checkFileInventory(baseSrc, candSrc, bSide, cSide)
		}
		for _, ch := range evalResult.changed {
			ch.Case = caseRef
			addChanged(ch)
		}
		for _, fx := range evalResult.fixed {
			fx.Case = caseRef
			addFixed(fx)
		}
		for _, uv := range evalResult.unverifiable {
			addUnverifiable(uv)
		}
		for _, ds := range evalResult.disclosures {
			addDisclosure(ds)
		}

		if len(evalResult.excludeReasons) > 0 {
			report.Excluded = append(report.Excluded, ExcludedPair{
				Case:                caseRef,
				BaselineTrialIDs:    slices.Clone(bSide.trialIDs),
				CandidateTrialIDs:   slices.Clone(cSide.trialIDs),
				Reasons:             evalResult.excludeReasons,
				controlledExclusion: evalResult.controlledExclusion,
			})
			continue
		}

		comparedChecks, excludedChecks, caseRegressions, caseGains, err := compareCaseChecks(caseRef, baseSrc, candSrc, bSide, cSide, opts.Change, evalResult.availability, addUnverifiable, addFixed)
		if err != nil {
			return ComparisonReport{}, err
		}
		report.Excluded = append(report.Excluded, excludedChecks...)
		if len(comparedChecks) == 0 {
			continue
		}
		inconclusiveNote := evalResult.inconclusiveReason()
		var outcomeGap string
		var indicatorChecks map[string]bool
		if inconclusiveNote == "" && evalResult.availability != nil && !validation.preInventory {
			removed, remaining := availabilitySkillPartitions(*evalResult.availability, bSide.target.Skills, cSide.target.Skills)
			outcomeGap, indicatorChecks = sharedOutcomeGap(comparedChecks, baseSrc.plan.checks[caseRef], removed, remaining)
		}
		for _, cc := range comparedChecks {
			if cc.GraderError != "" {
				inconclusiveNote = cc.GraderError
				break
			}
		}
		if inconclusiveNote != "" {
			for i := range comparedChecks {
				if comparedChecks[i].Status == CompareNotScored || comparedChecks[i].GraderError != "" {
					continue
				}
				comparedChecks[i].Status = CompareInconclusive
				comparedChecks[i].Summary = fmt.Sprintf("%s (%s)", comparedChecks[i].Summary, inconclusiveNote)
			}
			caseRegressions = nil
			caseGains = nil
		} else if outcomeGap != "" {
			for i := range comparedChecks {
				if !indicatorChecks[comparedChecks[i].Check] || comparedChecks[i].Status == CompareNotScored || comparedChecks[i].GraderError != "" {
					continue
				}
				comparedChecks[i].Status = CompareInconclusive
				comparedChecks[i].Summary = fmt.Sprintf("%s (%s)", comparedChecks[i].Summary, outcomeGap)
			}
			caseRegressions = slices.DeleteFunc(caseRegressions, func(d CheckDifference) bool { return indicatorChecks[d.Check] })
			caseGains = slices.DeleteFunc(caseGains, func(d CheckDifference) bool { return indicatorChecks[d.Check] })
		}

		caseInconclusive := inconclusiveNote
		if caseInconclusive == "" {
			caseInconclusive = outcomeGap
		}

		caseName := bSide.caseName
		if caseName == "" {
			caseName = cSide.caseName
		}
		tags := mergeStringSets(bSide.tags, cSide.tags)
		caseStatus := classifyCaseStatus(comparedChecks)

		var caseContrib *CaseContribution
		if isSkillAvailabilityChange(opts.Change) {
			var bTot, cTot weightedTotals
			caseContrib, bTot, cTot = computeCaseContribution(bSide, cSide, comparedChecks, caseInconclusive)
			contribBaseTotals = append(contribBaseTotals, bTot)
			contribCandTotals = append(contribCandTotals, cTot)
		}

		var caseStats stats.CaseComparisonStatistics
		if includeStats {
			comparedCheckSet := make(map[string]bool, len(comparedChecks))
			scoredCheckSet := make(map[string]bool, len(comparedChecks))
			for _, cc := range comparedChecks {
				comparedCheckSet[cc.Check] = true
				if cc.Status != CompareNotScored && cc.GraderError == "" {
					scoredCheckSet[cc.Check] = true
				}
			}
			input := comparedCaseInput{
				baseActivation: summarizeCompareActivation(bSide, comparedCheckSet),
				candActivation: summarizeCompareActivation(cSide, comparedCheckSet),
				baseUsage:      trialUsageForSide(bSide, baseDurations),
				candUsage:      trialUsageForSide(cSide, candDurations),
			}
			statsInconclusive := caseInconclusive
			if isSkillAvailabilityChange(opts.Change) && len(scoredCheckSet) == 0 {
				statsInconclusive = NoComparableScoredChecksReason
			}
			input.pair = stats.CompareCaseInput{
				InconclusiveReason: statsInconclusive,
				Case:               caseRef,
				Tags:               tags,
				Baseline:           sideCaseInput(caseRef, caseName, tags, bSide, scoredCheckSet),
				Candidate:          sideCaseInput(caseRef, caseName, tags, cSide, scoredCheckSet),
			}
			caseStats = stats.ComputeCaseComparison(input.pair)
			if isSkillAvailabilityChange(opts.Change) && len(scoredCheckSet) == 0 {
				noScore := NoComparableScoredChecksReason
				caseStats.Baseline.PassRateReason = &noScore
				caseStats.Baseline.PassAllReason = &noScore
				caseStats.Baseline.PassAnyReason = &noScore
				caseStats.Candidate.PassRateReason = &noScore
				caseStats.Candidate.PassAllReason = &noScore
				caseStats.Candidate.PassAnyReason = &noScore
			}
			inputs = append(inputs, input)
			suite := bSide.savedCase.Suite
			bySuite[suite] = append(bySuite[suite], input)
		}

		report.Cases = append(report.Cases, ComparedCase{
			Case:              caseRef,
			CaseName:          caseName,
			Tags:              tags,
			Status:            caseStatus,
			BaselineTrialIDs:  slices.Clone(bSide.trialIDs),
			CandidateTrialIDs: slices.Clone(cSide.trialIDs),
			Statistics:        caseStats,
			Contribution:      caseContrib,
			Checks:            comparedChecks,
			ExcludedChecks:    excludedChecks,
			Disclosures:       evalResult.caseDisclosures,
		})
		report.Counts.ComparedCases++
		for _, cc := range comparedChecks {
			if cc.Status == CompareNotScored {
				report.Counts.UnscoredChecks++
				continue
			}
			report.Counts.ComparedChecks++
			switch cc.Status {
			case CompareRegression:
				report.Counts.Regressions++
			case CompareGain:
				report.Counts.Gains++
			case CompareUnchanged:
				report.Counts.Unchanged++
			case CompareInconclusive:
				report.Counts.Inconclusive++
			}
		}
		report.Regressions = append(report.Regressions, caseRegressions...)
		report.Gains = append(report.Gains, caseGains...)
	}

	if isSkillAvailabilityChange(opts.Change) {
		report.Contribution = computeReportContribution(report.Cases, contribBaseTotals, contribCandTotals, removedSkills, baseAuthFailed, candAuthFailed)
	}

	if includeStats {
		report.Statistics.ComparisonMetrics = comparisonMetrics(inputs)
		report.Statistics.Suites = make([]SuiteComparisonStatistics, 0, len(bySuite))
		for _, alias := range slices.Sorted(maps.Keys(bySuite)) {
			metrics := report.Statistics.ComparisonMetrics
			if len(bySuite) > 1 {
				metrics = comparisonMetrics(bySuite[alias])
			}
			report.Statistics.Suites = append(report.Statistics.Suites, SuiteComparisonStatistics{Suite: alias, ComparisonMetrics: metrics})
		}
	}
	report.Warnings = launchWarnings
	report.Counts.ExcludedPairs = len(report.Excluded)
	return report, nil
}

type casePairCheck struct {
	changed               []ComparisonFact
	fixed                 []ComparisonFact
	unverifiable          []string
	disclosures           []string
	caseDisclosures       []string
	excludeReasons        []string
	controlledExclusion   bool
	originalSkillReadNote string
	absenceUnverifiedNote string
	availability          *availabilityOrientation
}

func (c casePairCheck) inconclusiveReason() string {
	switch {
	case c.originalSkillReadNote != "" && c.absenceUnverifiedNote != "":
		return c.originalSkillReadNote + "; " + c.absenceUnverifiedNote
	case c.originalSkillReadNote != "":
		return c.originalSkillReadNote
	default:
		return c.absenceUnverifiedNote
	}
}

func evaluateCasePair(caseRef, change string, baseSrc, candSrc compareSource, bSide, cSide *sideCaseData, legacy bool) (casePairCheck, error) {
	var res casePairCheck
	controlled := change != "full-configuration"
	addExclusion := func(reason string) {
		if !slices.Contains(res.excludeReasons, reason) {
			res.excludeReasons = append(res.excludeReasons, reason)
		}
	}
	addControlledExclusion := func(reason string) {
		res.controlledExclusion = true
		addExclusion(reason)
	}

	if !bSide.hasPlan || !cSide.hasPlan || bSide.savedCase == nil || cSide.savedCase == nil || bSide.target == nil || cSide.target == nil {
		addExclusion("saved plan.json is missing or incomplete on one or both evaluations, so check versions and settings can't be verified")
		return res, nil
	}

	if bSide.setAside > 0 {
		res.unverifiable = append(res.unverifiable, fmt.Sprintf("baseline had %d set-aside trial(s) for %s (not counted)", bSide.setAside, caseRef))
	}
	if cSide.setAside > 0 {
		res.unverifiable = append(res.unverifiable, fmt.Sprintf("candidate had %d set-aside trial(s) for %s (not counted)", cSide.setAside, caseRef))
	}
	if len(bSide.countable) == 0 {
		addExclusion("baseline has no countable trials for this case (all trials were set aside)")
	}
	if len(cSide.countable) == 0 {
		addExclusion("candidate has no countable trials for this case (all trials were set aside)")
	}
	if len(bSide.countable) == 0 || len(cSide.countable) == 0 {
		return res, nil
	}

	checkModel(change, controlled, baseSrc, candSrc, bSide, cSide, &res, addControlledExclusion)
	checkHarnessAndAdapter(change, controlled, baseSrc, candSrc, bSide, cSide, &res, addControlledExclusion)
	checkEffort(change, controlled, bSide, cSide, &res, addControlledExclusion)
	checkToolsAndPermissions(change, controlled, legacy, bSide, cSide, &res, addControlledExclusion)
	checkTurnLimit(change, controlled, bSide, cSide, &res, addControlledExclusion)
	checkAttemptTimeout(caseRef, controlled, baseSrc.plan, candSrc.plan, bSide, cSide, &res, addControlledExclusion)
	if !legacy {
		checkSkills(caseRef, change, controlled, baseSrc.eval.Adapter, candSrc.eval.Adapter, bSide, cSide, &res, addControlledExclusion)
	}
	checkWithoutSkillOriginalReads(caseRef, change, bSide, cSide, &res)
	checkContextFiles(change, controlled, bSide, cSide, &res, addControlledExclusion)
	checkAgents(change, controlled, bSide, cSide, &res, addControlledExclusion)
	checkFakes(caseRef, change, controlled, baseSrc.plan.fakesFor(caseRef), candSrc.plan.fakesFor(caseRef), &res, addControlledExclusion)
	checkSanitizeGitHistory(caseRef, controlled, baseSrc.plan.sanitizesGitHistory(caseRef), candSrc.plan.sanitizesGitHistory(caseRef), &res, addControlledExclusion)
	checkDeniedReads(caseRef, bSide, cSide, &res)
	checkHistory(caseRef, change, controlled, bSide, cSide, &res, addControlledExclusion)
	if err := checkCaseInputs(caseRef, change, baseSrc, candSrc, legacy, controlled, bSide, cSide, &res, addExclusion, addControlledExclusion); err != nil {
		return res, err
	}

	return res, nil
}

func checkModel(change string, controlled bool, baseSrc, candSrc compareSource, bSide, cSide *sideCaseData, res *casePairCheck, exclude func(string)) {
	checkSide := func(label string, trials []observedTrial) ([]string, int) {
		var models []string
		missingModel := 0
		setupErrors := 0
		adapterErrors := 0
		for _, ot := range trials {
			t := ot.trial
			switch {
			case t.Status == SetupError:
				setupErrors++
				continue
			case t.AdapterFailed || t.Status == AdapterError:
				adapterErrors++
				continue
			case ot.obs.model == "":
				missingModel++
				continue
			}
			if !slices.Contains(models, ot.obs.model) {
				models = append(models, ot.obs.model)
			}
		}
		slices.Sort(models)
		if setupErrors > 0 {
			msg := fmt.Sprintf("%s had %d trial(s) with a setup error", label, setupErrors)
			if controlled {
				exclude(msg + "; a setup-error trial can't support a controlled comparison")
			} else {
				res.unverifiable = append(res.unverifiable, msg)
			}
		}
		if adapterErrors > 0 {
			msg := fmt.Sprintf("%s had %d trial(s) with an adapter error", label, adapterErrors)
			if controlled {
				exclude(msg + "; an adapter-error trial can't support a controlled comparison")
			} else {
				res.unverifiable = append(res.unverifiable, msg)
			}
		}
		if missingModel > 0 {
			if controlled {
				exclude(fmt.Sprintf("%s has a trial with no reported model; a trial with no reported model can't support a controlled comparison", label))
			} else {
				res.unverifiable = append(res.unverifiable, fmt.Sprintf("%s had a trial with no reported model", label))
			}
		}
		if len(models) > 1 {
			msg := fmt.Sprintf("%s reported multiple models (%s)", label, strings.Join(models, ", "))
			if controlled {
				exclude(msg)
			} else {
				res.unverifiable = append(res.unverifiable, msg)
			}
		}
		return models, missingModel + setupErrors + adapterErrors
	}

	bModels, bMissing := checkSide("baseline", bSide.countable)
	cModels, cMissing := checkSide("candidate", cSide.countable)

	bModel := baseSrc.eval.Model
	if len(bModels) == 1 {
		bModel = bModels[0]
	}
	cModel := candSrc.eval.Model
	if len(cModels) == 1 {
		cModel = cModels[0]
	}

	if bModel != cModel || baseSrc.eval.Model != candSrc.eval.Model {
		summary := fmt.Sprintf("model changed from %q to %q", bModel, cModel)
		if bModel == cModel {
			summary = fmt.Sprintf("planned model changed from %q to %q (both reported %q)", baseSrc.eval.Model, candSrc.eval.Model, bModel)
		}
		res.changed = append(res.changed, ComparisonFact{
			Field:     "model",
			Summary:   summary,
			Baseline:  baseSrc.eval.Model,
			Candidate: candSrc.eval.Model,
		})
		if change != "model" && change != "full-configuration" {
			exclude(fmt.Sprintf("%s, which isn't allowed by %q", summary, change))
		}
	} else if bMissing+cMissing == 0 && len(bModels) == 1 && len(cModels) == 1 {
		res.fixed = append(res.fixed, ComparisonFact{
			Field:     "model",
			Summary:   fmt.Sprintf("model stayed %q", bModel),
			Baseline:  bModel,
			Candidate: cModel,
		})
		res.unverifiable = append(res.unverifiable, fmt.Sprintf("both evaluations reported model %q; the provider could have changed what is behind it", bModel))
	}
}

func checkHarnessAndAdapter(change string, controlled bool, baseSrc, candSrc compareSource, bSide, cSide *sideCaseData, res *casePairCheck, exclude func(string)) {
	bAdapters, bHarnesses, bEventsOK := collectVersions(bSide.countable)
	cAdapters, cHarnesses, cEventsOK := collectVersions(cSide.countable)

	if baseSrc.eval.Adapter != candSrc.eval.Adapter {
		res.changed = append(res.changed, ComparisonFact{
			Field:     "adapter",
			Summary:   fmt.Sprintf("adapter changed from %q to %q", baseSrc.eval.Adapter, candSrc.eval.Adapter),
			Baseline:  baseSrc.eval.Adapter,
			Candidate: candSrc.eval.Adapter,
		})
		if change != "harness" && change != "full-configuration" {
			exclude(fmt.Sprintf("adapter changed from %q to %q, which isn't allowed by %q", baseSrc.eval.Adapter, candSrc.eval.Adapter, change))
		}
	} else {
		res.fixed = append(res.fixed, ComparisonFact{
			Field:     "adapter",
			Summary:   fmt.Sprintf("adapter stayed %q", baseSrc.eval.Adapter),
			Baseline:  baseSrc.eval.Adapter,
			Candidate: candSrc.eval.Adapter,
		})
	}

	if !bEventsOK || !cEventsOK {
		msg := "adapter or harness events.jsonl wasn't available for all trials, so observed settings can't be verified"
		res.unverifiable = append(res.unverifiable, msg)
		if controlled {
			exclude(msg)
		}
		return
	}
	checkVersions := func(field, label string, b, c []adapter.Version, varied bool) {
		fact := ComparisonFact{Field: field, Baseline: b, Candidate: c}
		switch {
		case varied:
			fact.Summary = fmt.Sprintf("%s varied across trials in the selection (this case: baseline %q; candidate %q)", label, b, c)
		case b[0] != c[0]:
			fact.Summary = fmt.Sprintf("%s changed from %q to %q", label, b[0], c[0])
		default:
			fact.Summary = fmt.Sprintf("%s stayed %q version %q", label, b[0].Name, b[0].Version)
			res.fixed = append(res.fixed, fact)
			return
		}
		res.changed = append(res.changed, fact)
		if controlled && change != "harness" {
			exclude(fmt.Sprintf("%s, which isn't allowed by %q", fact.Summary, change))
		}
	}
	checkVersions("adapterVersion", "adapter version", bAdapters, cAdapters, bSide.drift.adapter || cSide.drift.adapter)
	checkVersions("harness", "harness", bHarnesses, cHarnesses, bSide.drift.harness || cSide.drift.harness)
}

func collectVersions(trials []observedTrial) (adapters, harnesses []adapter.Version, allRead bool) {
	for _, ot := range trials {
		o := ot.obs
		if !o.eventsRead || o.adapter.Name == "" || o.adapter.Version == "" || o.harness.Name == "" || o.harness.Version == "" {
			return nil, nil, false
		}
		adapters = append(adapters, o.adapter)
		harnesses = append(harnesses, o.harness)
	}
	return slices.Compact(adapters), slices.Compact(harnesses), len(trials) > 0
}

func checkEffort(change string, controlled bool, bSide, cSide *sideCaseData, res *casePairCheck, exclude func(string)) {
	bPlanned, cPlanned := bSide.target.Effort, cSide.target.Effort
	pick := func(o trialObservation) *string { return o.effort }
	b := collectObservedStrings(bSide.countable, pick)
	c := collectObservedStrings(cSide.countable, pick)
	if !b.known || !c.known || b.inconsistent || c.inconsistent || bSide.drift.effort || cSide.drift.effort {
		msg := fmt.Sprintf("%s: effort was missing or varied across trials in the selection (baseline planned %q, reported %q; candidate planned %q, reported %q)", bSide.savedCase.ref(), bPlanned, b.values, cPlanned, c.values)
		res.unverifiable = append(res.unverifiable, msg)
		if controlled {
			exclude(msg)
		}
		if bPlanned == cPlanned && slices.Equal(b.values, c.values) {
			return
		}
	}
	if bPlanned != cPlanned || !slices.Equal(b.values, c.values) {
		summary := fmt.Sprintf("effort differed (baseline planned %q, reported %q; candidate planned %q, reported %q)", bPlanned, b.values, cPlanned, c.values)
		res.changed = append(res.changed, ComparisonFact{Field: "effort", Summary: summary, Baseline: b.values, Candidate: c.values})
		if controlled {
			exclude(fmt.Sprintf("%s, which isn't allowed by %q", summary, change))
		}
		return
	}
	res.fixed = append(res.fixed, ComparisonFact{Field: "effort", Summary: fmt.Sprintf("reported effort stayed %q", b.values[0]), Baseline: b.values[0], Candidate: c.values[0]})
}

type observedSet struct {
	values       []string
	known        bool
	inconsistent bool
}

func checkToolsAndPermissions(change string, controlled, legacy bool, bSide, cSide *sideCaseData, res *casePairCheck, exclude func(string)) {
	bTools := collectObservedStringSets(bSide.countable, func(o trialObservation) *[]string { return o.tools })
	cTools := collectObservedStringSets(cSide.countable, func(o trialObservation) *[]string { return o.tools })
	switch {
	case bTools.inconsistent || cTools.inconsistent:
		summary := fmt.Sprintf("tools differed across trials of the same evaluation (baseline [%s]; candidate [%s])", strings.Join(bTools.values, ", "), strings.Join(cTools.values, ", "))
		res.changed = append(res.changed, ComparisonFact{
			Field:     "tools",
			Summary:   summary,
			Baseline:  bTools.values,
			Candidate: cTools.values,
		})
		if change != "harness" && change != "full-configuration" {
			exclude(fmt.Sprintf("%s, which isn't allowed by %q", summary, change))
		}
	case bTools.known && cTools.known:
		if !slices.Equal(bTools.values, cTools.values) {
			res.changed = append(res.changed, ComparisonFact{
				Field:     "tools",
				Summary:   fmt.Sprintf("tools changed from [%s] to [%s]", strings.Join(bTools.values, ", "), strings.Join(cTools.values, ", ")),
				Baseline:  bTools.values,
				Candidate: cTools.values,
			})
			if !legacy && isSkillAvailabilityChange(change) && skillsOnlyDifferBySkillTool(bSide.target.Skills, cSide.target.Skills, bTools.values, cTools.values) {
				note := "Skill tool was offered only on the side with staged skills; this difference is disclosed and does not exclude the comparison"
				res.disclosures = append(res.disclosures, note)
				res.caseDisclosures = append(res.caseDisclosures, note)
			} else if change != "harness" && change != "full-configuration" {
				exclude(fmt.Sprintf("tools changed from [%s] to [%s], which isn't allowed by %q", strings.Join(bTools.values, ", "), strings.Join(cTools.values, ", "), change))
			}
		} else {
			res.fixed = append(res.fixed, ComparisonFact{
				Field:     "tools",
				Summary:   fmt.Sprintf("tools stayed [%s]", strings.Join(bTools.values, ", ")),
				Baseline:  bTools.values,
				Candidate: cTools.values,
			})
		}
	case bTools.known != cTools.known:
		msg := "tools were reported on only one evaluation, so tool equality can't be verified"
		res.unverifiable = append(res.unverifiable, msg)
		if change != "harness" && change != "full-configuration" {
			exclude(msg)
		}
	default:
		res.unverifiable = append(res.unverifiable, "tools weren't reported on either evaluation")
	}

	bPerms := collectObservedStrings(bSide.countable, func(o trialObservation) *string { return o.permissionMode })
	cPerms := collectObservedStrings(cSide.countable, func(o trialObservation) *string { return o.permissionMode })
	switch {
	case bPerms.inconsistent || cPerms.inconsistent:
		bStr, cStr := strings.Join(bPerms.values, ", "), strings.Join(cPerms.values, ", ")
		summary := fmt.Sprintf("permission mode differed across trials of the same evaluation (baseline %q; candidate %q)", bStr, cStr)
		res.changed = append(res.changed, ComparisonFact{
			Field:     "permissionMode",
			Summary:   summary,
			Baseline:  bStr,
			Candidate: cStr,
		})
		if change != "harness" && change != "full-configuration" {
			exclude(fmt.Sprintf("%s, which isn't allowed by %q", summary, change))
		}
	case bPerms.known && cPerms.known:
		if !slices.Equal(bPerms.values, cPerms.values) {
			bStr, cStr := strings.Join(bPerms.values, ", "), strings.Join(cPerms.values, ", ")
			res.changed = append(res.changed, ComparisonFact{
				Field:     "permissionMode",
				Summary:   fmt.Sprintf("permission mode changed from %q to %q", bStr, cStr),
				Baseline:  bStr,
				Candidate: cStr,
			})
			if change != "harness" && change != "full-configuration" {
				exclude(fmt.Sprintf("permission mode changed from %q to %q, which isn't allowed by %q", bStr, cStr, change))
			}
		} else if len(bPerms.values) == 1 {
			res.fixed = append(res.fixed, ComparisonFact{
				Field:     "permissionMode",
				Summary:   fmt.Sprintf("permission mode stayed %q", bPerms.values[0]),
				Baseline:  bPerms.values[0],
				Candidate: cPerms.values[0],
			})
		}
	case bPerms.known != cPerms.known:
		msg := "permission mode was reported on only one evaluation, so permission mode equality can't be verified"
		res.unverifiable = append(res.unverifiable, msg)
		if change != "harness" && change != "full-configuration" {
			exclude(msg)
		}
	default:
		res.unverifiable = append(res.unverifiable, "permission mode wasn't reported on either evaluation")
	}
}

func normalizeStringList(items []string) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		if !slices.Contains(out, item) {
			out = append(out, item)
		}
	}
	slices.Sort(out)
	return out
}

func collectObservedStringSets(trials []observedTrial, pick func(trialObservation) *[]string) observedSet {
	if len(trials) == 0 {
		return observedSet{}
	}
	var union []string
	var first []string
	sawPresent := false
	sawMissing := false
	inconsistent := false
	for _, ot := range trials {
		o := ot.obs
		if !o.eventsRead {
			sawMissing = true
			continue
		}
		list := pick(o)
		if list == nil {
			sawMissing = true
			continue
		}
		cur := normalizeStringList(*list)
		if !sawPresent {
			first = cur
			sawPresent = true
		} else if !slices.Equal(first, cur) {
			inconsistent = true
		}
		for _, item := range cur {
			if !slices.Contains(union, item) {
				union = append(union, item)
			}
		}
	}
	if !sawPresent {
		return observedSet{}
	}
	if sawMissing {
		inconsistent = true
	}
	slices.Sort(union)
	return observedSet{values: union, known: true, inconsistent: inconsistent}
}

func collectObservedStrings(trials []observedTrial, pick func(trialObservation) *string) observedSet {
	if len(trials) == 0 {
		return observedSet{}
	}
	var set []string
	sawPresent := false
	sawMissing := false
	for _, ot := range trials {
		o := ot.obs
		if !o.eventsRead {
			sawMissing = true
			continue
		}
		val := pick(o)
		if val == nil {
			sawMissing = true
			continue
		}
		sawPresent = true
		if !slices.Contains(set, *val) {
			set = append(set, *val)
		}
	}
	if !sawPresent {
		return observedSet{}
	}
	slices.Sort(set)
	return observedSet{values: set, known: true, inconsistent: sawMissing || len(set) > 1}
}

func checkTurnLimit(change string, controlled bool, bSide, cSide *sideCaseData, res *casePairCheck, exclude func(string)) {
	bVal, cVal := "", ""
	if bSide.target.TurnLimit != nil {
		bVal = *bSide.target.TurnLimit
	}
	if cSide.target.TurnLimit != nil {
		cVal = *cSide.target.TurnLimit
	}
	if bVal != cVal {
		res.changed = append(res.changed, ComparisonFact{
			Field:     "turnLimit",
			Summary:   fmt.Sprintf("turnLimit changed from %q to %q", bVal, cVal),
			Baseline:  bVal,
			Candidate: cVal,
		})
		if change != "harness" && change != "full-configuration" {
			exclude(fmt.Sprintf("turnLimit changed from %q to %q, which isn't allowed by %q", bVal, cVal, change))
		}
	}
}

func checkAttemptTimeout(caseRef string, controlled bool, basePlan, candPlan *savedPlan, bSide, cSide *sideCaseData, res *casePairCheck, excludeControlled func(string)) {
	bTimeout := basePlan.timeoutSecondsFor(*bSide.savedCase)
	cTimeout := candPlan.timeoutSecondsFor(*cSide.savedCase)
	if bTimeout != cTimeout {
		summary := fmt.Sprintf("case %s attempt time limit changed from %ds to %ds", caseRef, bTimeout, cTimeout)
		recordControlledChange(res, controlled, excludeControlled, ComparisonFact{
			Field:     "attemptTimeout",
			Summary:   summary,
			Baseline:  bTimeout,
			Candidate: cTimeout,
			Case:      caseRef,
		})
	}
}

type skillSnapshot struct {
	Name     string   `json:"name"`
	SHA256   string   `json:"sha256"`
	Use      string   `json:"use,omitempty"`
	Included []string `json:"included"`
	LeftOut  []string `json:"leftOut"`
}

func skillMap(skills []savedSkill) map[string]skillSnapshot {
	out := make(map[string]skillSnapshot, len(skills))
	for _, s := range skills {
		out[s.Name] = skillSnapshot{
			Name:     s.Name,
			SHA256:   s.SHA256,
			Use:      s.Use,
			Included: slices.Clone(s.Included),
			LeftOut:  slices.Clone(s.LeftOut),
		}
	}
	return out
}

func skillSnapshotEqual(a, b skillSnapshot) bool {
	return a.Name == b.Name &&
		a.SHA256 == b.SHA256 &&
		a.Use == b.Use &&
		slices.Equal(a.Included, b.Included) &&
		slices.Equal(a.LeftOut, b.LeftOut)
}

func diffNamedSnapshots[T any](bMap, cMap map[string]T, eq func(T, T) bool) (added, removed, revised []string) {
	allNames := map[string]bool{}
	for name := range bMap {
		allNames[name] = true
	}
	for name := range cMap {
		allNames[name] = true
	}
	for _, name := range slices.Sorted(maps.Keys(allNames)) {
		bItem, inB := bMap[name]
		cItem, inC := cMap[name]
		switch {
		case inB && !inC:
			removed = append(removed, name)
		case !inB && inC:
			added = append(added, name)
		case !eq(bItem, cItem):
			revised = append(revised, name)
		}
	}
	return added, removed, revised
}

func checkSkills(caseRef, change string, controlled bool, baseAdapter, candAdapter string, bSide, cSide *sideCaseData, res *casePairCheck, exclude func(string)) {
	bMap := skillMap(bSide.target.Skills)
	cMap := skillMap(cSide.target.Skills)

	added, removed, revised := diffNamedSnapshots(bMap, cMap, skillSnapshotEqual)

	bObs := collectObservedStringSets(bSide.countable, func(o trialObservation) *[]string { return o.skills })
	cObs := collectObservedStringSets(cSide.countable, func(o trialObservation) *[]string { return o.skills })
	if bObs.inconsistent || cObs.inconsistent {
		summary := fmt.Sprintf("observed skills differed across trials of the same evaluation (baseline [%s]; candidate [%s])", strings.Join(bObs.values, ", "), strings.Join(cObs.values, ", "))
		res.changed = append(res.changed, ComparisonFact{
			Field:     "skills",
			Summary:   summary,
			Baseline:  sortedSkillSnapshots(bMap),
			Candidate: sortedSkillSnapshots(cMap),
		})
		if controlled {
			exclude(fmt.Sprintf("%s, which isn't allowed by %q", summary, change))
		}
		return
	}
	if bObs.known != cObs.known {
		msg := "observed skills were reported on only one evaluation"
		res.unverifiable = append(res.unverifiable, msg)
		if change != "full-configuration" && change != "context-delivery" && change != "harness" && !isSkillAvailabilityChange(change) && controlled {
			exclude(msg)
		}
	}
	obsDiff := bObs.known && cObs.known && !slices.Equal(bObs.values, cObs.values)
	var obsAdded, obsRemoved []string
	if obsDiff {
		for _, s := range cObs.values {
			if !slices.Contains(bObs.values, s) {
				obsAdded = append(obsAdded, s)
			}
		}
		for _, s := range bObs.values {
			if !slices.Contains(cObs.values, s) {
				obsRemoved = append(obsRemoved, s)
			}
		}
	}

	planDiff := len(added) > 0 || len(removed) > 0 || len(revised) > 0
	if !planDiff && !obsDiff {
		if len(bMap) > 0 {
			res.fixed = append(res.fixed, ComparisonFact{
				Field:     "skills",
				Summary:   fmt.Sprintf("skills stayed fixed (%s)", strings.Join(slices.Sorted(maps.Keys(bMap)), ", ")),
				Baseline:  sortedSkillSnapshots(bMap),
				Candidate: sortedSkillSnapshots(cMap),
			})
		} else {
			res.fixed = append(res.fixed, ComparisonFact{
				Field:   "skills",
				Summary: "skills stayed fixed (none)",
			})
		}
		if isSkillAvailabilityChange(change) {
			exclude(fmt.Sprintf("%q requires skills to differ between baseline and candidate, but skills stayed fixed", change))
		}
		return
	}

	var parts []string
	if len(added) > 0 {
		parts = append(parts, "added: "+strings.Join(added, ", "))
	}
	if len(removed) > 0 {
		parts = append(parts, "removed: "+strings.Join(removed, ", "))
	}
	for _, name := range revised {
		before, after := bMap[name], cMap[name]
		parts = append(parts, fmt.Sprintf("revised: %s (sha256 %s -> %s; staged %q -> %q; left out %q -> %q; use %q -> %q)",
			name, before.SHA256, after.SHA256, before.Included, after.Included, before.LeftOut, after.LeftOut, before.Use, after.Use))
	}
	if obsDiff {
		parts = append(parts, fmt.Sprintf("observed skills changed from [%s] to [%s]", strings.Join(bObs.values, ", "), strings.Join(cObs.values, ", ")))
	}
	summary := "skills changed (" + strings.Join(parts, "; ") + ")"
	res.changed = append(res.changed, ComparisonFact{
		Field:     "skills",
		Summary:   summary,
		Baseline:  sortedSkillSnapshots(bMap),
		Candidate: sortedSkillSnapshots(cMap),
	})

	switch change {
	case "full-configuration", "context-delivery":
		return
	case "skill-revision":
		if len(added) > 0 || len(removed) > 0 || len(obsAdded) > 0 || len(obsRemoved) > 0 {
			exclude(fmt.Sprintf("%s; adding or removing a skill isn't allowed by %q", summary, change))
		}
	case "skill-availability":
		if len(obsAdded) == 1 && (len(added) != 1 || !skillObservedForAdapter(obsAdded, cSide.target.Skills, added[0], candAdapter)) ||
			len(obsRemoved) == 1 && (len(removed) != 1 || !skillObservedForAdapter(obsRemoved, bSide.target.Skills, removed[0], baseAdapter)) {
			exclude(summary + "; observed skill change does not match the planned addition or removal")
		}
		if len(revised) > 0 {
			exclude(fmt.Sprintf("%s; revising an existing skill isn't allowed by %q", summary, change))
		}
		if len(added)+len(removed) > 1 || len(obsAdded)+len(obsRemoved) > 1 {
			exclude(fmt.Sprintf("%s; changing more than one skill's availability isn't allowed by %q", summary, change))
		}
		if len(added) == 1 {
			if bObs.known && skillOrDuplicateObservedForAdapter(bObs.values, cSide.target.Skills, added[0], baseAdapter) {
				exclude(fmt.Sprintf("%s; skill %q was already observed on baseline", summary, added[0]))
			}
			if cObs.known && !skillObservedForAdapter(cObs.values, cSide.target.Skills, added[0], candAdapter) {
				exclude(fmt.Sprintf("%s; skill %q was not observed on candidate", summary, added[0]))
			}
		}
		if len(removed) == 1 {
			if cObs.known && skillOrDuplicateObservedForAdapter(cObs.values, bSide.target.Skills, removed[0], candAdapter) {
				exclude(fmt.Sprintf("%s; skill %q was still observed on candidate", summary, removed[0]))
			}
			if bObs.known && !skillObservedForAdapter(bObs.values, bSide.target.Skills, removed[0], baseAdapter) {
				exclude(fmt.Sprintf("%s; skill %q was not observed on baseline", summary, removed[0]))
			}
		}
	case "all-skills-availability":
		if len(bMap) > 0 && len(cMap) > 0 {
			exclude(fmt.Sprintf("%s; %q requires all skills on one side and none on the other", summary, change))
		}
		checkAllSkillsAvailability := func(withoutLabel, withoutAdapter string, withoutObs observedSet, withLabel, withAdapter string, withObs observedSet, withSkills []savedSkill, expectedDiff, otherDiff []string) {
			if withoutObs.known {
				for _, sk := range withSkills {
					if skillOrDuplicateObservedForAdapter(withoutObs.values, withSkills, sk.Name, withoutAdapter) {
						exclude(fmt.Sprintf("%s; %q requires no skills on %s, but skill %q was still observed", summary, change, withoutLabel, sk.Name))
						return
					}
				}
				if withoutAdapter == claudecode.Name {
					for _, entry := range withoutObs.values {
						if strings.HasPrefix(entry, "s:") {
							exclude(fmt.Sprintf("%s; %q requires no staged skills on %s, but observed [%s]", summary, change, withoutLabel, strings.Join(withoutObs.values, ", ")))
							return
						}
					}
					if len(otherDiff) > 0 {
						exclude(fmt.Sprintf("%s; observed skill change does not match %q", summary, change))
						return
					}
					for _, entry := range expectedDiff {
						matched := false
						for _, sk := range withSkills {
							if skillObservedForAdapter([]string{entry}, withSkills, sk.Name, withoutAdapter) {
								matched = true
								break
							}
						}
						if !matched {
							exclude(fmt.Sprintf("%s; observed skill %q does not match any planned skill", summary, entry))
							return
						}
					}
				} else if len(withoutObs.values) > 0 {
					exclude(fmt.Sprintf("%s; %q requires no skills on %s, but observed [%s]", summary, change, withoutLabel, strings.Join(withoutObs.values, ", ")))
					return
				}
			}
			if withObs.known {
				for _, sk := range withSkills {
					if !skillObservedForAdapter(withObs.values, withSkills, sk.Name, withAdapter) {
						exclude(fmt.Sprintf("%s; %q requires skill %q on %s, but it was not observed", summary, change, sk.Name, withLabel))
						return
					}
				}
				if withAdapter != claudecode.Name {
					for _, entry := range withObs.values {
						matched := false
						for _, sk := range withSkills {
							if skillObservedForAdapter([]string{entry}, withSkills, sk.Name, withAdapter) {
								matched = true
								break
							}
						}
						if !matched {
							exclude(fmt.Sprintf("%s; observed skill %q on %s does not match any planned skill", summary, entry, withLabel))
							return
						}
					}
				}
			}
		}
		if len(bMap) == 0 && len(cMap) > 0 {
			checkAllSkillsAvailability("baseline", baseAdapter, bObs, "candidate", candAdapter, cObs, cSide.target.Skills, obsAdded, obsRemoved)
		} else if len(cMap) == 0 && len(bMap) > 0 {
			checkAllSkillsAvailability("candidate", candAdapter, cObs, "baseline", baseAdapter, bObs, bSide.target.Skills, obsRemoved, obsAdded)
		} else if bObs.known && cObs.known && len(bObs.values) > 0 && len(cObs.values) > 0 {
			exclude(fmt.Sprintf("%s; %q requires all skills on one side and none on the other", summary, change))
		}
	default:
		if controlled {
			exclude(fmt.Sprintf("%s, which isn't allowed by %q", summary, change))
		}
	}
	if !isSkillAvailabilityChange(change) {
		return
	}
	orient, ok := resolveAvailabilityOrientation(change, bSide.target.Skills, cSide.target.Skills)
	if !ok {
		exclude(fmt.Sprintf("%q requires a planned skill removal on exactly one side", change))
		return
	}
	res.availability = &orient
	withoutObs, withoutLabel := bObs, "baseline"
	withObs, withLabel := cObs, "candidate"
	without, with, adapterName := bSide, cSide, baseAdapter
	if !orient.withoutIsBaseline {
		withoutObs, withoutLabel = cObs, "candidate"
		withObs, withLabel = bObs, "baseline"
		without, with, adapterName = cSide, bSide, candAdapter
	}
	for _, skill := range with.target.Skills {
		if !slices.Contains(orient.removedSkills, skill.Name) {
			continue
		}
		for _, retained := range without.target.Skills {
			if retained.RealPath == skill.RealPath || retained.SHA256 == skill.SHA256 {
				exclude(fmt.Sprintf("%s retained a copy of skill %q as %q", withoutLabel, skill.Name, retained.Name))
			}
		}
		for _, trial := range without.countable {
			if trial.obs.unknownSkillLoad {
				exclude(fmt.Sprintf("%s successfully loaded an unidentified skill", withoutLabel))
			} else if skillOrDuplicateObservedForAdapter(trial.obs.loadedSkills, with.target.Skills, skill.Name, adapterName) {
				exclude(fmt.Sprintf("%s successfully loaded removed skill %q", withoutLabel, skill.Name))
			}
		}
	}
	var note string
	switch {
	case !withoutObs.known:
		note = fmt.Sprintf("contribution is inconclusive for %s: skill absence could not be verified on %s because observed skills were not reported", caseRef, withoutLabel)
	case !withObs.known:
		note = fmt.Sprintf("contribution is inconclusive for %s: skill availability could not be verified on %s because observed skills were not reported", caseRef, withLabel)
	default:
		return
	}
	res.absenceUnverifiedNote = note
	res.unverifiable = append(res.unverifiable, note)
	res.disclosures = append(res.disclosures, note)
	res.caseDisclosures = append(res.caseDisclosures, note)
}

func sortedSkillSnapshots(m map[string]skillSnapshot) []skillSnapshot {
	out := make([]skillSnapshot, 0, len(m))
	for _, k := range slices.Sorted(maps.Keys(m)) {
		out = append(out, m[k])
	}
	return out
}

func checkWithoutSkillOriginalReads(caseRef, change string, bSide, cSide *sideCaseData, res *casePairCheck) {
	if change != "skill-availability" && change != "all-skills-availability" {
		return
	}
	bNames := map[string]bool{}
	for _, s := range bSide.target.Skills {
		bNames[s.Name] = true
	}
	cNames := map[string]bool{}
	for _, s := range cSide.target.Skills {
		cNames[s.Name] = true
	}
	checkSide := func(label string, side *sideCaseData, missing []savedSkill) {
		if len(missing) == 0 {
			return
		}
		var paths []string
		byPath := map[string]savedSkill{}
		for _, sk := range missing {
			if sk.RealPath != "" && !slices.Contains(paths, sk.RealPath) {
				paths = append(paths, sk.RealPath)
				byPath[sk.RealPath] = sk
			}
		}
		if len(paths) == 0 {
			return
		}
		var readSkills []string
		for _, ot := range side.countable {
			hitPaths := recordedOriginalSkills(slices.Concat(ot.trial.OriginalSkillReads, ot.obs.originalSkillReads), paths)
			for _, hp := range hitPaths {
				sk := byPath[hp]
				desc := fmt.Sprintf("%q (%s)", sk.Name, hp)
				if !slices.Contains(readSkills, desc) {
					readSkills = append(readSkills, desc)
				}
			}
		}
		if len(readSkills) == 0 {
			return
		}
		note := fmt.Sprintf("contribution is inconclusive for %s: a %s trial meant to run without original skill %s read or may have read it", caseRef, label, strings.Join(readSkills, ", "))
		res.unverifiable = append(res.unverifiable, note)
		res.disclosures = append(res.disclosures, note)
		res.caseDisclosures = append(res.caseDisclosures, note)
		if res.originalSkillReadNote == "" {
			res.originalSkillReadNote = note
		} else {
			res.originalSkillReadNote += "; " + note
		}
	}
	var absentOnBase, absentOnCand []savedSkill
	for _, s := range cSide.target.Skills {
		if !bNames[s.Name] {
			absentOnBase = append(absentOnBase, s)
		}
	}
	for _, s := range bSide.target.Skills {
		if !cNames[s.Name] {
			absentOnCand = append(absentOnCand, s)
		}
	}
	checkSide("baseline", bSide, absentOnBase)
	checkSide("candidate", cSide, absentOnCand)
}

type contextFilesState struct {
	plannedCanon    string
	plannedVal      any
	obsCanon        string
	obsVal          any
	obsInconsistent bool
	eventsAllRead   bool
}

func collectContextFiles(side *sideCaseData) contextFilesState {
	st := contextFilesState{eventsAllRead: len(side.countable) > 0}
	if len(side.target.ContextFiles) > 0 {
		st.plannedCanon = string(side.target.ContextFiles)
		st.plannedVal = side.target.ContextFiles
	}
	var seen []string
	var firstVal any
	for _, ot := range side.countable {
		o := ot.obs
		if !o.eventsRead {
			st.eventsAllRead = false
			continue
		}
		v := o.contextFiles
		if !slices.Contains(seen, v) {
			seen = append(seen, v)
		}
		if v != "" && firstVal == nil {
			firstVal = json.RawMessage(v)
		}
	}
	if len(seen) > 1 {
		slices.Sort(seen)
		st.obsCanon = strings.Join(seen, "|")
		st.obsVal = seen
		st.obsInconsistent = true
	} else if len(seen) == 1 && seen[0] != "" {
		st.obsCanon = seen[0]
		st.obsVal = firstVal
	}
	return st
}

func (s contextFilesState) combinedCanon() string {
	return s.plannedCanon + "\x00" + s.obsCanon
}

func (s contextFilesState) displayVal() any {
	if s.plannedVal != nil && s.obsVal != nil {
		return map[string]any{"planned": s.plannedVal, "observed": s.obsVal}
	}
	if s.obsVal != nil {
		return s.obsVal
	}
	return s.plannedVal
}

func (s contextFilesState) displayText() string {
	if s.plannedCanon != "" && s.obsCanon != "" {
		return "planned " + s.plannedCanon + ", observed " + s.obsCanon
	}
	if s.obsCanon != "" {
		return s.obsCanon
	}
	if s.plannedCanon != "" {
		return s.plannedCanon
	}
	return "none"
}

func checkContextFiles(change string, controlled bool, bSide, cSide *sideCaseData, res *casePairCheck, exclude func(string)) {
	bSt := collectContextFiles(bSide)
	cSt := collectContextFiles(cSide)
	if bSt.obsInconsistent || cSt.obsInconsistent {
		summary := fmt.Sprintf("contextFiles differed across trials of the same evaluation (baseline %s; candidate %s)", bSt.displayText(), cSt.displayText())
		res.changed = append(res.changed, ComparisonFact{
			Field:     "contextFiles",
			Summary:   summary,
			Baseline:  bSt.displayVal(),
			Candidate: cSt.displayVal(),
		})
		if change != "context-delivery" && change != "full-configuration" && controlled {
			exclude(fmt.Sprintf("%s, which isn't allowed by %q", summary, change))
		}
		return
	}
	if bSt.combinedCanon() == cSt.combinedCanon() {
		if !bSt.eventsAllRead || !cSt.eventsAllRead {
			res.unverifiable = append(res.unverifiable, "observed contextFiles couldn't be verified because events.jsonl wasn't available for all trials")
			return
		}
		if bSt.displayText() != "none" {
			res.fixed = append(res.fixed, ComparisonFact{
				Field:     "contextFiles",
				Summary:   fmt.Sprintf("contextFiles stayed fixed (%s)", bSt.displayText()),
				Baseline:  bSt.displayVal(),
				Candidate: cSt.displayVal(),
			})
		} else {
			res.fixed = append(res.fixed, ComparisonFact{
				Field:   "contextFiles",
				Summary: "contextFiles stayed fixed (none)",
			})
		}
		return
	}
	summary := fmt.Sprintf("contextFiles changed (baseline %s; candidate %s)", bSt.displayText(), cSt.displayText())
	switch {
	case bSt.displayText() == "none":
		summary = fmt.Sprintf("contextFiles added on candidate (%s)", cSt.displayText())
	case cSt.displayText() == "none":
		summary = fmt.Sprintf("contextFiles removed on candidate (was %s)", bSt.displayText())
	}
	res.changed = append(res.changed, ComparisonFact{
		Field:     "contextFiles",
		Summary:   summary,
		Baseline:  bSt.displayVal(),
		Candidate: cSt.displayVal(),
	})
	if change != "context-delivery" && change != "full-configuration" && controlled {
		exclude(fmt.Sprintf("%s, which isn't allowed by %q", summary, change))
	}
}

type agentSnapshot struct {
	Name            string   `json:"name"`
	FrontmatterName string   `json:"frontmatterName,omitempty"`
	Allow           []string `json:"allow"`
	SHA256          string   `json:"sha256"`
}

func agentMap(agents []savedAgent) map[string]agentSnapshot {
	out := make(map[string]agentSnapshot, len(agents))
	for _, a := range agents {
		out[a.Name] = agentSnapshot{
			Name:            a.Name,
			FrontmatterName: a.FrontmatterName,
			Allow:           slices.Clone(a.Allow),
			SHA256:          a.SHA256,
		}
	}
	return out
}

func agentSnapshotEqual(a, b agentSnapshot) bool {
	return a.Name == b.Name &&
		a.FrontmatterName == b.FrontmatterName &&
		a.SHA256 == b.SHA256 &&
		slices.Equal(a.Allow, b.Allow)
}

func sortedAgentSnapshots(m map[string]agentSnapshot) []agentSnapshot {
	out := make([]agentSnapshot, 0, len(m))
	for _, k := range slices.Sorted(maps.Keys(m)) {
		out = append(out, m[k])
	}
	return out
}

func checkAgents(change string, controlled bool, bSide, cSide *sideCaseData, res *casePairCheck, exclude func(string)) {
	bMap := agentMap(bSide.target.Agents)
	cMap := agentMap(cSide.target.Agents)
	added, removed, revised := diffNamedSnapshots(bMap, cMap, agentSnapshotEqual)
	if len(added) == 0 && len(removed) == 0 && len(revised) == 0 {
		if len(bMap) > 0 {
			res.fixed = append(res.fixed, ComparisonFact{
				Field:     "agents",
				Summary:   fmt.Sprintf("agents stayed fixed (%s)", strings.Join(slices.Sorted(maps.Keys(bMap)), ", ")),
				Baseline:  sortedAgentSnapshots(bMap),
				Candidate: sortedAgentSnapshots(cMap),
			})
		} else {
			res.fixed = append(res.fixed, ComparisonFact{
				Field:   "agents",
				Summary: "agents stayed fixed (none)",
			})
		}
		return
	}
	var parts []string
	if len(added) > 0 {
		parts = append(parts, "added: "+strings.Join(added, ", "))
	}
	if len(removed) > 0 {
		parts = append(parts, "removed: "+strings.Join(removed, ", "))
	}
	if len(revised) > 0 {
		parts = append(parts, "revised: "+strings.Join(revised, ", "))
	}
	summary := "agents changed (" + strings.Join(parts, "; ") + ")"
	res.changed = append(res.changed, ComparisonFact{
		Field:     "agents",
		Summary:   summary,
		Baseline:  sortedAgentSnapshots(bMap),
		Candidate: sortedAgentSnapshots(cMap),
	})
	if change != "agent-definition" && change != "full-configuration" && controlled {
		exclude(fmt.Sprintf("%s, which isn't allowed by %q", summary, change))
	}
}

type fakeSnapshot struct {
	Operation string          `json:"operation"`
	Command   string          `json:"command"`
	Source    plan.FakeSource `json:"source"`
	Program   string          `json:"program,omitempty"`
	SHA256    string          `json:"sha256,omitempty"`
	Path      string          `json:"path,omitempty"`
}

func fakeMap(fakes []plan.Fake) map[string]fakeSnapshot {
	out := make(map[string]fakeSnapshot, len(fakes))
	for _, f := range fakes {
		out[f.Command] = fakeSnapshot{
			Operation: f.Operation,
			Command:   f.Command,
			Source:    f.Source(),
			Program:   f.Program,
			SHA256:    f.SHA256,
			Path:      f.Path,
		}
	}
	return out
}

func fakeSnapshotEqual(a, b fakeSnapshot) bool {
	return a.Operation == b.Operation &&
		a.Command == b.Command &&
		a.Source == b.Source &&
		a.SHA256 == b.SHA256 &&
		a.Path == b.Path
}

func sortedFakeSnapshots(m map[string]fakeSnapshot) []fakeSnapshot {
	out := make([]fakeSnapshot, 0, len(m))
	for _, k := range slices.Sorted(maps.Keys(m)) {
		out = append(out, m[k])
	}
	return out
}

func checkFakes(caseRef, change string, controlled bool, bFakes, cFakes []plan.Fake, res *casePairCheck, exclude func(string)) {
	if len(bFakes) == 0 && len(cFakes) == 0 {
		return
	}
	bMap := fakeMap(bFakes)
	cMap := fakeMap(cFakes)
	var unverified []string
	for _, f := range slices.Concat(bFakes, cFakes) {
		if f.Source() == plan.FakeSourceSetup && !slices.Contains(unverified, f.Command) {
			unverified = append(unverified, f.Command)
		}
	}
	if len(unverified) != 0 {
		recordControlledUnverifiable(res, controlled, exclude, fmt.Sprintf("case %s: no saved executable fingerprint for setup-installed fakes: %s", caseRef, strings.Join(unverified, ", ")))
	}
	added, removed, revised := diffNamedSnapshots(bMap, cMap, fakeSnapshotEqual)
	if len(added) == 0 && len(removed) == 0 && len(revised) == 0 {
		if len(unverified) != 0 {
			return
		}
		res.fixed = append(res.fixed, ComparisonFact{
			Field:     "fakes",
			Summary:   fmt.Sprintf("fakes stayed fixed (%s)", strings.Join(slices.Sorted(maps.Keys(bMap)), ", ")),
			Baseline:  sortedFakeSnapshots(bMap),
			Candidate: sortedFakeSnapshots(cMap),
			Case:      caseRef,
		})
		return
	}
	var parts []string
	if len(added) > 0 {
		parts = append(parts, "added: "+strings.Join(added, ", "))
	}
	if len(removed) > 0 {
		parts = append(parts, "removed: "+strings.Join(removed, ", "))
	}
	for _, cmd := range revised {
		before, after := bMap[cmd], cMap[cmd]
		parts = append(parts, fmt.Sprintf("revised: %s (source %s -> %s; sha256 %s -> %s; path %q -> %q)",
			cmd, before.Source, after.Source, before.SHA256, after.SHA256, before.Path, after.Path))
	}
	summary := "fakes changed (" + strings.Join(parts, "; ") + ")"
	res.changed = append(res.changed, ComparisonFact{
		Field:     "fakes",
		Summary:   summary,
		Baseline:  sortedFakeSnapshots(bMap),
		Candidate: sortedFakeSnapshots(cMap),
		Case:      caseRef,
	})
	if controlled {
		exclude(fmt.Sprintf("%s, which isn't allowed by %q", summary, change))
	}
}

func checkSanitizeGitHistory(caseRef string, controlled, bEnabled, cEnabled bool, res *casePairCheck, excludeControlled func(string)) {
	if !bEnabled && !cEnabled {
		return
	}
	if bEnabled == cEnabled {
		res.fixed = append(res.fixed, ComparisonFact{
			Field:     "sanitizeGitHistory",
			Summary:   fmt.Sprintf("sanitizeGitHistory stayed %t", bEnabled),
			Baseline:  bEnabled,
			Candidate: cEnabled,
			Case:      caseRef,
		})
		return
	}
	recordControlledChange(res, controlled, excludeControlled, ComparisonFact{
		Field:     "sanitizeGitHistory",
		Summary:   fmt.Sprintf("case %s sanitizeGitHistory changed from %t to %t", caseRef, bEnabled, cEnabled),
		Baseline:  bEnabled,
		Candidate: cEnabled,
		Case:      caseRef,
	})
}

func collectDeniedReads(side *sideCaseData) observedSet {
	if len(side.countable) == 0 {
		return observedSet{}
	}
	var union []string
	var first []string
	sawPresent := false
	sawMissing := false
	inconsistent := false
	for _, ot := range side.countable {
		list := ot.trial.DeniedReads
		if list == nil {
			list = ot.obs.deniedReads
		}
		if list == nil {
			sawMissing = true
			continue
		}
		cur := normalizeStringList(*list)
		if !sawPresent {
			first = cur
			sawPresent = true
		} else if !slices.Equal(first, cur) {
			inconsistent = true
		}
		for _, p := range cur {
			if !slices.Contains(union, p) {
				union = append(union, p)
			}
		}
	}
	if !sawPresent {
		return observedSet{}
	}
	if sawMissing {
		inconsistent = true
	}
	slices.Sort(union)
	return observedSet{values: union, known: true, inconsistent: inconsistent}
}

func checkDeniedReads(caseRef string, bSide, cSide *sideCaseData, res *casePairCheck) {
	bDenied := collectDeniedReads(bSide)
	cDenied := collectDeniedReads(cSide)
	if !bDenied.known && !cDenied.known {
		return
	}
	if bDenied.known && cDenied.known && !bDenied.inconsistent && !cDenied.inconsistent && slices.Equal(bDenied.values, cDenied.values) {
		res.fixed = append(res.fixed, ComparisonFact{
			Field:     "deniedReads",
			Summary:   fmt.Sprintf("denied folders stayed fixed (%d path(s))", len(bDenied.values)),
			Baseline:  bDenied.values,
			Candidate: cDenied.values,
		})
		return
	}
	var summary string
	switch {
	case bDenied.inconsistent || cDenied.inconsistent:
		summary = fmt.Sprintf("denied folders the model was told differed across trials (baseline [%s]; candidate [%s])", strings.Join(bDenied.values, ", "), strings.Join(cDenied.values, ", "))
	case !bDenied.known:
		summary = fmt.Sprintf("denied folders the model was told differed (not reported on baseline; candidate [%s])", strings.Join(cDenied.values, ", "))
	case !cDenied.known:
		summary = fmt.Sprintf("denied folders the model was told differed (baseline [%s]; not reported on candidate)", strings.Join(bDenied.values, ", "))
	default:
		var added, removed []string
		for _, p := range cDenied.values {
			if !slices.Contains(bDenied.values, p) {
				added = append(added, p)
			}
		}
		for _, p := range bDenied.values {
			if !slices.Contains(cDenied.values, p) {
				removed = append(removed, p)
			}
		}
		var parts []string
		if len(removed) > 0 {
			parts = append(parts, "removed: "+strings.Join(removed, ", "))
		}
		if len(added) > 0 {
			parts = append(parts, "added: "+strings.Join(added, ", "))
		}
		summary = "denied folders the model was told differed (" + strings.Join(parts, "; ") + ")"
	}
	res.changed = append(res.changed, ComparisonFact{
		Field:     "deniedReads",
		Summary:   summary,
		Baseline:  bDenied.values,
		Candidate: cDenied.values,
		Case:      caseRef,
	})
	note := "denied folders the model was told differed; this change is shown and does not exclude the comparison"
	res.disclosures = append(res.disclosures, note)
	res.caseDisclosures = append(res.caseDisclosures, note)
}

type historyEvidence struct {
	record string
	file   string
}

type caseHistory struct {
	planned      historyEvidence
	observed     historyEvidence
	inconsistent bool
}

func collectHistory(side *sideCaseData) caseHistory {
	h := caseHistory{
		planned:  historyEvidence{record: string(side.savedCase.History), file: side.savedCase.HistoryFile},
		observed: side.countable[0].obs.history,
	}
	for _, ot := range side.countable {
		o := ot.obs.history
		if o != h.observed || o.record != "" && h.planned.record != "" && o.record != h.planned.record ||
			o.file != "" && h.planned.file != "" && o.file != h.planned.file {
			h.inconsistent = true
		}
	}
	return h
}

func checkHistory(caseRef, change string, controlled bool, bSide, cSide *sideCaseData, res *casePairCheck, exclude func(string)) {
	bHist, cHist := collectHistory(bSide), collectHistory(cSide)
	if bHist == (caseHistory{}) && cHist == (caseHistory{}) {
		return
	}
	convNote := "earlier conversation: the trial's own settings arrive after the earlier turns"
	res.disclosures = append(res.disclosures, convNote)
	res.caseDisclosures = append(res.caseDisclosures, convNote)
	if bHist == cHist && !bHist.inconsistent {
		if bHist.planned.file != "" || bHist.observed.file != "" || bHist.planned.record != "" {
			res.unverifiable = append(res.unverifiable, fmt.Sprintf("%s: earlier conversation reference stayed the same; file contents aren't fingerprinted yet", caseRef))
			return
		}
		res.fixed = append(res.fixed, ComparisonFact{Field: "history", Summary: "reported earlier conversation stayed fixed"})
		return
	}
	var fields []string
	if bHist.planned.record != cHist.planned.record || bHist.observed.record != cHist.observed.record {
		fields = append(fields, "history")
	}
	if bHist.planned.file != cHist.planned.file || bHist.observed.file != cHist.observed.file {
		fields = append(fields, "historyFile")
	}
	summary := "earlier conversation differed between baseline and candidate: " + strings.Join(fields, ", ")
	if bHist.inconsistent || cHist.inconsistent {
		summary = "earlier conversation evidence conflicts within an evaluation"
		res.unverifiable = append(res.unverifiable, caseRef+": "+summary)
	}
	res.changed = append(res.changed, ComparisonFact{Field: "history", Summary: summary, Case: caseRef})
	if controlled {
		exclude(fmt.Sprintf("%s, which isn't allowed by %q", summary, change))
	}
}

type inputSnapshot struct {
	Entry           string `json:"entry"`
	To              string `json:"to"`
	Dir             bool   `json:"dir"`
	SHA256          string `json:"sha256,omitempty"`
	OwnerExecutable *bool  `json:"ownerExecutable,omitempty"`
}

type setupSnapshot struct {
	Entry  string `json:"entry"`
	SHA256 string `json:"sha256,omitempty"`
}

func (in inputSnapshot) missingEvidence() string {
	var missing []string
	if in.SHA256 == "" {
		missing = append(missing, "sha256 fingerprint")
	}
	if !in.Dir && in.OwnerExecutable == nil {
		missing = append(missing, "owner executable bit")
	}
	return strings.Join(missing, " and ")
}

func snapshotSavedInputs(inputs []savedInput) []inputSnapshot {
	out := make([]inputSnapshot, 0, len(inputs))
	for _, in := range inputs {
		snap := inputSnapshot{Entry: in.Entry, To: in.To, Dir: in.Dir, OwnerExecutable: in.OwnerExecutable}
		if in.SHA256 != nil {
			snap.SHA256 = *in.SHA256
		}
		out = append(out, snap)
	}
	slices.SortFunc(out, func(a, b inputSnapshot) int { return strings.Compare(a.Entry, b.Entry) })
	return out
}

func formatInputEntries(inputs []inputSnapshot) string {
	if len(inputs) == 0 {
		return "none"
	}
	parts := make([]string, 0, len(inputs))
	for _, in := range inputs {
		kind := "file"
		if in.Dir {
			kind = "folder"
		}
		if in.To != in.Entry {
			parts = append(parts, fmt.Sprintf("%q->%q (%s)", in.Entry, in.To, kind))
		} else {
			parts = append(parts, fmt.Sprintf("%q (%s)", in.Entry, kind))
		}
	}
	return strings.Join(parts, ", ")
}

func recordControlledChange(res *casePairCheck, controlled bool, excludeControlled func(string), fact ComparisonFact) {
	res.changed = append(res.changed, fact)
	if controlled {
		excludeControlled(fact.Summary)
	}
}

func recordControlledUnverifiable(res *casePairCheck, controlled bool, excludeControlled func(string), msg string) {
	res.unverifiable = append(res.unverifiable, msg)
	if controlled {
		excludeControlled(msg)
	}
}

func compareSavedInputs(caseRef string, crossBatch, controlled bool, bInputs, cInputs []savedInput, res *casePairCheck, excludeControlled func(string)) {
	if len(bInputs) == 0 && len(cInputs) == 0 {
		return
	}
	bSnap := snapshotSavedInputs(bInputs)
	cSnap := snapshotSavedInputs(cInputs)
	if !slices.EqualFunc(bSnap, cSnap, func(b, c inputSnapshot) bool {
		return b.Entry == c.Entry && b.To == c.To && b.Dir == c.Dir
	}) {
		summary := fmt.Sprintf("case %s inputs changed (baseline: %s; candidate: %s)", caseRef, formatInputEntries(bSnap), formatInputEntries(cSnap))
		recordControlledChange(res, controlled, excludeControlled, ComparisonFact{
			Field:     "inputs",
			Summary:   summary,
			Baseline:  bSnap,
			Candidate: cSnap,
			Case:      caseRef,
		})
	}
	if crossBatch {
		disclose := func(side string, inputs []inputSnapshot) {
			for _, in := range inputs {
				if missing := in.missingEvidence(); missing != "" {
					msg := fmt.Sprintf("case %s %s input %q has no saved %s", caseRef, side, in.Entry, missing)
					recordControlledUnverifiable(res, controlled, excludeControlled, msg)
				}
			}
		}
		disclose("baseline", bSnap)
		disclose("candidate", cSnap)
	}
	byEntry := make(map[string]inputSnapshot, len(cSnap))
	for _, c := range cSnap {
		byEntry[c.Entry] = c
	}
	for _, b := range bSnap {
		c, ok := byEntry[b.Entry]
		if !ok || b.Dir != c.Dir {
			continue
		}
		var changes []string
		if b.SHA256 != "" && c.SHA256 != "" && b.SHA256 != c.SHA256 {
			changes = append(changes, fmt.Sprintf("sha256 %s -> %s", b.SHA256, c.SHA256))
		}
		if b.OwnerExecutable != nil && c.OwnerExecutable != nil && *b.OwnerExecutable != *c.OwnerExecutable {
			changes = append(changes, fmt.Sprintf("owner executable %t -> %t", *b.OwnerExecutable, *c.OwnerExecutable))
		}
		fact := ComparisonFact{Case: caseRef, Field: "inputs", Baseline: []inputSnapshot{b}, Candidate: []inputSnapshot{c}}
		if len(changes) > 0 {
			fact.Summary = fmt.Sprintf("case %s input %q changed (%s)", caseRef, b.Entry, strings.Join(changes, "; "))
			recordControlledChange(res, controlled, excludeControlled, fact)
		} else if b.To == c.To && b.missingEvidence() == "" && c.missingEvidence() == "" {
			fact.Summary = fmt.Sprintf("input %q stayed fixed (sha256 %s)", b.Entry, b.SHA256)
			res.fixed = append(res.fixed, fact)
		}
	}
}

func compareSavedSetup(caseRef string, crossBatch, controlled bool, bRaw, cRaw json.RawMessage, res *casePairCheck, excludeControlled func(string)) error {
	bSetup, err := parseSavedSetup(bRaw)
	if err != nil {
		return fmt.Errorf("invalid saved setup for case %s: %w", caseRef, err)
	}
	cSetup, err := parseSavedSetup(cRaw)
	if err != nil {
		return fmt.Errorf("invalid saved setup for case %s: %w", caseRef, err)
	}
	if !bSetup.present && !cSetup.present {
		return nil
	}
	var bSnap, cSnap *setupSnapshot
	if bSetup.present {
		bSnap = &setupSnapshot{Entry: bSetup.entry, SHA256: bSetup.sha256}
	}
	if cSetup.present {
		cSnap = &setupSnapshot{Entry: cSetup.entry, SHA256: cSetup.sha256}
	}
	if crossBatch {
		if bSetup.present && !bSetup.hasSHA256 {
			recordControlledUnverifiable(res, controlled, excludeControlled, fmt.Sprintf("case %s baseline setup script %q has no saved sha256 fingerprint", caseRef, bSetup.entry))
		}
		if cSetup.present && !cSetup.hasSHA256 {
			recordControlledUnverifiable(res, controlled, excludeControlled, fmt.Sprintf("case %s candidate setup script %q has no saved sha256 fingerprint", caseRef, cSetup.entry))
		}
	}
	switch {
	case bSetup.present && !cSetup.present:
		summary := fmt.Sprintf("case %s setup script %q was removed on candidate", caseRef, bSetup.entry)
		recordControlledChange(res, controlled, excludeControlled, ComparisonFact{Field: "setup", Summary: summary, Baseline: bSnap, Case: caseRef})
	case !bSetup.present && cSetup.present:
		summary := fmt.Sprintf("case %s setup script %q was added on candidate", caseRef, cSetup.entry)
		recordControlledChange(res, controlled, excludeControlled, ComparisonFact{Field: "setup", Summary: summary, Candidate: cSnap, Case: caseRef})
	case bSetup.entry != cSetup.entry:
		summary := fmt.Sprintf("case %s setup script changed from %q to %q", caseRef, bSetup.entry, cSetup.entry)
		recordControlledChange(res, controlled, excludeControlled, ComparisonFact{Field: "setup", Summary: summary, Baseline: bSnap, Candidate: cSnap, Case: caseRef})
	case bSetup.hasSHA256 && cSetup.hasSHA256:
		if bSetup.sha256 != cSetup.sha256 {
			summary := fmt.Sprintf("case %s setup script %q content changed (sha256 %s -> %s)", caseRef, bSetup.entry, bSetup.sha256, cSetup.sha256)
			recordControlledChange(res, controlled, excludeControlled, ComparisonFact{Field: "setup", Summary: summary, Baseline: bSnap, Candidate: cSnap, Case: caseRef})
		} else {
			summary := fmt.Sprintf("setup script %q stayed fixed (sha256 %s)", bSetup.entry, bSetup.sha256)
			res.fixed = append(res.fixed, ComparisonFact{Field: "setup", Summary: summary, Baseline: bSnap, Candidate: cSnap, Case: caseRef})
		}
	}
	return nil
}

func caseSettingsSignature(c savedCase) (string, error) {
	payload := struct {
		SkillName          string    `json:"skillName,omitempty"`
		Plugins            []string  `json:"plugins,omitempty"`
		MaxTurns           *int      `json:"maxTurns,omitempty"`
		TimeoutSeconds     *int      `json:"timeoutSeconds,omitempty"`
		AllowedTools       *[]string `json:"allowedTools,omitempty"`
		DisallowedTools    []string  `json:"disallowedTools,omitempty"`
		AppendSystemPrompt string    `json:"appendSystemPrompt,omitempty"`
		AddDirs            []string  `json:"addDirs,omitempty"`
		EnvNames           *[]string `json:"env,omitempty"`
	}{
		SkillName:          c.SkillName,
		Plugins:            c.Plugins,
		MaxTurns:           c.MaxTurns,
		TimeoutSeconds:     c.TimeoutSeconds,
		AllowedTools:       c.AllowedTools,
		DisallowedTools:    c.DisallowedTools,
		AppendSystemPrompt: c.AppendSystemPrompt,
		AddDirs:            c.AddDirs,
		EnvNames:           c.EnvNames,
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

func compareSavedAddDirs(caseRef string, crossBatch, controlled bool, bNames, cNames []string, bInputs, cInputs []savedInput, res *casePairCheck, excludeControlled func(string)) {
	if len(bNames) == 0 && len(cNames) == 0 && len(bInputs) == 0 && len(cInputs) == 0 {
		return
	}
	bSnap := snapshotSavedInputs(bInputs)
	cSnap := snapshotSavedInputs(cInputs)
	bByEntry := make(map[string]inputSnapshot, len(bSnap))
	for _, in := range bSnap {
		bByEntry[in.Entry] = in
	}
	cByEntry := make(map[string]inputSnapshot, len(cSnap))
	for _, in := range cSnap {
		cByEntry[in.Entry] = in
	}
	if crossBatch {
		checkMissing := func(side string, names []string, byEntry map[string]inputSnapshot) {
			for _, name := range names {
				if in, ok := byEntry[name]; !ok || in.SHA256 == "" {
					msg := fmt.Sprintf("case %s %s add_dirs %q has no saved sha256 fingerprint", caseRef, side, name)
					recordControlledUnverifiable(res, controlled, excludeControlled, msg)
				}
			}
		}
		checkMissing("baseline", bNames, bByEntry)
		checkMissing("candidate", cNames, cByEntry)
	}
	for _, b := range bSnap {
		c, ok := cByEntry[b.Entry]
		if !ok || b.SHA256 == "" || c.SHA256 == "" {
			continue
		}
		fact := ComparisonFact{Case: caseRef, Field: "addDirs", Baseline: []inputSnapshot{b}, Candidate: []inputSnapshot{c}}
		if b.SHA256 != c.SHA256 {
			fact.Summary = fmt.Sprintf("case %s add_dirs %q changed (sha256 %s -> %s)", caseRef, b.Entry, b.SHA256, c.SHA256)
			recordControlledChange(res, controlled, excludeControlled, fact)
		} else {
			fact.Summary = fmt.Sprintf("add_dirs %q stayed fixed (sha256 %s)", b.Entry, b.SHA256)
			res.fixed = append(res.fixed, fact)
		}
	}
}

func checkCaseInputs(caseRef, change string, baseSrc, candSrc compareSource, legacy, controlled bool, bSide, cSide *sideCaseData, res *casePairCheck, exclude, excludeControlled func(string)) error {
	crossBatch := baseSrc.batchID != candSrc.batchID
	if crossBatch && ((bSide.savedCase.EnvNames != nil && len(*bSide.savedCase.EnvNames) > 0) || (cSide.savedCase.EnvNames != nil && len(*cSide.savedCase.EnvNames) > 0)) {
		msg := fmt.Sprintf("case %s environment values cannot be verified across batches", caseRef)
		res.unverifiable = append(res.unverifiable, msg)
		res.disclosures = append(res.disclosures, msg)
		if controlled {
			excludeControlled(msg)
		}
	}
	if !legacy {
		checkPromptAndSharedTask(caseRef, change, baseSrc, candSrc, bSide, cSide, res, exclude)
	}
	compareSavedInputs(caseRef, crossBatch, controlled, bSide.savedCase.Inputs, cSide.savedCase.Inputs, res, excludeControlled)
	compareSavedAddDirs(caseRef, crossBatch, controlled, bSide.savedCase.AddDirs, cSide.savedCase.AddDirs, bSide.savedCase.AddDirInputs, cSide.savedCase.AddDirInputs, res, excludeControlled)
	if err := compareSavedSetup(caseRef, crossBatch, controlled, bSide.savedCase.Setup, cSide.savedCase.Setup, res, excludeControlled); err != nil {
		return err
	}
	bSig, err := caseSettingsSignature(*bSide.savedCase)
	if err != nil {
		return err
	}
	cSig, err := caseSettingsSignature(*cSide.savedCase)
	if err != nil {
		return err
	}
	if bSig != cSig {
		res.changed = append(res.changed, ComparisonFact{
			Field:   "case",
			Summary: fmt.Sprintf("case %s run settings changed between baseline and candidate", caseRef),
			Case:    caseRef,
		})
		if controlled {
			excludeControlled(fmt.Sprintf("case %s run settings changed between baseline and candidate", caseRef))
		}
	}
	return nil
}

func checkVersionHash(ch savedCheck) (string, error) {
	weight := ch.Weight
	if weight == 0 {
		weight = 1
	}
	var target any
	if len(bytes.TrimSpace(ch.Target)) > 0 {
		if err := strictjson.DecodeOpen(ch.Target, &target); err != nil {
			return "", fmt.Errorf("invalid saved check %q target: %w", ch.Name, err)
		}
	}
	type overlayVersion struct {
		Entry           string `json:"entry"`
		Dir             bool   `json:"dir,omitempty"`
		SHA256          string `json:"sha256,omitempty"`
		OwnerExecutable *bool  `json:"ownerExecutable,omitempty"`
	}
	var overlays []overlayVersion
	for _, ov := range ch.Overlay {
		overlays = append(overlays, overlayVersion{Entry: ov.Entry, Dir: ov.Dir, SHA256: ov.SHA256, OwnerExecutable: ov.OwnerExecutable})
	}
	payload := struct {
		Name           string            `json:"name"`
		Type           string            `json:"type"`
		Category       string            `json:"category"`
		Expected       string            `json:"expected,omitempty"`
		Actor          string            `json:"actor,omitempty"`
		Weight         float64           `json:"weight"`
		Arm            string            `json:"arm,omitempty"`
		Tool           string            `json:"tool,omitempty"`
		Min            *int              `json:"min,omitempty"`
		Max            *int              `json:"max,omitempty"`
		InputMatch     *string           `json:"input_match,omitempty"`
		Result         string            `json:"result,omitempty"`
		Before         check.ToolMatcher `json:"before,omitempty"`
		After          check.ToolMatcher `json:"after,omitempty"`
		Pattern        string            `json:"pattern,omitempty"`
		Flags          string            `json:"flags,omitempty"`
		Match          string            `json:"match,omitempty"`
		Target         any               `json:"target,omitempty"`
		Path           string            `json:"path,omitempty"`
		Exists         bool              `json:"exists,omitempty"`
		Argv           []string          `json:"argv,omitempty"`
		TimeoutSeconds *int              `json:"timeoutSeconds,omitempty"`
		Overlay        []overlayVersion  `json:"overlay,omitempty"`
		OverlaySHA256  string            `json:"overlaySha256,omitempty"`
		Unchanged      []string          `json:"unchanged,omitempty"`
		EnvNames       []string          `json:"env,omitempty"`
	}{
		Name:           ch.Name,
		Type:           ch.Type,
		Category:       ch.Category,
		Actor:          ch.Actor,
		Weight:         weight,
		Arm:            ch.Arm,
		Tool:           ch.Tool,
		Min:            ch.Min,
		Max:            ch.Max,
		InputMatch:     ch.InputMatch,
		Result:         ch.Result,
		Before:         ch.Before,
		After:          ch.After,
		Pattern:        ch.Pattern,
		Flags:          ch.Flags,
		Match:          ch.Match,
		Target:         target,
		Path:           ch.Path,
		Exists:         ch.Exists,
		Argv:           ch.Argv,
		TimeoutSeconds: ch.TimeoutSeconds,
		Overlay:        overlays,
		OverlaySHA256:  ch.OverlaySHA256,
		Unchanged:      ch.Unchanged,
		EnvNames:       ch.EnvNames,
	}
	if ch.Type == "tool_used" || ch.Type == "tool_order" {
		payload.Expected = ch.Expected
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

type assessorIndex map[gradeKey]string

func indexAssessors(grades []GradeRecord) assessorIndex {
	index := make(assessorIndex, len(grades))
	for _, g := range grades {
		if g.Assessor != "human" && g.Assessor != "maintainer" {
			index[gradeKeyFor(g.Target, g.Case, g.Trial, g.Attempt, g.Check)] = g.Assessor
		}
	}
	return index
}

func (src compareSource) checkAssessors(checkName string, trials []observedTrial) []string {
	seen := map[string]bool{}
	for _, ot := range trials {
		t := ot.trial
		if a, ok := src.assessors[gradeKeyFor(src.eval.Target, t.Case, t.Trial, t.Attempt, checkName)]; ok {
			seen[a] = true
		}
	}
	return slices.Sorted(maps.Keys(seen))
}

func isJudgeAssessor(a string) bool {
	return a != "" && a != "evalspan" && a != "human" && a != "maintainer"
}

func compareCaseChecks(
	caseRef string,
	baseSrc, candSrc compareSource,
	bSide, cSide *sideCaseData,
	change string,
	orient *availabilityOrientation,
	addUnverifiable func(string),
	addFixed func(ComparisonFact),
) ([]ComparedCheck, []ExcludedPair, []CheckDifference, []CheckDifference, error) {
	bChecks := map[string]savedCheck{}
	var order []string
	for _, ch := range bSide.savedCase.Checks {
		bChecks[ch.Name] = ch
		order = append(order, ch.Name)
	}
	cChecks := map[string]savedCheck{}
	for _, ch := range cSide.savedCase.Checks {
		cChecks[ch.Name] = ch
		if _, exists := bChecks[ch.Name]; !exists {
			order = append(order, ch.Name)
		}
	}

	var compared []ComparedCheck
	var excluded []ExcludedPair
	var regressions []CheckDifference
	var gains []CheckDifference

	for _, checkName := range order {
		bCh, inB := bChecks[checkName]
		cCh, inC := cChecks[checkName]
		if !inB {
			excluded = append(excluded, ExcludedPair{
				Case:              caseRef,
				Check:             checkName,
				CandidateTrialIDs: slices.Clone(cSide.trialIDs),
				Reasons:           []string{fmt.Sprintf("check %q is present in candidate only", checkName)},
			})
			continue
		}
		if !inC {
			excluded = append(excluded, ExcludedPair{
				Case:             caseRef,
				Check:            checkName,
				BaselineTrialIDs: slices.Clone(bSide.trialIDs),
				Reasons:          []string{fmt.Sprintf("check %q is present in baseline only", checkName)},
			})
			continue
		}
		bHash, err := checkVersionHash(bCh)
		if err != nil {
			return nil, nil, nil, nil, err
		}
		cHash, err := checkVersionHash(cCh)
		if err != nil {
			return nil, nil, nil, nil, err
		}
		if bHash != cHash {
			excluded = append(excluded, ExcludedPair{
				Case:              caseRef,
				Check:             checkName,
				BaselineTrialIDs:  slices.Clone(bSide.trialIDs),
				CandidateTrialIDs: slices.Clone(cSide.trialIDs),
				Reasons:           []string{fmt.Sprintf("check %q was graded with a different version on baseline and candidate", checkName)},
			})
			continue
		}
		if baseSrc.batchID != candSrc.batchID && bCh.Type == "command" && (len(bCh.EnvNames) > 0 || len(cCh.EnvNames) > 0) {
			msg := fmt.Sprintf("case %s check %q command environment values cannot be verified across batches", caseRef, checkName)
			addUnverifiable(msg)
			excluded = append(excluded, ExcludedPair{
				Case:              caseRef,
				Check:             checkName,
				BaselineTrialIDs:  slices.Clone(bSide.trialIDs),
				CandidateTrialIDs: slices.Clone(cSide.trialIDs),
				Reasons:           []string{msg},
			})
			continue
		}

		bAssessors := baseSrc.checkAssessors(checkName, bSide.countable)
		cAssessors := candSrc.checkAssessors(checkName, cSide.countable)
		switch {
		case len(bAssessors) > 0 && len(cAssessors) > 0:
			if !slices.Equal(bAssessors, cAssessors) && change != "full-configuration" {
				excluded = append(excluded, ExcludedPair{
					Case:                caseRef,
					Check:               checkName,
					BaselineTrialIDs:    slices.Clone(bSide.trialIDs),
					CandidateTrialIDs:   slices.Clone(cSide.trialIDs),
					Reasons:             []string{fmt.Sprintf("check %q used different assessors (%s vs %s)", checkName, strings.Join(bAssessors, ", "), strings.Join(cAssessors, ", "))},
					controlledExclusion: true,
				})
				continue
			}
			if slices.Equal(bAssessors, cAssessors) {
				for _, a := range bAssessors {
					if isJudgeAssessor(a) {
						addFixed(ComparisonFact{Case: caseRef, Field: "judge", Summary: fmt.Sprintf("judge stayed %q", a), Baseline: a, Candidate: a})
						addUnverifiable(fmt.Sprintf("both evaluations used judge %q; the provider could have changed what is behind it", a))
					}
				}
			}
		case len(bAssessors) != len(cAssessors):
			msg := fmt.Sprintf("check %q has recorded assessor grades on only one evaluation", checkName)
			addUnverifiable(msg)
			if change != "full-configuration" {
				excluded = append(excluded, ExcludedPair{
					Case:                caseRef,
					Check:               checkName,
					BaselineTrialIDs:    slices.Clone(bSide.trialIDs),
					CandidateTrialIDs:   slices.Clone(cSide.trialIDs),
					Reasons:             []string{msg},
					controlledExclusion: true,
				})
				continue
			}
		}

		bSum := summarizeCheckFindings(bSide, checkName)
		cSum := summarizeCheckFindings(cSide, checkName)
		status, summary := classifyCheckComparison(bSum, cSum)
		scored := true
		if orient != nil {
			var rule checkAvailabilityRule
			var err error
			if baseSrc.plan == candSrc.plan && bSide.target.Baseline != nil && bSide.target.Baseline.Candidate == cSide.target.Name {
				rule, err = baseSrc.plan.baselineRule(bSide.target.Name, caseRef, checkName)
			} else {
				removed, remaining := availabilitySkillPartitions(*orient, bSide.target.Skills, cSide.target.Skills)
				rule, err = checkRuleForAvailability(bCh, removed, remaining)
			}
			if err != nil {
				reason := fmt.Sprintf("grader error for %s: %v", caseRef, err)
				addUnverifiable(reason)
				compared = append(compared, ComparedCheck{
					Check: checkName, Type: bCh.Type, Category: bCh.Category, Actor: bCh.Actor,
					Status: CompareInconclusive, Summary: reason, GraderError: reason, Baseline: bSum, Candidate: cSum,
				})
				continue
			}
			scored = rule.scored
			if orient.withoutIsBaseline {
				bSum.Applies = boolPtr(rule.appliesWithoutSkill)
				bSum.ApplicabilityReason = rule.withoutReason
				cSum.Applies = boolPtr(rule.appliesWithSkill)
				cSum.ApplicabilityReason = rule.withReason
			} else {
				bSum.Applies = boolPtr(rule.appliesWithSkill)
				bSum.ApplicabilityReason = rule.withReason
				cSum.Applies = boolPtr(rule.appliesWithoutSkill)
				cSum.ApplicabilityReason = rule.withoutReason
			}
			bSum.Scored = boolPtr(rule.scored)
			bSum.ScoringReason = rule.scoringReason
			cSum.Scored = boolPtr(rule.scored)
			cSum.ScoringReason = rule.scoringReason
			if !rule.scored {
				status = CompareNotScored
				summary = fmt.Sprintf("baseline %s; candidate %s (%s)", formatOutcomeSummary(bSum), formatOutcomeSummary(cSum), rule.scoringReason)
			}
		}

		cc := ComparedCheck{
			Check:     checkName,
			Type:      bCh.Type,
			Category:  bCh.Category,
			Actor:     bCh.Actor,
			Status:    status,
			Summary:   summary,
			Baseline:  bSum,
			Candidate: cSum,
		}
		compared = append(compared, cc)
		if scored && (status == CompareRegression || status == CompareGain) {
			diff := CheckDifference{
				Case:              caseRef,
				CaseName:          bSide.caseName,
				Check:             checkName,
				Type:              bCh.Type,
				Category:          bCh.Category,
				Actor:             bCh.Actor,
				Status:            status,
				Summary:           summary,
				BaselineTrialIDs:  slices.Clone(bSide.trialIDs),
				CandidateTrialIDs: slices.Clone(cSide.trialIDs),
				Baseline:          bSum,
				Candidate:         cSum,
			}
			if status == CompareRegression {
				regressions = append(regressions, diff)
			} else {
				gains = append(gains, diff)
			}
		}
	}
	return compared, excluded, regressions, gains, nil
}

func summarizeCheckFindings(side *sideCaseData, checkName string) CheckOutcomeSummary {
	out := CheckOutcomeSummary{
		SetAside:   side.setAside,
		FindingIDs: []string{},
	}
	for _, ot := range side.countable {
		for _, f := range ot.trial.Findings {
			if f.Check != checkName {
				continue
			}
			out.Trials++
			if f.ID != "" {
				out.FindingIDs = append(out.FindingIDs, f.ID)
			}
			switch f.Outcome {
			case check.Passed:
				out.Passed++
			case check.Failed:
				out.Failed++
			case check.Inconclusive:
				out.Inconclusive++
			case check.GraderError:
				out.GraderErrors++
			case check.Ungraded:
				out.Ungraded++
			}
		}
	}
	return out
}

func classifyCheckComparison(base, cand CheckOutcomeSummary) (CheckCompareStatus, string) {
	baseDecided := base.Passed + base.Failed
	candDecided := cand.Passed + cand.Failed
	baseUndecided := base.Inconclusive + base.GraderErrors + base.Ungraded
	candUndecided := cand.Inconclusive + cand.GraderErrors + cand.Ungraded

	if baseDecided == 0 || candDecided == 0 {
		return CompareInconclusive, fmt.Sprintf("baseline %s; candidate %s (missing decided evidence)", formatOutcomeSummary(base), formatOutcomeSummary(cand))
	}
	bN := int64(base.Trials)
	cN := int64(cand.Trials)
	bMin := int64(base.Passed)
	bMax := int64(base.Passed + baseUndecided)
	cMin := int64(cand.Passed)
	cMax := int64(cand.Passed + candUndecided)
	switch {
	case cMax*bN < bMin*cN:
		return CompareRegression, fmt.Sprintf("baseline %s -> candidate %s", formatOutcomeSummary(base), formatOutcomeSummary(cand))
	case cMin*bN > bMax*cN:
		return CompareGain, fmt.Sprintf("baseline %s -> candidate %s", formatOutcomeSummary(base), formatOutcomeSummary(cand))
	case baseUndecided > 0 || candUndecided > 0:
		return CompareInconclusive, fmt.Sprintf("baseline %s; candidate %s (undecided trials remain)", formatOutcomeSummary(base), formatOutcomeSummary(cand))
	case base.Trials != cand.Trials || base.Passed != cand.Passed || base.Failed != cand.Failed || base.SetAside != cand.SetAside:
		return CompareUnchanged, fmt.Sprintf("baseline %s; candidate %s", formatOutcomeSummary(base), formatOutcomeSummary(cand))
	default:
		return CompareUnchanged, fmt.Sprintf("both %s", formatOutcomeSummary(base))
	}
}

func formatOutcomeSummary(s CheckOutcomeSummary) string {
	var parts []string
	if s.Passed > 0 {
		parts = append(parts, fmt.Sprintf("%d passed", s.Passed))
	}
	if s.Failed > 0 {
		parts = append(parts, fmt.Sprintf("%d failed", s.Failed))
	}
	if s.Inconclusive > 0 {
		parts = append(parts, fmt.Sprintf("%d inconclusive", s.Inconclusive))
	}
	if s.GraderErrors > 0 {
		parts = append(parts, fmt.Sprintf("%d grader error(s)", s.GraderErrors))
	}
	if s.Ungraded > 0 {
		parts = append(parts, fmt.Sprintf("%d ungraded", s.Ungraded))
	}
	if s.SetAside > 0 {
		parts = append(parts, fmt.Sprintf("%d set aside", s.SetAside))
	}
	if len(parts) == 0 {
		return "0 trials"
	}
	return strings.Join(parts, ", ")
}

func classifyCaseStatus(checks []ComparedCheck) CaseCompareStatus {
	hasReg, hasGain, hasInc := false, false, false
	scored := 0
	for _, c := range checks {
		if c.Status == CompareNotScored {
			continue
		}
		scored++
		switch c.Status {
		case CompareRegression:
			hasReg = true
		case CompareGain:
			hasGain = true
		case CompareInconclusive:
			hasInc = true
		}
	}
	if scored == 0 {
		return CaseInconclusive
	}
	switch {
	case hasReg && hasGain:
		return CaseMixed
	case hasReg:
		return CaseRegressed
	case hasGain:
		return CaseGained
	case hasInc:
		return CaseInconclusive
	default:
		return CaseUnchanged
	}
}

func mergeStringSets(a, b []string) []string {
	if len(a) == 0 && len(b) == 0 {
		return nil
	}
	out := make([]string, 0, len(a)+len(b))
	for _, s := range a {
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	for _, s := range b {
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

func formatCompareCommand(baseEvalID, candEvalID, change string, tags []string) string {
	parts := []string{"evalspan", "compare", baseEvalID, candEvalID, "--change", change}
	for _, tag := range tags {
		parts = append(parts, "--tag="+shellarg.Quote(tag))
	}
	return strings.Join(parts, " ")
}

func computeBatchComparisons(folder *home.Folder, r Result, sp *savedPlan, grades []GradeRecord) ([]ComparisonReport, []ComparisonSummary, error) {
	if sp == nil || len(sp.comparisons) == 0 {
		return nil, nil, nil
	}
	reports := make([]ComparisonReport, 0, len(sp.comparisons))
	summaries := make([]ComparisonSummary, 0, len(sp.comparisons))
	assessors := indexAssessors(grades)
	legacyBatch := len(r.Comparisons) != 0 && !batchUsesContributionSchema(r, sp)
	preInventory := len(r.Comparisons) != 0 && !legacyBatch && !hasFileInventory(r)
	for _, spec := range sp.comparisons {
		var legacy *ComparisonCounts
		if legacyBatch && isSkillAvailabilityChange(spec.Change) {
			legacy = new(ComparisonCounts)
		}
		rep, err := compareWithinBatch(folder, r, sp, assessors, spec, summaryValidation{preContributionCounts: legacy})
		if err != nil {
			return nil, nil, err
		}
		reports = append(reports, rep)
		summary := rep.Summary()
		if preInventory && isSkillAvailabilityChange(spec.Change) {
			historical, err := compareWithinBatch(folder, r, sp, assessors, spec, summaryValidation{preInventory: true})
			if err != nil {
				return nil, nil, err
			}
			summary = historical.Summary()
		}
		if legacy != nil {
			summary.Counts = *legacy
			summary.ContributionStatus, summary.ContributionReason = "", ""
		}
		summaries = append(summaries, summary)
	}
	return reports, summaries, nil
}

func batchUsesContributionSchema(r Result, sp *savedPlan) bool {
	for _, cmp := range r.Comparisons {
		if cmp.ContributionStatus != "" || cmp.ContributionReason != "" || cmp.Counts.UnscoredChecks != 0 {
			return true
		}
	}
	if sp != nil {
		for _, cmp := range sp.comparisons {
			if cmp.GeneratedBaseline() {
				return true
			}
		}
	}
	for _, e := range r.Evaluations {
		if e.Baseline != nil {
			return true
		}
		for _, t := range e.Trials {
			if t.LaunchCheckSkills != nil {
				return true
			}
		}
	}
	return false
}

func legacyAvailabilitySkillsMatch(change string, bSide, cSide *sideCaseData) bool {
	pick := func(o trialObservation) *[]string { return o.skills }
	bObs := collectObservedStringSets(bSide.countable, pick)
	cObs := collectObservedStringSets(cSide.countable, pick)
	if bObs.inconsistent || cObs.inconsistent || bObs.known != cObs.known {
		return false
	}
	bMap, cMap := skillMap(bSide.target.Skills), skillMap(cSide.target.Skills)
	added, removed, revised := diffNamedSnapshots(bMap, cMap, skillSnapshotEqual)
	if len(added)+len(removed)+len(revised) == 0 && slices.Equal(bObs.values, cObs.values) {
		return true
	}
	if change == "all-skills-availability" {
		return (len(bMap) == 0 || len(cMap) == 0) &&
			(len(bMap) != 0 || len(bObs.values) == 0) && (len(cMap) != 0 || len(cObs.values) == 0)
	}
	if len(revised) != 0 || len(added)+len(removed) != 1 {
		return false
	}
	if len(removed) == 1 {
		return legacyObservedSkillChange(removed[0], bSide.target.Skills, bObs.values, cObs.values)
	}
	return legacyObservedSkillChange(added[0], cSide.target.Skills, cObs.values, bObs.values)
}

func legacyObservedSkillChange(name string, skills []savedSkill, with, without []string) bool {
	matches := func(observed string) bool {
		return observed == name || slices.ContainsFunc(skills, func(s savedSkill) bool {
			return s.Name == name && s.FrontmatterName != "" && s.FrontmatterName == observed
		})
	}
	for _, observed := range without {
		if matches(observed) || !slices.Contains(with, observed) {
			return false
		}
	}
	return len(with) == len(without) || len(with) == len(without)+1 && slices.ContainsFunc(with, matches)
}

func legacyAvailabilityCounts(change string, baseSrc, candSrc compareSource, cases []string, baseCases, candCases map[string]*sideCaseData) (ComparisonCounts, error) {
	c := ComparisonCounts{Cases: len(cases)}
	for _, ref := range cases {
		b, cand := baseCases[ref], candCases[ref]
		if b == nil || cand == nil {
			c.ExcludedPairs++
			continue
		}
		pair, err := evaluateCasePair(ref, change, baseSrc, candSrc, b, cand, true)
		if err != nil {
			return ComparisonCounts{}, err
		}
		if len(pair.excludeReasons) > 0 || !legacyAvailabilitySkillsMatch(change, b, cand) {
			c.ExcludedPairs++
			continue
		}
		checks, excluded, _, _, err := compareCaseChecks(ref, baseSrc, candSrc, b, cand, change, nil, func(string) {}, func(ComparisonFact) {})
		if err != nil {
			return ComparisonCounts{}, err
		}
		c.ExcludedPairs += len(excluded)
		if len(checks) > 0 {
			c.ComparedCases++
		}
		c.ComparedChecks += len(checks)
		for _, cc := range checks {
			status := cc.Status
			if pair.originalSkillReadNote != "" {
				status = CompareInconclusive
			}
			switch status {
			case CompareRegression:
				c.Regressions++
			case CompareGain:
				c.Gains++
			case CompareUnchanged:
				c.Unchanged++
			case CompareInconclusive:
				c.Inconclusive++
			}
		}
	}
	return c, nil
}

func validateBatchComparisons(folder *home.Folder, r Result, sp *savedPlan, grades []GradeRecord) ([]ComparisonReport, error) {
	reports, want, err := computeBatchComparisons(folder, r, sp, grades)
	if err != nil {
		return nil, err
	}
	if !slices.Equal(r.Comparisons, want) {
		return nil, errors.New("comparison summary doesn't match the saved trials")
	}
	return reports, nil
}

func validateResultComparisonsSummary(batchID string, r Result, sp *savedPlan) error {
	if len(r.Comparisons) == 0 && (sp == nil || len(sp.comparisons) == 0) {
		return nil
	}
	if sp == nil {
		return fmt.Errorf("invalid result of batch %s: comparisons require plan.json", batchID)
	}
	if len(r.Comparisons) != len(sp.comparisons) {
		return fmt.Errorf("invalid result of batch %s: comparison summary doesn't match the saved plan", batchID)
	}
	for i, got := range r.Comparisons {
		spec := sp.comparisons[i]
		baseEval, ok := findEvaluationByTarget(r.Evaluations, spec.Baseline)
		if !ok {
			return fmt.Errorf("invalid result of batch %s: %w: target %q", batchID, ErrEvaluationNotFound, spec.Baseline)
		}
		candEval, ok := findEvaluationByTarget(r.Evaluations, spec.Candidate)
		if !ok {
			return fmt.Errorf("invalid result of batch %s: %w: target %q", batchID, ErrEvaluationNotFound, spec.Candidate)
		}
		wantBase := ComparisonSide{
			Batch:        r.Batch,
			EvaluationID: baseEval.ID,
			Target:       baseEval.Target,
			Adapter:      baseEval.Adapter,
			Model:        baseEval.Model,
		}
		wantCand := ComparisonSide{
			Batch:        r.Batch,
			EvaluationID: candEval.ID,
			Target:       candEval.Target,
			Adapter:      candEval.Adapter,
			Model:        candEval.Model,
		}
		wantCmd := formatCompareCommand(baseEval.ID, candEval.ID, spec.Change, nil)
		c := got.Counts
		validContribStatus := got.ContributionStatus == "" ||
			got.ContributionStatus == "verified" ||
			got.ContributionStatus == "inconclusive" ||
			got.ContributionStatus == "no_scored_checks" ||
			got.ContributionStatus == "excluded"
		if got.Change != spec.Change || got.Baseline != wantBase || got.Candidate != wantCand || got.CompareCommand != wantCmd ||
			!validContribStatus ||
			c.Cases < 0 || c.ComparedCases < 0 || c.ComparedCases > c.Cases ||
			c.ComparedChecks < 0 || c.UnscoredChecks < 0 || c.Regressions < 0 || c.Gains < 0 || c.Unchanged < 0 || c.Inconclusive < 0 || c.ExcludedPairs < 0 ||
			c.Regressions+c.Gains+c.Unchanged+c.Inconclusive != c.ComparedChecks {
			return fmt.Errorf("invalid result of batch %s: comparison summary doesn't match the saved plan", batchID)
		}
	}
	return nil
}

func validateResultComparisons(batchID string, folder *home.Folder, r Result, sp *savedPlan, grades []GradeRecord) ([]ComparisonReport, error) {
	if len(r.Comparisons) == 0 && (sp == nil || len(sp.comparisons) == 0) {
		return nil, nil
	}
	if sp == nil {
		return nil, fmt.Errorf("invalid result of batch %s: comparisons require plan.json", batchID)
	}
	if grades == nil {
		var err error
		grades, _, _, err = readGrades(folder, r)
		if err != nil {
			return nil, fmt.Errorf("the grades of batch %s can't be read: %w", batchID, err)
		}
	}
	reports, err := validateBatchComparisons(folder, r, sp, grades)
	if err != nil {
		return nil, fmt.Errorf("invalid result of batch %s: %w", batchID, err)
	}
	return reports, nil
}

func (s *SavedBatch) ChangedFindings(changes []string) map[string]bool {
	ids := map[string]bool{}
	for _, cmp := range s.Comparisons {
		if !slices.Contains(changes, cmp.Change) {
			continue
		}
		for _, diffs := range [][]CheckDifference{cmp.Regressions, cmp.Gains} {
			for _, d := range diffs {
				for _, id := range d.Baseline.FindingIDs {
					ids[id] = true
				}
				for _, id := range d.Candidate.FindingIDs {
					ids[id] = true
				}
			}
		}
	}
	return ids
}
