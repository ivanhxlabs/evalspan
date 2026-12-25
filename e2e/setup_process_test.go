package e2e

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRecursiveGlobsFinishOnDeepNonmatches(t *testing.T) {
	t.Parallel()
	prefix := strings.Repeat("**/", 32)
	checks := fmt.Sprintf(`{"name":"match","type":"file_exists","path":"%sreport.md"},
		{"name":"miss","type":"file_exists","path":"%sother.md"}`, prefix, prefix)
	trial := runWithWrites(t, "", checks, map[string]string{strings.Repeat("dir/", 32) + "report.md": "done"})
	if trial.Findings[0].Outcome != "passed" || trial.Findings[1].Outcome != "failed" {
		t.Errorf("unexpected findings: %+v", trial.Findings)
	}
}

func TestInputCopyFailureBeforeSetup(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name                        string
		remove, interrupt, obstruct bool
	}{
		{"interrupted with missing input", true, true, false},
		{"missing input", true, false, false},
		{"missing input and obstructed output", true, false, true},
		{"unchanged inputs (control)", false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, replay, planPath := workspaceSetup(t)
			s.env["TMPDIR"] = neutralTemp(t)
			for i := range 512 {
				s.writeFile(fmt.Sprintf("evals/copy/%03d", i), "data", 0o600)
			}
			batches := filepath.Join(s.env["EVALSPAN_HOME"], "batches")
			first := "set -e\n"
			if tc.remove {
				first += "rm " + shellQuote(filepath.Join(s.dir, "evals/other.txt")) + "\n"
			}
			if tc.obstruct {
				first += "cd " + shellQuote(batches) + "/b-*\nmkdir -p setups/2\n"
			}
			s.writeFile("evals/first.sh", first, 0o600)
			s.writeFile("evals/second.sh", "echo prepared\n", 0o600)
			s.writeSuite("evals/geo.json", `{"version":1,"evals":[
  {"id":7,"prompt":"p1","setup":"first.sh","checks":[{"name":"c","type":"regex","pattern":"Port Amsel"}]},
  {"id":8,"prompt":"p2","files":["copy","other.txt"],"setup":"second.sh","checks":[{"name":"c","type":"regex","pattern":"Port Amsel"}]}
]}`)
			s.writePlan("plan.json", planFor("evals/geo.json", "replay"))
			res := s.answerProgram("y\n", func(ctx context.Context, owner *os.Process) error {
				if !tc.interrupt {
					return nil
				}
				for ctx.Err() == nil {
					copied, err := filepath.Glob(filepath.Join(s.env["TMPDIR"], "*", "work/copy/000"))
					if err != nil {
						return err
					}
					if len(copied) == 1 {
						return owner.Signal(os.Interrupt)
					}
					time.Sleep(time.Millisecond)
				}
				return ctx.Err()
			}, evalspanBin, "--json", "1", "run", planPath)
			folders, err := filepath.Glob(filepath.Join(batches, "b-*"))
			if err != nil || len(folders) != 1 {
				t.Fatalf("batches = %v, %v", folders, err)
			}
			folder := folders[0]
			setups := readJSONLines[setupLogRecord](t, filepath.Join(folder, "setups.jsonl"))
			if len(setups) < 3 || setups[2].Setup != 2 || setups[2].Phase != "starting" {
				t.Fatalf("second setup never started: %+v", setups)
			}
			launches := readJSONLines[launchLogRecord](t, filepath.Join(folder, "launches.jsonl"))
			if len(launches) != 2*replay.runs() {
				t.Fatalf("launches=%+v runs=%d", launches, replay.runs())
			}
			if tc.interrupt || tc.obstruct {
				code := "batch_interrupted"
				if tc.obstruct {
					code = "batch_unwritable"
				}
				expectError(t, parseEnvelope(t, res.commandOutput), res.commandOutput, 6, code)
				grades := readJSONLines[gradeLogRecord](t, filepath.Join(folder, "grades.jsonl"))
				if len(setups) != 3 || len(grades) != 1 || replay.runs() != 1 {
					t.Fatalf("setups=%+v grades=%+v launches=%d", setups, grades, replay.runs())
				}
				return
			}
			r := decodeResult(t, res.stdout)
			if len(setups) != 4 || setups[3].Phase != "finished" || len(r.Evaluations) != 1 || len(r.Evaluations[0].Trials) != 2 {
				t.Fatalf("setups=%+v result=%s", setups, res.stdout)
			}
			second := r.Evaluations[0].Trials[1]
			wantOutput := "prepared\n"
			if tc.remove {
				assertAttempt(t, "second.Attempt", second.Attempt, nil)
				wantOutput = ""
				if res.exit != 3 || second.Status != "setup error" || !strings.Contains(second.Problem, "other.txt") || replay.runs() != 1 {
					t.Fatalf("missing input: exit %d, runs %d, trial %+v", res.exit, replay.runs(), second)
				}
			} else if res.exit != 0 || second.Status != "completed" || replay.runs() != 2 {
				t.Fatalf("control: exit %d, runs %d, trial %+v", res.exit, replay.runs(), second)
			}
			output, err := os.ReadFile(filepath.Join(folder, "setups/2/setup-output"))
			if err != nil || string(output) != wantOutput {
				t.Fatalf("setup output = %q, %v; want %q", output, err, wantOutput)
			}
			assertPrivateTree(t, folder)
		})
	}
}

func TestSetupGroupStopsWhenBashExitsOrTheOwnerIsInterrupted(t *testing.T) {
	t.Parallel()
	for _, signal := range []string{"", "INT", "TERM", "HUP"} {
		t.Run("signal-"+signal, func(t *testing.T) {
			t.Parallel()
			s, replay, planPath := workspaceSetup(t)
			late := filepath.Join(s.dir, "late")
			started := filepath.Join(s.dir, "started")
			script := fmt.Sprintf(`printf '%%s' "$TMPDIR" > %q
(sleep 0.4; touch %q) &
`, started, late)
			if signal != "" {
				script += fmt.Sprintf("kill -%s \"$PPID\"\n/bin/sh -c 'sleep 0.4; touch \"$1\"' helper %q\n", signal, late)
			}
			s.writeFile("evals/setup.sh", script, 0o600)
			s.writeSuite("evals/geo.json", suiteWith(`"setup":"setup.sh",`, ""))
			s.writePlan("plan.json", planFor("evals/geo.json", "replay"))
			res := s.runAnswering("y\n", "--json", "1", "run", planPath)
			if signal != "" {
				expectError(t, parseEnvelope(t, res.commandOutput), res.commandOutput, 6, "batch_interrupted")
				if replay.runs() != 0 {
					t.Fatal("adapter started after interruption")
				}
				batches, err := filepath.Glob(filepath.Join(s.env["EVALSPAN_HOME"], "batches", "b-*"))
				if err != nil || len(batches) != 1 {
					t.Fatalf("batches = %v, %v", batches, err)
				}
				setups := readJSONLines[setupLogRecord](t, filepath.Join(batches[0], "setups.jsonl"))
				if len(setups) != 1 || setups[0].Setup != 1 || setups[0].Phase != "starting" {
					t.Errorf("interrupted setups.jsonl = %+v, want single starting record", setups)
				}
				launches := readJSONLines[launchLogRecord](t, filepath.Join(batches[0], "launches.jsonl"))
				if len(launches) != 0 {
					t.Errorf("interrupted launches.jsonl = %+v, want empty", launches)
				}
				if _, err := os.Lstat(filepath.Join(batches[0], "attempts")); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("attempts folder created after mid-setup interruption: %v", err)
				}
			} else if res.exit != 0 || replay.runs() != 1 {
				t.Fatalf("normal shell exit: %s", res.stdout)
			}
			root, err := os.ReadFile(started)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(string(root)); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("trial folder survived: %v", err)
			}
			time.Sleep(600 * time.Millisecond)
			if _, err := os.Stat(late); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("setup helper survived: %v", err)
			}
		})
	}
}
