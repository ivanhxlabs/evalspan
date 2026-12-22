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
	"github.com/ivanhxlabs/evalspan/internal/fileio"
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

type externalRunner struct {
	reg        adapter.Registration
	folder     *home.Folder
	getenv     func(string) string
	scratch    string
	proxyURL   string
	caPath     string
	fakeAccess string
}

func RunExternal(ctx context.Context, reg adapter.Registration, desc adapter.Description, folder *home.Folder, getenv func(string) string) (_ Record, err error) {
	scratch, err := os.MkdirTemp("", "ac-")
	if err != nil {
		return Record{}, err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(scratch)) }()

	runner := externalRunner{
		reg:     reg,
		folder:  folder,
		getenv:  getenv,
		scratch: scratch,
		caPath:  filepath.Join(scratch, "fake-ca.pem"),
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
		spec.identity = Identity{Adapter: desc.Adapter, Harness: desc.Harness, System: CurrentSystem()}
		res, err := runner.check(ctx, spec, attempt)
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

func (r externalRunner) check(ctx context.Context, spec ScenarioSpec, attempt int) (_ ScenarioResult, err error) {
	probe, err := prepareProbe(r.scratch, spec)
	if err != nil {
		return ScenarioResult{}, err
	}
	log := &serviceLog{}
	turns := scenarioTurns(spec, probe)
	svc, err := fakemodel.Start(fakemodel.Config{
		Reply: defaultFakeReply, Turns: turns, CutOff: spec.Kind == "cut-off-output",
		RefreshDelay: 300 * time.Millisecond, Log: log,
	})
	if err != nil {
		return ScenarioResult{}, err
	}
	defer func() { err = errors.Join(err, svc.Close()) }()
	r.proxyURL = svc.ProxyURL()
	if spec.Kind != "signin-refresh" {
		r.fakeAccess = svc.AccessToken()
	}
	if err := os.WriteFile(r.caPath, svc.CAPEM, 0o600); err != nil {
		return ScenarioResult{}, err
	}
	switch spec.Kind {
	case "signin-refresh":
		return r.runRefresh(ctx, spec, attempt, svc, log)
	case "stop-with-helper":
		out, live, writingAtStop, changed, err := r.runStop(ctx, spec, attempt)
		if err != nil {
			return ScenarioResult{}, err
		}
		return evaluateStopWithHelper(spec, out, log.stats(), live, writingAtStop, changed), nil
	}
	out, err := r.runScenario(ctx, spec, attempt)
	if err != nil {
		return ScenarioResult{}, err
	}
	if err := checkProbe(probe); err != nil {
		return failScenario(spec, "private probe: %v", err), nil
	}
	stats := log.stats()
	out.interrupted = out.interrupted && stats.cutOff
	return evaluateScenario(spec, out, stats, turns), nil
}

func (r externalRunner) runRefresh(ctx context.Context, spec ScenarioSpec, attempt int, svc *fakemodel.Service, log *serviceLog) (_ ScenarioResult, err error) {
	dir := filepath.Join(r.scratch, "signin")
	if err := os.Mkdir(dir, 0o700); err != nil {
		return ScenarioResult{}, err
	}
	data, err := json.Marshal(map[string]string{"refresh_token": svc.RefreshToken()})
	if err != nil {
		return ScenarioResult{}, err
	}
	if err := os.WriteFile(filepath.Join(dir, "check-signin.json"), data, 0o600); err != nil {
		return ScenarioResult{}, err
	}
	ownLog := &serviceLog{}
	peer, err := svc.Peer(ownLog)
	if err != nil {
		return ScenarioResult{}, err
	}
	defer func() { err = errors.Join(err, peer.Close()) }()
	own := r
	own.proxyURL = peer.ProxyURL()
	var other attemptOutcome
	var ownErr error
	done := make(chan struct{})
	go func() {
		defer close(done)
		other, ownErr = own.runScenario(ctx, spec, attempt+1)
	}()
	out, err := r.runScenario(ctx, spec, attempt)
	<-done
	if err := errors.Join(err, ownErr); err != nil {
		return ScenarioResult{}, err
	}
	stats := ownLog.stats()
	if failed := checkCompleted(spec, other, stats); failed != nil {
		return *failed, nil
	}
	res := evaluateSignInRefresh(spec, out, other.started, log.stats(), stats)
	if res.Status != StatusPassed {
		return res, nil
	}
	after, err := own.runScenario(ctx, spec, attempt+2)
	if err != nil {
		return ScenarioResult{}, err
	}
	if failed := checkCompleted(spec, after, ownLog.stats()); failed != nil {
		return *failed, nil
	}
	return checkRetained(spec, stats, ownLog.stats()), nil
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
	if r.fakeAccess != "" {
		cmd.Env = append(cmd.Env, "ANTHROPIC_AUTH_TOKEN="+r.fakeAccess)
	}
	cmd.Stdin = bytes.NewReader(append(reqBytes, '\n'))
	cmd.Stderr = &capture.Buffer{Limit: maxCheckStderr}
	return cmd, nil
}

func (r externalRunner) runScenario(parent context.Context, spec ScenarioSpec, attempt int) (out attemptOutcome, err error) {
	folders, err := trial.Build(plan.Case{}, r.getenv)
	if err != nil {
		return attemptOutcome{}, err
	}
	defer func() { err = out.cleanupError(err, folders.Remove()) }()
	if spec.Kind == "signin-refresh" {
		if err := os.Symlink(filepath.Join(r.scratch, "signin"), filepath.Join(folders.Home, ".claude")); err != nil {
			return attemptOutcome{}, err
		}
	} else if err := stageProbeWorkspace(folders.Work()); err != nil {
		return attemptOutcome{}, err
	}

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
	started := time.Now()
	waitErr := cmd.Wait()
	out = parseOutcome(captured, ctx.Err(), waitErr)
	out.started = started
	if spec.Kind == "cut-off-output" {
		info, err := os.Lstat(filepath.Join(r.scratch, fmt.Sprintf("harness-output-%d", attempt)))
		if err != nil {
			return attemptOutcome{}, err
		}
		out.interrupted = info.Mode().IsRegular() && info.Size() > 0 && out.summary.Settings != nil
	}
	return out, nil
}

func (r externalRunner) runStop(parent context.Context, spec ScenarioSpec, attempt int) (outcome attemptOutcome, live bool, writingAtStop bool, changed bool, retErr error) {
	folders, err := trial.Build(plan.Case{}, r.getenv)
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
		return attemptOutcome{}, false, false, false, errors.Join(regErr, writer.Close(), reader.Close())
	}
	if startErr != nil {
		return attemptOutcome{runErr: errors.Join(fmt.Errorf("adapter %q couldn't start: %w", r.reg.Name, startErr), writer.Close(), reader.Close())}, false, false, false, nil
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

	pid := cmd.Process.Pid
	var waitErr, activityErr error
	exitedEarly := false
	select {
	case <-firstLine:
		activityCtx, activityCancel := context.WithCancel(ctx)
		activityDone := make(chan activityResult, 1)
		go func() {
			ok, err := probe.waitForWriter(activityCtx, folders.Workspace, root, 3*time.Second)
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
		if err := unix.Kill(-pid, unix.SIGTERM); err != nil {
			activityErr = errors.Join(activityErr, err)
		}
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
	deadlineErr := reader.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
	if deadlineErr != nil {
		deadlineErr = errors.Join(deadlineErr, reader.Close())
	}
	scanErr := errors.Join(deadlineErr, <-readErrCh)
	if deadlineErr == nil {
		scanErr = errors.Join(scanErr, reader.Close())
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

func (p helperProbe) writerOpen() bool {
	var pending [256]byte
	n, err := unix.Read(int(p), pending[:])
	if n > 0 {
		_, err = unix.Read(int(p), pending[:])
	}
	return errors.Is(err, unix.EAGAIN)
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
	var pulses [256]byte
	var ready bool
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
			if ready {
				return true, nil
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
			n, err := unix.Read(int(p), pulses[:])
			if err != nil && !errors.Is(err, unix.EAGAIN) {
				return false, err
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
