# shellcheck shell=bash

repo_root=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd -P)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

real_testcheck="$tmp/testcheck-bin"
(cd "$repo_root" && go build -o "$real_testcheck" ./tools/ci/testcheck)

run_testcheck() {
	"$real_testcheck" "$@" >"$tmp/out" 2>"$tmp/err"
}

expect_pass() {
	local label=$1
	shift
	if ! run_testcheck "$@"; then
		printf 'expected pass (%s), got failure:\nstdout:\n%s\nstderr:\n%s\n' "$label" "$(cat "$tmp/out")" "$(cat "$tmp/err")" >&2
		exit 1
	fi
}

expect_fail() {
	local label=$1 want=$2 status=0
	shift 2
	run_testcheck "$@" || status=$?
	if [ "$status" -ne 1 ] || ! LC_ALL=C grep -aFq -- "$want" "$tmp/err"; then
		printf 'expected failure (%s) mentioning %q, got status %s:\nstdout:\n%s\nstderr:\n%s\n' "$label" "$want" "$status" "$(cat "$tmp/out")" "$(cat "$tmp/err")" >&2
		exit 1
	fi
}
