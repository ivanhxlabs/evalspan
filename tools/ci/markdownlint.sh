#!/bin/bash
set -euo pipefail

if ! md_bin=$(command -v markdownlint-cli2) || [ ! -f "$md_bin" ] || [ ! -x "$md_bin" ]; then
	echo "missing required tool: markdownlint-cli2 (run 'mise install' while online)" >&2
	exit 1
fi

if [ ! -f .markdownlint.yaml ] || [ ! -r .markdownlint.yaml ]; then
	echo "missing Markdown lint config: .markdownlint.yaml" >&2
	exit 1
fi

listing=$(mktemp)
trap 'rm -f -- "$listing"' EXIT
git ls-files -z >"$listing"
files=()
while IFS= read -r -d '' f; do
	if [[ "$f" == *.md && -f "$f" && ! -L "$f" ]]; then
		files+=(":$f")
	fi
done <"$listing"

if [ "${#files[@]}" -eq 0 ]; then
	echo "no tracked Markdown files found to lint" >&2
	exit 1
fi

i=0
chunk=200
while [ "$i" -lt "${#files[@]}" ]; do
	"$md_bin" --config .markdownlint.yaml -- "${files[@]:i:chunk}"
	i=$((i + chunk))
done
