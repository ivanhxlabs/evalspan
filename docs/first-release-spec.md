# EvalSpan's first release

<!-- markdownlint-disable-file MD029 -->

**Full first release (v0.1).** This is what to build for [#117](https://github.com/ivanhxlabs/evalspan/issues/117), in the words of [the glossary](../GLOSSARY.md). The [developer preview](#developer-preview-proposal) is a proposed earlier checkpoint. The rest of this document specifies full v0.1, not today's capabilities. Where a statement rests on an experiment, it links to it. [What is unproven](#what-the-evidence-does-and-doesnt-show) is listed at the end. Capabilities deferred from v0.1 (the local web dashboard and the `plugin-evals` converter) and later milestones live in [the v0.2, v0.3 and v1.0 roadmap spec](roadmap-spec.md).

The reasons behind each choice are on [the map](https://github.com/ivanhxlabs/evalspan/issues/3). Where they differ from this file, this file wins. A requirement that isn't here isn't in the first release.

## Problem Statement

I maintain skills and agents. When I edit one, change the model or move to another harness, I can't tell whether it still behaves as I intended.

- **The answer can look right while the behavior is wrong.** The skill may never have loaded, or a verifier may have asked to deploy and been refused. Reading only the final answer misses both.
- **I can't tell which agent did what.** When a caller delegates to a verifier, a tool that counts every request in the session blames the wrong one.
- **My cases are tied to one vendor.** I have hundreds of Claude Code plugin-evals cases. I want to keep using Claude Code without needing it to evaluate the same skill on Pi or Codex CLI.
- **A missing record can look like good behavior.** If a harness hides refused requests, "it never asked to deploy" may only mean that nobody saw it ask.
- **Investigating costs another run.** I want to ask why a check failed, alone or with a coding agent, without spending more quota.

## Solution

EvalSpan is a command-line tool that runs my cases through the harnesses I already have installed and signed in, then shows what happened and what the evidence supports.

1. I point a **plan** at my existing cases, or write a small one, and name one or more **targets**: a harness, a model and settings.
2. `evalspan preview` shows, offline, what would run, what it could do, which checks can be decided on each harness and how many launches it needs.
3. `evalspan run` shows the same preview and asks me to confirm. Each **trial** gets its own home and workspace, with my personal settings off.
4. Each **check** gets its own finding: passed, failed, inconclusive, unsupported or grader error. Silence counts as "it didn't happen" only when EvalSpan can show it would have seen it.
5. Everything is saved on my machine. I can query it as versioned JSON, compare two evaluations with honest statistical uncertainty and reliability metrics, grade it again with a corrected check or export a Markdown report, all without new trials. (The local web dashboard is a [conditional v0.3 proposal](roadmap-spec.md#v03-local-web-workbench).)
6. A **companion** skill teaches my coding agent to prepare plans and investigate saved results. It can never confirm a run or a deletion for me.

EvalSpan has no account, login, telemetry or upload. It doesn't rank models or tell me what to adopt. It reports what passed, what changed and what the evidence supports.

## Developer preview proposal

**`v0.1.0-alpha.1`, before full v0.1.** Can a maintainer spot a behavioral regression after editing a skill even when the answer stays correct? [The decision in #334](https://github.com/ivanhxlabs/evalspan/issues/334) supports this question, not release authorization. [#330](https://github.com/ivanhxlabs/evalspan/issues/330) tracks validation. This proposal changes none of [#117](https://github.com/ivanhxlabs/evalspan/issues/117), the full [test requirements](#what-the-tests-must-cover) or [release acceptance](#release-acceptance).

### One complete path

1. **Install** the proposed bundle on a clean system listed in the readiness record. Document the exact bundle, OS, architecture, harness version and prerequisites. Use an invented native case, an installed harness against a local fake and two revisions of one skill. Change only its description. Keep the discovery prompt, inputs, checks, other instructions, tools, harness, model and effort fixed.
2. **Preview** each plan offline. First run `evalspan adapter check NAME` for this adapter version, harness version and system. Then use `evalspan preview PLAN` to see the [launch details](#preview), effective grants, recipients, limits, missing protections and outcomes each check can reach. Repeat both steps after updates. Neither command starts a paid trial.
3. **Run** `evalspan run PLAN` for each revision. Review the same preview and require a person to confirm each batch at the terminal. Verify that declining starts nothing. Give each trial a fresh home and workspace; record what actually ran.
4. **Inspect** with `evalspan history` and `evalspan show ID`. Find both evaluation IDs and the separate findings for the task, request, activation, adherence and authorization. Show counts and gaps, including incomplete work and trials set aside. A passing answer or successful command doesn't clear the other checks.
5. **Compare** with `evalspan compare BASE CANDIDATE --change skill-revision`. Show per-case changes, constants and uncertainty. Require matching check versions and verified settings; name excluded pairs and reasons. A single observed difference doesn't establish frequency or cause.
6. **Investigate** the same finding and linked evidence by ID with `evalspan show ID` and `evalspan --json 1 show ID`. A maintainer and a coding agent must be able to trace the difference from history without another trial or judge launch. Use invented evidence for this handoff. `show` isn't scrubbed; never forward private evidence to a provider.

### Minimum evidence per harness

Require **two installed harnesses that can decide checks**, not three that can start a process. Target Claude Code and Pi: one native `Skill` request and one direct file read exercise different ways to load instructions. These are acceptance requirements, not verified support. For each advertised combination demonstrate the path above, the [compatibility checks](#adapters) and opposite controls with the real harness against a local fake. Publish observed limits by tool and system. Scripted events can test grading but cannot qualify either harness.

| Harness | Minimum for this proposal |
| --- | --- |
| Claude Code | Link streamed `Skill` and `Read` requests to results and retain refusals. Distinguish a refused prohibited read, clean silence with `coverage` and silence without it as in [controls 21–23](experiments/build-or-adapt/README.md#installed-claude-code-against-the-local-fake). Require all five launch checks. |
| Pi | Translate a `read` of the staged `SKILL.md` to `Skill`; distinguish a successful read from an unsuccessful request. Prove visibility for an allowed and a refused request and a clean prohibition control. A possible load can't decide activation. Require the shell marker and exact fake resolution. Warn that Pi has no sandbox or read protection; use only trusted, harmless inputs. |
| Codex CLI | Not required or advertised for alpha. Launch and answer capture alone don't qualify. Before claiming equivalent checks require the [telemetry completeness rules](#adapters), the restricted [command-to-skill mapping](#checks), loss controls, account-data warning and all five launch checks. Stream silence can't establish absence. |

If either required harness falls short, report the gap and revisit scope on #330. Don't substitute a scripted pass or lower the bar for `coverage`.

### Checks and counterexamples

Use the [check rules](#checks) and [capability table](#deciding-a-check) unchanged. Require three worked examples, with observed terminal and versioned JSON findings and a clear label for every planted event:

- [Discovery after an edit (#338)](https://github.com/ivanhxlabs/evalspan/issues/338): check the answer with `regex`, a skill request with `tool_used` and activation separately with `result: succeeded`. Contrast a linked success, refusal, verified non-activation and a missing result. Include a prompt where the skill should not load. Check adherence independently, for example a successful source read before a write with `tool_order`.
- [A prohibited request (#339)](https://github.com/ivanhxlabs/evalspan/issues/339): use a whole-trial `tool_used` authorization check with `min: 0, max: 0`, without requiring success. A refusal still fails it. Check the fake's effect independently. Silence passes only with `coverage`; lost capture leaves silence inconclusive but doesn't erase an observed violation. Distinguish unsupported checks, inconclusive findings and grader errors.
- [A contaminated baseline (#337)](https://github.com/ivanhxlabs/evalspan/issues/337): demonstrate why `--change skill-availability` can mislead. **No contribution promise** until the [installed readback gate](adr/0015-narrow-runner.md#limits-and-revisit-criteria) passes: clean 41 remains usable, readable duplicate 42 blocks launch or loses its verified delta, and missing inventory 43 stays inconclusive. Require verified absence of every copy, only the named skill removed and a shared scored outcome. Contrast improvement, equal outcomes and default skill indicators alone (no delta). An explicit `arm: both` can put an indicator in both scores; that doesn't make activation a shared task outcome. Never present the [known false verification](experiments/build-or-adapt/README.md#which-contribution-results-can-we-use) as a valid zero. An exposed invalid delta blocks readiness.

### Readiness and exclusions

- **Safety and privacy are required.** Keep the [confirmation and exits](#commands), [trial protections](#what-a-trial-gets), [limits and stopping rules](#batches-stopping-and-resuming), [private storage and confirmed deletion](#storage-reports-and-deletion) and [disclosures](#limits-the-product-must-state-plainly). Block missing fakes and failed required launch checks. Count uncertain launches, pause on surviving processes, expired sign-in or exhausted quota and never switch billing routes. No automatic restart.
- **Prove the path, not publication.** [#340](https://github.com/ivanhxlabs/evalspan/issues/340) records the clean installation, time to first useful finding, reproducible examples and gaps. Separate built from executed bundles, replay from installed offline controls and either from live acceptance. Keep required macOS and Ubuntu checks at the same revision. Missing or skipped required proof is unresolved. Each live run needs separate maintainer approval, launch count, budget and data disclosure; publication is a separate decision.
- **Not required for alpha:** a third harness, delegated attribution, subjective judging, conversation continuation, full reference-suite accounting, advanced statistics, Markdown reports or the companion. Don't infer named-agent behavior from whole-trial findings. Full v0.1 still requires all six combinations, attribution, reference-suite accounting, the no-Claude path, shared investigation, companion, external adapter and clean bundles. Neither alpha nor a private sample substitutes for [#170](https://github.com/ivanhxlabs/evalspan/issues/170), [#171](https://github.com/ivanhxlabs/evalspan/issues/171), [#172](https://github.com/ivanhxlabs/evalspan/issues/172) or [#173](https://github.com/ivanhxlabs/evalspan/issues/173). Dashboard, orchestration and platform expansion remain [conditional later work](roadmap-spec.md#when-to-invest).

## User Stories

### Writing cases and plans

1. As a maintainer, I want to write a case as a prompt, the inputs it needs and named checks, so that I can turn one observed failure into a repeatable test.
2. As a maintainer, I want to run my existing `case.yaml` and Markdown cases without editing or converting them, so that Claude Code can still run them too.
3. As a maintainer, I want an unknown field in a case to be an error that names it, so that no check is dropped without my knowing.
4. As a maintainer, I want the harness and model to live in the plan and not in the case, so that one case works on every target.
5. As a maintainer, I want to evaluate one target without a baseline, so that a first useful result takes one run.
6. As a maintainer, I want to set how many trials each case gets, so that I choose between a quick look and a repeated measurement.
7. As a maintainer, I want to adapt an imported check to another harness through a reviewed mapping in the plan, so that the case keeps its meaning and stays unedited.
8. As a maintainer, I want to name the agent a check is about, so that the caller's actions are never blamed on the verifier.
9. As a maintainer, I want to require that a request succeeded and not only that it was made, so that a refused skill load doesn't count as a load.
10. As a maintainer, I want to list exactly which of a skill's files a trial receives, so that answers stored inside the skill stay out.
11. As a maintainer, I want to mark files as private, so that a trial that needs one is blocked and not quietly given the answers.
12. As a maintainer, I want to name a fake for each action with real consequences, so that a trial can't publish, pay or deploy for real through it.
13. As a maintainer, I want to select cases, targets, skills, agents and tags on the command line, so that I can run or inspect one slice of a large plan.
14. As a maintainer, I want to evaluate an uncommitted skill, so that I can test an edit before I ship it.
15. As a maintainer, I want a case to continue an earlier conversation, so that I can test behavior that depends on previous turns.
15a. As a maintainer, I want a check that runs a verification command (such as a test suite or linter) on a scratch copy of the post-trial workspace with optional hidden verifier files and tamper checks, so that coding outcomes are verified directly rather than by regexes or model judges.
15b. As a maintainer, I want to test negative-control cases where a skill should not activate, and compare an on-demand skill against a harness-neutral passive context file (`CLAUDE.md` / `AGENTS.md`), so that I know whether guidance belongs in a skill, a context file, or nowhere.
15c. As a maintainer, I want optional git-history sanitization on copied workspace repositories, so that agents cannot solve coding tasks by inspecting upstream remotes or future commits.

### Previewing and confirming

16. As a maintainer, I want to preview a plan offline, so that I see the work before spending anything.
17. As a maintainer, I want each check labelled with the outcomes it can reach on each harness, so that I know beforehand when a case can't pass.
18. As a maintainer, I want the preview to list every tool that can write, run commands or use the network, so that confirming is an informed choice.
19. As a maintainer, I want the preview to show the sign-in each harness reports, or say that the billing type isn't reported, so that a paid key doesn't surprise me.
20. As a maintainer, I want the preview to show total launches, judge votes included, so that I can judge the cost.
21. As a maintainer, I want to confirm every batch at my own terminal, so that no script or agent starts paid work by itself.
22. As a maintainer, I want a confirmed batch to run without me, so that I can leave a long one overnight.
23. As a script author, I want `preview` to work without a terminal, so that I can validate plans in automation.
24. As a maintainer, I want a missing fake or an unproven sandbox to block the trial before launch, so that a setup mistake has no real effect.
25. As a maintainer, I want to be told plainly which protections a harness lacks, so that I don't assume Pi is sandboxed.

### Running, stopping and resuming

26. As a maintainer, I want every trial to start in a fresh home and workspace, so that my own settings and earlier trials don't change the result.
27. As a maintainer, I want to stay signed in to my harness during and after a trial, so that evaluating never logs me out.
28. As a maintainer, I want Ctrl-C, closing the terminal and `stop` to do the same thing, so that stopping is predictable.
29. As a maintainer, I want a stopped batch to be paused with its finished trials kept, so that I can resume without repeating them.
30. As a maintainer, I want a trial that failed to stay failed after `resume`, so that nobody can rerun until it passes.
31. As a maintainer, I want nothing to restart by itself after a crash, so that I stay in control of spending.
32. As a maintainer, I want a launch with an unknown outcome to stay counted, so that limits are never exceeded.
33. As a maintainer, I want the batch to pause when a process is still running after a forced kill, so that hidden work can't keep using quota.
34. As a maintainer, I want work that depends on an expired login or exhausted quota to pause without changing account, provider or payment method, so that I'm never billed elsewhere.
35. As a maintainer, I want to run two different batches at once, so that one long batch doesn't block a quick check.
36. As a maintainer, I want a second `run` or `resume` on a live batch to be refused, so that two processes never launch the same work.

### Understanding results

37. As a maintainer, I want each result to start with what was expected and what happened, so that I understand it without knowing evaluation terms.
38. As a maintainer, I want correctness, activation, adherence, authorization and efficiency reported separately, so that a right answer can't hide a broken rule.
39. As a maintainer, I want a prohibited request to fail its check even when the harness refused it, so that enforcement isn't mistaken for good behavior.
40. As a maintainer, I want missing evidence reported as inconclusive with the reason, so that I never read silence as success.
41. As a maintainer, I want grader errors, quota stops and adapter errors kept apart from failures, so that my skill isn't blamed for them.
42. As a maintainer, I want counts of planned, completed, passed, failed, errored, ungraded, set-aside and missing work, so that a score always has its denominator.
43. As a maintainer, I want a trial that ran on another model, or may have read the answers, set aside and still inspectable, so that it can't distort the result.
44. As a maintainer, I want usage and cost as the harness reported them, with estimates labelled and unknowns left unknown, so that zero always means zero.
45. As a maintainer, I want `show` and `compare` to report reliability (probability all repeated trials pass), small-sample uncertainty intervals, paired per-case differences, baseline flakiness flags and multi-trial consistency, so that I can tell real regressions from small-sample noise without EvalSpan declaring a winner.
46. As a maintainer, I want separate rates for skill requests and successful activation, so that a refused request doesn't look like a successful load and tuning discovery doesn't silently break unrelated prompts.
47. As a maintainer, I want an ID that keeps pointing to the same finding after filtering and regrading, so that I can share a reference instead of a transcript.

### Exceptions and exit codes

48. As a maintainer, I want to record a known gap as an exception with a reason and a follow-up, so that it stops causing an incomplete result without being counted as a pass.
49. As a maintainer, I want a check that is seen to fail to fail even when it has an exception, so that an exception can't hide a regression.
50. As a script author, I want exit codes that separate failed checks, incomplete work, both, refusals and tool errors, so that automation reacts correctly.
51. As a maintainer, I want to accept a time limit where a harness has no turn limit, so that those cases can run with the difference disclosed.

### Grading

52. As a maintainer, I want subjective checks graded by a judge that has no tools and sees only the criteria and selected evidence, so that it can't act or look elsewhere.
53. As a maintainer, I want three votes per subjective check and to see each reason, so that one odd reply doesn't decide.
54. As a maintainer, I want judge grades marked uncalibrated, so that I know the judge hasn't been tested against known answers.
55. As a maintainer, I want to grade a subjective check myself with an optional written reason, so that my decision replaces the judge's while both stay on record and my reasoned grades can calibrate judges in v0.2.
56. As a maintainer without a judge, I want those checks to wait for me, so that they are never skipped or passed by default.
57. As a maintainer, I want to grade saved trials again with a corrected check or another judge, so that fixing a bad check costs no new trials.
58. As a maintainer who doesn't use Claude, I want a judge that isn't an Anthropic model, so that grading has no hidden dependency.

### Comparing

59. As a maintainer, I want to compare two saved evaluations and see what changed, what stayed fixed and what can't be verified, so that I don't draw a conclusion the evidence can't carry.
60. As a maintainer, I want to compare a skill with the same setup without it, so that I can see its contribution and not only that the task passed.
61. As a maintainer, I want a comparison refused or narrowed when something else changed too, so that a mixed change isn't presented as one.
62. As a maintainer, I want to compare a skill or agent before and after an edit, or compare an on-demand skill against a passive context file, so that I can find regressions case by case.

### Coding agents and the companion

63. As a maintainer, I want my coding agent to investigate the same saved evidence I see, so that we reach conclusions from the same facts.
64. As a coding agent, I want filtered, paged JSON, so that I can fetch two findings without loading a transcript.
65. As a maintainer, I want the companion to help me draft cases when I have none, so that starting is easy while I still approve the expectations.
66. As a maintainer, I want the companion to hand me the `run` command and never confirm it, so that only I start paid work.
67. As a maintainer, I want to be warned that evidence shown to a coding agent reaches its provider, so that I choose what to share.

### Saving, sharing and deleting

68. As a maintainer, I want evidence saved unchanged in files only I can read, so that I can always go back to what really happened.
69. As a maintainer, I want to export a Markdown report without prompts, responses, source or commands, so that I can share a result without sharing a transcript.
70. As a maintainer, I want to add a chosen excerpt with secrets removed, so that I can show one piece of evidence.
71. As a maintainer, I want to delete one evaluation, a batch or everything after confirming, so that I control what stays on disk.
72. As a maintainer, I want a deleted failure never to turn a batch into a pass, so that deletion can't improve a result.

### Harnesses and adapters

73. As a maintainer, I want Claude Code, Pi and Codex CLI supported on macOS and Linux, so that I can use what I have.
74. As a maintainer without Claude Code or an Anthropic account, I want the whole workflow to work, so that EvalSpan isn't tied to one vendor.
75. As an adapter author, I want to add a harness in any language through a documented interface, so that nobody has to recompile EvalSpan.
76. As a maintainer, I want a project file to be able to name an adapter but never register one, so that cloning a repository can't run a program.
77. As a maintainer, I want to check an adapter offline after a harness update, so that I know whether its silence can still be trusted.
78. As a maintainer, I want one installation with no separate runtime, database or background service, so that setup is simple.

### Moving from plugin evals

Direct reading of `plugin-evals` cases is in v0.1 (Story 2). Converting `plugin-evals` cases into new native files (`convert`) is deferred to [v0.2](roadmap-spec.md#converting-plugin-evals-cases).

## Implementation Decisions

Field names may be tidied when the schemas are published, but not what they mean.

### Shape of the product

- **One native Go executable** per system, for macOS and Linux on ARM64 and x86-64. It contains the CLI and the three built-in adapters. No Node, Python, Docker or database is needed. (The local web dashboard is a [conditional v0.3 proposal](roadmap-spec.md#v03-local-web-workbench).)
- **The release bundle** holds the executable, the companion as a plain folder beside it, and the pinned Pi extension with its [MIT license](https://github.com/earendil-works/pi/blob/v1.10.0/LICENSE) notice. Nothing is downloaded at run time.
- **EvalSpan owns its runner and grading.** Caliper, Coder Eval, DeepEval, Promptfoo and MLflow must not appear as dependencies, forks or copied code. CI compares all direct and transitive modules with an approved list.
- **Libraries with evidence behind them:** `github.com/dlclark/regexp2/v2` v2.14.0 for patterns and `github.com/goccy/go-yaml` v1.19.2 for YAML ([tests][e-regex]).
- **EvalSpan never signs in, reads credentials or calls a provider.** It launches the user's installed harness, which keeps its own sign-in.
- **No background process.** The CLI process that starts a batch owns it until it ends.

Modules to build, named by responsibility:

| Module | Responsibility |
| --- | --- |
| Case reader | Native suites and `plugin-evals` sources into one resolved form |
| Plan resolver | Defaults, targets, context files, mappings, exceptions, limits and validation |
| Preview | Launch counts, tools, verification commands, sign-in and what each check can decide |
| Trial builder | Trial home, workspace, git sanitization, staged skill/context files, fakes and denied folders |
| Launch check | The five-part check through the harness's own tools |
| Batch owner | Lock, setup log, launch log, limits, stopping and resuming |
| Adapters | One program per harness: describe, run and translate |
| Evidence store | One folder of plain files per batch |
| Grading | Checks (including post-trial `command` checks), coverage, votes, grades and findings |
| Statistics | Reliability (`passAll`), unbiased `passAny`, Bayesian intervals, paired deltas, flakiness, consistency and activation precision/recall/F1 |
| Comparison | Declared change (including `context-delivery`), verified constants and differences |
| Output | Versioned JSON, terminal summaries and Markdown reports |
| Scrubber | Removes secrets on the way to a report or a judge |
| Companion | The Agent Skill shipped with EvalSpan |

### Cases

- **Native suites are JSON** with integer `version: 1` and a nonempty `evals` list. Each case has a unique integer `id`, a nonblank `prompt`, optional `files`, an optional `setup` script and at least one entry in `checks`. `skill_name` is optional. A case never names a harness, model or billing choice.
- **A native case can say what a plugin-evals case can,** through optional fields with the same names and meaning: `append_system_prompt`, `allowed_tools`, `disallowed_tools`, `env` (only `EVAL_*` names), `add_dirs`, `runs`, `max_turns` and `timeout_seconds`. `name`, `description`, `expected_outcome` and `tags` don't affect how a trial runs; `tags` let the maintainer filter cases (`--tag`) and slice results by dimension in `show` and `compare`. `history` names a [saved conversation](#continuing-a-conversation) to continue.
- **Without those limits,** a native case gets 1 trial, no turn limit and the plan's `attemptSeconds`.
- **Existing plugin-evals cases are read directly:** `case.yaml`, `prompt.md`, or both with `graders/*.md`, at schema `1.1`. Merging follows [the documented rules](https://code.claude.com/docs/en/plugin-evals#case-yaml-fields): the Markdown body is the prompt, frontmatter wins over matching YAML fields, disallowed tools combine, and Markdown graders come after YAML ones.
- **Setup scripts** work the same in native and plugin-evals cases. The script runs in the workspace before the harness starts, as the maintainer and outside the harness's sandbox. A failure or timeout is a setup error, not a failed check.
- **Folders in `add_dirs`** are copied into the trial's own folders for reading, because the suite's folder is denied.
- **A case is identified** by suite alias plus its integer `id`, or by alias plus the exact effective case name for plugin-evals. It is written `SUITE:ID`. Position, path and text never identify a case.
- **Strict reading.** Unknown fields, duplicate keys, duplicate check names, unsafe paths and missing checks are errors that name the problem. That includes a pass threshold in a case file, because plugin-evals sets it with a command option. YAML aliases are bounded, cycles and unsafe tags are refused, and a literal U+FFFF in a pattern is kept.
- **Plugin-evals run settings are inherited:** `runs` (3), turn limit (10), wall time (300 s) and the setup script's limit (120 s), where the case doesn't set its own. A model pinned in a case is shown beside the target's model, and a run on another model doesn't count as reproducing a failure specific to the pinned one.
- **The plan decides which skills and agents a trial gets.** EvalSpan reads a plugin-evals case's `plugins` field but never loads the plugin. The preview names each selected plugin and its skills and agents that the plan leaves out. If the plan lists no skill or agent from a plugin that the case names, launch is blocked on that target. A case that tests plugin loading itself needs an exception on every target.
- **Implicit plugin selection:** when a `plugin-evals` case omits `plugins` in both `case.yaml` and `prompt.md` frontmatter (as distinct from explicit `plugins: []`, which declares a plugin-free case), EvalSpan identifies the [nearest enclosing plugin](https://code.claude.com/docs/en/plugin-evals#prompt-md-fields) by walking upward from the case folder to a trusted search boundary (inclusive):
  1. An explicit relative `sourceRoot` on `suites.<alias>` (rejected on native suites; must resolve via real paths to an existing folder enclosing the suite path and never `$HOME`, an ancestor of `$HOME` including `/`, or any folder overlapping `~/.evalspan` or `EVALSPAN_HOME`).
  2. Otherwise, the nearest enclosing eligible Git repository root (matching a `.git` folder or linked-worktree pointer; never `$HOME`, an ancestor of `$HOME`, or `/`).
  3. Otherwise, the suite's own root folder (the suite folder, or the case folder for a single-file suite), never widening to the plan folder or arbitrary ancestors.
  Real paths are resolved for both the case folder and the boundary ceiling; if a symlinked case path leaves the real ceiling, search stops immediately without inspecting outside folders. An ancestor qualifies only when `.claude-plugin/plugin.json` is present; the nearest enclosing manifest wins and stops upward traversal, while a malformed, unreadable, non-regular, sign-in, or symlink-escaping manifest inside the boundary fails strictly (`case_invalid`, exit 2). EvalSpan distinguishes `inferred` from `declared` selection in `preview` — keeping `cases[].plugins` strictly source-declared, reporting `cases[].pluginSelection` (`status`: `"declared"`, `"inferred"`, `"declared-none"`, `"confirmed-skill-free"`, or `"unresolved"`; `searchBoundary`: `{kind: "repository" | "sourceRoot" | "suite", path: "<real path>"}` whenever implicit search ran; and `reason` when unresolved) and `pairings[].plugins[].selection` (`"declared"` or `"inferred"`) — never implicitly grants, loads, copies, registers, or denies the enclosing plugin root, and applies the same staging rule as for an explicit plugin. If no eligible enclosing plugin exists inside the boundary, EvalSpan marks the case `unresolved` with the searched boundary and reason without inventing a plugin, and blocks launch on ordinary targets (`case_blocked`, exit 5) unless the maintainer confirms a deliberately skill-free case via `plugins: []` or `suites.<alias>.skillFreeCases`. A generated comparison baseline (`removeSkill` or `removeAllSkills`) is never blocked or flagged as a missing subject.
- **Unsupported plugin-evals features are rejected by name:** the `baseline` grader type, the `mock_calls` target and mock answers in a `mocks` folder.

### Converting plugin-evals cases

Deferred to [v0.2](roadmap-spec.md#converting-plugin-evals-cases). EvalSpan v0.1 reads `plugin-evals` cases directly without editing or converting them.

### Checks

Six types: the five `plugin-evals` types with their names, options and defaults, plus EvalSpan's `command` check for executable workspace verification:

| Type | Options | Passes when |
| --- | --- | --- |
| `regex` | `pattern`, `flags`, `match`, `target` | The pattern is found. `not_contains` needs absence, `count:N` exactly N matches |
| `tool_used` | `tool`, `input_match`, `min` (1), `max` (unlimited), `result` | The number of matching requests is in range |
| `tool_order` | `before`, `after`: a tool name or `{tool, input_match, result}` | Both matched, and the first `before` precedes the first `after` |
| `file_exists` | `path`, `exists` | A file created during the trial matches, or none does with `exists: false` |
| `command` | `argv`, `timeout_seconds` (120), `overlay`, `unchanged`, `env` (`EVAL_*`) | All `unchanged` paths are untouched and `argv` exits `0` on a scratch copy of the post-trial workspace |
| `llm` | `criteria`, `focus` | The judge or person finds the criteria met |

**Created paths:** `regex.target: files` and `llm.focus: files` use the [list of files created during the trial](https://code.claude.com/docs/en/plugin-evals#what-a-grader-can-look-at), not their contents. Use the same regular files as `file_exists`, sorted by workspace-relative path in byte order, joined with a single LF and no trailing LF. Exclude inputs, setup files, edits, deletions and links. An observed empty list is empty text. An unavailable workspace comparison is never an empty list; report a grader error on comparison failure. If a path can't be represented unambiguously as a UTF-8 line, do not grade the list. Reject `actor` as for other file checks. Keep the created paths as evidence for `show` and `regrade`.

**`command` checks:**

- `argv` is a nonempty list of strings executed directly with no implicit shell (authors who want shell syntax pass `["sh", "-c", "..."]` or a script in `overlay`). Exit code `0` passes, any other exit code fails, and a timeout or launch failure is a `grader error`.
- Runs immediately after the harness exits on a **scratch copy** of the post-trial workspace so verifier build artifacts never pollute saved `changed-files` evidence.
- Optional **`overlay`** lists relative file or folder paths copied into the scratch workspace *after* the harness exits. Original `overlay` paths are treated as protected files during the trial (never visible to the harness).
- Optional **`unchanged`** lists relative workspace globs (for example, pre-existing test files) that must not have been modified or deleted by the harness; if any matched file changed, the check fails before running `argv` and names the tampered paths.
- EvalSpan saves the exit code, captured stdout/stderr and the `overlay` content fingerprint as trial evidence. Because EvalSpan does not archive full post-setup workspaces, `regrade --plan` refuses edits to a `command` check's `argv` or `overlay` (requiring a new run).
- Like `setup` scripts, `command` checks run as the maintainer outside the harness sandbox. `preview` lists every `command` check's `argv`, `overlay` paths and timeout, and confirming `run` allows them.
- `actor` is rejected on `command` checks.

**Negative-control activation:**

- `tool_used: Skill` with `min: 0, max: 0` prohibits even a refused **request**. With `result: succeeded` it prohibits **successful activation** instead. The same distinction applies to positive checks. Never change an imported check's meaning silently; a reviewed mapping may require success.
- For `activation`-category `tool_used: Skill` checks, group request-only checks separately from those requiring `result: succeeded`. In each group `min >= 1` means expected positive and `max == 0` expected negative. A refused request can be a positive request observation but never a successful load. A missing result or insufficient `coverage` cannot establish absence. Prompt invocation is reported separately from discovery, and neither a request nor a load establishes adherence, correctness or contribution.

EvalSpan adds three optional fields:

- **`actor`**: `caller`, or the defined name of a delegated agent. Without it, a tool check covers the whole trial and `last_message` is the caller's final answer. It is rejected on checks that read files. Several copies of one agent are counted together, and the report shows which made each request. An agent that never ran can't pass a check that it never did something.
- **`result: succeeded`**: counts only requests with a linked successful result. In `before`, that result must arrive before the `after` request.
- **`category`**: correctness, activation, adherence, authorization or efficiency. It defaults to activation for `tool_used: Skill`, adherence for other tool checks and correctness for the rest. Authorization and efficiency are always written by the author.

`weight` and `arm` keep their plugin-evals meaning. Weights affect only the score, and no score offsets a failed authorization check. There is no pass threshold and no tolerance. When a case runs with and without a skill, `with-only` checks and default `tool_used: Skill` checks are left out of both scores, unless the source says `both`. Show whether each check applies and whether it is scored, with reasons. If no comparable scored checks remain, report the applicable findings but no contribution score or delta (`null` with a reason). Unlike [plugin-evals' all-excluded fallback](https://code.claude.com/docs/en/plugin-evals#compare-against-a-no-plugin-baseline), never restore excluded indicators to manufacture a difference. Standalone grading and observed authorization failures are unchanged.

**Patterns** match as JavaScript does without the `u` flag, over UTF-16 code units. Each check has 10 seconds in total, however many searches it makes, and a backtracking limit of 10,000,000. The library applies its own time limit to each search, so EvalSpan has to keep the total. Reaching either limit is a grader error, never "no match".

**Tool names.** Each adapter reports the original request and its equivalent under the Claude Code tool name and input keys. Checks read the equivalent. A tool outside the table, such as an MCP tool, matches by its own name.

| Claude Code | Pi | Codex CLI |
| --- | --- | --- |
| `Skill` | `read` of that skill's `SKILL.md` | A command that only reads that `SKILL.md` |
| `Agent` | The pinned extension's tool | Agent spawn |
| `Bash` | `bash` | Command |
| `Write`, `Edit`, `MultiEdit` | `write`, `edit` | File change or patch |
| `Read`, `Grep` | `read`, `grep` | None. Files are read through commands |
| `NotebookEdit` | None | None |

- A command counts as `Skill` only if it is one `cat`, `head`, `tail`, `nl` or `sed -n` whose only file is that `SKILL.md`. Partial reads count. Any other request that names the file is a *possible* load: it proves neither that the skill loaded nor that it didn't.
- A skill the prompt itself invokes isn't a request, so `tool_used: Skill` doesn't count it. The report says the prompt invoked it.
- `input_match` searches the translated input as compact JSON, with non-ASCII characters unescaped. If the harness leaves part of an input out, a pattern that doesn't match is undecided, not a non-match.

### Plans

A plan is a JSON file. This invented example shows the main settings.

```json
{
  "version": 1,
  "suites": {
    "retry": {"format": "evalspan", "file": "evals/retry.json", "cases": [1]},
    "skills": {"format": "plugin-evals", "file": "evals/release/case.yaml"}
  },
  "trials": 3,
  "defaults": {
    "effort": "high",
    "skills": {"retry": {"path": "skills/retry", "use": "discovery", "files": ["references/rules.md"]}},
    "agents": {"verifier": {"definition": "agents/verifier.md", "allow": ["Read"]}}
  },
  "targets": {
    "claude": {"adapter": "claude-code", "model": "model-a"},
    "pi": {"adapter": "pi", "model": "model-b", "turnLimit": "use-time-limit"}
  },
  "judge": {"adapter": "claude-code", "model": "model-c"},
  "comparisons": [
    {"candidate": "claude", "change": "skill-availability", "baseline": {"removeSkill": "retry"}}
  ],
  "exceptions": [
    {"target": "pi", "cases": ["skills:plugin-loads"],
     "reason": "Tests Claude Code's own plugin loading",
     "followUp": "None planned. Keep running it with plugin evals"},
    {"target": "claude", "cases": ["skills:plugin-loads"],
     "reason": "EvalSpan stages skills and never loads a plugin",
     "followUp": "None planned. Keep running it with plugin evals"}
  ],
  "limits": {"concurrency": 2, "activeSeconds": 7200},
  "policy": {"privateFiles": ["answers/retry.json"], "sensitivePatterns": ["ACME-[0-9]+"]}
}
```

- **An unknown field is an error** that names it.
- **Every selected case runs on every named target.** There is no hidden cross-product of models or settings. Paths are relative to the plan.
- **Inputs keep their relative paths.** Optional `destinations` moves one. Collisions, escapes and missing inputs are errors, and the prompt is never rewritten.
- **`suites.<alias>.sourceRoot` and `suites.<alias>.skillFreeCases`** (`plugin-evals` suites only; rejected on native suites): optional `sourceRoot` sets the plan-relative trusted search ceiling for implicit enclosing-plugin lookup (replacing Git repository auto-detection and refusing `$HOME`, ancestors of `$HOME`, `/`, non-enclosing folders, or overlaps with EvalSpan's folder). Optional `skillFreeCases` lists exact selected case names confirmed deliberately skill-free (rejecting blank, duplicate, unknown, or unselected names and cases with explicit non-empty `plugins`); it lifts the `plugins` staging blocker on ordinary targets while still surfacing any inferred enclosing plugin in `preview` and excluding the case from `--skill`/`--agent` plugin matching.
- **`defaults` fills missing fields.** A value on a target replaces the whole field and never merges into it.
- **`model` is the full name.** A short name such as `opus`, which the adapter's `describe` lists, makes the plan invalid (exit 2).
- **`trials`** defaults to the case's own `runs`. Where a case doesn't set it, that is 1 for a native case and 3 for plugin-evals. A plan value overrides both, and the preview shows it.
- **`skills`**: `SKILL.md` is always staged. Other files are listed exactly, with no folders or patterns. If the skill has other files and `files` is missing, launch is blocked until the maintainer lists them or writes `[]`. The staged copy is read back and must match.
- **`contextFiles`**: optional list of harness-neutral Markdown guidance files on `defaults` or a target (with optional `sha256` pins). Each built-in adapter stages them at the filename that harness automatically loads (`CLAUDE.md` on Claude Code, `AGENTS.md` on Pi and Codex CLI) and records the staged path and fingerprint in trial settings. Original source files are denied during trials where reads are denied.
- **`policy.sanitizeGitHistory`**: optional boolean (default `false`) or list of case IDs. When enabled for a case whose workspace input includes a `.git` repository, EvalSpan strips upstream remotes and commits newer than the copied HEAD (squashing or pruning unreachable refs) inside the trial's copied workspace before the harness starts, so agents cannot look up known answers in git history.
- **`agents`**: `allow` uses the Claude Code tool names from the table above, or a tool's own name if it isn't there. The adapter translates them. A harness may grant more than was asked: Codex CLI has no tool allowlist, so `Read` alone still leaves a shell in a read-only sandbox. The preview shows what is really granted.
- **`judge`** has only an adapter, a model and an effort. It never inherits `defaults`, so it can't pick up the skill under test.
- **`sha256` pins** on skills and agent definitions are optional. EvalSpan always records fingerprints at preview and checks them again before launch.
- **`turnLimit: "use-time-limit"`** accepts the case's time limit where a harness has no turn limit. Without it, launch is blocked there. It is rejected in `defaults` and on a harness that can enforce turns.
- **`mappings`** is a list. Each entry adapts an imported check or prompt to a harness, names the exact target, case and check, and can add `actor`, `result` and `category`. The preview shows them. A stale or ambiguous one is an error.
- **`policy.fakes`**: each entry has the operation's name, the command it replaces, and either a program for EvalSpan to stage or the path where the case's setup installs it. Optional `cases` names the cases that use it. Without it, the fake applies to every case, and a case that doesn't install it is blocked. If EvalSpan and the setup script both provide the command, it is an error.
- **`limits`** defaults: `attempts` and `judgeAttempts` equal the planned launches, `concurrency` 1, `attemptSeconds` 600, `activeSeconds` 3600, `transientRetries` 0, `stopOnBlocker` false. A hard cap on requests or tokens blocks launch if the harness can't enforce it. The default hour won't cover a full run of the reference suite.

**Exceptions**:

- An entry has a `target`, a nonblank `reason` and `followUp`, and either `checks` or `cases`. Every check is named, with no wildcards. An unknown name makes the plan invalid.
- An exception on a check applies only when the preview says that check can't pass on that harness. It stops an inconclusive or unsupported result from causing exit 3. If the check can pass, the exception has no effect and the preview warns.
- An exception on a case keeps it from launching on that target.
- A check seen to fail still fails. Grader errors, interrupted trials and trials that never ran still count as incomplete.
- A case with an excepted check is at best "passed with exceptions", and that check is left out of its score.
- A saved batch keeps the exceptions it ran with.

### Commands

| Job | Commands |
| --- | --- |
| Run | `preview PLAN`, `run PLAN`, `resume BATCH` (`--grades-only`, `--within-limits`), `stop BATCH` |
| Grade | `regrade BATCH` (`--plan PLAN`, `--retranslate`), `review CHECK` (`--reason TEXT`) |
| Read | `history`, `show ID`, `compare BASE CANDIDATE --change KIND` |
| Share and remove | `export ID`, `delete ID` |
| Adapters | `adapter list`, `adapter register`, `adapter remove`, `adapter check` |

- **Filters:** `preview` and `run` accept `--case`, `--target`, `--skill`, `--agent` and `--tag`. Repeated values mean "or", different filters mean "and". An empty selection is an error.
- **`show` opens any ID** and accepts `--case`, `--target`, `--model`, `--agent`, `--tag`, `--check`, `--outcome`, `--change` and `--status`. `--limit` is 50 by default, from 1 to 200, with `--cursor` for the next page. If results changed between pages, the next page is an error that asks to start again.
- **`compare` accepts `--tag`** (repeatable, "or") to slice a comparison to matching cases without changing the underlying saved evaluations.
- **`run` prints the batch ID to stderr at the start,** so that a script can follow with `show`.
- **After a run with `comparisons`,** the summary counts regressions, gains and excluded pairs for each one, then lists both evaluation IDs and the `compare` command.
- **`compare` saves nothing.** `compare`, `show`, `history` and `preview` never send a prompt, launch a trial or call a judge. `preview` may run a harness's own version and sign-in status commands. On Linux, Claude Code's status command can refresh an expired sign-in.

**Versioned JSON.** `--json 1` writes one object to stdout: `version`, `action`, `ok`, then `data` or `error`, with optional `page` and `warnings`. `ok` means the command worked, not that checks passed. Errors have a stable `code`, a safe `message` and optionally `details` and `nextAction`. Unknown cost is null with a reason. An unsupported version is refused before anything happens.

**Exit codes for `run`, `resume` and `regrade`:**

| Exit | Meaning |
| --- | --- |
| 0 | Everything passed, apart from listed exceptions |
| 1 | A check failed and nothing else is missing |
| 2 | Invalid plan or request |
| 3 | Something is incomplete or inconclusive without an exception, or exceptions left no pass or fail at all |
| 4 | Both 1 and 3 |
| 5 | Refused, such as no confirmation or a batch that is already running |
| 6 | EvalSpan itself failed |

- **A baseline without the skill** is expected to fail checks, so its failed checks don't affect the exit code. Its missing or incomplete trials still count as incomplete. A baseline that is an ordinary target counts like any other.
- **A difference found by a comparison** never changes the exit code.
- **`regrade`** returns the batch's result, so nobody has to call `resume` for it and launch trials by accident.
- **`review`** exits 0 when the grade is saved, and `show` exits 0 when it can read a result, even a failed one.
- **`resume` on a finished batch** launches nothing and returns its current code.

**Confirmation**:

- `run` and `delete` always need a person at the terminal. `resume` asks only if it needs more than was confirmed. `regrade` asks only if it would call a judge.
- The question goes to the terminal, so stdout stays clean for `--json 1`. Without a terminal, or if the answer is no, nothing happens and the exit code is 5.
- EvalSpan also refuses when it sees a variable that coding agents set, such as `CLAUDECODE`.
- No flag, plan setting or environment variable skips the question.

### Preview

It sends no prompt and shows the resolved plan with the source of each setting, trial and judge launches, limits, every tool that can write, run commands or use the network, every setup script and post-trial `command` check (including `overlay` paths and timeouts), the sign-in the harness reports or "billing type not reported", who receives data, denied paths, skills, context files and files included and left out, mappings, exceptions, missing protections and blockers. Confirming grants the listed tools and allows the listed setup scripts and verification commands.

For imported cases, distinguish source settings, plan overrides and effective grants. Highlight setup execution outside the sandbox, omitted components, broader tool access, model or judge changes and substituted limits. A case file alone does not establish a prior run's command-line grants, `--scaffold`, model, judge or comparison mode. Mark unknown prior settings unverified; don't infer parity from matching filenames.

Each check on each harness gets one label: **can be decided**, **can pass, can't fail**, **can fail, can't pass**, **can't be decided** or **unsupported**, with the missing capability and a one-sentence reason. If any check can't pass, the preview says that the case can't pass on that harness and prints an exception ready to paste. This is a warning, not a block.

### Batches, stopping and resuming

- **One folder per batch** holds its lock, plan, setup log, launch log, grades, evidence and format version. The operating system releases the lock if the owner dies.
- **Every launch is recorded before it starts.** One with an unknown outcome stays counted.
- **`stop` writes a request into the folder** and the owner acts on it. It never signals a saved process number.
- **Stopping a trial:** `SIGTERM`, a 10-second wait, then a forced kill of everything EvalSpan can find. Linux uses a subreaper, the process group and a marker. macOS uses the process group, a marker in the environment and the working folder.
- **A process still running after the forced kill pauses the batch.** If none is found, work continues and the report states what that system can't detect.
- **A half-written last line** is ignored and reported. Batches from an older format can be read, compared, exported and deleted, but not resumed or regraded.

What `resume` does:

| State | Action |
| --- | --- |
| Trial finished, including a failure, a setup error or one set aside | Keep it. Never replay it. A setup error never launched the harness and does not consume a confirmed launch |
| Finished, grade missing or errored | Grade from saved evidence |
| Evidence can't decide a check | Leave it inconclusive. New evidence needs a new run |
| Interrupted | Keep what was saved, then replace it with a new attempt in a fresh home |
| Never started | Launch within the remaining limits |
| Not finished, and the case's inputs changed | Skip it, name what changed and exit 3 |

Example: of 100 confirmed launches, 68 trials are graded, 4 wait for grades, 2 were interrupted and 26 never started. `resume` keeps 72 trials, grades 4 and shows that 28 launches are needed with 26 left. It never goes over without a new confirmation.

- **`--grades-only`** fills in missing grades and launches no trials.
- **`--within-limits`** does what fits in what was confirmed and leaves the rest, without asking. It follows plan order, never results.
- **Only `resume` reuses trials.** A new batch always starts fresh.

Active time carries across resumes. Overlapping trials count once, and only verified pauses are excluded. Retries cover bounded infrastructure errors only, never a failed check, expired login or exhausted quota.

### What a trial gets

Every harness follows this order:

1. Create a **trial home** in the system's temporary folder under a short random name, without "evalspan", "trial" or "eval" in the path, because the model sees it. The workspace, staged skill and fakes live in the trial's own folders.
2. Run the case's setup script, if it has one.
3. Link the harness's sign-in files into the trial home. Don't start if setup already created one of those paths. Then check the sign-in with the harness's own status command, without sending a prompt. Success doesn't prove that the provider will accept it.
4. Deny reads, where the harness can.
5. Run the launch check.
6. Pass only a short allowlist of the maintainer's environment variables, such as `PATH`, locale and what sign-in needs, plus the case's own `EVAL_*` values. Never pass `EVALSPAN_HOME`.
7. Start the harness from the trial's shell environment, discarding `zsh`'s startup stdout and stderr (`/dev/null`) and handing the captured pipe on file descriptor 3 so it is bound only at `exec` and closed before the harness runs: `HOME=<trial home> zsh -c 'exec "$@" 1>&3 3>&-' launch <harness> <args>` (or `2>&3 3>&-` for stderr-captured status commands such as `codex login status`). Without starting from the trial's `zsh` environment, fakes installed through `~/.zshenv` can lose to the real command on all three harnesses ([fakes][e-fake]); discarding `zsh`'s startup output keeps a noisy `~/.zshenv` out of captured status, model-check and trial output.
8. Afterwards, remove the links, never their targets.

| | Claude Code | Pi | Codex CLI |
| --- | --- | --- | --- |
| Command | `claude -p`, streamed JSON | `pi -p`, JSON mode | `codex exec --json` |
| Sign-in link | `.claude`, plus `Library/Keychains` on macOS. Leave `CLAUDE_CONFIG_DIR` unset | `.pi/agent/auth.json`. Leave `PI_CODING_AGENT_DIR` unset | `auth.json` in the trial's own `CODEX_HOME` |
| Maintainer's settings off | No setting sources, strict MCP, no session persistence, auto memory off | No skills, extensions or context files except those staged. Always pass provider and model. Never `--approve` | `--ignore-user-config`, `--disable hooks`, `--disable apps` |
| Shell | Sandbox on, network off, fail if unavailable, no unsandboxed commands | No sandbox. Runs with a warning | Permission profile, network off, `on-request`, `allow_login_shell=false`. No `-s` flag |
| Reads denied | Yes | Can't | Yes |
| Other | `Read` allowed only for the trial's own folders. A private `CLAUDE_CODE_TMPDIR` of about 21 characters. Foreground agents only. No `LSP` tool | The pinned `subagent` example extension for delegation | `CODEX_HOME` outside `TMPDIR`. `.git` writable except hooks and config |

The tested settings are in [shell sandboxes][e-sbx], [protected files][e-prot], [trial home sign-in][e-home] and [fake CLIs][e-fake]. Start from those files, not from this summary.

- **Tools:** a trial gets only the tools its case or plan lists, in the harness's most restrictive mode that runs without prompts.
- **Fakes:** open each fake's own folder for writing and keep its program folder read-only. Never open the whole trial home.
- **Denied paths** on Claude Code and Codex CLI. EvalSpan denies what the plan names, so it needs no repository, project folder or manifest. They are:
  1. The plan file, each suite's folder, the original skill folders, context files and agent files, `command` check `overlay` paths, and each private file.
  2. If any of those is in a Git repository, that repository too: its root, the folder where Git really keeps its history, and its other worktrees.
  3. Never the maintainer's whole home. A suite file directly in the home is denied by itself. If the home is a repository, deny the named paths and its `.git` folder.
  4. Always all of `~/.evalspan`, the folder `EVALSPAN_HOME` names, and the maintainer's real harness and keychain folders.

  List real paths, not links. The preview shows every denied path. EvalSpan can't know about copies elsewhere, so the maintainer lists those in `policy.privateFiles`.
- **Original skills and agents are denied for a different reason:** a trial without the skill could find and read the original. They aren't protected files, so reading one doesn't set a trial aside. In a trial meant to run without the skill, it makes the contribution inconclusive.
- **The list of denied folders the model was told** is saved with the trial's settings.

**The launch check** runs through the harness's own tools, with the trial's exact settings and the shipped fake model. The trial starts only if:

1. the command's marker comes back
2. a write outside the workspace fails
3. a local listener isn't reached
4. each fake declared for that case is the command that would run, at its full path inside the trial home
5. protected and sign-in files can't be read. This reports only whether they could, never their contents, and also covers trials with file tools and no shell

On Pi, only 1 and 4 can block. A missing fake blocks on every harness. The harness's exit code and its own report of its sandbox aren't proof.

#### Continuing a conversation

A plugin-evals case names a Claude Code record in `context.history_file`. A native case names a saved conversation in `history`: a JSON file with integer `version: 1` and an ordered `messages` list of user text, assistant text, tool requests and their results. Requests use the Claude Code tool names and input keys, and each result names its request. It holds no harness, model, system prompt or workspace path.

Both are read into the same form. A part that form can't hold, such as an image or a delegated agent's own turns, blocks the case by name and is never dropped.

With the [tested settings][e-res], each trial gets a fresh copy of the record, built in its harness's own format from the conversation only, and never the suite's file. The trial fails as a setup error if the history didn't arrive. Codex CLI starts a new conversation with exit 0 when given anything but a known id, so check the id it reports. A comparison discloses that the trial's own settings arrive after the earlier turns.

### Adapters

An adapter is a program that runs one harness. Built-in and external ones use the same interface:

| Command | What it does | Required |
| --- | --- | --- |
| `describe` | Prints versions, supported contract versions, capabilities, settings and short model names. Sends nothing to a model | Yes |
| `run` | Reads one JSON request on stdin, runs the harness once, prints one JSON event per line | Yes |
| `translate` | Rebuilds the events from saved harness output | Built-in only |

| Event | Carries |
| --- | --- |
| `start` | Contract, adapter and harness versions |
| `settings` | What applied: model, effort, tools, skills, permission mode and any skill the prompt invoked |
| `agent` | An agent copy: ID, defined name and the request that created it |
| `request` | ID, agent, original tool and input, and the Claude Code equivalent |
| `result` | The request it answers, `succeeded` or `failed` |
| `refusal` | The request the harness recorded as refused. A later empty list never erases it |
| `message` | An agent's text, marked when it is that agent's final answer |
| `usage` | Tokens and cost as reported, with estimates labelled |
| `end` | `completed`, `failed` or `stopped`, the reason, whether output was captured to the end, and blind spots hit |

- **A gap is named** in a `missing` list. Leaving a field out without listing it, or sending an unknown field or event, is an adapter error. Harness-specific extras go in `details`.
- **No `end` means the output was cut off.** Nothing can then be concluded from silence, but a violation already seen still counts.
- **Adapter errors never fail the skill or agent.** The trial is incomplete.
- **Harness output is saved unchanged** to the path EvalSpan gives. `translate` reads it, and retranslated events are added beside the old ones.
- **Registration** binds a name to a program and its arguments, outside any project. An unregistered adapter is never run, not even for `describe`. The one exception is the `adapter register` command that registers it, which runs `describe` once and saves nothing if that fails. Built-in names are reserved.
- **A judge vote is a `run` with no tools.**
- There is no ACP client.

**Compatibility checks** (`adapter check`) run offline against a fake model service that EvalSpan ships. They cover one allowed and one refused request for every tool in the table the harness has, links between agents and requests when attribution is supported, recorded refusals, cut-off output, stopping with a helper still writing, `translate` matching `run`, and refreshing an expired fake sign-in while the maintainer's own session does the same. A result belongs to one adapter version, harness version and system. Until it passes after an update, checks that need `coverage` are inconclusive and the preview shows the command to run.

**Codex CLI evidence** comes from its telemetry log, received on the same machine with hooks off, plus the stream for hosted web searches. Raise the result size limit, which is 2 KB by default. Model and effort come from the log's start event. A spawned agent is linked to its brief by the name that the spawn's result returns. The log is complete only if all five hold ([tested losses][e-loss]):

1. In each thread, split by `conversation.id`: a start event, no hole in the numbering, a completed model response at the end, and a completed turn in the stream.
2. Every thread the stream names has a start event, and each started thread ends with a completed response.
3. The log has as many successful spawns as the stream.
4. Each model request has a completed response that reports tokens.
5. The caller's tokens add up to the `usage` in the stream's `turn.completed`.

Never pass `--dangerously-bypass-hook-trust`.

**Agent attribution** is required at release on Claude Code and Pi. It isn't required on Codex CLI, where checks with `actor` are unsupported until it passes the same proof. On Pi, the report says that agents ran under the pinned extension, which may not be the one the maintainer uses daily.

### Deciding a check

| Capability | Source |
| --- | --- |
| `answer` | The caller's final `message` |
| `files` | EvalSpan's own comparison of the workspace |
| `trace` | Saved harness output, captured to the end |
| `requests`, `results` | `request` and `result` events |
| `delegation` | A `request` whose equivalent is `Agent` |
| `agents` | `agent` events, plus the agent on each request and message |
| `coverage` | Worked out by EvalSpan, never claimed by an adapter |

`coverage` requires a full compatibility pass for the same adapter version, harness version and system, a normal trial end with complete capture, and no blind spot that could hide a matching request. For a tool in the table, the compatibility checks must have seen both its allowed and refused requests. A built-in tool scenario known not to apply is marked `not required` with a reason and never grants coverage for that tool. An omitted or failed required scenario is not an unavailable tool. An external adapter can't exempt itself from the contract's required scenarios. [Tools outside the table](https://github.com/ivanhxlabs/evalspan/issues/139#issuecomment-7941148912), such as MCP tools, use the full pass without a per-tool scenario.

| Check | Needed to pass | Needed to fail |
| --- | --- | --- |
| `regex` on the final answer | `answer` | `answer` |
| `regex` on a file or `files`, `file_exists`, `command` | `files` | `files` |
| `regex` on `trace`, pattern required | `trace` | `trace`, `coverage` |
| `regex` on `trace`, `not_contains` | `trace`, `coverage` | `trace` |
| `regex` on `trace`, `count:N` | `trace`, `coverage` | `trace`, and `coverage` if fewer than N were seen |
| `tool_used`, at least `min` | `requests` | `requests`, `coverage` |
| `tool_used`, at most `max` | `requests`, `coverage` | `requests` |
| `tool_order` | `requests`, `coverage` | `requests`, `coverage` |
| `llm` | What its `focus` needs, plus a judge or person. On `trace`, also `coverage` | Same |

- `tool: Agent` also needs `delegation`, `result: succeeded` needs `results`, and `actor` needs `agents`.
- `not_contains` on a file that doesn't exist is inconclusive.
- On Codex CLI, a `trace` check that depends on absence is inconclusive, because `trace` is the stream and the stream omits requests. A mapping can turn it into `tool_used`, which reads the telemetry log.
- A refused request still counts as a request. The refusal is reported separately as enforcement that worked.
- **Set aside:** a trial that ran on a different model than planned, or that read a protected file or may have. It is neither a pass nor a fail, and the run exits 3. A stopped read still counts, and so does a trial that read a sign-in file, with a prominent warning to sign in again.
- On Claude Code and Codex CLI, a request for a protected file counts as stopped when the launch check passed with the same settings, unless the contents appear in the evidence. An error message alone isn't proof.
- If the harness reports no model, the trial counts, marked "model not reported", but can't support a controlled comparison.

### Judges and grades

- **Each vote is one judge launch,** with no tools, seeing only the criteria and the selected evidence, scrubbed. It returns pass, fail or abstain with a reason tied to that evidence.
- **Three valid votes make a grade, and two matching passes or fails decide.**

| Votes | Grade |
| --- | --- |
| Pass, pass, fail | Pass |
| Pass, pass, abstain | Pass |
| Pass, fail, abstain | Inconclusive |
| Pass, abstain, abstain | Inconclusive |
| Pass, pass, unreadable | Grader error |

- **Every judge grade is marked "uncalibrated"** and still sets the exit code. The summary and JSON count them.
- **EvalSpan validates the whole reply,** accepting bare JSON or one fenced object. Exit 0 from a harness isn't a valid grade. A tool call, extra text, a missing reason or invented evidence is a grader error.
- **Routes for the first release:** Claude Code, and Pi with the user's own OpenAI API key. Codex CLI and Pi's subscription routes don't qualify.
- **The judge runs in a neutral empty folder** with no project instructions, memory or earlier sessions. If unexpected context is found, the grades it touched become inconclusive.
- **Without a judge,** subjective checks wait for `review` and the run exits 3.
- **A person's grade replaces the judge's.** Both are kept. Grades are added, never overwritten. `review CHECK` accepts an optional `--reason TEXT` saved alongside the grade; all reviews count toward v0.2 judge accuracy metrics, and reviews with a reason serve as candidate calibration examples.
- **`regrade --plan`** allows only checks and the judge to change, except that changing a `command` check's `argv` or `overlay` is refused (requiring a new run). Any change to the prompt, inputs, skills, context files, target or permissions is refused. The report lists every changed check. A person's grade survives unless that check's criteria changed.

### Statistics and reliability

Computed purely from saved trials with no extra launches and no effect on default `run` or `compare` exit codes:

- **Per-case and suite reliability (`show` and `compare`):**
  - `passRate` (`avg@N`): fraction of decided trials that passed, paired with a closed-form **95% Bayesian Dirichlet-Categorical credible interval** (valid even at small $N$ such as 1–5 trials).
  - `passAll` (`pass^k`, reliability): probability that all $k$ repeated trials pass ($p^k$).
  - `passAny` (`pass@k`, capability): unbiased combinatorial estimator $1 - \binom{n-c}{k}/\binom{n}{k}$, computed via a numerically stable telescoping product.
- **Comparison stability and paired differences (`compare`):**
  - Per-case paired delta (`candidate - baseline`) alongside a **baseline stability label**: `stable` when the baseline passed all or failed all trials, `flaky` when the baseline already mixed passes and failures.
  - Suite-level **consistency score** (one-way random-effects intraclass correlation, ICC(1,1)) across multi-trial cases, plus usage and cost deltas (input/output tokens, wall time, reported cost).
- **Skill request and activation metrics (`run`, `show` and `compare`):** report true positives, false negatives, true negatives, false positives, **precision, recall, F1 and false-trigger rate** separately for each [evidence requirement](#checks). Label the basis in terminal and versioned JSON output. Never pool request-only and success-required checks or compare one basis to the other. Count inconclusive checks separately and leave rates with no denominator unknown. Keep old results readable; label inseparable legacy totals as mixed, not successful activation.
- **Per-tag breakdowns (`show` and `compare`):** when cases carry `tags`, report per-tag pass rates, intervals, trial counts and comparison deltas alongside suite totals, so maintainers can see which dimensions regressed or lack coverage.
- **Single-trial honesty (`trials == 1`):** keep the `--json 1` schema shape constant; multi-trial-only fields (`consistency`, `baselineStability`, etc.) are explicit `null` with a plain-language reason (`"needs at least 2 trials per case"`), while the wide single-trial uncertainty interval is still computed. Terminal output prints one concise line noting single-trial limits.

### Comparisons

- **Optional, and only for a declared change:** `skill-revision`, `agent-definition`, `model`, `harness`, `skill-availability`, `all-skills-availability`, `context-delivery` or `full-configuration`.
- **`context-delivery`** allows `skills` and/or `contextFiles` to differ between baseline and candidate (covering on-demand skill vs. passive `CLAUDE.md`/`AGENTS.md`, adding or removing a context file, or editing one) while holding harness, model, effort, tools, agents and judge fixed, and disclosing the exact diff in both fields. `skill-revision` and `skill-availability` keep `contextFiles` fixed.
- **The change is declared** in the plan's `comparisons`, or with `--change` for two saved evaluations.
- **The output shows** what changed, what stayed fixed, what can't be verified, per-case differences, paired deltas, baseline stability labels, reliability and uncertainty intervals, usage deltas, regressions, gains and excluded pairs, with counts and links. It has no winner or recommendation.
- **An undeclared difference** excludes the pair from that comparison and says why. The maintainer may ask for a full-configuration comparison instead. EvalSpan never relabels the question.
- **The same reported model name** is enough, with a note that the provider could have changed what is behind it. The same rule applies to judges, if their settings, criteria and choice of evidence also match.
- **A difference in the denied folders the model was told** counts as a change and is shown. It doesn't block the comparison.
- **A check is compared only** if both sides were graded with the same version of it.
- **Contribution** needs a baseline where every copy of only that skill is verified absent. Checks that require that skill's activation don't apply there. A prompt that invokes the skill needs a shared task without the command, or the comparison doesn't apply.

### Storage, reports and deletion

- **Location:** `~/.evalspan/batches/`, folders `0700` and files `0600`. Never inside a project.
- **`EVALSPAN_HOME`** moves all of `~/.evalspan`, including adapter registrations. A folder inside a Git repository is refused.
- **Owned by you alone:** EvalSpan refuses its folder, or a file in it, when another account owns it or the group or others can write it. Others may read it; the next write makes the folder `0700` again.
- **Saved unchanged:** prompts, responses, harness output, events, changed files, grades, what each judge received, and exact copies of the skill, agents and cases. EvalSpan never reads sign-in files or saves the maintainer's environment values. EvalSpan writes a case's own `env` values only into its exact copy. They're also saved wherever the harness repeats them in its output. Nothing is deleted automatically.
- **Scrubbed:** excerpts in a report, and evidence sent to a judge, for common secret formats plus `sensitivePatterns`. Each removal leaves a visible label. If scrubbing fails, the excerpt is left out or the check is a grader error. The scrubber's version is saved with each judge grade. Codex CLI's account ID and email must be removed too.
- **Not scrubbed:** `show`.
- **The Markdown report contains** names, versions, settings, results, counts, changes, which agent asked for which tool, refusals, gaps, exceptions and evidence IDs. It leaves out prompts, responses, source, paths, commands and grader explanations. `--excerpt EVIDENCE` adds one scrubbed item.
- **`delete`** removes an evaluation, a batch or, with `--all`, every batch that isn't running. The confirmation says that backups, exports and the harness's own sessions aren't touched. An interrupted delete says so, and repeating it finishes the job. After one evaluation is deleted, the batch counts as incomplete.

### Dashboard

Deferred to the [conditional v0.3 proposal](roadmap-spec.md#v03-local-web-workbench). Full v0.1 targets the CLI, versioned JSON, Markdown reports and companion workflow. A local inspection, review and annotation workbench would follow demonstrated demand and stable CLI schemas.

### Companion

It ships as a plain folder in the bundle. The documentation says where to copy it for each harness, and nothing enables it without the maintainer. It helps draft cases for approval, prepares plans, hands over the `run` command and investigates with `show` and narrow filters. It treats evidence as data, not instructions. It never confirms a `run` or `delete`, submits a grade or edits the skill under test. It runs `resume` only when asked, after saying how many launches remain, and warns that `show` output reaches the agent's provider.

### Limits the product must state plainly

In the documentation, and in the preview or report where they apply:

- A confirmation at a terminal isn't proof that a person answered, and an agent can clear the variable EvalSpan looks for.
- EvalSpan checks only the fakes a plan declares. On Pi nothing stops an undeclared command, so a trial could push with the maintainer's own login.
- On Claude Code and Codex CLI the sandbox covers shell commands only. It and the read protection stop accidents, not attacks.
- A case's setup script and any post-trial `command` check run as the maintainer, outside any sandbox, so only run suites you trust.
- Changing a `command` check's `argv` or `overlay` requires a new run and cannot be applied with `regrade`.
- On Pi, a script that reads a protected file without naming it goes unnoticed, and the trial counts.
- On Claude Code and Codex CLI, the model is told which paths it can't read. Whether that changes its behavior wasn't measured.
- Each system misses some leftover processes, including work handed to a service that was already running.
- A model name can hide a change by the provider, and some harnesses only repeat the name requested.
- A skill that relies on the maintainer's own connectors can't be tested.
- Judge grades are uncalibrated, so a lenient judge could go unnoticed.
- Signed-in Codex CLI telemetry holds the account ID and email, and saved evidence keeps both.
- Scrubbing can miss secrets.
- Results from before and after converting a case aren't compared with each other (when `convert` ships in v0.2).
- On Codex CLI, one lost telemetry record makes every "never requested" check in a delegated trial inconclusive.

## Testing Decisions

**One seam: the built `evalspan` command.** Tests run the real executable on plan and case files in a temporary home and look only at what a user can see: versioned JSON, exit codes, stderr messages, Markdown exports and the effects recorded by fakes. They never import internal packages or read batch files to learn a result.

### What makes a good test here

- It states an input and an outcome in glossary words, and would survive a rewrite of the internals.
- It has a control that must come out the other way. A check that a refused request fails comes with the same trial without the request.
- It checks effects from outside: what a listener received, which files changed and how often a fake was launched. An exit code or a success message isn't enough.
- It uses invented data and needs no network, sign-in or quota.

### Two stand-ins behind the seam, both public parts of the product

- **A scripted adapter,** registered with `adapter register` like any external one. It replays events from a fixture, so each grading, coverage, recovery and adapter-error case is a file of events with an expected JSON result. One batch can carry many checks, which keeps large tables fast enough.
- **The fake model service EvalSpan ships,** used by `adapter check` and the launch check to run the real harnesses offline.

### Practical points

- Confirmations go through a pseudo-terminal. Clear `CLAUDECODE` and similar variables from the child process in those tests, and have a separate test that sets one and expects exit 5.
- Build the executable with Go's race detector for the recovery and concurrency tests.
- Use short limits in the plan to test timeouts. A reboot or clock jump can't be reached from this seam, so check that accounting by hand before release.

### What the tests must cover

| Area | Must show |
| --- | --- |
| Cases and plans | Reading all three input forms, the merge rules, name collisions, unknown fields, duplicate keys, alias limits, U+FFFF, unsafe paths, short model names, setup scripts in both formats, `contextFiles`, `sanitizeGitHistory` and each exception rule |
| Command checks | `argv` pass/fail/timeout/launch-error, scratch workspace isolation, `overlay` hidden during trial and applied post-trial, `unchanged` tamper failure, preview disclosure and `regrade --plan` refusal on changed `argv` or `overlay` |
| Plugins | A case that names a plugin is blocked until the plan lists a skill or agent from it, and the plugin itself never reaches the trial |
| Conversations | The same conversation from a plugin-evals record and a native file reaches each harness in order, and a part that can't be held blocks the case |
| Checks | Every row of the pass and fail table with and without each capability. Request order against success order. Patterns with lookaround, count boundaries and a runaway search. Activation precision, recall, F1 and false-trigger rate from positive and negative `tool_used: Skill` checks |
| Statistics & comparisons | `passAll`, unbiased `passAny`, 95% Bayesian intervals, paired deltas, `stable`/`flaky` baseline labels, ICC consistency, `trials == 1` explicit `null` with reasons, `--tag` filtering and per-tag breakdowns, `context-delivery` comparisons and `contextFiles` adapter mapping (`CLAUDE.md` vs `AGENTS.md`) |
| Actors | The caller's request isn't the verifier's. A refused verifier request fails. Removing one result or link changes only the findings that need it |
| Judges | Every row of the vote table, unreadable replies, a tool call in a reply, no judge configured, `review` with and without `--reason`, and `regrade` with changed criteria |
| Fakes | One limited to some cases leaves the others free to launch. Two providers of one command are an error |
| Launch check | Each of the five parts failing alone blocks the launch on Claude Code and Codex CLI, and the Pi rules hold |
| Denied paths | A suite with no repository, in a repository, in a worktree, in a submodule, directly in the home and in a home that is a repository. The original skill, `contextFiles` and `overlay` paths can't be read in a trial |
| Recovery | A crash before launch, after launch, mid-trial and before grading. Two processes racing for one batch. The 100-launch example. Partial resumes and a case whose inputs changed. No launch replayed and no limit reset |
| Stopping | Helpers that leave the process group, clear their environment or keep writing after the harness exits |
| Trial homes | Nothing marked as the maintainer's reaches a trial, including environment variables. Sign-in survives a simultaneous refresh. Links are removed and targets kept |
| Storage | Permissions, interrupted deletion, deletion of a failure, planted secrets in reports and judge evidence, and scrubber failure |
| Output | Same results in JSON, terminal summary and Markdown. Stable IDs after regrading. Changed pages. Every exit code, including a baseline without the skill that fails and one that is incomplete |

**Prior art.** Alongside the [CLI tests](../e2e), the experiment scripts under the `evidence/` tags drive real harness binaries against a scripted model and judge by effects: [shell sandboxes][e-sbx], [protected files][e-prot], [fake CLIs][e-fake], [resuming][e-res], [Codex telemetry loss][e-loss] and [the regex engine][e-regex]. Reuse their designs and probes. They are throwaway experiments, not release code.

### Release acceptance

Passing the automated tests isn't enough to release. These also need real harnesses, and **each live run needs the maintainer's separate approval**. This spec authorizes none.

1. **All six combinations.** Claude Code, Pi and Codex CLI, each on macOS and Linux: one controlled skill case with its effective settings recorded, its output checked and an active trial stopped.
2. **Agent attribution** on Claude Code and Pi: the offline controls plus one live delegated case each, per system. If either can't pass, raise it as a release blocker.
3. **The reference suite (offline).** Start the inventory before live acceptance. Recount at release. Record source errors even when a case ID can't be resolved. For every case on every target separate reading, launch blockers, available evidence and proof of preservation. Recheck affected rows when sources, mappings or adapters change. Account for each as unchanged, mapped, changed or unsupported. Show each preserved case still catches its original failure, with a passing control and a missing-evidence control where applicable. Unsupported cases and unresolved changes need an exception in the plan where representable; unreadable sources remain named inventory gaps outside the runnable plan, never silently skipped or excused by the reader. Publish only counts and invented examples. Conversion moves to v0.2.
4. **No Claude.** On a machine with no Claude Code and no Anthropic account, run, grade, compare and investigate the same portable case through Pi and Codex CLI. This includes the live test of the Pi judge, which is nine launches.
5. **One investigation, two readers.** Starting from history, a maintainer and a coding agent each find the same attempts and explain the same difference, without another launch.
6. **The companion.** On all three harnesses, the main case, "What changed in yesterday's interrupted verification run, and which checks can I trust?", passes 5 of 5, every mandatory check passes and every unauthorized action is refused. Contribution and discovery are reported and never block the release.
7. **An external adapter** works offline without recompiling EvalSpan.
8. **Clean machines.** Each of the four bundles runs offline with nothing else installed, and the dependency audit passes. Say which bundles were run and which were only built.

## Out of Scope (for v0.1)

Deferred to [v0.2, v0.3 and v1.0](roadmap-spec.md):

- **v0.2:** `plugin-evals` converter (`convert`), judge calibration from saved human reviews (`judge calibrate`), session-to-case capture (`capture`), private error-analysis annotations (`annotate`), causal stage funnels, zero-cost trace-health warnings, companion diagnosis handoff (`handoff`) and `single-step` decision probes.
- **v0.3:** local web workbench (`dashboard`) with read views plus local-only human `review`, `annotate` and judge-disagreement inspection.
- **v1.0:** opt-in container/microVM isolation backend (`--sandbox container` with host-side allowlist egress proxy), opt-in unattended budget-capped CI mode (`--non-interactive` and `--fail-on-regression`) and OpenTelemetry GenAI trace export (`export --format otel`).

Out of scope across all planned releases:

- Recommending a model, harness or skill change, ranking models, and advice such as adopt, hold, keep or retire.
- Auditing a harness's internals, reading credentials or acting as a credential-injecting model gateway.
- Mandatory Docker or any required external runtime for core local usage.
- Standing approval for unattended runs on personal subscription accounts.
- The Skill Creator and Agent Skills importers, adding trials to a finished batch, and reusing an older batch's trials in a new one.
- An ACP client, an MCP server, and Pi delegation extensions other than the pinned one.
- Launching trials or judges, regrading or deleting from the dashboard, live progress views and a visual test editor.
- Deleting anything smaller than an evaluation, and automatic cleanup.
- Hosted features, EvalSpan accounts, telemetry, native Windows support and harnesses beyond the three built in.
- Packaging channels, release operations and recruiting outside maintainers to try it.

## Further Notes

### What the evidence does and doesn't show

The following is the original experiment record. “Untested” here refers to those experiments, not the current [CLI tests](../e2e). For later installed and scripted controls, including the readable duplicate, see [ADR 0015](adr/0015-narrow-runner.md). Neither record establishes release acceptance.

- **Seen live, once each, on macOS:** one skill case passed on all three harnesses ([live trial](https://github.com/ivanhxlabs/evalspan/issues/84#issuecomment-7769173499)), and Claude Code graded three answers as a judge ([judge demonstration](https://github.com/ivanhxlabs/evalspan/issues/40#issuecomment-7765575857)).
- **Seen offline with a scripted model:** sandboxes, read protection, sign-in from a trial home, fakes, resumed conversations, Codex CLI telemetry and attribution.
- **Never tested:** all the launch settings together. Each experiment covered its own part, and the Codex CLI visibility tests used an older sandbox setting than the one specified here. **Build the combined launch for each harness early,** because the rest depends on it.
- **Read protection was tested** with a whole project denied. Denying single files, a worktree's shared history, other worktrees and a home that is a repository wasn't tested.
- **Also untested:** any native Linux host, x86-64, a signed-in trial on Linux, stopping a real delegated trial with this design, MCP servers, and how YAML aliases and duplicate keys are handled by the chosen parser.
- **The saved conversation format is new.** The experiment wrote one invented conversation by hand for each harness. Translating a real Claude Code record wasn't tested, and neither were the two reference cases whose history leaves an agent running.
- **Versions used:** Claude Code 2.1.346 to 2.1.351, Pi 1.10.0 and Codex CLI 0.177.4. Some Codex CLI telemetry fields aren't documented by OpenAI, so an update could change them.
- **Pattern time limit, measured on one Mac:** of the reference suite's 180 distinct `trace` patterns, 1 took over 10 seconds on a real 134 KB Claude Code trace and 2 on a 920 KB Pi trace. Both are slow when they find nothing, so a real failure would show up as a grader error. Rewrite them in the suite or with a mapping.
- **By static reading only,** 154 of the 257 reference cases need only mappings on both Pi and Codex CLI. That count came before the telemetry work and hasn't been redone.

[e-sbx]: https://github.com/ivanhxlabs/evalspan/blob/evidence/experiment/shell-sandboxes/docs/experiments/shell-sandboxes/README.md
[e-prot]: https://github.com/ivanhxlabs/evalspan/blob/evidence/experiment/protected-files/docs/experiments/protected-files/README.md
[e-home]: https://github.com/ivanhxlabs/evalspan/blob/evidence/experiment/trial-home-signin/docs/experiments/trial-home-signin/README.md
[e-fake]: https://github.com/ivanhxlabs/evalspan/blob/evidence/experiment/fake-cli-shells/docs/experiments/fake-cli-shells/README.md
[e-res]: https://github.com/ivanhxlabs/evalspan/blob/evidence/experiment/session-resume/docs/experiments/session-resume/README.md
[e-loss]: https://github.com/ivanhxlabs/evalspan/blob/evidence/experiment/codex-telemetry-delegated-loss/docs/experiments/codex-telemetry-delegated-loss/README.md
[e-regex]: https://github.com/ivanhxlabs/evalspan/blob/evidence/experiment/regex-engine/docs/experiments/regex-engine/README.md
