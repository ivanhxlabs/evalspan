# Usage and cost

A maintainer reads each trial's `usage` (input and output tokens, cost, whether the cost is an estimate) and, when the cost isn't known, `costUnknown`: a reason why. `run` and `show` give the same values in JSON, and the plain form prints one `usage:` line per trial, except for an older saved trial with neither `usage` nor `costUnknown`, which gets none. A reported zero cost has no reason; an unknown cost always has one. When the usage may be incomplete because the stream broke, was cut off or wasn't captured to the end, the trial's `problem` gains a warning, and `show` refuses a saved result whose usage and reason contradict each other.

## Sub-features

- `usage-zero` a reported cost of 0 is `"cost":0` with `costUnknown` null; the plain line says `cost $0`.
- `usage-missing-cost` a usage event that lists `cost` in `missing` keeps its token counts, `"cost":null`, and a nonblank `costUnknown`; the plain line says `cost unknown: <reason>`.
- `usage-none` no usage event gives `usage` null and a different nonblank `costUnknown`; the plain line says `usage: unknown: <reason>`.
- `usage-totals` several usage events add up: a count stays null if any event left it out, the cost stays null if any event left it out, and `estimated` is true if any event was estimated, false if all said false, and otherwise null. When the cost is known, the plain line labels it `(estimated)`, nothing, or `(estimate status unknown)`; a missing cost shows its reason with no label, even if an event was estimated.
- `usage-overflow` usage that adds past the supported range is an `adapter error` with every finding `inconclusive`, `usage` null and a `costUnknown` that differs from both the no-usage and the missing-cost reasons.
- `usage-incomplete` usage received before a malformed event, a missing `end`, or an `end` with `captured` false or missing is kept, and `problem` gains a warning that the reported usage may be incomplete, beside its other problems, also when the trial is `set aside` for another model. It does not appear for a complete stream, a complete stream on another model, or a harness that ended `failed` with `captured: true`.
- `usage-none-incomplete` a stream that breaks, ends without `end`, or isn't captured to the end before any usage event gives `usage` null and a nonblank `costUnknown` that differs from the reason for a complete stream without usage, and no incomplete-usage warning in `problem`.
- `usage-saved` `show` refuses (exit 6 `batch_unreadable`) a saved trial with a negative token count or cost, a missing cost with no, null, empty or whitespace-only `costUnknown`, a cost beside a `costUnknown`, or a blank `costUnknown` with no usage. It opens an older trial without `usage` and `costUnknown`, or with both null, and prints no `usage:` line for it.

## How to get to it (user POV)

- `evalspan [--json 1] run PLAN`, typed at a terminal
- `evalspan [--json 1] show BATCH_ID`

## Driving it with verify.sh

Preconditions:

- Baseline run as in run.md: `doctor` passes, `plan.json` and `evals/geo.json` are in `$RUN/sandbox/work`, and `$RUN/fixtures/answer.json` holds the answer replay.
- For each scenario, copy `answer.json` to `$RUN/fixtures/<name>.json`, replace its `run.events` with the list given, register it as `replay-<name>` (`verify.sh run "$RUN" reg-<name> -- adapter register replay-<name> scripted-adapter --fixture "$RUN/fixtures/<name>.json" --log "$RUN/evidence/<name>-launches.log"`, then `verify.sh run "$RUN" list-<name> -- --json 1 adapter list` lists it), and write `plan-<name>.json`, a copy of `plan.json` whose target names `replay-<name>`. Then `verify.sh answer "$RUN" run-<name> $'y\n' -- --json 1 run plan-<name>.json`, `verify.sh run "$RUN" show-<name> -- --json 1 show <ID>` and `verify.sh run "$RUN" plain-<name> -- show <ID>`. The `run` and JSON `show` data must be byte-identical.
- Shorthands below: `S` start, `T` settings, `M` message, `E` end, all as in `answer.json`; `U(...)` is `{"type":"usage",...}`; `T2` is `T` with model `replay-model-2`; `BAD` is the string `"{\"type\":\"message\","` (the fixture writes it as one broken line).

- **Zero, missing and none.** `S T M U("inputTokens":12,"outputTokens":7,"cost":0,"estimated":false) E`: exit 0, `usage` `{"inputTokens":12,"outputTokens":7,"cost":0,"estimated":false}`, `costUnknown` null, plain `usage: 12 input and 7 output tokens, cost $0`. `S T M U("inputTokens":12,"outputTokens":7,"estimated":false,"missing":["cost"]) E`: `"cost":null`, counts kept, nonblank `costUnknown`, plain `cost unknown: <reason>`. `S T M E`: `usage` null, a different nonblank `costUnknown`, plain `usage: unknown: <reason>`.
- **Totals.** `U(12,7,0.002,estimated true)` then `U("outputTokens":3,"cost":0.002,"estimated":false,"missing":["inputTokens"])`: `{"inputTokens":null,"outputTokens":10,"cost":0.004,"estimated":true}`, plain `unknown input and 10 output tokens, cost $0.004 (estimated)`. The estimated one then one with `missing:["cost"]`: counts 24 and 14, `cost` null with a reason. Two with `estimated:false`: `"estimated":false`, no label. One `estimated:false` and one with `missing:["estimated"]`: `"estimated":null`, `(estimate status unknown)`.
- **Overflow.** `S T M U(12,7,0.002,true) X X E` where `X` is that usage with `inputTokens` 9223372036854775807 (repeat with `outputTokens`, and with `cost` 1e308): exit 3, `status` `adapter error`, finding `inconclusive`, `usage` null, `costUnknown` not the no-usage reason, plain `usage: unknown: <reason>`. Control: two plain usage events give exit 0 and counts 24, 14, cost 0.004.
- **Incomplete.** With `U` = `U(12,7,0.002,true)`: `S T M U BAD E` (adapter error), `S T M U U(cost -1) E` (adapter error), `S T M U` (cut off), `S T M U E(captured false)` and `S T M U E(missing ["captured"])` (incomplete), `S T2 M U` and `S T2 M U BAD E` (set aside). Each exits 3 with one launch in its log, keeps `usage` `{"inputTokens":12,"outputTokens":7,"cost":0.002,"estimated":true}`, and its `problem` gains a warning that the reported usage may be incomplete beside its own problem; plain `show` prints the `problem:` line with both. Controls exit 0 (`S T M U E`, completed) or 3 (`S T2 M U E`, set aside; `S T M U E(status failed, reason "the harness crashed", captured true)`, incomplete) and their `problem` has no such warning.
- **No usage before a break.** `S T M BAD E` (adapter error), `S T M` (cut off), `S T M E(captured false)` and `S T M E(missing ["captured"])` (incomplete): each exits 3 with `usage` null, a nonblank `costUnknown` that differs from the one `S T M E` gives, plain `usage: unknown: <reason>`, and no incomplete-usage warning in `problem`.
- **Saved records.** After one confirmed run of `answer.json`, edit `result.json` in its batch folder (`verify.sh exec "$RUN" edit -- /usr/bin/python3 -c ...` or `/usr/bin/sed`) one change at a time and run `verify.sh run "$RUN" show-<case> -- --json 1 show <ID>`. Refused with exit 6 `batch_unreadable`: `inputTokens` -1, `outputTokens` -1, `cost` -0.5, `cost` null with `costUnknown` left out, null, `""` or `" \t\n"`, `costUnknown` set beside `"cost":0`, `usage` null with `costUnknown` `"  "`. Opened with exit 0: all zeros; `cost` -0, which older EvalSpan saved from an adapter's `-0` (plain `cost $0`); both counts null; `cost` null with a reason (plain `cost unknown: <reason>`); `usage` null with a reason (plain `usage: unknown: <reason>`); `usage` and `costUnknown` both deleted; both null (no `usage:` line in plain show).

## Gotchas

- Keep `missing` lists exact: a field both sent and listed as missing is itself a contract break.
- Compare the `run` and `show` JSON data byte for byte; reading `result.json` alone doesn't show what the maintainer sees.
- Reasons and the warning are wording: assert that a reason is present and nonblank, that the overflow, no-usage, no-usage-before-a-break and missing-cost reasons differ from one another, and whether the warning is there, not their exact text.
