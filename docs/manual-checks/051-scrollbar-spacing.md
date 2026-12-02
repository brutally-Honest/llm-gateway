# 051: space under sideways scrollbars

Covers item #32 (AC15): when a card's content scrolls sideways, there is visible space below
the content and below the scrollbar, in light and dark mode. The change is CSS only, in
`internal/ui/web/style.css`: one rule for `.sp-list`, `.md pre`, `.md .md-table` and
`.chapter .tx-b .md pre` (padding-bottom 4px, transparent 4px bottom border).

Not run yet. Each check gives what to do, the expected result, then the result seen. Fill in
"Seen" and attach the after screenshots when the check is run.

## Setup

1. Use a throwaway gateway and store (see `046-ui-polish.md`, setup 1 to 3). Never point the
   check at the running gateway or the real HOME.
2. Browser: Linux Chrome, and macOS Chrome or Safari with "Show scroll bars: Always" in System
   Settings > Appearance. Light and dark mode both, selected in the gateway's settings.
3. Seed a long code line and a wide Markdown table in one reply, or use a session that has
   them. `docs/manual-checks/seed-session.mjs` can seed sessions for the list.

## Before screenshots

Taken 2026-12-02 in Chrome on Linux, light mode, 900 px window wide. They are kept outside
the repo and are not copied here:

- code block in a reply: `/tmp/claude-chrome-screenshots-j6W02C/screenshot-1796222563743-0.png`
- sessions list: `/tmp/claude-chrome-screenshots-j6W02C/screenshot-1796222574903-1.png`

Before: the scrollbar sits flush on the box's bottom edge, with no space below it.

## Checks

### 1. Sessions list scrolls sideways (AC15)

Open the sessions list in a 900 px wide window, in light and dark mode.

Expected: the table scrolls sideways inside the card. Below the table's last row there is
about 4px of space above the scrollbar, and about 4px of the card's background below it. The
card's outer height is the same as before (the pager does not move).

Before (light, 900 px, 2026-12-02): bar flush on the card's bottom edge.
After light: ![after light](<!-- screenshot path -->)
After dark: ![after dark](<!-- screenshot path -->)
Seen: (to fill)

### 2. Reply with a long code line (AC15)

Open a session whose reply has a code block with a line wider than the card. Check in light
and dark mode.

Expected: the code block scrolls sideways. About 4px of space sits between the code and the
bar, and about 4px below the bar, still inside the block's background and rounded corners.
A short code block that fits shows no scrollbar and only about 8px of extra space at its
bottom.

Before (light, 900 px, 2026-12-02): bar flush on the block's bottom edge.
After light: ![after light](<!-- screenshot path -->)
After dark: ![after dark](<!-- screenshot path -->)
Seen: (to fill)

### 3. Wide Markdown table (AC15)

Open a reply with a Markdown table wider than the card. Check in light and dark mode.

Expected: the table scrolls sideways inside its wrapper, with the same space below the bar
as check 2. Nothing else in the reply moves.

After light: ![after light](<!-- screenshot path -->)
After dark: ![after dark](<!-- screenshot path -->)
Seen: (to fill)

### 4. Text that wraps does not change (regression)

Open a prompt or answer that wraps its text (no sideways scroll), and a `pre` in a session
view such as the call details. Check that these look as before: no sideways scrollbar, and no
new band where the text is.

Expected: the wrapped text looks as before. The call details' `.mb pre` and the `.diff`
boxes keep their look, since this item does not change their rules.

Seen: (to fill)

### 5. macOS with "always show scrollbars"

Repeat checks 1 to 3 in macOS Chrome and Safari with "Show scroll bars: Always".

Expected: the same space as on Linux, with the bar drawn on the card's bottom edge.

Seen: (to fill)
