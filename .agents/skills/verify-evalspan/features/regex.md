# JavaScript regular expression checks and limits

A maintainer writes `regex` checks with JavaScript `pattern`, `flags` (`i`, `m`, `s`, `g`) and `match` (`contains`, `not_contains`, `count:N`) without the `u` flag and over UTF-16 code units. Lookahead, lookbehind, multiline anchors, escaped input, literal `U+FFFF` and supplementary-plane characters match as JavaScript does. Each check gets one 10-second total budget across all its searches and a backtracking stack limit of 10,000,000; hitting either limit is a `grader error`, never "no match". The isolated examples exit 3. A batch that also has a failed check contributing to the result exits 4. Invalid patterns, unsupported or repeated flags (including `u`), and malformed `match` values fail validation with exit 2 `case_invalid`, naming the check without quoting the pattern.

## Sub-features

- `match-modes` default `contains` (pattern found), explicit `"match": "contains"`, `"not_contains"` (pattern absent) and `"count:N"` (exact match count `N >= 0`, passing only at `N`, failing at `N+1` and, for `N > 0`, at `N-1`).
- `js-flags` `i` (case-insensitive, including legacy non-`u` folding), `m` (multiline `^`/`$` across `\n`, `\r\n`, `\r`, `\u2028` and `\u2029`), `s` (dotall `.` crossing `\n`, `\r`, `\u2028`, `\u2029`) and `g` (accepted alongside all `match` modes). No `u` flag: astral characters count as two UTF-16 code units (`.` matches half of `😀`, `^..$` matches `🌋`, `x*` yields 3 empty matches on `😀`, `[😀x]` matches code units, `\uD83D` matches the high surrogate).
- `js-constructs` positive/negative lookahead, positive/negative/variable-length lookbehind, multiline and single-line anchors, escaped JSON input, Annex B identity/octal/brace escapes, backreferences, empty classes (`[]`, `[^]`), literal and escaped `U+FFFF`, and supplementary-plane characters in literals, escapes, classes and lookbehind.
- `time-limit` one 10-second budget per check covering compilation and every search, whether a single runaway search or many searches in one `count:N` check.
- `backtracking-limit` a stack limit of 10,000,000 slots, well above the library's 100,000 default. A check can reach it before its time runs out.
- `invalid-pattern-or-flag` invalid regex syntax (such as `"Port ("` or non-`u` reverse astral range `"[😀-😁]"`), unsupported flags (`u`, `y`, `v`, `d`, `q`), repeated flags (`ii`, `gg`), and invalid `match` values (`""`, `"count:many"`, `"count:-1"`, `"count:01"`) fail `preview` and `run` with exit 2 `case_invalid`, naming the check in `error.message` without quoting the pattern, and launch nothing.

## How to get to it (user POV)

- Write `regex` checks with `pattern`, optional `flags` and optional `match` in a native suite JSON file.
- `evalspan [--json 1] preview PLAN`
- `evalspan [--json 1] run PLAN` (answered `y` at a terminal)
- `evalspan [--json 1] show BATCH_ID`

## Driving it with verify.sh

Preconditions:

- Baseline run from `verify.sh launch`, with `verify.sh doctor "$RUN"` exiting 0.
- Copy `$RUN/fixtures/answer.json` to `$RUN/fixtures/regex-replay.json`. Run `verify.sh run "$RUN" register -- adapter register replay scripted-adapter --fixture "$RUN/fixtures/regex-replay.json" --log "$RUN/evidence/regex-launches.log"`, then confirm `replay` with `verify.sh run "$RUN" list -- adapter list`.
- In `$RUN/sandbox/work`, keep the baseline `plan.json` and `evals/geo.json` for isolated checks. Create `plan-js.json` for the matrix:

```json
{
  "version": 1,
  "suites": {"js": {"format": "evalspan", "file": "evals/js.json"}},
  "targets": {"main": {"adapter": "replay", "model": "replay-model-1"}}
}
```

For the matrix, keep `describe` in `regex-replay.json` and replace `run` with a `runs` array. For each integer case ID, copy the original `run` object, add `"when": {"case": "js:<ID>"}` and set the final `message` event's `text` to that case's input. Check CLI exits in the evidence step's `exit` file.

- **Match modes, flags, UTF-16 and JS constructs.** Write a suite `evals/js.json` and matching `runs` in `$RUN/fixtures/regex-replay.json` covering:
  - `contains`, `not_contains` and `count:N` (`count:0` at 0 and 1; `count:3` on `"a, a"` [2 -> failed], `"a, a, a"` [3 -> passed, `matches: 3`], `"a, a, a, a"` [4 -> failed, `matches: 4`]).
  - `flags`: `"i"` (`"port amsel"` vs `"Port Amsel"` and legacy folding `[a-z]+` on `"Kelvin K ſ ı İ"` -> `count:2`), `"m"` (`"^- .+$"` on `"- a\n- b\r\n- c\u2028- d\n-e"` -> `count:4`, and without `"m"` on `"- a\n- b"` -> `count:0`), `"s"` (`"Port.Amsel"` on `"Port\nAmsel"` and `"Port\u2028Amsel"` fails without `"s"`, passes with `"s"`), and `"g"` (`"a"` with `"flags": "g", "match": "count:3"` on `"a, a, a"` -> passed).
  - Lookahead (`"ship(?= it)"`, `"ship(?! it)"` with `"i"`), lookbehind (`"(?<=v)\\d+"`, `"(?<!\\w)cat\\b"` with `"i"`, variable-length `"(?<=id:\\s*)\\w+"`, astral `"(?<=✅ |🚀 )\\w+"`), escaped JSON input (`"\"cmd\":\"(?:[^\"\\\\]|\\\\.)*deploy"` on `{"cmd":"echo \"x\" deploy"}` -> passed; control `{"cmd":"a","x":"deploy"}` -> failed), literal `U+FFFF` (`"a\uffffb"`), and astral/UTF-16 checks (`"^..$"` passes on `"🌋"` while `"^.$"` fails; `"^\\🌋$"` passes on `"🌋"` and fails on `"🌊"`; `"x*"` has `count:3` on `"😀"`; `"[😀x]"` has `count:4` on `"😀x😁"`; `"\\uD83D"` matches `"😀"`).
  - Run `verify.sh answer "$RUN" js-matrix $'y\n' -- --json 1 run plan-js.json`. Expect exit 1 for the deliberate failures. Find each `js:<ID>` exactly once by `trial.case`; check its answer and each named finding. Verify `passed` versus `failed`, `matches` equal to JavaScript's UTF-16 count for `count:N`, `not_contains` and failing `contains` (omitted for passing `contains`), and zero `graderErrors` and `inconclusive`.
  - Set `ID` to `data.batch` from the run. Use `verify.sh run "$RUN" js-show -- show "$ID"` for plain output and `verify.sh run "$RUN" js-show-json -- --json 1 show "$ID"` for JSON. Both exit 0; because `show` defaults to 50 findings per page, full `data` matches `run` directly when the matrix has `<= 50` findings (otherwise page through `page.nextCursor` or compare per-page findings).

For each limit example, copy `answer.json` back to `regex-replay.json` and change only the final message text. Replace the pattern and options on `names-capital` in `evals/geo.json`. Time `verify.sh answer "$RUN" LABEL $'y\n' -- --json 1 run plan.json` separately from setup and read-back.

For each over-limit run, require exit 3, `data.exitCode: 3` and `data.outcome: "incomplete"`. Check `data.counts` for `graderErrors: 1`, `passed: 0` and `failed: 0`. The completed trial must have one `names-capital` finding with `outcome: "grader error"` and no match count. Repeat the JSON read-back with that batch ID and a fresh label. Distinguish the limits by timing and controls, not `reason` wording.

- **10-second total time limit (single search and multiple searches).**
  - Single search: use `"pattern": "^(a+)+$"` with answer `"a"` × 40 + `"b"` under `"match": "contains"`, `"not_contains"` and `"count:0"` in separate batches. Each hits the time limit. Control: `"aaaa"` passes (`contains`, exit 0) and fails (`not_contains`, exit 1).
  - Multiple searches sharing one 10-second budget: use `"pattern": "^(?:(a+)+b|.*z)$"`, `"flags": "m"`. Control: answer `"a"` × 16 + `"!z"` (1 line) with `"match": "count:1"` passes (exit 0, `matches: 1`, finishing well under 10s). Over-limit: join 8,192 copies of the same line with `"\n"` and use `"match": "count:8192"`. Expect exit 3 after one shared budget, not a fresh 10 seconds per line.
- **10,000,000 backtracking stack limit.** Use `"pattern": "^(((((a)))))+c$"`:
  - Control (above the 100,000 default, below 10,000,000): answer `"a"` × 200,000 + `"c"` passes (exit 0); with `"match": "not_contains"` and `"a"` × 200,000 + `"!"` passes (exit 0).
  - Over-limit: repeat both controls with 500,000 copies of `"a"` instead. Both must produce a grader error before 10 seconds; otherwise the timing can't rule out a timeout.
- **Invalid patterns, flags and match modes.** Edit the check named `names-capital` in `evals/geo.json` to each of: `"pattern": "SECRET-42 ("`, `"pattern": "[😀-😁]"`, `"pattern": "x", "flags": "u"`, `"pattern": "x", "flags": "q"`, `"pattern": "x", "flags": "ii"`, `"pattern": "x", "match": "count:many"`, `"pattern": "x", "match": "count:-1"`. Run `verify.sh run "$RUN" LABEL -- --json 1 preview plan.json` (and `verify.sh answer "$RUN" LABEL $'y\n' -- --json 1 run plan.json` for `"SECRET-42 ("` and `"flags": "u"`). Each exits 2 with `error.code: "case_invalid"`, `error.message` naming `names-capital`, no `SECRET-42` leaked in stdout/stderr, and zero new `run` lines in `regex-launches.log`. Control: `"pattern": "Port \\(", "flags": "imsg", "match": "count:1"` previews with exit 0.

## Gotchas

- For both timeout examples expect at least 9 and less than 25 seconds for the run, allowing CLI and adapter overhead. The 150-second `verify.sh answer` deadline is separate from the check's 10-second budget.
- Unpaired UTF-16 surrogates in JSON strings (like `\ud800`) are rejected at JSON decode time (`case_invalid`, mentioning `unpaired UTF-16`), whereas escaped regex sequences like `"\\uD83D"` are valid JSON and match the UTF-16 high-surrogate code unit.
- Invalid-pattern errors intentionally omit the pattern text so expected answers embedded in patterns never leak into CLI output; assert on `error.code`, exit code 2, and the check name.
- `target: "files"` is not built in this EvalSpan yet (`check_field_not_built`, exit 2); `regex` currently targets `last_message` (default), `trace` (see [tool-and-trace-checks.md](./tool-and-trace-checks.md)), or a single workspace file (see [case-files.md](./case-files.md)).
