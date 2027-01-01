# Changelog

All notable changes to this project are recorded here.

The format follows [Keep a Changelog 1.1.0](https://keepachangelog.com/en/1.1.0/), and the
project follows [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [1.4.0] - 2027-01-01

**What you get**

- **A much smaller store.** The gateway no longer keeps a second copy of what a coding agent sends
  again with every call: not the request body, and not the list of earlier messages. On one made-up
  store with 4,001,094 message rows, the database file went from 2312 MiB to 371 MiB, 622,844 rows
  were left, and the upgrade took 45 to 54 seconds. How much you gain depends on your sessions.
- **You decide how long data is kept**, on the Settings page, with `gateway keep-days`, or when a new
  install asks. Nothing is deleted unless you pick a number.
- **A shorter "Needs a look".** Failed tool calls are no longer on it.

**Before you upgrade**

After this upgrade an older gateway cannot open your store: 1.4.0 changes it to schema 11.

1. **Close every `claude`** that runs through the gateway. While the store is upgraded the gateway is
   stopped: an open session gets no answer, and a new one is not recorded.
2. **Back it up.** [Back up the store](docs/capture.md#7-back-up-the-store) says how. To go back to
   1.3.0, put that copy in place of the store and install 1.3.0 again:
   `curl -fsSL https://raw.githubusercontent.com/brutally-Honest/llm-gateway/main/install.sh | sh -s -- 1.3.0`.
3. **Free some disk space**, for the copy and for the upgrade itself. Install works out what the
   upgrade needs, and with too little it says how much and changes nothing.

Then upgrade with the install line, or `gateway install`. It stops the gateway, upgrades the store,
shows how far it is, and starts the gateway again. With `--yes` it asks nothing.

### Added
- How long data is kept can be set without editing a file. A new install asks how many days to
  keep (Enter takes 30; `gateway install --keep-days N|forever` answers without asking).
- **Clean up** on the Settings page has a **Keep data** row: Forever, or a number of days, with
  Save. A number that would delete something shows what would go first. A saved number is used at
  once, with no restart.
- `gateway keep-days` shows the number, or sets it in the config file with the same preview and
  question. Its `--json` output and exit codes are those of the other commands.
- `gateway storage` shows what takes the disk space, and how far older calls are made smaller, with
  `--json`.

### Changed
- Request bodies are stored as a small difference to an earlier body of their session. Bodies stored
  before the upgrade are converted in the background, some time after the gateway starts.
  **Settings → Storage** and `gateway doctor` say how far that is.
- The messages that a call has in common with an earlier call of its session are stored once. Pages,
  exports and commands show what they showed before.
- The store of an older gateway is upgraded by `gateway install`, which then makes the database file
  smaller. Every call's message list is compared with what was stored before the old rows go; if one
  differs, nothing is changed. A gateway that you start in another way, or installed with
  `--no-service`, upgrades the store before it answers, which can take some minutes; its log says how
  far it is. `gateway prune` does not upgrade a store.
- If the file cannot be made smaller, for example on a full disk, the store is still upgraded and
  complete. The gateway tries again at each start, and `gateway doctor` says what it needs.
- A failed tool call and changes that cannot be tied to one tool call are no longer on "Needs a
  look", for the main agent and subagents. The turn still shows both, and the Tools tab the failed
  calls. A failed or blocked try on a secret file is still listed. **For scripts:** `needs_look`
  and `look_kinds` in `--json` output and JSON exports no longer hold the kinds `failed_tool` and
  `unpinned`, and the counts are lower by as much. Markdown exports are as before.
- When the config file ends right after the `keep_days` number, with no line ending, the number may
  be cut off, so it no longer starts a cleanup. If yours ends that way, end the line; `gateway
  keep-days` says so.
- The daily cleanup waits when the computer's clock jumps ahead while the gateway runs, because
  every session would look old.

### Fixed
- A reminder or agent tag with an attribute the gateway does not know, such as the id Claude Code
  adds to `<system-reminder>`, no longer splits one prompt into two turns, and a message from another
  session is titled as one.
- When a newer gateway wrote the store, the log and `gateway doctor` say so, with both schema
  numbers and what to do. They used to say only `cannot open store`. (1.3.0 does not have this yet:
  on a 1.4.0 store its log says `cannot open store`, and its read commands say `schema newer than
  gateway`.)
- A cleanup stopped at a shutdown no longer leaves its transaction open. The store's one connection
  could then record nothing more, so the calls still in the queue were lost.

## [1.3.0] - 2026-12-31

**After this upgrade an older gateway cannot open your store.** 1.3.0 changes the store to
schema 9 the first time it starts. An older gateway then does not start: its log says `cannot open
store`, and its read commands say `schema newer than gateway`. Make a copy first: [Back up the store](docs/capture.md#7-back-up-the-store). To go
back to an older version, put that copy in place of the store. Then upgrade, run
`gateway install`, and open a new terminal.

### Added
- Sessions in the Claude desktop app's **Code** tab can be recorded. Install asks once whether to
  do it (`gateway install --app-sessions` or `--no-app-sessions` answers without asking). It adds
  small hooks to your Claude settings file, and answers and token counts are read from the session
  files Claude Code writes. [Claude app sessions](docs/install.md#claude-app-sessions) says what is
  added and what is not recorded.
- `gateway app-hook`, the command those hooks run. It does nothing outside the app and never prints
  anything.
- On the Sessions page, an **All | Terminal | App** switch for the whole page, in the title row and
  in the address. It is shown when an app session exists. The read commands `sessions`, `tools`,
  `costs` and `time` take `--source terminal|app`.
- `gateway doctor` checks the app hooks and the Claude Code version of app sessions.
- [Tested versions](docs/clients/claude-desktop.md) of the desktop app and Claude Code, with the
  checks that were run on each.

### Changed
- Calls from the desktop app's Code tab are kept with their origin, `proxy` or `session_file`.
  Calls stored before 1.3.0 are all `proxy`.
- A call that a cleanup removed from an app session does not come back when its session file is
  read again.
- [What gets recorded](docs/what-gets-recorded.md#what-bypasses-the-gateway) no longer lists the
  desktop app as bypassing the gateway. It says what is still missing: its other chats, Cowork, SSH,
  WSL and cloud sessions, network connections, and sessions from before recording was turned on.

### Fixed
- A subagent's report that arrives in a reminder tag with an id (`<system-reminder id="…">`) is a step of
  the open turn, not a second turn that leaves the first one "interrupted".

## [1.2.0] - 2026-12-27

**After this upgrade an older gateway cannot open your store.** 1.2.0 changes the store to
schema 8 the first time it starts, and an older gateway then refuses it (`schema newer than
gateway`). Make a copy first: [Back up the store](docs/capture.md#7-back-up-the-store). To go
back to an older version, put that copy in place of the store. Then upgrade, run
`gateway install`, and open a new terminal.

### Added
- **Settings** and **Help** are pages now, `#/settings` and `#/help`. Help explains every word,
  mark and color, the cost, the keys and the commands, and `?` opens it from any page.
- Before the first session, the Sessions page says what to do next, with the command that starts
  the client to copy, whether the gateway is recording, and since when. It turns into the list
  by itself.
- In a session's **Files** tab each changed file shows whether it was created, modified or
  deleted, with its lines added and removed.
- [Main agent and subagents](docs/ui.md#subagents): a session that started subagents has a
  **Main agent | Subagents N** switch above its turns. **Subagents** lists each subagent with its
  name, state, type, models, runs, calls, failed calls, run, model and tool time, and cost. A
  subagent that is messaged again gets a new run. Calls, tool calls, tokens and cost of the main
  agent and the subagents add up to the session's totals. Run times do not add up, because
  agents run side by side. A subagent whose calls did not name it is marked "guessed".
- [Turns](docs/ui.md#turns): the turn list holds only what you typed, your `!` commands and
  messages from another session. A subagent's report is a line, "Read the report from …", in the
  turn that was open when it arrived. The prompt counts are true: prompts and `!` commands are counted apart, and a
  subagent's messages are not prompts.
- [`!` commands](docs/ui.md#-commands): each `!` command you ran has its own row, with its
  output, its errors and the reply the agent gave, if it gave one. Its exit code and its time
  read "not reported".
- [Files page](docs/ui.md#files-page): `#/files` lists the files changed in a range, with a
  search on the path. Each file has a history across sessions: every change with its session,
  turn, agent, tool, lines and diff. **All history** on a changed file in a session opens it.
- [Tools and cost](docs/ui.md#tools-and-cost-cards): the sessions page shows a Tools table (calls,
  failed calls, typical, longest and total run time) and a Cost by model table, split into main
  agent and subagents, for the range you pick. A session has a Tools tab. The tool that starts a
  subagent is called Subagent and has no time, and the heading says how many sessions had no
  hooks, so their tool calls are not counted.
- [Where the time went](docs/ui.md#range-and-totals): the sessions page shows how long your agent
  worked on your turns in the range, and how much of that a model call ran, a tool ran, or neither
  did. The first look at 30 days of a large store takes a while (80 seconds with 65,000 calls);
  after that it takes about a second.
- [Read commands](docs/reference.md#read-commands): `gateway files`, `gateway tools`,
  `gateway costs`, `gateway time`, `gateway sessions`, `gateway turns` and `gateway agents` print what
  the pages show. They only read, they work while the gateway runs or is stopped, and with `--json`
  each writes one document that starts with `format` and `version`.
- The [Markdown export](docs/ui.md#session-export) has a "Who did what" table, your `!` commands
  with their output, and a "Subagents" part with each one's runs.
- `gateway install` now also sets `CLAUDE_CODE_GATEWAY_HINT_HEADERS=1` in the gateway's own
  Claude settings file, so Claude Code says what kind of call each one is. `gateway doctor`
  reports it when it is missing.
- [More than one account](docs/clients/claude-code.md#more-than-one-account): each session is
  labelled with the Claude config folder it came from, under a name you can choose, and with a
  short label of the organisation billed. The sessions list shows it, and the session page and
  both export formats carry it. Pick an account on the sessions page, and the totals, the chart,
  both tables and the list are about that account. `gateway sessions`, `tools`, `costs` and `time`
  take `--account <name>`.
- [Back up the store](docs/capture.md#7-back-up-the-store): how to stop the gateway, wait until
  it has really exited (on macOS the stop command returns earlier), copy `capture.dir` and
  check the copy.
- [Secret alerts](docs/capture.md#secret-alerts): a session that touched a secret file, or has
  a key in a prompt or in tool output, says so first under "Needs a look", with what and
  where, never the value. A call that was blocked or failed is shown apart, as an attempt. The
  session view and the JSON export list them in `secrets` and `secret_attempts`.
  It is on by default, set under `capture.secret_alerts`, and stored data is not changed.
  Old sessions get their alerts in the background after the restart.
- [Network per session](docs/what-gets-recorded.md#several-sessions-at-once): with several
  `claude` sessions at once, each one's network connections are shown on its own page instead of
  under "Unassigned connections". Run `gateway install` and open a new terminal to get it; the
  old function keeps working as before, and `gateway doctor` says which one you have. Commands in
  Claude Code's sandbox and SOCKS connections are linked as before.

### Changed
- **The UI is redesigned.** Every page is built from the same parts and works the same way:
  - The top bar names its four pages, Sessions, Files, Help and Settings, and says "Live",
    "Reconnecting" or how far a cleanup is.
  - The sessions list has "Needs a look" as a column of its own, and the range's numbers in one
    strip above it. In a window of 1400 pixels or more, Cost by model and Tools stand to its right
    and end where it ends: nine whole sessions and both tables show in a 1512x860 window without
    scrolling the page. In a narrower window the two tables are below the list.
  - A session opens on its story: the overview is one strip, and "Needs a look" opens the list
    of what to check. Export has its place in the title row.
  - Every list ends with Previous and Next, or with "Show all N". Every dialog has one frame.
    What is empty, loading or failed says so in its place, with one thing to do.
  - Every time reads the same: 04:39 today, 25 Dec 18:20 this year, 25 Dec 2025 before.
- The pages use one word for one thing. Addresses, the API, the JSON and the commands keep
  their names:

  | Before | Now |
  |---|---|
  | exchange | model call |
  | Agents, sub-agent | Subagents, subagent |
  | main, main thread | main agent |
  | Hooks only, none captured | No model calls |
  | Ungrouped | Calls not tied to a session |
  | Unassigned connections | Connections not tied to a session |
  | Legend, keyboard shortcuts | Help |

- The number of sites for a whole range is no longer on the sessions page. Each session shows its
  own.
- Turn numbers of old sessions can differ from what 1.1.0 showed, because a subagent's report and
  the client's own notes are no longer turns. The totals do not change.
- The JSON export stays version 1, with the grouping it has always had. See
  [JSON format, version 1](docs/reference.md#json-format-version-1).
- Store schema 8 adds the run time each tool hook reports and an index for file changes. See
  [What is in the store](docs/capture.md#2-what-is-in-it).

### Fixed
- A session page that was open and running stopped updating when you had just opened a list inside
  a turn that was still going. It updates, and the focus stays where it was.
- Every action works with the keyboard alone: the focus is not lost when a running session
  updates, it goes back to its button when a dialog closes, and another page is read out by a
  screen reader and named in the browser's tab.
- A model call that failed is counted on its turn. Only failed tool calls were.
- A model call that never reached the provider, because it was down or could not be found, was
  left out of every count. It is counted as a call and as a failed one, in the list, the session,
  "Needs a look" and the commands, also for calls that are already stored.
- 7 and 30 days could stay empty on a large store: reading took longer than one request may, and
  what had been read was thrown away. The gateway now reads on in the background and keeps what it
  read, and the page waits for it. On a test store with 65,000 calls, 30 days failed after a
  restart and now takes 6 seconds.
- The sessions list named a session's models by name, so a session run on Sonnet could read
  "claude-haiku". The main agent's model comes first.
- A subagent started by another one is listed after it and says "Started by", with a link.
- Changing a filter, the search or the page of the sessions list keeps the old rows until the new
  ones are here. They went grey for a moment each time.
- The first prompt of a session could show twice, once as a turn seen only by hooks. It shows
  once.
- A very large session that took more than 5 seconds to read could open with some prompts as empty
  rows. The page now waits and asks again.
- Calls of Claude Opus 5.6 and Claude Sonnet 5.6 had no price, so they were left out of every
  cost. They are priced from 2026-12-21, the day both were released.
- A partial cost below one cent read "≥ < $0.01". It reads "< $0.01", and its hover still says that
  some calls have no price.
- In a wide window the sessions list wrote long values over the next column ("25 failed" over
  "790 commands"). Text now wraps inside its column at every width, a cut title, folder line or
  prompt in the turn list has its full text as a tooltip, and on a phone a turn's times are no
  longer cut off.
- With Claude Code's sandbox turned on in your own settings, its network filter refused all of
  the gateway's hooks, so file changes and network connections missed their session, and `claude -p`
  ended with `SessionEnd hook … failed: HTTP 403`. Run `gateway install` to get the fix: the
  settings file now allows the gateway's own address and port there. `gateway doctor` and
  `gateway install` also warn when your sandbox is on and the gateway's
  [`sandbox` setting](docs/install.md#check-user-sandbox) is off, because commands' network
  traffic is then blocked or not seen.
- The hand-made login service in [claude-code.md](docs/clients/claude-code.md) now passes
  `-token-file`. Without it the `claude` function always started plain Claude Code. Its stop
  limit, restart rule and log path now match what `gateway install` writes.
- After a cleanup, a page that was still loading could put a deleted session back into the
  gateway's memory, where it stayed until the next cleanup or a restart. No page showed it.
- Session pages no longer jump while they load: the tabs and the story used to show at the top
  and were pushed down by the overview. The first item under "Needs a look" of a running session
  no longer moves the page by 12 pixels either.
- Picking Today, 7 days or 30 days no longer moves the sessions page: the old numbers stay, under
  their own range's name, until the new ones are here, and the "runs not captured" line has a
  fixed place.
- A tab no longer stops loading after the page was left and opened again about ten times. The
  browser keeps such pages for its Back button, and each kept its live connection, until all six
  that a browser allows were taken. Versions up to 1.1.0 have this too.
- Any number of tabs can be open. A tab you cannot see closes its live connection after 3 seconds,
  and connects and refreshes in place when you see it again. Before, the seventh tab with a live
  page did not load.
- On macOS the arrow of the account list on the sessions page touched the list's right edge. The
  page now draws its own arrow, 12 pixels from the edge.
- In the Stark style, the dot of a running session in the sessions list is green, as in Lean. It
  was plain ink, so it did not look live.
- Every dialog closes on a click outside it, on Esc and on an ×. The details of a tool call, a
  file or a site ignored a click outside.
- Docs that still described the old health check of the `claude` function, a web UI that only
  reads, and prices in the config file.
- Every listen address can be set to port 0, "any free port". The second one used to be refused as
  "same as listen_addr", though each listener gets a port of its own.

### Removed
- Code, styles and tests nothing used, and the manual checks of finished features. The gateway
  behaves the same.

## [1.1.0] - 2026-12-21

**Before you upgrade, back up your `capture.dir` folder.** Follow
[Back up the store](docs/capture.md#7-back-up-the-store): it waits until the gateway has
really stopped and checks the copy. This version changes the store, and once 1.1.0 has
opened it, 1.0.x cannot open it (`schema newer than gateway`). The backup is the only way
back to 1.0.x with your data. Restart the gateway after upgrading.

### Added
- Export a session from its page. **Export** opens a dialog to choose Markdown or JSON, and
  to include the full file diffs (off by default). The file holds prompts, replies and tool
  output as sent, secrets included.
- Export from the sessions list: ticked rows (up to 20) export together as one file with
  **Export selected**; one ticked row gives the single-session file. The JSON for several sessions is
  `llm-gateway.sessions-export`, version 1.
- `gateway export` takes `-format markdown|json`, `-diffs` and up to 20 session ids. With one
  id and neither flag, the output is unchanged. It never reads stdin, so it never waits for
  input. With `--json` a failure is one JSON document on stdout (`llm-gateway.export-error`,
  version 1); a success writes the export as without it. See
  [capture.md](docs/capture.md#gateway-export-to-share-one-session).
- Session JSON export, format `llm-gateway.session-export`, version 1. See
  [reference.md](docs/reference.md#json-format-version-1).
- File diffs in an export come from the stored copies before and after each change. A copy
  that is missing, binary or too big is marked in the file. The diff text is capped at 4 MiB.
- Routes: `GET /api/sessions/{id}/export`, `GET /api/sessions/export`,
  `GET /api/effects/unassigned/groups`, and `GET /api/effects/unassigned` with `host`,
  `port` or `kind`.
- `gateway prune --older-than <N>d` deletes whole sessions, calls, hook events and effects
  older than N whole days. A session of any size goes: it is hidden first, so no page or
  export ever shows part of it, then deleted in small steps while capture goes on. It prints
  the plan and asks before it deletes; `--dry-run` only prints the plan, and `--yes` skips
  the question. Without a terminal it refuses at once, and never waits for input, unless
  you give `--yes` or `--dry-run`. Blob files are removed at once; the database file does
  not shrink, and its freed pages are reused. See [capture.md](docs/capture.md#6-cleanup).
- `gateway prune --json` writes exactly one JSON document on stdout, whatever happens: the
  plan of a dry run, the result, or the error with a `code` to match on
  (`llm-gateway.prune`, version 1). It never asks: a real run needs `--yes`, and without it
  the command refuses at once with `confirmation_required`. See
  [capture.md](docs/capture.md#gateway-prune---json).
- Every change the UI can make can also be made from the command line, with the same
  checks, by an agent with no terminal. [reference.md](docs/reference.md#every-ui-feature-and-its-command)
  lists each UI write and its command.
- A Storage section in Settings (the gear) shows disk use and deletes data older than N
  days. **Preview** turns Settings into a step with the answer, inside the same dialog:
  what would go, with **Back**, **Cancel** and **Delete**; or that nothing is older, or the
  error, with **Back**. **Back** keeps the days you typed. It works by keyboard, and nothing
  closes Settings while the Delete request is on its way. The cleanup runs in the
  background: Settings shows its progress, on every open page and after a reload, then
  what it deleted; open pages reload when it ends. The route is `POST /api/prune`, followed
  by `GET /api/prune/status` ([ADR 0028](docs/decisions/0028-one-write-route-for-cleanup.md)).
- While a cleanup runs, a small ring takes the live dot's place in the header, on every
  page, so the header never moves. Hovering it shows the progress, and screen readers hear
  it. It is a status, not a button: a click does nothing and keyboard focus skips it.
- `capture.keep_days` (env `GATEWAY_CAPTURE_KEEP_DAYS`) runs the same cleanup one minute after
  the gateway starts and every 24 hours after. It is off by default.

### Changed
- The header's **Legend** button is now a **?** icon named **Help** (label and tooltip),
  opening the same Legend dialog. **Export** and **Export selected** lost their "…".
- Every dialog (Help, Settings, Export, a call's details) closes the same ways: its Cancel
  or Close button, Escape, or a click outside it.
- Unassigned connections are grouped by host and port, showing the count, bytes up and down,
  and last seen. A group opens to its own connections.
- The client's own traffic, labelled "harness", is hidden by default on the sessions page and
  the unassigned page. A line says how many are hidden, with a button to show them.
- The unassigned count is the same on every page, and includes the hidden connections.
- The OpenTelemetry Go SDK and OTLP/HTTP trace exporter are updated to 1.48.0 (and
  prometheus/common to 0.74.0). With tracing on and the collector down, the exporter now
  retries a refused connection for up to 10 seconds per batch, so a short outage may be
  ridden out. The first `trace export failed` warning now comes 10 to 15 seconds after
  the first span instead of at the first export, and stopping the gateway waits up to
  2 seconds for queued spans, then logs `trace flush failed`. Requests are not slowed.
- The web UI's API is GET-only except `POST /api/prune` (ADR 0028). Before, nothing the UI
  served could change captured data.
- Store migration step 7 adds indexes and small tables for cleanup, and only changes the
  schema, so start-up stays fast. The calls stored before the upgrade are indexed in the
  background after start (about 3 minutes for 3,500 long calls, under 1% more disk). After
  this version opens a store, an older gateway refuses to open it (`schema newer than
  gateway`). Restart the gateway after upgrading: a cleanup refuses while a gateway from
  before the upgrade still writes to the store.
- The store checkpoints its WAL on a separate connection every 250 ms instead of inside a
  write, so a write no longer waits for a checkpoint (ADR 0029). It runs only while writes
  go on, and sleeps when the gateway is idle. Under heavy writing the WAL file can grow to
  64 MiB instead of about 4 MiB; once writes stop, it is emptied to 0 bytes.

### Security
- The exporter update includes the upstream fix for
  [GHSA-g3pw-h497-xqr9](https://github.com/open-telemetry/opentelemetry-go/security/advisories/GHSA-g3pw-h497-xqr9),
  which keeps credentials out of exporter diagnostics when an `OTEL_EXPORTER_OTLP_*`
  setting is malformed. The gateway did not leak these through its log: in 1.47 a
  malformed OTLP header or endpoint environment setting was reported only to OTel's
  internal logger, which the gateway discards.

## [1.0.1] - 2026-12-19

### Fixed
- `curl … | sh` no longer stops with "unbound variable" in a terminal on macOS.
- On Linux, `gateway` is on PATH in a new terminal after install, in zsh and in bash.
- Installing again, or upgrading, no longer drops `~/.local/bin` from PATH in new
  terminals.

## [1.0.0] - 2026-12-18

First release. It is an observability-first gateway for Claude Code on your own Linux or
macOS machine. Claude Code is the only built client and Anthropic Messages is the only built
protocol. Other clients and providers are designed for, not built. The gateway listens on
loopback only and has no login.

### Added

#### Capture
- Passes Claude Code's model calls through unchanged and stores a copy of each prompt and
  response, streamed replies included.
- Groups calls into sessions by the id the client sends, and into turns by the prompts you
  typed.
- Records tool calls and their results as they appear in the conversation.
- Stores copies as sent, so secrets in prompts and files are stored too. Auth headers and
  keys are not.
- If capture fails, the request still succeeds, and the loss is counted and shown.

#### Hooks
- Takes Claude Code's own hook events: each tool call, whether the permission check ran,
  each tool result, sub-agents, session start and stop.
- Shows whether a tool the model asked for actually ran, failed or was denied.
- Hooks never allow or block a tool, and they coexist with your own project hooks.
- `gateway install` sets the hooks up for you. `gateway hooks print` prints them for a
  manual install.

#### File and network effects
- Finds file changes at checkpoints and shows what a session changed, with diffs.
- Records files that Claude's own Read, Grep and Glob tools read.
- Records network connections made through the gateway's proxy: host, port, bytes, timing
  and outcome. HTTPS is never decrypted.
- Needs the optional sandbox for all Bash traffic to go through the proxy. Calls that skip
  the gateway, such as Claude Code's direct checks to `api.anthropic.com`, are missed.

#### Web UI
- A read-only page at <http://127.0.0.1:7199>: a sessions list, then a page per session
  with its turns, tool calls, file changes and network connections.
- A "needs a look" list of failed calls, and of effects that cannot be tied to a tool call.
- Live updates while a session runs, a banner when capture is degraded, light and dark
  themes, and a Legend for the labels.
- Claude Code's own calls (quota probe, title, away summary, prompt suggestion, and the
  auto-mode classifier that checks a tool call before it runs) are listed as side calls,
  never as turns or prompts, so a turn keeps its own answer. The title call is known in
  both its formats, and its answer names the session.
- A turn shows the prompt you typed whole. When the page shortens a long message, it
  shortens the reminders Claude Code added and says how much it left out.
- `gateway export <id>` writes one session as a Markdown file.

#### Tokens and cost
- Shows input, output and cache tokens for every call, per turn, per session and per day.
- Shows cost as API-equivalent: what the same calls would cost at Anthropic's published API
  prices. It is not your bill.
- A model with no known price is still captured. Its cost shows as unknown and totals are
  marked partial.
- Prices include `claude-sonnet-5`, the model of the auto-mode classifier.

#### Install, doctor and uninstall
- `gateway install` shows its plan and asks before it changes anything. `--dry-run` shows
  the diff and `--check` only prints the requirements.
- It sets up the config, Claude Code's settings file, a login service (systemd user unit or
  launchd agent) and a `claude` function that goes through the gateway only when the
  gateway answers.
- `install.sh` downloads a release and checks its signed `SHA256SUMS`. `make build &&
  ./bin/gateway install` builds from source.
- `gateway doctor` checks the dependencies and the live install. It reports `pass`, `warn`
  or `fail`, supports `--json`, and exits 1 on a failure.
- `docs/install.md` shows how to stop, start and restart the gateway, and what `claude`
  does while it is stopped. On macOS, doctor gives the command that fits the job's state.
- `gateway uninstall` puts back what install replaced. `--purge` also deletes the config
  folder and the default data folder.

#### Self-observability
- `GET /metrics` on the API and UI listeners: requests, upstream latency and errors,
  capture and store health, open connections and build info. Labels never hold a session,
  path, host or model.
- `/healthz`, `/api/health` and doctor report when capture has lost data.
- Optional OpenTelemetry traces of each proxied call, off by default.
- `make observability-up` starts Prometheus, Grafana and Jaeger on loopback.

### Notable changes for pre-release builds
For anyone who used a pre-release build:

- `gateway doctor --json` check names changed. "Shell (zsh or bash)" is now "Shell", and
  "AppArmor and bwrap" is now "AppArmor (bwrap)". The `id` and `level` values are unchanged.
- `gateway install` keeps keys you added to `claude-settings.json` and rewrites only the
  keys it owns. It writes the file with sorted keys, and says so once the first time it
  reorders yours. See [ADR 0026](docs/decisions/0026-install-owns-only-its-settings-keys.md).
- Versions print without a leading `v`: `gateway --version`, the startup log,
  `gateway_build_info{version}` on `/metrics` and the tracing `service.version`. A query
  that matches `version=~"v.*"` needs the new form.
- `gateway install` no longer restarts the service when nothing it reads has changed. See
  [ADR 0027](docs/decisions/0027-service-actions-follow-what-changed.md).
- Sessions captured in Claude Code's auto mode, or with its newer title call, are grouped
  again after the upgrade: the classifier calls and the newer title call become side
  calls, so such a session shows fewer turns and prompts and takes its generated title.

Every change is specified under [`specs/`](specs/), from 000 to 056.

[Unreleased]: https://github.com/brutally-Honest/llm-gateway/compare/v1.4.0...HEAD
[1.4.0]: https://github.com/brutally-Honest/llm-gateway/releases/tag/v1.4.0
[1.3.0]: https://github.com/brutally-Honest/llm-gateway/releases/tag/v1.3.0
[1.2.0]: https://github.com/brutally-Honest/llm-gateway/releases/tag/v1.2.0
[1.1.0]: https://github.com/brutally-Honest/llm-gateway/releases/tag/v1.1.0
[1.0.1]: https://github.com/brutally-Honest/llm-gateway/releases/tag/v1.0.1
[1.0.0]: https://github.com/brutally-Honest/llm-gateway/releases/tag/v1.0.0
