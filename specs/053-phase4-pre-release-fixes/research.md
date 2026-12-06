# 053 research

## Progress
- [x] 2026-12-06 branch fix/053-phase4-pre-release-fixes from main @ 4109188; spec and plan
  written, approved by the human with eight answers (spec, "Decisions taken at approval")

## Decisions
- **D1** (2026-12-06) — This phase has a `plan.md`, which AGENTS.md's workflow does not use. The
  human asked for it in the phase-4 prompt and approved it. It holds order, models and lanes
  only; the spec stays the source of intent.
- **D2** (2026-12-06) — Item numbers are the bullets of QUICK-WINS section 6 counted from 1
  (#1 the DecodeLimit entry … #24 the fallback line). The human's prompt uses that numbering.
- **D3** (2026-12-06) — install.sh's steps follow ADR 0023 (human, approval point 1): [2/4]
  fetches `SHA256SUMS` and `SHA256SUMS.sig` and verifies; only then is the archive name read,
  in [3/4]. No ADR 0028.
- **D4** (2026-12-06) — #7: the identity route is mounted on the API listener only
  (`cmd/gateway/run.go`, `identity.Mount`). The identity-check fallback (approval point 4) runs
  against the probed port, as the human asked, so it can pass only for the API port. A UI or
  proxy port with no lsof, no ss and no `/proc` stops the install. Crediting those ports from
  the API port's answer would bring back #7's own bug (a moved listener held by another program
  while the gateway answers on the API port). In practice Linux always has `/proc` and macOS
  always has `/usr/sbin/lsof`, so this case is rare.
- **D5** (2026-12-06) — #24: `gateway probe` prints the reason alone on stderr (no
  `gateway probe:` prefix), so the function relays it as is; the reasons come from typed errors
  in `internal/identity`, and doctor (#11) prints the same `Error()` text.
- **D6** (2026-12-06) — The shell row's detail is `~/.zshrc: adds the claude function (N
  lines)`: the human's two-space separator would be folded by the wrapper, which splits on
  spaces, so a colon separates the path from the words (approval point 8).
- **D7** (2026-12-06) — The settings merge lives in `internal/clients/claudecode`
  (`MergeSettings`), reached through a new `Client.MergeSettings` field, so `internal/install`
  still names no client. → ADR-0026.

## Notes
- install.sh already had `LLM_GATEWAY_BASE_URL` (spec 024) and it never skipped the signature
  check: only `LLM_GATEWAY_SKIP_SIGNATURE=1` does, and only when `ssh-keygen -Y verify` is
  missing. AC37 adds the docs and a test.
- The install goldens were stale because `testClient()` has a one-line fake function and the
  fake service manager prints `systemctl --user start`; the doc test compared the doc with that
  stale golden, so both agreed and passed (#23).
- Go has no terminal check in the standard library apart from `ModeCharDevice`, which is true
  for `/dev/null` too; `real.go` already rules out `/dev/null`. The style layer uses an ioctl
  through `syscall` (TCGETS on Linux, TIOCGETA on macOS), so no `golang.org/x/term`.
