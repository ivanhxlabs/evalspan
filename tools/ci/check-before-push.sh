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
	base_ref=$base_arg
elif git show-ref --verify --quiet refs/remotes/origin/main; then
	base_ref=origin/main
else
	status=$?
	if [ "$status" -ne 1 ]; then exit "$status"; fi
	base_ref=main
fi
base_rev=$(git rev-parse --verify --end-of-options "${base_ref}^{commit}")
range="${base_rev}...${rev}"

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

require_pinned_checkout() {
	local changes current
	changes=$(git status --porcelain -uall)
	current=$(git rev-parse --verify HEAD)
	if [ -n "$changes" ]; then
		failures+=("working tree has uncommitted or untracked changes; commit, clean, or stash so macOS and Linux test the exact same Git revision ($rev)")
	elif [ "$current" != "$rev" ]; then
		failures+=("HEAD changed during verification: $rev to $current")
	else
		return 0
	fi
	print_summary FAIL >&2
	exit 1
}
require_pinned_checkout

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

export GOFLAGS=-mod=readonly GOWORK=off GOTOOLCHAIN=local
export GOPROXY=off GONOPROXY=none GOSUMDB=off

commands+=("git diff --check $range")
echo "check-before-push: git diff --check $range"
if ! git diff --check "$range"; then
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
while IFS= read -r line; do
	case "$line" in skipped:*) skips+=("check.sh: $line") ;; esac
done <"$check_log"
if [ "$check_rc" -ne 0 ]; then
	failures+=("tools/ci/check.sh exited $check_rc")
	print_summary FAIL >&2
	exit 1
fi

require_pinned_checkout
diff_list="$tmp/changed-paths.txt"
commands+=("git diff --no-renames --name-only $range")
git diff --no-renames --name-only "$range" >"$diff_list"
mkdir "$tmp/repo"
git archive --format=tar "$rev" | tar -C "$tmp/repo" -xf -
cd "$tmp/repo"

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

require_linux=""
while IFS='=' read -r k v; do
	case "$k" in
	changed_paths) changed_paths=$v ;;
	require_linux) require_linux=$v ;;
	selector) selector=$v ;;
	reasons) reasons=$v ;;
	esac
done <"$diffmap_out"
case "$require_linux:$selector" in
0:*|1:?*) ;;
*) echo 'invalid or incomplete diffmap result' >&2; exit 1 ;;
esac

host_os=$(uname -s)
host_arch=$(uname -m)
go_arch=$(linux_go_arch "$host_arch")
case "$host_os" in
Darwin) host_platform="darwin/$go_arch" ;;
Linux) host_platform="linux/$go_arch" ;;
*) echo "unsupported host OS: $host_os" >&2; exit 1 ;;
esac

run_local_selected() {
	local build_bin="$tmp/bin"
	mkdir -p "$build_bin"
	commands+=("CGO_ENABLED=0 go build -trimpath -o $build_bin/ ./cmd/...")
	echo "check-before-push: building executables for $host_platform at $rev"
	if ! CGO_ENABLED=0 go build -trimpath -o "$build_bin/" ./cmd/...; then
		failures+=("$host_platform build failed")
		platforms+=("$host_platform: failed (build)")
		print_summary FAIL >&2
		exit 1
	fi

	local events="$tmp/local-selected.json"
	local tc_out="$tmp/local-testcheck.out"
	commands+=("go test -count=1 -json -timeout=20m -run '$selector' ./e2e")
	echo "check-before-push: $host_platform: go test -count=1 -json -timeout=20m -run '$selector' ./e2e"
	if ! EVALSPAN_BIN="$build_bin/evalspan" \
		EVALSPAN_SCRIPTED_ADAPTER="$build_bin/scripted-adapter" \
		EVALSPAN_FAKE_MODEL="$build_bin/fake-model" \
		go test -count=1 -json -timeout=20m -run "$selector" ./e2e >"$events"; then
		go run ./tools/ci/testcheck --dump-output "$events" >&2
		failures+=("$host_platform selected tests failed ($selector)")
		platforms+=("$host_platform: failed")
		print_summary FAIL >&2
		exit 1
	fi
	if ! go run ./tools/ci/testcheck --mode selected --selector "$selector" "$events" >"$tc_out" 2>&1; then
		cat "$tc_out" >&2
		if grep -q '^SELECTED_SKIP:' "$tc_out"; then
			skips+=("$host_platform: $(tr '\n' ' ' <"$tc_out")")
		fi
		failures+=("$host_platform selected testcheck failed: $(tr '\n' ' ' <"$tc_out")")
		platforms+=("$host_platform: failed (testcheck)")
		print_summary FAIL >&2
		exit 1
	fi
	cat "$tc_out"
	platforms+=("$host_platform: passed ($(cat "$tc_out"))")
	return 0
}

run_linux_runner() {
	local linux_log="$tmp/linux.log"
	local linux_rc=0
	commands+=("tools/ci/test-linux.sh --rev $rev --selector '$selector' --require-ubuntu")
	echo "check-before-push: linux: tools/ci/test-linux.sh --rev $rev --selector '$selector' --require-ubuntu"
	"$script_dir/test-linux.sh" --rev "$rev" --selector "$selector" --require-ubuntu >"$linux_log" 2>&1 || linux_rc=$?
	cat "$linux_log"

	local cov_line
	cov_line=$(awk '/^linux-runner: coverage=/ { print; exit }' "$linux_log")
	local label="linux"
	if [ -n "$cov_line" ]; then
		label=${cov_line#linux-runner: coverage=}
	fi

	if [ "$linux_rc" -ne 0 ]; then
		if grep -q '^SELECTED_SKIP:' "$linux_log"; then
			skips+=("$label: $(grep -m 1 '^SELECTED_SKIP:' "$linux_log")")
		fi
		failures+=("Linux verification required and failed/unavailable (exit $linux_rc); stop and request an explicit maintainer decision before pushing")
		platforms+=("$label: failed (exit $linux_rc)")
		print_summary FAIL >&2
		exit 1
	fi
	platforms+=("$label: passed")
	return 0
}

if [ "$require_linux" -eq 1 ] && [ "${#skips[@]}" -gt 0 ]; then
	failures+=("tools/ci/check.sh skipped required focused race tests (${#skips[@]} skipped)")
	print_summary FAIL >&2
	exit 1
fi

if [ "$host_os" = Linux ] && [ "$require_linux" -eq 1 ]; then
	platforms+=("darwin: unavailable (running on Linux host)")
	failures+=("macOS verification is required for two-platform changes and is unavailable on a Linux host; run on macOS with Lima or stop and request an explicit maintainer decision before pushing")
elif [ -n "$selector" ]; then
	run_local_selected
else
	platforms+=("$host_platform: local check passed (no Linux-required diff)")
fi
cd "$repo_root"
if [ "$require_linux" -eq 1 ]; then
	require_pinned_checkout
	run_linux_runner
fi
require_pinned_checkout

if [ "${#failures[@]}" -gt 0 ]; then
	print_summary FAIL >&2
	exit 1
fi

print_summary PASS
