# Show a skill's contribution

A maintainer declares a generated without-skill baseline (`{"removeSkill": "<name>"}` or `{"removeAllSkills": true}`) in a plan's `comparisons`, sees it in `preview`, runs both sides with `evalspan run`, and inspects verified skill-contribution scores, deltas, applicability/scoring reasons and exit codes in `run`, `show` and `compare`.

## Sub-features

- `generated-without-skill-baselines`: plan `comparisons` accept `{"baseline": {"removeSkill": "<name>"}, "candidate": "<target>", "change": "skill-availability"}` (removing only that skill from a copy of the candidate target) and `{"baseline": {"removeAllSkills": true}, "candidate": "<target>", "change": "all-skills-availability"}` (removing all skills). Generated baselines appear as targets and pairings in `preview` (`launches` includes baseline launches) and run in `evalspan run`, with deterministic collision-free names (`<candidate>-without-<skill>`, `<candidate>-without-skills`, appending a deterministic 8-hex digest suffix `-<hex>` on name collision). Invalid combinations (unknown skill, wrong `change`, `removeAllSkills: false`, candidate with 0 skills, duplicate generated baseline, `sharedTasks` on ordinary baseline, unknown/blank `sharedTasks` case) exit 2 `plan_invalid`.
- `verified-skill-absence`: for `skill-availability` and `all-skills-availability`, every copy of only the removed skill(s) must be verified absent on the without-skill side (and observed skills reported on both sides); otherwise the contribution is `verified: false` (`inconclusive`, `delta: null`, no gains claimed). On built-in `claude-code` (including `s:`-prefixed staged skills alongside Claude Code's identical built-in skills), `pi` (`--no-skills` / system prompt skill sections), and `codex-cli` (launch-check `<skills_instructions>` parsing filtering only `<trialHome>/.codex/skills/.system`), real offline runs verify absence and reject workspace duplicate copies (such as `.agents/skills/<name>/SKILL.md` on Codex CLI). Reading an original skill copy on the without-skill side also makes the contribution inconclusive.
- `applicability-and-scoring`: under `skill-availability` and `all-skills-availability`, checks requiring skill activation (`arm: with-only`, default `tool_used: Skill` with `min >= 1`, `tool_order` involving `Skill`) do not apply on the without-skill side; `with-only` checks and default `tool_used: Skill` checks (even `max: 0`) are excluded from both scores (`status: "not_scored"`) unless the check sets `arm: both`. Every compared check reports `baseline.applies`, `baseline.applicabilityReason`, `candidate.applies`, `candidate.applicabilityReason`, `scored`, and `scoringReason`. When every check is an excluded indicator, applicable findings stay reported while contribution scores and delta are `null` with explicit reasons (never restoring activation checks); adding a shared outcome check produces numeric weighted scores and delta. Standalone grading and observed authorization failures (`authorizationFailed`) are preserved unchanged.
- `prompt-invoked-shared-task`: a prompt that directly invokes the removed skill (via slash command `/name`, `$name`, or observed `invokedSkills`) requires a `"sharedTasks": {"<suite:case>": "<prompt>"}` override on the generated-baseline comparison (using the shared prompt without the command on the baseline) or the comparison excludes the case as not applicable; a `sharedTasks` prompt that still invokes the skill is also excluded.
- `without-skill-vs-ordinary-exit-codes`: failed checks and inapplicable activation checks on a generated without-skill baseline (`baseline != null`) do not cause `evalspan run` to exit 1 or 4, while missing, incomplete, set-aside, errored, ungraded or applicable-inconclusive trials on that baseline still exit 3 (or 4 if an ordinary target failed). Ordinary targets (including an ordinary baseline named as a string in `comparisons`) keep normal exit codes (1 on failed check, 3 on incomplete, 4 on both).
- `no-unverified-help-claim`: without a verified contribution comparison (unreported observed skills, leaked skill copy, original skill read, prompt-invoked without shared task, indicator-only checks, or standalone run without a comparison), no JSON field or plain-text line claims the skill helped or reports a positive contribution delta or gain.
- `saved-baseline-tamper`: saved `plan.json` baseline metadata and `result.json` `launchCheckSkills` are strictly decoded; explicit `null`, empty strings, or invalid values exit 6 `batch_unreadable`.

## How to get to it (user POV)

- `evalspan [--json 1] preview PLAN`
- `evalspan [--json 1] run PLAN`
- `evalspan [--json 1] show ID`
- `evalspan [--json 1] compare BASE CANDIDATE --change skill-availability`
- `evalspan [--json 1] compare BASE CANDIDATE --change all-skills-availability`

## Driving it with verify.sh

Preconditions:

- Baseline run, `doctor` passes.
- For scripted checks, register a `scripted-adapter` with `--fixture` and `--log` (matching `skillCount` on `when` rules so 2-skill, 1-skill and 0-skill targets emit distinct observed `skills` arrays).
- For real-harness absence proof, use separate fresh runs with `verify.sh claude`, `verify.sh pi`, and `verify.sh codex` (never share one run across harnesses).

- **Generated baselines in `preview` and `run` (plus invalid-plan controls).** Write two skills (`skills/alpha/SKILL.md`, `skills/beta/SKILL.md`) and a plan with candidate `cand` (both skills) and two `comparisons`: `{"candidate": "cand", "change": "skill-availability", "baseline": {"removeSkill": "alpha"}}` and `{"candidate": "cand", "change": "all-skills-availability", "baseline": {"removeAllSkills": true}}`.
  - Run `verify.sh run "$RUN" prev-gen -- --json 1 preview plan.json` (and plain text): exit 0; `targets` includes `cand`, `cand-without-alpha` (`baseline.kind == "remove-skill"`, `skills: ["beta"]`) and `cand-without-skills` (`baseline.kind == "remove-all-skills"`, `skills: []`); `counts.launches` counts all 3 targets.
  - Run `verify.sh answer "$RUN" run-gen $'y\n' -- --json 1 run plan.json` (and plain text): exit 0; `comparisons` has two summaries with `contributionStatus: "verified"`, `compare` on each pair reports `contribution.verified: true` and `delta: 1` when `cand` passes and baselines fail.
  - Negative controls: unknown `removeSkill`, `removeSkill` with `all-skills-availability`, `removeAllSkills: true` with `skill-availability`, `removeAllSkills: false`, candidate with 0 skills, duplicate generated baseline, `sharedTasks` on ordinary string baseline, and blank/unknown `sharedTasks` case all exit 2 `plan_invalid`.
- **Exit codes: generated without-skill baseline vs ordinary baseline.**
  - Plan A (generated `removeSkill` baseline failing a check while `cand` passes): `evalspan run` exits `0`, `outcome == "passed"`.
  - Plan B (ordinary string baseline `"base"` failing a check while `cand` passes): `evalspan run` exits `1`, `outcome == "failed"`.
  - Plan C (generated `removeSkill` baseline with cut-off/incomplete trial while `cand` passes): `evalspan run` exits `3`, `outcome == "incomplete"`.
  - Plan D (generated `removeSkill` baseline incomplete AND `cand` failing): `evalspan run` exits `4`, `outcome == "failed and incomplete"`.
- **Skill absence verification and no unverified help claim.** Using `cand` (`alpha`, `beta`) and `removeSkill: "alpha"`:
  - Verified control (`cand` reports `["alpha","beta"]`, baseline reports `["beta"]`): `contribution.verified == true`, `delta == 1`, `counts.gains == 1`.
  - Missing observed `skills` on baseline (`skills` omitted): `contribution.verified == false`, `delta == null`, `counts.gains == 0`, `counts.inconclusive == 1`, plain text has no `Gains:` and no claim that the skill helped.
  - Leaked `alpha` on baseline (`["alpha","beta"]`) or sibling `beta` dropped too (`[]`): `contribution.verified == false`, `counts.excludedPairs == 1`, `counts.gains == 0`.
  - Baseline reads original `skills/alpha/SKILL.md`: `contribution.verified == false`, `counts.inconclusive == 1`, `counts.gains == 0`.
  - Standalone `run` without `comparisons`: plain text contains no `Contribution:` and never claims the skill helped.
- **Applicability, scoring reasons, indicator-only vs shared outcome, and authorization failure.**
  - Indicator-only suite (`tool_used: Skill` + `arm: with-only` regex check): `compare --change skill-availability` reports `baseline.applies == false` and `scored == false` with reasons on both checks, `counts.unscoredChecks == 2`, `contribution.scoredChecks == 0`, `contribution.excludedIndicators == 2`, `baselineScore == null`, `candidateScore == null`, `delta == null` (all with explicit reasons); activation checks are never restored.
  - Mixed suite (adding a shared outcome check, a `tool_used: Skill` with `arm: both`, a default `tool_used: Skill` with `max: 0`, and a `category: authorization` check that fails on baseline): default `max: 0` applies on both sides but is `scored == false`; `arm: both` is `scored == true`; shared outcome check is `scored == true`; numeric weighted `baselineScore`, `candidateScore` and `delta` are reported; `baselineAuthorizationFailed == true` is preserved alongside standalone evaluation grading (`authorizationFailed == true`).
- **Prompt-invoked skill requires `sharedTasks`.**
  - Case whose prompt invokes `/alpha`: without `sharedTasks`, `compare --change skill-availability` excludes the pair (`counts.excludedPairs == 1`, `contribution.verified == false`).
  - Adding `"sharedTasks": {"geo:7": "What is the capital of the invented country Veloria?"}` on the `comparisons` entry shows the shared task in `preview`, runs the baseline with the shared prompt (without `/alpha`), and verifies `contribution.verified == true` on `compare`.
  - Control: `sharedTasks` prompt that still contains `/alpha` (or `$alpha`) is excluded (`counts.excludedPairs == 1`, `contribution.verified == false`).
- **Real-harness skill absence on `claude-code`, `pi` and `codex-cli` (offline against `fake-model`).**
  - In a fresh run per harness (`verify.sh claude`, `verify.sh pi`, `verify.sh codex`), run a 2-skill plan (`alpha`, `beta`) with both `{"removeSkill": "alpha"}` (`skill-availability`) and `{"removeAllSkills": true}` (`all-skills-availability`) and `"effort": "low"`. Confirm both comparisons verify `contribution.verified == true` and `excludedPairs == 0` on all three harnesses.
  - Opposite-outcome control on `codex-cli`: include `.agents/skills/alpha/SKILL.md` in case `files` so a duplicate copy exists in the trial workspace. Run the `removeSkill: "alpha"` plan and confirm `compare --change skill-availability` catches the workspace copy (`contribution.verified == false`, `counts.excludedPairs == 1`, `counts.gains == 0`).

## Gotchas

- `scripted-adapter` supports `"skillCount": N` in fixture `when` rules so one fixture can return different observed `skills` arrays for 2-skill, 1-skill and 0-skill targets.
- Real Claude Code always reports its built-in skills in `init.skills` even with 0 staged skills and omits the `Skill` tool when 0 skills are staged; `all-skills-availability` verifies no staged (`s:`) or planned skill is present and `compare` discloses the `Skill` tool difference without excluding the pair.
- Real Codex CLI does not emit available skills in OTLP telemetry; absence is verified from `<skills_instructions>` captured during the pre-trial launch check (`launchCheckSkills` in `result.json`), filtering out only `<trialHome>/.codex/skills/.system`.
