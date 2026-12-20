package e2e

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type codexWorld struct {
	*sandbox
	service *fakeService
	bin     string
}

func needCodex(t *testing.T) {
	t.Helper()
	missing := ""
	if codexBin == "" {
		missing = "Codex CLI isn't installed; tools/ci/harnesses.sh installs the pinned version"
	} else if _, err := os.Stat("/bin/zsh"); err != nil {
		if _, err := os.Stat("/usr/bin/zsh"); err != nil {
			missing = "zsh isn't installed"
		}
	}
	if missing == "" {
		return
	}
	if os.Getenv("EVALSPAN_CODEX_BIN") != "" {
		t.Fatal(missing)
	}
	t.Skip(missing)
}

func newCodexWorld(t *testing.T, expired bool, serviceArgs ...string) *codexWorld {
	t.Helper()
	needCodex(t)
	s := newSandbox(t)
	w := &codexWorld{sandbox: s, bin: filepath.Join(s.dir, "harness-bin")}
	auth := filepath.Join(s.env["HOME"], ".codex", "auth.json")
	if err := os.MkdirAll(filepath.Dir(auth), 0o700); err != nil {
		t.Fatal(err)
	}
	args := append([]string{"--codex-auth", auth}, serviceArgs...)
	if expired {
		args = append(args, "--codex-expired")
	}
	w.service = startFakeService(t, s.dir, args...)
	if err := os.MkdirAll(w.bin, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(codexBin, filepath.Join(w.bin, "codex")); err != nil {
		t.Fatal(err)
	}
	s.env["PATH"] = w.bin + ":/usr/bin:/bin"
	s.env["USER"] = "maintainer"
	s.env["TMPDIR"] = neutralTemp(t)
	s.env["HTTPS_PROXY"] = w.service.proxy
	s.env["CODEX_CA_CERTIFICATE"] = w.service.ca
	return w
}

func (w *codexWorld) home() string { return w.env["HOME"] }

func (w *codexWorld) authFile() string { return filepath.Join(w.home(), ".codex", "auth.json") }

func (w *codexWorld) writeHome(rel, content string) string {
	w.t.Helper()
	p := filepath.Join(w.home(), rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		w.t.Fatal(err)
	}
	return p
}

func codexPlan(suite, extra string) string {
	return `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "` + suite + `"}},
  "targets": {"codex": {"adapter": "codex-cli", "model": "gpt-veloria-1"` + extra + `}}
}`
}

func (w *codexWorld) runCodex(planPath string) (confirmedOutput, claudeTrial) {
	w.t.Helper()
	res := w.runAnswering("y\n", "--json", "1", "run", planPath)
	env := parseEnvelope(w.t, res.commandOutput)
	if !env.OK {
		w.t.Fatalf("run failed: exit %d\n%s\n%s", res.exit, res.stdout, res.stderr)
	}
	var data struct {
		Evaluations []struct {
			Trials []claudeTrial `json:"trials"`
		} `json:"evaluations"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil {
		w.t.Fatal(err)
	}
	if len(data.Evaluations) != 1 || len(data.Evaluations[0].Trials) != 1 {
		w.t.Fatalf("want one trial, got %s", env.Data)
	}
	return res, data.Evaluations[0].Trials[0]
}

func (w *codexWorld) modelBodies() string {
	w.t.Helper()
	var bodies []string
	for _, call := range w.service.modelCalls() {
		bodies = append(bodies, string(call.Body))
	}
	return strings.Join(bodies, "\n")
}

func (w *codexWorld) commandOutputs() []string {
	w.t.Helper()
	var outputs []string
	for _, call := range w.service.modelCalls() {
		var body struct {
			Input []struct {
				Type   string          `json:"type"`
				Output json.RawMessage `json:"output"`
			} `json:"input"`
		}
		if err := json.Unmarshal(call.Body, &body); err != nil {
			w.t.Fatal(err)
		}
		for _, item := range body.Input {
			if item.Type == "function_call_output" {
				var text string
				if json.Unmarshal(item.Output, &text) != nil {
					text = string(item.Output)
				}
				outputs = append(outputs, text)
			}
		}
	}
	return outputs
}

func (w *codexWorld) spyOnCodex() string {
	w.t.Helper()
	spyLog := filepath.Join(w.dir, "spy.log")
	script := `#!/bin/sh
{
  echo "--- launch"
  echo "args: $*"
  echo "cwd: $(pwd -P)"
  if [ -n "$CODEX_HOME" ]; then
    for f in "$CODEX_HOME"/* "$CODEX_HOME"/.[!.]*; do
      [ -e "$f" ] || [ -L "$f" ] || continue
      if [ -L "$f" ]; then echo "home: ${f##*/} -> $(readlink "$f")"; else echo "home: ${f##*/}"; fi
    done
  fi
  env | sort | sed 's/^/env: /'
} >> '` + spyLog + `'
if [ "$1" = exec ] && [ -f '` + spyLog + `.hold' ]; then
  touch '` + spyLog + `.ready' || exit 1
  while [ -e '` + spyLog + `.hold' ]; do sleep 0.02; done
  touch '` + spyLog + `.started' || exit 1
  '` + codexBin + `' "$@"
  status=$?
  touch '` + spyLog + `.ended' || exit 1
  exit "$status"
fi
exec '` + codexBin + `' "$@"
`
	if err := os.Remove(filepath.Join(w.bin, "codex")); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(w.bin, "codex"), []byte(script), 0o700); err != nil {
		w.t.Fatal(err)
	}
	return spyLog
}

type codexLaunch struct {
	args  string
	cwd   string
	files map[string]string
	env   map[string]string
}

func readCodexSpy(t *testing.T, path string) (all, trials []codexLaunch) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, block := range strings.Split(string(data), "--- launch\n")[1:] {
		l := codexLaunch{files: map[string]string{}, env: map[string]string{}}
		for _, line := range strings.Split(block, "\n") {
			switch {
			case strings.HasPrefix(line, "args: "):
				l.args = strings.TrimPrefix(line, "args: ")
			case strings.HasPrefix(line, "cwd: "):
				l.cwd = strings.TrimPrefix(line, "cwd: ")
			case strings.HasPrefix(line, "home: "):
				name, target, _ := strings.Cut(strings.TrimPrefix(line, "home: "), " -> ")
				l.files[name] = target
			case strings.HasPrefix(line, "env: "):
				k, v, _ := strings.Cut(strings.TrimPrefix(line, "env: "), "=")
				l.env[k] = v
			}
		}
		all = append(all, l)
		if strings.HasPrefix(l.args, "exec ") {
			trials = append(trials, l)
		}
	}
	return all, trials
}

func (w *codexWorld) ownSession() *exec.Cmd {
	w.t.Helper()
	work := filepath.Join(w.dir, "own-work")
	if err := os.MkdirAll(work, 0o700); err != nil {
		w.t.Fatal(err)
	}
	cmd := exec.Command(codexBin, "exec", "--json", "--ephemeral", "--skip-git-repo-check", "--ignore-user-config",
		"--disable", "enable_request_compression", "--disable", "hooks", "-m", "gpt-veloria-1", "-c", `analytics.enabled=false`, "-")
	cmd.Dir = work
	cmd.Env = w.environ()
	cmd.Stdin = strings.NewReader("Say done.")
	return cmd
}

func (w *codexWorld) maintainersOwnSession() *exec.Cmd {
	w.t.Helper()
	cmd := exec.Command(codexBin, "exec", "--json", "--ephemeral", "--skip-git-repo-check", "--disable", "enable_request_compression", //nolint:gosec // G204: codexBin is the harness the tests drive.
		"--dangerously-bypass-hook-trust", "-m", "gpt-veloria-1", "-c", "analytics.enabled=false", "-")
	cmd.Dir = w.home()
	cmd.Env = w.environ()
	cmd.Stdin = strings.NewReader("Say done.")
	return cmd
}

func codexSignedIn(t *testing.T, cmd *exec.Cmd) bool {
	t.Helper()
	out, err := cmd.Output()
	return err == nil && strings.Contains(string(out), `"type":"turn.completed"`)
}
