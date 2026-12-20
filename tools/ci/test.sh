#!/bin/sh
set -eu
mode=${1:?expected short, full, focused or race}
focus=${2:-tools/ci/race-tests.txt}
export EVALSPAN_BIN="$RUNNER_TEMP/bin/evalspan"
export EVALSPAN_SCRIPTED_ADAPTER="$RUNNER_TEMP/bin/scripted-adapter"
export EVALSPAN_FAKE_MODEL="$RUNNER_TEMP/bin/fake-model"
export EVALSPAN_CLAUDE_BIN="$RUNNER_TEMP/harnesses/bin/claude"
export EVALSPAN_PI_BIN="$RUNNER_TEMP/harnesses/bin/pi"
export EVALSPAN_CODEX_BIN="$RUNNER_TEMP/harnesses/bin/codex"

for exe in "$EVALSPAN_BIN" "$EVALSPAN_SCRIPTED_ADAPTER" "$EVALSPAN_FAKE_MODEL" "$EVALSPAN_CLAUDE_BIN" "$EVALSPAN_PI_BIN" "$EVALSPAN_CODEX_BIN"; do
	if [ ! -x "$exe" ]; then
		echo "missing executable: $exe" >&2
		exit 1
	fi
done
if [ ! -x /bin/zsh ] && [ ! -x /usr/bin/zsh ]; then
	echo 'offline Claude Code, Pi and Codex CLI tests need zsh' >&2
	exit 1
fi

set -- -count=1 -json
case "$mode" in
short) set -- "$@" -short ;;
full) ;;
race|focused)
	for exe in "$EVALSPAN_BIN" "$EVALSPAN_SCRIPTED_ADAPTER" "$EVALSPAN_FAKE_MODEL"; do
		go version -m "$exe" | grep -q 'build[[:space:]]*-race=true$' || {
			echo "not built with -race: $exe" >&2
			exit 1
		}
	done
	set -- "$@" -race -timeout=15m
	if [ "$mode" = focused ]; then
		pattern=$(paste -sd '|' "$focus")
		[ -n "$pattern" ] || { echo 'empty race selection' >&2; exit 1; }
		set -- "$@" -run "^($pattern)$"
	fi ;;
*) echo "unknown test mode: $mode" >&2; exit 1 ;;
esac

events=$(mktemp)
trap 'rm -f "$events"' EXIT
echo "go test $* ./..."
if ! go test "$@" ./... > "$events"; then
	jq -r 'select(.Output) | .Output' "$events" >&2
	exit 1
fi
jq -ser --arg mode "$mode" --rawfile focus "$focus" -f tools/ci/results.jq "$events"
