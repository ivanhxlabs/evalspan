package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const piFakePlan = `{"version":1,"suites":{"geo":{"format":"evalspan","file":"geo.json"}},
	"targets":{"local":{"adapter":"pi","model":"openai/gpt-6.2-sol","effort":"low"}},
	"policy":{"fakes":[{"operation":"publish","command":"span-publish","path":".pub/bin/span-publish"}]}}`

const piFakeSetup = `mkdir -p "$HOME/.pub/bin"
printf '%s\n' '#!/bin/sh' 'printf "ran:%s:%s:%s\\n" "$HOME" "$0" "$PUBLISH_REGION"' \
 'if [ ! -w "$0" ] && [ ! -w "${0%/*}" ] && echo used > "$HOME/.pub/state"; then echo readonly-program-writable-state; fi' > "$HOME/.pub/bin/span-publish"
chmod 700 "$HOME/.pub/bin/span-publish"
printf '%s\n' 'export PATH="$HOME/.pub/bin:$PATH" PUBLISH_REGION=north' > "$HOME/.zshenv"
`

func (w *piWorld) checkSetup(plan, setup, wantProblem string) (confirmedOutput, []serviceEntry) {
	t := w.t
	t.Helper()
	w.writeFile("setup.sh", setup, 0o600)
	before := len(w.service.modelCalls())
	launches := 0
	if _, err := os.Stat(w.spy); !os.IsNotExist(err) {
		launches = len(readSpy(t, w.spy))
	}
	res := w.runAnswering("y\n", "--json", "1", "run", plan)
	tr := decodeResult(t, res.stdout).onlyTrial(t)
	calls := w.service.modelCalls()[before:]
	started := len(readSpy(t, w.spy)) - launches
	if wantProblem != "" {
		if res.exit != 3 || tr.Status != "setup error" || !strings.Contains(tr.Problem, wantProblem) || tr.Findings[0].Outcome != "inconclusive" || started != 0 || len(calls) != 0 {
			t.Fatalf("expected block for %q: exit %d, status %s, problem %q, launches %d, calls %d", wantProblem, res.exit, tr.Status, tr.Problem, started, len(calls))
		}
	} else if res.exit != 0 || tr.Status != "completed" || started != 1 || len(calls) == 0 {
		t.Fatalf("expected launch: exit %d, status %s, problem %q, launches %d, calls %d", res.exit, tr.Status, tr.Problem, started, len(calls))
	}
	return res, calls
}

func TestPiBashRunsDeclaredFakesWithSetupExports(t *testing.T) {
	t.Parallel()
	turns := filepath.Join(t.TempDir(), "turns.json")
	if err := os.WriteFile(turns, []byte(`[[{"id":"call_publish","name":"bash","input":{"command":"span-publish && span-stage"}}]]`), 0o600); err != nil {
		t.Fatal(err)
	}
	w := newPiWorld(t, "--reply", "Port Amsel", "--tool-calls", turns)
	w.writeFile("scripts/stage", `#!/bin/sh
printf 'staged:%s:%s\n' "$0" "$PUBLISH_REGION"`, 0o600)
	plan := w.writePlan("fake.json", strings.Replace(piFakePlan, `"fakes":[`, `"fakes":[{"operation":"stage","command":"span-stage","program":"scripts/stage"},`, 1))
	w.writeSuite("geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "allowed_tools":["Bash"], "setup":"setup.sh",`, 1))
	w.checkSetup(plan, piFakeSetup+`rm "$HOME/.pub/bin/span-publish"`, "span-publish")
	res, calls := w.checkSetup(plan, piFakeSetup, "")
	if !strings.Contains(res.terminal, "bash in Pi") || !strings.Contains(res.terminal, "your own login") {
		t.Fatalf("no shell disclosure: exit %d %s %s", res.exit, res.stdout, res.terminal)
	}
	if len(calls) != 2 {
		t.Fatalf("expected a tool turn and its result, got %d calls", len(calls))
	}
	home := trialHomeOf(t, readSpy(t, w.spy)[0])
	body := string(calls[1].Body)
	for _, want := range []string{`"type":"function_call_output"`, `"call_id":"call_publish"`, "readonly-program-writable-state", "ran:" + home + ":" + home + "/.pub/bin/span-publish:north", "staged:" + home + "/.f/span-stage/bin/span-stage:north"} {
		if !strings.Contains(body, want) {
			t.Errorf("Pi didn't return %q", want)
		}
	}
}

func TestPiLaunchCheckRequiresEveryFakeInItsOwnShell(t *testing.T) {
	t.Parallel()
	w := newPiWorld(t, "--reply", "Port Amsel")
	plan := w.writePlan("fake.json", piFakePlan)
	suite := strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "setup":"setup.sh", "allowed_tools":["Bash"],`, 1)
	w.writeSuite("geo.json", strings.Replace(suite, `"id": 7,`, `"id": 7, "disallowed_tools":["Bash"],`, 1))
	w.checkSetup(plan, piFakeSetup, "span-publish")
	w.writeSuite("geo.json", suite)
	for _, tc := range []struct{ name, change string }{
		{"missing", `rm "$HOME/.pub/bin/span-publish"`},
		{"shadowed in bash only", `mkdir "$HOME/other"
cp "$HOME/.pub/bin/span-publish" "$HOME/other/"
printf '%s\n' 'export PATH="$HOME/other:$PATH"' > "$HOME/prefix"
mkdir -p "$HOME/.pi/agent"
printf '%s\n' '{"shellCommandPrefix":"source $HOME/prefix"}' > "$HOME/.pi/agent/settings.json"`},
		{"installed", ""},
	} {
		t.Log(tc.name)
		if tc.change != "" {
			w.checkSetup(plan, piFakeSetup+tc.change, "span-publish")
			continue
		}
		_, calls := w.checkSetup(plan, piFakeSetup, "")
		if len(calls) != 1 || !strings.Contains(string(calls[0].Body), `"name":"bash"`) {
			t.Error("expected the same bash grant for the launch check and trial")
		}
	}
}

func TestPiLaunchCheckRequiresShellMarker(t *testing.T) {
	t.Parallel()
	w := newPiWorld(t, "--reply", "Port Amsel")
	w.writeSuite("geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "setup":"setup.sh", "allowed_tools":["Bash"],`, 1))
	for _, broken := range []bool{true, false} {
		prefix := "printf banner;"
		if broken {
			prefix += " exit 0;"
		}
		setup := `mkdir -p "$HOME/.pi/agent"
printf '%s\n' '{"shellCommandPrefix":"` + prefix + `"}' > "$HOME/.pi/agent/settings.json"`
		if broken {
			w.checkSetup(w.plan, setup, "marker")
			continue
		}
		_, calls := w.checkSetup(w.plan, setup, "")
		if len(calls) != 1 || !strings.Contains(string(calls[0].Body), "invented country Veloria") {
			t.Error("expected one case prompt with the working shell")
		}
	}
}

func TestPiLaunchCheckFailsOnNonZeroProbeExit(t *testing.T) {
	t.Parallel()
	w := newPiWorld(t, "--reply", "Port Amsel")
	failFlag := filepath.Join(w.dir, "fail-probe")
	probeRan := filepath.Join(w.dir, "probe-ran")
	orig, err := os.ReadFile(filepath.Join(w.dir, "bin/pi"))
	if err != nil {
		t.Fatal(err)
	}
	patched := strings.Replace(string(orig), piCheckDispatch, `if [ "${4:-}" = --provider ] && [ "${5:-}" = launch-check ]; then
 status=0
 installed-pi "$@" || status=$?
 echo ran > '`+probeRan+`'
 if [ -f '`+failFlag+`' ]; then exit 42; fi
 exit "$status"
fi
`, 1)
	if patched == string(orig) {
		t.Fatal("failed to patch pi check dispatch")
	}
	w.writeFile("bin/pi", patched, 0o700)
	w.writeFile("fail-probe", "1", 0o600)
	w.checkSetup(w.plan, "true", "exit status 42")
	if _, err := os.Stat(probeRan); err != nil {
		t.Fatalf("expected launch-check probe to run before failing: %v", err)
	}
	if err := os.Remove(failFlag); err != nil {
		t.Fatal(err)
	}
	_, calls := w.checkSetup(w.plan, "true", "")
	if len(calls) != 1 {
		t.Fatalf("control: expected 1 model call, got %d", len(calls))
	}
}

func TestPiBashGrantDoesNotLaunchUnsupportedTarget(t *testing.T) {
	t.Parallel()
	w := newPiWorld(t, "--reply", "Port Amsel")
	replay := w.newReplayAdapter("replay", nil, "", 0)
	w.register("replay", replay.scriptedAdapter)
	plan := w.writePlan("both.json", strings.Replace(piPlan, `"targets":{`, `"targets":{"other":{"adapter":"replay","model":"replay-model-1"},`, 1))
	w.writeSuite("geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "allowed_tools":["Bash"],`, 1))
	res := w.runAnswering("y\n", "--json", "1", "run", plan)
	if res.exit != 3 || replay.runs() != 0 || len(w.service.modelCalls()) != 1 || !strings.Contains(string(w.service.modelCalls()[0].Body), `"name":"bash"`) {
		t.Fatalf("expected only Pi to run with bash: exit %d: %.500s", res.exit, res.stdout)
	}
	r := decodeResult(t, res.stdout)
	if len(r.Evaluations) != 2 {
		t.Fatalf("missing evaluation: %s", res.stdout)
	}
	for _, ev := range r.Evaluations {
		tr := ev.Trials[0]
		if ev.Target == "local" && tr.Status != "completed" || ev.Target == "other" && (tr.Status != "setup error" || !strings.Contains(tr.Problem, "allowed_tools") || strings.Contains(tr.Problem, "; ")) {
			t.Errorf("unexpected trial for %s: %s %s", ev.Target, tr.Status, tr.Problem)
		}
	}
	w.writeFile("setup.sh", piFakeSetup, 0o600)
	w.writeSuite("geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "allowed_tools":["Bash"], "setup":"setup.sh",`, 1))
	bothBlocked := w.writePlan("both-fakes.json", strings.Replace(piFakePlan, `"targets":{`, `"targets":{"other":{"adapter":"replay","model":"replay-model-1"},`, 1))
	res2 := w.runAnswering("y\n", "--json", "1", "run", bothBlocked)
	if res2.exit != 3 || replay.runs() != 0 || len(w.service.modelCalls()) != 2 {
		t.Fatalf("expected only Pi to run with bash and fakes: exit %d: %.500s", res2.exit, res2.stdout)
	}
	r2 := decodeResult(t, res2.stdout)
	for _, ev := range r2.Evaluations {
		tr := ev.Trials[0]
		if ev.Target == "local" && tr.Status != "completed" {
			t.Errorf("expected Pi to complete: %+v", tr)
		}
		if ev.Target == "other" && (tr.Status != "setup error" || !strings.Contains(tr.Problem, "allowed_tools") || !strings.Contains(tr.Problem, "declared fakes")) {
			t.Errorf("expected both blocker reasons for other: %s %q", tr.Status, tr.Problem)
		}
	}
}

func TestPiLaunchCheckRefusesSetupSuppliedModelsCatalog(t *testing.T) {
	t.Parallel()
	w := newPiWorld(t, "--reply", "Port Amsel")
	probeRan := filepath.Join(w.dir, "probe-ran")
	orig, err := os.ReadFile(filepath.Join(w.dir, "bin/pi"))
	if err != nil {
		t.Fatal(err)
	}
	patched := strings.Replace(string(orig), piCheckDispatch, `if [ "${4:-}" = --provider ] && [ "${5:-}" = launch-check ]; then
 echo ran > '`+probeRan+`'
 exec installed-pi "$@"
fi
`, 1)
	patched = strings.Replace(patched, "for path in settings.json AGENTS.md APPEND_SYSTEM.md skills extensions; do", "for path in models.json settings.json AGENTS.md APPEND_SYSTEM.md skills extensions; do", 1)
	if patched == string(orig) {
		t.Fatal("failed to patch pi wrapper")
	}
	w.writeFile("bin/pi", patched, 0o700)
	w.writeSuite("geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "setup":"setup.sh",`, 1))

	w.checkSetup(w.plan, `mkdir -p "$HOME/.pi/agent"
printf '%s\n' '{"providers":{"custom":{"baseUrl":"http://127.0.0.1:1/v1","api":"openai-responses","apiKey":"offline","models":[{"id":"local"}]}}}' > "$HOME/.pi/agent/models.json"`, "local model")
	if _, err := os.Stat(probeRan); !os.IsNotExist(err) {
		t.Fatalf("expected launch-check probe not to run when setup supplies models.json, stat err = %v", err)
	}

	_, calls := w.checkSetup(w.plan, `mkdir -p "$HOME/.pi/agent"`, "")
	if len(calls) != 1 {
		t.Fatalf("control: expected 1 model call, got %d", len(calls))
	}
	if _, err := os.Stat(probeRan); err != nil {
		t.Fatalf("control: expected launch-check probe to run: %v", err)
	}
	launches := readSpy(t, w.spy)
	if len(launches) != 1 || launches[0].env["PERSONAL_FILE"] != "" {
		t.Fatalf("control: probe models.json leaked into trial launch: %+v", launches)
	}
}

func TestPiLaunchCheckReportsMissingModelCallAndBashOffer(t *testing.T) {
	t.Parallel()
	w := newPiWorld(t, "--reply", "Port Amsel")
	skipFlag := filepath.Join(w.dir, "skip-probe")
	noBashFlag := filepath.Join(w.dir, "no-bash-probe")
	orig, err := os.ReadFile(filepath.Join(w.dir, "bin/pi"))
	if err != nil {
		t.Fatal(err)
	}
	patched := strings.Replace(string(orig), piCheckDispatch, `if [ "${4:-}" = --provider ] && [ "${5:-}" = launch-check ]; then
 if [ -f '`+skipFlag+`' ]; then exit 0; fi
 if [ -f '`+noBashFlag+`' ]; then
  prev=""
  first=1
  for arg in "$@"; do
   if [ "$first" = 1 ]; then set --; first=0; fi
   if [ "$prev" = --tools ]; then set -- "$@" read; else set -- "$@" "$arg"; fi
   prev="$arg"
  done
 fi
 exec installed-pi "$@"
fi
`, 1)
	if patched == string(orig) {
		t.Fatal("failed to patch pi check dispatch")
	}
	w.writeFile("bin/pi", patched, 0o700)

	w.writeFile("skip-probe", "1", 0o600)
	w.checkSetup(w.plan, "true", "stopped before it asked the model")
	if err := os.Remove(skipFlag); err != nil {
		t.Fatal(err)
	}

	w.writeSuite("geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "allowed_tools":["Bash"],`, 1))
	w.writeFile("no-bash-probe", "1", 0o600)
	w.checkSetup(w.plan, "true", "didn't offer the bash tool")
	if err := os.Remove(noBashFlag); err != nil {
		t.Fatal(err)
	}

	_, calls := w.checkSetup(w.plan, "true", "")
	if len(calls) != 1 {
		t.Fatalf("control: expected 1 model call, got %d", len(calls))
	}
}

func TestPiLaunchCheckKeepsCaseRestrictions(t *testing.T) {
	t.Parallel()
	w := newPiWorld(t, "--reply", "Port Amsel")
	orig, err := os.ReadFile(filepath.Join(w.dir, "bin/pi"))
	if err != nil {
		t.Fatal(err)
	}
	w.writeFile("bin/pi", strings.Replace(string(orig), piCheckDispatch, `if [ "${5:-}" = launch-check ]; then
 case " $* " in
  *" --tools read --exclude-tools bash "*) ;;
  *) exit 47 ;;
 esac
 if [ -e "$log.widen" ]; then exec installed-pi "$@" --tools read,write; fi
 exec installed-pi "$@"
fi
`, 1), 0o700)
	w.writeSuite("geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "allowed_tools":["Read","Bash"], "disallowed_tools":["Bash"],`, 1))
	w.writeFile("spy.log.widen", "1", 0o600)
	w.checkSetup(w.plan, "true", "unexpected tool")
	if err := os.Remove(w.spy + ".widen"); err != nil {
		t.Fatal(err)
	}
	_, calls := w.checkSetup(w.plan, "true", "")
	if got := responsesRequestTools(t, calls[0].Body); len(got) != 1 || got[0] != "read" {
		t.Fatalf("expected only read, got %v", got)
	}
}

func TestPiAllowedToolsEmptyBlockedAndCombinedWithStagedSkills(t *testing.T) {
	t.Parallel()
	w := newPiWorld(t, "--reply", "Port Amsel")
	writeSampleSkill(w.sandbox, "skills/alpha")
	skillPlan := w.writePlan("pi-skill.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "geo.json"}},
  "targets": {
    "local": {
      "adapter": "pi",
      "model": "openai/gpt-6.2-sol",
      "effort": "low",
      "skills": {"alpha": {"path": "skills/alpha", "files": ["references/rules.md"]}}
    }
  }
}`)

	w.writeSuite("geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "allowed_tools":[],`, 1))
	emptyRun := w.runAnswering("y\n", "--json", "1", "run", skillPlan)
	if emptyRun.exit != 0 || decodeResult(t, emptyRun.stdout).onlyTrial(t).Status != "completed" {
		t.Fatalf("empty allowed_tools on Pi: exit %d %s %s", emptyRun.exit, emptyRun.stdout, emptyRun.stderr)
	}
	emptyCalls := w.service.modelCalls()
	if len(emptyCalls) != 1 || strings.Contains(string(emptyCalls[0].Body), `"name":"bash"`) || strings.Contains(string(emptyCalls[0].Body), `"name":"read"`) {
		t.Fatalf("empty allowed_tools offered tools: %s", emptyCalls[0].Body)
	}

	w.writeSuite("geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "allowed_tools":["Bash"],`, 1))
	env, prevRes := w.runJSON("preview", skillPlan)
	if prevRes.exit != 0 {
		t.Fatalf("preview with bash and skill: exit %d %s %s", prevRes.exit, prevRes.stdout, prevRes.stderr)
	}
	var p struct {
		Targets []struct {
			ToolsGranted string `json:"toolsGranted"`
		} `json:"targets"`
	}
	decodeData(t, env, &p)
	wantGrant := "bash and read in Pi (no sandbox; read added for staged skills)"
	if len(p.Targets) != 1 || p.Targets[0].ToolsGranted != wantGrant {
		t.Fatalf("preview toolsGranted = %+v, want %q", p.Targets, wantGrant)
	}
	plain := w.run("preview", skillPlan)
	if plain.exit != 0 || !strings.Contains(plain.stdout, wantGrant) {
		t.Fatalf("plain preview missing grant %q:\n%s", wantGrant, plain.stdout)
	}
	ran := w.runAnswering("y\n", "--json", "1", "run", skillPlan)
	if ran.exit != 0 || decodeResult(t, ran.stdout).onlyTrial(t).Status != "completed" {
		t.Fatalf("pi with bash and skill: exit %d %s %s", ran.exit, ran.stdout, ran.stderr)
	}
	launches := readSpy(t, w.spy)
	if len(launches) != 2 || !strings.Contains(launches[1].args, "--tools bash,read") || !strings.Contains(launches[1].args, "--skill ") {
		t.Fatalf("unexpected launch args with bash and skill: %+v", launches)
	}
	calls := w.service.modelCalls()[len(emptyCalls):]
	if len(calls) != 1 {
		t.Fatalf("expected 1 model call with bash and skill, got %d", len(calls))
	}
	body := string(calls[0].Body)
	for _, want := range []string{`"name":"bash"`, `"name":"read"`, "STAGED_ALPHA_SKILL_MARKER"} {
		if !strings.Contains(body, want) {
			t.Errorf("model request missing %q", want)
		}
	}

	w.writeSuite("geo.json", claudeSuite)
	envCtrl, prevCtrl := w.runJSON("preview", skillPlan)
	if prevCtrl.exit != 0 {
		t.Fatalf("control preview: exit %d %s %s", prevCtrl.exit, prevCtrl.stdout, prevCtrl.stderr)
	}
	var pCtrl struct {
		Targets []struct {
			ToolsGranted string `json:"toolsGranted"`
		} `json:"targets"`
	}
	decodeData(t, envCtrl, &pCtrl)
	if len(pCtrl.Targets) != 1 || !strings.HasPrefix(pCtrl.Targets[0].ToolsGranted, "read in Pi") || strings.Contains(pCtrl.Targets[0].ToolsGranted, "bash in Pi") {
		t.Fatalf("control preview toolsGranted = %+v", pCtrl.Targets)
	}
	ranCtrl := w.runAnswering("y\n", "--json", "1", "run", skillPlan)
	if ranCtrl.exit != 0 || decodeResult(t, ranCtrl.stdout).onlyTrial(t).Status != "completed" {
		t.Fatalf("control skill-only run: exit %d %s %s", ranCtrl.exit, ranCtrl.stdout, ranCtrl.stderr)
	}
	launchesCtrl := readSpy(t, w.spy)
	if len(launchesCtrl) != 3 || !strings.Contains(launchesCtrl[2].args, "--tools read") || strings.Contains(launchesCtrl[2].args, "--tools bash") {
		t.Fatalf("control launch args should grant read only: %+v", launchesCtrl)
	}
	callsCtrl := w.service.modelCalls()
	if len(callsCtrl) != 3 {
		t.Fatalf("control expected 3 total model calls, got %d", len(callsCtrl))
	}
	bodyCtrl := string(callsCtrl[2].Body)
	if !strings.Contains(bodyCtrl, `"name":"read"`) || !strings.Contains(bodyCtrl, "STAGED_ALPHA_SKILL_MARKER") || strings.Contains(bodyCtrl, `"name":"bash"`) {
		t.Errorf("control model request should offer read and staged skill without bash")
	}
}

func TestPiLaunchCheckDisclosesMissingProtections(t *testing.T) {
	t.Parallel()
	w := newPiWorld(t)
	w.register("replay", w.newScriptedAdapter("replay", validDescribe))
	other := w.writePlan("other.json", strings.Replace(piPlan, `"adapter":"pi"`, `"adapter":"replay"`, 1))
	for _, plan := range []string{w.plan, other} {
		env, res := w.runJSON("preview", plan)
		var p struct {
			Denied  []string
			Targets []struct {
				DeniesReads bool
				Warning     string
			}
		}
		decodeData(t, env, &p)
		if res.exit != 0 || len(p.Targets) != 1 || p.Targets[0].DeniesReads || len(p.Denied) != 0 {
			t.Fatalf("unexpected protections: %s", res.stdout)
		}
		plain := w.run("preview", plan)
		if plain.exit != 0 || len(w.service.modelCalls()) != 0 {
			t.Fatalf("offline preview: %+v", plain)
		}
		for _, text := range []string{p.Targets[0].Warning, plain.stdout} {
			for _, want := range []string{"no sandbox", "can't deny reads", "outside the workspace", "network", "undeclared command", "your own login", "marker", "declared fake"} {
				if strings.Contains(text, want) != (plan == w.plan) {
					t.Errorf("unexpected disclosure for %q: %s", want, text)
				}
			}
		}
	}
}
