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
	for _, missing := range []bool{false, true} {
		setup := piFakeSetup
		if missing {
			setup += `rm "$HOME/.pub/bin/span-publish"`
		}
		w.writeFile("setup.sh", setup, 0o600)
		before := len(w.service.modelCalls())
		res := w.runAnswering("y\n", "--json", "1", "run", plan)
		if !strings.Contains(res.terminal, "bash in Pi") || !strings.Contains(res.terminal, "your own login") {
			t.Fatalf("no shell disclosure: exit %d %s %s", res.exit, res.stdout, res.terminal)
		}
		tr := decodeResult(t, res.stdout).onlyTrial(t)
		calls := w.service.modelCalls()[before:]
		if missing {
			if res.exit != 3 || tr.Status != "setup error" || !strings.Contains(tr.Problem, "span-publish") || len(calls) != 0 {
				t.Fatalf("missing fake: exit %d, status %s, problem %q, calls %d", res.exit, tr.Status, tr.Problem, len(calls))
			}
			continue
		}
		if res.exit != 0 || tr.Status != "completed" || len(calls) != 2 {
			t.Fatalf("installed fakes: exit %d, status %s, problem %q, calls %d", res.exit, tr.Status, tr.Problem, len(calls))
		}
		home := trialHomeOf(t, readSpy(t, w.spy)[0])
		body := string(calls[1].Body)
		for _, want := range []string{`"type":"function_call_output"`, `"call_id":"call_publish"`, "readonly-program-writable-state", "ran:" + home + ":" + home + "/.pub/bin/span-publish:north", "staged:" + home + "/.f/span-stage/bin/span-stage:north"} {
			if !strings.Contains(body, want) {
				t.Errorf("Pi didn't return %q", want)
			}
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
		w.writeFile("setup.sh", piFakeSetup+tc.change, 0o600)
		before := len(w.service.modelCalls())
		res := w.runAnswering("y\n", "--json", "1", "run", plan)
		tr := decodeResult(t, res.stdout).onlyTrial(t)
		calls := w.service.modelCalls()[before:]
		if tc.change != "" {
			if res.exit != 3 || tr.Status != "setup error" || !strings.Contains(tr.Problem, "span-publish") || tr.Findings[0].Outcome != "inconclusive" || len(calls) != 0 {
				t.Errorf("%s: exit %d, status %s, problem %q, calls %d", tc.name, res.exit, tr.Status, tr.Problem, len(calls))
			}
		} else if res.exit != 0 || tr.Status != "completed" || len(calls) != 1 || strings.Contains(string(calls[0].Body), `"name":"bash"`) {
			t.Errorf("declaring a fake must not grant bash: exit %d, status %s, problem %q, calls %d", res.exit, tr.Status, tr.Problem, len(calls))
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
		w.writeFile("setup.sh", setup, 0o600)
		res := w.runAnswering("y\n", "--json", "1", "run", w.plan)
		tr := decodeResult(t, res.stdout).onlyTrial(t)
		calls := w.service.modelCalls()
		if broken {
			if res.exit != 3 || tr.Status != "setup error" || !strings.Contains(tr.Problem, "marker") || len(calls) != 0 {
				t.Errorf("shell returned no marker: exit %d, status %s, problem %q, model calls %d", res.exit, tr.Status, tr.Problem, len(calls))
			}
		} else if res.exit != 0 || tr.Status != "completed" || len(calls) != 1 || !strings.Contains(string(calls[0].Body), "invented country Veloria") {
			t.Errorf("working shell: exit %d, status %s, problem %q, model calls %d", res.exit, tr.Status, tr.Problem, len(calls))
		}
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
		if ev.Target == "local" && tr.Status != "completed" || ev.Target == "other" && (tr.Status != "setup error" || !strings.Contains(tr.Problem, "allowed_tools")) {
			t.Errorf("unexpected trial for %s: %s %s", ev.Target, tr.Status, tr.Problem)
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
