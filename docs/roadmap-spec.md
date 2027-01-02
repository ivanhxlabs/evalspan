# EvalSpan roadmap: v0.2, v0.3 and v1.0

These are **conditional designs**, not shipped commands, dates or commitments. Version names preserve the proposed sequence and [glossary](../GLOSSARY.md) vocabulary. The [developer preview proposal](first-release-spec.md#developer-preview-proposal) comes before [full v0.1](first-release-spec.md). Its smaller scope doesn't remove full v0.1 requirements such as `command` checks, reliability and uncertainty, tags, activation metrics or passive context files.

## When to invest

[#334](https://github.com/ivanhxlabs/evalspan/issues/334) established a reason to keep a narrow CLI for one maintainer. [ADR 0015](adr/0015-narrow-runner.md) records the alternatives and when to reconsider them. The [prior research](research/plugin-evals-replacement.md) and [original map](https://github.com/ivanhxlabs/evalspan/issues/3) explain the larger designs below; they don't establish demand.

Before expanding, bring measured independent use back to [#330](https://github.com/ivanhxlabs/evalspan/issues/330) for a maintainer decision. The [optional pilot (#342)](https://github.com/ivanhxlabs/evalspan/issues/342) proposes at least three independent maintainers completing the workflow and two voluntarily returning after another real edit. Report denominators, assistance, changed decisions, counterexamples and missing follow-up. An assisted demo isn't repeat use. This is neither market proof nor a new v0.1 release gate.

Even with repeat use, fund only work that addresses an observed problem:

| Candidate investment | Evidence to bring to the decision |
| --- | --- |
| Dashboard | Time and failed attempts to find and explain the same finding through the CLI and JSON. Would a side-by-side view fix the observed difficulty? |
| Advanced analysis and calibration | Recurring misdiagnoses or disagreements with human grades, and how often better evidence would change a decision. |
| Capture and orchestration | Repeated manual steps, time spent and mistakes across edits that simpler cases or CLI guidance didn't resolve. |
| Platform, unattended CI and exports | Count workflows blocked by isolation, execution scale or interoperability. Identify the missing protection or destination and prove a safe route first. |

If the evidence is weak, simplify onboarding, narrow to personal use, revisit adaptation or stop. Keep the designs and open work discoverable: [v0.2 #239](https://github.com/ivanhxlabs/evalspan/issues/239), [v0.3 #281](https://github.com/ivanhxlabs/evalspan/issues/281) and [v1.0 #240](https://github.com/ivanhxlabs/evalspan/issues/240). Deferral isn't completion.

## Non-negotiable invariants across all releases

- **Single native Go executable** for core local usage, with no mandatory Python, Node, Docker or database.
- **Local-first forever:** no EvalSpan account, hosted dashboard or telemetry.
- **EvalSpan owns its runner and grading:** no wrapping or copying Promptfoo, DeepEval, Inspect AI, Caliper, Coder Eval or MLflow.
- **EvalSpan never reads credentials or runs a credential-injecting gateway.** Personal subscription runs always require an interactive confirmation at a terminal.
- **Epistemic honesty:** silence counts as absence only with `coverage`; unknowns are explicit `null` with reasons; EvalSpan reports evidence and uncertainty, never rankings or "adopt/hold" advice.

---

## v0.2: Capture, diagnose and calibrate

If justified by [measured use](#when-to-invest), v0.2 would add calibrated judges, structured error analysis and case conversion to the CLI.

### Calibrating judges from saved human reviews

`evalspan judge calibrate BATCH... --check NAME --to FILE` turns human grades saved through `review` into a measured, version-controlled calibration artifact.

- **Three-way train / dev / test split:** EvalSpan partitions saved human reviews for that check into **few-shot `train` examples** (drawn only from reviews that carry a written `--reason`), a **`dev` set** for iterating on check criteria and inspecting disagreements, and a strictly untouched **held-out `test` set** (using reviewed grades with or without a reason) reserved for final accuracy measurement. Judge accuracy is measured strictly on the held-out `test` split, never on examples pasted into the prompt or iterated against in `dev`.
- **Metrics, uncertainty and disagreements:** reports true-positive rate (percentage of real failures the judge catches), true-negative rate (percentage of real passes the judge clears), false-positive/false-negative counts and Cohen's $\kappa$ — never raw agreement alone — together with small-sample uncertainty intervals and a disagreement view pairing each false positive and false negative's human grade and `--reason` beside the judge's votes and rationales. When held-out `test` labels exist on a batch and are non-degenerate (`TPR + TNR > 1` with sufficient sample size), `show` and `compare` also report bias-corrected pass rates and intervals alongside raw judge counts (otherwise reporting `null` with a plain-language reason).
- **Explicit, Git-pinned calibration file:** `judge calibrate` writes a scrubbed JSON file containing the chosen few-shot examples, the measured held-out `test` TPR/TNR/$\kappa$ and sample sizes, the judge model/settings tested and a content fingerprint. The maintainer commits this file and pins it on a `judge` or check in the plan. EvalSpan never silently pulls unpinned reviews from `~/.evalspan` into future runs, so comparisons stay reproducible across machines.
- **Grade labels:** grades from a judge pinned to a matching calibration file carry `calibrated` with the measured holdout TPR/TNR and sample size; grades without a matching calibration file remain marked `uncalibrated`.
- **Confirmation:** running the judge against the `dev` or `test` splits launches judge votes and therefore follows the same preview and terminal confirmation rules as `run` and `regrade`.

### Capturing real failures as draft regression cases

`evalspan capture SOURCE --to FILE` turns a real failed Claude Code, Pi or Codex CLI session log on disk into a self-contained draft native case.

- **Always a draft:** `capture` writes a new file (refusing to overwrite an existing one) containing the extracted `prompt`, optional sanitized `history` (saved conversation), minimal workspace inputs/diff and suggested draft checks. It never edits an existing suite and never launches a trial.
- **Scrubbed by default:** all captured prompts, history turns and suggested patterns pass through EvalSpan's secret scrubber, leaving visible labels where secrets were removed so the maintainer inspects and approves the case before committing it.
- **Unsupported parts named:** if the source session contains parts the saved conversation format cannot hold (such as images or unlinked background turns), `capture` names them plainly instead of silently dropping them.

### Error-analysis annotations

`evalspan annotate FINDING_ID --tag LABEL [--note TEXT]` and `evalspan annotate list BATCH` support rapid human open and axial coding over saved findings.

- **Private storage boundary:** raw annotations live inside `~/.evalspan/batches/<id>/` beside `review` grades (`0600`, never inside Git), so un-scrubbed local notes and batch IDs never leak into a repository.
- **Grouping, queues and summaries:** maintainers can map open notes into axial failure categories, assign severity weights, filter `show` for unlabeled or disputed findings to speed CLI error analysis, and print frequency $\times$ severity tables. Only scrubbed taxonomy summaries (never raw transcripts or un-scrubbed notes) leave the batch folder via export or handoff.

### Causal stage funnels and zero-cost trace-health warnings

Computed deterministically from EvalSpan's saved 9-event stream and workspace diff, with zero extra model calls:

- **Causal stage funnels (`show` and `compare`):** group each trial's checks into ordered stages (`Setup/Sandbox → Activation → Policy/Authorization → Process/Adherence → Outcome/Correctness`) so `compare` shows *which* stage regressed or uncensored downstream passes, rather than only flat pass/fail totals.
- **Advisory trace-health warnings:**
  - **Loop / thrashing warning:** sliding-window Shannon entropy over tool-call sequences flags repetitive meltdown loops.
  - **Out-of-scope file edit warning:** flags unexpected file edits or deletions outside a case's optional `expectedScope` globs.
  - **Compute anomaly warning:** flags trials whose token or turn count exceeds a configurable multiple (default $3\times$) of the evaluation median.
  - **Multi-agent coordination warnings:** uses EvalSpan's `actor` attribution to flag repeated identical delegations, ignored sub-agent results or caller actions duplicating delegated work.
- **Never alters pass/fail:** trace-health warnings are advisory diagnostics in `show`, `compare`, the dashboard and companion handoffs. They never fail a check unless the case explicitly defines a check for them.

### Companion diagnosis handoff

`evalspan handoff ID [--against OTHER_ID]` generates a compact, scrubbed, token-budgeted diagnosis bundle (Markdown or `--json 1`) for the Companion skill.

- Combines the causal stage funnel, top error-analysis failure clusters (if annotated), stable regressions separated from baseline flakes, trace-health warnings, judge calibration status and exact finding IDs for targeted `show` lookups.
- Lets a coding agent understand what regressed in one read instead of paginating large raw JSON result sets, while still keeping the Companion read-only (never confirming runs, deleting batches or silently editing skills).

### Single-step decision probes

Cases may set `"mode": "single-step"` for fast, low-cost activation, tool-selection and refusal sweeps across dozens or hundreds of prompts.

- **Execution:** where a harness adapter streams events live, EvalSpan stops the harness process as soon as the caller emits its first tool request or first text reply.
- **Epistemic honesty in `preview`:** on any harness where the adapter cannot stop before tool execution, `preview` marks `single-step` unsupported rather than silently running full turns. Any check requiring post-execution results or workspace changes (`result: succeeded`, `file_exists`, `command`, `regex` on files) is marked unsupported on a `single-step` case.

### Converting plugin-evals cases

Deferred from v0.1 (`#136`). `evalspan convert SOURCE... --to FILE` writes one native JSON suite offline from `case.yaml`, `prompt.md` and `graders/*.md` without modifying originals:

- Refuses to overwrite an existing output file (exit 5); leaves setup scripts and input folders in place (refusing an output path outside their containing folder); writes saved conversations beside the suite.
- Writes out effective merged values and `plugin-evals` defaults (`runs: 3`, `max_turns: 10`, `timeout_seconds: 300`).
- Reads every written case back and compares it against the source before keeping it; names any case that cannot be converted with its reason while writing the rest (exit 3; exit 0 if all converted; exit 2 for invalid source).
- Prints what belongs in the plan (selected plugins with skills/agents, pinned models) and maps each old case name to its new `SUITE:ID`, noting that results before and after conversion are not paired in comparisons.

---

## v0.3: Local web workbench

Deferred from v0.1 (`#161`, `#164`) and sequenced after v0.2 so the web UI is built once against stabilized v0.2 CLI/JSON schemas (`annotate`, `judge calibrate`, stage funnels, trace-health warnings and per-tag statistics).

- **Local-only security boundary:** `evalspan dashboard` runs in the foreground until Ctrl-C, listens only on loopback, validates the `Host` header, requires a random token in its URL, and enforces origin and token checks on write requests. Evidence renders as untrusted text with no external scripts, styles or fonts.
- **Four pages matching the CLI:** **History**, **Evaluation**, **Finding** and **Compare** — updated on reload, matching CLI JSON and showing the exact matching CLI command on every page. Displays v0.1 statistics, reliability and per-tag breakdowns, and v0.2 stage funnels, trace-health warnings, judge calibration badges and error-analysis tags.
- **Low-friction human review and annotation:** the Finding and Compare pages support fast keyboard-driven `review` (pass/fail with optional `--reason`), `annotate` (open notes and axial tags) and side-by-side judge-vs-human disagreement inspection, writing only to the maintainer's private batch files (`0600`) inside `~/.evalspan/batches/` through the exact same storage rules as the CLI.
- **No quota-spending or destructive actions in the browser:** the dashboard can never launch trials, launch judges, regrade, calibrate or delete evaluations or batches. All work that spends quota or removes saved results remains strictly terminal-confirmed CLI commands.

---

## v1.0: Isolated scale, CI gating and open exports

The v1.0 proposal covers optional container/microVM isolation, unattended CI execution for non-subscription targets and vendor-neutral trace interoperability.

### Opt-in container or microVM isolation backend

Host-OS execution remains the zero-dependency default. Plans or CLI flags may select `--sandbox container` (backed by an installed OCI container or microVM runtime such as Docker, Podman or OrbStack).

- **What it solves:** gives Pi a real filesystem and network sandbox; eliminates the denied-path eval-awareness disclosure because protected files, suites, original skills and `overlay` files are simply never mounted inside the container; stabilizes CPU and memory limits across runs; and isolates post-trial `command` checks cleanly.
- **Credential and network boundary:** EvalSpan still never reads credentials or runs a credential-injecting model gateway. Container execution supports file-backed sign-ins (Linux `.claude`, Codex `auth.json`, Pi `auth.json`), API keys and local models, while macOS Keychain subscription runs remain on host-OS mode. All container egress routes through a minimal host-side allowlist proxy that permits *only* the target harness's model-provider endpoints and blocks all other internet traffic.
- **Launch check:** runs the same effect-based launch check inside the container (marker, outside-workspace write failure, non-provider listener blocked, declared fakes active, unmounted protected paths unreachable).

### Opt-in unattended CI mode

`evalspan run PLAN --non-interactive` and `evalspan compare BASE CANDIDATE --change KIND --fail-on-regression` enable automated regression gates on pull requests without weakening subscription safety.

- **Fail-closed billing enforcement:** `--non-interactive` refuses execution (exit 5) unless **every** selected target's adapter positively confirms API-key or local-model billing (via `describe` or sign-in status) *and* the plan sets explicit hard `attempts`, `judgeAttempts` and `activeSeconds` limits. Any confirmed subscription or `"billing type not reported"` target is always refused without an interactive human at a terminal.
- **Flake-resistant regression gating:** default `run` and `compare` exit codes remain unchanged. Passing `--fail-on-regression` exits `1` only when `compare` detects a statistically separated regression (such as a `stable` baseline case regressing or non-overlapping credible intervals), preventing baseline flakes from causing spurious CI failures.

### Open-format trace export

`evalspan export ID --format otel` converts EvalSpan's saved 9-event stream into OpenTelemetry GenAI semantic-convention spans (`gen_ai` / `invoke_agent` / `execute_tool`), enabling inspection in standard trace viewers (such as Arize Phoenix, Langfuse, Laminar or trace differs).

- **Scrubbed by default:** passes through the same secret scrubber as Markdown reports (failing safely if scrubbing fails).
- **Deferred formats:** portable benchmark/RL-environment manifests (Harbor/`verifiers`) and Behavior Specs (`agentbehavior.dev`) imports are deferred beyond v1.0 until community schemas stabilize.

---

## Testing and acceptance

Every v0.2, v0.3 and v1.0 feature follows the same testing discipline as [first-release-spec.md](first-release-spec.md#testing-decisions): one black-box seam (the built `evalspan` executable), invented offline fixtures, positive and negative controls, effect-based checks, and explicit maintainer approval before any live harness run.
