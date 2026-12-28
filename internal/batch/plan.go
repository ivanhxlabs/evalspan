package batch

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/check"
	"github.com/ivanhxlabs/evalspan/internal/events"
	"github.com/ivanhxlabs/evalspan/internal/home"
	"github.com/ivanhxlabs/evalspan/internal/plan"
	"github.com/ivanhxlabs/evalspan/internal/strictjson"
)

type savedPlan struct {
	checks        map[string]map[string]savedCheck
	pinnedModels  map[string]string
	tags          map[string][]string
	targets       []string
	targetsByName map[string]savedTarget
	casesByRef    map[string]savedCase
	caseOrder     []string
	comparisons   []plan.Comparison
	agentAliases  map[string]map[string][]string
	suites        []SuitePlan
	suitePlanned  map[string]int
	totalTrials   int
	emptySuite    string
}

type savedPlanFile struct {
	Path         string            `json:"path"`
	Trials       *int              `json:"trials,omitempty" nullable:"no"`
	Suites       []savedSuite      `json:"suites"`
	Targets      []savedTarget     `json:"targets"`
	Cases        []savedCase       `json:"cases"`
	Comparisons  []plan.Comparison `json:"comparisons,omitempty" added:"162"`
	PrivateFiles []string          `json:"privateFiles" added:"125"`
}

type savedSuite struct {
	Alias  string `json:"alias"`
	Format string `json:"format"`
	File   string `json:"file"`
}

type savedTarget struct {
	Name         string                 `json:"name"`
	Adapter      string                 `json:"adapter"`
	Model        string                 `json:"model"`
	Effort       string                 `json:"effort" added:"122"`
	TurnLimit    *string                `json:"turnLimit,omitempty" added:"132" nullable:"no"`
	Skills       []savedSkill           `json:"skills,omitempty" added:"133"`
	Agents       []savedAgent           `json:"agents,omitempty" added:"140"`
	ContextFiles json.RawMessage        `json:"contextFiles,omitempty" added:"243"`
	Sources      map[string]plan.Source `json:"sources" added:"131"`
}

type savedAgent struct {
	Name            string   `json:"name"`
	FrontmatterName string   `json:"frontmatterName,omitempty"`
	Definition      string   `json:"definition"`
	RealPath        string   `json:"realPath"`
	Allow           []string `json:"allow"`
	SHA256          string   `json:"sha256"`
	PinnedSHA256    string   `json:"pinnedSha256,omitempty"`
}

type savedSkill struct {
	Name            string   `json:"name"`
	FrontmatterName string   `json:"frontmatterName,omitempty"`
	Path            string   `json:"path"`
	RealPath        string   `json:"realPath"`
	Use             string   `json:"use,omitempty"`
	Included        []string `json:"included"`
	LeftOut         []string `json:"leftOut"`
	SHA256          string   `json:"sha256"`
	PinnedSHA256    string   `json:"pinnedSha256,omitempty"`
}

type savedInput struct {
	Entry string `json:"entry"`
	Root  string `json:"root" added:"214"`
	From  string `json:"from"`
	To    string `json:"to"`
	Dir   bool   `json:"dir"`
}

type savedSetup struct {
	Entry string `json:"entry"`
	Root  string `json:"root" added:"214"`
	Path  string `json:"path"`
}

type savedCase struct {
	Suite              string          `json:"suite"`
	ID                 int64           `json:"id"`
	Key                string          `json:"key,omitempty" added:"132"`
	Name               string          `json:"name,omitempty"`
	Description        string          `json:"description,omitempty" added:"132"`
	ExpectedOutcome    string          `json:"expectedOutcome,omitempty" added:"132"`
	Tags               []string        `json:"tags,omitempty" added:"132"`
	SkillName          string          `json:"skillName,omitempty" added:"133"`
	Prompt             string          `json:"prompt"`
	PinnedModel        string          `json:"pinnedModel,omitempty" added:"132"`
	Runs               int             `json:"runs"`
	MaxTurns           *int            `json:"maxTurns,omitempty" added:"132" nullable:"no"`
	TimeoutSeconds     *int            `json:"timeoutSeconds,omitempty" added:"132" nullable:"no"`
	Plugins            []string        `json:"plugins,omitempty" added:"132"`
	AllowedTools       *[]string       `json:"allowedTools,omitempty" added:"132" nullable:"no"`
	DisallowedTools    []string        `json:"disallowedTools,omitempty" added:"132"`
	AppendSystemPrompt string          `json:"appendSystemPrompt,omitempty" added:"132"`
	AddDirs            []string        `json:"addDirs,omitempty" added:"132"`
	HistoryFile        string          `json:"historyFile,omitempty" added:"132"`
	History            json.RawMessage `json:"history,omitempty" added:"135"`
	Inputs             []savedInput    `json:"inputs" added:"129"`
	Setup              json.RawMessage `json:"setup" added:"129"`
	EnvNames           *[]string       `json:"env" added:"122"`
	Checks             []savedCheck    `json:"checks"`
}

func (c savedCase) ref() string {
	if c.Key != "" {
		return c.Suite + ":" + c.Key
	}
	return c.Suite + ":" + strconv.FormatInt(c.ID, 10)
}

func validateSavedSetup(raw json.RawMessage) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	var legacyPath string
	if err := strictjson.Decode(trimmed, &legacyPath); err == nil {
		return nil
	}
	var setup savedSetup
	if err := strictjson.DecodeRecord(trimmed, &setup); err != nil {
		return err
	}
	return nil
}

func readSavedPlan(folder *home.Folder) (*savedPlan, error) {
	data, err := folder.ReadFile("plan.json")
	if err != nil {
		return nil, err
	}
	return parseSavedPlan(data)
}

func parseSavedPlan(data []byte) (*savedPlan, error) {
	var saved savedPlanFile
	if err := strictjson.DecodeRecord(data, &saved); err != nil {
		return nil, fmt.Errorf("invalid saved plan: %w", err)
	}
	if saved.Trials != nil && *saved.Trials < 1 {
		return nil, fmt.Errorf(`saved plan "trials" (%d) must be at least 1`, *saved.Trials)
	}
	if len(saved.Suites) == 0 {
		return nil, errors.New(`saved plan "suites" must not be empty`)
	}
	if len(saved.Targets) == 0 {
		return nil, errors.New(`saved plan "targets" must not be empty`)
	}
	targetAgents := make([]map[string]bool, len(saved.Targets))
	targetNames := make([]string, 0, len(saved.Targets))
	targetsByName := make(map[string]savedTarget, len(saved.Targets))
	agentAliases := make(map[string]map[string][]string, len(saved.Targets))
	foldedTargets := make(map[string]bool, len(saved.Targets))
	for i, target := range saved.Targets {
		if !plan.ValidName(target.Name) {
			return nil, fmt.Errorf("saved plan has invalid target name %q", target.Name)
		}
		folded := strings.ToLower(target.Name)
		if foldedTargets[folded] {
			return nil, fmt.Errorf("saved plan has duplicate target %q", target.Name)
		}
		foldedTargets[folded] = true
		targetNames = append(targetNames, target.Name)
		targetsByName[target.Name] = target
		if target.TurnLimit != nil && *target.TurnLimit != "use-time-limit" {
			return nil, fmt.Errorf("saved plan target %q has invalid turnLimit", target.Name)
		}
		if len(target.ContextFiles) > 0 {
			if bytes.Equal(bytes.TrimSpace(target.ContextFiles), []byte("null")) {
				return nil, fmt.Errorf(`saved plan target %q "contextFiles" must not be null`, target.Name)
			}
			var v any
			if err := strictjson.DecodeOpen(target.ContextFiles, &v); err != nil {
				return nil, fmt.Errorf(`saved plan target %q "contextFiles": %w`, target.Name, err)
			}
		}
		seenSkills := make(map[string]bool, len(target.Skills))
		for _, skill := range target.Skills {
			if !plan.ValidName(skill.Name) || !plan.IsValidSHA256(skill.SHA256) || strings.ContainsRune(skill.FrontmatterName, 0) {
				return nil, fmt.Errorf("saved plan target %q has invalid skill %q", target.Name, skill.Name)
			}
			foldedSkill := strings.ToLower(skill.Name)
			if seenSkills[foldedSkill] {
				return nil, fmt.Errorf("saved plan target %q has duplicate skill %q", target.Name, skill.Name)
			}
			seenSkills[foldedSkill] = true
			if skill.Use != "" && skill.Use != "discovery" && skill.Use != "explicit" {
				return nil, fmt.Errorf("saved plan target %q skill %q has invalid use %q", target.Name, skill.Name, skill.Use)
			}
			if strings.TrimSpace(skill.Path) == "" || strings.ContainsRune(skill.Path, 0) || filepath.IsAbs(skill.Path) {
				return nil, fmt.Errorf("saved plan target %q skill %q has invalid path", target.Name, skill.Name)
			}
			if !filepath.IsAbs(skill.RealPath) || strings.ContainsRune(skill.RealPath, 0) {
				return nil, fmt.Errorf("saved plan target %q skill %q has invalid realPath", target.Name, skill.Name)
			}
			if err := plan.ValidateSkillFiles(skill.Included); err != nil {
				return nil, fmt.Errorf("saved plan target %q skill %q included files: %w", target.Name, skill.Name, err)
			}
			seenExact := make(map[string]bool, len(skill.Included)+len(skill.LeftOut))
			for _, rel := range skill.Included {
				seenExact[rel] = true
			}
			for _, rel := range skill.LeftOut {
				if err := check.CheckRelative(rel, false); err != nil {
					return nil, fmt.Errorf("saved plan target %q skill %q has invalid leftOut file %q", target.Name, skill.Name, rel)
				}
				if seenExact[rel] {
					return nil, fmt.Errorf("saved plan target %q skill %q has duplicate leftOut file %q", target.Name, skill.Name, rel)
				}
				seenExact[rel] = true
			}
			if skill.PinnedSHA256 != "" && (!plan.IsValidSHA256(skill.PinnedSHA256) || skill.PinnedSHA256 != skill.SHA256) {
				return nil, fmt.Errorf("saved plan target %q skill %q has invalid pinnedSha256", target.Name, skill.Name)
			}
		}
		seenAgents := make(map[string]bool, len(target.Agents))
		definedAgents := make(map[string]bool, len(target.Agents))
		for _, ag := range target.Agents {
			if !plan.ValidName(ag.Name) || strings.EqualFold(ag.Name, events.Caller) || !plan.IsValidSHA256(ag.SHA256) || strings.ContainsRune(ag.FrontmatterName, 0) {
				return nil, fmt.Errorf("saved plan target %q has invalid agent %q", target.Name, ag.Name)
			}
			foldedAgent := strings.ToLower(ag.Name)
			if seenAgents[foldedAgent] {
				return nil, fmt.Errorf("saved plan target %q has duplicate agent %q", target.Name, ag.Name)
			}
			seenAgents[foldedAgent] = true
			definedAgents[ag.Name] = true
			if strings.TrimSpace(ag.Definition) == "" || strings.ContainsRune(ag.Definition, 0) || filepath.IsAbs(ag.Definition) {
				return nil, fmt.Errorf("saved plan target %q agent %q has invalid definition", target.Name, ag.Name)
			}
			if !filepath.IsAbs(ag.RealPath) || strings.ContainsRune(ag.RealPath, 0) {
				return nil, fmt.Errorf("saved plan target %q agent %q has invalid realPath", target.Name, ag.Name)
			}
			if err := plan.ValidateAgentAllow(ag.Allow); err != nil {
				return nil, fmt.Errorf("saved plan target %q agent %q allow: %w", target.Name, ag.Name, err)
			}
			if ag.PinnedSHA256 != "" && (!plan.IsValidSHA256(ag.PinnedSHA256) || ag.PinnedSHA256 != ag.SHA256) {
				return nil, fmt.Errorf("saved plan target %q agent %q has invalid pinnedSha256", target.Name, ag.Name)
			}
		}
		for _, ag := range target.Agents {
			if ag.FrontmatterName != "" && !strings.EqualFold(ag.FrontmatterName, events.Caller) && !definedAgents[ag.FrontmatterName] {
				if agentAliases[target.Name] == nil {
					agentAliases[target.Name] = map[string][]string{}
				}
				if !slices.Contains(agentAliases[target.Name][ag.FrontmatterName], ag.Name) {
					agentAliases[target.Name][ag.FrontmatterName] = append(agentAliases[target.Name][ag.FrontmatterName], ag.Name)
				}
			}
		}
		targetAgents[i] = definedAgents
	}
	if len(saved.Cases) == 0 {
		return nil, errors.New(`saved plan "cases" must not be empty`)
	}
	listedSuites := make(map[string]bool, len(saved.Suites))
	foldedSuites := make(map[string]bool, len(saved.Suites))
	for _, s := range saved.Suites {
		if !plan.ValidName(s.Alias) {
			return nil, fmt.Errorf("saved plan has invalid suite alias %q", s.Alias)
		}
		folded := strings.ToLower(s.Alias)
		if listedSuites[s.Alias] || foldedSuites[folded] {
			return nil, fmt.Errorf("saved plan has duplicate suite alias %q", s.Alias)
		}
		listedSuites[s.Alias] = true
		foldedSuites[folded] = true
	}
	cases := make(map[string]map[string]savedCheck, len(saved.Cases))
	casesByRef := make(map[string]savedCase, len(saved.Cases))
	caseOrder := make([]string, 0, len(saved.Cases))
	pinnedModels := make(map[string]string, len(saved.Cases))
	tagsByCase := make(map[string][]string, len(saved.Cases))
	suitePlanned := make(map[string]int, len(saved.Suites))
	totalTrials := 0
	for _, c := range saved.Cases {
		ref := c.ref()
		if !listedSuites[c.Suite] {
			return nil, fmt.Errorf("saved plan case %q references unknown suite %q", ref, c.Suite)
		}
		if cases[ref] != nil {
			return nil, fmt.Errorf("saved plan has duplicate case %q", ref)
		}
		casesByRef[ref] = c
		caseOrder = append(caseOrder, ref)
		if err := validateSavedSetup(c.Setup); err != nil {
			return nil, fmt.Errorf("saved plan case %q has invalid setup: %w", ref, err)
		}
		if len(c.History) > 0 {
			if bytes.Equal(bytes.TrimSpace(c.History), []byte("null")) {
				return nil, fmt.Errorf(`saved plan case %q "history" must not be null`, ref)
			}
			var v any
			if err := strictjson.DecodeOpen(c.History, &v); err != nil {
				return nil, fmt.Errorf(`saved plan case %q "history": %w`, ref, err)
			}
		}
		if c.Runs < 1 {
			return nil, fmt.Errorf("saved plan case %q has invalid runs %d", ref, c.Runs)
		}
		if c.PinnedModel != "" && strings.TrimSpace(c.PinnedModel) == "" {
			return nil, fmt.Errorf("saved plan case %q has blank pinnedModel", ref)
		}
		if c.MaxTurns != nil && *c.MaxTurns < 1 {
			return nil, fmt.Errorf("saved plan case %q has invalid maxTurns %d", ref, *c.MaxTurns)
		}
		if c.TimeoutSeconds != nil && (*c.TimeoutSeconds < 1 || *c.TimeoutSeconds > plan.MaxTimeoutSeconds) {
			return nil, fmt.Errorf("saved plan case %q has invalid timeoutSeconds %d", ref, *c.TimeoutSeconds)
		}
		trials := c.Runs
		if saved.Trials != nil {
			trials = *saved.Trials
		}
		if trials > math.MaxInt-suitePlanned[c.Suite] || trials > math.MaxInt-totalTrials {
			return nil, fmt.Errorf("saved plan case %q in suite %q overflows planned trial count", ref, c.Suite)
		}
		suitePlanned[c.Suite] += trials
		totalTrials += trials
		checks := make(map[string]savedCheck, len(c.Checks))
		for _, ch := range c.Checks {
			if _, ok := checks[ch.Name]; ok {
				return nil, fmt.Errorf("saved plan case %q has duplicate check %q", ref, ch.Name)
			}
			if ch.Arm != "" && !check.ValidArm(ch.Arm) {
				return nil, fmt.Errorf("saved plan case %q check %q has invalid arm %q", ref, ch.Name, ch.Arm)
			}
			if ch.Type == "tool_used" && (ch.Min == nil || *ch.Min < 0 || ch.Max != nil && *ch.Max < *ch.Min) {
				return nil, fmt.Errorf("saved plan case %q check %q has missing or invalid tool bounds", ref, ch.Name)
			}
			if err := validateSavedCheckActor(ref, ch, saved.Targets, targetAgents); err != nil {
				return nil, err
			}
			checks[ch.Name] = ch
		}
		cases[ref] = checks
		pinnedModels[ref] = c.PinnedModel
		if len(c.Tags) > 0 {
			for _, tag := range c.Tags {
				if strings.TrimSpace(tag) == "" {
					return nil, fmt.Errorf("saved plan case %q has blank tag", ref)
				}
			}
			tagsByCase[ref] = slices.Clone(c.Tags)
		}
	}
	emptySuite := ""
	for _, s := range saved.Suites {
		if suitePlanned[s.Alias] < 1 {
			emptySuite = s.Alias
			break
		}
	}
	suites := make([]SuitePlan, 0, len(suitePlanned))
	for _, alias := range slices.Sorted(maps.Keys(suitePlanned)) {
		suites = append(suites, SuitePlan{Suite: alias, PlannedTrials: suitePlanned[alias]})
	}
	type compKey struct{ base, cand, change string }
	seenComps := make(map[compKey]bool, len(saved.Comparisons))
	for i, cmp := range saved.Comparisons {
		if _, ok := targetsByName[cmp.Baseline]; !ok {
			return nil, fmt.Errorf("saved plan comparison %d names unknown baseline target %q", i, cmp.Baseline)
		}
		if _, ok := targetsByName[cmp.Candidate]; !ok {
			return nil, fmt.Errorf("saved plan comparison %d names unknown candidate target %q", i, cmp.Candidate)
		}
		if cmp.Baseline == cmp.Candidate {
			return nil, fmt.Errorf("saved plan comparison %d uses the same target %q for baseline and candidate", i, cmp.Baseline)
		}
		if !plan.ValidChange(cmp.Change) {
			return nil, fmt.Errorf("saved plan comparison %d has unknown change %q", i, cmp.Change)
		}
		key := compKey{cmp.Baseline, cmp.Candidate, cmp.Change}
		if seenComps[key] {
			return nil, fmt.Errorf("saved plan has duplicate comparison of %q and %q for %q", cmp.Baseline, cmp.Candidate, cmp.Change)
		}
		seenComps[key] = true
	}
	return &savedPlan{
		checks:        cases,
		pinnedModels:  pinnedModels,
		tags:          tagsByCase,
		targets:       targetNames,
		targetsByName: targetsByName,
		casesByRef:    casesByRef,
		caseOrder:     caseOrder,
		comparisons:   slices.Clone(saved.Comparisons),
		agentAliases:  agentAliases,
		suites:        suites,
		suitePlanned:  suitePlanned,
		totalTrials:   totalTrials,
		emptySuite:    emptySuite,
	}, nil
}

func validateSavedCheckActor(caseRef string, ch savedCheck, targets []savedTarget, targetAgents []map[string]bool) error {
	if ch.Actor == "" {
		return nil
	}
	if ch.Actor != events.Caller && !plan.ValidName(ch.Actor) {
		return fmt.Errorf("saved plan case %q check %q has invalid actor %q", caseRef, ch.Name, ch.Actor)
	}
	if ch.Type == "file_exists" {
		return fmt.Errorf("saved plan case %q check %q has actor on file_exists check", caseRef, ch.Name)
	}
	if ch.Type == "regex" && len(ch.Target) > 0 && string(bytes.TrimSpace(ch.Target)) != `"last_message"` {
		return fmt.Errorf("saved plan case %q check %q has actor on non-last_message regex check", caseRef, ch.Name)
	}
	if ch.Actor != events.Caller {
		for i, target := range targets {
			if !targetAgents[i][ch.Actor] {
				return fmt.Errorf("saved plan case %q check %q names actor %q not defined on target %q", caseRef, ch.Name, ch.Actor, target.Name)
			}
		}
	}
	return nil
}
