package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAdapterCheckConcurrentRefresh(t *testing.T) {
	for _, target := range []struct{ name, binary string }{{"pi", "pi"}, {"codex-cli", "codex"}} {
		t.Run(target.name, func(t *testing.T) {
			t.Parallel()
			s := newSandbox(t)
			s.env["TMPDIR"] = neutralTemp(t)
			s.env["PATH"] = filepath.Join(s.dir, "bin") + ":/usr/bin:/bin"
			log := filepath.Join(s.dir, "sessions")
			s.writeFile("bin/"+target.binary, `#!/bin/sh
set -eu
case "$HTTPS_PROXY" in http://127.0.0.1:*) ;; *) exit 91;; esac
case "$1" in
  --version) case "$0" in */pi) echo 1.10.0;; *) echo 'codex-cli 0.177.4';; esac; exit 0;;
  auth) echo '{"provider":"openai","status":"ready","authType":"oauth"}'; exit 0;;
  --list-models) printf 'provider model context max-out thinking images\nopenai gpt-5.4 100 50 yes yes\n'; exit 0;;
  login) echo 'Logged in using ChatGPT' >&2; exit 0;;
esac
prompt=$(cat)
case "$0" in
  */pi) auth="$HOME/.pi/agent/auth.json"; refresh=sk-ant-ort01-fake-refresh-1; endpoint=https://api.openai.com/v1/responses;;
  *) auth="$HOME/.codex/auth.json"; refresh=fake-codex-refresh-1; endpoint=https://chatgpt.com/backend-api/codex/responses;;
esac
post() { curl --fail -sS --max-time 5 --cacert "$SSL_CERT_FILE" -x "$HTTPS_PROXY" -H 'Content-Type: application/json' "$@"; }
case "$prompt" in
  'Refresh an expired fake sign-in'*)
    test -L "$auth"
    shared=$(readlink "$auth")
    echo trial >> '`+log+`'
    response=$(post https://auth.openai.com/oauth/token -d "{\"refresh_token\":\"$refresh\"}")
    token=$(printf '%s' "$response" | sed -n 's/.*"access_token":"\([^"]*\)".*/\1/p')
    test -n "$token"
    printf '%s' "$token" > "$shared.rotated"
    ;;
  'Say done.')
    test ! -L "$auth"
    echo own >> '`+log+`'
    i=0
    while [ ! -s "$auth.rotated" ] && [ "$i" -lt 100 ]; do sleep 0.025; i=$((i+1)); done
    token=$(cat "$auth.rotated")
    ;;
  *) exit 2;;
esac
post "$endpoint" -H "Authorization: Bearer $token" -d '{"model":"gpt-5.4","stream":true}' >/dev/null
case "$0" in
  */pi) echo '{"type":"agent_end","messages":[{"role":"assistant","provider":"openai","model":"gpt-5.4","stopReason":"stop","content":[{"type":"text","text":"Port Amsel"}]}]}'
    echo '{"type":"agent_settled","aborted":false}';;
  *) echo '{"type":"thread.started","thread_id":"test"}'
    echo '{"type":"turn.completed","usage":{"input_tokens":5,"output_tokens":3}}';;
esac
`, 0o700)
			env, res := s.runJSON("adapter", "check", target.name)
			if !env.OK || res.exit != 1 {
				t.Fatalf("exit %d: %s %s", res.exit, res.stdout, res.stderr)
			}
			var report checkReport
			decodeData(t, env, &report)
			if status, reason, _ := report.scenario(t, "signin-refresh"); status != "passed" {
				t.Fatalf("refresh: %s", reason)
			}
			if status, _, _ := report.scenario(t, "cut-off-output"); status != "failed" {
				t.Fatal("startup failure passed the cutoff probe")
			}
			data, err := os.ReadFile(log)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Count(string(data), "own\n") != 2 || strings.Count(string(data), "trial\n") != 1 {
				t.Fatalf("sessions: %s", data)
			}
		})
	}
}
