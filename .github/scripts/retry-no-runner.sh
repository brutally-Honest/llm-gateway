#!/usr/bin/env bash
# CI only (spec 067). Restarts the macOS verify job of a run for as long as GitHub finds no
# machine for it. GitHub gives up on such a job 15 minutes after it was queued, whatever
# timeout-minutes says, and marks it cancelled with no steps.
#   $1             the id of the verify run
#   GH_REPO        owner/name; gh also needs GH_TOKEN with actions: write
#   MAX_RETRIES    restarts before giving up (default 12, about three hours of queueing)
#   POLL_SECONDS   time between two looks at the run (default 30)
# A test failure, a job stopped by hand and a PR run replaced by a newer push are left
# alone. It waits for each restart itself: runs started with the workflow's own token do
# not reliably start this workflow again.
set -euo pipefail

run=$1
name='verify (macos-latest)'
max=${MAX_RETRIES:-12}
poll=${POLL_SECONDS:-30}
api="repos/$GH_REPO/actions"

handled=0 # the newest attempt already restarted
retries=0
refused=0
while :; do
  state=$(gh api "$api/runs/$run" --jq '[.status, .run_attempt, .event, .head_branch] | @tsv') || state=
  IFS=$'\t' read -r status attempt event branch <<<"$state"
  if [ "$status" != completed ] || [ "$attempt" -le "$handled" ]; then
    sleep "$poll"
    continue
  fi

  job=$(gh api "$api/runs/$run/jobs?per_page=100" \
    --jq ".jobs[] | select(.name == \"$name\") | [.id, .conclusion, (.steps | length)] | @tsv")
  IFS=$'\t' read -r id conclusion steps <<<"$job"
  if [ "$conclusion" != cancelled ] || [ "$steps" != 0 ]; then
    echo "attempt $attempt: macOS job ended as ${conclusion:-absent}, nothing to restart"
    exit 0
  fi

  why=$(gh api "repos/$GH_REPO/check-runs/$id/annotations" --jq '.[].message')
  case "$why" in
    *'not acquired by Runner'*) ;;
    *)
      echo "::notice::attempt $attempt: macOS job cancelled before it started, not for lack of a machine: $why"
      exit 0
      ;;
  esac

  # Restarting an older run of a PR would cancel the newer one: they share a concurrency
  # group.
  if [ "$event" = pull_request ]; then
    newest=$(gh api -X GET "$api/workflows/verify.yml/runs" \
      -f event=pull_request -f branch="$branch" -F per_page=1 --jq '.workflow_runs[0].id')
    if [ "$newest" != "$run" ]; then
      echo "attempt $attempt: a newer push has replaced this run"
      exit 0
    fi
  fi

  if [ "$retries" -ge "$max" ]; then
    echo "::error::no macOS machine after $retries restarts; the macOS job of run $run did not run"
    exit 1
  fi
  if gh api -X POST "$api/jobs/$id/rerun" >/dev/null; then
    handled=$attempt
    retries=$((retries + 1))
    echo "attempt $attempt: no macOS machine in 15 minutes, restart $retries of $max"
  else
    refused=$((refused + 1))
    if [ "$refused" -ge 5 ]; then
      echo "::error::GitHub refused to restart the macOS job of run $run"
      exit 1
    fi
    sleep "$poll"
  fi
done
