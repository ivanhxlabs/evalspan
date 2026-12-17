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

# refuse MODULE REASON: the audit must refuse MODULE and say REASON, so one
# rule can't pass for another.
refuse() {
	if printf '%s\n' "$1" | "$tmp/check.sh" 2>"$tmp/stderr"; then
		echo "audit unexpectedly accepted $1 ($2)" >&2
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
# grep words an invalid pattern differently on each system.
refuse "$allowed" ''
rm "$tmp/blocked.txt"
refuse "$allowed" "can't load policy entries from $tmp/blocked.txt"
cp "$dir/blocked.txt" "$tmp/"
rm "$tmp/approved.txt"
refuse "$allowed" "can't load policy entries from $tmp/approved.txt"
