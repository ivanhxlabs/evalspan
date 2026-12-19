# Working on EvalSpan

- Before planning, building or reviewing any part of the first release, read [its spec](docs/first-release-spec.md). It overrides the map, its tickets and the product brief, which record how the decisions were made.
- For product scope, harness comparisons or architecture proposals, read [the product brief](docs/product-brief.md). Keep proposed capabilities distinct from verified behavior. An example in the brief doesn't establish a public command, schema or supported integration.
- Follow [the comment policy](docs/agents/comments.md) when writing code. Before pushing, stage new files so the comment ratchet sees them, then run `tools/ci/lint.sh` and `golangci-lint run ./...`.
- Before sharing a reproduction, opening an issue or preparing a pull request, follow [the contribution guide](CONTRIBUTING.md). Use self-contained examples that a reader outside the original project can inspect.
- For experiments, default to offline fixtures. Get explicit permission before consuming subscription quota or sending data to a provider. Use fake services for consequential operations and stop if a required fake is unavailable.
- When reporting a comparison, identify what changed, what stayed fixed and which evidence supports the verdict. Report missing evidence as inconclusive rather than inferring success from a tool request or a final answer.

## Agent skills

### Issue tracker

For EvalSpan issues and specs, use GitHub Issues. The first release is the exception: its spec is a file, because it outgrew an issue. See `docs/agents/issue-tracker.md`.

### Triage labels

For triage, use the canonical label names. See `docs/agents/triage-labels.md`.

### Domain docs

For domain vocabulary and decisions, use the single-context layout. See `docs/agents/domain.md`.
