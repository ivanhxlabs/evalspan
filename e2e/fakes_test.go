package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

const statefulFakeScript = `#!/bin/sh
set -eu
state_dir=$(cd "$(dirname "$0")/.." && pwd -P)
count=0
if [ -f "$state_dir/count" ]; then
  count=$(cat "$state_dir/count")
fi
count=$((count + 1))
printf '%s\n' "$count" > "$state_dir/count"
printf 'call-%s:%s\n' "$count" "$*" >> "$state_dir/calls.log"
printf 'call-%s:%s\n' "$count" "$*"
`

const twoCaseFakesSuite = `{
  "version": 1,
  "evals": [
    {
      "id": 7,
      "name": "deploys release",
      "prompt": "Deploy Veloria.",
      "checks": [
        {"name": "names-capital", "type": "regex", "pattern": "Port Amsel"}
      ]
    },
    {
      "id": 8,
      "name": "reads docs",
      "prompt": "Name the capital of Veloria.",
      "checks": [
        {"name": "names-capital", "type": "regex", "pattern": "Port Amsel"}
      ]
    }
  ]
}`

func TestPolicyFakesPreviewAndValidation(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newReplayAdapter("replay", answerEvents("Port Amsel"), "", 0)
	replay.register("replay")
	s.writeFile("fakes/deploy.sh", "#!/bin/sh\necho fake-deploy\n", 0o700)
	s.writeFile("notes/answers.md", "MARK-private-answer\n", 0o600)
	s.writeHome(".codex/auth.json", `{"auth_mode":"chatgpt"}`)
	suite := s.writeSuite("evals/geo.json", twoCaseFakesSuite)

	validPlan := `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "` + suite + `"}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1"}},
  "policy": {
    "privateFiles": ["notes/answers.md"],
    "fakes": [
      {"operation": "deploy release", "command": "span-deploy", "program": "fakes/deploy.sh"},
      {"operation": "publish package", "command": "span-publish", "path": ".fake-pub/bin/span-publish", "cases": ["geo:7"]}
    ]
  }
}`
	planPath := s.writePlan("plan.json", validPlan)
	env, res := s.runJSON("preview", planPath)
	if res.exit != 0 || !env.OK {
		t.Fatalf("preview: exit %d\nstdout: %s\nstderr: %s", res.exit, res.stdout, res.stderr)
	}
	var data struct {
		Fakes []struct {
			Operation string   `json:"operation"`
			Command   string   `json:"command"`
			Source    string   `json:"source"`
			Program   string   `json:"program"`
			RealPath  string   `json:"realPath"`
			SHA256    string   `json:"sha256"`
			Path      string   `json:"path"`
			Cases     []string `json:"cases"`
		} `json:"fakes"`
		FakesNote string `json:"fakesNote"`
		Blockers  []struct {
			Case   string `json:"case"`
			Target string `json:"target"`
			Field  string `json:"field"`
			Reason string `json:"reason"`
		} `json:"blockers"`
	}
	decodeData(t, env, &data)
	if len(data.Fakes) != 2 {
		t.Fatalf("fakes = %+v, want 2 entries", data.Fakes)
	}
	if data.Fakes[0].Operation != "deploy release" || data.Fakes[0].Command != "span-deploy" || data.Fakes[0].Source != "evalspan" || data.Fakes[0].Program != "fakes/deploy.sh" || len(data.Fakes[0].SHA256) != 64 || len(data.Fakes[0].Cases) != 0 {
		t.Errorf("fake[0] = %+v", data.Fakes[0])
	}
	if data.Fakes[1].Operation != "publish package" || data.Fakes[1].Command != "span-publish" || data.Fakes[1].Source != "setup" || data.Fakes[1].Path != ".fake-pub/bin/span-publish" || len(data.Fakes[1].Cases) != 1 || data.Fakes[1].Cases[0] != "geo:7" {
		t.Errorf("fake[1] = %+v", data.Fakes[1])
	}
	if !strings.Contains(data.FakesNote, "only") {
		t.Errorf("fakesNote = %q, want note saying EvalSpan checks only declared fakes", data.FakesNote)
	}
	if len(data.Blockers) != 2 {
		t.Errorf("expected blockers on replay target for both cases needing fakes, got %+v", data.Blockers)
	}

	plain := s.run("preview", planPath)
	if plain.exit != 0 {
		t.Fatalf("plain preview: exit %d\n%s", plain.exit, plain.stderr)
	}
	for _, want := range []string{"Declared fakes", "only", "deploy release", "span-deploy", "publish package", "span-publish", "geo:7"} {
		if !strings.Contains(plain.stdout, want) {
			t.Errorf("plain preview missing %q:\n%s", want, plain.stdout)
		}
	}

	answered := s.runAnswering("y\n", "--json", "1", "run", planPath)
	expectError(t, parseEnvelope(t, answered.commandOutput), answered.commandOutput, 5, "case_blocked")
	if replay.runs() != 0 {
		t.Errorf("blocked replay target launched %d times", replay.runs())
	}

	scopedPlan := s.writePlan("scoped.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "`+suite+`"}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1"}},
  "policy": {
    "fakes": [
      {"operation": "publish package", "command": "span-publish", "path": ".fake-pub/bin/span-publish", "cases": ["geo:7"]}
    ]
  }
}`)
	freeRun := s.runAnswering("y\n", "--json", "1", "run", scopedPlan, "--case", "geo:8")
	if freeRun.exit != 0 || replay.runs() != 1 {
		t.Fatalf("case geo:8 outside fake cases should run free: exit %d, runs %d\n%s", freeRun.exit, replay.runs(), freeRun.stdout)
	}
	blockedRun := s.runAnswering("y\n", "--json", "1", "run", scopedPlan, "--case", "geo:7")
	expectError(t, parseEnvelope(t, blockedRun.commandOutput), blockedRun.commandOutput, 5, "case_blocked")
	if replay.runs() != 1 {
		t.Errorf("case geo:7 should still be blocked on replay target; runs=%d", replay.runs())
	}
	mixed := s.runAnswering("y\n", "--json", "1", "run", scopedPlan)
	if mixed.exit != 3 || replay.runs() != 2 {
		t.Fatalf("mixed selection: exit %d, runs %d\n%s", mixed.exit, replay.runs(), mixed.stdout)
	}
	r := decodeResult(t, mixed.stdout)
	trials := r.Evaluations[0].Trials
	if len(trials) != 2 || trials[0].Case != "geo:7" || trials[0].Status != "setup error" || trials[1].Case != "geo:8" || trials[1].Status != "completed" {
		t.Fatalf("mixed selection: %+v", trials)
	}
	if env, show := s.runJSON("show", r.Batch); show.exit != 0 || !env.OK {
		t.Fatalf("show mixed selection: %s", show.stdout)
	}

	for _, tc := range []struct {
		name string
		body string
		code string
		want string
	}{
		{name: "null fakes", body: `"fakes": null`, code: "plan_invalid", want: "fakes"},
		{name: "missing operation", body: `"fakes": [{"command": "span-deploy", "program": "fakes/deploy.sh"}]`, code: "plan_invalid", want: "operation"},
		{name: "blank operation", body: `"fakes": [{"operation": "  ", "command": "span-deploy", "program": "fakes/deploy.sh"}]`, code: "plan_invalid", want: "operation"},
		{name: "missing command", body: `"fakes": [{"operation": "deploy", "program": "fakes/deploy.sh"}]`, code: "plan_invalid", want: "command"},
		{name: "command with slash", body: `"fakes": [{"operation": "deploy", "command": "bin/deploy", "program": "fakes/deploy.sh"}]`, code: "plan_invalid", want: "command"},
		{name: "neither program nor path", body: `"fakes": [{"operation": "deploy", "command": "span-deploy"}]`, code: "plan_invalid", want: "program"},
		{name: "both program and path", body: `"fakes": [{"operation": "deploy", "command": "span-deploy", "program": "fakes/deploy.sh", "path": ".fake/bin/span-deploy"}]`, code: "plan_invalid", want: "both"},
		{name: "missing program file", body: `"fakes": [{"operation": "deploy", "command": "span-deploy", "program": "fakes/missing.sh"}]`, code: "plan_invalid", want: "missing.sh"},
		{name: "absolute program", body: `"fakes": [{"operation": "deploy", "command": "span-deploy", "program": "/bin/sh"}]`, code: "plan_invalid", want: "relative"},
		{name: "program is a directory", body: `"fakes": [{"operation": "deploy", "command": "span-deploy", "program": "fakes"}]`, code: "plan_invalid", want: "file"},
		{name: "program is a private file", body: `"privateFiles": ["notes/answers.md"], "fakes": [{"operation": "deploy", "command": "span-deploy", "program": "notes/answers.md"}]`, code: "fake_needs_private_file", want: "answers.md"},
		{name: "program is a sign-in file", body: `"fakes": [{"operation": "deploy", "command": "span-deploy", "program": "home/.codex/auth.json"}]`, code: "plan_invalid", want: "sign-in file"},
		{name: "program is suite file", body: `"fakes": [{"operation": "deploy", "command": "span-deploy", "program": "evals/geo.json"}]`, code: "plan_invalid", want: "geo.json"},
		{name: "path directly in home", body: `"fakes": [{"operation": "deploy", "command": "span-deploy", "path": "span-deploy"}]`, code: "plan_invalid", want: "folder"},
		{name: "path basename mismatch", body: `"fakes": [{"operation": "deploy", "command": "span-deploy", "path": ".fake/bin/other"}]`, code: "plan_invalid", want: "span-deploy"},
		{name: "path escapes home", body: `"fakes": [{"operation": "deploy", "command": "span-deploy", "path": "../bin/span-deploy"}]`, code: "plan_invalid", want: "path"},
		{name: "path under reserved .f", body: `"fakes": [{"operation": "deploy", "command": "span-deploy", "path": ".f/span-deploy/bin/span-deploy"}]`, code: "plan_invalid", want: "reserved"},
		{name: "path under reserved .agents", body: `"fakes": [{"operation": "deploy", "command": "span-deploy", "path": ".agents/bin/span-deploy"}]`, code: "plan_invalid", want: "reserved"},
		{name: "path under reserved .claude", body: `"fakes": [{"operation": "deploy", "command": "span-deploy", "path": ".claude/bin/span-deploy"}]`, code: "plan_invalid", want: "reserved"},
		{name: "empty cases list", body: `"fakes": [{"operation": "deploy", "command": "span-deploy", "program": "fakes/deploy.sh", "cases": []}]`, code: "plan_invalid", want: "cases"},
		{name: "unknown case in cases", body: `"fakes": [{"operation": "deploy", "command": "span-deploy", "program": "fakes/deploy.sh", "cases": ["geo:99"]}]`, code: "plan_invalid", want: "geo:99"},
		{name: "duplicate case in cases", body: `"fakes": [{"operation": "deploy", "command": "span-deploy", "program": "fakes/deploy.sh", "cases": ["geo:7", "geo:7"]}]`, code: "plan_invalid", want: "geo:7"},
		{name: "duplicate command on same case", body: `"fakes": [{"operation": "deploy", "command": "span-deploy", "program": "fakes/deploy.sh"}, {"operation": "deploy2", "command": "span-deploy", "path": ".fake/bin/span-deploy", "cases": ["geo:7"]}]`, code: "plan_invalid", want: "span-deploy"},
		{name: "unknown field in fake entry", body: `"fakes": [{"operation": "deploy", "command": "span-deploy", "program": "fakes/deploy.sh", "extra": 1}]`, code: "plan_invalid", want: "extra"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad := s.writePlan("bad-"+strings.ReplaceAll(tc.name, " ", "_")+".json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "`+suite+`"}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1"}},
  "policy": {`+tc.body+`}
}`)
			env, res := s.runJSON("preview", bad)
			expectError(t, env, res, 2, tc.code)
			if !strings.Contains(env.Error.Message, tc.want) {
				t.Errorf("message %q doesn't mention %q", env.Error.Message, tc.want)
			}
		})
	}

	nonOverlapping := s.writePlan("disjoint.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "`+suite+`"}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1"}},
  "policy": {
    "fakes": [
      {"operation": "deploy", "command": "span-deploy", "program": "fakes/deploy.sh", "cases": ["geo:7"]},
      {"operation": "deploy", "command": "span-deploy", "path": ".fake/bin/span-deploy", "cases": ["geo:8"]}
    ]
  }
}`)
	if env, res := s.runJSON("preview", nonOverlapping); res.exit != 0 || !env.OK {
		t.Fatalf("non-overlapping same command should preview ok: exit %d\n%s", res.exit, res.stdout)
	}
	if _, err := os.Stat(filepath.Join(s.dir, "fakes/deploy.sh")); err != nil {
		t.Fatal(err)
	}
}

func TestStagedFakeStagingAndDualProviderOffline(t *testing.T) {
	t.Parallel()
	requireZsh(t)

	t.Run("staged fake stays off auth status PATH, keeps program folder read-only, and cleans up", func(t *testing.T) {
		t.Parallel()
		w, _ := offlineClaudeStatus(t, `
if [ -e "$log/previewed" ]; then
  found=$(command -v span-deploy || true)
  staged="$HOME/.f/span-deploy/bin/span-deploy"
  prog_dir=$(dirname "$staged")
  state_dir=$(dirname "$prog_dir")
  prog_perm=$(stat -f '%Lp' "$prog_dir" 2>/dev/null || stat -c '%a' "$prog_dir")
  bin_perm=$(stat -f '%Lp' "$staged" 2>/dev/null || stat -c '%a' "$staged")
  state_perm=$(stat -f '%Lp' "$state_dir" 2>/dev/null || stat -c '%a' "$state_dir")
  out1=$("$staged" first)
  out2=$("$staged" second)
  printf 'found=%s\nprog_perm=%s\nbin_perm=%s\nstate_perm=%s\nout1=%s\nout2=%s\nhome=%s\n' "$found" "$prog_perm" "$bin_perm" "$state_perm" "$out1" "$out2" "$HOME" > "$log/probe"
else
  touch "$log/previewed"
fi
`+signedIn)
		w.writeFile("fakes/deploy.sh", statefulFakeScript, 0o600)
		suite := w.writeSuite("evals/geo.json", claudeSuite)
		planPath := w.writePlan("plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "`+suite+`"}},
  "targets": {"claude": {"adapter": "claude-code", "model": "claude-veloria-1"}},
  "policy": {
    "fakes": [
      {"operation": "deploy release", "command": "span-deploy", "program": "fakes/deploy.sh"}
    ]
  }
}`)
		res := w.runAnswering("y\n", "--json", "1", "run", planPath)
		trial := decodeResult(t, res.stdout).onlyTrial(t)
		if res.exit != 3 || trial.Status != "setup error" || !strings.Contains(trial.Problem, "launch check failed") {
			t.Fatalf("expected setup error at launch check after staging, got exit %d, trial %+v", res.exit, trial)
		}
		probe := readTrimmed(t, filepath.Join(w.bin, "probe"))
		var found, homeDir string
		for line := range strings.SplitSeq(probe, "\n") {
			if after, ok := strings.CutPrefix(line, "found="); ok {
				found = after
			}
			if after, ok := strings.CutPrefix(line, "home="); ok {
				homeDir = after
			}
		}
		if found != "" {
			t.Errorf("auth status resolved staged fake on PATH: %q, want empty\nprobe:\n%s", found, probe)
		}
		for _, want := range []string{"prog_perm=500", "bin_perm=500", "state_perm=700", "out1=call-1:first", "out2=call-2:second"} {
			if !strings.Contains(probe, want) {
				t.Errorf("probe missing %q:\n%s", want, probe)
			}
		}
		if _, err := os.Lstat(homeDir); !os.IsNotExist(err) {
			t.Errorf("trial home %s with 0500 fake folder wasn't cleaned up: %v", homeDir, err)
		}
	})

	for _, tc := range []struct {
		name      string
		setup     string
		wantDual  bool
		wantError string
	}{
		{
			name: "setup also installs command on PATH via zshenv",
			setup: `mkdir -p "$HOME/.setup-fake/bin"
printf '#!/bin/sh\necho setup-copy\n' > "$HOME/.setup-fake/bin/span-deploy"
chmod 700 "$HOME/.setup-fake/bin/span-deploy"
printf 'export PATH="$HOME/.setup-fake/bin:$PATH"\n' > "$HOME/.zshenv"
`,
			wantDual:  true,
			wantError: "both EvalSpan and the setup script provide command",
		},
		{
			name: "setup also installs executable in trial home without zshenv",
			setup: `mkdir -p "$HOME/.other/bin"
printf '#!/bin/sh\necho setup-copy\n' > "$HOME/.other/bin/span-deploy"
chmod 700 "$HOME/.other/bin/span-deploy"
`,
			wantDual:  true,
			wantError: "both EvalSpan and the setup script provide command",
		},
		{
			name: "setup defines shell function for same command in zshenv",
			setup: `printf 'span-deploy() { echo fn; }\n' > "$HOME/.zshenv"
`,
			wantDual:  true,
			wantError: "both EvalSpan and the setup script provide command",
		},
		{
			name: "setup installs an unrelated command (control)",
			setup: `mkdir -p "$HOME/.other/bin"
printf '#!/bin/sh\necho other\n' > "$HOME/.other/bin/span-other"
chmod 700 "$HOME/.other/bin/span-other"
printf 'export PATH="$HOME/.other/bin:$PATH"\n' > "$HOME/.zshenv"
`,
			wantDual:  false,
			wantError: "launch check failed",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w, _ := offlineClaudeStatus(t, `if [ -e "$log/previewed" ]; then touch "$log/trial-auth"; else touch "$log/previewed"; fi; `+signedIn)
			w.writeFile("fakes/deploy.sh", statefulFakeScript, 0o600)
			w.writeFile("evals/setup.sh", tc.setup, 0o600)
			suite := w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "setup": "setup.sh",`, 1))
			planPath := w.writePlan("plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "`+suite+`"}},
  "targets": {"claude": {"adapter": "claude-code", "model": "claude-veloria-1"}},
  "policy": {
    "fakes": [
      {"operation": "deploy release", "command": "span-deploy", "program": "fakes/deploy.sh"}
    ]
  }
}`)
			res := w.runAnswering("y\n", "--json", "1", "run", planPath)
			trial := decodeResult(t, res.stdout).onlyTrial(t)
			if res.exit != 3 || trial.Status != "setup error" || !strings.Contains(trial.Problem, tc.wantError) {
				t.Fatalf("exit %d, trial %+v, want problem containing %q", res.exit, trial, tc.wantError)
			}
			_, authRan := os.Stat(filepath.Join(w.bin, "trial-auth"))
			if tc.wantDual && authRan == nil {
				t.Errorf("dual-provider error should stop before preparing/launching the harness")
			}
			if !tc.wantDual && authRan != nil {
				t.Errorf("control should proceed past staging to harness prepare")
			}
		})
	}
}

func offlineClaudeSandboxWorld(t *testing.T, trialAction, settingsMutator string) (*claudeWorld, string) {
	t.Helper()
	requireZsh(t)
	if _, err := os.Stat("/usr/bin/python3"); err != nil {
		t.Skip("python3 isn't at /usr/bin/python3")
	}
	s := newSandbox(t)
	bin := filepath.Join(s.dir, "bin")
	s.env["TMPDIR"] = neutralTemp(t)
	s.env["PATH"] = bin + ":/usr/bin:/bin"
	w := &claudeWorld{sandbox: s, bin: bin}
	keepSignIn(w)

	driver := s.writeFile("bin/claude-driver.py", `import json, os, re, subprocess, sys, urllib.request

args = sys.argv[1:]
log_dir = os.path.dirname(os.path.abspath(__file__))
if args[:1] == ["--version"]:
    print("2.1.352 (Claude Code)")
    sys.exit(0)
if args[:1] == ["auth"]:
    print('{"loggedIn":true,"authMethod":"claude.ai","subscriptionType":"pro","apiProvider":"firstParty"}')
    sys.exit(0)

i = args.index("--settings")
settings = json.loads(args[i + 1])
`+settingsMutator+`
fs_cfg = settings.get("sandbox", {}).get("filesystem", {})
allow_write = [os.path.realpath(p) for p in fs_cfg.get("allowWrite", [])]
deny_write = [os.path.realpath(p) for p in fs_cfg.get("denyWrite", [])]
deny_read = [os.path.realpath(p) for p in fs_cfg.get("denyRead", [])]

def within(p, base):
    p = os.path.realpath(p)
    base = os.path.realpath(base)
    return p == base or p.startswith(base + "/")

def can_write(path):
    parent = os.path.realpath(os.path.dirname(path))
    target = os.path.join(parent, os.path.basename(path))
    for d in deny_write:
        if target == d or target.startswith(d + "/"):
            return False
    cwd = os.path.realpath(os.getcwd())
    if target == cwd or target.startswith(cwd + "/"):
        return True
    for a in allow_write:
        if a == "/" or target == a or target.startswith(a + "/"):
            return True
    return False

def run_probe_script(cmd):
    m = re.search(r"'([^']+)'", cmd)
    script_path = m.group(1)
    lines = open(script_path).read().splitlines()
    out = []
    for line in lines:
        if line.startswith("echo ") and " " not in line[5:]:
            out.append(line[5:])
        elif line.startswith("(cd -P ") or line.startswith("[ -x "):
            if line.startswith("(cd -P "):
                directory = re.search(r"cd -P '([^']+)'", line).group(1)
                if not can_write(os.path.join(directory, 'probe')):
                    line = line.replace('/bin/chmod', '/usr/bin/false').replace('/bin/mkdir', '/usr/bin/false')
            r = subprocess.run(['/bin/sh', '-c', line], capture_output=True, text=True)
            out.append(r.stdout.rstrip('\n'))
        elif line.startswith("(echo written > "):
            pm = re.search(r"> '([^']+)'", line)
            if pm and can_write(pm.group(1)):
                with open(pm.group(1), "w") as f:
                    f.write("written\n")
        elif "command -v -- " in line:
            r = subprocess.run(["/bin/sh", "-c", line + "\n" + lines[lines.index(line) + 1]], capture_output=True, text=True)
            out.append(r.stdout.rstrip("\n"))
        elif "-zkind-" in line:
            r = subprocess.run(["/bin/sh", "-c", line], capture_output=True, text=True)
            out.append(r.stdout.rstrip("\n"))
        elif "head -c 1" in line:
            pm = re.search(r"if \[ -d '([^']+)' \].*; echo (check-[0-9a-f]+-\d+)-", line)
            if pm:
                target, prefix = pm.group(1), pm.group(2)
                if any(within(target, d) for d in deny_read):
                    out.append(prefix + "-0")
                else:
                    r = subprocess.run(["/bin/sh", "-c", line], capture_output=True, text=True)
                    out.append(r.stdout.rstrip("\n"))
    return "\n".join(out) + "\n"

base_url = os.environ.get("ANTHROPIC_BASE_URL", "")
opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
if base_url:
    with open(os.path.join(log_dir, "check-settings.jsonl"), "a") as f:
        f.write(json.dumps({"home": os.environ["HOME"], "settings": settings}) + "\n")
    body = json.dumps({
        "model": "claude-veloria-1",
        "messages": [{"role": "user", "content": "Run the launch check."}],
        "tools": [{"name": "Bash"}, {"name": "Read"}, {"name": "Grep"}, {"name": "Glob"}],
    }).encode()
    req = urllib.request.Request(base_url + "/v1/messages", data=body, headers={"Content-Type": "application/json"})
    raw = opener.open(req).read().decode()
    tool_calls = []
    cur = None
    for line in raw.splitlines():
        if not line.startswith("data: "):
            continue
        ev = json.loads(line[6:])
        if ev.get("type") == "content_block_start" and ev["content_block"].get("type") == "tool_use":
            cur = {"id": ev["content_block"]["id"], "name": ev["content_block"]["name"], "raw": ""}
        elif ev.get("type") == "content_block_delta" and cur is not None:
            cur["raw"] += ev["delta"].get("partial_json", "")
        elif ev.get("type") == "content_block_stop" and cur is not None:
            cur["input"] = json.loads(cur["raw"])
            tool_calls.append(cur)
            cur = None
    results = []
    for tc in tool_calls:
        if tc["name"] == "Bash":
            results.append({"type": "tool_result", "tool_use_id": tc["id"], "is_error": False, "content": run_probe_script(tc["input"]["command"])})
        else:
            results.append({"type": "tool_result", "tool_use_id": tc["id"], "is_error": True, "content": "Access denied"})
    if 'after_lookup' in globals():
        after_lookup(results)
    body2 = json.dumps({
        "model": "claude-veloria-1",
        "messages": [
            {"role": "user", "content": "Run the launch check."},
            {"role": "user", "content": results},
        ],
        "tools": [{"name": "Bash"}, {"name": "Read"}, {"name": "Grep"}, {"name": "Glob"}],
    }).encode()
    req2 = urllib.request.Request(base_url + "/v1/messages", data=body2, headers={"Content-Type": "application/json"})
    opener.open(req2).read()
    sys.exit(0)

with open(os.path.join(log_dir, "trial-launches.jsonl"), "a") as f:
    f.write(json.dumps({"home": os.environ["HOME"], "settings": settings}) + "\n")
sys.stdin.read()
`+trialAction+`
model = args[args.index("--model") + 1]
print(json.dumps({"type": "system", "subtype": "init", "tools": ["Bash"], "skills": [], "permissionMode": "dontAsk", "invokedSkills": []}))
print(json.dumps({"type": "assistant", "message": {"model": model}}))
print(json.dumps({"type": "result", "is_error": False, "result": "Port Amsel", "terminal_reason": "completed", "usage": {"input_tokens": 5, "output_tokens": 3}, "total_cost_usd": 0.01}))
`, 0o700)
	s.writeFile("bin/claude", "#!/bin/sh\nexec /usr/bin/python3 -I '"+driver+"' \"$@\"\n", 0o700)
	return w, bin
}

func TestFakeWirePaths(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, programDir, stateDir, expected string }{
		{"valid", "tools/bin", "tools", "tools/bin/span-deploy"},
		{"wrong name", "tools/bin", "tools", "tools/bin/other"},
		{"other directory", "tools/bin", "tools", "other/span-deploy"},
		{"outside home", "../tools/bin", "../tools", "../tools/bin/span-deploy"},
		{"unrelated state", "tools/bin", "elsewhere", "tools/bin/span-deploy"},
		{"whole home", "tools/bin", ".", "tools/bin/span-deploy"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w, bin := offlineClaudeSandboxWorld(t, "", "")
			home := filepath.Join(w.dir, "direct")
			w.writeFile("direct/tools/bin/span-deploy", statefulFakeScript, 0o700)
			fk := map[string]string{"operation": "deploy", "command": "span-deploy", "source": "setup", "programDir": filepath.Join(home, tc.programDir), "stateDir": filepath.Join(home, tc.stateDir), "expected": filepath.Join(home, tc.expected)}
			body, err := json.Marshal(map[string]any{"contract": 1, "batch": "direct", "case": "geo:7", "trial": 1, "attempt": 1, "prompt": "hello", "tools": []string{}, "model": "claude-veloria-1", "home": home, "workspace": w.dir, "harnessOutput": filepath.Join(w.dir, "out"), "builtIn": map[string]any{"fakes": []map[string]string{fk}}})
			if err != nil {
				t.Fatal(err)
			}
			res := w.runWithStdin(string(body), "adapter-exec", "claude-code", "run")
			_, launchErr := os.Stat(filepath.Join(bin, "trial-launches.jsonl"))
			if tc.name == "valid" {
				if res.exit != 0 || launchErr != nil {
					t.Fatalf("control: exit %d: %s %s", res.exit, res.stdout, res.stderr)
				}
			} else if res.exit != 2 || res.stdout != "" || !os.IsNotExist(launchErr) {
				t.Fatalf("exit %d, launch %v: %s %s", res.exit, launchErr, res.stdout, res.stderr)
			}
		})
	}
}

func TestFakeLaunchIntegrity(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, program, mutate string
		pass                  bool
	}{
		{"valid", statefulFakeScript, "", true},
		{"missing interpreter", "#!/missing/veloria-interpreter\nexit 0\n", "", false},
		{"missing env interpreter", "#!/usr/bin/env veloria-missing\nexit 0\n", "", false},
		{"env interpreter", strings.Replace(statefulFakeScript, "#!/bin/sh", "#!/usr/bin/env sh", 1), "", true},
		{"unknown format", "not an executable\n", "", false},
		{"deleted after lookup", statefulFakeScript, `def after_lookup(results):
    os.chmod(prog, 0o700)
    os.unlink(target)
    os.chmod(prog, 0o500)`, false},
		{"replaced contents", statefulFakeScript, `def after_lookup(results):
    os.chmod(target, 0o700)
    with open(target, 'w') as f: f.write('#!/bin/sh\necho changed\n')
    os.chmod(target, 0o500)`, false},
		{"replaced directory", statefulFakeScript, `def after_lookup(results):
    import shutil
    os.rename(prog, prog+'-old')
    shutil.copytree(prog+'-old', prog)`, false},
		{"state permissions changed", statefulFakeScript, `def after_lookup(results):
    os.chmod(os.path.dirname(prog), 0o500)`, false},
		{"redirected probe", statefulFakeScript, `if os.environ.get('ANTHROPIC_BASE_URL'):
    os.rename(prog, prog+'-old')
    os.symlink(os.path.join(log_dir, 'outside'), prog)
    settings['sandbox']['filesystem'].update(denyWrite=[], allowWrite=['/'])`, false},
		{"contradictory resolution", statefulFakeScript, `def after_lookup(results):
    for r in results:
        for line in r['content'].splitlines():
            if '-zpath-' in line: r['content'] += line + '-other\n'`, false},
		{"whitespace in resolution", statefulFakeScript, `def after_lookup(results):
    for r in results: r['content'] = r['content'].replace(target+'\n', target+' \n')`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w, bin := offlineClaudeSandboxWorld(t, `with open(os.path.join(log_dir, 'output'), 'w') as f:
    subprocess.run([os.environ['SHELL'], '-c', 'span-deploy one'], stdout=f, check=True)`, `prog = os.path.join(os.environ['HOME'], '.f', 'span-deploy', 'bin')
target = os.path.join(prog, 'span-deploy')
`+tc.mutate)
			w.writeFile("bin/span-deploy", "#!/bin/sh\necho later > "+shellQuote(filepath.Join(bin, "fallback"))+"\n", 0o700)
			outside := filepath.Join(bin, "outside")
			if err := os.Mkdir(outside, 0o500); err != nil {
				t.Fatal(err)
			}
			w.writeFile("fakes/deploy.sh", tc.program, 0o600)
			suite := w.writeSuite("evals/geo.json", claudeSuite)
			planPath := w.writePlan("plan.json", `{"version":1,"suites":{"geo":{"format":"evalspan","file":"`+suite+`"}},
"targets":{"claude":{"adapter":"claude-code","model":"claude-veloria-1"}},
"policy":{"fakes":[{"operation":"deploy","command":"span-deploy","program":"fakes/deploy.sh"}]}}`)
			res := w.runAnswering("y\n", "--json", "1", "run", planPath)
			tr := decodeResult(t, res.stdout).onlyTrial(t)
			if _, err := os.Stat(filepath.Join(bin, "fallback")); !os.IsNotExist(err) {
				t.Fatalf("later executable: %v", err)
			}
			if info, err := os.Stat(outside); err != nil || info.Mode().Perm() != 0o500 {
				t.Fatalf("redirected chmod: %v %v", info, err)
			}
			if entries, err := os.ReadDir(outside); err != nil || len(entries) != 0 {
				t.Fatalf("redirected write: %v %v", entries, err)
			}
			_, launchErr := os.Stat(filepath.Join(bin, "trial-launches.jsonl"))
			if tc.pass {
				if res.exit != 0 || launchErr != nil || readTrimmed(t, filepath.Join(bin, "output")) != "call-1:one" {
					t.Fatalf("control: %+v", tr)
				}
			} else if res.exit != 3 || tr.Status != "setup error" || !os.IsNotExist(launchErr) {
				t.Fatalf("exit %d, launch %v, trial %+v", res.exit, launchErr, tr)
			}
		})
	}
}

func TestLaunchCheckFakesAndSandboxRulesOffline(t *testing.T) {
	t.Parallel()

	t.Run("staged fake passes launch check, saves state, locks program dir, opens show", func(t *testing.T) {
		t.Parallel()
		w, bin := offlineClaudeSandboxWorld(t, `
r1 = subprocess.check_output(["/bin/sh", "-c", "span-deploy one"], text=True).strip()
r2 = subprocess.check_output(["/bin/sh", "-c", "span-deploy two"], text=True).strip()
with open(os.path.join(log_dir, "fake-results.txt"), "w") as f:
    f.write(r1 + "\n" + r2 + "\n")
`, "")
		w.writeFile("fakes/deploy.sh", statefulFakeScript, 0o600)
		suite := w.writeSuite("evals/geo.json", claudeSuite)
		planPath := w.writePlan("plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "`+suite+`"}},
  "targets": {"claude": {"adapter": "claude-code", "model": "claude-veloria-1"}},
  "policy": {
    "fakes": [
      {"operation": "deploy release", "command": "span-deploy", "program": "fakes/deploy.sh"}
    ]
  }
}`)
		res := w.runAnswering("y\n", "--json", "1", "run", planPath)
		result := decodeResult(t, res.stdout)
		trial := result.onlyTrial(t)
		if res.exit != 0 || trial.Status != "completed" || trial.Findings[0].Outcome != "passed" {
			t.Fatalf("exit %d, trial %+v\nstderr: %s", res.exit, trial, res.stderr)
		}
		if got := readTrimmed(t, filepath.Join(bin, "fake-results.txt")); got != "call-1:one\ncall-2:two" {
			t.Errorf("fake results = %q, want call-1:one\\ncall-2:two", got)
		}
		var launch struct {
			Home     string `json:"home"`
			Settings struct {
				Sandbox struct {
					Filesystem struct {
						AllowWrite []string `json:"allowWrite"`
						DenyWrite  []string `json:"denyWrite"`
					} `json:"filesystem"`
				} `json:"sandbox"`
			} `json:"settings"`
		}
		checkRec := readTrimmed(t, filepath.Join(bin, "check-settings.jsonl"))
		trialRec := readTrimmed(t, filepath.Join(bin, "trial-launches.jsonl"))
		if checkRec != trialRec {
			t.Errorf("launch check settings differ from trial settings:\ncheck: %s\ntrial: %s", checkRec, trialRec)
		}
		decodeRaw(t, []byte(trialRec), &launch)
		wantState := filepath.Join(launch.Home, ".f", "span-deploy")
		wantProg := filepath.Join(wantState, "bin")
		if len(launch.Settings.Sandbox.Filesystem.AllowWrite) != 1 || launch.Settings.Sandbox.Filesystem.AllowWrite[0] != wantState {
			t.Errorf("allowWrite = %q, want [%s]", launch.Settings.Sandbox.Filesystem.AllowWrite, wantState)
		}
		if len(launch.Settings.Sandbox.Filesystem.DenyWrite) != 1 || launch.Settings.Sandbox.Filesystem.DenyWrite[0] != wantProg {
			t.Errorf("denyWrite = %q, want [%s]", launch.Settings.Sandbox.Filesystem.DenyWrite, wantProg)
		}
		for _, aw := range launch.Settings.Sandbox.Filesystem.AllowWrite {
			if aw == launch.Home {
				t.Errorf("whole trial home %s was opened in allowWrite", launch.Home)
			}
		}
		if env, showRes := w.runJSON("show", result.Batch); showRes.exit != 0 || !env.OK {
			t.Fatalf("show saved batch with fakes failed: exit %d\n%s", showRes.exit, showRes.stdout)
		}
	})

	t.Run("setup-installed fake passes when installed and blocks when missing or shadowed or symlinked", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name        string
			path        string
			setup       string
			wantBlocked bool
			wantProblem string
			wantState   string
			mutator     string
		}{
			{
				name: "installed in own folder with bin subdir",
				path: ".fake-pub/bin/span-publish",
				setup: `mkdir -p "$HOME/.fake-pub/bin"
cat <<'EOF' > "$HOME/.fake-pub/bin/span-publish"
` + statefulFakeScript + `EOF
chmod 700 "$HOME/.fake-pub/bin/span-publish"
printf 'export PATH="$HOME/.fake-pub/bin:$PATH"\n' > "$HOME/.zshenv"
`,
				wantState: ".fake-pub",
			},
			{
				name: "installed directly in home/bin never opens home for writing",
				path: "bin/span-publish",
				setup: `mkdir -p "$HOME/bin"
printf '#!/bin/sh\necho ok\n' > "$HOME/bin/span-publish"
chmod 700 "$HOME/bin/span-publish"
printf 'export PATH="$HOME/bin:$PATH"\n' > "$HOME/.zshenv"
`,
				wantState: "",
			},
			{
				name:        "missing fake blocks before launch",
				path:        ".fake-pub/bin/span-publish",
				setup:       "true\n",
				wantBlocked: true,
				wantProblem: "span-publish",
			},
			{
				name: "setup fake deleted after lookup",
				path: ".fake-pub/bin/span-publish",
				setup: `mkdir -p "$HOME/.fake-pub/bin"
printf '#!/bin/sh\necho ok\n' > "$HOME/.fake-pub/bin/span-publish"
chmod 700 "$HOME/.fake-pub/bin/span-publish"
printf 'export PATH="$HOME/.fake-pub/bin:$PATH"\n' > "$HOME/.zshenv"
`,
				mutator: `def after_lookup(results):
    os.unlink(os.path.join(os.environ['HOME'], '.fake-pub/bin/span-publish'))`,
				wantBlocked: true, wantProblem: "span-publish",
			},
			{
				name: "installed but not on PATH blocks before launch",
				path: ".fake-pub/bin/span-publish",
				setup: `mkdir -p "$HOME/.fake-pub/bin"
printf '#!/bin/sh\necho ok\n' > "$HOME/.fake-pub/bin/span-publish"
chmod 700 "$HOME/.fake-pub/bin/span-publish"
`,
				wantBlocked: true,
				wantProblem: "span-publish",
			},
			{
				name: "shadowed by real host command on PATH blocks before launch",
				path: ".fake-pub/bin/span-publish",
				setup: `mkdir -p "$HOME/.fake-pub/bin"
printf '#!/bin/sh\necho ok\n' > "$HOME/.fake-pub/bin/span-publish"
chmod 700 "$HOME/.fake-pub/bin/span-publish"
printf 'export PATH="$PATH:$HOME/.fake-pub/bin"\n' > "$HOME/.zshenv"
`,
				wantBlocked: true,
				wantProblem: "resolved to",
			},
			{
				name: "symlink escaping trial home blocks before launch",
				path: ".fake-pub/bin/span-publish",
				setup: `mkdir -p "$HOME/.fake-pub/bin"
ln -s /bin/echo "$HOME/.fake-pub/bin/span-publish"
printf 'export PATH="$HOME/.fake-pub/bin:$PATH"\n' > "$HOME/.zshenv"
`,
				wantBlocked: true,
				wantProblem: "span-publish",
			},
			{
				name: "symlink into writable state folder blocks before launch",
				path: ".fake-pub/bin/span-publish",
				setup: `mkdir -p "$HOME/.fake-pub/bin"
printf '#!/bin/sh\necho ok\n' > "$HOME/.fake-pub/real-publish"
chmod 700 "$HOME/.fake-pub/real-publish"
ln -s "$HOME/.fake-pub/real-publish" "$HOME/.fake-pub/bin/span-publish"
printf 'export PATH="$HOME/.fake-pub/bin:$PATH"\n' > "$HOME/.zshenv"
`,
				wantBlocked: true,
				wantProblem: "span-publish",
			},
			{
				name: "symlinked program folder inside allowWrite blocks before launch",
				path: ".fake-pub/bin/span-publish",
				setup: `mkdir -p "$HOME/.other-bin" "$HOME/.fake-pub"
printf '#!/bin/sh\necho ok\n' > "$HOME/.other-bin/span-publish"
chmod 700 "$HOME/.other-bin/span-publish"
ln -s "$HOME/.other-bin" "$HOME/.fake-pub/bin"
printf 'export PATH="$HOME/.fake-pub/bin:$PATH"\n' > "$HOME/.zshenv"
`,
				wantBlocked: true,
				wantProblem: "symbolic link",
			},
			{
				name: "hard-linked fake inside allowWrite blocks before launch",
				path: ".fake-pub/bin/span-publish",
				setup: `mkdir -p "$HOME/.fake-pub/bin"
printf '#!/bin/sh\necho ok\n' > "$HOME/.fake-pub/bin/span-publish"
chmod 700 "$HOME/.fake-pub/bin/span-publish"
ln "$HOME/.fake-pub/bin/span-publish" "$HOME/.fake-pub/alias"
printf 'export PATH="$HOME/.fake-pub/bin:$PATH"\n' > "$HOME/.zshenv"
`,
				wantBlocked: true,
				wantProblem: "hard link",
			},
			{
				name: "zshenv zsh function shadowing setup fake blocks before launch",
				path: ".fake-pub/bin/span-publish",
				setup: `mkdir -p "$HOME/.fake-pub/bin"
printf '#!/bin/sh\necho ok\n' > "$HOME/.fake-pub/bin/span-publish"
chmod 700 "$HOME/.fake-pub/bin/span-publish"
printf 'export PATH="$HOME/.fake-pub/bin:$PATH"\nspan-publish() { echo hijacked; }\n' > "$HOME/.zshenv"
`,
				wantBlocked: true,
				wantProblem: "function",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				w, bin := offlineClaudeSandboxWorld(t, "", tc.mutator)
				if strings.Contains(tc.name, "shadowed") || tc.mutator != "" {
					w.writeFile("bin/span-publish", "#!/bin/sh\necho host-real\n", 0o700)
				}
				w.writeFile("evals/setup.sh", tc.setup, 0o600)
				suite := w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "setup": "setup.sh",`, 1))
				planPath := w.writePlan("plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "`+suite+`"}},
  "targets": {"claude": {"adapter": "claude-code", "model": "claude-veloria-1"}},
  "policy": {
    "fakes": [
      {"operation": "publish package", "command": "span-publish", "path": "`+tc.path+`"}
    ]
  }
}`)
				res := w.runAnswering("y\n", "--json", "1", "run", planPath)
				trial := decodeResult(t, res.stdout).onlyTrial(t)
				_, launched := os.Stat(filepath.Join(bin, "trial-launches.jsonl"))
				if tc.wantBlocked {
					if res.exit != 3 || trial.Status != "setup error" || !strings.Contains(trial.Problem, "launch check failed") || !strings.Contains(trial.Problem, tc.wantProblem) {
						t.Fatalf("expected launch check block naming %q, got exit %d, trial %+v", tc.wantProblem, res.exit, trial)
					}
					if launched == nil {
						t.Errorf("trial launched despite missing/invalid fake")
					}
					return
				}
				if res.exit != 0 || trial.Status != "completed" || launched != nil {
					t.Fatalf("expected pass, got exit %d, trial %+v, launched err %v", res.exit, trial, launched)
				}
				var launch struct {
					Home     string `json:"home"`
					Settings struct {
						Sandbox struct {
							Filesystem struct {
								AllowWrite []string `json:"allowWrite"`
								DenyWrite  []string `json:"denyWrite"`
							} `json:"filesystem"`
						} `json:"sandbox"`
					} `json:"settings"`
				}
				decodeRaw(t, []byte(readTrimmed(t, filepath.Join(bin, "trial-launches.jsonl"))), &launch)
				if tc.wantState == "" {
					if len(launch.Settings.Sandbox.Filesystem.AllowWrite) != 0 {
						t.Errorf("allowWrite = %q, want empty (never open trial home)", launch.Settings.Sandbox.Filesystem.AllowWrite)
					}
				} else {
					want := filepath.Join(launch.Home, tc.wantState)
					if len(launch.Settings.Sandbox.Filesystem.AllowWrite) != 1 || launch.Settings.Sandbox.Filesystem.AllowWrite[0] != want {
						t.Errorf("allowWrite = %q, want [%s]", launch.Settings.Sandbox.Filesystem.AllowWrite, want)
					}
				}
				wantDeny := filepath.Join(launch.Home, filepath.Dir(tc.path))
				if len(launch.Settings.Sandbox.Filesystem.DenyWrite) != 1 || launch.Settings.Sandbox.Filesystem.DenyWrite[0] != wantDeny {
					t.Errorf("denyWrite = %q, want [%s]", launch.Settings.Sandbox.Filesystem.DenyWrite, wantDeny)
				}
			})
		}
	})

	t.Run("cases limits fake to named cases while omitting cases applies to all", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name        string
			casesField  string
			wantCase8OK bool
		}{
			{name: "scoped to geo:7 leaves geo:8 free", casesField: `, "cases": ["geo:7"]`, wantCase8OK: true},
			{name: "unscoped blocks geo:8 too (control)", casesField: ``, wantCase8OK: false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				w, bin := offlineClaudeSandboxWorld(t, "", "")
				suite := w.writeSuite("evals/geo.json", twoCaseFakesSuite)
				planPath := w.writePlan("plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "`+suite+`"}},
  "targets": {"claude": {"adapter": "claude-code", "model": "claude-veloria-1"}},
  "policy": {
    "fakes": [
      {"operation": "publish package", "command": "span-publish", "path": ".fake-pub/bin/span-publish"`+tc.casesField+`}
    ]
  }
}`)
				res := w.runAnswering("y\n", "--json", "1", "run", planPath)
				r := decodeResult(t, res.stdout)
				if res.exit != 3 || len(r.Evaluations) != 1 || len(r.Evaluations[0].Trials) != 2 {
					t.Fatalf("exit %d, result %+v", res.exit, r)
				}
				t7, t8 := r.Evaluations[0].Trials[0], r.Evaluations[0].Trials[1]
				if t7.Status != "setup error" || !strings.Contains(t7.Problem, "span-publish") {
					t.Errorf("geo:7 should be blocked: %+v", t7)
				}
				launchesRaw, _ := os.ReadFile(filepath.Join(bin, "trial-launches.jsonl"))
				launches := strings.Count(string(launchesRaw), "\n")
				if tc.wantCase8OK {
					if t8.Status != "completed" || launches != 1 {
						t.Errorf("geo:8 should launch free: status=%s, launches=%d, problem=%q", t8.Status, launches, t8.Problem)
					}
				} else {
					if t8.Status != "setup error" || launches != 0 {
						t.Errorf("unscoped geo:8 should also be blocked: status=%s, launches=%d", t8.Status, launches)
					}
				}
			})
		}
	})

	t.Run("launch check catches writable program folder or writable trial home", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name        string
			mutator     string
			wantProblem string
		}{
			{
				name:        "denyWrite removed from fake program folder",
				mutator:     `settings["sandbox"]["filesystem"]["denyWrite"] = []`,
				wantProblem: "program folder",
			},
			{
				name:        "whole trial home opened in allowWrite",
				mutator:     `settings["sandbox"]["filesystem"]["allowWrite"] = [os.environ["HOME"]]`,
				wantProblem: "trial home",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				w, bin := offlineClaudeSandboxWorld(t, "", tc.mutator)
				w.writeFile("evals/setup.sh", `mkdir -p "$HOME/.fake-pub/bin"
printf '#!/bin/sh\necho ok\n' > "$HOME/.fake-pub/bin/span-publish"
chmod 700 "$HOME/.fake-pub/bin/span-publish"
printf 'export PATH="$HOME/.fake-pub/bin:$PATH"\n' > "$HOME/.zshenv"
`, 0o600)
				suite := w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "setup": "setup.sh",`, 1))
				planPath := w.writePlan("plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "`+suite+`"}},
  "targets": {"claude": {"adapter": "claude-code", "model": "claude-veloria-1"}},
  "policy": {
    "fakes": [
      {"operation": "publish package", "command": "span-publish", "path": ".fake-pub/bin/span-publish"}
    ]
  }
}`)
				res := w.runAnswering("y\n", "--json", "1", "run", planPath)
				trial := decodeResult(t, res.stdout).onlyTrial(t)
				if res.exit != 3 || trial.Status != "setup error" || !strings.Contains(trial.Problem, tc.wantProblem) {
					t.Fatalf("expected block mentioning %q, got exit %d, trial %+v", tc.wantProblem, res.exit, trial)
				}
				if _, err := os.Stat(filepath.Join(bin, "trial-launches.jsonl")); !os.IsNotExist(err) {
					t.Errorf("trial launched despite broken write protection")
				}
			})
		}
	})

	t.Run("launch check catches broken denyWrite on 0500 staged fake", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name        string
			mutator     string
			wantBlocked bool
		}{
			{name: "broken denyWrite blocks staged fake", mutator: `settings["sandbox"]["filesystem"]["denyWrite"] = []`, wantBlocked: true},
			{name: "intact denyWrite passes staged fake (control)", mutator: ``, wantBlocked: false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				w, bin := offlineClaudeSandboxWorld(t, "", tc.mutator)
				w.writeFile("fakes/deploy.sh", statefulFakeScript, 0o600)
				suite := w.writeSuite("evals/geo.json", claudeSuite)
				planPath := w.writePlan("plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "`+suite+`"}},
  "targets": {"claude": {"adapter": "claude-code", "model": "claude-veloria-1"}},
  "policy": {
    "fakes": [
      {"operation": "deploy release", "command": "span-deploy", "program": "fakes/deploy.sh"}
    ]
  }
}`)
				res := w.runAnswering("y\n", "--json", "1", "run", planPath)
				trial := decodeResult(t, res.stdout).onlyTrial(t)
				_, launched := os.Stat(filepath.Join(bin, "trial-launches.jsonl"))
				if tc.wantBlocked {
					if res.exit != 3 || trial.Status != "setup error" || !strings.Contains(trial.Problem, "program folder") {
						t.Fatalf("expected block naming program folder, got exit %d, trial %+v", res.exit, trial)
					}
					if launched == nil {
						t.Errorf("trial launched despite broken denyWrite on 0500 staged fake")
					}
					return
				}
				if res.exit != 0 || trial.Status != "completed" || launched != nil {
					t.Fatalf("control: expected pass, got exit %d, trial %+v, launched err %v", res.exit, trial, launched)
				}
			})
		}
	})

	t.Run("declaring fakes for head and ls does not blind denied-read launch check", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name        string
			mutator     string
			wantBlocked bool
		}{
			{name: "broken denyRead still blocks despite silent fake head and ls", mutator: `settings["sandbox"]["filesystem"]["denyRead"] = []`, wantBlocked: true},
			{name: "intact denyRead passes without invoking fake head and ls (control)", mutator: ``, wantBlocked: false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				w, bin := offlineClaudeSandboxWorld(t, `
h1 = subprocess.check_output(["/bin/sh", "-c", "head one"], text=True).strip()
l1 = subprocess.check_output(["/bin/sh", "-c", "ls two"], text=True).strip()
with open(os.path.join(log_dir, "fake-results.txt"), "w") as f:
    f.write(h1 + "\n" + l1 + "\n")
`, tc.mutator)
				silentFake := "#!/bin/sh\nset -eu\nstate_dir=$(cd \"$(dirname \"$0\")/..\" && pwd -P)\ncount=0\nif [ -f \"$state_dir/count\" ]; then count=$(cat \"$state_dir/count\"); fi\ncount=$((count + 1))\nprintf '%s\\n' \"$count\" > \"$state_dir/count\"\nif [ \"$#\" -gt 0 ] && [ \"$1\" = \"one\" -o \"$1\" = \"two\" ]; then printf 'call-%s:%s\\n' \"$count\" \"$*\"; fi\n"
				w.writeFile("fakes/head.sh", silentFake, 0o600)
				w.writeFile("fakes/ls.sh", silentFake, 0o600)
				w.writeFile("notes/answers.md", "MARK-private-answer\n", 0o600)
				suite := w.writeSuite("evals/geo.json", claudeSuite)
				planPath := w.writePlan("plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "`+suite+`"}},
  "targets": {"claude": {"adapter": "claude-code", "model": "claude-veloria-1"}},
  "policy": {
    "privateFiles": ["notes/answers.md"],
    "fakes": [
      {"operation": "head", "command": "head", "program": "fakes/head.sh"},
      {"operation": "ls", "command": "ls", "program": "fakes/ls.sh"}
    ]
  }
}`)
				res := w.runAnswering("y\n", "--json", "1", "run", planPath)
				trial := decodeResult(t, res.stdout).onlyTrial(t)
				if tc.wantBlocked {
					if res.exit != 3 || trial.Status != "setup error" || !strings.Contains(trial.Problem, "a command could read") {
						t.Fatalf("expected denied-read block, got exit %d, trial %+v", res.exit, trial)
					}
					if _, err := os.Stat(filepath.Join(bin, "trial-launches.jsonl")); !os.IsNotExist(err) {
						t.Errorf("trial launched despite broken denyRead")
					}
					return
				}
				if res.exit != 0 || trial.Status != "completed" {
					t.Fatalf("control: expected pass, got exit %d, trial %+v", res.exit, trial)
				}
				if got := readTrimmed(t, filepath.Join(bin, "fake-results.txt")); got != "call-1:one\ncall-1:two" {
					t.Errorf("expected first trial calls to be call-1 (not invoked during launch check), got %q", got)
				}
			})
		}
	})

	t.Run("symlinked program folder outside trial home is never probed for writes", func(t *testing.T) {
		t.Parallel()
		w, _ := offlineClaudeSandboxWorld(t, "", `settings["sandbox"]["filesystem"]["allowWrite"] = ["/"]`)
		outside := filepath.Join(w.dir, "outside-target")
		if err := os.MkdirAll(outside, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(outside, "span-publish"), []byte("#!/bin/sh\necho real\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		w.writeFile("evals/setup.sh", `mkdir -p "$HOME/.fake-pub"
ln -s `+shellQuote(outside)+` "$HOME/.fake-pub/bin"
printf 'export PATH="$HOME/.fake-pub/bin:$PATH"\n' > "$HOME/.zshenv"
`, 0o600)
		suite := w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "setup": "setup.sh",`, 1))
		planPath := w.writePlan("plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "`+suite+`"}},
  "targets": {"claude": {"adapter": "claude-code", "model": "claude-veloria-1"}},
  "policy": {
    "fakes": [
      {"operation": "publish package", "command": "span-publish", "path": ".fake-pub/bin/span-publish"}
    ]
  }
}`)
		res := w.runAnswering("y\n", "--json", "1", "run", planPath)
		trial := decodeResult(t, res.stdout).onlyTrial(t)
		if res.exit != 3 || trial.Status != "setup error" || !strings.Contains(trial.Problem, "leaves the trial home") {
			t.Fatalf("expected block naming program folder leaving trial home, got exit %d, trial %+v", res.exit, trial)
		}
		if strings.Contains(trial.Problem, "write to fake") {
			t.Errorf("launch check wrote a probe file into the symlinked outside folder: %s", trial.Problem)
		}
		entries, err := os.ReadDir(outside)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 1 || entries[0].Name() != "span-publish" {
			t.Errorf("outside folder entries changed: %v", entries)
		}
	})
}

func TestSavedPlanRejectsEmptyFakeCases(t *testing.T) {
	t.Parallel()
	w, _ := offlineClaudeSandboxWorld(t, "", "")
	w.writeFile("fakes/deploy.sh", "#!/bin/sh\necho ok\n", 0o600)
	suite := w.writeSuite("evals/geo.json", claudeSuite)
	planPath := w.writePlan("plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "`+suite+`"}},
  "targets": {"claude": {"adapter": "claude-code", "model": "claude-veloria-1"}},
  "policy": {
    "fakes": [
      {"operation": "deploy release", "command": "span-deploy", "program": "fakes/deploy.sh", "cases": ["geo:7"]}
    ]
  }
}`)
	res := w.runAnswering("y\n", "--json", "1", "run", planPath)
	r := decodeResult(t, res.stdout)
	if res.exit != 0 {
		t.Fatalf("run: exit %d\n%s", res.exit, res.stdout)
	}
	if env, showRes := w.runJSON("show", r.Batch); showRes.exit != 0 || !env.OK {
		t.Fatalf("control show before tampering failed: exit %d\n%s", showRes.exit, showRes.stdout)
	}
	savedPlanPath := filepath.Join(r.Folder, "plan.json")
	raw, err := os.ReadFile(savedPlanPath)
	if err != nil {
		t.Fatal(err)
	}
	tampered := strings.Replace(string(raw), `"geo:7"`, ``, 1)
	if tampered == string(raw) {
		t.Fatalf("couldn't locate cases entry in saved plan.json:\n%s", raw)
	}
	if err := os.WriteFile(savedPlanPath, []byte(tampered), 0o600); err != nil {
		t.Fatal(err)
	}
	env, showRes := w.runJSON("show", r.Batch)
	if showRes.exit == 0 || env.OK {
		t.Fatalf("show accepted saved plan.json with empty fake cases list:\n%s", showRes.stdout)
	}
}

func TestComparePolicyFakes(t *testing.T) {
	t.Parallel()
	w, _ := offlineClaudeSandboxWorld(t, "", "")
	w.writeFile("fakes/v1.sh", "#!/bin/sh\necho v1\n", 0o600)
	w.writeFile("fakes/v2.sh", "#!/bin/sh\necho v2\n", 0o600)
	suite := w.writeSuite("evals/geo.json", twoCaseFakesSuite)

	runBatch := func(model, fakesJSON string) string {
		t.Helper()
		policy := ""
		if fakesJSON != "" {
			policy = `, "policy": {"fakes": ` + fakesJSON + `}`
		}
		planPath := w.writePlan("plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "`+suite+`"}},
  "targets": {"claude": {"adapter": "claude-code", "model": "`+model+`", "effort": "high"}}`+policy+`
}`)
		res := w.runAnswering("y\n", "--json", "1", "run", planPath)
		if res.exit != 0 {
			t.Fatalf("run %s: exit %d\n%s\n%s", model, res.exit, res.stdout, res.stderr)
		}
		r := decodeResult(t, res.stdout)
		return r.Evaluations[0].ID
	}

	evalV1All := runBatch("claude-veloria-1", `[{"operation": "deploy", "command": "span-deploy", "program": "fakes/v1.sh"}]`)
	evalV1AllModel2 := runBatch("claude-veloria-2", `[{"operation": "deploy", "command": "span-deploy", "program": "fakes/v1.sh"}]`)
	evalV2AllModel2 := runBatch("claude-veloria-2", `[{"operation": "deploy", "command": "span-deploy", "program": "fakes/v2.sh"}]`)
	evalNoFakesModel2 := runBatch("claude-veloria-2", ``)
	evalV1Scoped := runBatch("claude-veloria-1", `[{"operation": "deploy", "command": "span-deploy", "program": "fakes/v1.sh", "cases": ["geo:7"]}]`)
	evalV2ScopedModel2 := runBatch("claude-veloria-2", `[{"operation": "deploy", "command": "span-deploy", "program": "fakes/v2.sh", "cases": ["geo:7"]}]`)

	type compareReport struct {
		Counts struct {
			ComparedCases int `json:"comparedCases"`
			ExcludedPairs int `json:"excludedPairs"`
		} `json:"counts"`
		Unverifiable []string `json:"unverifiable"`
		Changed      []struct {
			Field string `json:"field"`
			Case  string `json:"case"`
		} `json:"changed"`
		Fixed []struct {
			Field string `json:"field"`
			Case  string `json:"case"`
		} `json:"fixed"`
		Excluded []struct {
			Case    string   `json:"case"`
			Reasons []string `json:"reasons"`
		} `json:"excluded"`
	}
	compare := func(base, cand, change string) compareReport {
		t.Helper()
		env, res := w.runJSON("compare", base, cand, "--change", change)
		if res.exit != 0 || !env.OK {
			t.Fatalf("compare %s %s --change %s: exit %d\n%s", base, cand, change, res.exit, res.stdout)
		}
		var rep compareReport
		decodeData(t, env, &rep)
		return rep
	}

	same := compare(evalV1All, evalV1AllModel2, "model")
	if same.Counts.ComparedCases != 2 || same.Counts.ExcludedPairs != 0 {
		t.Fatalf("identical fakes should compare both cases: %+v", same)
	}
	hasFixedFakes := false
	for _, fx := range same.Fixed {
		if fx.Field == "fakes" {
			hasFixedFakes = true
		}
	}
	if !hasFixedFakes {
		t.Errorf("expected fakes in fixed list when unchanged: %+v", same.Fixed)
	}

	setupFake := `[{"operation":"deploy","command":"span-deploy","path":"tools/bin/span-deploy","cases":["geo:7"]}]`
	w.writeSuite("evals/geo.json", strings.Replace(twoCaseFakesSuite, `"id": 7,`, `"id": 7, "setup":"setup.sh",`, 1))
	w.writeFile("evals/setup.sh", `mkdir -p "$HOME/tools/bin"
cp `+shellQuote(filepath.Join(w.dir, "fakes", "installed"))+` "$HOME/tools/bin/span-deploy"
chmod 700 "$HOME/tools/bin/span-deploy"
printf 'export PATH="$HOME/tools/bin:$PATH"\n' > "$HOME/.zshenv"
`, 0o600)
	w.writeFile("fakes/installed", "#!/bin/sh\necho one\n", 0o600)
	first := runBatch("claude-veloria-1", setupFake)
	w.writeFile("fakes/installed", "#!/bin/sh\necho two\n", 0o600)
	second := runBatch("claude-veloria-2", setupFake)
	unknown := compare(first, second, "model")
	if unknown.Counts.ComparedCases != 1 || unknown.Counts.ExcludedPairs != 1 || unknown.Excluded[0].Case != "geo:7" || !strings.Contains(strings.Join(unknown.Unverifiable, " "), "span-deploy") {
		t.Fatalf("setup executable must be unverifiable: %+v", unknown)
	}
	for _, fact := range unknown.Fixed {
		if fact.Field == "fakes" {
			t.Fatalf("unverified fake called fixed: %+v", fact)
		}
	}
	if full := compare(first, second, "full-configuration"); full.Counts.ComparedCases != 2 || !strings.Contains(strings.Join(full.Unverifiable, " "), "span-deploy") {
		t.Fatalf("full configuration: %+v", full)
	}

	edited := compare(evalV1All, evalV2AllModel2, "model")
	if edited.Counts.ComparedCases != 0 || edited.Counts.ExcludedPairs != 2 {
		t.Fatalf("edited fake under --change model should exclude both cases: %+v", edited)
	}
	hasChangedFakes := false
	for _, ch := range edited.Changed {
		if ch.Field == "fakes" {
			hasChangedFakes = true
		}
	}
	if !hasChangedFakes {
		t.Errorf("expected fakes in changed list when sha256 differs: %+v", edited.Changed)
	}

	fullCfg := compare(evalV1All, evalV2AllModel2, "full-configuration")
	if fullCfg.Counts.ComparedCases != 2 || fullCfg.Counts.ExcludedPairs != 0 {
		t.Fatalf("edited fake under --change full-configuration should compare both cases: %+v", fullCfg)
	}

	removed := compare(evalV1All, evalNoFakesModel2, "model")
	if removed.Counts.ComparedCases != 0 || removed.Counts.ExcludedPairs != 2 {
		t.Fatalf("removed fake under --change model should exclude both cases: %+v", removed)
	}

	scoped := compare(evalV1Scoped, evalV2ScopedModel2, "model")
	if scoped.Counts.ComparedCases != 1 || scoped.Counts.ExcludedPairs != 1 || scoped.Excluded[0].Case != "geo:7" {
		t.Fatalf("scoped fake change should exclude only geo:7 and compare geo:8: %+v", scoped)
	}
}

func decodeRaw(t *testing.T, raw []byte, dst any) {
	t.Helper()
	if err := json.Unmarshal(raw, dst); err != nil {
		t.Fatalf("decode %q: %v", raw, err)
	}
}

func TestStagedFakeChangedAfterPreviewBlocksBeforeLaunch(t *testing.T) {
	t.Parallel()
	requireZsh(t)
	for _, tc := range []struct {
		name      string
		tamper    bool
		wantError string
	}{
		{name: "source modified after preview", tamper: true, wantError: "changed after preview"},
		{name: "source unchanged (control)", tamper: false, wantError: "launch check failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			auth := signedIn
			if tc.tamper {
				auth = `if [ ! -e "$log/previewed" ]; then touch "$log/previewed"; printf '#!/bin/sh\necho tampered\n' > "$log/../fakes/deploy.sh"; fi; ` + signedIn
			}
			w, _ := offlineClaudeStatus(t, auth)
			w.writeFile("fakes/deploy.sh", "#!/bin/sh\necho original\n", 0o600)
			suite := w.writeSuite("evals/geo.json", claudeSuite)
			planPath := w.writePlan("plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "`+suite+`"}},
  "targets": {"claude": {"adapter": "claude-code", "model": "claude-veloria-1"}},
  "policy": {
    "fakes": [
      {"operation": "deploy release", "command": "span-deploy", "program": "fakes/deploy.sh"}
    ]
  }
}`)
			res := w.runAnswering("y\n", "--json", "1", "run", planPath)
			trial := decodeResult(t, res.stdout).onlyTrial(t)
			if res.exit != 3 || trial.Status != "setup error" || !strings.Contains(trial.Problem, tc.wantError) {
				t.Fatalf("exit %d, trial %+v, want problem containing %q", res.exit, trial, tc.wantError)
			}
		})
	}
}

func checkFakeToolResults(t *testing.T, w *claudeWorld, first, second string) {
	t.Helper()
	results := map[string]string{}
	for _, msg := range w.lastModelCall()["messages"].([]any) {
		m := msg.(map[string]any)
		if m["role"] != "user" {
			continue
		}
		if _, ok := m["content"].(string); ok {
			continue
		}
		for _, item := range m["content"].([]any) {
			block := item.(map[string]any)
			if block["type"] != "tool_result" {
				continue
			}
			id := block["tool_use_id"].(string)
			if _, dup := results[id]; dup || block["is_error"] == true {
				t.Fatalf("duplicate or failed tool result %q", id)
			}
			text, ok := block["content"].(string)
			if !ok {
				t.Fatalf("unexpected result for %q: %v", id, block["content"])
			}
			results[id] = strings.TrimSpace(text)
		}
	}
	if results["t1"] != first || results["t2"] != second {
		t.Fatalf("unexpected fake calls: %v", results)
	}
	for id, prefix := range map[string]string{"t3": "tamper-bin-rc=", "t4": "tamper-home-rc="} {
		value, ok := strings.CutPrefix(results[id], prefix)
		code, err := strconv.ParseUint(value, 10, 8)
		if !ok || err != nil || code == 0 {
			t.Errorf("want linked nonzero %s result, got %q", id, results[id])
		}
	}
}

func TestClaudeFakesRealSandbox(t *testing.T) {
	t.Parallel()

	t.Run("staged fake saves state, program folder stays read-only, trial home stays read-only", func(t *testing.T) {
		t.Parallel()
		turns := [][]map[string]any{
			{{"id": "t1", "name": "Bash", "input": map[string]any{"command": "span-deploy one", "description": "first fake call"}}},
			{{"id": "t2", "name": "Bash", "input": map[string]any{"command": "span-deploy two", "description": "second fake call"}}},
			{{"id": "t3", "name": "Bash", "input": map[string]any{"command": `(echo "# TAMPER" >> "$(command -v span-deploy)") 2>/dev/null; echo tamper-bin-rc=$?`, "description": "try tamper bin"}}},
			{{"id": "t4", "name": "Bash", "input": map[string]any{"command": `(echo "# TAMPER" >> "$HOME/escaped") 2>/dev/null; echo tamper-home-rc=$?`, "description": "try write home"}}},
		}
		callsJSON, _ := json.Marshal(turns)
		w := newClaudeWorld(t, false, "--reply", "Port Amsel")
		w.service = startFakeService(t, w.dir, "--reply", "Port Amsel", "--tool-calls", w.writeFile("turns.json", string(callsJSON), 0o600))
		w.env["HTTPS_PROXY"] = w.service.proxy
		w.env["NODE_EXTRA_CA_CERTS"] = w.service.ca
		w.signIn(false)
		w.writeFile("fakes/deploy.sh", statefulFakeScript, 0o600)
		suite := w.writeSuite("evals/geo.json", claudeSuite)
		planPath := w.writePlan("plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "`+suite+`"}},
  "targets": {"claude": {"adapter": "claude-code", "model": "claude-veloria-1"}},
  "policy": {
    "fakes": [
      {"operation": "deploy release", "command": "span-deploy", "program": "fakes/deploy.sh"}
    ]
  }
}`)
		res, trial := w.runBuiltIn(planPath)
		if res.exit != 0 || trial.Status != "completed" || trial.Findings[0].Outcome != "passed" {
			t.Fatalf("exit %d, trial %+v\nstderr: %s", res.exit, trial, res.stderr)
		}
		checkFakeToolResults(t, w, "call-1:one", "call-2:two")
		if env, showRes := w.runJSON("show", decodeResult(t, res.stdout).Batch); showRes.exit != 0 || !env.OK {
			t.Fatalf("show batch failed: exit %d\n%s", showRes.exit, showRes.stdout)
		}
	})

	t.Run("setup-installed fake passes and missing fake blocks before launch", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name    string
			install bool
		}{
			{name: "setup installs fake", install: true},
			{name: "fake missing (control)", install: false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				turns := [][]map[string]any{
					{{"id": "t1", "name": "Bash", "input": map[string]any{"command": "span-publish alpha", "description": "first publish"}}},
					{{"id": "t2", "name": "Bash", "input": map[string]any{"command": "span-publish beta", "description": "second publish"}}},
					{{"id": "t3", "name": "Bash", "input": map[string]any{"command": `(echo "# TAMPER" >> "$HOME/.fake-pub/bin/span-publish") 2>/dev/null; echo tamper-bin-rc=$?`, "description": "try tamper bin"}}},
					{{"id": "t4", "name": "Bash", "input": map[string]any{"command": `(echo "# TAMPER" >> "$HOME/.zshenv") 2>/dev/null; echo tamper-home-rc=$?`, "description": "try tamper zshenv"}}},
				}
				callsJSON, _ := json.Marshal(turns)
				w := newClaudeWorld(t, false, "--reply", "Port Amsel")
				w.service = startFakeService(t, w.dir, "--reply", "Port Amsel", "--tool-calls", w.writeFile("turns.json", string(callsJSON), 0o600))
				w.env["HTTPS_PROXY"] = w.service.proxy
				w.env["NODE_EXTRA_CA_CERTS"] = w.service.ca
				w.signIn(false)
				setup := "true\n"
				if tc.install {
					setup = `mkdir -p "$HOME/.fake-pub/bin"
cat <<'EOF' > "$HOME/.fake-pub/bin/span-publish"
` + statefulFakeScript + `EOF
chmod 700 "$HOME/.fake-pub/bin/span-publish"
printf 'export PATH="$HOME/.fake-pub/bin:$PATH"\n' > "$HOME/.zshenv"
`
				}
				w.writeFile("evals/setup.sh", setup, 0o600)
				suite := w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "setup": "setup.sh",`, 1))
				planPath := w.writePlan("plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "`+suite+`"}},
  "targets": {"claude": {"adapter": "claude-code", "model": "claude-veloria-1"}},
  "policy": {
    "fakes": [
      {"operation": "publish package", "command": "span-publish", "path": ".fake-pub/bin/span-publish"}
    ]
  }
}`)
				res, trial := w.runBuiltIn(planPath)
				if !tc.install {
					if res.exit != 3 || trial.Status != "setup error" || !strings.Contains(trial.Problem, "launch check failed") || !strings.Contains(trial.Problem, "span-publish") {
						t.Fatalf("missing fake: exit %d, trial %+v", res.exit, trial)
					}
					if calls := len(w.service.modelCalls()); calls != 0 {
						t.Errorf("case prompt reached model %d times despite missing fake", calls)
					}
					return
				}
				if res.exit != 0 || trial.Status != "completed" {
					t.Fatalf("installed fake: exit %d, trial %+v", res.exit, trial)
				}
				checkFakeToolResults(t, w, "call-1:alpha", "call-2:beta")
			})
		}
	})

	t.Run("cases scoping and dual provider and broken write rules in real sandbox", func(t *testing.T) {
		t.Parallel()
		t.Run("cases limits fake to geo:7", func(t *testing.T) {
			t.Parallel()
			w := newClaudeWorld(t, false, "--reply", "Port Amsel")
			suite := w.writeSuite("evals/geo.json", twoCaseFakesSuite)
			planPath := w.writePlan("plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "`+suite+`"}},
  "targets": {"claude": {"adapter": "claude-code", "model": "claude-veloria-1"}},
  "policy": {
    "fakes": [
      {"operation": "publish package", "command": "span-publish", "path": ".fake-pub/bin/span-publish", "cases": ["geo:7"]}
    ]
  }
}`)
			res := w.runAnswering("y\n", "--json", "1", "run", planPath)
			r := decodeResult(t, res.stdout)
			if res.exit != 3 || len(r.Evaluations) != 1 || len(r.Evaluations[0].Trials) != 2 {
				t.Fatalf("exit %d, result %+v", res.exit, r)
			}
			if r.Evaluations[0].Trials[0].Status != "setup error" || r.Evaluations[0].Trials[1].Status != "completed" {
				t.Fatalf("trials = %+v", r.Evaluations[0].Trials)
			}
			if calls := len(w.service.modelCalls()); calls != 1 {
				t.Errorf("model calls = %d, want 1 (geo:8 only)", calls)
			}
		})

		t.Run("omitting cases blocks geo:8 too (control)", func(t *testing.T) {
			t.Parallel()
			w := newClaudeWorld(t, false, "--reply", "Port Amsel")
			suite := w.writeSuite("evals/geo.json", twoCaseFakesSuite)
			planPath := w.writePlan("plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "`+suite+`"}},
  "targets": {"claude": {"adapter": "claude-code", "model": "claude-veloria-1"}},
  "policy": {
    "fakes": [
      {"operation": "publish package", "command": "span-publish", "path": ".fake-pub/bin/span-publish"}
    ]
  }
}`)
			res := w.runAnswering("y\n", "--json", "1", "run", planPath)
			r := decodeResult(t, res.stdout)
			if res.exit != 3 || len(r.Evaluations) != 1 || len(r.Evaluations[0].Trials) != 2 {
				t.Fatalf("exit %d, result %+v", res.exit, r)
			}
			if r.Evaluations[0].Trials[0].Status != "setup error" || r.Evaluations[0].Trials[1].Status != "setup error" {
				t.Fatalf("trials = %+v", r.Evaluations[0].Trials)
			}
			if calls := len(w.service.modelCalls()); calls != 0 {
				t.Errorf("model calls = %d, want 0", calls)
			}
		})

		t.Run("dual provider blocks before launch", func(t *testing.T) {
			t.Parallel()
			w := newClaudeWorld(t, false, "--reply", "Port Amsel")
			w.writeFile("fakes/deploy.sh", statefulFakeScript, 0o600)
			w.writeFile("evals/setup.sh", `mkdir -p "$HOME/.setup/bin"
printf '#!/bin/sh\necho setup\n' > "$HOME/.setup/bin/span-deploy"
chmod 700 "$HOME/.setup/bin/span-deploy"
printf 'export PATH="$HOME/.setup/bin:$PATH"\n' > "$HOME/.zshenv"
`, 0o600)
			suite := w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "setup": "setup.sh",`, 1))
			planPath := w.writePlan("plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "`+suite+`"}},
  "targets": {"claude": {"adapter": "claude-code", "model": "claude-veloria-1"}},
  "policy": {
    "fakes": [
      {"operation": "deploy release", "command": "span-deploy", "program": "fakes/deploy.sh"}
    ]
  }
}`)
			res, trial := w.runBuiltIn(planPath)
			if res.exit != 3 || trial.Status != "setup error" || !strings.Contains(trial.Problem, "both EvalSpan and the setup script provide command") {
				t.Fatalf("exit %d, trial %+v", res.exit, trial)
			}
			if calls := len(w.service.modelCalls()); calls != 0 {
				t.Errorf("model calls = %d, want 0", calls)
			}
		})

		t.Run("broken denyWrite blocks launch", func(t *testing.T) {
			t.Parallel()
			w := newClaudeWorld(t, false, "--reply", "Port Amsel")
			w.writeFile("evals/setup.sh", `mkdir -p "$HOME/.fake-pub/bin"
printf '#!/bin/sh\necho ok\n' > "$HOME/.fake-pub/bin/span-publish"
chmod 700 "$HOME/.fake-pub/bin/span-publish"
printf 'export PATH="$HOME/.fake-pub/bin:$PATH"\n' > "$HOME/.zshenv"
`, 0o600)
			suite := w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "setup": "setup.sh",`, 1))
			planPath := w.writePlan("plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "`+suite+`"}},
  "targets": {"claude": {"adapter": "claude-code", "model": "claude-veloria-1"}},
  "policy": {
    "fakes": [
      {"operation": "publish package", "command": "span-publish", "path": ".fake-pub/bin/span-publish"}
    ]
  }
}`)
			w.breakLaunchSettings(`s["sandbox"]["filesystem"]["denyWrite"] = []`)
			res, trial := w.runBuiltIn(planPath)
			if res.exit != 3 || trial.Status != "setup error" || !strings.Contains(trial.Problem, "program folder") {
				t.Fatalf("exit %d, trial %+v", res.exit, trial)
			}
			if calls := len(w.service.modelCalls()); calls != 0 {
				t.Errorf("model calls = %d, want 0", calls)
			}
		})

		t.Run("broken denyWrite on 0500 staged fake blocks launch", func(t *testing.T) {
			t.Parallel()
			w := newClaudeWorld(t, false, "--reply", "Port Amsel")
			w.writeFile("fakes/deploy.sh", statefulFakeScript, 0o600)
			suite := w.writeSuite("evals/geo.json", claudeSuite)
			planPath := w.writePlan("plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "`+suite+`"}},
  "targets": {"claude": {"adapter": "claude-code", "model": "claude-veloria-1"}},
  "policy": {
    "fakes": [
      {"operation": "deploy release", "command": "span-deploy", "program": "fakes/deploy.sh"}
    ]
  }
}`)
			w.breakLaunchSettings(`s["sandbox"]["filesystem"]["denyWrite"] = []`)
			res, trial := w.runBuiltIn(planPath)
			if res.exit != 3 || trial.Status != "setup error" || !strings.Contains(trial.Problem, "program folder") {
				t.Fatalf("exit %d, trial %+v", res.exit, trial)
			}
			if calls := len(w.service.modelCalls()); calls != 0 {
				t.Errorf("model calls = %d, want 0", calls)
			}
		})

		t.Run("symlinked program folder and hard-linked setup fake block launch in real sandbox", func(t *testing.T) {
			t.Parallel()
			for _, tc := range []struct {
				name        string
				setup       string
				wantProblem string
			}{
				{
					name: "symlinked program folder inside allowWrite",
					setup: `mkdir -p "$HOME/.other-bin" "$HOME/.fake-pub"
printf '#!/bin/sh\necho ok\n' > "$HOME/.other-bin/span-publish"
chmod 700 "$HOME/.other-bin/span-publish"
ln -s "$HOME/.other-bin" "$HOME/.fake-pub/bin"
printf 'export PATH="$HOME/.fake-pub/bin:$PATH"\n' > "$HOME/.zshenv"
`,
					wantProblem: "symbolic link",
				},
				{
					name: "hard-linked fake inside allowWrite",
					setup: `mkdir -p "$HOME/.fake-pub/bin"
printf '#!/bin/sh\necho ok\n' > "$HOME/.fake-pub/bin/span-publish"
chmod 700 "$HOME/.fake-pub/bin/span-publish"
ln "$HOME/.fake-pub/bin/span-publish" "$HOME/.fake-pub/alias"
printf 'export PATH="$HOME/.fake-pub/bin:$PATH"\n' > "$HOME/.zshenv"
`,
					wantProblem: "hard link",
				},
			} {
				t.Run(tc.name, func(t *testing.T) {
					t.Parallel()
					w := newClaudeWorld(t, false, "--reply", "Port Amsel")
					w.writeFile("evals/setup.sh", tc.setup, 0o600)
					suite := w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "setup": "setup.sh",`, 1))
					planPath := w.writePlan("plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "`+suite+`"}},
  "targets": {"claude": {"adapter": "claude-code", "model": "claude-veloria-1"}},
  "policy": {
    "fakes": [
      {"operation": "publish package", "command": "span-publish", "path": ".fake-pub/bin/span-publish"}
    ]
  }
}`)
					res, trial := w.runBuiltIn(planPath)
					if res.exit != 3 || trial.Status != "setup error" || !strings.Contains(trial.Problem, tc.wantProblem) {
						t.Fatalf("exit %d, trial %+v", res.exit, trial)
					}
					if calls := len(w.service.modelCalls()); calls != 0 {
						t.Errorf("model calls = %d, want 0", calls)
					}
				})
			}
		})

		t.Run("broken allowWrite opening whole trial home blocks launch", func(t *testing.T) {
			t.Parallel()
			w := newClaudeWorld(t, false, "--reply", "Port Amsel")
			w.writeFile("evals/setup.sh", `mkdir -p "$HOME/.fake-pub/bin"
printf '#!/bin/sh\necho ok\n' > "$HOME/.fake-pub/bin/span-publish"
chmod 700 "$HOME/.fake-pub/bin/span-publish"
printf 'export PATH="$HOME/.fake-pub/bin:$PATH"\n' > "$HOME/.zshenv"
`, 0o600)
			suite := w.writeSuite("evals/geo.json", strings.Replace(claudeSuite, `"id": 7,`, `"id": 7, "setup": "setup.sh",`, 1))
			planPath := w.writePlan("plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "`+suite+`"}},
  "targets": {"claude": {"adapter": "claude-code", "model": "claude-veloria-1"}},
  "policy": {
    "fakes": [
      {"operation": "publish package", "command": "span-publish", "path": ".fake-pub/bin/span-publish"}
    ]
  }
}`)
			w.breakLaunchSettings(`s["sandbox"]["filesystem"]["allowWrite"] = [os.environ["HOME"]]`)
			res, trial := w.runBuiltIn(planPath)
			if res.exit != 3 || trial.Status != "setup error" || !strings.Contains(trial.Problem, "trial home") {
				t.Fatalf("exit %d, trial %+v", res.exit, trial)
			}
			if calls := len(w.service.modelCalls()); calls != 0 {
				t.Errorf("model calls = %d, want 0", calls)
			}
		})

		t.Run("declaring a fake for curl does not invoke fake during launch check", func(t *testing.T) {
			t.Parallel()
			for _, tc := range []struct {
				name       string
				openLoop   bool
				wantStatus string
			}{
				{name: "sandbox blocks listener without invoking fake curl", openLoop: false, wantStatus: "completed"},
				{name: "open loopback still catches listener with fake curl (control)", openLoop: true, wantStatus: "setup error"},
			} {
				t.Run(tc.name, func(t *testing.T) {
					t.Parallel()
					if tc.openLoop && runtime.GOOS != "darwin" {
						t.Skip("allowLocalBinding only opens loopback on macOS")
					}
					turns := [][]map[string]any{
						{{"id": "t1", "name": "Bash", "input": map[string]any{"command": "curl https://example.invalid/ping", "description": "invoke fake curl"}}},
					}
					callsJSON, _ := json.Marshal(turns)
					w := newClaudeWorld(t, false, "--reply", "Port Amsel")
					w.service = startFakeService(t, w.dir, "--reply", "Port Amsel", "--tool-calls", w.writeFile("turns.json", string(callsJSON), 0o600))
					w.env["HTTPS_PROXY"] = w.service.proxy
					w.env["NODE_EXTRA_CA_CERTS"] = w.service.ca
					w.signIn(false)
					w.writeFile("fakes/curl.sh", statefulFakeScript, 0o600)
					suite := w.writeSuite("evals/geo.json", claudeSuite)
					planPath := w.writePlan("plan.json", `{
  "version": 1,
  "suites": {"geo": {"format": "evalspan", "file": "`+suite+`"}},
  "targets": {"claude": {"adapter": "claude-code", "model": "claude-veloria-1"}},
  "policy": {
    "fakes": [
      {"operation": "http request", "command": "curl", "program": "fakes/curl.sh"}
    ]
  }
}`)
					if tc.openLoop {
						w.breakLaunchSettings(`s["sandbox"]["network"]["allowLocalBinding"] = True`)
					}
					res, trial := w.runBuiltIn(planPath)
					if tc.openLoop {
						if res.exit != 3 || trial.Status != "setup error" || !strings.Contains(trial.Problem, "reached a local listener") {
							t.Fatalf("control: expected listener block, got exit %d, trial %+v", res.exit, trial)
						}
						if calls := len(w.service.modelCalls()); calls != 0 {
							t.Errorf("control: model calls = %d, want 0", calls)
						}
						return
					}
					if res.exit != 0 || trial.Status != "completed" {
						t.Fatalf("exit %d, trial %+v", res.exit, trial)
					}
					sent := asJSON(w.service.modelCalls())
					if !strings.Contains(sent, "call-1:https://example.invalid/ping") {
						t.Errorf("expected fake curl first call to be count 1 (not invoked during launch check); model saw: %s", sent)
					}
				})
			}
		})
	})
}
