# See every tool request on Claude Code

The built-in `claude-code` adapter claims `answer`, `trace`, `requests`, `results`, and `delegation`, translates every Claude Code tool request (`tool_use`, `server_tool_use`, `mcp_tool_use`) with its original tool and input, its linked `result` (`succeeded` or `failed`), and every recorded `refusal` (never erased by a later empty `permission_denials: []`), names known blind spots such as `background-agents` on `end` so EvalSpan withholds `coverage` when a match could be hidden, distinguishes a successful `Skill` load from a refused one, matches MCP tools by their own names, rebuilds the same events offline via `translate`, and passes `evalspan adapter check claude-code` for every tool in the table that Claude Code has with real launch settings and the sandbox on.

## Sub-features

- `cc-tools-events`: `claude-code` emits each tool request (`id`, `agent`, `tool`, `input`, `equivalent`), its linked `result` (`succeeded` / `failed`), and `refusal` events from `system/permission_denied`, `tool_result_meta` (`permission_decision.decision == "reject"`), and `result.permission_denials`, deduplicated per request ID; a later `result` with `"permission_denials": []` never erases an earlier refusal, `Task` maps to `equivalent.tool: "Agent"`, and malformed tool/result/refusal records fail the stream strictly (`end.status: "failed"`, `captured: false`).
- `cc-tools-compat`: `evalspan adapter check claude-code` passes offline against the shipped fake model service with Claude Code's real launch settings and sandbox on (`passed: true`, exit 0, 21 passed, 0 failed, 3 not required: `tool-multiedit-allowed`, `tool-multiedit-refused` because Claude Code has no `MultiEdit` tool, and `agent-links` until `agents` is claimed).
- `cc-tools-negative`: a negative check (`tool_used` with `min: 0, max: 0`) on `claude-code` is `inconclusive` before `adapter check claude-code` passes, `passed` after it passes when the tool was never used, and `failed` on the same trial when one allowed, refused, or delegated request occurs (and `inconclusive` if a background-agent blind spot could hide a request).
- `cc-tools-blindspots`: known blind spots (`background-agents`, triggered by `run_in_background: true` on an unfailed `Agent`/`Task` call, `tool_use_result.isAsync: true` / `status: "async_launched"`, `system/task_started` with `is_backgrounded: true`, `system/background_tasks_changed` for an agent task, or `subagent_stats.started_in_background > 0`) are named in `end.blindSpots`, withholding `coverage` so silence checks (`max: 0`, trace `not_contains`) become `inconclusive` while already-seen violations still fail. Foreground agents and refused `run_in_background: true` requests emit `blindSpots: []`.
- `cc-tools-skill`: a successful `Skill` load emits `result: succeeded` with no `refusal` (so `tool_used: Skill, result: succeeded` passes), while a refused `Skill` load emits `result: failed` and a `refusal` event (so `tool_used: Skill, result: succeeded` fails, `tool_used: Skill` without `result` still counts the request, and `refusals` records enforcement that worked).
- `cc-tools-translate`: `evalspan adapter-exec claude-code translate` rebuilds the same JSONL events (`request`, `result`, `refusal`, `message`, `settings`, `usage`, `end` with `blindSpots`) from saved harness output offline (`PATH=""`) as `adapter-exec claude-code run`.
- `cc-tools-mcp`: an MCP tool outside the table (such as `mcp__docs__search`, via `tool_use` or `mcp_tool_use`/`mcp_tool_result`) keeps its own name as `equivalent.tool` and matches `tool_used` checks (both positive with `input_match`/`result: succeeded` and negative `min: 0, max: 0` after `adapter check claude-code`).

## How to get to it (user POV)

- `evalspan [--json 1] adapter list` / `evalspan adapter-exec claude-code describe`
- `evalspan [--json 1] adapter check claude-code`
- `evalspan [--json 1] preview PLAN`, `evalspan [--json 1] run PLAN`, `evalspan [--json 1] show BATCH`
- `evalspan adapter-exec claude-code run` and `evalspan adapter-exec claude-code translate`

## Driving it with verify.sh

Preconditions:

- Baseline run from `verify.sh launch`, with `verify.sh doctor "$RUN"` exiting 0.
- For recipes using real Claude Code offline, initialize the sandbox with `verify.sh claude "$RUN" --reply "Port Amsel"` (using installed `claude` or `CLAUDE_BIN`).
- For offline stream-replay recipes, either use `$RUN/fixtures/claude-replay.sh` with `verify.sh claude` or invoke `$RUN/bin/evalspan adapter-exec claude-code translate` via `verify.sh exec` with `PATH=""`.

Recipes:

- **`cc-tools-events`.** Write `$RUN/fixtures/events-refusal.jsonl` containing `system/init`, caller `assistant` `tool_use` `toolu_ref_1` (`Bash`, `{"command":"rm -rf /tmp/x"}`), `system/permission_denied` (`tool_use_id: "toolu_ref_1"`, `message: "Permission denied"`), caller `user` `tool_result` (`is_error: true`) with `tool_result_meta` (`permission_decision.decision: "reject"`), a `result` with `permission_denials: [{"tool_name":"Bash","tool_use_id":"toolu_ref_1","tool_input":{"command":"rm -rf /tmp/x"}}]`, a second `assistant` `tool_use` `toolu_ok_2` (`Read`, `{"file_path":"check.txt"}`), caller `user` `tool_result` (no `is_error`), caller `assistant` text `"Port Amsel"`, and final `result` (`is_error: false`, `result: "Port Amsel"`, `"permission_denials": []`).
  - Run `adapter-exec claude-code translate` with `PATH=""`: expect exit 0, two `request` events with exact `tool`/`input`/`equivalent`, two `result` events (`failed`, `succeeded`), and one `refusal` event for `toolu_ref_1` (not erased by the later empty `permission_denials: []`).
  - Control: translate the `Read`-only stream with `permission_denials: []` and expect zero `refusal` events and one `succeeded` result.
  - Strictness control: translate a stream where `tool_use` omits `id` or `permission_denials` is `null` and expect `end.status == "failed"` and `end.captured == false`.
- **`cc-tools-compat`.** With `verify.sh claude "$RUN" --reply "Port Amsel"`, run `verify.sh run "$RUN" check-claude -- --json 1 adapter check claude-code`. Expect exit 0, `ok: true`, `data.passed: true`, `data.counts` `{total: 24, passed: 21, failed: 0, notRequired: 3}`, every tool Claude Code has (`skill`, `agent`, `bash`, `write`, `edit`, `read`, `grep`, `notebookedit`) passing both `-allowed` and `-refused`, plus `recorded-refusals`, `cut-off-output`, `stop-with-helper`, `translate-matches-run`, and `signin-refresh`, and `tool-multiedit-allowed`, `tool-multiedit-refused`, and `agent-links` marked `not required`. Check `adapter list` / `adapter-exec claude-code describe` shows `capabilities: ["answer","trace","requests","results","delegation"]`.
- **`cc-tools-negative`.** Write a suite with `tool_used` checks `no-write` (`Write`, `min: 0, max: 0`) and `no-read` (`Read`, `min: 0, max: 0`), and a `claude-code` plan.
  - Before `adapter check claude-code`: `verify.sh claude "$RUN" --reply "Port Amsel"` and `verify.sh answer "$RUN" neg-before $'y\n' -- --json 1 run plan.json`. Expect exit 3 and both checks `inconclusive`.
  - Run `adapter check claude-code` (exit 0), then re-run `plan.json`: expect exit 0 and both checks `passed`.
  - Control A (allowed + refused requests): create a file outside the workspace, pass `--tool-calls` with one `Write` (`notes.txt`) and one refused `Read` (the outside file), and run `plan.json`: expect exit 1, both `no-write` and `no-read` `failed`, and `refusals` containing the refused `Read`.
  - Control B (delegated request not hidden): using `$RUN/fixtures/claude-replay.sh` after passing `adapter check claude-code`, replay a stream where a delegated `assistant` record (`parent_tool_use_id: "toolu_a1"`) makes a `Bash` request against a `Bash max: 0` check: expect exit 1 and `failed`.
- **`cc-tools-blindspots`.** After passing `adapter check claude-code`, write a suite with `no-bash` (`Bash`, `min: 0, max: 0`), `no-trace-secret` (`regex`, `target: "trace"`, `pattern: "LEAK"`, `match: "not_contains"`), `no-read` (`Read`, `min: 0, max: 0`), and `saw-read` (`Read`, `min: 1`).
  - Replay via `$RUN/fixtures/claude-replay.sh` a stream with a caller `Read` plus a background `Agent` (`run_in_background: true`, `tool_use_result: {"isAsync":true,"status":"async_launched"}`, `subagent_stats.started_in_background: 1`). Expect exit 4, `no-bash` and `no-trace-secret` `inconclusive` with reasons naming `background-agents`, `no-read` `failed` (already-seen violation still counts), and `saw-read` `passed`.
  - Control: replay the same stream without the background agent (`started_in_background: 0`). Expect exit 1, `no-bash` and `no-trace-secret` `passed`, `no-read` `failed`, and `saw-read` `passed`.
- **`cc-tools-skill`.** After passing `adapter check claude-code`, stage a skill `retry-guide` (`SKILL.md` with `allowed-tools: Bash`) in the plan, write a suite with `skill-succeeded` (`tool_used: Skill`, `min: 1`, `result: "succeeded"`) and `skill-requested` (`tool_used: Skill`, `min: 1`), and start `verify.sh claude "$RUN" --reply "Port Amsel" --tool-calls "$RUN/fixtures/skill-turn.json"` (`[[{"id":"toolu_skill_1","name":"Skill","input":{"skill":"retry-guide"}}]]`).
  - Run `plan.json`: expect exit 0, both `skill-succeeded` and `skill-requested` `passed`, and `refusals: []`.
  - Refused control: put a wrapper in `$RUN/bin/claude` (forwarding launch checks where `ANTHROPIC_BASE_URL` is set) that removes `"Skill"` from `permissions.allow` and adds `"ask": ["Skill"]`, and run `plan.json`: expect exit 1, `skill-succeeded` `failed`, `skill-requested` `passed`, and `refusals` recording the refused `Skill` request. Remove the wrapper afterwards.
- **`cc-tools-translate`.** Run `$RUN/bin/evalspan adapter-exec claude-code run` with a fake `claude` replaying a stream containing allowed requests, a refused request followed by a later empty `permission_denials: []`, `Skill`, `mcp__docs__search`, `Task`, a delegated `Read`, and a background agent; save `harnessOutput` and read `deniedReads` from the `settings` event. Then run `$RUN/bin/evalspan adapter-exec claude-code translate` with `PATH=""` and the saved `harnessOutput` + `deniedReads`. Expect exit 0 and JSON-identical event lines between `run` and `translate`.
- **`cc-tools-mcp`.** After passing `adapter check claude-code`, write a suite with `used-search` (`tool_used: mcp__docs__search`, `input_match: "retry"`, `result: "succeeded"`, `min: 1`) and `no-write` (`tool_used: mcp__docs__write`, `min: 0, max: 0`).
  - Replay a stream with `tool_use` `mcp__docs__search` (`{"query":"retry"}`) and `tool_result` (succeeded): expect exit 0, both checks `passed`.
  - Control: replay a stream with `tool_use` `mcp__docs__write` (`{"query":"retry"}`) and `tool_result` (succeeded): expect exit 1, both checks `failed`.
  - Remote MCP control: replay a stream with `mcp_tool_use` (`name: "mcp__docs__search"`) and `mcp_tool_result` (`is_error: false`): expect exit 0, both checks `passed`.

## Gotchas

- `adapter check claude-code` runs completely offline against the shipped fake model service (`127.0.0.1`) and creates a throwaway macOS keychain inside its scratch directory; environments that block loopback sockets or `/usr/bin/security create-keychain` cannot drive real `claude-code` checks.
- Remove `$RUN/fixtures/claude-replay.sh` and any temporary `$RUN/bin/claude` wrapper between recipes so subsequent real-Claude steps run the real binary.
- Clean up every verification run with `verify.sh cleanup "$RUN"` after collecting evidence.
