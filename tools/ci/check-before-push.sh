#!/bin/bash
set -euo pipefail
unset CDPATH

script_dir=$(cd "$(dirname "$0")" && pwd -P)
repo_root=$(cd "$script_dir/../.." && pwd -P)
# shellcheck source=linux-lib.sh
. "$script_dir/linux-lib.sh"

base_arg=""
selector_arg=""
require_linux_flag=0

while [ "$#" -gt 0 ]; do
	case "$1" in
	--base)
		base_arg=${2:?missing value for --base}
		shift 2
		;;
	--selector)
		selector_arg=${2:?missing value for --selector}
		shift 2
		;;
	--require-linux)
		require_linux_flag=1
		shift
		;;
	-h|--help)
		echo "usage: tools/ci/check-before-push.sh [--base REF] [--selector PATTERN] [--require-linux]"
		exit 0
		;;
	*)
		echo "usage: tools/ci/check-before-push.sh [--base REF] [--selector PATTERN] [--require-linux]" >&2
		exit 2
		;;
	esac
done

cd "$repo_root"

rev=$(git rev-parse --verify HEAD)

if [ -n "$base_arg" ]; then
	if ! git rev-parse --verify "${base_arg}^{commit}" >/dev/null 2>&1; then
		echo "unknown base ref: $base_arg" >&2
		exit 1
	fi
	base_ref=$base_arg
elif git rev-parse --verify 'origin/main^{commit}' >/dev/null 2>&1; then
	base_ref=origin/main
elif git rev-parse --verify 'main^{commit}' >/dev/null 2>&1; then
	base_ref=main
else
	echo "could not resolve default base ref (origin/main or main); pass --base REF" >&2
	exit 1
fi

commands=()
platforms=()
skips=()
failures=()
changed_paths=0
require_linux=0
selector=""
reasons=""

print_summary() {
	local result=$1
	echo "=== check-before-push summary ==="
	echo "revision: $rev"
	echo "base: $base_ref"
	echo "changed_paths: $changed_paths"
	if [ "$require_linux" -eq 1 ]; then
		echo "require_linux: yes (reasons: ${reasons:-none})"
	else
		echo "require_linux: no"
	fi
	echo "selector: ${selector:-<none>}"
	echo "commands:"
	if [ "${#commands[@]}" -eq 0 ]; then
		echo "  - <none>"
	else
		for c in "${commands[@]}"; do
			echo "  - $c"
		done
	fi
	echo "platforms:"
	if [ "${#platforms[@]}" -eq 0 ]; then
		echo "  - <none>"
	else
		for p in "${platforms[@]}"; do
			echo "  - $p"
		done
	fi
	echo "skips:"
	if [ "${#skips[@]}" -eq 0 ]; then
		echo "  - none"
	else
		for s in "${skips[@]}"; do
			echo "  - $s"
		done
	fi
	echo "failures:"
	if [ "${#failures[@]}" -eq 0 ]; then
		echo "  - none"
	else
		for f in "${failures[@]}"; do
			echo "  - $f"
		done
	fi
	echo "result: $result"
}

if [ -n "$(git status --porcelain)" ]; then
	failures+=("working tree has uncommitted or untracked changes; commit, clean, or stash so macOS and Linux test the exact same Git revision ($rev)")
	print_summary FAIL >&2
	exit 1
fi

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

export GOFLAGS=-mod=readonly GOWORK=off GOTOOLCHAIN=local
export GOPROXY=off GONOPROXY=none GOSUMDB=off

commands+=("git diff --check ${base_ref}...HEAD")
echo "check-before-push: git diff --check ${base_ref}...HEAD"
if ! git diff --check "${base_ref}...HEAD"; then
	failures+=("git diff --check ${base_ref}...HEAD failed")
	print_summary FAIL >&2
	exit 1
fi

commands+=("tools/ci/check.sh")
echo "check-before-push: tools/ci/check.sh"
check_log="$tmp/check.log"
check_rc=0
"$script_dir/check.sh" >"$check_log" 2>&1 || check_rc=$?
cat "$check_log"
while IFS= read -r skip_line; do
	skips+=("check.sh: $skip_line")
done < <(grep '^skipped: ' "$check_log" || true)
if [ "$check_rc" -ne 0 ]; then
	failures+=("tools/ci/check.sh exited $check_rc")
	print_summary FAIL >&2
	exit 1
fi

diff_list="$tmp/changed-paths.txt"
commands+=("git diff --name-only ${base_ref}...HEAD")
git diff --name-only "${base_ref}...HEAD" >"$diff_list"

diffmap_args=(--paths-file "$diff_list" --format kv)
if [ -n "$selector_arg" ]; then
	diffmap_args+=(--selector "$selector_arg")
fi
if [ "$require_linux_flag" -eq 1 ]; then
	diffmap_args+=(--require-linux)
fi

commands+=("go run ./tools/ci/diffmap ${diffmap_args[*]}")
diffmap_out="$tmp/diffmap.kv"
if ! go run ./tools/ci/diffmap "${diffmap_args[@]}" >"$diffmap_out"; then
	failures+=("tools/ci/diffmap failed")
	print_summary FAIL >&2
	exit 1
fi

while IFS='=' read -r k v; do
	case "$k" in
	changed_paths) changed_paths=$v ;;
	require_linux) require_linux=$v ;;
	selector) selector=$v ;;
	reasons) reasons=$v ;;
	esac
done <"$diffmap_out"

host_os=$(uname -s)
host_arch=$(uname -m)
go_arch=$(linux_go_arch "$host_arch" 2>/dev/null || echo "$host_arch")
case "$host_os" in
Darwin) host_platform="darwin/$go_arch" ;;
Linux) host_platform="linux/$go_arch" ;;
*) host_platform="$host_os/$go_arch" ;;
esac

run_local_selected() {
	local build_bin="$tmp/bin"
	mkdir -p "$build_bin"
	commands+=("CGO_ENABLED=0 go build -trimpath -o $build_bin/ ./cmd/...")
	echo "check-before-push: building executables for $host_platform at $rev"
	if ! CGO_ENABLED=0 go build -trimpath -o "$build_bin/" ./cmd/...; then
		failures+=("$host_platform build failed")
		platforms+=("$host_platform: failed (build)")
		return 1
	fi

	local events="$tmp/local-selected.json"
	local tc_out="$tmp/local-testcheck.out"
	commands+=("go test -count=1 -json -timeout=20m -run '$selector' ./e2e")
	echo "check-before-push: $host_platform: go test -count=1 -json -timeout=20m -run '$selector' ./e2e"
	if ! EVALSPAN_BIN="$build_bin/evalspan" \
		EVALSPAN_SCRIPTED_ADAPTER="$build_bin/scripted-adapter" \
		EVALSPAN_FAKE_MODEL="$build_bin/fake-model" \
		go test -count=1 -json -timeout=20m -run "$selector" ./e2e >"$events"; then
		go run ./tools/ci/testcheck --dump-output "$events" >&2 || true
		failures+=("$host_platform selected tests failed ($selector)")
		platforms+=("$host_platform: failed")
		return 1
	fi
	if ! go run ./tools/ci/testcheck --mode selected "$events" >"$tc_out" 2>&1; then
		cat "$tc_out" >&2
		if grep -Fq 'unexpected skip:' "$tc_out"; then
			skips+=("$host_platform: $(tr '\n' ' ' <"$tc_out")")
		fi
		failures+=("$host_platform selected testcheck failed: $(tr '\n' ' ' <"$tc_out")")
		platforms+=("$host_platform: failed (testcheck)")
		return 1
	fi
	cat "$tc_out"
	platforms+=("$host_platform: passed ($(cat "$tc_out"))")
	return 0
}

run_linux_runner() {
	local linux_log="$tmp/linux.log"
	local linux_rc=0
	commands+=("tools/ci/test-linux.sh --rev $rev --selector '$selector'")
	echo "check-before-push: linux: tools/ci/test-linux.sh --rev $rev --selector '$selector'"
	"$script_dir/test-linux.sh" --rev "$rev" --selector "$selector" >"$linux_log" 2>&1 || linux_rc=$?
	cat "$linux_log"

	local cov_line
	cov_line=$(grep '^linux-runner: coverage=' "$linux_log" | head -n 1 || true)
	local label="linux"
	if [ -n "$cov_line" ]; then
		label=${cov_line#linux-runner: coverage=}
	fi

	if [ "$linux_rc" -ne 0 ]; then
		if grep -Fq 'unexpected skip:' "$linux_log"; then
			skips+=("$label: $(grep 'unexpected skip:' "$linux_log" | head -n 1)")
		fi
		failures+=("Linux verification required and failed/unavailable (exit $linux_rc); stop and request an explicit maintainer decision before pushing")
		platforms+=("$label: failed (exit $linux_rc)")
		return 1
	fi
	platforms+=("$label: passed")
	return 0
}

if [ "$require_linux" -eq 1 ] && [ "${#skips[@]}" -gt 0 ]; then
	failures+=("tools/ci/check.sh skipped required focused race tests (${#skips[@]} skipped)")
fi

if [ "$host_os" = Linux ]; then
	if [ "$require_linux" -eq 1 ]; then
		run_linux_runner || true
		platforms+=("darwin: unavailable (running on Linux host)")
		failures+=("macOS verification is required for two-platform changes and is unavailable on a Linux host; run on macOS with Lima or stop and request an explicit maintainer decision before pushing")
	elif [ -n "$selector" ]; then
		run_local_selected || true
	else
		platforms+=("$host_platform: local check passed (no Linux-required diff)")
	fi
else
	if [ -n "$selector" ]; then
		run_local_selected || true
	else
		platforms+=("$host_platform: local check passed (no Linux-required diff)")
	fi
	if [ "$require_linux" -eq 1 ]; then
		run_linux_runner || true
	fi
fi

if [ "${#failures[@]}" -gt 0 ]; then
	print_summary FAIL >&2
	exit 1
fi

print_summary PASS
