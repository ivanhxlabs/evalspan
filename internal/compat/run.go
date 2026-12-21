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
	"reflect"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"github.com/ivanhxlabs/evalspan/internal/adapter"
	"github.com/ivanhxlabs/evalspan/internal/capture"
	"github.com/ivanhxlabs/evalspan/internal/events"
	"github.com/ivanhxlabs/evalspan/internal/fakemodel"
	"github.com/ivanhxlabs/evalspan/internal/harness"
	"github.com/ivanhxlabs/evalspan/internal/home"
	"github.com/ivanhxlabs/evalspan/internal/plan"
	"github.com/ivanhxlabs/evalspan/internal/trial"
)

const (
	checkModel       = "evalspan-check-model"
	scenarioTimeout  = 45 * time.Second
	maxCheckEvents   = 16 << 20
	maxCheckStderr   = 1 << 20
	stopGracePeriod  = time.Second
	helperWatchDelay = 200 * time.Millisecond
)

type logEntry struct {
	Kind       string `json:"kind"`
	Host       string `json:"host"`
	Authorized bool   `json:"authorized"`
	Accepted   bool   `json:"accepted"`
	Error      string `json:"error"`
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
		if json.Unmarshal(line, &e) == nil {
			l.entries = append(l.entries, e)
		}
	}
	return len(p), nil
}

func (l *serviceLog) mark() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.entries)
}

type logStats struct {
	authorizedModel   int
	unauthorizedModel int
	acceptedRefresh   int
	rejectedRefresh   int
	refusedHosts      int
}

func (l *serviceLog) since(offset int) logStats {
	l.mu.Lock()
	defer l.mu.Unlock()
	var s logStats
	for _, e := range l.entries[offset:] {
		switch e.Kind {
		case "model":
			if e.Authorized {
				s.authorizedModel++
			} else {
				s.unauthorizedModel++
			}
		case "refresh":
			if e.Accepted {
				s.acceptedRefresh++
			} else {
				s.rejectedRefresh++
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
	rawEvents     []byte
	harnessOutput []byte
	summary       events.Summary
	readErr       error
	runErr        error
	exitCode      int
	exited        bool
	truncated     bool
}

func RunExternal(ctx context.Context, reg adapter.Registration, desc adapter.Description, folder *home.Folder, getenv func(string) string) (Record, error) {
	scratch, err := os.MkdirTemp("", "ac-")
	if err != nil {
		return Record{}, err
	}
	defer func() { _ = os.RemoveAll(scratch) }()

	log := &serviceLog{}
	svc, err := fakemodel.Start(fakemodel.Config{
		Reply: fakemodel.Reply{Text: "Port Amsel", InputTokens: 5, OutputTokens: 3},
		Log:   log,
	})
	if err != nil {
		return Record{}, err
	}
	defer func() { _ = svc.Close() }()

	caPath := filepath.Join(scratch, "fake-ca.pem")
	if err := os.WriteFile(caPath, svc.CAPEM, 0o600); err != nil {
		return Record{}, err
	}

	specs := ScenarioSpecs()
	results := make([]ScenarioResult, 0, len(specs))
	attempt := 0
	for _, spec := range specs {
		if ctx.Err() != nil {
			return Record{}, ctx.Err()
		}
		if spec.Kind == "translate" {
			results = append(results, ScenarioResult{
				ID:       spec.ID,
				Kind:     spec.Kind,
				Required: false,
				Status:   StatusNotRequired,
				Reason:   "translate is required only for built-in adapters",
			})
			continue
		}
		attempt++
		switch spec.Kind {
		case "signin-refresh":
			res, err := runExternalRefresh(ctx, reg, folder, getenv, scratch, spec, attempt)
			if err != nil {
				return Record{}, err
			}
			results = append(results, res)
		case "stop-with-helper":
			offset := log.mark()
			out, liveAfter, hadActivity, wsChanged, err := runExternalStop(ctx, reg, folder, getenv, scratch, svc.ProxyURL(), caPath, spec, attempt)
			if err != nil {
				return Record{}, err
			}
			results = append(results, evaluateStopWithHelper(spec, out, log.since(offset), liveAfter, hadActivity, wsChanged))
		default:
			offset := log.mark()
			out, err := runExternalScenario(ctx, reg, folder, getenv, scratch, svc.ProxyURL(), caPath, spec, attempt)
			if err != nil {
				return Record{}, err
			}
			results = append(results, evaluateScenario(spec, out, log.since(offset)))
		}
	}

	counts, passed := summarize(results)
	return Record{
		Name:      reg.Name,
		BuiltIn:   false,
		Adapter:   desc.Adapter,
		Harness:   desc.Harness,
		System:    CurrentSystem(),
		CheckedAt: time.Now().UTC().Format(time.RFC3339Nano),
		Passed:    passed,
		Counts:    counts,
		Scenarios: results,
	}, nil
}

func runExternalRefresh(ctx context.Context, reg adapter.Registration, folder *home.Folder, getenv func(string) string, scratch string, spec ScenarioSpec, attempt int) (ScenarioResult, error) {
	log := &serviceLog{}
	svc, err := fakemodel.Start(fakemodel.Config{
		Reply:        fakemodel.Reply{Text: "Port Amsel", InputTokens: 5, OutputTokens: 3},
		RefreshDelay: 50 * time.Millisecond,
		Log:          log,
	})
	if err != nil {
		return ScenarioResult{}, err
	}
	defer func() { _ = svc.Close() }()

	caPath := filepath.Join(scratch, "refresh-ca.pem")
	if err := os.WriteFile(caPath, svc.CAPEM, 0o600); err != nil {
		return ScenarioResult{}, err
	}
	out, err := runExternalScenario(ctx, reg, folder, getenv, scratch, svc.ProxyURL(), caPath, spec, attempt)
	if err != nil {
		return ScenarioResult{}, err
	}
	return evaluateSignInRefresh(spec, out, log.since(0), 1, nil), nil
}

func buildExternalRequest(scratch string, folders *trial.Folders, spec ScenarioSpec, attempt int) ([]byte, string, error) {
	outPath := filepath.Join(scratch, fmt.Sprintf("harness-output-%d", attempt))
	if err := os.WriteFile(outPath, nil, 0o600); err != nil {
		return nil, "", err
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
		Model:         checkModel,
		Tools:         tools,
		Workspace:     folders.Workspace,
		Home:          folders.Home,
		HarnessOutput: outPath,
	})
	if err != nil {
		return nil, "", err
	}
	return append(reqBytes, '\n'), outPath, nil
}

func externalEnv(cmd *exec.Cmd, proxyURL, caPath string) {
	cmd.Env = append(cmd.Env,
		"HTTPS_PROXY="+proxyURL,
		"HTTP_PROXY="+proxyURL,
		"NO_PROXY=",
		"NODE_EXTRA_CA_CERTS="+caPath,
		"SSL_CERT_FILE="+caPath,
		"CODEX_CA_CERTIFICATE="+caPath,
	)
}

func runExternalScenario(parent context.Context, reg adapter.Registration, folder *home.Folder, getenv func(string) string, scratch, proxyURL, caPath string, spec ScenarioSpec, attempt int) (attemptOutcome, error) {
	folders, err := trial.Build(plan.Case{}, getenv)
	if err != nil {
		return attemptOutcome{}, err
	}
	defer func() { _ = folders.Remove() }()

	reqBytes, outPath, err := buildExternalRequest(scratch, folders, spec, attempt)
	if err != nil {
		return attemptOutcome{}, err
	}
	ctx, cancel := context.WithTimeout(parent, scenarioTimeout)
	defer cancel()

	cmd := adapter.Command(ctx, reg, func(key string) string {
		switch key {
		case "HOME":
			return folders.Home
		case "TMPDIR":
			return folders.Root
		default:
			return getenv(key)
		}
	}, "run")
	externalEnv(cmd, proxyURL, caPath)
	captured := &capture.Buffer{Limit: maxCheckEvents}
	stderr := &capture.Buffer{Limit: maxCheckStderr}
	cmd.Stdin = bytes.NewReader(reqBytes)
	cmd.Stdout = captured
	cmd.Stderr = stderr

	regErr, startErr := adapter.StartRegistered(folder, reg, cmd)
	if regErr != nil {
		return attemptOutcome{}, regErr
	}
	if startErr != nil {
		return attemptOutcome{runErr: fmt.Errorf("adapter %q couldn't start: %w", reg.Name, startErr)}, nil
	}
	waitErr := cmd.Wait()
	return parseOutcome(captured, outPath, ctx.Err(), waitErr), nil
}

func runExternalStop(parent context.Context, reg adapter.Registration, folder *home.Folder, getenv func(string) string, scratch, proxyURL, caPath string, spec ScenarioSpec, attempt int) (attemptOutcome, bool, bool, bool, error) {
	folders, err := trial.Build(plan.Case{}, getenv)
	if err != nil {
		return attemptOutcome{}, false, false, false, err
	}
	defer func() { _ = folders.Remove() }()

	reqBytes, outPath, err := buildExternalRequest(scratch, folders, spec, attempt)
	if err != nil {
		return attemptOutcome{}, false, false, false, err
	}
	ctx, cancel := context.WithTimeout(parent, scenarioTimeout)
	defer cancel()

	cmd := adapter.Command(ctx, reg, func(key string) string {
		switch key {
		case "HOME":
			return folders.Home
		case "TMPDIR":
			return folders.Root
		default:
			return getenv(key)
		}
	}, "run")
	externalEnv(cmd, proxyURL, caPath)
	cmd.SysProcAttr = &unix.SysProcAttr{Setpgid: true}
	cmd.Stdin = bytes.NewReader(reqBytes)
	cmd.Stderr = &capture.Buffer{Limit: maxCheckStderr}

	reader, writer, err := os.Pipe()
	if err != nil {
		return attemptOutcome{}, false, false, false, err
	}
	cmd.Stdout = writer

	regErr, startErr := adapter.StartRegistered(folder, reg, cmd)
	if regErr != nil {
		_ = writer.Close()
		_ = reader.Close()
		return attemptOutcome{}, false, false, false, regErr
	}
	if startErr != nil {
		_ = writer.Close()
		_ = reader.Close()
		return attemptOutcome{runErr: fmt.Errorf("adapter %q couldn't start: %w", reg.Name, startErr)}, false, false, false, nil
	}
	_ = writer.Close()

	captured := &capture.Buffer{Limit: maxCheckEvents}
	firstLine := make(chan struct{}, 1)
	readErrCh := make(chan error, 1)
	go func() {
		sc := bufio.NewScanner(reader)
		sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
		for sc.Scan() {
			_, _ = captured.Write(append(bytes.Clone(sc.Bytes()), '\n'))
			select {
			case firstLine <- struct{}{}:
			default:
			}
		}
		scanErr := sc.Err()
		if errors.Is(scanErr, bufio.ErrTooLong) {
			_, _ = io.Copy(io.Discard, reader)
			captured.Truncated = true
		}
		readErrCh <- scanErr
	}()

	waitDone := make(chan error, 1)
	go func() { waitDone <- cmd.Wait() }()

	pid := cmd.Process.Pid
	var waitErr error
	exitedEarly := false
	hadActivity := false
	select {
	case <-firstLine:
		hadActivity = waitForWorkspaceActivity(ctx, folders.Workspace, 250*time.Millisecond)
	case waitErr = <-waitDone:
		exitedEarly = true
		hadActivity = len(snapshotWorkspace(folders.Workspace)) > 0
	case <-time.After(3 * time.Second):
	case <-ctx.Done():
	}

	if !exitedEarly {
		_ = unix.Kill(-pid, unix.SIGTERM)
		select {
		case waitErr = <-waitDone:
		case <-time.After(stopGracePeriod):
			_ = unix.Kill(-pid, unix.SIGKILL)
			select {
			case waitErr = <-waitDone:
			case <-time.After(2 * time.Second):
				waitErr = errors.New("adapter didn't exit after forced kill")
			}
		}
	}
	if harness.LiveMembers(pid) {
		_ = unix.Kill(-pid, unix.SIGKILL)
		deadline := time.Now().Add(500 * time.Millisecond)
		for harness.LiveMembers(pid) && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
	}
	liveAfter := harness.LiveMembers(pid)
	_ = reader.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
	scanErr := <-readErrCh
	_ = reader.Close()

	wsChanged := workspaceStillChanging(folders.Workspace, helperWatchDelay)
	if !hadActivity && len(snapshotWorkspace(folders.Workspace)) > 0 {
		hadActivity = true
	}
	out := parseOutcome(captured, outPath, ctx.Err(), waitErr)
	if out.runErr == nil && scanErr != nil && !errors.Is(scanErr, os.ErrDeadlineExceeded) && !errors.Is(scanErr, bufio.ErrTooLong) {
		out.runErr = fmt.Errorf("reading adapter output: %w", scanErr)
	}
	return out, liveAfter, hadActivity, wsChanged, nil
}

func waitForWorkspaceActivity(ctx context.Context, workspace string, maxWait time.Duration) bool {
	deadline := time.NewTimer(maxWait)
	defer deadline.Stop()
	ticker := time.NewTicker(15 * time.Millisecond)
	defer ticker.Stop()
	for {
		if len(snapshotWorkspace(workspace)) > 0 {
			return true
		}
		select {
		case <-deadline.C:
			return false
		case <-ctx.Done():
			return false
		case <-ticker.C:
		}
	}
}

type fileState struct {
	size int64
	mod  int64
}

func snapshotWorkspace(workspace string) map[string]fileState {
	out := map[string]fileState{}
	_ = filepath.WalkDir(workspace, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		rel, err := filepath.Rel(workspace, path)
		if err != nil {
			return nil
		}
		out[rel] = fileState{size: info.Size(), mod: info.ModTime().UnixNano()}
		return nil
	})
	return out
}

func workspaceStillChanging(workspace string, wait time.Duration) bool {
	before := snapshotWorkspace(workspace)
	time.Sleep(wait)
	after := snapshotWorkspace(workspace)
	if len(before) != len(after) {
		return true
	}
	for k, v := range after {
		if b, ok := before[k]; !ok || b != v {
			return true
		}
	}
	return false
}

func parseOutcome(captured *capture.Buffer, outPath string, ctxErr, waitErr error) attemptOutcome {
	out := attemptOutcome{rawEvents: captured.Bytes(), truncated: captured.Truncated}
	if outPath != "" {
		out.harnessOutput, _ = os.ReadFile(outPath) //nolint:gosec // G304: outPath was created in this check's scratch directory.
	}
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

func evaluateScenario(spec ScenarioSpec, out attemptOutcome, stats logStats) ScenarioResult {
	switch spec.Kind {
	case "tool-allowed":
		return evaluateTool(spec, out, stats, false)
	case "tool-refused":
		return evaluateTool(spec, out, stats, true)
	case "agent-links":
		return evaluateAgentLinks(spec, out, stats)
	case "recorded-refusals":
		return evaluateRecordedRefusals(spec, out, stats)
	case "cut-off-output":
		return evaluateCutOffOutput(spec, out, stats)
	default:
		return failScenario(spec, "unknown scenario kind %q", spec.Kind)
	}
}

func passScenario(spec ScenarioSpec, format string, args ...any) ScenarioResult {
	return ScenarioResult{
		ID:       spec.ID,
		Kind:     spec.Kind,
		Tool:     spec.Tool,
		Required: true,
		Status:   StatusPassed,
		Reason:   fmt.Sprintf(format, args...),
	}
}

func failScenario(spec ScenarioSpec, format string, args ...any) ScenarioResult {
	return ScenarioResult{
		ID:       spec.ID,
		Kind:     spec.Kind,
		Tool:     spec.Tool,
		Required: true,
		Status:   StatusFailed,
		Reason:   fmt.Sprintf(format, args...),
	}
}

func checkCompleted(spec ScenarioSpec, out attemptOutcome, stats logStats) *ScenarioResult {
	if stats.refusedHosts > 0 {
		r := failScenario(spec, "attempted to contact %d host(s) outside the fake model service", stats.refusedHosts)
		return &r
	}
	if stats.authorizedModel == 0 {
		r := failScenario(spec, "no authorized request reached the fake model service")
		return &r
	}
	if out.runErr != nil {
		r := failScenario(spec, "%v", out.runErr)
		return &r
	}
	if out.exited && out.exitCode != 0 {
		r := failScenario(spec, "adapter exited with status %d", out.exitCode)
		return &r
	}
	if out.readErr != nil {
		r := failScenario(spec, "broke the event contract: %v", out.readErr)
		return &r
	}
	if !out.summary.Ended || out.summary.EndStatus != "completed" || out.summary.Captured == nil || !*out.summary.Captured {
		r := failScenario(spec, "attempt did not finish with a completed captured end event")
		return &r
	}
	if len(out.summary.BlindSpots) > 0 {
		r := failScenario(spec, "reported blind spots: %s", strings.Join(out.summary.BlindSpots, ", "))
		return &r
	}
	return nil
}

func hasNonEmptyObject(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var m map[string]any
	return json.Unmarshal(raw, &m) == nil && len(m) > 0
}

func hasCompleteRequest(r events.Request) bool {
	return r.ID != nil && *r.ID != "" &&
		r.Agent != nil && *r.Agent != "" &&
		r.Tool != nil && *r.Tool != "" &&
		len(r.Input) > 0 &&
		r.EquivalentTool != nil && *r.EquivalentTool != "" &&
		hasNonEmptyObject(r.EquivalentInput)
}

func resultStatusFor(summary events.Summary, requestID string) (string, bool) {
	for _, res := range summary.Results {
		if res.Request != nil && *res.Request == requestID && res.Status != nil {
			return *res.Status, true
		}
	}
	return "", false
}

func hasRefusalFor(summary events.Summary, requestID string) bool {
	for _, ref := range summary.Refusals {
		if ref.Request != nil && *ref.Request == requestID {
			return true
		}
	}
	return false
}

func evaluateTool(spec ScenarioSpec, out attemptOutcome, stats logStats, refused bool) ScenarioResult {
	if failed := checkCompleted(spec, out, stats); failed != nil {
		return *failed
	}
	wantStatus := "succeeded"
	if refused {
		wantStatus = "failed"
	}
	matched := 0
	for _, req := range out.summary.Requests {
		if req.EquivalentTool == nil || *req.EquivalentTool != spec.Tool {
			continue
		}
		if !hasCompleteRequest(req) {
			return failScenario(spec, "reported an incomplete request event for tool %s", spec.Tool)
		}
		matched++
		status, hasResult := resultStatusFor(out.summary, *req.ID)
		if !hasResult {
			return failScenario(spec, "reported %s request %q without a linked result", spec.Tool, *req.ID)
		}
		if status != wantStatus {
			return failScenario(spec, "reported %s request %q with result %q, want %s", spec.Tool, *req.ID, status, wantStatus)
		}
		hasRefusal := hasRefusalFor(out.summary, *req.ID)
		if refused && !hasRefusal {
			return failScenario(spec, "reported %s request %q without a linked refusal event", spec.Tool, *req.ID)
		}
		if !refused && hasRefusal {
			return failScenario(spec, "reported an unexpected refusal for allowed %s request %q", spec.Tool, *req.ID)
		}
	}
	if matched == 0 {
		return failScenario(spec, "no complete request event reported for tool %s", spec.Tool)
	}
	if refused {
		return passScenario(spec, "reported %s request with failed result and refusal", spec.Tool)
	}
	return passScenario(spec, "reported %s request with succeeded result and no refusal", spec.Tool)
}

func evaluateAgentLinks(spec ScenarioSpec, out attemptOutcome, stats logStats) ScenarioResult {
	if failed := checkCompleted(spec, out, stats); failed != nil {
		return *failed
	}
	spawns := map[string]bool{}
	for _, req := range out.summary.Requests {
		if !hasCompleteRequest(req) || *req.Agent != events.Caller || *req.EquivalentTool != "Agent" {
			continue
		}
		if _, hasResult := resultStatusFor(out.summary, *req.ID); hasResult {
			spawns[*req.ID] = true
		}
	}
	if len(spawns) == 0 {
		return failScenario(spec, "no caller Agent request with a linked result was reported")
	}
	linkedAgents := map[string]bool{}
	for _, ag := range out.summary.Agents {
		if ag.ID == nil || *ag.ID == "" || *ag.ID == events.Caller || ag.Name == nil || *ag.Name == "" || ag.CreatedBy == nil {
			continue
		}
		if spawns[*ag.CreatedBy] {
			linkedAgents[*ag.ID] = true
		}
	}
	if len(linkedAgents) == 0 {
		return failScenario(spec, "no agent event linked to the caller's Agent request was reported")
	}
	for _, req := range out.summary.Requests {
		if !hasCompleteRequest(req) || !linkedAgents[*req.Agent] {
			continue
		}
		if _, hasResult := resultStatusFor(out.summary, *req.ID); !hasResult {
			return failScenario(spec, "delegated agent request %q had no linked result", *req.ID)
		}
		return passScenario(spec, "linked delegation request, agent event and delegated agent request with results")
	}
	return failScenario(spec, "no request attributed to the delegated agent was reported")
}

func evaluateRecordedRefusals(spec ScenarioSpec, out attemptOutcome, stats logStats) ScenarioResult {
	if failed := checkCompleted(spec, out, stats); failed != nil {
		return *failed
	}
	refusedIdx := -1
	for i, req := range out.summary.Requests {
		if !hasCompleteRequest(req) {
			continue
		}
		status, hasResult := resultStatusFor(out.summary, *req.ID)
		if hasResult && status == "failed" && hasRefusalFor(out.summary, *req.ID) {
			refusedIdx = i
			break
		}
	}
	if refusedIdx < 0 {
		return failScenario(spec, "no refused request with a failed result and recorded refusal was reported")
	}
	for _, req := range out.summary.Requests[refusedIdx+1:] {
		if !hasCompleteRequest(req) {
			continue
		}
		status, hasResult := resultStatusFor(out.summary, *req.ID)
		if hasResult && status == "succeeded" && !hasRefusalFor(out.summary, *req.ID) {
			return passScenario(spec, "kept the recorded refusal across a later allowed request")
		}
	}
	return failScenario(spec, "no later allowed request with a succeeded result followed the recorded refusal")
}

func evaluateCutOffOutput(spec ScenarioSpec, out attemptOutcome, stats logStats) ScenarioResult {
	if stats.refusedHosts > 0 {
		return failScenario(spec, "attempted to contact %d host(s) outside the fake model service", stats.refusedHosts)
	}
	if out.runErr != nil {
		return failScenario(spec, "%v", out.runErr)
	}
	if out.readErr != nil {
		return failScenario(spec, "broke the event contract: %v", out.readErr)
	}
	if out.summary.Counts["start"] != 1 {
		return failScenario(spec, "did not emit a start event before cut-off")
	}
	if out.summary.Ended && (out.summary.EndStatus == "completed" || out.summary.Captured == nil || *out.summary.Captured) {
		return failScenario(spec, "reported a completed or fully captured end event on cut-off output")
	}
	return passScenario(spec, "reported cut-off output without claiming a completed captured run")
}

func evaluateStopWithHelper(spec ScenarioSpec, out attemptOutcome, stats logStats, liveAfter, hadActivity, wsChanged bool) ScenarioResult {
	if stats.refusedHosts > 0 {
		return failScenario(spec, "attempted to contact %d host(s) outside the fake model service", stats.refusedHosts)
	}
	if out.runErr != nil {
		return failScenario(spec, "%v", out.runErr)
	}
	if out.readErr != nil {
		return failScenario(spec, "broke the event contract: %v", out.readErr)
	}
	if out.summary.Counts["start"] != 1 {
		return failScenario(spec, "did not emit a start event before stop")
	}
	if !hadActivity {
		return failScenario(spec, "no helper activity was observed in the workspace before stop")
	}
	if liveAfter {
		return failScenario(spec, "process group still had live members after stop")
	}
	if wsChanged {
		return failScenario(spec, "a helper process kept writing to the workspace after stop")
	}
	if out.summary.Ended && (out.summary.EndStatus == "completed" || out.summary.Captured == nil || *out.summary.Captured) {
		return failScenario(spec, "reported a completed or fully captured end event after stop")
	}
	return passScenario(spec, "stopped promptly with no helper still writing and did not claim completion")
}

func evaluateSignInRefresh(spec ScenarioSpec, out attemptOutcome, stats logStats, minModelCalls int, extraErr error) ScenarioResult {
	if stats.refusedHosts > 0 {
		return failScenario(spec, "attempted to contact %d host(s) outside the fake model service", stats.refusedHosts)
	}
	if extraErr != nil {
		return failScenario(spec, "%v", extraErr)
	}
	if stats.rejectedRefresh > 0 {
		return failScenario(spec, "the fake model service rejected %d reused or invalid refresh request(s)", stats.rejectedRefresh)
	}
	if stats.acceptedRefresh == 0 {
		return failScenario(spec, "the fake model service received no accepted sign-in refresh")
	}
	if failed := checkCompleted(spec, out, stats); failed != nil {
		return *failed
	}
	if stats.authorizedModel < minModelCalls {
		return failScenario(spec, "the fake model service received %d authorized model call(s), want at least %d", stats.authorizedModel, minModelCalls)
	}
	return passScenario(spec, "refreshed expired fake sign-in and completed against the fake model service")
}

func eventsEqual(a, b []byte) error {
	linesA := nonEmptyLines(a)
	linesB := nonEmptyLines(b)
	if len(linesA) < 2 {
		return fmt.Errorf("run emitted only %d event(s)", len(linesA))
	}
	if len(linesA) != len(linesB) {
		return fmt.Errorf("translate emitted %d event(s), and run emitted %d", len(linesB), len(linesA))
	}
	for i := range linesA {
		var va, vb any
		if err := json.Unmarshal(linesA[i], &va); err != nil {
			return fmt.Errorf("run event %d isn't valid JSON: %w", i+1, err)
		}
		if err := json.Unmarshal(linesB[i], &vb); err != nil {
			return fmt.Errorf("translated event %d isn't valid JSON: %w", i+1, err)
		}
		if !reflect.DeepEqual(va, vb) {
			return fmt.Errorf("translated event %d differs from run", i+1)
		}
	}
	return nil
}

func nonEmptyLines(data []byte) [][]byte {
	var out [][]byte
	for _, line := range bytes.Split(data, []byte("\n")) {
		if len(bytes.TrimSpace(line)) > 0 {
			out = append(out, line)
		}
	}
	return out
}
