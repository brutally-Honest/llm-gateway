# 051: clean ends to scroll boxes, and space under sideways scrollbars

Covers item #32 (AC22, AC15). Each check gives what to do, the expected result, then the
result seen. Fill in "Seen" and attach the after screenshots when the check is run.

- **AC22 (the rework):** every area inside a card that scrolls up and down ends cleanly. A
  band at its bottom edge fades the text out to the box's own background, so no line shows
  cut in half and it is plain there is more below. Scrolled to the end, the last line shows
  whole. The boxes: the PROMPT and FINAL ANSWER bodies, `pre` blocks (tool input and
  output, effect bodies, reminders, the call details' message bodies), diffs, a call's
  capped reply, and the sessions list (research D35).
- **AC15:** where content really scrolls sideways (a long code line, a wide Markdown table,
  the sessions list), there is space below the content and below the scrollbar (D36 keeps
  this).

The change is CSS only, in `internal/ui/web/style.css`.

## Setup

1. Use a throwaway gateway and store (see `046-ui-polish.md`, setup 1 to 3), or the branch
   build installed as the service. Never point a throwaway check at the real HOME.
2. Browser: Chrome, window 900 px wide (`window.innerWidth` about 900). Light and dark mode
   both, chosen in the gateway's settings. macOS: also with "Show scroll bars: Always".
3. A session with a long prompt (more lines than the box shows) and a long final answer,
   one of them with a code block whose line is wider than the card. Any real Claude Code
   session where you pasted a long prompt and got a long answer will do.

## Checks

### 1. Long prompt at 900 px (AC22)

Open the session and find the turn with the long prompt. Do not scroll the box. Then scroll
it part way, then to its end. Light, then dark.

Expected: untouched, the last visible line fades out into the box's background; no line
shows crisp and cut in half at the bottom edge. Part way, the same. At the end, the last
line shows whole, with a little space below it.

Before (2026-12-04, the human): the box cut a line in half at its bottom edge.
After light: ![after light](<!-- screenshot path -->)
After dark: ![after dark](<!-- screenshot path -->)
Seen: not run separately on 2026-12-04; covered by the node tests and the headless Chrome check.

### 2. Long final answer at 900 px (AC22, AC15)

The same for the long final answer. If it has a code block with a long line, scroll that
block sideways too.

Expected: as check 1. The code block scrolls sideways with about 4px of space between the
code and its bar, and about 4px below the bar. The fade at the answer's bottom edge stays in
place when the code block is scrolled sideways.

Before (2026-12-04, the human): half a line showed at the bottom edge.
After light: ![after light](<!-- screenshot path -->)
After dark: ![after dark](<!-- screenshot path -->)
Seen (2026-12-04, the human, branch build, 900 px, light and dark): a long final answer
fades at its bottom edge, and the band clears at the scroll end. Passed.

### 3. A long `pre` (AC22)

Open a tool call with long output (the tool dialog, or the call details' message bodies),
and a file change with a long diff.

Expected: each box's bottom edge fades out with no half-cut line; at its end the last line
shows whole.

Seen: not run separately on 2026-12-04; covered by the node tests and the headless Chrome check.

### 4. Sessions list (AC22, AC15)

Open the sessions list at 900 px with enough sessions to scroll.

Expected: the bottom row fades out at the card's edge. The table scrolls sideways inside the
card, with about 4px of space above and below the bar; the fade stays in view when it is
scrolled sideways. The card's outer height is unchanged (the pager does not move).

Seen: not run separately on 2026-12-04; covered by the node tests and the headless Chrome check.

### 5. Boxes that fit (regression, E10)

Open a one-line prompt, a short answer and a short `pre`. Then open the sessions list with
the Active or Hooks only filter so it shows one or two rows. Then type into the search so
the list grows past the card and shrinks back.

Expected: no band and no extra space under any box that fits, the list of one or two rows
included. As the list grows past its card, the band appears at its bottom edge, and it
goes when the list shrinks back or is scrolled to its end.

Seen (2026-12-04, the human, branch build, 900 px, light and dark): no band on the sessions
list under the Active or Hooks only filter, or on a one-line prompt. Passed.

## Earlier results

- 2026-12-02, before AC15's change (Linux Chrome, light, 900 px): a code block's scrollbar
  sat flush on its bottom edge, and the sessions list's on the card's bottom border.
  Screenshots kept outside the repo:
  `/tmp/claude-chrome-screenshots-j6W02C/screenshot-1796222563743-0.png` (code block),
  `/tmp/claude-chrome-screenshots-j6W02C/screenshot-1796222574903-1.png` (sessions list).
- 2026-12-04, the human, branch build installed as the service, 900 px: **failed as
  built**. No card on the session page showed a sideways scrollbar, and the real fault was
  the half-cut line at the bottom of vertically scrolling boxes. Reworked (D35, D36).
- 2026-12-04, during the rework, headless Chrome at 900 px, light and dark, on a test page
  using the real `style.css` (a long prompt, a long answer with a wide code line, a long
  `pre`): the last visible line fades out and the cut edge is hidden; the code block shows
  its sideways bar with space around it. Not a substitute for checks 1 to 5.
- 2026-12-04, the human's re-check on the rebuilt branch build, 900 px: scroll boxes fine,
  with one bug. The fade band also drew on boxes that do not overflow: a one-line PROMPT
  showed an empty dark band under its text, and the sessions list with one or two rows
  (Active or Hooks only filter) a grey band under its last row. Fixed (D38, D40). The band
  now shows only while the box overflows and is not at its end, and adds no space. Check 5
  covers it.
- 2026-12-04, the human's check of the fade band on the branch build, 900 px, light and
  dark: **passed**. No band on the sessions list under the Active or Hooks only filter, or
  on a one-line prompt. A long final answer fades at its bottom edge, and the band clears
  at the scroll end. Recorded under checks 2 and 5. Checks 1, 3 and 4 have no separate
  result beyond the earlier re-check's "scroll boxes fine".
