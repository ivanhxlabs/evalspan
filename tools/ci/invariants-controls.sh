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

expect_failure() {
	local dir=$1 expected=$2 want=$3 label=$4 status=0
	run_check "$dir" || status=$?
	if [ "$status" -ne "$expected" ] || ! LC_ALL=C grep -aFq -- "$want" "$tmp/err"; then
		printf '%s: expected exit %s and "%s" on stderr, got exit %s:\nstdout:\n%s\nstderr:\n%s\n' \
			"$label" "$expected" "$want" "$status" "$(cat "$tmp/out")" "$(cat "$tmp/err")" >&2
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

d=$(new_clean_repo tb-testdata-helper)
mkdir -p "$d/e2e/testdata/helper"
cat >"$d/e2e/import_test.go" <<'EOF'
package e2e

import _ "example.com/evalspan/e2e/testdata/helper"
EOF
printf 'package helper\n' >"$d/e2e/testdata/helper/helper.go"
expect_pass "$d" "e2e can import a testdata helper"
printf 'import _ "example.com/evalspan/internal/plan"\n' >>"$d/e2e/testdata/helper/helper.go"
(cd "$d" && GOWORK=off go test -c -o "$tmp/e2e.test" ./e2e)
expect_failure "$d" 1 "e2e/testdata/helper/helper.go:2: e2e package imports internal package" "rejects compiled testdata helper importing internal/"

for sub in testdata vendor .hidden; do
	d=$(new_clean_repo "tb-$sub")
	mkdir -p "$d/internal/plan/$sub"
	rel="internal/plan/$sub/fixture_test.go"
	printf 'package fixture\n' >"$d/$rel.txt"
	expect_pass "$d" "ignores inert fixture text in $sub"
	mv "$d/$rel.txt" "$d/$rel"
	expect_failure "$d" 1 "$rel: test file outside e2e/ and tools/" "rejects *_test.go outside the boundary in $sub"
done

d=$(new_clean_repo tb-internal-test)
cat >"$d/internal/plan/plan_test.go" <<'EOF'
package plan

import "testing"

func TestPlan(t *testing.T) {}
EOF
expect_failure "$d" 1 "internal/plan/plan_test.go: test file outside e2e/ and tools/" "rejects *_test.go under internal/"

d=$(new_clean_repo tb-cmd-test)
cat >"$d/cmd/evalspan/main_test.go" <<'EOF'
package main

import "testing"

func TestMainFn(t *testing.T) {}
EOF
expect_failure "$d" 1 "cmd/evalspan/main_test.go: test file outside e2e/ and tools/" "rejects *_test.go under cmd/"

d=$(new_clean_repo tb-root-test)
cat >"$d/root_test.go" <<'EOF'
package root

import "testing"

func TestRoot(t *testing.T) {}
EOF
expect_failure "$d" 1 "root_test.go: test file outside e2e/ and tools/" "rejects *_test.go at repo root"

d=$(new_clean_repo tb-e2e-internal-import)
cat >"$d/e2e/bad_test.go" <<'EOF'
package e2e

import (
	"testing"

	"example.com/evalspan/internal/plan"
)

func TestBad(t *testing.T) { _ = plan.Name() }
EOF
expect_failure "$d" 1 "e2e/bad_test.go:6: e2e package imports internal package" "rejects direct e2e import of internal/"

d=$(new_clean_repo tb-e2e-alias-import)
cat >"$d/e2e/helper.go" <<'EOF'
package e2e

import _ "example.com/evalspan/internal/plan"
EOF
expect_failure "$d" 1 "e2e/helper.go:3: e2e package imports internal package" "rejects non-test e2e helper blank-importing internal/"

d=$(new_clean_repo tb-e2e-buildtag)
mkdir -p "$d/e2e/sub"
cat >"$d/e2e/sub/linux_only_test.go" <<'EOF'
//go:build linux && darwin

package sub

import p "example.com/evalspan/internal/plan"

var _ = p.Name
EOF
expect_failure "$d" 1 "e2e/sub/linux_only_test.go:5: e2e package imports internal package" "rejects build-tagged nested e2e import of internal/"

empty="$tmp/tb-empty"
mkdir -p "$empty"
expect_failure "$empty" 2 "open $empty/go.mod:" "fails closed when go.mod is missing"

no_go="$tmp/tb-no-go"
mkdir -p "$no_go"
printf 'module example.com/evalspan\n\ngo 1.27.5\n' >"$no_go/go.mod"
expect_failure "$no_go" 2 "no Go files found to check" "fails closed when repo has no Go files"

bad_syntax=$(new_clean_repo tb-syntax)
printf 'package plan\n\nimport "encoding/json"\n\nvar decodeFn = json.\n' >"$bad_syntax/internal/plan/fn.go"
expect_failure "$bad_syntax" 2 "internal/plan/fn.go:5:" "syntax error at the decoder reference is an inspection failure"

unmarshal_fixture() {
	cat <<EOF
package $1

import "encoding/json"

func Read(data []byte, v any) error { return json.Unmarshal(data, v) }
EOF
}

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
unmarshal_fixture helper >"$sj_clean/tools/helper/parse.go"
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
unmarshal_fixture fakemodel >"$sj_clean/internal/fakemodel/fakemodel.go"
unmarshal_fixture claudecode >"$sj_clean/internal/claudecode/translate.go"
unmarshal_fixture pi >"$sj_clean/internal/pi/translate.go"
unmarshal_fixture events >"$sj_clean/internal/events/events.go"
unmarshal_fixture compat >"$sj_clean/internal/compat/builtin.go"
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
	local name=$1 rel=$2 line=$3 symbol=$4 d
	d=$(new_clean_repo "$name")
	mkdir -p "$d/$(dirname "$rel")"
	cat >"$d/$rel"
	expect_failure "$d" 1 "$rel:$line: raw $symbol is forbidden here; use internal/strictjson" "$name"
}

expect_unmarshal_failure() {
	local name=$1 pkg=$2 rel=$3
	unmarshal_fixture "$pkg" | expect_file_fail "$name" "$rel" 5 encoding/json.Unmarshal
}

expect_unmarshal_failure sj-plan-unmarshal plan internal/plan/bad.go
expect_unmarshal_failure sj-batch-unmarshal batch internal/batch/batch.go
expect_unmarshal_failure sj-compat-store compat internal/compat/store.go
expect_unmarshal_failure sj-claudecode-non-translate claudecode internal/claudecode/claudecode.go
expect_unmarshal_failure sj-check-tool-unmarshal check internal/check/tool.go
expect_unmarshal_failure sj-cmd-evalspan main cmd/evalspan/bad.go
expect_unmarshal_failure sj-new-internal-pkg judge internal/judge/reply.go
expect_unmarshal_failure sj-hidden helper internal/plan/.hidden/helper.go

expect_file_fail sj-alias internal/adapter/bad.go 5 encoding/json.Unmarshal <<'EOF'
package adapter

import rawjson "encoding/json"

func Parse(data []byte, v any) error { return rawjson.Unmarshal(data, v) }
EOF

expect_file_fail sj-dot-import internal/adapter/dot.go 5 encoding/json.Unmarshal <<'EOF'
package adapter

import . "encoding/json"

func Parse(data []byte, v any) error { return Unmarshal(data, v) }
EOF

expect_file_fail sj-fn-value internal/plan/fn.go 5 encoding/json.Unmarshal <<'EOF'
package plan

import "encoding/json"

var decodeFn = json.Unmarshal
EOF

expect_file_fail sj-new-decoder internal/plan/dec.go 8 encoding/json.NewDecoder <<'EOF'
package plan

import (
	"bytes"
	"encoding/json"
)

func Parse(data []byte, v any) error { return json.NewDecoder(bytes.NewReader(data)).Decode(v) }
EOF

d=$(new_clean_repo sj-v2-types)
cat >"$d/internal/plan/types.go" <<'EOF'
package plan

import (
	jsonv2 "encoding/json/v2"
	"time"
)

var _ jsonv2.Unmarshaler = (*time.Time)(nil)
var _ jsonv2.UnmarshalerFrom
var _ *jsonv2.Unmarshalers
EOF
(cd "$d" && GOWORK=off go build ./internal/plan)
expect_pass "$d" "allows encoding/json/v2 type references"

expect_file_fail sj-v2 internal/plan/v2.go 5 encoding/json/v2.Unmarshal <<'EOF'
package plan

import jsonv2 "encoding/json/v2"

func Parse(data []byte, v any) error { return jsonv2.Unmarshal(data, v) }
EOF

for symbol in UnmarshalRead UnmarshalDecode; do
	expect_file_fail "sj-v2-$symbol" internal/plan/v2.go 5 "encoding/json/v2.$symbol" <<EOF
package plan

import jsonv2 "encoding/json/v2"

var decodeFn = jsonv2.$symbol
EOF
done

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

