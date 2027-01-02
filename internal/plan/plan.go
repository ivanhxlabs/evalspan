package plan

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/ivanhxlabs/evalspan/internal/check"
	"github.com/ivanhxlabs/evalspan/internal/events"
	"github.com/ivanhxlabs/evalspan/internal/fileio"
	"github.com/ivanhxlabs/evalspan/internal/home"
	"github.com/ivanhxlabs/evalspan/internal/strictjson"
)

const (
	planVersion           = 1
	DefaultAttemptSeconds = 600
)

type Error struct {
	Code    string
	Message string
	Field   string
}

func (e *Error) Error() string { return e.Message }

type file struct {
	Version     *int                    `json:"version"`
	Suites      *map[string]suiteEntry  `json:"suites"`
	Targets     *map[string]targetEntry `json:"targets"`
	Trials      *int                    `json:"trials"`
	Defaults    *defaultsEntry          `json:"defaults"`
	Judge       json.RawMessage         `json:"judge" built:"no"`
	Comparisons json.RawMessage         `json:"comparisons"`
	Exceptions  json.RawMessage         `json:"exceptions" built:"no"`
	Mappings    json.RawMessage         `json:"mappings" built:"no"`
	Limits      *limitsEntry            `json:"limits"`
	Policy      *policyEntry            `json:"policy"`
}

type limitsEntry struct {
	AttemptSeconds   *int            `json:"attemptSeconds"`
	Attempts         json.RawMessage `json:"attempts" built:"no"`
	JudgeAttempts    json.RawMessage `json:"judgeAttempts" built:"no"`
	Concurrency      json.RawMessage `json:"concurrency" built:"no"`
	ActiveSeconds    json.RawMessage `json:"activeSeconds" built:"no"`
	TransientRetries json.RawMessage `json:"transientRetries" built:"no"`
	StopOnBlocker    json.RawMessage `json:"stopOnBlocker" built:"no"`
}

type defaultsEntry struct {
	Adapter      *string                `json:"adapter"`
	Model        *string                `json:"model"`
	Effort       *string                `json:"effort"`
	Skills       *map[string]skillEntry `json:"skills"`
	Agents       *map[string]agentEntry `json:"agents"`
	ContextFiles json.RawMessage        `json:"contextFiles" built:"no"`
	TurnLimit    json.RawMessage        `json:"turnLimit"`
}

type policyEntry struct {
	PrivateFiles       *[]string       `json:"privateFiles"`
	Fakes              *[]fakeEntry    `json:"fakes"`
	SanitizeGitHistory json.RawMessage `json:"sanitizeGitHistory"`
	SensitivePatterns  json.RawMessage `json:"sensitivePatterns" built:"no"`
}

type GitHistoryPolicy struct {
	All   bool     `json:"all,omitempty"`
	Cases []string `json:"cases,omitempty"`
}

func (g *GitHistoryPolicy) AppliesTo(caseRef string) bool {
	if g == nil {
		return false
	}
	return g.All || slices.Contains(g.Cases, caseRef)
}

type suiteEntry struct {
	Format         *string            `json:"format"`
	File           *string            `json:"file"`
	Cases          json.RawMessage    `json:"cases"`
	Destinations   *map[string]string `json:"destinations"`
	SourceRoot     *string            `json:"sourceRoot"`
	SkillFreeCases *[]string          `json:"skillFreeCases"`
}

type targetEntry struct {
	Adapter      *string                `json:"adapter"`
	Model        *string                `json:"model"`
	Effort       *string                `json:"effort"`
	Skills       *map[string]skillEntry `json:"skills"`
	Agents       *map[string]agentEntry `json:"agents"`
	ContextFiles json.RawMessage        `json:"contextFiles" built:"no"`
	TurnLimit    *string                `json:"turnLimit"`
}

type Plan struct {
	Path               string            `json:"path"`
	Source             []byte            `json:"-"`
	Trials             *int              `json:"trials,omitempty"`
	AttemptSeconds     *int              `json:"attemptSeconds,omitempty"`
	Suites             []Suite           `json:"suites"`
	Targets            []Target          `json:"targets"`
	Cases              []Case            `json:"cases"`
	Comparisons        []Comparison      `json:"comparisons,omitempty"`
	PrivateFiles       []string          `json:"privateFiles"`
	Fakes              []Fake            `json:"fakes,omitempty"`
	SanitizeGitHistory *GitHistoryPolicy `json:"sanitizeGitHistory,omitempty"`

	allSuitePaths    []string
	allSkillPaths    []string
	allAgentPaths    []string
	allOverlayPaths  []string
	suiteExtraDenied map[string][]string
}

func (p *Plan) SuitePaths() []string {
	return p.allSuitePaths
}

func (p *Plan) SuiteExtraPaths(suitePath string) []string {
	return p.suiteExtraDenied[suitePath]
}

func (p *Plan) SkillPaths() []string {
	return p.allSkillPaths
}

func (p *Plan) AgentPaths() []string {
	return p.allAgentPaths
}

func (p *Plan) OverlayPaths() []string {
	return p.allOverlayPaths
}

func (p *Plan) SanitizesGitHistory(caseRef string) bool {
	return p.SanitizeGitHistory.AppliesTo(caseRef)
}

type SuiteSource struct {
	Path string
	Data []byte
}

type Suite struct {
	Alias          string        `json:"alias"`
	Format         string        `json:"format"`
	File           string        `json:"file"`
	SourceRoot     string        `json:"sourceRoot,omitempty"`
	SkillFreeCases []string      `json:"skillFreeCases,omitempty"`
	Path           string        `json:"-"`
	Source         []byte        `json:"-"`
	SourceFiles    []SuiteSource `json:"-"`
}

type Source string

const (
	SourceTarget   Source = "target"
	SourceDefaults Source = "defaults"
	SourcePlan     Source = "plan"
	SourceCase     Source = "case"
	SourceDefault  Source = "default"
)

type Target struct {
	Name      string            `json:"name"`
	Adapter   string            `json:"adapter"`
	Model     string            `json:"model"`
	Effort    string            `json:"effort"`
	TurnLimit string            `json:"turnLimit,omitempty"`
	Skills    []Skill           `json:"skills,omitempty"`
	Agents    []Agent           `json:"agents,omitempty"`
	Sources   map[string]Source `json:"sources"`
	Baseline  *TargetBaseline   `json:"baseline,omitempty"`
}

func (t Target) PromptFor(caseRef, defaultPrompt string) string {
	if t.Baseline != nil {
		if shared, ok := t.Baseline.SharedTasks[caseRef]; ok {
			return shared
		}
	}
	return defaultPrompt
}

func (p *Plan) TrialsFor(c Case) int {
	if p.Trials != nil {
		return *p.Trials
	}
	return c.Runs
}

func (p *Plan) TrialsSource(c Case) Source {
	if p.Trials != nil {
		return SourcePlan
	}
	if c.RunsSet {
		return SourceCase
	}
	return SourceDefault
}

func (p *Plan) MaxTurnsSource(c Case) Source {
	if c.MaxTurnsSet {
		return SourceCase
	}
	return SourceDefault
}

func ResolveTimeoutSeconds(caseTimeout, planAttempt *int) int {
	if caseTimeout != nil {
		return *caseTimeout
	}
	if planAttempt != nil {
		return *planAttempt
	}
	return DefaultAttemptSeconds
}

func (p *Plan) TimeoutFor(c Case) int {
	return ResolveTimeoutSeconds(c.TimeoutSeconds, p.AttemptSeconds)
}

func (p *Plan) TimeoutSource(c Case) Source {
	if c.TimeoutSet {
		return SourceCase
	}
	if c.TimeoutSeconds != nil {
		return SourceDefault
	}
	if p.AttemptSeconds != nil {
		return SourcePlan
	}
	return SourceDefault
}

func (p *Plan) Select(cases, targets, skills, agents, tags []string) error {
	var ordinary []Target
	generatedByName := map[string]Target{}
	for _, t := range p.Targets {
		if t.Baseline != nil {
			generatedByName[t.Name] = t
			continue
		}
		ordinary = append(ordinary, t)
	}
	p.Targets = ordinary
	hasTargetSkills := false
	hasTargetAgents := false
	for _, t := range p.Targets {
		if len(t.Skills) > 0 {
			hasTargetSkills = true
		}
		if len(t.Agents) > 0 {
			hasTargetAgents = true
		}
	}
	hasCaseSkills := false
	hasCaseAgents := false
	for _, c := range p.Cases {
		if c.SkillName != "" {
			hasCaseSkills = true
		}
		if !hasCaseSkills && !c.IsSkillFree() {
			for _, pl := range c.PluginInfos {
				if len(pl.Skills) > 0 {
					hasCaseSkills = true
					break
				}
			}
		}
		for _, ch := range c.Checks {
			if ch.Info().Actor != "" {
				hasCaseAgents = true
				break
			}
		}
		if !hasCaseAgents && !c.IsSkillFree() {
			for _, pl := range c.PluginInfos {
				if len(pl.Agents) > 0 {
					hasCaseAgents = true
					break
				}
			}
		}
	}
	if len(cases) > 0 {
		var selected []Case
		for _, c := range p.Cases {
			if slices.Contains(cases, c.Ref()) {
				selected = append(selected, c)
			}
		}
		p.Cases = selected
	}
	if len(tags) > 0 {
		var selected []Case
		for _, c := range p.Cases {
			if caseMatchesTag(c, tags) {
				selected = append(selected, c)
			}
		}
		p.Cases = selected
	}
	if len(targets) > 0 {
		var selected []Target
		for _, t := range p.Targets {
			if slices.Contains(targets, t.Name) {
				selected = append(selected, t)
			}
		}
		p.Targets = selected
	}
	if len(skills) > 0 {
		if !hasTargetSkills && !hasCaseSkills {
			p.Cases = nil
			p.Targets = nil
		} else {
			if hasTargetSkills {
				var selected []Target
				for _, t := range p.Targets {
					if targetMatchesSkill(t, skills) {
						selected = append(selected, t)
					}
				}
				p.Targets = selected
			}
			if hasCaseSkills {
				var selected []Case
				for _, c := range p.Cases {
					if caseMatchesSkill(c, p.Targets, skills) {
						selected = append(selected, c)
					}
				}
				p.Cases = selected
			} else {
				var selected []Case
				for _, c := range p.Cases {
					if !c.IsSkillFree() {
						selected = append(selected, c)
					}
				}
				p.Cases = selected
			}
		}
	}
	if len(agents) > 0 {
		if !hasTargetAgents && !hasCaseAgents {
			p.Cases = nil
			p.Targets = nil
		} else {
			callerSelected := slices.Contains(agents, events.Caller) && slices.ContainsFunc(p.Cases, func(c Case) bool {
				return caseMatchesAgent(c, nil, []string{events.Caller})
			})
			if hasTargetAgents && !callerSelected {
				var selected []Target
				for _, t := range p.Targets {
					if targetMatchesAgent(t, agents) {
						selected = append(selected, t)
					}
				}
				p.Targets = selected
			}
			if hasCaseAgents {
				var selected []Case
				for _, c := range p.Cases {
					if caseMatchesAgent(c, p.Targets, agents) {
						selected = append(selected, c)
					}
				}
				p.Cases = selected
			} else {
				var selected []Case
				for _, c := range p.Cases {
					if !c.IsSkillFree() {
						selected = append(selected, c)
					}
				}
				p.Cases = selected
			}
		}
	}
	usedSuites := map[string]bool{}
	keptKeysBySuite := map[string]map[string]bool{}
	for _, c := range p.Cases {
		usedSuites[c.Suite] = true
		if keptKeysBySuite[c.Suite] == nil {
			keptKeysBySuite[c.Suite] = map[string]bool{}
		}
		keptKeysBySuite[c.Suite][c.Key] = true
	}
	var keptSuites []Suite
	for _, s := range p.Suites {
		if usedSuites[s.Alias] {
			if len(s.SkillFreeCases) > 0 {
				var kept []string
				for _, name := range s.SkillFreeCases {
					if keptKeysBySuite[s.Alias][name] {
						kept = append(kept, name)
					}
				}
				s.SkillFreeCases = kept
			}
			keptSuites = append(keptSuites, s)
		}
	}
	p.Suites = keptSuites
	if len(p.Cases) == 0 || len(p.Targets) == 0 {
		var filters []string
		if len(cases) > 0 {
			filters = append(filters, "--case "+strings.Join(cases, ", "))
		}
		if len(targets) > 0 {
			filters = append(filters, "--target "+strings.Join(targets, ", "))
		}
		if len(skills) > 0 {
			filters = append(filters, "--skill "+strings.Join(skills, ", "))
		}
		if len(agents) > 0 {
			filters = append(filters, "--agent "+strings.Join(agents, ", "))
		}
		if len(tags) > 0 {
			filters = append(filters, "--tag "+strings.Join(tags, ", "))
		}
		return &Error{Code: "selection_empty", Message: fmt.Sprintf("plan %s: no case-target pairing matched %s", p.Path, strings.Join(filters, " and "))}
	}
	if len(p.Comparisons) > 0 {
		keptTargets := make(map[string]bool, len(p.Targets))
		for _, t := range p.Targets {
			keptTargets[t.Name] = true
		}
		keptCases := make(map[string]bool, len(p.Cases))
		for _, c := range p.Cases {
			keptCases[c.Ref()] = true
		}
		var keptComparisons []Comparison
		for _, cmp := range p.Comparisons {
			if cmp.GeneratedBaseline() {
				if !keptTargets[cmp.Candidate] {
					continue
				}
				if gen, ok := generatedByName[cmp.Baseline]; ok {
					if len(gen.Baseline.SharedTasks) > 0 {
						pruned := map[string]string{}
						for ref, task := range gen.Baseline.SharedTasks {
							if keptCases[ref] {
								pruned[ref] = task
							}
						}
						bCopy := *gen.Baseline
						if len(pruned) > 0 {
							bCopy.SharedTasks = pruned
						} else {
							bCopy.SharedTasks = nil
						}
						gen.Baseline = &bCopy
						cmp.SharedTasks = maps.Clone(bCopy.SharedTasks)
					}
					p.Targets = append(p.Targets, gen)
				}
				keptComparisons = append(keptComparisons, cmp)
				continue
			}
			if keptTargets[cmp.Baseline] && keptTargets[cmp.Candidate] {
				keptComparisons = append(keptComparisons, cmp)
			}
		}
		p.Comparisons = keptComparisons
	}
	if len(p.Fakes) > 0 {
		keptCases := make(map[string]bool, len(p.Cases))
		for _, c := range p.Cases {
			keptCases[c.Ref()] = true
		}
		var keptFakes []Fake
		for _, fk := range p.Fakes {
			if len(fk.Cases) == 0 {
				keptFakes = append(keptFakes, fk)
				continue
			}
			var matching []string
			for _, ref := range fk.Cases {
				if keptCases[ref] {
					matching = append(matching, ref)
				}
			}
			if len(matching) > 0 {
				fk.Cases = matching
				keptFakes = append(keptFakes, fk)
			}
		}
		p.Fakes = keptFakes
	}
	if p.SanitizeGitHistory != nil && !p.SanitizeGitHistory.All {
		keptCases := make(map[string]bool, len(p.Cases))
		for _, c := range p.Cases {
			keptCases[c.Ref()] = true
		}
		var matching []string
		for _, ref := range p.SanitizeGitHistory.Cases {
			if keptCases[ref] {
				matching = append(matching, ref)
			}
		}
		if len(matching) == 0 {
			p.SanitizeGitHistory = nil
		} else {
			p.SanitizeGitHistory = &GitHistoryPolicy{Cases: matching}
		}
	}
	return nil
}

func caseMatchesTag(c Case, wanted []string) bool {
	for _, tag := range c.Tags {
		if slices.Contains(wanted, tag) {
			return true
		}
	}
	return false
}

func (p *Plan) ValidateActors() error {
	for _, t := range p.Targets {
		defined := make(map[string]bool, len(t.Agents))
		for _, ag := range t.Agents {
			defined[ag.Name] = true
		}
		for _, c := range p.Cases {
			for _, ch := range c.Checks {
				actor := ch.Info().Actor
				if actor == "" || actor == events.Caller {
					continue
				}
				if !defined[actor] {
					return &Error{
						Code:  "plan_invalid",
						Field: "actor",
						Message: fmt.Sprintf("plan %s: case %s check %q names actor %q, which isn't defined under \"agents\" on target %q",
							p.Path, c.Ref(), ch.Info().Name, actor, t.Name),
					}
				}
			}
		}
	}
	return nil
}

func targetAgentMatches(a Agent, wanted []string) bool {
	if slices.Contains(wanted, a.Name) {
		return true
	}
	return a.FrontmatterName != "" && !strings.EqualFold(a.FrontmatterName, events.Caller) && slices.Contains(wanted, a.FrontmatterName)
}

func targetMatchesAgent(t Target, wanted []string) bool {
	for _, a := range t.Agents {
		if targetAgentMatches(a, wanted) {
			return true
		}
	}
	return false
}

func caseMatchesAgent(c Case, targets []Target, wanted []string) bool {
	for _, ch := range c.Checks {
		actor := ch.Info().Actor
		if actor == "" {
			continue
		}
		if slices.Contains(wanted, actor) {
			return true
		}
		for _, t := range targets {
			for _, a := range t.Agents {
				if a.Name == actor && targetAgentMatches(a, wanted) {
					return true
				}
			}
		}
	}
	if !c.IsSkillFree() {
		for _, pl := range c.PluginInfos {
			for _, pa := range pl.Agents {
				if slices.Contains(wanted, pa.Name) {
					return true
				}
				for _, t := range targets {
					for _, a := range t.Agents {
						if os.SameFile(pa.fileInfo, a.info) && targetAgentMatches(a, wanted) {
							return true
						}
					}
				}
			}
		}
	}
	return false
}

func targetMatchesSkill(t Target, wanted []string) bool {
	for _, s := range t.Skills {
		if slices.Contains(wanted, s.Name) || (s.FrontmatterName != "" && slices.Contains(wanted, s.FrontmatterName)) {
			return true
		}
	}
	return false
}

func caseMatchesSkill(c Case, targets []Target, wanted []string) bool {
	if c.SkillName != "" && slices.Contains(wanted, c.SkillName) {
		return true
	}
	if !c.IsSkillFree() {
		for _, pl := range c.PluginInfos {
			for _, ps := range pl.Skills {
				if slices.Contains(wanted, ps.Name) {
					return true
				}
				for _, t := range targets {
					for _, s := range t.Skills {
						if os.SameFile(ps.dirInfo, s.dirInfo) && (slices.Contains(wanted, s.Name) || (s.FrontmatterName != "" && slices.Contains(wanted, s.FrontmatterName))) {
							return true
						}
					}
				}
			}
		}
	}
	return false
}

type sourceReader struct {
	signIns         []os.FileInfo
	evalspanFolders []evalspanFolder
}

type evalspanFolder struct {
	path string
	info os.FileInfo
}

func evalspanFolders(getenv func(string) string) ([]evalspanFolder, error) {
	var candidates []string
	if dir := getenv(home.EnvVar); filepath.IsAbs(dir) {
		candidates = append(candidates, dir)
	}
	if dir := getenv("HOME"); filepath.IsAbs(dir) {
		candidates = append(candidates, dir+"/.evalspan")
	}
	var folders []evalspanFolder
	for _, dir := range candidates {
		info, err := os.Stat(dir)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("can't check EvalSpan's folder %s: %w", dir, err)
		}
		if info.IsDir() {
			folders = append(folders, evalspanFolder{path: dir, info: info})
		}
	}
	return folders, nil
}

func (r sourceReader) evalspanFolderHolding(realPath string) (string, error) {
	for dir := filepath.Dir(realPath); ; dir = filepath.Dir(dir) {
		info, err := os.Lstat(dir)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		if err == nil {
			for _, folder := range r.evalspanFolders {
				if os.SameFile(info, folder.info) {
					return folder.path, nil
				}
			}
		}
		if dir == "/" {
			return "", nil
		}
	}
}

func (r sourceReader) evalspanFolderOverlapping(in *Input) (string, error) {
	for _, folder := range r.evalspanFolders {
		for _, info := range in.previewed {
			if os.SameFile(info, folder.info) {
				return folder.path, nil
			}
		}
	}
	return r.evalspanFolderHolding(in.From)
}

func signInFiles(getenv func(string) string) ([]os.FileInfo, error) {
	home := getenv("HOME")
	var files []os.FileInfo
	for _, source := range []struct{ dir, file string }{
		{home, ".codex/auth.json"}, {getenv("CODEX_HOME"), "auth.json"},
		{home, ".pi/agent/auth.json"}, {getenv("PI_CODING_AGENT_DIR"), "auth.json"},
		{home, ".claude/.credentials.json"}, {getenv("CLAUDE_CONFIG_DIR"), ".credentials.json"},
		{home, ".claude.json"}, {home, "Library/Keychains/login.keychain-db"},
	} {
		if source.dir == "" {
			continue
		}
		info, err := os.Stat(source.dir + "/" + source.file)
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) || errors.Is(err, syscall.ELOOP) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("can't check sign-in file identity: %w", err)
		}
		files = append(files, info)
	}
	return files, nil
}

func Read(path string, getenv func(string) string) (*Plan, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	signIns, err := signInFiles(getenv)
	if err != nil {
		return nil, &Error{Code: "plan_unreadable", Message: err.Error()}
	}
	reader := sourceReader{signIns: signIns}
	data, planInfo, err := reader.readRegular(abs)
	if err != nil {
		return nil, &Error{Code: "plan_unreadable", Message: fmt.Sprintf("can't read the plan %s: %v", path, err)}
	}
	fail := func(format string, args ...any) (*Plan, error) {
		return nil, &Error{Code: "plan_invalid", Message: fmt.Sprintf("plan %s: ", path) + fmt.Sprintf(format, args...)}
	}
	notBuilt := func(field, where string) (*Plan, error) {
		return nil, &Error{Code: "plan_setting_not_built", Field: field,
			Message: fmt.Sprintf("plan %s: setting %q%s isn't built in this EvalSpan yet", path, field, where)}
	}
	var f file
	if err := strictjson.Decode(data, &f); err != nil {
		return fail("%v", err)
	}
	if f.Version == nil {
		return fail(`missing "version"`)
	}
	if *f.Version != planVersion {
		return fail("plan version %d isn't supported; use %d", *f.Version, planVersion)
	}
	if field := unbuilt(f); field != "" {
		return notBuilt(field, "")
	}
	if f.Suites == nil || len(*f.Suites) == 0 {
		return fail(`"suites" must name at least one suite`)
	}
	if f.Targets == nil || len(*f.Targets) == 0 {
		return fail(`"targets" must name at least one target`)
	}
	if f.Trials != nil && *f.Trials < 1 {
		return fail(`"trials" must be at least 1`)
	}
	p := &Plan{Path: abs, Source: data, Trials: f.Trials, PrivateFiles: []string{}}
	if f.Limits != nil {
		if field := unbuilt(*f.Limits); field != "" {
			return notBuilt(field, " in \"limits\"")
		}
		if f.Limits.AttemptSeconds != nil {
			if *f.Limits.AttemptSeconds < 1 || *f.Limits.AttemptSeconds > MaxTimeoutSeconds {
				return fail(`limits.attemptSeconds must be between 1 and %d`, MaxTimeoutSeconds)
			}
			secs := *f.Limits.AttemptSeconds
			p.AttemptSeconds = &secs
		}
	}
	dir := filepath.Dir(abs)
	if f.Policy != nil {
		if field := unbuilt(*f.Policy); field != "" {
			return notBuilt(field, " in \"policy\"")
		}
		if f.Policy.PrivateFiles != nil {
			for _, entry := range *f.Policy.PrivateFiles {
				private, err := readPrivate(dir, entry)
				if err != nil {
					return fail("policy.privateFiles: %v", err)
				}
				p.PrivateFiles = append(p.PrivateFiles, private)
			}
		}
	}

	protected := append([]os.FileInfo{planInfo}, signIns...)
	folded := map[string]string{}
	for _, alias := range slices.Sorted(maps.Keys(*f.Suites)) {
		entry := (*f.Suites)[alias]
		if !ValidName(alias) {
			return fail("suite alias %q must be letters, digits, hyphens and underscores", alias)
		}
		if other, ok := folded[strings.ToLower(alias)]; ok {
			return fail("suite aliases %q and %q differ only in case", other, alias)
		}
		folded[strings.ToLower(alias)] = alias
		if field := unbuilt(entry); field != "" {
			return notBuilt(field, fmt.Sprintf(" in suite %q", alias))
		}
		if entry.Format == nil {
			return fail(`suite %q needs a "format"`, alias)
		}
		switch *entry.Format {
		case "evalspan", "plugin-evals":
		default:
			return fail(`suite %q has unknown format %q; use "evalspan" or "plugin-evals"`, alias, *entry.Format)
		}
		if entry.File == nil || *entry.File == "" {
			return fail(`suite %q needs a "file"`, alias)
		}
		if filepath.IsAbs(*entry.File) {
			return fail("suite %q: file %q must be relative to the plan", alias, *entry.File)
		}
		suitePath := filepath.Join(dir, *entry.File)
		var cases []Case
		var suite Suite
		if *entry.Format == "evalspan" {
			if entry.SourceRoot != nil {
				return fail(`suite %q: "sourceRoot" is only allowed on plugin-evals suites`, alias)
			}
			if entry.SkillFreeCases != nil {
				return fail(`suite %q: "skillFreeCases" is only allowed on plugin-evals suites`, alias)
			}
			source, suiteInfo, err := reader.readRegular(suitePath)
			if err != nil {
				return nil, &Error{Code: "case_unreadable", Message: fmt.Sprintf("plan %s: can't read suite %q at %s: %v", path, alias, *entry.File, err)}
			}
			suiteDir := filepath.Dir(suitePath)
			cases, err = readSuite(alias, *entry.File, suiteDir, source)
			if err != nil {
				return nil, err
			}
			if entry.Cases != nil {
				cases, err = selectSuiteCases(alias, entry.Cases, cases, func(c Case) int64 { return c.ID }, func(id int64) string { return fmt.Sprintf("with id %d", id) })
				if err != nil {
					return fail("%v", err)
				}
			}
			protected = append(protected, suiteInfo)
			var extraDenied []string
			for _, c := range cases {
				for _, in := range c.AddDirInputs {
					if !slices.Contains(extraDenied, in.From) {
						extraDenied = append(extraDenied, in.From)
					}
				}
			}
			if len(extraDenied) > 0 {
				if p.suiteExtraDenied == nil {
					p.suiteExtraDenied = map[string][]string{}
				}
				p.suiteExtraDenied[suitePath] = append(p.suiteExtraDenied[suitePath], append([]string{suitePath}, extraDenied...)...)
			}
			suite = Suite{Alias: alias, Format: *entry.Format, File: *entry.File, Path: suitePath, Source: source}
		} else {
			var sources []SuiteSource
			var suiteProtected []os.FileInfo
			var extraDenied []string
			var err error
			cases, sources, suiteProtected, extraDenied, err = reader.readPluginEvalsSuite(alias, *entry.File, suitePath, dir, entry.SourceRoot, getenv)
			if err != nil {
				var pe *Error
				if errors.As(err, &pe) {
					pe.Message = fmt.Sprintf("plan %s: %s", path, pe.Message)
					return nil, pe
				}
				return nil, err
			}
			allCases := cases
			if entry.Cases != nil {
				cases, err = selectSuiteCases(alias, entry.Cases, cases, func(c Case) string { return c.Key }, func(name string) string { return fmt.Sprintf("named %q", name) })
				if err != nil {
					return fail("%v", err)
				}
			}
			skillFreeCases, err := applySkillFreeCases(alias, allCases, cases, entry.SkillFreeCases)
			if err != nil {
				return fail("%v", err)
			}
			protected = append(protected, suiteProtected...)
			if len(extraDenied) > 0 {
				if p.suiteExtraDenied == nil {
					p.suiteExtraDenied = map[string][]string{}
				}
				p.suiteExtraDenied[suitePath] = append(p.suiteExtraDenied[suitePath], extraDenied...)
			}
			sourceRoot := ""
			if entry.SourceRoot != nil {
				sourceRoot = *entry.SourceRoot
			}
			suite = Suite{Alias: alias, Format: *entry.Format, File: *entry.File, SourceRoot: sourceRoot, SkillFreeCases: skillFreeCases, Path: suitePath, SourceFiles: sources}
		}
		if err := place(cases, entry.Destinations); err != nil {
			return fail("suite %q: %v", alias, err)
		}
		p.Suites = append(p.Suites, suite)
		p.allSuitePaths = append(p.allSuitePaths, suitePath)
		p.Cases = append(p.Cases, cases...)
	}

	privateFiles, err := privateInfos(p.PrivateFiles)
	if err != nil {
		return fail("can't inspect policy.privateFiles: %v", err)
	}
	hasFakes := f.Policy != nil && f.Policy.Fakes != nil
	hasOverlays := slices.ContainsFunc(p.Cases, func(c Case) bool { return len(c.CommandOverlays) > 0 })
	if hasFakes || hasOverlays || slices.ContainsFunc(p.Cases, func(c Case) bool { return len(c.AddDirInputs) > 0 }) {
		reader.evalspanFolders, err = evalspanFolders(getenv)
		if err != nil {
			if hasFakes {
				return fail("can't inspect policy.fakes: %v", err)
			}
			if hasOverlays {
				return fail("can't inspect command overlay: %v", err)
			}
			return fail("can't inspect add_dirs: %v", err)
		}
	}
	var overlayProtected []os.FileInfo
	for i := range p.Cases {
		c := &p.Cases[i]
		for j, chk := range c.Checks {
			cmd, ok := chk.(check.Command)
			if !ok {
				continue
			}
			overlays := c.CommandOverlays[cmd.Name]
			if len(overlays) == 0 {
				continue
			}
			meta := make([]check.CommandOverlay, len(overlays))
			for k := range overlays {
				in := &overlays[k]
				folder, err := reader.evalspanFolderOverlapping(in)
				if err != nil {
					return fail("case %s: check %q overlay %q can't be checked: %v", c.Ref(), cmd.Name, in.Entry, err)
				}
				if folder != "" {
					return fail("case %s: check %q overlay %q overlaps EvalSpan's folder %s", c.Ref(), cmd.Name, in.Entry, folder)
				}
				for _, info := range in.previewed {
					if reader.isSignIn(info) {
						return fail("case %s: check %q overlay %q holds a sign-in file", c.Ref(), cmd.Name, in.Entry)
					}
				}
				if err := in.protect(protected); err != nil {
					return fail("case %s: check %q overlay: %v", c.Ref(), cmd.Name, err)
				}
				if err := in.fingerprint(); err != nil {
					return fail("case %s: check %q overlay %q: %v", c.Ref(), cmd.Name, in.Entry, err)
				}
				meta[k] = check.CommandOverlay{Entry: in.Entry, Path: in.From, Dir: in.Dir, SHA256: in.SHA256, OwnerExecutable: in.OwnerExecutable}
				if !slices.Contains(p.allOverlayPaths, in.From) {
					p.allOverlayPaths = append(p.allOverlayPaths, in.From)
				}
				for _, info := range in.previewed {
					overlayProtected = append(overlayProtected, info)
				}
			}
			cmd.Overlay = meta
			cmd.OverlaySHA256 = check.ComputeOverlayFingerprint(meta)
			c.Checks[j] = cmd
		}
	}
	protected = append(protected, overlayProtected...)
	if hasFakes {
		fakes, err := reader.resolveFakes(path, dir, *f.Policy.Fakes, p.Cases, protected, p.PrivateFiles, privateFiles)
		if err != nil {
			return nil, err
		}
		p.Fakes = fakes
	}
	if f.Policy != nil && f.Policy.SanitizeGitHistory != nil {
		sgh, err := resolveSanitizeGitHistory(f.Policy.SanitizeGitHistory, p.Cases)
		if err != nil {
			return fail("policy.sanitizeGitHistory: %v", err)
		}
		p.SanitizeGitHistory = sgh
	}
	privateFileErr := func(caseRef, kind, entry, private string) error {
		return &Error{Code: "case_needs_private_file", Field: "privateFiles",
			Message: fmt.Sprintf("plan %s: case %s needs %s %q, which holds or sits in %s, a file the plan marks private. A trial is never given a private file", path, caseRef, kind, entry, private)}
	}
	for i := range p.Cases {
		c := &p.Cases[i]
		if c.Setup != nil {
			if reader.isSignIn(c.Setup.info) {
				return fail("case %s: setup script is a sign-in file", c.Ref())
			}
			if err := c.Setup.protect(protected); err != nil {
				return fail("case %s: %v", c.Ref(), err)
			}
			if private := c.Setup.touches(p.PrivateFiles, privateFiles); private != "" {
				return nil, privateFileErr(c.Ref(), "setup script", c.Setup.Entry, private)
			}
			if err := c.Setup.fingerprint(); err != nil {
				return fail("case %s: setup script %q: %v", c.Ref(), c.Setup.Entry, err)
			}
		}
		for j := range c.Inputs {
			if err := c.Inputs[j].protect(protected); err != nil {
				return fail("case %s: %v", c.Ref(), err)
			}
			if private := c.Inputs[j].touches(p.PrivateFiles, privateFiles); private != "" {
				return nil, privateFileErr(c.Ref(), "input", c.Inputs[j].Entry, private)
			}
			if err := c.Inputs[j].fingerprint(); err != nil {
				return fail("case %s: input %q: %v", c.Ref(), c.Inputs[j].Entry, err)
			}
		}
		for j := range c.AddDirInputs {
			in := &c.AddDirInputs[j]
			folder, err := reader.evalspanFolderOverlapping(in)
			if err != nil {
				return fail("case %s: add_dirs %q can't be checked: %v", c.Ref(), in.Entry, err)
			}
			if folder != "" {
				return fail("case %s: add_dirs %q overlaps EvalSpan's folder %s, which a trial must never see", c.Ref(), in.Entry, folder)
			}
			if err := in.protect(protected); err != nil {
				return fail("case %s: %v", c.Ref(), err)
			}
			if private := in.touches(p.PrivateFiles, privateFiles); private != "" {
				return nil, privateFileErr(c.Ref(), "add_dirs folder", in.Entry, private)
			}
			if err := in.fingerprint(); err != nil {
				return fail("case %s: add_dirs %q: %v", c.Ref(), in.Entry, err)
			}
		}
	}

	var defaultSkills []Skill
	hasDefaultSkills := false
	var defaultAgents []Agent
	hasDefaultAgents := false
	if f.Defaults != nil {
		if f.Defaults.TurnLimit != nil {
			return fail(`"turnLimit" isn't allowed in "defaults"; set it on each target instead`)
		}
		if field := unbuilt(*f.Defaults); field != "" {
			return notBuilt(field, " in \"defaults\"")
		}
		for _, check := range []struct {
			name string
			val  *string
		}{
			{"adapter", f.Defaults.Adapter},
			{"model", f.Defaults.Model},
			{"effort", f.Defaults.Effort},
		} {
			if check.val != nil && strings.TrimSpace(*check.val) == "" {
				return fail(`defaults: %q can't be blank`, check.name)
			}
		}
		if f.Defaults.Skills != nil {
			var err error
			defaultSkills, err = resolveSkillsMap(path, dir, "defaults", f.Defaults.Skills, protected, p.PrivateFiles, privateFiles)
			if err != nil {
				return nil, err
			}
			hasDefaultSkills = true
		}
		if f.Defaults.Agents != nil {
			var err error
			defaultAgents, err = resolveAgentsMap(path, dir, "defaults", f.Defaults.Agents, protected, p.PrivateFiles, privateFiles)
			if err != nil {
				return nil, err
			}
			hasDefaultAgents = true
		}
	}
	foldedTargets := map[string]string{}
	for _, name := range slices.Sorted(maps.Keys(*f.Targets)) {
		entry := (*f.Targets)[name]
		if !ValidName(name) {
			return fail("target name %q must be letters, digits, hyphens and underscores", name)
		}
		if other, ok := foldedTargets[strings.ToLower(name)]; ok {
			return fail("target names %q and %q differ only in case", other, name)
		}
		foldedTargets[strings.ToLower(name)] = name
		if field := unbuilt(entry); field != "" {
			return notBuilt(field, fmt.Sprintf(" on target %q", name))
		}
		target, err := resolveTarget(name, entry, f.Defaults)
		if err != nil {
			return fail("%v", err)
		}
		if entry.Skills != nil {
			skills, err := resolveSkillsMap(path, dir, fmt.Sprintf("target %q", name), entry.Skills, protected, p.PrivateFiles, privateFiles)
			if err != nil {
				return nil, err
			}
			target.Skills = skills
			target.Sources["skills"] = SourceTarget
		} else if hasDefaultSkills {
			target.Skills = slices.Clone(defaultSkills)
			target.Sources["skills"] = SourceDefaults
		}
		if entry.Agents != nil {
			agents, err := resolveAgentsMap(path, dir, fmt.Sprintf("target %q", name), entry.Agents, protected, p.PrivateFiles, privateFiles)
			if err != nil {
				return nil, err
			}
			target.Agents = agents
			target.Sources["agents"] = SourceTarget
		} else if hasDefaultAgents {
			target.Agents = slices.Clone(defaultAgents)
			target.Sources["agents"] = SourceDefaults
		}
		p.Targets = append(p.Targets, target)
	}
	if f.Comparisons != nil {
		comparisons, generatedTargets, err := resolveComparisons(path, f.Comparisons, p.Targets, p.Cases)
		if err != nil {
			return nil, err
		}
		p.Comparisons = comparisons
		p.Targets = append(p.Targets, generatedTargets...)
	}
	recordSkillPath := func(skills []Skill) {
		for _, s := range skills {
			if s.RealPath != "" && !slices.Contains(p.allSkillPaths, s.RealPath) {
				p.allSkillPaths = append(p.allSkillPaths, s.RealPath)
			}
		}
	}
	recordAgentPath := func(agents []Agent) {
		for _, a := range agents {
			if a.RealPath != "" && !slices.Contains(p.allAgentPaths, a.RealPath) {
				p.allAgentPaths = append(p.allAgentPaths, a.RealPath)
			}
		}
	}
	recordSkillPath(defaultSkills)
	recordAgentPath(defaultAgents)
	for _, t := range p.Targets {
		recordSkillPath(t.Skills)
		recordAgentPath(t.Agents)
	}
	if len(p.allSkillPaths) == 0 && len(p.allAgentPaths) == 0 {
		return p, nil
	}
	inputs := indexInputs(p.Cases)
	if len(inputs) == 0 {
		return p, nil
	}
	if err := inputs.checkSkillInputs(p.allSkillPaths); err != nil {
		return fail("%v", err)
	}
	if err := inputs.checkAgentInputs(p.allAgentPaths); err != nil {
		return fail("%v", err)
	}
	return p, nil
}

func selectSuiteCases[K comparable](alias string, raw json.RawMessage, cases []Case, keyOf func(Case) K, missing func(K) string) ([]Case, error) {
	if string(raw) == "null" {
		return nil, fmt.Errorf(`suite %q: "cases" must be a list, not null`, alias)
	}
	var keys []K
	if err := strictjson.Decode(raw, &keys); err != nil {
		return nil, fmt.Errorf(`suite %q: "cases": %w`, alias, err)
	}
	if len(keys) == 0 {
		return nil, fmt.Errorf(`suite %q: "cases" lists no case`, alias)
	}
	byKey := make(map[K]Case, len(cases))
	for _, c := range cases {
		byKey[keyOf(c)] = c
	}
	selected := make([]Case, 0, len(keys))
	picked := make(map[K]bool, len(keys))
	for _, k := range keys {
		c, ok := byKey[k]
		if !ok {
			return nil, fmt.Errorf("suite %q has no case %s", alias, missing(k))
		}
		if picked[k] {
			return nil, fmt.Errorf(`suite %q lists case %v twice in "cases"`, alias, k)
		}
		picked[k] = true
		selected = append(selected, c)
	}
	return selected, nil
}

func applySkillFreeCases(alias string, allCases, selected []Case, raw *[]string) ([]string, error) {
	if raw == nil {
		return nil, nil
	}
	if len(*raw) == 0 {
		return nil, fmt.Errorf(`suite %q: "skillFreeCases" lists no case; omit it instead`, alias)
	}
	allSet := make(map[string]bool, len(allCases))
	for _, c := range allCases {
		allSet[c.Key] = true
	}
	selectedIdx := make(map[string]int, len(selected))
	for i, c := range selected {
		selectedIdx[c.Key] = i
	}
	seen := make(map[string]bool, len(*raw))
	for _, name := range *raw {
		if strings.TrimSpace(name) == "" {
			return nil, fmt.Errorf(`suite %q: "skillFreeCases" can't contain a blank case name`, alias)
		}
		if strings.ContainsRune(name, 0) {
			return nil, fmt.Errorf(`suite %q: "skillFreeCases" contains a NUL character`, alias)
		}
		if seen[name] {
			return nil, fmt.Errorf(`suite %q lists case %q twice in "skillFreeCases"`, alias, name)
		}
		seen[name] = true
		idx, ok := selectedIdx[name]
		if !ok {
			if allSet[name] {
				return nil, fmt.Errorf(`suite %q: "skillFreeCases" names unselected case %q`, alias, name)
			}
			return nil, fmt.Errorf(`suite %q: "skillFreeCases" names unknown case %q`, alias, name)
		}
		if len(selected[idx].Plugins) > 0 {
			return nil, fmt.Errorf(`suite %q: "skillFreeCases" can't include case %q because it declares "plugins"`, alias, name)
		}
		var sel PluginSelection
		if selected[idx].PluginSelection != nil {
			sel = *selected[idx].PluginSelection
		}
		sel.Status = PluginSelectionConfirmedSkillFree
		sel.Reason = ""
		selected[idx].PluginSelection = &sel
	}
	return slices.Clone(*raw), nil
}

func resolveTarget(name string, entry targetEntry, defaults *defaultsEntry) (Target, error) {
	pick := func(field string, targetVal, defaultVal *string) (string, Source, error) {
		if targetVal != nil {
			if strings.TrimSpace(*targetVal) == "" {
				return "", "", fmt.Errorf("target %q: %q can't be blank", name, field)
			}
			return *targetVal, SourceTarget, nil
		}
		if defaults != nil && defaultVal != nil {
			return *defaultVal, SourceDefaults, nil
		}
		return "", "", nil
	}
	var defaultAdapter, defaultModel, defaultEffort *string
	if defaults != nil {
		defaultAdapter, defaultModel, defaultEffort = defaults.Adapter, defaults.Model, defaults.Effort
	}
	adapterVal, adapterSrc, err := pick("adapter", entry.Adapter, defaultAdapter)
	if err != nil {
		return Target{}, err
	}
	if adapterVal == "" {
		return Target{}, fmt.Errorf(`target %q needs an "adapter"`, name)
	}
	modelVal, modelSrc, err := pick("model", entry.Model, defaultModel)
	if err != nil {
		return Target{}, err
	}
	if modelVal == "" {
		return Target{}, fmt.Errorf(`target %q needs a "model"`, name)
	}
	effortVal, effortSrc, err := pick("effort", entry.Effort, defaultEffort)
	if err != nil {
		return Target{}, err
	}
	sources := map[string]Source{"adapter": adapterSrc, "model": modelSrc}
	if effortSrc != "" {
		sources["effort"] = effortSrc
	}
	target := Target{Name: name, Adapter: adapterVal, Model: modelVal, Effort: effortVal, Sources: sources}
	if entry.TurnLimit != nil {
		if *entry.TurnLimit != "use-time-limit" {
			return Target{}, fmt.Errorf(`target %q: "turnLimit" must be "use-time-limit"`, name)
		}
		target.TurnLimit = *entry.TurnLimit
		sources["turnLimit"] = SourceTarget
	}
	return target, nil
}

func place(cases []Case, destinations *map[string]string) error {
	used := map[string]bool{}
	if destinations != nil {
		for _, from := range slices.Sorted(maps.Keys(*destinations)) {
			to := (*destinations)[from]
			if err := check.CheckRelative(to, false); err != nil {
				return fmt.Errorf("destination for %q: %w", from, err)
			}
		}
	}
	for i := range cases {
		for j, in := range cases[i].Inputs {
			if destinations != nil {
				if to, ok := (*destinations)[in.Entry]; ok {
					cases[i].Inputs[j].To = to
					used[in.Entry] = true
				}
			}
		}
		if err := checkInputs(cases[i]); err != nil {
			return err
		}
	}
	if destinations != nil {
		for _, from := range slices.Sorted(maps.Keys(*destinations)) {
			if !used[from] {
				return fmt.Errorf("destination for %q names no input of a selected case", from)
			}
		}
	}
	return nil
}

func (r sourceReader) isSignIn(info os.FileInfo) bool {
	return slices.ContainsFunc(r.signIns, func(auth os.FileInfo) bool { return os.SameFile(info, auth) })
}

func (r sourceReader) readRegular(path string) ([]byte, os.FileInfo, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0) //nolint:gosec // G304: the plan or suite the maintainer named.
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil, errors.New("no such file")
		}
		return nil, nil, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, errors.New("not a regular file")
	}
	if r.isSignIn(info) {
		return nil, nil, errors.New("refusing to read a sign-in file")
	}
	data, err := io.ReadAll(f)
	return data, info, err
}

func resolveSanitizeGitHistory(raw json.RawMessage, cases []Case) (*GitHistoryPolicy, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil, errors.New("must be a boolean or a list of case IDs, not null")
	}
	switch trimmed[0] {
	case 't', 'f':
		var all bool
		if err := strictjson.Decode(raw, &all); err != nil {
			return nil, err
		}
		if !all {
			return nil, nil
		}
		return &GitHistoryPolicy{All: true}, nil
	case '[':
		var refs []string
		if err := strictjson.Decode(raw, &refs); err != nil {
			return nil, err
		}
		if len(refs) == 0 {
			return nil, errors.New("lists no case; omit it or set false instead")
		}
		known := make(map[string]bool, len(cases))
		for _, c := range cases {
			known[c.Ref()] = true
		}
		seen := make(map[string]bool, len(refs))
		for _, ref := range refs {
			if !known[ref] {
				return nil, fmt.Errorf("names unknown case %q", ref)
			}
			if seen[ref] {
				return nil, fmt.Errorf("lists case %q more than once", ref)
			}
			seen[ref] = true
		}
		return &GitHistoryPolicy{Cases: slices.Clone(refs)}, nil
	default:
		return nil, errors.New("must be a boolean or a list of case IDs")
	}
}

func ValidName(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for _, r := range s {
		letter := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z'
		if !letter && (r < '0' || r > '9') && r != '-' && r != '_' {
			return false
		}
	}
	return true
}

func openPreviewed(label, rawPath, previewedPath string, previewed os.FileInfo) (*os.File, error) {
	realPath, err := home.RealPath(rawPath)
	if err != nil {
		return nil, fmt.Errorf("%s can't be resolved: %w", label, err)
	}
	if realPath != previewedPath {
		return nil, fmt.Errorf("%s now resolves to %s, not %s as previewed", label, realPath, previewedPath)
	}
	file, err := fileio.OpenRegularPath(realPath)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", label, err)
	}
	info, statErr := file.Stat()
	if statErr == nil && !unchanged(previewed, info) {
		statErr = fmt.Errorf("%s changed after preview", label)
	}
	if statErr != nil {
		return nil, errors.Join(statErr, file.Close())
	}
	return file, nil
}
