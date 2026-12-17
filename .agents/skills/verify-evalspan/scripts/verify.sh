#!/usr/bin/env bash
# Drive the real evalspan executable in a disposable sandbox and keep the
# evidence. See ../SKILL.md for the workflow.
#
#   verify.sh launch                       build binaries, create a run, print RUN=<dir>
#   verify.sh doctor  RUN                  is this run worth driving?
#   verify.sh run     RUN LABEL [--] ARG.. run evalspan ARG.. and record evidence
#   verify.sh exec    RUN LABEL [--] CMD.. run any program in the sandbox env, recorded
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
  echo "PATH=$run/bin:/usr/bin:/bin"
  echo "LANG=C"
  echo "HOME=$run/sandbox/home"
  echo "EVALSPAN_HOME=$run/sandbox/evalspan-home"
  echo "TMPDIR=$run/sandbox/tmp"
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
  (cd "$run/sandbox/work" && in_sandbox "$run" "$@") >"$dir/stdout" 2>"$dir/stderr" </dev/null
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
  return 0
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

cmd_cleanup() {
  local run
  run=$(need_run "${1:-}")
  # Only what launch created; evidence and fixtures stay.
  chmod -R u+rwx "$run/sandbox" 2>/dev/null || true
  rm -rf "${run:?}/sandbox" "${run:?}/bin"
  echo "verify: removed $run/sandbox and $run/bin"
  echo "verify: evidence kept at $run/evidence"
}

case "${1:-}" in
  launch) shift; cmd_launch "$@" ;;
  doctor) shift; cmd_doctor "$@" ;;
  run) shift; cmd_run "$@" ;;
  exec) shift; cmd_exec "$@" ;;
  cleanup) shift; cmd_cleanup "$@" ;;
  *) sed -n '2,10p' "$0" >&2; exit 2 ;;
esac
