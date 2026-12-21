package e2e

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

func TestRegisteredAdapterIsListedUntilRemoved(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newScriptedAdapter("replay", validDescribe)

	if got := s.list(); len(got) != 0 {
		t.Fatalf("a new EvalSpan folder lists adapters: %v", got)
	}

	s.register("replay", replay)

	got := s.list()
	entry, ok := got["replay"]
	if !ok || len(got) != 1 {
		t.Fatalf("after register, list = %v, want only replay", got)
	}
	if entry.Program != scriptedAdapterBin {
		t.Errorf("program = %q, want %q", entry.Program, scriptedAdapterBin)
	}
	if want := replay.command()[1:]; !slices.Equal(entry.Args, want) {
		t.Errorf("args = %q, want %q", entry.Args, want)
	}

	env, res := s.runJSON("adapter", "remove", "replay")
	if res.exit != 0 || !env.OK {
		t.Fatalf("remove: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
	}
	if got := s.list(); len(got) != 0 {
		t.Fatalf("after remove, list = %v, want nothing", got)
	}
}

func TestProgramFollowsLinksBeforeParentComponents(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newScriptedAdapter("replay", validDescribe)
	if err := os.MkdirAll(filepath.Join(s.dir, "actual/sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("actual/sub", filepath.Join(s.dir, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(scriptedAdapterBin, filepath.Join(s.dir, "actual/replay")); err != nil {
		t.Fatal(err)
	}
	s.writeFile("replay", "#!/bin/sh\nexit 3\n", 0o700)
	s.env["PATH"] = s.dir + "/link/.."
	for name, program := range map[string]string{"relative": "link/../replay", "absolute": s.dir + "/link/../replay", "path": "replay"} {
		args := replay.registerArgs(name)
		args[3] = program
		if env, res := s.runJSON(args...); !env.OK || res.exit != 0 {
			t.Fatalf("register %s: %s", program, res.stdout)
		}
	}
	delete(s.env, "PATH")
	if entries := s.list(); len(entries) != 3 || replay.launches() != 6 {
		t.Errorf("the requested executable didn't run for every register and list: %d launches", replay.launches())
	}
}

func TestListShowsWhatDescribeReports(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newScriptedAdapter("replay", validDescribe)
	s.register("replay", replay)

	type description struct {
		Adapter          struct{ Name, Version string }
		Harness          struct{ Name, Version string }
		ContractVersions []int
		Capabilities     []string
		Settings         []struct {
			Name   string
			Values []string
		}
		ShortModelNames []string
	}
	describeOf := func() description {
		t.Helper()
		entry, ok := s.list()["replay"]
		if !ok {
			t.Fatal("replay isn't listed")
		}
		var d description
		if err := json.Unmarshal(entry.Describe, &d); err != nil {
			t.Fatalf("describe in list: %v\n%s", err, entry.Describe)
		}
		return d
	}

	d := describeOf()
	if d.Adapter.Version != "0.3.1" || d.Harness.Name != "Replay Harness" || d.Harness.Version != "7.2.0" {
		t.Errorf("versions = %+v %+v, want scripted 0.3.1 and Replay Harness 7.2.0", d.Adapter, d.Harness)
	}
	if !slices.Equal(d.ContractVersions, []int{1}) {
		t.Errorf("contract versions = %v, want [1]", d.ContractVersions)
	}
	if !slices.Equal(d.Capabilities, []string{"answer", "requests", "results"}) {
		t.Errorf("capabilities = %v", d.Capabilities)
	}
	if len(d.Settings) != 1 || d.Settings[0].Name != "effort" || !slices.Equal(d.Settings[0].Values, []string{"low", "high"}) {
		t.Errorf("settings = %+v", d.Settings)
	}
	if !slices.Equal(d.ShortModelNames, []string{"swift", "steady"}) {
		t.Errorf("short model names = %v", d.ShortModelNames)
	}

	text := s.run("adapter", "list")
	for _, want := range []string{
		"replay", "scripted 0.3.1", "Replay Harness 7.2.0", "contract versions: 1",
		"capabilities: answer, requests, results", "effort (low, high)", "short model names: swift, steady",
	} {
		if !strings.Contains(text.stdout, want) {
			t.Errorf("plain list lacks %q:\n%s", want, text.stdout)
		}
	}

	replay.setDescribe(strings.NewReplacer(`"0.3.1"`, `"0.4.0"`, `"swift", "steady"`, `"brisk"`).Replace(validDescribe))
	d = describeOf()
	if d.Adapter.Version != "0.4.0" || !slices.Equal(d.ShortModelNames, []string{"brisk"}) {
		t.Errorf("after the update, list shows %s %v, want 0.4.0 [brisk]", d.Adapter.Version, d.ShortModelNames)
	}
}

func TestListDistinguishesEffortValues(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newScriptedAdapter("replay", validDescribe)
	s.register("replay", replay)
	for _, tc := range []struct{ setting, want string }{
		{`{"name":"effort"}`, "effort"},
		{`{"name":"effort","values":[]}`, "effort (no values accepted)"},
		{`{"name":"effort","values":["low","high"]}`, "effort (low, high)"},
	} {
		replay.setDescribe(strings.Replace(validDescribe, `{"name": "effort", "values": ["low", "high"]}`, tc.setting, 1))
		res := s.run("adapter", "list")
		if res.exit != 0 || !strings.Contains(res.stdout, "  settings: "+tc.want+"\n") {
			t.Errorf("setting %s: want %q, got exit %d\n%s%s", tc.setting, tc.want, res.exit, res.stdout, res.stderr)
		}
	}
}

func TestDescribeIsReadStrictly(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		describe string
		code     string
		message  string
	}{
		{"unknown field", strings.Replace(validDescribe, `"contractVersions"`, `"shade": "teal", "contractVersions"`, 1), "adapter_describe_invalid", "unknown field \"shade\""},
		{"duplicate key", strings.Replace(validDescribe, `"contractVersions": [1]`, `"contractVersions": [1], "contractVersions": [1]`, 1), "adapter_describe_invalid", "duplicate key \"contractVersions\""},
		{"null version", strings.Replace(validDescribe, `"7.2.0"`, `null`, 1), "adapter_describe_invalid", "$.harness.version"},
		{"null contract version", strings.Replace(validDescribe, `[1]`, `[1, null]`, 1), "adapter_describe_invalid", "$.contractVersions[1]"},
		{"null setting value", strings.Replace(validDescribe, `"low"`, `null`, 1), "adapter_describe_invalid", "$.settings[0].values[0]"},
		{"blank setting value", strings.Replace(validDescribe, `"low"`, `"  "`, 1), "adapter_describe_invalid", `blank value for setting "effort"`},
		{"duplicate setting value", strings.Replace(validDescribe, `"high"`, `"low"`, 1), "adapter_describe_invalid", `value "low" twice for setting "effort"`},
		{"missing harness version", strings.Replace(validDescribe, `, "version": "7.2.0"`, ``, 1), "adapter_describe_invalid", "missing harness.version"},
		{"missing short model names", strings.Replace(validDescribe, `,
  "shortModelNames": ["swift", "steady"]`, ``, 1), "adapter_describe_invalid", "missing shortModelNames"},
		{"claims coverage", strings.Replace(validDescribe, `"answer",`, `"answer", "coverage",`, 1), "adapter_describe_invalid", "\"coverage\", which EvalSpan works out itself"},
		{"unknown capability", strings.Replace(validDescribe, `"answer",`, `"telepathy",`, 1), "adapter_describe_invalid", "unknown capability \"telepathy\""},
		{"contract version twice", strings.Replace(validDescribe, `"contractVersions": [1]`, `"contractVersions": [1, 1]`, 1), "adapter_describe_invalid", "contract version 1 twice"},
		{"unsupported contract", strings.Replace(validDescribe, `"contractVersions": [1]`, `"contractVersions": [2]`, 1), "adapter_contract_unsupported", "supports contract versions [2]"},
		{"key in another case", strings.Replace(validDescribe, `"capabilities"`, `"CAPABILITIES"`, 1), "adapter_describe_invalid", "unknown field \"CAPABILITIES\""},
		{"key twice in different cases", strings.Replace(validDescribe, `"capabilities": ["answer", "requests", "results"]`, `"capabilities": ["answer"], "Capabilities": ["trace"]`, 1), "adapter_describe_invalid", "unknown field \"Capabilities\""},
		{"not JSON", `"plain text, not an object"`, "adapter_describe_invalid", "must be an object, not string"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newSandbox(t)
			bad := s.newScriptedAdapter("bad", tc.describe)
			env, res := s.runJSON(bad.registerArgs("bad")...)
			expectError(t, env, res, 2, tc.code)
			if !strings.Contains(env.Error.Message, tc.message) {
				t.Errorf("message %q doesn't name the problem %q", env.Error.Message, tc.message)
			}
			if got := s.list(); len(got) != 0 {
				t.Errorf("a rejected adapter was registered: %v", got)
			}

			bad.setDescribe(validDescribe)
			s.register("bad", bad)
		})
	}
}

func TestDescribeOutputIsBounded(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	atLimit := strings.Replace(validDescribe, "scripted", "scripted"+strings.Repeat("x", (1<<20)-len(validDescribe)-1), 1)
	replay := s.newScriptedAdapter("replay", "{ "+atLimit[1:])
	env, res := s.runJSON(replay.registerArgs("replay")...)
	if env.OK {
		t.Fatal("registered an adapter that printed more than 1 MiB")
	}
	expectError(t, env, res, 2, "adapter_describe_invalid")
	if len(s.list()) != 0 || replay.launches() != 1 {
		t.Fatal("expected one rejected describe and no saved registration")
	}
	replay.setDescribe(atLimit)
	s.register("replay", replay)
}

func TestDescribeThatFailsIsNotRegistered(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	broken := s.writeFile("bin/broken-adapter", "#!/bin/sh\necho 'partial' >&2\nexit 3\n", 0o700)
	env, res := s.runJSON("adapter", "register", "broken", broken)
	expectError(t, env, res, 2, "adapter_describe_failed")
	if strings.Contains(env.Error.Message, "partial") {
		t.Errorf("the error message repeats the adapter's output: %q", env.Error.Message)
	}

	missing := filepath.Join(s.dir, "bin", "no-such-adapter")
	env, res = s.runJSON("adapter", "register", "missing", missing)
	expectError(t, env, res, 2, "adapter_program_not_found")

	if got := s.list(); len(got) != 0 {
		t.Errorf("failed registrations were saved: %v", got)
	}

	s.writeFile("bin/broken-adapter", "#!/bin/sh\ncat <<'JSON'\n"+validDescribe+"\nJSON\n", 0o700)
	env, res = s.runJSON("adapter", "register", "broken", broken)
	if res.exit != 0 || !env.OK {
		t.Fatalf("a working adapter wasn't registered: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
	}
}

func TestAdapterNamesCanEndInAHyphen(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newScriptedAdapter("replay", validDescribe)
	for _, name := range []string{"1replay", strings.Repeat("a", 64) + "-"} {
		env, res := s.runJSON(replay.registerArgs(name)...)
		expectError(t, env, res, 2, "invalid_adapter_name")
	}
	s.register("replay-", replay)
	s.register(strings.Repeat("a", 63)+"-", replay)
	if len(s.list()) != 2 || replay.launches() != 4 {
		t.Fatal("expected only the two valid names to register and run")
	}
}

func TestRemoveFromMissingHomeDoesNotCreateIt(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	env, res := s.runJSON("adapter", "remove", "absent")
	expectError(t, env, res, 2, "adapter_not_registered")
	if _, err := os.Stat(s.env["EVALSPAN_HOME"]); !os.IsNotExist(err) {
		t.Fatalf("expected the home to remain absent, got %v", err)
	}

	s.register("present", s.newScriptedAdapter("present", validDescribe))
	if _, err := os.Stat(s.env["EVALSPAN_HOME"]); err != nil {
		t.Fatalf("register didn't create the home: %v", err)
	}
	if env, res := s.runJSON("adapter", "remove", "present"); !env.OK || res.exit != 0 {
		t.Fatalf("remove: %s", res.stdout)
	}
	if got := s.list(); len(got) != 0 {
		t.Errorf("after remove, list = %v, want nothing", got)
	}
}

func TestBuiltInNamesAreReserved(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	impostor := s.newScriptedAdapter("impostor", validDescribe)
	for _, name := range []string{"claude-code", "pi", "codex-cli"} {
		env, res := s.runJSON(impostor.registerArgs(name)...)
		expectError(t, env, res, 2, "adapter_name_reserved")

		env, res = s.runJSON("adapter", "remove", name)
		expectError(t, env, res, 2, "adapter_name_reserved")
	}
	if n := impostor.launches(); n != 0 {
		t.Errorf("an adapter offered under a built-in name was launched %d times", n)
	}
	if got := s.list(); len(got) != 0 {
		t.Errorf("a built-in name was registered: %v", got)
	}

	s.register("pi-fork", impostor)
	if _, ok := s.list()["pi-fork"]; !ok {
		t.Error("pi-fork wasn't registered")
	}
}

func TestUnregisteredAdapterIsNeverRun(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	kept := s.newScriptedAdapter("kept", validDescribe)
	dropped := s.newScriptedAdapter("dropped", validDescribe)
	s.register("kept", kept)
	s.register("dropped", dropped)

	before := dropped.launches()
	s.list()
	if dropped.launches() != before+1 {
		t.Fatalf("list didn't run describe for a registered adapter")
	}

	if env, res := s.runJSON("adapter", "remove", "dropped"); res.exit != 0 || !env.OK {
		t.Fatalf("remove: exit %d\n%s%s", res.exit, res.stdout, res.stderr)
	}
	afterRemove := dropped.launches()
	keptBefore := kept.launches()
	s.list()
	s.run("adapter", "list")
	if n := dropped.launches() - afterRemove; n != 0 {
		t.Errorf("a removed adapter was launched %d times", n)
	}
	if kept.launches() != keptBefore+2 {
		t.Errorf("the adapter still registered wasn't described by each list")
	}

	env, res := s.runJSON("adapter", "remove", "dropped")
	expectError(t, env, res, 2, "adapter_not_registered")
	if n := dropped.launches() - afterRemove; n != 0 {
		t.Errorf("a removed adapter was launched %d times", n)
	}
}

func TestListDoesNotLaunchAnAdapterRemovedWhileDescribingAnother(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	delete(s.env, "EVALSPAN_HOME")
	first := s.writeFile("first", "#!/bin/sh\necho '"+validDescribe+"'\n", 0o700)
	if res := s.run("adapter", "register", "first", first, evalspanBin); res.exit != 0 {
		t.Fatal(res.stderr)
	}
	second := s.newScriptedAdapter("second", validDescribe)
	s.register("second", second)
	s.writeFile("first", `#!/bin/sh
set -eu
"$1" adapter remove second >&2
echo '`+validDescribe+`'
`, 0o700)
	got := s.list()
	if second.launches() != 1 || len(got) != 1 || got["first"].Describe == nil {
		t.Fatalf("list after removal: %v; second launched %d times", got, second.launches())
	}
}

func TestRegisteringATakenNameIsRefused(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	first := s.newScriptedAdapter("first", validDescribe)
	second := s.newScriptedAdapter("second", validDescribe)
	s.register("replay", first)

	env, res := s.runJSON(second.registerArgs("replay")...)
	expectError(t, env, res, 5, "adapter_already_registered")
	if n := second.launches(); n != 0 {
		t.Errorf("the refused adapter was launched %d times", n)
	}
	if got := s.list()["replay"]; !slices.Contains(got.Args, first.fixture) {
		t.Errorf("the first registration was replaced: %v", got.Args)
	}

	s.run("adapter", "remove", "replay")
	s.register("replay", second)
	if got := s.list()["replay"]; !slices.Contains(got.Args, second.fixture) {
		t.Errorf("the new registration wasn't saved: %v", got.Args)
	}
}

func TestListShowsAnAdapterWhoseDescribeFails(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	broken := s.newScriptedAdapter("broken", validDescribe)
	working := s.newScriptedAdapter("working", validDescribe)
	s.register("broken", broken)
	s.register("working", working)

	broken.setDescribe(`"not a description"`)
	env, res := s.runJSON("adapter", "list")
	if res.exit != 0 || !env.OK {
		t.Fatalf("list failed as a whole: exit %d %s", res.exit, res.stdout)
	}
	got := listedByName(t, env)
	if e := got["broken"].Error; e == nil || e.Code != "adapter_describe_invalid" || got["broken"].Describe != nil {
		t.Errorf("broken adapter entry = %+v, want an adapter_describe_invalid error and no description", got["broken"])
	}
	text := s.run("adapter", "list")
	if !strings.Contains(text.stdout, "describe failed") {
		t.Errorf("plain list doesn't say describe failed:\n%s", text.stdout)
	}

	if w := got["working"]; w.Error != nil || w.Describe == nil {
		t.Errorf("working adapter entry = %+v, want a description", w)
	}
}

func TestRegisterRefusesArgumentsThatAreNotUTF8(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	log := filepath.Join(s.dir, "launches.log")
	describe := s.writeFile("describe.json", validDescribe, 0o600)
	program := s.writeFile("echo-adapter", "#!/bin/sh\necho \"$1\" >> '"+log+"'\ncat '"+describe+"'\n", 0o700)
	launches := func() string {
		data, err := os.ReadFile(log)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		return string(data)
	}

	env, res := s.runJSON("adapter", "register", "echo", program, "mode-\xff")
	expectError(t, env, res, 2, "invalid_arguments")
	if got := launches(); got != "" {
		t.Errorf("the adapter ran before its arguments were refused: %q", got)
	}
	badDir := filepath.Join(s.dir, "bin-\xff")
	switch err := os.Mkdir(badDir, 0o700); {
	case errors.Is(err, syscall.EILSEQ):
		t.Log("this filesystem refuses names that aren't UTF-8, so a PATH folder can't have one")
	case err != nil:
		t.Fatal(err)
	default:
		if err := os.Symlink(program, filepath.Join(badDir, "echo-adapter")); err != nil {
			t.Fatal(err)
		}
		s.env["PATH"] = badDir + ":/usr/bin:/bin"
		env, res = s.runJSON("adapter", "register", "echo", "echo-adapter", "mode-é")
		expectError(t, env, res, 2, "invalid_arguments")
		delete(s.env, "PATH")
		if got := launches(); got != "" {
			t.Errorf("the adapter ran before its program was refused: %q", got)
		}
	}
	if got := s.list(); len(got) != 0 {
		t.Errorf("list = %v, want nothing", got)
	}

	if env, res := s.runJSON("adapter", "register", "echo", program, "mode-é"); !env.OK || res.exit != 0 {
		t.Fatalf("register with UTF-8: %s %s", res.stdout, res.stderr)
	}
	if got := s.list()["echo"].Args; len(got) != 1 || got[0] != "mode-é" {
		t.Errorf("saved args = %q, want [mode-é]", got)
	}
	if got := launches(); got != "mode-é\nmode-é\n" {
		t.Errorf("launches = %q, want register and list with mode-é", got)
	}
}

func TestRegisterSkipsPathEntriesThisUserCannotRun(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root can run any file with an execute bit")
	}
	s := newSandbox(t)
	replay := s.newScriptedAdapter("replay", validDescribe)
	for _, dir := range []string{"locked", "open"} {
		if err := os.Mkdir(filepath.Join(s.dir, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	locked := s.writeFile("locked/replay", "#!/bin/sh\nexit 3\n", 0o700)
	if err := os.Chmod(locked, 0o070); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(scriptedAdapterBin, filepath.Join(s.dir, "open/replay")); err != nil {
		t.Fatal(err)
	}
	s.env["PATH"] = s.dir + "/locked:" + s.dir + "/open"
	args := replay.registerArgs("found")
	args[3] = "replay"
	env, res := s.runJSON(args...)
	if !env.OK || res.exit != 0 {
		t.Fatalf("register: %s %s", res.stdout, res.stderr)
	}
	if got := s.list()["found"].Program; got != s.dir+"/open/replay" || replay.launches() != 2 {
		t.Errorf("registered %q with %d launches, want %s/open/replay", got, replay.launches(), s.dir)
	}

	if err := os.Chmod(locked, 0o700); err != nil {
		t.Fatal(err)
	}
	args[2] = "first"
	env, res = s.runJSON(args...)
	expectError(t, env, res, 2, "adapter_describe_failed")
}

func TestDescribeThatIsNotUTF8IsRefused(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	register := func(name, harness string) (envelope, commandOutput) {
		describe := s.writeFile(name+".json", strings.Replace(validDescribe, "Replay Harness", harness, 1), 0o600)
		program := s.writeFile(name, "#!/bin/sh\ncat '"+describe+"'\n", 0o700)
		return s.runJSON("adapter", "register", name, program)
	}
	env, res := register("broken", "Replay \xff Harness")
	expectError(t, env, res, 2, "adapter_describe_invalid")

	env, res = register("literal", "Replay \uFFFD Harness")
	if !env.OK || res.exit != 0 {
		t.Fatalf("register: %s", res.stdout)
	}
	if got := string(s.list()["literal"].Describe); !strings.Contains(got, "Replay \uFFFD Harness") {
		t.Errorf("describe = %s", got)
	}
	if _, ok := s.list()["broken"]; ok {
		t.Error("the refused adapter was registered")
	}
}

func TestAdapterNeverReceivesEvalSpanHome(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	seen := filepath.Join(s.dir, "env")
	program := s.writeFile("dump", "#!/bin/sh\nenv > '"+seen+"'\necho '"+validDescribe+"'\n", 0o700)
	if res := s.run("adapter", "register", "dump", program); res.exit != 0 {
		t.Fatal(res.stderr)
	}
	data, err := os.ReadFile(seen)
	if err != nil {
		t.Fatal(err)
	}
	env := "\n" + string(data)
	if !strings.Contains(env, "\nHOME="+s.env["HOME"]+"\n") {
		t.Fatalf("the adapter didn't receive HOME:\n%s", data)
	}
	if strings.Contains(env, "\nEVALSPAN_HOME=") {
		t.Errorf("the adapter received EVALSPAN_HOME:\n%s", data)
	}
}
