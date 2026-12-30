#!/bin/bash
set -euo pipefail
unset CDPATH

script_dir=$(cd "$(dirname "$0")" && pwd -P)
# shellcheck source=linux-lib.sh
. "$script_dir/linux-lib.sh"

repo_dir=""
state_dir=""
go_version=""
node_version=""

while [ "$#" -gt 0 ]; do
	case "$1" in
	--repo)
		repo_dir=${2:?missing value for --repo}
		shift 2
		;;
	--state-dir)
		state_dir=${2:?missing value for --state-dir}
		shift 2
		;;
	--go-version)
		go_version=${2:?missing value for --go-version}
		shift 2
		;;
	--node-version)
		node_version=${2:?missing value for --node-version}
		shift 2
		;;
	*)
		echo "usage: linux-provision-inner.sh --repo DIR --state-dir DIR --go-version VER --node-version VER" >&2
		exit 2
		;;
	esac
done

if [ -z "$repo_dir" ] || [ -z "$state_dir" ] || [ -z "$go_version" ] || [ -z "$node_version" ]; then
	echo "usage: linux-provision-inner.sh --repo DIR --state-dir DIR --go-version VER --node-version VER" >&2
	exit 2
fi

if [ "$(uname -s)" != Linux ]; then
	echo "linux-provision-inner.sh must run on Linux (got $(uname -s))" >&2
	exit 1
fi

host_arch=$(uname -m)
go_arch=$(linux_go_arch "$host_arch")
node_arch=$(linux_node_arch "$host_arch")

mkdir -p "$state_dir"

sudo apt-get update -y
sudo apt-get install -y --no-install-recommends ca-certificates curl git gcc libc6-dev python3 xz-utils
"$repo_dir/tools/ci/linux-sandbox.sh"

install_tarball() {
	local label=$1
	local url=$2
	local tar_flags=$3
	local extracted_subdir=$4
	local dest=$5
	local tmp
	tmp=$(mktemp -d)
	trap 'rm -rf "$tmp"' RETURN
	curl -fsSL "$url" -o "$tmp/archive"
	tar -C "$tmp" "$tar_flags" "$tmp/archive"
	rm -rf "${dest}.new"
	mv "$tmp/$extracted_subdir" "${dest}.new"
	linux_swap_dir "${dest}.new" "$dest"
	echo "Installed $label into $dest"
}

if [ -x "$state_dir/go/bin/go" ] && [ "$("$state_dir/go/bin/go" env GOVERSION 2>/dev/null || true)" = "go${go_version}" ]; then
	echo "Verified Go $go_version in $state_dir/go"
else
	install_tarball \
		"Go $go_version" \
		"https://go.dev/dl/go${go_version}.linux-${go_arch}.tar.gz" \
		-xzf \
		go \
		"$state_dir/go"
fi

if [ -x "$state_dir/node/bin/node" ] && [ "$("$state_dir/node/bin/node" --version 2>/dev/null || true)" = "v${node_version}" ]; then
	echo "Verified Node $node_version in $state_dir/node"
else
	install_tarball \
		"Node $node_version" \
		"https://nodejs.org/dist/v${node_version}/node-v${node_version}-linux-${node_arch}.tar.xz" \
		-xJf \
		"node-v${node_version}-linux-${node_arch}" \
		"$state_dir/node"
fi

export PATH="$state_dir/go/bin:$state_dir/node/bin:$PATH"
export GOMODCACHE="$state_dir/gomodcache"
export GOCACHE="$state_dir/gocache"
export GOTOOLCHAIN=local
mkdir -p "$GOMODCACHE" "$GOCACHE"

if [ -d "$state_dir/harnesses" ] && "$repo_dir/tools/ci/harnesses.sh" --verify "$state_dir/harnesses"; then
	true
else
	rm -rf "$state_dir/harnesses.new"
	"$repo_dir/tools/ci/harnesses.sh" "$state_dir/harnesses.new"
	linux_swap_dir "$state_dir/harnesses.new" "$state_dir/harnesses"
fi

(cd "$repo_dir" && go mod download)
linux_verify_prereqs "$repo_dir" "$repo_dir" "$state_dir" 1
echo "Provisioned Ubuntu Linux sandbox runner in $state_dir (linux/$go_arch)"
