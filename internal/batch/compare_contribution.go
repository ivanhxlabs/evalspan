package batch

import (
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/ivanhxlabs/evalspan/internal/check"
	"github.com/ivanhxlabs/evalspan/internal/claudecode"
	"github.com/ivanhxlabs/evalspan/internal/stats"
)

const (
	NoComparableScoredChecksReason = "no comparable scored checks remain; excluded indicators are not restored"
	NoVerifiedComparedCasesReason  = "no verified comparable cases remain"
	UndecidedScoredChecksReason    = "undecided scored checks remain"
	NoDecidedScoredChecksReason    = "no decided scored checks"
)

type CaseContribution struct {
	Verified             bool     `json:"verified"`
	InconclusiveReason   string   `json:"inconclusiveReason,omitempty"`
	ScoredChecks         int      `json:"scoredChecks"`
	ExcludedIndicators   int      `json:"excludedIndicators"`
	BaselineScore        *float64 `json:"baselineScore"`
	BaselineScoreReason  *string  `json:"baselineScoreReason"`
	CandidateScore       *float64 `json:"candidateScore"`
	CandidateScoreReason *string  `json:"candidateScoreReason"`
	Delta                *float64 `json:"delta"`
	DeltaReason          *string  `json:"deltaReason"`
	BaselineAuthFailed   bool     `json:"baselineAuthorizationFailed"`
	CandidateAuthFailed  bool     `json:"candidateAuthorizationFailed"`
}

type ContributionSummary struct {
	Verified             bool     `json:"verified"`
	InconclusiveReason   string   `json:"inconclusiveReason,omitempty"`
	RemovedSkills        []string `json:"removedSkills,omitempty"`
	ScoredChecks         int      `json:"scoredChecks"`
	ExcludedIndicators   int      `json:"excludedIndicators"`
	BaselineScore        *float64 `json:"baselineScore"`
	BaselineScoreReason  *string  `json:"baselineScoreReason"`
	CandidateScore       *float64 `json:"candidateScore"`
	CandidateScoreReason *string  `json:"candidateScoreReason"`
	Delta                *float64 `json:"delta"`
	DeltaReason          *string  `json:"deltaReason"`
	BaselineAuthFailed   bool     `json:"baselineAuthorizationFailed"`
	CandidateAuthFailed  bool     `json:"candidateAuthorizationFailed"`
}

type checkAvailabilityRule struct {
	appliesWithSkill    bool
	withReason          string
	appliesWithoutSkill bool
	withoutReason       string
	scored              bool
	scoringReason       string
}

func isSkillAvailabilityChange(change string) bool {
	return change == "skill-availability" || change == "all-skills-availability"
}

func skillMatcherNames(skills []savedSkill) []string {
	var names []string
	for _, sk := range skills {
		names = append(names, sk.Name, "s:"+sk.Name)
		if sk.FrontmatterName != "" && sk.FrontmatterName != sk.Name {
			names = append(names, sk.FrontmatterName, "s:"+sk.FrontmatterName)
		}
	}
	return names
}

func availabilitySkillPartitions(orient availabilityOrientation, bSkills, cSkills []savedSkill) (removed, remaining []savedSkill) {
	withSkills, withoutSkills := cSkills, bSkills
	if !orient.withoutIsBaseline {
		withSkills, withoutSkills = bSkills, cSkills
	}
	withoutNames := make(map[string]bool, len(withoutSkills))
	for _, sk := range withoutSkills {
		withoutNames[sk.Name] = true
	}
	for _, sk := range withSkills {
		if withoutNames[sk.Name] {
			remaining = append(remaining, sk)
		} else {
			removed = append(removed, sk)
		}
	}
	return removed, remaining
}

type baselineCheck struct{ target, caseRef, check string }

type baselineRuleResult struct {
	rule checkAvailabilityRule
	err  error
}

func (sp *savedPlan) baselineRule(target, caseRef, name string) (checkAvailabilityRule, error) {
	key := baselineCheck{target, caseRef, name}
	if result, ok := sp.baselineRules[key]; ok {
		return result.rule, result.err
	}
	base := sp.targetsByName[target]
	candidate := sp.targetsByName[base.Baseline.Candidate]
	removed, remaining := availabilitySkillPartitions(availabilityOrientation{withoutIsBaseline: true}, base.Skills, candidate.Skills)
	rule, err := checkRuleForAvailability(sp.checks[caseRef][name], removed, remaining)
	if sp.baselineRules == nil {
		sp.baselineRules = make(map[baselineCheck]baselineRuleResult)
	}
	sp.baselineRules[key] = baselineRuleResult{rule, err}
	return rule, err
}

func checkRuleForAvailability(ch savedCheck, removed, remaining []savedSkill) (checkAvailabilityRule, error) {
	switch ch.Arm {
	case "with-only":
		return checkAvailabilityRule{
			appliesWithSkill:    true,
			withReason:          "applies on the with-skill side (arm: with-only)",
			appliesWithoutSkill: false,
			withoutReason:       "does not apply without the skill (arm: with-only)",
			scored:              false,
			scoringReason:       "excluded from both scores (arm: with-only)",
		}, nil
	case "both":
		return checkAvailabilityRule{
			appliesWithSkill:    true,
			withReason:          "applies on both sides (arm: both)",
			appliesWithoutSkill: true,
			withoutReason:       "applies on both sides (arm: both)",
			scored:              true,
			scoringReason:       "scored on both sides (arm: both)",
		}, nil
	}
	rule := checkAvailabilityRule{
		appliesWithSkill: true, appliesWithoutSkill: true,
		withReason: "applies on both sides", withoutReason: "applies on both sides",
		scored: true, scoringReason: "scored on both sides",
	}
	var matchers []check.ToolMatcher
	switch {
	case ch.Type == "tool_used" && ch.Tool == "Skill":
		rule.scored = false
		rule.scoringReason = "excluded from both scores (default tool_used: Skill check)"
		if ch.Min == nil || *ch.Min < 1 {
			return rule, nil
		}
		matchers = []check.ToolMatcher{{Tool: ch.Tool, InputMatch: ch.InputMatch, Result: ch.Result}}
	case ch.Type == "tool_order":
		matchers = []check.ToolMatcher{ch.Before, ch.After}
	default:
		return rule, nil
	}
	budget := check.NewSkillMatchBudget()
	for _, matcher := range matchers {
		if matcher.Tool != "Skill" {
			continue
		}
		hitRemoved, hitRemaining := len(removed) > 0, len(remaining) > 0
		if matcher.InputMatch != nil {
			var err error
			hitRemoved, hitRemaining, err = budget.Match(*matcher.InputMatch, skillMatcherNames(removed), skillMatcherNames(remaining))
			if err != nil {
				return checkAvailabilityRule{}, fmt.Errorf("check %q Skill input_match: %w", ch.Name, err)
			}
		}
		if !hitRemaining && (hitRemoved || len(remaining) == 0) {
			requires := "requires a skill request"
			if matcher.Result == check.ResultSucceeded {
				requires = "requires successful skill activation"
			}
			rule.appliesWithoutSkill = false
			rule.withReason = "applies on the with-skill side (" + requires + ")"
			rule.withoutReason = "does not apply without the skill (" + requires + ")"
		}
		if ch.Type == "tool_order" && (hitRemoved || !hitRemaining) {
			rule.scored = false
			rule.scoringReason = "excluded from both scores (not limited to retained skills)"
		}
	}
	return rule, nil
}

type availabilityOrientation struct {
	withoutIsBaseline bool
	removedSkills     []string
}

func resolveAvailabilityOrientation(change string, bSkills, cSkills []savedSkill) (availabilityOrientation, bool) {
	if !isSkillAvailabilityChange(change) {
		return availabilityOrientation{}, false
	}
	bMap := skillMap(bSkills)
	cMap := skillMap(cSkills)
	added, removed, revised := diffNamedSnapshots(bMap, cMap, skillSnapshotEqual)
	if len(revised) > 0 {
		return availabilityOrientation{}, false
	}
	switch change {
	case "skill-availability":
		if len(added) == 1 && len(removed) == 0 {
			return availabilityOrientation{withoutIsBaseline: true, removedSkills: added}, true
		}
		if len(removed) == 1 && len(added) == 0 {
			return availabilityOrientation{withoutIsBaseline: false, removedSkills: removed}, true
		}
	case "all-skills-availability":
		if len(bMap) == 0 && len(cMap) > 0 {
			return availabilityOrientation{withoutIsBaseline: true, removedSkills: added}, true
		}
		if len(cMap) == 0 && len(bMap) > 0 {
			return availabilityOrientation{withoutIsBaseline: false, removedSkills: removed}, true
		}
	}
	return availabilityOrientation{}, false
}

func skillNamesFor(targetSkills []savedSkill, skillName, adapterName string) []string {
	var names []string
	add := func(s string) {
		if s != "" && !slices.Contains(names, s) {
			names = append(names, s)
		}
	}
	add(skillName)
	if adapterName == claudecode.Name {
		add("s:" + skillName)
	}
	for _, sk := range targetSkills {
		if sk.Name != skillName {
			continue
		}
		if sk.FrontmatterName != "" {
			add(sk.FrontmatterName)
			if adapterName == claudecode.Name {
				add("s:" + sk.FrontmatterName)
			}
		}
	}
	return names
}

func skillObservedForAdapter(observed []string, targetSkills []savedSkill, skillName, adapterName string) bool {
	for _, candidate := range skillNamesFor(targetSkills, skillName, adapterName) {
		if slices.Contains(observed, candidate) {
			return true
		}
	}
	return false
}

func skillOrDuplicateObservedForAdapter(observed []string, targetSkills []savedSkill, skillName, adapterName string) bool {
	if skillObservedForAdapter(observed, targetSkills, skillName, adapterName) {
		return true
	}
	if adapterName != claudecode.Name {
		return false
	}
	bare := []string{skillName}
	for _, sk := range targetSkills {
		if sk.Name == skillName && sk.FrontmatterName != "" && !slices.Contains(bare, sk.FrontmatterName) {
			bare = append(bare, sk.FrontmatterName)
		}
	}
	for _, entry := range observed {
		if idx := strings.LastIndexByte(entry, ':'); idx > 0 && slices.Contains(bare, entry[idx+1:]) {
			return true
		}
	}
	return false
}

func skillsOnlyDifferBySkillTool(bSkills, cSkills []savedSkill, bTools, cTools []string) bool {
	if (len(bSkills) == 0) == (len(cSkills) == 0) {
		return false
	}
	withoutTools, withTools := bTools, cTools
	if len(cSkills) == 0 {
		withoutTools, withTools = cTools, bTools
	}
	if slices.Contains(withoutTools, "Skill") {
		return false
	}
	expected := normalizeStringList(append(slices.Clone(withoutTools), "Skill"))
	return slices.Equal(expected, normalizeStringList(withTools))
}

func invokedRemovedSkills(trials []observedTrial, targetSkills []savedSkill, removedSkills []string, adapterName string) []string {
	if len(trials) == 0 || len(removedSkills) == 0 {
		return nil
	}
	var invoked []string
	for _, ot := range trials {
		list := ot.obs.invokedSkills
		if list == nil {
			continue
		}
		for _, skill := range removedSkills {
			if skillOrDuplicateObservedForAdapter(*list, targetSkills, skill, adapterName) {
				if !slices.Contains(invoked, skill) {
					invoked = append(invoked, skill)
				}
			}
		}
	}
	slices.Sort(invoked)
	return invoked
}

func promptCommandToken(prompt string) string {
	trimmed := strings.TrimLeftFunc(prompt, func(r rune) bool { return unicode.IsSpace(r) || r == '\ufeff' })
	if trimmed == "" {
		return ""
	}
	fields := strings.Fields(trimmed)
	if len(fields) == 0 {
		return ""
	}
	return fields[0]
}

func promptStartsWithSkillCommand(prompt string, targetSkills []savedSkill, removedSkills []string, adapterName string) string {
	token := promptCommandToken(prompt)
	if token == "" {
		return ""
	}
	var cmd string
	switch {
	case strings.HasPrefix(token, "/skill:"):
		cmd = strings.TrimPrefix(token, "/skill:")
	case strings.HasPrefix(token, "/"):
		cmd = strings.TrimPrefix(token, "/")
	case strings.HasPrefix(token, "$"):
		cmd = strings.TrimPrefix(token, "$")
	default:
		return ""
	}
	if cmd == "" {
		return ""
	}
	suffix := ""
	if strings.HasPrefix(token, "/") && !strings.HasPrefix(token, "/skill:") {
		if idx := strings.LastIndex(cmd, ":"); idx > 0 && idx < len(cmd)-1 {
			suffix = cmd[idx+1:]
		}
	}
	for _, skill := range removedSkills {
		for _, name := range skillNamesFor(targetSkills, skill, adapterName) {
			if cmd == name || (suffix != "" && suffix == name) {
				return skill
			}
		}
	}
	return ""
}

func effectiveCasePrompt(caseRef string, side *sideCaseData) (prompt string, declaredShared bool, drifted bool) {
	basePrompt := side.savedCase.Prompt
	if side.target != nil && side.target.Baseline != nil {
		if shared, ok := side.target.Baseline.SharedTasks[caseRef]; ok {
			basePrompt = shared
			declaredShared = true
		}
	}
	for _, ot := range side.countable {
		if ot.trial.Asked != basePrompt {
			drifted = true
		}
	}
	return basePrompt, declaredShared, drifted
}

func checkPromptAndSharedTask(
	caseRef, change string,
	baseSrc, candSrc compareSource,
	bSide, cSide *sideCaseData,
	res *casePairCheck,
	exclude func(string),
) {
	bPrompt, bShared, bDrifted := effectiveCasePrompt(caseRef, bSide)
	cPrompt, cShared, cDrifted := effectiveCasePrompt(caseRef, cSide)
	if bDrifted || cDrifted {
		summary := fmt.Sprintf("case %s recorded trial prompt did not match the saved plan prompt", caseRef)
		res.changed = append(res.changed, ComparisonFact{Field: "prompt", Summary: summary, Case: caseRef})
		exclude(summary)
		return
	}

	excludePromptChanged := func() {
		if bPrompt == cPrompt {
			return
		}
		msg := fmt.Sprintf("case %s prompt changed between baseline and candidate", caseRef)
		res.changed = append(res.changed, ComparisonFact{Field: "prompt", Summary: msg, Case: caseRef})
		exclude(msg)
	}

	if !isSkillAvailabilityChange(change) {
		excludePromptChanged()
		return
	}

	orient, ok := resolveAvailabilityOrientation(change, bSide.target.Skills, cSide.target.Skills)
	if !ok {
		excludePromptChanged()
		return
	}

	withSide, withoutSide := cSide, bSide
	withAdapter, withoutAdapter := candSrc.eval.Adapter, baseSrc.eval.Adapter
	withPrompt, withoutPrompt := cPrompt, bPrompt
	withoutDeclaredShared := bShared
	if !orient.withoutIsBaseline {
		withSide, withoutSide = bSide, cSide
		withAdapter, withoutAdapter = baseSrc.eval.Adapter, candSrc.eval.Adapter
		withPrompt, withoutPrompt = bPrompt, cPrompt
		withoutDeclaredShared = cShared
	}

	if withoutDeclaredShared {
		var mismatch string
		switch {
		case withoutSide.target.Baseline.Candidate != withSide.target.Name:
			mismatch = "candidate target"
		case withoutSide.savedCase.Prompt != withPrompt:
			mismatch = "candidate prompt"
		}
		if mismatch != "" {
			msg := fmt.Sprintf("case %s shared task was declared for a different %s", caseRef, mismatch)
			res.changed = append(res.changed, ComparisonFact{Field: "prompt", Summary: msg, Case: caseRef})
			exclude(msg)
			return
		}
	}

	withInvoked := invokedRemovedSkills(withSide.countable, withSide.target.Skills, orient.removedSkills, withAdapter)
	withoutInvoked := invokedRemovedSkills(withoutSide.countable, withSide.target.Skills, orient.removedSkills, withoutAdapter)
	invokedNames := slices.Clone(withInvoked)
	if cmdSkill := promptStartsWithSkillCommand(withPrompt, withSide.target.Skills, orient.removedSkills, withAdapter); cmdSkill != "" && !slices.Contains(invokedNames, cmdSkill) {
		invokedNames = append(invokedNames, cmdSkill)
		slices.Sort(invokedNames)
	}

	if len(withoutInvoked) > 0 {
		exclude(fmt.Sprintf("case %s without-skill side invoked skill %q; supply a shared task without the command", caseRef, strings.Join(withoutInvoked, ", ")))
		return
	}
	if len(invokedNames) > 0 {
		if withPrompt == withoutPrompt {
			exclude(fmt.Sprintf("case %s prompt invoked skill %q and needs a shared task without the command, so this comparison doesn't apply", caseRef, strings.Join(invokedNames, ", ")))
			return
		}
		if !withoutDeclaredShared {
			res.changed = append(res.changed, ComparisonFact{
				Field:   "prompt",
				Summary: fmt.Sprintf("case %s prompt changed between baseline and candidate without a declared shared task", caseRef),
				Case:    caseRef,
			})
			exclude(fmt.Sprintf("case %s prompt invoked skill %q and needs a declared shared task without the command, so this comparison doesn't apply", caseRef, strings.Join(invokedNames, ", ")))
			return
		}
		if cmdSkill := promptStartsWithSkillCommand(withoutPrompt, withSide.target.Skills, orient.removedSkills, withoutAdapter); cmdSkill != "" {
			exclude(fmt.Sprintf("case %s shared task on the without-skill side still starts with a command for skill %q; supply a shared task without the command", caseRef, cmdSkill))
			return
		}
		note := fmt.Sprintf("case %s: with-skill side invoked skill %q via the prompt; without-skill baseline ran the declared shared task without the command", caseRef, strings.Join(invokedNames, ", "))
		res.changed = append(res.changed, ComparisonFact{
			Field:   "prompt",
			Summary: note,
			Case:    caseRef,
		})
		res.disclosures = append(res.disclosures, note)
		res.caseDisclosures = append(res.caseDisclosures, note)
		return
	}

	excludePromptChanged()
}

type weightedTotals struct {
	passedWeight    float64
	decidedWeight   float64
	undecidedWeight float64
	failedChecks    int
	passedChecks    int
}

func (w *weightedTotals) addPaired(other weightedTotals, weight float64) {
	w.passedWeight += (other.passedWeight / other.decidedWeight) * weight
	w.decidedWeight += weight
	w.failedChecks += other.failedChecks
	w.passedChecks += other.passedChecks
}

func (w weightedTotals) score() (*float64, *string) {
	if w.decidedWeight <= 0 {
		reason := NoDecidedScoredChecksReason
		return nil, &reason
	}
	s := weightedRatio(w.passedWeight, w.decidedWeight, w.passedChecks, w.failedChecks)
	return &s, nil
}

func sideWeightedTotals(side *sideCaseData, scoredChecks map[string]bool) weightedTotals {
	var totals weightedTotals
	for _, ot := range side.countable {
		for _, f := range ot.trial.Findings {
			if !scoredChecks[f.Check] {
				continue
			}
			w := findingWeight(f)
			switch f.Outcome {
			case check.Passed:
				totals.passedWeight += w
				totals.decidedWeight += w
				totals.passedChecks++
			case check.Failed:
				totals.decidedWeight += w
				totals.failedChecks++
			default:
				totals.undecidedWeight += w
			}
		}
	}
	return totals
}

func sideAuthorizationFailed(side *sideCaseData) bool {
	if side == nil {
		return false
	}
	for _, ot := range side.countable {
		for _, f := range ot.trial.Findings {
			if f.Category == "authorization" && f.Outcome == check.Failed {
				return true
			}
		}
	}
	return false
}

func isSkillIndicatorCheck(ch savedCheck, removed, remaining []savedSkill) bool {
	if ch.Category == "activation" || (ch.Type == "tool_used" && ch.Tool == "Skill") {
		return true
	}
	if ch.Type == "tool_order" && (ch.Before.Tool == "Skill" || ch.After.Tool == "Skill") {
		unforced := ch
		unforced.Arm = ""
		rule, err := checkRuleForAvailability(unforced, removed, remaining)
		return err != nil || !rule.scored
	}
	return false
}

func sharedOutcomeGap(compared []ComparedCheck, checks map[string]savedCheck, removed, remaining []savedSkill) (string, map[string]bool) {
	var indicator, shared bool
	var indicatorGain, indicatorLoss, sharedGain, sharedLoss bool
	indicators := map[string]bool{}
	for _, cc := range compared {
		if cc.Status == CompareNotScored || cc.GraderError != "" {
			continue
		}
		ch := checks[cc.Check]
		if isSkillIndicatorCheck(ch, removed, remaining) {
			indicator = true
			indicators[cc.Check] = true
			indicatorGain = indicatorGain || cc.Status == CompareGain
			indicatorLoss = indicatorLoss || cc.Status == CompareRegression
		} else {
			shared = true
			sharedGain = sharedGain || cc.Status == CompareGain
			sharedLoss = sharedLoss || cc.Status == CompareRegression
		}
	}
	if indicator && !shared {
		return "scored skill indicators alone do not measure a shared task outcome", indicators
	}
	if indicatorGain && (!sharedGain || sharedLoss) || indicatorLoss && (!sharedLoss || sharedGain) {
		return "the change in scored skill indicators is not supported by the shared task outcomes", indicators
	}
	return "", nil
}

func computeCaseContribution(
	bSide, cSide *sideCaseData,
	comparedChecks []ComparedCheck,
	inconclusiveReason string,
) (*CaseContribution, weightedTotals, weightedTotals) {
	scoredSet := map[string]bool{}
	excludedIndicators := 0
	var graderError string
	for _, cc := range comparedChecks {
		switch {
		case cc.GraderError != "":
			if graderError == "" {
				graderError = cc.GraderError
			}
		case cc.Status == CompareNotScored:
			excludedIndicators++
		default:
			scoredSet[cc.Check] = true
		}
	}
	contrib := &CaseContribution{
		ScoredChecks:        len(scoredSet),
		ExcludedIndicators:  excludedIndicators,
		BaselineAuthFailed:  sideAuthorizationFailed(bSide),
		CandidateAuthFailed: sideAuthorizationFailed(cSide),
	}
	if len(scoredSet) == 0 || graderError != "" {
		reason := NoComparableScoredChecksReason
		if graderError != "" {
			reason = graderError
		}
		contrib.Verified = false
		contrib.InconclusiveReason = reason
		contrib.BaselineScoreReason = &reason
		contrib.CandidateScoreReason = &reason
		contrib.DeltaReason = &reason
		return contrib, weightedTotals{}, weightedTotals{}
	}
	bTotals := sideWeightedTotals(bSide, scoredSet)
	cTotals := sideWeightedTotals(cSide, scoredSet)
	contrib.BaselineScore, contrib.BaselineScoreReason = bTotals.score()
	contrib.CandidateScore, contrib.CandidateScoreReason = cTotals.score()
	switch {
	case inconclusiveReason != "":
		reason := inconclusiveReason
		contrib.Verified = false
		contrib.InconclusiveReason = reason
		contrib.DeltaReason = &reason
	case bTotals.undecidedWeight > 0 || cTotals.undecidedWeight > 0:
		reason := UndecidedScoredChecksReason
		contrib.Verified = false
		contrib.InconclusiveReason = reason
		contrib.DeltaReason = &reason
	case contrib.BaselineScore == nil || contrib.CandidateScore == nil:
		reason := NoDecidedScoredChecksReason
		contrib.Verified = false
		contrib.InconclusiveReason = reason
		contrib.DeltaReason = &reason
	default:
		contrib.Verified = true
		d := stats.NormalizeZero(*contrib.CandidateScore - *contrib.BaselineScore)
		contrib.Delta = &d
	}
	return contrib, bTotals, cTotals
}

func computeReportContribution(
	cases []ComparedCase,
	baseTotals, candTotals []weightedTotals,
	removedSkills []string,
	baseAuthFailed, candAuthFailed bool,
) *ContributionSummary {
	summary := &ContributionSummary{
		RemovedSkills:       slices.Clone(removedSkills),
		BaselineAuthFailed:  baseAuthFailed,
		CandidateAuthFailed: candAuthFailed,
	}
	if len(cases) == 0 {
		reason := NoVerifiedComparedCasesReason
		summary.Verified = false
		summary.InconclusiveReason = reason
		summary.BaselineScoreReason = &reason
		summary.CandidateScoreReason = &reason
		summary.DeltaReason = &reason
		return summary
	}

	var verBase, verCand weightedTotals
	verifiedCases := 0
	unverifiedCases := 0
	var firstInconclusive string
	for i, cs := range cases {
		if cs.Contribution == nil {
			continue
		}
		summary.ScoredChecks += cs.Contribution.ScoredChecks
		summary.ExcludedIndicators += cs.Contribution.ExcludedIndicators
		if cs.Contribution.InconclusiveReason == NoComparableScoredChecksReason {
			continue
		}
		if cs.Contribution.Verified {
			verifiedCases++
			pairedWeight := min(baseTotals[i].decidedWeight, candTotals[i].decidedWeight)
			verBase.addPaired(baseTotals[i], pairedWeight)
			verCand.addPaired(candTotals[i], pairedWeight)
		} else {
			unverifiedCases++
			if firstInconclusive == "" && cs.Contribution.InconclusiveReason != "" {
				firstInconclusive = cs.Contribution.InconclusiveReason
			}
		}
	}

	if summary.ScoredChecks == 0 && unverifiedCases == 0 {
		reason := NoComparableScoredChecksReason
		summary.Verified = false
		summary.InconclusiveReason = reason
		summary.BaselineScoreReason = &reason
		summary.CandidateScoreReason = &reason
		summary.DeltaReason = &reason
		return summary
	}

	if verifiedCases == 0 || unverifiedCases > 0 {
		reason := firstInconclusive
		if reason == "" {
			reason = NoVerifiedComparedCasesReason
		}
		summary.Verified = false
		summary.InconclusiveReason = reason
		summary.BaselineScoreReason = &reason
		summary.CandidateScoreReason = &reason
		summary.DeltaReason = &reason
		return summary
	}

	bScore, bReason := verBase.score()
	cScore, cReason := verCand.score()
	summary.BaselineScore, summary.BaselineScoreReason = bScore, bReason
	summary.CandidateScore, summary.CandidateScoreReason = cScore, cReason
	if bScore != nil && cScore != nil {
		summary.Verified = true
		d := stats.NormalizeZero(*cScore - *bScore)
		summary.Delta = &d
	} else {
		reason := NoDecidedScoredChecksReason
		summary.Verified = false
		summary.InconclusiveReason = reason
		summary.DeltaReason = &reason
	}
	return summary
}

func contributionStatusForSummary(r ComparisonReport) (status, reason string) {
	if r.Contribution == nil {
		return "", ""
	}
	if r.Contribution.Verified {
		return "verified", ""
	}
	if r.Contribution.InconclusiveReason == NoComparableScoredChecksReason {
		return "no_scored_checks", r.Contribution.InconclusiveReason
	}
	if len(r.Cases) == 0 && len(r.Excluded) > 0 {
		return "excluded", strings.Join(r.Excluded[0].Reasons, "; ")
	}
	return "inconclusive", r.Contribution.InconclusiveReason
}

func boolPtr(v bool) *bool { return &v }
