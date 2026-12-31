package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAdapterExecValidatesAndAppliesToolSelection(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ adapter, binary, model, version, output, wantArg string }{
		{"claude-code", "claude", "claude-veloria-1", "2.1.352 (Claude Code)", `{"type":"result","is_error":false,"result":"ok","terminal_reason":"completed","usage":{"input_tokens":1,"output_tokens":1},"total_cost_usd":0}`, "--tools Read"},
		{"pi", "pi", "openai/gpt-5.4", "1.10.0", `{"type":"agent_settled","aborted":false}`, "--tools read"},
		{"codex-cli", "codex", "gpt-5.4", "codex-cli 0.177.4", `{"type":"turn.completed","usage":{"input_tokens":1,"output_tokens":1}}`, `extends=":read-only"`},
	} {
		t.Run(tc.adapter, func(t *testing.T) {
			t.Parallel()
			s := newSandbox(t)
			s.env["PATH"] = filepath.Join(s.dir, "bin") + ":/usr/bin:/bin"
			s.env["TMPDIR"] = neutralTemp(t)
			argsLog := filepath.Join(s.dir, "args.log")
			s.writeFile("bin/"+tc.binary, "#!/bin/sh\nif [ \"$1\" = --version ]; then echo '"+tc.version+"'; exit 0; fi\nprintf '%s\\n' \"$*\" >> '"+argsLog+"'\ncat >/dev/null\necho '"+tc.output+"'\n", 0o700)
			work := filepath.Join(s.dir, "work")
			home := filepath.Join(s.dir, "trial-home")
			for _, d := range []string{work, home} {
				if err := os.MkdirAll(d, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			req := map[string]any{"contract": 1, "batch": "b", "case": "c:1", "trial": 1, "attempt": 1, "prompt": "hello", "model": tc.model, "tools": []string{"Read"}, "workspace": work, "home": home, "harnessOutput": filepath.Join(s.dir, "out")}
			run := func() commandOutput {
				b, err := json.Marshal(req)
				if err != nil {
					t.Fatal(err)
				}
				return s.runWithStdin(string(b), "adapter-exec", tc.adapter, "run")
			}

			for _, bad := range [][]string{{""}, {" "}, {"Read", ""}} {
				req["tools"] = bad
				rejected := run()
				if rejected.exit != 2 || rejected.stdout != "" || rejected.stderr == "" {
					t.Fatalf("bad tools %v: exit=%d stdout=%q stderr=%q", bad, rejected.exit, rejected.stdout, rejected.stderr)
				}
			}
			if _, err := os.Stat(argsLog); !os.IsNotExist(err) {
				t.Fatalf("rejected request launched harness")
			}

			req["tools"] = []string{"Read"}
			ok := run()
			if ok.exit != 0 {
				t.Fatalf("valid tool selection: exit=%d stdout=%q stderr=%q", ok.exit, ok.stdout, ok.stderr)
			}
			gotArgs := readTrimmed(t, argsLog)
			if !strings.Contains(gotArgs, tc.wantArg) {
				t.Errorf("%s args %q missing %q", tc.adapter, gotArgs, tc.wantArg)
			}
		})
	}
}
