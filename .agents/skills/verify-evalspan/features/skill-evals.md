# skill-evals comparison

## Sub-features

- `external-boundary`: pinned tool and fixtures, disposable install, invented credentials, fresh homes and local fake.
- `upstream-controls`: six groups, opposite controls and stronger settings, including isolated readback and limits.
- `comparison-evidence`: check-level matrix, original versus normalized evidence and minimum adaptations.

## How to get to it (user POV)

For #332 verify the evidence about a separate CLI, not an EvalSpan product change. Follow the [head experiment](../../../../docs/experiments/build-or-adapt/skill-evals.md#repeat-the-experiment) instead of `verify.sh` for this tool only. At each checkout record whether the report, driver and index link ship. Compare `git rev-parse HEAD:docs/experiments/build-or-adapt/v1` and `git status --short -- docs/experiments/build-or-adapt/v1` with the frozen handoff. A missing baseline report is not an unsupported harness.

## Driving the comparison

1. Provision the pinned disposable build once as in the head report, outside both repositories. Verify its source SHA and clean tracked diff. Use the head driver for both revisions; recopy **each checkout's** v1 tree into a fresh disposable build directory or replace only the previous disposable fixture copy after checking the tree. The baseline can run identical probes even when it lacks the deliverable. Use only the prescribed sandbox, fake and installed version. If unavailable, stop that lane and report it unverified.
2. Run the two offline commands in the report. Require distinct launch homes and workspaces, staged names and bytes, `--isolated`, version and grants, fake-only model traffic and the indicated initial descriptions and linked results in `requests`. Compare `launches`, `exit`, `stdout`, `out/summary.json`, `out/results.jsonl`, native streams and normalized transcripts per label. Keep these private. Check the product dependency diff and the driver for imported upstream code. A rerun establishes its own boundaries, not all past activity.
3. Join all 19 IDs to the [key](../../../../docs/experiments/build-or-adapt/v1/expected.csv). Compare each actual check vector and footer count to the stated matrix, **including** wrong and invalid findings. Contrast `12none` with 11–13, linked errors with missing results, 21 with 22/23, and 31 with 32/33 and the timed and turn stops. Check the upstream reference and verification links against the pinned source. A default load on a nonexistent subject is not activation.
4. Check 41–43 with revision, `strip` and inventory diagnostics. Distinguish an advertised duplicate from bytes returned in both `42strip` read results but not `41strip`. For 51–54 inspect child text, read parent IDs and attributed actor, including `53dangling`; contrast `51pi` and `51global` plans without inferring an observed clean actor. Compare case differences in 61–63 with answer-only controls; separate them from verdicts. Require unavailable deltas where the key demands them.
5. Match every reported mismatch, missing signal, effort item, installation and conversion step to a run artifact, driver or pinned source. Check proposed changes are labelled separately from working configuration and the report distinguishes replay, installed and unverified paths. Check the Git diff contains only sanitized evidence. An immutable tracker link, past reading or actions, and the feasibility of unimplemented changes cannot be established by the CLI. Mark those outside reach, not passes.
