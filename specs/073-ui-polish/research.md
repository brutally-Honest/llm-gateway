# Research: 073-ui-polish

## Decisions
- **D1** (2026-12-26) — `design.md` is a copy of the approved design. The mockups stay out of the
  repo, as asked; where a picture and the text differ, the text wins.
- **D2** (2026-12-26) — Settings and Help are routes, `#/settings` and `#/help`. Before, they
  were dialogs with no address, so no old link breaks.
- **D3** (2026-12-26) — The model in a session's row stays the first one the server names, as on
  main. The right one, the main agent's, needs Go code (audit item 20, PR 074).
- **D4** (2026-12-26) — The old page rules move into the marked sections first and are rewritten per page later; class names that a page still uses keep working through a short block of aliases, which the page's own commit removes — commit 2 changes every rule at once, and each page stays usable between commits
- **D5** (2026-12-26) — Inputs, buttons and switches use `--border` for their edge, as in the design's own stylesheet; no separate color for controls — one token less, and the label, not the edge, says what a control is
- **D6** (2026-12-26) — Each style times theme is one whole block of colors instead of a base with overrides — a color missing in one theme now fails `contrast.test.js`
- **D7** (2026-12-26) — `fmt.js` writes every time, token count, duration, count and size, and `cost.js` stays the one that writes money — a Go test on main holds `cost.js` to that, and it has the exact decimal rounding
- **D8** (2026-12-26) — A token count under 1,000 is written whole ("850"), not as "0.9k" as in one mockup row — the shorter form would be less exact and no shorter
- **D9** (2026-12-26) — The session page's quiet line follows the time rule (today "04:38 to 04:45"), though its picture shows a date on a session of the same day — design.md section 3 is text, and text wins over pictures
- **D10** (2026-12-26) — "Active" is explained as "The session did something in the last 5 minutes", not "made a call" — `isActive` counts hook events too (`internal/ui/api_view.go`)
- **D11** (2026-12-26) — A secret's chip says "1 secret", not "1 secret file" — the server's kind `secret_touched` also counts a secret found in a prompt or in tool output, and the list does not say which
- **D12** (2026-12-26) — The words of a "Needs a look" kind and the title "Hooks only · folder" are translated in `terms.js` — they come from the server, and this change may not touch Go; `formats.test.js` reads `view.go`, so a new kind without words fails
- **D13** (2026-12-26) — The page never writes the name of a client: fixed text says "your coding agent" or "the agent", and a client's name is built from the id in the data ("Some Client") — the design says "Claude Code", but `internal/core/purity_test.go` forbids it in `internal/ui`, and that test is the repo's agnosticism rule, not a check of old text. So the first run cannot offer `claude` with a Copy button; the server would have to send the client's name and command (needs Go code)
- **D14** (2026-12-26) — Every page holds one live stream, also those with nothing of their own to update — the design shows the live state on every page, and the word must be true; such a page also reloads now when its data is deleted. One stream per tab was the limit already (066), and it is closed in a hidden tab
- **D15** (2026-12-26) — A page under Sessions (a session, a call, what is not tied to a session) marks "Sessions" in the top bar with `aria-current="true"`, and the way back stands in front of the page's own heading — the bar has no room for a trail beside four names
- **D16** (2026-12-26) — One Go test is added outside the UI folder, `cmd/gateway/json_golden_test.go`: the `--json` answers of every read command against files written by main at 49f72e3 — the export had such a test, the other commands were only compared with the API of the same build, which cannot show a change against main
- **D17** (2026-12-26) — The calls not tied to a session are paged with the API's own positions: the page keeps the position each page starts at, so Previous asks for a page already seen, and the count under the list is of this page only — the API has no total for them, and a new one would be Go code
- **D18** (2026-12-26) — An opened host lists 200 connections and then "Show 200 more", not "Show all N" — one host can have tens of thousands, and drawing them all would stop the page
- **D19** (2026-12-26) — A host name may wrap after a dot, a dash or a colon only; its bytes are hidden below 640 px and stay in the opened row — so a long host is whole and readable at 390 px (AC18)
- **D20** (2026-12-26) — A File column shows the folder, then the bold name, and cuts the folder first; the page number of Files is not in its address — the name is what is looked for, and main has no address for a page of files either
- **D21** (2026-12-26) — When a further page of Files fails, its rows stay and the error stands in the status line; an empty range offers "Show 30 days", and "Go to Sessions" when it is 30 days already — one next step, never a dead end
- **D22** (2026-12-26) — A change linked by guess says so in the Tool cell ("Edit · only one running"), and "Who" says "Outside any tool call", never "you" — the gateway cannot know who typed it; the design says "you", which would need Go code
- **D23** (2026-12-26) — An opened diff has a fixed height and scrolls inside — so opening one moves the rows below it once, not again when it arrives
- **D24** (2026-12-26) — "Sessions, calls and events (database)" is the database and its log less the space it can reuse, so the three rows add up to the total — the API's own fields overlap
- **D25** (2026-12-26) — In the cleanup dialog Cancel has the focus; with nothing to delete, or after an error, there is only Close — Enter must not delete
- **D26** (2026-12-26) — A session's account is asked for after the first paint, only when more than one is known, and stands last in the quiet line — so it moves nothing and costs no time (AC16, AC30)
- **D27** (2026-12-26) — A row of a session's Files tab opens the Details dialog, which has "All history"; over 200 files the tab links to the Files page — the row's details of this session come first, the whole history is one click further
- **D28** (2026-12-26) — A turn's head names the models only when they are not the same on every turn — the quiet line names them already
- **D29** (2026-12-26) — Phrases the server writes are reworded by an exact list in `terms.js` ("sub-agent", "can't be pinned to", "captured"), never by a pattern — a prompt or a tool's text must never change; `formats.test.js` checks both sides
- **D30** (2026-12-26) — The "failed" count of a turn is counted in the page: failed tool calls and failed model calls — the server's `counts.failed` has the tool calls only, and the design's picture counts both
- **D31** (2026-12-26) — "Not tied to" is the one phrase for what has no known owner, a session or a tool call — the pictures use it for both
- **D32** (2026-12-26) — The tools tables keep the client's own tool name, "Agent", where the picture says "Subagent" — renaming it needs to know the client (Go code, PR 074)
- **D33** (2026-12-26) — The key bar at the bottom is gone; Help lists the keys and a test holds the list to `keys.js` — the design has no bar, and it took a row from every page
- **D34** (2026-12-26) — A session's row is one link, its title, whose area covers the row; the cells with a hover are more links to the same place outside the tab order — `web_test.go` allows no click handler on a row, and one stop for each row is enough
- **D35** (2026-12-26) — The account list keeps its place while hidden, which leaves an empty row at 390 px — with it gone, a second account would move the list as it loads (AC29); a phone layout is not in this change
- **D36** (2026-12-26) — "Run times are approximate" shows only when some are, and "≈" stays on each value — a line that is always there says nothing
- **D37** (2026-12-26) — The chart of the strip is hidden below 960 px, and the two tables stand under each other below 1280 px — they do not fit in one row there
- **D38** (2026-12-26) — A session known from hooks only shows the chip "No model calls" in the "Needs a look" column — the filter of that name shows it, and the row needs a reason for having no cost
- **D39** (2026-12-26) — Another page is named in the browser's tab ("Files · Gateway"), read out once, and takes the focus when the link that led there is gone; the first page says nothing — AC37 asks for the announcement, and the browser reads the first page itself
- **D40** (2026-12-26) — At 390 px "Reconnecting" and "Cleaning up …" hang from the top bar as a small tag — they do not fit beside four names, and a second line in the bar would push the page down each time the connection drops
- **D41** (2026-12-26) — An error in a page's handling of a live event is no longer swallowed with malformed events; it reaches the console — a broken focus hand-over had stopped live stories silently, on main too
- **D42** (2026-12-26) — "No sessions match the search …" keeps its sentence, unlike Files' title and line — it names the filter, the search and the account together (spec 046 U8)
- **D43** (2026-12-26) — Every token count is short with the whole number on hover, in the Context tab and one call's details too; only the cost table of a call keeps whole counts — there tokens × price is meant to be checked
- **D44** (2026-12-26) — A session that is over, missing or not read holds the plain stream, as every other page does (D14) — else the top bar keeps the last page's "Live" with no connection behind it
- **D45** (2026-12-26) — Sessions of no known account do not count as a second account, on the list as on the session page — AC16: with one account there is nothing to tell apart
- **D46** (2026-12-26) — "◷ running" is green — it means live (AC14); amber is kept for what needs a look, and main's amber predates that rule
- **D47** (2026-12-26) — From 640 to about 850 px the seven tabs take two rows beside the turn list — the design names no other place for them, and before they ran under the Formatted / Raw switch or past the window
- **D48** (2026-12-26) — `formats.test.js` reads the server's source for sentences with a replaced word — the first review found three that the example data does not show
- **D49** (2026-12-26) — Correction to D47: from 640 to about 660 px the tabs take three rows, and on a phone too — a jump therefore stops below the row's measured height, not below a fixed one
- **D50** (2026-12-26) — The Tools and Context tabs show the first ten subagents, then "Show all N subagents" — with 30 of them the Context tab was over 3,000 px tall, and every other list in a page works this way
- **D51** (2026-12-26) — A subagent's name is never reworded, which narrows D29: only the server's own word for one is — a person who names a subagent "Sub-agent docs" must find that name
- **D52** (2026-12-26) — A page whose session is over goes live again when the plain stream says the session is running — "ended" is only five quiet minutes, and the page said "Live" while it stood still
- **D53** (2026-12-26) — After "Try again" the focus goes to the heading over the box: a page's h1 or a dialog's title — the button goes with its box, and the heading is what the answer belongs to
- **D54** (2026-12-26) — State boxes have their title at 13 px and "Clear search" as in the design's picture; D42 stays, so the no-match title keeps its longer sentence

## Notes
- **Main, before any change** (49f72e3, 500 seeded sessions, headless Chrome, median of 10
  loads): first rows 143.5 ms, first story 97.5 ms. Layout shift: list 0, switching ranges 0,
  a session 0.0257, Files 0.0257: the page moves down when the top bar is built.
- **Pictures of main:** 52 states at three widths in four themes, 624 pictures, in
  `~/.cache/llmgw-073/before` (not in the repo).
- **A live story could stop for good.** With the focus on a list inside a turn that was still
  running, the redraw called `flatMap` on a browser's node list, which has none. The tests' DOM
  stub uses arrays, so no test saw it; `dom-api.test.js` now finds that form too. Main has the
  same fault.
- **Six connections.** A browser opens six connections to one host and every page holds one
  stream, so a script that opens more tabs at once sees pages that never get live. The picture
  and flow scripts open four.
- **Seeded sessions of one day hide shifts.** All 500 are from today, so switching the range
  changed no number. The check multiplies the answer's numbers by 1,237 instead.
- **`display: inline-flex` and "…".** `text-overflow` does nothing for the text of a flex box; a
  link in a table that can be cut needs `display: block`.
- **Review, round 1** (2026-12-26, an independent reviewer on 1809ae3): 3 must-fix, 7 should-fix
  and 7 small findings, all fixed. The three were a stale "Live" on ended sessions, one account
  plus "unknown" shown as two, and a blank mark in a running turn's head.
- **Review, round 2** (2026-12-26, the same reviewer on bd8e9d7): the fixes of round 1 hold but for
  one label under the Sites tab. It found 3 new should-fix findings and 7 small ones: a jump that
  hid its heading behind a tab row of two lines, an ended session that went on without the page,
  and "Try again" losing the focus in five places. All are fixed. There is no third round.
- **Many subagents.** The demo session has three, so a session with 30 was made from it, with long
  names and six levels. The story shows in 0.13 to 0.21 s and the Subagents side draws in 11 to
  30 ms. Two faults came out: names cut at the edge of their card, and a Context tab 326 px wider
  than a phone. Nesting deeper than four levels is drawn at the fourth, with the depth in words.
- **Correction to "Main, before any change"** (2026-12-26): main's layout shift of 0.0257 did not
  come back in 27 more loads of a session and of Files. It was one load per page, so it is not
  counted as something this change fixed. Both versions are at 0 in ten loads each. Medians of the
  last run: first rows 155.0 ms on main and 136.6 ms here, first story 99.7 and 96.6 ms.
- **Flows, last run** (2026-12-26): 30 of 33 checks passed. A new turn that arrives above a reader
  who has scrolled 120 px down still moves the story, as on main; earlier runs passed only because
  no turn came in that time. And a single call's title said "Call" after a reload, not "Call #1":
  the server leaves the number out when it holds no current view of the session (spec 017 AC12).
  With no session running, Back and reload bring all 15 addresses back as they were.
