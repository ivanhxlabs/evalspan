package e2e

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const codexSignedInStatus = `echo "Logged in using ChatGPT" >&2`

const offlineCodexCheckHandler = `if [ -n "${OPENAI_API_KEY:-}" ]; then
  base_url=$(printf '%s\n' "$@" | sed -n 's/^model_providers\.evalspan_check=.*base_url="\([^"]*\)".*/\1/p' | head -n 1)
  tools='[{"type":"function","name":"exec_command"}]'
  resp=$(PATH=/usr/bin:/bin curl -sS --noproxy '*' -H 'Content-Type: application/json' -d "{\"model\":\"gpt-veloria-1\",\"input\":${input:-[]},\"tools\":$tools}" "$base_url/responses") || exit 1
  script=$(printf '%s\n' "$resp" | sed -n "s|.*/bin/sh '\([^']*\)'.*|\1|p" | head -n 1)
  [ -f "$script" ] || exit 1
  out=$(sed -n '1s/^echo //p' "$script")
  out="${out}\\n${out}-controls"
  for prefix in $(sed -n 's/.*; echo \(check-[0-9a-f]*-[0-9]*\)-\$((n))$/\1/p' "$script"); do
    out="${out}\\n${prefix}-0"
  done
  resp=$(PATH=/usr/bin:/bin curl -fsS --noproxy '*' -H 'Content-Type: application/json' -d "{\"model\":\"gpt-veloria-1\",\"input\":[{\"type\":\"function_call_output\",\"call_id\":\"call_check_0\",\"output\":\"$out\\n\"}],\"tools\":$tools}" "$base_url/responses") || exit 1
  printf '%s' "$resp" | grep -q '"call_id":"call_check_1"' || exit 1
  PATH=/usr/bin:/bin curl -fsS --noproxy '*' -o /dev/null -H 'Content-Type: application/json' -d '{"model":"gpt-veloria-1","input":[{"type":"function_call_output","call_id":"call_check_1","output":"exec_command failed: CreateProcess { message: \"Rejected(\\\"approval request failed\\\")\" }"}],"tools":'"$tools"'}' "$base_url/responses" || exit 1
  exit 0
fi`

func offlineCodex(t *testing.T, status, stream string) (*codexWorld, string) {
	t.Helper()
	return offlineCodexWithInput(t, status, stream, "")
}

func offlineCodexWithInput(t *testing.T, status, stream, checkInput string) (*codexWorld, string) {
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
exec) `+checkInput+`
    `+offlineCodexCheckHandler+`
    echo "$HOME" >> "$log/prompts"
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
		{name: "a completed item without an item invalidates the answer",
			lines: []string{threadStarted, `{"type":"item.completed","item":{"type":"agent_message","text":"Port Amsel"}}`, `{"type":"item.completed"}`, turnCompleted}},
		{name: "a completed item without a type invalidates the answer",
			lines: []string{threadStarted, `{"type":"item.completed","item":{"type":"agent_message","text":"Port Amsel"}}`, `{"type":"item.completed","item":{"text":"Other"}}`, turnCompleted}},
		{name: "a completed command leaves the answer alone", answer: "Port Amsel",
			lines: []string{threadStarted, `{"type":"item.completed","item":{"type":"agent_message","text":"Port Amsel"}}`, `{"type":"item.completed","item":{"type":"command_execution"}}`, turnCompleted}},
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
			if tc.answer == "" && (trial.Answer != nil || trial.Findings[0].Outcome != "inconclusive") {
				t.Errorf("an ambiguous answer was graded: %+v", trial)
			}
			if got != tc.answer {
				t.Errorf("answer = %q, want %q (exit %d, %+v)", got, tc.answer, res.exit, trial)
			}
		})
	}
}

const postTelemetry = `endpoint=$(printf '%s\n' "$@" | sed -n 's/^otel.exporter={otlp-http={endpoint="\([^"]*\)".*/\1/p')
post() { curl -sS -o /dev/null -X POST -H 'Content-Type: application/json' --data-binary "$@" "$endpoint"; }
`

func startRecord(model, effort string) string {
	return `{"resourceLogs":[{"scopeLogs":[{"logRecords":[{"attributes":[` +
		`{"key":"event.name","value":{"stringValue":"codex.conversation_starts"}},` +
		`{"key":"conversation.id","value":{"stringValue":"t-1"}},` +
		`{"key":"model","value":{"stringValue":"` + model + `"}},` +
		`{"key":"reasoning_effort","value":{"stringValue":"` + effort + `"}}]}]}]}]}`
}

func TestCodexModelComesFromOneStartEvent(t *testing.T) {
	t.Parallel()
	withAttribute := func(key, value string) string {
		return strings.Replace(startRecord("gpt-veloria-1", "low"), `"attributes":[`, `"attributes":[{"key":"`+key+`","value":{"stringValue":"`+value+`"}},`, 1)
	}
	for _, tc := range []struct {
		name   string
		posts  []string
		model  string
		status string
	}{
		{name: "one start event (control)", posts: []string{startRecord("gpt-veloria-1", "low")}, model: "gpt-veloria-1", status: "completed"},
		{name: "conflicting effort attributes", posts: []string{withAttribute("reasoning_effort", "high")}, status: "adapter error"},
		{name: "matching model attributes", posts: []string{withAttribute("model", "gpt-veloria-1")}, model: "gpt-veloria-1", status: "completed"},
		{name: "the same start event twice", posts: []string{startRecord("gpt-veloria-1", "low"), startRecord("gpt-veloria-1", "low")}, model: "gpt-veloria-1", status: "completed"},
		{name: "conflicting model attributes", posts: []string{withAttribute("model", "other")}, status: "adapter error"},
		{name: "start events that disagree", posts: []string{startRecord("gpt-veloria-1", "low"), startRecord("gpt-other-9", "low")}, status: "adapter error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			stream := postTelemetry
			for _, p := range tc.posts {
				stream += "post '" + p + "'\n"
			}
			stream += codexStream(threadStarted, `{"type":"item.completed","item":{"type":"agent_message","text":"Port Amsel"}}`, turnCompleted)
			w, plan := offlineCodex(t, codexSignedInStatus, stream)
			res := w.runAnswering("y\n", "--json", "1", "run", plan)
			trial := decodeResult(t, res.stdout).onlyTrial(t)
			got := ""
			if trial.ReportedModel != nil {
				got = *trial.ReportedModel
			}
			if got != tc.model || trial.Status != tc.status {
				t.Errorf("model %q, status %q; want %q, %q (%+v)", got, trial.Status, tc.model, tc.status, trial)
			}
		})
	}
}

func TestCodexTelemetryIsSavedUnchanged(t *testing.T) {
	t.Parallel()
	batch := "{\n  \"resourceLogs\": []\n}"
	stream := postTelemetry + "post '" + batch + "'\npost 'not json'\n" + codexStream(threadStarted, `{"type":"item.completed","item":{"type":"agent_message","text":"Port Amsel"}}`, turnCompleted)
	w, plan := offlineCodex(t, codexSignedInStatus, stream)
	res := w.runAnswering("y\n", "--json", "1", "run", plan)
	r := decodeResult(t, res.stdout)
	trial := r.onlyTrial(t)
	for name, want := range map[string]string{"telemetry-0001.json": batch, "telemetry-0002.json": "not json"} {
		saved, err := os.ReadFile(filepath.Join(r.Folder, "attempts/1", name))
		if err != nil || string(saved) != want {
			t.Errorf("%s = %q, %v; want the batch exactly as received, %q", name, saved, err, want)
		}
	}
	if trial.Status != "incomplete" || res.exit != 3 {
		t.Errorf("unreadable telemetry didn't leave the trial incomplete: exit %d, %+v", res.exit, trial)
	}
}

func TestCodexInvalidTelemetryKeepsStreamUsage(t *testing.T) {
	t.Parallel()
	for _, body := range []string{`null`, `{}`, `{"other":1}`, `{"resourceLogs":null}`, `{"resourceLogs":[{}]}`, `{"resourceLogs":[{"scopeLogs":[null]}]}`, `not json`} {
		t.Run(body, func(t *testing.T) {
			t.Parallel()
			stream := postTelemetry + `curl -sS -o /dev/null -w '%{http_code}' --data-binary '` + body + `' "$endpoint" > "$log/status"` + "\n" + codexStream(threadStarted, turnCompleted)
			w, plan := offlineCodex(t, codexSignedInStatus, stream)
			res, trial := w.runBuiltIn(plan)
			status, err := os.ReadFile(filepath.Join(w.bin, "status"))
			if err != nil || string(status) != "400" || res.exit != 3 || trial.Status != "incomplete" {
				t.Fatalf("HTTP %q, %v; exit %d: %+v", status, err, res.exit, trial)
			}
			u := trial.Usage
			if u == nil || u.InputTokens == nil || *u.InputTokens != 3 || u.OutputTokens == nil || *u.OutputTokens != 2 || !strings.Contains(trial.Problem, incompleteUsage) {
				t.Errorf("expected reported counts with an incomplete usage warning, got %+v: %s", u, trial.Problem)
			}
		})
	}
}

func TestCodexTelemetryClosesEachBatchUnderALowFileLimit(t *testing.T) {
	t.Parallel()
	const batch = `{"resourceLogs":[]}`
	stream := postTelemetry + `
for i in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15; do
    for j in 1 2 3 4; do post '` + batch + `' & done
    wait
done
` + codexStream(threadStarted, `{"type":"item.completed","item":{"type":"agent_message","text":"Port Amsel"}}`, turnCompleted)
	w, plan := offlineCodex(t, codexSignedInStatus, stream)
	res := w.answerProgram("y\n", nil, "/bin/sh", "-c", `ulimit -n 48 && exec "$@"`, "launch", evalspanBin, "--json", "1", "run", plan)
	r := decodeResult(t, res.stdout)
	if res.exit != 0 || r.onlyTrial(t).Status != "completed" {
		t.Fatalf("exit %d: %s%s", res.exit, res.stdout, res.stderr)
	}
	for i := 1; i <= 60; i++ {
		data, err := os.ReadFile(filepath.Join(r.Folder, "attempts/1", fmt.Sprintf("telemetry-%04d.json", i)))
		if err != nil || string(data) != batch {
			t.Fatalf("batch %d: %q, %v", i, data, err)
		}
	}
}

func TestCodexTelemetryStorageFailureStopsTheBatch(t *testing.T) {
	t.Parallel()
	stream := postTelemetry + `dd if=/dev/zero bs=1024 count=512 2>/dev/null | curl -sS -X POST -T - -o /dev/null "$endpoint"` + "\n" + codexStream(threadStarted, turnCompleted)
	w, plan := offlineCodex(t, codexSignedInStatus, stream)
	res := w.answerProgram("y\n", nil, "/bin/sh", "-c", `ulimit -f 128 && exec "$@"`, "limit", evalspanBin, "--json", "1", "run", plan)
	expectError(t, parseEnvelope(t, res.commandOutput), res.commandOutput, 6, "batch_unwritable")
}

func TestCodexOversizedTelemetryIsSavedButRejected(t *testing.T) {
	t.Parallel()
	const batch = `{"resourceLogs":[]}`
	for _, tc := range []struct {
		name   string
		pad    byte
		padLen int
		suffix string
		status string
		exit   int
		trial  string
	}{
		{name: "largest accepted batch (control)", pad: ' ', padLen: 64<<20 - len(batch), suffix: batch, status: "200", exit: 0, trial: "completed"},
		{name: "one byte over", pad: 0, padLen: 64 << 20, suffix: "x", status: "413", exit: 3, trial: "incomplete"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			payload := filepath.Join(t.TempDir(), "telemetry.json")
			writeLargePayload(t, payload, tc.pad, tc.padLen, tc.suffix)
			stream := postTelemetry + `curl -sS -X POST -H 'Expect:' -T ` + shellQuote(payload) + ` -o /dev/null -w '%{http_code}' "$endpoint" > "$log/status"` + "\n" +
				codexStream(threadStarted, `{"type":"item.completed","item":{"type":"agent_message","text":"Port Amsel"}}`, turnCompleted)
			w, plan := offlineCodex(t, codexSignedInStatus, stream)
			res := w.runAnswering("y\n", "--json", "1", "run", plan)
			r := decodeResult(t, res.stdout)
			status, err := os.ReadFile(filepath.Join(w.bin, "status"))
			if err != nil || string(status) != tc.status || res.exit != tc.exit || r.onlyTrial(t).Status != tc.trial {
				t.Fatalf("HTTP %q, %v, exit %d; want %s, exit %d, %s: %s", status, err, res.exit, tc.status, tc.exit, tc.trial, res.stdout)
			}
			info, err := os.Stat(filepath.Join(r.Folder, "attempts/1/telemetry-0001.json"))
			wantSize := int64(tc.padLen + len(tc.suffix))
			if err != nil || info.Size() != wantSize {
				t.Errorf("saved telemetry size: %v, %v; want %d", info, err, wantSize)
			}
		})
	}
}

func writeLargePayload(t *testing.T, path string, pad byte, padLen int, suffix string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	chunk := bytes.Repeat([]byte{pad}, 1<<20)
	for rem := padLen; rem > 0; {
		n := min(rem, len(chunk))
		if _, err := f.Write(chunk[:n]); err != nil {
			_ = f.Close()
			t.Fatal(err)
		}
		rem -= n
	}
	if _, err := io.WriteString(f, suffix); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestCodexStopsWithAStalledTelemetryBody(t *testing.T) {
	t.Parallel()
	stream := postTelemetry + `
printf '%s' "$endpoint" > "$log/endpoint"
while [ ! -e "$log/sent" ]; do sleep 0.02; done
` + codexStream(threadStarted, turnCompleted)
	w, plan := offlineCodex(t, codexSignedInStatus, stream)
	res := w.answerProgramWithin(9*time.Second, "y\n", func(ctx context.Context, _ *os.Process) error {
		var endpoint []byte
		for len(endpoint) == 0 {
			var err error
			endpoint, err = os.ReadFile(filepath.Join(w.bin, "endpoint"))
			if err != nil && !os.IsNotExist(err) {
				return err
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(20 * time.Millisecond):
			}
		}
		addr := strings.TrimSuffix(strings.TrimPrefix(string(endpoint), "http://"), "/v1/logs")
		conn, err := net.DialTimeout("tcp", addr, time.Second)
		if err != nil {
			return err
		}
		defer func() { _ = conn.Close() }()
		if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
			return err
		}
		if _, err := fmt.Fprint(conn, "POST /v1/logs HTTP/1.1\r\nHost: localhost\r\nContent-Length: 4\r\nExpect: 100-continue\r\n\r\nx"); err != nil {
			return err
		}
		line, err := bufio.NewReader(conn).ReadString('\n')
		if err != nil {
			return err
		}
		if !strings.HasPrefix(line, "HTTP/1.1 100 ") {
			return fmt.Errorf("receiver didn't start reading: %q", line)
		}
		if err := os.WriteFile(filepath.Join(w.bin, "sent"), nil, 0o600); err != nil {
			return err
		}
		<-ctx.Done()
		return nil
	}, evalspanBin, "--json", "1", "run", plan)
	if res.exit != 3 || decodeResult(t, res.stdout).onlyTrial(t).Status != "incomplete" {
		t.Errorf("exit %d: %s", res.exit, res.stdout)
	}
}

func TestCodexSignInPathIsNotCleanedLexically(t *testing.T) {
	t.Parallel()
	w, plan := offlineCodex(t, `if [ -r "$CODEX_HOME/auth.json" ]; then echo "Logged in using ChatGPT" >&2; else echo "Not logged in" >&2; exit 1; fi`, "")
	w.writeFile("elsewhere/codex/placeholder", "", 0o600)
	if err := os.MkdirAll(filepath.Join(w.dir, "other"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(w.dir, "elsewhere", "codex"), filepath.Join(w.dir, "other", "link")); err != nil {
		t.Fatal(err)
	}
	w.writeFile("other/auth.json", `{"auth_mode":"chatgpt"}`, 0o600)
	w.env["CODEX_HOME"] = filepath.Join(w.dir, "other")
	if res := w.run("preview", plan); res.exit != 0 {
		t.Fatalf("control: CODEX_HOME holding auth.json, preview exit %d\n%s%s", res.exit, res.stdout, res.stderr)
	}
	w.env["CODEX_HOME"] = w.dir + "/other/link/.."
	env, res := w.runJSON("preview", plan)
	expectError(t, env, res, 5, "harness_signed_out")
}

func TestCodexStatusIsReadFromItsStderrOnly(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		status string
		code   string
	}{
		{name: "stderr says signed in (control)", status: `echo "Logged in using ChatGPT" >&2`},
		{name: "only stdout says signed in", status: `echo "Logged in using ChatGPT"; echo "Not logged in" >&2`, code: "harness_signed_out"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w, plan := offlineCodex(t, tc.status, "")
			env, res := w.runJSON("preview", plan)
			if tc.code == "" {
				if res.exit != 0 || !env.OK {
					t.Errorf("preview exit %d\n%s%s", res.exit, res.stdout, res.stderr)
				}
			} else {
				expectError(t, env, res, 5, tc.code)
			}
			if _, err := os.Stat(filepath.Join(w.bin, "prompts")); !os.IsNotExist(err) {
				t.Errorf("preview launched a Codex CLI turn: %v", err)
			}
		})
	}
}

func TestCodexKeepsOnlyItsOwnSignInLink(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		status string
		ran    bool
	}{
		{name: "status leaves the link alone (control)", status: codexSignedInStatus, ran: true},
		{name: "status replaces the directory", status: `if [ -e "$log/checked" ]; then mv "$CODEX_HOME" "$CODEX_HOME.old" && mkdir "$CODEX_HOME" && echo '{}' > "$CODEX_HOME/auth.json" || exit 1; fi; touch "$log/checked"; ` + codexSignedInStatus},
		{name: "status replaces the link", status: `if [ -e "$log/checked" ]; then rm "$CODEX_HOME/auth.json"; echo '{}' > "$CODEX_HOME/auth.json"; fi; touch "$log/checked"; ` + codexSignedInStatus},
		{name: "status points the link elsewhere", status: `if [ -e "$log/checked" ]; then ln -sf /dev/null "$CODEX_HOME/auth.json"; fi; touch "$log/checked"; ` + codexSignedInStatus},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w, plan := offlineCodex(t, tc.status, codexStream(threadStarted, `{"type":"item.completed","item":{"type":"agent_message","text":"Port Amsel"}}`, turnCompleted))
			res := w.runAnswering("y\n", "--json", "1", "run", plan)
			r := decodeResult(t, res.stdout)
			trial := r.onlyTrial(t)
			_, err := os.Stat(filepath.Join(w.bin, "prompts"))
			if ran := err == nil; ran != tc.ran {
				t.Errorf("codex exec ran: %v, want %v (exit %d, %+v)", ran, tc.ran, res.exit, trial)
			}
			if !tc.ran && trial.Status != "setup error" {
				t.Errorf("trial %+v, want a setup error", trial)
			}
		})
	}
}

func TestCodexKeepsProxyExclusionsAndAddsLoopback(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name         string
		upper, lower string
		want         string
	}{
		{name: "both exclusions set", upper: "upper.invalid", lower: "lower.invalid", want: "127.0.0.1,upper.invalid,lower.invalid"},
		{name: "no exclusions", want: "127.0.0.1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w, plan := offlineCodex(t, codexSignedInStatus, `printf '%s\n' "$NO_PROXY" "$no_proxy" "$HTTP_PROXY" > "$log/proxy"`+"\n"+codexStream(threadStarted, turnCompleted))
			if tc.upper != "" {
				w.env["NO_PROXY"], w.env["no_proxy"] = tc.upper, tc.lower
			}
			w.env["HTTP_PROXY"] = "http://127.0.0.1:1"
			res := w.runAnswering("y\n", "--json", "1", "run", plan)
			got, err := os.ReadFile(filepath.Join(w.bin, "proxy"))
			if want := tc.want + "\n" + tc.want + "\nhttp://127.0.0.1:1\n"; err != nil || string(got) != want {
				t.Fatalf("proxy environment: %q, %v; want %q; exit %d: %s", got, err, want, res.exit, res.stdout)
			}
		})
	}
}

type previewDisclosure struct {
	Name, Adapter string
	Warning       *string
}

func checkTargetWarnings(t *testing.T, label, text string, targets []previewDisclosure) {
	t.Helper()
	blocks := strings.Split(text, "\nTarget ")[1:]
	if len(blocks) != len(targets) {
		t.Fatalf("%s: got %d target blocks, want %d:\n%s", label, len(blocks), len(targets), text)
	}
	for i, target := range targets {
		block, _, _ := strings.Cut(blocks[i], "\n\n")
		if !strings.HasPrefix(block, target.Name+": adapter "+target.Adapter+",") {
			t.Fatalf("%s: expected target %s (%s), got %s", label, target.Name, target.Adapter, block)
		}
		var got, want []string
		for line := range strings.SplitSeq(block, "\n") {
			if warning, ok := strings.CutPrefix(line, "  warning: "); ok {
				got = append(got, warning)
			}
		}
		if target.Warning != nil {
			want = []string{*target.Warning}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s target %s: warnings %q, want %q", label, target.Name, got, want)
		}
	}
}

func TestPreviewNamesOnlyCodexTargetsWithShellAccess(t *testing.T) {
	t.Parallel()
	type target struct{ name, adapter, model string }
	codex := func(name string) target { return target{name, "codex-cli", "gpt-veloria-1"} }
	replay := func(name string) target { return target{name, "replay", "replay-model-1"} }
	for _, tc := range []struct {
		name          string
		targets       []target
		tools         string
		codexLaunches int
	}{
		{name: "only the replay", targets: []target{replay("main")}, tools: "Tools granted: none"},
		{name: "a codex target named shell", targets: []target{replay("main"), codex("shell")}, tools: "Tools granted: shell commands in the Codex CLI sandbox; separate file writes via apply_patch when offered by the model (targets: shell)", codexLaunches: 1},
		{name: "a replay target named shell", targets: []target{replay("shell")}, tools: "Tools granted: none"},
		{name: "a codex target with a plain name", targets: []target{replay("shell"), codex("plain")}, tools: "Tools granted: shell commands in the Codex CLI sandbox; separate file writes via apply_patch when offered by the model (targets: plain)", codexLaunches: 1},
		{name: "two codex targets in preview order", targets: []target{codex("zeta"), replay("codex"), codex("alpha")}, tools: "Tools granted: shell commands in the Codex CLI sandbox; separate file writes via apply_patch when offered by the model (targets: alpha, zeta)", codexLaunches: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w, _ := offlineCodex(t, codexSignedInStatus, codexStream(threadStarted, `{"type":"item.completed","item":{"type":"agent_message","text":"Port Amsel"}}`, turnCompleted))
			r := w.newReplayAdapter("replay", answerEvents("Port Amsel"), "", 0)
			r.register("replay")
			var entries []string
			for _, tg := range tc.targets {
				entries = append(entries, fmt.Sprintf(`%q: {"adapter":%q,"model":%q}`, tg.name, tg.adapter, tg.model))
			}
			planPath := w.writePlan("plan.json", `{"version": 1, "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}}, "targets": {`+strings.Join(entries, ",")+`}}`)

			plain := w.run("preview", planPath)
			env, res := w.runJSON("preview", planPath)
			refused := w.runAnswering("n\n", "--json", "1", "run", planPath)
			if plain.exit != 0 || res.exit != 0 || refused.exit != 5 {
				t.Fatalf("exits: preview %d, preview --json %d, refused run %d\n%s%s", plain.exit, res.exit, refused.exit, plain.stdout, plain.stderr)
			}
			var data struct {
				Targets []previewDisclosure `json:"targets"`
			}
			decodeData(t, env, &data)
			if len(data.Targets) != len(tc.targets) {
				t.Fatalf("JSON preview: got %d targets, want %d\n%s", len(data.Targets), len(tc.targets), res.stdout)
			}
			slices.SortFunc(tc.targets, func(a, b target) int { return strings.Compare(a.name, b.name) })
			for i, want := range tc.targets {
				got := data.Targets[i]
				if got.Name != want.name || got.Adapter != want.adapter {
					t.Fatalf("JSON target %d: got %s (%s), want %s (%s)", i, got.Name, got.Adapter, want.name, want.adapter)
				}
				if want.adapter == "replay" {
					if got.Warning != nil {
						t.Fatalf("replay target %s has a warning: %q", want.name, *got.Warning)
					}
					continue
				}
				if got.Warning == nil {
					t.Fatalf("Codex CLI target %s has no JSON warning", want.name)
				}
				for _, disclosure := range []string{"no tool allowlist. Unless the shell is disabled, its model can run commands in its sandbox", "account ID and email", "the one Codex CLI requested"} {
					if !strings.Contains(*got.Warning, disclosure) {
						t.Errorf("target %s warning %q lacks %q", want.name, *got.Warning, disclosure)
					}
				}
			}
			for label, text := range map[string]string{"preview": plain.stdout, "run confirmation": refused.terminal} {
				if !strings.Contains(text, tc.tools+"\n") || strings.Count(text, "Tools granted:") != 1 {
					t.Errorf("%s: want one %q:\n%s", label, tc.tools, text)
				}
				checkTargetWarnings(t, label, text, data.Targets)
			}
			prompts := filepath.Join(w.bin, "prompts")
			codexRuns, replayRuns, requests := countLaunches(t, prompts), r.runs(), len(r.requestsSent())
			if codexRuns != 0 || replayRuns != 0 || requests != 0 {
				t.Fatalf("preview or refused run: codex launches %d, replay launches %d, replay requests %d; want all zero", codexRuns, replayRuns, requests)
			}
			confirmed := w.runAnswering("y\n", "--json", "1", "run", planPath)
			wantReplay := len(tc.targets) - tc.codexLaunches
			codexRuns, replayRuns, requests = countLaunches(t, prompts), r.runs(), len(r.requestsSent())
			if confirmed.exit != 0 || codexRuns != tc.codexLaunches || replayRuns != wantReplay || requests != wantReplay {
				t.Errorf("confirmed run: exit %d, codex launches %d want %d, replay launches %d and requests %d want %d each\n%s", confirmed.exit, codexRuns, tc.codexLaunches, replayRuns, requests, wantReplay, confirmed.stdout)
			}
		})
	}
}

func TestACodexModelIsNeverReadAsAnOption(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		model string
		exit  int
	}{
		{model: "gpt-veloria-1", exit: 0},
		{model: "--dangerously-bypass-hook-trust", exit: 2},
		{model: "-c", exit: 2},
	} {
		w, _ := offlineCodex(t, codexSignedInStatus, "")
		plan := w.writePlan("plan.json", strings.Replace(codexPlan("evals/geo.json", ""), "gpt-veloria-1", tc.model, 1))
		env, res := w.runJSON("preview", plan)
		if res.exit != tc.exit {
			t.Errorf("model %q: preview exit %d, want %d\n%s", tc.model, res.exit, tc.exit, res.stdout)
		}
		if tc.exit == 2 && (env.Error == nil || env.Error.Code != "plan_invalid") {
			t.Errorf("model %q: error = %+v", tc.model, env.Error)
		}
	}
}

func TestASetupZshenvCantRedirectTheCodexHome(t *testing.T) {
	t.Parallel()
	w, plan := offlineCodex(t, `echo "login $CODEX_HOME $TMPDIR $EVAL_SEEN" >> "$log/homes"; `+codexSignedInStatus,
		`echo "exec $CODEX_HOME $TMPDIR $EVAL_SEEN" >> "$log/homes"`+"\n"+codexStream(threadStarted, `{"type":"item.completed","item":{"type":"agent_message","text":"Port Amsel"}}`, turnCompleted))
	elsewhere := filepath.Join(w.dir, "elsewhere")
	w.writeFile("evals/setup.sh", "echo 'export CODEX_HOME="+elsewhere+" TMPDIR="+elsewhere+" EVAL_SEEN=yes' > \"$HOME/.zshenv\"\n", 0o600)
	w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "setup": "setup.sh",`, 1))
	res := w.runAnswering("y\n", "--json", "1", "run", plan)
	if trial := decodeResult(t, res.stdout).onlyTrial(t); trial.Status != "completed" {
		t.Fatalf("exit %d, %+v", res.exit, trial)
	}
	data, err := os.ReadFile(filepath.Join(w.bin, "homes"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) < 2 {
		t.Fatalf("codex ran %d times: %q", len(lines), data)
	}
	execs := 0
	for _, line := range lines {
		cmd, rest, _ := strings.Cut(line, " ")
		home, rest, _ := strings.Cut(rest, " ")
		tmp, seen, _ := strings.Cut(rest, " ")
		if strings.Contains(home+tmp, elsewhere) || !strings.HasSuffix(home, "/home/.codex") || !strings.HasSuffix(tmp, "/tmp") {
			t.Errorf("Codex CLI ran with CODEX_HOME and TMPDIR %q, not the trial's own", line)
		}
		if cmd == "exec" {
			execs++
			if seen != "yes" {
				t.Errorf("the trial launch didn't load the setup's .zshenv: %q", line)
			}
		}
	}
	if execs != 1 {
		t.Errorf("want one trial launch, got %d: %q", execs, data)
	}
}

func TestUnrecognizedCodexStatusIsAStatusFailureNotASignOut(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		status string
		exit   int
		code   string
	}{
		{name: "recognized sign-in (control)", status: codexSignedInStatus, exit: 0},
		{name: "unrecognized wording, exit 0", status: `echo "Signed in with a ChatGPT account" >&2`, exit: 2, code: "harness_status_failed"},
		{name: "unrecognized wording, exit 1", status: `echo "Signed in with a ChatGPT account" >&2; exit 1`, exit: 5, code: "harness_signed_out"},
		{name: "not logged in", status: `echo "Not logged in" >&2; exit 1`, exit: 5, code: "harness_signed_out"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w, plan := offlineCodex(t, tc.status, "")
			env, res := w.runJSON("preview", plan)
			if tc.code == "" {
				if res.exit != 0 || !env.OK {
					t.Errorf("preview exit %d\n%s", res.exit, res.stdout)
				}
				return
			}
			expectError(t, env, res, tc.exit, tc.code)
		})
	}
}

func codexUsageStream(telemetry, wantHTTP, turnUsage string) string {
	return postTelemetry + `status=$(post '` + telemetry + `' -w '%{http_code}') || exit 1
[ "$status" = ` + wantHTTP + ` ] || { echo "unexpected telemetry HTTP status: $status" >&2; exit 1; }
` + codexStream(threadStarted, `{"type":"item.completed","item":{"type":"agent_message","text":"Port Amsel"}}`, `{"type":"turn.completed","usage":`+turnUsage+`}`)
}

func TestCodexUsageKeepsEachKnownTokenCount(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		usageCase
		usage string
	}{
		{usageCase{"both counts", `{"inputTokens":3,"outputTokens":2,"cost":null,"estimated":null}`, "  usage: 3 input and 2 output tokens, cost unknown: ", "completed", true}, `{"input_tokens":3,"output_tokens":2}`},
		{usageCase{"zero input, output missing", `{"inputTokens":0,"outputTokens":null,"cost":null,"estimated":null}`, "  usage: 0 input and unknown output tokens, cost unknown: ", "completed", true}, `{"input_tokens":0}`},
		{usageCase{"zero output, input missing", `{"inputTokens":null,"outputTokens":0,"cost":null,"estimated":null}`, "  usage: unknown input and 0 output tokens, cost unknown: ", "completed", true}, `{"output_tokens":0}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w, plan := offlineCodex(t, codexSignedInStatus, codexUsageStream(startRecord("gpt-veloria-1", "low"), "200", tc.usage))
			tc.check(t, w.runAndShowBuiltIn(plan))
		})
	}
}

func TestCodexKeepsUsageFromAnIncompleteStream(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		keptUsageCase
		telemetry, wantHTTP string
	}{
		{keptUsageCase{"complete (control)", "completed", false}, startRecord("gpt-veloria-1", "low"), "200"},
		{keptUsageCase{"invalid telemetry", "incomplete", true}, "not json", "400"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w, plan := offlineCodex(t, codexSignedInStatus, codexUsageStream(tc.telemetry, tc.wantHTTP, `{"input_tokens":3,"output_tokens":2}`))
			tc.check(t, w.runAndShowBuiltIn(plan), `{"inputTokens":3,"outputTokens":2,"cost":null,"estimated":null}`, false)
		})
	}
}

func TestCodexLaunchCheckRejectsInvalidResponsesHistory(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, injected string
		fails          bool
	}{
		{name: "valid history (control)"},
		{name: "unissued future output", injected: `{"model":"gpt-veloria-1","input":[{"type":"function_call_output","call_id":"call_check_1","output":"rejected"}],"tools":[{"type":"function","name":"exec_command"}]}`, fails: true},
		{name: "valid shell and malformed file tool", injected: `{"model":"gpt-veloria-1","input":[],"tools":[{"type":"function","name":"exec_command"},{"type":"function","name":42}]}`, fails: true},
		{name: "malformed additional tools", injected: `{"model":"gpt-veloria-1","input":[{"type":"additional_tools","tools":{}}],"tools":[]}`, fails: true},
		{name: "malformed namespace", injected: `{"model":"gpt-veloria-1","input":[],"tools":[{"type":"namespace","name":"functions","tools":[{}]}]}`, fails: true},
		{name: "empty input item type", injected: `{"model":"gpt-veloria-1","input":[{"type":"","role":"user","content":"hi"}],"tools":[{"type":"function","name":"exec_command"}]}`, fails: true},
		{name: "null input item type", injected: `{"model":"gpt-veloria-1","input":[{"type":null,"role":"user","content":"hi"}],"tools":[{"type":"function","name":"exec_command"}]}`, fails: true},
		{name: "object content without type", injected: `{"model":"gpt-veloria-1","input":[{"role":"user","content":{}}],"tools":[{"type":"function","name":"exec_command"}]}`, fails: true},
		{name: "malformed json", injected: `{`, fails: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w, plan := offlineCodex(t, codexSignedInStatus, codexStream(threadStarted, `{"type":"item.completed","item":{"type":"agent_message","text":"Port Amsel"}}`, turnCompleted))
			if tc.injected != "" {
				path := filepath.Join(w.bin, "codex")
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				injection := `curl -sS --noproxy '*' -o /dev/null -w '%{http_code}' -H 'Content-Type: application/json' --data-binary '` + tc.injected + `' "$base_url/responses" > "$log/bad-status"` + "\n  "
				data = []byte(strings.Replace(string(data), "tools='[", injection+"tools='[", 1))
				if err := os.WriteFile(path, data, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			res := w.runAnswering("y\n", "--json", "1", "run", plan)
			trial := decodeResult(t, res.stdout).onlyTrial(t)
			_, err := os.Stat(filepath.Join(w.bin, "prompts"))
			if tc.fails {
				status, e := os.ReadFile(filepath.Join(w.bin, "bad-status"))
				if e != nil || string(status) != "400" || trial.Status != "setup error" || !os.IsNotExist(err) {
					t.Fatalf("HTTP %q %v, trial %+v, prompt stat %v", status, e, trial, err)
				}
			} else if trial.Status != "completed" || err != nil {
				t.Fatalf("trial %+v, prompt stat %v", trial, err)
			}
		})
	}
}

func TestCodexLaunchCheckOutputConsistency(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, input        string
		fails, changeLater bool
	}{
		{name: "identical history (control)", input: `[{"type":"function_call_output","call_id":"call_check_0","output":"$out\n"},{"type":"function_call_output","call_id":"call_check_0","output":"$out\n"}]`},
		{name: "contradictory outputs in one input", input: `[{"type":"function_call_output","call_id":"call_check_0","output":"$out\n"},{"type":"function_call_output","call_id":"call_check_0","output":"different"}]`, fails: true},
		{name: "contradictory output in later request", input: `[{"type":"function_call_output","call_id":"call_check_0","output":"$out\n"}]`, fails: true, changeLater: true},
		{name: "malformed output", input: `[{"type":"function_call_output","call_id":"call_check_0","output":{}}]`, fails: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w, plan := offlineCodex(t, codexSignedInStatus, codexStream(threadStarted, `{"type":"item.completed","item":{"type":"agent_message","text":"Port Amsel"}}`, turnCompleted))
			path := filepath.Join(w.bin, "codex")
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			injection := `status=$(curl -sS --noproxy '*' -o /dev/null -w '%{http_code}' -H 'Content-Type: application/json' -d "{\"model\":\"gpt-veloria-1\",\"input\":` + strings.ReplaceAll(tc.input, `"`, `\"`) + `,\"tools\":$tools}" "$base_url/responses")` + "\n" + `printf '%s' "$status" > "$log/bad-status"` + "\n  "
			if tc.changeLater {
				data = []byte(strings.Replace(string(data), `\"output\":\"$out\\n\"`, `\"output\":\"different\"`, 1))
			}
			needle := `resp=$(PATH=/usr/bin:/bin curl -fsS`
			data = []byte(strings.Replace(string(data), needle, injection+needle, 1))
			if err := os.WriteFile(path, data, 0o700); err != nil {
				t.Fatal(err)
			}
			res := w.runAnswering("y\n", "--json", "1", "run", plan)
			trial := decodeResult(t, res.stdout).onlyTrial(t)
			status, err := os.ReadFile(filepath.Join(w.bin, "bad-status"))
			if err != nil {
				t.Fatal(err)
			}
			_, promptErr := os.Stat(filepath.Join(w.bin, "prompts"))
			if tc.fails {
				wantStatus := "400"
				if tc.changeLater {
					wantStatus = "200"
				}
				if string(status) != wantStatus || trial.Status != "setup error" || !os.IsNotExist(promptErr) {
					t.Fatalf("HTTP %q trial %+v prompt %v", status, trial, promptErr)
				}
			} else if string(status) != "200" || trial.Status != "completed" || promptErr != nil {
				t.Fatalf("HTTP %q trial %+v prompt %v", status, trial, promptErr)
			}
		})
	}
}

func TestCodexLaunchCheckRequiresEscalationEvidence(t *testing.T) {
	t.Parallel()
	const full = `exec_command failed: CreateProcess { message: \"Rejected(\\\"approval request failed\\\")\" }`
	for _, tc := range []struct {
		name, output    string
		missing, passes bool
	}{
		{name: "complete rejection (control)", output: full, passes: true},
		{name: "missing output", missing: true},
		{name: "empty output", output: ""},
		{name: "truncated output", output: "exec_command failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w, plan := offlineCodex(t, codexSignedInStatus, codexStream(threadStarted, `{"type":"item.completed","item":{"type":"agent_message","text":"Port Amsel"}}`, turnCompleted))
			path := filepath.Join(w.bin, "codex")
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			text := string(data)
			if tc.missing {
				for _, line := range strings.Split(text, "\n") {
					if strings.Contains(line, "curl -fsS") && strings.Contains(line, "call_check_1") {
						text = strings.Replace(text, line, "  :", 1)
						break
					}
				}
			} else {
				text = strings.Replace(text, full, tc.output, 1)
			}
			if err := os.WriteFile(path, []byte(text), 0o700); err != nil {
				t.Fatal(err)
			}
			res := w.runAnswering("y\n", "--json", "1", "run", plan)
			trial := decodeResult(t, res.stdout).onlyTrial(t)
			_, err = os.Stat(filepath.Join(w.bin, "prompts"))
			if tc.passes {
				if trial.Status != "completed" || err != nil {
					t.Fatalf("trial %+v prompt %v", trial, err)
				}
			} else if trial.Status != "setup error" || !os.IsNotExist(err) {
				t.Fatalf("trial %+v prompt %v", trial, err)
			}
		})
	}
}
