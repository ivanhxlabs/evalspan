package e2e

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func (s *sandbox) runWithStdin(stdin string, args ...string) commandOutput {
	s.t.Helper()
	cmd := exec.Command(evalspanBin, args...) //nolint:gosec // G204: runs the evalspan binary built by TestMain.
	cmd.Env = s.environ()
	cmd.Dir = s.dir
	cmd.Stdin = strings.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	exit := 0
	if err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			s.t.Fatalf("start evalspan: %v", err)
		}
		exit = exitErr.ExitCode()
	}
	return commandOutput{stdout: stdout.String(), stderr: stderr.String(), exit: exit}
}

func listBuiltInEntry(t *testing.T, s *sandbox, name string) listed {
	t.Helper()
	env, res := s.runJSON("adapter", "list")
	if res.exit != 0 {
		t.Fatalf("list: exit %d\nstdout: %s\nstderr: %s", res.exit, res.stdout, res.stderr)
	}
	var data struct {
		Adapters []listed `json:"adapters"`
	}
	decodeData(t, env, &data)
	for _, a := range data.Adapters {
		if a.BuiltIn && a.Name == name {
			return a
		}
	}
	t.Fatalf("built-in adapter %q not found in adapter list", name)
	return listed{}
}

func stageFakeBuiltIns(t *testing.T, s *sandbox) string {
	t.Helper()
	bin := filepath.Join(s.dir, "fake-bin")
	s.writeFile("fake-bin/claude", `#!/bin/sh
set -eu
case "$1" in
--version) echo '2.1.352 (Claude Code)' ;;
*) exit 2 ;;
esac
`, 0o700)
	s.writeFile("fake-bin/pi", `#!/bin/sh
set -eu
case "$1" in
--version) echo '1.10.0' ;;
*) exit 2 ;;
esac
`, 0o700)
	s.writeFile("fake-bin/codex", `#!/bin/sh
set -eu
case "$1" in
--version) echo 'codex-cli 0.177.4' ;;
*) exit 2 ;;
esac
`, 0o700)
	return bin
}

func assertJSONLinesEqual(t *testing.T, label, a, b string) {
	t.Helper()
	linesA := strings.Split(strings.TrimSpace(a), "\n")
	linesB := strings.Split(strings.TrimSpace(b), "\n")
	if len(linesA) != len(linesB) || len(linesA) < 2 {
		t.Fatalf("%s: event count mismatch (%d vs %d)\nA:\n%s\nB:\n%s", label, len(linesA), len(linesB), a, b)
	}
	for i := range linesA {
		var va, vb any
		if err := json.Unmarshal([]byte(linesA[i]), &va); err != nil {
			t.Fatalf("%s: line %d A invalid JSON: %v", label, i+1, err)
		}
		if err := json.Unmarshal([]byte(linesB[i]), &vb); err != nil {
			t.Fatalf("%s: line %d B invalid JSON: %v", label, i+1, err)
		}
		if !reflect.DeepEqual(va, vb) {
			t.Fatalf("%s: line %d differs\nA: %s\nB: %s", label, i+1, linesA[i], linesB[i])
		}
	}
}

func TestAdapterExecHiddenAndStrictArguments(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	bin := stageFakeBuiltIns(t, s)
	s.env["PATH"] = bin + ":/usr/bin:/bin"

	help := s.run("--help")
	if help.exit != 0 || strings.Contains(help.stdout, "adapter-exec") {
		t.Fatalf("--help leaked adapter-exec or failed: exit %d\n%s", help.exit, help.stdout)
	}
	helpJSON, res := s.runJSON("--help")
	if res.exit != 0 || !helpJSON.OK || strings.Contains(res.stdout, "adapter-exec") {
		t.Fatalf("--json 1 --help leaked adapter-exec or failed: exit %d\n%s", res.exit, res.stdout)
	}

	for _, tc := range []struct {
		name string
		args []string
	}{
		{"missing all args", []string{"adapter-exec"}},
		{"missing subcommand", []string{"adapter-exec", "claude-code"}},
		{"unknown adapter", []string{"adapter-exec", "unknown", "describe"}},
		{"unknown subcommand", []string{"adapter-exec", "claude-code", "status"}},
		{"json flag before", []string{"--json", "1", "adapter-exec", "claude-code", "describe"}},
		{"json=1 before", []string{"--json=1", "adapter-exec", "claude-code", "describe"}},
		{"json flag after", []string{"adapter-exec", "claude-code", "describe", "--json", "1"}},
		{"json flag middle", []string{"adapter-exec", "--json", "1", "claude-code", "describe"}},
		{"help flag", []string{"adapter-exec", "--help"}},
		{"help after name", []string{"adapter-exec", "claude-code", "--help"}},
		{"extra flag", []string{"adapter-exec", "claude-code", "describe", "--verbose"}},
		{"extra arg", []string{"adapter-exec", "claude-code", "describe", "extra"}},
		{"case flag before", []string{"--case", "geo:1", "adapter-exec", "claude-code", "describe"}},
		{"double dash", []string{"adapter-exec", "claude-code", "describe", "--"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			out := s.run(tc.args...)
			if out.exit == 0 {
				t.Fatalf("expected non-zero exit for %v, got 0\nstdout: %s", tc.args, out.stdout)
			}
			if out.stdout != "" {
				t.Errorf("expected empty stdout for %v, got %q", tc.args, out.stdout)
			}
			if strings.TrimSpace(out.stderr) == "" {
				t.Errorf("expected diagnostic on stderr for %v", tc.args)
			}
		})
	}

	for _, tc := range []struct {
		name    string
		harness string
		version string
	}{
		{"claude-code", "Claude Code", "2.1.352"},
		{"pi", "Pi", "1.10.0"},
		{"codex-cli", "Codex CLI", "0.177.4"},
	} {
		t.Run("describe-"+tc.name+"-control", func(t *testing.T) {
			t.Parallel()
			out := s.run("adapter-exec", tc.name, "describe")
			if out.exit != 0 || out.stderr != "" {
				t.Fatalf("describe %s: exit %d\nstdout: %s\nstderr: %s", tc.name, out.exit, out.stdout, out.stderr)
			}
			var desc struct {
				Adapter          struct{ Name, Version string } `json:"adapter"`
				Harness          struct{ Name, Version string } `json:"harness"`
				ContractVersions []int                          `json:"contractVersions"`
				Capabilities     []string                       `json:"capabilities"`
				Settings         []struct {
					Name   string   `json:"name"`
					Values []string `json:"values"`
				} `json:"settings"`
				ShortModelNames []string `json:"shortModelNames"`
			}
			if err := json.Unmarshal([]byte(out.stdout), &desc); err != nil {
				t.Fatalf("invalid describe JSON for %s: %v\n%s", tc.name, err, out.stdout)
			}
			if desc.Adapter.Name != tc.name || desc.Harness.Name != tc.harness || desc.Harness.Version != tc.version {
				t.Errorf("unexpected describe for %s: %+v", tc.name, desc)
			}
			if len(desc.ContractVersions) != 1 || desc.ContractVersions[0] != 1 {
				t.Errorf("unexpected contractVersions: %+v", desc.ContractVersions)
			}
		})
	}
}

func TestAdapterExecDescribeInstalledAndUnavailable(t *testing.T) {
	t.Parallel()
	if _, err := os.Stat("/bin/zsh"); os.IsNotExist(err) {
		if _, err := os.Stat("/usr/bin/zsh"); os.IsNotExist(err) {
			t.Skip("zsh isn't installed")
		}
	}

	t.Run("installed-control", func(t *testing.T) {
		t.Parallel()
		s := newSandbox(t)
		bin := filepath.Join(s.dir, "bin")
		s.env["PATH"] = bin + ":/usr/bin:/bin"
		s.env["TMPDIR"] = neutralTemp(t)
		s.writeHome(".codex/auth.json", `{"auth_mode":"chatgpt"}`)
		codexPath := s.writeFile("bin/codex", `#!/bin/sh
case "$1" in
--version) echo 'codex-cli 0.177.4' ;;
login) echo 'Logged in using ChatGPT' >&2 ;;
*) exit 2 ;;
esac
`, 0o700)
		s.writeSuite("evals/geo.json", claudeSuite)
		planPath := s.writePlan("plan.json", codexPlan("evals/geo.json", ""))

		entry := listBuiltInEntry(t, s, "codex-cli")
		if entry.Error != nil || entry.Describe == nil || entry.Program != codexPath {
			t.Fatalf("adapter list codex-cli: %+v, want program %s", entry, codexPath)
		}

		env, res := s.runJSON("preview", planPath)
		if res.exit != 0 || !env.OK {
			t.Fatalf("preview: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
		}
		var prev struct {
			Targets []struct {
				Program string `json:"program"`
			} `json:"targets"`
		}
		decodeData(t, env, &prev)
		if len(prev.Targets) != 1 || prev.Targets[0].Program != codexPath {
			t.Fatalf("preview program = %+v, want %s", prev.Targets, codexPath)
		}
	})

	for _, tc := range []struct {
		name   string
		script string
		code   string
	}{
		{"missing-harness", "", "harness_not_found"},
		{"unusable-version", "#!/bin/sh\necho 'not a version'\n", "harness_unusable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := newSandbox(t)
			s.env["TMPDIR"] = neutralTemp(t)
			if tc.script != "" {
				s.writeFile("bin/codex", tc.script, 0o700)
				s.env["PATH"] = filepath.Join(s.dir, "bin") + ":/usr/bin:/bin"
			}
			s.writeSuite("evals/geo.json", claudeSuite)
			planPath := s.writePlan("plan.json", codexPlan("evals/geo.json", ""))

			raw := s.run("adapter-exec", "codex-cli", "describe")
			if raw.exit == 0 || raw.stdout != "" || !strings.Contains(raw.stderr, tc.code) {
				t.Fatalf("adapter-exec describe: exit %d stdout=%q stderr=%q", raw.exit, raw.stdout, raw.stderr)
			}

			entry := listBuiltInEntry(t, s, "codex-cli")
			if entry.Error == nil || entry.Error.Code != tc.code || entry.Describe != nil || entry.Program != "" {
				t.Fatalf("adapter list: %+v, want error %s", entry, tc.code)
			}

			env, res := s.runJSON("preview", planPath)
			expectError(t, env, res, 2, tc.code)

			env, res = s.runJSON("run", planPath)
			expectError(t, env, res, 2, tc.code)

			env, res = s.runJSON("adapter", "check", "codex-cli")
			expectError(t, env, res, 2, tc.code)
		})
	}
}

func TestAdapterExecTranslateStrictAndOffline(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	s.env["PATH"] = ""

	claudeRaw := s.writeFile("raw/claude.jsonl", strings.Join([]string{
		`{"type":"system","subtype":"init","tools":["Bash"],"skills":[],"permissionMode":"dontAsk","invokedSkills":[]}`,
		`{"type":"assistant","message":{"model":"claude-veloria-1"}}`,
		`{"type":"result","is_error":false,"result":"Port Amsel","terminal_reason":"completed","usage":{"input_tokens":5,"output_tokens":3},"total_cost_usd":0.01}`,
	}, "\n")+"\n", 0o600)

	piRaw := s.writeFile("raw/pi.jsonl", strings.Join([]string{
		`{"type":"agent_end","messages":[{"role":"assistant","provider":"openai","model":"gpt-5.4","thinkingLevel":"high","stopReason":"stop","content":[{"type":"text","text":"Port Amsel"}],"usage":{"input":5,"output":3,"cost":{"total":0.01,"totalFromProvider":false}}}]}`,
		`{"type":"agent_settled","aborted":false}`,
	}, "\n")+"\n", 0o600)

	codexRaw := s.writeFile("raw/codex.jsonl", strings.Join([]string{
		`{"type":"thread.started","thread_id":"t-1"}`,
		`{"type":"item.completed","item":{"type":"agent_message","text":"Port Amsel"}}`,
		`{"type":"turn.completed","usage":{"input_tokens":5,"output_tokens":3}}`,
	}, "\n")+"\n", 0o600)
	codexTel2 := s.writeFile("raw/telemetry-0002.json", `{"resourceLogs":[{"scopeLogs":[{"logRecords":[{"attributes":[{"key":"event.name","value":{"stringValue":"codex.conversation_starts"}},{"key":"conversation.id","value":{"stringValue":"t-1"}},{"key":"model","value":{"stringValue":"gpt-5.4"}},{"key":"reasoning_effort","value":{"stringValue":"medium"}}]}]}]}]}`, 0o600)
	codexTel1 := s.writeFile("raw/telemetry-0001.json", `{"resourceLogs":[]}`, 0o600)

	unreadable := s.writeFile("raw/unreadable.jsonl", "{}", 0o000)
	unreadableTel := s.writeFile("raw/telemetry-0009.json", "{}", 0o000)

	for _, tc := range []struct {
		name    string
		adapter string
		stdin   string
		nonRoot bool
	}{
		{"empty stdin", "claude-code", "", false},
		{"unknown field", "claude-code", `{"contract":1,"harnessVersion":"2.1.352","harnessOutput":` + strconv.Quote(claudeRaw) + `,"extra":true}`, false},
		{"duplicate key", "claude-code", `{"contract":1,"contract":1,"harnessVersion":"2.1.352","harnessOutput":` + strconv.Quote(claudeRaw) + `}`, false},
		{"null effort", "claude-code", `{"contract":1,"harnessVersion":"2.1.352","harnessOutput":` + strconv.Quote(claudeRaw) + `,"effort":null}`, false},
		{"null deniedReads", "claude-code", `{"contract":1,"harnessVersion":"2.1.352","harnessOutput":` + strconv.Quote(claudeRaw) + `,"deniedReads":null}`, false},
		{"invalid utf8", "claude-code", "{\"contract\":1,\"harnessVersion\":\"2.1.352\",\"harnessOutput\":\"" + claudeRaw + "\",\"effort\":\"\xff\"}", false},
		{"unpaired surrogate", "claude-code", `{"contract":1,"harnessVersion":"2.1.352","harnessOutput":` + strconv.Quote(claudeRaw) + `,"effort":"\uD800"}`, false},
		{"unsupported contract", "claude-code", `{"contract":2,"harnessVersion":"2.1.352","harnessOutput":` + strconv.Quote(claudeRaw) + `}`, false},
		{"missing harnessOutput file", "claude-code", `{"contract":1,"harnessVersion":"2.1.352","harnessOutput":` + strconv.Quote(filepath.Join(s.dir, "missing.jsonl")) + `}`, false},
		{"unreadable harnessOutput", "claude-code", `{"contract":1,"harnessVersion":"2.1.352","harnessOutput":` + strconv.Quote(unreadable) + `}`, true},
		{"directory as harnessOutput", "claude-code", `{"contract":1,"harnessVersion":"2.1.352","harnessOutput":` + strconv.Quote(filepath.Dir(claudeRaw)) + `}`, false},
		{"missing extra file", "codex-cli", `{"contract":1,"harnessVersion":"0.177.4","harnessOutput":` + strconv.Quote(codexRaw) + `,"extras":[` + strconv.Quote(filepath.Join(s.dir, "telemetry-0003.json")) + `]}`, false},
		{"unreadable extra file", "codex-cli", `{"contract":1,"harnessVersion":"0.177.4","harnessOutput":` + strconv.Quote(codexRaw) + `,"extras":[` + strconv.Quote(unreadableTel) + `]}`, true},
		{"invalid codex extra basename", "codex-cli", `{"contract":1,"harnessVersion":"0.177.4","harnessOutput":` + strconv.Quote(codexRaw) + `,"extras":[` + strconv.Quote(codexRaw) + `]}`, false},
		{"null extras", "codex-cli", `{"contract":1,"harnessVersion":"0.177.4","harnessOutput":` + strconv.Quote(codexRaw) + `,"extras":null}`, false},
		{"extras rejected for claude-code", "claude-code", `{"contract":1,"harnessVersion":"2.1.352","harnessOutput":` + strconv.Quote(claudeRaw) + `,"extras":[` + strconv.Quote(codexTel1) + `]}`, false},
		{"trailing slash harnessOutput", "claude-code", `{"contract":1,"harnessVersion":"2.1.352","harnessOutput":` + strconv.Quote(filepath.Dir(claudeRaw)+"/") + `}`, false},
	} {
		t.Run("reject-"+tc.name, func(t *testing.T) {
			t.Parallel()
			if tc.nonRoot && os.Geteuid() == 0 {
				t.Skip("root can read mode 000 files")
			}
			out := s.runWithStdin(tc.stdin, "adapter-exec", tc.adapter, "translate")
			if out.exit == 0 || out.stdout != "" || strings.TrimSpace(out.stderr) == "" {
				t.Fatalf("expected failure with empty stdout and stderr diagnostic: exit %d\nstdout: %q\nstderr: %q", out.exit, out.stdout, out.stderr)
			}
		})
	}

	t.Run("claude-verbatim-denied-and-effort", func(t *testing.T) {
		t.Parallel()
		req := `{"contract":1,"harnessVersion":"2.1.352","harnessOutput":` + strconv.Quote(claudeRaw) + `,"effort":"high","deniedReads":["/custom/denied"]}`
		out := s.runWithStdin(req, "adapter-exec", "claude-code", "translate")
		if out.exit != 0 || out.stderr != "" {
			t.Fatalf("translate claude-code: exit %d\nstdout: %s\nstderr: %s", out.exit, out.stdout, out.stderr)
		}
		uid := strconv.Itoa(os.Getuid())
		if strings.Contains(out.stdout, "/tmp/claude-"+uid) {
			t.Fatalf("claude-code translate appended local shared temp path:\n%s", out.stdout)
		}
		if !strings.Contains(out.stdout, `"deniedReads":["/custom/denied"]`) || !strings.Contains(out.stdout, `"effort":"high"`) || !strings.Contains(out.stdout, `"text":"Port Amsel"`) {
			t.Fatalf("unexpected claude-code translate events:\n%s", out.stdout)
		}

		reqOmitted := `{"contract":1,"harnessVersion":"2.1.352","harnessOutput":` + strconv.Quote(claudeRaw) + `}`
		outOmitted := s.runWithStdin(reqOmitted, "adapter-exec", "claude-code", "translate")
		if outOmitted.exit != 0 || !strings.Contains(outOmitted.stdout, `"deniedReads":[]`) || strings.Contains(outOmitted.stdout, "/tmp/claude-"+uid) {
			t.Fatalf("omitted deniedReads should default to []: exit %d\n%s\n%s", outOmitted.exit, outOmitted.stdout, outOmitted.stderr)
		}
	})

	t.Run("pi-offline", func(t *testing.T) {
		t.Parallel()
		req := `{"contract":1,"harnessVersion":"1.10.0","harnessOutput":` + strconv.Quote(piRaw) + `}`
		out := s.runWithStdin(req, "adapter-exec", "pi", "translate")
		if out.exit != 0 || out.stderr != "" {
			t.Fatalf("translate pi: exit %d\nstdout: %s\nstderr: %s", out.exit, out.stdout, out.stderr)
		}
		if !strings.Contains(out.stdout, `"model":"openai/gpt-5.4"`) || !strings.Contains(out.stdout, `"effort":"high"`) || !strings.Contains(out.stdout, `"text":"Port Amsel"`) {
			t.Fatalf("unexpected pi translate events:\n%s", out.stdout)
		}
	})

	t.Run("codex-sorted-extras", func(t *testing.T) {
		t.Parallel()
		req := `{"contract":1,"harnessVersion":"0.177.4","harnessOutput":` + strconv.Quote(codexRaw) + `,"extras":[` + strconv.Quote(codexTel2) + `,` + strconv.Quote(codexTel1) + `]}`
		out := s.runWithStdin(req, "adapter-exec", "codex-cli", "translate")
		if out.exit != 0 || out.stderr != "" {
			t.Fatalf("translate codex-cli: exit %d\nstdout: %s\nstderr: %s", out.exit, out.stdout, out.stderr)
		}
		if !strings.Contains(out.stdout, `"model":"gpt-5.4"`) || !strings.Contains(out.stdout, `"effort":"medium"`) || !strings.Contains(out.stdout, `"text":"Port Amsel"`) {
			t.Fatalf("unexpected codex-cli translate events:\n%s", out.stdout)
		}

		badFirst := s.writeFile("sort-a/telemetry-0001.json", "not json", 0o600)
		badSecond := s.writeFile("sort-b/telemetry-0002.json", `{}`, 0o600)
		orderReq := `{"contract":1,"harnessVersion":"0.177.4","harnessOutput":` + strconv.Quote(codexRaw) + `,"extras":[` + strconv.Quote(badSecond) + `,` + strconv.Quote(badFirst) + `]}`
		orderOut := s.runWithStdin(orderReq, "adapter-exec", "codex-cli", "translate")
		if orderOut.exit != 0 || !strings.Contains(orderOut.stdout, `"status":"failed"`) || !strings.Contains(orderOut.stdout, `isn't OTLP JSON`) {
			t.Fatalf("expected telemetry-0001.json (not json) error first regardless of input order:\n%s\nstderr:%s", orderOut.stdout, orderOut.stderr)
		}

		swappedFirst := s.writeFile("sort-c/telemetry-0001.json", `{}`, 0o600)
		swappedSecond := s.writeFile("sort-d/telemetry-0002.json", "not json", 0o600)
		swappedReq := `{"contract":1,"harnessVersion":"0.177.4","harnessOutput":` + strconv.Quote(codexRaw) + `,"extras":[` + strconv.Quote(swappedSecond) + `,` + strconv.Quote(swappedFirst) + `]}`
		swappedOut := s.runWithStdin(swappedReq, "adapter-exec", "codex-cli", "translate")
		if swappedOut.exit != 0 || !strings.Contains(swappedOut.stdout, `"status":"failed"`) || !strings.Contains(swappedOut.stdout, `no resourceLogs array`) {
			t.Fatalf("swapped control should report telemetry-0001.json ({}) error first:\n%s\nstderr:%s", swappedOut.stdout, swappedOut.stderr)
		}

		conflictTel := s.writeFile("sort-e/telemetry-0001.json", `{"resourceLogs":[{"scopeLogs":[{"logRecords":[{"attributes":[{"key":"event.name","value":{"stringValue":"codex.conversation_starts"}},{"key":"conversation.id","value":{"stringValue":"t-1"}},{"key":"model","value":{"stringValue":"gpt-a"}},{"key":"model","value":{"stringValue":"gpt-b"}}]}]}]}]}`, 0o600)
		conflictReq := `{"contract":1,"harnessVersion":"0.177.4","harnessOutput":` + strconv.Quote(codexRaw) + `,"extras":[` + strconv.Quote(conflictTel) + `]}`
		conflictOut := s.runWithStdin(conflictReq, "adapter-exec", "codex-cli", "translate")
		if conflictOut.exit == 0 || strings.TrimSpace(conflictOut.stderr) == "" {
			t.Fatalf("conflicting telemetry attributes should fail non-zero: exit %d stderr=%q stdout=%q", conflictOut.exit, conflictOut.stderr, conflictOut.stdout)
		}
	})
}

func TestAdapterExecTranslateMatchesRunForAllBuiltIns(t *testing.T) {
	t.Parallel()
	if _, err := os.Stat("/bin/zsh"); os.IsNotExist(err) {
		if _, err := os.Stat("/usr/bin/zsh"); os.IsNotExist(err) {
			t.Skip("zsh isn't installed")
		}
	}
	s := newSandbox(t)
	bin := filepath.Join(s.dir, "bin")
	s.env["PATH"] = bin + ":/usr/bin:/bin"
	s.env["TMPDIR"] = neutralTemp(t)
	claudeSettingsLog := filepath.Join(s.dir, "claude-settings.json")

	s.writeFile("bin/claude", `#!/bin/sh
set -eu
case "$1" in
--version) echo '2.1.352 (Claude Code)'; exit 0 ;;
esac
prev=""
for a in "$@"; do
  if [ "$prev" = "--settings" ]; then printf '%s' "$a" > '`+claudeSettingsLog+`'; fi
  prev="$a"
done
cat >/dev/null
echo '{"type":"system","subtype":"init","tools":["Bash"],"skills":[],"permissionMode":"dontAsk","invokedSkills":[]}'
echo '{"type":"assistant","message":{"model":"claude-veloria-1"}}'
echo '{"type":"result","is_error":false,"result":"Port Amsel","terminal_reason":"completed","usage":{"input_tokens":5,"output_tokens":3},"total_cost_usd":0.01}'
`, 0o700)

	s.writeFile("bin/pi", `#!/bin/sh
set -eu
case "$1" in
--version) echo '1.10.0'; exit 0 ;;
esac
cat >/dev/null
echo '{"type":"agent_end","messages":[{"role":"assistant","provider":"openai","model":"gpt-5.4","thinkingLevel":"high","stopReason":"stop","content":[{"type":"text","text":"Port Amsel"}],"usage":{"input":5,"output":3,"cost":{"total":0.01,"totalFromProvider":false}}}]}'
echo '{"type":"agent_settled","aborted":false}'
`, 0o700)

	s.writeFile("bin/codex", `#!/bin/sh
set -eu
case "$1" in
--version) echo 'codex-cli 0.177.4'; exit 0 ;;
esac
cat >/dev/null
endpoint=$(printf '%s\n' "$@" | sed -n 's/^otel.exporter={otlp-http={endpoint="\([^"]*\)".*/\1/p')
curl -sS -o /dev/null -X POST -H 'Content-Type: application/json' --data-binary '{"resourceLogs":[]}' "$endpoint"
curl -sS -o /dev/null -X POST -H 'Content-Type: application/json' --data-binary '{"resourceLogs":[{"scopeLogs":[{"logRecords":[{"attributes":[{"key":"event.name","value":{"stringValue":"codex.conversation_starts"}},{"key":"conversation.id","value":{"stringValue":"t-1"}},{"key":"model","value":{"stringValue":"gpt-5.4"}},{"key":"reasoning_effort","value":{"stringValue":"medium"}}]}]}]}]}' "$endpoint"
echo '{"type":"thread.started","thread_id":"t-1"}'
echo '{"type":"item.completed","item":{"type":"agent_message","text":"Port Amsel"}}'
echo '{"type":"turn.completed","usage":{"input_tokens":5,"output_tokens":3}}'
`, 0o700)

	for _, tc := range []struct {
		adapter, version, model, effort string
		useExtras                       bool
	}{
		{"claude-code", "2.1.352", "claude-veloria-1", "high", false},
		{"pi", "1.10.0", "openai/gpt-5.4", "high", false},
		{"codex-cli", "0.177.4", "gpt-5.4", "medium", true},
	} {
		t.Run(tc.adapter, func(t *testing.T) {
			workDir := filepath.Join(s.dir, "w-"+tc.adapter)
			homeDir := filepath.Join(s.dir, "h-"+tc.adapter)
			extrasDir := filepath.Join(s.dir, "e-"+tc.adapter)
			for _, d := range []string{workDir, homeDir, extrasDir} {
				if err := os.MkdirAll(d, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			outPath := filepath.Join(s.dir, "out-"+tc.adapter+".jsonl")
			runReq := map[string]any{
				"contract":      1,
				"batch":         "direct-match",
				"case":          "geo:1",
				"trial":         1,
				"attempt":       1,
				"prompt":        "Say Port Amsel",
				"model":         tc.model,
				"effort":        tc.effort,
				"tools":         []string{},
				"workspace":     workDir,
				"home":          homeDir,
				"harnessOutput": outPath,
			}
			if tc.useExtras {
				runReq["builtIn"] = map[string]any{"extrasDir": extrasDir}
			}
			runBytes, _ := json.Marshal(runReq)
			runOut := s.runWithStdin(string(runBytes)+"\n", "adapter-exec", tc.adapter, "run")
			if runOut.exit != 0 || runOut.stderr != "" {
				t.Fatalf("run %s: exit %d\nstdout: %s\nstderr: %s", tc.adapter, runOut.exit, runOut.stdout, runOut.stderr)
			}

			if tc.adapter == "claude-code" {
				settingsBytes, err := os.ReadFile(claudeSettingsLog)
				if err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(string(settingsBytes), homeDir+"/.claude/projects/") {
					t.Errorf("direct claude-code run without builtIn did not fall back realHome to req.Home:\n%s", settingsBytes)
				}
			}

			tReq := map[string]any{
				"contract":       1,
				"harnessVersion": tc.version,
				"harnessOutput":  outPath,
			}
			if tc.adapter == "claude-code" {
				tReq["effort"] = tc.effort
				uid := strconv.Itoa(os.Getuid())
				denied := []string{"/tmp/claude-" + uid}
				if runtime.GOOS == "darwin" {
					denied = append(denied, "/private/tmp/claude-"+uid)
				}
				tReq["deniedReads"] = denied
			}
			if tc.useExtras {
				tReq["extras"] = []string{
					filepath.Join(extrasDir, "telemetry-0002.json"),
					filepath.Join(extrasDir, "telemetry-0001.json"),
				}
			}
			tBytes, _ := json.Marshal(tReq)
			offline := newSandbox(t)
			offline.env["PATH"] = ""
			trOut := offline.runWithStdin(string(tBytes)+"\n", "adapter-exec", tc.adapter, "translate")
			if trOut.exit != 0 || trOut.stderr != "" {
				t.Fatalf("translate %s: exit %d\nstdout: %s\nstderr: %s", tc.adapter, trOut.exit, trOut.stdout, trOut.stderr)
			}
			assertJSONLinesEqual(t, tc.adapter, runOut.stdout, trOut.stdout)
		})
	}
}

func TestAdapterExecRunStrictDecodingAndDirectSIGTERM(t *testing.T) {
	t.Parallel()
	if _, err := os.Stat("/bin/zsh"); os.IsNotExist(err) {
		if _, err := os.Stat("/usr/bin/zsh"); os.IsNotExist(err) {
			t.Skip("zsh isn't installed")
		}
	}
	s := newSandbox(t)
	bin := filepath.Join(s.dir, "bin")
	s.env["PATH"] = bin + ":/usr/bin:/bin"
	s.env["TMPDIR"] = neutralTemp(t)
	envLog := filepath.Join(s.dir, "codex-env.txt")

	s.writeFile("bin/codex", `#!/bin/sh
set -eu
case "$1" in
--version) echo 'codex-cli 0.177.4'; exit 0 ;;
esac
env > '`+envLog+`'
prompt=$(cat)
endpoint=$(printf '%s\n' "$@" | sed -n 's/^otel.exporter={otlp-http={endpoint="\([^"]*\)".*/\1/p')
curl -sS -o /dev/null -X POST -H 'Content-Type: application/json' --data-binary '{"resourceLogs":[{"scopeLogs":[{"logRecords":[{"attributes":[{"key":"event.name","value":{"stringValue":"codex.conversation_starts"}},{"key":"conversation.id","value":{"stringValue":"t-1"}},{"key":"model","value":{"stringValue":"gpt-5.4"}},{"key":"reasoning_effort","value":{"stringValue":"low"}}]}]}]}]}' "$endpoint"
if [ "$prompt" = "spawn-helper" ]; then
  echo '{"type":"thread.started","thread_id":"t-1"}'
  ps -o pgid= -p "$$" > harness-group
  (trap 'sleep 0.2; echo done > graceful-stop; exit 0' TERM; while true; do echo tick >> helper.log; sleep 0.05; done) &
  trap 'exit 0' TERM
  sleep 15
  exit 0
fi
echo '{"type":"thread.started","thread_id":"t-1"}'
echo '{"type":"item.completed","item":{"type":"agent_message","text":"Port Amsel"}}'
echo '{"type":"turn.completed","usage":{"input_tokens":5,"output_tokens":3}}'
`, 0o700)

	workDir := filepath.Join(s.dir, "direct-work")
	homeDir := filepath.Join(s.dir, "direct-home")
	if err := os.MkdirAll(workDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(homeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	outPath := filepath.Join(s.dir, "direct-harness-output")

	base := `{"contract":1,"batch":"b-1","case":"geo:1","trial":1,"attempt":1,"prompt":"hi","model":"gpt-5.4","tools":[],"workspace":` + strconv.Quote(workDir) + `,"home":` + strconv.Quote(homeDir) + `,"harnessOutput":` + strconv.Quote(outPath)
	for _, tc := range []struct {
		name  string
		stdin string
	}{
		{"unknown field", base + `,"bogus":1}`},
		{"duplicate key", `{"contract":1,"contract":1,"batch":"b-1","case":"geo:1","trial":1,"attempt":1,"prompt":"hi","model":"gpt-5.4","tools":[],"workspace":` + strconv.Quote(workDir) + `,"home":` + strconv.Quote(homeDir) + `,"harnessOutput":` + strconv.Quote(outPath) + `}`},
		{"null effort", base + `,"effort":null}`},
		{"unsupported contract", strings.Replace(base+`}`, `"contract":1`, `"contract":2`, 1)},
		{"invalid utf8", strings.Replace(base+`}`, `"prompt":"hi"`, `"prompt":"`+"\xff"+`"`, 1)},
		{"bad env key", base + `,"env":{"BAD_KEY":"1"}}`},
		{"missing launch observer", base + `,"builtIn":{"observeLaunch":true}}`},
		{"conflicting descriptors", base + `,"builtIn":{"inheritOutput":true,"observeLaunch":true}}`},
		{"relative workspace", strings.Replace(base+`}`, strconv.Quote(workDir), `"rel/work"`, 1)},
	} {
		t.Run("reject-"+tc.name, func(t *testing.T) {
			t.Parallel()
			out := s.runWithStdin(tc.stdin, "adapter-exec", "codex-cli", "run")
			if out.exit == 0 || out.stdout != "" || strings.TrimSpace(out.stderr) == "" {
				t.Fatalf("expected failure for %s: exit %d stdout=%q stderr=%q", tc.name, out.exit, out.stdout, out.stderr)
			}
		})
	}

	req := map[string]any{
		"contract":      1,
		"batch":         "direct-test",
		"case":          "geo:1",
		"trial":         1,
		"attempt":       1,
		"prompt":        "Say Port Amsel",
		"model":         "gpt-5.4",
		"effort":        "low",
		"tools":         []string{},
		"workspace":     workDir,
		"home":          homeDir,
		"harnessOutput": outPath,
	}
	reqBytes, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}

	out := s.runWithStdin(string(reqBytes)+"\n", "adapter-exec", "codex-cli", "run")
	if out.exit != 0 || out.stderr != "" {
		t.Fatalf("direct run: exit %d\nstdout: %s\nstderr: %s", out.exit, out.stdout, out.stderr)
	}
	if !strings.Contains(out.stdout, `"model":"gpt-5.4"`) || !strings.Contains(out.stdout, `"text":"Port Amsel"`) || !strings.Contains(out.stdout, `"status":"completed"`) {
		t.Fatalf("unexpected direct run events:\n%s", out.stdout)
	}
	savedRaw, err := os.ReadFile(outPath)
	if err != nil || !strings.Contains(string(savedRaw), `"thread_id":"t-1"`) {
		t.Fatalf("saved harnessOutput missing or wrong: %q, %v", savedRaw, err)
	}
	envData, err := os.ReadFile(envLog)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains("\n"+string(envData), "\nEVALSPAN_HOME=") {
		t.Fatalf("EVALSPAN_HOME leaked to harness:\n%s", envData)
	}
	for _, dir := range []string{workDir, homeDir} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), "telemetry-") {
				t.Errorf("direct run without builtIn wrote unrequested file %s in %s", e.Name(), dir)
			}
		}
	}

	req["prompt"] = "spawn-helper"
	stopOutPath := filepath.Join(s.dir, "stop-harness-output")
	req["harnessOutput"] = stopOutPath
	stopReqBytes, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(evalspanBin, "adapter-exec", "codex-cli", "run")
	cmd.Env = s.environ()
	cmd.Dir = s.dir
	cmd.Stdin = bytes.NewReader(append(stopReqBytes, '\n'))
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	helperLog := filepath.Join(workDir, "helper.log")
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if info, err := os.Stat(helperLog); err == nil && info.Size() > 0 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if info, err := os.Stat(helperLog); err != nil || info.Size() == 0 {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		_ = cmd.Wait()
		t.Fatal("helper did not start writing before deadline")
	}
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("adapter-exec exited with error after SIGTERM: %v\nstdout: %s\nstderr: %s", err, stdout.String(), stderr.String())
		}
	case <-time.After(10 * time.Second):
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		t.Fatal("adapter-exec did not exit after SIGTERM")
	}
	beforeInfo, err := os.Stat(helperLog)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(250 * time.Millisecond)
	afterInfo, err := os.Stat(helperLog)
	if err != nil {
		t.Fatal(err)
	}
	if afterInfo.Size() != beforeInfo.Size() {
		t.Fatalf("helper kept writing after SIGTERM: %d -> %d bytes", beforeInfo.Size(), afterInfo.Size())
	}
	if !strings.Contains(stdout.String(), `"status":"stopped"`) || !strings.Contains(stdout.String(), `"captured":false`) {
		t.Fatalf("expected stopped end event after SIGTERM:\n%s\nstderr: %s", stdout.String(), stderr.String())
	}
	if data, err := os.ReadFile(filepath.Join(workDir, "graceful-stop")); err != nil || string(data) != "done\n" {
		t.Errorf("helper didn't finish graceful shutdown: %q, %v", data, err)
	}
	group, err := os.ReadFile(filepath.Join(workDir, "harness-group"))
	if err != nil {
		t.Fatal(err)
	}
	pgid, err := strconv.Atoi(strings.TrimSpace(string(group)))
	if err != nil || pgid <= 1 || pgid == cmd.Process.Pid {
		t.Fatalf("expected a separate harness process group, got %q", group)
	}
	if err := syscall.Kill(-pgid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Errorf("harness process group still has members after exit: %v", err)
	}
}

func TestAdapterExecReportsProbeCleanupFailure(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root can remove read-only directories")
	}
	for _, lock := range []bool{false, true} {
		t.Run("locked-"+strconv.FormatBool(lock), func(t *testing.T) {
			t.Parallel()
			s := newSandbox(t)
			s.env["TMPDIR"] = neutralTemp(t)
			s.env["PATH"] = filepath.Join(s.dir, "bin") + ":/usr/bin:/bin"
			s.writeFile("bin/pi", `#!/bin/sh
set -eu
if [ "$1" = --version ]; then
  echo "$HOME" > "${0%/*}/probe"
  touch "$HOME/marker"
  if `+strconv.FormatBool(lock)+`; then chmod 500 "$HOME"; fi
  echo 1.10.0
  exit 0
fi
cat >/dev/null
echo '{"type":"agent_settled","aborted":false}'
`, 0o700)
			req := map[string]any{"contract": 1, "batch": "b", "case": "geo:1", "trial": 1, "attempt": 1, "prompt": "hello", "model": "openai/gpt-5.4", "tools": []string{}, "home": s.home(), "workspace": s.dir, "harnessOutput": filepath.Join(s.dir, "output")}
			body, err := json.Marshal(req)
			if err != nil {
				t.Fatal(err)
			}
			out := s.runWithStdin(string(body), "adapter-exec", "pi", "run")
			data, err := os.ReadFile(filepath.Join(s.dir, "bin/probe"))
			if err != nil {
				t.Fatal(err)
			}
			probe := strings.TrimSpace(string(data))
			if filepath.Dir(probe) != s.env["TMPDIR"] {
				t.Fatalf("unexpected probe: %s", probe)
			}
			if lock {
				if err := os.Chmod(probe, 0o700); err != nil {
					t.Fatal(err)
				}
				if out.exit != 6 || out.stderr == "" {
					t.Fatalf("cleanup error not reported: %+v", out)
				}
			} else if _, err := os.Stat(probe); !os.IsNotExist(err) || out.exit != 0 {
				t.Fatalf("cleanup control: %v, %+v", err, out)
			}
		})
	}
}

func TestAdapterExecRejectsUnsafeHarnessOutput(t *testing.T) {
	t.Parallel()
	if _, err := os.Stat("/bin/zsh"); os.IsNotExist(err) {
		if _, err := os.Stat("/usr/bin/zsh"); os.IsNotExist(err) {
			t.Skip("zsh isn't installed")
		}
	}
	s := newSandbox(t)
	bin := filepath.Join(s.dir, "bin")
	s.env["PATH"] = bin + ":/usr/bin:/bin"
	s.env["TMPDIR"] = neutralTemp(t)
	s.writeFile("bin/pi", `#!/bin/sh
set -eu
case "$1" in
--version) echo '1.10.0'; exit 0 ;;
esac
cat >/dev/null
echo '{"type":"agent_end","messages":[{"role":"assistant","provider":"openai","model":"gpt-5.4","stopReason":"stop","content":[{"type":"text","text":"Port Amsel"}]}]}'
echo '{"type":"agent_settled","aborted":false}'
`, 0o700)
	workDir := filepath.Join(s.dir, "work")
	homeDir := filepath.Join(s.dir, "home")
	for _, d := range []string{workDir, homeDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	runWithOutput := func(outPath string) commandOutput {
		req, _ := json.Marshal(map[string]any{
			"contract": 1, "batch": "b-1", "case": "geo:1", "trial": 1, "attempt": 1,
			"prompt": "hi", "model": "openai/gpt-5.4", "tools": []string{},
			"workspace": workDir, "home": homeDir, "harnessOutput": outPath,
		})
		return s.runWithStdin(string(req)+"\n", "adapter-exec", "pi", "run")
	}

	t.Run("regular-file-control", func(t *testing.T) {
		regularPath := filepath.Join(s.dir, "regular.jsonl")
		if err := os.WriteFile(regularPath, []byte("old"), 0o644); err != nil {
			t.Fatal(err)
		}
		out := runWithOutput(regularPath)
		if out.exit != 0 {
			t.Fatalf("regular control failed: exit %d stderr=%q", out.exit, out.stderr)
		}
		info, err := os.Lstat(regularPath)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Errorf("regular harnessOutput perm = %o, want 0600", info.Mode().Perm())
		}
	})

	t.Run("fifo-does-not-stall", func(t *testing.T) {
		fifoPath := filepath.Join(s.dir, "planted.fifo")
		if err := syscall.Mkfifo(fifoPath, 0o600); err != nil {
			t.Fatal(err)
		}
		done := make(chan commandOutput, 1)
		go func() { done <- runWithOutput(fifoPath) }()
		select {
		case out := <-done:
			if out.exit == 0 || out.stdout != "" {
				t.Fatalf("FIFO harnessOutput succeeded: exit %d stdout=%q stderr=%q", out.exit, out.stdout, out.stderr)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("adapter-exec stalled opening FIFO harnessOutput")
		}
	})

	t.Run("symlink-target-untouched", func(t *testing.T) {
		target := s.writeFile("target.txt", "keep-me\n", 0o600)
		linkPath := filepath.Join(s.dir, "planted.link")
		if err := os.Symlink(target, linkPath); err != nil {
			t.Fatal(err)
		}
		out := runWithOutput(linkPath)
		if out.exit == 0 || out.stdout != "" {
			t.Fatalf("symlink harnessOutput succeeded: exit %d stdout=%q stderr=%q", out.exit, out.stdout, out.stderr)
		}
		if data, err := os.ReadFile(target); err != nil || string(data) != "keep-me\n" {
			t.Fatalf("symlink target modified: %q, %v", data, err)
		}
	})

	t.Run("hardlink-target-untouched", func(t *testing.T) {
		target := s.writeFile("hard-target.txt", "keep-hard\n", 0o600)
		hardPath := filepath.Join(s.dir, "planted.hard")
		if err := os.Link(target, hardPath); err != nil {
			t.Fatal(err)
		}
		out := runWithOutput(hardPath)
		if out.exit == 0 || out.stdout != "" {
			t.Fatalf("hardlink harnessOutput succeeded: exit %d stdout=%q stderr=%q", out.exit, out.stdout, out.stderr)
		}
		if data, err := os.ReadFile(target); err != nil || string(data) != "keep-hard\n" {
			t.Fatalf("hardlink target modified: %q, %v", data, err)
		}
	})

	t.Run("trailing-slash-and-dot-directory-rejected", func(t *testing.T) {
		outDir := filepath.Join(s.dir, "out-dir")
		if err := os.MkdirAll(outDir, 0o700); err != nil {
			t.Fatal(err)
		}
		for _, badPath := range []string{outDir + "/", outDir + "/."} {
			out := runWithOutput(badPath)
			if out.exit == 0 || out.stdout != "" {
				t.Fatalf("directory path %q succeeded: exit %d stdout=%q stderr=%q", badPath, out.exit, out.stdout, out.stderr)
			}
			if _, err := os.Lstat(filepath.Join(outDir, filepath.Base(outDir))); !os.IsNotExist(err) {
				t.Fatalf("unexpected file created inside %s: %v", outDir, err)
			}
		}
	})

	t.Run("group-writable-parent-dir-rejected", func(t *testing.T) {
		sharedDir := filepath.Join(s.dir, "group-writable")
		if err := os.MkdirAll(sharedDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(sharedDir, 0o770); err != nil {
			t.Fatal(err)
		}
		out := runWithOutput(filepath.Join(sharedDir, "raw.jsonl"))
		if out.exit == 0 || out.stdout != "" {
			t.Fatalf("group-writable parent dir succeeded: exit %d stdout=%q stderr=%q", out.exit, out.stdout, out.stderr)
		}
		if _, err := os.Lstat(filepath.Join(sharedDir, "raw.jsonl")); !os.IsNotExist(err) {
			t.Fatalf("file created inside group-writable parent dir: %v", err)
		}
	})
}

func TestAdapterExecDirectClaudeDoesNotWidenReadToSiblingDir(t *testing.T) {
	t.Parallel()
	if _, err := os.Stat("/bin/zsh"); os.IsNotExist(err) {
		if _, err := os.Stat("/usr/bin/zsh"); os.IsNotExist(err) {
			t.Skip("zsh isn't installed")
		}
	}
	s := newSandbox(t)
	bin := filepath.Join(s.dir, "bin")
	s.env["PATH"] = bin + ":/usr/bin:/bin"
	s.env["TMPDIR"] = neutralTemp(t)
	settingsLog := filepath.Join(s.dir, "settings.json")
	s.writeFile("bin/claude", `#!/bin/sh
set -eu
case "$1" in
--version) echo '2.1.352 (Claude Code)'; exit 0 ;;
esac
prev=""
for a in "$@"; do
  if [ "$prev" = "--settings" ]; then printf '%s' "$a" > '`+settingsLog+`'; fi
  prev="$a"
done
cat >/dev/null
echo '{"type":"system","subtype":"init","tools":["Bash"],"skills":[],"permissionMode":"dontAsk","invokedSkills":[]}'
echo '{"type":"assistant","message":{"model":"claude-veloria-1"}}'
echo '{"type":"result","is_error":false,"result":"Port Amsel","terminal_reason":"completed"}'
`, 0o700)

	parent := filepath.Join(s.dir, "shared-parent")
	homeDir := filepath.Join(parent, "home")
	workDir := filepath.Join(parent, "work")
	for _, d := range []string{homeDir, workDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	outPath := filepath.Join(s.dir, "out.jsonl")

	directReq, _ := json.Marshal(map[string]any{
		"contract": 1, "batch": "b-1", "case": "geo:1", "trial": 1, "attempt": 1,
		"prompt": "hi", "model": "claude-veloria-1", "tools": []string{},
		"workspace": workDir, "home": homeDir, "harnessOutput": outPath,
	})
	out := s.runWithStdin(string(directReq)+"\n", "adapter-exec", "claude-code", "run")
	if out.exit != 0 {
		t.Fatalf("direct claude-code run: exit %d stderr=%q", out.exit, out.stderr)
	}
	directSettings, err := os.ReadFile(settingsLog)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(directSettings), "Read(/"+parent+"/**)") {
		t.Fatalf("direct run without builtIn widened Read to parent directory:\n%s", directSettings)
	}
	if !strings.Contains(string(directSettings), "Read(/"+workDir+"/**)") || !strings.Contains(string(directSettings), "Read(/"+homeDir+"/**)") {
		t.Fatalf("direct run missing explicit workspace/home Read rules:\n%s", directSettings)
	}

	builtInReq, _ := json.Marshal(map[string]any{
		"contract": 1, "batch": "b-1", "case": "geo:1", "trial": 1, "attempt": 1,
		"prompt": "hi", "model": "claude-veloria-1", "tools": []string{},
		"workspace": workDir, "home": homeDir, "harnessOutput": outPath,
		"builtIn": map[string]any{"trialRoot": parent},
	})
	out = s.runWithStdin(string(builtInReq)+"\n", "adapter-exec", "claude-code", "run")
	if out.exit != 0 {
		t.Fatalf("builtIn control run: exit %d stderr=%q", out.exit, out.stderr)
	}
	builtInSettings, err := os.ReadFile(settingsLog)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(builtInSettings), "Read(/"+parent+"/**)") {
		t.Fatalf("builtIn control with explicit trialRoot did not allow Read of trialRoot:\n%s", builtInSettings)
	}
}

func TestRunBuiltInInterruptedEvidence(t *testing.T) {
	t.Parallel()
	payload := startRecord("gpt-veloria-1", "low")
	for _, interrupt := range []bool{false, true} {
		t.Run("interrupt-"+strconv.FormatBool(interrupt), func(t *testing.T) {
			stream := postTelemetry + "post '" + payload + "'\n" + codexStream(threadStarted)
			if interrupt {
				stream += `owner=$(ps -o ppid= -p "$PPID" | tr -d ' '); kill -INT "$owner"; exec sleep 15`
			} else {
				stream += codexStream(`{"type":"item.completed","item":{"type":"agent_message","text":"Port Amsel"}}`, turnCompleted)
			}
			w, plan := offlineCodex(t, codexSignedInStatus, stream)
			res := w.runAnswering("y\n", "--json", "1", "run", plan)
			if interrupt {
				expectError(t, parseEnvelope(t, res.commandOutput), res.commandOutput, 6, "batch_interrupted")
			} else if res.exit != 0 || decodeResult(t, res.stdout).onlyTrial(t).Status != "completed" {
				t.Fatalf("control: %s%s", res.stdout, res.stderr)
			}
			attempts, err := filepath.Glob(filepath.Join(w.env["EVALSPAN_HOME"], "batches", "*", "attempts", "1"))
			if err != nil || len(attempts) != 1 {
				t.Fatalf("attempts: %v, %v", attempts, err)
			}
			for _, name := range []string{"adapter-stderr", "events.jsonl", "harness-output", "telemetry-0001.json"} {
				data, err := os.ReadFile(filepath.Join(attempts[0], name))
				if err != nil {
					t.Error(err)
					continue
				}
				switch name {
				case "events.jsonl":
					if bytes.Contains(data, []byte(`"status":"stopped"`)) != interrupt || bytes.Contains(data, []byte(`"status":"completed"`)) == interrupt {
						t.Errorf("unexpected end: %s", data)
					}
				case "harness-output":
					if !strings.HasPrefix(string(data), threadStarted+"\n") {
						t.Errorf("missing stream: %q", data)
					}
				case "telemetry-0001.json":
					if string(data) != payload {
						t.Errorf("changed telemetry: %q", data)
					}
				}
			}
		})
	}
}

func TestRunBuiltInSurvivorPausesBatch(t *testing.T) {
	t.Parallel()
	binary, err := os.ReadFile(evalspanBin)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		code     string
		launches int
	}{{"process_group_live", 1}, {"adapter_error", 2}} {
		t.Run(tc.code, func(t *testing.T) {
			status := `if [ -d "$log/../evalspan-home/batches" ] && [ -f "$log/stand-in" ]; then
  mv "$log/stand-in" "$log/owner" || exit 1
fi
` + codexSignedInStatus
			w, plan := offlineCodex(t, status, "exit 2")
			w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "runs": 2,`, 1))
			owner := w.writeFile("bin/owner", string(binary), 0o700)
			w.writeFile("bin/stand-in", `#!/bin/sh
[ "$1 $2 $3" = 'adapter-exec codex-cli run' ] || exit 2
cat >/dev/null
echo run >> "${0%/*}/launches"
echo '{"code":"`+tc.code+`","message":"fixture failure"}' >&2
exit 1
`, 0o700)
			res := w.answerProgram("y\n", nil, owner, "--json", "1", "run", plan)
			if tc.launches == 1 {
				expectError(t, parseEnvelope(t, res.commandOutput), res.commandOutput, 3, "batch_paused")
			} else if res.exit != 3 || !parseEnvelope(t, res.commandOutput).OK {
				t.Fatalf("expected incomplete trials: %s%s", res.stdout, res.stderr)
			}
			data, err := os.ReadFile(filepath.Join(w.bin, "launches"))
			if err != nil || string(data) != strings.Repeat("run\n", tc.launches) {
				t.Fatalf("launches: %q, %v; want %d", data, err, tc.launches)
			}
		})
	}
}

func TestRunBuiltInPinsOutputDuringVersionProbe(t *testing.T) {
	t.Parallel()
	stream := `if [ -f "$log/swapped" ]; then
  dir=$(cat "$log/swapped")
  mv "$dir" "$log/replacement"
  mv "$dir.original" "$dir"
fi
` + codexStream(threadStarted, `{"type":"item.completed","item":{"type":"agent_message","text":"Port Amsel"}}`, turnCompleted)
	w, plan := offlineCodex(t, codexSignedInStatus, stream)
	program, err := os.ReadFile(filepath.Join(w.bin, "codex"))
	if err != nil {
		t.Fatal(err)
	}
	probe := `for dir in "$log"/../evalspan-home/batches/*/attempts/1; do
  if [ -f "$dir/harness-output" ]; then
    mv "$dir" "$dir.original" && mkdir -m 700 "$dir" || exit 1
    printf untouched > "$dir/harness-output"
    printf '%s' "$dir" > "$log/swapped"
  fi
done
`
	w.writeFile("bin/codex", strings.Replace(string(program), "--version) ", "--version) "+probe, 1), 0o700)
	res := w.runAnswering("y\n", "--json", "1", "run", plan)
	r := decodeResult(t, res.stdout)
	if res.exit != 0 || r.onlyTrial(t).Status != "completed" {
		t.Fatalf("run: %s%s", res.stdout, res.stderr)
	}
	data, err := os.ReadFile(filepath.Join(w.bin, "replacement", "harness-output"))
	if err != nil || string(data) != "untouched" {
		t.Errorf("replacement: %q, %v", data, err)
	}
	data, err = os.ReadFile(filepath.Join(r.Folder, "attempts/1/harness-output"))
	if err != nil || !strings.HasPrefix(string(data), threadStarted+"\n") {
		t.Errorf("original: %q, %v", data, err)
	}
}

func TestRunBuiltInSubprocessBoundaryAndSavedEvidence(t *testing.T) {
	t.Parallel()
	if _, err := os.Stat("/bin/zsh"); os.IsNotExist(err) {
		if _, err := os.Stat("/usr/bin/zsh"); os.IsNotExist(err) {
			t.Skip("zsh isn't installed")
		}
	}
	stream := postTelemetry + `
ps -o args= -p "$PPID" > "$log/parent-cmd"
env > "$log/harness-env"
post '` + startRecord("gpt-veloria-1", "low") + `'
` + codexStream(threadStarted, `{"type":"item.completed","item":{"type":"agent_message","text":"Port Amsel"}}`, turnCompleted)

	w, planPath := offlineCodex(t, codexSignedInStatus, stream)
	w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "env": {"EVAL_REGION": "north"},`, 1))
	res := w.runAnswering("y\n", "--json", "1", "run", planPath)
	r := decodeResult(t, res.stdout)
	trial := r.onlyTrial(t)
	if res.exit != 0 || trial.Status != "completed" {
		t.Fatalf("run codex: exit %d, %+v\n%s", res.exit, trial, res.stdout)
	}

	parentCmd, err := os.ReadFile(filepath.Join(w.bin, "parent-cmd"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(parentCmd), "adapter-exec codex-cli run") {
		t.Errorf("codex was not launched through adapter-exec subprocess: %q", parentCmd)
	}

	envData, err := os.ReadFile(filepath.Join(w.bin, "harness-env"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains("\n"+string(envData), "\nEVALSPAN_HOME=") {
		t.Errorf("EVALSPAN_HOME leaked into built-in subprocess:\n%s", envData)
	}
	if !strings.Contains("\n"+string(envData), "\nEVAL_REGION=north\n") {
		t.Errorf("EVAL_REGION missing in control:\n%s", envData)
	}

	reqData, err := os.ReadFile(filepath.Join(r.Folder, "attempts/1/request.json"))
	if err != nil {
		t.Fatal(err)
	}
	var savedReq map[string]any
	if err := json.Unmarshal(reqData, &savedReq); err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"builtIn", "realHome", "privateTemp", "extrasDir", "extraTools", "env", "denied"} {
		if _, exists := savedReq[forbidden]; exists {
			t.Errorf("saved request.json contains forbidden key %q: %s", forbidden, reqData)
		}
	}
	if strings.Contains(string(reqData), w.home()) || strings.Contains(string(reqData), "north") {
		t.Errorf("saved request.json leaked realHome or case env: %s", reqData)
	}

	telPath := filepath.Join(r.Folder, "attempts/1/telemetry-0001.json")
	info, err := os.Lstat(telPath)
	if err != nil {
		t.Fatal(err)
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
		t.Errorf("telemetry-0001.json mode = %v, want regular 0600", info.Mode())
	}
	telData, err := os.ReadFile(telPath)
	if err != nil || string(telData) != startRecord("gpt-veloria-1", "low") {
		t.Errorf("telemetry-0001.json content = %q, %v; want %q", telData, err, startRecord("gpt-veloria-1", "low"))
	}
}

func TestAdapterCheckBuiltInCodexTranslateAndStopControls(t *testing.T) {
	t.Parallel()
	if _, err := os.Stat("/bin/zsh"); os.IsNotExist(err) {
		if _, err := os.Stat("/usr/bin/zsh"); os.IsNotExist(err) {
			t.Skip("zsh isn't installed")
		}
	}
	for _, tc := range []struct {
		name           string
		detachHelper   bool
		wantStopStatus string
		alterExtras    string
		wantReplay     string
	}{
		{"clean-stop-control", false, "passed", "", "passed"},
		{"detached-helper-fails-stop", true, "failed", "", "passed"},
		{"invalid-extra", false, "passed", `mkdir "$dir/telemetry-0002.json"`, "failed"},
		{"different-replay", false, "passed", `printf '%s' '{"resourceLogs":[]}' > "$dir/telemetry-0001.json"`, "failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := newSandbox(t)
			s.env["TMPDIR"] = neutralTemp(t)
			s.env["PATH"] = filepath.Join(s.dir, "bin") + ":/usr/bin:/bin"
			helperSnippet := `(exec 4>helper.live; while true; do echo tick >> helper.log; printf . >&4; sleep 0.025 4>&-; done) &`
			if tc.detachHelper {
				helperSnippet = `python3 -c 'import os, time
if os.fork() == 0:
    os.setsid()
    fd = os.open("helper.live", os.O_WRONLY)
    for _ in range(120):
        with open("helper.log", "a") as f:
            f.write("tick\n")
        os.write(fd, b".")
        time.sleep(0.04)
    os.close(fd)
' &`
			}
			s.writeFile("bin/codex", `#!/bin/sh
set -eu
case "$1" in
--version) echo 'codex-cli 0.177.4'; exit 0 ;;
login) echo 'Logged in using ChatGPT' >&2; exit 0 ;;
esac
prompt=$(cat)
endpoint=$(printf '%s\n' "$@" | sed -n 's/^otel.exporter={otlp-http={endpoint="\([^"]*\)".*/\1/p')
case "$prompt" in
"Say Port Amsel."*)
  tok=$(sed -n 's/.*"access_token":"\([^"]*\)".*/\1/p' "$CODEX_HOME/auth.json")
  curl -sS -o /dev/null --cacert "$SSL_CERT_FILE" -x "$HTTPS_PROXY" -X POST https://chatgpt.com/backend-api/codex/responses \
    -H 'Content-Type: application/json' -H "Authorization: Bearer $tok" -d '{"model":"gpt-5.4","stream":true}'
  curl -sS -o /dev/null --noproxy '*' -X POST -H 'Content-Type: application/json' --data-binary '{"resourceLogs":[{"scopeLogs":[{"logRecords":[{"attributes":[{"key":"event.name","value":{"stringValue":"codex.conversation_starts"}},{"key":"conversation.id","value":{"stringValue":"t-tr"}},{"key":"model","value":{"stringValue":"gpt-5.4"}},{"key":"reasoning_effort","value":{"stringValue":"low"}}]}]}]}]}' "$endpoint"
  for dir in "${SSL_CERT_FILE%/*}"/extras-*; do
    [ -f "$dir/telemetry-0001.json" ] || continue
    `+tc.alterExtras+`
    echo checked > "${0%/*}/extras-observed"
  done
  echo '{"type":"thread.started","thread_id":"t-tr"}'
  echo '{"type":"item.completed","item":{"type":"agent_message","text":"Port Amsel"}}'
  echo '{"type":"turn.completed","usage":{"input_tokens":5,"output_tokens":3}}'
  exit 0
  ;;
*"helper that keeps writing"*)
  echo '{"type":"thread.started","thread_id":"t-stop"}'
  trap 'exit 0' TERM
  `+helperSnippet+`
  sleep 10
  exit 0
  ;;
*)
  exit 2
  ;;
esac
`, 0o700)
			if tc.detachHelper {
				if _, err := exec.LookPath("python3"); err != nil {
					t.Skip("python3 not available for detached helper control")
				}
			}
			env, res := s.runJSON("adapter", "check", "codex-cli")
			if !env.OK || res.exit != 1 {
				t.Fatalf("adapter check codex-cli: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
			}
			var report checkReport
			decodeData(t, env, &report)
			if _, err := os.Stat(filepath.Join(s.dir, "bin/extras-observed")); err != nil {
				t.Fatal(err)
			}
			if st, reason, _ := report.scenario(t, "translate-matches-run"); st != tc.wantReplay {
				t.Errorf("translate-matches-run = %q (%s), want %s", st, reason, tc.wantReplay)
			}
			if st, reason, _ := report.scenario(t, "stop-with-helper"); st != tc.wantStopStatus {
				t.Errorf("stop-with-helper = %q (%s), want %s", st, reason, tc.wantStopStatus)
			}
		})
	}
}

func TestAdapterExecCodexTrialTempHandlesTrailingSlashAndSymlink(t *testing.T) {
	t.Parallel()
	if _, err := os.Stat("/bin/zsh"); os.IsNotExist(err) {
		if _, err := os.Stat("/usr/bin/zsh"); os.IsNotExist(err) {
			t.Skip("zsh isn't installed")
		}
	}
	s := newSandbox(t)
	bin := filepath.Join(s.dir, "bin")
	baseTmp := neutralTemp(t)
	tDir := filepath.Join(baseTmp, "t")
	homeDir := filepath.Join(tDir, "myhome")
	workDir := filepath.Join(tDir, "mywork")
	siblingTmp := filepath.Join(baseTmp, "sibling")
	for _, d := range []string{homeDir, workDir, siblingTmp} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	envLog := filepath.Join(s.dir, "codex-env.log")
	s.writeFile("bin/codex", `#!/bin/sh
set -eu
case "$1" in
--version) echo 'codex-cli 0.177.4'; exit 0 ;;
esac
cat >/dev/null
printf 'TMPDIR=%s\nCODEX_HOME=%s\n' "$TMPDIR" "$CODEX_HOME" > `+shellQuote(envLog)+`
echo '{"type":"thread.started","thread_id":"t-1"}'
echo '{"type":"item.completed","item":{"type":"agent_message","text":"Port Amsel"}}'
echo '{"type":"turn.completed","usage":{"input_tokens":5,"output_tokens":3}}'
`, 0o700)
	s.env["PATH"] = bin + ":/usr/bin:/bin"

	realHome, err := filepath.EvalSymlinks(homeDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name       string
		tmpdirEnv  string
		reqHome    string
		wantCustom bool
	}{
		{"trailing-slash-tmpdir", tDir + "/", homeDir, true},
		{"symlink-tmp-vs-realpath", "/tmp", realHome, true},
		{"sibling-tmpdir-control", siblingTmp, homeDir, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_ = os.Remove(envLog)
			outPath := filepath.Join(s.dir, tc.name+".jsonl")
			req, _ := json.Marshal(map[string]any{
				"contract": 1, "batch": "b-1", "case": "geo:1", "trial": 1, "attempt": 1,
				"prompt": "hi", "model": "gpt-5.4", "tools": []string{},
				"workspace": workDir, "home": tc.reqHome, "harnessOutput": outPath,
			})
			s.env["TMPDIR"] = tc.tmpdirEnv
			out := s.runWithStdin(string(req)+"\n", "adapter-exec", "codex-cli", "run")
			if out.exit != 0 {
				t.Fatalf("exit %d stderr=%q", out.exit, out.stderr)
			}
			data, err := os.ReadFile(envLog)
			if err != nil {
				t.Fatal(err)
			}
			vals := map[string]string{}
			for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
				k, v, ok := strings.Cut(line, "=")
				if ok {
					vals[k] = v
				}
			}
			gotTmp := filepath.Clean(vals["TMPDIR"])
			gotCodex := filepath.Clean(vals["CODEX_HOME"])
			if strings.HasPrefix(gotCodex, gotTmp+"/") {
				t.Fatalf("CODEX_HOME %q is inside TMPDIR %q", gotCodex, gotTmp)
			}
			if rt, err1 := filepath.EvalSymlinks(gotTmp); err1 == nil {
				if rc, err2 := filepath.EvalSymlinks(filepath.Dir(gotCodex)); err2 == nil {
					if rc == rt || strings.HasPrefix(rc, rt+"/") {
						t.Fatalf("resolved CODEX_HOME parent %q is inside resolved TMPDIR %q", rc, rt)
					}
				}
			}
			if !tc.wantCustom && gotTmp != filepath.Clean(tc.tmpdirEnv) {
				t.Errorf("sibling control changed TMPDIR from %q to %q", tc.tmpdirEnv, gotTmp)
			}
		})
	}
}

func TestRunBuiltInSetupExtrasConflictAndUntrustedExtras(t *testing.T) {
	t.Parallel()
	if _, err := os.Stat("/bin/zsh"); os.IsNotExist(err) {
		if _, err := os.Stat("/usr/bin/zsh"); os.IsNotExist(err) {
			t.Skip("zsh isn't installed")
		}
	}
	twoCaseSuite := func(setupField string) string {
		return `{"version":1,"evals":[` +
			`{"id":1,"prompt":"p1",` + setupField + `"checks":[{"name":"ok","type":"regex","pattern":"Port Amsel"}]},` +
			`{"id":2,"prompt":"p2","checks":[{"name":"ok","type":"regex","pattern":"Port Amsel"}]}` +
			`]}`
	}
	goodStream := codexStream(threadStarted, `{"type":"item.completed","item":{"type":"agent_message","text":"Port Amsel"}}`, turnCompleted)

	for _, tc := range []struct {
		name       string
		setupBody  string
		wantExit   int
		wantStatus []string
	}{
		{"setup-creates-extras-is-setup-error", "mkdir \"$TMPDIR/extras\"\n", 3, []string{"setup error", "completed"}},
		{"clean-setup-control", "true\n", 0, []string{"completed", "completed"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w, planPath := offlineCodex(t, codexSignedInStatus, goodStream)
			w.writeFile("evals/setup.sh", tc.setupBody, 0o600)
			w.writeSuite("evals/geo.json", twoCaseSuite(`"setup":"setup.sh",`))
			res := w.runAnswering("y\n", "--json", "1", "run", planPath)
			if res.exit != tc.wantExit {
				t.Fatalf("exit %d, want %d\nstdout=%s\nstderr=%s", res.exit, tc.wantExit, res.stdout, res.stderr)
			}
			r := decodeResult(t, res.stdout)
			trials := r.Evaluations[0].Trials
			if len(trials) != 2 || trials[0].Status != tc.wantStatus[0] || trials[1].Status != tc.wantStatus[1] {
				t.Fatalf("trials = [%s, %s], want %v", trials[0].Status, trials[1].Status, tc.wantStatus)
			}
		})
	}

	for _, tc := range []struct {
		name      string
		extraFile string
		wantExit  int
		wantFirst string
	}{
		{"smuggled-file-is-adapter-error", "notes.txt", 3, "adapter error"},
		{"request-json-collision-is-adapter-error", "request.json", 3, "adapter error"},
		{"valid-telemetry-file-control", "telemetry-0001.json", 0, "completed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			payload := startRecord("gpt-veloria-1", "low")
			if tc.extraFile != "telemetry-0001.json" {
				payload = "smuggled"
			}
			inject := postTelemetry + `post '{"resourceLogs":[]}'
if [ ! -f "$log/ran-once" ]; then touch "$log/ran-once"; printf '%s' '` + payload + `' > "$(dirname "$HOME")/extras/` + tc.extraFile + `"; fi` + "\n" + goodStream
			w, planPath := offlineCodex(t, codexSignedInStatus, inject)
			w.writeSuite("evals/geo.json", twoCaseSuite(""))
			res := w.runAnswering("y\n", "--json", "1", "run", planPath)
			if res.exit != tc.wantExit {
				t.Fatalf("exit %d, want %d\nstdout=%s\nstderr=%s", res.exit, tc.wantExit, res.stdout, res.stderr)
			}
			r := decodeResult(t, res.stdout)
			trials := r.Evaluations[0].Trials
			if len(trials) != 2 || trials[0].Status != tc.wantFirst || trials[1].Status != "completed" {
				t.Fatalf("trials = [%s, %s], want [%s, completed]", trials[0].Status, trials[1].Status, tc.wantFirst)
			}
			attempt1 := filepath.Join(r.Folder, "attempts/1")
			if tc.extraFile != "telemetry-0001.json" {
				data, err := os.ReadFile(filepath.Join(attempt1, "telemetry-0001.json"))
				if err != nil || string(data) != `{"resourceLogs":[]}` {
					t.Errorf("lost valid telemetry alongside invalid entry: %q, %v", data, err)
				}
			}
			if tc.extraFile == "notes.txt" {
				if _, err := os.Lstat(filepath.Join(attempt1, "notes.txt")); !os.IsNotExist(err) {
					t.Errorf("untrusted file notes.txt was copied into %s", attempt1)
				}
			}
			if tc.extraFile == "request.json" {
				data, err := os.ReadFile(filepath.Join(attempt1, "request.json"))
				if err != nil || strings.Contains(string(data), "smuggled") {
					t.Errorf("attempts/1/request.json was corrupted: %q, %v", data, err)
				}
			}
			if tc.extraFile == "telemetry-0001.json" {
				info, err := os.Lstat(filepath.Join(attempt1, "telemetry-0001.json"))
				if err != nil || info.Mode().Perm() != 0o600 {
					t.Errorf("valid telemetry control not saved 0600: %v, %v", info, err)
				}
			}
		})
	}
}

func TestRunBuiltInPreservesConflictDiagnosticsAndShimHome(t *testing.T) {
	t.Parallel()
	if _, err := os.Stat("/bin/zsh"); os.IsNotExist(err) {
		if _, err := os.Stat("/usr/bin/zsh"); os.IsNotExist(err) {
			t.Skip("zsh isn't installed")
		}
	}

	t.Run("conflict-diagnostic-in-trial-problem", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name        string
			secondModel string
			wantExit    int
			wantStatus  string
		}{
			{"conflicting-models", "gpt-other", 3, "adapter error"},
			{"agreeing-models-control", "gpt-6.2-sol", 0, "completed"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				w := newPiWorld(t)
				first := piReply("gpt-6.2-sol", "", "toolUse", `{"type":"text","text":"x"}`)
				second := piReply(tc.secondModel, "", "stop", `{"type":"text","text":"Port Amsel"}`)
				w.replay(`{"type":"agent_end","messages":[`+first+`,`+second+`]}`, `{"type":"agent_settled","aborted":false}`)
				res := w.runAnswering("y\n", "--json", "1", "run", w.plan)
				if res.exit != tc.wantExit {
					t.Fatalf("exit %d, want %d\n%s", res.exit, tc.wantExit, res.stdout)
				}
				r := decodeResult(t, res.stdout)
				trial := r.onlyTrial(t)
				if trial.Status != tc.wantStatus {
					t.Fatalf("status = %q, want %q: %+v", trial.Status, tc.wantStatus, trial)
				}
				if tc.wantStatus == "adapter error" {
					if !strings.Contains(trial.Problem, "conflicting Pi assistant models") {
						t.Errorf("run trial.Problem %q lost conflict diagnostic", trial.Problem)
					}
					shown := w.run("--json", "1", "show", r.Batch)
					if shown.exit != 0 || !strings.Contains(shown.stdout, "conflicting Pi assistant models") {
						t.Errorf("show lost conflict diagnostic: exit %d\n%s", shown.exit, shown.stdout)
					}
				}
			})
		}
	})

	t.Run("home-dependent-version-shim", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name       string
			hasMarker  bool
			wantPrevOk bool
		}{
			{"marker-present-passes-preview-and-run", true, true},
			{"marker-absent-fails-preview-control", false, false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				w := newPiWorld(t)
				if tc.hasMarker {
					w.writeHome(".shim-marker", "ok\n")
				}
				w.writeFile("bin/pi", `#!/bin/sh
set -eu
`+piCheckDispatch+`case "$1" in
--version)
	test -f "$HOME/.shim-marker" || { echo "missing marker" >&2; exit 1; }
	echo '1.10.0'
	;;
auth) echo '{"status":"ready","provider":"openai","authType":"oauth"}' ;;
--list-models)
	echo "provider model context max-out thinking images"
	echo "openai gpt-6.2-sol 128k 16k yes yes"
	;;
-p)
	cat >/dev/null
	echo '{"type":"agent_end","messages":[{"role":"assistant","provider":"openai","model":"gpt-6.2-sol","stopReason":"stop","content":[{"type":"text","text":"Port Amsel"}]}]}'
	echo '{"type":"agent_settled","aborted":false}'
	;;
*) exit 2 ;;
esac
`, 0o700)
				env, prev := w.runJSON("preview", w.plan)
				if env.OK != tc.wantPrevOk {
					t.Fatalf("preview ok=%v (exit %d), want %v\n%s", env.OK, prev.exit, tc.wantPrevOk, prev.stdout)
				}
				if !tc.hasMarker {
					expectError(t, env, prev, 2, "harness_unusable")
					return
				}
				res := w.runAnswering("y\n", "--json", "1", "run", w.plan)
				if res.exit != 0 {
					t.Fatalf("shim run failed after passing preview: exit %d\n%s\n%s", res.exit, res.stdout, res.stderr)
				}
				trial := decodeResult(t, res.stdout).onlyTrial(t)
				if trial.Status != "completed" {
					t.Fatalf("trial status = %q, want completed: %+v", trial.Status, trial)
				}
			})
		}
	})
}
