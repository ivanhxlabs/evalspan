# Static test-boundary and strict-decoding invariants

`tools/ci/lint.sh` checks that `*_test.go` files live under `e2e/` or `tools/`, that no Go file under `e2e/` imports EvalSpan's `internal/` packages, and that `internal/` and `cmd/` use `internal/strictjson` for decoding outside a documented allowlist.

## Sub-features

- `lint-wired`: `tools/ci/lint.sh` (and therefore `.githooks/pre-push` and the `Lint` job in `.github/workflows/go.yml`) runs `go run ./tools/ci/invariants`. Adding a violation in a disposable copy of the checkout causes `tools/ci/lint.sh` and `.githooks/pre-push` to fail non-zero, while the unmodified copy exits 0.
- `negative-controls`: `tools/ci/invariants-controls.sh` runs the built checker on temporary repositories. It expects exit `0` for allowed code (including JSON v2 type references), `1` with the location and rule for violations (including a compiled `e2e/testdata` helper importing `internal/`), and `2` for inspection errors such as invalid Go syntax.
- `existing-codebase-clean`: `go run ./tools/ci/invariants` and `tools/ci/lint.sh` exit 0 on the repository checkout with zero false positives, and `go run ./tools/ci/invariants --list-allowlist` prints each allowlisted path, symbol set and reason.

## How to get to it (user POV)

Stage new files so tracked-file linters see them. For the full local suite, run both `tools/ci/lint.sh` and `tools/ci/invariants-controls.sh` from the repository root. CI runs them as separate steps. The pre-push hook runs only `tools/ci/lint.sh`.

## Driving it with verify.sh

Preconditions: launch and doctor from the checkout being verified (`verify.sh launch`, `verify.sh doctor "$RUN"`). Run the commands below with the repository checkout under test as the working directory (at baseline, a disposable clean worktree at merge-base; at head, the current checkout with all new files staged or committed).

- `lint-wired`: run `tools/ci/lint.sh` and `.githooks/pre-push` from the checkout root and require exit `0`. Then copy the checkout to a disposable temporary directory (including `.git`), add a violating `internal/plan/boundary_test.go` and confirm `tools/ci/lint.sh` exits non-zero naming `internal/plan/boundary_test.go` (at baseline it does not fail on this violation); remove that file, add a violating `internal/plan/raw_json.go` calling `json.Unmarshal`, and confirm `.githooks/pre-push` exits non-zero naming `internal/plan/raw_json.go` (at baseline it does not fail on this violation). Inspect `.github/workflows/go.yml` to confirm the `lint` job calls `tools/ci/lint.sh` and `tools/ci/invariants-controls.sh` (label workflow inspection as source review; hosted Actions runs are outside this local skill).
- `negative-controls`: run `tools/ci/invariants-controls.sh` from the checkout root (report absent at baseline if the script does not exist) and require exit `0`.
- `existing-codebase-clean`: run `go run ./tools/ci/invariants` (report absent at baseline if the package does not exist) and `tools/ci/lint.sh` on the unmodified checkout and require exit `0` with no violations. Run `go run ./tools/ci/invariants --list-allowlist` and confirm each allowlisted wire-format translator and helper prints its path, allowed symbols and reason. Run `tools/ci/shellcheck.sh` and `tools/ci/private-paths.sh` with new files staged and require exit `0`.

## Gotchas

- `tools/ci/invariants` walks the filesystem directly rather than `git ls-files`, so untracked violations are caught immediately; `tools/comments`, `tools/ci/shellcheck.sh` and `tools/ci/private-paths.sh` still inspect tracked files via `git ls-files`, so stage new files before running `tools/ci/lint.sh`.
- The checker examines `.go` files even under `testdata/`, `vendor/` and hidden directories (except the checkout's `.git/`). Use a suffix such as `.go.txt` for inert source snippets.
- When testing violations in a disposable copy of the checkout, run `gofmt` on the injected Go file (or keep it gofmt-clean and comment-free) so `tools/ci/lint.sh` reaches `go run ./tools/ci/invariants` instead of stopping earlier at `gofmt` or `tools/comments`.
- Claim hook verification only after invoking `.githooks/pre-push` directly on both clean and violating checkouts as described above. Report local results separately from hosted GitHub Actions runs.
