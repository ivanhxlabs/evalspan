#!/bin/sh
set -eu
dir=${1:?usage: tools/ci/harnesses.sh DIR}
. "$(dirname "$0")/harness-versions.env"
mkdir -p "$dir/bin" "$dir/npm"
dir=$(cd "$dir" && pwd -P)
case "$(uname -s)-$(uname -m)" in
Darwin-arm64) platform=darwin-arm64 triple=aarch64-apple-darwin ;;
Darwin-x86_64) platform=darwin-x64 triple=x86_64-apple-darwin ;;
Linux-aarch64) platform=linux-arm64 triple=aarch64-unknown-linux-musl ;;
Linux-x86_64) platform=linux-x64 triple=x86_64-unknown-linux-musl ;;
*) echo "no pinned harness build for $(uname -s) $(uname -m)" >&2; exit 1 ;;
esac
npm install --prefix "$dir/npm" --no-save --ignore-scripts --no-audit --no-fund \
	"@anthropic-ai/claude-code-$platform@$CLAUDE_CODE_VERSION" \
	"@earendil-works/pi-coding-agent@$PI_VERSION" \
	"@openai/codex@$CODEX_VERSION"
ln -sf "$dir/npm/node_modules/@anthropic-ai/claude-code-$platform/claude" "$dir/bin/claude"
ln -sf "$dir/npm/node_modules/.bin/pi" "$dir/bin/pi"
ln -sf "$dir/npm/node_modules/@openai/codex-$platform/vendor/$triple/bin/codex" "$dir/bin/codex"
"$dir/bin/claude" --version | grep -qx "$CLAUDE_CODE_VERSION (Claude Code)"
"$dir/bin/pi" --version | grep -qx "$PI_VERSION"
"$dir/bin/codex" --version | grep -qx "codex-cli $CODEX_VERSION"
echo "Installed Claude Code $CLAUDE_CODE_VERSION, Pi $PI_VERSION and Codex CLI $CODEX_VERSION into $dir/bin"
