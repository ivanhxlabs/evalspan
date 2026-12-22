# Deterministic CI linters and hygiene checks

A maintainer verifies locally that repository scripts, Markdown files, fixtures and GitHub Actions workflow files pass the deterministic hygiene checks (`shellcheck`, private-path scanning, `gitleaks`, `markdownlint`, `actionlint` and `zizmor`). Hosted GitHub Actions execution on pull requests requires Actions itself and is outside this local skill.

## Sub-features

- `workflow-lint`: every workflow file under `.github/workflows/` passes `actionlint`, `zizmor` and `tools/ci/no-secrets.sh`, with top-level `permissions: {}`, full SHA pinning with `# vX.Y.Z` comments and `persist-credentials: false`.
- `repo-hygiene`: tracked shell scripts (`tools/**`, `.githooks/**`, `.agents/skills/**`) pass `tools/ci/shellcheck.sh`, tracked files pass `tools/ci/private-paths.sh`, opposite-outcome controls pass `tools/ci/hygiene-controls.sh`, repository history and working tree pass `gitleaks` with `.gitleaks.toml`, and repository Markdown files pass `markdownlint-cli2` with `.markdownlint.yaml`.
- `ci-hosted-pr`: GitHub Actions triggering and running `gitleaks`, `shellcheck`, `markdownlint` and private-path checks automatically on pull requests is outside this local skill.

## How to get to it (user POV)

Run the repository scripts under `tools/ci/` (`shellcheck.sh`, `private-paths.sh`, `hygiene-controls.sh`, `no-secrets.sh`, `lint.sh`) and the pinned linters (`actionlint`, `zizmor`, `gitleaks`, `markdownlint-cli2`) from the repository root. Don't push, open PRs or spend runner minutes as part of this recipe.

## Driving it with verify.sh

Preconditions: launch and doctor from the checkout being verified (`verify.sh launch`, `verify.sh doctor "$RUN"`). Run the commands below with the repository checkout under test as the working directory (at baseline, a disposable worktree at merge-base; at head, the current checkout).

- `workflow-lint`: run `actionlint -color`, `uvx zizmor==1.33.1 .github/workflows` (or `zizmor .github/workflows` if installed), `tools/ci/no-secrets.sh` and `tools/ci/lint.sh` from the checkout root. Require exit 0 and zero findings on every workflow file.
- `repo-hygiene`: from the checkout root, run `tools/ci/shellcheck.sh`, `tools/ci/private-paths.sh` and `tools/ci/hygiene-controls.sh` (report absent at baseline if the scripts don't exist yet). Run `go run github.com/zricethezav/gitleaks/v8@v8.30.1 git --no-banner --redact --config .gitleaks.toml --log-opts=HEAD .` and `dir` (at baseline where `.gitleaks.toml` doesn't exist, omit `--config .gitleaks.toml`). Run `npx --offline markdownlint-cli2@0.24.2 '**/*.md' '!.scratch/**'` (or `npx --yes markdownlint-cli2@0.24.2 '**/*.md' '!.scratch/**'`). Require exit 0 and zero findings at head.
- `ci-hosted-pr`: inspect `.github/workflows/hygiene.yml` and `.github/workflows/docs.yml` for the triggers and jobs if helpful, but report automatic PR execution in GitHub Actions as out of reach of this local verification skill.

## Gotchas

- `git ls-files` inside `tools/ci/shellcheck.sh`, `tools/ci/private-paths.sh` and `tools/ci/lint.sh` checks only tracked (staged or committed) files; untracked new files won't be scanned until staged.
- Local `.scratch/` directories are untracked and ignored by Git, so pass `'!.scratch/**'` to `markdownlint-cli2` locally.
- Passing local linters does not prove GitHub Actions triggered the workflows on a PR; keep `ci-hosted-pr` reported as out of reach, not passed.
