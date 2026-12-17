# Issue tracker: GitHub

Issues and specs live in `ivanhxlabs/evalspan`, except [the first release's spec](../first-release-spec.md). Change that one by pull request. Use `gh` from the repo root. Before creating an issue, follow [the contribution guide](../../CONTRIBUTING.md) and verify the target with `gh repo view --json nameWithOwner`; in a fork, `gh` can default to the upstream repo.

## Issue operations

- **Publish**: `gh issue create --title "..." --body "..."`. Use a heredoc for multiline bodies.
- **Fetch**: `gh issue view <n> --json number,title,body,labels,comments`.
- **List**: `gh issue list --state open --json number,title,body,labels,comments`. Filter by label and state as needed.
- **Parent**: use `gh issue create --parent <parent> ...` or `gh issue edit <parent> --add-sub-issue <child>`. If sub-issues are unavailable, add the child to the parent's task list and put `Part of #<parent>` at the top of the child issue.
- **Blocking**: use native GitHub dependencies via `gh issue create --blocked-by <n>,<n> ...` or `gh issue edit <child> --add-blocked-by <blocker>`. If dependencies are unavailable, put `Blocked by: #<n>, #<n>` at the top of the child issue.
- **Count open blockers**: `gh api repos/ivanhxlabs/evalspan/issues/<n> --jq .issue_dependencies_summary.blocked_by`. For body-based blockers, check the state of each listed issue. A ticket is unblocked when every blocker is closed.
- **Comment**: `gh issue comment <n> --body "..."`.
- **Label**: `gh issue edit <n> --add-label "..."` or `--remove-label "..."`.
- **Close**: post the explanation with `gh issue comment`, then use `gh issue close <n>`. Comment separately even if the issue is already closed.

## Pull requests as a triage surface

**PRs as a request surface: no.**

When set to `yes`, use `gh pr view`, `gh pr view --comments`, and `gh pr diff` to read external PRs. Use `gh pr comment`, `gh pr edit --add-label` or `--remove-label`, and `gh pr close` to triage them. Issues and PRs share a number space; resolve an unknown `#<n>` with `gh pr view <n>` first, then `gh issue view <n>` if it is not a PR.

## Wayfinding

- **Map**: one issue labeled `wayfinder:map`, with Notes, Decisions-so-far, and Fog in its body.
- **Child**: link each ticket to the map using the parent convention above. Apply one of `wayfinder:research`, `wayfinder:prototype`, `wayfinder:grilling`, or `wayfinder:task`.
- **Frontier**: take the first open child in map order with no open blockers and no assignee.
- **Claim**: assign the ticket to yourself with `gh issue edit <n> --add-assignee @me` before doing the work.
- **Resolve**: comment with the answer, close the ticket, and add a short summary and link to the map's Decisions-so-far.
