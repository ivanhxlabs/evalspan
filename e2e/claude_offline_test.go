package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const signedIn = `echo '{"loggedIn":true,"authMethod":"claude.ai","subscriptionType":"pro","apiProvider":"firstParty"}'`
const goodResult = `echo '{"type":"result","is_error":false,"result":"Port Amsel"}'`

func offlineClaude(t *testing.T, auth, prompt, fields string) (*claudeWorld, string) {
	t.Helper()
	needClaude(t)
	s := newSandbox(t)
	w := &claudeWorld{sandbox: s, bin: filepath.Join(s.dir, "bin")}
	w.env["TMPDIR"] = neutralTemp(t)
	w.env["PATH"] = w.bin + ":/usr/bin:/bin"
	w.writeFile("bin/claude", `#!/bin/sh
set -eu
log=${0%/*}
case "$1" in
--version) echo 2.1.352 ;;
auth) `+auth+` ;;
-p) if [ -n "${ANTHROPIC_BASE_URL:-}" ]; then exec '`+claudeBin+`' "$@"; fi
    echo "$HOME" >> "$log/prompts"
    cat >/dev/null
    `+prompt+` ;;
*) exit 2 ;;
esac
`, 0o700)
	suite := strings.Replace(claudeSuite, `"id": 7,`, `"id": 7,`+fields, 1)
	return w, w.writePlan("plan.json", claudePlan(w.writeSuite("evals/geo.json", suite), ""))
}

func TestClaudeRequiresTheConfirmedSignIn(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, next, breakLink, status string
		exit, prompts                 int
	}{
		{name: "method changed", next: `{"loggedIn":true,"authMethod":"api_key","subscriptionType":"pro","apiProvider":"firstParty"}`, status: "setup error", exit: 3},
		{name: "billing changed", next: `{"loggedIn":true,"authMethod":"claude.ai","subscriptionType":"max","apiProvider":"firstParty"}`, status: "setup error", exit: 3},
		{name: "provider changed", next: `{"loggedIn":true,"authMethod":"claude.ai","subscriptionType":"pro","apiProvider":"bedrock"}`, status: "setup error", exit: 3},
		{name: "changed and cleanup failed", next: `{"loggedIn":true,"authMethod":"api_key","subscriptionType":"pro","apiProvider":"firstParty"}`,
			breakLink: `rm "$HOME/.claude"; mkdir "$HOME/.claude"; `, status: "setup error", exit: 3},
		{name: "kept fixed (control)", next: `{"loggedIn":true,"authMethod":"claude.ai","subscriptionType":"pro","apiProvider":"firstParty"}`, status: "completed", prompts: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w, plan := offlineClaude(t, `if test -e "$log/checked"; then echo "$HOME" > "$log/home"; `+tc.breakLink+`echo '`+tc.next+`'; else touch "$log/checked"; `+signedIn+`; fi`, goodResult, "")
			kept := keepSignIn(w)
			res, trial := w.runBuiltIn(plan)
			if res.exit != tc.exit || trial.Status != tc.status || !strings.Contains(res.terminal, "provider: firstParty") {
				t.Fatalf("exit %d, %+v", res.exit, trial)
			}
			if tc.status == "setup error" && !strings.Contains(trial.Problem, "changed after confirmation") {
				t.Errorf("problem %q doesn't name the changed sign-in", trial.Problem)
			}
			assertPromptsAndCleanup(t, w, kept, tc.prompts, tc.breakLink != "", trial.Problem)
		})
	}
}

func readTrimmed(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil || strings.TrimSpace(string(data)) == "" {
		t.Fatalf("read %s: %q, %v", path, data, err)
	}
	return strings.TrimSpace(string(data))
}

func keepSignIn(w *claudeWorld) []string {
	return []string{
		w.writeHome(".claude/.credentials.json", "maintainer\n"),
		w.writeHome("Library/Keychains/login.keychain-db", "maintainer\n"),
	}
}

func assertPromptsAndCleanup(t *testing.T, w *claudeWorld, kept []string, wantPrompts int, cleanupFails bool, problem string) {
	t.Helper()
	log, err := os.ReadFile(filepath.Join(w.bin, "prompts"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if n := strings.Count(string(log), "\n"); n != wantPrompts {
		t.Fatalf("%d prompt launches, want %d", n, wantPrompts)
	}
	trialHome := readTrimmed(t, filepath.Join(w.bin, "home"))
	if cleanupFails && !strings.Contains(problem, trialHome+"/.claude") {
		t.Errorf("problem %q doesn't report the cleanup failure", problem)
	}
	for _, path := range kept {
		if data, err := os.ReadFile(path); err != nil || string(data) != "maintainer\n" {
			t.Errorf("the maintainer's sign-in at %s changed: %q, %v", path, data, err)
		}
	}
	if _, err := os.Lstat(trialHome); !os.IsNotExist(err) {
		t.Errorf("trial home %s not removed: %v", trialHome, err)
	}
}

func TestClaudeOnlyCountsFilesCreatedAfterSignIn(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, auth, fields string
	}{
		{"created by sign-in", `touch preflight; ` + signedIn, ""},
		{"created by setup", signedIn, `"setup":"setup.sh",`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w, plan := offlineClaude(t, tc.auth, `touch prompted; `+goodResult, "")
			w.writeFile("evals/setup.sh", "touch preflight\n", 0o600)
			w.writeSuite("evals/geo.json", suiteWith(tc.fields, `{"name":"auth","type":"file_exists","path":"preflight"},
		{"name":"prompt","type":"file_exists","path":"prompted"}`))
			res, trial := w.runBuiltIn(plan)
			if res.exit != 1 || trial.Findings[0].Outcome != "failed" || trial.Findings[1].Outcome != "passed" {
				t.Fatalf("exit %d, trial %+v", res.exit, trial)
			}
		})
	}
}

func TestClaudeOversizedFinalResultInvalidatesEarlierAnswer(t *testing.T) {
	t.Parallel()
	w, plan := offlineClaude(t, signedIn, goodResult+`
printf '{"type":"result","is_error":true,"result":"'
dd if=/dev/zero bs=1048576 count=64 2>/dev/null | tr '\000' x
echo '"}'`, "")
	res, trial := w.runBuiltIn(plan)
	if res.exit != 3 || trial.Status != "incomplete" || trial.Answer != nil || trial.Findings[0].Outcome != "inconclusive" || trial.Problem == "" {
		t.Fatalf("exit %d, trial %+v", res.exit, trial)
	}
}

func TestClaudeSettingsComeFromInitialization(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		tools string
		exit  int
	}{
		{`["Read"]`, 0},
		{`"Read"`, 3},
	} {
		w, plan := offlineClaude(t, signedIn, `echo '{"type":"system","subtype":"init","tools":`+tc.tools+`,"skills":[],"permissionMode":"plan"}'
`+goodResult, "")
		res, trial := w.runBuiltIn(plan)
		if res.exit != tc.exit || tc.exit == 3 && trial.Status != "adapter error" {
			t.Errorf("tools %s: exit %d, trial %+v", tc.tools, res.exit, trial)
		}
	}
}

func TestClaudeRepeatedResultsMustAgree(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		last   string
		status string
	}{
		{`{"is_error":false,"result":"Port Amsel","extra":{"ok":true}}`, "completed"},
		{`{"is_error":false,"result":"Other"}`, "adapter error"},
		{`{"is_error":true,"result":"failure"}`, "incomplete"},
		{`{"is_error":true,"is_error":false,"result":"Port Amsel"}`, "incomplete"},
		{`{"is_error":false,"result":"Port Amsel","usage":{"input_tokens":1,"input_tokens":2}}`, "incomplete"},
	} {
		w, plan := offlineClaude(t, signedIn, goodResult+`; echo '{"type":"result",`+tc.last[1:]+`'`, "")
		res, trial := w.runBuiltIn(plan)
		if trial.Status != tc.status || (tc.status == "completed" && res.exit != 0) ||
			(tc.status != "completed" && (res.exit != 3 || trial.Answer != nil || trial.Findings[0].Outcome != "inconclusive")) {
			t.Errorf("%s: exit %d, trial %+v", tc.last, res.exit, trial)
		}
	}
}

func TestClaudeNeedsAnExplicitValidFinalSuccess(t *testing.T) {
	t.Parallel()
	for _, fields := range []string{``, `,"is_error":null`, `,"is_error":"false"`, `,"is_error":true,"usage":{"input_tokens":"bad"}`} {
		w, plan := offlineClaude(t, signedIn, goodResult+`;
echo '{"type":"result","result":"Port Amsel"`+fields+`}'`, "")
		res, trial := w.runBuiltIn(plan)
		if res.exit != 3 || trial.Answer != nil || trial.Findings[0].Outcome != "inconclusive" {
			t.Errorf("%s: exit %d, trial %+v", fields, res.exit, trial)
		}
	}
}

func TestASetupScriptSwappedAfterThePreviewNeverRunsOnClaudeCode(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		auth string
		want string
		exit int
	}{
		{"swapped for an outward link", `ln -sf "$log/replacement" "$log/../evals/setup.sh"; ` + signedIn, "", 3},
		{"untouched (control)", signedIn, "original\noriginal\n", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w, plan := offlineClaude(t, tc.auth, goodResult, `"setup":"setup.sh","runs":2,`)
			log := filepath.Join(w.dir, "setup-log")
			w.writeFile("evals/setup.sh", "echo original >> '"+log+"'\n", 0o600)
			w.writeFile("bin/replacement", "echo replaced >> '"+log+"'\n", 0o600)
			res := w.runAnswering("y\n", "run", plan)
			data, _ := os.ReadFile(log)
			if string(data) != tc.want || res.exit != tc.exit {
				t.Fatalf("setup log %q, exit %d: %s %s", data, res.exit, res.stdout, res.stderr)
			}
			if tc.exit != 0 && (strings.Count(res.stdout, "trial: setup error") != 2 || !strings.Contains(res.stdout, "leaves the suite's folder")) {
				t.Errorf("expected two setup errors for the swapped script:\n%s", res.stdout)
			}
		})
	}
}

func TestInterruptedTrialCleansUpBeforeExiting(t *testing.T) {
	t.Parallel()
	w, plan := offlineClaude(t, signedIn, `owner=$(ps -o ppid= -p "$PPID" | tr -d ' '); kill -INT "$owner"; exec sleep 15`, `"runs":2,`)
	res := w.runAnswering("y\n", "--json", "1", "run", plan)
	expectError(t, parseEnvelope(t, res.commandOutput), res.commandOutput, 6, "batch_interrupted")
	assertTrialRemoved(t, w)
}

func TestInterruptedTrialReportsLinkCleanupFailure(t *testing.T) {
	t.Parallel()
	w, plan := offlineClaude(t, signedIn, `rm "$HOME/.claude"; mkdir "$HOME/.claude"
owner=$(ps -o ppid= -p "$PPID" | tr -d ' ')
kill -INT "$owner"; exec sleep 15`, "")
	res := w.runAnswering("y\n", "--json", "1", "run", plan)
	env := parseEnvelope(t, res.commandOutput)
	expectError(t, env, res.commandOutput, 6, "batch_interrupted")
	if !strings.Contains(env.Error.Message, "/.claude") {
		t.Fatalf("missing cleanup failure: %s", res.stdout)
	}
	assertTrialRemoved(t, w)
}

func TestRawOutputStorageFailureStopsTheBatch(t *testing.T) {
	t.Parallel()
	w, plan := offlineClaude(t, signedIn, `dd if=/dev/zero bs=1024 count=512; `+goodResult, `"runs":2,`)
	w.env["EVALSPAN_HOME"] += "\nprivate"
	res := w.answerProgram("y\n", nil, "/bin/sh", "-c", `ulimit -f 128 && exec "$@"`, "limit", evalspanBin, "--json", "1", "run", plan)
	expectError(t, parseEnvelope(t, res.commandOutput), res.commandOutput, 6, "batch_unwritable")
	assertTrialRemoved(t, w)
}

func assertTrialRemoved(t *testing.T, w *claudeWorld) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(w.bin, "prompts"))
	if err != nil || strings.Count(string(data), "\n") != 1 {
		t.Fatalf("expected one prompt launch, got %q: %v", data, err)
	}
	if _, err := os.Lstat(strings.TrimSpace(string(data))); !os.IsNotExist(err) {
		t.Fatalf("trial home not removed: %q, %v", data, err)
	}
}

func TestInvalidEnvironmentValuesAreRejectedBeforeSetup(t *testing.T) {
	t.Parallel()
	w, plan := offlineClaude(t, signedIn, goodResult, `"env":{"EVAL_X":"SECRET\u0000"},`)
	env, res := w.runJSON("preview", plan)
	expectError(t, env, res, 2, "case_invalid")
	if strings.Contains(res.stdout+res.stderr, "SECRET") || !strings.Contains(env.Error.Message, "EVAL_X") {
		t.Fatalf("the error should identify only the name: %s", res.stdout)
	}
}

func TestClaudeProgramEscapesOnlyForDisplay(t *testing.T) {
	t.Parallel()
	w, _ := offlineClaude(t, signedIn, goodResult, "")
	dir := w.bin + "\x1b[31m"
	if err := os.Rename(w.bin, dir); err != nil {
		t.Fatal(err)
	}
	w.env["PATH"] = dir + ":/usr/bin:/bin"
	plain := w.run("adapter", "list")
	env, res := w.runJSON("adapter", "list")
	if plain.exit != 0 || res.exit != 0 || strings.Contains(plain.stdout, "\x1b") || !strings.Contains(plain.stdout, `\x1b[31m`) || !strings.Contains(string(env.Data), `\u001b[31m`) {
		t.Errorf("plain: %q, JSON: %s", plain.stdout, res.stdout)
	}
}

func TestClaudeStatusMustEstablishSignIn(t *testing.T) {
	t.Parallel()
	for _, status := range []string{"{", "{}", `{"loggedIn":null}`, `{"loggedIn":"yes"}`, `{"loggedIn":false,"loggedIn":true}`} {
		w, plan := offlineClaude(t, "echo '"+status+"'", goodResult, "")
		env, res := w.runJSON("preview", plan)
		expectError(t, env, res, 5, "harness_signed_out")
	}
}

func TestClaudeTmpIsShortPrivateAndRemoved(t *testing.T) {
	t.Parallel()
	probe := `test -d "$CLAUDE_CODE_TMPDIR" && test "$CLAUDE_CODE_TMPDIR" != "$TMPDIR" || exit 1
ls -ld "$CLAUDE_CODE_TMPDIR" | grep -q '^drwx------' || exit 1
echo "$CLAUDE_CODE_TMPDIR" >> "$log/temps"; `
	w, plan := offlineClaude(t, probe+signedIn, probe+goodResult, "")
	res, trial := w.runBuiltIn(plan)
	if res.exit != 0 {
		t.Fatalf("exit %d, trial %+v", res.exit, trial)
	}
	assertTrialRemoved(t, w)
	data, err := os.ReadFile(filepath.Join(w.bin, "temps"))
	dirs := strings.Fields(string(data))
	if err != nil || len(dirs) != 3 || dirs[0] == dirs[1] || dirs[1] != dirs[2] {
		t.Fatalf("preview, status and launch directories: %q, %v", data, err)
	}
	for _, dir := range dirs {
		if _, err := os.Stat(dir); !os.IsNotExist(err) || len(dir) > 21 {
			t.Errorf("expected a short private directory removed after use: %q, %v", dir, err)
		}
	}
}

func TestClaudeRefusesBrokenTempPaths(t *testing.T) {
	t.Parallel()
	w, plan := offlineClaude(t, signedIn, goodResult, "")
	for _, tmp := range []string{w.bin + "/missing", w.bin + "/claude/.."} {
		w.env["TMPDIR"] = tmp
		env, res := w.runJSON("preview", plan)
		expectError(t, env, res, 6, "harness_unavailable")
	}
}

func TestClaudeCountsCacheTokensOnlyWithKnownValidInput(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		usage, status, input string
	}{
		{`"input_tokens":3,"cache_read_input_tokens":4,"cache_creation_input_tokens":5`, "completed", "12"},
		{`"input_tokens":0`, "completed", "0"},
		{`"cache_read_input_tokens":4`, "completed", "null"},
		{`"input_tokens":-1`, "adapter error", ""},
		{`"input_tokens":3,"cache_creation_input_tokens":-1`, "adapter error", ""},
		{`"input_tokens":9223372036854775807,"cache_read_input_tokens":1`, "adapter error", ""},
	} {
		w, plan := offlineClaude(t, signedIn, `echo '{"type":"result","is_error":false,"result":"Port Amsel","usage":{`+tc.usage+`}}'`, "")
		res, trial := w.runBuiltIn(plan)
		if trial.Status != tc.status || tc.input != "" && (trial.Usage == nil || asJSON(trial.Usage.InputTokens) != tc.input) {
			t.Errorf("usage %s: %s", tc.usage, res.stdout)
		}
	}
}

func TestClaudeKeepsUsageWhenModelsConflict(t *testing.T) {
	t.Parallel()
	w, plan := offlineClaude(t, signedIn, `echo '{"type":"assistant","message":{"model":"a"}}'
echo '{"type":"assistant","message":{"model":"b"}}'
echo '{"type":"result","is_error":false,"result":"Port Amsel","usage":{"input_tokens":8,"output_tokens":2},"total_cost_usd":0.01}'`, "")
	res, trial := w.runBuiltIn(plan)
	u := trial.Usage
	if res.exit != 3 || trial.Status != "adapter error" || u == nil || u.Cost == nil || *u.Cost != 0.01 || u.InputTokens == nil || *u.InputTokens != 8 || u.OutputTokens == nil || *u.OutputTokens != 2 {
		t.Fatalf("exit %d, trial %+v, usage %+v", res.exit, trial, u)
	}
	assertTrialRemoved(t, w)
}

func TestClaudeReportsBothSignInAndCleanupFailures(t *testing.T) {
	t.Parallel()
	w, plan := offlineClaude(t, `echo "$HOME" > "$log/home"; rm "$HOME/.claude"; mkdir "$HOME/.claude"; echo '{"loggedIn":false}'`, goodResult, "")
	env, res := w.runJSON("preview", plan)
	expectError(t, env, res, 5, "harness_signed_out")
	data, err := os.ReadFile(filepath.Join(w.bin, "home"))
	home := strings.TrimSpace(string(data))
	if err != nil || home == "" || !strings.Contains(env.Error.Message, home+"/.claude") {
		t.Fatalf("missing cleanup location: %s (%v)", res.stdout, err)
	}
}

func TestClaudeCleanupCannotFollowAReplacedHome(t *testing.T) {
	t.Parallel()
	w, plan := offlineClaude(t, signedIn, `mkdir "$log/other"
ln -s "$(readlink "$HOME/.claude")" "$log/other/.claude"
mv "$HOME" "$HOME.old"
ln -s "$log/other" "$HOME"
`+goodResult, "")
	res, trial := w.runBuiltIn(plan)
	if res.exit != 3 || trial.Status != "adapter error" {
		t.Fatalf("replaced home: exit %d, %+v", res.exit, trial)
	}
	if target, err := os.Readlink(filepath.Join(w.bin, "other", ".claude")); err != nil || target != filepath.Join(w.home(), ".claude") {
		t.Fatalf("unrelated link changed: %q, %v", target, err)
	}
}

func TestClaudeReportsBothExecutionAndCleanupFailures(t *testing.T) {
	t.Parallel()
	w, plan := offlineClaude(t, signedIn, `rm "$HOME/.claude"; mkdir "$HOME/.claude"
echo '{"type":"result","is_error":true,"result":"MARK-failed"}'
exit 1`, "")
	res, trial := w.runBuiltIn(plan)
	data, err := os.ReadFile(filepath.Join(w.bin, "prompts"))
	home := strings.TrimSpace(string(data))
	if res.exit != 3 || err != nil || home == "" || !strings.Contains(trial.Problem, home+"/.claude") || !strings.Contains(trial.Problem, "MARK-failed") {
		t.Fatalf("expected the execution error and cleanup location: %s (%v)", res.stdout, err)
	}
}

func TestClaudeDescendantCannotKeepTheTrialOpen(t *testing.T) {
	t.Parallel()
	for _, code := range []string{"0", "7"} {
		t.Run("exit-"+code, func(t *testing.T) {
			t.Parallel()
			w, plan := offlineClaude(t, signedIn, `(sleep 0.6; touch "$log/survived"; sleep 15) &
`+goodResult+`; exit `+code, "")
			start := time.Now()
			res, trial := w.runBuiltIn(plan)
			assertTrialRemoved(t, w)
			if res.exit != 3 || trial.Answer != nil || trial.Status != "incomplete" || time.Since(start) > 10*time.Second ||
				code != "0" && !strings.Contains(trial.Problem, "exit status "+code) {
				t.Fatalf("inherited pipe: exit %d after %s, %+v", res.exit, time.Since(start), trial)
			}
			time.Sleep(800 * time.Millisecond)
			if _, err := os.Stat(filepath.Join(w.bin, "survived")); !os.IsNotExist(err) {
				t.Fatalf("descendant survived: %v", err)
			}
		})
	}
}

func TestClaudeNeverPromptsWithoutAnInitialWorkspace(t *testing.T) {
	t.Parallel()
	recordHome := `echo "$HOME" > "$log/home"; `
	for _, tc := range []struct {
		name, auth, status string
		exit               int
		prompts            int
		cleanupFails       bool
	}{
		{name: "unreadable after sign-in", auth: `mkdir -p locked && chmod 000 locked; ` + recordHome + signedIn, status: "setup error", exit: 3},
		{name: "unreadable and cleanup failed", auth: `if test -e "$log/checked"; then mkdir -p locked && chmod 000 locked; ` + recordHome +
			`rm "$HOME/.claude"; mkdir "$HOME/.claude"; else touch "$log/checked"; fi; ` + signedIn, status: "setup error", exit: 3, cleanupFails: true},
		{name: "readable (control)", auth: `mkdir -p open; ` + recordHome + signedIn, status: "completed", prompts: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if tc.prompts == 0 && os.Geteuid() == 0 {
				t.Skip("root can read a directory even with mode 000")
			}
			w, plan := offlineClaude(t, tc.auth, goodResult, "")
			kept := keepSignIn(w)
			res, trial := w.runBuiltIn(plan)
			if res.exit != tc.exit || trial.Status != tc.status {
				t.Fatalf("exit %d, trial %+v", res.exit, trial)
			}
			if tc.prompts == 0 && (trial.Findings[0].Outcome != "inconclusive" || !strings.Contains(trial.Problem, "listed before the trial")) {
				t.Errorf("findings %+v, problem %q", trial.Findings, trial.Problem)
			}
			assertPromptsAndCleanup(t, w, kept, tc.prompts, tc.cleanupFails, trial.Problem)
		})
	}
}

func TestClaudeWorkspaceUncomparableAfterLaunchIsAGraderError(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, prompt, outcome, created string
	}{
		{"unreadable after the prompt", `touch prompted; mkdir locked && chmod 000 locked; `, "grader error", "null"},
		{"readable (control)", `touch prompted; `, "passed", `["prompted"]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if tc.created == "null" && os.Geteuid() == 0 {
				t.Skip("root can read a directory even with mode 000")
			}
			w, plan := offlineClaude(t, signedIn, tc.prompt+goodResult, "")
			w.writeSuite("evals/geo.json", suiteWith("", `{"name":"prompt","type":"file_exists","path":"prompted"},
		{"name":"answer","type":"regex","pattern":"Port Amsel"}`))
			res, trial := w.runBuiltIn(plan)
			if trial.Status != "completed" || string(trial.Created) != tc.created || trial.Findings[0].Outcome != tc.outcome || trial.Findings[1].Outcome != "passed" {
				t.Fatalf("exit %d, created %s, trial %+v", res.exit, trial.Created, trial)
			}
			if tc.created == "null" && (res.exit != 3 || !strings.Contains(trial.Problem, "compared after the trial")) {
				t.Errorf("exit %d, problem %q", res.exit, trial.Problem)
			}
		})
	}
}

func TestClaudeChangedFileStorageFailureStopsTheBatch(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, tamper string
		exit         int
	}{
		{"destination taken", `(cd "$log/../evalspan-home/batches"/*/attempts/1 && touch changed-files); `, 6},
		{"destination free (control)", "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w, plan := offlineClaude(t, signedIn, tc.tamper+`touch prompted; `+goodResult, "")
			w.writeSuite("evals/geo.json", suiteWith("", `{"name":"prompt","type":"file_exists","path":"prompted"}`))
			res := w.runAnswering("y\n", "--json", "1", "run", plan)
			env := parseEnvelope(t, res.commandOutput)
			if tc.exit == 6 {
				expectError(t, env, res.commandOutput, 6, "batch_unwritable")
				assertTrialRemoved(t, w)
				return
			}
			if res.exit != 0 || decodeResult(t, res.stdout).Counts["passed"] != 1 {
				t.Fatalf("exit %d: %s", res.exit, res.stdout)
			}
		})
	}
}

func TestClaudeSavesNewAndRewrittenFilesButNotLinks(t *testing.T) {
	t.Parallel()
	w, plan := offlineClaude(t, `echo before > kept; echo old > notes; `+signedIn,
		`echo rewritten > notes; mkdir out; printf 'new\0bytes' > out/report.bin; ln -s kept alias; mkfifo pipe; `+goodResult, "")
	w.writeSuite("evals/geo.json", suiteWith("", `{"name":"new","type":"file_exists","path":"out/report.bin"},
		{"name":"rewritten","type":"file_exists","path":"notes","exists":false},
		{"name":"link","type":"file_exists","path":"alias","exists":false}`))
	res := w.runAnswering("y\n", "--json", "1", "run", plan)
	r := decodeResult(t, res.stdout)
	if res.exit != 0 || r.Counts["passed"] != 3 {
		t.Fatalf("exit %d: %s", res.exit, res.stdout)
	}
	base := filepath.Join(r.Folder, "attempts/1/changed-files")
	for name, want := range map[string]string{"out/report.bin": "new\x00bytes", "notes": "rewritten\n"} {
		if data, err := os.ReadFile(filepath.Join(base, name)); err != nil || string(data) != want {
			t.Errorf("saved %s = %q, %v", name, data, err)
		}
	}
	for _, name := range []string{"kept", "alias", "pipe"} {
		if _, err := os.Lstat(filepath.Join(base, name)); !os.IsNotExist(err) {
			t.Errorf("unexpected saved %s: %v", name, err)
		}
	}
}

func TestClaudeUsageKeepsEachKnownValue(t *testing.T) {
	t.Parallel()
	result := func(fields string) string {
		return `echo '{"type":"result","is_error":false,"result":"Port Amsel","terminal_reason":"completed"` + fields + `}'`
	}
	for _, tc := range []struct {
		usageCase
		stream string
	}{
		{usageCase{"zero cost", `{"inputTokens":12,"outputTokens":2,"cost":0,"estimated":true}`, "  usage: 12 input and 2 output tokens, cost $0 (estimated)\n", "completed", false},
			result(`,"usage":{"input_tokens":3,"cache_read_input_tokens":4,"cache_creation_input_tokens":5,"output_tokens":2},"total_cost_usd":0`)},
		{usageCase{"cost unavailable", `{"inputTokens":12,"outputTokens":2,"cost":null,"estimated":null}`, "  usage: 12 input and 2 output tokens, cost unknown: ", "completed", true},
			result(`,"usage":{"input_tokens":3,"cache_read_input_tokens":4,"cache_creation_input_tokens":5,"output_tokens":2}`)},
		{usageCase{"zero input, output missing", `{"inputTokens":0,"outputTokens":null,"cost":0.01,"estimated":true}`, "  usage: 0 input and unknown output tokens, cost $0.01 (estimated)\n", "completed", false},
			result(`,"usage":{"input_tokens":0},"total_cost_usd":0.01`)},
		{usageCase{"zero output, input missing", `{"inputTokens":null,"outputTokens":0,"cost":0.01,"estimated":true}`, "  usage: unknown input and 0 output tokens, cost $0.01 (estimated)\n", "completed", false},
			result(`,"usage":{"cache_read_input_tokens":4,"output_tokens":0},"total_cost_usd":0.01`)},
		{usageCase{"no usage", `null`, "  usage: unknown: ", "incomplete", true}, `echo '{"type":"assistant","message":{"model":"claude-veloria-1"}}'`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w, plan := offlineClaude(t, signedIn, tc.stream, "")
			tc.check(t, w.runAndShowBuiltIn(plan))
		})
	}
}

func TestClaudeKeepsUsageFromAnIncompleteStream(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		keptUsageCase
		secondModel string
	}{
		{keptUsageCase{"complete (control)", "completed", false}, "claude-veloria-1"},
		{keptUsageCase{"conflicting models", "adapter error", true}, "claude-veloria-2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			stream := `echo '{"type":"assistant","message":{"model":"claude-veloria-1"}}'
echo '{"type":"assistant","message":{"model":"` + tc.secondModel + `"}}'
echo '{"type":"result","is_error":false,"result":"Port Amsel","usage":{"input_tokens":8,"output_tokens":2},"total_cost_usd":0.01}'`
			w, plan := offlineClaude(t, signedIn, stream, "")
			tc.check(t, w.runAndShowBuiltIn(plan), `{"inputTokens":8,"outputTokens":2,"cost":0.01,"estimated":true}`, true)
		})
	}
}

func TestClaudeOfflineNoisyZshenv(t *testing.T) {
	t.Parallel()
	probe := fdProbeLines + `printf '%s env=%s fd3=%s fd1=%s\n' "$1" "${EVAL_FROM_ZSHENV:-}" "$fd3" "$fd1" >> "$log/calls"` + "\n"
	for _, tc := range []struct {
		name    string
		setup   string
		wantEnv string
	}{
		{name: "noisy zshenv", setup: "printf 'echo MARK-zshenv-stdout\\necho MARK-zshenv-stderr >&2\\nexport EVAL_FROM_ZSHENV=loaded\\n' > \"$HOME/.zshenv\"\n", wantEnv: "loaded"},
		{name: "no zshenv (control)", setup: "true\n", wantEnv: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w, plan := offlineClaude(t, probe+signedIn, probe+goodResult, `"setup":"setup.sh",`)
			w.writeFile("evals/setup.sh", tc.setup, 0o600)
			res, trial := w.runBuiltIn(plan)
			if res.exit != 0 || trial.Status != "completed" || trial.Findings[0].Outcome != "passed" {
				t.Fatalf("exit %d, trial %+v", res.exit, trial)
			}
			r := decodeResult(t, res.stdout)
			raw, err := os.ReadFile(filepath.Join(r.Folder, "attempts/1/harness-output"))
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(raw), "MARK-zshenv") || !strings.HasPrefix(string(raw), `{"type":"result"`) {
				t.Errorf("harness-output polluted: %q", raw)
			}
			calls, err := os.ReadFile(filepath.Join(w.bin, "calls"))
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{
				"auth env=" + tc.wantEnv + " fd3=closed fd1=open",
				"-p env=" + tc.wantEnv + " fd3=closed fd1=open",
			} {
				if !strings.Contains(string(calls), want) {
					t.Errorf("calls missing %q:\n%s", want, calls)
				}
			}
		})
	}
}
