#!/bin/bash
set -euo pipefail
unset CDPATH

script_dir=$(cd "$(dirname "$0")" && pwd -P)
repo_root=$(cd "$script_dir/../.." && pwd -P)
# shellcheck source=linux-lib.sh
. "$script_dir/linux-lib.sh"

verify_only=0
instance=${EVALSPAN_LIMA_INSTANCE:-evalspan-ubuntu-2404}

while [ "$#" -gt 0 ]; do
	case "$1" in
	--verify-only)
		verify_only=1
		shift
		;;
	--instance)
		instance=${2:?missing value for --instance}
		shift 2
		;;
	-h|--help)
		echo "usage: tools/ci/setup-linux.sh [--verify-only] [--instance NAME]"
		exit 0
		;;
	*)
		echo "usage: tools/ci/setup-linux.sh [--verify-only] [--instance NAME]" >&2
		exit 2
		;;
	esac
done

go_version=$(linux_read_go_version "$repo_root")
node_version=$(linux_read_mise_node_version "$repo_root")
if [ -z "$go_version" ] || [ -z "$node_version" ]; then
	echo "failed to read pinned Go ($go_version) or Node ($node_version) version from go.mod and mise.toml" >&2
	exit 1
fi

host_os=$(uname -s)
host_arch=$(uname -m)

case "$host_os" in
Darwin)
	lima_arch=$(linux_lima_arch "$host_arch")
	go_arch=$(linux_go_arch "$host_arch")
	linux_require_limactl

	template="$repo_root/tools/ci/lima-ubuntu-24.04.yaml"
	if [ ! -f "$template" ] || [ ! -r "$template" ]; then
		echo "missing Lima template: $template" >&2
		exit 1
	fi

	echo "setup-linux: host=darwin/$go_arch target=linux/$go_arch instance=$instance"
	if [ "$go_arch" = arm64 ]; then
		echo "setup-linux: note: local VM provides linux/arm64 coverage (CI PR runner is linux/amd64)"
	fi

	vm_status=$(linux_lima_status "$instance")

	if [ "$verify_only" -eq 1 ]; then
		if [ "$vm_status" != Running ]; then
			echo "Lima instance '$instance' is not running (status: ${vm_status:-absent}); run 'mise run setup-linux' while online." >&2
			exit 1
		fi
		# shellcheck disable=SC2016
		COPYFILE_DISABLE=1 tar -C "$repo_root" -cf - \
			go.mod \
			go.sum \
			mise.toml \
			tools/ci/linux-lib.sh \
			tools/ci/harnesses.sh \
			tools/ci/harness-versions.env |
			limactl shell "$instance" -- bash --noprofile --norc -euo pipefail -c '
				state_dir=${1:-"${XDG_DATA_HOME:-$HOME/.local/share}/evalspan-linux"}
				inst=$2
				arch=$3
				tmp=$(mktemp -d)
				trap '\''rm -rf "$tmp"'\'' EXIT
				tar --warning=no-unknown-keyword -C "$tmp" -xf -
				export PATH="$state_dir/go/bin:$state_dir/node/bin:$PATH"
				export GOMODCACHE="$state_dir/gomodcache"
				export GOCACHE="$state_dir/gocache"
				. "$tmp/tools/ci/linux-lib.sh"
				linux_print_os_coverage_note
				linux_verify_prereqs "$tmp" "$tmp" "$state_dir" 1
				echo "Verified Lima instance $inst (linux/$arch)"
			' _ "${EVALSPAN_LINUX_STATE_DIR:-}" "$instance" "$go_arch"
		exit 0
	fi

	if [ -z "$vm_status" ]; then
		limactl start --name="$instance" --tty=false --arch="$lima_arch" "$template"
	elif [ "$vm_status" != Running ]; then
		limactl start --tty=false "$instance"
	fi

	# shellcheck disable=SC2016
	COPYFILE_DISABLE=1 tar -C "$repo_root" -cf - \
		go.mod \
		go.sum \
		mise.toml \
		tools/ci/linux-lib.sh \
		tools/ci/linux-sandbox.sh \
		tools/ci/harnesses.sh \
		tools/ci/harness-versions.env \
		tools/ci/pi/package.json \
		tools/ci/pi/package-lock.json \
		tools/ci/linux-provision-inner.sh |
		limactl shell "$instance" -- bash --noprofile --norc -euo pipefail -c '
			state_dir=${1:-"${XDG_DATA_HOME:-$HOME/.local/share}/evalspan-linux"}
			go_ver=$2
			node_ver=$3
			tmp=$(mktemp -d)
			trap '\''rm -rf "$tmp"'\'' EXIT
			tar --warning=no-unknown-keyword -C "$tmp" -xf -
			"$tmp/tools/ci/linux-provision-inner.sh" \
				--repo "$tmp" \
				--state-dir "$state_dir" \
				--go-version "$go_ver" \
				--node-version "$node_ver"
		' _ "${EVALSPAN_LINUX_STATE_DIR:-}" "$go_version" "$node_version"
	;;

Linux)
	go_arch=$(linux_go_arch "$host_arch")
	state_dir=$(linux_default_state_dir)
	echo "setup-linux: host=linux/$go_arch mode=native state_dir=$state_dir"
	if [ "$go_arch" = arm64 ]; then
		echo "setup-linux: note: native Linux host provides linux/arm64 coverage (CI PR runner is linux/amd64)"
	fi
	linux_print_os_coverage_note

	if [ "$verify_only" -eq 1 ]; then
		linux_verify_prereqs "$repo_root" "$repo_root" "$state_dir" 1
		echo "Verified native Linux sandbox prerequisites in $state_dir (linux/$go_arch)"
		exit 0
	fi

	if ! command -v npm >/dev/null 2>&1; then
		echo "missing required tool: npm (run 'mise install' while online)" >&2
		exit 1
	fi

	linux_verify_prereqs "$repo_root" "$repo_root" "$state_dir" 0

	mkdir -p "$state_dir"
	if [ -d "$state_dir/harnesses" ] && "$repo_root/tools/ci/harnesses.sh" --verify "$state_dir/harnesses"; then
		true
	else
		rm -rf "$state_dir/harnesses.new"
		"$repo_root/tools/ci/harnesses.sh" "$state_dir/harnesses.new"
		linux_swap_dir "$state_dir/harnesses.new" "$state_dir/harnesses"
	fi

	(cd "$repo_root" && go mod download)
	linux_verify_prereqs "$repo_root" "$repo_root" "$state_dir" 1
	echo "Verified native Linux sandbox prerequisites in $state_dir (linux/$go_arch)"
	;;

*)
	echo "unsupported host OS: $host_os (supported: macOS with Lima, or native Linux)" >&2
	exit 1
	;;
esac
