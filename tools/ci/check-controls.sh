#!/bin/bash
set -euo pipefail

repo_root=$(cd "$(dirname "$0")/../.." && pwd -P)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

real_testcheck="$tmp/testcheck-bin"
(cd "$repo_root" && go build -o "$real_testcheck" ./tools/ci/testcheck)

run_testcheck() {
	"$real_testcheck" "$@" >"$tmp/out" 2>"$tmp/err"
}

expect_pass() {
	label=$1
	shift
	if ! run_testcheck "$@"; then
		printf 'expected pass (%s), got failure:\nstdout:\n%s\nstderr:\n%s\n' "$label" "$(cat "$tmp/out")" "$(cat "$tmp/err")" >&2
		exit 1
	fi
}

expect_fail() {
	label=$1
	want=$2
	shift 2
	if run_testcheck "$@"; then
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
printf 'TestAlpha\nTestAlpha\n' >"$tmp/dup-focus"
printf '' >"$tmp/empty-stream"
printf '{"Package":"github.com/ivanhxlabs/evalspan/e2e","Action":"pass"}\n' >"$tmp/empty-events"
expect_fail "empty focus rejected" "empty race selection" --mode local-focused --focus "$tmp/empty-focus" "$tmp/empty-events"
expect_fail "duplicate focus rejected" "duplicate race test" --mode local-focused --focus "$tmp/dup-focus" "$tmp/empty-events"

printf 'TestAlpha\nTestBeta\n' >"$tmp/focus"
expect_fail "empty stream rejected" "empty test event stream" --mode local-focused --focus "$tmp/focus" "$tmp/empty-stream"
expect_fail "missing tests rejected" "missing race tests" --mode local-focused --focus "$tmp/focus" "$tmp/empty-events"

{
	emit_event '"TestAlpha"' '"pass"' '""'
	emit_event '"TestBeta"' '"pass"' '""'
} >"$tmp/all-pass"
expect_pass "all required tests pass" --mode local-focused --focus "$tmp/focus" "$tmp/all-pass"
grep -Fq '2 passed, 0 skipped' "$tmp/out"

{
	cat "$tmp/all-pass"
	printf '{"Package":"github.com/ivanhxlabs/evalspan/tools/other","Test":"TestOtherPass","Action":"pass"}\n'
} >"$tmp/other-pkg-pass"
expect_pass "non-e2e pass allowed" --mode local-focused --focus "$tmp/focus" "$tmp/other-pkg-pass"

{
	cat "$tmp/all-pass"
	printf '{"Package":"github.com/ivanhxlabs/evalspan/tools/other","Test":"TestOtherSkip","Action":"skip"}\n'
} >"$tmp/other-pkg-skip"
expect_fail "non-e2e skip rejected" "unexpected skip" --mode local-focused --focus "$tmp/focus" "$tmp/other-pkg-skip"

pi_reason='"    pi_test.go:36: Pi tests require Pi and Node\n"'
claude_reason='"    claude_offline_test.go:10: Claude Code isn'\''t installed; tools/ci/harnesses.sh installs the pinned version\n"'
printf 'TestTerminalTimeouts\nTestPiSimultaneousRefresh\n' >"$tmp/pi-focus"
{
	emit_event '"TestTerminalTimeouts"' '"pass"' '""'
	emit_event '"TestPiSimultaneousRefresh"' '"output"' "$pi_reason"
} >"$tmp/pi-output"
cp "$tmp/pi-output" "$tmp/pi-skip"
emit_event '"TestPiSimultaneousRefresh"' '"skip"' '""' >>"$tmp/pi-skip"
expect_fail "installed Pi cannot skip" "unexpected skip" --mode local-focused --focus "$tmp/pi-focus" "$tmp/pi-skip"
expect_pass "absent Pi can skip locally" --mode local-focused --focus "$tmp/pi-focus" --allow-absent pi "$tmp/pi-skip"
grep -Fq '1 passed, 1 skipped' "$tmp/out"
grep -Fxq 'skipped: TestPiSimultaneousRefresh' "$tmp/out"
expect_fail "absent Pi rejected by hosted focused" "unexpected skip" --mode focused --focus "$tmp/pi-focus" "$tmp/pi-skip"

{
	emit_event '"TestPiSimultaneousRefresh"' '"pass"' '""'
	emit_event '"TestTerminalTimeouts"' '"output"' "$pi_reason"
	emit_event '"TestTerminalTimeouts"' '"skip"' '""'
} >"$tmp/independent-skip"
expect_fail "independent test cannot skip" "unexpected skip: TestTerminalTimeouts" --mode local-focused --focus "$tmp/pi-focus" --allow-absent pi "$tmp/independent-skip"

for reason in "$claude_reason" '"    pi_test.go:36: Pi tests require Pi\n"' '"    pi_test.go:36: unrelated reason\n"'; do
	{
		emit_event '"TestTerminalTimeouts"' '"pass"' '""'
		emit_event '"TestPiSimultaneousRefresh"' '"output"' "$reason"
		emit_event '"TestPiSimultaneousRefresh"' '"skip"' '""'
	} >"$tmp/bad-reason"
	expect_fail "wrong skip reason: $reason" "unexpected skip: TestPiSimultaneousRefresh" --mode local-focused --focus "$tmp/pi-focus" --allow-absent claude,codex,pi "$tmp/bad-reason"
done

emit_event '"TestPiSimultaneousRefresh"' '"output"' '"    pi_test.go:37: unrelated reason\n"' >>"$tmp/pi-output"
emit_event '"TestPiSimultaneousRefresh"' '"skip"' '""' >>"$tmp/pi-output"
expect_fail "earlier installation message is not the reason" "unexpected skip" --mode local-focused --focus "$tmp/pi-focus" --allow-absent pi "$tmp/pi-output"

emit_event '"TestPiSimultaneousRefresh"' '"pass"' '""' >>"$tmp/pi-skip"
expect_fail "pass after permitted skip" "duplicate terminal event" --mode local-focused --focus "$tmp/pi-focus" --allow-absent pi "$tmp/pi-skip"

printf 'TestTerminalTimeouts\nTestClaudeDescendantCannotKeepTheTrialOpen\n' >"$tmp/claude-focus"
{
	emit_event '"TestTerminalTimeouts"' '"pass"' '""'
	emit_event '"TestClaudeDescendantCannotKeepTheTrialOpen/exit-0"' '"output"' "$claude_reason"
	emit_event '"TestClaudeDescendantCannotKeepTheTrialOpen/exit-0"' '"skip"' '""'
} >"$tmp/subtest-claude-skip"
expect_fail "skipped child without parent" "missing race tests: TestClaudeDescendantCannotKeepTheTrialOpen" --mode local-focused --focus "$tmp/claude-focus" --allow-absent claude "$tmp/subtest-claude-skip"
emit_event '"TestClaudeDescendantCannotKeepTheTrialOpen"' '"pass"' '""' >>"$tmp/subtest-claude-skip"
expect_fail "installed Claude cannot skip subtest" "unexpected skip" --mode local-focused --focus "$tmp/claude-focus" "$tmp/subtest-claude-skip"
expect_pass "permitted child skip with parent pass" --mode local-focused --focus "$tmp/claude-focus" --allow-absent claude "$tmp/subtest-claude-skip"
grep -Fq '1 passed, 1 skipped' "$tmp/out"

printf 'TestPiSimultaneousRefresh\nTestASimultaneousCodexRefreshLeavesTheMaintainerSignedIn\n' >"$tmp/all-skip-focus"
{
	emit_event '"TestPiSimultaneousRefresh"' '"output"' "$pi_reason"
	emit_event '"TestPiSimultaneousRefresh"' '"skip"' '""'
	emit_event '"TestASimultaneousCodexRefreshLeavesTheMaintainerSignedIn"' '"output"' '"    codex_helpers_test.go:34: Codex CLI isn'\''t installed; tools/ci/harnesses.sh installs the pinned version\n"'
	emit_event '"TestASimultaneousCodexRefreshLeavesTheMaintainerSignedIn"' '"skip"' '""'
} >"$tmp/all-skip"
expect_fail "zero passed tests rejected" "no focused race tests passed" --mode local-focused --focus "$tmp/all-skip-focus" --allow-absent claude,codex,pi "$tmp/all-skip"

{
	emit_event '"TestAlpha"' '"output"' '"WARNING: DATA RACE\n"'
	emit_event '"TestAlpha"' '"pass"' '""'
	emit_event '"TestBeta"' '"pass"' '""'
} >"$tmp/data-race"
expect_fail "data race warning in output rejected" "DATA RACE" --mode local-focused --focus "$tmp/focus" "$tmp/data-race"

{
	emit_event '"TestAlpha"' '"fail"' '""'
	emit_event '"TestBeta"' '"pass"' '""'
} >"$tmp/one-fail"
expect_fail "failing test rejected" "failed" --mode local-focused --focus "$tmp/focus" "$tmp/one-fail"

{
	printf '{"ImportPath":"github.com/ivanhxlabs/evalspan/e2e","Action":"build-fail"}\n'
} >"$tmp/build-fail"
expect_fail "build-fail rejected" "failed" --mode local-focused --focus "$tmp/focus" "$tmp/build-fail"

printf '{not-json\n' >"$tmp/bad-json"
expect_fail "malformed json rejected" "invalid test event" --mode local-focused --focus "$tmp/focus" "$tmp/bad-json"

expect_fail "unknown absent harness rejected" "unknown harness" --mode local-focused --focus "$tmp/focus" --allow-absent bogus "$tmp/all-pass"

{
	printf '{"Action":"output","Output":"line one\\n"}\n'
	printf '{"Action":"build-output","Output":"compile err\\n"}\n'
} >"$tmp/dump-src"
expect_pass "dump-output prints test and build output" --dump-output "$tmp/dump-src"
grep -Fxq 'line one' "$tmp/out"
grep -Fxq 'compile err' "$tmp/out"
printf 'not-json\n' >>"$tmp/dump-src"
expect_fail "dump-output rejects malformed events" "invalid test event on line 3" --dump-output "$tmp/dump-src"

check_script="$repo_root/tools/ci/check.sh"
test_lib="$repo_root/tools/ci/test-lib.sh"
if [ ! -x "$check_script" ]; then
	echo "missing executable: $check_script" >&2
	exit 1
fi
if [ ! -f "$test_lib" ]; then
	echo "missing helper: $test_lib" >&2
	exit 1
fi

setup_fake_repo() {
	fake_repo="$tmp/fake-repo-$1"
	fake_bin="$tmp/fake-bin-$1"
	fake_log="$tmp/fake-log-$1"
	mkdir -p "$fake_repo/tools/ci" "$fake_bin"
	cp "$check_script" "$fake_repo/tools/ci/check.sh"
	cp "$test_lib" "$fake_repo/tools/ci/test-lib.sh"
	chmod +x "$fake_repo/tools/ci/check.sh"
	printf '\nTestAlpha\n\nTestBeta\n' >"$fake_repo/tools/ci/race-tests.txt"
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
list)
	echo "go list $*" >> "$FAKE_LOG"
	[ "$GOPROXY" = off ] && [ "$GONOPROXY" = none ] && [ "$GOSUMDB" = off ] && [ "$GOTOOLCHAIN" = local ] || exit 1
	if [ "${FAIL_LIST:-0}" = 1 ]; then
		echo 'missing module' >&2
		exit 1
	fi
	;;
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
	dirname "${out%/}" > "$FAKE_LOG.tmpdir"
	for bin in evalspan scripted-adapter fake-model; do
		if [ "${MISSING_BIN:-}" = "$bin" ]; then
			continue
		fi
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
	echo "test GOFLAGS=${GOFLAGS:-}" >> "$FAKE_LOG"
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
	if [ "$1" = ./tools/ci/testcheck ]; then
		shift
		exec "$REAL_TESTCHECK" "$@"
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

run_fake_check() {
	env -i \
		PATH="$fake_bin:/usr/bin:/bin" \
		HOME="$tmp/empty-home" \
		TMPDIR="$tmp" \
		GOPROXY=direct GONOPROXY='*' GOSUMDB=sum.golang.org GOTOOLCHAIN=auto \
		FAKE_LOG="$fake_log" \
		REAL_TESTCHECK="$real_testcheck" \
		"$@" \
		"$fake_repo/tools/ci/check.sh" >"$tmp/check.out" 2>"$tmp/check.err"
}

assert_tmp_cleaned() {
	check_dir=$(cat "$fake_log.tmpdir")
	if [ -z "$check_dir" ] || [ -e "$check_dir" ] || [ -L "$check_dir" ]; then
		echo "check.sh did not remove the temporary directory ($1): $check_dir" >&2
		exit 1
	fi
}

setup_fake_repo ok
if ! run_fake_check EVALSPAN_BIN=/nonexistent/stale EVALSPAN_RACE_TESTS=/nonexistent/override CGO_ENABLED=0 GOFLAGS='-skip=./.'; then
	printf 'expected fake check pass, got:\nstdout:\n%s\nstderr:\n%s\n' "$(cat "$tmp/check.out")" "$(cat "$tmp/check.err")" >&2
	exit 1
fi
grep -Fxq 'tools/ci/lint.sh' "$tmp/check.out"
grep -Fxq 'golangci-lint run ./...' "$tmp/check.out"
grep -Fq 'go build -race' "$tmp/check.out"
grep -Fxq 'go list -deps -test ./...' "$fake_log"
grep -Fxq 'lint' "$fake_log"
grep -Fxq 'golangci-lint run ./...' "$fake_log"
grep -Fq 'go build CGO=1 -race -o ' "$fake_log"
grep -Fq 'go test CGO=1 BIN=' "$fake_log"
grep -Fq -- '-run ^(TestAlpha|TestBeta)$ ./...' "$fake_log"
grep -Fxq 'test GOFLAGS=-mod=readonly' "$fake_log"
if grep -Fq '/nonexistent/stale' "$fake_log"; then
	echo "check.sh reused stale EVALSPAN_BIN" >&2
	exit 1
fi
grep -Fq -- '--mode local-focused --focus tools/ci/race-tests.txt --allow-absent claude,codex,pi' "$fake_log"
assert_tmp_cleaned "after pass"

setup_fake_repo present
printf '#!/bin/sh\nexit 0\n' >"$fake_bin/claude"
printf '#!/bin/sh\nexit 0\n' >"$fake_bin/codex"
chmod +x "$fake_bin/claude" "$fake_bin/codex"
if ! run_fake_check EVALSPAN_CODEX_BIN="$fake_bin/codex"; then
	printf 'expected fake check with claude/codex present to pass, got:\nstdout:\n%s\nstderr:\n%s\n' "$(cat "$tmp/check.out")" "$(cat "$tmp/check.err")" >&2
	exit 1
fi
grep -Fq -- '--allow-absent pi ' "$fake_log"

setup_fake_repo missing-modules
if run_fake_check FAIL_LIST=1; then
	echo 'expected check.sh to fail on missing modules' >&2
	exit 1
fi
grep -Fq 'missing module' "$tmp/check.err"
grep -Fq 'go mod download' "$tmp/check.err"
if grep -Fxq 'lint' "$fake_log"; then
	echo 'check.sh ran lint after module preflight failed' >&2
	exit 1
fi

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

setup_fake_repo missing-exe
if run_fake_check MISSING_BIN=fake-model; then
	echo "expected check.sh to fail when built binary is missing" >&2
	exit 1
fi
grep -Fq 'missing executable' "$tmp/check.err"
assert_tmp_cleaned "after missing binary"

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
assert_tmp_cleaned "after -race failure"

setup_fake_repo missing-focus
rm -f "$fake_repo/tools/ci/race-tests.txt"
if run_fake_check; then
	echo "expected check.sh to fail on missing race selection" >&2
	exit 1
fi
grep -Fq 'missing race test selection' "$tmp/check.err"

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
assert_tmp_cleaned "after test failure"
