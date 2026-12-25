package e2e

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestAnOversizedCopyThatCantBeRemovedStopsTheBatch(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newReplayAdapter("replay", answerEvents("Port Amsel"), "", 0)
	replay.recordWorkspace(answerEvents("Port Amsel"), map[string]string{"bytes:big.bin": strconv.Itoa(changedFileLimit + 1)})
	batches := filepath.Join(s.env["EVALSPAN_HOME"], "batches")
	cmd := replay.command()
	quoted := make([]string, len(cmd))
	for i, part := range cmd {
		quoted[i] = shellQuote(part)
	}
	wrapper := s.writeFile("adapter-wrap.sh", "#!/bin/sh\nset -e\nif [ \"$1\" = run ]; then\n  cd "+shellQuote(batches)+"/*/attempts/1 && mkdir changed-files && chmod +a 'group:everyone deny delete_child' changed-files\nfi\nexec "+strings.Join(quoted, " ")+" \"$@\"\n", 0o700)
	if env, res := s.runJSON("adapter", "register", "replay", wrapper); res.exit != 0 || !env.OK {
		t.Fatalf("register wrapper: %s%s", res.stdout, res.stderr)
	}
	s.writeFile("evals/fixtures/notes.txt", "north\n", 0o600)
	s.writeSuite("evals/geo.json", suiteWith("", ""))
	plan := s.writePlan("plan.json", planFor("evals/geo.json", "replay"))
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
