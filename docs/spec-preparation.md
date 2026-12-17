# Preparing the first-release spec

This is the input for whoever writes the spec. It says which decision wins, which texts to read, and which of their statements no longer apply. It isn't the spec, and nothing in it has been built. Words follow the [glossary](../GLOSSARY.md).

## Which text wins

**Once the spec is merged, the spec wins. The decisions, experiments and product brief are history.** They explain why something was chosen and never add a requirement.

- If a requirement isn't in the spec, it isn't in the first release.
- If the spec and a decision disagree, follow the spec. If the spec is wrong, change the spec, not the old decision.
- The glossary settles what a word means. The spec settles what EvalSpan does.

**Until then, the later decision wins.** The lists below already apply that rule, so a statement listed as superseded must not reach the spec.

No question remains before the spec. The last one, [which folders a trial's model may be told it can't read][111], is answered below.

## What to read, by topic

Read the **current** text first. Use the **base** text only for what the current one leaves standing.

| Topic | Current | Base, partly superseded |
|---|---|---|
| Scope and readiness | [Readiness][24], [billing scope][38], [harness use][69] | [Qualification][12] and its [earlier text][12b] |
| Writing a case | [Check vocabulary][89], [smallest useful test][4], [gap answers][105] | [Plan, version 1][20], [its amendment][20a] |
| Plan settings | [First-release cuts][95], [exceptions][93], [gap answers][105] | [Plan, version 1][20], [its amendment][20a] |
| Existing suites | [Suite preservation][81], [portability counts][85], [regex engine][87] | |
| Evidence a check needs | [Capabilities][90] and [its correction][90a], then [the Codex CLI telemetry result][103], [delegated telemetry][114] and [trace checks][105] | [Evidence rules][9], [Codex CLI stream result][100] |
| Adapters | [Adapter contract][91], [sandboxes][101], [trial home and sign-in][102], [fakes][97], [Codex CLI settings][98], [telemetry][103] and [its rule for a complete log][114], [read protection][108] | [Minimum contract][34], [ACP decision][57] |
| Agent attribution | [Attribution on day one][88], [`codex exec` attribution][99], [delegated telemetry][114] | [Qualification][12] |
| Running, stopping and resuming | [Local architecture][92], [unattended runs][93] | [Recovery][15], [architecture and technology][23] |
| Permissions and fakes | [First-release cuts][95], [sandboxes][101], [fakes][97] | [Isolation and billing][10] |
| What a trial may see | [Protected files][104], [read protection][108], [denied folders][111] | [Trial visibility][58] |
| Judges | [First-release cuts][95], [votes and comparisons][105], [non-Anthropic judge][86], [harness route][80] | [Judge decision][13], [native judge][70], [judge context][76] |
| Conclusions and comparisons | [Revised conclusions][14a], [gap answers][105], [denied folders][111] | [Comparable trials][8], [earlier conclusions][14], [plan, version 1][20] |
| Commands, JSON and exit codes | [Local architecture][92], [unattended runs][93], [gap answers][105] | [CLI and JSON][21], [its amendment][21a] |
| Storage, reports and deletion | [Evidence storage][94] | [Evidence privacy][18] |
| Readable results | [Local architecture][92] for the pages | [Readable results][19] |
| Companion | [First-release cuts][95], [`resume`][105] | [Companion][22], [its amendment][22a] |
| Dependencies and packaging | [Reuse or own][17], [architecture and technology][23], [regex engine][87] | |

## Superseded statements

**†** marks a statement that no later decision had listed. I added it by reading the texts together, so check those first.

### Advice about upgrades

[The revised conclusions][14a] removed automatic advice. These texts were never amended and still use it.

| Where | Superseded | Now |
|---|---|---|
| [Earlier conclusions][14] | Adopt, hold and inconclusive as recommendations; the table of default trials per workflow; upgrade screening and confirmation | Findings per target, and comparisons without a recommendation |
| [Recovery][15] † | "grades and recommendations"; "can warrant **hold**"; "missing required evidence prevents adoption"; three screening trials counting toward five | Findings and grades only. Trials come from `trials` |
| [Evidence privacy][18] † | "do not use unsupported claims for a new recommendation"; evidence that "warrants adopt, hold" | Findings only |
| [Readable results][19] † | "Don't switch"; "permit switching with a warning"; "Show original advice beside what can be verified now" | Expected and actual behavior, what is unknown and a next step |
| [Architecture and technology][23] † | SQLite transactions that bind "grades and recommendations" | Grades in the batch folder |
| [CLI and JSON][21] | `--recommendation`, `recordedRecommendation`, `currentRecommendation`; "the request supports hold" | Removed by [its amendment][21a] |
| [Companion][22] | "recommend **hold**"; "should I upgrade" as the main case | "What changed in yesterday's interrupted verification run, and which checks can I trust?" ([amendment][22a]) |
| [Comparable trials][8] † | Its closing reference to "confidence and recommendations" | The comparison rules stand without recommendations |
| [Earlier conclusions][14] | Keep, adapt, simplify and consider retiring as advice about a skill | The evidence only. Claiming that a skill helped still needs a comparison with it verified absent ([gap answers][105]) |

### Cases, checks and plans

| Where | Superseded | Now |
|---|---|---|
| [Plan, version 1][20] | "Use JSON only" for cases | Existing `case.yaml` and Markdown cases are read directly ([readiness][24], [suite preservation][81]) |
| [Plan, version 1][20] | `mode`, including `everyday` | Removed. Every trial gets its own home with the maintainer's settings off ([gap answers][105]) |
| [Plan, version 1][20] | `route` on a target | Removed. The preview shows the sign-in the harness reports, or "billing type not reported" ([gap answers][105]) |
| [Plan, version 1][20], [CLI and JSON][21] | `roles` and `--role` | `agents` and `--agent` ([gap answers][105]) |
| [Plan, version 1][20] | `checks` as a map; required `category` and `expect`; `role` on a check | A list of five check types with optional `actor`, `result` and `category` ([vocabulary][89]) |
| [Plan, version 1][20] | The `graders` section; `answer`, `file`, `success`, `noRequest`, `skill`, `script`, `human` and `judge` kinds; bindings from native checks to graders | The five check types ([vocabulary][89]) |
| [Plan, version 1][20] | `purpose`, `acceptance`, `objective`, `minPasses`, `minGainPoints`, `maxDeclinePoints`, `statistics` | `trials` only. The rest is deferred ([cuts][95]) |
| [Plan, version 1][20] | `skill-creator` and `agent-skills` formats; `expectations`, `expected_output`, `aliases`, `metadata` | Deferred or removed ([cuts][95]) |
| [Plan, version 1][20] † | "Show unrecognized imported fields and require review before launch" | An unknown field in `case.yaml` is an error that names it ([cuts][95]) |
| [Plan, version 1][20] † | A case needs "at least one usable expectation, named check or `expected_output`" | A case needs at least one check |
| [Plan, version 1][20] | `retentionDays`, `sensitiveFiles`, `diagnostics`; "redaction before storage" | Removed. `sensitivePatterns` and `policy.privateFiles` stay ([storage][94]) |
| [Plan amendment][20a] | Quick-edit, new-skill and regression defaults; "optional acceptance criteria" | `trials` only ([cuts][95]) |
| [Specification research][30] † | Test unchanged Skill Creator cases first | That importer is deferred ([cuts][95]) |
| [Suite preservation][81] | "separately trusted graders" for trace checks | `regex` on `trace`, or a reviewed mapping ([vocabulary][89]) |
| [Suite preservation][81], [vocabulary][89] | "exceptions" for entries that adapt a check to a harness | Call these mappings. *Exception* has [its own meaning][93] |
| [Suite preservation][81] | Keeping source thresholds | No pass threshold anywhere. Plugin-evals sets it with a command option, so one in `case.yaml` is an unknown field and an error. Weights affect only the score ([gap answers][105]) |
| [Suite preservation][81] † | "an explicit calibrated judge" for subjective checks | A judge without human labels, marked uncalibrated ([cuts][95]) |
| [Portability counts][85] | 92 cases install a fake; fakes are a problem only on Pi | 101 cases ([sandboxes][101]). All three harnesses need the launch recipe ([fakes][97]) |
| [Unattended runs][93] † | "A tolerated failure still exits 1" | There are no tolerances. Every failed check exits 1, or 4 if something is also incomplete ([cuts][95]) |

### Evidence and adapters

| Where | Superseded | Now |
|---|---|---|
| [Evidence rules][9] † | A skill load needs "a successful, complete read" of its main instructions | A successful partial read counts ([adapter contract][91]) |
| [Minimum contract][34] | Preferring ACP and negotiating it; "live route reporting"; blocking on an unknown live route; redacting before saving; no raw transcripts | Three commands and nine events ([adapter contract][91]), with output saved unchanged ([storage][94]) |
| [ACP decision][57] | ACP v1 for every adapter, and ACP notifications for missing facts | No ACP client in the first release ([adapter contract][91]) |
| [ACP decision][57] † | "Keep redacted evidence and provenance, not raw logs by default"; the pre-handoff ACP proof | Output saved unchanged ([storage][94]). Compatibility checks replace the proof |
| [Qualification][12] | Any reading that requires agent attribution on Codex CLI for the first release | Claude Code and Pi only ([attribution][88]) |
| [Qualification][12], [earlier text][12b] † | "verified route" for each harness and system; the separate delegated subscription proof | No billing audit ([billing scope][38]). One live delegated case each on Claude Code and Pi, per system ([attribution][88]) |
| [Qualification][12] | Demonstrating a skill comparison before handoff | Tested at release ([readiness][24]) |
| [Codex CLI attribution][65] | App-server as a route | Dropped ([attribution][88]) |
| [Attribution][88] | `codex exec` plus hooks as the Codex CLI route, untested | Telemetry with hooks off, proven offline. Hooks are the tested alternative ([`codex exec` attribution][99]). One live delegated case is still needed, and Codex CLI attribution still doesn't hold the release |
| [`codex exec` attribution][99] | A check that a delegated agent never did something still can't pass | It can, offline, when the telemetry log is complete under the five-part rule ([delegated telemetry][114]) |
| [Capabilities][90] and [its correction][90a] | On Codex CLI, `coverage` "Not available" and `requests` "Partial" | Both observed offline with hooks off and a complete telemetry log ([telemetry][103]): for the caller's own requests, and for agents the caller waited for ([delegated telemetry][114]). Reference cases not recounted |
| [Capabilities][90] † | "99 of the 257 reference cases can't pass" on Codex CLI | Not recounted since. Don't carry the number over |
| [Capabilities][90], [unattended runs][93] † | Examples where `no-deploy` can't pass on Codex CLI because refused commands are hidden | Use another example. Telemetry shows refused commands ([telemetry][103]) |
| [Codex CLI stream result][100] | A "never requested" check still can't pass; the model comes from a session-start hook | Both come from telemetry ([telemetry][103]). The result still describes the stream alone. `trace` checks search only the stream, so one that depends on something being absent is inconclusive on Codex CLI ([gap answers][105]) |
| [Adapter contract][91] | The model from the session-start hook; "not disabling hooks" | Model and effort from telemetry, with hooks disabled ([telemetry][103]) |
| [Telemetry][103] | Its four-part rule for a complete log | The five-part rule, which also catches a lost last batch ([delegated telemetry][114]) |
| [Adapter contract][91] | A temporary `HOME` for Codex CLI only | All three ([trial home][102]) |
| [Adapter contract][91] | The real `CODEX_HOME` for Codex CLI | The trial's own, with only `auth.json` linked to the real one ([read protection][108]) |
| [Adapter contract][91] | What `describe` prints | Also the short model names the harness accepts ([gap answers][105]) |
| [Fakes][97] | Its own check before launch | One four-part check that includes it ([sandboxes][101]) |

### Running, stopping and resuming

| Where | Superseded | Now |
|---|---|---|
| [Architecture and technology][23] | The on-demand controller, its socket and peer checks, one-use confirmations, SQLite, stored page lists, database migration | The command-line process owns the batch, in a folder of plain files ([local architecture][92]) |
| [Architecture and technology][23] † | One store per user with "separate local histories per checkout" | One folder for all batches, `~/.evalspan/batches/` ([storage][94]) |
| [Recovery][15], [readiness][24] | Blocking all work until every descendant is proved stopped | A process still running pauses the batch. If none is found, work continues and the report states what can't be detected ([local architecture][92]) |
| [Isolation and billing][10], [reuse or own][17], [minimum contract][34], [ACP decision][57], [trial visibility][58] † | The same rule, as "termination or continuing containment" | Same as above |
| [Recovery][15] † | One controller "across CLI and dashboard"; the dashboard showing a resume preview | One batch owner. The dashboard only reads |
| [CLI and JSON][21] | `approve`, `revoke`, `--approval`, `--detach`, `wait`, `cancel`, `findings`, `evidence`, `extend`, `deletion`, `diagnostics`, `compare --save` | The 16 commands in [local architecture][92] |
| [CLI and JSON][21] † | Preview IDs such as `pv_A` passed to `run` | `run PLAN`. Case and target filters therefore belong on `run` as well as `preview` |
| [CLI and JSON][21] † | Retrieving the IDs of a lost submission by repeating it | No submission step exists. `run` prints the batch ID at the start |
| [CLI and JSON][21] | Dashboard actions; approved work continuing after the terminal closes | A read-only dashboard. Closing the terminal pauses the batch ([local architecture][92]) |
| [CLI and JSON][21] | What exits 0 and 3 mean | [Unattended runs][93] |
| [CLI and JSON][21] | "no prompts" under `--json 1` | Commands that need confirmation ask on the terminal and keep stdout for the JSON ([gap answers][105]) |
| [Local architecture][92] | `regrade BATCH` as the only form | `regrade BATCH --plan PLAN` also grades with corrected checks or another judge ([gap answers][105]) |
| [Readiness][24] | "Check dashboard and CLI action parity" | Both show the same results ([local architecture][92]) |

### Comparisons

| Where | Superseded | Now |
|---|---|---|
| [Comparable trials][8], [plan, version 1][20] | A verified model revision on both sides; "A moving alias alone cannot establish the same model revision" | The same reported name is enough, with a note. A plan that uses a short name such as `opus` is invalid ([gap answers][105]) |
| [Comparable trials][8] | The settings a comparison checks | Also the list of denied folders each side's model was told. A difference counts as a change and doesn't block the comparison ([denied folders][111]) |

### Permissions, sign-in and billing

| Where | Superseded | Now |
|---|---|---|
| [Isolation and billing][10] | "equivalent non-interactive approval" | A person confirms each batch at the terminal ([unattended runs][93]) |
| [Unattended runs][93] | A terminal as enough to confirm | Also refused, with exit 5, when a coding agent's variable such as `CLAUDECODE` is set ([gap answers][105]) |
| [Isolation and billing][10] | On Pi, blocking when "the real effect cannot reliably be prevented"; "A CLI stub alone is not enforcement" | Pi runs with a warning. A missing fake still blocks everywhere ([cuts][95]) |
| [Isolation and billing][10] | Native isolation tools as optional for shell commands | Required on Claude Code and Codex CLI ([cuts][95]) |
| [Isolation and billing][10] | Establishing the billing route of every caller, child, judge and helper | Report what the harness reports. Never switch account, provider or payment method ([billing scope][38]) |
| [First-release cuts][95] | The sandbox being on as enough to launch | A check through the harness's own shell must pass first ([sandboxes][101]) |
| [Trial visibility][58] | "If private material could be reachable and protection cannot be verified, block the affected trial"; on a confirmed breach, stopping all launches | Block only where the harness can deny reads. Pi runs with a warning. A trial that may have read a protected file is set aside, and the batch continues ([protected files][104]) |
| [Protected files][104] | Denying only the suite folder, private files and saved batches | Deny the whole project that holds the suite, because its Git history has the suite too ([read protection][108]), and all of `~/.evalspan` ([denied folders][111]) |
| [Protected files][104] | "the trial isn't told where the suite is", on every harness | Only on Pi. Claude Code and Codex CLI tell the model the project and `~/.evalspan` are denied ([denied folders][111]) |
| [Adapter contract][91] | Setting a trial aside only for a different model | Also for a possible read of a protected file ([protected files][104]) |
| [Isolation and billing][10], [first text][10a] | Everything in the first text that conflicts with the revision | [The revision][10], as changed above |

### Judges

| Where | Superseded | Now |
|---|---|---|
| [Judge decision][13], [earlier conclusions][14] | Calibration tables; skipping judgments without calibration; required review before a grade counts | Three valid votes make a grade, marked uncalibrated. Review is optional ([cuts][95]) |
| [Revised conclusions][14a] † | "calibration and independent review still apply"; "Do not weaken review for consequential judgments" | Same as above |
| [Revised conclusions][14a] | Checking a result against a stated tolerance or gain | Deferred ([cuts][95]) |
| [Native judge][70] | "applicable calibration"; validating each rubric once per batch | Same as above |
| [Native judge][70] † | "any required independent review" | Optional |
| [Judge context][76] † | Calibrating with the same setup, and again after a fixed input changes; "validation per rubric per approved batch" | No calibration. Keeping the judge the same on both sides of a comparison stands |
| [Judge context][76] | Proving that a live request matches the offline one before launch | Not required ([harness route][80]) |
| [Non-Anthropic judge][86] † | "an unknown revision requires rubric validation once per approved batch" | Not required |
| [Native judge][70], [non-Anthropic judge][86] | A matching revision or permanent model ID to compare judge grades | The same reported name, with the same settings, criteria and choice of evidence ([gap answers][105]) |
| [Non-Anthropic judge][86] | A live test of at most three launches | Nine, because each vote is one launch ([gap answers][105]) |
| [Reuse or own][17] † | "calibrated semantic judgments" | Judge grades marked uncalibrated |
| [Judge decision][13] | Demonstrating a subscription judge before handoff | [Done once][40], for standalone grading on Claude Code |

### Storage, reports and deletion

| Where | Superseded | Now |
|---|---|---|
| [Evidence privacy][18] | Redaction before saving; raw diagnostics and their grants; 24-hour expiry; deleting single pieces of evidence; availability and deletion states; mandatory review of excerpts | Save unchanged in owner-only files, scrub on the way out, delete whole evaluations ([storage][94]) |
| [Evidence privacy][18], [earlier conclusions][14] | Keeping only a redacted snapshot of a skill unless separately authorized | An exact copy is saved ([storage][94]) |
| [Reuse or own][17] † | "Before the first ordinary write, redact prompts, errors, traces and cache material" | Same as above |
| [Trial visibility][58] † | "Do not retain private bytes to prove delivery"; redaction in the preview | Evidence is saved unchanged. Keeping answers away from a trial stands |
| [Revised conclusions][14a], [readable results][19], [CLI and JSON amendment][21a] † | Showing an original finding beside what survives after part of its evidence is deleted | Nothing smaller than an evaluation can be deleted |
| [CLI and JSON][21] | Diagnostics, selective deletion, deletion status, excerpt review, one-use delete approvals | [Storage][94] |
| [Architecture and technology][23] | Redaction before the first write; raw diagnostics and expiry | [Storage][94] |
| [Readiness][24] | Tests of revoked access and stale copies | A test of interrupted deletion ([storage][94]) |

### Companion

| Where | Superseded | Now |
|---|---|---|
| [Companion][22], [its amendment][22a] | At most 3 of 5 without it; a required natural load; the full suite without it; a masked human grader; starting an approved run as a control | 5 of 5 on the main case on all three harnesses. Contribution and discovery are only reported ([cuts][95]) |
| [Companion][22] † | Contrasting a `wait` receipt with `show`; stale approvals; lost submissions; a tolerated miss | None of these exist. Contrast the exit code of `run` with the one from `show` |
| [Companion][22], [readiness][24] † | "benefit" as a release test | Reported, never blocking |

### Product brief and README

The [product brief](product-brief.md) describes discovery, not the release. These parts no longer apply, all †:

- The main decision being whether to adopt a model, and recommending adopt, hold or inconclusive
- Recommending whether to keep, adapt, simplify or retire a skill ([gap answers][105])
- Launching from the dashboard, and every dashboard action having a command
- Calibrating judges, and seeking second opinions on consequential results
- Choosing a runner from existing tools. EvalSpan [owns its runner][17]
- Trying it with other maintainers before release, which is out of scope

The [README](../README.md) still opens with "Should you switch models?". Update both when the spec is merged.

## Facts the spec must carry

Later experiments asked for these, and they are easy to miss.

**Harness launch**

- Start every harness with the [launch recipe][97]. Codex CLI also needs `allow_login_shell=false`.
- Use the tested [sandbox settings][101], with approval policy `on-request` on Codex CLI. Open each fake's folder for writing, but keep its program folder read-only.
- Run the case's setup script first, then link the [sign-in files][102], then run the [four-part check][101] plus a fifth part: [protected and sign-in files can't be read][104]. The fifth part [was tested][108] on Claude Code and Codex CLI, and also works without a shell.
- Deny reads with the [tested settings][108]. List real paths, not the trial's links to them.
- On Claude Code, allow `Read` only for the trial's own folders, never without a path. Don't use `blockReadsOutsideWorkingDirectories`, which [broke staged skills][108]. Give each trial a short private `CLAUDE_CODE_TMPDIR`: 21 characters worked, and 35 fell back to a folder shared with other sessions.
- On Codex CLI, give each trial its own `CODEX_HOME`, [outside `TMPDIR`][101], and pass `--disable apps`. The real one [brought the maintainer's `AGENTS.md`][108] into the trial.
- On Claude Code and Codex CLI, deny the project and all of `~/.evalspan` [by parent folder][111]. Deny a private file outside the project by name. Nothing a trial needs may live in either folder: the staged skill, fakes and workspace live in the trial's own folders.
- Put trial homes in the system's temporary folder under a short random name, with no "evalspan", "trial" or "eval" in the path, because [the model sees it][111]. Give each trial its own `TMPDIR`, which must not contain its `CODEX_HOME`.
- Save the list of denied folders the model was told with the trial's settings, so [a comparison can check it][111].
- Receive the Codex CLI [telemetry log][103] on the same machine, with hooks off, and read hosted web searches from the stream. Never pass `--dangerously-bypass-hook-trust`: it [ran the user's and the project's untrusted hooks][99], in the verifier too.
- Count a Codex CLI telemetry log as complete only if [all five parts hold][114]. The fourth and fifth catch a lost last batch, which Codex sends as it exits:
  1. The [four-part rule][103] holds in each thread, split by `conversation.id` ([per-thread rule][99t]).
  2. Every thread the stream names, the caller and each spawned agent, has a start event, and each started thread ends with a completed response.
  3. Telemetry has as many successful spawns as the stream.
  4. In every thread, each model request has a completed response that reports tokens.
  5. The caller's tokens in telemetry add up to the `usage` in the stream's `turn.completed`.
- On Codex CLI, link a spawned agent to its brief by the agent name the spawn's result returns. Every telemetry tool result carries that name ([`codex exec` attribution][99]). The role comes from the spawn's arguments.

**Limits to state plainly**

- EvalSpan checks only the fakes a plan declares. On Pi, [nothing stops an undeclared command][95].
- On Pi, a script that reads a protected file without naming it [goes unnoticed][104], and the trial counts.
- On Claude Code and Codex CLI, [the model is told which folders it can't read][111]: the project, `~/.evalspan` and any private file outside the project. Whether that changes how it behaves wasn't measured. On Pi it is told nothing.
- On Claude Code and Codex CLI, read protection [stops accidents, not attacks][108]. It was tested offline only. Codex CLI sign-in from the system keyring, MCP servers, hooks and Claude Code's `LSP` tool weren't tested. Leave `LSP` out of a trial.
- A confirmation at a terminal [isn't proof that a person answered][93].
- The check for a coding agent's variable is a safeguard, because [an agent can clear it][105].
- A model name can hide a change by the provider, and some harnesses [only repeat the name requested][105].
- A skill that relies on the maintainer's own connectors [can't be tested][105].
- Signed-in Codex CLI telemetry [holds the account ID and email][103]. Saved evidence keeps both, and scrubbing must remove both.
- On Codex CLI, any lost telemetry record makes every "never requested" check in a delegated trial inconclusive, because a hole doesn't say whose record was lost. An agent the caller never waits for is protected only by the check that its thread ends with a completed response. `wait_agent` [returned when either of two agents finished][114].
- Codex CLI attribution and the five-part rule [were tested offline only][114], with a fake model that reported one token each way. A retried model request would make the log count as incomplete, which is the safe direction, but that wasn't tested.
- `show` output read by a coding agent [goes to that agent's provider][94].

**Grading**

- An error message alone [doesn't prove that a read was stopped][108]. On Claude Code and Codex CLI, a request for a protected file counts as stopped when the check before launch passed with the same settings, unless the contents appear in the evidence.
- Without an approved judge, a person grades subjective checks with `review`. Until then the run [exits 3][95].
- Exit 0 from Pi [isn't a valid grade][86]. Check the whole reply.
- Each vote is one judge launch. [An abstention][105] is a valid vote that is neither a pass nor a fail.
- A person's grade [survives a regrade][105] unless the check's criteria changed.
- A regrade keeps the batch's original exceptions and [lists every changed check][105].
- The live test of the Pi judge is [release proof][86], not a condition for handoff.

**Libraries and tests**

- Use `github.com/dlclark/regexp2/v2` for [pattern matching][87].
- The YAML parser must accept a literal U+FFFF. `github.com/goccy/go-yaml` v1.19.2 does. Its handling of aliases and duplicate keys is unchecked.
- Add an offline check that [refreshes an expired fake sign-in][102] from a trial home while the maintainer's own session does the same.

## Evidence

Every research, experiment and prototype branch the decisions cite has a signed tag named `evidence/` plus the branch name. On 2026-12-16 there were 69. All 126 repository links in the tickets resolved when there were 67.

- **In the spec, link to the tag**, never to the branch: `blob/evidence/experiment/shell-sandboxes/…`.
- **If a branch is deleted**, links that use its name break. Put `evidence/` before the branch name to fix one. Links that use a commit keep working.
- **Never move or delete an `evidence/` tag.** If a branch gets new commits that a decision relies on, add a new tag.
- **One source isn't public:** the case names behind [the portability counts][85] stay on the maintainer's machine. The counts and the script are public.

[4]: https://github.com/ivanhxlabs/evalspan/issues/4#issuecomment-7668290851
[8]: https://github.com/ivanhxlabs/evalspan/issues/8#issuecomment-7668661984
[9]: https://github.com/ivanhxlabs/evalspan/issues/9#issuecomment-7668952448
[10]: https://github.com/ivanhxlabs/evalspan/issues/10#issuecomment-7669762377
[10a]: https://github.com/ivanhxlabs/evalspan/issues/10#issuecomment-7669174551
[12]: https://github.com/ivanhxlabs/evalspan/issues/12#issuecomment-7708560535
[12b]: https://github.com/ivanhxlabs/evalspan/issues/12#issuecomment-7672250559
[13]: https://github.com/ivanhxlabs/evalspan/issues/13#issuecomment-7672525287
[14]: https://github.com/ivanhxlabs/evalspan/issues/14#issuecomment-7673362115
[14a]: https://github.com/ivanhxlabs/evalspan/issues/14#issuecomment-7708560069
[15]: https://github.com/ivanhxlabs/evalspan/issues/15#issuecomment-7675065301
[17]: https://github.com/ivanhxlabs/evalspan/issues/17#issuecomment-7690801665
[18]: https://github.com/ivanhxlabs/evalspan/issues/18#issuecomment-7675865145
[19]: https://github.com/ivanhxlabs/evalspan/issues/19#issuecomment-7689760086
[20]: https://github.com/ivanhxlabs/evalspan/issues/20#issuecomment-7691515369
[20a]: https://github.com/ivanhxlabs/evalspan/issues/20#issuecomment-7708560938
[21]: https://github.com/ivanhxlabs/evalspan/issues/21#issuecomment-7692343637
[21a]: https://github.com/ivanhxlabs/evalspan/issues/21#issuecomment-7708561321
[22]: https://github.com/ivanhxlabs/evalspan/issues/22#issuecomment-7692791110
[22a]: https://github.com/ivanhxlabs/evalspan/issues/22#issuecomment-7708561785
[23]: https://github.com/ivanhxlabs/evalspan/issues/23#issuecomment-7693688324
[24]: https://github.com/ivanhxlabs/evalspan/issues/24#issuecomment-7766350125
[30]: https://github.com/ivanhxlabs/evalspan/issues/30#issuecomment-7668448700
[34]: https://github.com/ivanhxlabs/evalspan/issues/34#issuecomment-7690396811
[38]: https://github.com/ivanhxlabs/evalspan/issues/38#issuecomment-7762346553
[40]: https://github.com/ivanhxlabs/evalspan/issues/40#issuecomment-7765575857
[57]: https://github.com/ivanhxlabs/evalspan/issues/57#issuecomment-7700373494
[58]: https://github.com/ivanhxlabs/evalspan/issues/58#issuecomment-7700812385
[65]: https://github.com/ivanhxlabs/evalspan/issues/65#issuecomment-7708046088
[69]: https://github.com/ivanhxlabs/evalspan/issues/69#issuecomment-7707228559
[70]: https://github.com/ivanhxlabs/evalspan/issues/70#issuecomment-7763003941
[76]: https://github.com/ivanhxlabs/evalspan/issues/76#issuecomment-7763756418
[80]: https://github.com/ivanhxlabs/evalspan/issues/80#issuecomment-7765222617
[81]: https://github.com/ivanhxlabs/evalspan/issues/81#issuecomment-7767799317
[85]: https://github.com/ivanhxlabs/evalspan/issues/85#issuecomment-7770223917
[86]: https://github.com/ivanhxlabs/evalspan/issues/86#issuecomment-7770912512
[87]: https://github.com/ivanhxlabs/evalspan/issues/87#issuecomment-7771623368
[88]: https://github.com/ivanhxlabs/evalspan/issues/88#issuecomment-7772233385
[89]: https://github.com/ivanhxlabs/evalspan/issues/89#issuecomment-7772491995
[90]: https://github.com/ivanhxlabs/evalspan/issues/90#issuecomment-7772716031
[90a]: https://github.com/ivanhxlabs/evalspan/issues/90#issuecomment-7772924293
[91]: https://github.com/ivanhxlabs/evalspan/issues/91#issuecomment-7773372708
[92]: https://github.com/ivanhxlabs/evalspan/issues/92#issuecomment-7774208953
[93]: https://github.com/ivanhxlabs/evalspan/issues/93#issuecomment-7774395135
[94]: https://github.com/ivanhxlabs/evalspan/issues/94#issuecomment-7774652345
[95]: https://github.com/ivanhxlabs/evalspan/issues/95#issuecomment-7774990376
[97]: https://github.com/ivanhxlabs/evalspan/issues/97#issuecomment-7775672199
[98]: https://github.com/ivanhxlabs/evalspan/issues/98#issuecomment-7770492900
[99]: https://github.com/ivanhxlabs/evalspan/issues/99#issuecomment-7799328252
[99t]: https://github.com/ivanhxlabs/evalspan/blob/evidence/experiment/codex-exec-agent-attribution/docs/experiments/codex-exec-agent-attribution/README.md#telemetry-instead
[100]: https://github.com/ivanhxlabs/evalspan/issues/100#issuecomment-7776670680
[101]: https://github.com/ivanhxlabs/evalspan/issues/101#issuecomment-7779489847
[102]: https://github.com/ivanhxlabs/evalspan/issues/102#issuecomment-7780736004
[103]: https://github.com/ivanhxlabs/evalspan/issues/103#issuecomment-7778651920
[104]: https://github.com/ivanhxlabs/evalspan/issues/104#issuecomment-7782314733
[105]: https://github.com/ivanhxlabs/evalspan/issues/105#issuecomment-7783584994
[108]: https://github.com/ivanhxlabs/evalspan/issues/108#issuecomment-7784862611
[111]: https://github.com/ivanhxlabs/evalspan/issues/111#issuecomment-7798355972
[114]: https://github.com/ivanhxlabs/evalspan/issues/114#issuecomment-7800024341
