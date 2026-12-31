package batch

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/check"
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
	Name           string                 `json:"name"`
	Type           string                 `json:"type"`
	Category       string                 `json:"category"`
	Actor          string                 `json:"actor,omitempty" added:"140"`
	Expected       string                 `json:"expected" added:"129"`
	Weight         float64                `json:"weight,omitempty"`
	Arm            string                 `json:"arm,omitempty" added:"132"`
	Tool           string                 `json:"tool,omitempty"`
	Min            *int                   `json:"min,omitempty" nullable:"no"`
	Max            *int                   `json:"max,omitempty" nullable:"no"`
	InputMatch     *string                `json:"input_match,omitempty" nullable:"no"`
	Result         string                 `json:"result,omitempty"`
	Before         check.ToolMatcher      `json:"before,omitempty"`
	After          check.ToolMatcher      `json:"after,omitempty"`
	Pattern        string                 `json:"pattern,omitempty"`
	Flags          string                 `json:"flags,omitempty"`
	Match          string                 `json:"match,omitempty"`
	Target         json.RawMessage        `json:"target,omitempty"`
	Path           string                 `json:"path,omitempty"`
	Exists         bool                   `json:"exists,omitempty"`
	Argv           []string               `json:"argv,omitempty" added:"241"`
	TimeoutSeconds *int                   `json:"timeoutSeconds,omitempty" added:"241" nullable:"no"`
	Overlay        []check.CommandOverlay `json:"overlay,omitempty" added:"241"`
	OverlaySHA256  string                 `json:"overlaySha256,omitempty" added:"241"`
	Unchanged      []string               `json:"unchanged,omitempty" added:"241"`
	EnvNames       []string               `json:"env,omitempty" added:"241"`
}

func (ch savedCheck) matchesInRange(n int) bool {
	return n >= *ch.Min && (ch.Max == nil || n <= *ch.Max)
}

func (f *Finding) validateActivation(ch savedCheck, requests int, current bool) error {
	if ch.Type != f.Type || ch.Category != f.Category || ch.Expected != f.Expected || strings.TrimSpace(ch.Tool) == "" {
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
	if ch.matchesInRange(*f.Matches) != (f.Outcome == check.Passed) {
		return errors.New("activation matches contradict the finding")
	}
	return nil
}
