#!/bin/sh
# Exercise the policy against copies, never the repository's lists.
set -eu

dir=$(dirname "$0")
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cp "$dir/check.sh" "$dir/blocked.txt" "$tmp/"
allowed=example.org/allowed
blocked=github.com/promptfoo/promptfoo
printf '%s\n' "$allowed" "$blocked" > "$tmp/approved.txt"

refuse() {
	if printf '%s\n' "$1" | "$tmp/check.sh"; then
		echo "audit unexpectedly accepted $1 ($2)" >&2
		exit 1
	fi
}

printf '%s\n' "$allowed" | "$tmp/check.sh"
refuse "$blocked" 'blocked despite approval'
refuse example.org/unknown 'unapproved'

# An approved dependency replaced by a local directory needs separate approval.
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
refuse "$allowed" 'invalid blocklist'
rm "$tmp/blocked.txt"
refuse "$allowed" 'missing blocklist'
cp "$dir/blocked.txt" "$tmp/"
rm "$tmp/approved.txt"
refuse "$allowed" 'missing approved list'
