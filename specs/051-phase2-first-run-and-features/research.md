# 051 research

## Progress
- [x] 2026-12-02 branch feat/051-phase2-first-run-and-features from origin/main @ c4e4daa;
  spec and research created
- [x] 2026-12-03 wave 1: #5, #4, #13, #26 cherry-picked; make verify passes
- [x] 2026-12-03 wave 2: #22, #32, #31 cherry-picked; make verify passes
- [x] 2026-12-03 wave 3: #24 finished in the main checkout; make verify passes
- [x] 2026-12-03 docs, roadmap, pr.md, govulncheck (clean), final make verify
- [ ] AC15 after screenshots and the AC16 after measurement: left to the human (D30)
- [x] 2026-12-04 the human's manual checks on the branch build: #24 passed; #31 failed (CLS
  0.4719 over 60 s at 900 px); #32 failed as built (no card scrolls sideways at 900 px; the
  real fault is half-cut lines at the bottom of vertically scrolling boxes). 051 reopened
  (D31)
- [ ] #31 and #32 reworked; make verify and govulncheck pass
- [x] 2026-12-04 #31 (D32, D33, D34) and #32 (D35, D36) reworked in new commits; make verify
  passes (after D37); `govulncheck@v1.10.0 ./...` reports no vulnerabilities
- [ ] the human re-checks #31 and #32 on the reinstalled branch build
- [x] 2026-12-04 the human's re-check: #31 passed (CLS 0.0005 over 60 s during a running
  turn, box still, clocks ticking); #32 scroll boxes fine but the band drew on boxes that
  fit. Fixed (D38, D40); the sessions list follows the running-turn rule (D39). Spec set
  to done at the human's word, and the PR opened; the human checks the fade band on the
  branch build before merging

## Decisions
- **D1** (2026-12-02) — One PR for the whole phase, one commit per item, ACs numbered AC1..AC21
  across the phase and tagged with their item. Item code is written by subagents in isolated
  worktrees and cherry-picked here in the order #5, #4, #13, #26, #22, #32, #31, #24 — the
  human's phase-2 prompt. #25 (PR-10) stays out: it waits on the human's IDE test.
- **D2** (2026-12-02) — #26: Markdown only. HTML, a GET download route and a Download link are
  left for later — the human's call; Markdown covers sharing and archiving, and a second
  format doubles the tests before anyone has used the first.
- **D3** (2026-12-02) — #26: the story only, no raw bodies — raw bodies are provider wire
  formats, which the export must not read (agnosticism), and they make the file huge.
  `gateway dump` already prints one exchange's bodies when someone needs them.
- **D4** (2026-12-02) — #26: file effects and network rows are included — they are what the
  session did on the machine, which is most of why someone shares a session.
- **D5** (2026-12-02) — #26: the file opens with the secrets warning (ADR 0005: bodies are
  stored as sent) and is created with mode 0600. An existing `-o` file is refused, not
  overwritten: overwriting would keep the old file's mode, which may be wider than 0600.
- **D6** (2026-12-02) — #26: export builds the same server-side session view the UI shows
  (ADR 0016) and renders that, so it reads only canonical events and matches the page.
- **D7** (2026-12-02) — #22: day buckets start at local midnight, in the gateway process's
  time zone (`time.Local`). The browser and the gateway run on the same machine, so they agree;
  the browser sends the range start it computed at its own local midnight.
- **D8** (2026-12-02) — #24, a change from the plan. The plan had the shell function read
  `$XDG_STATE_HOME` at run time. The service does not read `~/.zshrc` (the same mismatch as
  I2), so the shell and the service could see different folders. Instead, install resolves
  the file's absolute path once (`$XDG_STATE_HOME/llm-gateway/uncaptured-runs`, else
  `~/.local/state/llm-gateway/uncaptured-runs`, as `startup.Path` does), writes it into the
  shell block, and records it where doctor and the gateway read it — the human's phase-2
  prompt.
- **D9** (2026-12-02) — #24: how the gateway learns the path. Install passes it in the service
  unit's command line (`-uncaptured-runs <path>`), and records it in install-state.json for
  doctor.
  - For: install already owns and rewrites the unit and the state file; the user's
    config.yaml stays untouched.
  - Against: a config key would keep every setting in one place and also work for a gateway
    started by hand (`make run`).
  - Choice: the flag. A gateway started without it shows no count (E14), which is honest.
  - What would flip it: if #3 (I2) writes the resolved `capture.dir` into config.yaml at
    install, move this path into the config next to it.
- **D10** (2026-12-02) — #24: each line is `date +%s` (Unix seconds): it works the same in
  bash and zsh, on Linux and macOS. The write runs in a subshell with `umask 077`, errors go
  to /dev/null, and `|| :` makes sure a failure never stops the launch.
- **D11** (2026-12-02) — #24: the file only grows, by one short line per run that missed the
  gateway. Accepted: it stays tiny. Uninstall keeps it, as it keeps the startup-error record
  next to it, and lists it among the files kept.
- **D12** (2026-12-02) — #22: no time index. The measurements are in Notes (#22). Effects and
  hook events cost 5-10 ms together over 30 days, and indexes on them saved 5 ms or less, so a
  migration is not worth it. The time goes to reading each call's usage events one by one
  (`callUsageOf`, about 200 µs a call, 1.25 s at 30 days).
  - For batching that read now: the first 30-day answer after a restart takes about 1.9 s.
  - Against: it changes how the store is read, which is a speed fix of its own and not
    "add a range picker"; `CallMemo` already brings the warm answer down to about 70 ms.
  - Choice: no batching in this phase; the page shows its loading state while it waits. The
    speed follow-up goes into the roadmap's speed list.
  - What would flip it: the human finding the first click too slow, or stores much bigger
    than this one (the cold time grows with the number of calls in the range).
- **D13** (2026-12-02) — #22: the AC12 limit, from the numbers in Notes. On a store of about
  6,000 calls: a 30-day answer within 250 ms once the memo is warm (measured 71 ms median),
  and within 2.5 s for the first request after a restart (measured 1.95 s median). A test
  cannot time the real store, so AC12's evidence is the measurement here plus a manual check.
- **D14** (2026-12-02) — #31: cause confirmed on the installed gateway (see Notes, #31). The
  summary card is a new element after every update, and so is each turn whose hash changed.
  The fix patches nodes in place.
- **D15** (2026-12-02) — #32: which rules get the shared style. Checked in Chrome on the
  installed gateway at 2,560 px and 900 px wide, light mode, by measuring every element
  whose computed `overflow-x` is auto or scroll (`scrollWidth > clientWidth`):
  - Scroll sideways, so they get the style: `.sp-list` and `.sessions-page > .sp-list`
    (style.css :291, :297; the sessions list at 900 px, 1,008 px of content in 805 px),
    `.md pre` (:711) and `.chapter .tx-b .md pre` (:688; a code block in a reply), and
    `.md .md-table` (:716; a wide Markdown table does the same, though none in this
    session was wide enough).
  - Left alone, because they wrap their text (`white-space: pre-wrap` or
    `overflow-wrap: anywhere`) and so only scroll up and down: `pre` (:455), `.diff` (:872),
    `.reminder-list pre` (:724), `.mb pre` (:809). Also `.toc .scroll` and `.scroll` (:476,
    :481; the turn list) and `.mb` (:788; the dialog body), which hold wrapped rows and
    never scrolled sideways at either width.
  - Before screenshots, taken on 2026-12-02 (light mode, 900 px): the code block's scrollbar sits on its bottom
    edge, and the sessions list's scrollbar sits on the card's bottom border.
- **D16** (2026-12-02) — #4: step 2 of the empty page says "Run your LLM client, set up to
  use this gateway" rather than "run `claude`". The UI is client-neutral:
  `TestCore_NoProviderOrClientIdentifiers` (`internal/core/purity_test.go`) refuses client
  names under `internal/ui/web/`, and the empty page has no session to take a client name
  from. The docs and the manual check name `claude`, since the purity test doesn't cover them.
- **D17** (2026-12-02) — #13: the Legend lists six terms, not five. "hooks only" on a session
  and "hooks only" on a turn mean different things, so each gets its own line, both from the
  one map in `terms.js`. `declutter.test.js`
  now expects 3 dialogs instead of 2, because the Legend is a real third dialog.
- **D18** (2026-12-02) — #32: the shared rule is `padding-bottom: 4px` (room above the bar)
  plus a 4px transparent bottom border (room below it). The bar is drawn between the padding
  and the border, and the box's own background shows through the transparent border, so no
  colour is hard-coded and light and dark both work. `box-sizing: border-box` keeps the
  sessions list's fixed height, so the pager does not move. Cost: a box that does not scroll
  gains 8px at the bottom, and a bordered box loses its 1px bottom line; on the sessions list
  the card's shadow still marks the edge (checked in Chrome at 3× zoom).
- **D19** (2026-12-02) — #32: the subagent's `git commit` was blocked by the permission check,
  for no reason it could see. With the human's go-ahead, the main session checked the diff
  held only the two files, ran `make verify` in that worktree (pass) and made the commit
  there. The human's rule for the rest of this phase: a subagent commit blocked the same way
  is committed by the main session after the same checks, without asking.
- **D20** (2026-12-02) — #26: export code lives in a new package, `internal/export`, which
  turns a `timeline.View` into Markdown. `internal/ui/export.go` adds `SessionView`, which
  runs the same build steps the page's `/view` route runs, without the caches. `ui` stays
  HTTP and caching, and `timeline` stays the view builder.
- **D21** (2026-12-02) — #26: prompts and answers are written as Markdown quotes, so their
  own headings and code fences stay inside the quote. The Context tab and per-call token
  details are left out: they are not part of the story.
- **D22** (2026-12-02) — #26: the Markdown is built in memory before the `-o` file is
  created, so a failed build leaves no file and a failed write removes the one just created.
- **D23** (2026-12-02) — #22: with `bucket=day`, `/api/today` returns a `daily` series and no
  `hourly` one; Today asks for hourly as before. The picker has its own class,
  `range-group`, styled like `seg-group`, because existing tests take the first `seg-group`
  to be the kind filter. Hook sessions per day come from the existing hourly hook query, so a
  hook counts in the day its hour starts in; in a time zone with a 30-minute daylight-saving
  shift, a hook in that half hour can land in the next day's sparkline. Totals are exact.

- **D24** (2026-12-03) — #4: step 2 shows `gateway install` as a code element, like
  `gateway doctor`. The text had raw backticks, which the page printed as they were, because
  it sets plain text, not Markdown. Folded into the #4 commit.
- **D25** (2026-12-03) — The session that started this phase ended at its usage limit. The
  reviews still running for #22 and #31 were done by the main session (Opus) by reading
  their diffs, not by new reviewer subagents. #22: one comment fixed (a sparkline bar is a
  day on the longer ranges). #31: no changes needed. The #26 and #4/#13 review fixes were
  checked one by one against the handoff's list; all had landed.
- **D26** (2026-12-03) — #24 was built by the main session. Its subagent had left the shell
  line, the record reader (`internal/uncaptured`) and their tests, but nothing that wired
  them in. Building it here was quicker than briefing a new subagent with all of that.
- **D27** (2026-12-03) — #24: in the systemd unit the path is double-quoted, with `\` and `"`
  escaped and `%` doubled, because systemd reads `%` as the start of a specifier. The plist
  escapes it as XML. A gateway started without `-uncaptured-runs` answers
  `{"known": false}`, and the page shows no line (E14).
- **D28** (2026-12-03) — #24: doctor shows an "Uncaptured runs" check only when
  install-state.json holds the path, so an install from before 051 shows none (E14). The
  check passes at 0 and warns above 0. With the gateway up it counts runs since `since` from
  `/healthz`; with it down it counts every line and says so (E15).
- **D29** (2026-12-03) — #24: the page reads `/api/uncaptured` beside `/api/today`, with
  the same `since`. If that fetch fails, only the line is hidden; the totals still show.
- **D30** (2026-12-03) — The #32 after screenshots and the #31 after measurement are left to
  the human as manual checks: docs/manual-checks/051-scrollbar-spacing.md and
  051-live-session.md. The CLS number needs a live Claude Code session driven through a
  second gateway built from this branch, for 60 s, in Chrome. That spends the human's
  tokens and takes their browser, so it waits for them. AC17's tests show the nodes are
  kept, which was the cause found in D14.
- **D31** (2026-12-04) — 051 is reopened after the human's manual checks failed #31 and #32.
  The spec's status is `in progress` until the human reports both passing. That is the
  human's word, not one of the two values AGENTS.md lists (`draft`, `done`); no check reads
  the field. Each fix is a new commit on top, and the earlier commits stay as they are.
  Correction to D14 and D30: keeping the nodes was not the whole cause of #31. The content
  itself came and went (D32).
- **D32** (2026-12-04) — #31 cause, from the human's screen recording: a tool's PreToolUse
  hook reaches the gateway before the capture worker stores the model call that asked for
  the tool. Until that call is stored, the tool matches no call and shows as unmatched, and
  "Needs a look" appears with one item, then vanishes. The rule now: a turn is running
  (`Turn.Running`, sent as `running`) when it is the last turn of an active session and
  has no final answer, a hooks-only turn included. While a turn runs, its hook-only tools
  are pending (… pending), not unmatched, and neither they nor the turn itself ("no model
  calls captured", the same race on a turn's first call) become a "Needs a look" item.
  Once the turn has its final answer, or the session stops being active, a tool still
  matching no call is unmatched again and is listed. "Active" (last activity under
  `ActiveWindow`, no SessionEnd) is the grace period, so there is no second timer.
  Rejected: reading the capture queue's depth per session. Core would have to expose it to
  the view, and a turn that has ended has, by the worker's FIFO order, stored every call
  before its last. The rule is in the session view only; `/api/timeline` entries still say
  `unmatched`, because they describe what is stored and not what the page shows.
  Known limit: a client that dies mid-turn keeps its last tools pending until the session
  goes inactive.
- **D33** (2026-12-04) — #31: the "Needs a look" box no longer moves the story during a live
  turn. Two rules, both in the page only. (1) While a turn runs (any turn with
  `running`), the list shown is held as it was. It changes once no turn runs, so a real
  mid-turn item, such as a failed tool or an outside change, shows when the turn ends; the
  turn itself still shows it at once with its chip. (2) While the session is active, the
  box is always there. When empty, it holds one placeholder row ("Nothing so far"), built
  from an item's parts so the two are the same height, and an item takes that row's place.
  So 0→1 items moves nothing, and more than one moves the page once, at the turn's end. A
  page opened mid-turn shows the items it was sent. Rejected: reserving room for all eight
  items (a large empty box on every live session), and showing items at once (the
  failed check). Trade-off: a failed tool waits until the turn's end to appear in the box.
  This would flip if people watch the box to catch failures as they happen; then a
  fixed-height box that scrolls is the next step.
- **D34** (2026-12-04) — #31: the frozen clocks (turn 38s, session Time 53s for over a
  minute) were confirmed: a turn's clock is its last stored call or tool end minus its
  start, and the session's Time is first to last stored activity. Nothing is stored while a
  final answer streams, so the clocks advanced only on new data. Now, while a turn runs,
  the page ticks its header clock, its turn-list line and the Time tile once a second, from
  the server's last value plus the time since that value arrived, in the same text nodes.
  A ticking value never goes back. An update with the same server value does not restart
  it, a new value restarts from max(shown, new). When the turn ends, the server's numbers
  show and stay. Browser time since arrival, not the turn's start time, so a server clock
  that differs from the browser's does no harm. Only the text changes: the numbers are
  tabular, and the header's clock sits above a wider nowrap line, so its width holds.
  Deviation from #31's non-goal ("no change to the server's view"): the view now carries
  `running` per turn (D32), which the page needs because a hooks-only running turn has no
  end mark.
- **D35** (2026-12-04) — #32 rework: the fault the human saw is vertical. Boxes that scroll
  up and down cut a line in half at their bottom edge. The full list, from every
  `style.css` rule with a height cap and `overflow` auto or hidden:
  - inside cards: `pre`, which covers tool inputs and outputs, `.effect-body`,
    `.reminder-list pre`, `.mb pre` and a capped `.md pre`; `.chapter .tx > .tx-b` (PROMPT
    and FINAL ANSWER); `.call-reply.is-capped .tx-b`; `.diff`; and the sessions list
    `.sessions-page > .sp-list`, which is a card.
  - not in a card, left as they are: `.toc` / `.toc .scroll` / `.scroll` (the turn list
    beside the story), `dialog.details` and `.mb` (a dialog's body, which scrolls like a
    page).
  - uncapped again (`max-height: none`), so no band: `.chapter .tx-b .md pre`,
    `.chapter .tx-b pre.raw`, `.change-body pre.content`,
    `.call-reply:not(.is-capped) .tx-b pre`, `.change-body .diff`.
  `scroll-ends.test.js` reads `style.css` and fails on any new capped scroll box that is
  not on the list.
  The fix: a sticky `::after` band, 2.4em tall, that fades from transparent to the box's own
  background (`--fade-bg`, opaque for its last 30%). It sits on the bottom edge while the
  text scrolls, so the cut line is hidden under it and the line above fades out, which
  says there is more. At the end of the scroll it is the box's bottom space. The band
  replaces the box's bottom padding: headless Chrome showed that a sticky band stops at
  the padding edge, leaving a strip of cut text under it. `left: 0` keeps it in view when
  the box also scrolls sideways. Checked in headless Chrome at 900 px, light and dark, on a
  long prompt, a long final answer with a wide code line, and a long `pre`.
  Rejected: a height in whole lines. Markdown mixes font sizes, so the lines don't line up
  with the cap, and it would not show there is more. Also rejected: a JS class at the
  scroll end, which needs a listener per box and the band does the same in CSS.
  Trade-off: a box that fits has a bottom band about 1em taller than its old padding.
- **D36** (2026-12-04) — #32: a3a4517 (space around sideways scrollbars) is kept, not
  reverted. Content does scroll sideways: a code block keeps its lines (`.md pre code` is
  `white-space: pre`), and the headless check above shows the bar under a long code line.
  The sessions list's table has `min-width: 72rem`, wider than the list at 900 px (D15
  measured 1,008 px in 805 px), and a wide Markdown table scrolls too. The human's 900 px
  check looked at the session page's cards, where only a code block with a long line
  scrolls sideways. AC15 stays, and the scroll-box ending is a new AC.
- **D37** (2026-12-04) — The first `make verify` on the rework failed
  `TestRun_TaskNotificationsStayWithTheirCalls` (cmd/gateway). That end-to-end test reads a
  session it has just captured, so the session is active, and its last turn ("Commit
  this.") is hooks-only, so it is now running and raises no item (D32). The test's 018
  assertion is unchanged: it now reads the view with `ui.Deps.Now` past `ActiveWindow`,
  where the turn has ended and its hooks-only item is listed. A second read with the real
  clock asserts the live view holds the item back (AC23, E19). A probe that turned the
  rule off made that second assertion fail. The sessions list's "needs a look" count is
  built with `active=false` (`api_sessions.go`, the digest memo, which is cached by store
  version and so cannot follow the clock). It counts the settled answer, so while a turn
  runs, the list row can count one item more than the page shows. Left as it is: the list
  does not shift the session page, and its memo must not depend on time.
- **D38** (2026-12-04) — #32, after the human's re-check (scroll boxes fine; #31 passed at
  CLS 0.0005): the band also drew on boxes that do not overflow, so a one-line PROMPT
  showed an empty dark band under its text. This corrects D35. The band now takes no space
  (`margin-top` cancels its height) and is hidden (`opacity: 0`) unless the box has the
  class `fades`. `fade.js` sets that class while `scrollHeight > clientHeight` and the box
  is not scrolled to its end, with 1px of slack. It runs on scroll (capture phase, since
  scroll does not bubble), on box resize (ResizeObserver), and on DOM and class changes
  inside a box (MutationObserver: live text, "Show all"), batched to one pass per frame.
  Boxes keep their own bottom padding, named `--pad-b`. The band's `bottom` is
  `-(--pad-b)`, which takes the sticky band past the padding edge to the box's edge, so no
  text shows under it (checked in headless Chrome). So a box that fits looks exactly as
  before 051, and at the end the last line shows whole above its usual padding. Headless
  Chrome at 900 px, light and dark: a one-line prompt has no band and no extra space; a
  long prompt fades at its edge; a long `pre` scrolled to its end shows no band.
  Rejected: CSS scroll-driven animations (`animation-timeline: scroll(self)`). They need
  no JS, but Firefox has them only behind a flag, and they can't be unit tested.
- **D39** (2026-12-04) — The human asked for the sessions list to follow the same rule, so
  its "needs a look" count matches the session page during a running turn. This replaces
  D37's "left as it is". The list's memo is still built as not active, because it is
  cached by store version, in memory and on disk, and must not depend on the clock. The
  view built that way now also names `HeldLook`: the items a live view would hold back,
  which are the last turn's unmatched tools and its hooks-only item, when that turn has no
  final answer. The memo stores them (`held_look`). When the row is served, if the session
  is active at that moment, `timeline.WithoutHeld` takes them off the count and the kinds
  (with their words written again), so the "Needs a look" filter agrees too. Once the
  session stops being active, the full count is back, with no rebuild. `diskFormat` stays
  1: the cache's build identity includes the executable's hash, so a new build never reads
  an old memo, and a memo without `held_look` decodes as "nothing held". Verified by
  `TestView_SettledViewNamesItemsARunningTurnHolds`, `TestWithoutHeld`, the memo round
  trip, and `TestRun_TaskNotificationsStayWithTheirCalls`, whose live list read failed
  with the active flag ignored (a probe).
- **D40** (2026-12-04) — The human's addition to the fade fix: the sessions list with 1-2
  rows (Active or Hooks only filter) showed a grey band though nothing scrolls. D38's
  mechanism already covers it: `.sessions-page > .sp-list` is one of the banded boxes, and
  `fade.js` is the one mechanism for all of them. It re-checks on scroll, on resize
  (ResizeObserver per box), and on content changes (MutationObserver on the body, which
  covers live updates and filter changes), with no polling. Two node tests now drive those
  observers: a band that shows and goes as content is added and removed (a one-line
  prompt growing, a list going from two rows to many and back), on a resize, and for a box
  added later. Both failed when the MutationObserver was disconnected, and again when the
  ResizeObserver was (probes). They were written after the code, which was already in the
  D38 commit. Headless Chrome at 900 px: a two-row list has no band in light or dark; a
  40-row list fades its cut row.

## Notes

### #22 measurements (2026-12-02)
A read-only copy of the human's store (`sqlite3 -readonly … .backup`, SQLite file only, no
blobs, kept outside the repo): 6,117 calls from 2026-11-11 to 2026-12-02. The handler was
called through httptest; `since` is local midnight (IST).

| Range | Calls | Hook events | Effects | First request (empty memo), median | Warm, median |
|---|---|---|---|---|---|
| Today | 178 | 572 | 392 | 57 ms | 11 ms |
| 7 days | 2,198 | 6,451 | 1,466 | 456 ms | 31 ms |
| 30 days | 6,117 | 19,167 | 8,437 | 1.95 s | 71 ms |

Per query at 30 days: ExchangeStubsSince 31 ms (uses `exchanges_started_at`), callUsageOf
1.25 s (one `CallEvents` lookup per call), HookSessionsSince 5 ms, EffectTotalsSince 6 ms
(full scan of effects), HookSessionsByHour 3 ms. With indexes on `effects(at)` (136 KB) and
`hook_events(received_at)` (304 KB), tested on a second copy only, each of those saved 5 ms
or less. The ~930 ms in docs/roadmap.md's speed list is this per-call read, not the missing
effects index.

### #31 before the fix (2026-12-02)
On the installed gateway (main @ c4e4daa), this build's own live session page, through
Claude in Chrome, with a `PerformanceObserver` for `layout-shift` (shifts right after input
left out) and a `MutationObserver` counting removed `.card.hero` and `.turn.chapter`
elements:
- 56 s of live updates: cumulative layout shift **0.0447** (3 shifts; the largest, 0.0433,
  came from `turn chapter` elements), and 169 summary-card or turn elements removed and
  replaced.
- A summary-card element and the first turn's element marked before an update were no
  longer in the page after it.
