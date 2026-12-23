package batch

import (
	"encoding/json"
	"errors"
	"fmt"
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

func readSavedChecks(folder *home.Folder) (map[string]map[string]savedCheck, error) {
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
	cases := make(map[string]map[string]savedCheck)
	for _, c := range saved.Cases {
		if cases[c.Ref()] != nil {
			return nil, errors.New("duplicate case in saved plan")
		}
		checks := make(map[string]savedCheck)
		for _, ch := range c.Checks {
			if _, ok := checks[ch.Name]; ok {
				return nil, errors.New("duplicate check in saved plan")
			}
			checks[ch.Name] = ch
		}
		cases[c.Ref()] = checks
	}
	return cases, nil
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
