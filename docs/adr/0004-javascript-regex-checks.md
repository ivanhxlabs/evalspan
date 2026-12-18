# Regex checks match as JavaScript does without the `u` flag

Suites written for JavaScript tools must grade the same in EvalSpan, so `internal/check` uses `regexp2` over UTF-16 code units, not Unicode code points: a supplementary character takes two `.` matches. Astral characters in the pattern expand to two UTF-16 escapes. A backslash before an astral character escapes only its first code unit, which stays itself, so the backslash is dropped instead of escaping the generated escape.

Each grade has one time budget covering compilation and matching, but not confirmation or the adapter's run. Each search gets what remains, and the deadline is checked even after a match: a late match is a grader error, not a finding. The compiled expression is copied per grade, so setting `MatchTimeout` affects only that grade. Compiler errors are replaced with a generic invalid-pattern message, because they quote the pattern and the pattern may contain the expected answer.
