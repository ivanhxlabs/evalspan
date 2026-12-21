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

var defaultFakeReply = fakemodel.Reply{Text: "Port Amsel", InputTokens: 5, OutputTokens: 3}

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
	authorizedModel int
	acceptedRefresh int
	rejectedRefresh int
	refusedHosts    int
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
	rawEvents []byte
	summary   events.Summary
	readErr   error
	runErr    error
	exitCode  int
	exited    bool
	truncated bool
}

type externalRunner struct {
	reg      adapter.Registration
	folder   *home.Folder
	getenv   func(string) string
	scratch  string
	proxyURL string
	caPath   string
}

func RunExternal(ctx context.Context, reg adapter.Registration, desc adapter.Description, folder *home.Folder, getenv func(string) string) (Record, error) {
	scratch, err := os.MkdirTemp("", "ac-")
	if err != nil {
		return Record{}, err
	}
	defer func() { _ = os.RemoveAll(scratch) }()

	log := &serviceLog{}
	svc, err := fakemodel.Start(fakemodel.Config{Reply: defaultFakeReply, Log: log})
	if err != nil {
		return Record{}, err
	}
	defer func() { _ = svc.Close() }()

	caPath := filepath.Join(scratch, "fake-ca.pem")
	if err := os.WriteFile(caPath, svc.CAPEM, 0o600); err != nil {
		return Record{}, err
	}

	runner := externalRunner{
		reg:      reg,
		folder:   folder,
		getenv:   getenv,
		scratch:  scratch,
		proxyURL: svc.ProxyURL(),
		caPath:   caPath,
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
			res, err := runner.runRefresh(ctx, spec, attempt)
			if err != nil {
				return Record{}, err
			}
			results = append(results, res)
		case "stop-with-helper":
			offset := log.mark()
			out, liveAfter, hadActivity, wsChanged, err := runner.runStop(ctx, spec, attempt)
			if err != nil {
				return Record{}, err
			}
			results = append(results, evaluateStopWithHelper(spec, out, log.since(offset), liveAfter, hadActivity, wsChanged))
		default:
			offset := log.mark()
			out, err := runner.runScenario(ctx, spec, attempt)
			if err != nil {
				return Record{}, err
			}
			results = append(results, evaluateScenario(spec, out, log.since(offset)))
		}
	}
	if ctx.Err() != nil {
		return Record{}, ctx.Err()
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

func (r externalRunner) runRefresh(ctx context.Context, spec ScenarioSpec, attempt int) (ScenarioResult, error) {
	log := &serviceLog{}
	svc, err := fakemodel.Start(fakemodel.Config{
		Reply:        defaultFakeReply,
		RefreshDelay: 50 * time.Millisecond,
		Log:          log,
	})
	if err != nil {
		return ScenarioResult{}, err
	}
	defer func() { _ = svc.Close() }()

	caPath := filepath.Join(r.scratch, "refresh-ca.pem")
	if err := os.WriteFile(caPath, svc.CAPEM, 0o600); err != nil {
		return ScenarioResult{}, err
	}
	refreshRunner := r
	refreshRunner.proxyURL = svc.ProxyURL()
	refreshRunner.caPath = caPath
	out, err := refreshRunner.runScenario(ctx, spec, attempt)
	if err != nil {
		return ScenarioResult{}, err
	}
	return evaluateSignInRefresh(spec, out, log.since(0), 1, nil), nil
}

func (r externalRunner) prepareCmd(ctx context.Context, folders *trial.Folders, spec ScenarioSpec, attempt int) (*exec.Cmd, error) {
	outPath := filepath.Join(r.scratch, fmt.Sprintf("harness-output-%d", attempt))
	if err := os.WriteFile(outPath, nil, 0o600); err != nil {
		return nil, err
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
		return nil, err
	}
	cmd := adapter.Command(ctx, r.reg, func(key string) string {
		switch key {
		case "HOME":
			return folders.Home
		case "TMPDIR":
			return folders.Root
		default:
			return r.getenv(key)
		}
	}, "run")
	cmd.Env = append(cmd.Env,
		"HTTPS_PROXY="+r.proxyURL,
		"HTTP_PROXY="+r.proxyURL,
		"https_proxy="+r.proxyURL,
		"http_proxy="+r.proxyURL,
		"NO_PROXY=",
		"no_proxy=",
		"NODE_EXTRA_CA_CERTS="+r.caPath,
		"SSL_CERT_FILE="+r.caPath,
		"CODEX_CA_CERTIFICATE="+r.caPath,
	)
	cmd.Stdin = bytes.NewReader(append(reqBytes, '\n'))
	cmd.Stderr = &capture.Buffer{Limit: maxCheckStderr}
	return cmd, nil
}

func (r externalRunner) runScenario(parent context.Context, spec ScenarioSpec, attempt int) (attemptOutcome, error) {
	folders, err := trial.Build(plan.Case{}, r.getenv)
	if err != nil {
		return attemptOutcome{}, err
	}
	defer func() { _ = folders.Remove() }()

	ctx, cancel := context.WithTimeout(parent, scenarioTimeout)
	defer cancel()
	cmd, err := r.prepareCmd(ctx, folders, spec, attempt)
	if err != nil {
		return attemptOutcome{}, err
	}
	captured := &capture.Buffer{Limit: maxCheckEvents}
	cmd.Stdout = captured

	regErr, startErr := adapter.StartRegistered(r.folder, r.reg, cmd)
	if regErr != nil {
		return attemptOutcome{}, regErr
	}
	if startErr != nil {
		return attemptOutcome{runErr: fmt.Errorf("adapter %q couldn't start: %w", r.reg.Name, startErr)}, nil
	}
	waitErr := cmd.Wait()
	return parseOutcome(captured, ctx.Err(), waitErr), nil
}

func (r externalRunner) runStop(parent context.Context, spec ScenarioSpec, attempt int) (attemptOutcome, bool, bool, bool, error) {
	folders, err := trial.Build(plan.Case{}, r.getenv)
	if err != nil {
		return attemptOutcome{}, false, false, false, err
	}
	defer func() { _ = folders.Remove() }()

	ctx, cancel := context.WithTimeout(parent, scenarioTimeout)
	defer cancel()
	cmd, err := r.prepareCmd(ctx, folders, spec, attempt)
	if err != nil {
		return attemptOutcome{}, false, false, false, err
	}
	cmd.SysProcAttr = &unix.SysProcAttr{Setpgid: true}

	reader, writer, err := os.Pipe()
	if err != nil {
		return attemptOutcome{}, false, false, false, err
	}
	cmd.Stdout = writer

	regErr, startErr := adapter.StartRegistered(r.folder, r.reg, cmd)
	if regErr != nil {
		_ = writer.Close()
		_ = reader.Close()
		return attemptOutcome{}, false, false, false, regErr
	}
	if startErr != nil {
		_ = writer.Close()
		_ = reader.Close()
		return attemptOutcome{runErr: fmt.Errorf("adapter %q couldn't start: %w", r.reg.Name, startErr)}, false, false, false, nil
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
		hadActivity = waitForWorkspaceActivity(ctx, folders.Workspace, 3*time.Second)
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
	out := parseOutcome(captured, ctx.Err(), waitErr)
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

func parseOutcome(captured *capture.Buffer, ctxErr, waitErr error) attemptOutcome {
	out := attemptOutcome{rawEvents: captured.Bytes(), truncated: captured.Truncated}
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
