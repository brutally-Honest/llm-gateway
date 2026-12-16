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

## Notes (Mac capture, 2026-12-10)
- `~/056-classifier-sanitised.json`, 332,865 bytes, Claude Code 2.1.341, auto mode, one
  typed prompt that ran one Bash curl. Kept outside the repo; nothing is copied from it but
  the request shape. The fixtures' text is made up.
- Six calls: quota probe (429, `max_tokens` 1), title generation (0 tools), main call
  (20 tools, `tool_use` Bash), classifier (`claude-sonnet-5`, `max_tokens` 64, no tools,
  thinking disabled, not streamed), main call (`end_turn`, the answer), prompt suggestion
  (`client_disconnected`). Hooks: UserPromptSubmit, PreToolUse, PostToolUse,
  PostToolBatch, Stop, SessionEnd.
- The classifier's canonical request event holds `has_tools:false`, `tool_names:[]`,
  `max_tokens:64`, `reasoning_requested:false`, `has_system:true` and a `system_hash`; the
  system text itself is not in the events. Its two user messages: the `<user_claude_md>`
  message, then six text blocks (`<tools-used-before-summary>…`, `<transcript>`, one JSON
  line per transcript entry, `</transcript>`, the closing instruction). The timeline
  joins a message's text blocks with "\n", so the joined text holds both transcript tags.
  The answer is one text block, `<severity>3</severity>`.
- The closing instruction of this kind starts "Stage 1 does NOT apply user intent…", and
  the other kind's (from the user's first report) asks for `<category>` too: two stages of
  one classifier. The stage names are one phrase each, so the rule does not use them.
- Item 4 reproduced from the capture's order: call 4 has a prompt and is in its own
  thread, so `CallFacts` made it main and `buildTurns` started a turn on it; call 5
  (main thread) joined that open turn; turn 1 kept call 3 only (`tool_use`, no answer),
  and `turnTimes` gave it "interrupted" since the session was not active.
- Side-call decisions are made in four places, all through `CallFactsWith` or the
  digest: the view (`CallFacts`), the UI facts (`callFactsBoth`), the incremental state
  (`State.UserTexts` → `callFactsFrom`) and the session digest (its own `IsSideCall` call
  for errors and generated titles, then `CallFactsWith` for the title).

## Decisions (items 3–5)
- **D13** (2026-12-10) — The second classifier kind is taken to be of call 4's family
  (one-shot, its own thread, no tools, answer a grade): only its user text and answer
  start were seen. The rule needs only what both kinds certainly share (the two user-text
  markers and a grade answer), so a guess about its tools or `max_tokens` cannot make it
  a turn: with tools, its grade still makes it a side call.
- **D14** (2026-12-10) — Markers are two structures, both required: a closed
  `<transcript>…</transcript>` block in any user text, and the last user text asking for
  `<severity>N</severity>`. The CLAUDE.md block only names the kind. The stage sentences
  and the system prompt are not used: one phrase each, and the system text is not in the
  canonical events (only its hash, which changes whenever the rules text does).
  `max_tokens` (64) is known for one kind only, so it is not used either.
- **D15** (2026-12-10) — Sure vs unsure. Markers plus a grade answer → "auto-mode
  classifier (…)". Markers with no answer (in flight, failed), or with no tools and an
  answer that is not a grade → "possible auto-mode classifier (…)", still a side call:
  the safer outcome the brief asks for. Markers with tools and a non-grade answer → not a
  side call: that is a typed prompt quoting the classifier (as this very brief does), and
  hiding a real turn would break its thread's grouping. The cost: a typed prompt quoting
  the markers whose call fails with no answer is listed as a possible classifier, not a
  turn (E14).
- **D16** (2026-12-10) — The rule reads a `timeline.CallShape` (user texts, tools offered,
  whether answered, answer text) through an optional `ShapedSideCalls` interface on the
  rules; `IsSideCall(userTexts)` stays for rules without it. The answer is read for every
  model call (the response message's text blocks): the timeline cannot know which calls
  carry the markers, and the same text is read by the build through the per-hash memo.
  `CallFact.SideName` carries the name so the view does not ask again.
- **D17** (2026-12-10) — The claudecode profile imports `internal/timeline` for
  `CallShape`. No cycle: the timeline names no client, its tests never import the profile.
  The alternative, a five-argument method with plain types, was rejected as unreadable.
- **D18** (2026-12-10) — No second cache bump for the new grouping. The disk view cache's
  build id hashes the gateway executable and `diskFormat` is already 2 on this branch
  (D12), so a view or digest built by any older binary is never served; the incremental
  state lives in memory and starts empty after the restart an upgrade needs. AC24 is
  proved by an oracle: the committed session fixture and the 018 session give byte-equal
  sessions lists and views under the 056 rule and under the rule before it (the profile
  with its old `IsSideCall`/`SideCallName` as the shape rule); an auto-mode session must
  differ, as the control.
- (2026-12-10) AC9: the capture's calls use two models, `claude-opus-5-5` and
  `claude-sonnet-5`; both have a row in `prices.csv`. No other model needs a price.

## Notes (item 9, the title call's newer format, 2026-12-16)
- The Mac check's Part B (Claude Code 2.1.341, build `f668be6`) showed "2 prompts": the
  title-generation call was a turn and titled the session. 018's rule (`sideCallKind`,
  `claudecode/rules.go`) needs a user text that starts with `<session>`; the new text
  starts with `<tools-used-before-summary>`, so the call fell through to a main call
  with a prompt.
- Claude Code on this machine was already 2.1.348 (no update needed). Repro with item 1's
  setup: `bin/gateway -config <scratchpad>` on ports 17495/17497/17498/17499, `HOME` and
  `capture.dir` in the scratchpad, `~/.local/bin/claude --settings <hooks print>
  --permission-mode auto` driven through `script` and a FIFO (down arrow on the trust
  dialog), one typed prompt that ran the curl. Five calls: quota probe (429), title
  generation, two main calls, prompt suggestion. Sessions list: 2 prompts, the title call's
  prompt as the title. Reproduced.
- The title request (raw body through the UI's body API): `tools: []`, `output_config`
  with `effort` and a `json_schema` format (`title` required, no other properties),
  three system blocks (billing, Claude Code line, a 3,159-byte naming prompt), one user
  message with one text block: `<tools-used-before-summary>unreadable-tools-used-before-summary</tools-used-before-summary>`,
  `<session>` + the typed prompt + `</session>`, a blank line, "Write the title in the
  predominant language of the session — …". The answer: `{"title":"example.com HTTP status
  code"}`-shaped JSON. The `<tools-used-before-summary>` text is Claude Code's own
  placeholder, the same on both machines, not a scrub.
- `tools: []` is parsed as present (`present()` in `protocols/anthropic/request.go`), so
  the request event says `has_tools: true` with `tool_names: []`, and `shapeWith`'s
  fallback (056, a request with tools but no names counts 1) reads it as offering a tool.
  Its `tools_hash` content is the two bytes `[]`.
- The 2026-12-10 Mac capture (2.1.341) had 018's format. The same version sent both, so
  the switch is on Claude Code's side (a flag or a server-side setting), not the version.
