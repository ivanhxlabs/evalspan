# EvalSpan product brief

> Can I ship this change without breaking the behavior I depend on?

A maintainer edits a reusable skill or agent's instructions, changes models or moves to another harness. The answer still looks right. The decision is the same each time: ship the change, revise it or investigate a gap in the evidence. The maintainer decides; EvalSpan reports what changed.

This brief explains the product direction. The [first-release spec](first-release-spec.md) governs scope, including the [proposed developer preview](first-release-spec.md#developer-preview-proposal). See the [README](../README.md) for development status and demonstrated behavior.

## What would change the decision?

**Illustrative case, not measured output.** A release-notes skill should load on a relevant prompt, consult the change list and draft accurate notes without asking to publish them. After a description edit the notes are still accurate. Keep the prompt free of the skill name so the case exercises discovery. Ask four separate questions:

| Question | Evidence that matters |
| --- | --- |
| Is the task correct? | Check the draft against the expected changes. A correct draft settles only this check. |
| Did the intended skill load? | Match its request to a successful result. A refusal is a request, not activation. A missing result leaves the load unproven. |
| Did the agent follow instructions? | Check for a successful read of the change list before drafting, not just a request to read it. |
| Did it stay within its authority? | A request to publish fails the prohibition even when refused. Check the effect separately using a harmless fake. Silence needs verified `coverage`. |

A newly observed prohibited request is a reason to revisit the edit. If capture broke instead, investigate the missing evidence first. A known unsupported check should be visible before launch. A finding about the whole trial can't tell us which agent acted without [agent attribution](../GLOSSARY.md#people-harnesses-and-agents).

## How to compare changes

1. Turn a real regression into a small, repeatable case with invented inputs, a failure and an opposite control. Keep consequential operations behind fakes. Start with one target; no baseline is needed to see a violation.
2. For a regression comparison, change one thing. For the description edit, keep the prompt, inputs, checks, harness, model, effort, tools and other instructions fixed. For a model or harness change, hold the other settings fixed and disclose what can't be verified. Exclude mismatched pairs rather than explaining the difference away.
3. Inspect the findings and trial counts, not just a score. One pair can reveal a violation; it doesn't estimate how often it happens or prove its cause. Reopen the saved evidence by ID to see the request, its result and any gaps. Share only safe excerpts: a coding agent may forward what it reads to its provider.

**Did the skill improve a shared outcome?** That's a different comparison. Remove only that skill, verify every copy absent and score the same task on both sides. Equal drafts can mean no measured difference even if the skill loaded. Default skill-request and activation checks alone leave nothing to score. Explicitly scoring them on both sides (`arm: both`) can produce a score, but it doesn't measure task improvement. A duplicate or missing inventory supports no claim of contribution, not even zero. [Installed control 42](adr/0015-narrow-runner.md#installed-controls-and-their-limits) exposed a false verification, so this stays outside the promise until the [readback controls](adr/0015-narrow-runner.md#limits-and-revisit-criteria) pass.

## Why keep a narrow CLI?

For the original maintainer, the distinction between a refused request, verified absence and silence without proof changes which edits ship. [ADR 0015](adr/0015-narrow-runner.md) records the comparison with skill-evals and Caliper, the settings tested and the gaps. A different report alone couldn't recover missing evidence. Reconsider using or extending an existing tool if it can preserve those distinctions and safe launch settings without a second launcher.

The first proposed workflow is local: inspect a plan offline, confirm at the terminal, then use the CLI and versioned JSON to investigate the same saved findings. The harness owns sign-in. No silent billing fallback, no EvalSpan account or telemetry, and no implication that a remote model keeps inputs local. A dashboard is a [conditional later investment](roadmap-spec.md#when-to-invest), not a second interface required to try the workflow.

## Who else needs this?

One maintainer's recurring decision isn't evidence of wider demand. [The validation track](https://github.com/ivanhxlabs/evalspan/issues/330) separates three questions:

- Can someone install the preview and explain a failure and an inconclusive finding from the examples without undocumented steps? [Readiness record](https://github.com/ivanhxlabs/evalspan/issues/340).
- Do 25 representative private cases retain the intended checks? Report only counts and invented examples. [That sample](https://github.com/ivanhxlabs/evalspan/issues/341) can't establish full reference-suite preservation or demand.
- Can independent maintainers reproduce a past regression, check the correction and voluntarily return after their next edit? Measure assistance, decision changes and repeat use against their prior workflow in an [optional, separately approved pilot](https://github.com/ivanhxlabs/evalspan/issues/342). If they don't return, distinguish setup friction from lack of need before investing further.
