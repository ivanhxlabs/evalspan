package compat

import (
	"fmt"
	"runtime"
	"slices"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/adapter"
	"github.com/ivanhxlabs/evalspan/internal/codexcli"
	"github.com/ivanhxlabs/evalspan/internal/harness"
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
	identity Identity
	ID       string
	Kind     string
	Tool     string
	CaseRef  string
	Prompt   string
	Tools    []string
}

type ScenarioResult struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	Tool     string `json:"tool"`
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

func CoverageForTrace(name string, saved *Record, current Identity) (bool, string) {
	if name == codexcli.Name || current.Adapter.Name == codexcli.Name || current.Harness.Name == codexcli.Spec.Label {
		return false, "Codex CLI's trace is its stream, which omits tool requests"
	}
	if ok, reason := coverageBase(name, saved, current); !ok {
		return false, reason
	}
	return coveragePassed(name, saved)
}

func CoverageForTool(name string, saved *Record, current Identity, tool string) (bool, string) {
	if ok, reason := coverageBase(name, saved, current); !ok {
		return false, reason
	}
	if !slices.Contains(Tools, tool) {
		return coveragePassed(name, saved)
	}
	var failed []string
	var notRequiredReason string
	allowedOK, refusedOK := false, false
	for _, s := range saved.Scenarios {
		if s.Tool != tool {
			continue
		}
		switch s.Kind {
		case "tool-allowed":
			switch s.Status {
			case StatusPassed:
				allowedOK = true
			case StatusNotRequired:
				if notRequiredReason == "" {
					notRequiredReason = s.Reason
				}
			default:
				failed = append(failed, s.ID)
			}
		case "tool-refused":
			switch s.Status {
			case StatusPassed:
				refusedOK = true
			case StatusNotRequired:
				if notRequiredReason == "" {
					notRequiredReason = s.Reason
				}
			default:
				failed = append(failed, s.ID)
			}
		}
	}
	if !allowedOK || !refusedOK {
		if len(failed) == 0 && notRequiredReason != "" {
			return false, notRequiredReason
		}
		if len(failed) == 0 {
			return false, fmt.Sprintf("the saved compatibility check for adapter %q did not prove visibility of tool %s; run: %s",
				name, tool, Command(name))
		}
		return false, fmt.Sprintf("the saved compatibility check for adapter %q failed for tool %s (%s); run: %s",
			name, tool, strings.Join(failed, ", "), Command(name))
	}
	return coveragePassed(name, saved)
}

func coveragePassed(name string, saved *Record) (bool, string) {
	if !saved.Passed {
		required := saved.Counts.Passed + saved.Counts.Failed
		return false, fmt.Sprintf("the saved compatibility check for adapter %q failed (%d of %d required scenarios failed); run: %s",
			name, saved.Counts.Failed, required, Command(name))
	}
	return true, ""
}

func coverageBase(name string, saved *Record, current Identity) (bool, string) {
	if current.Adapter.Name == "" || current.Adapter.Version == "" || current.Harness.Name == "" || current.Harness.Version == "" {
		return false, "the start event didn't report the adapter and harness versions"
	}
	if saved == nil {
		return false, fmt.Sprintf("no compatibility check has been saved for adapter %q; run: %s", name, Command(name))
	}
	if changes := describeChanges(saved.Identity(), current); len(changes) > 0 {
		return false, fmt.Sprintf("the saved compatibility check for adapter %q is stale (%s); run: %s",
			name, strings.Join(changes, "; "), Command(name))
	}
	return true, ""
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
		allowed := []string{tool}
		if tool == "Edit" || tool == "MultiEdit" || tool == "NotebookEdit" {
			allowed = append(allowed, "Read")
		}
		specs = append(specs,
			ScenarioSpec{
				ID:      "tool-" + slug + "-allowed",
				Kind:    "tool-allowed",
				Tool:    tool,
				CaseRef: "check:tool-" + slug + "-allowed",
				Prompt:  "Make one allowed " + tool + " request.",
				Tools:   allowed,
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

func optionalBuiltInReason(spec harness.Spec, caps []string, sc ScenarioSpec) (string, bool) {
	if (sc.Kind == "tool-allowed" || sc.Kind == "tool-refused") && slices.Contains(spec.UnavailableTools, sc.Tool) {
		return fmt.Sprintf("%s doesn't have the %s tool", spec.Label, sc.Tool), true
	}
	if sc.Kind == "agent-links" && !slices.Contains(caps, "agents") {
		return fmt.Sprintf("%s doesn't claim the agents capability yet", spec.Label), true
	}
	return "", false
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
