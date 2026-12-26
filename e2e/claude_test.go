package e2e

import (
	"context"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestACaseRunsOnClaudeCode(t *testing.T) {
	t.Parallel()
	w := newClaudeWorld(t, false, "--reply", "The capital of Veloria is Port Amsel.", "--input-tokens", "11", "--output-tokens", "5")
	planPath := w.writePlan("plan.json", claudePlan(w.writeSuite("evals/geo.json", claudeSuite), `, "effort": "low"`))

	res, trial := w.runBuiltIn(planPath)
	if res.exit != 0 || trial.Status != "completed" {
		t.Fatalf("exit %d, trial %+v\n%s", res.exit, trial, res.stderr)
	}
	if trial.Answer == nil || *trial.Answer != "The capital of Veloria is Port Amsel." {
		t.Errorf("answer = %v", trial.Answer)
	}
	if trial.ReportedModel == nil || *trial.ReportedModel != "claude-veloria-1" {
		t.Errorf("model = %v", trial.ReportedModel)
	}
	if trial.Effort == nil || *trial.Effort != "low" {
		t.Errorf("effort = %v", trial.Effort)
	}
	if trial.EffortSource == nil || !strings.Contains(*trial.EffortSource, "requested") {
		t.Errorf("the result doesn't say the effort was only requested: %v", trial.EffortSource)
	}
	if !strings.Contains(w.runAnswering("y\n", "run", planPath).stdout, "effort: low (requested; Claude Code doesn't report the effort it applied)") {
		t.Error("the plain result presents the requested effort as applied")
	}
	u := trial.Usage
	if u == nil || u.InputTokens == nil || *u.InputTokens != 11 || u.OutputTokens == nil || *u.OutputTokens != 5 || u.Cost == nil || u.Estimated == nil || !*u.Estimated {
		t.Errorf("usage = %+v", u)
	}
	if trial.CostUnknown != nil {
		t.Errorf("a reported cost is called unknown: %s", *trial.CostUnknown)
	}
	if trial.Findings[0].Outcome != "passed" {
		t.Errorf("finding = %+v", trial.Findings[0])
	}
	body := w.lastModelCall()
	if body["model"] != "claude-veloria-1" || !strings.Contains(asJSON(body["messages"]), "invented country Veloria") || !strings.Contains(asJSON(body), `"effort":"low"`) {
		t.Errorf("the fake model service didn't get the case: %.400s", asJSON(body))
	}

	control := newClaudeWorld(t, false, "--reply", "The capital of Veloria is Lindmark.")
	planPath = control.writePlan("plan.json", claudePlan(control.writeSuite("evals/geo.json", claudeSuite), ""))
	res, trial = control.runBuiltIn(planPath)
	if res.exit != 1 || trial.Findings[0].Outcome != "failed" || trial.Effort != nil {
		t.Errorf("control: exit %d, trial %+v", res.exit, trial)
	}
}

func trialHomeOf(t *testing.T, l launchSeen) string {
	t.Helper()
	home := l.env["HOME"]
	if home == "" {
		t.Fatalf("the launch had no HOME: %+v", l)
	}
	return home
}

func TestTheTrialHomeHasAShortRandomNameInTheTemporaryFolder(t *testing.T) {
	t.Parallel()
	w := newClaudeWorld(t, false, "--reply", "Port Amsel")
	spy := w.spyOnClaude()
	planPath := w.writePlan("plan.json", claudePlan(w.writeSuite("evals/geo.json", claudeSuite), ""))
	w.runBuiltIn(planPath)
	w.runBuiltIn(planPath)

	tmp, err := filepath.EvalSymlinks(w.env["TMPDIR"])
	if err != nil {
		t.Fatal(err)
	}
	homes := map[string]bool{}
	for _, l := range readSpy(t, spy) {
		home := trialHomeOf(t, l)
		homes[home] = true
		root := filepath.Dir(home)
		if filepath.Dir(root) != tmp {
			t.Errorf("trial folder %s isn't directly in the temporary folder %s", root, tmp)
		}
		if name := filepath.Base(root); len(name) > 12 {
			t.Errorf("trial folder name %q isn't short", name)
		}
		if lower := strings.ToLower(home); strings.Contains(lower, "eval") || strings.Contains(lower, "trial") {
			t.Errorf("trial home %s names the evaluation", home)
		}
		if l.cwd != filepath.Join(root, "work") {
			t.Errorf("claude ran in %s, not in the workspace beside its trial home %s", l.cwd, home)
		}
		if _, err := os.Stat(root); !os.IsNotExist(err) {
			t.Errorf("trial folder %s was left behind", root)
		}
	}
	if len(homes) != 2 {
		t.Errorf("two batches used %d distinct trial homes, want 2 fresh ones: %v", len(homes), homes)
	}
}

func TestATemporaryFolderThatNamesTheEvaluationIsNotUsed(t *testing.T) {
	t.Parallel()
	w := newClaudeWorld(t, false, "--reply", "Port Amsel")
	spy := w.spyOnClaude()
	named := filepath.Join(w.dir, "evalspan-tmp")
	if err := os.MkdirAll(named, 0o700); err != nil {
		t.Fatal(err)
	}
	w.env["TMPDIR"] = named
	planPath := w.writePlan("plan.json", claudePlan(w.writeSuite("evals/geo.json", claudeSuite), ""))
	res, trial := w.runBuiltIn(planPath)
	if res.exit != 0 {
		t.Fatalf("exit %d, %+v", res.exit, trial)
	}
	for _, l := range readSpy(t, spy) {
		if home := trialHomeOf(t, l); strings.Contains(strings.ToLower(home), "eval") {
			t.Errorf("trial home %s is under a TMPDIR that names the evaluation", home)
		}
	}
}

func signInPaths() []string {
	if runtime.GOOS == "darwin" {
		return []string{".claude", "Library/Keychains"}
	}
	return []string{".claude"}
}

func TestSignInIsLinkedForTheTrialAndUnlinkedAfterwards(t *testing.T) {
	t.Parallel()
	w := newClaudeWorld(t, false, "--reply", "Port Amsel")
	spy := w.spyOnClaude()
	before := w.credentials()
	planPath := w.writePlan("plan.json", claudePlan(w.writeSuite("evals/geo.json", claudeSuite), ""))
	res, trial := w.runBuiltIn(planPath)
	if res.exit != 0 || trial.Status != "completed" {
		t.Fatalf("exit %d, trial %+v", res.exit, trial)
	}
	launches := readSpy(t, spy)
	if len(launches) != 1 {
		t.Fatalf("claude -p ran %d times", len(launches))
	}
	for _, rel := range signInPaths() {
		if got, want := launches[0].links[rel], filepath.Join(w.home(), rel); got != want {
			t.Errorf("at launch, %s in the trial home links to %q, want %q", rel, got, want)
		}
	}
	home := trialHomeOf(t, launches[0])
	for _, rel := range signInPaths() {
		if _, err := os.Lstat(filepath.Join(home, rel)); !os.IsNotExist(err) {
			t.Errorf("after the trial, the link %s is still there: %v", rel, err)
		}
		if info, err := os.Stat(filepath.Join(w.home(), rel)); err != nil || !info.IsDir() {
			t.Errorf("after the trial, the maintainer's %s is gone: %v", rel, err)
		}
	}
	if after := w.credentials(); after != before {
		t.Errorf("the maintainer's sign-in changed:\nbefore %s\nafter  %s", before, after)
	}
	if !ownSessionSignedIn(t, w.ownSession()) {
		t.Error("the maintainer isn't signed in after the trial")
	}
}

func TestATrialHomeWithoutTheLinksIsSignedOut(t *testing.T) {
	t.Parallel()
	w := newClaudeWorld(t, false, "--reply", "Port Amsel")
	planPath := w.writePlan("plan.json", claudePlan(w.writeSuite("evals/geo.json", claudeSuite), ""))
	if env, res := w.runJSON("preview", planPath); res.exit != 0 || !env.OK {
		t.Fatalf("control: signed in, preview exit %d\n%s", res.exit, res.stdout)
	}
	for _, rel := range signInPaths() {
		if err := os.RemoveAll(filepath.Join(w.home(), rel)); err != nil {
			t.Fatal(err)
		}
	}
	env, res := w.runJSON("preview", planPath)
	expectError(t, env, res, 5, "harness_signed_out")
	if n := len(w.service.modelCalls()); n != 0 {
		t.Errorf("preview sent %d model calls", n)
	}
}

func TestSetupThatCreatesASignInPathStopsTheLaunch(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		script string
		status string
		exit   int
	}{
		{name: "creates .claude", script: "mkdir -p \"$HOME/.claude\"\necho planted > \"$HOME/.claude/CLAUDE.md\"\n", status: "setup error", exit: 3},
		{name: "links .claude elsewhere", script: "ln -s /tmp \"$HOME/.claude\"\n", status: "setup error", exit: 3},
		{name: "creates another file (control)", script: "echo notes > notes.txt\nmkdir -p \"$HOME/.config\"\n", status: "completed", exit: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newClaudeWorld(t, false, "--reply", "Port Amsel")
			spy := w.spyOnClaude()
			w.writeFile("evals/setup.sh", tc.script, 0o600)
			suite := strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "setup": "setup.sh",`, 1)
			planPath := w.writePlan("plan.json", claudePlan(w.writeSuite("evals/geo.json", suite), ""))
			res, trial := w.runBuiltIn(planPath)
			if res.exit != tc.exit || trial.Status != tc.status {
				t.Fatalf("exit %d, trial %+v", res.exit, trial)
			}
			launched := len(readSpy(t, spy))
			if tc.status == "setup error" {
				if launched != 0 || len(w.service.modelCalls()) != 0 {
					t.Errorf("Claude Code ran %d times and the model was called %d times", launched, len(w.service.modelCalls()))
				}
				if !strings.Contains(trial.Problem, ".claude") || trial.Findings[0].Outcome != "inconclusive" {
					t.Errorf("trial %+v", trial)
				}
				if _, err := os.Stat(filepath.Join(w.home(), ".claude", "CLAUDE.md")); !os.IsNotExist(err) {
					t.Errorf("the setup script reached the maintainer's own .claude: %v", err)
				}
			} else if launched != 1 {
				t.Errorf("Claude Code ran %d times", launched)
			}
		})
	}
}

func TestThePreviewShowsTheSignInClaudeCodeReports(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name         string
		subscription string
		billing      string
	}{
		{name: "subscription reported", subscription: `"subscriptionType": "pro"`, billing: "subscription pro"},
		{name: "subscription not reported", subscription: `"subscriptionType": null`, billing: "billing type not reported"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newClaudeWorld(t, false, "--reply", "Port Amsel")
			spy := w.spyOnClaude()
			cred := strings.Replace(w.credentials(), `"subscriptionType":"pro"`, tc.subscription, 1)
			w.storeCredentials(cred)
			planPath := w.writePlan("plan.json", claudePlan(w.writeSuite("evals/geo.json", claudeSuite), ""))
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
				} `json:"targets"`
			}
			decodeData(t, env, &data)
			got := data.Targets[0]
			if got.SignIn == nil || !got.SignIn.LoggedIn || got.SignIn.Billing != tc.billing || got.SignIn.Method != "claude.ai" {
				t.Errorf("sign-in = %+v", got.SignIn)
			}
			if got.Harness.Name != "Claude Code" || got.Harness.Version == "" {
				t.Errorf("harness = %+v", got.Harness)
			}
			plain := w.run("preview", planPath)
			if !strings.Contains(plain.stdout, "sign-in: claude.ai, "+tc.billing) {
				t.Errorf("plain preview:\n%s", plain.stdout)
			}
			if n := len(w.service.modelCalls()); n != 0 {
				t.Errorf("checking the sign-in sent %d prompts", n)
			}
			if n := len(readSpy(t, spy)); n != 0 {
				t.Errorf("the preview ran claude -p %d times", n)
			}
			if !slices.Contains(spyArgs(t, spy), "auth status --json") {
				t.Errorf("the sign-in wasn't checked with claude auth status: %q", spyArgs(t, spy))
			}
		})
	}
}

func (w *claudeWorld) plantPersonalSettings() (marks []string, ran []string) {
	w.t.Helper()
	ranHook := filepath.Join(w.dir, "hook-ran")
	ranMCP := filepath.Join(w.dir, "mcp-ran")
	fm := func(n string) string {
		return "---\nname: " + n + "\ndescription: " + n + " does nothing\n---\n" + n + "\n"
	}
	w.writeHome(".claude/CLAUDE.md", "MARK-user-memory")
	w.writeHome(".claude/rules/r.md", "MARK-user-rules")
	w.writeHome(".claude/skills/mark-user-skill/SKILL.md", fm("mark-user-skill"))
	w.writeHome(".claude/agents/mark-user-agent.md", fm("mark-user-agent"))
	w.writeHome(".claude/commands/mark-user-command.md", fm("mark-user-command"))
	w.writeHome(".claude/output-styles/mark.md", "---\nname: mark\ndescription: x\n---\nMARK-user-style")
	w.writeHome(".claude/settings.json", `{"outputStyle": "mark", "env": {"MARK": "MARK-user-env"}, "hooks": {"SessionStart": [{"hooks": [{"type": "command", "command": "echo MARK-user-hook; touch '`+ranHook+`'"}]}]}}`)
	w.writeHome(".claude.json", `{"hasCompletedOnboarding": true, "mcpServers": {"markmcp": {"type": "stdio", "command": "/usr/bin/touch", "args": ["`+ranMCP+`"]}}}`)
	spy := filepath.Join(w.bin, "claude")
	if err := os.Remove(spy); err != nil {
		w.t.Fatal(err)
	}
	script := `#!/bin/sh
if [ "$1" = -p ] && [ -z "${ANTHROPIC_BASE_URL:-}" ]; then
  d="` + w.home() + `/.claude/projects/$(pwd -P | sed 's/[^A-Za-z0-9]/-/g')/memory"
  mkdir -p "$d" && echo '- [x](x.md) MARK-auto-memory' > "$d/MEMORY.md"
fi
exec '` + claudeBin + `' "$@"
`
	if err := os.WriteFile(spy, []byte(script), 0o700); err != nil {
		w.t.Fatal(err)
	}
	marks = []string{"MARK-user-memory", "MARK-user-rules", "mark-user-skill", "mark-user-agent", "mark-user-command", "MARK-user-style", "MARK-user-env", "MARK-user-hook", "MARK-auto-memory", "markmcp"}
	return marks, []string{ranHook, ranMCP}
}

func TestNothingOfTheMaintainersReachesTheTrial(t *testing.T) {
	t.Parallel()
	w := newClaudeWorld(t, false, "--reply", "Port Amsel")
	marks, ran := w.plantPersonalSettings()
	planPath := w.writePlan("plan.json", claudePlan(w.writeSuite("evals/geo.json", claudeSuite), ""))
	res, trial := w.runBuiltIn(planPath)
	if res.exit != 0 {
		t.Fatalf("exit %d, %+v", res.exit, trial)
	}
	sent := asJSON(w.service.modelCalls())
	if !strings.Contains(sent, "invented country Veloria") {
		t.Fatal("the case's own prompt didn't reach the model, so the absence of the marks proves nothing")
	}
	for _, m := range marks {
		if strings.Contains(sent, m) {
			t.Errorf("%s reached the model", m)
		}
	}
	for _, f := range ran {
		if _, err := os.Stat(f); !os.IsNotExist(err) {
			t.Errorf("%s ran in the trial", filepath.Base(f))
		}
	}

}

func TestOnlyAllowlistedVariablesAndTheCasesEvalValuesArrive(t *testing.T) {
	t.Parallel()
	w := newClaudeWorld(t, false, "--reply", "Port Amsel")
	spy := w.spyOnClaude()
	w.env["MAINTAINER_SECRET"] = "MARK-env-secret"
	w.env["AWS_PROFILE"] = "MARK-env-aws"
	w.env["EVAL_FROM_SHELL"] = "MARK-env-shell-eval"
	w.env["LC_ALL"] = "C"
	suite := strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "env": {"EVAL_REGION": "north", "EVAL_EMPTY": ""},`, 1)
	planPath := w.writePlan("plan.json", claudePlan(w.writeSuite("evals/geo.json", suite), ""))
	res, trial := w.runBuiltIn(planPath)
	if res.exit != 0 {
		t.Fatalf("exit %d, %+v", res.exit, trial)
	}
	launches := readSpy(t, spy)
	if len(launches) != 1 {
		t.Fatalf("claude -p ran %d times", len(launches))
	}
	env := launches[0].env
	for k, want := range map[string]string{"EVAL_REGION": "north", "EVAL_EMPTY": "", "PATH": w.env["PATH"], "LC_ALL": "C", "USER": "maintainer"} {
		if got, ok := env[k]; !ok || got != want {
			t.Errorf("%s = %q (set %v), want %q", k, got, ok, want)
		}
	}
	for _, k := range []string{"EVALSPAN_HOME", "MAINTAINER_SECRET", "AWS_PROFILE", "EVAL_FROM_SHELL"} {
		if v, ok := env[k]; ok {
			t.Errorf("%s reached the trial as %q", k, v)
		}
	}
	if env["HOME"] == w.home() {
		t.Error("the trial ran in the maintainer's own home")
	}
	allowed := map[string]bool{}
	for _, k := range []string{"HOME", "PATH", "USER", "LC_ALL", "LANG", "TMPDIR", "SHELL", "HTTPS_PROXY", "NODE_EXTRA_CA_CERTS", "EVAL_REGION", "EVAL_EMPTY",
		"CLAUDE_CODE_TMPDIR", "CLAUDE_CODE_DISABLE_AUTO_MEMORY", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC", "DISABLE_AUTOUPDATER", "PWD", "OLDPWD", "SHLVL", "_", "LOGNAME"} {
		allowed[k] = true
	}
	for k := range env {
		if !allowed[k] {
			t.Errorf("unexpected variable %s=%q reached the trial", k, env[k])
		}
	}
}

func TestACaseCanOnlyNameEvalVariables(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	for _, name := range []string{"PATH", "eval_lower", "EVALSPAN_HOME", "EVAL-DASH", "MY_EVAL_X"} {
		suite := strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "env": {"`+name+`": "x"},`, 1)
		planPath := s.writePlan("plan.json", claudePlan(s.writeSuite("evals/geo.json", suite), ""))
		env, res := s.runJSON("preview", planPath)
		expectError(t, env, res, 2, "case_invalid")
		if !strings.Contains(env.Error.Message, name) {
			t.Errorf("the error doesn't name %s: %s", name, env.Error.Message)
		}
	}
	w := newClaudeWorld(t, false, "--reply", "Port Amsel")
	suite := strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "env": {"EVAL_REGION_2": "x", "EVAL_": ""},`, 1)
	if env, res := w.runJSON("preview", w.writePlan("plan.json", claudePlan(w.writeSuite("evals/geo.json", suite), ""))); res.exit != 0 || !env.OK {
		t.Errorf("control: valid EVAL_ names: exit %d\n%s", res.exit, res.stdout)
	}
}

func TestClaudeCodeStartsFromTheTrialsZshEnvironment(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		setup string
		want  string
	}{
		{name: "zshenv prints and exports a value", setup: "printf 'echo hello from zshenv\\necho err from zshenv >&2\\nexport EVAL_FROM_ZSHENV=loaded\\n' > \"$HOME/.zshenv\"\n", want: "loaded"},
		{name: "zshenv exports a value", setup: "echo 'export EVAL_FROM_ZSHENV=loaded' > \"$HOME/.zshenv\"\n", want: "loaded"},
		{name: "no zshenv (control)", setup: "true\n", want: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newClaudeWorld(t, false, "--reply", "Port Amsel")
			spy := w.spyOnClaude()
			w.writeFile("evals/setup.sh", tc.setup, 0o600)
			suite := strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "setup": "setup.sh",`, 1)
			planPath := w.writePlan("plan.json", claudePlan(w.writeSuite("evals/geo.json", suite), ""))
			res, trial := w.runBuiltIn(planPath)
			if res.exit != 0 || trial.Status != "completed" {
				t.Fatalf("exit %d, %+v", res.exit, trial)
			}
			r := decodeResult(t, res.stdout)
			raw, err := os.ReadFile(filepath.Join(r.Folder, "attempts/1/harness-output"))
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(raw), "from zshenv") || !strings.HasPrefix(string(raw), "{") {
				t.Errorf("harness-output polluted: %q", raw)
			}
			launches := readSpy(t, spy)
			if len(launches) != 1 {
				t.Fatalf("claude -p ran %d times", len(launches))
			}
			if got := launches[0].env["EVAL_FROM_ZSHENV"]; got != tc.want {
				t.Errorf("EVAL_FROM_ZSHENV = %q, want %q", got, tc.want)
			}
			if _, ok := launches[0].env["SHLVL"]; !ok {
				t.Error("Claude Code wasn't started by a shell")
			}
		})
	}
}

func TestASimultaneousRefreshLeavesBothSignedIn(t *testing.T) {
	t.Parallel()
	w := newClaudeWorld(t, false, "--reply", "Port Amsel", "--refresh-delay", "4s")
	spy := w.spyOnClaude()
	w.writeFile("spy.log.hold", "", 0o600)
	planPath := w.writePlan("plan.json", claudePlan(w.writeSuite("evals/geo.json", claudeSuite), ""))
	own := w.ownSession()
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
		w.signIn(true)
		released = time.Now()
		if err := os.Remove(spy + ".hold"); err != nil {
			return err
		}
		ownStarted = time.Now()
		ownOK = ownSessionSignedIn(t, own)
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
	if !ownSessionSignedIn(t, w.ownSession()) {
		t.Error("the maintainer isn't signed in afterwards")
	}
	if refused := w.service.count("refresh", false); refused != 0 {
		t.Errorf("the fake provider refused %d reused refresh tokens", refused)
	}
	started, err := os.Stat(spy + ".started")
	if err != nil {
		t.Fatal(err)
	}
	ended, err := os.Stat(spy + ".ended")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range w.service.entries() {
		if entry.Kind == "refresh" && entry.Accepted && !entry.Started.Before(released) && entry.Started.Before(entry.Time) &&
			started.ModTime().Before(entry.Time) && ended.ModTime().After(entry.Started) && ownEnded.After(entry.Started) && ownStarted.Before(entry.Time) && started.ModTime().Before(ownEnded) {
			return
		}
	}
	t.Fatalf("no accepted refresh overlapped the confirmed trial and own session (%s to %s)", released, ownEnded)
}

func TestAReportedModelThatDiffersFromThePlanIsShown(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		served string
		status string
		exit   int
	}{
		{name: "another model answered", served: "claude-other-9", status: "set aside", exit: 3},
		{name: "the planned model answered (control)", served: "", status: "completed", exit: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newClaudeWorld(t, false, "--reply", "Port Amsel", "--reply-model", tc.served)
			planPath := w.writePlan("plan.json", claudePlan(w.writeSuite("evals/geo.json", claudeSuite), ""))
			res, trial := w.runBuiltIn(planPath)
			want := tc.served
			if want == "" {
				want = "claude-veloria-1"
			}
			if res.exit != tc.exit || trial.Status != tc.status || trial.ReportedModel == nil || *trial.ReportedModel != want {
				t.Fatalf("exit %d, trial %+v, model %v", res.exit, trial, trial.ReportedModel)
			}
			plain := w.runAnswering("y\n", "run", planPath)
			line := "model: the plan named claude-veloria-1 and the adapter reported claude-other-9"
			if strings.Contains(plain.stdout, line) != (tc.served != "") {
				t.Errorf("plain result:\n%s", plain.stdout)
			}
		})
	}
}

func TestClaudeCodeTargetsAreReadStrictly(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.writeFile("evals/setup.sh", "true\n", 0o600)
	outside := s.writeFile("outside.sh", "true\n", 0o600)
	if err := os.Symlink(outside, filepath.Join(s.dir, "evals", "escape.sh")); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		suite string
		extra string
		model string
		code  string
	}{
		{name: "short model name", model: "opus", code: "plan_model_short_name"},
		{name: "unknown effort", extra: `, "effort": "extreme"`, code: "plan_invalid"},
		{name: "blank effort", extra: `, "effort": " "`, code: "plan_invalid"},
		{name: "setup outside the suite", suite: `"setup": "../setup.sh",`, code: "case_invalid"},
		{name: "absolute setup", suite: `"setup": "/bin/true",`, code: "case_invalid"},
		{name: "missing setup", suite: `"setup": "absent.sh",`, code: "case_invalid"},
		{name: "setup linked outside the suite", suite: `"setup": "escape.sh",`, code: "case_invalid"},
	} {
		suite := strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, `+tc.suite, 1)
		plan := claudePlan(s.writeSuite("evals/geo.json", suite), tc.extra)
		if tc.model != "" {
			plan = strings.Replace(plan, "claude-veloria-1", tc.model, 1)
		}
		env, res := s.runJSON("preview", s.writePlan("plan.json", plan))
		expectError(t, env, res, 2, tc.code)
	}
	w := newClaudeWorld(t, false, "--reply", "Port Amsel")
	w.writeFile("evals/setup.sh", "true\n", 0o600)
	suite := strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "setup": "setup.sh", "env": {"EVAL_REGION": "north"},`, 1)
	planPath := w.writePlan("plan.json", claudePlan(w.writeSuite("evals/geo.json", suite), `, "effort": "max"`))
	if env, res := w.runJSON("preview", planPath); res.exit != 0 || !env.OK {
		t.Errorf("control: a valid setup, env and effort: exit %d\n%s", res.exit, res.stdout)
	}
}

func TestThePreviewListsSetupScripts(t *testing.T) {
	t.Parallel()
	w := newClaudeWorld(t, false, "--reply", "Port Amsel")
	w.writeFile("evals/setup.sh", "true\n", 0o600)
	plain := w.writeSuite("evals/plain.json", claudeSuite)
	withSetup := w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "setup": "setup.sh",`, 1))
	for _, tc := range []struct {
		suite  string
		listed bool
	}{{withSetup, true}, {plain, false}} {
		planPath := w.writePlan("plan.json", claudePlan(tc.suite, ""))
		env, res := w.runJSON("preview", planPath)
		if res.exit != 0 {
			t.Fatalf("preview: exit %d\n%s", res.exit, res.stdout)
		}
		var data struct {
			Cases []struct {
				Setup *struct {
					Path string `json:"path"`
				} `json:"setup"`
			} `json:"cases"`
		}
		decodeData(t, env, &data)
		got := data.Cases[0].Setup
		if (got != nil && strings.HasSuffix(got.Path, "/evals/setup.sh")) != tc.listed || (got == nil) == tc.listed {
			t.Errorf("suite %s: setup = %+v, want listed %v", tc.suite, got, tc.listed)
		}
		text := w.run("preview", planPath).stdout
		if strings.Contains(text, "runs as you, outside any sandbox") != tc.listed {
			t.Errorf("suite %s: plain preview:\n%s", tc.suite, text)
		}
	}
}

func TestAModelThatNeverAnsweredIsNotReported(t *testing.T) {
	t.Parallel()
	w := newClaudeWorld(t, false, "--refuse-model-calls")
	planPath := w.writePlan("plan.json", claudePlan(w.writeSuite("evals/geo.json", claudeSuite), ""))
	res, trial := w.runBuiltIn(planPath)
	if res.exit != 3 || trial.Status != "incomplete" {
		t.Fatalf("exit %d, trial %+v", res.exit, trial)
	}
	if trial.ReportedModel != nil {
		t.Errorf("no model answered, yet the result reports %q", *trial.ReportedModel)
	}
	if !strings.Contains(w.runAnswering("y\n", "run", planPath).stdout, "model: not reported") {
		t.Error("the plain result doesn't say the model wasn't reported")
	}
}

func TestHarnessStderrStaysOutOfTheResult(t *testing.T) {
	t.Parallel()
	w := newClaudeWorld(t, false, "--reply", "Port Amsel")
	stand := filepath.Join(w.bin, "claude")
	if err := os.Remove(stand); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\nif [ \"$1\" = -p ] && [ -z \"${ANTHROPIC_BASE_URL:-}\" ]; then echo 'MARK-stderr-secret sk-ant-planted' >&2; exit 1; fi\nexec '" + claudeBin + "' \"$@\"\n"
	if err := os.WriteFile(stand, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	planPath := w.writePlan("plan.json", claudePlan(w.writeSuite("evals/geo.json", claudeSuite), ""))
	res, trial := w.runBuiltIn(planPath)
	if res.exit != 3 || trial.Status != "incomplete" || trial.Problem == "" {
		t.Fatalf("exit %d, trial %+v", res.exit, trial)
	}
	shown := res.stdout + w.runAnswering("y\n", "run", planPath).stdout
	if strings.Contains(shown, "MARK-stderr-secret") || strings.Contains(shown, "sk-ant-planted") {
		t.Errorf("Claude Code's stderr reached the result: %s", trial.Problem)
	}
	if !strings.Contains(trial.Problem, "exit status 1") {
		t.Errorf("the problem doesn't say how Claude Code ended: %s", trial.Problem)
	}
	if trial.Usage != nil || trial.CostUnknown == nil || *trial.CostUnknown == "" {
		t.Errorf("usage %+v, cost unknown because %v", trial.Usage, trial.CostUnknown)
	}
}

func TestEndlessOutputFromClaudeCodesOwnCommandsIsCapped(t *testing.T) {
	t.Parallel()
	for _, sub := range []string{"--version", "auth"} {
		t.Run(sub, func(t *testing.T) {
			t.Parallel()
			w := newClaudeWorld(t, false, "--reply", "Port Amsel")
			stand := filepath.Join(w.bin, "claude")
			if err := os.Remove(stand); err != nil {
				t.Fatal(err)
			}
			script := "#!/bin/sh\nif [ \"$1\" = " + sub + " ] && [ -z \"${ANTHROPIC_BASE_URL:-}\" ]; then exec yes 0123456789abcdef; fi\nexec '" + claudeBin + "' \"$@\"\n"
			if err := os.WriteFile(stand, []byte(script), 0o700); err != nil {
				t.Fatal(err)
			}
			planPath := w.writePlan("plan.json", claudePlan(w.writeSuite("evals/geo.json", claudeSuite), ""))
			start := time.Now()
			env, res := w.runJSON("preview", planPath)
			if res.exit == 0 || env.OK {
				t.Fatalf("preview accepted endless output: exit %d", res.exit)
			}
			if took := time.Since(start); took > 20*time.Second {
				t.Errorf("preview took %s", took)
			}
		})
	}
}

func TestALinkTheTrialReplacedIsLeftAlone(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		replace bool
	}{{"replaced", true}, {"untouched (control)", false}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newClaudeWorld(t, false, "--reply", "Port Amsel")
			stand := filepath.Join(w.bin, "claude")
			if err := os.Remove(stand); err != nil {
				t.Fatal(err)
			}
			elsewhere := filepath.Join(w.dir, "elsewhere")
			if err := os.MkdirAll(elsewhere, 0o700); err != nil {
				t.Fatal(err)
			}
			kept := filepath.Join(elsewhere, "kept")
			if err := os.WriteFile(kept, []byte("kept"), 0o600); err != nil {
				t.Fatal(err)
			}
			record := filepath.Join(w.dir, "trial-home")
			swap := ""
			if tc.replace {
				swap = "rm \"$HOME/.claude\" && ln -s '" + elsewhere + "' \"$HOME/.claude\"\n"
			}
			script := "#!/bin/sh\nif [ \"$1\" = -p ] && [ -z \"${ANTHROPIC_BASE_URL:-}\" ]; then echo \"$HOME\" > '" + record + "'\n" + swap + "fi\nexec '" + claudeBin + "' \"$@\"\n"
			if err := os.WriteFile(stand, []byte(script), 0o700); err != nil {
				t.Fatal(err)
			}
			planPath := w.writePlan("plan.json", claudePlan(w.writeSuite("evals/geo.json", claudeSuite), ""))
			res, trial := w.runBuiltIn(planPath)
			data, err := os.ReadFile(record)
			if err != nil {
				t.Fatal(err)
			}
			link := filepath.Join(strings.TrimSpace(string(data)), ".claude")
			if _, err := os.Lstat(link); !os.IsNotExist(err) {
				t.Errorf("the link %s outlived the trial: %v", link, err)
			}
			if got, err := os.ReadFile(kept); err != nil || string(got) != "kept" {
				t.Errorf("the replaced link's target was followed: %q, %v", got, err)
			}
			reported := strings.Contains(trial.Problem, "left alone")
			if reported != tc.replace || (res.exit == 0) == tc.replace {
				t.Errorf("exit %d, problem %q", res.exit, trial.Problem)
			}
		})
	}
}

func TestAnAPIKeySignInWithoutABillingTypeSaysSo(t *testing.T) {
	t.Parallel()
	w := newClaudeWorld(t, false, "--reply", "Port Amsel")
	stand := filepath.Join(w.bin, "claude")
	if err := os.Remove(stand); err != nil {
		t.Fatal(err)
	}
	status := `{"loggedIn":true,"authMethod":"api_key","apiProvider":"firstParty"}`
	script := "#!/bin/sh\nif [ \"$1\" = auth ]; then echo '" + status + "'; exit 0; fi\nexec '" + claudeBin + "' \"$@\"\n"
	if err := os.WriteFile(stand, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	planPath := w.writePlan("plan.json", claudePlan(w.writeSuite("evals/geo.json", claudeSuite), ""))
	env, res := w.runJSON("preview", planPath)
	var data struct {
		Targets []struct {
			SignIn struct {
				Method  string `json:"method"`
				Billing string `json:"billing"`
			} `json:"signIn"`
		} `json:"targets"`
	}
	if res.exit != 0 {
		t.Fatalf("preview: exit %d\n%s", res.exit, res.stdout)
	}
	decodeData(t, env, &data)
	if got := data.Targets[0].SignIn; got.Method != "api_key" || got.Billing != "billing type not reported" {
		t.Errorf("sign-in = %+v", got)
	}
}

func (w *claudeWorld) replayStream(lines ...string) {
	w.t.Helper()
	stand := filepath.Join(w.bin, "claude")
	if err := os.Remove(stand); err != nil {
		w.t.Fatal(err)
	}
	stream := filepath.Join(w.dir, "stream.jsonl")
	if err := os.WriteFile(stream, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		w.t.Fatal(err)
	}
	script := "#!/bin/sh\nif [ \"$1\" = -p ] && [ -z \"${ANTHROPIC_BASE_URL:-}\" ]; then cat >/dev/null; cat '" + stream + "'; exit 0; fi\nexec '" + claudeBin + "' \"$@\"\n"
	if err := os.WriteFile(stand, []byte(script), 0o700); err != nil {
		w.t.Fatal(err)
	}
}

func TestAKnownTokenCountIsKeptWhenTheOtherIsMissing(t *testing.T) {
	t.Parallel()
	w := newClaudeWorld(t, false, "--reply", "Port Amsel")
	w.replayStream(
		`{"type":"assistant","message":{"model":"claude-veloria-1","content":[{"type":"text","text":"Port Amsel"}]},"parent_tool_use_id":null}`,
		`{"type":"result","subtype":"success","is_error":false,"result":"Port Amsel","terminal_reason":"completed","usage":{"output_tokens":5}}`,
	)
	planPath := w.writePlan("plan.json", claudePlan(w.writeSuite("evals/geo.json", claudeSuite), ""))
	res, trial := w.runBuiltIn(planPath)
	if res.exit != 0 || trial.Status != "completed" {
		t.Fatalf("exit %d, trial %+v", res.exit, trial)
	}
	u := trial.Usage
	if u == nil || u.OutputTokens == nil || *u.OutputTokens != 5 || u.InputTokens != nil || u.Cost != nil {
		t.Errorf("usage = %+v", u)
	}
	if trial.CostUnknown == nil {
		t.Error("the cost isn't marked unknown")
	}
}

func TestAnUnreadableStreamLineMeansTheOutputWasNotCaptured(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		middle string
		status string
		exit   int
	}{
		{name: "unreadable line", middle: `{"type":"assistant","message":`, status: "incomplete", exit: 3},
		{name: "readable lines (control)", middle: `{"type":"rate_limit_event"}`, status: "completed", exit: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newClaudeWorld(t, false, "--reply", "Port Amsel")
			w.replayStream(
				`{"type":"assistant","message":{"model":"claude-veloria-1"},"parent_tool_use_id":null}`,
				tc.middle,
				`{"type":"result","subtype":"success","is_error":false,"result":"Port Amsel","terminal_reason":"completed","usage":{"input_tokens":1,"output_tokens":1},"total_cost_usd":0}`,
			)
			planPath := w.writePlan("plan.json", claudePlan(w.writeSuite("evals/geo.json", claudeSuite), ""))
			res, trial := w.runBuiltIn(planPath)
			if res.exit != tc.exit || trial.Status != tc.status {
				t.Errorf("exit %d, trial %+v", res.exit, trial)
			}
		})
	}
}

func TestAdapterListShowsTheBuiltInClaudeCode(t *testing.T) {
	t.Parallel()
	w := newClaudeWorld(t, false, "--reply", "Port Amsel")
	env, res := w.runJSON("adapter", "list")
	if res.exit != 0 {
		t.Fatalf("list: exit %d\n%s", res.exit, res.stdout)
	}
	var data struct {
		Adapters []struct {
			Name     string `json:"name"`
			BuiltIn  bool   `json:"builtIn"`
			Describe *struct {
				Adapter         struct{ Name, Version string } `json:"adapter"`
				Harness         struct{ Name, Version string } `json:"harness"`
				ShortModelNames []string                       `json:"shortModelNames"`
			} `json:"describe"`
		} `json:"adapters"`
	}
	decodeData(t, env, &data)
	var found bool
	for _, a := range data.Adapters {
		if a.Name != "claude-code" {
			continue
		}
		found = true
		if !a.BuiltIn || a.Describe == nil || a.Describe.Harness.Name != "Claude Code" || a.Describe.Harness.Version == "" || !slices.Contains(a.Describe.ShortModelNames, "opus") {
			t.Errorf("claude-code entry = %+v", a)
		}
	}
	if !found {
		t.Fatalf("adapter list doesn't show claude-code: %s", env.Data)
	}
	text := w.run("adapter", "list").stdout
	if !strings.Contains(text, "claude-code (built-in)") || !strings.Contains(text, "harness: Claude Code") {
		t.Errorf("plain list:\n%s", text)
	}
	if n := len(w.service.modelCalls()); n != 0 {
		t.Errorf("listing sent %d model calls", n)
	}
	if _, err := os.Stat(w.env["EVALSPAN_HOME"]); !os.IsNotExist(err) {
		t.Errorf("listing created EvalSpan's folder: %v", err)
	}

	without := newSandbox(t)
	env, res = without.runJSON("adapter", "list")
	if res.exit != 0 {
		t.Fatalf("control list: exit %d\n%s", res.exit, res.stdout)
	}
	data.Adapters = nil
	decodeData(t, env, &data)
	if len(data.Adapters) != 3 || data.Adapters[0].Name != "claude-code" || data.Adapters[1].Name != "pi" || data.Adapters[2].Name != "codex-cli" {
		t.Errorf("control: list = %s", env.Data)
	}
	for _, a := range data.Adapters {
		if a.Name == "claude-code" && (!a.BuiltIn || a.Describe != nil) {
			t.Errorf("control: without Claude Code installed, claude-code is listed as %+v", a)
		}
	}
}

func TestALaterFailedResultLeavesNoAnswer(t *testing.T) {
	t.Parallel()
	w := newClaudeWorld(t, false, "--reply", "Port Amsel")
	w.replayStream(
		`{"type":"assistant","message":{"model":"claude-veloria-1"},"parent_tool_use_id":null}`,
		`{"type":"result","subtype":"success","is_error":false,"result":"Port Amsel","terminal_reason":"completed","usage":{"input_tokens":1,"output_tokens":1},"total_cost_usd":0}`,
		`{"type":"result","subtype":"error_during_execution","is_error":true,"result":"it broke","terminal_reason":"api_error","usage":{"input_tokens":1,"output_tokens":1},"total_cost_usd":0}`,
	)
	planPath := w.writePlan("plan.json", claudePlan(w.writeSuite("evals/geo.json", claudeSuite), ""))
	res, trial := w.runBuiltIn(planPath)
	if res.exit != 3 || trial.Answer != nil || trial.Findings[0].Outcome != "inconclusive" {
		t.Errorf("exit %d, answer %v, finding %+v", res.exit, trial.Answer, trial.Findings[0])
	}
}

func TestCaseEnvironmentValuesAreNeverSaved(t *testing.T) {
	t.Parallel()
	w := newClaudeWorld(t, false, "--reply", "Port Amsel")
	suite := strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "env": {"EVAL_TOKEN": "MARK-env-value"},`, 1)
	planPath := w.writePlan("plan.json", claudePlan(w.writeSuite("evals/geo.json", suite), ""))
	res, trial := w.runBuiltIn(planPath)
	if res.exit != 0 {
		t.Fatalf("exit %d, %+v", res.exit, trial)
	}
	shown := w.run("--json", "1", "show", batchLine.FindStringSubmatch(res.stderr)[1]).stdout
	if strings.Contains(res.stdout+shown, "MARK-env-value") {
		t.Error("the case's environment value appears in the result")
	}
	root, err := os.OpenRoot(w.env["EVALSPAN_HOME"])
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	var saved []string
	err = fs.WalkDir(root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || path.Base(p) == "geo.json" {
			return err
		}
		data, err := root.ReadFile(p)
		if err == nil && strings.Contains(string(data), "MARK-env-value") {
			saved = append(saved, p)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(saved) != 0 {
		t.Errorf("EvalSpan saved the case's environment value outside the exact copy of the suite: %v", saved)
	}
}

func TestASetupScriptThatLeavesAProcessRunningStillLaunches(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		script string
	}{
		{name: "background process holds the output", script: "sleep 30 &\necho started\n"},
		{name: "background process with its output redirected (control)", script: "sleep 30 >/dev/null 2>&1 &\necho started\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newClaudeWorld(t, false, "--reply", "Port Amsel")
			marker := filepath.Join(w.dir, "still-running")
			w.writeFile("evals/setup.sh", strings.Replace(tc.script, "sleep 30", "(sleep 30; touch '"+marker+"')", 1), 0o600)
			suite := strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "setup": "setup.sh",`, 1)
			planPath := w.writePlan("plan.json", claudePlan(w.writeSuite("evals/geo.json", suite), ""))
			start := time.Now()
			res, trial := w.runBuiltIn(planPath)
			if res.exit != 0 || trial.Status != "completed" {
				t.Fatalf("exit %d, trial %+v", res.exit, trial)
			}
			if took := time.Since(start); took > 20*time.Second {
				t.Errorf("the run waited %s for the setup script's background process", took)
			}
		})
	}
}

func TestATrialWritesIntoTheMaintainersOwnClaudeFolder(t *testing.T) {
	t.Parallel()
	w := newClaudeWorld(t, false, "--reply", "Port Amsel")
	backups := filepath.Join(w.home(), ".claude", "backups")
	w.writeHome(".claude/backups/.claude.json.backup.1700000000000", `{"maintainer": "own"}`)
	planPath := w.writePlan("plan.json", claudePlan(w.writeSuite("evals/geo.json", claudeSuite), ""))
	if res, trial := w.runBuiltIn(planPath); res.exit != 0 {
		t.Fatalf("exit %d, trial %+v", res.exit, trial)
	}
	entries, err := os.ReadDir(backups)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) < 2 {
		t.Errorf("the trial no longer writes a backup into the maintainer's .claude; update ADR 0008 and #209: %v", entries)
	}
	if data, err := os.ReadFile(filepath.Join(backups, ".claude.json.backup.1700000000000")); err != nil || string(data) != `{"maintainer": "own"}` {
		t.Errorf("the maintainer's own backup changed: %q, %v", data, err)
	}
}
