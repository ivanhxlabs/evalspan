#!/bin/bash
set -euo pipefail
export LC_ALL=C

pattern='(^|:\\*/\\*/|file:\\*/\\*/localhost|\\[nrt]|\\u[0-9A-Fa-f]{4}|[^A-Za-z0-9_/\\])\\*/(Users|home)\\*/[A-Za-z0-9_][A-Za-z0-9._-]*|(^|\\[nrt]|\\u[0-9A-Fa-f]{4}|[^A-Za-z0-9_])[A-Za-z]:(\\|/)+Users(\\|/)+[A-Za-z0-9_][A-Za-z0-9._-]*'

found=0
scan() {
	local rc=0
	grep -HnaE "$@" || rc=$?
	case "$rc" in
	0) found=1 ;;
	1) ;;
	*) exit "$rc" ;;
	esac
}

files=()
links=0
while IFS= read -r -d '' f; do
	if [ -L "$f" ]; then
		target=$(readlink -- "$f")
		scan --label="$f" -e "$pattern" <<<"$target"
		links=$((links + 1))
	elif [ -f "$f" ]; then
		files+=("$f")
	fi
done < <(git ls-files -z)

if [ "$((${#files[@]} + links))" -eq 0 ]; then
	echo "no tracked files found to scan for private paths" >&2
	exit 1
fi

i=0
chunk=200
while [ "$i" -lt "${#files[@]}" ]; do
	scan -e "$pattern" -- "${files[@]:i:chunk}"
	i=$((i + chunk))
done

if [ "$found" -ne 0 ]; then
	echo "Private filesystem paths found; replace with explicit placeholders such as /Users/<name>/ or /home/<name>/." >&2
	exit 1
fi
