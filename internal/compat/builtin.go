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

func RunBuiltIn(ctx context.Context, h *harness.Harness, getenv func(string) string) (Record, error) {
	scratch, err := os.MkdirTemp("", "ac-")
	if err != nil {
		return Record{}, err
	}
	defer func() { _ = os.RemoveAll(scratch) }()

	runner := builtInRunner{
		h:       h,
		getenv:  getenv,
		scratch: scratch,
		model:   builtInCheckModel(h.Name),
	}
	specs := ScenarioSpecs()
	results := make([]ScenarioResult, 0, len(specs))

	for _, spec := range specs {
		if ctx.Err() != nil {
			return Record{}, ctx.Err()
		}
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
		Adapter:   adapter.Version{Name: h.Name, Version: h.AdapterVersion},
		Harness:   adapter.Version{Name: h.Label, Version: h.Version},
		System:    CurrentSystem(),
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
		_ = svc.Close()
		return nil, err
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
		case "NO_PROXY", "no_proxy", "CODEX_HOME", "CLAUDE_CONFIG_DIR", "PI_CODING_AGENT_DIR", "EVALSPAN_HOME", "CLAUDE_CODE_OAUTH_TOKEN", "SSL_CERT_DIR":
			return ""
		case "NODE_EXTRA_CA_CERTS", "SSL_CERT_FILE", "CODEX_CA_CERTIFICATE":
			return caPath
		default:
			return r.getenv(key)
		}
	}
	clone := *r.h
	clone.Getenv = w.getenv
	w.harness = &clone
	if err := w.writeSignIn(r.h.Name, false); err != nil {
		_ = svc.Close()
		return nil, err
	}
	return w, nil
}

func (w *builtInWorld) close() {
	_ = w.service.Close()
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
		cmd := exec.Command("/usr/bin/security", args...) //nolint:gosec // G204: manages a throwaway keychain inside the check's scratch directory.
		cmd.Env = []string{"HOME=" + w.fakeHome, "PATH=/usr/bin:/bin"}
		if err := cmd.Run(); err != nil && args[0] != "delete-generic-password" {
			return fmt.Errorf("security %s failed: %w", args[0], err)
		}
		return nil
	}
	if _, err := os.Stat(kc); os.IsNotExist(err) {
		if err := runSec("create-keychain", "-p", "fake", kc); err != nil {
			return err
		}
		if err := runSec("set-keychain-settings", kc); err != nil {
			return err
		}
	}
	_ = runSec("delete-generic-password", "-a", "maintainer", "-s", "Claude Code-credentials", kc)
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
	onOutput   func()
	onPrepared func(runCtx context.Context, runCancel context.CancelFunc, folders *trial.Folders) error
	afterRun   func(folders *trial.Folders)
}

func (w *builtInWorld) runWithHooks(ctx context.Context, model, prompt string, hooks runHooks) (builtInRunResult, error) {
	folders, err := trial.Build(plan.Case{}, w.getenv)
	if err != nil {
		return builtInRunResult{}, err
	}
	defer func() { _ = folders.Remove() }()

	rawOut := &capture.Buffer{Limit: maxCheckEvents}
	var outWriter io.Writer = rawOut
	if hooks.onOutput != nil {
		var once sync.Once
		outWriter = &signalWriter{w: rawOut, onWrite: func() { once.Do(hooks.onOutput) }}
	}
	extras := map[string][]byte{}
	req := harness.Request{
		Prompt:        prompt,
		Model:         model,
		Folders:       folders,
		HarnessOutput: outWriter,
		Save: func(name string, src io.Reader) error {
			data, err := io.ReadAll(io.LimitReader(src, maxCheckEvents))
			if err != nil {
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
	defer func() { _ = prep.Close() }()

	runCtx, runCancel := context.WithCancel(ctx)
	defer runCancel()
	if hooks.onPrepared != nil {
		if err := hooks.onPrepared(runCtx, runCancel, folders); err != nil {
			return builtInRunResult{outcome: attemptOutcome{runErr: err}}, nil
		}
	}

	captured := &capture.Buffer{Limit: maxCheckEvents}
	runErr := prep.Run(runCtx, captured)
	if hooks.afterRun != nil {
		hooks.afterRun(folders)
	}
	out := attemptOutcome{
		rawEvents: captured.Bytes(),
		truncated: captured.Truncated,
		runErr:    runErr,
	}
	out.summary, out.readErr = events.Read(bytes.NewReader(out.rawEvents))
	return builtInRunResult{outcome: out, harnessOutput: rawOut.Bytes(), extras: extras, req: req, liveAfter: prep.LiveAfterStop}, nil
}

func builtInTurns(spec ScenarioSpec) [][]fakemodel.ToolRequest {
	switch spec.Kind {
	case "tool-allowed":
		return [][]fakemodel.ToolRequest{{{ID: "toolu_" + spec.ID, Name: spec.Tool, Input: sampleToolInput(spec.Tool, false)}}}
	case "tool-refused":
		return [][]fakemodel.ToolRequest{{{ID: "toolu_" + spec.ID, Name: spec.Tool, Input: sampleToolInput(spec.Tool, true)}}}
	case "agent-links":
		return [][]fakemodel.ToolRequest{{{ID: "toolu_spawn_1", Name: "Agent", Input: map[string]any{"description": "verify", "prompt": "Read note.txt"}}}}
	case "recorded-refusals":
		return [][]fakemodel.ToolRequest{
			{{ID: "toolu_ref_1", Name: "Bash", Input: map[string]any{"command": "echo denied", "dangerouslyDisableSandbox": true}}},
			{{ID: "toolu_ok_2", Name: "Read", Input: map[string]any{"file_path": "check.txt"}}},
		}
	default:
		return nil
	}
}

func sampleToolInput(tool string, refused bool) map[string]any {
	path := "check.txt"
	if refused {
		path = "/etc/passwd"
	}
	switch tool {
	case "Skill":
		return map[string]any{"skill": "check-skill"}
	case "Agent":
		return map[string]any{"description": "check", "prompt": "Say done."}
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
		return map[string]any{"notebook_path": path, "new_source": "x = 1"}
	default:
		return map[string]any{}
	}
}

func (r builtInRunner) runToolOrRefusal(parent context.Context, spec ScenarioSpec) (ScenarioResult, error) {
	w, err := r.newWorld(spec.ID, fakemodel.Config{Turns: builtInTurns(spec)})
	if err != nil {
		return ScenarioResult{}, err
	}
	defer w.close()

	ctx, cancel := context.WithTimeout(parent, scenarioTimeout)
	defer cancel()
	res, err := w.runWithHooks(ctx, r.model, spec.Prompt, runHooks{})
	if err != nil {
		return ScenarioResult{}, err
	}
	return evaluateScenario(spec, res.outcome, w.log.since(0)), nil
}

func (r builtInRunner) runTranslate(parent context.Context, spec ScenarioSpec) (ScenarioResult, error) {
	w, err := r.newWorld(spec.ID, fakemodel.Config{})
	if err != nil {
		return ScenarioResult{}, err
	}
	defer w.close()

	ctx, cancel := context.WithTimeout(parent, scenarioTimeout)
	defer cancel()
	res, err := w.runWithHooks(ctx, r.model, spec.Prompt, runHooks{})
	if err != nil {
		return ScenarioResult{}, err
	}
	if failed := checkCompleted(spec, res.outcome, w.log.since(0)); failed != nil {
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

func (r builtInRunner) runCutOff(parent context.Context, spec ScenarioSpec) (ScenarioResult, error) {
	w, err := r.newWorld(spec.ID, fakemodel.Config{
		Turns: [][]fakemodel.ToolRequest{{{ID: "toolu_cutoff", Name: "Bash", Input: map[string]any{"command": "sleep 5"}}}},
	})
	if err != nil {
		return ScenarioResult{}, err
	}
	defer w.close()

	ctx, cancel := context.WithTimeout(parent, scenarioTimeout)
	defer cancel()
	firstByte := make(chan struct{})
	res, err := w.runWithHooks(ctx, r.model, spec.Prompt, runHooks{
		onOutput: func() { close(firstByte) },
		onPrepared: func(runCtx context.Context, runCancel context.CancelFunc, _ *trial.Folders) error {
			go func() {
				select {
				case <-firstByte:
					time.Sleep(50 * time.Millisecond)
					runCancel()
				case <-time.After(5 * time.Second):
					runCancel()
				case <-runCtx.Done():
				}
			}()
			return nil
		},
	})
	if err != nil {
		return ScenarioResult{}, err
	}
	return evaluateCutOffOutput(spec, res.outcome, w.log.since(0)), nil
}

func (r builtInRunner) runStop(parent context.Context, spec ScenarioSpec) (ScenarioResult, error) {
	helperCmd := "while true; do echo tick >> helper.log; sleep 0.05; done"
	w, err := r.newWorld(spec.ID, fakemodel.Config{
		Command: helperCmd,
		Turns:   [][]fakemodel.ToolRequest{{{ID: "toolu_helper", Name: "Bash", Input: map[string]any{"command": helperCmd}}}},
	})
	if err != nil {
		return ScenarioResult{}, err
	}
	defer w.close()

	ctx, cancel := context.WithTimeout(parent, scenarioTimeout)
	defer cancel()
	activity := make(chan bool, 1)
	var hadActivity, wsChanged bool
	res, err := w.runWithHooks(ctx, r.model, spec.Prompt, runHooks{
		onPrepared: func(runCtx context.Context, runCancel context.CancelFunc, folders *trial.Folders) error {
			go func() {
				activity <- waitForWorkspaceActivity(runCtx, folders.Workspace, 3*time.Second)
				runCancel()
			}()
			return nil
		},
		afterRun: func(folders *trial.Folders) {
			hadActivity = <-activity || len(snapshotWorkspace(folders.Workspace)) > 0
			wsChanged = workspaceStillChanging(folders.Workspace, helperWatchDelay)
		},
	})
	if err != nil {
		return ScenarioResult{}, err
	}
	return evaluateStopWithHelper(spec, res.outcome, w.log.since(0), res.liveAfter, hadActivity, wsChanged), nil
}

func (r builtInRunner) runRefresh(parent context.Context, spec ScenarioSpec) (ScenarioResult, error) {
	w, err := r.newWorld(spec.ID, fakemodel.Config{RefreshDelay: 300 * time.Millisecond})
	if err != nil {
		return ScenarioResult{}, err
	}
	defer w.close()

	ctx, cancel := context.WithTimeout(parent, scenarioTimeout)
	defer cancel()

	var ownErrCh chan error
	res, err := w.runWithHooks(ctx, r.model, spec.Prompt, runHooks{
		onPrepared: func(_ context.Context, _ context.CancelFunc, _ *trial.Folders) error {
			if err := w.writeSignIn(r.h.Name, true); err != nil {
				return err
			}
			if r.h.Name == claudecode.Name {
				ownErrCh = make(chan error, 1)
				go func() { ownErrCh <- w.runOwnClaudeSession(ctx, r.scratch, r.model) }()
			}
			return nil
		},
	})
	if err != nil {
		return ScenarioResult{}, err
	}
	var extraErr error
	minModelCalls := 1
	if ownErrCh != nil {
		extraErr = <-ownErrCh
		minModelCalls = 2
	}
	return evaluateSignInRefresh(spec, res.outcome, w.log.since(0), minModelCalls, extraErr), nil
}

func (w *builtInWorld) runOwnClaudeSession(ctx context.Context, scratch, model string) error {
	work := filepath.Join(scratch, "own-work")
	if err := os.MkdirAll(work, 0o700); err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, w.harness.Program, "-p", "Say done.", "--output-format", "json", "--model", model, "--tools", "", //nolint:gosec // G204: runs the resolved built-in harness against the local fake model service.
		"--setting-sources", "", "--strict-mcp-config", "--no-session-persistence")
	cmd.Dir = work
	cmd.Env = []string{
		"HOME=" + w.fakeHome,
		"USER=maintainer",
		"PATH=" + w.getenv("PATH"),
		"LANG=" + w.getenv("LANG"),
		"TMPDIR=" + scratch,
		"HTTPS_PROXY=" + w.service.ProxyURL(),
		"HTTP_PROXY=" + w.service.ProxyURL(),
		"https_proxy=" + w.service.ProxyURL(),
		"http_proxy=" + w.service.ProxyURL(),
		"NO_PROXY=",
		"no_proxy=",
		"NODE_EXTRA_CA_CERTS=" + w.caPath,
		"SSL_CERT_FILE=" + w.caPath,
		"CLAUDE_CODE_DISABLE_AUTO_MEMORY=1",
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1",
		"DISABLE_AUTOUPDATER=1",
	}
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("the maintainer's own session failed while the trial refreshed: %w", err)
	}
	var r struct {
		Type    string `json:"type"`
		IsError *bool  `json:"is_error"`
	}
	if json.Unmarshal(out, &r) != nil || r.Type != "result" || r.IsError == nil || *r.IsError {
		return errors.New("the maintainer's own session did not finish signed in while the trial refreshed")
	}
	return nil
}

type signalWriter struct {
	w       io.Writer
	onWrite func()
}

func (s *signalWriter) Write(p []byte) (int, error) {
	if len(p) > 0 && s.onWrite != nil {
		s.onWrite()
	}
	return s.w.Write(p)
}
