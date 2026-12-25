package e2e

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestTheBatchFolderKeepsEverythingPrivately(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	events := []string{evStart, evSettings, evRequest, evResult, evAnswer, evUsage, evEnd}
	harnessOutput := "raw \x00 bytes from the harness\n{\"not\": \"parsed\"}"
	replay := s.newReplayAdapter("replay", events, harnessOutput, 0)
	replay.register("replay")
	suiteText := oneCaseSuite + "\n\n"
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
	var setupPhases []string
	for _, sr := range readJSONLines[setupLogRecord](t, filepath.Join(r.Folder, "setups.jsonl")) {
		if sr.Setup != 1 || sr.Problem != "" {
			t.Errorf("unexpected setup record %+v", sr)
		}
		setupPhases = append(setupPhases, sr.Phase)
	}
	if strings.Join(setupPhases, ",") != "starting,finished" {
		t.Errorf("setup log phases = %v", setupPhases)
	}
	if _, err := os.Lstat(filepath.Join(r.Folder, "setups")); !os.IsNotExist(err) {
		t.Errorf("expected no setups/ directory without a setup script: %v", err)
	}
	var phases []string
	sc := bufio.NewScanner(strings.NewReader(read("launches.jsonl")))
	for sc.Scan() {
		var l launchLogRecord
		if err := json.Unmarshal(sc.Bytes(), &l); err != nil {
			t.Fatalf("launch log line %q: %v", sc.Text(), err)
		}
		if l.Setup != 1 || l.Attempt != 1 {
			t.Errorf("unexpected launch record %+v", l)
		}
		phases = append(phases, l.Phase)
	}
	if strings.Join(phases, ",") != "starting,finished" {
		t.Errorf("launch log phases = %v", phases)
	}
	if !strings.Contains(read("grades.jsonl"), `"names-capital"`) {
		t.Errorf("grades = %q", read("grades.jsonl"))
	}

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
		finding string
	}{
		{name: "0 passed", events: pass, answer: "y\n", exit: 0, finding: "passed"},
		{name: "1 a check failed", events: fail, answer: "y\n", exit: 1, finding: "failed"},
		{name: "2 invalid plan", events: pass, suite: `{"version": 1, "evals": []}`, answer: "y\n", exit: 2, code: "case_invalid"},
		{name: "3 incomplete", events: cutOff, answer: "y\n", exit: 3, finding: "inconclusive"},
		{name: "4 failed and incomplete", events: fail[:len(fail)-1], answer: "y\n", exit: 4},
		{name: "5 refused", events: pass, answer: "n\n", exit: 5, code: "confirmation_declined"},
		{name: "6 EvalSpan failed", events: pass, answer: "y\n", exit: 6, code: "batch_unwritable", prepare: func(s *sandbox) {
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
				r := decodeResult(t, res.stdout)
				if r.ExitCode != tc.exit {
					t.Errorf("result exitCode %d, want %d", r.ExitCode, tc.exit)
				}
				if tc.exit == 4 && (r.Counts["failed"] != 1 || r.Counts["incompleteTrials"] != 1) {
					t.Errorf("exit 4 counts = %v", r.Counts)
				}
				if tc.finding != "" {
					if f := r.onlyTrial(t).Findings; len(f) != 1 || f[0].Check != "names-capital" || f[0].Outcome != tc.finding {
						t.Errorf("exit %d findings %+v, want names-capital %s", tc.exit, f, tc.finding)
					}
				}
			}
			wantLaunches := 1
			if tc.code != "" {
				wantLaunches = 0
			}
			if launched := replay.runs(); launched != wantLaunches {
				t.Errorf("exit %d launched %d trials, want %d", tc.exit, launched, wantLaunches)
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
	if err := os.Chmod(s.env["EVALSPAN_HOME"], 0o755); err != nil {
		t.Fatal(err)
	}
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
	if err := os.Chmod(batches, 0o700); err != nil {
		t.Fatal(err)
	}
	if res := s.runAnswering("y\n", "--json", "1", "run", planPath); res.exit != 0 || replay.runs() != 1 {
		t.Errorf("private: exit %d, launches %d", res.exit, replay.runs())
	}
}

func TestCannotLaunchWithoutPublishingTheBatchID(t *testing.T) {
	t.Parallel()
	s, replay, plan := confirmSetup(t)
	res := s.runInTerminal("y\n", "/bin/sh", "-c", `exec "$@" 2</dev/null`, "run", evalspanBin, "--json", "1", "run", plan)
	if res.exit != 6 || !strings.Contains(res.stdout, `"code":"batch_id_unwritable"`) || replay.runs() != 0 {
		t.Errorf("exit %d, launches %d, terminal %s", res.exit, replay.runs(), res.stdout)
	}
}

func TestARegisteredAdapterChangedAfterThePreviewIsNeverLaunched(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name           string
		replaceArgs    bool
		replaceProgram bool
		runs           int
	}{
		{name: "removed"},
		{name: "arguments replaced", replaceArgs: true},
		{name: "program replaced", replaceProgram: true},
		{name: "kept (control)", runs: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s, replay, planPath := workspaceSetup(t)
			commands := [][]string{{evalspanBin, "adapter", "remove", "replay"}}
			var replacement *replayAdapter
			var register []string
			switch {
			case tc.replaceArgs:
				replacement = s.newReplayAdapter("replacement", answerEvents("Port Amsel"), "", 0)
				register = replacement.command()
			case tc.replaceProgram:
				register = replay.command()
				register[0] = s.writeFile("replacement", "#!/bin/sh\nexec "+shellQuote(scriptedAdapterBin)+" \"$@\"\n", 0o700)
			case tc.runs == 1:
				commands = [][]string{{evalspanBin, "adapter", "list"}}
			}
			if register != nil {
				commands = append(commands, append([]string{evalspanBin, "adapter", "register", "replay"}, register...))
			}
			script := "set -e\nexport EVALSPAN_HOME=" + shellQuote(s.env["EVALSPAN_HOME"]) + "\n"
			for _, command := range commands {
				for _, arg := range command {
					script += shellQuote(arg) + " "
				}
				script += ">/dev/null\n"
			}
			s.writeFile("evals/setup.sh", script, 0o600)
			s.writeSuite("evals/geo.json", suiteWith(`"setup": "setup.sh",`, ""))
			s.writePlan("plan.json", planFor("evals/geo.json", "replay"))
			r, res := runConfirmed(t, s, planPath)
			trial := r.onlyTrial(t)
			if register != nil {
				entry := s.list()["replay"]
				if entry.Program != register[0] || !slices.Equal(entry.Args, register[1:]) {
					t.Fatalf("registered %q %q, want %q", entry.Program, entry.Args, register)
				}
			}
			if got := replay.runs(); got != tc.runs {
				t.Fatalf("replay log recorded %d runs, want %d: %+v", got, tc.runs, trial)
			}
			if replacement != nil && replacement.runs() != 0 {
				t.Fatalf("replacement launched: %+v", trial)
			}
			if tc.runs == 0 && (res.exit != 3 || trial.Status != "adapter error") {
				t.Errorf("exit %d, trial %+v", res.exit, trial)
			}
			if tc.runs == 1 && (res.exit != 0 || trial.Status != "completed") {
				t.Errorf("exit %d, trial %+v", res.exit, trial)
			}
		})
	}
}

func TestChangedFilesSurviveWorkspaceRemoval(t *testing.T) {
	t.Parallel()
	s, replay, plan := workspaceSetup(t)
	record := replay.recordWorkspace(answerEvents("Port Amsel"), map[string]string{
		"out/report.bin": "new\x00bytes", "fixtures/notes.txt": "rewritten", "link:alias": "out/report.bin",
	})
	s.writeSuite("evals/geo.json", suiteWith(`"files":["fixtures"],`, `{"name":"new","type":"file_exists","path":"out/report.bin"},
		{"name":"not new","type":"file_exists","path":"fixtures/notes.txt","exists":false}`))
	s.writePlan("plan.json", planFor("evals/geo.json", "replay"))
	r, res := runConfirmed(t, s, plan)
	if res.exit != 0 {
		t.Fatal(res.stdout)
	}
	base := filepath.Join(r.Folder, "attempts/1/changed-files")
	for name, want := range map[string]string{"out/report.bin": "new\x00bytes", "fixtures/notes.txt": "rewritten"} {
		path := filepath.Join(base, name)
		if data, err := os.ReadFile(path); err != nil || string(data) != want {
			t.Errorf("saved %s = %q, %v", name, data, err)
		}
		if info, err := os.Lstat(path); err != nil || info.Mode() != 0o600 {
			t.Errorf("saved %s: %v, %v", name, info, err)
		}
	}
	for _, path := range []string{readWorkspaceRecord(t, record).Workspace, filepath.Join(base, "fixtures/deep/map.txt"), filepath.Join(base, "alias")} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Errorf("unexpected retained path %s: %v", path, err)
		}
	}
}

func TestChangedFileStorageFailureStopsTheBatch(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newReplayAdapter("replay", answerEvents("Port Amsel"), "", 0)
	replay.recordWorkspace(answerEvents("Port Amsel"), map[string]string{"report.txt": "done"})
	batches := filepath.Join(s.env["EVALSPAN_HOME"], "batches")
	trigger := s.writeFile("obstruct", "1\n", 0o600)
	wrapper := s.writeFile("adapter-wrap.sh", "#!/bin/sh\nset -e\nif [ \"$1\" = run ] && [ -f "+shellQuote(trigger)+" ]; then\n  cd "+shellQuote(batches)+"/*/attempts/1 && touch changed-files\nfi\nexec "+shellQuote(replay.command()[0])+" "+strings.Join(func() []string {
		args := replay.command()[1:]
		out := make([]string, len(args))
		for i, a := range args {
			out[i] = shellQuote(a)
		}
		return out
	}(), " ")+" \"$@\"\n", 0o700)
	if env, res := s.runJSON("adapter", "register", "replay", wrapper); res.exit != 0 || !env.OK {
		t.Fatalf("register wrapper: %s%s", res.stdout, res.stderr)
	}
	s.writeFile("evals/fixtures/notes.txt", "north\n", 0o600)
	s.writeSuite("evals/geo.json", suiteWith("", `{"name":"made","type":"file_exists","path":"report.txt"}`))
	plan := s.writePlan("plan.json", planFor("evals/geo.json", "replay"))

	res := s.runAnswering("y\n", "--json", "1", "run", plan)
	env := parseEnvelope(t, res.commandOutput)
	expectError(t, env, res.commandOutput, 6, "batch_unwritable")
	if replay.runs() != 1 || env.Data != nil {
		t.Fatalf("expected one launch and no trial result, got %d launches: %s", replay.runs(), res.stdout)
	}

	if err := os.Remove(trigger); err != nil {
		t.Fatal(err)
	}
	r, res := runConfirmed(t, s, plan)
	if res.exit != 0 || r.Counts["passed"] != 1 {
		t.Fatalf("unobstructed destination: exit %d, %s", res.exit, res.stdout)
	}
	if data, err := os.ReadFile(filepath.Join(r.Folder, "attempts/1/changed-files/report.txt")); err != nil || string(data) != "done" {
		t.Errorf("saved report = %q, %v", data, err)
	}
}

func TestShowRejectsFileFindingsWithoutSupportingEvidence(t *testing.T) {
	t.Parallel()
	for _, check := range []string{`{"name":"made","type":"file_exists","path":"output","exists":false}`,
		`{"name":"read","type":"regex","pattern":"other","target":{"source":"file","path":"other.txt"}}`} {
		s, replay, plan := workspaceSetup(t)
		s.writeSuite("evals/geo.json", suiteWith(`"files":["other.txt"],`, check))
		s.writePlan("plan.json", planFor("evals/geo.json", "replay"))
		r, res := runConfirmed(t, s, plan)
		env, shown := s.runJSON("show", r.Batch)
		if res.exit != 0 || shown.exit != 0 || !env.OK {
			t.Fatal(shown.stdout)
		}
		original := string(env.Data)
		broken := []string{strings.Replace(original, `"created":[]`, `"created":null`, 1)}
		if strings.Contains(check, "file_exists") {
			broken = append(broken, strings.Replace(original, `"reads":"files"`, `"reads":"answer"`, 1))
		}
		for _, data := range broken {
			if err := os.WriteFile(filepath.Join(r.Folder, "result.json"), []byte(data), 0o600); err != nil {
				t.Fatal(err)
			}
			env, shown = s.runJSON("show", r.Batch)
			expectError(t, env, shown, 6, "batch_unreadable")
		}
		if replay.runs() != 1 {
			t.Errorf("launches = %d", replay.runs())
		}
	}
}

func TestShowRejectsDamagedResults(t *testing.T) {
	t.Parallel()
	s, replay, plan := confirmSetup(t)
	res := s.runAnswering("y\n", "--json", "1", "run", plan)
	r := decodeResult(t, res.stdout)
	env, shown := s.runJSON("show", r.Batch)
	if res.exit != 0 || shown.exit != 0 || !env.OK {
		t.Fatalf("control: %s", shown.stdout)
	}
	original := string(env.Data)
	for _, field := range []string{"created", "deleted", "notSaved"} {
		broken := strings.Replace(original, `"`+field+`":[]`, `"`+field+`":["../outside"]`, 1)
		if err := os.WriteFile(filepath.Join(r.Folder, "result.json"), []byte(broken), 0o600); err != nil {
			t.Fatal(err)
		}
		env, shown = s.runJSON("show", r.Batch)
		expectError(t, env, shown, 6, "batch_unreadable")
		if !strings.Contains(env.Error.Message, field) {
			t.Errorf("invalid %s not identified: %s", field, env.Error.Message)
		}
	}
	for _, broken := range []string{
		`{"format":1}`,
		strings.Replace(original, r.Batch, "b-20000101-000000-00000000", 1),
		strings.Replace(original, `"exitCode":0,`, "", 1),
		strings.Replace(original, `"failed":0`, `"failed":1`, 1),
		strings.Replace(original, `"findings":`, `"lost":`, 1),
		strings.Replace(original, `"outcome":"passed"`, `"outcome":"failed"`, 1),
		strings.Replace(original, `"cost":0,`, `"cost":null,`, 1),
	} {
		if err := os.WriteFile(filepath.Join(r.Folder, "result.json"), []byte(broken), 0o600); err != nil {
			t.Fatal(err)
		}
		env, shown = s.runJSON("show", r.Batch)
		expectError(t, env, shown, 6, "batch_unreadable")
	}
	if replay.runs() != 1 {
		t.Errorf("launches = %d", replay.runs())
	}
}

func TestAdapterStderrTruncationIsDisclosedAlongsideExitStatus(t *testing.T) {
	t.Parallel()
	s, replay, plan := confirmSetup(t)
	data, err := os.ReadFile(replay.fixture)
	if err != nil {
		t.Fatal(err)
	}
	fixture := strings.Replace(string(data), `"exit":0`, `"exit":9,"stderr":"`+strings.Repeat("x", 1<<20+1)+`"`, 1)
	if err := os.WriteFile(replay.fixture, []byte(fixture), 0o600); err != nil {
		t.Fatal(err)
	}
	res := s.runAnswering("y\n", "--json", "1", "run", plan)
	r := decodeResult(t, res.stdout)
	trial := r.onlyTrial(t)
	if res.exit != 3 || !strings.Contains(trial.Problem, "status 9") || !strings.Contains(trial.Problem, "stderr truncated") {
		t.Errorf("exit %d, trial %+v", res.exit, trial)
	}
	if info, err := os.Stat(filepath.Join(r.Folder, "attempts/1/adapter-stderr")); err != nil || info.Size() != 1<<20 {
		t.Errorf("saved stderr: %v, %v", info, err)
	}
}

func TestALinkInPlaceOfHarnessOutputIsNeverFollowed(t *testing.T) {
	t.Parallel()
	for _, field := range []string{"replaceOutputWithLinkTo", "replaceOutputWithHardLinkTo"} {
		t.Run(field, func(t *testing.T) {
			s := newSandbox(t)
			outside := s.writeFile("outside.txt", "the maintainer's own file\n", 0o644)
			replay := s.newReplayAdapter("replay", answerEvents("Port Amsel"), "", 0)
			data, err := os.ReadFile(replay.fixture)
			if err != nil {
				t.Fatal(err)
			}
			fixture := strings.Replace(string(data), `"exit":0`, `"exit":0,"`+field+`":"`+outside+`"`, 1)
			if err := os.WriteFile(replay.fixture, []byte(fixture), 0o600); err != nil {
				t.Fatal(err)
			}
			replay.register("replay")
			planPath := s.writePlan("plan.json", planFor(s.writeSuite("evals/geo.json", oneCaseSuite), "replay"))

			res := s.runAnswering("y\n", "--json", "1", "run", planPath)
			r := decodeResult(t, res.stdout)
			if info, err := os.Stat(outside); err != nil || info.Mode().Perm() != 0o644 {
				t.Errorf("the linked file changed: %v %v", info, err)
			}
			if trial := r.onlyTrial(t); res.exit != 3 || trial.Status != "adapter error" || !strings.Contains(trial.Problem, "harness output") {
				t.Errorf("exit %d, trial %+v", res.exit, trial)
			}

			if err := os.WriteFile(replay.fixture, data, 0o600); err != nil {
				t.Fatal(err)
			}
			res = s.runAnswering("y\n", "--json", "1", "run", planPath)
			if trial := decodeResult(t, res.stdout).onlyTrial(t); res.exit != 0 || trial.Status != "completed" {
				t.Errorf("no link: exit %d, trial %+v", res.exit, trial)
			}
			if got, err := os.ReadFile(outside); err != nil || string(got) != "the maintainer's own file\n" {
				t.Errorf("no link: the outside file changed: %q %v", got, err)
			}
		})
	}
}

func TestALinkInPlaceOfTheLaunchLogIsNeverWritten(t *testing.T) {
	t.Parallel()
	for _, linked := range []bool{true, false} {
		s := newSandbox(t)
		outsideText := "the maintainer's own file\n"
		outside := s.writeFile("outside.txt", outsideText, 0o644)
		replay := s.newReplayAdapter("replay", answerEvents("Port Amsel"), "", 0)
		if linked {
			data, err := os.ReadFile(replay.fixture)
			if err != nil {
				t.Fatal(err)
			}
			fixture := strings.Replace(string(data), `"exit":0`, `"exit":0,"hardLinkLaunchLogTo":"`+outside+`"`, 1)
			if err := os.WriteFile(replay.fixture, []byte(fixture), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		replay.register("replay")
		planPath := s.writePlan("plan.json", planFor(s.writeSuite("evals/geo.json", oneCaseSuite), "replay"))

		res := s.runAnswering("y\n", "--json", "1", "run", planPath)
		info, err := os.Stat(outside)
		data, _ := os.ReadFile(outside)
		if err != nil || info.Mode().Perm() != 0o644 || string(data) != outsideText {
			t.Errorf("linked %v: the outside file changed: %v %v %q", linked, info, err, data)
		}
		if linked && res.exit != 6 {
			t.Errorf("linked: exit %d, want 6\n%s", res.exit, res.stdout)
		}
		if !linked && res.exit != 0 {
			t.Errorf("not linked: exit %d\n%s", res.exit, res.stdout)
		}
	}
}

func TestShowOpensABatchSavedBeforeEffortAndUsageWereRecorded(t *testing.T) {
	t.Parallel()
	s, _, plan := confirmSetup(t)
	res := s.runAnswering("y\n", "--json", "1", "run", plan)
	r := decodeResult(t, res.stdout)
	saved := filepath.Join(r.Folder, "result.json")
	data, err := os.ReadFile(saved)
	if err != nil {
		t.Fatal(err)
	}
	var result map[string]any
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatal(err)
	}
	var broken map[string]any
	if err := json.Unmarshal(data, &broken); err != nil {
		t.Fatal(err)
	}
	trialOf(broken)["usage"].(map[string]any)["cost"] = nil
	delete(trialOf(broken), "costUnknown")
	brokenData, _ := json.MarshalIndent(broken, "", "  ")
	if err := os.WriteFile(saved, brokenData, 0o600); err != nil {
		t.Fatal(err)
	}
	if env, shown := s.runJSON("show", r.Batch); shown.exit == 0 || env.OK {
		t.Errorf("control: a usage with no cost and no reason opened: exit %d\n%s", shown.exit, shown.stdout)
	}
	for _, e := range result["evaluations"].([]any) {
		for _, tr := range e.(map[string]any)["trials"].([]any) {
			delete(tr.(map[string]any), "effort")
			delete(tr.(map[string]any), "effortSource")
			delete(tr.(map[string]any), "usage")
			delete(tr.(map[string]any), "costUnknown")
		}
	}
	older, _ := json.MarshalIndent(result, "", "  ")
	if err := os.WriteFile(saved, older, 0o600); err != nil {
		t.Fatal(err)
	}
	env, shown := s.runJSON("show", r.Batch)
	if shown.exit != 0 || !env.OK {
		t.Fatalf("a result saved without effort and usage can't be opened: exit %d\n%s", shown.exit, shown.stdout)
	}
	var trial struct {
		Evaluations []struct {
			Trials []struct {
				Effort *string `json:"effort"`
				Usage  *any    `json:"usage"`
			} `json:"trials"`
		} `json:"evaluations"`
	}
	decodeData(t, env, &trial)
	if got := trial.Evaluations[0].Trials[0]; got.Effort != nil || got.Usage != nil {
		t.Errorf("unknown effort and usage came back as %v and %v", got.Effort, got.Usage)
	}
}

func TestShowChecksSavedUsageAgainstItsReason(t *testing.T) {
	t.Parallel()
	s, _, plan := confirmSetup(t)
	res := s.runAnswering("y\n", "--json", "1", "run", plan)
	r := decodeResult(t, res.stdout)
	saved := filepath.Join(r.Folder, "result.json")
	original, err := os.ReadFile(saved)
	if err != nil {
		t.Fatal(err)
	}
	opens := func(change func(trial, usage map[string]any)) (bool, string) {
		t.Helper()
		var result map[string]any
		if err := json.Unmarshal(original, &result); err != nil {
			t.Fatal(err)
		}
		trial := trialOf(result)
		change(trial, trial["usage"].(map[string]any))
		data, err := json.MarshalIndent(result, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(saved, data, 0o600); err != nil {
			t.Fatal(err)
		}
		env, shown := s.runJSON("show", r.Batch)
		plain := s.run("show", r.Batch)
		if shown.exit != 0 || !env.OK {
			expectError(t, env, shown, 6, "batch_unreadable")
			return false, ""
		}
		if plain.exit != 0 {
			t.Errorf("JSON show opened the batch and plain show exited %d: %s", plain.exit, plain.stderr)
		}
		return true, plain.stdout
	}
	for _, tc := range []struct {
		name   string
		change func(trial, usage map[string]any)
		opens  bool
		plain  string
	}{
		{"zero counts and cost (control)", func(_, u map[string]any) { u["inputTokens"], u["outputTokens"], u["cost"] = 0, 0, 0 }, true, "  usage: 0 input and 0 output tokens, cost $0\n"},
		{"negative input tokens", func(_, u map[string]any) { u["inputTokens"] = -1 }, false, ""},
		{"negative output tokens", func(_, u map[string]any) { u["outputTokens"] = -1 }, false, ""},
		{"negative cost", func(_, u map[string]any) { u["cost"] = -0.5 }, false, ""},
		{"negative zero cost from an older batch (control)", func(_, u map[string]any) { u["cost"] = json.Number("-0") }, true, "  usage: 12 input and 7 output tokens, cost $0\n"},
		{"unknown counts (control)", func(_, u map[string]any) { u["inputTokens"], u["outputTokens"] = nil, nil }, true, "  usage: unknown input and unknown output tokens, cost $0\n"},
		{"missing cost with a reason (control)", func(tr, u map[string]any) {
			u["cost"], tr["costUnknown"] = nil, "the adapter listed the cost as missing"
		}, true,
			"  usage: 12 input and 7 output tokens, cost unknown: the adapter listed the cost as missing\n"},
		{"missing cost, reason left out", func(tr, u map[string]any) { u["cost"] = nil; delete(tr, "costUnknown") }, false, ""},
		{"missing cost, null reason", func(tr, u map[string]any) { u["cost"], tr["costUnknown"] = nil, nil }, false, ""},
		{"missing cost, empty reason", func(tr, u map[string]any) { u["cost"], tr["costUnknown"] = nil, "" }, false, ""},
		{"missing cost, blank reason", func(tr, u map[string]any) { u["cost"], tr["costUnknown"] = nil, " \t\n" }, false, ""},
		{"zero cost with a reason", func(tr, _ map[string]any) { tr["costUnknown"] = "the adapter listed the cost as missing" }, false, ""},
		{"no usage with a reason (control)", func(tr, _ map[string]any) { tr["usage"], tr["costUnknown"] = nil, "the adapter reported no usage" }, true, "  usage: unknown: the adapter reported no usage\n"},
		{"no usage, blank reason", func(tr, _ map[string]any) { tr["usage"], tr["costUnknown"] = nil, "  " }, false, ""},
		{"legacy: usage and reason left out", func(tr, _ map[string]any) { delete(tr, "usage"); delete(tr, "costUnknown") }, true, ""},
		{"legacy: usage and reason both null", func(tr, _ map[string]any) { tr["usage"], tr["costUnknown"] = nil, nil }, true, ""},
	} {
		got, plain := opens(tc.change)
		if got != tc.opens {
			t.Errorf("%s: opened %v, want %v", tc.name, got, tc.opens)
			continue
		}
		if tc.opens && tc.plain != "" && !strings.Contains(plain, tc.plain) {
			t.Errorf("%s: plain show lacks %q:\n%s", tc.name, tc.plain, plain)
		}
		if tc.opens && tc.plain == "" && strings.Contains(plain, "usage:") {
			t.Errorf("%s: plain show invents usage:\n%s", tc.name, plain)
		}
	}
}

func trialOf(result map[string]any) map[string]any {
	return result["evaluations"].([]any)[0].(map[string]any)["trials"].([]any)[0].(map[string]any)
}
