# 056 research

## Notes
- (2026-12-09) Repro on Linux: Claude Code 2.1.340, `--permission-mode auto` (the user's
  `~/.claude/settings.json` also sets `defaultMode: auto`). The installed `claude` is a shell
  function that adds the real gateway's settings, so runs used `~/.local/bin/claude` by path
  with only the throwaway gateway's `--settings`. Gateway: `bin/gateway -config <tmp>` with
  ports 17495/17497/17498/17499 and `capture.dir` in the scratchpad, `HOME` pointed at a temp
  home. `gateway hooks print` with that config produced the settings.
- (2026-12-09) `-p` mode never calls the classifier (GET and POST curl). An interactive run
  (driven through `script` and a FIFO; the folder-trust dialog defaults to "No, exit")
  made: quota probe (429, `max_tokens:1`, user text `quota`), title generation, two main
  calls. Still no classifier for a POST, nor for writing `../outside/note.txt` and
  uploading it. No `PermissionRequest` hook fired. Conclusion: classifier off for this
  account/device. The Mac is under company managed settings, which most likely turn it on.
- (2026-12-09) The missing prompt: capture stores the whole body (32 MiB limit). The cut is
  `timeline.cut` at `Options.Cut`, which the UI sets to `entryCut` = 16 KiB
  (`internal/ui/entries.go:12`), applied to every entry's text in `exchangeBody` before
  the view builder splits reminders (`view_turns.go` renderTurn → `SplitReminders`). It
  keeps the head; Claude Code puts reminders first and typed text last.
  `buildTurns` matches the UserPromptSubmit hook to the turn (`pick`) but keeps only
  `pick.at`; `hookText` is used only for hooks-only and background turns.
- (2026-12-09) Wording sources: `story.js:636` "The prompt was cut when it was stored.",
  `story.js:639` and `session-page.js:244` "(no prompt text)", `export/markdown.go:145`
  "(prompt cut short)".
- (2026-12-09) View cache identity (`disk_cache.go` buildIdentity) hashes the gateway
  executable, so a new binary invalidates every cached view.
- (2026-12-09) Prices: https://platform.claude.com/docs/en/about-claude/pricing, read
  2026-12-09. Claude Sonnet 5 row: $2 input, $2.50 5m write, $4 1h write, $0.20 cache hits,
  $10 output; footnote 3: the $2/$10 launch price "is now the standard price", the planned
  1 Sep 2026 rise "will not occur". Model ID `claude-sonnet-5`, released June 30, 2026:
  https://platform.claude.com/docs/en/models/sonnet-5/overview, read 2026-12-09.
- (2026-12-09) Doctor: identity check's not-answering fix is `svc.StartHint(p)`
  (`doctor.go:380`), which for launchd is always `kickstart -k`, whatever the load state.
  The service check already uses `LoadHint` for "installed, not loaded".
- (2026-12-09) `command claude` bypasses the shell function, so such runs are neither
  captured nor written to `uncaptured-runs`; only a `claude` run that falls back is counted
  (docs/clients/claude-code.md, the function).
- (2026-12-09) Grouping inputs the Mac fixtures must keep: per-call user texts (side-call
  markers in `claudecode/rules.go`), message equality across calls (threads and
  carried prefixes), tool_use ids (hook matching), hook phases and times (turn start).
  So the capture's sanitiser replaces text deterministically: equal originals get equal
  placeholders, different originals different ones.

## Decisions
- **D1** (2026-12-09) — Fix item 2 in the view builder, not in capture or the generic cut:
  the cut is client-agnostic and cannot tell reminders from typed text; the builder already
  calls the profile's `SplitReminders`. It reads the prompt message's full text for the one
  message that starts each turn.
- **D2** (2026-12-09) — `claude-sonnet-5` row from 2026-06-30, not empty: the user asked
  for the effective date. The page gives the release date and says the price never changed,
  so one dated row is exact. Calls before it cannot exist.
- **D3** (2026-12-09) — The Mac capture script uses `osascript -l JavaScript` (JXA) for
  JSON work: python3 is not always on macOS (a stub that offers the Xcode tools), and JXA
  ships with every macOS. The same sanitiser file runs under node for the test here.
  Hook payloads come from `sqlite3 -readonly` (stock on macOS). Blob payloads (over 4 KiB,
  zstd) are listed by size only, since macOS has no zstd.
- **D4** (2026-12-09) — The capture fails closed. It keeps full (scrubbed) text only for
  calls that look like the classifier (`<user_claude_md>`, `<transcript>` or `<severity>`
  in the request or response); every other system prompt, system-role message, reminder and
  tool description is reduced to an outline (first line, top-level headings, size, hash).
  The last step refuses to write if any identifying word is still in the output. If a
  classifier call is missed, the cost is detail, never a leak.
- **D5** (2026-12-09) — The capture's placeholders are deterministic within one run
  (salted FNV hash; UUIDs and SHA-256 values mapped to numbered stand-ins), so equal texts
  stay equal across calls and the thread and prefix grouping can be rebuilt from the
  fixture. Text deltas are merged per content block before scrubbing, so a word split
  across deltas is still found.
- **D6** (2026-12-09) — Identifying words match as whole words: name parts such as "Pro"
  would otherwise eat the middle of "prompt".

## Notes (capture script tests, 2026-12-09)
- On the item-1 store (4 real calls, 7 hooks): the first draft leaked CLAUDE.md headings
  through reminder outlines, MCP names listed in text, the full `role: "system"` message
  Claude Code 2.1.340 sends inside `messages`, and inline MCP tool definitions
  (`tool` blocks with a `definition`). All four are fixed; a re-run found none of them.
- On a synthetic store (a stub upstream plus a throwaway gateway, two made-up
  classifier-shaped calls and a UserPromptSubmit hook with the user name, host name, a
  made-up company, an autoMode settings line and CLAUDE.md headings planted): both calls
  were flagged and every planted value was gone. `--redact delta` (a word that is also a
  JSON key) refused to write. An existing `--out` is refused without `--force`. The store's
  files were byte-identical before and after a run.
- **D7** (2026-12-09) — Doctor's identity fix comes from one helper, `startFix`, that reads
  the service's state: not installed → `gateway install`, installed but not loaded →
  `LoadHint`, loaded → `StartHint`. launchd's `LoadHint` puts `launchctl enable … &&` in
  front for a disabled job, so the service and identity checks give the same command (E8).
  A wrong-token answer while the service is not loaded means a gateway started by hand; the
  fix says to stop it, then load the service.
- **D8** (2026-12-09) — "Stop it now" is `systemctl --user stop` and `launchctl bootout`, not
  doctor's StopHint (`disable --now` on systemd), so the gateway comes back at the next
  login as the brief asks; turning start at login off is its own row. The docs test builds
  each command from the service code (hints, unit, label, uid, home) and checks the section
  quotes it, and checks the fallback line against the claude function's golden blocks.
- **D9** (2026-12-09) — The whole prompt text is read back from the call's `UserTexts`
  (already loaded whole for the side-call rule), matched by prefix and exact length, so no
  new store read is needed. A message with an image fails the length match (the entry holds
  a `[media]` placeholder) and falls back to the cut text, then to the hook (AC3).
- **D10** (2026-12-09) — Reminders share the text budget left after the typed text, each
  keeping at least 256 bytes so every one still says what it is; the page reports the bytes
  left out. `prompt_truncated` is replaced by `prompt_source`, `reminders_omitted_bytes` and
  `message_omitted_bytes`; the UI's notes say what the page left out, never that storage cut.
- **D11** (2026-12-09) — The hook fallback only fires for a call turn whose stored message
  cannot be read back whole. A turn starts only when its stored request holds typed text
  (CallFact.Main), so in the reported bug the stored text is read back and the hook is not
  needed. Known limit: in the fallback case the sessions-list title and search still read the
  stored text, not the hook's prompt (AC6 holds whenever the stored text has the typed
  text). Matching hooks to turns in the incremental digest was left out to keep old sessions'
  digests unchanged.
- **D12** (2026-12-09) — The disk view cache's `diskFormat` goes from 1 to 2. The build
  identity already hashes the executable, so a new binary never reads an old build folder;
  the bump also makes any old entry a miss by format alone. The damage test now rewrites an
  entry to the previous format instead of 99.
