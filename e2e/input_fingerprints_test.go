package e2e

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var sha256HexPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

type fingerprintPreview struct {
	Cases []struct {
		Case   string `json:"case"`
		Inputs []struct {
			Entry       string `json:"entry"`
			Source      string `json:"source"`
			Destination string `json:"destination"`
			SHA256      string `json:"sha256"`
		} `json:"inputs"`
		Setup *struct {
			Script  string `json:"script"`
			Path    string `json:"path"`
			SHA256  string `json:"sha256"`
			Runs    string `json:"runs"`
			Seconds int    `json:"timeoutSeconds"`
		} `json:"setup"`
	} `json:"cases"`
}

func sha256Text(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

func previewFingerprints(t *testing.T, s *sandbox, planPath string) (fingerprintPreview, string) {
	t.Helper()
	env, res := s.runJSON("preview", planPath)
	if res.exit != 0 || !env.OK {
		t.Fatalf("preview JSON failed: exit %d stdout=%s stderr=%s", res.exit, res.stdout, res.stderr)
	}
	var data fingerprintPreview
	decodeData(t, env, &data)
	plain := s.run("preview", planPath)
	if plain.exit != 0 {
		t.Fatalf("preview plain failed: exit %d stdout=%s stderr=%s", plain.exit, plain.stdout, plain.stderr)
	}
	return data, plain.stdout
}

func TestPreviewReportsInputAndSetupFingerprints(t *testing.T) {
	t.Parallel()
	s, _, planPath := workspaceSetup(t)
	s.writeFile("evals/fixtures/notes.txt", "alpha notes\n", 0o600)
	s.writeFile("evals/fixtures/deep/map.txt", "north\n", 0o600)
	if err := os.MkdirAll(filepath.Join(s.dir, "evals/fixtures/empty"), 0o700); err != nil {
		t.Fatal(err)
	}
	s.writeFile("evals/setup.sh", "echo native-setup\n", 0o600)
	s.writeSuite("evals/geo.json", suiteWith(`"files":["other.txt","fixtures"],"setup":"setup.sh",`, ""))
	s.writeFile("plugin-cases/one/case.yaml", `schema_version: "1.1"
name: plugin-one
execution:
  prompt: "Say Port Amsel."
context:
  scaffold_script: "scaffold.sh"
graders:
  - name: names-capital
    type: regex
    pattern: "Port Amsel"
`, 0o600)
	s.writeFile("plugin-cases/one/scaffold.sh", "echo plugin-scaffold\n", 0o600)
	s.writePlan("plan.json", `{
  "version": 1,
  "suites": {
    "geo": {"format": "evalspan", "file": "evals/geo.json"},
    "pe": {"format": "plugin-evals", "file": "plugin-cases/one/case.yaml"}
  },
  "targets": {
    "main": {"adapter": "replay", "model": "replay-model-1", "turnLimit": "use-time-limit"}
  }
}`)

	data, plain := previewFingerprints(t, s, planPath)
	if len(data.Cases) != 2 {
		t.Fatalf("got %d cases, want 2", len(data.Cases))
	}
	native := data.Cases[0]
	plugin := data.Cases[1]
	if len(native.Inputs) != 2 || native.Setup == nil || plugin.Setup == nil {
		t.Fatalf("unexpected preview cases: %+v", data.Cases)
	}

	wantSingle := sha256Text("other\n")
	wantNativeSetup := sha256Text("echo native-setup\n")
	wantPluginSetup := sha256Text("echo plugin-scaffold\n")
	if native.Inputs[0].SHA256 != wantSingle {
		t.Errorf("single-file input sha256 = %q, want %q", native.Inputs[0].SHA256, wantSingle)
	}
	folderHash := native.Inputs[1].SHA256
	if !sha256HexPattern.MatchString(folderHash) {
		t.Errorf("folder input sha256 = %q, want 64 lowercase hex", folderHash)
	}
	if native.Setup.SHA256 != wantNativeSetup {
		t.Errorf("native setup sha256 = %q, want %q", native.Setup.SHA256, wantNativeSetup)
	}
	if plugin.Setup.SHA256 != wantPluginSetup {
		t.Errorf("plugin-evals scaffold_script sha256 = %q, want %q", plugin.Setup.SHA256, wantPluginSetup)
	}
	for _, want := range []string{wantSingle, folderHash, wantNativeSetup, wantPluginSetup} {
		if !strings.Contains(plain, want) {
			t.Errorf("plain preview missing sha256 %q:\n%s", want, plain)
		}
	}

	s.writeFile("evals/other.txt", "other-edited\n", 0o600)
	editedSingle, _ := previewFingerprints(t, s, planPath)
	if editedSingle.Cases[0].Inputs[0].SHA256 == wantSingle || editedSingle.Cases[0].Inputs[0].SHA256 != sha256Text("other-edited\n") {
		t.Errorf("editing single file did not update sha256: %q", editedSingle.Cases[0].Inputs[0].SHA256)
	}
	s.writeFile("evals/other.txt", "other\n", 0o600)

	s.writeFile("evals/fixtures/deep/map.txt", "south\n", 0o600)
	editedNested, _ := previewFingerprints(t, s, planPath)
	if editedNested.Cases[0].Inputs[1].SHA256 == folderHash {
		t.Errorf("editing nested file did not change folder sha256 (%q)", folderHash)
	}
	s.writeFile("evals/fixtures/deep/map.txt", "north\n", 0o600)
	restored, _ := previewFingerprints(t, s, planPath)
	if restored.Cases[0].Inputs[1].SHA256 != folderHash {
		t.Errorf("restored folder sha256 = %q, want %q", restored.Cases[0].Inputs[1].SHA256, folderHash)
	}

	extraEmpty := filepath.Join(s.dir, "evals/fixtures/empty2")
	if err := os.Mkdir(extraEmpty, 0o700); err != nil {
		t.Fatal(err)
	}
	withExtraEmpty, _ := previewFingerprints(t, s, planPath)
	if withExtraEmpty.Cases[0].Inputs[1].SHA256 == folderHash {
		t.Errorf("adding empty subfolder did not change folder sha256 (%q)", folderHash)
	}
	if err := os.Remove(extraEmpty); err != nil {
		t.Fatal(err)
	}

	mapPath := filepath.Join(s.dir, "evals/fixtures/deep/map.txt")
	if err := os.Chmod(mapPath, 0o700); err != nil {
		t.Fatal(err)
	}
	withExec, _ := previewFingerprints(t, s, planPath)
	if withExec.Cases[0].Inputs[1].SHA256 == folderHash {
		t.Errorf("enabling owner-exec bit did not change folder sha256 (%q)", folderHash)
	}
	if err := os.Chmod(mapPath, 0o600); err != nil {
		t.Fatal(err)
	}
	backNoExec, _ := previewFingerprints(t, s, planPath)
	if backNoExec.Cases[0].Inputs[1].SHA256 != folderHash {
		t.Errorf("disabling owner-exec bit = %q, want %q", backNoExec.Cases[0].Inputs[1].SHA256, folderHash)
	}

	for _, mode := range []os.FileMode{0o644, 0o655, 0o611} {
		if err := os.Chmod(mapPath, mode); err != nil {
			t.Fatal(err)
		}
		groupOtherChanged, _ := previewFingerprints(t, s, planPath)
		if groupOtherChanged.Cases[0].Inputs[1].SHA256 != folderHash {
			t.Errorf("mode %04o changed folder sha256: got %q, want %q", mode, groupOtherChanged.Cases[0].Inputs[1].SHA256, folderHash)
		}
	}
}

func TestProtectedAndPrivateInputsAndSetupRejectedWithoutReading(t *testing.T) {
	t.Parallel()
	type testCase struct {
		name       string
		kind       string
		target     string
		linkMode   string
		wantCode   string
		wantSubstr string
		unreadable bool
	}
	cases := []testCase{
		{name: "input hardlink to unreadable sign-in", kind: "input", target: "signin", linkMode: "hardlink", wantCode: "plan_invalid", wantSubstr: "must never see", unreadable: true},
		{name: "setup hardlink to unreadable sign-in", kind: "setup", target: "signin", linkMode: "hardlink", wantCode: "plan_invalid", wantSubstr: "sign-in", unreadable: true},
		{name: "input symlink to sign-in", kind: "input", target: "signin", linkMode: "symlink", wantCode: "case_invalid", wantSubstr: "leaves the suite", unreadable: true},
		{name: "setup symlink to sign-in", kind: "setup", target: "signin", linkMode: "symlink", wantCode: "case_invalid", wantSubstr: "leaves the suite", unreadable: true},
		{name: "setup direct to suite file", kind: "setup", target: "suite", linkMode: "direct", wantCode: "plan_invalid", wantSubstr: "must never see"},
		{name: "setup symlink to suite file", kind: "setup", target: "suite", linkMode: "symlink", wantCode: "plan_invalid", wantSubstr: "must never see"},
		{name: "setup hardlink to plan file", kind: "setup", target: "plan", linkMode: "hardlink", wantCode: "plan_invalid", wantSubstr: "must never see"},
		{name: "input direct to unreadable private file", kind: "input", target: "private", linkMode: "direct", wantCode: "case_needs_private_file", wantSubstr: "private", unreadable: true},
		{name: "setup direct to unreadable private file", kind: "setup", target: "private", linkMode: "direct", wantCode: "case_needs_private_file", wantSubstr: "private", unreadable: true},
		{name: "setup hardlink to unreadable private file", kind: "setup", target: "private", linkMode: "hardlink", wantCode: "case_needs_private_file", wantSubstr: "private", unreadable: true},
		{name: "plugin scaffold_script direct to unreadable private file", kind: "plugin_setup", target: "private", linkMode: "direct", wantCode: "case_needs_private_file", wantSubstr: "private", unreadable: true},
		{name: "plugin scaffold_script direct to case.yaml", kind: "plugin_setup", target: "suite", linkMode: "direct", wantCode: "plan_invalid", wantSubstr: "must never see"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s, _, planPath := workspaceSetup(t)
			signInPath := s.writeHome(".claude.json", `{"token":"invented"}`)
			privatePath := s.writeFile("evals/private-answers.txt", "invented-private-answer\n", 0o600)
			if tc.unreadable {
				if err := os.Chmod(signInPath, 0o000); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(privatePath, 0o000); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() {
					_ = os.Chmod(signInPath, 0o600)
					_ = os.Chmod(privatePath, 0o600)
				})
			}

			if tc.kind == "plugin_setup" {
				s.writeFile("plugin-cases/one/case.yaml", `schema_version: "1.1"
name: plugin-one
execution:
  prompt: "Say Port Amsel."
context:
  scaffold_script: "target.sh"
graders:
  - name: names-capital
    type: regex
    pattern: "Port Amsel"
`, 0o600)
				if tc.target == "private" {
					p := s.writeFile("plugin-cases/one/target.sh", "echo private\n", 0o600)
					if err := os.Chmod(p, 0o000); err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() { _ = os.Chmod(p, 0o600) })
					s.writePlan("plan.json", `{
  "version": 1,
  "suites": {"pe": {"format": "plugin-evals", "file": "plugin-cases/one/case.yaml"}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1", "turnLimit": "use-time-limit"}},
  "policy": {"privateFiles": ["plugin-cases/one/target.sh"]}
}`)
				} else {
					s.writeFile("plugin-cases/one/case.yaml", `schema_version: "1.1"
name: plugin-one
execution:
  prompt: "Say Port Amsel."
context:
  scaffold_script: "case.yaml"
graders:
  - name: names-capital
    type: regex
    pattern: "Port Amsel"
`, 0o600)
					s.writePlan("plan.json", `{
  "version": 1,
  "suites": {"pe": {"format": "plugin-evals", "file": "plugin-cases/one/case.yaml"}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1", "turnLimit": "use-time-limit"}}
}`)
				}
				env, res := s.runJSON("preview", planPath)
				expectError(t, env, res, 2, tc.wantCode)
				if strings.Contains(strings.ToLower(env.Error.Message), "permission denied") || !strings.Contains(env.Error.Message, tc.wantSubstr) {
					t.Errorf("unexpected error message %q (want %q and no permission denied)", env.Error.Message, tc.wantSubstr)
				}
				s.writeFile("plugin-cases/one/ok.sh", "echo ok\n", 0o600)
				s.writeFile("plugin-cases/one/case.yaml", `schema_version: "1.1"
name: plugin-one
execution:
  prompt: "Say Port Amsel."
context:
  scaffold_script: "ok.sh"
graders:
  - name: names-capital
    type: regex
    pattern: "Port Amsel"
`, 0o600)
				okData, _ := previewFingerprints(t, s, planPath)
				if okData.Cases[0].Setup == nil || !sha256HexPattern.MatchString(okData.Cases[0].Setup.SHA256) {
					t.Errorf("control plugin setup preview failed: %+v", okData.Cases[0].Setup)
				}
				return
			}

			s.writePlan("plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1"}},
  "policy": {"privateFiles": ["evals/private-answers.txt"]}
}`)
			entry := "candidate-entry"
			candidatePath := filepath.Join(s.dir, "evals", entry)
			switch tc.target {
			case "signin":
				if tc.linkMode == "hardlink" {
					if err := os.Link(signInPath, candidatePath); err != nil {
						t.Fatal(err)
					}
				} else {
					if err := os.Symlink(signInPath, candidatePath); err != nil {
						t.Fatal(err)
					}
				}
			case "suite":
				if tc.linkMode == "direct" {
					entry = "geo.json"
				} else {
					if err := os.Symlink(filepath.Join(s.dir, "evals/geo.json"), candidatePath); err != nil {
						t.Fatal(err)
					}
				}
			case "plan":
				if err := os.Link(planPath, candidatePath); err != nil {
					t.Fatal(err)
				}
			case "private":
				if tc.linkMode == "direct" {
					entry = "private-answers.txt"
				} else {
					if err := os.Link(privatePath, candidatePath); err != nil {
						t.Fatal(err)
					}
				}
			}

			field := `"files":["` + entry + `"],`
			if tc.kind == "setup" {
				field = `"setup":"` + entry + `",`
			}
			s.writeSuite("evals/geo.json", suiteWith(field, ""))

			env, res := s.runJSON("preview", planPath)
			expectError(t, env, res, 2, tc.wantCode)
			if strings.Contains(strings.ToLower(env.Error.Message), "permission denied") || !strings.Contains(env.Error.Message, tc.wantSubstr) {
				t.Errorf("unexpected error message %q (want %q and no permission denied)", env.Error.Message, tc.wantSubstr)
			}

			if tc.kind == "setup" {
				s.writeFile("evals/ok.sh", "echo ok\n", 0o600)
				s.writeSuite("evals/geo.json", suiteWith(`"setup":"ok.sh",`, ""))
			} else {
				s.writeSuite("evals/geo.json", suiteWith(`"files":["other.txt"],`, ""))
			}
			okData, _ := previewFingerprints(t, s, planPath)
			if tc.kind == "setup" && (okData.Cases[0].Setup == nil || !sha256HexPattern.MatchString(okData.Cases[0].Setup.SHA256)) {
				t.Errorf("control setup preview failed: %+v", okData.Cases[0].Setup)
			}
			if tc.kind == "input" && (len(okData.Cases[0].Inputs) != 1 || !sha256HexPattern.MatchString(okData.Cases[0].Inputs[0].SHA256)) {
				t.Errorf("control input preview failed: %+v", okData.Cases[0].Inputs)
			}
		})
	}
}

func TestSameSizeSameMtimePostPreviewEditFailsLaunchAsSetupError(t *testing.T) {
	t.Parallel()
	overwritePreservingMeta := func(rel, newBytes string) string {
		return `set -eu
ref="$TMPDIR/ref-mtime"
cp -p ` + shellQuote(rel) + ` "$ref"
before=$(ls -li ` + shellQuote(rel) + ` | awk '{print $1, $2, $6}')
printf '%s' ` + shellQuote(newBytes) + ` > ` + shellQuote(rel) + `
touch -r "$ref" ` + shellQuote(rel) + `
rm -f "$ref"
after=$(ls -li ` + shellQuote(rel) + ` | awk '{print $1, $2, $6}')
[ "$before" = "$after" ]
`
	}

	t.Run("single-file input", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name, swap, status string
			runs               int
		}{
			{"modified same size and mtime", overwritePreservingMeta("other.txt", "OTHER\n"), "setup error", 1},
			{"unchanged control", "true\n", "completed", 2},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				s, replay, planPath := workspaceSetup(t)
				record := replay.recordWorkspace(answerEvents("Port Amsel"), nil)
				s.writeFile("evals/swap.sh", "cd "+shellQuote(filepath.Join(s.dir, "evals"))+"\n"+tc.swap, 0o600)
				s.writeSuite("evals/geo.json", `{"version": 1, "evals": [
				  {"id": 7, "prompt": "Say Port Amsel.", "setup": "swap.sh", "checks": [{"name": "c", "type": "regex", "pattern": "Port Amsel"}]},
				  {"id": 8, "prompt": "Say Port Amsel.", "files": ["other.txt"], "checks": [{"name": "c", "type": "regex", "pattern": "Port Amsel"}]}
				]}`)
				s.writePlan("plan.json", planFor("evals/geo.json", "replay"))
				r, res := runConfirmed(t, s, planPath)
				trials := r.Evaluations[0].Trials
				if len(trials) != 2 || trials[0].Status != "completed" || trials[1].Status != tc.status || replay.runs() != tc.runs {
					t.Fatalf("exit %d runs %d trials %+v", res.exit, replay.runs(), trials)
				}
				if tc.status == "setup error" {
					if res.exit != 3 || !strings.Contains(trials[1].Problem, "changed after preview") {
						t.Errorf("exit %d problem %q", res.exit, trials[1].Problem)
					}
					if seen := readWorkspaceRecord(t, record); strings.Contains(seen.Files["other.txt"], "OTHER") {
						t.Errorf("tampered file reached workspace: %v", seen.Files)
					}
				} else if res.exit != 0 || readWorkspaceRecord(t, record).Files["other.txt"] != "other\n" {
					t.Errorf("control failed: exit %d files %v", res.exit, readWorkspaceRecord(t, record).Files)
				}
			})
		}
	})

	t.Run("folder input", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name, swap, status string
			runs               int
		}{
			{"modified same size and mtime", overwritePreservingMeta("fixtures/deep/map.txt", "south\n"), "setup error", 1},
			{"unchanged control", "true\n", "completed", 2},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				s, replay, planPath := workspaceSetup(t)
				record := replay.recordWorkspace(answerEvents("Port Amsel"), nil)
				marker := filepath.Join(s.dir, "second-ran")
				s.writeFile("evals/second.sh", "echo ran > "+shellQuote(marker)+"\n", 0o600)
				s.writeFile("evals/swap.sh", "cd "+shellQuote(filepath.Join(s.dir, "evals"))+"\n"+tc.swap, 0o600)
				s.writeSuite("evals/geo.json", `{"version": 1, "evals": [
				  {"id": 7, "prompt": "Say Port Amsel.", "setup": "swap.sh", "checks": [{"name": "c", "type": "regex", "pattern": "Port Amsel"}]},
				  {"id": 8, "prompt": "Say Port Amsel.", "files": ["fixtures"], "setup": "second.sh", "checks": [{"name": "c", "type": "regex", "pattern": "Port Amsel"}]}
				]}`)
				s.writePlan("plan.json", planFor("evals/geo.json", "replay"))
				r, res := runConfirmed(t, s, planPath)
				trials := r.Evaluations[0].Trials
				if len(trials) != 2 || trials[0].Status != "completed" || trials[1].Status != tc.status || replay.runs() != tc.runs {
					t.Fatalf("exit %d runs %d trials %+v", res.exit, replay.runs(), trials)
				}
				_, markerErr := os.Stat(marker)
				if tc.status == "setup error" {
					if res.exit != 3 || !os.IsNotExist(markerErr) || !strings.Contains(trials[1].Problem, "changed after preview") {
						t.Errorf("exit %d markerErr %v problem %q", res.exit, markerErr, trials[1].Problem)
					}
				} else if res.exit != 0 || markerErr != nil || readWorkspaceRecord(t, record).Files["fixtures/deep/map.txt"] != "north\n" {
					t.Errorf("control failed: exit %d markerErr %v files %v", res.exit, markerErr, readWorkspaceRecord(t, record).Files)
				}
			})
		}
	})

	t.Run("setup script", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name   string
			tamper bool
			status string
			runs   int
		}{
			{"modified same size and mtime", true, "setup error", 1},
			{"unchanged control executes from byte 0", false, "completed", 2},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				s, replay, planPath := workspaceSetup(t)
				marker := filepath.Join(s.dir, "setup-marker")
				orig := "printf 'AAA\\n' > " + shellQuote(marker) + "\n"
				edited := "printf 'BBB\\n' > " + shellQuote(marker) + "\n"
				s.writeFile("evals/second.sh", orig, 0o600)
				swap := "true\n"
				if tc.tamper {
					swap = overwritePreservingMeta("second.sh", edited)
				}
				s.writeFile("evals/swap.sh", "cd "+shellQuote(filepath.Join(s.dir, "evals"))+"\n"+swap, 0o600)
				s.writeSuite("evals/geo.json", `{"version": 1, "evals": [
				  {"id": 7, "prompt": "Say Port Amsel.", "setup": "swap.sh", "checks": [{"name": "c", "type": "regex", "pattern": "Port Amsel"}]},
				  {"id": 8, "prompt": "Say Port Amsel.", "setup": "second.sh", "checks": [{"name": "c", "type": "regex", "pattern": "Port Amsel"}]}
				]}`)
				s.writePlan("plan.json", planFor("evals/geo.json", "replay"))
				r, res := runConfirmed(t, s, planPath)
				trials := r.Evaluations[0].Trials
				if len(trials) != 2 || trials[0].Status != "completed" || trials[1].Status != tc.status || replay.runs() != tc.runs {
					t.Fatalf("exit %d runs %d trials %+v", res.exit, replay.runs(), trials)
				}
				got, markerErr := os.ReadFile(marker)
				if tc.tamper {
					if res.exit != 3 || !os.IsNotExist(markerErr) || !strings.Contains(trials[1].Problem, "changed after preview") {
						t.Errorf("exit %d markerErr %v problem %q", res.exit, markerErr, trials[1].Problem)
					}
				} else if res.exit != 0 || markerErr != nil || string(got) != "AAA\n" {
					t.Errorf("control failed: exit %d markerErr %v marker %q", res.exit, markerErr, string(got))
				}
			})
		}
	})
}

func TestSavedPlanRejectsNullOrInvalidInputSetupSHA256(t *testing.T) {
	t.Parallel()
	s, _, planPath := workspaceSetup(t)
	s.writeFile("evals/setup.sh", "echo setup\n", 0o600)
	s.writeSuite("evals/geo.json", suiteWith(`"files":["other.txt"],"setup":"setup.sh",`, ""))
	s.writePlan("plan.json", planFor("evals/geo.json", "replay"))
	r, res := runConfirmed(t, s, planPath)
	if res.exit != 0 {
		t.Fatalf("run failed: exit %d stdout=%s", res.exit, res.stdout)
	}
	evalID := r.Evaluations[0].ID
	savedPlanPath := filepath.Join(r.Folder, "plan.json")
	origBytes, err := os.ReadFile(savedPlanPath)
	if err != nil {
		t.Fatal(err)
	}
	restore := func() {
		if err := os.WriteFile(savedPlanPath, origBytes, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	edit := savedDocumentWriter(t, savedPlanPath)
	badValues := []struct {
		name string
		val  any
	}{
		{"null", nil},
		{"empty", ""},
		{"short", strings.Repeat("a", 63)},
		{"uppercase", strings.Repeat("A", 64)},
		{"non-hex", strings.Repeat("g", 64)},
		{"number", 123},
	}

	for _, target := range []string{"input", "setup"} {
		for _, tc := range badValues {
			t.Run(target+"/"+tc.name, func(t *testing.T) {
				restore()
				edit(func(doc map[string]any) {
					c := doc["cases"].([]any)[0].(map[string]any)
					if target == "input" {
						c["inputs"].([]any)[0].(map[string]any)["sha256"] = tc.val
					} else {
						c["setup"].(map[string]any)["sha256"] = tc.val
					}
				})
				showEnv, showOut := s.runJSON("show", r.Batch)
				expectError(t, showEnv, showOut, 6, "batch_unreadable")
				if !strings.Contains(showEnv.Error.Message, "sha256") {
					t.Errorf("show error message %q does not name sha256", showEnv.Error.Message)
				}
				cmpEnv, cmpOut := s.runJSON("compare", evalID, evalID, "--change", "model")
				expectError(t, cmpEnv, cmpOut, 6, "batch_unreadable")
				if !strings.Contains(cmpEnv.Error.Message, "sha256") {
					t.Errorf("compare error message %q does not name sha256", cmpEnv.Error.Message)
				}
			})
		}
	}

	t.Run("setup/whitespace-legacy-string", func(t *testing.T) {
		restore()
		edit(func(doc map[string]any) {
			doc["cases"].([]any)[0].(map[string]any)["setup"] = "   "
		})
		showEnv, showOut := s.runJSON("show", r.Batch)
		expectError(t, showEnv, showOut, 6, "batch_unreadable")
		if !strings.Contains(showEnv.Error.Message, "setup") {
			t.Errorf("show error message %q does not name setup", showEnv.Error.Message)
		}
		cmpEnv, cmpOut := s.runJSON("compare", evalID, evalID, "--change", "model")
		expectError(t, cmpEnv, cmpOut, 6, "batch_unreadable")
	})

	t.Run("setup/empty-legacy-string-control", func(t *testing.T) {
		restore()
		other, otherRes := runConfirmed(t, s, planPath)
		if otherRes.exit != 0 {
			t.Fatalf("second run failed: exit %d stdout=%s", otherRes.exit, otherRes.stdout)
		}
		otherID := other.Evaluations[0].ID
		otherEdit := savedDocumentWriter(t, filepath.Join(other.Folder, "plan.json"))

		edit(func(doc map[string]any) {
			doc["cases"].([]any)[0].(map[string]any)["setup"] = ""
		})
		showEnv, showOut := s.runJSON("show", r.Batch)
		if showOut.exit != 0 || !showEnv.OK {
			t.Fatalf("legacy empty string setup rejected by show: exit %d stdout=%s", showOut.exit, showOut.stdout)
		}
		cmpAdded := comparisonFor(t, s, evalID, otherID, "model")
		if cmpAdded.Counts.ComparedCases != 0 || cmpAdded.Counts.ExcludedPairs != 1 {
			t.Fatalf("empty legacy setup vs real setup should exclude: counts=%+v excluded=%+v", cmpAdded.Counts, cmpAdded.Excluded)
		}
		foundAdded := false
		for _, ch := range cmpAdded.Changed {
			if ch.Field == "setup" && strings.Contains(ch.Summary, "was added on candidate") {
				foundAdded = true
			}
		}
		if !foundAdded {
			t.Errorf("expected setup added fact, got %+v", cmpAdded.Changed)
		}

		otherEdit(func(doc map[string]any) {
			doc["cases"].([]any)[0].(map[string]any)["setup"] = nil
		})
		cmpNone := comparisonFor(t, s, evalID, otherID, "model")
		if cmpNone.Counts.ComparedCases != 1 || cmpNone.Counts.ExcludedPairs != 0 {
			t.Fatalf("empty legacy setup vs null setup should match cleanly: counts=%+v excluded=%+v", cmpNone.Counts, cmpNone.Excluded)
		}
		for _, ch := range cmpNone.Changed {
			if ch.Field == "setup" {
				t.Errorf("empty legacy setup vs null setup falsely reported setup change: %+v", ch)
			}
		}
		for _, note := range cmpNone.Unverifiable {
			if strings.Contains(note, "setup") || strings.Contains(note, "sha256") {
				t.Errorf("empty legacy setup vs null setup falsely reported setup unverifiable note: %v", cmpNone.Unverifiable)
			}
		}
	})

	restore()
	showEnv, showOut := s.runJSON("show", r.Batch)
	if showOut.exit != 0 || !showEnv.OK {
		t.Fatalf("restored show failed: exit %d stdout=%s", showOut.exit, showOut.stdout)
	}
	cmp := comparisonFor(t, s, evalID, evalID, "model")
	if cmp.Counts.ComparedCases != 1 || cmp.Counts.ExcludedPairs != 0 {
		t.Fatalf("restored compare failed: %+v", cmp.Counts)
	}
}

func TestCompareDetectsEditedInputsAndSetupScripts(t *testing.T) {
	t.Parallel()
	type editCase struct {
		name        string
		plugin      bool
		wantField   string
		wantName    string
		wantSubstrs []string
		mutate      func(t *testing.T, s *sandbox)
	}
	cases := []editCase{
		{
			name:      "single-file input edited in place",
			wantField: "inputs",
			wantName:  "other.txt",
			mutate: func(t *testing.T, s *sandbox) {
				s.writeFile("evals/other.txt", "other edited\n", 0o600)
			},
		},
		{
			name:        "single-file input replaced by folder at same path",
			wantField:   "inputs",
			wantName:    "other.txt",
			wantSubstrs: []string{"(file)", "(folder)"},
			mutate: func(t *testing.T, s *sandbox) {
				p := filepath.Join(s.dir, "evals/other.txt")
				if err := os.Remove(p); err != nil {
					t.Fatal(err)
				}
				s.writeFile("evals/other.txt/nested.txt", "nested\n", 0o600)
			},
		},
		{
			name:      "folder input nested file edited in place",
			wantField: "inputs",
			wantName:  "fixtures",
			mutate: func(t *testing.T, s *sandbox) {
				s.writeFile("evals/fixtures/deep/map.txt", "south\n", 0o600)
			},
		},
		{
			name:      "folder input owner-exec bit flipped",
			wantField: "inputs",
			wantName:  "fixtures",
			mutate: func(t *testing.T, s *sandbox) {
				if err := os.Chmod(filepath.Join(s.dir, "evals/fixtures/deep/map.txt"), 0o700); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name:      "native setup script edited in place",
			wantField: "setup",
			wantName:  "setup.sh",
			mutate: func(t *testing.T, s *sandbox) {
				s.writeFile("evals/setup.sh", "echo edited-setup\n", 0o600)
			},
		},
		{
			name:      "plugin-evals scaffold_script edited in place",
			plugin:    true,
			wantField: "setup",
			wantName:  "scaffold.sh",
			mutate: func(t *testing.T, s *sandbox) {
				s.writeFile("plugin-cases/one/scaffold.sh", "echo edited-scaffold\n", 0o600)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s, replay, planPath := workspaceSetup(t)
			s.writeFile("evals/setup.sh", "echo initial-setup\n", 0o600)
			if tc.plugin {
				s.writeFile("plugin-cases/one/case.yaml", `schema_version: "1.1"
name: plugin-one
runs: 1
execution:
  prompt: "Say Port Amsel."
context:
  scaffold_script: "scaffold.sh"
graders:
  - name: names-capital
    type: regex
    pattern: "Port Amsel"
`, 0o600)
				s.writeFile("plugin-cases/one/scaffold.sh", "echo initial-scaffold\n", 0o600)
			} else {
				s.writeSuite("evals/geo.json", suiteWith(`"files":["other.txt","fixtures"],"setup":"setup.sh",`, ""))
			}

			runModel := func(model string) string {
				replay.setRun(answerEventsFor(model, "low", "Port Amsel"), "", 0)
				if tc.plugin {
					s.writePlan("plan.json", `{
  "version": 1,
  "suites": {"pe": {"format": "plugin-evals", "file": "plugin-cases/one/case.yaml"}},
  "targets": {"main": {"adapter": "replay", "model": "`+model+`", "effort": "low", "turnLimit": "use-time-limit"}}
}`)
				} else {
					s.writePlan("plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
  "targets": {"main": {"adapter": "replay", "model": "`+model+`", "effort": "low"}}
}`)
				}
				r, res := runConfirmed(t, s, planPath)
				if res.exit != 0 {
					t.Fatalf("run %s failed: exit %d stdout=%s", model, res.exit, res.stdout)
				}
				return r.Evaluations[0].ID
			}

			baseID := runModel("replay-model-1")
			sameID := runModel("replay-model-2")

			control := comparisonFor(t, s, baseID, sameID, "model")
			if control.Counts.ComparedCases != 1 || control.Counts.ExcludedPairs != 0 {
				t.Fatalf("unchanged control failed: counts=%+v excluded=%+v", control.Counts, control.Excluded)
			}
			for _, note := range control.Unverifiable {
				if strings.Contains(note, "fingerprinted yet") {
					t.Errorf("unchanged control unexpectedly reported unfingerprinted note: %v", control.Unverifiable)
				}
			}

			tc.mutate(t, s)
			editedID := runModel("replay-model-2")

			controlled := comparisonFor(t, s, baseID, editedID, "model")
			if controlled.Counts.ComparedCases != 0 || controlled.Counts.ExcludedPairs != 1 {
				t.Fatalf("controlled compare did not exclude edited pair: counts=%+v excluded=%+v", controlled.Counts, controlled.Excluded)
			}
			reasons := strings.Join(controlled.Excluded[0].Reasons, "; ")
			if !strings.Contains(reasons, tc.wantName) {
				t.Errorf("exclusion reason %q does not name %q", reasons, tc.wantName)
			}
			for _, sub := range tc.wantSubstrs {
				if !strings.Contains(reasons, sub) {
					t.Errorf("exclusion reason %q missing %q", reasons, sub)
				}
			}
			foundFact := false
			for _, ch := range controlled.Changed {
				if ch.Field == tc.wantField && strings.Contains(ch.Summary, tc.wantName) {
					allMatch := true
					for _, sub := range tc.wantSubstrs {
						if !strings.Contains(ch.Summary, sub) {
							allMatch = false
						}
					}
					if allMatch {
						foundFact = true
					}
				}
			}
			if !foundFact {
				t.Errorf("changed facts %+v missing field %q naming %q", controlled.Changed, tc.wantField, tc.wantName)
			}

			full := comparisonFor(t, s, baseID, editedID, "full-configuration")
			if full.Counts.ComparedCases != 1 || full.Counts.ExcludedPairs != 0 {
				t.Fatalf("full-configuration compare failed: counts=%+v excluded=%+v", full.Counts, full.Excluded)
			}
			foundFullFact := false
			for _, ch := range full.Changed {
				if ch.Field == tc.wantField && strings.Contains(ch.Summary, tc.wantName) {
					foundFullFact = true
				}
			}
			if !foundFullFact {
				t.Errorf("full-configuration changed facts %+v missing field %q naming %q", full.Changed, tc.wantField, tc.wantName)
			}
		})
	}
}

func TestCompareLegacyFormat1BatchesWithoutInputSetupSHA256(t *testing.T) {
	t.Parallel()
	type legacyCase struct {
		name      string
		stripBase func(doc map[string]any)
		stripCand func(doc map[string]any)
		wantName  string
	}
	dropInputSHA := func(doc map[string]any) {
		c := doc["cases"].([]any)[0].(map[string]any)
		delete(c["inputs"].([]any)[0].(map[string]any), "sha256")
	}
	dropSetupSHA := func(doc map[string]any) {
		c := doc["cases"].([]any)[0].(map[string]any)
		delete(c["setup"].(map[string]any), "sha256")
	}
	legacyStringSetup := func(doc map[string]any) {
		c := doc["cases"].([]any)[0].(map[string]any)
		c["setup"] = "setup.sh"
	}

	cases := []legacyCase{
		{name: "baseline input omits sha256", stripBase: dropInputSHA, wantName: "other.txt"},
		{name: "both inputs omit sha256", stripBase: dropInputSHA, stripCand: dropInputSHA, wantName: "other.txt"},
		{name: "baseline setup object omits sha256", stripBase: dropSetupSHA, wantName: "setup.sh"},
		{name: "both setup objects omit sha256", stripBase: dropSetupSHA, stripCand: dropSetupSHA, wantName: "setup.sh"},
		{name: "baseline legacy string setup", stripBase: legacyStringSetup, wantName: "setup.sh"},
		{name: "both legacy string setup", stripBase: legacyStringSetup, stripCand: legacyStringSetup, wantName: "setup.sh"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s, replay, planPath := workspaceSetup(t)
			s.writeFile("evals/setup.sh", "echo legacy\n", 0o600)
			s.writeSuite("evals/geo.json", suiteWith(`"files":["other.txt"],"setup":"setup.sh",`, ""))

			runModel := func(model string) runResult {
				replay.setRun(answerEventsFor(model, "low", "Port Amsel"), "", 0)
				s.writePlan("plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
  "targets": {"main": {"adapter": "replay", "model": "`+model+`", "effort": "low"}}
}`)
				r, res := runConfirmed(t, s, planPath)
				if res.exit != 0 {
					t.Fatalf("run %s failed: exit %d stdout=%s", model, res.exit, res.stdout)
				}
				return r
			}

			base := runModel("replay-model-1")
			cand := runModel("replay-model-2")
			if tc.stripBase != nil {
				savedDocumentWriter(t, filepath.Join(base.Folder, "plan.json"))(tc.stripBase)
			}
			if tc.stripCand != nil {
				savedDocumentWriter(t, filepath.Join(cand.Folder, "plan.json"))(tc.stripCand)
			}

			baseID := base.Evaluations[0].ID
			candID := cand.Evaluations[0].ID

			controlled := comparisonFor(t, s, baseID, candID, "model")
			if controlled.Counts.ComparedCases != 0 || controlled.Counts.ExcludedPairs != 1 {
				t.Fatalf("legacy controlled compare should exclude: counts=%+v excluded=%+v", controlled.Counts, controlled.Excluded)
			}
			if !strings.Contains(strings.Join(controlled.Unverifiable, " "), tc.wantName) {
				t.Errorf("unverifiable %v missing %q", controlled.Unverifiable, tc.wantName)
			}
			for _, ch := range controlled.Changed {
				if ch.Field == "inputs" || ch.Field == "setup" || ch.Field == "case" {
					t.Errorf("legacy omission falsely reported as changed: %+v", ch)
				}
			}

			full := comparisonFor(t, s, baseID, candID, "full-configuration")
			if full.Counts.ComparedCases != 1 || full.Counts.ExcludedPairs != 0 {
				t.Fatalf("legacy full-configuration should compare: counts=%+v excluded=%+v", full.Counts, full.Excluded)
			}
			if !strings.Contains(strings.Join(full.Unverifiable, " "), tc.wantName) {
				t.Errorf("full-configuration unverifiable %v missing %q", full.Unverifiable, tc.wantName)
			}

			within := comparisonFor(t, s, baseID, baseID, "model")
			if within.Counts.ComparedCases != 1 || within.Counts.ExcludedPairs != 0 {
				t.Fatalf("same-batch legacy compare should not exclude: counts=%+v excluded=%+v", within.Counts, within.Excluded)
			}
		})
	}
}
