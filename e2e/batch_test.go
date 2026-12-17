package e2e

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The batch folder is checked here for what it keeps and how, never to learn
// a result: results come from run and show.
func TestTheBatchFolderKeepsEverythingPrivately(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	events := []string{evStart, evSettings, evRequest, evResult, evAnswer, evUsage, evEnd}
	// Any text the fixture's JSON can carry: a NUL, no final newline.
	harnessOutput := "raw \x00 bytes from the harness\n{\"not\": \"parsed\"}"
	replay := s.newReplayAdapter("replay", events, harnessOutput, 0)
	replay.register("replay")
	suiteText := oneCaseSuite + "\n\n" // exact bytes, trailing blank lines included
	planText := planFor("evals/geo.json", "replay") + "\n"
	s.writeSuite("evals/geo.json", suiteText)
	planPath := s.writePlan("plan.json", planText)

	res := s.runAnswering("y\n", "--json", "1", "run", planPath)
	if res.exit != 0 {
		t.Fatalf("run: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
	}
	r := decodeResult(t, res.stdout)
	want := filepath.Join(s.env["EVALSPAN_HOME"], "batches", r.Batch)
	if r.Folder != want {
		t.Fatalf("batch folder %q, want %q", r.Folder, want)
	}

	read := func(rel string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(r.Folder, rel))
		if err != nil {
			t.Fatalf("batch folder lacks %s: %v", rel, err)
		}
		return string(data)
	}
	var format struct {
		Format int `json:"format"`
	}
	if err := json.Unmarshal([]byte(read("format.json")), &format); err != nil || format.Format != 1 {
		t.Errorf("format.json = %q", read("format.json"))
	}
	var resolved struct {
		Targets []struct {
			Name, Adapter, Model string
		} `json:"targets"`
	}
	if err := json.Unmarshal([]byte(read("plan.json")), &resolved); err != nil || len(resolved.Targets) != 1 || resolved.Targets[0].Model != "replay-model-1" {
		t.Errorf("resolved plan = %s", read("plan.json"))
	}
	if read("plan-source.json") != planText {
		t.Errorf("the plan wasn't copied exactly")
	}
	if read("cases/geo.json") != suiteText {
		t.Errorf("the case wasn't copied exactly")
	}
	if read("attempts/1/harness-output") != harnessOutput {
		t.Errorf("harness output changed: %q", read("attempts/1/harness-output"))
	}
	if got := strings.Split(strings.TrimSpace(read("attempts/1/events.jsonl")), "\n"); len(got) != len(events) || got[0] != evStart {
		t.Errorf("events = %q", got)
	}
	if !strings.Contains(read("attempts/1/request.json"), "Veloria") {
		t.Errorf("request not saved")
	}
	// The launch is recorded before it starts and again after.
	var phases []string
	sc := bufio.NewScanner(strings.NewReader(read("launches.jsonl")))
	for sc.Scan() {
		var l struct {
			Phase string `json:"phase"`
		}
		if err := json.Unmarshal(sc.Bytes(), &l); err != nil {
			t.Fatalf("launch log line %q: %v", sc.Text(), err)
		}
		phases = append(phases, l.Phase)
	}
	if strings.Join(phases, ",") != "starting,finished" {
		t.Errorf("launch log phases = %v", phases)
	}
	if !strings.Contains(read("grades.jsonl"), `"names-capital"`) {
		t.Errorf("grades = %q", read("grades.jsonl"))
	}

	// Folders 0700 and files 0600, everywhere in EvalSpan's folder.
	err := filepath.Walk(s.env["EVALSPAN_HOME"], func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		mode := info.Mode()
		switch {
		case mode&os.ModeSymlink != 0:
			t.Errorf("%s is a link", p)
		case info.IsDir() && mode.Perm() != 0o700:
			t.Errorf("folder %s has mode %o", p, mode.Perm())
		case !info.IsDir() && mode.Perm() != 0o600:
			t.Errorf("file %s has mode %o", p, mode.Perm())
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestEveryExitCodeOfRun(t *testing.T) {
	t.Parallel()
	pass := answerEvents("Port Amsel")
	fail := answerEvents("Lindmark")
	cutOff := []string{evStart, evSettings}
	cases := []struct {
		name    string
		events  []string
		suite   string
		answer  string
		prepare func(*sandbox)
		exit    int
		code    string
	}{
		{name: "0 passed", events: pass, answer: "y\n", exit: 0},
		{name: "1 a check failed", events: fail, answer: "y\n", exit: 1},
		{name: "2 invalid plan", events: pass, suite: `{"version": 1, "evals": []}`, answer: "y\n", exit: 2, code: "case_invalid"},
		{name: "3 incomplete", events: cutOff, answer: "y\n", exit: 3},
		{name: "5 refused", events: pass, answer: "n\n", exit: 5, code: "confirmation_declined"},
		{name: "6 EvalSpan failed", events: pass, answer: "y\n", exit: 6, code: "batch_unwritable", prepare: func(s *sandbox) {
			// EvalSpan's folder holds a file where its batches folder goes.
			if err := os.WriteFile(filepath.Join(s.env["EVALSPAN_HOME"], "batches"), nil, 0o600); err != nil {
				s.t.Fatal(err)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := newSandbox(t)
			replay := s.newReplayAdapter("replay", tc.events, "", 0)
			replay.register("replay")
			suite := oneCaseSuite
			if tc.suite != "" {
				suite = tc.suite
			}
			planPath := s.writePlan("plan.json", planFor(s.writeSuite("evals/geo.json", suite), "replay"))
			if tc.prepare != nil {
				tc.prepare(s)
			}
			res := s.runAnswering(tc.answer, "--json", "1", "run", planPath)
			if res.exit != tc.exit {
				t.Errorf("exit %d, want %d\nstdout: %s\nstderr: %s", res.exit, tc.exit, res.stdout, res.stderr)
			}
			env := parseEnvelope(t, res.commandOutput)
			if tc.code != "" {
				expectError(t, env, res.commandOutput, tc.exit, tc.code)
			} else {
				// ok means the command worked, not that checks passed.
				r := decodeResult(t, res.stdout)
				if r.ExitCode != tc.exit {
					t.Errorf("result exitCode %d, want %d", r.ExitCode, tc.exit)
				}
			}
			launched := replay.runs()
			if tc.exit >= 2 && tc.exit != 3 && launched != 0 {
				t.Errorf("exit %d still launched %d trials", tc.exit, launched)
			}
		})
	}
}

func TestARunMakesEvalSpansFolderPrivateAgain(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newReplayAdapter("replay", answerEvents("Port Amsel"), "", 0)
	replay.register("replay")
	planPath := s.writePlan("plan.json", planFor(s.writeSuite("evals/geo.json", oneCaseSuite), "replay"))
	// Others may read EvalSpan's folder; the next write makes it 0700 again.
	if err := os.Chmod(s.env["EVALSPAN_HOME"], 0o755); err != nil {
		t.Fatal(err)
	}
	// Control: preview writes nothing, so the folder stays as it is.
	if _, res := s.runJSON("preview", planPath); res.exit != 0 {
		t.Fatalf("preview: exit %d", res.exit)
	}
	if info, _ := os.Stat(s.env["EVALSPAN_HOME"]); info.Mode().Perm() != 0o755 {
		t.Errorf("preview changed the folder to %o", info.Mode().Perm())
	}
	if res := s.runAnswering("y\n", "--json", "1", "run", planPath); res.exit != 0 {
		t.Fatalf("run: exit %d\n%s", res.exit, res.stdout)
	}
	if info, _ := os.Stat(s.env["EVALSPAN_HOME"]); info.Mode().Perm() != 0o700 {
		t.Errorf("after run the folder is %o, want 700", info.Mode().Perm())
	}
}

func TestARunRefusesABatchesFolderOthersCanWrite(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newReplayAdapter("replay", answerEvents("Port Amsel"), "", 0)
	replay.register("replay")
	planPath := s.writePlan("plan.json", planFor(s.writeSuite("evals/geo.json", oneCaseSuite), "replay"))
	batches := filepath.Join(s.env["EVALSPAN_HOME"], "batches")
	if err := os.Mkdir(batches, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(batches, 0o777); err != nil {
		t.Fatal(err)
	}
	res := s.runAnswering("y\n", "--json", "1", "run", planPath)
	expectError(t, parseEnvelope(t, res.commandOutput), res.commandOutput, 2, "home_writable_by_others")
	if replay.runs() != 0 {
		t.Errorf("launched %d", replay.runs())
	}
	// Control: once it is private again, the same run launches.
	if err := os.Chmod(batches, 0o700); err != nil {
		t.Fatal(err)
	}
	if res := s.runAnswering("y\n", "--json", "1", "run", planPath); res.exit != 0 || replay.runs() != 1 {
		t.Errorf("private: exit %d, launches %d", res.exit, replay.runs())
	}
}

func TestALinkInPlaceOfHarnessOutputIsNeverFollowed(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	outside := s.writeFile("outside.txt", "the maintainer's own file\n", 0o644)
	replay := s.newReplayAdapter("replay", answerEvents("Port Amsel"), "", 0)
	rel, _ := filepath.Rel(s.dir, replay.fixture)
	data, _ := os.ReadFile(replay.fixture)
	s.writeFile(rel, strings.Replace(string(data), `"exit":0`, `"exit":0,"replaceOutputWithLinkTo":"`+outside+`"`, 1), 0o600)
	replay.register("replay")
	planPath := s.writePlan("plan.json", planFor(s.writeSuite("evals/geo.json", oneCaseSuite), "replay"))

	res := s.runAnswering("y\n", "--json", "1", "run", planPath)
	r := decodeResult(t, res.stdout)
	// The file the link points to is untouched, and the trial says why it
	// can't be trusted.
	if info, err := os.Stat(outside); err != nil || info.Mode().Perm() != 0o644 {
		t.Errorf("the linked file changed: %v %v", info.Mode(), err)
	}
	if trial := r.onlyTrial(t); res.exit != 3 || trial.Status != "adapter error" || !strings.Contains(trial.Problem, "harness output") {
		t.Errorf("exit %d, trial %+v", res.exit, trial)
	}
}
