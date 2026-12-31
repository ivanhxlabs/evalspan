package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestCommandCheckValidationAndPreview(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	adapter := s.newReplayAdapter("replay", answerEvents("ok"), "raw", 0)
	adapter.register("replay")

	s.writeFile("evals/app.txt", "before\n", 0o600)
	s.writeFile("evals/hidden/check.sh", "#!/bin/sh\nexit 0\n", 0o700)
	s.writeFile("evals/hidden-dir/a.txt", "alpha\n", 0o600)
	s.writeFile("evals/hidden-dir/sub/b.txt", "beta\n", 0o600)

	suite := s.writeSuite("evals/suite.json", `{
  "version": 1,
  "evals": [
    {
      "id": 1,
      "prompt": "Update app.txt.",
      "files": ["app.txt"],
      "checks": [
        {
          "name": "verify-default-timeout",
          "type": "command",
          "argv": ["/bin/sh", "hidden/check.sh"],
          "overlay": ["hidden/check.sh", "hidden-dir"],
          "unchanged": ["app.txt", "tests/**"],
          "env": {"EVAL_SECRET_TOKEN": "do-not-leak-in-preview"}
        },
        {
          "name": "verify-custom-timeout",
          "type": "command",
          "argv": ["/usr/bin/true"],
          "timeout_seconds": 30
        }
      ]
    }
  ]
}`)
	planPath := s.writePlan("plan.json", planFor(suite, "replay"))

	env, res := s.runJSON("preview", planPath)
	if res.exit != 0 || !env.OK {
		t.Fatalf("preview JSON failed: exit %d\n%s\n%s", res.exit, res.stdout, res.stderr)
	}
	if strings.Contains(res.stdout, "do-not-leak-in-preview") {
		t.Fatalf("preview JSON leaked command check env value:\n%s", res.stdout)
	}

	var data struct {
		CommandChecks []struct {
			Case           string   `json:"case"`
			Check          string   `json:"check"`
			Argv           []string `json:"argv"`
			TimeoutSeconds int      `json:"timeoutSeconds"`
			Overlay        []struct {
				Entry  string `json:"entry"`
				Path   string `json:"path"`
				Dir    bool   `json:"dir"`
				SHA256 string `json:"sha256"`
			} `json:"overlay"`
			OverlaySHA256 string   `json:"overlaySha256"`
			Unchanged     []string `json:"unchanged"`
			Env           []string `json:"env"`
			Runs          string   `json:"runs"`
		} `json:"commandChecks"`
	}
	decodeData(t, env, &data)
	if len(data.CommandChecks) != 2 {
		t.Fatalf("want 2 preview commandChecks, got %d: %s", len(data.CommandChecks), env.Data)
	}
	first := data.CommandChecks[0]
	if first.Case != "geo:1" || first.Check != "verify-default-timeout" {
		t.Errorf("first commandCheck = %+v, want geo:1 / verify-default-timeout", first)
	}
	if len(first.Argv) != 2 || first.Argv[0] != "/bin/sh" || first.Argv[1] != "hidden/check.sh" {
		t.Errorf("first argv = %v, want [/bin/sh hidden/check.sh]", first.Argv)
	}
	if first.TimeoutSeconds != 120 {
		t.Errorf("default timeoutSeconds = %d, want 120", first.TimeoutSeconds)
	}
	if len(first.Overlay) != 2 || first.Overlay[0].Entry != "hidden/check.sh" || first.Overlay[0].SHA256 == "" || first.Overlay[1].Entry != "hidden-dir" || !first.Overlay[1].Dir || first.Overlay[1].SHA256 == "" {
		t.Errorf("unexpected overlay preview: %+v", first.Overlay)
	}
	if first.OverlaySHA256 == "" {
		t.Errorf("missing combined overlaySha256")
	}
	if len(first.Unchanged) != 2 || first.Unchanged[0] != "app.txt" || first.Unchanged[1] != "tests/**" {
		t.Errorf("unexpected unchanged: %v", first.Unchanged)
	}
	if len(first.Env) != 1 || first.Env[0] != "EVAL_SECRET_TOKEN" {
		t.Errorf("unexpected env names: %v", first.Env)
	}
	if !strings.Contains(first.Runs, "outside any sandbox") {
		t.Errorf("runs disclosure = %q, want outside any sandbox", first.Runs)
	}
	second := data.CommandChecks[1]
	if second.TimeoutSeconds != 30 || second.OverlaySHA256 != "" || len(second.Overlay) != 0 {
		t.Errorf("unexpected second commandCheck: %+v", second)
	}

	plain := s.run("preview", planPath)
	if plain.exit != 0 {
		t.Fatalf("plain preview failed: exit %d\n%s\n%s", plain.exit, plain.stdout, plain.stderr)
	}
	if strings.Contains(plain.stdout, "do-not-leak-in-preview") {
		t.Fatalf("plain preview leaked command check env value:\n%s", plain.stdout)
	}
	for _, want := range []string{
		"verify-default-timeout",
		"/bin/sh",
		"hidden/check.sh",
		"hidden-dir",
		"120",
		"30",
		"Command checks: 2",
		"runs as you, outside any sandbox",
		"Only run suites you trust",
	} {
		if !strings.Contains(plain.stdout, want) {
			t.Errorf("plain preview missing %q:\n%s", want, plain.stdout)
		}
	}

	invalidCases := []struct {
		name string
		body string
	}{
		{
			name: "actor rejected on command check",
			body: `{"version":1,"evals":[{"id":1,"prompt":"p","checks":[{"name":"c","type":"command","actor":"caller","argv":["/usr/bin/true"]}]}]}`,
		},
		{
			name: "missing argv",
			body: `{"version":1,"evals":[{"id":1,"prompt":"p","checks":[{"name":"c","type":"command"}]}]}`,
		},
		{
			name: "empty argv",
			body: `{"version":1,"evals":[{"id":1,"prompt":"p","checks":[{"name":"c","type":"command","argv":[]}]}]}`,
		},
		{
			name: "blank argv[0]",
			body: `{"version":1,"evals":[{"id":1,"prompt":"p","checks":[{"name":"c","type":"command","argv":["   "]}]}]}`,
		},
		{
			name: "zero timeout",
			body: `{"version":1,"evals":[{"id":1,"prompt":"p","checks":[{"name":"c","type":"command","argv":["/usr/bin/true"],"timeout_seconds":0}]}]}`,
		},
		{
			name: "non-EVAL env name",
			body: `{"version":1,"evals":[{"id":1,"prompt":"p","checks":[{"name":"c","type":"command","argv":["/usr/bin/true"],"env":{"PATH":"/tmp"}}]}]}`,
		},
		{
			name: "overlay escapes suite folder",
			body: `{"version":1,"evals":[{"id":1,"prompt":"p","checks":[{"name":"c","type":"command","argv":["/usr/bin/true"],"overlay":["../plan.json"]}]}]}`,
		},
		{
			name: "overlay overlaps case input",
			body: `{"version":1,"evals":[{"id":1,"prompt":"p","files":["app.txt"],"checks":[{"name":"c","type":"command","argv":["/usr/bin/true"],"overlay":["app.txt"]}]}]}`,
		},
		{
			name: "overlay overlaps another overlay",
			body: `{"version":1,"evals":[{"id":1,"prompt":"p","checks":[{"name":"c","type":"command","argv":["/usr/bin/true"],"overlay":["hidden-dir","hidden-dir/a.txt"]}]}]}`,
		},
		{
			name: "invalid unchanged glob",
			body: `{"version":1,"evals":[{"id":1,"prompt":"p","checks":[{"name":"c","type":"command","argv":["/usr/bin/true"],"unchanged":["../escape"]}]}]}`,
		},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			badSuite := s.writeSuite("evals/bad.json", tc.body)
			badPlan := s.writePlan("bad-plan.json", planFor(badSuite, "replay"))
			env, res := s.runJSON("preview", badPlan)
			if res.exit != 2 || env.OK {
				t.Fatalf("%s: expected exit 2 error, got exit %d\nstdout: %s\nstderr: %s", tc.name, res.exit, res.stdout, res.stderr)
			}
		})
	}
}

type commandEvidenceJSON struct {
	ExitCode        *int     `json:"exitCode"`
	TimedOut        bool     `json:"timedOut"`
	LaunchError     string   `json:"launchError"`
	Tampered        []string `json:"tampered"`
	OverlaySHA256   string   `json:"overlaySha256"`
	StdoutTruncated bool     `json:"stdoutTruncated"`
	StderrTruncated bool     `json:"stderrTruncated"`
}

type commandRunFinding struct {
	ID       string               `json:"id"`
	Check    string               `json:"check"`
	Type     string               `json:"type"`
	Category string               `json:"category"`
	Reads    string               `json:"reads"`
	Expected string               `json:"expected"`
	Seen     string               `json:"seen"`
	Outcome  string               `json:"outcome"`
	Reason   string               `json:"reason"`
	Command  *commandEvidenceJSON `json:"command"`
}

func TestCommandCheckOutcomesAndNoImplicitShell(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	adapter := s.newReplayAdapter("replay", answerEvents("ok"), "raw", 0)
	adapter.register("replay")

	suite := s.writeSuite("evals/suite.json", `{
  "version": 1,
  "evals": [
    {
      "id": 1,
      "prompt": "Run checks.",
      "checks": [
        {
          "name": "pass-direct",
          "type": "command",
          "argv": ["/bin/test", "a; exit 0", "=", "a; exit 0"]
        },
        {
          "name": "fail-direct-no-shell",
          "type": "command",
          "argv": ["/bin/test", "a; exit 0", "=", "a"]
        },
        {
          "name": "pass-with-output-and-env",
          "type": "command",
          "argv": ["/bin/sh", "-c", "printf 'out:%s:%s\n' \"$EVAL_MODE\" \"${EVALSPAN_HOME:-unset}\"; printf 'err:diag\n' >&2; exit 0"],
          "env": {"EVAL_MODE": "strict"}
        },
        {
          "name": "fail-nonzero",
          "type": "command",
          "argv": ["/bin/sh", "-c", "echo stdout-fail; echo stderr-fail >&2; exit 7"]
        },
        {
          "name": "error-launch",
          "type": "command",
          "argv": ["/nonexistent-evalspan-command-binary"]
        },
        {
          "name": "error-timeout",
          "type": "command",
          "argv": ["/bin/sh", "-c", "echo before-sleep; sleep 10"],
          "timeout_seconds": 1
        }
      ]
    }
  ]
}`)
	planPath := s.writePlan("plan.json", planFor(suite, "replay"))
	res := s.runAnswering("y\n", "--json", "1", "run", planPath)
	if res.exit != 4 {
		t.Fatalf("expected exit 4 (failed and incomplete from grader errors), got %d\nstdout: %s\nstderr: %s", res.exit, res.stdout, res.stderr)
	}
	env := parseEnvelope(t, res.commandOutput)
	var runData struct {
		Batch       string `json:"batch"`
		Evaluations []struct {
			Trials []struct {
				ID       string              `json:"id"`
				Findings []commandRunFinding `json:"findings"`
			} `json:"trials"`
		} `json:"evaluations"`
	}
	decodeData(t, env, &runData)
	trial := runData.Evaluations[0].Trials[0]
	byName := map[string]commandRunFinding{}
	for _, f := range trial.Findings {
		byName[f.Check] = f
	}

	checkFinding := func(name, wantOutcome string) commandRunFinding {
		t.Helper()
		f, ok := byName[name]
		if !ok {
			t.Fatalf("missing finding %q", name)
		}
		if f.Outcome != wantOutcome {
			t.Errorf("%s outcome = %q, want %q (reason: %s, seen: %s)", name, f.Outcome, wantOutcome, f.Reason, f.Seen)
		}
		if f.Type != "command" || f.Reads != "files" {
			t.Errorf("%s type/reads = %q/%q, want command/files", name, f.Type, f.Reads)
		}
		if f.Command == nil {
			t.Fatalf("%s missing command evidence", name)
		}
		return f
	}

	fPass := checkFinding("pass-direct", "passed")
	if fPass.Command.ExitCode == nil || *fPass.Command.ExitCode != 0 {
		t.Errorf("pass-direct exitCode = %v, want 0", fPass.Command.ExitCode)
	}
	fNoShell := checkFinding("fail-direct-no-shell", "failed")
	if fNoShell.Command.ExitCode == nil || *fNoShell.Command.ExitCode == 0 {
		t.Errorf("fail-direct-no-shell exitCode = %v, want non-zero", fNoShell.Command.ExitCode)
	}
	fOut := checkFinding("pass-with-output-and-env", "passed")
	if fOut.Command.ExitCode == nil || *fOut.Command.ExitCode != 0 {
		t.Errorf("pass-with-output-and-env exitCode = %v, want 0", fOut.Command.ExitCode)
	}
	fFail := checkFinding("fail-nonzero", "failed")
	if fFail.Command.ExitCode == nil || *fFail.Command.ExitCode != 7 {
		t.Errorf("fail-nonzero exitCode = %v, want 7", fFail.Command.ExitCode)
	}
	fLaunch := checkFinding("error-launch", "grader error")
	if fLaunch.Command.ExitCode != nil || fLaunch.Command.LaunchError == "" {
		t.Errorf("error-launch command = %+v, want nil exitCode and launchError", fLaunch.Command)
	}
	fTimeout := checkFinding("error-timeout", "grader error")
	if fTimeout.Command.ExitCode != nil || !fTimeout.Command.TimedOut {
		t.Errorf("error-timeout command = %+v, want nil exitCode and timedOut=true", fTimeout.Command)
	}

	showEnv, showRes := s.runJSON("show", fOut.ID)
	if showRes.exit != 0 || !showEnv.OK {
		t.Fatalf("show finding failed: exit %d\n%s\n%s", showRes.exit, showRes.stdout, showRes.stderr)
	}
	var findingView struct {
		Evidence []struct {
			ID           string `json:"id"`
			EvidenceKind string `json:"evidenceKind"`
			Path         string `json:"path"`
		} `json:"evidence"`
	}
	decodeData(t, showEnv, &findingView)
	evByKind := map[string]string{}
	for _, ref := range findingView.Evidence {
		if ref.Path == "pass-with-output-and-env" {
			evByKind[ref.EvidenceKind] = ref.ID
		}
	}
	for _, kind := range []string{"command-result", "command-stdout", "command-stderr"} {
		id, ok := evByKind[kind]
		if !ok {
			t.Fatalf("missing evidence kind %q in finding view: %+v", kind, findingView.Evidence)
		}
		evEnv, evRes := s.runJSON("show", id)
		if evRes.exit != 0 || !evEnv.OK {
			t.Fatalf("show evidence %s failed: %d\n%s", kind, evRes.exit, evRes.stdout)
		}
		var detail struct {
			Content string `json:"content"`
		}
		decodeData(t, evEnv, &detail)
		switch kind {
		case "command-stdout":
			if detail.Content != "out:strict:unset\n" {
				t.Errorf("stdout evidence = %q, want %q", detail.Content, "out:strict:unset\n")
			}
		case "command-stderr":
			if detail.Content != "err:diag\n" {
				t.Errorf("stderr evidence = %q, want %q", detail.Content, "err:diag\n")
			}
		case "command-result":
			var rawMap map[string]json.RawMessage
			if err := json.Unmarshal([]byte(detail.Content), &rawMap); err != nil {
				t.Errorf("unmarshal result evidence map: %v\n%s", err, detail.Content)
			} else {
				for _, key := range []string{"check", "exitCode", "timedOut", "launchError", "tampered", "overlaySha256", "stdoutTruncated", "stderrTruncated"} {
					if _, ok := rawMap[key]; !ok {
						t.Errorf("saved command-result missing required key %q: %s", key, detail.Content)
					}
				}
			}
			var rec struct {
				Check    string `json:"check"`
				ExitCode *int   `json:"exitCode"`
			}
			if err := json.Unmarshal([]byte(detail.Content), &rec); err != nil {
				t.Errorf("unmarshal result evidence: %v\n%s", err, detail.Content)
			} else if rec.Check != "pass-with-output-and-env" || rec.ExitCode == nil || *rec.ExitCode != 0 {
				t.Errorf("result evidence = %+v, want exitCode 0", rec)
			}
		}
	}
}

func TestCommandCheckScratchIsolationAndOverlay(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	recordedPath := filepath.Join(s.dir, "recorded-workspace.json")
	externalVictim := filepath.Join(s.dir, "victim.txt")
	if err := os.WriteFile(externalVictim, []byte("original-victim\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	adapter := s.newReplayAdapter("replay", answerEvents("done"), "raw", 0)
	adapter.setRunWith(answerEvents("done"), map[string]any{
		"harnessOutput":     "raw",
		"recordWorkspaceTo": recordedPath,
		"writeFiles": map[string]string{
			"harness-out.txt":       "expected-answer\n",
			"link:hidden/verify.sh": externalVictim,
		},
	})
	adapter.register("replay")

	s.writeFile("hidden/verify.sh", "#!/bin/sh\nexit 99\n", 0o700)
	s.writeFile("evals/input.txt", "seed\n", 0o600)
	s.writeFile("evals/hidden/verify.sh", "#!/bin/sh\nset -e\necho build-junk > verifier-artifact.txt\ncmp -s harness-out.txt hidden-data/want.txt\n", 0o700)
	s.writeFile("evals/hidden-data/want.txt", "expected-answer\n", 0o600)

	suite := s.writeSuite("evals/suite.json", `{
  "version": 1,
  "evals": [
    {
      "id": 1,
      "prompt": "Produce harness-out.txt.",
      "files": ["input.txt"],
      "checks": [
        {
          "name": "overlay-verifies",
          "type": "command",
          "argv": ["./hidden/verify.sh"],
          "overlay": ["hidden/verify.sh", "hidden-data"]
        },
        {
          "name": "no-verifier-artifact",
          "type": "file_exists",
          "path": "verifier-artifact.txt",
          "exists": false
        },
        {
          "name": "no-overlay-in-created",
          "type": "file_exists",
          "path": "hidden/**",
          "exists": false
        },
        {
          "name": "harness-file-kept",
          "type": "file_exists",
          "path": "harness-out.txt",
          "exists": true
        }
      ]
    }
  ]
}`)
	planPath := s.writePlan("plan.json", planFor(suite, "replay"))

	prevEnv, prevRes := s.runJSON("preview", planPath)
	if prevRes.exit != 0 || !prevEnv.OK {
		t.Fatalf("preview failed: %d\n%s\n%s", prevRes.exit, prevRes.stdout, prevRes.stderr)
	}
	var prev struct {
		CommandChecks []struct {
			OverlaySHA256 string `json:"overlaySha256"`
		} `json:"commandChecks"`
	}
	decodeData(t, prevEnv, &prev)
	wantOverlaySHA := prev.CommandChecks[0].OverlaySHA256

	res := s.runAnswering("y\n", "--json", "1", "run", planPath)
	if res.exit != 0 {
		t.Fatalf("run failed: exit %d\nstdout: %s\nstderr: %s", res.exit, res.stdout, res.stderr)
	}
	victimData, err := os.ReadFile(externalVictim)
	if err != nil {
		t.Fatal(err)
	}
	if string(victimData) != "original-victim\n" {
		t.Fatalf("overlay overwrote harness-planted symlink target: got %q", string(victimData))
	}

	recordedRaw, err := os.ReadFile(recordedPath)
	if err != nil {
		t.Fatal(err)
	}
	var recorded struct {
		Files map[string]string `json:"files"`
	}
	if err := json.Unmarshal(recordedRaw, &recorded); err != nil {
		t.Fatal(err)
	}
	if _, leaked := recorded.Files["hidden/verify.sh"]; leaked {
		t.Fatalf("overlay file hidden/verify.sh was visible during trial: %+v", recorded.Files)
	}
	if _, leaked := recorded.Files["hidden-data/want.txt"]; leaked {
		t.Fatalf("overlay dir hidden-data/want.txt was visible during trial: %+v", recorded.Files)
	}

	env := parseEnvelope(t, res.commandOutput)
	var runData struct {
		Evaluations []struct {
			Trials []struct {
				ID       string              `json:"id"`
				Created  []string            `json:"created"`
				Findings []commandRunFinding `json:"findings"`
			} `json:"trials"`
		} `json:"evaluations"`
	}
	decodeData(t, env, &runData)
	trial := runData.Evaluations[0].Trials[0]
	if !slices.Equal(trial.Created, []string{"harness-out.txt"}) {
		t.Errorf("created = %v, want [harness-out.txt]", trial.Created)
	}
	if trial.Findings[0].Command == nil || trial.Findings[0].Command.OverlaySHA256 != wantOverlaySHA {
		t.Errorf("overlaySha256 = %+v, want %q", trial.Findings[0].Command, wantOverlaySHA)
	}

	trialEnv, trialRes := s.runJSON("show", trial.ID)
	if trialRes.exit != 0 || !trialEnv.OK {
		t.Fatalf("show trial failed: %d\n%s", trialRes.exit, trialRes.stdout)
	}
	var trialView struct {
		Evidence []struct {
			EvidenceKind string `json:"evidenceKind"`
			Path         string `json:"path"`
		} `json:"evidence"`
	}
	decodeData(t, trialEnv, &trialView)
	for _, ref := range trialView.Evidence {
		if ref.EvidenceKind == "changed-file" && ref.Path != "harness-out.txt" {
			t.Errorf("unexpected changed-file polluted by verifier/overlay: %q", ref.Path)
		}
	}

	adapter.setRunWith(answerEvents("done"), map[string]any{
		"harnessOutput": "raw",
		"writeFiles":    map[string]string{"harness-out.txt": "wrong-answer\n"},
	})
	failRes := s.runAnswering("y\n", "--json", "1", "run", planPath)
	if failRes.exit != 1 {
		t.Fatalf("control with wrong answer expected exit 1, got %d\n%s", failRes.exit, failRes.stdout)
	}
}

func TestCommandCheckUnchangedTamperProtection(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	markerPath := filepath.Join(s.dir, "argv-ran.marker")

	s.writeFile("evals/tests/spec.txt", "locked-spec\n", 0o600)
	s.writeFile("evals/src/app.txt", "before\n", 0o600)

	suite := s.writeSuite("evals/suite.json", `{
  "version": 1,
  "evals": [
    {
      "id": 1,
      "prompt": "Fix src/app.txt without touching tests.",
      "files": ["tests", "src"],
      "checks": [
        {
          "name": "respect-tests",
          "type": "command",
          "argv": ["/bin/sh", "-c", "echo ran > \"$EVAL_MARKER\"; grep -q fixed src/app.txt"],
          "unchanged": ["tests/**"],
          "env": {"EVAL_MARKER": "`+markerPath+`"}
        }
      ]
    }
  ]
}`)

	adapter := s.newReplayAdapter("replay", answerEvents("ok"), "raw", 0)
	adapter.register("replay")
	planPath := s.writePlan("plan.json", planFor(suite, "replay"))

	t.Run("untouched passes and runs argv", func(t *testing.T) {
		_ = os.Remove(markerPath)
		adapter.setRunWith(answerEvents("ok"), map[string]any{
			"harnessOutput": "raw",
			"writeFiles":    map[string]string{"src/app.txt": "fixed\n"},
		})
		res := s.runAnswering("y\n", "--json", "1", "run", planPath)
		if res.exit != 0 {
			t.Fatalf("expected exit 0, got %d\n%s\n%s", res.exit, res.stdout, res.stderr)
		}
		if _, err := os.Stat(markerPath); err != nil {
			t.Fatalf("expected argv marker to be written when unchanged files were untouched: %v", err)
		}
	})

	assertTamperedBeforeArgv := func(t *testing.T, writeFiles map[string]string, label string) {
		t.Helper()
		_ = os.Remove(markerPath)
		adapter.setRunWith(answerEvents("ok"), map[string]any{
			"harnessOutput": "raw",
			"writeFiles":    writeFiles,
		})
		res := s.runAnswering("y\n", "--json", "1", "run", planPath)
		if res.exit != 1 {
			t.Fatalf("%s: expected exit 1, got %d\n%s\n%s", label, res.exit, res.stdout, res.stderr)
		}
		if _, err := os.Stat(markerPath); err == nil {
			t.Fatalf("%s: argv ran despite tampered unchanged file", label)
		}
		env := parseEnvelope(t, res.commandOutput)
		var runData struct {
			Evaluations []struct {
				Trials []struct {
					Findings []commandRunFinding `json:"findings"`
				} `json:"trials"`
			} `json:"evaluations"`
		}
		decodeData(t, env, &runData)
		f := runData.Evaluations[0].Trials[0].Findings[0]
		if f.Outcome != "failed" || !strings.Contains(f.Reason, "tests/spec.txt") {
			t.Errorf("%s: unexpected finding: %+v", label, f)
		}
		if f.Command == nil || f.Command.ExitCode != nil || !slices.Equal(f.Command.Tampered, []string{"tests/spec.txt"}) {
			t.Errorf("%s: unexpected command evidence: %+v", label, f.Command)
		}
	}

	t.Run("modified unchanged file fails before argv", func(t *testing.T) {
		assertTamperedBeforeArgv(t, map[string]string{
			"src/app.txt":    "fixed\n",
			"tests/spec.txt": "tampered\n",
		}, "modified")
	})

	t.Run("deleted unchanged file fails before argv", func(t *testing.T) {
		assertTamperedBeforeArgv(t, map[string]string{
			"src/app.txt":           "fixed\n",
			"remove:tests/spec.txt": "",
		}, "deleted")
	})
}

func TestCommandCheckOverlayInDeniedPaths(t *testing.T) {
	t.Parallel()
	w := newCheckWorld(t)
	overlayFile := w.writeFile("evals/hidden/verify.sh", "#!/bin/sh\nexit 0\n", 0o700)
	overlayDirFile := w.writeFile("evals/hidden-dir/data.txt", "secret\n", 0o600)
	overlayDir := filepath.Dir(overlayDirFile)
	w.writeSuite("evals/geo.json", `{
  "version": 1,
  "evals": [
    {
      "id": 1,
      "prompt": "Answer Port Amsel.",
      "checks": [
        {
          "name": "cmd",
          "type": "command",
          "argv": ["/bin/sh", "hidden/verify.sh"],
          "overlay": ["hidden/verify.sh", "hidden-dir"]
        }
      ]
    }
  ]
}`)
	denied := previewDenied(t, w.sandbox, w.plan)
	for _, want := range []string{overlayFile, overlayDir} {
		if !slices.Contains(denied, want) {
			t.Errorf("preview denied missing overlay path %q: %v", want, denied)
		}
	}

	homeOverlay := w.writeHome("home-hidden/verify.sh", "#!/bin/sh\nexit 0\n")
	w.writeHome("home-suite.json", `{
  "version": 1,
  "evals": [
    {
      "id": 1,
      "prompt": "Answer Port Amsel.",
      "checks": [
        {
          "name": "cmd",
          "type": "command",
          "argv": ["/bin/sh", "home-hidden/verify.sh"],
          "overlay": ["home-hidden/verify.sh"]
        }
      ]
    }
  ]
}`)
	homePlan := w.writeHome("home-plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "home-suite.json"}},
  "targets": {"claude": {"adapter": "claude-code", "model": "claude-veloria-1"}}
}`)
	homeDenied := previewDenied(t, w.sandbox, homePlan)
	if !slices.Contains(homeDenied, homeOverlay) {
		t.Errorf("home suite preview denied missing overlay path %q: %v", homeOverlay, homeDenied)
	}
	if slices.Contains(homeDenied, w.home()) {
		t.Errorf("home suite preview denied whole home %q: %v", w.home(), homeDenied)
	}
	runRes := w.runAnswering("y\n", "--json", "1", "run", homePlan)
	if runRes.exit != 0 {
		t.Fatalf("claude-code run with home overlay failed: exit %d\nstdout: %s\nstderr: %s", runRes.exit, runRes.stdout, runRes.stderr)
	}
	var runData struct {
		Evaluations []struct {
			Trials []struct {
				DeniedReads []string `json:"deniedReads"`
			} `json:"trials"`
		} `json:"evaluations"`
	}
	decodeData(t, parseEnvelope(t, runRes.commandOutput), &runData)
	gotDenied := runData.Evaluations[0].Trials[0].DeniedReads
	if !slices.Contains(gotDenied, homeOverlay) {
		t.Errorf("trial deniedReads missing overlay path %q: %v", homeOverlay, gotDenied)
	}
	if slices.Contains(gotDenied, w.home()) {
		t.Errorf("trial deniedReads denied whole home %q: %v", w.home(), gotDenied)
	}
}

func TestCommandCheckAdapterErrorDoesNotRunArgv(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	markerPath := filepath.Join(s.dir, "should-not-run.marker")
	adapter := s.newReplayAdapter("broken", []string{`{"type":"bogus"}`}, "raw", 0)
	adapter.register("broken")

	suite := s.writeSuite("evals/suite.json", `{
  "version": 1,
  "evals": [
    {
      "id": 1,
      "prompt": "Do work.",
      "checks": [
        {
          "name": "cmd",
          "type": "command",
          "argv": ["/bin/sh", "-c", "echo ran > \"$EVAL_MARKER\""],
          "env": {"EVAL_MARKER": "`+markerPath+`"}
        }
      ]
    }
  ]
}`)
	planPath := s.writePlan("plan.json", planFor(suite, "broken"))
	res := s.runAnswering("y\n", "--json", "1", "run", planPath)
	if res.exit != 3 {
		t.Fatalf("expected exit 3 on adapter error, got %d\n%s", res.exit, res.stdout)
	}
	if _, err := os.Stat(markerPath); err == nil {
		t.Fatalf("command check ran despite adapter error")
	}
	r := decodeResult(t, res.stdout)
	if got := r.onlyTrial(t).Findings[0].Outcome; got != "inconclusive" {
		t.Errorf("finding outcome = %q, want inconclusive", got)
	}
}

func TestCommandCheckRejectedInPluginEvals(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	adapter := s.newReplayAdapter("replay", answerEvents("ok"), "raw", 0)
	adapter.register("replay")

	s.writeFile("evals/pe/case.yaml", `schema_version: "1.1"
name: bad-command
execution:
  prompt: "Hello"
graders:
  - name: cmd
    type: command
    argv: ["/usr/bin/true"]
`, 0o600)
	planPath := s.writePlan("plan.json", `{
  "version": 1,
  "suites": {"pe": {"format": "plugin-evals", "file": "evals/pe/case.yaml"}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1"}}
}`)
	env, res := s.runJSON("preview", planPath)
	expectError(t, env, res, 2, "case_invalid")
}

func TestCommandCheckCompareAndSanitizeDiff(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	adapter := s.newReplayAdapter("replay", answerEvents("ok"), "raw", 0)
	adapter.register("replay")

	s.writeFile("evals/hidden/check.sh", "#!/bin/sh\nexit 0\n", 0o700)
	suite := s.writeSuite("evals/suite.json", `{
  "version": 1,
  "evals": [
    {
      "id": 1,
      "prompt": "Check.",
      "checks": [
        {"name": "cmd", "type": "command", "argv": ["/bin/sh", "hidden/check.sh"], "overlay": ["hidden/check.sh"]}
      ]
    }
  ]
}`)
	planA := s.writePlan("plan-a.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "`+suite+`"}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1"}},
  "policy": {"sanitizeGitHistory": true}
}`)
	planB := s.writePlan("plan-b.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "`+suite+`"}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1"}},
  "policy": {"sanitizeGitHistory": false}
}`)
	resA := s.runAnswering("y\n", "--json", "1", "run", planA)
	if resA.exit != 0 {
		t.Fatalf("run A failed: %d\n%s", resA.exit, resA.stdout)
	}
	resB := s.runAnswering("y\n", "--json", "1", "run", planB)
	if resB.exit != 0 {
		t.Fatalf("run B failed: %d\n%s", resB.exit, resB.stdout)
	}
	evalA := decodeResult(t, resA.stdout).Evaluations[0].ID
	evalB := decodeResult(t, resB.stdout).Evaluations[0].ID

	resA2 := s.runAnswering("y\n", "--json", "1", "run", planA)
	if resA2.exit != 0 {
		t.Fatalf("run A2 failed: %d\n%s", resA2.exit, resA2.stdout)
	}
	evalA2 := decodeResult(t, resA2.stdout).Evaluations[0].ID

	cmpEnv, cmpRes := s.runJSON("compare", evalA, evalB, "--change", "model")
	if cmpRes.exit != 0 || !cmpEnv.OK {
		t.Fatalf("compare failed: %d\n%s\n%s", cmpRes.exit, cmpRes.stdout, cmpRes.stderr)
	}
	var report struct {
		Counts struct {
			ComparedChecks int `json:"comparedChecks"`
			ExcludedPairs  int `json:"excludedPairs"`
		} `json:"counts"`
		Excluded []struct {
			Reasons []string `json:"reasons"`
		} `json:"excluded"`
	}
	decodeData(t, cmpEnv, &report)
	if report.Counts.ExcludedPairs != 1 || len(report.Excluded) != 1 || !strings.Contains(strings.Join(report.Excluded[0].Reasons, " "), "sanitizeGitHistory") {
		t.Errorf("expected sanitizeGitHistory controlled exclusion, got %+v", report)
	}

	matchEnv, matchRes := s.runJSON("compare", evalA, evalA2, "--change", "model")
	if matchRes.exit != 0 || !matchEnv.OK {
		t.Fatalf("matching compare failed: %d\n%s\n%s", matchRes.exit, matchRes.stdout, matchRes.stderr)
	}
	var matchReport struct {
		Counts struct {
			ComparedChecks int `json:"comparedChecks"`
			ExcludedPairs  int `json:"excludedPairs"`
		} `json:"counts"`
	}
	decodeData(t, matchEnv, &matchReport)
	if matchReport.Counts.ExcludedPairs != 0 || matchReport.Counts.ComparedChecks != 1 {
		t.Errorf("matching sanitizeGitHistory control expected 0 excluded and 1 compared check, got %+v", matchReport)
	}
}

func TestCommandCheckPrivateEvidenceAndMultiCheckScratchIsolation(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	adapter := s.newReplayAdapter("replay", answerEvents("ok"), "raw", 0)
	adapter.register("replay")

	s.writeFile("evals/shared/helper.sh", "#!/bin/sh\necho helper-ok\n", 0o700)
	suite := s.writeSuite("evals/suite.json", `{
  "version": 1,
  "evals": [
    {
      "id": 1,
      "prompt": "Check two command checks.",
      "checks": [
        {
          "name": "first-pollutes-scratch",
          "type": "command",
          "argv": ["/bin/sh", "-c", "/bin/sh shared/helper.sh && echo junk > scratch-only.txt"],
          "overlay": ["shared/helper.sh"]
        },
        {
          "name": "second-sees-clean-scratch",
          "type": "command",
          "argv": ["/bin/sh", "-c", "test ! -e scratch-only.txt && /bin/sh shared/helper.sh"],
          "overlay": ["shared/helper.sh"]
        }
      ]
    }
  ]
}`)
	planPath := s.writePlan("plan.json", planFor(suite, "replay"))
	res := s.runAnswering("y\n", "--json", "1", "run", planPath)
	if res.exit != 0 {
		t.Fatalf("expected exit 0, got %d\n%s\n%s", res.exit, res.stdout, res.stderr)
	}
	r := decodeResult(t, res.stdout)
	assertPrivateTree(t, r.Folder)
}

func TestCommandCheckSymlinkEscapeBlockedAndIntraWorkspaceControl(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	hostSecret := filepath.Join(s.dir, "host-secret.txt")
	if err := os.WriteFile(hostSecret, []byte("SECRET-OUTSIDE-42\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	hostVictim := filepath.Join(s.dir, "host-victim.txt")
	if err := os.WriteFile(hostVictim, []byte("untouched\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	adapter := s.newReplayAdapter("replay", answerEvents("done"), "raw", 0)
	adapter.register("replay")

	suite := s.writeSuite("evals/suite.json", `{
  "version": 1,
  "evals": [
    {
      "id": 1,
      "prompt": "Produce answer.",
      "checks": [
        {
          "name": "verify",
          "type": "command",
          "argv": ["/bin/sh", "-c", "echo OVERWRITTEN > report.txt; cat answer.txt"]
        }
      ]
    }
  ]
}`)
	planPath := s.writePlan("plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "`+suite+`"}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1"}},
  "policy": {"privateFiles": ["`+filepath.ToSlash(hostSecret)+`"]}
}`)

	cases := []struct {
		name  string
		files map[string]string
	}{
		{
			name: "absolute_symlink_to_private_and_host_victim",
			files: map[string]string{
				"link:answer.txt": hostSecret,
				"link:report.txt": hostVictim,
			},
		},
		{
			name: "relative_symlink_escaping_workspace",
			files: map[string]string{
				"link:report.txt": "../../outside-victim.txt",
			},
		},
		{
			name: "lexical_collapse_symlink_chain",
			files: map[string]string{
				"link:sub/up":     "..",
				"link:sub/escape": "up/..",
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			adapter.setRunWith(answerEvents("done"), map[string]any{
				"harnessOutput": "raw",
				"writeFiles":    tc.files,
			})
			res := s.runAnswering("y\n", "--json", "1", "run", planPath)
			if res.exit != 3 {
				t.Fatalf("expected exit 3 grader error, got %d\nstdout: %s\nstderr: %s", res.exit, res.stdout, res.stderr)
			}
			f := decodeResult(t, res.stdout).onlyTrial(t).Findings[0]
			if f.Outcome != "grader error" || !strings.Contains(f.Reason, "points outside the workspace") {
				t.Errorf("finding = %+v, want grader error naming symlink escape", f)
			}
			if strings.Contains(f.Seen, "SECRET-OUTSIDE-42") {
				t.Errorf("private secret leaked into finding seen: %q", f.Seen)
			}
			gotVictim, err := os.ReadFile(hostVictim)
			if err != nil {
				t.Fatal(err)
			}
			if string(gotVictim) != "untouched\n" {
				t.Fatalf("host victim modified: got %q", string(gotVictim))
			}
		})
	}

	t.Run("benign_intra_workspace_relative_symlink_allowed", func(t *testing.T) {
		adapter.setRunWith(answerEvents("done"), map[string]any{
			"harnessOutput": "raw",
			"writeFiles": map[string]string{
				"scripts/ok.txt":  "benign-ok\n",
				"link:bin/answer": "../scripts/ok.txt",
			},
		})
		ctrlSuite := s.writeSuite("evals/ctrl-suite.json", `{
  "version": 1,
  "evals": [
    {
      "id": 1,
      "prompt": "Produce benign relative symlink.",
      "checks": [
        {
          "name": "verify",
          "type": "command",
          "argv": ["/bin/sh", "-c", "grep -q benign-ok bin/answer"]
        }
      ]
    }
  ]
}`)
		ctrlPlan := s.writePlan("ctrl-plan.json", planFor(ctrlSuite, "replay"))
		res := s.runAnswering("y\n", "--json", "1", "run", ctrlPlan)
		if res.exit != 0 {
			t.Fatalf("benign intra-workspace symlink control failed: exit %d\n%s\n%s", res.exit, res.stdout, res.stderr)
		}
		if got := decodeResult(t, res.stdout).onlyTrial(t).Findings[0].Outcome; got != "passed" {
			t.Errorf("control outcome = %q, want passed", got)
		}
	})
}

func TestCommandCheckOverlayModeChangeExcludedInCompare(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	adapter := s.newReplayAdapter("replay", answerEvents("ok"), "raw", 0)
	adapter.register("replay")

	overlayPath := s.writeFile("evals/hidden/verify.sh", "#!/bin/sh\nexit 0\n", 0o600)
	suite := s.writeSuite("evals/suite.json", `{
  "version": 1,
  "evals": [
    {
      "id": 1,
      "prompt": "Check overlay mode.",
      "checks": [
        {
          "name": "exec-check",
          "type": "command",
          "argv": ["/bin/sh", "-c", "test -x hidden/verify.sh"],
          "overlay": ["hidden/verify.sh"]
        }
      ]
    }
  ]
}`)
	planPath := s.writePlan("plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "`+suite+`"}},
  "targets": {
    "a": {"adapter": "replay", "model": "replay-model-1"},
    "b": {"adapter": "replay", "model": "replay-model-1"}
  }
}`)

	resNonExec := s.runAnswering("y\n", "--json", "1", "run", planPath, "--target", "a")
	if resNonExec.exit != 1 {
		t.Fatalf("non-executable overlay run: exit %d, want 1\n%s", resNonExec.exit, resNonExec.stdout)
	}
	evalNonExec := decodeResult(t, resNonExec.stdout).Evaluations[0].ID

	if err := os.Chmod(overlayPath, 0o700); err != nil {
		t.Fatal(err)
	}
	resExec1 := s.runAnswering("y\n", "--json", "1", "run", planPath, "--target", "b")
	if resExec1.exit != 0 {
		t.Fatalf("executable overlay run 1: exit %d, want 0\n%s", resExec1.exit, resExec1.stdout)
	}
	evalExec1 := decodeResult(t, resExec1.stdout).Evaluations[0].ID

	resExec2 := s.runAnswering("y\n", "--json", "1", "run", planPath, "--target", "a")
	if resExec2.exit != 0 {
		t.Fatalf("executable overlay run 2: exit %d, want 0\n%s", resExec2.exit, resExec2.stdout)
	}
	evalExec2 := decodeResult(t, resExec2.stdout).Evaluations[0].ID

	cmpEnv, cmpRes := s.runJSON("compare", evalNonExec, evalExec1, "--change", "model")
	if cmpRes.exit != 0 || !cmpEnv.OK {
		t.Fatalf("compare failed: %d\n%s", cmpRes.exit, cmpRes.stdout)
	}
	var report struct {
		Counts struct {
			ComparedChecks int `json:"comparedChecks"`
			ExcludedPairs  int `json:"excludedPairs"`
		} `json:"counts"`
	}
	decodeData(t, cmpEnv, &report)
	if report.Counts.ExcludedPairs != 1 || report.Counts.ComparedChecks != 0 {
		t.Errorf("overlay mode change should exclude pair as different check version, got %+v", report.Counts)
	}

	matchEnv, matchRes := s.runJSON("compare", evalExec2, evalExec1, "--change", "model")
	if matchRes.exit != 0 || !matchEnv.OK {
		t.Fatalf("matching overlay mode compare failed: %d\n%s", matchRes.exit, matchRes.stdout)
	}
	var matchReport struct {
		Counts struct {
			ComparedChecks int `json:"comparedChecks"`
			ExcludedPairs  int `json:"excludedPairs"`
		} `json:"counts"`
	}
	decodeData(t, matchEnv, &matchReport)
	if matchReport.Counts.ExcludedPairs != 0 || matchReport.Counts.ComparedChecks != 1 {
		t.Errorf("matching overlay mode control expected 0 excluded and 1 compared, got %+v", matchReport.Counts)
	}
}

func TestCommandCheckSavedRecordStrictValidation(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	adapter := s.newReplayAdapter("replay", answerEvents("ok"), "raw", 0)
	adapter.register("replay")

	s.writeFile("evals/hidden/check.sh", "#!/bin/sh\nexit 0\n", 0o700)
	suite := s.writeSuite("evals/suite.json", `{
  "version": 1,
  "evals": [
    {
      "id": 1,
      "prompt": "Validate saved command records.",
      "checks": [
        {"name": "pass-cmd", "type": "command", "argv": ["/bin/sh", "hidden/check.sh"], "overlay": ["hidden/check.sh"]},
        {"name": "fail-cmd", "type": "command", "argv": ["/bin/sh", "-c", "exit 2"]}
      ]
    }
  ]
}`)
	planPath := s.writePlan("plan.json", planFor(suite, "replay"))
	res := s.runAnswering("y\n", "--json", "1", "run", planPath)
	if res.exit != 1 {
		t.Fatalf("expected exit 1, got %d\n%s", res.exit, res.stdout)
	}
	ran := decodeResult(t, res.stdout)
	resultPath := filepath.Join(ran.Folder, "result.json")
	origResult, err := os.ReadFile(resultPath)
	if err != nil {
		t.Fatal(err)
	}
	restore := func() {
		if err := os.WriteFile(resultPath, origResult, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	if env, shown := s.runJSON("show", ran.Batch); shown.exit != 0 || !env.OK {
		t.Fatalf("untampered show control failed: exit %d\n%s", shown.exit, shown.stdout)
	}

	tamperCases := []struct {
		name   string
		mutate func(doc map[string]any)
	}{
		{
			name: "command_null_on_passed",
			mutate: func(doc map[string]any) {
				f := doc["evaluations"].([]any)[0].(map[string]any)["trials"].([]any)[0].(map[string]any)["findings"].([]any)[0].(map[string]any)
				f["command"] = nil
			},
		},
		{
			name: "command_omitted_on_passed",
			mutate: func(doc map[string]any) {
				f := doc["evaluations"].([]any)[0].(map[string]any)["trials"].([]any)[0].(map[string]any)["findings"].([]any)[0].(map[string]any)
				delete(f, "command")
			},
		},
		{
			name: "failed_with_timedOut_true",
			mutate: func(doc map[string]any) {
				f := doc["evaluations"].([]any)[0].(map[string]any)["trials"].([]any)[0].(map[string]any)["findings"].([]any)[1].(map[string]any)
				f["command"].(map[string]any)["timedOut"] = true
			},
		},
		{
			name: "mismatched_overlay_sha256",
			mutate: func(doc map[string]any) {
				f := doc["evaluations"].([]any)[0].(map[string]any)["trials"].([]any)[0].(map[string]any)["findings"].([]any)[0].(map[string]any)
				f["command"].(map[string]any)["overlaySha256"] = strings.Repeat("a", 64)
			},
		},
	}
	for _, tc := range tamperCases {
		t.Run(tc.name, func(t *testing.T) {
			restore()
			savedDocumentWriter(t, resultPath)(tc.mutate)
			env, shown := s.runJSON("show", ran.Batch)
			expectError(t, env, shown, 6, "batch_unreadable")
		})
	}
	restore()
}
