package e2e

import (
	"bufio"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type setupLogRecord struct {
	Setup   int    `json:"setup"`
	Phase   string `json:"phase"`
	Target  string `json:"target"`
	Adapter string `json:"adapter"`
	Case    string `json:"case"`
	Trial   int    `json:"trial"`
	Time    string `json:"time"`
	Problem string `json:"problem,omitempty"`
}

type launchLogRecord struct {
	Setup    int    `json:"setup"`
	Attempt  int    `json:"attempt"`
	Phase    string `json:"phase"`
	Target   string `json:"target"`
	Adapter  string `json:"adapter"`
	Case     string `json:"case"`
	Trial    int    `json:"trial"`
	Time     string `json:"time"`
	ExitCode *int   `json:"exitCode,omitempty"`
	Problem  string `json:"problem,omitempty"`
}

type gradeLogRecord struct {
	Attempt  *int   `json:"attempt"`
	Target   string `json:"target"`
	Case     string `json:"case"`
	Trial    int    `json:"trial"`
	Check    string `json:"check"`
	Assessor string `json:"assessor"`
	Outcome  string `json:"outcome"`
	Reason   string `json:"reason"`
	Time     string `json:"time"`
}

func readJSONLines[T any](t *testing.T, path string) []T {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var out []T
	sc := bufio.NewScanner(strings.NewReader(string(data)))
	sc.Buffer(make([]byte, 0, 64<<10), 2<<20)
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		var item T
		dec := json.NewDecoder(strings.NewReader(string(line)))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&item); err != nil {
			t.Fatalf("parse %s line %q: %v", path, string(line), err)
		}
		out = append(out, item)
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("scan %s: %v", path, err)
	}
	return out
}

func assertPrivateTree(t *testing.T, root string) {
	t.Helper()
	err := filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		mode := info.Mode()
		switch {
		case mode&os.ModeSymlink != 0:
			t.Errorf("%s is a symlink", p)
		case info.IsDir() && mode.Perm() != 0o700:
			t.Errorf("folder %s has mode %o, want 700", p, mode.Perm())
		case !info.IsDir() && mode.Perm() != 0o600:
			t.Errorf("file %s has mode %o, want 600", p, mode.Perm())
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", root, err)
	}
}

func readSavedResult(t *testing.T, folder string) runResult {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(folder, "result.json"))
	if err != nil {
		t.Fatalf("read result.json: %v", err)
	}
	var r runResult
	if err := json.Unmarshal(data, &r); err != nil {
		t.Fatalf("decode result.json: %v\n%s", err, data)
	}
	return r
}

func assertAttemptPtr(t *testing.T, label string, got, want *int) {
	t.Helper()
	if (got == nil) != (want == nil) || (got != nil && *got != *want) {
		t.Errorf("%s = %v, want %v", label, got, want)
	}
}

func registerWrappedReplay(t *testing.T, s *sandbox, name string, replay *replayAdapter, beforeExec string) string {
	t.Helper()
	cmd := replay.command()
	quoted := make([]string, len(cmd))
	for i, part := range cmd {
		quoted[i] = shellQuote(part)
	}
	wrapper := s.writeFile("adapter-wrap.sh", "#!/bin/sh\nset -e\n"+beforeExec+"exec "+strings.Join(quoted, " ")+" \"$@\"\n", 0o700)
	if env, res := s.runJSON("adapter", "register", name, wrapper); res.exit != 0 || !env.OK {
		t.Fatalf("register wrapper: %s%s", res.stdout, res.stderr)
	}
	return wrapper
}

func assertPromptCount(t *testing.T, path string, want int) {
	t.Helper()
	data, err := os.ReadFile(path)
	if want == 0 {
		if !errors.Is(err, os.ErrNotExist) {
			t.Errorf("expected no prompt launches at %s, got %q (%v)", path, data, err)
		}
		return
	}
	if err != nil {
		t.Fatalf("read prompt log %s: %v", path, err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != want {
		t.Errorf("prompt launches = %d, want %d (%q)", len(lines), want, data)
	}
}

func TestSetupFailureDoesNotConsumeAnAttempt(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name        string
		script      string
		wantExit    int
		wantStatus  string
		wantAttempt *int
		wantRuns    int
	}{
		{"setup script fails", "echo before-fail\nexit 4\n", 3, "setup error", nil, 0},
		{"unreadable pre-launch workspace", "echo making-locked\nmkdir locked && chmod 000 locked\n", 3, "setup error", nil, 0},
		{"setup succeeds (control)", "echo setup-ok\n", 0, "completed", new(1), 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if tc.name == "unreadable pre-launch workspace" && os.Geteuid() == 0 {
				t.Skip("root can read a directory even with mode 000")
			}
			s, replay, planPath := workspaceSetup(t)
			s.writeFile("evals/setup.sh", tc.script, 0o600)
			s.writeSuite("evals/geo.json", suiteWith(`"setup": "setup.sh",`, ""))
			s.writePlan("plan.json", planFor("evals/geo.json", "replay"))

			r, res := runConfirmed(t, s, planPath)
			trial := r.onlyTrial(t)
			if res.exit != tc.wantExit || trial.Status != tc.wantStatus || replay.runs() != tc.wantRuns {
				t.Fatalf("exit %d, runs %d, trial %+v", res.exit, replay.runs(), trial)
			}
			saved := readSavedResult(t, r.Folder).onlyTrial(t)
			for _, tr := range []resultTrial{trial, saved} {
				if tr.Setup != 1 {
					t.Errorf("trial.Setup = %d, want 1", tr.Setup)
				}
				assertAttemptPtr(t, "trial.Attempt", tr.Attempt, tc.wantAttempt)
			}

			setups := readJSONLines[setupLogRecord](t, filepath.Join(r.Folder, "setups.jsonl"))
			if len(setups) != 2 || setups[0].Phase != "starting" || setups[1].Phase != "finished" || setups[0].Setup != 1 || setups[1].Setup != 1 {
				t.Fatalf("setups.jsonl = %+v", setups)
			}
			if setups[0].Target != "main" || setups[0].Adapter != "replay" || setups[0].Case != "geo:7" || setups[0].Trial != 1 || setups[0].Time == "" {
				t.Errorf("setups[0] missing metadata: %+v", setups[0])
			}
			if tc.wantAttempt == nil && setups[1].Problem == "" {
				t.Errorf("failed setup finished record has empty problem: %+v", setups[1])
			}
			if tc.wantAttempt != nil && setups[1].Problem != "" {
				t.Errorf("succeeded setup finished record has unexpected problem: %+v", setups[1])
			}

			launches := readJSONLines[launchLogRecord](t, filepath.Join(r.Folder, "launches.jsonl"))
			grades := readJSONLines[gradeLogRecord](t, filepath.Join(r.Folder, "grades.jsonl"))
			if len(grades) != 1 {
				t.Fatalf("grades.jsonl = %+v", grades)
			}
			if tc.wantAttempt == nil {
				if len(launches) != 0 {
					t.Errorf("launches.jsonl has %d records on setup failure: %+v", len(launches), launches)
				}
				if _, err := os.Lstat(filepath.Join(r.Folder, "attempts")); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("attempts directory exists after setup failure: %v", err)
				}
				if grades[0].Attempt != nil {
					t.Errorf("grades.jsonl attempt = %v, want nil", *grades[0].Attempt)
				}
			} else {
				if len(launches) != 2 || launches[0].Phase != "starting" || launches[1].Phase != "finished" || launches[0].Setup != 1 || launches[0].Attempt != 1 || launches[1].Setup != 1 || launches[1].Attempt != 1 {
					t.Errorf("launches.jsonl = %+v", launches)
				}
				if _, err := os.Stat(filepath.Join(r.Folder, "attempts/1")); err != nil {
					t.Errorf("attempts/1 missing: %v", err)
				}
				assertAttemptPtr(t, "grades[0].Attempt", grades[0].Attempt, tc.wantAttempt)
			}

			setupOut, err := os.ReadFile(filepath.Join(r.Folder, "setups/1/setup-output"))
			if err != nil {
				t.Fatalf("setups/1/setup-output missing: %v", err)
			}
			if len(setupOut) == 0 {
				t.Errorf("setups/1/setup-output is empty")
			}
			if _, err := os.Lstat(filepath.Join(r.Folder, "attempts/1/setup-output")); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("unexpected attempts/1/setup-output: %v", err)
			}
			assertPrivateTree(t, s.env["EVALSPAN_HOME"])
		})
	}
}

func TestBuiltInSetupFailuresDoNotConsumeAnAttempt(t *testing.T) {
	t.Parallel()
	goodStream := codexStream(threadStarted, `{"type":"item.completed","item":{"type":"agent_message","text":"Port Amsel"}}`, turnCompleted)

	t.Run("codex sign-in link conflict and control", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name        string
			script      string
			wantExit    int
			wantStatus  string
			wantProblem string
			wantAttempt *int
			wantPrompts int
		}{
			{"sign-in link conflict", "mkdir -p \"$HOME/.codex\"\n", 3, "setup error", ".codex", nil, 0},
			{"clean setup (control)", "echo ok\n", 0, "completed", "", new(1), 1},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				w, planPath := offlineCodex(t, codexSignedInStatus, goodStream)
				w.writeFile("evals/setup.sh", tc.script, 0o600)
				w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "setup": "setup.sh",`, 1))
				res := w.runAnswering("y\n", "--json", "1", "run", planPath)
				if res.exit != tc.wantExit {
					t.Fatalf("exit %d, want %d\n%s%s", res.exit, tc.wantExit, res.stdout, res.stderr)
				}
				r := decodeResult(t, res.stdout)
				tr := r.onlyTrial(t)
				saved := readSavedResult(t, r.Folder).onlyTrial(t)
				if tr.Status != tc.wantStatus || tr.Setup != 1 || saved.Setup != 1 {
					t.Fatalf("trial = %+v, saved = %+v", tr, saved)
				}
				if tc.wantProblem != "" && !strings.Contains(tr.Problem, tc.wantProblem) {
					t.Errorf("problem %q missing %q", tr.Problem, tc.wantProblem)
				}
				assertAttemptPtr(t, "trial.Attempt", tr.Attempt, tc.wantAttempt)
				assertAttemptPtr(t, "saved.Attempt", saved.Attempt, tc.wantAttempt)
				assertPromptCount(t, filepath.Join(w.bin, "prompts"), tc.wantPrompts)
				setups := readJSONLines[setupLogRecord](t, filepath.Join(r.Folder, "setups.jsonl"))
				launches := readJSONLines[launchLogRecord](t, filepath.Join(r.Folder, "launches.jsonl"))
				grades := readJSONLines[gradeLogRecord](t, filepath.Join(r.Folder, "grades.jsonl"))
				if len(setups) != 2 || setups[0].Phase != "starting" || setups[1].Phase != "finished" {
					t.Fatalf("setups = %+v", setups)
				}
				if tc.wantAttempt == nil {
					if setups[1].Problem == "" || len(launches) != 0 || grades[0].Attempt != nil {
						t.Errorf("setups=%+v launches=%+v grades=%+v", setups, launches, grades)
					}
					if _, err := os.Lstat(filepath.Join(r.Folder, "attempts")); !errors.Is(err, os.ErrNotExist) {
						t.Errorf("attempts exists: %v", err)
					}
				} else {
					if setups[1].Problem != "" || len(launches) != 2 || launches[0].Setup != 1 || launches[0].Attempt != 1 {
						t.Errorf("setups=%+v launches=%+v", setups, launches)
					}
					assertAttemptPtr(t, "grades[0].Attempt", grades[0].Attempt, tc.wantAttempt)
				}
				if _, err := os.Stat(filepath.Join(r.Folder, "setups/1/setup-output")); err != nil {
					t.Errorf("setups/1/setup-output missing: %v", err)
				}
				assertPrivateTree(t, w.env["EVALSPAN_HOME"])
			})
		}
	})

	t.Run("codex sign-in check after preview", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name        string
			status      string
			wantExit    int
			wantStatus  string
			wantAttempt *int
			wantPrompts int
		}{
			{"sign-in fails after preview", `if [ -f "$log/previewed" ]; then echo "Not logged in" >&2; exit 1; else touch "$log/previewed"; ` + codexSignedInStatus + `; fi`, 3, "setup error", nil, 0},
			{"sign-in stays valid (control)", codexSignedInStatus, 0, "completed", new(1), 1},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				w, planPath := offlineCodex(t, tc.status, goodStream)
				res := w.runAnswering("y\n", "--json", "1", "run", planPath)
				if res.exit != tc.wantExit {
					t.Fatalf("exit %d, want %d\n%s%s", res.exit, tc.wantExit, res.stdout, res.stderr)
				}
				r := decodeResult(t, res.stdout)
				tr := r.onlyTrial(t)
				saved := readSavedResult(t, r.Folder).onlyTrial(t)
				if tr.Status != tc.wantStatus || tr.Setup != 1 || saved.Setup != 1 {
					t.Fatalf("trial = %+v, saved = %+v", tr, saved)
				}
				assertAttemptPtr(t, "trial.Attempt", tr.Attempt, tc.wantAttempt)
				assertAttemptPtr(t, "saved.Attempt", saved.Attempt, tc.wantAttempt)
				assertPromptCount(t, filepath.Join(w.bin, "prompts"), tc.wantPrompts)
				setups := readJSONLines[setupLogRecord](t, filepath.Join(r.Folder, "setups.jsonl"))
				launches := readJSONLines[launchLogRecord](t, filepath.Join(r.Folder, "launches.jsonl"))
				grades := readJSONLines[gradeLogRecord](t, filepath.Join(r.Folder, "grades.jsonl"))
				if len(setups) != 2 || setups[0].Phase != "starting" || setups[1].Phase != "finished" {
					t.Fatalf("setups = %+v", setups)
				}
				if tc.wantAttempt == nil {
					if tr.Problem == "" || setups[1].Problem == "" || len(launches) != 0 || grades[0].Attempt != nil {
						t.Errorf("problem=%q setups=%+v launches=%+v grades=%+v", tr.Problem, setups, launches, grades)
					}
					if _, err := os.Lstat(filepath.Join(r.Folder, "attempts")); !errors.Is(err, os.ErrNotExist) {
						t.Errorf("attempts exists: %v", err)
					}
				} else {
					if setups[1].Problem != "" || len(launches) != 2 || launches[0].Setup != 1 || launches[0].Attempt != 1 {
						t.Errorf("setups=%+v launches=%+v", setups, launches)
					}
					assertAttemptPtr(t, "grades[0].Attempt", grades[0].Attempt, tc.wantAttempt)
				}
				if _, err := os.Lstat(filepath.Join(r.Folder, "setups")); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("setups/ dir exists without setup script: %v", err)
				}
				assertPrivateTree(t, w.env["EVALSPAN_HOME"])
			})
		}
	})

	t.Run("claude launch check", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name        string
			breakCheck  bool
			wantExit    int
			wantStatus  string
			wantAttempt *int
			wantPrompts int
		}{
			{"launch check fails", true, 3, "setup error", nil, 0},
			{"launch check passes (control)", false, 0, "completed", new(1), 1},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				w, planPath := offlineClaude(t, signedIn, goodResult, "")
				if tc.breakCheck {
					w.writeFile("bin/claude", `#!/bin/sh
set -eu
log=${0%/*}
case "$1" in
--version) echo 2.1.352 ;;
auth) `+signedIn+` ;;
-p) if [ -n "${ANTHROPIC_BASE_URL:-}" ]; then exit 1; fi
    echo "$HOME" >> "$log/prompts"
    cat >/dev/null
    `+goodResult+` ;;
*) exit 2 ;;
esac
`, 0o700)
				}
				res := w.runAnswering("y\n", "--json", "1", "run", planPath)
				if res.exit != tc.wantExit {
					t.Fatalf("exit %d, want %d\n%s%s", res.exit, tc.wantExit, res.stdout, res.stderr)
				}
				r := decodeResult(t, res.stdout)
				tr := r.onlyTrial(t)
				saved := readSavedResult(t, r.Folder).onlyTrial(t)
				if tr.Status != tc.wantStatus || tr.Setup != 1 || saved.Setup != 1 {
					t.Fatalf("trial = %+v, saved = %+v", tr, saved)
				}
				assertAttemptPtr(t, "trial.Attempt", tr.Attempt, tc.wantAttempt)
				assertAttemptPtr(t, "saved.Attempt", saved.Attempt, tc.wantAttempt)
				assertPromptCount(t, filepath.Join(w.bin, "prompts"), tc.wantPrompts)
				setups := readJSONLines[setupLogRecord](t, filepath.Join(r.Folder, "setups.jsonl"))
				launches := readJSONLines[launchLogRecord](t, filepath.Join(r.Folder, "launches.jsonl"))
				grades := readJSONLines[gradeLogRecord](t, filepath.Join(r.Folder, "grades.jsonl"))
				if len(setups) != 2 || setups[0].Phase != "starting" || setups[1].Phase != "finished" {
					t.Fatalf("setups = %+v", setups)
				}
				if tc.wantAttempt == nil {
					if !strings.Contains(tr.Problem, "launch check") || setups[1].Problem == "" || len(launches) != 0 || grades[0].Attempt != nil {
						t.Errorf("problem=%q setups=%+v launches=%+v grades=%+v", tr.Problem, setups, launches, grades)
					}
					if _, err := os.Lstat(filepath.Join(r.Folder, "attempts")); !errors.Is(err, os.ErrNotExist) {
						t.Errorf("attempts exists: %v", err)
					}
				} else {
					if setups[1].Problem != "" || len(launches) != 2 || launches[0].Setup != 1 || launches[0].Attempt != 1 {
						t.Errorf("setups=%+v launches=%+v", setups, launches)
					}
					assertAttemptPtr(t, "grades[0].Attempt", grades[0].Attempt, tc.wantAttempt)
				}
				if _, err := os.Lstat(filepath.Join(r.Folder, "setups")); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("setups/ dir exists without setup script: %v", err)
				}
				assertPrivateTree(t, w.env["EVALSPAN_HOME"])
			})
		}
	})
}

func TestMultiTrialSetupFailureDoesNotShiftAttemptNumbers(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name         string
		firstScript  string
		wantExit     int
		wantFirstSt  string
		wantFirstAtt *int
		wantSecAtt   int
		wantLaunches int
	}{
		{"trial 1 fails setup, trial 2 succeeds", "echo fail-one\nexit 5\n", 3, "setup error", nil, 1, 1},
		{"both trials succeed (control)", "echo ok-one\n", 0, "completed", new(1), 2, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s, replay, planPath := workspaceSetup(t)
			s.writeFile("evals/first.sh", tc.firstScript, 0o600)
			s.writeSuite("evals/geo.json", `{"version": 1, "evals": [
  {"id": 7, "prompt": "Say Port Amsel.", "setup": "first.sh", "checks": [{"name": "c", "type": "regex", "pattern": "Port Amsel"}]},
  {"id": 8, "prompt": "Say Port Amsel.", "checks": [{"name": "c", "type": "regex", "pattern": "Port Amsel"}]}
]}`)
			s.writePlan("plan.json", planFor("evals/geo.json", "replay"))

			r, res := runConfirmed(t, s, planPath)
			if res.exit != tc.wantExit || replay.runs() != tc.wantLaunches {
				t.Fatalf("exit %d, launches %d\n%s", res.exit, replay.runs(), res.stdout)
			}
			trials := r.Evaluations[0].Trials
			if len(trials) != 2 {
				t.Fatalf("trials = %+v", trials)
			}
			if trials[0].Setup != 1 || trials[0].Status != tc.wantFirstSt {
				t.Errorf("trial 1 = %+v", trials[0])
			}
			assertAttemptPtr(t, "trial[0].Attempt", trials[0].Attempt, tc.wantFirstAtt)
			if trials[1].Setup != 2 || trials[1].Status != "completed" {
				t.Errorf("trial 2 = %+v", trials[1])
			}
			assertAttemptPtr(t, "trial[1].Attempt", trials[1].Attempt, new(tc.wantSecAtt))

			setups := readJSONLines[setupLogRecord](t, filepath.Join(r.Folder, "setups.jsonl"))
			if len(setups) != 4 || setups[0].Setup != 1 || setups[1].Setup != 1 || setups[2].Setup != 2 || setups[3].Setup != 2 {
				t.Fatalf("setups.jsonl = %+v", setups)
			}
			launches := readJSONLines[launchLogRecord](t, filepath.Join(r.Folder, "launches.jsonl"))
			if len(launches) != 2*tc.wantLaunches {
				t.Fatalf("launches.jsonl = %+v", launches)
			}
			if tc.wantFirstAtt == nil {
				if launches[0].Setup != 2 || launches[0].Attempt != 1 || launches[1].Setup != 2 || launches[1].Attempt != 1 {
					t.Errorf("launches.jsonl = %+v, want only setup 2 / attempt 1", launches)
				}
				if _, err := os.Stat(filepath.Join(r.Folder, "attempts/1")); err != nil {
					t.Errorf("attempts/1 missing: %v", err)
				}
				if _, err := os.Lstat(filepath.Join(r.Folder, "attempts/2")); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("unexpected attempts/2: %v", err)
				}
			} else {
				if launches[0].Setup != 1 || launches[0].Attempt != 1 || launches[2].Setup != 2 || launches[2].Attempt != 2 {
					t.Errorf("launches.jsonl = %+v", launches)
				}
				for _, name := range []string{"attempts/1", "attempts/2"} {
					if _, err := os.Stat(filepath.Join(r.Folder, name)); err != nil {
						t.Errorf("%s missing: %v", name, err)
					}
				}
			}

			grades := readJSONLines[gradeLogRecord](t, filepath.Join(r.Folder, "grades.jsonl"))
			if len(grades) != 2 {
				t.Fatalf("grades = %+v", grades)
			}
			assertAttemptPtr(t, "grades[0].Attempt", grades[0].Attempt, tc.wantFirstAtt)
			assertAttemptPtr(t, "grades[1].Attempt", grades[1].Attempt, new(tc.wantSecAtt))

			if _, err := os.Stat(filepath.Join(r.Folder, "setups/1/setup-output")); err != nil {
				t.Errorf("setups/1/setup-output missing: %v", err)
			}
			if _, err := os.Lstat(filepath.Join(r.Folder, "setups/2")); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("unexpected setups/2 for case without setup script: %v", err)
			}

			env, shown := s.runJSON("show", r.Batch)
			if shown.exit != 0 || !env.OK {
				t.Fatalf("show --json 1: exit %d\n%s%s", shown.exit, shown.stdout, shown.stderr)
			}
			plain := s.run("show", r.Batch)
			if plain.exit != 0 {
				t.Fatalf("show plain: exit %d\n%s%s", plain.exit, plain.stdout, plain.stderr)
			}
			assertPrivateTree(t, s.env["EVALSPAN_HOME"])
		})
	}
}

func TestSetupOutputSavedUnderSetupsFolderWithPrivatePermissions(t *testing.T) {
	t.Parallel()
	const capBytes = 1 << 20
	for _, tc := range []struct {
		name      string
		hasSetup  bool
		script    string
		wantExit  int
		wantTrunc bool
	}{
		{"setup script fails over cap", true, "head -c 1048577 /dev/zero | tr '\\0' a\nexit 3\n", 3, true},
		{"setup script succeeds over cap", true, "head -c 1048577 /dev/zero | tr '\\0' b\n", 0, true},
		{"no setup script (control)", false, "", 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s, _, planPath := workspaceSetup(t)
			setupField := ""
			if tc.hasSetup {
				s.writeFile("evals/setup.sh", tc.script, 0o600)
				setupField = `"setup": "setup.sh",`
			}
			s.writeSuite("evals/geo.json", suiteWith(setupField, ""))
			s.writePlan("plan.json", planFor("evals/geo.json", "replay"))

			r, res := runConfirmed(t, s, planPath)
			tr := r.onlyTrial(t)
			if res.exit != tc.wantExit {
				t.Fatalf("exit %d, want %d\n%s", res.exit, tc.wantExit, res.stdout)
			}
			if got := strings.Contains(tr.Problem, "setup output truncated at 1048576 bytes"); got != tc.wantTrunc {
				t.Errorf("problem %q, want truncation=%v", tr.Problem, tc.wantTrunc)
			}
			setups := readJSONLines[setupLogRecord](t, filepath.Join(r.Folder, "setups.jsonl"))
			if len(setups) != 2 || setups[0].Phase != "starting" || setups[1].Phase != "finished" {
				t.Fatalf("setups.jsonl = %+v", setups)
			}
			if tc.wantExit == 0 && setups[1].Problem != "" {
				t.Errorf("succeeded setup finished record should omit problem, got %q", setups[1].Problem)
			}
			if tc.wantExit != 0 && setups[1].Problem == "" {
				t.Errorf("failed setup finished record missing problem")
			}
			if tc.hasSetup {
				info, err := os.Stat(filepath.Join(r.Folder, "setups/1/setup-output"))
				if err != nil {
					t.Fatalf("setups/1/setup-output: %v", err)
				}
				if info.Size() != capBytes {
					t.Errorf("setup-output size = %d, want %d", info.Size(), capBytes)
				}
				if _, err := os.Lstat(filepath.Join(r.Folder, "attempts/1/setup-output")); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("unexpected attempts/1/setup-output: %v", err)
				}
			} else {
				if _, err := os.Lstat(filepath.Join(r.Folder, "setups")); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("unexpected setups/ folder without setup script: %v", err)
				}
			}
			assertPrivateTree(t, s.env["EVALSPAN_HOME"])
		})
	}

	t.Run("input verification failure without setup script", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name        string
			removeInput bool
			wantStatus  string
			wantAttempt *int
			wantRuns    int
		}{
			{"input deleted after preview", true, "setup error", nil, 0},
			{"input unchanged (control)", false, "completed", new(1), 1},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				s, replay, planPath := workspaceSetup(t)
				evalsDir := filepath.Join(s.dir, "evals")
				script := "exit 2\n"
				if tc.removeInput {
					script = "rm " + shellQuote(filepath.Join(evalsDir, "fixtures/notes.txt")) + "\nexit 2\n"
				}
				s.writeFile("evals/swap.sh", script, 0o600)
				s.writeSuite("evals/geo.json", `{"version": 1, "evals": [
  {"id": 7, "prompt": "p1", "setup": "swap.sh", "checks": [{"name": "c", "type": "regex", "pattern": "Port Amsel"}]},
  {"id": 8, "prompt": "p2", "files": ["fixtures/notes.txt"], "checks": [{"name": "c", "type": "regex", "pattern": "Port Amsel"}]}
]}`)
				s.writePlan("plan.json", planFor("evals/geo.json", "replay"))
				r, res := runConfirmed(t, s, planPath)
				if res.exit != 3 || replay.runs() != tc.wantRuns {
					t.Fatalf("exit %d, launches %d\n%s", res.exit, replay.runs(), res.stdout)
				}
				trials := r.Evaluations[0].Trials
				savedTrials := readSavedResult(t, r.Folder).Evaluations[0].Trials
				if len(trials) != 2 || len(savedTrials) != 2 {
					t.Fatalf("trials = %+v", trials)
				}
				if trials[0].Setup != 1 || trials[0].Attempt != nil || trials[1].Setup != 2 || trials[1].Status != tc.wantStatus || savedTrials[1].Setup != 2 {
					t.Fatalf("trials = %+v, saved = %+v", trials, savedTrials)
				}
				assertAttemptPtr(t, "trials[1].Attempt", trials[1].Attempt, tc.wantAttempt)
				assertAttemptPtr(t, "savedTrials[1].Attempt", savedTrials[1].Attempt, tc.wantAttempt)
				setups := readJSONLines[setupLogRecord](t, filepath.Join(r.Folder, "setups.jsonl"))
				if len(setups) != 4 || setups[2].Setup != 2 || setups[2].Phase != "starting" || setups[3].Setup != 2 || setups[3].Phase != "finished" {
					t.Fatalf("setups.jsonl = %+v", setups)
				}
				launches := readJSONLines[launchLogRecord](t, filepath.Join(r.Folder, "launches.jsonl"))
				grades := readJSONLines[gradeLogRecord](t, filepath.Join(r.Folder, "grades.jsonl"))
				if len(grades) != 2 || grades[0].Attempt != nil {
					t.Fatalf("grades.jsonl = %+v", grades)
				}
				assertAttemptPtr(t, "grades[1].Attempt", grades[1].Attempt, tc.wantAttempt)
				if tc.removeInput {
					if !strings.Contains(trials[1].Problem, "fixtures/notes.txt") || !strings.Contains(setups[3].Problem, "fixtures/notes.txt") {
						t.Errorf("problem missing fixtures/notes.txt: trial=%q setup=%q", trials[1].Problem, setups[3].Problem)
					}
					if len(launches) != 0 {
						t.Errorf("launches.jsonl = %+v, want empty", launches)
					}
					if _, err := os.Lstat(filepath.Join(r.Folder, "attempts")); !errors.Is(err, os.ErrNotExist) {
						t.Errorf("attempts exists: %v", err)
					}
				} else {
					if setups[3].Problem != "" || len(launches) != 2 || launches[0].Setup != 2 || launches[0].Attempt != 1 {
						t.Errorf("setups=%+v launches=%+v", setups, launches)
					}
					if _, err := os.Stat(filepath.Join(r.Folder, "attempts/1")); err != nil {
						t.Errorf("attempts/1 missing: %v", err)
					}
				}
				if _, err := os.Lstat(filepath.Join(r.Folder, "setups/2")); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("setups/2 exists for case without setup script: %v", err)
				}
				assertPrivateTree(t, s.env["EVALSPAN_HOME"])
			})
		}
	})
}

func TestAdapterStartOrRegistrationFailureStillCountsAsAttempt(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name        string
		mode        string
		wantStatus  string
		wantProblem string
		wantAttempt *int
	}{
		{"registration removed after preview", "remove", "adapter error", "removed or changed", new(1)},
		{"registration changed after preview", "change", "adapter error", "removed or changed", new(1)},
		{"adapter program fails to start", "unstartable", "adapter error", "couldn't start", new(1)},
		{"setup fails before launch (control)", "setup-fail", "setup error", "exit status 7", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := newSandbox(t)
			replay := s.newReplayAdapter("replay", answerEvents("Port Amsel"), "", 0)
			wrapper := registerWrappedReplay(t, s, "replay", replay, "")
			cmd := replay.command()
			quoted := make([]string, len(cmd))
			for i, part := range cmd {
				quoted[i] = shellQuote(part)
			}
			var script string
			switch tc.mode {
			case "remove":
				script = "export EVALSPAN_HOME=" + shellQuote(s.env["EVALSPAN_HOME"]) + "\n" + shellQuote(evalspanBin) + " adapter remove replay >/dev/null\n"
			case "change":
				other := s.writeFile("other-wrap.sh", "#!/bin/sh\nexec "+strings.Join(quoted, " ")+" \"$@\"\n", 0o700)
				script = "export EVALSPAN_HOME=" + shellQuote(s.env["EVALSPAN_HOME"]) + "\n" +
					shellQuote(evalspanBin) + " adapter remove replay >/dev/null\n" +
					shellQuote(evalspanBin) + " adapter register replay " + shellQuote(other) + " >/dev/null\n"
			case "unstartable":
				script = "chmod 000 " + shellQuote(wrapper) + "\n"
			case "setup-fail":
				script = "exit 7\n"
			}
			s.writeFile("evals/fixtures/notes.txt", "north\n", 0o600)
			s.writeFile("evals/setup.sh", script, 0o600)
			s.writeSuite("evals/geo.json", suiteWith(`"setup": "setup.sh",`, ""))
			planPath := s.writePlan("plan.json", planFor("evals/geo.json", "replay"))

			r, res := runConfirmed(t, s, planPath)
			tr := r.onlyTrial(t)
			saved := readSavedResult(t, r.Folder).onlyTrial(t)
			if res.exit != 3 || tr.Status != tc.wantStatus || tr.Setup != 1 || saved.Setup != 1 {
				t.Fatalf("exit %d, trial %+v, saved %+v", res.exit, tr, saved)
			}
			if !strings.Contains(tr.Problem, tc.wantProblem) {
				t.Errorf("problem %q missing %q", tr.Problem, tc.wantProblem)
			}
			assertAttemptPtr(t, "trial.Attempt", tr.Attempt, tc.wantAttempt)
			assertAttemptPtr(t, "saved.Attempt", saved.Attempt, tc.wantAttempt)
			if replay.runs() != 0 {
				t.Errorf("replay ran %d times, want 0", replay.runs())
			}

			setups := readJSONLines[setupLogRecord](t, filepath.Join(r.Folder, "setups.jsonl"))
			launches := readJSONLines[launchLogRecord](t, filepath.Join(r.Folder, "launches.jsonl"))
			grades := readJSONLines[gradeLogRecord](t, filepath.Join(r.Folder, "grades.jsonl"))
			if len(setups) != 2 || setups[0].Phase != "starting" || setups[1].Phase != "finished" {
				t.Fatalf("setups = %+v", setups)
			}
			if tc.wantAttempt != nil {
				if setups[1].Problem != "" {
					t.Errorf("setup succeeded yet finished record has problem %q", setups[1].Problem)
				}
				if len(launches) != 2 || launches[0].Setup != 1 || launches[0].Attempt != 1 || launches[0].Phase != "starting" || launches[1].Phase != "finished" || launches[1].Problem == "" {
					t.Errorf("launches = %+v", launches)
				}
				if _, err := os.Stat(filepath.Join(r.Folder, "attempts/1")); err != nil {
					t.Errorf("attempts/1 missing: %v", err)
				}
				assertAttemptPtr(t, "grades[0].Attempt", grades[0].Attempt, tc.wantAttempt)
			} else {
				if setups[1].Problem == "" || len(launches) != 0 || grades[0].Attempt != nil {
					t.Errorf("control setups=%+v launches=%+v grades=%+v", setups, launches, grades)
				}
				if _, err := os.Lstat(filepath.Join(r.Folder, "attempts")); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("attempts exists: %v", err)
				}
			}
			assertPrivateTree(t, s.env["EVALSPAN_HOME"])
		})
	}
}

func TestShowValidatesSetupAndNullableAttemptInResult(t *testing.T) {
	t.Parallel()
	s, _, planPath := workspaceSetup(t)
	s.writeFile("evals/fail.sh", "exit 3\n", 0o600)
	s.writeSuite("evals/geo.json", `{"version": 1, "evals": [
  {"id": 7, "prompt": "Say Port Amsel.", "setup": "fail.sh", "checks": [{"name": "c", "type": "regex", "pattern": "Port Amsel"}]},
  {"id": 8, "prompt": "Say Port Amsel.", "checks": [{"name": "c", "type": "regex", "pattern": "Port Amsel"}]}
]}`)
	s.writePlan("plan.json", planFor("evals/geo.json", "replay"))
	r, res := runConfirmed(t, s, planPath)
	if res.exit != 3 {
		t.Fatalf("run: exit %d\n%s", res.exit, res.stdout)
	}

	env, shown := s.runJSON("show", r.Batch)
	if shown.exit != 0 || !env.OK {
		t.Fatalf("show valid mixed batch: exit %d\n%s", shown.exit, shown.stdout)
	}
	shownRes := decodeResult(t, shown.stdout)
	if shownRes.Evaluations[0].Trials[0].Setup != 1 || shownRes.Evaluations[0].Trials[0].Attempt != nil ||
		shownRes.Evaluations[0].Trials[1].Setup != 2 || shownRes.Evaluations[0].Trials[1].Attempt == nil || *shownRes.Evaluations[0].Trials[1].Attempt != 1 {
		t.Fatalf("shown trials = %+v", shownRes.Evaluations[0].Trials)
	}
	if plain := s.run("show", r.Batch); plain.exit != 0 || !strings.Contains(plain.stdout, "trial: setup error") || !strings.Contains(plain.stdout, "trial: completed") {
		t.Fatalf("plain show: exit %d\n%s", plain.exit, plain.stdout)
	}

	writeDoc := savedResultWriter(t, r.Folder)
	trialsOf := func(doc map[string]any) []any {
		return doc["evaluations"].([]any)[0].(map[string]any)["trials"].([]any)
	}
	for _, tc := range []struct {
		name   string
		mutate func(map[string]any)
	}{
		{"setup error with non-null attempt", func(doc map[string]any) {
			trialsOf(doc)[0].(map[string]any)["attempt"] = 1
			trialsOf(doc)[1].(map[string]any)["attempt"] = 2
		}},
		{"launched trial with null attempt", func(doc map[string]any) {
			trialsOf(doc)[1].(map[string]any)["attempt"] = nil
		}},
		{"missing attempt key on setup error", func(doc map[string]any) {
			delete(trialsOf(doc)[0].(map[string]any), "attempt")
		}},
		{"missing attempt key on launched trial", func(doc map[string]any) {
			delete(trialsOf(doc)[1].(map[string]any), "attempt")
		}},
		{"missing setup key", func(doc map[string]any) {
			delete(trialsOf(doc)[0].(map[string]any), "setup")
		}},
		{"null setup", func(doc map[string]any) {
			trialsOf(doc)[0].(map[string]any)["setup"] = nil
		}},
		{"non-positive setup", func(doc map[string]any) {
			trialsOf(doc)[0].(map[string]any)["setup"] = 0
		}},
		{"out-of-sequence setup", func(doc map[string]any) {
			trialsOf(doc)[1].(map[string]any)["setup"] = 3
		}},
		{"out-of-sequence non-null attempt", func(doc map[string]any) {
			trialsOf(doc)[1].(map[string]any)["attempt"] = 2
		}},
		{"plannedTrials fewer than recorded trials", func(doc map[string]any) {
			doc["counts"].(map[string]any)["plannedTrials"] = 1
			doc["evaluations"].([]any)[0].(map[string]any)["counts"].(map[string]any)["plannedTrials"] = 1
			doc["evaluations"].([]any)[0].(map[string]any)["suites"].([]any)[0].(map[string]any)["counts"].(map[string]any)["plannedTrials"] = 1
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeDoc(tc.mutate)
			env, shown := s.runJSON("show", r.Batch)
			expectError(t, env, shown, 6, "batch_unreadable")
		})
	}

	writeDoc(func(map[string]any) {})
	env, shown = s.runJSON("show", r.Batch)
	if shown.exit != 0 || !env.OK {
		t.Fatalf("restored control rejected: %s", shown.stdout)
	}

	t.Run("all setup errors batch loads cleanly", func(t *testing.T) {
		t.Parallel()
		s2, _, plan2 := workspaceSetup(t)
		s2.writeFile("evals/fail.sh", "exit 3\n", 0o600)
		s2.writeSuite("evals/geo.json", `{"version": 1, "evals": [
  {"id": 7, "prompt": "p1", "setup": "fail.sh", "checks": [{"name": "c", "type": "regex", "pattern": "Port Amsel"}]},
  {"id": 8, "prompt": "p2", "setup": "fail.sh", "checks": [{"name": "c", "type": "regex", "pattern": "Port Amsel"}]}
]}`)
		s2.writePlan("plan.json", planFor("evals/geo.json", "replay"))
		r2, res2 := runConfirmed(t, s2, plan2)
		if res2.exit != 3 {
			t.Fatalf("run: exit %d\n%s", res2.exit, res2.stdout)
		}
		env2, shown2 := s2.runJSON("show", r2.Batch)
		if shown2.exit != 0 || !env2.OK {
			t.Fatalf("show all-setup-errors: exit %d\n%s", shown2.exit, shown2.stdout)
		}
		if plain2 := s2.run("show", r2.Batch); plain2.exit != 0 || !strings.Contains(plain2.stdout, "2 setup errors") {
			t.Fatalf("plain show all-setup-errors: %s", plain2.stdout)
		}
	})
}

func TestMultiTargetSetupAndAttemptSequencingAndValidation(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name         string
		firstScript  string
		wantExit     int
		wantAttempts []*int
		wantLaunches int
	}{
		{"case 1 fails setup across two targets", "echo fail-one\nexit 4\n", 3, []*int{nil, new(1), nil, new(2)}, 2},
		{"all trials succeed across two targets (control)", "echo ok-one\n", 0, []*int{new(1), new(2), new(3), new(4)}, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := newSandbox(t)
			replayA := s.newReplayAdapter("replay-a", answerEventsFor("replay-model-a", "low", "Port Amsel"), "", 0)
			replayA.register("replay-a")
			replayB := s.newReplayAdapter("replay-b", answerEventsFor("replay-model-b", "low", "Port Amsel"), "", 0)
			replayB.register("replay-b")
			s.writeFile("evals/first.sh", tc.firstScript, 0o600)
			s.writeSuite("evals/geo.json", `{"version": 1, "evals": [
  {"id": 7, "prompt": "Say Port Amsel.", "setup": "first.sh", "checks": [{"name": "c", "type": "regex", "pattern": "Port Amsel"}]},
  {"id": 8, "prompt": "Say Port Amsel.", "checks": [{"name": "c", "type": "regex", "pattern": "Port Amsel"}]}
]}`)
			planPath := s.writePlan("plan.json", `{
  "version": 1,
  "suites": {"geo": {"file": "evals/geo.json", "format": "evalspan"}},
  "targets": {
    "a": {"adapter": "replay-a", "model": "replay-model-a"},
    "b": {"adapter": "replay-b", "model": "replay-model-b"}
  }
}`)

			r, res := runConfirmed(t, s, planPath)
			if res.exit != tc.wantExit || replayA.runs()+replayB.runs() != tc.wantLaunches {
				t.Fatalf("exit %d, runs %d+%d\n%s", res.exit, replayA.runs(), replayB.runs(), res.stdout)
			}
			if len(r.Evaluations) != 2 || len(r.Evaluations[0].Trials) != 2 || len(r.Evaluations[1].Trials) != 2 {
				t.Fatalf("evaluations = %+v", r.Evaluations)
			}
			allTrials := append(append([]resultTrial{}, r.Evaluations[0].Trials...), r.Evaluations[1].Trials...)
			for i, tr := range allTrials {
				if tr.Setup != i+1 {
					t.Errorf("trial[%d].Setup = %d, want %d", i, tr.Setup, i+1)
				}
				assertAttemptPtr(t, "trial.Attempt", tr.Attempt, tc.wantAttempts[i])
			}

			setups := readJSONLines[setupLogRecord](t, filepath.Join(r.Folder, "setups.jsonl"))
			if len(setups) != 8 {
				t.Fatalf("setups.jsonl = %+v", setups)
			}
			launches := readJSONLines[launchLogRecord](t, filepath.Join(r.Folder, "launches.jsonl"))
			if len(launches) != 2*tc.wantLaunches {
				t.Fatalf("launches.jsonl = %+v", launches)
			}
			grades := readJSONLines[gradeLogRecord](t, filepath.Join(r.Folder, "grades.jsonl"))
			if len(grades) != 4 {
				t.Fatalf("grades.jsonl = %+v", grades)
			}
			for i, want := range tc.wantAttempts {
				assertAttemptPtr(t, "grades.Attempt", grades[i].Attempt, want)
			}
			if tc.wantLaunches == 2 {
				if launches[0].Setup != 2 || launches[0].Attempt != 1 || launches[2].Setup != 4 || launches[2].Attempt != 2 {
					t.Errorf("launches.jsonl = %+v", launches)
				}
				if _, err := os.Lstat(filepath.Join(r.Folder, "attempts/3")); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("unexpected attempts/3: %v", err)
				}
			}
			for _, present := range []string{"setups/1/setup-output", "setups/3/setup-output"} {
				if _, err := os.Stat(filepath.Join(r.Folder, present)); err != nil {
					t.Errorf("%s missing: %v", present, err)
				}
			}
			for _, absent := range []string{"setups/2", "setups/4"} {
				if _, err := os.Lstat(filepath.Join(r.Folder, absent)); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("unexpected %s: %v", absent, err)
				}
			}

			env, shown := s.runJSON("show", r.Batch)
			if shown.exit != 0 || !env.OK {
				t.Fatalf("show multi-target: exit %d\n%s", shown.exit, shown.stdout)
			}
			if plain := s.run("show", r.Batch); plain.exit != 0 {
				t.Fatalf("plain show multi-target: exit %d\n%s", plain.exit, plain.stdout)
			}
			assertPrivateTree(t, s.env["EVALSPAN_HOME"])

			if tc.wantLaunches != 2 {
				return
			}
			writeDoc := savedResultWriter(t, r.Folder)
			evalTrials := func(doc map[string]any, idx int) []any {
				return doc["evaluations"].([]any)[idx].(map[string]any)["trials"].([]any)
			}
			for _, mut := range []struct {
				name   string
				mutate func(map[string]any)
			}{
				{"second evaluation setup resets to 1", func(doc map[string]any) {
					evalTrials(doc, 1)[0].(map[string]any)["setup"] = 1
					evalTrials(doc, 1)[1].(map[string]any)["setup"] = 2
				}},
				{"second evaluation attempt resets to 1", func(doc map[string]any) {
					evalTrials(doc, 1)[1].(map[string]any)["attempt"] = 1
				}},
				{"setup error with zero attempt", func(doc map[string]any) {
					evalTrials(doc, 0)[0].(map[string]any)["attempt"] = 0
				}},
				{"setup error with adapterFailed true", func(doc map[string]any) {
					evalTrials(doc, 0)[0].(map[string]any)["adapterFailed"] = true
				}},
			} {
				t.Run(mut.name, func(t *testing.T) {
					writeDoc(mut.mutate)
					env, shown := s.runJSON("show", r.Batch)
					expectError(t, env, shown, 6, "batch_unreadable")
				})
			}
			writeDoc(func(map[string]any) {})
			if env, shown := s.runJSON("show", r.Batch); shown.exit != 0 || !env.OK {
				t.Fatalf("restored multi-target batch rejected: %s", shown.stdout)
			}
		})
	}
}

func TestSetupStorageTamperingStopsTheBatch(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name       string
		script     func(batches, decoy string) string
		wantExit   int
		wantSubstr string
		wantRuns   int
	}{
		{
			name: "hard-linked setups.jsonl",
			script: func(batches, decoy string) string {
				return "set -e\nb=$(echo " + shellQuote(batches) + "/b-*)\nrm \"$b/setups.jsonl\"\nln " + shellQuote(decoy) + " \"$b/setups.jsonl\"\n"
			},
			wantExit:   6,
			wantSubstr: "hard link",
			wantRuns:   0,
		},
		{
			name: "obstructed setups directory",
			script: func(batches, _ string) string {
				return "set -e\nb=$(echo " + shellQuote(batches) + "/b-*)\ntouch \"$b/setups\"\n"
			},
			wantExit:   6,
			wantSubstr: "setups",
			wantRuns:   0,
		},
		{
			name: "pre-created attempts/1 directory",
			script: func(batches, _ string) string {
				return "set -e\nb=$(echo " + shellQuote(batches) + "/b-*)\nmkdir -p \"$b/attempts/1\"\n"
			},
			wantExit:   6,
			wantSubstr: "attempts/1",
			wantRuns:   0,
		},
		{
			name: "untampered batch folder (control)",
			script: func(_, _ string) string {
				return "true\n"
			},
			wantExit: 0,
			wantRuns: 1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s, replay, planPath := workspaceSetup(t)
			decoy := s.writeFile("decoy.txt", "decoy\n", 0o600)
			batches := filepath.Join(s.env["EVALSPAN_HOME"], "batches")
			s.writeFile("evals/setup.sh", tc.script(batches, decoy), 0o600)
			s.writeSuite("evals/geo.json", suiteWith(`"setup": "setup.sh",`, ""))
			s.writePlan("plan.json", planFor("evals/geo.json", "replay"))

			res := s.runAnswering("y\n", "--json", "1", "run", planPath)
			env := parseEnvelope(t, res.commandOutput)
			if replay.runs() != tc.wantRuns {
				t.Errorf("replay runs = %d, want %d", replay.runs(), tc.wantRuns)
			}
			if tc.wantExit == 6 {
				expectError(t, env, res.commandOutput, 6, "batch_unwritable")
				if !strings.Contains(env.Error.Message, tc.wantSubstr) {
					t.Errorf("error %q missing %q", env.Error.Message, tc.wantSubstr)
				}
				return
			}
			if res.exit != 0 || !env.OK {
				t.Fatalf("control: exit %d\n%s", res.exit, res.stdout)
			}
			assertPrivateTree(t, s.env["EVALSPAN_HOME"])
		})
	}
}
