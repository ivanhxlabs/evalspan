package e2e

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func TestAnOversizedCopyThatCantBeRemovedStopsTheBatch(t *testing.T) {
	t.Parallel()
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
