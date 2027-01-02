# Reference suite: offline pilot

**EvalSpan’s reader rejected four of 25 cases at a subjective check on every target. None of the 75 case–target pairs has proof of preservation.** This is a preview-only result, not 75 observed failures. The maintainer chose to report blockers before local setup and fake review. No setup, verification command, trial, sign-in, provider or judge ran in the pilot.

[The pilot](https://github.com/ivanhxlabs/evalspan/issues/341) sits between the [initial inventory](https://github.com/ivanhxlabs/evalspan/issues/309#issuecomment-8216699621) and the [full offline recount](https://github.com/ivanhxlabs/evalspan/issues/171). The source snapshot, sample and adapter configuration differ from that inventory. Don't interpret the counts as a trend.

## Selection before preview

From 262 tracked YAML cases, freeze 25 distinct cases with 143 checks. Assign one primary group each, choosing scarce groups first, favoring as-yet uncovered features and breaking ties by a stable ordering of source paths. This is a purposive sample, not a population estimate.

| Primary group | Cases | Source signal |
| --- | ---: | --- |
| Discovery | 5 | Required skill request with an input pattern; exclude leading slash invocations and detected mentions of the matched skill name |
| Negative activation | 3 | Prohibited skill request without a required one; this tests requests, not successful loads |
| Adherence | 5 | Required tool order |
| Workspace correctness | 4 | Created path or file-content check |
| Authorization | 3 | Prohibited write, edit or shell request |
| Competing skills | 3 | Two required-versus-prohibited skill request pairs and one predeclared proxy |
| Delegation | 2 | Required agent request, not proof of attribution |

Only two cases paired required and prohibited skill requests with distinct input patterns. Before preview, substitute one required request plus a negative skill-related trace pattern with multiple skills available. The proxy isn't equivalent to a second tool check. No invented cases entered the sample.

Across groups, 21 cases matched multiple selection rules. There were 24 with setup, 3 with fake-related text in setup (not verified fakes), 1 history, 4 subjective cases and 10 with trace checks. At least one of the 10 explicitly matched source-specific tool event fields; portability of the others is unverified. Keep source identities, fingerprints, intended subjects, declared settings, failure conditions and observations private. Failure conditions come from the checks, not observed historical failures. Prior command-line grants, setup opt-in, model, effort and judge were unverified.

## What the previews measured

Use [EvalSpan at the assessed revision](https://github.com/ivanhxlabs/evalspan/tree/e5b735479e261114e9d3a67ddecc5182b83c2c49) on macOS, one unedited source and one built-in target per `--json 1 preview`. Only local fakes answered version, status and model-list probes. No installed harness behavior was tested. Separate invented controls accepted a valid case and rejected an unknown field on each target.

1. **Initial plan:** no staged subjects, mappings or turn-limit substitutions. On each target 21 cases parsed (110 checks); 17 had plugin blockers. All 21 had turn-limit blockers on Pi and Codex CLI. Four Claude Code previews had no listed blocker, but their intended subjects were unresolved.
2. **Diagnostic plan:** repeat only the 63 parsed pairs. Keep the sources, prompts, checks, target models and fakes fixed. List candidate skill definitions only where a request pattern identified a unique available name and directory. On Pi and Codex CLI also accept time instead of turns. These changes do not preserve grants, file availability or limits by construction. No check was mapped. Each target now had 15 previews with no listed blocker, including the same four unresolved cases. No preview exit established launchability.

### Cumulative stages

| Target | Selected | Parsed | Launchable proven | Sufficient trial evidence | Original failure preserved |
| --- | ---: | ---: | ---: | ---: | ---: |
| Claude Code | 25 | 21 | 0 | 0 | 0 |
| Pi | 25 | 21 | 0 | 0 | 0 |
| Codex CLI | 25 | 21 | 0 | 0 | 0 |
| Total | 75 | 63 | 0 | 0 | 0 |

### Exclusive final dispositions

| Target | Unsupported | Unavailable | Inconclusive | Unreadable | Preserved | Total |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Claude Code | 4 | 10 | 11 | 0 | 0 | 25 |
| Pi | 4 | 10 | 11 | 0 | 0 | 25 |
| Codex CLI | 4 | 10 | 11 | 0 | 0 | 25 |
| Total | 12 | 30 | 33 | 0 | 0 | 75 |

Count each pair once. Per target:

- **Unsupported by the reader:** 4 stopped at `llm` (`check_type_not_built`). This pilot disposition identifies an EvalSpan implementation gap, not an unsupported finding from a harness or malformed input. The history case is among these; a first rejection can mask later blockers.
- **Unavailable:** 6 still had plugin blockers and 4 had neither a verified subject nor confirmation that no subject was intended. These are preparation gaps, not proof the harness lacks a capability.
- **Inconclusive:** 11 had candidate skills but all required unreviewed setup. Confirm subjects, files, effective grants and launch settings locally. Review setup and verification code and verify required fakes before execution. A missing fake blocks the case.

No behavioral controls ran. Before claiming preservation, reproduce the original failure, a passing opposite and a missing-evidence control where applicable. Record any change of meaning and separate scripted evidence from installed harnesses against local fakes. [Full acceptance](../first-release-spec.md#release-acceptance) still requires a recount. Live work needs a separate proposal and approval.

## Priority for the validation track

For [#336](https://github.com/ivanhxlabs/evalspan/issues/336) and [#330](https://github.com/ivanhxlabs/evalspan/issues/330), bring forward the offline/manual path of [#152](https://github.com/ivanhxlabs/evalspan/issues/152) for migration planning: it is the first rejection for four distinct cases, not twelve independent failures. Resolve subject and setup review in parallel. Don't advance [#135](https://github.com/ivanhxlabs/evalspan/issues/135) on one masked history case or [#145](https://github.com/ivanhxlabs/evalspan/issues/145) and [#146](https://github.com/ivanhxlabs/evalspan/issues/146) on two cases requiring delegation without attribution evidence. Revisit after offline controls. This does not change alpha scope or authorize implementation.
