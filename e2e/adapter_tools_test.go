package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestAdapterExecRejectsToolSelection(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ adapter, binary, model, version, output string }{
		{"claude-code", "claude", "claude-veloria-1", "2.1.352 (Claude Code)", `{"type":"result","is_error":false,"result":"ok","terminal_reason":"completed","usage":{"input_tokens":1,"output_tokens":1},"total_cost_usd":0}`},
		{"pi", "pi", "openai/gpt-5.4", "1.10.0", `{"type":"agent_settled","aborted":false}`},
		{"codex-cli", "codex", "gpt-5.4", "codex-cli 0.177.4", `{"type":"turn.completed","usage":{"input_tokens":1,"output_tokens":1}}`},
	} {
		t.Run(tc.adapter, func(t *testing.T) {
			t.Parallel()
			s := newSandbox(t)
			s.env["PATH"] = filepath.Join(s.dir, "bin") + ":/usr/bin:/bin"
			s.env["TMPDIR"] = neutralTemp(t)
			marker := filepath.Join(s.dir, "launched")
			runMarker := filepath.Join(s.dir, "run-launched")
			s.writeFile("bin/"+tc.binary, "#!/bin/sh\necho launched >> '"+marker+"'\nif [ \"$1\" = --version ]; then echo '"+tc.version+"'; exit 0; fi\necho launched >> '"+runMarker+"'\ncat >/dev/null\necho '"+tc.output+"'\n", 0o700)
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
			for _, selection := range [][]string{{"Read"}, {"unknown-tool"}, {"Read", "unknown-tool"}} {
				req["tools"] = selection
				rejected := run()
				if rejected.exit != 2 || rejected.stdout != "" || rejected.stderr == "" {
					t.Fatalf("selection %v: exit=%d stdout=%q stderr=%q", selection, rejected.exit, rejected.stdout, rejected.stderr)
				}
				if _, err := os.Stat(marker); !os.IsNotExist(err) {
					t.Fatalf("rejected request launched harness or marker check failed: %v", err)
				}
			}
			req["tools"] = []string{}
			control := run()
			if control.exit != 0 {
				t.Fatalf("empty-list control: exit=%d stdout=%q stderr=%q", control.exit, control.stdout, control.stderr)
			}
			if _, err := os.Stat(runMarker); err != nil {
				t.Fatalf("empty-list control did not launch: %v; exit=%d stderr=%q", err, control.exit, control.stderr)
			}
		})
	}
}
