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

## Notes (item 9: have other side calls moved to the same shape? 2026-12-16)
- What the two newer formats share: the auto-mode classifier (items 3–5) and the newer
  title call are one-shot calls in their own thread (no message shared with the main
  calls), offer no tools (no `tools` member, or `"tools": []`), carry a wrapped copy of the
  conversation in one user text (`<transcript>` JSON lines, or `<session>` text) after a
  `<tools-used-before-summary>` block, and ask for a structured answer (`<severity>N</severity>`,
  or a JSON schema with `title`).
- What the captures show for the other Claude Code side calls:
  - **Prompt suggestion** — unchanged. 2.1.348 (this repro) and 2.1.341 (Mac, 2026-12-10):
    a fork of the main thread, the main tools offered (19 here, 20 on the Mac), the whole
    conversation as messages, the last user text opening `[SUGGESTION MODE:`. 018's rule
    still names it.
  - **Compaction** (`/compact` on the repro session, 2.1.348) — unchanged: a fork with 19
    tools and the conversation as messages, the last user text opening "CRITICAL: Respond
    with TEXT ONLY. Do NOT call any tools.", the answer a `<summary>` block. It is not a
    side call today (046 D1: the opening is synthetic text that never titles a session),
    and that has not changed.
  - **Quota probe** — unchanged: user text `quota`, `max_tokens` 1, 429.
  - **Away summary** — not in any capture: it needs the user to step away and come back.
    Its 018 opening (`The user stepped away and is coming back.`) is untested on 2.1.341+.
- None of the captured kinds has moved to the wrapped shape, so nothing else is handled.
  Known limits: an away summary, or any later kind, that moves to the wrapped shape would
  show as a turn whose prompt opens with `<tools-used-before-summary>`, as the title call
  did, until a rule names it. The forks have a likely reason to stay forks: sending the
  conversation as messages reuses the main thread's prompt cache (in the 2.1.348 repro the
  prompt suggestion and the compaction read 37,620 and 37,616 tokens from the cache, the
  title call none), which a wrapped copy cannot.

## Decisions (item 9)
- **D19** (2026-12-16) — The newer title format's markers are two parts of the last user
  text, both required: a closed `<session>…</session>` block, and the word "title" (whole
  word, any case) after the last `</session>`. Not used: the text before the block
  (`<tools-used-before-summary>` is shared with the classifier and may change), the exact
  sentence ("Write the title in the predominant language…" is one phrase), the system
  prompt (only its hash is in the events), and `output_config`'s JSON schema, the best
  marker but not in the canonical events: putting it there would change capture and core
  for one client's rule.
- **D20** (2026-12-16) — Sure vs unsure, as D15: markers plus a `{"title": …}` answer →
  "title generation", whatever the tools (as a grade with tools stays a classifier). Markers
  with no answer, or with no tools and another answer → "possible title generation". Markers
  with tools and another answer → a typed prompt quoting the format, a turn. The sure name
  is 018's, so the title is taken by the existing code (any side call whose answer
  `TitleOf` reads); a possible one never has a usable answer, so it gives no title (AC28).
- **D21** (2026-12-16) — The rule runs after 018's text rule, so a text that 018 names keeps
  its name (both say "title generation"), and after the classifier, whose markers are
  stricter. A request holding both a `<transcript>` grade ask and a session block is the
  classifier's.
- **D22** (2026-12-16) — `"tools": []` is fixed in the timeline's shape, not in the
  Anthropic adapter: the adapter's `has_tools: true` is true to the request (the member is
  there), changing it would change canonical events and leave every captured session as it
  is, and old sessions must regroup (AC30). The shape reads the stored `tools_hash` content
  only when a request has tools but no names (rare), and counts an empty list as none.
  Anything it cannot read still counts as one tool, the 056 fallback, so a call that may
  offer tools is never taken for one that offers none. Matching the hash of `[]` was
  rejected: it ties the timeline to the hash function's output for one value.
- **D23** (2026-12-16) — Correction to D18: the disk view cache's `diskFormat` goes to 3
  after all. D18 still holds (a new binary never reads an old build's folder), but the brief
  asks for the bump, and it makes the regrouping proof independent of the executable hash:
  a test rewrites a cached entry to format 2, the format of every view this branch cached
  before item 9, and sees it rebuilt (AC30).
- **D24** (2026-12-16) — AC31's oracle is item 9's rule against the rule before it (the
  profile with the newer title format taken out of `SideCallOf`), on every session without
  that format, both auto-mode sessions with 018's title included; the control is the session
  with the newer title. The empty-tools shape fix applies under both rules, so the oracle
  does not cover it; `TestShapeOf_EmptyToolListOffersNone` does, and only the classifier and
  title rules read the tool count.

## Notes (the original session's "≥ $0.65", 2026-12-16)
- Reported after item 9: the original broken Mac session (both classifier kinds, captured
  before the fix) regroups, but its cost reads "≥ $0.65"; a fresh session reads "$0.59".
- What makes a session total a lower bound (`cost.Total.Partial`): a call with no price
  (`no_price`: no row for the model, or a `speed`/`inference_geo` variant, which has no
  rows yet), a call with no usage that is not a recorded error (`no_usage`), or a priced
  call whose usage is partial or leaves a counter unset (`at_least`). Side calls and a
  turn's calls are added the same way (`timeline.Group.add`), so a side call is never
  counted differently.
- A 429 is not one of them. `callUsage` marks a call with no usage event as errored when
  the upstream answered (`ttfb_ns` set) with a 4xx or 5xx: cost $0, counted as "failed with
  no usage and cost nothing", not partial. TTFB is set in `modifyResponse` whenever
  upstream answers, so a real 429 always has it. Covered already by
  `TestCallUsage_NoUsageErroredVsMissing` ("429 with ttfb"). The repro store's two 429
  quota probes both read errored; the fresh $0.59 session has one too and is exact.
- Every model in the classifier sessions is priced (`claude-opus-5-5`, `claude-sonnet-5`,
  AC9), so an unpriced model is not expected; the Mac check reads the hover to be sure.
- Probe (a throwaway test, deleted, not committed): the `two_classifiers` fixtures through
  the gateway with every answer given full usage counts. Complete: `partial:false`,
  `errored:1` (the 429). The same with the client hanging up on the prompt suggestion after
  `message_start`, as Claude Code does on `/exit` while it streams (call 6 of the
  2026-12-10 capture was `client_disconnected`): `at_least:1`, `partial:true`, the "≥".
- **D25** (2026-12-16) — No code change. A reply the client cut short is priced from the
  usage it reported (input from `message_start`; output unknown), so the total is a lower
  bound: spec 020's rule ("a call whose usage was cut short … makes the total a lower bound
  too"), and true, since the provider may have generated more before the cancel. The
  likely cause of the "≥ $0.65" is such a prompt suggestion; Part B reads the session's
  cost hover and the cut call's details to confirm it on the Mac. If the hover names an
  unpriced model instead, that is a price to add from Anthropic's pricing page, never a
  guess.
