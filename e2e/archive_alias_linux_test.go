package e2e

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestArchiveCopiesRespectDestinationCaseSensitivity(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		files map[string]string
	}{
		{"case folders", map[string]string{
			"Pack/case.yaml": aliasCase("pack-upper"),
			"pack/case.yaml": aliasCase("pack-lower"),
		}},
		{"check files", map[string]string{
			"case.yaml":         aliasCase("graded"),
			"graders/Format.md": "---\ntype: regex\npattern: Port\n---\n",
			"graders/format.md": "---\ntype: regex\npattern: Amsel\n---\n",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSandbox(t)
			replay := s.newReplayAdapter("replay", answerEvents("Port Amsel"), "", 0)
			replay.register("replay")
			suite, err := os.MkdirTemp("/tmp", "archive-sources-*")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := os.RemoveAll(suite); err != nil {
					t.Error(err)
				}
			})
			if err := os.Symlink(suite, filepath.Join(s.dir, "suite")); err != nil {
				t.Fatal(err)
			}
			for rel, content := range tc.files {
				s.writeFile("suite/"+rel, content, 0o600)
			}
			for rel, content := range tc.files {
				if got, err := os.ReadFile(filepath.Join(suite, rel)); err != nil || string(got) != content {
					t.Fatalf("need distinct source files for %s: %v", rel, err)
				}
			}
			s.writeFile("Probe", "", 0o600)
			_, err = os.Stat(filepath.Join(s.dir, "probe"))
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				t.Fatal(err)
			}
			insensitive := err == nil
			planPath := s.writePlan("alias.json", pluginEvalsPlan("suite"))
			ran := s.runAnswering("y\n", "--json", "1", "run", planPath)
			env := parseEnvelope(t, ran.commandOutput)
			if insensitive {
				expectError(t, env, ran.commandOutput, 6, "batch_unwritable")
				if !strings.Contains(env.Error.Message, "archiving suite") || replay.runs() != 0 {
					t.Fatalf("collision: %s, runs %d", env.Error.Message, replay.runs())
				}
				return
			}
			if ran.exit != 0 || replay.runs() == 0 {
				t.Fatalf("distinct destinations: %s%s", ran.stdout, ran.stderr)
			}
			checkArchivedSources(t, env, tc.files)
		})
	}
}
