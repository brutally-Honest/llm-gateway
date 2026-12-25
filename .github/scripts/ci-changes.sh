#!/usr/bin/env bash
# CI only (spec 054). Reads changed paths, one per line, on stdin and prints two
# GITHUB_OUTPUT lines saying which verify jobs they need (ci-jobs.sh calls it):
#   code=true   something other than docs changed, so Linux verify runs
#   macos=true  Go code, go.mod, go.sum, install.sh, the Makefile, testdata or .github/
#               changed, so macOS verify runs too
# Docs are *.md anywhere, docs/ and specs/, except the files a test reads: docs/install.md
# (TestInstallDocSampleMatchesGolden, TestDoctorLinksMatchDocs) and anything under a
# testdata directory (TestFixtures_NoIdentifiers scans them). An empty list counts as
# everything changed, so a diff that found nothing never skips the checks.
set -euo pipefail

code=false
macos=false
seen=false
while IFS= read -r path; do
  [ -n "$path" ] || continue
  seen=true
  case "$path" in
    docs/install.md | testdata/* | */testdata/*) code=true ;;
    docs/* | specs/* | *.md) ;;
    *) code=true ;;
  esac
  case "$path" in
    *.go | go.mod | go.sum | install.sh | Makefile | testdata/* | */testdata/* | .github/*) macos=true ;;
  esac
done

if [ "$seen" = false ]; then
  code=true
  macos=true
fi
echo "code=$code"
echo "macos=$macos"
