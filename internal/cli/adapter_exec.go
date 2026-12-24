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

	"github.com/ivanhxlabs/evalspan/internal/codexcli"
	"github.com/ivanhxlabs/evalspan/internal/fileio"
	"github.com/ivanhxlabs/evalspan/internal/harness"
)

const (
	maxAdapterExecStdin = 16 << 20
	maxExtraFileBytes   = 128 << 20
	adapterStopGrace    = 10 * time.Second
)

func adapterExecFail(stderr io.Writer, code int, format string, a ...any) int {
	_, _ = fmt.Fprintf(stderr, "evalspan: "+format+"\n", a...)
	return code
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
	spec, ok := builtIn(args[0])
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
			_, _ = io.WriteString(env.Stderr, harness.FormatProblem(p.Code, p.Message))
			return exitInvalid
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

func splitRegularPath(path string) (string, string, error) {
	if path == "" || strings.HasSuffix(path, "/") {
		return "", "", fmt.Errorf("%s isn't a regular file", path)
	}
	idx := strings.LastIndexByte(path, '/')
	dir, name := ".", path
	if idx >= 0 {
		dir, name = path[:idx], path[idx+1:]
		if dir == "" {
			dir = "/"
		}
	}
	if name == "" || name == "." || name == ".." {
		return "", "", fmt.Errorf("%s isn't a regular file", path)
	}
	return dir, name, nil
}

func openRegularFile(path string) (*os.File, error) {
	dir, name, err := splitRegularPath(path)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	f, err := fileio.OpenRegular(root, name)
	if closeErr := root.Close(); err == nil && closeErr != nil {
		_ = f.Close()
		return nil, closeErr
	}
	return f, err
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
	outFile, err := openRegularFile(*wire.HarnessOutput)
	if err != nil {
		return adapterExecFail(env.Stderr, exitInvalid, "open harnessOutput %s: %v", *wire.HarnessOutput, err)
	}
	defer func() { _ = outFile.Close() }()

	var extras []harness.ExtraFile
	if wire.Extras != nil {
		if len(*wire.Extras) > 0 && spec.TranslateExtras == nil {
			return adapterExecFail(env.Stderr, exitInvalid, "%s doesn't accept extras", spec.Label)
		}
		seenNames := map[string]bool{}
		for _, p := range *wire.Extras {
			base := filepath.Base(p)
			if seenNames[base] {
				return adapterExecFail(env.Stderr, exitInvalid, "duplicate extra file name %q", base)
			}
			if spec.Name == codexcli.Name && !codexcli.ValidTelemetryName(base) {
				return adapterExecFail(env.Stderr, exitInvalid, "invalid Codex CLI extra file %q", base)
			}
			seenNames[base] = true
			f, err := openRegularFile(p)
			if err != nil {
				return adapterExecFail(env.Stderr, exitInvalid, "open extra %s: %v", p, err)
			}
			data, readErr := io.ReadAll(io.LimitReader(f, maxExtraFileBytes+1))
			closeErr := f.Close()
			if err := errors.Join(readErr, closeErr); err != nil {
				return adapterExecFail(env.Stderr, exitInvalid, "read extra %s: %v", p, err)
			}
			if len(data) > maxExtraFileBytes {
				return adapterExecFail(env.Stderr, exitInvalid, "extra %s exceeds %d bytes", p, maxExtraFileBytes)
			}
			extras = append(extras, harness.ExtraFile{Name: base, Data: data})
		}
		slices.SortFunc(extras, func(a, b harness.ExtraFile) int {
			return strings.Compare(a.Name, b.Name)
		})
	}

	deniedReads := []string{}
	if wire.DeniedReads != nil {
		deniedReads = slices.Clone(*wire.DeniedReads)
	}
	effort := ""
	if wire.Effort != nil {
		effort = *wire.Effort
	}
	req := harness.Request{
		Effort:              effort,
		VerbatimDeniedReads: deniedReads,
	}
	if err := spec.Translate(*wire.HarnessVersion, req, outFile, extras, env.Stdout); err != nil {
		return adapterExecFail(env.Stderr, 1, "%v", err)
	}
	return exitOK
}

func openHarnessOutputForWrite(path string) (*os.File, error) {
	dir, name, err := splitRegularPath(path)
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
	var privateTmp string
	var realHome string
	var trialRoot string
	var extrasDir string
	var extraTools []string
	if wire.BuiltIn != nil {
		realHome = wire.BuiltIn.RealHome
		privateTmp = wire.BuiltIn.PrivateTemp
		trialRoot = wire.BuiltIn.TrialRoot
		extrasDir = wire.BuiltIn.ExtrasDir
		extraTools = slices.Clone(wire.BuiltIn.ExtraTools)
	}
	findHome := realHome
	if findHome == "" {
		probeHome, err := os.MkdirTemp("", "eh-")
		if err != nil {
			return adapterExecFail(env.Stderr, exitInternal, "create probe home: %v", err)
		}
		defer func() { _ = os.RemoveAll(probeHome) }()
		findHome = probeHome
	}
	installed, err := spec.FindContext(ctx, func(key string) string {
		if key == "HOME" {
			return findHome
		}
		return env.Getenv(key)
	})
	if err != nil {
		var p *harness.Problem
		if errors.As(err, &p) {
			_, _ = io.WriteString(env.Stderr, harness.FormatProblem(p.Code, p.Message))
			return exitInvalid
		}
		return adapterExecFail(env.Stderr, exitInternal, "%v", err)
	}
	installed.Getenv = env.Getenv

	outFile, err := openHarnessOutputForWrite(*wire.HarnessOutput)
	if err != nil {
		_, _ = io.WriteString(env.Stderr, harness.FormatProblem(harness.StorageErrorCode, fmt.Sprintf("open harnessOutput %s: %v", *wire.HarnessOutput, err)))
		return exitInternal
	}

	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()

	rawWriter := &execStorageWriter{file: outFile, cancel: cancelRun}

	if spec.PrivateTempVar != "" && privateTmp == "" {
		privateTmp, err = os.MkdirTemp("/tmp", "cc-")
		if err != nil {
			_ = outFile.Close()
			return adapterExecFail(env.Stderr, exitInternal, "create private temp: %v", err)
		}
		defer func() { _ = os.RemoveAll(privateTmp) }()
	}

	tmpdir := env.Getenv("TMPDIR")
	if !filepath.IsAbs(tmpdir) {
		tmpdir = "/tmp"
	}
	if spec.TrialTemp && pathWithin(*wire.Home, tmpdir) {
		ownTmp, err := os.MkdirTemp("", "et-")
		if err != nil {
			_ = outFile.Close()
			return adapterExecFail(env.Stderr, exitInternal, "create temp dir: %v", err)
		}
		defer func() { _ = os.RemoveAll(ownTmp) }()
		tmpdir = ownTmp
	}

	var saveExtra func(name string, src io.Reader) error
	var extraRoot *os.Root
	var extraMu sync.Mutex
	var extraStorageErr error
	if extrasDir != "" {
		extraRoot, err = openPrivateDirRoot(extrasDir)
		if err != nil {
			_ = outFile.Close()
			_, _ = io.WriteString(env.Stderr, harness.FormatProblem(harness.StorageErrorCode, fmt.Sprintf("open extrasDir %s: %v", extrasDir, err)))
			return exitInternal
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
	var denied []string
	if wire.Denied != nil {
		denied = slices.Clone(*wire.Denied)
	}
	req := harness.Request{
		Prompt:        *wire.Prompt,
		Model:         *wire.Model,
		Effort:        effort,
		Env:           wire.Env,
		Home:          *wire.Home,
		Workspace:     *wire.Workspace,
		TrialRoot:     trialRoot,
		TmpDir:        tmpdir,
		HarnessOutput: rawWriter,
		StopGrace:     adapterStopGrace,
		Save:          saveExtra,
		Extra:         extraTools,
		Denied:        denied,
		PrivateTemp:   privateTmp,
		RealHome:      realHome,
	}
	liveAfter, runErr := installed.RunDirect(runCtx, req, env.Stdout)
	closeErr := outFile.Close()
	extraMu.Lock()
	exErr := extraStorageErr
	extraMu.Unlock()
	if storageErr := errors.Join(rawWriter.Err(), closeErr, exErr); storageErr != nil {
		_, _ = io.WriteString(env.Stderr, harness.FormatProblem(harness.StorageErrorCode, fmt.Sprintf("saving harness output: %v", storageErr)))
		return exitInternal
	}
	if liveAfter {
		_, _ = io.WriteString(env.Stderr, harness.FormatProblem(harness.LiveGroupErrorCode, "the "+spec.Label+" process group still had live members after forced stop"))
		return 1
	}
	if runErr != nil {
		return adapterExecFail(env.Stderr, 1, "%v", runErr)
	}
	return exitOK
}
