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

	env, res := s.runJSON(append([]string{"adapter", "register", "replay"}, replay.command()...)...)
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
			args := append([]string{"--json", version, "adapter", "register", "replay"}, replay.command()...)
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
	cases := map[string][]string{
		"no command":           {},
		"unknown command":      {"rehearse"},
		"unknown subcommand":   {"adapter", "rename", "replay"},
		"unknown flag":         {"adapter", "list", "--shade"},
		"missing --json value": {"adapter", "list", "--json"},
		"register no program":  {"adapter", "register", "replay"},
		"remove no name":       {"adapter", "remove"},
		"invalid name":         {"adapter", "register", "Replay Adapter", replay.command()[0]},
		"list with arguments":  {"adapter", "list", "extra"},
	}
	for name, args := range cases {
		t.Run(name, func(t *testing.T) {
			res := s.run(args...)
			if res.exit != 2 {
				t.Errorf("exit = %d, want 2\nstderr: %s", res.exit, res.stderr)
			}
			if !strings.HasPrefix(res.stderr, "evalspan: ") && !strings.Contains(res.stderr, "Usage:") {
				t.Errorf("stderr explains nothing: %q", res.stderr)
			}
		})
	}
	if n := replay.launches(); n != 0 {
		t.Errorf("an invalid request launched the adapter %d times", n)
	}

	// Control: a valid request exits 0.
	if res := s.run("adapter", "list"); res.exit != 0 {
		t.Errorf("valid list exited %d: %s", res.exit, res.stderr)
	}
}

func TestFailureOfEvalSpanItselfExits6(t *testing.T) {
	t.Parallel()
	s := newSandbox(t)
	replay := s.newScriptedAdapter("replay", validDescribe)
	// EvalSpan's folder can't be created under a regular file.
	blocker := s.writeFile("blocker", "not a folder\n", 0o600)
	s.env["EVALSPAN_HOME"] = filepath.Join(blocker, "evalspan")

	args := append([]string{"adapter", "register", "replay"}, replay.command()...)
	env, res := s.runJSON(args...)
	expectError(t, env, res, 6, "home_unavailable")

	res = s.run(args...)
	if res.exit != 6 || !strings.HasPrefix(res.stderr, "evalspan: ") {
		t.Errorf("plain failure: exit %d, stderr %q", res.exit, res.stderr)
	}

	// Control: with a usable folder, the same request succeeds.
	s.env["EVALSPAN_HOME"] = filepath.Join(s.dir, "usable")
	if env, res := s.runJSON(args...); res.exit != 0 || !env.OK {
		t.Errorf("exit %d: %s", res.exit, res.stdout)
	}
}
