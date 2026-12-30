#!/bin/bash
set -euo pipefail
unset CDPATH

script_dir=$(cd "$(dirname "$0")" && pwd -P)
repo_root=$(cd "$script_dir/../.." && pwd -P)
# shellcheck source=linux-lib.sh
. "$script_dir/linux-lib.sh"

rev_arg=""
selector=""
count=1
race_mode=0
require_ubuntu=0
instance=${EVALSPAN_LIMA_INSTANCE:-evalspan-ubuntu-2404}

while [ "$#" -gt 0 ]; do
	case "$1" in
	--rev)
		rev_arg=${2:?missing value for --rev}
		shift 2
		;;
	--selector|-run)
		if [ -n "$selector" ]; then
			echo "duplicate selector argument" >&2
			exit 2
		fi
		selector=${2:?missing value for $1}
		shift 2
		;;
	--count)
		count=${2:?missing value for --count}
		shift 2
		;;
	--require-ubuntu)
		require_ubuntu=1
		shift
		;;
	--race)
		race_mode=1
		shift
		;;
	--instance)
		instance=${2:?missing value for --instance}
		shift 2
		;;
	-h|--help)
		echo "usage: tools/ci/test-linux.sh [--rev REF] [--selector PATTERN | -run PATTERN] [--count N] [--race] [--require-ubuntu] [--instance NAME] [SELECTOR]"
		exit 0
		;;
	--)
		shift
		break
		;;
	-*)
		echo "unknown option: $1" >&2
		exit 2
		;;
	*)
		if [ -n "$selector" ]; then
			echo "unexpected extra positional selector: $1" >&2
			exit 2
		fi
		selector=$1
		shift
		;;
	esac
done

if [ "$#" -gt 0 ]; then
	if [ -n "$selector" ] || [ "$#" -gt 1 ]; then
		echo "unexpected extra arguments: $*" >&2
		exit 2
	fi
	selector=$1
fi

case "$selector" in
*$'\n'*|*$'\r'*)
	echo "selector must be a single line" >&2
	exit 2
	;;
esac

case "$count" in
''|*[!0-9]*|0)
	echo "--count must be a positive integer (got '$count')" >&2
	exit 2
	;;
esac

cd "$repo_root"

use_archive=0
if [ -n "$rev_arg" ]; then
	rev=$(git rev-parse --verify "${rev_arg}^{commit}")
	use_archive=1
else
	rev=$(git rev-parse HEAD)
	changes=$(git status --porcelain -uall)
	if [ -n "$changes" ]; then
		rev="${rev}+dirty"
	else
		use_archive=1
	fi
fi

make_bundle() {
	local stage=$1
	mkdir -p "$stage/repo" "$stage/runner/tools/ci/testcheck"
	if [ "$use_archive" -eq 1 ]; then
		git archive --format=tar "$rev" | tar -C "$stage/repo" -xf -
	else
		git ls-files -z --cached --others --exclude-standard >"$stage/paths"
		while IFS= read -r -d '' f; do
			if [ -e "$f" ] || [ -L "$f" ]; then
				printf '%s\0' "$f"
			fi
		done <"$stage/paths" |
			tar -C "$repo_root" --null -T - -cf - |
			tar -C "$stage/repo" -xf -
	fi
	cp "$repo_root/go.mod" "$repo_root/mise.toml" "$stage/runner/"
	cp "$repo_root/tools/ci/mise-lib.sh" \
		"$repo_root/tools/ci/linux-lib.sh" \
		"$repo_root/tools/ci/linux-run-inner.sh" \
		"$repo_root/tools/ci/test-lib.sh" \
		"$repo_root/tools/ci/harnesses.sh" \
		"$repo_root/tools/ci/harness-versions.env" \
		"$stage/runner/tools/ci/"
	cp "$repo_root/tools/ci/testcheck/main.go" "$stage/runner/tools/ci/testcheck/"
}

inner_args=(--rev "$rev" --count "$count")
if [ -n "$selector" ]; then
	inner_args+=(--selector "$selector")
fi
if [ "$race_mode" -eq 1 ]; then
	inner_args+=(--race)
fi

host_os=$(uname -s)
if [ "$host_os" = Darwin ] || [ "$require_ubuntu" -eq 1 ]; then
	inner_args+=(--require-ubuntu)
fi

case "$host_os" in
Darwin)
	linux_require_limactl

	vm_status=$(linux_lima_status "$instance")
	if [ -z "$vm_status" ]; then
		echo "Lima instance '$instance' is not provisioned; run 'mise run setup-linux' while online." >&2
		exit 1
	fi
	if [ "$vm_status" != Running ]; then
		limactl start --tty=false "$instance"
	fi

	stage=$(mktemp -d)
	trap 'rm -rf "$stage"' EXIT
	make_bundle "$stage"

	# shellcheck disable=SC2016
	COPYFILE_DISABLE=1 tar -C "$stage" -cf - repo runner | limactl shell "$instance" -- bash --noprofile --norc -euo pipefail -c '
		state_dir=${1:-"${XDG_DATA_HOME:-$HOME/.local/share}/evalspan-linux"}
		shift
		work=$(mktemp -d)
		trap '\''rm -rf "$work"'\'' EXIT
		tar --warning=no-unknown-keyword -C "$work" -xf -
		"$work/runner/tools/ci/linux-run-inner.sh" \
			--repo "$work/repo" \
			--runner-dir "$work/runner" \
			--state-dir "$state_dir" \
			"$@"
	' _ "${EVALSPAN_LINUX_STATE_DIR:-}" "${inner_args[@]}"
	;;

Linux)
	state_dir=$(linux_default_state_dir)
	if [ "$use_archive" -eq 1 ] && [ -n "$rev_arg" ]; then
		stage=$(mktemp -d)
		trap 'rm -rf "$stage"' EXIT
		make_bundle "$stage"
		"$stage/runner/tools/ci/linux-run-inner.sh" \
			--repo "$stage/repo" \
			--runner-dir "$stage/runner" \
			--state-dir "$state_dir" \
			"${inner_args[@]}"
	else
		"$repo_root/tools/ci/linux-run-inner.sh" \
			--repo "$repo_root" \
			--runner-dir "$repo_root" \
			--state-dir "$state_dir" \
			"${inner_args[@]}"
	fi
	;;

*)
	echo "unsupported host OS: $host_os (supported: macOS with Lima, or native Linux)" >&2
	exit 1
	;;
esac
