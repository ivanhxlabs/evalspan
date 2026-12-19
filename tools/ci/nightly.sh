#!/bin/sh
set -eu
printf '## Failed nightly Go jobs\n\n' >> "$GITHUB_STEP_SUMMARY"
jq -er '.jobs[] | select(.conclusion != null and .conclusion != "success") | "- \(.name): \(.conclusion)"' >> "$GITHUB_STEP_SUMMARY"
