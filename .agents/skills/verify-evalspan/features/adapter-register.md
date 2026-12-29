# Register an adapter

A maintainer registers an external adapter by name. EvalSpan resolves the program, runs its `describe` once, checks the reply against contract version 1 and saves the registration only if every check passes, then prints what the adapter described.

## Sub-features

- `register-ok` saves a valid adapter and prints its description.
- `register-path-lookup` resolves a bare program name through `PATH` to an absolute path.
- `register-passthrough` keeps the program's own flags (`--fixture`, `--log`) verbatim.
- `register-taken` refuses a name already registered (exit 5).
- `register-bad-name` refuses invalid and built-in names (`claude-code`, `codex-cli`, `pi`) without launching the program.
- `register-describe-invalid` refuses a describe reply that breaks the contract and saves nothing.
- `register-describe-failed` refuses a program that exits non-zero or can't be found.

## How to get to it (user POV)

- `evalspan adapter register NAME PROGRAM [ARG...]`
- `evalspan --json 1 adapter register NAME PROGRAM [ARG...]`
- `evalspan adapter register NAME -- PROGRAM [ARG...]` (the `--` form)

## Driving it with verify.sh

Preconditions:

- Baseline run, `doctor` passes, no registrations.

- **Register.** `verify.sh run "$RUN" register -- --json 1 adapter register replay scripted-adapter --fixture "$F" --log "$L"`. Exit 0, `"action":"adapter.register","ok":true`, `data.program` is `$RUN/bin/scripted-adapter` (absolute), `data.args` is the four words after the program (`--fixture`, `$F`, `--log`, `$L`), `data.describe.harness` is `{"name":"Replay Harness","version":"7.2.0"}`. `adapters.json.after` holds the same registration; `$L` holds one `describe` line.
- **Second view.** `verify.sh run "$RUN" list -- --json 1 adapter list`. `replay` is listed with the same description; `$L` now has two lines.
- **Plain text.** Register a second name without JSON: `verify.sh run "$RUN" register-text -- adapter register replay-two scripted-adapter --fixture "$F"`. stdout starts `Registered adapter replay-two.` followed by the `program:`, `adapter:`, `harness:` lines.
- **`--` form.** `verify.sh run "$RUN" register-dashdash -- --json 1 adapter register replay-three -- scripted-adapter --fixture "$F"`. Exit 0.
- **Taken name.** `verify.sh run "$RUN" register-taken -- --json 1 adapter register replay scripted-adapter --fixture "$F" --log "$L"`. Exit 5, `error.code` `adapter_already_registered`, `nextAction` names `evalspan adapter remove replay`. `adapters.json.after` is unchanged and `$L` gained no line.
- **Bad names.** `... adapter register "Replay Adapter" scripted-adapter --fixture "$F" --log "$L"` gives exit 2 `invalid_adapter_name`; `... adapter register pi scripted-adapter ...` gives exit 2 `adapter_name_reserved`. `$L` gains no line for either.
- **Contract break.** Write `$RUN/fixtures/v2.json` as `{"describe": {...the valid reply with "contractVersions": [2]}}` (use `verify.sh exec "$RUN" write-v2 -- /bin/sh -c 'sed "s/\"contractVersions\": \[1\]/\"contractVersions\": [2]/" "$0" > "$1"' "$F" "$RUN/fixtures/v2.json"`), then register `v2` with it. Exit 2 `adapter_contract_unsupported`, message ends `so it wasn't registered`; `v2` is absent from `adapters.json.after`.
- **Failing program.** `verify.sh run "$RUN" register-false -- --json 1 adapter register nope /usr/bin/false`. Exit 2 `adapter_describe_failed`. `... adapter register nope no-such-program` gives exit 2 `adapter_program_not_found`.
- **Proof.** Final `verify.sh run "$RUN" final-list -- adapter list` shows only the names that were accepted.

## Gotchas

- A fresh `EVALSPAN_HOME` is only created on a successful register; a refused first register leaves `(no adapters.json)`, which is the correct result.
- The adapter runs with `cwd=/` and only `PATH HOME USER LOGNAME LANG LC_ALL LC_CTYPE LC_MESSAGES TMPDIR TZ` (other `LC_*` variables are dropped); it never sees `EVALSPAN_HOME`. A fixture path must be absolute.
- Flags after `PROGRAM` (or after `--`) belong to the program. `--json 1` must come before `PROGRAM` (and before `--`), or it is passed to the adapter.
- `describe` gets 30 seconds and 1 MiB of output. Don't wait 30 seconds to prove the timeout unless the task is about it.
