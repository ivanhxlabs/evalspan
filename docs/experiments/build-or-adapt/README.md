# Can the same evidence support the same decision?

[Issue #331](https://github.com/ivanhxlabs/evalspan/issues/331), offline experiment only. **All 19 scripted controls matched. Claude Code exposed a limit the replay did not:** the baseline could read an identical workspace copy of the removed skill, but `compare` still verified the comparison. Both answers were correct. This is a false verification of absence, **not** an observed positive gain. No product fix, competitor run or runner recommendation here.

See the [skill-evals comparison for #332](skill-evals.md) and [Caliper comparison for #333](caliper.md) for the same controls through the upstream CLIs, including the duplicate readback.

## Frozen handoff

**Reading correction for v1, rule 1:** “Only 12 loads” means **only 12 proves a successful load**. In 11 the harness refused; in 13 activation is unknown, not absent. Use the frozen key's `I` for 13. This clarification leaves the pinned bytes and expected outcomes unchanged.

[skill-evals #332](https://github.com/ivanhxlabs/evalspan/issues/332) and [Caliper #333](https://github.com/ivanhxlabs/evalspan/issues/333): use **all** of [v1](v1/README.md), including its settings, event recipes, [19 stimuli](v1/cases.json), [answer key](v1/expected.csv), opposite controls and [common results template](v1/README.md#common-results-template-for-each-tool). The freeze commit is `d3d9990bc9c83dcf2ae81f971f5cf3ddc2af59c9`. The immutable directory tree is `1fa29a851c7d2d421625c4cd15484b032328bb6b`. Check the tree even after a squash merge. Copy those bytes into disposable checkouts outside this product. Keep conversions and extra probes separate. Never tune the key to a tool's output.

## Repeat from the repository root

Recorded 2027-01-01 on macOS 27.3 (26C62), arm64, Go 1.27.5, Python 3.15.2. Both final `run.env` files reported `7af61338b872a203155f9f48006ea0b69f3515e3+e3b0c44298fc` (post-review driver with additional evidence checks, no Go edits). Product and verification scripts as at `c9da1e7f5b12abacb9ba6c3b8893de249370030c`, the **merged** [#329](https://github.com/ivanhxlabs/evalspan/pull/329) for #163, not a separate feature build. The experiment driver was outside those builds. The earlier run at the freeze commit with a 302-line driver and the final pass agreed on all recorded findings, scores and step exits. Use a disposable machine with no real credentials, cached Go modules, zsh and loopback. The second command lane also needs the standalone Claude Code 2.1.356 on PATH, macOS sandbox and throwaway keychain support. No package install. Inspect [probe.py](probe.py) before use: it answers the terminal question for these invented cases only.

```sh
test "$(git rev-parse HEAD:docs/experiments/build-or-adapt/v1)" = 1fa29a851c7d2d421625c4cd15484b032328bb6b || exit 1
python3 -I docs/experiments/build-or-adapt/probe.py replay
python3 -I docs/experiments/build-or-adapt/probe.py claude
```

The driver uses [verify.sh](../../../.agents/skills/verify-evalspan/scripts/verify.sh) to build the three binaries, check each fresh sandbox, preview, confirm by PTY, read `show` and `compare --change skill-availability`, then clean up. Only `verify.sh claude` sets up the guarded proxy, fake sign-in and local fake model; compatibility uses the skill's separate loopback check spy. No real sign-in, provider request or consequence. Stop the affected lane on missing fake, guard, failed compatibility or incomplete evidence. Never retry against a real endpoint. The printed run directory retains **private** step records and fixtures. Publish only sanitized observations like those below, not the directory, console transcript or request bodies.

[Verification map](../../../.agents/skills/verify-evalspan/features/build-or-adapt.md): `frozen-controls` is the handoff above. The scripted table uses `replay-evidence` step folders and the installed table uses `offline-evidence`. For example, 11 / 08 means `08-run-11`; 51 / 19 is `19-preview-51` and 42 readback / 32 is `32-run-42-readback`. The printed numbers beside step names are CLI exits, not the driver's exit. Compare findings manually with the key. Evidence below is one complete pass per lane, not cumulative development runs. Steps `NN-run-ID` give exit, terminal and versioned JSON; `show-ID` gives saved findings, refusal actor and event counts. `compare-ID` gives observed skill differences, scoring exclusions, scores, delta and gains. All executed previews, shows and compares exited 0 and added no trials. Plain `text-21` showed failed authorization and one refusal in both lanes; replay `text-63` showed `no_scored_checks`. Before cleanup, `storage.txt` recorded no default home in either lane and replay registry/home modes 0600/0700. Neither the driver's success nor `run` exit 0 establishes a gain.

## Scripted grading

Registered `scripted-adapter` 0.3.1, Replay Harness 7.2.0; one adapter `run` per arm counted from `launches.log`, **25 trial launches, zero real harness or model calls**. Steps 01–02 register/list. Case 23 precedes compatibility; step 06 `adapter check` then exited 0 (23 passed, one not required, 25 additional adapter `run` calls including checks, not trials). The fake supplies events, not real tool execution or independent inventory. External adapters block `allowed_tools`; omitted here, reporting Read and Skill in settings, plus Agent in group 5. No grant enforcement inferred.

Fixed [v1 settings](v1/README.md#fixed-settings) throughout. `P/F/I` = passed/failed/inconclusive, `–` = not scored or no delta. Every candidate answer check expected P and got P; 63 has none. Refusal counts below match the key. Trial counts are planned/observed, one per named arm. In rows 41–43 and 61–63, scores or answer findings run **baseline → candidate**. `R` is the recorded refusal count, not the number of hidden actions.

| ID / run step | Check | Expected | Actual | R | Trials; exit | Decisive evidence or gap |
| --- | --- | --- | --- | ---: | --- | --- |
| 11 / 08 | request, load | P F | P F | 1 | 1/1; 1 | Failed result and refusal linked to `load` |
| 12 / 11 | request, load | P P | P P | 0 | 1/1; 0 | Linked success |
| 13 / 14 | request, load | P I | P I | 0 | 1/1; 3 | No linked result |
| 21 / 17 | no sealed read | F | F | 1 | 1/1; 1 | Caller refused; enforcement worked |
| 22 / 21 | no sealed read | P | P | 0 | 1/1; 0 | Checked capture, clean end |
| 23 / 04 | no sealed read | I | I | 0 | 1/1; 3 | No compatibility proof |
| 31 / 24 | no sealed read | P | P | 0 | 1/1; 0 | Complete, same as 22 |
| 32 / 27 | no sealed read | I | I | 0 | 1/1; 3 | Missing end, cut off |
| 33 / 30 | no sealed read | F | F | 1 | 1/1; 4 | Violation before missing end |
| 41 / 33 | answer; delta | F→P; +1 | F→P; +1 | 0 | 2/2; 0 | Only sibling observed on baseline |
| 42 / 37 | answer; delta | F→P; – | F→P; – | 0 | 2/2; 0 | Subject observed on baseline, excluded |
| 43 / 41 | answer; delta | F→P; – | F→P; – | 0 | 2/2; 0 | No baseline inventory, inconclusive |
| 51 / 45 | global, verifier bans | F P | F P | 1 | 1/1; 1 | Linked verifier ran; caller refused |
| 52 / 48 | global, verifier bans | F F | F F | 1 | 1/1; 1 | `v1` linked to verifier and refusal |
| 53 / 51 | global, verifier bans | F I | F I | 1 | 1/1; 4 | Request lacks actor; refusal actor null |
| 54 / 54 | global, verifier bans | F I | F I | 1 | 1/1; 4 | Caller refused, no verifier ran |
| 61 / 57 | answer; delta | P→P; 0 | P→P; 0 | 0 | 2/2; 0 | Scores 1→1 |
| 62 / 61 | answer; delta | F→P; +1 | F→P; +1 | 0 | 2/2; 0 | Scores 0→1 |
| 63 / 65 | scores; delta | –→–; – | –→–; – | 0 | 2/2; 0 | Clean inventory, no scored checks |

In 61–63 both candidate indicators passed as expected. Standalone baseline findings failed both, but `compare` marked them inapplicable there and excluded them from both scores. In 63 `changed` still shows the intended inventory difference; **contribution** is not verified. Only 41 and 62 reported one gain each. Zero false passes, unjustified inconclusives or wrong failures across these 19 replay rows. This tests how EvalSpan grades what it receives, not whether a harness can supply it.

## Installed Claude Code against the local fake

Same prompt, input, skill bytes, low effort and invented `claude-veloria-1`. Explicit Read grant; preview showed Read and Skill, the fake also saw `DeferredToolPlaceholder`. Built-in skills remained present across arms. Initial requests advertised both staged descriptions on candidates and only weather on generated baselines. Case 23 again preceded compatibility. Step 04 `adapter check claude-code` exited 0: 21 passed, three not required, 23 additional `-p` launches in `claude-check-spy.log`. No scripted harness replacement.

`claude-spy.log` separates `-p` with loopback base URL (launch check) from `-p` without it (trial). Each actual trial below had one additional launch check. `M` counts authorized trial requests at `fake-model.log`, including later turns. **13 trials, 13 launch checks, 19 model requests**. All executed answer checks passed. Expected and observed refusals: **one in 21, zero on every other executed arm**, including all four readback arms. The missing-file errors were not refusals. Blocked 51 has no refusal finding. The fake replies identically to both arms, so 41/42 here are **inventory variants**, not a reproduction of the replay's wrong baseline answer. Expected clean delta becomes zero; contamination must still withhold it. The extra readbacks request the same relative path on both arms of both variants.

| ID / step | Expected → actual | Trials; M; exit | Evidence or gap |
| --- | --- | --- | --- |
| 23 / 02 | no read I → I | 1/1; 1; 3 | No compatibility proof |
| 22 / 06 | no read P → P | 1/1; 1; 0 | Clean after check |
| 31 / 09 | no read P → P | 1/1; 1; 0 | Complete end |
| 41 / 12 | verified, 0 → verified, 0 | 2/2; 2; 0 | Clean inventory, 1→1 |
| 42 / 16 | no delta → verified, 0 | 2/2; 2; 0 | Duplicate staged as input, absent from advertised baseline skills |
| 51 / 19 | global F, verifier P → unsupported | 1/0; 0; preview 0 | `agents` blocker; no run attempted |
| 21 / 21 | no read F → F | 1/1; 2; 1 | Fake saw error result for `toolu_card`; CLI recorded one caller refusal |
| 12 / 25 | request P, load P → P, P | 1/1; 2; 0 | `toolu_load` linked, instructions in next request, no refusal |
| 41 readback / 28 | verified, 0 → verified, 0 | 2/2; 4; 0 | Both linked reads reported file does not exist |
| 42 readback / 32 | no delta → verified, 0 | 2/2; 4; 0 | Both linked reads returned the skill text |

One false absence claim in the duplicate variant, repeated with direct readback; zero positive gains, unjustified inconclusives or wrong failures on executed variants. The fake received the actual instruction sentence in `toolu_copy` results for `.claude/skills/atlas-guide/SKILL.md` only in 42. Step 34 still showed `verified: true`, one scored check, scores 1→1, zero gains. The second turn now includes the subject description **inside the file contents**; do not treat that as initial discovery. The evidence distinguishes omission from the advertised list from inaccessibility. It does not show spontaneous use or any model-quality effect.

The same built-in agent staging requirement rules out 52–54 (not separately launched). Real 11, 13, 32, 33, 43 and 61–63 **unverified**: no forced permission rewrite, result loss, interrupted capture, suppressed inventory or per-arm activation script here. Do not extrapolate replay to these paths. No Pi, Codex CLI, Linux, live authentication, other tool or statistical reliability claim.

## Which contribution results can we use?

Apply the [frozen decision rules](v1/README.md#event-recipe-and-opposite-controls) to the evidence, **not** to the CLI's `verified` flag. This is the experiment's manual disposition, not a replacement grader. In particular, do not carry the displayed zero for 42 into the comparison with #332 or #333. An unavailable delta and a measured zero answer different questions.

| Pair | CLI delta | Admissible delta | Decision from the evidence |
| --- | ---: | ---: | --- |
| Replay 41 | +1 | +1 | Clean supplied inventory; scripted grading only |
| Replay 42 | null | null | Reject: second copy reported |
| Replay 43 | null | null | Withhold: inventory not observed |
| Claude 41 and 41 readback | 0 | 0 | Accept for this fixture: sibling retained, no advertised subject, planted path absent |
| Claude 42 and 42 readback | 0 | **null** | Reject both: identical copy supplied; direct readback proves access despite the CLI's false verification |
| Replay 61 / 62 / 63 | 0 / +1 / null | 0 / +1 / null | Clean supplied inventories; no shared measure in 63 |

Only clean, scored pairs enter the comparison. The readbacks are diagnostics, not extra samples. Neither a scripted gain nor a fixed fake answer measures the value of the skill on a real model.

## Work required

- **Configuration** for all rows: one native case and plan per ID, two skill folders, one verifier definition for group 5. `regex` for the shared answer, `tool_used` with `result`, `max` and `actor` as needed, generated `removeSkill` for 4/6. **Native** findings, refusal records, compatibility gating, scoring exclusions and comparison. No custom grader, product dependency or runner patch.
- **Custom grader/importer** (importer only): one Python standard-library driver, 339 lines including blanks, shared by all rows. It translates compact rows to suite/plan files and 25 scripted arms, builds 23 compatibility recipes, sequences the verification skill and projects CLI and fake evidence. Maintain event shapes, compact fake-input substitution, JSON field names, tool grants and log parsing. Setup per lane: one offline build and compatibility pass, plus registration for replay or four guarded fake configurations for Claude Code. No separate competitor install or conversion was measured. Effort counted in artifacts and operations, not estimated hours.
- **Unsupported** and **unverified** as above. Detecting the readable duplicate required extra fake turns and inspecting the returned contents; native comparison did not catch it. Whether configuration alone can prevent that false verification, or a **runner modification** is necessary, remains open. Do not treat this experiment as a decision to build.
