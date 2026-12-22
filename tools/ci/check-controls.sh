#!/bin/bash
set -euo pipefail

repo_root=$(cd "$(dirname "$0")/../.." && pwd -P)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

run_racecheck() {
	(cd "$repo_root" && go run ./tools/racecheck "$@") >"$tmp/out" 2>"$tmp/err"
}

expect_pass() {
	label=$1
	shift
	if ! run_racecheck "$@"; then
		printf 'expected pass (%s), got failure:\nstdout:\n%s\nstderr:\n%s\n' "$label" "$(cat "$tmp/out")" "$(cat "$tmp/err")" >&2
		exit 1
	fi
}

expect_fail() {
	label=$1
	want=$2
	shift 2
	if run_racecheck "$@"; then
		printf 'expected failure (%s), got pass:\nstdout:\n%s\n' "$label" "$(cat "$tmp/out")" >&2
		exit 1
	fi
	if ! LC_ALL=C grep -aFq -- "$want" "$tmp/out" "$tmp/err"; then
		printf 'failure (%s) did not mention %q:\nstdout:\n%s\nstderr:\n%s\n' "$label" "$want" "$(cat "$tmp/out")" "$(cat "$tmp/err")" >&2
		exit 1
	fi
}

emit_event() {
	printf '{"Package":"github.com/ivanhxlabs/evalspan/e2e","Test":%s,"Action":%s,"Output":%s}\n' "$1" "$2" "$3"
}

printf '' >"$tmp/empty-focus"
printf '{"Package":"github.com/ivanhxlabs/evalspan/e2e","Action":"pass"}\n' >"$tmp/empty-events"
expect_fail "empty focus rejected" "empty race selection" --focus "$tmp/empty-focus" "$tmp/empty-events"

printf 'TestAlpha\nTestBeta\n' >"$tmp/focus"
expect_fail "missing tests rejected" "missing race tests" --focus "$tmp/focus" "$tmp/empty-events"

{
	emit_event '"TestAlpha"' '"pass"' '""'
	emit_event '"TestBeta"' '"pass"' '""'
} >"$tmp/all-pass"
expect_pass "all required tests pass" --focus "$tmp/focus" "$tmp/all-pass"
grep -Fq '2 passed, 0 skipped' "$tmp/out"

{
	emit_event '"TestAlpha"' '"pass"' '""'
	emit_event '"TestBeta"' '"output"' '"    claude_helpers_test.go:47: Claude Code isn'\''t installed; tools/ci/harnesses.sh installs the pinned version\n"'
	emit_event '"TestBeta"' '"skip"' '""'
} >"$tmp/claude-skip"
expect_fail "claude skip rejected when claude not allowed absent" "unexpected skip" --focus "$tmp/focus" "$tmp/claude-skip"
expect_pass "claude skip accepted when claude allowed absent" --focus "$tmp/focus" --allow-absent claude "$tmp/claude-skip"
grep -Fq '1 passed, 1 skipped' "$tmp/out"
grep -Fq 'TestBeta' "$tmp/out"

{
	emit_event '"TestAlpha"' '"pass"' '""'
	emit_event '"TestBeta/sub-1"' '"output"' '"    claude_test.go:10: Claude Code isn'\''t installed; tools/ci/harnesses.sh installs the pinned version\n"'
	emit_event '"TestBeta/sub-1"' '"skip"' '""'
	emit_event '"TestBeta/sub-2"' '"output"' '"    claude_test.go:10: Claude Code isn'\''t installed; tools/ci/harnesses.sh installs the pinned version\n"'
	emit_event '"TestBeta/sub-2"' '"skip"' '""'
	emit_event '"TestBeta"' '"pass"' '""'
} >"$tmp/subtest-claude-skip"
expect_fail "subtest skip rejected when claude not allowed absent" "unexpected skip" --focus "$tmp/focus" "$tmp/subtest-claude-skip"
expect_pass "subtest skip counted as skipped when claude allowed absent" --focus "$tmp/focus" --allow-absent claude "$tmp/subtest-claude-skip"
grep -Fq '1 passed, 1 skipped' "$tmp/out"

{
	emit_event '"TestAlpha"' '"pass"' '""'
	emit_event '"TestBeta"' '"output"' '"    claude_helpers_test.go:47: Claude Code isn'\''t installed\n"'
	emit_event '"TestBeta"' '"skip"' '""'
} >"$tmp/partial-claude-skip"
expect_fail "truncated claude skip message rejected" "unexpected skip" --focus "$tmp/focus" --allow-absent claude "$tmp/partial-claude-skip"

{
	emit_event '"TestAlpha"' '"pass"' '""'
	emit_event '"TestBeta"' '"output"' '"    other_test.go:10: unexpected reason\n"'
	emit_event '"TestBeta"' '"skip"' '""'
	emit_event '"TestBeta"' '"pass"' '""'
} >"$tmp/skip-then-pass"
expect_fail "later pass cannot erase earlier skip" "unexpected skip" --focus "$tmp/focus" --allow-absent claude,codex,pi "$tmp/skip-then-pass"

{
	emit_event '"TestAlpha"' '"pass"' '""'
	emit_event '"TestBeta"' '"output"' '"    other_test.go:10: zsh isn'\''t installed\n"'
	emit_event '"TestBeta"' '"skip"' '""'
} >"$tmp/unallowed-skip"
expect_fail "unrecognized skip reason rejected even with all harnesses absent" "unexpected skip" --focus "$tmp/focus" --allow-absent claude,codex,pi "$tmp/unallowed-skip"

{
	emit_event '"TestAlpha"' '"output"' '"    pi_test.go:36: Pi tests require Pi and Node\n"'
	emit_event '"TestAlpha"' '"skip"' '""'
	emit_event '"TestBeta"' '"output"' '"    codex_helpers_test.go:34: Codex CLI isn'\''t installed; tools/ci/harnesses.sh installs the pinned version\n"'
	emit_event '"TestBeta"' '"skip"' '""'
} >"$tmp/all-skip"
expect_fail "zero passed tests rejected" "no focused race tests passed" --focus "$tmp/focus" --allow-absent claude,codex,pi "$tmp/all-skip"

{
	emit_event '"TestAlpha"' '"output"' '"WARNING: DATA RACE\n"'
	emit_event '"TestAlpha"' '"pass"' '""'
	emit_event '"TestBeta"' '"pass"' '""'
} >"$tmp/data-race"
expect_fail "data race warning in output rejected" "DATA RACE" --focus "$tmp/focus" "$tmp/data-race"

{
	emit_event '"TestAlpha"' '"fail"' '""'
	emit_event '"TestBeta"' '"pass"' '""'
} >"$tmp/one-fail"
expect_fail "failing test rejected" "failed" --focus "$tmp/focus" "$tmp/one-fail"

printf '{not-json\n' >"$tmp/bad-json"
expect_fail "malformed json rejected" "invalid test event" --focus "$tmp/focus" "$tmp/bad-json"

expect_fail "unknown absent harness rejected" "unknown harness" --focus "$tmp/focus" --allow-absent bogus "$tmp/all-pass"

{
	printf '{"Action":"output","Output":"line one\\n"}\n'
	printf '{"Action":"build-output","Output":"compile err\\n"}\n'
	printf 'raw stderr fallback\n'
} >"$tmp/dump-src"
expect_pass "dump-output prints output and raw lines" --dump-output "$tmp/dump-src"
grep -Fxq 'line one' "$tmp/out"
grep -Fxq 'compile err' "$tmp/out"
grep -Fxq 'raw stderr fallback' "$tmp/out"

check_script="$repo_root/tools/ci/check.sh"
if [ ! -x "$check_script" ]; then
	echo "missing executable: $check_script" >&2
	exit 1
fi

setup_fake_repo() {
	fake_repo="$tmp/fake-repo-$1"
	fake_bin="$tmp/fake-bin-$1"
	fake_log="$tmp/fake-log-$1"
	mkdir -p "$fake_repo/tools/ci" "$fake_bin"
	cp "$check_script" "$fake_repo/tools/ci/check.sh"
	chmod +x "$fake_repo/tools/ci/check.sh"
	printf 'TestAlpha\nTestBeta\n' >"$fake_repo/tools/ci/race-tests.txt"
	cat >"$fake_repo/tools/ci/lint.sh" <<'EOF'
#!/bin/sh
set -eu
echo "lint" >> "$FAKE_LOG"
if [ "${FAIL_LINT:-0}" = 1 ]; then
	echo "lint failed" >&2
	exit 1
fi
EOF
	chmod +x "$fake_repo/tools/ci/lint.sh"
	cat >"$fake_bin/golangci-lint" <<'EOF'
#!/bin/sh
set -eu
echo "golangci-lint $*" >> "$FAKE_LOG"
if [ "${FAIL_GOLANGCI:-0}" = 1 ]; then
	echo "golangci-lint failed" >&2
	exit 1
fi
EOF
	chmod +x "$fake_bin/golangci-lint"
	cat >"$fake_bin/go" <<'EOF'
#!/bin/sh
set -eu
cmd=$1
shift
case "$cmd" in
build)
	echo "go build CGO=${CGO_ENABLED:-} $*" >> "$FAKE_LOG"
	out=""
	while [ $# -gt 0 ]; do
		if [ "$1" = -o ]; then
			out=$2
			shift 2
			continue
		fi
		shift
	done
	mkdir -p "$out"
	printf '%s\n' "$out" > "$FAKE_LOG.tmpdir"
	for bin in evalspan scripted-adapter fake-model; do
		printf '#!/bin/sh\nexit 0\n' > "${out%/}/$bin"
		chmod +x "${out%/}/$bin"
	done
	;;
version)
	echo "go version $*" >> "$FAKE_LOG"
	if [ "${FAKE_NO_RACE:-0}" = 1 ]; then
		echo "	build	-compiler=gc"
	else
		echo "	build	-race=true"
	fi
	;;
test)
	echo "go test CGO=${CGO_ENABLED:-} BIN=${EVALSPAN_BIN:-} $*" >> "$FAKE_LOG"
	if [ "${FAIL_TEST:-0}" = 1 ]; then
		printf '{"Package":"github.com/ivanhxlabs/evalspan/e2e","Test":"TestAlpha","Action":"output","Output":"boom failure\\n"}\n'
		printf '{"Package":"github.com/ivanhxlabs/evalspan/e2e","Test":"TestAlpha","Action":"fail"}\n'
		exit 1
	fi
	printf '{"Package":"github.com/ivanhxlabs/evalspan/e2e","Test":"TestAlpha","Action":"pass"}\n'
	printf '{"Package":"github.com/ivanhxlabs/evalspan/e2e","Test":"TestBeta","Action":"pass"}\n'
	;;
run)
	echo "go run $*" >> "$FAKE_LOG"
	if [ "$1" = ./tools/racecheck ]; then
		shift
		exec "$REAL_RACECHECK" "$@"
	fi
	exit 1
	;;
*)
	echo "unexpected go subcommand: $cmd" >&2
	exit 1
	;;
esac
EOF
	chmod +x "$fake_bin/go"
}

real_racecheck="$tmp/racecheck-bin"
(cd "$repo_root" && go build -o "$real_racecheck" ./tools/racecheck)

run_fake_check() {
	env -i \
		PATH="$fake_bin:/usr/bin:/bin" \
		HOME="$tmp/empty-home" \
		TMPDIR="$tmp" \
		FAKE_LOG="$fake_log" \
		REAL_RACECHECK="$real_racecheck" \
		"$@" \
		"$fake_repo/tools/ci/check.sh" >"$tmp/check.out" 2>"$tmp/check.err"
}

setup_fake_repo ok
if ! run_fake_check EVALSPAN_BIN=/nonexistent/stale EVALSPAN_RACE_TESTS=/nonexistent/override CGO_ENABLED=0; then
	printf 'expected fake check pass, got:\nstdout:\n%s\nstderr:\n%s\n' "$(cat "$tmp/check.out")" "$(cat "$tmp/check.err")" >&2
	exit 1
fi
grep -Fxq 'tools/ci/lint.sh' "$tmp/check.out"
grep -Fxq 'golangci-lint run ./...' "$tmp/check.out"
grep -Fq 'go build -race' "$tmp/check.out"
grep -Fxq 'lint' "$fake_log"
grep -Fxq 'golangci-lint run ./...' "$fake_log"
grep -Fq 'go build CGO=1 -race -o ' "$fake_log"
grep -Fq 'go test CGO=1 BIN=' "$fake_log"
if grep -Fq '/nonexistent/stale' "$fake_log"; then
	echo "check.sh reused stale EVALSPAN_BIN" >&2
	exit 1
fi
grep -Fq -- '--allow-absent claude,codex,pi' "$fake_log"
built_dir=$(cat "$fake_log.tmpdir")
if [ -e "$built_dir" ]; then
	echo "check.sh leaked temp dir: $built_dir" >&2
	exit 1
fi

setup_fake_repo present
printf '#!/bin/sh\nexit 0\n' >"$fake_bin/claude"
chmod +x "$fake_bin/claude"
if ! run_fake_check EVALSPAN_CODEX_BIN="$fake_bin/claude"; then
	printf 'expected fake check with claude/codex present to pass, got:\nstdout:\n%s\nstderr:\n%s\n' "$(cat "$tmp/check.out")" "$(cat "$tmp/check.err")" >&2
	exit 1
fi
grep -Fq -- '--allow-absent pi ' "$fake_log"

setup_fake_repo fail-lint
if run_fake_check FAIL_LINT=1; then
	echo "expected check.sh to fail when lint.sh fails" >&2
	exit 1
fi
if grep -Fq 'golangci-lint' "$fake_log"; then
	echo "check.sh ran golangci-lint after lint.sh failed" >&2
	exit 1
fi

setup_fake_repo fail-golangci
if run_fake_check FAIL_GOLANGCI=1; then
	echo "expected check.sh to fail when golangci-lint fails" >&2
	exit 1
fi
if grep -Fq 'go build' "$fake_log"; then
	echo "check.sh built binaries after golangci-lint failed" >&2
	exit 1
fi

setup_fake_repo no-race
if run_fake_check FAKE_NO_RACE=1; then
	echo "expected check.sh to fail when binary lacks -race" >&2
	exit 1
fi
grep -Fq 'not built with -race' "$tmp/check.err"
if grep -Fq 'go test' "$fake_log"; then
	echo "check.sh ran tests with non-race binary" >&2
	exit 1
fi
built_dir=$(cat "$fake_log.tmpdir")
if [ -e "$built_dir" ]; then
	echo "check.sh leaked temp dir after -race failure: $built_dir" >&2
	exit 1
fi

setup_fake_repo empty-focus
printf '' >"$fake_repo/tools/ci/race-tests.txt"
if run_fake_check; then
	echo "expected check.sh to fail on empty race selection" >&2
	exit 1
fi
grep -Fq 'empty race selection' "$tmp/check.err"

setup_fake_repo fail-test
if run_fake_check FAIL_TEST=1; then
	echo "expected check.sh to fail when go test fails" >&2
	exit 1
fi
grep -Fq 'boom failure' "$tmp/check.err"
built_dir=$(cat "$fake_log.tmpdir")
if [ -e "$built_dir" ]; then
	echo "check.sh leaked temp dir after test failure: $built_dir" >&2
	exit 1
fi
