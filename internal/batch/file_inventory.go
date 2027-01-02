package batch

import (
	"bytes"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ivanhxlabs/evalspan/internal/builtin"
	"github.com/ivanhxlabs/evalspan/internal/claudecode"
	"github.com/ivanhxlabs/evalspan/internal/codexcli"
	"github.com/ivanhxlabs/evalspan/internal/harness"
	"github.com/ivanhxlabs/evalspan/internal/plan"
)

type FileInventory struct {
	WorkspaceSkill bool            `json:"workspaceSkill"`
	Complete       bool            `json:"complete"`
	WorkspaceEmpty bool            `json:"workspaceEmpty"`
	Copies         map[string]bool `json:"copies"`
	instructions   map[string][]string
}

func planInstructions(p *plan.Plan) map[string][]string {
	instructions := map[string][]string{}
	for _, target := range p.Targets {
		for _, skill := range target.Skills {
			if _, ok := instructions[skill.SHA256]; ok {
				continue
			}
			body := skill.Instructions()
			parts := []string{normalizedInstructions(body)}
			var longest string
			for line := range strings.SplitSeq(body, "\n") {
				if strings.HasPrefix(strings.TrimSpace(line), "#") {
					continue
				}
				words := normalizedInstructions(line)
				if len(words) > len(longest) {
					longest = words
				}
				if strings.Count(words, " ") >= 3 {
					parts = append(parts, words)
				}
			}
			if len(longest) > 1 {
				parts = append(parts, longest)
			}
			instructions[skill.SHA256] = slices.Compact(parts)
		}
	}
	return instructions
}

func normalizedInstructions(text string) string {
	var b strings.Builder
	b.WriteByte(' ')
	word := false
	for _, r := range text {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			b.WriteRune(unicode.ToLower(r))
			word = true
		} else if word {
			b.WriteByte(' ')
			word = false
		}
	}
	if word {
		b.WriteByte(' ')
	}
	return strings.TrimSpace(b.String())
}

func (o *Owner) stagedFileInventory(l Launch) *FileInventory {
	f := &FileInventory{
		Complete:     l.Case.Setup == nil && len(l.Case.AddDirInputs) == 0 && len(l.Fakes) == 0,
		Copies:       map[string]bool{},
		instructions: o.instructions,
	}
	for digest := range o.instructions {
		f.Copies[digest] = false
	}
	f.scan([]byte(l.Target.PromptFor(l.Case.Ref(), l.Case.Prompt)), "")
	f.scan([]byte(l.Case.AppendSystemPrompt), "")
	for _, value := range l.Case.Env {
		f.scan([]byte(value), "")
	}
	for _, skill := range l.Target.Skills {
		for _, file := range skill.ArchiveSources() {
			f.scan(file.Data, skill.SHA256)
		}
	}
	for _, agent := range l.Target.Agents {
		f.scan(agent.ArchiveData(), "")
	}
	return f
}

func (f *FileInventory) observe(path string, data []byte) {
	if strings.EqualFold(filepath.Base(path), "SKILL.md") {
		f.WorkspaceSkill = true
	}
	f.scan(data, "")
}

func (f *FileInventory) scan(data []byte, ownSkill string) {
	if len(f.instructions) == 0 {
		return
	}
	if data == nil || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		f.Complete = false
		return
	}
	text := normalizedInstructions(string(data))
	for digest, instructions := range f.instructions {
		if digest != ownSkill && !f.Copies[digest] && slices.ContainsFunc(instructions, func(part string) bool { return strings.Contains(text, part) }) {
			f.Copies[digest] = true
		}
	}
}

func (f *FileInventory) valid() bool {
	if f.WorkspaceEmpty && f.WorkspaceSkill {
		return false
	}
	for digest := range f.Copies {
		if !plan.IsValidSHA256(digest) {
			return false
		}
	}
	return true
}

func (f *FileInventory) matchesSkills(sp *savedPlan) bool {
	for digest := range f.Copies {
		if !sp.skillDigests[digest] {
			return false
		}
	}
	return len(f.Copies) == len(sp.skillDigests)
}

func hasFileInventory(r Result) bool {
	for _, e := range r.Evaluations {
		for _, t := range e.Trials {
			if t.FileInventory != nil {
				return true
			}
		}
	}
	return false
}

func shellCanReadOutside(side *sideCaseData) bool {
	cs := side.savedCase
	req := harness.Request{ToolsRestricted: cs.AllowedTools != nil, DisallowedTools: cs.DisallowedTools}
	if cs.AllowedTools != nil {
		req.Tools = *cs.AllowedTools
	}
	switch side.target.Adapter {
	case claudecode.Name:
		return claudecode.ShellEnabled(req) || slices.ContainsFunc(side.countable, func(t observedTrial) bool {
			return t.obs.tools == nil || slices.Contains(*t.obs.tools, "Bash")
		})
	case codexcli.Name:
		return codexcli.ShellEnabled(req)
	}
	return false
}

func (c *casePairCheck) checkFileInventory(base, candidate *sideCaseData) {
	without, with, label := base, candidate, "baseline"
	if !c.availability.withoutIsBaseline {
		without, with, label = candidate, base, "candidate"
	}
	spec, builtIn := builtin.Lookup(without.target.Adapter)
	if shellCanReadOutside(without) {
		c.inventoryGap(fmt.Sprintf("%s shell access can expose copies outside the inventoried trial files", label))
	}
	for _, side := range []*sideCaseData{without, with} {
		for _, t := range side.countable {
			if t.trial.Status != Completed {
				c.inventoryGap("incomplete trial evidence cannot establish skill availability")
			}
		}
	}
	for _, retained := range without.target.Skills {
		for _, side := range []*sideCaseData{without, with} {
			for _, t := range side.countable {
				if t.obs.skills != nil && !skillObservedForAdapter(*t.obs.skills, side.target.Skills, retained.Name, side.target.Adapter) {
					c.inventoryGap(fmt.Sprintf("retained skill %q was not observed on both sides", retained.Name))
				}
			}
		}
	}
	for _, skill := range with.target.Skills {
		if !slices.Contains(c.availability.removedSkills, skill.Name) {
			continue
		}
		for _, t := range without.countable {
			files := t.trial.FileInventory
			var gap, exclusion string
			switch {
			case files == nil:
				gap = fmt.Sprintf("cannot verify absence of skill %q: missing %s file inventory", skill.Name, label)
			case files.WorkspaceSkill:
				exclusion = fmt.Sprintf("%s workspace contained a SKILL.md; absence of skill %q cannot be verified", label, skill.Name)
			case files.Copies[skill.SHA256]:
				exclusion = fmt.Sprintf("%s contained text matching the instructions for skill %q; absence cannot be verified", label, skill.Name)
			case !files.Complete || !inventoryCovers(t.trial, skill.SHA256, with):
				gap = fmt.Sprintf("cannot verify absence of skill %q: incomplete %s file inventory", skill.Name, label)
			case builtIn && (!spec.DeniesReads || t.obs.deniedReads == nil || !deniedPathCovered(skill.RealPath, *t.obs.deniedReads)):
				gap = fmt.Sprintf("%s cannot establish that reads of the original skill %q were denied", label, skill.Name)
			}
			if exclusion != "" && !slices.Contains(c.excludeReasons, exclusion) {
				c.controlledExclusion = true
				c.excludeReasons = append(c.excludeReasons, exclusion)
			}
			if gap != "" {
				c.inventoryGap(gap)
			}
		}
	}
}

func (c *casePairCheck) inventoryGap(gap string) {
	if c.absenceUnverifiedNote != "" {
		return
	}
	c.absenceUnverifiedNote = gap
	c.unverifiable = append(c.unverifiable, gap)
	c.caseDisclosures = append(c.caseDisclosures, gap)
	c.disclosures = append(c.disclosures, gap)
}

func inventoryCovers(baseline Trial, digest string, with *sideCaseData) bool {
	f := baseline.FileInventory
	if _, checked := f.Copies[digest]; checked {
		return true
	}
	if !f.WorkspaceEmpty || with.savedCase.EnvNames != nil && len(*with.savedCase.EnvNames) != 0 {
		return false
	}
	for _, t := range with.countable {
		other := t.trial.FileInventory
		if baseline.Asked != t.trial.Asked || other == nil || !other.Complete || !other.WorkspaceEmpty {
			return false
		}
		if present, checked := other.Copies[digest]; !checked || present {
			return false
		}
	}
	return true
}
