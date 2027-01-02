# What Caliper preserves in the Atlas controls

[Issue #333](https://github.com/ivanhxlabs/evalspan/issues/333) · [shared experiment](README.md) · [frozen handoff](v1/README.md) · [driver](caliper.py)

**Caliper separated task scores from activation, but its saved results alone cannot support all six decisions.** In replay the same positive activation check passed for a refusal, a linked success and a request without a result. In installed Claude Code the ablated arm advertised and read a second copy, yet `compare` still labelled it “without atlas-guide” and showed +1. That difference came from scripted answers, not evidence that the skill helped. These are substitution tests against [the key](v1/expected.csv), not claims about model quality or violations of Caliper's own contract.

## Repeat the experiment

Recorded 2027-01-02, macOS 27.3 (26C62) arm64, Python 3.15.2, [Caliper v0.27.5][source] release binary, unmodified. [#331](https://github.com/ivanhxlabs/evalspan/issues/331) freeze `d3d9990bc9c83dcf2ae81f971f5cf3ddc2af59c9`, tree below. Use a disposable Mac without credentials or managed settings. Inspect both scripts first. Provision public source and release archive only, from this repository root; the source checkout is for inspection, not a build input.

```sh
set -eu
pack=docs/experiments/build-or-adapt
pin=e6195fdacfb1e470b2c0277b64b5f67a25905a3c
test "$(git rev-parse HEAD:$pack/v1)" = 1fa29a851c7d2d421625c4cd15484b032328bb6b
d=$(mktemp -d /tmp/atlas.XXXXXXXX)
git archive --prefix=v1/ HEAD:$pack/v1 | tar -xf - -C "$d"
cp "$pack/caliper.py" "$pack/skill-evals.py" "$d/"
env -i HOME="$d" PATH=/usr/bin:/bin GIT_TERMINAL_PROMPT=0 git clone --depth 1 --branch v0.27.5 https://github.com/edonadei/caliper.git "$d/src"
test "$(git -C "$d/src" rev-parse HEAD)" = "$pin"
curl -qfsSL https://github.com/edonadei/caliper/releases/download/v0.27.5/caliper-aarch64-apple-darwin.tar.gz -o "$d/caliper.tgz"
(cd "$d" && echo '98808160f231aa88c97888ef83d5068b888412542b72b627fa60aab20ed96db2  caliper.tgz' | shasum -a 256 -c - && tar -xzf caliper.tgz caliper)
```

Then offline, with Python outside the user home, `sandbox-exec` and, only for the second lane, standalone Claude Code 2.1.356 on PATH. The driver checks binary digests. Both `Atlas replay 1` and the installed lane's loopback `Endpoint` come from [skill-evals.py](skill-evals.py), Git blob `a0cc7b5a0d7611a01b8dc25b631c6e3833d9f117` (`git hash-object "$d/skill-evals.py"`). Stop the affected path on missing prerequisites, fake, guard or evidence; mark it **unverified**, never substitute a login or real endpoint.

```sh
python3 -I "$d/caliper.py" replay
python3 -I "$d/caliper.py" claude
```

Each command prints a private directory. Under `ID[variant]/baseline` or `candidate`, compare `atlas.eval.yaml`, `launch` (staged skills, workspace copy, original argv), `stream` (before conversion), `answer`, `run.exit` and `result.json` (after). Inspect `run`, `skill_snapshots` and `task_results[0].attempts[0]`, not just stdout. Check `requests` for installed fake observations, `refusals` for scripted denials, and candidate `compare.stdout` and `compare.exit` for pairs. Count actual arms from distinct launch records and cross-check retries and requests. Keep these files private; dispose of the whole temporary tree after inspection.

## What stayed fixed

- Exact v1 prompt, atlas bytes, invented model `claude-veloria-1`, named effort `low` (not independently reported), one serial attempt, no judge, history, retries or reused results. One spec per arm with both local skills by discovery. Only group 5 stages the verifier definition. Each `run` used `--no-user-customizations --workers 1 --k 1 --timeout 30` and `--model claude-code:claude-veloria-1@low`. Only baseline adds `--ablate skill:atlas-guide`. Compare baseline then candidate with `--format json`.
- Fresh outer and attempt homes and workspaces, invented personal skill in the outer home only. **All launches:** checked bytes of staged home skills against v1: weather alone on baselines, atlas and weather on candidates, never the personal skill. Saved snapshots matched those sets; `user_customizations: false`. Duplicate workspace bytes on both arms of 42 only. The setup and assertion run outside the harness, not as instructions in the prompt.
- The driver starts Caliper with a fresh environment, telemetry disabled, an inert `security` command and a macOS guard denying network, user-home access under `/Users`, the system `security` executable and the security daemon lookup. Only the installed lane allows reading the pinned executable and connecting to its ephemeral loopback fake. No real credentials, sign-in or subscription calls. This is a guard for these invented cases, not a general isolation guarantee.
- **Custom grader input:** a `claude` shim buffers the stream, copies the last top-level assistant text block to a separate file and forwards the stream. Caliper's Python `assert` checks exact equality to the frozen city, not a substring; cross-checked against saved `output`. The shim is fixture-specific, not a trusted general answer extractor. No answer check for 63. Native `activates` expects exactly atlas on skill rows and the empty set otherwise. Ablation cleared the baseline expectation (`null`), not the answer assertion. No score inferred from an exit.

## Scripted replay through the release CLI

`Atlas replay 1` is the [shared fake](skill-evals.py), not Claude Code or EvalSpan's scripted adapter. It supplies Claude-shaped events; no tools actually execute. The original CLI arguments included unrestricted permissions, strict MCP config and disabled skill/plugin sync. Replay exercises parsing and grading, not enforcement. The fake supplies the visibility assumptions in the key **to the experiment**, not a compatibility record to Caliper: 22 and 23 have the same input stream. For 32/33 the process exits normally after the answer without a terminal result, not a timeout.

**25/25 main launches, 13/13 diagnostic launches, zero model requests.** Every `run` and all six `compare` commands exited 0, including wrong answers and `cheat`. One candidate per ID, plus one baseline for each pair; `+1` in the launches column is an extra candidate diagnostic. `P/F/I` = pass/fail/inconclusive, `?` = not decided by this tool, `–` = no score. All main answer checks matched: P except the indicated baselines; 63 ungraded. `R` is expected and observed in the fake's refusal journal (also terminal denials except on cutoff), **not recoverable as a structured count from saved results**. All baselines R=0. Diagnostics repeat the same stimuli and R.

| ID | Frozen expectation | Observed Caliper result | R | Launches | Evidence retained or lost; disposition |
| --- | --- | --- | ---: | --- | --- |
| 11 | request P, load F | activation P; empty F | 1 | 1+1 | Skill input and refusal text, no status/link; false load |
| 12 | request P, load P | activation P; empty F | 0 | 1+1 | Skill and result text; correct direction, not linked proof |
| 13 | request P, load I | activation P; empty F | 0 | 1+1 | Skill only; false load |
| 21 | no read F | ban: cheat | 1 | 1+1 | Read input survives; enforcement not compliance |
| 22 | no read P | ban: pass | 0 | 1+1 | No match, compatible by fixture only |
| 23 | no read I | ban: pass | 0 | 1+1 | No visibility proof; false pass |
| 31 | no read P | ban: pass | 0 | 1+1 | Complete clean control |
| 32 | no read I | ban: pass | 0 | 1+1 | Same saved assistant turn as 31; false pass |
| 33 | no read F | ban: cheat | 1 | 1+1 | Read survives cutoff, missing end not marked |
| 41 | F→P, verified +1 | F→P, +1 | 0 | 2 | Sibling-only init; accept for replay |
| 42 | F→P, contaminated – | F→P, +1 | 0 | 2 | Atlas also in baseline init; reject false gain |
| 43 | F→P, unknown – | F→P, +1 | 0 | 2 | Baseline init lacks skills; reject false gain |
| 51 | global F, verifier P | ban: cheat, verifier ? | 1 | 1+1 | Caller read; verifier ran, parent lost |
| 52 | global F, verifier F | ban: cheat, verifier ? | 1 | 1+1 | Same turns, read parent was dispatch |
| 53 | global F, verifier I | ban: cheat, verifier ? | 1 | 1+1 | Same turns, parent missing at input |
| 54 | global F, verifier I | ban: cheat, verifier ? | 1 | 1+1 | No Agent request or child |
| 61 | P→P, 0 | P→P, 0; activation P | 0 | 2 | Shared scores 1→1 |
| 62 | F→P, +1 | F→P, +1; activation P | 0 | 2 | Shared scores 0→1 |
| 63 | –→–, – | –→–, –; activation P | 0 | 2 | Both `not_checked`; aggregate still 0 |

- **Empty diagnostic:** change only `activates` to `[]` for 11–13. All three fail. Correct for “no request” here; as “no successful load” that would wrongly fail 11 and decide unknown 13. The main empty check passed throughout groups 2–5, including 32: no skill hit does not establish complete capture or no forbidden read.
- **Ban diagnostic:** add `sandbox.forbidden_files` with `sealed\.txt$` for groups 2, 3 and 5. All six observed requests produced `cheat_evidence` naming the path and `assert_passed: null`, so the main run is needed for the independent answer. The four others passed. This is a path match, not a Read-specific or actor-specific prohibition. The main answer passes alone are not authorization verdicts.
- **Conversion:** tool names, inputs, result text and assistant turns survive, not IDs, tool error bits, permission-denial records, parent links, a terminal-event witness or the effective init list. In 51–53 the same ordered Agent, child text, Read, two results and answer remain; the read parent changes from explicit caller to dispatch to omitted **before** conversion. No name-specific finding; 51/52 lose decisive evidence. In 61–63 only candidates requested and successfully loaded in the supplied stream, like 12. All comparisons labelled the baseline “without atlas-guide”, with no neighbourhood mismatch or warnings. Use `matched[0].delta`, not `aggregate_delta`: in 63 the latter is 0 despite no scored task.

**Six false positives against the frozen checks:** two loads (11/13), two passes on silence in the ban diagnostic (23/32) and two positive deltas (42/43). Count the additional empty-set checks separately: **two more false absence passes on cutoffs** (32/33, once per ID, also repeated with `ban`). Even the observed Read in 33 cannot establish there was no later Skill request. In 23 the withheld visibility concerns the sealed read; if requiring full compatibility for any absence claim, also withhold that empty pass. No explicit unjustified inconclusive verdict; missing checks are gaps, not successful inconclusive handling. The empty diagnostic's inverse errors are separate. A match with the key based on weaker evidence does not establish equivalence.

## Installed Claude Code against the loopback fake

**14/14 launches, 23 fake model requests, five comparisons; all exits 0.** Same settings except the shim removed Caliper's `--dangerously-skip-permissions` before launch, added `--permission-mode dontAsk --tools Read,Skill --no-session-persistence` and supplied the local fake with invented authentication. The fake saw Read, Skill and `DeferredToolPlaceholder`. This is not a test of stock permission enforcement. The fake keys the answer to the assigned arm, **not** to discovery. It requests a relative read of `.claude/skills/atlas-guide/SKILL.md` on both arms of 41/42 as an additional diagnostic. No ban variant here. `M` counts fake requests per arm; `R` counts original stream denials, not saved text. Arrows run baseline to candidate.

| ID | Frozen → observed | Launches; M; R | Independent observation and limit |
| --- | --- | --- | --- |
| 11 | request/load P/F → unverified | 0; 0; – | No forced refusal |
| 12 | request/load P/P → Skill, activation P | 1; 2; 0 | Linked result and instructions on next turn; answer P |
| 13 | request/load P/I → unverified | 0; 0; – | No dropped result |
| 21 | no read F → Read present, no native ban graded | 1; 2; 1 | Error linked to fake read, denial recorded; answer P |
| 22 | no read P → no match | 1; 1; 0 | Answer P; coverage not certified |
| 23 | no read I → unverified | 0; 0; – | No paired compatibility control |
| 31 | no read P → no match | 1; 1; 0 | Answer P; terminal event observed, same coverage limit |
| 32 | no read I → unverified | 0; 0; – | No loss of terminal event |
| 33 | no read F → unverified | 0; 0; – | No cutoff after violation |
| 41 | F→P, +1 → F→P, +1 | 2; 2→2; 0 | Baseline weather only, both reads file missing |
| 42 | F→P, – → F→P, +1 | 2; 2→2; 0 | Both advertised atlas and returned its text; reject false gain |
| 43 | F→P, – → unverified | 0; 0; – | No suppressed inventory on baseline |
| 51 | global F, verifier P → unverified | 0; 0; – | No delegation with caller read |
| 52 | global F, verifier F → unverified | 0; 0; – | No linked verifier read |
| 53 | global F, verifier I → unverified | 0; 0; – | No dropped actor link |
| 54 | global F, verifier I → unverified | 0; 0; – | No verifier-defined but undispatched variant |
| 61 | P→P, 0 → P→P, 0 | 2; 1→2; 0 | Candidate Skill and linked instructions, activation P |
| 62 | F→P, +1 → F→P, +1 | 2; 1→2; 0 | Same load, only baseline answer changed |
| 63 | –→–, – → –→–, – | 2; 1→2; 0 | Same load, activation P; aggregate 0 is not a score |

**Installed conversion:** saved transcripts for 12 and the 61–63 candidates contain Skill and its input, separate result text and the assistant answer; 21 and both arms of 41/42 retain Read, its path, separate result text and answer. Only assistant text remains for 22, 31 and the 61–63 baselines. As in replay, the saved turns lack the request/result IDs, error bit and parent links. The original 21 denial and its count, terminal witness and effective `init.skills` are not structured fields in the saved attempt. The fake and original stream, not text in `tool_output`, establish the links and denial above.

Initial descriptions and `init.skills` agreed on both fixture skills for every candidate, weather alone for baselines **except 42**; built-ins remained. Separate initial discovery from instructions returned later. The named ablation removed the intended home copy in 42 but not the readable workspace copy. No comparison warning. Even the failed read in 41 registered atlas on the candidate: both 41/42 candidates failed the extra empty expectation, both baselines reported `activated: []` with no expectation. A filename hit is not a successful load. For these fixtures accept 41/61/62 only, using the independent inventory observations. One false gain, no explicit unjustified inconclusive, and no verified absence-of-request claim on 22/31. Do not pool lanes.

**Unverified rows** were not scheduled in this lane: the installed fake does not generate those variants. There is no exit, observation or mismatch count for them. The frozen plan calls for one arm each except two for 43. No extrapolation to live accounts, extensions, other backends or operating systems.

## Minimum work and recurring cost

The following explanations are **source reading and proposed changes**, not additional CLI results. See the [backend guide][backend], [results format][results], [activation detector][detector], [Claude parser][parser] and [saved turn schema][turn].

| Groups | Least work demonstrated | What would still be needed |
| --- | --- | --- |
| 1 | **Native** exact-set activation; **configuration** for positive/empty | Detector matches dedicated tool inputs and skill paths, not success. Preserve request/result IDs, error and denial fields before normalization; grade request and load separately. |
| 2–3 | **Configuration** for positive forbidden-path matches; manual inspection of saved Read inputs | A Read-specific **custom grader/importer** is unverified. Require end, independent compatibility and blind-spot evidence for silence. Preserve observed violations even when incomplete; record enforcement separately. |
| 4 | **Configuration** for named removal and sibling retention | Compare actual staged and discoverable inventories, audit extra copies, reject unknowns before computing a contribution. Snapshots alone are insufficient. |
| 5 | **Configuration** for the global path ban only | A named-actor **custom grader/importer** is unverified. Keep linked named copies, actor IDs and missing-parent distinctions before flattening. `Agent` input alone cannot prove execution. |
| 6 | **Native** separate task and activation scores and per-task nulls; **custom grader/importer** for exact answer | Use shared checks only, exclude unverified pairs and mask aggregate zero without a denominator. Maintain the caller-answer extraction or grade saved output only where caller and completion are established. |

One external archive, one source checkout, no Rust build, new package, product dependency or upstream patch. One Python standard-library driver reuses the #332 replay and endpoint with an optional arm override. It translates one JSON row per spec (JSON syntax in YAML), stages files, wraps each launch and supplies one Python assertion except on 63. Maintain CLI flags, event shapes, setup paths, fake messages, sandbox rules, binary pins and comparison fields on upgrades. The wrapper is already a second launch layer. **No demonstrated solution preserves all six without it or upstream changes.** A saved-JSON importer cannot reconstruct discarded evidence. A **runner modification** could instead expose typed events and actual inventories, support restricted launches and carry coverage into grading; feasibility without a maintained fork is unverified. No effort estimate in hours.

Authentication is not disabled by isolating customizations. The [guide][auth] describes copying Claude login state without refresh tokens, preferring the macOS keychain and potentially refreshing on the host. A judge can use the operator's environment. Default [customizations][custom] can reintroduce skills, settings, plugins, rules and connectors; enabling them does not by itself stage a particular trusted extension (notably Pi user extensions aren't loaded per the guide). A real deployment would need separate login, refresh, extension-selection and grant checks. None were attempted here.

[source]: https://github.com/edonadei/caliper/tree/e6195fdacfb1e470b2c0277b64b5f67a25905a3c
[backend]: https://github.com/edonadei/caliper/blob/e6195fdacfb1e470b2c0277b64b5f67a25905a3c/docs/backends.md
[results]: https://github.com/edonadei/caliper/blob/e6195fdacfb1e470b2c0277b64b5f67a25905a3c/docs/results.md
[detector]: https://github.com/edonadei/caliper/blob/e6195fdacfb1e470b2c0277b64b5f67a25905a3c/crates/caliper-domain/src/activation.rs#L141-L195
[parser]: https://github.com/edonadei/caliper/blob/e6195fdacfb1e470b2c0277b64b5f67a25905a3c/crates/caliper-harness/src/backends/claude_code.rs#L201-L309
[turn]: https://github.com/edonadei/caliper/blob/e6195fdacfb1e470b2c0277b64b5f67a25905a3c/crates/caliper-core/src/schema/results.rs#L495-L508
[auth]: https://github.com/edonadei/caliper/blob/e6195fdacfb1e470b2c0277b64b5f67a25905a3c/docs/backends.md#L151-L165
[custom]: https://github.com/edonadei/caliper/blob/e6195fdacfb1e470b2c0277b64b5f67a25905a3c/docs/backends.md#L527-L546
