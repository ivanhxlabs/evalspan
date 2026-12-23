package batch

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/check"
	"github.com/ivanhxlabs/evalspan/internal/home"
	"github.com/ivanhxlabs/evalspan/internal/plan"
	"github.com/ivanhxlabs/evalspan/internal/strictjson"
)

func (f *Finding) setActivation(tool string, min int, max *int) {
	f.Activation = nil
	if f.Category != "activation" || tool != "Skill" {
		return
	}
	var polarity check.ActivationPolarity
	switch {
	case min >= 1:
		polarity = check.ActivationPositive
	case max != nil && *max == 0:
		polarity = check.ActivationNegative
	default:
		return
	}
	f.Activation = &polarity
	f.activationMin = min
}

type savedCheck struct {
	Name       string            `json:"name"`
	Type       string            `json:"type"`
	Category   string            `json:"category"`
	Expected   string            `json:"expected"`
	Weight     float64           `json:"weight,omitempty"`
	Tool       string            `json:"tool,omitempty"`
	Min        *int              `json:"min,omitempty" nullable:"no"`
	Max        *int              `json:"max,omitempty" nullable:"no"`
	InputMatch string            `json:"input_match,omitempty"`
	Result     string            `json:"result,omitempty"`
	Before     check.ToolMatcher `json:"before,omitempty"`
	After      check.ToolMatcher `json:"after,omitempty"`
	Pattern    string            `json:"pattern,omitempty"`
	Flags      string            `json:"flags,omitempty"`
	Match      string            `json:"match,omitempty"`
	Target     json.RawMessage   `json:"target,omitempty"`
	Path       string            `json:"path,omitempty"`
	Exists     bool              `json:"exists,omitempty"`
}

type savedPlan struct {
	checks       map[string]map[string]savedCheck
	suites       []SuitePlan
	suitePlanned map[string]int
	totalTrials  int
}

func readSavedPlan(folder *home.Folder) (*savedPlan, error) {
	data, err := folder.ReadFile("plan.json")
	if err != nil {
		return nil, err
	}
	var saved struct {
		plan.Plan
		Cases []struct {
			plan.Case
			EnvNames *[]string    `json:"env"`
			Checks   []savedCheck `json:"checks"`
		} `json:"cases"`
	}
	if err := strictjson.DecodeRecord(data, &saved); err != nil {
		return nil, fmt.Errorf("invalid saved plan: %w", err)
	}
	if saved.Trials != nil && *saved.Trials < 1 {
		return nil, errors.New("invalid trials in saved plan")
	}
	if len(saved.Suites) == 0 || len(saved.Cases) == 0 {
		return nil, errors.New("saved plan must list suites and cases")
	}
	listedSuites := make(map[string]bool, len(saved.Suites))
	foldedSuites := make(map[string]bool, len(saved.Suites))
	for _, s := range saved.Suites {
		folded := strings.ToLower(s.Alias)
		if !plan.ValidName(s.Alias) || listedSuites[s.Alias] || foldedSuites[folded] {
			return nil, errors.New("invalid or duplicate suite in saved plan")
		}
		listedSuites[s.Alias] = true
		foldedSuites[folded] = true
	}
	cases := make(map[string]map[string]savedCheck, len(saved.Cases))
	suitePlanned := make(map[string]int, len(saved.Suites))
	totalTrials := 0
	for _, c := range saved.Cases {
		if !listedSuites[c.Suite] {
			return nil, errors.New("case references unknown suite in saved plan")
		}
		if cases[c.Ref()] != nil {
			return nil, errors.New("duplicate case in saved plan")
		}
		trials := c.Runs
		if saved.Trials != nil {
			trials = *saved.Trials
		}
		if trials < 1 {
			return nil, errors.New("invalid trial count in saved plan")
		}
		if trials > math.MaxInt-suitePlanned[c.Suite] || trials > math.MaxInt-totalTrials {
			return nil, errors.New("planned trial count overflows in saved plan")
		}
		suitePlanned[c.Suite] += trials
		totalTrials += trials
		checks := make(map[string]savedCheck, len(c.Checks))
		for _, ch := range c.Checks {
			if _, ok := checks[ch.Name]; ok {
				return nil, errors.New("duplicate check in saved plan")
			}
			checks[ch.Name] = ch
		}
		cases[c.Ref()] = checks
	}
	for alias := range listedSuites {
		if suitePlanned[alias] < 1 {
			return nil, errors.New("saved plan has suite without cases")
		}
	}
	suites := make([]SuitePlan, 0, len(suitePlanned))
	for _, alias := range slices.Sorted(maps.Keys(suitePlanned)) {
		suites = append(suites, SuitePlan{Suite: alias, PlannedTrials: suitePlanned[alias]})
	}
	return &savedPlan{
		checks:       cases,
		suites:       suites,
		suitePlanned: suitePlanned,
		totalTrials:  totalTrials,
	}, nil
}

func (f *Finding) validateActivation(ch savedCheck, requests int, current bool) error {
	if ch.Type != f.Type || ch.Category != f.Category || ch.Expected != f.Expected || strings.TrimSpace(ch.Tool) == "" || ch.Min == nil || *ch.Min < 0 || ch.Max != nil && *ch.Max < *ch.Min {
		return errors.New("invalid or inconsistent tool check in saved plan")
	}
	saved := f.Activation
	f.setActivation(ch.Tool, *ch.Min, ch.Max)
	if current && !equalPtr(saved, f.Activation) {
		return errors.New("inconsistent activation polarity")
	}
	if f.Activation == nil || f.Outcome != check.Passed && f.Outcome != check.Failed {
		return nil
	}
	if f.Matches == nil || *f.Matches > requests {
		return errors.New("missing or impossible activation match count")
	}
	inRange := *f.Matches >= *ch.Min && (ch.Max == nil || *f.Matches <= *ch.Max)
	if inRange != (f.Outcome == check.Passed) {
		return errors.New("activation matches contradict the finding")
	}
	return nil
}
