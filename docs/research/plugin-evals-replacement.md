# Replacing Claude Code plugin evals for skills and agents

**Decision proposed:** make EvalSpan the default way to run a maintainer’s existing skill and agent cases, even when Claude Code is not installed. Keep Claude Code’s own evaluator for tests of the plugin machinery itself. Ship one CLI and one optional companion skill. Add a harness by writing an adapter, not by forking the evaluator into a plugin for each host.

This is a proposal, not a change to the [first-release spec](../first-release-spec.md) or [roadmap](../roadmap-spec.md). Snapshot: [main at 00e25c0](https://github.com/ivanhxlabs/evalspan/tree/00e25c0f8128f155cd6a05a2b54572626f2ebfa3), 2026-12-30. I examined the source, GitHub’s 60 open issues and their dependencies, published experiments and upstream documentation/source. I ran the built CLI with invented cases and a scripted adapter only. No private suite recount, provider calls, live harness comparisons or independent runs of the reference projects.

## Implementation follow-up

The rest of this note describes the original snapshot. A subsequent [private inventory](https://github.com/ivanhxlabs/evalspan/issues/309#issuecomment-8216699621) counted **261 cases and 1,404 checks**. All 261 declare `allowed_tools` ([#134](https://github.com/ivanhxlabs/evalspan/issues/134)). With an explicitly registered scripted adapter and no subjects staged, 187 individual previews parsed; every one had blockers. The first rejection in the remaining cases was `llm` (63), `target: files` (10) or a `file_exists` pattern (1). These are not harness compatibility results.

After adding the [created-path regex target](https://github.com/ivanhxlabs/evalspan/issues/312), the identical 261 source files yielded 195 parsed previews, 65 `llm` rejections and the same pattern rejection. Eight more cases parsed, two exposed their next blocker and none were launchable in this plan. No private trials ran. The whole-suite preview still stopped at `llm`. Prioritize #134 and #152, then reassess with intended subjects and target-specific evidence. [#310](https://github.com/ivanhxlabs/evalspan/issues/310) tracks activation semantics and [#313](https://github.com/ivanhxlabs/evalspan/issues/313) implicit plugin selection.

## What counts as a replacement?

A maintainer should be able to point at an existing case, see what would change on Pi or Codex CLI, run a small slice after confirmation, and answer **“Would this still catch the failure I wrote it for?”** A passing import, an identical final answer and an identical score are each insufficient.

The [published inventory](https://github.com/ivanhxlabs/evalspan/issues/81#issuecomment-7767799317) explains where to invest. Of 257 cases, 255 concerned skills, one an agent and one the plugin machinery. There were 1,384 checks. The overlapping counts include 242 cases with setup, 156 explicit plugin selections, 114 appended instructions, 62 cases with subjective checks and 19 histories. A [later correction](https://github.com/ivanhxlabs/evalspan/issues/101#issuecomment-7779489847) counted 101 cases installing fakes. This makes setup, tool grants and fakes more urgent than a new case format.

For scale, if every historical case ran three times on three targets, that would be **2,313 trial launches**. Three votes for each of the 62 subjective checks in each repetition and target would add **1,674 judge launches**, before baselines or retries. This is illustrative arithmetic, not a runnable plan or a cost estimate. A maintainer needs a small, meaningful first slice and a way to stop and resume the rest.

The [old static estimate](https://github.com/ivanhxlabs/evalspan/issues/85#issuecomment-7770223917) classified 154 cases as needing only mappings on both non-Claude harnesses. It predates the telemetry work. Of 255 trace regexes, 191 depended on Claude JSON in 91 cases. Start there, but **do not claim a portability percentage** until the current suite is recounted and controls run. Even one successful trial per harness in [the earlier experiment](https://github.com/ivanhxlabs/evalspan/issues/84#issuecomment-7769173499) establishes much less than suite parity.

## What exists today

The [README](../../README.md) still describes discovery. The code has a working evaluation path, not a complete release:

- [The CLI](../../internal/cli/cli.go) exposes adapter operations, `preview`, `run`, `history`, `show` and `compare`. [Plan resolution](../../internal/plan/plan.go) and [the plugin-evals reader](../../internal/plan/pluginevals.go) support native JSON and schema 1.1 YAML/Markdown. [Skill staging](../adr/0013-skill-staging.md) fingerprints explicit files. It does **not** load the original plugin.
- [Built-ins and external adapters](../adr/0012-builtin-adapter-process-boundary.md) cross a common process boundary, but built-in preflight, sign-in links and launch checks are distinct from the event protocol. [Claude Code](../adr/0014-claude-code-tool-requests.md) reports requests, results and delegation, not yet full actor attribution. [Pi](../../internal/pi/pi.go) and [Codex CLI](../../internal/codexcli/codexcli.go) currently use the [default `answer` and `trace` capabilities](../../internal/harness/exec.go). Having an adapter does not mean every check can pass or fail.
- [Evidence handling](../../internal/events/events.go), [compatibility checks](../../internal/compat/compat.go), [deterministic grading](../../internal/check/check.go), [saved comparisons](../../internal/batch/compare.go) and [statistics](../../internal/stats) are substantial. [Wave 1](../../e2e/wave1_end_to_end_test.go) covers a combined workflow. A comparison of two named targets exists; [synthesizing a baseline by removing a skill](../../internal/plan/comparison.go) does not. A check version mismatch rightly excludes a pair. Even [equal case environment values across batches](../../e2e/compare_environment_test.go) are treated as unverifiable.

## What the CLI demonstrated offline

I used the repository’s [verification harness](../../.agents/skills/verify-evalspan/SKILL.md) with no real harness on the sandbox path. In the first four runs the prompt, correct answer, model, `Skill` request for `atlas` and answer regex stayed fixed. Within each pair only the linked result and refusal changed. The fixture simulated events, not actual skill loading. No compatibility pass was supplied.

| Check and control | Linked result | CLI result | What it establishes |
| --- | --- | --- | --- |
| Imported `tool_used: Skill`, matching `atlas` | Failed, refused | Exit 0; `show` says refused **and** activation TP=1, F1=1 | It asked. This does not prove loading. |
| Same imported check | Succeeded | Exit 0; activation TP=1 | The summary does not distinguish these two cases. |
| Native equivalent requiring `result: succeeded` | Failed, refused | Exit 3; activation inconclusive, TP=0 | No observed success; without coverage, cannot exclude another success. |
| Same native check | Succeeded | Exit 0; activation TP=1 | A linked successful result was observed. |

This follows the [request-count rule](../first-release-spec.md#checks). The problem is calling both observations [activation](../../GLOSSARY.md), which means successful loading. [Polarity](../../internal/batch/activation.go) and [aggregation](../../internal/batch/outcome.go) currently use check outcomes without distinguishing these evidence requirements. Changing all `tool_used` checks to require success would break prohibited-request checks and alter imported cases.

Additional probes varied the source cases under a `plugin-evals` plan:

| Probe | Observed result | Consequence |
| --- | --- | --- |
| Case under a manifest with one skill, no skills staged; omit `plugins` vs explicitly name the enclosing plugin | Both previews exit 0. Only the explicit case lists the omitted skill and a blocker. | Claude [defaults to the enclosing plugin](https://code.claude.com/docs/en/plugin-evals#prompt-md-fields). An apparently runnable case may omit its subject. |
| `regex` on `target: files` vs `{source: file, path: report.txt}` | Exit 2 `check_field_not_built` vs preview exit 0 | A list of newly created paths and final file contents are different evidence. [The reader](../../internal/plan/suite.go) singles out `files`; I found no open ticket explicitly owning it. |
| Add an `llm` grader; separately add `allowed_tools` | Exit 2 `check_type_not_built`; tools preview exits 0 with blocker and `run` exits 5 `case_blocked` | Parsing, launch readiness and ability to decide are separate. See #152 and #134. |
| Add a sibling case with a `baseline` grader, then select only the original case with `--case` | Exit 2 `case_invalid` naming the sibling; without it the original previews | Strict whole-suite reading precedes selection. A filter cannot inventory a mixed suite. |

Evidence key: verification run `20261230-100923-44106`, steps `01-register`–`03-preview`, `04-refused`–`08-native-refused`, `09-llm`–`12-filtered`, `13-paths`–`16-explicit`. Four trial requests in the fake’s log, none from the blocked run. The IDs are local, not published artifacts.

## Where to follow Claude Code and where to differ

| [Claude Code workflow](https://code.claude.com/docs/en/plugin-evals) | EvalSpan decision |
| --- | --- |
| [Interactive init, blank template and run from a directory](https://code.claude.com/docs/en/plugin-evals#create-your-first-eval-suite) | Match the short path with a tested starter plan and companion. No automatic trial while drafting. Prefer direct reading over making conversion mandatory. |
| [Grants](https://code.claude.com/docs/en/plugin-evals#grant-tools) and [opt-in setup](https://code.claude.com/docs/en/plugin-evals#add-setup-or-history-with-case-yaml) depend on invocation, not only case files | Show source intent, effective tools and any broader access. Flag setup as host execution authorized by EvalSpan confirmation. Do not infer prior `--scaffold`, grants, model or judge from YAML. Unknown prior settings are not verified constants. |
| [Default with/without plugin, score exclusions and fallback](https://code.claude.com/docs/en/plugin-evals#compare-against-a-no-plugin-baseline) | Keep one target by default. Offer explicit remove-one-skill and no-skills controls. Neither necessarily removes a whole plugin. Show each check’s applicability and scoring reason. If only activation indicators remain, show them but no contribution delta; disclose the difference from Claude’s all-excluded fallback. |
| [MCP mocks, `mock_calls`](https://code.claude.com/docs/en/plugin-evals#mock-mcp-servers), [reference-transcript `baseline` grader](https://code.claude.com/docs/en/plugin-evals#grader-types), hooks and plugin loading | Retain native Claude tests for these dependencies. A command fake is not an MCP mock. The `baseline` grader is not a no-skill comparison. Keep these cases in the inventory, never silently approximate them. |
| [Threshold CI and estimated spend ceiling](https://code.claude.com/docs/en/plugin-evals#run-evals-in-ci), [HTML and JSON](https://code.claude.com/docs/en/plugin-evals#read-the-results) | Keep separate behavioral, incomplete and refusal exits, launch limits and local-only evidence. Do not promise score or exit-code parity. Enable offline plan checks in automation now; leave unattended paid runs to the restricted v1.0 design. |

## What to borrow from the reference projects

These are upstream mechanisms, not comparative performance claims. The [runner experiment](https://github.com/ivanhxlabs/evalspan/blob/evidence/experiment/runner-reuse/docs/experiments/runner/README.md) already showed why preserving individual reasons inside another runner is not the same as preserving typed outcomes. Keep EvalSpan’s own grading and lifecycle.

| Reference | Useful mechanism | Adaptation for EvalSpan |
| --- | --- | --- |
| [Caliper](https://github.com/edonadei/caliper/blob/0faa52af2cc9d2d55f8b1730a9dc693b696de487/README.md) | Named skill removal and exact expected skill sets, including none | Make the starter suite cover the intended skill, a similar competing skill and neither. Test the task outcome separately from routing. |
| [Coder Eval](https://github.com/UiPath/coder_eval/blob/09c56f257538d7078314cdf877076489eb39a012/docs/agents/HARNESS_PARITY.md) | Strict per-harness planning; [separate execution and grading](https://github.com/UiPath/coder_eval/blob/09c56f257538d7078314cdf877076489eb39a012/docs/DOCKER_ISOLATION.md) | Show unsupported settings before spending. Connect #157 to #241: if a process survives teardown, do not trust a workspace grade or introduce verifier files into a live workspace. A scratch copy is not containment. |
| [Promptfoo](https://www.promptfoo.dev/docs/guides/test-agent-skills/) | Portable skill assertions over different signals. Its [assertion code](https://github.com/promptfoo/promptfoo/blob/main/src/assertions/skill.ts) treats missing skill-call metadata as an empty list and filters errors. | Borrow the concise authoring experience, not that absence rule. Show direct request, translated read, failed result and missing coverage separately. |
| [DeepEval](https://deepeval.com/docs/metrics-conversation-tool-correctness) | Deterministic tool expectations pinned to specific conversation turns | For #135, prove an earlier action cannot satisfy a new-turn check. Consider scripted follow-ups only if real approval cases remain untestable with saved history. |
| [MLflow](https://mlflow.org/docs/latest/genai/eval-monitor/running-evaluation/traces/) | Reassess saved traces; [link overrides to prior feedback](https://mlflow.org/docs/latest/api_reference/python_api/mlflow.html#mlflow.override_feedback) | In #152/#154/#298 store the effective assessor, criteria, evidence selection and predecessor per grade. Show changed grading separately from changed behavior. No new trial does not mean no paid judge. |
| [Inspect AI](https://inspect.aisi.org.uk/agent-bridge.html) | Bridges external agents by routing model calls through Inspect | Useful contrast: standardize evidence at the adapter boundary, not the model connection. Keep installed-harness sign-in and billing in the harness. |

## Proposed work, in order

### 1. Start the offline suite accounting now

Split [#171](https://github.com/ivanhxlabs/evalspan/issues/171) into early inventory and final proof. GitHub currently makes it wait for [#170](https://github.com/ivanhxlabs/evalspan/issues/170), the six live harness/system combinations. The [spec calls suite accounting offline](../first-release-spec.md#release-acceptance). Keep final proof mandatory, but use the early inventory to decide what to build next.

Start with a maintainer-only exercise, not a new public command. Reuse the reader and preview diagnostics from #148–#150. Attempt every source independently, also checking suite-wide collisions and shared mocks. Never run setup or verifiers, load plugins, grant tools, register adapters or send evidence anywhere. An unavailable harness is unverified, not an incompatible case. Keep strict `preview` and `run` unchanged.

For each source × target, record the effective case/check identity, source fingerprint, intended failure, required evidence, proposed mapping, blockers and next action. Keep three questions separate:

1. **Can the source be read?** Invalid syntax and unsupported features remain visible even if no case ID can be resolved. Report source errors separately; an exception cannot make an unreadable case valid.
2. **Can it run and decide the check?** Use the [preview labels](../first-release-spec.md#preview), actual settings, missing fakes and omitted components. A passing `preview` exit is not a launchability signal.
3. **Does it still catch the same failure?** Assign unchanged, mapped, changed or unsupported per target. Record proof separately as pending or demonstrated. A demonstrated row needs the original failure, a passing control and, where applicable, a missing-evidence control. Repeat after source, mapping or relevant adapter changes. Publish counts and invented examples only.

An invented example of the proposed inventory, not CLI output:

| Case intent | Target | What to do next | Proof |
| --- | --- | --- | --- |
| `notes:create` must produce a new file | All three | Keep `file_exists`. Contrast creation with editing a pre-existing file. | Pending controls |
| `notes:order` must load the skill before editing | Pi | Inspect the translated staged-file read and linked result. Review a `tool_order` mapping. | Pending #143 and #148 |
| `notes:verify` forbids the verifier from publishing | Codex CLI | Actor attribution unsupported for v0.1. Retain the case with an explicit reason; never substitute a session-wide prohibition. | Unsupported |

For example, replace a Claude trace pattern with a request check only if it tests a request. If the original meant “successfully loaded before editing,” replay a successful load before the edit, a refusal, and success arriving after the edit. A request-only translation is insufficient. A changed check is **not** automatically a comparable pair: retain both versions and the [comparison exclusion](../../internal/batch/compare.go). Compare shared outcome checks; report target-specific diagnostics alongside, not in the paired delta.

**Exit criterion:** the recounted cases × targets reconcile exactly, with invalid inputs separately accounted for, no silent drops and no unproved row called preserved. If maintainers repeat the exercise, propose a read-only `audit` command with versioned JSON via a spec change. Do not build a second parser or require #136 conversion.

### 2. Close three gaps before relying on the totals

| Proposed ticket | Acceptance test and opposite control |
| --- | --- |
| **Separate request metrics from successful activation.** Clarify the spec and JSON contract before changing summaries. | Preserve the imported check’s verdict. Identify the metric basis as requested or succeeded; never pool both as successful loads. For one staged skill vary only success, refusal, missing result and missing coverage. Only linked success is positive load evidence. A refused forbidden request still fails. Report explicit prompt invocation apart from discovery. Keep old batches readable and identify legacy mixed summaries. |
| **Expose implicit plugin selection.** Extend #149 and #169. | With the same enclosing manifest, omitted vs explicit `plugins` should reveal the same candidate subject in migration diagnostics. Require reviewed staging or an explicit no-skill intent before calling the case preserved. No enclosing plugin means no inferred subject. Never auto-load a plugin or copy all its files. |
| **Complete the `files` target.** Add an owner alongside #152/#154. | Support the [created-path list](https://code.claude.com/docs/en/plugin-evals#what-a-grader-can-look-at) for `regex` and subjective `focus`, including saved evidence. Create `report.txt` vs edit an existing copy with identical final contents: only creation enters the list. Missing capture is not an empty list. Specify ordering and separators and test them. |

### 3. Make one small workflow excellent

Use [#166](https://github.com/ivanhxlabs/evalspan/issues/166) and [#169](https://github.com/ivanhxlabs/evalspan/issues/169) rather than waiting for the dashboard. Publish a tested example now, labeled development-only. Include an unedited plugin-evals case, an equivalent native case and a plan with one target. Show the difference between a quick one-trial edit and inherited repetitions. Provide examples for discovery, competing skill and no trigger; add a verifier case with a refused request by the wrong actor as its control.

The companion drafts a plan from explicit choices; a maintainer reviews skill files, grants, fakes, setup, models and limits. It previews and hands over the exact command. The maintainer confirms. The first result should say what failed, what could not be decided and which finding to open. Run `history` → `show` → `compare` on saved results without relaunching. Where possible, start an agent investigation with scrubbed output from #151, then #250; warn before raw `show` reaches the agent’s provider.

For [#163](https://github.com/ivanhxlabs/evalspan/issues/163), hold prompt, model, effort, other skills, agents, tools, inputs and judge fixed. Remove only the named skill, and prove no other copy supplied it. Separately test “all skills removed” and #243 “passive context instead.” If absence cannot be verified on Pi, show the findings but mark contribution inconclusive. A convincing demonstration is **the same right answer with the wrong process**, not a higher aggregate score.

### 4. Separate using EvalSpan in a harness from evaluating that harness

| Need | Interface | Boundary |
| --- | --- | --- |
| A coding agent helps a maintainer | One opt-in [Agent Skill](https://agentskills.io/specification) using the versioned CLI | [Claude Code](https://code.claude.com/docs/en/skills), [Pi](https://github.com/earendil-works/pi/blob/v1.10.0/packages/coding-agent/docs/skills.md) and [Codex](https://developers.openai.com/codex/skills/) document skill folders. Test installation separately. The host need not be the target. No automatic confirmation, grading or edits to the subject. |
| A new harness runs a trial | Explicitly registered external program implementing `describe` and `run` → JSONL events | The program runs the harness. EvalSpan owns the plan, confirmation, evidence, coverage and grading. Registration is not proof of isolation, sign-in or observability. |
| A host requires plugin packaging | Later, an optional thin manifest or command around the same companion | Only if installation evidence warrants it. No second runner, mandatory server, automatic registration or plugin-specific suite. Packaging beyond the plain folder is outside v0.1. |

Make [#167](https://github.com/ivanhxlabs/evalspan/issues/167) a portability test, not only a schema publication. Ship its non-Go example and conformance fixtures. Add a deliberately limited example too: it provides an answer and workspace effects but no request stream. It must handle outcome checks without pretending it can prove “never called a tool.” Test a missing result, lost actor link, truncated stream and harness-version change against complete controls.

There is a concrete asymmetry: [the compatibility runner](../../internal/compat/run.go) and [saved-record validation](../../internal/compat/store.go) allow built-in exclusions for absent tools and agent links, but external adapters skip only `translate`. [Case environment settings](../../internal/cli/run.go) are also built-in only. Resolve [#294](https://github.com/ivanhxlabs/evalspan/issues/294) before extending the protocol. Then propose versioned capability profiles for limited external harnesses: explicitly separate supported evidence, enforceable launch settings and offline proof. Keep contract 1 conservative. A profile cannot grant itself coverage or silently discard a required setting. Keep original tool/input plus the current Claude-compatible equivalent; add neutral skill-load semantics only where the evidence supports them.

## How this fits the open issues

[Open issue snapshot](https://github.com/ivanhxlabs/evalspan/issues?q=is%3Aissue%20is%3Aopen), including umbrella issues. Counts are not measures of completion. The issue links below identify useful sequencing points, not a request to add every recommendation to v0.1.

| Milestone | Open | Work and ordering |
| --- | ---: | --- |
| [v0.1](https://github.com/ivanhxlabs/evalspan/issues/117) | 37 | #128 unblocks #134, #141 and #143. Then #134 → #241 and #141 → #163 → #243, plus #143/#144, converge on [Wave 2](https://github.com/ivanhxlabs/evalspan/issues/255). Start #135 history in parallel; it matters to migration even though it is not a Wave 2 dependency. |
| v0.1 continued | — | #145–#147 attribution/loss, #148–#150 mapping/preview/exceptions and #151 → #152 → {#153, #154} converge on [Wave 3](https://github.com/ivanhxlabs/evalspan/issues/256). #154 also needs #241. Put #298 in this gate so judge drift cannot appear as a skill regression. |
| v0.1 continued | — | #155–#159 limits, stop, teardown, resume and quota handling are prerequisites for trusting long batches; #165 covers deletion. #166–#169 cover companion, adapter guide, bundles and docs. #170–#173 are proof, including a no-Claude machine and shared investigation. #184 is cleanup: the real YAML import now exists. |
| [v0.2](https://github.com/ivanhxlabs/evalspan/issues/239) | 9 | #136 conversion, #230 keyring limits, #244 calibration, #245 capture, #247 annotations, #248 diagnostics, #250 handoff, #252 single-step. Prefer capture and handoff over a new authoring format. Keep fresh trials separate from regrading. |
| [v0.3](https://github.com/ivanhxlabs/evalspan/issues/281) | 4 | #161/#164/#282 local browsing, comparison, review and annotation. Build after the CLI evidence contract stabilizes. #168’s mention of a v0.2 dashboard is stale. |
| [v1.0](https://github.com/ivanhxlabs/evalspan/issues/240) | 4 | #246 isolation, #249 bounded non-subscription CI, #251 trace export. Do not use CI convenience to weaken personal confirmation or treat unknown billing as free. |
| No milestone | 6 | #294 and [#298](https://github.com/ivanhxlabs/evalspan/issues/298) affect correctness. For [#305](https://github.com/ivanhxlabs/evalspan/issues/305), [shared probes](../../internal/launchcheck/shell.go) already exist; reuse applicable parts for Pi. #225’s [shared size limit](../../internal/fileio/regular.go) also exists. #228 concerns fake setup; #307 improves CI. |

**Next decision:** split the offline inventory from release proof and distinguish requests from successful loads before expanding the harness list. Build the first public example from those controls. Keep the existing release gates; a second plugin wrapper or a dashboard cannot answer whether the same failure was caught.
