#!/bin/bash
set -euo pipefail

# shellcheck source=testcheck-controls-lib.sh
. "$(dirname "$0")/testcheck-controls-lib.sh"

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
private_paths_script="$repo_root/tools/ci/private-paths.sh"
shellcheck_script="$repo_root/tools/ci/shellcheck.sh"
markdownlint_script="$repo_root/tools/ci/markdownlint.sh"
markdownlint_cfg="$repo_root/.markdownlint.yaml"
for req in "$check_script" "$private_paths_script" "$shellcheck_script" "$markdownlint_script"; do
	if [ ! -x "$req" ]; then
		echo "missing executable: $req" >&2
		exit 1
	fi
done
for req in "$test_lib" "$markdownlint_cfg"; do
	if [ ! -f "$req" ]; then
		echo "missing file: $req" >&2
		exit 1
	fi
done

sys_bin="$tmp/sysbin"
mkdir -p "$sys_bin"
for dir in /usr/bin /bin; do
	for bin in "$dir"/*; do
		name=$(basename "$bin")
		case "$name" in
		shellcheck|markdownlint-cli2) continue ;;
		esac
		if [ ! -e "$sys_bin/$name" ] && [ -x "$bin" ] && [ ! -d "$bin" ]; then
			ln -s "$bin" "$sys_bin/$name"
		fi
	done
done

setup_fake_repo() {
	fake_repo="$tmp/fake-repo-$1"
	fake_bin="$tmp/fake-bin-$1"
	fake_log="$tmp/fake-log-$1"
	mkdir -p "$fake_repo/tools/ci" "$fake_repo/.scratch" "$fake_repo/node_modules/pkg" "$fake_bin"
	git -C "$fake_repo" init -q
	cp "$check_script" "$fake_repo/tools/ci/check.sh"
	cp "$test_lib" "$fake_repo/tools/ci/test-lib.sh"
	cp "$private_paths_script" "$fake_repo/tools/ci/private-paths.sh"
	cp "$shellcheck_script" "$fake_repo/tools/ci/shellcheck.sh"
	cp "$markdownlint_script" "$fake_repo/tools/ci/markdownlint.sh"
	cp "$markdownlint_cfg" "$fake_repo/.markdownlint.yaml"
	chmod +x "$fake_repo/tools/ci/check.sh" "$fake_repo/tools/ci/private-paths.sh" "$fake_repo/tools/ci/shellcheck.sh" "$fake_repo/tools/ci/markdownlint.sh"
	printf '\nTestAlpha\n\nTestBeta\n' >"$fake_repo/tools/ci/race-tests.txt"
	printf '%s\n\n%s\n' '# Demo' 'Clean content.' >"$fake_repo/README.md"
	printf '%s\n' 'FAIL_MD_VIOLATION' >"$fake_repo/.scratch/ignored.md"
	printf '%s\n' 'FAIL_MD_VIOLATION' >"$fake_repo/node_modules/pkg/README.md"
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
	git -C "$fake_repo" add tools/ci .markdownlint.yaml README.md
	cat >"$fake_bin/shellcheck" <<'EOF'
#!/bin/sh
set -eu
echo "shellcheck $*" >> "$FAKE_LOG"
saw_dash=0
for arg in "$@"; do
	if [ "$saw_dash" = 1 ]; then
		if grep -Fq 'echo $1' "$arg"; then
			echo "$arg: SC2086: Double quote to prevent globbing and word splitting." >&2
			exit 1
		fi
	elif [ "$arg" = -- ]; then
		saw_dash=1
	fi
done
if [ "$saw_dash" != 1 ]; then
	echo "shellcheck missing -- separator" >&2
	exit 1
fi
EOF
	chmod +x "$fake_bin/shellcheck"
	cat >"$fake_bin/markdownlint-cli2" <<'EOF'
#!/bin/sh
set -eu
echo "markdownlint-cli2 $*" >> "$FAKE_LOG"
cfg=""
saw_dash=0
while [ $# -gt 0 ]; do
	if [ "$saw_dash" = 1 ]; then
		case "$1" in
		.scratch/*|node_modules/*)
			echo "unexpected untracked file passed to markdownlint-cli2: $1" >&2
			exit 1
			;;
		esac
		if grep -Fq 'FAIL_MD_VIOLATION' "$1"; then
			echo "$1:1 MD022/blanks-around-headings Headings should be surrounded by blank lines" >&2
			exit 1
		fi
		shift
		continue
	fi
	case "$1" in
	--config)
		cfg=$2
		shift 2
		;;
	--)
		saw_dash=1
		shift
		;;
	*)
		echo "unexpected markdownlint-cli2 arg: $1" >&2
		exit 1
		;;
	esac
done
if [ "$cfg" != .markdownlint.yaml ] || [ ! -f "$cfg" ] || [ "$saw_dash" != 1 ]; then
	echo "markdownlint-cli2 missing --config .markdownlint.yaml or -- separator" >&2
	exit 1
fi
EOF
	chmod +x "$fake_bin/markdownlint-cli2"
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
	echo "go test CGO=${CGO_ENABLED:-} FAST_RACE=${EVALSPAN_TEST_FAST_RACE_EXIT:-} BIN=${EVALSPAN_BIN:-} $*" >> "$FAKE_LOG"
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
		PATH="$fake_bin:$sys_bin" \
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
if ! run_fake_check EVALSPAN_BIN=/nonexistent/stale EVALSPAN_RACE_TESTS=/nonexistent/override EVALSPAN_TEST_FAST_RACE_EXIT=1 CGO_ENABLED=0 GOFLAGS='-skip=./.'; then
	printf 'expected fake check pass, got:\nstdout:\n%s\nstderr:\n%s\n' "$(cat "$tmp/check.out")" "$(cat "$tmp/check.err")" >&2
	exit 1
fi
grep -Fxq 'tools/ci/lint.sh' "$tmp/check.out"
grep -Fxq 'tools/ci/private-paths.sh' "$tmp/check.out"
grep -Fxq 'tools/ci/shellcheck.sh' "$tmp/check.out"
grep -Fxq 'tools/ci/markdownlint.sh' "$tmp/check.out"
grep -Fxq 'golangci-lint run ./...' "$tmp/check.out"
grep -Fq 'go build -race' "$tmp/check.out"
grep -Fxq 'go list -deps -test ./...' "$fake_log"
grep -Fxq 'lint' "$fake_log"
grep -Fq 'shellcheck -x -P SCRIPTDIR -- ' "$fake_log"
grep -Fxq 'markdownlint-cli2 --config .markdownlint.yaml -- README.md' "$fake_log"
grep -Fxq 'golangci-lint run ./...' "$fake_log"
grep -Fq 'go build CGO=1 -race -o ' "$fake_log"
grep -Fq 'go test CGO=1 FAST_RACE= BIN=' "$fake_log"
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

u_root="/Users"
setup_fake_repo private-paths-control
printf 'leaked: %s/alice/project\n' "$u_root" >"$fake_repo/leak.txt"
git -C "$fake_repo" add leak.txt
if run_fake_check; then
	echo "expected check.sh to fail on private path" >&2
	exit 1
fi
grep -Fq 'leak.txt:1:' "$tmp/check.out"
grep -Fq 'Private filesystem paths' "$tmp/check.err"
if grep -Fq 'shellcheck' "$fake_log" || grep -Fq 'markdownlint-cli2' "$fake_log" || grep -Fq 'golangci-lint' "$fake_log"; then
	echo "check.sh ran later stages after private-paths failed" >&2
	exit 1
fi
printf 'placeholder: %s/<name>/project\n' "$u_root" >"$fake_repo/leak.txt"
git -C "$fake_repo" add leak.txt
: >"$fake_log"
if ! run_fake_check; then
	printf 'expected check.sh to pass after fixing private path:\nstdout:\n%s\nstderr:\n%s\n' "$(cat "$tmp/check.out")" "$(cat "$tmp/check.err")" >&2
	exit 1
fi

setup_fake_repo shellcheck-control
cat >"$fake_repo/tools/ci/sample.sh" <<'EOF'
#!/bin/sh
echo $1
EOF
git -C "$fake_repo" add tools/ci/sample.sh
if run_fake_check; then
	echo "expected check.sh to fail on shellcheck violation" >&2
	exit 1
fi
grep -Fq 'SC2086' "$tmp/check.err"
if grep -Fq 'markdownlint-cli2' "$fake_log" || grep -Fq 'golangci-lint' "$fake_log"; then
	echo "check.sh ran later stages after shellcheck failed" >&2
	exit 1
fi
cat >"$fake_repo/tools/ci/sample.sh" <<'EOF'
#!/bin/sh
echo "$1"
EOF
git -C "$fake_repo" add tools/ci/sample.sh
: >"$fake_log"
if ! run_fake_check; then
	printf 'expected check.sh to pass after fixing shellcheck violation:\nstdout:\n%s\nstderr:\n%s\n' "$(cat "$tmp/check.out")" "$(cat "$tmp/check.err")" >&2
	exit 1
fi

setup_fake_repo missing-shellcheck
mv "$fake_bin/shellcheck" "$tmp/saved-shellcheck"
if run_fake_check; then
	echo "expected check.sh to fail when shellcheck is missing" >&2
	exit 1
fi
grep -Fq 'shellcheck' "$tmp/check.err"
grep -Fq 'mise install' "$tmp/check.err"
if grep -Fq 'markdownlint-cli2' "$fake_log" || grep -Fq 'golangci-lint' "$fake_log"; then
	echo "check.sh ran later stages after missing shellcheck" >&2
	exit 1
fi
mv "$tmp/saved-shellcheck" "$fake_bin/shellcheck"
: >"$fake_log"
if ! run_fake_check; then
	printf 'expected check.sh to pass after restoring shellcheck:\nstdout:\n%s\nstderr:\n%s\n' "$(cat "$tmp/check.out")" "$(cat "$tmp/check.err")" >&2
	exit 1
fi

setup_fake_repo markdownlint-control
mkdir -p "$fake_repo/docs"
printf '%s\n' 'FAIL_MD_VIOLATION' >"$fake_repo/docs/note.md"
git -C "$fake_repo" add docs/note.md
if run_fake_check; then
	echo "expected check.sh to fail on Markdown lint violation" >&2
	exit 1
fi
grep -Fq 'MD022' "$tmp/check.err"
if grep -Fq 'golangci-lint' "$fake_log" || grep -Fq 'go build' "$fake_log"; then
	echo "check.sh ran later stages after Markdown lint failed" >&2
	exit 1
fi
printf '%s\n\n%s\n' '# Note' 'Fixed content.' >"$fake_repo/docs/note.md"
git -C "$fake_repo" add docs/note.md
: >"$fake_log"
if ! run_fake_check; then
	printf 'expected check.sh to pass after fixing Markdown lint violation:\nstdout:\n%s\nstderr:\n%s\n' "$(cat "$tmp/check.out")" "$(cat "$tmp/check.err")" >&2
	exit 1
fi
grep -Fq 'markdownlint-cli2 --config .markdownlint.yaml -- README.md docs/note.md' "$fake_log"

setup_fake_repo missing-markdownlint
mv "$fake_bin/markdownlint-cli2" "$tmp/saved-markdownlint-cli2"
if run_fake_check; then
	echo "expected check.sh to fail when markdownlint-cli2 is missing" >&2
	exit 1
fi
grep -Fq 'markdownlint-cli2' "$tmp/check.err"
grep -Fq 'mise install' "$tmp/check.err"
if grep -Fq 'golangci-lint' "$fake_log" || grep -Fq 'go build' "$fake_log"; then
	echo "check.sh ran later stages after missing markdownlint-cli2" >&2
	exit 1
fi
mv "$tmp/saved-markdownlint-cli2" "$fake_bin/markdownlint-cli2"
: >"$fake_log"
if ! run_fake_check; then
	printf 'expected check.sh to pass after restoring markdownlint-cli2:\nstdout:\n%s\nstderr:\n%s\n' "$(cat "$tmp/check.out")" "$(cat "$tmp/check.err")" >&2
	exit 1
fi

setup_fake_repo missing-markdownlint-config
rm -f "$fake_repo/.markdownlint.yaml"
if run_fake_check; then
	echo "expected check.sh to fail when .markdownlint.yaml is missing" >&2
	exit 1
fi
grep -Fq '.markdownlint.yaml' "$tmp/check.err"
if grep -Fq 'golangci-lint' "$fake_log"; then
	echo "check.sh ran later stages after missing .markdownlint.yaml" >&2
	exit 1
fi

setup_fake_repo no-tracked-markdown
git -C "$fake_repo" rm -qf README.md
if run_fake_check; then
	echo "expected check.sh to fail when no tracked Markdown files exist" >&2
	exit 1
fi
grep -Fq 'no tracked Markdown files' "$tmp/check.err"
if grep -Fq 'golangci-lint' "$fake_log"; then
	echo "check.sh ran later stages after empty Markdown file list" >&2
	exit 1
fi
