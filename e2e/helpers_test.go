package e2e

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// sandbox is a maintainer's machine in miniature: a home folder, an
// EvalSpan folder and an environment built from scratch, so nothing from the
// machine running the tests, such as CLAUDECODE, reaches the command.
type sandbox struct {
	t   *testing.T
	dir string
	env map[string]string
}

func newSandbox(t *testing.T) *sandbox {
	t.Helper()
	dir := t.TempDir()
	// Resolve links such as /var -> /private/var, so paths compare exactly.
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	s := &sandbox{t: t, dir: dir, env: map[string]string{
		"PATH": "/usr/bin:/bin",
		"LANG": "C",
		"HOME": filepath.Join(dir, "home"),
	}}
	s.env["EVALSPAN_HOME"] = filepath.Join(dir, "evalspan-home")
	if err := os.MkdirAll(s.env["HOME"], 0o700); err != nil {
		t.Fatal(err)
	}
	return s
}

func (s *sandbox) environ() []string {
	var env []string
	for k, v := range s.env {
		env = append(env, k+"="+v)
	}
	return env
}

// commandOutput is what a maintainer sees after one command.
type commandOutput struct {
	stdout string
	stderr string
	exit   int
}

// run runs evalspan with args, without a terminal.
func (s *sandbox) run(args ...string) commandOutput {
	s.t.Helper()
	return s.runProgram(evalspanBin, args...)
}

func (s *sandbox) runProgram(program string, args ...string) commandOutput {
	s.t.Helper()
	cmd := exec.Command(program, args...)
	cmd.Env = s.environ()
	cmd.Dir = s.dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	exit := 0
	if err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			s.t.Fatalf("start %s: %v", program, err)
		}
		exit = exitErr.ExitCode()
	}
	return commandOutput{stdout: stdout.String(), stderr: stderr.String(), exit: exit}
}

// envelope is the versioned JSON object that `--json 1` writes to stdout.
type envelope struct {
	Version int             `json:"version"`
	Action  string          `json:"action"`
	OK      bool            `json:"ok"`
	Data    json.RawMessage `json:"data"`
	Error   *struct {
		Code       string          `json:"code"`
		Message    string          `json:"message"`
		Details    json.RawMessage `json:"details"`
		NextAction string          `json:"nextAction"`
	} `json:"error"`
	Warnings json.RawMessage `json:"warnings"`
	Page     json.RawMessage `json:"page"`
}

// runJSON runs evalspan with `--json 1` and parses stdout, which must hold
// exactly one JSON object with no unknown fields.
func (s *sandbox) runJSON(args ...string) (envelope, commandOutput) {
	s.t.Helper()
	res := s.run(append([]string{"--json", "1"}, args...)...)
	return parseEnvelope(s.t, res), res
}

func parseEnvelope(t *testing.T, res commandOutput) envelope {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(res.stdout))
	dec.DisallowUnknownFields()
	var env envelope
	if err := dec.Decode(&env); err != nil {
		t.Fatalf("stdout isn't one JSON envelope: %v\nstdout: %q\nstderr: %q", err, res.stdout, res.stderr)
	}
	if _, err := dec.Token(); err != io.EOF {
		t.Fatalf("stdout holds more than one JSON value: %q", res.stdout)
	}
	return env
}

// decodeData decodes an envelope's data into v.
func decodeData(t *testing.T, env envelope, v any) {
	t.Helper()
	if !env.OK {
		t.Fatalf("expected ok, got error %+v", env.Error)
	}
	if err := json.Unmarshal(env.Data, v); err != nil {
		t.Fatalf("decode data: %v\n%s", err, env.Data)
	}
}

// expectError checks that a command failed with an exit code and error code.
func expectError(t *testing.T, env envelope, res commandOutput, exit int, code string) {
	t.Helper()
	if res.exit != exit {
		t.Errorf("exit = %d, want %d\nstdout: %s\nstderr: %s", res.exit, exit, res.stdout, res.stderr)
	}
	if env.OK || env.Error == nil {
		t.Fatalf("expected an error envelope, got %s", res.stdout)
	}
	if env.Error.Code != code {
		t.Errorf("error code = %q, want %q (message %q)", env.Error.Code, code, env.Error.Message)
	}
	if strings.TrimSpace(env.Error.Message) == "" {
		t.Errorf("error %q has no message", code)
	}
}

// writeFile writes content to a path inside the sandbox and returns the path.
func (s *sandbox) writeFile(rel, content string, mode os.FileMode) string {
	s.t.Helper()
	p := filepath.Join(s.dir, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		s.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), mode); err != nil {
		s.t.Fatal(err)
	}
	return p
}

// scriptedAdapter is one registration of the scripted adapter, with its own
// describe fixture and a launch log so a test can see how often it started.
type scriptedAdapter struct {
	s       *sandbox
	fixture string
	log     string
}

// newScriptedAdapter writes a fixture whose describe output is the given JSON.
func (s *sandbox) newScriptedAdapter(name, describe string) *scriptedAdapter {
	s.t.Helper()
	a := &scriptedAdapter{
		s:       s,
		fixture: filepath.Join(s.dir, "adapters", name, "fixture.json"),
		log:     filepath.Join(s.dir, "adapters", name, "launches.log"),
	}
	a.setDescribe(describe)
	return a
}

func (a *scriptedAdapter) setDescribe(describe string) {
	a.s.t.Helper()
	rel, err := filepath.Rel(a.s.dir, a.fixture)
	if err != nil {
		a.s.t.Fatal(err)
	}
	a.s.writeFile(rel, `{"describe": `+describe+`}`, 0o600)
}

// command is the program and arguments to register.
func (a *scriptedAdapter) command() []string {
	return []string{scriptedAdapterBin, "--fixture", a.fixture, "--log", a.log}
}

// registerArgs are the arguments that register the adapter under name.
func (a *scriptedAdapter) registerArgs(name string) []string {
	return append([]string{"adapter", "register", name}, a.command()...)
}

// launches is how many times the adapter has been started.
func (a *scriptedAdapter) launches() int {
	a.s.t.Helper()
	data, err := os.ReadFile(a.log)
	if errors.Is(err, os.ErrNotExist) {
		return 0
	}
	if err != nil {
		a.s.t.Fatal(err)
	}
	return strings.Count(string(data), "\n")
}

// register registers the adapter under name and expects success.
func (s *sandbox) register(name string, a *scriptedAdapter) {
	s.t.Helper()
	args := a.registerArgs(name)
	env, res := s.runJSON(args...)
	if res.exit != 0 || !env.OK {
		s.t.Fatalf("register %s: exit %d\nstdout: %s\nstderr: %s", name, res.exit, res.stdout, res.stderr)
	}
}

// listed is one adapter as `adapter list --json 1` shows it.
type listed struct {
	Name     string          `json:"name"`
	Program  string          `json:"program"`
	Args     []string        `json:"args"`
	Describe json.RawMessage `json:"describe"`
	Error    *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// list returns the registered adapters by name.
func (s *sandbox) list() map[string]listed {
	s.t.Helper()
	env, res := s.runJSON("adapter", "list")
	if res.exit != 0 {
		s.t.Fatalf("list: exit %d\nstdout: %s\nstderr: %s", res.exit, res.stdout, res.stderr)
	}
	return listedByName(s.t, env)
}

func listedByName(t *testing.T, env envelope) map[string]listed {
	t.Helper()
	var data struct {
		Adapters []listed `json:"adapters"`
	}
	decodeData(t, env, &data)
	out := map[string]listed{}
	for _, a := range data.Adapters {
		out[a.Name] = a
	}
	return out
}

// validDescribe is an invented adapter's describe output.
const validDescribe = `{
  "adapter": {"name": "scripted", "version": "0.3.1"},
  "harness": {"name": "Replay Harness", "version": "7.2.0"},
  "contractVersions": [1],
  "capabilities": ["answer", "requests", "results"],
  "settings": [{"name": "effort", "values": ["low", "high"]}],
  "shortModelNames": ["swift", "steady"]
}`
