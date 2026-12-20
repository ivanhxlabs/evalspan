package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const codexSignedInStatus = `echo "Logged in using ChatGPT" >&2`

func offlineCodex(t *testing.T, status, stream string) (*codexWorld, string) {
	t.Helper()
	if _, err := os.Stat("/bin/zsh"); os.IsNotExist(err) {
		if _, err := os.Stat("/usr/bin/zsh"); os.IsNotExist(err) {
			t.Skip("zsh isn't installed")
		}
	}
	s := newSandbox(t)
	w := &codexWorld{sandbox: s, bin: filepath.Join(s.dir, "bin")}
	w.env["TMPDIR"] = neutralTemp(t)
	w.env["PATH"] = w.bin + ":/usr/bin:/bin"
	w.writeHome(".codex/auth.json", `{"auth_mode":"chatgpt"}`)
	w.writeFile("bin/codex", `#!/bin/sh
log=${0%/*}
case "$1" in
--version) echo codex-cli 0.177.4 ;;
login) `+status+` ;;
exec) echo "$HOME" >> "$log/prompts"
    cat >/dev/null
    `+stream+` ;;
*) exit 2 ;;
esac
`, 0o700)
	return w, w.writePlan("plan.json", codexPlan(w.writeSuite("evals/geo.json", claudeSuite), ""))
}

func codexStream(lines ...string) string {
	var b strings.Builder
	for _, l := range lines {
		b.WriteString("echo '" + l + "'\n")
	}
	return b.String()
}

const (
	threadStarted = `{"type":"thread.started","thread_id":"t-1"}`
	turnCompleted = `{"type":"turn.completed","usage":{"input_tokens":3,"output_tokens":2}}`
)

func TestCodexAnswerRules(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		lines  []string
		answer string
	}{
		{name: "last message before the turn ends (control)", answer: "Port Amsel",
			lines: []string{threadStarted, `{"type":"item.completed","item":{"type":"agent_message","text":"Thinking"}}`, `{"type":"item.completed","item":{"type":"agent_message","text":"Port Amsel"}}`, turnCompleted}},
		{name: "a message without text makes the answer unknown",
			lines: []string{threadStarted, `{"type":"item.completed","item":{"type":"agent_message","text":"Port Amsel"}}`, `{"type":"item.completed","item":{"type":"agent_message"}}`, turnCompleted}},
		{name: "a later message can't resolve a textless one",
			lines: []string{threadStarted, `{"type":"item.completed","item":{"type":"agent_message"}}`, `{"type":"item.completed","item":{"type":"agent_message","text":"Port Amsel"}}`, turnCompleted}},
		{name: "a message after the turn ended isn't the answer", answer: "Lindmark",
			lines: []string{threadStarted, `{"type":"item.completed","item":{"type":"agent_message","text":"Lindmark"}}`, turnCompleted, `{"type":"item.completed","item":{"type":"agent_message","text":"Port Amsel"}}`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w, plan := offlineCodex(t, codexSignedInStatus, codexStream(tc.lines...))
			res := w.runAnswering("y\n", "--json", "1", "run", plan)
			trial := decodeResult(t, res.stdout).onlyTrial(t)
			got := ""
			if trial.Answer != nil {
				got = *trial.Answer
			}
			if got != tc.answer {
				t.Errorf("answer = %q, want %q (exit %d, %+v)", got, tc.answer, res.exit, trial)
			}
		})
	}
}
