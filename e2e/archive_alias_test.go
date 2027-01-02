package e2e

import (
	"os"
	"path/filepath"
	"testing"
)

func aliasCase(name string) string {
	return `schema_version: "1.1"
name: ` + name + `
runs: 1
plugins: []
execution:
  prompt: Capital of Veloria?
graders:
  - name: names-capital
    type: regex
    pattern: Port Amsel
`
}

func TestArchiveCopiesKeepDistinctNamesExact(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newReplayAdapter("replay", answerEvents("Port Amsel"), "", 0)
	replay.register("replay")
	sources := map[string]string{
		"Pack/case.yaml":          aliasCase("pack-upper"),
		"zeta/case.yaml":          aliasCase("zeta"),
		"zeta/graders/Format.md":  "---\ntype: regex\npattern: Port\n---\n",
		"zeta/graders/spacing.md": "---\ntype: regex\npattern: Amsel\n---\n",
	}
	for rel, content := range sources {
		s.writeFile(filepath.Join("suite", rel), content, 0o600)
	}
	planPath := s.writePlan("alias.json", pluginEvalsPlan("suite"))

	ran := s.runAnswering("y\n", "--json", "1", "run", planPath)
	if ran.exit != 0 {
		t.Fatalf("run: exit %d\n%s%s", ran.exit, ran.stdout, ran.stderr)
	}
	if got := replay.runs(); got != 2 {
		t.Errorf("replay runs = %d, want 2", got)
	}
	checkArchivedSources(t, parseEnvelope(t, ran.commandOutput), sources)
}

func checkArchivedSources(t *testing.T, env envelope, sources map[string]string) {
	t.Helper()
	var runData struct {
		Folder string `json:"folder"`
	}
	decodeData(t, env, &runData)
	for rel, content := range sources {
		got, err := os.ReadFile(filepath.Join(runData.Folder, "cases", "pe", filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != content {
			t.Errorf("batch copy of %s = %q, want %q", rel, got, content)
		}
	}
}
