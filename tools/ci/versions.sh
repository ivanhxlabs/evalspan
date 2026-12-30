#!/bin/sh
set -eu
script_dir=$(cd "$(dirname "$0")" && pwd -P)
repo_root=$(cd "$script_dir/../.." && pwd -P)
work_dir=$(pwd -P)

read_mise_tool() {
	awk -v want="$1" '
	BEGIN { in_tools = 0; saw_tools = 0; count = 0; err = 0 }
	{
		line = $0
		sub(/^[[:space:]]+/, "", line)
		sub(/[[:space:]]+$/, "", line)
		if (line == "") next
		if (line ~ /^\[.*\]$/) {
			if (line == "[tools]") {
				saw_tools++
				if (saw_tools > 1) {
					print "duplicate [tools] section in mise.toml" > "/dev/stderr"
					err = 1
				}
				in_tools = 1
			} else {
				in_tools = 0
			}
			next
		}
		if (!in_tools) next
		eq = index(line, "=")
		if (eq == 0) next
		key = substr(line, 1, eq - 1)
		sub(/[[:space:]]+$/, "", key)
		val = substr(line, eq + 1)
		sub(/^[[:space:]]+/, "", val)
		if (key == want) {
			count++
			if (count > 1) {
				print "duplicate mise.toml [tools] entry for " want > "/dev/stderr"
				err = 1
			}
			if (val ~ /^"[^"]*"$/) {
				found = substr(val, 2, length(val) - 2)
			} else {
				print "invalid mise.toml [tools] value for " want ": " val > "/dev/stderr"
				err = 1
			}
		}
	}
	END {
		if (err) exit 2
		if (count == 1) print found
	}
	' mise.toml
}

is_exact_semver() {
	printf '%s\n' "$1" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+$'
}

read_ci_node_major() {
	awk '
	BEGIN { steps = 0; count = 0; major = ""; err = 0 }
	/^[[:space:]]*-[[:space:]]*uses:[[:space:]]*actions\/setup-node@/ { steps++ }
	/^[[:space:]]*node-version:[[:space:]]*/ {
		val = $0
		sub(/^[[:space:]]*node-version:[[:space:]]*/, "", val)
		sub(/[[:space:]]+$/, "", val)
		if (val ~ /^"[^"]*"$/ || val ~ /^'\''[^'\'']*'\''$/) {
			val = substr(val, 2, length(val) - 2)
		}
		if (val !~ /^[0-9]+$/) {
			print ".github/workflows/go.yml has non-major node-version: " val > "/dev/stderr"
			err = 1
		} else if (major == "") {
			major = val
		} else if (val != major) {
			print ".github/workflows/go.yml has mismatched node-version values: " major " and " val > "/dev/stderr"
			err = 1
		}
		count++
	}
	END {
		if (err) exit 2
		if (steps == 0 || count == 0 || count != steps) {
			print ".github/workflows/go.yml must set node-version on every setup-node step (found " count " for " steps " steps)" > "/dev/stderr"
			exit 2
		}
		print major
	}
	' .github/workflows/go.yml
}

status=0
go_mod=$(sed -n 's/^go //p' go.mod)
go_mise=$(read_mise_tool 'go') || status=1
lint_mise=$(read_mise_tool '"go:github.com/golangci/golangci-lint/v2/cmd/golangci-lint"') || status=1
node_mise=$(read_mise_tool 'node') || status=1
shellcheck_mise=$(read_mise_tool 'shellcheck') || status=1
markdownlint_mise=$(read_mise_tool '"npm:markdownlint-cli2"') || status=1
lint_ci=$(sed -n 's/^ *version: v\([0-9.]*\)$/\1/p' .github/workflows/go.yml)
node_ci=$(read_ci_node_major) || status=1

if [ -z "$go_mod" ] || [ "$go_mod" != "$go_mise" ]; then
	echo "mise.toml go ($go_mise) differs from go.mod ($go_mod)" >&2
	status=1
fi
if [ -z "$lint_ci" ] || [ "$lint_ci" != "$lint_mise" ]; then
	echo "mise.toml golangci-lint ($lint_mise) differs from .github/workflows/go.yml (v$lint_ci)" >&2
	status=1
fi
if [ -z "$node_mise" ] || ! is_exact_semver "$node_mise"; then
	echo "mise.toml node ($node_mise) must be an exact x.y.z version pin" >&2
	status=1
elif [ -n "$node_ci" ] && [ "${node_mise%%.*}" != "$node_ci" ]; then
	echo "mise.toml node ($node_mise) major differs from .github/workflows/go.yml ($node_ci)" >&2
	status=1
fi
if [ -z "$shellcheck_mise" ] || ! is_exact_semver "$shellcheck_mise"; then
	echo "mise.toml shellcheck ($shellcheck_mise) must be an exact x.y.z version pin" >&2
	status=1
fi
if [ -z "$markdownlint_mise" ] || ! is_exact_semver "$markdownlint_mise"; then
	echo "mise.toml npm:markdownlint-cli2 ($markdownlint_mise) must be an exact x.y.z version pin" >&2
	status=1
fi
if ! (cd "$repo_root" && go run ./tools/ci/piversion \
	--env "$work_dir/tools/ci/harness-versions.env" \
	--manifest "$work_dir/tools/ci/pi/package.json" \
	--lockfile "$work_dir/tools/ci/pi/package-lock.json"); then
	status=1
fi
exit "$status"
