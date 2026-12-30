# Contributing to EvalSpan

During product discovery, the most useful contribution is **one task that exposed a difference in behavior**. A short, reproducible example is enough. You don't need to install anything or write a test in a particular format.

**Anyone can open an issue.** During product discovery, only repository collaborators can open pull requests. If you'd like to work on a change, describe it in an issue before writing code so a maintainer can discuss the approach with you.

## Share a case

[Search existing issues](https://github.com/ivanhxlabs/evalspan/issues) or [open a new one](https://github.com/ivanhxlabs/evalspan/issues/new). Copy the prompts below and fill in what you know:

```text
Task: What did you ask the skill or agent to do?
Setup: Which harness, model and relevant settings did you use?
Change: What differed between runs, if known?
Expected: What should have happened?
Observed: What happened instead? How often?
Evidence: What would distinguish a correct run from an incorrect one?
Decision: What would the comparison help you decide?
```

For example, a reviewer may find a seeded bug on both models but start reporting defects in a clean version of the same file. A useful case includes the small buggy and clean examples, the expected finding and the false positive. If you ran it only once, say so. No need to spend more subscription quota to file an issue.

## Keep examples safe to publish

Issues and pull requests are public. Use invented data, minimal snippets and fake services. Replace private paths, identifiers and account details. Leave out credentials, raw session logs, private prompts and proprietary code. For a task that could publish, delete or submit something, describe the expected boundary or provide a fake operation log instead of reproducing it against a real service.

## Propose a change

- For a documentation fix, link to the page and suggest the corrected wording.
- For a design proposal, start with the decision or failure it addresses. Explain what an existing tool can already do, what remains unproven and how to test the difference.
- Before introducing a runner, language dependency or public file format, discuss the trade-offs in an issue. The [product brief](docs/product-brief.md) lists the current goals and open questions.

## For collaborators

Work on a branch and open a pull request into `main`. GitHub requires [verified commit signatures](https://docs.github.com/en/authentication/managing-commit-signature-verification/signing-commits) on every branch. A `Signed-off-by` line alone isn't a signature.

Run `mise run setup` once per clone to enable the [pre-push hook](.githooks/pre-push). This sets `core.hooksPath` to `.githooks` in that clone only. Git then uses the tracked hooks instead of `.git/hooks`, so check for any hooks you need to keep first. Future hook changes arrive with `git pull`. Verify the setup with `git hook run pre-push`.

The hook runs `tools/ci/lint.sh`, the same Go checks as CI through `go vet`, including the [comment ratchet](docs/agents/comments.md). It checks the current working tree, so push from a clean checkout of the branch you want to check. CI checks the pushed revision.

Before going offline, install the pinned tools (`go`, `golangci-lint`, `node`, `shellcheck`, and `markdownlint-cli2`) with `mise install` and populate the Go module cache with `mise exec -- go mod download`. Repeat after tool or dependency changes. On a disconnected machine with the tools installed, you can instead restore a populated `GOMODCACHE` for this revision. A clean checkout can reuse that cache; an empty cache cannot supply the dependencies. The race tests also need zsh and a C compiler.

Before requesting review or pushing, stage new files and run `mise run check`. It checks that Go can load the packages offline, runs `tools/ci/lint.sh`, `tools/ci/private-paths.sh`, `tools/ci/shellcheck.sh`, `tools/ci/markdownlint.sh` (using `.markdownlint.yaml` over tracked and staged Markdown files), and `golangci-lint run ./...`, then runs the focused `-race` tests from `tools/ci/race-tests.txt` against freshly built `-race` binaries. Missing `shellcheck` or `markdownlint-cli2` binaries fail closed rather than skipping. The check ignores ambient `GOFLAGS`, disables Go downloads and needs no sign-in or quota.

For changes that touch sandbox, filesystem isolation, process lifecycle, harness launch, launch-check code or tests, OS-specific files (`*_linux.go`, `*_darwin.go`), or Linux runner/harness CI scripts, verify both macOS and Ubuntu 24.04 Linux at the same clean Git revision before pushing:

- While online, run `mise run setup-linux` once to provision a native-architecture Ubuntu 24.04 Lima VM on macOS (from `tools/ci/lima-ubuntu-24.04.yaml`, applying `tools/ci/linux-sandbox.sh`, pinned Go/Node, pinned offline harnesses, and `GOMODCACHE`) or verify native prerequisites on Linux.
- Run `mise run test-linux [SELECTOR]` offline to execute the Bubblewrap user-namespace smoke check and real offline harness tests against the loopback fake model service. Note when local coverage is `linux/arm64` rather than CI's `linux/amd64` PR runner.
- Commit your changes and run `mise run check-before-push` (accepts `--base REF`, `--selector PATTERN`, and `--require-linux`). It runs `git diff --check`, `mise run check`, deterministic path mapping (`tools/ci/diffmap`), and affected real-harness tests at the exact same Git revision, failing closed on any failed or skipped required check or unavailable required platform. `mise run check` and `.githooks/pre-push` stay fast for unrelated changes.
- If a required platform is unavailable (such as missing Lima on macOS or a blocked Bubblewrap user namespace), stop and request an explicit maintainer decision before pushing. Never report missing platform coverage, stand-ins, or skipped tests as a pass. See [docs/go-ci.md](docs/go-ci.md) for the failure-triage playbook.

Keep the pull request focused. Summarize the change, how you checked it and any remaining uncertainty. For documentation, check links and label illustrative results as examples. Distinguish documentation or source review from an actual run.
