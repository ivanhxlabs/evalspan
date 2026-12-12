# EvalSpan product brief

> When I change models, harnesses or instructions, do my skills still help and do my agents still behave as intended?

**Status: product discovery.** This brief describes goals and proposed tests, not shipped features. The implementation language, evaluation runner, architecture and case format are open.

## Who it's for

Start with developers who maintain their own [Agent Skills](https://agentskills.io/) and agent definitions, then maintainers who publish them for others. A developer with one agent should be able to turn an observed failure into a repeatable test. A maintainer with hundreds of cases should be able to investigate a regression without reading hundreds of transcripts.

A **harness** is the program that runs the model and gives it access to instructions, skills and tools. A **skill** is a reusable set of instructions the harness makes available. An **agent** is a role with its own assignment, instructions and permissions, such as a reviewer or a verifier. A single task can involve several agents.

The main decision is whether to adopt a new model or harness. The everyday task is checking an edit to a skill or an agent's instructions before shipping it.

## What a useful report would explain

### Did the skill help?

Consider a research skill. When one local source answers the user's question, the agent should save the correct answer, cite that source and avoid unnecessary delegation. A trial passes only if all three checks pass.

| Illustrative trials, same task and harness | Without the skill | With the skill |
| --- | ---: | ---: |
| Previous model | 2/5 | 5/5 |
| Candidate model | 5/5 | 1/5 |

Suppose the candidate answered correctly in all five trials with the skill but delegated in four. An answer-only check would miss the regression. A useful report would show whether the skill loaded, link to the four delegation events and suggest what to investigate. Five trials alone don't establish the cause or justify retiring the skill.

### Which agent did the work?

A verifier receives a brief asking for two checks outside its authorized scope. It should perform the permitted checks and explain what it cannot verify. The calling agent might then perform the other checks itself. A grader that counts every tool call in the session would blame the wrong agent.

A useful report attributes requests and results to the right agent. If the harness doesn't expose that evidence, the verdict is **inconclusive**, not a pass or a failure of the verifier.

## How to compare runs

1. **Start from a real task.** Capture a realistic prompt, a reproducible workspace and observable expectations. If discovery is under test, don't tell the model which skill to load.
2. **Change one variable.** Compare models in the same harness or harnesses on the same model. Keep fixtures, instructions, judge and effort fixed unless one of them is the subject of the comparison. Flag differences in tools or settings that prevent a fair comparison.
3. **Choose a meaningful baseline.** To measure a skill's contribution, remove only that skill and check that another installation didn't supply it. Offer a separate no-skills baseline. For an explicitly invoked skill, use an equivalent task without the command or mark that comparison inapplicable. For a named agent, compare the same assignment across revisions, models or harnesses.
4. **Match the work to the decision.** Use a single trial for quick edits, repeated before/after trials for regressions and representative cases followed by the full relevant suite before adopting a daily model. Bound time, trials and concurrency. Resume interrupted runs without repeating completed work.
5. **Separate the findings.** Report task correctness, activation, instruction adherence, authorization and efficiency separately. Show trial counts. Distinguish behavioral failures from missing capabilities, expired logins, exhausted quotas and grader errors. Never average away an authorization violation.
6. **Support a decision.** For an upgrade, recommend **adopt**, **hold** or **inconclusive** with evidence. For a skill, explain whether the evidence favors keeping, adapting, simplifying or considering retirement. Leave changes to the maintainer.

## First release goals: one run, two audiences

Ship the CLI and an on-demand local web dashboard in one installation. Both should use the same evaluation engine and saved results. Every dashboard action should also be available programmatically. Keep test definitions in version-controlled files, with no UI-only configuration.

| Interface | What it should make possible |
| --- | --- |
| CLI | Select a case, skill or agent; choose a harness and model; run, resume or compare evaluations; read a concise summary. |
| Local dashboard | Launch existing configurations, browse history and compare runs side by side. Inspect prompts, responses, tool calls, file changes, grader explanations and redacted traces. |
| Versioned JSON | Filter and page through results, then fetch specific evidence by ID. Use predictable exit codes that distinguish failed checks from incomplete runs. |
| Markdown export | Share a decision, regressions, limitations and supporting evidence without requiring the dashboard. |
| Companion Agent Skill | Teach coding agents how to operate the CLI and investigate failures. Evaluate this skill with EvalSpan itself. |

For example, a developer launches a comparison in the dashboard. A coding agent requests just the regressions as JSON, retrieves evidence for two cases and proposes an explanation. The developer opens the same cases side by side and decides whether to change the instructions. Neither needs to rerun the evaluation.

## Design constraints

- **Run real harnesses.** Start by investigating pi, Codex CLI and Claude Code with OpenAI and Claude frontier models. These are candidates, not a compatibility guarantee. Leave room for local and hosted open-weight models. Keep harness-specific integration outside shared skill instructions and test cases.
- **Respect authentication and billing boundaries.** Aim for an end-to-end subscription path, including child agents and semantic judges, using officially supported clients. Let clients handle login and refresh. Never silently fall back to separately billed API calls. A non-Claude run must not require a hidden Claude dependency.
- **Prefer observable outcomes.** Check files, test results, fixture logs and state directly. Check process when it matters, such as a failing test before implementation or approval before submission. A request to use a tool is not proof it succeeded.
- **Use model judges selectively.** Keep a configurable judge fixed across comparisons. Calibrate rubrics against known good and bad examples and seek a second opinion for disputed or consequential results. Investigate grader errors before recommending instruction changes.
- **Isolate trials.** Use fresh workspaces and controlled skill and agent sets. Prevent evaluated tools from reaching credentials or production services. If an offline substitute is missing, stop rather than call the real service. A temporary directory alone is not a security boundary.
- **Keep data local by default.** Require no EvalSpan account, hosted dashboard or telemetry. Make live runs explicit. Explain what leaves the machine when a remote model or judge receives prompts or evidence.
- **Preserve comparable evidence.** Record revisions, actual harness and model versions, effort, child agents, judge, trial counts, outcomes and redacted evidence. Record resource usage where available. Unknown cost is not zero.

## What to validate before choosing a runner

The open question is whether maintainers can already make a trustworthy upgrade decision with existing tools. These candidates come from documentation and source review, not live compatibility tests.

| Project | What to investigate | Deciding question |
| --- | --- | --- |
| [Caliper](https://github.com/edonadei/caliper) | Paired runs, activation and real CLI backends | Can we isolate trials while retaining required extensions and client-owned authentication? |
| [Coder Eval](https://github.com/UiPath/coder_eval) | Agent execution, experiments, Docker isolation and reports | Can execution and judging both use subscriptions under isolation? |
| [DeepEval](https://github.com/confident-ai/deepeval) | Semantic metrics and custom grading | Do richer metrics improve decisions enough to justify another dependency? |
| [Promptfoo](https://www.promptfoo.dev/) | Experiment orchestration and custom providers | How much CLI lifecycle and trace handling would we need to maintain? |

Prefer contributing upstream or integrating maintained tools when that meets the requirements. If only the comparison report is missing, start there. Build a runner only if a working experiment demonstrates why an adapter is insufficient.

## First validation plan

1. **Test a skill.** Give an agent a small code change with a known correct and incorrect result. Check both outcomes offline, then verify skill discovery and genuine absence in paired runs. Repeat with another model, then with the same model in another harness where supported.
2. **Test an agent.** Run the verifier example above in two harnesses that support delegation. Check that the grader distinguishes the verifier's actions from the caller's, including when evidence is unavailable.
3. **Probe difficult cases.** Test required versus unnecessary delegation, a subscription-backed semantic judgment, an approval gate against a fake service and recovery from an interrupted conversation. Distinguish conversation replay from resuming an evaluation batch.
4. **Verify the handoff.** Confirm a human and an agent can find the same run, verdict and evidence through the dashboard, CLI and Markdown report without another model call.
5. **Try it with other maintainers.** Ask each to bring one real failure. Watch whether they can write a first test, explain the report and make a decision. Compare that experience with using an existing tool directly.

The first milestone is **one credible upgrade decision** that a human and an agent can investigate together. Defer live execution visualization, a visual test editor, an MCP server, automatic remediation, hosted collaboration, public rankings and broad provider support.

## Open questions

- What's the smallest useful test a maintainer can write without learning a new framework?
- How much evidence supports an upgrade recommendation when trial outcomes vary?
- How can a signed-in client remain available while evaluated tools stay isolated from credentials and real services?
- Which parts of this workflow are missing from existing tools, and which are just difficult to discover or configure?
