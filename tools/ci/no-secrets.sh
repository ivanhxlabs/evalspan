#!/bin/sh
set -eu
if grep -nE '(^|[^-[:alnum:]_])secrets\.' .github/workflows/*.yml | grep -v 'secrets\.GITHUB_TOKEN'; then
	echo "CI runs no live trial or judge, so workflows read no secrets." >&2
	exit 1
fi
