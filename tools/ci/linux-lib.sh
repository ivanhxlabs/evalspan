# shellcheck shell=bash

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
	awk '
	BEGIN { in_tools = 0; saw_tools = 0; count = 0; err = 0 }
	{
		line = $0
		sub(/^[[:space:]]+/, "", line)
		sub(/[[:space:]]+$/, "", line)
		if (line == "") next
		if (line ~ /^\[[^]]+\]([[:space:]]*#.*)?$/) {
			header = line
			sub(/[[:space:]]*#.*$/, "", header)
			if (header == "[tools]") {
				saw_tools++
				if (saw_tools > 1) {
					print "duplicate [tools] section in mise.toml" > "/dev/stderr"
					err = 1
				}
				in_tools = 1
			} else {
				in_tools = 0
			}
			next
		}
		if (!in_tools) next
		eq = index(line, "=")
		if (eq == 0) next
		key = substr(line, 1, eq - 1)
		sub(/[[:space:]]+$/, "", key)
		val = substr(line, eq + 1)
		sub(/^[[:space:]]+/, "", val)
		if (key == "node") {
			count++
			if (count > 1) {
				print "duplicate mise.toml [tools] entry for node" > "/dev/stderr"
				err = 1
			}
			if (val ~ /^"[0-9]+\.[0-9]+\.[0-9]+"([[:space:]]*#.*)?$/) {
				split(val, parts, /"/)
				found = parts[2]
			} else {
				print "invalid mise.toml [tools] value for node: " val > "/dev/stderr"
				err = 1
			}
		}
	}
	END {
		if (err || count != 1) exit 1
		print found
	}
	' "$1/mise.toml"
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
	limactl list --format '{{.Name}} {{.Status}}' 2>/dev/null | awk -v name="$instance" '$1 == name { print $2; exit }' || true
}

linux_default_state_dir() {
	printf '%s\n' "${EVALSPAN_LINUX_STATE_DIR:-"${XDG_DATA_HOME:-$HOME/.local/share}/evalspan-linux"}"
}

linux_print_os_coverage_note() {
	if [ -r /etc/os-release ]; then
		local os_id os_ver
		os_id=$(awk -F= '$1 == "ID" { gsub(/^"|"$/, "", $2); print $2; exit }' /etc/os-release)
		os_ver=$(awk -F= '$1 == "VERSION_ID" { gsub(/^"|"$/, "", $2); print $2; exit }' /etc/os-release)
		if [ "$os_id" != ubuntu ] || [ "$os_ver" != 24.04 ]; then
			echo "linux-runner: distro-note=detected ${os_id:-unknown} ${os_ver:-unknown} (CI runs Ubuntu 24.04; AppArmor/bwrap behavior may differ)"
		fi
	fi
}

linux_verify_prereqs() {
	local repo_dir=$1
	local runner_dir=$2
	local state_dir=$3
	local require_harnesses=${4:-1}

	if [ "$(uname -s)" != Linux ]; then
		echo "Linux prerequisites must be verified on Linux (got $(uname -s))" >&2
		return 1
	fi

	if [ ! -x /bin/zsh ] && [ ! -x /usr/bin/zsh ]; then
		echo "missing required tool: zsh (run 'tools/ci/linux-sandbox.sh' or 'mise run setup-linux' while online)" >&2
		return 1
	fi

	local req
	for req in bwrap socat go node git python3; do
		if ! command -v "$req" >/dev/null 2>&1; then
			echo "missing required tool: $req (run 'mise run setup-linux' while online)" >&2
			return 1
		fi
	done

	local go_mod_ver go_got_ver
	go_mod_ver=$(linux_read_go_version "$repo_dir")
	go_got_ver=$(go env GOVERSION)
	if [ -z "$go_mod_ver" ] || [ "$go_got_ver" != "go${go_mod_ver}" ]; then
		echo "Go version mismatch: got '$go_got_ver', want 'go${go_mod_ver}' (run 'mise run setup-linux' while online)" >&2
		return 1
	fi

	if [ -f "$repo_dir/mise.toml" ]; then
		local node_ver node_major_want node_got node_major_got
		node_ver=$(linux_read_mise_node_version "$repo_dir")
		node_major_want=${node_ver%%.*}
		node_got=$(node --version)
		node_major_got=${node_got#v}
		node_major_got=${node_major_got%%.*}
		if [ "$node_major_got" != "$node_major_want" ]; then
			echo "unexpected Node major version: got '$node_got', want 'v${node_major_want}.x' (run 'mise run setup-linux' while online)" >&2
			return 1
		fi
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
