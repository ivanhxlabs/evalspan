#!/usr/bin/env bash
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd -P)
kit=$(find "${TMPDIR:-/tmp}" -maxdepth 1 -type d -name 'evalspan-go-sqlite.*' -print)
cd "$here"
mkdir -p build-cache scratch fake-home
real_home=$HOME
export GOCACHE="$here/build-cache" GOMODCACHE="$kit/modcache" GOENV=off GOWORK=off GOPROXY=off GOTOOLCHAIN=local CGO_ENABLED=0 GOARCH=arm64 HOME="$here/fake-home" TMPDIR="$here/scratch"
"$kit/go/bin/gofmt" -w main.go
for os in darwin linux; do
  GOOS=$os sandbox-exec -p '(version 1)(allow default)(deny network*)' "$kit/go/bin/go" build -mod=readonly -buildvcs=false -trimpath -o "access-$os" .
done
sw_vers -productVersion
uname -smr
sandbox-exec -p '(version 1)(allow default)(deny network-outbound)(allow network-outbound (remote ip "localhost:*") (remote unix-socket (subpath "/private/tmp")) (remote unix-socket (subpath "/tmp")))' ./access-darwin exercise
# Docker copies only the synthetic binary into temporary storage; no bind-mount of the source tree or HOME.
for subtest in exercise other-uid; do
  user=65534:65534; [[ $subtest != other-uid ]] || user=0:0
  HOME="$real_home" docker run --rm -i --pull=never --network none --read-only --user "$user" --tmpfs /tmp:rw,exec,nosuid,mode=1777 \
    sha256:d66b366dac61b575bee2aef07e9c26e8070096fbe84a3d4d3eb0da069b5d76db \
    sh -ec 'uname -smr; grep PRETTY_NAME /etc/os-release; p=$(mktemp /tmp/fx-XXXXX); dd status=none of="$p"; chmod 755 "$p"; "$p" "$1"' sh "$subtest" < access-linux
 done
