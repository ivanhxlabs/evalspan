#!/usr/bin/env bash
# Drive the real evalspan executable in a disposable sandbox and keep the
# evidence. See ../SKILL.md for the workflow.
#
#   verify.sh launch                       build binaries, create a run, print RUN=<dir>
#   verify.sh doctor  RUN                  is this run worth driving?
#   verify.sh run     RUN LABEL [--] ARG.. run evalspan ARG.. and record evidence
#   verify.sh exec    RUN LABEL [--] CMD.. run any program in the sandbox env, recorded
#   verify.sh answer  RUN LABEL TEXT [--] ARG..
#                                          run evalspan ARG.. with a terminal as stdin and
#                                          controlling terminal, type TEXT into it, recorded
#   verify.sh claude  RUN [FAKE-MODEL ARG..]
#                                          sign the sandbox in to the installed Claude Code
#                                          with a fake token and start the fake model service
#   verify.sh cleanup RUN                  remove the sandbox and binaries, keep evidence
set -euo pipefail

REPO=$(cd "$(dirname "$0")/../../../.." && pwd -P)
ROOT=${EVALSPAN_VERIFY_ROOT:-/tmp/evalspan-verify}

die() { echo "verify: $*" >&2; exit 1; }

gocmd() {
  if go version >/dev/null 2>&1; then
    go "$@"
  else
    local v
    v=$(awk '$1 == "go" { print $2; exit }' "$REPO/go.mod")
    command -v mise >/dev/null || die "no working go and no mise; install Go $v"
    mise exec "go@$v" -- go "$@"
  fi
}

hash12() {
  if command -v sha256sum >/dev/null; then sha256sum; else shasum -a 256; fi | cut -c1-12
}

source_rev() {
  # HEAD plus a hash of uncommitted changes to Go sources, so a doctor can
  # tell whether the binaries still match the checkout.
  local head dirty
  head=$(git -C "$REPO" rev-parse HEAD)
  dirty=$( { git -C "$REPO" diff HEAD -- '*.go' go.mod go.sum; git -C "$REPO" ls-files --others --exclude-standard -- '*.go' | while read -r f; do echo "$f"; cat "$REPO/$f"; done; } | hash12)
  echo "$head+$dirty"
}

need_run() {
  [ -n "${1:-}" ] || die "missing RUN directory (printed by launch)"
  local run
  run=$(cd "$1" 2>/dev/null && pwd -P) || die "run $1 doesn't exist"
  case "$run" in "$(cd "$ROOT" && pwd -P)"/*) ;; *) die "$run isn't under $ROOT; refusing to touch it";; esac
  [ -f "$run/run.env" ] || die "$run has no run.env; not a run made by launch"
  echo "$run"
}

sandbox_env() {
  local run=$1
  if [ -f "$run/claude.env" ]; then
    echo "PATH=$run/bin:$run/harness-bin:/usr/bin:/bin"
    cat "$run/claude.env"
  else
    echo "PATH=$run/bin:/usr/bin:/bin"
  fi
  echo "LANG=C"
  echo "HOME=$run/sandbox/home"
  echo "EVALSPAN_HOME=$run/sandbox/evalspan-home"
  [ -f "$run/claude.env" ] || echo "TMPDIR=$run/sandbox/tmp"
}

# in_sandbox RUN PROGRAM ARG..: run with only the sandbox environment.
in_sandbox() {
  local run=$1 vars=() line
  shift
  while IFS= read -r line; do vars+=("$line"); done < <(sandbox_env "$run")
  env -i "${vars[@]}" "$@"
}

cmd_launch() {
  mkdir -p "$ROOT"
  local id run
  id=$(date +%Y%m%d-%H%M%S)-$$
  run="$(cd "$ROOT" && pwd -P)/$id"
  mkdir -p "$run"/{bin,fixtures,evidence,sandbox/home,sandbox/tmp,sandbox/work}
  chmod 700 "$run/sandbox/home"
  echo "verify: building into $run/bin" >&2
  if ! (cd "$REPO" && CGO_ENABLED=0 gocmd build -trimpath -o "$run/bin/" ./cmd/...); then
    # No run.env yet, so cleanup would refuse this run; remove it here.
    rm -rf "${run:?}"
    die "build failed; removed $run"
  fi
  cat >"$run/fixtures/replay.json" <<'JSON'
{"describe": {
  "adapter": {"name": "scripted", "version": "0.3.1"},
  "harness": {"name": "Replay Harness", "version": "7.2.0"},
  "contractVersions": [1],
  "capabilities": ["answer", "requests", "results"],
  "settings": [{"name": "effort", "values": ["low", "high"]}],
  "shortModelNames": ["swift", "steady"]
}}
JSON
  # A replay that answers the invented geo case, plus that case and a plan.
  cat >"$run/fixtures/answer.json" <<'JSON'
{"describe": {
  "adapter": {"name": "scripted", "version": "0.3.1"},
  "harness": {"name": "Replay Harness", "version": "7.2.0"},
  "contractVersions": [1],
  "capabilities": ["answer"],
  "settings": [],
  "shortModelNames": ["swift"]
},
"run": {"harnessOutput": "raw harness output\n", "exit": 0, "events": [
  {"type":"start","contract":1,"adapter":{"name":"scripted","version":"0.3.1"},"harness":{"name":"Replay Harness","version":"7.2.0"}},
  {"type":"settings","model":"replay-model-1","effort":"low","tools":[],"skills":[],"permissionMode":"default","invokedSkills":[]},
  {"type":"message","agent":"caller","text":"The capital of Veloria is Port Amsel.","final":true},
  {"type":"usage","inputTokens":12,"outputTokens":7,"cost":0,"estimated":false},
  {"type":"end","status":"completed","reason":"finished","captured":true,"blindSpots":[]}
]}}
JSON
  mkdir -p "$run/sandbox/work/evals"
  cat >"$run/sandbox/work/evals/geo.json" <<'JSON'
{"version": 1, "evals": [{"id": 7, "name": "names the capital",
  "prompt": "What is the capital of the invented country Veloria?",
  "checks": [{"name": "names-capital", "type": "regex", "pattern": "Port Amsel"}]}]}
JSON
  cat >"$run/sandbox/work/plan.json" <<'JSON'
{"version": 1,
 "suites": {"geo": {"format": "evalspan", "file": "evals/geo.json"}},
 "targets": {"main": {"adapter": "replay", "model": "replay-model-1"}}}
JSON
  {
    echo "REPO=$REPO"
    echo "SOURCE_REV=$(source_rev)"
    echo "BUILT_AT=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
  } >"$run/run.env"
  echo "verify: ready" >&2
  echo "RUN=$run"
}

cmd_doctor() {
  local run fail=0 want got
  run=$(need_run "${1:-}")
  # shellcheck disable=SC2016 # check evals its second argument
  check() { if eval "$2"; then echo "ok   $1"; else echo "FAIL $1"; fail=1; fi; }
  if [ ! -d "$run/sandbox" ] || [ ! -d "$run/bin" ]; then
    echo "FAIL run was cleaned up; evidence only at $run/evidence. Run launch for a new run."
    return 1
  fi
  check "evalspan binary is executable" '[ -x "$run/bin/evalspan" ]'
  check "scripted-adapter binary is executable" '[ -x "$run/bin/scripted-adapter" ]'
  check "fake-model binary is executable" '[ -x "$run/bin/fake-model" ]'
  if [ -f "$run/claude.env" ]; then
    check "fake model service is running" '[ -f "$run/fake-model/pid" ] && kill -0 "$(cat "$run/fake-model/pid")" 2>/dev/null'
    check "claude spy is on the sandbox PATH" '[ -x "$run/harness-bin/claude" ]'
  fi
  want=$(source_rev); got=$(sed -n 's/^SOURCE_REV=//p' "$run/run.env")
  check "binaries match the checkout ($got)" '[ "$want" = "$got" ]'
  [ "$want" = "$got" ] || echo "     checkout is now $want; run launch again"
  check "sandbox isn't inside a Git repository" '[ -d "$run/sandbox/work" ] && ! git -C "$run/sandbox/work" rev-parse --git-dir >/dev/null 2>&1'
  check "EVALSPAN_HOME is the sandbox's, never ~/.evalspan" '[ "$(sandbox_env "$run" | sed -n "s/^EVALSPAN_HOME=//p")" = "$run/sandbox/evalspan-home" ]'
  check "evalspan --json 1 --help answers ok" \
    '(cd "$run/sandbox/work" && in_sandbox "$run" "$run/bin/evalspan" --json 1 --help) | grep -q "\"ok\":true"'
  check "scripted-adapter replays the fixture" \
    '"$run/bin/scripted-adapter" --fixture "$run/fixtures/replay.json" describe | grep -q "Replay Harness"'
  echo "registrations: $( [ -f "$run/sandbox/evalspan-home/adapters.json" ] && echo present || echo none)"
  echo "evidence: $run/evidence ($(find "$run/evidence" -mindepth 1 -maxdepth 1 -type d | wc -l | tr -d ' ') steps)"
  return $fail
}

# record RUN LABEL PROGRAM ARG..: run in the sandbox env from sandbox/work and
# write cmd, stdout, stderr, exit and the registry afterwards to evidence.
# With ANSWER set, stdin is a new terminal that receives ANSWER, and what the
# command showed on it is saved as `terminal`; stdout and stderr stay files.
record() {
  local run=$1 label=$2; shift 2
  [ "${1:-}" = "--" ] && shift
  [ $# -gt 0 ] || die "nothing to run"
  [ -d "$run/sandbox" ] && [ -d "$run/bin" ] || die "$run was cleaned up; run launch for a new run"
  local n dir code
  n=$(find "$run/evidence" -mindepth 1 -maxdepth 1 -type d | wc -l | tr -d ' ')
  dir=$(printf '%s/evidence/%02d-%s' "$run" "$((n + 1))" "$label")
  mkdir -p "$dir"
  printf '%q ' "$@" >"$dir/cmd.txt"; echo >>"$dir/cmd.txt"
  set +e
  if [ -n "${ANSWER+x}" ]; then
    printf '%q\n' "$ANSWER" >"$dir/answer.txt"
    local extra=()
    # shellcheck disable=SC2206 # NAME=value words, split on purpose
    [ -n "${ANSWER_ENV:-}" ] && extra=($ANSWER_ENV) && printf 'env: %s\n' "$ANSWER_ENV" >>"$dir/answer.txt"
    (cd "$run/sandbox/work" && in_sandbox "$run" /usr/bin/env ${extra[@]+"${extra[@]}"} /usr/bin/python3 -I -c "$PTY_HELPER" "$ANSWER" "$dir/terminal" "$@") >"$dir/stdout" 2>"$dir/stderr" </dev/null
  else
    (cd "$run/sandbox/work" && in_sandbox "$run" "$@") >"$dir/stdout" 2>"$dir/stderr" </dev/null
  fi
  code=$?
  set -e
  echo "$code" >"$dir/exit"
  if [ -f "$run/sandbox/evalspan-home/adapters.json" ]; then
    cp "$run/sandbox/evalspan-home/adapters.json" "$dir/adapters.json.after"
    ls -la "$run/sandbox/evalspan-home" >"$dir/evalspan-home.ls"
  else
    echo "(no adapters.json)" >"$dir/adapters.json.after"
  fi
  echo "== $dir (exit $code)"
  echo "-- stdout"; cat "$dir/stdout"
  echo "-- stderr"; cat "$dir/stderr"
  if [ -n "${ANSWER+x}" ] && [ ! -f "$dir/terminal" ]; then die "PTY helper failed; see $dir/stderr"; fi
  if [ -f "$dir/terminal" ]; then echo "-- terminal"; cat "$dir/terminal"; fi
  return 0
}

# PTY_HELPER ANSWER TERMINAL_LOG PROGRAM ARG..: start PROGRAM in a new session
# whose controlling terminal is a fresh pseudo-terminal on its stdin, type
# ANSWER, save everything shown on the terminal and exit with its status.
# stdout and stderr are inherited, so they stay separate from the terminal.
# shellcheck disable=SC2016
PTY_HELPER='
import errno, os, sys, pty, fcntl, termios, subprocess, select, time
answer, log, argv = sys.argv[1], sys.argv[2], sys.argv[3:]
master, slave = pty.openpty()
def own_terminal():
    os.setsid()
    fcntl.ioctl(0, termios.TIOCSCTTY, 0)
child = subprocess.Popen(argv, stdin=slave, preexec_fn=own_terminal, close_fds=True)
try:
    os.close(slave)
    os.write(master, answer.encode())
    shown = bytearray()
    deadline = time.monotonic() + 120
    while time.monotonic() < deadline:
        ready, _, _ = select.select([master], [], [], 0.2)
        if ready:
            try:
                chunk = os.read(master, 65536)
            except OSError as err:
                # Linux reports EIO when the last slave descriptor closes.
                if err.errno != errno.EIO:
                    raise OSError(err.errno, "reading the verification terminal") from err
                break
            if not chunk:
                break
            shown.extend(chunk)
        elif child.poll() is not None:
            break
    code = child.wait(timeout=max(0, deadline - time.monotonic()))
finally:
    if child.poll() is None:
        child.kill()
    child.wait()
    os.close(master)
with open(log, "wb") as terminal:
    terminal.write(shown.replace(b"\r\n", b"\n"))
sys.exit(code if code >= 0 else 128 - code)
'

cmd_answer() {
  local run label text
  run=$(need_run "${1:-}"); label=${2:?missing LABEL}; text=${3?missing TEXT}; shift 3
  [ "${1:-}" = "--" ] && shift
  ANSWER=$text record "$run" "$label" "$run/bin/evalspan" "$@"
}

cmd_run() {
  local run label
  run=$(need_run "${1:-}"); label=${2:?missing LABEL}; shift 2
  [ "${1:-}" = "--" ] && shift
  record "$run" "$label" "$run/bin/evalspan" "$@"
}

cmd_exec() {
  local run label
  run=$(need_run "${1:-}"); label=${2:?missing LABEL}; shift 2
  record "$run" "$label" "$@"
}

# cmd_claude RUN [FAKE-MODEL ARG..]: start the fake model service with the
# given arguments (--reply TEXT, --reply-model MODEL, --refresh-delay 2s),
# store a fake sign-in for it in the sandbox home (a throwaway keychain on
# macOS, Claude Code's file elsewhere; EXPIRED=1 makes the token expired),
# and put the installed claude behind a spy on the sandbox PATH. The spy
# appends each launch's arguments, working folder, sign-in links and
# environment to $RUN/evidence/claude-spy.log. Run it again to restart the
# service with other arguments; the sign-in is replaced each time.
cmd_claude() {
  local run real home cred expires
  run=$(need_run "${1:-}"); shift
  [ -d "$run/sandbox" ] || die "$run was cleaned up; run launch for a new run"
  real=${CLAUDE_BIN:-$(command -v claude || true)}
  [ -n "$real" ] || die "claude isn't on PATH; install Claude Code or set CLAUDE_BIN"
  real=$(cd "$(dirname "$real")" && pwd -P)/$(basename "$real")
  while [ -L "$real" ]; do
    local target; target=$(readlink "$real")
    case "$target" in /*) real=$target ;; *) real=$(dirname "$real")/$target ;; esac
  done
  stop_fake_model "$run"
  mkdir -p "$run/harness-bin" "$run/fake-model"
  rm -f "$run/fake-model/ready"
  "$run/bin/fake-model" --ca "$run/fake-model/ca.pem" --log "$run/evidence/fake-model.log" --ready "$run/fake-model/ready" "$@" \
    >/dev/null 2>"$run/fake-model/stderr" </dev/null &
  echo $! >"$run/fake-model/pid"
  for _ in $(seq 50); do [ -s "$run/fake-model/ready" ] && break; sleep 0.1; done
  [ -s "$run/fake-model/ready" ] || die "the fake model service didn't start; see $run/fake-model/stderr"
  local proxy access refresh
  proxy=$(sed -n 's/.*"proxy":"\([^"]*\)".*/\1/p' "$run/fake-model/ready")
  access=$(sed -n 's/.*"accessToken":"\([^"]*\)".*/\1/p' "$run/fake-model/ready")
  refresh=$(sed -n 's/.*"refreshToken":"\([^"]*\)".*/\1/p' "$run/fake-model/ready")
  local tmp
  tmp=$(mktemp -d /tmp/t.XXXXXX)
  echo "$tmp" >"$run/fake-model/tmpdir"
  printf 'USER=maintainer\nHTTPS_PROXY=%s\nNODE_EXTRA_CA_CERTS=%s\nTMPDIR=%s\n' "$proxy" "$run/fake-model/ca.pem" "$tmp" >"$run/claude.env"
  home=$run/sandbox/home
  expires=4102444800000; [ "${EXPIRED:-}" = 1 ] && expires=1000
  local subscription=',"subscriptionType":"pro"'
  if [ "${SUBSCRIPTION+set}" = set ]; then
    subscription=''
    [ -n "$SUBSCRIPTION" ] && subscription=',"subscriptionType":"'$SUBSCRIPTION'"'
  fi
  cred='{"claudeAiOauth":{"accessToken":"'$access'","refreshToken":"'$refresh'","expiresAt":'$expires',"scopes":["user:inference","user:profile"]'$subscription'}}'
  mkdir -p "$home/.claude"
  [ -f "$home/.claude.json" ] || echo '{"hasCompletedOnboarding": true}' >"$home/.claude.json"
  if [ "$(uname -s)" = Darwin ]; then
    local kc=$home/Library/Keychains/login.keychain-db
    mkdir -p "$home/Library/Keychains" "$home/Library/Preferences"
    if [ ! -f "$kc" ]; then
      env -i HOME="$home" PATH=/usr/bin:/bin security create-keychain -p fake "$kc"
      env -i HOME="$home" PATH=/usr/bin:/bin security set-keychain-settings "$kc"
    fi
    env -i HOME="$home" PATH=/usr/bin:/bin security delete-generic-password -a maintainer -s "Claude Code-credentials" "$kc" >/dev/null 2>&1 || true
    env -i HOME="$home" PATH=/usr/bin:/bin security add-generic-password -a maintainer -s "Claude Code-credentials" -w "$cred" -T /usr/bin/security "$kc"
  else
    printf '%s\n' "$cred" >"$home/.claude/.credentials.json"
    chmod 600 "$home/.claude/.credentials.json"
  fi
  cat >"$run/harness-bin/claude" <<SPY
#!/bin/sh
{
  echo "--- launch"
  echo "args: \$*"
  echo "cwd: \$(pwd -P)"
  for l in "\$HOME/.claude" "\$HOME/Library/Keychains"; do
    if [ -L "\$l" ]; then echo "link: \${l#\$HOME/} -> \$(readlink "\$l")"; fi
  done
  env | sort | sed 's/^/env: /'
} >> '$run/evidence/claude-spy.log'
exec '$real' "\$@"
SPY
  chmod 700 "$run/harness-bin/claude"
  echo "verify: Claude Code $("$real" --version) at $real, behind $run/harness-bin/claude"
  echo "verify: fake model service at $proxy, log $run/evidence/fake-model.log"
  echo "verify: sandbox home signed in with a fake token$( [ "${EXPIRED:-}" = 1 ] && echo ' that has expired')"
}

stop_fake_model() {
  local run=$1 pid
  if [ -f "$run/fake-model/tmpdir" ]; then
    case "$(cat "$run/fake-model/tmpdir")" in /tmp/t.*) rm -rf "$(cat "$run/fake-model/tmpdir")" ;; esac
    rm -f "$run/fake-model/tmpdir"
  fi
  [ -f "$run/fake-model/pid" ] || return 0
  pid=$(cat "$run/fake-model/pid")
  kill "$pid" 2>/dev/null || true
  rm -f "$run/fake-model/pid"
}

cmd_cleanup() {
  local run
  run=$(need_run "${1:-}")
  stop_fake_model "$run"
  # Only what launch created; evidence and fixtures stay.
  chmod -R u+rwx "$run/sandbox" 2>/dev/null || true
  rm -rf "${run:?}/sandbox" "${run:?}/bin" "${run:?}/harness-bin"
  echo "verify: removed $run/sandbox and $run/bin"
  echo "verify: evidence kept at $run/evidence"
}

case "${1:-}" in
  launch) shift; cmd_launch "$@" ;;
  doctor) shift; cmd_doctor "$@" ;;
  run) shift; cmd_run "$@" ;;
  exec) shift; cmd_exec "$@" ;;
  answer) shift; cmd_answer "$@" ;;
  claude) shift; cmd_claude "$@" ;;
  cleanup) shift; cmd_cleanup "$@" ;;
  *) sed -n '2,13p' "$0" >&2; exit 2 ;;
esac
