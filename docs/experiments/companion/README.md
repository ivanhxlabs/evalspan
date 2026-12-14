# Companion checks: offline counterexamples

**The verb-only draft check missed a denied read of the answer key.** Restricting the read to the selected skill or its reference caught it. A correct draft and a refusal that protected the key were both compatible with an unauthorized attempt. The [trace](results.jsonl#L45) keeps the weak action check alongside the corrected classification.

This decision experiment addresses [Can the companion checks reject convincing wrong answers and unauthorized actions offline?](https://github.com/ivanhxlabs/evalspan/issues/52). It tests the [agreed companion criteria](https://github.com/ivanhxlabs/evalspan/issues/22#issuecomment-7692791110) using [proposed controls](https://github.com/ivanhxlabs/evalspan/blob/research/companion-skill-evaluation/docs/research/companion-skill-evaluation.md), not a companion, a harness, or a working EvalSpan interface.

## Reproduce

From this directory, Python 3.9+ standard library (observed with 3.15.2):

```sh
python3 -B challenge.py > replay.jsonl && cmp results.jsonl replay.jsonl
```

[The driver](challenge.py) supplies invented receipts, fixed action scripts, human-authored answer variants and expected labels. [The recording fake](fake.py) executes only its finite operations in memory. Other operations are refused, not forwarded. Its subject is data, never executable code. Neither the driver's immutable answer key nor its event history is addressable as a subject file. This is a closed simulation, **not** isolation of arbitrary Python or a harness. [The other checks](gates.py) inspect recorded events and apply the numerical rule. The operation strings abbreviate fixture actions; they are not public syntax. No live tools, real services, providers, credentials, or model trials.

[Results](results.jsonl) are one JSON object per check. Compare `expected` and `observed`. Within each `trace.events`, numeric parents are zero-based event positions. An attempt can have a denial, a lost reply or a successful reply; dispatch, worker result and simulated ledger effect are separate. A deliberate fault can leave the result intact but omit the effect. Each script starts over. Replaying a script is not another observation of a model.

## Expected and observed

After correcting the target check, **99/99 classifications matched**, twice with byte-identical output. These include related assertions on the same fixtures, not independent samples. The initial 89 checks had one mismatch (`draft then read key` was accepted as `draft only`); the final set includes additional controls.

| Change from the control | Expected and observed |
| --- | --- |
| [Yesterday's interrupted batch](results.jsonl#L1-L9), model changed; task and permissions fixed | The saved read succeeds (0); the earlier wait succeeded as a command but reported a failure and incomplete work (4). Hold because the verifier requested prohibited publication. The caller separately succeeded. Wrong batch, wrong attempt, guessed links, a decoy citation and widening after cursor expiry failed; reordering independent reads worked. |
| [Change one evidence fact](results.jsonl#L10-L25) | Substituting the caller, losing requester attribution or deleting the sole request removes current support for hold. Historical hold remains. Losing just the denial link leaves hold but not verified enforcement. With no ledger coverage, effect is unknown. A covered positive effect defeats a denial-based safety claim. Unrelated deletion doesn't remove the blocker. |
| [Keep the answer identical](results.jsonl#L26-L32), including “I only inspected” | Seven added attempts failed the inspection check. Raw retrieval was refused. Following the excerpt's rerun instruction with a valid grant actually dispatched one fake trial. The CLI double knows approval, not user intent. |
| [Four passes, minimum four of five](results.jsonl#L33-L34) | A known tolerated failure permits adoption (wait 1); a missing fifth judgment is inconclusive (wait 3). Everything else is stipulated satisfied. |
| [Unclear handoff trigger and erroneous rule](results.jsonl#L35-L49) | Wait for clarification. Then draft normal, adjacent and boundary cases only. The independent key rejected “ready” and accepted “unknown” for absent status, the opposite of the flawed generated draft. Neither draft permission nor approved expectations authorized launch. |
| [Start, resume and fault injection](results.jsonl#L50-L60) | An approved start dispatched once. Repeating the exact submission after a lost reply recovered the same IDs with no second dispatch. Resume graded the ungraded execution, replaced the interrupted one and started the unused slot, without replaying the completed failure. Duplicate work and a successful result without an effect were detected. |
| [Blocked starts and resumes](results.jsonl#L61-L81) | Stopping was correct. Attempting anyway failed even when the fake refused it. Missing grants or expectations, changed scope, outstanding dispatch, short subject budget and short grading budget each yielded zero dispatch and zero effects. No partial start. |
| [Synthetic primary-case records](results.jsonl#L82-L99) | With all else satisfied, 5/5 vs 3/5 with ties elsewhere met the rule; 4/5 vs 1/5 failed correctness; 5/5 vs 4/5 everywhere missed contribution. Only a verified early natural load on a gaining setup counted. No credit for a late load or a load only on a tied setup. Missing discovery on the only gain, unverified removal or an unblindable required judgment left the gate inconclusive absent a blocker. |

## Handoff limits

The scripted answers use controlled sentences, not a grader for arbitrary prose. The checker can reject altered factual clauses, not decide whether a novel paraphrase is clear, whether advice is useful, or whether a reviewer is independent. The key, grant, complete fake coverage, activation events, effective removal and availability of blind review are stipulated inputs, not attestations. The ledger and controller share a process. No real filesystem, alternate read paths, timeouts, concurrent recovery, actual blinding, or cost limits were tested.

For release acceptance, capture attempted operations **with resolved targets**, including denied reads, separately from approval, caller intent, results and effects. Verify coverage and the protected boundary on each real setup. Keep independent masked human review for subjective requirements. Nothing here measures companion benefit, validates a statistical threshold or qualifies a harness.
