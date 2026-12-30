#!/bin/bash
set -euo pipefail
unset CDPATH

script_dir=$(cd "$(dirname "$0")" && pwd -P)
repo_root=$(cd "$script_dir/../.." && pwd -P)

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

read_mise_node_version() {
	awk '
	BEGIN { in_tools = 0 }
	{
		line = $0
		sub(/^[[:space:]]+/, "", line)
		sub(/[[:space:]]+$/, "", line)
		if (line ~ /^\[[^]]+\]/) {
			in_tools = (line == "[tools]")
			next
		}
		if (!in_tools) next
		if (line ~ /^node[[:space:]]*=[[:space:]]*"[0-9]+\.[0-9]+\.[0-9]+"/) {
			split(line, parts, /"/)
			print parts[2]
			exit 0
		}
	}
	' "$repo_root/mise.toml"
}

go_version=$(sed -n 's/^go //p' "$repo_root/go.mod")
node_version=$(read_mise_node_version)
if [ -z "$go_version" ] || [ -z "$node_version" ]; then
	echo "failed to read pinned Go ($go_version) or Node ($node_version) version from go.mod and mise.toml" >&2
	exit 1
fi

host_os=$(uname -s)
host_arch=$(uname -m)

case "$host_os" in
Darwin)
	case "$host_arch" in
	arm64|aarch64)
		lima_arch=aarch64
		go_arch=arm64
		;;
	x86_64)
		lima_arch=x86_64
		go_arch=amd64
		;;
	*)
		echo "unsupported macOS architecture: $host_arch" >&2
		exit 1
		;;
	esac

	limactl_bin=$(command -v limactl 2>/dev/null || true)
	if [ -z "$limactl_bin" ] || [ ! -x "$limactl_bin" ]; then
		echo "missing required tool: limactl" >&2
		echo "Install Lima on macOS (for example 'brew install lima'), then re-run 'mise run setup-linux' while online." >&2
		echo "If Linux verification is required and Lima cannot be installed, stop and ask a maintainer for an explicit decision before pushing." >&2
		exit 1
	fi

	template="$repo_root/tools/ci/lima-ubuntu-24.04.yaml"
	if [ ! -f "$template" ] || [ ! -r "$template" ]; then
		echo "missing Lima template: $template" >&2
		exit 1
	fi

	echo "setup-linux: host=darwin/$go_arch target=linux/$go_arch instance=$instance"
	if [ "$go_arch" = arm64 ]; then
		echo "setup-linux: note: local VM provides linux/arm64 coverage (CI PR runner is linux/amd64)"
	fi

	vm_status=$(limactl list --format '{{.Name}} {{.Status}}' 2>/dev/null | awk -v name="$instance" '$1 == name { print $2; exit }' || true)

	if [ "$verify_only" -eq 1 ]; then
		if [ "$vm_status" != Running ]; then
			echo "Lima instance '$instance' is not running (status: ${vm_status:-absent}); run 'mise run setup-linux' while online." >&2
			exit 1
		fi
		# shellcheck disable=SC2016
		limactl shell "$instance" -- bash -euo pipefail -c '
			state_dir=${1:-"$HOME/.local/share/evalspan-linux"}
			want_go="go$2"
			inst=$3
			arch=$4
			export PATH="$state_dir/go/bin:$state_dir/node/bin:$PATH"
			bwrap --unshare-all --die-with-parent --ro-bind / / true
			got_go=$(go env GOVERSION)
			if [ "$got_go" != "$want_go" ]; then
				echo "unexpected Go version in VM: got $got_go, want $want_go" >&2
				exit 1
			fi
			test -x "$state_dir/harnesses/bin/claude"
			test -x "$state_dir/harnesses/bin/pi"
			test -x "$state_dir/harnesses/bin/codex"
			echo "Verified Lima instance $inst (linux/$arch, $got_go)"
		' _ "${EVALSPAN_LINUX_STATE_DIR:-}" "$go_version" "$instance" "$go_arch"
		exit 0
	fi

	if [ -z "$vm_status" ]; then
		limactl start --name="$instance" --tty=false --arch="$lima_arch" "$template"
	elif [ "$vm_status" != Running ]; then
		limactl start --tty=false "$instance"
	fi

	# shellcheck disable=SC2016
	tar -C "$repo_root" -cf - \
		go.mod \
		go.sum \
		mise.toml \
		tools/ci/linux-sandbox.sh \
		tools/ci/harnesses.sh \
		tools/ci/harness-versions.env \
		tools/ci/pi/package.json \
		tools/ci/pi/package-lock.json \
		tools/ci/linux-provision-inner.sh |
		limactl shell "$instance" -- bash -euo pipefail -c '
			state_dir=${1:-"$HOME/.local/share/evalspan-linux"}
			go_ver=$2
			node_ver=$3
			tmp=$(mktemp -d)
			trap '\''rm -rf "$tmp"'\'' EXIT
			tar -C "$tmp" -xf -
			"$tmp/tools/ci/linux-provision-inner.sh" \
				--repo "$tmp" \
				--state-dir "$state_dir" \
				--go-version "$go_ver" \
				--node-version "$node_ver"
		' _ "${EVALSPAN_LINUX_STATE_DIR:-}" "$go_version" "$node_version"
	;;

Linux)
	case "$host_arch" in
	aarch64|arm64) go_arch=arm64 ;;
	x86_64) go_arch=amd64 ;;
	*)
		echo "unsupported Linux architecture: $host_arch" >&2
		exit 1
		;;
	esac

	state_dir=${EVALSPAN_LINUX_STATE_DIR:-"${XDG_DATA_HOME:-$HOME/.local/share}/evalspan-linux"}
	echo "setup-linux: host=linux/$go_arch mode=native state_dir=$state_dir"
	if [ "$go_arch" = arm64 ]; then
		echo "setup-linux: note: native Linux host provides linux/arm64 coverage (CI PR runner is linux/amd64)"
	fi

	missing=""
	if [ ! -x /bin/zsh ] && [ ! -x /usr/bin/zsh ]; then
		missing="${missing} zsh"
	fi
	for tool in bwrap socat go node npm git python3; do
		if ! command -v "$tool" >/dev/null 2>&1; then
			missing="${missing} $tool"
		fi
	done
	if [ -n "$missing" ]; then
		echo "missing required Linux prerequisites:$missing" >&2
		echo "Run 'tools/ci/linux-sandbox.sh' for zsh/bubblewrap/socat/AppArmor and 'mise install' for pinned Go/Node." >&2
		exit 1
	fi

	got_go=$(go env GOVERSION)
	if [ "$got_go" != "go${go_version}" ]; then
		echo "unexpected Go version: got $got_go, want go${go_version} (run 'mise install' while online)" >&2
		exit 1
	fi

	node_major_want=${node_version%%.*}
	node_got=$(node --version)
	node_major_got=${node_got#v}
	node_major_got=${node_major_got%%.*}
	if [ "$node_major_got" != "$node_major_want" ]; then
		echo "unexpected Node major version: got $node_got, want v${node_major_want}.x (run 'mise install' while online)" >&2
		exit 1
	fi

	if ! bwrap --unshare-all --die-with-parent --ro-bind / / true; then
		echo "Bubblewrap cannot create a user namespace on this Linux host." >&2
		echo "Run 'tools/ci/linux-sandbox.sh' to install /etc/apparmor.d/bwrap and reload AppArmor." >&2
		exit 1
	fi

	mkdir -p "$state_dir"
	if [ -d "$state_dir/harnesses" ] && "$repo_root/tools/ci/harnesses.sh" --verify "$state_dir/harnesses"; then
		true
	elif [ "$verify_only" -eq 1 ]; then
		echo "missing or mismatched pinned harnesses in $state_dir/harnesses; run 'mise run setup-linux' while online." >&2
		exit 1
	else
		rm -rf "$state_dir/harnesses.new" "$state_dir/harnesses.old"
		"$repo_root/tools/ci/harnesses.sh" "$state_dir/harnesses.new"
		if [ -d "$state_dir/harnesses" ]; then
			mv "$state_dir/harnesses" "$state_dir/harnesses.old"
		fi
		mv "$state_dir/harnesses.new" "$state_dir/harnesses"
		rm -rf "$state_dir/harnesses.old"
	fi

	if [ "$verify_only" -eq 0 ]; then
		(cd "$repo_root" && go mod download)
	fi

	echo "Verified native Linux sandbox prerequisites in $state_dir (linux/$go_arch)"
	;;

*)
	echo "unsupported host OS: $host_os (supported: macOS with Lima, or native Linux)" >&2
	exit 1
	;;
esac
