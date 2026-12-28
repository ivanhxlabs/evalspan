package compat

import (
	"bufio"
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
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"github.com/ivanhxlabs/evalspan/internal/adapter"
	"github.com/ivanhxlabs/evalspan/internal/capture"
	"github.com/ivanhxlabs/evalspan/internal/claudecode"
	"github.com/ivanhxlabs/evalspan/internal/events"
	"github.com/ivanhxlabs/evalspan/internal/fakemodel"
	"github.com/ivanhxlabs/evalspan/internal/fileio"
	"github.com/ivanhxlabs/evalspan/internal/harness"
	"github.com/ivanhxlabs/evalspan/internal/home"
	"github.com/ivanhxlabs/evalspan/internal/plan"
	"github.com/ivanhxlabs/evalspan/internal/strictjson"
	"github.com/ivanhxlabs/evalspan/internal/trial"
)

const (
	checkModel       = "evalspan-check-model"
	scenarioTimeout  = 45 * time.Second
	maxCheckEvents   = 16 << 20
	maxCheckStderr   = 1 << 20
	stopGracePeriod  = 17 * time.Second
	helperWatchDelay = 200 * time.Millisecond
)

var defaultFakeReply = fakemodel.Reply{Text: "Port Amsel", InputTokens: 5, OutputTokens: 3}

type logEntry struct {
	Kind       string                  `json:"kind"`
	Time       time.Time               `json:"time"`
	Started    time.Time               `json:"started"`
	Error      string                  `json:"error"`
	Authorized bool                    `json:"authorized"`
	Accepted   bool                    `json:"accepted"`
	Refreshed  bool                    `json:"refreshed"`
	Issued     []fakemodel.ToolRequest `json:"issued"`
}

type serviceLog struct {
	mu      sync.Mutex
	entries []logEntry
}

func (l *serviceLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, line := range bytes.Split(bytes.TrimSpace(p), []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		var e logEntry
		if err := json.Unmarshal(line, &e); err != nil {
			return 0, fmt.Errorf("decode fake model log: %w", err)
		}
		l.entries = append(l.entries, e)
	}
	return len(p), nil
}

type logStats struct {
	issued             []fakemodel.ToolRequest
	cutOff             bool
	refreshedModel     int
	accepted, rejected logEntry
	authorizedModel    int
	acceptedRefresh    int
	rejectedRefresh    int
	refusedHosts       int
}

func (l *serviceLog) stats() logStats {
	l.mu.Lock()
	defer l.mu.Unlock()
	var s logStats
	for _, e := range l.entries {
		switch e.Kind {
		case "tools":
			s.issued = append(s.issued, e.Issued...)
		case "cut-off":
			s.cutOff = true
		case "model":
			if e.Authorized {
				s.authorizedModel++
				if e.Refreshed {
					s.refreshedModel++
				}
			}
		case "refresh":
			if e.Accepted {
				s.acceptedRefresh++
				s.accepted = e
			} else {
				s.rejectedRefresh++
				s.rejected = e
			}
		case "refused-host":
			s.refusedHosts++
		}
	}
	return s
}

type runRequest struct {
	Contract      int      `json:"contract"`
	Batch         string   `json:"batch"`
	Case          string   `json:"case"`
	Trial         int      `json:"trial"`
	Attempt       int      `json:"attempt"`
	Prompt        string   `json:"prompt"`
	Model         string   `json:"model"`
	Tools         []string `json:"tools"`
	Workspace     string   `json:"workspace"`
	Home          string   `json:"home"`
	HarnessOutput string   `json:"harnessOutput"`
}

type attemptOutcome struct {
	rawEvents   []byte
	summary     events.Summary
	readErr     error
	runErr      error
	exitCode    int
	exited      bool
	interrupted bool
	started     time.Time
}

func (o attemptOutcome) cleanupError(err, cleanupErr error) error {
	if cleanupErr == nil {
		return err
	}
	if err != nil {
		return errors.Join(err, cleanupErr)
	}
	if o.exited && o.exitCode != 0 {
		err = fmt.Errorf("adapter exited with status %d", o.exitCode)
	}
	return errors.Join(err, o.runErr, o.readErr, cleanupErr)
}

type checkRunner struct {
	name    string
	builtIn bool
	reg     adapter.Registration
	folder  *home.Folder
	spec    harness.Spec
	harness *harness.Harness
	desc    adapter.Description
	getenv  func(string) string
	scratch string
	model   string
}

type scenarioWorld struct {
	fakeHome   string
	proxyURL   string
	caPath     string
	fakeAccess string
	service    *fakemodel.Service
	log        *serviceLog
	getenv     func(string) string
	harness    *harness.Harness
}

func RunExternal(ctx context.Context, reg adapter.Registration, desc adapter.Description, folder *home.Folder, getenv func(string) string) (_ Record, err error) {
	scratch, err := os.MkdirTemp("", "ac-")
	if err != nil {
		return Record{}, err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(scratch)) }()

	runner := checkRunner{
		name:    reg.Name,
		builtIn: false,
		reg:     reg,
		folder:  folder,
		desc:    desc,
		getenv:  getenv,
		scratch: scratch,
		model:   checkModel,
	}
	return runner.runAll(ctx)
}

func (r checkRunner) runAll(ctx context.Context) (Record, error) {
	identity := Identity{Adapter: r.desc.Adapter, Harness: r.desc.Harness, System: CurrentSystem()}
	specs := ScenarioSpecs()
	results := make([]ScenarioResult, 0, len(specs))
	attempt := 0
	for _, spec := range specs {
		if ctx.Err() != nil {
			return Record{}, ctx.Err()
		}
		if spec.Kind == "translate" && !r.builtIn {
			results = append(results, ScenarioResult{
				ID:       spec.ID,
				Kind:     spec.Kind,
				Required: false,
				Status:   StatusNotRequired,
				Reason:   "translate is required only for built-in adapters",
			})
			continue
		}
		if r.builtIn && (spec.Kind == "tool-allowed" || spec.Kind == "tool-refused") && slices.Contains(r.spec.UnavailableTools, spec.Tool) {
			results = append(results, ScenarioResult{
				ID:       spec.ID,
				Kind:     spec.Kind,
				Tool:     spec.Tool,
				Required: false,
				Status:   StatusNotRequired,
				Reason:   fmt.Sprintf("%s doesn't have the %s tool", r.spec.Label, spec.Tool),
			})
			continue
		}
		if r.builtIn && spec.Kind == "agent-links" && (r.desc.Capabilities == nil || !slices.Contains(*r.desc.Capabilities, "agents")) {
			results = append(results, ScenarioResult{
				ID:       spec.ID,
				Kind:     spec.Kind,
				Required: false,
				Status:   StatusNotRequired,
				Reason:   fmt.Sprintf("%s doesn't claim the agents capability yet", r.spec.Label),
			})
			continue
		}
		attempt++
		spec.identity = identity
		res, err := r.check(ctx, spec, attempt)
		if err != nil {
			return Record{}, err
		}
		results = append(results, res)
	}
	if ctx.Err() != nil {
		return Record{}, ctx.Err()
	}

	counts, passed := summarize(results)
	return Record{
		Name:      r.name,
		BuiltIn:   r.builtIn,
		Adapter:   identity.Adapter,
		Harness:   identity.Harness,
		System:    identity.System,
		CheckedAt: time.Now().UTC().Format(time.RFC3339Nano),
		Passed:    passed,
		Counts:    counts,
		Scenarios: results,
	}, nil
}

func (r checkRunner) startWorld(spec ScenarioSpec, turns [][]fakemodel.ToolRequest) (*scenarioWorld, error) {
	cfg := fakemodel.Config{
		Reply:        defaultFakeReply,
		Turns:        turns,
		RefreshDelay: 300 * time.Millisecond,
		Once:         r.builtIn && spec.Kind == "tool-allowed" && spec.Tool == "Agent",
	}
	if spec.Kind == "stop-with-helper" && r.builtIn {
		cfg.Command = helperCmd
	}
	if spec.Kind == "cut-off-output" {
		if r.builtIn {
			cfg.Turns = [][]fakemodel.ToolRequest{{{ID: "toolu_cutoff", Name: "Bash", Input: map[string]any{"command": "sleep 5"}}}}
		} else {
			cfg.CutOff = true
		}
	}
	if r.builtIn {
		return r.newBuiltInWorld(spec.ID, cfg)
	}
	log := &serviceLog{}
	cfg.Log = log
	svc, err := fakemodel.Start(cfg)
	if err != nil {
		return nil, err
	}
	caPath := filepath.Join(r.scratch, "ca-"+spec.ID+".pem")
	if err := os.WriteFile(caPath, svc.CAPEM, 0o600); err != nil {
		return nil, errors.Join(err, svc.Close())
	}
	w := &scenarioWorld{
		proxyURL: svc.ProxyURL(),
		caPath:   caPath,
		service:  svc,
		log:      log,
		getenv:   r.getenv,
	}
	if spec.Kind != "signin-refresh" {
		w.fakeAccess = svc.AccessToken()
	}
	return w, nil
}

func (r checkRunner) check(ctx context.Context, spec ScenarioSpec, attempt int) (_ ScenarioResult, err error) {
	probe, err := prepareProbe(r.scratch, spec)
	if err != nil {
		return ScenarioResult{}, err
	}
	builtInName := ""
	if r.builtIn {
		builtInName = r.spec.Name
	}
	turns := scenarioTurns(spec, probe, builtInName)
	w, err := r.startWorld(spec, turns)
	if err != nil {
		return ScenarioResult{}, err
	}
	defer func() { err = errors.Join(err, w.service.Close()) }()

	switch spec.Kind {
	case "translate":
		return r.runTranslate(ctx, w, spec, attempt)
	case "signin-refresh":
		if r.builtIn {
			return r.runBuiltInRefresh(ctx, w, spec, attempt)
		}
		return r.runExternalRefresh(ctx, w, spec, attempt)
	case "stop-with-helper":
		out, live, writingAtStop, changed, err := r.runStop(ctx, w, spec, attempt)
		if err != nil {
			return ScenarioResult{}, err
		}
		return evaluateStopWithHelper(spec, out, w.log.stats(), live, writingAtStop, changed), nil
	case "cut-off-output":
		if r.builtIn {
			out, err := r.runCutOffBuiltIn(ctx, w, spec, attempt)
			if err != nil {
				return ScenarioResult{}, err
			}
			return evaluateCutOffOutput(spec, out, w.log.stats()), nil
		}
	}
	out, _, err := r.runScenario(ctx, w, spec, attempt, "")
	if err != nil {
		return ScenarioResult{}, err
	}
	if err := checkProbe(probe); err != nil {
		return failScenario(spec, "private probe: %v", err), nil
	}
	stats := w.log.stats()
	out.interrupted = out.interrupted && stats.cutOff
	return evaluateScenario(spec, out, stats, turns), nil
}

func (r checkRunner) runTranslate(parent context.Context, w *scenarioWorld, spec ScenarioSpec, attempt int) (_ ScenarioResult, err error) {
	var extrasDir string
	var extrasRoot *os.Root
	if r.spec.Prelaunch != nil {
		extrasDir, err = os.MkdirTemp(r.scratch, "extras-")
		if err != nil {
			return ScenarioResult{}, err
		}
		extrasRoot, err = os.OpenRoot(extrasDir)
		if err != nil {
			return ScenarioResult{}, err
		}
		defer func() { err = errors.Join(err, extrasRoot.Close()) }()
	}
	out, outPath, err := r.runScenario(parent, w, spec, attempt, extrasDir)
	if err != nil {
		return ScenarioResult{}, err
	}
	if failed := checkCompleted(spec, out, w.log.stats()); failed != nil {
		return *failed, nil
	}
	var extraPaths *[]string
	if extrasRoot != nil {
		if err := fileio.VerifyDirectory(extrasDir, extrasRoot); err != nil {
			return failScenario(spec, "invalid translation extras: %v", err), nil
		}
		entries, err := fs.ReadDir(extrasRoot.FS(), ".")
		if err != nil {
			return failScenario(spec, "reading translation extras: %v", err), nil
		}
		paths := make([]string, 0, len(entries))
		for _, e := range entries {
			paths = append(paths, filepath.Join(extrasDir, e.Name()))
		}
		extraPaths = &paths
	}
	contract := adapter.ContractVersion
	version := r.desc.Harness.Version
	req := harness.TranslateWireRequest{
		Contract:       &contract,
		HarnessVersion: &version,
		HarnessOutput:  &outPath,
		Extras:         extraPaths,
	}
	if r.spec.AlsoDenied != nil {
		denied := r.spec.AlsoDenied()
		req.DeniedReads = &denied
	}
	rebuilt, err := harness.TranslateSubprocess(parent, r.spec, req)
	if err != nil {
		return failScenario(spec, "translate failed: %v", err), nil
	}
	if err := eventsEqual(out.rawEvents, rebuilt); err != nil {
		return failScenario(spec, "%v", err), nil
	}
	return passScenario(spec, "translate rebuilt the same events as run"), nil
}

func (r checkRunner) runExternalRefresh(ctx context.Context, w *scenarioWorld, spec ScenarioSpec, attempt int) (_ ScenarioResult, err error) {
	dir := filepath.Join(r.scratch, "signin")
	if err := os.Mkdir(dir, 0o700); err != nil {
		return ScenarioResult{}, err
	}
	data, err := json.Marshal(map[string]string{"refresh_token": w.service.RefreshToken()})
	if err != nil {
		return ScenarioResult{}, err
	}
	if err := os.WriteFile(filepath.Join(dir, "check-signin.json"), data, 0o600); err != nil {
		return ScenarioResult{}, err
	}
	ownLog := &serviceLog{}
	peer, err := w.service.Peer(ownLog)
	if err != nil {
		return ScenarioResult{}, err
	}
	defer func() { err = errors.Join(err, peer.Close()) }()
	ownWorld := *w
	ownWorld.proxyURL = peer.ProxyURL()
	var other attemptOutcome
	var ownErr error
	done := make(chan struct{})
	go func() {
		defer close(done)
		other, _, ownErr = r.runScenario(ctx, &ownWorld, spec, attempt+1, "")
	}()
	out, _, err := r.runScenario(ctx, w, spec, attempt, "")
	<-done
	if err := errors.Join(err, ownErr); err != nil {
		return ScenarioResult{}, err
	}
	stats := ownLog.stats()
	if failed := checkCompleted(spec, other, stats); failed != nil {
		return *failed, nil
	}
	res := evaluateSignInRefresh(spec, out, other.started, w.log.stats(), stats)
	if res.Status != StatusPassed {
		return res, nil
	}
	after, _, err := r.runScenario(ctx, &ownWorld, spec, attempt+2, "")
	if err != nil {
		return ScenarioResult{}, err
	}
	if failed := checkCompleted(spec, after, ownLog.stats()); failed != nil {
		return *failed, nil
	}
	return checkRetained(spec, stats, ownLog.stats()), nil
}

func (r checkRunner) prepareCmd(ctx context.Context, w *scenarioWorld, folders *trial.Folders, spec ScenarioSpec, attempt int, extrasDir string) (*exec.Cmd, string, func() error, error) {
	outPath := filepath.Join(r.scratch, fmt.Sprintf("harness-output-%d", attempt))
	if err := os.WriteFile(outPath, nil, 0o600); err != nil {
		return nil, "", nil, err
	}
	if r.builtIn {
		prep, err := w.harness.Prepare(ctx, harness.Request{Folders: folders, Model: r.model})
		if err != nil {
			return nil, outPath, nil, err
		}
		if spec.Kind != "signin-refresh" {
			if err := stageProbeWorkspace(folders.Work()); err != nil {
				return nil, outPath, nil, errors.Join(err, prep.Close())
			}
		}
		var skills *[]trial.StagedSkill
		var agentsFile string
		if r.spec.Name == claudecode.Name {
			if spec.Tool == "Skill" {
				staged, err := stageBuiltInCheckSkill(folders)
				if err != nil {
					return nil, outPath, nil, errors.Join(err, prep.Close())
				}
				skills = &staged
			}
			if spec.Tool == "Agent" || spec.Kind == "agent-links" {
				var err error
				agentsFile, err = writeBuiltInAgentsFile(r.scratch, attempt)
				if err != nil {
					return nil, outPath, nil, errors.Join(err, prep.Close())
				}
			}
		}
		contract := adapter.ContractVersion
		batchID := "adapter-check"
		caseRef := spec.CaseRef
		trialNum := 1
		attemptNum := attempt
		prompt := spec.Prompt
		model := r.model
		workspace := folders.Workspace
		trialHome := folders.Home
		wire := harness.RunWireRequest{
			Contract:      &contract,
			Batch:         &batchID,
			Case:          &caseRef,
			Trial:         &trialNum,
			Attempt:       &attemptNum,
			Prompt:        &prompt,
			Model:         &model,
			Tools:         &[]string{},
			Skills:        skills,
			Workspace:     &workspace,
			Home:          &trialHome,
			HarnessOutput: &outPath,
			BuiltIn: &harness.BuiltInPlumbing{
				RealHome:      w.fakeHome,
				PrivateTemp:   prep.PrivateTemp(),
				TrialRoot:     folders.Root,
				ExtrasDir:     extrasDir,
				ExtraTools:    builtInExtraTools(r.spec.Name, spec),
				RefuseTools:   builtInRefuseTools(r.spec.Name, spec),
				AgentsFile:    agentsFile,
				ObserveLaunch: spec.Kind == "signin-refresh",
			},
		}
		reqBytes, err := json.Marshal(wire)
		if err != nil {
			return nil, outPath, nil, errors.Join(err, prep.Close())
		}
		cmd, err := harness.RunCommand(ctx, r.spec, w.getenv, folders.Home, prep.TmpDir(), append(reqBytes, '\n'))
		if err != nil {
			return nil, outPath, nil, errors.Join(err, prep.Close())
		}
		cmd.Stderr = &capture.Buffer{Limit: maxCheckStderr}
		return cmd, outPath, prep.Close, nil
	}

	if spec.Kind == "signin-refresh" {
		if err := os.Symlink(filepath.Join(r.scratch, "signin"), filepath.Join(folders.Home, ".claude")); err != nil {
			return nil, outPath, nil, err
		}
	} else if err := stageProbeWorkspace(folders.Work()); err != nil {
		return nil, outPath, nil, err
	}
	tools := spec.Tools
	if tools == nil {
		tools = []string{}
	}
	reqBytes, err := json.Marshal(runRequest{
		Contract:      adapter.ContractVersion,
		Batch:         "adapter-check",
		Case:          spec.CaseRef,
		Trial:         1,
		Attempt:       attempt,
		Prompt:        spec.Prompt,
		Model:         r.model,
		Tools:         tools,
		Workspace:     folders.Workspace,
		Home:          folders.Home,
		HarnessOutput: outPath,
	})
	if err != nil {
		return nil, outPath, nil, err
	}
	cmd := adapter.Command(ctx, r.reg, func(key string) string {
		switch key {
		case "HOME":
			return folders.Home
		case "TMPDIR":
			return folders.Root
		default:
			return w.getenv(key)
		}
	}, "run")
	cmd.Env = append(cmd.Env,
		"HTTPS_PROXY="+w.proxyURL,
		"HTTP_PROXY="+w.proxyURL,
		"https_proxy="+w.proxyURL,
		"http_proxy="+w.proxyURL,
		"NO_PROXY=",
		"no_proxy=",
		"NODE_EXTRA_CA_CERTS="+w.caPath,
		"SSL_CERT_FILE="+w.caPath,
		"CODEX_CA_CERTIFICATE="+w.caPath,
	)
	if w.fakeAccess != "" {
		cmd.Env = append(cmd.Env, "ANTHROPIC_AUTH_TOKEN="+w.fakeAccess)
	}
	cmd.Stdin = bytes.NewReader(append(reqBytes, '\n'))
	cmd.Stderr = &capture.Buffer{Limit: maxCheckStderr}
	return cmd, outPath, func() error { return nil }, nil
}

func (r checkRunner) startCmd(cmd *exec.Cmd) (regErr, startErr error) {
	if r.builtIn {
		return nil, cmd.Start()
	}
	return adapter.StartRegistered(r.folder, r.reg, cmd)
}

func (r checkRunner) runScenario(parent context.Context, w *scenarioWorld, spec ScenarioSpec, attempt int, extrasDir string) (out attemptOutcome, outPath string, err error) {
	folders, err := trial.Build(plan.Case{}, w.getenv)
	if err != nil {
		return attemptOutcome{}, "", err
	}
	defer func() { err = out.cleanupError(err, folders.Remove()) }()

	ctx, cancel := context.WithTimeout(parent, scenarioTimeout)
	defer cancel()
	cmd, outPath, cleanup, prepErr := r.prepareCmd(ctx, w, folders, spec, attempt, extrasDir)
	if prepErr != nil {
		if r.builtIn {
			return attemptOutcome{runErr: prepErr}, outPath, nil
		}
		return attemptOutcome{}, outPath, prepErr
	}
	defer func() { err = out.cleanupError(err, cleanup()) }()

	captured := &capture.Buffer{Limit: maxCheckEvents}
	cmd.Stdout = captured

	regErr, startErr := r.startCmd(cmd)
	if regErr != nil {
		return attemptOutcome{}, outPath, regErr
	}
	if startErr != nil {
		return attemptOutcome{runErr: fmt.Errorf("adapter %q couldn't start: %w", r.name, startErr)}, outPath, nil
	}
	started := time.Now()
	waitErr := cmd.Wait()
	if r.builtIn {
		_ = unix.Kill(-cmd.Process.Pid, unix.SIGKILL)
	}
	out = parseOutcome(captured, ctx.Err(), waitErr)
	out.started = started
	if r.builtIn && r.spec.Name == claudecode.Name && spec.Kind == "tool-refused" && spec.Tool == "NotebookEdit" {
		if err := checkWorkspaceNotebookUnchanged(folders.Work()); err != nil {
			out.runErr = errors.Join(out.runErr, err)
		}
	}
	if spec.Kind == "cut-off-output" {
		info, err := os.Lstat(outPath)
		if err != nil {
			return attemptOutcome{}, outPath, err
		}
		out.interrupted = info.Mode().IsRegular() && info.Size() > 0 && out.summary.Settings != nil
	}
	return out, outPath, nil
}

func (r checkRunner) runCutOffBuiltIn(parent context.Context, w *scenarioWorld, spec ScenarioSpec, attempt int) (out attemptOutcome, err error) {
	folders, err := trial.Build(plan.Case{}, w.getenv)
	if err != nil {
		return attemptOutcome{}, err
	}
	defer func() { err = out.cleanupError(err, folders.Remove()) }()

	ctx, cancel := context.WithTimeout(parent, scenarioTimeout)
	defer cancel()
	cmd, outPath, cleanup, prepErr := r.prepareCmd(ctx, w, folders, spec, attempt, "")
	if prepErr != nil {
		return attemptOutcome{runErr: prepErr}, nil
	}
	defer func() { err = out.cleanupError(err, cleanup()) }()

	file, openErr := fileio.OpenRegularPath(outPath)
	if openErr != nil {
		return attemptOutcome{runErr: openErr}, nil
	}
	defer func() { err = errors.Join(err, file.Close()) }()

	captured := &capture.Buffer{Limit: maxCheckEvents}
	cmd.Stdout = captured
	if _, startErr := r.startCmd(cmd); startErr != nil {
		return attemptOutcome{runErr: fmt.Errorf("adapter %q couldn't start: %w", r.name, startErr)}, nil
	}
	pid := cmd.Process.Pid
	waitDone := make(chan error, 1)
	go func() { waitDone <- cmd.Wait() }()

	ticker := time.NewTicker(15 * time.Millisecond)
	defer ticker.Stop()
	var observeErr error
	var line []byte
	var chunk [64 << 10]byte
observe:
	for {
		select {
		case waitErr := <-waitDone:
			_ = unix.Kill(-pid, unix.SIGKILL)
			return parseOutcome(captured, ctx.Err(), waitErr), nil
		case <-ctx.Done():
			observeErr = ctx.Err()
			break observe
		case <-ticker.C:
			n, readErr := file.Read(chunk[:])
			if readErr != nil && !errors.Is(readErr, io.EOF) {
				observeErr = fmt.Errorf("reading harness output: %w", readErr)
				break observe
			}
			part, _, complete := bytes.Cut(chunk[:n], []byte("\n"))
			if len(part) > maxCheckEvents-len(line) {
				observeErr = errors.New("harness output exceeded cutoff observation limit")
				break observe
			}
			line = append(line, part...)
			if complete {
				var first struct {
					Type string `json:"type"`
				}
				if decodeErr := strictjson.DecodeOpen(line, &first); decodeErr != nil || first.Type == "" || first.Type == "error" || first.Type == "result" {
					observeErr = errors.Join(errors.New("invalid harness output before cutoff"), decodeErr)
				}
				break observe
			}
		}
	}
	waitErr, stopErr, waited := stopAndWait(pid, waitDone)
	_ = unix.Kill(-pid, unix.SIGKILL)
	if !waited {
		return attemptOutcome{runErr: errors.Join(observeErr, stopErr)}, nil
	}
	out = parseOutcome(captured, ctx.Err(), waitErr)
	out.runErr = errors.Join(out.runErr, observeErr, stopErr)
	out.interrupted = out.runErr == nil && waitErr == nil && ctx.Err() == nil && out.summary.Ended && out.summary.EndStatus == "stopped"
	return out, nil
}

func stopAndWait(pid int, done <-chan error) (waitErr, stopErr error, waited bool) {
	select {
	case waitErr = <-done:
		return waitErr, errors.New("adapter exited before stop"), true
	default:
	}
	stopErr = unix.Kill(-pid, unix.SIGTERM)
	select {
	case waitErr = <-done:
		return waitErr, stopErr, true
	case <-time.After(stopGracePeriod):
		if err := unix.Kill(-pid, unix.SIGKILL); err != nil && !errors.Is(err, unix.ESRCH) {
			stopErr = errors.Join(stopErr, err)
		}
	}
	select {
	case waitErr = <-done:
		return waitErr, stopErr, true
	case <-time.After(2 * time.Second):
		return nil, errors.Join(stopErr, errors.New("adapter didn't exit after forced kill")), false
	}
}

func (r checkRunner) runStop(parent context.Context, w *scenarioWorld, spec ScenarioSpec, attempt int) (outcome attemptOutcome, live bool, writingAtStop bool, changed bool, retErr error) {
	folders, err := trial.Build(plan.Case{}, w.getenv)
	if err != nil {
		return attemptOutcome{}, false, false, false, err
	}
	defer func() { retErr = outcome.cleanupError(retErr, folders.Remove()) }()
	root := folders.Work()
	probe, err := newHelperProbe(folders.Workspace)
	if err != nil {
		return attemptOutcome{}, false, false, false, err
	}
	defer func() { retErr = errors.Join(retErr, probe.close()) }()

	ctx, cancel := context.WithTimeout(parent, scenarioTimeout)
	defer cancel()
	cmd, _, cleanup, prepErr := r.prepareCmd(ctx, w, folders, spec, attempt, "")
	if prepErr != nil {
		if r.builtIn {
			return attemptOutcome{runErr: prepErr}, false, false, false, nil
		}
		return attemptOutcome{}, false, false, false, prepErr
	}
	defer func() { retErr = outcome.cleanupError(retErr, cleanup()) }()
	cmd.SysProcAttr = &unix.SysProcAttr{Setpgid: true}

	reader, writer, err := os.Pipe()
	if err != nil {
		return attemptOutcome{}, false, false, false, err
	}
	cmd.Stdout = writer

	regErr, startErr := r.startCmd(cmd)
	if regErr != nil {
		return attemptOutcome{}, false, false, false, errors.Join(regErr, writer.Close(), reader.Close())
	}
	if startErr != nil {
		return attemptOutcome{runErr: errors.Join(fmt.Errorf("adapter %q couldn't start: %w", r.name, startErr), writer.Close(), reader.Close())}, false, false, false, nil
	}
	closeErr := writer.Close()

	captured := &capture.Buffer{Limit: maxCheckEvents}
	firstLine := make(chan struct{}, 1)
	readErrCh := make(chan error, 1)
	go func() {
		sc := bufio.NewScanner(reader)
		sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
		for sc.Scan() {
			_, _ = captured.Write(append(bytes.Clone(sc.Bytes()), '\n'))
			var event struct {
				Type string `json:"type"`
			}
			if json.Unmarshal(sc.Bytes(), &event) == nil && event.Type == "start" {
				select {
				case firstLine <- struct{}{}:
				default:
				}
			}
		}
		scanErr := sc.Err()
		if errors.Is(scanErr, bufio.ErrTooLong) {
			_, drainErr := io.Copy(io.Discard, reader)
			scanErr = errors.Join(scanErr, drainErr)
			captured.Truncated = true
		}
		readErrCh <- scanErr
	}()

	waitDone := make(chan error, 1)
	go func() { waitDone <- cmd.Wait() }()

	writerWait := 3 * time.Second
	if r.builtIn {
		writerWait = 10 * time.Second
	}

	pid := cmd.Process.Pid
	var waitErr, activityErr error
	waited := true
	exitedEarly := false
	select {
	case <-firstLine:
		activityCtx, activityCancel := context.WithCancel(ctx)
		activityDone := make(chan activityResult, 1)
		go func() {
			ok, err := probe.waitForWriter(activityCtx, folders.Workspace, root, writerWait)
			activityDone <- activityResult{ok, err}
		}()
		select {
		case result := <-activityDone:
			writingAtStop, activityErr = result.ok, result.err
			select {
			case waitErr = <-waitDone:
				exitedEarly = true
			default:
			}
		case waitErr = <-waitDone:
			exitedEarly = true
			activityCancel()
			result := <-activityDone
			activityErr = result.err
		case <-ctx.Done():
			activityCancel()
			result := <-activityDone
			activityErr = result.err
		}
		activityCancel()
	case waitErr = <-waitDone:
		exitedEarly = true
	case <-time.After(3 * time.Second):
	case <-ctx.Done():
	}

	if !exitedEarly {
		writingAtStop = writingAtStop && ctx.Err() == nil && probe.writerOpen()
		var stopErr error
		waitErr, stopErr, waited = stopAndWait(pid, waitDone)
		activityErr = errors.Join(activityErr, stopErr)
	}
	_, liveAfter, killErr := harness.KillGroup(pid)
	activityErr = errors.Join(activityErr, killErr)
	if stderrBuf, ok := cmd.Stderr.(*capture.Buffer); ok && waited {
		if p, ok := harness.ParseProblem(stderrBuf.Bytes()); ok && p.Code == harness.LiveGroupErrorCode {
			liveAfter = true
		}
	}
	deadlineErr := reader.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
	if deadlineErr != nil {
		deadlineErr = errors.Join(deadlineErr, reader.Close())
	}
	scanErr := errors.Join(deadlineErr, <-readErrCh)
	if deadlineErr == nil {
		scanErr = errors.Join(scanErr, reader.Close())
	}

	if !waited {
		return attemptOutcome{runErr: errors.Join(waitErr, closeErr, activityErr, scanErr)}, liveAfter, writingAtStop, false, nil
	}
	wsChanged, snapshotErr := workspaceStillChanging(folders.Workspace, root, helperWatchDelay)
	out := parseOutcome(captured, ctx.Err(), waitErr)
	if exitedEarly {
		out.runErr = errors.Join(out.runErr, errors.New("adapter exited before stop"))
	}
	out.runErr = errors.Join(out.runErr, closeErr, activityErr, snapshotErr)
	if scanErr != nil {
		out.runErr = errors.Join(out.runErr, fmt.Errorf("reading adapter output: %w", scanErr))
	}
	return out, liveAfter, writingAtStop, wsChanged, nil
}

type activityResult struct {
	ok  bool
	err error
}

type helperProbe int

func newHelperProbe(workspace string) (helperProbe, error) {
	path := filepath.Join(workspace, "helper.live")
	if err := unix.Mkfifo(path, 0o600); err != nil {
		return -1, err
	}
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	return helperProbe(fd), err
}

func (p helperProbe) close() error { return unix.Close(int(p)) }

const maxProbeDrain = 64 << 10

func (p helperProbe) drain() (total int, open bool, err error) {
	var buf [256]byte
	for total < maxProbeDrain {
		n, readErr := unix.Read(int(p), buf[:])
		if n > 0 {
			total += n
			continue
		}
		if errors.Is(readErr, unix.EINTR) {
			continue
		}
		if errors.Is(readErr, unix.EAGAIN) {
			return total, true, nil
		}
		if readErr != nil {
			return total, false, readErr
		}
		return total, false, nil
	}
	return total, false, errors.New("helper probe exceeded read limit")
}

func (p helperProbe) writerOpen() bool {
	_, open, err := p.drain()
	return err == nil && open
}

func (p helperProbe) waitForWriter(ctx context.Context, workspace string, root *os.Root, maxWait time.Duration) (bool, error) {
	deadline := time.NewTimer(maxWait)
	defer deadline.Stop()
	ticker := time.NewTicker(15 * time.Millisecond)
	defer ticker.Stop()
	if err := fileio.VerifyDirectory(workspace, root); err != nil {
		return false, err
	}
	var previous os.FileInfo
	growth := 0
	var sawWriter, ready bool
	for {
		select {
		case <-deadline.C:
			return false, nil
		case <-ctx.Done():
			return false, nil
		case <-ticker.C:
			if err := fileio.VerifyDirectory(workspace, root); err != nil {
				return false, err
			}
			n, open, err := p.drain()
			if err != nil {
				return false, err
			}
			if open || n > 0 {
				sawWriter = true
			}
			if !open {
				if sawWriter {
					return false, nil
				}
				continue
			}
			if ready {
				if n > 0 {
					return true, nil
				}
				continue
			}
			current, err := root.Lstat("helper.log")
			if err != nil {
				if previous == nil && errors.Is(err, os.ErrNotExist) {
					continue
				}
				return false, err
			}
			if !current.Mode().IsRegular() {
				return false, errors.New("helper.log is not a regular file")
			}
			if previous == nil && current.Size() == 0 {
				continue
			}
			if previous != nil && current.Size() > previous.Size() {
				growth++
			}
			ready = growth >= 2 && n > 0
			previous = current
		}
	}
}

type fileState struct {
	size    int64
	mod     int64
	regular bool
}

func snapshotWorkspace(workspace string, root *os.Root) (map[string]fileState, error) {
	if err := fileio.VerifyDirectory(workspace, root); err != nil {
		return nil, err
	}
	out := map[string]fileState{}
	err := fs.WalkDir(root.FS(), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		info, err := root.Lstat(path)
		if err != nil {
			return err
		}
		out[path] = fileState{size: info.Size(), mod: info.ModTime().UnixNano(), regular: info.Mode().IsRegular()}
		return nil
	})
	return out, errors.Join(err, fileio.VerifyDirectory(workspace, root))
}

func workspaceStillChanging(workspace string, root *os.Root, wait time.Duration) (bool, error) {
	before, err := snapshotWorkspace(workspace, root)
	if err != nil {
		return false, err
	}
	time.Sleep(wait)
	after, err := snapshotWorkspace(workspace, root)
	if err != nil {
		return false, err
	}
	if len(before) != len(after) {
		return true, nil
	}
	for k, v := range after {
		if b, ok := before[k]; !ok || b != v {
			return true, nil
		}
	}
	return false, nil
}

func parseOutcome(captured *capture.Buffer, ctxErr, waitErr error) attemptOutcome {
	out := attemptOutcome{rawEvents: captured.Bytes()}
	var exitErr *exec.ExitError
	switch {
	case ctxErr != nil:
		out.runErr = fmt.Errorf("scenario timed out: %w", ctxErr)
	case errors.As(waitErr, &exitErr):
		out.exited = true
		out.exitCode = exitErr.ExitCode()
	case waitErr != nil:
		out.runErr = waitErr
	}
	if captured.Truncated {
		out.runErr = fmt.Errorf("adapter events truncated at %d bytes", maxCheckEvents)
	}
	out.summary, out.readErr = events.Read(bytes.NewReader(out.rawEvents))
	return out
}
