#!/bin/sh
set -eu

script_dir=$(cd "$(dirname "$0")" && pwd -P)
repo_root=$(cd "$script_dir/../.." && pwd -P)
# shellcheck source=test-lib.sh
. "$script_dir/test-lib.sh"

mode=${1:?expected short, full, focused or race}
focus=${2:-}
if [ -n "$focus" ]; then
	case "$focus" in
	/*) ;;
	*) focus="$(pwd -P)/$focus" ;;
	esac
else
	focus="$repo_root/tools/ci/race-tests.txt"
fi

cd "$repo_root"

export EVALSPAN_BIN="$RUNNER_TEMP/bin/evalspan"
export EVALSPAN_SCRIPTED_ADAPTER="$RUNNER_TEMP/bin/scripted-adapter"
export EVALSPAN_FAKE_MODEL="$RUNNER_TEMP/bin/fake-model"
export EVALSPAN_CLAUDE_BIN="$RUNNER_TEMP/harnesses/bin/claude"
export EVALSPAN_PI_BIN="$RUNNER_TEMP/harnesses/bin/pi"
export EVALSPAN_CODEX_BIN="$RUNNER_TEMP/harnesses/bin/codex"

ci_require_executables \
	"$EVALSPAN_BIN" \
	"$EVALSPAN_SCRIPTED_ADAPTER" \
	"$EVALSPAN_FAKE_MODEL" \
	"$EVALSPAN_CLAUDE_BIN" \
	"$EVALSPAN_PI_BIN" \
	"$EVALSPAN_CODEX_BIN"
ci_require_zsh

case "$mode" in
short|full)
	;;
race|focused)
	ci_require_race_binaries "$EVALSPAN_BIN" "$EVALSPAN_SCRIPTED_ADAPTER" "$EVALSPAN_FAKE_MODEL"
	;;
*)
	echo "unknown test mode: $mode" >&2
	exit 1
	;;
esac

ci_run_go_test "$mode" "$focus"
