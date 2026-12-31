package harness

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/ivanhxlabs/evalspan/internal/adapter"
	"github.com/ivanhxlabs/evalspan/internal/capture"
	"github.com/ivanhxlabs/evalspan/internal/fileio"
	"github.com/ivanhxlabs/evalspan/internal/plan"
	"github.com/ivanhxlabs/evalspan/internal/trial"
)

type Spec struct {
	Name, AdapterVersion, Label, Binary string
	Capabilities, UnavailableTools      []string
	Efforts, ShortModelNames            []string
	EnforcesTurnLimit                   bool
	Links, Inherit, Environment         []string
	PrivateTempVar                      string
	Warning                             string
	DeniesReads                         bool
	DeniedNote                          string
	DescribeTools                       func(Request) string
	ValidateModel                       func(string) error
	CheckModel                          func(model string, probe func(...string) ([]byte, error)) error
	StatusArgs                          func(string) []string
	ParseStatus                         func(string, []byte) (SignIn, error)
	Args                                func(Request) (args []string, stdin string)
	NewStream                           func(version string, req Request, events io.Writer) Stream
	VersionPattern                      *regexp.Regexp
	SignInCommand                       string
	UnreadableStatus                    string
	LinkTarget                          func(rel string, getenv func(string) string) (string, error)
	OwnDirs                             []string
	HomeVars                            map[string]string
	TrialTemp                           bool
	BypassLoopbackProxy                 bool
	StatusOnStderr                      bool
	Prelaunch                           func(req Request, stream Stream) (args []string, stop func() error, err error)
	ReadExtras                          func(paths []string) (func(Stream) error, error)
	LaunchCheck                         func(ctx context.Context, c CheckRun) error
	AlsoDenied                          func() []string
}

type CheckRun struct {
	Request   Request
	Zsh       string
	Launch    func(ctx context.Context, exports map[string]string, args []string, stdin string) ([]byte, error)
	SetSkills func([]string)
}

type EndDetails struct {
	LimitReached string `json:"limitReached"`
}

type Stream interface {
	Line([]byte)
	Finish(ctxErr, scanErr, waitErr error) error
}

const statusTimeout = 30 * time.Second

const maxCommandOutput = 1 << 20

var allowedEnv = []string{
	"PATH", "USER", "LOGNAME", "LANG", "LC_ALL", "LC_CTYPE", "LC_MESSAGES", "LC_COLLATE", "LC_NUMERIC", "LC_TIME", "TZ", "TERM",
	"HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY", "https_proxy", "http_proxy", "no_proxy", "NODE_EXTRA_CA_CERTS", "SSL_CERT_FILE", "SSL_CERT_DIR",
}

type Request struct {
	Prompt              string
	PromptOmitted       bool
	AppendSystemPrompt  string
	Model               string
	Effort              string
	MaxTurns            *int
	Env                 map[string]string
	Folders             *trial.Folders
	Home                string
	Workspace           string
	TrialRoot           string
	TmpDir              string
	HarnessOutput       io.Writer
	StopGrace           time.Duration
	Save                func(name string, src io.Reader) error
	Extra               []string
	Tools               []string
	ToolsRestricted     bool
	DisallowedTools     []string
	RefuseTools         []string
	AgentsFile          string
	Denied              []string
	VerbatimDeniedReads []string
	Skills              []trial.StagedSkill
	AddDirs             []trial.StagedDir
	Fakes               []trial.StagedFake
	PrivateTemp         string
	RealHome            string
}

type Problem struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (p *Problem) Error() string { return p.Message }

type SignIn struct {
	LoggedIn    bool   `json:"loggedIn"`
	Method      string `json:"method,omitempty"`
	Billing     string `json:"billing"`
	APIProvider string `json:"apiProvider,omitempty"`
}

type Harness struct {
	Spec
	Program string
	Version string
	Zsh     string
	Getenv  func(string) string
}

var versionPattern = regexp.MustCompile(`^(\d+\.\d+\.\d+)`)

func (s Spec) Resolve(version string, getenv func(string) string) (*Harness, error) {
	program, err := adapter.ResolveProgram(s.Binary, getenv)
	if err != nil {
		return nil, &Problem{Code: "harness_not_found", Message: s.Label + " isn't installed: no " + s.Binary + " on PATH"}
	}
	zsh := ""
	for _, candidate := range []string{"/bin/zsh", "/usr/bin/zsh"} {
		if unix.Access(candidate, unix.X_OK) == nil {
			zsh = candidate
			break
		}
	}
	if zsh == "" {
		return nil, &Problem{Code: "zsh_not_found", Message: "zsh isn't installed at /bin/zsh or /usr/bin/zsh, and a trial starts " + s.Label + " from the trial home's zsh environment"}
	}
	return &Harness{Spec: s, Program: program, Version: version, Getenv: getenv, Zsh: zsh}, nil
}

func (s Spec) Find(getenv func(string) string) (*Harness, error) {
	return s.FindContext(context.Background(), getenv)
}

func (s Spec) FindContext(parent context.Context, getenv func(string) string) (*Harness, error) {
	h, err := s.Resolve("", getenv)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(parent, statusTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, h.Program, "--version") //nolint:gosec // G204: the harness was resolved on the maintainer's PATH.
	cmd.Env = h.baseEnv(getenv("HOME"))
	cmd.Dir = "/"
	cmd.WaitDelay = 2 * time.Second
	version := &capture.Buffer{Limit: maxCommandOutput, OnTruncate: cancel}
	cmd.Stdout = version
	err = cmd.Run()
	if parent.Err() != nil {
		return nil, parent.Err()
	}
	switch {
	case version.Truncated:
		return nil, &Problem{Code: "harness_unusable", Message: fmt.Sprintf("%s --version printed more than %d bytes", s.Binary, maxCommandOutput)}
	case err != nil:
		return nil, &Problem{Code: "harness_unusable", Message: fmt.Sprintf("%s --version failed: %v", s.Binary, err)}
	}
	out := strings.TrimSpace(string(version.Bytes()))
	pattern := versionPattern
	if s.VersionPattern != nil {
		pattern = s.VersionPattern
	}
	m := pattern.FindStringSubmatch(out)
	if m == nil {
		return nil, &Problem{Code: "harness_unusable", Message: fmt.Sprintf("%s --version printed %.80q, not a version", s.Binary, out)}
	}
	h.Version = m[1]
	return h, nil
}

func (s Spec) SignIn() string {
	if s.SignInCommand != "" {
		return s.SignInCommand
	}
	return s.Binary
}

func (h *Harness) baseEnv(home string) []string {
	env := append([]string{"HOME=" + home}, h.Environment...)
	return appendAllowedEnv(env, h.Spec, h.Getenv, map[string]bool{"HOME": true})
}

func appendAllowedEnv(env []string, spec Spec, getenv func(string) string, seen map[string]bool) []string {
	add := func(k string) {
		if k == "EVALSPAN_HOME" || seen[k] {
			return
		}
		if v := getenv(k); v != "" {
			seen[k] = true
			env = append(env, k+"="+v)
		}
	}
	for _, k := range allowedEnv {
		add(k)
	}
	for _, k := range spec.Inherit {
		add(k)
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
	var prefix string
	for _, part := range strings.Split(dir, "/") {
		if part == "." {
			continue
		}
		prefix = filepath.Join(prefix, part)
		if err := t.root.Mkdir(prefix, 0o700); errors.Is(err, fs.ErrExist) {
			info, err := t.root.Lstat(prefix)
			if err != nil {
				return err
			}
			if !info.IsDir() {
				return pathTaken(prefix)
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
	return &Problem{Code: "signin_path_taken", Message: fmt.Sprintf("the case's setup already created %s in the trial home, so the sign-in wasn't linked and the harness wasn't started", rel)}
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

func (t *trialHome) own(rel string) error {
	if err := t.root.MkdirAll(filepath.Dir(rel), 0o700); err != nil {
		return err
	}
	if err := t.root.Mkdir(rel, 0o700); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return pathTaken(rel)
		}
		return err
	}
	return nil
}

func (t *trialHome) clearExceptLinks(rel string) error {
	path := filepath.Join(t.dir, rel)
	var dir *os.Root
	keep := map[string]bool{}
	for _, l := range t.links {
		if filepath.Dir(l.path) != path {
			continue
		}
		dir = l.parent
		if err := fileio.VerifyDirectory(path, dir); err != nil {
			return err
		}
		name := filepath.Base(l.path)
		if target, err := dir.Readlink(name); err != nil || target != l.target {
			return errors.Join(fmt.Errorf("%s isn't the link EvalSpan made any more", l.path), err)
		}
		keep[name] = true
	}
	if dir == nil {
		return fmt.Errorf("no sign-in link was created in %s", path)
	}
	entries, err := fs.ReadDir(dir.FS(), ".")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !keep[entry.Name()] {
			if err := dir.RemoveAll(entry.Name()); err != nil {
				return err
			}
		}
	}
	return fileio.VerifyDirectory(path, dir)
}

func (t *trialHome) unlink() error {
	var errs []error
	for _, l := range t.links {
		errs = append(errs, l.remove(), l.parent.Close())
	}
	return errors.Join(errs...)
}

type Prepared struct {
	h              *Harness
	home           *trialHome
	privateTmp     string
	trialTmp       string
	req            Request
	SignIn         SignIn
	LiveAfterStop  bool
	observedSkills *[]string
	removed        bool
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
	req.RealHome = realHome
	p := &Prepared{h: h, home: home, req: req}
	fail := func(err error) (*Prepared, error) {
		return nil, errors.Join(err, p.Close())
	}
	if h.PrivateTempVar != "" {
		p.privateTmp, err = os.MkdirTemp("/tmp", "cc-")
		if err != nil {
			return fail(err)
		}
		p.req.PrivateTemp = p.privateTmp
	}
	if h.TrialTemp {
		if p.trialTmp, err = req.Folders.MakeTemp(); err != nil {
			return fail(err)
		}
	}
	for _, rel := range h.OwnDirs {
		if err := home.own(rel); err != nil {
			return fail(err)
		}
	}
	for _, rel := range h.Links {
		target := realHome + "/" + rel
		if h.LinkTarget != nil {
			if target, err = h.LinkTarget(rel, h.Getenv); err != nil {
				return fail(err)
			}
		}
		if err := home.link(rel, target); err != nil {
			return fail(err)
		}
	}
	signIn, err := p.status(ctx)
	if err != nil {
		return fail(err)
	}
	p.SignIn = signIn
	if !signIn.LoggedIn {
		return fail(&Problem{Code: "harness_signed_out", Message: h.Label + " reports that it isn't signed in from the trial home. Sign in with " + h.SignIn() + ", then run again"})
	}
	for _, rel := range h.OwnDirs {
		if err := home.clearExceptLinks(rel); err != nil {
			return fail(&Problem{Code: "signin_path_taken", Message: fmt.Sprintf("%s in the trial home couldn't be reset to only the sign-in link after the sign-in check: %v", rel, err)})
		}
	}
	if h.CheckModel != nil {
		if err := h.CheckModel(req.Model, func(args ...string) ([]byte, error) { return p.capture(ctx, captureStdout, args...) }); err != nil {
			return fail(err)
		}
	}
	return p, nil
}

func (h *Harness) CheckSignIn(ctx context.Context, folders *trial.Folders, model string) (SignIn, error) {
	p, err := h.Prepare(ctx, Request{Folders: folders, Model: model})
	if err != nil {
		return SignIn{}, err
	}
	return p.SignIn, p.Close()
}

func (p *Prepared) PrivateTemp() string { return p.privateTmp }

func (p *Prepared) TmpDir() string { return p.tmpdir() }

func (p *Prepared) RealHome() string { return p.req.RealHome }

func (p *Prepared) ObservedSkills() *[]string {
	if p.observedSkills == nil {
		return nil
	}
	cloned := slices.Clone(*p.observedSkills)
	return &cloned
}

func (h *Harness) requestEnv(home, tmpdir, privateTmp string, extra map[string]string) []string {
	env := h.baseEnv(home)
	env = append(env, "TMPDIR="+tmpdir, "SHELL="+h.Zsh)
	if privateTmp != "" && h.PrivateTempVar != "" {
		env = append(env, h.PrivateTempVar+"="+privateTmp)
	}
	for k, v := range extra {
		env = append(env, k+"="+v)
	}
	return env
}

func (p *Prepared) tmpdir() string {
	if p.trialTmp != "" {
		return p.trialTmp
	}
	return p.req.Folders.Root
}

type captureStream int

const (
	captureStdout captureStream = iota
	captureStderr
)

func (p *Prepared) launch(ctx context.Context, stream captureStream, args ...string) *exec.Cmd {
	return p.h.launchWith(ctx, p.home.dir, p.tmpdir(), p.req.Folders.Workspace, p.privateTmp, p.req.Env, nil, nil, p.h.BypassLoopbackProxy, stream, args...)
}

var exportName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

var providerSwitches = []string{"ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY", "CLAUDE_CODE_OAUTH_TOKEN"}

func (p *Prepared) launchWith(ctx context.Context, exports map[string]string, bypassProxy bool, stream captureStream, args ...string) *exec.Cmd {
	return p.h.launchWith(ctx, p.home.dir, p.tmpdir(), p.req.Folders.Workspace, p.privateTmp, p.req.Env, exports, fakeBinDirs(p.req.Fakes), bypassProxy, stream, args...)
}

func fakeBinDirs(fakes []trial.StagedFake) []string {
	var dirs []string
	for _, fk := range fakes {
		if fk.Source == plan.FakeSourceEvalSpan && fk.ProgramDir != "" && !slices.Contains(dirs, fk.ProgramDir) {
			dirs = append(dirs, fk.ProgramDir)
		}
	}
	return dirs
}

func (h *Harness) launchWith(ctx context.Context, home, tmpdir, workspace, privateTmp string, reqEnv, exports map[string]string, prependPath []string, bypassProxy bool, stream captureStream, args ...string) *exec.Cmd {
	script := `unset PI_CODING_AGENT_DIR CLAUDE_CONFIG_DIR EVALSPAN_HOME && export HOME="$1" TMPDIR="$2"`
	names := slices.Sorted(maps.Keys(h.HomeVars))
	for _, name := range names {
		script += " " + name + `="$1/` + h.HomeVars[name] + `"`
	}
	positional := []string{home, tmpdir}
	if len(prependPath) > 0 {
		positional = append(positional, strings.Join(prependPath, ":"))
		script += fmt.Sprintf(` && export PATH="${%d}${PATH:+:$PATH}"`, len(positional))
	}
	if len(exports) > 0 {
		script += " && unset " + strings.Join(providerSwitches, " ") + " && export"
		for _, name := range slices.Sorted(maps.Keys(exports)) {
			if !exportName.MatchString(name) {
				panic("harness: invalid variable name " + name)
			}
			positional = append(positional, exports[name])
			script += fmt.Sprintf(` %s="${%d}"`, name, len(positional))
		}
	}
	if bypassProxy {
		script += ` && export NO_PROXY="127.0.0.1${NO_PROXY:+,$NO_PROXY}${no_proxy:+,$no_proxy}" && export no_proxy="$NO_PROXY"`
	}
	redirect := ""
	switch stream {
	case captureStdout:
		redirect = " 1>&3 3>&-"
	case captureStderr:
		redirect = " 2>&3 3>&-"
	}
	script += fmt.Sprintf(` && shift %d && exec "$@"`+redirect, len(positional))
	all := append(append([]string{"-c", script, "launch"}, positional...), h.Program)
	all = append(all, args...)
	cmd := exec.CommandContext(ctx, h.Zsh, all...) //nolint:gosec // G204: the trial starts the selected harness from the trial's shell environment.
	cmd.Dir = workspace
	cmd.Env = h.requestEnv(home, tmpdir, privateTmp, reqEnv)
	cmd.SysProcAttr = &unix.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return unix.Kill(-cmd.Process.Pid, unix.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second
	return cmd
}

func (p *Prepared) capture(parent context.Context, stream captureStream, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(parent, statusTimeout)
	defer cancel()
	cmd := p.launch(ctx, stream, args...)
	name := p.h.Binary + " " + strings.Join(args, " ")
	return captureCommand(parent, ctx, cancel, cmd, name, false)
}

func captureCommand(parent, ctx context.Context, cancel context.CancelFunc, cmd *exec.Cmd, name string, launchCheck bool) ([]byte, error) {
	drainTimeout := cmd.WaitDelay
	reader, writer, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	cmd.ExtraFiles = []*os.File{writer}
	out := &capture.Buffer{Limit: maxCommandOutput, OnTruncate: cancel}
	if err := cmd.Start(); err != nil {
		return nil, errors.Join(err, writer.Close(), reader.Close())
	}
	closeErr := writer.Close()
	copied := make(chan error, 1)
	go func() {
		_, err := io.Copy(out, reader)
		copied <- err
	}()
	waitErr := cmd.Wait()
	live, remaining, groupErr := KillGroup(cmd.Process.Pid)
	if groupErr != nil {
		groupErr = fmt.Errorf("terminate %s process group: %w", name, groupErr)
	}
	drain, stopDrain := context.WithTimeout(ctx, drainTimeout)
	var copyErr error
	select {
	case copyErr = <-copied:
		copyErr = errors.Join(copyErr, reader.Close())
	case <-drain.Done():
		copyErr = errors.Join(drain.Err(), reader.Close(), <-copied)
	}
	stopDrain()
	if remaining {
		return nil, &Problem{Code: LiveGroupErrorCode, Message: fmt.Sprintf("the %s process group still had live members after forced stop", name)}
	}
	if parent.Err() != nil {
		return nil, parent.Err()
	}
	if launchCheck {
		if live {
			return nil, errors.New("the launch check left processes running")
		}
		if out.Truncated {
			return nil, errors.New("the launch check output exceeded its capture limit")
		}
		if err := errors.Join(closeErr, groupErr, copyErr); err != nil {
			return nil, err
		}
		return out.Bytes(), waitErr
	}
	if out.Truncated {
		return nil, &Problem{Code: "harness_signed_out", Message: fmt.Sprintf("%s printed more than %d bytes", name, maxCommandOutput)}
	}
	if ctx.Err() != nil {
		return nil, &Problem{Code: "harness_status_failed", Message: name + " didn't answer within " + statusTimeout.String()}
	}
	if ioErr := errors.Join(closeErr, groupErr, copyErr); ioErr != nil {
		return nil, &Problem{Code: "harness_status_failed", Message: fmt.Sprintf("%s couldn't finish cleanly: %v", name, ioErr)}
	}
	return out.Bytes(), waitErr
}

func (p *Prepared) status(ctx context.Context) (SignIn, error) {
	args := p.h.StatusArgs(p.req.Model)
	name := p.h.Binary + " " + strings.Join(args, " ")
	stream := captureStdout
	if p.h.StatusOnStderr {
		stream = captureStderr
	}
	out, err := p.capture(ctx, stream, args...)
	if err != nil {
		if _, ok := errors.AsType[*exec.ExitError](err); !ok {
			return SignIn{}, err
		}
	}
	s, parseErr := p.h.ParseStatus(p.req.Model, out)
	if p, ok := errors.AsType[*Problem](parseErr); ok {
		return SignIn{}, p
	}
	if parseErr != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return SignIn{}, &Problem{Code: "harness_signed_out", Message: fmt.Sprintf("%s exited with status %d from the trial home", name, exitErr.ExitCode())}
		}
		code := "harness_signed_out"
		if p.h.UnreadableStatus != "" {
			code = p.h.UnreadableStatus
		}
		return SignIn{}, &Problem{Code: code, Message: name + " didn't report whether it is signed in"}
	}
	s.LoggedIn = s.LoggedIn && err == nil
	return s, nil
}

const checkTimeout = 60 * time.Second

func (p *Prepared) LaunchCheck(ctx context.Context) error {
	if p.h.LaunchCheck == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	err := p.h.LaunchCheck(ctx, CheckRun{
		Request: p.req,
		Zsh:     p.h.Zsh,
		Launch:  p.runCheck,
		SetSkills: func(skills []string) {
			cloned := slices.Clone(skills)
			if cloned == nil {
				cloned = []string{}
			}
			p.observedSkills = &cloned
		},
	})
	if problem, ok := errors.AsType[*Problem](err); ok && problem.Code == LiveGroupErrorCode {
		return err
	}
	if err != nil && ctx.Err() == context.DeadlineExceeded {
		return &Problem{Code: "launch_check_failed", Message: fmt.Sprintf("the launch check didn't finish within %s, so %s wasn't started", checkTimeout, p.h.Label)}
	}
	if err != nil {
		return err
	}
	for _, rel := range p.h.OwnDirs {
		if err := p.home.clearExceptLinks(rel); err != nil {
			return &Problem{Code: "signin_path_taken", Message: fmt.Sprintf("%s in the trial home couldn't be reset to only the sign-in link after the launch check: %v", rel, err)}
		}
	}
	return nil
}

func (p *Prepared) runCheck(parent context.Context, exports map[string]string, args []string, stdin string) ([]byte, error) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	cmd := p.launchWith(ctx, exports, true, captureStdout, args...)
	cmd.Stdin = strings.NewReader(stdin)
	return captureCommand(parent, ctx, cancel, cmd, p.h.Label+" launch check", true)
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
	if p.privateTmp != "" {
		err = errors.Join(err, os.RemoveAll(p.privateTmp))
	}
	return err
}

func KillGroup(pgid int) (found, remaining bool, err error) {
	found = LiveMembers(pgid)
	deadline := time.Now().Add(500 * time.Millisecond)
	for {
		if err := unix.Kill(-pgid, unix.SIGKILL); err != nil && !errors.Is(err, unix.ESRCH) {
			return found, LiveMembers(pgid), err
		}
		if !LiveMembers(pgid) {
			return found, false, nil
		}
		found = true
		if time.Now().After(deadline) {
			return true, true, nil
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (h *Harness) RunDirect(ctx context.Context, req Request, events io.Writer) (started time.Time, liveAfter bool, err error) {
	tr := h.NewStream(h.Version, req, events)
	stop := func() error { return nil }
	if h.Prelaunch != nil {
		extra, stopPrelaunch, err := h.Prelaunch(req, tr)
		if err != nil {
			return time.Time{}, false, err
		}
		req.Extra = append(slices.Clone(req.Extra), extra...)
		stop = stopPrelaunch
	}
	if len(req.Fakes) != 0 {
		if err := trial.VerifyFakeTargets(req.Home, req.Fakes); err != nil {
			return time.Time{}, false, errors.Join(err, stop())
		}
	}
	args, stdin := h.Args(req)
	cmd := h.launchWith(ctx, req.Home, req.TmpDir, req.Workspace, req.PrivateTemp, req.Env, nil, fakeBinDirs(req.Fakes), h.BypassLoopbackProxy, captureStdout, args...)
	drainTimeout := cmd.WaitDelay
	var stopDeadline time.Time
	if req.StopGrace > 0 {
		cmd.Cancel = func() error {
			if !LiveMembers(cmd.Process.Pid) {
				return os.ErrProcessDone
			}
			if err := unix.Kill(-cmd.Process.Pid, unix.SIGTERM); err != nil {
				return err
			}
			stopDeadline = time.Now().Add(req.StopGrace)
			return nil
		}
		cmd.WaitDelay = req.StopGrace
	}
	cmd.Stdin = strings.NewReader(stdin)
	reader, writer, err := os.Pipe()
	if err != nil {
		return time.Time{}, false, errors.Join(err, stop())
	}
	cmd.ExtraFiles = []*os.File{writer}
	if err := cmd.Start(); err != nil {
		return time.Time{}, false, errors.Join(err, writer.Close(), reader.Close(), stop())
	}
	started = time.Now()
	closeErr := writer.Close()
	scanned := make(chan error, 1)
	go func() {
		stream := io.TeeReader(reader, req.HarnessOutput)
		sc := bufio.NewScanner(stream)
		sc.Buffer(make([]byte, 0, 64<<10), 64<<20)
		for sc.Scan() {
			tr.Line(sc.Bytes())
		}
		err := sc.Err()
		if errors.Is(err, bufio.ErrTooLong) {
			_, drainErr := io.Copy(io.Discard, stream)
			err = errors.Join(err, drainErr)
		}
		scanned <- err
	}()
	waitErr := cmd.Wait()
	var stopped error
	if !stopDeadline.IsZero() {
		stopped = ctx.Err()
		for time.Now().Before(stopDeadline) && LiveMembers(cmd.Process.Pid) {
			time.Sleep(10 * time.Millisecond)
		}
	}
	live, liveAfter, groupErr := KillGroup(cmd.Process.Pid)
	if groupErr != nil {
		groupErr = fmt.Errorf("terminate %s process group: %w", h.Label, groupErr)
	} else if live {
		groupErr = errors.New("the " + h.Label + " process group still had members after exit")
	}
	deadlineErr := reader.SetReadDeadline(time.Now().Add(drainTimeout))
	if deadlineErr != nil {
		deadlineErr = errors.Join(deadlineErr, reader.Close())
	}
	scanErr := errors.Join(closeErr, groupErr, deadlineErr, <-scanned)
	if deadlineErr == nil {
		scanErr = errors.Join(scanErr, reader.Close())
	}
	scanErr = errors.Join(scanErr, stop())
	return started, liveAfter, tr.Finish(stopped, scanErr, waitErr)
}

func (s Spec) Translate(version string, req Request, harnessOutput io.Reader, applyExtras func(Stream) error, events io.Writer) error {
	tr := s.NewStream(version, req, events)
	if applyExtras != nil {
		if err := applyExtras(tr); err != nil {
			return err
		}
	}
	sc := bufio.NewScanner(harnessOutput)
	sc.Buffer(make([]byte, 0, 64<<10), 64<<20)
	for sc.Scan() {
		tr.Line(sc.Bytes())
	}
	return tr.Finish(nil, sc.Err(), nil)
}
