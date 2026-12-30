#!/bin/sh
set -eu

verify_only=0
case "${1:-}" in
--verify)
	verify_only=1
	shift
	;;
esac

if [ "$#" -ne 1 ] || [ -z "$1" ]; then
	echo "usage: tools/ci/harnesses.sh [--verify] DIR" >&2
	exit 2
fi
dir=$1
case "$dir" in
-*)
	echo "usage: tools/ci/harnesses.sh [--verify] DIR" >&2
	exit 2
	;;
esac

script_dir=$(cd "$(dirname "$0")" && pwd -P)
# shellcheck source=harness-versions.env
. "$script_dir/harness-versions.env"

verify_version() {
	bin=$1
	want=$2
	if [ ! -x "$bin" ]; then
		echo "missing or non-executable harness binary: $bin" >&2
		return 1
	fi
	got=$("$bin" --version) || {
		echo "failed to run $bin --version" >&2
		return 1
	}
	if [ "$got" != "$want" ]; then
		echo "unexpected version for $bin: got '$got', want '$want'" >&2
		return 1
	fi
}

verify_harnesses() {
	target=$1
	verify_version "$target/bin/claude" "$CLAUDE_CODE_VERSION (Claude Code)"
	verify_version "$target/bin/pi" "$PI_VERSION"
	verify_version "$target/bin/codex" "codex-cli $CODEX_VERSION"
}

if [ "$verify_only" -eq 1 ]; then
	if [ ! -d "$dir" ]; then
		echo "missing harness directory: $dir" >&2
		exit 1
	fi
	dir=$(cd "$dir" && pwd -P)
	verify_harnesses "$dir"
	echo "Verified Claude Code $CLAUDE_CODE_VERSION, Pi $PI_VERSION and Codex CLI $CODEX_VERSION in $dir/bin"
	exit 0
fi

case "$(uname -s)-$(uname -m)" in
Darwin-arm64) platform=darwin-arm64 triple=aarch64-apple-darwin ;;
Darwin-x86_64) platform=darwin-x64 triple=x86_64-apple-darwin ;;
Linux-aarch64) platform=linux-arm64 triple=aarch64-unknown-linux-musl ;;
Linux-x86_64) platform=linux-x64 triple=x86_64-unknown-linux-musl ;;
*) echo "no pinned harness build for $(uname -s) $(uname -m)" >&2; exit 1 ;;
esac

run_with_retries() {
	label=$1
	shift
	attempt=1
	max_attempts=3
	while [ "$attempt" -le "$max_attempts" ]; do
		rc=0
		"$@" || rc=$?
		if [ "$rc" -eq 0 ]; then
			return 0
		fi
		if [ "$attempt" -eq "$max_attempts" ]; then
			echo "$label failed after $max_attempts attempts (exit $rc)" >&2
			return "$rc"
		fi
		delay=$((attempt * 5))
		echo "$label failed on attempt $attempt/$max_attempts (exit $rc); retrying in ${delay}s" >&2
		sleep "$delay"
		attempt=$((attempt + 1))
	done
}

install_pi() {
	rm -rf "${dir:?}/pi" &&
		mkdir -p "$dir/pi" &&
		cp "$script_dir/pi/package.json" "$script_dir/pi/package-lock.json" "$dir/pi/" &&
		npm ci --prefix "$dir/pi" --ignore-scripts --no-audit --no-fund
}

install_native() {
	rm -rf "${dir:?}/native" &&
		mkdir -p "$dir/native" &&
		npm install --prefix "$dir/native" --no-save --ignore-scripts --no-audit --no-fund \
			"@anthropic-ai/claude-code-$platform@$CLAUDE_CODE_VERSION" \
			"@openai/codex@$CODEX_VERSION"
}

if [ ! -f "$script_dir/pi/package.json" ] || [ ! -f "$script_dir/pi/package-lock.json" ]; then
	echo "missing Pi manifest or lockfile in $script_dir/pi" >&2
	exit 1
fi

mkdir -p "$dir"
dir=$(cd "$dir" && pwd -P)
rm -rf "${dir:?}/bin" "${dir:?}/pi" "${dir:?}/native" "${dir:?}/npm"
mkdir -p "$dir/bin"

run_with_retries "Pi npm ci" install_pi
run_with_retries "Native harness npm install" install_native

ln -sf "../native/node_modules/@anthropic-ai/claude-code-$platform/claude" "$dir/bin/claude"
ln -sf "../pi/node_modules/.bin/pi" "$dir/bin/pi"
ln -sf "../native/node_modules/@openai/codex-$platform/vendor/$triple/bin/codex" "$dir/bin/codex"

verify_harnesses "$dir"
echo "Installed Claude Code $CLAUDE_CODE_VERSION, Pi $PI_VERSION and Codex CLI $CODEX_VERSION into $dir/bin"
