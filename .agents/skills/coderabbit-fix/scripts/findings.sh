#!/bin/sh
# Prints CodeRabbit's open findings on a pull request as JSON:
#   threads: every unresolved CodeRabbit review thread, with its comment ID
#            (for replies), path, line, outdated flag, title and fix prompt.
#            replies_truncated is true when the thread has more comments
#            than were fetched.
#   body_only: per CodeRabbit review, the sections of its "Prompt to fix
#            all issues" block that have no thread (nitpicks, outside-diff
#            comments), with the commit the review saw.
#
# Usage: findings.sh [PR number]   (default: the current branch's PR)
set -eu

pr=${1:-$(gh pr view --json number --jq .number)}
repo=$(gh repo view --json nameWithOwner --jq .nameWithOwner)
owner=${repo%/*}
name=${repo#*/}

# shellcheck disable=SC2016 # GraphQL variables, not shell
query='query($owner:String!,$name:String!,$pr:Int!,$endCursor:String){
  repository(owner:$owner,name:$name){pullRequest(number:$pr){
    reviewThreads(first:100,after:$endCursor){
      pageInfo{hasNextPage endCursor}
      nodes{id isResolved isOutdated path line originalLine
        comments(first:100){totalCount nodes{databaseId author{login} body}}}}}}}'

# Each gh call is captured on its own so that a failed request stops the
# script under set -e instead of reaching jq -s as an empty list.
# shellcheck disable=SC2016 # jq variables, not shell
raw_threads=$(gh api graphql --paginate -F owner="$owner" -F name="$name" -F pr="$pr" -f query="$query" \
  --jq '.data.repository.pullRequest.reviewThreads.nodes[]
    | select(.isResolved | not)
    | select(.comments.nodes[0].author.login == "coderabbitai")
    | (.comments.nodes[0].body) as $b
    | {thread_id: .id, comment_id: .comments.nodes[0].databaseId, path,
       line: (.line // .originalLine), outdated: .isOutdated,
       labels: ($b | capture("</picture> (?<l>[^\\n]+)").l? // "" | gsub("\\*"; "")),
       title: ($b | capture("(?m)^\\*\\*(?<t>[^<\\n][^\\n]*)\\*\\*$").t? // null),
       prompt: ($b | capture("Prompt to fix issue[\\s\\S]*?```\\n(?<p>[\\s\\S]*?)\\n```").p? // null),
       replies: [.comments.nodes[1:][] | {author: .author.login, body}],
       replies_truncated: (.comments.totalCount > (.comments.nodes | length))}')
threads=$(printf '%s\n' "$raw_threads" | jq -s .)

head=$(gh pr view "$pr" --json headRefOid --jq .headRefOid)

# shellcheck disable=SC2016 # jq variables, not shell
raw_reviews=$(gh api --paginate "repos/$repo/pulls/$pr/reviews" \
  --jq '.[] | select(.user.login == "coderabbitai[bot]")
    | {review_id: .id, commit: .commit_id, submitted_at,
       prompt_all: (.body | capture("Prompt to fix all issues[\\s\\S]*?```\\n(?<p>[\\s\\S]*?)\\n```").p? // "")}')
body_only=$(printf '%s\n' "$raw_reviews" | jq -s '[.[] | {review_id, commit, submitted_at,
      sections: (.prompt_all | split("\n---\n") | .[1:]
        | map(sub("\nAfter applying the fix[\\s\\S]*$"; ""))
        | map(select(startswith("Inline comments:") | not)))}
    | select(.sections | length > 0)]')

jq -n --argjson pr "$pr" --arg head "$head" --argjson threads "$threads" --argjson body_only "$body_only" \
  '{pr: $pr, head: $head, threads: $threads, body_only: $body_only}'
