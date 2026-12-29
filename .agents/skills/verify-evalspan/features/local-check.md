# Local pre-handoff check task

A maintainer or implementing agent runs one harness-agnostic `mise` task (`mise run check`) before requesting review or pushing to verify formatting, module tidiness, tool versions, comment ratchet, static invariants (`tools/ci/invariants`), `go vet`, `golangci-lint run ./...`, and the focused `-race` test selection from `tools/ci/race-tests.txt` against freshly built `-race` binaries offline.

## Sub-features

- `local-check-offline`: with the [tools and Go modules already installed](../../../../CONTRIBUTING.md#for-collaborators), `mise run check` succeeds offline from a clean checkout without sign-in or quota. Harness-independent focused tests must pass even if `claude`, `codex` and `pi` are absent.
- `local-check-stages`: the task executes `tools/ci/lint.sh`, `golangci-lint run ./...`, and freshly built `-race` binaries (`evalspan`, `scripted-adapter`, `fake-model` checked with `go version -m`), failing closed on lint failures, `golangci-lint` failures, non-`-race` binaries, empty or incomplete `race-tests.txt` selections, unexpected skips in any package or `WARNING: DATA RACE`, and cleaning up its temporary build directory via the shared `tools/ci/test-lib.sh` helper and `tools/ci/testcheck` checker.
- `local-check-docs`: `AGENTS.md` and `CONTRIBUTING.md` document `mise run check` as the pre-review / pre-push check without hardcoding any specific agent harness.

## How to get to it (user POV)

Stage any new files so the comment ratchet sees them, then run `mise run check` from the repository root (or any clean checkout/worktree of the repository).

## Driving it with verify.sh

Preconditions: launch and doctor from the checkout being verified (`verify.sh launch`, `verify.sh doctor "$RUN"`). Run the commands below from the checkout under test (at baseline, a disposable clean worktree at merge-base; at head, a disposable clean checkout or the current checkout with all changes staged).

- `local-check-offline`: from the checkout root, inspect `mise tasks` (at baseline `check` is absent). Run `GOPROXY=off mise run check` (with no harness sign-in files or provider keys required; to simulate a clean checkout without personal harness sign-in, point `MISE_DATA_DIR` / `MISE_CACHE_DIR` / `MISE_CONFIG_DIR` / `GOMODCACHE` / `GOCACHE` at the existing caches and set `HOME` to an empty temporary folder). Require exit `0`, zero network fetches, and a summary line `focused race tests: N passed, M skipped` with `N >= 1`. With all harnesses absent, repeat with `GOFLAGS='-skip=./.'` and require identical counts and skipped names. Then set `GOMODCACHE` to an empty temporary directory and require a nonzero exit with cache setup instructions before lint.
- `local-check-stages`: confirm `mise run check` prints the executed stages (`tools/ci/lint.sh`, `golangci-lint run ./...`, `go build -race ./cmd/...`, `go test -count=1 -json -race ...`) and finishes with `focused race tests: ...`. Run `tools/ci/check-controls.sh` from the checkout root (report absent at baseline if the script does not exist) and require exit `0`; this proves the `-race` metadata check (`go version -m`), rejection of failing stages, isolation from ambient `EVALSPAN_RACE_TESTS` and `GOFLAGS`, rejection of mismatched, conflicting or truncated skip reasons, a permitted `skip` followed by `pass`, and a skipped child without a parent result. It checks removal of the entire temporary directory on success, missing race metadata and test failure. Keep any inspection of `mise.toml` or `tools/ci/check.sh` explicitly labeled as source review rather than runtime evidence.
- `local-check-docs`: inspect `AGENTS.md` and `CONTRIBUTING.md` for `mise run check` and confirm neither mentions a specific agent harness for running the check. Run `tools/ci/shellcheck.sh` and `tools/ci/private-paths.sh` (with new files staged) and require exit `0`.

## Gotchas

- `tools/ci/lint.sh` runs `go run ./tools/comments`, which inspects tracked files via `git ls-files`. Stage new files before running `mise run check` on uncommitted work.
- `mise run check` builds `-race` binaries with `CGO_ENABLED=1` and runs the offline focused race tests; when `claude`, `codex` or `pi` are absent locally, only tests listed for that harness in `tools/ci/testcheck/main.go` may skip with its exact installation message. Each selected parent must still have its own result, and skips in any other package are rejected.
- In a sandboxed shell that restricts reads under `~/.local/share/mise`, `mise` needs read access to its installed toolchains to resolve `go` and `golangci-lint`.
