#!/bin/sh
set -eu
cd "$(dirname "$0")"

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
printf '%s\n' TestInterruptedTrialCleansUpBeforeExiting > "$tmp/focus"
check() {
	jq -ser --arg mode "$1" --rawfile focus "$tmp/focus" -f results.jq "$tmp/events"
}
reject() {
	if check "$1" > /dev/null 2> "$tmp/error"; then
		echo "expected rejection: $2" >&2
		exit 1
	fi
	grep -Fq "$2" "$tmp/error"
}

fixture() {
	jq -nc --arg test "$1" --arg action "$2" '{Package:"github.com/ivanhxlabs/evalspan/e2e", Test:$test, Action:$action, Elapsed:1}'
}

printf '%s\n' '{"Package":"github.com/ivanhxlabs/evalspan/e2e","Action":"pass","Elapsed":0.01}' > "$tmp/events"
reject focused 'missing race tests'
fixture TestInterruptedTrialCleansUpBeforeExiting pass >> "$tmp/events"
check focused > "$tmp/output"
grep -Fq 'TestInterruptedTrialCleansUpBeforeExiting' "$tmp/output"
printf '%s\n' TestTerminalTimeouts >> "$tmp/focus"
reject focused 'missing race tests'
fixture TestTerminalTimeouts skip >> "$tmp/events"
reject focused 'unexpected skips'

setup=TestASetupScriptThatRunsPastTwoMinutesIsASetupError
fixture TestACaseRunsOnClaudeCode pass > "$tmp/events"
reject short 'expected setup skip'
fixture "$setup" skip >> "$tmp/events"
check short > /dev/null
reject full 'unexpected skips'
fixture TestACaseRunsOnClaudeCode pass > "$tmp/events"
reject full 'setup timeout did not pass'
fixture "$setup" pass >> "$tmp/events"
check full > /dev/null
fixture TestClaudeProgramEscapesOnlyForDisplay skip >> "$tmp/events"
reject full 'unexpected skips'
fixture "$setup" pass > "$tmp/events"
reject full 'offline Claude check did not pass'

export GITHUB_STEP_SUMMARY="$tmp/summary"
printf '%s\n' '{"jobs":[{"name":"Test on macos-15","conclusion":"success"},{"name":"Race detector on macos-15","conclusion":"failure"},{"name":"Lint","conclusion":"timed_out"},{"name":"Cross-build","conclusion":"skipped"}]}' | ./nightly.sh
grep -Fxq '## Nightly Go jobs without a successful result' "$tmp/summary"
grep -Fxq -- '- Cross-build: skipped' "$tmp/summary"
grep -Fxq -- '- Race detector on macos-15: failure' "$tmp/summary"
grep -Fxq -- '- Lint: timed_out' "$tmp/summary"
if grep -Fq 'Test on macos-15' "$tmp/summary"; then exit 1; fi
