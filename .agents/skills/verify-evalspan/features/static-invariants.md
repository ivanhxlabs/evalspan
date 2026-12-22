# Static test-boundary and strict-decoding invariants

A maintainer runs `tools/ci/lint.sh` (directly, through `.githooks/pre-push`, through `mise run check`, or in CI) and gets deterministic AST checks enforcing two recurring invariants: every `*_test.go` outside `tools/` lives under `e2e/` without importing `internal/`, and packages under `internal/` and `cmd/` use `internal/strictjson` instead of raw `encoding/json` decoding outside an explicit, documented allowlist.

## Sub-features

- `lint-wired`: `tools/ci/lint.sh` (and therefore `.githooks/pre-push` and the `Lint` job in `.github/workflows/go.yml`) runs `go run ./tools/ci/invariants`. Adding a violation in a disposable copy of the checkout causes `tools/ci/lint.sh` and `.githooks/pre-push` to fail non-zero, while the unmodified copy exits 0.
- `negative-controls`: `tools/ci/invariants-controls.sh` exercises both checks against clean and violating temporary repositories (root/internal/cmd `*_test.go`, direct/aliased/non-test/build-tagged `e2e/` imports of `internal/`, direct/aliased/dot-imported/function-value `json.Unmarshal`, `json.NewDecoder`, `encoding/json/v2`, non-allowlisted files inside mixed packages such as `internal/compat/store.go` and `internal/claudecode/claudecode.go`, and fail-closed missing `go.mod`/empty/syntax-error cases) and exits 0.
- `existing-codebase-clean`: `go run ./tools/ci/invariants` and `tools/ci/lint.sh` exit 0 on the repository checkout with zero false positives, and `go run ./tools/ci/invariants --list-allowlist` prints each allowlisted path, symbol set and reason.

## How to get to it (user POV)

Stage any new files so tracked-file linters see them, then run `tools/ci/lint.sh` and `tools/ci/invariants-controls.sh` from the repository root (or push with `.githooks/pre-push` enabled).

## Driving it with verify.sh

Preconditions: launch and doctor from the checkout being verified (`verify.sh launch`, `verify.sh doctor "$RUN"`). Run the commands below with the repository checkout under test as the working directory (at baseline, a disposable clean worktree at merge-base; at head, the current checkout with all new files staged or committed).

- `lint-wired`: run `tools/ci/lint.sh` and `.githooks/pre-push` from the checkout root and require exit `0`. Then copy the checkout to a disposable temporary directory (including `.git`), add a violating `internal/plan/boundary_test.go` and confirm `tools/ci/lint.sh` exits non-zero naming `internal/plan/boundary_test.go` (at baseline it does not fail on this violation); remove that file, add a violating `internal/plan/raw_json.go` calling `json.Unmarshal`, and confirm `.githooks/pre-push` exits non-zero naming `internal/plan/raw_json.go` (at baseline it does not fail on this violation). Inspect `.github/workflows/go.yml` to confirm the `lint` job calls `tools/ci/lint.sh` and `tools/ci/invariants-controls.sh` (label workflow inspection as source review; hosted Actions runs are outside this local skill).
- `negative-controls`: run `tools/ci/invariants-controls.sh` from the checkout root (report absent at baseline if the script does not exist) and require exit `0`.
- `existing-codebase-clean`: run `go run ./tools/ci/invariants` (report absent at baseline if the package does not exist) and `tools/ci/lint.sh` on the unmodified checkout and require exit `0` with no violations. Run `go run ./tools/ci/invariants --list-allowlist` and confirm each allowlisted wire-format translator and helper prints its path, allowed symbols and reason. Run `tools/ci/shellcheck.sh` and `tools/ci/private-paths.sh` with new files staged and require exit `0`.

## Gotchas

- `tools/ci/invariants` walks the filesystem directly rather than `git ls-files`, so untracked violations are caught immediately; `tools/comments`, `tools/ci/shellcheck.sh` and `tools/ci/private-paths.sh` still inspect tracked files via `git ls-files`, so stage new files before running `tools/ci/lint.sh`.
- When testing violations in a disposable copy of the checkout, run `gofmt` on the injected Go file (or keep it gofmt-clean and comment-free) so `tools/ci/lint.sh` reaches `go run ./tools/ci/invariants` instead of stopping earlier at `gofmt` or `tools/comments`.
- Passing `tools/ci/lint.sh` and `tools/ci/invariants-controls.sh` locally proves the local CLI/hook behavior; hosted GitHub Actions execution on pull requests requires Actions itself.
