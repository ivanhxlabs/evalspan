# Working on EvalSpan

- Before planning, building or reviewing any part of the first release, read [its spec](docs/first-release-spec.md). It overrides the map, its tickets and the product brief, which record how the decisions were made.
- Before implementing, testing or reviewing any change, read [the review guidelines](REVIEW_GUIDELINES.md) so implementing agents build to the same invariants that reviewing agents and independent or cross-model reviews enforce (adversarial threat model, strict decoding, CLI-only tests, storage permissions and publish-safe fixtures).
- Before writing code for a feature or fix, list 3–5 concrete ways the behavior could falsely pass (such as missing or unobserved evidence, a broken or lying adapter, or incomplete teardown) and pair each planned test with an opposite-outcome control.
- For product scope, harness comparisons or architecture proposals, read [the product brief](docs/product-brief.md). Keep proposed capabilities distinct from verified behavior. An example in the brief doesn't establish a public command, schema or supported integration.
- Follow [the comment policy](docs/agents/comments.md) when writing code. Before requesting review or pushing, stage new files so the comment ratchet and tracked-file hygiene and Markdown checks see them, then run `mise run check` (runs `tools/ci/lint.sh`, `tools/ci/private-paths.sh`, `tools/ci/shellcheck.sh`, `tools/ci/markdownlint.sh`, `golangci-lint run ./...`, and the offline focused `-race` tests from `tools/ci/race-tests.txt` against freshly built `-race` binaries; requires `mise install` tools and offline Go modules).
- Two-platform verification (macOS and Ubuntu 24.04 Linux at the same Git revision) is required whenever changes touch sandbox, filesystem isolation, process lifecycle, harness launch, launch-check code or tests, OS-specific files (`*_linux.go`, `*_darwin.go`), or Linux runner/harness CI infrastructure. Provision Linux once while online with `mise run setup-linux`, reproduce focused cases offline with `mise run test-linux [SELECTOR]`, and run `mise run check-before-push` before pushing from a clean commit. If a required platform is unavailable (for example, Lima is not installed or Bubblewrap cannot create a user namespace), stop and request an explicit maintainer decision before pushing — never report missing platform coverage, stand-ins, or skipped tests as a pass. See [docs/go-ci.md](docs/go-ci.md) for the failure-triage playbook.
- Before sharing a reproduction, opening an issue or preparing a pull request, follow [the contribution guide](CONTRIBUTING.md). Use self-contained examples that a reader outside the original project can inspect.
- For experiments, default to offline fixtures. Get explicit permission before consuming subscription quota or sending data to a provider. Use fake services for consequential operations and stop if a required fake is unavailable.
- When reporting a comparison, identify what changed, what stayed fixed and which evidence supports the verdict. Report missing evidence as inconclusive rather than inferring success from a tool request or a final answer.

## Agent skills

### Verification scope

Before updating the feature map or dispatching a verifier, separate criteria about observable EvalSpan behavior from other work. Use `verify-evalspan` only for those product criteria and for reproducing CLI bugs. If the skill cannot reach a product criterion, report it as unverified.

Verify other deliverables directly: read back GitHub changes and check event history, check documents against their sources and links, or run the affected tooling. Report that evidence separately. Do not add product recipes, dispatch the app verifier or create a commit just to verify non-product work. Required repository and platform checks still apply.

### Issue tracker

For EvalSpan issues and specs, use GitHub Issues. The first release is the exception: its spec is a file, because it outgrew an issue. See `docs/agents/issue-tracker.md`.

### Triage labels

For triage, use the canonical label names. See `docs/agents/triage-labels.md`.

### Domain docs

For domain vocabulary and decisions, use the single-context layout. See `docs/agents/domain.md`.
