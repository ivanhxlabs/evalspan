# Deterministic CI linters and hygiene checks

A maintainer verifies locally that repository scripts, Markdown files, fixtures and GitHub Actions workflow files pass the deterministic hygiene checks (`shellcheck`, private-path scanning, `gitleaks`, `markdownlint`, `lychee`, `actionlint` and `zizmor`) and that repository docs keep a harness-agnostic review workflow without retired PR-bot configs or stale references. Hosted GitHub Actions execution on pull requests and `main` requires Actions itself and is outside this local skill.

## Sub-features

- `workflow-lint`: every workflow file under `.github/workflows/` passes `actionlint`, `zizmor` and `tools/ci/no-secrets.sh`, with top-level `permissions: {}`, full SHA pinning with `# vX.Y.Z` comments and `persist-credentials: false`.
- `repo-hygiene`: tracked shell scripts (`tools/**`, `.githooks/**`, `.agents/skills/**`) pass `tools/ci/shellcheck.sh`, tracked files pass `tools/ci/private-paths.sh`, opposite-outcome controls pass `tools/ci/hygiene-controls.sh`, repository history and working tree pass `gitleaks` with `.gitleaks.toml`, repository Markdown files pass `markdownlint-cli2` with `.markdownlint.yaml`, internal Markdown links pass `lychee --no-progress --include-fragments --offline './**/*.md'` when `lychee` is installed (CI passes `--offline` on `pull_request` and checks external links online on `push` to `main`, `schedule` and `workflow_dispatch`), and no broken tracked symlinks exist.
- `review-docs-hygiene`: retired PR-bot config/skill files and symlinks are absent with zero stale references in tracked docs or skills, and `AGENTS.md`, `REVIEW_GUIDELINES.md`, `CONTRIBUTING.md`, `docs/adr/0006-ci-review-and-dependency-policy.md` and other repo docs do not hardcode a specific harness as implementing or reviewing agent.
- `ci-hosted-pr`: GitHub Actions triggering and running workflows on pull requests or reporting green status on `main` is outside this local skill.

## How to get to it (user POV)

Run the repository scripts under `tools/ci/` (`shellcheck.sh`, `private-paths.sh`, `hygiene-controls.sh`, `no-secrets.sh`, `lint.sh`), the pinned linters (`actionlint`, `zizmor`, `gitleaks`, `markdownlint-cli2`), and `lychee` (pinned via `lycheeverse/lychee-action` in CI) from the repository root, and inspect the tracked review docs and symlinks. Don't push, open PRs or spend runner minutes as part of this recipe.

## Driving it with verify.sh

Preconditions: launch and doctor from the checkout being verified (`verify.sh launch`, `verify.sh doctor "$RUN"`). Run the commands below with the repository checkout under test as the working directory (at baseline, a disposable worktree at merge-base; at head, the current checkout).

- `workflow-lint`: run `go run github.com/rhysd/actionlint/cmd/actionlint@v1.7.12 -color` (matching `.github/workflows/workflows.yml`, or `actionlint -color` if installed locally), `uvx zizmor==1.33.1 .github/workflows` (or `zizmor .github/workflows` if installed), `tools/ci/no-secrets.sh` and `tools/ci/lint.sh` (which runs in `.github/workflows/go.yml`'s `lint` job and `.githooks/pre-push`, including `tools/ci/versions.sh`) from the checkout root. Require exit 0 and zero findings on every workflow file.
- `repo-hygiene`: from the checkout root, run `tools/ci/shellcheck.sh`, `tools/ci/private-paths.sh` and `tools/ci/hygiene-controls.sh` (report absent at baseline if the scripts don't exist yet). Run `go run github.com/zricethezav/gitleaks/v8@v8.30.1 git --no-banner --redact --config .gitleaks.toml --log-opts=HEAD .` and `dir` (at baseline where `.gitleaks.toml` doesn't exist, omit `--config .gitleaks.toml`). Run `npx --offline markdownlint-cli2@0.24.2 '**/*.md' '!.scratch/**'` (or `npx --yes markdownlint-cli2@0.24.2 '**/*.md' '!.scratch/**'`). Run `lychee --no-progress --include-fragments --offline './**/*.md'` if `lychee` is installed; if `lychee` is not installed locally, report the `lychee` link check as out of reach of this local environment rather than passing it. Verify every tracked symlink resolves (`bash -o pipefail -c 'git ls-files -z | { rc=0; while IFS= read -r -d "" f; do if [ -L "$f" ] && [ ! -e "$f" ]; then printf "broken symlink: %s\n" "$f" >&2; rc=1; fi; done; exit "$rc"; }'`). Require exit 0 and zero findings at head for every check that runs locally.
- `review-docs-hygiene`: for each retired config/skill path or symlink (`<retired-path>`), confirm it is absent on disk (`test ! -e <retired-path> && test ! -L <retired-path>`) and from `git ls-files`, search tracked files with `git grep -i <retired-tool>` for stale references, and inspect `AGENTS.md`, `REVIEW_GUIDELINES.md`, `CONTRIBUTING.md`, `docs/adr/0006-ci-review-and-dependency-policy.md` and other repo docs to confirm the documented review workflow stays harness-agnostic and no doc hardcodes a specific harness as implementing or reviewing agent (with `tools/ci/lint.sh` passing under `workflow-lint`).
- `ci-hosted-pr`: inspect `.github/workflows/hygiene.yml`, `.github/workflows/docs.yml` and `.github/workflows/workflows.yml` for the triggers and jobs if helpful, but report automatic PR execution and hosted `main` CI status in GitHub Actions as out of reach of this local verification skill.

## Gotchas

- `git ls-files` inside `tools/ci/shellcheck.sh`, `tools/ci/private-paths.sh` and `tools/ci/lint.sh` checks only tracked (staged or committed) files; untracked new files won't be scanned until staged.
- Local `.scratch/` directories are untracked and ignored by Git, so pass `'!.scratch/**'` to `markdownlint-cli2` locally.
- Passing local linters does not prove GitHub Actions triggered the workflows on a PR or stayed green on `main`; keep hosted Actions checks reported as out of reach, not passed.
- If `lychee` is absent locally, do not substitute a grep or partial script and call `lychee` passed; report `lychee` as out of reach locally.
