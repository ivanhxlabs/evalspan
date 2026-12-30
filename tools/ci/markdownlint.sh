#!/bin/bash
set -euo pipefail

md_bin=$(command -v markdownlint-cli2 2>/dev/null || true)
if [ -z "$md_bin" ] || [ ! -f "$md_bin" ] || [ ! -x "$md_bin" ]; then
	echo "missing required tool: markdownlint-cli2 (run 'mise install' while online)" >&2
	exit 1
fi

if [ ! -f .markdownlint.yaml ] || [ ! -r .markdownlint.yaml ]; then
	echo "missing Markdown lint config: .markdownlint.yaml" >&2
	exit 1
fi

files=()
while IFS= read -r -d '' f; do
	if [ ! -f "$f" ] || [ -L "$f" ]; then continue; fi
	case "$f" in
	*.md) files+=("$f") ;;
	esac
done < <(git ls-files -z)

if [ "${#files[@]}" -eq 0 ]; then
	echo "no tracked Markdown files found to lint" >&2
	exit 1
fi

i=0
chunk=200
failed=0
while [ "$i" -lt "${#files[@]}" ]; do
	if ! markdownlint-cli2 --config .markdownlint.yaml -- "${files[@]:i:chunk}"; then
		failed=1
	fi
	i=$((i + chunk))
done

exit "$failed"
