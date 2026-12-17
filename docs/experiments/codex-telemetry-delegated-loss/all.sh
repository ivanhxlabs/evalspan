#!/usr/bin/env bash
# Run every test here and on Linux. usage: CODEX_BIN=<codex 0.177.4> all.sh <output folder>
# The Linux image is built from ../codex-exec-visibility/Dockerfile. The container has no network.
set -u; here=$(cd "$(dirname "$0")/.." && pwd); out=$1
export PYTHONDONTWRITEBYTECODE=1; cd "$here/codex-telemetry-delegated-loss"
python3 loss.py > "$out/loss-macos.txt" 2>&1 &
docker run --rm --network none --security-opt seccomp=unconfined --security-opt apparmor=unconfined --security-opt systempaths=unconfined -u trial -v "$here:/lab:ro" -e PYTHONDONTWRITEBYTECODE=1 -w /lab/codex-telemetry-delegated-loss evalspan-codex-0.177.4 python3 loss.py > "$out/loss-linux.txt" 2>&1
wait
