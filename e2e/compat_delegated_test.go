package e2e

import (
	"path/filepath"
	"testing"
)

func TestClaudeCheckRequiresExposedDelegatedRequest(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, parent, want string }{
		{"exposed", `"toolu_tool-agent-allowed"`, "passed"},
		{"hidden", `hidden`, "failed"},
		{"caller", `null`, "failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := newSandbox(t)
			s.env["TMPDIR"] = neutralTemp(t)
			s.env["PATH"] = filepath.Join(s.dir, "bin") + ":/usr/bin:/bin"
			s.writeFile("bin/claude", `#!/bin/sh
set -eu
case "$1" in
 --version) echo '2.1.351 (Claude Code)'; exit 0;;
 auth) echo '{"loggedIn":true,"authMethod":"claude.ai","subscriptionType":"pro","apiProvider":"firstParty"}'; exit 0;;
esac
prompt=$(cat)
[ "$prompt" = 'Make one allowed Agent request.' ] || exit 1
case "$HTTPS_PROXY" in http://127.0.0.1:*) ;; *) exit 2;; esac
post() { curl --noproxy '' --fail -sS --cacert "$SSL_CERT_FILE" -x "$HTTPS_PROXY" -X POST https://api.anthropic.com/v1/messages -H 'Content-Type: application/json' -H 'Authorization: Bearer sk-ant-oat01-fake-access-1' -d "$1"; }
a=$(post '{"model":"claude-veloria-1","stream":false,"messages":[{"role":"user","content":"start"}],"tools":[{"name":"Agent"}]}')
echo "$a" | grep -q 'toolu_tool-agent-allowed' || exit 2
b=$(post '{"model":"claude-veloria-1","stream":false,"messages":[{"role":"user","content":"Read delegated-probe-7391.txt."}],"tools":[{"name":"Read"}]}')
echo "$b" | grep -q 'toolu_delegated_probe' || exit 3
echo '{"type":"system","subtype":"init","tools":[],"skills":[],"permissionMode":"dontAsk","invokedSkills":[]}'
echo '{"type":"assistant","parent_tool_use_id":null,"message":{"id":"m1","model":"claude-veloria-1","content":[{"type":"tool_use","id":"toolu_tool-agent-allowed","name":"Agent","input":{"description":"check","subagent_type":"verifier","prompt":"Read delegated-probe-7391.txt."}}]}}'
if [ '`+tc.parent+`' != hidden ]; then
 echo '{"type":"assistant","parent_tool_use_id":`+tc.parent+`,"message":{"id":"m2","model":"claude-veloria-1","content":[{"type":"tool_use","id":"toolu_delegated_probe","name":"Read","input":{"file_path":"delegated-probe-7391.txt"}}]}}'
 echo '{"type":"user","parent_tool_use_id":`+tc.parent+`,"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_delegated_probe","content":"a ok"}]}}'
fi
echo '{"type":"user","parent_tool_use_id":null,"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_tool-agent-allowed","content":"done"}]}}'
echo '{"type":"result","is_error":false,"result":"done","terminal_reason":"completed","usage":{"input_tokens":5,"output_tokens":3},"total_cost_usd":0.01}'
`, 0o700)
			env, res := s.runJSON("adapter", "check", "claude-code")
			if !env.OK || res.exit != 1 {
				t.Fatalf("exit %d: %s %s", res.exit, res.stdout, res.stderr)
			}
			var report checkReport
			decodeData(t, env, &report)
			status, reason, _ := report.scenario(t, "tool-agent-allowed")
			if status != tc.want {
				t.Fatalf("got %s (%s), want %s", status, reason, tc.want)
			}
		})
	}
}
