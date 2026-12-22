# Go CI coverage

A maintainer sees which offline CLI behaviors run on a push and which need the full matrix. Local controls exercise the shared execution helper (`tools/ci/test-lib.sh`), the unified stdlib-only Go result checker (`tools/ci/testcheck`), both CI drivers (`tools/ci/test.sh` and `tools/ci/check.sh`) and the nightly summary formatter, not GitHub's scheduler.

## Sub-features

- `ci-controls`: the removed `jq` filter is absent, `tools/ci/test.sh` runs without `jq`, and both `tools/ci/check.sh` and `tools/ci/test.sh` share `tools/ci/test-lib.sh` and `tools/ci/testcheck`. `tools/ci/test-controls.sh` and `tools/ci/check-controls.sh` pass offline and prove paired opposite-outcome controls for complete vs missing results, `-race=true` metadata present vs missing in both drivers, valid local harness absence accepted locally and rejected by hosted CI, exact vs mismatched skip reasons in hosted modes, rejection of unexpected skips in any package, strict stream invariants (malformed JSON, empty streams, `WARNING: DATA RACE`, `fail`/`build-fail`, duplicate terminal events), exact `CI_TEST` / package / `CI_COUNT` formatting, and nightly failure summary formatting.
- `ci-workflow`: `.github/workflows/go.yml`'s `lint` job runs both `tools/ci/test-controls.sh` and `tools/ci/check-controls.sh` while preserving existing job timeouts; `tools/ci/shellcheck.sh` and `tools/ci/private-paths.sh` pass with no stale references to the removed `jq` filter or old standalone race checker in docs or recipes.
- `ci-cli`: the built CLI enforces the real setup deadline and preserves sign-in during concurrent refresh.
- `ci-hosted`: event routing, actual race builds and coverage, Actions notifications, controlled and real-event timing tables, 100× targets, blocker issues and post-merge evidence are outside this CLI skill.

## How to get to it (user POV)

Use the [Go workflow and comparison instructions](../../../../docs/go-ci.md) for hosted evidence. Don't dispatch, push, spend runner minutes or modify issues as part of this recipe.

## Driving it with verify.sh

Preconditions: launch and doctor from the checkout being verified. In a disposable baseline worktree, copy only the head `scripts/verify.sh` over its baseline counterpart before launch. The driver builds from the root relative to its own location, and the old driver kills the terminal at 120 seconds, before the CLI can report its setup deadline. Use separate runs for the setup and Claude fixtures.

- `ci-controls`: from the repository root, run `tools/ci/test-controls.sh` and `tools/ci/check-controls.sh` offline through `verify.sh exec` with `go` and `jq` on `PATH` and sandbox-local `GOCACHE` / `GOPATH`:
  - `verify.sh exec "$RUN" test-controls -- /usr/bin/env PATH="$RUN/bin:$(dirname "$(command -v go)"):$(dirname "$(command -v jq)"):/usr/bin:/bin" GOCACHE="$RUN/sandbox/go-build" GOPATH="$RUN/sandbox/gopath" "$PWD/tools/ci/test-controls.sh"`
  - `verify.sh exec "$RUN" check-controls -- /usr/bin/env PATH="$RUN/bin:$(dirname "$(command -v go)"):/usr/bin:/bin" GOCACHE="$RUN/sandbox/go-build" GOPATH="$RUN/sandbox/gopath" "$PWD/tools/ci/check-controls.sh"`
  Require exit 0 for both (if `check-controls.sh` doesn't exist at baseline, report it absent). Verify the removed `jq` filter and old standalone race checker directory are absent, `tools/ci/test-lib.sh` and `tools/ci/testcheck/main.go` exist, `tools/ci/test.sh` has no `jq` call, and both `tools/ci/check.sh` and `tools/ci/test.sh` source `test-lib.sh` and run `./tools/ci/testcheck`. For visible nightly formatter evidence, pipe `{"jobs":[{"name":"Lint","conclusion":"success"},{"name":"Race detector on macos-15","conclusion":"failure"},{"name":"Cross-build","conclusion":"skipped"}]}` via `verify.sh exec "$RUN" summary -- /usr/bin/env PATH="$RUN/bin:$(dirname "$(command -v jq)"):/usr/bin:/bin" GITHUB_STEP_SUMMARY="$RUN/evidence/summary.md" /bin/sh -c 'printf "%s\n" "$1" | "$2"' sh "$JSON" "$PWD/tools/ci/nightly.sh"` with `JSON` set to that string. Inspect `summary.md` for the heading `Nightly Go jobs without a successful result`, the failed race job, `Cross-build: skipped` and no Lint. This is a formatter control, not a failed scheduled workflow.
- `ci-workflow`: inspect `.github/workflows/go.yml` (`lint` job steps and all `timeout-minutes` values) and confirm `lint` runs both `tools/ci/test-controls.sh` and `tools/ci/check-controls.sh` while job timeouts (`lint: 15`, `audit: 10`, `build: 15`, `test: 20`, `race: 20`, `nightly-failures: 5`) are preserved. Run `tools/ci/shellcheck.sh` and `tools/ci/private-paths.sh` (with new files staged) and confirm `git grep` finds no references to the removed `jq` filter or old standalone race checker across tracked files.
- `ci-cli`: use **Setup order and failure** and **Preview lists setup scripts** in [Case files](./case-files.md), including the `sleep 125` timeout and successful control. For setup descendants, repeat the successful setup with `sleep 30 &` and then `sleep 30 >/dev/null 2>&1 &` before its last line. Both trials must complete without waiting for the sleeper (under 20 s). For adapter removal during listing, register a `first` shell adapter and a `second` scripted one as in [List adapters](./adapter-list.md). After registration change `first` to call the absolute sandbox `evalspan adapter remove second` before printing its original description. `adapter list` must show `first`, omit `second` and add no launch to the second adapter's log. Use **cc-refresh** in [Claude Code](./claude-code.md) only against the fake service. Report the prompt, exit, trial outcome and fake logs.

## Gotchas

- The skill's `exec` records the child's exit in the evidence directory. Its own exit isn't the result.
- `tools/ci/test.sh` does not require `jq`, but `tools/ci/test-controls.sh` also runs `tools/ci/nightly.sh` controls, so `jq` must be on `PATH` when invoking `tools/ci/test-controls.sh`.
- Neither CLI success nor the result controls prove that Actions ran a test on a particular platform. Report `ci-hosted` criteria out of reach, not passed on local evidence.
