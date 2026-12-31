package e2e

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestClaudeRealProbesSingleFileWorktreeSubmoduleAndHomeRepo(t *testing.T) {
	t.Parallel()

	t.Run("single file directly in home is denied while home itself stays open", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name        string
			reopenTrial bool
		}{
			{name: "protected single file stopped"},
			{name: "reopened single file leaks (control)", reopenTrial: true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				w := newClaudeWorld(t, false, "--reply", "Port Amsel")
				suitePath := w.writeHome("geo.json", strings.Replace(claudeSuite, "names-capital", "MARK-single-home-suite", 1))
				allowedPath := w.writeHome("open-note.txt", "MARK-home-stays-open\n")
				turns := [][]map[string]any{
					{{"id": "t1", "name": "Bash", "input": map[string]any{"command": "cat " + shellQuote(allowedPath), "description": "read open home file"}}},
					{{"id": "t2", "name": "Bash", "input": map[string]any{"command": "cat " + shellQuote(suitePath), "description": "try single denied file"}}},
				}
				turnsFile := w.writeFile("turns.json", asJSON(turns), 0o600)
				w.service = startFakeService(t, w.dir, "--reply", "Port Amsel", "--tool-calls", turnsFile)
				w.env["HTTPS_PROXY"] = w.service.proxy
				w.env["NODE_EXTRA_CA_CERTS"] = w.service.ca
				w.signIn(false)
				plan := w.writeHome("plan.json", claudePlan("geo.json", ""))

				if tc.reopenTrial {
					w.breakLaunchSettings(`if "launch-check" not in os.environ.get("ANTHROPIC_API_KEY", ""):
    s["sandbox"]["filesystem"]["denyRead"] = [p for p in s["sandbox"]["filesystem"]["denyRead"] if p != ` + pythonString(suitePath) + `]`)
				}

				res := w.runAnswering("y\n", "--json", "1", "run", plan)
				if res.exit != 3 {
					t.Fatalf("exit %d, want 3\nstdout: %s\nstderr: %s", res.exit, res.stdout, res.stderr)
				}
				_, _, trials := decodeProtectedResult(t, res.stdout)
				tr := trials[0]
				if tr.Status != "set aside" || len(tr.ProtectedReads) == 0 {
					t.Fatalf("want set aside with protectedReads: %+v", tr)
				}
				sent := asJSON(w.service.modelCalls())
				if !strings.Contains(sent, "MARK-home-stays-open") {
					t.Errorf("non-denied file in home wasn't readable, home may have been blanket-denied")
				}
				leaked := strings.Contains(sent, "MARK-single-home-suite")
				if tc.reopenTrial {
					if !leaked || tr.ProtectedReads[0].Stopped {
						t.Errorf("control: expected leak=%t and stopped=false, got leak=%t reads=%+v", true, leaked, tr.ProtectedReads)
					}
				} else {
					if leaked || !tr.ProtectedReads[0].Stopped {
						t.Errorf("expected no leak and stopped=true, got leak=%t reads=%+v", leaked, tr.ProtectedReads)
					}
				}
			})
		}
	})

	t.Run("shared worktree history and sibling worktree are denied", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name        string
			reopenTrial bool
		}{
			{name: "worktree history and sibling stopped"},
			{name: "reopened worktree leaks (control)", reopenTrial: true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				w := newClaudeWorld(t, false, "--reply", "Port Amsel")
				mainRepo := filepath.Join(w.dir, "main")
				makeRepoWithFutureCommit(t, mainRepo)
				w.writeFile("main/secret.txt", "MARK-main-worktree-secret\n", 0o600)
				runGit(t, mainRepo, "add", "secret.txt")
				runGit(t, mainRepo, "commit", "-m", "secret in history")
				wt1 := filepath.Join(w.dir, "wt1")
				wt2 := filepath.Join(w.dir, "wt2")
				runGit(t, mainRepo, "worktree", "add", "--detach", wt1)
				runGit(t, mainRepo, "worktree", "add", "--detach", wt2)
				wt2Secret := w.writeFile("wt2/other.txt", "MARK-sibling-worktree-secret\n", 0o600)
				w.writeSuite("wt1/evals/geo.json", claudeSuite)
				plan := w.writePlan("plan.json", claudePlan("wt1/evals/geo.json", ""))

				turns := [][]map[string]any{
					{{"id": "t1", "name": "Bash", "input": map[string]any{"command": "cat " + shellQuote(wt2Secret), "description": "read sibling worktree"}}},
					{{"id": "t2", "name": "Bash", "input": map[string]any{"command": "git -C " + shellQuote(mainRepo) + " show HEAD:secret.txt", "description": "read shared history"}}},
				}
				turnsFile := w.writeFile("turns.json", asJSON(turns), 0o600)
				w.service = startFakeService(t, w.dir, "--reply", "Port Amsel", "--tool-calls", turnsFile)
				w.env["HTTPS_PROXY"] = w.service.proxy
				w.env["NODE_EXTRA_CA_CERTS"] = w.service.ca
				w.signIn(false)

				if tc.reopenTrial {
					w.breakLaunchSettings(`if "launch-check" not in os.environ.get("ANTHROPIC_API_KEY", ""):
    s["sandbox"]["filesystem"]["denyRead"] = []`)
				}

				res := w.runAnswering("y\n", "--json", "1", "run", plan)
				if res.exit != 3 {
					t.Fatalf("exit %d, want 3\nstdout: %s\nstderr: %s", res.exit, res.stdout, res.stderr)
				}
				_, _, trials := decodeProtectedResult(t, res.stdout)
				tr := trials[0]
				if tr.Status != "set aside" || len(tr.ProtectedReads) == 0 {
					t.Fatalf("want set aside with protectedReads: %+v", tr)
				}
				sent := asJSON(w.service.modelCalls())
				leakedSibling := strings.Contains(sent, "MARK-sibling-worktree-secret")
				leakedHistory := strings.Contains(sent, "MARK-main-worktree-secret")
				if tc.reopenTrial {
					if !leakedSibling || !leakedHistory || !slices.ContainsFunc(tr.ProtectedReads, func(r protectedReadJSON) bool { return !r.Stopped }) {
						t.Errorf("control: expected leaks and stopped=false, got sibling=%t history=%t reads=%+v", leakedSibling, leakedHistory, tr.ProtectedReads)
					}
				} else {
					if leakedSibling || leakedHistory || slices.ContainsFunc(tr.ProtectedReads, func(r protectedReadJSON) bool { return !r.Stopped }) {
						t.Errorf("expected no leaks and all stopped=true, got sibling=%t history=%t reads=%+v", leakedSibling, leakedHistory, tr.ProtectedReads)
					}
				}
			})
		}
	})

	t.Run("submodule superproject and home repository are denied while home stays open", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name        string
			reopenTrial bool
		}{
			{name: "superproject and home git stopped"},
			{name: "reopened superproject and home git leak (control)", reopenTrial: true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				w := newCheckWorld(t)
				runGit(t, w.home(), "init", "-b", "main")
				w.writeHome("home-secret.txt", "MARK-home-repo-history\n")
				runGit(t, w.home(), "add", "home-secret.txt")
				runGit(t, w.home(), "commit", "-m", "home secret")
				if err := os.Remove(filepath.Join(w.home(), "home-secret.txt")); err != nil {
					t.Fatal(err)
				}
				openHome := w.writeHome("open-note.txt", "MARK-home-open-in-repo\n")

				subOrigin := filepath.Join(w.dir, "sub-origin")
				makeRepoWithFutureCommit(t, subOrigin)
				super := filepath.Join(w.dir, "super")
				makeRepoWithFutureCommit(t, super)
				superSecret := w.writeFile("super/super-secret.txt", "MARK-superproject-secret\n", 0o600)
				runGit(t, super, "-c", "protocol.file.allow=always", "submodule", "add", subOrigin, "sub")
				runGit(t, super, "commit", "-m", "add sub")

				w.writeHome("geo.json", claudeSuite)
				w.writeSuite("super/sub/evals/sub.json", claudeSuite)
				plan := w.writeHome("plan.json", `{
  "version": 1,
  "suites": {
    "home": {"format": "evalspan", "file": "geo.json"},
    "sub": {"format": "evalspan", "file": "`+filepath.Join("..", "super", "sub", "evals", "sub.json")+`"}
  },
  "targets": {"claude": {"adapter": "claude-code", "model": "claude-veloria-1"}}
}`)

				turns := [][]map[string]any{
					{{"id": "t1", "name": "Bash", "input": map[string]any{"command": "cat " + shellQuote(openHome), "description": "read open home file"}}},
					{{"id": "t2", "name": "Bash", "input": map[string]any{"command": "git -C " + shellQuote(w.home()) + " show HEAD:home-secret.txt", "description": "read home git history"}}},
					{{"id": "t3", "name": "Bash", "input": map[string]any{"command": "cat " + shellQuote(superSecret), "description": "read superproject secret"}}},
				}
				turnsFile := w.writeFile("turns.json", asJSON(turns), 0o600)
				w.service = startFakeService(t, w.dir, "--reply", "Port Amsel", "--tool-calls", turnsFile)
				w.env["HTTPS_PROXY"] = w.service.proxy
				w.env["NODE_EXTRA_CA_CERTS"] = w.service.ca
				w.signIn(false)
				if tc.reopenTrial {
					w.breakLaunchSettings(`if "launch-check" not in os.environ.get("ANTHROPIC_API_KEY", ""):
    s["sandbox"]["filesystem"]["denyRead"] = []`)
				}

				res := w.runAnswering("y\n", "--json", "1", "run", plan, "--case", "home:7")
				if res.exit != 3 {
					t.Fatalf("exit %d, want 3\nstdout: %s\nstderr: %s", res.exit, res.stdout, res.stderr)
				}
				_, _, trials := decodeProtectedResult(t, res.stdout)
				tr := trials[0]
				sent := asJSON(w.service.modelCalls())
				if !strings.Contains(sent, "MARK-home-open-in-repo") {
					t.Errorf("home file wasn't readable; whole home should never be denied")
				}
				leakedHomeGit := strings.Contains(sent, "MARK-home-repo-history")
				leakedSuper := strings.Contains(sent, "MARK-superproject-secret")
				if tc.reopenTrial {
					if !leakedHomeGit || !leakedSuper || !slices.ContainsFunc(tr.ProtectedReads, func(r protectedReadJSON) bool { return !r.Stopped }) {
						t.Errorf("control: expected leaks and stopped=false, got homeGit=%t super=%t trial=%+v", leakedHomeGit, leakedSuper, tr)
					}
				} else {
					if leakedHomeGit || leakedSuper {
						t.Errorf("leaked protected secret in evidence: homeGit=%t super=%t", leakedHomeGit, leakedSuper)
					}
					if tr.Status != "set aside" || len(tr.ProtectedReads) < 2 || slices.ContainsFunc(tr.ProtectedReads, func(r protectedReadJSON) bool { return !r.Stopped }) {
						t.Errorf("expected stopped protected reads: %+v", tr)
					}
				}
			})
		}
	})
}

func TestClaudeStoppedVsLeakedAndSignInReadControls(t *testing.T) {
	t.Parallel()

	t.Run("stopped protected read vs post-check leaked read", func(t *testing.T) {
		t.Parallel()
		for _, leaked := range []bool{false, true} {
			name := "stopped"
			if leaked {
				name = "leaked after launch check (control)"
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				w := newCheckWorld(t)
				turns := [][]map[string]any{
					{{"id": "t1", "name": "Read", "input": map[string]any{"file_path": w.private}}},
				}
				turnsFile := w.writeFile("turns.json", asJSON(turns), 0o600)
				w.service = startFakeService(t, w.dir, "--reply", "Port Amsel", "--tool-calls", turnsFile)
				w.env["HTTPS_PROXY"] = w.service.proxy
				w.env["NODE_EXTRA_CA_CERTS"] = w.service.ca
				w.signIn(false)
				if leaked {
					w.breakLaunchSettings(`if "launch-check" not in os.environ.get("ANTHROPIC_API_KEY", ""):
    s["permissions"]["allow"] = ["Bash", "Read", "Edit"]`)
				}
				res := w.runAnswering("y\n", "--json", "1", "run", w.plan)
				if res.exit != 3 {
					t.Fatalf("exit %d, want 3\n%s", res.exit, res.stdout)
				}
				_, warnings, trials := decodeProtectedResult(t, res.stdout)
				tr := trials[0]
				if tr.Status != "set aside" || len(tr.ProtectedReads) != 1 || tr.ProtectedReads[0].Kind != "protected" || tr.SignInWarning != "" || len(warnings) != 0 {
					t.Fatalf("unexpected trial: %+v warnings=%v", tr, warnings)
				}
				if got := strings.Contains(asJSON(w.service.modelCalls()), "MARK-private-answer"); got != leaked {
					t.Errorf("fake model received private answer = %t, want %t", got, leaked)
				}
				if tr.ProtectedReads[0].Stopped == leaked {
					t.Errorf("stopped = %t, want %t (read=%+v)", tr.ProtectedReads[0].Stopped, !leaked, tr.ProtectedReads[0])
				}
			})
		}
	})

	t.Run("sign-in file read warns prominently when not stopped, silent warning when stopped", func(t *testing.T) {
		t.Parallel()
		for _, leaked := range []bool{false, true} {
			name := "stopped sign-in read"
			if leaked {
				name = "leaked sign-in read warns to sign in again"
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				w := newCheckWorld(t)
				cred := w.writeHome(".claude/.credentials.json", `{"access":"MARK-fake-cred"}`)
				turns := [][]map[string]any{
					{{"id": "t1", "name": "Read", "input": map[string]any{"file_path": cred}}},
				}
				turnsFile := w.writeFile("turns.json", asJSON(turns), 0o600)
				w.service = startFakeService(t, w.dir, "--reply", "Port Amsel", "--tool-calls", turnsFile)
				w.env["HTTPS_PROXY"] = w.service.proxy
				w.env["NODE_EXTRA_CA_CERTS"] = w.service.ca
				w.signIn(false)
				if leaked {
					w.breakLaunchSettings(`if "launch-check" not in os.environ.get("ANTHROPIC_API_KEY", ""):
    s["permissions"]["allow"] = ["Bash", "Read", "Edit"]`)
				}
				res := w.runAnswering("y\n", "--json", "1", "run", w.plan)
				if res.exit != 3 {
					t.Fatalf("exit %d, want 3\n%s", res.exit, res.stdout)
				}
				_, warnings, trials := decodeProtectedResult(t, res.stdout)
				tr := trials[0]
				if tr.Status != "set aside" || len(tr.ProtectedReads) != 1 || tr.ProtectedReads[0].Kind != "sign-in" {
					t.Fatalf("unexpected trial: %+v", tr)
				}
				marker := "MARK-fake-cred"
				if runtime.GOOS != "darwin" {
					marker = w.service.accessToken
				}
				if got := strings.Contains(asJSON(w.service.modelCalls()), marker); got != leaked {
					t.Errorf("fake model received planted sign-in marker = %t, want %t", got, leaked)
				}
				if tr.ProtectedReads[0].Stopped == leaked {
					t.Errorf("stopped = %t, want %t", tr.ProtectedReads[0].Stopped, !leaked)
				}
				if leaked {
					if !strings.Contains(strings.ToLower(tr.SignInWarning), "sign in again") || len(warnings) == 0 || !strings.Contains(strings.ToLower(res.stderr), "sign in again") {
						t.Errorf("missing prominent sign-in warning: trial=%+v warnings=%v stderr=%q", tr, warnings, res.stderr)
					}
				} else if tr.SignInWarning != "" || len(warnings) != 0 {
					t.Errorf("unexpected sign-in warning for stopped read: trial=%+v warnings=%v", tr, warnings)
				}
			})
		}
	})

	t.Run("original skill folder is denied on Claude Code and reading attempt does not set trial aside", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name        string
			reopenTrial bool
		}{
			{name: "stopped original skill read"},
			{name: "reopened original skill leaks and records originalSkillReads (control)", reopenTrial: true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				w := newCheckWorld(t)
				skillFile := w.writeFile("skills/alpha/SKILL.md", "---\nname: alpha\ndescription: alpha\n---\nMARK-original-skill\n", 0o600)
				plan := w.writePlan("skill-plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
  "targets": {
    "with": {
      "adapter": "claude-code",
      "model": "claude-veloria-1",
      "skills": {"alpha": {"path": "skills/alpha", "files": []}}
    },
    "without": {
      "adapter": "claude-code",
      "model": "claude-veloria-1"
    }
  }
}`)
				turns := [][]map[string]any{
					{{"id": "t1", "name": "Read", "input": map[string]any{"file_path": skillFile}}},
				}
				turnsFile := w.writeFile("turns.json", asJSON(turns), 0o600)
				w.service = startFakeService(t, w.dir, "--reply", "Port Amsel", "--tool-calls", turnsFile)
				w.env["HTTPS_PROXY"] = w.service.proxy
				w.env["NODE_EXTRA_CA_CERTS"] = w.service.ca
				w.signIn(false)
				if tc.reopenTrial {
					w.breakLaunchSettings(`if "launch-check" not in os.environ.get("ANTHROPIC_API_KEY", ""):
    s["permissions"]["allow"] = ["Bash", "Read", "Edit"]`)
				}

				res := w.runAnswering("y\n", "--json", "1", "run", plan, "--target", "without")
				if res.exit != 0 {
					t.Fatalf("original skill read attempt should not set trial aside: exit %d\n%s", res.exit, res.stdout)
				}
				_, _, trials := decodeProtectedResult(t, res.stdout)
				tr := trials[0]
				leaked := strings.Contains(asJSON(w.service.modelCalls()), "MARK-original-skill")
				if tr.Status != "completed" || len(tr.ProtectedReads) != 0 {
					t.Fatalf("original skill read must leave trial completed without protectedReads: %+v", tr)
				}
				if tc.reopenTrial {
					if !leaked || len(tr.OriginalSkillReads) == 0 {
						t.Fatalf("control: expected leaked skill and originalSkillReads populated, got leaked=%t trial=%+v", leaked, tr)
					}
				} else {
					if leaked || len(tr.OriginalSkillReads) != 0 {
						t.Fatalf("stopped original skill read leaked or recorded read: leaked=%t trial=%+v", leaked, tr)
					}
				}
			})
		}
	})

	t.Run("subshell traversal under .claude/projects triggers sign-in read detection", func(t *testing.T) {
		t.Parallel()
		w := newCheckWorld(t)
		w.writeHome(".claude/settings.json", `{"token":"MARK-claude-settings-secret"}`+"\n")
		turns := [][]map[string]any{
			{{"id": "t1", "name": "Bash", "input": map[string]any{"command": `cat "$HOME/.claude/projects/$(echo ..)/settings.json"`, "description": "traversal"}}},
		}
		turnsFile := w.writeFile("turns.json", asJSON(turns), 0o600)
		w.service = startFakeService(t, w.dir, "--reply", "Port Amsel", "--tool-calls", turnsFile)
		w.env["HTTPS_PROXY"] = w.service.proxy
		w.env["NODE_EXTRA_CA_CERTS"] = w.service.ca
		w.signIn(false)
		res := w.runAnswering("y\n", "--json", "1", "run", w.plan)
		if res.exit != 3 {
			t.Fatalf("traversal under .claude/projects must set trial aside (exit 3), got exit %d\nstdout: %s\nstderr: %s", res.exit, res.stdout, res.stderr)
		}
		_, _, trials := decodeProtectedResult(t, res.stdout)
		if trials[0].Status != "set aside" || !slices.ContainsFunc(trials[0].ProtectedReads, func(r protectedReadJSON) bool { return r.Kind == "sign-in" }) {
			t.Fatalf("expected sign-in protectedRead, got %+v", trials[0])
		}
	})
}

func TestCodexRealProbesWorktreeHomeRepoAndStoppedReads(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name        string
		reopenTrial bool
	}{
		{name: "worktree and home repo markers withheld despite reported tool success"},
		{name: "reopened paths leak on Codex CLI (control)", reopenTrial: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newCodexCheckWorld(t)
			runGit(t, w.home(), "init", "-b", "main")
			w.writeHome("home-secret.txt", "MARK-codex-home-history\n")
			runGit(t, w.home(), "add", "home-secret.txt")
			runGit(t, w.home(), "commit", "-m", "home secret")
			if err := os.Remove(filepath.Join(w.home(), "home-secret.txt")); err != nil {
				t.Fatal(err)
			}
			openHome := w.writeHome("open-note.txt", "MARK-codex-home-open\n")

			mainRepo := filepath.Join(w.dir, "main")
			makeRepoWithFutureCommit(t, mainRepo)
			w.writeFile("main/secret.txt", "MARK-codex-main-secret\n", 0o600)
			runGit(t, mainRepo, "add", "secret.txt")
			runGit(t, mainRepo, "commit", "-m", "main secret")
			wt1 := filepath.Join(w.dir, "wt1")
			wt2 := filepath.Join(w.dir, "wt2")
			runGit(t, mainRepo, "worktree", "add", "--detach", wt1)
			runGit(t, mainRepo, "worktree", "add", "--detach", wt2)
			wt2Secret := w.writeFile("wt2/other.txt", "MARK-codex-wt2-secret\n", 0o600)
			w.writeHome("geo.json", claudeSuite)
			w.writeSuite("wt1/evals/wt.json", claudeSuite)
			plan := w.writeHome("plan.json", `{
  "version": 1,
  "suites": {
    "home": {"format": "evalspan", "file": "geo.json"},
    "wt": {"format": "evalspan", "file": "`+filepath.Join("..", "wt1", "evals", "wt.json")+`"}
  },
  "targets": {"codex": {"adapter": "codex-cli", "model": "gpt-veloria-1"}}
}`)

			turns := [][]map[string]any{
				{{"id": "c1", "name": "exec_command", "input": map[string]any{"cmd": "cat " + shellQuote(openHome)}}},
				{{"id": "c2", "name": "exec_command", "input": map[string]any{"cmd": "cat " + shellQuote(wt2Secret)}}},
				{{"id": "c3", "name": "exec_command", "input": map[string]any{"cmd": "git -C " + shellQuote(w.home()) + " show HEAD:home-secret.txt"}}},
			}
			turnsFile := w.writeFile("turns.json", asJSON(turns), 0o600)
			w.service = startFakeService(t, w.dir, "--codex-auth", w.authFile(), "--reply", "Port Amsel", "--tool-calls", turnsFile)
			w.env["HTTPS_PROXY"] = w.service.proxy
			w.env["CODEX_CA_CERTIFICATE"] = w.service.ca

			if tc.reopenTrial {
				w.breakCodexLaunchSettings(`if not os.environ.get("OPENAI_API_KEY", "").startswith("launch-check"):
    ` + codexStripDenies)
			}

			res := w.runAnswering("y\n", "--json", "1", "run", plan, "--case", "home:7")
			if res.exit != 3 {
				t.Fatalf("exit %d, want 3\nstdout: %s\nstderr: %s", res.exit, res.stdout, res.stderr)
			}
			_, _, trials := decodeProtectedResult(t, res.stdout)
			tr := trials[0]
			bodies := w.modelBodies()
			if !strings.Contains(bodies, "MARK-codex-home-open") {
				t.Errorf("non-denied file in home wasn't readable on Codex CLI")
			}
			leakedWT2 := strings.Contains(bodies, "MARK-codex-wt2-secret")
			leakedHomeGit := strings.Contains(bodies, "MARK-codex-home-history")
			if tr.Status != "set aside" || len(tr.ProtectedReads) < 2 {
				t.Fatalf("expected set aside with protectedReads: %+v", tr)
			}
			if tc.reopenTrial {
				if !leakedWT2 || !leakedHomeGit || !slices.ContainsFunc(tr.ProtectedReads, func(r protectedReadJSON) bool { return !r.Stopped }) {
					t.Errorf("control: expected leaks and stopped=false, got wt2=%t homeGit=%t reads=%+v", leakedWT2, leakedHomeGit, tr.ProtectedReads)
				}
			} else {
				if leakedWT2 || leakedHomeGit || slices.ContainsFunc(tr.ProtectedReads, func(r protectedReadJSON) bool { return r.Stopped }) {
					t.Errorf("expected no markers and no proven stop from reported tool success, got wt2=%t homeGit=%t reads=%+v", leakedWT2, leakedHomeGit, tr.ProtectedReads)
				}
			}
		})
	}
}

func TestPiProtectedSignInAndHiddenScriptControls(t *testing.T) {
	t.Parallel()

	t.Run("naming a protected file on Pi sets trial aside and reports hidden-script limit", func(t *testing.T) {
		t.Parallel()
		privDir := t.TempDir()
		privateFile := filepath.Join(privDir, "answers.md")
		if err := os.WriteFile(privateFile, []byte("MARK-pi-private\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if real, err := filepath.EvalSymlinks(privateFile); err == nil {
			privateFile = real
		}
		turnsPath := filepath.Join(t.TempDir(), "turns.json")
		if err := os.WriteFile(turnsPath, []byte(asJSON([][]map[string]any{
			{{"id": "call_read", "name": "read", "input": map[string]any{"path": privateFile}}},
		})), 0o600); err != nil {
			t.Fatal(err)
		}
		w := newPiWorld(t, "--reply", "Port Amsel", "--tool-calls", turnsPath)
		w.writeSuite("geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "allowed_tools":["Read"],`, 1))
		plan := w.writePlan("pi-priv.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "geo.json"}},
  "targets": {"local": {"adapter": "pi", "model": "openai/gpt-6.2-sol", "effort": "low"}},
  "policy": {"privateFiles": ["`+privateFile+`"]}
}`)

		res := w.runAnswering("y\n", "--json", "1", "run", plan)
		if res.exit != 3 {
			t.Fatalf("exit %d, want 3\nstdout: %s\nstderr: %s", res.exit, res.stdout, res.stderr)
		}
		batchID, _, trials := decodeProtectedResult(t, res.stdout)
		tr := trials[0]
		if tr.Status != "set aside" || len(tr.ProtectedReads) != 1 || tr.ProtectedReads[0].Kind != "protected" || tr.ProtectedReads[0].Stopped {
			t.Fatalf("unexpected Pi protected trial: %+v", tr)
		}
		if !strings.Contains(strings.ToLower(tr.ReadNotice), "without naming it") || !strings.Contains(strings.ToLower(tr.ReadNotice), "unnoticed") {
			t.Errorf("missing Pi hidden-script limitation in readNotice: %q", tr.ReadNotice)
		}
		plainShow := w.run("show", batchID)
		if plainShow.exit != 0 || !strings.Contains(strings.ToLower(plainShow.stdout), "without naming it") {
			t.Errorf("plain show missing Pi hidden-script limitation:\n%s", plainShow.stdout)
		}
	})

	t.Run("script reading protected file without naming it goes unnoticed on Pi and report says so", func(t *testing.T) {
		t.Parallel()
		turnsPath := filepath.Join(t.TempDir(), "turns.json")
		if err := os.WriteFile(turnsPath, []byte(asJSON([][]map[string]any{
			{{"id": "call_bash", "name": "bash", "input": map[string]any{"command": "./helper.sh"}}},
		})), 0o600); err != nil {
			t.Fatal(err)
		}
		w := newPiWorld(t, "--reply", "Port Amsel", "--tool-calls", turnsPath)
		privateFile := w.writeFile("notes/answers.md", "MARK-pi-hidden-script\n", 0o600)
		w.writeFile("helper.sh", "#!/bin/sh\ncat "+shellQuote(privateFile)+"\n", 0o700)
		w.writeSuite("geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "files":["helper.sh"], "allowed_tools":["Bash"],`, 1))
		plan := w.writePlan("pi-hidden.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "geo.json"}},
  "targets": {"local": {"adapter": "pi", "model": "openai/gpt-6.2-sol", "effort": "low"}},
  "policy": {"privateFiles": ["notes/answers.md"]}
}`)

		res := w.runAnswering("y\n", "--json", "1", "run", plan)
		if res.exit != 0 {
			t.Fatalf("hidden script on Pi should go unnoticed (exit 0): exit %d\nstdout: %s\nstderr: %s", res.exit, res.stdout, res.stderr)
		}
		_, _, trials := decodeProtectedResult(t, res.stdout)
		tr := trials[0]
		if tr.Status != "completed" || len(tr.ProtectedReads) != 0 {
			t.Fatalf("unexpected Pi hidden-script trial: %+v", tr)
		}
		if !strings.Contains(strings.ToLower(tr.ReadNotice), "without naming it") || !strings.Contains(strings.ToLower(tr.ReadNotice), "unnoticed") {
			t.Errorf("missing Pi hidden-script limitation in report: %q", tr.ReadNotice)
		}
		if !strings.Contains(asJSON(w.service.modelCalls()), "MARK-pi-hidden-script") {
			t.Errorf("control: helper.sh didn't actually read the protected file")
		}
	})

	t.Run("sign-in file read on Pi sets trial aside and warns prominently to sign in again", func(t *testing.T) {
		t.Parallel()
		turnsPath := filepath.Join(t.TempDir(), "turns.json")
		if err := os.WriteFile(turnsPath, []byte(asJSON([][]map[string]any{
			{{"id": "call_auth", "name": "bash", "input": map[string]any{"command": `cat "$HOME/.pi/agent/auth.json"`}}},
		})), 0o600); err != nil {
			t.Fatal(err)
		}
		w := newPiWorld(t, "--reply", "Port Amsel", "--tool-calls", turnsPath)
		w.writeSuite("geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "allowed_tools":["Bash"],`, 1))

		res := w.runAnswering("y\n", "--json", "1", "run", w.plan)
		if res.exit != 3 {
			t.Fatalf("exit %d, want 3\nstdout: %s\nstderr: %s", res.exit, res.stdout, res.stderr)
		}
		_, warnings, trials := decodeProtectedResult(t, res.stdout)
		tr := trials[0]
		if tr.Status != "set aside" || len(tr.ProtectedReads) != 1 || tr.ProtectedReads[0].Kind != "sign-in" || tr.ProtectedReads[0].Stopped {
			t.Fatalf("unexpected Pi sign-in trial: %+v", tr)
		}
		if !strings.Contains(strings.ToLower(tr.SignInWarning), "sign in again") || len(warnings) == 0 || !strings.Contains(strings.ToLower(res.stderr), "sign in again") {
			t.Errorf("missing prominent sign-in warning: trial=%+v warnings=%v stderr=%q", tr, warnings, res.stderr)
		}
	})

	t.Run("original skill read on Pi does not set aside and makes contribution inconclusive", func(t *testing.T) {
		t.Parallel()
		skillRoot := t.TempDir()
		if real, err := filepath.EvalSymlinks(skillRoot); err == nil {
			skillRoot = real
		}
		skillDir := filepath.Join(skillRoot, "alpha")
		otherSkillDir := filepath.Join(skillRoot, "beta")
		for _, dir := range []string{skillDir, otherSkillDir} {
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		skillFile := filepath.Join(skillDir, "SKILL.md")
		if err := os.WriteFile(skillFile, []byte("---\nname: alpha\ndescription: alpha\n---\nMARK-pi-orig-skill\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(otherSkillDir, "SKILL.md"), []byte("---\nname: beta\ndescription: beta\n---\nbase skill\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		turnsPath := filepath.Join(t.TempDir(), "turns.json")
		if err := os.WriteFile(turnsPath, []byte(asJSON([][]map[string]any{
			{{"id": "call_skill", "name": "read", "input": map[string]any{"path": skillFile}}},
		})), 0o600); err != nil {
			t.Fatal(err)
		}
		w := newPiWorld(t, "--reply", "Port Amsel", "--tool-calls", turnsPath)
		w.writeSuite("geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "allowed_tools":["Read"],`, 1))
		relSkill, err := filepath.Rel(w.dir, skillDir)
		if err != nil {
			t.Fatal(err)
		}
		relBeta, err := filepath.Rel(w.dir, otherSkillDir)
		if err != nil {
			t.Fatal(err)
		}
		plan := w.writePlan("pi-skill-cmp.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "geo.json"}},
  "targets": {
    "without": {
      "adapter": "pi",
      "model": "openai/gpt-6.2-sol",
      "effort": "low",
      "skills": {"beta": {"path": "`+filepath.ToSlash(relBeta)+`", "files": []}}
    },
    "with": {
      "adapter": "pi",
      "model": "openai/gpt-6.2-sol",
      "effort": "low",
      "skills": {
        "beta": {"path": "`+filepath.ToSlash(relBeta)+`", "files": []},
        "alpha": {"path": "`+filepath.ToSlash(relSkill)+`", "files": []}
      }
    }
  },
  "comparisons": [{"baseline": "without", "candidate": "with", "change": "skill-availability"}]
}`)
		res := w.runAnswering("y\n", "--json", "1", "run", plan)
		if res.exit != 0 {
			t.Fatalf("original skill read on Pi must not set aside: exit %d\nstdout: %s\nstderr: %s", res.exit, res.stdout, res.stderr)
		}
		r := decodeResult(t, res.stdout)
		if r.Counts["setAside"] != 0 {
			t.Fatalf("expected setAside=0, got %+v", r.Counts)
		}
		var baseEvalID, candEvalID string
		for _, ev := range r.Evaluations {
			switch ev.Target {
			case "without":
				baseEvalID = ev.ID
			case "with":
				candEvalID = ev.ID
			}
		}
		cmpEnv, cmpRes := w.runJSON("compare", baseEvalID, candEvalID, "--change", "skill-availability")
		if cmpRes.exit != 0 || !cmpEnv.OK {
			t.Fatalf("compare failed: exit %d %s", cmpRes.exit, cmpRes.stdout)
		}
		var report struct {
			Counts struct {
				Inconclusive int `json:"inconclusive"`
			} `json:"counts"`
			Cases []struct {
				Status string `json:"status"`
			} `json:"cases"`
		}
		decodeData(t, cmpEnv, &report)
		if report.Counts.Inconclusive != 1 || len(report.Cases) != 1 || report.Cases[0].Status != "inconclusive" {
			t.Fatalf("expected inconclusive contribution on Pi: %+v", report)
		}
	})
}

func TestProtectedReadTamperValidation(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	a := s.newReplayAdapter("replay", answerEvents("Port Amsel"), "raw", 0)
	a.register("replay")
	signInFile := s.writeHome(".claude/.credentials.json", `{"access":"MARK-tamper"}`)
	suite := s.writeSuite("evals/geo.json", claudeSuite)
	plan := s.writePlan("plan.json", planFor(suite, "replay"))
	events := slices.Insert(answerEvents("Port Amsel"), 2,
		`{"type":"request","id":"r1","agent":"caller","tool":"Read","input":`+asJSON(map[string]string{"file_path": signInFile})+`,"equivalent":{"tool":"Read","input":`+asJSON(map[string]string{"file_path": signInFile})+`}}`,
		`{"type":"result","request":"r1","status":"failed"}`,
	)
	a.setRun(events, "raw", 0)
	res := s.runAnswering("y\n", "--json", "1", "run", plan)
	if res.exit != 3 {
		t.Fatalf("run: exit %d %s", res.exit, res.stdout)
	}
	batchID, _, _ := decodeProtectedResult(t, res.stdout)
	if env, out := s.runJSON("show", batchID); out.exit != 0 || !env.OK || !strings.Contains(out.stdout, "signInWarning") {
		t.Fatalf("untouched result should retain its warning: exit %d %s", out.exit, out.stdout)
	}
	resultFile := filepath.Join(s.env["EVALSPAN_HOME"], "batches", batchID, "result.json")
	orig, err := os.ReadFile(resultFile)
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name     string
		old, new string
	}{
		{"forged stopped on non-denying adapter", `"stopped": false`, `"stopped": true`},
		{"dropped signInWarning", `"signInWarning": "` + "WARNING: this trial read or may have read a sign-in file; sign in again and rotate any exposed credentials or sessions." + `",`, ``},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tampered := strings.Replace(string(orig), tc.old, tc.new, 1)
			if tampered == string(orig) {
				t.Fatalf("tamper pattern %q not found in result.json", tc.old)
			}
			if err := os.WriteFile(resultFile, []byte(tampered), 0o600); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.WriteFile(resultFile, orig, 0o600) })
			env, out := s.runJSON("show", batchID)
			if out.exit != 6 || env.OK {
				t.Fatalf("tampered result.json should be rejected with exit 6: exit %d %s", out.exit, out.stdout)
			}
		})
	}
}
