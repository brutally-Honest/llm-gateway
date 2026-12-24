---
feature: 066-page-shift
kind: fix
created: 2026-12-24
branch: fix/066-page-shift
status: done
---

## Problem

A session page draws its tabs and a loader at the top at once, and the overview above them only when the session's data arrives. The overview then pushes everything down by 300 to 1,000 pixels. Measured as layout shift, on every session page: about 0.14 to 0.20 at 1400 px, 0.26 to 0.42 at 760 px and 0.34 to 0.37 at 420 px, where 0 is no movement and 0.1 is the usual limit for a good page. It happens on each reload and each time a session is opened from the list, and it was there before specs 063 and 064.

## Goal

Nothing on a session page moves while it loads: layout shift 0 at 1400, 760 and 420 px, dark and light, Lean and Stark, whether the answer is fast, slow, or late because a large session is still being built.

## Non-goals

- The heights of the parts themselves: a session with more to look at still has a taller overview.
- Updates to a live session once it has loaded (spec 051 owns those).
- The sessions list, which already measures 0.
- Any change to the API or to `internal/core/`.

## Acceptance criteria

- **AC1** — While a session page waits for its data, the system shall hold the overview's place with a card made of the overview's own parts: the title, the facts with the account, the export button, the two tiles, "Needs a look" with one item, and the cost line.
- **AC2** — When the data arrives, the system shall draw the overview, the tabs and the story together, so that nothing already on screen moves: layout shift 0 at 1400, 760 and 420 px, in dark and light, in Lean and Stark.
- **AC3** — When the answer comes within 0.2 s, the system shall draw no loader at all, neither in the overview's place nor in the turn list, so a fast page does not flash.
- **AC4** — When the server is still building the session, the system shall say "building session…" in the place of "Loading the session…", without moving anything.
- **AC5** — If the data cannot be loaded or the session does not exist, then the system shall remove the waiting card and show the message, as before.
- **AC6** — The waiting card's made-up parts shall be hidden from a screen reader, and its one line of text shall be read out as a status.

## Edge cases

- **E1** — A session with nothing to look at, or with several things → the overview is shorter or taller than the place held for it. The tabs and the story are first drawn below the real overview, so they do not move (AC2).
- **E2** — A title or facts that need more lines than the waiting card has → same as E1 (AC2).
- **E3** — A session opened from the list, with no reload → same as a reload (AC2, AC3).
- **E4** — The first live update of an active session, just after its data → changes nothing that did not change (AC2).
- **E5** — Reduced motion → the waiting card does not shimmer; it still appears only after 0.2 s (AC3).
