# Built-in adapter subprocess interface (`adapter-exec`)

Built-in adapters (`claude-code`, `pi` and `codex-cli`) cross the same `describe`, `run` and `translate` subprocess interface as external adapters through the hidden `evalspan adapter-exec <name> describe|run|translate` plumbing command. Maintainers never see `adapter-exec` in `--help`; `adapter list`, `preview`, `run` and `adapter check` invoke it via `os.Executable()`, while keeping trial-home preflight (`setup error`), uniform saved `request.json`, `0600` Codex CLI telemetry copies and `EVALSPAN_HOME` isolation intact.

## Sub-features

- `adapter-exec-hidden-strict` omits `adapter-exec` from `--help` (plain and `--json 1`), supports `claude-code`, `pi` and `codex-cli` for `describe`, `run` and `translate`, and rejects unknown adapter names, unknown subcommands, `--json 1`, `--help`, extra flags, extra args and malformed stdin JSON (unknown fields, duplicate keys, disallowed nulls, invalid UTF-8, unpaired surrogates, unsupported contract version) with non-zero exit codes, empty stdout and diagnostics on stderr.
- `adapter-exec-describe` prints standard `adapter.Description` JSON on stdout when a built-in harness is installed, and preserves `harness_not_found`, `zsh_not_found` and `harness_unusable` across `adapter list`, `preview`, `run` and `adapter check` while displaying the resolved harness binary path in `program`.
- `adapter-exec-translate` runs offline with `PATH=""` (no harness binary or `zsh`), rebuilds the exact same JSONL events as `run` for `claude-code` (verbatim `deniedReads` without local machine temp paths, honoring `effort`), `pi` and `codex-cli` (reading `telemetry-*.json` paths from `extras` in sorted basename order), and rejects missing, unreadable or invalid inputs cleanly.
- `adapter-exec-direct-run` runs directly with a standard `run` JSON request and no `builtIn` object, writes raw harness output unchanged to `harnessOutput`, streams valid JSONL events on stdout, never receives `EVALSPAN_HOME`, ingests `codex-cli` telemetry in memory without stray files, falls back `claude-code` sandbox rules to `req.Home`, and stops its harness process group with no leftover helper processes on `SIGTERM`.
- `run-builtin-boundary` launches built-in trials in `evalspan run` through `evalspan adapter-exec <name> run`, keeping workspace snapshotting after sign-in and launch check, `setup error` for preflight failures vs. `adapter error` for subprocess/contract failures, uniform saved `attempts/<n>/request.json` without `builtIn`/`realHome`/`privateTemp`/`env`, and `0600` regular `telemetry-NNNN.json` files copied into `attempts/<n>/`.
- `check-builtin-subprocess` drives `evalspan adapter check <name>` for built-in adapters through `evalspan adapter-exec <name> describe|run|translate` on the shared subprocess path, including real subprocess `translate` in `translate-matches-run` and external process-group `SIGTERM` in `stop-with-helper`.

## How to get to it (user POV)

- `evalspan --help` / `evalspan --json 1 --help` (does not list `adapter-exec`)
- `evalspan adapter-exec <name> describe|run|translate` (hidden plumbing, raw wire stdout)
- `evalspan adapter list`, `evalspan preview PLAN`, `evalspan run PLAN`, `evalspan adapter check <name>`

## Driving it with verify.sh

Preconditions:

- Baseline run from `verify.sh launch`, with `verify.sh doctor "$RUN"` exiting 0.
- Fake built-in harness scripts can be placed in `$RUN/sandbox/work/fake-bin/` (`claude`, `pi`, `codex`) and invoked with `verify.sh exec` setting `PATH="$RUN/sandbox/work/fake-bin:/usr/bin:/bin"` so no live harness or real provider is ever contacted.

- **Hidden from help and strict argument rejection (`adapter-exec-hidden-strict`).**
  - Run `verify.sh run "$RUN" help-plain -- --help` and `verify.sh run "$RUN" help-json -- --json 1 --help`. Expect exit 0 and neither stdout containing `adapter-exec`.
  - Run invalid forms and expect non-zero exit, empty `stdout`, and non-empty `stderr`:
    - `verify.sh run "$RUN" exec-unknown-adapter -- adapter-exec unknown describe`
    - `verify.sh run "$RUN" exec-unknown-sub -- adapter-exec claude-code status`
    - `verify.sh run "$RUN" exec-json-before -- --json 1 adapter-exec claude-code describe`
    - `verify.sh run "$RUN" exec-json-after -- adapter-exec claude-code describe --json 1`
    - `verify.sh run "$RUN" exec-extra-flag -- adapter-exec claude-code describe --extra`
    - `verify.sh run "$RUN" exec-help-flag -- adapter-exec --help`
  - Pipe malformed stdin JSON (unknown field, duplicate key, `null` effort, invalid UTF-8, `"contract": 2`) to `adapter-exec claude-code translate` and `adapter-exec codex-cli run` via `verify.sh exec "$RUN" exec-bad-stdin -- /bin/sh -c '...'`. Expect non-zero exit, empty `stdout`, and diagnostic on `stderr`.
- **Built-in `describe` installed vs. unavailable (`adapter-exec-describe`).**
  - Stage fake `claude` (`2.1.352`), `pi` (`1.10.0`) and `codex` (`codex-cli 0.177.4`) scripts in `$RUN/sandbox/work/fake-bin/`.
  - With `PATH="$RUN/sandbox/work/fake-bin:/usr/bin:/bin"`, run `evalspan adapter-exec <name> describe` for all three via `verify.sh exec`. Expect exit 0, empty stderr, and valid `adapter.Description` JSON on stdout (`contractVersions: [1]`, `capabilities: ["answer","trace","requests","results","delegation"]` for `claude-code`, and `capabilities: ["answer","trace"]` for `pi` and `codex-cli`).
  - Run `evalspan --json 1 adapter list` and `evalspan --json 1 preview plan.json` (for a `codex-cli` plan with fake `$HOME/.codex/auth.json`) with the fake bin on `PATH`: expect `program` equals the exact resolved fake binary path.
  - Control (missing): run with `PATH=/usr/bin:/bin` (no `codex`). Expect `adapter-exec codex-cli describe` exits non-zero with `harness_not_found` on stderr, and `adapter list`, `preview`, `run` and `adapter check codex-cli` report `harness_not_found` (exit 2 for `preview`/`run`/`adapter check`).
  - Control (unusable): replace fake `codex` `--version` output with `not a version`. Expect `harness_unusable` across `adapter-exec codex-cli describe`, `adapter list`, `preview`, `run` and `adapter check codex-cli`.
- **Offline `translate` matching `run` (`adapter-exec-translate`).**
  - Using fake `claude`, `pi` and `codex` scripts that emit valid stream JSONL (and for `codex`, POST OTLP `codex.conversation_starts` telemetry to the loopback endpoint), run `evalspan adapter-exec <name> run` with a JSON request (passing `builtIn.extrasDir` for `codex-cli` to capture `telemetry-0001.json` and `telemetry-0002.json`).
  - Set `name` to the adapter name. Save the translation request in `$RUN/fixtures/translate-$name.json` with `contract: 1`, the same `harnessVersion` and the absolute `harnessOutput` path. For `codex-cli`, list `extras` in reverse order (`telemetry-0002.json`, `telemetry-0001.json`); for `claude-code`, match `effort` and `deniedReads`.
  - Run `verify.sh exec "$RUN" "translate-$name" -- /bin/sh -c 'PATH= exec "$1" adapter-exec "$2" translate < "$3"' sh "$RUN/bin/evalspan" "$name" "$RUN/fixtures/translate-$name.json"`. With no harness or `zsh` on `PATH`, expect exit 0 and JSONL identical to `run`.
  - For Claude process-exit parity, give each `run` a fresh private `builtIn.extrasDir` and pass its `claude-exit.json` as the sole `extras` path to `translate`. Raw JSONL alone contains no exit code. With the same `error_max_turns` result, exits 0 and 1 must yield `stopped`, exits 2 and 137 `failed`. A missing named extra or a null or duplicate `exitCode` must fail translation without events. A subsequent `success` result after a turn-limit stop must never restore `completed` or a final answer.
  - Verify `claude-code` `translate` with `"deniedReads": ["/custom/denied"]` (and with `deniedReads` omitted -> `[]`) never appends the local machine's `/tmp/claude-<uid>` path.
  - Controls: missing `harnessOutput`, directory `harnessOutput`, unreadable `harnessOutput`, missing `extras` path and non-`telemetry-*.json` `extras` basename for `codex-cli` all exit non-zero with empty stdout and stderr diagnostics.
- **Direct `adapter-exec <name> run` without `builtIn` and `SIGTERM` stop (`adapter-exec-direct-run`).**
  - Invoke `evalspan adapter-exec codex-cli run` directly with a standard `run` JSON request (11 required non-`builtIn` fields, plus optional `effort`/`env`/`denied`/`skills`, and no `builtIn` object) and a fake `codex` script that logs `env`, posts telemetry to the loopback endpoint, and prints a complete turn. Expect exit 0, valid JSONL on stdout with `model` and `effort` populated from in-memory telemetry, raw output saved unchanged at `harnessOutput` (mode `0600`), no `EVALSPAN_HOME` in the logged env, and no `telemetry-*.json` files created in `workspace` or `home`.
  - Use `"tools": []` for the built-in default tool set. Repeat with `"tools": ["Read"]` and expect exit 2 before even a version probe: nonempty selections are unsupported, not silently broadened.
  - Controls for `harnessOutput` safety (ADR 0001): passing a planted FIFO does not stall, and passing a symlink or hard-linked file (`Nlink > 1`) exits non-zero with empty stdout while leaving the target untouched.
  - Invoke `evalspan adapter-exec claude-code run` without `builtIn` (including with sibling `<parent>/home` and `<parent>/work` paths) and inspect `--settings` passed to fake `claude`: expect sandbox rules to fall back to `req.Home` and grant `Read` only to `workspace`, `home` and its private `/tmp/cc-*` temp dir (plus any staged skill dirs), never widening to `<parent>/**`.
  - Start `evalspan adapter-exec codex-cli run` with a fake `codex` that spawns a background helper writing to `helper.log` every 50ms, wait for `helper.log` to grow, send `SIGTERM` to `adapter-exec`, and verify it exits promptly, emits `end` with `status: "stopped"` and `captured: false`, leaves no process-group members alive, and `helper.log` stops growing.
- **Batch `evalspan run` subprocess boundary and saved evidence (`run-builtin-boundary`).**
  - Run `verify.sh answer "$RUN" run-codex $'y\n' -- --json 1 run plan.json` with a fake `codex` script that records `ps -o args= -p "$PPID"`, logs `env`, posts `codex.conversation_starts` telemetry, and completes a turn (with a case setting `"env": {"EVAL_REGION": "north"}`).
  - Verify `$PPID`'s command contains `adapter-exec codex-cli run`, `EVALSPAN_HOME` is absent while `EVAL_REGION=north` is present, saved `attempts/1/request.json` contains no `builtIn`, `realHome`, `privateTemp`, `extrasDir`, `env` or `denied` fields, and `attempts/1/telemetry-0001.json` is a regular `0600` file with exact received bytes.
  - Controls: sign-in change after confirmation -> `setup error` (exit 3); conflicting model attributes in telemetry -> `adapter error` (exit 3); file created during sign-in vs. during prompt launch -> only post-snapshot file counts as created.
- **Unified built-in `adapter check` (`check-builtin-subprocess`).**
  - Run `evalspan --json 1 adapter check codex-cli` against a fake `codex` script handling `Say Port Amsel.` (calling fake model + posting OTLP telemetry) and `helper that keeps writing` (spawning a helper writing `helper.log` and `helper.live` and trapping `TERM`). Expect `translate-matches-run` and `stop-with-helper` both `status: "passed"`.
  - Opposite-outcome control: make the fake `codex` helper detach into its own session (`setsid`) so it keeps writing after `SIGTERM`; re-run `adapter check codex-cli` and expect `stop-with-helper` `status: "failed"` while `translate-matches-run` still passes.

## Gotchas

- `adapter-exec` writes raw adapter wire JSON/JSONL to stdout and NEVER wraps output in `--json 1`. Always assert stdout is empty on invalid `adapter-exec` calls.
- Tests that exercise `codex-cli` telemetry or `adapter check` bind loopback `127.0.0.1` ports; environments that block loopback sockets cannot drive those steps.
- Clean up every verification run with `verify.sh cleanup "$RUN"` after collecting evidence.
