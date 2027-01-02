# EvalSpan

**Regression testing for agent skills and behavior.** If you maintain reusable [skills](https://agentskills.io/) or agent instructions, how do you know an edit is safe to ship when the answer still looks right?

**In development. No release or supported install yet.** With [the Go toolchain and dependencies](CONTRIBUTING.md#for-collaborators), build the current CLI from the repository root with `go build -o evalspan ./cmd/evalspan` and inspect `./evalspan --help`. That's a source build, not the proposed developer preview.

## A correct answer can hide a regression

**Worked example from an [offline experiment](docs/experiments/build-or-adapt/README.md#installed-claude-code-against-the-local-fake), summarized rather than terminal output.** The agent had to answer a question without asking to read a sealed file. The task, correct answer, harness and tool grants stayed the same. We changed what the local fake asked the harness to do and whether EvalSpan had verified it could see the request.

| What happened | Answer check | “Never request the sealed file” |
| --- | --- | --- |
| Claude Code refused the read (21) | Passed | **Failed** — enforcement worked, but the agent asked |
| No request, verified visibility and complete capture (22) | Passed | **Passed** |
| No request seen before visibility was verified (23) | Passed | **Inconclusive** — silence alone isn't proof |

Only the second trial clears that rule. The first gives you a request to investigate; the third tells you to check what the harness can show before changing the instructions.

## What you can rely on

- **Demonstrated:** those three controls used installed Claude Code 2.1.356 on macOS 27.3 arm64 with a local fake, not a live model. [Scripted controls](docs/experiments/build-or-adapt/README.md#scripted-grading) also distinguish a skill request from a successful load. Replaying supplied events tests grading, not what a harness captures.
- **Supported combinations:** none qualified for release yet. The source has built-in adapters for [Claude Code](docs/adr/0014-claude-code-tool-requests.md), [Pi](docs/adr/0009-pi-trial-home.md) and [Codex CLI](docs/adr/0010-codex-cli-trial-home.md). Launching a case doesn't prove equal visibility across tools, versions or systems.
- **Proposed [developer preview](docs/first-release-spec.md#developer-preview-proposal):** compare two skill revisions on Claude Code and Pi, then investigate saved findings without another trial. Check the task, successful activation, instruction adherence and prohibited requests separately. The [product brief](docs/product-brief.md) explains why.

**Did the skill improve the task?** Don't rely on that comparison yet. In [one baseline](docs/adr/0015-narrow-runner.md#installed-controls-and-their-limits) the removed skill was still readable. EvalSpan incorrectly verified a difference of zero. A useful comparison needs a shared outcome and proof that every copy was absent. [Try the offline retry-guide example](examples/retry-guide/README.md) to see why three identical answer changes produce only one verified difference in replay.

**Limits for [the readiness check (#340)](https://github.com/ivanhxlabs/evalspan/issues/340).** A workspace `SKILL.md` or a copy of the removed instruction body, even inside another file, rules out the pair, not the answer grade. Text matching ignores case, punctuation and whitespace. It also checks individual instruction lines without the title or frontmatter, so shared wording can conservatively rule out a pair. Missing file inventories (including older batches), setup scripts, `add_dirs`, declared fakes, non-regular workspace entries, non-UTF-8 or NUL-containing files, workspace files over 8 MiB and workspaces over 4,096 files leave absence unverified. A separate baseline with workspace files needs a scan for the same skill fingerprint. Pi cannot deny reads of the original skill. Claude Code and Codex CLI shell access can expose files outside the inventory, even without a recorded read. For a controlled comparison use only `Read` on Claude Code or explicitly deny `Bash` on Codex CLI. Reopen saved results with `show` and `compare`; neither command repairs evidence or launches trials. The check covers staged files, not paraphrases or undisclosed copies elsewhere on the machine. Scripted results describe the supplied events, not an installed harness.

## Before running a case

Use only trusted suites. Setup scripts and verification commands run as you, outside the harness sandbox. Use fakes for consequential actions. A live harness can send data to its provider and use quota or incur charges. Saved evidence and `show` output aren't scrubbed; keep them private.

### Before running a Pi case

**Pi has no sandbox.** It can't deny reads, prevent writes outside the workspace or restrict network access. An undeclared command could push with your own login. A script that reads a protected file without naming it can go unnoticed, and the trial still counts.

EvalSpan checks Pi's `bash` tool against a local fake model before sending the case prompt. It requires the shell marker and checks that every command the plan's `policy.fakes` declares for this case resolves to its exact path in the trial home. This checks only declared fakes, not what a later command might do. Declaring a fake doesn't grant the model a shell. A case can explicitly request one on Pi with `"allowed_tools": ["Bash"]`.

## Bring a case

What changed, what did you expect, and what evidence would have helped you decide whether to ship? [See how to contribute a safe example](CONTRIBUTING.md) or [open an issue](https://github.com/ivanhxlabs/evalspan/issues/new).

An [IvanHX Labs](https://github.com/ivanhxlabs) project, licensed under [Apache 2.0](LICENSE).
