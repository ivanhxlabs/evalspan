# Comments

Exempt: `.agents/**` `.claude/**` `tools/modules/*.txt` `**/*.md` `**/testdata/**`

Directives: `//go:` `//nolint` `//line` `#!` `# shellcheck` `# yaml-language-server:` `# vX.Y.Z` (the version after a SHA-pinned action, read by Dependabot)

- ADRs go in `docs/adr/`, numbered `NNNN-title.md`.
- Issues go to GitHub `ivanhxlabs/evalspan`; see [issue-tracker.md](issue-tracker.md).
- Ratchet: `go run ./tools/comments` fails any file with more comment lines than `tools/comments/baseline.txt` allows; CI runs it in the Go lint job. `go run ./tools/comments -list` lists every counted comment line. After deleting comments, run `go run ./tools/comments -update` to lower the baseline; it refuses while any file is over.
