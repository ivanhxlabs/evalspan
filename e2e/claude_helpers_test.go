package e2e

import (
	"bufio"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

type claudeWorld struct {
	*sandbox
	service *fakeService
	bin     string
}

type fakeService struct {
	t            *testing.T
	proxy        string
	ca           string
	log          string
	accessToken  string
	refreshToken string
}

func needClaude(t *testing.T) {
	t.Helper()
	missing := ""
	if claudeBin == "" {
		missing = "Claude Code isn't installed; tools/ci/harnesses.sh installs the pinned version"
	} else if _, err := os.Stat("/bin/zsh"); err != nil {
		if _, err := os.Stat("/usr/bin/zsh"); err != nil {
			missing = "zsh isn't installed"
		}
	}
	if missing == "" {
		return
	}
	if os.Getenv("EVALSPAN_CLAUDE_BIN") != "" {
		t.Fatal(missing)
	}
	t.Skip(missing)
}

func startFakeService(t *testing.T, dir string, args ...string) *fakeService {
	t.Helper()
	f := &fakeService{t: t, ca: filepath.Join(dir, "fake-ca.pem"), log: filepath.Join(dir, "fake-model.log")}
	cmd := exec.Command(fakeModelBin, append([]string{"--ca", f.ca, "--log", f.log}, args...)...) //nolint:gosec // G204: fakeModelBin is the executable TestMain built.
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Signal(syscall.SIGTERM)
		_ = cmd.Wait()
	})
	line, err := bufio.NewReader(stdout).ReadBytes('\n')
	if err != nil {
		t.Fatalf("the fake model service didn't start: %v", err)
	}
	var ready struct {
		Proxy        string `json:"proxy"`
		AccessToken  string `json:"accessToken"`
		RefreshToken string `json:"refreshToken"`
	}
	if err := json.Unmarshal(line, &ready); err != nil {
		t.Fatalf("the fake model service said %q: %v", line, err)
	}
	f.proxy, f.accessToken, f.refreshToken = ready.Proxy, ready.AccessToken, ready.RefreshToken
	return f
}

type serviceEntry struct {
	Kind       string          `json:"kind"`
	Time       time.Time       `json:"time"`
	Started    time.Time       `json:"started"`
	Authorized bool            `json:"authorized"`
	Accepted   bool            `json:"accepted"`
	Path       string          `json:"path"`
	Host       string          `json:"host"`
	Body       json.RawMessage `json:"body"`
}

func (f *fakeService) entries() []serviceEntry {
	f.t.Helper()
	data, err := os.ReadFile(f.log)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		f.t.Fatal(err)
	}
	var out []serviceEntry
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if line == "" {
			continue
		}
		var e serviceEntry
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			f.t.Fatalf("fake model log line %q: %v", line, err)
		}
		out = append(out, e)
	}
	return out
}

func (f *fakeService) modelCalls() []serviceEntry {
	var calls []serviceEntry
	for _, e := range f.entries() {
		if e.Kind == "model" {
			calls = append(calls, e)
		}
	}
	return calls
}

func (f *fakeService) count(kind string, ok bool) int {
	n := 0
	for _, e := range f.entries() {
		if e.Kind == kind && (kind == "model" && e.Authorized == ok || kind == "refresh" && e.Accepted == ok) {
			n++
		}
	}
	return n
}

func newClaudeWorld(t *testing.T, expired bool, serviceArgs ...string) *claudeWorld {
	t.Helper()
	needClaude(t)
	s := newSandbox(t)
	w := &claudeWorld{sandbox: s, bin: filepath.Join(s.dir, "harness-bin")}
	w.service = startFakeService(t, s.dir, serviceArgs...)
	if err := os.MkdirAll(w.bin, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(claudeBin, filepath.Join(w.bin, "claude")); err != nil {
		t.Fatal(err)
	}
	s.env["PATH"] = w.bin + ":/usr/bin:/bin"
	s.env["USER"] = "maintainer"
	s.env["TMPDIR"] = neutralTemp(t)
	s.env["HTTPS_PROXY"] = w.service.proxy
	s.env["NODE_EXTRA_CA_CERTS"] = w.service.ca
	w.signIn(expired)
	return w
}

func neutralTemp(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "t")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	return real
}

func (w *claudeWorld) home() string { return w.env["HOME"] }

func (w *claudeWorld) signIn(expired bool) {
	w.t.Helper()
	expires := int64(4102444800000)
	if expired {
		expires = 1000
	}
	cred, _ := json.Marshal(map[string]any{"claudeAiOauth": map[string]any{
		"accessToken": w.service.accessToken, "refreshToken": w.service.refreshToken, "expiresAt": expires,
		"scopes": []string{"user:inference", "user:profile"}, "subscriptionType": "pro",
	}})
	w.writeHome(".claude.json", `{"hasCompletedOnboarding": true}`)
	if runtime.GOOS != "darwin" {
		w.writeHome(".claude/.credentials.json", string(cred))
		return
	}
	if err := os.MkdirAll(filepath.Join(w.home(), ".claude"), 0o700); err != nil {
		w.t.Fatal(err)
	}
	for _, dir := range []string{"Library/Keychains", "Library/Preferences"} {
		if err := os.MkdirAll(filepath.Join(w.home(), dir), 0o700); err != nil {
			w.t.Fatal(err)
		}
	}
	keychain := w.keychain()
	w.security("delete-generic-password", "-a", w.env["USER"], "-s", "Claude Code-credentials", keychain)
	if _, err := os.Stat(keychain); os.IsNotExist(err) {
		w.security("create-keychain", "-p", "fake", keychain)
		w.security("set-keychain-settings", keychain)
	}
	w.security("add-generic-password", "-a", w.env["USER"], "-s", "Claude Code-credentials", "-w", string(cred), "-T", "/usr/bin/security", keychain)
}

func (w *claudeWorld) keychain() string {
	return filepath.Join(w.home(), "Library", "Keychains", "login.keychain-db")
}

func (w *claudeWorld) security(args ...string) string {
	w.t.Helper()
	cmd := exec.Command("/usr/bin/security", args...) //nolint:gosec // G204: the test drives macOS's security tool on its own throwaway keychain.
	cmd.Env = []string{"HOME=" + w.home(), "PATH=/usr/bin:/bin"}
	out, err := cmd.CombinedOutput()
	if err != nil && args[0] != "delete-generic-password" {
		w.t.Fatalf("security %s: %v\n%s", args[0], err, out)
	}
	return string(out)
}

func (w *claudeWorld) writeHome(rel, content string) string {
	w.t.Helper()
	p := filepath.Join(w.home(), rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		w.t.Fatal(err)
	}
	return p
}

func (w *claudeWorld) credentials() string {
	w.t.Helper()
	if runtime.GOOS == "darwin" {
		return strings.TrimSpace(w.security("find-generic-password", "-a", w.env["USER"], "-s", "Claude Code-credentials", "-w", w.keychain()))
	}
	data, err := os.ReadFile(filepath.Join(w.home(), ".claude", ".credentials.json"))
	if err != nil {
		w.t.Fatal(err)
	}
	return string(data)
}

func (w *claudeWorld) storeCredentials(cred string) {
	w.t.Helper()
	if runtime.GOOS == "darwin" {
		w.security("delete-generic-password", "-a", w.env["USER"], "-s", "Claude Code-credentials", w.keychain())
		w.security("add-generic-password", "-a", w.env["USER"], "-s", "Claude Code-credentials", "-w", cred, "-T", "/usr/bin/security", w.keychain())
		return
	}
	w.writeHome(".claude/.credentials.json", cred)
}

func (w *claudeWorld) ownSession() *exec.Cmd {
	w.t.Helper()
	work := filepath.Join(w.dir, "own-work")
	if err := os.MkdirAll(work, 0o700); err != nil {
		w.t.Fatal(err)
	}
	cmd := exec.Command(claudeBin, "-p", "Say done.", "--output-format", "json", "--model", "claude-veloria-1", "--tools", "",
		"--setting-sources", "", "--strict-mcp-config", "--no-session-persistence")
	cmd.Dir = work
	cmd.Env = append(w.environ(), "CLAUDE_CODE_DISABLE_AUTO_MEMORY=1")
	return cmd
}

func ownSessionSignedIn(t *testing.T, cmd *exec.Cmd) bool {
	t.Helper()
	out, err := cmd.Output()
	var r struct {
		Type    string `json:"type"`
		IsError *bool  `json:"is_error"`
	}
	return err == nil && json.Unmarshal(out, &r) == nil && r.Type == "result" && r.IsError != nil && !*r.IsError
}

func (f *fakeService) refreshEnds() []time.Time {
	var ends []time.Time
	for _, e := range f.entries() {
		if e.Kind == "refresh" {
			ends = append(ends, e.Time)
		}
	}
	return ends
}

const claudeSuite = `{
  "version": 1,
  "evals": [
    {
      "id": 7,
      "name": "names the capital",
      "prompt": "What is the capital of the invented country Veloria?",
      "checks": [
        {"name": "names-capital", "type": "regex", "pattern": "Port Amsel"}
      ]
    }
  ]
}`

func claudePlan(suite string, extra string) string {
	return `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "` + suite + `"}},
  "targets": {"claude": {"adapter": "claude-code", "model": "claude-veloria-1"` + extra + `}}
}`
}

type claudeTrial struct {
	resultTrial
	CostUnknown  *string `json:"costUnknown"`
	Effort       *string `json:"effort"`
	EffortSource *string `json:"effortSource"`
	Usage        *struct {
		InputTokens  *int64   `json:"inputTokens"`
		OutputTokens *int64   `json:"outputTokens"`
		Cost         *float64 `json:"cost"`
		Estimated    *bool    `json:"estimated"`
	} `json:"usage"`
}

func (w *claudeWorld) runClaude(planPath string) (confirmedOutput, claudeTrial) {
	w.t.Helper()
	res := w.runAnswering("y\n", "--json", "1", "run", planPath)
	env := parseEnvelope(w.t, res.commandOutput)
	if !env.OK {
		w.t.Fatalf("run failed: exit %d\n%s\n%s", res.exit, res.stdout, res.stderr)
	}
	var data struct {
		Evaluations []struct {
			Trials []claudeTrial `json:"trials"`
		} `json:"evaluations"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil {
		w.t.Fatal(err)
	}
	if len(data.Evaluations) != 1 || len(data.Evaluations[0].Trials) != 1 {
		w.t.Fatalf("want one trial, got %s", env.Data)
	}
	return res, data.Evaluations[0].Trials[0]
}

func (w *claudeWorld) lastModelCall() map[string]any {
	w.t.Helper()
	calls := w.service.modelCalls()
	if len(calls) == 0 {
		w.t.Fatal("the fake model service received no model call")
	}
	var body map[string]any
	if err := json.Unmarshal(calls[len(calls)-1].Body, &body); err != nil {
		w.t.Fatal(err)
	}
	return body
}

func waitAll(t *testing.T, timeout time.Duration, fns ...func()) {
	t.Helper()
	done := make(chan struct{}, len(fns))
	for _, fn := range fns {
		go func() {
			fn()
			done <- struct{}{}
		}()
	}
	deadline := time.After(timeout)
	for range fns {
		select {
		case <-done:
		case <-deadline:
			t.Fatal("timed out")
		}
	}
}

func asJSON(v any) string {
	data, _ := json.Marshal(v)
	return string(data)
}

func (w *claudeWorld) spyOnClaude() string {
	w.t.Helper()
	spyLog := filepath.Join(w.dir, "spy.log")
	script := `#!/bin/sh
{
  echo "--- launch"
  if [ "$1" = -p ] || [ "$1" = auth ]; then [ -e '` + spyLog + `.started' ] || touch '` + spyLog + `.started'; fi
  echo "args: $*"
  echo "cwd: $(pwd -P)"
  echo "parent: $(ps -o comm= -p $PPID 2>/dev/null)"
  for l in "$HOME/.claude" "$HOME/Library/Keychains"; do
    if [ -L "$l" ]; then echo "link: ${l#$HOME/} -> $(readlink "$l")"; fi
  done
  env | sort | sed 's/^/env: /'
} >> '` + spyLog + `'
exec '` + claudeBin + `' "$@"
`
	if err := os.Remove(filepath.Join(w.bin, "claude")); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(w.bin, "claude"), []byte(script), 0o700); err != nil {
		w.t.Fatal(err)
	}
	return spyLog
}

type launchSeen struct {
	args  string
	cwd   string
	links map[string]string
	env   map[string]string
}

func readSpy(t *testing.T, path string) []launchSeen {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out []launchSeen
	for _, block := range strings.Split(string(data), "--- launch\n")[1:] {
		l := launchSeen{links: map[string]string{}, env: map[string]string{}}
		for _, line := range strings.Split(block, "\n") {
			switch {
			case strings.HasPrefix(line, "args: "):
				l.args = strings.TrimPrefix(line, "args: ")
			case strings.HasPrefix(line, "cwd: "):
				l.cwd = strings.TrimPrefix(line, "cwd: ")
			case strings.HasPrefix(line, "link: "):
				name, target, _ := strings.Cut(strings.TrimPrefix(line, "link: "), " -> ")
				l.links[name] = target
			case strings.HasPrefix(line, "env: "):
				k, v, _ := strings.Cut(strings.TrimPrefix(line, "env: "), "=")
				l.env[k] = v
			}
		}
		if strings.HasPrefix(l.args, "-p ") {
			out = append(out, l)
		}
	}
	return out
}

func spyArgs(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "args: ") {
			out = append(out, strings.TrimPrefix(line, "args: "))
		}
	}
	return out
}
