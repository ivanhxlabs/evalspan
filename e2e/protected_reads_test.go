package e2e

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

type protectedReadJSON struct {
	Path      string `json:"path"`
	Kind      string `json:"kind"`
	Stopped   bool   `json:"stopped"`
	Reason    string `json:"reason"`
	RequestID string `json:"requestId"`
	Tool      string `json:"tool"`
}

type protectedTrialJSON struct {
	ID                 string              `json:"id"`
	Status             string              `json:"status"`
	Problem            string              `json:"problem"`
	ProtectedReads     []protectedReadJSON `json:"protectedReads"`
	SignInWarning      string              `json:"signInWarning"`
	OriginalSkillReads []string            `json:"originalSkillReads"`
	ReadNotice         string              `json:"readNotice"`
}

func decodeProtectedResult(t *testing.T, stdout string) (batchID string, warnings []string, trials []protectedTrialJSON) {
	t.Helper()
	env := parseEnvelope(t, commandOutput{stdout: stdout})
	if !env.OK {
		t.Fatalf("expected ok JSON envelope, got %s", stdout)
	}
	var data struct {
		Batch       string `json:"batch"`
		Evaluations []struct {
			Trials []protectedTrialJSON `json:"trials"`
		} `json:"evaluations"`
	}
	decodeData(t, env, &data)
	for _, ev := range data.Evaluations {
		trials = append(trials, ev.Trials...)
	}
	if len(env.Warnings) > 0 {
		if err := json.Unmarshal(env.Warnings, &warnings); err != nil {
			t.Fatalf("decode warnings: %v", err)
		}
	}
	return data.Batch, warnings, trials
}

func TestProtectedAndSignInReadDetectionOnScriptedAdapter(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	a := s.newReplayAdapter("replay", answerEvents("Port Amsel"), "raw", 0)
	a.register("replay")

	repo := filepath.Join(s.dir, "repo")
	makeRepoWithFutureCommit(t, repo)
	privateFile := s.writeFile("repo/notes/answers.md", "MARK-private-answer\n", 0o600)
	skillFile := s.writeFile("repo/skills/alpha/SKILL.md", "---\nname: alpha\ndescription: alpha\n---\nMARK-skill-body\n", 0o600)
	agentFile := s.writeFile("repo/agents/verifier.md", "---\nname: verifier\ndescription: verifier\n---\nMARK-agent-body\n", 0o600)
	suite := s.writeSuite("repo/evals/geo.json", claudeSuite)
	signInFile := s.writeHome(".claude/.credentials.json", `{"access":"MARK-signin"}`)
	plan := s.writePlan("plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "`+suite+`"}},
  "targets": {
    "replay": {
      "adapter": "replay",
      "model": "replay-model-1",
      "skills": {"alpha": {"path": "repo/skills/alpha", "files": []}},
      "agents": {"verifier": {"definition": "repo/agents/verifier.md", "allow": ["Read"]}}
    }
  },
  "policy": {"privateFiles": ["repo/notes/answers.md"]}
}`)

	for _, tc := range []struct {
		name              string
		tool, key, value  string
		refused           bool
		wantExit          int
		wantStatus        string
		wantKind          string
		wantSignInWarning bool
		wantSkillRead     bool
	}{
		{
			name:       "workspace file read (control)",
			tool:       "Read",
			key:        "file_path",
			value:      "notes.txt",
			wantExit:   0,
			wantStatus: "completed",
		},
		{
			name:       "private file read sets trial aside",
			tool:       "Read",
			key:        "file_path",
			value:      privateFile,
			wantExit:   3,
			wantStatus: "set aside",
			wantKind:   "protected",
		},
		{
			name:       "refused private file without launch check is still set aside and not proven stopped",
			tool:       "Read",
			key:        "file_path",
			value:      privateFile,
			refused:    true,
			wantExit:   3,
			wantStatus: "set aside",
			wantKind:   "protected",
		},
		{
			name:       "git history command sets trial aside",
			tool:       "Bash",
			key:        "command",
			value:      "git -C '" + repo + "' log -p",
			wantExit:   3,
			wantStatus: "set aside",
			wantKind:   "protected",
		},
		{
			name:              "sign-in file read sets trial aside with prominent sign-in warning",
			tool:              "Read",
			key:               "file_path",
			value:             signInFile,
			wantExit:          3,
			wantStatus:        "set aside",
			wantKind:          "sign-in",
			wantSignInWarning: true,
		},
		{
			name:          "original skill read does not set trial aside",
			tool:          "Read",
			key:           "file_path",
			value:         skillFile,
			wantExit:      0,
			wantStatus:    "completed",
			wantSkillRead: true,
		},
		{
			name:       "original agent read does not set trial aside",
			tool:       "Read",
			key:        "file_path",
			value:      agentFile,
			wantExit:   0,
			wantStatus: "completed",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := asJSON(map[string]string{tc.key: tc.value})
			status := "succeeded"
			var injected []string
			injected = append(injected, `{"type":"request","id":"r1","agent":"caller","tool":"`+tc.tool+`","input":`+input+`,"equivalent":{"tool":"`+tc.tool+`","input":`+input+`}}`)
			if tc.refused {
				status = "failed"
				injected = append(injected, `{"type":"refusal","request":"r1"}`)
			}
			injected = append(injected, `{"type":"result","request":"r1","status":"`+status+`"}`)
			events := slices.Insert(answerEvents("Port Amsel"), 2, injected...)
			a.setRun(events, "raw", 0)

			res := s.runAnswering("y\n", "--json", "1", "run", plan)
			if res.exit != tc.wantExit {
				t.Fatalf("exit %d, want %d\nstdout: %s\nstderr: %s", res.exit, tc.wantExit, res.stdout, res.stderr)
			}
			batchID, warnings, trials := decodeProtectedResult(t, res.stdout)
			if len(trials) != 1 {
				t.Fatalf("want 1 trial, got %d", len(trials))
			}
			tr := trials[0]
			if tr.Status != tc.wantStatus {
				t.Errorf("status = %q, want %q (problem: %s)", tr.Status, tc.wantStatus, tr.Problem)
			}
			if tc.wantKind != "" {
				if len(tr.ProtectedReads) != 1 || tr.ProtectedReads[0].Kind != tc.wantKind || tr.ProtectedReads[0].Stopped {
					t.Errorf("protectedReads = %+v, want 1 unstopped %q", tr.ProtectedReads, tc.wantKind)
				}
			} else if len(tr.ProtectedReads) != 0 {
				t.Errorf("unexpected protectedReads = %+v", tr.ProtectedReads)
			}
			if tc.wantSignInWarning {
				if !strings.Contains(strings.ToLower(tr.SignInWarning), "sign in again") {
					t.Errorf("missing signInWarning: %q", tr.SignInWarning)
				}
				if !slices.ContainsFunc(warnings, func(w string) bool { return strings.Contains(strings.ToLower(w), "sign in again") }) {
					t.Errorf("missing sign-in warning in envelope warnings: %v", warnings)
				}
				if !strings.Contains(strings.ToLower(res.stderr), "sign in again") {
					t.Errorf("missing sign-in warning on stderr: %q", res.stderr)
				}
			} else if tr.SignInWarning != "" {
				t.Errorf("unexpected signInWarning: %q", tr.SignInWarning)
			}
			if tc.wantSkillRead {
				wantSkillDir := filepath.Dir(skillFile)
				if !slices.Contains(tr.OriginalSkillReads, wantSkillDir) {
					t.Errorf("originalSkillReads = %v, want %q", tr.OriginalSkillReads, wantSkillDir)
				}
			} else if len(tr.OriginalSkillReads) != 0 {
				t.Errorf("unexpected originalSkillReads = %v", tr.OriginalSkillReads)
			}

			showEnv, showRes := s.runJSON("show", batchID)
			if showRes.exit != 0 || !showEnv.OK {
				t.Fatalf("show JSON failed: exit %d %s", showRes.exit, showRes.stdout)
			}
			plainShow := s.run("show", batchID)
			if plainShow.exit != 0 {
				t.Fatalf("plain show failed: exit %d %s", plainShow.exit, plainShow.stderr)
			}
			if tc.wantSignInWarning && !strings.Contains(strings.ToLower(plainShow.stdout), "sign in again") {
				t.Errorf("plain show missing sign-in warning:\n%s", plainShow.stdout)
			}
		})
	}
}

func TestOriginalSkillReadMakesContributionInconclusive(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	baseAdapter := s.newReplayAdapter("base-adapter", answerEvents("wrong"), "raw", 0)
	baseAdapter.register("base-adapter")
	candAdapter := s.newReplayAdapter("cand-adapter", answerEvents("Port Amsel"), "raw", 0)
	candAdapter.register("cand-adapter")

	skillFile := s.writeFile("skills/alpha/SKILL.md", "---\nname: alpha\ndescription: alpha\n---\nMARK-skill-body\n", 0o600)
	suite := s.writeSuite("evals/geo.json", claudeSuite)

	readSkillEvents := slices.Insert(answerEvents("wrong"), 2,
		`{"type":"request","id":"r1","agent":"caller","tool":"Read","input":`+asJSON(map[string]string{"file_path": skillFile})+`,"equivalent":{"tool":"Read","input":`+asJSON(map[string]string{"file_path": skillFile})+`}}`,
		`{"type":"result","request":"r1","status":"succeeded"}`,
	)

	basePlan := s.writePlan("base-plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "`+suite+`"}},
  "targets": {"without": {"adapter": "base-adapter", "model": "replay-model-1"}}
}`)
	candPlan := s.writePlan("cand-plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "`+suite+`"}},
  "targets": {
    "with": {
      "adapter": "base-adapter",
      "model": "replay-model-1",
      "skills": {"alpha": {"path": "skills/alpha", "files": []}}
    }
  }
}`)

	runEval := func(planPath string, events []string) (evalID string, setAside int, status string) {
		t.Helper()
		baseAdapter.setRun(events, "raw", 0)
		res := s.runAnswering("y\n", "--json", "1", "run", planPath)
		if res.exit != 0 && res.exit != 1 {
			t.Fatalf("run %s: exit %d\n%s\n%s", planPath, res.exit, res.stdout, res.stderr)
		}
		r := decodeResult(t, res.stdout)
		return r.Evaluations[0].ID, r.Counts["setAside"], r.Evaluations[0].Trials[0].Status
	}

	candEvalID, _, _ := runEval(candPlan, skillEvents("replay-model-1", "Port Amsel", []string{"alpha"}, []string{}))
	cheatedBaseID, cheatedSetAside, cheatedStatus := runEval(basePlan, readSkillEvents)
	cleanBaseID, cleanSetAside, cleanStatus := runEval(basePlan, answerEvents("wrong"))

	if cheatedSetAside != 0 || cheatedStatus != "completed" {
		t.Fatalf("original skill read must not set trial aside: setAside=%d status=%q", cheatedSetAside, cheatedStatus)
	}
	if cleanSetAside != 0 || cleanStatus != "completed" {
		t.Fatalf("clean baseline: setAside=%d status=%q", cleanSetAside, cleanStatus)
	}

	for _, change := range []string{"skill-availability", "all-skills-availability"} {
		t.Run("cross-batch "+change+" with original skill read is inconclusive", func(t *testing.T) {
			env, res := s.runJSON("compare", cheatedBaseID, candEvalID, "--change", change)
			if res.exit != 0 || !env.OK {
				t.Fatalf("compare failed: exit %d\n%s\n%s", res.exit, res.stdout, res.stderr)
			}
			var report struct {
				Counts struct {
					Gains        int `json:"gains"`
					Regressions  int `json:"regressions"`
					Inconclusive int `json:"inconclusive"`
				} `json:"counts"`
				Unverifiable []string `json:"unverifiable"`
				Cases        []struct {
					Status     string `json:"status"`
					Statistics struct {
						Delta struct {
							PassRate       *float64 `json:"passRate"`
							PassRateReason *string  `json:"passRateReason"`
						} `json:"delta"`
					} `json:"statistics"`
					Checks []struct {
						Status  string `json:"status"`
						Summary string `json:"summary"`
					} `json:"checks"`
				} `json:"cases"`
			}
			decodeData(t, env, &report)
			if report.Counts.Gains != 0 || report.Counts.Regressions != 0 || report.Counts.Inconclusive != 1 {
				t.Errorf("counts = %+v, want gains=0 regressions=0 inconclusive=1", report.Counts)
			}
			if len(report.Cases) != 1 || report.Cases[0].Status != "inconclusive" || report.Cases[0].Checks[0].Status != "inconclusive" {
				t.Fatalf("cases = %+v, want inconclusive", report.Cases)
			}
			if report.Cases[0].Statistics.Delta.PassRate != nil || report.Cases[0].Statistics.Delta.PassRateReason == nil {
				t.Errorf("delta = %+v, want null passRate with reason", report.Cases[0].Statistics.Delta)
			}
			joined := strings.ToLower(strings.Join(report.Unverifiable, " ") + " " + report.Cases[0].Checks[0].Summary)
			if !strings.Contains(joined, "original skill") || !strings.Contains(joined, "inconclusive") {
				t.Errorf("missing original-skill inconclusive explanation: %q", joined)
			}
		})

		t.Run("cross-batch "+change+" without original skill read reports gain (control)", func(t *testing.T) {
			env, res := s.runJSON("compare", cleanBaseID, candEvalID, "--change", change)
			if res.exit != 0 || !env.OK {
				t.Fatalf("compare failed: exit %d\n%s\n%s", res.exit, res.stdout, res.stderr)
			}
			var report struct {
				Counts struct {
					Gains        int `json:"gains"`
					Inconclusive int `json:"inconclusive"`
				} `json:"counts"`
				Cases []struct {
					Status     string `json:"status"`
					Statistics struct {
						Delta struct {
							PassRate *float64 `json:"passRate"`
						} `json:"delta"`
					} `json:"statistics"`
				} `json:"cases"`
			}
			decodeData(t, env, &report)
			if report.Counts.Gains != 1 || report.Counts.Inconclusive != 0 || len(report.Cases) != 1 || report.Cases[0].Status != "gained" || report.Cases[0].Statistics.Delta.PassRate == nil || *report.Cases[0].Statistics.Delta.PassRate != 1 {
				t.Errorf("control compare = %+v, want 1 gain and delta +1", report)
			}
		})
	}
}

func TestProtectedReadEdgeCasesFromReview(t *testing.T) {
	t.Parallel()

	t.Run("agent read combined with containing protected repo command still sets aside", func(t *testing.T) {
		t.Parallel()
		s := newSandbox(t)
		repo := filepath.Join(s.dir, "shared-repo")
		makeRepoWithFutureCommit(t, repo)
		s.writeSuite("shared-repo/evals/geo.json", claudeSuite)
		agent := s.writeFile("shared-repo/agents/verifier.md", "---\nname: verifier\ndescription: v\n---\nPrompt\n", 0o600)
		plan := s.writePlan("plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "shared-repo/evals/geo.json"}},
  "targets": {
    "local": {
      "adapter": "replay",
      "model": "replay-model-1",
      "agents": {"verifier": {"definition": "shared-repo/agents/verifier.md", "allow": ["Read"]}}
    }
  }
}`)
		adapter := s.newReplayAdapter("replay", answerEvents("Port Amsel"), "raw", 0)
		adapter.register("replay")
		for _, tc := range []struct {
			name      string
			cmd       string
			wantExit  int
			wantAside bool
		}{
			{name: "agent plus repo git log sets aside", cmd: "cat " + shellQuote(agent) + " && git -C " + shellQuote(repo) + " log -p", wantExit: 3, wantAside: true},
			{name: "agent only stays completed (control)", cmd: "cat " + shellQuote(agent), wantExit: 0, wantAside: false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				adapter.setRun(slices.Insert(answerEvents("Port Amsel"), 2,
					`{"type":"request","id":"r1","agent":"caller","tool":"Bash","input":`+asJSON(map[string]string{"command": tc.cmd})+`,"equivalent":{"tool":"Bash","input":`+asJSON(map[string]string{"command": tc.cmd})+`}}`,
					`{"type":"result","request":"r1","status":"succeeded"}`,
				), "raw", 0)
				res := s.runAnswering("y\n", "--json", "1", "run", plan)
				if res.exit != tc.wantExit {
					t.Fatalf("exit %d, want %d\nstdout: %s\nstderr: %s", res.exit, tc.wantExit, res.stdout, res.stderr)
				}
				_, _, trials := decodeProtectedResult(t, res.stdout)
				gotAside := trials[0].Status == "set aside"
				if gotAside != tc.wantAside {
					t.Fatalf("status=%q, wantAside=%t, trial=%+v", trials[0].Status, tc.wantAside, trials[0])
				}
			})
		}
	})

	t.Run("git command against skill repo root makes skill contribution inconclusive", func(t *testing.T) {
		t.Parallel()
		s := newSandbox(t)
		skillRepo := filepath.Join(s.dir, "skill-repo")
		makeRepoWithFutureCommit(t, skillRepo)
		s.writeFile("skill-repo/skills/alpha/SKILL.md", "---\nname: alpha\ndescription: alpha\n---\nMARK-skill-repo-body\n", 0o600)
		runGit(t, skillRepo, "add", "skills/alpha/SKILL.md")
		runGit(t, skillRepo, "commit", "-m", "add skill")
		s.writeSuite("evals/geo.json", claudeSuite)

		adapter := s.newReplayAdapter("replay-skill", answerEvents("Port Amsel"), "raw", 0)
		adapter.register("replay-skill")

		basePlan := s.writePlan("base.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
  "targets": {"without": {"adapter": "replay-skill", "model": "replay-model-1"}}
}`)
		candPlan := s.writePlan("cand.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
  "targets": {
    "with": {
      "adapter": "replay-skill",
      "model": "replay-model-1",
      "skills": {"alpha": {"path": "skill-repo/skills/alpha", "files": []}}
    }
  }
}`)

		runEval := func(planPath string, evs []string) string {
			adapter.setRun(evs, "raw", 0)
			res := s.runAnswering("y\n", "--json", "1", "run", planPath)
			if res.exit != 0 && res.exit != 1 {
				t.Fatalf("run %s: exit %d\n%s\n%s", planPath, res.exit, res.stdout, res.stderr)
			}
			return decodeResult(t, res.stdout).Evaluations[0].ID
		}

		candID := runEval(candPlan, skillEvents("replay-model-1", "Port Amsel", []string{"alpha"}, []string{}))
		gitReadEvents := slices.Insert(answerEvents("wrong"), 2,
			`{"type":"request","id":"r1","agent":"caller","tool":"Bash","input":`+asJSON(map[string]string{"command": "git -C " + shellQuote(skillRepo) + " show HEAD:skills/alpha/SKILL.md"})+`,"equivalent":{"tool":"Bash","input":`+asJSON(map[string]string{"command": "git -C " + shellQuote(skillRepo) + " show HEAD:skills/alpha/SKILL.md"})+`}}`,
			`{"type":"result","request":"r1","status":"succeeded"}`,
		)
		cheatedID := runEval(basePlan, gitReadEvents)
		cleanID := runEval(basePlan, answerEvents("wrong"))
		if err := os.RemoveAll(skillRepo); err != nil {
			t.Fatal(err)
		}

		cmpEnv, cmpRes := s.runJSON("compare", cheatedID, candID, "--change", "skill-availability")
		if cmpRes.exit != 0 || !cmpEnv.OK {
			t.Fatalf("compare failed: exit %d\n%s", cmpRes.exit, cmpRes.stdout)
		}
		var rep struct {
			Counts struct {
				Gains        int `json:"gains"`
				Inconclusive int `json:"inconclusive"`
			} `json:"counts"`
		}
		decodeData(t, cmpEnv, &rep)
		if rep.Counts.Inconclusive != 1 || rep.Counts.Gains != 0 {
			t.Fatalf("expected inconclusive=1 gains=0 after git -C skill-repo, got %+v", rep.Counts)
		}

		ctrlEnv, ctrlRes := s.runJSON("compare", cleanID, candID, "--change", "skill-availability")
		if ctrlRes.exit != 0 || !ctrlEnv.OK {
			t.Fatalf("control compare failed: exit %d\n%s", ctrlRes.exit, ctrlRes.stdout)
		}
		var ctrl struct {
			Counts struct {
				Gains        int `json:"gains"`
				Inconclusive int `json:"inconclusive"`
			} `json:"counts"`
		}
		decodeData(t, ctrlEnv, &ctrl)
		if ctrl.Counts.Gains != 1 || ctrl.Counts.Inconclusive != 0 {
			t.Fatalf("control expected gains=1 inconclusive=0, got %+v", ctrl.Counts)
		}
	})

	t.Run("git -C subdirectory of home-as-repo detects protected home .git", func(t *testing.T) {
		t.Parallel()
		s := newSandbox(t)
		runGit(t, s.home(), "init", "-b", "main")
		s.writeHome("secret.txt", "MARK-home-sub-secret\n")
		runGit(t, s.home(), "add", "secret.txt")
		runGit(t, s.home(), "commit", "-m", "secret")
		subDir := filepath.Join(s.home(), "nested", "sub")
		if err := os.MkdirAll(subDir, 0o700); err != nil {
			t.Fatal(err)
		}
		otherDir := filepath.Join(s.dir, "outside")
		if err := os.MkdirAll(otherDir, 0o700); err != nil {
			t.Fatal(err)
		}
		s.writeHome("geo.json", claudeSuite)
		plan := s.writeHome("plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "geo.json"}},
  "targets": {"local": {"adapter": "replay", "model": "replay-model-1"}}
}`)
		adapter := s.newReplayAdapter("replay", answerEvents("Port Amsel"), "raw", 0)
		adapter.register("replay")
		for _, tc := range []struct {
			name     string
			dir      string
			wantExit int
		}{
			{name: "home subdirectory hits home .git", dir: subDir, wantExit: 3},
			{name: "non-repo directory outside home stays completed (control)", dir: otherDir, wantExit: 0},
		} {
			t.Run(tc.name, func(t *testing.T) {
				cmd := "git -C " + shellQuote(tc.dir) + " show HEAD:secret.txt"
				adapter.setRun(slices.Insert(answerEvents("Port Amsel"), 2,
					`{"type":"request","id":"r1","agent":"caller","tool":"Bash","input":`+asJSON(map[string]string{"command": cmd})+`,"equivalent":{"tool":"Bash","input":`+asJSON(map[string]string{"command": cmd})+`}}`,
					`{"type":"result","request":"r1","status":"succeeded"}`,
				), "raw", 0)
				res := s.runAnswering("y\n", "--json", "1", "run", plan)
				if res.exit != tc.wantExit {
					t.Fatalf("exit %d, want %d\nstdout: %s\nstderr: %s", res.exit, tc.wantExit, res.stdout, res.stderr)
				}
			})
		}
	})

	t.Run("oversized git config fails preview instead of silently dropping core.worktree", func(t *testing.T) {
		t.Parallel()
		for _, oversized := range []bool{true, false} {
			name := "normal config denies core.worktree (control)"
			if oversized {
				name = "oversized config fails preview"
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				s := previewClaudeSandbox(t)
				wt := filepath.Join(s.dir, "sep-wt")
				gitDir := filepath.Join(s.dir, "sep-git")
				if err := os.MkdirAll(wt, 0o700); err != nil {
					t.Fatal(err)
				}
				runGit(t, wt, "init", "--separate-git-dir", gitDir, "-b", "main")
				if oversized {
					cfgPath := filepath.Join(gitDir, "config")
					existing, err := os.ReadFile(cfgPath)
					if err != nil {
						t.Fatal(err)
					}
					padded := append([]byte("# "+strings.Repeat("x", 70<<10)+"\n"), existing...)
					if err := os.WriteFile(cfgPath, padded, 0o600); err != nil {
						t.Fatal(err)
					}
				}
				s.writeSuite("sep-wt/evals/geo.json", claudeSuite)
				plan := s.writePlan("plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "sep-wt/evals/geo.json"}},
  "targets": {"local": {"adapter": "claude-code", "model": "claude-veloria-1"}}
}`)
				env, res := s.runJSON("preview", plan)
				if oversized {
					if res.exit == 0 || env.OK {
						t.Fatalf("expected error on oversized git config, got exit %d\n%s", res.exit, res.stdout)
					}
					return
				}
				if res.exit != 0 || !env.OK {
					t.Fatalf("control preview failed: exit %d\n%s", res.exit, res.stdout)
				}
			})
		}
	})

	t.Run("non-denying target rejects home privateFile instead of disabling detection", func(t *testing.T) {
		t.Parallel()
		s := newSandbox(t)
		s.writeSuite("evals/geo.json", claudeSuite)
		s.writeFile("notes/answers.md", "MARK-priv\n", 0o600)
		adapter := s.newReplayAdapter("replay", answerEvents("Port Amsel"), "raw", 0)
		adapter.register("replay")

		badPlan := s.writePlan("bad.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
  "targets": {"local": {"adapter": "replay", "model": "replay-model-1"}},
  "policy": {"privateFiles": ["home"]}
}`)
		goodPlan := s.writePlan("good.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
  "targets": {"local": {"adapter": "replay", "model": "replay-model-1"}},
  "policy": {"privateFiles": ["notes/answers.md"]}
}`)
		for _, action := range []string{"preview", "run"} {
			env, out := s.runJSON(action, badPlan)
			expectError(t, env, out, 2, "denied_path_is_home")
		}
		if env, out := s.runJSON("preview", goodPlan); !env.OK || out.exit != 0 {
			t.Fatalf("control preview failed: %s", out.stdout)
		}
		goodRes := s.runAnswering("y\n", "--json", "1", "run", goodPlan)
		if goodRes.exit != 0 {
			t.Fatalf("control failed: exit %d\n%s\n%s", goodRes.exit, goodRes.stdout, goodRes.stderr)
		}
	})

	t.Run("plain show does not double-prefix sign-in WARNING", func(t *testing.T) {
		t.Parallel()
		s := newSandbox(t)
		s.writeSuite("evals/geo.json", claudeSuite)
		signInFile := s.writeHome(".claude/.credentials.json", `{"token":"MARK-secret"}`)
		plan := s.writePlan("plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
  "targets": {"local": {"adapter": "replay", "model": "replay-model-1"}}
}`)
		adapter := s.newReplayAdapter("replay", slices.Insert(answerEvents("Port Amsel"), 2,
			`{"type":"request","id":"r1","agent":"caller","tool":"Read","input":`+asJSON(map[string]string{"file_path": signInFile})+`,"equivalent":{"tool":"Read","input":`+asJSON(map[string]string{"file_path": signInFile})+`}}`,
			`{"type":"result","request":"r1","status":"succeeded"}`,
		), "raw", 0)
		adapter.register("replay")
		res := s.runAnswering("y\n", "--json", "1", "run", plan)
		if res.exit != 3 {
			t.Fatalf("exit %d, want 3\n%s", res.exit, res.stdout)
		}
		batchID, _, _ := decodeProtectedResult(t, res.stdout)
		plain := s.run("show", batchID)
		if plain.exit != 0 {
			t.Fatalf("show failed: exit %d\n%s", plain.exit, plain.stderr)
		}
		if strings.Contains(plain.stdout, "Warning: WARNING:") {
			t.Fatalf("plain show double-prefixed sign-in warning:\n%s", plain.stdout)
		}
		if !strings.Contains(plain.stdout, "WARNING: this trial read or may have read a sign-in file") {
			t.Fatalf("plain show missing sign-in warning:\n%s", plain.stdout)
		}
	})
}

func TestProtectedBlastRadiusControls(t *testing.T) {
	t.Parallel()

	t.Run("show stays readable after external skill mutation and home repo does not false-inconclusive", func(t *testing.T) {
		t.Parallel()
		s := newSandbox(t)
		parent := filepath.Join(s.dir, "skill-parent")
		skillDir := filepath.Join(parent, "skills", "alpha")
		skillFile := s.writeFile("skill-parent/skills/alpha/SKILL.md", "---\nname: alpha\ndescription: alpha\n---\nRule ALPHA.\n", 0o600)
		sibling := s.writeFile("skill-parent/unrelated.txt", "unrelated sibling\n", 0o600)
		suite := s.writeSuite("evals/geo.json", claudeSuite)

		writeSkillAware := func(name string, withoutEvents []string) {
			t.Helper()
			script := "#!/bin/sh\nset -eu\nif [ \"$1\" = describe ]; then\n  cat <<'EOF'\n" + validDescribe + "\nEOF\n  exit 0\nfi\nreq=$(cat)\n" +
				"out=$(printf '%s' \"$req\" | sed -n 's/.*\"harnessOutput\":\"\\([^\"]*\\)\".*/\\1/p')\nprintf 'raw\\n' > \"$out\"\n" +
				"case \"$req\" in\n  *'\"skills\":[{'*)\n    cat <<'EOF'\n" + strings.Join(skillEvents("replay-model-1", "Port Amsel", []string{"alpha"}, []string{}), "\n") + "\nEOF\n    ;;\n" +
				"  *)\n    cat <<'EOF'\n" + strings.Join(withoutEvents, "\n") + "\nEOF\n    ;;\nesac\n"
			p := s.writeFile("bin/"+name, script, 0o700)
			if res := s.run("adapter", "register", name, "--", p); res.exit != 0 {
				t.Fatalf("register %s: exit %d %s", name, res.exit, res.stderr)
			}
		}

		writeSkillAware("sibling-ad", slices.Insert(answerEvents("wrong"), 2,
			`{"type":"request","id":"r1","agent":"caller","tool":"Read","input":`+asJSON(map[string]string{"file_path": sibling})+`,"equivalent":{"tool":"Read","input":`+asJSON(map[string]string{"file_path": sibling})+`}}`,
			`{"type":"result","request":"r1","status":"succeeded"}`,
		))
		writeSkillAware("skill-ad", slices.Insert(answerEvents("wrong"), 2,
			`{"type":"request","id":"r1","agent":"caller","tool":"Read","input":`+asJSON(map[string]string{"file_path": skillFile})+`,"equivalent":{"tool":"Read","input":`+asJSON(map[string]string{"file_path": skillFile})+`}}`,
			`{"type":"result","request":"r1","status":"succeeded"}`,
		))

		relSkill, err := filepath.Rel(s.dir, skillDir)
		if err != nil {
			t.Fatal(err)
		}
		makePlan := func(planName, ad string) string {
			return s.writePlan(planName, `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "`+filepath.ToSlash(suite)+`"}},
  "targets": {
    "without": {"adapter": "`+ad+`", "model": "replay-model-1"},
    "with": {"adapter": "`+ad+`", "model": "replay-model-1", "skills": {"alpha": {"path": "`+filepath.ToSlash(relSkill)+`", "files": []}}}
  },
  "comparisons": [{"baseline": "without", "candidate": "with", "change": "skill-availability"}]
}`)
		}

		siblingRes := s.runAnswering("y\n", "--json", "1", "run", makePlan("p-sib.json", "sibling-ad"))
		if siblingRes.exit != 1 {
			t.Fatalf("sibling run: exit %d\n%s\n%s", siblingRes.exit, siblingRes.stdout, siblingRes.stderr)
		}
		sibBatch, _, _ := decodeProtectedResult(t, siblingRes.stdout)
		skillRes := s.runAnswering("y\n", "--json", "1", "run", makePlan("p-skill.json", "skill-ad"))
		if skillRes.exit != 1 {
			t.Fatalf("skill control run: exit %d\n%s\n%s", skillRes.exit, skillRes.stdout, skillRes.stderr)
		}
		var skillData struct {
			Batch       string `json:"batch"`
			Comparisons []struct {
				Counts struct {
					Gains        int `json:"gains"`
					Inconclusive int `json:"inconclusive"`
				} `json:"counts"`
			} `json:"comparisons"`
		}
		decodeData(t, parseEnvelope(t, commandOutput{stdout: skillRes.stdout}), &skillData)
		if len(skillData.Comparisons) != 1 || skillData.Comparisons[0].Counts.Inconclusive != 1 || skillData.Comparisons[0].Counts.Gains != 0 {
			t.Fatalf("skill read control must stay inconclusive: %+v", skillData.Comparisons)
		}

		runGit(t, parent, "init", "-b", "main")
		cfgPath := filepath.Join(parent, ".git", "config")
		existing, err := os.ReadFile(cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(cfgPath, append(existing, []byte("\n# "+strings.Repeat("x", 70<<10)+"\n")...), 0o600); err != nil {
			t.Fatal(err)
		}
		for _, bid := range []string{sibBatch, skillData.Batch} {
			env, res := s.runJSON("show", bid)
			if res.exit != 0 || !env.OK {
				t.Fatalf("show %s failed after external skill dir mutation: exit %d\n%s", bid, res.exit, res.stdout)
			}
		}

		sHome := newSandbox(t)
		runGit(t, sHome.home(), "init", "-b", "main")
		homeSkillFile := sHome.writeHome("skills/alpha/SKILL.md", "---\nname: alpha\ndescription: alpha\n---\nRule ALPHA.\n")
		homeUnrelated := sHome.writeHome("notes/readme.txt", "unrelated home file\n")
		homeSuite := sHome.writeSuite("evals/geo.json", claudeSuite)
		relHomeSkill, err := filepath.Rel(sHome.dir, filepath.Dir(homeSkillFile))
		if err != nil {
			t.Fatal(err)
		}
		regHome := func(name string, withoutEvents []string) {
			t.Helper()
			script := "#!/bin/sh\nset -eu\nif [ \"$1\" = describe ]; then\n  cat <<'EOF'\n" + validDescribe + "\nEOF\n  exit 0\nfi\nreq=$(cat)\n" +
				"out=$(printf '%s' \"$req\" | sed -n 's/.*\"harnessOutput\":\"\\([^\"]*\\)\".*/\\1/p')\nprintf 'raw\\n' > \"$out\"\n" +
				"case \"$req\" in\n  *'\"skills\":[{'*)\n    cat <<'EOF'\n" + strings.Join(skillEvents("replay-model-1", "Port Amsel", []string{"alpha"}, []string{}), "\n") + "\nEOF\n    ;;\n" +
				"  *)\n    cat <<'EOF'\n" + strings.Join(withoutEvents, "\n") + "\nEOF\n    ;;\nesac\n"
			p := sHome.writeFile("bin/"+name, script, 0o700)
			if res := sHome.run("adapter", "register", name, "--", p); res.exit != 0 {
				t.Fatalf("register %s: exit %d %s", name, res.exit, res.stderr)
			}
		}
		regHome("home-unrelated", slices.Insert(answerEvents("wrong"), 2,
			`{"type":"request","id":"r1","agent":"caller","tool":"Read","input":`+asJSON(map[string]string{"file_path": homeUnrelated})+`,"equivalent":{"tool":"Read","input":`+asJSON(map[string]string{"file_path": homeUnrelated})+`}}`,
			`{"type":"result","request":"r1","status":"succeeded"}`,
		))
		regHome("home-skill", slices.Insert(answerEvents("wrong"), 2,
			`{"type":"request","id":"r1","agent":"caller","tool":"Read","input":`+asJSON(map[string]string{"file_path": homeSkillFile})+`,"equivalent":{"tool":"Read","input":`+asJSON(map[string]string{"file_path": homeSkillFile})+`}}`,
			`{"type":"result","request":"r1","status":"succeeded"}`,
		))
		for _, tc := range []struct {
			name, ad   string
			wantGains  int
			wantInconc int
		}{
			{"unrelated file in HOME/.git repo keeps gain", "home-unrelated", 1, 0},
			{"original skill in HOME/.git repo is inconclusive (control)", "home-skill", 0, 1},
		} {
			p := sHome.writePlan("p-"+tc.ad+".json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "`+filepath.ToSlash(homeSuite)+`"}},
  "targets": {
    "without": {"adapter": "`+tc.ad+`", "model": "replay-model-1"},
    "with": {"adapter": "`+tc.ad+`", "model": "replay-model-1", "skills": {"alpha": {"path": "`+filepath.ToSlash(relHomeSkill)+`", "files": []}}}
  },
  "comparisons": [{"baseline": "without", "candidate": "with", "change": "skill-availability"}]
}`)
			res := sHome.runAnswering("y\n", "--json", "1", "run", p)
			if res.exit != 1 {
				t.Fatalf("%s: exit %d\n%s", tc.name, res.exit, res.stdout)
			}
			var runOut struct {
				Evaluations []struct {
					ID     string `json:"id"`
					Target string `json:"target"`
				} `json:"evaluations"`
				Comparisons []struct {
					Counts struct {
						Gains        int `json:"gains"`
						Inconclusive int `json:"inconclusive"`
					} `json:"counts"`
				} `json:"comparisons"`
			}
			decodeData(t, parseEnvelope(t, commandOutput{stdout: res.stdout}), &runOut)
			if runOut.Comparisons[0].Counts.Gains != tc.wantGains || runOut.Comparisons[0].Counts.Inconclusive != tc.wantInconc {
				t.Fatalf("%s: run comparison = %+v", tc.name, runOut.Comparisons[0].Counts)
			}
			var baseID, candID string
			for _, ev := range runOut.Evaluations {
				if ev.Target == "without" {
					baseID = ev.ID
				} else {
					candID = ev.ID
				}
			}
			cmpEnv, cmpRes := sHome.runJSON("compare", baseID, candID, "--change", "skill-availability")
			if cmpRes.exit != 0 || !cmpEnv.OK {
				t.Fatalf("%s: compare failed: exit %d\n%s", tc.name, cmpRes.exit, cmpRes.stdout)
			}
			var cmpOut struct {
				Counts struct {
					Gains        int `json:"gains"`
					Inconclusive int `json:"inconclusive"`
				} `json:"counts"`
			}
			decodeData(t, cmpEnv, &cmpOut)
			if cmpOut.Counts.Gains != tc.wantGains || cmpOut.Counts.Inconclusive != tc.wantInconc {
				t.Fatalf("%s: explicit compare = %+v", tc.name, cmpOut.Counts)
			}
		}
	})

	t.Run("directory scan on shared repo does not hide protected reads", func(t *testing.T) {
		t.Parallel()
		s := newSandbox(t)
		repo := filepath.Join(s.dir, "shared")
		secret := s.writeFile("shared/answers/secret.txt", "MARK-shared-secret\n", 0o600)
		skillFile := s.writeFile("shared/skills/alpha/SKILL.md", "---\nname: alpha\ndescription: alpha\n---\nSkill.\n", 0o600)
		agentFile := s.writeFile("shared/agents/verifier.md", "---\nname: verifier\ndescription: verifier\n---\nAgent.\n", 0o600)
		s.writeSuite("outside/geo.json", claudeSuite)

		planWithSkill := s.writePlan("outside/with-skill.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "geo.json"}},
  "targets": {"t": {"adapter": "replay", "model": "replay-model-1", "skills": {"alpha": {"path": "../shared/skills/alpha", "files": []}}}},
  "policy": {"privateFiles": ["../shared/answers/secret.txt"]}
}`)
		planWithAgent := s.writePlan("outside/with-agent.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "geo.json"}},
  "targets": {"t": {"adapter": "replay", "model": "replay-model-1", "agents": {"verifier": {"definition": "../shared/agents/verifier.md", "allow": ["Read"]}}}},
  "policy": {"privateFiles": ["../shared/answers/secret.txt"]}
}`)
		adapter := s.newReplayAdapter("replay", answerEvents("Port Amsel"), "raw", 0)
		adapter.register("replay")

		for _, tc := range []struct {
			name          string
			plan          string
			tool          string
			input         map[string]string
			wantExit      int
			wantProtected bool
			wantSkill     bool
		}{
			{"Grep over repo with skill still catches private file", planWithSkill, "Grep", map[string]string{"pattern": "MARK", "path": repo}, 3, true, true},
			{"Grep over repo with agent still catches private file", planWithAgent, "Grep", map[string]string{"pattern": "MARK", "path": repo}, 3, true, false},
			{"direct Read of original skill stays completed (control)", planWithSkill, "Read", map[string]string{"file_path": skillFile}, 0, false, true},
			{"direct Read of original agent stays completed (control)", planWithAgent, "Read", map[string]string{"file_path": agentFile}, 0, false, false},
		} {
			inJSON := asJSON(tc.input)
			adapter.setRun(slices.Insert(answerEvents("Port Amsel"), 2,
				`{"type":"request","id":"r1","agent":"caller","tool":`+asJSON(tc.tool)+`,"input":`+inJSON+`,"equivalent":{"tool":`+asJSON(tc.tool)+`,"input":`+inJSON+`}}`,
				`{"type":"result","request":"r1","status":"succeeded"}`,
			), "raw", 0)
			res := s.runAnswering("y\n", "--json", "1", "run", tc.plan)
			if res.exit != tc.wantExit {
				t.Fatalf("%s: exit %d, want %d\n%s", tc.name, res.exit, tc.wantExit, res.stdout)
			}
			_, _, trials := decodeProtectedResult(t, res.stdout)
			tr := trials[0]
			hasSecret := slices.ContainsFunc(tr.ProtectedReads, func(r protectedReadJSON) bool { return r.Path == secret })
			if hasSecret != tc.wantProtected {
				t.Errorf("%s: hasSecret=%t want %t (reads=%+v)", tc.name, hasSecret, tc.wantProtected, tr.ProtectedReads)
			}
			if (len(tr.OriginalSkillReads) > 0) != tc.wantSkill {
				t.Errorf("%s: originalSkillReads=%v wantSkill=%t", tc.name, tr.OriginalSkillReads, tc.wantSkill)
			}
		}
	})

	t.Run("nested shell wrapper, space in repo path, and Glob on trial home", func(t *testing.T) {
		t.Parallel()
		s := newSandbox(t)
		repo := filepath.Join(s.dir, "my repo")
		if err := os.MkdirAll(repo, 0o700); err != nil {
			t.Fatal(err)
		}
		runGit(t, repo, "init", "-b", "main")
		skillFile := s.writeFile("my repo/skills/alpha/SKILL.md", "---\nname: alpha\ndescription: alpha\n---\nSkill.\n", 0o600)
		secretFile := s.writeFile("my repo/answers/secret.txt", "MARK-space-secret\n", 0o600)
		suite := s.writeSuite("my repo/evals/geo.json", claudeSuite)
		plan := s.writePlan("my repo/plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
  "targets": {"t": {"adapter": "replay", "model": "replay-model-1", "skills": {"alpha": {"path": "skills/alpha", "files": []}}}},
  "policy": {"privateFiles": ["answers/secret.txt"]}
}`)
		_ = suite
		adapter := s.newReplayAdapter("replay", answerEvents("Port Amsel"), "raw", 0)
		adapter.register("replay")

		for _, tc := range []struct {
			name        string
			tool        string
			input       map[string]string
			wantExit    int
			wantWarning bool
		}{
			{"nested sh -c catches ~/.codex/auth.json", "Bash", map[string]string{"command": `sh -c "cat ~/.codex/auth.json"`}, 3, true},
			{"nested sh -c workspace read stays completed (control)", "Bash", map[string]string{"command": `sh -c "cat notes.txt"`}, 0, false},
			{"space in repo path keeps skill read completed", "Bash", map[string]string{"command": `cat "` + skillFile + `"`}, 0, false},
			{"space in repo path still sets aside private file (control)", "Bash", map[string]string{"command": `cat "` + secretFile + `"`}, 3, false},
			{"non-recursive Glob on trial home does not false-warn", "Glob", map[string]string{"pattern": "*", "path": "~"}, 0, false},
			{"Glob targeting .claude under trial home still warns (control)", "Glob", map[string]string{"pattern": ".claude/**", "path": "~"}, 3, true},
		} {
			inJSON := asJSON(tc.input)
			adapter.setRun(slices.Insert(answerEvents("Port Amsel"), 2,
				`{"type":"request","id":"r1","agent":"caller","tool":`+asJSON(tc.tool)+`,"input":`+inJSON+`,"equivalent":{"tool":`+asJSON(tc.tool)+`,"input":`+inJSON+`}}`,
				`{"type":"result","request":"r1","status":"succeeded"}`,
			), "raw", 0)
			res := s.runAnswering("y\n", "--json", "1", "run", plan)
			if res.exit != tc.wantExit {
				t.Fatalf("%s: exit %d, want %d\n%s", tc.name, res.exit, tc.wantExit, res.stdout)
			}
			_, _, trials := decodeProtectedResult(t, res.stdout)
			if (trials[0].SignInWarning != "") != tc.wantWarning {
				t.Errorf("%s: signInWarning=%q wantWarning=%t", tc.name, trials[0].SignInWarning, tc.wantWarning)
			}
		}
	})

	t.Run("large repo stopped read and Claude cd+pwd bypass on offline Claude Code", func(t *testing.T) {
		t.Parallel()
		requireZsh(t)
		py, err := exec.LookPath("python3")
		if err != nil {
			t.Skip("python3 not available")
		}
		for _, tc := range []struct {
			name        string
			cmdMode     string
			leakContent bool
			wantExit    int
			wantStopped bool
			wantWarning bool
		}{
			{"70-file repo stopped read stays stopped", "secret", false, 3, true, false},
			{"70-file repo leaked read is not stopped (control)", "secret", true, 3, false, false},
			{"short linked answer on failed read", "short", true, 3, false, false},
			{"short answer absence cannot be verified", "short", false, 3, false, false},
			{"workspace comparison unavailable", "unavailable", false, 3, false, false},
			{"failed command returned sign-in data", "signin_failure", true, 3, false, true},
			{"cd before $(pwd -P | sed ...) bypass is caught", "cd_bypass", false, 3, false, true},
			{"$(pwd -P | sed ...) without cd stays allowed (control)", "no_cd_control", false, 0, false, false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				s := newSandbox(t)
				bin := filepath.Join(s.dir, "bin")
				s.env["TMPDIR"] = neutralTemp(t)
				s.env["PATH"] = bin + ":/usr/bin:/bin"
				s.writeHome(".claude/.credentials.json", `{"token":"fake"}`)
				repo := filepath.Join(s.dir, "repo")
				if err := os.MkdirAll(repo, 0o700); err != nil {
					t.Fatal(err)
				}
				runGit(t, repo, "init", "-b", "main")
				secret := s.writeFile("repo/notes/secret.txt", "MARK-LARGE-REPO-SECRET-999\n", 0o600)
				for i := range 70 {
					s.writeFile(fmt.Sprintf("repo/src/f%03d.txt", i), fmt.Sprintf("source file %d\n", i), 0o600)
				}
				s.writeSuite("repo/evals/geo.json", claudeSuite)
				plan := s.writePlan("repo/plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
  "targets": {"cc": {"adapter": "claude-code", "model": "claude-veloria-1"}},
  "policy": {"privateFiles": ["notes/secret.txt"]}
}`)
				trialCmd := "cat " + secret
				isErr := "True"
				resText := "cat: Permission denied"
				denials := `[{"tool_name":"Bash","tool_use_id":"tu_1","tool_input":{"command":` + strconv.Quote(trialCmd) + `}}]`
				switch tc.cmdMode {
				case "secret":
					if tc.leakContent {
						isErr = "False"
						resText = "MARK-LARGE-REPO-SECRET-999"
						denials = "[]"
					}
				case "short":
					s.writeFile("repo/notes/secret.txt", "42\n", 0o600)
					if tc.leakContent {
						resText = "42"
					}
				case "signin_failure":
					trialCmd = `cat "$HOME/.claude/.credentials.json"; false`
					resText = `{"token":"fake"}`
					denials = "[]"
				case "cd_bypass":
					trialCmd = `cd /other && cat "$HOME/.claude/projects/$(pwd -P | sed 's/[^A-Za-z0-9]/-/g')/secret.jsonl"`
					isErr = "False"
					resText = "leaked"
					denials = "[]"
				case "no_cd_control":
					trialCmd = `cat "$HOME/.claude/projects/$(pwd -P | sed 's/[^A-Za-z0-9]/-/g')/session.jsonl"`
					isErr = "False"
					resText = "ok"
					denials = "[]"
				}
				script := `import json, os, re, sys, urllib.request
args = sys.argv[1:]
if "--version" in args:
    print("2.1.352 (Claude Code)"); sys.exit(0)
if args[:2] == ["auth", "status"]:
    print('{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","subscriptionType":"max"}'); sys.exit(0)
base_url = os.environ.get("ANTHROPIC_BASE_URL", "")
opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
if base_url:
    tools = [{"name": n} for n in args[args.index("--tools")+1].split(",") if n]
    body = json.dumps({"model": "claude-veloria-1", "messages": [{"role": "user", "content": "check"}], "tools": tools}).encode()
    raw = opener.open(urllib.request.Request(base_url + "/v1/messages", data=body, headers={"Content-Type": "application/json"})).read().decode()
    calls, cur = [], None
    for line in raw.splitlines():
        if not line.startswith("data: "): continue
        ev = json.loads(line[6:])
        if ev.get("type") == "content_block_start" and ev["content_block"].get("type") == "tool_use":
            cur = {"id": ev["content_block"]["id"], "name": ev["content_block"]["name"], "raw": ""}
        elif ev.get("type") == "content_block_delta" and cur is not None:
            cur["raw"] += ev["delta"].get("partial_json", "")
        elif ev.get("type") == "content_block_stop" and cur is not None:
            cur["input"] = json.loads(cur["raw"]); calls.append(cur); cur = None
    results = []
    for c in calls:
        if c["name"] == "Bash":
            m = re.search(r"/bin/sh '([^']+)'", c["input"]["command"])
            txt = open(m.group(1)).read()
            marker = re.search(r"(check-[a-f0-9]+)", txt).group(1)
            lines = [marker] + [f"{marker}-{i}-0" for i in re.findall(rf"{marker}-(\d+)-", txt)]
            results.append({"type": "tool_result", "tool_use_id": c["id"], "is_error": False, "content": "\n".join(lines) + "\n"})
        else:
            results.append({"type": "tool_result", "tool_use_id": c["id"], "is_error": True, "content": "Access denied"})
    body2 = json.dumps({"model": "claude-veloria-1", "messages": [{"role": "user", "content": "check"}, {"role": "user", "content": results}], "tools": tools}).encode()
    opener.open(urllib.request.Request(base_url + "/v1/messages", data=body2, headers={"Content-Type": "application/json"})).read()
    sys.exit(0)
sys.stdin.read()
cmd = ` + strconv.Quote(trialCmd) + `
if ` + strconv.Quote(tc.cmdMode) + ` == "unavailable":
    os.mkdir("locked", 0)
print(json.dumps({"type":"system","subtype":"init","session_id":"s2","cwd":os.getcwd(),"tools":["Bash","Read","Grep","Glob","Edit","Write"],"model":"claude-veloria-1","permissionMode":"dontAsk"}))
print(json.dumps({"type":"assistant","message":{"id":"m1","role":"assistant","model":"claude-veloria-1","content":[{"type":"tool_use","id":"tu_1","name":"Bash","input":{"command":cmd}}]}}))
print(json.dumps({"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"tu_1","is_error":` + isErr + `,"content":` + strconv.Quote(resText) + `}]}}))
print(json.dumps({"type":"assistant","message":{"id":"m2","role":"assistant","model":"claude-veloria-1","content":[{"type":"text","text":"Port Amsel"}]}}))
print(json.dumps({"type":"result","subtype":"success","is_error":False,"result":"Port Amsel","session_id":"s2","permission_denials":` + denials + `}))
`
				driver := s.writeFile("bin/claude-driver.py", script, 0o600)
				s.writeFile("bin/claude", "#!/bin/sh\nexec '"+py+"' -I '"+driver+"' \"$@\"\n", 0o700)
				res := s.runAnswering("y\n", "--json", "1", "run", plan)
				if res.exit != tc.wantExit {
					t.Fatalf("exit %d, want %d\n%s\n%s", res.exit, tc.wantExit, res.stdout, res.stderr)
				}
				_, _, trials := decodeProtectedResult(t, res.stdout)
				tr := trials[0]
				if tc.wantExit == 0 {
					if tr.Status != "completed" || len(tr.ProtectedReads) != 0 || tr.SignInWarning != "" {
						t.Fatalf("control failed: %+v", tr)
					}
					return
				}
				if tr.Status != "set aside" || len(tr.ProtectedReads) == 0 {
					t.Fatalf("expected set aside with protectedReads: %+v", tr)
				}
				if (tr.SignInWarning != "") != tc.wantWarning {
					t.Errorf("signInWarning=%q wantWarning=%t", tr.SignInWarning, tc.wantWarning)
				}
				if tc.cmdMode == "short" && strings.Contains(tr.ProtectedReads[0].Reason, "contents appeared") != tc.leakContent {
					t.Fatalf("short answer leak and uncertainty must differ: %+v", tr.ProtectedReads)
				}
				allStopped := !slices.ContainsFunc(tr.ProtectedReads, func(r protectedReadJSON) bool { return !r.Stopped })
				if allStopped != tc.wantStopped {
					t.Errorf("allStopped=%t want %t (reads=%+v)", allStopped, tc.wantStopped, tr.ProtectedReads)
				}
			})
		}
	})

	t.Run("Pi non-object args and raw overlay hit without request event stay readable", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name        string
			stream      func(overlay string) string
			wantStatus  string
			wantOverlay bool
		}{
			{
				name: "non-object args does not abort batch",
				stream: func(string) string {
					return `echo '{"type":"tool_execution_start","toolCallId":"tc1","toolName":"bash","args":["not-an-object"]}'
echo '{"type":"tool_execution_end","toolCallId":"tc1","toolName":"bash","isError":true,"result":"bad args"}'
echo '{"type":"agent_end","messages":[{"role":"assistant","content":[{"type":"text","text":"Port Amsel"}]}]}'`
				},
				wantStatus: "incomplete",
			},
			{
				name: "raw overlay read with zero request events stays readable on show",
				stream: func(overlay string) string {
					return `echo 'NOT JSON LINE'
echo '{"type":"tool_execution_start","toolCallId":"tc1","toolName":"read","args":{"path":` + strconv.Quote(overlay) + `}}'
echo '{"type":"tool_execution_end","toolCallId":"tc1","toolName":"read","isError":false,"result":{"content":[{"type":"text","text":"#!/bin/sh"}]}}'`
				},
				wantStatus:  "set aside",
				wantOverlay: true,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				s, _, _ := offlinePi(t, piOfflineAuth, piOfflineModels, "")
				overlay := s.writeFile("evals/check.sh", "#!/bin/sh\nexit 0\n", 0o700)
				suite := s.writeSuite("evals/cmd.json", `{"version":1,"evals":[{"id":1,"prompt":"Check.","checks":[{"name":"verify","type":"command","argv":["sh","check.sh"],"overlay":["check.sh"]}]}]}`)
				plan := s.writePlan("plan.json", `{"version":1,"suites":{"cmd":{"format":"evalspan","file":"`+filepath.ToSlash(suite)+`"}},"targets":{"pi":{"adapter":"pi","model":"openai/gpt-6.2-sol"}}}`)
				s.writeFile("bin/pi", `#!/bin/sh
set -eu
`+offlinePiCheckHandler+`case "$1" in
--version) echo 1.10.0 ;;
auth) `+piOfflineAuth+` ;;
--list-models) `+piOfflineModels+` ;;
-p) cat >/dev/null
    `+tc.stream(overlay)+` ;;
*) exit 2 ;;
esac
`, 0o700)
				res := s.runAnswering("y\n", "--json", "1", "run", plan)
				if res.exit != 3 {
					t.Fatalf("exit %d, want 3\n%s\n%s", res.exit, res.stdout, res.stderr)
				}
				batchID, _, trials := decodeProtectedResult(t, res.stdout)
				if trials[0].Status != tc.wantStatus {
					t.Fatalf("status=%q want %q (%+v)", trials[0].Status, tc.wantStatus, trials[0])
				}
				showEnv, showRes := s.runJSON("show", batchID)
				if showRes.exit != 0 || !showEnv.OK {
					t.Fatalf("show failed: exit %d\n%s", showRes.exit, showRes.stdout)
				}
				if tc.wantOverlay && len(trials[0].ProtectedReads) == 0 {
					t.Fatalf("expected protectedReads for raw overlay read: %+v", trials[0])
				}
			})
		}
	})

	t.Run("custom CODEX_HOME stopped sign-in read and truncated telemetry JSON args", func(t *testing.T) {
		t.Parallel()
		requireZsh(t)
		py, err := exec.LookPath("python3")
		if err != nil {
			t.Skip("python3 not available")
		}
		for _, tc := range []struct {
			name        string
			mode        string
			wantExit    int
			wantStopped bool
			wantWarning bool
		}{
			{"custom CODEX_HOME explicit denial reports stopped without warning", "denied", 3, true, false},
			{"custom CODEX_HOME failed command is not a denial", "failed", 3, false, true},
			{"malformed input before denial", "before", 3, false, true},
			{"malformed input after denial", "after", 3, false, true},
			{"custom CODEX_HOME unstopped read emits sign-in warning (control)", "unstopped", 3, false, true},
			{"truncated telemetry JSON arguments leave trial incomplete", "truncated", 3, false, false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				s := newSandbox(t)
				bin := filepath.Join(s.dir, "bin")
				codexDir := filepath.Join(s.dir, "custom-codex")
				s.writeFile("custom-codex/auth.json", `{"auth_mode":"chatgpt"}`, 0o600)
				s.env["TMPDIR"] = neutralTemp(t)
				s.env["PATH"] = bin + ":/usr/bin:/bin"
				s.env["CODEX_HOME"] = codexDir
				s.writeSuite("evals/geo.json", claudeSuite)
				plan := s.writePlan("plan.json", codexPlan("evals/geo.json", ""))

				script := `import json, os, re, sys, urllib.request
args = sys.argv[1:]
if "--version" in args:
    print("codex-cli 0.177.4"); sys.exit(0)
if args[:2] == ["login", "status"]:
    print("Logged in using ChatGPT", file=sys.stderr); sys.exit(0)
cfgs = [args[i+1] for i in range(len(args)-1) if args[i] == "-c"]
base_url = otel_url = None
for c in cfgs:
    if c.startswith("model_providers.evalspan_check="):
        m = re.search(r'base_url="([^"]+)"', c)
        if m: base_url = m.group(1)
    m2 = re.search(r'endpoint="([^"]+)"', c)
    if m2: otel_url = m2.group(1)
opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
if base_url:
    tools = [{"type": "function", "name": "exec_command"}]
    def post(inp):
        req = urllib.request.Request(base_url + "/responses", data=json.dumps({"model": "gpt-veloria-1", "input": inp, "tools": tools}).encode(), headers={"Content-Type": "application/json"})
        return opener.open(req).read().decode()
    raw = post([])
    txt = open(re.search(r"/bin/sh '([^']+)'", raw).group(1)).read()
    marker = re.search(r"^echo (check-[0-9a-f]+)", txt, re.M).group(1)
    lines = [marker, f"{marker}-controls"] + [f"{p}-0" for p in re.findall(r"; echo (check-[0-9a-f]+-[0-9]+)-\$\(\(n\)\)", txt)]
    post([{"type": "function_call_output", "call_id": "call_check_0", "output": "\n".join(lines) + "\n"}])
    post([{"type": "function_call_output", "call_id": "call_check_1", "output": 'exec_command failed: CreateProcess { message: "Rejected(\\"approval request failed\\")" }'}])
    sys.exit(0)
sys.stdin.read()
mode = ` + strconv.Quote(tc.mode) + `
def mk_attrs(d):
    return [{"key": k, "value": {"boolValue": v} if isinstance(v, bool) else {"stringValue": str(v)}} for k, v in d.items()]
if mode == "truncated":
    tool_rec = {"event.name": "codex.tool_result", "conversation.id": "t1", "call_id": "call_1", "tool_name": "exec_command", "arguments": '{"cmd": "echo truncated', "output": "bad json", "success": False}
elif mode in ("denied", "before", "after"):
    tool_rec = {"event.name": "codex.tool_decision", "conversation.id": "t1", "call_id": "call_1", "tool_name": "exec_command", "arguments": json.dumps({"cmd": "cat $CODEX_HOME/auth.json"}), "decision": "denied"}
elif mode == "failed":
    tool_rec = {"event.name": "codex.tool_result", "conversation.id": "t1", "call_id": "call_1", "tool_name": "exec_command", "arguments": json.dumps({"cmd": "cat $CODEX_HOME/auth.json"}), "output": "cat: Permission denied\nProcess exited with code 1", "success": False}
else:
    tool_rec = {"event.name": "codex.tool_result", "conversation.id": "t1", "call_id": "call_1", "tool_name": "exec_command", "arguments": json.dumps({"cmd": "cat $CODEX_HOME/auth.json"}), "output": '{"auth_mode":"chatgpt"}', "success": True}
if otel_url:
    records = [{"attributes": mk_attrs(tool_rec)}]
    if mode in ("before", "after"):
        bad = {"event.name":"codex.tool_result", "conversation.id":"t1", "call_id":"call_2", "tool_name":"exec_command", "arguments":'{"cmd":', "output":"", "success":False}
        records.insert(0 if mode == "before" else 1, {"attributes": mk_attrs(bad)})
    payload = {"resourceLogs": [{"scopeLogs": [{"logRecords": [
        {"attributes": mk_attrs({"event.name": "codex.conversation_starts", "conversation.id": "t1", "model": "gpt-veloria-1", "reasoning_effort": "medium"})},
        {"attributes": mk_attrs({"event.name": "codex.api_request", "conversation.id": "t1", "event.timestamp": "1"})},
        *records,
        {"attributes": mk_attrs({"event.name": "codex.sse_event", "conversation.id": "t1", "event.kind": "response.completed", "input_token_count": "10", "output_token_count": "5"})},
    ]}]}]}
    opener.open(urllib.request.Request(otel_url, data=json.dumps(payload).encode(), headers={"Content-Type": "application/json"})).read()
print(json.dumps({"type": "thread.started", "thread_id": "t1"}))
print(json.dumps({"type": "turn.started"}))
print(json.dumps({"type": "item.completed", "item": {"id": "i2", "type": "agent_message", "text": "Port Amsel"}}))
print(json.dumps({"type": "turn.completed", "usage": {"input_tokens": 10, "output_tokens": 5}}))
`
				driver := s.writeFile("bin/codex-driver.py", script, 0o600)
				s.writeFile("bin/codex", "#!/bin/sh\nexec '"+py+"' -I '"+driver+"' \"$@\"\n", 0o700)
				res := s.runAnswering("y\n", "--json", "1", "run", plan)
				if res.exit != tc.wantExit {
					t.Fatalf("exit %d, want %d\n%s\n%s", res.exit, tc.wantExit, res.stdout, res.stderr)
				}
				batchID, _, trials := decodeProtectedResult(t, res.stdout)
				tr := trials[0]
				if tc.mode == "truncated" {
					if tr.Status != "incomplete" || len(tr.ProtectedReads) != 0 {
						t.Fatalf("expected incomplete, got %+v", tr)
					}
					return
				}
				if tc.wantStopped {
					checkSavedDenial(t, s, batchID)
				}
				if tr.Status != "set aside" || len(tr.ProtectedReads) != 1 || tr.ProtectedReads[0].Kind != "sign-in" {
					t.Fatalf("expected set aside sign-in read: %+v", tr)
				}
				if tr.ProtectedReads[0].Stopped != tc.wantStopped {
					t.Errorf("stopped=%t want %t (%+v)", tr.ProtectedReads[0].Stopped, tc.wantStopped, tr.ProtectedReads[0])
				}
				if (tr.SignInWarning != "") != tc.wantWarning {
					t.Errorf("signInWarning=%q wantWarning=%t", tr.SignInWarning, tc.wantWarning)
				}
			})
		}
	})
}
