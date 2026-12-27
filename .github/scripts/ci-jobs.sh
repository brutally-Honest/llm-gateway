#!/usr/bin/env bash
# CI only (specs 054, 067). Prints two GITHUB_OUTPUT lines, code= and macos=, saying which
# verify jobs this event needs. Run from a checkout with depth 2 or more.
#   pull_request       what the PR's changed files need (ci-changes.sh)
#   anything else      both (the nightly run on main, a run started by hand)
# $1 is the event name.
set -euo pipefail

event=$1
here=$(cd "$(dirname "$0")" && pwd)

if [ "$event" = pull_request ]; then
  # The merge commit against its first parent is exactly what the PR changes on top of main
  # as it is now. An empty list counts as everything changed.
  files=$(git diff --name-only HEAD^1 HEAD)
  printf '%s\n' "$files" >&2
  printf '%s\n' "$files" | "$here/ci-changes.sh"
else
  printf 'code=true\nmacos=true\n'
fi
