#!/bin/sh
# Compares module paths, one per line on stdin, with the approved list and
# the blocklist beside this script. Exits 1 and names each module that is
# blocked or not approved.
#
# With --all, audit the current Go module instead of reading stdin.
set -eu

if [ "${1-}" = --all ]; then
	# Check both names. A replacement must not inherit the original's
	# approval. Finish go list successfully before checking its output.
	modules=$(go list -m -f '{{if not .Main}}{{.Path}}{{with .Replace}}{{printf "\n%s" .Path}}{{end}}{{end}}' all)
	printf '%s\n' "$modules" | "$0"
	exit 0
fi

dir=$(dirname "$0")
# Read each list once. An empty or unreadable policy can't authorize a build.
entries() {
	grep -Ev '^[[:space:]]*(#|$)' "$1" || {
		echo "can't load policy entries from $1" >&2
		exit 2
	}
}
approved=$(entries "$dir/approved.txt")
blocked=$(entries "$dir/blocked.txt")

status=0
count=0
while IFS= read -r module; do
	[ -n "$module" ] || continue
	count=$((count + 1))
	# grep takes newline-separated patterns. Only exit 1 means no match.
	if printf '%s\n' "$module" | grep -Ei -- "$blocked" >/dev/null; then
		echo "blocked module: $module matches $dir/blocked.txt" >&2
		status=1
	elif [ "$?" -ne 1 ]; then
		exit 2
	fi
	if printf '%s\n' "$module" | grep -Fx -- "$approved" >/dev/null; then
		continue
	elif [ "$?" -ne 1 ]; then
		exit 2
	fi
	echo "module not approved: $module. Review it, then add it to $dir/approved.txt" >&2
	status=1
done

if [ "$count" -eq 0 ]; then
	echo "no modules were read from stdin" >&2
	exit 1
fi
if [ "$status" -eq 0 ]; then
	echo "$count modules checked: all approved, none blocked"
fi
exit "$status"
