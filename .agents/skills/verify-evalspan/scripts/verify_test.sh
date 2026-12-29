#!/usr/bin/env bash
set -euo pipefail

verify=$(dirname "$0")/verify.sh
launch=$("$verify" launch)
run=${launch#RUN=}
trap '"$verify" cleanup "$run"' EXIT
"$verify" doctor "$run"
export CLAUDE_BIN=/usr/bin/touch
if "$verify" claude "$run" --invalid-flag; then exit 1; fi
test ! -e "$run/fake-model/pid"
test ! -e "$run/claude.env"
"$verify" claude "$run"
marker=$run/sandbox/work/launched
step=0
for name in NO_PROXY no_proxy HTTPS_PROXY https_proxy HTTP_PROXY http_proxy ALL_PROXY all_proxy; do
  "$verify" exec "$run" "$name" -- /usr/bin/env "$name=api.anthropic.com" claude "$marker"
  step=$((step + 1))
  test "$(<"$run/evidence/0$step-$name/exit")" = 1
  test ! -e "$marker"
done
"$verify" exec "$run" control -- claude "$marker"
test -f "$marker"
if "$verify" claude "$run" --invalid-flag; then exit 1; fi
test ! -e "$run/fake-model/pid"
"$verify" claude "$run"
pid=$(<"$run/fake-model/pid")
kill "$pid"
while kill -0 "$pid" 2>/dev/null; do sleep 0.1; done
"$verify" cleanup "$run"
test ! -e "$run/sandbox"
test ! -e "$run/fake-model/pid"
test ! -e "$run/fake-model/tmpdir"
