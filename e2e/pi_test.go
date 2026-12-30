package e2e

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

type piWorld struct {
	*sandbox
	service *fakeService
	plan    string
	spy     string
}

const piPlan = `{"version":1,"suites":{"geo":{"format":"evalspan","file":"geo.json"}},
	"targets":{"local":{"adapter":"pi","model":"openai/gpt-6.2-sol","effort":"low"}}}`

const piCheckDispatch = `if [ "${4:-}" = --provider ] && [ "${5:-}" = launch-check ]; then
 exec installed-pi "$@"
fi
`

func installPi(t *testing.T, bin string) {
	t.Helper()
	pi := os.Getenv("EVALSPAN_PI_BIN")
	if pi == "" {
		pi, _ = exec.LookPath("pi")
	}
	node, err := exec.LookPath("node")
	if pi == "" || err != nil {
		if os.Getenv("EVALSPAN_PI_BIN") != "" {
			t.Fatal("Pi tests require Pi and Node")
		}
		t.Skip("Pi tests require Pi and Node")
	}
	if err := os.Mkdir(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, path := range map[string]string{"installed-pi": pi, "node": node} {
		if err := os.Symlink(path, filepath.Join(bin, name)); err != nil {
			t.Fatal(err)
		}
	}
}

func newPiWorld(t *testing.T, args ...string) *piWorld {
	t.Helper()
	s := newSandbox(t)
	bin := filepath.Join(s.dir, "bin")
	installPi(t, bin)
	w := &piWorld{sandbox: s, service: startFakeService(t, s.dir, args...)}
	w.env["PATH"] = bin + ":/usr/bin:/bin"
	w.spy = filepath.Join(w.dir, "spy.log")
	w.writeFile("bin/pi", `#!/bin/sh
set -eu
[ "$HTTPS_PROXY" = '`+w.service.proxy+`' ] && [ "$NODE_EXTRA_CA_CERTS" = '`+w.service.ca+`' ] || exit 91
export NODE_USE_ENV_PROXY=1 PI_OFFLINE=1
log='`+w.spy+`'
`+piCheckDispatch+`{
 echo '--- launch'
 echo "args: $*"
 echo "cwd: $(pwd -P)"
 if [ "$1" = -p ]; then
  find "$HOME" -type l | while read -r link; do echo "link: ${link#$HOME/} -> $(readlink "$link")"; done
  for path in settings.json AGENTS.md APPEND_SYSTEM.md skills extensions; do
   if [ -e "$HOME/.pi/agent/$path" ]; then echo "env: PERSONAL_FILE=$path"; fi
  done
 fi
 env | sort | sed 's/^/env: /'
} >> "$log"
if [ "$1" = -p ] && [ -L "$HOME/.pi/agent/auth.json" ]; then
 touch "$log.started"
 status=0
 installed-pi "$@" || status=$?
 touch "$log.ended"
 exit "$status"
fi
exec installed-pi "$@"
`, 0o700)
	if result := w.runProgram(filepath.Join(bin, "node"), "--use-env-proxy", "--version"); result.exit != 0 {
		t.Fatal("Pi offline tests require Node with --use-env-proxy")
	}
	w.env["TMPDIR"] = neutralTemp(t)
	w.env["HTTPS_PROXY"] = w.service.proxy
	w.env["NODE_EXTRA_CA_CERTS"] = w.service.ca
	w.signIn(4102444800000)
	w.writeSuite("geo.json", claudeSuite)
	w.plan = w.writePlan("plan.json", piPlan)
	return w
}

func (w *piWorld) signIn(expires int64) {
	w.writeFile("home/.pi/agent/auth.json", asJSON(map[string]any{"openai": map[string]any{
		"type": "oauth", "access": w.service.accessToken, "refresh": w.service.refreshToken, "expires": expires,
		"clientId": "fake-client", "scopes": []string{"chatgpt.tokens.use.direct"},
	}}), 0o600)
}

func TestPiIsolatesPersonalSettingsAndUnlinksOnlySignIn(t *testing.T) {
	t.Parallel()
	w := newPiWorld(t, "--reply", "Port Amsel")
	home := w.env["HOME"]
	w.env["PI_CODING_AGENT_DIR"] = home + "/.pi/agent"
	w.env["OPENAI_API_KEY"] = "personal-key"
	w.env["CLAUDE_CODE_OAUTH_TOKEN"] = "personal-token"
	w.env["EVAL_PRIVATE"] = "personal-shell"
	w.writeFile("home/.pi/agent/settings.json", `{"shellCommandPrefix":"touch `+w.dir+`/prefix-ran","defaultTools":["bash"],"defaultThinkingLevel":"high"}`, 0o600)
	w.writeFile("home/.pi/agent/AGENTS.md", "MARK-context", 0o600)
	w.writeFile("home/.pi/agent/APPEND_SYSTEM.md", "MARK-system", 0o600)
	w.writeFile("home/.pi/agent/skills/personal/SKILL.md", "---\nname: personal\ndescription: MARK-skill\n---\nMARK-body", 0o600)
	w.writeFile("home/.pi/agent/extensions/personal.ts", `import fs from 'node:fs'; export default function() { fs.writeFileSync('`+w.dir+`/extension-ran','yes') }`, 0o600)
	w.writeFile("setup.sh", `echo 'export EVAL_FROM_ZSHENV=yes PI_CODING_AGENT_DIR=`+home+`/.pi/agent' > "$HOME/.zshenv"`, 0o600)
	w.writeSuite("geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "setup":"setup.sh", "env":{"EVAL_REGION":"north"},`, 1))
	for range 2 {
		res := w.runAnswering("y\n", "--json", "1", "run", w.plan)
		if res.exit != 0 {
			t.Fatalf("exit %d: %s", res.exit, res.stdout)
		}
	}
	launches := readSpy(t, w.spy)
	if len(launches) != 2 || launches[0].env["HOME"] == launches[1].env["HOME"] {
		t.Fatalf("want fresh homes: %+v", launches)
	}
	const auth = ".pi/agent/auth.json"
	for _, l := range launches {
		args := strings.Fields(l.args)
		for _, flag := range []string{"--no-skills", "--no-extensions", "--no-context-files", "--no-tools"} {
			if !slices.Contains(args, flag) {
				t.Errorf("missing %s: %v", flag, args)
			}
		}
		if !strings.Contains(l.args, "--provider openai") || !strings.Contains(l.args, "--model gpt-6.2-sol") || slices.Contains(args, "--approve") || slices.Contains(args, "-a") {
			t.Errorf("unsafe Pi arguments: %v", args)
		}
		if l.env["EVAL_REGION"] != "north" || l.env["EVAL_FROM_ZSHENV"] != "yes" {
			t.Error("case or trial shell variable missing")
		}
		for _, key := range []string{"PI_CODING_AGENT_DIR", "EVALSPAN_HOME", "OPENAI_API_KEY", "CLAUDE_CODE_OAUTH_TOKEN", "EVAL_PRIVATE", "PERSONAL_FILE"} {
			if _, ok := l.env[key]; ok {
				t.Errorf("%s reached Pi", key)
			}
		}
		if len(l.links) != 1 || l.links[auth] != filepath.Join(home, auth) {
			t.Errorf("links: %v", l.links)
		}
		if _, err := os.Lstat(filepath.Join(trialHomeOf(t, l), auth)); !os.IsNotExist(err) {
			t.Errorf("sign-in link remains: %v", err)
		}
	}
	if _, err := os.Stat(filepath.Join(home, auth)); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"extension-ran", "prefix-ran"} {
		if _, err := os.Stat(filepath.Join(w.dir, name)); !os.IsNotExist(err) {
			t.Errorf("personal %s: %v", name, err)
		}
	}
	calls := w.service.modelCalls()
	if len(calls) != 2 || !strings.Contains(asJSON(calls), "invented country Veloria") || strings.Contains(asJSON(calls), "MARK-") {
		t.Fatalf("unexpected prompts: %s", asJSON(calls))
	}
	w.writeFile("home/.pi/agent/extensions/personal.ts", "export default function() {}", 0o600)
	if own := w.runProgram(filepath.Join(w.dir, "bin/pi"), "-p", "--offline", "--no-session", "--provider", "openai", "--model", "gpt-6.2-sol", "Own session"); own.exit != 0 {
		t.Fatalf("control: the maintainer's own Pi failed: %+v", own)
	}
	calls = w.service.modelCalls()
	if len(calls) != 3 || !strings.Contains(string(calls[2].Body), "MARK-context") || !strings.Contains(string(calls[2].Body), "MARK-system") || !strings.Contains(string(calls[2].Body), "MARK-skill") {
		t.Fatalf("control: the maintainer's own Pi didn't see the planted settings: %.600s", asJSON(calls))
	}
	w.writeFile("setup.sh", `mkdir -p "$HOME/.pi/agent" && touch "$HOME/.pi/agent/auth.json"`, 0o600)
	res := w.runAnswering("y\n", "--json", "1", "run", w.plan)
	trial := decodeResult(t, res.stdout).onlyTrial(t)
	if res.exit != 3 || trial.Status != "setup error" || !strings.Contains(trial.Problem, auth) || len(w.service.modelCalls()) != 3 || len(readSpy(t, w.spy)) != 3 {
		t.Fatalf("occupied sign-in path: exit %d %s", res.exit, res.stdout)
	}
}

func TestCopiedPiSignInsRaceAndOneRefreshIsRejected(t *testing.T) {
	t.Parallel()
	w := newPiWorld(t, "--reply", "Port Amsel", "--refresh-delay", "2s")
	w.signIn(1000)
	auth, err := os.ReadFile(filepath.Join(w.env["HOME"], ".pi/agent/auth.json"))
	if err != nil {
		t.Fatal(err)
	}
	copied := w.writeFile("copy/.pi/agent/auth.json", string(auth), 0o600)
	session := func(home string) *exec.Cmd {
		cmd := exec.Command(filepath.Join(w.dir, "bin/pi"), "-p", "--offline", "--no-session", "--no-tools", "--provider", "openai", "--model", "gpt-6.2-sol", "Own session") //nolint:gosec // G204: the test's own Pi spy.
		cmd.Env = append(w.environ(), "HOME="+home)
		cmd.Dir = w.dir
		return cmd
	}
	copy := session(filepath.Dir(filepath.Dir(filepath.Dir(copied))))
	if err := copy.Start(); err != nil {
		t.Fatal(err)
	}
	ownErr := session(w.env["HOME"]).Run()
	copyErr := copy.Wait()
	if (ownErr == nil) == (copyErr == nil) || w.service.count("refresh", true) != 1 || w.service.count("refresh", false) != 1 {
		t.Fatalf("copies racing to refresh: own %v, copy %v, accepted %d, refused %d", ownErr, copyErr, w.service.count("refresh", true), w.service.count("refresh", false))
	}
}

func TestPiSimultaneousRefresh(t *testing.T) {
	t.Parallel()
	w := newPiWorld(t, "--reply", "Port Amsel", "--refresh-delay", "3s")
	w.signIn(1000)
	own := func() commandOutput {
		return w.runProgram(filepath.Join(w.dir, "bin/pi"), "-p", "--offline", "--no-session", "--no-tools", "--provider", "openai", "--model", "gpt-6.2-sol", "Own session")
	}
	var started, ended time.Time
	var during commandOutput
	res := w.answerProgram("y\n", func(ctx context.Context, _ *os.Process) error {
		for {
			if _, err := os.Stat(w.spy + ".started"); err == nil {
				break
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(20 * time.Millisecond):
			}
		}
		started = time.Now()
		during = own()
		ended = time.Now()
		return nil
	}, evalspanBin, "--json", "1", "run", w.plan)
	after := own()
	if res.exit != 0 || during.exit != 0 || after.exit != 0 || !strings.Contains(during.stdout, "Port Amsel") || !strings.Contains(after.stdout, "Port Amsel") || w.service.count("model", true) != 3 || w.service.count("refresh", true) != 1 || w.service.count("refresh", false) != 0 {
		t.Fatalf("trial: %s, during %+v, after %+v, accepted refreshes %d, refused %d", res.stdout, during, after, w.service.count("refresh", true), w.service.count("refresh", false))
	}
	start, err := os.Stat(w.spy + ".started")
	if err != nil {
		t.Fatal(err)
	}
	end, err := os.Stat(w.spy + ".ended")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range w.service.entries() {
		if entry.Kind == "refresh" && entry.Accepted && entry.Started.After(start.ModTime()) && entry.Started.Before(entry.Time) && started.Before(entry.Time) && started.Before(end.ModTime()) && entry.Started.Before(ended) && entry.Started.Before(end.ModTime()) {
			return
		}
	}
	t.Fatal("the refresh did not overlap both sessions")
}

func (w *piWorld) replay(lines ...string) {
	w.t.Helper()
	stream := w.writeFile("stream.jsonl", strings.Join(lines, "\n")+"\n", 0o600)
	w.writeFile("bin/pi", "#!/bin/sh\n"+piCheckDispatch+"if [ \"$1\" = -p ]; then cat >/dev/null; cat '"+stream+"'; exit 0; fi\nexec installed-pi \"$@\"\n", 0o700)
}

func piReply(model, response, stop, text string) string {
	extra := ""
	if response != "" {
		extra = `,"responseModel":"` + response + `"`
	}
	return `{"role":"assistant","provider":"openai","model":"` + model + `"` + extra + `,"thinkingLevel":"low","stopReason":"` + stop + `","content":[` + text + `],"usage":{"input":3,"output":2,"cacheRead":1,"cacheWrite":0,"cost":{"total":0.5,"totalFromProvider":false}}}`
}

func TestPiResultsFollowWhatItsStreamReports(t *testing.T) {
	t.Parallel()
	good := piReply("gpt-6.2-sol", "", "stop", `{"type":"text","text":"Port Amsel"}`)
	end := func(messages ...string) string {
		return `{"type":"agent_end","messages":[` + strings.Join(messages, ",") + `]}`
	}
	settled := `{"type":"agent_settled","aborted":false}`
	finished := `{"type":"message_end","message":` + good + `}`
	signed := func(signature string) []string {
		part := asJSON(map[string]string{"type": "text", "text": "Port Amsel", "textSignature": signature})
		return []string{end(piReply("gpt-6.2-sol", "", "stop", part)), settled}
	}
	for _, tc := range []struct {
		name, status, answer, model string
		lines                       []string
		input                       int64
	}{
		{name: "completed (control)", status: "completed", answer: "Port Amsel", model: "openai/gpt-6.2-sol", input: 4, lines: []string{end(good), settled}},
		{name: "cut off after a finalized message", status: "incomplete", model: "openai/gpt-6.2-sol", input: 4, lines: []string{finished}},
		{name: "agent end repeats the finalized message", status: "completed", answer: "Port Amsel", model: "openai/gpt-6.2-sol", input: 4, lines: []string{finished, end(good), settled}},
		{name: "agent end omits finalized usage", status: "completed", answer: "Port Amsel", model: "openai/gpt-6.2-sol", input: 4, lines: []string{finished, end(strings.Replace(good, `"usage":`, `"omitted":`, 1)), settled}},
		{name: "agent end contradicts finalized usage", status: "incomplete", model: "openai/gpt-6.2-sol", input: 4, lines: []string{finished, end(strings.Replace(good, `"input":3`, `"input":7`, 1)), settled}},
		{name: "cut off during retry", status: "incomplete", model: "openai/gpt-6.2-sol", input: 8, lines: []string{finished, end(good), finished}},
		{name: "identical replies on separate attempts", status: "completed", answer: "Port Amsel", model: "openai/gpt-6.2-sol", input: 8, lines: []string{finished, end(good), finished, end(good), settled}},
		{name: "conflicting models", status: "adapter error", input: 8, lines: []string{end(piReply("gpt-other", "", "toolUse", `{"type":"text","text":"x"}`), good), settled}},
		{name: "text part without text", status: "incomplete", model: "openai/gpt-6.2-sol", input: 4, lines: []string{end(piReply("gpt-6.2-sol", "", "stop", `{"type":"text"},{"type":"text","text":"Port Amsel"}`)), settled}},
		{name: "a retry ends the agent again", status: "completed", answer: "Port Amsel", model: "openai/gpt-6.2-sol", input: 8, lines: []string{end(piReply("gpt-6.2-sol", "", "error", "")), end(good), settled}},
		{name: "text parts joined as Pi prints them", status: "completed", answer: "Port Amsel", model: "openai/gpt-6.2-sol", input: 4, lines: []string{end(piReply("gpt-6.2-sol", "", "stop", `{"type":"text","text":"\nPort "},{"type":"thinking","thinking":"x"},{"type":"text","text":"Amsel\n"}`)), settled}},
		{name: "commentary isn't the answer", status: "completed", answer: "No", model: "openai/gpt-6.2-sol", input: 4, lines: []string{end(piReply("gpt-6.2-sol", "", "stop", `{"type":"text","text":"Yes? Checking.","textSignature":"{\"v\":1,\"id\":\"a\",\"phase\":\"commentary\"}"},{"type":"text","text":"No","textSignature":"{\"v\":1,\"id\":\"b\",\"phase\":\"final_answer\"}"}`)), settled}},
		{name: "commentary followed by unmarked text", status: "incomplete", model: "openai/gpt-6.2-sol", input: 4, lines: []string{end(piReply("gpt-6.2-sol", "", "stop", `{"type":"text","text":"Checking.","textSignature":"{\"v\":1,\"id\":\"a\",\"phase\":\"commentary\"}"},{"type":"text","text":"Port Amsel"}`)), settled}},
		{name: "opaque legacy ID", status: "completed", answer: "Port Amsel", model: "openai/gpt-6.2-sol", input: 4, lines: signed("msg_abc")},
		{name: "signature without phase", status: "completed", answer: "Port Amsel", model: "openai/gpt-6.2-sol", input: 4, lines: signed(`{"v":1,"id":"a"}`)},
		{name: "malformed signature", status: "incomplete", model: "openai/gpt-6.2-sol", input: 4, lines: signed("{broken")},
		{name: "unknown signature version", status: "incomplete", model: "openai/gpt-6.2-sol", input: 4, lines: signed(`{"v":2,"id":"a"}`)},
		{name: "signature missing ID", status: "incomplete", model: "openai/gpt-6.2-sol", input: 4, lines: signed(`{"v":1,"phase":"final_answer"}`)},
		{name: "unknown phase", status: "incomplete", model: "openai/gpt-6.2-sol", input: 4, lines: signed(`{"v":1,"id":"a","phase":"unknown"}`)},
		{name: "only commentary", status: "incomplete", model: "openai/gpt-6.2-sol", input: 4, lines: []string{end(piReply("gpt-6.2-sol", "", "stop", `{"type":"text","text":"Checking.","textSignature":"{\"v\":1,\"id\":\"a\",\"phase\":\"commentary\"}"}`)), settled}},
		{name: "whitespace-only text", status: "incomplete", model: "openai/gpt-6.2-sol", input: 4, lines: []string{end(piReply("gpt-6.2-sol", "", "stop", `{"type":"text","text":" \n"}`)), settled}},
		{name: "missing abort flag", status: "incomplete", model: "openai/gpt-6.2-sol", input: 4, lines: []string{end(good), `{"type":"agent_settled"}`}},
		{name: "null abort flag", status: "incomplete", model: "openai/gpt-6.2-sol", input: 4, lines: []string{end(good), `{"type":"agent_settled","aborted":null}`}},
		{name: "aborted", status: "incomplete", model: "openai/gpt-6.2-sol", input: 4, lines: []string{end(good), `{"type":"agent_settled","aborted":true}`}},
		{name: "output stops before Pi settles", status: "incomplete", model: "openai/gpt-6.2-sol", input: 4, lines: []string{end(good)}},
		{name: "stopped at the length limit", status: "incomplete", model: "openai/gpt-6.2-sol", input: 4, lines: []string{end(piReply("gpt-6.2-sol", "", "length", `{"type":"text","text":"Port"}`)), settled}},
		{name: "the provider answered with another model", status: "set aside", answer: "Port Amsel", model: "openai/gpt-other", input: 4, lines: []string{end(piReply("gpt-6.2-sol", "gpt-other", "stop", `{"type":"text","text":"Port Amsel"}`)), settled}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newPiWorld(t)
			w.replay(tc.lines...)
			res := w.runAnswering("y\n", "--json", "1", "run", w.plan)
			var data struct {
				Evaluations []struct{ Trials []builtInTrial }
			}
			decodeData(t, parseEnvelope(t, res.commandOutput), &data)
			got := data.Evaluations[0].Trials[0]
			answer, model := "", ""
			if got.Answer != nil {
				answer = *got.Answer
			}
			if got.ReportedModel != nil {
				model = *got.ReportedModel
			}
			var input int64
			if got.Usage != nil && got.Usage.InputTokens != nil {
				input = *got.Usage.InputTokens
			}
			if got.Usage == nil || got.Usage.OutputTokens == nil || *got.Usage.OutputTokens != tc.input/2 || got.Usage.Cost == nil || *got.Usage.Cost != float64(tc.input)/8 {
				t.Errorf("unexpected usage: %s", res.stdout)
			}
			if (tc.status == "incomplete" || tc.status == "adapter error") && (res.exit != 3 || got.Findings[0].Outcome != "inconclusive") {
				t.Errorf("incomplete evidence was graded: exit %d %s", res.exit, res.stdout)
			}
			if got.Status != tc.status || answer != tc.answer || model != tc.model || input != tc.input {
				t.Errorf("status %q, answer %q, model %q, input tokens %d: %s", got.Status, answer, model, input, res.stdout)
			}
		})
	}
}

func TestPiCountsCompactionUsage(t *testing.T) {
	t.Parallel()
	reply := `{"type":"agent_end","messages":[` + piReply("gpt-6.2-sol", "", "stop", `{"type":"text","text":"Port Amsel"}`) + `]}`
	settled := `{"type":"agent_settled","aborted":false}`
	summary := `{"type":"compaction_end","reason":"threshold","result":{"summary":"Earlier turns.","firstKeptEntryId":"e1","tokensBefore":900,"usage":{"input":10,"output":5,"cacheRead":0,"cacheWrite":0,"cost":{"total":1.25,"totalFromProvider":true}}},"aborted":false,"willRetry":false}`
	for _, tc := range []struct {
		name       string
		compaction string
		known      bool
		input      int64
		output     int64
		cost       float64
	}{
		{name: "no compaction (control)", known: true, input: 4, output: 2, cost: 0.5},
		{name: "compaction with usage", compaction: summary, known: true, input: 14, output: 7, cost: 1.75},
		{name: "compaction without usage", compaction: strings.Replace(summary, `"usage":`, `"omitted":`, 1)},
		{name: "failed compaction", compaction: `{"type":"compaction_end","reason":"threshold","aborted":false,"willRetry":false,"errorMessage":"Compaction failed: invented"}`},
		{name: "aborted compaction", compaction: `{"type":"compaction_end","reason":"threshold","aborted":true,"willRetry":false}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newPiWorld(t)
			lines := []string{reply, settled}
			if tc.compaction != "" {
				lines = []string{reply, tc.compaction, settled}
			}
			w.replay(lines...)
			res := w.runAnswering("y\n", "--json", "1", "run", w.plan)
			var data struct {
				Evaluations []struct{ Trials []builtInTrial }
			}
			decodeData(t, parseEnvelope(t, res.commandOutput), &data)
			got := data.Evaluations[0].Trials[0]
			u := got.Usage
			if res.exit != 0 || got.Status != "completed" || u == nil {
				t.Fatalf("exit %d: %s", res.exit, res.stdout)
			}
			known := u.InputTokens != nil && u.OutputTokens != nil && u.Cost != nil
			if known != tc.known || known && (*u.InputTokens != tc.input || *u.OutputTokens != tc.output || *u.Cost != tc.cost || u.Estimated == nil || !*u.Estimated) {
				t.Errorf("usage: %s", res.stdout)
			}
			if !tc.known && (u.InputTokens != nil || u.OutputTokens != nil || u.Cost != nil) {
				t.Errorf("partial usage reported as a total: %s", res.stdout)
			}
		})
	}
}

func TestPiSendsThePreviewedPromptUnchanged(t *testing.T) {
	t.Parallel()
	w := newPiWorld(t, "--reply", "Port Amsel")
	for i, prompt := range []string{"  Port Amsel?  \n", "@not-a-file\t\n", "--approve", "\ufeffPort Amsel?"} {
		w.writeSuite("geo.json", strings.Replace(claudeSuite, `"What is the capital of the invented country Veloria?"`, asJSON(prompt), 1))
		env, _ := w.runJSON("preview", w.plan)
		var preview struct{ Cases []struct{ Prompt string } }
		decodeData(t, env, &preview)
		res := w.runAnswering("y\n", "--json", "1", "run", w.plan)
		trial := decodeResult(t, res.stdout).onlyTrial(t)
		calls := w.service.modelCalls()
		if res.exit != 0 || preview.Cases[0].Prompt != prompt || trial.Asked != prompt || len(calls) != i+1 {
			t.Fatalf("prompt %q: preview %s, result %s, calls %d", prompt, env.Data, res.stdout, len(calls))
		}
		var request struct {
			Input []struct {
				Role    string
				Content json.RawMessage
			}
		}
		if err := json.Unmarshal(calls[i].Body, &request); err != nil {
			t.Fatal(err)
		}
		var texts []string
		for _, message := range request.Input {
			if message.Role == "user" {
				var parts []struct{ Text string }
				if err := json.Unmarshal(message.Content, &parts); err != nil {
					t.Fatal(err)
				}
				for _, part := range parts {
					texts = append(texts, part.Text)
				}
			}
		}
		if !slices.Equal(texts, []string{prompt}) {
			t.Fatalf("want one user message %q, got %q", prompt, texts)
		}
	}
}

func TestPiRunsWithoutClaudeCode(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		reply, outcome string
		exit           int
	}{{"Port Amsel", "passed", 0}, {"Lindmark", "failed", 1}} {
		w := newPiWorld(t, "--reply", tc.reply, "--input-tokens", "17", "--output-tokens", "6")
		if result := w.runProgram("/bin/sh", "-c", "command -v claude"); result.exit == 0 {
			t.Fatal("Claude Code is available")
		}
		res := w.runAnswering("y\n", "--json", "1", "run", w.plan)
		if res.exit != tc.exit {
			t.Fatalf("exit %d: %s %s", res.exit, res.stdout, res.stderr)
		}
		var data struct {
			Evaluations []struct{ Trials []builtInTrial }
		}
		decodeData(t, parseEnvelope(t, res.commandOutput), &data)
		got := data.Evaluations[0].Trials[0]
		if got.Status != "completed" || got.Answer == nil || *got.Answer != tc.reply || got.ReportedModel == nil || *got.ReportedModel != "openai/gpt-6.2-sol" || got.Effort == nil || *got.Effort != "low" || got.Findings[0].Outcome != tc.outcome || !strings.Contains(res.terminal, "no sandbox") {
			t.Fatalf("result: %s, terminal: %s", res.stdout, res.terminal)
		}
		u := got.Usage
		if u == nil || u.InputTokens == nil || *u.InputTokens != 17 || u.OutputTokens == nil || *u.OutputTokens != 6 || u.Cost == nil || u.Estimated == nil || !*u.Estimated {
			t.Errorf("usage: %s", res.stdout)
		}
		calls := w.service.modelCalls()
		if len(calls) != 1 || !calls[0].Authorized || calls[0].Host != "api.openai.com" || !strings.Contains(string(calls[0].Body), "invented country Veloria") || !strings.Contains(string(calls[0].Body), `"model":"gpt-6.2-sol"`) || !strings.Contains(string(calls[0].Body), `"effort":"low"`) {
			t.Fatalf("model calls: %s", asJSON(calls))
		}
	}
}

func TestPiRequiresAnExactModelBeforeConfirmation(t *testing.T) {
	t.Parallel()
	w := newPiWorld(t)
	for _, model := range []string{"openai/sol", "openai/GPT-6.2-sol", "openai/not-in-the-catalog"} {
		plan := w.writePlan("short.json", strings.Replace(piPlan, "openai/gpt-6.2-sol", model, 1))
		env, result := w.runJSON("preview", plan)
		expectError(t, env, result, 2, "plan_invalid")
		res := w.runAnswering("y\n", "--json", "1", "run", plan)
		expectError(t, parseEnvelope(t, res.commandOutput), res.commandOutput, 2, "plan_invalid")
		if strings.Contains(res.terminal, "Launch ") {
			t.Errorf("asked for confirmation for %q: %s", model, res.terminal)
		}
	}
	if len(w.service.entries()) != 0 || len(readSpy(t, w.spy)) != 0 {
		t.Fatal("an inexact model reached the provider or started a trial")
	}
	exact := w.runAnswering("n\n", "--json", "1", "run", w.plan)
	if exact.exit != 5 || !strings.Contains(exact.terminal, "Launch ") || len(w.service.entries()) != 0 || len(readSpy(t, w.spy)) != 0 {
		t.Fatalf("control: the exact model wasn't offered for confirmation: exit %d %s", exact.exit, exact.terminal)
	}
}

func TestPiAcceptsExactCatalogIDsWithSpecialCharacters(t *testing.T) {
	t.Parallel()
	w := newPiWorld(t)
	w.writeFile("home/.pi/agent/auth.json", `{
		"cloudflare-workers-ai":{"type":"api_key","key":"invented","env":{"CLOUDFLARE_ACCOUNT_ID":"invented"}},
		"openrouter":{"type":"api_key","key":"invented"}
	}`, 0o600)
	for _, model := range []string{"cloudflare-workers-ai/@cf/zai-org/glm-5.3", "openrouter/~anthropic/claude-opus-latest"} {
		plan := w.writePlan("exact.json", strings.Replace(piPlan, "openai/gpt-6.2-sol", model, 1))
		env, res := w.runJSON("preview", plan)
		if res.exit != 0 || !env.OK || len(w.service.entries()) != 0 {
			t.Fatalf("preview %q: exit %d %s", model, res.exit, res.stdout)
		}
	}
	env, res := w.runJSON("preview", w.writePlan("near.json", strings.Replace(piPlan, "openai/gpt-6.2-sol", "openrouter/~Anthropic/claude-opus-latest", 1)))
	expectError(t, env, res, 2, "plan_invalid")
}

func TestPiPreviewChecksSignInOffline(t *testing.T) {
	t.Parallel()
	w := newPiWorld(t)
	w.signIn(1000)
	for _, bad := range []string{"gpt-6.2-sol", "openai/--approve", "/gpt-6.2-sol", "openai/", "openai/gpt-6.2-sol:high", "openai/gpt-6.2-sol:off", "amazon-bedrock/amazon.nova-lite-v1:0:high"} {
		env, res := w.runJSON("preview", w.writePlan("bad.json", strings.Replace(piPlan, "openai/gpt-6.2-sol", bad, 1)))
		expectError(t, env, res, 2, "plan_invalid")
	}
	for _, model := range []string{"amazon-bedrock/amazon.nova-lite-v1:0", "cloudflare-workers-ai/@cf/zai-org/glm-5.3", "openrouter/~anthropic/claude-opus-latest"} {
		plan := w.writePlan("exact.json", strings.Replace(piPlan, "openai/gpt-6.2-sol", model, 1))
		env, res := w.runJSON("preview", plan)
		expectError(t, env, res, 5, "harness_signed_out")
	}
	env, res := w.runJSON("preview", w.writePlan("case.json", strings.Replace(piPlan, "openai/", "OpenAI/", 1)))
	expectError(t, env, res, 2, "plan_invalid")
	env, res = w.runJSON("preview", w.plan)
	var data struct {
		Targets []struct {
			Harness struct{ Name, Version string }
			SignIn  struct {
				LoggedIn                     bool
				Method, Billing, APIProvider string
			}
		}
	}
	decodeData(t, env, &data)
	got := data.Targets[0]
	if res.exit != 0 || got.Harness.Name != "Pi" || got.Harness.Version == "" || !got.SignIn.LoggedIn || got.SignIn.Method != "oauth" || got.SignIn.APIProvider != "openai" || got.SignIn.Billing != "billing type not reported" || !strings.Contains(res.stdout, "no sandbox") || !strings.Contains(res.stdout, "requested model") {
		t.Fatalf("preview: exit %d %s", res.exit, res.stdout)
	}
	if !slices.Contains(spyArgs(t, w.spy), "auth check --provider openai --json --no-refresh") {
		t.Errorf("unexpected Pi status command: %v", spyArgs(t, w.spy))
	}
	if err := os.Remove(filepath.Join(w.env["HOME"], ".pi/agent/auth.json")); err != nil {
		t.Fatal(err)
	}
	env, res = w.runJSON("preview", w.plan)
	expectError(t, env, res, 5, "harness_signed_out")
	if got := w.service.entries(); len(got) != 0 {
		t.Errorf("preview contacted fake provider: %+v", got)
	}
}

const piSettled = `{"type":"agent_settled","aborted":false}`

func piAnswer(usage string) string {
	return `{"type":"agent_end","messages":[{"role":"assistant","provider":"openai","model":"gpt-6.2-sol","thinkingLevel":"low","stopReason":"stop","content":[{"type":"text","text":"Port Amsel"}]` + usage + `}]}`
}

func TestPiUsageKeepsEachKnownValue(t *testing.T) {
	t.Parallel()
	retried := `{"type":"agent_end","messages":[{"role":"assistant","provider":"openai","model":"gpt-6.2-sol","thinkingLevel":"low","stopReason":"error","content":[],"usage":{"input":5,"output":1,"cacheRead":0,"cacheWrite":0,"cost":{"total":0.25,"totalFromProvider":false}}}]}`
	compaction := `{"type":"compaction_end","reason":"threshold","result":{"summary":"Earlier turns.","firstKeptEntryId":"e1","tokensBefore":900,"usage":{"input":10,"output":5,"cacheRead":0,"cacheWrite":0,"cost":{"total":1.25,"totalFromProvider":true}}},"aborted":false,"willRetry":false}`
	estimated := `,"usage":{"input":3,"output":2,"cacheRead":1,"cacheWrite":0,"cost":{"total":0.5,"totalFromProvider":false}}`
	for _, tc := range []struct {
		usageCase
		lines []string
	}{
		{usageCase{"zero cost from the provider", `{"inputTokens":4,"outputTokens":2,"cost":0,"estimated":false}`, "  usage: 4 input and 2 output tokens, cost $0\n", "completed", false},
			[]string{piAnswer(`,"usage":{"input":3,"output":2,"cacheRead":1,"cacheWrite":0,"cost":{"total":0,"totalFromProvider":true}}`), piSettled}},
		{usageCase{"estimated cost", `{"inputTokens":4,"outputTokens":2,"cost":0.5,"estimated":true}`, "  usage: 4 input and 2 output tokens, cost $0.5 (estimated)\n", "completed", false},
			[]string{piAnswer(estimated), piSettled}},
		{usageCase{"cost unavailable", `{"inputTokens":4,"outputTokens":2,"cost":null,"estimated":null}`, "  usage: 4 input and 2 output tokens, cost unknown: ", "completed", true},
			[]string{piAnswer(`,"usage":{"input":3,"output":2,"cacheRead":1,"cacheWrite":0,"cost":{}}`), piSettled}},
		{usageCase{"zero input, output missing", `{"inputTokens":0,"outputTokens":null,"cost":0.5,"estimated":true}`, "  usage: 0 input and unknown output tokens, cost $0.5 (estimated)\n", "completed", false},
			[]string{piAnswer(`,"usage":{"input":0,"cost":{"total":0.5}}`), piSettled}},
		{usageCase{"zero output, input missing", `{"inputTokens":null,"outputTokens":0,"cost":0.5,"estimated":true}`, "  usage: unknown input and 0 output tokens, cost $0.5 (estimated)\n", "completed", false},
			[]string{piAnswer(`,"usage":{"output":0,"cacheRead":1,"cost":{"total":0.5}}`), piSettled}},
		{usageCase{"no usage reported", `{"inputTokens":null,"outputTokens":null,"cost":null,"estimated":null}`, "  usage: unknown input and unknown output tokens, cost unknown: ", "completed", true},
			[]string{piAnswer(``), piSettled}},
		{usageCase{"retry and compaction", `{"inputTokens":19,"outputTokens":8,"cost":2,"estimated":true}`, "  usage: 19 input and 8 output tokens, cost $2 (estimated)\n", "completed", false},
			[]string{retried, piAnswer(estimated), compaction, piSettled}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newPiWorld(t)
			w.replay(tc.lines...)
			tc.check(t, w.runAndShowBuiltIn(w.plan))
		})
	}
}

func TestPiKeepsUsageFromAnIncompleteStream(t *testing.T) {
	t.Parallel()
	reply := `{"type":"agent_end","messages":[` + piReply("gpt-6.2-sol", "", "stop", `{"type":"text","text":"Port Amsel"}`) + `]}`
	for _, tc := range []struct {
		keptUsageCase
		lines []string
	}{
		{keptUsageCase{"complete (control)", "completed", false}, []string{reply, piSettled}},
		{keptUsageCase{"output stops before Pi settles", "incomplete", true}, []string{reply}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newPiWorld(t)
			w.replay(tc.lines...)
			tc.check(t, w.runAndShowBuiltIn(w.plan), `{"inputTokens":4,"outputTokens":2,"cost":0.5,"estimated":true}`, true)
		})
	}
}

func TestPiStartsFromNoisyZshenv(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		setup string
		want  string
	}{
		{name: "noisy zshenv", setup: "printf 'echo hello from zshenv\\necho err from zshenv >&2\\nexport EVAL_FROM_ZSHENV=loaded\\n' > \"$HOME/.zshenv\"\n", want: "loaded"},
		{name: "no zshenv (control)", setup: "true\n", want: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newPiWorld(t, "--reply", "Port Amsel")
			w.writeFile("setup.sh", tc.setup, 0o600)
			w.writeSuite("geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "setup":"setup.sh",`, 1))
			res := w.runAnswering("y\n", "--json", "1", "run", w.plan)
			r := decodeResult(t, res.stdout)
			trial := r.onlyTrial(t)
			if res.exit != 0 || trial.Status != "completed" || trial.Findings[0].Outcome != "passed" {
				t.Fatalf("exit %d, trial %+v", res.exit, trial)
			}
			assertCleanHarnessOutput(t, r.Folder, "{", "from zshenv")
			launches := readSpy(t, w.spy)
			if len(launches) != 1 || launches[0].env["EVAL_FROM_ZSHENV"] != tc.want {
				t.Errorf("launches = %+v, want EVAL_FROM_ZSHENV=%q", launches, tc.want)
			}
		})
	}
}
