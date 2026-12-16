# Which checks depend on seeing every request?

Evidence for [Which evidence capabilities exist, and which checks does each unlock?](https://github.com/ivanhxlabs/evalspan/issues/90). A decision-only experiment, not product code. It ran no harness, judge or provider.

## Counts from the reference suite

[`count.mjs`](count.mjs) reads the maintainer's private suite at `5ea31ae2a38302265f05c8f75f617f1165e5e6c1` and prints aggregates only: `node count.mjs <suite-repo> <revision>` (the suite's own `yaml` package must be installed).

| What the check needs | Checks | Cases (of 257) |
|---|---:|---:|
| Claims something never happened: `tool_used` with `max: 0`, or `not_contains` on the trace | 143 | 86 |
| Full coverage to pass: the row above, plus any `max`, `tool_order` and exact counts on the trace | 174 | 99 |
| Full coverage to fail: a required request, order or trace pattern that was not seen | 408 | 217 |
| Full coverage for either outcome | 551 | 230 |

131 cases start with `/name`. None of them requires a `Skill` request for the skill the prompt already invoked. Two require that there is none.

## What the saved live trials show

Structure only (event types, IDs and counts) from the three trials in [Can one real skill case run on a signed-in Pi, Codex CLI and Claude Code?](https://github.com/ivanhxlabs/evalspan/issues/84#issuecomment-7769173499). The raw events stay private.

| | Claude Code 2.1.347 | Pi 1.10.0 | Codex CLI 0.177.4 |
|---|---|---|---|
| Tool requests | 25 | 28 | 29 (20 commands, 9 file changes) |
| With a linked result | 25 | 28 | 29 |
| Results marked as errors | 1 | 5 | 3 |
| Cross-check | none | the 28 tool calls in assistant messages match the 28 executions | the saved session file holds the same 20 commands and 9 file changes |

No trial delegated or had a request refused, so none of this shows what happens to either.

## What Codex CLI leaves out of `exec --json`

Read from the public source at tag `rust-v0.177.4`, not run:

- **Some requests have no event.** [The event mapping](https://github.com/openai/codex/blob/rust-v0.177.4/codex-rs/exec/src/event_processor_with_jsonl_output.rs) covers messages, reasoning, commands, file changes, MCP calls, web searches and some delegation calls, then drops everything else. Dropped items include image views, sleeps, and messages or follow-ups sent to another agent.
- **A command refused under approval policy `never` returns before it starts.** [The check](https://github.com/openai/codex/blob/rust-v0.177.4/codex-rs/core/src/tools/handlers/unified_exec/preparation.rs#L304-L312) answers the model directly. This agrees with the [offline Linux run](https://github.com/ivanhxlabs/evalspan/issues/61#issuecomment-7702260374), where completed items did not supply the refusals.
- **Under `on-request`, the approval request reaches `exec`, which rejects it.** [The handler](https://github.com/openai/codex/blob/rust-v0.177.4/codex-rs/exec/src/lib.rs#L2571-L2618) suggests a command item could then appear. Nobody has observed this in `exec --json`.
