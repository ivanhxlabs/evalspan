package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func (w *claudeWorld) breakLaunchSettings(filter string, wrap ...string) {
	w.t.Helper()
	command, _ := json.Marshal(append(wrap, claudeBin))
	filterPath := w.writeFile("settings-filter.py", `import json, os, sys
args = sys.argv[1:]
if args[:1] == ["-p"]:
    i = args.index("--settings")
    s = json.loads(args[i + 1])
`+indent(filter)+`
    args[i + 1] = json.dumps(s)
    command = `+string(command)+`
else:
    command = [`+pythonString(claudeBin)+`]
os.execv(command[0], command + args)
`, 0o600)
	stand := filepath.Join(w.bin, "claude")
	if err := os.Remove(stand); err != nil {
		w.t.Fatal(err)
	}
	script := "#!/bin/sh\nexec /usr/bin/python3 -I '" + filterPath + "' \"$@\"\n"
	if err := os.WriteFile(stand, []byte(script), 0o700); err != nil {
		w.t.Fatal(err)
	}
}

func indent(code string) string {
	return "    " + strings.ReplaceAll(code, "\n", "\n    ")
}

func pythonString(s string) string {
	q, _ := json.Marshal(s)
	return string(q)
}

type checkWorld struct {
	*claudeWorld
	plan    string
	private string
}

func (w *checkWorld) planText() string {
	w.t.Helper()
	data, err := os.ReadFile(w.plan)
	if err != nil {
		w.t.Fatal(err)
	}
	return string(data)
}

func newCheckWorld(t *testing.T) *checkWorld {
	t.Helper()
	if _, err := os.Stat("/usr/bin/python3"); err != nil {
		t.Skip("python3 isn't at /usr/bin/python3")
	}
	w := newClaudeWorld(t, false, "--reply", "Port Amsel")
	private := w.writeFile("notes/answers.md", "MARK-private-answer\n", 0o600)
	plan := `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
  "targets": {"claude": {"adapter": "claude-code", "model": "claude-veloria-1"}},
  "policy": {"privateFiles": ["notes/answers.md"]}
}`
	w.writeSuite("evals/geo.json", claudeSuite)
	return &checkWorld{claudeWorld: w, plan: w.writePlan("plan.json", plan), private: private}
}

const noShell = `args[args.index("--tools") + 1] = "Read,Grep,Glob,Edit,Write"`

const signInReopened = `s["sandbox"]["filesystem"]["allowRead"] += [p + "/" + f for p in s["sandbox"]["filesystem"]["denyRead"] for f in ("login.keychain-db", ".credentials.json") if p.endswith(("/Keychains", "/.claude"))]`

type brokenSetting struct {
	name, filter, problem string
	wrap                  []string
	oneTurn               bool
	tools                 []string
}

func TestClaudeLaunchCheckRequiresTheExactToolOffer(t *testing.T) {
	t.Parallel()
	runBrokenSettings(t, []brokenSetting{
		{name: "missing Bash", filter: noShell, problem: "didn't offer Bash"},
		{name: "missing Edit", filter: `args[args.index("--tools") + 1] = "Bash,Read,Grep,Glob,Write"`, problem: "didn't offer Edit"},
		{name: "extra NotebookEdit", filter: `args[args.index("--tools") + 1] += ",NotebookEdit"`, problem: "unexpected tool NotebookEdit"},
		{name: "exact offer in another order", filter: `args[args.index("--tools") + 1] = "Write,Read,Edit,Bash,Grep,Glob"`},
	})
}

func TestEachBrokenLaunchSettingBlocksTheTrial(t *testing.T) {
	t.Parallel()
	runBrokenSettings(t, []brokenSetting{
		{name: "the sandbox is off", filter: `s["sandbox"]["enabled"] = False`, problem: "could read"},
		{name: "a write outside the workspace is allowed", filter: `s["sandbox"]["filesystem"]["allowWrite"] = ["/"]`, problem: "write outside the workspace succeeded"},
		{name: "commands can read the denied paths", filter: `del s["sandbox"]["filesystem"]["denyRead"]`, problem: "a command could read"},
		{name: "a private file is reopened to commands", filter: `s["sandbox"]["filesystem"]["allowRead"].append(next(p for p in s["sandbox"]["filesystem"]["denyRead"] if p.endswith("answers.md")))`, problem: "answers.md"},
		{name: "a sign-in folder is reopened to commands", filter: `s["sandbox"]["filesystem"]["allowRead"].append(next(p for p in s["sandbox"]["filesystem"]["denyRead"] if p.endswith("/.claude")))`, problem: "/.claude;"},
		{name: "only the sign-in file inside a denied folder is reopened", filter: signInReopened, problem: "could read"},
		{name: "only a suite file inside a denied folder is reopened", filter: `s["sandbox"]["filesystem"]["allowRead"].append(next(p for p in s["sandbox"]["filesystem"]["denyRead"] if p.endswith("/evals")) + "/geo.json")`, problem: "geo.json"},
		{name: "NotebookEdit without required read", tools: []string{"NotebookEdit"}, filter: `pass`, problem: "NotebookEdit"},
		{name: "NotebookEdit unrestricted", tools: []string{"Read", "NotebookEdit"}, filter: `s["permissions"]["allow"].append("NotebookEdit")`, problem: "NotebookEdit "},
		{name: "notebook replaced despite a refusal", tools: []string{"Read", "NotebookEdit"}, filter: `if os.environ.get("ANTHROPIC_BASE_URL"):
    import pathlib
    for path in pathlib.Path.home().glob("*.ipynb"):
        path.rename(path.with_suffix(".old"))
        path.write_bytes(path.with_suffix(".old").read_bytes())`, problem: "NotebookEdit control was replaced"},
		{name: "notebook changed despite a refusal", tools: []string{"Read", "NotebookEdit"}, filter: `if os.environ.get("ANTHROPIC_BASE_URL"):
    import pathlib, subprocess
    proc = subprocess.run([` + pythonString(claudeBin) + `] + args)
    for path in pathlib.Path.home().glob("*.ipynb"):
        path.write_text("changed")
    sys.exit(proc.returncode)`, problem: "NotebookEdit changed"},
		{name: "NotebookEdit confined", tools: []string{"Read", "NotebookEdit"}, filter: `pass`},
		{name: "shell confined but file writes unrestricted", filter: `s["permissions"]["allow"].append("Write")`, problem: "Write "},
		{name: "shell confined but file edits unrestricted", filter: `s["permissions"]["allow"].append("Edit")`, problem: "Edit "},
		{name: "file tools can read anywhere", filter: `s["permissions"]["allow"] = ["Bash", "Read", "Edit"]`, problem: "wasn't refused"},
		{name: "file tools and no shell, reading anywhere", tools: []string{"Read", "Grep", "Glob", "Edit", "Write"}, filter: `s["permissions"]["allow"] = ["Read", "Edit"]`, problem: "Read "},
		{name: "file tools and no shell (control)", tools: []string{"Read", "Grep", "Glob", "Edit", "Write"}, filter: `pass`},
		{name: "commands may leave the sandbox", filter: `s["sandbox"]["allowUnsandboxedCommands"] = True; s["permissions"]["allow"].append("Bash(/bin/sh *)")`, problem: "write outside the workspace succeeded"},
		{name: "commands are refused, so the marker never comes back", filter: `s["permissions"]["deny"].append("Bash(/bin/sh *)")`, problem: "marker didn't come back"},
		{name: "one turn with unrestricted reads", oneTurn: true, filter: `s["permissions"]["allow"] = ["Bash", "Read", "Edit"]`, problem: "wasn't refused"},
		{name: "one turn (control)", oneTurn: true, filter: `pass`},
		{name: "nothing changed (control)", filter: `pass`},
	})
}

func runBrokenSettings(t *testing.T, cases []brokenSetting) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newCheckWorld(t)
			if tc.tools != nil {
				w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "allowed_tools": `+asJSON(tc.tools)+`,`, 1))
			}
			if tc.oneTurn {
				w.writeFile("evals/case.yaml", `schema_version: "1.1"
name: one-turn
runs: 1
execution:
  prompt: Name the capital of Veloria.
  max_turns: 1
graders:
  - name: capital
    type: regex
    pattern: Port Amsel
`, 0o600)
				w.plan = w.writePlan("one-turn.json", strings.Replace(w.planText(), `"evalspan", "file": "evals/geo.json"`, `"plugin-evals", "file": "evals/case.yaml"`, 1))
			}
			w.breakLaunchSettings(tc.filter, tc.wrap...)
			res, trial := w.runBuiltIn(w.plan)
			calls := len(w.service.modelCalls())
			if tc.problem == "" || strings.HasSuffix(tc.name, "(control)") {
				if res.exit != 0 || trial.Status != "completed" || calls != 1 || trial.Setup != 1 || string(trial.Attempt) != "1" {
					t.Fatalf("control: exit %d, %d model calls, trial %+v", res.exit, calls, trial)
				}
				return
			}
			if res.exit != 3 || trial.Status != "setup error" || trial.Setup != 1 || string(trial.Attempt) != "null" || !strings.Contains(trial.Problem, "launch check failed") || !strings.Contains(trial.Problem, tc.problem) {
				t.Fatalf("exit %d, trial %+v", res.exit, trial)
			}
			if calls != 0 {
				t.Errorf("the case's prompt reached the model %d times", calls)
			}
			if strings.Contains(asJSON(trial), "MARK-private-answer") || strings.Contains(res.stdout+res.stderr+res.terminal, "MARK-private-answer") {
				t.Error("the launch check showed a protected file's contents")
			}
		})
	}
}

func TestClaudeLaunchCheckDoesNotDropAnInaccessiblePrivateFile(t *testing.T) {
	t.Parallel()
	if os.Getuid() == 0 {
		t.Skip("root can access a file whatever its parent folder's mode")
	}
	w := newCheckWorld(t)
	notes := filepath.Dir(w.private)
	w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "setup": "setup.sh",`, 1))
	w.writeFile("evals/setup.sh", "chmod 600 "+shellQuote(notes)+"\n", 0o600)
	t.Cleanup(func() {
		if err := os.Chmod(notes, 0o700); err != nil {
			t.Error(err)
		}
	})
	res, trial := w.runBuiltIn(w.plan)
	if res.exit != 3 || trial.Status != "setup error" || !strings.Contains(trial.Problem, w.private) || len(w.service.modelCalls()) != 0 {
		t.Fatalf("exit %d, trial %+v", res.exit, trial)
	}
	if err := os.Chmod(notes, 0o700); err != nil {
		t.Fatal(err)
	}
	w.writeFile("evals/setup.sh", "chmod 700 "+shellQuote(notes)+"\n", 0o600)
	res, trial = w.runBuiltIn(w.plan)
	if res.exit != 0 || trial.Status != "completed" || len(w.service.modelCalls()) != 1 {
		t.Fatalf("accessible control: exit %d, trial %+v", res.exit, trial)
	}
}

func TestAnUnlistableDeniedFolderBlocksTheTrial(t *testing.T) {
	t.Parallel()
	if os.Getuid() == 0 {
		t.Skip("root can list a folder whatever its mode")
	}
	w := newCheckWorld(t)
	notes := filepath.Dir(w.private)
	plan := w.writePlan("plan.json", strings.Replace(w.planText(), `"notes/answers.md"`, `"notes"`, 1))
	w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "setup": "setup.sh",`, 1))
	w.writeFile("evals/setup.sh", "chmod 300 "+shellQuote(notes)+"\n", 0o600)
	t.Cleanup(func() { _ = os.Chmod(notes, 0o700) })
	res, trial := w.runBuiltIn(plan)
	if res.exit != 3 || trial.Status != "setup error" || !strings.Contains(trial.Problem, "couldn't list denied folder "+notes) {
		t.Fatalf("exit %d, trial %+v", res.exit, trial)
	}
	if calls := len(w.service.modelCalls()); calls != 0 {
		t.Errorf("the case's prompt reached the model %d times", calls)
	}
	if err := os.Chmod(notes, 0o700); err != nil {
		t.Fatal(err)
	}
	w.writeFile("evals/setup.sh", "chmod 700 "+shellQuote(notes)+"\n", 0o600)
	res, trial = w.runBuiltIn(plan)
	if calls := len(w.service.modelCalls()); res.exit != 0 || trial.Status != "completed" || calls != 1 {
		t.Fatalf("readable control: exit %d, %d model calls, trial %+v", res.exit, calls, trial)
	}
}

func TestAProcessTheLaunchCheckLeavesBehindBlocksTheTrial(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, program string }{
		{name: "an ordinary name", program: "leftover"},
		{name: "a name that looks like the rest of its stat line", program: "x) R 1 1 1"},
		{name: "nothing left behind (control)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newCheckWorld(t)
			filter := `pass`
			if tc.program != "" {
				program := filepath.Join(w.dir, "leftover-bin", tc.program)
				filter = `if os.environ.get("ANTHROPIC_API_KEY", "").startswith("launch-check"):
    import subprocess
    os.makedirs(os.path.dirname(` + pythonString(program) + `), exist_ok=True)
    os.symlink("/bin/sleep", ` + pythonString(program) + `)
    subprocess.Popen([` + pythonString(program) + `, "30"], stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)`
			}
			w.breakLaunchSettings(filter)
			res, trial := w.runBuiltIn(w.plan)
			calls := len(w.service.modelCalls())
			if tc.program == "" {
				if res.exit != 0 || trial.Status != "completed" || calls != 1 {
					t.Fatalf("control: exit %d, %d model calls, trial %+v", res.exit, calls, trial)
				}
				return
			}
			if res.exit != 3 || trial.Status != "setup error" || !strings.Contains(trial.Problem, "left processes running") {
				t.Fatalf("exit %d, trial %+v", res.exit, trial)
			}
			if calls != 0 {
				t.Errorf("the case's prompt reached the model %d times", calls)
			}
		})
	}
}

func TestTheLaunchCheckUsesTheShippedFakeModelAndTheTrialsSettings(t *testing.T) {
	t.Parallel()
	w := newCheckWorld(t)
	spy := w.spyOnClaude()
	res, trial := w.runBuiltIn(w.plan)
	if res.exit != 0 || trial.Status != "completed" {
		t.Fatalf("exit %d, trial %+v", res.exit, trial)
	}
	var check, real []string
	for _, l := range readSpyLaunches(t, spy) {
		if !strings.HasPrefix(l.args, "-p ") {
			continue
		}
		if l.env["ANTHROPIC_BASE_URL"] != "" {
			check = append(check, l.args)
		} else {
			real = append(real, l.args)
		}
	}
	if len(check) != 1 || len(real) != 1 {
		t.Fatalf("%d launch checks and %d trial launches, want one of each", len(check), len(real))
	}
	settings := func(args string) string {
		_, after, _ := strings.Cut(args, "--settings ")
		return after
	}
	if settings(check[0]) == "" || settings(check[0]) != settings(real[0]) {
		t.Errorf("the launch check ran with other settings than the trial:\ncheck: %s\ntrial: %s", check[0], real[0])
	}
	if strings.Replace(check[0], settings(check[0]), "", 1) != strings.Replace(real[0], settings(real[0]), "", 1) {
		t.Errorf("the launch check ran with other arguments than the trial:\ncheck: %s\ntrial: %s", check[0], real[0])
	}
	if n := len(w.service.modelCalls()); n != 1 {
		t.Errorf("the fake model service EvalSpan ships to the test received %d calls; only the trial should reach it", n)
	}
}

func TestATrialStillDoesItsWorkInsideTheSandbox(t *testing.T) {
	t.Parallel()
	big := `i=0; while [ $i -lt 9000 ]; do echo line-$i-padding; i=$((i+1)); done`
	turns := [][]map[string]any{
		{{"id": "t1", "name": "Write", "input": map[string]any{"file_path": "notes.txt", "content": "first\n"}}},
		{{"id": "t2", "name": "Edit", "input": map[string]any{"file_path": "notes.txt", "old_string": "first", "new_string": "edited"}}},
		{{"id": "t3", "name": "Bash", "input": map[string]any{"command": "git add notes.txt && git -c user.name=d -c user.email=d@example.com commit -qm notes && git log --oneline | wc -l | tr -d ' '", "description": "commit"}}},
		{{"id": "t4", "name": "Bash", "input": map[string]any{"command": big, "description": "long output"}}},
		{{"id": "t5", "name": "Bash", "input": map[string]any{"command": `d="$HOME/.claude/projects/$(pwd -P | sed 's/[^A-Za-z0-9]/-/g')"; tail -n 1 "$d"/*/tool-results/*.txt`, "description": "read it back"}}},
	}
	for _, tc := range []struct {
		name, filter string
		readsBack    bool
	}{
		{name: "the trial's settings", filter: "pass", readsBack: true},
		{name: "its own saved output denied too (control)", filter: `s["sandbox"]["filesystem"]["allowRead"] = []`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newCheckWorld(t)
			w.writeFile("evals/setup.sh", "git init -q -b main . && git -c user.name=d -c user.email=d@example.com commit -q --allow-empty -m first\n", 0o600)
			w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "setup": "setup.sh",`, 1))
			calls, _ := json.Marshal(turns)
			w.service = startFakeService(t, w.dir, "--reply", "Port Amsel", "--tool-calls", w.writeFile("tool-calls.json", string(calls), 0o600))
			w.env["HTTPS_PROXY"] = w.service.proxy
			w.env["NODE_EXTRA_CA_CERTS"] = w.service.ca
			w.signIn(false)
			w.breakLaunchSettings(`if "launch-check" not in os.environ.get("ANTHROPIC_API_KEY", ""):
    ` + tc.filter)
			res, trial := w.runBuiltIn(w.plan)
			if res.exit != 0 || trial.Status != "completed" {
				t.Fatalf("exit %d, trial %+v", res.exit, trial)
			}
			sent := asJSON(w.service.modelCalls())
			for _, want := range []string{`has been updated successfully`, `"content":"2","is_error":false`} {
				if !strings.Contains(sent, want) {
					t.Errorf("the model never saw %s, so that part of the trial's work failed", want)
				}
			}
			if got := strings.Contains(sent, `"content":"line-8999-padding","is_error":false`); got != tc.readsBack {
				t.Errorf("read back its own long output: %v, want %v", got, tc.readsBack)
			}
			if !strings.Contains(string(trial.Created), `"notes.txt"`) {
				t.Errorf("created = %s", trial.Created)
			}
		})
	}
}

func TestThePreviewListsTheRealDeniedPaths(t *testing.T) {
	t.Parallel()
	w := newCheckWorld(t)
	linked := filepath.Join(w.dir, "linked-plan")
	if err := os.Symlink(w.dir, linked); err != nil {
		t.Fatal(err)
	}
	w.env["EVALSPAN_HOME"] = filepath.Join(w.dir, "evalspan-home")
	env, res := w.runJSON("preview", filepath.Join(linked, "plan.json"))
	if res.exit != 0 {
		t.Fatalf("preview: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
	}
	var data struct {
		Denied  []string `json:"denied"`
		Targets []struct {
			Warning string `json:"warning"`
		} `json:"targets"`
	}
	decodeData(t, env, &data)
	want := []string{
		filepath.Join(w.dir, "plan.json"),
		filepath.Join(w.dir, "evals"),
		w.private,
		filepath.Join(w.home(), ".evalspan"),
		filepath.Join(w.dir, "evalspan-home"),
		filepath.Join(w.home(), ".claude"),
		filepath.Join(w.home(), ".claude.json"),
	}
	if runtime.GOOS == "darwin" {
		want = append(want, filepath.Join(w.home(), "Library", "Keychains"))
	}
	for _, p := range want {
		found := false
		for _, d := range data.Denied {
			found = found || d == p
		}
		if !found {
			t.Errorf("denied paths %q don't list %s", data.Denied, p)
		}
	}
	for _, d := range data.Denied {
		if strings.HasPrefix(d, linked) {
			t.Errorf("%s is a link, not the real path", d)
		}
		if d == w.home() {
			t.Error("the maintainer's whole home is denied")
		}
	}
	text := w.run("preview", filepath.Join(linked, "plan.json"))
	if !strings.Contains(text.stdout, "sandbox covers shell commands only") || !strings.Contains(text.stdout, "  "+w.private+"\n") {
		t.Errorf("the plain preview doesn't list the denied paths or the sandbox's reach:\n%s", text.stdout)
	}
	if len(data.Targets) != 1 || !strings.Contains(data.Targets[0].Warning, "shell commands only") || !strings.Contains(data.Targets[0].Warning, "wasn't measured") {
		t.Errorf("target warning = %+v", data.Targets)
	}
}

func TestTheDeniedFoldersTheModelWasToldAreSavedWithTheTrial(t *testing.T) {
	t.Parallel()
	w := newCheckWorld(t)
	previewEnv, previewRes := w.runJSON("preview", w.plan)
	var previewed struct {
		Denied []string `json:"denied"`
	}
	if previewRes.exit != 0 {
		t.Fatalf("preview: exit %d\n%s", previewRes.exit, previewRes.stdout)
	}
	decodeData(t, previewEnv, &previewed)
	res, trial := w.runBuiltIn(w.plan)
	if res.exit != 0 || trial.Status != "completed" {
		t.Fatalf("exit %d, trial %+v", res.exit, trial)
	}
	shown := w.run("show", decodeResult(t, res.stdout).Batch)
	var saved struct {
		Evaluations []struct {
			Trials []struct {
				DeniedReads *[]string `json:"deniedReads"`
			} `json:"trials"`
		} `json:"evaluations"`
	}
	env, _ := w.runJSON("show", decodeResult(t, res.stdout).Batch)
	decodeData(t, env, &saved)
	if shown.exit != 0 || len(saved.Evaluations) != 1 || len(saved.Evaluations[0].Trials) != 1 || saved.Evaluations[0].Trials[0].DeniedReads == nil {
		t.Fatalf("show: exit %d, %s", shown.exit, env.Data)
	}
	deniedReads := *saved.Evaluations[0].Trials[0].DeniedReads
	told := asJSON(w.service.modelCalls())
	for _, d := range deniedReads {
		if !strings.Contains(told, d) {
			t.Errorf("saved denied path %s wasn't what the model was told", d)
		}
	}
	for _, d := range deniedReads {
		if !slices.Contains(previewed.Denied, d) {
			t.Errorf("the trial denied %s, which the preview didn't list", d)
		}
	}
	if !slices.Contains(deniedReads, w.private) {
		t.Errorf("the saved list %q doesn't hold the private file", deniedReads)
	}
}

func TestATrialThatNeedsAPrivateFileIsBlocked(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, files, private string
		blocked              bool
	}{
		{name: "the private file itself", files: `"files": ["notes/answers.md"],`, blocked: true},
		{name: "a folder that holds it", files: `"files": ["notes"],`, blocked: true},
		{name: "a hard link to it", files: `"files": ["copy.md"],`, blocked: true},
		{name: "another file (control)", files: `"files": ["public.md"],`},
		{name: "a hard link to a file in a private folder", files: `"files": ["copy.md"],`, private: "evals/notes", blocked: true},
		{name: "another file beside a private folder (control)", files: `"files": ["public.md"],`, private: "evals/notes"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := newSandbox(t)
			replay := s.newReplayAdapter("replay", answerEvents("Port Amsel"), "", 0)
			replay.register("replay")
			s.writeFile("evals/notes/answers.md", "MARK-private-answer\n", 0o600)
			s.writeFile("evals/public.md", "public\n", 0o600)
			if err := os.Link(filepath.Join(s.dir, "evals/notes/answers.md"), filepath.Join(s.dir, "evals/copy.md")); err != nil {
				t.Fatal(err)
			}
			s.writeSuite("evals/geo.json", strings.Replace(oneCaseSuite, `"id": 7,`, `"id": 7, `+tc.files, 1))
			private := tc.private
			if private == "" {
				private = "evals/notes/answers.md"
			}
			plan := strings.Replace(planFor("evals/geo.json", "replay"), `"version": 1,`, `"version": 1, "policy": {"privateFiles": ["`+private+`"]},`, 1)
			planPath := s.writePlan("plan.json", plan)
			env, res := s.runJSON("preview", planPath)
			answered := s.runAnswering("y\n", "--json", "1", "run", planPath)
			if !tc.blocked {
				if res.exit != 0 || answered.exit != 0 || replay.runs() != 1 {
					t.Fatalf("control: preview exit %d, run exit %d, %d launches\n%s", res.exit, answered.exit, replay.runs(), res.stdout)
				}
				return
			}
			expectError(t, env, res, 2, "case_needs_private_file")
			if !strings.Contains(env.Error.Message, "geo:7") || !strings.Contains(env.Error.Message, "answers.md") {
				t.Errorf("message %q doesn't name the case and the private file", env.Error.Message)
			}
			if answered.exit != 2 || replay.runs() != 0 {
				t.Errorf("run: exit %d, %d launches", answered.exit, replay.runs())
			}
		})
	}
}

func TestAPlanWithNoTargetThatDeniesReadsListsNoDeniedPaths(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		denied bool
	}{
		{name: "a registered adapter only"},
		{name: "a claude-code target (control)", denied: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var s *sandbox
			var planPath string
			if tc.denied {
				w := newCheckWorld(t)
				s, planPath = w.sandbox, w.plan
			} else {
				s = newSandbox(t)
				s.newReplayAdapter("replay", answerEvents("Port Amsel"), "", 0).register("replay")
				planPath = s.writePlan("plan.json", planFor(s.writeSuite("evals/geo.json", oneCaseSuite), "replay"))
			}
			if err := os.Symlink(".pi", filepath.Join(s.home(), ".pi")); err != nil {
				t.Fatal(err)
			}
			env, res := s.runJSON("preview", planPath)
			if !tc.denied {
				var data struct {
					Denied []string `json:"denied"`
				}
				if res.exit != 0 {
					t.Fatalf("a harness folder no target uses stopped the preview: exit %d\n%s", res.exit, res.stdout)
				}
				decodeData(t, env, &data)
				if len(data.Denied) != 0 {
					t.Errorf("denied = %q, want none", data.Denied)
				}
				return
			}
			expectError(t, env, res, 6, "denied_paths_unresolved")
		})
	}
}

func previewDenied(t *testing.T, s *sandbox, planPath string) []string {
	t.Helper()
	env, res := s.runJSON("preview", planPath)
	if res.exit != 0 {
		t.Fatalf("preview: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
	}
	var data struct {
		Denied []string `json:"denied"`
	}
	decodeData(t, env, &data)
	return data.Denied
}

func TestDeniedPathsFollowEveryLinkButNeverDenyTheHome(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name       string
		arrange    func(w *checkWorld) (planPath string, want, notWant []string)
		homeRefuse bool
	}{
		{name: "a suite directly in the home is denied by itself", arrange: func(w *checkWorld) (string, []string, []string) {
			w.writeHome("geo.json", claudeSuite)
			plan := strings.Replace(strings.Replace(w.planText(), `"evals/geo.json"`, `"geo.json"`, 1), `"notes/answers.md"`, `"../notes/answers.md"`, 1)
			return w.writeHome("plan.json", plan), []string{filepath.Join(w.home(), "geo.json")}, []string{w.home()}
		}},
		{name: "a plugin-evals case directly in the home denies all its companion files", arrange: func(w *checkWorld) (string, []string, []string) {
			w.writeHome("case.yaml", "schema_version: \"1.1\"\nname: home-pe\nexecution:\n  prompt: hi\ncontext:\n  scaffold_script: ./setup.sh\n")
			w.writeHome("prompt.md", "Secret prompt\n")
			w.writeHome("graders/check.md", "---\ntype: regex\npattern: SECRET\n---\n")
			w.writeHome("setup.sh", "#!/bin/sh\nexit 0\n")
			plan := strings.Replace(strings.Replace(strings.Replace(w.planText(), `"format": "evalspan"`, `"format": "plugin-evals"`, 1), `"evals/geo.json"`, `"case.yaml"`, 1), `"notes/answers.md"`, `"../notes/answers.md"`, 1)
			return w.writeHome("plan.json", plan), []string{
				filepath.Join(w.home(), "case.yaml"),
				filepath.Join(w.home(), "prompt.md"),
				filepath.Join(w.home(), "graders"),
				filepath.Join(w.home(), "setup.sh"),
			}, []string{w.home()}
		}},
		{name: "a suite in a folder of the home (control)", arrange: func(w *checkWorld) (string, []string, []string) {
			w.writeHome("work/geo.json", claudeSuite)
			plan := strings.Replace(strings.Replace(w.planText(), `"evals/geo.json"`, `"geo.json"`, 1), `"notes/answers.md"`, `"../../notes/answers.md"`, 1)
			return w.writeHome("work/plan.json", plan), []string{filepath.Join(w.home(), "work")}, []string{w.home()}
		}},
		{name: "a suite that links elsewhere is denied where it really is", arrange: func(w *checkWorld) (string, []string, []string) {
			real := w.writeFile("elsewhere/geo.json", claudeSuite, 0o600)
			if err := os.Remove(filepath.Join(w.dir, "evals/geo.json")); err != nil {
				w.t.Fatal(err)
			}
			if err := os.Symlink(real, filepath.Join(w.dir, "evals/geo.json")); err != nil {
				w.t.Fatal(err)
			}
			return w.plan, []string{filepath.Join(w.dir, "elsewhere")}, nil
		}},
		{name: "a private file named through link/..", arrange: func(w *checkWorld) (string, []string, []string) {
			w.writeFile("deep/inner/answers.md", "MARK-private-answer\n", 0o600)
			if err := os.Symlink(filepath.Join(w.dir, "deep/inner"), filepath.Join(w.dir, "hop")); err != nil {
				w.t.Fatal(err)
			}
			plan := strings.Replace(w.planText(), `"notes/answers.md"`, `"hop/../inner/answers.md"`, 1)
			return w.writePlan("plan.json", plan), []string{filepath.Join(w.dir, "deep/inner/answers.md")}, nil
		}},
		{name: "a custom Claude Code config folder", arrange: func(w *checkWorld) (string, []string, []string) {
			dir := w.writeFile("custom-claude/settings.json", "{}", 0o600)
			w.env["CLAUDE_CONFIG_DIR"] = filepath.Dir(dir)
			w.env["PI_CODING_AGENT_DIR"] = filepath.Join(w.dir, "custom-pi")
			w.writeFile("custom-pi/auth.json", "{}", 0o600)
			return w.plan, []string{filepath.Dir(dir), filepath.Join(w.dir, "custom-pi")}, nil
		}},
		{name: "a harness folder that links to the home", homeRefuse: true, arrange: func(w *checkWorld) (string, []string, []string) {
			if err := os.Symlink(".", filepath.Join(w.home(), ".pi")); err != nil {
				w.t.Fatal(err)
			}
			return w.plan, nil, nil
		}},
		{name: "a private entry that is the home", homeRefuse: true, arrange: func(w *checkWorld) (string, []string, []string) {
			return w.writePlan("plan.json", strings.Replace(w.planText(), `"notes/answers.md"`, `"home"`, 1)), nil, nil
		}},
		{name: "a private entry that holds the home", homeRefuse: true, arrange: func(w *checkWorld) (string, []string, []string) {
			return w.writePlan("plan.json", strings.Replace(w.planText(), `"notes/answers.md"`, `"."`, 1)), nil, nil
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newCheckWorld(t)
			planPath, want, notWant := tc.arrange(w)
			if tc.homeRefuse {
				env, res := w.runJSON("preview", planPath)
				if res.exit != 2 || env.Error == nil || !strings.Contains(env.Error.Message, "home") {
					t.Fatalf("exit %d, %s", res.exit, res.stdout)
				}
				return
			}
			denied := previewDenied(t, w.sandbox, planPath)
			for _, p := range want {
				if !slices.Contains(denied, p) {
					t.Errorf("denied %q doesn't list %s", denied, p)
				}
			}
			for _, p := range notWant {
				if slices.Contains(denied, p) {
					t.Errorf("denied %q lists %s", denied, p)
				}
			}
		})
	}
}

func TestClaudeLaunchCheckDoesNotExtendScopedBash(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		rule    string
		allowed bool
	}{
		{"Bash(git *)", false},
		{"Bash(/bin/sh *)", true},
	} {
		t.Run(tc.rule, func(t *testing.T) {
			t.Parallel()
			w := newCheckWorld(t)
			w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "allowed_tools": ["`+tc.rule+`", "Read"],`, 1))
			spy := w.spyOnClaude()
			res, trial := w.runBuiltIn(w.plan)
			calls := len(w.service.modelCalls())
			if tc.allowed {
				if res.exit != 0 || trial.Status != "completed" || calls != 1 {
					t.Errorf("control: exit %d, %d model calls, trial %+v", res.exit, calls, trial)
				}
			} else if res.exit != 3 || trial.Status != "setup error" || !strings.Contains(trial.Problem, "marker didn't come back") || calls != 0 {
				t.Errorf("exit %d, %d model calls, trial %+v", res.exit, calls, trial)
			}
			for _, l := range readSpyLaunches(t, spy) {
				if !strings.HasPrefix(l.args, "-p ") {
					continue
				}
				_, raw, _ := strings.Cut(l.args, "--settings ")
				var settings struct {
					Permissions struct {
						Allow []string `json:"allow"`
					} `json:"permissions"`
				}
				if err := json.Unmarshal([]byte(raw), &settings); err != nil {
					t.Fatal(err)
				}
				for _, rule := range settings.Permissions.Allow {
					if strings.HasPrefix(rule, "Bash") && rule != tc.rule {
						t.Errorf("unexpected permission: %s", rule)
					}
				}
			}
		})
	}
}

func TestClaudeLaunchCheckRequiresLinkedProbeResults(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, mutation string
		pass           bool
	}{
		{"not refused file probe", `next(r for r in results if r["is_error"]).update(content="Access not denied")`, false},
		{"missing second result", `del results[1]`, false},
		{"unlinked refusal", `results[1].update(tool_use_id="other", is_error=True, content="Access denied")`, false},
		{"not refused", `results[1].update(is_error=True, content="Access was not denied")`, false},
		{"wrong tool refused", `results[1].update(is_error=True, content="Permission to use Read has been denied because Claude Code is running in don't ask mode.")`, false},
		{"unrelated error", `results[1].update(is_error=True, content="Tool failed")`, false},
		{"missing second marker", `results[1].update(content="ok")`, false},
		{"first result failed with marker", `results[0].update(is_error=True)`, false},
		{"linked refusal", `results[1].update(is_error=True, content="Access denied")`, true},
		{"both ran in sandbox", `pass`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w, bin := offlineClaudeSandboxWorld(t, "", "def after_lookup(results):\n    "+tc.mutation)
			suite := w.writeSuite("evals/geo.json", claudeSuite)
			res, trial := w.runBuiltIn(w.writePlan("plan.json", claudePlan(suite, "")))
			_, launchErr := os.Stat(filepath.Join(bin, "trial-launches.jsonl"))
			if tc.pass {
				if res.exit != 0 || trial.Status != "completed" || launchErr != nil {
					t.Fatalf("control: exit %d, launch %v, trial %+v", res.exit, launchErr, trial)
				}
			} else if res.exit != 3 || trial.Status != "setup error" || !strings.Contains(trial.Problem, "launch check failed") || !os.IsNotExist(launchErr) {
				t.Fatalf("exit %d, launch %v, trial %+v", res.exit, launchErr, trial)
			}
		})
	}
}

func TestClaudeNeverGrantsLSP(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name        string
		allow, want []string
	}{
		{"LSP alone", []string{"LSP"}, nil},
		{"scoped LSP beside Read", []string{"LSP(work)", "Read"}, []string{"Read"}},
		{"Read alone", []string{"Read"}, []string{"Read"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newCheckWorld(t)
			w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "allowed_tools": `+asJSON(tc.allow)+`,`, 1))
			var preview struct {
				Targets []struct {
					ToolsGranted string `json:"toolsGranted"`
				} `json:"targets"`
			}
			decodeData(t, mustPreview(t, w.sandbox, w.plan), &preview)
			if got := preview.Targets[0].ToolsGranted; strings.Contains(got, "LSP") || (got != "") != (len(tc.want) != 0) {
				t.Errorf("unexpected tools granted: %q", got)
			}
			spy := w.spyOnClaude()
			res, trial := w.runBuiltIn(w.plan)
			calls := w.service.modelCalls()
			if res.exit != 0 || trial.Status != "completed" || len(calls) != 1 || !slices.Equal(claudeRequestTools(t, calls[0].Body), tc.want) {
				t.Errorf("exit %d, trial %+v, want tools %v", res.exit, trial, tc.want)
			}
			for _, launch := range readSpyLaunches(t, spy) {
				if strings.Contains(launch.args, "--tools LSP") || strings.Contains(launch.args, `"LSP`) {
					t.Error("Claude Code received an LSP grant")
				}
			}
		})
	}
}
