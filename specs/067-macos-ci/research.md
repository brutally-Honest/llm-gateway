# 067 research

## Decisions
- **D1** (2026-12-25) — `macos-26`: what `macos-latest` means today (image `macos-26-arm64`),
  so what is tested does not change. Pinning does not get a machine sooner. Rejected:
  `macos-26-intel`, a pool that is short less often, because the tests would then run on
  another processor than today's.
- **D2** (2026-12-25) — The job keeps the name `verify (macos-latest)`. main's branch
  protection asks for that name, and changing the protection is a change on GitHub that
  needs the human.
- **D3** (2026-12-25) — `timeout-minutes` stays at 20. It counts from the start of the job on
  a machine and did not cause any of the cancellations (N1, N2); a higher value would change
  nothing.
- **D4** (2026-12-25) — The retry is a workflow of its own on `workflow_run`, with a script,
  not a chain of macOS jobs inside `verify`. A restart keeps one check with one name, and
  is what was done by hand until now. `workflow_run` takes the workflow and script from main,
  so a PR cannot reach the `actions: write` permission.
- **D5** (2026-12-25) — One Linux job restarts and waits, up to 12 times, instead of one
  retry run per attempt. GitHub does not start workflows for events caused by the workflow's
  own token, so a second retry run might never start. Cost: a Linux runner that sleeps, free
  on a public repo.
- **D6** (2026-12-25) — 12 restarts, about three hours. The longest row seen was four in a row
  over 64 minutes, and a fifth nine hours later (PR 108); GitHub allows 50 per run.
- **D7** (2026-12-25) — Only GitHub's message "not acquired by Runner" counts as no machine.
  A job cancelled by a newer push also has no steps, and restarting that one would cancel the
  newer run.
- **D8** (2026-12-25) — A push to main now skips macOS when its files do not need it (AC5),
  which 054 AC4 did not do. The PR ran the same rules on the same files, main requires PRs to
  be up to date, and the nightly run covers the rest. Linux still always runs.
- **D9** (2026-12-25) — The nightly run is macOS only, at 00:37 UTC (N4).
- **D10** (2026-12-25) — Runs on main no longer share a concurrency group (N5). This corrects
  054 D7, which expected two quick pushes to both run.
- **D11** (2026-12-25) — No new ADR; ADR 0019 gets a dated line, as for 031 and 054.

## Notes
- **N1** — `gh run view 51490957650 --attempt 5`: "The job was not acquired by Runner of type
  hosted even after multiple attempts" and "Due to capacity constraints, jobs targeting macOS
  arm64 runners may experience longer queue times."
- **N2** — The last 60 verify runs, every attempt: 19 macOS jobs with 0 steps, all with the
  message of N1, all cancelled 901-909 s after they were queued. Our limit is 1200 s. None was
  cancelled by concurrency. Jobs that did get a machine waited a few seconds, or about 300 or
  600 s: GitHub seems to try at 0, 5 and 10 minutes and to stop at 15.
- **N3** — actions/runner-images issue 15291, open since 2026-11-10. GitHub staff:
  `timeout-minutes` does not cause it, it is capacity, on `macos-15` and `macos-26`, and
  restarting can take several attempts.
- **N4** — By hour (UTC) in the same runs: no machine at 02, 03, 05, 12-15 and 17; none of
  the 7 jobs at 00 and 01 was left without one. No data for 18-23.
- **N5** — On 2026-12-25 PR 110's run on main waited five minutes for PR 109's, whose macOS
  job was waiting for a machine, and PR 111's waited for PR 110's. GitHub keeps one waiting
  run per group, so a fourth merge would have cancelled PR 111's.
- **N6** — A step without `shell: bash` runs without `pipefail`. `ci-jobs.sh | tee` would hide a
  failure, leave the outputs empty and skip both jobs, which main counts as passed.
