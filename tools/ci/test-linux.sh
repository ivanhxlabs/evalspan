#!/bin/bash
set -euo pipefail
unset CDPATH

script_dir=$(cd "$(dirname "$0")" && pwd -P)
repo_root=$(cd "$script_dir/../.." && pwd -P)

rev_arg=""
selector=""
race_mode=0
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
	--race)
		race_mode=1
		shift
		;;
	--instance)
		instance=${2:?missing value for --instance}
		shift 2
		;;
	-h|--help)
		echo "usage: tools/ci/test-linux.sh [--rev REF] [--selector PATTERN | -run PATTERN] [--race] [--instance NAME] [SELECTOR]"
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

cd "$repo_root"

use_archive=0
if [ -n "$rev_arg" ]; then
	rev=$(git rev-parse --verify "${rev_arg}^{commit}")
	use_archive=1
else
	rev=$(git rev-parse HEAD)
	if ! git diff --quiet || ! git diff --cached --quiet; then
		rev="${rev}+dirty"
	else
		use_archive=1
	fi
fi

stream_snapshot() {
	if [ "$use_archive" -eq 1 ]; then
		git archive --format=tar "$rev"
	else
		while IFS= read -r -d '' f; do
			if [ -e "$f" ] || [ -L "$f" ]; then
				printf '%s\0' "$f"
			fi
		done < <(git ls-files -z) | tar -C "$repo_root" --null -T - -cf -
	fi
}

host_os=$(uname -s)

case "$host_os" in
Darwin)
	limactl_bin=$(command -v limactl 2>/dev/null || true)
	if [ -z "$limactl_bin" ] || [ ! -x "$limactl_bin" ]; then
		echo "missing required tool: limactl" >&2
		echo "Install Lima on macOS and run 'mise run setup-linux' while online before running 'mise run test-linux'." >&2
		echo "Missing Linux coverage never counts as a pass." >&2
		exit 1
	fi

	vm_status=$(limactl list --format '{{.Name}} {{.Status}}' 2>/dev/null | awk -v name="$instance" '$1 == name { print $2; exit }' || true)
	if [ -z "$vm_status" ]; then
		echo "Lima instance '$instance' is not provisioned; run 'mise run setup-linux' while online." >&2
		exit 1
	fi
	if [ "$vm_status" != Running ]; then
		limactl start --tty=false "$instance"
	fi

	inner_args=(--rev "$rev")
	if [ -n "$selector" ]; then
		inner_args+=(--selector "$selector")
	fi
	if [ "$race_mode" -eq 1 ]; then
		inner_args+=(--race)
	fi

	# shellcheck disable=SC2016
	stream_snapshot | limactl shell "$instance" -- bash -euo pipefail -c '
		state_dir=${1:-"$HOME/.local/share/evalspan-linux"}
		shift
		work=$(mktemp -d)
		trap '\''rm -rf "$work"'\'' EXIT
		tar -C "$work" -xf -
		"$work/tools/ci/linux-run-inner.sh" --repo "$work" --state-dir "$state_dir" "$@"
	' _ "${EVALSPAN_LINUX_STATE_DIR:-}" "${inner_args[@]}"
	;;

Linux)
	state_dir=${EVALSPAN_LINUX_STATE_DIR:-"${XDG_DATA_HOME:-$HOME/.local/share}/evalspan-linux"}
	inner_args=(--state-dir "$state_dir" --rev "$rev")
	if [ -n "$selector" ]; then
		inner_args+=(--selector "$selector")
	fi
	if [ "$race_mode" -eq 1 ]; then
		inner_args+=(--race)
	fi

	if [ "$use_archive" -eq 1 ] && [ -n "$rev_arg" ]; then
		work=$(mktemp -d)
		trap 'rm -rf "$work"' EXIT
		git archive --format=tar "$rev" | tar -C "$work" -xf -
		"$work/tools/ci/linux-run-inner.sh" --repo "$work" "${inner_args[@]}"
	else
		"$repo_root/tools/ci/linux-run-inner.sh" --repo "$repo_root" "${inner_args[@]}"
	fi
	;;

*)
	echo "unsupported host OS: $host_os (supported: macOS with Lima, or native Linux)" >&2
	exit 1
	;;
esac
