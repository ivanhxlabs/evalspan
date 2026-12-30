#!/bin/sh
set -eu

script_dir=$(cd "$(dirname "$0")" && pwd -P)
repo_root=$(cd "$script_dir/../.." && pwd -P)
# shellcheck source=test-lib.sh
. "$script_dir/test-lib.sh"

cd "$repo_root"

export GOFLAGS=-mod=readonly GOWORK=off GOTOOLCHAIN=local
export GOPROXY=off GONOPROXY=none GOSUMDB=off
if ! go list -deps -test ./... >/dev/null; then
	echo 'Cannot load Go packages offline. For missing modules, restore GOMODCACHE or run go mod download while online.' >&2
	exit 1
fi

echo 'tools/ci/lint.sh'
tools/ci/lint.sh
echo 'tools/ci/private-paths.sh'
tools/ci/private-paths.sh
echo 'tools/ci/shellcheck.sh'
tools/ci/shellcheck.sh
echo 'tools/ci/markdownlint.sh'
tools/ci/markdownlint.sh
echo 'golangci-lint run ./...'
golangci-lint run ./...

focus=tools/ci/race-tests.txt
ci_focus_pattern "$focus" >/dev/null
ci_require_zsh

ci_init_tmp
mkdir -p "$ci_tmp_dir/bin"
echo 'go build -race ./cmd/...'
CGO_ENABLED=1 go build -race -o "$ci_tmp_dir/bin/" ./cmd/...

export EVALSPAN_BIN="$ci_tmp_dir/bin/evalspan"
export EVALSPAN_SCRIPTED_ADAPTER="$ci_tmp_dir/bin/scripted-adapter"
export EVALSPAN_FAKE_MODEL="$ci_tmp_dir/bin/fake-model"

ci_require_executables "$EVALSPAN_BIN" "$EVALSPAN_SCRIPTED_ADAPTER" "$EVALSPAN_FAKE_MODEL"
ci_require_race_binaries "$EVALSPAN_BIN" "$EVALSPAN_SCRIPTED_ADAPTER" "$EVALSPAN_FAKE_MODEL"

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

ci_run_go_test local-focused "$focus" "$allow_skips"
