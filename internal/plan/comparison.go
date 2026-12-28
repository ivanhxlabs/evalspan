package plan

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/strictjson"
)

type Comparison struct {
	Baseline  string `json:"baseline"`
	Candidate string `json:"candidate"`
	Change    string `json:"change"`
}

type comparisonEntry struct {
	Baseline  json.RawMessage `json:"baseline"`
	Candidate *string         `json:"candidate"`
	Change    *string         `json:"change"`
}

var validChangeKinds = []string{
	"skill-revision",
	"agent-definition",
	"model",
	"harness",
	"skill-availability",
	"all-skills-availability",
	"context-delivery",
	"full-configuration",
}

func ValidChange(v string) bool {
	return slices.Contains(validChangeKinds, v)
}

func ValidChanges() []string {
	return slices.Clone(validChangeKinds)
}

func ValidateComparisons(comparisons []Comparison, knownTargets map[string]bool) error {
	type compKey struct{ base, cand, change string }
	seenKeys := make(map[compKey]bool, len(comparisons))
	for i, cmp := range comparisons {
		if !knownTargets[cmp.Baseline] {
			return fmt.Errorf(`comparisons[%d].baseline names unknown target %q`, i, cmp.Baseline)
		}
		if !knownTargets[cmp.Candidate] {
			return fmt.Errorf(`comparisons[%d].candidate names unknown target %q`, i, cmp.Candidate)
		}
		if cmp.Baseline == cmp.Candidate {
			return fmt.Errorf(`comparisons[%d]: baseline and candidate must be different targets (both are %q)`, i, cmp.Baseline)
		}
		if !ValidChange(cmp.Change) {
			return fmt.Errorf(`comparisons[%d] has unknown change %q; use %s`, i, cmp.Change, strings.Join(validChangeKinds, ", "))
		}
		key := compKey{cmp.Baseline, cmp.Candidate, cmp.Change}
		if seenKeys[key] {
			return fmt.Errorf(`comparisons[%d]: duplicate comparison of %q and %q for %q`, i, cmp.Baseline, cmp.Candidate, cmp.Change)
		}
		seenKeys[key] = true
	}
	return nil
}

func resolveComparisons(planPath string, raw json.RawMessage, targets []Target) ([]Comparison, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	fail := func(format string, args ...any) ([]Comparison, error) {
		return nil, &Error{Code: "plan_invalid", Message: fmt.Sprintf("plan %s: ", planPath) + fmt.Sprintf(format, args...)}
	}
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return fail(`"comparisons" must be a list, not null`)
	}
	var entries []comparisonEntry
	if err := strictjson.Decode(raw, &entries); err != nil {
		return fail(`"comparisons": %v`, err)
	}
	knownTargets := make(map[string]bool, len(targets))
	for _, t := range targets {
		knownTargets[t.Name] = true
	}
	out := make([]Comparison, 0, len(entries))
	for i, entry := range entries {
		trimmedBase := bytes.TrimSpace(entry.Baseline)
		if len(trimmedBase) == 0 || bytes.Equal(trimmedBase, []byte("null")) {
			return fail(`comparisons[%d] needs a "baseline"`, i)
		}
		if trimmedBase[0] == '{' {
			var obj map[string]json.RawMessage
			if err := strictjson.DecodeOpen(trimmedBase, &obj); err != nil {
				return fail(`comparisons[%d].baseline: %v`, i, err)
			}
			return nil, &Error{
				Code:    "plan_setting_not_built",
				Field:   "baseline",
				Message: fmt.Sprintf(`plan %s: setting "baseline" in "comparisons" isn't built in this EvalSpan yet`, planPath),
			}
		}
		var baseName string
		if err := strictjson.Decode(trimmedBase, &baseName); err != nil {
			return fail(`comparisons[%d].baseline: %v`, i, err)
		}
		if strings.TrimSpace(baseName) == "" {
			return fail(`comparisons[%d].baseline can't be blank`, i)
		}
		if entry.Candidate == nil || strings.TrimSpace(*entry.Candidate) == "" {
			return fail(`comparisons[%d] needs a nonblank "candidate"`, i)
		}
		if entry.Change == nil || strings.TrimSpace(*entry.Change) == "" {
			return fail(`comparisons[%d] needs a nonblank "change"`, i)
		}
		out = append(out, Comparison{
			Baseline:  baseName,
			Candidate: *entry.Candidate,
			Change:    *entry.Change,
		})
	}
	if err := ValidateComparisons(out, knownTargets); err != nil {
		return fail("%v", err)
	}
	return out, nil
}
