package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

type workspaceRecord struct {
	Home      string            `json:"home"`
	Workspace string            `json:"workspace"`
	Files     map[string]string `json:"files"`
}

func (a *replayAdapter) recordWorkspace(events []string, writes map[string]string) string {
	a.s.t.Helper()
	record := filepath.Join(a.s.dir, "adapters", "workspace-seen.json")
	run := map[string]any{"harnessOutput": "", "exit": 0, "recordWorkspaceTo": record}
	if writes != nil {
		run["writeFiles"] = writes
	}
	a.setRunWith(events, run)
	return record
}

func readWorkspaceRecord(t *testing.T, path string) workspaceRecord {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("the adapter recorded no workspace: %v", err)
	}
	var r workspaceRecord
	if err := json.Unmarshal(data, &r); err != nil {
		t.Fatal(err)
	}
	return r
}

func expectWorkspaceFiles(t *testing.T, seen workspaceRecord, want map[string]string) {
	t.Helper()
	if len(seen.Files) != len(want) {
		t.Errorf("workspace held %v, want %v", seen.Files, want)
	}
	for path, content := range want {
		if seen.Files[path] != content {
			t.Errorf("workspace %s = %q, want %q", path, seen.Files[path], content)
		}
	}
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func suiteWith(caseFields, checks string) string {
	if checks == "" {
		checks = `{"name": "names-capital", "type": "regex", "pattern": "Port Amsel"}`
	}
	return `{
  "version": 1,
  "evals": [
    {
      "id": 7,
      "prompt": "Read fixtures/notes.txt and say what the capital of Veloria is.",
      ` + caseFields + `
      "checks": [` + checks + `]
    }
  ]
}`
}

func workspaceSetup(t *testing.T) (*sandbox, *replayAdapter, string) {
	t.Helper()
	s := newSandbox(t)
	replay := s.newReplayAdapter("replay", answerEvents("Port Amsel"), "", 0)
	replay.register("replay")
	s.writeFile("evals/fixtures/notes.txt", "Veloria's capital is Port Amsel.\n", 0o600)
	s.writeFile("evals/fixtures/deep/map.txt", "north\n", 0o600)
	s.writeFile("evals/other.txt", "other\n", 0o600)
	return s, replay, filepath.Join(s.dir, "plan.json")
}

func runConfirmed(t *testing.T, s *sandbox, planPath string) (runResult, confirmedOutput) {
	t.Helper()
	res := s.runAnswering("y\n", "--json", "1", "run", planPath)
	return decodeResult(t, res.stdout), res
}

func runConfirmedWithin(t *testing.T, s *sandbox, planPath string, limit time.Duration) (runResult, confirmedOutput) {
	t.Helper()
	res := s.runAnsweringWithin(limit, "y\n", "--json", "1", "run", planPath)
	return decodeResult(t, res.stdout), res
}

func TestInputFilesKeepTheirRelativePathsInTheWorkspace(t *testing.T) {
	t.Parallel()
	s, replay, planPath := workspaceSetup(t)
	record := replay.recordWorkspace(answerEvents("Port Amsel"), nil)
	s.writeSuite("evals/geo.json", suiteWith(`"files": ["fixtures/notes.txt", "fixtures/deep", "other.txt"],`, ""))
	s.writePlan("plan.json", planFor("evals/geo.json", "replay"))

	r, res := runConfirmed(t, s, planPath)
	if res.exit != 0 {
		t.Fatalf("run: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
	}
	seen := readWorkspaceRecord(t, record)
	expectWorkspaceFiles(t, seen, map[string]string{
		"fixtures/notes.txt":    "Veloria's capital is Port Amsel.\n",
		"fixtures/deep/map.txt": "north\n",
		"other.txt":             "other\n",
	})
	if seen.Workspace == "" || strings.HasPrefix(seen.Workspace, s.dir) {
		t.Errorf("workspace %q should be a fresh folder outside the suite's", seen.Workspace)
	}
	for _, word := range []string{"evalspan", "trial", "eval"} {
		if strings.Contains(strings.ToLower(seen.Workspace), word) {
			t.Errorf("workspace path %q contains %q", seen.Workspace, word)
		}
	}
	if r.onlyTrial(t).Status != "completed" {
		t.Errorf("trial = %+v", r.onlyTrial(t))
	}

	s.writeSuite("evals/geo.json", suiteWith("", ""))
	runConfirmed(t, s, planPath)
	if seen := readWorkspaceRecord(t, record); len(seen.Files) != 0 {
		t.Errorf("a case without files got %v", seen.Files)
	}
}

func TestDestinationsMoveOneInputAndThePromptIsNeverRewritten(t *testing.T) {
	t.Parallel()
	s, replay, planPath := workspaceSetup(t)
	record := replay.recordWorkspace(answerEvents("Port Amsel"), nil)
	s.writeSuite("evals/geo.json", suiteWith(`"files": ["fixtures/notes.txt", "other.txt"],`, ""))
	s.writePlan("plan.json", strings.Replace(planFor("evals/geo.json", "replay"), `"file": "evals/geo.json"`,
		`"file": "evals/geo.json", "destinations": {"fixtures/notes.txt": "docs/brief.txt"}`, 1))

	if _, res := runConfirmed(t, s, planPath); res.exit != 0 {
		t.Fatalf("run: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
	}
	seen := readWorkspaceRecord(t, record)
	if seen.Files["docs/brief.txt"] != "Veloria's capital is Port Amsel.\n" || seen.Files["other.txt"] != "other\n" || len(seen.Files) != 2 {
		t.Errorf("workspace = %v, want docs/brief.txt and other.txt", seen.Files)
	}
	s.writePlan("plan.json", planFor("evals/geo.json", "replay"))
	runConfirmed(t, s, planPath)
	if without := readWorkspaceRecord(t, record); without.Files["fixtures/notes.txt"] == "" || without.Files["docs/brief.txt"] != "" {
		t.Errorf("without destinations the workspace = %v, want fixtures/notes.txt only", without.Files)
	}
	s.writePlan("plan.json", strings.Replace(planFor("evals/geo.json", "replay"), `"file": "evals/geo.json"`,
		`"file": "evals/geo.json", "destinations": {"fixtures/notes.txt": "docs/brief.txt"}`, 1))
	sent := replay.requestsSent()
	if len(sent) != 2 {
		t.Fatalf("got %d requests, want relocated and original", len(sent))
	}
	for i, line := range sent {
		var req struct {
			Prompt string `json:"prompt"`
		}
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			t.Fatal(err)
		}
		if req.Prompt != "Read fixtures/notes.txt and say what the capital of Veloria is." {
			t.Errorf("request %d: prompt was rewritten to %q", i+1, req.Prompt)
		}
	}

	var p struct {
		Cases []struct {
			Inputs []struct {
				Entry       string `json:"entry"`
				Destination string `json:"destination"`
			} `json:"inputs"`
		} `json:"cases"`
	}
	decodeData(t, mustPreview(t, s, planPath), &p)
	if len(p.Cases) != 1 || len(p.Cases[0].Inputs) != 2 || p.Cases[0].Inputs[0].Destination != "docs/brief.txt" || p.Cases[0].Inputs[1].Destination != "other.txt" {
		t.Errorf("preview inputs = %+v", p.Cases)
	}
}

func TestInputCollisionsEscapesAndMissingInputsAreErrors(t *testing.T) {
	t.Parallel()
	withDest := func(dest string) string {
		return strings.Replace(planFor("evals/geo.json", "replay"), `"file": "evals/geo.json"`, `"file": "evals/geo.json", "destinations": `+dest, 1)
	}
	plain := planFor("evals/geo.json", "replay")
	cases := []struct {
		name, plan, fields, code, names string
	}{
		{"missing input", plain, `"files": ["fixtures/absent.txt"],`, "case_invalid", "fixtures/absent.txt"},
		{"input outside the suite's folder", plain, `"files": ["../outside.txt"],`, "case_invalid", "../outside.txt"},
		{"absolute input", plain, `"files": ["/etc/hosts"],`, "case_invalid", "/etc/hosts"},
		{"input through a link out of the folder", plain, `"files": ["escape"],`, "case_invalid", "escape"},
		{"input that holds the suite", plain, `"files": ["."],`, "case_invalid", `"."`},
		{"same input twice", plain, `"files": ["other.txt", "other.txt"],`, "case_invalid", "other.txt"},
		{"input inside another input", plain, `"files": ["fixtures", "fixtures/notes.txt"],`, "case_invalid", "fixtures/notes.txt"},
		{"destination onto another input", withDest(`{"fixtures/notes.txt": "other.txt"}`), `"files": ["fixtures/notes.txt", "other.txt"],`, "plan_invalid", "other.txt"},
		{"destination outside the workspace", withDest(`{"fixtures/notes.txt": "../brief.txt"}`), `"files": ["fixtures/notes.txt"],`, "plan_invalid", "../brief.txt"},
		{"absolute destination", withDest(`{"fixtures/notes.txt": "/tmp/brief.txt"}`), `"files": ["fixtures/notes.txt"],`, "plan_invalid", "/tmp/brief.txt"},
		{"destination for no input", withDest(`{"fixtures/absent.txt": "brief.txt"}`), `"files": ["fixtures/notes.txt"],`, "plan_invalid", "fixtures/absent.txt"},
		{"setup script outside the folder", plain, `"setup": "../setup.sh",`, "case_invalid", "../setup.sh"},
		{"missing setup script", plain, `"setup": "absent.sh",`, "case_invalid", "absent.sh"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s, replay, planPath := workspaceSetup(t)
			s.writeFile("outside.txt", "secret\n", 0o600)
			if err := os.Symlink(filepath.Join(s.dir, "outside.txt"), filepath.Join(s.dir, "evals", "escape")); err != nil {
				t.Fatal(err)
			}
			s.writeFile("setup.sh", "true\n", 0o600)
			s.writeSuite("evals/geo.json", suiteWith(tc.fields, ""))
			s.writePlan("plan.json", tc.plan)
			env, res := s.runJSON("preview", planPath)
			expectError(t, env, res, 2, tc.code)
			if !strings.Contains(env.Error.Message, tc.names) {
				t.Errorf("message %q doesn't name %s", env.Error.Message, tc.names)
			}
			answered := s.runAnswering("y\n", "--json", "1", "run", planPath)
			expectError(t, parseEnvelope(t, answered.commandOutput), answered.commandOutput, 2, tc.code)
			if replay.runs() != 0 {
				t.Errorf("the adapter ran %d times", replay.runs())
			}
		})
	}
	t.Run("corrected input", func(t *testing.T) {
		t.Parallel()
		s, _, planPath := workspaceSetup(t)
		s.writeFile("evals/setup.sh", "true\n", 0o600)
		s.writeSuite("evals/geo.json", suiteWith(`"files": ["fixtures/notes.txt", "other.txt"], "setup": "setup.sh",`, ""))
		s.writePlan("plan.json", withDest(`{"fixtures/notes.txt": "docs/brief.txt"}`))
		mustPreview(t, s, planPath)
	})
}

func TestTheSetupScriptRunsInTheWorkspaceBeforeTheHarness(t *testing.T) {
	t.Parallel()
	s, replay, planPath := workspaceSetup(t)
	record := replay.recordWorkspace(answerEvents("Port Amsel"), nil)
	s.writeFile("evals/setup.sh", `printf 'ran in %s\n' "$(pwd -P)" > made-by-setup.txt
cat fixtures/notes.txt >> made-by-setup.txt
`, 0o600)
	s.writeSuite("evals/geo.json", suiteWith(`"files": ["fixtures/notes.txt"], "setup": "setup.sh",`,
		`{"name": "names-capital", "type": "regex", "pattern": "Port Amsel"}, {"name": "setup-saw-inputs", "type": "regex", "pattern": "Port Amsel", "target": {"source": "file", "path": "made-by-setup.txt"}}`))
	s.writePlan("plan.json", planFor("evals/geo.json", "replay"))

	r, res := runConfirmed(t, s, planPath)
	if res.exit != 0 {
		t.Fatalf("run: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
	}
	seen := readWorkspaceRecord(t, record)
	if want := "ran in " + seen.Workspace + "\nVeloria's capital is Port Amsel.\n"; seen.Files["made-by-setup.txt"] != want {
		t.Errorf("before the harness, made-by-setup.txt = %q, want %q", seen.Files["made-by-setup.txt"], want)
	}
	if replay.runs() != 1 || r.onlyTrial(t).Status != "completed" {
		t.Errorf("trial = %+v, runs %d", r.onlyTrial(t), replay.runs())
	}
	s.writeSuite("evals/geo.json", suiteWith(`"files": ["fixtures/notes.txt"],`, ""))
	runConfirmed(t, s, planPath)
	if _, made := readWorkspaceRecord(t, record).Files["made-by-setup.txt"]; made {
		t.Errorf("without a setup script the workspace still held made-by-setup.txt")
	}
}

func TestTheSetupScriptGetsOnlyASmallFixedEnvironment(t *testing.T) {
	t.Parallel()
	s, replay, planPath := workspaceSetup(t)
	record := replay.recordWorkspace(answerEvents("Port Amsel"), nil)
	s.env["LC_ALL"] = "C"
	s.env["TZ"] = "UTC"
	s.env["EVAL_TOKEN"] = "invented-token"
	s.writeFile("evals/setup.sh", "env | cut -d= -f1 | sort > env-names.txt\nprintf '%s' \"$HOME\" > home.txt\n", 0o600)
	s.writeSuite("evals/geo.json", suiteWith(`"setup": "setup.sh",`, ""))
	s.writePlan("plan.json", planFor("evals/geo.json", "replay"))
	if _, res := runConfirmed(t, s, planPath); res.exit != 0 {
		t.Fatalf("run: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
	}
	seen := readWorkspaceRecord(t, record)
	allowed := map[string]bool{"PATH": true, "HOME": true, "TMPDIR": true, "TERM": true, "PWD": true, "SHLVL": true, "_": true, "OLDPWD": true}
	for name := range strings.FieldsSeq(seen.Files["env-names.txt"]) {
		if !allowed[name] {
			t.Errorf("the setup script got %s", name)
		}
	}
	if !strings.Contains(seen.Files["env-names.txt"], "PATH") || !strings.Contains(seen.Files["env-names.txt"], "TERM") {
		t.Errorf("the setup script's environment lacks PATH or TERM: %q", seen.Files["env-names.txt"])
	}
	home := seen.Files["home.txt"]
	var req struct{ Home string }
	if err := json.Unmarshal([]byte(replay.requestsSent()[0]), &req); err != nil {
		t.Fatal(err)
	}
	if seen.Home != home || req.Home != home {
		t.Errorf("setup HOME %q, adapter HOME %q, request home %q", home, seen.Home, req.Home)
	}
	if home == "" || home == s.env["HOME"] || strings.HasPrefix(seen.Workspace, home+"/") {
		t.Errorf("the setup script's HOME is %q, want the trial's own home beside workspace %q", home, seen.Workspace)
	}
}

func TestAFailedSetupIsASetupErrorNotAFailedCheck(t *testing.T) {
	t.Parallel()
	s, replay, planPath := workspaceSetup(t)
	s.writeFile("evals/setup.sh", "echo preparing\nexit 4\n", 0o600)
	s.writeSuite("evals/geo.json", suiteWith(`"setup": "setup.sh",`, ""))
	s.writePlan("plan.json", planFor("evals/geo.json", "replay"))

	r, res := runConfirmed(t, s, planPath)
	trial := r.onlyTrial(t)
	if res.exit != 3 || trial.Status != "setup error" || !strings.Contains(trial.Problem, "setup.sh") || !strings.Contains(trial.Problem, "4") {
		t.Errorf("failed setup: exit %d, trial %+v", res.exit, trial)
	}
	if trial.Findings[0].Outcome != "inconclusive" || r.Counts["failed"] != 0 {
		t.Errorf("failed setup gave findings %+v, counts %v", trial.Findings, r.Counts)
	}
	if replay.runs() != 0 {
		t.Errorf("the harness started after a failed setup (%d runs)", replay.runs())
	}

	s.writeFile("evals/setup.sh", "echo preparing\n", 0o600)
	r, res = runConfirmed(t, s, planPath)
	if res.exit != 0 || r.onlyTrial(t).Status != "completed" || replay.runs() != 1 {
		t.Errorf("working setup: exit %d, trial %+v", res.exit, r.onlyTrial(t))
	}
}

func TestASetupScriptThatRunsPastTwoMinutesIsASetupError(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("waits for the 120-second setup limit")
	}
	s, replay, planPath := workspaceSetup(t)
	s.writeFile("evals/setup.sh", "sleep 125 &\nsleep 125\n", 0o600)
	s.writeSuite("evals/geo.json", suiteWith(`"setup": "setup.sh",`, ""))
	s.writePlan("plan.json", planFor("evals/geo.json", "replay"))

	start := time.Now()
	r, res := runConfirmedWithin(t, s, planPath, 4*time.Minute)
	took := time.Since(start)
	trial := r.onlyTrial(t)
	if res.exit != 3 || trial.Status != "setup error" || !strings.Contains(trial.Problem, "120 seconds") || replay.runs() != 0 {
		t.Errorf("slow setup: exit %d, trial %+v, runs %d", res.exit, trial, replay.runs())
	}
	if took < 119*time.Second || took > 124*time.Second {
		t.Errorf("slow setup took %s, want about 120s", took)
	}
	savedSlow := readSavedResult(t, r.Folder).onlyTrial(t)
	if trial.Setup != 1 || trial.Attempt != nil || savedSlow.Setup != 1 || savedSlow.Attempt != nil {
		t.Errorf("slow setup ids: json=(%d,%v) saved=(%d,%v)", trial.Setup, trial.Attempt, savedSlow.Setup, savedSlow.Attempt)
	}
	if setups := readJSONLines[setupLogRecord](t, filepath.Join(r.Folder, "setups.jsonl")); len(setups) != 2 || setups[0].Phase != "starting" || setups[1].Phase != "finished" || setups[1].Problem == "" {
		t.Errorf("slow setup setups.jsonl = %+v", setups)
	}
	if launches := readJSONLines[launchLogRecord](t, filepath.Join(r.Folder, "launches.jsonl")); len(launches) != 0 {
		t.Errorf("slow setup launches.jsonl = %+v", launches)
	}
	if _, err := os.Lstat(filepath.Join(r.Folder, "attempts")); !os.IsNotExist(err) {
		t.Errorf("slow setup created attempts: %v", err)
	}
	if grades := readJSONLines[gradeLogRecord](t, filepath.Join(r.Folder, "grades.jsonl")); len(grades) != 1 || grades[0].Attempt != nil {
		t.Errorf("slow setup grades.jsonl = %+v", grades)
	}
	if _, err := os.Stat(filepath.Join(r.Folder, "setups/1/setup-output")); err != nil {
		t.Errorf("slow setup missing setups/1/setup-output: %v", err)
	}

	s.writeFile("evals/setup.sh", "sleep 1\n", 0o600)
	r, res = runConfirmed(t, s, planPath)
	quick := r.onlyTrial(t)
	if res.exit != 0 || quick.Status != "completed" || quick.Setup != 1 || quick.Attempt == nil || *quick.Attempt != 1 {
		t.Errorf("quick setup: exit %d, trial %+v", res.exit, quick)
	}
	if launches := readJSONLines[launchLogRecord](t, filepath.Join(r.Folder, "launches.jsonl")); len(launches) != 2 || launches[0].Setup != 1 || launches[0].Attempt != 1 {
		t.Errorf("quick setup launches.jsonl = %+v", launches)
	}
	if grades := readJSONLines[gradeLogRecord](t, filepath.Join(r.Folder, "grades.jsonl")); len(grades) != 1 || grades[0].Attempt == nil || *grades[0].Attempt != 1 {
		t.Errorf("quick setup grades.jsonl = %+v", grades)
	}
}

func TestThePreviewListsEverySetupScriptAndHowItRuns(t *testing.T) {
	t.Parallel()
	s, replay, planPath := workspaceSetup(t)
	marker := filepath.Join(s.dir, "setup-ran")
	s.writeFile("evals/setup.sh", "touch "+shellQuote(marker)+"\n", 0o600)
	s.writeFile("evals/second.sh", "touch "+shellQuote(marker)+"\n", 0o600)
	s.writeSuite("evals/geo.json", `{"version": 1, "evals": [
	  {"id": 7, "prompt": "Say Port Amsel.", "setup": "setup.sh", "checks": [{"name": "c", "type": "regex", "pattern": "Port Amsel"}]},
	  {"id": 8, "prompt": "Say Port Amsel.", "setup": "second.sh", "checks": [{"name": "c", "type": "regex", "pattern": "Port Amsel"}]},
	  {"id": 9, "prompt": "Say Port Amsel.", "checks": [{"name": "c", "type": "regex", "pattern": "Port Amsel"}]}
	]}`)
	s.writePlan("plan.json", planFor("evals/geo.json", "replay"))

	var p struct {
		Cases []struct {
			Case  string `json:"case"`
			Setup *struct {
				Script  string `json:"script"`
				Path    string `json:"path"`
				Runs    string `json:"runs"`
				Timeout int    `json:"timeoutSeconds"`
			} `json:"setup"`
		} `json:"cases"`
	}
	decodeData(t, mustPreview(t, s, planPath), &p)
	if len(p.Cases) != 3 || p.Cases[0].Setup == nil || p.Cases[1].Setup == nil || p.Cases[2].Setup != nil {
		t.Fatalf("preview cases = %+v", p.Cases)
	}
	for i, want := range []string{"setup.sh", "second.sh"} {
		got := p.Cases[i].Setup
		if got.Script != want || got.Path != filepath.Join(s.dir, "evals", want) || got.Timeout != 120 ||
			!strings.Contains(got.Runs, "as you") || !strings.Contains(got.Runs, "outside any sandbox") {
			t.Errorf("case %s setup = %+v", p.Cases[i].Case, got)
		}
	}
	plain := s.run("preview", planPath)
	for _, want := range []string{"setup script setup.sh", "setup script second.sh", "Setup scripts: 2", "as you, outside any sandbox", "Only run suites you trust"} {
		if !strings.Contains(plain.stdout, want) {
			t.Errorf("plain preview lacks %q:\n%s", want, plain.stdout)
		}
	}
	confirm := s.runAnswering("n\n", "run", planPath)
	if !strings.Contains(confirm.terminal, "outside any sandbox") || replay.runs() != 0 {
		t.Errorf("the confirmation didn't show the setup scripts:\n%s", confirm.terminal)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Errorf("a setup script ran during preview or a declined run")
	}
	runConfirmed(t, s, planPath)
	if _, err := os.Stat(marker); err != nil {
		t.Errorf("a confirmed run didn't run the setup scripts: %v", err)
	}

	s.writeSuite("evals/geo.json", oneCaseSuite)
	plain = s.run("preview", planPath)
	if strings.Contains(plain.stdout, "outside any sandbox") || !strings.Contains(plain.stdout, "Setup scripts: none") {
		t.Errorf("a suite without setup scripts previewed:\n%s", plain.stdout)
	}
}

func runWithWrites(t *testing.T, fields, checks string, writes map[string]string) resultTrial {
	t.Helper()
	s, replay, planPath := workspaceSetup(t)
	replay.recordWorkspace(answerEvents("Port Amsel"), writes)
	s.writeFile("evals/setup.sh", "printf 'from setup\\n' > prepared.txt\n", 0o600)
	s.writeSuite("evals/geo.json", suiteWith(fields, checks))
	s.writePlan("plan.json", planFor("evals/geo.json", "replay"))
	r, res := runConfirmed(t, s, planPath)
	if res.exit == 2 || res.exit >= 5 {
		t.Fatalf("run: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
	}
	return r.onlyTrial(t)
}

func TestFileExistsCountsOnlyFilesCreatedDuringTheTrial(t *testing.T) {
	t.Parallel()
	inputs := `"files": ["fixtures/notes.txt"], "setup": "setup.sh",`
	cases := []struct {
		name, check string
		writes      map[string]string
		outcome     string
	}{
		{"created", `"path": "out/report.md"`, map[string]string{"out/report.md": "done"}, "passed"},
		{"not created", `"path": "out/report.md"`, map[string]string{"out/other.md": "done"}, "failed"},
		{"glob matches a created file", `"path": "out/*.md"`, map[string]string{"out/report.md": "done"}, "passed"},
		{"glob over folders", `"path": "**/*.md"`, map[string]string{"out/deep/report.md": "done"}, "passed"},
		{"glob doesn't cross a folder", `"path": "*.md"`, map[string]string{"out/report.md": "done"}, "failed"},
		{"an input was already there", `"path": "fixtures/notes.txt"`, nil, "failed"},
		{"an input the trial rewrote", `"path": "fixtures/notes.txt"`, map[string]string{"fixtures/notes.txt": "rewritten"}, "failed"},
		{"a file setup made", `"path": "prepared.txt"`, nil, "failed"},
		{"exists false, none created", `"path": "out/*.md", "exists": false`, map[string]string{"notes.log": "x"}, "passed"},
		{"exists false, one created", `"path": "out/*.md", "exists": false`, map[string]string{"out/report.md": "x"}, "failed"},
		{"exists false, only a pre-existing match", `"path": "fixtures/*.txt", "exists": false`, map[string]string{"fixtures/notes.txt": "rewritten"}, "passed"},
		{"a link is not a file", `"path": "out/report.md"`, map[string]string{"link:out/report.md": "../fixtures/notes.txt"}, "failed"},
		{"exists false ignores a link", `"path": "out/report.md", "exists": false`, map[string]string{"link:out/report.md": "../fixtures/notes.txt"}, "passed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			trial := runWithWrites(t, inputs, `{"name": "made", "type": "file_exists", `+tc.check+`}`, tc.writes)
			if trial.Status != "completed" || len(trial.Findings) != 1 || trial.Findings[0].Outcome != tc.outcome {
				t.Errorf("trial %s, findings %+v, want %s", trial.Status, trial.Findings, tc.outcome)
			}
		})
	}
}

func TestOnlyTheAdapterLaunchCountsAsCreatingAFile(t *testing.T) {
	t.Parallel()
	s, replay, planPath := workspaceSetup(t)
	replay.recordWorkspace(answerEvents("Port Amsel"), map[string]string{"prompted": ""})
	s.writeFile("evals/setup.sh", "touch preflight\n", 0o600)
	s.writeSuite("evals/geo.json", suiteWith(`"setup": "setup.sh",`, `{"name":"setup","type":"file_exists","path":"preflight"},
		{"name":"prompt","type":"file_exists","path":"prompted"}`))
	s.writePlan("plan.json", planFor("evals/geo.json", "replay"))
	r, res := runConfirmed(t, s, planPath)
	trial := r.onlyTrial(t)
	if res.exit != 1 || trial.Findings[0].Outcome != "failed" || trial.Findings[1].Outcome != "passed" || string(trial.Created) != `["prompted"]` {
		t.Fatalf("exit %d, created %s, findings %+v", res.exit, trial.Created, trial.Findings)
	}
}

func TestFileChecksCantBeDecidedWhenTheWorkspaceCantBeCompared(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		writes  map[string]string
		outcome string
		created string
	}{
		{"unreadable folder", map[string]string{"out/report.md": "done", "unreadable:locked": ""}, "grader error", "null"},
		{"readable workspace", map[string]string{"out/report.md": "done"}, "passed", `["out/report.md"]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s, replay, planPath := workspaceSetup(t)
			replay.recordWorkspace(answerEvents("Port Amsel"), tc.writes)
			s.writeSuite("evals/geo.json", suiteWith("", `{"name": "made", "type": "file_exists", "path": "out/*.md"},
				{"name": "reads", "type": "regex", "pattern": "done", "target": {"source": "file", "path": "out/report.md"}},
				{"name": "answer", "type": "regex", "pattern": "Port Amsel"}`))
			s.writePlan("plan.json", planFor("evals/geo.json", "replay"))
			r, _ := runConfirmed(t, s, planPath)
			trial := r.onlyTrial(t)
			if trial.Status != "completed" {
				t.Errorf("a workspace that can't be compared after launch left the trial %s, want completed", trial.Status)
			}
			if string(trial.Created) != tc.created || trial.Findings[0].Outcome != tc.outcome || trial.Findings[1].Outcome != tc.outcome {
				t.Errorf("created %s, findings %+v; want %s and %s", trial.Created, trial.Findings, tc.created, tc.outcome)
			}
			if trial.Findings[2].Outcome != "passed" {
				t.Errorf("a check on the final answer needs no workspace, got %+v", trial.Findings[2])
			}
		})
	}
}

func TestInvertedFileChecksCantBeDecidedWhenTheWorkspaceCantBeCompared(t *testing.T) {
	t.Parallel()
	checks := `{"name": "no-drafts", "type": "file_exists", "path": "out/*.txt", "exists": false},
		{"name": "no-old-name", "type": "regex", "pattern": "Lindmark", "match": "not_contains", "target": {"source": "file", "path": "out/report.md"}}`
	for _, tc := range []struct {
		name    string
		writes  map[string]string
		outcome string
	}{
		{"unreadable folder", map[string]string{"out/report.md": "done", "unreadable:locked": ""}, "grader error"},
		{"readable workspace", map[string]string{"out/report.md": "done"}, "passed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			findings := runWithWrites(t, "", checks, tc.writes).Findings
			if len(findings) != 2 || findings[0].Outcome != tc.outcome || findings[1].Outcome != tc.outcome {
				t.Errorf("findings %+v; want both %s", findings, tc.outcome)
			}
		})
	}
}

func TestRegexReadsAFileAfterTheTrial(t *testing.T) {
	t.Parallel()
	inputs := `"files": ["fixtures/notes.txt"],`
	target := `"target": {"source": "file", "path": "out/report.md"}`
	cases := []struct {
		name, check string
		writes      map[string]string
		outcome     string
	}{
		{"found in the file", `"pattern": "Port Amsel", ` + target, map[string]string{"out/report.md": "Capital: Port Amsel"}, "passed"},
		{"not in the file", `"pattern": "Port Amsel", ` + target, map[string]string{"out/report.md": "Capital: Lindmark"}, "failed"},
		{"the answer doesn't count for a file", `"pattern": "Port Amsel", ` + target, map[string]string{"out/report.md": "nothing"}, "failed"},
		{"reads an input the trial changed", `"pattern": "^rewritten$", "target": {"source": "file", "path": "fixtures/notes.txt"}`, map[string]string{"fixtures/notes.txt": "rewritten"}, "passed"},
		{"contains on a missing file", `"pattern": "Port Amsel", ` + target, nil, "failed"},
		{"not_contains on the file", `"pattern": "Lindmark", "match": "not_contains", ` + target, map[string]string{"out/report.md": "Port Amsel"}, "passed"},
		{"not_contains found in the file", `"pattern": "Lindmark", "match": "not_contains", ` + target, map[string]string{"out/report.md": "Lindmark"}, "failed"},
		{"not_contains on a missing file", `"pattern": "Lindmark", "match": "not_contains", ` + target, nil, "inconclusive"},
		{"not_contains under a file where a folder was expected", `"pattern": "Lindmark", "match": "not_contains", ` + target, map[string]string{"out": "a file"}, "inconclusive"},
		{"contains under a file where a folder was expected", `"pattern": "Port Amsel", ` + target, map[string]string{"out": "a file"}, "failed"},
		{"count on the file", `"pattern": "a", "match": "count:2", ` + target, map[string]string{"out/report.md": "a a"}, "passed"},
		{"count one short in the file", `"pattern": "a", "match": "count:2", ` + target, map[string]string{"out/report.md": "a"}, "failed"},
		{"count one over in the file", `"pattern": "a", "match": "count:2", ` + target, map[string]string{"out/report.md": "a a a"}, "failed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			trial := runWithWrites(t, inputs, `{"name": "reads-file", "type": "regex", `+tc.check+`}`, tc.writes)
			if trial.Status != "completed" || len(trial.Findings) != 1 || trial.Findings[0].Outcome != tc.outcome {
				t.Errorf("trial %s, findings %+v, want %s", trial.Status, trial.Findings, tc.outcome)
			}
		})
	}
	t.Run("expected names the file", func(t *testing.T) {
		t.Parallel()
		trial := runWithWrites(t, inputs, `{"name": "reads-file", "type": "regex", "pattern": "Amsel", `+target+`}`, map[string]string{"out/report.md": "Port Amsel"})
		if f := trial.Findings[0]; !strings.Contains(f.Expected, "out/report.md") || !strings.Contains(f.Seen, "Port Amsel") {
			t.Errorf("finding = %+v", f)
		}
	})
	t.Run("seen keeps only an excerpt of a large file", func(t *testing.T) {
		t.Parallel()
		check := `{"name": "reads-file", "type": "regex", "pattern": "Amsel", ` + target + `}`
		large := runWithWrites(t, inputs, check, map[string]string{"out/report.md": "Port Amsel " + strings.Repeat("x", 100_000)})
		f := large.Findings[0]
		if f.Outcome != "passed" || len(f.Seen) > 5000 || !strings.Contains(f.Seen, "Port Amsel") || !strings.Contains(f.Seen, "more bytes") {
			t.Errorf("large file: outcome %s, seen %d bytes ending %q", f.Outcome, len(f.Seen), f.Seen[max(0, len(f.Seen)-60):])
		}
		small := runWithWrites(t, inputs, check, map[string]string{"out/report.md": "Port Amsel " + strings.Repeat("x", 1000)})
		if f := small.Findings[0]; strings.Contains(f.Seen, "more bytes") || !strings.HasSuffix(f.Seen, strings.Repeat("x", 1000)) {
			t.Errorf("small file was cut: %q", f.Seen)
		}
	})
	t.Run("seen keeps only an excerpt of a long answer", func(t *testing.T) {
		t.Parallel()
		s, replay, planPath := workspaceSetup(t)
		replay.setRun(answerEvents("Port Amsel "+strings.Repeat("é", 50_000)), "", 0)
		s.writeSuite("evals/geo.json", suiteWith("", ""))
		s.writePlan("plan.json", planFor("evals/geo.json", "replay"))
		r, res := runConfirmed(t, s, planPath)
		f := r.onlyTrial(t).Findings[0]
		if res.exit != 0 || len(f.Seen) > 5000 || !utf8.ValidString(f.Seen) || !strings.Contains(f.Seen, "more bytes") {
			t.Errorf("long answer: exit %d, seen %d bytes ending %q", res.exit, len(f.Seen), f.Seen[max(0, len(f.Seen)-60):])
		}
	})
}

func TestUnsafeCheckPathsAreErrorsThatNameThem(t *testing.T) {
	t.Parallel()
	plan := planFor("evals/geo.json", "replay")
	for _, tc := range []struct{ name, check, names string }{
		{"file_exists outside the workspace", `{"name": "c", "type": "file_exists", "path": "../x.md"}`, "../x.md"},
		{"file_exists absolute", `{"name": "c", "type": "file_exists", "path": "/etc/passwd"}`, "/etc/passwd"},
		{"file_exists without a path", `{"name": "c", "type": "file_exists"}`, `"path"`},
		{"regex file outside the workspace", `{"name": "c", "type": "regex", "pattern": "x", "target": {"source": "file", "path": "../x.md"}}`, "../x.md"},
		{"regex file absolute", `{"name": "c", "type": "regex", "pattern": "x", "target": {"source": "file", "path": "/etc/passwd"}}`, "/etc/passwd"},
		{"regex target with an unknown source", `{"name": "c", "type": "regex", "pattern": "x", "target": {"source": "disk", "path": "x.md"}}`, `"source"`},
		{"regex target with an unknown field", `{"name": "c", "type": "regex", "pattern": "x", "target": {"source": "file", "path": "x.md", "mode": "raw"}}`, `"mode"`},
		{"regex fields on file_exists", `{"name": "c", "type": "file_exists", "path": "x.md", "pattern": "x"}`, `"pattern"`},
		{"target on file_exists", `{"name": "c", "type": "file_exists", "path": "x.md", "target": {"source": "file", "path": "../x.md"}}`, `"target"`},
		{"null target", `{"name": "c", "type": "regex", "pattern": "x", "target": null}`, `target`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			previewError(t, plan, strings.Replace(oneCaseSuite, `{"name": "names-capital", "type": "regex", "pattern": "Port Amsel"}`, tc.check, 1), "case_invalid", tc.names)
		})
	}
	t.Run("corrected input", func(t *testing.T) {
		t.Parallel()
		env, res, _ := previewIn(t, plan, strings.Replace(oneCaseSuite, `"pattern": "Port Amsel"}`, `"pattern": "Port Amsel"}, {"name": "made", "type": "file_exists", "path": "out/**/*.md", "exists": false}, {"name": "reads", "type": "regex", "pattern": "x", "target": {"source": "file", "path": "out/a.md"}}`, 1))
		var p struct {
			Cases []struct {
				Checks []struct {
					Name   string          `json:"name"`
					Path   string          `json:"path"`
					Exists *bool           `json:"exists"`
					Target json.RawMessage `json:"target"`
				} `json:"checks"`
			} `json:"cases"`
		}
		if res.exit != 0 {
			t.Fatalf("corrected input: exit %d\n%s", res.exit, res.stdout)
		}
		decodeData(t, env, &p)
		var target struct{ Source, Path string }
		checks := p.Cases[0].Checks
		if len(checks) != 3 || checks[1].Path != "out/**/*.md" || checks[1].Exists == nil || *checks[1].Exists ||
			json.Unmarshal(checks[2].Target, &target) != nil || target.Source != "file" || target.Path != "out/a.md" {
			t.Errorf("corrected input previewed %s", env.Data)
		}
	})
}

func TestDuplicateCaseIDsAndCheckNamesAreErrorsThatNameThem(t *testing.T) {
	t.Parallel()
	plan := planFor("evals/geo.json", "replay")
	twoCases := `{"version": 1, "evals": [
	  {"id": 7, "prompt": "Say Port Amsel.", "checks": [{"name": "names-capital", "type": "regex", "pattern": "Port Amsel"}]},
	  {"id": 7, "prompt": "Say it again.", "checks": [{"name": "c", "type": "regex", "pattern": "Port Amsel"}]}
	]}`
	previewError(t, plan, twoCases, "case_invalid", "7")
	previewError(t, plan, strings.Replace(oneCaseSuite, `"pattern": "Port Amsel"}`, `"pattern": "Port Amsel"}, {"name": "names-capital", "type": "file_exists", "path": "x.md"}`, 1), "case_invalid", `"names-capital"`)
	previewOK(t, plan, oneCaseSuite)
}

func TestFieldsForPeopleDontAffectATrial(t *testing.T) {
	t.Parallel()
	described := `"name": "reads the notes", "description": "Checks the notes are read.", "expected_outcome": "It names Port Amsel.", "tags": ["geo", "files"],`
	s, replay, planPath := workspaceSetup(t)
	s.writeSuite("evals/geo.json", suiteWith(described, ""))
	s.writePlan("plan.json", planFor("evals/geo.json", "replay"))
	withFields, res := runConfirmed(t, s, planPath)
	if res.exit != 0 {
		t.Fatalf("run: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
	}
	s.writeSuite("evals/geo.json", suiteWith("", ""))
	without, _ := runConfirmed(t, s, planPath)

	sent := replay.requestsSent()
	if len(sent) != 2 {
		t.Fatalf("requests = %d, want 2", len(sent))
	}
	strip := func(line string) map[string]any {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatal(err)
		}
		for _, k := range []string{"batch", "harnessOutput", "workspace", "home"} {
			delete(m, k)
		}
		return m
	}
	a, b := strip(sent[0]), strip(sent[1])
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	if string(ja) != string(jb) {
		t.Errorf("the adapter got different requests:\n%s\n%s", ja, jb)
	}
	ta, tb := withFields.onlyTrial(t), without.onlyTrial(t)
	if ta.Status != tb.Status || ta.Findings[0].Outcome != tb.Findings[0].Outcome || withFields.ExitCode != without.ExitCode {
		t.Errorf("results differ: %+v vs %+v", ta, tb)
	}
	s.writeSuite("evals/geo.json", strings.Replace(suiteWith("", ""), "Read fixtures/notes.txt", "Read the notes", 1))
	runConfirmed(t, s, planPath)
	if sent := replay.requestsSent(); len(sent) != 3 {
		t.Fatalf("requests = %d, want 3", len(sent))
	} else if c, _ := json.Marshal(strip(sent[2])); string(c) == string(jb) {
		t.Errorf("a changed prompt left the request unchanged: %s", c)
	}
	for _, bad := range []string{`"tags": "geo",`, `"description": 3,`} {
		previewError(t, planFor("evals/geo.json", "replay"), suiteWith(bad, ""), "case_invalid", strings.Split(bad, `"`)[1])
	}
}

func TestASetupScriptSwappedForALinkAfterThePreviewNeverRuns(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, swap, status string
		ran                bool
	}{
		{"swapped for an outward link", `rm second.sh && ln -s "$OUTSIDE" second.sh`, "setup error", false},
		{"replaced at the same path", `mv second.sh old.sh && cp "$OUTSIDE" second.sh`, "setup error", false},
		{"replaced by a pipe", `rm second.sh && mkfifo second.sh`, "setup error", false},
		{"left in place", `true`, "completed", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s, _, planPath := workspaceSetup(t)
			marker := filepath.Join(s.dir, "outside-ran")
			outside := s.writeFile("outside/second.sh", "touch "+shellQuote(marker)+"\n", 0o600)
			s.writeFile("evals/second.sh", "touch "+shellQuote(marker)+"\n", 0o600)
			s.writeFile("evals/swap.sh", "cd "+shellQuote(filepath.Join(s.dir, "evals"))+"\nOUTSIDE="+shellQuote(outside)+"\n"+tc.swap+"\n", 0o600)
			s.writeSuite("evals/geo.json", `{"version": 1, "evals": [
			  {"id": 7, "prompt": "Say Port Amsel.", "setup": "swap.sh", "checks": [{"name": "c", "type": "regex", "pattern": "Port Amsel"}]},
			  {"id": 8, "prompt": "Say Port Amsel.", "setup": "second.sh", "checks": [{"name": "c", "type": "regex", "pattern": "Port Amsel"}]}
			]}`)
			s.writePlan("plan.json", planFor("evals/geo.json", "replay"))
			r, _ := runConfirmed(t, s, planPath)
			if trials := r.Evaluations[0].Trials; len(trials) != 2 || trials[1].Status != tc.status {
				t.Fatalf("trials = %+v, want case 8 %s", trials, tc.status)
			}
			if _, err := os.Stat(marker); (err == nil) != tc.ran {
				t.Errorf("marker exists = %v, want %v", err == nil, tc.ran)
			}
		})
	}
}

func TestAnInputSwappedForALinkAfterThePreviewIsNeverCopied(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, swap, status string
	}{
		{"swapped for an outward link", `rm fixtures/notes.txt && ln -s "$SECRET" fixtures/notes.txt`, "setup error"},
		{"swapped for the suite", `rm fixtures/notes.txt && ln -s ../geo.json fixtures/notes.txt`, "setup error"},
		{"hard link to the suite", `rm fixtures/notes.txt && ln geo.json fixtures/notes.txt`, "setup error"},
		{"replaced by a pipe", `rm fixtures/notes.txt && mkfifo fixtures/notes.txt`, "setup error"},
		{"replaced by another file", `mv other.txt fixtures/notes.txt`, "setup error"},
		{"left in place", `true`, "completed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s, replay, planPath := workspaceSetup(t)
			record := replay.recordWorkspace(answerEvents("Port Amsel"), nil)
			secret := s.writeFile("outside/secret.txt", "invented secret\n", 0o600)
			s.writeFile("evals/swap.sh", "cd "+shellQuote(filepath.Join(s.dir, "evals"))+"\nSECRET="+shellQuote(secret)+"\n"+tc.swap+"\n", 0o600)
			s.writeSuite("evals/geo.json", `{"version": 1, "evals": [
			  {"id": 7, "prompt": "Say Port Amsel.", "setup": "swap.sh", "checks": [{"name": "c", "type": "regex", "pattern": "Port Amsel"}]},
			  {"id": 8, "prompt": "Say Port Amsel.", "files": ["fixtures/notes.txt"], "checks": [{"name": "c", "type": "regex", "pattern": "Port Amsel"}]}
			]}`)
			s.writePlan("plan.json", planFor("evals/geo.json", "replay"))
			r, _ := runConfirmed(t, s, planPath)
			trials := r.Evaluations[0].Trials
			if len(trials) != 2 || trials[1].Status != tc.status {
				t.Fatalf("trials = %+v, want case 8 %s", trials, tc.status)
			}
			if tc.status == "setup error" && replay.runs() != 1 {
				t.Errorf("the adapter ran with a substituted input")
			}
			if seen := readWorkspaceRecord(t, record); strings.Contains(seen.Files["fixtures/notes.txt"], "invented secret") {
				t.Errorf("a file outside the suite's folder reached the workspace")
			}
		})
	}
}

func TestSetupOutputCutAtItsCapIsReported(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, script string
		cut          bool
		status       string
		exit         int
	}{
		{"over the cap", "head -c 1048577 /dev/zero | tr '\\0' x\n", true, "completed", 0},
		{"at the cap", "head -c 1048576 /dev/zero | tr '\\0' x\n", false, "completed", 0},
		{"unreadable after setup", "head -c 1048577 /dev/zero\nmkdir locked && chmod 000 locked\n", true, "setup error", 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s, _, planPath := workspaceSetup(t)
			s.writeFile("evals/setup.sh", tc.script, 0o600)
			s.writeSuite("evals/geo.json", suiteWith(`"setup": "setup.sh",`, ""))
			s.writePlan("plan.json", planFor("evals/geo.json", "replay"))
			r, res := runConfirmed(t, s, planPath)
			trial := r.onlyTrial(t)
			if res.exit != tc.exit || trial.Status != tc.status {
				t.Fatalf("run: exit %d, trial %+v", res.exit, trial)
			}
			if got := strings.Contains(trial.Problem, "setup output truncated at 1048576 bytes"); got != tc.cut {
				t.Errorf("problem %q, want truncation reported = %v", trial.Problem, tc.cut)
			}
		})
	}
}

func TestAnUnreadableInitialWorkspaceNeverLaunchesTheAdapter(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, script, status string
		exit, runs           int
	}{
		{"unreadable", "mkdir locked && chmod 000 locked\n", "setup error", 3, 0},
		{"readable (control)", "mkdir open\n", "completed", 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if tc.runs == 0 && os.Geteuid() == 0 {
				t.Skip("root can read a directory even with mode 000")
			}
			s, replay, planPath := workspaceSetup(t)
			s.writeFile("evals/setup.sh", tc.script, 0o600)
			s.writeSuite("evals/geo.json", suiteWith(`"setup": "setup.sh",`, `{"name": "made", "type": "file_exists", "path": "x", "exists": false}`))
			s.writePlan("plan.json", planFor("evals/geo.json", "replay"))
			r, res := runConfirmed(t, s, planPath)
			trial := r.onlyTrial(t)
			if res.exit != tc.exit || trial.Status != tc.status || replay.runs() != tc.runs {
				t.Fatalf("exit %d, runs %d, trial %+v", res.exit, replay.runs(), trial)
			}
			if tc.runs == 0 && (trial.Findings[0].Outcome != "inconclusive" || !strings.Contains(trial.Problem, "listed before the trial")) {
				t.Errorf("findings %+v, problem %q", trial.Findings, trial.Problem)
			}
			for _, name := range []string{"request.json", "harness-output"} {
				_, err := os.Lstat(filepath.Join(r.Folder, "attempts/1", name))
				if tc.runs == 0 && !os.IsNotExist(err) {
					t.Errorf("expected attempts/1/%s to be absent, got %v", name, err)
				}
				if tc.runs == 1 && err != nil {
					t.Error(err)
				}
			}
		})
	}
}

func TestAFolderInputChangedAfterThePreviewNeverReachesSetupOrTheAdapter(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, swap, status, problem string
		moved                       bool
	}{
		{name: "left in place", swap: "true", status: "completed"},
		{name: "left in place under a moved destination", swap: "true", status: "completed", moved: true},
		{name: "nested file deleted", swap: "rm fixtures/deep/map.txt", status: "setup error", problem: `"fixtures/deep/map.txt" is missing since the preview`},
		{name: "nested files deleted", swap: "rm fixtures/notes.txt fixtures/deep/map.txt fixtures/deep/south.txt", status: "setup error", problem: `"fixtures/deep/map.txt" is missing since the preview`},
		{name: "nested folder deleted", swap: "rm -r fixtures/deep", status: "setup error", problem: `"fixtures/deep" is missing since the preview`},
		{name: "nested file added", swap: "echo added > fixtures/deep/added.txt", status: "setup error", problem: `"fixtures/deep/added.txt" appeared after preview`},
		{name: "nested file renamed", swap: "mv fixtures/deep/map.txt fixtures/deep/zap.txt", status: "setup error", problem: `"fixtures/deep/zap.txt" appeared after preview`},
		{name: "nested file renamed and unreadable", swap: "mv fixtures/deep/map.txt fixtures/deep/zap.txt && chmod 000 fixtures/deep/zap.txt", status: "setup error", problem: `"fixtures/deep/zap.txt" appeared after preview`},
		{name: "nested file replaced at the same path", swap: "rm fixtures/deep/map.txt && printf 'north\\n' > fixtures/deep/map.txt", status: "setup error"},
		{name: "empty folder replaced by a file", swap: "rmdir fixtures/empty && echo x > fixtures/empty", status: "setup error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s, replay, planPath := workspaceSetup(t)
			record := replay.recordWorkspace(answerEvents("Port Amsel"), nil)
			s.writeFile("evals/fixtures/deep/south.txt", "south\n", 0o600)
			if err := os.Mkdir(filepath.Join(s.dir, "evals", "fixtures", "empty"), 0o700); err != nil {
				t.Fatal(err)
			}
			marker := filepath.Join(s.dir, "second-setup-ran")
			s.writeFile("evals/second.sh", "find . -type d -empty > "+shellQuote(marker)+"\n", 0o600)
			s.writeFile("evals/swap.sh", "cd "+shellQuote(filepath.Join(s.dir, "evals"))+"\n"+tc.swap+"\n", 0o600)
			s.writeSuite("evals/geo.json", `{"version": 1, "evals": [
			  {"id": 7, "prompt": "Say Port Amsel.", "setup": "swap.sh", "checks": [{"name": "c", "type": "regex", "pattern": "Port Amsel"}]},
			  {"id": 8, "prompt": "Say Port Amsel.", "files": ["fixtures"], "setup": "second.sh", "checks": [{"name": "c", "type": "regex", "pattern": "Port Amsel"}]}
			]}`)
			dest := "fixtures"
			p := planFor("evals/geo.json", "replay")
			if tc.moved {
				dest = "moved/inputs"
				p = strings.Replace(p, `"file": "evals/geo.json"`, `"file": "evals/geo.json", "destinations": {"fixtures": "moved/inputs"}`, 1)
			}
			s.writePlan("plan.json", p)
			r, res := runConfirmed(t, s, planPath)
			trials := r.Evaluations[0].Trials
			if len(trials) != 2 || trials[1].Status != tc.status {
				t.Fatalf("trials = %+v, want case 8 %s", trials, tc.status)
			}
			second := trials[1]
			empty, markerErr := os.ReadFile(marker)
			if tc.status == "completed" {
				if res.exit != 0 || replay.runs() != 2 || markerErr != nil {
					t.Fatalf("exit %d, launches %d, setup marker %v; want exit 0 and both trials launched after setup", res.exit, replay.runs(), markerErr)
				}
				expectWorkspaceFiles(t, readWorkspaceRecord(t, record), map[string]string{
					dest + "/notes.txt":      "Veloria's capital is Port Amsel.\n",
					dest + "/deep/map.txt":   "north\n",
					dest + "/deep/south.txt": "south\n",
				})
				if string(empty) != "./"+dest+"/empty\n" {
					t.Errorf("empty folders in the workspace = %q, want ./%s/empty", empty, dest)
				}
				return
			}
			if res.exit != 3 || replay.runs() != 1 || !os.IsNotExist(markerErr) {
				t.Fatalf("exit %d, launches %d, setup marker %v; want exit 3 and neither setup nor a second launch", res.exit, replay.runs(), markerErr)
			}
			if len(second.Findings) != 1 || second.Findings[0].Outcome != "inconclusive" {
				t.Errorf("findings %+v, want one inconclusive", second.Findings)
			}
			if tc.problem != "" && !strings.Contains(second.Problem, tc.problem) {
				t.Errorf("problem %q, want it to contain %q", second.Problem, tc.problem)
			}
			if strings.Contains(second.Problem, "south") || strings.Contains(second.Problem, "north") {
				t.Errorf("problem %q lists more than the first missing path or file contents", second.Problem)
			}
		})
	}
}
