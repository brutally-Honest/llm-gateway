---
feature: 051-phase2-first-run-and-features
kind: feat
created: 2026-12-02
branch: feat/051-phase2-first-run-and-features
status: in progress
---

Phase 2 of the quick-wins list: first-run guidance, three user features and two UI fixes, in
one PR with one commit per item. ACs are numbered across the phase and tagged with their
item. No item touches a provider, client or protocol axis in `internal/core/`: #24 changes
the Claude Code shell function in `internal/clients/claudecode/` and the client-neutral
installer; every other item lives in the UI, the docs, the CLI or `internal/timeline` readers.

## #5 Docs lead with building from source

### Problem
`README.md` and `docs/getting-started.md` lead with the `curl … install.sh | sh` line, but no
release exists yet, so install.sh has nothing to download. A new user's first command fails.

### Goal
Both docs lead with `make build && ./bin/gateway install`. `docs/install.md` owns the steps and
the others link to it. The curl line is labelled "after the first release".

### Non-goals
- No change to install.sh or the release process.

### Acceptance criteria
- **AC1 (#5)** — When a reader opens README or getting-started, the first install command
  shall be the source build, and the curl line shall be labelled "after the first release".

### Edge cases
- **E1** — `docs/install.md` already shows the source build → it stays the owner; the others
  link to its section rather than repeat the prerequisites (AC1).

## #4 Guided empty sessions page (F1)

### Problem
With an empty store the sessions page says only "No sessions captured yet." A new user can't
tell whether the install worked, whether the gateway is up, or what to do next.

### Goal
The empty-store state shows three steps (open a new terminal, run `claude`, reload), a live
line from `/api/health`, and a pointer to `gateway doctor`. The filtered-to-nothing state is
unchanged.

### Non-goals
- No new API route; the line reads `/api/health` and the sessions answer already loaded.
- No change to the "filtered to nothing" state (spec 046) or the "no matches yet" scan state.

### Acceptance criteria
- **AC2 (#4)** — When the store has no sessions, the page shall show the three steps, a line
  built from `/api/health`, and the `gateway doctor` pointer.
- **AC3 (#4)** — When a filter or search matches nothing in a non-empty store, the page shall
  show today's filtered-empty state with its Clear button.
- **AC4 (#4)** — When `/api/health` fails, the empty state shall still show the steps and say
  the health check could not be read, never throw.

### Edge cases
- **E2** — The store has ungrouped calls but no session → the health line says calls were seen
  but none belongs to a session yet, and the steps stay (AC2).
- **E3** — Health is `degraded` → the line says so with the lost count (AC2).

## #13 Plain-word help for on-screen jargon (F8)

### Problem
"hooks only", "Seen by hooks only", the turn label, the `? unmatched` and `– no hooks` chips
and "Unassigned" connections are explained only in `docs/ui.md`.

### Goal
Each label carries a one-line `title`, and a small Legend dialog, opened from the header,
lists all of them in the wording of `docs/ui.md`.

### Non-goals
- No new terminology; wording comes from `docs/ui.md` and the docs it links.

### Acceptance criteria
- **AC5 (#13)** — When the user hovers any of the labels above, it shall show a one-line plain
  explanation.
- **AC6 (#13)** — When the user opens the Legend from the header, the dialog shall list each
  label with the same explanation, and close with Escape or its close button.

### Edge cases
- **E4** — The Legend is opened on the session page or the sessions page → same dialog, same
  wording (AC6).

## #26 `gateway export` (F6)

### Problem
A session can't be shared or archived without handing over the whole store. `gateway dump`
prints one exchange; the UI is read-only.

### Goal
`gateway export <session-id> [-config <path>] [-o <file>]` writes the session's story as
Markdown, built from the same server-side session view the UI shows (ADR 0016), reading
canonical events only, never a provider's raw format.

### Non-goals
- HTML or any other format (Markdown only first).
- Raw request or response bodies.
- A GET download route or a Download link in the UI.
- Import, and exporting several sessions at once.
- Redacting anything beyond what capture already redacts (ADR 0005).

### Acceptance criteria
- **AC7 (#26)** — When `gateway export <id>` runs for a stored session, the system shall
  write Markdown whose turns, tool calls, file effects and network rows match the session
  view.
- **AC8 (#26)** — When the id is unknown, the system shall exit 1 with a message naming it.
- **AC9 (#26)** — When `-o` names a file, the system shall create it with mode 0600, and shall
  refuse (exit 1) if the file already exists.
- **AC10 (#26)** — The export shall open with the warning that it holds prompts, replies and
  tool output as sent, secrets included.

### Edge cases
- **E5** — No `-o` → Markdown goes to stdout (AC7).
- **E6** — The gateway is running → export opens the store read-only and does not block it
  (AC7).
- **E7** — A model with no price → its cost shows as unknown (AC7).

## #22 Cost and tokens for 7 and 30 days (F2)

### Problem
The sessions page tiles show today's totals only. `/api/today` already takes any start time
but caps its sparkline at 48 hourly buckets.

### Goal
A range picker (Today, 7 days, 30 days) on the tiles. Ranges over 2 days use daily buckets
cut at local midnight. Cost stays API-equivalent and computed on read.

### Non-goals
- Arbitrary date ranges.
- A storage change, unless the measurement in research.md says one is needed.

### Acceptance criteria
- **AC11 (#22)** — When the user picks 7 days, the tiles shall show totals equal to the sum of
  those 7 local days, today included.
- **AC12 (#22)** — When a range is picked, the answer shall arrive within the limit set in
  research.md from the measured numbers (D-entry for #22).
- **AC13 (#22)** — When a model has no price, its cost shall show as unknown, never as an
  error.
- **AC14 (#22)** — When the page reloads, the picked range shall be kept (browser storage, as
  the theme is).

### Edge cases
- **E8** — A range crosses a daylight-saving change → buckets still start at local midnight;
  one bucket is 23 or 25 hours (AC11).
- **E9** — Today only → hourly buckets, as today (AC11).

## #32 Space under sideways scrollbars, and clean ends to scroll boxes

### Problem
Where a card's content scrolls sideways, the scrollbar sits flush against the card's bottom
edge. Reworked 2026-12-04 after a failed manual check: the fault people see more is
vertical. Areas inside cards that scroll up and down, such as the PROMPT and FINAL ANSWER
boxes, cut a line of text in half at their bottom edge, so half a line shows and the rest
only after scrolling.

### Goal
One shared style for areas that really scroll sideways leaves space between the content and
the scrollbar, and between the scrollbar and the card's edge. Every area inside a card that
scrolls vertically ends cleanly: no half-cut line shows at its bottom edge, and it is plain
there is more to scroll.

### Non-goals
- Restyling the scrollbar itself.
- Areas that scroll but are not inside a card: the turn list beside the story, and a
  dialog's own body.

### Acceptance criteria
- **AC15 (#32)** — When a card's content overflows sideways, there shall be visible space below
  the content and below the scrollbar, in light mode and in dark mode.
- **AC22 (#32)** — When an area inside a card scrolls vertically, its bottom edge shall show
  no half-cut line of text and shall show that there is more to scroll, in light mode and
  in dark mode.

### Edge cases
- **E10** — Content that fits → no extra empty band beyond the shared padding (AC15).
- **E16** — The area is scrolled to its end → its last line shows whole (AC22).
- **E17** — The area also scrolls sideways → the bottom edge stays clean wherever it is
  scrolled to (AC22).

## #31 Live session page stops jumping

### Problem
While a session is live, the "Needs a look" list, the Time and Context tiles and the running
turn's header vanish and come back for a split second on each update.

### Goal
The cause is confirmed before the fix. Live updates change the DOM in place: existing nodes
are kept, only changed text and attributes change, and space is reserved for parts that
arrive later.

### Non-goals
- No change to the stream protocol (spec 040), nor to the failed catch-up behaviour (spec 050
  #14). The rework adds one field to the session view: whether a turn is running.

### Acceptance criteria
- **AC16 (#31)** — When live updates arrive for 60 s, the session page's cumulative layout
  shift shall stay below 0.01, measured at a 900 px window during a task that runs over
  60 s, without touching the page.
- **AC17 (#31)** — When an update changes one value, the summary card, its tiles, the "Needs a
  look" list and the running turn's header shall keep their DOM nodes.
- **AC23 (#31)** — When a tool's hook event arrives before the model call that asked for the
  tool is stored, the page shall not show a "Needs a look" item for it while its turn runs.
- **AC24 (#31)** — While a turn runs, a change in the "Needs a look" list shall not move the
  content below it.
- **AC25 (#31)** — While a turn runs, its clock and the session's Time shall keep advancing
  when no new data arrives, without moving the layout.

### Edge cases
- **E11** — "Needs a look" goes from empty to one item → space for it does not push the story
  down on every later update (AC16).
- **E12** — A failed catch-up → the page still drops its streams and reconnects (AC17).
- **E18** — The turn has ended, or the session is no longer active, and a tool still matches
  no stored call → it is listed as unmatched (AC23).
- **E19** — The race hits a turn's first call → no "hooks-only turn" item while it runs
  (AC23).

## #24 Record runs that bypassed the gateway (F5)

### Problem
When the gateway is down, the `claude` function prints a line and starts plain Claude Code,
leaving no record. A day with missing sessions looks like a quiet day.

### Goal
On fallback the function appends one timestamp line to a 0600 file whose absolute path
install resolves once and writes into the shell block. Doctor and the UI read that same path,
so the shell and the service never disagree about where it is.

### Non-goals
- Recording the working folder, arguments or anything but a timestamp.
- Any upgrade of existing installs other than their next `gateway install`.

### Acceptance criteria
- **AC18 (#24)** — When the gateway is down and `claude` runs, one line shall be appended to
  the file and Claude Code shall still start, in bash and in zsh.
- **AC19 (#24)** — When the file can't be written, the function shall still start Claude Code
  and print no extra error.
- **AC20 (#24)** — When doctor runs, it shall report how many runs went uncaptured since the
  gateway's last start.
- **AC21 (#24)** — When uncaptured runs fall in the tiles' range, the sessions page shall show
  "N runs not captured", read through a GET endpoint.

### Edge cases
- **E13** — The shell's `XDG_STATE_HOME` differs from the service's → both use the path
  install wrote, so they agree (AC18, AC20, AC21).
- **E14** — An install from before this change → no path, no file; doctor and the UI say
  nothing rather than show 0 as a fact (AC20, AC21).
- **E15** — The gateway is down when doctor runs → doctor reports the lines in the file since
  the last start it can see, or all of them, and says which (AC20).
