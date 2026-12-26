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
- **D10** (2026-12-25) — The human's change to the parallel rule: at most 3 subagents run at once,
  reviewers and helpers included. A free slot goes first to a waiting review, then to the lane
  just reviewed, then to the next lane.
- **D11** (2026-12-25) — A text Claude Code wrote itself (a loaded tool, a skill, a continued
  session, a limit reset) starts no turn: only typed prompts and `!` commands do. Its call joins
  the open turn, or the calls before the first prompt.
- **D12** (2026-12-25) — Without a request class header, more side calls are known by their
  opening text: a subagent's progress label (two wordings), a compaction, a web search, the
  reading of a web page and a state summary. The JSON export does not use these rules, so
  version 1 stays as it is.
- **D13** (2026-12-25) — A prompt that failed and was sent again, in one message with the next
  one, is shown once. If only Claude Code's own text is left of the message, it is no turn.
- **D14** (2026-12-25) — A message whose end was cut off and cannot be read back counts as typed,
  as Claude Code puts the typed text last; the prompt then comes from the hook when there is one.
- **D15** (2026-12-25) — A linked subagent whose call gives no description is named by its type.
  A subagent that no call names by id gets an id made from its first call.
- **D16** (2026-12-25) — Subagents have a fourth state, `stopped`. Model time leaves side calls
  out, as a turn's does, while the number of calls counts them. The subagents' running time is
  the sum of each one's own, so parallel ones count twice there.
- **D17** (2026-12-25) — Run time comes from `duration_ms` when a hook reported it. Older rows use
  the gap between hooks and are marked approximate in the page, not in the JSON export.
- **D18** (2026-12-25) — After an uninstall with purge, the shared folders (`~/.config`, `~/.local`
  and the ones under them) may stay behind empty. They belong to the user, not to the gateway, so
  the container test fails on anything of the gateway's and only lists those.
- **D19** (2026-12-25) — Tool figures: an even number of times takes the mean of the middle two; a
  denied or still running call counts and has no time; a hook without a tool use id is no call.
  A session's figures are split by the agents its view names, so the Tools tab and the Agents
  view cannot disagree.
- **D20** (2026-12-25) — Range costs give a call to a subagent by its agent id header alone, since
  building every session's view would break the 300 ms limit. A subagent found by the older text
  rules counts as main there, and the card says so.
- **D21** (2026-12-25) — The two cards stand between the list and the ungrouped link. They are read
  again at most every 30 s while sessions run, and their column widths are fixed, so nothing moves.
- **D22** (2026-12-25) — The file list reads back 7 more days, to merge two sessions' records of one
  change that lie on both sides of the range's start. `/api/files/by` answers within about 4 s and
  names the ids still `pending`; the page asks again, and offers Retry after 10 empty answers.
  2026-12-25, correction: the list reads every earlier change of the files changed in the range,
  not only 7 days, so it folds them as the file's own history does.
- **D23** (2026-12-25) — `gateway files <path> --diffs` stops at 256 KiB a diff and 4 MiB in all, and
  marks what it cut (`diff_truncated`) and what is no longer stored (`diff_unavailable`).
- **D24** (2026-12-25) — On the session page the switch stands in place of the list's heading, which
  stays for screen readers. Below 760 px a second switch stands above the Story. Groups indent
  four levels and then say how deep they are. Main and subagents are one extra tile.
- **D25** (2026-12-25) — A `!` command that reached the agent with what was typed next has no end
  mark. Its row says "before this prompt" when a prompt came in the same message, else "not
  reported".
- **D26** (2026-12-25) — `gateway sessions` lists at most 500 rows, which is what the row cache holds,
  and builds them side by side. A session that cannot be read keeps its row, marked `pending`.
  One parser reads every range's start and refuses years the store's nanoseconds cannot hold.
- **D27** (2026-12-25) — The Markdown export gives no running time for the whole session: the main
  agent's time already covers waiting for its subagents.
- **D28** (2026-12-25) — The month's calls are read ahead 3 seconds after a start, not at once:
  reading them during the first requests made the first sessions list 157 → 242 ms, and 178 ms in
  small slices. A 30-day cost card asked within those 3 seconds reads them itself (313 ms).
  2026-12-25, addition: the read also waits while a session is being opened. The second largest
  session, opened at that moment, took 7% longer than on main (2018 → 2168 ms); now 2001 → 2010 ms.
- **D29** (2026-12-25) — In a thread that has calls with an agent id, a call without one is the main
  agent's, whatever its tool hooks say. A subagent that starts as a copy of the main conversation
  shares its thread, and guessing gave the main agent's later calls to it.
  2026-12-25, correction: a thread that begins with an Agent call's prompt is all the subagent's.
  Its calls without an id were captured before the client sent ids.
- **D30** (2026-12-25) — A report or message ends at the last closing tag that begins a line, as the
  client writes it, so typed text that names the tag keeps its beginning.
- **D31** (2026-12-25) — A finished subagent starts a new run with whatever reaches it next: the same
  words again, a report, or a message from a session the gateway does not know.
- **D32** (2026-12-25) — The Files page has no live rows. It is read again after a cleanup, and when
  its tab is seen again, and only the rows that changed are drawn, so an open change stays open.
- **D33** (2026-12-25) — What a failed call was sent is cut from the start of the next message, before
  that message is split, so commands and notices behind it are read too. It is not cut when a prompt
  hook holds the whole text: then the user went back and edited the prompt.
- **D34** (2026-12-25) — A session page whose texts could not all be read in the request's 5 seconds
  answers 504, which the page asks again after, and the build of a session at rest goes on in the
  background. Before, also on main, it was served as if whole, and each unread prompt was one more
  row with no text (corrects 030 D16 for a passed deadline only).

## Notes
### Checked on the store copy (counts only, 2026-12-25)
- 125 sessions, 14,043 calls, all from one client. 4,973 calls carry the agent id header, in 18
  sessions; none carries a parent id or a request class yet.
- 44,121 hook events, 14,685 with an agent id, none with a type and no id.
- 3,757 file changes on 692 paths, all absolute and all under their root.
- The finish notice is seen both inside `<system-reminder>` and bare after "[SYSTEM NOTIFICATION -
  NOT USER INPUT]", and once in the same message as an `<agent-message>`. `<bash-input>` and
  `<bash-stdout>` with `<bash-stderr>` arrive as separate text blocks.

### The new grouping on the store copy (2026-12-25)
Every one of the 125 sessions was built by main and by this branch.
- Main plus subagents equals the session total in all 125, for calls, tool calls, tokens and cost;
  the totals equal main's.
- The JSON export is byte-identical to main's in all 125.
- 158 subagents in 18 sessions, every one linked to its Agent call and named, none guessed.
- Rows with an empty title: 79 on main, none now.
- A wrong first count led to D12: 713 of 956 runs were progress labels in a wording the facts did
  not list.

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

### This branch against main, store copy (2026-12-25)
Main cannot open the migrated copy, so "main" here is c05e4b7 with only the store migration on
top. Rounds alternate between the two builds on one machine, nothing else running; medians.

| What | main | 070 | |
|---|---|---|---|
| Sessions list, first request | 157 ms | 153 ms | -3% |
| Every row of the first page ready, no cache | 9941 ms | 9726 ms | -2% |
| Sessions list, repeated | 134 ms | 130 ms | -3% |
| First open, largest session, no cache (6 rounds) | 2232 ms | 2305 ms | +3% |
| First open, 2nd to 5th largest | 2045, 1500, 79, 896 ms | 2016, 1489, 70, 906 ms | -1, -1, -11, +1% |

| New, for 30 days | first | repeated |
|---|---|---|
| Cost by model | 76 ms; 313 ms when asked in the first 3 seconds after a start | 77 ms |
| Tools | 64 ms | 63 ms |
| Files list | 17 ms | 17 ms |
| One file's history (42 changes), then who made each change | 2 ms, 185 ms | 2 ms, 24 ms |
| Tools tab, largest session | 78 ms | |

Measured again on the finished branch, each on a fresh process with no cache, alternating:

| What | rounds | main | 070 | |
|---|---|---|---|---|
| Sessions list, first request | 14 | 153 ms | 156 ms | +2% |
| Every row of the first page ready | 3 | 9768 ms | 10014 ms | +3% |
| Sessions list, repeated | 3 | 131 ms | 133 ms | +2% |
| First open, 3 largest sessions, one after another | 6 | 2184, 2001, 1474 ms | 2243, 2010, 1486 ms | +3, 0, +1% |
| First open, 4th and 5th largest, alone | 14 | 1628, 963 ms | 1626, 974 ms | 0, +1% |

| Command | time |
|---|---|
| `gateway files`, `tools`, `costs` | 0.02, 0.04, 0.30 s |
| `gateway sessions` (7 days), all 125 sessions | 4.7 s, 15.7 s |

- The largest session first opened 9% slower than on main: two patterns searched every message for
  a notice. They now run only over a text that has their fixed part, and the views, exports and
  rows of all 125 sessions stayed byte for byte the same.
- The cost card's first read took 525 ms. It now reads in spans of time side by side, and the
  gateway reads the month ahead 3 seconds after a start (D28).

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
- 2026-12-25: splitting a message made of many `!` blocks or notices took memory and time with the
  square of its size: 384 MB for 256 KB. A review test at 1 MB ran the machine out of memory. Each
  message is now scanned once (`TestReadMessage_MemoryGrowsWithTheText`).
- 2026-12-25: a stored tool result is JSON, so the line break before `agentId:` is the two characters
  `\n` and a word boundary never matches there. All 415 such results on the store copy are like
  that: until then only the finish notice and the prompt linked a subagent.
- 2026-12-25: not confirmed: whether Claude Code also sends a prompt again after Esc stops an answer
  while it is still thinking. If it does, the prompt shows once more at the start of the next turn.
