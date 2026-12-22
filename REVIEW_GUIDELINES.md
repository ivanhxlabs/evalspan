# EvalSpan Review Guidelines

EvalSpan is a local Go CLI that runs a maintainer's cases for skills and agents through installed harnesses and reports what the evidence supports. It has no web server, database, account system, login flow, or telemetry. Apply EvalSpan's threat model and invariants below instead of generic web-application review checklists.

These guidelines apply to implementing agents, reviewing agents, and independent or cross-model reviews. The review workflow is harness-agnostic: implement with one agent and model, review in a fresh context with an independent model against these guidelines (with a second independent model pass on high-risk isolation or grading changes), and rely on GitHub Actions CI for deterministic checks ([ADR 0006](docs/adr/0006-ci-review-and-dependency-policy.md)). Keep findings direct and brief, with no praise or filler. Name the [first-release spec](docs/first-release-spec.md) section, [GLOSSARY.md](GLOSSARY.md) term, ADR, or [AGENTS.md](AGENTS.md) rule behind each finding, and say explicitly when a finding is a guess.

## Threat model and adversarial lens

Treat adapter processes, harness output, and saved records as untrusted inputs. Review every change against four failure classes:

- **Vacuous passes**: silence or missing, truncated, or uncaptured output treated as "it didn't happen" without verified `coverage`; zero-match defaults passing; or checks passing when a required capability is absent. Missing evidence must become `inconclusive`, never passed.
- **Unlinked or unobserved evidence**: tool requests without linked results counted for `result: succeeded`; actor attribution inferred without verified `agent` events; silence conclusions drawn from cut-off output or an attempt without a terminating `end` event (already-seen violations still count); a trial on a different model than planned failing to be set aside, conflicting reported models failing to raise an adapter error, or a missing reported model treated as valid for a controlled comparison; or a grader error, adapter error, quota stop, or expired sign-in turning into a failed check.
- **Spoofed refusals and blind spots**: accepting a harness's error text or refusal event alone as proof a protected read was stopped (without a passing launch check under the same settings, or when protected contents still appear in the evidence), letting a later empty refusal list erase an earlier refusal, ignoring adapter blind spots, or treating an incomplete tool input as a non-match.
- **Teardown, filesystem, and concurrency leaks**: signaling a saved PID when stopping, continuing a batch instead of pausing when a leftover process survives forced stop (or failing to report what that system can't detect), deleting symlink targets instead of links during trial cleanup, path-based `chmod` or symlink/TOCTOU races on `EVALSPAN_HOME` or trial folders ([ADR 0001](docs/adr/0001-private-home-folder.md), [ADR 0002](docs/adr/0002-launching-adapters.md)), passing `EVALSPAN_HOME`, or any maintainer variable outside [the spec's allowlist](docs/first-release-spec.md#what-a-trial-gets) (which includes what sign-in needs), into trials or adapters, or unguarded registry and batch races.

## Repository-wide invariants (`**`)

- **No live runs, credentials, or provider calls in automation**: flag any test, fixture, CI script, or workflow that launches a real harness against a real model provider, reads or stores a real sign-in or credential file, adds a provider API key or secret, or requires network access, sign-in, or quota for automated tests to pass. Product code that a maintainer runs against their own harness (such as a built-in adapter checking sign-in or linking the maintainer's sign-in file into a trial home as [docs/first-release-spec.md](docs/first-release-spec.md) requires) is allowed, provided its automated tests pass offline with fakes. Fakes, the scripted adapter, the shipped fake model service, installing pinned tools in CI, and checking documentation links are allowed.
- **Safe to publish**: flag any credential, token, private key, real or real-looking email address, account ID, private filesystem path (such as `/Users/<name>/` or `/home/<name>/`), raw harness session log, or proprietary prompt. Everything published in code, fixtures, tests, and docs must use invented placeholders ([CONTRIBUTING.md](CONTRIBUTING.md)).

## Go product code (`**/*.go`)

- **Process and credential boundaries**: EvalSpan never signs in, reads credential or sign-in files, calls a model provider, opens external network connections (beyond spec-required loopback listeners such as launch checks, Codex CLI telemetry, or the shipped fake model service), or starts a background process. Flag reading any file that [docs/first-release-spec.md](docs/first-release-spec.md) says EvalSpan never reads, and flag saving maintainer environment values.
- **Strict decoding**: readers of cases, plans, adapter events, and judge replies must reject unknown fields, duplicate keys, unlisted gaps, disallowed `null` values, and malformed encodings (such as unpaired UTF-16 surrogates or invalid UTF-8) with an error that names the problem — never silently ignore, coerce, or default them ([docs/first-release-spec.md](docs/first-release-spec.md), [ADR 0002](docs/adr/0002-launching-adapters.md), [ADR 0003](docs/adr/0003-strict-input-and-results.md)).
- **Honest outcomes and exit codes**: missing evidence becomes `inconclusive`, never passed. A grader error, adapter error, quota stop, or expired login never becomes a failed check. Verify exit codes against the exit-code table in [docs/first-release-spec.md](docs/first-release-spec.md#commands).
- **Private storage and safe teardown**: folders created or written under EvalSpan's home (`~/.evalspan` or `EVALSPAN_HOME`) must be `0700` and files `0600` (existing folders readable by others are allowed only if owned by the maintainer and not group- or world-writable, and restored to `0700` on the next write), operated on through checked directory and file descriptors rather than path-based `chmod` ([ADR 0001](docs/adr/0001-private-home-folder.md)). Stopping a trial or batch never signals a saved process number.
- **Domain terminology**: use [GLOSSARY.md](GLOSSARY.md) terms in identifiers, messages, and JSON, and avoid its listed `Avoid` words.
- **Spec precedence and scope**: [docs/first-release-spec.md](docs/first-release-spec.md) overrides the map, issues, and [docs/product-brief.md](docs/product-brief.md). Flag behavior that the spec contradicts or lists under [Out of Scope](docs/first-release-spec.md#out-of-scope-for-v01), unless the same PR updates the spec, and name the section.

## Automated tests (`**/*_test.go`)

- **CLI-only seam**: tests drive only the built `evalspan` executable and inspect only CLI-visible surfaces — versioned JSON, exit codes, stderr, Markdown exports, and effects recorded by fakes ([ADR 0005](docs/adr/0005-end-to-end-test-harness.md)). Flag any test that imports an `internal/` package or reads batch files directly to learn a result.
- **Opposite-outcome controls and observable effects**: every test needs a control that must come out the other way (for example, a test that a refused request fails pairs with the same trial without the request). Flag any test that checks only an exit code or success message where an observable effect (files changed, fake launches, listener requests, saved permissions) could be checked.
- **Offline invented data**: tests use invented data only and require no network, sign-in, real harness account, or quota.
- **Terminal confirmations**: confirmation tests drive a pseudo-terminal and clear `CLAUDECODE` and similar agent environment variables from the child process, except the control test that sets one and expects exit `5`.

## Fixtures (`**/testdata/**`)

- Fixtures are published and subject to the repository-wide publish-safety rule above: everything in `testdata/` must be invented, with no real or real-looking secrets, identifiers, private paths, session logs, or proprietary prompts.

## Documentation

### First-release spec (`docs/first-release-spec.md`)

- [docs/first-release-spec.md](docs/first-release-spec.md) overrides the map, tickets, and [docs/product-brief.md](docs/product-brief.md).
- Verify that changes stay consistent across the spec (commands, exit codes, check tables, out of scope), use [GLOSSARY.md](GLOSSARY.md) terms, and link evidence for any claim about harness behavior. Flag behavior presented as verified without evidence.

### Glossary (`GLOSSARY.md`)

- Verify that any new or changed term does not duplicate an existing term, and that its `Avoid` words are not used elsewhere in the same change.

### Markdown files (`**/*.md`)

- Keep proposed capabilities distinct from verified behavior, and label illustrative results as examples.
- Distinguish documentation or source review from an actual run.
- Verify that links and anchors resolve.
- Keep examples self-contained and safe to publish ([CONTRIBUTING.md](CONTRIBUTING.md)).

## CI and GitHub workflows (`.github/**`)

- **Least privilege**: top-level `permissions: {}` or read-only, widened per job only where needed.
- **Supply-chain hardening**: pin actions to a full commit SHA (with `# vX.Y.Z` version comment) and set `persist-credentials: false` on checkout. Never use `pull_request_target` with a checkout of the PR head.
- **Offline CI**: no provider keys or harness sign-in in any workflow; CI never runs a live trial or a live judge ([ADR 0006](docs/adr/0006-ci-review-and-dependency-policy.md)).
