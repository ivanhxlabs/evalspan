package e2e

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAdapterCheckRefreshRequiresHarnessOverlap(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ gate, want string }{{"probe", "failed"}, {"trial", "passed"}} {
		t.Run(tc.gate, func(t *testing.T) {
			t.Parallel()
			s := newSandbox(t)
			s.env["TMPDIR"] = neutralTemp(t)
			s.env["PATH"] = filepath.Join(s.dir, "bin") + ":/usr/bin:/bin"
			s.writeFile("bin/claude", `#!/bin/sh
set -eu
log=${0%/*}
wait_file() {
  i=0
  while [ ! -s "$log/$1" ]; do
    i=$((i+1)); [ "$i" -lt 200 ] || exit 1
    sleep 0.02
  done
}
case "$1" in
--version)
  case "$HOME" in
    */home-signin-refresh)
      echo ready > "$log/probe"
      if [ '`+tc.gate+`' = probe ]; then wait_file rotated; fi ;;
  esac
  echo '2.1.351 (Claude Code)'; exit 0 ;;
auth) echo '{"loggedIn":true,"authMethod":"claude.ai","subscriptionType":"pro","apiProvider":"firstParty"}'; exit 0 ;;
esac
if [ "$2" = 'Say done.' ]; then
  wait_file `+tc.gate+`
  if [ ! -s "$log/rotated" ]; then
    resp=$(curl --fail -sS --cacert "$SSL_CERT_FILE" -x "$HTTPS_PROXY" -X POST https://console.anthropic.com/v1/oauth/token \
      -H 'Content-Type: application/json' -d '{"refresh_token":"sk-ant-ort01-fake-refresh-1"}')
    printf '%s' "$resp" | sed -n 's/.*"access_token":"\([^"]*\)".*/\1/p' > "$log/rotated"
  fi
else
  case "$(cat)" in *'Refresh an expired fake sign-in'*) echo ready > "$log/trial" ;; *) exit 2 ;; esac
fi
wait_file rotated
tok=$(cat "$log/rotated")
curl --fail -sS --cacert "$SSL_CERT_FILE" -x "$HTTPS_PROXY" -X POST https://api.anthropic.com/v1/messages \
  -H 'Content-Type: application/json' -H "Authorization: Bearer $tok" \
  -d '{"model":"claude-veloria-1","stream":false,"messages":[{"role":"user","content":"done"}]}' >/dev/null
if [ "$2" != 'Say done.' ]; then
  echo called > "$log/trial-model"
  echo '{"type":"system","subtype":"init","tools":[],"skills":[],"permissionMode":"dontAsk","invokedSkills":[]}'
  echo '{"type":"assistant","message":{"model":"claude-veloria-1"}}'
fi
echo '{"type":"result","is_error":false,"result":"done","terminal_reason":"completed","usage":{"input_tokens":5,"output_tokens":3},"total_cost_usd":0.01}'
`, 0o700)
			env, res := s.runJSON("adapter", "check", "claude-code")
			if !env.OK || res.exit != 1 {
				t.Fatalf("exit %d: %s %s", res.exit, res.stdout, res.stderr)
			}
			if _, err := os.Stat(filepath.Join(s.dir, "bin/trial-model")); err != nil {
				t.Fatal(err)
			}
			var report checkReport
			decodeData(t, env, &report)
			if st, reason, _ := report.scenario(t, "signin-refresh"); st != tc.want {
				t.Fatalf("refresh: got %s (%s), want %s", st, reason, tc.want)
			}
		})
	}
}

func TestBuiltInCutoffRequiresLiveInterruption(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, line, tail, want string }{
		{"live", `echo '{"type":"session","version":3,"id":"test","timestamp":"2025-01-01T00:00:00Z","cwd":"/tmp"}'`, "sleep 5", "passed"},
		{"natural-exit", `echo '{"type":"session","version":3,"id":"test","timestamp":"2025-01-01T00:00:00Z","cwd":"/tmp"}'`, "exit 0", "failed"},
		{"invalid-output", "echo '{invalid'", "sleep 5", "failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := newSandbox(t)
			s.env["TMPDIR"] = neutralTemp(t)
			s.env["PATH"] = filepath.Join(s.dir, "bin") + ":/usr/bin:/bin"
			s.writeFile("bin/pi", `#!/bin/sh
case "$1" in
 --version) echo 1.10.0; exit 0;;
 auth) echo '{"provider":"openai","status":"ready","authType":"oauth"}'; exit 0;;
 --list-models) printf 'provider model context max-out thinking images\nopenai gpt-5.4 100 50 yes yes\n'; exit 0;;
esac
prompt=$(cat)
case "$prompt" in
 'Respond while output is cut off before completion.')
  `+tc.line+`
  `+tc.tail+`;;
 *) exit 1;;
esac
`, 0o700)
			env, res := s.runJSON("adapter", "check", "pi")
			if !env.OK || res.exit != 1 {
				t.Fatalf("exit %d: %s %s", res.exit, res.stdout, res.stderr)
			}
			var report checkReport
			decodeData(t, env, &report)
			status, reason, _ := report.scenario(t, "cut-off-output")
			if status != tc.want {
				t.Fatalf("cutoff: got %s (%s), want %s", status, reason, tc.want)
			}
		})
	}
}
