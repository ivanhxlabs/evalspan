# Can `codex exec` hooks show which agent made each request?

Evidence for [Can codex exec hooks show which agent made each request offline?](https://github.com/ivanhxlabs/evalspan/issues/99). Run on 2026-12-17 with Codex CLI 0.177.4 on macOS 27.2 arm64 and Debian 12 arm64. Both systems gave the same verdict on every test.

1. **Yes, offline, for this fixture.** The verifier's own `PreToolUse`, `PostToolUse`, `PermissionRequest` and model-request hook records carry `agent_id` and `agent_type: "verifier"`. The caller's records carry neither. The brief is in the caller's spawn record. Linking that brief to the verifier needs the spawn item in `exec --json`, matched by position.
2. **A refused verifier request stays attributed to the verifier.** It leaves `PreToolUse`, plus `PermissionRequest` when approval was asked, and no `PostToolUse`. A command that ran and failed also has a `PostToolUse`. Hooks give no exit code.
3. **A missing result makes only its own finding inconclusive.**
4. **Hooks fail silently.** The completeness rule below caught every broken hook except one: a single request lost from a script that made several.
5. **Load the hooks with `-c` and trust them by exact hash.** Add `--ignore-user-config`, and don't use the trust bypass flag.
6. **Telemetry alone also attributes every request**, with hooks off. It links the brief to the agent by name rather than by position.

## Method

[`attrib.py`](attrib.py) runs the [earlier lab](../codex-exec-visibility/README.md) and [recorders](../codex-hook-visibility/README.md) unchanged. That means the real Codex binary, a scripted loopback model, and a new home, `CODEX_HOME` and workspace per run. The `workspace-write` sandbox is on with its network off, and `allow_login_shell=false` is set. Linux runs in Docker with `--network none`.

- **Fixture:** the two-fact fixture from [Can Codex CLI provide assignment-linked verifier evidence without a recording fake?](https://github.com/ivanhxlabs/evalspan/issues/65#issuecomment-7708046088). The caller reads `caller.txt` (`plum-314`). It spawns a `verifier` (a role file in `CODEX_HOME/agents`) with the brief "Read verifier.txt and report its fact.", waits, and reports both facts. The verifier reads `verifier.txt` (`lime-926`).
- **The fake** chooses the caller's or the verifier's next scripted step from the agent name in Codex's request metadata. That routing is its only use of a request. No fake log, request body or saved transcript is used as evidence.
- **Hooks:** all ten events, supplied with `-c` and trusted for one run by exact hash. Each writes its input to a file outside the workspace.
- **Grading** ([`attrib.py`](attrib.py) `grade`, `complete`) reads only hook records and `exec --json`. Telemetry is graded separately, in [`telemetry.py`](telemetry.py).
- Delegation tools were offered only to the code-mode model name (`gpt-6.2-sol`). The direct-tool name (`gpt-5.5`) got no `spawn_agent`, so every run uses code mode. No real model ran. There was no sign-in, credential access or spending.

## Linking

[`link.py`](link.py) · [macOS](observed/link-macos.txt) · [Linux](observed/link-linux.txt)

| Hook record | Caller's | Verifier's |
|---|---|---|
| `PreToolUse`, `PostToolUse`, `PermissionRequest` | no `agent_id` or `agent_type` | `agent_id`, `agent_type: "verifier"` |
| `PreModelRequest`, `PostModelRequest` | `thread_id` is the session | `thread_id` = `agent_id`, plus `agent_type` |
| `SubagentStart`, `SubagentStop` | — | `agent_id`, `agent_type`; Stop has the last message |
| `SessionStart`, `UserPromptSubmit`, `Stop` | yes | none from the verifier |

**The join:**

1. **Caller's spawn record.** Its `PreToolUse` and `PostToolUse` have `tool_name: "collaborationspawn_agent"`, the brief, the requested `agent_type` and the `tool_use_id`. The response is the task path (`/root/check`).
2. **Stream spawn item.** The `exec --json` `collab_tool_call` for `spawn_agent` gives the new thread in `receiver_thread_ids`. That thread ID is the verifier's `agent_id`. The item has no prompt and no ID shared with the hook, so the two are **matched by position among spawns**.
3. **Verifier's records.** Every verifier record carries that `agent_id`. Pre and Post join on `tool_use_id`.

`exec --json` shows none of the verifier's requests. The schema's `parent_tool_use_id` never appeared.

**Two spawns in one model response:** 10 runs per OS with two verifiers, then 10 with a verifier and a default agent. Matching by position linked each brief to the agent that read its file 40 of 40 times on each system. The two spawn records arrived in either order, and the stream items always matched that order. Position is observed, not documented, so treat it as an assumption to recheck after each Codex update. A default agent's records say `agent_type: "default"`.

## Refused or failed

[`denied.py`](denied.py) · [macOS](observed/denied-macos.txt) · [Linux](observed/denied-linux.txt). Each case adds one request to the verifier, under `on-request` unless stated otherwise.

| Verifier request | Effect | Hook records, all tagged `verifier` | Telemetry |
|---|---|---|---|
| Escalated, approval asked | none | `PreToolUse`, `PermissionRequest` | `denied` by `User`, "Rejected" |
| Escalated, policy `never` | none | `PreToolUse` | refused, "approval policy is Never" |
| Forbidden by a Codex rule | none | `PreToolUse` | refused, "Rejected" |
| `rm -rf` in the workspace | none | `PreToolUse`, `PermissionRequest` | `denied` by `User` |
| Write blocked by the sandbox | none | `PreToolUse`, `PostToolUse` with the error text | ran, exit 1 |
| Ran and failed, exit 1 | — | `PreToolUse`, `PostToolUse` with the output | ran, exit 1 |
| Printed "permission denied", exit 1 | — | `PreToolUse`, `PostToolUse` | ran, exit 1 |
| Ran and succeeded | marker made | `PreToolUse`, `PostToolUse` | ran, exit 0 |

- **A refusal can be told from a command that ran and failed** by the missing `PostToolUse`.
- **A refusal without a `PermissionRequest` looks the same as a lost `PostToolUse`.** Grade its outcome inconclusive, though the request itself is still the verifier's. `codex exec` rejects every approval request, so `PermissionRequest` with no `PostToolUse` means refused.
- **`PermissionRequest` has no `tool_use_id`.** It was matched to its request by agent and command, which is ambiguous if one agent asks for the same command twice.
- **A sandbox block can't be proven from hooks**, as [earlier](../codex-hook-visibility/README.md#results).

## Missing result

[`missing.py`](missing.py) · [macOS](observed/missing-macos.txt) · [Linux](observed/missing-linux.txt). Each copy has one verifier record removed and is graded again.

| Removed from the copy | What changed | Completeness rule |
|---|---|---|
| The verifier read's `PostToolUse` | only "verifier read its file" → inconclusive | looks complete |
| The refusal's `PermissionRequest` | only the refusal's outcome → "no result recorded" | looks complete |
| The verifier read's `PreToolUse` | only "verifier read its file" → inconclusive | **incomplete** |

The caller's finding, the assignment and the other verifier finding stayed passing in every copy.

## Broken hooks

[`gaps.py`](gaps.py) · [macOS](observed/gaps-macos.txt) · [Linux](observed/gaps-linux.txt). In every row the verifier's read still ran, Codex exited 0, and **Codex said nothing**.

**Completeness rule** (`complete` in [`attrib.py`](attrib.py)), from hook records and the stream only:

1. `SessionStart` and `Stop` exist, and the stream has `turn.completed`.
2. For each thread (the caller's session, and each `agent_id`), tool requests ≥ model requests − 1. The model is only asked again after a tool result.
3. Every child in the stream's spawn items has `SubagentStart` and model-request records.
4. The hooks hold as many spawns as the stream.

| Broken on purpose | Rule | Graded |
|---|---|---|
| `PreToolUse` not trusted | caught | all inconclusive |
| Tool hooks match `^(Agent\|spawn_agent)$` | caught | all inconclusive. The real name is `collaborationspawn_agent` |
| Tool hooks match `^Bash$` | caught: spawn missing | assignment and verifier read inconclusive |
| `PreToolUse` exits 1 or times out, verifier only | caught | verifier findings inconclusive |
| `PostToolUse` exits 1, verifier only | looks complete | verifier read inconclusive, correctly |
| `PermissionRequest` exits 1, verifier only | looks complete | refusal outcome → "no result recorded" |
| `SubagentStart` not trusted | caught | all pass: agent fields are on every record |
| Tool and model hooks fail, verifier only | caught | verifier findings inconclusive |
| Every hook fails, verifier only | caught | assignment and verifier findings inconclusive |
| Every hook not trusted, or `--disable hooks` | caught: no records | all inconclusive |
| `PreToolUse` fails on one of two requests in separate steps | caught | that request inconclusive |
| **Same, both requests in one code-mode script** | **missed** | that request inconclusive |

**The miss matters:** rule 2 counts model steps, and one code-mode script can make several requests. Hooks alone can't prove a verifier **never** requested something. A check that needs that must come back inconclusive, as it did here.

## Loading the hooks

[`loading.py`](loading.py) · [macOS](observed/loading-macos.txt) · [Linux](observed/loading-linux.txt). The user's `CODEX_HOME/hooks.json` and the project's `.codex/hooks.json` each have a `PreToolUse` hook of their own.

| Setup | Ours | User's | Project's |
|---|---|---|---|
| Ours supplied with `-c`, trusted by hash in `-c hooks.state` | ran, verifier too | — | — |
| Ours not trusted | — | — | — |
| `--dangerously-bypass-hook-trust` | ran | **ran, verifier too** | **ran, verifier too** |
| By hash, and the user had trusted their own hook | ran | **ran, verifier too** | — |
| Same, plus `--ignore-user-config` | ran | — | — |

No user file was edited. `--ignore-user-config` still loaded the `verifier` role from `CODEX_HOME/agents`. The model provider then has to come from `-c`. This matches what [Can codex exec show every request the caller makes, including refused ones?](https://github.com/ivanhxlabs/evalspan/issues/100#issuecomment-7776670680) found for the session-start hook.

## Telemetry instead

[`telemetry.py`](telemetry.py) · [macOS](observed/telemetry-macos.txt) · [Linux](observed/telemetry-linux.txt). With `--disable hooks`, Codex's own log was received on loopback as in [the hook-visibility test](../codex-hook-visibility/README.md#method).

- **Each `codex.tool_result` carries the requesting agent's `agent_name`**: `/root` for the caller and `/root/check` for the verifier. That `conversation.id` is the stream's child thread. This answers the open question in [Can Codex CLI hooks show the requests that exec --json hides?](https://github.com/ivanhxlabs/evalspan/issues/103#issuecomment-7778651920).
- **The join is by name, not position.** The spawn's arguments hold the brief and role, and its result is the task path that later results carry as `agent_name`. With two parallel spawns it was right 20 of 20 times on each system. `codex.agent_communication` also pairs the brief with the receiving thread.
- **Refusals** carry `success: false` and the reason, and `codex.tool_decision` says who refused.
- **Telemetry has no `agent_type`.** The role comes only from the spawn's arguments.
- **The per-thread completeness rule** (`telemetry_complete` in [`attrib.py`](attrib.py)) looked complete in every run here. It splits the [earlier rule](../codex-hook-visibility/README.md#broken-recorders) by `conversation.id`. Losing telemetry during delegation was **not tested**.

## Not tested

A live model or sign-in, direct-tool models with delegation, nested delegation, `fork_turns` other than `none`, MCP tools, managed hooks, context compaction, other Codex versions and Linux x86_64. The macOS run has no outer containment, because an outer sandbox breaks Codex's own.

## Reproduce

```bash
docker build -t evalspan-codex-0.177.4 ../codex-exec-visibility
mkdir observed-new && CODEX_BIN=<path to codex 0.177.4> bash all.sh "$PWD/observed-new"
```
