#!/bin/sh
set -eu

repo_root=$(cd "$(dirname "$0")/../.." && pwd -P)
cd "$repo_root"

export GOFLAGS=-mod=readonly GOWORK=off GOTOOLCHAIN=local
export GOPROXY=off GONOPROXY=none GOSUMDB=off
if ! go list -deps -test ./... >/dev/null; then
	echo 'Cannot load Go packages offline. For missing modules, restore GOMODCACHE or run go mod download while online.' >&2
	exit 1
fi

echo 'tools/ci/lint.sh'
tools/ci/lint.sh
echo 'golangci-lint run ./...'
golangci-lint run ./...

focus=tools/ci/race-tests.txt
if [ ! -f "$focus" ]; then
	echo "missing race test selection: $focus" >&2
	exit 1
fi
pattern=$(grep -v '^[[:space:]]*$' "$focus" | paste -sd '|' - || true)
if [ -z "$pattern" ]; then
	echo 'empty race selection' >&2
	exit 1
fi

if [ ! -x /bin/zsh ] && [ ! -x /usr/bin/zsh ]; then
	echo 'offline Claude Code, Pi and Codex CLI tests need zsh' >&2
	exit 1
fi

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

mkdir -p "$tmp/bin"
echo 'go build -race ./cmd/...'
CGO_ENABLED=1 go build -race -o "$tmp/bin/" ./cmd/...

export EVALSPAN_BIN="$tmp/bin/evalspan"
export EVALSPAN_SCRIPTED_ADAPTER="$tmp/bin/scripted-adapter"
export EVALSPAN_FAKE_MODEL="$tmp/bin/fake-model"

for exe in "$EVALSPAN_BIN" "$EVALSPAN_SCRIPTED_ADAPTER" "$EVALSPAN_FAKE_MODEL"; do
	if [ ! -x "$exe" ]; then
		echo "missing executable: $exe" >&2
		exit 1
	fi
	if ! go version -m "$exe" | grep -q 'build[[:space:]]*-race=true$'; then
		echo "not built with -race: $exe" >&2
		exit 1
	fi
done

has_cmd() {
	p=$(command -v "$1" 2>/dev/null || true)
	[ -n "$p" ] && [ -f "$p" ] && [ -x "$p" ]
}

allow_skips=""
if [ -z "${EVALSPAN_CLAUDE_BIN:-}" ] && ! has_cmd claude; then
	allow_skips="${allow_skips}${allow_skips:+,}claude"
fi
if [ -z "${EVALSPAN_CODEX_BIN:-}" ] && ! has_cmd codex; then
	allow_skips="${allow_skips}${allow_skips:+,}codex"
fi
if [ -z "${EVALSPAN_PI_BIN:-}" ]; then
	if ! has_cmd pi || ! has_cmd node; then
		allow_skips="${allow_skips}${allow_skips:+,}pi"
	fi
fi

events="$tmp/events.json"
echo "go test -count=1 -json -race -timeout=15m -run ^($pattern)$ ./..."
if ! CGO_ENABLED=1 go test -count=1 -json -race -timeout=15m -run "^($pattern)$" ./... >"$events"; then
	go run ./tools/racecheck --dump-output "$events" >&2
	exit 1
fi
go run ./tools/racecheck --focus "$focus" --allow-absent "$allow_skips" "$events"
