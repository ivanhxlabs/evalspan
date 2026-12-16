#!/usr/bin/env bash
# Run every test here and on Linux. usage: all.sh <output folder>
set -u; here=$(cd "$(dirname "$0")" && pwd); out=$1
linux() { docker run --rm --network none --security-opt seccomp=unconfined --security-opt apparmor=unconfined --security-opt systempaths=unconfined -u trial -v "$here:/lab:ro" -e PYTHONDONTWRITEBYTECODE=1 -w /lab evalspan-codex-0.177.4 python3 "$@"; }
export PYTHONDONTWRITEBYTECODE=1; cd "$here"
for t in probes order denied hook toggles extra; do
  python3 $t.py > "$out/$t-macos.txt" 2>&1 &
  linux $t.py > "$out/$t-linux.txt" 2>&1 &
  wait
done
