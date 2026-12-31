package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...) //nolint:gosec // G204: test helper runs fixed git subcommands on a temp repo.
	cmd.Dir = dir
	cmd.Env = []string{
		"PATH=/usr/local/bin:/usr/bin:/bin",
		"HOME=" + dir,
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=EvalSpan Test",
		"GIT_AUTHOR_EMAIL=test@example.invalid",
		"GIT_COMMITTER_NAME=EvalSpan Test",
		"GIT_COMMITTER_EMAIL=test@example.invalid",
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s failed: %v\n%s", args, dir, err, out)
	}
	return strings.TrimSpace(string(out))
}

func makeRepoWithFutureCommit(t *testing.T, repoDir string) (baseSHA, futureSHA string) {
	t.Helper()
	if err := os.MkdirAll(repoDir, 0o700); err != nil {
		t.Fatal(err)
	}
	runGit(t, repoDir, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repoDir, "app.txt"), []byte("base-version\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, repoDir, "add", "app.txt")
	runGit(t, repoDir, "commit", "-m", "base commit")
	baseSHA = runGit(t, repoDir, "rev-parse", "HEAD")
	runGit(t, repoDir, "tag", "v1-base")

	if err := os.WriteFile(filepath.Join(repoDir, "app.txt"), []byte("secret-future-solution\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, repoDir, "add", "app.txt")
	runGit(t, repoDir, "commit", "-m", "future solution commit")
	futureSHA = runGit(t, repoDir, "rev-parse", "HEAD")
	runGit(t, repoDir, "branch", "solution", "HEAD")
	runGit(t, repoDir, "tag", "-a", "v2-future", "-m", "future tag", futureSHA)
	runGit(t, repoDir, "remote", "add", "origin", "https://example.invalid/upstream/repo.git")
	runGit(t, repoDir, "update-ref", "refs/remotes/origin/main", futureSHA)
	runGit(t, repoDir, "reset", "--hard", baseSHA)
	runGit(t, repoDir, "gc")
	return baseSHA, futureSHA
}

func TestSanitizeGitHistoryBooleanAndCaseList(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	adapter := s.newReplayAdapter("replay", answerEvents("ok"), "raw", 0)
	adapter.register("replay")

	repoDir := filepath.Join(s.dir, "evals", "repo")
	baseSHA, futureSHA := makeRepoWithFutureCommit(t, repoDir)
	runGit(t, repoDir, "config", "core.abbrev", "5")

	s.writeFile("evals/check_sanitized.sh", `#!/bin/sh
set -eu
cd repo
test -z "$(git remote)"
test "$(git rev-parse HEAD)" = "$EVAL_BASE_SHA"
if git cat-file -e "$EVAL_FUTURE_SHA" 2>/dev/null; then
  echo "future commit object still exists" >&2
  exit 1
fi
if git show-ref | grep -q "solution\|v2-future\|refs/remotes"; then
  echo "future or remote ref still exists" >&2
  exit 1
fi
git rev-parse --verify v1-base >/dev/null
if git log --all --format=%H | grep -qx "$EVAL_FUTURE_SHA"; then
  echo "future commit still in log --all" >&2
  exit 1
fi
reflog=$(git reflog show --all --format=%H)
if printf '%s\n' "$reflog" | grep -Fqx "$EVAL_FUTURE_SHA"; then
  echo "future commit still in reflog" >&2
  exit 1
fi
`, 0o700)

	s.writeFile("evals/check_unsanitized.sh", `#!/bin/sh
set -eu
cd repo
git remote | grep -qx origin
git cat-file -e "$EVAL_FUTURE_SHA"
git rev-parse --verify solution >/dev/null
reflog=$(git reflog show --all --format=%H)
printf '%s\n' "$reflog" | grep -Fqx "$EVAL_FUTURE_SHA"
`, 0o700)

	suite := s.writeSuite("evals/suite.json", `{
  "version": 1,
  "evals": [
    {
      "id": 1,
      "prompt": "Work in sanitized repo.",
      "files": ["repo"],
      "checks": [
        {
          "name": "repo-is-sanitized",
          "type": "command",
          "argv": ["/bin/sh", "check_sanitized.sh"],
          "overlay": ["check_sanitized.sh"],
          "env": {"EVAL_BASE_SHA": "`+baseSHA+`", "EVAL_FUTURE_SHA": "`+futureSHA+`"}
        }
      ]
    },
    {
      "id": 2,
      "prompt": "Work in unsanitized repo.",
      "files": ["repo"],
      "checks": [
        {
          "name": "repo-keeps-history",
          "type": "command",
          "argv": ["/bin/sh", "check_unsanitized.sh"],
          "overlay": ["check_unsanitized.sh"],
          "env": {"EVAL_FUTURE_SHA": "`+futureSHA+`"}
        }
      ]
    }
  ]
}`)

	t.Run("case-ID list sanitizes listed case and leaves unlisted case unsanitized", func(t *testing.T) {
		planPath := s.writePlan("plan-list.json", `{
  "version": 1,
  "suites": {"repo": {"format": "evalspan", "file": "`+suite+`"}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1"}},
  "policy": {"sanitizeGitHistory": ["repo:1"]}
}`)
		res := s.runAnswering("y\n", "--json", "1", "run", planPath)
		if res.exit != 0 {
			t.Fatalf("expected exit 0, got %d\nstdout: %s\nstderr: %s", res.exit, res.stdout, res.stderr)
		}
		if got := runGit(t, repoDir, "remote"); got != "origin" {
			t.Fatalf("original repo remote modified: got %q, want origin", got)
		}
		if got := runGit(t, repoDir, "rev-parse", "solution"); got != futureSHA {
			t.Fatalf("original repo solution branch modified: got %q, want %q", got, futureSHA)
		}
		if got := runGit(t, repoDir, "rev-parse", "v2-future^{commit}"); got != futureSHA {
			t.Fatalf("original repo v2-future tag modified: got %q, want %q", got, futureSHA)
		}
	})

	t.Run("boolean true sanitizes every case", func(t *testing.T) {
		planPath := s.writePlan("plan-true.json", `{
  "version": 1,
  "suites": {"repo": {"format": "evalspan", "file": "`+suite+`", "cases": [1]}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1"}},
  "policy": {"sanitizeGitHistory": true}
}`)
		res := s.runAnswering("y\n", "--json", "1", "run", planPath)
		if res.exit != 0 {
			t.Fatalf("expected exit 0, got %d\nstdout: %s\nstderr: %s", res.exit, res.stdout, res.stderr)
		}
	})

	t.Run("boolean false leaves history intact", func(t *testing.T) {
		planPath := s.writePlan("plan-false.json", `{
  "version": 1,
  "suites": {"repo": {"format": "evalspan", "file": "`+suite+`", "cases": [2]}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1"}},
  "policy": {"sanitizeGitHistory": false}
}`)
		res := s.runAnswering("y\n", "--json", "1", "run", planPath)
		if res.exit != 0 {
			t.Fatalf("expected exit 0, got %d\nstdout: %s\nstderr: %s", res.exit, res.stdout, res.stderr)
		}
	})

	t.Run("invalid policy.sanitizeGitHistory values are rejected", func(t *testing.T) {
		for _, raw := range []string{`null`, `123`, `"repo:1"`, `[]`, `["repo:999"]`, `["repo:1","repo:1"]`} {
			badPlan := s.writePlan("plan-bad-git.json", `{
  "version": 1,
  "suites": {"repo": {"format": "evalspan", "file": "`+suite+`"}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1"}},
  "policy": {"sanitizeGitHistory": `+raw+`}
}`)
			env, res := s.runJSON("preview", badPlan)
			if res.exit != 2 || env.OK {
				t.Errorf("sanitizeGitHistory=%s: expected exit 2 error, got exit %d\n%s", raw, res.exit, res.stdout)
			}
		}
		nullElemPlan := s.writePlan("plan-bad-elem-git.json", `{
  "version": 1,
  "suites": {"repo": {"format": "evalspan", "file": "`+suite+`"}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1"}},
  "policy": {"sanitizeGitHistory": ["repo:1", null]}
}`)
		env, res := s.runJSON("preview", nullElemPlan)
		if res.exit != 2 || env.OK || env.Error == nil || !strings.Contains(env.Error.Message, "null") {
			t.Errorf("sanitizeGitHistory with null element: expected exit 2 naming null, got exit %d\n%s", res.exit, res.stdout)
		}
	})
}

func TestSanitizeGitHistoryProbeFailuresStopBeforeLaunch(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, failProbe, brokenRef string
	}{
		{name: "real ancestor and non-ancestor"},
		{name: "ancestry lookup failed", failProbe: "merge-base --is-ancestor"},
		{name: "symbolic HEAD lookup failed", failProbe: "symbolic-ref"},
		{name: "revision lookup failed", failProbe: "rev-parse"},
		{name: "branch points to a blob", brokenRef: "refs/heads/main"},
		{name: "detached HEAD points to a blob", brokenRef: "HEAD"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := newSandbox(t)
			adapter := s.newReplayAdapter("replay", answerEvents("ok"), "raw", 0)
			adapter.register("replay")
			repo := filepath.Join(s.dir, "evals", "repo")
			makeRepoWithFutureCommit(t, repo)
			wantProblem := ""
			if tc.brokenRef != "" {
				blob := runGit(t, repo, "rev-parse", "HEAD:app.txt")
				s.writeFile("evals/repo/.git/"+tc.brokenRef, blob+"\n", 0o600)
				wantProblem = "HEAD"
			}
			if tc.failProbe != "" {
				wantProblem = "probe unavailable"
				s.writeFile("bin/git", `#!/bin/sh
case " $* " in
  *" `+tc.failProbe+` "*) echo 'probe unavailable' >&2; exit 128 ;;
esac
exec /usr/bin/git "$@"
`, 0o700)
				s.env["PATH"] = filepath.Join(s.dir, "bin") + ":" + s.env["PATH"]
			}
			s.writeSuite("evals/suite.json", `{
  "version": 1,
  "evals": [{"id": 1, "prompt": "Inspect history.", "files": ["repo"],
    "checks": [{"name": "ok", "type": "regex", "pattern": "ok"}]}]
}`)
			plan := s.writePlan("plan.json", `{
  "version": 1,
  "suites": {"repo": {"format": "evalspan", "file": "evals/suite.json"}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1"}},
  "policy": {"sanitizeGitHistory": true}
}`)
			res := s.runAnswering("y\n", "--json", "1", "run", plan)
			tr := decodeResult(t, res.stdout).onlyTrial(t)
			runs := adapter.runs()
			if wantProblem == "" {
				if res.exit != 0 || runs != 1 {
					t.Fatalf("exit %d, adapter runs %d, want success and one run: %+v", res.exit, runs, tr)
				}
			} else if res.exit != 3 || runs != 0 || tr.Status != "setup error" || !strings.Contains(tr.Problem, wantProblem) {
				t.Fatalf("exit %d, adapter runs %d, want Git setup error and no runs: %+v", res.exit, runs, tr)
			}
		})
	}
}

func TestSanitizeGitHistoryDetachedHeadDropsFutureMainBranch(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	adapter := s.newReplayAdapter("replay", answerEvents("ok"), "raw", 0)
	adapter.register("replay")

	repoDir := filepath.Join(s.dir, "evals", "detached-repo")
	if err := os.MkdirAll(repoDir, 0o700); err != nil {
		t.Fatal(err)
	}
	runGit(t, repoDir, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repoDir, "app.txt"), []byte("v1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, repoDir, "add", "app.txt")
	runGit(t, repoDir, "commit", "-m", "v1")
	baseSHA := runGit(t, repoDir, "rev-parse", "HEAD")

	if err := os.WriteFile(filepath.Join(repoDir, "app.txt"), []byte("v2-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, repoDir, "add", "app.txt")
	runGit(t, repoDir, "commit", "-m", "v2 secret")
	futureSHA := runGit(t, repoDir, "rev-parse", "HEAD")
	runGit(t, repoDir, "checkout", "--detach", baseSHA)
	runGit(t, repoDir, "gc")

	suite := s.writeSuite("evals/suite.json", `{
  "version": 1,
  "evals": [
    {
      "id": 1,
      "prompt": "Check detached HEAD repo.",
      "files": ["detached-repo"],
      "checks": [
        {
          "name": "detached-sanitized",
          "type": "command",
          "argv": ["/bin/sh", "-c", "cd detached-repo && test \"$(git rev-parse HEAD)\" = \"$EVAL_BASE_SHA\" && ! git rev-parse --verify main >/dev/null 2>&1 && ! git cat-file -e \"$EVAL_FUTURE_SHA\" 2>/dev/null"],
          "env": {"EVAL_BASE_SHA": "`+baseSHA+`", "EVAL_FUTURE_SHA": "`+futureSHA+`"}
        }
      ]
    }
  ]
}`)
	planPath := s.writePlan("plan.json", `{
  "version": 1,
  "suites": {"repo": {"format": "evalspan", "file": "`+suite+`"}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1"}},
  "policy": {"sanitizeGitHistory": true}
}`)
	res := s.runAnswering("y\n", "--json", "1", "run", planPath)
	if res.exit != 0 {
		t.Fatalf("expected exit 0, got %d\n%s\n%s", res.exit, res.stdout, res.stderr)
	}
	if got := runGit(t, repoDir, "rev-parse", "main"); got != futureSHA {
		t.Fatalf("original detached repo main branch changed: got %q, want %q", got, futureSHA)
	}
}

func TestSanitizeGitHistoryUnbornPushRemoteAndSubmodules(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	adapter := s.newReplayAdapter("replay", answerEvents("ok"), "raw", 0)
	adapter.register("replay")

	unbornDir := filepath.Join(s.dir, "evals", "unborn-repo")
	if err := os.MkdirAll(unbornDir, 0o700); err != nil {
		t.Fatal(err)
	}
	runGit(t, unbornDir, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(unbornDir, "secret.txt"), []byte("packed-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, unbornDir, "add", "secret.txt")
	runGit(t, unbornDir, "commit", "-m", "packed secret")
	unbornSecretSHA := runGit(t, unbornDir, "rev-parse", "HEAD")
	runGit(t, unbornDir, "gc")
	runGit(t, unbornDir, "checkout", "--orphan", "fresh")
	runGit(t, unbornDir, "rm", "-rf", "--quiet", ".")
	runGit(t, unbornDir, "config", "--local", "remote.pushDefault", "https://example.invalid/push.git")

	parentDir := filepath.Join(s.dir, "evals", "parent-repo")
	baseSHA, futureSHA := makeRepoWithFutureCommit(t, parentDir)
	runGit(t, parentDir, "config", "--local", "branch.main.pushRemote", "https://example.invalid/push-branch.git")
	runGit(t, parentDir, "config", "--local", "remote.pushDefault", "https://example.invalid/push-default.git")
	subRepoTmp := filepath.Join(s.dir, "sub-source")
	subBaseSHA, subFutureSHA := makeRepoWithFutureCommit(t, subRepoTmp)
	subModuleGitDir := filepath.Join(parentDir, ".git", "modules", "sub")
	if err := os.MkdirAll(filepath.Dir(subModuleGitDir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(subRepoTmp, ".git"), subModuleGitDir); err != nil {
		t.Fatal(err)
	}
	subWorkDir := filepath.Join(parentDir, "sub")
	if err := os.MkdirAll(subWorkDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subWorkDir, ".git"), []byte("gitdir: ../.git/modules/sub\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	suite := s.writeSuite("evals/suite.json", `{
  "version": 1,
  "evals": [
    {
      "id": 1,
      "prompt": "Check unborn and nested module sanitization.",
      "files": ["unborn-repo", "parent-repo"],
      "checks": [
        {
          "name": "unborn-packed-pruned",
          "type": "command",
          "argv": ["/bin/sh", "-c", "cd unborn-repo && ! git cat-file -e \"$EVAL_SECRET_SHA\" 2>/dev/null && ! git config --local --get remote.pushDefault >/dev/null 2>&1"],
          "env": {"EVAL_SECRET_SHA": "`+unbornSecretSHA+`"}
        },
        {
          "name": "push-remotes-and-submodule-sanitized",
          "type": "command",
          "argv": ["/bin/sh", "-c", "cd parent-repo && test \"$(git rev-parse HEAD)\" = \"$EVAL_BASE_SHA\" && ! git cat-file -e \"$EVAL_FUTURE_SHA\" 2>/dev/null && ! git config --local --get branch.main.pushRemote >/dev/null 2>&1 && ! git config --local --get remote.pushDefault >/dev/null 2>&1 && cd sub && test -z \"$(git remote)\" && test \"$(git rev-parse HEAD)\" = \"$EVAL_SUB_BASE\" && ! git cat-file -e \"$EVAL_SUB_FUTURE\" 2>/dev/null"],
          "env": {"EVAL_BASE_SHA": "`+baseSHA+`", "EVAL_FUTURE_SHA": "`+futureSHA+`", "EVAL_SUB_BASE": "`+subBaseSHA+`", "EVAL_SUB_FUTURE": "`+subFutureSHA+`"}
        }
      ]
    }
  ]
}`)
	planPath := s.writePlan("plan-hardened.json", `{
  "version": 1,
  "suites": {"repo": {"format": "evalspan", "file": "`+suite+`"}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1"}},
  "policy": {"sanitizeGitHistory": true}
}`)
	res := s.runAnswering("y\n", "--json", "1", "run", planPath)
	if res.exit != 0 {
		t.Fatalf("expected exit 0, got %d\nstdout: %s\nstderr: %s", res.exit, res.stdout, res.stderr)
	}
}

func TestSanitizeGitHistoryHardeningAndControls(t *testing.T) {
	t.Parallel()

	t.Run("commondir_rejected_without_touching_host_repo", func(t *testing.T) {
		t.Parallel()
		s := newSandbox(t)
		adapter := s.newReplayAdapter("replay", answerEvents("ok"), "raw", 0)
		adapter.register("replay")

		hostRepo := filepath.Join(s.dir, "host-repo")
		baseSHA, futureSHA := makeRepoWithFutureCommit(t, hostRepo)

		wsRepo := filepath.Join(s.dir, "evals", "commondir-repo")
		if err := os.MkdirAll(filepath.Join(wsRepo, ".git", "objects"), 0o700); err != nil {
			t.Fatal(err)
		}
		headData, err := os.ReadFile(filepath.Join(hostRepo, ".git", "HEAD"))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(wsRepo, ".git", "HEAD"), headData, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(wsRepo, ".git", "commondir"), []byte(filepath.Join(hostRepo, ".git")+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}

		suite := s.writeSuite("evals/suite.json", `{
  "version": 1,
  "evals": [
    {
      "id": 1,
      "prompt": "Inspect.",
      "files": ["commondir-repo"],
      "checks": [{"name": "ok", "type": "regex", "pattern": "ok"}]
    }
  ]
}`)
		planPath := s.writePlan("plan.json", `{
  "version": 1,
  "suites": {"repo": {"format": "evalspan", "file": "`+suite+`"}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1"}},
  "policy": {"sanitizeGitHistory": true}
}`)
		res := s.runAnswering("y\n", "--json", "1", "run", planPath)
		if res.exit != 3 {
			t.Fatalf("expected exit 3 setup error, got %d\n%s", res.exit, res.stdout)
		}
		tr := decodeResult(t, res.stdout).onlyTrial(t)
		if tr.Status != "setup error" || !strings.Contains(tr.Problem, "commondir") {
			t.Fatalf("expected commondir setup error, got %+v", tr)
		}
		if got := runGit(t, hostRepo, "remote"); got != "origin" {
			t.Fatalf("host repo remote mutated: got %q, want origin", got)
		}
		if got := runGit(t, hostRepo, "rev-parse", "solution"); got != futureSHA {
			t.Fatalf("host repo solution branch mutated: got %q, want %q", got, futureSHA)
		}
		if got := runGit(t, hostRepo, "rev-parse", "HEAD"); got != baseSHA {
			t.Fatalf("host repo HEAD mutated: got %q, want %q", got, baseSHA)
		}
	})

	t.Run("fsmonitor_disabled_and_include_rejected", func(t *testing.T) {
		t.Parallel()
		s := newSandbox(t)
		adapter := s.newReplayAdapter("replay", answerEvents("ok"), "raw", 0)
		adapter.register("replay")

		marker := filepath.Join(s.dir, "fsmonitor-marker.txt")
		fsmonRepo := filepath.Join(s.dir, "evals", "fsmon-repo")
		makeRepoWithFutureCommit(t, fsmonRepo)
		runGit(t, fsmonRepo, "config", "--local", "core.fsmonitor", "/bin/sh -c 'echo ran > "+marker+"'")

		suite := s.writeSuite("evals/fsmon.json", `{
  "version": 1,
  "evals": [
    {
      "id": 1,
      "prompt": "Inspect.",
      "files": ["fsmon-repo"],
      "checks": [{"name": "ok", "type": "regex", "pattern": "ok"}]
    }
  ]
}`)
		planPath := s.writePlan("fsmon-plan.json", `{
  "version": 1,
  "suites": {"repo": {"format": "evalspan", "file": "`+suite+`"}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1"}},
  "policy": {"sanitizeGitHistory": true}
}`)
		res := s.runAnswering("y\n", "--json", "1", "run", planPath)
		if res.exit != 0 {
			t.Fatalf("fsmonitor repo failed: exit %d\n%s\n%s", res.exit, res.stdout, res.stderr)
		}
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatalf("core.fsmonitor executed during sanitization (marker exists)")
		}

		incRepo := filepath.Join(s.dir, "evals", "inc-repo")
		makeRepoWithFutureCommit(t, incRepo)
		cfgPath := filepath.Join(incRepo, ".git", "config")
		cfgBytes, err := os.ReadFile(cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(cfgPath, append(cfgBytes, []byte("\n[include]\n\tpath = /nonexistent/extra.gitconfig\n")...), 0o600); err != nil {
			t.Fatal(err)
		}
		incSuite := s.writeSuite("evals/inc.json", `{
  "version": 1,
  "evals": [
    {
      "id": 1,
      "prompt": "Inspect.",
      "files": ["inc-repo"],
      "checks": [{"name": "ok", "type": "regex", "pattern": "ok"}]
    }
  ]
}`)
		incPlan := s.writePlan("inc-plan.json", `{
  "version": 1,
  "suites": {"repo": {"format": "evalspan", "file": "`+incSuite+`"}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1"}},
  "policy": {"sanitizeGitHistory": true}
}`)
		incRes := s.runAnswering("y\n", "--json", "1", "run", incPlan)
		if incRes.exit != 3 {
			t.Fatalf("expected exit 3 setup error for [include], got %d\n%s", incRes.exit, incRes.stdout)
		}
		if tr := decodeResult(t, incRes.stdout).onlyTrial(t); tr.Status != "setup error" || !strings.Contains(tr.Problem, "[include]") {
			t.Fatalf("expected [include] setup error, got %+v", tr)
		}
	})

	t.Run("keep_packs_worktrees_symref_dash_remote_and_unborn_staged_blob", func(t *testing.T) {
		t.Parallel()
		s := newSandbox(t)
		adapter := s.newReplayAdapter("replay", answerEvents("ok"), "raw", 0)
		adapter.register("replay")

		repoDir := filepath.Join(s.dir, "evals", "hard-repo")
		if err := os.MkdirAll(repoDir, 0o700); err != nil {
			t.Fatal(err)
		}
		runGit(t, repoDir, "init", "-b", "main")
		if err := os.WriteFile(filepath.Join(repoDir, "base.txt"), []byte("base\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		runGit(t, repoDir, "add", "base.txt")
		runGit(t, repoDir, "commit", "-m", "base")
		baseSHA := runGit(t, repoDir, "rev-parse", "HEAD")

		runGit(t, repoDir, "remote", "add", "--", "-weird", "https://example.invalid/weird.git")
		runGit(t, repoDir, "config", "--local", "submodule.sub.url", "https://example.invalid/sub.git")
		runGit(t, repoDir, "symbolic-ref", "refs/custom/current", "refs/heads/main")

		runGit(t, repoDir, "checkout", "-b", "future-keep")
		if err := os.WriteFile(filepath.Join(repoDir, "s1.txt"), []byte("keep-secret\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		runGit(t, repoDir, "add", "s1.txt")
		runGit(t, repoDir, "commit", "-m", "keep secret")
		keepSHA := runGit(t, repoDir, "rev-parse", "HEAD")
		runGit(t, repoDir, "repack", "-a", "-d")
		packDir := filepath.Join(repoDir, ".git", "objects", "pack")
		packEntries, err := os.ReadDir(packDir)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range packEntries {
			if strings.HasSuffix(entry.Name(), ".pack") {
				keepFile := filepath.Join(packDir, strings.TrimSuffix(entry.Name(), ".pack")+".keep")
				if err := os.WriteFile(keepFile, []byte("keep\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
		}

		runGit(t, repoDir, "checkout", baseSHA)
		runGit(t, repoDir, "checkout", "-b", "future-wt")
		if err := os.WriteFile(filepath.Join(repoDir, "s2.txt"), []byte("wt-secret\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		runGit(t, repoDir, "add", "s2.txt")
		runGit(t, repoDir, "commit", "-m", "wt secret")
		wtSHA := runGit(t, repoDir, "rev-parse", "HEAD")
		wtDir := filepath.Join(repoDir, ".git", "worktrees", "wt1")
		if err := os.MkdirAll(wtDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(wtDir, "HEAD"), []byte(wtSHA+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		runGit(t, repoDir, "checkout", "main")

		unbornDir := filepath.Join(s.dir, "evals", "unborn-staged")
		if err := os.MkdirAll(unbornDir, 0o700); err != nil {
			t.Fatal(err)
		}
		runGit(t, unbornDir, "init", "-b", "main")
		if err := os.WriteFile(filepath.Join(unbornDir, "staged.txt"), []byte("staged-blob\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		runGit(t, unbornDir, "add", "staged.txt")
		runGit(t, unbornDir, "repack", "-a", "-d")

		suite := s.writeSuite("evals/hard.json", `{
  "version": 1,
  "evals": [
    {
      "id": 1,
      "prompt": "Verify hardened git sanitization.",
      "files": ["hard-repo", "unborn-staged"],
      "checks": [
        {
          "name": "hard-repo-sanitized",
          "type": "command",
          "argv": ["/bin/sh", "-c", "cd hard-repo && test \"$(git rev-parse HEAD)\" = \"$EVAL_BASE\" && test -z \"$(git remote)\" && ! git config --local --get submodule.sub.url >/dev/null 2>&1 && ! git show-ref --verify refs/custom/current >/dev/null 2>&1 && ! git cat-file -e \"$EVAL_KEEP\" 2>/dev/null && ! git cat-file -e \"$EVAL_WT\" 2>/dev/null"],
          "env": {"EVAL_BASE": "`+baseSHA+`", "EVAL_KEEP": "`+keepSHA+`", "EVAL_WT": "`+wtSHA+`"}
        },
        {
          "name": "unborn-staged-intact",
          "type": "command",
          "argv": ["/bin/sh", "-c", "cd unborn-staged && git fsck --full"]
        }
      ]
    }
  ]
}`)
		planPath := s.writePlan("hard-plan.json", `{
  "version": 1,
  "suites": {"repo": {"format": "evalspan", "file": "`+suite+`"}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1"}},
  "policy": {"sanitizeGitHistory": true}
}`)
		res := s.runAnswering("y\n", "--json", "1", "run", planPath)
		if res.exit != 0 {
			t.Fatalf("hardened git sanitization failed: exit %d\nstdout: %s\nstderr: %s", res.exit, res.stdout, res.stderr)
		}
	})
}
