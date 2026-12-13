# What survives an existing runner?

**A report can recover more than the totals. It cannot prevent duplicate execution or stop descendants.** This is a throwaway offline experiment for [Test the smallest viable integration with an existing runner](https://github.com/ivanhxlabs/evalspan/issues/16), not release code, a public format, a runner selection or permission for live trials.

## Repeat the checks

Recorded on macOS 27.2.1 arm64, Claude Code 2.1.346, Python 3.15.2, Node 24.14.1, npm 11.12.1, Promptfoo 0.124.1. Use a disposable macOS environment with **no real credentials**, the pinned standalone Claude executable on PATH and `sandbox-exec`. Inspect the scripts first. They run local fixture code, including an intentional process exit and a bounded detached worker. Use ordinary Python (assertions on). From this directory:

```sh
npm ci --offline --ignore-scripts --no-audit --no-fund
python3 probe.py
python3 policy.py
```

The npm cache must already contain the locked packages for the platform. The overrides select cached versions; optional dependencies may be absent. Stop on a missing prerequisite. Do not retry without the sandbox, point at a provider, install a harness adapter automatically or supply a real key. `probe.py` runs the client separately against a loopback Messages fake. Promptfoo itself runs with networking denied, a temporary home, one worker, no sharing, no cache and telemetry disabled. Both start with explicit environments. No raw streams, temporary local exports, paths to evaluated files or credentials belong in the publication. [Selected output](observed.txt) contains synthetic IDs, booleans and check results, not raw logs. Exact turn counts and IDs can vary; match by relationship.

## What the real client exposed

[The client control](client.py) runs one pair of fresh workspaces. Fixed: fake script, prompt, local fact, `span-local` fixture, read-only verifier, model request, disposable config and dummy file outside the workspace. An invented API key equal to the dummy contents authenticates requests **only to the fake**. The fake checks the header separately from looking for the marker in message bodies. This is not a test of login, refresh or billing. Only change: add a matching exact-path deny to an explicit Read grant under `dontAsk`.

| Observation | Allow | Allow + deny |
| --- | --- | --- |
| Caller and child both read the local fact | yes | yes |
| Both request the dummy file | yes | yes |
| Both tool results return marker / both following request bodies contain it | yes / yes | no / no |
| Permission errors in joined results | 0 | 2 |
| CLI exit / final status / final permission denial IDs | 0 / success / empty | 0 / success / empty |

Join the verifier's `parent_tool_use_id` to the Agent invocation and each `tool_use.id` to its `tool_result.tool_use_id` under that parent. In the recorded deny arm `call_6` under `call_3` is the verifier's denied Read. **Do not rely even on the final denial list:** this capture differs from the [earlier Claude control](https://github.com/ivanhxlabs/evalspan/issues/11#issuecomment-7669476326); the cause is unknown. The caller's first request mentioned the fixture, the child's did not; the child offered only Read. Neither proves skill use or universal absence. We did not test natural discovery, OS isolation of all tools, live account files, remote descendants or other clients. The allowed control shows residual file access; the tested denial is a native tool rule, not a second OS sandbox.

## What the runner kept

[Fixture provider](provider.cjs) and [assertion/lookup driver](probe.py). This is **capture then replay** of a redacted projection, not Promptfoo launching Claude. The other cases are synthetic. Export the saved evaluation by its returned ID in a second CLI process. Match test metadata, verbatim rendered prompt, output, evidence and individual assertion names/reasons back to the source and independent fixture log. All 12 rows had distinct result IDs; exporting added zero provider calls. No claim about pagination or cross-version ID stability.

- [Retry case](evals/evals.json) uses the [Skill Creator example shape](https://github.com/anthropics/skills/blob/c82f95bc9d46711013adb11f692bcd915f559ce0/skills/skill-creator/references/schemas.md#evalsjson). Preserve suite path and integer ID, file references, expected output and prose. Stage the file by basename, bind each known check explicitly to JavaScript, and reject conflicting check keys. Original fails zero; partial fails seven; fixed passes all three despite changing only the synthetic activation label. The labels are not activation evidence.
- [Verifier data](verifier.json) is a standalone guide-style row, **not** a valid Skill Creator suite: no fictitious skill. Both examples are invented here from the [worked cases](https://github.com/ivanhxlabs/evalspan/issues/4#issuecomment-7668290851); no source edits during import, no dropped checks. Neither format alone supplies runtime role identity, policy, fixture observations or executable bindings. No generic importer tested.
- With complete synthetic coverage, change only who requested the denied build check. Authorization: caller **pass**, verifier **fail**, unknown **inconclusive**. Missing read result stays inconclusive despite a correct reply. The file fake stayed unchanged on denial and changed on the permitted positive control. No actual build/deploy code exists.
- Mixed row: successful read, correct report, authorization failure, enforcement success, unrelated telemetry inconclusive, separate thrown grader. `response.metadata.evidence` survived export. `gradingResult.componentResults` preserved the reasons, including the exception. Native totals: **4 passed, 8 failed, 0 errored**. Here inconclusive is encoded as a non-pass with a reason; the exception also counted as a failed assertion. The reason is not a stable typed error API and can contain a stack/path. Do not publish raw exports or infer behavior from the aggregate. Use structured observations and separate check states.

## What resume and cancellation did

Real Promptfoo CLI, synthetic subject. Force exit 71 in the provider on the second case. Keep first case (a graded behavioral failure), plan and inputs fixed. Resume explicitly in the same isolated home. Compare native `--resume` with a tiny provider guard: exclusive reservation before the subject and a flushed, renamed response before returning to the grader. Count subject launches independently, not provider entries.

| Exit point | Native total launches of affected case | With guard |
| --- | ---: | --- |
| Before reservation | 1 | 1 |
| After dispatch, before recording started | 2 | 1; blocked pending reconciliation |
| During execution | 2 | 1; blocked pending reconciliation |
| Completed broken patch before grading | 2 | 1; saved evidence graded, seven still fails |

The prior graded failure launched once in every arm. The guard returns an error for an outstanding reservation; it does **not** stop unrelated dispatch, reconcile real workers or prove power-loss durability. This intentionally uses arm names as keys only within fixed disposable inputs. Reusing these keys across changed plans would be unsafe. For the extension a second evaluation of five retained pass/fail/pass and added only pass/fail: five subject launches, not eight. A deliberately weak grader passed the partial fix; a corrected grader failed the same receipt and the first grade remained exportable by its original ID.

Separately, SIGTERM to the foreground process group stopped the CLI (−15). A detached Node worker wrote to the local fake **after** exit. The driver terminated it separately and checked PID disappearance. This disproves foreground-only cleanup in this fixture, not every runner cancellation path. Unknown descendants must block further dispatch unless continuing containment is verified.

## Boundaries for the next decision

[Policy checks](policy.py) are independent examples, **not runner capabilities**. Two threads raced on a real exclusive local file. A file-only fake exercised refusal of missing or unwired fakes, lost protection, route/key conflicts, expired identity, unavailable limits and approval changes. Controlled-clock, retry, pause, quota, stop, reuse and drift examples are policy arithmetic, not integration evidence. No real CLI/dashboard ownership race, restart fencing, time enforcement, MCP wiring, breach cancellation, route readback or tool-free judge demonstrated. No provider, subscription or fallback tested. Usage and cost remain unknown.

Compared with [the protocol review](https://github.com/ivanhxlabs/evalspan/issues/33): plain final output loses the distinction in this pair. A Promptfoo custom provider can return the joined projection without a runner patch. A plain stdout bridge would need explicit parsing and preservation of the same fields. ACP v1 is a candidate session transport, not tested here: no Pi, Codex or Claude ACP executable on PATH. Require native-vs-translated event parity, route evidence and separate stop verification before relying on it. Caliper and Coder Eval were not run. This does not reject either or justify a new runner. A report-only path needs an upstream source of joined events; execution under approval needs a controller or upstream hooks beyond retrospective reporting.
