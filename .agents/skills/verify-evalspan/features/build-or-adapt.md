# Build-or-adapt offline controls

For #331 the deliverable is reproducible evidence, not a change to the executable. Check whether the published observations describe what the CLI actually decided, including any false passes. Do not expect a product fix between revisions.

## Sub-features

- `frozen-controls`: six groups and opposite controls, pinned settings, expected outcomes and the common handoff for #332 and #333.
- `replay-evidence`: request versus result, coverage, cutoffs, inventories, actors and shared scoring across all 19 IDs.
- `offline-evidence`: real Claude Code with the guarded fake, independent trial counts, duplicate readback, unsupported and unverified paths.
- `decision-record`: for #334 check the published comparison against the frozen evidence, not the underlying tools again.
- `preview-scope`: for #335 verify the documentation proposal against the CLI surface, decision and existing release gates.

## How to get to it (user POV)

Use the [experiment](../../../../docs/experiments/build-or-adapt/README.md) to reproduce `adapter register`, `adapter list`, `adapter check`, `preview`, `run`, `show` and `compare` with the same fixtures in each checkout. No competitor, provider or real sign-in is needed.

## Driving it with verify.sh

Preconditions: for #335 go directly to [Developer preview scope](#developer-preview-scope). For #334 go directly to [Decision record](#decision-record). For #331 read the experiment's prerequisites and [frozen controls](../../../../docs/experiments/build-or-adapt/v1/README.md). Use the head pack for both revisions; set `pack` to its absolute directory from the head repository root:

```sh
pack="$PWD/docs/experiments/build-or-adapt"
git rev-parse HEAD:docs/experiments/build-or-adapt/v1
git diff --exit-code HEAD -- docs/experiments/build-or-adapt/v1
git status --short -- docs/experiments/build-or-adapt/v1
```

1. **Frozen controls.** Require the tree ID in the experiment, no local changes to v1 and unique IDs joining its inputs and answer key. Check that the key, decision rules, fixed settings and reporting template travel together. At each revision record whether the pack and report ship there. A missing baseline pack is not an unsupported CLI. Run the following from each checkout root, including a detached baseline worktree. The head driver resolves fixtures beside itself and `verify.sh` in the current checkout. It runs `launch` and `doctor` in separate fresh runs per lane, checks the local fake after configuration, records steps and cleans up even on failure. Stop an affected path on missing prerequisites; never remove a guard.

   ```sh
   python3 -I "$pack/probe.py" replay
   python3 -I "$pack/probe.py" claude
   ```

2. **Replay evidence.** Match `SOURCE_REV` in each `run.env` to the checkout. Check `register` and `list` against `adapters.json.after` and `evalspan-home.ls` (registry 0600, directory 0700). Require `storage.txt` to confirm those modes before cleanup and no default home in either lane. Check plain `text-21/stdout` for failed authorization and one refusal in both lanes, and `text-63/stdout` for no comparable scored checks in replay. Then match each `run-ID` exit and terminal, `show-ID` findings and refusal actors, and `compare-ID` scores, applicability, reasons and gain counts against `v1/expected.csv` and the report. Check `launches.log` deltas, separating compatibility calls. Contrast 23 before `check` with 22 after, 32 with 33, 51 with 52–54, 41 with 42–43 and 62 with 61/63. An exit 0 with no scored checks is not a gain.
3. **Offline evidence.** Follow the spy and fake log rules in [Claude Code](claude-code.md) and [tool requests](claude-code-tool-requests.md). Check the `agents` preview blocker and zero launches. Match 12 and 21 by tool result ID. Compare 41/42 with the two `-readback` pairs: check the initial skill descriptions separately from the `toolu_copy` results on the following request, then the `compare` claim. Count `-p` with and without the launch-check base URL separately, and authorized model requests separately from both. Compare the observed settings, exits, missing signals and mismatches with the report; a blocked or unexercised path has no behavioral result.

4. **Report the experiment decision separately from the product result.** For each inventory variant match the saved CLI delta against the [admissibility table](../../../../docs/experiments/build-or-adapt/README.md#which-contribution-results-can-we-use). Check that only clean, scored pairs have an admissible delta. A false verification by the product must be recorded as such and rejected by the experiment, never normalized away or counted as a clean pair. Report any product failure alongside the verdict on the evidence deliverable.

### Decision record

For #334 only, use this recipe instead of repeating the experiments. Set `base` to the supplied baseline commit ID. In each checkout set `revision` to its pinned commit ID, use a fresh `launch` and `doctor`, then record the following with `verify.sh exec` from the checkout root. An absent baseline ADR is not a harness failure.

```sh
v=.agents/skills/verify-evalspan/scripts/verify.sh
"$v" exec "$RUN" record -- /bin/cat "$PWD/docs/adr/0015-narrow-runner.md"
"$v" exec "$RUN" changes -- git -C "$PWD" diff --name-status "$base" "$revision" --
"$v" exec "$RUN" local -- git -C "$PWD" diff --name-status "$revision" --
"$v" exec "$RUN" untracked -- git -C "$PWD" ls-files --others --exclude-standard
```

1. For each repository evidence link, set `rev` and `path` from its commit and repository-relative path. Record `"$v" exec "$RUN" LABEL -- git -C "$PWD" show "$rev:$path"` with unique labels. For the fixture directory, use `"$v" exec "$RUN" fixture-tree -- git -C "$PWD" rev-parse "$rev:$path"` instead. Require the exact tree ID in the pinned experiment and read the linked answer key. Match each group in each column to the pinned report, including stronger settings, wrong failures, missing observations, conversion steps and patches. Keep installed observations separate from replay. Check 41/42 readbacks against the evidence even when a tool says the pair was valid.
2. Trace the stated shipping decision to the refused, clean and missing-visibility controls. Check the record distinguishes personal utility from wider demand, working settings from proposed changes, and responsibilities retired from those still needed. Compare the stated sign-in and safety trade-offs with the reports. Require an explicit choice, limits, next step and evidence that would reverse it. Check the changed paths for product, spec or dependency changes. Report local and untracked files separately from the pinned diff; identify any uncommitted ADR used for the record. Clean up each sandbox.
3. Report what the record says separately from what this inspection cannot establish: maintainer intent, the update on #330, past actions outside the checkout or future work. Never use document inspection as a new execution result.

### Developer preview scope

For #335 use this recipe instead of repeating the experiments. In a detached baseline worktree and at head (including staged edits), run `launch` and `doctor` from that checkout. Set `base` to the supplied merge-base. Record the current CLI surface and documents, then clean up:

```sh
v=.agents/skills/verify-evalspan/scripts/verify.sh
"$v" run "$RUN" help -- --help
"$v" run "$RUN" builtins -- --json 1 adapter list
"$v" exec "$RUN" scope -- git -C "$PWD" diff --name-status "$base" --
for doc in README.md GLOSSARY.md docs/{product-brief,first-release-spec,roadmap-spec}.md docs/adr/0015-narrow-runner.md docs/experiments/build-or-adapt/README.md; do
  "$v" exec "$RUN" "doc-$(echo "$doc" | tr / -)" -- /bin/cat "$PWD/$doc"
done
```

1. Compare README status and build instructions with the built help and adapters. Trace the example to the report's installed settings, outcomes and limits. Look for an audience, a distinction between observed and supported combinations and future plans, and any unearned parity or billing claim.
2. Follow the brief from a change through a shipping decision. Contrast correctness, activation, adherence and authorization with the glossary. Check the baseline requirement against installed 41/42, not just replay. Separate personal use from independent repeat use.
3. Walk the proposed alpha path on paper from clean installation to the same saved finding. Compare each command with help or the full spec; distinguish proposals from available commands. For each harness find required observations, controls, gaps and protections. Compare full release acceptance with baseline, including exclusions, privacy and approval rules. Check ADR 0015 for the decision prerequisite and the path diff for any implementation.
4. Follow roadmap links to the decision, validation track, earlier research and deferred tickets. For each investment find a measurable reason to revisit it rather than an unconditional commitment.
5. Check every relative link in the changed documents against tracked targets and heading fragments, including inbound links to renamed headings. Use offline Lychee with fragments if available, otherwise enumerate links and match targets and headings directly. Run `git diff --check "$base"` and the [staged local check](local-check.md#how-to-get-to-it-user-pov) from each checkout. Report missing tools and skips. These checks show the local proposal and check results, not whether a PR was reviewed, when someone else ran checks or whether a future release works.

## Gotchas

The driver prints evidence, not a verdict. Report only sanitized projections. The CLI cannot establish past author actions, publication to other repositories, effort already spent or what tools ran outside the sandbox. Distinguish such limits from observable file, Git and CLI evidence.
