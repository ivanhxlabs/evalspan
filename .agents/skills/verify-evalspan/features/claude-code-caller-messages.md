# Report every Claude Code caller message

The built-in `claude-code` adapter emits every non-empty caller text message from Claude Code's stream as a `message` event in chronological order (`final: false` for intermediate turns and `final: true` only for a verified final answer), reconciling the final-turn caller text strictly against `result.result` while rejecting malformed `message.content` and preserving already-seen caller text on errors, stops or cut-off streams.

## Sub-features

- `cc-msg-multiturn`: multi-turn Claude Code streams with intermediate caller text before a tool request (in separate or combined `assistant` records) and final caller text matching `result.result` emit intermediate caller messages as `final: false` in stream order and the final answer once as `final: true` (no duplicate), matching `run` and `translate` and reporting the final `answer` and total `message` count in `evalspan run` / `show`.
- `cc-msg-filtering`: multiple `type: "text"` blocks inside one caller `assistant` record are joined with `""` into one `message` event; non-text blocks (`thinking`, `tool_use`), `<synthetic>` assistant records (`message.model == "<synthetic>"`), and empty or whitespace-only caller text records emit no `message` event.
- `cc-msg-pretool-empty-omitted`: pre-tool caller text followed by a tool request and a `result` with `result: ""` or omitted/`null` `result` emits the pre-tool text as `final: false` without raising a conflicting-answer error; an omitted or `null` `result.result` emits no `final: true` message and leaves `answer` unknown (`null`, `inconclusive` on answer checks).
- `cc-msg-result-only`: a `result`-only stream (no `assistant` text blocks) still emits `result.result` verbatim as `final: true`, preserving backward compatibility.
- `cc-msg-conflict`: disagreement between final-turn caller `assistant` text and `result.result` raises a conflicting final answer (adapter error: non-zero exit with stderr diagnostic on `adapter-exec`, `adapter error` and `answer: null` in `run`/`show`), paired with an agreeing control that completes cleanly.
- `cc-msg-strict-content`: malformed `message.content` (non-array such as `null`/string/object/number, non-object entry such as `null`/string/number, a content block missing or having a non-string/empty/wrong-case `type`, or a `type: "text"` block with missing, `null`, non-string or wrong-case `text`) fails the stream (`end.status: "failed"`, `captured: false`, `answer: null`) rather than silently dropping the block, paired with a valid control and an omitted-`content` control.
- `cc-msg-failure-stop-cutoff`: on `result.is_error: true`, `SIGTERM` stop via `adapter-exec claude-code run`, cut-off stream (EOF before `result`), or a later unreadable stream line, earlier valid caller text is still emitted as `final: false` (never `final: true`) while `answer` stays unknown/inconclusive.
- `cc-msg-delegated`: delegated `assistant` records (`parent_tool_use_id` non-null) are not emitted as caller `message` events, paired with a caller control (`parent_tool_use_id: null`).

## How to get to it (user POV)

- `evalspan adapter-exec claude-code translate` (offline JSONL event inspection)
- `evalspan adapter-exec claude-code run` (offline fake-`claude` execution and `SIGTERM` stop)
- `evalspan adapter register <name> evalspan adapter-exec claude-code`, followed by `evalspan --json 1 run PLAN` and `evalspan --json 1 show BATCH` (verifying `answer`, `events.message`, `status`, and check findings without needing a live `claude` binary or provider)

## Driving it with verify.sh

Preconditions:

- Baseline run from `verify.sh launch`, with `verify.sh doctor "$RUN"` exiting 0.
- For `translate` steps, invoke `$RUN/bin/evalspan adapter-exec claude-code translate` via `verify.sh exec` with `PATH=""` and stdin JSON `{"contract":1,"harnessVersion":"2.1.352","harnessOutput":"<raw-file>"}`.
- For `run` / `show` steps without a live `claude` binary, place a fake `claude` script in `$RUN/sandbox/work/fake-bin/claude` (printing `2.1.352 (Claude Code)` on `--version` and replaying `$RUN/fixtures/stream.jsonl` on `-p`), register `claude-replay` with `PATH="$RUN/sandbox/work/fake-bin:$RUN/bin:/usr/bin:/bin"` via `evalspan --json 1 adapter register claude-replay "$RUN/bin/evalspan" adapter-exec claude-code`, write a plan targeting `claude-replay` with model `claude-veloria-1` and `evals/geo.json`, then drive `verify.sh answer` (`run`) and `verify.sh run` (`show`).

Recipes:

- **`cc-msg-multiturn`.** Write a multi-turn stream containing `system`/`init`, caller `assistant` text `"Checking file."`, caller `assistant` `tool_use`, caller `user` `tool_result`, caller `assistant` text `"Checking second."` + `tool_use`, caller `user` `tool_result`, caller `assistant` text `"Port Amsel"`, and `result` (`is_error: false`, `result: "Port Amsel"`).
  - Run `adapter-exec claude-code translate`: expect exit 0, empty stderr, three `message` events in order (`"Checking file."` `final: false`, `"Checking second."` `final: false`, `"Port Amsel"` `final: true`), no duplicate final message, and `end` (`status: "completed"`, `captured: true`).
  - Run `adapter-exec claude-code run` with fake `claude` replaying the same stream and compare JSONL with `translate` (matching `deniedReads`): expect identical events.
  - Run `evalspan --json 1 run plan.json` and `evalspan --json 1 show <batch>`: expect exit 0, `status: "completed"`, `answer: "Port Amsel"`, `events.message == 3`, and finding `passed`.
- **`cc-msg-filtering`.** Translate a stream with a `<synthetic>` assistant record containing text, a `thinking`-only record, an empty-text record (`""`), a whitespace-only record (`"   \n\t "`), a caller record with two `text` blocks (`"Step "` and `"one."`) plus a `thinking` block, and a final caller record with two `text` blocks (`"Port "` and `"Amsel"`) matching `result.result: "Port Amsel"`. Expect exit 0 and exactly two `message` events: `"Step one."` (`final: false`) and `"Port Amsel"` (`final: true`).
- **`cc-msg-pretool-empty-omitted`.**
  - Pre-tool text (`"Running tool."`) + `tool_use` + `user` `tool_result` + `result` with `"result": ""`: expect exit 0, `message` events `"Running tool."` (`final: false`) and `""` (`final: true`), `end.status: "completed"`, no conflict.
  - Same stream with `result` omitting `"result"` (and repeated with `"result": null`): expect exit 0, only `"Running tool."` (`final: false`), no `final: true` message, `end.status: "completed"`. In `evalspan run`/`show`, expect exit 3, `status: "completed"`, `answer: null`, `events.message == 1`, and answer check `inconclusive`.
  - Final-turn text (`"Port Amsel"`, no subsequent tool/user) + `result` omitting `"result"`: expect `"Port Amsel"` flushed with `final: false`, no `final: true`, `answer: null`.
- **`cc-msg-result-only`.** Translate a stream with only `system`/`init` and `result` (`is_error: false`, `result: "Port Amsel"`). Expect exit 0 and one `message` event: `"Port Amsel"` (`final: true`).
- **`cc-msg-conflict`.** Translate (and run/show) a stream with final-turn caller `assistant` text `"Draft Port Amsel"` and `result` (`is_error: false`, `result: "Port Amsel"`). Expect `adapter-exec` exits non-zero with `conflicting final answers` on stderr, emits `"Draft Port Amsel"` as `final: false` (no `final: true`, no `end`), and `run`/`show` reports exit 3, `status: "adapter error"`, `answer: null`, finding `inconclusive`. Control: change the caller `assistant` text to `"Port Amsel"` and expect exit 0, one `final: true` message, `status: "completed"`, `answer: "Port Amsel"`, finding `passed`.
- **`cc-msg-strict-content`.** Translate streams where `message.content` is `null`, `"plain"`, `{}`, `["str"]`, `[null]`, `[{"text":"Port Amsel"}]`, `[{"Type":"text","text":"Port Amsel"}]`, `[{"type":""}]`, `[{"type":"text"}]`, `[{"type":"text","text":null}]`, `[{"type":"text","text":123}]`, and `[{"type":"text","Text":"Port Amsel"}]` (followed by a valid `result`). Expect each fails the stream (`end.status: "failed"`, `captured: false`, no `final: true` message), and in `run`/`show` gives exit 3, `status: "incomplete"`, `answer: null`, finding `inconclusive`. Controls: valid `content` (`[{"type":"text","text":"Port Amsel"}]`) and omitted `content` (`{"model":"claude-veloria-1"}`) both exit 0 with `end.status: "completed"`, `captured: true`, and `answer: "Port Amsel"`.
- **`cc-msg-failure-stop-cutoff`.**
  - Start with two valid caller text turns (`"First step."`, `tool_use`, `user`, `"Second step."`), then test four endings: (a) `result` with `is_error: true`, (b) EOF cut-off (no `result`), (c) truncated JSON line, and (d) later malformed `message.content`. Expect both `"First step."` and `"Second step."` emitted as `final: false` (never `final: true`), `end.status: "failed"`, and in `run`/`show` exit 3, `status: "incomplete"`, `answer: null`, `events.message == 2`, finding `inconclusive`.
  - Stop (`SIGTERM`): run `adapter-exec claude-code run` with a fake `claude` that prints one valid caller text line (`"Working before stop."`), signals readiness via a marker file, traps `TERM`, and sleeps. Once the marker file appears, send `SIGTERM` to `adapter-exec`. Expect exit 0, `"Working before stop."` emitted as `final: false`, and `end` with `status: "stopped"`, `captured: false`.
  - Control: appending a matching non-error `result` (`"Second step."`) emits `"Second step."` as `final: true` with `end.status: "completed"`.
- **`cc-msg-delegated`.** Translate a stream with a delegated `assistant` record (`"parent_tool_use_id": "toolu_agent_1"`, text `"Delegated note"`) followed by a caller `assistant` record (`"parent_tool_use_id": null`, text `"Port Amsel"`) and matching `result`. Expect only `"Port Amsel"` (`final: true`) in `message` events. Control: change `parent_tool_use_id` on the first record to `null` and expect `"Delegated note"` (`final: false`) followed by `"Port Amsel"` (`final: true`).

## Gotchas

- `adapter-exec` writes raw adapter wire JSONL to stdout and never uses `--json 1`.
- When driving `evalspan run` via a registered `evalspan adapter-exec claude-code` adapter, pass `PATH="$RUN/sandbox/work/fake-bin:$RUN/bin:/usr/bin:/bin"` via `ANSWER_ENV` (or `exec /usr/bin/env`) so `adapter-exec` resolves the fake `claude` binary.
- Clean up every verification run with `verify.sh cleanup "$RUN"` after collecting evidence.
