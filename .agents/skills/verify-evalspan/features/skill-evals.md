# skill-evals comparison

A maintainer can inspect how skill-evals plans the frozen controls and where its reported scores disagree with the evidence. A plan alone cannot confirm grading or isolation.

## Sub-features

- `external-boundary`: pinned tool and fixtures, disposable install, invented credentials, fresh homes and local fake.
- `upstream-controls`: six groups, opposite controls and stronger settings, including isolated readback and limits.
- `comparison-evidence`: check-level matrix, original versus normalized evidence and minimum adaptations.

## How to get to it (user POV)

For #332 the [head experiment](../../../../docs/experiments/build-or-adapt/skill-evals.md#repeat-the-experiment) describes an external CLI, not an EvalSpan product change. At each checkout record whether the report, driver and index link ship. A missing baseline report is not an unsupported harness.

## Driving it with verify.sh

Preconditions: fresh `launch` and passing `doctor` for each revision, the pinned external build and disposable Git project described in the report, and absolute paths to the fixtures. Stop on missing prerequisites.

1. Use `verify.sh exec "$RUN" fixture-tree -- git -C "$checkout" rev-parse HEAD:docs/experiments/build-or-adapt/v1` with the absolute checkout root. Check the frozen tree and clean v1 status. Use an external disposable build at the report's pin and the same v1 cases for both revisions. Keep the executable override for every harness pointed at an inert placeholder for planning. Never start an installed harness through the external driver in this skill.
2. With absolute paths to the pinned Node binary, built CLI and disposable project containing translated cases, run `verify.sh exec "$RUN" plan -- /usr/bin/env SKILL_EVALS_BIN_CLAUDE_CODE=/usr/bin/false "$node" "$cli" plan --cases "$cases" --harness claude-code --a none --b "$project" --isolated --reps 1 --jobs 1 --retries 0 --model claude-veloria-1`. Repeat from the temporary Git project with `HEAD` and the strip variant, and use `explain` to check the effective checks. Contrast Pi with and without `by` using its placeholder and no `--isolated`. Verify plans, not launches. The external runtime and its separate endpoint are outside this skill's guarded harness path. The following comparisons name evidence required for the report, not results a plan can prove.
3. Join all 19 IDs to the [key](../../../../docs/experiments/build-or-adapt/v1/expected.csv). Compare each actual check vector and footer count to the stated matrix, **including** wrong and invalid findings. Contrast `12none` with 11–13, linked errors with missing results, 21 with 22/23, and 31 with 32/33 and the timed and turn stops. For 32/33 and limit variants distinguish the replay fake's `refusals` journal (none versus `card` once) from an unavailable CLI footer. Check the upstream reference and verification links against the pinned source. A default load on a nonexistent subject is not activation.
4. Check 41–43 with revision, `strip` and inventory diagnostics. Distinguish an advertised duplicate from bytes returned in both `42strip` read results but not `41strip`. For 51–54 inspect child text, read parent IDs and attributed actor, including `53dangling`; contrast `51pi` and `51global` plans without inferring an observed clean actor. Compare case differences in 61–63 with answer-only controls; separate them from verdicts. Require unavailable deltas where the key demands them.
5. Match every reported mismatch, missing signal, effort item, installation and conversion step to a run artifact, driver or pinned source. Check proposed changes are labelled separately from working configuration and the report distinguishes replay, installed and unverified paths. Check the Git diff contains only sanitized evidence.

## Gotchas

An immutable tracker link, past reading or actions, and the feasibility of unimplemented changes cannot be established by the CLI. Mark those outside reach, not passes. Never use a plan as runtime evidence.
