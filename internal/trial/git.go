package trial

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/ivanhxlabs/evalspan/internal/fileio"
)

const gitSanitizeTimeout = 60 * time.Second

func (f *Folders) SanitizeGitHistory(parent context.Context, getenv func(string) string) error {
	if err := parent.Err(); err != nil {
		return err
	}
	if err := f.verify(); err != nil {
		return err
	}
	var gitDirs []string
	addGitDir := func(rel string) {
		rel = filepath.ToSlash(filepath.Clean(rel))
		if !slices.Contains(gitDirs, rel) {
			gitDirs = append(gitDirs, rel)
		}
	}
	err := fs.WalkDir(f.work.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		base := filepath.Base(p)
		if d.IsDir() && base == ".git" {
			addGitDir(p)
			if err := f.collectModuleGitDirs(p, addGitDir); err != nil {
				return err
			}
			return fs.SkipDir
		}
		if d.Type().IsRegular() && base == ".git" {
			target, err := f.resolveGitDirFile(p)
			if err != nil {
				return err
			}
			addGitDir(target)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("sanitize git history: scan workspace: %w", err)
	}
	for _, rel := range gitDirs {
		if err := f.sanitizeGitRepo(parent, rel, getenv); err != nil {
			return fmt.Errorf("sanitize git history (%s): %w", rel, err)
		}
	}
	return nil
}

func (f *Folders) collectModuleGitDirs(relGit string, add func(string)) error {
	modulesRel := relGit + "/modules"
	info, err := f.work.Lstat(modulesRel)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return nil
	}
	return fs.WalkDir(f.work.FS(), modulesRel, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return err
		}
		if p == modulesRel {
			return nil
		}
		if f.looksLikeGitDir(p) {
			add(p)
			if err := f.collectModuleGitDirs(p, add); err != nil {
				return err
			}
			return fs.SkipDir
		}
		return nil
	})
}

func (f *Folders) looksLikeGitDir(rel string) bool {
	headInfo, err := f.work.Lstat(rel + "/HEAD")
	if err != nil || !headInfo.Mode().IsRegular() {
		return false
	}
	objInfo, err := f.work.Lstat(rel + "/objects")
	return err == nil && objInfo.IsDir()
}

func (f *Folders) resolveGitDirFile(rel string) (string, error) {
	file, err := fileio.OpenRegular(f.work, rel)
	if err != nil {
		return "", err
	}
	data, readErr := io.ReadAll(io.LimitReader(file, 4096))
	if err := errors.Join(readErr, file.Close()); err != nil {
		return "", err
	}
	line := strings.TrimSpace(string(data))
	rawTarget, ok := strings.CutPrefix(line, "gitdir:")
	if !ok {
		return "", fmt.Errorf("%q is a .git file without a gitdir: pointer", rel)
	}
	rawTarget = strings.TrimSpace(rawTarget)
	if rawTarget == "" || filepath.IsAbs(rawTarget) {
		return "", fmt.Errorf("%q points outside the workspace (%q)", rel, rawTarget)
	}
	joined := filepath.Clean(filepath.Join(filepath.Dir(filepath.FromSlash(rel)), filepath.FromSlash(rawTarget)))
	if !filepath.IsLocal(joined) {
		return "", fmt.Errorf("%q points outside the workspace (%q)", rel, rawTarget)
	}
	slash := filepath.ToSlash(joined)
	info, err := f.work.Lstat(slash)
	if err != nil {
		return "", fmt.Errorf("%q gitdir target %q: %w", rel, slash, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%q gitdir target %q is not a folder", rel, slash)
	}
	return slash, nil
}

func (f *Folders) sanitizeGitRepo(parent context.Context, relGit string, getenv func(string) string) error {
	gitDir := filepath.Join(f.Workspace, filepath.FromSlash(relGit))
	workTree := filepath.Dir(gitDir)

	removeRel := func(sub string) error {
		target := relGit + "/" + sub
		err := f.work.RemoveAll(target)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}

	if err := removeRel("objects/info/alternates"); err != nil {
		return err
	}

	run := func(args ...string) (string, error) {
		return runGitCommand(parent, gitDir, workTree, f.Home, f.Root, getenv, args...)
	}

	remotesOut, err := run("remote")
	if err != nil {
		return fmt.Errorf("list remotes: %w", err)
	}
	for _, name := range nonEmptyLines(remotesOut) {
		if _, err := run("remote", "remove", name); err != nil {
			return fmt.Errorf("remove remote %q: %w", name, err)
		}
	}

	trackOut, trackErr := run("config", "--local", "--name-only", "--get-regexp", `^(branch\..*\.(remote|merge|pushremote)|remote\.pushdefault)$`)
	if trackErr != nil {
		var exitErr *exec.ExitError
		if !errors.As(trackErr, &exitErr) || exitErr.ExitCode() != 1 {
			return fmt.Errorf("list remote tracking config: %w", trackErr)
		}
	} else {
		for _, key := range nonEmptyLines(trackOut) {
			if _, err := run("config", "--local", "--unset-all", key); err != nil {
				return fmt.Errorf("unset %q: %w", key, err)
			}
		}
	}

	hasHead := true
	if _, err := run("rev-parse", "--verify", "--quiet", "HEAD^{commit}"); err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			return fmt.Errorf("check HEAD: %w", err)
		}
		hasHead = false
	}
	headRef := ""
	if hasHead {
		if out, err := run("symbolic-ref", "--quiet", "HEAD"); err == nil {
			headRef = strings.TrimSpace(out)
		}
	}

	refsOut, err := run("for-each-ref", "--format=%(refname)")
	if err != nil {
		return fmt.Errorf("list refs: %w", err)
	}
	for _, ref := range nonEmptyLines(refsOut) {
		if hasHead && headRef != "" && ref == headRef {
			continue
		}
		keep := false
		if hasHead && (strings.HasPrefix(ref, "refs/heads/") || strings.HasPrefix(ref, "refs/tags/")) {
			if _, ancErr := run("merge-base", "--is-ancestor", ref+"^{commit}", "HEAD"); ancErr == nil {
				keep = true
			}
		}
		if !keep {
			if _, err := run("update-ref", "-d", ref); err != nil {
				return fmt.Errorf("delete ref %q: %w", ref, err)
			}
		}
	}

	for _, rel := range []string{
		"FETCH_HEAD",
		"ORIG_HEAD",
		"MERGE_HEAD",
		"CHERRY_PICK_HEAD",
		"REVERT_HEAD",
		"BISECT_START",
		"logs",
		"info/refs",
		"objects/info/commit-graph",
		"objects/info/commit-graphs",
		"objects/pack/multi-pack-index",
	} {
		if err := removeRel(rel); err != nil {
			return err
		}
	}

	if _, err := run("reflog", "expire", "--expire=now", "--expire-unreachable=now", "--all"); err != nil {
		return fmt.Errorf("expire reflogs: %w", err)
	}
	if hasHead {
		if _, err := run("repack", "-a", "-d", "-f"); err != nil {
			return fmt.Errorf("repack reachable objects: %w", err)
		}
	} else {
		if err := removeRel("objects/pack"); err != nil {
			return err
		}
	}
	if _, err := run("prune", "--expire=now"); err != nil {
		return fmt.Errorf("prune unreachable objects: %w", err)
	}
	return nil
}

func runGitCommand(parent context.Context, gitDir, workTree, homeDir, tmpDir string, getenv func(string) string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(parent, gitSanitizeTimeout)
	defer cancel()
	fullArgs := append([]string{"-c", "core.hooksPath=/dev/null", "-c", "gc.auto=0"}, args...)
	cmd := exec.Command("git", fullArgs...) //nolint:gosec // G204: fixed git subcommands on the trial's copied workspace.
	cmd.Dir = workTree
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	pathVal := getenv("PATH")
	if pathVal == "" {
		pathVal = "/usr/local/bin:/usr/bin:/bin"
	}
	cmd.Env = []string{
		"PATH=" + pathVal,
		"HOME=" + homeDir,
		"TMPDIR=" + tmpDir,
		"TERM=dumb",
		"GIT_DIR=" + gitDir,
		"GIT_WORK_TREE=" + workTree,
		"GIT_CEILING_DIRECTORIES=" + tmpDir,
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_CONFIG_NOSYSTEM=1",
	}
	var stdout, stderr bytes.Buffer
	res, err := runCommandGroup(ctx, parent, cmd, &stdout, &stderr)
	if err != nil {
		return stdout.String(), err
	}
	if res.startErr != nil {
		return stdout.String(), res.startErr
	}
	if res.timedOut {
		return stdout.String(), fmt.Errorf("git didn't finish within %d seconds: %w", int(gitSanitizeTimeout.Seconds()), context.DeadlineExceeded)
	}
	if res.waitErr != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return stdout.String(), fmt.Errorf("%w: %s", res.waitErr, msg)
		}
		return stdout.String(), res.waitErr
	}
	return stdout.String(), nil
}

func nonEmptyLines(s string) []string {
	var out []string
	for line := range strings.SplitSeq(s, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed != "" && !slices.Contains(out, trimmed) {
			out = append(out, trimmed)
		}
	}
	return out
}
