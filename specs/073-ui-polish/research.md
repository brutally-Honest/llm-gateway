# Research: 073-ui-polish

## Decisions
- **D1** (2026-12-26) — `design.md` is a copy of the approved design. The mockups stay out of the
  repo, as asked; where a picture and the text differ, the text wins.
- **D2** (2026-12-26) — Settings and Help are routes, `#/settings` and `#/help`. Before, they
  were dialogs with no address, so no old link breaks.
- **D3** (2026-12-26) — The model in a session's row stays the first one the server names, as on
  main. The right one, the main agent's, needs Go code (audit item 20, PR 074).

## Notes
- **Main, before any change** (49f72e3, 500 seeded sessions, headless Chrome, median of 10
  loads): first rows 143.5 ms, first story 97.5 ms. Layout shift: list 0, switching ranges 0,
  a session 0.0257, Files 0.0257: the page moves down when the top bar is built.
- **Pictures of main:** 52 states at three widths in four themes, 624 pictures, in
  `~/.cache/llmgw-073/before` (not in the repo).
