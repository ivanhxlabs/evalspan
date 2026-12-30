#!/bin/sh
set -eu
script_dir=$(cd "$(dirname "$0")" && pwd -P)
repo_root=$(cd "$script_dir/../.." && pwd -P)
work_dir=$(pwd -P)
go_mod=$(sed -n 's/^go //p' go.mod)
go_mise=$(sed -n 's/^go = "\(.*\)"$/\1/p' mise.toml)
lint_mise=$(sed -n 's|^"go:github.com/golangci/golangci-lint/v2/cmd/golangci-lint" = "\(.*\)"$|\1|p' mise.toml)
lint_ci=$(sed -n 's/^ *version: v\([0-9.]*\)$/\1/p' .github/workflows/go.yml)
status=0
if [ -z "$go_mod" ] || [ "$go_mod" != "$go_mise" ]; then
	echo "mise.toml go ($go_mise) differs from go.mod ($go_mod)" >&2
	status=1
fi
if [ -z "$lint_ci" ] || [ "$lint_ci" != "$lint_mise" ]; then
	echo "mise.toml golangci-lint ($lint_mise) differs from .github/workflows/go.yml (v$lint_ci)" >&2
	status=1
fi
if ! (cd "$repo_root" && go run ./tools/ci/piversion \
	--env "$work_dir/tools/ci/harness-versions.env" \
	--manifest "$work_dir/tools/ci/pi/package.json" \
	--lockfile "$work_dir/tools/ci/pi/package-lock.json"); then
	status=1
fi
exit "$status"
