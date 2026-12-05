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

- **D21** (2026-12-05) — Worktrees have no `bin/` (git-ignored), so `make verify` stopped at
  "golangci-lint not found" for the first two subagents. They ran the other steps; the main
  session ran the full `make verify` in both worktrees with
  `GOLANGCI_LINT=<main checkout>/bin/golangci-lint`, the same pinned linter (0 issues, all
  tests pass). Every later brief passes that variable. Not `make setup` in each worktree: it
  downloads tools, and the binary is already here.
- **D22** (2026-12-05) — #2: the stop limit is its own doctor check, `stop-limit`, a warn that
  doesn't mask the `service` check's own result. It reaches `Render` through a new
  `Paths.StopTimeoutS` field, so the `ServiceManager` interface keeps its shape; 0 (golden
  tests) means the default config's 10 s, so the goldens now read 35. An unreadable value
  warns too (E2).
  Opus review (2026-12-05): needs changes. The launchd poll for the old job after bootout
  stayed a fixed 35 s while `ExitTimeOut` now follows the config, so a reinstall with
  `shutdown_timeout: 20s` during a long stream could fail and leave the gateway down; the
  same after lowering the timeout, since the loaded job runs under the old plist. Fixed in
  the #2 commit (amended in the builder's worktree, so the item stays one commit): install
  reads the old plist's limit, carries the larger of old and new to `Start`, and polls for
  that plus 5 s. Verified by `TestLaunchdReinstallWaitsForOldStopLimit` (fails with the
  poll forced back to 35 s) and `TestDoctorStopLimitLaunchd` (the plist read-back the
  review found untested).
- **D23** (2026-12-05) — Panicking checkpoint: the deferred reset is guarded by a local
  `inCheck` flag, so it runs only when a panic unwinds out of the checkpoint. An
  unconditional defer could clear the state of a newer loop that started after a normal
  return. No second `recover`: `logging.Go` stays the one place a panic is logged. A session
  already ended whose checkpoint panics is left for the hourly sweep.
  Opus review (2026-12-05): ship with nits, no concurrency bug (one loop per session, the
  reset is the dying loop's last access under `mu`, no double slot release, a repeating
  panic fails once per hook). Known limits, kept: a hook that arrives during the panicking
  checkpoint only set `dirty`, which the reset clears, so those changes wait for the
  session's next hook; and a SessionEnd during the panicking checkpoint leaves the session's
  memory entry to the hourly sweep (`evictAfter`, 1 h) and its snapshot to retention.
  Verified by `TestRunner_PanickingCheckpointDoesNotStopSession` (-race -count=20; fails
  with the old runner.go) and `TestRunner_ScanLimitPanicFreesSlot`.
- **D24** (2026-12-05) — #27: `Exchange.JoinBodies` joins each body once at the start of the
  worker's `process`, and `Body.Bytes` returns that slice without a copy when the body is one
  chunk of its full size. The bytes are read-only by contract (documented on `Bytes`). The
  tees' chunk copies are dropped once joined, so they can be collected during parse and
  store. The new gauge `gateway_capture_worker_bytes` shows the joined bytes the workers
  hold. The peak per body is unchanged (chunks and the joined slice coexist while joining);
  the saving is the second join.
  Opus review (2026-12-05): ship with nits; no reader mutates the shared slice (store,
  `contentcoding.Decode`, the anthropic parser checked), and `letGo` clears only the tees'
  copies, not the reservation, which `Release` still returns at the end of `process`. The
  tees are sealed before `Submit`, so no join races a write. Correction to the line above's
  first draft: the joined bytes are not outside the 256 MiB budget. Once the chunks are let
  go, the joined slice sits under the same reservation until the exchange is stored; only
  the brief overlap while joining is extra. The comments and docs/observability.md were
  reworded, and tests added for the chunk release and the gauge returning to 0.
- **D25** (2026-12-05) — #28: the `-Y` probe runs `ssh-keygen -Y verify` with no other
  arguments and reads its message: "unknown/illegal/invalid option" or "unsupported" means
  old, a message naming `verify` means new. It runs nothing and reads no key, and a patched
  version string can't fool it. It runs before any download. The principal is
  `release@llm-gateway`, and `allowed_signers` also restricts the key to the namespace.
  `LLM_GATEWAY_SKIP_SIGNATURE=1` applies only when `ssh-keygen` can't verify; a bad or
  missing signature with a working `ssh-keygen` still stops (tested). The checklist signs
  every rc and the final release, after `make dist`, which rewrites `SHA256SUMS`.
  Opus review (2026-12-05): ship with nits. Verify runs before any line of `SHA256SUMS` is
  read; nothing swaps the key or waives a failed check. Fixed in the #28 commit (amended in
  the builder's worktree): `TestInstallShEmbeddedKeyFingerprint` pins the embedded key's
  fingerprint (SHA256:7EQ19I20fHdsRFCOwg5gA/cAgqdEm2AxbPR/UzDVhBU), since every other test
  swaps it out; the probe runs under `LC_ALL=C`. ADR 0023 corrected: the opt-out applies
  only when `ssh-keygen` can't verify, and it now names a known limit (a signed older
  release can be served on the "latest" path; nothing binds the signature to a version).
- **D26** (2026-12-05) — #3, the purge rule, the main session's call after two rounds:
  purge deletes the folder `capture.dir` names only when it is empty or every entry in it is
  one the gateway makes (`gateway.db` and its `-wal`/`-shm`/`-journal` files, `blobs`,
  `view-cache`, `last-shutdown.json*`). Otherwise it keeps the folder and lists it ("holds
  files the gateway did not make; delete it by hand"), and the rest of the purge goes on.
  Before that, a guard refuses an empty, relative or root path, and home or any parent of it,
  compared by `os.SameFile` as well as by name, so a symlinked parent or a case-insensitive
  disk can't reach home. A symlinked `capture.dir`, or a symlink inside it, is kept, never
  followed.
  - For deleting what the config names: it is the service's folder, which is the point of #3.
  - Against: purge is the one command that deletes user data. Before #3 a hand-set
    `capture.dir` was kept, and a value like `~/Documents/llm` holds more than captures.
  - History: the builder's first version deleted whatever `capture.dir` named; the second
    required `gateway.db`. The Opus review then showed the guard was lexical only: with
    `/home` linked to `/var/home` (Fedora Silverblue), a `capture.dir` of `/home/u` passed,
    held `gateway.db`, and `RemoveAll` took the home folder (reproduced in a scratch dir).
  - What would flip it: the store gaining a new top-level file. Purge then keeps the folder
    until the name list in `gatewayMade` learns it, which fails safe.
  Other #3 calls: `ServiceManager.DataHome` reads systemd's `show-environment` (its `$'…'`
  quoting unquoted; anything it can't parse falls back to HOME with a plan note) and
  `launchctl getenv`. `loadInstallConfig` no longer fills a default `capture.dir`, so an
  unset value stays visible. A symlinked `config.yaml` is not edited; the plan prints the
  line to add. The reload check writes its copy in a temp folder beside the config (0700),
  not in /tmp, since the config may hold keys. Existing purge fixtures were renamed from
  `store.db` to `gateway.db`, the real store name, which the new rule reads.
  Re-review (2026-12-05): ship. Two of its nits were applied: the folder is checked again
  right before `RemoveAll`, since the question can sit open while a file is dropped in
  (`TestPurgeRechecksFolderBeforeDeleting`, which fails on the previous version, checked by
  the main session); and systemd's `\a \b \f \v` escapes are accepted. Kept as is: a
  `--dry-run` creates and removes the reload-check folder beside the config (0700). It writes
  nothing the user keeps, and skipping the check would make a dry run report an edit that a
  real run might refuse.
- **D27** (2026-12-05) — #23, a deviation from AC18's literal wording ("not run again for
  that session"): the mark is per folder. A marked folder is never scanned again in that
  session, but the session's other folders, git folders included, keep their checkpoints.
  Stopping every checkpoint of the session would drop effects that cost nothing to watch,
  which puts the lower priority (speed) above the higher (observability).
- **D28** (2026-12-05) — #23 defaults, from `BenchmarkCheckpointScan` and
  `BenchmarkSnapshotBatch` (Notes): `max_files: 10000` (a first checkpoint costs ~40 µs a
  file, so 10k is ~0.35-0.48 s and 50k is ~2 s); `scan_budget: 2s` (about 4× the 10k first
  checkpoint, room for a cold disk); `batch_size: 2000` (~13 µs a row, so ~25 ms holding the
  writer, under D12's 50 ms).
- **D29** (2026-12-05) — #23 (D13 resolved): the marks live in runner memory, as D13
  preferred; the gateway runs the UI, the API and the runner in one process. The session view
  gets them at request time, filled into a copy so cached views stay clean. Doctor reads a
  count, `unwatched_folders`, from `/healthz`, which it already reads, and warns in a new
  check, `watch-limits`. `status` ignores the count: a folder too big to watch is not a
  capture loss. Marks survive session eviction and go with the hourly sweep after
  `snapshot_retention`; a restart clears them.
- **D30** (2026-12-05) — #23: a baseline written in batches stores its root marker row last,
  and the loader ignores a root with no marker, so a crash between batches can't leave a
  partial snapshot that reads as complete and reports false "created" effects. The first
  batch drops the root's old rows (`store.Checkpoint.ClearRoots`). Only baseline rows are
  batched; a checkpoint with effects stays one transaction, so effects and their snapshot
  rows stay atomic.
- **D31** (2026-12-05) — #1: capture off is decided once, in `config.UIServed` and
  `config.ProxiesServed`, which `config.Listeners`, doctor's listener checks, `netSettings`
  and the install summary all read. Before, doctor had its own copy of the conditions,
  which is how the bug happened. With capture off, a non-loopback UI or proxy address now
  loads, since nothing binds there. A process that turns capture on (by file or `GATEWAY_*`)
  checks them at its own start, so nothing binds off loopback (Opus review traced Load:
  overrides first, then the check). `validateUI` and `validateEffects` keep checking the raw
  flags (a UI address equal to the API's is refused even with capture off). Stricter but
  safe, and changing it is out of #1's scope. The hooks route is always mounted, so the
  settings' hook URLs stay live with capture off; events are counted, not stored, as before.
- **D32** (2026-12-05) — #10: doctor builds the expected settings with `Client.Settings(cfg,
  pre.SandboxOK())`, the same call install makes (doctor holds no recorded sandbox flag, and
  the preflight is the value install used). `Client.CheckSettings` now takes `want`, and the
  comparison stays in `internal/clients/claudecode`. After the Opus review it compares a
  subset: what the expected document holds must be in the file with the same value; keys
  the user added (top-level, env, nested under `sandbox`) are ignored and never named or
  printed. The gateway-owned env vars (`HTTPS_PROXY`, `HTTP_PROXY`, `NO_PROXY`,
  `NODE_USE_ENV_PROXY`) and a gateway sandbox block still fail when present but not
  expected, which is the network-off and capture-off case. The review found the first
  version failed the `allowAllUnixSockets` workaround that docs/clients/claude-code.md
  suggests, forever, and could echo an `ANTHROPIC_API_KEY` into `doctor --json`. With a
  config that doesn't load, the check warns "not checked" instead of comparing against the
  defaults. The builder wrote the fix before its tests and showed the fail-before by
  stubbing the comparison out.
- **D33** (2026-12-05) — #20: the launchd label's one copy is `startup.LaunchdLabel`; startup
  already held it (for `XPC_SERVICE_NAME`) and install already imports startup, while the
  label is not config. The starter config, the preflight port list and its health URLs come
  from `config.Defaults()`. The output stayed byte-identical (goldens unchanged), so the
  commit is a refactor. `TestStarterConfigMatchesDefaults` loads the rendered starter with
  the real loader; the builder showed it fails when one literal is put back (Haiku item,
  reviewed by the main session). Still literal after #20: the "Ports 7195–7199" row text,
  which #6 rebuilds from the probed addresses, and the defaults named in docs prose.
- **D34** (2026-12-05) — #6: preflight loads the config once (`Env.LoadConfig`, as the
  service reads it) and probes `config.Listeners`, each on its own host. `PortProbe` became
  `func(host, port)`. A missing or invalid config probes the defaults silently, so the plan
  reports the config error once (E10); doctor loads the config itself and still reports it.
  The row reads "Ports 7195, 7197, 7198, 7199" (`host:port` for a host other than
  127.0.0.1), and the busy-port fix text says to move the listener in the config. The
  own-gateway health URLs come from the configured API and UI addresses. After the Opus
  review: a bind error other than "in use" (127.0.0.2 on macOS, `::1` with IPv6 off) reads
  "cannot bind <host>: …" instead of "an unknown process", and an address `CheckListenAddr`
  refuses is never probed, so preflight never binds off loopback. The builder's fail-before
  was a compile error. The reviewer ported the tests to the parent and showed behavioural
  failures, e.g. a busy 7198 still blocked after the proxy moved to 7298, and 7298 was never
  probed. Known limit, in QUICK-WINS section 6: without `lsof`/`ss`, a moved port held by
  another program counts as the running gateway's.
- **D35** (2026-12-05) — #12: preflight parses the health bodies. The API's `/healthz` is the
  gateway's when `status` is non-empty and `since` is present. A degraded gateway (capture
  lost something) still answers 200 and still serves, so it counts. A bare
  `{"status":"ok"}` from another service does not. Cost: a gateway from before spec 045,
  which answered that bare body, now reads as an unknown process; stop or upgrade it and
  install again. The UI's `/api/health` counts on `ok: true`, as loose as before. Test bodies
  come from the real `server` and `ui` handlers served over loopback, so they can't drift
  from the code (Haiku item, reviewed by the main session). Cherry-picking it hit one test
  line #6 had removed (a stale busy 7196); resolved by keeping #12's real body without it.
- **D36** (2026-12-05) — #9: a new `writeThrough` resolves the rc link (chains, relative stow
  links) and renames a temp file beside the real target, keeping its mode. Only the shell
  file uses it (a `viaLink` field); `writeAtomic` is unchanged, so a symlinked `config.yaml`
  stays not editable (#3). The `.bak` goes beside the link, not into the dotfiles folder,
  where stow or git would pick it up. A dangling link, or a link into a location that isn't
  writable (home-manager's `/nix/store`, a read-only mount), is an off-feature: install
  prints the block to add by hand and goes on. The Opus review found the read-only case
  failed at apply time, after other files were written. The plan shows
  `~/.zshrc (→ <target>)`, so the user sees a dotfiles file is being edited. Install-state
  records the link path and resolves it on each run, and uninstall only rewrites a file that
  holds the marker block. If install created the rc file and the user later linked it,
  uninstall empties the target through the link rather than deleting the link; the empty
  target stays in the dotfiles folder.
- **D37** (2026-12-05) — #11: install renames a broken `install-state.json` to
  `install-state.json.broken-<UTC, e.g. 20261205T070809Z>` (`.1`, `.2` on a collision; mode
  0600) as the first step of apply, then rebuilds the state as a fresh install. Install
  never deletes it; `uninstall --purge` does, with the config folder. In a rebuild, a
  settings file byte-identical to install's output counts as install's own, and so does an
  rc file holding only the block, when it is a regular file, never a link (#9). The service
  file is recognised by its managed mark as before. What only the lost state knew is not
  restored by a later uninstall: earlier `.bak` copies, a replaced `claude` function, the
  user's own earlier service. The `.broken` copy and the `.bak` files stay on disk for a
  manual restore. The state file is now 0600 on every path; it was 0644 except after a
  rebuild, which the Opus review flagged. It sits beside the 0600 config and maps the home
  layout.
  - For 0644: it holds paths, not secrets.
  - Against: the `.bak` and `.broken` copies are already 0600, and nothing else reads it.
  - What would flip it: another user or tool needing to read the state.
  Known limit: if apply fails after the move, the next install runs as a fresh install, not
  a rebuild. The settings file then gets a `.bak` of install's own output, and an rc holding
  only the block is not marked Created. Nothing is lost; only tidiness suffers.
- **D38** (2026-12-05) — The #29 reviewer bisected a regression to #23: with capture off,
  `/healthz` answered 500, because the new unwatched-folder count read a nil capture run.
  Main and #23's parent answer 200. #23's builder added `TestRun_HealthzWithCaptureOff`
  (it fails before the fix) and guarded the nil case, amending #23's commit. The branch
  was rebuilt from #23's parent with the later commits re-picked and their notes copied,
  so #23 stays one commit. The rebuilt tree differs from the old head only by the guard
  and the test.
- **D39** (2026-12-05) — #29 as built:
  - **Package and route.** The token, the HMAC answer and the client check live in a
    neutral `internal/identity`. The route is on the main listener (`listen_addr`), the
    port a squatter would take, so it works with capture off.
  - **Shell function.** `ShellFunc` takes the API URL, the settings path, the record path,
    the binary path and the token path. The binary is `"$HOME/.local/bin/gateway"`, never a
    PATH lookup.
  - **Address binding.** After the Opus security review, the MAC binds the configured listen
    address with the nonce, so a gateway on another address holding the same token can't
    answer for a relaying squatter.
  - **Token-file guard.** The probe trusts the token file only when it is a regular file,
    not a link, owned by us, mode 0600 or tighter, in a folder only we can write. It opens
    with `O_NOFOLLOW|O_NONBLOCK` and reads at most 33 bytes. The gateway refuses to write
    into a folder others can write. This closes a planted token under a shared
    `XDG_STATE_HOME`, and a FIFO or `/dev/zero` hang. Platforms other than Linux and macOS
    fail closed.
  - **Hand-started gateways.** `manualStart` prints `-token-file` (quoted), so a gateway
    started by hand can still be trusted.
  - **Doctor.** It does not run the identity check (section 6).
  - **curl.** Preflight keeps `curl` for install.sh and Claude Code's installer.
  - **Known limits.** The check runs once at launch (ADR 0024). A group-writable state
    folder, for example one made by hand under umask 002, makes the function fall back.
    I checked the mode of this machine's folder only (0700, owned by the user) and changed
    nothing.
- **D40** (2026-12-05) — Serve failure as built: the `serveErr` case logs, sets
  `serveFailed` and breaks into the signal path's shutdown block, so the steps exist once
  and keep their order (tunnels cut first, phase-1 #16). The tail returns `exitRuntime`
  before reading `serveErr` again, which would block: the channel holds one value and it
  was consumed. "gateway stopped" is not logged on this path, as before. A serve failure
  now waits up to `shutdown_timeout` for calls in flight, as a signal does. The test helper
  `failingListener` gained `acceptWhileOK`, so it can hand out real connections before it
  fails. Its old callers are unchanged.
- **D41** (2026-12-05) — #30b and #30c passed Opus reviews with differential probes:
  - #30b: 75 malformed or valid YAML files through the old and new `parseFile`, with
    byte-identical errors, values and line maps;
  - #30c: 27 uninstall scenarios in a fake HOME, with byte-identical stdout, exit codes,
    commands and file trees.

  The four flat config blocks (capture, hooks, ui, tracing) share one walker, because their
  bodies were identical. #30b's subject wrote `parsefile` in lowercase; the main session
  reworded it to "split the config file parser into named steps" when picking it.
- **D42** (2026-12-05) — #33 as built:
  - **The printer.** It lives in `internal/install/layout.go`. Name column 16, state
    column 9, detail from column 33. Sections: Preflight, Environment (the headed summary
    block, no marker), Do by hand, Notes, Plan, Summary, Installed, Off.
  - **Each fact once.** Preflight states a problem once, Off says only "off" with its
    effect, and the fix appears once under Do by hand.
  - **Service.** It is one row; its kind and log hint sit under it.
  - **Plan.** The binary row says "from the running gateway", not the temp source path,
    which made the golden depend on the machine; `--dry-run` still shows the path. Plan
    rows share Installed's columns.
  - **Dropped notes.** "Config … kept" is dropped, because the plan's `keep` row says it.
  - **Doctor and uninstall.** Doctor maps warn to – and fail to !; its JSON levels are
    unchanged. Uninstall's kept items get –.
  - **Renamed preflight rows.** "Ports", "Shell", "AppArmor (bwrap)", so the name column
    stays 16 wide.
  - **Lines you copy (E19).** The builder kept the by-hand shell block verbatim. Under
    review the main session found the printer had broken a command ("journalctl … -f",
    split before `-f`) and wrapped diff lines with ↪. The decision: commands, shell-block
    lines and diff lines are never wrapped, and AC31's check allows them as it allows E18's
    path. The spec gained E19. pr.md lists it as a deviation, since AC31 as written said
    "no line".
    - For wrapping everything: AC31 is literal, and 80 columns reads well.
    - Against: the real probe line is about 120 columns, and a wrapped line pasted into a
      shell or compared with the rc file is wrong, which is worse than a long line.
    - What would flip it: the shell block itself using `\` continuations to fit 80. That
      changes the rc block and its goldens, which is its own change.
- **D43** (2026-12-05) — #33 after its Opus review:
  - **Method.** The reviewer rendered 27 scenarios at the parent and the commit. What
    install does (files, commands, prompts, exit codes) was unchanged.
  - **Blocking finding.** The reason a shell file is left alone (a dangling link, or a link
    into a read-only place) had moved to Off, after install, so `--dry-run` and a declined
    run never showed it. It is now a Plan note before `Proceed?`, and Off says only
    "claude function: off".
  - **One Do by hand section.** Its heading holds every manual step once (dependencies, the
    start command, the shell lines) and is printed before `Proceed?`. This fixes fish
    saying the fix twice, and two headings when the sandbox was off and `--no-service` was
    given.
  - **Offers.** An offer is a short question that no longer repeats the Preflight line.
  - **Wrapping.**
    - Every prose `printf` goes through the printer.
    - Bare `gateway install|uninstall|doctor`, `make X` and `rm X` are kept whole.
    - `run:` and `log:` need a word boundary.
    - The AC31 test exempts lines by kind (`Env.verbatim`), not by indent.
  - **Layout.** "Done" comes last, beside "Open a new terminal". Key/value rows put the
    value at column 22. The goldens use realistic systemd strings, so the
    `docs/install.md` sample reads true.
  - **Doctor JSON.** The `name` values for two checks changed ("Shell", "AppArmor
    (bwrap)"); nothing in the repo reads them, and the PR states it.

## Notes

### #27 BenchmarkSinkProcess (2026-12-05)
`go test -run '^$' -bench BenchmarkSinkProcess -benchmem -count 5 ./internal/capture/`, an
8.8 MB request body in 32 KiB chunks and a 4 KiB reply, AMD Ryzen 5 5600G. Medians:

| | B/op | allocs/op | ns/op |
|---|---|---|---|
| before (main @ e1a8323) | 17,621,461 | 6 | 8,520,875 |
| after | 8,806,899 | 4 | 10,881,638 |

Bytes allocated per exchange halve (AC22). Time is noisy (5.2-13.0 ms per run after) and is
not claimed as a win.

### #23 BenchmarkCheckpointScan and BenchmarkSnapshotBatch (2026-12-05)
Synthetic non-git tree in `b.TempDir()`, 100 files per folder; Ryzen 5 5600G, warm page
cache. Old code, no limits:

| files | first checkpoint | repeat | first, memory |
|---|---|---|---|
| 1,000 | 40.2 ms | 7.3 ms | 11.7 MB, 46.5k allocs |
| 10,000 | 476.7 ms | 106.7 ms | 117.5 MB, 462k allocs |
| 50,000 | 1,964 ms | 342.6 ms | 588.6 MB, 2.31M allocs |
| 100,000 | 4,271 ms | 921.9 ms | 1.18 GB, 4.62M allocs |

One `SaveCheckpoint` of N snapshot rows (one transaction): 100 rows 1.4 ms, 1,000 13.1 ms,
2,000 25.1 ms, 5,000 64.0 ms, 10,000 195 ms.

New code with the limits lifted (batching only): first 10k 343.6 ms, 100k 3,375 ms; repeat
10k 72 ms, 100k 736 ms (same as before within run-to-run noise). With the shipped defaults:
first 1k 34 ms, 10k 339 ms, 50k and 100k 10.8 ms (given up at the cap).
