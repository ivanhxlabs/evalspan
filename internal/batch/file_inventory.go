package batch

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ivanhxlabs/evalspan/internal/builtin"
	"github.com/ivanhxlabs/evalspan/internal/claudecode"
	"github.com/ivanhxlabs/evalspan/internal/codexcli"
	"github.com/ivanhxlabs/evalspan/internal/events"
	"github.com/ivanhxlabs/evalspan/internal/harness"
	"github.com/ivanhxlabs/evalspan/internal/home"
	"github.com/ivanhxlabs/evalspan/internal/plan"
	"github.com/ivanhxlabs/evalspan/internal/strictjson"
)

type instructionIndex struct {
	needles     map[string][]string
	unscannable map[string]bool
}

func (idx instructionIndex) empty() bool {
	return len(idx.needles) == 0 && len(idx.unscannable) == 0
}

type FileInventory struct {
	WorkspaceSkill bool            `json:"workspaceSkill"`
	Complete       bool            `json:"complete"`
	WorkspaceEmpty bool            `json:"workspaceEmpty"`
	Copies         map[string]bool `json:"copies"`
	instructions   instructionIndex
}

func planInstructions(p *plan.Plan) instructionIndex {
	idx := instructionIndex{
		needles:     map[string][]string{},
		unscannable: map[string]bool{},
	}
	for _, target := range p.Targets {
		for _, skill := range target.Skills {
			if _, ok := idx.needles[skill.SHA256]; ok || idx.unscannable[skill.SHA256] {
				continue
			}
			needles, scannable := extractSkillNeedles(skill.ArchiveSources())
			if len(needles) > 0 {
				idx.needles[skill.SHA256] = needles
			}
			if !scannable {
				idx.unscannable[skill.SHA256] = true
			}
		}
	}
	return idx
}

func extractSkillNeedles(sources []plan.SuiteSource) ([]string, bool) {
	if len(sources) == 0 {
		return nil, false
	}
	var parts []string
	scannable := true
	for i, src := range sources {
		if !utf8.Valid(src.Data) || bytes.IndexByte(src.Data, 0) >= 0 {
			scannable = false
			continue
		}
		text := string(src.Data)
		var fileParts []string
		if i == 0 {
			fileParts = extractTextNeedles(plan.SkillBody(text))
			if len(fileParts) == 0 {
				fileParts = extractTextNeedles(text)
			}
		} else {
			fileParts = extractTextNeedles(text)
		}
		parts = append(parts, fileParts...)
	}
	if len(parts) == 0 {
		return nil, false
	}
	slices.Sort(parts)
	return slices.Compact(parts), scannable
}

func extractTextNeedles(text string) []string {
	full := normalizedInstructions(text)
	if full == "" {
		return nil
	}
	parts := []string{full}
	var longest string
	for line := range strings.SplitSeq(text, "\n") {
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
	if len(longest) >= 4 {
		parts = append(parts, longest)
	}
	slices.Sort(parts)
	return slices.Compact(parts)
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
	staged := map[string]bool{}
	for _, skill := range l.Target.Skills {
		staged[skill.SHA256] = true
	}
	for digest := range o.instructions.needles {
		f.Copies[digest] = false
	}
	for digest := range o.instructions.unscannable {
		f.Copies[digest] = false
		if !staged[digest] {
			f.Complete = false
		}
	}
	f.scan([]byte(l.Target.PromptFor(l.Case.Ref(), l.Case.Prompt)), nil)
	f.scan([]byte(l.Case.AppendSystemPrompt), nil)
	for _, value := range l.Case.Env {
		f.scan([]byte(value), nil)
	}
	for _, skill := range l.Target.Skills {
		ignore := map[string]bool{skill.SHA256: true}
		for _, file := range skill.ArchiveSources() {
			f.scan(file.Data, ignore)
		}
	}
	for _, agent := range l.Target.Agents {
		f.scan(agent.ArchiveData(), nil)
	}
	return f
}

func (f *FileInventory) observe(path string, data []byte) {
	if strings.EqualFold(filepath.Base(path), "SKILL.md") {
		f.WorkspaceSkill = true
	}
	f.scan(data, nil)
}

func (f *FileInventory) hasUnignored(ignore map[string]bool) bool {
	for digest := range f.instructions.needles {
		if !ignore[digest] {
			return true
		}
	}
	return false
}

func (f *FileInventory) scan(data []byte, ignore map[string]bool) {
	if !f.hasUnignored(ignore) {
		return
	}
	if data == nil || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		f.Complete = false
		return
	}
	text := normalizedInstructions(string(data))
	for digest, instructions := range f.instructions.needles {
		if !ignore[digest] && !f.Copies[digest] && slices.ContainsFunc(instructions, func(part string) bool { return strings.Contains(text, part) }) {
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
		return codexcli.ShellEnabled(req) || slices.ContainsFunc(side.countable, func(t observedTrial) bool {
			return t.obs.tools != nil && (slices.Contains(*t.obs.tools, "Bash") || slices.Contains(*t.obs.tools, "exec_command") || slices.Contains(*t.obs.tools, "shell_command"))
		})
	}
	return false
}

func (c *casePairCheck) checkFileInventory(baseSrc, candSrc compareSource, base, candidate *sideCaseData) {
	withoutSrc, withSrc := baseSrc, candSrc
	without, with, label := base, candidate, "baseline"
	if !c.availability.withoutIsBaseline {
		withoutSrc, withSrc = candSrc, baseSrc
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
			case !files.Complete:
				gap = fmt.Sprintf("cannot verify absence of skill %q: incomplete %s file inventory", skill.Name, label)
			default:
				copied, covered := inventoryCovers(withoutSrc, withSrc, t.trial, skill, with)
				switch {
				case copied:
					exclusion = fmt.Sprintf("%s contained text matching the instructions for skill %q; absence cannot be verified", label, skill.Name)
				case !covered:
					gap = fmt.Sprintf("cannot verify absence of skill %q: incomplete %s file inventory", skill.Name, label)
				case builtIn && (!spec.DeniesReads || t.obs.deniedReads == nil || !deniedPathCovered(skill.RealPath, *t.obs.deniedReads)):
					gap = fmt.Sprintf("%s cannot establish that reads of the original skill %q were denied", label, skill.Name)
				}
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

func inventoryCovers(withoutSrc, withSrc compareSource, baseline Trial, skill savedSkill, with *sideCaseData) (copied, covered bool) {
	f := baseline.FileInventory
	if _, checked := f.Copies[skill.SHA256]; checked {
		return false, true
	}
	if !f.WorkspaceEmpty || with.savedCase.EnvNames != nil && len(*with.savedCase.EnvNames) != 0 {
		return false, false
	}
	for _, t := range with.countable {
		other := t.trial.FileInventory
		if baseline.Asked != t.trial.Asked || other == nil || !other.Complete || !other.WorkspaceEmpty {
			return false, false
		}
		if present, checked := other.Copies[skill.SHA256]; !checked || present {
			return false, false
		}
	}
	sources, err := readArchivedSkillSources(withSrc.folder, with.target.Name, skill)
	if err != nil {
		return false, false
	}
	needles, scannable := extractSkillNeedles(sources)
	if !scannable || len(needles) == 0 {
		return false, false
	}
	outputs, ok := readTrialToolOutputs(withoutSrc, baseline)
	if !ok {
		return false, false
	}
	for _, output := range outputs {
		if !utf8.ValidString(output) || strings.IndexByte(output, 0) >= 0 {
			return false, false
		}
		text := normalizedInstructions(output)
		if slices.ContainsFunc(needles, func(part string) bool { return strings.Contains(text, part) }) {
			return true, false
		}
	}
	return false, true
}

func readArchivedSkillSources(folder *home.Folder, targetName string, skill savedSkill) ([]plan.SuiteSource, error) {
	if folder == nil || len(skill.Included) == 0 {
		return nil, os.ErrNotExist
	}
	skillsRoot, err := folder.Sub("skills", home.OpenExisting)
	if err != nil {
		return nil, err
	}
	defer func() { _ = skillsRoot.Close() }()
	targetDir, err := skillsRoot.Sub(targetName, home.OpenExisting)
	if err != nil {
		return nil, err
	}
	defer func() { _ = targetDir.Close() }()
	skillDir, err := targetDir.Sub(skill.Name, home.OpenExisting)
	if err != nil {
		return nil, err
	}
	defer func() { _ = skillDir.Close() }()
	out := make([]plan.SuiteSource, 0, len(skill.Included))
	for _, rel := range skill.Included {
		data, err := readArchiveFile(skillDir, rel)
		if err != nil {
			return nil, err
		}
		out = append(out, plan.SuiteSource{Path: rel, Data: data})
	}
	return out, nil
}

func readArchiveFile(root *home.Folder, rel string) ([]byte, error) {
	parts := strings.Split(rel, "/")
	dir := root
	var opened []*home.Folder
	defer func() { closeFolders(opened) }()
	for _, part := range parts[:len(parts)-1] {
		sub, err := dir.Sub(part, home.OpenExisting)
		if err != nil {
			return nil, err
		}
		opened = append(opened, sub)
		dir = sub
	}
	return readEvidenceFile(dir, parts[len(parts)-1])
}

func readTrialToolOutputs(src compareSource, t Trial) ([]string, bool) {
	if src.eval.Adapter != claudecode.Name && src.eval.Adapter != codexcli.Name {
		return nil, true
	}
	if src.folder == nil || t.Attempt == nil {
		return nil, false
	}
	attempts, err := src.folder.Sub("attempts", home.OpenExisting)
	if err != nil {
		return nil, false
	}
	defer func() { _ = attempts.Close() }()
	attemptDir, err := attempts.Sub(strconv.Itoa(*t.Attempt), home.OpenExisting)
	if err != nil {
		return nil, false
	}
	defer func() { _ = attemptDir.Close() }()
	_, outputs, malformed, err := collectObservedTools(src.eval.Adapter, events.Summary{}, attemptDir)
	if err != nil || malformed {
		return nil, false
	}
	return outputs, true
}

func validateNullFileInventory(data []byte) error {
	var doc struct {
		Evaluations []struct {
			Trials []struct {
				Status        TrialStatus     `json:"status"`
				FileInventory json.RawMessage `json:"fileInventory"`
			} `json:"trials"`
		} `json:"evaluations"`
	}
	if err := strictjson.DecodeOpen(data, &doc); err != nil {
		return err
	}
	recorded := 0
	for _, e := range doc.Evaluations {
		for _, t := range e.Trials {
			recorded++
			if len(t.FileInventory) > 0 && bytes.Equal(bytes.TrimSpace(t.FileInventory), []byte("null")) && t.Status != SetupError {
				return fmt.Errorf("invalid null fileInventory at trial %d", recorded)
			}
		}
	}
	return nil
}
