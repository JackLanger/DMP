#!/usr/bin/env bash
set -euo pipefail

tmp=$(mktemp -d)
trap 'rm -f "$tmp/count" "$tmp/output" "$tmp/log"; rmdir "$tmp"' EXIT
export tmp PR_HEAD_BRANCH=feature PR_HEAD_SHA=123 \
  PR_CLOSED_AT=2026-01-01T00:01:00Z GITHUB_REPOSITORY=owner/repo GITHUB_OUTPUT="$tmp/output"

gh() {
  if [[ "$1" == api ]]; then
    [[ "$2" == 'repos/owner/repo/actions/runs/42/jobs?per_page=100' ]] || return 1
    if [[ "$scenario" == skipped ]]; then
      echo '{"jobs":[]}'
    else
      echo '{"jobs":[{"name":"Publish workflow checks","conclusion":"success"},{"name":"SecretService tests","conclusion":"success"},{"name":"Cocaine tests","conclusion":"success"},{"name":"ServiceDirectory tests","conclusion":"success"},{"name":"FileServer tests","conclusion":"success"},{"name":"Cocaine network integration","conclusion":"success"},{"name":"Portal checks","conclusion":"success"},{"name":"Qodana","conclusion":"success"}]}'
    fi
    return
  fi
  [[ "$*" == *"--event pull_request --branch feature --commit 123"* ]] || return 1
  local count
  count=$(<"$tmp/count")
  count=$((count + 1))
  echo "$count" > "$tmp/count"
  case "$scenario:$count" in
    success:1) echo '[]' ;;
    success:2) echo '[{"databaseId":99,"status":"in_progress","createdAt":"2026-01-01T00:01:00Z"},{"databaseId":42,"status":"in_progress","createdAt":"2026-01-01T00:00:00Z"}]' ;;
    success:*) echo '[{"databaseId":99,"status":"in_progress","createdAt":"2026-01-01T00:01:00Z"},{"databaseId":42,"status":"completed","conclusion":"success","createdAt":"2026-01-01T00:00:00Z"}]' ;;
    skipped:*) echo '[{"databaseId":42,"status":"completed","conclusion":"success","createdAt":"2026-01-01T00:00:00Z"}]' ;;
    failure:*) echo '[{"databaseId":42,"status":"completed","conclusion":"failure","createdAt":"2026-01-01T00:00:00Z"}]' ;;
    api-error:*) return 1 ;;
    missing:*) echo '[]' ;;
  esac
}
sleep() { :; }
export -f gh sleep

run_case() {
  export scenario="$1"
  echo 0 > "$tmp/count"
  : > "$tmp/output"
  bash .github/scripts/wait-for-pr-tests.sh > "$tmp/log" 2>&1
}

run_case success
grep -qx 'run_id=42' "$tmp/output"
[[ $(<"$tmp/count") == 3 ]]

if run_case failure; then
  echo "Failed checks must prevent publishing." >&2
  exit 1
fi
grep -q 'conclusion failure' "$tmp/log"
[[ ! -s "$tmp/output" ]]

if run_case skipped; then
  echo "Skipped checks must prevent publishing." >&2
  exit 1
fi
grep -q 'did not complete all required checks' "$tmp/log"
[[ ! -s "$tmp/output" ]]

if run_case api-error; then
  echo "API errors must prevent publishing." >&2
  exit 1
fi
[[ ! -s "$tmp/output" ]]

if run_case missing; then
  echo "Missing checks must time out." >&2
  exit 1
fi
grep -q 'Timed out' "$tmp/log"
[[ $(<"$tmp/count") == 240 ]]
