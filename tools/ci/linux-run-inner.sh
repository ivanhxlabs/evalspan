#!/bin/bash
set -euo pipefail
unset CDPATH

repo_dir=""
state_dir=""
rev="unknown"
selector=""
race_mode=0

while [ "$#" -gt 0 ]; do
	case "$1" in
	--repo)
		repo_dir=${2:?missing value for --repo}
		shift 2
		;;
	--state-dir)
		state_dir=${2:?missing value for --state-dir}
		shift 2
		;;
	--rev)
		rev=${2:?missing value for --rev}
		shift 2
		;;
	--selector)
		selector=${2:?missing value for --selector}
		shift 2
		;;
	--race)
		race_mode=1
		shift
		;;
	*)
		echo "usage: linux-run-inner.sh --repo DIR --state-dir DIR [--rev REV] [--selector PATTERN] [--race]" >&2
		exit 2
		;;
	esac
done

if [ -z "$repo_dir" ] || [ -z "$state_dir" ]; then
	echo "usage: linux-run-inner.sh --repo DIR --state-dir DIR [--rev REV] [--selector PATTERN] [--race]" >&2
	exit 2
fi

if [ -d "$state_dir/go/bin" ]; then
	export PATH="$state_dir/go/bin:$PATH"
fi
if [ -d "$state_dir/node/bin" ]; then
	export PATH="$state_dir/node/bin:$PATH"
fi
if [ -d "$state_dir/gomodcache" ] && [ -z "${GOMODCACHE:-}" ]; then
	export GOMODCACHE="$state_dir/gomodcache"
fi
if [ -d "$state_dir/gocache" ] && [ -z "${GOCACHE:-}" ]; then
	export GOCACHE="$state_dir/gocache"
fi

export GOFLAGS=-mod=readonly GOWORK=off GOTOOLCHAIN=local
export GOPROXY=off GONOPROXY=none GOSUMDB=off

host_os=$(uname -s)
host_arch=$(uname -m)
kernel=$(uname -r)

case "$host_arch" in
aarch64|arm64) go_arch=arm64 ;;
x86_64) go_arch=amd64 ;;
*) go_arch=$host_arch ;;
esac

os_pretty=$host_os
if [ -r /etc/os-release ]; then
	os_pretty=$(awk -F= '$1 == "PRETTY_NAME" { gsub(/^"|"$/, "", $2); print $2; exit }' /etc/os-release)
	if [ -z "$os_pretty" ]; then
		os_pretty=$host_os
	fi
fi

ver_or_missing() {
	local cmd=$1
	shift
	if command -v "$cmd" >/dev/null 2>&1; then
		"$cmd" "$@" 2>&1 | head -n 1 || echo "<error>"
	else
		echo "<missing>"
	fi
}

bin_ver_or_missing() {
	local bin=$1
	if [ -x "$bin" ]; then
		"$bin" --version 2>&1 | head -n 1 || echo "<error>"
	else
		echo "<missing>"
	fi
}

harnesses_dir="$state_dir/harnesses"
echo "linux-runner: revision=$rev"
echo "linux-runner: platform=linux/$go_arch os=\"$os_pretty\" kernel=$kernel"
if [ "$go_arch" = arm64 ]; then
	echo "linux-runner: coverage=linux/arm64 (local ARM64 coverage; CI PR runner is linux/amd64)"
elif [ "$go_arch" = amd64 ]; then
	echo "linux-runner: coverage=linux/amd64 (matches CI PR runner architecture)"
else
	echo "linux-runner: coverage=linux/$go_arch (differs from CI PR runner linux/amd64)"
fi
echo "linux-runner: go=$(ver_or_missing go version)"
echo "linux-runner: node=$(ver_or_missing node --version)"
echo "linux-runner: zsh=$(ver_or_missing zsh --version)"
echo "linux-runner: bwrap=$(ver_or_missing bwrap --version)"
echo "linux-runner: socat=$(ver_or_missing socat -V | head -n 1)"
echo "linux-runner: claude=$(bin_ver_or_missing "$harnesses_dir/bin/claude")"
echo "linux-runner: pi=$(bin_ver_or_missing "$harnesses_dir/bin/pi")"
echo "linux-runner: codex=$(bin_ver_or_missing "$harnesses_dir/bin/codex")"

if [ "$host_os" != Linux ]; then
	echo "linux-run-inner.sh must run on Linux (got $host_os)" >&2
	exit 1
fi

if [ ! -x /bin/zsh ] && [ ! -x /usr/bin/zsh ]; then
	echo "missing required tool: zsh (run 'mise run setup-linux' while online)" >&2
	exit 1
fi

for req in bwrap socat go node git python3; do
	if ! command -v "$req" >/dev/null 2>&1; then
		echo "missing required tool: $req (run 'mise run setup-linux' while online)" >&2
		exit 1
	fi
done

go_mod_ver=$(sed -n 's/^go //p' "$repo_dir/go.mod")
go_got_ver=$(go env GOVERSION)
if [ -z "$go_mod_ver" ] || [ "$go_got_ver" != "go${go_mod_ver}" ]; then
	echo "Go version mismatch: got '$go_got_ver', want 'go${go_mod_ver}' (run 'mise run setup-linux' while online)" >&2
	exit 1
fi

if ! "$repo_dir/tools/ci/harnesses.sh" --verify "$harnesses_dir"; then
	echo "Required offline harnesses are missing or out of date in $harnesses_dir." >&2
	echo "Run 'mise run setup-linux' while online; stand-ins and skipped tests never count as passing Linux sandbox coverage." >&2
	exit 1
fi

echo "linux-runner: smoke check: bwrap --unshare-all --die-with-parent --ro-bind / / true"
if ! bwrap --unshare-all --die-with-parent --ro-bind / / true; then
	echo "Bubblewrap failed to create a user namespace on this Linux environment." >&2
	echo "Apply Ubuntu 24.04 AppArmor userns setup via 'tools/ci/linux-sandbox.sh' or 'mise run setup-linux'." >&2
	echo "Stand-ins and skipped tests never count as passing sandbox coverage." >&2
	exit 1
fi

cd "$repo_dir"
# shellcheck source=test-lib.sh
. "$repo_dir/tools/ci/test-lib.sh"

if ! go list -deps -test ./e2e >/dev/null; then
	echo "Cannot load Go packages offline in Linux runner. Run 'mise run setup-linux' while online to refresh GOMODCACHE." >&2
	exit 1
fi

ci_init_tmp
mkdir -p "$ci_tmp_dir/bin"

if [ "$race_mode" -eq 1 ]; then
	echo "linux-runner: go build -race ./cmd/..."
	CGO_ENABLED=1 go build -race -o "$ci_tmp_dir/bin/" ./cmd/...
else
	echo "linux-runner: CGO_ENABLED=0 go build -trimpath ./cmd/..."
	CGO_ENABLED=0 go build -trimpath -o "$ci_tmp_dir/bin/" ./cmd/...
fi

export EVALSPAN_BIN="$ci_tmp_dir/bin/evalspan"
export EVALSPAN_SCRIPTED_ADAPTER="$ci_tmp_dir/bin/scripted-adapter"
export EVALSPAN_FAKE_MODEL="$ci_tmp_dir/bin/fake-model"
export EVALSPAN_CLAUDE_BIN="$harnesses_dir/bin/claude"
export EVALSPAN_PI_BIN="$harnesses_dir/bin/pi"
export EVALSPAN_CODEX_BIN="$harnesses_dir/bin/codex"

ci_require_executables \
	"$EVALSPAN_BIN" \
	"$EVALSPAN_SCRIPTED_ADAPTER" \
	"$EVALSPAN_FAKE_MODEL" \
	"$EVALSPAN_CLAUDE_BIN" \
	"$EVALSPAN_PI_BIN" \
	"$EVALSPAN_CODEX_BIN"

if [ "$race_mode" -eq 1 ]; then
	ci_require_race_binaries "$EVALSPAN_BIN" "$EVALSPAN_SCRIPTED_ADAPTER" "$EVALSPAN_FAKE_MODEL"
fi

run_selected() {
	local label=$1
	local pattern=$2
	local events="$ci_tmp_dir/events-${label}.json"
	set -- -count=1 -json -timeout=20m -run "$pattern"
	if [ "$race_mode" -eq 1 ]; then
		set -- -race "$@"
	fi
	echo "linux-runner: $label: go test $* ./e2e"
	if ! go test "$@" ./e2e >"$events"; then
		go run ./tools/ci/testcheck --dump-output "$events" >&2
		return 1
	fi
	go run ./tools/ci/testcheck --mode selected "$events"
}

if [ -z "$selector" ]; then
	run_selected default-control '^(TestACaseRunsOnClaudeCode|TestCodexFileOnlyCheckProbesSiblingImage|TestCodexGitWritableExceptHooksAndConfig)$'
else
	run_selected harness-control '^TestACaseRunsOnClaudeCode$'
	if [ "$selector" != '^TestACaseRunsOnClaudeCode$' ] && [ "$selector" != 'TestACaseRunsOnClaudeCode' ]; then
		run_selected focused "$selector"
	fi
fi
