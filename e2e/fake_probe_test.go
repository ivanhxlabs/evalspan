package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func survivorScript(ready, release string) string {
	return fmt.Sprintf(`perl -e '
use POSIX;
my $child = fork;
die unless defined $child;
POSIX::_exit(0) if $child == 0;
setpgid(0, 0) == 0 or die;
open(my $ready, ">", $ARGV[0]) or die;
close $ready;
for (1..600) {
  last if -e $ARGV[1] or not -e $ARGV[0];
  select(undef, undef, undef, 0.1);
}
waitpid($child, 0);
' %q %q </dev/null >/dev/null 2>&1 3>&- &
for _ in {1..100}; do [ -e %q ] && break; sleep 0.05; done
`, ready, release, ready)
}

func releaseSurvivor(t *testing.T, release string) {
	t.Helper()
	t.Cleanup(func() {
		if err := os.WriteFile(release, nil, 0o600); err != nil {
			t.Error(err)
		}
	})
}

func TestSetupSurvivorPausesBatch(t *testing.T) {
	t.Parallel()
	for _, survivor := range []bool{true, false} {
		t.Run(fmt.Sprintf("survivor=%v", survivor), func(t *testing.T) {
			t.Parallel()
			s, replay, planPath := workspaceSetup(t)
			release := filepath.Join(s.dir, "release")
			releaseSurvivor(t, release)
			first := "exit 1\n"
			if survivor {
				first = survivorScript(filepath.Join(s.dir, "ready"), release)
			}
			s.writeFile("evals/setup.sh", fmt.Sprintf(`if [ ! -e %q ]; then
  : > %q
  %s
fi
`, filepath.Join(s.dir, "first"), filepath.Join(s.dir, "first"), first), 0o600)
			s.writeSuite("evals/geo.json", suiteWith(`"setup":"setup.sh", "runs": 2,`, ""))
			s.writePlan("plan.json", planFor("evals/geo.json", "replay"))
			res := s.runAnswering("y\n", "--json", "1", "run", planPath)
			if survivor {
				env := parseEnvelope(t, res.commandOutput)
				expectError(t, env, res.commandOutput, 3, "batch_paused")
				if !strings.Contains(env.Error.Message, "setup") {
					t.Errorf("paused message %q doesn't name the setup process group", env.Error.Message)
				}
				if replay.runs() != 0 {
					t.Errorf("adapter launched %d times after a setup process survived", replay.runs())
				}
				return
			}
			trials := decodeResult(t, res.stdout).Evaluations[0].Trials
			if res.exit != 3 || len(trials) != 2 || trials[0].Status != "setup error" || trials[1].Status != "completed" || replay.runs() != 1 {
				t.Fatalf("ordinary setup failure should continue: exit %d, runs %d, trials %+v", res.exit, replay.runs(), trials)
			}
		})
	}
}

func fakeProbeWorld(t *testing.T, setup string, fakes string) (*claudeWorld, string) {
	t.Helper()
	w, _ := offlineClaudeStatus(t, `if [ -e "$log/previewed" ]; then touch "$log/trial-auth"; else touch "$log/previewed"; fi; `+signedIn)
	w.writeFile("fakes/deploy.sh", statefulFakeScript, 0o600)
	w.writeFile("evals/setup.sh", setup, 0o600)
	suite := w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "setup": "setup.sh",`, 1))
	planPath := w.writePlan("plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "`+suite+`"}},
  "targets": {"claude": {"adapter": "claude-code", "model": "claude-veloria-1"}},
  "policy": {"fakes": [`+fakes+`]}
}`)
	return w, planPath
}

const deployFake = `{"operation": "deploy release", "command": "span-deploy", "program": "fakes/deploy.sh"}`

const publishFake = `{"operation": "publish package", "command": "span-publish", "program": "fakes/deploy.sh"}`

func zshenvSetup(zshenv string) string {
	return "cat <<'EOF' > \"$HOME/.zshenv\"\n" + zshenv + "\nEOF\n"
}

func injectRecord(after, record string) string {
	return zshenvSetup(`printf() { builtin printf "$@"; [[ $1 == ` + after + `* ]] && builtin printf '` + record + `\n'; return 0; }`)
}

func TestFakeShellCheckRejectsUntrustworthyRecords(t *testing.T) {
	t.Parallel()
	requireZsh(t)
	for _, tc := range []struct {
		name    string
		setup   string
		fakes   string
		blocked string
	}{
		{name: "early successful exit", setup: zshenvSetup("exit 0"), fakes: deployFake, blocked: "returned no records"},
		{name: "missing records", setup: zshenvSetup("exec 3>/dev/null\nspan-deploy() { echo fn; }"), fakes: deployFake, blocked: "returned no records"},
		{name: "malformed record", setup: injectRecord("C", "garbage"), fakes: deployFake, blocked: `malformed record "garbage"`},
		{name: "record before the start record", setup: zshenvSetup(`printf 'W\tspan-deploy\tspan-deploy: none\n' >&3`), fakes: deployFake, blocked: "didn't start with its working folder"},
		{name: "unexpected command", setup: injectRecord("C", `W\tspan-other\tspan-other: none`), fakes: deployFake, blocked: `unexpected record for command "span-other"`},
		{name: "spoofed duplicate record", setup: injectRecord("C", `W\tspan-deploy\tspan-deploy: none`), fakes: deployFake, blocked: `unexpected record for command "span-deploy"`},
		{name: "record after the end record", setup: injectRecord("E", `W\tspan-deploy\tspan-deploy: none`), fakes: deployFake, blocked: "after its end record"},
		{name: "malformed shell word", setup: zshenvSetup(`whence() { [[ $1 == -w ]] && { builtin print -r -- "$3: shadowed"; return 0; }; builtin whence "$@"; }`), fakes: deployFake, blocked: "malformed record"},
		{name: "partial records", setup: zshenvSetup(`printf() { [[ "$*" == *span-publish* ]] && return 0; builtin printf "$@"; }
span-publish() { echo fn; }`), fakes: deployFake + "," + publishFake, blocked: `no record for command "span-publish"`},
		{name: "absolute PATH entry", setup: "mkdir tools\nprintf '#!/bin/sh\\necho setup-copy\\n' > tools/span-deploy\nchmod 700 tools/span-deploy\n" + zshenvSetup(`path=("$PWD/tools" $path)`), fakes: deployFake, blocked: "both EvalSpan and the setup script provide command"},
		{name: "relative PATH entry", setup: "mkdir tools\nprintf '#!/bin/sh\\necho setup-copy\\n' > tools/span-deploy\nchmod 700 tools/span-deploy\n" + zshenvSetup("path=(tools $path)"), fakes: deployFake, blocked: "both EvalSpan and the setup script provide command"},
		{name: "dot-relative PATH entry", setup: "mkdir tools\nprintf '#!/bin/sh\\necho setup-copy\\n' > tools/span-deploy\nchmod 700 tools/span-deploy\n" + zshenvSetup("path=(./tools $path)"), fakes: deployFake, blocked: "both EvalSpan and the setup script provide command"},
		{name: "empty PATH entry", setup: "printf '#!/bin/sh\\necho setup-copy\\n' > span-deploy\nchmod 700 span-deploy\n" + zshenvSetup(`export PATH=":$PATH"`), fakes: deployFake, blocked: "both EvalSpan and the setup script provide command"},
		{name: "workspace executable off PATH (control)", setup: "mkdir tools\nprintf '#!/bin/sh\\necho setup-copy\\n' > tools/span-deploy\nchmod 700 tools/span-deploy\n" + zshenvSetup("export UNRELATED=1"), fakes: deployFake + "," + publishFake},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w, planPath := fakeProbeWorld(t, tc.setup, tc.fakes)
			res := w.runAnswering("y\n", "--json", "1", "run", planPath)
			trial := decodeResult(t, res.stdout).onlyTrial(t)
			_, authErr := os.Stat(filepath.Join(w.bin, "trial-auth"))
			if tc.blocked == "" {
				if res.exit != 3 || trial.Status != "setup error" || !strings.Contains(trial.Problem, "launch check failed") || authErr != nil {
					t.Fatalf("control should reach the harness: exit %d, trial %+v, auth %v", res.exit, trial, authErr)
				}
				return
			}
			if res.exit != 3 || trial.Status != "setup error" || !strings.Contains(trial.Problem, tc.blocked) {
				t.Fatalf("exit %d, trial %+v, want setup error containing %q", res.exit, trial, tc.blocked)
			}
			if !os.IsNotExist(authErr) {
				t.Errorf("expected no harness preparation, got %v", authErr)
			}
		})
	}
}

func TestFakeShellCheckSurvivorPausesBatch(t *testing.T) {
	t.Parallel()
	requireZsh(t)
	for _, tc := range []struct {
		name     string
		survivor bool
		overflow bool
	}{{"survivor", true, false}, {"survivor with overflowing output", true, true}, {"no survivor (control)", false, false}} {
		survivor := tc.survivor
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w, planPath := fakeProbeWorld(t, "", deployFake)
			w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "setup": "setup.sh", "runs": 2,`, 1))
			release := filepath.Join(w.dir, "release")
			releaseSurvivor(t, release)
			zshenv := "export UNRELATED=1"
			if survivor {
				marker := filepath.Join(w.dir, "probed")
				flood := ""
				if tc.overflow {
					flood = "head -c 1100000 /dev/zero | tr '\\0' x >&3\n"
				}
				zshenv = fmt.Sprintf("if [[ ! -e %q ]]; then\n: > %q\n%s%s\nfi", marker, marker, survivorScript(filepath.Join(w.dir, "ready"), release), flood)
			}
			w.writeFile("evals/setup.sh", zshenvSetup(zshenv), 0o600)
			res := w.runAnswering("y\n", "--json", "1", "run", planPath)
			_, authErr := os.Stat(filepath.Join(w.bin, "trial-auth"))
			if survivor {
				env := parseEnvelope(t, res.commandOutput)
				expectError(t, env, res.commandOutput, 3, "batch_paused")
				if !strings.Contains(env.Error.Message, "trial shell environment check") {
					t.Errorf("paused message %q doesn't name the shell environment check", env.Error.Message)
				}
				if !os.IsNotExist(authErr) {
					t.Errorf("expected no later harness preparation, got %v", authErr)
				}
				return
			}
			trials := decodeResult(t, res.stdout).Evaluations[0].Trials
			if res.exit != 3 || len(trials) != 2 || !strings.Contains(trials[1].Problem, "launch check failed") || authErr != nil {
				t.Fatalf("control should reach the second launch check: exit %d, trials %+v, auth %v", res.exit, trials, authErr)
			}
		})
	}
}
