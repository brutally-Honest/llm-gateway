# 052 research

## Progress
- [x] 2026-12-05 branch fix/052-phase3-install-and-hardening from origin/main @ e1a8323;
  spec, research and ADRs 0023-0025 written

## Decisions
- **D1** (2026-12-05) — One PR for phase 3, one commit per item, ACs AC1..AC33 across the
  phase and tagged with their item. Order, models and lanes are the human's phase-3 prompt.
  Item code is written by subagents in isolated worktrees and cherry-picked here. Worktree
  agents start from `main` (memory: worktree-agents-branch-from-main), so lane-A items, which
  build on each other, are briefed to cherry-pick the phase branch's earlier commits into
  their worktree first. If that is refused, they build on main and the main session resolves
  the conflicts while cherry-picking.
- **D2** (2026-12-05) — #2: the limit is `max(30, ceil(2 × shutdown_timeout) + 15)` seconds, the
  plan's formula. It is computed from the config install loads (the one the service reads,
  without the shell's `GATEWAY_*`). Doctor reads the number back from the installed unit
  (`TimeoutStopSec=`) or plist (`ExitTimeOut`) and warns, not fails: a low limit loses
  captures only on a slow stop, and the gateway still works.
- **D3** (2026-12-05) — #3, a change from the plan (the human's call). The plan wrote "the
  resolved path" into `capture.dir`, which is the shell's resolution and the bug itself.
  Instead install writes the folder the service will use:
  - The service manager's own environment decides. On systemd, `XDG_DATA_HOME` from
    `systemctl --user show-environment` (already run by the service check); on launchd,
    `launchctl getenv XDG_DATA_HOME`. When unset or not absolute, `$HOME/.local/share`.
    The shell's `XDG_DATA_HOME` is never read. With `--no-service` or no service manager,
    HOME alone.
  - If a store already exists at the service's path, that path wins, and a store at the
    shell's path is named in the plan and left alone (E3). If neither has a store, the
    service's path is written too: the rule is "where the service stores".
  - A `capture.dir` already set is never changed.
  - Purge deletes the folder `capture.dir` names in the config, the value the service reads,
    and prints it in the confirmation before deleting.
  → ADR-0025 (install now writes one key into a config it used to leave untouched).
- **D4** (2026-12-05) — #3: how the key is written. Install edits the config text, not a
  re-encoded YAML document, so comments and order survive. No top-level `capture:` → a
  `capture:` block with `dir:` is appended. A block-style `capture:` mapping without `dir` →
  `dir:` is inserted as its first child at the children's indent. Anything else (flow style,
  anchors, tabs, a `capture:` that is not a mapping) → no edit; the plan says so and gives the
  line to add by hand (E5). After the edit, install reloads the edited text and checks that
  `capture.dir` is the path and every other key is unchanged; if not, it doesn't write. The
  path is written as a double-quoted YAML string. The file stays 0600 and goes through the
  plan's backup like every changed file.
- **D5** (2026-12-05) — #1: capture off is applied in `netSettings` (cmd/gateway) and in
  doctor's listener list, which reads `config.Listeners`. If `config.Listeners` already
  leaves the proxies and UI out when capture is off, doctor needs no change of its own; the
  subagent checks `cmd/gateway/run.go` to confirm what starts.
- **D6** (2026-12-05) — #10: doctor compares the settings file with `c.Settings(cfg, sandbox)`
  as JSON values (decoded and compared), not bytes, so key order and whitespace don't fail it
  (E8). The sandbox flag doctor uses is the one install recorded or the current
  prerequisite check; the subagent picks the one doctor already has and notes it. The check
  stays in `internal/clients/claudecode` (`CheckSettings`).
- **D7** (2026-12-05) — #20: the starter config is rendered from `config.Defaults()` values,
  and `launchdLabel` becomes the one exported constant the plist and launchctl commands use.
  A test parses the rendered starter config and compares every address with
  `config.Defaults()`.
- **D8** (2026-12-05) — #29, a change from the plan (the human's call). The health routes
  never return the token. The check is challenge-response: the client sends a random nonce,
  the gateway answers HMAC-SHA256(token, nonce). A replayed answer fails, because each check
  sends a fresh nonce, and a squatter can't compute the HMAC without the 0600 file.
  - The check is a `gateway` subcommand, so the shell function needs neither `curl` nor
    `openssl`. Name: `gateway probe`. Exit 0 means "the real gateway answered"; anything else
    means fall back. It prints nothing on success.
  - Token: 32 random bytes from `crypto/rand`, written at each start (0600, its folder 0700),
    replacing the old one through a temp file and rename.
  - Route: `GET /api/identity?nonce=<64 hex>` on the API listener, answering
    `{"mac":"<64 hex>"}`. A nonce of the wrong length or not hex → 400. No token file
    configured → `{"known":false}`.
  - Limit: the subcommand gives the whole exchange 1 s, the same as the old `curl
    --max-time 1`.
  → ADR-0024.
- **D9** (2026-12-05) — #29: where the token file lives and how each side learns it. Install
  resolves `$XDG_STATE_HOME/llm-gateway/gateway-token`, else
  `~/.local/state/llm-gateway/gateway-token`, once (as #24's D8 did), writes the absolute
  path into the shell block and passes it to the service as `-token-file <path>`, next to
  #24's `-uncaptured-runs` and with the same quoting (051 D27). A gateway started without the
  flag writes no token and answers "unknown" (E14). D9 of spec 051 said to move such paths
  into the config if #3 wrote `capture.dir` there; not done in this phase: the flag shipped in
  051 works, and moving it changes two items' contracts at once. Kept as the flip condition.
- **D10** (2026-12-05) — #29: the shell block calls the installed binary by its absolute path
  (as written in the block, with `$HOME`), not `gateway` from PATH, so a PATH entry can't
  stand in for the check. A missing binary falls back like a failed check (E15).
- **D11** (2026-12-05) — Panicking checkpoint: test first, then the reset of `running` (and of
  `dirty`, so a panic doesn't loop) moves into a deferred function in `loop`, beside #18's
  deferred slot release. The panic is still recovered and logged by `logging.Go`.
- **D12** (2026-12-05) — #23: the defaults come from `BenchmarkCheckpointScan` runs recorded in
  Notes, not from guesses. The subagent picks the cap so the slowest first checkpoint stays
  well under a second on this machine, rounded to a plain number, and the batch size so one
  transaction holds the writer for about 50 ms or less. New keys: `effects.files.max_files`,
  `effects.files.scan_budget`, `effects.files.batch_size`; documented in the doc that owns
  `effects.files` and in `config.example.yaml`.
- **D13** (2026-12-05) — #23: "too big to watch" is kept per session in memory in the runner
  (not stored), and reported where the UI and doctor already read effect state. If neither
  can see in-memory runner state, it is recorded as an effect-level marker the session view
  reads. The subagent picks the smaller of the two and notes it. It is not stored in a new
  table: that is a storage change, out of scope for this list (QUICK-WINS section 5).
- **D14** (2026-12-05) — #27: the benchmark is written first, run on the old code, and the
  allocations before and after go in Notes. Commit type `perf(capture)`.
- **D15** (2026-12-05) — #28: the signing tool is `ssh-keygen -Y sign/verify` (the human's
  call), with the public key from the human's `~/.ssh/llm-gateway-release.pub` embedded in
  install.sh. The private key is never read. The namespace is `llm-gateway-release`, so a
  signature made with the same key for anything else doesn't verify here. The signature file
  is `SHA256SUMS.sig`, next to `SHA256SUMS` in the release.
  - When `ssh-keygen` is missing or lacks `-Y verify` (OpenSSH before 8.1), install.sh refuses
    and says which OpenSSH it needs. `LLM_GATEWAY_SKIP_SIGNATURE=1` goes on with the checksum
    only, after printing a warning that the checksum alone proves nothing about who made the
    release. Without that opt-out there is no way to install on such a machine, and a
    script that silently skipped would make the signature pointless.
  - Tests don't get an override variable for the key: an env var that swaps the trusted key
    is a hole. They run a copy of install.sh with the key line replaced by a throwaway key
    made in a temp dir.
  → ADR-0023.
- **D16** (2026-12-05) — Serve failure: its own `fix(server)` commit before #30a, test first,
  so #30a stays behaviour-neutral. The `serveErr` branch runs the same shutdown steps the
  signal path runs (`srv.Shutdown`, the cancel with `core.ErrShutdown`,
  `capt.recordShutdown`), with the tunnel cut first as today.
- **D17** (2026-12-05) — #30a/b/c: refactor commits, scopes `server` (serve), `config`
  (parseFile), `install` (Uninstall). No existing test edited; a new test only for a step that
  had none.
- **D18** (2026-12-05) — #33: do `gateway uninstall` and `gateway doctor` get the same layout?
  - For one layout everywhere: the three commands read as one tool, and the marker set is
    already shared code.
  - Against: doctor's check table and uninstall's plan are each one section with their own
    tests, and they don't have install's faults (no repeated facts, one table each).
    Rewriting them doubles #33's golden files and output churn for little gain.
  - Choice: install gets the full layout. Uninstall and doctor take the marker set
    (✓ – !) and uninstall takes the new-terminal rule (only when it changed the shell file).
    Their sections stay as they are.
  - What would flip it: the human finding doctor or uninstall hard to read after the
    manual check, or a fourth command printing a plan.
- **D19** (2026-12-05) — #33: one printer, in `internal/install`, owns headings, the column
  width, the markers and wrapping at 80 columns. A path is never broken; a line holding one
  long path may pass 80 (E18). No new dependency: wrapping is a few lines of plain Go.
  `docs/install.md`'s sample is checked against a golden file by a test that reads both.
- **D20** (2026-12-05) — Subagent commits blocked by the permission check are committed by the
  main session after confirming the diff holds only the item's files and `make verify` passes
  in that worktree (the human's phase-3 prompt). Each case is listed here.

## Notes
