#!/usr/bin/env bash
# Run every offline test here and on Linux. usage: CLAUDE_BIN=<claude 2.1.348> PI_CLI=<pi 1.10.0 cli.js> ./all.sh
# First: docker build -t evalspan-signin .   The container has no network. real-status.sh is separate and needs the owner's approval.
set -u; cd "$(dirname "$0")"; export PYTHONDONTWRITEBYTECODE=1
for t in signin race leaks longlived status; do
  python3 $t.py > observed/$t-macos.txt 2>&1
  docker run --rm --network none -u trial -v "$PWD:/lab:ro" -e PYTHONDONTWRITEBYTECODE=1 -w /lab evalspan-signin python3 $t.py > observed/$t-linux.txt 2>&1
done
