#!/bin/sh
set -eu
unset CDPATH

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

npm_with_retries() {
	attempt=1
	max_attempts=3
	while :; do
		rc=0
		npm "$@" 2>"$dir/npm.err" || rc=$?
		cat "$dir/npm.err" >&2
		if [ "$rc" -ne 0 ]; then
			grep -Eq '^npm (error|ERR!) code (ETARGET|E404|E408|E429|E5[0-9]{2}|EAI_AGAIN|ECONNRESET|ECONNREFUSED|ETIMEDOUT|ESOCKETTIMEDOUT|ENETUNREACH|ENOTFOUND)$' \
				"$dir/npm.err" || return "$rc"
		elif [ "$1" = install ] && [ ! -e "$dir/$codex" ]; then
			echo "missing_codex_binary: $platform" >&2
			rc=1
		fi
		rm "$dir/npm.err"
		if [ "$rc" -eq 0 ]; then
			return 0
		fi
		if [ "$attempt" -eq "$max_attempts" ]; then
			echo "npm $1 failed after $max_attempts attempts (exit $rc)" >&2
			return "$rc"
		fi
		if [ "$1" = install ]; then
			rm -rf "${dir:?}/native/node_modules"
		fi
		delay=$((attempt * 5))
		echo "npm $1 failed on attempt $attempt/$max_attempts (exit $rc); retrying in ${delay}s" >&2
		sleep "$delay"
		attempt=$((attempt + 1))
	done
}

for input in package.json package-lock.json; do
	if [ ! -f "$script_dir/pi/$input" ]; then
		echo "missing_pi_input: $input in $script_dir/pi" >&2
		exit 1
	fi
done

mkdir "$dir"
dir=$(cd "$dir" && pwd -P)
mkdir "$dir/bin" "$dir/pi" "$dir/native"
cp "$script_dir/pi/package.json" "$script_dir/pi/package-lock.json" "$dir/pi/"
codex="native/node_modules/@openai/codex-$platform/vendor/$triple/bin/codex"

npm_with_retries ci --prefix "$dir/pi" --ignore-scripts --no-audit --no-fund
npm_with_retries install --prefix "$dir/native" --no-save --ignore-scripts --no-audit --no-fund \
	"@anthropic-ai/claude-code-$platform@$CLAUDE_CODE_VERSION" \
	"@openai/codex@$CODEX_VERSION"

ln -s "../native/node_modules/@anthropic-ai/claude-code-$platform/claude" "$dir/bin/claude"
ln -s "../pi/node_modules/.bin/pi" "$dir/bin/pi"
ln -s "../$codex" "$dir/bin/codex"

verify_harnesses "$dir"
echo "Installed Claude Code $CLAUDE_CODE_VERSION, Pi $PI_VERSION and Codex CLI $CODEX_VERSION into $dir/bin"
