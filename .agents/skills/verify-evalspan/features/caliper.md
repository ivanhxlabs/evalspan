# Caliper comparison

For #333 verify an evidence report, not a change to EvalSpan. A false pass by Caliper is evidence for the report if reproduced and rejected there.

## Sub-features

- `caliper-boundary`: fixed pack and source, disposable install, offline guard and fake traffic.
- `caliper-controls`: all six groups, opposite controls and evidence lost between launch and saved result.
- `caliper-adaptation`: compare native findings to the key, check minimum changes and publication limits.

## How to get to it (user POV)

Use the [head report and provisioning recipe](../../../../docs/experiments/build-or-adapt/caliper.md#repeat-the-experiment) at both revisions. Check which checkout contains the report, scripts and index entry. A missing baseline report is not a failed control. This is a separate upstream CLI; do not register it as an adapter.

## Driving it with verify.sh

1. In each checkout use fresh `launch` and `doctor`. Set `v=.agents/skills/verify-evalspan/scripts/verify.sh`. Run `"$v" exec "$RUN" fixture-tree -- git -C "$PWD" rev-parse HEAD:docs/experiments/build-or-adapt/v1`. Require the frozen tree and clean v1 status. Use the head scripts for both runs with each checkout's v1. Provision as in the report, with `$d` a fresh disposable directory; a previously provisioned pinned checkout and verified archive can be reused offline. Check source and binary pins and that no upstream source or dependency enters the product.
2. Use absolute Python and Claude paths from `command -v` on the host. Inspect the driver, its shared endpoint, fresh environment, permission changes and sandbox before running. Only use the installed binary through this pinned, guarded driver with its dedicated fake. Replay must not bind a listener; only the installed lane needs loopback. Stop the affected lane on missing prerequisites. Never run a bare upstream attempt, login or judge.

   ```sh
   "$v" exec "$RUN" replay -- "$python" -I "$d/caliper.py" replay
   "$v" exec "$RUN" installed -- /usr/bin/env PATH="$(dirname "$claude"):/usr/bin:/bin" "$python" -I "$d/caliper.py" claude
   ```

3. Use recorded `exit`, stdout and stderr, not the recorder's own status. At the printed roots match every arm to the [key](../../../../docs/experiments/build-or-adapt/v1/expected.csv) and report. Check distinct `launch` homes and workspaces, staged skills, personal canary exclusion, original argv, `stream` init, request/result and parent IDs, denials, final answer, end, `requests` or replay `refusals`, saved snapshots, attempt transcripts, retries, assertion and activation fields. Cross-check fake messages, launch totals and each `run.exit` and `compare.exit`. Missing evidence is not a zero.
4. Contrast 11–13 and `empty`, 21–23 and 31–33 with `ban`, then 51–54 with and without `ban`. Distinguish missing footer from a refusal already journalled. Account for unsupported empty-activation passes on both truncated streams separately from the six frozen false positives. For 41–43 compare declared removal, supplied init and effective inventory. Compare 41/42 installed initial descriptions separately from the returned file contents. For 61–63 verify both arms' answer scores, activation applicability, `matched[0].delta` and `aggregate_delta`. Reject contaminated and unobserved baselines. Do not infer a load from a matching request or a named actor from a dispatch.
5. Reconcile all mismatches and unexecuted paths with the matrix. Match configuration, conversion cost and retained fields to the driver and pinned backend, results and activation references. Separate observed changes from proposed upstream work. Check the diff for sanitized observations only and clean up each verification sandbox.

## Gotchas

The CLI cannot prove an immutable link was published on the tracker, historical actions, real authentication behavior or the feasibility of an unimplemented change. Report those limits rather than substituting a pass. Do not publish private run directories or transcripts.
