#!/usr/bin/env bash
# Run every test here and on Linux. usage: CLAUDE_BIN=<claude 2.1.348> CODEX_BIN=<codex 0.177.4> all.sh <output folder>
# Images: for t in bare nosocat full; do docker build --target $t -t evalspan-sbx-$t .; done. No container has a network.
set -u; here=$(cd "$(dirname "$0")/.." && pwd); out=$1; export PYTHONDONTWRITEBYTECODE=1
OPEN="--security-opt seccomp=unconfined --security-opt apparmor=unconfined --security-opt systempaths=unconfined"
linux() { image=$1; opts=$2; shift 2; docker run --rm --network none $opts -u trial -v "$here:/lab:ro" -e PYTHONDONTWRITEBYTECODE=1 -w /lab/shell-sandboxes evalspan-sbx-$image python3 "$@"; }
cd "$here/shell-sandboxes"
for t in network escape fakes gitserver check home; do
  python3 $t.py > "$out/$t-macos.txt" 2>&1
  linux full "$OPEN" $t.py > "$out/$t-linux.txt" 2>&1
done
python3 unavailable.py > "$out/unavailable-macos.txt" 2>&1
{ linux bare "$OPEN" unavailable.py 'no bubblewrap, no socat'
  linux nosocat "$OPEN" unavailable.py 'bubblewrap, no socat'
  linux full "" unavailable.py 'both installed, user namespaces blocked'
  linux full "$OPEN" unavailable.py 'both installed and allowed (control)'; } > "$out/unavailable-linux.txt" 2>&1
