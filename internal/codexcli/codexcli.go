package codexcli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/adapter"
	"github.com/ivanhxlabs/evalspan/internal/capture"
	"github.com/ivanhxlabs/evalspan/internal/harness"
	"github.com/ivanhxlabs/evalspan/internal/trial"
)

const Name = "codex-cli"

const AdapterVersion = "0.1.0"

const HarnessName = "Codex CLI"

var Efforts = []string{"none", "minimal", "low", "medium", "high", "xhigh", "max", "ultra", "persistent"}

var ShortModelNames = []string{}

const TelemetryNote = "signed-in Codex CLI telemetry holds the account ID and email, and the saved evidence keeps both"

const Shell = "shell: Codex CLI has no tool allowlist, so its model can always run commands, here in its read-only sandbox with the network off"

var allowedEnv = []string{
	"PATH", "USER", "LOGNAME", "LANG", "LC_ALL", "LC_CTYPE", "LC_MESSAGES", "LC_COLLATE", "LC_NUMERIC", "LC_TIME", "TZ", "TERM",
	"HTTPS_PROXY", "HTTP_PROXY", "https_proxy", "http_proxy", "SSL_CERT_FILE", "SSL_CERT_DIR", "CODEX_CA_CERTIFICATE",
}

const telemetryResultBytes = 1 << 20

var Disabled = []string{"hooks", "apps", "plugins", "remote_plugin", "memories", "enable_request_compression"}

type Request struct {
	Prompt        string
	Model         string
	Effort        string
	Env           map[string]string
	Folders       *trial.Folders
	HarnessOutput io.Writer
	Telemetry     func(name string) io.Writer
}

type Harness struct {
	Program string
	Version string
	Zsh     string
	Getenv  func(string) string
}

var versionPattern = regexp.MustCompile(`^codex-cli (\d+\.\d+\.\d+)`)

func Find(getenv func(string) string) (*Harness, error) {
	program, err := adapter.ResolveProgram("codex", getenv)
	if err != nil {
		return nil, &harness.Problem{Code: "harness_not_found", Message: "Codex CLI isn't installed: no codex on PATH"}
	}
	zsh, err := harness.FindZsh(HarnessName)
	if err != nil {
		return nil, err
	}
	version, err := harness.Version(program, "codex", harness.Env(getenv, allowedEnv, getenv("HOME")), versionPattern)
	if err != nil {
		return nil, err
	}
	return &Harness{Program: program, Version: version, Zsh: zsh, Getenv: getenv}, nil
}

func (h *Harness) signInFile() (string, error) {
	if dir := h.Getenv("CODEX_HOME"); dir != "" {
		if !filepath.IsAbs(dir) {
			return "", &harness.Problem{Code: "home_unset", Message: "CODEX_HOME isn't an absolute path, so the maintainer's Codex CLI sign-in can't be found"}
		}
		return strings.TrimRight(dir, "/") + "/auth.json", nil
	}
	home := h.Getenv("HOME")
	if !filepath.IsAbs(home) {
		return "", &harness.Problem{Code: "home_unset", Message: "HOME isn't an absolute path, so the maintainer's Codex CLI sign-in can't be found"}
	}
	return strings.TrimRight(home, "/") + "/.codex/auth.json", nil
}

type Prepared struct {
	h         *Harness
	home      *harness.Home
	codexHome string
	tmp       string
	req       Request
	SignIn    harness.SignIn
	removed   bool
}

func (h *Harness) Prepare(ctx context.Context, req Request) (*Prepared, error) {
	signInFile, err := h.signInFile()
	if err != nil {
		return nil, err
	}
	root, err := req.Folders.VerifiedHome()
	if err != nil {
		return nil, err
	}
	p := &Prepared{h: h, home: harness.NewHome(req.Folders.Home, root, HarnessName), req: req,
		codexHome: filepath.Join(req.Folders.Home, ".codex")}
	fail := func(err error) (*Prepared, error) {
		return nil, errors.Join(err, p.Close())
	}
	if p.tmp, err = req.Folders.MakeTemp(); err != nil {
		return fail(err)
	}
	if err := p.home.Mkdir(".codex"); err != nil {
		return fail(err)
	}
	if err := p.home.Link(".codex/auth.json", signInFile); err != nil {
		return fail(err)
	}
	if p.SignIn, err = p.status(ctx); err != nil {
		return fail(err)
	}
	if !p.SignIn.LoggedIn {
		return fail(&harness.Problem{Code: "harness_signed_out", Message: "Codex CLI reports that it isn't signed in from the trial home. Sign in with codex login, then run again"})
	}
	if err := p.home.ClearExceptLinks(".codex"); err != nil {
		return fail(&harness.Problem{Code: "signin_path_taken", Message: fmt.Sprintf("the trial's CODEX_HOME couldn't be reset to only the sign-in link after codex login status: %v", err)})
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
	noProxy := "127.0.0.1,localhost"
	for _, k := range []string{"NO_PROXY", "no_proxy"} {
		value := noProxy
		if v := p.h.Getenv(k); v != "" {
			value = v + "," + noProxy
		}
		env = append(env, k+"="+value)
	}
	env = append(env, "CODEX_HOME="+p.codexHome, "TMPDIR="+p.tmp, "SHELL="+p.h.Zsh)
	for k, v := range p.req.Env {
		env = append(env, k+"="+v)
	}
	return env
}

func (p *Prepared) status(parent context.Context) (harness.SignIn, error) {
	ctx, cancel := context.WithTimeout(parent, harness.StatusTimeout)
	defer cancel()
	cmd := harness.Launch(ctx, p.h.Zsh, p.req.Folders.Workspace, p.env(), p.h.Program, "login", "status", "-c", `cli_auth_credentials_store="file"`)
	out := &capture.Buffer{Limit: harness.MaxCommandOutput, OnTruncate: cancel}
	cmd.Stdout = io.Discard
	cmd.Stderr = out
	err := cmd.Run()
	if parent.Err() != nil {
		return harness.SignIn{}, parent.Err()
	}
	if out.Truncated {
		return harness.SignIn{}, &harness.Problem{Code: "harness_signed_out", Message: fmt.Sprintf("codex login status printed more than %d bytes", harness.MaxCommandOutput)}
	}
	if ctx.Err() != nil {
		return harness.SignIn{}, &harness.Problem{Code: "harness_status_failed", Message: "codex login status didn't answer within " + harness.StatusTimeout.String()}
	}
	return readStatus(string(out.Bytes()), err), nil
}

func readStatus(out string, err error) harness.SignIn {
	s := harness.SignIn{LoggedIn: err == nil, Billing: harness.BillingNotReported}
	for line := range strings.SplitSeq(out, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "Logged in using "):
			s.Method = strings.TrimPrefix(line, "Logged in using ")
		case strings.HasPrefix(line, "API key configured"):
			s.Method = "API key"
		case line == "Not logged in":
			s.LoggedIn = false
		default:
			continue
		}
		break
	}
	if s.Method == "" {
		s.LoggedIn = false
	}
	return s
}

func (p *Prepared) Close() error {
	if p.removed {
		return nil
	}
	p.removed = true
	if err := p.home.Unlink(); err != nil {
		return fmt.Errorf("couldn't clean up trial home %s: %w", p.home.Dir, err)
	}
	return nil
}

func (p *Prepared) Args(telemetry string) []string {
	args := []string{"exec", "--json", "--ephemeral", "--skip-git-repo-check", "--ignore-user-config", "--ignore-rules"}
	for _, feature := range Disabled {
		args = append(args, "--disable", feature)
	}
	args = append(args, "-m", p.req.Model)
	config := []string{
		`cli_auth_credentials_store="file"`,
		`default_permissions="trial"`,
		`permissions.trial={extends=":read-only",network={enabled=false}}`,
		`approval_policy="on-request"`,
		`allow_login_shell=false`,
		`web_search="disabled"`,
		`check_for_update_on_startup=false`,
		`analytics.enabled=false`,
		`otel.exporter={otlp-http={endpoint="` + telemetry + `",protocol="json"}}`,
		`otel.metrics_exporter="none"`,
		`otel.trace_exporter="none"`,
		fmt.Sprintf(`otel.tool_result={max_bytes=%d}`, telemetryResultBytes),
	}
	if p.req.Effort != "" {
		config = append(config, fmt.Sprintf("model_reasoning_effort=%q", p.req.Effort))
	}
	for _, c := range config {
		args = append(args, "-c", c)
	}
	return append(args, "-")
}

func (p *Prepared) Run(ctx context.Context, events io.Writer) error {
	receiver, err := startReceiver(p.req.Telemetry)
	if err != nil {
		return err
	}
	cmd := harness.Launch(ctx, p.h.Zsh, p.req.Folders.Workspace, p.env(), p.h.Program, p.Args(receiver.endpoint())...)
	cmd.Stdin = strings.NewReader(p.req.Prompt)
	tr := newTranslator(p.h.Version, events)
	tr.start()
	scanErr, waitErr := harness.Stream(cmd, HarnessName, p.req.HarnessOutput, tr.line)
	telemetry, telemetryErr := receiver.stop()
	tr.finish(ctx.Err(), scanErr, waitErr, telemetry, telemetryErr)
	return tr.err
}
