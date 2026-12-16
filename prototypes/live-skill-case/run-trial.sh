#!/usr/bin/env bash
# PROTOTYPE — throwaway. One live trial of one staged skill case on one harness.
# usage: run-trial.sh <claude|codex|pi> <stage-dir> <out-dir>
# stage-dir holds: prompt.txt, scaffold.sh, skills/<skill>/, plugin/ (Claude wrapper of the same skill)
# Sends one prompt through the installed CLI on the user's own sign-in. No API keys are passed through.
set -euo pipefail
H=$1; S=$(cd "$2" && pwd); O=$3
[ -e "$O" ] && { echo "refusing: $O exists (one trial per harness)"; exit 3; }
mkdir -p "$O"; O=$(cd "$O" && pwd)
W=$(mktemp -d /tmp/es84-work-$H.XXXX); W=$(cd "$W" && pwd -P)
LIMIT=${LIMIT:-600}
BASE=(env -i "PATH=$PATH" "USER=$USER" "LOGNAME=$USER" "SHELL=/bin/zsh" "TERM=dumb" "LANG=en_US.UTF-8" "TMPDIR=${TMPDIR:-/tmp}")
( cd "$W" && bash "$S/scaffold.sh" )
( cd "$W" && git rev-parse HEAD ) > "$O/seed-commit"
PROMPT=$(cat "$S/prompt.txt")
echo "$W" > "$O/workdir"; date -u +%s > "$O/start"
set +e
case $H in
  claude)
    claude --version > "$O/version"
    ( cd "$W" && "${BASE[@]}" "HOME=$HOME" gtimeout "$LIMIT" claude -p "$PROMPT" \
        --output-format stream-json --verbose --no-session-persistence \
        --setting-sources "" --strict-mcp-config --plugin-dir "$S/plugin" \
        --allowedTools Skill Read Glob Grep Bash Write Edit --max-turns 40 \
        > "$O/events.jsonl" 2> "$O/stderr" < /dev/null ) ;;
  codex)
    codex --version > "$O/version"
    FH=$(mktemp -d /tmp/es84-home.XXXX); mkdir -p "$FH/.agents/skills"; cp -R "$S/skills/." "$FH/.agents/skills/"
    echo "$FH" > "$O/staged-home"
    ( cd "$W" && "${BASE[@]}" "HOME=$FH" "CODEX_HOME=$HOME/.codex" gtimeout "$LIMIT" codex exec --json --disable hooks \
        -s workspace-write --skip-git-repo-check -C "$W" "$PROMPT" \
        > "$O/events.jsonl" 2> "$O/stderr" < /dev/null ) ;;
  pi)
    pi --version > "$O/version" 2>&1
    SK=(); for d in "$S"/skills/*/; do SK+=(--skill "$d"); done
    ( cd "$W" && "${BASE[@]}" "HOME=$HOME" gtimeout "$LIMIT" pi -p --mode json --no-session \
        --no-extensions --no-skills --no-context-files "${SK[@]}" "$PROMPT" \
        > "$O/events.jsonl" 2> "$O/stderr" < /dev/null ) ;;
  *) echo "unknown harness"; exit 2 ;;
esac
echo $? > "$O/exit"; date -u +%s > "$O/end"
echo "$H exit=$(cat "$O/exit") seconds=$(( $(cat "$O/end") - $(cat "$O/start") )) events=$(wc -l < "$O/events.jsonl") work=$W"
