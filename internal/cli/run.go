package cli

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/ivanhxlabs/evalspan/internal/adapter"
	"github.com/ivanhxlabs/evalspan/internal/batch"
	"github.com/ivanhxlabs/evalspan/internal/builtin"
	"github.com/ivanhxlabs/evalspan/internal/check"
	"github.com/ivanhxlabs/evalspan/internal/compat"
	"github.com/ivanhxlabs/evalspan/internal/denied"
	"github.com/ivanhxlabs/evalspan/internal/harness"
	"github.com/ivanhxlabs/evalspan/internal/home"
	"github.com/ivanhxlabs/evalspan/internal/plan"
	"github.com/ivanhxlabs/evalspan/internal/shellarg"
	"github.com/ivanhxlabs/evalspan/internal/stats"
	"github.com/ivanhxlabs/evalspan/internal/trial"
	trialusage "github.com/ivanhxlabs/evalspan/internal/usage"
)

type previewData struct {
	Plan          string                `json:"plan"`
	Cases         []previewCase         `json:"cases"`
	Targets       []previewTarget       `json:"targets"`
	Pairings      []previewPairing      `json:"pairings"`
	Comparisons   []plan.Comparison     `json:"comparisons,omitempty"`
	Launches      previewLaunches       `json:"launches"`
	Denied        []string              `json:"denied"`
	Fakes         []previewFake         `json:"fakes"`
	FakesNote     string                `json:"fakesNote"`
	CommandChecks []previewCommandCheck `json:"commandChecks,omitempty"`
	Blockers      []previewBlocker      `json:"blockers,omitempty"`
}

const commandCheckWarning = "runs as you, outside any sandbox, on a scratch copy of the post-trial workspace after the harness exits. Changing argv or overlay requires a new run; regrade cannot apply those changes"

type previewCommandCheck struct {
	Case           string                 `json:"case"`
	Check          string                 `json:"check"`
	Argv           []string               `json:"argv"`
	TimeoutSeconds int                    `json:"timeoutSeconds"`
	Overlay        []check.CommandOverlay `json:"overlay,omitempty"`
	OverlaySHA256  string                 `json:"overlaySha256,omitempty"`
	Unchanged      []string               `json:"unchanged,omitempty"`
	Env            []string               `json:"env,omitempty"`
	Runs           string                 `json:"runs"`
}

const fakesScopeNote = "EvalSpan checks only the fakes this plan declares."

type previewFake struct {
	Operation string          `json:"operation"`
	Command   string          `json:"command"`
	Source    plan.FakeSource `json:"source"`
	Program   string          `json:"program,omitempty"`
	RealPath  string          `json:"realPath,omitempty"`
	SHA256    string          `json:"sha256,omitempty"`
	Path      string          `json:"path,omitempty"`
	Cases     []string        `json:"cases,omitempty"`
}

const maxPreviewPairings = 100_000

type previewBlocker struct {
	Case   string `json:"case,omitempty"`
	Target string `json:"target,omitempty"`
	Skill  string `json:"skill,omitempty"`
	Field  string `json:"field"`
	Reason string `json:"reason"`
}

type previewPlugin struct {
	Entry          string   `json:"entry"`
	Selection      string   `json:"selection,omitempty"`
	Name           string   `json:"name"`
	Path           string   `json:"path,omitempty"`
	Missing        bool     `json:"missing,omitempty"`
	IncludedSkills []string `json:"includedSkills"`
	LeftOutSkills  []string `json:"leftOutSkills"`
	IncludedAgents []string `json:"includedAgents"`
	LeftOutAgents  []string `json:"leftOutAgents"`
	Loaded         bool     `json:"loaded"`
}

type previewPairing struct {
	Target          string          `json:"target"`
	Case            string          `json:"case"`
	Trials          int             `json:"trials"`
	SharedTask      string          `json:"sharedTask,omitempty"`
	Model           string          `json:"model,omitempty"`
	PinnedModel     string          `json:"pinnedModel,omitempty"`
	PinnedModelNote string          `json:"pinnedModelNote,omitempty"`
	TurnLimitNote   string          `json:"turnLimitNote,omitempty"`
	ToolsGranted    string          `json:"toolsGranted,omitempty"`
	Plugins         []previewPlugin `json:"plugins,omitempty"`
}

type previewSkill struct {
	Name            string   `json:"name"`
	FrontmatterName string   `json:"frontmatterName,omitempty"`
	Path            string   `json:"path"`
	RealPath        string   `json:"realPath"`
	Use             string   `json:"use,omitempty"`
	Included        []string `json:"included"`
	LeftOut         []string `json:"leftOut"`
	SHA256          string   `json:"sha256"`
	PinnedSHA256    string   `json:"pinnedSha256,omitempty"`
	Blocked         bool     `json:"blocked,omitempty"`
}

type previewAgent struct {
	Name            string   `json:"name"`
	FrontmatterName string   `json:"frontmatterName,omitempty"`
	Definition      string   `json:"definition"`
	RealPath        string   `json:"realPath"`
	Allow           []string `json:"allow"`
	SHA256          string   `json:"sha256"`
	PinnedSHA256    string   `json:"pinnedSha256,omitempty"`
}

type previewCase struct {
	Case               string                `json:"case"`
	Name               string                `json:"name,omitempty"`
	Tags               []string              `json:"tags,omitempty"`
	SkillName          string                `json:"skillName,omitempty"`
	Prompt             string                `json:"prompt"`
	PinnedModel        string                `json:"pinnedModel,omitempty"`
	Trials             int                   `json:"trials"`
	TrialsSource       plan.Source           `json:"trialsSource"`
	MaxTurns           *int                  `json:"maxTurns,omitempty"`
	MaxTurnsSource     plan.Source           `json:"maxTurnsSource,omitempty"`
	TimeoutSeconds     *int                  `json:"timeoutSeconds,omitempty"`
	TimeoutSource      plan.Source           `json:"timeoutSource,omitempty"`
	Plugins            []string              `json:"plugins,omitempty"`
	PluginSelection    *plan.PluginSelection `json:"pluginSelection,omitempty"`
	AllowedTools       *[]string             `json:"allowedTools,omitempty"`
	DisallowedTools    []string              `json:"disallowedTools,omitempty"`
	AppendSystemPrompt string                `json:"appendSystemPrompt,omitempty"`
	AddDirs            []string              `json:"addDirs,omitempty"`
	EnvNames           []string              `json:"env,omitempty"`
	HistoryFile        string                `json:"historyFile,omitempty"`
	SanitizeGitHistory bool                  `json:"sanitizeGitHistory,omitempty"`
	Blockers           []plan.CaseBlocker    `json:"blockers,omitempty"`
	Inputs             []previewInput        `json:"inputs"`
	Setup              *previewSetup         `json:"setup"`
	Checks             []check.Check         `json:"checks"`
}

type previewInput struct {
	Entry           string `json:"entry"`
	Source          string `json:"source"`
	Destination     string `json:"destination"`
	SHA256          string `json:"sha256"`
	OwnerExecutable *bool  `json:"ownerExecutable,omitempty"`
}

const setupWarning = "runs as you, outside any sandbox, in the workspace before the harness starts"

type previewSetup struct {
	Script  string `json:"script"`
	Path    string `json:"path"`
	SHA256  string `json:"sha256"`
	Runs    string `json:"runs"`
	Seconds int    `json:"timeoutSeconds"`
}

type previewTarget struct {
	Name               string                 `json:"name"`
	Adapter            string                 `json:"adapter"`
	Model              string                 `json:"model"`
	Effort             string                 `json:"effort,omitempty"`
	TurnLimit          string                 `json:"turnLimit,omitempty"`
	Baseline           *plan.TargetBaseline   `json:"baseline,omitempty"`
	Skills             []previewSkill         `json:"skills,omitempty"`
	Agents             []previewAgent         `json:"agents,omitempty"`
	Sources            map[string]plan.Source `json:"sources"`
	Harness            *adapter.Version       `json:"harness"`
	Program            string                 `json:"program"`
	SignIn             *harness.SignIn        `json:"signIn,omitempty"`
	Warning            string                 `json:"warning,omitempty"`
	Denies             bool                   `json:"deniesReads"`
	AlsoDenied         []string               `json:"alsoDenied,omitempty"`
	deniedNote         string
	CompatibilityCheck compat.PreviewStatus `json:"compatibilityCheck"`
	ToolsGranted       string               `json:"toolsGranted"`
}

type previewLaunches struct {
	Trials int `json:"trials"`
	Judge  int `json:"judge"`
	Total  int `json:"total"`
}

type prepared struct {
	plan         *plan.Plan
	regs         map[string]adapter.Registration
	builtIn      map[string]batch.BuiltIn
	capabilities map[string][]string
	compatChecks map[string]*compat.Record
	denied       denied.Catalog
	preview      previewData
	folder       *home.Folder
	home         home.Home
}

func (p *prepared) close() {
	if p.folder != nil {
		_ = p.folder.Close()
	}
}

func trialContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
}

func prepare(c commandContext, usage string) (_ *prepared, failure *Error) {
	if len(c.args) != 1 || len(c.passthrough) != 0 {
		return nil, usageError("invalid_arguments", "usage: %s", usage)
	}
	path := c.args[0]
	p, err := plan.Read(path, c.env.Getenv)
	if err != nil {
		return nil, planError(err)
	}
	if err := p.Select(c.filters.cases, c.filters.targets, c.filters.skills, c.filters.agents, c.filters.tags); err != nil {
		return nil, planError(err)
	}
	if err := p.ValidateActors(); err != nil {
		return nil, planError(err)
	}
	if len(p.Cases) > maxPreviewPairings/len(p.Targets) {
		e := invalid("plan_invalid", "%d cases on %d targets exceed the limit of %d case-target pairings", len(p.Cases), len(p.Targets), maxPreviewPairings)
		e.NextAction = "Select fewer cases with --case or fewer targets with --target."
		return nil, e
	}
	for _, cs := range p.Cases {
		if err := trial.CheckDestinations(cs, c.env.Getenv); err != nil {
			if _, ok := errors.AsType[*trial.TempError](err); ok {
				return nil, internal("temporary_folder_unusable", "can't check where the inputs go: %v", err)
			}
			return nil, invalid("plan_invalid", "can't place the inputs: %v", err)
		}
	}
	h, folder, err := home.Open(c.env.Getenv)
	if err != nil {
		return nil, homeError(err)
	}
	prep := &prepared{
		plan:         p,
		regs:         map[string]adapter.Registration{},
		builtIn:      map[string]batch.BuiltIn{},
		capabilities: map[string][]string{},
		compatChecks: map[string]*compat.Record{},
		folder:       folder,
		home:         h,
	}
	defer func() {
		if failure != nil {
			prep.close()
		}
	}()
	regs, err := adapter.Load(folder)
	if err != nil {
		return nil, registryError(err)
	}
	checks, err := compat.Load(folder)
	if err != nil {
		return nil, compatError(err)
	}
	currentSystem := compat.CurrentSystem()
	compatStatus := func(name string, ad, hr adapter.Version) compat.PreviewStatus {
		saved, _ := compat.Find(checks, name)
		return compat.EvaluateStatus(name, saved, compat.Identity{Adapter: ad, Harness: hr, System: currentSystem})
	}
	preview := previewData{Plan: p.Path, Denied: []string{}, Fakes: []previewFake{}, FakesNote: fakesScopeNote}
	for _, fk := range p.Fakes {
		preview.Fakes = append(preview.Fakes, previewFake{
			Operation: fk.Operation,
			Command:   fk.Command,
			Source:    fk.Source(),
			Program:   fk.Program,
			RealPath:  fk.RealPath,
			SHA256:    fk.SHA256,
			Path:      fk.Path,
			Cases:     slices.Clone(fk.Cases),
		})
	}
	described := map[string]adapter.Description{}
	cat, cerr := c.resolveDenied(p)
	if cerr != nil {
		return nil, cerr
	}
	prep.denied = cat
	deniedPaths := cat.All
	for _, t := range p.Targets {
		if spec, ok := builtin.Lookup(t.Adapter); ok && spec.DeniesReads {
			preview.Denied = slices.Clone(deniedPaths)
			break
		}
	}
	for _, t := range p.Targets {
		target := previewTarget{Name: t.Name, Adapter: t.Adapter, Model: t.Model, Effort: t.Effort, TurnLimit: t.TurnLimit, Baseline: t.Baseline, Sources: maps.Clone(t.Sources)}
		for _, sk := range t.Skills {
			target.Skills = append(target.Skills, previewSkill{
				Name:            sk.Name,
				FrontmatterName: sk.FrontmatterName,
				Path:            sk.Path,
				RealPath:        sk.RealPath,
				Use:             sk.Use,
				Included:        slices.Clone(sk.Included),
				LeftOut:         slices.Clone(sk.LeftOut),
				SHA256:          sk.SHA256,
				PinnedSHA256:    sk.PinnedSHA256,
				Blocked:         sk.BlockedReason != "",
			})
			if sk.BlockedReason != "" {
				preview.Blockers = append(preview.Blockers, previewBlocker{
					Target: t.Name,
					Skill:  sk.Name,
					Field:  "files",
					Reason: sk.BlockedReason,
				})
			}
		}
		var agentGrants []string
		for _, ag := range t.Agents {
			agentGrants = append(agentGrants, fmt.Sprintf("%s: %s", ag.Name, orNone(ag.Allow)))
			target.Agents = append(target.Agents, previewAgent{
				Name:            ag.Name,
				FrontmatterName: ag.FrontmatterName,
				Definition:      ag.Definition,
				RealPath:        ag.RealPath,
				Allow:           slices.Clone(ag.Allow),
				SHA256:          ag.SHA256,
				PinnedSHA256:    ag.PinnedSHA256,
			})
		}
		if spec, ok := builtin.Lookup(t.Adapter); ok {
			if len(t.Agents) > 0 {
				preview.Blockers = append(preview.Blockers, previewBlocker{
					Target: t.Name,
					Field:  "agents",
					Reason: fmt.Sprintf("target %q defines agents, which built-in adapter %q doesn't stage yet", t.Name, t.Adapter),
				})
			}
			if e := checkBuiltInTarget(t, spec); e != nil {
				return nil, e
			}
			desc, ok := described[t.Adapter]
			if !ok {
				ctx, stop := trialContext()
				desc, err = harness.DescribeSubprocess(ctx, spec, c.env.Getenv)
				stop()
				if err != nil {
					var de *adapter.DescribeError
					if errors.As(err, &de) {
						return nil, describeError(err)
					}
					return nil, harnessError(t, spec, err)
				}
				described[t.Adapter] = desc
			}
			if e := checkShortName(t, *desc.ShortModelNames); e != nil {
				return nil, e
			}
			if e := checkRegisteredEffort(t, *desc.Settings); e != nil {
				return nil, e
			}
			installed, err := spec.Resolve(desc.Harness.Version, c.env.Getenv)
			if err != nil {
				return nil, harnessError(t, spec, err)
			}
			ctx, stop := trialContext()
			signIn, err := checkSignIn(ctx, installed, t.Model)
			stop()
			if err != nil {
				return nil, harnessError(t, spec, err)
			}
			var targetDenied []string
			if spec.DeniesReads {
				targetDenied = deniedPaths
			}
			prep.builtIn[t.Name] = prepareBuiltIn(installed, t, signIn, targetDenied)
			prep.capabilities[t.Name] = slices.Clone(*desc.Capabilities)
			if saved, ok := compat.Find(checks, t.Adapter); ok {
				prep.compatChecks[t.Name] = saved
			}
			target.Denies = spec.DeniesReads
			target.deniedNote = spec.DeniedNote
			if target.Denies && spec.AlsoDenied != nil {
				for _, d := range spec.AlsoDenied() {
					if !slices.Contains(deniedPaths, d) && !slices.Contains(target.AlsoDenied, d) {
						target.AlsoDenied = append(target.AlsoDenied, d)
					}
				}
			}
			hVersion := desc.Harness
			target.Harness = &hVersion
			target.Program = installed.Program
			target.ToolsGranted = summarizeTargetTools(spec, t, p.Cases)
			if len(agentGrants) > 0 {
				target.ToolsGranted = strings.TrimSpace(target.ToolsGranted + " (agent tools blocked; requested for " + strings.Join(agentGrants, "; ") + ")")
			}
			target.Warning = spec.Warning
			target.SignIn = &signIn
			target.CompatibilityCheck = compatStatus(t.Adapter, desc.Adapter, desc.Harness)
			preview.Targets = append(preview.Targets, target)
			continue
		}
		for _, cs := range p.Cases {
			if cs.Env != nil {
				e := invalid("case_field_not_built", "case %s sets \"env\", which only the built-in adapters support in this EvalSpan yet, and target %q uses adapter %q", cs.Ref(), t.Name, t.Adapter)
				e.Details = map[string]any{"name": "env", "case": cs.Ref(), "target": t.Name}
				return nil, e
			}
		}
		if adapter.IsBuiltIn(t.Adapter) {
			e := invalid("adapter_not_built", "target %q names built-in adapter %q, which isn't built in this EvalSpan yet", t.Name, t.Adapter)
			e.Details = map[string]any{"target": t.Name, "adapter": t.Adapter}
			return nil, e
		}
		reg, ok := adapter.Find(regs, t.Adapter)
		if !ok {
			e := invalid("adapter_not_registered", "target %q names adapter %q, which isn't registered", t.Name, t.Adapter)
			e.Details = map[string]any{"target": t.Name, "adapter": t.Adapter}
			e.NextAction = "A plan can name an adapter but never register one. Register it yourself with: evalspan adapter register " + shellarg.Quote(t.Adapter) + " PROGRAM [ARG...]"
			return nil, e
		}
		if len(agentGrants) > 0 {
			target.ToolsGranted = "unverified by EvalSpan; agent tools requested for " + strings.Join(agentGrants, "; ")
		}
		prep.regs[t.Name] = reg
		target.Program = strings.Join(append([]string{reg.Program}, quoteAll(reg.Args)...), " ")
		desc, ok := described[t.Adapter]
		if !ok {
			desc, err = adapter.Describe(reg, folder, c.env.Getenv, c.env.Stderr)
			if err != nil {
				if errors.Is(err, adapter.ErrNotRegistered) {
					return nil, notRegistered(t.Adapter)
				}
				var de *adapter.DescribeError
				if !errors.As(err, &de) {
					return nil, registryError(err)
				}
				return nil, describeError(err)
			}
			described[t.Adapter] = desc
		}
		if e := checkShortName(t, *desc.ShortModelNames); e != nil {
			return nil, e
		}
		if e := checkRegisteredEffort(t, *desc.Settings); e != nil {
			return nil, e
		}
		harness := desc.Harness
		target.Harness = &harness
		target.CompatibilityCheck = compatStatus(t.Adapter, desc.Adapter, desc.Harness)
		prep.capabilities[t.Name] = slices.Clone(*desc.Capabilities)
		if saved, ok := compat.Find(checks, t.Adapter); ok {
			prep.compatChecks[t.Name] = saved
		}
		preview.Targets = append(preview.Targets, target)
	}
	var commonAlso []string
	firstDenying := true
	sameAlso := true
	for _, target := range preview.Targets {
		if !target.Denies {
			continue
		}
		if firstDenying {
			commonAlso = target.AlsoDenied
			firstDenying = false
		} else if !slices.Equal(commonAlso, target.AlsoDenied) {
			sameAlso = false
			break
		}
	}
	if !firstDenying && sameAlso && len(commonAlso) > 0 {
		preview.Denied = append(preview.Denied, commonAlso...)
		for i := range preview.Targets {
			if preview.Targets[i].Denies {
				preview.Targets[i].AlsoDenied = nil
			}
		}
	}
	for _, cs := range p.Cases {
		timeoutSecs := p.TimeoutFor(cs)
		previewed := previewCase{
			Case:               cs.Ref(),
			Name:               cs.Name,
			Tags:               slices.Clone(cs.Tags),
			SkillName:          cs.SkillName,
			Prompt:             cs.Prompt,
			PinnedModel:        cs.PinnedModel,
			Trials:             p.TrialsFor(cs),
			TrialsSource:       p.TrialsSource(cs),
			MaxTurns:           cs.MaxTurns,
			TimeoutSeconds:     &timeoutSecs,
			TimeoutSource:      p.TimeoutSource(cs),
			Plugins:            slices.Clone(cs.Plugins),
			PluginSelection:    cs.PluginSelection,
			DisallowedTools:    slices.Clone(cs.DisallowedTools),
			AppendSystemPrompt: cs.AppendSystemPrompt,
			AddDirs:            slices.Clone(cs.AddDirs),
			EnvNames:           slices.Clone(cs.EnvNames),
			HistoryFile:        cs.HistoryFile,
			SanitizeGitHistory: p.SanitizesGitHistory(cs.Ref()),
			Blockers:           slices.Clone(cs.Blockers),
			Inputs:             []previewInput{},
			Checks:             cs.Checks,
		}
		if cs.MaxTurns != nil {
			previewed.MaxTurnsSource = p.MaxTurnsSource(cs)
		}
		if cs.AllowedTools != nil {
			cloned := slices.Clone(*cs.AllowedTools)
			previewed.AllowedTools = &cloned
		}
		for _, b := range cs.Blockers {
			preview.Blockers = append(preview.Blockers, previewBlocker{Case: cs.Ref(), Field: b.Field, Reason: b.Reason})
		}
		for _, in := range cs.Inputs {
			previewed.Inputs = append(previewed.Inputs, previewInput{Entry: in.Entry, Source: in.From, Destination: in.To, SHA256: in.SHA256, OwnerExecutable: in.OwnerExecutable})
		}
		if cs.Setup != nil {
			previewed.Setup = &previewSetup{Script: cs.Setup.Entry, Path: cs.Setup.Path, SHA256: cs.Setup.SHA256, Runs: setupWarning, Seconds: int(plan.SetupLimit.Seconds())}
		}
		for _, chk := range cs.Checks {
			if cmd, ok := chk.(check.Command); ok {
				preview.CommandChecks = append(preview.CommandChecks, previewCommandCheck{
					Case:           cs.Ref(),
					Check:          cmd.Name,
					Argv:           slices.Clone(cmd.Argv),
					TimeoutSeconds: cmd.TimeoutSeconds,
					Overlay:        slices.Clone(cmd.Overlay),
					OverlaySHA256:  cmd.OverlaySHA256,
					Unchanged:      slices.Clone(cmd.Unchanged),
					Env:            slices.Clone(cmd.EnvNames),
					Runs:           commandCheckWarning,
				})
			}
		}
		preview.Cases = append(preview.Cases, previewed)
		if previewed.Trials > (math.MaxInt-preview.Launches.Trials)/len(p.Targets) {
			return nil, invalid("plan_invalid", "the total number of trial launches exceeds %d", math.MaxInt)
		}
		preview.Launches.Trials += previewed.Trials * len(p.Targets)
	}
	preview.Pairings = make([]previewPairing, 0, len(p.Cases)*len(p.Targets))
	for _, t := range p.Targets {
		spec, builtIn := builtin.Lookup(t.Adapter)
		for i, cs := range preview.Cases {
			rawCase := p.Cases[i]
			before := len(preview.Blockers)
			pair := previewPairing{
				Target: t.Name,
				Case:   cs.Case,
				Trials: cs.Trials,
			}
			if t.Baseline != nil {
				if shared, ok := t.Baseline.SharedTasks[cs.Case]; ok {
					pair.SharedTask = shared
				}
			}
			if cs.PinnedModel != "" {
				pair.Model = t.Model
				pair.PinnedModel = cs.PinnedModel
				if cs.PinnedModel != t.Model {
					pair.PinnedModelNote = batch.PinnedModelDifferentNote
				}
			}
			if builtIn {
				g := spec.DescribeTools(previewToolRequest(t, rawCase))
				if g != "" {
					pair.ToolsGranted = g
				} else if rawCase.AllowedTools != nil || len(rawCase.DisallowedTools) > 0 {
					pair.ToolsGranted = "none"
				}
			}
			for _, pl := range rawCase.PluginInfos {
				incSkills, leftSkills, incAgents, leftAgents := pl.MatchTarget(t.Skills, t.Agents)
				pair.Plugins = append(pair.Plugins, previewPlugin{
					Entry:          pl.Entry,
					Selection:      pl.Selection,
					Name:           pl.Name,
					Path:           pl.Path,
					Missing:        pl.Missing,
					IncludedSkills: incSkills,
					LeftOutSkills:  leftSkills,
					IncludedAgents: incAgents,
					LeftOutAgents:  leftAgents,
					Loaded:         false,
				})
				if len(incSkills) == 0 && len(incAgents) == 0 && t.Baseline == nil && !rawCase.ConfirmedSkillFree() {
					reason := fmt.Sprintf("target %q lists no skill or agent from %s plugin %q (%s); EvalSpan never loads plugins directly", t.Name, pl.Selection, pl.Name, pl.Entry)
					if pl.Missing {
						reason = fmt.Sprintf("plugin %q wasn't found and target %q lists no skill or agent from it; EvalSpan never loads plugins directly", pl.Entry, t.Name)
					}
					preview.Blockers = append(preview.Blockers, previewBlocker{
						Case:   cs.Case,
						Target: t.Name,
						Field:  "plugins",
						Reason: reason,
					})
				}
			}
			if rawCase.PluginSelection != nil && rawCase.PluginSelection.Status == plan.PluginSelectionUnresolved && t.Baseline == nil {
				reason := fmt.Sprintf("target %q has an unresolved plugin subject for %s (%s); declare plugins, set sourceRoot, or confirm it with skillFreeCases or plugins: []", t.Name, cs.Case, rawCase.PluginSelection.Reason)
				preview.Blockers = append(preview.Blockers, previewBlocker{
					Case:   cs.Case,
					Target: t.Name,
					Field:  "plugins",
					Reason: reason,
				})
			}
			if cs.MaxTurns != nil {
				switch t.TurnLimit {
				case "":
					if !builtIn || !spec.EnforcesTurnLimit {
						reason := fmt.Sprintf(`case field "max_turns" (%d) isn't enforced by %s; set "turnLimit": "use-time-limit" on target %q to accept the time limit instead`, *cs.MaxTurns, spec.Label, t.Name)
						if !builtIn {
							reason = fmt.Sprintf(`case field "max_turns" isn't sent to external adapter %q in contract 1; set "turnLimit": "use-time-limit" on the target to accept the time limit instead`, t.Adapter)
						}
						preview.Blockers = append(preview.Blockers, previewBlocker{
							Case:   cs.Case,
							Target: t.Name,
							Field:  "max_turns",
							Reason: reason,
						})
					}
				case "use-time-limit":
					pair.TurnLimitNote = batch.TurnLimitNoteFor(*cs.MaxTurns, t.Adapter, p.TimeoutFor(rawCase))
				}
			}
			if cs.AllowedTools != nil && !builtIn {
				preview.Blockers = append(preview.Blockers, previewBlocker{
					Case: cs.Case, Target: t.Name, Field: "allowed_tools",
					Reason: fmt.Sprintf("target %q can't apply allowed_tools for %s yet", t.Name, cs.Case),
				})
			}
			if len(cs.DisallowedTools) > 0 && !builtIn {
				preview.Blockers = append(preview.Blockers, previewBlocker{
					Case: cs.Case, Target: t.Name, Field: "disallowed_tools",
					Reason: fmt.Sprintf(`case field "disallowed_tools" isn't sent to external adapter %q in contract 1`, t.Adapter),
				})
			}
			if cs.AppendSystemPrompt != "" && !builtIn {
				preview.Blockers = append(preview.Blockers, previewBlocker{
					Case: cs.Case, Target: t.Name, Field: "append_system_prompt",
					Reason: fmt.Sprintf(`case field "append_system_prompt" isn't sent to external adapter %q in contract 1`, t.Adapter),
				})
			}
			if len(cs.AddDirs) > 0 && !builtIn {
				preview.Blockers = append(preview.Blockers, previewBlocker{
					Case: cs.Case, Target: t.Name, Field: "add_dirs",
					Reason: fmt.Sprintf(`case field "add_dirs" isn't sent to external adapter %q in contract 1`, t.Adapter),
				})
			}
			if caseFakes := p.FakesFor(cs.Case); len(caseFakes) > 0 {
				if !builtIn || spec.LaunchCheck == nil {
					reason := fmt.Sprintf("target %q uses adapter %q, which doesn't verify declared fakes in a launch check yet", t.Name, t.Adapter)
					preview.Blockers = append(preview.Blockers, previewBlocker{
						Case:   cs.Case,
						Target: t.Name,
						Field:  "fakes",
						Reason: reason,
					})
				}
			}
			if len(cs.Blockers) != 0 || len(preview.Blockers) != before {
				preview.Launches.Trials -= pair.Trials
				pair.Trials = 0
			}
			preview.Pairings = append(preview.Pairings, pair)
		}
	}
	preview.Comparisons = slices.Clone(p.Comparisons)
	preview.Launches.Total = preview.Launches.Trials
	prep.preview = preview
	return prep, nil
}

const useTimeLimitDescription = "use-time-limit (wall time only; turn limits are not enforced)"

func caseToolRequest(cs plan.Case, skills []trial.StagedSkill) harness.Request {
	var tools []string
	if cs.AllowedTools != nil {
		tools = slices.Clone(*cs.AllowedTools)
	}
	return harness.Request{
		Tools:           tools,
		ToolsRestricted: cs.AllowedTools != nil,
		DisallowedTools: slices.Clone(cs.DisallowedTools),
		Skills:          skills,
	}
}

func previewToolRequest(t plan.Target, cs plan.Case) harness.Request {
	skills := make([]trial.StagedSkill, 0, len(t.Skills))
	for _, sk := range t.Skills {
		skills = append(skills, trial.StagedSkill{Name: sk.Name, FrontmatterName: sk.FrontmatterName})
	}
	return caseToolRequest(cs, skills)
}

func summarizeTargetTools(spec harness.Spec, t plan.Target, cases []plan.Case) string {
	var order []string
	byGrant := map[string][]string{}
	for _, cs := range cases {
		g := spec.DescribeTools(previewToolRequest(t, cs))
		if _, seen := byGrant[g]; !seen {
			order = append(order, g)
		}
		byGrant[g] = append(byGrant[g], cs.Ref())
	}
	if len(order) == 0 {
		return ""
	}
	if len(order) == 1 {
		return order[0]
	}
	parts := make([]string, 0, len(order))
	for _, g := range order {
		if g == "" {
			continue
		}
		parts = append(parts, g+" for "+strings.Join(byGrant[g], ", "))
	}
	return strings.Join(parts, "; ")
}

func checkBuiltInTarget(t plan.Target, spec harness.Spec) *Error {
	if t.TurnLimit != "" && spec.EnforcesTurnLimit {
		return invalid("plan_invalid", `target %q: "turnLimit" isn't allowed on %s because it enforces turn limits directly`, t.Name, spec.Label)
	}
	if e := checkShortName(t, spec.ShortModelNames); e != nil {
		return e
	}
	if spec.ValidateModel != nil {
		if err := spec.ValidateModel(t.Model); err != nil {
			return invalid("plan_invalid", "target %q: %v", t.Name, err)
		}
	}
	if t.Effort != "" && !slices.Contains(spec.Efforts, t.Effort) {
		return invalidEffort(t, fmt.Sprintf("; %s accepts %s", spec.Label, strings.Join(spec.Efforts, ", ")))
	}
	return nil
}

func checkShortName(t plan.Target, shortNames []string) *Error {
	if !slices.Contains(shortNames, t.Model) {
		return nil
	}
	e := invalid("plan_model_short_name", "target %q uses model %q, a short name that adapter %q lists; write the full model name", t.Name, t.Model, t.Adapter)
	e.Details = map[string]any{"target": t.Name, "model": t.Model}
	return e
}

func checkRegisteredEffort(t plan.Target, settings []adapter.Setting) *Error {
	if t.Effort == "" {
		return nil
	}
	for _, s := range settings {
		if s.Name != "effort" {
			continue
		}
		if s.Values == nil {
			return nil
		}
		if len(*s.Values) == 0 {
			return invalidEffort(t, fmt.Sprintf(", which adapter %q doesn't accept", t.Adapter))
		}
		if !slices.Contains(*s.Values, t.Effort) {
			return invalidEffort(t, fmt.Sprintf("; adapter %q accepts %s", t.Adapter, strings.Join(*s.Values, ", ")))
		}
		return nil
	}
	return invalidEffort(t, fmt.Sprintf(", which adapter %q doesn't accept", t.Adapter))
}

func invalidEffort(t plan.Target, reason string) *Error {
	e := invalid("plan_invalid", "target %q sets effort %q%s", t.Name, t.Effort, reason)
	e.Details = map[string]any{"target": t.Name, "effort": t.Effort}
	return e
}

func harnessError(t plan.Target, spec harness.Spec, err error) *Error {
	var p *harness.Problem
	if !errors.As(err, &p) {
		return internal("harness_unavailable", "target %q: %v", t.Name, err)
	}
	e := invalid(p.Code, "target %q: %v", t.Name, err)
	e.Details = map[string]any{"target": t.Name, "adapter": t.Adapter}
	if p.Code == "harness_signed_out" {
		e.Exit = exitRefused
		e.NextAction = "Sign in to " + spec.Label + " yourself with " + spec.SignIn() + ", then preview again. EvalSpan never signs in for you."
	}
	return e
}

func blockerLabel(b previewBlocker, escape func(string) string) string {
	switch {
	case b.Case != "" && b.Target != "":
		return "case " + escape(b.Case) + " on target " + escape(b.Target)
	case b.Case != "":
		return "case " + escape(b.Case)
	case b.Target != "" && b.Skill != "":
		return fmt.Sprintf("skill %q on target %s", escape(b.Skill), escape(b.Target))
	case b.Skill != "":
		return fmt.Sprintf("skill %q", escape(b.Skill))
	default:
		return "target " + escape(b.Target)
	}
}

func blockedError(blockers []previewBlocker) *Error {
	code := "launch_blocked"
	parts := make([]string, 0, len(blockers))
	for _, b := range blockers {
		if b.Case != "" {
			code = "case_blocked"
		}
		label := blockerLabel(b, func(s string) string { return s })
		parts = append(parts, fmt.Sprintf("%s is blocked by %q (%s)", label, b.Field, b.Reason))
	}
	return &Error{
		Exit:    exitRefused,
		Code:    code,
		Message: "launch blocked: " + strings.Join(parts, "; "),
		Details: map[string]any{"blockers": blockers},
	}
}

func planError(err error) *Error {
	var pe *plan.Error
	if !errors.As(err, &pe) {
		return internal("internal_error", "%v", err)
	}
	e := invalid(pe.Code, "%s", pe.Message)
	if pe.Field != "" {
		e.Details = map[string]any{"name": pe.Field}
	}
	return e
}

func previewCommand(c commandContext) int {
	pr, e := prepare(c, "evalspan preview PLAN [--case SUITE:ID]... [--target NAME]... [--skill NAME]... [--agent NAME]... [--tag TAG]...")
	if e != nil {
		return c.fail(e)
	}
	defer pr.close()
	var text string
	if !c.out.json {
		text = formatPreview(pr.preview)
	}
	return c.out.success(c.action, pr.preview, text)
}

func runCommand(c commandContext) int {
	pr, e := prepare(c, "evalspan run PLAN [--case SUITE:ID]... [--target NAME]... [--skill NAME]... [--agent NAME]... [--tag TAG]...")
	if e != nil {
		return c.fail(e)
	}
	defer pr.close()
	type pairing struct{ target, ref string }
	blocked := make(map[pairing][]string)
	for _, b := range pr.preview.Blockers {
		switch b.Field {
		case "fakes", "allowed_tools", "disallowed_tools", "append_system_prompt", "add_dirs":
		default:
			return c.fail(blockedError(pr.preview.Blockers))
		}
		if b.Target == "" || pr.preview.Launches.Total == 0 {
			return c.fail(blockedError(pr.preview.Blockers))
		}
		key := pairing{b.Target, b.Case}
		if !slices.Contains(blocked[key], b.Reason) {
			blocked[key] = append(blocked[key], b.Reason)
		}
	}
	text := formatPreview(pr.preview)
	question := fmt.Sprintf("Launch %d trials now?", pr.preview.Launches.Total)
	if e := confirm(c.env.LookupEnv, text, question); e != nil {
		return c.fail(e)
	}
	folder := pr.folder
	if folder == nil {
		var err error
		if folder, err = pr.home.Create(); err != nil {
			return c.fail(homeError(err))
		}
		pr.folder = folder
	}
	owner, err := batch.Begin(folder, pr.plan, pr.denied, c.env.Getenv)
	if err != nil {
		return c.fail(batchError(err))
	}
	defer owner.Close()
	if _, err := fmt.Fprintf(c.env.Stderr, "Batch %s\n", owner.ID); err != nil {
		return c.fail(internal("batch_id_unwritable", "can't write the batch ID to stderr: %v", err))
	}

	ctx, stop := trialContext()
	defer stop()
	plannedBySuite := make(map[string]int, len(pr.plan.Suites))
	var overlays []string
	for _, cs := range pr.plan.Cases {
		plannedBySuite[cs.Suite] += pr.plan.TrialsFor(cs)
		for _, inputs := range cs.CommandOverlays {
			for _, in := range inputs {
				if !slices.Contains(overlays, in.From) {
					overlays = append(overlays, in.From)
				}
			}
		}
	}
	suitePlans := make([]batch.SuitePlan, 0, len(pr.plan.Suites))
	for _, s := range pr.plan.Suites {
		suitePlans = append(suitePlans, batch.SuitePlan{Suite: s.Alias, PlannedTrials: plannedBySuite[s.Alias]})
	}
	var evals []batch.Evaluation
	evalPlanned := make([][]batch.SuitePlan, 0, len(pr.plan.Targets))
	for _, t := range pr.plan.Targets {
		ev := batch.Evaluation{Target: t.Name, Adapter: t.Adapter, Model: t.Model, TurnLimit: t.TurnLimit, Baseline: t.Baseline, Trials: []batch.Trial{}}
		for _, cs := range pr.plan.Cases {
			n := pr.plan.TrialsFor(cs)
			for i := range n {
				launch := batch.Launch{
					Target:             t,
					Registration:       pr.regs[t.Name],
					BuiltIn:            pr.builtIn[t.Name],
					Capabilities:       pr.capabilities[t.Name],
					Compat:             pr.compatChecks[t.Name],
					Case:               cs,
					Denied:             pr.denied,
					OverlayPaths:       overlays,
					PlanAttemptSeconds: pr.plan.AttemptSeconds,
					Fakes:              pr.plan.FakesFor(cs.Ref()),
					SanitizeGitHistory: pr.plan.SanitizesGitHistory(cs.Ref()),
					BlockedReason:      strings.Join(blocked[pairing{t.Name, cs.Ref()}], "; "),
					Trial:              i + 1,
				}
				trial, err := owner.Run(ctx, launch)
				if err != nil {
					return c.fail(batchError(err))
				}
				ev.Trials = append(ev.Trials, trial)
			}
		}
		evals = append(evals, ev)
		evalPlanned = append(evalPlanned, suitePlans)
	}
	result, err := owner.Finish(evals, evalPlanned)
	if err != nil {
		return c.fail(batchError(err))
	}
	warnings := result.SignInWarnings()
	for _, w := range warnings {
		c.out.diagnosticf("evalspan: %s\n", terminalText(w))
	}
	if code := c.out.successWith(c.action, result, nil, warnings, formatResultWithTrials(result, result.Evaluations, false)); code != exitOK {
		return code
	}
	return result.ExitCode
}

func prepareBuiltIn(h *harness.Harness, t plan.Target, confirmed harness.SignIn, deniedPaths []string) batch.BuiltIn {
	return func(ctx context.Context, cs plan.Case, folders *trial.Folders, skills []trial.StagedSkill, addDirs []trial.StagedDir, fakes []trial.StagedFake) (*batch.PreparedBuiltIn, error) {
		req := caseToolRequest(cs, skills)
		req.Prompt = t.PromptFor(cs.Ref(), cs.Prompt)
		req.AppendSystemPrompt = cs.AppendSystemPrompt
		req.Model = t.Model
		req.Effort = t.Effort
		req.Env = cs.Env
		req.Folders = folders
		req.Denied = deniedPaths
		req.AddDirs = addDirs
		req.Fakes = fakes
		if h.EnforcesTurnLimit {
			req.MaxTurns = cs.MaxTurns
		}
		session, err := h.Prepare(ctx, req)
		if err != nil {
			if p, ok := errors.AsType[*harness.Problem](err); ok {
				if p.Code == harness.LiveGroupErrorCode {
					return nil, fmt.Errorf("%w: %w", batch.ErrProcessGroupLive, err)
				}
				return nil, err
			}
			return nil, fmt.Errorf("the trial home couldn't be prepared: %w", err)
		}
		if session.SignIn != confirmed {
			changed := errors.New(h.Label + "'s sign-in method, billing type or provider changed after confirmation. Preview again before launching")
			return nil, errors.Join(changed, session.Close())
		}
		if err := session.LaunchCheck(ctx); err != nil {
			blocked := err
			if p, ok := errors.AsType[*harness.Problem](err); ok {
				if p.Code == harness.LiveGroupErrorCode {
					blocked = fmt.Errorf("%w: %w", batch.ErrProcessGroupLive, err)
				}
			} else {
				blocked = fmt.Errorf("the launch check couldn't run, so %s wasn't started: %w", h.Label, err)
			}
			return nil, errors.Join(blocked, session.Close())
		}
		var extrasDir string
		var extrasRoot *os.Root
		if h.ReadExtras != nil {
			extrasDir, extrasRoot, err = folders.MakeExtras()
			if err != nil {
				return nil, errors.Join(fmt.Errorf("the trial home couldn't be prepared: create extras directory: %w", err), session.Close())
			}
		}
		closeFn := session.Close
		if extrasRoot != nil {
			closeFn = func() error {
				return errors.Join(extrasRoot.Close(), session.Close())
			}
		}
		return &batch.PreparedBuiltIn{
			Spec:           h.Spec,
			RealHome:       session.RealHome(),
			PrivateTemp:    session.PrivateTemp(),
			TmpDir:         session.TmpDir(),
			Denied:         slices.Clone(deniedPaths),
			Fakes:          slices.Clone(fakes),
			ObservedSkills: session.ObservedSkills(),
			ExtrasDir:      extrasDir,
			ExtrasRoot:     extrasRoot,
			Close:          closeFn,
		}, nil
	}
}

func checkSignIn(ctx context.Context, h *harness.Harness, model string) (harness.SignIn, error) {
	folders, err := trial.Build(plan.Case{}, h.Getenv)
	if err != nil {
		return harness.SignIn{}, err
	}
	signIn, err := h.CheckSignIn(ctx, folders, model)
	return signIn, errors.Join(err, folders.Remove())
}

func batchError(err error) *Error {
	if errors.Is(err, batch.ErrProcessGroupLive) {
		return &Error{Exit: 3, Code: "batch_paused", Message: fmt.Sprintf("batch paused: %v", err)}
	}
	if errors.Is(err, context.Canceled) {
		return internal("batch_interrupted", "batch interrupted: %v", err)
	}
	var unsafe *home.UnsafeError
	if errors.As(err, &unsafe) {
		return unsafeHome(unsafe)
	}
	return internal("batch_unwritable", "the batch couldn't be saved: %v", err)
}

func formatPreview(p previewData) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Plan %s\n\n", terminalText(p.Plan))
	for _, t := range p.Targets {
		if t.Baseline != nil {
			if t.Baseline.RemoveAllSkills {
				fmt.Fprintf(&b, "Target %s (baseline for %s, removing all skills): adapter %s, model %s\n", terminalText(t.Name), terminalText(t.Baseline.Candidate), terminalText(t.Adapter), terminalText(t.Model))
			} else {
				fmt.Fprintf(&b, "Target %s (baseline for %s, removing skill %s): adapter %s, model %s\n", terminalText(t.Name), terminalText(t.Baseline.Candidate), terminalText(t.Baseline.RemoveSkill), terminalText(t.Adapter), terminalText(t.Model))
			}
		} else {
			fmt.Fprintf(&b, "Target %s: adapter %s, model %s\n", terminalText(t.Name), terminalText(t.Adapter), terminalText(t.Model))
		}
		if t.TurnLimit != "" {
			fmt.Fprintf(&b, "  turnLimit: %s\n", useTimeLimitDescription)
		}
		if t.Effort != "" {
			fmt.Fprintf(&b, "  effort: %s\n", terminalText(t.Effort))
		}
		if len(t.Sources) > 0 {
			var parts []string
			for _, field := range []string{"adapter", "model", "effort", "turnLimit", "skills", "agents"} {
				if src, ok := t.Sources[field]; ok {
					parts = append(parts, fmt.Sprintf("%s (%s)", field, src))
				}
			}
			if len(parts) > 0 {
				fmt.Fprintf(&b, "  sources: %s\n", strings.Join(parts, ", "))
			}
		}
		for _, sk := range t.Skills {
			meta := sk.Path
			if sk.Use != "" {
				meta += ", use " + sk.Use
			}
			fmt.Fprintf(&b, "  skill %s (%s)\n", terminalText(sk.Name), terminalText(meta))
			if sk.PinnedSHA256 != "" {
				fmt.Fprintf(&b, "    sha256: %s (matches pin)\n", sk.SHA256)
			} else {
				fmt.Fprintf(&b, "    sha256: %s\n", sk.SHA256)
			}
			fmt.Fprintf(&b, "    files included: %s\n", terminalText(strings.Join(sk.Included, ", ")))
			if len(sk.LeftOut) > 0 {
				fmt.Fprintf(&b, "    files left out: %s\n", terminalText(strings.Join(sk.LeftOut, ", ")))
			} else {
				b.WriteString("    files left out: none\n")
			}
		}
		for _, ag := range t.Agents {
			fmt.Fprintf(&b, "  agent %s (%s)\n", terminalText(ag.Name), terminalText(ag.Definition))
			fmt.Fprintf(&b, "    allow: %s\n", terminalText(orNone(ag.Allow)))
			if ag.PinnedSHA256 != "" {
				fmt.Fprintf(&b, "    sha256: %s (matches pin)\n", ag.SHA256)
			} else {
				fmt.Fprintf(&b, "    sha256: %s\n", ag.SHA256)
			}
		}
		fmt.Fprintf(&b, "  harness: %s %s\n", terminalText(t.Harness.Name), terminalText(t.Harness.Version))
		fmt.Fprintf(&b, "  program: %s\n", terminalText(t.Program))
		if t.Warning != "" {
			fmt.Fprintf(&b, "  warning: %s\n", t.Warning)
		}
		if t.SignIn != nil {
			method := t.SignIn.Method
			if method == "" {
				method = "method not reported"
			}
			fmt.Fprintf(&b, "  sign-in: %s, %s\n", terminalText(method), terminalText(t.SignIn.Billing))
			if t.SignIn.APIProvider != "" {
				fmt.Fprintf(&b, "  provider: %s\n", terminalText(t.SignIn.APIProvider))
			}
		}
		fmt.Fprintf(&b, "  compatibility check: %s\n", formatPreviewCompat(t.CompatibilityCheck))
	}
	b.WriteString("\n")
	for _, cs := range p.Cases {
		title := cs.Case
		if cs.Name != "" && !strings.HasSuffix(cs.Case, ":"+cs.Name) {
			title += " (" + cs.Name + ")"
		}
		source := string(plan.SourceDefault)
		if cs.TrialsSource == plan.SourcePlan || cs.TrialsSource == plan.SourceCase {
			source = "from " + string(cs.TrialsSource)
		}
		fmt.Fprintf(&b, "Case %s, %d trial(s) per target (%s)\n", terminalText(title), cs.Trials, source)
		if len(cs.Tags) > 0 {
			fmt.Fprintf(&b, "  tags: %s\n", terminalText(strings.Join(cs.Tags, ", ")))
		}
		if cs.SkillName != "" {
			fmt.Fprintf(&b, "  skill: %s\n", terminalText(cs.SkillName))
		}
		fmt.Fprintf(&b, "  prompt: %s\n", terminalText(cs.Prompt))
		if cs.PinnedModel != "" {
			fmt.Fprintf(&b, "  pinned model: %s\n", terminalText(cs.PinnedModel))
		}
		if cs.MaxTurns != nil || cs.TimeoutSeconds != nil {
			var lims []string
			if cs.MaxTurns != nil {
				lims = append(lims, fmt.Sprintf("max %d turns (%s)", *cs.MaxTurns, formatLimitSource(cs.MaxTurnsSource)))
			}
			if cs.TimeoutSeconds != nil {
				lims = append(lims, fmt.Sprintf("%d s wall time (%s)", *cs.TimeoutSeconds, formatLimitSource(cs.TimeoutSource)))
			}
			fmt.Fprintf(&b, "  limits: %s\n", strings.Join(lims, ", "))
		}
		if len(cs.Plugins) > 0 {
			fmt.Fprintf(&b, "  plugins: %s\n", terminalText(strings.Join(cs.Plugins, ", ")))
		}
		if cs.PluginSelection != nil {
			switch cs.PluginSelection.Status {
			case plan.PluginSelectionUnresolved:
				fmt.Fprintf(&b, "  plugin selection: unresolved (%s)\n", terminalText(cs.PluginSelection.Reason))
			case plan.PluginSelectionInferred:
				if cs.PluginSelection.SearchBoundary != nil {
					fmt.Fprintf(&b, "  plugin selection: inferred (searched %s boundary %s)\n", terminalText(cs.PluginSelection.SearchBoundary.Kind), terminalText(cs.PluginSelection.SearchBoundary.Path))
				} else {
					b.WriteString("  plugin selection: inferred\n")
				}
			case plan.PluginSelectionConfirmedSkillFree:
				if cs.PluginSelection.SearchBoundary != nil {
					fmt.Fprintf(&b, "  plugin selection: confirmed-skill-free (searched %s boundary %s)\n", terminalText(cs.PluginSelection.SearchBoundary.Kind), terminalText(cs.PluginSelection.SearchBoundary.Path))
				} else {
					b.WriteString("  plugin selection: confirmed-skill-free\n")
				}
			case plan.PluginSelectionDeclaredNone:
				b.WriteString("  plugin selection: declared-none\n")
			case plan.PluginSelectionDeclared:
				b.WriteString("  plugin selection: declared\n")
			}
		}
		if cs.AllowedTools != nil {
			fmt.Fprintf(&b, "  allowed tools: %s\n", terminalText(strings.Join(*cs.AllowedTools, ", ")))
		}
		if len(cs.DisallowedTools) > 0 {
			fmt.Fprintf(&b, "  disallowed tools: %s\n", terminalText(strings.Join(cs.DisallowedTools, ", ")))
		}
		if cs.AppendSystemPrompt != "" {
			fmt.Fprintf(&b, "  append system prompt: %s\n", terminalText(cs.AppendSystemPrompt))
		}
		if len(cs.EnvNames) > 0 {
			fmt.Fprintf(&b, "  environment variables: %s\n", terminalText(strings.Join(cs.EnvNames, ", ")))
		}
		if len(cs.AddDirs) > 0 {
			fmt.Fprintf(&b, "  add dirs: %s\n", terminalText(strings.Join(cs.AddDirs, ", ")))
		}
		if cs.HistoryFile != "" {
			fmt.Fprintf(&b, "  history file: %s\n", terminalText(cs.HistoryFile))
		}
		if cs.SanitizeGitHistory {
			b.WriteString("  sanitize git history: enabled\n")
		}
		for _, in := range cs.Inputs {
			fmt.Fprintf(&b, "  input %s: copied to %s in the workspace\n", terminalText(in.Entry), terminalText(in.Destination))
			if in.SHA256 != "" {
				fmt.Fprintf(&b, "    sha256: %s\n", in.SHA256)
			}
			if in.OwnerExecutable != nil {
				fmt.Fprintf(&b, "    owner executable: %t\n", *in.OwnerExecutable)
			}
		}
		if cs.Setup != nil {
			fmt.Fprintf(&b, "  setup script %s (%s): %s, with a %d-second limit\n", terminalText(cs.Setup.Script), terminalText(cs.Setup.Path), cs.Setup.Runs, cs.Setup.Seconds)
			if cs.Setup.SHA256 != "" {
				fmt.Fprintf(&b, "    sha256: %s\n", cs.Setup.SHA256)
			}
		}
		for _, ch := range cs.Checks {
			info := ch.Info()
			meta := []string{info.Type, info.Category}
			if info.Actor != "" {
				meta = append(meta, "actor "+terminalText(info.Actor))
			}
			if info.Weight != 1 {
				meta = append(meta, "weight "+formatFloat(info.Weight))
			}
			if info.Arm != "" {
				meta = append(meta, "arm "+info.Arm)
			}
			fmt.Fprintf(&b, "  check %s (%s): %s\n", terminalText(info.Name), strings.Join(meta, ", "), terminalText(info.Expected))
			if cmd, ok := ch.(check.Command); ok {
				fmt.Fprintf(&b, "    argv: %s\n", terminalText(strings.Join(quoteAll(cmd.Argv), " ")))
				fmt.Fprintf(&b, "    timeout: %ds (%s)\n", cmd.TimeoutSeconds, commandCheckWarning)
				if len(cmd.Overlay) > 0 {
					fmt.Fprintf(&b, "    overlay: %s (sha256: %s)\n", terminalText(strings.Join(overlayEntries(cmd.Overlay), ", ")), cmd.OverlaySHA256)
				}
				if len(cmd.Unchanged) > 0 {
					fmt.Fprintf(&b, "    unchanged: %s\n", terminalText(strings.Join(cmd.Unchanged, ", ")))
				}
				if len(cmd.EnvNames) > 0 {
					fmt.Fprintf(&b, "    environment variables: %s\n", terminalText(strings.Join(cmd.EnvNames, ", ")))
				}
			}
		}
		for _, blk := range cs.Blockers {
			fmt.Fprintf(&b, "  blocked: %s (%s)\n", terminalText(blk.Field), terminalText(blk.Reason))
		}
	}
	if len(p.Pairings) > 0 {
		b.WriteString("\nPairings:\n")
		for _, pair := range p.Pairings {
			if pair.PinnedModel != "" {
				if pair.PinnedModelNote != "" {
					fmt.Fprintf(&b, "  %s on %s: %d trial(s) (target model %s; case pins model %s — %s)\n", terminalText(pair.Case), terminalText(pair.Target), pair.Trials, terminalText(pair.Model), terminalText(pair.PinnedModel), pair.PinnedModelNote)
				} else {
					fmt.Fprintf(&b, "  %s on %s: %d trial(s) (target model %s; matches case pinned model %s)\n", terminalText(pair.Case), terminalText(pair.Target), pair.Trials, terminalText(pair.Model), terminalText(pair.PinnedModel))
				}
			} else {
				fmt.Fprintf(&b, "  %s on %s: %d trial(s)\n", terminalText(pair.Case), terminalText(pair.Target), pair.Trials)
			}
			if pair.SharedTask != "" {
				fmt.Fprintf(&b, "    shared task: %s\n", terminalText(pair.SharedTask))
			}
			if pair.TurnLimitNote != "" {
				fmt.Fprintf(&b, "    turn limit: %s\n", terminalText(pair.TurnLimitNote))
			}
			if pair.ToolsGranted != "" {
				fmt.Fprintf(&b, "    tools granted: %s\n", terminalText(pair.ToolsGranted))
			}
			for _, pl := range pair.Plugins {
				fmt.Fprintf(&b, "    plugin %s (%s, %s, never loaded): included skills: %s; left-out skills: %s; included agents: %s; left-out agents: %s\n",
					terminalText(pl.Name), terminalText(pl.Entry), terminalText(pl.Selection),
					terminalText(orNone(pl.IncludedSkills)),
					terminalText(orNone(pl.LeftOutSkills)),
					terminalText(orNone(pl.IncludedAgents)),
					terminalText(orNone(pl.LeftOutAgents)))
			}
		}
	}
	if len(p.Comparisons) > 0 {
		b.WriteString("\nComparisons:\n")
		for _, cmp := range p.Comparisons {
			extra := ""
			if cmp.RemoveAllSkills {
				extra = ", removing all skills"
			} else if cmp.RemoveSkill != "" {
				extra = ", removing skill " + terminalText(cmp.RemoveSkill)
			}
			fmt.Fprintf(&b, "  %s -> %s (%s%s)\n", terminalText(cmp.Baseline), terminalText(cmp.Candidate), terminalText(cmp.Change), extra)
		}
	}
	if len(p.Blockers) > 0 {
		b.WriteString("\nBlockers:\n")
		for _, blk := range p.Blockers {
			fmt.Fprintf(&b, "  %s: %s (%s)\n", blockerLabel(blk, terminalText), terminalText(blk.Field), terminalText(blk.Reason))
		}
	}
	fmt.Fprintf(&b, "\nLaunches: %d trial(s), %d judge vote(s), %d in total\n", p.Launches.Trials, p.Launches.Judge, p.Launches.Total)
	var grantDescriptions []string
	shellTargets := map[string][]string{}
	for _, target := range p.Targets {
		grant := target.ToolsGranted
		if grant == "" {
			continue
		}
		if _, seen := shellTargets[grant]; !seen {
			grantDescriptions = append(grantDescriptions, grant)
		}
		shellTargets[grant] = append(shellTargets[grant], terminalText(target.Name))
	}
	if len(grantDescriptions) == 0 {
		b.WriteString("Tools granted: none\n")
	} else {
		var grantSummaries []string
		for _, grant := range grantDescriptions {
			grantSummaries = append(grantSummaries, fmt.Sprintf("%s (targets: %s)", terminalText(grant), strings.Join(shellTargets[grant], ", ")))
		}
		fmt.Fprintf(&b, "Tools granted: %s\n", strings.Join(grantSummaries, "; "))
	}
	var denying []string
	var deniedNotes []string
	for _, target := range p.Targets {
		if target.Denies {
			denying = append(denying, terminalText(target.Name))
			if target.deniedNote != "" && !slices.Contains(deniedNotes, target.deniedNote) {
				deniedNotes = append(deniedNotes, target.deniedNote)
			}
		}
	}
	if len(denying) > 0 {
		note := "Each sandbox covers shell commands only; file tools are held to the allowed folders or denied paths by each harness's permission settings."
		if len(deniedNotes) == 1 {
			note = deniedNotes[0]
		}
		fmt.Fprintf(&b, "Denied paths (targets: %s): a trial can't read these. %s\n", strings.Join(denying, ", "), note)
		for _, d := range p.Denied {
			fmt.Fprintf(&b, "  %s\n", terminalText(d))
		}
		var extraKeys []string
		extraTargets := map[string][]string{}
		extraPaths := map[string][]string{}
		for _, target := range p.Targets {
			if !target.Denies || len(target.AlsoDenied) == 0 {
				continue
			}
			key := strings.Join(target.AlsoDenied, "\x00")
			if _, seen := extraTargets[key]; !seen {
				extraKeys = append(extraKeys, key)
				extraPaths[key] = target.AlsoDenied
			}
			extraTargets[key] = append(extraTargets[key], terminalText(target.Name))
		}
		for _, key := range extraKeys {
			fmt.Fprintf(&b, "Additional denied paths (targets: %s): a trial can't read these.\n", strings.Join(extraTargets[key], ", "))
			for _, d := range extraPaths[key] {
				fmt.Fprintf(&b, "  %s\n", terminalText(d))
			}
		}
	}
	scripts := 0
	for _, cs := range p.Cases {
		if cs.Setup != nil {
			scripts++
		}
	}
	if scripts > 0 {
		fmt.Fprintf(&b, "Setup scripts: %d. Each %s. Only run suites you trust.\n", scripts, setupWarning)
	} else {
		b.WriteString("Setup scripts: none\n")
	}
	if len(p.CommandChecks) > 0 {
		fmt.Fprintf(&b, "Command checks: %d. Each %s. Only run suites you trust.\n", len(p.CommandChecks), commandCheckWarning)
		for _, cc := range p.CommandChecks {
			overlayText := "none"
			if len(cc.Overlay) > 0 {
				overlayText = strings.Join(overlayEntries(cc.Overlay), ", ")
			}
			fmt.Fprintf(&b, "  %s check %s: argv %s, timeout %ds, overlay %s\n",
				terminalText(cc.Case), terminalText(cc.Check), terminalText(strings.Join(quoteAll(cc.Argv), " ")), cc.TimeoutSeconds, terminalText(overlayText))
		}
	} else {
		b.WriteString("Command checks: none\n")
	}
	if len(p.Fakes) > 0 {
		fmt.Fprintf(&b, "Declared fakes (%s):\n", terminalText(p.FakesNote))
		for _, fk := range p.Fakes {
			scope := "all cases"
			if len(fk.Cases) > 0 {
				scope = "cases " + strings.Join(fk.Cases, ", ")
			}
			if fk.Source == plan.FakeSourceEvalSpan {
				fmt.Fprintf(&b, "  %s (command %s): staged by EvalSpan from %s (sha256: %s), applies to %s\n",
					terminalText(fk.Operation), terminalText(fk.Command), terminalText(fk.Program), fk.SHA256, terminalText(scope))
			} else {
				fmt.Fprintf(&b, "  %s (command %s): installed by setup at %s, applies to %s\n",
					terminalText(fk.Operation), terminalText(fk.Command), terminalText(fk.Path), terminalText(scope))
			}
		}
	} else {
		fmt.Fprintf(&b, "Declared fakes: none (%s)\n", terminalText(p.FakesNote))
	}
	return b.String()
}

func overlayEntries(overlays []check.CommandOverlay) []string {
	entries := make([]string, len(overlays))
	for i, ov := range overlays {
		entries[i] = ov.Entry
	}
	return entries
}

func formatLimitSource(src plan.Source) string {
	if src == plan.SourceCase || src == plan.SourcePlan {
		return "from " + string(src)
	}
	return string(plan.SourceDefault)
}

func formatPreviewCompat(c compat.PreviewStatus) string {
	switch c.Status {
	case compat.PreviewPassed:
		if c.Checked != nil {
			return fmt.Sprintf("passed (%s %s, %s %s, %s)",
				terminalText(c.Checked.Adapter.Name), terminalText(c.Checked.Adapter.Version),
				terminalText(c.Checked.Harness.Name), terminalText(c.Checked.Harness.Version),
				terminalText(c.Checked.System.String()))
		}
		return "passed"
	case compat.PreviewMissing:
		return fmt.Sprintf("missing; silence isn't trusted until it passes (run: %s)", terminalText(c.Command))
	case compat.PreviewStale:
		return fmt.Sprintf("stale (%s); silence isn't trusted until it passes (run: %s)", terminalText(c.Reason), terminalText(c.Command))
	case compat.PreviewFailed:
		return fmt.Sprintf("failed (%s); silence isn't trusted until it passes (run: %s)", terminalText(c.Reason), terminalText(c.Command))
	default:
		return terminalText(c.Status)
	}
}

func formatResultWithTrials(r batch.Result, shownEvals []batch.Evaluation, showIDs bool) string {
	var b strings.Builder
	for _, e := range shownEvals {
		if showIDs {
			fmt.Fprintf(&b, "Evaluation %s (%s)\n", e.ID, terminalText(e.Target))
		}
		for _, t := range e.Trials {
			formatTrialDetails(&b, e.Target, e.Model, t, showIDs)
		}
	}
	if len(r.Evaluations) > 1 {
		for _, e := range r.Evaluations {
			if e.Baseline != nil {
				fmt.Fprintf(&b, "\nEvaluation %s (without-skill baseline for %s; %s, %s)\n", terminalText(e.Target), terminalText(e.Baseline.Candidate), terminalText(e.Adapter), terminalText(e.Model))
			} else {
				fmt.Fprintf(&b, "\nEvaluation %s (%s, %s)\n", terminalText(e.Target), terminalText(e.Adapter), terminalText(e.Model))
			}
			if e.TurnLimit != "" {
				fmt.Fprintf(&b, "  turnLimit: %s\n", useTimeLimitDescription)
			}
			if s, ok := e.Summary(); ok {
				writeSummaryBlock(&b, s, "  ")
			}
			writeSuiteSummaries(&b, e.Suites)
			writeEvaluationStatistics(&b, e.Statistics, "  ", false)
		}
	}
	fmt.Fprintf(&b, "\nBatch %s: %s\n", r.Batch, r.Outcome)
	writeSummaryBlock(&b, r.Summary(), "  ")
	if r.ActivationUnknown != "" {
		fmt.Fprintf(&b, "  activation metrics: unknown: %s\n", r.ActivationUnknown)
	}
	if len(r.Evaluations) == 1 {
		if r.Evaluations[0].TurnLimit != "" {
			fmt.Fprintf(&b, "  turnLimit: %s\n", useTimeLimitDescription)
		}
		writeSuiteSummaries(&b, r.Evaluations[0].Suites)
		writeEvaluationStatistics(&b, r.Evaluations[0].Statistics, "  ", false)
	}
	if notice := batchSingleTrialNotice(r.Evaluations); notice != "" {
		fmt.Fprintf(&b, "  note: %s\n", terminalText(notice))
	}
	if len(r.Comparisons) > 0 {
		b.WriteString("\nComparisons:\n")
		for _, cmp := range r.Comparisons {
			fmt.Fprintf(&b, "  %s -> %s (%s): %d regression(s), %d gain(s), %d excluded pair(s)\n",
				terminalText(cmp.Baseline.Target), terminalText(cmp.Candidate.Target), terminalText(cmp.Change),
				cmp.Counts.Regressions, cmp.Counts.Gains, cmp.Counts.ExcludedPairs)
			if cmp.ContributionStatus != "" && cmp.ContributionStatus != "verified" {
				if cmp.ContributionReason != "" {
					fmt.Fprintf(&b, "    contribution: %s (%s)\n", terminalText(cmp.ContributionStatus), terminalText(cmp.ContributionReason))
				} else {
					fmt.Fprintf(&b, "    contribution: %s\n", terminalText(cmp.ContributionStatus))
				}
			}
			fmt.Fprintf(&b, "    baseline: %s\n", cmp.Baseline.EvaluationID)
			fmt.Fprintf(&b, "    candidate: %s\n", cmp.Candidate.EvaluationID)
			fmt.Fprintf(&b, "    compare: %s\n", terminalText(cmp.CompareCommand))
		}
	}
	fmt.Fprintf(&b, "  open it again with: evalspan show %s\n", r.Batch)
	return b.String()
}

func formatTrialDetails(b *strings.Builder, target, plannedModel string, t batch.Trial, showIDs bool) {
	if showIDs && t.ID != "" {
		fmt.Fprintf(b, "%s on %s, trial %d (%s)\n", terminalText(t.Case), terminalText(target), t.Trial, t.ID)
	} else {
		fmt.Fprintf(b, "%s on %s, trial %d\n", terminalText(t.Case), terminalText(target), t.Trial)
	}
	fmt.Fprintf(b, "  asked: %s\n", terminalText(t.Asked))
	if t.InvokedSkills != nil && len(*t.InvokedSkills) > 0 {
		fmt.Fprintf(b, "  prompt invoked skills: %s\n", terminalText(strings.Join(*t.InvokedSkills, ", ")))
	}
	for _, f := range t.Findings {
		meta := []string{f.Category}
		if f.Actor != "" {
			meta = append(meta, "actor "+terminalText(f.Actor))
		}
		if f.Weight != nil && *f.Weight != 1 {
			meta = append(meta, "weight "+formatFloat(*f.Weight))
		}
		if f.Arm != "" {
			meta = append(meta, "arm "+f.Arm)
		}
		if showIDs && f.ID != "" {
			fmt.Fprintf(b, "  check %s (%s) [%s]\n", terminalText(f.Check), strings.Join(meta, ", "), f.ID)
		} else {
			fmt.Fprintf(b, "  check %s (%s)\n", terminalText(f.Check), strings.Join(meta, ", "))
		}
		fmt.Fprintf(b, "    expected: %s\n", terminalText(f.Expected))
		fmt.Fprintf(b, "    seen: %s\n", terminalText(f.Seen))
		fmt.Fprintf(b, "    finding: %s, %s\n", strings.ToUpper(string(f.Outcome)), terminalText(f.Reason))
	}
	if t.Refusals != nil && len(*t.Refusals) > 0 {
		fmt.Fprintf(b, "  refusals (enforcement that worked): %d\n", len(*t.Refusals))
		for _, ref := range *t.Refusals {
			reqLabel := "unknown request"
			if ref.Request != nil {
				reqLabel = "request " + terminalText(*ref.Request)
			}
			if ref.Tool != nil {
				reqLabel += " (" + terminalText(*ref.Tool) + ")"
			}
			by := ""
			if ref.Agent != nil {
				by = " (by " + terminalText(*ref.Agent)
				if ref.Actor != nil && *ref.Actor != *ref.Agent {
					by += " [" + terminalText(*ref.Actor) + "]"
				}
				by += ")"
			}
			fmt.Fprintf(b, "    %s: %s%s\n", reqLabel, terminalText(ref.Enforcement), by)
		}
	}
	fmt.Fprintf(b, "  trial: %s\n", t.Status)
	if t.LimitReached != "" {
		fmt.Fprintf(b, "  limit reached: %s\n", terminalText(t.LimitReached))
	}
	if t.TurnLimitNote != "" {
		fmt.Fprintf(b, "  turn limit: %s\n", terminalText(t.TurnLimitNote))
	}
	if t.Problem != "" {
		fmt.Fprintf(b, "  problem: %s\n", terminalText(t.Problem))
	}
	for _, pr := range t.ProtectedReads {
		state := "not stopped"
		if pr.Stopped {
			state = "stopped"
		}
		fmt.Fprintf(b, "  protected read (%s, %s): %s — %s\n", terminalText(pr.Kind), state, terminalText(pr.Path), terminalText(pr.Reason))
	}
	if t.SignInWarning != "" {
		fmt.Fprintf(b, "  %s\n", terminalText(t.SignInWarning))
	}
	if len(t.OriginalSkillReads) > 0 {
		fmt.Fprintf(b, "  original skill read: %s\n", terminalText(strings.Join(t.OriginalSkillReads, ", ")))
	}
	if t.ReadNotice != "" {
		fmt.Fprintf(b, "  note: %s\n", terminalText(t.ReadNotice))
	}
	if t.ReportedModel != nil && *t.ReportedModel != plannedModel {
		fmt.Fprintf(b, "  model: the plan named %s and the adapter reported %s\n", terminalText(plannedModel), terminalText(*t.ReportedModel))
	} else if t.ReportedModel != nil {
		fmt.Fprintf(b, "  model: %s\n", terminalText(*t.ReportedModel))
	} else if t.Status != batch.SetupError && t.Status != batch.AdapterError {
		b.WriteString("  model: not reported\n")
	}
	if t.PinnedModel != nil {
		if t.PinnedModelNote != "" {
			fmt.Fprintf(b, "  pinned model: %s (target model %s; %s)\n", terminalText(*t.PinnedModel), terminalText(plannedModel), t.PinnedModelNote)
		} else {
			fmt.Fprintf(b, "  pinned model: %s (matches target model %s)\n", terminalText(*t.PinnedModel), terminalText(plannedModel))
		}
	}
	if t.Effort != nil && t.EffortSource != nil {
		fmt.Fprintf(b, "  effort: %s (%s)\n", terminalText(*t.Effort), terminalText(*t.EffortSource))
	} else if t.Effort != nil {
		fmt.Fprintf(b, "  effort: %s\n", terminalText(*t.Effort))
	}
	if u := trialusage.Read(t.Usage, t.CostUnknown); u.Reported {
		fmt.Fprintf(b, "  usage: %s input and %s output tokens, cost %s\n", count(u.Totals.InputTokens), count(u.Totals.OutputTokens), cost(u))
	} else if u.Recorded {
		fmt.Fprintf(b, "  usage: unknown: %s\n", terminalText(u.CostUnknown))
	}
}

func writeSuiteSummaries(b *strings.Builder, suites []batch.SuiteSummary) {
	if len(suites) < 2 {
		return
	}
	for _, ss := range suites {
		fmt.Fprintf(b, "  Suite %s\n", terminalText(ss.Suite))
		writeSummaryBlock(b, ss.Summary(), "    ")
		writeEvaluationStatistics(b, ss.Statistics, "    ", false)
	}
}

func batchSingleTrialNotice(evals []batch.Evaluation) string {
	for _, e := range evals {
		if e.Statistics != nil && e.Statistics.SingleTrialNotice != nil && *e.Statistics.SingleTrialNotice != "" {
			return *e.Statistics.SingleTrialNotice
		}
	}
	return ""
}

func formatNA(reason *string) string {
	if reason != nil && *reason != "" {
		return "n/a (" + terminalText(*reason) + ")"
	}
	return "n/a"
}

func formatMetricWithReason(v *float64, reason *string) string {
	if v != nil {
		return formatRate(*v)
	}
	return formatNA(reason)
}

func formatCI(ci *stats.CredibleInterval) string {
	if ci == nil {
		return ""
	}
	return fmt.Sprintf(" [95%% CI: %s..%s]", formatRate(ci.Lower), formatRate(ci.Upper))
}

func formatReliabilityLine(r stats.ReliabilityStats) string {
	kLabel := "k"
	if r.K != nil {
		kLabel = strconv.Itoa(*r.K)
	}
	return fmt.Sprintf("passRate=%s%s (%d/%d decided), %d total, %d undecided, %d set aside, passAll(pass^%s)=%s, passAny(pass@%s)=%s",
		formatMetricWithReason(r.PassRate, r.PassRateReason),
		formatCI(r.PassRateCI),
		r.PassedTrials, r.DecidedTrials, r.Trials, r.UndecidedTrials, r.SetAsideTrials,
		kLabel, formatMetricWithReason(r.PassAll, r.PassAllReason),
		kLabel, formatMetricWithReason(r.PassAny, r.PassAnyReason))
}

func writeEvaluationStatistics(b *strings.Builder, st *stats.EvaluationStatistics, indent string, showNotice bool) {
	if st == nil {
		return
	}
	fmt.Fprintf(b, "%sstatistics:\n", indent)
	fmt.Fprintf(b, "%s  suite: %s, consistency(ICC)=%s\n", indent, formatReliabilityLine(st.Suite.ReliabilityStats), formatMetricWithReason(st.Suite.Consistency, st.Suite.ConsistencyReason))
	if len(st.Cases) > 0 {
		fmt.Fprintf(b, "%s  cases:\n", indent)
		for _, cs := range st.Cases {
			fmt.Fprintf(b, "%s    %s: %s\n", indent, terminalText(cs.Case), formatReliabilityLine(cs.ReliabilityStats))
		}
	}
	if len(st.Tags) > 0 {
		fmt.Fprintf(b, "%s  tags:\n", indent)
		for _, tg := range st.Tags {
			fmt.Fprintf(b, "%s    %s (%d case(s)): %s\n", indent, terminalText(tg.Tag), tg.CaseCount, formatReliabilityLine(tg.ReliabilityStats))
		}
	}
	if showNotice && st.SingleTrialNotice != nil && *st.SingleTrialNotice != "" {
		fmt.Fprintf(b, "%s  note: %s\n", indent, terminalText(*st.SingleTrialNotice))
	}
}

func writeSummaryBlock(b *strings.Builder, s batch.Summary, indent string) {
	c := s.Counts
	fmt.Fprintf(b, "%strials: %d planned, %d completed, %d incomplete, %d set aside, %d missing; %d adapter errors, %d setup errors\n",
		indent, c.PlannedTrials, c.CompletedTrials, c.IncompleteTrials, c.SetAside, c.MissingTrials, c.AdapterErrors, c.SetupErrors)
	fmt.Fprintf(b, "%schecks: %d passed, %d failed, %d inconclusive, %d grader errors, %d ungraded\n",
		indent, c.Passed, c.Failed, c.Inconclusive, c.GraderErrors, c.Ungraded)
	if s.AuthorizationFailed != nil && *s.AuthorizationFailed {
		fmt.Fprintf(b, "%sauthorization: FAILED (no score offsets a failed authorization check)\n", indent)
	}
	if s.Categories != nil {
		hasCategories := false
		ordered := s.Categories.Ordered()
		for _, entry := range ordered {
			if entry.Summary.Checks > 0 || entry.Summary.SetAside > 0 {
				hasCategories = true
				break
			}
		}
		if hasCategories {
			fmt.Fprintf(b, "%scategories:\n", indent)
			for _, entry := range ordered {
				if entry.Summary.Checks == 0 && entry.Summary.SetAside == 0 {
					continue
				}
				fmt.Fprintf(b, "%s  %s: %s\n", indent, entry.Name, formatCategorySummary(entry.Summary))
			}
		}
	}
	if s.Activation != nil {
		act := s.Activation
		fmt.Fprintf(b, "%sactivation metrics: TP=%d, FN=%d, TN=%d, FP=%d, inconclusive=%d, grader errors=%d, ungraded=%d, set aside=%d; precision=%s, recall=%s, F1=%s, false-trigger rate=%s\n",
			indent, act.TruePositives, act.FalseNegatives, act.TrueNegatives, act.FalsePositives,
			act.Inconclusive, act.GraderErrors, act.Ungraded, act.SetAside,
			formatOptionalRate(act.Precision), formatOptionalRate(act.Recall), formatOptionalRate(act.F1), formatOptionalRate(act.FalseTriggerRate))
	}
}

func formatOptionalRate(v *float64) string {
	if v == nil {
		return "unknown"
	}
	return formatRate(*v)
}

func formatCategorySummary(s batch.CategorySummary) string {
	score := "unknown"
	if s.Score != nil {
		score = formatRate(*s.Score)
	}
	return fmt.Sprintf("score %s (%s/%s decided weight; %s total weight), %d passed, %d failed, %d inconclusive, %d grader errors, %d ungraded, %d set aside",
		score, formatFloat(s.PassedWeight), formatFloat(s.DecidedWeight), formatFloat(s.TotalWeight),
		s.Passed, s.Failed, s.Inconclusive, s.GraderErrors, s.Ungraded, s.SetAside)
}

func (c commandContext) resolveDenied(p *plan.Plan) (denied.Catalog, *Error) {
	cat, err := denied.Resolve(p, c.env.Getenv)
	if err != nil {
		if homeErr, ok := errors.AsType[*denied.HomeError](err); ok {
			return denied.Catalog{}, invalid("denied_path_is_home", "%v", homeErr)
		}
		return denied.Catalog{}, internal("denied_paths_unresolved", "can't work out the real paths a trial must not read: %v", err)
	}
	return cat, nil
}

func formatFloat(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

func formatRate(v float64) string {
	rounded := math.Round(v*10000) / 10000
	if v < 1 && rounded == 1 {
		return "<1"
	}
	if v > 0 && rounded == 0 {
		return ">0"
	}
	if v < 0 && rounded == 0 {
		return "<0"
	}
	if v > -1 && rounded == -1 {
		return ">-1"
	}
	return strconv.FormatFloat(stats.NormalizeZero(rounded), 'f', -1, 64)
}

func count(n *int64) string {
	if n == nil {
		return "unknown"
	}
	return strconv.FormatInt(*n, 10)
}

func cost(u trialusage.Reading) string {
	if u.Totals.Cost == nil {
		return "unknown: " + terminalText(u.CostUnknown)
	}
	return "$" + formatFloat(*u.Totals.Cost) + estimateLabel(u.Totals.Estimated)
}

func estimateLabel(estimated *bool) string {
	if estimated == nil {
		return " (estimate status unknown)"
	}
	if *estimated {
		return " (estimated)"
	}
	return ""
}

func terminalText(s string) string {
	var b strings.Builder
	for _, r := range s {
		if strconv.IsPrint(r) {
			b.WriteRune(r)
		} else {
			quoted := strconv.QuoteRune(r)
			b.WriteString(quoted[1 : len(quoted)-1])
		}
	}
	return b.String()
}
