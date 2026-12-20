# Go CI coverage

A maintainer sees which offline CLI behaviors run on a push and which need the full matrix. Local controls can exercise the result checks and summary formatter, not GitHub's scheduler.

## Sub-features

- `ci-controls`: a green package with no selected race test, an omitted or skipped selection, missing offline checks and missing full-suite setup results are rejected. A failed nightly report identifies the unsuccessful jobs.
- `ci-cli`: the built CLI enforces the real setup deadline and preserves sign-in during concurrent refresh.
- `ci-hosted`: event routing, actual race builds and coverage, Actions notifications, controlled and real-event timing tables, 100× targets, blocker issues and post-merge evidence are outside this CLI skill.

## How to get to it (user POV)

Use the [Go workflow and comparison instructions](../../../../docs/go-ci.md) for hosted evidence. Don't dispatch, push, spend runner minutes or modify issues as part of this recipe.

## Driving it with verify.sh

Preconditions: launch and doctor from the checkout being verified. In a disposable baseline worktree, copy only the head `scripts/verify.sh` over its baseline counterpart before launch. The driver builds from the root relative to its own location, and the old driver kills the terminal at 120 seconds, before the CLI can report its setup deadline. Use separate runs for the setup and Claude fixtures.

- `ci-controls`: from the repository root, `verify.sh exec "$RUN" controls -- /usr/bin/env PATH="$RUN/bin:$(dirname "$(command -v jq)"):/usr/bin:/bin" "$PWD/tools/ci/test-controls.sh"`. Require exit 0. If that entry point doesn't exist at baseline, report it absent. For visible evidence, pipe `{"jobs":[{"name":"Lint","conclusion":"success"},{"name":"Race detector on macos-15","conclusion":"failure"},{"name":"Cross-build","conclusion":"skipped"}]}` via `verify.sh exec "$RUN" summary -- /usr/bin/env PATH="$RUN/bin:$(dirname "$(command -v jq)"):/usr/bin:/bin" GITHUB_STEP_SUMMARY="$RUN/evidence/summary.md" /bin/sh -c 'printf "%s\n" "$1" | "$2"' sh "$JSON" "$PWD/tools/ci/nightly.sh"` with `JSON` set to that string. Inspect `summary.md` for the heading `Nightly Go jobs without a successful result`, the failed race job, `Cross-build: skipped` and no Lint. This is a formatter control, not a failed scheduled workflow.
- `ci-cli`: use **Setup order and failure** and **Preview lists setup scripts** in [Case files](./case-files.md), including the `sleep 125` timeout and successful control. For setup descendants, repeat the successful setup with `sleep 30 &` and then `sleep 30 >/dev/null 2>&1 &` before its last line. Both trials must complete without waiting for the sleeper (under 20 s). For adapter removal during listing, register a `first` shell adapter and a `second` scripted one as in [List adapters](./adapter-list.md). After registration change `first` to call the absolute sandbox `evalspan adapter remove second` before printing its original description. `adapter list` must show `first`, omit `second` and add no launch to the second adapter's log. Use **cc-refresh** in [Claude Code](./claude-code.md) only against the fake service. Report the prompt, exit, trial outcome and fake logs.

## Gotchas

- The skill's `exec` records the child's exit in the evidence directory. Its own exit isn't the result.
- Neither CLI success nor the result controls prove that Actions ran a test on a particular platform. Report `ci-hosted` criteria out of reach, not passed on local evidence.
