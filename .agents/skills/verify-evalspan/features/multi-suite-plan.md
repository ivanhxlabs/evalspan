# Multi-suite plans, defaults, filters and multiple trials

A maintainer runs several suites and targets from one plan, shares settings through `defaults`, overrides per-case `runs` with `trials`, filters pairings on the command line with `--case` and `--target`, and inspects every trial one by one without averaging.

## Sub-features

- `pairings` every selected case runs on every named target; `preview` lists every `(target, case)` pairing with its trial count (`data.pairings` in JSON and `Pairings:` in plain text) and the total launches.
- `defaults` fills missing `adapter`, `model` and `effort` fields on each target, and a value on a target replaces the whole field without merging; `preview` reports each field's source (`defaults` or `target`). `turnLimit` is rejected in `defaults` (exit 2 `plan_invalid`). Registered adapters validate `effort` against their `describe` settings and receive it in the run request.
- `trials-override` plan `trials` overrides a case's `runs`; without either, a native case gets 1 trial. `preview` discloses `trialsSource` (`plan`, `case`, `default`).
- `short-model-name` a short model name listed in the adapter's `describe` (on a target or inherited from `defaults`) makes the plan invalid with exit 2 `plan_model_short_name` and a message saying to write the full model name.
- `filters` `preview` and `run` accept repeatable `--case SUITE:ID` and `--target NAME`. Repeated values of one flag mean "or", different flags mean "and", unselected targets aren't described or launched, and an empty selection exits 2 `selection_empty`.
- `case-identity` cases are identified as `SUITE:ID` across suites (even when two suites share an integer ID), suite paths are relative to the plan file rather than the working directory (absolute paths exit 2 `plan_invalid`), and moving a case to another position in its suite file leaves its `SUITE:ID` identity unchanged.
- `per-trial-findings` multiple trials of one case are listed individually in `run` and `show` (JSON `evaluations[].trials[]` and plain `<case> on <target>, trial <N>`) and never averaged into a single finding: one failing trial among passing trials exits 1 (`failed`).

## How to get to it (user POV)

- `evalspan [--json 1] preview PLAN [--case SUITE:ID]... [--target NAME]...`
- `evalspan [--json 1] run PLAN [--case SUITE:ID]... [--target NAME]...`
- `evalspan [--json 1] show BATCH_ID`

## Driving it with verify.sh

Preconditions:

- Baseline run from `verify.sh launch`, `verify.sh doctor "$RUN"` passes.
- Write a multi-run fixture `$RUN/fixtures/multi.json` with `describe` declaring `"settings":[{"name":"effort","values":["low","high"]}]` and `"shortModelNames":["swift","steady"]`, plus `"runs"` entries matching `case`, `trial`, `model`, and `effort` (using `scripted-adapter`'s `"when"` matcher). Register it as `first` (with `--log "$RUN/evidence/first.log"` and `--requests "$RUN/evidence/first.requests.jsonl"`), and register a second fixture `$RUN/fixtures/second.json` (also declaring `"effort"` accepting `"high"` in `describe.settings` and a valid `"run"` emitting `model: "second-model-1"`) as `second` (with `--log "$RUN/evidence/second.log"`).

- **Multi-suite, multi-target pairings.** Write `$RUN/sandbox/work/suites/geo/cases.json` with cases `7` (no `runs`, expects `Port Amsel`) and `12` (`runs: 2`, expects `River Orin`), and `$RUN/sandbox/work/suites/math/cases.json` with case `7` (no `runs`, expects `42`). Write `$RUN/sandbox/work/plans/nested/plan.json` referencing `"../../suites/geo/cases.json"` as `geo` and `"../../suites/math/cases.json"` as `math`, with targets `alpha` (`first`, `replay-model-1`) and `beta` (`first`, `replay-model-2`). Run `verify.sh run "$RUN" preview-multi -- --json 1 preview plans/nested/plan.json` (and once without `--json 1`). Expect exit 0, 6 pairings (`alpha` and `beta` × `geo:7`, `geo:12`, `math:7`) and `launches.total` 8. Run `verify.sh answer "$RUN" run-multi $'y\n' -- --json 1 run plans/nested/plan.json`: expect exit 0, 2 evaluations (`alpha`, `beta`), 8 completed trials, 8 passed checks, and 8 `run` lines in `first.log`.
- **Case identity and plan-relative paths.** Swap the order of cases `7` and `12` in `suites/geo/cases.json` and run `preview` again: `geo:7` still carries the capital prompt and `geo:12` still carries the river prompt; `math:7` stays distinct from `geo:7`. Write a plan whose suite `file` is an absolute path (`$RUN/sandbox/work/suites/geo/cases.json`): `preview` exits 2 `plan_invalid`.
- **Defaults and target replacement.** Write a plan with `"defaults": {"adapter": "first", "model": "replay-model-1", "effort": "high"}` and targets `"alpha": {}`, `"beta": {"effort": "low"}`, `"gamma": {"adapter": "second", "model": "second-model-1"}`. Run `preview --json 1` and plain `preview`: `alpha` has `first`/`replay-model-1`/`high` (all `sources` `"defaults"`), `beta` has `first`/`replay-model-1`/`low` (`effort` source `"target"`), `gamma` has `second`/`second-model-1`/`high` (`adapter` and `model` source `"target"`, `effort` `"defaults"`). Run confirmed and check `first.requests.jsonl` received `"effort":"high"` for `alpha` and `"effort":"low"` for `beta`. Also verify `"defaults": {"turnLimit": "use-time-limit"}` exits 2 `plan_invalid`.
- **Trials override and default.** Preview `plans/nested/plan.json` without plan `trials`: `geo:7` has `trials: 1` (`trialsSource: "default"`), `geo:12` has `trials: 2` (`trialsSource: "case"`). Add `"trials": 3` to the plan and preview again: every case has `trials: 3` (`trialsSource: "plan"`), overriding `geo:12`'s `runs: 2`. Change `"trials": 1`: `geo:12` drops to `trials: 1` (`trialsSource: "plan"`).
- **Short model names.** Put `"model": "swift"` in `defaults` with target `"alpha": {}`: `preview --json 1` exits 2 `plan_model_short_name` and the error message tells the maintainer to write the full model name. Override `"model": "replay-model-1"` on `"alpha"`: `preview` exits 0. Put `"model": "steady"` directly on a target: exits 2 `plan_model_short_name`.
- **CLI filters (`--case`, `--target`).** On a plan with suites `geo` (`7`, `12`), `math` (`7`) and targets `alpha` (`first`), `beta` (`first`), `gamma` (`second`):
  - `preview --case geo:7 --case math:7`: 6 pairings (`alpha`, `beta`, `gamma` × `geo:7`, `math:7`).
  - `preview --case geo:12 --case math:7 --target alpha --target gamma`: 4 pairings (`alpha` and `gamma` × `geo:12`, `math:7`).
  - `run --case geo:7 --target alpha` answered `y`: 1 trial (`alpha` / `geo:7`), exit 0, and `second.log` gains neither `describe` nor `run`.
  - `preview --case missing:1`, `preview --target missing`, `preview --case geo:7 --target missing`: each exits 2 `selection_empty` with zero launches.
- **Multiple trials shown one by one.** Configure `multi.json` so `geo:7` trial 2 returns `"Lindmark"` while trials 1 and 3 return `"Port Amsel"`. Run a plan with `"trials": 3` on `geo:7` answered `y` (`--json 1` and plain `show <ID>`): exit 1, `outcome: "failed"`, `counts` has `plannedTrials: 3`, `completedTrials: 3`, `passed: 2`, `failed: 1`, and `evaluations[0].trials` (and plain `show`) lists trial 1 (`passed`), trial 2 (`failed`) and trial 3 (`passed`) individually. Control: when trial 2 also returns `"Port Amsel"`, exit 0 with 3 individual passing trials.

## Gotchas

- `scripted-adapter`'s `"runs"` entries are matched in order against the request's `case`, `trial`, `model` and `effort`, falling back to `"run"` when no entry matches.
- Always pass `--json 1` assertions on `error.code` and exit code, except for the short-model-name criterion which also requires the message to say to use/write the full model name.
- Check both JSON and plain text outputs for `preview` and `show` so pairings, setting sources and individual trial blocks are verified on the human-readable surface too.
