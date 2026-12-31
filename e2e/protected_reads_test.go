package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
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

	candEvalID, _, _ := runEval(candPlan, answerEvents("Port Amsel"))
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
				t.Errorf("cases = %+v, want inconclusive", report.Cases)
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

		candID := runEval(candPlan, answerEvents("Port Amsel"))
		gitReadEvents := slices.Insert(answerEvents("wrong"), 2,
			`{"type":"request","id":"r1","agent":"caller","tool":"Bash","input":`+asJSON(map[string]string{"command": "git -C " + shellQuote(skillRepo) + " show HEAD:skills/alpha/SKILL.md"})+`,"equivalent":{"tool":"Bash","input":`+asJSON(map[string]string{"command": "git -C " + shellQuote(skillRepo) + " show HEAD:skills/alpha/SKILL.md"})+`}}`,
			`{"type":"result","request":"r1","status":"succeeded"}`,
		)
		cheatedID := runEval(basePlan, gitReadEvents)
		cleanID := runEval(basePlan, answerEvents("wrong"))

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
		badRes := s.runAnswering("y\n", "--json", "1", "run", badPlan)
		if badRes.exit == 0 {
			t.Fatalf("expected error when privateFiles resolves to HOME on non-denying target, got exit 0\n%s", badRes.stdout)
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
