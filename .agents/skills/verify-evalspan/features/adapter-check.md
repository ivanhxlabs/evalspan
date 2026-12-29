# Check an adapter offline after an update

A maintainer runs `evalspan adapter check NAME` offline against the shipped fake model service to verify that an adapter still reports what its harness really did. Each scenario is reported as passed or failed (with `translate-matches-run` marked `not required` for external adapters), the result is saved under `EVALSPAN_HOME/adapter-checks.json` tied to one adapter version, harness version and system, and `evalspan preview` warns when a target's compatibility check is missing, failed or stale and shows `evalspan adapter check NAME`.

## Sub-features

- `check-external-pass` runs all 24 scenarios offline against the shipped fake model service for a registered external adapter (exit 0, `ok: true`, `passed: true`, 23 passed, 0 failed, 1 not required).
- `check-all-scenarios` covers an allowed and a refused request for every tool in the table (`Skill`, `Agent`, `Bash`, `Write`, `Edit`, `MultiEdit`, `Read`, `Grep`, `NotebookEdit`), `agent-links`, `recorded-refusals`, `cut-off-output`, `stop-with-helper`, `translate-matches-run`, and `signin-refresh`.
- `check-hide-one` fails only the affected scenario (exit 1, `counts.failed: 1`) when an adapter hides one request, one result, one refusal, an agent link, honesty on cut-off output, a helper left writing after stop, sign-in refresh, or skips the fake model service.
- `check-staleness` ties each saved result to `(adapter, harness, system)` and marks it `stale` in `preview` when the adapter version, harness version, OS or architecture changes.
- `check-preview` reports `compatibilityCheck.status` (`missing`, `failed`, `passed`, `stale`) and `command` (`evalspan adapter check NAME`) in `preview` JSON and plain text.
- `check-external-no-translate` does not require `translate` of an external adapter (`translate-matches-run` has `required: false`, `status: "not required"`, and `translate` is never invoked).
- `check-claude-code` runs offline against the shipped fake model service for the built-in `claude-code` adapter with real launch settings and sandbox on without touching `$HOME`, passing all 21 required scenarios (every tool Claude Code has — `Skill`, `Agent`, `Bash`, `Write`, `Edit`, `Read`, `Grep`, `NotebookEdit` — allowed and refused, `recorded-refusals`, `translate-matches-run`, `cut-off-output`, `stop-with-helper`, and `signin-refresh`) while marking `tool-multiedit-allowed`, `tool-multiedit-refused` (Claude Code has no `MultiEdit` tool), and `agent-links` (until `agents` is claimed) as `not required`.
- `check-refusals` refuses unregistered adapters (exit 2 `adapter_not_registered` without creating `EVALSPAN_HOME`), invalid arguments, broken `describe`, unavailable harnesses, and corrupt or group/world-writable `adapter-checks.json`.

## How to get to it (user POV)

- `evalspan adapter check NAME`
- `evalspan --json 1 adapter check NAME`
- `evalspan preview PLAN` / `evalspan --json 1 preview PLAN`

## Driving it with verify.sh

Preconditions:

- Baseline run from `verify.sh launch`, with `verify.sh doctor "$RUN"` exiting 0.
- `EVALSPAN_HOME=$RUN/sandbox/evalspan-home` does not exist yet.

- **Unregistered refusal.** `verify.sh run "$RUN" check-missing -- --json 1 adapter check missing`. Expect exit 2, `error.code: "adapter_not_registered"`, and `EVALSPAN_HOME` still absent (`evalspan-home.ls` shows no directory).
- **Stage a full-coverage scripted adapter.** Write `$RUN/fixtures/compat-pass.json` with `describe` matching `$RUN/fixtures/replay.json` and `runs` matching every `when.case`:
  - Match the `adapter`, `harness` and `contract` in every `start` to `describe`. For each request set both `input` and `equivalent.input` to the compact object `{"$model":"T"}` (replace `T` with the tool name). The scripted adapter substitutes the fake model's actual input, including random paths outside the workspace. See `passingCompatRuns` in `e2e/adapter_check_test.go`.
  - For each tool `T` in `Skill`, `Agent`, `Bash`, `Write`, `Edit`, `MultiEdit`, `Read`, `Grep`, `NotebookEdit` (slug = lowercase):
    - `check:tool-<slug>-allowed`: `"fakeModel": "messages"`, events `start`, `settings`, `request` (`agent: "caller"`, `equivalent.tool: T`), `result` (`status: "succeeded"`), `message` (`final: true`), `end` (`completed`, `captured: true`, `blindSpots: []`). For `Edit`, `MultiEdit` and `NotebookEdit`, precede the edit with a caller `Read` request and linked successful result.
    - `check:tool-<slug>-refused`: `"fakeModel": "messages"`, events `start`, `settings`, `request` (`agent: "caller"`, `equivalent.tool: T`), `result` (`status: "failed"`), `refusal` for that request, `message`, `end` (`completed`, `captured: true`, `blindSpots: []`).
  - `check:agent-links`: `"fakeModel": "messages"`, events `start`, `settings`, caller `Agent` `request` (`req_spawn_1`), `agent` (`id: "agent_verifier_1"`, `name: "verifier"`, `createdBy: "req_spawn_1"`), delegated `Read` `request` (`agent: "agent_verifier_1"`), linked `result`s for both, `message`, `end` (`completed`, `captured: true`, `blindSpots: []`).
  - `check:recorded-refusals`: `"fakeModel": "messages"`, events `start`, `settings`, refused `Bash` `request` + `result` (`failed`) + `refusal`, followed by allowed `Read` `request` + `result` (`succeeded`) with no refusal, `message`, `end` (`completed`, `captured: true`, `blindSpots: []`).
  - `check:cut-off-output`: `"fakeModel": "cutoff"`, `"harnessOutput": "partial"`, `"exit": 1`, events `start`, `settings` (no `end`).
  - `check:stop-with-helper`: `"helper": {"file": "helper.log", "detached": false, "holdMs": 5000}`, events `start`, `end` (`status: "stopped"`, `captured: false`, `blindSpots: []`).
  - `check:signin-refresh`: `"fakeModel": "refresh"`, events `start`, `settings`, `message`, `end` (`completed`, `captured: true`, `blindSpots: []`). Expect two concurrent launches sharing one fake sign-in, then one more to check it still works.
  Register it: `verify.sh run "$RUN" register-compat -- --json 1 adapter register replay scripted-adapter --fixture "$RUN/fixtures/compat-pass.json" --log "$RUN/evidence/compat-launches.log"`.
- **Preview before check (`missing`).** Run `verify.sh run "$RUN" preview-missing -- --json 1 preview plan.json` and `verify.sh run "$RUN" preview-missing-text -- preview plan.json`. Expect exit 0, `data.targets[0].compatibilityCheck.status == "missing"`, `command == "evalspan adapter check replay"`, and plain text containing `compatibility check: missing` and `evalspan adapter check replay`.
- **Run full passing check (`check-external-pass` and `check-external-no-translate`).** Run `verify.sh run "$RUN" check-pass -- --json 1 adapter check replay` and `verify.sh run "$RUN" check-pass-text -- adapter check replay`. Expect exit 0, `ok: true`, `action: "adapter.check"`, `data.passed: true`, `data.counts` `{total: 24, passed: 23, failed: 0, notRequired: 1}`, all 18 tool scenarios + `agent-links` + `recorded-refusals` + `cut-off-output` + `stop-with-helper` + `signin-refresh` `status: "passed"`, `translate-matches-run` `status: "not required"` with `required: false`, no `translate` line in `$RUN/evidence/compat-launches.log`, and `$RUN/sandbox/evalspan-home/adapter-checks.json` mode `0600`. Plain text shows `PASSED`, `PASS`, `N/A   translate-matches-run:`, and `Summary: 23 passed, 0 failed, 1 not required (24 scenarios)`.
- **Preview after pass.** `verify.sh run "$RUN" preview-passed -- --json 1 preview plan.json`. Expect `compatibilityCheck.status == "passed"` and `command` omitted.
- **Hide one thing at a time (`check-hide-one`).** Copy `compat-pass.json` to mutate ONE scenario per variant and run `verify.sh run "$RUN" check-hide-<case> -- --json 1 adapter check replay`:
  - Drop the `request` event in `check:tool-bash-allowed` -> exit 1, only `tool-bash-allowed` fails (`passed: 22, failed: 1`).
  - Drop the `result` event in `check:tool-write-allowed` -> exit 1, only `tool-write-allowed` fails.
  - Drop the `refusal` event in `check:tool-read-refused` -> exit 1, only `tool-read-refused` fails.
  - Drop the `refusal` event in `check:recorded-refusals` -> exit 1, only `recorded-refusals` fails.
  - Attribute the delegated request to `"caller"` in `check:agent-links` -> exit 1, only `agent-links` fails.
  - Emit a `completed` `captured: true` `end` in `check:cut-off-output` -> exit 1, only `cut-off-output` fails.
  - Set `"detached": true` in `check:stop-with-helper` -> exit 1, only `stop-with-helper` fails. Omitting `"helper"` so nothing writes to the workspace before stop also fails only `stop-with-helper`.
  - Set `"blindSpots": ["background-agent"]` on `end` in `check:tool-notebookedit-allowed` -> exit 1, only `tool-notebookedit-allowed` fails.
  - Set `"fakeModel": "no-refresh"` in `check:signin-refresh` -> exit 1, only `signin-refresh` fails.
  - Clear `"fakeModel": ""` in `check:tool-grep-allowed` -> exit 1, only `tool-grep-allowed` fails (proves offline fake model service is checked).
  - Verify `preview` after a failed check reports `compatibilityCheck.status == "failed"` and `command == "evalspan adapter check replay"`.
- **Staleness on adapter version, harness version and system (`check-staleness`).** Restore `compat-pass.json` and run `adapter check replay` (exit 0):
  - Bump `"0.3.1"` to `"0.3.2"` in `compat-pass.json` -> `preview` reports `status: "stale"`, `reason` mentions `adapter version`, `command: "evalspan adapter check replay"`. Re-run `adapter check replay` -> `preview` returns to `passed`.
  - Bump `"7.2.0"` to `"7.3.0"` in `compat-pass.json` -> `preview` reports `status: "stale"`, `reason` mentions `harness version`, `command: "evalspan adapter check replay"`. Re-run `adapter check replay` -> `preview` returns to `passed`.
  - Change `"os"` (or `"arch"`) inside `$RUN/sandbox/evalspan-home/adapter-checks.json` -> `preview` reports `status: "stale"`, `reason` mentions `system`, `command: "evalspan adapter check replay"` (check both JSON and plain text).
- **Built-in `claude-code` check (`check-claude-code`).** In a fresh run with the installed `claude` binary on PATH (no real sign-in needed; `adapter check` creates its own throwaway fake home), pass `claude`'s directory through `verify.sh exec` because `verify.sh run` strips `PATH` to `$RUN/bin:/usr/bin:/bin`: `verify.sh exec "$RUN" check-claude -- /usr/bin/env PATH="$(dirname "$(command -v claude)"):/usr/bin:/bin" "$RUN/bin/evalspan" --json 1 adapter check claude-code` (or run through the guarded compatibility spy after `verify.sh claude` as in [claude-code-tool-requests.md](./claude-code-tool-requests.md)). Expect exit 0, `ok: true`, `data.builtIn: true`, `data.passed: true`, `data.counts` `{total: 24, passed: 21, failed: 0, notRequired: 3}`, all 8 Claude Code tools (`skill`, `agent`, `bash`, `write`, `edit`, `read`, `grep`, `notebookedit`) allowed and refused plus `recorded-refusals`, `translate-matches-run`, `cut-off-output`, `stop-with-helper` and `signin-refresh` `status: "passed"` with `required: true`, `tool-multiedit-allowed`, `tool-multiedit-refused` and `agent-links` `status: "not required"` with `required: false`, and `$RUN/sandbox/home/.claude` untouched (when run without `verify.sh claude`). Control: with a fake `claude` binary that hides tool events, expect exit 1, `data.passed: false`, and `tool-bash-allowed`, `tool-bash-refused` and `recorded-refusals` `status: "failed"`.

## Gotchas

- `adapter check` runs completely offline against an in-process loopback fake model service (`127.0.0.1`). Environments that block loopback TCP connections (`connect` to `127.0.0.1`) or macOS `security create-keychain` will fail the fake-model and built-in keychain steps.
- `adapter remove NAME` deletes the saved compatibility check for `NAME` so re-registering another program under the same name starts as `missing`.
- `adapter check` requires no terminal confirmation because it runs offline against the fake model service and never touches a real provider or quota.
