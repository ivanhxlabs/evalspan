#!/bin/bash
set -euo pipefail

repo_root=$(cd "$(dirname "$0")/../.." && pwd -P)
shellcheck_bin="$repo_root/tools/ci/shellcheck.sh"
private_paths_bin="$repo_root/tools/ci/private-paths.sh"

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

init_repo() {
	mkdir -p "$1"
	git -C "$1" init -q
}

stage_all() {
	git -C "$1" add -A
}

expect_pass() {
	dir=$1
	cmd=$2
	label=$3
	if ! (cd "$dir" && "$cmd") >"$tmp/out" 2>"$tmp/err"; then
		printf 'expected pass (%s), got failure:\nstdout:\n%s\nstderr:\n%s\n' "$label" "$(cat "$tmp/out")" "$(cat "$tmp/err")" >&2
		exit 1
	fi
}

expect_fail() {
	dir=$1
	cmd=$2
	want=$3
	label=$4
	if (cd "$dir" && "$cmd") >"$tmp/out" 2>"$tmp/err"; then
		printf 'expected failure (%s), got pass\nstdout:\n%s\n' "$label" "$(cat "$tmp/out")" >&2
		exit 1
	fi
	if ! LC_ALL=C grep -aFq -- "$want" "$tmp/out" "$tmp/err"; then
		printf 'failure (%s) did not mention %q:\nstdout:\n%s\nstderr:\n%s\n' "$label" "$want" "$(cat "$tmp/out")" "$(cat "$tmp/err")" >&2
		exit 1
	fi
}

sc_empty="$tmp/sc-empty"
init_repo "$sc_empty"
printf 'hello\n' >"$sc_empty/README.md"
stage_all "$sc_empty"
expect_fail "$sc_empty" "$shellcheck_bin" "no tracked shell scripts" "shellcheck fails closed when empty"

sc_good="$tmp/sc-good"
init_repo "$sc_good"
mkdir -p "$sc_good/tools/ci" "$sc_good/.githooks" "$sc_good/.agents/skills/demo/scripts"
printf 'FOO=bar\n' >"$sc_good/tools/ci/vars.env"
cat >"$sc_good/tools/ci/ok.sh" <<'EOF'
#!/bin/sh
set -eu
. "$(dirname "$0")/vars.env"
printf '%s\n' "$FOO"
EOF
cat >"$sc_good/.githooks/pre-push" <<'EOF'
#!/bin/sh
set -eu
printf 'ok\n'
EOF
cat >"$sc_good/.agents/skills/demo/scripts/run" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
x="ok"
printf '%s\n' "$x"
EOF
cat >"$sc_good/.agents/skills/demo/scripts/helper.py" <<'EOF'
#!/usr/bin/env python3
print("not shell")
EOF
stage_all "$sc_good"
expect_pass "$sc_good" "$shellcheck_bin" "shellcheck accepts clean scripts and ignores python"

cat >"$sc_good/.githooks/pre-push" <<'EOF'
#!/bin/sh
echo $1
EOF
stage_all "$sc_good"
expect_fail "$sc_good" "$shellcheck_bin" "SC2086" "shellcheck catches extensionless hook defect"

cat >"$sc_good/.githooks/pre-push" <<'EOF'
#!/bin/sh
set -eu
printf 'ok\n'
EOF
cat >"$sc_good/.agents/skills/demo/scripts/run" <<'EOF'
#!/usr/bin/env bash
echo $1
EOF
stage_all "$sc_good"
expect_fail "$sc_good" "$shellcheck_bin" "SC2086" "shellcheck catches env-bash extensionless script defect"

pp_empty="$tmp/pp-empty"
init_repo "$pp_empty"
expect_fail "$pp_empty" "$private_paths_bin" "no tracked files" "private-paths fails closed when empty"

pp_ok="$tmp/pp-ok"
init_repo "$pp_ok"
u_root="/Users"
h_root="/home"
win_root='C:\Users'
win_slash='C:/Users'
win_esc='C:\\Users'
u_esc='\/Users'
h_esc='\/home'
cat >"$pp_ok/docs.md" <<EOF
Placeholders: ${u_root}/<name>/project ${h_root}/<user>/repo file://${u_root}/<name>/x ${u_root}/\$USER/work ${h_root}/\${USER}/work ${win_root}\\<name>\\proj ${win_root}\\%USERNAME%\\proj
Escaped: "error\n${u_root}/<name>/x" "\u003e${u_root}/\u003cname\u003e/x" "https:\/\/example.test\/home\/docs" "\/Users\/<name>\/x"
Nested: \$RUN/sandbox${h_root}/.codex <parent>${h_root}/.codex "${h_root}/.codex" https://example.test${h_root}/docs
EOF
ln -s "../sandbox${h_root}/docs" "$pp_ok/link"
printf '\000\377 %s/<name>/x\n' "$u_root" >"$pp_ok/data.bin"
stage_all "$pp_ok"
expect_pass "$pp_ok" "$private_paths_bin" "private-paths allows placeholders and nested home paths"

for sample in \
	"${u_root}/alice/project" \
	"HOME=${u_root}/alice" \
	"file://${u_root}/alice/file.go" \
	"file://localhost${u_root}/alice/file.go" \
	"<b>${u_root}/alice/bar</b>" \
	"foo-${u_root}/alice/bar" \
	"foo}${u_root}/alice/bar" \
	"foo.${u_root}/alice/bar" \
	"\$${u_root}/alice/bar" \
	"${h_root}/bob/project" \
	"\"${h_root}/bob\"" \
	"${win_root}\\alice\\project" \
	"${win_slash}/alice/project" \
	"${win_esc}\\\\alice\\\\project" \
	"\"error\\n${u_root}/alice/project\"" \
	"\"error\\r${u_root}/alice/project\"" \
	"\"error\\t${h_root}/bob/project\"" \
	"\"error\\n${win_esc}\\\\alice\"" \
	"\"\\u003e${u_root}/alice/project\"" \
	"\"\\u003E${h_root}/bob\"" \
	"\"\\u0026${win_esc}\\\\alice\"" \
	"\"${u_esc}\\/alice\\/project\"" \
	"\"error\\n${h_esc}\\/bob\"" \
	"\"file:\\/\\/${u_esc}\\/alice\"" \
	"\"file:\\/\\/localhost${u_esc}\\/alice\""
do
	pp_bad="$tmp/pp-bad"
	rm -rf "$pp_bad"
	init_repo "$pp_bad"
	printf 'header\nleaked: %s\n' "$sample" >"$pp_bad/leak.txt"
	stage_all "$pp_bad"
	expect_fail "$pp_bad" "$private_paths_bin" "leak.txt:2:" "private-paths catches $sample"
done

for bytes in '\000' '\377'; do
	pp_binary="$tmp/pp-binary"
	rm -rf "$pp_binary"
	init_repo "$pp_binary"
	printf "header\n${bytes} leaked: %s\n" "${u_root}/alice/project" >"$pp_binary/leak.bin"
	stage_all "$pp_binary"
	expect_fail "$pp_binary" "$private_paths_bin" "leak.bin:2:" "private-paths catches a leak after byte $bytes"
done

pp_link="$tmp/pp-link"
init_repo "$pp_link"
printf 'clean\n' >"$pp_link/README.md"
ln -s "${u_root}/alice/project" "$pp_link/leak-link"
stage_all "$pp_link"
expect_fail "$pp_link" "$private_paths_bin" "leak-link:1:" "private-paths catches a symlink target"
