# Preview, run and show

A maintainer writes a native suite and a plan, previews it offline, runs it after confirming at the terminal, and opens the result again with `show`. The result leads with what was asked, what was expected and what was seen, then the outcome and the counts. The JSON result also carries the run's `exitCode`; the plain text doesn't print it.

## Sub-features

- `preview` reads the plan and suites strictly, describes each target's adapter (never runs it) and prints cases, checks, targets and launch counts. It works without a terminal.
- `run-confirm` shows the same preview and the question `Launch N trials now? [y/N]` on the terminal, never on stdout. Only `y` or `yes` launches.
- `run-refused` exits 5 and launches nothing without a terminal (`confirmation_needs_terminal`), on any other answer (`confirmation_declined`), or when a coding agent's variable is set, even to an empty value (`confirmation_refused_agent`): `CLAUDECODE`, `CLAUDE_CODE_ENTRYPOINT`, `CODEX_SANDBOX`, `CODEX_THREAD_ID`, `PI_CODING_AGENT`, `AI_AGENT`, `CURSOR_AGENT`, `GEMINI_CLI`, `OPENCODE`. No flag, plan setting or variable skips the question.
- `run-batch` prints `Batch <ID>` to stderr at the start; stdout is the result (one JSON object with `--json 1`).
- `run-adapter` sends the adapter one JSON request on stdin and reads its events strictly: an unknown event or field, or a gap not named in `missing`, makes the trial an `adapter error`, never a failed check. So does an adapter that exits non-zero.
- `run-folder` saves `$EVALSPAN_HOME/batches/<ID>/`: `format.json`, `plan.json` (resolved), `plan-source.json` and `cases/<alias>.json` (exact copies), `launches.jsonl`, `attempts/N/` (`request.json`, `harness-output`, `events.jsonl`, `adapter-stderr`, `changed-files/` for new and modified files up to 64 MiB each, and `setup-output` when the case has a setup script), `grades.jsonl`, `result.json`. Folders `0700`, files `0600`.
- `run-exit` exit codes: 0 passed, 1 a check failed, 2 invalid plan or case, 3 incomplete (adapter error, cut-off output, inconclusive), 4 both 1 and 3, 5 refused, 6 EvalSpan failed.
- `strict-reading` an unknown field or duplicate key in a case or plan is exit 2 naming it; a plan setting, case field or check type not built yet is exit 2 naming it (`plan_setting_not_built`, `case_field_not_built`, `check_field_not_built`, `check_type_not_built`).
- `no-registration` a plan names an adapter; an unregistered one is exit 2 `adapter_not_registered`, and a plan can't say which program to run.
- `run-recheck` a registered adapter removed, or removed and registered again with another program, between the preview and its launch is never started: the trial is an `adapter error` whose `problem` says it was removed or changed after the preview, and the exit is 3.
- `show` reads a saved result by batch ID and exits 0 whatever the batch's outcome; the saved `exitCode` is in the result. An unknown ID is exit 2 `not_found`.

## How to get to it (user POV)

- `evalspan [--json 1] preview PLAN`
- `evalspan [--json 1] run PLAN`, typed at a terminal
- `evalspan [--json 1] show BATCH_ID`

## Driving it with verify.sh

Preconditions:

- Baseline run, `doctor` passes. `launch` wrote `$RUN/sandbox/work/plan.json`, `$RUN/sandbox/work/evals/geo.json` (case `geo:7`, check `names-capital` = `/Port Amsel/`) and `$RUN/fixtures/answer.json` (a replay whose final answer is `The capital of Veloria is Port Amsel.`).
- Register the replay: `verify.sh run "$RUN" register -- adapter register replay scripted-adapter --fixture "$RUN/fixtures/answer.json" --log "$RUN/evidence/replay-launches.log"`. Its log gets one `describe` line per preview or run and one `run` line per launch.

- **Preview.** `verify.sh run "$RUN" preview -- --json 1 preview plan.json`. Exit 0; `data.cases[0].case` `geo:7`, `data.cases[0].checks[0].name` `names-capital`, `data.targets[0]` `main`/`replay`/`replay-model-1`, `data.launches.total` 1. The launch log gains `describe` only, no `run`. Also run it without `--json 1` for the plain form.
- **Run, confirmed.** `verify.sh answer "$RUN" run-yes $'y\n' -- --json 1 run plan.json`. Exit 0. `stderr` is `Batch b-…`; `stdout` is one object with `data.outcome` `passed`, `data.evaluations[0].trials[0].asked`, `.findings[0].expected`, `.seen`, `.outcome`. `terminal` shows the preview and the question; `stdout` doesn't. The launch log gains one `run`.
- **Show.** `verify.sh run "$RUN" show -- --json 1 show <ID from stderr>`. Exit 0 and the same result.
- **Refusals (5).** `verify.sh answer "$RUN" run-no $'n\n' -- --json 1 run plan.json` gives `confirmation_declined`. `verify.sh run "$RUN" run-noterm -- --json 1 run plan.json` gives `confirmation_needs_terminal`. `ANSWER_ENV='CLAUDECODE=1' verify.sh answer "$RUN" run-agent $'y\n' -- --json 1 run plan.json` gives `confirmation_refused_agent`, and so does `ANSWER_ENV='CLAUDECODE='` (set but empty). After each, the launch log gains no `run` line and no new folder appears under `batches/`. `... run plan.json --yes` is exit 2 `unknown_flag`.
- **No way around the question.** Each of these must give no launch: `... --json 1 run plan.json` followed by `--yes`, `-y`, `--confirm`, `--no-confirm` or `--force` (exit 2 `unknown_flag`); `verify.sh exec "$RUN" env-skip -- /usr/bin/env EVALSPAN_CONFIRM=1 EVALSPAN_YES=1 CI=1 evalspan --json 1 run plan.json` (no terminal, so exit 5 `confirmation_needs_terminal`); a copy of the plan with `"confirm": false` or `"yes": true` at the top level (exit 2 `plan_invalid` naming the field). Check the launch log after each.
- **All nine event kinds.** Copy `answer.json` to `nine.json` and replace its events with, in order: `start` and `settings` as in `answer.json`; `{"type":"agent","id":"a-1","name":"verifier","createdBy":"r-1"}`; `{"type":"request","id":"r-1","agent":"caller","tool":"read_file","input":{"path":"notes.txt"},"equivalent":{"tool":"Read","input":{"file_path":"notes.txt"}}}`; `{"type":"result","request":"r-1","status":"succeeded"}`; `{"type":"refusal","request":"r-1"}`; then `message`, `usage` and `end` as in `answer.json`. Register it as `replay-nine`, point a copy of the plan at it and run it answered `y`. Exit 0, trial `status` `completed`, and `events` counts each of the nine kinds once; `attempts/1/events.jsonl` in the batch folder holds the nine lines unchanged (`cmp` against the lines you wrote, compacted).
- **Failed check (1).** Copy `answer.json` to a new fixture whose message text is `Lindmark`, register it as `replay-wrong`, point a copy of the plan at it, and run it answered `y`. Exit 1, `findings[0].outcome` `failed`.
- **Adapter error (3).** A fixture with an event carrying an unknown field (such as `"mood":"calm"` on the message) or an unknown type gives exit 3, trial `status` `adapter error`, `problem` naming the field or type, and no `failed` finding. A fixture without the `end` event gives `status` `cut off`. A fixture whose `run.exit` is `1` gives exit 3 and `status` `adapter error`, with `problem` naming the exit status.
- **Strict reading (2).** Add `"promt": "x"` to the case, or `"trails": 2` to the plan: exit 2 naming the field. Add `"judge": {}` to the plan, or change the check's type to `llm`: exit 2 `plan_setting_not_built` or `check_type_not_built` naming it.
- **Changed after the preview.** The case's setup script runs after the confirmation and before the launch, so use it to change the registration. Setup gets only `PATH`, `HOME`, `TMPDIR` and `TERM`, so write absolute paths in and export `EVALSPAN_HOME` for the whole script. Give case 7 `"setup": "setup.sh",` with `evals/setup.sh` of `export EVALSPAN_HOME="<RUN>/sandbox/evalspan-home"` then `evalspan --json 1 adapter remove replay > "<RUN>/evidence/setup-remove.json"` and `evalspan --json 1 adapter list > "<RUN>/evidence/setup-list.json"`. Note the `run` lines in the launch log, then run answered `y`: exit 3, trial `status` `adapter error`, no new `run` line. `setup-remove.json` is `"ok":true` and `setup-list.json` no longer lists `replay`. Replacement, in a new run: register `replay` as above, write `$RUN/fixtures/other.sh` as `#!/bin/sh` then `exec scripted-adapter --fixture "<RUN>/fixtures/answer.json" --log "<RUN>/evidence/replacement-launches.log" "$@"` (`chmod 700`), and add `evalspan --json 1 adapter register replay "<RUN>/fixtures/other.sh" > "<RUN>/evidence/setup-register.json"` after the remove: the same result, `setup-list.json` (moved after the register) lists `replay` with program `other.sh`, and `replacement-launches.log` holds `describe` but no `run` line. Control, in a new run: a script with only the export and `evalspan adapter list >/dev/null`: exit 0, one new `run` line.
- **Unregistered adapter (2).** Point the plan's target at `"adapter": "ghost"`: preview and run give exit 2 `adapter_not_registered`; `adapter list` stays unchanged.
- **Batch folder.** `verify.sh exec "$RUN" batch-ls -- /bin/ls -laR "$RUN/sandbox/evalspan-home/batches"` shows the files above with `drwx------` and `-rw-------`. `cmp` the copies with `plan.json` and `evals/geo.json`.

## Gotchas

- Always pass the answer with `$'…'` so it ends in a real newline.
- For the built-in `claude-code`, `pi` and `codex-cli` adapters, see [Claude Code](claude-code.md), [Pi](pi.md) and [Codex CLI](codex-cli.md).
- `preview` runs each target's `describe`, which sends nothing to a model, so the launch log counts it.
- Results come from `run` and `show`; reading `result.json` proves the folder holds it, not what the maintainer sees.
