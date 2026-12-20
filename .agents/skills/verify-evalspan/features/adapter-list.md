# List adapters

A maintainer lists the built-in `claude-code` and `codex-cli` adapters first, then the registered adapters. For each registered one, EvalSpan runs `describe` again and shows the adapter, harness, contract versions, capabilities, settings and short model names, or says that describe failed, without failing the whole list.

## Sub-features

- `list-builtin` always lists `claude-code` then `codex-cli` first (codex-cli is covered in codex-cli.md), marked `"builtIn": true` (plain: `claude-code (built-in)`). With Claude Code on PATH it shows its `describe` (adapter `claude-code`, harness `Claude Code` and its version, setting `effort`, short model names such as `opus`) and the harness program; without it, an `error` with code `harness_not_found`. Listing sends nothing to a model.
- `list-empty` with no registrations, lists only `claude-code` and `codex-cli` and says `No adapters are registered.` (JSON `"data":{"adapters":[{"name":"claude-code","builtIn":true,...},{"name":"codex-cli","builtIn":true,...}]}`).
- `list-described` shows each adapter's fresh description, sorted by name.
- `list-describe-fails` keeps listing when one adapter's describe now fails, marking that entry with an error.
- `list-registry-corrupt` refuses the whole list when the saved registrations can't be read (exit 6).

## How to get to it (user POV)

- `evalspan adapter list`
- `evalspan --json 1 adapter list`

## Driving it with verify.sh

Preconditions:

- Baseline run, `doctor` passes.

- **Empty.** `verify.sh run "$RUN" list-empty -- adapter list`. Exit 0, stdout lists `claude-code (built-in)` and `codex-cli (built-in)` and ends `No adapters are registered.`. The JSON form gives two entries, `claude-code` and `codex-cli`, both `"builtIn":true` and, since the baseline sandbox PATH has neither `claude` nor `codex`, each with an `error` with code `harness_not_found`.
- **Built-in with Claude Code.** After `verify.sh claude "$RUN" --reply x` (see claude-code.md), `verify.sh run "$RUN" list-builtin -- --json 1 adapter list`: the `claude-code` entry has `describe.harness.name` `Claude Code`, its version, `describe.settings[0].name` `effort` and `opus` among `describe.shortModelNames`; `fake-model.log` gains no `model` line.
- **Two adapters.** Copy the fixture to `$RUN/fixtures/broken.json` (`verify.sh exec "$RUN" copy -- /bin/cp "$F" "$RUN/fixtures/broken.json"`), register `working` with `$F` and `broken` with `broken.json`.
- **Described.** `verify.sh run "$RUN" list -- --json 1 adapter list`. After `claude-code` and `codex-cli`, both entries have `describe` and no `error`, `broken` before `working`.
- **Describe now fails.** Overwrite `broken.json` with `{"describe": "not a description"}` (`verify.sh exec "$RUN" break -- /bin/sh -c 'echo "{\"describe\": \"not a description\"}" > "$0"' "$RUN/fixtures/broken.json"`). Then `verify.sh run "$RUN" list-broken -- --json 1 adapter list`: exit 0, `ok:true`, `broken` has `error.code` `adapter_describe_invalid` and no `describe`, `working` still has its `describe`. The plain list shows `describe failed:` under `broken`.
- **Corrupt registry.** `verify.sh exec "$RUN" corrupt -- /bin/sh -c 'echo "{" > "$0"' "$RUN/sandbox/evalspan-home/adapters.json"`, then `verify.sh run "$RUN" list-corrupt -- --json 1 adapter list`. Exit 6, `registrations_unreadable`. Use a new run afterwards.

## Gotchas

- `list` launches every registered adapter, so each list adds a line to every adapter's `--log`. Count launches per step, not overall.
- An adapter removed while `list` is running is skipped, not reported as an error.
- The description is fresh on every list, not saved at register time. Changing a fixture changes the next list.
