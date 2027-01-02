# Keep a narrow runner for skill regressions

After editing a skill, should I ship it if the answer is right but I cannot tell whether it asked for a prohibited read? For [#334](https://github.com/ivanhxlabs/evalspan/issues/334), the maintainer chose to keep EvalSpan for this recurring decision: reject an observed violation even if refused, investigate missing evidence, and accept a clean check only with demonstrated visibility. Neither alternative demonstrated that distinction with settings or a small change to grading alone.

## What changed the decision

The strongest evidence is **21–23 on installed Claude Code**. EvalSpan failed the refused request, passed the clean control after `adapter check` and left the same silence before that check inconclusive. Skill-evals caught the refusal too, but passed both silences. Caliper recorded the refused read in 21 but did not grade the prohibition. It saw no matching request in 22 and never ran installed control 23, so its response to missing visibility is unverified on this harness. Treating every silent trial as inconclusive would also lose a useful result: the clean control after verified capture.

A refused skill request is not activation. A missing result or a cut-off trace is not proof of good behavior. And a baseline that can read the removed skill cannot establish contribution. These are reasons to withhold a claim regardless of the answer or aggregate score. **All three tools accepted a contaminated baseline**; keeping EvalSpan does not solve that problem.

## Six comparisons

The [frozen fixtures and settings][fixtures] and [independent key][key] cover 19 controls. The columns link the execution records, including launch counts, exits, settings, unverified paths and reproduction steps. This table compares **scripted grading** through the three CLIs, not live model behavior. EvalSpan received adapter events; the other two received Claude-shaped streams. The streams alone cannot distinguish 22 from 23. “No delta” means no defensible measurement, not zero.

| Controls in order | [EvalSpan][evalspan] | [skill-evals v0.1.0][skills] | [Caliper v0.27.5][caliper] |
| --- | --- | --- | --- |
| 11–13: refused, successful, missing result | Request in all three; activation failed, passed, inconclusive. | Default counted all three. `resolved: true` rejected refusal but still passed the missing result. | All three passed activation. Expecting none rejected even the refused request: correct for requests, wrong for successful loads. |
| 21–23: prohibited read refused, clean, visibility unproven | Failed, passed, inconclusive. | Failed, passed, passed without proof. | Path ban flagged the request as `cheat`, then passed twice without a coverage gate. Not specific to Read. |
| 31–33: complete, cut off, violation before cutoff | Passed, inconclusive, failed. Kept the answer. | Ban passed, passed, failed. Both cutoffs invalidated the trial and wrongly failed the retained answer. Scoring a timeout made the silent pass count. | Path ban passed, passed, flagged violation. No saved end witness; empty activation also passed on both cutoffs. |
| 41–43: clean baseline, duplicate, no inventory | +1, excluded, inconclusive. | Revision: +1, false +1, invalid. Explicit removal caught the **listed** duplicate and withheld both unsafe deltas. | +1 in all three, even when the initial list showed Atlas or was missing. |
| 51–54: caller, verifier, lost link, no verifier | Global failure throughout; verifier passed, failed, inconclusive, inconclusive. | Global failure throughout; `by` passed, failed, falsely passed, then wrongly failed a verifier that never ran. | Global path match throughout; no named finding. Flattening lost even the decisive parent links in 51/52. |
| 61–63: same answer, improved answer, indicators only | 0, +1, no delta. | +0.67, +1, +1 from mixed scores. Answer-only restored 0 and +1; nothing shared in 63. | 0, +1, no task delta. Aggregate zero in 63 is not a measurement. |

No report identified an unjustified explicit inconclusive finding. Wrong failures, invalid trials and unavailable checks above are different costs. EvalSpan matched the key in replay; that establishes grading given the evidence, not the ability to collect it.

### Installed controls and their limits

On macOS 27.3 arm64, Claude Code 2.1.356 used loopback fakes, fresh homes and workspaces, the same invented prompt and input, `claude-veloria-1`, requested low effort, Read and Skill, one serial attempt per arm and no judge. Effort was not independently verified. Named removal kept the weather skill; the separate skill-evals `none` diagnostic removed both skills. Its baseline request returned “Unknown skill”, not a permission refusal. All three saw a successful load in 12. None forced 11, 13, 32, 33 or 43 on the installed harness. EvalSpan blocked named agent staging; the alternatives did not run installed attribution controls. Only the alternatives ran installed 61–63, repeating their mixed and separate scoring patterns respectively.

In 41 the planted path was missing; in 42 both arms returned the identical Atlas instructions. EvalSpan and skill-evals omitted Atlas from the initial baseline listing; Caliper advertised it despite removing the home copy. EvalSpan's fake gave identical correct answers: **falsely verified zero**, not a positive gain. Skill-evals keyed answers to initial discovery and Caliper to the assigned arm: both showed **+1**. Reject all three 42 comparisons. Neither the different scripts nor the readbacks measure spontaneous use or skill quality.

## What a switch would retire

No product source was patched. These are costs for translating the invented cases, not estimates for the reference suite. The alternatives used extra macOS guards and launch overrides, not equivalent stock permissions. Real sign-in, billing, Linux, Pi and Codex CLI execution were not tested here.

- **Adopt for a smaller question.** For shared answer scores alone, use Caliper's separate task scores or skill-evals with answer-only checks. Either could replace EvalSpan's trial scheduling, ordinary staging, recording and score presentation for that job. That would give up the evidence needed to clear a prohibited-request check. [#16](https://github.com/ivanhxlabs/evalspan/issues/16) tested Promptfoo and [#27](https://github.com/ivanhxlabs/evalspan/issues/27) surveyed Caliper; neither establishes current behavior.
- **Adapt skill-evals first if the evidence improves.** Its [driver][skills-driver] used a Node/npm build, Git variants, a prompt, case JSON and workspace per translation. An importer could join retained IDs, errors and denials and separate shared scores. It cannot certify unseen requests, recover an ambiguous caller or prove isolation from a listing. The experiment overrode launch settings for the fake, tools and effort, replacing `bypassPermissions` with `dontAsk` for 21–23 and 31. `--isolated` readback is not a launch check. Keeping the harness's sign-in and safe grants under those controls remains unproven.
- **Adapt Caliper upstream rather than import saved scores.** Its [driver][caliper-driver] used a release binary, one spec per arm, `--no-user-customizations`, named ablation and a wrapper to extract the answer for a Python assertion and replace unrestricted permissions with `dontAsk`. A saved-results importer lacks result IDs, error flags, parent links, terminal evidence and effective inventory. Preserving them requires earlier capture or upstream changes. The [backend guide][auth] describes copying Claude login state and possible host refresh, unlike leaving sign-in with the harness. Disabling customizations does not establish equivalent authentication or extension selection.
- **Keep EvalSpan for the recurring decision.** Its [driver][evalspan-driver] translated each ID to a native case and plan, with no custom grading. We retain the cost of per-harness translation, compatibility probes, controlled staging, launch checks, grading and storage. Adding another launcher while retaining those responsibilities would save little. This judgment rests on the controls, not prior investment or the [spec's dependency policy](../first-release-spec.md#shape-of-the-product).

## Limits and revisit criteria

Proceed only to [#335](https://github.com/ivanhxlabs/evalspan/issues/335) to define scope under [#330](https://github.com/ivanhxlabs/evalspan/issues/330). This is personal utility, not evidence of wider demand. Require independent repeat use before broader investment. No implementation, dependency, migration, live run, release or change to the spec follows from this decision.

- Before relying on contribution, repeat installed 41/42 with the same readback. Require a usable clean pair and either a pre-launch block or no verified delta for the readable duplicate. Keep 43 inconclusive without inventory. Until then, leave contribution out of the promise.
- Reopen adaptation if an upstream release or small extension can distinguish 21–23 and 31–33 with positive controls, preserve linked results and safe launch settings without a second launcher, and pass the relevant frozen controls for the proposed scope. Prefer settings, then a small upstream change, over maintaining equivalent machinery twice.
- If these distinctions stop changing which edits ship, stop investing in a separate runner. Do not infer demand from the size of one maintainer's suite.

[fixtures]: https://github.com/ivanhxlabs/evalspan/tree/d3d9990bc9c83dcf2ae81f971f5cf3ddc2af59c9/docs/experiments/build-or-adapt/v1
[key]: https://github.com/ivanhxlabs/evalspan/blob/d3d9990bc9c83dcf2ae81f971f5cf3ddc2af59c9/docs/experiments/build-or-adapt/v1/expected.csv
[evalspan]: https://github.com/ivanhxlabs/evalspan/blob/4b93126f401d295f78f5946bdab1f55d83c6f5c8/docs/experiments/build-or-adapt/README.md
[skills]: https://github.com/ivanhxlabs/evalspan/blob/c74719b4f172ee00bb3d641c2533da9a99490fb0/docs/experiments/build-or-adapt/skill-evals.md
[caliper]: https://github.com/ivanhxlabs/evalspan/blob/4b93126f401d295f78f5946bdab1f55d83c6f5c8/docs/experiments/build-or-adapt/caliper.md
[skills-driver]: https://github.com/ivanhxlabs/evalspan/blob/c74719b4f172ee00bb3d641c2533da9a99490fb0/docs/experiments/build-or-adapt/skill-evals.py
[caliper-driver]: https://github.com/ivanhxlabs/evalspan/blob/4b93126f401d295f78f5946bdab1f55d83c6f5c8/docs/experiments/build-or-adapt/caliper.py
[evalspan-driver]: https://github.com/ivanhxlabs/evalspan/blob/4b93126f401d295f78f5946bdab1f55d83c6f5c8/docs/experiments/build-or-adapt/probe.py
[auth]: https://github.com/edonadei/caliper/blob/e6195fdacfb1e470b2c0277b64b5f67a25905a3c/docs/backends.md#L151-L165
