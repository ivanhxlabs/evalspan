#!/usr/bin/env bash
# Run one script in the Linux container: no network, and Docker's own limits lifted so a harness sandbox can start. usage: linux.sh <script.py>
cd "$(dirname "$0")/.." && docker run --rm --network none --security-opt seccomp=unconfined --security-opt apparmor=unconfined --security-opt systempaths=unconfined -u trial \
  -v "$PWD:/lab:ro" -e PYTHONDONTWRITEBYTECODE=1 -e SHOW -e ONLY -w /lab/protected-files evalspan-sbx-full python3 "$@"
