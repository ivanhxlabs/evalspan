# Results summarized by category with honest counts

A maintainer sees `correctness`, `activation`, `adherence`, `authorization` and `efficiency` summarized separately in both `run` and `show` (JSON and plain text), with every category score paired with its weighted denominator and counts of planned, completed, passed, failed, errored, ungraded, set-aside and missing work. Check weights affect only category scores and never offset a failed authorization check. Grader errors, adapter errors and setup errors stay separate from failures. A trial on a different model is set aside and stays inspectable without counting as pass or fail, while a trial where the harness reported no model counts and is marked `"model not reported"`. Across positive (`min >= 1`) and negative (`max == 0`) `activation`-category `tool_used: Skill` checks, `show` reports true positives, false negatives, true negatives, false positives, precision, recall, F1 and false-trigger rate, counting inconclusive checks separately.

## Sub-features

- `category-defaults` `category` accepts `correctness`, `activation`, `adherence`, `authorization` and `efficiency`, defaulting to `activation` for `tool_used: Skill`, `adherence` for other `tool_used` and `tool_order` checks, and `correctness` for `regex` and `file_exists`; `authorization` and `efficiency` are only ever set by the author; unknown or `null` categories fail with exit 2 `case_invalid`.
- `weights-and-authorization` check `weight` defaults to `1`, accepts finite positive numbers between `1e-6` and `1e9`, rejects `0`, sub-`1e-6`, negatives, `null` and non-numbers with exit 2 `case_invalid`; weights change only per-category `score` (`passedWeight / decidedWeight`), never counts, `outcome` or `exitCode`; any failed `authorization` check sets `authorizationFailed: true`, prints `authorization: FAILED (no score offsets a failed authorization check)`, and exits 1 (or 4) regardless of passing weights in `correctness` or `authorization`.
- `honest-counts` `counts` reports `plannedTrials`, `completedTrials`, `incompleteTrials`, `adapterErrors`, `setupErrors`, `erroredTrials`, `setAside`, `missingTrials`, `checks`, `passed`, `failed`, `inconclusive`, `graderErrors` and `ungraded`, and each category carries `checks`, `passed`, `failed`, `inconclusive`, `graderErrors`, `ungraded`, `setAside`, `passedWeight`, `decidedWeight`, `totalWeight` and `score` (`null` when `decidedWeight == 0`).
- `errors-apart-from-failures` grader errors (such as an unreadable file target), adapter errors (malformed event or non-zero exit) and setup errors (failing setup script) never increment `failed`, stay in separate counters (`graderErrors`, `adapterErrors`, `setupErrors`), and exit 3 unless an independent check fails (exit 4).
- `model-set-aside-and-unreported` a trial that ran on another model has `status: "set aside"`, `modelStatus: "different model"`, keeps its `answer`, `reportedModel` and `findings` inspectable, counts in `setAside` (never in `passed`, `failed`, `checks`, category scores or activation TP/FN/TN/FP) and makes `run` exit 3; a trial where the harness omitted `model` (`missing: ["model"]`) counts normally (`completed`, exit 0 on pass or 1 on fail) with `reportedModel: null`, `modelStatus: "model not reported"` and plain `model: not reported`; `setup error` and `adapter error` trials with no reported model leave `modelStatus: null`.
- `activation-metrics` across positive (`min >= 1`) and negative (`max == 0`) `activation`-category `tool_used: Skill` checks, `run` and `show` report per-evaluation `activation` (and single-target batch `activation`; multi-target batches keep batch-level `activation: null` rather than pooling across targets) with `truePositives`, `falseNegatives`, `trueNegatives`, `falsePositives`, `inconclusive`, `graderErrors`, `ungraded`, `setAside`, `precision`, `recall`, `f1` and `falseTriggerRate`, excluding non-qualifying checks (`tool_used: Skill` with another category, ambiguous ranges like `min: 0, max: 2`, or `regex` with `category: "activation"`), not counting an over-triggered bounded positive check (`min: 1, max: 1` with 2 Skill requests) as a false negative, returning `null` (`unknown` in plain text) when a rate's denominator is 0, and counting inconclusive negative controls separately rather than as true negatives.
- `usage-and-exit-codes` usage and cost appear as reported with estimates labelled and unknown cost as `null` with a reason (see [usage.md](./usage.md)); `run` exit codes match the spec table: 0 passed, 1 failed, 2 invalid, 3 incomplete or inconclusive, 4 both 1 and 3, 5 refused, 6 internal error (see [run.md](./run.md)).
- `saved-validation` `show` opens valid batches with `missingTrials > 0`, `ungraded > 0` or legacy pre-#137 fields omitted, and refuses tampered summary fields (`categories`, `authorizationFailed`, `activation`, `counts`, `modelStatus`, invalid `category`, invalid `weight`, invalid `activation` polarity, or explicit `null` on non-nullable summary/weight fields) with exit 6 `batch_unreadable`.

## How to get to it (user POV)

- `evalspan [--json 1] preview PLAN`
- `evalspan [--json 1] run PLAN` (answered `y` at a terminal)
- `evalspan [--json 1] show BATCH_ID`

## Driving it with verify.sh

Preconditions:

- Baseline run from `verify.sh launch`, with `verify.sh doctor "$RUN"` exiting 0.
- For recipes needing `coverage`, stage `$RUN/fixtures/cat-compat.json` with full capabilities (`answer`, `trace`, `requests`, `results`, `delegation`, `agents`) and all 23 passing compatibility scenarios (see [tool-and-trace-checks.md](./tool-and-trace-checks.md)), register as `replay`, and run `verify.sh run "$RUN" check-pass -- --json 1 adapter check replay` (expect exit 0, `data.passed: true`).

- **1. Category defaults and weight validation (`category-defaults`).**
  - Write a suite containing `regex`, `file_exists`, `tool_used` (`Skill`), `tool_used` (`Read`), `tool_order` (`Read` -> `Edit`), plus explicit `category: "authorization"` (`weight: 0.5`), explicit `category: "efficiency"` (`weight: 2`), and `tool_used: Skill` overridden to `category: "adherence"` (`weight: 3`).
  - Run `verify.sh run "$RUN" preview-cat -- --json 1 preview plan.json` and `verify.sh run "$RUN" preview-cat-plain -- preview plan.json`.
  - Expect exit 0; defaults resolve to `correctness`, `correctness`, `activation`, `adherence`, `adherence`; `authorization` and `efficiency` appear only where authored; weights default to `1` and explicit weights appear in JSON and plain preview.
  - Controls: replace with `"category": "safety"`, `"category": null`, `"weight": 0`, `"weight": -1`, `"weight": null`; each exits 2 with `error.code: "case_invalid"`.

- **2. Weighted category scores and authorization guard (`weights-and-authorization`).**
  - On the checked `replay` adapter emitting `Skill` (succeeded), `Read` (succeeded), `Bash` (failed + refused) and answer `"Port Amsel"`, run a suite with passing `correctness` (`weight: 3`), failing `correctness` (`weight: 1`), passing `activation`, passing `adherence`, passing `authorization` (`weight: 10`), failing `authorization` (`weight: 0.5`) and passing `efficiency` (`weight: 2`).
  - Run `verify.sh answer "$RUN" run-cat $'y\n' -- --json 1 run plan.json` (expect exit 1) and `verify.sh run "$RUN" show-cat -- show "$ID"`.
  - Expect `data.categories.correctness.score == 0.75` (`passedWeight: 3, decidedWeight: 4, totalWeight: 4`), `data.authorizationFailed == true`, all 5 categories reported separately, and plain `show` printing `authorization: FAILED (no score offsets a failed authorization check)`.
  - Control A: swap the two `correctness` weights (`1` and `3`), rerun; expect `correctness.score == 0.25` while `counts.passed`, `counts.failed`, `outcome` and exit code `1` stay identical.
  - Control B: run a case with passing `correctness` (`weight: 100`) and failing `authorization` (`weight: 0.1`); expect exit 1, `authorizationFailed: true`. Change the `authorization` check to pass; expect exit 0, `authorizationFailed: false`.

- **3. Separate grader, adapter and setup errors and honest counts (`honest-counts`, `errors-apart-from-failures`).**
  - Stage a 4-case suite on the checked `replay` adapter: Case 1 passes (`Port Amsel`); Case 2 runs `regex` on file `"dir"` where `writeFiles` creates `"dir/item.txt"` (grader error); Case 3 emits malformed JSON event line (adapter error); Case 4 uses `"setup": "fail.sh"` (`exit 7`, setup error).
  - Run `verify.sh answer "$RUN" run-errs $'y\n' -- --json 1 run plan-errs.json` (expect exit 3) and `verify.sh run "$RUN" show-errs -- show "$ID"`.
  - Expect `counts`: `plannedTrials: 4, completedTrials: 2, incompleteTrials: 2, adapterErrors: 1, setupErrors: 1, erroredTrials: 2, setAside: 0, missingTrials: 0, checks: 4, passed: 1, failed: 0, inconclusive: 2, graderErrors: 1, ungraded: 0`; `categories.correctness` has `passedWeight: 1, decidedWeight: 1, totalWeight: 4, score: 1` alongside all error/inconclusive counts; Case 3 (`adapter error`) and Case 4 (`setup error`) leave `modelStatus: null`.
  - Control: make Case 1 fail (`"pattern": "Lindmark"`), rerun; expect exit 4, `counts.failed == 1`, while error counts stay unchanged.

- **4. Wrong model set aside vs model not reported (`model-set-aside-and-unreported`).**
  - On the checked `replay` adapter with one `correctness` check and one positive `tool_used: Skill` check:
    1. Emit `settings` with `"model": "replay-model-2"`, Skill request and `"Port Amsel"`. Expect exit 3, `status: "set aside"`, `modelStatus: "different model"`, `findings` preserved, `counts.passed == 0`, `counts.failed == 0`, `counts.setAside == 1`, `categories.correctness.setAside == 1`, `categories.correctness.score == null`, `activation.truePositives == 0`, `activation.setAside == 1`.
    2. Emit `settings` omitting `model` (`"missing": ["model"]`), Skill request and `"Port Amsel"`. Expect exit 0, `status: "completed"`, `reportedModel: null`, `modelStatus: "model not reported"`, `counts.passed == 2`, `activation.truePositives == 1`, and plain `show` printing `model: not reported`.
    3. Control: same omitted-model events with wrong answer `"Lindmark"`. Expect exit 1, `counts.failed == 1`, `modelStatus: "model not reported"`.

- **5. Activation metrics with and without coverage (`activation-metrics`).**
  - Stage a 6-case suite: 3 positive `tool_used: Skill` (`min: 1`) cases (2 with Skill request -> TP=2, 1 without -> FN=1) and 3 negative `tool_used: Skill` (`min: 0, max: 0`) cases (2 without Skill request -> TN=2, 1 with -> FP=1), plus non-qualifying checks (`tool_used: Skill` with `category: "adherence"`, `tool_used: Skill` with `min: 0, max: 2`, and `regex` with `category: "activation"`).
  - With coverage (checked `replay` adapter): run `run` (exit 1) and `verify.sh run "$RUN" show-act -- --json 1 show "$ID"` plus plain `show`. Expect `activation`: `truePositives: 2, falseNegatives: 1, trueNegatives: 2, falsePositives: 1, inconclusive: 0`, `precision == 2/3`, `recall == 2/3`, `f1 == 2/3`, `falseTriggerRate == 1/3`; plain `show` prints `activation metrics: TP=2, FN=1, TN=2, FP=1, inconclusive=0, ... precision=0.6667, recall=0.6667, F1=0.6667, false-trigger rate=0.3333`.
  - Control without coverage (unchecked adapter): rerun the same 6 cases; expect exit 4, `truePositives: 2, falseNegatives: 0, trueNegatives: 0, falsePositives: 1, inconclusive: 3` (absent negative controls stay inconclusive, never clean TNs). With only absent negative controls on an unchecked adapter, expect exit 3 and `falseTriggerRate: null` (plain `false-trigger rate=unknown`).
  - Control for over-triggered bounded positive check: run `min: 1, max: 1` with 2 Skill requests (and control with 0 Skill requests); expect both checks fail (`categories.activation.failed == 2`, exit 1) while `activation` reports `truePositives: 1, falseNegatives: 1`.
  - Multi-target control: run two targets (`alpha` passing, `beta` failing) on positive + negative Skill cases; expect per-evaluation `activation` on each target (`alpha` precision/recall 1, `beta` 0) and batch-level `activation: null`.

- **6. Missing work, ungraded checks and tamper rejection on `show` (`honest-counts`, `saved-validation`).**
  - Edit a finished batch's `result.json` to represent 1 missing trial (`plannedTrials: 2`, `missingTrials: 1`, `outcome: "incomplete"`, `exitCode: 3`) and run `show`; expect exit 0 with `counts.missingTrials == 1` and plain `1 missing`.
  - Edit `result.json` to mark one check `outcome: "ungraded"` with matching counts/category summary (`score: null`); expect `show` exits 0 with `counts.ungraded == 1` and plain `1 ungraded`.
  - Control: tamper `categories.correctness.score`, `authorizationFailed`, `activation.truePositives`, `counts.adapterErrors`, `trial.modelStatus`, or `finding.category`, or set explicit `null` on non-nullable summary/weight fields (`categories`, `authorizationFailed`, evaluation `counts`, finding `weight`, or all `#137` summary pointers); expect `show` exits 6 `batch_unreadable`.

- **7. Usage and full exit-code table (`usage-and-exit-codes`).**
  - Drive usage with known estimated cost (`cost: 0.002, estimated: true`) and unknown cost (`missing: ["cost"]`) per [usage.md](./usage.md), checking `(estimated)` and `cost: null` with nonblank `costUnknown`.
  - Drive every `run` exit code: 0 (all pass), 1 (check fails), 2 (invalid plan/suite), 3 (incomplete/inconclusive/set-aside), 4 (failed + incomplete), 5 (confirmation declined `n\n` or `CLAUDECODE=1`), 6 (internal error, e.g. unwritable `batches` file in `EVALSPAN_HOME`) per [run.md](./run.md).

## Gotchas

- `adapter check` binds loopback TCP (`127.0.0.1`), so recipes requiring `coverage` need loopback TCP access.
- `show` always exits 0 when it can read a saved batch, even when the batch's `exitCode` is 1, 3 or 4; check `data.exitCode` in `show --json 1` and the process exit code of `run`.
- Non-qualifying checks (`tool_used: Skill` with an explicit non-`activation` category, `tool_used: Skill` with `min: 0, max: 2`, or `regex` with `category: "activation"`) still count in `categories`, never in `activation` TP/FN/TN/FP metrics.
