#!/usr/bin/env bash
# Run resume.py on Linux, with no network: Claude Code and Codex CLI in the shell-sandboxes image, Pi in the trial-home-signin image.
# usage: ./linux.sh   First build: docker build --target full -t evalspan-sbx-full ../shell-sandboxes && docker build -t evalspan-signin ../trial-home-signin
cd "$(dirname "$0")/.." || exit 1
run() {   # run <image> <harness>...
  local image=$1; shift
  docker run --rm --network none --security-opt seccomp=unconfined --security-opt apparmor=unconfined --security-opt systempaths=unconfined -u trial \
    -v "$PWD:/lab:ro" -e PYTHONDONTWRITEBYTECODE=1 -e CODEX_BIN="$(test "$image" = evalspan-signin && echo /bin/false)" \
    -e PI_CLI=/usr/local/lib/node_modules/@earendil-works/pi-coding-agent/dist/bundle/cli.js -w /lab/session-resume "$image" python3 resume.py "$@"
}
run evalspan-sbx-full claude codex
run evalspan-signin pi
