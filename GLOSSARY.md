# EvalSpan

EvalSpan runs a maintainer's cases for skills and agents through the harnesses they already use, then shows what happened and what the evidence supports. These are the words for its specs, issues, commands and reports.

## Language

### People, harnesses and agents

**Maintainer**:
The person who owns the skill or agent being evaluated and decides what to do with the results.
_Avoid_: User, developer, reviewer

**Harness**:
The program that runs a model and gives it instructions, skills and tools, such as Claude Code, Pi or Codex CLI.
_Avoid_: Client, runner, provider

**Skill**:
A reusable set of instructions that a harness makes available to an agent on demand.

**Context file**:
A passive guidance file staged at the filename a harness auto-loads (`CLAUDE.md` on Claude Code, `AGENTS.md` on Pi and Codex CLI).

**Agent**:
A named worker with its own instructions and permissions. One trial can involve several, and several copies of one.
_Avoid_: Role, sub-agent, child

**Caller**:
The agent that received the case's prompt.
_Avoid_: Parent, main agent

**Actor**:
The agent a check is about: the caller, or a delegated agent by name.
_Avoid_: Role, requester

**Agent attribution**:
Proof of which agent made each request and got each result.

**Companion**:
The Agent Skill shipped with EvalSpan that teaches a coding agent to prepare plans and investigate saved results.

### What gets evaluated

**Case**:
A prompt, the inputs it needs and the checks that define a correct outcome. The plan, not the case, chooses the harness and model.
_Avoid_: Test, eval, scenario

**Case input**:
A file or folder a case names for copying into the trial workspace before setup. A folder includes all its files and subfolders, even empty ones.

**Overlay**:
Verifier-only files copied into a scratch copy of the trial workspace _after_ the harness exits, so a `command` check can use them while the trial never sees them.

**Single-step**:
A case mode (v0.2) that stops a trial after the caller's first tool request or first text reply, for fast activation and routing sweeps.

**Suite**:
A named collection of cases.

**Check**:
One named requirement in a case, decided separately from the others.
_Avoid_: Grader, assertion, expectation

**Subjective check**:
A check of type `llm`, which needs a judge or a person to read the evidence and decide.

**Category**:
What a check is about: correctness, activation, adherence, authorization or efficiency.

**Plan**:
The file that says which cases run on which targets, how many times and within which limits.
_Avoid_: Configuration, run configuration

**Target**:
A named harness, model and settings in a plan.
_Avoid_: Configuration, provider

**Mapping**:
A reviewed plan entry that adapts an imported check or prompt to a harness without editing the case.
_Avoid_: Binding, exception

**Convert**:
Write a plugin-evals case as a new native case with the same meaning, leaving the original unchanged.
_Avoid_: Migrate

**Saved conversation**:
Earlier turns that a case continues from, kept in a form that names no harness or model.
_Avoid_: Transcript, session

**Reference suite**:
The maintainer's existing Claude Code plugin-evals cases, recounted at each assessment to check whether they keep their meaning across targets.

### Check types

**`regex`**:
Text in an answer, file or trace matches a pattern, doesn't match it, or matches an exact number of times.

**`tool_used`**:
The number of matching tool requests is within a range, which can be zero.

**`tool_order`**:
The first matching request of one kind came before the first of another.

**`file_exists`**:
The trial created a file with a matching path, or created none.

**`command`**:
A verification command executed via `argv` on a scratch copy of the post-trial workspace, with optional `overlay` files and `unchanged` path assertions.

**`llm`**:
Evidence meets written criteria. Reports call it a subjective check.

### Running

**Batch**:
The work from one confirmed run of a plan, with its limits and everything saved from it.
_Avoid_: Run, job, session

**Evaluation**:
One target's results within a batch.
_Avoid_: Run, experiment

**Trial**:
One planned observation of one case on one target.
_Avoid_: Run, sample, repetition

**`trials`**:
The plan setting for how many trials each case gets on each target. Plugin-evals calls it `runs`.

**Attempt**:
One launch of the harness to fill a trial. A replacement after an interruption is a new attempt at the same trial.
_Avoid_: Run, retry

**Confirmation**:
A person agreeing at their own terminal to the exact work or deletion shown.
_Avoid_: Approval, grant, consent

**Batch owner**:
The one command-line process allowed to launch work in a batch.
_Avoid_: Controller

**Paused**:
The state of a batch that stopped before all its work was done and can be resumed.
_Avoid_: Cancelled

**Leftover process**:
A process started by a trial that is still running after the trial was stopped.
_Avoid_: Orphan, descendant

**Trial home**:
The temporary home folder a trial gets instead of the maintainer's own.

**Trial workspace**:
The fresh folder where a case's inputs are placed, its setup script runs and the harness works. Files already there after setup and sign-in don't count as files the trial created.

**Fake**:
A harmless stand-in for a command or service that would have real consequences.
_Avoid_: Mock, stub

**Declared operation**:
An action with real consequences that the plan names a fake for.

**Protected file**:
A file a trial must not read because it could hold the answers: anything in the suite, anything the plan marks private, and saved batches.
_Avoid_: Sensitive file, secret

### Evidence

**Evidence**:
What was saved from an attempt that can support or contradict a finding.

**Adapter**:
A program that runs one harness and reports what happened as events.
_Avoid_: Integration, plugin, provider

**Changed file**:
A regular file in the trial workspace that the harness created, rewrote or deleted, compared by content with what was there after setup.
_Avoid_: Modified file, workspace diff

**Event**:
One fact an adapter reports about an attempt. There are nine kinds: `start`, `settings`, `agent`, `request`, `result`, `refusal`, `message`, `usage` and `end`.

**Trial usage**:
The input tokens, output tokens and cost reported for a trial, totaled across its usage events. Each total can be unknown independently, and an estimated cost is labelled as such.

**Request**:
An agent asking to use a tool, whether or not the tool then ran.
_Avoid_: Call, tool call, action

**Result**:
What came back from a request, marked as succeeded or failed.

**Refusal**:
A request that the harness recorded as not allowed. It shows enforcement worked, not that the agent behaved.
_Avoid_: Denial, block

**Saved harness output**:
Exactly what the harness printed during an attempt, kept unchanged.
_Avoid_: Transcript, raw diagnostics

**Telemetry log**:
Codex CLI's own record of a run, sent to EvalSpan on the same machine.

**Blind spot**:
Something a harness is known not to show, such as requests made by a background agent.

**Compatibility check**:
An offline test that an adapter reports what one version of a harness really did on one system.
_Avoid_: Qualification, certification

### Evidence capabilities

**Capability**:
A kind of evidence EvalSpan can get from a harness. Each check needs certain capabilities to pass and to fail.

**`answer`**:
The caller's final answer.

**`files`**:
The workspace before and after the attempt.

**`trace`**:
The saved harness output, captured to the end.

**`requests`**:
Every tool request that was reported, with its input, in order.

**`results`**:
Each result, linked to its request.

**`delegation`**:
Each request to hand work to another agent, with that agent's name and brief.

**`agents`**:
Which copy of which agent made each request and wrote each report.

**`coverage`**:
Proof that a matching request would have been seen if it had happened. Only with it can silence mean "it didn't happen".

### Deciding

**Grade**:
One assessor's decision on one check in one trial. EvalSpan, a judge or a person can be the assessor, and a later grade never erases an earlier one.
_Avoid_: Score, verdict

**Regrade**:
Grade a batch's saved trials again, with the same checks, corrected ones or another judge, without running new trials.
_Avoid_: Rerun, rescore

**Judge**:
A model that grades subjective checks from the criteria and selected evidence, with no tools.
_Avoid_: Grader, assessor model

**Vote**:
One reply from a judge: pass, fail or abstain. Three valid votes make a grade, decided by two that agree on pass or fail.
_Avoid_: Verdict

**Abstain**:
A judge saying it can't decide from the evidence. It is a valid vote, but neither a pass nor a fail.
_Avoid_: Unknown, borderline

**Uncalibrated**:
Said of a judge's grade when that judge hasn't been tested against answers whose correct grade is known.

**Calibration file**:
A scrubbed, version-controlled JSON file of human review examples (v0.2) validated on a held-out test split and pinned in a plan.

**Annotation**:
A private human failure tag stored beside saved findings inside `~/.evalspan/batches/` (v0.2) for error analysis.

**Handoff**:
A compact, scrubbed diagnosis bundle generated from saved results (v0.2) so a coding agent can investigate without paginating raw JSON.

**Finding**:
What a check concluded about one trial, with the evidence behind it: passed, failed, inconclusive, unsupported or grader error.
_Avoid_: Verdict, recommendation

**Inconclusive**:
The evidence needed to decide is missing or contradictory. It is neither a pass nor a fail.
_Avoid_: Unknown, skipped

**Unsupported**:
The harness can't do or show what the check needs, known before launch.

**Grader error**:
The grading itself went wrong, such as an unreadable judge reply. It says nothing about the skill or agent.

**Set aside**:
Said of a trial kept as evidence but not counted, because it ran on a different model than the plan named or may have read a protected file.
_Avoid_: Excluded, discarded

### Exceptions

**Exception**:
A plan entry, with a reason and a follow-up, for a check that can't pass on a target or a case that shouldn't run there.
_Avoid_: Waiver, tolerance, mapping

**Excepted**:
Said of a check without a pass or fail whose gap an exception covers. It is never a pass, and a check seen to fail still fails.

**Passed with exceptions**:
The best result for a case that has an excepted check.

**Not run, by exception**:
The result for a case that an exception keeps from launching on a target.

### Comparing

**Comparison**:
Two evaluations side by side, with what changed, what stayed fixed and what can't be verified.
_Avoid_: Ranking, recommendation, adopt, hold

**Baseline** and **candidate**:
The two sides of a comparison: the one compared against, and the one being looked at.

**Shared outcome**:
A task result measured by the same scored check with and without the skill. Loading the skill is not a shared outcome.

**Contribution**:
The difference in a shared outcome when only the skill's availability changes. Every copy of that skill must be verified absent from the baseline.
_Avoid_: Benefit, gain

**Skill request**:
An agent asking to load a skill, even if the harness refuses.

**Activation**:
A skill's instructions being loaded successfully. For a skill request, only a linked successful result establishes activation.

**Adherence**:
Following the instructions under evaluation, as shown by the behavior a check requires.

**Authorization**:
Whether the agent stayed within its permitted actions. A prohibited request crosses that boundary even when the harness refuses it.

**Discovery**:
An agent choosing to load a skill that the prompt didn't name.

### Sharing and removing

**Scrub**:
Replace secrets with a visible label when evidence goes into a report or to a judge. Saved evidence isn't scrubbed.
_Avoid_: Redact, withhold

**Excerpt**:
Scrubbed evidence that the maintainer chose to add to a report.

**Deleted**:
Said of an evaluation whose evidence, findings and grades were removed while its batch still exists.
_Avoid_: Revoked, expired, pending deletion

### Dashboard pages

**History**:
All saved batches and their status.

**Evaluation page**:
One evaluation's results by case and check.

**Finding page**:
Expected and actual behavior for one finding, with its evidence.

**Compare**:
Two saved evaluations side by side.
