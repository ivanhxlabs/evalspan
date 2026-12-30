#!/bin/bash
set -euo pipefail

# shellcheck source=testcheck-controls-lib.sh
. "$(dirname "$0")/testcheck-controls-lib.sh"

emit_event() {
	printf '{"Package":%s,"Test":%s,"Action":%s,"Output":%s,"Elapsed":1}\n' "$1" "$2" "$3" "$4"
}

emit_e2e() {
	emit_event '"github.com/ivanhxlabs/evalspan/e2e"' "$1" "$2" "$3"
}

e2e_pkg_pass='{"Package":"github.com/ivanhxlabs/evalspan/e2e","Action":"pass","Elapsed":0.01}'
no_tests_pkg_skip='{"Package":"github.com/ivanhxlabs/evalspan/tools/comments","Action":"skip","Elapsed":0}'
setup_test='TestASetupScriptThatRunsPastTwoMinutesIsASetupError'
home_test='TestHomeOwnedByAnotherUserIsRefused'
claude_test='TestACaseRunsOnClaudeCode'
setup_reason='"    workspace_test.go:337: waits for the 120-second setup limit\n"'
home_reason='"    home_test.go:535: only root can give a file to another user\n"'
pi_reason='"    pi_test.go:36: Pi tests require Pi and Node\n"'

printf '%s\n' TestInterruptedTrialCleansUpBeforeExiting >"$tmp/focus"
printf '' >"$tmp/empty-file"
printf '' >"$tmp/empty-focus"
printf 'TestAlpha\nTestAlpha\n' >"$tmp/dup-focus"

for mode in focused short full race; do
	args=(--mode "$mode")
	if [ "$mode" = focused ]; then
		args+=(--focus "$tmp/focus")
	fi
	expect_fail "$mode empty stream" "empty test event stream" "${args[@]}" "$tmp/empty-file"
	printf '{bad-json\n' >"$tmp/bad-json"
	expect_fail "$mode malformed json" "invalid test event" "${args[@]}" "$tmp/bad-json"
	printf '{"Package":"github.com/ivanhxlabs/evalspan/e2e","Test":"TestA"}\n' >"$tmp/no-action"
	expect_fail "$mode missing action" "missing Action" "${args[@]}" "$tmp/no-action"
	expect_fail "$mode rejects allow-absent" "allow-absent" "${args[@]}" --allow-absent pi "$tmp/empty-file"
done

expect_fail "focused empty focus" "empty race selection" --mode focused --focus "$tmp/empty-focus" "$tmp/empty-file"
expect_fail "focused duplicate focus" "duplicate race test" --mode focused --focus "$tmp/dup-focus" "$tmp/empty-file"
expect_fail "focused missing focus flag" "missing --focus" --mode focused "$tmp/empty-file"
expect_fail "local-focused missing focus flag" "missing --focus" --mode local-focused "$tmp/empty-file"
for mode in short full race; do
	expect_fail "$mode rejects focus flag" "--focus is not valid" --mode "$mode" --focus "$tmp/focus" "$tmp/empty-file"
done
expect_fail "dump-output rejects mode flag" "--dump-output cannot be combined" --dump-output --mode short "$tmp/empty-file"
expect_fail "dump-output rejects focus flag" "--dump-output cannot be combined" --dump-output --focus "$tmp/focus" "$tmp/empty-file"
expect_fail "dump-output rejects allow-absent flag" "--dump-output cannot be combined" --dump-output --allow-absent pi "$tmp/empty-file"
expect_fail "dump-output rejects partition flag" "--dump-output cannot be combined" --dump-output --partition "$tmp/empty-file"
expect_fail "dump-output rejects shard flag" "--dump-output cannot be combined" --dump-output --shard 1/3 "$tmp/empty-file"
expect_fail "dump-output rejects expected-list flag" "--dump-output cannot be combined" --dump-output --expected-list "$tmp/focus" "$tmp/empty-file"

expect_fail "partition requires shard" "--partition requires --shard" --partition "$tmp/empty-file"
expect_fail "partition rejects mode" "--partition cannot be combined" --partition --shard 1/3 --mode short "$tmp/empty-file"
expect_fail "partition rejects expected-list" "--partition cannot be combined" --partition --shard 1/3 --expected-list "$tmp/focus" "$tmp/empty-file"
for bad_shard in '0/3' '4/3' '1/1' '1/0' '-1/3' '01/3' '1/3/4' 'abc'; do
	expect_fail "partition rejects invalid shard $bad_shard" "invalid --shard" --partition --shard "$bad_shard" "$tmp/empty-file"
done
expect_fail "short rejects shard without expected-list" "--shard requires --expected-list" --mode short --shard 1/3 "$tmp/empty-file"
for mode in focused full race; do
	args=(--mode "$mode")
	if [ "$mode" = focused ]; then
		args+=(--focus "$tmp/focus")
	fi
	expect_fail "$mode rejects expected-list" "--expected-list is only valid in short mode" "${args[@]}" --expected-list "$tmp/focus" "$tmp/empty-file"
done

{
	printf '{"Action":"start","Package":"github.com/ivanhxlabs/evalspan/cmd/evalspan"}\n'
	printf '{"Action":"output","Package":"github.com/ivanhxlabs/evalspan/cmd/evalspan","Output":"?   \\tgithub.com/ivanhxlabs/evalspan/cmd/evalspan\\t[no test files]\\n"}\n'
	printf '{"Action":"skip","Package":"github.com/ivanhxlabs/evalspan/cmd/evalspan","Elapsed":0}\n'
	printf '{"Action":"start","Package":"github.com/ivanhxlabs/evalspan/tools/ci/diffmap"}\n'
	printf '{"Action":"output","Package":"github.com/ivanhxlabs/evalspan/tools/ci/diffmap","Output":"TestSharedName\\n"}\n'
	printf '{"Action":"output","Package":"github.com/ivanhxlabs/evalspan/tools/ci/diffmap","Output":"TestDiffMap\\n"}\n'
	printf '{"Action":"output","Package":"github.com/ivanhxlabs/evalspan/tools/ci/diffmap","Output":"ok  \\tgithub.com/ivanhxlabs/evalspan/tools/ci/diffmap\\t0.05s\\n"}\n'
	printf '{"Action":"pass","Package":"github.com/ivanhxlabs/evalspan/tools/ci/diffmap","Elapsed":0.05}\n'
	printf '{"Action":"start","Package":"github.com/ivanhxlabs/evalspan/e2e"}\n'
	printf '{"Action":"output","Package":"github.com/ivanhxlabs/evalspan/e2e","Output":"TestSharedName\\n"}\n'
	printf '{"Action":"output","Package":"github.com/ivanhxlabs/evalspan/e2e","Output":"%s\\n"}\n' "$claude_test"
	printf '{"Action":"output","Package":"github.com/ivanhxlabs/evalspan/e2e","Output":"%s\\n"}\n' "$setup_test"
	printf '{"Action":"output","Package":"github.com/ivanhxlabs/evalspan/e2e","Output":"%s\\n"}\n' "$home_test"
	printf '{"Action":"output","Package":"github.com/ivanhxlabs/evalspan/e2e","Output":"TestZeta\\n"}\n'
	printf '{"Action":"output","Package":"github.com/ivanhxlabs/evalspan/e2e","Output":"ok  \\tgithub.com/ivanhxlabs/evalspan/e2e\\t0.20s\\n"}\n'
	printf '{"Action":"pass","Package":"github.com/ivanhxlabs/evalspan/e2e","Elapsed":0.20}\n'
} >"$tmp/list-events"

{
	printf 'github.com/ivanhxlabs/evalspan/e2e\t%s\n' "$claude_test"
	printf 'github.com/ivanhxlabs/evalspan/e2e\t%s\n' "$setup_test"
	printf 'github.com/ivanhxlabs/evalspan/e2e\t%s\n' "$home_test"
	printf 'github.com/ivanhxlabs/evalspan/e2e\tTestSharedName\n'
	printf 'github.com/ivanhxlabs/evalspan/e2e\tTestZeta\n'
	printf 'github.com/ivanhxlabs/evalspan/tools/ci/diffmap\tTestDiffMap\n'
	printf 'github.com/ivanhxlabs/evalspan/tools/ci/diffmap\tTestSharedName\n'
} | LC_ALL=C sort >"$tmp/list-full-sorted"

list_inventory() {
	jq -ers '
		map(select(.Action == "output")) | group_by(.Package)[] |
		.[0].Package as $pkg | map(.Output) | join("") | split("\n")[] |
		select(startswith("Test")) | [$pkg, .] | @tsv
	' "$1" | LC_ALL=C sort
}

list_inventory "$tmp/list-events" >"$tmp/synthetic-inventory"
diff -u "$tmp/list-full-sorted" "$tmp/synthetic-inventory"

assert_exact_partition() {
	local label=$1 list_file=$2 total=$3 out_sorted=$4
	local union="$tmp/union-$label-$total"
	: >"$union"
	for idx in $(seq 1 "$total"); do
		expect_pass "$label partition $idx/$total" --partition --shard "$idx/$total" "$list_file"
		if [ ! -s "$tmp/out" ]; then
			echo "expected non-empty shard $idx/$total ($label)" >&2
			exit 1
		fi
		cat "$tmp/out" >>"$union"
	done
	LC_ALL=C sort "$union" >"$out_sorted"
	LC_ALL=C sort -u "$union" >"$union.uniq"
	if ! cmp -s "$out_sorted" "$union.uniq"; then
		echo "duplicate tests across shards for $label N=$total" >&2
		exit 1
	fi
}

for total in 2 3; do
	assert_exact_partition synthetic "$tmp/list-events" "$total" "$tmp/union-$total.sorted"
	if ! cmp -s "$tmp/union-$total.sorted" "$tmp/list-full-sorted"; then
		echo "union of shards for N=$total does not equal full inventory" >&2
		exit 1
	fi
done

expect_fail "partition rejects empty list stream" "empty test event stream" --partition --shard 1/2 "$tmp/empty-file"
{
	printf '{"Action":"start","Package":"github.com/ivanhxlabs/evalspan/e2e"}\n'
	printf '{"Action":"output","Package":"github.com/ivanhxlabs/evalspan/e2e","Output":"TestOnlyOne\\n"}\n'
} >"$tmp/list-truncated"
expect_fail "partition rejects unfinished package" "unfinished package" --partition --shard 1/2 "$tmp/list-truncated"
{
	printf '{"Action":"start","Package":"github.com/ivanhxlabs/evalspan/e2e"}\n'
	printf '{"Action":"output","Package":"github.com/ivanhxlabs/evalspan/e2e","Output":"TestOnlyOne\\n"}\n'
	printf '{"Action":"pass","Package":"github.com/ivanhxlabs/evalspan/e2e","Elapsed":0.01}\n'
} >"$tmp/list-small"
expect_fail "partition rejects empty shard" "has no assigned tests" --partition --shard 2/2 "$tmp/list-small"
{
	printf '{"Action":"start","Package":"github.com/ivanhxlabs/evalspan/e2e"}\n'
	printf '{"Action":"output","Package":"github.com/ivanhxlabs/evalspan/e2e","Output":"unexpected noise line\\n"}\n'
	printf '{"Action":"pass","Package":"github.com/ivanhxlabs/evalspan/e2e","Elapsed":0.01}\n'
} >"$tmp/list-noise"
expect_fail "partition rejects unexpected output line" "unexpected list output" --partition --shard 1/2 "$tmp/list-noise"
{
	printf '{"ImportPath":"github.com/ivanhxlabs/evalspan/e2e","Action":"build-fail"}\n'
} >"$tmp/list-build-fail"
expect_fail "partition rejects build-fail" "failed" --partition --shard 1/2 "$tmp/list-build-fail"

{
	printf 'github.com/ivanhxlabs/evalspan/e2e\t%s\n' "$claude_test"
	printf 'github.com/ivanhxlabs/evalspan/tools/ci/diffmap\tTestDiffMap\n'
} >"$tmp/shard1-expected"
diffmap_pkg_pass='{"Package":"github.com/ivanhxlabs/evalspan/tools/ci/diffmap","Action":"pass","Elapsed":0.02}'
{
	emit_e2e "\"$claude_test\"" '"run"' '""'
	emit_e2e "\"$claude_test\"" '"pass"' '""'
	emit_e2e "\"$claude_test/sub\"" '"pass"' '""'
	printf '%s\n' "$e2e_pkg_pass"
	emit_event '"github.com/ivanhxlabs/evalspan/tools/ci/diffmap"' '"TestDiffMap"' '"pass"' '""'
	printf '%s\n' "$diffmap_pkg_pass"
} >"$tmp/shard1-events"
expect_pass "sharded short passes with exact expected list" --mode short --shard 1/3 --expected-list "$tmp/shard1-expected" "$tmp/shard1-events"
grep -Fxq "CI_TEST [\"github.com/ivanhxlabs/evalspan/e2e\",\"$claude_test\",\"pass\",1]" "$tmp/out"
grep -Fxq 'CI_TEST ["github.com/ivanhxlabs/evalspan/tools/ci/diffmap","TestDiffMap","pass",1]' "$tmp/out"
grep -Fxq 'CI_COUNT 3' "$tmp/out"

{
	emit_e2e "\"$claude_test\"" '"pass"' '""'
	printf '%s\n' "$e2e_pkg_pass"
	printf '%s\n' "$diffmap_pkg_pass"
} >"$tmp/shard1-missing"
expect_fail "sharded short fails when assigned test dropped" "missing expected tests" --mode short --shard 1/3 --expected-list "$tmp/shard1-expected" "$tmp/shard1-missing"

{
	emit_e2e "\"$claude_test\"" '"pass"' '""'
	emit_e2e '"TestUnassigned"' '"pass"' '""'
	printf '%s\n' "$e2e_pkg_pass"
	emit_event '"github.com/ivanhxlabs/evalspan/tools/ci/diffmap"' '"TestDiffMap"' '"pass"' '""'
	printf '%s\n' "$diffmap_pkg_pass"
} >"$tmp/shard1-extra"
expect_fail "sharded short fails on unassigned test" "unexpected test" --mode short --shard 1/3 --expected-list "$tmp/shard1-expected" "$tmp/shard1-extra"

{
	cat "$tmp/shard1-events"
	emit_e2e '"TestLate"' '"pass"' '""'
} >"$tmp/shard1-late"
expect_fail "sharded short fails on event after package pass" "test event after package completion" --mode short --shard 1/3 --expected-list "$tmp/shard1-expected" "$tmp/shard1-late"

{
	emit_e2e "\"$claude_test\"" '"pass"' '""'
	emit_e2e "\"$claude_test\"" '"pass"' '""'
	printf '%s\n' "$e2e_pkg_pass"
	emit_event '"github.com/ivanhxlabs/evalspan/tools/ci/diffmap"' '"TestDiffMap"' '"pass"' '""'
	printf '%s\n' "$diffmap_pkg_pass"
} >"$tmp/shard1-dup"
expect_fail "sharded short fails on duplicate test" "duplicate terminal event" --mode short --shard 1/3 --expected-list "$tmp/shard1-expected" "$tmp/shard1-dup"

for sequence in pass-run run-pass-run; do
	{
		if [ "$sequence" = run-pass-run ]; then
			emit_e2e "\"$claude_test\"" '"run"' '""'
		fi
		emit_e2e "\"$claude_test\"" '"pass"' '""'
		emit_e2e "\"$claude_test\"" '"run"' '""'
		printf '%s\n' "$e2e_pkg_pass"
		emit_event '"github.com/ivanhxlabs/evalspan/tools/ci/diffmap"' '"TestDiffMap"' '"pass"' '""'
		printf '%s\n' "$diffmap_pkg_pass"
	} >"$tmp/shard1-$sequence"
done
jq -c --arg test "$claude_test" 'if .Test == $test and .Action == "pass" then .Action = "skip" else . end' \
	"$tmp/shard1-events" >"$tmp/shard1-claude-skip"
for invalid in pass-run run-pass-run claude-skip; do
	status=0
	run_testcheck --mode short --shard 1/3 --expected-list "$tmp/shard1-expected" "$tmp/shard1-$invalid" || status=$?
	if [ "$status" -ne 1 ] || [ -s "$tmp/out" ]; then
		echo "expected $invalid to fail without emitting results" >&2
		exit 1
	fi
done

{
	emit_e2e "\"$claude_test\"" '"run"' '""'
	emit_e2e "\"$claude_test\"" '"run"' '""'
	emit_e2e "\"$claude_test\"" '"pass"' '""'
	printf '%s\n' "$e2e_pkg_pass"
	emit_event '"github.com/ivanhxlabs/evalspan/tools/ci/diffmap"' '"TestDiffMap"' '"pass"' '""'
	printf '%s\n' "$diffmap_pkg_pass"
} >"$tmp/shard1-double-run"
expect_fail "sharded short fails on overlapping run events" "test already running" --mode short --shard 1/3 --expected-list "$tmp/shard1-expected" "$tmp/shard1-double-run"

{
	emit_e2e "\"$claude_test\"" '"pass"' '""'
	emit_event '"github.com/ivanhxlabs/evalspan/tools/ci/diffmap"' '"TestDiffMap"' '"pass"' '""'
	printf '%s\n' "$diffmap_pkg_pass"
} >"$tmp/shard1-missing-pkg-pass"
expect_fail "sharded short fails when package terminal pass missing" "did not finish cleanly" --mode short --shard 1/3 --expected-list "$tmp/shard1-expected" "$tmp/shard1-missing-pkg-pass"

{
	printf 'github.com/ivanhxlabs/evalspan/e2e\t%s\n' "$setup_test"
	printf 'github.com/ivanhxlabs/evalspan/e2e\t%s\n' "$home_test"
} >"$tmp/shard2-expected"
{
	emit_e2e "\"$setup_test\"" '"output"' "$setup_reason"
	emit_e2e "\"$setup_test\"" '"skip"' '""'
	emit_e2e "\"$home_test\"" '"output"' "$home_reason"
	emit_e2e "\"$home_test\"" '"skip"' '""'
	printf '%s\n' "$e2e_pkg_pass"
} >"$tmp/shard2-ok"
expect_pass "sharded short preserves setup and home skip rules" --mode short --shard 2/3 --expected-list "$tmp/shard2-expected" "$tmp/shard2-ok"

{
	emit_e2e "\"$setup_test\"" '"pass"' '""'
	emit_e2e "\"$home_test\"" '"pass"' '""'
	printf '%s\n' "$e2e_pkg_pass"
} >"$tmp/shard2-setup-pass"
expect_fail "sharded short requires setup skip in owning shard" "expected setup skip" --mode short --shard 2/3 --expected-list "$tmp/shard2-expected" "$tmp/shard2-setup-pass"

{
	emit_e2e "\"$setup_test\"" '"output"' '"    workspace_test.go:337: wrong\n"'
	emit_e2e "\"$setup_test\"" '"skip"' '""'
	emit_e2e "\"$home_test\"" '"pass"' '""'
	printf '%s\n' "$e2e_pkg_pass"
} >"$tmp/shard2-setup-bad-reason"
expect_fail "sharded short rejects wrong setup skip reason" "unexpected skip" --mode short --shard 2/3 --expected-list "$tmp/shard2-expected" "$tmp/shard2-setup-bad-reason"

printf 'github.com/ivanhxlabs/evalspan/e2e\tTestZeta\n' >"$tmp/shard3-expected"
{
	emit_e2e '"TestZeta"' '"pass"' '""'
	printf '%s\n' "$e2e_pkg_pass"
} >"$tmp/shard3-ok"
expect_pass "sharded short passes shard without sentinel tests" --mode short --shard 3/3 --expected-list "$tmp/shard3-expected" "$tmp/shard3-ok"
{
	emit_e2e '"TestZeta"' '"skip"' '""'
	printf '%s\n' "$e2e_pkg_pass"
} >"$tmp/shard3-skip"
expect_fail "sharded short rejects unexpected skip in non-sentinel shard" "unexpected skip" --mode short --shard 3/3 --expected-list "$tmp/shard3-expected" "$tmp/shard3-skip"
printf 'github.com/ivanhxlabs/evalspan/e2e\tTestZeta\ngithub.com/ivanhxlabs/evalspan/e2e\tTestZeta\n' >"$tmp/dup-expected"
expect_fail "sharded short rejects duplicate expected-list entry" "duplicate expected test" --mode short --shard 3/3 --expected-list "$tmp/dup-expected" "$tmp/shard3-ok"

printf '%s\n' "$e2e_pkg_pass" >"$tmp/events"
expect_fail "focused missing required test" "missing race tests" --mode focused --focus "$tmp/focus" "$tmp/events"

{
	printf '%s\n' "$no_tests_pkg_skip"
	emit_e2e '"TestInterruptedTrialCleansUpBeforeExiting"' '"pass"' '""'
	printf '%s\n' "$e2e_pkg_pass"
} >"$tmp/events"
expect_pass "focused complete pass" --mode focused --focus "$tmp/focus" "$tmp/events"
grep -Fxq 'skip github.com/ivanhxlabs/evalspan/tools/comments 0s' "$tmp/out"
grep -Fxq 'CI_TEST ["github.com/ivanhxlabs/evalspan/e2e","TestInterruptedTrialCleansUpBeforeExiting","pass",1]' "$tmp/out"
grep -Fxq 'pass github.com/ivanhxlabs/evalspan/e2e 0.01s' "$tmp/out"
grep -Fxq 'CI_COUNT 1' "$tmp/out"
status=0
"$real_testcheck" --mode focused --focus "$tmp/focus" "$tmp/events" 1</dev/null 2>"$tmp/err" || status=$?
if [ "$status" -ne 1 ] || [ ! -s "$tmp/err" ]; then
	echo 'expected hosted output to fail with read-only stdout' >&2
	exit 1
fi

for fields in '"action":"pass"' '"Action":"fail","action":"pass"' '"Action":"pass","action":"fail"' '"Action":"fail","Action":"pass"' '"Action":"pass","Test":"TestInterruptedTrialCleansUpBeforeExiting"'; do
	printf '{"Package":"github.com/ivanhxlabs/evalspan/e2e","Test":"TestInterruptedTrialCleansUpBeforeExiting",%s}\n' "$fields" >"$tmp/bad-fields"
	status=0
	run_testcheck --mode focused --focus "$tmp/focus" "$tmp/bad-fields" || status=$?
	if [ "$status" -ne 1 ] || [ -s "$tmp/out" ] || [ ! -s "$tmp/err" ]; then
		printf 'expected invalid fields to fail without results: %s (status %s)\n' "$fields" "$status" >&2
		exit 1
	fi
done

printf '%s\n' TestTerminalTimeouts >>"$tmp/focus"
expect_fail "focused missing second test" "missing race tests" --mode focused --focus "$tmp/focus" "$tmp/events"
emit_e2e '"TestTerminalTimeouts"' '"skip"' '""' >>"$tmp/events"
expect_fail "focused rejects any skip" "unexpected skip" --mode focused --focus "$tmp/focus" "$tmp/events"

printf 'TestTerminalTimeouts\nTestPiSimultaneousRefresh\n' >"$tmp/pi-focus"
{
	emit_e2e '"TestTerminalTimeouts"' '"pass"' '""'
	emit_e2e '"TestPiSimultaneousRefresh"' '"output"' "$pi_reason"
	emit_e2e '"TestPiSimultaneousRefresh"' '"skip"' '""'
} >"$tmp/local-absence"
expect_pass "valid local Pi absence accepted locally" --mode local-focused --focus "$tmp/pi-focus" --allow-absent pi "$tmp/local-absence"
expect_fail "valid local Pi absence rejected by hosted focused" "unexpected skip" --mode focused --focus "$tmp/pi-focus" "$tmp/local-absence"

{
	emit_e2e "\"$claude_test\"" '"pass"' '""'
} >"$tmp/short-missing-setup"
expect_fail "short missing setup skip" "expected setup skip" --mode short "$tmp/short-missing-setup"

{
	emit_e2e "\"$claude_test\"" '"pass"' '""'
	emit_e2e "\"$setup_test\"" '"output"' "$setup_reason"
	emit_e2e "\"$setup_test\"" '"skip"' '""'
} >"$tmp/short-ok"
expect_pass "short exact setup skip" --mode short "$tmp/short-ok"
grep -Fxq "CI_TEST [\"github.com/ivanhxlabs/evalspan/e2e\",\"$setup_test\",\"skip\",1]" "$tmp/out"
grep -Fxq 'CI_COUNT 2' "$tmp/out"
expect_fail "full rejects setup skip" "unexpected skip" --mode full "$tmp/short-ok"
expect_fail "race rejects setup skip" "unexpected skip" --mode race "$tmp/short-ok"

for bad_reason in '""' '"    workspace_test.go:337: waits for the 120-second setup\n"' '"    workspace_test.go:337: unrelated\n"'; do
	{
		emit_e2e "\"$claude_test\"" '"pass"' '""'
		if [ "$bad_reason" != '""' ]; then
			emit_e2e "\"$setup_test\"" '"output"' "$bad_reason"
		fi
		emit_e2e "\"$setup_test\"" '"skip"' '""'
	} >"$tmp/short-bad-reason"
	expect_fail "short wrong setup skip reason $bad_reason" "unexpected skip" --mode short "$tmp/short-bad-reason"
done

{
	emit_e2e "\"$claude_test\"" '"pass"' '""'
	emit_e2e "\"$setup_test\"" '"output"' "$setup_reason"
	emit_e2e "\"$setup_test\"" '"output"' '"    workspace_test.go:338: extra line\n"'
	emit_e2e "\"$setup_test\"" '"skip"' '""'
} >"$tmp/short-extra-line"
expect_fail "short extra output line on setup skip" "unexpected skip" --mode short "$tmp/short-extra-line"

{
	emit_e2e "\"$claude_test\"" '"pass"' '""'
	emit_e2e "\"$setup_test\"" '"pass"' '""'
} >"$tmp/full-ok"
expect_fail "short rejects passing setup test" "expected setup skip" --mode short "$tmp/full-ok"
expect_pass "full complete pass" --mode full "$tmp/full-ok"
expect_pass "race complete pass" --mode race "$tmp/full-ok"

{
	emit_e2e "\"$claude_test\"" '"pass"' '""'
} >"$tmp/full-missing-setup"
expect_fail "full missing setup pass" "setup timeout did not pass" --mode full "$tmp/full-missing-setup"
expect_fail "race missing setup pass" "setup timeout did not pass" --mode race "$tmp/full-missing-setup"

{
	emit_e2e "\"$setup_test\"" '"pass"' '""'
} >"$tmp/full-missing-claude"
expect_fail "full missing claude pass" "offline Claude check did not pass" --mode full "$tmp/full-missing-claude"
expect_fail "race missing claude pass" "offline Claude check did not pass" --mode race "$tmp/full-missing-claude"

{
	cat "$tmp/full-ok"
	emit_e2e "\"$home_test\"" '"output"' "$home_reason"
	emit_e2e "\"$home_test\"" '"skip"' '""'
} >"$tmp/full-home-skip"
expect_pass "full exact home skip" --mode full "$tmp/full-home-skip"
expect_pass "race exact home skip" --mode race "$tmp/full-home-skip"

{
	cat "$tmp/short-ok"
	emit_e2e "\"$home_test\"" '"output"' "$home_reason"
	emit_e2e "\"$home_test\"" '"skip"' '""'
} >"$tmp/short-home-skip"
expect_pass "short exact home skip" --mode short "$tmp/short-home-skip"

for bad_home in '""' '"    home_test.go:535: only root\n"' '"    home_test.go:535: wrong reason\n"'; do
	{
		cat "$tmp/full-ok"
		if [ "$bad_home" != '""' ]; then
			emit_e2e "\"$home_test\"" '"output"' "$bad_home"
		fi
		emit_e2e "\"$home_test\"" '"skip"' '""'
	} >"$tmp/full-bad-home"
	expect_fail "full wrong home skip reason $bad_home" "unexpected skip" --mode full "$tmp/full-bad-home"
	expect_fail "race wrong home skip reason $bad_home" "unexpected skip" --mode race "$tmp/full-bad-home"
	{
		cat "$tmp/short-ok"
		if [ "$bad_home" != '""' ]; then
			emit_e2e "\"$home_test\"" '"output"' "$bad_home"
		fi
		emit_e2e "\"$home_test\"" '"skip"' '""'
	} >"$tmp/short-bad-home"
	expect_fail "short wrong home skip reason $bad_home" "unexpected skip" --mode short "$tmp/short-bad-home"
done

{
	cat "$tmp/full-ok"
	emit_e2e '"TestClaudeProgramEscapesOnlyForDisplay"' '"skip"' '""'
} >"$tmp/full-unexpected-skip"
expect_fail "full unexpected e2e skip" "unexpected skip" --mode full "$tmp/full-unexpected-skip"

{
	cat "$tmp/full-ok"
	emit_event '"github.com/ivanhxlabs/evalspan/tools/other"' '"TestOtherPass"' '"pass"' '""'
} >"$tmp/non-e2e-pass"
expect_pass "non-e2e passing test allowed" --mode full "$tmp/non-e2e-pass"
grep -Fxq 'CI_TEST ["github.com/ivanhxlabs/evalspan/tools/other","TestOtherPass","pass",1]' "$tmp/out"
grep -Fxq 'CI_COUNT 3' "$tmp/out"

{
	cat "$tmp/full-ok"
	emit_event '"github.com/ivanhxlabs/evalspan/tools/other"' '"TestOtherSkip"' '"skip"' '""'
} >"$tmp/non-e2e-skip"
expect_fail "full rejects non-e2e skip" "unexpected skip" --mode full "$tmp/non-e2e-skip"
expect_fail "race rejects non-e2e skip" "unexpected skip" --mode race "$tmp/non-e2e-skip"

{
	cat "$tmp/short-ok"
	emit_event '"github.com/ivanhxlabs/evalspan/tools/other"' '"TestOtherSkip"' '"skip"' '""'
} >"$tmp/short-non-e2e-skip"
expect_fail "short rejects non-e2e skip" "unexpected skip" --mode short "$tmp/short-non-e2e-skip"

printf 'TestAlpha\n' >"$tmp/alpha-focus"
{
	emit_e2e '"TestAlpha"' '"pass"' '""'
	emit_event '"github.com/ivanhxlabs/evalspan/tools/other"' '"TestOtherSkip"' '"skip"' '""'
} >"$tmp/focused-non-e2e-skip"
expect_fail "focused rejects non-e2e skip" "unexpected skip" --mode focused --focus "$tmp/alpha-focus" "$tmp/focused-non-e2e-skip"
expect_fail "local-focused rejects non-e2e skip" "unexpected skip" --mode local-focused --focus "$tmp/alpha-focus" "$tmp/focused-non-e2e-skip"

for mode in focused short full race; do
	base="$tmp/full-ok"
	args=(--mode "$mode")
	if [ "$mode" = focused ]; then
		base="$tmp/alpha-base"
		emit_e2e '"TestAlpha"' '"pass"' '""' >"$base"
		args+=(--focus "$tmp/alpha-focus")
	elif [ "$mode" = short ]; then
		base="$tmp/short-ok"
	fi

	{
		cat "$base"
		emit_e2e '"TestAlpha"' '"output"' '"WARNING: DATA RACE\n"'
	} >"$tmp/with-race"
	expect_fail "$mode rejects data race" "DATA RACE" "${args[@]}" "$tmp/with-race"

	{
		cat "$base"
		emit_e2e '"TestOther"' '"fail"' '""'
	} >"$tmp/with-fail"
	expect_fail "$mode rejects fail" "failed" "${args[@]}" "$tmp/with-fail"

	{
		cat "$base"
		printf '{"ImportPath":"github.com/ivanhxlabs/evalspan/e2e","Action":"build-fail"}\n'
	} >"$tmp/with-build-fail"
	expect_fail "$mode rejects build-fail" "failed" "${args[@]}" "$tmp/with-build-fail"

	{
		cat "$base"
		emit_e2e '"TestDup"' '"pass"' '""'
		emit_e2e '"TestDup"' '"pass"' '""'
	} >"$tmp/with-dup"
	expect_fail "$mode rejects duplicate terminal event" "duplicate terminal event" "${args[@]}" "$tmp/with-dup"

	{
		cat "$base"
		printf '%s\n%s\n' "$e2e_pkg_pass" "$e2e_pkg_pass"
	} >"$tmp/with-dup-pkg"
	expect_fail "$mode rejects duplicate package terminal event" "duplicate terminal event for package" "${args[@]}" "$tmp/with-dup-pkg"

	{
		cat "$base"
		printf '{"Action":"pass"}\n'
	} >"$tmp/with-missing-pkg"
	expect_fail "$mode rejects package-less terminal event" "missing Package" "${args[@]}" "$tmp/with-missing-pkg"
done

{
	printf '{"Time":"2026-01-01T00:00:00Z","Action":"output","Output":"hosted line\\n"}\n'
	printf '{"ImportPath":"example.org/demo","Action":"build-output","Output":"hosted compile err\\n"}\n'
	printf '{"Package":"example.org/demo","Action":"fail","FailedBuild":"example.org/demo"}\n'
} >"$tmp/dump-src"
expect_pass "dump-output prints output" --dump-output "$tmp/dump-src"
grep -Fxq 'hosted line' "$tmp/out"
grep -Fxq 'hosted compile err' "$tmp/out"
printf '{bad\n' >>"$tmp/dump-src"
expect_fail "dump-output rejects bad json" "invalid test event on line 4" --dump-output "$tmp/dump-src"

test_script="$repo_root/tools/ci/test.sh"
test_lib="$repo_root/tools/ci/test-lib.sh"
if [ ! -x "$test_script" ]; then
	echo "missing executable: $test_script" >&2
	exit 1
fi
if [ ! -f "$test_lib" ]; then
	echo "missing helper: $test_lib" >&2
	exit 1
fi

setup_fake_hosted() {
	fake_repo="$tmp/hosted-repo-$1"
	fake_runner="$tmp/hosted-runner-$1"
	fake_bin="$tmp/hosted-bin-$1"
	fake_tmp="$tmp/hosted-tmp-$1"
	fake_log="$tmp/hosted-log-$1"
	mkdir -p "$fake_repo/tools/ci" "$fake_runner/bin" "$fake_runner/harnesses/bin" "$fake_bin" "$fake_tmp"
	cp "$test_script" "$fake_repo/tools/ci/test.sh"
	cp "$test_lib" "$fake_repo/tools/ci/test-lib.sh"
	chmod +x "$fake_repo/tools/ci/test.sh"
	printf '\n TestAlpha\t\n  \n\tTestBeta \n\n' >"$fake_repo/tools/ci/race-tests.txt"

	for b in evalspan scripted-adapter fake-model; do
		printf '#!/bin/sh\nexit 0\n' >"$fake_runner/bin/$b"
		chmod +x "$fake_runner/bin/$b"
	done
	for h in claude pi codex; do
		printf '#!/bin/sh\nexit 0\n' >"$fake_runner/harnesses/bin/$h"
		chmod +x "$fake_runner/harnesses/bin/$h"
	done

	cat >"$fake_bin/go" <<'EOF'
#!/bin/sh
set -eu
cmd=$1
shift
case "$cmd" in
version)
	echo "go version $*" >>"$FAKE_LOG"
	if [ "${FAKE_NO_RACE:-0}" = 1 ]; then
		echo "	build	-compiler=gc"
	else
		echo "	build	-race=true"
	fi
	;;
test)
	echo "go test CGO=${CGO_ENABLED:-} FAST_RACE=${EVALSPAN_TEST_FAST_RACE_EXIT:-} $*" >>"$FAKE_LOG"
	if [ "${FAKE_FAIL_LIST:-0}" = 1 ] && [ "$1" = -count=1 ] && [ "$2" = -json ] && [ "$3" = -list ]; then
		printf '{"ImportPath":"github.com/ivanhxlabs/evalspan/e2e","Action":"build-output","Output":"list compile boom\\n"}\n'
		printf '{"ImportPath":"github.com/ivanhxlabs/evalspan/e2e","Action":"build-fail"}\n'
		exit 1
	fi
	if [ -n "${FAKE_LIST_EVENTS:-}" ] && [ "$1" = -count=1 ] && [ "$2" = -json ] && [ "$3" = -list ]; then
		cat "$FAKE_LIST_EVENTS"
		exit 0
	fi
	if [ "${FAKE_FAIL_TEST:-0}" = 1 ]; then
		printf '{"Package":"github.com/ivanhxlabs/evalspan/e2e","Test":"TestAlpha","Action":"output","Output":"hosted boom\\n"}\n'
		printf '{"Package":"github.com/ivanhxlabs/evalspan/e2e","Test":"TestAlpha","Action":"fail"}\n'
		exit 1
	fi
	if [ -n "${FAKE_SHARD_DIR:-}" ]; then
		pkg=""
		for arg in "$@"; do
			pkg=$arg
		done
		case "$pkg" in
		github.com/ivanhxlabs/evalspan/e2e)
			cat "$FAKE_SHARD_DIR/e2e.json"
			exit 0
			;;
		github.com/ivanhxlabs/evalspan/tools/ci/diffmap)
			cat "$FAKE_SHARD_DIR/diffmap.json"
			exit 0
			;;
		esac
	fi
	if [ -n "${FAKE_EVENTS:-}" ]; then
		cat "$FAKE_EVENTS"
		exit 0
	fi
	printf '{"Package":"github.com/ivanhxlabs/evalspan/e2e","Test":"TestAlpha","Action":"pass","Elapsed":0.5}\n'
	printf '{"Package":"github.com/ivanhxlabs/evalspan/e2e","Test":"TestBeta","Action":"pass","Elapsed":0.25}\n'
	printf '{"Package":"github.com/ivanhxlabs/evalspan/e2e","Action":"pass","Elapsed":0.75}\n'
	;;
run)
	echo "go run $*" >>"$FAKE_LOG"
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

run_fake_hosted() {
	env -i \
		PATH="$fake_bin:/usr/bin:/bin" \
		HOME="$tmp/empty-home" \
		TMPDIR="$fake_tmp" \
		RUNNER_TEMP="$fake_runner" \
		CGO_ENABLED=0 \
		FAKE_LOG="$fake_log" \
		REAL_TESTCHECK="$real_testcheck" \
		"$@" >"$tmp/hosted.out" 2>"$tmp/hosted.err"
}

assert_hosted_tmp_cleaned() {
	leftover=$(find "$fake_tmp" -mindepth 1 -maxdepth 1)
	if [ -n "$leftover" ]; then
		echo "test.sh left temporary files behind ($1): $leftover" >&2
		exit 1
	fi
}

setup_fake_hosted focused-ok
if ! run_fake_hosted EVALSPAN_TEST_FAST_RACE_EXIT=1 "$fake_repo/tools/ci/test.sh" focused; then
	printf 'expected hosted focused pass, got:\nstdout:\n%s\nstderr:\n%s\n' "$(cat "$tmp/hosted.out")" "$(cat "$tmp/hosted.err")" >&2
	exit 1
fi
grep -Fq 'go test CGO=1 FAST_RACE= -count=1 -json -race -timeout=15m -run ^(TestAlpha|TestBeta)$ ./...' "$fake_log"
grep -Fxq 'CI_TEST ["github.com/ivanhxlabs/evalspan/e2e","TestAlpha","pass",0.5]' "$tmp/hosted.out"
grep -Fxq 'CI_TEST ["github.com/ivanhxlabs/evalspan/e2e","TestBeta","pass",0.25]' "$tmp/hosted.out"
grep -Fxq 'pass github.com/ivanhxlabs/evalspan/e2e 0.75s' "$tmp/hosted.out"
grep -Fxq 'CI_COUNT 2' "$tmp/hosted.out"
assert_hosted_tmp_cleaned "focused pass"

setup_fake_hosted closed-stdout
if run_fake_hosted /bin/sh -c 'exec "$@" >&-' sh "$fake_repo/tools/ci/test.sh" focused; then
	echo 'expected hosted driver to fail with closed stdout' >&2
	exit 1
fi
assert_hosted_tmp_cleaned "closed stdout"

setup_fake_hosted custom-focus
printf 'TestGamma\n' >"$tmp/custom-focus.txt"
printf '{"Package":"github.com/ivanhxlabs/evalspan/e2e","Test":"TestGamma","Action":"pass","Elapsed":0.2}\n' >"$tmp/gamma-events"
if ! run_fake_hosted FAKE_EVENTS="$tmp/gamma-events" "$fake_repo/tools/ci/test.sh" focused "$tmp/custom-focus.txt"; then
	printf 'expected hosted custom focus pass, got:\nstdout:\n%s\nstderr:\n%s\n' "$(cat "$tmp/hosted.out")" "$(cat "$tmp/hosted.err")" >&2
	exit 1
fi
grep -Fq 'go test CGO=1 FAST_RACE= -count=1 -json -race -timeout=15m -run ^(TestGamma)$ ./...' "$fake_log"
grep -Fxq 'CI_COUNT 1' "$tmp/hosted.out"

setup_fake_hosted missing-focus
if run_fake_hosted "$fake_repo/tools/ci/test.sh" focused "$tmp/no-such-focus"; then
	echo 'expected test.sh focused to reject missing focus file' >&2
	exit 1
fi
grep -Fq 'missing race test selection' "$tmp/hosted.err"
if [ -f "$fake_log" ] && grep -Fq 'go test' "$fake_log"; then
	echo 'test.sh ran go test on missing focus file' >&2
	exit 1
fi

setup_fake_hosted empty-focus
printf '\n  \n' >"$tmp/blank-focus.txt"
if run_fake_hosted "$fake_repo/tools/ci/test.sh" focused "$tmp/blank-focus.txt"; then
	echo 'expected test.sh focused to reject empty focus file' >&2
	exit 1
fi
grep -Fq 'empty race selection' "$tmp/hosted.err"

setup_fake_hosted partial-focus
printf '#!/bin/sh\necho TestAlpha\nexit 9\n' >"$fake_bin/awk"
chmod +x "$fake_bin/awk"
status=0
run_fake_hosted "$fake_repo/tools/ci/test.sh" focused || status=$?
test_status=0
grep -Fq 'go test' "$fake_log" || test_status=$?
if [ "$status" -ne 9 ] || [ "$test_status" -ne 1 ]; then
	echo 'expected focus processing failure to stop the driver before go test' >&2
	exit 1
fi

setup_fake_hosted focused-no-race
if run_fake_hosted FAKE_NO_RACE=1 "$fake_repo/tools/ci/test.sh" focused; then
	echo 'expected test.sh focused to reject non-race binary' >&2
	exit 1
fi
grep -Fq 'not built with -race' "$tmp/hosted.err"
if grep -Fq 'go test' "$fake_log"; then
	echo 'test.sh focused ran go test with non-race binary' >&2
	exit 1
fi

setup_fake_hosted race-no-race
if run_fake_hosted FAKE_NO_RACE=1 "$fake_repo/tools/ci/test.sh" race; then
	echo 'expected test.sh race to reject non-race binary' >&2
	exit 1
fi
grep -Fq 'not built with -race' "$tmp/hosted.err"

setup_fake_hosted race-ok
if ! run_fake_hosted FAKE_EVENTS="$tmp/full-ok" "$fake_repo/tools/ci/test.sh" race; then
	printf 'expected hosted race pass, got:\nstdout:\n%s\nstderr:\n%s\n' "$(cat "$tmp/hosted.out")" "$(cat "$tmp/hosted.err")" >&2
	exit 1
fi
grep -Fq 'go test CGO=1 FAST_RACE=1 -count=1 -json -race -timeout=25m ./...' "$fake_log"
grep -Fxq 'CI_COUNT 2' "$tmp/hosted.out"

setup_fake_hosted short-ok
if ! run_fake_hosted EVALSPAN_TEST_FAST_RACE_EXIT=1 FAKE_NO_RACE=1 FAKE_EVENTS="$tmp/short-ok" "$fake_repo/tools/ci/test.sh" short; then
	printf 'expected hosted short pass, got:\nstdout:\n%s\nstderr:\n%s\n' "$(cat "$tmp/hosted.out")" "$(cat "$tmp/hosted.err")" >&2
	exit 1
fi
grep -Fq 'go test CGO=0 FAST_RACE= -count=1 -json -short ./...' "$fake_log"
grep -Fxq 'CI_COUNT 2' "$tmp/hosted.out"

mkdir -p "$tmp/shard-run-1" "$tmp/shard-run-2" "$tmp/shard-run-3"
{
	emit_e2e "\"$claude_test\"" '"pass"' '""'
	emit_e2e '"TestSharedName"' '"pass"' '""'
	printf '%s\n' "$e2e_pkg_pass"
} >"$tmp/shard-run-1/e2e.json"
{
	emit_event '"github.com/ivanhxlabs/evalspan/tools/ci/diffmap"' '"TestSharedName"' '"pass"' '""'
	printf '%s\n' "$diffmap_pkg_pass"
} >"$tmp/shard-run-1/diffmap.json"
{
	emit_e2e "\"$setup_test\"" '"output"' "$setup_reason"
	emit_e2e "\"$setup_test\"" '"skip"' '""'
	emit_e2e '"TestZeta"' '"pass"' '""'
	printf '%s\n' "$e2e_pkg_pass"
} >"$tmp/shard-run-2/e2e.json"
{
	emit_e2e "\"$home_test\"" '"output"' "$home_reason"
	emit_e2e "\"$home_test\"" '"skip"' '""'
	printf '%s\n' "$e2e_pkg_pass"
} >"$tmp/shard-run-3/e2e.json"
{
	emit_event '"github.com/ivanhxlabs/evalspan/tools/ci/diffmap"' '"TestDiffMap"' '"pass"' '""'
	printf '%s\n' "$diffmap_pkg_pass"
} >"$tmp/shard-run-3/diffmap.json"

setup_fake_hosted short-shard1-env
if ! run_fake_hosted SHARD=1/3 FAKE_NO_RACE=1 FAKE_LIST_EVENTS="$tmp/list-events" FAKE_SHARD_DIR="$tmp/shard-run-1" "$fake_repo/tools/ci/test.sh" short; then
	printf 'expected sharded short 1/3 pass, got:\nstdout:\n%s\nstderr:\n%s\n' "$(cat "$tmp/hosted.out")" "$(cat "$tmp/hosted.err")" >&2
	exit 1
fi
grep -Fq "go test CGO=0 FAST_RACE= -count=1 -json -list ^Test ./..." "$fake_log"
grep -Fq "go test CGO=0 FAST_RACE= -count=1 -json -short -run ^($claude_test|TestSharedName)$ github.com/ivanhxlabs/evalspan/e2e" "$fake_log"
grep -Fq 'go test CGO=0 FAST_RACE= -count=1 -json -short -run ^(TestSharedName)$ github.com/ivanhxlabs/evalspan/tools/ci/diffmap' "$fake_log"
grep -Fxq 'CI_COUNT 3' "$tmp/hosted.out"
assert_hosted_tmp_cleaned "sharded short 1/3"

setup_fake_hosted short-shard2-flag
if ! run_fake_hosted FAKE_NO_RACE=1 FAKE_LIST_EVENTS="$tmp/list-events" FAKE_SHARD_DIR="$tmp/shard-run-2" "$fake_repo/tools/ci/test.sh" --shard 2/3 short; then
	printf 'expected sharded short 2/3 pass, got:\nstdout:\n%s\nstderr:\n%s\n' "$(cat "$tmp/hosted.out")" "$(cat "$tmp/hosted.err")" >&2
	exit 1
fi
grep -Fq "go test CGO=0 FAST_RACE= -count=1 -json -short -run ^($setup_test|TestZeta)$ github.com/ivanhxlabs/evalspan/e2e" "$fake_log"
if grep -Fq 'tools/ci/diffmap' "$fake_log"; then
	echo 'shard 2/3 should not run package with zero assigned tests' >&2
	exit 1
fi
grep -Fxq 'CI_COUNT 2' "$tmp/hosted.out"

setup_fake_hosted short-shard3-flag
if ! run_fake_hosted FAKE_NO_RACE=1 FAKE_LIST_EVENTS="$tmp/list-events" FAKE_SHARD_DIR="$tmp/shard-run-3" "$fake_repo/tools/ci/test.sh" short --shard=3/3; then
	printf 'expected sharded short 3/3 pass, got:\nstdout:\n%s\nstderr:\n%s\n' "$(cat "$tmp/hosted.out")" "$(cat "$tmp/hosted.err")" >&2
	exit 1
fi
grep -Fq "go test CGO=0 FAST_RACE= -count=1 -json -short -run ^($home_test)$ github.com/ivanhxlabs/evalspan/e2e" "$fake_log"
grep -Fq 'go test CGO=0 FAST_RACE= -count=1 -json -short -run ^(TestDiffMap)$ github.com/ivanhxlabs/evalspan/tools/ci/diffmap' "$fake_log"
grep -Fxq 'CI_COUNT 2' "$tmp/hosted.out"

setup_fake_hosted short-shard-missing-test
mkdir -p "$tmp/shard-run-drop"
{
	emit_e2e "\"$claude_test\"" '"pass"' '""'
	printf '%s\n' "$e2e_pkg_pass"
} >"$tmp/shard-run-drop/e2e.json"
cp "$tmp/shard-run-1/diffmap.json" "$tmp/shard-run-drop/diffmap.json"
if run_fake_hosted SHARD=1/3 FAKE_NO_RACE=1 FAKE_LIST_EVENTS="$tmp/list-events" FAKE_SHARD_DIR="$tmp/shard-run-drop" "$fake_repo/tools/ci/test.sh" short; then
	echo 'expected sharded short to fail when a test is dropped' >&2
	exit 1
fi
grep -Fq 'missing expected tests' "$tmp/hosted.err"
assert_hosted_tmp_cleaned "sharded short dropped test"

setup_fake_hosted short-shard-list-fail
if run_fake_hosted SHARD=1/3 FAKE_NO_RACE=1 FAKE_FAIL_LIST=1 "$fake_repo/tools/ci/test.sh" short; then
	echo 'expected sharded short to fail when go test -list fails' >&2
	exit 1
fi
grep -Fq 'list compile boom' "$tmp/hosted.err"
assert_hosted_tmp_cleaned "sharded short list failure"

setup_fake_hosted shard-on-full-rejected
if run_fake_hosted SHARD=1/3 FAKE_NO_RACE=1 "$fake_repo/tools/ci/test.sh" full; then
	echo 'expected test.sh full to reject SHARD' >&2
	exit 1
fi
grep -Fq 'sharding is only supported in short mode' "$tmp/hosted.err"

setup_fake_hosted shard-conflict-rejected
if run_fake_hosted SHARD=1/3 FAKE_NO_RACE=1 "$fake_repo/tools/ci/test.sh" --shard 2/3 short; then
	echo 'expected test.sh to reject conflicting SHARD and --shard' >&2
	exit 1
fi
grep -Fq 'conflicting SHARD and --shard' "$tmp/hosted.err"

setup_fake_hosted shard-empty-flag-rejected
if run_fake_hosted FAKE_NO_RACE=1 "$fake_repo/tools/ci/test.sh" --shard "" short; then
	echo 'expected test.sh to reject empty --shard flag' >&2
	exit 1
fi
grep -Fq 'empty value for --shard' "$tmp/hosted.err"
if run_fake_hosted FAKE_NO_RACE=1 "$fake_repo/tools/ci/test.sh" --shard= short; then
	echo 'expected test.sh to reject empty --shard= flag' >&2
	exit 1
fi
grep -Fq 'empty value for --shard' "$tmp/hosted.err"

(
	cd "$repo_root"
	GOPROXY=off GONOPROXY=none GOSUMDB=off GOTOOLCHAIN=local \
		EVALSPAN_BIN=/bin/sh EVALSPAN_SCRIPTED_ADAPTER=/bin/sh EVALSPAN_FAKE_MODEL=/bin/sh \
		go test -count=1 -json -list '^Test' ./... >"$tmp/real-list-events"
)
list_inventory "$tmp/real-list-events" >"$tmp/real-inventory"
check_real_partitions() {
	diff -u "$tmp/real-inventory" "$1" && diff -u "$tmp/real-inventory" "$2"
}
assert_exact_partition real-repo "$tmp/real-list-events" 2 "$tmp/real-full-2.sorted"
assert_exact_partition real-repo "$tmp/real-list-events" 3 "$tmp/real-full-3.sorted"
check_real_partitions "$tmp/real-full-2.sorted" "$tmp/real-full-3.sorted"
for total in 2 3; do
	grep -Fxv 'github.com/ivanhxlabs/evalspan/tools/ci/diffmap	TestDiffMap' "$tmp/real-full-$total.sorted" >"$tmp/dropped-$total"
done
cp "$tmp/real-full-2.sorted" "$tmp/extra"
printf 'github.com/ivanhxlabs/evalspan/tools/ci/diffmap\tTestUnexpected\n' >>"$tmp/extra"
cp "$tmp/real-full-3.sorted" "$tmp/duplicate"
tail -n 1 "$tmp/real-full-3.sorted" >>"$tmp/duplicate"
expect_inventory_mismatch() {
	local status=0
	check_real_partitions "$tmp/$1" "$tmp/$2" >/dev/null || status=$?
	if [ "$status" -ne 1 ]; then
		echo "expected inventory mismatch for $1 and $2, got status $status" >&2
		exit 1
	fi
}
expect_inventory_mismatch dropped-2 dropped-3
expect_inventory_mismatch extra real-full-3.sorted
expect_inventory_mismatch real-full-2.sorted duplicate

has_short_sentinels() {
	grep -Fxq "github.com/ivanhxlabs/evalspan/e2e	$claude_test" "$1" &&
		grep -Fxq "github.com/ivanhxlabs/evalspan/e2e	$setup_test" "$1"
}
has_short_sentinels "$tmp/real-inventory"
grep -Fxq 'github.com/ivanhxlabs/evalspan/tools/ci/diffmap	TestDiffMap' "$tmp/real-inventory"
for sentinel in "$claude_test" "$setup_test"; do
	entry="github.com/ivanhxlabs/evalspan/e2e	$sentinel"
	grep -Fxv "$entry" "$tmp/real-inventory" >"$tmp/missing-sentinel"
	cp "$tmp/missing-sentinel" "$tmp/renamed-sentinel"
	printf '%sExtra\n' "$entry" >>"$tmp/renamed-sentinel"
	for variant in missing renamed; do
		status=0
		has_short_sentinels "$tmp/$variant-sentinel" || status=$?
		if [ "$status" -ne 1 ]; then
			echo "expected $variant $sentinel to fail inventory validation, got status $status" >&2
			exit 1
		fi
	done
done

setup_fake_hosted full-ok
if ! run_fake_hosted EVALSPAN_TEST_FAST_RACE_EXIT=1 FAKE_NO_RACE=1 FAKE_EVENTS="$tmp/full-ok" "$fake_repo/tools/ci/test.sh" full; then
	printf 'expected hosted full pass, got:\nstdout:\n%s\nstderr:\n%s\n' "$(cat "$tmp/hosted.out")" "$(cat "$tmp/hosted.err")" >&2
	exit 1
fi
grep -Fq 'go test CGO=0 FAST_RACE= -count=1 -json -timeout=20m ./...' "$fake_log"
grep -Fxq 'CI_COUNT 2' "$tmp/hosted.out"

setup_fake_hosted local-absence-rejected
if run_fake_hosted FAKE_EVENTS="$tmp/local-absence" "$fake_repo/tools/ci/test.sh" focused "$tmp/pi-focus"; then
	echo 'expected hosted test.sh focused to reject valid local harness absence' >&2
	exit 1
fi
grep -Fq 'unexpected skip' "$tmp/hosted.err"
assert_hosted_tmp_cleaned "hosted rejection"

setup_fake_hosted missing-harness
rm -f "$fake_runner/harnesses/bin/pi"
if run_fake_hosted "$fake_repo/tools/ci/test.sh" short; then
	echo 'expected test.sh to reject missing harness executable' >&2
	exit 1
fi
grep -Fq 'missing executable' "$tmp/hosted.err"

setup_fake_hosted unknown-mode
if run_fake_hosted "$fake_repo/tools/ci/test.sh" local-focused; then
	echo 'expected test.sh to reject local-focused mode' >&2
	exit 1
fi
grep -Fq 'unknown test mode' "$tmp/hosted.err"

setup_fake_hosted fail-test
if run_fake_hosted FAKE_FAIL_TEST=1 "$fake_repo/tools/ci/test.sh" focused; then
	echo 'expected test.sh to fail when go test fails' >&2
	exit 1
fi
grep -Fq 'hosted boom' "$tmp/hosted.err"
assert_hosted_tmp_cleaned "test failure"

export GITHUB_STEP_SUMMARY="$tmp/summary"
printf '%s\n' '{"jobs":[{"name":"Test on macos-15","conclusion":"success"},{"name":"Race detector on macos-15","conclusion":"failure"},{"name":"Lint","conclusion":"timed_out"},{"name":"Cross-build","conclusion":"skipped"}]}' | "$repo_root/tools/ci/nightly.sh"
grep -Fxq '## Nightly Go jobs without a successful result' "$tmp/summary"
grep -Fxq -- '- Cross-build: skipped' "$tmp/summary"
grep -Fxq -- '- Race detector on macos-15: failure' "$tmp/summary"
grep -Fxq -- '- Lint: timed_out' "$tmp/summary"
if grep -Fq 'Test on macos-15' "$tmp/summary"; then exit 1; fi
