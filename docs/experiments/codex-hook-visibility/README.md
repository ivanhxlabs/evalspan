# Can Codex CLI show every request the caller makes?

Evidence for [Can Codex CLI hooks show the requests that exec --json hides?](https://github.com/ivanhxlabs/evalspan/issues/103) Run on 2026-12-16 with Codex CLI 0.177.4 on macOS 27.2 arm64 and Debian 12 arm64. Both systems gave the same verdict on every test.

1. **Hooks: nearly.** `PreToolUse` recorded every request to a real tool, including each refused one. It missed malformed requests and text typed into a running shell, has no exit codes, and can fail without a sign.
2. **Telemetry: yes, for the caller's own tools.** Codex's OpenTelemetry log recorded every request hooks did and the ones they missed, with the input, the exit code or refusal reason, and a running number that exposes lost records.
3. **Two conditions for telemetry.** Turn hooks off, because a request blocked by a hook leaves no telemetry record. Read hosted web searches from `exec --json`, because telemetry doesn't log them as tool results.

## Method

[`watch.py`](watch.py) runs the [earlier lab](../codex-exec-visibility/README.md) unchanged: the real Codex binary, a scripted loopback model, a new home, `CODEX_HOME` and workspace per run, `workspace-write` sandbox on with its network off, and `allow_login_shell=false`. It adds two recorders:

- **Hooks**, supplied with `-c` and trusted for one run by exact hash. The trust bypass flag was never used.
- **Telemetry**, sent to a receiver on loopback:

```
-c 'otel.exporter={otlp-http={endpoint="http://127.0.0.1:PORT/v1/logs",protocol="json"}}'
-c 'otel.metrics_exporter="none"' -c 'otel.trace_exporter="none"' --disable hooks
```

The fake's script says what was requested. The recorders are judged against it. `gpt-6.2-sol` calls tools from JavaScript ("code mode") and `gpt-5.5` calls them directly. These are names sent to the fake; no real model ran. No sign-in, credential or quota was used.

## Requests

[`requests.py`](requests.py) · [macOS](observed/requests-macos.txt) · [Linux](observed/requests-linux.txt). 42 requests in code mode and 22 direct, each under `never` and `on-request`.

| Request | `exec --json` | `PreToolUse` | Telemetry |
|---|---|---|---|
| Command or patch that runs | Some missing | Yes | Yes |
| Refused: leaves the sandbox, `rm -rf`, login shell, Codex rule, patch outside the workspace | Some missing | Yes | Yes |
| Write blocked by the sandbox, or a quick failure that prints "permission denied" | Missing | Yes | Yes |
| Patch that doesn't apply | Missing | Yes | Yes |
| Delegation that fails before a child starts | Missing | Yes | Yes |
| Image view, sleep, time, list agents, message to the user | Missing | Yes | Yes |
| **Malformed arguments** | Missing | **Missing** | Yes |
| **Tool that doesn't exist**, called directly | Missing | **Missing** | Yes |
| **Text typed into a running shell** | Only inside that shell's output | **Missing** | Yes |
| **Hosted web search** | Yes | Not run; documented as not covered | **Missing** |

- The approval setting made no difference to hooks or telemetry.
- In code mode, a script that fails to parse or names a missing tool makes no tool request. Telemetry still records the script and its error.
- Both recorders hold the full command or patch. `PreToolUse` leaves out other arguments, such as `login`. Telemetry keeps them.

## Results

[`results.py`](results.py) · [macOS](observed/results-macos.txt) · [Linux](observed/results-linux.txt)

| Outcome | Hooks | Telemetry |
|---|---|---|
| Ran, exit 0 or another code | `PostToolUse` runs for both, **with no exit code** | Exit code |
| Refused or invalid | `PreToolUse` only | `success: false`, with the reason |
| Still running when Codex stopped waiting | `PreToolUse` only, the same as a refusal | "Process running". The exit code is in the stream |
| Blocked by the sandbox | Looks like any failure | `sandbox_outcome: denied`, **but not reliable** |

**A sandbox block can't be proven from any source.** A script that only printed "permission denied" was also marked `denied`, and a slow blocked write wasn't marked at all.

**Joining:** `tool_use_id` in a hook equals `call_id` in telemetry. The stream uses its own IDs, so it can be matched only by command text and order.

## Broken recorders

[`gaps.py`](gaps.py) · [macOS](observed/gaps-macos.txt) · [Linux](observed/gaps-linux.txt)

**Hooks fail silently.** With a hook that exits 1, is missing, times out, isn't trusted or doesn't match, every command ran, Codex exited 0 and printed nothing. `onFailure="block"` stops the command instead, which changes the trial, and does nothing for an untrusted hook. Recording model requests as well showed the gap in these tests. It can't show one when another tool request was recorded in the same step.

**Telemetry losses were always visible.** The rule that caught them, using only what a live trial would have:

1. `codex.conversation_starts` is present.
2. `tool_result_seq` runs 1, 2, 3… with no hole.
3. The last event is a completed model response.
4. `exec --json` shows `turn.completed`.

| Broken on purpose | Rule |
|---|---|
| Receiver down, hanging or never configured | Caught |
| One batch lost mid-run | Caught by the hole in the sequence |
| Codex stopped with TERM, INT or KILL | Caught |
| 60 quick commands, 1 MB of output | Nothing lost |
| **Another hook blocks a request** | **Missed** in code mode. Codex returns [before it logs](https://github.com/openai/codex/blob/rust-v0.177.4/codex-rs/core/src/tools/registry.rs#L924). With `--disable hooks`, the hook didn't run |

Hooks enforced by an administrator may not be possible to turn off. That wasn't tested.

## Side effects

[`effects.py`](effects.py) · [macOS](observed/effects-macos.txt) · [Linux](observed/effects-linux.txt)

- **What the model received** was the same with hooks, telemetry, both or neither, apart from IDs and times. So were the names of the commands' environment variables.
- **Time:** hooks added about 0.5 to 1 s over 30 commands. Telemetry added nothing measurable. A receiver that never answers delayed the exit by about 5 s.
- **Parallel requests** have no dependable order in any source, with or without recorders. Requests made one after another keep their order.
- **A `~/.zshenv` that exits early** stopped the hooks but not telemetry.
- **The user's own telemetry settings:** an `otlp-http` exporter is overridden. An `otlp-grpc` one makes Codex exit 1 before the run. `--ignore-user-config` fixes that. A project's settings had no effect.

## Limits of telemetry

[`limits.py`](limits.py) · [macOS](observed/limits-macos.txt) · [Linux](observed/limits-linux.txt)

- **Results are cut at 2 KB by default** and marked `output_truncated`. `otel.tool_result.max_bytes` raises that. A 200 KB patch arrived whole.
- **With delegation the rule comes back incomplete.** The child made no tool call here, so this says nothing about a child's requests.
- **It can hold personal data.** By the source, a signed-in run adds the [account ID and email](https://github.com/openai/codex/blob/rust-v0.177.4/codex-rs/otel/src/events/shared.rs#L26) to every event. Prompt text is left out by default.
- **OpenAI documents** [the exporter and the `codex.tool_result` event](https://developers.openai.com/codex/config-advanced#observability-and-telemetry) with duration, success and an output snippet. `arguments`, `call_id` and `tool_result_seq` were observed but aren't in that list, so they can change.

Also seen: `conversation_starts` reports the model **and reasoning effort**, and `codex.skill_invocation` names a skill when its `SKILL.md` is read. `tool_result` carries an `agent_name`, `/root` for the caller.

## Not tested

A live model or sign-in, Linux x86_64, other Codex versions, MCP servers, a delegated agent's tool calls, managed hooks and context compaction. The macOS run has no outer containment, because an outer sandbox breaks Codex's own.

## Reproduce

```bash
docker build -t evalspan-codex-0.177.4 ../codex-exec-visibility
mkdir observed-new && CODEX_BIN=<path to codex 0.177.4> bash all.sh "$PWD/observed-new"
```
