package trial

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/ivanhxlabs/evalspan/internal/capture"
	"github.com/ivanhxlabs/evalspan/internal/check"
	"github.com/ivanhxlabs/evalspan/internal/fileio"
	"github.com/ivanhxlabs/evalspan/internal/plan"
)

const MaxCommandOutput = 1 << 20

type CommandRun struct {
	Evidence check.CommandEvidence
	Stdout   []byte
	Stderr   []byte
}

func (f *Folders) RunCommandCheck(parent context.Context, cmdCheck check.Command, overlays []plan.Input, tampered []string, getenv func(string) string) (run CommandRun, err error) {
	run = CommandRun{
		Evidence: check.CommandEvidence{
			OverlaySHA256: cmdCheck.OverlaySHA256,
		},
	}
	if len(tampered) > 0 {
		run.Evidence.Tampered = slices.Clone(tampered)
		return run, nil
	}
	if err := parent.Err(); err != nil {
		return CommandRun{}, err
	}
	if err := f.verify(); err != nil {
		run.Evidence.LaunchError = err.Error()
		return run, nil
	}

	var randBuf [6]byte
	if _, err := rand.Read(randBuf[:]); err != nil {
		return CommandRun{}, err
	}
	scratchName := "sc-" + hex.EncodeToString(randBuf[:])
	if err := f.root.Mkdir(scratchName, 0o700); err != nil {
		return CommandRun{}, fmt.Errorf("create command scratch folder: %w", err)
	}
	scratchRoot, err := f.root.OpenRoot(scratchName)
	if err != nil {
		return CommandRun{}, errors.Join(fmt.Errorf("open command scratch folder: %w", err), f.root.RemoveAll(scratchName))
	}
	cleaned := false
	cleanup := func() error {
		if cleaned {
			return nil
		}
		cleaned = true
		chmodErr := chmodDirsOwnerRWX(scratchRoot)
		closeErr := scratchRoot.Close()
		removeErr := f.root.RemoveAll(scratchName)
		return errors.Join(chmodErr, closeErr, removeErr)
	}
	defer func() {
		if cerr := cleanup(); cerr != nil {
			err = errors.Join(err, fmt.Errorf("clean up command scratch folder: %w", cerr))
		}
	}()

	for _, sub := range []string{"work", "home", "tmp"} {
		if err := scratchRoot.Mkdir(sub, 0o700); err != nil {
			return CommandRun{}, fmt.Errorf("create command scratch %s: %w", sub, err)
		}
	}
	scratchWork, err := scratchRoot.OpenRoot("work")
	if err != nil {
		return CommandRun{}, fmt.Errorf("open command scratch workspace: %w", err)
	}
	copyErr := copyWorkspaceToScratch(f.work, scratchWork)
	if copyErr == nil {
		for _, in := range overlays {
			if err := copyOverlayInput(in, scratchWork); err != nil {
				copyErr = fmt.Errorf("overlay %q: %w", in.Entry, err)
				break
			}
		}
	}
	if copyErr == nil {
		copyErr = validateScratchSymlinks(scratchWork)
	}
	closeWorkErr := scratchWork.Close()
	if copyErr != nil {
		run.Evidence.LaunchError = copyErr.Error()
		return run, closeWorkErr
	}
	if closeWorkErr != nil {
		return CommandRun{}, closeWorkErr
	}

	scratchBase := filepath.Join(f.Root, scratchName)
	limit := time.Duration(cmdCheck.TimeoutSeconds) * time.Second
	ctx, cancel := context.WithTimeout(parent, limit)
	defer cancel()

	cmd := exec.Command(cmdCheck.Argv[0], cmdCheck.Argv[1:]...) //nolint:gosec // G204: the maintainer confirmed this command check's argv.
	cmd.Dir = filepath.Join(scratchBase, "work")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Env = commandEnv(filepath.Join(scratchBase, "home"), filepath.Join(scratchBase, "tmp"), getenv, cmdCheck.Env)

	stdoutBuf := &capture.Buffer{Limit: MaxCommandOutput}
	stderrBuf := &capture.Buffer{Limit: MaxCommandOutput}
	execRes, execErr := runCommandGroup(ctx, parent, cmd, "command check", stdoutBuf, stderrBuf)
	run.Stdout = stdoutBuf.Bytes()
	run.Stderr = stderrBuf.Bytes()
	run.Evidence.StdoutTruncated = stdoutBuf.Truncated
	run.Evidence.StderrTruncated = stderrBuf.Truncated

	if execErr != nil {
		return CommandRun{}, execErr
	}
	if err := cleanup(); err != nil {
		return CommandRun{}, fmt.Errorf("clean up command scratch folder: %w", err)
	}
	switch {
	case execRes.startErr != nil:
		run.Evidence.LaunchError = execRes.startErr.Error()
	case execRes.timedOut:
		run.Evidence.TimedOut = true
	case execRes.waitErr == nil:
		zero := 0
		run.Evidence.ExitCode = &zero
	default:
		var exitErr *exec.ExitError
		if errors.As(execRes.waitErr, &exitErr) {
			code := exitErr.ExitCode()
			run.Evidence.ExitCode = &code
		} else {
			run.Evidence.LaunchError = execRes.waitErr.Error()
		}
	}
	return run, nil
}

func commandEnv(homeDir, tmpDir string, getenv func(string) string, extra map[string]string) []string {
	env := []string{
		"HOME=" + homeDir,
		"TMPDIR=" + tmpDir,
		"TERM=dumb",
		"PATH=" + getenv("PATH"),
	}
	if lang := getenv("LANG"); lang != "" {
		env = append(env, "LANG="+lang)
	}
	for _, k := range slices.Sorted(maps.Keys(extra)) {
		env = append(env, k+"="+extra[k])
	}
	return env
}

type commandGroupResult struct {
	startErr error
	waitErr  error
	timedOut bool
}

func runCommandGroup(ctx, parent context.Context, cmd *exec.Cmd, label string, stdout, stderr io.Writer) (commandGroupResult, error) {
	if err := parent.Err(); err != nil {
		return commandGroupResult{}, err
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		return commandGroupResult{}, err
	}
	defer func() { _ = outR.Close() }()
	errR, errW, err := os.Pipe()
	if err != nil {
		_ = outW.Close()
		return commandGroupResult{}, err
	}
	defer func() { _ = errR.Close() }()

	cmd.Stdout = outW
	cmd.Stderr = errW
	if err := cmd.Start(); err != nil {
		_ = outW.Close()
		_ = errW.Close()
		return commandGroupResult{startErr: err}, nil
	}
	_ = outW.Close()
	_ = errW.Close()

	drain := func(r *os.File, dst io.Writer) <-chan struct{} {
		ch := make(chan struct{}, 1)
		go func() {
			_, _ = io.Copy(dst, r)
			ch <- struct{}{}
		}()
		return ch
	}
	outDone := drain(outR, stdout)
	errDone := drain(errR, stderr)

	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	var res commandGroupResult
	select {
	case res.waitErr = <-done:
	case <-ctx.Done():
		if parent.Err() != nil {
			_ = killGroup(cmd.Process.Pid, label)
			waitErr := <-done
			killErr := killGroupUntilGone(cmd.Process.Pid, label, 5*time.Second)
			closePipes(outR, errR, outDone, errDone)
			var exitErr *exec.ExitError
			if errors.As(waitErr, &exitErr) {
				waitErr = nil
			}
			return commandGroupResult{}, errors.Join(parent.Err(), waitErr, killErr)
		}
		res.timedOut = true
		_ = killGroup(cmd.Process.Pid, label)
		res.waitErr = <-done
	}

	killErr := killGroupUntilGone(cmd.Process.Pid, label, 5*time.Second)
	closePipes(outR, errR, outDone, errDone)
	if killErr != nil {
		return commandGroupResult{}, killErr
	}
	if parent.Err() != nil {
		return commandGroupResult{}, parent.Err()
	}
	return res, nil
}

func closePipes(outR, errR *os.File, outDone, errDone <-chan struct{}) {
	deadline := time.Now().Add(2 * time.Second)
	if err := outR.SetReadDeadline(deadline); err != nil {
		_ = outR.Close()
	}
	if err := errR.SetReadDeadline(deadline); err != nil {
		_ = errR.Close()
	}
	<-outDone
	<-errDone
}

func chmodDirsOwnerRWX(root *os.Root) error {
	return fs.WalkDir(root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err != nil || info.Mode().Perm()&0o700 == 0o700 {
			return err
		}
		return root.Chmod(p, 0o700)
	})
}

func copyWorkspaceToScratch(src, dst *os.Root) error {
	return fs.WalkDir(src.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == "." {
			return nil
		}
		typ := d.Type()
		switch {
		case typ.IsDir():
			return dst.MkdirAll(p, 0o700)
		case typ&fs.ModeSymlink != 0:
			target, err := src.Readlink(p)
			if err != nil {
				return err
			}
			if err := dst.MkdirAll(filepath.Dir(p), 0o700); err != nil {
				return err
			}
			return dst.Symlink(target, p)
		case typ.IsRegular():
			f, err := fileio.OpenRegular(src, p)
			if err != nil {
				return err
			}
			info, statErr := f.Stat()
			if statErr != nil {
				return errors.Join(statErr, f.Close())
			}
			if err := dst.MkdirAll(filepath.Dir(p), 0o700); err != nil {
				return errors.Join(err, f.Close())
			}
			out, err := dst.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm()&0o700|0o600)
			if err != nil {
				return errors.Join(err, f.Close())
			}
			_, copyErr := io.Copy(out, f)
			return errors.Join(copyErr, out.Close(), f.Close())
		default:
			return fmt.Errorf("workspace contains unsupported non-regular entry %q", p)
		}
	})
}

func validateScratchSymlinks(root *os.Root) error {
	return fs.WalkDir(root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == "." || d.Type()&fs.ModeSymlink == 0 {
			return err
		}
		target, err := root.Readlink(p)
		if err != nil {
			return err
		}
		return validateWorkspaceSymlink(p, target)
	})
}

func validateWorkspaceSymlink(linkPath, target string) error {
	if target == "" || strings.ContainsRune(target, 0) || strings.HasPrefix(target, "/") || filepath.IsAbs(target) {
		return fmt.Errorf("workspace symlink %q points outside the workspace", linkPath)
	}
	dir := filepath.ToSlash(filepath.Dir(filepath.FromSlash(linkPath)))
	depth := 0
	if dir != "." && dir != "" {
		depth = strings.Count(dir, "/") + 1
	}
	seenDown := false
	for seg := range strings.SplitSeq(target, "/") {
		switch seg {
		case "", ".":
			continue
		case "..":
			if seenDown || depth == 0 {
				return fmt.Errorf("workspace symlink %q points outside the workspace", linkPath)
			}
			depth--
		default:
			seenDown = true
		}
	}
	return nil
}

func ensureScratchDir(root *os.Root, rel string) error {
	clean := filepath.ToSlash(filepath.Clean(rel))
	if clean == "." || clean == "" {
		return nil
	}
	parts := strings.Split(clean, "/")
	cur := ""
	for _, part := range parts {
		if cur == "" {
			cur = part
		} else {
			cur = cur + "/" + part
		}
		info, err := root.Lstat(cur)
		if errors.Is(err, fs.ErrNotExist) {
			if mkErr := root.Mkdir(cur, 0o700); mkErr != nil {
				return mkErr
			}
			continue
		}
		if err != nil {
			return err
		}
		if info.Mode()&fs.ModeSymlink != 0 || !info.IsDir() {
			if rmErr := root.Remove(cur); rmErr != nil {
				return rmErr
			}
			if mkErr := root.Mkdir(cur, 0o700); mkErr != nil {
				return mkErr
			}
			continue
		}
		if info.Mode().Perm()&0o700 != 0o700 {
			if chErr := root.Chmod(cur, 0o700); chErr != nil {
				return chErr
			}
		}
	}
	return nil
}

func copyOverlayInput(in plan.Input, dst *os.Root) error {
	return in.Walk(func(rel string, content io.Reader, mode fs.FileMode) error {
		target := filepath.ToSlash(filepath.Join(in.To, filepath.FromSlash(rel)))
		if content == nil {
			return ensureScratchDir(dst, target)
		}
		if err := ensureScratchDir(dst, filepath.Dir(target)); err != nil {
			return err
		}
		if _, err := dst.Lstat(target); err == nil {
			if rmErr := dst.RemoveAll(target); rmErr != nil {
				return rmErr
			}
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		out, err := dst.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode.Perm()&0o700|0o600)
		if err != nil {
			return err
		}
		_, err = io.Copy(out, content)
		return errors.Join(err, out.Close())
	})
}
