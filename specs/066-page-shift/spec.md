---
feature: 066-page-shift
kind: fix
created: 2026-12-24
branch: fix/066-page-shift
status: done
---

## Problem

A session page draws its tabs and a loader at the top at once, and the overview above them only when the session's data arrives. The overview then pushes everything down by 300 to 1,000 pixels. Measured as layout shift, on every session page: about 0.14 to 0.20 at 1400 px, 0.26 to 0.42 at 760 px and 0.34 to 0.37 at 420 px, where 0 is no movement and 0.1 is the usual limit for a good page. It happens on each reload and each time a session is opened from the list, and it was there before specs 063 and 064.

Added on 2026-12-25, after a check on a Mac: the details of a tool call, a file or a site do not close on a click outside them, and the header's dialogs have no ×. On the sessions list, a switch between Today, 7 days and 30 days empties the cards and moves the filter row and the table as the "runs not captured" line goes and comes: layout shift 0.015 to 0.03 at 1400 px, 0.02 to 0.06 at 760 px and 0.03 to 0.15 at 420 px. With that line on screen the seven cards are 123 px wide and leave 400 px empty on the right at 1400 px, the cost breaks onto two lines, and the space around the filter row is 44 px above and 14 px below it (61 px below at 760 px, 87 px at 420 px). In the Stark style the dot of a running session in the list is black in light and white in dark, so it does not look live.

Found while checking: after the page was left for another address and opened again about ten times in one tab, requests wait for good and the page stays empty. v1.1.0 has it too. For the same reason a seventh tab with a live page does not load while six others are open.

## Goal

Every dialog closes the same three ways. A switch of the range moves nothing on the sessions list, and its cards, filter row and table are evenly spaced. Nothing on a session page moves while it loads: layout shift 0 at 1400, 760 and 420 px, dark and light, Lean and Stark, whether the answer is fast, slow, or late because a large session is still being built.

## Non-goals

- The heights of the parts themselves: a session with more to look at still has a taller overview.
- Updates to a live session once it has loaded (spec 051 owns those).
- The sessions list while it loads, which already measures 0 (its range switch is AC9 and AC10).
- Any change to the API or to `internal/core/`.

## Acceptance criteria

- **AC1** — While a session page waits for its data, the system shall hold the overview's place with a card made of the overview's own parts: the title, the facts with the account, the export button, the two tiles, "Needs a look" with one item, and the cost line.
- **AC2** — When the data arrives, the system shall draw the overview, the tabs and the story together, so that nothing already on screen moves: layout shift 0 at 1400, 760 and 420 px, in dark and light, in Lean and Stark.
- **AC3** — When the answer comes within 0.2 s, the system shall draw no loader at all, neither in the overview's place nor in the turn list, so a fast page does not flash.
- **AC4** — When the server is still building the session, the system shall say "building session…" in the place of "Loading the session…", without moving anything.
- **AC5** — If the data cannot be loaded or the session does not exist, then the system shall remove the waiting card and show the message, as before.
- **AC6** — The waiting card's made-up parts shall be hidden from a screen reader, and its one line of text shall be read out as a status.

- **AC7** — When a person clicks a dialog's ×, presses Esc, or clicks outside it, the system shall close that dialog and give the focus back to what opened it. This holds for every dialog on every page, from one shared piece of code.
- **AC8** — When a person clicks inside a dialog, or drags from inside it to outside or from outside to inside, the system shall keep it open.
- **AC9** — When a person picks another range, the system shall mark its button at once and keep the rows, the numbers and the words that name their range as they are until the new numbers arrive, then change numbers and words in one step. Layout shift is 0.
- **AC10** — The line "N runs not captured: the gateway was down" shall have a fixed place under the cards, whether it says something or not.
- **AC11** — The seven cards shall fill the whole width evenly, with the same padding in each: seven in a row from 1280 px, four and three below it, and two in a row with the cost across at 640 px and less. The system shall never break a card's value onto a second line.
- **AC12** — The space between the cards and the filter row and between the filter row and the table shall be the same, at every width, with and without the "runs not captured" line, and with and without selected rows.
- **AC13** — The dot of a running session in the sessions list shall be the same green in Stark as in Lean, in dark and in light.
- **AC14** — When the page is left for another address, or reloaded, the system shall close its live connection, so that after any number of loads and moves in one tab every request finishes.
- **AC15** — When the browser's Back or Forward button shows a page it kept, the system shall open the live connection again and read again what the page may have missed, keeping what is on screen, and the scroll place, until the answer arrives.
- **AC16** — When a tab has been hidden for 3 seconds (another tab in front, or the window minimised), the system shall close its live connection. When the tab is seen again, the system shall connect again and read its rows and numbers again, with the old ones on screen until the new ones arrive, the scroll place kept and nothing else moved. With ten tabs on live pages, every request of the tab in front shall finish.

## Edge cases

- **E1** — A session with nothing to look at, or with several things → the overview is shorter or taller than the place held for it. The tabs and the story are first drawn below the real overview, so they do not move (AC2).
- **E2** — A title or facts that need more lines than the waiting card has → same as E1 (AC2).
- **E3** — A session opened from the list, with no reload → same as a reload (AC2, AC3).
- **E4** — The first live update of an active session, just after its data → changes nothing that did not change (AC2).
- **E5** — Reduced motion → the waiting card does not shimmer; it still appears only after 0.2 s (AC3).
- **E6** — A dialog open over another (a tool call's details over a model call, Settings over a model call) → only the top one closes (AC7).
- **E7** — The cleanup's Delete request is on its way → no way out closes Settings until the answer is there, as before (AC7).
- **E8** — A page opened on a stored 7 or 30 days has no numbers to keep → the cards show "…" in their places until the first answer (AC9).
- **E9** — The list is left and opened again, or the range is picked back, while the numbers are on their way → the words still name the range the numbers on screen are for (AC9).
- **E10** — The new numbers cannot be read → the cards show no totals under the new range's words, as before (AC9).
- **E11** — A value wider than its card ("≥ $123,456.78" in a 1280 px window) → its card grows a little and the others give way; it still does not break (AC11).
- **E12** — Rows are selected in a window of 740 px or less, where the selection bar has no room beside the account → it stands at the window's bottom edge, and the page can be scrolled clear of it (AC12).
- **E13** — The page is left while it waits to connect again → it does not connect while it is away; back on it, it connects at once (AC14, AC15).
- **E14** — The page comes back within the 30 s the server asked for after a failed snapshot → it waits for the rest of them (AC15).
- **E15** — A cleanup deleted sessions while the page was away → they are gone from the list once its rows are read again; the page of unassigned connections is drawn anew (AC15).
- **E16** — Seven live pages in view at once, in windows side by side → the seventh waits: the browser's limit is for all its windows together. Not changed here.
- **E17** — More than six tabs are gone through within 3 seconds → the seventh waits until the first has closed, at most about 4 seconds, then loads (AC16).
- **E18** — A cleanup deleted the session while its tab was hidden → the page says "Session not found." when it is seen again (AC16).
- **E19** — A tab is opened in the background → its rows are read, and it connects when it is first seen (AC16).
- **E20** — A tab is hidden while a session's page is still loading → the connection is not opened until the tab is seen (AC16).
