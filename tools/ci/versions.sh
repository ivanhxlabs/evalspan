#!/bin/sh
set -eu
script_dir=$(cd "$(dirname "$0")" && pwd -P)
repo_root=$(cd "$script_dir/../.." && pwd -P)
work_dir=$(pwd -P)

# shellcheck source=mise-lib.sh
. "$script_dir/mise-lib.sh"

read_ci_node_major() {
	awk '
	function close_step() {
		if (in_step && !step_has_version) {
			print ".github/workflows/go.yml setup-node step is missing node-version" > "/dev/stderr"
			err = 1
		}
		in_step = 0
		in_with = 0
		step_has_version = 0
	}
	function leading_spaces(s, t) {
		t = s
		sub(/[^ ].*$/, "", t)
		return length(t)
	}
	BEGIN { steps = 0; major = ""; err = 0; in_step = 0; in_with = 0; step_has_version = 0 }
	{
		if ($0 ~ /^[[:space:]]*$/ || $0 ~ /^[[:space:]]*#/) next
		indent = leading_spaces($0)
		if (in_step && indent <= step_item_indent) {
			close_step()
		}
		if ($0 ~ /^[[:space:]]*(-[[:space:]]+)?uses:[[:space:]]*["\047]?actions\/setup-node@/) {
			close_step()
			in_step = 1
			steps++
			step_key_indent = index($0, "uses:") - 1
			step_item_indent = step_key_indent == indent ? indent - 1 : indent
			next
		}
		if (!in_step) next
		if (in_with && indent <= with_indent) {
			in_with = 0
		}
		if (!in_with && indent == step_key_indent && $0 ~ /^[[:space:]]*with:[[:space:]]*$/) {
			in_with = 1
			with_indent = indent
			next
		}
		if (in_with && $0 ~ /^[[:space:]]*node-version:[[:space:]]*/) {
			val = $0
			sub(/^[[:space:]]*node-version:[[:space:]]*/, "", val)
			sub(/[[:space:]]+$/, "", val)
			if (val ~ /^("[^"]*"|\047[^\047]*\047)([[:space:]]+#.*)?$/) {
				split(val, parts, substr(val, 1, 1))
				val = parts[2]
			} else if (val ~ /^[0-9]+[[:space:]]+#/) {
				sub(/[[:space:]]+#.*$/, "", val)
			}
			if (step_has_version) {
				print ".github/workflows/go.yml setup-node step has duplicate node-version" > "/dev/stderr"
				err = 1
			} else if (val !~ /^[0-9]+$/) {
				print ".github/workflows/go.yml has non-major node-version: " val > "/dev/stderr"
				err = 1
			} else if (major == "") {
				major = val
			} else if (val != major) {
				print ".github/workflows/go.yml has mismatched node-version values: " major " and " val > "/dev/stderr"
				err = 1
			}
			step_has_version = 1
		}
	}
	END {
		close_step()
		if (err) exit 2
		if (steps == 0 || major == "") {
			print ".github/workflows/go.yml must define actions/setup-node with node-version" > "/dev/stderr"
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
if ! require_exact_semver 'node' "$node_mise"; then
	status=1
elif [ -n "$node_ci" ] && [ "${node_mise%%.*}" != "$node_ci" ]; then
	echo "mise.toml node ($node_mise) major differs from .github/workflows/go.yml ($node_ci)" >&2
	status=1
fi
if ! require_exact_semver 'shellcheck' "$shellcheck_mise"; then
	status=1
fi
if ! require_exact_semver 'npm:markdownlint-cli2' "$markdownlint_mise"; then
	status=1
fi
if ! (cd "$repo_root" && go run ./tools/ci/piversion \
	--env "$work_dir/tools/ci/harness-versions.env" \
	--manifest "$work_dir/tools/ci/pi/package.json" \
	--lockfile "$work_dir/tools/ci/pi/package-lock.json"); then
	status=1
fi
exit "$status"
