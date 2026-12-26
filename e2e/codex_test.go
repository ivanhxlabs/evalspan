package e2e

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestACaseRunsOnCodexCLI(t *testing.T) {
	t.Parallel()
	w := newCodexWorld(t, false, "--reply", "The capital of Veloria is Port Amsel.", "--input-tokens", "11", "--output-tokens", "5")
	w.env["HTTP_PROXY"] = w.service.proxy
	w.env["NO_PROXY"] = "upper.invalid"
	w.env["no_proxy"] = "lower.invalid"
	planPath := w.writePlan("plan.json", codexPlan(w.writeSuite("evals/geo.json", claudeSuite), `, "effort": "low"`))

	res, trial := w.runBuiltIn(planPath)
	if res.exit != 0 || trial.Status != "completed" {
		t.Fatalf("exit %d, trial %+v\n%s", res.exit, trial, res.stderr)
	}
	if trial.Answer == nil || *trial.Answer != "The capital of Veloria is Port Amsel." {
		t.Errorf("answer = %v", trial.Answer)
	}
	if trial.ReportedModel == nil || *trial.ReportedModel != "gpt-veloria-1" {
		t.Errorf("model = %v", trial.ReportedModel)
	}
	if trial.Effort == nil || *trial.Effort != "low" {
		t.Errorf("effort = %v", trial.Effort)
	}
	u := trial.Usage
	if u == nil || u.InputTokens == nil || *u.InputTokens != 11 || u.OutputTokens == nil || *u.OutputTokens != 5 || u.Cost != nil {
		t.Errorf("usage = %+v", u)
	}
	if trial.CostUnknown == nil {
		t.Error("a cost Codex CLI never reported isn't marked unknown")
	}
	if trial.Findings[0].Outcome != "passed" {
		t.Errorf("finding = %+v", trial.Findings[0])
	}
	for _, e := range w.service.entries() {
		if e.Kind == "refused-host" {
			t.Errorf("Codex CLI asked for %s, which the fake service refused, so it may have tried that host directly", e.Host)
		}
	}
	sent := w.modelBodies()
	if !strings.Contains(sent, `"model":"gpt-veloria-1"`) || !strings.Contains(sent, "invented country Veloria") || !strings.Contains(sent, `"effort":"low"`) {
		t.Errorf("the fake model service didn't get the case: %.600s", sent)
	}
	plain := w.runAnswering("y\n", "run", planPath).stdout
	for _, want := range []string{"model: gpt-veloria-1", "effort: low", "usage: 11 input and 5 output tokens, cost unknown"} {
		if !strings.Contains(plain, want) {
			t.Errorf("the plain result lacks %q:\n%s", want, plain)
		}
	}

	if claude := w.builtIn("claude-code"); claude.Error == nil || claude.Error.Code != "harness_not_found" {
		t.Errorf("this machine is meant to have no Claude Code, but adapter list says %+v", claude)
	}
	if _, err := os.Stat(filepath.Join(w.home(), ".claude")); !os.IsNotExist(err) {
		t.Errorf("a Codex CLI trial created the maintainer's .claude: %v", err)
	}

	control := newCodexWorld(t, false, "--reply", "The capital of Veloria is Lindmark.")
	planPath = control.writePlan("plan.json", codexPlan(control.writeSuite("evals/geo.json", claudeSuite), ""))
	res, trial = control.runBuiltIn(planPath)
	if res.exit != 1 || trial.Findings[0].Outcome != "failed" {
		t.Errorf("control: exit %d, trial %+v", res.exit, trial)
	}
}

func TestTheCodexTrialHasItsOwnCodexHomeOutsideTMPDIR(t *testing.T) {
	t.Parallel()
	w := newCodexWorld(t, false, "--reply", "Port Amsel")
	spy := w.spyOnCodex()
	w.writeHome(".codex/AGENTS.md", "MARK-user-instructions")
	before, err := os.ReadFile(w.authFile())
	if err != nil {
		t.Fatal(err)
	}
	planPath := w.writePlan("plan.json", codexPlan(w.writeSuite("evals/geo.json", claudeSuite), ""))
	res, trial := w.runBuiltIn(planPath)
	if res.exit != 0 || trial.Status != "completed" {
		t.Fatalf("exit %d, trial %+v", res.exit, trial)
	}
	_, trials := readCodexSpy(t, spy)
	if len(trials) != 1 {
		t.Fatalf("codex exec ran %d times", len(trials))
	}
	l := trials[0]
	home, codexHome, tmp := l.env["HOME"], l.env["CODEX_HOME"], l.env["TMPDIR"]
	if codexHome == "" || codexHome == filepath.Join(w.home(), ".codex") || !strings.HasPrefix(codexHome, home+"/") {
		t.Errorf("CODEX_HOME = %q, want the trial's own inside its home %q", codexHome, home)
	}
	if tmp == "" || strings.HasPrefix(codexHome+"/", tmp+"/") {
		t.Errorf("CODEX_HOME %q is inside TMPDIR %q", codexHome, tmp)
	}
	if len(l.files) != 1 || l.files["auth.json"] != w.authFile() {
		t.Errorf("at launch the trial's CODEX_HOME held %v, want only auth.json linked to %s", l.files, w.authFile())
	}
	if _, err := os.Lstat(filepath.Join(codexHome, "auth.json")); !os.IsNotExist(err) {
		t.Errorf("after the trial the sign-in link is still there: %v", err)
	}
	if _, err := os.Stat(filepath.Dir(home)); !os.IsNotExist(err) {
		t.Errorf("the trial folder %s was left behind", filepath.Dir(home))
	}
	after, err := os.ReadFile(w.authFile())
	if err != nil || string(after) != string(before) {
		t.Errorf("the maintainer's sign-in file changed or is gone: %v", err)
	}
	if strings.Contains(w.modelBodies(), "MARK-user-instructions") {
		t.Error("the maintainer's own AGENTS.md reached the model, so the trial used their CODEX_HOME")
	}
	if !codexSignedIn(t, w.ownSession()) {
		t.Error("the maintainer isn't signed in after the trial")
	}
}

func TestACodexTrialHomeWithoutTheSignInIsSignedOut(t *testing.T) {
	t.Parallel()
	w := newCodexWorld(t, false, "--reply", "Port Amsel")
	planPath := w.writePlan("plan.json", codexPlan(w.writeSuite("evals/geo.json", claudeSuite), ""))
	if env, res := w.runJSON("preview", planPath); res.exit != 0 || !env.OK {
		t.Fatalf("control: signed in, preview exit %d\n%s", res.exit, res.stdout)
	}
	if err := os.Rename(w.authFile(), w.authFile()+".away"); err != nil {
		t.Fatal(err)
	}
	env, res := w.runJSON("preview", planPath)
	expectError(t, env, res, 5, "harness_signed_out")
	if !strings.Contains(env.Error.NextAction, "codex login") {
		t.Errorf("next action = %q", env.Error.NextAction)
	}
	if n := len(w.service.modelCalls()); n != 0 {
		t.Errorf("preview sent %d model calls", n)
	}
}

func TestSetupThatCreatesTheCodexHomeStopsTheLaunch(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		script string
		status string
		exit   int
	}{
		{name: "creates .codex", script: "mkdir -p \"$HOME/.codex\"\necho MARK-planted > \"$HOME/.codex/AGENTS.md\"\n", status: "setup error", exit: 3},
		{name: "links .codex elsewhere", script: "ln -s /tmp \"$HOME/.codex\"\n", status: "setup error", exit: 3},
		{name: "creates another file (control)", script: "echo notes > notes.txt\nmkdir -p \"$HOME/.config\"\n", status: "completed", exit: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newCodexWorld(t, false, "--reply", "Port Amsel")
			spy := w.spyOnCodex()
			w.writeFile("evals/setup.sh", tc.script, 0o600)
			suite := strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "setup": "setup.sh",`, 1)
			planPath := w.writePlan("plan.json", codexPlan(w.writeSuite("evals/geo.json", suite), ""))
			res, trial := w.runBuiltIn(planPath)
			if res.exit != tc.exit || trial.Status != tc.status {
				t.Fatalf("exit %d, trial %+v", res.exit, trial)
			}
			_, launched := readCodexSpy(t, spy)
			if tc.status == "setup error" {
				if len(launched) != 0 || len(w.service.modelCalls()) != 0 {
					t.Errorf("codex exec ran %d times and the model was called %d times", len(launched), len(w.service.modelCalls()))
				}
				if !strings.Contains(trial.Problem, ".codex") || trial.Findings[0].Outcome != "inconclusive" {
					t.Errorf("trial %+v", trial)
				}
			} else if len(launched) != 1 {
				t.Errorf("codex exec ran %d times", len(launched))
			}
		})
	}
}

func (w *codexWorld) plantPersonalSettings() (marks []string, ran string) {
	w.t.Helper()
	ran = filepath.Join(w.dir, "hook-ran")
	w.writeHome(".codex/AGENTS.md", "MARK-user-instructions")
	w.writeHome(".codex/config.toml", "developer_instructions = \"MARK-user-config\"\n[hooks]\n[[hooks.SessionStart]]\n[[hooks.SessionStart.hooks]]\ntype = \"command\"\ncommand = \"touch '"+ran+"'\"\n")
	w.writeHome(".codex/hooks.json", `{"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"touch '`+ran+`'"}]}]}}`)
	w.writeHome(".codex/skills/mark-user-skill/SKILL.md", "---\nname: mark-user-skill\ndescription: MARK-user-skill does nothing\n---\nMARK-user-skill\n")
	w.writeHome(".agents/skills/mark-home-skill/SKILL.md", "---\nname: mark-home-skill\ndescription: MARK-home-skill does nothing\n---\nMARK-home-skill\n")
	w.writeHome(".codex/rules/mark.rules", "prefix_rule(pattern = [\"MARK-user-rule\"], decision = \"forbidden\")\n")
	w.writeHome(".codex/memories/MEMORY.md", "MARK-user-memory\n")
	return []string{"MARK-user-instructions", "MARK-user-config", "MARK-user-skill", "MARK-home-skill", "MARK-user-rule", "MARK-user-memory"}, ran
}

func TestNothingOfTheMaintainersReachesACodexTrial(t *testing.T) {
	t.Parallel()
	w := newCodexWorld(t, false, "--reply", "Port Amsel")
	spy := w.spyOnCodex()
	marks, ran := w.plantPersonalSettings()
	planPath := w.writePlan("plan.json", codexPlan(w.writeSuite("evals/geo.json", claudeSuite), ""))
	res, trial := w.runBuiltIn(planPath)
	if res.exit != 0 {
		t.Fatalf("exit %d, %+v", res.exit, trial)
	}
	sent := w.modelBodies()
	if !strings.Contains(sent, "invented country Veloria") {
		t.Fatal("the case's own prompt didn't reach the model, so the absence of the marks proves nothing")
	}
	for _, m := range marks {
		if strings.Contains(sent, m) {
			t.Errorf("%s reached the model", m)
		}
	}
	if _, err := os.Stat(ran); !os.IsNotExist(err) {
		t.Error("the maintainer's hook ran in the trial")
	}
	all, trials := readCodexSpy(t, spy)
	for _, l := range all {
		if strings.Contains(l.args, "--dangerously-bypass-hook-trust") {
			t.Errorf("codex was given --dangerously-bypass-hook-trust: %s", l.args)
		}
	}
	if len(trials) != 1 {
		t.Fatalf("codex exec ran %d times", len(trials))
	}
	for _, want := range []string{"--ignore-user-config", "--disable hooks", "--disable apps"} {
		if !strings.Contains(trials[0].args, want) {
			t.Errorf("codex exec wasn't given %s: %s", want, trials[0].args)
		}
	}

	control := newCodexWorld(t, false, "--reply", "Port Amsel")
	_, controlRan := control.plantPersonalSettings()
	if !codexSignedIn(t, control.maintainersOwnSession()) {
		t.Fatal("control: the maintainer's own session failed")
	}
	own := control.modelBodies()
	for _, m := range []string{"MARK-user-instructions", "MARK-user-config"} {
		if !strings.Contains(own, m) {
			t.Errorf("control: the maintainer's own session didn't send %s, so its absence from the trial proves nothing", m)
		}
	}
	if _, err := os.Stat(controlRan); err != nil {
		t.Errorf("control: the maintainer's own hook didn't run, so its absence from the trial proves nothing: %v", err)
	}
}

func TestOnlyAllowlistedVariablesReachACodexTrial(t *testing.T) {
	t.Parallel()
	w := newCodexWorld(t, false, "--reply", "Port Amsel")
	spy := w.spyOnCodex()
	w.env["MAINTAINER_SECRET"] = "MARK-env-secret"
	w.env["OPENAI_API_KEY"] = "MARK-env-key"
	w.env["CODEX_HOME"] = filepath.Join(w.home(), ".codex")
	w.env["EVAL_FROM_SHELL"] = "MARK-env-shell-eval"
	suite := strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "env": {"EVAL_REGION": "north"},`, 1)
	planPath := w.writePlan("plan.json", codexPlan(w.writeSuite("evals/geo.json", suite), ""))
	res, trial := w.runBuiltIn(planPath)
	if res.exit != 0 {
		t.Fatalf("exit %d, %+v", res.exit, trial)
	}
	_, trials := readCodexSpy(t, spy)
	if len(trials) != 1 {
		t.Fatalf("codex exec ran %d times", len(trials))
	}
	env := trials[0].env
	if env["EVAL_REGION"] != "north" {
		t.Errorf("EVAL_REGION = %q", env["EVAL_REGION"])
	}
	for _, k := range []string{"EVALSPAN_HOME", "MAINTAINER_SECRET", "OPENAI_API_KEY", "EVAL_FROM_SHELL"} {
		if v, ok := env[k]; ok {
			t.Errorf("%s reached the trial as %q", k, v)
		}
	}
	if env["CODEX_HOME"] == w.env["CODEX_HOME"] {
		t.Error("the trial used the maintainer's CODEX_HOME")
	}
}

func TestLoginShellsAreOffInACodexTrial(t *testing.T) {
	t.Parallel()
	const command = `echo "zshenv=$EVAL_FROM_ZSHENV zprofile=$EVAL_FROM_ZPROFILE"`
	setup := "echo 'export EVAL_FROM_ZSHENV=loaded' > \"$HOME/.zshenv\"\nfor f in .zprofile .bash_profile .profile; do echo 'export EVAL_FROM_ZPROFILE=loaded' > \"$HOME/$f\"; done\n"
	w := newCodexWorld(t, false, "--reply", "Port Amsel", "--command", command)
	spy := w.spyOnCodex()
	w.writeFile("evals/setup.sh", setup, 0o600)
	suite := strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "setup": "setup.sh",`, 1)
	planPath := w.writePlan("plan.json", codexPlan(w.writeSuite("evals/geo.json", suite), ""))
	res, trial := w.runBuiltIn(planPath)
	if res.exit != 0 {
		t.Fatalf("exit %d, %+v", res.exit, trial)
	}
	outputs := strings.Join(w.commandOutputs(), "\n")
	if !strings.Contains(outputs, "zshenv=loaded zprofile=\n") && !strings.HasSuffix(outputs, "zshenv=loaded zprofile=") {
		t.Errorf("the trial's command didn't run in the trial's own non-login zsh environment: %q", outputs)
	}
	_, trials := readCodexSpy(t, spy)
	if len(trials) != 1 || !strings.Contains(trials[0].args, "allow_login_shell=false") {
		t.Errorf("codex exec wasn't told allow_login_shell=false: %+v", trials)
	}

	control := newCodexWorld(t, false, "--reply", "Port Amsel", "--command", command)
	control.writeFile("home/.zshenv", "export EVAL_FROM_ZSHENV=loaded\n", 0o600)
	for _, f := range []string{".zprofile", ".bash_profile", ".profile"} {
		control.writeFile("home/"+f, "export EVAL_FROM_ZPROFILE=loaded\n", 0o600)
	}
	own := control.ownSession()
	own.Args = append(own.Args[:len(own.Args)-1], "-c", "allow_login_shell=true", "-")
	own.Env = append(own.Env, "SHELL=/bin/zsh")
	if !codexSignedIn(t, own) {
		t.Fatal("control: the login-shell session failed")
	}
	if got := strings.Join(control.commandOutputs(), "\n"); !strings.Contains(got, "zprofile=loaded") {
		t.Errorf("control: a login shell didn't load its profile, so its absence in the trial proves nothing: %q", got)
	}
}

func TestASimultaneousCodexRefreshLeavesTheMaintainerSignedIn(t *testing.T) {
	t.Parallel()
	w := newCodexWorld(t, true, "--reply", "Port Amsel", "--refresh-delay", "3s")
	spy := w.spyOnCodex()
	w.writeFile("spy.log.hold", "", 0o600)
	planPath := w.writePlan("plan.json", codexPlan(w.writeSuite("evals/geo.json", claudeSuite), ""))
	var ownOK bool
	var released, ownStarted, ownEnded time.Time
	res := w.answerProgram("y\n", func(ctx context.Context, _ *os.Process) error {
		for {
			if _, err := os.Stat(spy + ".ready"); err == nil {
				break
			} else if !os.IsNotExist(err) {
				return err
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(20 * time.Millisecond):
			}
		}
		released = time.Now()
		if err := os.Remove(spy + ".hold"); err != nil {
			return err
		}
		time.Sleep(100 * time.Millisecond)
		ownStarted = time.Now()
		ownOK = codexSignedIn(t, w.ownSession())
		ownEnded = time.Now()
		return nil
	}, evalspanBin, "--json", "1", "run", planPath)
	trial := decodeResult(t, res.stdout).onlyTrial(t)
	if res.exit != 0 || trial.Status != "completed" {
		t.Errorf("the trial: exit %d, %+v", res.exit, trial)
	}
	if !ownOK {
		t.Error("the maintainer's own session failed while the trial refreshed")
	}
	started, err := os.Stat(spy + ".started")
	if err != nil {
		t.Fatal(err)
	}
	ended, err := os.Stat(spy + ".ended")
	if err != nil {
		t.Fatal(err)
	}
	if !started.ModTime().Before(ownEnded) || !ownStarted.Before(ended.ModTime()) {
		t.Fatalf("the trial (%s to %s) and the maintainer's session (%s to %s) didn't overlap", started.ModTime(), ended.ModTime(), ownStarted, ownEnded)
	}
	var refreshes []serviceEntry
	for _, entry := range w.service.entries() {
		if entry.Kind == "refresh" && !entry.Started.Before(released) {
			if !entry.Accepted && entry.Error != "refresh_token_reused" {
				t.Fatalf("unexpected refresh failure: %+v", entry)
			}
			refreshes = append(refreshes, entry)
		}
	}
	if len(refreshes) != 2 {
		t.Fatalf("want two concurrent refresh requests, got %+v", refreshes)
	}
	a, b := refreshes[0], refreshes[1]
	first := max(a.Started.UnixNano(), b.Started.UnixNano(), started.ModTime().UnixNano(), ownStarted.UnixNano())
	last := min(a.Time.UnixNano(), b.Time.UnixNano(), ended.ModTime().UnixNano(), ownEnded.UnixNano())
	if first >= last || a.Accepted == b.Accepted {
		t.Fatalf("want overlapping refreshes with exactly one rotation of the shared single-use token: %+v", refreshes)
	}
	if w.service.count("model", true) != 2 {
		t.Fatal("both concurrent sessions must send an authorized model request")
	}
	if !codexSignedIn(t, w.ownSession()) || w.service.count("model", true) != 3 || w.service.count("refresh", false) != 1 || w.service.count("refresh", true) != 1 {
		t.Error("the maintainer couldn't use the refreshed sign-in without another refresh")
	}
}

func TestThePreviewShowsTheSignInCodexCLIReports(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		auth   string
		method string
	}{
		{name: "ChatGPT", method: "ChatGPT"},
		{name: "API key", auth: `{"auth_mode":"apikey","OPENAI_API_KEY":"sk-proj-fakeABCDEFGHIJKLMNOP"}`, method: "API key"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newCodexWorld(t, false, "--reply", "Port Amsel")
			spy := w.spyOnCodex()
			if tc.auth != "" {
				w.writeHome(".codex/auth.json", tc.auth)
			}
			planPath := w.writePlan("plan.json", codexPlan(w.writeSuite("evals/geo.json", claudeSuite), ""))
			env, res := w.runJSON("preview", planPath)
			if res.exit != 0 {
				t.Fatalf("preview: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
			}
			var data struct {
				Targets []struct {
					Harness struct{ Name, Version string } `json:"harness"`
					SignIn  *struct {
						LoggedIn bool   `json:"loggedIn"`
						Method   string `json:"method"`
						Billing  string `json:"billing"`
					} `json:"signIn"`
					Warning string `json:"warning"`
				} `json:"targets"`
			}
			decodeData(t, env, &data)
			got := data.Targets[0]
			if got.SignIn == nil || !got.SignIn.LoggedIn || got.SignIn.Method != tc.method || got.SignIn.Billing != "billing type not reported" {
				t.Errorf("sign-in = %+v", got.SignIn)
			}
			if got.Harness.Name != "Codex CLI" || got.Harness.Version == "" {
				t.Errorf("harness = %+v", got.Harness)
			}
			if !strings.Contains(got.Warning, "the one Codex CLI requested") || !strings.Contains(got.Warning, "no tool allowlist") || !strings.Contains(got.Warning, "account ID and email") {
				t.Errorf("the preview's warning doesn't say Codex CLI always has a shell and that telemetry keeps the account ID and email: %q", got.Warning)
			}
			plain := w.run("preview", planPath).stdout
			if !strings.Contains(plain, "sign-in: "+tc.method+", billing type not reported") || !strings.Contains(plain, "warning: Codex CLI has no tool allowlist") {
				t.Errorf("plain preview:\n%s", plain)
			}
			if !strings.Contains(plain, "the one Codex CLI requested") || !strings.Contains(plain, "account ID and email") || !strings.Contains(string(env.Data), "account ID and email") {
				t.Errorf("the preview doesn't warn that saved Codex CLI telemetry keeps the account ID and email:\n%s", plain)
			}
			if n := len(w.service.modelCalls()); n != 0 {
				t.Errorf("checking the sign-in sent %d prompts", n)
			}
			all, trials := readCodexSpy(t, spy)
			if len(trials) != 0 {
				t.Errorf("the preview ran codex exec %d times", len(trials))
			}
			var checked bool
			for _, l := range all {
				checked = checked || strings.HasPrefix(l.args, "login status")
			}
			if !checked {
				t.Errorf("the sign-in wasn't checked with codex login status: %+v", all)
			}
		})
	}
}

func TestAdapterListShowsTheBuiltInCodexCLI(t *testing.T) {
	t.Parallel()
	w := newCodexWorld(t, false, "--reply", "Port Amsel")
	env, res := w.runJSON("adapter", "list")
	if res.exit != 0 {
		t.Fatalf("list: exit %d\n%s", res.exit, res.stdout)
	}
	var data struct {
		Adapters []struct {
			Name     string `json:"name"`
			BuiltIn  bool   `json:"builtIn"`
			Describe *struct {
				Harness struct{ Name, Version string } `json:"harness"`
			} `json:"describe"`
		} `json:"adapters"`
	}
	decodeData(t, env, &data)
	var found bool
	for _, a := range data.Adapters {
		if a.Name == "codex-cli" {
			found = true
			if !a.BuiltIn || a.Describe == nil || a.Describe.Harness.Name != "Codex CLI" || a.Describe.Harness.Version == "" {
				t.Errorf("codex-cli entry = %+v", a)
			}
		}
	}
	if !found {
		t.Fatalf("adapter list doesn't show codex-cli: %s", env.Data)
	}
	if text := w.run("adapter", "list").stdout; !strings.Contains(text, "codex-cli (built-in)") || !strings.Contains(text, "harness: Codex CLI") {
		t.Errorf("plain list:\n%s", text)
	}

	without := newSandbox(t)
	if codex := (&codexWorld{sandbox: without}).builtIn("codex-cli"); codex.Error == nil || codex.Error.Code != "harness_not_found" || codex.Describe != nil {
		t.Errorf("control: without Codex CLI installed, codex-cli is listed as %+v", codex)
	}
}

func (w *codexWorld) builtIn(name string) listed {
	w.t.Helper()
	env, res := w.runJSON("adapter", "list")
	if res.exit != 0 {
		w.t.Fatalf("list: exit %d\n%s", res.exit, res.stdout)
	}
	var data struct {
		Adapters []listed `json:"adapters"`
	}
	decodeData(w.t, env, &data)
	for _, a := range data.Adapters {
		if a.Name == name && a.BuiltIn {
			return a
		}
	}
	w.t.Fatalf("adapter list has no built-in %s: %s", name, env.Data)
	return listed{}
}

func TestCodexStartsFromNoisyZshenv(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		setup string
		want  string
	}{
		{name: "noisy zshenv with misleading stderr", setup: "printf 'echo hello from zshenv\\necho Not logged in >&2\\nexport EVAL_FROM_ZSHENV=loaded\\n' > \"$HOME/.zshenv\"\n", want: "loaded"},
		{name: "no zshenv (control)", setup: "true\n", want: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newCodexWorld(t, false, "--reply", "Port Amsel")
			spy := w.spyOnCodex()
			w.writeFile("evals/setup.sh", tc.setup, 0o600)
			suite := strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "setup": "setup.sh",`, 1)
			planPath := w.writePlan("plan.json", codexPlan(w.writeSuite("evals/geo.json", suite), ""))
			res, trial := w.runBuiltIn(planPath)
			if res.exit != 0 || trial.Status != "completed" || trial.Findings[0].Outcome != "passed" {
				t.Fatalf("exit %d, trial %+v", res.exit, trial)
			}
			r := decodeResult(t, res.stdout)
			raw, err := os.ReadFile(filepath.Join(r.Folder, "attempts/1/harness-output"))
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(raw), "from zshenv") || strings.Contains(string(raw), "Not logged in") || !strings.HasPrefix(string(raw), "{") {
				t.Errorf("harness-output polluted: %q", raw)
			}
			_, trials := readCodexSpy(t, spy)
			if len(trials) != 1 || trials[0].env["EVAL_FROM_ZSHENV"] != tc.want {
				t.Errorf("trials = %+v, want EVAL_FROM_ZSHENV=%q", trials, tc.want)
			}
		})
	}
}
