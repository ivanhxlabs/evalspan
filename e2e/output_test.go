package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestJSONOutputIsOneVersionedObject(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newScriptedAdapter("replay", validDescribe)

	env, res := s.runJSON(replay.registerArgs("replay")...)
	if res.exit != 0 || env.Version != 1 || env.Action != "adapter.register" || !env.OK || env.Data == nil || env.Error != nil {
		t.Errorf("register envelope = %s", res.stdout)
	}
	env, res = s.runJSON("adapter", "list")
	if res.exit != 0 || env.Version != 1 || env.Action != "adapter.list" || !env.OK || env.Data == nil || env.Error != nil {
		t.Errorf("list envelope = %s", res.stdout)
	}

	// The flag works after the command words too.
	res = s.run("adapter", "list", "--json", "1")
	if env := parseEnvelope(t, res); env.Action != "adapter.list" || !env.OK {
		t.Errorf("--json after the command: %s", res.stdout)
	}

	// Control: a failure is an object with an error and no data.
	env, res = s.runJSON("adapter", "remove", "absent")
	if env.Version != 1 || env.Action != "adapter.remove" || env.OK || env.Data != nil || env.Error == nil {
		t.Errorf("error envelope = %s", res.stdout)
	}
	expectError(t, env, res, 2, "adapter_not_registered")
	if env.Error.NextAction == "" {
		t.Error("the error suggests no next action")
	}

	// Without --json, stdout isn't JSON.
	res = s.run("adapter", "list")
	if json.Valid([]byte(res.stdout)) {
		t.Errorf("plain output is JSON: %s", res.stdout)
	}
}

func TestUnsupportedJSONVersionIsRefusedBeforeAnythingHappens(t *testing.T) {
	t.Parallel()
	for _, version := range []string{"2", "0", "1.0", "latest", ""} {
		t.Run("version "+version, func(t *testing.T) {
			s := newSandbox(t)
			replay := s.newScriptedAdapter("replay", validDescribe)
			args := append([]string{"--json", version}, replay.registerArgs("replay")...)
			res := s.run(args...)
			env := parseEnvelope(t, res)
			expectError(t, env, res, 2, "json_version_unsupported")
			if n := replay.launches(); n != 0 {
				t.Errorf("the adapter was launched %d times", n)
			}
			if _, err := os.Stat(s.env["EVALSPAN_HOME"]); !os.IsNotExist(err) {
				t.Errorf("EvalSpan's folder was created: %v", err)
			}

			// Control: version 1 registers the same adapter.
			args[1] = "1"
			if env := parseEnvelope(t, s.run(args...)); !env.OK {
				t.Fatalf("--json 1 failed: %+v", env.Error)
			}
			if replay.launches() != 1 {
				t.Errorf("describe ran %d times, want 1", replay.launches())
			}
		})
	}
}

func TestAnotherFlagCannotOverrideAnUnsupportedJSONVersion(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newScriptedAdapter("replay", validDescribe)
	for _, flags := range [][]string{
		{"--json=2", "--json", "1"},
		{"--json", "2", "--json=1"},
		{"--json=1", "--json", "2"},
	} {
		res := s.run(append(flags, replay.registerArgs("replay")...)...)
		expectError(t, parseEnvelope(t, res), res, 2, "json_version_unsupported")
	}
	if replay.launches() != 0 || len(s.list()) != 0 {
		t.Fatal("an unsupported version ran or registered the adapter")
	}
	s.register("replay", replay)
}

func TestEmptyJSONVersionIsRefused(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	res := s.run("--json=", "adapter", "list")
	expectError(t, parseEnvelope(t, res), res, 2, "json_version_unsupported")

	// Control: --json=1 is accepted.
	res = s.run("--json=1", "adapter", "list")
	if env := parseEnvelope(t, res); !env.OK || res.exit != 0 {
		t.Errorf("--json=1: exit %d %s", res.exit, res.stdout)
	}
}

func TestHelpWithJSONIsOneObject(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	res := s.run("--json", "1", "--help")
	env := parseEnvelope(t, res)
	var data struct {
		Usage string `json:"usage"`
	}
	decodeData(t, env, &data)
	if res.exit != 0 || env.Action != "help" || !strings.Contains(data.Usage, "adapter register") {
		t.Errorf("help as JSON: exit %d %s", res.exit, res.stdout)
	}

	// Control: without --json, help is plain text.
	res = s.run("--help")
	if json.Valid([]byte(res.stdout)) || !strings.Contains(res.stdout, "Usage:") {
		t.Errorf("plain help: %q", res.stdout)
	}
}

func TestInvalidRequestExits2(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newScriptedAdapter("replay", validDescribe)
	cases := []struct {
		name string
		args []string
		code string
	}{
		{"no command", nil, "missing_command"},
		{"unknown command", []string{"rehearse"}, "unknown_command"},
		{"unknown subcommand", []string{"adapter", "rename", "replay"}, "unknown_command"},
		{"unknown flag", []string{"adapter", "list", "--shade"}, "unknown_flag"},
		{"register no program", []string{"adapter", "register", "replay"}, "invalid_arguments"},
		{"remove no name", []string{"adapter", "remove"}, "invalid_arguments"},
		{"list with arguments", []string{"adapter", "list", "extra"}, "invalid_arguments"},
		// A name that can't be registered is refused before the program runs.
		{"invalid name", replay.registerArgs("Replay Adapter"), "invalid_adapter_name"},
	}
	for _, tc := range cases {
		env, res := s.runJSON(tc.args...)
		t.Run(tc.name, func(t *testing.T) { expectError(t, env, res, 2, tc.code) })
	}

	// Without a version, --json falls back to plain output that says why.
	res := s.run("adapter", "list", "--json")
	if res.exit != 2 || !strings.Contains(res.stderr, "--json needs a version") || res.stdout != "" {
		t.Errorf("missing --json value: exit %d, stdout %q, stderr %q", res.exit, res.stdout, res.stderr)
	}

	if n := replay.launches(); n != 0 {
		t.Errorf("an invalid request launched the adapter %d times", n)
	}

	// Control: the same adapter under a valid name is launched and registered.
	s.register("replay", replay)
	if replay.launches() != 1 {
		t.Errorf("a valid register launched the adapter %d times, want 1", replay.launches())
	}
}

func TestFailureOfEvalSpanItselfExits6(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newScriptedAdapter("replay", validDescribe)
	// EvalSpan's folder can't be created under a regular file.
	blocker := s.writeFile("blocker", "not a folder\n", 0o600)
	s.env["EVALSPAN_HOME"] = filepath.Join(blocker, "evalspan")

	args := replay.registerArgs("replay")
	env, res := s.runJSON(args...)
	expectError(t, env, res, 6, "home_unavailable")

	res = s.run(args...)
	if res.exit != 6 || !strings.HasPrefix(res.stderr, "evalspan: ") {
		t.Errorf("plain failure: exit %d, stderr %q", res.exit, res.stderr)
	}

	if n := replay.launches(); n != 0 {
		t.Errorf("the adapter was launched %d times although nothing could be saved", n)
	}

	// Control: with a usable folder, the same request succeeds and is saved.
	s.env["EVALSPAN_HOME"] = filepath.Join(s.dir, "usable")
	if env, res := s.runJSON(args...); res.exit != 0 || !env.OK {
		t.Errorf("exit %d: %s", res.exit, res.stdout)
	}
	if _, ok := s.list()["replay"]; !ok {
		t.Error("the registration wasn't saved")
	}
}
