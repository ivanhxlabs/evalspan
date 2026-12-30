package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func requireZsh(t *testing.T) string {
	t.Helper()
	for _, path := range []string{"/bin/zsh", "/usr/bin/zsh"} {
		if unix.Access(path, unix.X_OK) == nil {
			return path
		}
	}
	t.Skip("zsh isn't installed")
	return ""
}

const fd3Probe = `fd3=closed
if (exec 4>&3) 2>/dev/null; then fd3=open; fi
`

const fdProbeLines = fd3Probe + `fd1=closed
if (exec 4>&1) 2>/dev/null; then fd1=open; fi
fd2=closed
if (exec 4>&2); then fd2=open; fi
`

func TestHarnessDescriptorProbes(t *testing.T) {
	t.Parallel()
	s, bin, plan := offlinePi(t, `probe() {
`+fdProbeLines+`echo "$fd1 $fd2 $fd3" >> "$log/descriptors"
}
probe
(probe 1>&- 3>&2)
(probe 2>&- 3>&1)
`+piOfflineAuth, piOfflineModels, piOfflineStream)
	env, res := s.runJSON("preview", plan)
	if res.exit != 0 || !env.OK {
		t.Fatalf("preview: exit %d, %s", res.exit, res.stdout)
	}
	if got := readTrimmed(t, filepath.Join(bin, "descriptors")); got != "open open closed\nclosed open open\nopen closed open" {
		t.Fatalf("unexpected fd 1, 2 and 3 probe results: %q", got)
	}
}

func assertCleanHarnessOutput(t *testing.T, folder, prefix string, forbidden ...string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(folder, "attempts/1/harness-output"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(raw), prefix) {
		t.Errorf("harness-output didn't start with %q: %q", prefix, raw)
	}
	adapterErr, err := os.ReadFile(filepath.Join(folder, "attempts/1/adapter-stderr"))
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range forbidden {
		if strings.Contains(string(raw), bad) {
			t.Errorf("harness-output contained %q: %q", bad, raw)
		}
		if strings.Contains(string(adapterErr), bad) {
			t.Errorf("adapter-stderr contained %q: %q", bad, adapterErr)
		}
	}
}

func offlineClaudeStatus(t *testing.T, auth string) (*claudeWorld, []string) {
	t.Helper()
	s := newSandbox(t)
	bin := filepath.Join(s.dir, "bin")
	s.env["TMPDIR"] = neutralTemp(t)
	s.env["PATH"] = bin + ":/usr/bin:/bin"
	w := &claudeWorld{sandbox: s, bin: bin}
	s.writeFile("bin/claude", `#!/bin/sh
set -eu
log=${0%/*}
`+fdProbeLines+`case "$1" in
--version) echo 2.1.352 ;;
auth) printf 'auth env=%s cfg=%s fd3=%s fd1=%s fd2=%s\n' "${EVAL_FROM_ZSHENV:-}" "${CLAUDE_CONFIG_DIR:-}" "$fd3" "$fd1" "$fd2" >> "$log/calls"
    `+auth+` ;;
-p) echo "$HOME" >> "$log/prompts" ;;
*) exit 2 ;;
esac
`, 0o700)
	return w, keepSignIn(w)
}

func TestClaudeSignedOutReportsCleanupFailureOffline(t *testing.T) {
	t.Parallel()
	requireZsh(t)
	var signedOut string
	for _, replace := range []bool{false, true} {
		change := ""
		if replace {
			change = `rm "$HOME/.claude"; mkdir "$HOME/.claude"; `
		}
		s, kept := offlineClaudeStatus(t, `if [ -e "$log/previewed" ]; then
  echo "$HOME" > "$log/home"
  `+change+`echo '{"loggedIn":false}'
else
  touch "$log/previewed"
  `+signedIn+`
fi`)
		plan := s.writePlan("plan.json", claudePlan(s.writeSuite("evals/geo.json", claudeSuite), ""))
		res, trial := s.runBuiltIn(plan)
		if res.exit != 3 || trial.Status != "setup error" || trial.Problem == "" || trial.Findings[0].Outcome != "inconclusive" {
			t.Fatalf("exit %d, trial %+v", res.exit, trial)
		}
		if !replace {
			signedOut = trial.Problem
		}
		if !strings.Contains(trial.Problem, signedOut) {
			t.Errorf("problem %q lost the sign-in failure %q", trial.Problem, signedOut)
		}
		assertPromptsAndCleanup(t, s, kept, 0, replace, trial.Problem)
	}
}

func backgroundSetup(s *sandbox, path string, launches int, stderr string) (started, survived string) {
	s.t.Helper()
	started = filepath.Join(s.dir, "bg-started")
	survived = filepath.Join(s.dir, "bg-survived")
	s.writeFile(path, fmt.Sprintf(`cat <<'EOF' > "$HOME/.zshenv"
started=%s
: >> "$started"
count=$(wc -l < "$started")
if (( count < %d )); then
  (
    %s
    echo "fd3=$fd3" >> "$started"
    sleep 0.4
    touch %s
    sleep 25
  ) &
  while (( $(wc -l < "$started") == count )); do sleep 0.01; done
fi
echo MARK-zshenv-stdout
echo %s >&2
export EVAL_FROM_ZSHENV=loaded
EOF
`, shellQuote(started), launches, fd3Probe, shellQuote(survived), shellQuote(stderr)), 0o600)
	return started, survived
}

func assertZshenvBackgroundKilled(t *testing.T, label string, took time.Duration, started, survived string, wantFD3 int) {
	t.Helper()
	if took > 8*time.Second {
		t.Errorf("%s hung waiting on background process holding fd 3: took %s", label, took)
	}
	data, err := os.ReadFile(started)
	if err != nil || string(data) != strings.Repeat("fd3=open\n", wantFD3) {
		t.Fatalf("%s: background helper didn't start %d time(s) with fd3 open: %q, %v", label, wantFD3, data, err)
	}
	time.Sleep(600 * time.Millisecond)
	if _, err := os.Stat(survived); !os.IsNotExist(err) {
		t.Errorf("%s: background process from .zshenv survived process-group cleanup: %v", label, err)
	}
}

const offlinePiCheckHandler = `if [ "${4:-}" = --provider ] && [ "${5:-}" = launch-check ]; then
 base_url=$(PATH=/usr/bin:/bin sed -n 's/.*"baseUrl":"\([^"]*\)".*/\1/p' "$HOME/.pi/agent/models.json")
 [ -n "$base_url" ] || exit 1
 tools='[{"type":"function","name":"bash"}]'
 resp=$(PATH=/usr/bin:/bin curl -sS --noproxy '*' -H 'Content-Type: application/json' -d "{\"model\":\"shell\",\"input\":[],\"tools\":$tools}" "$base_url/responses") || exit 1
 name=$(printf '%s\n' "$resp" | PATH=/usr/bin:/bin sed -n 's/.*\$HOME\/\(\.check-[A-Za-z0-9]*\).*/\1/p' | PATH=/usr/bin:/bin head -n 1)
 [ -f "$HOME/$name" ] || exit 1
 out=$(/bin/bash -c "builtin source \"\$HOME/$name\"" | PATH=/usr/bin:/bin awk '{printf "%s\\n", $0}')
 PATH=/usr/bin:/bin curl -fsS --noproxy '*' -o /dev/null -H 'Content-Type: application/json' -d "{\"model\":\"shell\",\"input\":[{\"type\":\"function_call_output\",\"call_id\":\"call_shell\",\"output\":\"$out\"}],\"tools\":$tools}" "$base_url/responses" || exit 1
 exit 0
fi
`

func offlinePi(t *testing.T, auth, listModels, prompt string) (*sandbox, string, string) {
	t.Helper()
	requireZsh(t)
	s := newSandbox(t)
	bin := filepath.Join(s.dir, "bin")
	s.env["TMPDIR"] = neutralTemp(t)
	s.env["PATH"] = bin + ":/usr/bin:/bin"
	s.writeHome(".pi/agent/auth.json", `{"openai":{"type":"oauth","access":"a","refresh":"r","expires":4102444800000}}`)
	s.writeFile("bin/pi", `#!/bin/sh
set -eu
log=${0%/*}
`+offlinePiCheckHandler+fdProbeLines+`case "$1" in
--version) echo 1.10.0 ;;
auth) printf 'auth env=%s dir=%s fd3=%s fd1=%s fd2=%s\n' "${EVAL_FROM_ZSHENV:-}" "${PI_CODING_AGENT_DIR:-}" "$fd3" "$fd1" "$fd2" >> "$log/calls"
    `+auth+` ;;
--list-models) printf 'list env=%s dir=%s fd3=%s fd1=%s fd2=%s\n' "${EVAL_FROM_ZSHENV:-}" "${PI_CODING_AGENT_DIR:-}" "$fd3" "$fd1" "$fd2" >> "$log/calls"
    `+listModels+` ;;
-p) printf 'prompt env=%s dir=%s fd3=%s fd1=%s fd2=%s\n' "${EVAL_FROM_ZSHENV:-}" "${PI_CODING_AGENT_DIR:-}" "$fd3" "$fd1" "$fd2" >> "$log/calls"
    cat >/dev/null
    `+prompt+` ;;
*) exit 2 ;;
esac
`, 0o700)
	s.writeSuite("geo.json", claudeSuite)
	planPath := s.writePlan("plan.json", piPlan)
	return s, bin, planPath
}

const (
	silentTrialStatus = `if [ "${EVAL_FROM_ZSHENV:-}" = spoof ]; then echo silent > "$log/status"; exit 0; fi; `
	piOfflineAuth     = `echo '{"status":"ready","provider":"openai","authType":"oauth"}'`
	piOfflineModels   = `printf 'provider model context max-out thinking images\nopenai gpt-6.2-sol 128000 16384 yes yes\n'`
	piOfflineStream   = `echo '{"type":"agent_end","messages":[{"role":"assistant","provider":"openai","model":"gpt-6.2-sol","thinkingLevel":"low","stopReason":"stop","content":[{"type":"text","text":"Port Amsel"}],"usage":{"input":3,"output":2,"cacheRead":1,"cacheWrite":0,"cost":{"total":0.5,"totalFromProvider":false}}}]}'
echo '{"type":"agent_settled","aborted":false}'`
)

func TestNoisyZshenvStaysOutOfPiOutput(t *testing.T) {
	t.Parallel()
	t.Run("noisy zshenv", func(t *testing.T) {
		t.Parallel()
		s, bin, planPath := offlinePi(t, piOfflineAuth, piOfflineModels, piOfflineStream)
		s.writeFile("setup.sh", "printf 'echo MARK-zshenv-stdout\\necho MARK-zshenv-stderr >&2\\nexport EVAL_FROM_ZSHENV=loaded PI_CODING_AGENT_DIR=/bogus\\n' > \"$HOME/.zshenv\"\n", 0o600)
		s.writeSuite("geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "setup": "setup.sh",`, 1))

		res := s.runAnswering("y\n", "--json", "1", "run", planPath)
		r := decodeResult(t, res.stdout)
		trial := r.onlyTrial(t)
		if res.exit != 0 || trial.Status != "completed" || trial.Findings[0].Outcome != "passed" {
			t.Fatalf("exit %d, trial %+v\nstderr: %s", res.exit, trial, res.stderr)
		}
		assertCleanHarnessOutput(t, r.Folder, `{"type":"agent_end"`, "MARK-zshenv")
		calls, err := os.ReadFile(filepath.Join(bin, "calls"))
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSpace(string(calls)), "\n")
		if len(lines) < 5 {
			t.Fatalf("expected preview + trial calls, got %q", calls)
		}
		for _, want := range []string{
			"auth env=loaded dir= fd3=closed fd1=open fd2=open",
			"list env=loaded dir= fd3=closed fd1=open fd2=open",
			"prompt env=loaded dir= fd3=closed fd1=open fd2=open",
		} {
			if !strings.Contains(string(calls), want) {
				t.Errorf("calls missing %q:\n%s", want, calls)
			}
		}
	})

	t.Run("no zshenv (control)", func(t *testing.T) {
		t.Parallel()
		s, bin, planPath := offlinePi(t, piOfflineAuth, piOfflineModels, piOfflineStream)
		s.writeFile("setup.sh", "true\n", 0o600)
		s.writeSuite("geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "setup": "setup.sh",`, 1))

		res := s.runAnswering("y\n", "--json", "1", "run", planPath)
		if res.exit != 0 {
			t.Fatalf("exit %d: %s %s", res.exit, res.stdout, res.stderr)
		}
		calls, err := os.ReadFile(filepath.Join(bin, "calls"))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(calls), "prompt env= dir= fd3=closed fd1=open fd2=open") {
			t.Errorf("unexpected control calls:\n%s", calls)
		}
	})

	t.Run("zshenv cannot spoof sign-in (control)", func(t *testing.T) {
		t.Parallel()
		s, bin, planPath := offlinePi(t, silentTrialStatus+piOfflineAuth, piOfflineModels, piOfflineStream)
		s.writeFile("setup.sh", "cat <<'EOF' > \"$HOME/.zshenv\"\n"+piOfflineAuth+"\nexport EVAL_FROM_ZSHENV=spoof\nEOF\n", 0o600)
		s.writeSuite("geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "setup": "setup.sh",`, 1))

		res := s.runAnswering("y\n", "--json", "1", "run", planPath)
		trial := decodeResult(t, res.stdout).onlyTrial(t)
		if res.exit != 3 || trial.Status != "setup error" || trial.Findings[0].Outcome != "inconclusive" {
			t.Fatalf("spoofed sign-in accepted: exit %d, trial %+v", res.exit, trial)
		}
		calls, err := os.ReadFile(filepath.Join(bin, "calls"))
		if err != nil {
			t.Fatal(err)
		}
		if readTrimmed(t, filepath.Join(bin, "status")) != "silent" || strings.Count(string(calls), "list env=") != 1 || strings.Contains(string(calls), "prompt ") {
			t.Errorf("expected only the preview model check and no prompt:\n%s", calls)
		}
	})

	t.Run("harness stdout noise still breaks stream (control)", func(t *testing.T) {
		t.Parallel()
		s, _, planPath := offlinePi(t, piOfflineAuth, piOfflineModels, "echo MARK-harness-noise\n"+piOfflineStream)

		res := s.runAnswering("y\n", "--json", "1", "run", planPath)
		r := decodeResult(t, res.stdout)
		trial := r.onlyTrial(t)
		if res.exit != 3 || trial.Status == "completed" || trial.Findings[0].Outcome != "inconclusive" {
			t.Fatalf("harness stdout noise wasn't caught: exit %d, trial %+v", res.exit, trial)
		}
		raw, err := os.ReadFile(filepath.Join(r.Folder, "attempts/1/harness-output"))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), "MARK-harness-noise") {
			t.Errorf("harness-output missing injected harness noise: %q", raw)
		}
	})
}

func TestNoisyZshenvStaysOutOfCodexOutput(t *testing.T) {
	t.Parallel()
	probe := fdProbeLines + `printf '%s env=%s home=%s tmp=%s fd3=%s fd1=%s fd2=%s\n' "$1" "${EVAL_FROM_ZSHENV:-}" "${CODEX_HOME:-}" "${TMPDIR:-}" "$fd3" "$fd1" "$fd2" >> "$log/calls"` + "\n"
	goodCodex := codexStream(threadStarted, `{"type":"item.completed","item":{"type":"agent_message","text":"Port Amsel"}}`, turnCompleted)

	t.Run("noisy zshenv with misleading stderr", func(t *testing.T) {
		t.Parallel()
		w, planPath := offlineCodex(t, probe+codexSignedInStatus, probe+goodCodex)
		w.writeFile("evals/setup.sh", "printf 'echo MARK-zshenv-stdout\\necho Not logged in >&2\\necho MARK-zshenv-stderr >&2\\nexport EVAL_FROM_ZSHENV=loaded CODEX_HOME=/bogus TMPDIR=/bogus\\n' > \"$HOME/.zshenv\"\n", 0o600)
		w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "setup": "setup.sh",`, 1))

		res := w.runAnswering("y\n", "--json", "1", "run", planPath)
		r := decodeResult(t, res.stdout)
		trial := r.onlyTrial(t)
		if res.exit != 0 || trial.Status != "completed" || trial.Findings[0].Outcome != "passed" {
			t.Fatalf("exit %d, trial %+v\nstderr: %s", res.exit, trial, res.stderr)
		}
		assertCleanHarnessOutput(t, r.Folder, threadStarted, "MARK-zshenv", "Not logged in")
		calls, err := os.ReadFile(filepath.Join(w.bin, "calls"))
		if err != nil {
			t.Fatal(err)
		}
		var sawLogin, sawExec bool
		for line := range strings.SplitSeq(strings.TrimSpace(string(calls)), "\n") {
			if strings.Contains(line, "home=/bogus") || strings.Contains(line, "tmp=/bogus") {
				t.Errorf("protected vars overridden: %s", line)
			}
			if strings.HasPrefix(line, "login env=loaded ") && strings.HasSuffix(line, " fd3=closed fd1=open fd2=open") {
				sawLogin = true
			}
			if strings.HasPrefix(line, "exec env=loaded ") && strings.HasSuffix(line, " fd3=closed fd1=open fd2=open") {
				sawExec = true
			}
		}
		if !sawLogin || !sawExec {
			t.Errorf("expected login and exec with EVAL_FROM_ZSHENV=loaded and fd3=closed:\n%s", calls)
		}
	})

	t.Run("no zshenv (control)", func(t *testing.T) {
		t.Parallel()
		w, planPath := offlineCodex(t, probe+codexSignedInStatus, probe+goodCodex)
		w.writeFile("evals/setup.sh", "true\n", 0o600)
		w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "setup": "setup.sh",`, 1))

		res := w.runAnswering("y\n", "--json", "1", "run", planPath)
		if res.exit != 0 {
			t.Fatalf("exit %d: %s %s", res.exit, res.stdout, res.stderr)
		}
		calls, err := os.ReadFile(filepath.Join(w.bin, "calls"))
		if err != nil {
			t.Fatal(err)
		}
		var sawExec bool
		for line := range strings.SplitSeq(strings.TrimSpace(string(calls)), "\n") {
			if strings.HasPrefix(line, "exec env= ") && strings.HasSuffix(line, " fd3=closed fd1=open fd2=open") {
				sawExec = true
			}
		}
		if !sawExec {
			t.Errorf("unexpected control calls (expected exec line with empty env and fd3=closed):\n%s", calls)
		}
	})

	t.Run("zshenv cannot spoof sign-in (control)", func(t *testing.T) {
		t.Parallel()
		w, planPath := offlineCodex(t, silentTrialStatus+codexSignedInStatus, goodCodex)
		w.writeFile("evals/setup.sh", "cat <<'EOF' > \"$HOME/.zshenv\"\n"+codexSignedInStatus+"\nexport EVAL_FROM_ZSHENV=spoof\nEOF\n", 0o600)
		w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "setup": "setup.sh",`, 1))

		res := w.runAnswering("y\n", "--json", "1", "run", planPath)
		trial := decodeResult(t, res.stdout).onlyTrial(t)
		if res.exit != 3 || trial.Status != "setup error" || trial.Findings[0].Outcome != "inconclusive" {
			t.Fatalf("spoofed sign-in accepted: exit %d, trial %+v", res.exit, trial)
		}
		if readTrimmed(t, filepath.Join(w.bin, "status")) != "silent" {
			t.Fatal("fake login did not take the silent exit-zero path")
		}
		if _, err := os.Stat(filepath.Join(w.bin, "prompts")); !os.IsNotExist(err) {
			t.Errorf("codex exec ran despite signed-out status")
		}
	})
}

func TestNoisyZshenvStaysOutOfClaudeCodeOutputOffline(t *testing.T) {
	t.Parallel()
	requireZsh(t)

	t.Run("adapter-exec run with noisy zshenv", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name        string
			zshenv      string
			promptNoise string
			wantEnv     string
			wantStatus  string
		}{
			{
				name:       "noisy zshenv",
				zshenv:     "echo MARK-zshenv-stdout\necho MARK-zshenv-stderr >&2\nexport EVAL_FROM_ZSHENV=loaded CLAUDE_CONFIG_DIR=/bogus\n",
				wantEnv:    "loaded",
				wantStatus: "completed",
			},
			{
				name:       "no zshenv (control)",
				wantEnv:    "",
				wantStatus: "completed",
			},
			{
				name:        "harness stdout noise still breaks stream (control)",
				zshenv:      "export EVAL_FROM_ZSHENV=loaded\n",
				promptNoise: "echo MARK-harness-noise\n",
				wantEnv:     "loaded",
				wantStatus:  "failed",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				s := newSandbox(t)
				bin := filepath.Join(s.dir, "bin")
				s.env["TMPDIR"] = neutralTemp(t)
				s.env["PATH"] = bin + ":/usr/bin:/bin"
				s.writeFile("bin/claude", `#!/bin/sh
set -eu
log=${0%/*}
`+fdProbeLines+`case "$1" in
--version) echo '2.1.352 (Claude Code)'; exit 0 ;;
esac
printf 'prompt env=%s cfg=%s fd3=%s fd1=%s fd2=%s\n' "${EVAL_FROM_ZSHENV:-}" "${CLAUDE_CONFIG_DIR:-}" "$fd3" "$fd1" "$fd2" >> "$log/calls"
cat >/dev/null
`+tc.promptNoise+`echo '{"type":"system","subtype":"init","tools":["Bash"],"skills":[],"permissionMode":"dontAsk","invokedSkills":[]}'
echo '{"type":"assistant","message":{"model":"claude-veloria-1"}}'
echo '{"type":"result","is_error":false,"result":"Port Amsel","terminal_reason":"completed","usage":{"input_tokens":5,"output_tokens":3},"total_cost_usd":0.01}'
`, 0o700)
				workDir := filepath.Join(s.dir, "work")
				homeDir := filepath.Join(s.dir, "trial-home")
				for _, d := range []string{workDir, homeDir} {
					if err := os.MkdirAll(d, 0o700); err != nil {
						t.Fatal(err)
					}
				}
				if tc.zshenv != "" {
					if err := os.WriteFile(filepath.Join(homeDir, ".zshenv"), []byte(tc.zshenv), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				outPath := filepath.Join(s.dir, "harness-output")
				reqBytes, err := json.Marshal(map[string]any{
					"contract":      1,
					"batch":         "b-zshenv",
					"case":          "geo:7",
					"trial":         1,
					"attempt":       1,
					"prompt":        "Say Port Amsel",
					"model":         "claude-veloria-1",
					"tools":         []string{},
					"workspace":     workDir,
					"home":          homeDir,
					"harnessOutput": outPath,
				})
				if err != nil {
					t.Fatal(err)
				}
				out := s.runWithStdin(string(reqBytes)+"\n", "adapter-exec", "claude-code", "run")
				if out.exit != 0 || out.stderr != "" {
					t.Fatalf("adapter-exec: exit %d\nstdout: %s\nstderr: %s", out.exit, out.stdout, out.stderr)
				}
				if !strings.Contains(out.stdout, `"status":"`+tc.wantStatus+`"`) {
					t.Fatalf("events missing status %s:\n%s", tc.wantStatus, out.stdout)
				}
				raw, err := os.ReadFile(outPath)
				if err != nil {
					t.Fatal(err)
				}
				if strings.Contains(string(raw), "MARK-zshenv") {
					t.Errorf("harness-output received zshenv noise: %q", raw)
				}
				if tc.promptNoise == "" && !strings.HasPrefix(string(raw), `{"type":"system"`) {
					t.Errorf("harness-output didn't start with stream JSON: %q", raw)
				}
				if tc.promptNoise != "" && !strings.Contains(string(raw), "MARK-harness-noise") {
					t.Errorf("harness-output missing injected harness noise: %q", raw)
				}
				calls, err := os.ReadFile(filepath.Join(bin, "calls"))
				if err != nil {
					t.Fatal(err)
				}
				wantCall := "prompt env=" + tc.wantEnv + " cfg= fd3=closed fd1=open fd2=open"
				if !strings.Contains(string(calls), wantCall) {
					t.Errorf("calls = %q, want %q", calls, wantCall)
				}
			})
		}
	})

	t.Run("claude auth status decodes past noisy zshenv and rejects spoofed sign-in", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name        string
			auth        string
			zshenv      string
			wantProblem string
			wantAuthEnv string
		}{
			{
				name:        "noisy zshenv passes auth status",
				auth:        signedIn,
				zshenv:      "echo MARK-zshenv-stdout\necho MARK-zshenv-stderr >&2\nexport EVAL_FROM_ZSHENV=loaded CLAUDE_CONFIG_DIR=/bogus\n",
				wantProblem: "the launch check failed",
				wantAuthEnv: "loaded",
			},
			{
				name:        "zshenv cannot spoof sign-in (control)",
				auth:        `if [ -e "$log/previewed" ]; then echo '{"loggedIn":false}'; else touch "$log/previewed"; ` + signedIn + `; fi`,
				zshenv:      `echo '{"loggedIn":true,"authMethod":"claude.ai","subscriptionType":"pro","apiProvider":"firstParty"}'` + "\n",
				wantProblem: "isn't signed in from the trial home",
				wantAuthEnv: "",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				s, _ := offlineClaudeStatus(t, tc.auth)
				s.writeFile("evals/setup.sh", "cat <<'EOF' > \"$HOME/.zshenv\"\n"+tc.zshenv+"EOF\n", 0o600)
				suite := strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "setup": "setup.sh",`, 1)
				planPath := s.writePlan("plan.json", claudePlan(s.writeSuite("evals/geo.json", suite), ""))

				res := s.runAnswering("y\n", "--json", "1", "run", planPath)
				trial := decodeResult(t, res.stdout).onlyTrial(t)
				if res.exit != 3 || trial.Status != "setup error" || !strings.Contains(trial.Problem, tc.wantProblem) {
					t.Fatalf("exit %d, trial %+v, want problem containing %q", res.exit, trial, tc.wantProblem)
				}
				calls, err := os.ReadFile(filepath.Join(s.bin, "calls"))
				if err != nil {
					t.Fatal(err)
				}
				wantCall := "auth env=" + tc.wantAuthEnv + " cfg= fd3=closed fd1=open fd2=open"
				if !strings.Contains(string(calls), wantCall) {
					t.Errorf("calls missing %q:\n%s", wantCall, calls)
				}
			})
		}
	})
}

func TestZshenvBackgroundProcessHoldingFD3DoesNotHangChecks(t *testing.T) {
	t.Parallel()
	zsh := requireZsh(t)

	t.Run("pi auth check and model check", func(t *testing.T) {
		t.Parallel()
		s, _, planPath := offlinePi(t, piOfflineAuth, piOfflineModels, piOfflineStream)
		started, survived := backgroundSetup(s, "setup.sh", 2, "MARK-zshenv-stderr")
		s.writeSuite("geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "setup": "setup.sh",`, 1))

		begin := time.Now()
		res := s.runAnswering("y\n", "--json", "1", "run", planPath)
		took := time.Since(begin)
		trial := decodeResult(t, res.stdout).onlyTrial(t)
		if res.exit != 0 || trial.Status != "completed" {
			t.Fatalf("exit %d after %s, trial %+v", res.exit, took, trial)
		}
		assertZshenvBackgroundKilled(t, "pi auth and model checks", took, started, survived, 2)
	})

	t.Run("codex login status", func(t *testing.T) {
		t.Parallel()
		goodCodex := codexStream(threadStarted, `{"type":"item.completed","item":{"type":"agent_message","text":"Port Amsel"}}`, turnCompleted)
		w, planPath := offlineCodex(t, codexSignedInStatus, goodCodex)
		started, survived := backgroundSetup(w.sandbox, "evals/setup.sh", 1, "Not logged in")
		w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "setup": "setup.sh",`, 1))

		begin := time.Now()
		res := w.runAnswering("y\n", "--json", "1", "run", planPath)
		took := time.Since(begin)
		trial := decodeResult(t, res.stdout).onlyTrial(t)
		if res.exit != 0 || trial.Status != "completed" {
			t.Fatalf("exit %d after %s, trial %+v", res.exit, took, trial)
		}
		assertZshenvBackgroundKilled(t, "codex login status", took, started, survived, 1)
	})

	t.Run("claude auth status", func(t *testing.T) {
		t.Parallel()
		s, _ := offlineClaudeStatus(t, signedIn)
		started, survived := backgroundSetup(s.sandbox, "evals/setup.sh", 1, "MARK-zshenv-stderr")
		suite := strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "setup": "setup.sh",`, 1)
		planPath := s.writePlan("plan.json", claudePlan(s.writeSuite("evals/geo.json", suite), ""))

		begin := time.Now()
		res := s.runAnswering("y\n", "--json", "1", "run", planPath)
		took := time.Since(begin)
		trial := decodeResult(t, res.stdout).onlyTrial(t)
		if res.exit != 3 || trial.Status != "setup error" || !strings.Contains(trial.Problem, "the launch check failed") {
			t.Fatalf("exit %d after %s, trial %+v", res.exit, took, trial)
		}
		assertZshenvBackgroundKilled(t, "claude auth status", took, started, survived, 1)
	})

	t.Run("sleeper creates sentinel without teardown (control)", func(t *testing.T) {
		t.Parallel()
		s := newSandbox(t)
		started := filepath.Join(s.dir, "bg-started")
		survived := filepath.Join(s.dir, "bg-survived")
		s.writeHome(".zshenv", `(`+fd3Probe+`echo "fd3=$fd3" > `+shellQuote(started)+`; sleep 0.4; touch `+shellQuote(survived)+`) &`+"\n")
		res := s.runProgram("/bin/sh", "-c", `exec 3>/dev/null; "$1" -c 'exec "$@" 1>&3 3>&-' launch /usr/bin/true`, "control", zsh)
		if res.exit != 0 {
			t.Fatalf("control zsh exit %d: %s", res.exit, res.stderr)
		}
		time.Sleep(600 * time.Millisecond)
		data, err := os.ReadFile(started)
		if err != nil || strings.TrimSpace(string(data)) != "fd3=open" {
			t.Fatalf("control helper didn't start with fd3 open: %q, %v", data, err)
		}
		if _, err := os.Stat(survived); err != nil {
			t.Fatalf("control sleeper didn't create sentinel without teardown, so its absence under EvalSpan proves nothing: %v", err)
		}
	})
}

func TestCapturedCheckDetachedFD3Offline(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"interrupt", "drain timeout", "close normally"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			s, bin, plan := offlinePi(t, piOfflineAuth, piOfflineModels, piOfflineStream)
			helper := s.writeFile("hold.py", `import os, signal, sys, time
signal.alarm(10)
os.setsid()
os.fstat(3)
parent = os.getppid()
open(sys.argv[1] + '/started', 'x').close()
while os.getppid() == parent:
    time.sleep(0.005)
open(sys.argv[1] + '/draining', 'x').close()
while sys.argv[2] != 'close normally' and os.path.isdir(os.environ['HOME']):
    time.sleep(0.01)
`, 0o600)
			s.writeFile("setup.sh", `cat <<'EOF' > "$HOME/.zshenv"
if [ ! -e `+shellQuote(bin+"/started")+` ]; then
  python3 `+shellQuote(helper)+` `+shellQuote(bin)+` `+shellQuote(mode)+` &
  while [ ! -e `+shellQuote(bin+"/started")+` ]; do sleep 0.01; done
fi
EOF
`, 0o600)
			s.writeSuite("geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "setup": "setup.sh",`, 1))
			var interrupted time.Time
			res := s.answerProgram("y\n", func(ctx context.Context, owner *os.Process) error {
				if mode != "interrupt" {
					return nil
				}
				for ctx.Err() == nil {
					if _, err := os.Stat(filepath.Join(bin, "draining")); err == nil {
						interrupted = time.Now()
						return owner.Signal(os.Interrupt)
					} else if !os.IsNotExist(err) {
						return err
					}
					time.Sleep(5 * time.Millisecond)
				}
				return ctx.Err()
			}, evalspanBin, "--json", "1", "run", plan)
			if _, err := os.Stat(filepath.Join(bin, "draining")); err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "interrupt":
				expectError(t, parseEnvelope(t, res.commandOutput), res.commandOutput, 6, "batch_interrupted")
				if elapsed := time.Since(interrupted); elapsed > 1500*time.Millisecond {
					t.Errorf("fd 3 held the interrupted check open for %s", elapsed)
				}
			case "drain timeout":
				if trial := decodeResult(t, res.stdout).onlyTrial(t); res.exit != 3 || trial.Status != "setup error" {
					t.Fatalf("unclosed capture: exit %d, trial %+v", res.exit, trial)
				}
			case "close normally":
				if trial := decodeResult(t, res.stdout).onlyTrial(t); res.exit != 0 || trial.Status != "completed" {
					t.Fatalf("closed capture: exit %d, trial %+v", res.exit, trial)
				}
			}
			calls := readTrimmed(t, filepath.Join(bin, "calls"))
			if strings.Contains(calls, "prompt env=") != (mode == "close normally") {
				t.Fatalf("unexpected Pi launches: %s", calls)
			}
		})
	}
}

func TestCapturedCheckEndlessOutputIsCappedOffline(t *testing.T) {
	t.Parallel()
	requireZsh(t)

	t.Run("pi stdout status cap", func(t *testing.T) {
		t.Parallel()
		s, _, planPath := offlinePi(t, `exec yes 0123456789abcdef`, piOfflineModels, piOfflineStream)
		begin := time.Now()
		env, res := s.runJSON("preview", planPath)
		expectError(t, env, res, 5, "harness_signed_out")
		if !strings.Contains(env.Error.Message, "printed more than") {
			t.Errorf("error message doesn't name the output cap: %q", env.Error.Message)
		}
		if took := time.Since(begin); took > 10*time.Second {
			t.Errorf("pi auth check endless output took %s", took)
		}
	})

	t.Run("pi stdout status under cap (control)", func(t *testing.T) {
		t.Parallel()
		s, _, planPath := offlinePi(t, piOfflineAuth, piOfflineModels, piOfflineStream)
		env, res := s.runJSON("preview", planPath)
		if res.exit != 0 || !env.OK {
			t.Fatalf("control preview failed: exit %d\n%s", res.exit, res.stdout)
		}
	})

	t.Run("codex stderr status cap", func(t *testing.T) {
		t.Parallel()
		w, planPath := offlineCodex(t, `exec yes 0123456789abcdef >&2`, "")
		begin := time.Now()
		env, res := w.runJSON("preview", planPath)
		expectError(t, env, res, 5, "harness_signed_out")
		if !strings.Contains(env.Error.Message, "printed more than") {
			t.Errorf("error message doesn't name the output cap: %q", env.Error.Message)
		}
		if took := time.Since(begin); took > 10*time.Second {
			t.Errorf("codex login status endless output took %s", took)
		}
	})

	t.Run("codex stderr status under cap (control)", func(t *testing.T) {
		t.Parallel()
		w, planPath := offlineCodex(t, codexSignedInStatus, "")
		env, res := w.runJSON("preview", planPath)
		if res.exit != 0 || !env.OK {
			t.Fatalf("control preview failed: exit %d\n%s", res.exit, res.stdout)
		}
	})
}
