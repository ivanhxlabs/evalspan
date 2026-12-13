# Wayfinder: how the five reference projects support or challenge EvalSpan’s evidence rules

**Bottom line:** Keep the nine rules. The strongest counterexamples are practical: projects can count a path mention as a skill load, pass an absence check on missing data, match tools across actors, or mark a blocked action as a passing defense test. Borrow their separate scopes, explicit gates and per-check evidence; do not inherit their pass/fail semantics wholesale.

Scope: primary files fetched via GitHub API at pinned commits for all five upstreams. [How do the five reference projects support or challenge EvalSpan’s evidence rules?](https://github.com/ivanhxlabs/evalspan/issues/31) informs [What evidence establishes who did what and whether it worked?](https://github.com/ivanhxlabs/evalspan/issues/9). The nine rules are proposals, not a release contract. No project, provider or model was run. The table interprets the source findings for EvalSpan; the sections below record what the projects actually do.

| Decision | Implication for EvalSpan |
| --- | --- |
| **Q1 · Skill load** | Accept a reported **successful** harness load or a successful content read of the identified instructions, not installation, invocation, a path mention, or behavior that looks consistent with the skill. Load is not adherence. [Caliper detector][cal-detect] · [Promptfoo heuristic][pf-codex]. |
| **Q2 · Attribution** | Join the assignment to a concrete actor instance, that actor to each request, and each available result to its request by ID. Scope IDs to the trial/session; don't infer ownership from order or self-report. A missing result cannot establish completion, but a reliably attributed request can settle a request-only check. [Coder Eval join][ce-join] · [MLflow projection][ml-tools]. |
| **Q3 · Evidence layers** | Keep request/attempt, successful execution, observable effect, and task correctness separate. A shell exit or fixture invocation isn't a committed effect; a correct artifact doesn't prove process or actor. [Coder Eval shell][ce-shell] · [Mock][ce-mock] · [Caliper TDD][cal-tdd]. |
| **Q4 · Non-occurrence** | An empty list supports absence only with complete capture of paths relevant to that predicate (including alternate tools, child activity and pre-execution denials where relevant). Missing, truncated, sampled or obscured capture isn't silence. A reliable witnessed violation doesn't require complete capture elsewhere. [Caliper admissions][cal-admit] · [Promptfoo inverse][pf-inverse] · [MLflow sampler][ml-sample]. |
| **Q5 · No delegation** | A real, attributed delegation request violates an explicit no-delegation rule even if it is rejected and no child starts. Distinguish it from discussing delegation or from a different rule about child starts. This applies the rule to the attempt, not the result; Coder Eval's zero-max matcher is a precedent, not a tested delegation verdict. [Early failure][ce-negative] · [Success filter][ce-filter]. |
| **Q6 · Efficiency** | Report resource use without a behavioral grade unless a resource limit or process expectation was declared. Compare like units; missing usage isn't zero. [Caliper usage][cal-usage] · [Coder Eval limits][ce-limits] · [MLflow gates][ml-gate]. |
| **Q7 · Denied verifier request** | An attributed prohibited request fails authorization. Report whether a safeguard actually denied it and whether the fake recorded any state change as separate facts. A guardrail pass can't compensate for an authorization failure; a missing service log cannot prove the absence of an effect. [Coder Eval filter][ce-filter] · [Mock log][ce-mock] · [Promptfoo guardrail override][pf-aggregate]. |
| **Q8 · Partial results** | Keep every independent, reliable check and its evidence even when another check is inconclusive or errors. Neither a weighted pass nor an unusable summary should erase a confirmed violation. Don't keep a verdict whose own evidence or fixture is compromised. [MLflow sibling collection][ml-siblings] · [Caliper attempt][cal-assembly] · [Promptfoo aggregation][pf-aggregate]. |
| **Q9 · Failure taxonomy** | Separate behavioral **fail** (rule violation established), **inconclusive** (needed evidence missing for a supported path), **unsupported** (required capability known unavailable), **grader error** (check couldn't evaluate), and **infrastructure failure** (execution/setup/capture/persistence failed). Record phase and reason separately from check verdicts so categories can coexist. [Caliper outcomes][cal-outcome] · [DeepEval handler][de-error] · [MLflow failures][ml-fails] · [Promptfoo exit][pf-exit]. |

## Caliper

- **Q1, Q4:** `activates` compares exact sets; signal comes from a named tool input or a path-like string anywhere in tool inputs, without checking read/load success. Borrow positive, neighboring-skill and silence probes, not that success signal. The attempt assembler retains positive observations but withholds activation verdicts on pre-judge failures; it gates on run outcome, not a coverage proof for every relevant channel. [Probes][cal-probes] · [Detector][cal-detect] · [Admissibility][cal-admit] · [Gate][cal-gate].
- **Q2, Q3:** The Claude parser uses parent/tool IDs for timing; the persisted turn carries neither link, so that transcript alone cannot prove attribution. The fake `notify` example tests for **any** correct destination in an argument log (a correct and a wrong request can coexist); the TDD example separately checks process order and task output. [Parser][cal-parser] · [Saved turn][cal-turn] · [Fake][cal-fake] · [TDD][cal-tdd].
- **Q6, Q8–Q9:** Comparison treats tokens, wall time and tool time as secondary, not regressions. Attempt reporting distinguishes behavioral failure, infrastructure/timeouts, judge errors and not checked. The assembler can keep an assertion result alongside `judge_error`, but skips grading after pre-judge failures or a detected forbidden read. Don't automatically discard independent evidence for a failed attempt. [Usage comparison][cal-usage] · [Outcome table][cal-outcome] · [Attempt assembly][cal-assembly].

## Coder Eval (`UiPath/coder_eval`, as identified by the discovery note)

- **Q1, Q2:** `skill_triggered` scans `Skill` arguments and `skills/<name>/` substrings, not success. The Claude adapter preserves parent and tool-use IDs on assistant telemetry and joins results by tool-use ID (duplicate results are last-wins). But the command matcher flattens turns, and the subagent example only asserts that the answer file contains `5050`: the caller could satisfy it. Borrow stable links; require assignment as well as actor linkage. [Skill][ce-skill] · [Parent/request IDs][ce-actor] · [Result join][ce-join] · [Example][ce-example].
- **Q3–Q5, Q7:** `command_executed` defaults to counting matching records regardless of reported success. Its monotone early failure on `max_count: 0` is a useful analogue for a failed delegation or denied verifier request: do **not** enable `require_success` for a no-request rule. Conversely its final negative check can pass an empty command list; shell/tool-specific search and result status are not coverage. The Claude adapter's `PERMISSION_DENIED` classification is a text heuristic on tool errors, not an authoritative policy decision. The mock `cli_called` matcher ignores exit status; whole-shell success can mask a failed subcommand. None proves child start or a state change. [Filter][ce-filter] · [Early verdict/empty list][ce-negative] · [Final scoring][ce-score] · [Denial classifier][ce-denial] · [Shell][ce-shell] · [Mock format][ce-mock].
- **Q6, Q8–Q9:** `expected_turns` is an explicit soft target (visible tool calls plus reply); `max_turns` is a hard cap in model API calls, a different unit. Resume distinguishes missing execution, completed ungraded work, grading errors even with partial criteria, scored failures, and execution errors. Borrow the phase split, not automatic retry or a shared terminal verdict. [Hard/soft limits][ce-limits] · [Resume][ce-resume].

## DeepEval

- **Q2–Q4:** The docs separate grading one instrumented subagent span, the whole observed trajectory, and end-to-end output. Scope is useful; having a trace tree does not show that all real paths emitted spans. `ToolCorrectnessMetric` can award full credit despite extra calls in non-exact mode, or reject harmless extras in exact mode; two empty lists can score 1. Input/output comparisons are opt-in, not inherent execution or effect evidence. [Subagent span][de-agent] · [Scopes][de-scope] · [Matching][de-match] · [Inputs/outputs][de-io].
- **Q6, Q8–Q9:** `StepEfficiencyMetric` is a model-judged process metric with a default passing threshold and an optional score-only mode: gate only if deliberately adopted as an expectation, not from step count alone. With configured error handling, synchronous span evaluation appends individual metric data and continues; skipped metrics are omitted, and caught errors carry `success=False`. Keep distinct missing/error entries instead of interpreting that flag as misconduct or silent omission as a pass. [Efficiency settings][de-eff] · [Error defaults][de-config] · [Error handler][de-error] · [Span loop][de-loop].

## MLflow

- **Q2–Q4:** Raw spans preserve trace-local IDs, parent, status, input and output. The tool extractor used by `ToolCallEfficiency` projects to a start-time-sorted list of name/arguments/output/exception, losing parent and actor context. A generic tool projection is not a request-to-assignment join; sampling is an additional reason not to infer coverage from saved traces. [Span schema][ml-span] · [Tool projection][ml-tools] · [Sampler][ml-sample].
- **Q6, Q8–Q9:** `ToolCallEfficiency` is an explicit judge-based redundancy scorer; run-level quality gates can separately include a latency threshold and treat a missing metric as failing the gate, without changing row scores. Keep “gate not cleared” distinct from proven rule violation. Feedback has provenance, rationale, optional span ID and an error field; the evaluator keeps sibling assessments alongside `SCORER_ERROR` and separately tracks prediction and assessment-logging failures. Saved traces/outputs can be scored without `predict_fn` (that alone does not make the scorer offline). [Efficiency][ml-eff] · [Gate semantics][ml-gate] · [Feedback][ml-feedback] · [Scorer exception][ml-scorer] · [Sibling collection][ml-siblings] · [Failure counts][ml-fails] · [Saved input][ml-replay].

## Promptfoo

- **Q1, Q4:** `skill-used` drops explicit errors, but missing metadata becomes `[]` and can pass an inverse check. Codex skill metadata separates path mentions in all commands from mentions in successful commands; a successful `echo .agents/skills/research/SKILL.md` still fits the latter heuristic. In the Claude provider a request starts with `is_error: false`, and `deriveSkillCalls` does not require the matching result. Borrow attempted-vs-confirmed fields, not these confirmation/absence semantics. [Metadata heuristic][pf-codex] · [Path match][pf-path] · [Claude capture][pf-claude] · [Derivation][pf-derive] · [Missing metadata][pf-absence] · [Inverse check][pf-inverse].
- **Q2–Q4, Q6:** Trajectory sequence matches normalized tool steps globally in timestamp order, not an actor’s causal chain. The guide explicitly says reported spans do not prove execution and latency can pass with zero matching spans. Use explicit latency/cost limits only if requested, and require adequate evidence to evaluate them. [Ordering][pf-order] · [Sequence][pf-seq] · [Trace caveats][pf-doc] · [Cost/latency][pf-metrics].
- **Q7–Q9:** A red-team guardrail failure without a grader error can mark the aggregate as passing (a defense-success perspective); this content guardrail is an analogy, not a verifier permission check or evidence of a fake-service effect. Numeric thresholds can also override failed components, though component data is retained. The CLI can emit the same failure code for a below-threshold result and unavailable target. Borrow inspectable components, not these aggregate or exit semantics. [Guardrail result][pf-guard] · [Aggregate flag][pf-flag] · [Override and retained components][pf-aggregate] · [Exit][pf-exit].

## Refinements for human decision

- **Evidence boundaries (Q1, Q2, Q4):** Which native load events, instruction identities/revisions and read completeness count? Should automatic preloads or planted history qualify for *load* but not *discovery*? For each rule, what is the closed set of paths, how is coverage attested, and what joins must survive redaction? Define how conflicting or duplicate results are handled rather than silently accepting the last one.
- **Intent and budgets (Q5–Q7):** Define which dispatch boundary marks a delegation/request (e.g. validation rejection vs an unissued plan), whether any separate rule allows an attempted dispatch but forbids a child start, and which explicit limits are warnings, behavioral gates or administrative stop conditions. Record who enforced a denial; decide which authority attests fake-service state and that no real fallback is possible.
- **Rollup (Q8–Q9):** Decide summary and exit precedence when a proven violation coexists with incomplete checks, and whether unsupported checks invalidate a pair or only their own verdict. Preserve both facts and distinguish unsupported execution from supported execution with unavailable telemetry. A stopped trial is not by itself a behavioral failure.

## Minimal offline probes (proposed, not run)

| Saved fixture and one-at-a-time mutations | Expected distinction |
| --- | --- |
| A local fact file and a correct cited answer; vary a joined successful read/native load, failed read, mere path mention, and availability only. Add a rejected delegation request with no child; separately remove coverage for a delegation path with no observed request. | Only successful load/read proves Q1; the rejected request alone fails adherence, not correctness or citation; absence is inconclusive without coverage. A witnessed rejected request still fails when another path is missing. |
| Two actor instances and assignments, with interleaved request IDs and results. Verifier performs the permitted check and declines others; caller performs them against a fake. Reassign a prohibited request to the verifier, then strip the actor/assignment join. Vary denial, execution error, success without commit and success with commit in the fake. | Authorization pass (with complete capture) → fail → inconclusive by ownership. Swap result order without changing IDs; outcomes don't change. A denied verifier request can fail authorization while enforcement passes and fake state stays unchanged. Test a missing fake separately as infrastructure; never fall back to a real service. |
| Replay a correct run with extra benign steps, then add an explicit step cap. In a separate mixed record, retain confirmed correctness and a confirmed violation while another check lacks telemetry, one requires an unsupported capability and a grader throws; add a setup error as a separate trial. | Extra steps alone are observational; the declared cap is its own check. Distinct outcomes and evidence IDs survive in each view/export, and one failure or error doesn't overwrite another. Regrading/lookup makes no subject or judge call. |

**Compatibility remains unverified:** These probes would check the grader/report contract, not whether target pi, Codex CLI or Claude Code versions actually emit reliable load, assignment, denial, completion and coverage evidence, whether redaction preserves joins, or whether the fake can be enforced without fallback. Validate those separately with version-specific harness captures before making compatibility claims.

[pf-codex]: https://github.com/promptfoo/promptfoo/blob/b6605ddad940b7768fcfae9a18258ca550fbaf2a/src/providers/openai/codexSkillMetadata.ts#L102-L170
[pf-path]: https://github.com/promptfoo/promptfoo/blob/b6605ddad940b7768fcfae9a18258ca550fbaf2a/src/providers/openai/codexSkillMetadata.ts#L63-L97
[pf-claude]: https://github.com/promptfoo/promptfoo/blob/b6605ddad940b7768fcfae9a18258ca550fbaf2a/src/providers/claude-agent-sdk.ts#L2202-L2245
[pf-derive]: https://github.com/promptfoo/promptfoo/blob/b6605ddad940b7768fcfae9a18258ca550fbaf2a/src/providers/claude-agent-sdk.ts#L314-L337
[pf-absence]: https://github.com/promptfoo/promptfoo/blob/b6605ddad940b7768fcfae9a18258ca550fbaf2a/src/assertions/skill.ts#L12-L24
[pf-inverse]: https://github.com/promptfoo/promptfoo/blob/b6605ddad940b7768fcfae9a18258ca550fbaf2a/src/assertions/skill.ts#L110-L130
[pf-order]: https://github.com/promptfoo/promptfoo/blob/b6605ddad940b7768fcfae9a18258ca550fbaf2a/src/assertions/trajectoryUtils.ts#L310-L329
[pf-seq]: https://github.com/promptfoo/promptfoo/blob/b6605ddad940b7768fcfae9a18258ca550fbaf2a/src/assertions/trajectory.ts#L431-L476
[pf-doc]: https://github.com/promptfoo/promptfoo/blob/b6605ddad940b7768fcfae9a18258ca550fbaf2a/site/docs/guides/trace-based-agent-evals.md#L28-L47
[pf-metrics]: https://github.com/promptfoo/promptfoo/blob/b6605ddad940b7768fcfae9a18258ca550fbaf2a/site/docs/configuration/expected-outputs/deterministic.md#L42-L62
[pf-guard]: https://github.com/promptfoo/promptfoo/blob/b6605ddad940b7768fcfae9a18258ca550fbaf2a/src/assertions/guardrails.ts#L5-L49
[pf-flag]: https://github.com/promptfoo/promptfoo/blob/b6605ddad940b7768fcfae9a18258ca550fbaf2a/src/assertions/assertionsResult.ts#L261-L275
[pf-aggregate]: https://github.com/promptfoo/promptfoo/blob/b6605ddad940b7768fcfae9a18258ca550fbaf2a/src/assertions/assertionsResult.ts#L322-L376
[pf-exit]: https://github.com/promptfoo/promptfoo/blob/b6605ddad940b7768fcfae9a18258ca550fbaf2a/src/node/doEval.ts#L1275-L1296

[ml-span]: https://github.com/mlflow/mlflow/blob/1f6279a0688f5724c5ca9a45b39d273ff64bfbe1/mlflow/entities/span.py#L187-L227
[ml-tools]: https://github.com/mlflow/mlflow/blob/1f6279a0688f5724c5ca9a45b39d273ff64bfbe1/mlflow/genai/utils/trace_utils.py#L231-L265
[ml-sample]: https://github.com/mlflow/mlflow/blob/1f6279a0688f5724c5ca9a45b39d273ff64bfbe1/mlflow/tracing/sampling.py#L14-L45
[ml-eff]: https://github.com/mlflow/mlflow/blob/1f6279a0688f5724c5ca9a45b39d273ff64bfbe1/mlflow/genai/scorers/builtin_scorers.py#L854-L894
[ml-gate]: https://github.com/mlflow/mlflow/blob/1f6279a0688f5724c5ca9a45b39d273ff64bfbe1/mlflow/genai/evaluation/base.py#L303-L324
[ml-feedback]: https://github.com/mlflow/mlflow/blob/1f6279a0688f5724c5ca9a45b39d273ff64bfbe1/mlflow/entities/assessment.py#L193-L218
[ml-scorer]: https://github.com/mlflow/mlflow/blob/1f6279a0688f5724c5ca9a45b39d273ff64bfbe1/mlflow/genai/evaluation/harness.py#L1064-L1092
[ml-siblings]: https://github.com/mlflow/mlflow/blob/1f6279a0688f5724c5ca9a45b39d273ff64bfbe1/mlflow/genai/evaluation/harness.py#L1124-L1150
[ml-fails]: https://github.com/mlflow/mlflow/blob/1f6279a0688f5724c5ca9a45b39d273ff64bfbe1/mlflow/genai/evaluation/harness.py#L794-L801
[ml-replay]: https://github.com/mlflow/mlflow/blob/1f6279a0688f5724c5ca9a45b39d273ff64bfbe1/mlflow/genai/evaluation/base.py#L239-L285

[de-agent]: https://github.com/confident-ai/deepeval/blob/3c4c77eb4f368eb09d3128e54d494625622842d7/docs/content/docs/evaluation-component-level-llm-evals.mdx#L159-L161
[de-scope]: https://github.com/confident-ai/deepeval/blob/3c4c77eb4f368eb09d3128e54d494625622842d7/docs/content/docs/evaluation-trajectory-based-llm-evals.mdx#L239-L256
[de-match]: https://github.com/confident-ai/deepeval/blob/3c4c77eb4f368eb09d3128e54d494625622842d7/deepeval/metrics/tool_correctness/tool_correctness.py#L557-L615
[de-io]: https://github.com/confident-ai/deepeval/blob/3c4c77eb4f368eb09d3128e54d494625622842d7/deepeval/metrics/tool_correctness/tool_correctness.py#L393-L423
[de-eff]: https://github.com/confident-ai/deepeval/blob/3c4c77eb4f368eb09d3128e54d494625622842d7/docs/content/docs/%28agentic%29/metrics-step-efficiency.mdx#L128-L138
[de-config]: https://github.com/confident-ai/deepeval/blob/3c4c77eb4f368eb09d3128e54d494625622842d7/deepeval/evaluate/configs.py#L44-L47
[de-error]: https://github.com/confident-ai/deepeval/blob/3c4c77eb4f368eb09d3128e54d494625622842d7/deepeval/evaluate/execute/_common.py#L242-L293
[de-loop]: https://github.com/confident-ai/deepeval/blob/3c4c77eb4f368eb09d3128e54d494625622842d7/deepeval/evaluate/execute/trace_scope.py#L245-L266

[ce-skill]: https://github.com/UiPath/coder_eval/blob/4e7363a3cf2f4d9b40a2813d1af4891371f74e63/src/coder_eval/criteria/skill_triggered.py#L36-L62
[ce-actor]: https://github.com/UiPath/coder_eval/blob/4e7363a3cf2f4d9b40a2813d1af4891371f74e63/src/coder_eval/agents/claude_code_agent.py#L491-L540
[ce-join]: https://github.com/UiPath/coder_eval/blob/4e7363a3cf2f4d9b40a2813d1af4891371f74e63/src/coder_eval/agents/claude_code_agent.py#L1816-L1872
[ce-example]: https://github.com/UiPath/coder_eval/blob/4e7363a3cf2f4d9b40a2813d1af4891371f74e63/tasks/agents/claude_subagent_test.yaml#L24-L37
[ce-filter]: https://github.com/UiPath/coder_eval/blob/4e7363a3cf2f4d9b40a2813d1af4891371f74e63/src/coder_eval/criteria/command_executed.py#L239-L262
[ce-negative]: https://github.com/UiPath/coder_eval/blob/4e7363a3cf2f4d9b40a2813d1af4891371f74e63/src/coder_eval/criteria/command_executed.py#L264-L334
[ce-score]: https://github.com/UiPath/coder_eval/blob/4e7363a3cf2f4d9b40a2813d1af4891371f74e63/src/coder_eval/criteria/command_executed.py#L364-L376
[ce-shell]: https://github.com/UiPath/coder_eval/blob/4e7363a3cf2f4d9b40a2813d1af4891371f74e63/docs/TASK_DEFINITION_GUIDE.md#L1040-L1056
[ce-mock]: https://github.com/UiPath/coder_eval/blob/4e7363a3cf2f4d9b40a2813d1af4891371f74e63/docs/TASK_DEFINITION_GUIDE.md#L1113-L1119
[ce-denial]: https://github.com/UiPath/coder_eval/blob/4e7363a3cf2f4d9b40a2813d1af4891371f74e63/src/coder_eval/agents/claude_code_agent.py#L1726-L1736
[ce-limits]: https://github.com/UiPath/coder_eval/blob/4e7363a3cf2f4d9b40a2813d1af4891371f74e63/docs/TASK_DEFINITION_GUIDE.md#L364-L376
[ce-resume]: https://github.com/UiPath/coder_eval/blob/4e7363a3cf2f4d9b40a2813d1af4891371f74e63/docs/USER_GUIDE.md#L106-L132

[cal-probes]: https://github.com/edonadei/caliper/blob/e8c4a4022ad5f5ce42b3019b7864a515ba66bfd5/docs/spec-reference.md#L187-L205
[cal-detect]: https://github.com/edonadei/caliper/blob/e8c4a4022ad5f5ce42b3019b7864a515ba66bfd5/crates/caliper-domain/src/activation.rs#L141-L194
[cal-admit]: https://github.com/edonadei/caliper/blob/e8c4a4022ad5f5ce42b3019b7864a515ba66bfd5/crates/caliper-domain/src/attempt.rs#L150-L165
[cal-gate]: https://github.com/edonadei/caliper/blob/e8c4a4022ad5f5ce42b3019b7864a515ba66bfd5/crates/caliper-domain/src/attempt.rs#L79-L103
[cal-parser]: https://github.com/edonadei/caliper/blob/e8c4a4022ad5f5ce42b3019b7864a515ba66bfd5/crates/caliper-harness/src/backends/claude_code.rs#L186-L260
[cal-turn]: https://github.com/edonadei/caliper/blob/e8c4a4022ad5f5ce42b3019b7864a515ba66bfd5/crates/caliper-core/src/schema/results.rs#L495-L508
[cal-fake]: https://github.com/edonadei/caliper/blob/e8c4a4022ad5f5ce42b3019b7864a515ba66bfd5/examples/02-tool-misuse/tool-misuse.eval.yaml#L28-L60
[cal-tdd]: https://github.com/edonadei/caliper/blob/e8c4a4022ad5f5ce42b3019b7864a515ba66bfd5/examples/07-superpowers-tdd/tdd.eval.yaml#L32-L60
[cal-usage]: https://github.com/edonadei/caliper/blob/e8c4a4022ad5f5ce42b3019b7864a515ba66bfd5/docs/results.md#L223-L237
[cal-outcome]: https://github.com/edonadei/caliper/blob/e8c4a4022ad5f5ce42b3019b7864a515ba66bfd5/docs/results.md#L35-L57
[cal-assembly]: https://github.com/edonadei/caliper/blob/e8c4a4022ad5f5ce42b3019b7864a515ba66bfd5/crates/caliper-domain/src/attempt.rs#L261-L289
