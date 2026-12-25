#!/usr/bin/env bash
# CI only (specs 054, 067). Prints two GITHUB_OUTPUT lines, code= and macos=, saying which
# verify jobs this event needs. Run from a checkout with depth 2 or more.
#   pull_request       what the PR's changed files need (ci-changes.sh)
#   push               Linux always; macOS when the pushed files need it
#   schedule           macOS only: the nightly run on main
#   anything else      both (a run started by hand)
# $1 is the event name; $2, for a push, is the commit the branch was at before.
set -euo pipefail

event=$1
before=${2:-}
here=$(cd "$(dirname "$0")" && pwd)

# An empty list, also from a diff that fails, counts as everything changed.
needs() {
  printf '%s\n' "$1" >&2
  printf '%s\n' "$1" | "$here/ci-changes.sh"
}

case "$event" in
  pull_request)
    # The merge commit against its first parent is exactly what the PR changes on top of
    # main as it is now.
    needs "$(git diff --name-only HEAD^1 HEAD)"
    ;;
  push)
    files=
    if git fetch -q --depth=1 origin "$before"; then
      files=$(git diff --name-only "$before" HEAD) || files=
    fi
    needs "$files" | sed 's/^code=.*/code=true/'
    ;;
  schedule) printf 'code=false\nmacos=true\n' ;;
  *) printf 'code=true\nmacos=true\n' ;;
esac
