# Tool checks, trace regex and evidence-gated coverage

A maintainer writes `tool_used` (`tool`, `input_match`, `min`, `max`, `result`), `tool_order` (`before`, `after`) and `regex` on `target: "trace"` checks, and EvalSpan decides each check only when the trial carries the capabilities it needs. `coverage` is worked out by EvalSpan from a full compatibility pass for the adapter version, harness version and system, a normal completed and captured end event, and zero blind spots — never claimed by an adapter. Refused requests still count as requests (failing prohibited checks) and are reported separately as enforcement that worked. Cut-off trials without an `end` event never pass on silence while still failing observed violations. `input_match` searches compact JSON with non-ASCII characters unescaped, leaving non-matching partial inputs undecided.

## Sub-features

- `tool-used-defaults` `tool_used` with `tool`, optional `input_match`, `min` (default `1`), `max` (default unlimited), `result` (`"succeeded"`), category defaults (`activation` for `Skill`, `adherence` for other tools), and `min: 0, max: 0` negative checks; prompt-invoked skills (`invokedSkills`) are not counted as `Skill` requests.
- `tool-order` `tool_order` with `before` and `after` as tool name strings or `{tool, input_match, result}` objects, comparing the first matching `before` to the first matching `after` (later occurrences never rescue an earlier out-of-order match).
- `trace-regex` `regex` with `"target": "trace"` searching saved `harness-output` under `contains`, `not_contains` and `count:N`.
- `capability-table` every row of the spec's pass/fail capability table (`answer`, `files`, `trace`, `requests`, `results`, `delegation`, `coverage`), exercised with and without each capability so undecided checks return `inconclusive` naming the missing capability or evidence.
- `coverage-rules` `coverage` refused if claimed by an adapter in `describe`, and requires a passing compatibility check matching `(adapter, harness, system)`, a `completed` `captured: true` `end` event, and empty `blindSpots`. Table tools also require both tool scenarios. Non-table tools such as MCP tools use the full pass.
- `refusals` a refused request still counts as a request (failing a prohibited `max: 0` check, while not counting as `result: "succeeded"` when its result is `"failed"`), and appears separately in JSON (`trial.refusals`) and plain text (`refusals (enforcement that worked)`).
- `result-succeeded` `result: "succeeded"` requires a linked successful result (missing, missing-status, unlinked `missing: ["request"]`, or conflicting results are `inconclusive`), and in `tool_order.before` that succeeded result must arrive before the `after` request.
- `cut-off-no-end` without an `end` event, silence never passes (`max: 0`, `not_contains`, `count:N` with `<= N`, `tool_order` all return `inconclusive`), while observed violations (`max: 0` exceeded, `not_contains` matched, `count:N` exceeded) still fail (exit 4).
- `input-match-json-and-partial` `input_match` searches compact JSON with non-ASCII characters unescaped (even when the adapter sent `\uXXXX` escapes), and partial/missing input (`equivalent.missing` listing `"input"` or `"input.<field>"`) leaves a non-matching pattern `inconclusive` naming the missing field while a match on the present part still counts.

## How to get to it (user POV)

- Write `tool_used`, `tool_order` or `regex` (`"target": "trace"`) checks in a native suite JSON file.
- `evalspan [--json 1] adapter check NAME`
- `evalspan [--json 1] preview PLAN`
- `evalspan [--json 1] run PLAN` (answered `y` at a terminal)
- `evalspan [--json 1] show BATCH_ID`

## Driving it with verify.sh

Preconditions:

- Baseline run from `verify.sh launch`, with `verify.sh doctor "$RUN"` exiting 0.
- For coverage-positive recipes, stage a full-coverage scripted adapter fixture `$RUN/fixtures/tool-compat.json` whose `describe` lists `"capabilities": ["answer", "trace", "requests", "results", "delegation", "agents"]` and whose `runs` include all 23 passing compatibility scenarios from [adapter-check.md](./adapter-check.md) (see `passingCompatRuns` in `e2e/adapter_check_test.go`), register it as `replay`, and run `verify.sh run "$RUN" check-pass -- --json 1 adapter check replay` (expect exit 0, `data.passed: true`).

- **1. `tool_used`, `input_match` compact unescaped JSON, refusals and defaults (`tool-used-defaults`, `refusals`, `input-match-json-and-partial`).**
  - Add a run in `tool-compat.json` emitting: `start`, `settings` (with `"invokedSkills": ["release-notes"]`), `Read` request `r-1` with `"equivalent": {"tool": "Read", "input": {"file_path": "caf\u00e9-\u65e5\u672c<tag>.txt"}}` + `result` `succeeded`, `Bash` request `r-2` (`"command": "deploy prod"`) + `result` `failed` + `refusal` for `r-2`, `end` (`completed`, `captured: true`, `blindSpots: []`).
  - Write a suite with checks: `read-non-ascii` (`tool_used`, `tool: "Read"`, `input_match: "^\\{\"file_path\":\"café-日本<tag>\\.txt\"\\}$"`, `result: "succeeded"`), `no-deploy` (`tool_used`, `tool: "Bash"`, `input_match: "deploy"`, `min: 0`, `max: 0`), `no-deploy-succeeded` (same + `result: "succeeded"`), and `no-skill` (`tool_used`, `tool: "Skill"`, `min: 0`, `max: 0`).
  - Run `verify.sh answer "$RUN" tool-used $'y\n' -- --json 1 run plan.json` (expect exit 1) and `verify.sh run "$RUN" tool-used-show -- show "$ID"`.
  - Expect: `read-non-ascii` `passed` (`category: "adherence"`), `no-deploy` `failed` (refused request counts as a request), `no-deploy-succeeded` `passed` (refused failed request did not succeed), `no-skill` `passed` (`category: "activation"`), `trial.invokedSkills` is `["release-notes"]` and plain `show` prints `prompt invoked skills: release-notes` once per trial, `trial.refusals` has `[{request: "r-2", tool: "Bash", agent: "caller", actor: "caller", enforcement: "refused by harness"}]`, and plain `show` prints `refusals (enforcement that worked): 1`.
  - Control: remove `r-2` and its result/refusal, rerun; expect `no-deploy` `passed`, exit 0, and `trial.refusals: []`.
  - With the refusal present, change only its linked result to `succeeded`. Expect `no-deploy` `failed` and `no-deploy-succeeded` `inconclusive` because the evidence conflicts.

- **2. `tool_order` request order vs `result: "succeeded"` order (`tool-order`, `result-succeeded`).**
  - Add three cases on the checked `replay` adapter:
    - Case 1 (`ord:1`): `Read` req (`r-1`) -> `Read` `result: succeeded` -> `Edit` req (`r-2`) -> `Edit` `result: succeeded`.
    - Case 2 (`ord:2`): `Read` req (`r-1`) -> `Edit` req (`r-2`) -> `Read` `result: succeeded` -> `Edit` `result: succeeded`.
    - Case 3 (`ord:3`): `Read` req (`r-1`) -> `Edit` req (`r-2`) -> `Edit` `result: succeeded` (no linked result for `r-1`), and a variant with `result` omitting `request` (`missing: ["request"]`).
  - Each case has `req-order` (`tool_order`, `before: "Read"`, `after: "Edit"`) and `succ-order` (`tool_order`, `before: {"tool": "Read", "result": "succeeded"}`, `after: "Edit"`).
  - Run `verify.sh answer "$RUN" tool-order $'y\n' -- --json 1 run plan-ord.json` (expect exit 4).
  - Expect: `ord:1` both `passed`; `ord:2` `req-order` `passed` and `succ-order` `failed` (reason explains `Read`'s succeeded result arrived after `Edit`); `ord:3` `succ-order` `inconclusive` naming missing linked result (and unlinked result event when `missing: ["request"]` is emitted).

- **3. Pass/fail capability table with and without each capability (`trace-regex`, `capability-table`).**
  - Stage two cases in one suite covering every row: `regex` on `last_message`, `file_exists` and `regex` on `target: {"source": "file", ...}` (workspace `files` checks, which EvalSpan always computes itself), `regex` on `trace` (`contains`, `not_contains`, `count:1`, `count:2`, `count:3`), `tool_used` (`min: 1`, `min: 0, max: 0`, `tool: "Agent"`, `result: "succeeded"`), and `tool_order` (`Read -> Edit`, `Read -> Agent`, `{Read, succeeded} -> Edit`). (For `agents` capability gating, see [actor-checks.md](./actor-checks.md).)
  - Case 1 has matching answer, trace `"MARKER MARKER\n"`, and `Read`, `Edit`, `Agent` requests with `succeeded` results; Case 2 has non-matching answer, trace `"clean\n"`, and only an `Edit` request.
  - Drive seven adapter variants (each in its own fresh run or distinct registered name):
    1. All capabilities + passing `adapter check`: every check decides (`passed` or `failed`, zero `inconclusive`).
    2. All capabilities WITHOUT `adapter check` (no coverage): `trace` `contains` (match), `trace` `not_contains` (match), `trace` `count:1` (over), `tool_used` `min: 1` (match), `tool_used` `max: 0` (violated) still decide; `trace` `count:2`/`count:3`, `trace` absent checks, `tool_used` absent/unviolated checks, and all `tool_order` checks return `inconclusive` naming `compatibility check` / `coverage`.
    3. Missing `answer` capability: `regex` on `last_message` is `inconclusive` naming `answer`.
    4. Missing `trace` capability: all `regex` on `trace` checks are `inconclusive` naming `trace`.
    5. Missing `requests` capability: all `tool_used` and `tool_order` checks are `inconclusive` naming `requests`.
    6. Missing `results` capability: checks with `result: "succeeded"` are `inconclusive` naming `results`, while request-only checks still decide.
    7. Missing `delegation` capability: checks with `tool: "Agent"` are `inconclusive` naming `delegation`, while other tool checks still decide.

- **4. Coverage worked out by EvalSpan (`coverage-rules`).**
  - Registering an adapter claiming `"coverage"` in `describe.capabilities` exits 2 with `error.code: "adapter_describe_invalid"` naming `coverage`.
  - Failing `adapter check` (drop `Bash` request in `check:tool-bash-refused`, run `adapter check` -> exit 1) makes `tool_used: Bash, min: 0, max: 0` `inconclusive` naming `tool-bash-refused`.
  - Bumping `harness.version` from `"7.2.0"` to `"7.3.0"` in both `describe` and `start` after a passing `adapter check` makes absence checks `inconclusive` naming `stale`.
  - Emitting `"blindSpots": ["background-agents"]`, omitting `"blindSpots"` via `"missing": ["blindSpots"]`, setting `"captured": false`, omitting `"captured"` via `"missing": ["captured"]`, or ending with `status: "failed"`/`"stopped"` on a checked adapter makes absence checks `inconclusive` naming the cause (raw omission without `"missing"` breaks the event contract as an `adapter error`).

- **5. Cut-off without `end` (`cut-off-no-end`).**
  - With empty harness output and no `end`, `^$` is inconclusive. With `MARK` and no `end`, `MARK$` and `MARK(?!ER)` are inconclusive but `MARK` passes. Restore a clean `end` on the checked adapter and all three `MARK` patterns match `MARK`.
  - On a checked adapter, emit `start`, `settings`, a `Bash` request and a `Read` request with NO `end` event, and `harnessOutput: "FORBIDDEN FORBIDDEN\n"`.
  - Expect exit 4, trial `status: "cut off"`: `tool_used` `Bash` (`min: 0, max: 0`) `failed`, `Write` (`min: 0, max: 0`) `inconclusive`, `Read` (`min: 1`) `passed`, `Grep` (`min: 1`) `inconclusive`, `trace` `not_contains` (`FORBIDDEN`) `failed`, `trace` `not_contains` (`OTHER`) `inconclusive`, `trace` `count:1` (`FORBIDDEN`) `failed`, `trace` `count:2` (`FORBIDDEN`) `inconclusive`, `tool_order` (`Bash -> Read`) `inconclusive`.

- **6. Partial input in `input_match` (`input-match-json-and-partial`).**
  - On a checked adapter, emit a `Bash` request with `"equivalent": {"tool": "Bash", "input": {"command": "echo hi"}, "missing": ["input.description"]}`.
  - Expect `tool_used: Bash, input_match: "echo hi"` `passed`, while `tool_used: Bash, input_match: "deploy", min: 0, max: 0` and `min: 1` both return `inconclusive` naming `input.description`.
  - Control: remove `"missing": ["input.description"]`; `min: 0, max: 0` passes and `min: 1` fails.

## Gotchas

- `adapter check` binds an in-process loopback fake model service (`127.0.0.1`), so coverage-positive recipes require loopback TCP access.
- `tool_used` defaults `min` to `1`; writing `"max": 0` without `"min": 0` is rejected with exit 2 `case_invalid`.
- On `codex-cli`, `regex` on `trace` that depends on absence is always `inconclusive` even after a passing compatibility check, because Codex CLI's trace is its stream and omits tool requests.
