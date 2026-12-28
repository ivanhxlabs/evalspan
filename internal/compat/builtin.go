package compat

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/ivanhxlabs/evalspan/internal/capture"
	"github.com/ivanhxlabs/evalspan/internal/claudecode"
	"github.com/ivanhxlabs/evalspan/internal/codexcli"
	"github.com/ivanhxlabs/evalspan/internal/fakemodel"
	"github.com/ivanhxlabs/evalspan/internal/harness"
	"github.com/ivanhxlabs/evalspan/internal/pi"
	"github.com/ivanhxlabs/evalspan/internal/plan"
	"github.com/ivanhxlabs/evalspan/internal/trial"
)

func RunBuiltIn(ctx context.Context, definition harness.Spec, getenv func(string) string) (_ Record, err error) {
	scratch, err := os.MkdirTemp("", "ac-")
	if err != nil {
		return Record{}, err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(scratch)) }()

	runner := checkRunner{
		name:    definition.Name,
		builtIn: true,
		spec:    definition,
		getenv:  getenv,
		scratch: scratch,
		model:   builtInCheckModel(definition.Name),
	}
	versionWorld, err := runner.newBuiltInWorld("version", fakemodel.Config{})
	if err != nil {
		return Record{}, err
	}
	desc, err := harness.DescribeSubprocess(ctx, definition, versionWorld.getenv)
	if err := errors.Join(err, versionWorld.service.Close()); err != nil {
		return Record{}, err
	}
	if versionWorld.log.stats().refusedHosts != 0 {
		return Record{}, errors.New("version probe attempted to contact an external host")
	}
	h, err := definition.Resolve(desc.Harness.Version, getenv)
	if err != nil {
		return Record{}, err
	}
	runner.desc = desc
	runner.harness = h
	return runner.runAll(ctx)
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

func builtInExtraTools(name string, spec ScenarioSpec) []string {
	if name != claudecode.Name {
		return nil
	}
	switch spec.Tool {
	case "Agent", "MultiEdit", "NotebookEdit":
		return []string{spec.Tool}
	}
	if spec.Kind == "agent-links" {
		return []string{"Agent"}
	}
	return nil
}

func builtInRefuseTools(name string, spec ScenarioSpec) []string {
	if name != claudecode.Name {
		return nil
	}
	if spec.Kind == "recorded-refusals" {
		return []string{"Bash"}
	}
	if spec.Kind != "tool-refused" {
		return nil
	}
	switch spec.Tool {
	case "Bash", "Skill", "Agent", "NotebookEdit":
		return []string{spec.Tool}
	}
	return nil
}

const probeSkillContent = "---\nname: check-skill\ndescription: Check fixture\n---\nCheck fixture.\n"
const probeAgentsJSON = `{"verifier":{"description":"Verify the fixture","prompt":"Read check.txt","tools":["Read"]}}`

func stageBuiltInCheckSkill(folders *trial.Folders) ([]trial.StagedSkill, error) {
	skillDir := filepath.Join(folders.Root, "s", "skills", "check-skill")
	if err := os.MkdirAll(skillDir, 0o700); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(probeSkillContent), 0o600); err != nil {
		return nil, err
	}
	fileSum := sha256.Sum256([]byte(probeSkillContent))
	rec := fmt.Sprintf("SKILL.md\x000\x00%d\x00%s\n", len(probeSkillContent), hex.EncodeToString(fileSum[:]))
	treeSum := sha256.Sum256([]byte(rec))
	return []trial.StagedSkill{{
		Name:            "check-skill",
		FrontmatterName: "check-skill",
		Dir:             skillDir,
		Files:           []string{"SKILL.md"},
		SHA256:          hex.EncodeToString(treeSum[:]),
	}}, nil
}

func writeBuiltInAgentsFile(scratch string, attempt int) (string, error) {
	path := filepath.Join(scratch, fmt.Sprintf("agents-%d.json", attempt))
	if err := os.WriteFile(path, []byte(probeAgentsJSON), 0o600); err != nil {
		return "", err
	}
	return path, nil
}

func (r checkRunner) newBuiltInWorld(tag string, cfg fakemodel.Config) (*scenarioWorld, error) {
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
	w := &scenarioWorld{
		fakeHome: fakeHome,
		proxyURL: svc.ProxyURL(),
		caPath:   caPath,
		service:  svc,
		log:      log,
	}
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
	if r.harness == nil {
		return w, nil
	}
	clone := *r.harness
	clone.Getenv = w.getenv
	w.harness = &clone
	if err := w.writeSignIn(r.harness.Name, false); err != nil {
		return nil, errors.Join(err, svc.Close())
	}
	return w, nil
}

func (w *scenarioWorld) writeSignIn(adapterName string, expired bool) error {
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

func (w *scenarioWorld) writeClaudeSignIn(expired bool) error {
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

func (w *scenarioWorld) writePiSignIn(expired bool) error {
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

func (w *scenarioWorld) writeCodexSignIn(expired bool) error {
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

const helperCmd = "exec 4>helper.live; while true; do echo tick >> helper.log; printf . >&4; sleep 0.05 4>&-; done"

func scenarioTurns(spec ScenarioSpec, refusedPath string, builtInName string) [][]fakemodel.ToolRequest {
	switch spec.Kind {
	case "stop-with-helper":
		return [][]fakemodel.ToolRequest{{{ID: "toolu_helper", Name: "Bash", Input: map[string]any{"command": helperCmd}}}}
	case "tool-allowed", "tool-refused":
		refused := spec.Kind == "tool-refused"
		if refused && builtInName == claudecode.Name && spec.Tool == "NotebookEdit" {
			request := fakemodel.ToolRequest{ID: "toolu_" + spec.ID, Name: spec.Tool, Input: sampleToolInput(spec.Tool, false, "")}
			return [][]fakemodel.ToolRequest{{{ID: "toolu_read_" + spec.ID, Name: "Read", Input: map[string]any{"file_path": "check.ipynb"}}}, {request}}
		}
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
		oldStr := "a"
		if refused {
			oldStr = ""
		}
		return map[string]any{"file_path": path, "old_string": oldStr, "new_string": "b", "replace_all": false}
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

func (r checkRunner) runBuiltInRefresh(parent context.Context, w *scenarioWorld, spec ScenarioSpec, attempt int) (_ ScenarioResult, err error) {
	ownLog := &serviceLog{}
	peer, err := w.service.Peer(ownLog)
	if err != nil {
		return ScenarioResult{}, err
	}
	defer func() { err = errors.Join(err, peer.Close()) }()

	folders, err := trial.Build(plan.Case{}, w.getenv)
	if err != nil {
		return ScenarioResult{}, err
	}
	var out attemptOutcome
	defer func() { err = out.cleanupError(err, folders.Remove()) }()

	ctx, cancel := context.WithTimeout(parent, scenarioTimeout)
	defer cancel()
	cmd, _, cleanup, prepErr := r.prepareCmd(ctx, w, folders, spec, attempt, "")
	if prepErr != nil {
		return failScenario(spec, "%v", prepErr), nil
	}
	defer func() { err = out.cleanupError(err, cleanup()) }()

	if err := w.writeSignIn(r.name, true); err != nil {
		return ScenarioResult{}, err
	}

	var peerStarted time.Time
	ownErrCh := make(chan error, 1)
	go func() { ownErrCh <- w.runOwnSession(ctx, r.scratch, r.model, peer.ProxyURL(), &peerStarted) }()

	reader, writer, pipeErr := os.Pipe()
	if pipeErr != nil {
		cancel()
		return ScenarioResult{}, errors.Join(pipeErr, <-ownErrCh)
	}
	cmd.ExtraFiles = append(cmd.ExtraFiles, writer)
	captured := &capture.Buffer{Limit: maxCheckEvents}
	cmd.Stdout = captured
	if _, startErr := r.startCmd(cmd); startErr != nil {
		out = attemptOutcome{runErr: errors.Join(fmt.Errorf("adapter %q couldn't start: %w", r.name, startErr), writer.Close(), reader.Close(), <-ownErrCh)}
	} else {
		closeErr := writer.Close()
		waitErr := cmd.Wait()
		_ = unix.Kill(-cmd.Process.Pid, unix.SIGKILL)
		deadlineErr := reader.SetReadDeadline(time.Now().Add(time.Second))
		var data []byte
		var readErr error
		if deadlineErr == nil {
			data, readErr = io.ReadAll(io.LimitReader(reader, 129))
		}
		closeErr = errors.Join(closeErr, reader.Close())
		var started time.Time
		if readErr == nil && deadlineErr == nil {
			if len(data) == 0 || len(data) > 128 || data[len(data)-1] != '\n' || strings.Count(string(data), "\n") != 1 {
				readErr = errors.New("invalid harness launch observation")
			} else {
				started, readErr = time.Parse(time.RFC3339Nano, string(data[:len(data)-1]))
			}
		}
		out = parseOutcome(captured, ctx.Err(), waitErr)
		out.started = started
		out.runErr = errors.Join(out.runErr, closeErr, deadlineErr, readErr, <-ownErrCh)
	}

	stats := ownLog.stats()
	result := evaluateSignInRefresh(spec, out, peerStarted, w.log.stats(), stats)
	if result.Status != StatusPassed {
		return result, nil
	}
	if err := w.runOwnSession(ctx, r.scratch, r.model, peer.ProxyURL(), &peerStarted); err != nil {
		return failScenario(spec, "%v", err), nil
	}
	return checkRetained(spec, stats, ownLog.stats()), nil
}

func (w *scenarioWorld) runOwnSession(ctx context.Context, scratch, model, proxy string, started *time.Time) error {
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
