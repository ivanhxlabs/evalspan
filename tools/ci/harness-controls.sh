#!/bin/bash
set -euo pipefail
unset CDPATH

repo_root=$(cd "$(dirname "$0")/../.." && pwd -P)
versions_script="$repo_root/tools/ci/versions.sh"

tmp=$(mktemp -d)
tmp=$(cd -- "${tmp:?}" && pwd -P)
trap 'rm -rf -- "${tmp:?}"' EXIT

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

mkdir "$tmp/work" "$tmp/no-temp"
touch "$tmp/work/keep"
cp "$repo_root/tools/ci/harness-controls.sh" "$vdir/tools/ci/"
printf '#!/bin/sh\nexit 73\n' >"$tmp/no-temp/mktemp"
chmod +x "$tmp/no-temp/mktemp"
(
	cd "$tmp/work"
	status=0
	PATH="$tmp/no-temp:/usr/bin:/bin" "$vdir/tools/ci/harness-controls.sh" || status=$?
	[ "$status" -eq 73 ]
	[ -f "$tmp/work/keep" ]
)

printf 'export PI_VERSION=1.11.0\n' >>"$vdir/tools/ci/harness-versions.env"
expect_fail "export cannot override the checked pin" "invalid_harness_pin" run_versions "$vdir"

setup_versions_fixture "$vdir"
sed -i.bak 's/^PI_VERSION=.*/PI_VERSION=1.11.0/' "$vdir/tools/ci/harness-versions.env"
expect_fail "PI_VERSION env drift fails" "1.11.0" run_versions "$vdir"

setup_versions_fixture "$vdir"
sed -i.bak '/"@earendil-works\/pi-coding-agent":/s/: "/: "^/' "$vdir/tools/ci/pi/package.json"
expect_fail "manifest caret range fails" "^1.10.0" run_versions "$vdir"

setup_versions_fixture "$vdir"
sed -i.bak 's/"private": true,/"private": true, "scripts": {},/' "$vdir/tools/ci/pi/package.json"
expect_fail "manifest unknown field fails" "scripts" run_versions "$vdir"

setup_versions_fixture "$vdir"
lock="$vdir/tools/ci/pi/package-lock.json"
sed -i.bak 's|"@earendil-works/pi-coding-agent": ".*"|"@earendil-works/pi-coding-agent": "1.9.0"|' "$lock"
expect_fail "lockfile root dependency drift fails" "1.9.0" run_versions "$vdir"

setup_versions_fixture "$vdir"
sed -i.bak 's/"version": ".*"/"version": "1.9.0"/' "$lock"
expect_fail "lockfile resolved package version drift fails" "1.9.0" run_versions "$vdir"

setup_versions_fixture "$vdir"
sed -i.bak '/"resolved":/s/,$//; /"integrity":/d' "$lock"
expect_fail "lockfile missing integrity fails" "integrity" run_versions "$vdir"

setup_versions_fixture "$vdir"
rm -f "$vdir/tools/ci/pi/package-lock.json"
expect_fail "missing lockfile fails" "package-lock.json" run_versions "$vdir"

setup_versions_fixture "$vdir"
sed -i.bak 's/^node = ".*"/node = "24.0.0"/' "$vdir/mise.toml"
expect_pass "different node 24.x patch passes major parity" run_versions "$vdir"

setup_versions_fixture "$vdir"
sed -i.bak 's/^node = ".*"/node = "22.14.0"/' "$vdir/mise.toml"
expect_fail "node major mismatch fails" "node" run_versions "$vdir"

for bad_node in "24" "24.x" "latest" "^24.0.0" "v24.24.0"; do
	setup_versions_fixture "$vdir"
	sed -i.bak "s|^node = \".*\"|node = \"$bad_node\"|" "$vdir/mise.toml"
	expect_fail "non-exact node pin ($bad_node) fails" "node" run_versions "$vdir"
done

setup_versions_fixture "$vdir"
sed -i.bak '/^node = /d' "$vdir/mise.toml"
expect_fail "missing node pin fails" "node" run_versions "$vdir"

setup_versions_fixture "$vdir"
awk '{ print } /^node = / { print "node = \"24.24.0\"" }' "$vdir/mise.toml" >"$vdir/mise.toml.tmp"
mv "$vdir/mise.toml.tmp" "$vdir/mise.toml"
expect_fail "duplicate node pin fails" "duplicate" run_versions "$vdir"

setup_versions_fixture "$vdir"
awk '{ print } /^"npm:markdownlint-cli2" = / { print ""; print "[other] # trailing comment"; print "node = \"22.0.0\"" }' "$vdir/mise.toml" >"$vdir/mise.toml.tmp"
mv "$vdir/mise.toml.tmp" "$vdir/mise.toml"
expect_pass "section header with trailing comment ends [tools]" run_versions "$vdir"

setup_versions_fixture "$vdir"
awk '{
	if ($0 ~ /uses: actions\/setup-node@/ && !done) {
		print "      - name: Set up Node"
		sub(/- uses:/, "  uses:")
		done = 1
	}
	print
}' "$vdir/.github/workflows/go.yml" >"$vdir/.github/workflows/go.yml.tmp"
mv "$vdir/.github/workflows/go.yml.tmp" "$vdir/.github/workflows/go.yml"
expect_pass "named setup-node step with node-version passes" run_versions "$vdir"

setup_versions_fixture "$vdir"
awk '{
	if ($0 ~ /uses: actions\/setup-node@/ && !done) {
		print "      - name: Set up Node"
		sub(/- uses:/, "  uses:")
		done = 1
		skip_nv = 1
		print
		next
	}
	if (skip_nv && $0 ~ /node-version:/) {
		skip_nv = 0
		print "      - name: Unrelated step"
		print "        with:"
		print "          node-version: \"24\""
		next
	}
	print
}' "$vdir/.github/workflows/go.yml" >"$vdir/.github/workflows/go.yml.tmp"
mv "$vdir/.github/workflows/go.yml.tmp" "$vdir/.github/workflows/go.yml"
expect_fail "unrelated node-version cannot mask setup-node missing node-version" "node-version" run_versions "$vdir"

setup_versions_fixture "$vdir"
awk '{ if ($0 ~ /node-version: "24"/) { c++; if (c == 2) sub(/"24"/, "\"22\"") } print }' "$vdir/.github/workflows/go.yml" >"$vdir/.github/workflows/go.yml.tmp"
mv "$vdir/.github/workflows/go.yml.tmp" "$vdir/.github/workflows/go.yml"
expect_fail "drifted second setup-node job fails" "node" run_versions "$vdir"

setup_versions_fixture "$vdir"
sed -i.bak '/node-version:/d' "$vdir/.github/workflows/go.yml"
expect_fail "missing CI node-version fails" "node" run_versions "$vdir"

for bad_sc in "latest" "0.11" "v0.11.0" "^0.11.0"; do
	setup_versions_fixture "$vdir"
	sed -i.bak "s|^shellcheck = \".*\"|shellcheck = \"$bad_sc\"|" "$vdir/mise.toml"
	expect_fail "non-exact shellcheck pin ($bad_sc) fails" "shellcheck" run_versions "$vdir"
done

setup_versions_fixture "$vdir"
sed -i.bak '/^shellcheck = /d' "$vdir/mise.toml"
expect_fail "missing shellcheck pin fails" "shellcheck" run_versions "$vdir"

for bad_md in "latest" "0.24" "v0.24.2" "^0.24.2"; do
	setup_versions_fixture "$vdir"
	sed -i.bak "s|^\"npm:markdownlint-cli2\" = \".*\"|\"npm:markdownlint-cli2\" = \"$bad_md\"|" "$vdir/mise.toml"
	expect_fail "non-exact markdownlint-cli2 pin ($bad_md) fails" "markdownlint-cli2" run_versions "$vdir"
done

setup_versions_fixture "$vdir"
sed -i.bak '/^"npm:markdownlint-cli2" = /d' "$vdir/mise.toml"
expect_fail "missing markdownlint-cli2 pin fails" "markdownlint-cli2" run_versions "$vdir"

setup_versions_fixture "$vdir"
awk '{ print } /^shellcheck = / { print "shellcheck = \"0.11.0\"" }' "$vdir/mise.toml" >"$vdir/mise.toml.tmp"
mv "$vdir/mise.toml.tmp" "$vdir/mise.toml"
expect_fail "duplicate shellcheck pin fails" "duplicate" run_versions "$vdir"

setup_versions_fixture "$vdir"
awk '{ print } /^"npm:markdownlint-cli2" = / { print "\"npm:markdownlint-cli2\" = \"0.24.2\"" }' "$vdir/mise.toml" >"$vdir/mise.toml.tmp"
mv "$vdir/mise.toml.tmp" "$vdir/mise.toml"
expect_fail "duplicate markdownlint-cli2 pin fails" "duplicate" run_versions "$vdir"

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
		echo "npm error code ${CI_ERROR_CODE:-ETARGET}" >&2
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
	if [ "$n" -le "${OMIT_CODEX_TIMES:-0}" ]; then
		exit 0
	fi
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

assert_log_count() {
	local pattern=$1 want=$2 label=$3 got status
	got=$(grep -c -- "$pattern" "$fake_log") || {
		status=$?
		[ "$status" -eq 1 ] || return "$status"
	}
	if [ "$got" != "$want" ]; then
		printf 'expected %s (%s), got %s\n' "$want" "$label" "$got" >&2
		exit 1
	fi
}

fake_log="$tmp/count-log"
: >"$fake_log"
assert_log_count '^npm ' 0 "empty log"
rm "$fake_log"
status=0
(assert_log_count '^npm ' 0 "missing log") 2>"$tmp/err" || status=$?
[ "$status" -eq 2 ]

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
	assert_log_count '^npm install .*pi-coding-agent' 0 "Pi outside npm ci"
	assert_log_count '^sleep ' 0 "clean install ($platform)"
done

setup_fake_harness_env occupied Darwin arm64
occupied="$tmp/occupied"
mkdir -p "$occupied"/{bin,pi,native,npm}
for subdir in bin pi native npm; do
	touch "$occupied/$subdir/keep"
done
expect_fail "refuse an existing installation target" "$occupied" \
	run_harnesses FORBID_NPM=1 "$harnesses_script" "$occupied"
for subdir in bin pi native npm; do
	[ -f "$occupied/$subdir/keep" ]
done
assert_log_count '^npm ' 0 "occupied target"
assert_log_count '^sleep ' 0 "occupied target"

setup_fake_harness_env verify Darwin arm64
hdir="$tmp/harnesses-verify"
expect_pass "populate directory for verify controls" \
	run_harnesses FAKE_PLATFORM=darwin-arm64 FAKE_TRIPLE=aarch64-apple-darwin "$harnesses_script" "$hdir"
relocated="$tmp/harnesses-relocated"
mv "$hdir" "$relocated"
: >"$fake_log"
expect_pass "cache-hit --verify passes without calling npm even when relocated" \
	run_harnesses FORBID_NPM=1 "$harnesses_script" --verify "$relocated"
assert_log_count '^npm ' 0 "cache-hit npm calls"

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

assert_log_count '^sleep ' 0 "wrong installed version"

setup_fake_harness_env copy-failure Darwin arm64
cat >"$fake_bin/cp" <<'EOF'
#!/bin/sh
echo cp >>"$FAKE_LOG"
exit 74
EOF
chmod +x "$fake_bin/cp"
status=0
run_harnesses "$harnesses_script" "$tmp/harnesses-copy-failure" || status=$?
[ "$status" -eq 74 ]
assert_log_count '^cp$' 1 "failed copy"
assert_log_count '^npm ' 0 "npm after failed copy"
assert_log_count '^sleep ' 0 "failed copy"

setup_fake_harness_env npm-permission Darwin arm64
expect_fail "local npm error fails immediately" EACCES \
	run_harnesses FAIL_CI_TIMES=1 CI_ERROR_CODE=EACCES "$harnesses_script" "$tmp/harnesses-permission"
assert_log_count '^npm ' 1 "npm permission failure"
assert_log_count '^sleep ' 0 "npm permission failure"

setup_fake_harness_env retry-ci-ok Darwin arm64
expect_pass "npm ci recovers within 3 attempts" \
	run_harnesses FAKE_PLATFORM=darwin-arm64 FAKE_TRIPLE=aarch64-apple-darwin FAIL_CI_TIMES=2 \
	"$harnesses_script" "$tmp/harnesses-retry-ci-ok"
assert_log_count '^npm ci ' 3 "npm ci attempts"
assert_log_count '^sleep ' 2 "backoff sleeps"

setup_fake_harness_env retry-ci-fail Darwin arm64
expect_fail "npm ci fails after exhausting 3 attempts" ETARGET \
	run_harnesses FAKE_PLATFORM=darwin-arm64 FAKE_TRIPLE=aarch64-apple-darwin FAIL_CI_TIMES=5 \
	"$harnesses_script" "$tmp/harnesses-retry-ci-fail"
assert_log_count '^npm ci ' 3 "bounded npm ci attempts"
assert_log_count '^sleep ' 2 "sleeps before exhausting retries"
assert_log_count '^npm install ' 0 "native installs after failed npm ci"

setup_fake_harness_env retry-native-ok Linux x86_64
expect_pass "native npm install recovers within retry budget" \
	run_harnesses FAKE_PLATFORM=linux-x64 FAKE_TRIPLE=x86_64-unknown-linux-musl FAIL_INSTALL_TIMES=1 \
	"$harnesses_script" "$tmp/harnesses-retry-native-ok"
assert_log_count '^npm install ' 2 "npm install attempts"
assert_log_count '^sleep ' 1 "backoff sleep"

setup_fake_harness_env retry-native-fail Linux x86_64
expect_fail "native npm install fails after exhausting 3 attempts" E404 \
	run_harnesses FAKE_PLATFORM=linux-x64 FAKE_TRIPLE=x86_64-unknown-linux-musl FAIL_INSTALL_TIMES=5 \
	"$harnesses_script" "$tmp/harnesses-retry-native-fail"
assert_log_count '^npm install ' 3 "bounded npm install attempts"
assert_log_count '^sleep ' 2 "sleeps before exhausting native retries"

setup_fake_harness_env codex-recovered Linux x86_64
expect_pass "npm success without Codex retries the native install" \
	run_harnesses FAKE_PLATFORM=linux-x64 FAKE_TRIPLE=x86_64-unknown-linux-musl OMIT_CODEX_TIMES=1 \
	"$harnesses_script" "$tmp/harnesses-codex-recovered"
assert_log_count '^npm ci ' 1 "Pi not reinstalled"
assert_log_count '^npm install ' 2 "missing Codex recovered"
assert_log_count '^sleep ' 1 "missing Codex backoff"

setup_fake_harness_env codex-absent Linux x86_64
expect_fail "missing Codex exhausts the retry budget" missing_codex_binary \
	run_harnesses FAKE_PLATFORM=linux-x64 FAKE_TRIPLE=x86_64-unknown-linux-musl OMIT_CODEX_TIMES=3 \
	"$harnesses_script" "$tmp/harnesses-codex-absent"
assert_log_count '^npm install ' 3 "missing Codex bounded attempts"
assert_log_count '^sleep ' 2 "missing Codex bounded backoff"

for missing in package.json package-lock.json; do
	setup_fake_harness_env "missing-$missing" Darwin arm64
	broken_ci="$tmp/broken-$missing"
	mkdir -p "$broken_ci/pi"
	cp "$harnesses_script" "$repo_root/tools/ci/harness-versions.env" "$broken_ci/"
	cp "$repo_root/tools/ci/pi/"{package.json,package-lock.json} "$broken_ci/pi/"
	rm "$broken_ci/pi/$missing"
	expect_fail "missing $missing fails before installation" "missing_pi_input: $missing" \
		run_harnesses "$broken_ci/harnesses.sh" "$broken_ci/target"
	[ ! -e "$broken_ci/target" ]
	assert_log_count '^npm ' 0 "npm without $missing"
	assert_log_count '^sleep ' 0 "backoff without $missing"
done
