package plan

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/strictjson"
)

type TargetBaseline struct {
	Candidate       string            `json:"candidate"`
	RemoveSkill     string            `json:"removeSkill,omitempty"`
	RemoveAllSkills bool              `json:"removeAllSkills,omitempty"`
	SharedTasks     map[string]string `json:"sharedTasks,omitempty"`
}

func (b *TargetBaseline) Equal(other *TargetBaseline) bool {
	if b == nil || other == nil {
		return b == other
	}
	return b.Candidate == other.Candidate &&
		b.RemoveSkill == other.RemoveSkill &&
		b.RemoveAllSkills == other.RemoveAllSkills &&
		(b.SharedTasks == nil) == (other.SharedTasks == nil) &&
		maps.Equal(b.SharedTasks, other.SharedTasks)
}

type Comparison struct {
	Baseline        string            `json:"baseline"`
	Candidate       string            `json:"candidate"`
	Change          string            `json:"change"`
	RemoveSkill     string            `json:"removeSkill,omitempty" added:"163"`
	RemoveAllSkills bool              `json:"removeAllSkills,omitempty" added:"163"`
	SharedTasks     map[string]string `json:"sharedTasks,omitempty" added:"163"`
}

func (c Comparison) GeneratedBaseline() bool {
	return c.RemoveSkill != "" || c.RemoveAllSkills
}

type comparisonEntry struct {
	Baseline    json.RawMessage    `json:"baseline"`
	Candidate   *string            `json:"candidate"`
	Change      *string            `json:"change"`
	SharedTasks *map[string]string `json:"sharedTasks"`
}

type baselineObject struct {
	RemoveSkill     *string `json:"removeSkill"`
	RemoveAllSkills *bool   `json:"removeAllSkills"`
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
		if cmp.RemoveSkill != "" && cmp.RemoveAllSkills {
			return fmt.Errorf(`comparisons[%d]: cannot set both "removeSkill" and "removeAllSkills"`, i)
		}
		if cmp.RemoveSkill != "" && cmp.Change != "skill-availability" {
			return fmt.Errorf(`comparisons[%d]: "removeSkill" baseline requires change "skill-availability", not %q`, i, cmp.Change)
		}
		if cmp.RemoveAllSkills && cmp.Change != "all-skills-availability" {
			return fmt.Errorf(`comparisons[%d]: "removeAllSkills" baseline requires change "all-skills-availability", not %q`, i, cmp.Change)
		}
		if cmp.SharedTasks != nil {
			if !cmp.GeneratedBaseline() {
				return fmt.Errorf(`comparisons[%d]: "sharedTasks" is only allowed with a generated without-skill baseline`, i)
			}
			if len(cmp.SharedTasks) == 0 {
				return fmt.Errorf(`comparisons[%d]: "sharedTasks" must not be empty`, i)
			}
		}
		key := compKey{cmp.Baseline, cmp.Candidate, cmp.Change}
		if seenKeys[key] {
			return fmt.Errorf(`comparisons[%d]: duplicate comparison of %q and %q for %q`, i, cmp.Baseline, cmp.Candidate, cmp.Change)
		}
		seenKeys[key] = true
	}
	return nil
}

func generatedBaselineName(candidate, removeSkill string, removeAll bool, usedFolded map[string]bool) string {
	var raw string
	if removeAll {
		raw = candidate + "-without-skills"
	} else {
		raw = candidate + "-without-" + removeSkill
	}
	if len(raw) <= 64 && ValidName(raw) && !usedFolded[strings.ToLower(raw)] {
		usedFolded[strings.ToLower(raw)] = true
		return raw
	}
	sum := sha256.New()
	_, _ = fmt.Fprintf(sum, "%d:%s\x00%t\x00%d:%s", len(candidate), candidate, removeAll, len(removeSkill), removeSkill)
	digest := hex.EncodeToString(sum.Sum(nil))[:8]
	prefix := raw
	if len(prefix) > 64-1-len(digest) {
		prefix = prefix[:64-1-len(digest)]
	}
	prefix = strings.TrimRight(prefix, "-_")
	if prefix == "" {
		prefix = "baseline"
	}
	for n := 0; ; n++ {
		suffix := digest
		if n > 0 {
			suffix = fmt.Sprintf("%s-%d", digest, n)
		}
		maxPrefix := 64 - 1 - len(suffix)
		p := prefix
		if len(p) > maxPrefix {
			p = strings.TrimRight(p[:maxPrefix], "-_")
		}
		name := p + "-" + suffix
		if !usedFolded[strings.ToLower(name)] {
			usedFolded[strings.ToLower(name)] = true
			return name
		}
	}
}

func resolveComparisons(planPath string, raw json.RawMessage, targets []Target, cases []Case) ([]Comparison, []Target, error) {
	if len(raw) == 0 {
		return nil, nil, nil
	}
	fail := func(format string, args ...any) ([]Comparison, []Target, error) {
		return nil, nil, &Error{Code: "plan_invalid", Message: fmt.Sprintf("plan %s: ", planPath) + fmt.Sprintf(format, args...)}
	}
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return fail(`"comparisons" must be a list, not null`)
	}
	var entries []comparisonEntry
	if err := strictjson.Decode(raw, &entries); err != nil {
		return fail(`"comparisons": %v`, err)
	}
	ordinaryByName := make(map[string]Target, len(targets))
	knownTargets := make(map[string]bool, len(targets))
	usedFolded := make(map[string]bool, len(targets))
	for _, t := range targets {
		ordinaryByName[t.Name] = t
		knownTargets[t.Name] = true
		usedFolded[strings.ToLower(t.Name)] = true
	}
	knownCases := make(map[string]bool, len(cases))
	for _, c := range cases {
		knownCases[c.Ref()] = true
	}
	type genKey struct {
		cand, change, removeSkill string
		removeAll                 bool
	}
	seenGen := map[genKey]bool{}
	out := make([]Comparison, 0, len(entries))
	var generated []Target
	for i, entry := range entries {
		trimmedBase := bytes.TrimSpace(entry.Baseline)
		if len(trimmedBase) == 0 || bytes.Equal(trimmedBase, []byte("null")) {
			return fail(`comparisons[%d] needs a "baseline"`, i)
		}
		if entry.Candidate == nil || strings.TrimSpace(*entry.Candidate) == "" {
			return fail(`comparisons[%d] needs a nonblank "candidate"`, i)
		}
		if entry.Change == nil || strings.TrimSpace(*entry.Change) == "" {
			return fail(`comparisons[%d] needs a nonblank "change"`, i)
		}
		candName := *entry.Candidate
		change := *entry.Change
		if !ValidChange(change) {
			return fail(`comparisons[%d] has unknown change %q; use %s`, i, change, strings.Join(validChangeKinds, ", "))
		}
		if trimmedBase[0] == '{' {
			var obj baselineObject
			if err := strictjson.Decode(trimmedBase, &obj); err != nil {
				return fail(`comparisons[%d].baseline: %v`, i, err)
			}
			hasRemoveSkill := obj.RemoveSkill != nil
			hasRemoveAll := obj.RemoveAllSkills != nil
			if !hasRemoveSkill && !hasRemoveAll {
				return fail(`comparisons[%d].baseline must set "removeSkill" or "removeAllSkills"`, i)
			}
			if hasRemoveSkill && hasRemoveAll {
				return fail(`comparisons[%d].baseline cannot set both "removeSkill" and "removeAllSkills"`, i)
			}
			cand, ok := ordinaryByName[candName]
			if !ok {
				return fail(`comparisons[%d].candidate names unknown target %q`, i, candName)
			}
			var removeSkill string
			var removeAll bool
			var derivedSkills []Skill
			if hasRemoveSkill {
				if strings.TrimSpace(*obj.RemoveSkill) == "" || strings.ContainsRune(*obj.RemoveSkill, 0) {
					return fail(`comparisons[%d].baseline.removeSkill must be a nonblank skill name`, i)
				}
				if change != "skill-availability" {
					return fail(`comparisons[%d]: "removeSkill" baseline requires change "skill-availability", not %q`, i, change)
				}
				removeSkill = *obj.RemoveSkill
				found := false
				for _, sk := range cand.Skills {
					if sk.Name == removeSkill {
						found = true
						continue
					}
					derivedSkills = append(derivedSkills, sk)
				}
				if !found {
					return fail(`comparisons[%d].baseline.removeSkill: candidate target %q has no skill %q`, i, candName, removeSkill)
				}
			} else {
				if !*obj.RemoveAllSkills {
					return fail(`comparisons[%d].baseline.removeAllSkills must be true`, i)
				}
				if change != "all-skills-availability" {
					return fail(`comparisons[%d]: "removeAllSkills" baseline requires change "all-skills-availability", not %q`, i, change)
				}
				if len(cand.Skills) == 0 {
					return fail(`comparisons[%d].baseline.removeAllSkills: candidate target %q has no skills to remove`, i, candName)
				}
				removeAll = true
			}
			var sharedTasks map[string]string
			if entry.SharedTasks != nil {
				if len(*entry.SharedTasks) == 0 {
					return fail(`comparisons[%d].sharedTasks must list at least one case`, i)
				}
				sharedTasks = make(map[string]string, len(*entry.SharedTasks))
				for _, ref := range slices.Sorted(maps.Keys(*entry.SharedTasks)) {
					if !knownCases[ref] {
						return fail(`comparisons[%d].sharedTasks names unknown case %q`, i, ref)
					}
					task := (*entry.SharedTasks)[ref]
					if strings.TrimSpace(task) == "" || strings.ContainsRune(task, 0) {
						return fail(`comparisons[%d].sharedTasks[%q] must be a nonblank prompt`, i, ref)
					}
					sharedTasks[ref] = task
				}
			}
			gk := genKey{cand: candName, change: change, removeSkill: removeSkill, removeAll: removeAll}
			if seenGen[gk] {
				return fail(`comparisons[%d]: duplicate generated baseline comparison on candidate %q for %q`, i, candName, change)
			}
			seenGen[gk] = true
			genName := generatedBaselineName(candName, removeSkill, removeAll, usedFolded)
			knownTargets[genName] = true
			sources := maps.Clone(cand.Sources)
			if sources == nil {
				sources = map[string]Source{}
			}
			sources["skills"] = SourcePlan
			generated = append(generated, Target{
				Name:      genName,
				Adapter:   cand.Adapter,
				Model:     cand.Model,
				Effort:    cand.Effort,
				TurnLimit: cand.TurnLimit,
				Skills:    derivedSkills,
				Agents:    slices.Clone(cand.Agents),
				Sources:   sources,
				Baseline: &TargetBaseline{
					Candidate:       candName,
					RemoveSkill:     removeSkill,
					RemoveAllSkills: removeAll,
					SharedTasks:     maps.Clone(sharedTasks),
				},
			})
			out = append(out, Comparison{
				Baseline:        genName,
				Candidate:       candName,
				Change:          change,
				RemoveSkill:     removeSkill,
				RemoveAllSkills: removeAll,
				SharedTasks:     sharedTasks,
			})
			continue
		}
		if entry.SharedTasks != nil {
			return fail(`comparisons[%d]: "sharedTasks" is only allowed with a generated without-skill baseline`, i)
		}
		var baseName string
		if err := strictjson.Decode(trimmedBase, &baseName); err != nil {
			return fail(`comparisons[%d].baseline: %v`, i, err)
		}
		if strings.TrimSpace(baseName) == "" {
			return fail(`comparisons[%d].baseline can't be blank`, i)
		}
		if _, ok := ordinaryByName[baseName]; !ok {
			return fail(`comparisons[%d].baseline names unknown target %q`, i, baseName)
		}
		if _, ok := ordinaryByName[candName]; !ok {
			return fail(`comparisons[%d].candidate names unknown target %q`, i, candName)
		}
		out = append(out, Comparison{
			Baseline:  baseName,
			Candidate: candName,
			Change:    change,
		})
	}
	if err := ValidateComparisons(out, knownTargets); err != nil {
		return fail("%v", err)
	}
	return out, generated, nil
}
