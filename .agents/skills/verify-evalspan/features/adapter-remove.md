# Remove an adapter

A maintainer removes a registered adapter by name. EvalSpan deletes the registration without running the adapter and prints what was removed.

## Sub-features

- `remove-ok` removes a registration (and any saved entry for it in `adapter-checks.json`) and echoes it.
- `remove-unknown` refuses a name that isn't registered (exit 2), including when EvalSpan's folder doesn't exist yet, without creating it.
- `remove-built-in` refuses `claude-code`, `codex-cli` and `pi` (exit 2).

## How to get to it (user POV)

- `evalspan adapter remove NAME`
- `evalspan --json 1 adapter remove NAME`

## Driving it with verify.sh

Preconditions:

- Baseline run, `doctor` passes.

- **Unknown on an empty run.** `verify.sh run "$RUN" remove-missing -- --json 1 adapter remove replay`. Exit 2, `adapter_not_registered`, `nextAction` suggests `evalspan adapter list`. `adapters.json.after` is `(no adapters.json)` and `$RUN/sandbox/evalspan-home` still doesn't exist (`verify.sh exec "$RUN" home-absent -- /bin/ls -d "$RUN/sandbox/evalspan-home"` exits 1).
- **Register then remove.** Register `replay` with `--log "$L"`, then `verify.sh run "$RUN" remove -- --json 1 adapter remove replay`. Exit 0, `"action":"adapter.remove"`, data holds `name`, `program`, `args` and `"builtIn":false`. `adapters.json.after` has `"adapters": []`. `$L` has exactly one line (from register): remove never launches the adapter.
- **Second view.** `verify.sh run "$RUN" list-after -- --json 1 adapter list` lists only the built-in `claude-code`, `pi` and `codex-cli` entries.
- **Plain text.** Register again and `verify.sh run "$RUN" remove-text -- adapter remove replay`: stdout `Removed adapter replay.`.
- **Built-in.** `verify.sh run "$RUN" remove-pi -- --json 1 adapter remove pi`. Exit 2, `adapter_name_reserved`.

## Gotchas

- Removing twice gives `adapter_not_registered` the second time; that is the expected result, not a flake.
- `list` launches adapters, so read the launch log before the second-view `list` when proving remove didn't run the adapter.
