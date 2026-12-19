#!/usr/bin/env bash
set -euo pipefail

for ((attempt = 1; attempt <= 240; attempt++)); do
  run=$(gh run list --workflow test.yml --event pull_request \
    --branch "$PR_HEAD_BRANCH" --commit "$PR_HEAD_SHA" --limit 100 \
    --json databaseId,status,conclusion,createdAt |
    jq -r --arg closed_at "$PR_CLOSED_AT" \
      '[.[] | select(.createdAt < $closed_at)] | .[0] | if . then "\(.databaseId) \(.status) \(.conclusion // "-")" else "" end')
  read -r run_id status conclusion <<< "$run"

  if [[ -z "$run_id" ]]; then
    echo "Waiting for a Tests run for the PR head commit."
  elif [[ "$status" != "completed" ]]; then
    echo "Waiting for Tests run $run_id ($status)."
  elif [[ "$conclusion" == "success" ]]; then
    if ! gh api "repos/$GITHUB_REPOSITORY/actions/runs/$run_id/jobs?per_page=100" |
      jq -e '[.jobs[] | select(.conclusion == "success") | .name] as $passed |
        ["Publish workflow checks", "SecretService tests", "Cocaine tests",
         "ServiceDirectory tests", "FileServer tests", "Cocaine network integration",
         "Portal checks", "Qodana"] | all(. as $name | $passed | index($name) != null)' > /dev/null; then
      echo "::error::Tests run $run_id did not complete all required checks successfully."
      exit 1
    fi
    echo "run_id=$run_id" >> "$GITHUB_OUTPUT"
    exit 0
  else
    echo "::error::Tests run $run_id completed with conclusion $conclusion."
    exit 1
  fi

  if (( attempt < 240 )); then
    sleep 15
  fi
done

echo "::error::Timed out waiting for Tests on the PR head commit."
exit 1
