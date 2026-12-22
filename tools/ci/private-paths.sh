#!/bin/bash
set -euo pipefail

files=()
while IFS= read -r -d '' f; do
	if [ ! -f "$f" ] || [ -L "$f" ]; then continue; fi
	files+=("$f")
done < <(git ls-files -z)

if [ "${#files[@]}" -eq 0 ]; then
	echo "no tracked files found to scan for private paths" >&2
	exit 1
fi

pattern='(^|://|file://localhost|[^A-Za-z0-9_/])/(Users|home)/[A-Za-z0-9_][A-Za-z0-9._-]*|(^|[^A-Za-z0-9_])[A-Za-z]:(\\|/)+Users(\\|/)+[A-Za-z0-9_][A-Za-z0-9._-]*'

found=0
i=0
chunk=200
while [ "$i" -lt "${#files[@]}" ]; do
	batch=("${files[@]:i:chunk}")
	set +e
	grep -HnEI -- "$pattern" "${batch[@]}"
	rc=$?
	set -e
	case "$rc" in
	0) found=1 ;;
	1) ;;
	*) exit "$rc" ;;
	esac
	i=$((i + chunk))
done

if [ "$found" -ne 0 ]; then
	echo "Private filesystem paths found; replace with explicit placeholders such as /Users/<name>/ or /home/<name>/." >&2
	exit 1
fi
