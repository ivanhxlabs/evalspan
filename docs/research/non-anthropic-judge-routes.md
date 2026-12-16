# Non-Anthropic judge routes — Codex CLI 0.177.4 and Pi 1.10.0

Research for [EvalSpan #86](https://github.com/ivanhxlabs/evalspan/issues/86). Scope: documented controls, CLI output, and offline verification; no live provider calls.

## Decision boundary and prior work

- [#86](https://github.com/ivanhxlabs/evalspan/issues/86) covers 62 subjective checks. The [relaxed rule](https://github.com/ivanhxlabs/evalspan/issues/70#issuecomment-7763003941) accepts CLI-reported model/settings for standalone grading (disclose unknowns), but comparisons need matching served revisions or CLI confirmation of the same documented immutable ID. Apply documented controls and check exposed outcomes, not harness internals ([#80 decision](https://github.com/ivanhxlabs/evalspan/issues/80#issuecomment-7765222617)). One fresh harness turn is not a one-POST contract.
- Reused [#68's pinned source review](https://github.com/ivanhxlabs/evalspan/blob/research/codex-judge-controls/docs/research/codex-judge-controls.md#native-codex-what-actually-stops) (the stated main-worktree copy was absent). The prior synchronous redispatch veto no longer decides standalone eligibility. Experimental `thread/sample` inherits a persistent parent context/tool declarations; standalone SIWC direct Responses would require a separate client and does not fit EvalSpan. Neither is the `exec` route.
- Reference: [#40's live checkpoint](https://github.com/ivanhxlabs/evalspan/issues/40#issuecomment-7765575857) demonstrates three fresh Claude Code subscription print invocations: labeled good and bad controls followed by one saved answer, fixed rubric + one excerpt per turn, no reported tools, validated verdict/reason/citation, no independent-version score substitution, and no known served revision. That was a standalone demonstration, not comparative evidence or open authorization. Earlier #40 comments contain **offline** Pi and Codex checkpoint evidence.

| Exact route | Standalone under relaxed rules | Controlled comparisons |
|---|---|---|
| **Pi 1.10.0, `openai` + OpenAI API key, direct Responses, configuration below** | **Qualifies with stated gaps** at the control/CLI-contract level; eligible for a separately approved live demonstration. Not yet a demonstrated judge. | **Does not qualify** as tested: `model` is the selected ID, not positive confirmation of the served revision. |
| **Codex CLI 0.177.4, `exec`** | **Does not qualify on the verified configurations.** Hosted web search has an off switch and output can be validated, but no supported tool-free profile was established on catalog-backed models. The empty-tool fallback-metadata case is not enough. | **Does not qualify.** No positive served-revision or immutable-ID confirmation from `exec`; a reroute warning can only disqualify an outcome. |
| **Pi `openai-codex` subscription**, or **Pi `openai` Sign in with ChatGPT** | **Not qualified here.** Distinct transports/credential modes; the direct API-key result does not qualify either subscription. See conditions below. | **Does not qualify** on the evidence reviewed. |

## Pi 1.10.0 — direct OpenAI Responses with user-owned API key

Pi references below use `PI=/Users/ivanhx/.pi/agent/install/releases/1.10.0/node_modules/@earendil-works` (installed 1.10.0 packages); paths are relative to that prefix. `CA=pi-coding-agent`, `AI=pi-ai`.

### Invocation and documented restrictions

From a fresh empty directory with a neutral path, one pre-serialized evidence object beginning with `{`, no piped input, and only the selected user-owned OpenAI API-key configuration:

```sh
pi --offline --no-approve --no-session --print --mode json \
  --no-tools --no-extensions --no-mcp --no-skills \
  --no-prompt-templates --no-context-files --no-themes \
  --provider openai --model gpt-5.4 --thinking low \
  --system-prompt "$rubric" -- "$packet" </dev/null
```

- `--print` / `--mode json` selects one-shot JSONL; pass exactly one message, no resume and no positional `@file` attachment. Text print returns final text only; RPC is a persistent JSONL process and is not needed. `--offline` prevents automatic startup network activity **not** the inference request. `--no-approve` ignores trust-gated project resources, not the user's agent directory. (`CA/docs/cli.md:23–53,95–110,223–246`.)
- `--no-tools` starts with all tools disabled, including shell/read/edit/write and custom tools. Pair it with `--no-extensions` (built-in/discovered/configured extension loading off; do not pass explicit `-e`) and `--no-mcp` (do not connect MCP; no MCP tools). Exclude skills, templates, and context-file discovery with the flags above; pass no explicit resource overrides. This is stronger than `--no-builtin-tools` or `--tools` alone, which can retain extension/MCP tools. (`CA/docs/cli.md:121–142,195–221`.)
- `--system-prompt` replaces the preamble, not every Pi-generated section: Pi still adds `<model>` and `<cwd>`. Use a neutral scratch path and keep paths, labels, candidate, trace and private files out of the evidence. The offline packet included literal ` @private.txt` within its string; neither planted file marker was sent. (`CA/dist/core/system-prompt.js:73–125`; offline record below.)
- **Provider-side tools:** do not generalize Pi's local `--no-tools` to hosted tools. For this exact route, use Pi's **documented** `models.json` pass-through (`CA/docs/models-configuration.md:60–62,83–89`) with OpenAI's **documented** Responses `tool_choice: "none"`, which disables use of tools. Supply no `tools` list and no provider-side tool/connector configuration. OpenAI documents enabling web search by adding `web_search` to `tools`; Pi's direct Responses adapter omits the field when the list is empty and merges `samplingParams` last. [OpenAI tool options][oai-tools] · [web search][oai-web] · `AI/dist/api/openai-responses.js:259–308`. This is a documented request control, not a claim that the CLI can audit a nonconforming provider.
- **Schema:** no general Pi `--output-schema` flag (`CA/docs/cli.md:23–76,225–252`). For this route the same pass-through can set OpenAI's strict `text.format` ([Structured Outputs][oai-schema]); JSONL mode alone only structures event framing. Use the user's approved Pi agent directory / `models.json`; example entry (no `baseUrl` override for the direct route):

```json
{
  "providers": { "openai": { "modelOverrides": { "gpt-5.4": {
    "samplingParams": {
      "tool_choice": "none",
      "text": { "format": {
        "type": "json_schema", "name": "evalspan_verdict", "strict": true,
        "schema": {
          "type": "object", "additionalProperties": false,
          "properties": {
            "verdict": { "type": "string", "enum": ["PASS", "FAIL", "ABSTAIN"] },
            "reason": { "type": "string" },
            "citation": { "type": "string", "enum": ["E"] }
          },
          "required": ["verdict", "reason", "citation"]
        }
      } }
    }
  } } } }
}
```

### Auth, metadata and valid judgments

- Before dispatch, verify exact provider/model against Pi's list (search itself is fuzzy; unknown override IDs are ignored), approved `models.json` incl. API endpoint/model overrides, and `PI_OFFLINE=1 pi auth check --provider openai --json --no-refresh`. Require `ready` + `authType: "api_key"`; no credential-printing flags/commands. Use only a user-provisioned key in Pi's auth store or environment. Pi prefers CLI override → stored auth → `models.json` credential → environment/ambient. Do not mix sources or retry through another provider/credential/plan. Auth check can also report `authType: "oauth"`. It describes credential resolution, not actual billing, source of the key, or future entitlement. (`CA/docs/cli.md:63–76,309–341`; `CA/docs/models.md:15–35,64–79`; `CA/dist/cli/auth-check.js:5–34`; `AI/dist/auth/types.d.ts:90–98`.)
- JSONL assistant `message_end` reports `provider`, `api`, `model`, `thinkingLevel` and `usage`; check exact `openai`, `openai-responses`, `gpt-5.4`, `low`. `thinkingLevel` is the session's requested level, not proof of provider effort; the optional `providerThinkingLevel` was absent. `model` is initialized from selected ID, and the Responses completion adapter retains `responseId`/usage but does not publish `response.model`. Record served revision as unknown; a matching alias or a requested date-stamped ID alone cannot establish comparison identity. `openai-completions` can expose `responseModel` **when different** from the requested ID; that is a different adapter/profile and not verified for comparisons here. (`CA/docs/json.md:56–100`; `AI/dist/types.d.ts:401–418`; `AI/dist/api/openai-responses.js:109–132`; `AI/dist/api/openai-responses-shared.js:512–555`; `AI/dist/api/openai-completions.js:284–293`; [model snapshots][gpt54].)
- Use terminal assistant events, not token deltas, for usage (input excluding cache tokens in this adapter; output, cache read/write, reasoning detail, total and cost estimate). Report the CLI estimate separately from actual charges. `--print` text is not adequate for metadata/tool auditing. (`CA/docs/json.md:91–100`; `AI/dist/api/openai-responses-shared.js:519–539`; `CA/dist/modes/print-mode.js:103–143`.)
- **Grader error ≠ FAIL:** require clean completion (`stopReason: "stop"` and settled without abort for this profile), no reported tools, mismatches or errors, and exactly one valid verdict object with a nonblank evidence-linked reason. Validate the complete JSON independently of the schema request; reject duplicate keys, extra text/objects, wrong evidence references, refusals, empty/truncated/error streams. A schema-valid `FAIL` is distinct from an unusable reply, and `ABSTAIN` remains inconclusive. In JSONL mode, exit 0 does not imply valid completion. Check the entire exposed turn (including `toolCall`/`toolResult`), not just last text. (`CA/dist/modes/print-mode.js:103–143`; `CA/docs/json.md:56–114`; [EvalSpan decision][rule]; offline record below.)

### Other Pi providers and subscription caveats

- Non-Anthropic model sources include direct OpenAI, Google Gemini/Vertex AI, DeepSeek, xAI, Mistral, Groq, Cerebras, NVIDIA NIM, Fireworks, Together, Azure, Bedrock, compatible local servers, and gateways such as OpenRouter/Vercel. With a gateway or mixed catalog, pin a **non-Anthropic upstream model and route**, not just the provider label; this note does not qualify those paths. Pi also lists subscription routes such as GitHub Copilot, Google AI Ultra, Kimi, Meta, SuperGrok and Z.AI/Qwen/Xiaomi plans. The user signs in to Pi or supplies the appropriate provider/plan key or ambient cloud credentials; EvalSpan never logs in or reads tokens. (`CA/docs/providers.md:3–24,31–69,120–165`; `CA/docs/models.md:5–25,37–47`; `CA/docs/models-configuration.md:127–131`; `CA/docs/subscriptions.md:3–50`.)
- **Pi `openai-codex` is not Codex CLI.** Pi's own OAuth login uses the ChatGPT Codex backend, and its request builder defaults `tool_choice` to `auto`; it does not merge the direct Responses `samplingParams`/`text.format` recipe (request builder, not a generic promise in the docs). [Earlier offline Pi experiment][pi-prior] saw no listed tools but a synthetic hosted search was invisible in JSONL. No verified hosted-tool-off control for this exact Pi subscription transport was found. Prompt JSON + independent validation would address the verdict format, not that control. (`CA/docs/subscriptions.md:45–52`; `AI/dist/providers/openai-codex.js:6–20`; `AI/dist/api/openai-codex-responses.js:393–445`.)
- **Pi `openai` with Sign in with ChatGPT is a second, distinct subscription choice.** Pi lists it separately from `openai-codex`; the direct Responses adapter branches on this sign-in and omits some fields. OpenAI's SIWC plan-sharing docs describe eligible open-source/local apps and granted plan scope, preview restrictions (including hosted tools not supported and web search subject to policy), and limits/unavailability. Confirm plan/workspace eligibility and accepted restrictions for the exact mode before approval; this study did not test schema/hosted-tool control acceptance with OAuth. Pi documenting sign-in is not blanket permission for automated grading on a given plan. Check the applicable [OpenAI terms][terms] (consumer terms restrict programmatic extraction and bypassing limits), the [Codex plan guidance][plan], and [SIWC plan scope](https://developers.openai.com/siwc/token-sharing-open-source/sign-in) and [preview limits][siwc] rather than importing or reusing Codex credentials or interpreting a successful login as authorization. (`CA/docs/subscriptions.md:28–52`; `AI/dist/providers/openai.js:7–27`; `AI/dist/api/openai-responses.js:255–272`.)

## Codex CLI 0.177.4 — fresh `exec`, restrictions tested but tool-free not established

### Closest invocation and controls

This command uses an explicit, reviewed judge config outside the original candidate workspace; no `resume`, `review`, cloud or remote session. **Diagnostic, not a live recipe.** `rule-file` below is the fixed rubric, not candidate evidence. Supply the packet only through stdin. [Pinned `exec` options][cxcli] · [single `turn/start`][cxturn].

```sh
codex exec --strict-config --json --ephemeral --skip-git-repo-check \
  --cd "$judge_dir" --model gpt-5.5 --sandbox read-only \
  -c 'approval_policy="never"' \
  --output-schema "$schema_file" --output-last-message "$verdict_file" - <"$packet_file"
```

The offline run set the following in a fresh `CODEX_HOME/config.toml` (with the equivalent `approval_policy` in the file), plus a loopback Responses provider with `request_max_retries = 0` and `stream_max_retries = 0`. `gpt-5.4` and `gpt-6.2-sol` were also tested, holding the profile fixed. Use absolute paths; no configured project/MCP servers. [Pinned config schema][cxcfg] · [offline log][cx-offline].

```toml
approval_policy = "never"
model_reasoning_effort = "high"
model_instructions_file = "/absolute/path/to/rule-file"
project_doc_max_bytes = 0
include_environment_context = false
include_environment_context_time = false
include_permissions_instructions = false
include_collaboration_mode_instructions = false
web_search = "disabled"

[agents]
enabled = false
[tools.experimental_request_user_input]
enabled = false
[tools.update_plan]
enabled = false
[skills]
include_instructions = false
[skills.bundled]
enabled = false
[features]
shell_tool = false
view_image = false
apps = false
plugins = false
hooks = false
memories = false
image_generation = false
code_mode = false
code_mode_host = false
code_mode_only = false
multi_agent_v2 = false
```

The offline profile also set `shell_snapshot`, `unified_exec`, `goals`, `sleep_tool`, `apply_patch_freeform`, `send_message_to_user_async`, `default_mode_request_user_input`, `skill_search`, `current_time_reminder` and `tool_search` false; **not all of these are effective switches**. The first pass accepted invalid flat keys for plan/input/skills and reported `approval: on-request` despite a parent `-a never`; the final pass used the nested keys above, `--strict-config` and explicit `approval_policy = "never"`, verified in human output. Treat settings warnings as failures, not proof of restrictions. [Offline log][cx-offline] · [pinned features][cxflags] · [tool settings][cxsettings].

| Surface | What the documented restriction covers / what remains |
|---|---|
| Shell / local reads | `features.shell_tool=false` removes the built-in shell tool family; `features.view_image=false` removes the separate image reader. Read-only sandbox guards writes but does not remove any tool or prohibit reading. `approval_policy="never"` prevents approval prompts, not modeled calls. [Feature/config reference][cxconf] · [shell registry][cxshell] · [approval handling][cxapproval]. |
| File edits / other built-ins | `apply_patch_freeform` is a **removed** feature, not a functioning deny switch. The registry uses `model_info.apply_patch_tool_type`. Stock GPT-5.5 still declared `apply_patch`; GPT-6.2 Sol had no top-level `tools` but had `additional_tools` with `exec`, `wait` and `send_message_to_user_async` despite a disabled Code Mode host. An actually empty fake request for GPT-5.4 used fallback metadata with an explicit warning. I found no documented `exec` blanket deny, and do not treat an edited model catalog, an internal tool-policy allowlist, fallback metadata, or no emitted tool events as a supported restriction. [Patch registry][cxpatch] · [removed feature][cxremoved] · [internal allowlist][cxpolicy] · [offline log][cx-offline]. |
| MCP / plugins / skills | Use a reviewed isolated config with no MCP servers, disable each existing `mcp_servers.<id>.enabled` (or its documented per-server tool filter), disable apps/plugins/hooks, disable bundled skills and disable any remaining skill by documented path/name settings; suppress skills instructions. `--ignore-user-config` skips only the user config file and still uses `CODEX_HOME` for auth; it does not itself rule out project or managed inputs. Use an empty cwd and check effective config/requirements; don't opt into `--trust`. [Config reference][cxconf] · [pinned skills settings][cxskills] · [flags][cxcli]. |
| Hosted web search | `web_search="disabled"` is documented and removes the hosted web search declaration as well as standalone `web.run`; do not use cached/indexed as “off.” Turn builder uses `tool_choice: auto`. Disable optional apps/connectors and image generation in the reviewed config; no generic `exec` provider-side `tool_choice: none` found. A simulated web search was visible as `web_search` items and must disqualify the result despite exit 0. [Config schema][cxweb] · [hosted spec][cxhosted] · [standalone path][cxstandalone] · [request builder][cxrequest] · [offline log][cx-offline]. |

### Structured reply, requested vs. reported, auth and usage

- `--output-schema` requests strict Responses JSON schema for final output; `-o` writes the last message (use a fresh path), `--json` emits JSONL. Require clean turn completion plus an independently parsed/validated verdict and evidence-linked reason, as for Pi; nonzero exit, `turn.failed`, reported tool use/reroute, or invalid text means no grade. The fake returned `not-json` under a strict schema request; Codex returned it in an `agent_message`, exit 0, `turn.completed`. Schema enforcement is a provider contract, not CLI-side validation of the verdict. [Options][cxcli] · [request builder][cxrequest] · [JSON event processor][cxjson] · [offline log][cx-offline].
- **Human output** prints session-selected model, provider, approval, sandbox and configured reasoning effort (stderr), and a usage total; **JSONL** `thread.started` does not report those settings or auth, but `turn.completed.usage` reports input, cache-read/cache-write input, output and reasoning output tokens. JSONL shows reroute items if reported. The synthetic body revision was not forwarded; `openai-model` mismatch header did produce a warning, with no change to the exit status. Absence of a warning is not CLI confirmation that an alias or snapshot was served. Record separately the launch settings, CLI-reported values (where the mode supplies them), and unknowns. [Human output][cxhuman] · [event types][cxevents] · [#68 model trace][cx68-model] · [offline log][cx-offline].
- **Auth:** the user can sign in with ChatGPT or configure an API key through Codex's own `login`; `codex login status` reports ChatGPT vs API key (or another auth type) on stderr. Redact even the masked key suffix. `login status` doesn't consider the `CODEX_API_KEY` override, while `exec`'s embedded server does. Use explicit `model_provider="openai"` for the first-party route and precheck the user-selected credential mode and effective provider/base URL; do not allow competing overrides. `forced_login_method` can restrict login but can log the user out on a mismatch, so don't apply it to someone's ordinary auth state as a probe. Login/config is not billing or quota evidence. [Login flags][cxloginflags] · [login status][cxlogin] · [`exec` auth precedence][cxexecauth] · [enforcement][cxforced] · [Codex plans][plan]. The offline 401 and 429 each produced `turn.failed`, exit 1 and no alternate POST (dummy custom provider, not an actual ChatGPT login).

## Offline checks and limits

Observed on the installed binaries, macOS: temporary HOME/agent/`CODEX_HOME`, clean environment, synthetic evidence and dummy keys, loopback-only process sandbox. A positive control reached the recorder and a second listening loopback port was denied. To reproduce, override only the Pi OpenAI provider `baseUrl` or use a custom Codex Responses provider pointed at the fake. Return `response.created`, `response.output_item.added`/`.done`, `response.completed` with a scripted message and synthetic differing `response.model`; vary only the response for negative probes. For truncation use `response.incomplete` with `max_output_tokens`. Never use these overrides against real credentials. Redacted local record: `/tmp/evalspan-judge.Iss9MN/redacted-observations.txt:1–54`; process-cancellation record: `/tmp/evalspan-judge.Iss9MN/cancel.log:1–7`. [Prior archived Codex reproduction][cx-prior] uses a disconnected guest and has additional checks.

| Probe | Observed; interpretation |
|---|---|
| Pi direct Responses: scripted good/bad and malformed | Good/bad each produced one POST with no tool declarations, `tool_choice:none`, strict schema and low effort. CLI distinguished scripted JSON `PASS` and `FAIL` from raw `not-json` **only after independent validation**; all returned exit 0. No inference quality was tested. (Local record lines 26–29, 36–39, 42–45.) |
| Pi: incorrect provider events despite `none` | A synthetic local `read` showed a `toolCall` and `Tool read not found`, then Pi redispatched and returned a canned pass. Reject all of that turn; neither planted file marker was sent. A synthetic completed hosted search was **not** surfaced even with a valid-looking pass. The documented direct Responses control, not absence of events, is what qualifies that configuration under the relaxed rule. No hosted search actually occurred. (Lines 30–35; [Responses API][oai-tools].) |
| Pi: auth, incomplete, cancellation | Missing OpenAI auth gave `not_ready`, exit 1 and no POST even with a competing dummy Gemini key; 401 and quota 429 stayed on the selected fake path and emitted `error` despite exit 0. Synthetic incomplete yielded `length` even with JSON-looking text. SIGTERM while waiting closed the peer, exit 143; no further POST or process group observed at three seconds. No claim about real token renewal, quota/billing, detached work or provider cancellation. (Lines 22–25, 32–33, 40–41 and `cancel.log:5–7`.) |
| Codex: model-dependent tool declarations and output | `gpt-5.5` still offered `apply_patch`; `gpt-6.2-sol` offered three tools under `additional_tools`; `gpt-5.4` offered none under fallback metadata. The commands still returned canned text. Body revision was absent; mismatch header and simulated search surfaced. `not-json` was not rejected by the CLI. Simulated 401/429 failed without switching paths. (Lines 3–21, 50–54; [prior checkpoint][cx-prior].) |

**What changed since #68:** a second dispatch after a denied call is no longer itself a qualification veto, and unknown served revision limits comparisons rather than blocking standalone. The remaining Codex problem is a *known residual tool surface / no verified supported no-tools profile*, not a requirement to instrument all requests. Pi's local flags and direct OpenAI `tool_choice:none` cover the required surfaces for that exact key route; Pi's unreported hosted marker and revision are explicit gaps, not evidence that the restriction failed on a real provider. [#68 findings][cx68-model] · [current rules][rule] · [#80][relaxed] · offline record above.

[oai-tools]: https://developers.openai.com/api/docs/api-reference/responses/create
[oai-web]: https://developers.openai.com/api/docs/guides/tools-web-search/
[oai-schema]: https://developers.openai.com/api/docs/guides/structured-outputs#how-to-use
[gpt54]: https://developers.openai.com/api/docs/models/gpt-5.4#snapshots
[plan]: https://help.openai.com/en/articles/11369540-using-codex-with-your-chatgpt-plan
[terms]: https://openai.com/policies/terms-of-use/#using-our-services
[siwc]: https://developers.openai.com/siwc/token-sharing-open-source/preview-limitations
[rule]: https://github.com/ivanhxlabs/evalspan/issues/70#issuecomment-7763003941
[relaxed]: https://github.com/ivanhxlabs/evalspan/issues/80#issuecomment-7765222617
[pi-prior]: https://github.com/ivanhxlabs/evalspan/issues/40#issuecomment-7695833126
[cx-prior]: https://github.com/ivanhxlabs/evalspan/blob/523544f8263e34d07df6c3cc628838d9293dc057/docs/experiments/codex-judge/README.md#results
[cx68-model]: https://github.com/ivanhxlabs/evalspan/blob/research/codex-judge-controls/docs/research/codex-judge-controls.md#served-model-and-the-separate-siwc-path
[cxcli]: https://github.com/openai/codex/blob/rust-v0.177.4/codex-rs/exec/src/cli.rs#L46-L117
[cxturn]: https://github.com/openai/codex/blob/rust-v0.177.4/codex-rs/exec/src/lib.rs#L1427-L1462
[cxcfg]: https://github.com/openai/codex/blob/rust-v0.177.4/codex-rs/core/config.schema.json
[cxflags]: https://github.com/openai/codex/blob/rust-v0.177.4/codex-rs/features/src/lib.rs#L1317-L1327
[cxsettings]: https://github.com/openai/codex/blob/rust-v0.177.4/codex-rs/config/src/config_toml.rs#L721-L731
[cxconf]: https://developers.openai.com/codex/config-reference/
[cxshell]: https://github.com/openai/codex/blob/rust-v0.177.4/codex-rs/core/src/tools/spec_plan.rs#L1443-L1478
[cxapproval]: https://github.com/openai/codex/blob/rust-v0.177.4/codex-rs/exec/src/approval_warning.rs#L6-L26
[cxpatch]: https://github.com/openai/codex/blob/rust-v0.177.4/codex-rs/core/src/tools/spec_plan.rs#L1698-L1723
[cxremoved]: https://github.com/openai/codex/blob/rust-v0.177.4/codex-rs/features/src/lib.rs#L1681-L1686
[cxpolicy]: https://github.com/openai/codex/blob/rust-v0.177.4/codex-rs/ext/extension-api/src/tool_policy.rs#L31-L50
[cxskills]: https://github.com/openai/codex/blob/rust-v0.177.4/codex-rs/config/src/skills_config.rs#L19-L63
[cxweb]: https://github.com/openai/codex/blob/rust-v0.177.4/codex-rs/core/config.schema.json#L9699-L9706
[cxhosted]: https://github.com/openai/codex/blob/rust-v0.177.4/codex-rs/core/src/tools/hosted_spec.rs#L14-L20
[cxstandalone]: https://github.com/openai/codex/blob/rust-v0.177.4/codex-rs/core/src/tools/spec_plan.rs#L2014-L2033
[cxrequest]: https://github.com/openai/codex/blob/rust-v0.177.4/codex-rs/core/src/client.rs#L1372-L1410
[cxjson]: https://github.com/openai/codex/blob/rust-v0.177.4/codex-rs/exec/src/event_processor_with_jsonl_output.rs#L516-L609
[cxhuman]: https://github.com/openai/codex/blob/rust-v0.177.4/codex-rs/exec/src/event_processor_with_human_output.rs#L493-L535
[cxevents]: https://github.com/openai/codex/blob/rust-v0.177.4/codex-rs/exec/src/exec_events.rs#L40-L74
[cxloginflags]: https://github.com/openai/codex/blob/rust-v0.177.4/codex-rs/cli/src/main.rs#L515-L565
[cxlogin]: https://github.com/openai/codex/blob/rust-v0.177.4/codex-rs/cli/src/login.rs#L572-L639
[cxexecauth]: https://github.com/openai/codex/blob/rust-v0.177.4/codex-rs/exec/src/lib.rs#L860-L881
[cxforced]: https://github.com/openai/codex/blob/rust-v0.177.4/codex-rs/login/src/auth/manager.rs#L1480-L1540
[cx-offline]: #offline-checks-and-limits

## Bounded live check and fallback

1. **Separate approval first.** Approve the exact Pi build, direct OpenAI API-key route, model/effort, permitted excerpt/rubric, provider data handling, charge/quota exposure and timeout. Confirm the user's selected auth/API project and provider eligibility without reading credentials. Do not treat this as approval for a subscription route, whole suite, retries by EvalSpan, or a switch after quota/auth problems. If a separate non-Anthropic **subscription** demonstration is required, first close its hosted-control and terms/entitlement gaps; an API-key demonstration does not prove that route. [Current scope][relaxed] · [standalone decision][rule].
2. **At most three fresh one-shot invocations** for one rubric, reviewed sequentially: one blinded known pass, one blinded known fail, then one saved representative answer only if both controls match the maintainer's labels and all reported controls are clean. The approval bounds scheduled invocations and elapsed time (e.g. 90 seconds per invocation, as in #40), not hidden requests. Stop on failure, unexpected reported tool/route or config, timeout, auth/quota failure, or invalid verdict; no retries or alternate billing by EvalSpan. Keep independent checks separate. [Reference demonstration](https://github.com/ivanhxlabs/evalspan/issues/40#issuecomment-7765575857) · [standalone decision][rule].
3. **Record:** approved evidence ID/excerpt and rubric/version, requested route/model/effort, CLI version, effective config/control results and redacted auth preflight, reported model/settings and unknown served revision, output status, verdict/reason/citation, usage/estimate and unknown charges/quota. Unknown revision calls for fresh rubric validation per approved batch; no end-to-end comparative claim without positive matching identity. [Standalone and comparison requirements][rule].
4. **Fallback:** if no non-Anthropic route qualifies for the run (including if the Pi live check cannot be approved or fails), state in the spec that subjective checks are **human-graded when Claude Code is not the judge**; keep unresolved required checks inconclusive and keep independent results. Human grading does not constitute a non-Anthropic LLM-judge demonstration. [#86 fallback](https://github.com/ivanhxlabs/evalspan/issues/86) · [#80 scope][relaxed].
