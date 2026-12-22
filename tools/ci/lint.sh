#!/bin/sh
set -eu

unformatted=$(gofmt -l .)
if [ -n "$unformatted" ]; then
	printf 'Run gofmt -w on:\n%s\n' "$unformatted" >&2
	exit 1
fi
go mod tidy -diff
tools/ci/versions.sh
go run ./tools/comments
go run ./tools/ci/invariants
go vet ./...
