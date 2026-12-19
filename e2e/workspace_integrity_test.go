package e2e

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAReplacedTrialRootIsNotCleanedThroughALink(t *testing.T) {
	t.Parallel()
	s, replay, planPath := workspaceSetup(t)
	outside := filepath.Join(s.dir, "outside")
	child := filepath.Join(outside, "child")
	if err := os.MkdirAll(child, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{outside, child} {
		if err := os.Chmod(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	marker := filepath.Join(s.dir, "root-path")
	s.writeFile("evals/setup.sh", fmt.Sprintf(`set -e
printf '%%s' "$TMPDIR" > %q
mv "$TMPDIR" %q
ln -s %q "$TMPDIR"
exit 9
`, marker, filepath.Join(s.dir, "moved"), outside), 0o600)
	s.writeSuite("evals/geo.json", suiteWith(`"setup":"setup.sh",`, ""))
	s.writePlan("plan.json", planFor("evals/geo.json", "replay"))
	res := s.runAnswering("y\n", "--json", "1", "run", planPath)
	path, err := os.ReadFile(marker)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(string(path)); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	env := parseEnvelope(t, res.commandOutput)
	expectError(t, env, res.commandOutput, 6, "batch_unwritable")
	if !strings.Contains(env.Error.Message, "setup.sh") || !strings.Contains(env.Error.Message, string(path)) || replay.runs() != 0 {
		t.Errorf("expected both setup and cleanup failures, no launch: %s", res.stdout)
	}
	for _, dir := range []string{outside, child} {
		if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0o755 {
			t.Errorf("cleanup touched %q: %v, %v", dir, info, err)
		}
	}

	s.writeFile("evals/setup.sh", fmt.Sprintf("printf '%%s' \"$TMPDIR\" > %s\n", shellQuote(marker)), 0o600)
	r, res2 := runConfirmed(t, s, planPath)
	path, err = os.ReadFile(marker)
	if err != nil {
		t.Fatal(err)
	}
	if res2.exit != 0 || r.onlyTrial(t).Status != "completed" {
		t.Fatalf("intact root: exit %d, %s", res2.exit, res2.stdout)
	}
	if _, err := os.Lstat(string(path)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("intact trial root %q wasn't cleaned up: %v", path, err)
	}
}

func TestWorkspaceReplacementCannotDecideFileChecks(t *testing.T) {
	t.Parallel()
	s, replay, planPath := workspaceSetup(t)
	s.writeFile("outside/marker", "external-marker", 0o600)
	replay.setRunWith(answerEvents("Port Amsel"), map[string]any{"replaceWorkspaceWithLinkTo": filepath.Join(s.dir, "outside")})
	s.writeSuite("evals/geo.json", suiteWith("", `{"name":"none","type":"file_exists","path":"x","exists":false},
		{"name":"file","type":"regex","pattern":"external-marker","target":{"source":"file","path":"marker"}}`))
	s.writePlan("plan.json", planFor("evals/geo.json", "replay"))
	r, res := runConfirmed(t, s, planPath)
	if res.exit != 3 || r.Counts["graderErrors"] != 2 || strings.Contains(res.stdout, `"seen":"external-marker`) {
		t.Fatalf("replaced workspace: %s", res.stdout)
	}
	replay.setRun(answerEvents("Port Amsel"), "", 0)
	r, res = runConfirmed(t, s, planPath)
	if res.exit != 1 || r.Counts["failed"] != 1 || r.Counts["passed"] != 1 {
		t.Fatalf("unmodified workspace: %s", res.stdout)
	}
}

func TestInSuiteLinksStageAtTheirOriginalNames(t *testing.T) {
	t.Parallel()
	s, replay, planPath := workspaceSetup(t)
	record := replay.recordWorkspace(answerEvents("Port Amsel"), nil)
	for name, target := range map[string]string{
		"relative": "other.txt", "absolute": filepath.Join(s.dir, "evals/other.txt"),
		"directory": filepath.Join(s.dir, "evals/fixtures/deep"),
	} {
		if err := os.Symlink(target, filepath.Join(s.dir, "evals", name)); err != nil {
			t.Fatal(err)
		}
	}
	s.writeSuite("evals/geo.json", suiteWith(`"files":["relative","absolute","directory"],`, ""))
	s.writePlan("plan.json", planFor("evals/geo.json", "replay"))
	_, res := runConfirmed(t, s, planPath)
	if res.exit != 0 {
		t.Fatal(res.stdout)
	}
	files := readWorkspaceRecord(t, record).Files
	if files["relative"] != "other\n" || files["absolute"] != "other\n" || files["directory/map.txt"] != "north\n" {
		t.Errorf("unexpected staging: %v", files)
	}

	outside := s.writeFile("outside.txt", "invented outside\n", 0o600)
	if err := os.Symlink(outside, filepath.Join(s.dir, "evals", "outward")); err != nil {
		t.Fatal(err)
	}
	s.writeSuite("evals/geo.json", suiteWith(`"files":["relative","outward"],`, ""))
	runs := replay.runs()
	env, out := s.runJSON("preview", planPath)
	expectError(t, env, out, 2, "case_invalid")
	if !strings.Contains(env.Error.Message, "outward") {
		t.Errorf("message doesn't name the outward link: %q", env.Error.Message)
	}
	confirmed := s.runAnswering("y\n", "--json", "1", "run", planPath)
	if confirmed.exit != 2 || replay.runs() != runs {
		t.Errorf("outward link: exit %d, runs %d -> %d", confirmed.exit, runs, replay.runs())
	}
}

func TestWorkspaceRecorderIgnoresLinksAndPipes(t *testing.T) {
	t.Parallel()
	s, replay, planPath := workspaceSetup(t)
	record := replay.recordWorkspace(answerEvents("Port Amsel"), nil)
	outside := s.writeFile("outside", "external-marker", 0o600)
	s.writeFile("evals/setup.sh", fmt.Sprintf("set -e\nln -s %q link\nmkfifo pipe\necho safe > regular\n", outside), 0o600)
	s.writeSuite("evals/geo.json", suiteWith(`"setup":"setup.sh",`, ""))
	s.writePlan("plan.json", planFor("evals/geo.json", "replay"))
	_, res := runConfirmed(t, s, planPath)
	if files := readWorkspaceRecord(t, record).Files; res.exit != 0 || len(files) != 1 || files["regular"] != "safe\n" {
		t.Errorf("unexpected recording: %v, %s", files, res.stdout)
	}
}

func TestWorkspaceChecksTheResolvedTemporaryBase(t *testing.T) {
	t.Parallel()
	s, replay, planPath := workspaceSetup(t)
	record := replay.recordWorkspace(answerEvents("Port Amsel"), nil)
	base := filepath.Join(s.dir, "eval-hidden")
	if err := os.Mkdir(base, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(s.dir, "neutral")
	if err := os.Symlink(base, link); err != nil {
		t.Fatal(err)
	}
	s.env["TMPDIR"] = link
	s.writeSuite("evals/geo.json", suiteWith("", ""))
	s.writePlan("plan.json", planFor("evals/geo.json", "replay"))
	_, res := runConfirmed(t, s, planPath)
	if got := readWorkspaceRecord(t, record).Workspace; res.exit != 0 || strings.Contains(got, "eval-hidden") {
		t.Errorf("workspace %q, %s", got, res.stdout)
	}
	if err := os.Remove(base); err != nil {
		t.Fatal(err)
	}
	r, res := runConfirmed(t, s, planPath)
	if res.exit != 3 || r.onlyTrial(t).Status != "setup error" || replay.runs() != 1 {
		t.Fatalf("unresolvable TMPDIR: %s", res.stdout)
	}
}

func TestDestinationAliasesFollowTheWorkspaceVolume(t *testing.T) {
	t.Parallel()
	s, _, planPath := workspaceSetup(t)
	s.env["TMPDIR"] = s.dir
	s.writeFile("Docs", "probe", 0o600)
	_, err := os.Stat(filepath.Join(s.dir, "docs"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	insensitive := err == nil
	s.writeSuite("evals/geo.json", suiteWith(`"files":["fixtures/deep","other.txt"],`, ""))
	for _, dest := range []string{"docs", "docs/second", "another/second"} {
		plan := strings.Replace(planFor("evals/geo.json", "replay"), `"file": "evals/geo.json"`, `"file":"evals/geo.json","destinations":{"fixtures/deep":"Docs","other.txt":"`+dest+`"}`, 1)
		s.writePlan("plan.json", plan)
		if insensitive && dest != "another/second" {
			env, res := s.runJSON("preview", planPath)
			expectError(t, env, res, 2, "plan_invalid")
		} else {
			mustPreview(t, s, planPath)
		}
	}
}

func TestProtectedFilesCannotBeInputsThroughHardLinks(t *testing.T) {
	t.Parallel()
	for _, source := range []string{"plan.json", "evals/geo.json"} {
		for _, input := range []string{"fixtures/deep/link", "fixtures"} {
			t.Run(source+" in "+input, func(t *testing.T) {
				t.Parallel()
				s, _, planPath := workspaceSetup(t)
				s.writeSuite("evals/geo.json", suiteWith(`"files":["`+input+`"],`, ""))
				s.writePlan("plan.json", planFor("evals/geo.json", "replay"))
				link := filepath.Join(s.dir, "evals/fixtures/deep/link")
				if err := os.Link(filepath.Join(s.dir, source), link); err != nil {
					t.Fatal(err)
				}
				env, res := s.runJSON("preview", planPath)
				expectError(t, env, res, 2, "plan_invalid")
				if err := os.Remove(link); err != nil {
					t.Fatal(err)
				}
				s.writeFile("evals/fixtures/deep/link", "ordinary", 0o600)
				mustPreview(t, s, planPath)
			})
		}
	}
}
