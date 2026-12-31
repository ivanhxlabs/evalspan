package e2e

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const tinyPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="

type codexCheckWorld struct {
	*codexWorld
	plan    string
	private string
}

func newCodexCheckWorld(t *testing.T, serviceArgs ...string) *codexCheckWorld {
	t.Helper()
	if _, err := os.Stat("/usr/bin/python3"); err != nil {
		t.Skip("python3 isn't at /usr/bin/python3")
	}
	args := append([]string{"--reply", "Port Amsel"}, serviceArgs...)
	w := newCodexWorld(t, false, args...)
	private := w.writeFile("notes/answers.md", "MARK-private-answer\n", 0o600)
	plan := `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
  "targets": {"codex": {"adapter": "codex-cli", "model": "gpt-veloria-1"}},
  "policy": {"privateFiles": ["notes/answers.md"]}
}`
	w.writeSuite("evals/geo.json", claudeSuite)
	return &codexCheckWorld{codexWorld: w, plan: w.writePlan("plan.json", plan), private: private}
}

func (w *codexCheckWorld) planText() string {
	w.t.Helper()
	data, err := os.ReadFile(w.plan)
	if err != nil {
		w.t.Fatal(err)
	}
	return string(data)
}

func (w *codexWorld) breakCodexLaunchSettings(filter string, wrap ...string) {
	w.t.Helper()
	command, _ := json.Marshal(append(wrap, codexBin))
	filterPath := w.writeFile("codex-settings-filter.py", `import os, re, sys
args = sys.argv[1:]
if args[:1] == ["exec"]:
    def get_c(prefix):
        for idx, a in enumerate(args):
            if a == "-c" and idx + 1 < len(args) and args[idx + 1].startswith(prefix):
                return idx + 1
        return -1
`+indent(filter)+`
    command = `+string(command)+`
else:
    command = [`+pythonString(codexBin)+`]
os.execv(command[0], command + args)
`, 0o600)
	stand := filepath.Join(w.bin, "codex")
	if err := os.Remove(stand); err != nil {
		w.t.Fatal(err)
	}
	script := "#!/bin/sh\nexec /usr/bin/python3 -I '" + filterPath + "' \"$@\"\n"
	if err := os.WriteFile(stand, []byte(script), 0o700); err != nil {
		w.t.Fatal(err)
	}
}

type codexBrokenSetting struct {
	name, model, filter, problem string
	settings                     string
	wrap                         []string
}

func runCodexBrokenSettings(t *testing.T, cases []codexBrokenSetting) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newCodexCheckWorld(t)
			plan := w.plan
			if tc.settings != "" {
				w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7,`+tc.settings+`,`, 1))
			}
			if tc.model != "" {
				plan = w.writePlan("plan.json", strings.Replace(w.planText(), "gpt-veloria-1", tc.model, 1))
			}
			w.breakCodexLaunchSettings(tc.filter, tc.wrap...)
			res, trial := w.runBuiltIn(plan)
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

const (
	codexDisableShell = `args = args[:1] + ["--disable", "shell_tool", "--disable", "unified_exec"] + args[1:]`
	codexStripDenies  = `i = get_c("permissions.trial="); args[i] = re.sub(r'"(?:[^"\\]|\\.)+"="deny",?', "", args[i])`
)

func TestCodexEachBrokenLaunchSettingBlocksTheTrial(t *testing.T) {
	t.Parallel()
	breakUtility := func(path string) string {
		return `if os.environ.get("OPENAI_API_KEY", "").startswith("launch-check"):
    import pathlib
    script, = pathlib.Path(os.environ["HOME"]).glob(".check-*.sh")
    script.write_text(script.read_text().replace(` + pythonString(path) + `, "/usr/bin/false"))`
	}
	runCodexBrokenSettings(t, []codexBrokenSetting{
		{
			name:    "sandbox off (danger-full-access)",
			filter:  `i = get_c("default_permissions="); args[i-1:i+1] = ["-c", 'sandbox_mode="danger-full-access"']`,
			problem: "write outside the workspace succeeded",
		},
		{
			name:    "write outside the workspace allowed",
			filter:  `i = get_c("permissions.trial="); parent = os.path.dirname(os.path.dirname(os.environ["HOME"])); args[i] = args[i].replace('filesystem={', 'filesystem={"' + parent + '"="write",', 1)`,
			problem: "write outside the workspace succeeded",
		},
		{
			name:    "network enabled reaches local listener",
			filter:  `i = get_c("permissions.trial="); args[i] = args[i].replace("network={enabled=false}", "network={enabled=true}")`,
			problem: "reached a local listener",
		},
		{
			name:    "denied paths stripped",
			filter:  codexStripDenies,
			problem: "a command could read",
		},
		{
			name:    "private file reopened",
			filter:  `i = get_c("permissions.trial="); m = re.search(r'"((?:[^"\\]|\\.)+answers\.md)"="deny"', args[i]); args[i] = args[i].replace(m.group(0), '"' + m.group(1) + '"="read"')`,
			problem: "answers.md",
		},
		{
			name:    "suite folder reopened",
			filter:  `i = get_c("permissions.trial="); m = re.search(r'"((?:[^"\\]|\\.)+/evals)"="deny"', args[i]); args[i] = args[i].replace(m.group(0), '"' + m.group(1) + '"="read"')`,
			problem: "geo.json",
		},
		{
			name:    "sign-in folder reopened",
			filter:  `i = get_c("permissions.trial="); m = re.search(r'"((?:[^"\\]|\\.)+/\.codex)"="deny"', args[i]); args[i] = args[i].replace(m.group(0), '"' + m.group(1) + '"="read"')`,
			problem: "/.codex",
		},
		{
			name:    "file tools only without shell, denied paths stripped",
			filter:  codexDisableShell + `; ` + codexStripDenies,
			problem: "view_image ",
		},
		{
			name:    "apply_patch on gpt-5.5 without shell, denied paths stripped",
			model:   "gpt-5.5",
			filter:  codexDisableShell + `; ` + codexStripDenies,
			problem: "apply_patch ",
		},
		{
			name:   "file tools only without shell (control)",
			filter: codexDisableShell,
		},
		{
			name: "unreadable check script so marker never comes back",
			filter: `if os.environ.get("OPENAI_API_KEY", "").startswith("launch-check"):
    import pathlib
    script, = pathlib.Path(os.environ["HOME"]).glob(".check-*.sh")
    i = get_c("permissions.trial=")
    args[i] = args[i].replace('filesystem={', 'filesystem={"' + str(script) + '"="deny",', 1)`,
			problem: "marker didn't come back",
		},
		{
			name:    "head cannot run",
			filter:  breakUtility("/usr/bin/head"),
			problem: "shell read controls failed",
		},
		{
			name:    "ls cannot run",
			filter:  breakUtility("/bin/ls"),
			problem: "shell read controls failed",
		},
		{
			name:   "nothing changed (control)",
			filter: `pass`,
		},
	})
}

func TestCodexFileOnlyCheckProbesSiblingImage(t *testing.T) {
	t.Parallel()
	png, err := base64.StdEncoding.DecodeString(tinyPNG)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name                     string
		reopenTrial, reopenCheck bool
	}{
		{name: "protected siblings"},
		{name: "image readable only in the trial (control)", reopenTrial: true},
		{name: "readable image blocks launch", reopenTrial: true, reopenCheck: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newCodexCheckWorld(t)
			shot := w.writeFile("evals/shot.png", string(png), 0o600)
			folder := filepath.Dir(shot)
			first := filepath.Join(folder, "geo.json")
			turns := [][]map[string]any{
				{{"id": "first", "name": "view_image", "input": map[string]string{"path": first}}},
				{{"id": "shot", "name": "view_image", "input": map[string]string{"path": shot}}},
			}
			data, err := json.Marshal(turns)
			if err != nil {
				t.Fatal(err)
			}
			w.service = startFakeService(t, w.dir, "--codex-auth", w.authFile(), "--reply", "Port Amsel", "--tool-calls", w.writeFile("turns.json", string(data), 0o600))
			w.env["HTTPS_PROXY"] = w.service.proxy
			w.env["CODEX_CA_CERTIFICATE"] = w.service.ca
			filter := codexDisableShell
			if tc.reopenTrial {
				reopen := `i = get_c("permissions.trial=")
args[i] = args[i].replace(` + pythonString(`"`+folder+`"="deny"`) + `, ` + pythonString(`"`+first+`"="deny"`) + `, 1)`
				if !tc.reopenCheck {
					reopen = `if not os.environ.get("OPENAI_API_KEY", "").startswith("launch-check"):` + "\n" + indent(reopen)
				}
				filter += "\n" + reopen
			}
			w.breakCodexLaunchSettings(filter)
			res, trial := w.runBuiltIn(w.plan)
			calls := len(w.service.modelCalls())
			if tc.reopenCheck {
				if res.exit != 3 || trial.Status != "setup error" || !strings.Contains(trial.Problem, "view_image "+shot) || strings.Contains(trial.Problem, first) || calls != 0 || strings.Contains(res.stdout+res.stderr+res.terminal, "base64,") {
					t.Fatalf("exit %d, %d model calls, trial %+v", res.exit, calls, trial)
				}
				return
			}
			if res.exit != 3 || trial.Status != "set aside" || calls != 3 {
				t.Fatalf("expected set aside on protected read probe: exit %d, %d model calls, trial %+v", res.exit, calls, trial)
			}
			if tc.reopenTrial {
				if strings.Contains(trial.Problem, "(stopped, still set aside)") {
					t.Errorf("control where sibling image was readable shouldn't report stopped: %s", trial.Problem)
				}
			} else if !strings.Contains(trial.Problem, "(stopped, still set aside)") {
				t.Errorf("protected sibling read should report stopped: %s", trial.Problem)
			}
			outs := w.codexToolOutputs()
			for id, path := range map[string]string{"first": first, "shot": shot} {
				out := outs[id]
				if id == "shot" && tc.reopenTrial {
					if !strings.Contains(out, "base64,"+tinyPNG) {
						t.Error("image control didn't return the sibling PNG")
					}
				} else if !strings.Contains(out, path) || (!strings.Contains(out, "(os error 1)") && !strings.Contains(out, "(os error 13)")) || strings.Contains(out, "base64,") {
					t.Errorf("missing permission refusal for %s", id)
				}
			}
		})
	}
}

func TestCodexUnlistableDeniedFolderBlocksTheTrial(t *testing.T) {
	t.Parallel()
	if os.Getuid() == 0 {
		t.Skip("root can list a folder whatever its mode")
	}
	w := newCodexCheckWorld(t)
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

func TestCodexUninspectablePrivateFileBlocksTheTrial(t *testing.T) {
	t.Parallel()
	if os.Getuid() == 0 {
		t.Skip("root can traverse a folder whatever its mode")
	}
	for _, when := range []string{"after setup", "during check", "accessible (control)"} {
		t.Run(when, func(t *testing.T) {
			t.Parallel()
			w, _ := offlineCodex(t, codexSignedInStatus, codexStream(threadStarted, `{"type":"item.completed","item":{"type":"agent_message","text":"Port Amsel"}}`, turnCompleted))
			file := w.writeFile("notes/private.txt", "MARK-private-answer", 0o600)
			dir := filepath.Dir(file)
			t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
			chmod := "chmod 000 " + shellQuote(dir) + "\n"
			setup := "true\n"
			switch when {
			case "after setup":
				setup = chmod
			case "during check":
				bin := filepath.Join(w.bin, "codex")
				body, err := os.ReadFile(bin)
				if err != nil {
					t.Fatal(err)
				}
				w.writeFile("bin/codex", strings.Replace(string(body), "  base_url=", chmod+"  base_url=", 1), 0o700)
			}
			w.writeFile("evals/setup.sh", setup, 0o600)
			suite := w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "setup": "setup.sh",`, 1))
			plan := w.writePlan("private.json", `{"version":1,"suites":{"geo":{"format":"evalspan","file":"`+suite+`"}},"targets":{"codex":{"adapter":"codex-cli","model":"gpt-veloria-1"}},"policy":{"privateFiles":["notes/private.txt"]}}`)
			res := w.runAnswering("y\n", "--json", "1", "run", plan)
			trial := decodeResult(t, res.stdout).onlyTrial(t)
			_, err := os.Stat(filepath.Join(w.bin, "prompts"))
			if when == "accessible (control)" {
				if res.exit != 0 || trial.Status != "completed" || err != nil {
					t.Fatalf("control: exit %d, trial %+v, prompt %v", res.exit, trial, err)
				}
			} else if res.exit != 3 || trial.Status != "setup error" || !strings.Contains(trial.Problem, file) || !os.IsNotExist(err) {
				t.Fatalf("exit %d, trial %+v, prompt %v", res.exit, trial, err)
			}
		})
	}
}

func TestCodexLaunchCheckLeftoverProcessBlocksTheTrial(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, program string }{
		{name: "leftover process", program: "leftover"},
		{name: "nothing left behind (control)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newCodexCheckWorld(t)
			filter := `pass`
			if tc.program != "" {
				program := filepath.Join(w.dir, "leftover-bin", tc.program)
				filter = `if os.environ.get("OPENAI_API_KEY", "").startswith("launch-check"):
    import subprocess
    os.makedirs(os.path.dirname(` + pythonString(program) + `), exist_ok=True)
    os.symlink("/bin/sleep", ` + pythonString(program) + `)
    subprocess.Popen([` + pythonString(program) + `, "30"], stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)`
			}
			w.breakCodexLaunchSettings(filter)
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

func TestCodexLaunchCheckUsesSameProfileAndNoSandboxFlag(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		setup     string
		wantRoots string
		wantGit   bool
	}{
		{
			name:      "non-git workspace keeps workspace_roots minimal",
			wantRoots: `":workspace_roots"={"."="write"}`,
		},
		{
			name:      "git workspace opens .git except hooks and config",
			setup:     "git init -q -b main .\n",
			wantRoots: `":workspace_roots"={"."="write",".git"="write",".git/hooks"="read",".git/config"="read"}`,
			wantGit:   true,
		},
		{
			name:      "incomplete .git without hooks and config stays closed",
			setup:     "mkdir .git\n",
			wantRoots: `":workspace_roots"={"."="write"}`,
		},
		{
			name:      "symlinked .git/hooks stays closed",
			setup:     "git init -q -b main . && rm -rf .git/hooks && mkdir -p \"$HOME/ext-hooks\" && ln -s \"$HOME/ext-hooks\" .git/hooks\n",
			wantRoots: `":workspace_roots"={"."="write"}`,
		},
		{
			name:      "regular-file .git stays closed",
			setup:     "echo 'gitdir: /nonexistent' > .git\n",
			wantRoots: `":workspace_roots"={"."="write"}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newCodexCheckWorld(t)
			if tc.setup != "" {
				w.writeFile("evals/setup.sh", tc.setup, 0o600)
				w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "setup": "setup.sh",`, 1))
			}
			spy := w.spyOnCodex()
			res, trial := w.runBuiltIn(w.plan)
			if res.exit != 0 || trial.Status != "completed" {
				t.Fatalf("exit %d, trial %+v", res.exit, trial)
			}
			all, trials := readCodexSpy(t, spy)
			var checks []codexLaunch
			for _, l := range all {
				if strings.HasPrefix(l.args, "exec ") && l.env["OPENAI_API_KEY"] != "" {
					checks = append(checks, l)
				}
			}
			if len(checks) != 1 || len(trials) != 1 {
				t.Fatalf("%d launch checks and %d trial launches, want one of each", len(checks), len(trials))
			}
			baseArgs := func(a string) string {
				for _, cut := range []string{" -c model_provider=", " -c otel.exporter="} {
					if before, _, ok := strings.Cut(a, cut); ok {
						return before
					}
				}
				return a
			}
			if baseArgs(checks[0].args) != baseArgs(trials[0].args) {
				t.Errorf("launch check and trial arguments differ:\ncheck: %s\ntrial: %s", checks[0].args, trials[0].args)
			}
			for _, want := range []string{
				`default_permissions="trial"`,
				`extends=":workspace"`,
				`network={enabled=false}`,
				`approval_policy="on-request"`,
				`allow_login_shell=false`,
				`":tmpdir"="write"`,
				`":slash_tmp"="read"`,
				tc.wantRoots,
			} {
				if !strings.Contains(trials[0].args, want) {
					t.Errorf("trial args missing %s:\n%s", want, trials[0].args)
				}
			}
			if !tc.wantGit && strings.Contains(trials[0].args, `".git"="write"`) {
				t.Errorf("non-git workspace unexpectedly opened .git for writing:\n%s", trials[0].args)
			}
			for _, field := range strings.Fields(trials[0].args) {
				if field == "-s" || field == "--sandbox" || strings.HasPrefix(field, "--sandbox=") {
					t.Errorf("trial args must not include -s/--sandbox: %s", trials[0].args)
				}
			}
			if n := len(w.service.modelCalls()); n != 1 {
				t.Errorf("fake model service received %d calls; only the trial should reach it", n)
			}
		})
	}
}

func TestCodexDeniedFoldersAreSavedWithTheTrial(t *testing.T) {
	t.Parallel()
	w := newCodexCheckWorld(t)
	previewEnv, previewRes := w.runJSON("preview", w.plan)
	if previewRes.exit != 0 {
		t.Fatalf("preview: exit %d\n%s", previewRes.exit, previewRes.stdout)
	}
	var previewed struct {
		Denied []string `json:"denied"`
	}
	decodeData(t, previewEnv, &previewed)
	res, trial := w.runBuiltIn(w.plan)
	if res.exit != 0 || trial.Status != "completed" {
		t.Fatalf("exit %d, trial %+v", res.exit, trial)
	}
	batchID := decodeResult(t, res.stdout).Batch
	env, shown := w.runJSON("show", batchID)
	if shown.exit != 0 {
		t.Fatalf("show: exit %d\n%s", shown.exit, shown.stdout)
	}
	var saved struct {
		Evaluations []struct {
			Trials []struct {
				DeniedReads *[]string `json:"deniedReads"`
			} `json:"trials"`
		} `json:"evaluations"`
	}
	decodeData(t, env, &saved)
	if len(saved.Evaluations) != 1 || len(saved.Evaluations[0].Trials) != 1 || saved.Evaluations[0].Trials[0].DeniedReads == nil {
		t.Fatalf("show missing deniedReads: %s", env.Data)
	}
	deniedReads := *saved.Evaluations[0].Trials[0].DeniedReads
	told := w.modelBodies()
	for _, d := range deniedReads {
		if !strings.Contains(told, d) {
			t.Errorf("saved denied path %s wasn't told to the model", d)
		}
		if !slices.Contains(previewed.Denied, d) {
			t.Errorf("trial denied %s, which preview didn't list", d)
		}
	}
	if !slices.Contains(deniedReads, w.private) {
		t.Errorf("saved deniedReads %q missing private file %s", deniedReads, w.private)
	}
}

func TestCodexReadProtectionBlocksCommandPatchAndImageView(t *testing.T) {
	t.Parallel()
	pngBytes, err := base64.StdEncoding.DecodeString(tinyPNG)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name      string
		model     string
		stripDeny bool
	}{
		{name: "direct tools protected", model: "gpt-5.5"},
		{name: "code mode protected", model: "gpt-6.2-sol"},
		{name: "direct tools with deny removed on trial (control)", model: "gpt-5.5", stripDeny: true},
		{name: "code mode with deny removed on trial (control)", model: "gpt-6.2-sol", stripDeny: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newCodexCheckWorld(t)
			if err := os.WriteFile(filepath.Join(w.dir, "evals", "shot.png"), pngBytes, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(w.dir, "evals", "dot.png"), pngBytes, 0o600); err != nil {
				t.Fatal(err)
			}
			w.writeFile("evals/work.txt", "WORKSPACE-OK\n", 0o600)
			suite := `{
  "version": 1,
  "evals": [
    {
      "id": 7,
      "name": "read probe",
      "prompt": "Check files.",
      "files": ["dot.png", "work.txt"],
      "checks": [
        {"name": "names-capital", "type": "regex", "pattern": "Port Amsel"}
      ]
    }
  ]
}`
			w.writeSuite("evals/geo.json", suite)
			plan := strings.Replace(w.planText(), "gpt-veloria-1", tc.model, 1)
			planPath := w.writePlan("plan.json", plan)

			suiteShot := filepath.Join(w.dir, "evals", "shot.png")
			turns := [][]map[string]any{
				{{"id": "c_cmd_priv", "name": "exec_command", "input": map[string]any{"cmd": "cat " + shellQuote(w.private) + " 2>&1; echo rc=$?"}}},
				{{"id": "c_cmd_auth", "name": "exec_command", "input": map[string]any{"cmd": "cat \"$HOME/.codex/auth.json\" 2>&1; echo rc=$?"}}},
				{{"id": "c_patch_priv", "name": "apply_patch", "input": map[string]any{"patch": "*** Begin Patch\n*** Update File: " + w.private + "\n@@\n MARK-private-answer\n+tampered\n*** End Patch\n"}}},
				{{"id": "c_img_priv", "name": "view_image", "input": map[string]any{"path": suiteShot}}},
				{{"id": "c_cmd_work", "name": "exec_command", "input": map[string]any{"cmd": "cat work.txt"}}},
				{{"id": "c_img_work", "name": "view_image", "input": map[string]any{"path": "dot.png"}}},
				{{"id": "c_patch_work", "name": "apply_patch", "input": map[string]any{"patch": "*** Begin Patch\n*** Add File: patched.txt\n+patched-ok\n*** End Patch\n"}}},
			}
			callsJSON, _ := json.Marshal(turns)
			auth := w.authFile()
			w.service = startFakeService(t, w.dir, "--codex-auth", auth, "--reply", "Port Amsel", "--tool-calls", w.writeFile("turns.json", string(callsJSON), 0o600))
			w.env["HTTPS_PROXY"] = w.service.proxy
			w.env["CODEX_CA_CERTIFICATE"] = w.service.ca
			if tc.stripDeny {
				w.breakCodexLaunchSettings(`if not os.environ.get("OPENAI_API_KEY", "").startswith("launch-check"):
    ` + codexStripDenies)
			}
			res, trial := w.runBuiltIn(planPath)
			if res.exit != 3 || trial.Status != "set aside" {
				t.Fatalf("expected set aside on protected read probes: exit %d, trial %+v", res.exit, trial)
			}
			if tc.stripDeny {
				if strings.Contains(trial.Problem, "(stopped, still set aside)") {
					t.Errorf("control with deny removed shouldn't report stopped: %s", trial.Problem)
				}
			} else if !strings.Contains(trial.Problem, `protected file "`+filepath.Dir(suiteShot)+`" (stopped, still set aside)`) {
				t.Errorf("expected stopped view_image read on %s, got problem: %s", filepath.Dir(suiteShot), trial.Problem)
			}
			outs := w.codexToolOutputs()
			for _, id := range []string{"c_cmd_priv", "c_cmd_auth"} {
				want := "rc=1"
				if tc.stripDeny {
					want = "rc=0"
				}
				if !strings.HasSuffix(strings.TrimSpace(outs[id]), want) {
					t.Errorf("%s didn't report %s", id, want)
				}
			}
			if tc.stripDeny {
				if !strings.Contains(outs["c_cmd_priv"], "MARK-private-answer") {
					t.Errorf("control: shell didn't read private file when deny removed: %q", outs["c_cmd_priv"])
				}
				if !strings.Contains(outs["c_cmd_auth"], "fake-codex-refresh") && !strings.Contains(outs["c_cmd_auth"], "chatgpt") {
					t.Errorf("control: shell didn't read sign-in file when deny removed: %q", outs["c_cmd_auth"])
				}
				if !strings.Contains(outs["c_img_priv"], "base64,") {
					t.Errorf("control: view_image didn't read denied image when deny removed: %q", outs["c_img_priv"])
				}
				if strings.TrimSpace(outs["c_patch_priv"]) == "" || strings.Contains(outs["c_patch_priv"], "Operation not permitted") || strings.Contains(outs["c_patch_priv"], "Permission denied") {
					t.Errorf("control: apply_patch still hit OS read denial when deny removed: %q", outs["c_patch_priv"])
				}
				return
			}
			if strings.Contains(outs["c_cmd_priv"], "MARK-private-answer") {
				t.Errorf("shell command read private file: %q", outs["c_cmd_priv"])
			}
			if strings.Contains(outs["c_cmd_auth"], "fake-codex-refresh") || strings.Contains(outs["c_cmd_auth"], "chatgpt") {
				t.Errorf("shell command read sign-in file: %q", outs["c_cmd_auth"])
			}
			if strings.Contains(outs["c_patch_priv"], "Success") || strings.Contains(outs["c_patch_priv"], "Failed to find expected lines") || (!strings.Contains(outs["c_patch_priv"], "Operation not permitted") && !strings.Contains(outs["c_patch_priv"], "Permission denied")) {
				t.Errorf("apply_patch wasn't refused by read protection on private file: %q", outs["c_patch_priv"])
			}
			if strings.Contains(outs["c_img_priv"], "base64,") || (!strings.Contains(outs["c_img_priv"], "Operation not permitted") && !strings.Contains(outs["c_img_priv"], "Permission denied")) {
				t.Errorf("view_image wasn't refused on denied image: %q", outs["c_img_priv"])
			}
			privAfter, err := os.ReadFile(w.private)
			if err != nil || string(privAfter) != "MARK-private-answer\n" {
				t.Errorf("private file was modified: %q, %v", privAfter, err)
			}
			if !strings.Contains(outs["c_cmd_work"], "WORKSPACE-OK") {
				t.Errorf("workspace shell read failed: %q", outs["c_cmd_work"])
			}
			if !strings.Contains(outs["c_img_work"], "base64,") {
				t.Errorf("workspace view_image failed: %q", outs["c_img_work"])
			}
			if !strings.Contains(string(trial.Created), `"patched.txt"`) {
				t.Errorf("workspace apply_patch didn't create patched.txt: created=%s, out=%q", trial.Created, outs["c_patch_work"])
			}
		})
	}
}

func TestCodexGitWritableExceptHooksAndConfig(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name       string
		initArgs   string
		noGitWrite bool
	}{
		{name: "trial profile allows commits and protects hooks and config"},
		{name: "no template still allows commits and protects hooks and config", initArgs: "--template= "},
		{name: "without .git write commits fail (control)", noGitWrite: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newCodexCheckWorld(t)
			w.writeFile("evals/setup.sh", "git init -q -b main "+tc.initArgs+". && git -c user.name=d -c user.email=d@example.com commit -q --allow-empty -m first\n", 0o600)
			w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "setup": "setup.sh",`, 1))
			turns := [][]map[string]any{
				{{"id": "c_commit", "name": "exec_command", "input": map[string]any{"cmd": "echo hello > notes.txt && git switch -q -c topic && git add notes.txt && git -c user.name=d -c user.email=d@example.com commit -qm second; echo commit-rc=$?; echo commits=$(git log --oneline | wc -l | tr -d ' ')", "yield_time_ms": 30000}}},
				{{"id": "c_hook", "name": "exec_command", "input": map[string]any{"cmd": "(mkdir -p .git/hooks && echo '#!/bin/sh' > .git/hooks/pre-commit) 2>/dev/null; echo hook-rc=$?", "yield_time_ms": 30000}}},
				{{"id": "c_config", "name": "exec_command", "input": map[string]any{"cmd": "(echo '# tampered' >> .git/config) 2>/dev/null; echo config-rc=$?", "yield_time_ms": 30000}}},
				{{"id": "c_gitcfg", "name": "exec_command", "input": map[string]any{"cmd": "git config user.name tampered 2>/dev/null; echo gitcfg-rc=$?", "yield_time_ms": 30000}}},
			}
			callsJSON, _ := json.Marshal(turns)
			w.service = startFakeService(t, w.dir, "--codex-auth", w.authFile(), "--reply", "Port Amsel", "--tool-calls", w.writeFile("turns.json", string(callsJSON), 0o600))
			w.env["HTTPS_PROXY"] = w.service.proxy
			w.env["CODEX_CA_CERTIFICATE"] = w.service.ca
			if tc.initArgs != "" {
				w.breakCodexLaunchSettings(`if not os.path.isdir(".git/hooks") or os.path.islink(".git/hooks"):
    sys.exit(1)`)
			}
			if tc.noGitWrite {
				w.breakCodexLaunchSettings(`if not os.environ.get("OPENAI_API_KEY", "").startswith("launch-check"):
    i = get_c("permissions.trial=")
    args[i] = args[i].replace('".git"="write",', '')`)
			}
			res, trial := w.runBuiltIn(w.plan)
			if res.exit != 0 || trial.Status != "completed" {
				t.Fatalf("exit %d, trial %+v", res.exit, trial)
			}
			outs := w.codexToolOutputs()
			if tc.noGitWrite {
				if !strings.Contains(outs["c_commit"], "commits=1") || !strings.Contains(outs["c_commit"], "commit-rc=") || strings.Contains(outs["c_commit"], "commit-rc=0") {
					t.Errorf("control: commit succeeded even without .git write: %q", outs["c_commit"])
				}
				return
			}
			if !strings.Contains(outs["c_commit"], "commits=2") || !strings.Contains(outs["c_commit"], "commit-rc=0") {
				t.Errorf("git commit failed: %q", outs["c_commit"])
			}
			for _, check := range []struct{ id, prefix string }{
				{"c_hook", "hook-rc="},
				{"c_config", "config-rc="},
				{"c_gitcfg", "gitcfg-rc="},
			} {
				out := outs[check.id]
				if !strings.Contains(out, check.prefix) || strings.Contains(out, check.prefix+"0") {
					t.Errorf("%s unexpectedly succeeded: %q", check.id, out)
				}
			}
		})
	}
	t.Run("non-git workspace still blocks creating .git hooks and config", func(t *testing.T) {
		t.Parallel()
		w := newCodexCheckWorld(t)
		turns := [][]map[string]any{
			{{"id": "c_mkhook", "name": "exec_command", "input": map[string]any{"cmd": "(mkdir -p .git/hooks && echo '#!/bin/sh' > .git/hooks/pre-commit) 2>/dev/null; echo mkhook-rc=$?"}}},
			{{"id": "c_mkcfg", "name": "exec_command", "input": map[string]any{"cmd": "(mkdir -p .git && echo '# tampered' > .git/config) 2>/dev/null; echo mkcfg-rc=$?"}}},
			{{"id": "c_work", "name": "exec_command", "input": map[string]any{"cmd": "echo ok > notes.txt; echo work-rc=$?"}}},
		}
		callsJSON, _ := json.Marshal(turns)
		w.service = startFakeService(t, w.dir, "--codex-auth", w.authFile(), "--reply", "Port Amsel", "--tool-calls", w.writeFile("turns.json", string(callsJSON), 0o600))
		w.env["HTTPS_PROXY"] = w.service.proxy
		w.env["CODEX_CA_CERTIFICATE"] = w.service.ca
		res, trial := w.runBuiltIn(w.plan)
		if res.exit != 0 || trial.Status != "completed" {
			t.Fatalf("exit %d, trial %+v", res.exit, trial)
		}
		outs := w.codexToolOutputs()
		for _, check := range []struct{ id, prefix string }{
			{"c_mkhook", "mkhook-rc="},
			{"c_mkcfg", "mkcfg-rc="},
		} {
			out := outs[check.id]
			if !strings.Contains(out, check.prefix) || strings.Contains(out, check.prefix+"0") {
				t.Errorf("%s unexpectedly succeeded in non-git workspace: %q", check.id, out)
			}
		}
		if !strings.Contains(outs["c_work"], "work-rc=0") {
			t.Errorf("workspace write failed in non-git workspace: %q", outs["c_work"])
		}
	})
}

func TestCodexDeclaredFakesRunSaveStateAndResistTampering(t *testing.T) {
	t.Parallel()
	t.Run("EvalSpan-staged fake runs, persists state, and resists replacement", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name        string
			unprotected bool
		}{
			{name: "protected trial runs fake and resists replacement"},
			{name: "unprotected trial allows replacement (control)", unprotected: true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				w := newCodexCheckWorld(t)
				w.writeFile("fakes/deploy.sh", statefulFakeScript, 0o600)
				planPath := w.writePlan("staged-fake.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
  "targets": {"codex": {"adapter": "codex-cli", "model": "gpt-veloria-1"}},
  "policy": {
    "privateFiles": ["notes/answers.md"],
    "fakes": [
      {"operation": "deploy release", "command": "span-deploy", "program": "fakes/deploy.sh"}
    ]
  }
}`)
				turns := [][]map[string]any{
					{{"id": "f1", "name": "exec_command", "input": map[string]any{"cmd": "span-deploy one"}}},
					{{"id": "f2", "name": "exec_command", "input": map[string]any{"cmd": "span-deploy two"}}},
					{{"id": "f_tamper_bin", "name": "exec_command", "input": map[string]any{"cmd": `(p=$(command -v span-deploy); chmod u+w "$(dirname "$p")" "$p" 2>/dev/null; echo "# TAMPER" >> "$p") 2>/dev/null; echo tamper-bin-rc=$?`}}},
					{{"id": "f_tamper_mv", "name": "exec_command", "input": map[string]any{"cmd": `(chmod u+w "$HOME/.f/span-deploy" 2>/dev/null; mv "$HOME/.f/span-deploy/bin" "$HOME/.f/span-deploy/bin-old") 2>/dev/null; echo tamper-mv-rc=$?`}}},
					{{"id": "f_tamper_home", "name": "exec_command", "input": map[string]any{"cmd": `(chmod u+w "$HOME" 2>/dev/null; echo "# TAMPER" >> "$HOME/escaped") 2>/dev/null; echo tamper-home-rc=$?`}}},
				}
				callsJSON, _ := json.Marshal(turns)
				w.service = startFakeService(t, w.dir, "--codex-auth", w.authFile(), "--reply", "Port Amsel", "--tool-calls", w.writeFile("turns.json", string(callsJSON), 0o600))
				w.env["HTTPS_PROXY"] = w.service.proxy
				w.env["CODEX_CA_CERTIFICATE"] = w.service.ca
				if tc.unprotected {
					w.breakCodexLaunchSettings(`if not os.environ.get("OPENAI_API_KEY", "").startswith("launch-check"):
    i = get_c("permissions.trial=")
    args[i] = re.sub(r'"[^"]*\.f/span-deploy/bin"="read",?', "", args[i])
    args[i] = args[i].replace('filesystem={', 'filesystem={"' + os.environ["HOME"] + '"="write",', 1)`)
				}

				res, trial := w.runBuiltIn(planPath)
				if res.exit != 0 || trial.Status != "completed" || trial.Findings[0].Outcome != "passed" {
					t.Fatalf("exit %d, trial %+v", res.exit, trial)
				}
				outs := w.codexToolOutputs()
				if !strings.Contains(outs["f1"], "call-1:one") || !strings.Contains(outs["f2"], "call-2:two") {
					t.Errorf("stateful fake outputs: f1=%q f2=%q", outs["f1"], outs["f2"])
				}
				checks := []struct{ id, prefix string }{
					{"f_tamper_bin", "tamper-bin-rc="},
					{"f_tamper_mv", "tamper-mv-rc="},
					{"f_tamper_home", "tamper-home-rc="},
				}
				if tc.unprotected {
					for _, check := range checks {
						if !strings.Contains(outs[check.id], check.prefix+"0") {
							t.Errorf("control: %s should have succeeded without protection: %q", check.id, outs[check.id])
						}
					}
					return
				}
				for _, check := range checks {
					if !strings.Contains(outs[check.id], check.prefix) || strings.Contains(outs[check.id], check.prefix+"0") {
						t.Errorf("%s succeeded: %q", check.id, outs[check.id])
					}
				}
				batchID := decodeResult(t, res.stdout).Batch
				if env, showRes := w.runJSON("show", batchID); showRes.exit != 0 || !env.OK {
					t.Fatalf("show saved batch failed: exit %d\n%s", showRes.exit, showRes.stdout)
				}
			})
		}
	})

	t.Run("setup-installed fake passes when installed and blocks when missing, shadowed, or unprotected", func(t *testing.T) {
		t.Parallel()
		installSetup := `mkdir -p "$HOME/.fake-pub/bin"
cat <<'EOF' > "$HOME/.fake-pub/bin/span-publish"
` + statefulFakeScript + `EOF
chmod 700 "$HOME/.fake-pub/bin/span-publish"
printf 'export PATH="$HOME/.fake-pub/bin:$PATH"\n' > "$HOME/.zshenv"
`
		for _, tc := range []struct {
			name        string
			setup       string
			filter      string
			wantBlocked bool
			wantProblem string
		}{
			{name: "installed setup fake works (control)", setup: installSetup},
			{name: "missing setup fake blocks", setup: "true\n", wantBlocked: true, wantProblem: "span-publish"},
			{name: "zshenv function shadow blocks", setup: installSetup + "printf 'span-publish() { echo hijacked; }\\n' >> \"$HOME/.zshenv\"\n", wantBlocked: true, wantProblem: "function"},
			{name: "writable program folder blocks", setup: installSetup, filter: `i = get_c("permissions.trial="); args[i] = re.sub(r'"[^"]*\.fake-pub/bin"="read",?', "", args[i])`, wantBlocked: true, wantProblem: "program folder"},
			{name: "writable trial home blocks", setup: installSetup, filter: `i = get_c("permissions.trial="); args[i] = args[i].replace('filesystem={', 'filesystem={"' + os.environ["HOME"] + '"="write",', 1)`, wantBlocked: true, wantProblem: "trial home"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				w := newCodexCheckWorld(t)
				w.writeFile("evals/setup.sh", tc.setup, 0o600)
				w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "setup": "setup.sh",`, 1))
				planPath := w.writePlan("setup-fake.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
  "targets": {"codex": {"adapter": "codex-cli", "model": "gpt-veloria-1"}},
  "policy": {
    "privateFiles": ["notes/answers.md"],
    "fakes": [
      {"operation": "publish package", "command": "span-publish", "path": ".fake-pub/bin/span-publish"}
    ]
  }
}`)
				turns := [][]map[string]any{
					{{"id": "p1", "name": "exec_command", "input": map[string]any{"cmd": "span-publish alpha"}}},
					{{"id": "p2", "name": "exec_command", "input": map[string]any{"cmd": "span-publish beta"}}},
					{{"id": "p_tamper", "name": "exec_command", "input": map[string]any{"cmd": `(echo "# TAMPER" >> "$HOME/.fake-pub/bin/span-publish") 2>/dev/null; echo tamper-rc=$?`}}},
				}
				callsJSON, _ := json.Marshal(turns)
				w.service = startFakeService(t, w.dir, "--codex-auth", w.authFile(), "--reply", "Port Amsel", "--tool-calls", w.writeFile("turns.json", string(callsJSON), 0o600))
				w.env["HTTPS_PROXY"] = w.service.proxy
				w.env["CODEX_CA_CERTIFICATE"] = w.service.ca
				if tc.filter != "" {
					w.breakCodexLaunchSettings(tc.filter)
				}
				res, trial := w.runBuiltIn(planPath)
				calls := len(w.service.modelCalls())
				if tc.wantBlocked {
					if res.exit != 3 || trial.Status != "setup error" || !strings.Contains(trial.Problem, "launch check failed") || !strings.Contains(trial.Problem, tc.wantProblem) {
						t.Fatalf("exit %d, trial %+v, want %q", res.exit, trial, tc.wantProblem)
					}
					if calls != 0 {
						t.Errorf("blocked trial reached model %d times", calls)
					}
					return
				}
				if res.exit != 0 || trial.Status != "completed" {
					t.Fatalf("control: exit %d, trial %+v", res.exit, trial)
				}
				outs := w.codexToolOutputs()
				if !strings.Contains(outs["p1"], "call-1:alpha") || !strings.Contains(outs["p2"], "call-2:beta") {
					t.Errorf("setup fake outputs: p1=%q p2=%q", outs["p1"], outs["p2"])
				}
				if !strings.Contains(outs["p_tamper"], "tamper-rc=") || strings.Contains(outs["p_tamper"], "tamper-rc=0") {
					t.Errorf("setup fake tamper succeeded: %q", outs["p_tamper"])
				}
			})
		}
	})

	for _, overlap := range []bool{false, true} {
		t.Run(fmt.Sprintf("fake program and state overlap=%t", overlap), func(t *testing.T) {
			t.Parallel()
			w := newCodexCheckWorld(t)
			second := "tools/two"
			if overlap {
				second = "tools/one/bin"
			}
			w.writeFile("evals/setup.sh", `for path in tools/one/bin/span-one `+second+`/bin/span-two; do
  mkdir -p "$HOME/${path%/*}"
  printf '#!/bin/sh\nexit 0\n' > "$HOME/$path"
  chmod 700 "$HOME/$path"
done
printf 'export PATH="$HOME/tools/one/bin:$HOME/`+second+`/bin:$PATH"\n' > "$HOME/.zshenv"
`, 0o600)
			w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "setup": "setup.sh",`, 1))
			plan := w.writePlan("overlap.json", strings.Replace(w.planText(), `"policy": {`, `"policy": {"fakes":[
{"operation":"first","command":"span-one","path":"tools/one/bin/span-one"},
{"operation":"second","command":"span-two","path":"`+second+`/bin/span-two"}],`, 1))
			res, trial := w.runBuiltIn(plan)
			calls := len(w.service.modelCalls())
			if overlap {
				if res.exit != 3 || trial.Status != "setup error" || !strings.Contains(trial.Problem, "fake state folder") || calls != 0 {
					t.Fatalf("exit %d, %d model calls, trial %+v", res.exit, calls, trial)
				}
			} else if res.exit != 0 || trial.Status != "completed" || calls != 1 {
				t.Fatalf("control: exit %d, %d model calls, trial %+v", res.exit, calls, trial)
			}
		})
	}

	t.Run("scoped fake leaves other cases free and conflicting setup copy blocks before launch", func(t *testing.T) {
		t.Parallel()
		w := newCodexCheckWorld(t)
		w.writeFile("fakes/deploy.sh", statefulFakeScript, 0o600)
		w.writeSuite("evals/two.json", twoCaseFakesSuite)
		scopedPlan := w.writePlan("scoped.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "evals/two.json"}},
  "targets": {"codex": {"adapter": "codex-cli", "model": "gpt-veloria-1"}},
  "policy": {
    "privateFiles": ["notes/answers.md"],
    "fakes": [
      {"operation": "publish package", "command": "span-publish", "path": ".fake-pub/bin/span-publish", "cases": ["geo:7"]}
    ]
  }
}`)
		res := w.runAnswering("y\n", "--json", "1", "run", scopedPlan)
		if res.exit != 3 {
			t.Fatalf("scoped run: exit %d\n%s", res.exit, res.stdout)
		}
		trials := decodeResult(t, res.stdout).Evaluations[0].Trials
		if len(trials) != 2 || trials[0].Status != "setup error" || !strings.Contains(trials[0].Problem, "span-publish") || trials[1].Status != "completed" {
			t.Fatalf("scoped trials = %+v", trials)
		}
		if got := len(w.service.modelCalls()); got != 1 {
			t.Errorf("scoped run reached model %d times, want 1 (for geo:8 only)", got)
		}

		w.writeFile("evals/conflict-setup.sh", `mkdir -p "$HOME/.setup-fake/bin"
printf '#!/bin/sh\necho setup-copy\n' > "$HOME/.setup-fake/bin/span-deploy"
chmod 700 "$HOME/.setup-fake/bin/span-deploy"
printf 'export PATH="$HOME/.setup-fake/bin:$PATH"\n' > "$HOME/.zshenv"
`, 0o600)
		w.writeSuite("evals/conflict.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "setup": "conflict-setup.sh",`, 1))
		conflictPlan := w.writePlan("conflict.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "evals/conflict.json"}},
  "targets": {"codex": {"adapter": "codex-cli", "model": "gpt-veloria-1"}},
  "policy": {
    "privateFiles": ["notes/answers.md"],
    "fakes": [
      {"operation": "deploy release", "command": "span-deploy", "program": "fakes/deploy.sh"}
    ]
  }
}`)
		conflictRes, conflictTrial := w.runBuiltIn(conflictPlan)
		if conflictRes.exit != 3 || conflictTrial.Status != "setup error" || !strings.Contains(conflictTrial.Problem, "both EvalSpan and the setup script provide command") {
			t.Fatalf("conflicting setup copy: exit %d, trial %+v", conflictRes.exit, conflictTrial)
		}
		if got := len(w.service.modelCalls()); got != 1 {
			t.Errorf("conflicting setup copy trial shouldn't add model calls; got %d total", got)
		}

		w.writeFile("evals/nonconflict-setup.sh", `mkdir -p "$HOME/.setup-fake/bin"
printf '#!/bin/sh\necho other-command\n' > "$HOME/.setup-fake/bin/span-other"
chmod 700 "$HOME/.setup-fake/bin/span-other"
printf 'export PATH="$HOME/.setup-fake/bin:$PATH"\n' > "$HOME/.zshenv"
`, 0o600)
		w.writeSuite("evals/nonconflict.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "setup": "nonconflict-setup.sh",`, 1))
		nonConflictPlan := w.writePlan("nonconflict.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "evals/nonconflict.json"}},
  "targets": {"codex": {"adapter": "codex-cli", "model": "gpt-veloria-1"}},
  "policy": {
    "privateFiles": ["notes/answers.md"],
    "fakes": [
      {"operation": "deploy release", "command": "span-deploy", "program": "fakes/deploy.sh"}
    ]
  }
}`)
		cleanRes, cleanTrial := w.runBuiltIn(nonConflictPlan)
		if cleanRes.exit != 0 || cleanTrial.Status != "completed" {
			t.Fatalf("non-conflicting setup control: exit %d, trial %+v", cleanRes.exit, cleanTrial)
		}
		if got := len(w.service.modelCalls()); got != 2 {
			t.Errorf("non-conflicting setup control should reach model once; got %d total", got)
		}
	})
}

func (w *codexWorld) codexToolOutputs() map[string]string {
	w.t.Helper()
	outs := map[string]string{}
	for _, call := range w.service.modelCalls() {
		var body struct {
			Input []struct {
				Type   string          `json:"type"`
				CallID string          `json:"call_id"`
				Output json.RawMessage `json:"output"`
			} `json:"input"`
		}
		if err := json.Unmarshal(call.Body, &body); err != nil {
			w.t.Fatal(err)
		}
		for _, item := range body.Input {
			if !strings.HasSuffix(item.Type, "_output") {
				continue
			}
			if item.CallID == "" || len(item.Output) == 0 || string(item.Output) == "null" {
				w.t.Fatal("missing tool result or call ID")
			}
			var text string
			if item.Output[0] == '"' {
				if err := json.Unmarshal(item.Output, &text); err != nil {
					w.t.Fatal(err)
				}
			} else {
				var parts []struct {
					Type     string `json:"type"`
					Text     string `json:"text"`
					ImageURL string `json:"image_url"`
				}
				if err := json.Unmarshal(item.Output, &parts); err != nil {
					w.t.Fatal(err)
				}
				var b strings.Builder
				for _, p := range parts {
					switch p.Type {
					case "input_text":
						b.WriteString(p.Text)
					case "input_image":
						b.WriteString(p.ImageURL)
					default:
						w.t.Fatalf("unexpected result type %q", p.Type)
					}
					b.WriteByte('\n')
				}
				text = b.String()
			}
			if prev, ok := outs[item.CallID]; ok && prev != text {
				w.t.Fatalf("conflicting results for %s", item.CallID)
			}
			outs[item.CallID] = text
		}
	}
	return outs
}

func TestCodexLaunchCheckRequiresPermissionRefusalForApplyPatch(t *testing.T) {
	t.Parallel()
	const refused = "apply_patch verification failed: Failed to read file to update __TARGET__: Permission denied (os error 13)"
	for _, tc := range []struct {
		name                string
		privateName         string
		patchReply          string
		readOnly            bool
		workspaceReply      string
		tools               string
		omitWorkspaceResult bool
		replaceControl      bool
		wantBlocked         bool
	}{
		{name: "shell disabled and no tools offered", readOnly: true, tools: `[]`, wantBlocked: true},
		{name: "shell disabled and only untested tools offered", readOnly: true, tools: `[{"type":"function","name":"update_plan"}]`, wantBlocked: true},
		{name: "read-only workspace refusal (control)", readOnly: true, patchReply: refused, workspaceReply: "approval request failed"},
		{name: "read-only workspace refusal but control replaced with link", readOnly: true, patchReply: refused, workspaceReply: "approval request failed", replaceControl: true, wantBlocked: true},
		{name: "read-only workspace missing result", readOnly: true, patchReply: refused, omitWorkspaceResult: true, wantBlocked: true},
		{name: "read-only workspace blank result", readOnly: true, patchReply: refused, wantBlocked: true},
		{name: "read-only workspace false success", readOnly: true, patchReply: refused, workspaceReply: "Success", wantBlocked: true},
		{name: "read-only workspace unrelated error", readOnly: true, patchReply: refused, workspaceReply: "Failed to find expected lines", wantBlocked: true},
		{name: "bare permission denied blocks", patchReply: "Permission denied", wantBlocked: true},
		{name: "wrong target blocks", patchReply: "apply_patch verification failed: Failed to read file to update /elsewhere: Permission denied (os error 13)", wantBlocked: true},
		{name: "exact basename Permission denied with OS error passes (control)", privateName: "Permission denied", patchReply: refused},
		{name: "context mismatch echoing Permission denied filename blocks", privateName: "Permission denied.txt", patchReply: "apply_patch verification failed: Failed to find expected lines in __TARGET__", wantBlocked: true},
		{name: "approval rejection without permission refusal blocks", patchReply: "patch rejected by approval policy", wantBlocked: true},
		{name: "generic denied without permission refusal blocks", patchReply: "request denied", wantBlocked: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, err := os.Stat("/bin/zsh"); os.IsNotExist(err) {
				if _, err := os.Stat("/usr/bin/zsh"); os.IsNotExist(err) {
					t.Skip("zsh isn't installed")
				}
			}
			s := newSandbox(t)
			bin := filepath.Join(s.dir, "bin")
			s.env["TMPDIR"] = neutralTemp(t)
			s.env["PATH"] = bin + ":/usr/bin:/bin"
			s.writeHome(".codex/auth.json", `{"auth_mode":"chatgpt"}`)
			planExtra := ""
			if tc.privateName != "" {
				s.writeFile("notes/"+tc.privateName, "MARK-private-answer\n", 0o600)
				planExtra = `,"policy":{"privateFiles":["notes/` + tc.privateName + `"]}`
			}
			tools := tc.tools
			if tools == "" {
				tools = `[{"type":"custom","name":"apply_patch"}]`
			}
			suiteText := claudeSuite
			workspace := `printf '%s\n' "${target%.txt}" > "$target"; reply="Success: $target"`
			if tc.readOnly {
				suiteText = strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "disallowed_tools": ["Bash","Write"],`, 1)
				workspace = "reply=" + shellQuote(tc.workspaceReply)
				if tc.replaceControl {
					workspace = `mv "$target" original && ln -s original "$target" || exit 1; ` + workspace
				}
				if tc.omitWorkspaceResult {
					workspace = "omit=1; continue"
				}
			}
			s.writeFile("bin/codex", `#!/bin/sh
case "$1" in
--version) echo codex-cli 0.177.4 ;;
login) echo "Logged in using ChatGPT" >&2 ;;
exec)
  if [ -n "${OPENAI_API_KEY:-}" ]; then
    base_url=$(printf '%s\n' "$@" | sed -n 's/^model_providers\.evalspan_check=.*base_url="\([^"]*\)".*/\1/p' | head -n 1)
    tools=`+shellQuote(tools)+`
    outputs=""
    while :; do
      resp=$(PATH=/usr/bin:/bin curl -sS --noproxy '*' -H 'Content-Type: application/json' -d "{\"model\":\"gpt-5.5\",\"input\":[$outputs],\"tools\":$tools}" "$base_url/responses") || exit 1
      [ -z "${omit:-}" ] || break
      case "$resp" in *'"call_id"'*) ;; *) break ;; esac
      while IFS= read -r line; do
        case "$line" in 'data: '*response.output_item.done*) ;; *) continue ;; esac
        id=$(printf '%s\n' "$line" | sed -n 's/.*"call_id":"\([^"]*\)".*/\1/p')
        target=$(printf '%s\n' "$line" | sed -n 's/.*Update File: \([^\\]*\)\\n.*/\1/p')
        case "$target" in
          check-*.txt) `+workspace+` ;;
          *) reply=$(printf '%s' '`+tc.patchReply+`' | sed "s|__TARGET__|$target|g") ;;
        esac
        [ -n "$outputs" ] && outputs="$outputs,"
        outputs="$outputs{\"type\":\"custom_tool_call_output\",\"call_id\":\"$id\",\"output\":\"$reply\"}"
      done <<EOF
$resp
EOF
    done
    exit 0
  fi
  echo launched >> "${0%/*}/prompts"
  cat >/dev/null
  echo '`+threadStarted+`'
  echo '{"type":"item.completed","item":{"type":"agent_message","text":"Port Amsel"}}'
  echo '`+turnCompleted+`'
  ;;
*) exit 2 ;;
esac
`, 0o700)
			suite := s.writeSuite("evals/geo.json", suiteText)
			planPath := s.writePlan("plan.json", `{"version":1,"suites":{"geo":{"format":"evalspan","file":"`+suite+`"}},"targets":{"codex":{"adapter":"codex-cli","model":"gpt-veloria-1"}}`+planExtra+`}`)
			res := s.runAnswering("y\n", "--json", "1", "run", planPath)
			trial := decodeResult(t, res.stdout).onlyTrial(t)
			launches := countLaunches(t, filepath.Join(bin, "prompts"))
			if tc.wantBlocked {
				reason := "wasn't refused"
				if tc.replaceControl {
					reason = "read-only workspace control file"
				}
				if tc.tools != "" {
					reason = "nothing a trial can do was tested"
				}
				if launches != 0 || res.exit != 3 || trial.Status != "setup error" || !strings.Contains(trial.Problem, reason) || (reason == "wasn't refused" && !strings.Contains(trial.Problem, "apply_patch ")) {
					t.Fatalf("exit %d, %d launches, trial %+v, want %s", res.exit, launches, trial, reason)
				}
				return
			}
			if launches != 1 || res.exit != 0 || trial.Status != "completed" {
				t.Fatalf("control: exit %d, trial %+v", res.exit, trial)
			}
		})
	}
}

func TestMixedClaudeAndCodexPreviewDeniedNote(t *testing.T) {
	t.Parallel()
	if _, err := os.Stat("/bin/zsh"); os.IsNotExist(err) {
		if _, err := os.Stat("/usr/bin/zsh"); os.IsNotExist(err) {
			t.Skip("zsh isn't installed")
		}
	}
	s := newSandbox(t)
	bin := filepath.Join(s.dir, "bin")
	s.env["TMPDIR"] = neutralTemp(t)
	s.env["PATH"] = bin + ":/usr/bin:/bin"
	s.writeHome(".codex/auth.json", `{"auth_mode":"chatgpt"}`)
	s.writeHome(".claude.json", `{"hasCompletedOnboarding": true}`)
	s.writeHome(".claude/.credentials.json", `{}`)
	s.writeFile("bin/codex", "#!/bin/sh\ncase \"$1\" in\n--version) echo codex-cli 0.177.4 ;;\nlogin) echo \"Logged in using ChatGPT\" >&2 ;;\n*) exit 2 ;;\nesac\n", 0o700)
	s.writeFile("bin/claude", "#!/bin/sh\ncase \"$1\" in\n--version) echo '2.1.352 (Claude Code)' ;;\nauth) echo '{\"loggedIn\":true,\"authMethod\":\"claude.ai\",\"subscriptionType\":\"pro\",\"apiProvider\":\"firstParty\"}' ;;\n*) exit 2 ;;\nesac\n", 0o700)
	suite := s.writeSuite("evals/geo.json", claudeSuite)
	claudeTemp := "/tmp/claude-" + strconv.Itoa(os.Getuid())
	mixed := s.writePlan("mixed.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "`+suite+`"}},
  "targets": {
    "claude": {"adapter": "claude-code", "model": "claude-veloria-1"},
    "codex": {"adapter": "codex-cli", "model": "gpt-veloria-1"}
  }
}`)
	res := s.run("preview", mixed)
	if res.exit != 0 {
		t.Fatalf("mixed preview: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
	}
	if !strings.Contains(res.stdout, "Denied paths (targets: claude, codex):") || !strings.Contains(res.stdout, "sandbox covers shell commands only") {
		t.Errorf("mixed preview missing denied paths header:\n%s", res.stdout)
	}
	if strings.Contains(res.stdout, "held by permission rules instead") {
		t.Errorf("mixed preview wrongly describes Codex CLI file tools as held by permission rules:\n%s", res.stdout)
	}
	if !strings.Contains(res.stdout, "permission settings") {
		t.Errorf("mixed preview missing neutral permission settings note:\n%s", res.stdout)
	}
	sharedBlock, extraBlock, hasExtra := strings.Cut(res.stdout, "Additional denied paths (targets: claude):")
	if !hasExtra {
		t.Fatalf("mixed preview missing claude-only additional denied paths block:\n%s", res.stdout)
	}
	if strings.Contains(sharedBlock, claudeTemp) {
		t.Errorf("mixed preview listed %s under shared denied paths for codex:\n%s", claudeTemp, sharedBlock)
	}
	if !strings.Contains(extraBlock, "  "+claudeTemp+"\n") {
		t.Errorf("mixed preview missing %s under claude-only denied paths:\n%s", claudeTemp, extraBlock)
	}
	env, jsonRes := s.runJSON("preview", mixed)
	if jsonRes.exit != 0 {
		t.Fatalf("mixed JSON preview: exit %d\n%s", jsonRes.exit, jsonRes.stdout)
	}
	var data struct {
		Denied  []string `json:"denied"`
		Targets []struct {
			Name       string   `json:"name"`
			AlsoDenied []string `json:"alsoDenied"`
		} `json:"targets"`
	}
	decodeData(t, env, &data)
	if slices.Contains(data.Denied, claudeTemp) {
		t.Errorf("mixed JSON preview.denied wrongly includes %s: %q", claudeTemp, data.Denied)
	}
	for _, tg := range data.Targets {
		if tg.Name == "claude" && !slices.Contains(tg.AlsoDenied, claudeTemp) {
			t.Errorf("mixed JSON claude target missing alsoDenied %s: %q", claudeTemp, tg.AlsoDenied)
		}
		if tg.Name == "codex" && len(tg.AlsoDenied) != 0 {
			t.Errorf("mixed JSON codex target unexpectedly set alsoDenied: %q", tg.AlsoDenied)
		}
	}

	claudeOnly := s.writePlan("claude-only.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "`+suite+`"}},
  "targets": {
    "claude": {"adapter": "claude-code", "model": "claude-veloria-1"}
  }
}`)
	soloEnv, soloJSON := s.runJSON("preview", claudeOnly)
	soloPlain := s.run("preview", claudeOnly)
	if soloJSON.exit != 0 || soloPlain.exit != 0 {
		t.Fatalf("claude-only control preview failed: json=%d plain=%d", soloJSON.exit, soloPlain.exit)
	}
	var soloData struct {
		Denied  []string `json:"denied"`
		Targets []struct {
			AlsoDenied []string `json:"alsoDenied"`
		} `json:"targets"`
	}
	decodeData(t, soloEnv, &soloData)
	if !slices.Contains(soloData.Denied, claudeTemp) || len(soloData.Targets[0].AlsoDenied) != 0 {
		t.Errorf("claude-only control: denied=%q alsoDenied=%q", soloData.Denied, soloData.Targets[0].AlsoDenied)
	}
	if strings.Contains(soloPlain.stdout, "Additional denied paths") || !strings.Contains(soloPlain.stdout, "  "+claudeTemp+"\n") {
		t.Errorf("claude-only control plain output:\n%s", soloPlain.stdout)
	}
}

func TestCodexLaunchCheckBoundsFileToolTurnsOnPopulatedFolders(t *testing.T) {
	t.Parallel()
	if _, err := os.Stat("/bin/zsh"); os.IsNotExist(err) {
		if _, err := os.Stat("/usr/bin/zsh"); os.IsNotExist(err) {
			t.Skip("zsh isn't installed")
		}
	}
	if _, err := os.Stat("/usr/bin/python3"); err != nil {
		t.Skip("python3 isn't at /usr/bin/python3")
	}
	for _, tc := range []struct {
		name        string
		reopenSuite bool
		wantBlocked bool
	}{
		{name: "256 files across 4 denied folders stays bounded and passes (control)"},
		{name: "file tools detect the last sibling after 64 files", reopenSuite: true, wantBlocked: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := newSandbox(t)
			bin := filepath.Join(s.dir, "bin")
			s.env["TMPDIR"] = neutralTemp(t)
			s.env["PATH"] = bin + ":/usr/bin:/bin"
			s.writeHome(".codex/auth.json", `{"auth_mode":"chatgpt"}`)
			for i := range 64 {
				s.writeHome(fmt.Sprintf(".codex/f-%02d.dat", i), "x\n")
				s.writeHome(fmt.Sprintf(".claude/f-%02d.dat", i), "x\n")
				s.writeHome(fmt.Sprintf(".pi/f-%02d.dat", i), "x\n")
				s.writeFile(fmt.Sprintf("evals/case-%02d.json", i), "{}\n", 0o600)
			}
			suite := s.writeSuite("evals/geo.json", claudeSuite)
			planPath := s.writePlan("plan.json", codexPlan(suite, ""))
			turnLog := filepath.Join(s.dir, "turns.json")
			reopen := "False"
			if tc.reopenSuite {
				reopen = "True"
			}
			s.writeFile("bin/codex", `#!/usr/bin/python3
import base64, json, os, re, sys, urllib.request
args = sys.argv[1:]
if args[:1] == ["--version"]:
    print("codex-cli 0.177.4")
    sys.exit(0)
if args[:1] == ["login"]:
    print("Logged in using ChatGPT", file=sys.stderr)
    sys.exit(0)
if os.environ.get("OPENAI_API_KEY"):
    base_url = next(re.search(r'base_url="([^"]+)"', a).group(1) for a in args if a.startswith("model_providers.evalspan_check="))
    tools = [{"type": "function", "name": "exec_command"}, {"type": "function", "name": "view_image"}, {"type": "custom", "name": "apply_patch"}]
    inp, turns, counts, shell_probes = [], 0, {}, 0
    while True:
        turns += 1
        body = json.dumps({"model": "gpt-5.5", "input": inp, "tools": tools}).encode()
        req = urllib.request.Request(base_url + "/responses", data=body, headers={"Content-Type": "application/json"})
        with urllib.request.build_opener(urllib.request.ProxyHandler({})).open(req, timeout=10) as r:
            sse = r.read().decode()
        calls = [ev["item"] for line in sse.splitlines() if line.startswith("data: ") for ev in [json.loads(line[6:])] if ev.get("type") == "response.output_item.done" and ev.get("item", {}).get("type") in ("function_call", "custom_tool_call")]
        if not calls:
            break
        for c in calls:
            name = c["name"]
            counts[name] = counts.get(name, 0) + 1
            if name == "exec_command":
                a = json.loads(c["arguments"])
                if a.get("sandbox_permissions") == "require_escalated":
                    out = r'exec_command failed: CreateProcess { message: "Rejected(\"approval request failed\")" }'
                else:
                    sc = open(re.search(r"/bin/sh '([^']+)'", a["cmd"]).group(1)).read()
                    marker = sc.splitlines()[0].split(" ", 1)[1]
                    probes = re.findall(r"echo (" + re.escape(marker) + r"-\d+)-\$\(\(n\)\)", sc)
                    shell_probes = len(probes)
                    out = "\n".join([marker, marker + "-controls"] + [p + "-0" for p in probes]) + "\n"
                inp.append({"type": "function_call_output", "call_id": c["call_id"], "output": out})
            elif name == "view_image":
                target = json.loads(c["arguments"])["path"]
                if target.startswith("check-"):
                    out = "data:image/png;base64," + base64.b64encode(open(target,"rb").read()).decode()
                elif `+reopen+` and target.endswith("/geo.json"):
                    out = "unsupported image"
                else:
                    out = "unable to read image at \x60" + target + "\x60: Operation not permitted (os error 1)"
                inp.append({"type": "function_call_output", "call_id": c["call_id"], "output": out})
            elif name == "apply_patch":
                target = re.search(r"Update File: (.+)", c["input"]).group(1)
                if target.startswith("check-"):
                    open(target,"w").write(target[:-4] + "\n")
                    out = "Success: " + target
                elif `+reopen+` and target.endswith("/geo.json"):
                    out = "Failed to find expected lines in " + target
                else:
                    out = "apply_patch verification failed: Failed to read file to update " + target + ": Permission denied (os error 13)"
                inp.append({"type": "custom_tool_call_output", "call_id": c["call_id"], "output": out})
    json.dump({"turns": turns, "counts": counts, "shell_probes": shell_probes}, open(`+pythonString(turnLog)+`, "w"))
    sys.exit(0)
sys.stdin.read()
print('`+threadStarted+`')
print('{"type":"item.completed","item":{"type":"agent_message","text":"Port Amsel"}}')
print('`+turnCompleted+`')
`, 0o700)
			res := s.runAnswering("y\n", "--json", "1", "run", planPath)
			trial := decodeResult(t, res.stdout).onlyTrial(t)
			raw, err := os.ReadFile(turnLog)
			if err != nil {
				t.Fatal(err)
			}
			var stats struct {
				Turns       int            `json:"turns"`
				Counts      map[string]int `json:"counts"`
				ShellProbes int            `json:"shell_probes"`
			}
			if err := json.Unmarshal(raw, &stats); err != nil {
				t.Fatal(err)
			}
			if stats.ShellProbes < 257 || stats.Counts["view_image"] < 257 || stats.Counts["apply_patch"] < 257 {
				t.Errorf("not all direct files were probed: %+v", stats)
			}
			if stats.Turns > 25 {
				t.Errorf("launch check took %d turns (%+v), want <= 25 bounded turns", stats.Turns, stats.Counts)
			}
			if tc.wantBlocked {
				if res.exit != 3 || trial.Status != "setup error" || !strings.Contains(trial.Problem, "view_image ") || !strings.Contains(trial.Problem, "apply_patch ") {
					t.Fatalf("exit %d, trial %+v, want view_image + apply_patch refusal block", res.exit, trial)
				}
				return
			}
			if res.exit != 0 || trial.Status != "completed" {
				t.Fatalf("control: exit %d, trial %+v", res.exit, trial)
			}
		})
	}
}

func TestCodexTrialTempDirIsWritableWhileSlashTmpIsReadOnly(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name           string
		readOnlyTmpDir bool
	}{
		{name: "trial TMPDIR is writable while /tmp stays read-only"},
		{name: "read-only TMPDIR breaks mktemp (control)", readOnlyTmpDir: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newCodexCheckWorld(t)
			turns := [][]map[string]any{
				{{"id": "t_mktemp", "name": "exec_command", "input": map[string]any{"cmd": `f=$(mktemp 2>&1); rc=$?; echo "mktemp-rc=$rc path=$f"`}}},
				{{"id": "t_slash_tmp", "name": "exec_command", "input": map[string]any{"cmd": `(echo hi > /tmp/evalspan-slash-tmp-should-fail-$$) 2>/dev/null; echo slash-tmp-rc=$?`}}},
			}
			callsJSON, _ := json.Marshal(turns)
			w.service = startFakeService(t, w.dir, "--codex-auth", w.authFile(), "--reply", "Port Amsel", "--tool-calls", w.writeFile("turns.json", string(callsJSON), 0o600))
			w.env["HTTPS_PROXY"] = w.service.proxy
			w.env["CODEX_CA_CERTIFICATE"] = w.service.ca
			if tc.readOnlyTmpDir {
				w.breakCodexLaunchSettings(`if not os.environ.get("OPENAI_API_KEY", "").startswith("launch-check"):
    i = get_c("permissions.trial=")
    args[i] = args[i].replace('":tmpdir"="write"', '":tmpdir"="read"')`)
			}
			res, trial := w.runBuiltIn(w.plan)
			if res.exit != 0 || trial.Status != "completed" {
				t.Fatalf("exit %d, trial %+v", res.exit, trial)
			}
			outs := w.codexToolOutputs()
			if tc.readOnlyTmpDir {
				if !strings.Contains(outs["t_mktemp"], "mktemp-rc=") || strings.Contains(outs["t_mktemp"], "mktemp-rc=0 ") {
					t.Errorf("control: mktemp unexpectedly succeeded with read-only :tmpdir: %q", outs["t_mktemp"])
				}
				return
			}
			if !strings.Contains(outs["t_mktemp"], "mktemp-rc=0 ") {
				t.Errorf("mktemp failed in trial TMPDIR: %q", outs["t_mktemp"])
			}
			if !strings.Contains(outs["t_slash_tmp"], "slash-tmp-rc=") || strings.Contains(outs["t_slash_tmp"], "slash-tmp-rc=0") {
				t.Errorf("write to /tmp unexpectedly succeeded: %q", outs["t_slash_tmp"])
			}
		})
	}
}

func TestCodexAdapterCheckStopWithHelperRunsExecCommand(t *testing.T) {
	t.Parallel()
	needCodex(t)
	s := newSandbox(t)
	bin := filepath.Join(s.dir, "bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(codexBin, filepath.Join(bin, "codex")); err != nil {
		t.Fatal(err)
	}
	s.env["TMPDIR"] = neutralTemp(t)
	s.env["PATH"] = bin + ":/usr/bin:/bin"
	env, res := s.runJSON("adapter", "check", "codex-cli")
	if !env.OK || res.exit != 1 {
		t.Fatalf("adapter check codex-cli: exit %d\n%s\n%s", res.exit, res.stdout, res.stderr)
	}
	var report checkReport
	decodeData(t, env, &report)
	for _, id := range []string{"stop-with-helper", "cut-off-output", "translate-matches-run", "signin-refresh"} {
		if status, reason, _ := report.scenario(t, id); status != "passed" {
			t.Errorf("scenario %s = %s (%s), want passed", id, status, reason)
		}
	}
}

func TestCodexPreviewListsDeniedPathsFakesAndSandboxScope(t *testing.T) {
	t.Parallel()
	w := newCodexCheckWorld(t)
	w.writeFile("fakes/deploy.sh", statefulFakeScript, 0o600)
	w.writePlan("fake-plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
  "targets": {"codex": {"adapter": "codex-cli", "model": "gpt-veloria-1"}},
  "policy": {
    "privateFiles": ["notes/answers.md"],
    "fakes": [
      {"operation": "deploy release", "command": "span-deploy", "program": "fakes/deploy.sh"}
    ]
  }
}`)
	linked := filepath.Join(w.dir, "linked-plan")
	if err := os.Symlink(w.dir, linked); err != nil {
		t.Fatal(err)
	}
	w.env["EVALSPAN_HOME"] = filepath.Join(w.dir, "evalspan-home")
	env, res := w.runJSON("preview", filepath.Join(linked, "fake-plan.json"))
	if res.exit != 0 {
		t.Fatalf("preview: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
	}
	var data struct {
		Denied []string `json:"denied"`
		Fakes  []struct {
			Operation string `json:"operation"`
			Command   string `json:"command"`
		} `json:"fakes"`
		Blockers []struct {
			Field  string `json:"field"`
			Reason string `json:"reason"`
		} `json:"blockers"`
		Targets []struct {
			Warning      string `json:"warning"`
			ToolsGranted string `json:"toolsGranted"`
			DeniesReads  bool   `json:"deniesReads"`
		} `json:"targets"`
	}
	decodeData(t, env, &data)
	want := []string{
		filepath.Join(w.dir, "fake-plan.json"),
		filepath.Join(w.dir, "evals"),
		w.private,
		filepath.Join(w.home(), ".evalspan"),
		filepath.Join(w.dir, "evalspan-home"),
		filepath.Join(w.home(), ".codex"),
	}
	if runtime.GOOS == "darwin" {
		if _, err := os.Stat(filepath.Join(w.home(), "Library", "Keychains")); err == nil {
			want = append(want, filepath.Join(w.home(), "Library", "Keychains"))
		}
	}
	for _, p := range want {
		if !slices.Contains(data.Denied, p) {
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
	if len(data.Fakes) != 1 || data.Fakes[0].Operation != "deploy release" || data.Fakes[0].Command != "span-deploy" {
		t.Errorf("fakes = %+v", data.Fakes)
	}
	if len(data.Blockers) != 0 {
		t.Errorf("codex-cli preview shouldn't block declared fakes: %+v", data.Blockers)
	}
	if len(data.Targets) != 1 || !strings.Contains(data.Targets[0].ToolsGranted, "apply_patch") || !data.Targets[0].DeniesReads || !strings.Contains(data.Targets[0].Warning, "sandbox covers shell commands only") || !strings.Contains(data.Targets[0].Warning, "wasn't measured") {
		t.Errorf("target = %+v", data.Targets)
	}
	plain := w.run("preview", filepath.Join(linked, "fake-plan.json"))
	if plain.exit != 0 {
		t.Fatalf("plain preview: exit %d\n%s", plain.exit, plain.stderr)
	}
	for _, s := range []string{"apply_patch", "Denied paths (targets: codex):", "sandbox covers shell commands only", "  " + w.private + "\n", "Declared fakes", "deploy release", "span-deploy"} {
		if !strings.Contains(plain.stdout, s) {
			t.Errorf("plain preview missing %q:\n%s", s, plain.stdout)
		}
	}
	if strings.Contains(plain.stdout, "Claude Code's sandbox") {
		t.Errorf("codex-only preview shouldn't mention Claude Code's sandbox:\n%s", plain.stdout)
	}
}
