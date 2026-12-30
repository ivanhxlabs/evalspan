#!/bin/bash
set -euo pipefail

if [ "$#" -ne 0 ]; then
	echo 'usage: linux-controls.sh' >&2
	exit 2
fi

# shellcheck source=testcheck-controls-lib.sh
. "$(dirname "$0")/testcheck-controls-lib.sh"

# shellcheck source=harness-versions.env
. "$repo_root/tools/ci/harness-versions.env"

emit_event() {
	printf '{"Package":"github.com/ivanhxlabs/evalspan/e2e","Test":%s,"Action":%s,"Output":%s}\n' "$1" "$2" "$3"
}

printf '' >"$tmp/empty-stream"
printf '{"Package":"github.com/ivanhxlabs/evalspan/e2e","Action":"pass"}\n' >"$tmp/no-tests"
expect_fail "selected rejects empty stream" "empty test event stream" --mode selected "$tmp/empty-stream"
expect_fail "selected rejects zero matched tests" "no selected tests passed" --mode selected "$tmp/no-tests"

{
	emit_event '"TestCodexGitWritableExceptHooksAndConfig"' '"run"' '""'
	emit_event '"TestCodexGitWritableExceptHooksAndConfig/sub"' '"run"' '""'
	emit_event '"TestCodexGitWritableExceptHooksAndConfig/sub"' '"pass"' '""'
	emit_event '"TestCodexGitWritableExceptHooksAndConfig"' '"pass"' '""'
	printf '{"Package":"github.com/ivanhxlabs/evalspan/e2e","Action":"pass"}\n'
} >"$tmp/selected-pass"
expect_pass "selected passes when matching e2e tests pass" --mode selected "$tmp/selected-pass"
grep -Fq 'selected tests: 1 passed, 0 skipped' "$tmp/out"

{
	emit_event '"TestCodexGitWritableExceptHooksAndConfig"' '"run"' '""'
	emit_event '"TestCodexGitWritableExceptHooksAndConfig"' '"pass"' '""'
} >"$tmp/selected-truncated"
cat "$tmp/selected-truncated" "$tmp/no-tests" >"$tmp/parent-only"
expect_pass 'matching subtest' --mode selected --selector 'TestCodex/^sub$' "$tmp/selected-pass"
expect_fail 'wrong child' 'no selected tests passed' --mode selected --selector 'TestCodex/^other$' "$tmp/selected-pass"
expect_fail 'partial nested match' 'no selected tests passed' --mode selected --selector 'TestCodex/sub/missing' "$tmp/selected-pass"
expect_fail 'empty parent' 'no selected tests passed' --mode selected --selector 'TestCodex/sub' "$tmp/parent-only"
sed '1d' "$tmp/parent-only" >"$tmp/terminal-only"
expect_fail 'missing run' 'without run' --mode selected "$tmp/terminal-only"
cat "$tmp/selected-truncated" "$tmp/parent-only" >"$tmp/repeated"
expect_pass 'two complete executions' --mode selected --count 2 "$tmp/repeated"
expect_fail 'one execution absent' 'expected 2 passes' --mode selected --count 2 "$tmp/parent-only"
sed '3d' "$tmp/repeated" >"$tmp/missing-run"
expect_fail 'second run missing' 'without run' --mode selected --count 2 "$tmp/missing-run"
sed '4d' "$tmp/repeated" >"$tmp/missing-pass"
expect_fail 'second terminal missing' 'unfinished tests' --mode selected --count 2 "$tmp/missing-pass"
awk 'NR==2 { saved=$0; next } { print } NR==3 { print saved }' "$tmp/repeated" >"$tmp/overlap"
expect_fail 'overlapping executions' 'already running' --mode selected --count 2 "$tmp/overlap"
expect_fail "selected rejects stream missing package pass" "did not finish cleanly" --mode selected "$tmp/selected-truncated"

{
	emit_event '"TestCodexGitWritableExceptHooksAndConfig"' '"run"' '""'
	emit_event '"TestCodexGitWritableExceptHooksAndConfig"' '"pass"' '""'
	emit_event '"TestCodexFileOnlyCheckProbesSiblingImage"' '"run"' '""'
	printf '{"Package":"github.com/ivanhxlabs/evalspan/e2e","Action":"pass"}\n'
} >"$tmp/selected-unfinished"
expect_fail "selected rejects started test without terminal event" "unfinished tests" --mode selected "$tmp/selected-unfinished"

{
	emit_event '"TestCodexGitWritableExceptHooksAndConfig"' '"run"' '""'
	emit_event '"TestCodexGitWritableExceptHooksAndConfig"' '"output"' '"    codex_helpers_test.go:34: Codex CLI isn'\''t installed; tools/ci/harnesses.sh installs the pinned version\n"'
	emit_event '"TestCodexGitWritableExceptHooksAndConfig"' '"skip"' '""'
} >"$tmp/selected-skip"
expect_fail "selected rejects skipped test" "unexpected skip" --mode selected "$tmp/selected-skip"

{
	emit_event '"TestCodexGitWritableExceptHooksAndConfig"' '"run"' '""'
	emit_event '"TestCodexGitWritableExceptHooksAndConfig"' '"pass"' '""'
	emit_event '"TestHomeOwnedByAnotherUserIsRefused"' '"run"' '""'
	emit_event '"TestHomeOwnedByAnotherUserIsRefused"' '"output"' '"    home_test.go:10: only root can give a file to another user\n"'
	emit_event '"TestHomeOwnedByAnotherUserIsRefused"' '"skip"' '""'
} >"$tmp/selected-home-skip"
expect_fail "selected rejects even root-only skip" "unexpected skip" --mode selected "$tmp/selected-home-skip"

{
	emit_event '"TestCodexGitWritableExceptHooksAndConfig"' '"fail"' '""'
} >"$tmp/selected-fail"
expect_fail "selected rejects failing test" "test failed" --mode selected "$tmp/selected-fail"

{
	emit_event '"TestCodexGitWritableExceptHooksAndConfig"' '"output"' '"WARNING: DATA RACE\n"'
	emit_event '"TestCodexGitWritableExceptHooksAndConfig"' '"pass"' '""'
} >"$tmp/selected-race"
expect_fail "selected rejects data race" "DATA RACE" --mode selected "$tmp/selected-race"

expect_fail "selected rejects --allow-absent" "--allow-absent is only valid in local-focused mode" --mode selected --allow-absent codex "$tmp/selected-pass"

diffmap_bin="$tmp/diffmap-bin"
(cd "$repo_root" && go build -o "$diffmap_bin" ./tools/ci/diffmap)
(cd "$repo_root" && go test -count=1 ./tools/ci/diffmap >/dev/null)

printf 'internal/codexcli/sandbox.go\n' | "$diffmap_bin" --format kv >"$tmp/dm-codex.kv"
grep -Fxq 'require_linux=1' "$tmp/dm-codex.kv"
grep -Fxq 'selector=Test.*Codex' "$tmp/dm-codex.kv"

printf 'docs/go-ci.md\nAGENTS.md\ninternal/stats/compare.go\n' | "$diffmap_bin" --format kv >"$tmp/dm-docs.kv"
grep -Fxq 'require_linux=0' "$tmp/dm-docs.kv"
grep -Fxq 'selector=' "$tmp/dm-docs.kv"

printf 'docs/go-ci.md\n' | "$diffmap_bin" --format kv --require-linux >"$tmp/dm-force.kv"
grep -Fxq 'require_linux=1' "$tmp/dm-force.kv"
grep -Fq 'TestCodexGitWritableExceptHooksAndConfig' "$tmp/dm-force.kv"

if printf 'docs/go-ci.md\n' | "$diffmap_bin" --selector '[bad' >/dev/null 2>"$tmp/dm-bad.err"; then
	echo "expected invalid selector regexp to fail" >&2
	exit 1
fi
grep -Fq 'invalid selector regexp' "$tmp/dm-bad.err"

template="$repo_root/tools/ci/lima-ubuntu-24.04.yaml"
grep -Fq 'ubuntu-24.04-server-cloudimg-amd64.img' "$template"
grep -Fq 'ubuntu-24.04-server-cloudimg-arm64.img' "$template"
grep -Fxq 'mounts: []' "$template"
grep -Fq 'VERSION_ID="24.04"' "$template"

go_ver=$(sed -n 's/^go //p' "$repo_root/go.mod")
real_go=$(command -v go)
real_awk=$(command -v awk)
real_git=$(command -v git)
real_tar=$(command -v tar)
real_python=$(command -v python3)

make_sys_bin() {
	local dir=$1
	mkdir -p "$dir"
	for tool in awk bash cat chmod cp cut dirname env false grep head id ln mkdir mktemp mv printf pwd rm sed sh sort tar test touch tr true wc; do
		local p
		p=$(command -v "$tool" 2>/dev/null || true)
		if [ -n "$p" ] && [ -x "$p" ]; then
			ln -sf "$p" "$dir/$tool"
		fi
	done
	ln -sf "$real_go" "$dir/go"
	ln -sf "$real_git" "$dir/git"
	ln -sf "$real_tar" "$dir/tar"
	ln -sf "$real_python" "$dir/python3"
	cat >"$dir/node" <<'EOF'
#!/bin/sh
echo "v24.24.0"
EOF
	cat >"$dir/npm" <<'EOF'
#!/bin/sh
exit 0
EOF
	cat >"$dir/socat" <<'EOF'
#!/bin/sh
echo 'socat by contributors'
echo "socat version 1.8.0.0"
EOF
	cat >"$dir/zsh" <<'EOF'
#!/bin/sh
echo "zsh 5.9"
EOF
	chmod +x "$dir/node" "$dir/npm" "$dir/socat" "$dir/zsh"
}

make_fake_harnesses() {
	local dir=$1
	mkdir -p "$dir/bin"
	cat >"$dir/bin/claude" <<EOF
#!/bin/sh
echo "$CLAUDE_CODE_VERSION (Claude Code)"
EOF
	cat >"$dir/bin/pi" <<EOF
#!/bin/sh
echo "$PI_VERSION"
EOF
	cat >"$dir/bin/codex" <<EOF
#!/bin/sh
echo "codex-cli $CODEX_VERSION"
EOF
	chmod +x "$dir/bin/claude" "$dir/bin/pi" "$dir/bin/codex"
}

setup_no_lima_bin="$tmp/bin-no-lima"
make_sys_bin "$setup_no_lima_bin"
cat >"$setup_no_lima_bin/uname" <<'EOF'
#!/bin/sh
case "${1:-}" in
-s) echo Darwin ;;
-m) echo arm64 ;;
-r) echo 25.0.0 ;;
*) echo Darwin ;;
esac
EOF
chmod +x "$setup_no_lima_bin/uname"

if PATH="$setup_no_lima_bin" "$repo_root/tools/ci/setup-linux.sh" >"$tmp/out" 2>"$tmp/err"; then
	echo "expected setup-linux without limactl to fail" >&2
	exit 1
fi
grep -Fq 'missing required tool: limactl' "$tmp/err"

if PATH="$setup_no_lima_bin" "$repo_root/tools/ci/test-linux.sh" >"$tmp/out" 2>"$tmp/err"; then
	echo "expected test-linux without limactl to fail" >&2
	exit 1
fi
grep -Fq 'missing required tool: limactl' "$tmp/err"

setup_lima_bin="$tmp/bin-with-lima"
cp -R "$setup_no_lima_bin" "$setup_lima_bin"
lima_log="$tmp/lima.log"
cat >"$setup_lima_bin/limactl" <<EOF
#!/bin/sh
echo "limactl \$*" >>"$lima_log"
case "\$1" in
list)
	if [ -f "$tmp/list-error" ]; then
		echo 'LIMA_LIST_ERROR' >&2
		exit 73
	fi
	if [ -f "$tmp/vm-running" ]; then
		echo "test-vm Running"
	fi
	;;
start)
	touch "$tmp/vm-running"
	;;
shell)
	cat >/dev/null
	;;
esac
EOF
chmod +x "$setup_lima_bin/limactl"

touch "$tmp/list-error"
for script in setup-linux test-linux; do
	status=0
	PATH="$setup_lima_bin" "$repo_root/tools/ci/$script.sh" --instance test-vm >"$tmp/out" 2>"$tmp/err" || status=$?
	[ "$status" -eq 73 ]
	grep -Fxq 'LIMA_LIST_ERROR' "$tmp/err"
done
if grep -Eq '^limactl (start|shell)' "$lima_log"; then
	echo 'failed discovery must not start or provision a VM' >&2
	exit 1
fi
rm "$tmp/list-error"

PATH="$setup_lima_bin" "$repo_root/tools/ci/setup-linux.sh" --instance test-vm >"$tmp/out" 2>"$tmp/err"
grep -Fq 'target=linux/arm64' "$tmp/out"
grep -Fq 'CI PR runner is linux/amd64' "$tmp/out"
grep -Fq 'limactl start --name=test-vm --tty=false --arch=aarch64' "$lima_log"
grep -Fq 'limactl shell test-vm -- bash --noprofile --norc -euo pipefail -c' "$lima_log"

head_real=$(git -C "$repo_root" rev-parse HEAD)
PATH="$setup_lima_bin" "$repo_root/tools/ci/test-linux.sh" --instance test-vm --rev "$head_real" --count 3 --selector '^TestCodexGitWritableExceptHooksAndConfig$' >"$tmp/out" 2>"$tmp/err"
grep -Fq -- "--rev $head_real --count 3 --selector ^TestCodexGitWritableExceptHooksAndConfig$ --require-ubuntu" "$lima_log"

PATH="$setup_lima_bin" "$repo_root/tools/ci/setup-linux.sh" --verify-only --instance test-vm >"$tmp/out" 2>"$tmp/err"
grep -Fq 'linux_verify_prereqs' "$lima_log"

cat >"$setup_lima_bin/uname" <<'EOF'
#!/bin/sh
case "${1:-}" in
-s) echo Darwin ;;
-m) echo x86_64 ;;
-r) echo 25.0.0 ;;
*) echo Darwin ;;
esac
EOF
chmod +x "$setup_lima_bin/uname"
rm -f "$tmp/vm-running"
: >"$lima_log"
PATH="$setup_lima_bin" "$repo_root/tools/ci/setup-linux.sh" --instance intel-vm >"$tmp/out" 2>"$tmp/err"
grep -Fq 'target=linux/amd64' "$tmp/out"
grep -Fq 'limactl start --name=intel-vm --tty=false --arch=x86_64' "$lima_log"

rm -f "$tmp/vm-running"
if PATH="$setup_lima_bin" "$repo_root/tools/ci/test-linux.sh" --instance test-vm >"$tmp/out" 2>"$tmp/err"; then
	echo "expected test-linux with unprovisioned VM to fail" >&2
	exit 1
fi
grep -Fq "Lima instance 'test-vm' is not provisioned" "$tmp/err"

write_passing_bwrap() {
	cat >"$1/bwrap" <<'EOF'
#!/bin/sh
if [ "${1:-}" = --version ]; then
	echo "bubblewrap 0.9.0"
	exit 0
fi
exit 0
EOF
	chmod +x "$1/bwrap"
}

linux_bin="$tmp/bin-linux"
make_sys_bin "$linux_bin"
rm "$linux_bin/awk"
cat >"$linux_bin/awk" <<EOF
#!/bin/sh
if [ "\${3:-}" = /etc/os-release ]; then
	exec "$real_awk" "\$1" "\$2" "$tmp/os-release"
fi
exec "$real_awk" "\$@"
EOF
chmod +x "$linux_bin/awk"
printf 'ID=ubuntu\nVERSION_ID="24.04"\n' >"$tmp/os-release"
cat >"$linux_bin/uname" <<'EOF'
#!/bin/sh
case "${1:-}" in
-s) echo Linux ;;
-m) echo aarch64 ;;
-r) echo 6.8.0-test ;;
*) echo Linux ;;
esac
EOF
write_passing_bwrap "$linux_bin"
chmod +x "$linux_bin/uname"

state_dir="$tmp/linux-state"
make_fake_harnesses "$state_dir/harnesses"

PATH="$linux_bin" EVALSPAN_LINUX_STATE_DIR="$state_dir" "$repo_root/tools/ci/setup-linux.sh" --verify-only >"$tmp/out" 2>"$tmp/err"
grep -Fq 'Verified native Linux sandbox prerequisites' "$tmp/out"
grep -Fq 'CI PR runner is linux/amd64' "$tmp/out"

for req in bwrap socat go node git python3; do
	case "$req" in
	bwrap|socat) remedy=tools/ci/linux-sandbox.sh ;;
	go|node) remedy="mise install $req" ;;
	git|python3) remedy="sudo apt-get install $req" ;;
	esac
	mv "$linux_bin/$req" "$tmp/missing"
	if PATH="$linux_bin" EVALSPAN_LINUX_STATE_DIR="$state_dir" "$repo_root/tools/ci/setup-linux.sh" --verify-only >"$tmp/out" 2>"$tmp/err"; then
		echo "expected missing $req to block native verification" >&2
		exit 1
	fi
	grep -Fq "missing required tool: $req" "$tmp/err"
	grep -Fq "$remedy" "$tmp/err"
	mv "$tmp/missing" "$linux_bin/$req"
done

fake_repo="$tmp/fake-repo"
mkdir -p "$fake_repo/cmd/evalspan" "$fake_repo/cmd/scripted-adapter" "$fake_repo/cmd/fake-model" "$fake_repo/e2e" "$fake_repo/tools/ci/testcheck" "$fake_repo/tools/ci/diffmap" "$fake_repo/internal/codexcli" "$fake_repo/docs"
printf 'module github.com/ivanhxlabs/evalspan\n\ngo %s\n' "$go_ver" >"$fake_repo/go.mod"
printf 'package main\nfunc main() {}\n' >"$fake_repo/cmd/evalspan/main.go"
printf 'package main\nfunc main() {}\n' >"$fake_repo/cmd/scripted-adapter/main.go"
printf 'package main\nfunc main() {}\n' >"$fake_repo/cmd/fake-model/main.go"
cat >"$fake_repo/e2e/sample_test.go" <<'EOF'
package e2e

import (
	"os"
	"testing"
)

func TestACaseRunsOnClaudeCode(t *testing.T) {
	if os.Getenv("EVALSPAN_BIN") == "" {
		t.Fatal("missing EVALSPAN_BIN")
	}
}

func TestCodexGitWritableExceptHooksAndConfig(t *testing.T) {
	t.Run("exists", func(t *testing.T) {})
}

func TestCodexFileOnlyCheckProbesSiblingImage(t *testing.T) {}

func TestRunnerDirectoryMode(t *testing.T) {
	dir := t.TempDir() + "/output"
	if err := os.Mkdir(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := os.FileMode(0o755)
	if os.Getenv("PRIVATE_MASK") == "1" {
		want = 0o700
	}
	if got := info.Mode().Perm(); got != want {
		t.Fatalf("output directory mode %04o, want %04o", got, want)
	}
}

func TestSkippedControl(t *testing.T) {
	t.Skip("simulated skip")
}
EOF
cp "$repo_root/mise.toml" "$fake_repo/"
cp "$repo_root/tools/ci/harnesses.sh" "$fake_repo/tools/ci/"
cp "$repo_root/tools/ci/harness-versions.env" "$fake_repo/tools/ci/"
cp "$repo_root/tools/ci/linux-lib.sh" "$repo_root/tools/ci/mise-lib.sh" "$fake_repo/tools/ci/"
cp "$repo_root/tools/ci/test-lib.sh" "$fake_repo/tools/ci/"
cp "$repo_root/tools/ci/linux-run-inner.sh" "$fake_repo/tools/ci/"
cp "$repo_root/tools/ci/test-linux.sh" "$fake_repo/tools/ci/"
cp "$repo_root/tools/ci/check-before-push.sh" "$fake_repo/tools/ci/"
cp "$repo_root/tools/ci/testcheck/main.go" "$fake_repo/tools/ci/testcheck/"
cp "$repo_root/tools/ci/diffmap/main.go" "$fake_repo/tools/ci/diffmap/"

PATH="$linux_bin" "$fake_repo/tools/ci/linux-run-inner.sh" \
	--repo "$fake_repo" \
	--state-dir "$state_dir" \
	--rev deadbeef \
	--count 2 \
	--selector '^TestCodexGitWritableExceptHooksAndConfig$' >"$tmp/out" 2>"$tmp/err"
grep -Fq 'linux-runner: revision=deadbeef' "$tmp/out"
grep -Fq 'linux-runner: platform=linux/arm64' "$tmp/out"
grep -Fq 'CI PR runner is linux/amd64' "$tmp/out"
grep -Fq 'bwrap --unshare-all --die-with-parent --ro-bind / / true' "$tmp/out"
grep -Fq -- '-count=2' "$tmp/out"
grep -Fq 'selected tests: 1 passed, 0 skipped' "$tmp/out"

if PATH="$linux_bin" "$fake_repo/tools/ci/linux-run-inner.sh" \
	--repo "$fake_repo" \
	--state-dir "$state_dir" \
	--count 0 >"$tmp/out" 2>"$tmp/err"; then
	echo "expected --count 0 to fail" >&2
	exit 1
fi
grep -Fq 'positive integer' "$tmp/err"

run_fixture() {
	PATH="$linux_bin" "$fake_repo/tools/ci/linux-run-inner.sh" --repo "$fake_repo" --state-dir "$state_dir" "$@" >"$tmp/out" 2>"$tmp/err"
}
for mask in 0002 0077; do
	(
		umask "$mask"
		PRIVATE_MASK=0
		if [ "$mask" = 0077 ]; then PRIVATE_MASK=1; fi
		export PRIVATE_MASK
		run_fixture --selector '^TestRunnerDirectoryMode$' || { cat "$tmp/out" "$tmp/err" >&2; exit 1; }
	)
done
for release in 'ID=ubuntu VERSION_ID=22.04' 'ID=debian VERSION_ID=24.04' 'ID=ubuntu'; do
	printf '%s\n' "$release" | tr ' ' '\n' >"$tmp/os-release"
	if run_fixture --require-ubuntu; then
		echo "mandatory Ubuntu gate accepted $release" >&2
		exit 1
	fi
	grep -Fq 'Ubuntu 24.04 required' "$tmp/err"
done
printf 'ID=ubuntu\nVERSION_ID="24.04"\n' >"$tmp/os-release"
run_fixture --require-ubuntu --selector '^TestCodexGitWritableExceptHooksAndConfig$/^exists$'
grep -Fxq 'linux-runner: socat=socat version 1.8.0.0' "$tmp/out"
if run_fixture --selector '^TestCodexGitWritableExceptHooksAndConfig$/^missing$'; then
	echo 'expected empty parent not to satisfy subtest selector' >&2
	exit 1
fi
grep -Fq 'no selected tests passed' "$tmp/err"
run_fixture
grep -Fq 'selected tests: 3 passed, 0 skipped' "$tmp/out"
sample="$fake_repo/e2e/sample_test.go"
cp "$sample" "$tmp/original.go"
for required in TestACaseRunsOnClaudeCode TestCodexGitWritableExceptHooksAndConfig TestCodexFileOnlyCheckProbesSiblingImage; do
	sed "s/func $required(/func ${required}Renamed(/" "$tmp/original.go" >"$sample"
	if run_fixture; then
		echo "missing $required passed" >&2
		exit 1
	fi
	grep -Fq "missing selected test: $required" "$tmp/err"
	printf '\nfunc %s(t *testing.T) { t.Skip("unavailable") }\n' "$required" >>"$sample"
	if run_fixture; then
		echo "skipped $required passed" >&2
		exit 1
	fi
	grep -Fq "unexpected skip: $required" "$tmp/err"
done
cp "$tmp/original.go" "$sample"

bad_node_bin="$tmp/bin-bad-node"
cp -R "$linux_bin" "$bad_node_bin"
cat >"$bad_node_bin/node" <<'EOF'
#!/bin/sh
echo "v20.11.0"
EOF
chmod +x "$bad_node_bin/node"
if PATH="$bad_node_bin" "$fake_repo/tools/ci/linux-run-inner.sh" \
	--repo "$fake_repo" \
	--state-dir "$state_dir" \
	--rev deadbeef >"$tmp/out" 2>"$tmp/err"; then
	echo "expected wrong Node major version to fail in linux-run-inner" >&2
	exit 1
fi
grep -Fq 'unexpected Node major version' "$tmp/err"

if PATH="$linux_bin" "$fake_repo/tools/ci/linux-run-inner.sh" \
	--repo "$fake_repo" \
	--state-dir "$state_dir" \
	--rev deadbeef \
	--selector '^TestSkippedControl$' >"$tmp/out" 2>"$tmp/err"; then
	echo "expected skipped test in linux-run-inner to fail" >&2
	exit 1
fi
grep -Fq 'unexpected skip: TestSkippedControl' "$tmp/err"

if PATH="$linux_bin" "$fake_repo/tools/ci/linux-run-inner.sh" \
	--repo "$fake_repo" \
	--state-dir "$state_dir" \
	--rev deadbeef \
	--selector '^TestDoesNotExist$' >"$tmp/out" 2>"$tmp/err"; then
	echo "expected unmatched selector in linux-run-inner to fail" >&2
	exit 1
fi
grep -Fq 'no selected tests passed' "$tmp/err"

cat >"$linux_bin/bwrap" <<'EOF'
#!/bin/sh
if [ "${1:-}" = --version ]; then
	echo "bubblewrap 0.9.0"
	exit 0
fi
echo "bwrap: setting up uid map: Permission denied" >&2
exit 1
EOF
chmod +x "$linux_bin/bwrap"

if PATH="$linux_bin" "$fake_repo/tools/ci/linux-run-inner.sh" \
	--repo "$fake_repo" \
	--state-dir "$state_dir" \
	--rev deadbeef >"$tmp/out" 2>"$tmp/err"; then
	echo "expected blocked bwrap user namespace to fail" >&2
	exit 1
fi
grep -Fq 'Bubblewrap failed to create a user namespace' "$tmp/err"
grep -Fq 'Stand-ins and skipped tests never count as passing sandbox coverage' "$tmp/err"

write_passing_bwrap "$linux_bin"

bad_state="$tmp/bad-state"
mkdir -p "$bad_state/harnesses/bin"
if PATH="$linux_bin" "$fake_repo/tools/ci/linux-run-inner.sh" \
	--repo "$fake_repo" \
	--state-dir "$bad_state" \
	--rev deadbeef >"$tmp/out" 2>"$tmp/err"; then
	echo "expected missing harnesses in linux-run-inner to fail" >&2
	exit 1
fi
grep -Fq 'Required offline harnesses are missing or out of date' "$tmp/err"

cat >"$fake_repo/tools/ci/check.sh" <<EOF
#!/bin/sh
if [ -f "$tmp/edit-in-check" ]; then
	touch e2e/late.go
fi
if [ -f "$tmp/commit-in-check" ]; then
	git commit -q --allow-empty -m 'moved HEAD'
fi
if [ -f "$tmp/skip-in-check" ]; then
	echo "focused race tests: 1 passed, 1 skipped (absent local harnesses: pi)"
	echo "skipped: TestPiSimultaneousRefresh"
	exit 0
fi
echo "focused race tests: 1 passed, 0 skipped"
EOF
chmod +x "$fake_repo/tools/ci/check.sh"

cat >"$fake_repo/tools/ci/test-linux.sh" <<EOF
#!/bin/sh
echo "linux-runner: coverage=linux/arm64 (local ARM64 coverage; CI PR runner is linux/amd64)"
echo "linux-fake-args: \$*"
if [ -f "$tmp/edit-in-linux" ]; then
	touch e2e/late.go
fi
if [ -f "$tmp/fail-linux" ]; then
	echo "missing required tool: limactl" >&2
	exit 1
fi
EOF
chmod +x "$fake_repo/tools/ci/test-linux.sh"

printf 'package codexcli\n' >"$fake_repo/internal/codexcli/sandbox.go"
printf 'doc\n' >"$fake_repo/docs/guide.md"
(
	cd "$fake_repo"
	git init -q -b main
	git config user.name test
	git config user.email test@example.com
	git add .
	git commit -q -m init
	git switch -q -c feature
)

printf 'doc update\n' >>"$fake_repo/docs/guide.md"
(
	cd "$fake_repo"
	git add docs/guide.md
	git commit -q -m "docs only"
)

PATH="$setup_no_lima_bin" "$fake_repo/tools/ci/check-before-push.sh" --base main >"$tmp/out" 2>"$tmp/err"
grep -Fq 'require_linux: no' "$tmp/out"
grep -Fq 'result: PASS' "$tmp/out"
if grep -Fq 'linux-fake-args:' "$tmp/out"; then
	echo "did not expect docs-only diff to invoke test-linux" >&2
	exit 1
fi

PATH="$linux_bin" "$fake_repo/tools/ci/check-before-push.sh" --base main >"$tmp/out" 2>"$tmp/err"
grep -Fq 'require_linux: no' "$tmp/out"
grep -Fq 'result: PASS' "$tmp/out"

touch "$tmp/fail-linux"
if PATH="$setup_no_lima_bin" "$fake_repo/tools/ci/check-before-push.sh" --base main --require-linux >"$tmp/out" 2>"$tmp/err"; then
	echo "expected --require-linux to fail closed when Linux is unavailable" >&2
	exit 1
fi
grep -Fq 'stop and request an explicit maintainer decision' "$tmp/err"
rm -f "$tmp/fail-linux"

printf 'package codexcli\nconst x = 1\n' >"$fake_repo/internal/codexcli/sandbox.go"
(
	cd "$fake_repo"
	git add internal/codexcli/sandbox.go
	git commit -q -m "codex sandbox change"
)
head_rev=$(git -C "$fake_repo" rev-parse HEAD)

PATH="$setup_no_lima_bin" "$fake_repo/tools/ci/check-before-push.sh" --base main >"$tmp/out" 2>"$tmp/err"
grep -Fq "revision: $head_rev" "$tmp/out"
grep -Fq 'require_linux: yes' "$tmp/out"
grep -Fq "linux-fake-args: --rev $head_rev --selector Test.*Codex --require-ubuntu" "$tmp/out"
grep -Fq 'selected tests: 2 passed, 0 skipped' "$tmp/out"
grep -Fq 'result: PASS' "$tmp/out"

for phase in check linux; do
	touch "$tmp/edit-in-$phase"
	if PATH="$setup_no_lima_bin" "$fake_repo/tools/ci/check-before-push.sh" --base main >"$tmp/out" 2>"$tmp/err"; then
		echo "expected modification during $phase to fail" >&2
		exit 1
	fi
	grep -Fq 'uncommitted or untracked changes' "$tmp/err"
	rm "$tmp/edit-in-$phase" "$fake_repo/e2e/late.go"
done
touch "$tmp/commit-in-check"
if PATH="$setup_no_lima_bin" "$fake_repo/tools/ci/check-before-push.sh" --base main >"$tmp/out" 2>"$tmp/err"; then
	echo 'expected moving HEAD during check to fail' >&2
	exit 1
fi
grep -Fq 'HEAD changed during verification' "$tmp/err"
rm "$tmp/commit-in-check"
mkdir "$tmp/broken-git"
cat >"$tmp/broken-git/git" <<EOF
#!/bin/sh
if [ "\$1" = status ]; then exit 71; fi
exec "$real_git" "\$@"
EOF
chmod +x "$tmp/broken-git/git"
status=0
PATH="$tmp/broken-git:$setup_no_lima_bin" "$fake_repo/tools/ci/check-before-push.sh" --base main >"$tmp/out" 2>"$tmp/err" || status=$?
[ "$status" -eq 71 ]

touch "$tmp/skip-in-check"
if PATH="$setup_no_lima_bin" "$fake_repo/tools/ci/check-before-push.sh" --base main >"$tmp/out" 2>"$tmp/err"; then
	echo "expected platform-sensitive diff to fail closed when check.sh skips a race test" >&2
	exit 1
fi
grep -Fq 'skipped required focused race tests' "$tmp/err"
grep -Fq 'result: FAIL' "$tmp/err"
rm -f "$tmp/skip-in-check"

if PATH="$linux_bin" "$fake_repo/tools/ci/check-before-push.sh" --base main >"$tmp/out" 2>"$tmp/err"; then
	echo "expected platform-sensitive diff on native Linux to fail closed when macOS is unavailable" >&2
	exit 1
fi
grep -Fq 'macOS verification is required' "$tmp/err"
grep -Fq 'result: FAIL' "$tmp/err"

touch "$tmp/fail-linux"
if PATH="$setup_no_lima_bin" "$fake_repo/tools/ci/check-before-push.sh" --base main >"$tmp/out" 2>"$tmp/err"; then
	echo "expected platform-sensitive diff to fail closed when Linux fails" >&2
	exit 1
fi
grep -Fq 'result: FAIL' "$tmp/err"
grep -Fq 'stop and request an explicit maintainer decision' "$tmp/err"
rm -f "$tmp/fail-linux"

if PATH="$setup_no_lima_bin" "$fake_repo/tools/ci/check-before-push.sh" --base main --selector '^TestSkippedControl$' >"$tmp/out" 2>"$tmp/err"; then
	echo "expected check-before-push to fail closed on skipped selected test" >&2
	exit 1
fi
grep -Fq 'unexpected skip: TestSkippedControl' "$tmp/err"
grep -Fq 'result: FAIL' "$tmp/err"

printf 'dirty\n' >>"$fake_repo/docs/guide.md"
if PATH="$setup_no_lima_bin" "$fake_repo/tools/ci/check-before-push.sh" --base main >"$tmp/out" 2>"$tmp/err"; then
	echo "expected check-before-push to fail closed on dirty working tree" >&2
	exit 1
fi
grep -Fq 'uncommitted or untracked changes' "$tmp/err"
git -C "$fake_repo" checkout -- docs/guide.md

git -C "$fake_repo" config status.showUntrackedFiles no
printf 'package codexcli\n' >"$fake_repo/internal/codexcli/untracked.go"
if PATH="$setup_no_lima_bin" "$fake_repo/tools/ci/check-before-push.sh" --base main >"$tmp/out" 2>"$tmp/err"; then
	echo "expected check-before-push to fail closed on untracked file" >&2
	exit 1
fi
grep -Fq 'uncommitted or untracked changes' "$tmp/err"
rm -f "$fake_repo/internal/codexcli/untracked.go"

git -C "$fake_repo" mv internal/codexcli/sandbox.go internal/moved.go
git -C "$fake_repo" commit -qm 'rename sensitive file'
PATH="$setup_no_lima_bin" "$fake_repo/tools/ci/check-before-push.sh" --base HEAD^ >"$tmp/out" 2>"$tmp/err"
grep -Fq 'changed_paths: 2' "$tmp/out"
grep -Fq 'linux-fake-args:' "$tmp/out"
grep -Fq 'selected tests: 2 passed, 0 skipped' "$tmp/out"

printf 'trailing spaces   \n' >>"$fake_repo/docs/guide.md"
(
	cd "$fake_repo"
	git add docs/guide.md
	git commit -q -m "trailing whitespace"
)
if PATH="$setup_no_lima_bin" "$fake_repo/tools/ci/check-before-push.sh" --base main >"$tmp/out" 2>"$tmp/err"; then
	echo "expected check-before-push to fail closed on git diff --check error" >&2
	exit 1
fi
grep -Fq 'git diff --check main...HEAD failed' "$tmp/err"

old_repo="$tmp/old-rev-repo"
mkdir -p "$old_repo/cmd/evalspan" "$old_repo/cmd/scripted-adapter" "$old_repo/cmd/fake-model" "$old_repo/e2e"
printf 'module github.com/ivanhxlabs/evalspan\n\ngo %s\n' "$go_ver" >"$old_repo/go.mod"
printf 'package main\nfunc main() {}\n' >"$old_repo/cmd/evalspan/main.go"
printf 'package main\nfunc main() {}\n' >"$old_repo/cmd/scripted-adapter/main.go"
printf 'package main\nfunc main() {}\n' >"$old_repo/cmd/fake-model/main.go"
cat >"$old_repo/e2e/sample_test.go" <<'EOF'
package e2e

import "testing"

func TestACaseRunsOnClaudeCode(t *testing.T) {}

func TestCodexGitWritableExceptHooksAndConfig(t *testing.T) { t.Fatal("historical regression") }
EOF
printf '[tools]\ngo = "%s"\n' "$go_ver" >"$old_repo/mise.toml"
(
	cd "$old_repo"
	git init -q -b main
	git config user.name test
	git config user.email test@example.com
	git add .
	git commit -q -m "pre-318 commit without linux runner scripts"
)
old_rev=$(git -C "$old_repo" rev-parse HEAD)
mkdir -p "$old_repo/tools/ci/testcheck"
cp "$repo_root/mise.toml" "$old_repo/"
cp "$repo_root/tools/ci/linux-lib.sh" \
	"$repo_root/tools/ci/mise-lib.sh" \
	"$repo_root/tools/ci/linux-run-inner.sh" \
	"$repo_root/tools/ci/test-linux.sh" \
	"$repo_root/tools/ci/test-lib.sh" \
	"$repo_root/tools/ci/harnesses.sh" \
	"$repo_root/tools/ci/harness-versions.env" \
	"$old_repo/tools/ci/"
cp "$repo_root/tools/ci/testcheck/main.go" "$old_repo/tools/ci/testcheck/"
(
	cd "$old_repo"
	sed 's/t.Fatal("historical regression")//' e2e/sample_test.go >"$tmp/fixed.go"
	mv "$tmp/fixed.go" e2e/sample_test.go
	git add .
	git commit -q -m "add runner on HEAD"
)
run_revision() {
	PATH="$linux_bin" EVALSPAN_LINUX_STATE_DIR="$state_dir" \
		"$old_repo/tools/ci/test-linux.sh" --rev "$1" --selector '^TestCodexGitWritableExceptHooksAndConfig$' >"$tmp/out" 2>"$tmp/err"
}
if run_revision "$old_rev"; then
	echo 'expected the regression in the archived source' >&2
	exit 1
fi
grep -Fq "linux-runner: revision=$old_rev" "$tmp/out"
grep -Fq 'historical regression' "$tmp/err"
run_revision HEAD
grep -Fq 'selected tests: 1 passed, 0 skipped' "$tmp/out"
printf '[tools]\n' >"$old_repo/mise.toml"
if run_revision HEAD; then
	echo 'expected missing runner Node pin to fail' >&2
	exit 1
fi
grep -Fq 'mise.toml node () must be an exact' "$tmp/err"
git -C "$old_repo" checkout -- mise.toml

git -C "$old_repo" config status.showUntrackedFiles no
printf 'package e2e\nimport "testing"\nfunc TestUntrackedDirtyFile(t *testing.T) {}\n' >"$old_repo/e2e/untracked_test.go"
PATH="$linux_bin" EVALSPAN_LINUX_STATE_DIR="$state_dir" \
	"$old_repo/tools/ci/test-linux.sh" --selector '^TestUntrackedDirtyFile$' >"$tmp/out" 2>"$tmp/err"
grep -Fq '+dirty' "$tmp/out"
grep -Fq 'selected tests: 1 passed, 0 skipped' "$tmp/out"

echo "linux-controls: all opposite-outcome controls passed"
