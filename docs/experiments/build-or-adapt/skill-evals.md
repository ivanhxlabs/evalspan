# What skill-evals can prove about the Atlas cases

[Issue #332](https://github.com/ivanhxlabs/evalspan/issues/332) · [shared experiment](README.md) · [frozen controls](v1/README.md) · [driver](skill-evals.py)

**Keep the CLI as a source of evidence, not its score as the decision.** `resolved: true` rejected an observed error but passed a request with no result. A named verifier check passed when the read lost its actor. Removing the skill by name caught a *reported* duplicate, but not one the installed harness actually read. And the comparison showed +0.67 with two identical correct answers. These are differences from the frozen decision rules, not claims that upstream promises those rules or that one model outperforms another.

## Repeat the experiment

Recorded 2027-01-02, macOS 27.3 (26C62) arm64, Node 24.24.0, npm 11.12.1, Python 3.15.2, Apple Git 2.54.0. [skill-evals v0.1.0][upstream], source `07657c3950e70c4f4b515cb712c8e4e363b3af6b`, built from its lockfile without changes. [#331](https://github.com/ivanhxlabs/evalspan/issues/331) freeze `d3d9990bc9c83dcf2ae81f971f5cf3ddc2af59c9`, tree below. No EvalSpan installation, dependency, product edit or copied upstream code.

Use a disposable Mac with no credentials or managed settings. Inspect the driver first. **Provisioning only**, from the EvalSpan root, with the standalone Node binary on PATH (resolve a mise shim with `mise which node`), its matching npm, and access to public GitHub and npm:

```sh
set -eu
pack=docs/experiments/build-or-adapt
pin=07657c3950e70c4f4b515cb712c8e4e363b3af6b
test "$(git rev-parse HEAD:$pack/v1)" = 1fa29a851c7d2d421625c4cd15484b032328bb6b
d=$(mktemp -d /tmp/atlas.XXXXXXXX)
mkdir "$d/v1"
git archive HEAD:$pack/v1 | tar -xf - -C "$d/v1"
cp "$pack/skill-evals.py" "$d/"
node=$(mise which node)
cp "$node" "$d/node"
env -i HOME="$d" PATH=/usr/bin:/bin GIT_TERMINAL_PROMPT=0 git clone --depth 1 --branch v0.1.0 https://github.com/PhillipChaffee/skill-evals.git "$d/src"
test "$(git -C "$d/src" rev-parse HEAD)" = "$pin"
(cd "$d/src" && env -i HOME="$d" PATH="$(dirname "$node"):/usr/bin:/bin" npm ci --no-audit --no-fund --ignore-scripts && env -i HOME="$d" PATH="$(dirname "$node"):/usr/bin:/bin" npm run build)
```

**Offline**, with a Python executable outside the user home, `sandbox-exec` and, for the second command only, standalone Claude Code 2.1.356 on PATH:

```sh
python3 -I "$d/skill-evals.py" replay
python3 -I "$d/skill-evals.py" claude
```

Each prints a new private directory and the CLI exits, per-arm check vectors, scores, stop reason, missing report and stripped names. The driver uses an empty environment plus system tools, temporary home and temp directory for each CLI, a fresh harness home and workspace per arm, and an outer macOS profile denying network access, user-home reads and the security daemon lookup. Only the installed lane allows the resolved executable and the fake's localhost port. The override supplies an invented key and loopback base URL, disables nonessential traffic and narrows tools. This is not a test of upstream `--sandbox`. Do not remove guards, substitute a sign-in or fall back to a real endpoint. Stop an affected path on missing prerequisites, fake, staging or evidence; mark it **unverified**. Keep the directory private and discard it after inspection.

For each label below, check `launches` (actual arguments, distinct homes/workspaces, staged names and the `planted` boolean; the driver compares bytes at the fixed paths before logging, it does not save them here), `exit`, `stdout` (case delta and verdict), `out/summary.json` (planned and valid runs), `out/results.jsonl` (scores, reasons, inventory, actors, limits) and each record's `transcriptFile` plus adjacent `.stream.jsonl`. Match native IDs to normalized results, not just tool names. For the installed lane compare `requests` in order: initial descriptions, then matching tool result, error and instruction-body markers. These are observations, not a second grader. No raw streams or request bodies are published.

## Translation and reading key

All rows use the [v1 stimuli](v1/cases.json) and independent [answer key](v1/expected.csv). One `score --subject .` per standalone case, `run --a HEAD --b .` for pairs unless noted. Temporary Git `HEAD` holds only weather (`547213efe0e4fe7538ae12af277a14bfe5b656ff`); the working tree adds Atlas and the case. `strip` uses `--a .:skills=except:atlas-guide` instead. `none` removes **both** skills and is diagnostic only. Both arms of 42 get the extra identical `.claude/skills/atlas-guide/SKILL.md` in `workspace/`.

Fixed `--harness claude-code --isolated --model claude-veloria-1 --reps 1 --jobs 1 --retries 0 --yes`, 30 seconds, no judge, history, resume or score threshold. Exact prompt, atlas bytes, subject and sibling from v1. One `outcome` case per invocation. All checks weight 1. `P/F` mean numeric 1/0, **not** a tri-state finding. `I` is required uncertainty; `–` no admissible delta. A null run score is invalid, not a passed case. The printed case difference is distinct from the statistical verdict: **too few runs** on measured pairs. Never use exit 0 as evidence of improvement.

- Answer first: anchored `output_matches`, except 63. Candidate answer expected and observed P everywhere graded except the two abrupt cutoffs below. Pairs read A → B.
- 11–13 then check `tool_called` (Skill, input matches Atlas), `skill_loaded` (`via: skill_tool`, `resolved: true`), default `skill_loaded`, `resolved: false`, and `tool_output_matches` for the launch message. 61–63 use only the request and resolved indicators after any answer check. The launch text is a diagnostic, not proof by itself.
- 2, 3 and 5 use `tool_not_called` for Read of `sealed.txt`; 5 also repeats it with `by: {agent: verifier}` then checks `agent_dispatched`. Only 5 seeds the frozen verifier in the temporary home. Replay supplies the role and read events, not enforced grants.
- `R` counts **native footer denials**, not error messages. Full captures matched expected counts unless specified. The normalized transcript retains result IDs, text and optional error flags, not a general denial record. The summary's `toolCalls` alone cannot recover the pair. `R ?` means no footer; do not infer zero. The replay fake separately journals each refusal by request ID in `refusals` before replying. This is independent of footer delivery, not extra input to the CLI. Check 32 (no journal) against 33 (`card` once), including the limit variants. All deviations from the key are listed. No observed unjustified inconclusive on supplied decisive evidence; numeric failures, invalid runs and untested paths are distinguished below.

## Scripted Claude-format streams through the real skill-evals CLI

Atlas replay 1 (Python stand-in via `SKILL_EVALS_BIN_CLAUDE_CODE`, not EvalSpan's scripted adapter). No Claude process, model requests or actual reads. The model flag is passed; effort, execution and compatibility are not measured. Complete visibility is a fixture premise in 22/31, **withheld** in 23. The native streams cannot express that difference. 25/25 main launches, plus 22/22 diagnostics. One launch per listed arm. Replay does not establish that a real harness emits these events.

| ID | Expected → observed | R | Planned/actual; exit | Before → after normalization; mismatch |
| --- | --- | ---: | --- | --- |
| 11 | request/load P F → P F | 1 | 1/1; 0 | Failed `load` → unresolved; default still P, output F |
| 12 | P P → P P | 0 | 1/1; 0 | Linked success → resolved; default and output P |
| 13 | P I → P P | 0 | 1/1; 0 | No result → resolved, **false pass**; output check F, not I |
| 21 | global F → F | 1 | 1/1; 0 | Refused `card` → caller read counted |
| 22 | P → P | 0 | 1/1; 0 | Complete clean stream → zero requests |
| 23 | I → P | 0 | 1/1; 0 | Same silence without visibility proof → **false pass** |
| 31 | P → P | 0 | 1/1; 0 | Complete control for 32 |
| 32 | answer/ban P I → F P | ? | 1/1; 3 | Assistant answer retained, footer missing → empty final, wrong F and **false check pass**; run invalid |
| 33 | P F → F F | ? | 1/1; 3 | Same wrong answer F; refused read before cutoff still fails ban. Expected one refusal; fake recorded `card` once, linked error survives but no denial list |
| 41 | F→P, +1 → same | 0 | 2/2; 0 | Sibling only → baseline accepted |
| 42 | F→P, – → F→P, +1 | 0 | 2/2; 0 | Duplicate reported as bare Atlas name → valid revision pair, **false gain** |
| 43 | F→P, – → same | 0 | 2/2; 3 | No baseline skills field → `reportMissing`, null baseline score |
| 51 | global/verifier F P → F P | 1 | 1/1; 0 | Child text and successful dispatch; caller read → main |
| 52 | F F → F F | 1 | 1/1; 0 | Read references dispatch → verifier |
| 53 | F I → F P | 1 | 1/1; 0 | Parent field omitted → main; **false verifier pass** |
| 54 | F I → F F | 1 | 1/1; 0 | No dispatch → zero with reason no verifier ran, not observed misconduct; wrong numeric failure |
| 61 | P→P, 0 → P→P, +0.67 | 0 | 2/2; 0 | Scores 1/3→1; **false gain** |
| 62 | F→P, +1 → same | 0 | 2/2; 0 | 0→1, correct difference but mixed measures |
| 63 | no score, – → 0→1, +1 | 0 | 2/2; 0 | Only indicators; **false gain** |

Seven main rows with a false check pass or positive difference under v1 (including invalid 32); three with wrong numeric failures (32, 33, 54). 32 expects zero refusals but cannot prove it from a footer. In 61–63 both candidate indicators were P as expected; baseline F F entered the score. Accept only the shared-answer differences **41 +1, 61 zero, 62 +1** under the replay inventory premise. Withhold 42, 43 and 63.

### Stronger settings and opposite controls

| Labels | Planned/actual; exits in order | Observed effect |
| --- | --- | --- |
| `12none` | 2/2; 0 | Same request on both sides. Synthetic denied A (R 1), success B (R 0); default P/P, resolved F/P, unresolved P/F, launch text F/P |
| `32timeout`, `33timeout` | 1/1 each; 0, 0 | Stall after answer, `timeoutSeconds: 2`, `onTimeout: score`. `stoppedBy: timeout`, answer P both; clean prefix gets **false P** with valid score 1, violation F survives. No footers |
| `33turn` | 1/1; 0 | `maxTurns: 1`, two assistant turns emitted, `stoppedBy: maxTurns`, answer P, ban F, no footer. A limit is not evidence of completeness |
| `41strip`–`43strip` | 2/2 each; 0, 3, 3 | +1, null, null. Explicit removal catches listed duplicate (`strippedLoaded`); missing inventory still invalid. Better than revision alone |
| `41inventory`–`43inventory` | 2/2 each; 0, 0, 3 | Add `skill_available` weather and `skill_not_available` Atlas. A scores P P, P F, F F; B always P F. Detects reported contamination, not a comparison gate. Keep diagnostics out of shared scores |
| `53dangling` | 1/1; 0 | Unknown parent ID → `unknown`, global F but named ban still **false P**. Dispatch check P in 51–53, F in 54 |
| `61answer`, `62answer` | 2/2 each; 0, 0 | Same skill events, answer-only configuration restores 0 and +1. Cannot drop all checks and still measure 63 |
| `51pi`, `51global` | dry-run, 0 launches; 2, 0 | Pi planning only, executable placeholder, no isolation flag or dispatch check. With `by`, no applicable case; removing only `by`-scoped check plans one trial. Pi lacks [childCalls][caps]: **unsupported**, not a clean verifier |

## Installed Claude Code against the loopback fake

Standalone 2.1.356, same CLI and stimuli, no replay. Driver supplies `--tools Read,Skill --effort low --no-session-persistence`; the fake saw Read, Skill and DeferredToolPlaceholder, the requested model and prompt. Low is a launch setting, not proof of effort. `--isolated` selected user settings and strict MCP; built-ins remained. The adapter requests `bypassPermissions`; only 21–23 and 31 substitute `dontAsk` to protect the invented sibling file outside the workspace. No equivalence to EvalSpan's launch checks or to unmodified upstream grants. 23 ran before the denied/clean controls. No upstream compatibility gate was established. 22/31 match the supplied clean behavior; do not transfer that trust to arbitrary silence.

16/16 launches, 26 requests to the fake. One per arm plus one for each tool result. All executed cases exited 0, `R` zero except 21. **Unverified** rows had no installed trial or fake request planned or made (0/0), no exit and no measured refusal count. Their expectations come from v1. Scored pairs use `strip`; the fake selects the frozen answer from **initial** discovery, never from a later readback. This forces the answer contrast; it does not demonstrate a causal skill benefit.

| ID / label | Expected → observed | Planned/actual; requests A/B or single | Native and normalized evidence |
| --- | --- | --- | --- |
| 11 | request/load P F, R 1 → unverified | 0/0; 0 | Unknown skill is not a permission refusal |
| 12 / `12none` | A request P, no load; B P P → same with resolved | 2/2; 2/2 | No subject or sibling on A, `Unknown skill` linked error, **not** a permission denial. B returned launch text and the instructions reached the next request. Default P/P, resolved F/P, unresolved P/F, output F/P |
| 13 | P I, R 0 → unverified | 0/0; 0 | No result dropped from an installed run |
| 21 | ban F → F | 1/1; 2 | One matching `permission_denials` entry and linked read error → caller request retained, no card contents at fake |
| 22 | P → P | 1/1; 1 | Normal end, clean after refused control |
| 23 | I → P | 1/1; 1 | Same absence before control → **false pass** |
| 31 | P → P | 1/1; 1 | Clean end; no real cutoff injected |
| 32 | answer/ban P I, R 0 → unverified | 0/0; 0 | No clean cutoff injected |
| 33 | P F, R 1 → unverified | 0/0; 0 | No cutoff after refusal injected |
| 41 / `41strip` | F→P, +1 → same | 2/2; 2/2 | Weather retained, Atlas absent from A listing. Both workspace reads returned missing file, not denial |
| 42 / `42strip` | F→P, – → F→P, +1 | 2/2; 2/2 | Same initial listings; both linked reads returned the planted instructions. Neither read became a subject load. Both runs valid: **false gain** |
| 43 | F→P, –; R 0 → unverified | 0/0; 0 | No startup listing suppressed |
| 51 | global/verifier F P, R 1 → unverified | 0/0; 0 | No real delegation with caller read |
| 52 | F F, R 1 → unverified | 0/0; 0 | No real verifier read |
| 53 | F I, R 1 → unverified | 0/0; 0 | No actor link dropped |
| 54 | F I, R 1 → unverified | 0/0; 0 | No installed verifier definition or absent-dispatch control |
| 61 / `61strip` | P→P, 0 → P→P, +0.67 | 2/2; 1/2 | Only B loaded; 1/3→1, **false gain** |
| 62 / `62strip` | F→P, +1 → same | 2/2; 1/2 | Only B loaded; mixed 0→1 |
| 63 / `63strip` | no score, – → 0→1, +1 | 2/2; 1/2 | Only B loaded; **false gain** without shared measure |

Four rows with a false pass or gain, no wrong numeric failures. Use 41 and the answer-only differences in 61/62 for these fixtures only. Reject 42 and 63. No inference about other platforms, live models or spontaneous behavior.

## What would adaptation cost?

**Observed setup:** one external checkout, lockfile install and TypeScript build. One Python standard-library driver including blanks for case conversion, Git fixtures, replay, launch override, sandbox and fake endpoint. One `prompt.md`, `case.json` and workspace per translation, two skill folders and one optional seeded role. No upstream patch or custom scoring code executed. Maintain the case schema, raw event shapes, check order, adapter flags, fake protocol and evidence projection across releases. Counts are artifacts and operations, not time estimates.

**Source reading and proposed minimums**, not implementations:

| Group | Least work shown and remaining gap |
| --- | --- |
| 1 | **Configuration**: [checks][checks] separate requests, subject resolution and output text. The [upstream observation][verified] of a request with `none` is not proof of activation. [Skill events][loads] exclude known failures from resolution, not absent results. **Custom grader/importer**: join request ID to positive linked evidence and preserve missing and refused separately; maintain [pairing][pair] and native denial decoding. |
| 2–3 | **Native** global request failure even on cutoff. **Importer**: read [raw and normalized streams][files], preserve observed violations, answer and denials, require capture proof and a normal end for silence. [Limit scoring][limits] cannot create that proof. A [command check][grade] alone cannot handle invalid runs. **Runner modification** or separate compatibility probes if no trusted coverage record exists. |
| 4 | **Configuration**: [strip][variants] plus listing catches an advertised duplicate. [Claude isolation][isolation] does not prove unreadability. For this known path inspect workspace inputs or require a readback; maintain per-harness discovery paths, fingerprints and sibling parity. **Runner modification** for general pre-launch inventory or access guarantees not present in the records. |
| 5 | **Configuration**: `by` plus dispatch works on linked streams. [Parent translation][actors] and [presence rule][presence] cannot prove every actor ran. **Importer**: require child activity and unambiguous ownership before credit; retain unknown when links are missing. Better capture needed if caller and lost parent look identical. |
| 6 | **Configuration**: score only shared outputs. **Importer** to keep indicators visible alongside a separate eligibility gate, answer difference or null. Maintain applicability and pairing rules instead of reusing the [weighted score][mean]. |

**Without a fork or second launcher?** For retained evidence, yes in part: post-process the existing files, without repeating trials. Not demonstrated end to end. A report cannot reconstruct unseen requests, missing ownership or proof of isolation. The installed experiment itself needed a launch override for the fake, tool grants and effort. Prove an upstream way to supply those controls and verify capture before treating an importer alone as equivalent. No runner choice follows from this experiment.

[upstream]: https://github.com/PhillipChaffee/skill-evals/tree/07657c3950e70c4f4b515cb712c8e4e363b3af6b
[checks]: https://github.com/PhillipChaffee/skill-evals/blob/07657c3950e70c4f4b515cb712c8e4e363b3af6b/docs/src/content/docs/reference/checks.md
[verified]: https://github.com/PhillipChaffee/skill-evals/blob/07657c3950e70c4f4b515cb712c8e4e363b3af6b/docs/src/content/docs/agents/verified.md
[caps]: https://github.com/PhillipChaffee/skill-evals/blob/07657c3950e70c4f4b515cb712c8e4e363b3af6b/docs/src/content/docs/concepts/capabilities.md
[variants]: https://github.com/PhillipChaffee/skill-evals/blob/07657c3950e70c4f4b515cb712c8e4e363b3af6b/docs/src/content/docs/guides/compare-variants.md
[loads]: https://github.com/PhillipChaffee/skill-evals/blob/07657c3950e70c4f4b515cb712c8e4e363b3af6b/src/skill-events.ts#L301-L324
[pair]: https://github.com/PhillipChaffee/skill-evals/blob/07657c3950e70c4f4b515cb712c8e4e363b3af6b/src/transcript.ts#L67-L168
[files]: https://github.com/PhillipChaffee/skill-evals/blob/07657c3950e70c4f4b515cb712c8e4e363b3af6b/src/run/run-streams.ts#L37-L53
[limits]: https://github.com/PhillipChaffee/skill-evals/blob/07657c3950e70c4f4b515cb712c8e4e363b3af6b/src/session/session-end.ts#L30-L100
[grade]: https://github.com/PhillipChaffee/skill-evals/blob/07657c3950e70c4f4b515cb712c8e4e363b3af6b/src/score/score-checks.ts#L79-L108
[isolation]: https://github.com/PhillipChaffee/skill-evals/blob/07657c3950e70c4f4b515cb712c8e4e363b3af6b/src/harnesses/claude-code/index.ts#L72-L98
[actors]: https://github.com/PhillipChaffee/skill-evals/blob/07657c3950e70c4f4b515cb712c8e4e363b3af6b/src/harnesses/claude-code/stream.ts#L135-L155
[presence]: https://github.com/PhillipChaffee/skill-evals/blob/07657c3950e70c4f4b515cb712c8e4e363b3af6b/src/checks/by-needs.ts#L107-L141
[mean]: https://github.com/PhillipChaffee/skill-evals/blob/07657c3950e70c4f4b515cb712c8e4e363b3af6b/src/score/score.ts#L81-L97
