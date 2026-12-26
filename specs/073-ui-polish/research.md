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

## Notes
- **Main, before any change** (49f72e3, 500 seeded sessions, headless Chrome, median of 10
  loads): first rows 143.5 ms, first story 97.5 ms. Layout shift: list 0, switching ranges 0,
  a session 0.0257, Files 0.0257: the page moves down when the top bar is built.
- **Pictures of main:** 52 states at three widths in four themes, 624 pictures, in
  `~/.cache/llmgw-073/before` (not in the repo).
