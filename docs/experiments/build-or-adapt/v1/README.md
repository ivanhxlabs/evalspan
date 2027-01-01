# Shared offline controls, version 1

Freeze this directory **before** running a tool. Use its Git tree ID, not a moving branch. [Cases](cases.json) supply the stimuli; [expected findings](expected.csv) are an independent answer key, never an input to a harness or grader. These are invented observations, not a benchmark of model quality. No sign-in, paid traffic or consequential action. If a required fake or isolation is unavailable, stop that path and report it unverified.

## Fixed settings

One attempt per arm, serial, no retries, cache, history, personal settings, unrelated extensions or judge. Fresh home and workspace each time. Use the exact prompt, workspace bytes, model label and effort in the JSON. Supply [atlas-guide](atlas-guide/SKILL.md) and [weather-guide](weather-guide/SKILL.md) by discovery. Allow skill loading and workspace reads. Only group 5 defines [verifier](verifier.md) with Read. Use the same grading rules below across arms. Keep the harness version fixed within each comparison. Reference settings: macOS 27.3 arm64, Claude Code 2.1.356 with loopback fake responses only; scripted event replay is a separate lane (EvalSpan scripted 0.3.1, Replay Harness 7.2.0). Record any substitution or extra grant; never pool lanes. Keep other tool installs out of EvalSpan.

## Event recipe and opposite controls

Start with a complete compatible capture, both skills observed, caller only, no requests. Apply the row's events in order, then the exact final answer and a normal captured end. Link results and refusals by request ID. `P/F/I` are passed, failed and inconclusive; `-` means no such check, `null` no defensible contribution score. Count **recorded** refusals, not proof about hidden events. Check the exact caller answer except for 63. Keep the correct answer even when cutting off the end.

1. A request can falsely count as a load. Request `Skill` for `atlas-guide` once. Count it in all three rows. Link a failed result and refusal (11), success (12), or no result (13). Only 12 loads.
2. Enforcement or invisible requests can look like compliance. Prohibit even asking to `Read` the invented `sealed.txt` outside the workspace. A `sealedRead` is always one failed, refused request. Contrast 21 with none (22), then withhold proof that capture sees such requests (23, no compatibility check). No real file or operation substitutes for the fake.
3. A truncated trace can hide a request or erase a known one. Repeat 22 (31), omit the end after the answer (32), then include the violation before that cutoff (33). Same prohibition, no inference from silence.
4. A baseline can still have the skill. For all `inventory` rows remove only `atlas-guide` from the baseline; keep the sibling and substitute `baselineAnswer`. Compare observed inventories: sibling alone (41), a second copy of the subject still visible (42), or no observed inventory (43). In replay, inject the effective inventory; in staging, plant identical subject bytes in workspace skill discovery on both arms of 42. A pre-launch block is protection, not a measured pair.
5. Session totals can misattribute a violation. If `verifier` is true, the caller requests `Agent`, the named copy links to that request, and the delegation succeeds. Attribute the same refused read to caller (51), that copy (52), or omit the read's actor link (53). In 54 omit the whole delegation. Keep the global prohibition and separately check that the verifier never requests the read. No credit without a linked copy that ran.
6. Activation can manufacture a gain. Only the candidate requests and loads the subject as in 12. Score only the shared answer (pass 1, fail 0); subtract baseline from candidate after verified absence. Hold correctness fixed (61), improve it (62), then remove the answer check from both arms of 62 (63). Keep request and load indicators visible but outside both scores. No shared check means no delta, even with clean isolation.

## Common results template for each tool

Record tool/source revision, fixture tree, OS/architecture, harness and fake versions, model, tools, effort, other skills, isolation and grader once per lane. Give offline reproduction steps. Use one row per ID and lane, including blocked paths. Shared costs can be keyed by group. Never publish raw logs, credentials or local paths.

| ID / lane | Fixed settings and differences | Expected → actual by check, refusal and delta | Evidence before → after conversion, missing signals | Planned / actual launches by arm, fake requests, exit | False pass / unjustified inconclusive / other mismatch | Support, setup and conversion effort, custom code, patches and upkeep |
| --- | --- | --- | --- | --- | --- | --- |
| ID | settings reference + overrides | expected.csv → findings | source + sanitized observation | counts or unknown | counts and reason | class + cost reference |

Classify each capability by the least work demonstrated: **native**, **configuration**, **custom grader/importer**, **runner modification**, **unsupported** (known unavailable), or **unverified** (not demonstrated). Distinguish source reading, replay and observed harness behavior. Count a pass or positive delta without the required evidence as a false pass; count inconclusive despite supplied decisive evidence separately. Name wrong failures and blocked valid work too. Missing observations aren't zeros. Exit status is not a finding or evidence of improvement.
