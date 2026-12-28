# EvalSpan verification map

This directory is the maintained source for verifying what a maintainer can do with the `evalspan` executable. Read this index before driving, then follow the matching feature file.

## Baseline preconditions

- A run made by `verify.sh launch` from the checkout under test, with `verify.sh doctor "$RUN"` exiting 0.
- `EVALSPAN_HOME=$RUN/sandbox/evalspan-home` does not exist yet, so no adapters are registered.
- `$RUN/fixtures/answer.json` replays one attempt for `run`, and `$RUN/sandbox/work` holds `plan.json` and `evals/geo.json` (see run.md).
- `$RUN/fixtures/replay.json` holds the valid describe reply (`scripted 0.3.1`, `Replay Harness 7.2.0`, capabilities `answer, requests, results`, setting `effort (low, high)`, short model names `swift, steady`).
- Never drive the maintainer's own `~/.evalspan`, register a real harness as an adapter, or sign a harness in for real. Use installed harnesses only against the guarded fake service via `verify.sh claude`, `verify.sh pi` or `verify.sh codex`.

## Driving conventions

- In the recipes, `verify.sh` means `.agents/skills/verify-evalspan/scripts/verify.sh` from the repo root, and `F=$RUN/fixtures/replay.json`, `L=$RUN/evidence/replay-launches.log`.
- `verify.sh run "$RUN" LABEL -- ARGS` runs `evalspan ARGS`; `verify.sh exec "$RUN" LABEL -- PROGRAM ARGS` runs anything else. Both use the sandbox environment and working folder.
- Start each recipe from the baseline unless its preconditions say otherwise. Use a new run (`launch`) rather than repairing a dirty one.
- Assert on the JSON `error.code` and the exit code, not on message wording. Check the plain-text form once per feature.

## Proof and skip reporting

- CLI proof is the step folder: `cmd.txt`, `stdout`, `stderr`, `exit`, `adapters.json.after`, and for an `answer` step `terminal`.
- A mutation also needs a second, read-only view: `adapter list` after `register` or `remove`.
- Side effects count: the registry file and its permissions, the adapter launch log, and that `$RUN/sandbox/home/.evalspan` was not created when `EVALSPAN_HOME` is set.
- Name the feature ID and step folder for each claim. Report an entry point you didn't drive as not verified, with the reason.

## Feature entry contract

Each feature file starts with an H1 and one paragraph on what the maintainer sees, then four H2s in order: `Sub-features`, `How to get to it (user POV)`, `Driving it with verify.sh` (starting with `Preconditions:`), and `Gotchas`.

## Features

- [Register an adapter](./adapter-register.md): `adapter register`, describe checks, refusals that save nothing.
- [List adapters](./adapter-list.md): `adapter list` in text and JSON, including an adapter whose describe now fails.
- [Remove an adapter](./adapter-remove.md): `adapter remove`, built-in and unknown names.
- [Check an adapter offline after an update](./adapter-check.md): `adapter check NAME` offline against the fake model service, all 24 scenarios, hiding one request/result/refusal, `(adapter, harness, system)` staleness, `preview` status and command, external adapters without `translate`, and built-in `claude-code`.
- [Built-in adapter subprocess interface (`adapter-exec`)](./builtin-adapter-exec.md): hidden `evalspan adapter-exec <name> describe|run|translate` for `claude-code`, `pi` and `codex-cli`, strict argument/stdin rejection, offline `translate` matching `run`, direct `run` without `builtIn` and `SIGTERM` process-group stop, `evalspan run` subprocess boundary with uniform `request.json` and `0600` Codex telemetry, and unified built-in `adapter check`.
- [EvalSpan's folder](./evalspan-home.md): `EVALSPAN_HOME`, `~/.evalspan`, repository and permission rules.
- [Output and exit codes](./output-and-exit-codes.md): `--json 1`, `--help`, usage errors, exit codes 0, 2, 5 and 6.
- [Preview, run and show](./run.md): native suites and plans, the terminal confirmation, strict events, the batch folder, `run` exit codes 0 to 6.
- [Find evidence with `history` and `show`](./history-and-show.md): `history` batch listing and statuses, `show ID` for batches/evaluations/trials/findings/evidence, all 9 filters (including `--tag` and `--change`), `--limit` 50 (1..200) and `--cursor` pagination with change detection, stable finding IDs after filtering and new grades, 2 findings without the rest of the trial, coding-agent provider warning, and zero harness/judge launches.
- [Compare two evaluations](./compare.md): `compare BASE CANDIDATE --change KIND [--tag TAG]...` for all declared change kinds without saving anything, repeatable `--tag` slicing, `contextFiles` held fixed on `skill-revision` and `skill-availability` while allowed on `context-delivery`, plan `comparisons` summaries after `run`, undeclared-difference exclusion without relabeling, check-version matching, reported model/judge provider notes and missing-model exclusion, denied-folders and earlier-conversation disclosure, unchanged exit codes, and `show --change`.
- [Reliability, Bayesian intervals and paired statistics](./statistics.md): per-case, per-tag and suite `passRate` with closed-form 95% Bayesian Dirichlet-Categorical credible intervals, `passAll` (`pass^k`), unbiased telescoping-product `passAny` (`pass@k`), paired `compare` deltas, `stable`/`flaky` baseline stability, ICC(1,1) consistency, usage/cost/wall-time deltas, constant-schema `trials == 1` `null` reasons and single-trial terminal notice, unchanged exit codes and pure-Go implementation.
- [Usage and cost](./usage.md): zero, missing and unknown cost, totals and estimate labels across events, overflow, the incomplete-usage warning, gaps listed in `missing`, usage from the built-in adapters' own output and saved usage that `show` refuses or still opens.
- [Run a case on Claude Code](./claude-code.md): the built-in `claude-code` adapter, trial homes, sign-in links and status, personal settings off, the environment allowlist, a simultaneous refresh and a different reported model. Uses `verify.sh claude` and the fake model service.
- [Report every Claude Code caller message](./claude-code-caller-messages.md): chronological caller `message` events (`final: false`/`true`) from Claude Code's stream, multi-block joining, filtering of non-text/`<synthetic>`/whitespace/delegated records, strict `message.content` decoding, final-answer reconciliation and failure/stop/cut-off handling.
- [See every tool request on Claude Code](./claude-code-tool-requests.md): `claude-code` tool `request`, `result`, and `refusal` events (never erased by later empty `permission_denials`), `adapter check claude-code` passing for every tool Claude Code has with sandbox on, negative checks and hidden/delegated requests, `background-agents` blind spots withholding `coverage`, `Skill` success vs refusal, `translate` matching `run`, and MCP tools matching by their own name.
- [Block a Claude Code trial whose sandbox or read protection fails](./claude-code-launch-check.md): the launch check before each Claude Code trial, each part failing alone, file tools without a shell, the denied paths in the preview, private files a case can't use, a sandbox that can't start, the work a trial can still do, and the denied paths saved with the trial.
- [Run a case on Pi](./pi.md): preview, sign-in, provider and model, usage, trial isolation, concurrent refresh and operation without Claude Code.
- [Run a case on Codex CLI](./codex-cli.md): the built-in `codex-cli` adapter, its own `CODEX_HOME` with only a sign-in link, personal configuration and login shells off, a simultaneous refresh, the sign-in in the preview, which targets the tools summary says get a shell, and a machine without Claude Code. Uses `verify.sh codex` and the fake model service.
- [Go CI coverage](./go-ci.md): local selection and nightly reporting controls, the CLI setup timeout and offline sign-in refresh. Hosted job sets, timings and notifications require Actions evidence.
- [Local pre-handoff check task](./local-check.md): `mise run check`, offline execution without network or sign-in, `tools/ci/lint.sh`, `golangci-lint run ./...`, freshly built `-race` binaries and focused race tests, opposite-outcome controls (`tools/ci/check-controls.sh`) and harness-agnostic documentation in `AGENTS.md` and `CONTRIBUTING.md`.
- [Static test-boundary and strict-decoding invariants](./static-invariants.md): `tools/ci/invariants`, wiring in `tools/ci/lint.sh`, `.githooks/pre-push` and `.github/workflows/go.yml`, negative-control self-tests (`tools/ci/invariants-controls.sh`), documented strict-JSON allowlist and zero false positives on the codebase.
- [Deterministic CI linters and hygiene checks](./ci-linters.md): local `actionlint`, `zizmor`, `no-secrets`, `shellcheck`, `private-paths`, `hygiene-controls`, `gitleaks`, `markdownlint`, `lychee` and harness-agnostic review doc hygiene. Hosted PR and `main` workflow execution requires Actions evidence.
- [Case files, setup scripts and file checks](./case-files.md): `files`, `destinations`, `setup`, the setup scripts in the preview, `file_exists`, `regex` on a file and the strict case rules.
- [Multi-suite plans, defaults, filters and multiple trials](./multi-suite-plan.md): multiple suites and targets, preview pairings, `defaults` and target replacement, `trials` overrides, short model names, `--case` and `--target` filters, `SUITE:ID` identity with plan-relative paths, and per-trial findings.
- [Run existing plugin-evals cases unedited](./plugin-evals.md): reading `case.yaml`, `prompt.md` and `graders/*.md` at schema `1.1`, merge rules and check collisions, `SUITE:NAME` identity, `runs`/`max_turns`/`timeout_seconds`/setup defaults, strict YAML (duplicate keys, unsafe tags, cycles, alias bounds, `pass_threshold`, literal U+FFFF), rejected `baseline`/`mock_calls`/`mocks`, `weight` and `arm`, pinned model disclosure, and blockers for unapplied fields.
- [Stage exactly the listed skill files](./skills.md): `defaults.skills` and `targets.<name>.skills`, `SKILL.md` always staged with exact `"files"` allowlist (no folders or patterns), unlisted-files blocker until listed or `[]`, preview fingerprint, optional `"sha256"` pin and pre-launch read-back verification, uncommitted Git edits, `claude-code`/`pi`/`codex-cli` staged-only skill loading and prompt-invoked `invokedSkills`, `--skill` filtering, and `plugin-evals` `plugins` preview/blocking without loading plugins.
- [JavaScript regular expression checks and limits](./regex.md): `pattern`, `flags` (`i`, `m`, `s`, `g`; no `u`), `match` (`contains`, `not_contains`, `count:N`), UTF-16 code units, lookaround, multiline, escaped input, astral characters, the 10-second total budget across searches, the 10,000,000 backtracking limit, and invalid-pattern/flag rejection.
- [Tool checks, trace regex and evidence-gated coverage](./tool-and-trace-checks.md): `tool_used`, `tool_order`, `regex` on `trace`, every row of the pass/fail capability table, EvalSpan-computed `coverage`, refused requests reported separately as enforcement that worked, `result: "succeeded"` and before-after result ordering, cut-off runs without `end`, and `input_match` on compact unescaped JSON and partial inputs.
- [Name the agent a check is about](./actor-checks.md): plan `agents` (`definition`, `allow`, optional `sha256` pin and pre-launch fingerprint verification), `actor` validation and file/trace rejection, caller vs delegated attribution and refused verifier requests, counting multiple copies together while reporting which copy made each request, non-running agent absence guards, isolating removed result or agent links, `delegation`/`agents` capability gating and default no-`actor` behavior, `--agent` filtering on `preview` and `run`, and lifting `plugin-evals` plugin blocks with a listed plugin agent.
- [Results summarized by category with honest counts](./category-summary.md): `category` defaults and author-only `authorization`/`efficiency`, check `weight` and authorization guard, honest counts (`planned`, `completed`, `passed`, `failed`, `errored`, `ungraded`, `set-aside`, `missing`), separate grader/adapter/setup errors, wrong-model set-aside vs `model not reported`, activation precision/recall/F1/false-trigger rate with separate inconclusive counts, per-suite category and activation breakdowns (`evaluations[].suites`), pre-#276 compatibility and tamper validation, usage/cost reporting and full exit-code table.

Not built yet, so not mapped: `resume`, `stop`, `delete`, `regrade`, the Codex CLI sandbox and launch check, fakes, the dashboard and the companion skill (see docs/first-release-spec.md). Add a file here when one ships.
