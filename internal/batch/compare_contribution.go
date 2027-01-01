package batch

import (
	"encoding/json"
	"fmt"
	"math"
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

func skillMatcherMatchSets(pattern *string, removed, remaining []savedSkill) (targetsRemoved, targetsRemaining, resolved bool) {
	if pattern == nil || strings.TrimSpace(*pattern) == "" {
		return true, false, true
	}
	if len(remaining) == 0 {
		return true, false, true
	}
	marshalCandidates := func(skills []savedSkill) ([]string, bool) {
		inputs := make([]string, 0, len(skills)*2)
		for _, sk := range skills {
			candidates := []string{sk.Name, "s:" + sk.Name}
			if sk.FrontmatterName != "" && sk.FrontmatterName != sk.Name {
				candidates = append(candidates, sk.FrontmatterName, "s:"+sk.FrontmatterName)
			}
			for _, name := range candidates {
				raw, err := json.Marshal(map[string]string{"skill": name})
				if err != nil {
					return nil, false
				}
				inputs = append(inputs, string(raw))
			}
		}
		return inputs, true
	}
	removedInputs, ok := marshalCandidates(removed)
	if !ok {
		return false, false, false
	}
	remainingInputs, ok := marshalCandidates(remaining)
	if !ok {
		return false, false, false
	}
	hitRemaining, err := check.MatchInputPatternAny(*pattern, remainingInputs)
	if err != nil {
		return false, false, false
	}
	hitRemoved, err := check.MatchInputPatternAny(*pattern, removedInputs)
	if err != nil {
		return false, false, false
	}
	return hitRemoved, hitRemaining, true
}

func skillMatcherTargetsOnlyRemoved(pattern *string, removed, remaining []savedSkill) bool {
	hitRemoved, hitRemaining, ok := skillMatcherMatchSets(pattern, removed, remaining)
	return ok && hitRemoved && !hitRemaining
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

func checkRuleForAvailability(ch savedCheck, removed, remaining []savedSkill) checkAvailabilityRule {
	switch ch.Arm {
	case "with-only":
		return checkAvailabilityRule{
			appliesWithSkill:    true,
			withReason:          "applies on the with-skill side (arm: with-only)",
			appliesWithoutSkill: false,
			withoutReason:       "does not apply without the skill (arm: with-only)",
			scored:              false,
			scoringReason:       "excluded from both scores (arm: with-only)",
		}
	case "both":
		return checkAvailabilityRule{
			appliesWithSkill:    true,
			withReason:          "applies on both sides (arm: both)",
			appliesWithoutSkill: true,
			withoutReason:       "applies on both sides (arm: both)",
			scored:              true,
			scoringReason:       "scored on both sides (arm: both)",
		}
	}
	if ch.Type == "tool_used" && ch.Tool == "Skill" {
		if ch.Min != nil && *ch.Min >= 1 {
			if skillMatcherTargetsOnlyRemoved(ch.InputMatch, removed, remaining) {
				return checkAvailabilityRule{
					appliesWithSkill:    true,
					withReason:          "applies on the with-skill side (requires skill activation)",
					appliesWithoutSkill: false,
					withoutReason:       "does not apply without the skill (requires skill activation)",
					scored:              false,
					scoringReason:       "excluded from both scores (default tool_used: Skill check)",
				}
			}
			return checkAvailabilityRule{
				appliesWithSkill:    true,
				withReason:          "applies on both sides (targets a skill staged on both sides)",
				appliesWithoutSkill: true,
				withoutReason:       "applies on both sides (targets a skill staged on both sides)",
				scored:              false,
				scoringReason:       "excluded from both scores (default tool_used: Skill check)",
			}
		}
		return checkAvailabilityRule{
			appliesWithSkill:    true,
			withReason:          "applies on both sides (does not require skill activation)",
			appliesWithoutSkill: true,
			withoutReason:       "applies on both sides (does not require skill activation)",
			scored:              false,
			scoringReason:       "excluded from both scores (default tool_used: Skill check)",
		}
	}
	if ch.Type == "tool_order" && (ch.Before.Tool == "Skill" || ch.After.Tool == "Skill") {
		beforeOnlyRemoved, beforeAnyRemoved := false, false
		if ch.Before.Tool == "Skill" {
			hr, hrem, ok := skillMatcherMatchSets(ch.Before.InputMatch, removed, remaining)
			beforeOnlyRemoved = ok && hr && !hrem
			beforeAnyRemoved = !ok || hr || !hrem
		}
		afterOnlyRemoved, afterAnyRemoved := false, false
		if ch.After.Tool == "Skill" {
			hr, hrem, ok := skillMatcherMatchSets(ch.After.InputMatch, removed, remaining)
			afterOnlyRemoved = ok && hr && !hrem
			afterAnyRemoved = !ok || hr || !hrem
		}
		if beforeOnlyRemoved || afterOnlyRemoved {
			return checkAvailabilityRule{
				appliesWithSkill:    true,
				withReason:          "applies on the with-skill side (requires skill activation)",
				appliesWithoutSkill: false,
				withoutReason:       "does not apply without the skill (requires skill activation)",
				scored:              false,
				scoringReason:       "excluded from both scores (requires skill activation)",
			}
		}
		if beforeAnyRemoved || afterAnyRemoved {
			return checkAvailabilityRule{
				appliesWithSkill:    true,
				withReason:          "applies on both sides (can match a skill staged on both sides)",
				appliesWithoutSkill: true,
				withoutReason:       "applies on both sides (can match a skill staged on both sides)",
				scored:              false,
				scoringReason:       "excluded from both scores (matches a removed skill)",
			}
		}
		return checkAvailabilityRule{
			appliesWithSkill:    true,
			withReason:          "applies on both sides (targets a skill staged on both sides)",
			appliesWithoutSkill: true,
			withoutReason:       "applies on both sides (targets a skill staged on both sides)",
			scored:              true,
			scoringReason:       "scored on both sides",
		}
	}
	return checkAvailabilityRule{
		appliesWithSkill:    true,
		withReason:          "applies on both sides",
		appliesWithoutSkill: true,
		withoutReason:       "applies on both sides",
		scored:              true,
		scoringReason:       "scored on both sides",
	}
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
		list := ot.trial.InvokedSkills
		if list == nil {
			list = ot.obs.invokedSkills
		}
		if list == nil {
			continue
		}
		for _, skill := range removedSkills {
			if skillObservedForAdapter(*list, targetSkills, skill, adapterName) {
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

	withInvoked := invokedRemovedSkills(withSide.countable, withSide.target.Skills, orient.removedSkills, withAdapter)
	withoutInvoked := invokedRemovedSkills(withoutSide.countable, withSide.target.Skills, orient.removedSkills, withoutAdapter)
	invokedNames := slices.Clone(withInvoked)
	if cmdSkill := promptStartsWithSkillCommand(withPrompt, withSide.target.Skills, orient.removedSkills, withAdapter); cmdSkill != "" && !slices.Contains(invokedNames, cmdSkill) {
		invokedNames = append(invokedNames, cmdSkill)
		slices.Sort(invokedNames)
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
		if len(withoutInvoked) > 0 {
			exclude(fmt.Sprintf("case %s shared task on the without-skill side still invoked skill %q; supply a shared task without the command", caseRef, strings.Join(withoutInvoked, ", ")))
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

func (w *weightedTotals) add(other weightedTotals) {
	w.passedWeight += other.passedWeight
	w.decidedWeight += other.decidedWeight
	w.undecidedWeight += other.undecidedWeight
	w.failedChecks += other.failedChecks
	w.passedChecks += other.passedChecks
}

func (w weightedTotals) score() (*float64, *string) {
	if w.decidedWeight <= 0 {
		reason := NoDecidedScoredChecksReason
		return nil, &reason
	}
	s := w.passedWeight / w.decidedWeight
	if w.failedChecks > 0 && s >= 1 {
		s = math.Nextafter(1, 0)
	} else if w.passedChecks > 0 && s <= 0 {
		s = math.SmallestNonzeroFloat64
	}
	s = stats.NormalizeZero(s)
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

func computeCaseContribution(
	bSide, cSide *sideCaseData,
	comparedChecks []ComparedCheck,
	inconclusiveReason string,
) (*CaseContribution, weightedTotals, weightedTotals) {
	scoredSet := map[string]bool{}
	excludedIndicators := 0
	for _, cc := range comparedChecks {
		if cc.Status == CompareNotScored {
			excludedIndicators++
		} else {
			scoredSet[cc.Check] = true
		}
	}
	contrib := &CaseContribution{
		ScoredChecks:        len(scoredSet),
		ExcludedIndicators:  excludedIndicators,
		BaselineAuthFailed:  sideAuthorizationFailed(bSide),
		CandidateAuthFailed: sideAuthorizationFailed(cSide),
	}
	if len(scoredSet) == 0 {
		reason := NoComparableScoredChecksReason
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
		if cs.Contribution.ScoredChecks == 0 {
			continue
		}
		if cs.Contribution.Verified {
			verifiedCases++
			verBase.add(baseTotals[i])
			verCand.add(candTotals[i])
		} else {
			unverifiedCases++
			if firstInconclusive == "" && cs.Contribution.InconclusiveReason != "" {
				firstInconclusive = cs.Contribution.InconclusiveReason
			}
		}
	}

	if summary.ScoredChecks == 0 {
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
