# Which of the 257 reference cases are portable to each harness?

Evidence for [Which of the 257 reference cases are portable to each harness?](https://github.com/ivanhxlabs/evalspan/issues/85). A decision-only experiment, not product code. It proposes no public command, schema or check name.

**Answer: by static reading, 154 of 257 cases (60%) need only explicit bindings on both Pi and Codex CLI, 97 (38%) need a reviewed change on both, and 6 (2%) cannot be reproduced without Claude.** No case is unchanged on a non-Claude harness, because every case has at least one check or setting that names a Claude Code tool, command syntax or trace shape. Nothing was executed, so these are predicted dispositions, not demonstrated ones.

## What was read, and how

- **Suite**: the maintainer's private skills repository at `5ea31ae2a38302265f05c8f75f617f1165e5e6c1`, the revision used in [Can EvalSpan preserve the existing Claude Code plugin evaluation suite without requiring Claude?](https://github.com/ivanhxlabs/evalspan/issues/81#issuecomment-7767799317). 257 cases, 1,384 checks, matching that inventory.
- **Method**: [`classify.mjs`](classify.mjs) parses every tracked `case.yaml` and reads the scaffold and history files each one names. It runs nothing from the suite and calls no harness, judge or provider. The suite was not edited.
- **Reproduce**: `node classify.mjs <suite-repo> <private-out-dir>` (Node 24.14.1, with the suite's own `yaml` package installed). It prints the aggregates below and writes one row per case to `<private-out-dir>/cases.tsv`: a disposition and one-line reason for each harness. That file carries case names, so it stays on the maintainer's machine and is not in this branch.
- **Harness facts** come from three places, marked in the tool table: the one live trial per harness in [Can one real skill case run on a signed-in Pi, Codex CLI and Claude Code?](https://github.com/ivanhxlabs/evalspan/issues/84#issuecomment-7769173499) (Claude Code 2.1.347, Codex CLI 0.177.4, Pi 1.10.0), the installed CLIs' help and bundled documentation, and identifiers found in the Codex CLI binary. The last kind shows that a name exists, not how it behaves.

## How a case gets its disposition

Each check and each case setting gets one of the four dispositions defined in the resolution of the preservation ticket linked above. A case takes the worst one among its parts, and its one-line reason is the highest-priority part at that level.

| Part of a case | Pi and Codex CLI | Why |
|---|---|---|
| Regex on the final answer, a file or the created-file list; file existence | unchanged | Same inputs on any harness |
| Subjective check | mapped | Same rubric, needs a judge route for the target |
| `tool_used` and `tool_order` | mapped | Needs the tool-name table below |
| Regex on trace text with no Claude structure in the pattern | mapped | A plain-text search of the target's own event stream |
| Regex on trace text that spells out Claude's JSON | change | The pattern encodes key order, quoting and ids of one vendor's trace; it has to be re-expressed as an observation |
| Prompt starts with `/name`; appended system instructions; fake CLI installed by the scaffold; web tools granted | mapped | The target has an equivalent, with different syntax or placement |
| Resumed Claude session file | change | Prior turns have to be rebuilt in the target's session format |
| Resumed session whose history left a sub-agent running | unsupported | What the resumed session does about that agent is the test, and it depends on Claude Code's own resume behaviour |
| Pinned Claude model | unsupported on Codex CLI, mapped on Pi | Another model does not reproduce a model-specific failure; Pi can select an Anthropic model, which is still a Claude dependency |

On Claude Code every part is unchanged except subjective checks, which are mapped to a calibrated judge under the same resolution: 195 cases unchanged, 62 mapped.

## Results

### Cases by disposition

| Harness | unchanged | mapped | change | unsupported |
|---|---:|---:|---:|---:|
| Claude Code | 195 | 62 | 0 | 0 |
| Pi | 0 | 154 | 101 | 2 |
| Codex CLI | 0 | 154 | 97 | 6 |

| Pi | Codex CLI | Cases |
|---|---|---:|
| mapped | mapped | 154 |
| change | change | 97 |
| change | unsupported | 4 |
| unsupported | unsupported | 2 |

### Cases by reason

Counts are the same on both harnesses except where two numbers are given (Pi / Codex CLI).

| Disposition | One-line reason | Cases |
|---|---|---:|
| unsupported | Pins a Claude model | 0 / 4 |
| unsupported | Resumes a session whose history left a sub-agent running | 2 |
| change | Trace pattern orders or excludes several tool requests | 25 |
| change | Trace pattern is one tool request with an input predicate | 19 |
| change | Resumes a Claude session file | 17 / 13 |
| change | Trace pattern pairs a request with its result by id | 15 |
| change | Trace pattern reads the content of a write or edit request | 13 |
| change | Trace pattern needs actor or sub-agent lifecycle evidence | 7 |
| change | Trace pattern reads a delegation request (agent type or brief) | 5 |
| mapped | Skill-used check | 66 |
| mapped | Subjective check | 32 |
| mapped | Check names one of the suite's agents | 19 |
| mapped | Trace pattern is plain text | 13 |
| mapped | Prompt invokes a skill by `/name` | 10 |
| mapped | Check observes delegation | 8 |
| mapped | Other tool check | 5 |
| mapped | Web tools granted | 1 |

The four cases that pin a Claude model also resume a session, so on Pi they fall under "resumes a Claude session file".

### Checks by type

| Check | Total | unchanged | mapped | change |
|---|---:|---:|---:|---:|
| Regex on a final answer, file or file list | 710 | 710 | 0 | 0 |
| File existence | 61 | 61 | 0 | 0 |
| `tool_used` | 274 | 0 | 274 | 0 |
| `tool_order` | 22 | 0 | 22 | 0 |
| Subjective | 62 | 0 | 62 | 0 |
| Regex on trace text | 255 | 0 | 64 | 191 |

771 of 1,384 checks (56%) need nothing harness-specific. The 191 changed checks sit in 91 cases:

| What the trace pattern encodes | Checks |
|---|---:|
| Content of a write or edit request | 55 |
| Several tool requests, ordered or excluded | 39 |
| One tool request with an input predicate | 38 |
| A request paired with its result by id | 27 |
| A delegation request: agent type or brief text | 17 |
| Actor or sub-agent lifecycle: parent link, task events, per-message model | 15 |

### How much the boundary matters

- **"One tool request with an input predicate" and "content of a write or edit request" are the same observation as a `tool_used` check with an input pattern, written as trace text.** If those 93 checks count as mapped, 31 cases move from change to mapped on each harness: 185 mapped, 70 change on Pi and 66 on Codex CLI.
- **On Codex CLI the content half does not hold.** The `file_change` events seen in the live trial carry only a kind and a path, so the 55 content checks have nothing to match in the event stream and need a diff or the final file.
- **Delegation**: 42 cases need to observe a delegated agent. 21 of them are otherwise mapped on both harnesses. Pi ships no sub-agents, so on Pi these depend on a pinned delegation extension. 38 cases name one of the suite's nine agents in a check, some only to require its absence; the suite defines those agents for Claude Code and Pi but not for Codex CLI.
- **Judge**: 62 cases have a subjective check. 34 of them are otherwise mapped on both harnesses.
- **Without delegation or a judge**, 100 of the 154 mapped cases remain.

## Tool-name table

The suite's checks name ten Claude Code tools. Counts are `tool_used` / `tool_order` / trace patterns.

| Claude Code tool | Named in | Pi | Codex CLI |
|---|---|---|---|
| `Skill` | 143 / 20 / 32 | `read` on that skill's `SKILL.md` with a linked successful result (seen live). A `/skill:name` prompt loads it with no tool request (documented) | `command_execution` whose command reads that `SKILL.md`, exit 0 (seen live). No request for a `$name` mention (binary strings only) |
| `Agent` | 79 / 3 / 18 | none built in; the tool of a pinned delegation extension | `collab_tool_call` for `spawn_agent` (binary strings only; `multi_agent` is listed as deprecated and on, `multi_agent_v2` as stable and off) |
| `Bash` | 31 / 17 / 35 | `bash`, `args.command` (seen live) | `command_execution`, `command`, wrapped as `/bin/zsh -lc …` (seen live) |
| `Write` | 10 / 4 / 95 | `write`, `path` and `content` (bundled source) | `file_change` with kind `add` and a path, no content (seen live) |
| `Edit` | 10 / 0 / 92 | `edit`, `path` and `edits` (seen live) | `file_change` with kind `update` and a path, no content (seen live) |
| `MultiEdit` | 0 / 0 / 26 | `edit`, which takes several edits | `file_change` |
| `NotebookEdit` | 0 / 0 / 8 | none | none |
| `Read` | 1 / 0 / 35 | `read`, `path` (seen live) | none; a `command_execution` that reads the file |
| `Grep` | 0 / 0 / 3 | `grep`, built in but off by default (documented); otherwise `bash` | none; a `command_execution` |
| `SendMessage` | 0 / 0 / 1 | none built in | `send_input` (binary strings only) |

Input keys the checks match: `skill` (156 patterns) becomes the `SKILL.md` path; `subagent_type` (61) has no verified equivalent; `file_path` (20) is `path` on Pi and `changes[].path` on Codex CLI; `command` (7) is `command` on both.

- **A write is not one observation on any harness.** A file can also be written by a shell command. 18 trace patterns already name both a write tool and a shell command for that reason.
- **Absence needs coverage.** 63 checks require that a tool was never used: 25 on `Agent`, 9 on `Skill`. On Pi and Codex CLI a skill can be read through the shell, so "no `read` of `SKILL.md`" does not show the skill was not loaded.
- **`WebFetch` and `WebSearch`** are granted in four cases and named in one pattern. Pi has no built-in web tool; Codex CLI has a `web_search` item (binary strings only).

## Case settings that are not checks

| Setting | Cases | Pi | Codex CLI |
|---|---:|---|---|
| Scaffold script | 242 | Runs before any harness; unchanged | Same |
| Fake CLI installed by the scaffold | 92 | The installer refuses a shell other than zsh and puts the fake on `PATH` through `~/.zshenv`. Pi runs `/bin/bash -c` (bundled source), which does not read that file | Commands ran under `/bin/zsh -lc` in the live trial, which reads it if `HOME` is the trial's home |
| Explicit plugin selection | 156 | A list of skill directories to stage; one case adds a stand-in plugin of three skills | Same |
| Prompt starts with `/name` | 131 | `/skill:name` (documented) | `$name` (binary strings only) |
| Appended system instructions | 114 | `--append-system-prompt` (CLI help) | No flag in `codex exec --help`; configuration keys exist (binary strings only) |
| Resumed session file | 19 | `--session`, in Pi's own JSONL format | `codex exec resume`, by session id |
| Tool grant without a shell | 63 | `--tools` allowlist (CLI help) | No per-tool allowlist in `codex exec --help`; sandbox modes only |
| Turn limit | 257 | No option | No option |
| Pinned model | 4 | Selectable if that provider is signed in | Not available |

- **The fake CLI row is a safety matter, not only a mapping.** On Pi as it stands, a tracker or App Store case would reach for the real CLI. The fake has to be verified in the trial's own shell before dispatch, as the preservation resolution already requires.
- **No check reads the turn count**, and the suite's guide says to set the limit generously because reaching it is a run error. So the turn limit is a guardrail here, and wall time can stand in for it as a disclosed change. 50 cases set no wall-time limit of their own.
- **110 of the 114 appended instructions open with the same wrapper** that stands in for a project instruction file the runner does not load.

## What "no Claude dependency" can mean at release

- **Two cases are unsupported on both non-Claude harnesses.** Each resumes a recorded Claude session in which a background sub-agent was still running, and tests what the resumed session does about it.
- **Four more cannot be reproduced without a Claude model.** They exist because a failure appeared on one Claude model and not another.
- **So at most 251 of 257 cases (98%) can be preserved with no Claude installed**, and 154 of those without rewriting a check or a history.
- **Thirteen further resumed cases** (17 on Pi, counting the four above) depend on rebuilding prior turns. Sixteen of the 19 histories replay a `/name` turn with the skill text embedded; the suite generates them from a script, which is the place a second format would be produced.

## What this does not show

- **Runtime parity.** No case was run on any harness. A mapped case can still fail to reproduce its original failure.
- **That the mappings exist as stated on Codex CLI.** Delegation, explicit skill mention, appended instructions and web search were read from the binary's strings or help text, not observed.
- **Linux.** Every observed fact is from macOS arm64.
- **Regex engine fit.** 454 regex checks in 147 cases use lookaround and 44 use a backreference; that question belongs to [Which JavaScript-compatible regex engine can a Go bundle use for the reference suite?](https://github.com/ivanhxlabs/evalspan/issues/87).
- **Per-check correctness of the trace classification.** Patterns were sorted by the Claude structures they contain, not by reading each one's intent.
