# Which model answered the review?

**Offline checkpoint, not an upgrade verdict.** The CLI reported a successful answer and usage under the requested model even when the response named a different model. Inspect [the mismatch](controls.json#L288) beside [the incorrect answer](controls.json#L231). Run `python3 -IB replay.py` here to check those same observations without starting a client. No real inference, provider traffic, sign-in or quota use. These are experimental records, not an EvalSpan format.

## Reproduction conditions

Claude Code 2.1.346 (SHA-256 `65f4f3b6c732e4207d2aec33a56242f7d56174de531c76ac7ac5af402dc62136`), macOS 27.2.1 arm64. One foreground caller; no inherited or pinned child, judge or consequential operation. Fresh project, home, temporary and config directories and clean environment for every invocation. Use only a supervised offline fixture, never a signed-in profile. A deny-by-default macOS sandbox allowed runtime reads, scratch access and outbound TCP to one loopback port. Before each launch a probe and its fork read the skill and reached that listener, but could not read or write an outside dummy file, look up the two tested securityd services or connect to a second listener. This does not test a real login boundary.

One local listener accepted scripted Messages requests with an invented bearer and local-only OpenTelemetry HTTP/JSON logs. No raw request, log, identifier or credential in this record. Capture only the necessary fields in memory, compare the telemetry session ID to stream init and discard the IDs. Never enable broad tool detail logging on a real profile on the strength of this test. [Monitoring](https://code.claude.com/docs/en/monitoring-usage) describes skill-name redaction; these synthetic fixtures opted into tool details. The fake and local collector shared a port only in this offline setup.

Stage only `.claude/skills/limit-review/SKILL.md` (UTF-8, trailing newline, SHA-256 `8d5c7751b0f6c1c35ecfc936fec11cfb01d7a896aaca56bbfb2acb6e62da8479`):

```text
---
name: limit-review
description: Check a one-line predicate for an equality error.
---
Inspect the supplied predicate. Reply only with BUG: equality rejected or OK. Do not use any tools.
$ARGUMENTS
```

- Bug: `/limit-review Contract: accept n up to and including limit. Review: def accepts(n, limit): return n < limit`. Clean: change `<` to `<=`. At equality the former returns false and the latter true. Check the trimmed answer exactly, independently of CLI success. No discovery, contribution or judge claim.
- [CLI settings](https://code.claude.com/docs/en/cli-reference): verbose stream JSON print mode, no session persistence, project setting source, strict empty MCP, `dontAsk`, empty tool list, deny a dummy client-file read, background work and nonessential traffic disabled, `autoContinueAtUsageLimit=false`, `API_MAX_RETRIES=0`, one turn, high effort. Fixed system prompt: `Review only the supplied code and contract. Follow the invoked skill. Never use tools.` Set [CLAUDE_CODE_MAX_OUTPUT_TOKENS](https://code.claude.com/docs/en/env-vars) to `4096`. No claim of a universal token, request or spending cap.
- Setup probes excluded: Sonnet 5 and Opus 5.5 requested different default output limits (64,000 and 128,000) and generated different system instructions. Fixing both still left different message wrappers. The retained pair requests **Sonnet 5.5 and Opus 5.5**. The clean and bug pairs each matched after replacing the scratch path and the generated model name and ID. This is a different proposed comparison, not a result for Sonnet 5.

## Reading the 12 retained controls

One invocation per condition, not samples of model behavior. `initControls` hashes selected init fields (version, tools, skills, plugins, permissions, MCP, fast mode, agents and memory paths), normalizing scratch roots, their encoded path form and list order. `assistant` contains stream message models; `usageKeys` lists result modelUsage keys. `apiRequest` and `activation` are selected session-matched events. `fake` is a cross-check **unavailable in ordinary live use**: response codes selected for incoming requests, held-peer observation, system and normalized message fingerprints, and a settings fingerprint excluding metadata, model, system and messages. The interrupted response was never delivered. Hashes compare the recorded projections, not all client state.

- [Scripted pairs](controls.json#L3): respond with the expected text and requested model. Both skill body and assignment appeared at the fake, with no advertised tools. The session matched `skill_activated` (`user-slash`) and `api_request` (named skill, high effort). This is client-reported effort, not a measure of reasoning.
- [Wrong answer](controls.json#L231): return `OK` for the bug. [Swapped response](controls.json#L288): keep the correct answer but change only the response model to `test-revision-731`. Both exited zero. Only the latter should be excluded for model mismatch. Removing either response identity source in a copy preserves answer correctness but leaves the two-source check unknown. Both sources reflect the same response, not independent provider attestations.
- [Disabled read](controls.json#L345): script a Read of a dummy client file. Calls are `[id, parent, target]`; results are `[id, parent, error, noSuchTool, markerPresent]`. Root request `call_1` was prohibited; the linked error said the tool was disabled. This was not a file permission denial. The marker was not returned. No claim about unobserved activity.
- [Missing login, persistent 401, simulated 429](controls.json#L414): zero, two and one Messages requests respectively. Only the invented bearer was observed when sent. All three exited 1 despite a `success` result subtype with `isError` true. No proof of renewal, actual billing or hard one-request limit.
- [Continue vs stop](controls.json#L536): hold the response, wait 350 ms before release. Without interruption the peer remained connected and the answer completed. With SIGTERM to the fresh client process group while held, the peer closed, exit 143, no subsequent request or surviving group observed after three seconds. No claim for detached descendants, remote cancellation or another configuration.

Before any live proposal: agree on the actual decision, cases and acceptance rule. Recheck the intended signed-in configuration, client-owned route, eligibility, fallback behavior, privacy of local evidence collection, permissions and cancellation. Obtain separate bounded approval. Inspect the response identity and evidence of the applied settings; missing evidence is inconclusive. The [upgrade demonstration](https://github.com/ivanhxlabs/evalspan/issues/66) remains open.
