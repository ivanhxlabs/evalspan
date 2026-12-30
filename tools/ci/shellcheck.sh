#!/bin/bash
set -euo pipefail

sc_bin=$(command -v shellcheck 2>/dev/null || true)
if [ -z "$sc_bin" ] || [ ! -f "$sc_bin" ] || [ ! -x "$sc_bin" ]; then
	echo "missing required tool: shellcheck (run 'mise install' while online)" >&2
	exit 1
fi

scripts=()
while IFS= read -r -d '' f; do
	if [ ! -f "$f" ] || [ -L "$f" ]; then continue; fi
	case "$f" in
	*.sh)
		scripts+=("$f")
		continue
		;;
	esac
	IFS= read -r first_line <"$f" || true
	if [[ "$first_line" =~ ^#![[:space:]]*/.*(/|[[:space:]])(sh|bash|dash|ksh|ash)([[:space:]]|$) ]]; then
		scripts+=("$f")
	fi
done < <(git ls-files -z -- tools .githooks .agents/skills)

if [ "${#scripts[@]}" -eq 0 ]; then
	echo "no tracked shell scripts found under tools, .githooks or .agents/skills" >&2
	exit 1
fi

shellcheck -x -P SCRIPTDIR -- "${scripts[@]}"
