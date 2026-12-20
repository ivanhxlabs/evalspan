map(select(.Action == "pass" or .Action == "skip")) as $results
| [$results[] | select(.Package == "github.com/ivanhxlabs/evalspan/e2e" and .Test)] as $tests
| [$tests[] | select(.Action == "pass") | .Test] as $passed
| [$tests[] | select(.Action == "skip") | .Test] as $skipped
| ($focus | split("\n") - [""]) as $required
| "TestASetupScriptThatRunsPastTwoMinutesIsASetupError" as $setup
| (["TestHomeOwnedByAnotherUserIsRefused"] + (if $mode == "short" then [$setup] else [] end)) as $allowed
| if ($skipped - $allowed) != [] then error("unexpected skips: \($skipped - $allowed)")
  elif $mode == "focused" then
    if $required == [] or ($required - $passed) != [] then error("missing race tests: \($required - $passed)") else . end
  elif ($passed | index("TestACaseRunsOnClaudeCode")) == null then error("offline Claude check did not pass")
  elif $mode == "short" then
    if ($skipped | index($setup)) == null then error("expected setup skip") else . end
  elif ($passed | index($setup)) == null then error("setup timeout did not pass")
  else . end
| ($results[] | if .Test then "CI_TEST \([.Package, .Test, .Action, .Elapsed] | @json)"
                else "\(.Action) \(.Package) \(.Elapsed)s" end),
  "CI_COUNT \([$results[] | select(.Test)] | length)"
