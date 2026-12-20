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
#   verify.sh codex   RUN [FAKE-MODEL ARG..]
#                                          sign the sandbox in to the installed Codex CLI
#                                          with a fake token and start the fake model service
#   verify.sh cleanup RUN                  remove the sandbox and binaries, keep evidence
set -euo pipefail

REPO=$(cd "$(dirname "$0")/../../../.." && pwd -P)
ROOT=${EVALSPAN_VERIFY_ROOT:-/tmp/evalspan-verify}
GUARD="$REPO/.agents/skills/verify-evalspan/scripts/guard.py"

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
  local run root name
  case "/$1/" in */../*|*/./*) die "unsafe RUN path";; esac
  [ ! -L "$1" ] && [ -O "$1" ] || die "RUN must be an owned directory, not a symlink"
  root=$(cd "$ROOT" 2>/dev/null && pwd -P) || die "verification root does not exist"
  name=$(basename "$1")
  [[ "$name" =~ ^[0-9]{8}-[0-9]{6}-[0-9]+$ ]] || die "invalid RUN name"
  run=$(cd "$1" 2>/dev/null && pwd -P) || die "run $1 doesn't exist"
  [ "$run" = "$root/$name" ] || die "RUN must be directly under verification root"
  [ ! -L "$run/run.env" ] && [ -O "$run/run.env" ] && [ -f "$run/run.env" ] || die "$run has no run.env; not a run made by launch"
  echo "$run"
}

sandbox_env() {
  local run=$1
  if [ -f "$run/codex.env" ]; then
    echo "PATH=$run/bin:$run/harness-bin:/usr/bin:/bin"
    local ready proxy tmp expected
    ready=$(/usr/bin/python3 -I "$GUARD" "$run" ready) || die "fake model is not safe; Codex disabled"
    proxy=$(printf '%s\n' "$ready" | sed -n '1p')
    tmp=$(/usr/bin/python3 -I "$GUARD" "$run" tmp) || die "unsafe fake model temporary directory"
    expected=$(printf 'USER=maintainer\nHTTPS_PROXY=%s\nCODEX_CA_CERTIFICATE=%s\nTMPDIR=%s' "$proxy" "$run/fake-model/ca.pem" "$tmp")
    [ ! -L "$run/codex.env" ] && [ "$(cat "$run/codex.env")" = "$expected" ] || die "invalid Codex environment; Codex disabled"
    printf '%s\n' "$expected"
  elif [ -f "$run/claude.env" ]; then
    echo "PATH=$run/bin:$run/harness-bin:/usr/bin:/bin"
    local ready proxy tmp expected
    ready=$(/usr/bin/python3 -I "$GUARD" "$run" ready) || die "fake model is not safe; Claude disabled"
    proxy=$(printf '%s\n' "$ready" | sed -n '1p')
    tmp=$(/usr/bin/python3 -I "$GUARD" "$run" tmp) || die "unsafe fake model temporary directory"
    expected=$(printf 'USER=maintainer\nHTTPS_PROXY=%s\nNODE_EXTRA_CA_CERTS=%s\nTMPDIR=%s' "$proxy" "$run/fake-model/ca.pem" "$tmp")
    [ ! -L "$run/claude.env" ] && [ "$(cat "$run/claude.env")" = "$expected" ] || die "invalid Claude environment; Claude disabled"
    printf '%s\n' "$expected"
  else
    echo "PATH=$run/bin:/usr/bin:/bin"
  fi
  echo "LANG=C"
  echo "HOME=$run/sandbox/home"
  echo "EVALSPAN_HOME=$run/sandbox/evalspan-home"
  [ -f "$run/claude.env" ] || [ -f "$run/codex.env" ] || echo "TMPDIR=$run/sandbox/tmp"
}

# in_sandbox RUN PROGRAM ARG..: run with only the sandbox environment.
in_sandbox() {
  local run=$1 vars=() line
  shift
  local environment
  environment=$(sandbox_env "$run") || return 1
  while IFS= read -r line; do vars+=("$line"); done <<< "$environment"
  env -i "${vars[@]}" "$@"
}

cmd_launch() {
  mkdir -p "$ROOT"
  local id run
  id=$(date +%Y%m%d-%H%M%S)-$$
  run="$(cd "$ROOT" && pwd -P)/$id"
  mkdir -m 700 "$run" || die "run already exists: $run"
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
    check "fake model service is running" '/usr/bin/python3 -I "$GUARD" "$run" ready >/dev/null'
    check "claude spy is on the sandbox PATH" '[ -x "$run/harness-bin/claude" ]'
  fi
  if [ -f "$run/codex.env" ]; then
    check "fake model service is running" '/usr/bin/python3 -I "$GUARD" "$run" ready >/dev/null'
    check "codex spy is on the sandbox PATH" '[ -x "$run/harness-bin/codex" ]'
    check "the sandbox has no claude" '! in_sandbox "$run" /bin/sh -c "command -v claude" >/dev/null'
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
    deadline = time.monotonic() + 150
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
  [ ! -L "$run/fake-model" ] && [ ! -L "$run/harness-bin" ] || die "unsafe fake-model or harness directory"
  rm -f "$run/claude.env" "$run/codex.env" "$run/harness-bin/codex"
  stop_fake_model "$run"
  mkdir -p "$run/harness-bin" "$run/fake-model"
  [ -O "$run/fake-model" ] && [ -O "$run/harness-bin" ] || die "fake-model directories must be owned"
  for item in ca.pem ready pid tmpdir stderr; do
    [ ! -L "$run/fake-model/$item" ] || die "unsafe fake-model file: $item"
  done
  rm -f "$run/fake-model/ready"
  "$run/bin/fake-model" --ca "$run/fake-model/ca.pem" --log "$run/evidence/fake-model.log" --ready "$run/fake-model/ready" "$@" \
    >/dev/null 2>"$run/fake-model/stderr" </dev/null &
  local pid=$! proxy access refresh ready tmp
  echo "$pid" >"$run/fake-model/pid"
  for _ in $(seq 50); do
    if [ -s "$run/fake-model/ready" ] || ! kill -0 "$pid" 2>/dev/null; then break; fi
    sleep 0.1
  done
  if [ ! -s "$run/fake-model/ready" ] || ! ready=$(/usr/bin/python3 -I "$GUARD" "$run" ready); then
    if kill -0 "$pid" 2>/dev/null; then
      stop_fake_model "$run"
    fi
    local status=0
    wait "$pid" || status=$?
    rm -f "$run/fake-model/pid" "$run/fake-model/ready"
    die "fake model startup failed (exit $status); Claude disabled; see $run/fake-model/stderr"
  fi
  proxy=$(printf '%s\n' "$ready" | sed -n '1p')
  access=$(printf '%s\n' "$ready" | sed -n '2p')
  refresh=$(printf '%s\n' "$ready" | sed -n '3p')
  tmp=$(mktemp -d /tmp/t.XXXXXX)
  printf '%s\n' "$run" >"$tmp/.verify-run"
  echo "$tmp" >"$run/fake-model/tmpdir"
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
/usr/bin/python3 -I '$GUARD' '$run' spy || exit 1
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
  printf 'USER=maintainer\nHTTPS_PROXY=%s\nNODE_EXTRA_CA_CERTS=%s\nTMPDIR=%s\n' "$proxy" "$run/fake-model/ca.pem" "$tmp" >"$run/claude.env"
  sandbox_env "$run" >/dev/null || die "fake model validation failed; Claude disabled"
  echo "verify: Claude Code at $real, behind $run/harness-bin/claude"
  echo "verify: fake model service at $proxy, log $run/evidence/fake-model.log"
  echo "verify: sandbox home signed in with a fake token$( [ "${EXPIRED:-}" = 1 ] && echo ' that has expired')"
}

# cmd_codex RUN [FAKE-MODEL ARG..]: start the fake model service with the
# given arguments (--reply TEXT, --command CMD, --refresh-delay 2s), write a
# fake ChatGPT sign-in for it to the sandbox's ~/.codex/auth.json (EXPIRED=1
# makes its access token expired; APIKEY=1 writes an API key sign-in
# instead), and put the installed codex behind a spy on the sandbox PATH. The
# sandbox has no claude, so this also stands for a machine without Claude
# Code. The spy appends each launch's arguments, working folder, CODEX_HOME
# entries and environment to $RUN/evidence/codex-spy.log.
cmd_codex() {
  local run real home
  run=$(need_run "${1:-}"); shift
  [ -d "$run/sandbox" ] || die "$run was cleaned up; run launch for a new run"
  real=${CODEX_BIN:-$(command -v codex || true)}
  [ -n "$real" ] || die "codex isn't on PATH; install Codex CLI or set CODEX_BIN"
  real=$(cd "$(dirname "$real")" && pwd -P)/$(basename "$real")
  while [ -L "$real" ]; do
    local target; target=$(readlink "$real")
    case "$target" in /*) real=$target ;; *) real=$(dirname "$real")/$target ;; esac
  done
  [ ! -L "$run/fake-model" ] && [ ! -L "$run/harness-bin" ] || die "unsafe fake-model or harness directory"
  rm -f "$run/claude.env" "$run/codex.env" "$run/harness-bin/claude"
  stop_fake_model "$run"
  mkdir -p "$run/harness-bin" "$run/fake-model"
  [ -O "$run/fake-model" ] && [ -O "$run/harness-bin" ] || die "fake-model directories must be owned"
  for item in ca.pem ready pid tmpdir stderr; do
    [ ! -L "$run/fake-model/$item" ] || die "unsafe fake-model file: $item"
  done
  home=$run/sandbox/home
  mkdir -p "$home/.codex"
  chmod 700 "$home/.codex"
  [ ! -L "$home/.codex/auth.json" ] || die "unsafe sandbox sign-in file"
  local auth=(--codex-auth "$home/.codex/auth.json")
  [ "${EXPIRED:-}" = 1 ] && auth+=(--codex-expired)
  rm -f "$run/fake-model/ready"
  "$run/bin/fake-model" --ca "$run/fake-model/ca.pem" --log "$run/evidence/fake-model.log" --ready "$run/fake-model/ready" "${auth[@]}" "$@" \
    >/dev/null 2>"$run/fake-model/stderr" </dev/null &
  local pid=$! proxy ready tmp
  echo "$pid" >"$run/fake-model/pid"
  for _ in $(seq 50); do
    if [ -s "$run/fake-model/ready" ] || ! kill -0 "$pid" 2>/dev/null; then break; fi
    sleep 0.1
  done
  if [ ! -s "$run/fake-model/ready" ] || ! ready=$(/usr/bin/python3 -I "$GUARD" "$run" ready); then
    if kill -0 "$pid" 2>/dev/null; then
      stop_fake_model "$run"
    fi
    local status=0
    wait "$pid" || status=$?
    rm -f "$run/fake-model/pid" "$run/fake-model/ready"
    die "fake model startup failed (exit $status); Codex disabled; see $run/fake-model/stderr"
  fi
  proxy=$(printf '%s\n' "$ready" | sed -n '1p')
  if [ "${APIKEY:-}" = 1 ]; then
    printf '%s\n' '{"auth_mode":"apikey","OPENAI_API_KEY":"sk-proj-fakeABCDEFGHIJKLMNOP"}' >"$home/.codex/auth.json"
    chmod 600 "$home/.codex/auth.json"
  fi
  tmp=$(mktemp -d /tmp/t.XXXXXX)
  printf '%s\n' "$run" >"$tmp/.verify-run"
  echo "$tmp" >"$run/fake-model/tmpdir"
  cat >"$run/harness-bin/codex" <<SPY
#!/bin/sh
/usr/bin/python3 -I '$GUARD' '$run' codex-spy || exit 1
{
  echo "--- launch"
  echo "args: \$*"
  echo "cwd: \$(pwd -P)"
  if [ -n "\$CODEX_HOME" ]; then
    for f in "\$CODEX_HOME"/* "\$CODEX_HOME"/.[!.]*; do
      [ -e "\$f" ] || [ -L "\$f" ] || continue
      if [ -L "\$f" ]; then echo "home: \${f##*/} -> \$(readlink "\$f")"; else echo "home: \${f##*/}"; fi
    done
  fi
  env | sort | sed 's/^/env: /'
} >> '$run/evidence/codex-spy.log'
exec '$real' "\$@"
SPY
  chmod 700 "$run/harness-bin/codex"
  printf 'USER=maintainer\nHTTPS_PROXY=%s\nCODEX_CA_CERTIFICATE=%s\nTMPDIR=%s\n' "$proxy" "$run/fake-model/ca.pem" "$tmp" >"$run/codex.env"
  sandbox_env "$run" >/dev/null || die "fake model validation failed; Codex disabled"
  echo "verify: Codex CLI at $real, behind $run/harness-bin/codex"
  echo "verify: fake model service at $proxy, log $run/evidence/fake-model.log"
  echo "verify: sandbox home signed in with a fake $( [ "${APIKEY:-}" = 1 ] && echo 'API key' || echo 'ChatGPT token')$( [ "${EXPIRED:-}" = 1 ] && echo ' that has expired')"
}

stop_fake_model() {
  local run=$1 pid tmp
  if [ -e "$run/fake-model/pid" ] || [ -L "$run/fake-model/pid" ]; then
    pid=$(/usr/bin/python3 -I "$GUARD" "$run" pid) || die "refusing to stop unverified fake model"
    if [ -n "$pid" ]; then
      kill "$pid" || die "could not stop fake model"
    fi
    rm -f "$run/fake-model/pid"
  fi
  if [ -e "$run/fake-model/tmpdir" ] || [ -L "$run/fake-model/tmpdir" ]; then
    tmp=$(/usr/bin/python3 -I "$GUARD" "$run" tmp) || die "refusing unsafe temporary directory cleanup"
    rm -rf "$tmp"
    rm -f "$run/fake-model/tmpdir"
  fi
}

cmd_cleanup() {
  local run
  run=$(need_run "${1:-}")
  [ ! -L "$run/fake-model" ] || die "unsafe fake-model directory"
  for item in sandbox bin harness-bin; do
    [ ! -L "$run/$item" ] || die "unsafe cleanup path: $item"
    [ ! -e "$run/$item" ] || [ -O "$run/$item" ] || die "cleanup path is not owned: $item"
  done
  rm -f "$run/claude.env" "$run/codex.env"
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
  codex) shift; cmd_codex "$@" ;;
  cleanup) shift; cmd_cleanup "$@" ;;
  *) sed -n '2,16p' "$0" >&2; exit 2 ;;
esac
