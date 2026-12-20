#!/bin/sh
set -eu
printf '## Nightly Go jobs without a successful result\n\n' >> "$GITHUB_STEP_SUMMARY"
jq -er '.jobs[] | select(.conclusion != null and .conclusion != "success") | "- \(.name): \(.conclusion)"' >> "$GITHUB_STEP_SUMMARY"
