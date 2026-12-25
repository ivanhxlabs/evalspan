package e2e

import (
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
