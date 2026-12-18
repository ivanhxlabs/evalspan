package claudecode

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

const Name = "claude-code"

const AdapterVersion = "0.1.0"

const statusTimeout = 30 * time.Second

const setupTimeout = 120 * time.Second

const maxCommandOutput = 1 << 20

type cappedOutput struct {
	buf      bytes.Buffer
	overflow bool
	cancel   context.CancelFunc
}

func (c *cappedOutput) Write(p []byte) (int, error) {
	if room := maxCommandOutput - c.buf.Len(); len(p) > room {
		c.overflow = true
		c.buf.Write(p[:max(room, 0)])
		if c.cancel != nil {
			c.cancel()
		}
		return len(p), nil
	}
	return c.buf.Write(p)
}

var Efforts = []string{"low", "medium", "high", "xhigh", "max"}

var ShortModelNames = []string{"default", "best", "fable", "opus", "sonnet", "haiku", "sonnet[1m]", "opus[1m]", "opusplan", "opusplan[1m]"}

var forbiddenInPath = []string{"evalspan", "trial", "eval"}

var allowedEnv = []string{
	"PATH", "USER", "LOGNAME", "LANG", "LC_ALL", "LC_CTYPE", "LC_MESSAGES", "LC_COLLATE", "LC_NUMERIC", "LC_TIME", "TZ", "TERM",
	"HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY", "https_proxy", "http_proxy", "no_proxy", "NODE_EXTRA_CA_CERTS", "SSL_CERT_FILE", "SSL_CERT_DIR",
	"CLAUDE_CODE_OAUTH_TOKEN",
}

func signInLinks() []string {
	if runtime.GOOS == "darwin" {
		return []string{".claude", "Library/Keychains"}
	}
	return []string{".claude"}
}

type Request struct {
	Prompt        string
	Model         string
	Effort        string
	Setup         string
	Env           map[string]string
	HarnessOutput io.Writer
}

type Problem struct {
	Code    string
	Message string
}

func (p *Problem) Error() string { return p.Message }

type SignIn struct {
	LoggedIn bool   `json:"loggedIn"`
	Method   string `json:"method,omitempty"`
	Billing  string `json:"billing"`
}

type Harness struct {
	Program string
	Version string
	Zsh     string
	Getenv  func(string) string
}

var versionPattern = regexp.MustCompile(`^(\d+\.\d+\.\d+)`)

func Find(getenv func(string) string) (*Harness, error) {
	program, err := lookPath("claude", getenv("PATH"))
	if err != nil {
		return nil, &Problem{Code: "harness_not_found", Message: "Claude Code isn't installed: no claude on PATH"}
	}
	zsh := ""
	for _, candidate := range []string{"/bin/zsh", "/usr/bin/zsh"} {
		if unix.Access(candidate, unix.X_OK) == nil {
			zsh = candidate
			break
		}
	}
	if zsh == "" {
		return nil, &Problem{Code: "zsh_not_found", Message: "zsh isn't installed at /bin/zsh or /usr/bin/zsh, and a trial starts Claude Code from the trial home's zsh environment"}
	}
	h := &Harness{Program: program, Getenv: getenv, Zsh: zsh}
	ctx, cancel := context.WithTimeout(context.Background(), statusTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, "--version") //nolint:gosec // G204: the maintainer's own claude on PATH is the harness EvalSpan runs.
	cmd.Env = baseEnv(getenv, getenv("HOME"))
	cmd.Dir = "/"
	cmd.WaitDelay = 2 * time.Second
	version := &cappedOutput{cancel: cancel}
	cmd.Stdout = version
	err = cmd.Run()
	switch {
	case version.overflow:
		return nil, &Problem{Code: "harness_unusable", Message: fmt.Sprintf("claude --version printed more than %d bytes", maxCommandOutput)}
	case err != nil:
		return nil, &Problem{Code: "harness_unusable", Message: fmt.Sprintf("claude --version failed: %v", err)}
	}
	out := strings.TrimSpace(version.buf.String())
	m := versionPattern.FindStringSubmatch(out)
	if m == nil {
		return nil, &Problem{Code: "harness_unusable", Message: fmt.Sprintf("claude --version printed %.80q, not a version", out)}
	}
	h.Version = m[1]
	return h, nil
}

func lookPath(name, path string) (string, error) {
	for _, dir := range strings.Split(path, ":") {
		if dir == "" || !strings.HasPrefix(dir, "/") {
			continue
		}
		candidate := dir + "/" + name
		info, err := os.Stat(candidate)
		if err == nil && info.Mode().IsRegular() && unix.Access(candidate, unix.X_OK) == nil {
			return candidate, nil
		}
	}
	return "", fs.ErrNotExist
}

func baseEnv(getenv func(string) string, home string) []string {
	env := []string{"HOME=" + home}
	for _, k := range allowedEnv {
		if v := getenv(k); v != "" {
			env = append(env, k+"="+v)
		}
	}
	return env
}

type trialHome struct {
	dir   string
	links []homeLink
}

type homeLink struct {
	path   string
	target string
}

func newTrialHome(getenv func(string) string) (*trialHome, error) {
	bases := []string{}
	if tmp := getenv("TMPDIR"); strings.HasPrefix(tmp, "/") {
		bases = append(bases, tmp)
	}
	bases = append(bases, "/tmp")
	for _, base := range bases {
		real, err := realDir(base)
		if err != nil || namesEvaluation(real) {
			continue
		}
		var b [4]byte
		if _, err := rand.Read(b[:]); err != nil {
			return nil, err
		}
		dir := strings.TrimSuffix(real, "/") + "/" + hex.EncodeToString(b[:])
		mask := unix.Umask(0o077)
		err = os.Mkdir(dir, 0o700)
		unix.Umask(mask)
		if err != nil {
			return nil, err
		}
		return &trialHome{dir: dir}, nil
	}
	return nil, &Problem{Code: "trial_home_unavailable", Message: fmt.Sprintf("no temporary folder without %q in its path", forbiddenInPath)}
}

func realDir(path string) (string, error) {
	resolved, err := evalSymlinks(path)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", errors.New("not a folder")
	}
	return resolved, nil
}

func namesEvaluation(path string) bool {
	lower := strings.ToLower(path)
	for _, w := range forbiddenInPath {
		if strings.Contains(lower, w) {
			return true
		}
	}
	return false
}

func (t *trialHome) link(rel, target string) error {
	path := t.dir + "/" + rel
	parent := t.dir
	parts := strings.Split(rel, "/")
	for _, part := range parts[:len(parts)-1] {
		parent += "/" + part
		info, err := os.Lstat(parent)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			if err := os.Mkdir(parent, 0o700); err != nil {
				return err
			}
		case err != nil:
			return err
		case info.Mode()&fs.ModeSymlink != 0 || !info.IsDir():
			return &Problem{Code: "signin_path_taken", Message: fmt.Sprintf("the case's setup already created %s in the trial home, so the sign-in wasn't linked and Claude Code wasn't started", strings.TrimPrefix(parent, t.dir+"/"))}
		}
	}
	if err := os.Symlink(target, path); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return &Problem{Code: "signin_path_taken", Message: fmt.Sprintf("the case's setup already created %s in the trial home, so the sign-in wasn't linked and Claude Code wasn't started", rel)}
		}
		return err
	}
	t.links = append(t.links, homeLink{path: path, target: target})
	return nil
}

func (t *trialHome) unlink() error {
	var errs []error
	for _, l := range t.links {
		info, err := os.Lstat(l.path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if target, rerr := os.Readlink(l.path); info.Mode()&fs.ModeSymlink == 0 || rerr != nil || target != l.target {
			errs = append(errs, fmt.Errorf("%s isn't the link EvalSpan made any more, so it was left alone", l.path))
			continue
		}
		if err := os.Remove(l.path); err != nil {
			errs = append(errs, err)
		}
	}
	t.links = nil
	return errors.Join(errs...)
}

func (t *trialHome) remove() error {
	if err := t.unlink(); err != nil {
		return err
	}
	return os.RemoveAll(t.dir)
}

type Prepared struct {
	h       *Harness
	home    *trialHome
	work    string
	tmp     string
	req     Request
	SignIn  SignIn
	Home    string
	removed bool
}

func (h *Harness) Prepare(req Request) (*Prepared, error) {
	realHome := h.Getenv("HOME")
	if !strings.HasPrefix(realHome, "/") {
		return nil, &Problem{Code: "home_unset", Message: "HOME isn't an absolute path, so the maintainer's sign-in can't be found"}
	}
	home, err := newTrialHome(h.Getenv)
	if err != nil {
		return nil, err
	}
	p := &Prepared{h: h, home: home, req: req, Home: home.dir, work: home.dir + "/work", tmp: home.dir + "/tmp"}
	fail := func(err error) (*Prepared, error) {
		_ = p.Close()
		return nil, err
	}
	for _, dir := range []string{p.work, p.tmp} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			return fail(err)
		}
	}
	if req.Setup != "" {
		if err := p.runSetup(); err != nil {
			return fail(err)
		}
	}
	for _, rel := range signInLinks() {
		if err := home.link(rel, realHome+"/"+rel); err != nil {
			return fail(err)
		}
	}
	signIn, err := p.status()
	if err != nil {
		return fail(err)
	}
	p.SignIn = signIn
	if !signIn.LoggedIn {
		return fail(&Problem{Code: "harness_signed_out", Message: "Claude Code reports that it isn't signed in from the trial home. Sign in with claude, then run again"})
	}
	return p, nil
}

func (h *Harness) CheckSignIn() (SignIn, error) {
	p, err := h.Prepare(Request{})
	if err != nil {
		return SignIn{}, err
	}
	return p.SignIn, p.Close()
}

func (p *Prepared) runSetup() error {
	ctx, cancel := context.WithTimeout(context.Background(), setupTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/bash", p.req.Setup) //nolint:gosec // G204: the case's setup script runs as the maintainer, as the preview says.
	cmd.Dir = p.work
	cmd.Env = []string{"HOME=" + p.home.dir, "TMPDIR=" + p.tmp, "TERM=dumb"}
	for _, k := range []string{"PATH", "USER", "LOGNAME", "LANG"} {
		if v := p.h.Getenv(k); v != "" {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
	}
	cmd.WaitDelay = 2 * time.Second
	out := &cappedOutput{}
	cmd.Stdout, cmd.Stderr = out, out
	err := cmd.Run()
	switch {
	case ctx.Err() != nil:
		return &Problem{Code: "setup_failed", Message: fmt.Sprintf("the setup script didn't finish within %s", setupTimeout)}
	case err != nil:
		return &Problem{Code: "setup_failed", Message: fmt.Sprintf("the setup script failed: %v", err)}
	}
	return nil
}

func (p *Prepared) env() []string {
	env := baseEnv(p.h.Getenv, p.home.dir)
	env = append(env, "TMPDIR="+p.tmp, "SHELL="+p.h.Zsh, "CLAUDE_CODE_DISABLE_AUTO_MEMORY=1", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1", "DISABLE_AUTOUPDATER=1")
	for k, v := range p.req.Env {
		env = append(env, k+"="+v)
	}
	return env
}

func (p *Prepared) launch(ctx context.Context, args ...string) *exec.Cmd {
	all := append([]string{"-c", `exec "$@"`, "launch", p.h.Program}, args...)
	cmd := exec.CommandContext(ctx, p.h.Zsh, all...) //nolint:gosec // G204: the trial starts the maintainer's claude from the trial's shell environment.
	cmd.Dir = p.work
	cmd.Env = p.env()
	cmd.WaitDelay = 2 * time.Second
	return cmd
}

func (p *Prepared) status() (SignIn, error) {
	ctx, cancel := context.WithTimeout(context.Background(), statusTimeout)
	defer cancel()
	cmd := p.launch(ctx, "auth", "status", "--json")
	out := &cappedOutput{cancel: cancel}
	cmd.Stdout = out
	cmd.Stderr = io.Discard
	err := cmd.Run()
	if out.overflow {
		return SignIn{}, &Problem{Code: "harness_status_failed", Message: fmt.Sprintf("claude auth status printed more than %d bytes", maxCommandOutput)}
	}
	if ctx.Err() != nil {
		return SignIn{}, &Problem{Code: "harness_status_failed", Message: "claude auth status didn't answer within " + statusTimeout.String()}
	}
	var reported struct {
		LoggedIn         *bool   `json:"loggedIn"`
		AuthMethod       *string `json:"authMethod"`
		SubscriptionType *string `json:"subscriptionType"`
		APIProvider      *string `json:"apiProvider"`
	}
	if jerr := json.Unmarshal(out.buf.Bytes(), &reported); jerr != nil || reported.LoggedIn == nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return SignIn{}, &Problem{Code: "harness_signed_out", Message: fmt.Sprintf("claude auth status exited with status %d from the trial home. Sign in with claude, then run again", exitErr.ExitCode())}
		}
		return SignIn{}, &Problem{Code: "harness_status_failed", Message: "claude auth status didn't report whether it is signed in"}
	}
	s := SignIn{LoggedIn: *reported.LoggedIn && err == nil, Billing: "billing type not reported"}
	if reported.AuthMethod != nil && *reported.AuthMethod != "none" {
		s.Method = *reported.AuthMethod
	}
	switch {
	case reported.SubscriptionType != nil && *reported.SubscriptionType != "":
		s.Billing = "subscription " + *reported.SubscriptionType
	case s.Method == "api_key" || s.Method == "apiKey":
		s.Billing = "API key"
	}
	return s, nil
}

func (p *Prepared) Close() error {
	if p.removed {
		return nil
	}
	p.removed = true
	return p.home.remove()
}

func (p *Prepared) Unlink() error { return p.home.unlink() }

func (p *Prepared) Args() []string {
	args := []string{"-p", "--output-format", "stream-json", "--verbose", "--model", p.req.Model, "--tools", "",
		"--setting-sources", "", "--strict-mcp-config", "--no-session-persistence"}
	if p.req.Effort != "" {
		args = append(args, "--effort", p.req.Effort)
	}
	return args
}

func (p *Prepared) Run(ctx context.Context, events io.Writer) error {
	cmd := p.launch(ctx, p.Args()...)
	cmd.Stdin = strings.NewReader(p.req.Prompt)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		return err
	}
	tr := newTranslator(p.h.Version, p.req.Model, p.req.Effort, events)
	tr.start()
	tee := io.TeeReader(stdout, p.req.HarnessOutput)
	sc := bufio.NewScanner(tee)
	sc.Buffer(make([]byte, 0, 64<<10), 64<<20)
	for sc.Scan() {
		tr.line(sc.Bytes())
	}
	scanErr := sc.Err()
	_, _ = io.Copy(p.req.HarnessOutput, stdout)
	waitErr := cmd.Wait()
	tr.finish(ctx.Err(), scanErr, waitErr)
	return tr.err
}

func evalSymlinks(path string) (string, error) {
	out := "/"
	parts := strings.Split(path, "/")
	for hops := 0; len(parts) > 0; {
		part := parts[0]
		parts = parts[1:]
		if part == "" || part == "." {
			continue
		}
		if part == ".." {
			if i := strings.LastIndex(out, "/"); i > 0 {
				out = out[:i]
			} else {
				out = "/"
			}
			continue
		}
		next := strings.TrimSuffix(out, "/") + "/" + part
		info, err := os.Lstat(next)
		if err != nil {
			return "", err
		}
		if info.Mode()&fs.ModeSymlink == 0 {
			out = next
			continue
		}
		if hops++; hops > 40 {
			return "", errors.New("too many links")
		}
		target, err := os.Readlink(next)
		if err != nil {
			return "", err
		}
		if strings.HasPrefix(target, "/") {
			out = "/"
		}
		parts = append(strings.Split(target, "/"), parts...)
	}
	return out, nil
}
