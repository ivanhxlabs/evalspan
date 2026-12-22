# Local pre-handoff check task

A maintainer or implementing agent runs one harness-agnostic `mise` task (`mise run check`) before requesting review or pushing to verify formatting, module tidiness, tool versions, comment ratchet, `go vet`, `golangci-lint run ./...`, and the focused `-race` test selection from `tools/ci/race-tests.txt` against freshly built `-race` binaries offline.

## Sub-features

- `local-check-offline`: `mise run check` succeeds offline from a clean checkout with `GOPROXY=off` and no harness sign-in or quota dependencies, handling locally absent external harness binaries (`claude`, `codex`, `pi`) cleanly while requiring the harness-independent focused `-race` tests to pass.
- `local-check-stages`: the task executes `tools/ci/lint.sh`, `golangci-lint run ./...`, and freshly built `-race` binaries (`evalspan`, `scripted-adapter`, `fake-model` checked with `go version -m`), failing closed on lint failures, `golangci-lint` failures, non-`-race` binaries, empty or incomplete `race-tests.txt` selections, unexpected skips or `WARNING: DATA RACE`, and cleaning up its temporary build directory.
- `local-check-docs`: `AGENTS.md` and `CONTRIBUTING.md` document `mise run check` as the pre-review / pre-push check without hardcoding any specific agent harness.

## How to get to it (user POV)

Stage any new files so the comment ratchet sees them, then run `mise run check` from the repository root (or any clean checkout/worktree of the repository).

## Driving it with verify.sh

Preconditions: launch and doctor from the checkout being verified (`verify.sh launch`, `verify.sh doctor "$RUN"`). Run the commands below from the checkout under test (at baseline, a disposable clean worktree at merge-base; at head, a disposable clean checkout or the current checkout with all changes staged).

- `local-check-offline`: from the checkout root, inspect `mise tasks` (at baseline `check` is absent). Run `GOPROXY=off mise run check` (with no harness sign-in files or provider keys required; to simulate a clean checkout without personal harness sign-in, point `MISE_DATA_DIR` / `MISE_CACHE_DIR` / `MISE_CONFIG_DIR` / `GOMODCACHE` / `GOCACHE` at the existing caches and set `HOME` to an empty temporary folder). Require exit `0`, zero network fetches, and a summary line `focused race tests: N passed, M skipped` with `N >= 1`.
- `local-check-stages`: run `tools/ci/check-controls.sh` from the checkout root (report absent at baseline if the script does not exist). Require exit `0`. Verify from the `mise run check` output and `mise.toml` / `tools/ci/check.sh` that `tools/ci/lint.sh`, `golangci-lint run ./...`, `go build -race`, `go version -m`, and `go test -count=1 -json -race ...` all execute against a freshly created temporary binary directory that is removed on exit.
- `local-check-docs`: inspect `AGENTS.md` and `CONTRIBUTING.md` for `mise run check` and confirm neither mentions a specific agent harness for running the check. Run `tools/ci/shellcheck.sh` and `tools/ci/private-paths.sh` (with new files staged) and require exit `0`.

## Gotchas

- `tools/ci/lint.sh` runs `go run ./tools/comments`, which inspects tracked files via `git ls-files`. Stage new files before running `mise run check` on uncommitted work.
- `mise run check` builds `-race` binaries with `CGO_ENABLED=1` and runs the offline focused race tests; when `claude`, `codex` or `pi` are absent locally, only skips with the exact missing-harness message are accepted and reported by name, while any unexpected skip or missing harness-independent test fails.
- In a sandboxed shell that restricts reads under `~/.local/share/mise`, `mise` needs read access to its installed toolchains to resolve `go` and `golangci-lint`.
