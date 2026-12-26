---
feature: 073-ui-polish
kind: feat
created: 2026-12-26
branch: feat/073-ui-polish
status: draft
---

## Problem
A new user does not understand the pages without help: the words change from page to page, Files
is a small grey word, Help explains six labels and none of the basic ones, and the first run says
to reload. A power user sees five sessions at a time and must scroll past an overview card to
reach the story. The same thing (a list, a dialog, a switch, a time) looks different in
different places. The audit with 21 items is `design.md`, section 2.

## Goal
A new user understands every page without help, a power user reaches every detail in one click,
and the same thing looks and works the same everywhere. `design.md` is the approved design.

## Non-goals
- No new feature, no change in Go code (a Go test that checks the page's text excepted), no
  change of the store, the API, the JSON export or any command's output.
- `design.md` section 5 (README and docs) and audit item 20 (the main agent's model first) are
  PR 074. Audit item 21 and `design.md` section 7 are v1.2.1.
- No special layout for a phone: at 390 px every page stays readable and usable.

## Acceptance criteria
### The audit
- **AC1** (item 1) — When any page is open, the top bar shall name four pages, Sessions, Files,
  Help and Settings, and mark the one that is open.
- **AC2** (item 2) — When the sessions list shows at 1440 × 900, at least ten sessions shall fit
  its box, in rows of two lines, with the cost first and no cache figures.
- **AC3** (item 3) — When a session needs a look, its row shall say so in a column of its own:
  failures in red with their count, the rest in amber as "N to check", a secret by its name.
- **AC4** (item 4) — When a session page opens at 1440 × 900, its turn list and its tabs shall
  start above the middle of the window, and the needs-a-look list shall open in place on a click.
- **AC5** (item 5) — While the totals load, their places shall hold grey bars; after an error
  they shall say so and offer "Try again". A total that is not known shall never read 0.
- **AC6** (item 6) — The Help page shall explain the basic words, every mark and the cost.
- **AC7** (item 7) — When no session was recorded yet, the Sessions page shall show the next
  steps only, and shall turn into the list by itself when the first session arrives.
- **AC8** (item 8) — Every time on screen shall read 04:39 today, 25 Dec 18:20 this year and
  25 Dec 2025 before that, with the seconds on hover.
- **AC9** (item 9) — Every page, dialog and tooltip shall use the words of `design.md` section 3.
- **AC10** (item 10) — The stylesheet shall use only the five font sizes, the six space steps
  and the three breakpoints of `design.md` section 3, and a test shall fail on any other.
- **AC11** (item 11) — Every main list shall end with the pager, every inner list with "Show
  all N", every choice of two to four shall be the switch, and every text link shall look alike.
- **AC12** (item 12) — Every dialog shall share one frame: a title of 16 px, ✕ at the top right,
  a right-aligned footer with the main action last, and a body that scrolls.
- **AC13** (item 13) — When something is empty, loading, failed or not found, one shared part
  shall stand in the content's place, say it in plain words and offer one next step.
- **AC14** (item 14) — Green shall mean live, active, ok or added, red failed, deleted or
  removed, amber needs a look, in all four themes. Links, tabs and the main button shall be ink
  in Lean and violet in Stark, and token bars and charts grey.
- **AC15** (item 15) — When a session's Files tab lists a changed file, its row shall show the
  folder as well as the name.
- **AC16** (item 16) — When at most one account is known, no page shall show an account.
- **AC17** (item 17) — The Main agent and Subagents switch shall be 28 px high, and "?" shall
  open the Help page from every page.
- **AC18** (item 18) — When a host name is wider than its column at 390 px, it shall never break
  inside a word.
- **AC19** (item 19) — No table header shall be cut in either style at 900 px or wider.

### The pages
- **AC20** — The top bar shall show the live state with its word, "Live", "Reconnecting" or
  "Cleaning up N of M", and the capture banner shall stay under it.
- **AC21** — The sessions list shall show the strip, the filters, the rows, the pager, Cost by
  model, Tools and one line for what is not tied to a session, with the data `design.md`
  section 4 names. What left the row shall be in its hover text or on the session page.
- **AC22** — The session page shall show the title row, one quiet line, the strip, the turn list
  and the tabs, newest turn first. A turn shall read Prompt, Steps, Answer. Side calls shall
  close the Context tab, with cache write and cache read. While a turn runs, nothing shall jump.
- **AC23** — The Files page shall list files with Previous and Next, and one file's page shall be
  a table of when, session, turn, who, tool, lines and diff.
- **AC24** — The Settings page shall hold Look, Storage and Clean up. Preview shall open the
  shared dialog with what would go, Cancel and Delete. A cleanup's safety shall stay as it is.
- **AC25** — The Help page and every tooltip shall take their words from `terms.js`.
- **AC26** — The first run shall show the next steps with copy buttons, the recording state and
  where the data is kept.

### The rules
- **AC27** — No file under `internal/`, other than `internal/ui/web/`, `internal/ui/webtest/`
  and Go tests of the page's text, shall change, so the JSON export and every `--json` output
  stay byte for byte as on main. `json_golden_test.go` and `export_golden_test.go` in
  `cmd/gateway/` prove it.
- **AC28** — The page shall stay vanilla JS with no new dependency, no build step and nothing
  loaded from another host.
- **AC29** — The layout shift shall be 0 while the sessions list, a session, Files, Settings and
  Help load, and when the range is switched.
- **AC30** — The first rows of the sessions list and the first story of a session shall come at
  most 5% later than on main: median of 10 loads, a store of 500 sessions.
- **AC31** — Every dialog shall go through `modal.js`.
- **AC32** — Every address that works on main shall keep working, with the same values.
- **AC33** — Everything the page shows on main shall still be reachable in the page, except the
  sites total of a whole range.
- **AC34** — Every colour shall come from a theme variable, and every text pair shall have a
  contrast of 4.5:1 or better in all four themes.
- **AC35** — No test shall be weakened, skipped or deleted to make it pass. A test of an old look
  or word is rewritten for the new one, and the PR lists it.
- **AC36** — At 390 px every page shall be readable and reachable with no sideways page scroll.
- **AC37** — Every action shall work by keyboard, in the order on screen, with the focus back
  where it was after a dialog closes, page changes announced and controls at least 24 px high.

## Edge cases
- **E1** — The first session arrives while the first-run page is open → the page becomes the
  list without a reload (AC7).
- **E2** — A cleanup is started from another tab or by the schedule → the top bar and the
  Settings page show it, and an open offer turns into the reason it cannot go ahead (AC24).
- **E3** — A live update arrives while the needs-a-look list, a turn's steps or a tab is open →
  it stays open and keeps the focus (AC22).
- **E4** — The filter or search changes while the reader is on page 3 of Files → page 1 (AC23).
- **E5** — An address with `kind=hooks` → the filter "No model calls" (AC32).
- **E6** — A total is partly known (a call with no price) → "≥ $0.12", explained on hover (AC5).
- **E7** — Only sessions with an unknown account exist → no account is shown (AC16).
