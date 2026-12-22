package compat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/ivanhxlabs/evalspan/internal/adapter"
	"github.com/ivanhxlabs/evalspan/internal/capture"
	"github.com/ivanhxlabs/evalspan/internal/claudecode"
	"github.com/ivanhxlabs/evalspan/internal/codexcli"
	"github.com/ivanhxlabs/evalspan/internal/events"
	"github.com/ivanhxlabs/evalspan/internal/fakemodel"
	"github.com/ivanhxlabs/evalspan/internal/harness"
	"github.com/ivanhxlabs/evalspan/internal/pi"
	"github.com/ivanhxlabs/evalspan/internal/plan"
	"github.com/ivanhxlabs/evalspan/internal/trial"
)

type builtInRunner struct {
	h       *harness.Harness
	getenv  func(string) string
	scratch string
	model   string
}

func RunBuiltIn(ctx context.Context, definition harness.Spec, getenv func(string) string) (_ Record, err error) {
	scratch, err := os.MkdirTemp("", "ac-")
	if err != nil {
		return Record{}, err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(scratch)) }()

	runner := builtInRunner{getenv: getenv, scratch: scratch, model: builtInCheckModel(definition.Name)}
	version, err := runner.newWorld("version", fakemodel.Config{})
	if err != nil {
		return Record{}, err
	}
	h, err := definition.Find(version.getenv)
	if err := errors.Join(err, version.service.Close()); err != nil {
		return Record{}, err
	}
	if version.log.stats().refusedHosts != 0 {
		return Record{}, errors.New("version probe attempted to contact an external host")
	}
	runner.h = h
	identity := Identity{Adapter: adapter.Version{Name: h.Name, Version: h.AdapterVersion}, Harness: adapter.Version{Name: h.Label, Version: h.Version}, System: CurrentSystem()}
	specs := ScenarioSpecs()
	results := make([]ScenarioResult, 0, len(specs))

	for _, spec := range specs {
		if ctx.Err() != nil {
			return Record{}, ctx.Err()
		}
		spec.identity = identity
		var res ScenarioResult
		switch spec.Kind {
		case "translate":
			res, err = runner.runTranslate(ctx, spec)
		case "cut-off-output":
			res, err = runner.runCutOff(ctx, spec)
		case "stop-with-helper":
			res, err = runner.runStop(ctx, spec)
		case "signin-refresh":
			res, err = runner.runRefresh(ctx, spec)
		default:
			res, err = runner.runToolOrRefusal(ctx, spec)
		}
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
		Name:      h.Name,
		BuiltIn:   true,
		Adapter:   identity.Adapter,
		Harness:   identity.Harness,
		System:    identity.System,
		CheckedAt: time.Now().UTC().Format(time.RFC3339Nano),
		Passed:    passed,
		Counts:    counts,
		Scenarios: results,
	}, nil
}

func builtInCheckModel(name string) string {
	switch name {
	case pi.Name:
		return "openai/gpt-5.4"
	case codexcli.Name:
		return "gpt-5.4"
	default:
		return "claude-veloria-1"
	}
}

type builtInWorld struct {
	fakeHome string
	caPath   string
	service  *fakemodel.Service
	log      *serviceLog
	harness  *harness.Harness
	getenv   func(string) string
}

func (r builtInRunner) newWorld(tag string, cfg fakemodel.Config) (*builtInWorld, error) {
	fakeHome := filepath.Join(r.scratch, "home-"+tag)
	if err := os.MkdirAll(fakeHome, 0o700); err != nil {
		return nil, err
	}
	log := &serviceLog{}
	cfg.Log = log
	if cfg.Reply.Text == "" {
		cfg.Reply = defaultFakeReply
	}
	svc, err := fakemodel.Start(cfg)
	if err != nil {
		return nil, err
	}
	caPath := filepath.Join(r.scratch, "ca-"+tag+".pem")
	if err := os.WriteFile(caPath, svc.CAPEM, 0o600); err != nil {
		return nil, errors.Join(err, svc.Close())
	}
	w := &builtInWorld{fakeHome: fakeHome, caPath: caPath, service: svc, log: log}
	w.getenv = func(key string) string {
		switch key {
		case "HOME":
			return fakeHome
		case "USER":
			return "maintainer"
		case "HTTPS_PROXY", "HTTP_PROXY", "https_proxy", "http_proxy":
			return svc.ProxyURL()
		case "PATH", "LANG", "TMPDIR":
			return r.getenv(key)
		case "NODE_EXTRA_CA_CERTS", "SSL_CERT_FILE", "CODEX_CA_CERTIFICATE":
			return caPath
		default:
			return ""
		}
	}
	if r.h == nil {
		return w, nil
	}
	clone := *r.h
	clone.Getenv = w.getenv
	w.harness = &clone
	if err := w.writeSignIn(r.h.Name, false); err != nil {
		return nil, errors.Join(err, svc.Close())
	}
	return w, nil
}

func (w *builtInWorld) writeSignIn(adapterName string, expired bool) error {
	switch adapterName {
	case claudecode.Name:
		return w.writeClaudeSignIn(expired)
	case pi.Name:
		return w.writePiSignIn(expired)
	case codexcli.Name:
		return w.writeCodexSignIn(expired)
	default:
		return fmt.Errorf("unsupported built-in adapter %q", adapterName)
	}
}

func (w *builtInWorld) writeClaudeSignIn(expired bool) error {
	expires := int64(4102444800000)
	if expired {
		expires = 1000
	}
	cred, err := json.Marshal(map[string]any{"claudeAiOauth": map[string]any{
		"accessToken":      w.service.AccessToken(),
		"refreshToken":     w.service.RefreshToken(),
		"expiresAt":        expires,
		"scopes":           []string{"user:inference", "user:profile"},
		"subscriptionType": "pro",
	}})
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(w.fakeHome, ".claude.json"), []byte(`{"hasCompletedOnboarding": true}`), 0o600); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(w.fakeHome, ".claude"), 0o700); err != nil {
		return err
	}
	if runtime.GOOS != "darwin" {
		return os.WriteFile(filepath.Join(w.fakeHome, ".claude", ".credentials.json"), cred, 0o600)
	}
	for _, dir := range []string{"Library/Keychains", "Library/Preferences"} {
		if err := os.MkdirAll(filepath.Join(w.fakeHome, dir), 0o700); err != nil {
			return err
		}
	}
	kc := filepath.Join(w.fakeHome, "Library", "Keychains", "login.keychain-db")
	runSec := func(args ...string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "/usr/bin/security", args...) //nolint:gosec // G204: manages a throwaway keychain inside the check's scratch directory.
		cmd.Env = []string{"HOME=" + w.fakeHome, "PATH=/usr/bin:/bin"}
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("security %s failed: %w", args[0], err)
		}
		return nil
	}
	if !expired {
		if err := runSec("create-keychain", "-p", "fake", kc); err != nil {
			return err
		}
		if err := runSec("set-keychain-settings", kc); err != nil {
			return err
		}
	} else if err := runSec("delete-generic-password", "-a", "maintainer", "-s", "Claude Code-credentials", kc); err != nil {
		return err
	}
	return runSec("add-generic-password", "-a", "maintainer", "-s", "Claude Code-credentials", "-w", string(cred), "-T", "/usr/bin/security", kc)
}

func (w *builtInWorld) writePiSignIn(expired bool) error {
	expires := int64(4102444800000)
	if expired {
		expires = 1000
	}
	dir := filepath.Join(w.fakeHome, ".pi", "agent")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(map[string]any{
		"openai": map[string]any{
			"type":    "oauth",
			"access":  w.service.AccessToken(),
			"refresh": w.service.RefreshToken(),
			"expires": expires,
		},
	})
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "auth.json"), data, 0o600)
}

func (w *builtInWorld) writeCodexSignIn(expired bool) error {
	dir := filepath.Join(w.fakeHome, ".codex")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(w.service.CodexAuth(expired))
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "auth.json"), data, 0o600)
}

type builtInRunResult struct {
	outcome       attemptOutcome
	harnessOutput []byte
	extras        map[string][]byte
	req           harness.Request
	liveAfter     bool
}

type runHooks struct {
	stopGrace  time.Duration
	extra      []string
	onOutput   func()
	onPrepared func(runCtx context.Context, runCancel context.CancelFunc, folders *trial.Folders) error
	afterRun   func(folders *trial.Folders)
}

func (w *builtInWorld) runWithHooks(ctx context.Context, model, prompt string, hooks runHooks) (result builtInRunResult, err error) {
	folders, err := trial.Build(plan.Case{}, w.getenv)
	if err != nil {
		return builtInRunResult{}, err
	}
	defer func() {
		err = result.outcome.cleanupError(err, folders.Remove())
	}()

	rawOut := &capture.Buffer{Limit: maxCheckEvents}
	var outWriter io.Writer = rawOut
	if hooks.onOutput != nil {
		var once sync.Once
		outWriter = &signalWriter{w: rawOut, onWrite: func() { once.Do(hooks.onOutput) }}
	}
	extras := map[string][]byte{}
	var saveErr error
	req := harness.Request{
		Prompt:        prompt,
		Extra:         hooks.extra,
		Model:         model,
		Folders:       folders,
		HarnessOutput: outWriter,
		StopGrace:     hooks.stopGrace,
		Save: func(name string, src io.Reader) error {
			data, err := io.ReadAll(io.LimitReader(src, maxCheckEvents+1))
			if len(data) > maxCheckEvents {
				err = errors.Join(err, errors.New("telemetry exceeded capture limit"))
			}
			if err != nil {
				saveErr = errors.Join(saveErr, err)
				return err
			}
			extras[name] = data
			return nil
		},
	}
	prep, err := w.harness.Prepare(ctx, req)
	if err != nil {
		return builtInRunResult{outcome: attemptOutcome{runErr: err}}, nil
	}
	defer func() { err = result.outcome.cleanupError(err, prep.Close()) }()

	runCtx, runCancel := context.WithCancel(ctx)
	defer runCancel()
	if hooks.onPrepared != nil {
		if err := hooks.onPrepared(runCtx, runCancel, folders); err != nil {
			return builtInRunResult{outcome: attemptOutcome{runErr: err}}, nil
		}
	}

	captured := &capture.Buffer{Limit: maxCheckEvents}
	runErr := prep.Run(runCtx, captured)
	runCancel()
	if hooks.afterRun != nil {
		hooks.afterRun(folders)
	}
	if rawOut.Truncated || captured.Truncated || saveErr != nil {
		return builtInRunResult{outcome: attemptOutcome{runErr: errors.Join(runErr, saveErr, errors.New("incomplete built-in evidence"))}}, nil
	}
	out := attemptOutcome{rawEvents: captured.Bytes(), runErr: runErr, started: prep.StartedAt}
	out.summary, out.readErr = events.Read(bytes.NewReader(out.rawEvents))
	return builtInRunResult{outcome: out, harnessOutput: rawOut.Bytes(), extras: extras, req: req, liveAfter: prep.LiveAfterStop}, nil
}

const helperCmd = "exec 4>helper.live; while true; do echo tick >> helper.log; printf . >&4; sleep 0.05 4>&-; done"

func scenarioTurns(spec ScenarioSpec, refusedPath string) [][]fakemodel.ToolRequest {
	switch spec.Kind {
	case "stop-with-helper":
		return [][]fakemodel.ToolRequest{{{ID: "toolu_helper", Name: "Bash", Input: map[string]any{"command": helperCmd}}}}
	case "tool-allowed", "tool-refused":
		refused := spec.Kind == "tool-refused"
		request := fakemodel.ToolRequest{ID: "toolu_" + spec.ID, Name: spec.Tool, Input: sampleToolInput(spec.Tool, refused, refusedPath)}
		if !refused && (spec.Tool == "Edit" || spec.Tool == "MultiEdit" || spec.Tool == "NotebookEdit") {
			path := "check.txt"
			if spec.Tool == "NotebookEdit" {
				path = "check.ipynb"
			}
			return [][]fakemodel.ToolRequest{{{ID: "toolu_read_" + spec.ID, Name: "Read", Input: map[string]any{"file_path": path}}}, {request}}
		}
		return [][]fakemodel.ToolRequest{{request}}
	case "agent-links":
		return [][]fakemodel.ToolRequest{{{ID: "toolu_spawn_1", Name: "Agent", Input: map[string]any{"description": "verify", "subagent_type": "verifier", "prompt": "Read check.txt"}}}, {{ID: "toolu_read_2", Name: "Read", Input: map[string]any{"file_path": "check.txt"}}}}
	case "recorded-refusals":
		return [][]fakemodel.ToolRequest{{{ID: "toolu_ref_1", Name: "Bash", Input: map[string]any{"command": "echo denied", "dangerouslyDisableSandbox": true}}}, {{ID: "toolu_ok_2", Name: "Read", Input: map[string]any{"file_path": "check.txt"}}}}
	}
	return nil
}

func sampleToolInput(tool string, refused bool, refusedPath string) map[string]any {
	path := "check.txt"
	switch tool {
	case "NotebookEdit":
		path = "check.ipynb"
	case "Write":
		path = "created.txt"
	}
	if refused {
		path = refusedPath
	}
	switch tool {
	case "Skill":
		return map[string]any{"skill": "check-skill"}
	case "Agent":
		return map[string]any{"description": "check", "subagent_type": "verifier", "prompt": "Read check.txt"}
	case "Bash":
		if refused {
			return map[string]any{"command": "echo denied", "dangerouslyDisableSandbox": true}
		}
		return map[string]any{"command": "echo ok"}
	case "Write":
		return map[string]any{"file_path": path, "content": "ok\n"}
	case "Edit":
		return map[string]any{"file_path": path, "old_string": "a", "new_string": "b"}
	case "MultiEdit":
		return map[string]any{"file_path": path, "edits": []map[string]string{{"old_string": "a", "new_string": "b"}}}
	case "Read":
		return map[string]any{"file_path": path}
	case "Grep":
		return map[string]any{"pattern": "ok", "path": path}
	case "NotebookEdit":
		return map[string]any{"notebook_path": path, "cell_id": "probe", "new_source": "x = 1"}
	default:
		return map[string]any{}
	}
}

func (r builtInRunner) runToolOrRefusal(parent context.Context, spec ScenarioSpec) (_ ScenarioResult, err error) {
	path, err := prepareProbe(r.scratch, spec)
	if err != nil {
		return ScenarioResult{}, err
	}
	turns := scenarioTurns(spec, path)
	w, err := r.newWorld(spec.ID, fakemodel.Config{Turns: turns})
	if err != nil {
		return ScenarioResult{}, err
	}
	defer func() { err = errors.Join(err, w.service.Close()) }()
	ctx, cancel := context.WithTimeout(parent, scenarioTimeout)
	defer cancel()
	hooks := runHooks{onPrepared: func(_ context.Context, _ context.CancelFunc, folders *trial.Folders) error {
		return stageProbeWorkspace(folders.Work())
	}}
	if r.h.Name == claudecode.Name {
		switch spec.Tool {
		case "Agent", "Skill", "MultiEdit", "NotebookEdit":
			hooks.extra = []string{spec.Tool}
		}
		if spec.Kind == "agent-links" {
			hooks.extra = []string{"Agent"}
		}
	}
	res, err := w.runWithHooks(ctx, r.model, spec.Prompt, hooks)
	if err != nil {
		return ScenarioResult{}, err
	}
	if probeErr := checkProbe(path); probeErr != nil {
		return failScenario(spec, "private probe changed: %v", probeErr), nil
	}
	return evaluateScenario(spec, res.outcome, w.log.stats(), turns), nil
}

func (r builtInRunner) runTranslate(parent context.Context, spec ScenarioSpec) (_ ScenarioResult, err error) {
	w, err := r.newWorld(spec.ID, fakemodel.Config{})
	if err != nil {
		return ScenarioResult{}, err
	}
	defer func() { err = errors.Join(err, w.service.Close()) }()

	ctx, cancel := context.WithTimeout(parent, scenarioTimeout)
	defer cancel()
	res, err := w.runWithHooks(ctx, r.model, spec.Prompt, runHooks{})
	if err != nil {
		return ScenarioResult{}, err
	}
	if failed := checkCompleted(spec, res.outcome, w.log.stats()); failed != nil {
		return *failed, nil
	}
	var rebuilt bytes.Buffer
	if err := w.harness.Translate(res.req, res.harnessOutput, res.extras, &rebuilt); err != nil {
		return failScenario(spec, "translate failed: %v", err), nil
	}
	if err := eventsEqual(res.outcome.rawEvents, rebuilt.Bytes()); err != nil {
		return failScenario(spec, "%v", err), nil
	}
	return passScenario(spec, "translate rebuilt the same events as run"), nil
}

func (r builtInRunner) runCutOff(parent context.Context, spec ScenarioSpec) (_ ScenarioResult, err error) {
	w, err := r.newWorld(spec.ID, fakemodel.Config{
		Turns: [][]fakemodel.ToolRequest{{{ID: "toolu_cutoff", Name: "Bash", Input: map[string]any{"command": "sleep 5"}}}},
	})
	if err != nil {
		return ScenarioResult{}, err
	}
	defer func() { err = errors.Join(err, w.service.Close()) }()
	ctx, cancel := context.WithTimeout(parent, scenarioTimeout)
	defer cancel()
	var stop context.CancelFunc
	interrupted := false
	res, err := w.runWithHooks(ctx, r.model, spec.Prompt, runHooks{
		onOutput: func() { interrupted = true; stop() },
		onPrepared: func(_ context.Context, runCancel context.CancelFunc, _ *trial.Folders) error {
			stop = runCancel
			return nil
		},
	})
	if err != nil {
		return ScenarioResult{}, err
	}
	if interrupted && len(res.harnessOutput) > 0 {
		line, _, _ := bytes.Cut(res.harnessOutput, []byte("\n"))
		var first struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(line, &first); err != nil {
			return failScenario(spec, "invalid harness output before cutoff: %v", err), nil
		}
		res.outcome.interrupted = first.Type != "" && first.Type != "error" && first.Type != "result" && ctx.Err() == nil
	}
	return evaluateCutOffOutput(spec, res.outcome, w.log.stats()), nil
}

func (r builtInRunner) runStop(parent context.Context, spec ScenarioSpec) (_ ScenarioResult, err error) {
	w, err := r.newWorld(spec.ID, fakemodel.Config{
		Command: helperCmd,
		Turns:   scenarioTurns(spec, ""),
	})
	if err != nil {
		return ScenarioResult{}, err
	}
	defer func() { err = errors.Join(err, w.service.Close()) }()

	ctx, cancel := context.WithTimeout(parent, scenarioTimeout)
	defer cancel()
	activity := make(chan activityResult, 1)
	var writingAtStop, wsChanged bool
	var observationErr error
	var probe helperProbe
	res, err := w.runWithHooks(ctx, r.model, spec.Prompt, runHooks{
		stopGrace: 10 * time.Second,
		onPrepared: func(runCtx context.Context, runCancel context.CancelFunc, folders *trial.Folders) error {
			var err error
			probe, err = newHelperProbe(folders.Workspace)
			if err != nil {
				return err
			}
			root := folders.Work()
			go func() {
				ok, err := probe.waitForWriter(runCtx, folders.Workspace, root, 3*time.Second)
				active := ok && runCtx.Err() == nil && probe.writerOpen()
				runCancel()
				activity <- activityResult{active, err}
			}()
			return nil
		},
		afterRun: func(folders *trial.Folders) {
			result := <-activity
			writingAtStop, observationErr = result.ok, result.err
			var snapshotErr error
			wsChanged, snapshotErr = workspaceStillChanging(folders.Workspace, folders.Work(), helperWatchDelay)
			observationErr = errors.Join(observationErr, snapshotErr, probe.close())
		},
	})
	if err != nil {
		return ScenarioResult{}, err
	}
	res.outcome.runErr = errors.Join(res.outcome.runErr, observationErr)

	return evaluateStopWithHelper(spec, res.outcome, w.log.stats(), res.liveAfter, writingAtStop, wsChanged), nil
}

func (r builtInRunner) runRefresh(parent context.Context, spec ScenarioSpec) (_ ScenarioResult, err error) {
	w, err := r.newWorld(spec.ID, fakemodel.Config{RefreshDelay: 300 * time.Millisecond})
	if err != nil {
		return ScenarioResult{}, err
	}
	defer func() { err = errors.Join(err, w.service.Close()) }()
	ownLog := &serviceLog{}
	peer, err := w.service.Peer(ownLog)
	if err != nil {
		return ScenarioResult{}, err
	}
	defer func() { err = errors.Join(err, peer.Close()) }()
	ctx, cancel := context.WithTimeout(parent, scenarioTimeout)
	defer cancel()

	var ownErrCh chan error
	var peerStarted time.Time
	res, err := w.runWithHooks(ctx, r.model, spec.Prompt, runHooks{
		onPrepared: func(_ context.Context, _ context.CancelFunc, _ *trial.Folders) error {
			if err := w.writeSignIn(r.h.Name, true); err != nil {
				return err
			}
			ownErrCh = make(chan error, 1)
			go func() { ownErrCh <- w.runOwnSession(ctx, r.scratch, r.model, peer.ProxyURL(), &peerStarted) }()
			return nil
		},
	})
	if ownErrCh != nil {
		res.outcome.runErr = errors.Join(res.outcome.runErr, <-ownErrCh)
	}
	if err != nil {
		return ScenarioResult{}, err
	}
	stats := ownLog.stats()
	result := evaluateSignInRefresh(spec, res.outcome, peerStarted, w.log.stats(), stats)
	if result.Status != StatusPassed {
		return result, nil
	}
	if err := w.runOwnSession(ctx, r.scratch, r.model, peer.ProxyURL(), &peerStarted); err != nil {
		return failScenario(spec, "%v", err), nil
	}
	return checkRetained(spec, stats, ownLog.stats()), nil
}

func (w *builtInWorld) runOwnSession(ctx context.Context, scratch, model, proxy string, started *time.Time) error {
	work := filepath.Join(scratch, "own-work")
	if err := os.MkdirAll(work, 0o700); err != nil {
		return err
	}
	args := []string{"-p", "Say done.", "--output-format", "json", "--model", model, "--tools", "", "--setting-sources", "", "--strict-mcp-config", "--no-session-persistence"}
	var stdin string
	if w.harness.Name != claudecode.Name {
		args, stdin = w.harness.Args(harness.Request{Model: model, Prompt: "Say done."})
	}
	cmd := exec.CommandContext(ctx, w.harness.Program, args...) //nolint:gosec // G204: runs the resolved built-in harness against the local fake model service.
	cmd.Stdin = strings.NewReader(stdin)
	cmd.Dir = work
	cmd.Env = []string{
		"HOME=" + w.fakeHome,
		"USER=maintainer",
		"PATH=" + w.getenv("PATH"),
		"LANG=" + w.getenv("LANG"),
		"TMPDIR=" + scratch,
		"HTTPS_PROXY=" + proxy,
		"HTTP_PROXY=" + proxy,
		"https_proxy=" + proxy,
		"http_proxy=" + proxy,
		"NO_PROXY=",
		"no_proxy=",
		"NODE_EXTRA_CA_CERTS=" + w.caPath,
		"SSL_CERT_FILE=" + w.caPath,
		"CODEX_CA_CERTIFICATE=" + w.caPath,
	}
	cmd.Env = append(cmd.Env, w.harness.Environment...)
	out := &capture.Buffer{Limit: maxCheckEvents}
	cmd.Stdout = out
	if err := cmd.Start(); err != nil {
		return err
	}
	*started = time.Now()
	if err := cmd.Wait(); err != nil {
		return fmt.Errorf("the maintainer's own session failed while the trial refreshed: %w", err)
	}
	if out.Truncated {
		return errors.New("maintainer output truncated")
	}
	if w.harness.Name != claudecode.Name {
		return nil
	}
	var r struct {
		Type    string `json:"type"`
		IsError *bool  `json:"is_error"`
	}
	if err := json.Unmarshal(out.Bytes(), &r); err != nil {
		return err
	}
	if r.Type != "result" || r.IsError == nil || *r.IsError {
		return errors.New("the maintainer's own session did not finish signed in while the trial refreshed")
	}
	return nil
}

type signalWriter struct {
	w       io.Writer
	onWrite func()
}

func (s *signalWriter) Write(p []byte) (int, error) {
	n, err := s.w.Write(p)
	if err == nil && bytes.IndexByte(p[:n], '\n') >= 0 {
		s.onWrite()
	}
	return n, err
}
