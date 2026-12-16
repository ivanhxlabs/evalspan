#!/usr/bin/env bash
# Run every test here and in a Linux container. usage: CLAUDE_BIN=<claude 2.1.348> CODEX_BIN=<codex 0.177.4> ./all.sh
# First build the image: docker build --target full -t evalspan-sbx-full ../shell-sandboxes
cd "$(dirname "$0")" || exit 1; export PYTHONDONTWRITEBYTECODE=1
for t in claude_reads codex_reads codex_home names check evidence; do
  python3 $t.py > "observed/${t//_/-}-macos.txt" 2>&1
  ./linux.sh $t.py > "observed/${t//_/-}-linux.txt" 2>&1
done
