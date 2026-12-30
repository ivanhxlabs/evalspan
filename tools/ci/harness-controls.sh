#!/bin/bash
set -euo pipefail

repo_root=$(cd "$(dirname "$0")/../.." && pwd -P)
versions_script="$repo_root/tools/ci/versions.sh"

tmp=$(cd "$(mktemp -d)" && pwd -P)
trap 'rm -rf "$tmp"' EXIT

expect_pass() {
	local label=$1
	shift
	if ! "$@" >"$tmp/out" 2>"$tmp/err"; then
		printf 'expected pass (%s), got failure:\nstdout:\n%s\nstderr:\n%s\n' "$label" "$(cat "$tmp/out")" "$(cat "$tmp/err")" >&2
		exit 1
	fi
}

expect_fail() {
	local label=$1 want=$2 status=0
	shift 2
	"$@" >"$tmp/out" 2>"$tmp/err" || status=$?
	if [ "$status" -eq 0 ]; then
		printf 'expected failure (%s), got pass:\nstdout:\n%s\nstderr:\n%s\n' "$label" "$(cat "$tmp/out")" "$(cat "$tmp/err")" >&2
		exit 1
	fi
	if ! LC_ALL=C grep -aFq -- "$want" "$tmp/out" "$tmp/err"; then
		printf 'failure (%s) did not mention %q:\nstdout:\n%s\nstderr:\n%s\n' "$label" "$want" "$(cat "$tmp/out")" "$(cat "$tmp/err")" >&2
		exit 1
	fi
}

setup_versions_fixture() {
	local dir=$1
	rm -rf "$dir"
	mkdir -p "$dir/.github/workflows" "$dir/tools/ci/pi"
	cp "$repo_root/go.mod" "$dir/go.mod"
	cp "$repo_root/mise.toml" "$dir/mise.toml"
	cp "$repo_root/.github/workflows/go.yml" "$dir/.github/workflows/go.yml"
	cat >"$dir/tools/ci/harness-versions.env" <<'EOF'
CLAUDE_CODE_VERSION=2.1.352
PI_VERSION=1.10.0
CODEX_VERSION=0.177.4
EOF
	cat >"$dir/tools/ci/pi/package.json" <<'EOF'
{
  "name": "evalspan-ci-pi",
  "private": true,
  "dependencies": {
    "@earendil-works/pi-coding-agent": "1.10.0"
  }
}
EOF
	cat >"$dir/tools/ci/pi/package-lock.json" <<'EOF'
{
  "name": "evalspan-ci-pi",
  "lockfileVersion": 3,
  "requires": true,
  "packages": {
    "": {
      "name": "evalspan-ci-pi",
      "dependencies": {
        "@earendil-works/pi-coding-agent": "1.10.0"
      }
    },
    "node_modules/@earendil-works/pi-coding-agent": {
      "version": "1.10.0",
      "resolved": "https://registry.npmjs.org/@earendil-works/pi-coding-agent/-/pi-coding-agent-1.10.0.tgz",
      "integrity": "sha512-fakeintegrityhash=="
    }
  }
}
EOF
}

run_versions() {
	(cd "$1" && "$versions_script")
}

vdir="$tmp/versions"
setup_versions_fixture "$vdir"
expect_pass "matching PI_VERSION across env, manifest and lockfile" run_versions "$vdir"

setup_versions_fixture "$vdir"
cat >"$vdir/tools/ci/harness-versions.env" <<'EOF'
CLAUDE_CODE_VERSION=2.1.352
PI_VERSION=1.11.0
CODEX_VERSION=0.177.4
EOF
expect_fail "PI_VERSION env drift fails" "1.11.0" run_versions "$vdir"

setup_versions_fixture "$vdir"
cat >"$vdir/tools/ci/pi/package.json" <<'EOF'
{
  "name": "evalspan-ci-pi",
  "private": true,
  "dependencies": {
    "@earendil-works/pi-coding-agent": "^1.10.0"
  }
}
EOF
expect_fail "manifest caret range fails" "^1.10.0" run_versions "$vdir"

setup_versions_fixture "$vdir"
cat >"$vdir/tools/ci/pi/package.json" <<'EOF'
{
  "name": "evalspan-ci-pi",
  "private": true,
  "scripts": {"postinstall": "true"},
  "dependencies": {
    "@earendil-works/pi-coding-agent": "1.10.0"
  }
}
EOF
expect_fail "manifest unknown field fails" "scripts" run_versions "$vdir"

setup_versions_fixture "$vdir"
cat >"$vdir/tools/ci/pi/package-lock.json" <<'EOF'
{
  "name": "evalspan-ci-pi",
  "lockfileVersion": 3,
  "requires": true,
  "packages": {
    "": {
      "name": "evalspan-ci-pi",
      "dependencies": {
        "@earendil-works/pi-coding-agent": "1.9.0"
      }
    },
    "node_modules/@earendil-works/pi-coding-agent": {
      "version": "1.10.0",
      "resolved": "https://registry.npmjs.org/@earendil-works/pi-coding-agent/-/pi-coding-agent-1.10.0.tgz",
      "integrity": "sha512-fakeintegrityhash=="
    }
  }
}
EOF
expect_fail "lockfile root dependency drift fails" "1.9.0" run_versions "$vdir"

setup_versions_fixture "$vdir"
cat >"$vdir/tools/ci/pi/package-lock.json" <<'EOF'
{
  "name": "evalspan-ci-pi",
  "lockfileVersion": 3,
  "requires": true,
  "packages": {
    "": {
      "name": "evalspan-ci-pi",
      "dependencies": {
        "@earendil-works/pi-coding-agent": "1.10.0"
      }
    },
    "node_modules/@earendil-works/pi-coding-agent": {
      "version": "1.9.0",
      "resolved": "https://registry.npmjs.org/@earendil-works/pi-coding-agent/-/pi-coding-agent-1.9.0.tgz",
      "integrity": "sha512-fakeintegrityhash=="
    }
  }
}
EOF
expect_fail "lockfile resolved package version drift fails" "1.9.0" run_versions "$vdir"

setup_versions_fixture "$vdir"
cat >"$vdir/tools/ci/pi/package-lock.json" <<'EOF'
{
  "name": "evalspan-ci-pi",
  "lockfileVersion": 3,
  "requires": true,
  "packages": {
    "": {
      "name": "evalspan-ci-pi",
      "dependencies": {
        "@earendil-works/pi-coding-agent": "1.10.0"
      }
    },
    "node_modules/@earendil-works/pi-coding-agent": {
      "version": "1.10.0",
      "resolved": "https://registry.npmjs.org/@earendil-works/pi-coding-agent/-/pi-coding-agent-1.10.0.tgz"
    }
  }
}
EOF
expect_fail "lockfile missing integrity fails" "integrity" run_versions "$vdir"

setup_versions_fixture "$vdir"
rm -f "$vdir/tools/ci/pi/package-lock.json"
expect_fail "missing lockfile fails" "package-lock.json" run_versions "$vdir"

harnesses_script="$repo_root/tools/ci/harnesses.sh"
# shellcheck source=harness-versions.env
. "$repo_root/tools/ci/harness-versions.env"

setup_fake_harness_env() {
	local name=$1 os=$2 arch=$3
	fake_bin="$tmp/hbin-$name"
	fake_log="$tmp/hlog-$name"
	fake_state="$tmp/hstate-$name"
	rm -rf "$fake_bin" "$fake_log" "$fake_state"
	mkdir -p "$fake_bin" "$fake_state"
	: >"$fake_log"

	cat >"$fake_bin/uname" <<EOF
#!/bin/sh
case "\$1" in
-s) echo "$os" ;;
-m) echo "$arch" ;;
*) echo "unexpected uname \$*" >&2; exit 1 ;;
esac
EOF
	chmod +x "$fake_bin/uname"

	cat >"$fake_bin/sleep" <<'EOF'
#!/bin/sh
echo "sleep $*" >>"$FAKE_LOG"
EOF
	chmod +x "$fake_bin/sleep"

	cat >"$fake_bin/npm" <<'EOF'
#!/bin/sh
set -eu
echo "npm $*" >>"$FAKE_LOG"
if [ "${FORBID_NPM:-0}" = 1 ]; then
	echo "npm must not run during --verify" >&2
	exit 99
fi
cmd=$1
shift
prefix=""
while [ $# -gt 0 ]; do
	if [ "$1" = --prefix ]; then
		prefix=$2
		shift 2
		continue
	fi
	shift
done
count_file="$FAKE_STATE/$cmd.count"
n=0
if [ -f "$count_file" ]; then
	n=$(cat "$count_file")
fi
n=$((n + 1))
printf '%s\n' "$n" >"$count_file"

case "$cmd" in
ci)
	if [ ! -f "$prefix/package.json" ] || [ ! -f "$prefix/package-lock.json" ]; then
		echo "npm ci missing package.json or package-lock.json in $prefix" >&2
		exit 1
	fi
	if [ "$n" -le "${FAIL_CI_TIMES:-0}" ]; then
		echo "npm error code ETARGET" >&2
		exit 1
	fi
	mkdir -p "$prefix/node_modules/.bin"
	cat >"$prefix/node_modules/.bin/pi" <<PIEOF
#!/bin/sh
printf '%s\n' "${FAKE_PI_VERSION:-$PI_VERSION}"
exit "${FAKE_PI_EXIT:-0}"
PIEOF
	chmod +x "$prefix/node_modules/.bin/pi"
	;;
install)
	if [ "$n" -le "${FAIL_INSTALL_TIMES:-0}" ]; then
		echo "npm error code E404" >&2
		exit 1
	fi
	mkdir -p "$prefix/node_modules/@anthropic-ai/claude-code-$FAKE_PLATFORM"
	cat >"$prefix/node_modules/@anthropic-ai/claude-code-$FAKE_PLATFORM/claude" <<CEOF
#!/bin/sh
printf '%s\n' "${FAKE_CLAUDE_VERSION:-$CLAUDE_CODE_VERSION (Claude Code)}"
CEOF
	chmod +x "$prefix/node_modules/@anthropic-ai/claude-code-$FAKE_PLATFORM/claude"
	mkdir -p "$prefix/node_modules/@openai/codex-$FAKE_PLATFORM/vendor/$FAKE_TRIPLE/bin"
	cat >"$prefix/node_modules/@openai/codex-$FAKE_PLATFORM/vendor/$FAKE_TRIPLE/bin/codex" <<XEOF
#!/bin/sh
printf '%s\n' "${FAKE_CODEX_VERSION:-codex-cli $CODEX_VERSION}"
XEOF
	chmod +x "$prefix/node_modules/@openai/codex-$FAKE_PLATFORM/vendor/$FAKE_TRIPLE/bin/codex"
	;;
*)
	echo "unexpected npm subcommand: $cmd" >&2
	exit 1
	;;
esac
EOF
	chmod +x "$fake_bin/npm"
}

run_harnesses() {
	env -i \
		PATH="$fake_bin:/usr/bin:/bin" \
		HOME="$tmp/empty-home" \
		TMPDIR="$tmp" \
		FAKE_LOG="$fake_log" \
		FAKE_STATE="$fake_state" \
		CLAUDE_CODE_VERSION="$CLAUDE_CODE_VERSION" \
		PI_VERSION="$PI_VERSION" \
		CODEX_VERSION="$CODEX_VERSION" \
		"$@"
}

for target in \
	"Darwin:arm64:darwin-arm64:aarch64-apple-darwin" \
	"Darwin:x86_64:darwin-x64:x86_64-apple-darwin" \
	"Linux:aarch64:linux-arm64:aarch64-unknown-linux-musl" \
	"Linux:x86_64:linux-x64:x86_64-unknown-linux-musl"
do
	IFS=: read -r os arch platform triple <<<"$target"
	setup_fake_harness_env "$platform" "$os" "$arch"
	hdir="$tmp/harnesses-$platform"
	expect_pass "install harnesses on $platform" \
		run_harnesses FAKE_PLATFORM="$platform" FAKE_TRIPLE="$triple" "$harnesses_script" "$hdir"
	grep -Fq "npm ci --prefix $hdir/pi --ignore-scripts --no-audit --no-fund" "$fake_log"
	grep -Fq "npm install --prefix $hdir/native --no-save --ignore-scripts --no-audit --no-fund @anthropic-ai/claude-code-$platform@$CLAUDE_CODE_VERSION @openai/codex@$CODEX_VERSION" "$fake_log"
	if grep -Fq "npm install" "$fake_log" && grep -F "npm install" "$fake_log" | grep -Fq "pi-coding-agent"; then
		echo "pi-coding-agent must install via npm ci, not npm install" >&2
		exit 1
	fi
	if grep -Fq "sleep " "$fake_log"; then
		echo "unexpected sleep on clean install ($platform)" >&2
		exit 1
	fi
done

setup_fake_harness_env verify Darwin arm64
hdir="$tmp/harnesses-verify"
expect_pass "populate directory for verify controls" \
	run_harnesses FAKE_PLATFORM=darwin-arm64 FAKE_TRIPLE=aarch64-apple-darwin "$harnesses_script" "$hdir"
relocated="$tmp/harnesses-relocated"
mv "$hdir" "$relocated"
: >"$fake_log"
expect_pass "cache-hit --verify passes without calling npm even when relocated" \
	run_harnesses FORBID_NPM=1 "$harnesses_script" --verify "$relocated"
if grep -Fq "npm " "$fake_log"; then
	echo "--verify invoked npm on cache hit" >&2
	exit 1
fi

for bin_name in claude pi codex; do
	bad_dir="$tmp/verify-missing-$bin_name"
	cp -R "$relocated" "$bad_dir"
	rm -f "$bad_dir/bin/$bin_name"
	expect_fail "--verify fails when $bin_name is missing" "missing or non-executable harness binary: $bad_dir/bin/$bin_name" \
		run_harnesses FORBID_NPM=1 "$harnesses_script" --verify "$bad_dir"
done

bad_claude="$tmp/verify-bad-claude"
cp -R "$relocated" "$bad_claude"
printf '#!/bin/sh\necho "9.9.9 (Claude Code)"\n' >"$bad_claude/native/node_modules/@anthropic-ai/claude-code-darwin-arm64/claude"
chmod +x "$bad_claude/native/node_modules/@anthropic-ai/claude-code-darwin-arm64/claude"
expect_fail "--verify fails on wrong claude version" "9.9.9" \
	run_harnesses FORBID_NPM=1 "$harnesses_script" --verify "$bad_claude"

spoof_claude="$tmp/verify-spoof-claude"
cp -R "$relocated" "$spoof_claude"
spoof_ver=$(printf '%s' "$CLAUDE_CODE_VERSION" | tr '.' 'X')
printf '#!/bin/sh\necho "%s (Claude Code)"\n' "$spoof_ver" >"$spoof_claude/native/node_modules/@anthropic-ai/claude-code-darwin-arm64/claude"
chmod +x "$spoof_claude/native/node_modules/@anthropic-ai/claude-code-darwin-arm64/claude"
expect_fail "--verify rejects regex-dot spoofed claude version" "$spoof_ver" \
	run_harnesses FORBID_NPM=1 "$harnesses_script" --verify "$spoof_claude"

bad_pi="$tmp/verify-bad-pi"
cp -R "$relocated" "$bad_pi"
printf '#!/bin/sh\necho "%s"\nexit 1\n' "$PI_VERSION" >"$bad_pi/pi/node_modules/.bin/pi"
chmod +x "$bad_pi/pi/node_modules/.bin/pi"
expect_fail "--verify fails when pi --version exits nonzero" "failed to run $bad_pi/bin/pi --version" \
	run_harnesses FORBID_NPM=1 "$harnesses_script" --verify "$bad_pi"

bad_codex="$tmp/verify-bad-codex"
cp -R "$relocated" "$bad_codex"
printf '#!/bin/sh\necho "codex-cli 0.0.1"\n' >"$bad_codex/native/node_modules/@openai/codex-darwin-arm64/vendor/aarch64-apple-darwin/bin/codex"
chmod +x "$bad_codex/native/node_modules/@openai/codex-darwin-arm64/vendor/aarch64-apple-darwin/bin/codex"
expect_fail "--verify fails on wrong codex version" "0.0.1" \
	run_harnesses FORBID_NPM=1 "$harnesses_script" --verify "$bad_codex"

setup_fake_harness_env bad-install-ver Darwin arm64
expect_fail "cache-miss fails when installed pi reports wrong version" "0.0.0" \
	run_harnesses FAKE_PLATFORM=darwin-arm64 FAKE_TRIPLE=aarch64-apple-darwin FAKE_PI_VERSION=0.0.0 \
	"$harnesses_script" "$tmp/harnesses-bad-ver"

setup_fake_harness_env retry-ci-ok Darwin arm64
expect_pass "npm ci recovers within 3 attempts" \
	run_harnesses FAKE_PLATFORM=darwin-arm64 FAKE_TRIPLE=aarch64-apple-darwin FAIL_CI_TIMES=2 \
	"$harnesses_script" "$tmp/harnesses-retry-ci-ok"
if [ "$(grep -c '^npm ci ' "$fake_log")" -ne 3 ]; then
	echo "expected 3 npm ci attempts, got $(grep -c '^npm ci ' "$fake_log")" >&2
	exit 1
fi
if [ "$(grep -c '^sleep ' "$fake_log")" -ne 2 ]; then
	echo "expected 2 backoff sleeps, got $(grep -c '^sleep ' "$fake_log")" >&2
	exit 1
fi

setup_fake_harness_env retry-ci-fail Darwin arm64
expect_fail "npm ci fails after exhausting 3 attempts" "3 attempts" \
	run_harnesses FAKE_PLATFORM=darwin-arm64 FAKE_TRIPLE=aarch64-apple-darwin FAIL_CI_TIMES=5 \
	"$harnesses_script" "$tmp/harnesses-retry-ci-fail"
if [ "$(grep -c '^npm ci ' "$fake_log")" -ne 3 ]; then
	echo "expected bounded 3 npm ci attempts, got $(grep -c '^npm ci ' "$fake_log")" >&2
	exit 1
fi
if [ "$(grep -c '^sleep ' "$fake_log")" -ne 2 ]; then
	echo "expected 2 sleeps before exhausting retries, got $(grep -c '^sleep ' "$fake_log")" >&2
	exit 1
fi
if grep -Eq '^npm install ' "$fake_log"; then
	echo "npm install should not run after npm ci exhausts retries" >&2
	exit 1
fi

setup_fake_harness_env retry-native-ok Linux x86_64
expect_pass "native npm install recovers within retry budget" \
	run_harnesses FAKE_PLATFORM=linux-x64 FAKE_TRIPLE=x86_64-unknown-linux-musl FAIL_INSTALL_TIMES=1 \
	"$harnesses_script" "$tmp/harnesses-retry-native-ok"
if [ "$(grep -c '^npm install ' "$fake_log")" -ne 2 ]; then
	echo "expected 2 npm install attempts, got $(grep -c '^npm install ' "$fake_log")" >&2
	exit 1
fi
if [ "$(grep -c '^sleep ' "$fake_log")" -ne 1 ]; then
	echo "expected 1 backoff sleep, got $(grep -c '^sleep ' "$fake_log")" >&2
	exit 1
fi

setup_fake_harness_env retry-native-fail Linux x86_64
expect_fail "native npm install fails after exhausting 3 attempts" "3 attempts" \
	run_harnesses FAKE_PLATFORM=linux-x64 FAKE_TRIPLE=x86_64-unknown-linux-musl FAIL_INSTALL_TIMES=5 \
	"$harnesses_script" "$tmp/harnesses-retry-native-fail"
if [ "$(grep -c '^npm install ' "$fake_log")" -ne 3 ]; then
	echo "expected bounded 3 npm install attempts, got $(grep -c '^npm install ' "$fake_log")" >&2
	exit 1
fi
if [ "$(grep -c '^sleep ' "$fake_log")" -ne 2 ]; then
	echo "expected 2 sleeps before exhausting native retries, got $(grep -c '^sleep ' "$fake_log")" >&2
	exit 1
fi

setup_fake_harness_env missing-pi-lockfile Darwin arm64
broken_ci="$tmp/broken-ci"
mkdir -p "$broken_ci"
cp "$harnesses_script" "$repo_root/tools/ci/harness-versions.env" "$broken_ci/"
chmod +x "$broken_ci/harnesses.sh"
expect_fail "missing Pi lockfile fails immediately without retrying" "missing Pi manifest or lockfile" \
	run_harnesses FAKE_PLATFORM=darwin-arm64 FAKE_TRIPLE=aarch64-apple-darwin \
	"$broken_ci/harnesses.sh" "$tmp/harnesses-missing-lock"
if grep -Eq '^(npm|sleep) ' "$fake_log"; then
	echo "missing Pi manifest/lockfile should fail before calling npm or sleep" >&2
	exit 1
fi
