package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/ivanhxlabs/evalspan/internal/builtin"
	"github.com/ivanhxlabs/evalspan/internal/fileio"
	"github.com/ivanhxlabs/evalspan/internal/harness"
	"github.com/ivanhxlabs/evalspan/internal/trial"
)

const (
	maxAdapterExecStdin = 16 << 20
	adapterStopGrace    = 10 * time.Second
)

func adapterExecFail(stderr io.Writer, code int, format string, a ...any) int {
	_, _ = fmt.Fprintf(stderr, "evalspan: "+format+"\n", a...)
	return code
}

func adapterExecProblem(stderr io.Writer, exit int, code, message string) int {
	if err := json.NewEncoder(stderr).Encode(harness.Problem{Code: code, Message: message}); err != nil {
		return exitInternal
	}
	return exit
}

func adapterExecMain(args []string, env Env) (code int) {
	defer func() {
		if r := recover(); r != nil {
			_, _ = fmt.Fprintf(env.Stderr, "evalspan: internal error: %v\n%s", r, debug.Stack())
			code = exitInternal
		}
	}()
	for _, a := range args {
		if a == "--" || strings.HasPrefix(a, "-") {
			return adapterExecFail(env.Stderr, exitInvalid, "adapter-exec accepts no flags: %q", a)
		}
	}
	if len(args) != 2 {
		return adapterExecFail(env.Stderr, exitInvalid, "usage: evalspan adapter-exec <name> describe|run|translate")
	}
	spec, ok := builtin.Lookup(args[0])
	if !ok {
		return adapterExecFail(env.Stderr, exitInvalid, "unknown built-in adapter %q", args[0])
	}
	switch args[1] {
	case "describe":
		return adapterExecDescribe(spec, env)
	case "run":
		return adapterExecRun(spec, env)
	case "translate":
		return adapterExecTranslate(spec, env)
	default:
		return adapterExecFail(env.Stderr, exitInvalid, "unknown adapter-exec subcommand %q", args[1])
	}
}

func adapterExecDescribe(spec harness.Spec, env Env) int {
	installed, err := spec.Find(env.Getenv)
	if err != nil {
		var p *harness.Problem
		if errors.As(err, &p) {
			return adapterExecProblem(env.Stderr, exitInvalid, p.Code, p.Message)
		}
		_, _ = fmt.Fprintf(env.Stderr, "evalspan: %v\n", err)
		return exitInternal
	}
	desc := harness.BuildDescription(spec, installed.Version)
	data, err := json.Marshal(desc)
	if err != nil {
		_, _ = fmt.Fprintf(env.Stderr, "evalspan: encode describe: %v\n", err)
		return exitInternal
	}
	if _, err := env.Stdout.Write(append(data, '\n')); err != nil {
		_, _ = fmt.Fprintf(env.Stderr, "evalspan: write describe: %v\n", err)
		return exitInternal
	}
	return exitOK
}

func readBoundedStdin(r io.Reader) ([]byte, error) {
	if r == nil {
		return nil, errors.New("no stdin")
	}
	data, err := io.ReadAll(io.LimitReader(r, maxAdapterExecStdin+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxAdapterExecStdin {
		return nil, fmt.Errorf("stdin exceeded %d bytes", maxAdapterExecStdin)
	}
	return data, nil
}

func adapterExecTranslate(spec harness.Spec, env Env) int {
	raw, err := readBoundedStdin(env.Stdin)
	if err != nil {
		return adapterExecFail(env.Stderr, exitInvalid, "read stdin: %v", err)
	}
	wire, err := harness.DecodeTranslateRequest(spec, raw)
	if err != nil {
		return adapterExecFail(env.Stderr, exitInvalid, "%v", err)
	}
	outFile, err := fileio.OpenRegularPath(*wire.HarnessOutput)
	if err != nil {
		return adapterExecFail(env.Stderr, exitInvalid, "open harnessOutput %s: %v", *wire.HarnessOutput, err)
	}
	defer func() { _ = outFile.Close() }()

	var applyExtras func(harness.Stream) error
	if wire.Extras != nil && len(*wire.Extras) > 0 {
		if spec.ReadExtras == nil {
			return adapterExecFail(env.Stderr, exitInvalid, "%s doesn't accept extras", spec.Label)
		}
		applyExtras, err = spec.ReadExtras(*wire.Extras)
		if err != nil {
			return adapterExecFail(env.Stderr, exitInvalid, "%v", err)
		}
	}

	deniedReads := []string{}
	if wire.DeniedReads != nil {
		deniedReads = slices.Clone(*wire.DeniedReads)
	}
	effort := ""
	if wire.Effort != nil {
		effort = *wire.Effort
	}
	prompt := ""
	if wire.Prompt != nil {
		prompt = *wire.Prompt
	}
	var skills []trial.StagedSkill
	if wire.Skills != nil {
		skills = slices.Clone(*wire.Skills)
	}
	req := harness.Request{
		Prompt:              prompt,
		PromptOmitted:       wire.Prompt == nil,
		Effort:              effort,
		VerbatimDeniedReads: deniedReads,
		Skills:              skills,
	}
	if err := spec.Translate(*wire.HarnessVersion, req, outFile, applyExtras, env.Stdout); err != nil {
		return adapterExecFail(env.Stderr, 1, "%v", err)
	}
	return exitOK
}

func openHarnessOutputForWrite(path string, inherited bool) (*os.File, error) {
	if inherited {
		var st unix.Stat_t
		if err := unix.Fstat(3, &st); err != nil {
			return nil, fmt.Errorf("stat inherited output: %w", err)
		}
		if st.Mode&unix.S_IFMT != unix.S_IFREG || int(st.Uid) != os.Geteuid() || st.Mode&0o777 != 0o600 || st.Nlink != 1 {
			return nil, errors.New("inherited harness output isn't a private regular file")
		}
		return os.NewFile(3, path), nil
	}
	dir, name, err := fileio.SplitRegularPath(path)
	if err != nil {
		return nil, err
	}
	dirfd, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: dir, Err: err}
	}
	defer func() { _ = unix.Close(dirfd) }()
	var dirSt unix.Stat_t
	if err := unix.Fstat(dirfd, &dirSt); err != nil {
		return nil, &os.PathError{Op: "stat", Path: dir, Err: err}
	}
	sticky := dirSt.Mode&unix.S_ISVTX != 0
	if int(dirSt.Uid) != os.Geteuid() && !sticky {
		return nil, fmt.Errorf("%s is owned by user %d, not you", dir, dirSt.Uid)
	}
	if dirSt.Mode&0o022 != 0 && !sticky {
		return nil, fmt.Errorf("%s is writable by the group or others", dir)
	}
	fd, err := unix.Openat(dirfd, name, unix.O_WRONLY|unix.O_CREAT|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	f := os.NewFile(uintptr(fd), path)
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		_ = f.Close()
		return nil, &os.PathError{Op: "stat", Path: path, Err: err}
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG {
		_ = f.Close()
		return nil, fmt.Errorf("%s isn't a regular file", path)
	}
	if int(st.Uid) != os.Geteuid() {
		_ = f.Close()
		return nil, fmt.Errorf("%s is owned by user %d, not you", path, st.Uid)
	}
	if st.Mode&0o022 != 0 {
		_ = f.Close()
		return nil, fmt.Errorf("%s is writable by the group or others", path)
	}
	if st.Nlink != 1 {
		_ = f.Close()
		return nil, fmt.Errorf("%s must have exactly one hard link", path)
	}
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return nil, err
	}
	if err := f.Truncate(0); err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

type execStorageWriter struct {
	mu     sync.Mutex
	file   *os.File
	cancel context.CancelFunc
	err    error
}

func (w *execStorageWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.err != nil {
		return 0, w.err
	}
	n, err := w.file.Write(p)
	if err != nil {
		w.err = err
		w.cancel()
	}
	return n, err
}

func (w *execStorageWriter) Err() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.err
}

func openPrivateDirRoot(path string) (*os.Root, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	f := os.NewFile(uintptr(fd), path)
	defer func() { _ = f.Close() }()
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return nil, &os.PathError{Op: "stat", Path: path, Err: err}
	}
	if int(st.Uid) != os.Geteuid() {
		return nil, fmt.Errorf("%s is owned by user %d, not you", path, st.Uid)
	}
	if st.Mode&0o022 != 0 {
		return nil, fmt.Errorf("%s is writable by the group or others", path)
	}
	pinnedInfo, err := f.Stat()
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	rootInfo, err := root.Stat(".")
	if err != nil || !os.SameFile(pinnedInfo, rootInfo) {
		_ = root.Close()
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("%s changed while opening it", path)
	}
	return root, nil
}

func pathWithin(child, parent string) bool {
	check := func(c, p string) bool {
		c = filepath.Clean(c)
		p = filepath.Clean(p)
		if p == "/" {
			return strings.HasPrefix(c, "/")
		}
		return c == p || strings.HasPrefix(c, p+"/")
	}
	if check(child, parent) {
		return true
	}
	rc, errC := filepath.EvalSymlinks(child)
	rp, errP := filepath.EvalSymlinks(parent)
	if errC == nil && errP == nil && check(rc, rp) {
		return true
	}
	return false
}

func adapterExecRun(spec harness.Spec, env Env) int {
	ctx, stopSignals := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stopSignals()

	raw, err := readBoundedStdin(env.Stdin)
	if err != nil {
		return adapterExecFail(env.Stderr, exitInvalid, "read stdin: %v", err)
	}
	wire, err := harness.DecodeRunRequest(spec, raw)
	if err != nil {
		return adapterExecFail(env.Stderr, exitInvalid, "%v", err)
	}
	code, err := runAdapter(ctx, spec, env, wire)
	if err == nil {
		return code
	}
	if p, ok := errors.AsType[*harness.Problem](err); ok {
		return adapterExecProblem(env.Stderr, code, p.Code, err.Error())
	}
	return adapterExecFail(env.Stderr, code, "%v", err)
}

func runAdapter(ctx context.Context, spec harness.Spec, env Env, wire harness.RunWireRequest) (code int, err error) {
	removeTemp := func(path string) {
		if cleanupErr := os.RemoveAll(path); cleanupErr != nil {
			err = errors.Join(err, fmt.Errorf("remove temporary directory: %w", cleanupErr))
			if code == exitOK {
				code = exitInternal
			}
		}
	}
	var privateTmp string
	var realHome string
	var trialRoot string
	var extrasDir string
	var extraTools []string
	var refuseTools []string
	var agentsFile string
	var toolsRestricted bool
	var maxTurns *int
	var timeoutSeconds *int
	var fakes []trial.StagedFake
	if wire.BuiltIn != nil {
		realHome = wire.BuiltIn.RealHome
		privateTmp = wire.BuiltIn.PrivateTemp
		trialRoot = wire.BuiltIn.TrialRoot
		extrasDir = wire.BuiltIn.ExtrasDir
		extraTools = slices.Clone(wire.BuiltIn.ExtraTools)
		refuseTools = slices.Clone(wire.BuiltIn.RefuseTools)
		agentsFile = wire.BuiltIn.AgentsFile
		toolsRestricted = wire.BuiltIn.ToolsRestricted
		fakes = slices.Clone(wire.BuiltIn.Fakes)
		if wire.BuiltIn.MaxTurns != nil {
			mt := *wire.BuiltIn.MaxTurns
			maxTurns = &mt
		}
		if wire.BuiltIn.TimeoutSeconds != nil {
			ts := *wire.BuiltIn.TimeoutSeconds
			timeoutSeconds = &ts
		}
		if wire.BuiltIn.InheritOutput || wire.BuiltIn.ObserveLaunch {
			flags, err := unix.FcntlInt(3, unix.F_GETFD, 0)
			if err != nil {
				return exitInvalid, fmt.Errorf("check inherited descriptor: %w", err)
			}
			if flags&unix.FD_CLOEXEC != 0 {
				return exitInvalid, errors.New("missing inherited descriptor")
			}
			if _, err := unix.FcntlInt(3, unix.F_SETFD, unix.FD_CLOEXEC); err != nil {
				return exitInvalid, fmt.Errorf("isolate inherited descriptor: %w", err)
			}
		}
		if wire.BuiltIn.ObserveLaunch {
			var st unix.Stat_t
			if err := unix.Fstat(3, &st); err != nil {
				return exitInvalid, fmt.Errorf("stat launch observer: %w", err)
			}
			if st.Mode&unix.S_IFMT != unix.S_IFIFO {
				return exitInvalid, errors.New("launch observer must be a pipe")
			}
		}
	}
	findHome := realHome
	if findHome == "" {
		probeHome, err := os.MkdirTemp("", "eh-")
		if err != nil {
			return exitInternal, fmt.Errorf("create probe home: %w", err)
		}
		defer removeTemp(probeHome)
		findHome = probeHome
	}
	installed, err := spec.FindContext(ctx, func(key string) string {
		if key == "HOME" {
			return findHome
		}
		return env.Getenv(key)
	})
	if err != nil {
		if _, ok := errors.AsType[*harness.Problem](err); ok {
			return exitInvalid, err
		}
		return exitInternal, err
	}
	installed.Getenv = env.Getenv

	outFile, err := openHarnessOutputForWrite(*wire.HarnessOutput, wire.BuiltIn != nil && wire.BuiltIn.InheritOutput)
	if err != nil {
		return exitInternal, &harness.Problem{Code: harness.StorageErrorCode, Message: fmt.Sprintf("open harnessOutput %s: %v", *wire.HarnessOutput, err)}
	}

	var runCtx context.Context
	var cancelRun context.CancelFunc
	if timeoutSeconds != nil {
		runCtx, cancelRun = context.WithTimeout(ctx, time.Duration(*timeoutSeconds)*time.Second)
	} else {
		runCtx, cancelRun = context.WithCancel(ctx)
	}
	defer cancelRun()

	rawWriter := &execStorageWriter{file: outFile, cancel: cancelRun}

	if spec.PrivateTempVar != "" && privateTmp == "" {
		privateTmp, err = os.MkdirTemp("/tmp", "cc-")
		if err != nil {
			return exitInternal, errors.Join(fmt.Errorf("create private temp: %w", err), outFile.Close())
		}
		defer removeTemp(privateTmp)
	}

	tmpdir := env.Getenv("TMPDIR")
	if !filepath.IsAbs(tmpdir) {
		tmpdir = "/tmp"
	}
	if spec.TrialTemp && pathWithin(*wire.Home, tmpdir) {
		ownTmp, err := os.MkdirTemp("", "et-")
		if err != nil {
			return exitInternal, errors.Join(fmt.Errorf("create temp dir: %w", err), outFile.Close())
		}
		defer removeTemp(ownTmp)
		tmpdir = ownTmp
	}

	var saveExtra func(name string, src io.Reader) error
	var extraRoot *os.Root
	var extraMu sync.Mutex
	var extraStorageErr error
	if extrasDir != "" {
		extraRoot, err = openPrivateDirRoot(extrasDir)
		if err != nil {
			return exitInternal, errors.Join(&harness.Problem{Code: harness.StorageErrorCode, Message: fmt.Sprintf("open extrasDir %s: %v", extrasDir, err)}, outFile.Close())
		}
		defer func() { _ = extraRoot.Close() }()
		saveExtra = func(name string, src io.Reader) error {
			extraMu.Lock()
			prevErr := extraStorageErr
			extraMu.Unlock()
			if prevErr != nil {
				return prevErr
			}
			f, err := extraRoot.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
			if err != nil {
				extraMu.Lock()
				extraStorageErr = err
				extraMu.Unlock()
				cancelRun()
				return err
			}
			w := &execStorageWriter{file: f, cancel: cancelRun}
			_, copyErr := io.Copy(w, src)
			saveErr := errors.Join(w.Err(), f.Close())
			if saveErr != nil {
				extraMu.Lock()
				extraStorageErr = errors.Join(extraStorageErr, saveErr)
				extraMu.Unlock()
				cancelRun()
				return saveErr
			}
			return copyErr
		}
	}

	effort := ""
	if wire.Effort != nil {
		effort = *wire.Effort
	}
	appendSystem := ""
	if wire.AppendSystemPrompt != nil {
		appendSystem = *wire.AppendSystemPrompt
	}
	var disallowed []string
	if wire.DisallowedTools != nil {
		disallowed = slices.Clone(*wire.DisallowedTools)
	}
	var denied []string
	if wire.Denied != nil {
		denied = slices.Clone(*wire.Denied)
	}
	var skills []trial.StagedSkill
	if wire.Skills != nil {
		skills = slices.Clone(*wire.Skills)
	}
	var addDirs []trial.StagedDir
	if wire.AddDirs != nil {
		addDirs = slices.Clone(*wire.AddDirs)
	}
	req := harness.Request{
		Prompt:             *wire.Prompt,
		AppendSystemPrompt: appendSystem,
		Model:              *wire.Model,
		Effort:             effort,
		MaxTurns:           maxTurns,
		Env:                wire.Env,
		Home:               *wire.Home,
		Workspace:          *wire.Workspace,
		TrialRoot:          trialRoot,
		TmpDir:             tmpdir,
		HarnessOutput:      rawWriter,
		StopGrace:          adapterStopGrace,
		Save:               saveExtra,
		Tools:              *wire.Tools,
		ToolsRestricted:    toolsRestricted || len(*wire.Tools) > 0,
		DisallowedTools:    disallowed,
		Extra:              extraTools,
		RefuseTools:        refuseTools,
		AgentsFile:         agentsFile,
		Denied:             denied,
		Skills:             skills,
		AddDirs:            addDirs,
		Fakes:              fakes,
		PrivateTemp:        privateTmp,
		RealHome:           realHome,
	}
	started, liveAfter, runErr := installed.RunDirect(runCtx, req, env.Stdout)
	if wire.BuiltIn != nil && wire.BuiltIn.ObserveLaunch && !started.IsZero() {
		observer := os.NewFile(3, "harness launch")
		_, writeErr := fmt.Fprintln(observer, started.UTC().Format(time.RFC3339Nano))
		runErr = errors.Join(runErr, writeErr, observer.Close())
	}
	closeErr := outFile.Close()
	extraMu.Lock()
	exErr := extraStorageErr
	extraMu.Unlock()
	storageErr := errors.Join(rawWriter.Err(), closeErr, exErr)
	if liveAfter {
		return 1, errors.Join(&harness.Problem{Code: harness.LiveGroupErrorCode, Message: "the " + spec.Label + " process group still had live members after forced stop"}, storageErr, runErr)
	}
	if storageErr != nil {
		return exitInternal, errors.Join(&harness.Problem{Code: harness.StorageErrorCode, Message: fmt.Sprintf("saving harness output: %v", storageErr)}, runErr)
	}
	if runErr != nil {
		return 1, runErr
	}
	return exitOK, nil
}
