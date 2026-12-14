#!/bin/sh
set -eu
D=$(CDPATH= cd -- "$(dirname "$0")" && pwd)
c=$(docker run -d --pull=never --network none --read-only --tmpfs /tmp:rw,noexec,nosuid,size=32m -v "$D:/fixture:ro" -e DB=/tmp/linux.db -e ADDR=127.0.0.1:18765 -e RECEIPTDIR=/tmp ubuntu:26.04 /fixture/app-linux)
trap 'docker rm -f "$c" >/dev/null' EXIT
echo "container $c $(docker exec "$c" uname -m)"
docker exec "$c" /fixture/guest-driver
sleep 6
echo 'independent fake operation receipt:'; docker exec "$c" cat /tmp/terminal-job.receipt
for i in 1 2; do docker exec "$c" /fixture/app-linux client GET 'http://127.0.0.1:18765/status?id=terminal-job'; done
docker logs "$c"
echo 'cleanup: container removed on exit'
