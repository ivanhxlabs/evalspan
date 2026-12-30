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
#   verify.sh pi      RUN [FAKE-MODEL ARG..]  install a guarded Pi spy and fake sign-in
#   verify.sh claude  RUN [FAKE-MODEL ARG..]
#                                          sign the sandbox in to the installed Claude Code
#                                          with a fake token and start the fake model service
#   verify.sh codex   RUN [FAKE-MODEL ARG..]  install a guarded Codex CLI spy and fake sign-in
#                                          each spy runs $RUN/fixtures/<claude|pi|codex>-replay.sh
#                                          in place of the harness's prompt launch when it exists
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
  [[ ! -L "$1" && -O "$1" ]] || die "RUN must be an owned directory, not a symlink"
  root=$(cd "$ROOT" 2>/dev/null && pwd -P) || die "verification root does not exist"
  name=$(basename "$1")
  [[ "$name" =~ ^[0-9]{8}-[0-9]{6}-[0-9]+$ ]] || die "invalid RUN name"
  run=$(cd "$1" 2>/dev/null && pwd -P) || die "run $1 doesn't exist"
  [ "$run" = "$root/$name" ] || die "RUN must be directly under verification root"
  [[ ! -L "$run/run.env" && -O "$run/run.env" && -f "$run/run.env" ]] || die "$run has no run.env; not a run made by launch"
  echo "$run"
}

sandbox_env() {
  local run=$1 config=$1/claude.env ca=NODE_EXTRA_CA_CERTS
  if [ -f "$run/pi.env" ]; then config=$run/pi.env; fi
  if [ -f "$run/codex.env" ]; then config=$run/codex.env ca=CODEX_CA_CERTIFICATE; fi
  if [ -f "$config" ]; then
    echo "PATH=$run/bin:$run/harness-bin:/usr/bin:/bin"
    local ready proxy tmp expected
    ready=$(/usr/bin/python3 -I "$GUARD" "$run" ready) || die "fake model is not safe; harness disabled"
    proxy=$(printf '%s\n' "$ready" | sed -n '1p')
    tmp=$(/usr/bin/python3 -I "$GUARD" "$run" tmp) || die "unsafe fake model temporary directory"
    expected=$(printf 'USER=maintainer\nHTTPS_PROXY=%s\n%s=%s\nTMPDIR=%s' "$proxy" "$ca" "$run/fake-model/ca.pem" "$tmp")
    [[ ! -L "$config" && "$(cat "$config")" = "$expected" ]] || die "invalid fake model environment; harness disabled"
    printf '%s\n' "$expected"
  else
    echo "PATH=$run/bin:/usr/bin:/bin"
  fi
  echo "LANG=C"
  echo "HOME=$run/sandbox/home"
  echo "EVALSPAN_HOME=$run/sandbox/evalspan-home"
  [ -f "$config" ] || echo "TMPDIR=$run/sandbox/tmp"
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

# shellcheck disable=SC2016 # check evals its second argument
cmd_doctor() {
  local run fail=0 want got
  run=$(need_run "${1:-}")
  check() { if eval "$2"; then echo "ok   $1"; else echo "FAIL $1"; fail=1; fi; }
  if [ ! -d "$run/sandbox" ] || [ ! -d "$run/bin" ]; then
    echo "FAIL run was cleaned up; evidence only at $run/evidence. Run launch for a new run."
    return 1
  fi
  check "evalspan binary is executable" '[ -x "$run/bin/evalspan" ]'
  check "scripted-adapter binary is executable" '[ -x "$run/bin/scripted-adapter" ]'
  check "fake-model binary is executable" '[ -x "$run/bin/fake-model" ]'
  local harness
  for harness in claude pi codex; do
    if [ -f "$run/$harness.env" ]; then
      check "fake model service is running" '/usr/bin/python3 -I "$GUARD" "$run" ready >/dev/null'
      check "$harness spy is on the sandbox PATH" '[ -x "$run/harness-bin/$harness" ]'
    fi
  done
  if [ -f "$run/codex.env" ]; then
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
  [[ -d "$run/sandbox" && -d "$run/bin" ]] || die "$run was cleaned up; run launch for a new run"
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
attrs = termios.tcgetattr(slave)
attrs[1] &= ~termios.ONLCR
termios.tcsetattr(slave, termios.TCSANOW, attrs)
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
    terminal.write(shown)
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

cmd_harness() {
  local harness=$1 run real home expires node
  shift
  run=$(need_run "${1:-}"); shift
  [ -d "$run/sandbox" ] || die "$run was cleaned up; run launch for a new run"
  if [ "$harness" = pi ]; then
    real=${PI_BIN:-$(command -v pi || true)}
    node=$(command -v node) || die 'Pi needs Node'
    node=$(cd "$(dirname "$node")" && pwd -P)/$(basename "$node")
    "$node" --use-env-proxy --version >/dev/null || die 'Pi needs Node with --use-env-proxy'
    [[ ! -e "$run/claude.env" && ! -e "$run/codex.env" ]] || die 'use a fresh run for Pi'
  elif [ "$harness" = codex ]; then
    real=${CODEX_BIN:-$(command -v codex || true)}
    [[ ! -e "$run/claude.env" && ! -e "$run/pi.env" ]] || die 'use a fresh run for Codex CLI'
  else
    real=${CLAUDE_BIN:-$(command -v claude || true)}
    [[ ! -e "$run/pi.env" && ! -e "$run/codex.env" ]] || die 'use a fresh run for Claude Code'
  fi
  [ -n "$real" ] || die "$harness isn't on PATH"
  real=$(cd "$(dirname "$real")" && pwd -P)/$(basename "$real")
  while [ -L "$real" ]; do
    local target; target=$(readlink "$real")
    case "$target" in /*) real=$target ;; *) real=$(dirname "$real")/$target ;; esac
  done
  [[ ! -L "$run/fake-model" && ! -L "$run/harness-bin" ]] || die "unsafe fake-model or harness directory"
  rm -f "$run/$harness.env"
  stop_fake_model "$run"
  mkdir -p "$run/harness-bin" "$run/fake-model"
  [[ -O "$run/fake-model" && -O "$run/harness-bin" ]] || die "fake-model directories must be owned"
  for item in ca.pem ready pid tmpdir stderr; do
    [ ! -L "$run/fake-model/$item" ] || die "unsafe fake-model file: $item"
  done
  rm -f "$run/fake-model/ready"
  local extra=()
  if [ "$harness" = codex ]; then
    for path in "$run/sandbox/home/.codex" "$run/sandbox/home/.codex/auth.json"; do
      [ ! -L "$path" ] || die "unsafe Codex path: $path"
    done
    mkdir -p "$run/sandbox/home/.codex"
    chmod 700 "$run/sandbox/home/.codex"
    extra=(--codex-auth "$run/sandbox/home/.codex/auth.json")
    [ "${EXPIRED:-}" = 1 ] && extra+=(--codex-expired)
  fi
  "$run/bin/fake-model" --ca "$run/fake-model/ca.pem" --log "$run/evidence/fake-model.log" --ready "$run/fake-model/ready" ${extra[@]+"${extra[@]}"} "$@" \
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
    die "fake model startup failed (exit $status); harness disabled; see $run/fake-model/stderr"
  fi
  proxy=$(printf '%s\n' "$ready" | sed -n '1p')
  access=$(printf '%s\n' "$ready" | sed -n '2p')
  refresh=$(printf '%s\n' "$ready" | sed -n '3p')
  tmp=$(mktemp -d /tmp/t.XXXXXX)
  printf '%s\n' "$run" >"$tmp/.verify-run"
  echo "$tmp" >"$run/fake-model/tmpdir"
  home=$run/sandbox/home
  expires=4102444800000; [ "${EXPIRED:-}" = 1 ] && expires=1000
  local ca=NODE_EXTRA_CA_CERTS
  if [ "$harness" = pi ]; then
    install_pi_spy "$run" "$real" "$node" "$access" "$refresh" "$expires"
  elif [ "$harness" = codex ]; then
    install_codex_spy "$run" "$real"
    ca=CODEX_CA_CERTIFICATE
  else
    install_claude_spy "$run" "$real" "$home" "$access" "$refresh" "$expires"
  fi
  printf 'USER=maintainer\nHTTPS_PROXY=%s\n%s=%s\nTMPDIR=%s\n' "$proxy" "$ca" "$run/fake-model/ca.pem" "$tmp" >"$run/$harness.env"
  sandbox_env "$run" >/dev/null || die 'fake model validation failed; harness disabled'
  echo "verify: $harness at $real, behind $run/harness-bin/$harness"
  echo "verify: fake model service at $proxy, log $run/evidence/fake-model.log"
  echo "verify: sandbox home signed in with a fake token$( [ "${EXPIRED:-}" = 1 ] && echo ' that has expired')"
}

install_pi_spy() {
  local run=$1 real=$2 node=$3 access=$4 refresh=$5 expires=$6 home=$1/sandbox/home
  for path in "$home" "$home/.pi" "$home/.pi/agent" "$home/.pi/agent/auth.json" "$run/harness-bin/pi"; do
    [ ! -L "$path" ] || die "unsafe Pi path: $path"
  done
  mkdir -p "$home/.pi/agent"
  rm -f "$run/harness-bin/node" "$home/.pi/agent/auth.json"
  ln -s "$node" "$run/harness-bin/node"
  printf '{"openai":{"type":"oauth","access":"%s","refresh":"%s","expires":%s,"clientId":"fake-client","scopes":["chatgpt.tokens.use.direct"]}}\n' "$access" "$refresh" "$expires" >"$home/.pi/agent/auth.json"
  chmod 600 "$home/.pi/agent/auth.json"
  cat >"$run/harness-bin/pi" <<SPY
#!/bin/sh
set -eu
log='$run/evidence'
if [ "\${4:-}" = --provider ] && [ "\${5:-}" = launch-check ]; then
  /usr/bin/python3 -I '$GUARD' '$run' pi-check-spy
  printf 'home: %s args: %s\\n' "\$HOME" "\$*" >> "\$log/pi-check.log"
  exec '$real' "\$@"
fi
/usr/bin/python3 -I '$GUARD' '$run' spy
{
  echo '--- launch'
  echo "args: \$*"
  echo "cwd: \$(pwd -P)"
  find "\$HOME" -type l | while read -r link; do echo "link: \${link#\$HOME/} -> \$(readlink "\$link")"; done
  for path in settings.json AGENTS.md APPEND_SYSTEM.md skills extensions; do
    if [ -e "\$HOME/.pi/agent/\$path" ]; then echo "present: \$path"; fi
  done
  env | sort | sed 's/^/env: /'
} >> "\$log/pi-spy.log"
export NODE_USE_ENV_PROXY=1 PI_OFFLINE=1
if [ "\$1" = -p ] && [ -f '$run/fixtures/pi-replay.sh' ]; then
  cat >/dev/null
  exec /bin/sh '$run/fixtures/pi-replay.sh' "\$@"
fi
if [ "\$1" = -p ]; then
  label=own
  if [ -L "\$HOME/.pi/agent/auth.json" ]; then label=trial; fi
  touch "\$log/\$label.started"
  status=0
  '$real' "\$@" || status=\$?
  touch "\$log/\$label.ended"
  exit "\$status"
fi
exec '$real' "\$@"
SPY
  chmod 700 "$run/harness-bin/pi"
}

# install_codex_spy RUN REAL: an API key sign-in replaces the fake ChatGPT
# one when APIKEY=1. The spy records each launch's arguments, working folder,
# what CODEX_HOME holds and its environment to $RUN/evidence/codex-spy.log.
install_codex_spy() {
  local run=$1 real=$2 home=$1/sandbox/home
  [ ! -L "$run/harness-bin/codex" ] || die "unsafe Codex spy path"
  if [ "${APIKEY:-}" = 1 ]; then
    printf '%s\n' '{"auth_mode":"apikey","OPENAI_API_KEY":"sk-proj-fakeABCDEFGHIJKLMNOP"}' >"$home/.codex/auth.json"
    chmod 600 "$home/.codex/auth.json"
  fi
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
if [ "\$1" = exec ] && [ -z "\${OPENAI_API_KEY:-}" ] && [ -f '$run/fixtures/codex-replay.sh' ]; then
  cat >/dev/null
  exec /bin/sh '$run/fixtures/codex-replay.sh' "\$@"
fi
exec '$real' "\$@"
SPY
  chmod 700 "$run/harness-bin/codex"
}

install_claude_spy() {
  local run=$1 real=$2 home=$3 access=$4 refresh=$5 expires=$6 cred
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
if [ "\$1" = -p ] && [ -z "\${ANTHROPIC_BASE_URL:-}" ] && [ -f '$run/fixtures/claude-replay.sh' ]; then
  cat >/dev/null
  exec /bin/sh '$run/fixtures/claude-replay.sh' "\$@"
fi
exec '$real' "\$@"
SPY
  chmod 700 "$run/harness-bin/claude"
  local check=$run/harness-bin/check
  [[ ! -L "$check" && ! -L "$check/claude" ]] || die "unsafe compatibility spy path"
  mkdir -p "$check"
  cat >"$check/claude" <<SPY
#!/bin/sh
/usr/bin/python3 -I '$GUARD' '$run' compat-spy || exit 1
printf '%s\\n' "\$1" >> '$run/evidence/claude-check-spy.log'
exec '$real' "\$@"
SPY
  chmod 700 "$check/claude"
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
  rm -f "$run/claude.env" "$run/pi.env" "$run/codex.env"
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
  claude|pi|codex) cmd_harness "$@" ;;
  cleanup) shift; cmd_cleanup "$@" ;;
  *) sed -n '2,17p' "$0" >&2; exit 2 ;;
esac
