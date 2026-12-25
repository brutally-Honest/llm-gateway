# Research: 070 agents, files, tools

## Decisions
- **D1** (2026-12-25) — A session's turns are its typed prompts plus its `!` commands, and the two
  are counted apart (`prompts`, `user_commands`) — "true prompt counts" must not count a command.
- **D2** (2026-12-25) — Ownership is read from the stored request headers when a view is built; no
  agent column — the headers are already stored, and a column would need a rewrite of old rows.
- **D3** (2026-12-25) — Subagents get their own list in the view (`View.agents`, with runs and
  steps) in place of steps nested in the Agent call.
  Thesis: nesting keeps one tree and today's shape. Antithesis: a subagent now outlives its turn,
  is messaged from later turns and nests others, which one tree cannot hold. Synthesis: a list,
  with the Agent call pointing at its entry. Would flip if subagents could never run in the
  background.
- **D4** (2026-12-25) — The JSON export asks for the old grouping by a flag on the view's input,
  kept in one place and left out of every cache — version 1 has readers. The flag and the old
  rules go away with version 2 (roadmap).
- **D5** (2026-12-25) — The new documents use `format` and `version`, as the export's document
  does, and one error document for all six commands.
- **D6** (2026-12-25) — A run also starts when a message reaches a subagent that is still working,
  as the prompt's rule says "each time it is messaged"; running time is the union of the runs, so
  it is not counted twice.
- **D7** (2026-12-25) — Files are listed by absolute path. Two project folders with the same
  relative path are two files.
- **D8** (2026-12-25) — `--since 7d` counts days as the page's ranges do: from local midnight,
  today being the first — a command and the page then show the same numbers.
- **D9** (2026-12-25) — The slots answer nothing until built: a route is not mounted, a command's
  function is nil and falls through to today's handling, a page module returns no element.

## Notes
### Checked on the store copy (counts only, 2026-12-25)
- 125 sessions, 14,043 calls, all from one client. 4,973 calls carry the agent id header, in 18
  sessions; none carries a parent id or a request class yet.
- 44,121 hook events, 14,685 with an agent id, none with a type and no id.
- 3,757 file changes on 692 paths, all absolute and all under their root.
- The finish notice is seen both inside `<system-reminder>` and bare after "[SYSTEM NOTIFICATION -
  NOT USER INPUT]", and once in the same message as an `<agent-message>`. `<bash-input>` and
  `<bash-stdout>` with `<bash-stderr>` arrive as separate text blocks.

### Baseline: main at c05e4b7, store copy, median of 5 rounds
Fresh process each time, effects off, every listener on port 0. Each figure is one request over
loopback, body read whole.

| What | main |
|---|---|
| First open, 5 largest sessions (1655, 1086, 974, 754, 688 calls), no cache | 2117, 2004, 1521, 81, 882 ms |
| Same after a restart, disk cache filled | 72, 73, 56, 73, 954 ms |
| Sessions list, first request, no cache | 145 ms |
| Until every row of the first page has its facts, no cache | 9361 ms |
| Sessions list, repeated | 130 ms |
| `/api/today` for 30 days, first and repeated | 2663 and 96 ms |

### Files each lane owns
A lane edits only its own files, and reports a change it needs elsewhere.

- **Lane 0 (core):** `internal/clients/claudecode/` except `snippet.go`, `merge.go`, `install.go`;
  `internal/core/`; `internal/timeline/`; `internal/store/` except the reader files below;
  `internal/ui/` files not listed below, `view.go`, `stream.go`, `disk_cache.go`,
  `digest_cache.go`, `api_sessions.go`, `export.go`, `reads.go` among them; `web/app.js`;
  `cmd/gateway/run.go`, `cmd/gateway/read_cmd.go`.
- **Lane 1 (files):** `internal/store/reader_files.go`, `internal/ui/api_files.go`,
  `web/files-page.js`, `web/all-history.js`, `web/route.js`, `web/shell.js`, `cmd/gateway/files.go`, their tests, and the lane 1
  section of `style.css`.
- **Lane 2 (tools, costs):** `internal/store/reader_tools.go`, `internal/ui/api_tools.go`,
  `internal/ui/api_costs.go`, `internal/ui/api_today.go`, `web/tools-card.js`,
  `web/costs-card.js`, `web/sessions-page.js`, `cmd/gateway/tools.go`, `cmd/gateway/costs.go`,
  their tests, and the lane 2 section of `style.css`.
- **Lane 3 (session page):** `web/session-page.js`, `web/story.js`, `web/side-card.js`,
  `web/agents-view.js`, `web/user-command.js`, `web/tools-tab.js`, their tests, and the lane 3
  section of `style.css`.
- **Lane 4 (exports, session commands):** `internal/export/`, `cmd/gateway/sessions.go`,
  `cmd/gateway/turns.go`, `cmd/gateway/agents.go`, their tests.
- **Lane 5 (small tasks):** `internal/clients/claudecode/snippet.go`, `merge.go`, `install.go`,
  `internal/install/`, `docs/`, `CHANGELOG.md`, `README.md`, `AGENTS.md`, `test/`.
