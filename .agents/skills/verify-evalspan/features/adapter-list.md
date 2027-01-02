# List adapters

A maintainer lists the built-in `claude-code`, `pi` and `codex-cli` adapters first, then the registered adapters. For each registered one, EvalSpan runs `describe` again and shows the adapter, harness, contract versions, capabilities, settings and short model names, or says that describe failed, without failing the whole list.

## Sub-features

- `list-builtin` always lists `claude-code` first, marked `"builtIn": true` (plain: `claude-code (built-in)`). With Claude Code on PATH it shows its `describe` (adapter `claude-code`, harness `Claude Code` and its version, setting `effort`, short model names such as `opus`) and the harness program; without it, an `error` with code `harness_not_found`. Listing sends nothing to a model.
- `list-empty` with no registrations, lists only `claude-code`, `pi` and `codex-cli` and says `No adapters are registered.`
- `list-described` shows each adapter's fresh description, sorted by name.
- `list-describe-fails` keeps listing when one adapter's describe now fails, marking that entry with an error.
- `list-removed` skips an adapter removed before its turn, without launching it.
- `list-registry-corrupt` refuses the whole list when the saved registrations can't be read (exit 6).

## How to get to it (user POV)

- `evalspan adapter list`
- `evalspan --json 1 adapter list`

## Driving it with verify.sh

Preconditions:

- Baseline run, `doctor` passes.

- **Empty.** `verify.sh run "$RUN" list-empty -- adapter list` (plain text) and `verify.sh run "$RUN" list-empty-json -- --json 1 adapter list`. Both exit 0; plain stdout lists `claude-code (built-in)`, `pi (built-in)` and `codex-cli (built-in)` and ends `No adapters are registered.`. In JSON, all three entries have `"builtIn":true` and an `error` with code `harness_not_found` on the empty sandbox PATH. For Pi installed on its own see [Pi](pi.md).
- **Built-in with Claude Code.** After `verify.sh claude "$RUN" --reply x` (see claude-code.md), `verify.sh run "$RUN" list-builtin -- --json 1 adapter list`: the `claude-code` entry has `describe.harness.name` `Claude Code`, its version, `describe.settings[0].name` `effort` and `opus` among `describe.shortModelNames`; `fake-model.log` gains no `model` line.
- **Two adapters.** Copy the fixture to `$RUN/fixtures/broken.json` (`verify.sh exec "$RUN" copy -- /bin/cp "$F" "$RUN/fixtures/broken.json"`), register `working` with `$F` and `broken` with `broken.json`.
- **Described.** `verify.sh run "$RUN" list -- --json 1 adapter list`. After the three built-ins, both registered entries have `describe` and no `error`, `broken` before `working`.
- **Describe now fails.** Overwrite `broken.json` with `{"describe": "not a description"}` (`verify.sh exec "$RUN" break -- /bin/sh -c 'echo "{\"describe\": \"not a description\"}" > "$0"' "$RUN/fixtures/broken.json"`). Then `verify.sh run "$RUN" list-broken -- --json 1 adapter list`: exit 0, `ok:true`, `broken` has `error.code` `adapter_describe_invalid` and no `describe`, `working` still has its `describe`. The plain list shows `describe failed:` under `broken`.
- **Removed during listing.** In a fresh sandbox register `first` as a shell wrapper that forwards its arguments to `scripted-adapter --fixture "$F"`, then `second` as a scripted adapter with its own `--log`. Expand `$RUN` and `$F` to absolute sandbox paths when writing the wrapper. Run `--json 1 adapter list`: both appear and the second log gains one `describe`. Adapters do not inherit `EVALSPAN_HOME`, so have the wrapper run `EVALSPAN_HOME="$RUN/sandbox/evalspan-home" "$RUN/bin/evalspan" adapter remove second >/dev/null` before forwarding, again substituting the absolute paths. Repeat the list: exit 0, `first` still described, `second` absent from both stdout and `adapters.json.after`, and no new line in the second log.
- **Corrupt registry.** `verify.sh exec "$RUN" corrupt -- /bin/sh -c 'echo "{" > "$0"' "$RUN/sandbox/evalspan-home/adapters.json"`, then `verify.sh run "$RUN" list-corrupt -- --json 1 adapter list`. Exit 6, `registrations_unreadable`. Use a new run afterwards.

## Gotchas

- Count `describe` launches per step, not overall: registration also writes to the log.
- The description is fresh on every list, not saved at register time. Changing a fixture changes the next list.
