#!/bin/sh
set -eu

if [ "${1-}" = --all ]; then
	modules=$(go list -m -f '{{if not .Main}}{{.Path}}{{with .Replace}}{{printf "\n%s" .Path}}{{end}}{{end}}' all)
	printf '%s\n' "$modules" | "$0"
	exit 0
fi

dir=$(dirname "$0")
entries() {
	grep -Ev '^[[:space:]]*(#|$)' "$1" || {
		echo "can't load policy entries from $1" >&2
		exit 2
	}
}
approved=$(entries "$dir/approved.txt")
blocked=$(entries "$dir/blocked.txt")

matches() {
	if detail=$(printf '%s\n' "$1" | grep "$2" -- "$3" 2>&1 >/dev/null); then
		return 0
	elif [ "$?" -eq 1 ]; then
		return 1
	fi
	printf "can't match modules against the policy list %s: %s\n" "$4" "$detail" >&2
	exit 2
}

status=0
count=0
while IFS= read -r module; do
	[ -n "$module" ] || continue
	count=$((count + 1))
	if matches "$module" -Ei "$blocked" "$dir/blocked.txt"; then
		echo "blocked module: $module matches $dir/blocked.txt" >&2
		status=1
	fi
	if matches "$module" -Fx "$approved" "$dir/approved.txt"; then
		continue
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
