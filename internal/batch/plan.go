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
	"github.com/ivanhxlabs/evalspan/internal/denied"
	"github.com/ivanhxlabs/evalspan/internal/events"
	"github.com/ivanhxlabs/evalspan/internal/home"
	"github.com/ivanhxlabs/evalspan/internal/plan"
	"github.com/ivanhxlabs/evalspan/internal/strictjson"
)

func skillRepositories(catalog denied.Catalog) map[string][]string {
	repos := make(map[string][]string, len(catalog.Skills))
	for _, path := range catalog.Skills {
		repos[path] = []string{}
	}
	for _, repo := range catalog.SkillRepos {
		for _, path := range catalog.SkillRepoSkills[repo] {
			repos[path] = append(repos[path], repo)
		}
	}
	return repos
}

func validInventoryPath(path string) bool {
	return filepath.IsAbs(path) && path != "/" && filepath.Clean(path) == path && !strings.ContainsRune(path, 0)
}

type savedPlan struct {
	baselineRules      map[baselineCheck]baselineRuleResult
	skillRepositories  map[string][]string
	checks             map[string]map[string]savedCheck
	pinnedModels       map[string]string
	tags               map[string][]string
	targets            []string
	targetsByName      map[string]savedTarget
	skillDigests       map[string]bool
	casesByRef         map[string]savedCase
	comparisons        []plan.Comparison
	fakes              []plan.Fake
	sanitizeGitHistory *plan.GitHistoryPolicy
	agentAliases       map[string]map[string][]string
	suites             []SuitePlan
	suitePlanned       map[string]int
	totalTrials        int
	emptySuite         string
	attemptSeconds     *int
}

func (p *savedPlan) timeoutSecondsFor(sc savedCase) int {
	var attempt *int
	if p != nil {
		attempt = p.attemptSeconds
	}
	return plan.ResolveTimeoutSeconds(sc.TimeoutSeconds, attempt)
}

func (p *savedPlan) fakesFor(caseRef string) []plan.Fake {
	if p == nil {
		return nil
	}
	var out []plan.Fake
	for _, f := range p.fakes {
		if f.AppliesTo(caseRef) {
			out = append(out, f)
		}
	}
	return out
}

func (p *savedPlan) hasOverlay(path string) bool {
	for _, checks := range p.checks {
		for _, ch := range checks {
			for _, overlay := range ch.Overlay {
				if ch.Type == "command" && overlay.Path == path {
					return true
				}
			}
		}
	}
	return false
}

func (p *savedPlan) sanitizesGitHistory(caseRef string) bool {
	if p == nil {
		return false
	}
	return p.sanitizeGitHistory.AppliesTo(caseRef)
}

type savedPlanFile struct {
	SkillRepositories  map[string][]string    `json:"skillRepositories,omitempty" added:"141"`
	Path               string                 `json:"path"`
	Trials             *int                   `json:"trials,omitempty" nullable:"no"`
	AttemptSeconds     *int                   `json:"attemptSeconds,omitempty" added:"134" nullable:"no"`
	Suites             []savedSuite           `json:"suites"`
	Targets            []savedTarget          `json:"targets"`
	Cases              []savedCase            `json:"cases"`
	Comparisons        []plan.Comparison      `json:"comparisons,omitempty" added:"162"`
	PrivateFiles       []string               `json:"privateFiles" added:"125"`
	Fakes              []savedFake            `json:"fakes,omitempty" added:"126"`
	SanitizeGitHistory *plan.GitHistoryPolicy `json:"sanitizeGitHistory,omitempty" added:"241" nullable:"no"`
}

type savedFake struct {
	Operation string    `json:"operation"`
	Command   string    `json:"command"`
	Program   string    `json:"program,omitempty"`
	RealPath  string    `json:"realPath,omitempty"`
	SHA256    string    `json:"sha256,omitempty"`
	Path      string    `json:"path,omitempty"`
	Cases     *[]string `json:"cases,omitempty" nullable:"no"`
}

type savedSuite struct {
	Alias          string    `json:"alias"`
	Format         string    `json:"format"`
	File           string    `json:"file"`
	SourceRoot     *string   `json:"sourceRoot,omitempty" added:"313" nullable:"no"`
	SkillFreeCases *[]string `json:"skillFreeCases,omitempty" added:"313" nullable:"no"`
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
	Baseline     *plan.TargetBaseline   `json:"baseline,omitempty" added:"163" nullable:"no"`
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
	Entry           string  `json:"entry"`
	Root            string  `json:"root" added:"214"`
	From            string  `json:"from"`
	To              string  `json:"to"`
	Dir             bool    `json:"dir"`
	SHA256          *string `json:"sha256" added:"297" nullable:"no"`
	OwnerExecutable *bool   `json:"ownerExecutable" added:"297" nullable:"no"`
}

type savedSetup struct {
	Entry  string  `json:"entry"`
	Root   string  `json:"root" added:"214"`
	Path   string  `json:"path"`
	SHA256 *string `json:"sha256" added:"297" nullable:"no"`
}

type savedCase struct {
	Suite              string                `json:"suite"`
	ID                 int64                 `json:"id"`
	Key                string                `json:"key,omitempty" added:"132"`
	Name               string                `json:"name,omitempty"`
	Description        string                `json:"description,omitempty" added:"132"`
	ExpectedOutcome    string                `json:"expectedOutcome,omitempty" added:"132"`
	Tags               []string              `json:"tags,omitempty" added:"132"`
	SkillName          string                `json:"skillName,omitempty" added:"133"`
	Prompt             string                `json:"prompt"`
	PinnedModel        string                `json:"pinnedModel,omitempty" added:"132"`
	Runs               int                   `json:"runs"`
	MaxTurns           *int                  `json:"maxTurns,omitempty" added:"132" nullable:"no"`
	TimeoutSeconds     *int                  `json:"timeoutSeconds,omitempty" added:"132" nullable:"no"`
	Plugins            []string              `json:"plugins,omitempty" added:"132"`
	PluginSelection    *plan.PluginSelection `json:"pluginSelection,omitempty" added:"313" nullable:"no"`
	AllowedTools       *[]string             `json:"allowedTools,omitempty" added:"132" nullable:"no"`
	DisallowedTools    []string              `json:"disallowedTools,omitempty" added:"132"`
	AppendSystemPrompt string                `json:"appendSystemPrompt,omitempty" added:"132"`
	AddDirs            []string              `json:"addDirs,omitempty" added:"132"`
	AddDirInputs       []savedInput          `json:"addDirInputs,omitempty" added:"134"`
	HistoryFile        string                `json:"historyFile,omitempty" added:"132"`
	History            json.RawMessage       `json:"history,omitempty" added:"135"`
	Inputs             []savedInput          `json:"inputs" added:"129"`
	Setup              json.RawMessage       `json:"setup" added:"129"`
	EnvNames           *[]string             `json:"env" added:"122"`
	Checks             []savedCheck          `json:"checks"`
}

func (c savedCase) ref() string {
	if c.Key != "" {
		return c.Suite + ":" + c.Key
	}
	return c.Suite + ":" + strconv.FormatInt(c.ID, 10)
}

type savedSetupInfo struct {
	present   bool
	entry     string
	sha256    string
	hasSHA256 bool
}

func parseSavedSetup(raw json.RawMessage) (savedSetupInfo, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return savedSetupInfo{}, nil
	}
	if trimmed[0] == '"' {
		var legacyPath string
		if err := strictjson.Decode(trimmed, &legacyPath); err != nil {
			return savedSetupInfo{}, err
		}
		if legacyPath == "" {
			return savedSetupInfo{}, nil
		}
		if strings.TrimSpace(legacyPath) == "" {
			return savedSetupInfo{}, errors.New("blank setup path")
		}
		return savedSetupInfo{present: true, entry: legacyPath}, nil
	}
	var setup savedSetup
	if err := strictjson.DecodeRecord(trimmed, &setup); err != nil {
		return savedSetupInfo{}, err
	}
	if setup.SHA256 != nil && !plan.IsValidSHA256(*setup.SHA256) {
		return savedSetupInfo{}, errors.New("invalid sha256")
	}
	info := savedSetupInfo{present: true, entry: setup.Entry}
	if setup.SHA256 != nil {
		info.sha256 = *setup.SHA256
		info.hasSHA256 = true
	}
	return info, nil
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
	if saved.AttemptSeconds != nil && (*saved.AttemptSeconds < 1 || *saved.AttemptSeconds > plan.MaxTimeoutSeconds) {
		return nil, fmt.Errorf(`saved plan "attemptSeconds" (%d) must be between 1 and %d`, *saved.AttemptSeconds, plan.MaxTimeoutSeconds)
	}
	if len(saved.Suites) == 0 {
		return nil, errors.New(`saved plan "suites" must not be empty`)
	}
	if len(saved.Targets) == 0 {
		return nil, errors.New(`saved plan "targets" must not be empty`)
	}
	for path, repos := range saved.SkillRepositories {
		if !validInventoryPath(path) {
			return nil, fmt.Errorf("saved plan skillRepositories has invalid skill path %q", path)
		}
		seen := make(map[string]bool, len(repos))
		for _, repo := range repos {
			if !validInventoryPath(repo) || seen[repo] {
				return nil, fmt.Errorf("saved plan skillRepositories has invalid or duplicate repository %q", repo)
			}
			seen[repo] = true
		}
	}
	targetAgents := make([]map[string]bool, len(saved.Targets))
	targetNames := make([]string, 0, len(saved.Targets))
	targetsByName := make(map[string]savedTarget, len(saved.Targets))
	skillDigests := map[string]bool{}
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
		if target.TurnLimit != nil && *target.TurnLimit != "use-time-limit" {
			return nil, fmt.Errorf("saved plan target %q has invalid turnLimit", target.Name)
		}
		if len(target.ContextFiles) > 0 {
			files, err := decodeContextFiles(target.ContextFiles)
			if err != nil {
				return nil, fmt.Errorf(`saved plan target %q "contextFiles": %w`, target.Name, err)
			}
			target.ContextFiles = files
		}
		targetsByName[target.Name] = target
		seenSkills := make(map[string]bool, len(target.Skills))
		for _, skill := range target.Skills {
			if !plan.ValidName(skill.Name) || !plan.IsValidSHA256(skill.SHA256) || strings.ContainsRune(skill.FrontmatterName, 0) {
				return nil, fmt.Errorf("saved plan target %q has invalid skill %q", target.Name, skill.Name)
			}
			skillDigests[skill.SHA256] = true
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
			if _, ok := saved.SkillRepositories[skill.RealPath]; saved.SkillRepositories != nil && !ok {
				return nil, fmt.Errorf("saved plan skillRepositories is missing skill %q", skill.Name)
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
	suiteFormats := make(map[string]string, len(saved.Suites))
	suiteHasSourceRoot := make(map[string]bool, len(saved.Suites))
	foldedSuites := make(map[string]bool, len(saved.Suites))
	for _, s := range saved.Suites {
		if !plan.ValidName(s.Alias) {
			return nil, fmt.Errorf("saved plan has invalid suite alias %q", s.Alias)
		}
		folded := strings.ToLower(s.Alias)
		if listedSuites[s.Alias] || foldedSuites[folded] {
			return nil, fmt.Errorf("saved plan has duplicate suite alias %q", s.Alias)
		}
		if s.SourceRoot != nil {
			if s.Format != "plugin-evals" {
				return nil, fmt.Errorf("saved plan suite %q has sourceRoot on format %q", s.Alias, s.Format)
			}
			if strings.TrimSpace(*s.SourceRoot) == "" || strings.ContainsRune(*s.SourceRoot, 0) || filepath.IsAbs(*s.SourceRoot) {
				return nil, fmt.Errorf("saved plan suite %q has invalid sourceRoot", s.Alias)
			}
			suiteHasSourceRoot[s.Alias] = true
		}
		if s.SkillFreeCases != nil {
			if s.Format != "plugin-evals" {
				return nil, fmt.Errorf("saved plan suite %q has skillFreeCases on format %q", s.Alias, s.Format)
			}
			if len(*s.SkillFreeCases) == 0 {
				return nil, fmt.Errorf("saved plan suite %q skillFreeCases must not be empty", s.Alias)
			}
		}
		listedSuites[s.Alias] = true
		suiteFormats[s.Alias] = s.Format
		foldedSuites[folded] = true
	}
	cases := make(map[string]map[string]savedCheck, len(saved.Cases))
	casesByRef := make(map[string]savedCase, len(saved.Cases))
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
		if _, err := parseSavedSetup(c.Setup); err != nil {
			return nil, fmt.Errorf("saved plan case %q has invalid setup: %w", ref, err)
		}
		entries := make(map[string]bool, len(c.Inputs))
		for _, in := range c.Inputs {
			if entries[in.Entry] {
				return nil, fmt.Errorf("saved plan case %q has duplicate input %q", ref, in.Entry)
			}
			entries[in.Entry] = true
			if in.Dir && in.OwnerExecutable != nil {
				return nil, fmt.Errorf("saved plan case %q folder %q has unexpected ownerExecutable", ref, in.Entry)
			}
			if in.SHA256 != nil && !plan.IsValidSHA256(*in.SHA256) {
				return nil, fmt.Errorf("saved plan case %q input %q has invalid sha256", ref, in.Entry)
			}
		}
		addDirEntries := make(map[string]bool, len(c.AddDirInputs))
		for _, in := range c.AddDirInputs {
			if addDirEntries[in.Entry] {
				return nil, fmt.Errorf("saved plan case %q has duplicate add_dirs input %q", ref, in.Entry)
			}
			addDirEntries[in.Entry] = true
			if !in.Dir {
				return nil, fmt.Errorf("saved plan case %q add_dirs %q must be a folder", ref, in.Entry)
			}
			if in.OwnerExecutable != nil {
				return nil, fmt.Errorf("saved plan case %q add_dirs %q has unexpected ownerExecutable", ref, in.Entry)
			}
			if in.SHA256 != nil && !plan.IsValidSHA256(*in.SHA256) {
				return nil, fmt.Errorf("saved plan case %q add_dirs %q has invalid sha256", ref, in.Entry)
			}
		}
		if len(c.History) > 0 {
			history, err := decodeHistory(c.History)
			if err != nil {
				return nil, fmt.Errorf(`saved plan case %q "history": %w`, ref, err)
			}
			c.History = history
		}
		if c.PluginSelection != nil {
			if err := validateSavedPluginSelection(ref, suiteFormats[c.Suite], suiteHasSourceRoot[c.Suite], c.Plugins, c.PluginSelection); err != nil {
				return nil, err
			}
		}
		casesByRef[ref] = c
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
			if ch.Type == "command" {
				if ch.TimeoutSeconds == nil {
					return nil, fmt.Errorf("saved plan case %q check %q is missing timeoutSeconds", ref, ch.Name)
				}
				if err := check.ValidateCommandFields(ch.Argv, *ch.TimeoutSeconds, ch.Unchanged); err != nil {
					return nil, fmt.Errorf("saved plan case %q check %q: %w", ref, ch.Name, err)
				}
				if len(ch.Overlay) == 0 {
					if ch.OverlaySHA256 != "" {
						return nil, fmt.Errorf("saved plan case %q check %q has unexpected overlaySha256 without overlay", ref, ch.Name)
					}
				} else {
					seenOverlay := make(map[string]bool, len(ch.Overlay))
					for _, ov := range ch.Overlay {
						if err := check.CheckRelative(ov.Entry, false); err != nil {
							return nil, fmt.Errorf("saved plan case %q check %q overlay %w", ref, ch.Name, err)
						}
						if seenOverlay[ov.Entry] {
							return nil, fmt.Errorf("saved plan case %q check %q has duplicate overlay %q", ref, ch.Name, ov.Entry)
						}
						seenOverlay[ov.Entry] = true
						if ov.Dir && ov.OwnerExecutable != nil {
							return nil, fmt.Errorf("saved plan case %q check %q overlay folder %q has unexpected ownerExecutable", ref, ch.Name, ov.Entry)
						}
						if !plan.IsValidSHA256(ov.SHA256) {
							return nil, fmt.Errorf("saved plan case %q check %q overlay %q has invalid sha256", ref, ch.Name, ov.Entry)
						}
					}
					if !plan.IsValidSHA256(ch.OverlaySHA256) || ch.OverlaySHA256 != check.ComputeOverlayFingerprint(ch.Overlay) {
						return nil, fmt.Errorf("saved plan case %q check %q has invalid overlaySha256", ref, ch.Name)
					}
				}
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
	skillFreeByRef := make(map[string]bool)
	for _, s := range saved.Suites {
		if suitePlanned[s.Alias] < 1 && emptySuite == "" {
			emptySuite = s.Alias
		}
		if s.SkillFreeCases == nil {
			continue
		}
		seenSkillFree := make(map[string]bool, len(*s.SkillFreeCases))
		for _, name := range *s.SkillFreeCases {
			if strings.TrimSpace(name) == "" || strings.ContainsRune(name, 0) {
				return nil, fmt.Errorf("saved plan suite %q has invalid skillFreeCases entry %q", s.Alias, name)
			}
			if seenSkillFree[name] {
				return nil, fmt.Errorf("saved plan suite %q lists duplicate skillFreeCases entry %q", s.Alias, name)
			}
			seenSkillFree[name] = true
			ref := s.Alias + ":" + name
			sc, ok := casesByRef[ref]
			if !ok {
				return nil, fmt.Errorf("saved plan suite %q skillFreeCases references unknown case %q", s.Alias, name)
			}
			if len(sc.Plugins) > 0 {
				return nil, fmt.Errorf("saved plan suite %q skillFreeCases cannot include case %q with declared plugins", s.Alias, name)
			}
			if sc.PluginSelection == nil || sc.PluginSelection.Status != plan.PluginSelectionConfirmedSkillFree {
				status := ""
				if sc.PluginSelection != nil {
					status = sc.PluginSelection.Status
				}
				return nil, fmt.Errorf("saved plan suite %q skillFreeCases lists case %q with pluginSelection status %q", s.Alias, name, status)
			}
			skillFreeByRef[ref] = true
		}
	}
	for _, c := range saved.Cases {
		if c.PluginSelection != nil && c.PluginSelection.Status == plan.PluginSelectionConfirmedSkillFree && !skillFreeByRef[c.ref()] {
			return nil, fmt.Errorf("saved plan case %q has confirmed-skill-free pluginSelection without suite skillFreeCases entry", c.ref())
		}
	}
	suites := make([]SuitePlan, 0, len(suitePlanned))
	for _, alias := range slices.Sorted(maps.Keys(suitePlanned)) {
		suites = append(suites, SuitePlan{Suite: alias, PlannedTrials: suitePlanned[alias]})
	}
	knownTargets := make(map[string]bool, len(targetsByName))
	for name := range targetsByName {
		knownTargets[name] = true
	}
	if err := validateSavedBaselines(saved.Targets, targetsByName, casesByRef); err != nil {
		return nil, fmt.Errorf("saved plan: %w", err)
	}
	if err := plan.ValidateComparisons(saved.Comparisons, knownTargets); err != nil {
		return nil, fmt.Errorf("saved plan: %w", err)
	}
	generated := make(map[string]int)
	for i, cmp := range saved.Comparisons {
		if err := validateSavedComparisonBaseline(i, cmp, targetsByName, casesByRef); err != nil {
			return nil, fmt.Errorf("saved plan: %w", err)
		}
		if cmp.GeneratedBaseline() {
			generated[cmp.Baseline]++
		}
	}
	for _, target := range saved.Targets {
		if target.Baseline != nil && generated[target.Name] != 1 {
			return nil, fmt.Errorf("saved plan: generated target %q needs exactly one matching comparison", target.Name)
		}
	}
	savedFakes, err := validateSavedFakes(saved.Fakes, casesByRef)
	if err != nil {
		return nil, fmt.Errorf("saved plan: %w", err)
	}
	if err := validateSavedGitHistoryPolicy(saved.SanitizeGitHistory, casesByRef); err != nil {
		return nil, fmt.Errorf("saved plan: %w", err)
	}
	return &savedPlan{
		skillRepositories:  saved.SkillRepositories,
		checks:             cases,
		pinnedModels:       pinnedModels,
		tags:               tagsByCase,
		targets:            targetNames,
		targetsByName:      targetsByName,
		skillDigests:       skillDigests,
		casesByRef:         casesByRef,
		comparisons:        slices.Clone(saved.Comparisons),
		fakes:              savedFakes,
		sanitizeGitHistory: saved.SanitizeGitHistory,
		agentAliases:       agentAliases,
		suites:             suites,
		suitePlanned:       suitePlanned,
		totalTrials:        totalTrials,
		emptySuite:         emptySuite,
		attemptSeconds:     saved.AttemptSeconds,
	}, nil
}

func validateSavedPluginSelection(caseRef, format string, suiteHasSourceRoot bool, plugins []string, ps *plan.PluginSelection) error {
	if format != "plugin-evals" {
		return fmt.Errorf("saved plan case %q has pluginSelection on format %q", caseRef, format)
	}
	switch ps.Status {
	case plan.PluginSelectionDeclared, plan.PluginSelectionInferred, plan.PluginSelectionDeclaredNone, plan.PluginSelectionConfirmedSkillFree, plan.PluginSelectionUnresolved:
	default:
		return fmt.Errorf("saved plan case %q has invalid pluginSelection status %q", caseRef, ps.Status)
	}
	if ps.SearchBoundary != nil {
		switch ps.SearchBoundary.Kind {
		case plan.PluginBoundaryRepository, plan.PluginBoundarySourceRoot, plan.PluginBoundarySuite:
		default:
			return fmt.Errorf("saved plan case %q has invalid pluginSelection searchBoundary kind %q", caseRef, ps.SearchBoundary.Kind)
		}
		if suiteHasSourceRoot && ps.SearchBoundary.Kind != plan.PluginBoundarySourceRoot {
			return fmt.Errorf("saved plan case %q pluginSelection searchBoundary kind %q conflicts with suite sourceRoot", caseRef, ps.SearchBoundary.Kind)
		}
		if !suiteHasSourceRoot && ps.SearchBoundary.Kind == plan.PluginBoundarySourceRoot {
			return fmt.Errorf("saved plan case %q pluginSelection searchBoundary kind %q requires suite sourceRoot", caseRef, ps.SearchBoundary.Kind)
		}
		if !validInventoryPath(ps.SearchBoundary.Path) {
			return fmt.Errorf("saved plan case %q has invalid pluginSelection searchBoundary path %q", caseRef, ps.SearchBoundary.Path)
		}
	}
	if strings.ContainsRune(ps.Reason, 0) {
		return fmt.Errorf("saved plan case %q has invalid pluginSelection reason", caseRef)
	}
	if ps.Status == plan.PluginSelectionDeclared && len(plugins) == 0 {
		return fmt.Errorf("saved plan case %q has declared pluginSelection without plugins", caseRef)
	}
	if ps.Status != plan.PluginSelectionDeclared && len(plugins) > 0 {
		return fmt.Errorf("saved plan case %q has non-declared pluginSelection %q with declared plugins", caseRef, ps.Status)
	}
	if (ps.Status == plan.PluginSelectionDeclared || ps.Status == plan.PluginSelectionDeclaredNone) && ps.SearchBoundary != nil {
		return fmt.Errorf("saved plan case %q pluginSelection %q has unexpected searchBoundary", caseRef, ps.Status)
	}
	if (ps.Status == plan.PluginSelectionInferred || ps.Status == plan.PluginSelectionUnresolved) && ps.SearchBoundary == nil {
		return fmt.Errorf("saved plan case %q pluginSelection %q is missing searchBoundary", caseRef, ps.Status)
	}
	if ps.Status == plan.PluginSelectionUnresolved && strings.TrimSpace(ps.Reason) == "" {
		return fmt.Errorf("saved plan case %q unresolved pluginSelection is missing reason", caseRef)
	}
	if ps.Status != plan.PluginSelectionUnresolved && ps.Reason != "" {
		return fmt.Errorf("saved plan case %q pluginSelection %q has unexpected reason", caseRef, ps.Status)
	}
	return nil
}

func validateSavedCheckActor(caseRef string, ch savedCheck, targets []savedTarget, targetAgents []map[string]bool) error {
	if ch.Actor == "" {
		return nil
	}
	if ch.Actor != events.Caller && !plan.ValidName(ch.Actor) {
		return fmt.Errorf("saved plan case %q check %q has invalid actor %q", caseRef, ch.Name, ch.Actor)
	}
	if ch.Type == "file_exists" || ch.Type == "command" {
		return fmt.Errorf("saved plan case %q check %q has actor on %s check", caseRef, ch.Name, ch.Type)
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

func validateSavedGitHistoryPolicy(p *plan.GitHistoryPolicy, casesByRef map[string]savedCase) error {
	if p == nil {
		return nil
	}
	if p.All {
		if len(p.Cases) > 0 {
			return errors.New("sanitizeGitHistory cannot set both all and cases")
		}
		return nil
	}
	if len(p.Cases) == 0 {
		return errors.New("sanitizeGitHistory must set all or list at least one case")
	}
	seen := make(map[string]bool, len(p.Cases))
	for _, ref := range p.Cases {
		if _, ok := casesByRef[ref]; !ok {
			return fmt.Errorf("sanitizeGitHistory references unknown case %q", ref)
		}
		if seen[ref] {
			return fmt.Errorf("sanitizeGitHistory lists duplicate case %q", ref)
		}
		seen[ref] = true
	}
	return nil
}

func validateSavedFakes(fakes []savedFake, casesByRef map[string]savedCase) ([]plan.Fake, error) {
	if len(fakes) == 0 {
		return nil, nil
	}
	resolved := make([]plan.Fake, 0, len(fakes))
	for i, f := range fakes {
		if strings.TrimSpace(f.Operation) == "" || strings.ContainsAny(f.Operation, "\x00\r\n") {
			return nil, fmt.Errorf("fakes[%d] has invalid operation %q", i, f.Operation)
		}
		if !plan.ValidFakeCommand(f.Command) {
			return nil, fmt.Errorf("fakes[%d] has invalid command %q", i, f.Command)
		}
		hasProgram := f.Program != "" || f.RealPath != "" || f.SHA256 != ""
		hasPath := f.Path != ""
		if hasProgram == hasPath {
			return nil, fmt.Errorf("fakes[%d] must specify either program or path", i)
		}
		if hasProgram {
			if strings.TrimSpace(f.Program) == "" || strings.ContainsRune(f.Program, 0) || filepath.IsAbs(f.Program) {
				return nil, fmt.Errorf("fakes[%d] has invalid program", i)
			}
			if !filepath.IsAbs(f.RealPath) || strings.ContainsRune(f.RealPath, 0) {
				return nil, fmt.Errorf("fakes[%d] has invalid realPath", i)
			}
			if !plan.IsValidSHA256(f.SHA256) {
				return nil, fmt.Errorf("fakes[%d] has invalid sha256", i)
			}
		} else {
			if err := plan.ValidateFakePath(f.Path, f.Command); err != nil {
				return nil, fmt.Errorf("fakes[%d]: %w", i, err)
			}
		}
		var fakeCases []string
		if f.Cases != nil {
			if len(*f.Cases) == 0 {
				return nil, fmt.Errorf("fakes[%d] has empty cases list", i)
			}
			seenCases := make(map[string]bool, len(*f.Cases))
			for _, ref := range *f.Cases {
				if _, ok := casesByRef[ref]; !ok {
					return nil, fmt.Errorf("fakes[%d] references unknown case %q", i, ref)
				}
				if seenCases[ref] {
					return nil, fmt.Errorf("fakes[%d] lists duplicate case %q", i, ref)
				}
				seenCases[ref] = true
			}
			fakeCases = *f.Cases
		}
		resolved = append(resolved, plan.Fake{
			Operation: f.Operation,
			Command:   f.Command,
			Program:   f.Program,
			RealPath:  f.RealPath,
			SHA256:    f.SHA256,
			Path:      f.Path,
			Cases:     fakeCases,
		})
	}
	caseRefs := slices.Sorted(maps.Keys(casesByRef))
	if err := plan.ValidateFakeOverlaps(resolved, caseRefs); err != nil {
		return nil, err
	}
	return resolved, nil
}

func validateSavedBaselines(targets []savedTarget, byName map[string]savedTarget, casesByRef map[string]savedCase) error {
	for _, t := range targets {
		if t.Baseline == nil {
			continue
		}
		b := t.Baseline
		if b.Candidate == "" || b.Candidate == t.Name {
			return fmt.Errorf("target %q baseline has invalid candidate %q", t.Name, b.Candidate)
		}
		cand, ok := byName[b.Candidate]
		if !ok {
			return fmt.Errorf("target %q baseline names unknown candidate %q", t.Name, b.Candidate)
		}
		if cand.Baseline != nil {
			return fmt.Errorf("target %q baseline candidate %q cannot itself be a generated baseline", t.Name, b.Candidate)
		}
		hasRemoveSkill := b.RemoveSkill != ""
		if hasRemoveSkill == b.RemoveAllSkills {
			return fmt.Errorf("target %q baseline must set either removeSkill or removeAllSkills", t.Name)
		}
		if t.Adapter != cand.Adapter || t.Model != cand.Model || t.Effort != cand.Effort || !equalPtr(t.TurnLimit, cand.TurnLimit) {
			return fmt.Errorf("target %q baseline settings do not match candidate %q", t.Name, cand.Name)
		}
		if !slices.EqualFunc(t.Agents, cand.Agents, func(a, c savedAgent) bool {
			return a.Name == c.Name && a.FrontmatterName == c.FrontmatterName && a.Definition == c.Definition &&
				a.RealPath == c.RealPath && a.SHA256 == c.SHA256 && a.PinnedSHA256 == c.PinnedSHA256 && slices.Equal(a.Allow, c.Allow)
		}) {
			return fmt.Errorf("target %q baseline agents do not match candidate %q", t.Name, cand.Name)
		}
		if hasRemoveSkill {
			if strings.TrimSpace(b.RemoveSkill) == "" || strings.ContainsRune(b.RemoveSkill, 0) {
				return fmt.Errorf("target %q baseline has invalid removeSkill %q", t.Name, b.RemoveSkill)
			}
			var want []savedSkill
			found := false
			for _, sk := range cand.Skills {
				if sk.Name == b.RemoveSkill {
					found = true
					continue
				}
				want = append(want, sk)
			}
			if !found {
				return fmt.Errorf("target %q baseline removeSkill %q not found on candidate %q", t.Name, b.RemoveSkill, cand.Name)
			}
			if !savedSkillsEqual(t.Skills, want) {
				return fmt.Errorf("target %q baseline skills do not match candidate %q without %q", t.Name, cand.Name, b.RemoveSkill)
			}
		} else {
			if len(cand.Skills) == 0 {
				return fmt.Errorf("target %q baseline removeAllSkills candidate %q has no skills", t.Name, cand.Name)
			}
			if len(t.Skills) != 0 {
				return fmt.Errorf("target %q baseline removeAllSkills target must have no skills", t.Name)
			}
		}
		if err := validateSavedSharedTasks(fmt.Sprintf("target %q baseline", t.Name), b.SharedTasks, casesByRef); err != nil {
			return err
		}
	}
	return nil
}

func validateSavedSharedTasks(scope string, shared map[string]string, casesByRef map[string]savedCase) error {
	if shared == nil {
		return nil
	}
	if len(shared) == 0 {
		return fmt.Errorf("%s: sharedTasks must not be empty", scope)
	}
	for ref, task := range shared {
		if _, ok := casesByRef[ref]; !ok {
			return fmt.Errorf("%s: sharedTasks references unknown case %q", scope, ref)
		}
		if strings.TrimSpace(task) == "" || strings.ContainsRune(task, 0) {
			return fmt.Errorf("%s: sharedTasks[%q] must be nonblank", scope, ref)
		}
	}
	return nil
}

func savedSkillsEqual(a, b []savedSkill) bool {
	return slices.EqualFunc(a, b, func(x, y savedSkill) bool {
		return x.Name == y.Name && x.FrontmatterName == y.FrontmatterName && x.Path == y.Path &&
			x.RealPath == y.RealPath && x.Use == y.Use && x.SHA256 == y.SHA256 && x.PinnedSHA256 == y.PinnedSHA256 &&
			slices.Equal(x.Included, y.Included) && slices.Equal(x.LeftOut, y.LeftOut)
	})
}

func validateSavedComparisonBaseline(i int, cmp plan.Comparison, byName map[string]savedTarget, casesByRef map[string]savedCase) error {
	base := byName[cmp.Baseline]
	if byName[cmp.Candidate].Baseline != nil || (!cmp.GeneratedBaseline() && base.Baseline != nil) {
		return fmt.Errorf("comparisons[%d]: ordinary target has generated baseline metadata", i)
	}
	if cmp.GeneratedBaseline() {
		if base.Baseline == nil {
			return fmt.Errorf("comparisons[%d]: generated baseline target %q is missing baseline metadata", i, cmp.Baseline)
		}
		want := &plan.TargetBaseline{
			Candidate:       cmp.Candidate,
			RemoveSkill:     cmp.RemoveSkill,
			RemoveAllSkills: cmp.RemoveAllSkills,
			SharedTasks:     cmp.SharedTasks,
		}
		if !base.Baseline.Equal(want) {
			return fmt.Errorf("comparisons[%d]: baseline metadata does not match target %q", i, cmp.Baseline)
		}
		return validateSavedSharedTasks(fmt.Sprintf("comparisons[%d]", i), cmp.SharedTasks, casesByRef)
	}
	if cmp.SharedTasks != nil {
		return fmt.Errorf("comparisons[%d]: sharedTasks is only allowed with a generated without-skill baseline", i)
	}
	return nil
}
