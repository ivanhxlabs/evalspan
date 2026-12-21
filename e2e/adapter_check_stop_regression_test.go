package e2e

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestScriptedHelperCannotEscapeWorkspace(t *testing.T) {
	for _, name := range []string{"../outside", "link"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			workspace := filepath.Join(dir, "workspace")
			if err := os.Mkdir(workspace, 0700); err != nil {
				t.Fatal(err)
			}
			outside := filepath.Join(dir, "outside")
			if name == "link" {
				if err := os.Symlink(outside, filepath.Join(workspace, name)); err != nil {
					t.Fatal(err)
				}
			}
			fixture := filepath.Join(dir, "fixture.json")
			data, _ := json.Marshal(map[string]any{"run": map[string]any{"helper": map[string]any{"file": name}, "events": []any{json.RawMessage(evStart)}}})
			if err := os.WriteFile(fixture, data, 0600); err != nil {
				t.Fatal(err)
			}
			request, _ := json.Marshal(map[string]string{"workspace": workspace, "harnessOutput": filepath.Join(dir, "output")})
			cmd := exec.Command(scriptedAdapterBin, "--fixture", fixture, "run") //nolint:gosec // G204: TestMain built the scripted adapter.
			cmd.Stdin = strings.NewReader(string(request))
			if err := cmd.Run(); err == nil {
				t.Fatal("helper escaped workspace")
			}
			if _, err := os.Stat(outside); !os.IsNotExist(err) {
				t.Fatalf("outside file exists or cannot be inspected: %v", err)
			}
		})
	}
}

func TestAdapterCheckStopRejectsOneWrite(t *testing.T) {
	s := newSandbox(t)
	runs := passingCompatRuns()
	r := runs["check:stop-with-helper"]
	r.Helper = nil
	r.WriteFiles = map[string]string{"startup.txt": "ready"}
	runs["check:stop-with-helper"] = r
	replay := s.newScriptedAdapter("replay", validDescribe)
	replay.writeFixture(buildCompatFixture(validDescribe, runs))
	s.register("replay", replay)
	env, res := s.runJSON("adapter", "check", "replay")
	if !env.OK || res.exit != 1 {
		t.Fatalf("exit %d: %s %s", res.exit, res.stdout, res.stderr)
	}
	var report checkReport
	decodeData(t, env, &report)
	if failed := report.failedIDs(); len(failed) != 1 || failed[0] != "stop-with-helper" {
		t.Fatalf("unexpected failures: %v", failed)
	}
}
