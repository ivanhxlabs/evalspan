package batch

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/home"
	"github.com/ivanhxlabs/evalspan/internal/plan"
	"github.com/ivanhxlabs/evalspan/internal/strictjson"
)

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
		return nil, fmt.Errorf(`saved plan "trials" (%d) must be at least 1`, *saved.Trials)
	}
	if len(saved.Suites) == 0 {
		return nil, errors.New(`saved plan "suites" must not be empty`)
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
	suitePlanned := make(map[string]int, len(saved.Suites))
	totalTrials := 0
	for _, c := range saved.Cases {
		if !listedSuites[c.Suite] {
			return nil, fmt.Errorf("saved plan case %q references unknown suite %q", c.Ref(), c.Suite)
		}
		if cases[c.Ref()] != nil {
			return nil, fmt.Errorf("saved plan has duplicate case %q", c.Ref())
		}
		trials := saved.TrialsFor(c.Case)
		if trials < 1 {
			return nil, fmt.Errorf("saved plan case %q has invalid trial count %d", c.Ref(), trials)
		}
		if trials > math.MaxInt-suitePlanned[c.Suite] || trials > math.MaxInt-totalTrials {
			return nil, fmt.Errorf("saved plan case %q in suite %q overflows planned trial count", c.Ref(), c.Suite)
		}
		suitePlanned[c.Suite] += trials
		totalTrials += trials
		checks := make(map[string]savedCheck, len(c.Checks))
		for _, ch := range c.Checks {
			if _, ok := checks[ch.Name]; ok {
				return nil, fmt.Errorf("saved plan case %q has duplicate check %q", c.Ref(), ch.Name)
			}
			checks[ch.Name] = ch
		}
		cases[c.Ref()] = checks
	}
	for _, s := range saved.Suites {
		if suitePlanned[s.Alias] < 1 {
			return nil, fmt.Errorf("saved plan suite %q has no cases", s.Alias)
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
