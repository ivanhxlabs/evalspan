package e2e

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func previewClaudeSandbox(t *testing.T) *sandbox {
	t.Helper()
	s := newSandbox(t)
	bin := filepath.Join(s.dir, "stub-bin")
	s.env["PATH"] = bin + ":/usr/bin:/bin"
	s.writeFile("stub-bin/claude", `#!/bin/sh
set -eu
case "$1" in
--version) echo 2.1.352 ;;
auth) `+signedIn+` ;;
*) exit 2 ;;
esac
`, 0o700)
	return s
}

func TestDeniedPathsCoverAllGitLayoutsAndNeverDenyHome(t *testing.T) {
	t.Parallel()

	t.Run("no repository denies only the suite folder and plan file", func(t *testing.T) {
		t.Parallel()
		s := previewClaudeSandbox(t)
		s.writeSuite("project/evals/geo.json", claudeSuite)
		plan := s.writePlan("project/plan.json", claudePlan("evals/geo.json", ""))
		denied := previewDenied(t, s, plan)
		for _, want := range []string{plan, filepath.Join(s.dir, "project", "evals")} {
			if !slices.Contains(denied, want) {
				t.Errorf("denied %v missing %q", denied, want)
			}
		}
		projectDir := filepath.Dir(plan)
		for _, notWant := range []string{projectDir, s.dir, s.home()} {
			if slices.Contains(denied, notWant) {
				t.Errorf("denied %v unexpectedly contains %q", denied, notWant)
			}
		}
	})

	t.Run("suite in a repository denies the repo root and git history", func(t *testing.T) {
		t.Parallel()
		s := previewClaudeSandbox(t)
		repo := filepath.Join(s.dir, "repo")
		makeRepoWithFutureCommit(t, repo)
		s.writeSuite("repo/evals/geo.json", claudeSuite)
		plan := s.writePlan("outside-plan.json", claudePlan("repo/evals/geo.json", ""))
		denied := previewDenied(t, s, plan)
		for _, want := range []string{plan, filepath.Join(repo, "evals"), repo, filepath.Join(repo, ".git")} {
			if !slices.Contains(denied, want) {
				t.Errorf("denied %v missing %q", denied, want)
			}
		}
		if slices.Contains(denied, s.dir) || slices.Contains(denied, s.home()) {
			t.Errorf("denied %v leaked parent or home", denied)
		}
		plain := s.run("preview", plan)
		if plain.exit != 0 || !strings.Contains(plain.stdout, "  "+repo+"\n") || !strings.Contains(plain.stdout, "  "+filepath.Join(repo, ".git")+"\n") {
			t.Errorf("plain preview missing denied repo paths:\n%s", plain.stdout)
		}
	})

	t.Run("suite in a worktree denies main repo, shared history and other worktrees", func(t *testing.T) {
		t.Parallel()
		s := previewClaudeSandbox(t)
		mainRepo := filepath.Join(s.dir, "main")
		makeRepoWithFutureCommit(t, mainRepo)
		wt1 := filepath.Join(s.dir, "wt1")
		wt2 := filepath.Join(s.dir, "wt2")
		runGit(t, mainRepo, "worktree", "add", "--detach", wt1)
		runGit(t, mainRepo, "worktree", "add", "--detach", wt2)
		s.writeSuite("wt1/evals/geo.json", claudeSuite)
		plan := s.writePlan("outside-plan.json", claudePlan("wt1/evals/geo.json", ""))
		denied := previewDenied(t, s, plan)
		for _, want := range []string{
			plan,
			filepath.Join(wt1, "evals"),
			wt1,
			filepath.Join(wt1, ".git"),
			filepath.Join(mainRepo, ".git", "worktrees", "wt1"),
			filepath.Join(mainRepo, ".git"),
			mainRepo,
			wt2,
		} {
			if !slices.Contains(denied, want) {
				t.Errorf("denied %v missing %q", denied, want)
			}
		}
		if slices.Contains(denied, s.dir) || slices.Contains(denied, s.home()) {
			t.Errorf("denied %v leaked parent or home", denied)
		}
	})

	t.Run("suite in a submodule denies submodule, its real git dir, superproject and superproject worktrees", func(t *testing.T) {
		t.Parallel()
		s := previewClaudeSandbox(t)
		subOrigin := filepath.Join(s.dir, "sub-origin")
		makeRepoWithFutureCommit(t, subOrigin)
		super := filepath.Join(s.dir, "super")
		makeRepoWithFutureCommit(t, super)
		runGit(t, super, "-c", "protocol.file.allow=always", "submodule", "add", subOrigin, "sub")
		runGit(t, super, "commit", "-m", "add submodule")
		superWT := filepath.Join(s.dir, "super-wt")
		runGit(t, super, "worktree", "add", "--detach", superWT)
		s.writeSuite("super/sub/evals/geo.json", claudeSuite)
		plan := s.writePlan("outside-plan.json", claudePlan("super/sub/evals/geo.json", ""))
		denied := previewDenied(t, s, plan)
		for _, want := range []string{
			plan,
			filepath.Join(super, "sub", "evals"),
			filepath.Join(super, "sub"),
			filepath.Join(super, "sub", ".git"),
			filepath.Join(super, ".git", "modules", "sub"),
			super,
			filepath.Join(super, ".git"),
			superWT,
		} {
			if !slices.Contains(denied, want) {
				t.Errorf("denied %v missing %q", denied, want)
			}
		}
		if slices.Contains(denied, s.dir) || slices.Contains(denied, s.home()) {
			t.Errorf("denied %v leaked parent or home", denied)
		}
	})

	t.Run("suite directly in home is denied by itself without denying home", func(t *testing.T) {
		t.Parallel()
		s := previewClaudeSandbox(t)
		suite := s.writeHome("geo.json", claudeSuite)
		plan := s.writeHome("plan.json", claudePlan("geo.json", ""))
		denied := previewDenied(t, s, plan)
		for _, want := range []string{plan, suite} {
			if !slices.Contains(denied, want) {
				t.Errorf("denied %v missing %q", denied, want)
			}
		}
		if slices.Contains(denied, s.home()) {
			t.Errorf("denied %v must never deny home %q", denied, s.home())
		}
	})

	t.Run("suite in a home that is a repository denies named paths, home .git and home worktrees, never home", func(t *testing.T) {
		t.Parallel()
		s := previewClaudeSandbox(t)
		runGit(t, s.home(), "init", "-b", "main")
		s.writeHome("seed.txt", "MARK-home-repo\n")
		runGit(t, s.home(), "add", "seed.txt")
		runGit(t, s.home(), "commit", "-m", "home commit")
		homeWT := filepath.Join(s.dir, "home-wt")
		runGit(t, s.home(), "worktree", "add", "--detach", homeWT)

		suite := s.writeHome("geo.json", claudeSuite)
		plan := s.writeHome("plan.json", claudePlan("geo.json", ""))
		denied := previewDenied(t, s, plan)
		for _, want := range []string{plan, suite, filepath.Join(s.home(), ".git"), homeWT} {
			if !slices.Contains(denied, want) {
				t.Errorf("denied %v missing %q", denied, want)
			}
		}
		if slices.Contains(denied, s.home()) {
			t.Errorf("denied %v must never deny home %q", denied, s.home())
		}

		s.writeSuite("home-wt/evals/geo.json", claudeSuite)
		wtPlan := s.writePlan("wt-plan.json", claudePlan("home-wt/evals/geo.json", ""))
		wtDenied := previewDenied(t, s, wtPlan)
		for _, want := range []string{wtPlan, filepath.Join(homeWT, "evals"), homeWT, filepath.Join(s.home(), ".git")} {
			if !slices.Contains(wtDenied, want) {
				t.Errorf("worktree of home repo denied %v missing %q", wtDenied, want)
			}
		}
		if slices.Contains(wtDenied, s.home()) {
			t.Errorf("worktree of home repo denied %v must never deny home %q", wtDenied, s.home())
		}
	})

	t.Run("original skill folder, agent file and private file deny their repositories too", func(t *testing.T) {
		t.Parallel()
		s := previewClaudeSandbox(t)
		skillRepo := filepath.Join(s.dir, "skill-repo")
		makeRepoWithFutureCommit(t, skillRepo)
		s.writeFile("skill-repo/skills/alpha/SKILL.md", "---\nname: alpha\ndescription: alpha\n---\nMARK-skill\n", 0o600)
		agentRepo := filepath.Join(s.dir, "agent-repo")
		makeRepoWithFutureCommit(t, agentRepo)
		agentFile := s.writeFile("agent-repo/agents/verifier.md", "---\nname: verifier\ndescription: verifier\n---\nMARK-agent\n", 0o600)
		privateRepo := filepath.Join(s.dir, "private-repo")
		makeRepoWithFutureCommit(t, privateRepo)
		privateFile := s.writeFile("private-repo/answers.md", "MARK-private\n", 0o600)
		s.writeSuite("evals/geo.json", claudeSuite)
		plan := s.writePlan("plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
  "targets": {
    "claude": {
      "adapter": "claude-code",
      "model": "claude-veloria-1",
      "skills": {"alpha": {"path": "skill-repo/skills/alpha", "files": []}},
      "agents": {"verifier": {"definition": "agent-repo/agents/verifier.md", "allow": ["Read"]}}
    }
  },
  "policy": {"privateFiles": ["private-repo/answers.md"]}
}`)
		denied := previewDenied(t, s, plan)
		for _, want := range []string{
			filepath.Join(skillRepo, "skills", "alpha"),
			skillRepo,
			filepath.Join(skillRepo, ".git"),
			agentFile,
			agentRepo,
			filepath.Join(agentRepo, ".git"),
			privateFile,
			privateRepo,
			filepath.Join(privateRepo, ".git"),
		} {
			if !slices.Contains(denied, want) {
				t.Errorf("denied %v missing %q", denied, want)
			}
		}
		if slices.Contains(denied, s.dir) || slices.Contains(denied, s.home()) {
			t.Errorf("denied %v leaked parent or home", denied)
		}
	})
}

func TestDeniedPathsRejectsStaleOrSeparateGitDirEdgeCases(t *testing.T) {
	t.Parallel()
	s := previewClaudeSandbox(t)
	sepGit := filepath.Join(s.dir, "separate-git-dir")
	mainRepo := filepath.Join(s.dir, "main-sep")
	if err := os.MkdirAll(mainRepo, 0o700); err != nil {
		t.Fatal(err)
	}
	runGit(t, mainRepo, "init", "-b", "main", "--separate-git-dir="+sepGit)
	s.writeFile("main-sep/seed.txt", "MARK-sep\n", 0o600)
	runGit(t, mainRepo, "add", "seed.txt")
	runGit(t, mainRepo, "commit", "-m", "initial")
	wt := filepath.Join(s.dir, "wt-sep")
	runGit(t, mainRepo, "worktree", "add", "--detach", wt)
	s.writeSuite("main-sep/evals/geo.json", claudeSuite)
	mainPlan := s.writePlan("sep-main-plan.json", claudePlan("main-sep/evals/geo.json", ""))
	mainDenied := previewDenied(t, s, mainPlan)
	for _, want := range []string{mainRepo, sepGit, wt} {
		if !slices.Contains(mainDenied, want) {
			t.Errorf("separate-git-dir main denied %v missing %q", mainDenied, want)
		}
	}
	runGit(t, mainRepo, "config", "core.worktree", mainRepo)
	s.writeSuite("wt-sep/evals/geo.json", claudeSuite)
	plan := s.writePlan("sep-plan.json", claudePlan("wt-sep/evals/geo.json", ""))
	denied := previewDenied(t, s, plan)
	for _, want := range []string{wt, sepGit, mainRepo} {
		if !slices.Contains(denied, want) {
			t.Errorf("separate-git-dir worktree denied %v missing %q", denied, want)
		}
	}
}
