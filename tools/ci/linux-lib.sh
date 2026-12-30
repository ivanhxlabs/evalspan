# shellcheck shell=bash

# shellcheck source=mise-lib.sh
. "$(dirname "${BASH_SOURCE[0]}")/mise-lib.sh"

linux_go_arch() {
	case "$1" in
	arm64|aarch64) echo arm64 ;;
	x86_64) echo amd64 ;;
	*)
		echo "unsupported architecture: $1" >&2
		return 1
		;;
	esac
}

linux_lima_arch() {
	case "$1" in
	arm64|aarch64) echo aarch64 ;;
	x86_64) echo x86_64 ;;
	*)
		echo "unsupported architecture: $1" >&2
		return 1
		;;
	esac
}

linux_node_arch() {
	case "$1" in
	arm64|aarch64) echo arm64 ;;
	x86_64) echo x64 ;;
	*)
		echo "unsupported architecture: $1" >&2
		return 1
		;;
	esac
}

linux_read_go_version() {
	sed -n 's/^go //p' "$1/go.mod"
}

linux_read_mise_node_version() {
	local version
	version=$(read_mise_tool node "$1/mise.toml") || return "$?"
	require_exact_semver node "$version" || return "$?"
	printf '%s\n' "$version"
}

linux_swap_dir() {
	local src=$1
	local dst=$2
	rm -rf "${dst}.old"
	if [ -d "$dst" ]; then
		mv "$dst" "${dst}.old"
	fi
	mv "$src" "$dst"
	rm -rf "${dst}.old"
}

linux_require_limactl() {
	local limactl_bin
	limactl_bin=$(command -v limactl 2>/dev/null || true)
	if [ -z "$limactl_bin" ] || [ ! -x "$limactl_bin" ]; then
		echo "missing required tool: limactl" >&2
		echo "Install Lima on macOS (for example 'brew install lima') and run 'mise run setup-linux' while online." >&2
		echo "If Linux verification is required and Lima cannot be installed, stop and request an explicit maintainer decision before pushing." >&2
		return 1
	fi
}

linux_lima_status() {
	local instance=$1
	local listing
	listing=$(limactl list --format '{{.Name}} {{.Status}}') || return "$?"
	awk -v name="$instance" '$1 == name { print $2 }' <<<"$listing"
}

linux_default_state_dir() {
	printf '%s\n' "${EVALSPAN_LINUX_STATE_DIR:-"${XDG_DATA_HOME:-$HOME/.local/share}/evalspan-linux"}"
}

linux_check_os() {
	local required=$1 release
	release=$(awk -F= '
		$1 == "ID" || $1 == "VERSION_ID" { gsub(/^"|"$/, "", $2); field[$1] = $2 }
		END { print field["ID"], field["VERSION_ID"] }
	' /etc/os-release)
	if [ "$release" != 'ubuntu 24.04' ]; then
		if [ "$required" -eq 1 ]; then
			echo "Ubuntu 24.04 required; detected '$release' in /etc/os-release" >&2
			return 1
		fi
		echo "linux-runner: distro-note=detected $release (not Ubuntu 24.04 gate coverage)"
	fi
}

linux_provision_harnesses() {
	local repo=$1 state=$2
	mkdir -p "$state"
	if [ ! -d "$state/harnesses" ] || ! "$repo/tools/ci/harnesses.sh" --verify "$state/harnesses"; then
		rm -rf "$state/harnesses.new"
		"$repo/tools/ci/harnesses.sh" "$state/harnesses.new"
		linux_swap_dir "$state/harnesses.new" "$state/harnesses"
	fi
	(cd "$repo" && go mod download)
	linux_verify_prereqs "$repo" "$state"
}

linux_verify_prereqs() {
	local runner_dir=$1
	local state_dir=$2
	local require_harnesses=${3:-1}

	if [ "$(uname -s)" != Linux ]; then
		echo "Linux prerequisites must be verified on Linux (got $(uname -s))" >&2
		return 1
	fi

	if [ ! -x /bin/zsh ] && [ ! -x /usr/bin/zsh ]; then
		echo "missing required tool: zsh (native: run tools/ci/linux-sandbox.sh; Lima: run 'mise run setup-linux')" >&2
		return 1
	fi

	local req install
	for req in bwrap socat go node git python3; do
		if ! command -v "$req" >/dev/null 2>&1; then
			case "$req" in
			bwrap|socat) install=tools/ci/linux-sandbox.sh ;;
			go|node) install="mise install $req" ;;
			git|python3) install="sudo apt-get install $req" ;;
			esac
			echo "missing required tool: $req (native Ubuntu: run '$install'; Lima: run 'mise run setup-linux' while online)" >&2
			return 1
		fi
	done

	local go_mod_ver go_got_ver
	go_mod_ver=$(linux_read_go_version "$runner_dir")
	go_got_ver=$(go env GOVERSION)
	if [ -z "$go_mod_ver" ] || [ "$go_got_ver" != "go${go_mod_ver}" ]; then
		echo "Go version mismatch: got '$go_got_ver', want 'go${go_mod_ver}' (install the pinned Go with 'mise install go' or reprovision Lima)" >&2
		return 1
	fi

	local node_ver node_major_want node_got node_major_got
	node_ver=$(linux_read_mise_node_version "$runner_dir")
	node_major_want=${node_ver%%.*}
	node_got=$(node --version)
	node_major_got=${node_got#v}
	node_major_got=${node_major_got%%.*}
	if [ "$node_major_got" != "$node_major_want" ]; then
		echo "unexpected Node major version: got '$node_got', want 'v${node_major_want}.x' (install the pinned Node with 'mise install node' or reprovision Lima)" >&2
		return 1
	fi

	if [ "$require_harnesses" -eq 1 ]; then
		if ! "$runner_dir/tools/ci/harnesses.sh" --verify "$state_dir/harnesses"; then
			echo "Required offline harnesses are missing or out of date in $state_dir/harnesses." >&2
			echo "Run 'mise run setup-linux' while online; stand-ins and skipped tests never count as passing Linux sandbox coverage." >&2
			return 1
		fi
	fi

	echo "linux-runner: smoke check: bwrap --unshare-all --die-with-parent --ro-bind / / true"
	if ! bwrap --unshare-all --die-with-parent --ro-bind / / true; then
		echo "Bubblewrap failed to create a user namespace on this Linux environment." >&2
		echo "Apply Ubuntu 24.04 AppArmor userns setup via 'tools/ci/linux-sandbox.sh' or 'mise run setup-linux'." >&2
		echo "Stand-ins and skipped tests never count as passing sandbox coverage." >&2
		return 1
	fi
}
