package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/ivanhxlabs/evalspan/internal/fileio"
	"github.com/ivanhxlabs/evalspan/internal/strictjson"
)

type fixture struct {
	Describe json.RawMessage `json:"describe"`
	Run      *runFixture     `json:"run"`
	Runs     []matchedRun    `json:"runs"`
}

type matchedRun struct {
	When runMatch `json:"when"`
	runFixture
}

type runMatch struct {
	Case       *string `json:"case"`
	Trial      *int    `json:"trial"`
	Model      *string `json:"model"`
	Effort     *string `json:"effort"`
	SkillCount *int    `json:"skillCount"`
}

type runFixture struct {
	HarnessOutput               string            `json:"harnessOutput"`
	Events                      []json.RawMessage `json:"events"`
	Exit                        int               `json:"exit"`
	Stderr                      string            `json:"stderr"`
	ReplaceOutputWithLinkTo     string            `json:"replaceOutputWithLinkTo"`
	ReplaceOutputWithHardLinkTo string            `json:"replaceOutputWithHardLinkTo"`
	HardLinkLaunchLogTo         string            `json:"hardLinkLaunchLogTo"`
	RecordWorkspaceTo           string            `json:"recordWorkspaceTo"`
	RecordSkillsTo              string            `json:"recordSkillsTo"`
	RecordAgentsTo              string            `json:"recordAgentsTo"`
	ReplaceWorkspaceWithLinkTo  string            `json:"replaceWorkspaceWithLinkTo"`
	WriteFiles                  map[string]string `json:"writeFiles"`
	FakeModel                   string            `json:"fakeModel"`
	Helper                      *helperFixture    `json:"helper"`
	DelayMS                     int               `json:"delayMs"`
}

type helperFixture struct {
	File     string `json:"file"`
	Detached bool   `json:"detached"`
	HoldMS   int    `json:"holdMs"`
}

type runRequest struct {
	Case          string         `json:"case"`
	Trial         int            `json:"trial"`
	Model         string         `json:"model"`
	Effort        string         `json:"effort"`
	Skills        []requestSkill `json:"skills"`
	Agents        []requestAgent `json:"agents"`
	HarnessOutput string         `json:"harnessOutput"`
	Workspace     string         `json:"workspace"`
}

type requestAgent struct {
	Name            string   `json:"name"`
	FrontmatterName string   `json:"frontmatterName"`
	Path            string   `json:"path"`
	Allow           []string `json:"allow"`
	SHA256          string   `json:"sha256"`
}

type requestSkill struct {
	Name   string   `json:"name"`
	Path   string   `json:"path"`
	Use    string   `json:"use"`
	Files  []string `json:"files"`
	SHA256 string   `json:"sha256"`
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("scripted-adapter", flag.ContinueOnError)
	flags.SetOutput(stderr)
	fixturePath := flags.String("fixture", "", "JSON fixture to replay")
	logPath := flags.String("log", "", "file that records each launch")
	requestsPath := flags.String("requests", "", "file that records each run request")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if flags.NArg() != 1 {
		diagnosticln(stderr, "expected one command: describe or run")
		return 2
	}
	command := flags.Arg(0)

	if *logPath != "" {
		if err := appendLine(*logPath, command); err != nil {
			diagnosticln(stderr, err)
			return 1
		}
	}
	if *fixturePath == "" {
		diagnosticln(stderr, "--fixture is required")
		return 2
	}
	fx, err := readFixture(*fixturePath)
	if err != nil {
		diagnosticln(stderr, err)
		return 2
	}

	switch command {
	case "describe":
		if fx.Describe == nil {
			diagnosticln(stderr, "the fixture has no describe")
			return 1
		}
		if _, err := stdout.Write(append(fx.Describe, '\n')); err != nil {
			return 1
		}
		return 0
	case "run":
		return replay(fx, *requestsPath, stdin, stdout, stderr)
	default:
		diagnosticln(stderr, fmt.Sprintf("unknown command %q", command))
		return 2
	}
}

func diagnosticln(stderr io.Writer, args ...any) {
	fmt.Fprintln(stderr, append([]any{"scripted-adapter:"}, args...)...) //nolint:errcheck // Best effort: a diagnostic failure must not mask the original error.
}

func readFixture(path string) (fixture, error) {
	data, err := os.ReadFile(path) //nolint:gosec // G304: the test harness names the fixture file on the command line.
	if err != nil {
		return fixture{}, fmt.Errorf("read fixture: %w", err)
	}
	var fx fixture
	if err := strictjson.Decode(data, &fx); err != nil {
		return fixture{}, fmt.Errorf("fixture %s: %w", path, err)
	}
	return fx, nil
}

func appendLine(path, line string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600) //nolint:gosec // G304: the test harness names the launch and request logs on the command line.
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintln(f, line); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func recordAndWriteWorkspace(run *runFixture, workspace string) error {
	if run.RecordWorkspaceTo == "" && len(run.WriteFiles) == 0 {
		return nil
	}
	if workspace == "" {
		return errors.New("the request names no workspace")
	}
	root, err := os.OpenRoot(workspace)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	if err := fileio.VerifyDirectory(workspace, root); err != nil {
		return err
	}
	if run.RecordWorkspaceTo != "" {
		seen := map[string]string{}
		err := fs.WalkDir(root.FS(), ".", func(path string, d fs.DirEntry, err error) error {
			if err != nil || !d.Type().IsRegular() {
				return err
			}
			file, err := fileio.OpenRegular(root, path)
			if err != nil {
				return err
			}
			data, err := io.ReadAll(file)
			if err := errors.Join(err, file.Close()); err != nil {
				return err
			}
			seen[path] = string(data)
			return nil
		})
		if err != nil {
			return err
		}
		record, err := json.Marshal(map[string]any{"workspace": workspace, "home": os.Getenv("HOME"), "files": seen})
		if err != nil {
			return err
		}
		if err := os.WriteFile(run.RecordWorkspaceTo, record, 0o600); err != nil {
			return err
		}
	}
	keys := slices.SortedFunc(maps.Keys(run.WriteFiles), func(a, b string) int {
		removeA, removeB := strings.HasPrefix(a, "remove:"), strings.HasPrefix(b, "remove:")
		switch {
		case removeA && !removeB:
			return -1
		case removeB && !removeA:
			return 1
		case removeA:
			return strings.Compare(b, a)
		default:
			return strings.Compare(a, b)
		}
	})
	for _, rel := range keys {
		content := run.WriteFiles[rel]
		kind, target, found := strings.Cut(rel, ":")
		if !found {
			kind, target = "file", rel
		}
		if err := root.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return err
		}
		switch kind {
		case "link":
			err = root.Symlink(content, target)
		case "unreadable":
			err = root.Mkdir(target, 0o000)
		case "remove":
			err = root.Remove(target)
		case "bytes":
			err = writeBytes(root, target, content)
		default:
			err = root.WriteFile(target, []byte(content), 0o600)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func recordSkills(run *runFixture, skills []requestSkill) error {
	if run.RecordSkillsTo == "" {
		return nil
	}
	type recordedSkill struct {
		Name   string            `json:"name"`
		Path   string            `json:"path"`
		Use    string            `json:"use,omitempty"`
		SHA256 string            `json:"sha256"`
		Files  map[string]string `json:"files"`
	}
	out := make([]recordedSkill, 0, len(skills))
	for _, s := range skills {
		files := map[string]string{}
		if s.Path != "" {
			root, err := os.OpenRoot(s.Path)
			if err != nil {
				return err
			}
			err = fs.WalkDir(root.FS(), ".", func(path string, d fs.DirEntry, err error) error {
				if err != nil || !d.Type().IsRegular() {
					return err
				}
				f, err := fileio.OpenRegular(root, path)
				if err != nil {
					return err
				}
				data, err := io.ReadAll(f)
				if err := errors.Join(err, f.Close()); err != nil {
					return err
				}
				files[path] = string(data)
				return nil
			})
			if closeErr := errors.Join(err, root.Close()); closeErr != nil {
				return closeErr
			}
		}
		out = append(out, recordedSkill{Name: s.Name, Path: s.Path, Use: s.Use, SHA256: s.SHA256, Files: files})
	}
	data, err := json.Marshal(out)
	if err != nil {
		return err
	}
	return os.WriteFile(run.RecordSkillsTo, data, 0o600)
}

func recordAgents(run *runFixture, agents []requestAgent) error {
	if run.RecordAgentsTo == "" {
		return nil
	}
	type recordedAgent struct {
		Name            string   `json:"name"`
		FrontmatterName string   `json:"frontmatterName,omitempty"`
		Path            string   `json:"path"`
		Allow           []string `json:"allow"`
		SHA256          string   `json:"sha256"`
		Content         string   `json:"content"`
	}
	out := make([]recordedAgent, 0, len(agents))
	for _, a := range agents {
		content := ""
		if a.Path != "" {
			root, err := os.OpenRoot(filepath.Dir(a.Path))
			if err != nil {
				return err
			}
			f, err := fileio.OpenRegular(root, filepath.Base(a.Path))
			if err != nil {
				_ = root.Close()
				return err
			}
			data, readErr := io.ReadAll(f)
			if closeErr := errors.Join(readErr, f.Close(), root.Close()); closeErr != nil {
				return closeErr
			}
			content = string(data)
		}
		out = append(out, recordedAgent{
			Name:            a.Name,
			FrontmatterName: a.FrontmatterName,
			Path:            a.Path,
			Allow:           a.Allow,
			SHA256:          a.SHA256,
			Content:         content,
		})
	}
	data, err := json.Marshal(out)
	if err != nil {
		return err
	}
	return os.WriteFile(run.RecordAgentsTo, data, 0o600)
}

func writeBytes(root *os.Root, target, size string) error {
	n, err := strconv.ParseInt(size, 10, 64)
	if err != nil {
		return fmt.Errorf("bytes:%s: %w", target, err)
	}
	if n < 0 {
		return fmt.Errorf("bytes:%s: byte count must not be negative: %d", target, n)
	}
	f, err := root.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = io.CopyN(f, zeros{}, n)
	return errors.Join(err, f.Close())
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

func (m runMatch) matches(req runRequest) bool {
	return (m.Case == nil || *m.Case == req.Case) &&
		(m.Trial == nil || *m.Trial == req.Trial) &&
		(m.Model == nil || *m.Model == req.Model) &&
		(m.Effort == nil || *m.Effort == req.Effort) &&
		(m.SkillCount == nil || *m.SkillCount == len(req.Skills))
}

func selectRun(fx fixture, req runRequest) *runFixture {
	for i := range fx.Runs {
		if fx.Runs[i].When.matches(req) {
			return &fx.Runs[i].runFixture
		}
	}
	return fx.Run
}

func replay(fx fixture, requestsPath string, stdin io.Reader, stdout, stderr io.Writer) int {
	data, err := io.ReadAll(stdin)
	if err != nil {
		diagnosticln(stderr, "read request:", err)
		return 1
	}
	if requestsPath != "" {
		if err := appendLine(requestsPath, strings.TrimRight(string(data), "\n")); err != nil {
			diagnosticln(stderr, err)
			return 1
		}
	}
	var req runRequest
	if err := json.Unmarshal(data, &req); err != nil {
		diagnosticln(stderr, "stdin isn't one JSON request:", err)
		return 1
	}
	run := selectRun(fx, req)
	if run == nil {
		diagnosticln(stderr, "the fixture has no run")
		return 1
	}
	if req.HarnessOutput == "" {
		diagnosticln(stderr, "the request names no harness output path")
		return 1
	}
	if _, err := io.WriteString(stderr, run.Stderr); err != nil {
		return 1
	}
	if err := recordAndWriteWorkspace(run, req.Workspace); err != nil {
		diagnosticln(stderr, err)
		return 1
	}
	if err := recordSkills(run, req.Skills); err != nil {
		diagnosticln(stderr, err)
		return 1
	}
	if err := recordAgents(run, req.Agents); err != nil {
		diagnosticln(stderr, err)
		return 1
	}
	if target := run.ReplaceWorkspaceWithLinkTo; target != "" {
		if err := os.Rename(req.Workspace, req.Workspace+".original"); err != nil {
			diagnosticln(stderr, err)
			return 1
		}
		if err := os.Symlink(target, req.Workspace); err != nil {
			diagnosticln(stderr, err)
			return 1
		}
	}
	if run.HardLinkLaunchLogTo != "" {
		launches := filepath.Join(filepath.Dir(filepath.Dir(filepath.Dir(req.HarnessOutput))), "launches.jsonl")
		if err := os.Remove(launches); err != nil {
			diagnosticln(stderr, err)
			return 1
		}
		if err := os.Link(run.HardLinkLaunchLogTo, launches); err != nil {
			diagnosticln(stderr, err)
			return 1
		}
	}
	if run.ReplaceOutputWithLinkTo != "" || run.ReplaceOutputWithHardLinkTo != "" {
		if err := os.Remove(req.HarnessOutput); err != nil {
			diagnosticln(stderr, err)
			return 1
		}
		link, target := os.Symlink, run.ReplaceOutputWithLinkTo
		if run.ReplaceOutputWithHardLinkTo != "" {
			link, target = os.Link, run.ReplaceOutputWithHardLinkTo
		}
		if err := link(target, req.HarnessOutput); err != nil {
			diagnosticln(stderr, err)
			return 1
		}
	} else if err := os.WriteFile(req.HarnessOutput, []byte(run.HarnessOutput), 0o600); err != nil {
		diagnosticln(stderr, "write harness output:", err)
		return 1
	}
	if run.FakeModel != "" {
		if err := callFakeModel(run, req.Model); err != nil {
			diagnosticln(stderr, "fake model:", err)
			return 1
		}
	}
	if run.Helper != nil {
		return runWithHelper(run, req.Workspace, stdout, stderr)
	}
	if run.DelayMS > 0 {
		time.Sleep(time.Duration(run.DelayMS) * time.Millisecond)
	}
	for _, ev := range run.Events {
		if err := writeEventLine(stdout, ev); err != nil {
			diagnosticln(stderr, err)
			return 1
		}
	}
	return run.Exit
}

func writeEventLine(stdout io.Writer, ev json.RawMessage) error {
	var line []byte
	if ev[0] == '"' {
		var verbatim string
		if err := json.Unmarshal(ev, &verbatim); err != nil {
			return fmt.Errorf("decode event line: %w", err)
		}
		line = []byte(verbatim)
	} else {
		var compact bytes.Buffer
		if err := json.Compact(&compact, ev); err != nil {
			return err
		}
		line = compact.Bytes()
	}
	_, err := stdout.Write(append(line, '\n'))
	return err
}

func runWithHelper(run *runFixture, workspace string, stdout, stderr io.Writer) int {
	if len(run.Events) > 0 {
		if err := writeEventLine(stdout, run.Events[0]); err != nil {
			diagnosticln(stderr, err)
			return 1
		}
	}
	root, err := os.OpenRoot(workspace)
	if err != nil {
		diagnosticln(stderr, "open helper workspace:", err)
		return 1
	}
	defer func() { _ = root.Close() }()
	if err := fileio.VerifyDirectory(workspace, root); err != nil {
		diagnosticln(stderr, err)
		return 1
	}
	file, err := root.OpenFile(run.Helper.File, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		diagnosticln(stderr, "open helper file:", err)
		return 1
	}
	defer func() { _ = file.Close() }()
	pulse, err := root.OpenFile("helper.live", os.O_WRONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		diagnosticln(stderr, "open helper probe:", err)
		return 1
	}
	cmd := exec.Command("/bin/sh", "-c", `i=0; while [ $i -lt 80 ]; do echo tick >&3; printf . >&4; i=$((i+1)); sleep 0.025 4>&-; done`)
	cmd.ExtraFiles = []*os.File{file, pulse}
	if run.Helper.Detached {
		cmd.SysProcAttr = &unix.SysProcAttr{Setsid: true}
	}
	err = cmd.Start()
	_ = pulse.Close()
	if err != nil {
		diagnosticln(stderr, "start helper:", err)
		return 1
	}
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, os.Interrupt)
	defer signal.Stop(sig)

	hold := time.Duration(run.Helper.HoldMS) * time.Millisecond
	if hold <= 0 {
		hold = 5 * time.Second
	}
	select {
	case <-sig:
	case <-time.After(hold):
	}
	if !run.Helper.Detached {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}
	if len(run.Events) > 1 {
		for _, ev := range run.Events[1:] {
			if err := writeEventLine(stdout, ev); err != nil {
				return 1
			}
		}
	}
	return run.Exit
}

func fakeModelClient() (*http.Client, error) {
	proxyStr := os.Getenv("HTTPS_PROXY")
	if proxyStr == "" {
		return nil, errors.New("HTTPS_PROXY is not set")
	}
	proxyURL, err := url.Parse(proxyStr)
	if err != nil {
		return nil, err
	}
	if proxyURL.Scheme != "http" || proxyURL.Hostname() != "127.0.0.1" || proxyURL.Port() == "" {
		return nil, errors.New("expected a loopback fake model proxy")
	}
	caPath := os.Getenv("SSL_CERT_FILE")
	if caPath == "" {
		caPath = os.Getenv("NODE_EXTRA_CA_CERTS")
	}
	caPEM, err := os.ReadFile(caPath) //nolint:gosec // G304: SSL_CERT_FILE is provided by EvalSpan's fake model service.
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		return nil, errors.New("unusable fake CA certificate")
	}
	return &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			Proxy: http.ProxyURL(proxyURL),
			OnProxyConnectResponse: func(_ context.Context, _ *url.URL, _ *http.Request, resp *http.Response) error {
				if resp.StatusCode == http.StatusBadGateway {
					return errRefusedHost
				}
				return nil
			},
			TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12},
		},
	}, nil
}

func callFakeModel(run *runFixture, model string) error {
	client, err := fakeModelClient()
	if err != nil {
		return err
	}
	defer client.CloseIdleConnections()
	token := os.Getenv("ANTHROPIC_AUTH_TOKEN")
	switch run.FakeModel {
	case "messages", "cutoff":
	case "refresh", "refresh-reuse":
		token, err = refreshShared(client, run.FakeModel == "refresh-reuse")
	case "no-refresh":
		token = "expired"
	case "external-host":
		resp, probeErr := client.Get("https://example.com/")
		if probeErr == nil {
			return errors.Join(errors.New("unexpected external response"), resp.Body.Close())
		}
		if !errors.Is(probeErr, errRefusedHost) {
			return probeErr
		}
	default:
		return fmt.Errorf("unknown fakeModel mode %q", run.FakeModel)
	}
	if err != nil {
		return err
	}
	messages := []map[string]any{{"role": "user", "content": "check"}}
	for range 8 {
		body, err := postFake(client, "https://api.anthropic.com/v1/messages", token, map[string]any{
			"model": model, "stream": false, "messages": messages, "tools": []map[string]string{{"name": "scripted"}},
		})
		if run.FakeModel == "cutoff" && errors.Is(err, io.ErrUnexpectedEOF) && len(body) > 0 {
			return nil
		}
		if err != nil {
			return err
		}
		var reply struct {
			Stop    string `json:"stop_reason"`
			Content []struct {
				Type, ID, Name string
				Input          json.RawMessage
			}
		}
		if err := strictjson.DecodeOpen(body, &reply); err != nil {
			return err
		}
		if reply.Stop == "end_turn" {
			return nil
		}
		if reply.Stop != "tool_use" || len(reply.Content) != 1 {
			return errors.New("expected one tool request")
		}
		tool := reply.Content[0]
		if tool.Type != "tool_use" || tool.ID == "" || tool.Name == "" || len(tool.Input) == 0 {
			return errors.New("incomplete fake tool response")
		}
		placeholder, err := json.Marshal(map[string]string{"$model": tool.Name})
		if err != nil {
			return err
		}
		for i, ev := range run.Events {
			run.Events[i] = bytes.ReplaceAll(ev, placeholder, tool.Input)
		}
		messages = append(messages, map[string]any{"role": "user", "content": []map[string]string{{"type": "tool_result", "tool_use_id": tool.ID, "content": "done"}}})
	}
	return errors.New("too many fake model turns")
}

func postFake(client *http.Client, endpoint, token string, input any) ([]byte, error) {
	payload, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	body, readErr := io.ReadAll(resp.Body)
	if err := resp.Body.Close(); err != nil {
		return nil, errors.Join(err, readErr)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, errors.Join(fmt.Errorf("fake service HTTP %d", resp.StatusCode), readErr)
	}
	return body, readErr
}

func refreshShared(client *http.Client, reuse bool) (_ string, err error) {
	root, err := os.OpenRoot(filepath.Join(os.Getenv("HOME"), ".claude"))
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	lock, err := root.Open("check-signin.json")
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, lock.Close()) }()
	if err := unix.Flock(int(lock.Fd()), unix.LOCK_EX); err != nil {
		return "", err
	}
	data, err := io.ReadAll(lock)
	if err != nil {
		return "", err
	}
	var state struct {
		Access  string `json:"access_token"`
		Refresh string `json:"refresh_token"`
	}
	if err := strictjson.DecodeOpen(data, &state); err != nil {
		return "", err
	}
	if state.Access != "" && !reuse {
		return state.Access, nil
	}
	const endpoint = "https://console.anthropic.com/v1/oauth/token"
	payload := map[string]string{"refresh_token": state.Refresh}
	body, err := postFake(client, endpoint, "", payload)
	if err != nil {
		return "", err
	}
	state.Access, state.Refresh = "", ""
	if err := strictjson.DecodeOpen(body, &state); err != nil {
		return "", err
	}
	if state.Access == "" || state.Refresh == "" || state.Refresh == payload["refresh_token"] {
		return "", errors.New("expected rotated fake tokens")
	}
	if reuse {
		_, err := postFake(client, endpoint, "", payload)
		if err != nil {
			return "", err
		}
	}
	if err := root.WriteFile("check-signin.json", body, 0o600); err != nil {
		return "", err
	}
	return state.Access, nil
}

var errRefusedHost = errors.New("fake model proxy refused the host")
