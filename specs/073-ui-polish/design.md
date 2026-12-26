# Design 073 and 074: UI redesign, then README, docs and small fixes

Status: APPROVED by the owner 2026-12-26, all of it. Not built yet. Ships in v1.2.0. Base: main at 49f72e3 or later (071 is merged as #117).
Mockups: https://claude.ai/artifact/SoKCK4yrFjUe8CCP4dyaRP (pages: Sessions list, Session page, Files, Settings, Help and first run, Rules). `ui.css` in that canvas holds the proposed tokens and parts for all four themes.
Split by the owner 2026-12-26: PR 073 is only the UI (sections 2 to 4 and 6). PR 074 is README, docs and small fixes (section 5, audit item 20, the bug below). Both ship in v1.2.0; 074 starts after 073 is merged.
No new features. JSON export, `--json` output and the store do not change.

## 1. The owner's answers (2026-12-26)
- Who: a general user and a power user. Simple first, depth one click away.
- Looks at most: what a session did, cost and tokens, what is running, what went wrong. All four.
- Annoys most: hard to find, too many numbers, pages don't match, text cut or hard to read. All four.
- Scope: rethink every page.
- Styles: Lean is the main one. Stark has the same layout, only its own colors, corners and label font.
- Navigation: top bar with four pages: Sessions, Files, Help, Settings.
- Lists: page buttons for a page's main list, "Show all" for short lists inside a page.
- Density: compact lists, roomy prompts and answers.
- Sessions page: the list first, with a slim summary, cost first. Session page: slim summary, then the story.
- Never looks at: cache write and read, unassigned and ungrouped. (He did NOT pick side calls, hooks only, or the Tools and Cost cards.)
- Phone (390 px): not a priority. Must stay usable, no special layout.
- README: about 80 lines; one sentence, then a picture.

## 2. Audit
How: main at db77e59 built in the cloud sandbox (SQLite engine swapped for testing), 60 demo sessions. 34 pages, dialogs and states at 1440, 900 and 390 px, both styles, light and dark: 408 screenshots. Plus a script for contrast, cut text, missing names and small targets at 1440.
Already fine: no page scrolls sideways at any size; text contrast is 4.5:1 or better on the 13 views measured; every control has a name; colors already come from variables.

| # | Problem | Where | Hurts | Fix |
|---|---|---|---|---|
| 1 | Files is a small grey word; Help and Settings are icons; no word leads back to Sessions; the Files page trail says "Sessions /" | every page | high | four named pages in the top bar |
| 2 | About 5 sessions fit at 1440x900; the Tokens column takes 5 lines; a row can hold 12+ numbers | sessions list | high | two-line rows (10 fit), cost first, cache split moved |
| 3 | What went wrong is one long amber line, cut at the end | sessions list | high | own column: "2 failed", "3 to check" |
| 4 | The overview card fills the first screen; story and tabs start at about 830 px; opening a tab changes nothing you can see | session page | high | one summary strip; the needs-a-look list opens on click |
| 5 | While loading or after an error, the totals show 0 sessions, 0 calls, as if true | sessions list | high | grey bars while loading, "could not load" after an error |
| 6 | Help explains 6 labels, none of the basic words, marks or the cost | Help | high | a Help page |
| 7 | First run shows zero tiles and filters, and says "Reload this page", though the page updates by itself (tested) | first run | high | a page with only the next steps |
| 8 | Three time formats: 4:39 AM, 04:38:27, 2026-12-26 04:39 | all | medium | 04:39; older: 25 Dec 18:20 |
| 9 | Several names for one thing: exchange/call, Agents/main/main thread, hooks only/none captured, ungrouped/unassigned | all | medium | one word list (section 3) |
| 10 | 22 font sizes, 82 paddings, 32 gaps, 11 breakpoints; one session page uses 12 font sizes | CSS | medium | 5 sizes, 6 steps, 3 breakpoints |
| 11 | Three ways to end a list; two looks for "pick one"; five kinds of text link | all | medium | one rule and one part each |
| 12 | Dialogs differ in title size, close button and footer; the cleanup step leaves half the dialog empty | dialogs | medium | one dialog frame |
| 13 | A failed session load has no Retry; "Session not found" still shows tabs and "No turns"; an unknown address says "Nothing here." with no link | states | medium | one empty/loading/error part, always with a next step |
| 14 | Lean uses green for links, tabs, buttons and token bars as well as for ok and live; Stark shows ok in ink and warnings in blue | color | medium | section 3, colors |
| 15 | A changed file in a session shows its name without its folder; read files show it | session Files tab | medium | same row everywhere |
| 16 | "account unknown" on every row when no account is known | sessions list | medium | show the account only when there is more than one |
| 17 | The Main agent / Agents switch is 16 px high; the "?" key does nothing on a session page | session page | medium | 28 px; the Help page lists all keys |
| 18 | At 390 px the host column of unassigned connections breaks letter by letter | unassigned | medium | host never breaks inside a word |
| 19 | Stark cuts the headers of the Tools and Cost cards | sessions list | low | solved by the new table |
| 20 | The sessions list names the wrong model: models are sorted by name and the first is shown, so "claude-haiku" hides the main model whenever a subagent or a side call used it | sessions list | high | main agent's model first. `buildSummary` in internal/ui/api_sessions.go; the `--json` output keeps its order |
| 21 | 390 px: call details touch the left edge; the sessions table needs side scrolling in its box | phone | low | v1.2.1 |

### A bug found on the way (not a look problem)
A call that never reached the provider (gateway answers 502 `upstream_unreachable`) is not counted as failed. Outside a session it shows "✓ ok". In a session made of one such call: no turn, no "Needs a look", no error. Tested with hand-made requests, not with the real Claude Code. The body of such a request is not stored, which may be why. DECIDED: its own PR, 074, before the release.

## 3. Rules
- **Type:** 20 page title and main number; 16 section, dialog title, number; 14 prompts, answers, row titles; 13 everything else; 12 second line, labels, code. Weights 400, 500, 600.
- **Space:** 4, 8, 12, 16, 24, 32. Rows 56 px (two lines) or 36 px (one). Controls 32 px, small 28 px.
- **Breakpoints:** 640, 960, 1280.
- **Color:** green = live, active, ok, added. Red = failed, delete, removed. Amber = needs a look. Ink (black, white in dark) = main button, link, what is picked; in Stark that is violet. The logo stays green in Lean. Token bars and charts are grey. DECIDED: ink, not green, for links and tabs in Lean (the board "Option: keep green links and tabs" is rejected).
- **Buttons:** main, normal, small, link, danger; each with hover, focus, disabled, loading.
- **Pick one:** switch for 2 to 4 choices, dropdown (own arrow, as #116) for more, tabs for parts of one page.
- **Lists:** main list: 50 rows, Previous / Page N of M / Next, and the count. List inside a page: first 10 rows (tools: 5), then "Show all N". Very long inner lists (over 200) link to their own page.
- **Dialogs:** for a decision or one item's detail only: export, delete, diff, tool and call details. Title 16, ✕ top right, footer right-aligned, main action last, body scrolls, the frame does not. All through modal.js.
- **States:** nothing yet, loading and failed sit in the content's own place, with plain words and one action.
- **Long text:** titles: one line, cut, full on hover and on their own page. Paths: file name whole, folder cut, full on hover. Commands: one line in lists, whole when opened. Model names: never cut; "X and 1 more", where X is the main agent's model. Numbers: never cut or wrapped, right-aligned in tables. Prompts, answers, output: wrap, long ones scroll in their box.
- **Words:** session, turn, prompt, model call, tool call, step, side call, main agent, subagent, needs a look, no model calls (was hooks only), not tied to a session (was ungrouped, unassigned), Claude Code's own traffic (was harness), Formatted / Raw (was Preview / Raw).
- **Formats:** 24-hour time; today 04:39, this year 25 Dec 18:20, older 25 Dec 2025; seconds only on hover. Tokens 7.3k, exact on hover. Cost $0.08, "< $0.01", "≥ $0.12". Duration 0.4s, 25s, 4m 10s. "—" means not known, never 0.

## 4. Each page, and what each number answers
### Top bar
Logo, Sessions, Files, Help, Settings, then the live dot with its word ("Live", "Reconnecting", "Cleaning up 3 of 33"). The capture-problem banner stays under it.

### Sessions list
| Data | Question it answers | Decision |
|---|---|---|
| API-equivalent cost | what did this cost? | first in the strip |
| sessions, model calls, files changed | how much work was done? | keep, in the strip |
| input, output | where do the tokens go? | keep, named tokens in, tokens out |
| sites total | none for a whole range | remove from the top; stays per session |
| two small charts | when was it busy? | one, model calls |
| row: title, folder, model | which one is it? | keep |
| row: account | whose is it? | only with more than one account |
| row: needs a look | did something go wrong? | own column |
| row: prompts, subagents, files, commands, sites | what did it do? | two lines |
| row: model calls, tool calls, side calls | how did it work? | hover, and the session page |
| row: cost, in, out | what did it cost? | keep, cost first |
| row: cache write, cache read, token bar | none here | session's Context tab |
| row: time, last active | how long, when? | keep; "Active" replaces the time while active |
| Cost by model, Tools | which model costs, which tool fails or is slow? | keep under the list, cost first |
| ungrouped, unassigned | is something missing? | one line at the bottom, linking to their pages |

The list box keeps its fixed height, so nothing moves (066). The filter "Hooks only" becomes "No model calls".

### Session page
Title with a link back, Export at the right. One quiet line: when, folder, model, client, account if more than one. Strip: cost, needs a look (opens the list in place), time (split on hover), prompts and `!` commands, subagents (opens them), context (opens the tab). Then turn list on the left, tabs on the right; both start above the middle of the first screen. A turn reads Prompt, Steps, Answer. Side calls move to the end of the Context tab. The same order as today: newest first.

### Files
Same frame as the sessions list. Columns with headers: file, changes, sessions, last change, when. More than one change is bold. One file's page: a table of when, session, turn, who, tool, lines, diff.

### Settings (a page)
Look (theme, style), Storage (total, then what it is made of, in plain words), Clean up (days, Preview). Preview opens the shared dialog with what would go, Cancel and Delete. Progress shows on the page and in the top bar, as today.

### Help (a page)
How it works, Words, Marks and colors, Cost and tokens, What is not here, Keyboard, Commands. One source, terms.js, for the page and every tooltip. "?" opens it from any page. The Legend and the shortcuts dialog go away.

### First run
Only the next steps, copy buttons for `claude` and `gateway doctor`, the recording state, and where the data is kept. No tiles, no filters.

## 5. README and docs (PR 074)
- README, about 100 lines (the owner's brief of 2026-12-26, folded in here so the README is rewritten once). In this order: what is different in one sentence (it shows what the agent did to files and network, not only what the model asked for); a short GIF; why it is useful; install; check it works; how it compares with Langfuse, LiteLLM and ccusage; privacy; limits; three decisions and why; docs links; license.
- The sentence must stay true: file changes come from checkpoints, network only from what goes through the gateway's proxy (all Bash traffic only with the sandbox on). The limits section says so.
- The "33 µs" figure is not in the repo: spec 021 has a mean of 35 to 36 µs, and p50 about 50 µs, p99 about 230 µs on the dashboard. It is measured again and the README gives the measured number with how it was measured.
- Three decisions: no root needed to see files and network (ADR 0014); capture never slows or breaks a call, it drops and counts (ADR 0004); a change that cannot be tied to one tool call says so instead of guessing (ADR 0015).
- Wrong or repeated today: the README links what-gets-recorded.md twice and shows its first picture after 25 lines; ui.md is 738 lines because it also holds the API and JSON reference; roadmap.md's Done list repeats the changelog; the first-run text says to reload.
- ui.md: the user's guide, page by page. The API, JSON format and read commands move unchanged to docs/reference.md; links in CHANGELOG and docs follow.
- Every doc that says "the gear", "Legend", "hooks only", "ungrouped" or "unassigned" gets the new words. API names and JSON fields keep theirs.
- New screenshots from the demo script. The [1.2.0] changelog gets the UI entry.

## 6. Limits for the build
No layout shift (066); sessions list and session page no slower than main; vanilla JS; every dialog through modal.js; tests for contrast in all four themes; `#/` links, filters in the URL and old bookmarks keep working.

## 7. For v1.2.1 (low)
Rows as cards on a phone; call details at 390 px; Stark fine-tuning beyond colors.

## 8. Later (needs a new feature, not in this PR)
- A command for calls and connections not tied to a session (they have a page but no command).
- Follow the computer's light or dark setting.
- Sort the sessions list by cost or time.
- Added and removed lines on the Files list.

## 9. PRs after this one (the owner's list, 2026-12-26)
Before v1.2.0:
- **074, README, docs and small fixes, one PR, one commit each:** the README and docs of section 5; calls that never reach the provider count as failed; the right model in the sessions list; `/api/today` answers 504 on the first 7 and 30 day load of a big store; AGENTS.md says plainly which changes need no spec folder.
After v1.2.0 and the Reddit post:
- **"Too many alerts":** decide from real counts which kinds belong in Needs a look. 073 only groups them.
- **Request bodies as deltas** (schema 9, ADR 0004 is replaced): v1.3.0. See the handoff for the notes.
