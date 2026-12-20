package e2e

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

const changedFileLimit = 64 << 20

func runChanging(t *testing.T, checks string, writes map[string]string) (resultTrial, string) {
	t.Helper()
	s, replay, planPath := workspaceSetup(t)
	replay.recordWorkspace(answerEvents("Port Amsel"), writes)
	s.writeFile("evals/setup.sh", "printf 'from setup\\n' > prepared.txt\nmkdir -p kept && printf 'kept\\n' > kept/a.txt\n", 0o600)
	s.writeSuite("evals/geo.json", suiteWith(`"files": ["fixtures/notes.txt"], "setup": "setup.sh",`, checks))
	s.writePlan("plan.json", planFor("evals/geo.json", "replay"))
	r, res := runConfirmed(t, s, planPath)
	if res.exit == 2 || res.exit >= 5 {
		t.Fatalf("run: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
	}
	return r.onlyTrial(t), filepath.Join(r.Folder, "attempts/1/changed-files")
}

func expectAbsent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Errorf("%s was saved: %v", path, err)
	}
}

func expectNotSavedProblem(t *testing.T, trial resultTrial, path string) {
	t.Helper()
	if !strings.Contains(trial.Problem, path) || !strings.Contains(trial.Problem, "64 MiB") {
		t.Errorf("problem %q doesn't name %s and the 64 MiB limit", trial.Problem, path)
	}
}

func TestDeletedFilesAreRecorded(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		writes  map[string]string
		deleted string
	}{
		{"removed", map[string]string{"remove:prepared.txt": ""}, `["prepared.txt"]`},
		{"replaced by a link", map[string]string{"remove:prepared.txt": "", "link:prepared.txt": "fixtures/notes.txt"}, `["prepared.txt"]`},
		{"input and folder removed", map[string]string{"remove:fixtures/notes.txt": "", "remove:kept/a.txt": "", "remove:kept": ""}, `["fixtures/notes.txt","kept/a.txt"]`},
		{"left alone", map[string]string{"out/report.md": "done"}, `[]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			trial, saved := runChanging(t, "", tc.writes)
			if trial.Status != "completed" || string(trial.Deleted) != tc.deleted {
				t.Errorf("status %s, deleted %s; want %s", trial.Status, trial.Deleted, tc.deleted)
			}
			if string(trial.NotSaved) != "[]" {
				t.Errorf("notSaved %s", trial.NotSaved)
			}
			expectAbsent(t, filepath.Join(saved, "prepared.txt"))
		})
	}
}

func TestScriptedAdapterRejectsNegativeByteCountsBeforeTruncating(t *testing.T) {
	t.Parallel()
	trial, saved := runChanging(t, "", map[string]string{"bytes:prepared.txt": "-1"})
	if trial.Status != "adapter error" || string(trial.Deleted) != `[]` || string(trial.NotSaved) != `[]` {
		t.Fatalf("expected an adapter error with the original file intact: %+v", trial)
	}
	expectAbsent(t, filepath.Join(saved, "prepared.txt"))

	trial, saved = runChanging(t, "", map[string]string{"bytes:prepared.txt": "0"})
	if trial.Status != "completed" {
		t.Fatal(trial.Problem)
	}
	if info, err := os.Stat(filepath.Join(saved, "prepared.txt")); err != nil || info.Size() != 0 {
		t.Errorf("expected an empty replacement: %v, %v", info, err)
	}
}

func TestOversizedChangedFilesAreNotSaved(t *testing.T) {
	t.Parallel()
	over := strconv.Itoa(changedFileLimit + 1)
	exact := strconv.Itoa(changedFileLimit)
	checks := `{"name": "made", "type": "file_exists", "path": "out/big.bin"}`
	t.Run("new file just over the limit", func(t *testing.T) {
		t.Parallel()
		trial, saved := runChanging(t, checks, map[string]string{"bytes:out/big.bin": over, "bytes:out/exact.bin": exact})
		if string(trial.NotSaved) != `["out/big.bin"]` || string(trial.Created) != `["out/big.bin","out/exact.bin"]` {
			t.Errorf("notSaved %s, created %s", trial.NotSaved, trial.Created)
		}
		expectNotSavedProblem(t, trial, "out/big.bin")
		if strings.Contains(trial.Problem, "exact.bin") {
			t.Errorf("problem %q names the file at the limit", trial.Problem)
		}
		if len(trial.Findings) != 1 || trial.Findings[0].Outcome != "passed" {
			t.Errorf("findings %+v", trial.Findings)
		}
		expectAbsent(t, filepath.Join(saved, "out/big.bin"))
		data, err := os.ReadFile(filepath.Join(saved, "out/exact.bin"))
		if err != nil || len(data) != changedFileLimit || !bytes.Equal(data, make([]byte, changedFileLimit)) {
			t.Errorf("exact file saved with %d bytes, %v", len(data), err)
		}
		if entries, err := os.ReadDir(filepath.Join(saved, "out")); err != nil || len(entries) != 1 {
			t.Errorf("out holds %v, %v; want only exact.bin", entries, err)
		}
	})
	t.Run("rewrite of an existing file over the limit", func(t *testing.T) {
		t.Parallel()
		trial, saved := runChanging(t, "", map[string]string{"bytes:prepared.txt": over})
		if string(trial.NotSaved) != `["prepared.txt"]` || string(trial.Created) != `[]` || string(trial.Deleted) != `[]` {
			t.Errorf("notSaved %s, created %s, deleted %s", trial.NotSaved, trial.Created, trial.Deleted)
		}
		expectNotSavedProblem(t, trial, "prepared.txt")
		expectAbsent(t, filepath.Join(saved, "prepared.txt"))
	})
}

func TestChangeListsAreNullWhenTheWorkspaceCantBeListed(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name                       string
		writes                     map[string]string
		created, deleted, notSaved string
	}{
		{"unreadable folder", map[string]string{"remove:prepared.txt": "", "out/report.md": "done", "unreadable:locked": ""}, "null", "null", "null"},
		{"readable workspace", map[string]string{"remove:prepared.txt": "", "out/report.md": "done"}, `["out/report.md"]`, `["prepared.txt"]`, `[]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			trial, _ := runChanging(t, "", tc.writes)
			if string(trial.Created) != tc.created || string(trial.Deleted) != tc.deleted || string(trial.NotSaved) != tc.notSaved {
				t.Errorf("created %s, deleted %s, notSaved %s; want %s, %s, %s",
					trial.Created, trial.Deleted, trial.NotSaved, tc.created, tc.deleted, tc.notSaved)
			}
		})
	}
}

func changedFilesDir(t *testing.T, s *sandbox) string {
	t.Helper()
	dirs, err := filepath.Glob(filepath.Join(s.env["EVALSPAN_HOME"], "batches/*/attempts/1/changed-files"))
	if err != nil || len(dirs) != 1 {
		t.Fatalf("changed-files folders: %v, %v", dirs, err)
	}
	return dirs[0]
}

func TestFailedChangedFileCopyIsRemoved(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newReplayAdapter("replay", answerEvents("Port Amsel"), "", 0)
	replay.recordWorkspace(answerEvents("Port Amsel"), map[string]string{"bytes:big.bin": "524288"})
	args := append([]string{"adapter", "register", "replay", "/bin/sh", "-c", `ulimit -S -f 2048 && exec "$@"`, "adapter"}, replay.command()...)
	if env, res := s.runJSON(args...); res.exit != 0 || !env.OK {
		t.Fatal(res.stdout, res.stderr)
	}
	s.writeSuite("evals/geo.json", oneCaseSuite)
	plan := s.writePlan("plan.json", planFor("evals/geo.json", "replay"))
	res := s.answerProgram("y\n", nil, "/bin/sh", "-c", `ulimit -S -f 128 && exec "$@"`, "limit", evalspanBin, "--json", "1", "run", plan)
	env := parseEnvelope(t, res.commandOutput)
	expectError(t, env, res.commandOutput, 6, "batch_unwritable")
	if !strings.Contains(env.Error.Message, "big.bin") {
		t.Fatal(res.stdout)
	}
	expectAbsent(t, filepath.Join(changedFilesDir(t, s), "big.bin"))
}

func TestAnOversizedCopyThatCantBeRemovedStopsTheBatch(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "darwin" {
		t.Skip("needs a macOS ACL that permits creation but denies deletion")
	}
	s, replay, plan := workspaceSetup(t)
	replay.recordWorkspace(answerEvents("Port Amsel"), map[string]string{"bytes:big.bin": strconv.Itoa(changedFileLimit + 1)})
	s.writeSuite("evals/geo.json", suiteWith(`"setup":"setup.sh",`, ""))
	s.writePlan("plan.json", planFor("evals/geo.json", "replay"))
	batches := filepath.Join(s.env["EVALSPAN_HOME"], "batches")
	s.writeFile("evals/setup.sh", "cd "+shellQuote(batches)+"/*/attempts/1 && mkdir changed-files && chmod +a 'group:everyone deny delete_child' changed-files\n", 0o600)
	t.Cleanup(func() {
		if res := s.runProgram("/bin/chmod", "-N", changedFilesDir(t, s)); res.exit != 0 {
			t.Errorf("clear ACL: %s", res.stderr)
		}
	})

	res := s.runAnswering("y\n", "--json", "1", "run", plan)
	env := parseEnvelope(t, res.commandOutput)
	expectError(t, env, res.commandOutput, 6, "batch_unwritable")
	if env.Data != nil {
		t.Errorf("a trial result was reported: %s", res.stdout)
	}
	if info, err := os.Stat(filepath.Join(changedFilesDir(t, s), "big.bin")); err != nil || info.Size() != changedFileLimit+1 {
		t.Errorf("expected the oversized copy to reach the removal step: %v, %v", info, err)
	}
}
