#!/bin/sh
# Compares module paths, one per line on stdin, with the approved list and
# the blocklist beside this script. Exits 1 and names each module that is
# blocked or not approved.
#
#   go list -m -f '{{if not .Main}}{{.Path}}{{end}}' all | tools/modules/check.sh
set -eu

dir=$(dirname "$0")
approved="$dir/approved.txt"
blocked="$dir/blocked.txt"

entries() {
	grep -v '^[[:space:]]*#' "$1" | grep -v '^[[:space:]]*$' || true
}

status=0
count=0
while IFS= read -r module; do
	[ -n "$module" ] || continue
	count=$((count + 1))
	for pattern in $(entries "$blocked"); do
		if printf '%s\n' "$module" | grep -Eiq -- "$pattern"; then
			echo "blocked module: $module matches '$pattern' in $blocked" >&2
			status=1
		fi
	done
	if ! entries "$approved" | grep -Fxq -- "$module"; then
		echo "module not approved: $module. Review it, then add it to $approved" >&2
		status=1
	fi
done

if [ "$count" -eq 0 ]; then
	echo "no modules were read from stdin" >&2
	exit 1
fi
if [ "$status" -eq 0 ]; then
	echo "$count modules checked: all approved, none blocked"
fi
exit "$status"
