# Did the retry guide improve the answer?

The candidate says **30 seconds**. The baseline says **5**. You see that difference three times below, but only one pair counts. The deciding evidence is what the baseline could see, not how convincingly it failed.

This is an **offline replay** through the real EvalSpan CLI. [The scripted adapter fixture](replay.json) supplies every event, including inventories, requests, results and answers. It runs no installed harness, reads no credentials and contacts no provider. It tests grading, not discovery or whether a real harness kept a skill out. [A real readback exposed that gap](#why-an-installed-harness-can-still-get-this-wrong).

## What changes?

All [five cases](cases.json) ask: “From response.txt, how many seconds should we wait before trying again? Reply with the integer only.” There's no skill command. The [HTTP response](response.txt) says `Retry-After: 30`. The shared `delay` check matches `^30$` on the final answer. Case 63 deliberately drops that check on **both** sides.

The [plan](plan.json) names only the candidate. `"baseline": {"removeSkill": "retry-guide"}` generates `candidate-without-retry-guide`. Keep [weather-guide](skills/weather-guide/SKILL.md) on both sides; remove only [retry-guide](skills/retry-guide/SKILL.md). Each pair has the same prompt, input, checks, Replay Harness 7.2.0, `replay-model-1`, low effort and tools. One trial per side, no judge. The adapter reports `Read` and `Skill` in its planted settings; **no real tools are granted or executed**.

## Preview and confirm once

Use a fresh terminal at the repository root with [Go and cached dependencies](../../CONTRIBUTING.md#for-collaborators) and `jq`. This is a source build, not a released bundle. Keep the same shell for all steps. Stop on any error or unexpected preview.

```sh
work=$(mktemp -d /tmp/retry-guide.XXXXXXXX)
export EVALSPAN_HOME="$work/home"
GOPROXY=off GOTOOLCHAIN=local go build -o "$work/" ./cmd/evalspan ./cmd/scripted-adapter
cli="$work/evalspan"
example="$PWD/examples/retry-guide"
"$cli" adapter register replay "$work/scripted-adapter" \
  --fixture "$example/replay.json" --log "$work/launches" --requests "$work/requests.jsonl"
"$cli" preview "$example/plan.json"
"$cli" --json 1 preview "$example/plan.json" | jq '.data | {comparisons, launches}'
```

Expect `candidate-without-retry-guide -> candidate (skill-availability, removing skill retry-guide)` and `Launches: 10 trial(s), 0 judge vote(s), 10 in total`. JSON `launches` is `{"trials":10,"judge":0,"total":10}`. The log should contain only `describe` lines. The compatibility warning is expected: this fixture doesn't supply compatibility probes. Don't infer non-activation from silence.

```sh
"$cli" --json 1 run "$example/plan.json" > "$work/run.json"
echo "run exit: $?"
```

Review the preview again and personally answer `y` at `Launch 10 trials now? [y/N]`. The batch ID goes to stderr. Declining exits 5 without trials; stop there. After confirmation expect exit **0**, even though three baseline answers failed. Failures on this generated baseline don't set the exit code, and neither do comparison differences. Missing or incomplete trials still matter. `ok: true` means the command worked.

## Investigate the saved batch

```sh
jq '.data | {outcome, counts, comparison: .comparisons[0]}' "$work/run.json"
grep -cx run "$work/launches"
cp "$work/launches" "$work/before"
batch=$(jq -er '.data.batch' "$work/run.json")
"$cli" show "$batch"
"$cli" --json 1 show "$batch" > "$work/show.json"
base=$(jq -er '.data.comparisons[0].baseline.evaluationId' "$work/show.json")
cand=$(jq -er '.data.comparisons[0].candidate.evaluationId' "$work/show.json")
"$cli" compare "$base" "$cand" --change skill-availability
"$cli" --json 1 compare "$base" "$cand" --change skill-availability > "$work/compare.json"
```

Expect ten `run` lines. `show` keeps the underlying findings: `delay` **failed** on baselines 41–43 and **passed** on all three candidates. In `compare`, check **Fixed** (including the input fingerprint) and **Changed** before reading **Gains**. For the planned skills versus the reported inventory, compare the requests below with the `settings` events in [replay.json](replay.json). Five requests include both skills; five include only `weather-guide`. The fixture selects the first matching rule by skill count and case, not by inspecting the workspace.

```sh
jq -c '[.case, .model, .effort, [.skills[].name]]' "$work/requests.jsonl"
jq '.data.excluded[] | {case, reasons, baselineTrialIds, candidateTrialIds}' "$work/compare.json"
jq -c '.data.cases[] | [.case, .status, .contribution.baselineScore,
  .contribution.candidateScore, .contribution.delta]' "$work/compare.json"
```

Observed `compare` terminal excerpts from this replay:

```text
  cases: 5 total, 4 compared
  checks: 3 compared, 0 regressions, 1 gains, 1 unchanged, 1 inconclusive, 4 not scored
  excluded pairs: 1
```

```text
  retry:42: skills changed (added: retry-guide); skill "retry-guide" was already observed on baseline
```

Observed JSON rows from the last command (baseline score, candidate score, then candidate minus baseline):

```jsonl
["retry:41","gained",0,1,1]
["retry:43","inconclusive",0,1,null]
["retry:61","unchanged",1,1,0]
["retry:63","inconclusive",null,null,null]
```

| Case | What the replay planted | What you can conclude |
| --- | --- | --- |
| 41 | Only the sibling reported on the baseline, `5` → `30` | Verified **within the replay**. The only entry in `data.gains` is `delay` here. |
| 42 | Same answers, but the baseline still reports `retry-guide` alongside the sibling | **Excluded pair** in `data.excluded`, not a row with a zero or an inconclusive grade. Follow its trial IDs back to `show`. The removal didn't hold. |
| 43 | Same answers, but `missing: ["skills"]` instead of an inventory | **Inconclusive comparison**. `delay` still has decided findings. `deltaReason` says observed skills were not reported. Missing isn't an empty list. |
| 61 | Clean inventory, `30` → `30`, candidate requests and loads the skill | Verified **zero**. Only `delay` is scored. Activation didn't improve this measured outcome. |
| 63 | Same events as 61, only `requested` and `loaded` checks | **No measurement**. `scoredChecks: 0`, `excludedIndicators: 2`; `deltaReason` says `no comparable scored checks remain; excluded indicators are not restored`. |

The run says `outcome: "passed"` but `comparisons[0].contributionStatus` is `inconclusive`. In saved `compare`, **`data.contribution.verified` is false and `data.contribution.delta` is null** for the mixed batch. Don't substitute a pass-rate difference for that delta. The summary counts compared checks: 43 supplies the one inconclusive check; 63 has none scored. One planted pair doesn't establish frequency or cause.

## Follow one finding

```sh
finding=$(jq -er '.data.cases[] | select(.case=="retry:61") | .checks[] |
  select(.check=="loaded") | .candidate.findingIds[0]' "$work/compare.json")
"$cli" show "$finding"
"$cli" --json 1 show "$finding" | jq '.data | {trialId, finding, evidence}'
cmp "$work/before" "$work/launches"
```

Expect `check loaded (activation)`, `finding: PASSED` and `[load by caller]`. Match `finding.requests[0].request` (`load`) to the fixture's successful `result` for `load`. `evidence` lists the adapter event ID and a zero-byte harness output: this is injection, not a captured harness session. `requested` needs only the request; even a refusal could satisfy it. `loaded` needs the linked success. Neither tests the delay.

Without compatibility proof, the four silent baseline indicator findings in `show` are `inconclusive`. In `compare` these checks specifically require the removed skill (`baseline.applies: false`); both sides are `not_scored` by default. Explicit `arm: both` can score indicators but can't turn them into task outcomes. `cmp` should exit 0 silently: no new adapter launches. Keep `show` private; it's not scrubbed. The disposable files are under `$work`; close the shell when finished to drop the home override.

## Why an installed harness can still get this wrong

The [earlier installed controls](../../docs/experiments/build-or-adapt/README.md#installed-claude-code-against-the-local-fake) used **Claude Code 2.1.356 on macOS with a local fake**, a different task (Atlas) and identical correct replies. In clean 41 the read found no file. In 42 the baseline listing omitted Atlas, but the linked `toolu_copy` result returned the instructions. EvalSpan still verified zero. **Reject that zero**: a listing isn't proof that every copy was inaccessible. Installed 43 wasn't demonstrated. This replay injects a *visible* duplicate; it doesn't repair the hidden one.

[The safeguard](https://github.com/ivanhxlabs/evalspan/issues/348) remains separate. No contribution promise until installed 41 stays usable, readable 42 blocks launch or loses its verified delta, and missing inventory 43 stays inconclusive. An exposed invalid delta blocks preview readiness. This example qualifies no harness: [Pi lacks sandbox and read protection, and Codex CLI stream silence can't establish absence](../../docs/first-release-spec.md#minimum-evidence-per-harness).
