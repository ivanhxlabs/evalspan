package e2e

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestPiAccessEvidence(t *testing.T) {
	t.Parallel()
	const large = `awk 'BEGIN {s="x";for(i=0;i<16;i++)s=s s;for(i=0;i<1025;i++)print "{\"type\":\"message_update\",\"delta\":\"" s "\"}"}'
`
	const start = `echo '{"type":"tool_execution_start","toolCallId":"r","toolName":"read","args":{"path":"note"}}'` + "\n"
	const end = `echo '{"type":"tool_execution_end","toolCallId":"r","toolName":"read","result":{"content":[{"type":"text","text":"ok"}]},"isError":false}'` + "\n"
	const result = `echo '{"type":"message_end","message":{"role":"toolResult","toolCallId":"r","toolName":"read","content":"ok","isError":false}}'` + "\n"
	for _, tc := range []struct{ name, stream, status string }{
		{"large named read", large + `printf '{"type":"tool_execution_start","toolCallId":"r","toolName":"read","args":{"path":"%s/geo.json"}}\n' "${log%/*}"` + "\n" + end, "set aside"},
		{"large ordinary read", large + start + end, "completed"},
		{"valid status", start + end + result, "completed"},
		{"missing status", start + strings.Replace(end, `,"isError":false`, "", 1), "incomplete"},
		{"null status", start + strings.Replace(end, `false`, `null`, 1), "incomplete"},
		{"missing message status", start + strings.Replace(result, `,"isError":false`, "", 1), "incomplete"},
		{"null message status", start + strings.Replace(result, `false`, `null`, 1), "incomplete"},
		{"missing args", strings.Replace(start, `,"args":{"path":"note"}`, "", 1) + end, "incomplete"},
		{"null args", strings.Replace(start, `{"path":"note"}`, `null`, 1) + end, "incomplete"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, plan := offlinePi(t, piOfflineAuth, piOfflineModels, tc.stream+piOfflineStream)
			res := s.runAnswering("y\n", "--json", "1", "run", plan)
			want := 3
			if tc.status == "completed" {
				want = 0
			}
			if res.exit != want {
				t.Fatalf("exit %d, want %d: %s %s", res.exit, want, res.stdout, res.stderr)
			}
			id, _, trials := decodeProtectedResult(t, res.stdout)
			if trials[0].Status != tc.status || (len(trials[0].ProtectedReads) != 0) != (tc.status == "set aside") {
				t.Fatalf("want %s, got %+v", tc.status, trials[0])
			}
			if env, out := s.runJSON("show", id); !env.OK || out.exit != 0 {
				t.Fatal(out.stdout)
			}
		})
	}
}

func checkSavedDenial(t *testing.T, s *sandbox, id string) {
	t.Helper()
	if env, out := s.runJSON("show", id); !env.OK || out.exit != 0 {
		t.Fatalf("show with trial-home alias: %s", out.stdout)
	}
	path := filepath.Join(s.env["EVALSPAN_HOME"], "batches", id, "result.json")
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	denials := regexp.MustCompile(`"deniedReads": \[[^\]]*\]`)
	for _, replacement := range []string{`[]`, `["/unrelated"]`} {
		changed := denials.ReplaceAll(original, []byte(`"deniedReads": `+replacement))
		if err := os.WriteFile(path, changed, 0o600); err != nil {
			t.Fatal(err)
		}
		env, out := s.runJSON("show", id)
		expectError(t, env, out, 6, "batch_unreadable")
	}
}

func TestPiPreviewChecksDetectionPaths(t *testing.T) {
	t.Parallel()
	s, _, plan := offlinePi(t, piOfflineAuth, piOfflineModels, piOfflineStream)
	if env, out := s.runJSON("preview", plan); !env.OK || out.exit != 0 {
		t.Fatalf("valid Pi preview failed: %s", out.stdout)
	}
	bad := s.writePlan("bad.json", strings.Replace(piPlan, `{`, `{"policy":{"privateFiles":["home"]},`, 1))
	for _, action := range []string{"preview", "run"} {
		env, out := s.runJSON(action, bad)
		expectError(t, env, out, 2, "denied_path_is_home")
	}
}

func TestAccessClassificationControls(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	a := s.newReplayAdapter("replay", answerEvents("Port Amsel"), "raw", 0)
	a.register("replay")
	s.writeSuite("evals/geo.json", claudeSuite)
	original := s.writeHome(".claude/skills/alpha/SKILL.md", "---\nname: alpha\ndescription: example\n---\nalpha\n")
	private := s.writeHome(".claude/skills/alpha/evals/key", "42")
	other := s.writeHome(".claude/settings.json", "{}")
	s.writeFile("notes/key", "yes", 0o600)
	s.writeFile("notes/sub/file", "note", 0o600)
	link := filepath.Join(s.dir, "alias")
	if err := os.Symlink(filepath.Join(s.dir, "notes/sub"), link); err != nil {
		t.Fatal(err)
	}
	plan := s.writePlan("plan.json", `{"version":1,"suites":{"geo":{"format":"evalspan","file":"evals/geo.json"}},
"targets":{"local":{"adapter":"replay","model":"replay-model-1","skills":{"alpha":{"path":"home/.claude/skills/alpha","files":[]}}}},
"policy":{"privateFiles":["home/.claude/skills/alpha/evals/key","notes/key"]}}`)
	for _, tc := range []struct{ name, tool, field, value, kind string }{
		{"original", "Read", "file_path", original, "skill"},
		{"private inside skill", "Read", "file_path", private, "protected"},
		{"ordinary harness file", "Read", "file_path", other, "sign-in"},
		{"link before parent", "Read", "file_path", link + "/../key", "protected"},
		{"ordinary sibling", "Read", "file_path", link + "/../other", ""},
		{"creation", "Write", "file_path", private, ""},
		{"edit", "Edit", "file_path", private, "protected"},
		{"add patch", "apply_patch", "patch", "*** Add File: " + private, ""},
		{"update patch", "apply_patch", "patch", "*** Update File: " + private, "protected"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := asJSON(map[string]string{tc.field: tc.value})
			tool := `"tool":"` + tc.tool + `","input":` + input
			a.setRun(slices.Insert(answerEvents("Port Amsel"), 2, `{"type":"request","id":"r","agent":"caller",`+tool+`,"equivalent":{`+tool+`}}`), "raw", 0)
			res := s.runAnswering("y\n", "--json", "1", "run", plan)
			if res.exit != 0 && res.exit != 3 {
				t.Fatalf("exit %d: %s %s", res.exit, res.stdout, res.stderr)
			}
			_, _, trials := decodeProtectedResult(t, res.stdout)
			tr := trials[0]
			if tc.kind == "" || tc.kind == "skill" {
				if res.exit != 0 || tr.Status != "completed" || (len(tr.OriginalSkillReads) > 0) != (tc.kind == "skill") {
					t.Fatalf("unexpected classification: %+v", tr)
				}
			} else if res.exit != 3 || len(tr.ProtectedReads) != 1 || tr.ProtectedReads[0].Kind != tc.kind {
				t.Fatalf("want %s, got %+v", tc.kind, tr)
			}
		})
	}
}
