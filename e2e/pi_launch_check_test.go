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
	w.writeSuite("geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "setup":"setup.sh",`, 1))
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
		if len(calls) != 1 || strings.Contains(string(calls[0].Body), `"name":"bash"`) {
			t.Error("declaring a fake must not grant bash")
		}
	}
}

func TestPiLaunchCheckRequiresShellMarker(t *testing.T) {
	t.Parallel()
	w := newPiWorld(t, "--reply", "Port Amsel")
	w.writeSuite("geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "setup":"setup.sh",`, 1))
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
