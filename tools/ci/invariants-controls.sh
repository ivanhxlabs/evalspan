#!/bin/bash
set -euo pipefail

repo_root=$(cd "$(dirname "$0")/../.." && pwd -P)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

checker="$tmp/invariants"
build_checker() {
	(cd "$repo_root" && go build -o "$checker" ./tools/ci/invariants)
}

run_check() {
	"$checker" --root "$1" >"$tmp/out" 2>"$tmp/err"
}

expect_pass() {
	dir=$1
	label=$2
	if ! run_check "$dir"; then
		printf 'expected pass (%s), got failure:\nstdout:\n%s\nstderr:\n%s\n' "$label" "$(cat "$tmp/out")" "$(cat "$tmp/err")" >&2
		exit 1
	fi
}

expect_fail() {
	dir=$1
	want=$2
	label=$3
	if run_check "$dir"; then
		printf 'expected failure (%s), got pass:\nstdout:\n%s\n' "$label" "$(cat "$tmp/out")" >&2
		exit 1
	fi
	if ! LC_ALL=C grep -aFq -- "$want" "$tmp/out" "$tmp/err"; then
		printf 'failure (%s) did not mention %q:\nstdout:\n%s\nstderr:\n%s\n' "$label" "$want" "$(cat "$tmp/out")" "$(cat "$tmp/err")" >&2
		exit 1
	fi
}

new_clean_repo() {
	dir="$tmp/$1"
	rm -rf "$dir"
	mkdir -p "$dir/e2e" "$dir/tools/helper" "$dir/internal/plan" "$dir/cmd/evalspan"
	cat >"$dir/go.mod" <<'EOF'
module example.com/evalspan

go 1.27.5
EOF
	cat >"$dir/internal/plan/plan.go" <<'EOF'
package plan

func Name() string {
	return "json.Unmarshal"
}
EOF
	cat >"$dir/cmd/evalspan/main.go" <<'EOF'
package main

func main() {}
EOF
	cat >"$dir/e2e/smoke_test.go" <<'EOF'
package e2e

import "testing"

func TestSmoke(t *testing.T) {
	_ = "example.com/evalspan/internal/plan"
}
EOF
	cat >"$dir/tools/helper/helper_test.go" <<'EOF'
package helper

import "testing"

func TestHelper(t *testing.T) {}
EOF
	printf '%s\n' "$dir"
}

build_checker

clean=$(new_clean_repo tb-clean)
expect_pass "$clean" "clean repo with e2e and tools tests passes"

mkdir -p "$clean/internal/plan/testdata"
cat >"$clean/internal/plan/testdata/fixture_test.go" <<'EOF'
package fixture
EOF
expect_pass "$clean" "testdata *_test.go fixture is ignored"

d=$(new_clean_repo tb-internal-test)
cat >"$d/internal/plan/plan_test.go" <<'EOF'
package plan

import "testing"

func TestPlan(t *testing.T) {}
EOF
expect_fail "$d" "internal/plan/plan_test.go" "rejects *_test.go under internal/"

d=$(new_clean_repo tb-cmd-test)
cat >"$d/cmd/evalspan/main_test.go" <<'EOF'
package main

import "testing"

func TestMainFn(t *testing.T) {}
EOF
expect_fail "$d" "cmd/evalspan/main_test.go" "rejects *_test.go under cmd/"

d=$(new_clean_repo tb-root-test)
cat >"$d/root_test.go" <<'EOF'
package root

import "testing"

func TestRoot(t *testing.T) {}
EOF
expect_fail "$d" "root_test.go" "rejects *_test.go at repo root"

d=$(new_clean_repo tb-e2e-internal-import)
cat >"$d/e2e/bad_test.go" <<'EOF'
package e2e

import (
	"testing"

	"example.com/evalspan/internal/plan"
)

func TestBad(t *testing.T) { _ = plan.Name() }
EOF
expect_fail "$d" "e2e/bad_test.go" "rejects direct e2e import of internal/"

d=$(new_clean_repo tb-e2e-alias-import)
cat >"$d/e2e/helper.go" <<'EOF'
package e2e

import _ "example.com/evalspan/internal/plan"
EOF
expect_fail "$d" "e2e/helper.go" "rejects non-test e2e helper blank-importing internal/"

d=$(new_clean_repo tb-e2e-buildtag)
mkdir -p "$d/e2e/sub"
cat >"$d/e2e/sub/linux_only_test.go" <<'EOF'
//go:build linux && darwin

package sub

import p "example.com/evalspan/internal/plan"

var _ = p.Name
EOF
expect_fail "$d" "e2e/sub/linux_only_test.go" "rejects build-tagged nested e2e import of internal/"

empty="$tmp/tb-empty"
mkdir -p "$empty"
expect_fail "$empty" "go.mod" "fails closed when go.mod is missing"

no_go="$tmp/tb-no-go"
mkdir -p "$no_go"
printf 'module example.com/evalspan\n\ngo 1.27.5\n' >"$no_go/go.mod"
expect_fail "$no_go" "no Go files" "fails closed when repo has no Go files"

bad_syntax=$(new_clean_repo tb-syntax)
printf 'package plan\nfunc (\n' >"$bad_syntax/internal/plan/broken.go"
expect_fail "$bad_syntax" "internal/plan/broken.go" "fails closed on invalid Go syntax"

sj_clean=$(new_clean_repo sj-clean)
mkdir -p \
	"$sj_clean/internal/strictjson" \
	"$sj_clean/internal/fakemodel" \
	"$sj_clean/internal/claudecode" \
	"$sj_clean/internal/pi" \
	"$sj_clean/internal/events" \
	"$sj_clean/internal/compat" \
	"$sj_clean/internal/check" \
	"$sj_clean/cmd/fake-model" \
	"$sj_clean/cmd/scripted-adapter"
cat >"$sj_clean/internal/plan/marshal.go" <<'EOF'
package plan

import (
	"encoding/json"
	other "example.com/other/json"
)

func MarshalOnly(v any) ([]byte, error) {
	_ = other.Unmarshal
	return json.Marshal(v)
}
EOF
cat >"$sj_clean/e2e/parse_test.go" <<'EOF'
package e2e

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	var v any
	_ = json.Unmarshal([]byte("{}"), &v)
	_ = json.NewDecoder(strings.NewReader("{}")).Decode(&v)
}
EOF
cat >"$sj_clean/tools/helper/parse.go" <<'EOF'
package helper

import "encoding/json"

func Parse(data []byte, v any) error { return json.Unmarshal(data, v) }
EOF
cat >"$sj_clean/internal/strictjson/strictjson.go" <<'EOF'
package strictjson

import (
	"bytes"
	"encoding/json"
)

func DecodeOpen(data []byte, v any) error {
	_ = json.NewDecoder(bytes.NewReader(data))
	return json.Unmarshal(data, v)
}
EOF
cat >"$sj_clean/internal/fakemodel/fakemodel.go" <<'EOF'
package fakemodel

import "encoding/json"

func Read(data []byte, v any) error { return json.Unmarshal(data, v) }
EOF
cat >"$sj_clean/internal/claudecode/translate.go" <<'EOF'
package claudecode

import "encoding/json"

func Read(data []byte, v any) error { return json.Unmarshal(data, v) }
EOF
cat >"$sj_clean/internal/pi/translate.go" <<'EOF'
package pi

import "encoding/json"

func Read(data []byte, v any) error { return json.Unmarshal(data, v) }
EOF
cat >"$sj_clean/internal/events/events.go" <<'EOF'
package events

import "encoding/json"

func Read(data []byte, v any) error { return json.Unmarshal(data, v) }
EOF
cat >"$sj_clean/internal/compat/builtin.go" <<'EOF'
package compat

import "encoding/json"

func Read(data []byte, v any) error { return json.Unmarshal(data, v) }
EOF
cat >"$sj_clean/internal/check/tool.go" <<'EOF'
package check

import (
	"bytes"
	"encoding/json"
)

func Compact(raw []byte) error {
	var v any
	return json.NewDecoder(bytes.NewReader(raw)).Decode(&v)
}
EOF
cat >"$sj_clean/cmd/fake-model/main.go" <<'EOF'
package main

import "encoding/json"

func main() {
	var v any
	_ = json.Unmarshal([]byte("{}"), &v)
}
EOF
cat >"$sj_clean/cmd/scripted-adapter/main.go" <<'EOF'
package main

import "encoding/json"

func main() {
	var v any
	_ = json.Unmarshal([]byte("{}"), &v)
}
EOF
expect_pass "$sj_clean" "clean repo with allowlisted translators and non-encoding/json passes"

expect_file_fail() {
	name=$1
	rel=$2
	want=$3
	label=$4
	d=$(new_clean_repo "$name")
	mkdir -p "$d/$(dirname "$rel")"
	cat >"$d/$rel"
	expect_fail "$d" "$want" "$label"
}

expect_file_fail sj-plan-unmarshal internal/plan/bad.go "internal/plan/bad.go:5:" "rejects json.Unmarshal in internal/plan" <<'EOF'
package plan

import "encoding/json"

func Read(data []byte, v any) error { return json.Unmarshal(data, v) }
EOF

expect_file_fail sj-batch-unmarshal internal/batch/batch.go "internal/batch/batch.go:5:" "rejects json.Unmarshal in internal/batch" <<'EOF'
package batch

import "encoding/json"

func Read(data []byte, v any) error { return json.Unmarshal(data, v) }
EOF

expect_file_fail sj-compat-store internal/compat/store.go "internal/compat/store.go:5:" "rejects json.Unmarshal in internal/compat/store.go" <<'EOF'
package compat

import "encoding/json"

func Load(data []byte, v any) error { return json.Unmarshal(data, v) }
EOF

expect_file_fail sj-claudecode-non-translate internal/claudecode/claudecode.go "internal/claudecode/claudecode.go:5:" "rejects json.Unmarshal outside translate.go in internal/claudecode" <<'EOF'
package claudecode

import "encoding/json"

func Status(data []byte, v any) error { return json.Unmarshal(data, v) }
EOF

expect_file_fail sj-check-tool-unmarshal internal/check/tool.go "internal/check/tool.go:5:" "rejects json.Unmarshal in internal/check/tool.go even though NewDecoder is allowlisted" <<'EOF'
package check

import "encoding/json"

func Bad(data []byte, v any) error { return json.Unmarshal(data, v) }
EOF

expect_file_fail sj-cmd-evalspan cmd/evalspan/bad.go "cmd/evalspan/bad.go:5:" "rejects json.Unmarshal in cmd/evalspan" <<'EOF'
package main

import "encoding/json"

func read(data []byte, v any) error { return json.Unmarshal(data, v) }
EOF

expect_file_fail sj-new-internal-pkg internal/judge/reply.go "internal/judge/reply.go:5:" "default-deny catches json.Unmarshal in a new internal package" <<'EOF'
package judge

import "encoding/json"

func Parse(data []byte, v any) error { return json.Unmarshal(data, v) }
EOF

expect_file_fail sj-alias internal/adapter/bad.go "internal/adapter/bad.go:5:" "rejects aliased encoding/json Unmarshal" <<'EOF'
package adapter

import rawjson "encoding/json"

func Parse(data []byte, v any) error { return rawjson.Unmarshal(data, v) }
EOF

expect_file_fail sj-dot-import internal/adapter/dot.go "internal/adapter/dot.go:5:" "rejects dot-imported encoding/json Unmarshal" <<'EOF'
package adapter

import . "encoding/json"

func Parse(data []byte, v any) error { return Unmarshal(data, v) }
EOF

expect_file_fail sj-fn-value internal/plan/fn.go "internal/plan/fn.go:5:" "rejects function-value reference to json.Unmarshal" <<'EOF'
package plan

import "encoding/json"

var decodeFn = json.Unmarshal
EOF

expect_file_fail sj-new-decoder internal/plan/dec.go "internal/plan/dec.go:8:" "rejects json.NewDecoder in internal/plan" <<'EOF'
package plan

import (
	"bytes"
	"encoding/json"
)

func Parse(data []byte, v any) error { return json.NewDecoder(bytes.NewReader(data)).Decode(v) }
EOF

expect_file_fail sj-v2 internal/plan/v2.go "internal/plan/v2.go:5:" "rejects encoding/json/v2 Unmarshal in internal/plan" <<'EOF'
package plan

import jsonv2 "encoding/json/v2"

func Parse(data []byte, v any) error { return jsonv2.Unmarshal(data, v) }
EOF

"$checker" --list-allowlist >"$tmp/allow.out" 2>"$tmp/allow.err"
if [ -s "$tmp/allow.err" ]; then
	printf 'unexpected stderr from --list-allowlist:\n%s\n' "$(cat "$tmp/allow.err")" >&2
	exit 1
fi
for entry in \
	'internal/strictjson/ [Unmarshal,NewDecoder]: ' \
	'internal/fakemodel/ [Unmarshal]: ' \
	'internal/claudecode/translate.go [Unmarshal]: ' \
	'internal/pi/translate.go [Unmarshal]: ' \
	'internal/events/events.go [Unmarshal]: ' \
	'internal/compat/builtin.go [Unmarshal]: ' \
	'internal/compat/eval.go [Unmarshal]: ' \
	'internal/compat/probe.go [Unmarshal]: ' \
	'internal/compat/run.go [Unmarshal]: ' \
	'internal/check/tool.go [NewDecoder]: ' \
	'cmd/fake-model/main.go [Unmarshal]: ' \
	'cmd/scripted-adapter/main.go [Unmarshal]: '
do
	grep -Fq -- "$entry" "$tmp/allow.out"
done
if grep -Evq '^[^[:space:]]+ \[[^]]+\]: .+$' "$tmp/allow.out"; then
	printf 'malformed allowlist line:\n%s\n' "$(cat "$tmp/allow.out")" >&2
	exit 1
fi

