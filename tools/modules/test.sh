#!/bin/sh
set -eu

dir=$(dirname "$0")
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cp "$dir/check.sh" "$dir/blocked.txt" "$tmp/"
allowed=example.org/allowed
blocked=github.com/promptfoo/promptfoo
printf '%s\n' "$allowed" "$blocked" > "$tmp/approved.txt"

refuse() {
	if printf '%s\n' "$1" | "$tmp/check.sh" 2>"$tmp/stderr"; then
		echo "audit unexpectedly accepted $1 ($2)" >&2
		exit 1
	else
		got=$?
	fi
	expected=${3-1}
	if [ "$got" -ne "$expected" ]; then
		echo "audit refused $1 with status $got, not $expected:" >&2
		cat "$tmp/stderr" >&2
		exit 1
	fi
	if ! grep -F -- "$2" "$tmp/stderr" >/dev/null; then
		echo "audit refused $1 without saying \"$2\":" >&2
		cat "$tmp/stderr" >&2
		exit 1
	fi
}

printf '%s\n' "$allowed" | "$tmp/check.sh"
refuse "$blocked" "blocked module: $blocked matches"
refuse example.org/unknown 'module not approved: example.org/unknown'

mkdir "$tmp/local"
printf 'module example.org/project\nrequire %s v1.0.0\nreplace %s => ./local\n' "$allowed" "$allowed" > "$tmp/go.mod"
printf 'module %s\n' "$allowed" > "$tmp/local/go.mod"
(
	cd "$tmp"
	export GOPROXY=off GOWORK=off
	if ./check.sh --all; then
		echo 'audit unexpectedly accepted an unapproved replacement' >&2
		exit 1
	fi
	printf './local\n' >> approved.txt
	./check.sh --all
)

printf '[\n' > "$tmp/blocked.txt"
refuse "$allowed" "can't match modules against the policy list $tmp/blocked.txt:" 2
odd="$tmp/a\\cb"
mkdir "$odd"
cp "$tmp/check.sh" "$tmp/blocked.txt" "$tmp/approved.txt" "$odd/"
if printf '%s\n' "$allowed" | "$odd/check.sh" 2>"$tmp/stderr"; then
	echo 'audit unexpectedly accepted a malformed blocklist' >&2
	exit 1
fi
if ! grep -F -- "can't match modules against the policy list $odd/blocked.txt: " "$tmp/stderr" >/dev/null; then
	echo "audit mangled the policy list path $odd:" >&2
	cat "$tmp/stderr" >&2
	exit 1
fi
rm "$tmp/blocked.txt"
refuse "$allowed" "can't load policy entries from $tmp/blocked.txt" 2
cp "$dir/blocked.txt" "$tmp/"
rm "$tmp/approved.txt"
refuse "$allowed" "can't load policy entries from $tmp/approved.txt" 2
