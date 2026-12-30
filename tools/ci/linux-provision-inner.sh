#!/bin/bash
set -euo pipefail
unset CDPATH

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

case "$(uname -m)" in
aarch64|arm64)
	go_arch=arm64
	node_arch=arm64
	;;
x86_64)
	go_arch=amd64
	node_arch=x64
	;;
*)
	echo "unsupported Linux architecture: $(uname -m)" >&2
	exit 1
	;;
esac

mkdir -p "$state_dir"

sudo apt-get update -y
sudo apt-get install -y --no-install-recommends ca-certificates curl git gcc libc6-dev python3 xz-utils
"$repo_dir/tools/ci/linux-sandbox.sh"

install_go() {
	local want="go${go_version}"
	if [ -x "$state_dir/go/bin/go" ] && [ "$("$state_dir/go/bin/go" env GOVERSION 2>/dev/null || true)" = "$want" ]; then
		echo "Verified Go $go_version in $state_dir/go"
		return 0
	fi
	local tmp
	tmp=$(mktemp -d)
	trap 'rm -rf "$tmp"' RETURN
	local tarball="go${go_version}.linux-${go_arch}.tar.gz"
	curl -fsSL "https://go.dev/dl/${tarball}" -o "$tmp/$tarball"
	tar -C "$tmp" -xzf "$tmp/$tarball"
	rm -rf "$state_dir/go.new" "$state_dir/go.old"
	mv "$tmp/go" "$state_dir/go.new"
	if [ -d "$state_dir/go" ]; then
		mv "$state_dir/go" "$state_dir/go.old"
	fi
	mv "$state_dir/go.new" "$state_dir/go"
	rm -rf "$state_dir/go.old"
	echo "Installed Go $go_version into $state_dir/go"
}

install_node() {
	local want="v${node_version}"
	if [ -x "$state_dir/node/bin/node" ] && [ "$("$state_dir/node/bin/node" --version 2>/dev/null || true)" = "$want" ]; then
		echo "Verified Node $node_version in $state_dir/node"
		return 0
	fi
	local tmp
	tmp=$(mktemp -d)
	trap 'rm -rf "$tmp"' RETURN
	local base="node-v${node_version}-linux-${node_arch}"
	local tarball="${base}.tar.xz"
	curl -fsSL "https://nodejs.org/dist/v${node_version}/${tarball}" -o "$tmp/$tarball"
	tar -C "$tmp" -xJf "$tmp/$tarball"
	rm -rf "$state_dir/node.new" "$state_dir/node.old"
	mv "$tmp/$base" "$state_dir/node.new"
	if [ -d "$state_dir/node" ]; then
		mv "$state_dir/node" "$state_dir/node.old"
	fi
	mv "$state_dir/node.new" "$state_dir/node"
	rm -rf "$state_dir/node.old"
	echo "Installed Node $node_version into $state_dir/node"
}

install_go
install_node

export PATH="$state_dir/go/bin:$state_dir/node/bin:$PATH"
export GOMODCACHE="$state_dir/gomodcache"
export GOCACHE="$state_dir/gocache"
export GOTOOLCHAIN=local
mkdir -p "$GOMODCACHE" "$GOCACHE"

if [ -d "$state_dir/harnesses" ] && "$repo_dir/tools/ci/harnesses.sh" --verify "$state_dir/harnesses"; then
	true
else
	rm -rf "$state_dir/harnesses.new" "$state_dir/harnesses.old"
	"$repo_dir/tools/ci/harnesses.sh" "$state_dir/harnesses.new"
	if [ -d "$state_dir/harnesses" ]; then
		mv "$state_dir/harnesses" "$state_dir/harnesses.old"
	fi
	mv "$state_dir/harnesses.new" "$state_dir/harnesses"
	rm -rf "$state_dir/harnesses.old"
fi

(cd "$repo_dir" && go mod download)
bwrap --unshare-all --die-with-parent --ro-bind / / true
echo "Provisioned Ubuntu Linux sandbox runner in $state_dir (linux/$go_arch)"
