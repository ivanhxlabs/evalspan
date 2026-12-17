#!/usr/bin/env bash
# Run every test on macOS and in Linux containers. usage: CLAUDE_BIN=<claude 2.1.348> CODEX_BIN=<codex 0.177.4> PI_CLI=<pi 1.10.0 cli.js> ./all.sh
cd "$(dirname "$0")" || exit 1; export PYTHONDONTWRITEBYTECODE=1
python3 resume.py > observed/resume-macos.txt 2>&1
./linux.sh > observed/resume-linux.txt 2>&1
