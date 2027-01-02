package batch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ivanhxlabs/evalspan/internal/adapter"
	"github.com/ivanhxlabs/evalspan/internal/capture"
	"github.com/ivanhxlabs/evalspan/internal/check"
	"github.com/ivanhxlabs/evalspan/internal/claudecode"
	"github.com/ivanhxlabs/evalspan/internal/codexcli"
	"github.com/ivanhxlabs/evalspan/internal/compat"
	"github.com/ivanhxlabs/evalspan/internal/denied"
	"github.com/ivanhxlabs/evalspan/internal/events"
	"github.com/ivanhxlabs/evalspan/internal/fileio"
	"github.com/ivanhxlabs/evalspan/internal/harness"
	"github.com/ivanhxlabs/evalspan/internal/home"
	"github.com/ivanhxlabs/evalspan/internal/pi"
	"github.com/ivanhxlabs/evalspan/internal/plan"
	"github.com/ivanhxlabs/evalspan/internal/strictjson"
	"github.com/ivanhxlabs/evalspan/internal/trial"
	"github.com/ivanhxlabs/evalspan/internal/usage"
)

func TurnLimitNoteFor(maxTurns int, adapterName string, timeoutSeconds int) string {
	return fmt.Sprintf("case max_turns (%d) is not enforced on %s; using wall time limit (%ds) instead", maxTurns, adapterName, timeoutSeconds)
}

const maxAdapterStderr = 1 << 20

const maxEvents = 256 << 20

const maxEvidenceBytes = 64 << 20

const maxExtraFileBytes = codexcli.MaxExtraFileBytes

type Launch struct {
	Target             plan.Target
	Registration       adapter.Registration
	BuiltIn            BuiltIn
	Capabilities       []string
	Compat             *compat.Record
	Case               plan.Case
	Denied             denied.Catalog
	OverlayPaths       []string
	PlanAttemptSeconds *int
	Fakes              []plan.Fake
	SanitizeGitHistory bool
	BlockedReason      string
	Trial              int
}

type BuiltIn func(ctx context.Context, c plan.Case, folders *trial.Folders, skills []trial.StagedSkill, addDirs []trial.StagedDir, fakes []trial.StagedFake) (*PreparedBuiltIn, error)

type PreparedBuiltIn struct {
	Spec           harness.Spec
	RealHome       string
	PrivateTemp    string
	TmpDir         string
	Denied         []string
	Fakes          []trial.StagedFake
	ObservedSkills *[]string
	ExtrasDir      string
	ExtrasRoot     *os.Root
	Close          func() error
}

var ErrProcessGroupLive = trial.ErrProcessGroupLive

type request struct {
	Contract           int                 `json:"contract"`
	Batch              string              `json:"batch"`
	Case               string              `json:"case"`
	Trial              int                 `json:"trial"`
	Attempt            int                 `json:"attempt"`
	Prompt             string              `json:"prompt"`
	AppendSystemPrompt string              `json:"appendSystemPrompt,omitempty"`
	Model              string              `json:"model"`
	Effort             string              `json:"effort,omitempty"`
	Tools              []string            `json:"tools"`
	DisallowedTools    []string            `json:"disallowedTools,omitempty"`
	Skills             []trial.StagedSkill `json:"skills,omitempty"`
	Agents             []trial.StagedAgent `json:"agents,omitempty"`
	AddDirs            []trial.StagedDir   `json:"addDirs,omitempty"`
	Workspace          string              `json:"workspace"`
	Home               string              `json:"home"`
	HarnessOutput      string              `json:"harnessOutput"`
}

type setupRecord struct {
	Setup   int    `json:"setup"`
	Phase   string `json:"phase"`
	Target  string `json:"target"`
	Adapter string `json:"adapter"`
	Case    string `json:"case"`
	Trial   int    `json:"trial"`
	Time    string `json:"time"`
	Problem string `json:"problem,omitempty"`
}

type launchRecord struct {
	Setup    int    `json:"setup"`
	Attempt  int    `json:"attempt"`
	Phase    string `json:"phase"`
	Target   string `json:"target"`
	Adapter  string `json:"adapter"`
	Case     string `json:"case"`
	Trial    int    `json:"trial"`
	Time     string `json:"time"`
	ExitCode *int   `json:"exitCode,omitempty"`
	Problem  string `json:"problem,omitempty"`
}

func (o *Owner) writeSetupOutput(setup int, data []byte) error {
	dir, err := o.folder.Sub("setups", home.CreateOrOpen)
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	sub, err := dir.Sub(strconv.Itoa(setup), home.CreateNew)
	if err != nil {
		return err
	}
	defer func() { _ = sub.Close() }()
	return sub.WriteFile("setup-output", data)
}

func (o *Owner) Run(parent context.Context, l Launch) (result Trial, err error) {
	if err := parent.Err(); err != nil {
		return Trial{}, err
	}
	o.nextSetup++
	k := o.nextSetup
	prompt := l.Target.PromptFor(l.Case.Ref(), l.Case.Prompt)
	t := Trial{Case: l.Case.Ref(), CaseName: l.Case.Name, Tags: slices.Clone(l.Case.Tags), Trial: l.Trial, Setup: k, Asked: prompt, Events: map[string]int{}}
	if l.Target.Adapter == pi.Name {
		t.ReadNotice = PiReadLimitationNotice
	}
	if l.Case.PinnedModel != "" {
		pm := l.Case.PinnedModel
		t.PinnedModel = &pm
		if pm != l.Target.Model {
			t.PinnedModelNote = PinnedModelDifferentNote
		}
	}
	setupRec := setupRecord{Setup: k, Phase: "starting", Target: l.Target.Name, Adapter: l.Target.Adapter, Case: l.Case.Ref(), Trial: l.Trial}
	if err := o.logSetup(setupRec); err != nil {
		return t, err
	}

	if l.BlockedReason != "" {
		return o.setupFailed(t, setupRec, l, errors.New(l.BlockedReason), nil)
	}
	var setupOutput trial.SetupOutput
	var stagedSkills []trial.StagedSkill
	var stagedAgents []trial.StagedAgent
	var stagedAddDirs []trial.StagedDir
	var stagedFakes []trial.StagedFake
	skillsSubdir := trial.DefaultSkillsSubdir
	if l.Target.Adapter == codexcli.Name {
		skillsSubdir = trial.CodexSkillsSubdir
	}
	folders, setupErr := trial.Build(l.Case, o.getenv)
	if setupErr == nil {
		defer func() {
			if cleanupErr := folders.Remove(); cleanupErr != nil {
				if result.Problem != "" {
					cleanupErr = fmt.Errorf("%s; %w", result.Problem, cleanupErr)
				}
				err = errors.Join(err, cleanupErr)
			}
		}()
		if len(l.Target.Skills) > 0 {
			stagedSkills, setupErr = folders.StageSkills(l.Target.Skills, skillsSubdir)
		}
		if setupErr == nil && len(l.Target.Agents) > 0 {
			stagedAgents, setupErr = folders.StageAgents(l.Target.Agents)
		}
		if setupErr == nil {
			setupOutput, setupErr = folders.RunSetup(parent, l.Case.Setup, o.getenv)
		}
		if setupErr == nil && l.SanitizeGitHistory {
			setupErr = folders.SanitizeGitHistory(parent, o.getenv)
		}
		if setupErr == nil && len(l.Case.AddDirInputs) > 0 {
			stagedAddDirs, setupErr = folders.StageAddDirs(l.Case.AddDirInputs)
		}
		if setupErr == nil && len(l.Fakes) > 0 {
			stagedFakes, setupErr = folders.StageFakes(parent, l.Fakes, o.getenv)
		}
		if setupErr == nil && l.BuiltIn != nil && l.Case.Setup != nil {
			setupErr = folders.VerifyStagedSkills(l.Target.Skills, skillsSubdir)
		}
		if setupErr == nil && l.BuiltIn != nil && l.Case.Setup != nil {
			setupErr = folders.VerifyStagedAgents(l.Target.Agents)
		}
	}
	var notes []string
	if l.Case.Setup != nil {
		if err := o.writeSetupOutput(k, setupOutput.Bytes); err != nil {
			return t, errors.Join(err, setupErr)
		}
	}
	if setupOutput.Truncated {
		notes = append(notes, fmt.Sprintf("setup output truncated at %d bytes", trial.MaxSetupOutput))
	}
	if err := parent.Err(); err != nil {
		if errors.Is(setupErr, err) {
			return t, setupErr
		}
		return t, errors.Join(err, setupErr)
	}
	if errors.Is(setupErr, ErrProcessGroupLive) {
		return t, setupErr
	}
	if setupErr != nil {
		return o.setupFailed(t, setupRec, l, setupErr, notes)
	}

	var prep *PreparedBuiltIn
	var launchProof *launchCheckProof
	closePrep := func() error {
		if prep == nil {
			return nil
		}
		p := prep
		prep = nil
		return p.Close()
	}
	defer func() {
		if cerr := closePrep(); cerr != nil {
			err = errors.Join(err, cerr)
		}
	}()
	if l.BuiltIn != nil {
		var prepErr error
		prep, prepErr = l.BuiltIn(parent, l.Case, folders, stagedSkills, stagedAddDirs, stagedFakes)
		if err := parent.Err(); err != nil {
			return t, errors.Join(err, prepErr)
		}
		if prepErr != nil {
			if errors.Is(prepErr, ErrProcessGroupLive) {
				return t, prepErr
			}
			return o.setupFailed(t, setupRec, l, prepErr, notes)
		}
		launchProof = &launchCheckProof{
			Spec:     prep.Spec,
			Denied:   slices.Clone(prep.Denied),
			RealHome: prep.RealHome,
		}
	}
	inventory := o.stagedFileInventory(l)
	var observe func(string, []byte)
	if !o.instructions.empty() {
		observe = inventory.observe
	}
	snapshot, snapErr := folders.Snapshot(observe)
	if snapErr == nil {
		snapErr = folders.VerifyStagedSkills(l.Target.Skills, skillsSubdir)
	}
	if snapErr == nil {
		snapErr = folders.VerifyStagedAgents(l.Target.Agents)
	}
	if snapErr != nil {
		cerr := closePrep()
		if err := parent.Err(); err != nil {
			return t, errors.Join(err, snapErr, cerr)
		}
		return o.setupFailed(t, setupRec, l, errors.Join(snapErr, cerr), notes)
	}
	if err := parent.Err(); err != nil {
		return t, err
	}
	setupRec.Phase = "finished"
	if err := o.logSetup(setupRec); err != nil {
		return t, err
	}
	if err := parent.Err(); err != nil {
		return t, err
	}
	inventory.WorkspaceEmpty = snapshot.Empty
	inventory.Complete = inventory.Complete && snapshot.Complete
	t.FileInventory = inventory
	if prep != nil && prep.ObservedSkills != nil {
		cloned := slices.Clone(*prep.ObservedSkills)
		t.LaunchCheckSkills = &cloned
	}

	o.nextAttempt++
	n := o.nextAttempt
	t.Attempt = &n
	record := launchRecord{Setup: k, Attempt: n, Phase: "starting", Target: l.Target.Name, Adapter: l.Target.Adapter, Case: l.Case.Ref(), Trial: l.Trial}
	if err := o.logLaunch(record); err != nil {
		return t, err
	}
	dir, err := o.folder.Sub("attempts", home.CreateOrOpen)
	if err != nil {
		return t, err
	}
	attempt, err := dir.Sub(strconv.Itoa(n), home.CreateNew)
	_ = dir.Close()
	if err != nil {
		return t, err
	}
	defer func() { _ = attempt.Close() }()

	captured := &capture.Buffer{Limit: maxEvents}
	stderr := &capture.Buffer{Limit: maxAdapterStderr}
	var problems []string
	var runErr, closeErr error
	var registeredTimedOut bool
	var builtInTimedOut bool
	enforcesTurns := prep != nil && prep.Spec.EnforcesTurnLimit && l.Case.MaxTurns != nil
	timeout := time.Duration(plan.ResolveTimeoutSeconds(l.Case.TimeoutSeconds, l.PlanAttemptSeconds)) * time.Second
	if l.Case.MaxTurns != nil && l.Target.TurnLimit == "use-time-limit" {
		t.TurnLimitNote = TurnLimitNoteFor(*l.Case.MaxTurns, l.Target.Adapter, int(timeout.Seconds()))
	}
	if l.BuiltIn != nil {
		output, _, startErr := o.startEvidence(attempt, l, folders, stagedSkills, stagedAgents, stagedAddDirs, n)
		if startErr != nil {
			runErr = startErr
		} else {
			ctx, cancel := context.WithTimeout(parent, timeout+15*time.Second)
			defer cancel()
			problems, runErr = o.runBuiltInSubprocess(ctx, attempt, output, l, folders, stagedSkills, stagedAddDirs, prep, n, timeout, captured, stderr, &record)
			builtInTimedOut = errors.Is(ctx.Err(), context.DeadlineExceeded)
			runErr = errors.Join(runErr, output.Close())
		}
		closeErr = closePrep()
		if closeErr != nil {
			problems = append(problems, fmt.Sprintf("adapter %q failed: %v", l.Target.Adapter, closeErr))
		}
	} else {
		output, req, err := o.startEvidence(attempt, l, folders, stagedSkills, stagedAgents, stagedAddDirs, n)
		if err != nil {
			return t, err
		}
		ctx, cancel := context.WithTimeout(parent, timeout)
		defer cancel()
		if err := output.Close(); err != nil {
			return t, err
		}
		launchProblems, err := o.runRegistered(ctx, l, folders, req, timeout, captured, stderr, &record)
		if err != nil {
			return t, err
		}
		registeredTimedOut = errors.Is(ctx.Err(), context.DeadlineExceeded)
		problems = append(problems, launchProblems...)
	}
	saveErr := errors.Join(attempt.WriteFile("events.jsonl", captured.Bytes()), attempt.WriteFile("adapter-stderr", stderr.Bytes()))
	if runErr != nil || saveErr != nil || parent.Err() != nil {
		return t, errors.Join(runErr, saveErr, parent.Err(), closeErr)
	}
	if captured.Truncated {
		problems = append(problems, fmt.Sprintf("adapter events truncated at %d bytes", maxEvents))
	}
	if err := attempt.MakeFilePrivate("harness-output"); err != nil {
		problems = append(problems, fmt.Sprintf("the harness output wasn't saved where EvalSpan asked: %v", err))
	}

	summary, readErr := events.Read(bytes.NewReader(captured.Bytes()))
	var end harness.EndDetails
	if l.BuiltIn != nil && summary.EndDetails != nil {
		if err := strictjson.Decode(summary.EndDetails, &end); err != nil {
			readErr = errors.Join(readErr, fmt.Errorf("invalid end details: %w", err))
		} else {
			timedOut := end.LimitReached == "time" && summary.EndStatus == "stopped"
			outOfTurns := end.LimitReached == "turns" && enforcesTurns && (summary.EndStatus == "stopped" || summary.EndStatus == "failed")
			if !timedOut && !outOfTurns {
				readErr = errors.Join(readErr, fmt.Errorf("inconsistent limitReached %q in end details", end.LimitReached))
			}
		}
	}
	t.Events = summary.Counts
	if summary.Model != "" {
		model := summary.Model
		t.ReportedModel = &model
	}
	t.Answer = summary.Answer
	if summary.Settings != nil {
		t.Effort = summary.Settings.Effort
		switch {
		case l.Target.Adapter == claudecode.Name && summary.Settings.Details != nil:
			var details struct {
				EffortSource *string   `json:"effortSource"`
				DeniedReads  *[]string `json:"deniedReads"`
			}
			if err := strictjson.Decode(summary.Settings.Details, &details); err != nil {
				readErr = errors.Join(readErr, fmt.Errorf("invalid Claude Code settings details: %w", err))
			} else {
				if t.Effort != nil {
					t.EffortSource = details.EffortSource
				}
				t.DeniedReads = details.DeniedReads
			}
		case l.Target.Adapter == codexcli.Name && summary.Settings.Details != nil:
			var details struct {
				ModelSource *string   `json:"modelSource"`
				DeniedReads *[]string `json:"deniedReads"`
			}
			if err := strictjson.Decode(summary.Settings.Details, &details); err != nil {
				readErr = errors.Join(readErr, fmt.Errorf("invalid Codex CLI settings details: %w", err))
			} else {
				t.DeniedReads = details.DeniedReads
			}
		case len(summary.Settings.Details) > 0:
			if _, err := parseSettingsDetails(summary.Settings.Details); err != nil {
				readErr = errors.Join(readErr, fmt.Errorf("invalid settings details: %w", err))
			}
		}
	}
	reportedUsage := usage.FromStream(usage.Stream{Total: summary.Usage, ReadErr: readErr, Ended: summary.Ended, Captured: summary.Captured, Truncated: captured.Truncated})
	t.Usage, t.CostUnknown = reportedUsage.Usage, reportedUsage.CostUnknown
	if readErr != nil {
		problems = append(problems, fmt.Sprintf("adapter %q broke the event contract: %v", l.Target.Adapter, readErr))
	}
	t.AdapterFailed = len(problems) != 0
	resultIdx := check.IndexResults(summary.Results, summary.Refusals)
	agentIdx := check.IndexAgents(summary.Agents, summary.Requests, resultIdx)
	refusals := []Refusal{}
	if !t.AdapterFailed {
		refusals = collectRefusals(summary, agentIdx)
		if summary.Settings != nil {
			t.InvokedSkills = summary.Settings.InvokedSkills
		}
	}
	t.Refusals = &refusals
	switch {
	case t.AdapterFailed:
		t.Status = AdapterError
		if registeredTimedOut || builtInTimedOut {
			t.LimitReached = "time"
		}
		if l.BuiltIn != nil && summary.EndStatus == "failed" && summary.EndReason != "" {
			problems = append(problems, summary.EndReason)
		}
	case !summary.Ended:
		t.Status = CutOff
		problems = append(problems, "the adapter's output ended without an end event")
	case summary.EndStatus != "completed" || summary.Captured == nil || !*summary.Captured:
		t.Status = Incomplete
		t.LimitReached = end.LimitReached
		problems = append(problems, fmt.Sprintf("the harness ended %s (%s)", summary.EndStatus, summary.EndReason))
		if summary.Captured == nil {
			problems = append(problems, "the adapter didn't report whether output was captured to the end")
		} else if !*summary.Captured {
			problems = append(problems, "its output wasn't captured to the end")
		}
	default:
		t.Status = Completed
	}
	if summary.Model != "" && summary.Model != l.Target.Model {
		t.Status = SetAside
		problems = append(problems, fmt.Sprintf("the trial ran on model %s, and the plan named %s", summary.Model, l.Target.Model))
	}
	if reportedUsage.MayBeIncomplete {
		problems = append(problems, usage.Incomplete)
	}
	if stderr.Truncated {
		problems = append(problems, fmt.Sprintf("adapter stderr truncated at %d bytes", maxAdapterStderr))
	}
	caps := map[check.Capability]bool{check.Files: true}
	for _, c := range l.Capabilities {
		caps[check.Capability(c)] = true
	}
	attemptCovOK, attemptCovReason := attemptCoverage(summary)
	trialIdentity := compat.Identity{
		Adapter: summary.Adapter,
		Harness: summary.Harness,
		System:  compat.CurrentSystem(),
	}
	var trace *string
	var traceErr error
	if !t.AdapterFailed && needsTrace(l.Case.Checks) && caps[check.Trace] {
		trace, traceErr = readTrace(attempt)
	}
	evidence := check.Evidence{
		Capabilities:     caps,
		TaskAliasesAgent: l.Target.Adapter == claudecode.Name,
		Coverage: check.CoverageCheck{
			Trace: func() (bool, string) {
				if !attemptCovOK {
					return false, attemptCovReason
				}
				return compat.CoverageForTrace(l.Target.Adapter, l.Compat, trialIdentity)
			},
			ForTool: func(tool string) (bool, string) {
				if !attemptCovOK {
					return false, attemptCovReason
				}
				return compat.CoverageForTool(l.Target.Adapter, l.Compat, trialIdentity, tool)
			},
		},
		AttemptComplete:         attemptCovOK,
		AttemptIncompleteReason: attemptCovReason,
		Answer:                  t.Answer,
		Messages:                summary.Messages,
		Agents:                  agentIdx,
		Trace:                   trace,
		TraceErr:                traceErr,
		Requests:                summary.Requests,
		Results:                 resultIdx,
	}
	var listErr error
	if snapshot == nil {
		listErr = &trial.WorkspaceError{Err: errors.New("it was never recorded before the trial")}
	} else {
		changes, err := snapshot.Changes(func(path string, contents io.Reader) (bool, error) {
			return saveChangedFile(attempt, contents, path)
		})
		if _, unreadable := errors.AsType[*trial.WorkspaceError](err); unreadable {
			listErr = err
		} else if err != nil {
			return t, fmt.Errorf("can't save %w", err)
		} else {
			t.Created, t.Deleted, t.NotSaved = &changes.Created, &changes.Deleted, &changes.NotSaved
			evidence.Workspace = &check.Workspace{Root: folders.Work(), Created: changes.Created}
			for _, p := range changes.NotSaved {
				problems = append(problems, fmt.Sprintf("changed file %s not saved: over %d MiB", p, fileio.MaxWorkspaceFileSize>>20))
			}
			if !t.AdapterFailed {
				if err := runCommandChecks(parent, attempt, folders, l, changes, &evidence, o.getenv); err != nil {
					return t, err
				}
			}
		}
	}
	if listErr != nil {
		problems = append(problems, listErr.Error())
	}
	realHome := ""
	if launchProof != nil {
		realHome = launchProof.RealHome
	}
	if realHome == "" {
		rh, err := home.RealPath(o.getenv("HOME"))
		if err != nil {
			return t, fmt.Errorf("can't resolve HOME for protected-read detection: %w", err)
		}
		realHome = rh
	}
	var codexHome string
	if dir := o.getenv("CODEX_HOME"); filepath.IsAbs(dir) {
		ch, err := home.RealPath(dir)
		if err != nil {
			return t, fmt.Errorf("can't resolve CODEX_HOME for protected-read detection: %w", err)
		}
		codexHome = ch
	}
	paths := trialPaths{workspace: folders.Workspace, trialHome: folders.Home, realHome: realHome, codexHome: codexHome}
	access, accessErr := assessAccess(l, launchProof, t, summary, attempt, paths)
	if accessErr != nil {
		return t, accessErr
	}
	inventory.Complete = inventory.Complete && t.Status == Completed && !access.Incomplete
	if access.Incomplete {
		problems = append(problems, "protected-read evidence was malformed, missing or exceeded the processing limit")
		if t.Status == Completed {
			t.Status = Incomplete
		}
	}
	if len(access.ProtectedReads) > 0 {
		t.Status = SetAside
		t.ProtectedReads = access.ProtectedReads
		t.SignInWarning = access.SignInWarning
		if access.OverlayRead != "" {
			t.OverlayRead = access.OverlayRead
		}
		for _, pr := range access.ProtectedReads {
			if pr.Stopped {
				problems = append(problems, fmt.Sprintf("the trial attempted to read %s file %q (stopped, still set aside)", pr.Kind, pr.Path))
			} else {
				problems = append(problems, fmt.Sprintf("the trial read or may have read %s file %q", pr.Kind, pr.Path))
			}
		}
	}
	if len(access.OriginalSkillReads) > 0 {
		t.OriginalSkillReads = access.OriginalSkillReads
	}
	t.ModelStatus = modelStatusFor(t.Status, t.ReportedModel, l.Target.Model)
	t.Problem = strings.Join(append(problems, notes...), "; ")
	record.Phase = "finished"
	record.Problem = t.Problem
	if err := o.logLaunch(record); err != nil {
		return t, err
	}
	return o.decideAll(t, l, func(c check.Check) check.Decision {
		switch {
		case t.AdapterFailed:
			return check.Decision{Outcome: check.Inconclusive, Seen: "nothing that can be trusted: " + t.Problem,
				Reason: "the adapter broke its contract, so its evidence can't decide this check"}
		case c.Reads() == check.Files && listErr != nil:
			return check.Decision{Outcome: check.GraderError, Seen: "no workspace",
				Reason: listErr.Error()}
		default:
			return c.Decide(evidence)
		}
	})
}

func (l Launch) tools() []string {
	if l.Case.AllowedTools != nil {
		return slices.Clone(*l.Case.AllowedTools)
	}
	return []string{}
}

func (o *Owner) startEvidence(attempt *home.Folder, l Launch, folders *trial.Folders, skills []trial.StagedSkill, agents []trial.StagedAgent, addDirs []trial.StagedDir, n int) (*os.File, []byte, error) {
	output, err := attempt.CreateFile("harness-output")
	if err != nil {
		return nil, nil, err
	}
	req, err := json.Marshal(request{
		Contract: adapter.ContractVersion, Batch: o.ID, Case: l.Case.Ref(), Trial: l.Trial, Attempt: n,
		Prompt: l.Target.PromptFor(l.Case.Ref(), l.Case.Prompt), AppendSystemPrompt: l.Case.AppendSystemPrompt, Model: l.Target.Model, Effort: l.Target.Effort,
		Tools: l.tools(), DisallowedTools: slices.Clone(l.Case.DisallowedTools), Skills: skills, Agents: agents, AddDirs: addDirs,
		Workspace: folders.Workspace, Home: folders.Home, HarnessOutput: attempt.Path("harness-output"),
	})
	if err == nil {
		req = append(req, '\n')
		err = attempt.WriteFile("request.json", req)
	}
	if err != nil {
		return nil, nil, errors.Join(err, output.Close())
	}
	return output, req, nil
}

func (o *Owner) decideAll(t Trial, l Launch, decide func(check.Check) check.Decision) (Trial, error) {
	for _, c := range l.Case.Checks {
		info := c.Info()
		d := decide(c)
		if l.Target.Baseline != nil && t.Status == Completed && d.Outcome == check.Inconclusive {
			if _, err := o.plan.baselineRule(l.Target.Name, l.Case.Ref(), info.Name); err != nil {
				d = check.Decision{Outcome: check.GraderError, Seen: "could not determine applicability without the skill", Reason: err.Error()}
			}
		}
		f := Finding{Check: info.Name, Type: info.Type, Category: info.Category, Actor: info.Actor, Weight: &info.Weight, Arm: info.Arm, Expected: info.Expected, Reads: c.Reads(),
			Outcome: d.Outcome, Reason: d.Reason, Matches: d.Matches, Seen: d.Seen, Requests: d.Requests, Command: d.Command}
		if tool, ok := c.(check.ToolUsed); ok {
			f.setActivation(tool.Tool, tool.Min, tool.Max)
		}
		t.Findings = append(t.Findings, f)
		if err := o.grade(t.Attempt, l, f); err != nil {
			return t, err
		}
	}
	return t, nil
}

func (o *Owner) grade(attempt *int, l Launch, f Finding) error {
	grade, _ := json.Marshal(map[string]any{
		"attempt": attempt, "target": l.Target.Name, "case": l.Case.Ref(), "trial": l.Trial,
		"check": f.Check, "assessor": "evalspan", "outcome": f.Outcome, "reason": f.Reason,
		"time": time.Now().UTC().Format(time.RFC3339Nano),
	})
	return o.folder.AppendFile("grades.jsonl", append(grade, '\n'))
}

func (o *Owner) setupFailed(t Trial, setupRec setupRecord, l Launch, cause error, notes []string) (Trial, error) {
	problem := strings.Join(append([]string{cause.Error()}, notes...), "; ")
	t.Status = SetupError
	t.Problem = problem
	t.FileInventory = nil
	t.LaunchCheckSkills = nil
	emptyRefusals := []Refusal{}
	t.Refusals = &emptyRefusals
	setupRec.Phase = "finished"
	setupRec.Problem = problem
	if err := o.logSetup(setupRec); err != nil {
		return t, err
	}
	return o.decideAll(t, l, func(check.Check) check.Decision {
		return check.Decision{Outcome: check.Inconclusive, Seen: "no trial: the harness never started",
			Reason: "setup failed before the harness started, so nothing can decide this check"}
	})
}

func attemptCoverage(summary events.Summary) (bool, string) {
	switch {
	case !summary.Ended:
		return false, "the adapter's output ended without an end event"
	case summary.EndStatus != "completed":
		return false, fmt.Sprintf("the harness ended %s (%s)", summary.EndStatus, summary.EndReason)
	case summary.Captured == nil:
		return false, "the adapter didn't report whether output was captured to the end"
	case !*summary.Captured:
		return false, "its output wasn't captured to the end"
	case summary.BlindSpots == nil:
		return false, "the end event didn't report blind spots"
	case len(*summary.BlindSpots) > 0:
		return false, fmt.Sprintf("the harness reported blind spots: %s", strings.Join(*summary.BlindSpots, ", "))
	default:
		return true, ""
	}
}

func collectRefusals(summary events.Summary, agents check.AgentIndex) []Refusal {
	byID := map[string]events.Request{}
	for _, req := range summary.Requests {
		if req.ID != nil {
			byID[*req.ID] = req
		}
	}
	out := []Refusal{}
	seen := map[string]bool{}
	for _, ref := range summary.Refusals {
		var tool, agent, actor *string
		if ref.Request != nil {
			if seen[*ref.Request] {
				continue
			}
			seen[*ref.Request] = true
			if req, ok := byID[*ref.Request]; ok {
				if req.EquivalentTool != nil && strings.TrimSpace(*req.EquivalentTool) != "" {
					tool = req.EquivalentTool
				} else if req.Tool != nil && strings.TrimSpace(*req.Tool) != "" {
					tool = req.Tool
				}
				if req.Agent != nil && strings.TrimSpace(*req.Agent) != "" {
					agent = req.Agent
				}
				if resolved := agents.ActorFor(req.Agent, req.Seq); resolved != "" {
					actor = &resolved
				}
			}
		}
		out = append(out, Refusal{Request: ref.Request, Tool: tool, Agent: agent, Actor: actor, Enforcement: "refused by harness"})
	}
	return out
}

func matchesUnchanged(globs []string, path string) bool {
	return slices.ContainsFunc(globs, func(g string) bool { return check.MatchGlob(g, path) })
}

func findTampered(globs []string, changes trial.Changes) []string {
	if len(globs) == 0 {
		return nil
	}
	var tampered []string
	for _, paths := range [][]string{changes.Touched, changes.Deleted} {
		for _, p := range paths {
			if matchesUnchanged(globs, p) {
				tampered = append(tampered, p)
			}
		}
	}
	slices.Sort(tampered)
	return tampered
}

func runCommandChecks(parent context.Context, attempt *home.Folder, folders *trial.Folders, l Launch, changes trial.Changes, ev *check.Evidence, getenv func(string) string) error {
	for _, c := range l.Case.Checks {
		cmdCheck, ok := c.(check.Command)
		if !ok {
			continue
		}
		tampered := findTampered(cmdCheck.Unchanged, changes)
		run, err := folders.RunCommandCheck(parent, cmdCheck, l.Case.CommandOverlays[cmdCheck.Name], tampered, getenv)
		if err != nil {
			return err
		}
		if err := saveCommandEvidence(attempt, cmdCheck.Name, run); err != nil {
			return fmt.Errorf("can't save command check %q evidence: %w", cmdCheck.Name, err)
		}
		if ev.Commands == nil {
			ev.Commands = map[string]check.CommandResult{}
		}
		ev.Commands[cmdCheck.Name] = check.NewCommandResult(run.Evidence, run.Stdout, run.Stderr)
	}
	return nil
}

func needsTrace(checks []check.Check) bool {
	for _, c := range checks {
		if c.Reads() == check.Trace {
			return true
		}
	}
	return false
}

func readTrace(attempt *home.Folder) (*string, error) {
	data, err := readEvidenceFile(attempt, "harness-output")
	if err != nil {
		return nil, fmt.Errorf("saved harness output couldn't be read: %w", err)
	}
	s := string(data)
	return &s, nil
}

func (o *Owner) runBuiltInSubprocess(ctx context.Context, attempt *home.Folder, output *os.File, l Launch, folders *trial.Folders, skills []trial.StagedSkill, addDirs []trial.StagedDir, prep *PreparedBuiltIn, n int, timeout time.Duration, captured, stderr *capture.Buffer, record *launchRecord) ([]string, error) {
	contract := adapter.ContractVersion
	caseRef := l.Case.Ref()
	trialNum := l.Trial
	attemptNum := n
	prompt := l.Target.PromptFor(l.Case.Ref(), l.Case.Prompt)
	model := l.Target.Model
	tools := l.tools()
	workspace := folders.Workspace
	trialHome := folders.Home
	harnessOut := attempt.Path("harness-output")
	timeoutSecs := max(1, int(timeout.Seconds()))
	wire := harness.RunWireRequest{
		Contract:      &contract,
		Batch:         &o.ID,
		Case:          &caseRef,
		Trial:         &trialNum,
		Attempt:       &attemptNum,
		Prompt:        &prompt,
		Model:         &model,
		Tools:         &tools,
		Workspace:     &workspace,
		Home:          &trialHome,
		HarnessOutput: &harnessOut,
		Env:           l.Case.Env,
		BuiltIn: &harness.BuiltInPlumbing{
			RealHome:        prep.RealHome,
			PrivateTemp:     prep.PrivateTemp,
			TrialRoot:       folders.Root,
			ExtrasDir:       prep.ExtrasDir,
			ToolsRestricted: l.Case.AllowedTools != nil,
			TimeoutSeconds:  &timeoutSecs,
			Fakes:           slices.Clone(prep.Fakes),
			InheritOutput:   true,
		},
	}
	if l.Case.AppendSystemPrompt != "" {
		app := l.Case.AppendSystemPrompt
		wire.AppendSystemPrompt = &app
	}
	if len(l.Case.DisallowedTools) > 0 {
		dis := slices.Clone(l.Case.DisallowedTools)
		wire.DisallowedTools = &dis
	}
	if len(addDirs) > 0 {
		dirs := slices.Clone(addDirs)
		wire.AddDirs = &dirs
	}
	if l.Target.Effort != "" {
		effort := l.Target.Effort
		wire.Effort = &effort
	}
	if l.Case.MaxTurns != nil && prep.Spec.EnforcesTurnLimit {
		mt := *l.Case.MaxTurns
		wire.BuiltIn.MaxTurns = &mt
	}
	if len(prep.Denied) > 0 {
		denied := slices.Clone(prep.Denied)
		wire.Denied = &denied
	}
	if len(skills) > 0 {
		staged := slices.Clone(skills)
		wire.Skills = &staged
	}
	stdinBytes, err := json.Marshal(wire)
	if err != nil {
		return nil, err
	}
	cmd, err := harness.RunCommand(ctx, prep.Spec, o.getenv, folders.Home, prep.TmpDir, append(stdinBytes, '\n'))
	if err == nil {
		cmd.ExtraFiles = []*os.File{output}
		cmd.Stdout = captured
		cmd.Stderr = stderr
		err = cmd.Start()
	}
	if err != nil {
		return []string{fmt.Sprintf("adapter %q couldn't start: %v", l.Target.Adapter, err)}, nil
	}
	var problems []string
	waitErr := cmd.Wait()
	live, stillLive, killErr := harness.KillGroup(cmd.Process.Pid)
	var fatal error
	if stillLive {
		fatal = fmt.Errorf("adapter %q: %w", l.Target.Adapter, ErrProcessGroupLive)
	}
	if killErr != nil {
		problems = append(problems, fmt.Sprintf("terminate adapter %q process group: %v", l.Target.Adapter, killErr))
	} else if live {
		problems = append(problems, fmt.Sprintf("adapter %q process group still had members after exit", l.Target.Adapter))
	}
	var exitErr *exec.ExitError
	if errors.As(waitErr, &exitErr) {
		if p, ok := harness.ParseProblem(stderr.Bytes()); ok {
			switch p.Code {
			case harness.StorageErrorCode:
				fatal = errors.Join(fatal, p)
			case harness.LiveGroupErrorCode:
				fatal = errors.Join(fatal, fmt.Errorf("%w: %s", ErrProcessGroupLive, p.Message))
			}
		}
	}
	if prep.ExtrasRoot != nil {
		invalid, saveErr := copyExtras(prep, attempt)
		if invalid != nil {
			problems = append(problems, fmt.Sprintf("adapter %q saved invalid extra evidence: %v", l.Target.Adapter, invalid))
		}
		if saveErr != nil {
			fatal = errors.Join(fatal, fmt.Errorf("saving harness output: %w", saveErr))
		}
	}
	if fatal != nil {
		return nil, fatal
	}
	wp := waitProblems(l.Target.Adapter, timeout, ctx.Err(), waitErr, record)
	if ctx.Err() == nil && errors.As(waitErr, &exitErr) {
		if diag, ok := harness.ParseDiagnostic(stderr.Bytes()); ok && len(wp) > 0 {
			wp[0] = fmt.Sprintf("%s: %s", wp[0], diag)
		}
	}
	problems = append(problems, wp...)
	return problems, nil
}

func waitProblems(name string, timeout time.Duration, ctxErr, waitErr error, record *launchRecord) []string {
	var exitErr *exec.ExitError
	switch {
	case ctxErr != nil:
		return []string{fmt.Sprintf("adapter %q didn't finish within %s", name, timeout)}
	case errors.Is(waitErr, exec.ErrWaitDelay):
		return []string{fmt.Sprintf("adapter %q left output pipes open after exit: %v", name, waitErr)}
	case errors.As(waitErr, &exitErr):
		code := exitErr.ExitCode()
		record.ExitCode = &code
		return []string{fmt.Sprintf("adapter %q exited with status %d", name, code)}
	case waitErr != nil:
		return []string{fmt.Sprintf("adapter %q failed: %v", name, waitErr)}
	default:
		zero := 0
		record.ExitCode = &zero
		return nil
	}
}

type extraEvidenceError struct{ err error }

func (e *extraEvidenceError) Error() string { return e.err.Error() }

func copyExtras(prep *PreparedBuiltIn, attempt *home.Folder) (invalid, saveErr error) {
	extrasDir, extrasRoot := prep.ExtrasDir, prep.ExtrasRoot
	if err := fileio.VerifyDirectory(extrasDir, extrasRoot); err != nil {
		return err, nil
	}
	entries, err := fs.ReadDir(extrasRoot.FS(), ".")
	if err != nil {
		return err, nil
	}
	for _, entry := range entries {
		name := entry.Name()
		valid := prep.Spec.Name == codexcli.Name && codexcli.ValidTelemetryName(name) ||
			prep.Spec.Name == claudecode.Name && name == claudecode.ExitFile
		if !valid {
			if invalid == nil {
				invalid = fmt.Errorf("unexpected extra file %q", name)
			}
			continue
		}
		if err := copyOneExtra(extrasRoot, name, attempt); err != nil {
			if _, ok := errors.AsType[*extraEvidenceError](err); !ok {
				return invalid, err
			}
			if invalid == nil {
				invalid = err
			}
		}
	}
	return errors.Join(invalid, fileio.VerifyDirectory(extrasDir, extrasRoot)), nil
}

func copyOneExtra(extrasRoot *os.Root, name string, attempt *home.Folder) error {
	src, err := fileio.OpenRegular(extrasRoot, name)
	if err != nil {
		return &extraEvidenceError{err: err}
	}
	defer func() { _ = src.Close() }()
	info, err := src.Stat()
	if err != nil {
		return &extraEvidenceError{err: err}
	}
	if info.Size() > maxExtraFileBytes {
		return &extraEvidenceError{err: fmt.Errorf("extra %q exceeds %d bytes", name, maxExtraFileBytes)}
	}
	dst, err := attempt.CreateFile(name)
	if err != nil {
		return err
	}
	n, copyErr := io.Copy(dst, io.LimitReader(src, maxExtraFileBytes+1))
	closeErr := dst.Close()
	if err := errors.Join(copyErr, closeErr); err != nil {
		return err
	}
	if n > maxExtraFileBytes {
		if err := attempt.RemoveFile(name); err != nil {
			return err
		}
		return &extraEvidenceError{err: fmt.Errorf("extra %q exceeds %d bytes", name, maxExtraFileBytes)}
	}
	return nil
}

func (o *Owner) runRegistered(ctx context.Context, l Launch, folders *trial.Folders, req []byte, timeout time.Duration, captured, stderr *capture.Buffer, record *launchRecord) ([]string, error) {
	cmd := adapter.Command(ctx, l.Registration, func(key string) string {
		switch key {
		case "HOME":
			return folders.Home
		case "TMPDIR":
			return folders.Root
		default:
			return o.getenv(key)
		}
	}, "run")
	cmd.Stdin = bytes.NewReader(req)
	cmd.Stdout = captured
	cmd.Stderr = stderr
	var problems []string
	regErr, startErr := adapter.StartRegistered(o.reg, l.Registration, cmd)
	switch {
	case regErr != nil && errors.Is(regErr, adapter.ErrNotRegistered):
		problems = append(problems, fmt.Sprintf("adapter %q was removed or changed after the preview, so it wasn't run", l.Registration.Name))
	case regErr != nil:
		return nil, regErr
	case startErr != nil:
		problems = append(problems, fmt.Sprintf("adapter %q couldn't start: %v", l.Registration.Name, startErr))
	default:
		waitErr := cmd.Wait()
		problems = append(problems, waitProblems(l.Registration.Name, timeout, ctx.Err(), waitErr, record)...)
	}
	return problems, nil
}
