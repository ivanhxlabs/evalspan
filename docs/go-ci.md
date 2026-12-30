# Go checks and timing evidence for [#220](https://github.com/ivanhxlabs/evalspan/issues/220#issuecomment-7871802104)

## What runs

The [Go workflow](../.github/workflows/go.yml) keeps its path filters. Lint (including vet, golangci-lint and govulncheck) and the dependency audit run on every trigger. Times below are observations, not required-check budgets.

| Event | Plain tests | Race detector | Cross-build |
| --- | --- | --- | --- |
| PR before | Ubuntu x86-64, macOS ARM64 | Ubuntu x86-64 | All four |
| `main` before, former weekly and manual | All four | Ubuntu x86-64, macOS ARM64 | All four |
| PR and `main` now | Ubuntu x86-64 `-short` (3 shards) | Ubuntu x86-64 focused | Deferred |
| Nightly (06:41 UTC) and manual `full` | All four | Ubuntu x86-64, macOS ARM64 | All four |

All four means Ubuntu 24.04 x86-64 and ARM64, macOS 15 ARM64 and Intel; builds target Linux and Darwin on both architectures. Nightly tests the latest `main`, not each merge. Use **Actions → Go → Run workflow → full** for a particular ref. Scheduled failures leave the original jobs red and list unsuccessful jobs by platform in the summary. Subscribe to Actions notifications for the repository.

- Every test job installs zsh where needed and, on Linux, `bubblewrap` and `socat` (Claude Code's sandbox needs both; the launch check blocks every Claude Code trial without them) with an AppArmor profile that lets only `/usr/bin/bwrap` create user namespaces: Ubuntu 24.04 blocks them by default, and Codex CLI's sandbox can't run a command without them. Each job verifies the exact [pinned harness versions](../tools/ci/harness-versions.env) after restoring the cache or installing on a miss. For a local install, give `tools/ci/harnesses.sh DIR` a new directory name under an existing parent. Use `tools/ci/harnesses.sh --verify DIR` for an existing installation. Only the offline fake service receives model calls. The [test driver](../tools/ci/test.sh) requires all three executables, Claude Code, Pi and Codex CLI, and checks race build metadata as well as passing `-race` to Go. Full test runs use a 20-minute package timeout (25-minute job limit); full race runs use a 25-minute package timeout (30-minute job limit) and set `GORACE=atexit_sleep_ms=0` on `evalspan` in `e2e`, while focused race runs keep the 15-minute package limit and default `evalspan` race settings.
- `-short` skips only `TestASetupScriptThatRunsPastTwoMinutesIsASetupError` beyond the existing non-root runner skip (`TestHomeOwnedByAnotherUserIsRefused`). Full jobs require the real timeout to pass. No plan, production limit, assertion or CLI boundary changed.
- [The exact race list](../tools/ci/race-tests.txt) covers simultaneous sign-in refresh, adapter removal during listing, setup background processes holding or redirecting output, setup process groups on normal exit and interruption, interrupted trial cleanup and cleanup failure, descendant pipes, terminal timeout and drain, and stopping on raw-output or changed-file storage failure. Every listed test must pass, not just match. All other race cases move to full runs. Add new recovery and concurrency tests here, including batch locks and crash/resume when built. `t.Parallel()` alone doesn't make a test a concurrency check.

## Actual events, separate from the experiment

Successful observations with the [#219](https://github.com/ivanhxlabs/evalspan/issues/219) timeout fix, one each, not medians. `createdAt` to `updatedAt` of the completed workflow includes queueing and setup. The PR and merge revisions have identical trees. The earlier failed 655-second job isn't a green baseline.

| Event | Revision / run | Workflow | Longest job | Other jobs (seconds) |
| --- | --- | ---: | --- | --- |
| PR | [ee93fbb](https://github.com/ivanhxlabs/evalspan/actions/runs/50522932790) | 558 s | Ubuntu race 554 s | Ubuntu 202, macOS 196, build 65, lint 49, audit 10 |
| `main` | [6430a75](https://github.com/ivanhxlabs/evalspan/actions/runs/50524047695) | 799 s | macOS race 795 s | Ubuntu race 577, Ubuntu 192, Ubuntu ARM 169, macOS 210, Intel 235, build 54, lint 48, audit 12 |

In that merge's [macOS race job](https://github.com/ivanhxlabs/evalspan/actions/runs/50524047695/job/155895529151), setup-go restored its cache, harness installation took 25 s, the build 19 s, the test step 735 s and `e2e` 731.203 s. Even the Ubuntu plain job spent 12 s installing harnesses and 10 s building. These individual observations motivate changing the job sets; they don't establish a speedup or a measured post-change blocker.

## Local diagnosis, not a workflow comparison

One diagnostic run on macOS ARM64, Go 1.27.5, Claude Code 2.1.352, `6430a75` binaries, `-count=1 -json` selecting the nine tests below together. All passed. A separate probe counted launches by putting a logging `exec` wrapper in front of each binary for one test at a time. Counts exclude grandchildren other than the scripted adapter. Parallel test times overlap; don't sum them.

| Test | Seconds | Observation |
| --- | ---: | --- |
| `TestUsageBeforeIncompleteEvidenceIsKeptWithAWarning` | 5.43 | 50 CLI + 50 scripted-adapter launches |
| `TestZeroCostMissingCostAndNoUsageStayApart` | 4.90 | 35 + 35 |
| `TestOverflowingUsageIsNotCalledMissing` | 4.92 | 35 + 35 |
| `TestNoUsageBeforeIncompleteEvidenceSaysSo` | 4.41 | 25 + 25 |
| `TestUnknownEstimateStatusStaysUnknown` | 4.10 | 20 + 20 |
| `TestRegexOnTheFinalAnswerMatchesAsJavaScriptDoes/runaway_search_is_a_grader_error` | 11.24 | A CLI process reached about one CPU core in process samples; the regex budget is 10 s. Not evidence of an idle drain. |
| `TestASimultaneousRefreshLeavesBothSignedIn` | 8.23 | The fake holds refresh for 4 s to force overlap. |
| `TestAModelThatNeverAnsweredIsNotReported` | 10.90 | Two refused-model trials, JSON and plain text. |
| `TestClaudeOversizedFinalResultInvalidatesEarlierAnswer` | 5.55 | Oversized offline output. |

The usage controls compare fresh runs with saved results in both formats. Neither process counts nor elapsed times isolate spawn cost, retries or waits. Keep the controls and budgets; investigate again on the hosted critical path before changing fixtures.

## Controlled manual comparison

No controlled results yet. With approval for runner minutes, use one fixed branch SHA containing the workflow. The `before` profiles reproduce the post-#219 job sets on the same tree as `after`, not a checkout of an older product. Both sides include identical timing output, skip guards and lint controls. The `after` profiles reproduce the same quick path but get separate samples. Use the same ref, runners, fixtures, Go and harness pins, Node 24, `-count=1` and cache policy throughout. No test-result caching. Record runner image and Node patch changes, Go and harness cache hits/misses and any other drift from the setup logs; don't silently pool incompatible runs.

1. For `pr`, alternate `before-pr`, `after-pr` at least five times. Repeat separately with `before-main`, `after-main`. Dispatch **one at a time** using `gh workflow run go.yml --ref BRANCH -f profile=PROFILE`. Wait for completion before the next dispatch; record every run ID in order, even failures. Continue alternating until each side has five green observations. Don't rerun an attempt or mix revisions.
2. From the repository with authenticated `gh` and Python 3.9+, run `python3 tools/ci/timings.py RUN_ID ... > pr.md` with the PR series, then separately for `main`. Check exit status. Publish both tables with the run links, cache notes and exclusions. Failures, timeouts and cancellations aren't green samples. The script reads Actions metadata and `CI_TEST` lines from the logs, so run before logs expire. A missing log isn't a zero. The report lists each job's cache path and times cache lookup or restoration separately from installation (miss) and verification of cached binaries (hit). Only executed steps contribute to medians; mixed samples list the skip count.
3. Compare whole workflows first, then unchanged jobs, install/build/test steps and matching passed tests by runner and race mode. `not run` and `skipped` are coverage changes, not speedups. Go reports active test time, excluding parallel pauses; a parent may round to zero while children run. Don't claim a reduction within the noise. For each missed 100× target, report the ratio and seconds above target, name measured blockers on the critical path and link a follow-up issue per blocker.
4. Separately link the actual PR, first successful merge push and successful scheduled nightly to #220 with their timings and coverage. Confirm failure reporting against a failed attempt as well. Reference #220 without auto-closing it; keep it open until the evidence is attached.

## Local Ubuntu 24.04 sandbox runner and pre-push gate

macOS Seatbelt and Linux Bubblewrap enforce filesystem and process isolation differently, so changes touching sandbox, filesystem isolation, process lifecycle, harness launch, launch-check code or tests, OS-specific files (`*_linux.go`, `*_darwin.go`), or Linux runner/harness CI scripts require two-platform verification before pushing.

- **One-time online provisioning (`mise run setup-linux`)**: on macOS, [setup-linux.sh](../tools/ci/setup-linux.sh) provisions a reusable native-architecture Ubuntu 24.04 Lima VM from [lima-ubuntu-24.04.yaml](../tools/ci/lima-ubuntu-24.04.yaml) (`aarch64` on Apple Silicon, `x86_64` on Intel; `mounts: []` so host home folders and credentials stay outside the VM). Inside the VM it applies [linux-sandbox.sh](../tools/ci/linux-sandbox.sh) (`zsh`, `bubblewrap`, `socat`, `/etc/apparmor.d/bwrap`), installs pinned Go (from `go.mod`) and Node (from `mise.toml`), installs and verifies pinned offline harnesses via [harnesses.sh](../tools/ci/harnesses.sh), and populates `GOMODCACHE`. On native Ubuntu, install Git and Python 3, run `tools/ci/linux-sandbox.sh` for the sandbox prerequisites and `mise install go node` for the pinned tools. `mise run setup-linux` then checks prerequisites, installs or verifies the harnesses and downloads Go modules without Lima.
- **Offline Linux execution (`mise run test-linux [SELECTOR]`)**: [test-linux.sh](../tools/ci/test-linux.sh) and [linux-run-inner.sh](../tools/ci/linux-run-inner.sh) run strictly offline (`GOPROXY=off`, `GOTOOLCHAIN=local`, no live model providers or real sign-in). Every run prints the Git revision, OS, architecture, kernel, tool/harness versions, and an explicit coverage note whenever local coverage is `linux/arm64` rather than CI's `linux/amd64` PR runner. It runs CI's Bubblewrap smoke check (`bwrap --unshare-all --die-with-parent --ro-bind / / true`), verifies all three pinned harnesses with `tools/ci/harnesses.sh --verify`, runs a real offline harness control against the loopback fake model service, and runs any focused selector through `tools/ci/testcheck --mode selected`. Without a selector, the Claude control and both #306 Codex regressions must each pass. A subtest selector needs a matching child, not just a passing parent. Missing `limactl`, unprovisioned VMs, blocked user namespaces, missing harnesses, unmatched selectors, and any skipped test all fail nonzero — stand-ins and skips never count as passing sandbox coverage.
- **Two-platform pre-push gate (`mise run check-before-push`)**: [check-before-push.sh](../tools/ci/check-before-push.sh) requires a clean Git working tree so both platforms test the exact same revision, runs `git diff --check <base>...HEAD` and `tools/ci/check.sh` (`mise run check`), maps changed paths deterministically with [diffmap](../tools/ci/diffmap/main.go) (with `--base REF`, `--selector PATTERN`, and `--require-linux` overrides), and runs affected tests from archives of the pinned commit on both platforms when required. It classifies both sides of renames, rechecks the checkout before accepting results and requires Ubuntu 24.04 in the guest. Exploratory native Linux runs on other distributions do not satisfy the gate. It prints exact commands, Git revision, platforms (with architecture), skips, and failures, and fails closed if any required check fails, skips, or is unavailable. If a required platform is unavailable, stop and request an explicit maintainer decision before pushing.

## Failure-triage playbook

When a CI job or pre-push gate fails, classify the failure before changing code or re-running jobs. **A green retry alone is never evidence of a fix.**

### 1. Separate provisioning failures from test failures

Inspect which step exited nonzero before touching test code:

- **Harness installation or tool download failure** (for example, npm returning `ETARGET`, `E404`, or `E5xx` during `tools/ci/harnesses.sh` on a cache miss, or a network error during `mise run setup-linux`): `tools/ci/harnesses.sh` already retries bounded transient npm errors up to 3 attempts on cache miss and fails immediately on non-transient errors (such as missing lockfiles or version mismatches). Reproduce locally with `tools/ci/harness-controls.sh` or `tools/ci/harnesses.sh --verify DIR`. Only bounded transient installation errors warrant a retry; never retry a failing Go assertion to make CI green.
- **Test or launch-check failure** (the harness verified cleanly and `go test` failed): keep the exact failing commit SHA and move to reproduction below.

### 2. Reproduce at the exact failing revision and compare with the last passing revision

1. Check out the exact failing commit (or pass `--rev <failing-sha>` to `mise run test-linux`) and run the single failing test with `-count=1` on the same platform where it failed.
2. Compare against the last passing revision under identical conditions (same OS, architecture, Go version, pinned harnesses, and offline fake model service):

   ```sh
   mise run test-linux --rev <last-passing-sha> '^TestCodexGitWritableExceptHooksAndConfig$'
   mise run test-linux --rev <failing-sha> '^TestCodexGitWritableExceptHooksAndConfig$'
   ```

3. If the test passes on macOS and fails on Ubuntu 24.04 at the same revision, treat it as a **platform-specific difference** (for example, macOS Seatbelt child-override rules vs Linux Bubblewrap bind mounts or AppArmor user namespaces). Fix the underlying isolation or launch-check logic and verify both platforms at the same commit with `mise run check-before-push`.

### 3. Diagnose intermittent failures

If a test fails once and passes on an immediate single rerun at the same revision, do not assume it was a flake and move on:

1. Repeat the single test in isolation at the failing revision with `--count 10` (and separately under `--race`), using the same offline runner:

   ```sh
   mise run test-linux --count 10 --rev <failing-sha> '^TestExampleFlakyCase$'
   mise run test-linux --race --count 10 --rev <failing-sha> '^TestExampleFlakyCase$'
   ```

2. Compare the same `--count` against `<last-passing-sha>` under identical conditions (`test-linux` uses the current checkout's Go, Node and harness pins, runner and `testcheck` against the archived target source, even if its `mise.toml` predates the Node pin).
3. Inspect failure output for timing races, leftover processes, concurrent `bwrap` contention, or non-deterministic ordering. Record the failure rate (`k/N`), root cause, and fix; a single green retry is not evidence that an intermittent bug is fixed.

### 4. Reproducible triage example (illustrative walk-through)

This illustrative walk-through uses the real failure modes documented in [#307](https://github.com/ivanhxlabs/evalspan/issues/307) (from [#306](https://github.com/ivanhxlabs/evalspan/pull/306)) together with placeholder revisions (`<sha>`, `<failing-sha>`, `<last-passing-sha>`) and example counts to show how to separate the three failure classes:

- **Example scenario A (harness installation / provisioning failure)**: `Install the pinned harnesses` exits nonzero with `npm error code E404` or `ETARGET` on a transitive package during an upstream registry publish wave (as occurred on [#306](https://github.com/ivanhxlabs/evalspan/pull/306)). Because `tools/ci/harnesses.sh` exits before `go build` or `go test` runs, this is a provisioning failure rather than a test regression. Confirm `tools/ci/pi/package-lock.json` matches `tools/ci/harness-versions.env` via `tools/ci/versions.sh` and `tools/ci/harness-controls.sh`; rely only on bounded transient installation retries on cache miss rather than editing product tests.
- **Example scenario B (platform-specific behavior)**: on `ubuntu-24.04`, `TestCodexGitWritableExceptHooksAndConfig` (`--template=` subtest) stops during launch check and `TestCodexFileOnlyCheckProbesSiblingImage` fails to block a readable sibling image, while macOS passes at the same SHA (as recorded on [#306 at `5afdc00`](https://github.com/ivanhxlabs/evalspan/actions/runs/52711622403/job/163135023908)). Reproduce offline on Ubuntu 24.04 with `mise run test-linux --rev 5afdc00 '^(TestCodexGitWritableExceptHooksAndConfig|TestCodexFileOnlyCheckProbesSiblingImage)$'` and compare against `<last-passing-sha>` (trying a container without user namespaces instead fails the `bwrap --unshare-all --die-with-parent --ro-bind / / true` smoke check nonzero, proving that environment cannot test Codex's sandbox). Fix the underlying `.git/hooks` mount handling or Bubblewrap deny rule, confirm both tests and their opposite-outcome controls pass on both macOS and Ubuntu 24.04, then run `mise run check-before-push`.
- **Example scenario C (intermittent failure, illustrative)**: a test fails once under parallel load and passes on one immediate rerun. Repeat it in isolation at `<failing-sha>` and `<last-passing-sha>` with `mise run test-linux --count 10 --rev <sha> '^TestExampleFlakyCase$'` and `--race`; for example, reproducing `k/10` failures at `<failing-sha>` vs `0/10` at `<last-passing-sha>` isolates the regression. Fix the race or teardown leak, verify `10/10` passes after the fix, and add concurrency or recovery regressions to [race-tests.txt](../tools/ci/race-tests.txt).
