#!/bin/sh
set -eu

script_dir=$(cd "$(dirname "$0")" && pwd -P)
repo_root=$(cd "$script_dir/../.." && pwd -P)
# shellcheck source=test-lib.sh
. "$script_dir/test-lib.sh"

shard=${SHARD:-}
mode=""
focus=""
while [ "$#" -gt 0 ]; do
	case "$1" in
	--shard)
		if [ "$#" -lt 2 ]; then
			echo 'missing value for --shard' >&2
			exit 1
		fi
		if [ -n "$shard" ] && [ "$shard" != "$2" ]; then
			echo 'conflicting SHARD and --shard values' >&2
			exit 1
		fi
		shard=$2
		shift 2
		;;
	--shard=*)
		shard_arg=${1#--shard=}
		if [ -n "$shard" ] && [ "$shard" != "$shard_arg" ]; then
			echo 'conflicting SHARD and --shard values' >&2
			exit 1
		fi
		shard=$shard_arg
		shift
		;;
	-*)
		echo "unknown option: $1" >&2
		exit 1
		;;
	*)
		if [ -z "$mode" ]; then
			mode=$1
		elif [ -z "$focus" ]; then
			focus=$1
		else
			echo "unexpected argument: $1" >&2
			exit 1
		fi
		shift
		;;
	esac
done

: "${mode:?expected short, full, focused or race}"
if [ -n "$focus" ]; then
	case "$focus" in
	/*) ;;
	*) focus="$(pwd -P)/$focus" ;;
	esac
else
	focus="$repo_root/tools/ci/race-tests.txt"
fi

if [ -n "$shard" ] && [ "$mode" != short ]; then
	echo "sharding is only supported in short mode, not $mode" >&2
	exit 1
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

ci_run_go_test "$mode" "$focus" "" "$shard"
