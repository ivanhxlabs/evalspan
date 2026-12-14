#!/bin/sh
set -eu
umask 077
D=$(CDPATH= cd -- "$(dirname "$0")" && pwd -P)
K=$(ls -d "${TMPDIR%/}"/evalspan-go-sqlite.* | head -1)
R=$(mktemp -d "$D/run.XXXXXXXX")
mkdir -p "$R/cache" "$R/tmp" "$R/home" "$R/mac-data" "$R/linux-data"
cd "$D"
export HOME="$R/home" TMPDIR="$R/tmp" GOCACHE="$R/cache" GOMODCACHE="$K/modcache" GOPATH="$R/home/go" GOENV=off GOWORK=off GOTOOLCHAIN=local GOTELEMETRY=off CGO_ENABLED=0 GOPROXY=off GOSUMDB=off GOVCS='*:off' GOARCH=arm64
sandbox-exec -p '(version 1) (allow default) (deny network*)' "$K/go/bin/go" build -mod=readonly -o "$D/probe-mac" .
sandbox-exec -p '(version 1) (allow default) (deny network*)' env PROBE_DIR="$R/mac-data" "$D/probe-mac"
GOOS=linux sandbox-exec -p '(version 1) (allow default) (deny network*)' "$K/go/bin/go" build -mod=readonly -o "$D/probe-linux" .
docker run --rm --pull=never --network none --read-only --tmpfs /tmp:rw,noexec,nosuid,size=32m -v "$D/probe-linux:/probe:ro" -v "$R/linux-data:/work:rw" -e PROBE_DIR=/work ubuntu:26.04 /probe
