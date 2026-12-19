package claudecode

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/ivanhxlabs/evalspan/internal/adapter"
	"github.com/ivanhxlabs/evalspan/internal/capture"
	"github.com/ivanhxlabs/evalspan/internal/fileio"
	"github.com/ivanhxlabs/evalspan/internal/strictjson"
	"github.com/ivanhxlabs/evalspan/internal/trial"
)

const Name = "claude-code"

const AdapterVersion = "0.1.0"

const statusTimeout = 30 * time.Second

const maxCommandOutput = 1 << 20

var Efforts = []string{"low", "medium", "high", "xhigh", "max"}

var ShortModelNames = []string{"default", "best", "fable", "opus", "sonnet", "haiku", "sonnet[1m]", "opus[1m]", "opusplan", "opusplan[1m]"}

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
	Env           map[string]string
	Folders       *trial.Folders
	HarnessOutput io.Writer
}

type Problem struct {
	Code    string
	Message string
}

func (p *Problem) Error() string { return p.Message }

type SignIn struct {
	LoggedIn    bool   `json:"loggedIn"`
	Method      string `json:"method,omitempty"`
	Billing     string `json:"billing"`
	APIProvider string `json:"apiProvider,omitempty"`
}

type Harness struct {
	Program string
	Version string
	Zsh     string
	Getenv  func(string) string
}

var versionPattern = regexp.MustCompile(`^(\d+\.\d+\.\d+)`)

func Find(getenv func(string) string) (*Harness, error) {
	program, err := adapter.ResolveProgram("claude", getenv)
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
	version := &capture.Buffer{Limit: maxCommandOutput, OnTruncate: cancel}
	cmd.Stdout = version
	err = cmd.Run()
	switch {
	case version.Truncated:
		return nil, &Problem{Code: "harness_unusable", Message: fmt.Sprintf("claude --version printed more than %d bytes", maxCommandOutput)}
	case err != nil:
		return nil, &Problem{Code: "harness_unusable", Message: fmt.Sprintf("claude --version failed: %v", err)}
	}
	out := strings.TrimSpace(string(version.Bytes()))
	m := versionPattern.FindStringSubmatch(out)
	if m == nil {
		return nil, &Problem{Code: "harness_unusable", Message: fmt.Sprintf("claude --version printed %.80q, not a version", out)}
	}
	h.Version = m[1]
	return h, nil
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
	root  *os.Root
	links []homeLink
}

type homeLink struct {
	parent *os.Root
	path   string
	target string
}

func (t *trialHome) link(rel, target string) error {
	dir, name := filepath.Dir(rel), filepath.Base(rel)
	if dir != "." {
		if err := t.root.Mkdir(dir, 0o700); errors.Is(err, fs.ErrExist) {
			info, err := t.root.Lstat(dir)
			if err != nil {
				return err
			}
			if !info.IsDir() {
				return pathTaken(dir)
			}
		} else if err != nil {
			return err
		}
	}
	parent, err := t.root.OpenRoot(dir)
	if err != nil {
		return err
	}
	if err := fileio.VerifyDirectory(filepath.Join(t.dir, dir), parent); err != nil {
		return errors.Join(err, parent.Close())
	}
	if err := parent.Symlink(target, name); err != nil {
		if errors.Is(err, fs.ErrExist) {
			err = pathTaken(rel)
		}
		return errors.Join(err, parent.Close())
	}
	t.links = append(t.links, homeLink{parent: parent, path: filepath.Join(t.dir, rel), target: target})
	return nil
}

func pathTaken(rel string) *Problem {
	return &Problem{Code: "signin_path_taken", Message: fmt.Sprintf("the case's setup already created %s in the trial home, so the sign-in wasn't linked and Claude Code wasn't started", rel)}
}

func (l homeLink) remove() error {
	if err := fileio.VerifyDirectory(filepath.Dir(l.path), l.parent); err != nil {
		return err
	}
	name := filepath.Base(l.path)
	target, err := l.parent.Readlink(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil || target != l.target {
		return errors.Join(fmt.Errorf("%s isn't the link EvalSpan made any more, so it was left alone", l.path), err)
	}
	return l.parent.Remove(name)
}

func (t *trialHome) unlink() error {
	var errs []error
	for _, l := range t.links {
		errs = append(errs, l.remove(), l.parent.Close())
	}
	return errors.Join(errs...)
}

type Prepared struct {
	h         *Harness
	home      *trialHome
	claudeTmp string
	req       Request
	SignIn    SignIn
	removed   bool
}

func (h *Harness) Prepare(ctx context.Context, req Request) (*Prepared, error) {
	realHome := h.Getenv("HOME")
	if !strings.HasPrefix(realHome, "/") {
		return nil, &Problem{Code: "home_unset", Message: "HOME isn't an absolute path, so the maintainer's sign-in can't be found"}
	}
	root, err := req.Folders.VerifiedHome()
	if err != nil {
		return nil, err
	}
	home := &trialHome{dir: req.Folders.Home, root: root}
	p := &Prepared{h: h, home: home, req: req}
	fail := func(err error) (*Prepared, error) {
		return nil, errors.Join(err, p.Close())
	}
	p.claudeTmp, err = os.MkdirTemp("/tmp", "cc-")
	if err != nil {
		return fail(err)
	}
	for _, rel := range signInLinks() {
		if err := home.link(rel, realHome+"/"+rel); err != nil {
			return fail(err)
		}
	}
	signIn, err := p.status(ctx)
	if err != nil {
		return fail(err)
	}
	p.SignIn = signIn
	if !signIn.LoggedIn {
		return fail(&Problem{Code: "harness_signed_out", Message: "Claude Code reports that it isn't signed in from the trial home. Sign in with claude, then run again"})
	}
	return p, nil
}

func (h *Harness) CheckSignIn(ctx context.Context, folders *trial.Folders) (SignIn, error) {
	p, err := h.Prepare(ctx, Request{Folders: folders})
	if err != nil {
		return SignIn{}, err
	}
	return p.SignIn, p.Close()
}

func (p *Prepared) env() []string {
	env := baseEnv(p.h.Getenv, p.home.dir)
	env = append(env, "TMPDIR="+p.req.Folders.Root, "CLAUDE_CODE_TMPDIR="+p.claudeTmp, "SHELL="+p.h.Zsh, "CLAUDE_CODE_DISABLE_AUTO_MEMORY=1", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1", "DISABLE_AUTOUPDATER=1")
	for k, v := range p.req.Env {
		env = append(env, k+"="+v)
	}
	return env
}

func (p *Prepared) launch(ctx context.Context, args ...string) *exec.Cmd {
	all := append([]string{"-c", `exec "$@"`, "launch", p.h.Program}, args...)
	cmd := exec.CommandContext(ctx, p.h.Zsh, all...) //nolint:gosec // G204: the trial starts the maintainer's claude from the trial's shell environment.
	cmd.Dir = p.req.Folders.Workspace
	cmd.Env = p.env()
	cmd.SysProcAttr = &unix.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return unix.Kill(-cmd.Process.Pid, unix.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second
	return cmd
}

func (p *Prepared) status(parent context.Context) (SignIn, error) {
	ctx, cancel := context.WithTimeout(parent, statusTimeout)
	defer cancel()
	cmd := p.launch(ctx, "auth", "status", "--json")
	out := &capture.Buffer{Limit: maxCommandOutput, OnTruncate: cancel}
	cmd.Stdout = out
	cmd.Stderr = io.Discard
	err := cmd.Run()
	if parent.Err() != nil {
		return SignIn{}, parent.Err()
	}
	if out.Truncated {
		return SignIn{}, &Problem{Code: "harness_signed_out", Message: fmt.Sprintf("claude auth status printed more than %d bytes", maxCommandOutput)}
	}
	if ctx.Err() != nil {
		return SignIn{}, &Problem{Code: "harness_status_failed", Message: "claude auth status didn't answer within " + statusTimeout.String()}
	}
	var reported struct {
		LoggedIn         *bool   `json:"loggedIn"`
		AuthMethod       *string `json:"authMethod"`
		APIProvider      string  `json:"apiProvider"`
		SubscriptionType *string `json:"subscriptionType"`
	}
	if jerr := strictjson.DecodeOpen(out.Bytes(), &reported); jerr != nil || reported.LoggedIn == nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return SignIn{}, &Problem{Code: "harness_signed_out", Message: fmt.Sprintf("claude auth status exited with status %d from the trial home. Sign in with claude, then run again", exitErr.ExitCode())}
		}
		return SignIn{}, &Problem{Code: "harness_signed_out", Message: "claude auth status didn't report whether it is signed in"}
	}
	s := SignIn{LoggedIn: *reported.LoggedIn && err == nil, Billing: "billing type not reported", APIProvider: reported.APIProvider}
	if reported.AuthMethod != nil && *reported.AuthMethod != "none" {
		s.Method = *reported.AuthMethod
	}
	if reported.SubscriptionType != nil && *reported.SubscriptionType != "" {
		s.Billing = "subscription " + *reported.SubscriptionType
	}
	return s, nil
}

func (p *Prepared) Close() error {
	if p.removed {
		return nil
	}
	p.removed = true
	err := p.home.unlink()
	if err != nil {
		err = fmt.Errorf("couldn't clean up trial home %s: %w", p.home.dir, err)
	}
	if p.claudeTmp != "" {
		err = errors.Join(err, os.RemoveAll(p.claudeTmp))
	}
	return err
}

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
	reader, writer, err := os.Pipe()
	if err != nil {
		return err
	}
	cmd.Stdout = writer
	if err := cmd.Start(); err != nil {
		return errors.Join(err, writer.Close(), reader.Close())
	}
	closeErr := writer.Close()
	tr := newTranslator(p.h.Version, p.req.Effort, events)
	tr.start()
	scanned := make(chan error, 1)
	go func() {
		stream := io.TeeReader(reader, p.req.HarnessOutput)
		sc := bufio.NewScanner(stream)
		sc.Buffer(make([]byte, 0, 64<<10), 64<<20)
		for sc.Scan() {
			tr.line(sc.Bytes())
		}
		err := sc.Err()
		if errors.Is(err, bufio.ErrTooLong) {
			_, drainErr := io.Copy(io.Discard, stream)
			err = errors.Join(err, drainErr)
		}
		scanned <- err
	}()
	waitErr := cmd.Wait()
	var groupErr error
	if err := cmd.Cancel(); err == nil {
		groupErr = errors.New("the Claude Code process group still had members after exit")
	} else if !errors.Is(err, unix.ESRCH) {
		groupErr = fmt.Errorf("terminate Claude Code process group: %w", err)
	}
	deadlineErr := reader.SetReadDeadline(time.Now().Add(cmd.WaitDelay))
	if deadlineErr != nil {
		deadlineErr = errors.Join(deadlineErr, reader.Close())
	}
	scanErr := errors.Join(closeErr, groupErr, deadlineErr, <-scanned)
	if deadlineErr == nil {
		scanErr = errors.Join(scanErr, reader.Close())
	}
	tr.finish(ctx.Err(), scanErr, waitErr)
	return tr.err
}
