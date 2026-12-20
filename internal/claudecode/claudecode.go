package claudecode

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/adapter"
	"github.com/ivanhxlabs/evalspan/internal/capture"
	"github.com/ivanhxlabs/evalspan/internal/harness"
	"github.com/ivanhxlabs/evalspan/internal/strictjson"
	"github.com/ivanhxlabs/evalspan/internal/trial"
)

const Name = "claude-code"

const AdapterVersion = "0.1.0"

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
		return nil, &harness.Problem{Code: "harness_not_found", Message: "Claude Code isn't installed: no claude on PATH"}
	}
	zsh, err := harness.FindZsh("Claude Code")
	if err != nil {
		return nil, err
	}
	version, err := harness.Version(program, "claude", harness.Env(getenv, allowedEnv, getenv("HOME")), versionPattern)
	if err != nil {
		return nil, err
	}
	return &Harness{Program: program, Getenv: getenv, Zsh: zsh, Version: version}, nil
}

type Prepared struct {
	h         *Harness
	home      *harness.Home
	claudeTmp string
	req       Request
	SignIn    harness.SignIn
	removed   bool
}

func (h *Harness) Prepare(ctx context.Context, req Request) (*Prepared, error) {
	realHome := h.Getenv("HOME")
	if !strings.HasPrefix(realHome, "/") {
		return nil, &harness.Problem{Code: "home_unset", Message: "HOME isn't an absolute path, so the maintainer's sign-in can't be found"}
	}
	root, err := req.Folders.VerifiedHome()
	if err != nil {
		return nil, err
	}
	home := harness.NewHome(req.Folders.Home, root, "Claude Code")
	p := &Prepared{h: h, home: home, req: req}
	fail := func(err error) (*Prepared, error) {
		return nil, errors.Join(err, p.Close())
	}
	p.claudeTmp, err = os.MkdirTemp("/tmp", "cc-")
	if err != nil {
		return fail(err)
	}
	for _, rel := range signInLinks() {
		if err := home.Link(rel, realHome+"/"+rel); err != nil {
			return fail(err)
		}
	}
	signIn, err := p.status(ctx)
	if err != nil {
		return fail(err)
	}
	p.SignIn = signIn
	if !signIn.LoggedIn {
		return fail(&harness.Problem{Code: "harness_signed_out", Message: "Claude Code reports that it isn't signed in from the trial home. Sign in with claude, then run again"})
	}
	return p, nil
}

func (h *Harness) CheckSignIn(ctx context.Context, folders *trial.Folders) (harness.SignIn, error) {
	p, err := h.Prepare(ctx, Request{Folders: folders})
	if err != nil {
		return harness.SignIn{}, err
	}
	return p.SignIn, p.Close()
}

func (p *Prepared) env() []string {
	env := harness.Env(p.h.Getenv, allowedEnv, p.home.Dir)
	env = append(env, "TMPDIR="+p.req.Folders.Root, "CLAUDE_CODE_TMPDIR="+p.claudeTmp, "SHELL="+p.h.Zsh, "CLAUDE_CODE_DISABLE_AUTO_MEMORY=1", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1", "DISABLE_AUTOUPDATER=1")
	for k, v := range p.req.Env {
		env = append(env, k+"="+v)
	}
	return env
}

func (p *Prepared) launch(ctx context.Context, args ...string) *exec.Cmd {
	return harness.Launch(ctx, p.h.Zsh, p.req.Folders.Workspace, p.env(), p.h.Program, args...)
}

func (p *Prepared) status(parent context.Context) (harness.SignIn, error) {
	ctx, cancel := context.WithTimeout(parent, harness.StatusTimeout)
	defer cancel()
	cmd := p.launch(ctx, "auth", "status", "--json")
	out := &capture.Buffer{Limit: harness.MaxCommandOutput, OnTruncate: cancel}
	cmd.Stdout = out
	cmd.Stderr = io.Discard
	err := cmd.Run()
	if parent.Err() != nil {
		return harness.SignIn{}, parent.Err()
	}
	if out.Truncated {
		return harness.SignIn{}, &harness.Problem{Code: "harness_signed_out", Message: fmt.Sprintf("claude auth status printed more than %d bytes", harness.MaxCommandOutput)}
	}
	if ctx.Err() != nil {
		return harness.SignIn{}, &harness.Problem{Code: "harness_status_failed", Message: "claude auth status didn't answer within " + harness.StatusTimeout.String()}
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
			return harness.SignIn{}, &harness.Problem{Code: "harness_signed_out", Message: fmt.Sprintf("claude auth status exited with status %d from the trial home. Sign in with claude, then run again", exitErr.ExitCode())}
		}
		return harness.SignIn{}, &harness.Problem{Code: "harness_signed_out", Message: "claude auth status didn't report whether it is signed in"}
	}
	s := harness.SignIn{LoggedIn: *reported.LoggedIn && err == nil, Billing: harness.BillingNotReported, APIProvider: reported.APIProvider}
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
	err := p.home.Unlink()
	if err != nil {
		err = fmt.Errorf("couldn't clean up trial home %s: %w", p.home.Dir, err)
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
	tr := newTranslator(p.h.Version, p.req.Effort, events)
	tr.start()
	scanErr, waitErr := harness.Stream(cmd, "Claude Code", p.req.HarnessOutput, tr.line)
	tr.finish(ctx.Err(), scanErr, waitErr)
	return tr.err
}
