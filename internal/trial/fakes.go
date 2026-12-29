package trial

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/ivanhxlabs/evalspan/internal/capture"
	"github.com/ivanhxlabs/evalspan/internal/fileio"
	"github.com/ivanhxlabs/evalspan/internal/home"
	"github.com/ivanhxlabs/evalspan/internal/plan"
)

const fakeProbeTimeout = 10 * time.Second

type StagedFake struct {
	Operation  string          `json:"operation"`
	Command    string          `json:"command"`
	Source     plan.FakeSource `json:"source"`
	Expected   string          `json:"expected"`
	ProgramDir string          `json:"programDir"`
	StateDir   string          `json:"stateDir,omitempty"`
	SHA256     string          `json:"sha256,omitempty"`
}

func (f *Folders) StageFakes(ctx context.Context, fakes []plan.Fake, getenv func(string) string) ([]StagedFake, error) {
	if len(fakes) == 0 {
		return nil, nil
	}
	if err := f.verify(); err != nil {
		return nil, err
	}
	var evalspanFakes []plan.Fake
	for _, fk := range fakes {
		if fk.Program != "" {
			evalspanFakes = append(evalspanFakes, fk)
		}
	}
	if len(evalspanFakes) > 0 {
		if err := f.checkConflictingFakes(ctx, evalspanFakes, getenv); err != nil {
			return nil, err
		}
		if err := f.stageEvalSpanFakes(evalspanFakes); err != nil {
			return nil, err
		}
	}
	staged := make([]StagedFake, 0, len(fakes))
	for _, fk := range fakes {
		if fk.Program != "" {
			stateDir := filepath.Join(f.Home, plan.FakeStageDir, fk.Command)
			progDir := filepath.Join(stateDir, "bin")
			staged = append(staged, StagedFake{
				Operation:  fk.Operation,
				Command:    fk.Command,
				Source:     plan.FakeSourceEvalSpan,
				Expected:   filepath.Join(progDir, fk.Command),
				ProgramDir: progDir,
				StateDir:   stateDir,
				SHA256:     fk.SHA256,
			})
			continue
		}
		expected := filepath.Join(f.Home, filepath.FromSlash(fk.Path))
		progDir := filepath.Dir(expected)
		stateDir := ""
		if parent := filepath.Dir(progDir); parent != f.Home && strings.HasPrefix(parent, f.Home+"/") {
			stateDir = parent
		}
		staged = append(staged, StagedFake{
			Operation:  fk.Operation,
			Command:    fk.Command,
			Source:     plan.FakeSourceSetup,
			Expected:   expected,
			ProgramDir: progDir,
			StateDir:   stateDir,
		})
	}
	return staged, nil
}

func (f *Folders) checkConflictingFakes(ctx context.Context, fakes []plan.Fake, getenv func(string) string) error {
	if _, err := f.home.Lstat(plan.FakeStageDir); err == nil {
		return fmt.Errorf("the case's setup already created %s in the trial home, which conflicts with EvalSpan's staged fakes", plan.FakeStageDir)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	byFolded := make(map[string]plan.Fake, len(fakes))
	commands := make([]string, 0, len(fakes))
	for _, fk := range fakes {
		byFolded[strings.ToLower(fk.Command)] = fk
		commands = append(commands, fk.Command)
	}
	walkErr := fs.WalkDir(f.home.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == "." {
			return err
		}
		if d.IsDir() {
			if p == ".agents/skills" {
				return fs.SkipDir
			}
			return nil
		}
		fk, ok := byFolded[strings.ToLower(d.Name())]
		if !ok {
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return fmt.Errorf("both EvalSpan and the setup script provide command %q (found %s in the trial home)", fk.Command, p)
		}
		info, infoErr := d.Info()
		if infoErr != nil {
			return infoErr
		}
		if info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0 {
			return fmt.Errorf("both EvalSpan and the setup script provide command %q (found %s in the trial home)", fk.Command, p)
		}
		return nil
	})
	if walkErr != nil {
		return walkErr
	}
	if _, err := f.home.Lstat(".zshenv"); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	return f.checkZshenvFakes(ctx, commands, getenv)
}

func (f *Folders) checkZshenvFakes(parent context.Context, commands []string, getenv func(string) string) error {
	zsh := ""
	for _, candidate := range []string{"/bin/zsh", "/usr/bin/zsh"} {
		if unix.Access(candidate, unix.X_OK) == nil {
			zsh = candidate
			break
		}
	}
	if zsh == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(parent, fakeProbeTimeout)
	defer cancel()
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	const script = `for c in "$@"; do
  printf 'W\t%s\t%s\n' "$c" "$(whence -w -- "$c" 2>/dev/null || true)" >&3
  whence -a -p -- "$c" 2>/dev/null | while IFS= read -r p; do
    printf 'P\t%s\t%s\n' "$c" "$p" >&3
  done
done`
	args := append([]string{"-o", "NO_GLOBAL_RCS", "-c", script, "probe"}, commands...)
	cmd := exec.Command(zsh, args...) //nolint:gosec // G204: checks whether setup's .zshenv already provides a command EvalSpan is staging.
	cmd.Dir = f.Workspace
	cmd.Env = []string{"HOME=" + f.Home, "TMPDIR=" + f.Root, "TERM=dumb", "PATH=" + getenv("PATH")}
	cmd.ExtraFiles = []*os.File{w}
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	out := &capture.Buffer{Limit: MaxSetupOutput, OnTruncate: cancel}
	err = runFD3Probe(ctx, cmd, r, w, out)
	if out.Truncated {
		return fmt.Errorf("trial shell environment check exceeded %d bytes", MaxSetupOutput)
	}
	if err != nil {
		return fmt.Errorf("check trial shell environment for duplicate fake commands: %w", err)
	}
	sc := bufio.NewScanner(bytes.NewReader(out.Bytes()))
	for sc.Scan() {
		parts := strings.SplitN(sc.Text(), "\t", 3)
		if len(parts) != 3 {
			continue
		}
		kind, cmdName, val := parts[0], parts[1], parts[2]
		switch kind {
		case "W":
			if strings.HasSuffix(val, ": function") || strings.HasSuffix(val, ": alias") {
				return fmt.Errorf("both EvalSpan and the setup script provide command %q (defined in the trial's shell environment)", cmdName)
			}
		case "P":
			if pathInsideRoot(val, f.Root) {
				return fmt.Errorf("both EvalSpan and the setup script provide command %q (setup resolves it to %s)", cmdName, val)
			}
		}
	}
	return sc.Err()
}

func runFD3Probe(ctx context.Context, cmd *exec.Cmd, r, w *os.File, output io.Writer) error {
	if err := ctx.Err(); err != nil {
		return errors.Join(err, w.Close())
	}
	if err := cmd.Start(); err != nil {
		return errors.Join(err, w.Close())
	}
	closeErr := w.Close()
	drained := make(chan error, 1)
	go func() {
		_, err := io.Copy(output, r)
		drained <- err
	}()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var waitErr error
	select {
	case waitErr = <-done:
	case <-ctx.Done():
		waitErr = ctx.Err()
		if errors.Is(waitErr, context.DeadlineExceeded) {
			waitErr = fmt.Errorf("didn't finish within %d seconds: %w", int(fakeProbeTimeout.Seconds()), waitErr)
		}
		waitErr = errors.Join(waitErr, killGroup(cmd.Process.Pid))
		var exit *exec.ExitError
		if err := <-done; err != nil && !errors.As(err, &exit) {
			waitErr = errors.Join(waitErr, err)
		}
	}
	killErr := killGroupUntilGone(cmd.Process.Pid, 5*time.Second)
	deadlineErr := r.SetReadDeadline(time.Now().Add(2 * time.Second))
	if deadlineErr != nil {
		deadlineErr = errors.Join(deadlineErr, r.Close())
	}
	return errors.Join(waitErr, killErr, closeErr, deadlineErr, <-drained)
}

func pathInsideRoot(candidate, root string) bool {
	if !filepath.IsAbs(candidate) {
		return false
	}
	within := func(p, base string) bool {
		p = filepath.Clean(p)
		base = filepath.Clean(base)
		return p == base || strings.HasPrefix(p, base+"/")
	}
	if !strings.Contains(candidate, "/..") && within(candidate, root) {
		return true
	}
	realCand, err1 := home.RealPath(candidate)
	realRoot, err2 := home.RealPath(root)
	return err1 == nil && err2 == nil && within(realCand, realRoot)
}

func (f *Folders) stageEvalSpanFakes(fakes []plan.Fake) error {
	if err := f.home.Mkdir(plan.FakeStageDir, 0o700); err != nil {
		return fmt.Errorf("create staged fakes folder: %w", err)
	}
	stageRoot, err := f.home.OpenRoot(plan.FakeStageDir)
	if err != nil {
		return fmt.Errorf("open staged fakes folder: %w", err)
	}
	defer func() { _ = stageRoot.Close() }()
	stagePath := filepath.Join(f.Home, plan.FakeStageDir)
	if err := fileio.VerifyDirectory(stagePath, stageRoot); err != nil {
		return err
	}
	for _, fk := range fakes {
		if err := stageOneFake(stageRoot, fk); err != nil {
			return err
		}
	}
	return f.home.Chmod(plan.FakeStageDir, 0o500)
}

func stageOneFake(stageRoot *os.Root, fk plan.Fake) error {
	if err := stageRoot.Mkdir(fk.Command, 0o700); err != nil {
		return fmt.Errorf("stage fake %q: %w", fk.Command, err)
	}
	fakeRoot, err := stageRoot.OpenRoot(fk.Command)
	if err != nil {
		return fmt.Errorf("open staged fake %q: %w", fk.Command, err)
	}
	defer func() { _ = fakeRoot.Close() }()
	if err := fakeRoot.Mkdir("bin", 0o700); err != nil {
		return fmt.Errorf("stage fake %q bin folder: %w", fk.Command, err)
	}
	binRoot, err := fakeRoot.OpenRoot("bin")
	if err != nil {
		return fmt.Errorf("open staged fake %q bin folder: %w", fk.Command, err)
	}
	defer func() { _ = binRoot.Close() }()
	src, err := fk.Open()
	if err != nil {
		return err
	}
	dst, err := binRoot.OpenFile(fk.Command, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o700)
	if err != nil {
		return errors.Join(fmt.Errorf("create staged fake %q: %w", fk.Command, err), src.Close())
	}
	n, copyErr := io.Copy(dst, io.LimitReader(src, fileio.MaxWorkspaceFileSize+1))
	if copyErr == nil && n > fileio.MaxWorkspaceFileSize {
		copyErr = fmt.Errorf("fake %q program exceeds %d bytes", fk.Command, fileio.MaxWorkspaceFileSize)
	}
	if err := errors.Join(copyErr, dst.Close(), src.Close()); err != nil {
		return fmt.Errorf("stage fake %q: %w", fk.Command, err)
	}
	verifyFile, err := fileio.OpenRegular(binRoot, fk.Command)
	if err != nil {
		return fmt.Errorf("verify staged fake %q: %w", fk.Command, err)
	}
	h := sha256.New()
	_, readErr := io.Copy(h, io.LimitReader(verifyFile, fileio.MaxWorkspaceFileSize+1))
	if err := errors.Join(readErr, verifyFile.Close()); err != nil {
		return fmt.Errorf("verify staged fake %q: %w", fk.Command, err)
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != fk.SHA256 {
		return fmt.Errorf("staged fake %q fingerprint %s doesn't match previewed %s", fk.Command, got, fk.SHA256)
	}
	if err := binRoot.Chmod(fk.Command, 0o500); err != nil {
		return fmt.Errorf("protect staged fake %q: %w", fk.Command, err)
	}
	if err := fakeRoot.Chmod("bin", 0o500); err != nil {
		return fmt.Errorf("protect staged fake %q bin folder: %w", fk.Command, err)
	}
	return nil
}
