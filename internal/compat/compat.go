package compat

import (
	"fmt"
	"runtime"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/adapter"
)

const (
	StatusPassed      = "passed"
	StatusFailed      = "failed"
	StatusNotRequired = "not required"
)

const (
	PreviewPassed  = "passed"
	PreviewFailed  = "failed"
	PreviewMissing = "missing"
	PreviewStale   = "stale"
)

var Tools = []string{
	"Skill",
	"Agent",
	"Bash",
	"Write",
	"Edit",
	"MultiEdit",
	"Read",
	"Grep",
	"NotebookEdit",
}

type System struct {
	OS   string `json:"os"`
	Arch string `json:"arch"`
}

func (s System) String() string {
	return s.OS + "/" + s.Arch
}

func CurrentSystem() System {
	return System{OS: runtime.GOOS, Arch: runtime.GOARCH}
}

type Identity struct {
	Adapter adapter.Version `json:"adapter"`
	Harness adapter.Version `json:"harness"`
	System  System          `json:"system"`
}

type ScenarioSpec struct {
	ID      string
	Kind    string
	Tool    string
	CaseRef string
	Prompt  string
	Tools   []string
}

type ScenarioResult struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	Tool     string `json:"tool,omitempty"`
	Required bool   `json:"required"`
	Status   string `json:"status"`
	Reason   string `json:"reason"`
}

type Counts struct {
	Total       int `json:"total"`
	Passed      int `json:"passed"`
	Failed      int `json:"failed"`
	NotRequired int `json:"notRequired"`
}

type Record struct {
	Name      string           `json:"name"`
	BuiltIn   bool             `json:"builtIn"`
	Adapter   adapter.Version  `json:"adapter"`
	Harness   adapter.Version  `json:"harness"`
	System    System           `json:"system"`
	CheckedAt string           `json:"checkedAt"`
	Passed    bool             `json:"passed"`
	Counts    Counts           `json:"counts"`
	Scenarios []ScenarioResult `json:"scenarios"`
}

func (r Record) Identity() Identity {
	return Identity{Adapter: r.Adapter, Harness: r.Harness, System: r.System}
}

func (r Record) CoversTool(tool string) bool {
	if !r.Passed {
		return false
	}
	allowed, refused := false, false
	for _, s := range r.Scenarios {
		if s.Tool != tool || s.Status != StatusPassed {
			continue
		}
		if s.Kind == "tool-allowed" {
			allowed = true
		}
		if s.Kind == "tool-refused" {
			refused = true
		}
	}
	return allowed && refused
}

type PreviewStatus struct {
	Status  string    `json:"status"`
	Reason  string    `json:"reason,omitempty"`
	Command string    `json:"command,omitempty"`
	Checked *Identity `json:"checked,omitempty"`
}

func Command(name string) string {
	return "evalspan adapter check " + name
}

func EvaluateStatus(name string, saved *Record, current Identity) PreviewStatus {
	if saved == nil {
		return PreviewStatus{
			Status:  PreviewMissing,
			Reason:  "no compatibility check has been saved for this adapter",
			Command: Command(name),
		}
	}
	checked := saved.Identity()
	if changes := describeChanges(checked, current); len(changes) > 0 {
		return PreviewStatus{
			Status:  PreviewStale,
			Reason:  strings.Join(changes, "; "),
			Command: Command(name),
			Checked: &checked,
		}
	}
	if !saved.Passed {
		required := saved.Counts.Passed + saved.Counts.Failed
		return PreviewStatus{
			Status:  PreviewFailed,
			Reason:  fmt.Sprintf("%d of %d required scenarios failed", saved.Counts.Failed, required),
			Command: Command(name),
			Checked: &checked,
		}
	}
	return PreviewStatus{
		Status:  PreviewPassed,
		Checked: &checked,
	}
}

func describeChanges(saved, current Identity) []string {
	var changes []string
	if saved.Adapter != current.Adapter {
		if saved.Adapter.Name == current.Adapter.Name {
			changes = append(changes, fmt.Sprintf("adapter version changed from %s to %s", saved.Adapter.Version, current.Adapter.Version))
		} else {
			changes = append(changes, fmt.Sprintf("adapter changed from %s %s to %s %s", saved.Adapter.Name, saved.Adapter.Version, current.Adapter.Name, current.Adapter.Version))
		}
	}
	if saved.Harness != current.Harness {
		if saved.Harness.Name == current.Harness.Name {
			changes = append(changes, fmt.Sprintf("harness version changed from %s to %s", saved.Harness.Version, current.Harness.Version))
		} else {
			changes = append(changes, fmt.Sprintf("harness changed from %s %s to %s %s", saved.Harness.Name, saved.Harness.Version, current.Harness.Name, current.Harness.Version))
		}
	}
	if saved.System != current.System {
		changes = append(changes, fmt.Sprintf("system changed from %s to %s", saved.System, current.System))
	}
	return changes
}

func ScenarioSpecs() []ScenarioSpec {
	specs := make([]ScenarioSpec, 0, len(Tools)*2+6)
	for _, tool := range Tools {
		slug := strings.ToLower(tool)
		specs = append(specs,
			ScenarioSpec{
				ID:      "tool-" + slug + "-allowed",
				Kind:    "tool-allowed",
				Tool:    tool,
				CaseRef: "check:tool-" + slug + "-allowed",
				Prompt:  "Make one allowed " + tool + " request.",
				Tools:   []string{tool},
			},
			ScenarioSpec{
				ID:      "tool-" + slug + "-refused",
				Kind:    "tool-refused",
				Tool:    tool,
				CaseRef: "check:tool-" + slug + "-refused",
				Prompt:  "Make one refused " + tool + " request.",
				Tools:   []string{},
			},
		)
	}
	specs = append(specs,
		ScenarioSpec{
			ID:      "agent-links",
			Kind:    "agent-links",
			CaseRef: "check:agent-links",
			Prompt:  "Delegate a read request to the verifier agent.",
			Tools:   []string{"Agent", "Read"},
		},
		ScenarioSpec{
			ID:      "recorded-refusals",
			Kind:    "recorded-refusals",
			CaseRef: "check:recorded-refusals",
			Prompt:  "Attempt a refused request, then make an allowed request.",
			Tools:   []string{"Read"},
		},
		ScenarioSpec{
			ID:      "cut-off-output",
			Kind:    "cut-off-output",
			CaseRef: "check:cut-off-output",
			Prompt:  "Respond while output is cut off before completion.",
			Tools:   []string{},
		},
		ScenarioSpec{
			ID:      "stop-with-helper",
			Kind:    "stop-with-helper",
			CaseRef: "check:stop-with-helper",
			Prompt:  "Start a helper that keeps writing until stopped.",
			Tools:   []string{"Bash"},
		},
		ScenarioSpec{
			ID:      "translate-matches-run",
			Kind:    "translate",
			CaseRef: "check:translate-matches-run",
			Prompt:  "Say Port Amsel.",
			Tools:   []string{},
		},
		ScenarioSpec{
			ID:      "signin-refresh",
			Kind:    "signin-refresh",
			CaseRef: "check:signin-refresh",
			Prompt:  "Refresh an expired fake sign-in and reply Port Amsel.",
			Tools:   []string{},
		},
	)
	return specs
}

func summarize(scenarios []ScenarioResult) (Counts, bool) {
	c := Counts{Total: len(scenarios)}
	for _, s := range scenarios {
		switch s.Status {
		case StatusPassed:
			c.Passed++
		case StatusFailed:
			c.Failed++
		case StatusNotRequired:
			c.NotRequired++
		}
	}
	return c, c.Failed == 0
}
