# Wave 1 end-to-end workflow

A maintainer runs one multi-suite plan combining a native `evalspan` suite (with positive and negative-control `tool_used: Skill` cases and tags) and an unedited `plugin-evals` suite, staging a skill across 3 trials per case on both a checked scripted adapter and offline Claude Code (`fake-model` with `--max-turns`), then checks the planned work against the saved batch. Inspect the batch summary in `history`, individual findings in `show`, and differences in `compare`. Repeat with one trial to check the statistical limits.

## Sub-features

- `wave1-multi-suite-combined`: one multi-suite plan combines a native suite (positive `tool_used: Skill` with `result: "succeeded"` and negative-control `tool_used: Skill` with `min: 0, max: 0`) and a `plugin-evals` suite (`case.yaml` + `prompt.md` + `graders/*.md`, `runs: 3`, `max_turns: 10`), stages `retry-guide` (`SKILL.md` + listed `references/rules.md`, leaving unlisted `notes/excluded.txt` in `leftOut`), and runs 3 trials per case on both a checked scripted adapter (`turnLimit: "use-time-limit"`) and offline Claude Code (`0.1.4`) against `fake-model` (with `--max-turns 10` enforced on `plugin-evals` cases, no `--max-turns` on native cases, `turnLimit: "use-time-limit"` rejected on `claude-code` with exit 2 `plan_invalid`, `error_max_turns` translated as `status: "stopped"` whether `is_error` is `true` or `false`, and `"subtype": null` rejected strictly).
- `wave1-cross-command-agreement`: match `preview` pairings and categories to `run`, `history` batch summaries to saved counts and exit codes, and `show` and `compare` IDs to the corresponding evaluations, trials and checks in `run`. After execution, the read-only commands must leave launch logs and `$EVALSPAN_HOME` unchanged.
- `wave1-activation-controls`: activation true positives, false negatives, true negatives, false positives, precision, recall, F1 and false-trigger rate match planted true/false trigger controls in `run`, `show` and `compare`, while running without `adapter check` (no `coverage`) counts absent negative controls and missed positives as separate `inconclusive` outcomes rather than clean true negatives.
- `wave1-statistics-and-1trial-control`: multi-trial `passRate` (with closed-form 95% Bayesian Dirichlet-Categorical credible intervals), `passAll` (`pass^k`), unbiased combinatorial `passAny` (`pass@k`), paired per-case deltas (`candidate - baseline`), `stable`/`flaky` baseline stability labels, per-tag/per-suite breakdowns, and ICC(1,1) consistency match known multi-trial fixtures, while a 1-trial control (`trials: 1`) preserves identical JSON key sets, computes wide single-trial 95% CIs, emits explicit `null` with exact reason `"needs at least 2 trials per case"` for multi-trial-only fields, and prints one concise single-trial notice line in terminal output (none on 3-trial output).
- `wave1-regression-coverage`: automated offline regression tests in `e2e/wave1_end_to_end_test.go` (`TestClaudeCodeEnforcesPluginEvalsMaxTurns`, `TestWave1EndToEndOfflineWorkflowAndControls`, `TestWave1EndToEndMultiSuiteScriptedAndClaudeCode`) protect the full vertical slice in CI.

## How to get to it (user POV)

- `evalspan [--json 1] adapter check claude-code` / `evalspan [--json 1] adapter check replay`
- `evalspan [--json 1] preview PLAN`
- `evalspan [--json 1] run PLAN` (confirmed `y` at a terminal)
- `evalspan [--json 1] history`
- `evalspan [--json 1] show BATCH_ID|EVAL_ID|TRIAL_ID|FINDING_ID [--change KIND] [--target NAME] [--outcome OUTCOME]`
- `evalspan [--json 1] compare BASE_EVAL_ID CAND_EVAL_ID --change KIND [--tag TAG]...`

## Driving it with verify.sh

Preconditions:

- Baseline run from `verify.sh launch`, with `verify.sh doctor "$RUN"` exiting 0.
- Stage the skill `$RUN/sandbox/work/skills/retry-guide/SKILL.md` (`name: retry-guide`, `allowed-tools: Read`) and `references/rules.md` (plus an unlisted `notes/excluded.txt` that must stay out of trials).
- Stage the native suite `$RUN/sandbox/work/evals/native.json` (`native:1` tagged `["activation","smoke"]` with `skill-load` `tool_used: Skill, min: 1, result: "succeeded"` and `capital` `regex: "Port Amsel"`; `native:2` tagged `["activation"]` with `no-skill` `tool_used: Skill, min: 0, max: 0` and `river` `regex: "River Orin"`; plus for the scripted-only statistics recipe `native:3` tagged `["activation","reliability"]` with `skill-load` and `harbor` `regex: "Bay Mire"`).
- Stage the `plugin-evals` suite `$RUN/sandbox/work/evals/imported/` (`case.yaml` with `schema_version: "1.1"`, `name: release-check`, `runs: 3`, `tags: [imported, smoke]`, `execution.max_turns: 10`, YAML `regex: "Relay Ready"` named `release-word`; `prompt.md`; and a `tool_used` Markdown grader: `graders/skill-load.md` for `Skill` in recipe 1, `graders/tool-read.md` for `Read` in recipe 2).
- For both recipes, use the [passing scripted adapter fixture](./adapter-check.md) with capabilities `answer`, `trace`, `requests`, `results`, `delegation`, `agents`. Keep the fake model input placeholders compact (`{"$model":"Read"}`, not `{"$model": "Read"}`); the scripted adapter matches the literal JSON. Add the planted runs before registration. Emit a linked `succeeded` result for each requested skill load.

Recipes:

- **1. Combined scripted + offline Claude Code (`fake-model`) multi-suite 3-trial flow (`wave1-multi-suite-combined`, `wave1-cross-command-agreement`).**
  - Initialize offline Claude Code with `$RUN/fixtures/skill-turn.json` (`[[{"id":"toolu_skill_1","name":"Skill","input":{"skill":"retry-guide"}}]]`): `verify.sh claude "$RUN" --reply "Port Amsel. River Orin. Relay Ready." --tool-calls "$RUN/fixtures/skill-turn.json"`.
  - Pass compatibility checks for both targets:
    - `verify.sh exec "$RUN" check-claude -- /usr/bin/env PATH="$RUN/harness-bin/check:/usr/bin:/bin" "$RUN/bin/evalspan" --json 1 adapter check claude-code` (exit 0, `passed: true`).
    - Register checked `replay` with full capabilities and all 23 passing compat scenarios plus runs for `native:1` (3/3 Skill + `Port Amsel`), `native:2` (trials 1–2 no Skill -> TN, trial 3 Skill -> FP, `River Orin`), and `imported:release-check` (3/3 Skill + `Relay Ready`), then run `verify.sh run "$RUN" check-replay -- --json 1 adapter check replay` (exit 0, `passed: true`).
  - Write one multi-suite plan `plan-combined.json` combining `"native"` (`format: "evalspan"`) and `"imported"` (`format: "plugin-evals"`), `"trials": 3`, `"defaults.skills.retry-guide"` (`files: ["references/rules.md"]`), targets `"scripted"` (`adapter: "replay"`, `model: "claude-veloria-1"`, `turnLimit: "use-time-limit"`) and `"claude"` (`adapter: "claude-code"`, `model: "claude-veloria-1"`), and `"comparisons": [{"baseline": "scripted", "candidate": "claude", "change": "full-configuration"}]`.
  - Drive `verify.sh run "$RUN" preview-combined -- --json 1 preview plan-combined.json`: exit 0, `blockers` empty (Claude Code enforces `max_turns` directly), `launches.total == 18`, 6 pairings, and `targets[].skills[0]` reports `included: ["SKILL.md","references/rules.md"]` and `leftOut: ["notes/excluded.txt"]`. Control: setting `"turnLimit": "use-time-limit"` on `"claude"` exits 2 `plan_invalid` naming `enforces turn limits`.
  - Drive `verify.sh answer "$RUN" run-combined $'y\n' -- --json 1 run plan-combined.json`: exit 1, batch ID on stderr, `counts`: `plannedTrials: 18, completedTrials: 18, passed: 32, failed: 4, inconclusive: 0`; `scripted` activation `TP=6, FN=0, TN=2, FP=1, inc=0` (`precision=6/7, recall=1, F1=12/13, falseTriggerRate=1/3`); `claude` activation `TP=6, FN=0, TN=0, FP=3, inc=0` (`precision=2/3, recall=1, F1=0.8, falseTriggerRate=1`). Verify `$RUN/evidence/fake-model.log` recorded authorized `model` calls and `tools` entries issuing `Skill`, and `$RUN/evidence/claude-spy.log` shows 9 trial launches with `--plugin-dir`, `--max-turns 10` on the 3 `imported:release-check` trials, and no `--max-turns` on the 6 native trials.
  - Turn-limit hit control: use a Claude-only plan, two successive `Skill` calls (one per turn, distinct IDs) on `fake-model` and a `plugin-evals` case setting `runs: 1`, `execution.max_turns: 1`. Omit the plan's `trials` override. Both the launch check and the trial must use `--max-turns 1`. With negative `no-bash` (`tool_used: Bash`, `min: 0, max: 0`) and `final-answer` (`regex: Port Amsel`) checks, `run --json 1` exits 3, reports `status: "incomplete"` naming the turn limit and returns two inconclusive findings. Adding `no-skill` (`tool_used: Skill`, `min: 0, max: 0`) changes the exit to 4: `no-skill` fails and the other two remain inconclusive.
  - Snapshot `$RUN/sandbox/evalspan-home` and log line counts before the following read-only commands. Use `--json 1`; all must exit 0 without changing that snapshot. For the original 18-trial batch:
    - `history` matches the batch ID, counts and saved exit 1. `show BATCH_ID` matches all 36 findings and their categories and outcomes; check `show EVAL_ID` and `show FINDING_ID` against their own entries.
    - `compare SCRIPTED_ID CLAUDE_ID --change full-configuration` matches the two activation summaries, each side's IDs per case and check, and the run's comparison counts (`cases: 3, comparedCases: 3, regressions: 1, gains: 0, excludedPairs: 0`). `show BATCH_ID --change full-configuration` returns the six `native:2/no-skill` finding IDs. Control: `--change model` excludes all three pairs.
  - Unchecked Claude Code control: start a fresh run, stage the native suite and skill, then `verify.sh claude "$RUN" --reply "River Orin."` without tool calls or `adapter check`. Write a separate `plan-neg.json` in the work folder:

    ```json
    {
      "version": 1,
      "suites": {"native": {"format": "evalspan", "file": "evals/native.json"}},
      "trials": 1,
      "targets": {"claude": {"adapter": "claude-code", "model": "claude-veloria-1",
        "skills": {"retry-guide": {"path": "skills/retry-guide", "files": ["references/rules.md"]}}}}
    }
    ```

    `verify.sh answer "$RUN" unchecked $'y\n' -- --json 1 run plan-neg.json --case native:2` exits 3. Check `evaluations[0].activation`, `show EVAL_ID` and both sides of `compare EVAL_ID EVAL_ID --change full-configuration` with `--json 1`: one inconclusive, no true negatives, all four rates null. The `no-skill` finding is inconclusive, not passed.
- **2. Multi-suite planted activation, multi-trial statistics (`passRate`, 95% CI, `passAll`, unbiased `passAny`, paired deltas, `stable`/`flaky`, ICC) and 1-trial control (`wave1-cross-command-agreement`, `wave1-activation-controls`, `wave1-statistics-and-1trial-control`).**
  - On a fresh run, register and check `replay` with the planted runs below. Keep both suites and the staged skill from recipe 1, adding `native:3` and using `tool-read.md` instead of `skill-load.md` for `imported:release-check`. Set `"trials": 3`, `"comparisons": [{"baseline": "base", "candidate": "cand", "change": "model"}]` and **both** target overrides:

    ```json
    {
      "base": {"adapter": "replay", "model": "replay-model-1", "turnLimit": "use-time-limit"},
      "cand": {"adapter": "replay", "model": "replay-model-2", "turnLimit": "use-time-limit"}
    }
    ```

    Match `when.model`, `when.case` and, where needed, `when.trial`. Report cost `0.01` (`estimated: false`) for `base`, `0.03` (`estimated: true`) for `cand`.

    - Plant `base`: `native:1` 3/3 (Skill+answer), `native:2` 0/3 (Skill FP), `native:3` 2/3 (trials 1–2 pass, trial 3 no Skill + wrong answer -> FN, `flaky`), `imported:release-check` 3/3 (Read+answer).
    - Plant `cand`: `native:1` 1/3 (trial 1 pass, trials 2–3 no Skill -> FN, regression), `native:2` 2/3 (trials 1–2 no Skill -> TN, trial 3 Skill -> FP, gain), `native:3` 3/3 (gain), `imported:release-check` 3/3 (unchanged).
  - Run `preview --json 1`, `run --json 1` (exit 1), `history --json 1`, `show --json 1 <batch-id>`, `show --json 1 <base-eval-id>`, `show --json 1 <trial-id>`, `show --json 1 <finding-id>`, `show --json 1 <batch-id> --change model`, and `compare --json 1 <base-eval-id> <cand-eval-id> --change model`:
    - `preview`: eight distinct case-target pairings with three trials each, 24 planned launches and check categories `correctness`, `activation`, `adherence`. No findings exist yet.
    - `run` and `show BATCH_ID`: `plannedTrials: 24, completedTrials: 24, passed: 40, failed: 8`. Match each of the 48 distinct finding IDs, categories and outcomes by evaluation, case, trial number and check. Check the narrower `show` views against those same entries.
    - `history`: match the finished batch ID, counts, outcome and saved exit code 1. The read command itself exits 0 and does not list findings.
    - `compare`: match the run's comparison counts (`regressions: 1, gains: 3, unchanged: 4, excludedPairs: 0`). For every case and check, including unchanged checks, match each side's three IDs against the corresponding evaluation in `run`. `show --change model` must return exactly the 24 IDs from both sides of `native:1/skill-load`, `native:2/no-skill`, `native:3/skill-load` and `native:3/harbor`.
    - Activation matches planted values: `base` `TP=5, FN=1, TN=0, FP=3, inc=0` (`P=5/8, R=5/6, F1=5/7, FTR=1`); `cand` `TP=4, FN=2, TN=2, FP=1, inc=0` (`P=4/5, R=2/3, F1=8/11, FTR=1/3`), with matching deltas in `compare`.
    - Statistics match hand-computed values: `base` `passRate=8/12` (95% CI `[0.3857, 0.8614]`), `passAll=31/54`, `passAny=0.75`, `consistency=0.7`; `cand` `passRate=9/12` (95% CI `[0.4619, 0.9091]`), `passAll=7/12`, `passAny=1.0`, `consistency=5/23`; per-case `baselineStability` is `stable` on `imported:release-check`, `native:1`, `native:2` and `flaky` on `native:3`; paired deltas match (`0`, `-2/3`, `+2/3`, `+1/3`).
    - Controls: reverse `compare <cand> <base> --change model` flips delta signs; `--tag smoke` slices to `imported:release-check` + `native:1`; switching both targets to a separately registered, unchecked copy of the adapter exits 4 with `inconclusive` activation counts (`base` `inc=1, FN=0`; `cand` `inc=4, TN=0, FN=0`); confirm the same counts and recall of 1 on each evaluation in `show` and each side of `compare`; an unequal-`runs` suite (`runs: 5` 2/5 pass + `runs: 2` 0/2 pass) reports `k=2`, unbiased `passAny=0.35`, `passAll=0.08`.
  - **1-trial control:** run the same multi-suite plan with `"trials": 1` and drive `show --json 1 <base-eval-id>`, `compare --json 1 <base-eval-id> <cand-eval-id> --change model`, and plain `show`/`compare`. Verify identical JSON key sets to the 3-trial run, wide 95% CIs (`[0.1581, 0.9874]` for 1/1; `[0.0126, 0.8419]` for 0/1), explicit `k: null` and explicit nulls with reason `"needs at least 2 trials per case"` for `passAll`, `passAny`, `consistency`, `baselineStability` and multi-trial deltas wherever those fields apply (including every case, suite and tag), and exactly one `single-trial limits:` line in plain output (zero in 3-trial plain output).

## Gotchas

- `plugin-evals` schema `1.1` Markdown graders do not accept EvalSpan's native `result` field; use `result: "succeeded"` on native `evalspan` checks and standard `plugin-evals` fields (`tool`, `input_match`, `min`, `max`) in `graders/*.md`.
- Always run `verify.sh exec "$RUN" check-claude -- /usr/bin/env PATH="$RUN/harness-bin/check:/usr/bin:/bin" "$RUN/bin/evalspan" --json 1 adapter check claude-code` before running negative-control checks on Claude Code; otherwise `coverage` is withheld and absent checks remain `inconclusive`.
- Clean up every run with `verify.sh cleanup "$RUN"` once evidence is collected.
