# The web UI

The UI changed in 1.2.0; this page is being updated.

The UI shows what the gateway has captured: your sessions, their turns, tool calls, file
and network effects, tokens and cost. It is read-only, with one exception: the Storage section
of Settings can delete old data (`POST /api/prune`, see [Storage and cleanup](#storage-and-cleanup) and
[ADR 0028](decisions/0028-one-write-route-for-cleanup.md)). For how it is built, see
[architecture.md](architecture.md).

## Open it

Open <http://127.0.0.1:7199> in a browser on the same machine. That is the default
`ui.listen_addr`. The address is loopback only, and the gateway refuses to start if you set
it to anything else (when the UI runs: with capture off the UI doesn't start, and the address
isn't checked). The UI accepts only GET requests, except `POST /api/prune` for cleanup by
age (ADR 0028). So the only thing it can change in what was captured is old data you delete
on purpose. It needs capture on (`capture.enabled`) and `ui.enabled` (on by default).

It serves as soon as the gateway starts. Right after an install or an upgrade the view
cache is empty, so details fill in over a few seconds
([architecture.md](architecture.md#the-view-cache)).

## The header

- The logo links to the Sessions page.
- A trail of links shows where you are.
- A small dot shows the live connection (see [Live updates](#live-updates)). While a
  cleanup runs, a small ring takes its place (see [Storage and cleanup](#storage-and-cleanup)).
- The **?** button, named **Help**, opens the Legend (see
  [Labels and the Legend](#labels-and-the-legend)).
- The gear button opens **Settings**: the theme and style (see [Themes](#themes)) and
  Storage (see [Storage and cleanup](#storage-and-cleanup)).
- The `?` key opens **Keyboard shortcuts** on the Sessions page, the ungrouped list and the exchange page. The session page and call details have no shortcut list, so `?` does nothing there.
- A red banner appears when the gateway reports a capture problem (see
  [Capture-health banner](#capture-health-banner)).

## Sessions page

The page title is "Sessions" with the range's name beside it ("today", "last 7 days" or
"last 30 days"). Tiles under the title are the totals for that range: sessions, model calls,
files changed, sites, input, output and API-equivalent cost. Two tiles carry a small chart:
one bar per hour for Today, one per day for the longer ranges.

A picker beside the title chooses the range: **Today**, **7 days** or **30 days**. A range
starts at local midnight in the browser: today, 6 days ago, or 29 days ago, so 7 days is the
sum of those 7 local days, today included. The pick is kept in the browser's storage like the
theme, so a reload keeps it. While a range you pick loads, the page stays as it is: the old
numbers, under the name of their own range, and the rows. Then the numbers and the name change
in one step, and nothing moves. A page opened on a stored range shows "…" until its first
numbers are here. A model with no price is left out of the cost
and named in its hover; the cost reads "—" when nothing was priced, and is never an error.

The browser asks `GET /api/today?since=<RFC 3339>`. A range over two days adds
`bucket=day`, and the answer carries a `daily` series (`start`, `starts`, `calls`,
`sessions`, `peak_calls`, `peak_sessions`) in place of `hourly`, one entry per local day
of the gateway process's time zone. Each day starts at local midnight, so a day across a
daylight-saving change is 23 or 25 hours long. At most 366 days are returned.

If you ran `claude` while the gateway was down, a line under the tiles says so: "2 runs not
captured: the gateway was down". The line has its own place, empty or not. It counts only runs inside the picked range. The browser reads
the count from `GET /api/uncaptured?since=<RFC 3339>`, which answers
`{"known": true, "count": 2}`. If you installed before this feature, or started the gateway by
hand, the gateway doesn't know where the record is. It then answers `"known": false` and the
page shows no line, rather than a 0 it can't back up. See
[Check: uncaptured](install.md#check-uncaptured) for where the record lives.

### The list

One row per session, newest activity first. The columns are:

| Column | What it shows |
|---|---|
| (status icon) | `●` active, `✗` failed, `◇` hooks only. An ordinary ended session shows none. |
| **Last active** | When the session last did something. Hover for its start. |
| **Session** | The title (the first real prompt), the folder, account and model, and, when there are any, the kinds of thing that need a look: "~/shop-api · account ~/.claude · claude-sonnet-5". Hover the line for the full folder and the organisation label. A session with no known account says "account unknown". Hover a line that is cut for all of it. |
| **Work** | Prompts you typed, `!` commands you ran, model calls, tool calls and subagents (`3 subagents`, when there are any). Prompts and `!` commands are counted apart, and a subagent's messages are not prompts. |
| **Changes** | Files changed, commands and sites. |
| **Time** | How long the session took. |
| **Tokens** | Input, output, cache write and cache read, with a bar, and the API-equivalent cost on a second line. |

The table header stays in view while the list scrolls. Click a row to open the session. The
keys are the up and down arrows to select, Enter to open, and `/` to jump to the filter.

**Paging.** The server pages the list, 50 rows at a time. The pager under the table has
**‹ Previous** and **Next ›**, and reads "Page N of M". The page, the filter, the account and
the search are in the URL, so a link or a reload comes back to the same view.

**Rows appear first, details fill in after.** The list shows each session at once with its
time, folder and status. The title, work, changes, time and tokens show as grey bars, and
the title reads "Details loading", until they are built. Then they fill in without the rows
changing height. If a filter, account or search is on, a line under the pager says how many
sessions are "still being checked". If the details do not arrive, it says "Details are not available
yet" and offers **Retry**.

### Filter and search

The segmented control **Show** has four choices:

- **All**
- **Needs a look**: sessions with at least one item on their "Needs a look" list.
- **Active**: sessions that are running now.
- **Hooks only**: sessions known only from hook events, with no model calls captured.

The box **Filter sessions** searches the client, session key, id, folder, title and model
names. It is case-insensitive and keeps the first 200 bytes you type. Esc clears it. The
server does the filtering and searching.

The **Account** list shows "All accounts" or the sessions of one account. It combines with
**Show** and the search, and picking one goes back to page 1. The rows on screen stay until the
picked account's rows are read, then all change at once. It offers the accounts named in
`ui.accounts` and those of the sessions read since the gateway started, with "unknown" last.
What an account is and how to name one:
[claude-code.md](clients/claude-code.md#more-than-one-account).

The API behind it: `GET /api/sessions` takes `account`, which is a label, or the account's
folder (whole or from `~`). A value that matches nothing gives an empty list. Like `kind` and
`q`, it cannot be combined with `offset`. The answer's `accounts` holds the labels the list
offers. Each item's `list.account`, and `overview.account` in a session's view, hold `label`,
`name`, `folder`, `folder_full` and `orgs`.

If nothing matches, the list says `No sessions match the filter "Needs a look" and the
search "..." and the account "..."` (it names whichever applies) and shows a **Clear** button
that resets them all.
With no sessions at all the page says "No sessions captured yet." and guides the first run:
three steps (open a new terminal, run your LLM client after `gateway install` points it here, reload this page), a live line from
`/api/health` ("Gateway up since 14:02 · capture ok", or "capture degraded: N lost since
start"), and "Still empty? Run `gateway doctor` in a terminal." If calls were seen but none
belongs to a session, the line says so. If the health check cannot be read, the steps stay
and the line says that. This differs from the "No sessions match" state above, which keeps
its Clear button.

### Labels and the Legend

Hover **hooks only** (the list's status mark and filter, and a turn's label in the session
page's turn list), **Seen by hooks only**, the `? unmatched` and `– no hooks` chips and
**Unassigned connections** for a one-line explanation. The **?** button in the header (named
**Help**, beside the gear) opens the Legend, a dialog that lists the same labels with the
same words, on every page. The wording lives in one map, `internal/ui/web/terms.js`, used by both.

### Tools and cost cards

Under the rows, two cards show the picked range: **Today**, **7 days** or **30 days**. They load
after the rows, so the rows do not wait for them, and each keeps its place while it loads.

- **Tools** lists each tool's calls, failed calls, and its typical (median), longest and total
  run time. A `≈` marks a time measured between two hooks. The Agent tool has no time, since a
  subagent's work is not tool time. A hook that arrives twice is counted once. A line under the
  table says how many sessions had no hooks, so their tool calls are not counted. The source is
  `GET /api/tools?since=`.
- **Cost by model** lists each model's calls and cost, split into main agent and subagents. A
  subagent call with no agent id counts as main agent. A model with no price is left out of the
  amounts, and the card names it. The source is `GET /api/costs?since=`.

### Below the list

- **Ungrouped.** A link, such as "3 ungrouped exchanges", opens calls that carry no session
  id. See [what-gets-recorded.md](what-gets-recorded.md#what-is-recorded).
- **Unassigned connections (N).** Network connections through the gateway's proxy that could
  not be linked to one session. N counts every one of them, the client's own traffic
  included. The rule for linking is in
  [what-gets-recorded.md](what-gets-recorded.md#several-sessions-at-once).

  The connections are grouped by host and port. Each group shows its connection count,
  bytes up and down, and last seen. Groups are sorted with the most useful first: a group
  with a connection that is not the client's own traffic comes before groups with only that
  kind of traffic, then the newest last seen, then the most connections, then host and port.
  When harness groups are shown, all groups are sorted by last seen, then by count, so each
  shown harness group takes its place among the others. The section lists the first 10
  visible groups. A link, "All N unassigned connections", opens the full page.

- **Harness traffic.** "Harness" marks the client's own traffic, labelled when the page is
  read, from the client profile's attribution rules. The label is never stored (see
  [capture.md](capture.md#unassigned-connections)). Harness connections are hidden by default,
  on the sessions page and on the full page. A line says "9000 connections from claude-code's
  own traffic hidden", with **Show them**; the line then reads **Hide them**. The choice is
  shared by both pages and kept in memory only, so a reload hides them again. When nothing is
  hidden, the line is not shown.

- **Full page.** On the unassigned page (`#/effects/unassigned`), each group is a button that
  opens its own connections, 200 at a time, with **Show more**. Keyboard use works the same
  way. The unassigned file effects are still listed below the groups, as before.

- **Unassigned API.** `GET /api/effects/unassigned/groups` returns `connections`, `harness`,
  `files` and `groups`. Each group has `host`, `port`, `count`, `up`, `down`, `last`,
  `harness` and, for harness groups, `client`. `GET /api/effects/unassigned?host=H&port=P`
  returns one group's connections, paged with `after` and `limit`; `port` is 0 to 65535.
  `?kind=file` returns only the file effects. A bad mix of these parameters gets 400. With no
  new parameter, the answer is as before. The groups answer is kept until a new unassigned
  effect is stored.

## Storage and cleanup

Open **Settings** (the gear in the header). Its **Storage** section shows how much disk the
capture uses: the database, its WAL file, the blob files, and the free space inside the
database. Its lines keep their space whatever they say, so nothing in the dialog moves when
they load or change.

To delete old data:

1. Type a number of days in **Delete data older than [N] days**.
2. Click **Preview** (or press Enter in the box). While the gateway counts, the Storage line
   says "Looking…" and **Preview** waits. Then the Settings dialog swaps its content to a
   step with the answer. No second dialog opens, and the dialog keeps its size:
   - **Delete data older than N days?**: what would go (sessions, calls, roughly how much
     space comes back to the disk), the cutoff and the warning, with **Back**, **Cancel**
     and **Delete**;
   - or **Nothing is older than N days**, with only **Back**;
   - or what went wrong (a number that is not 1 to 36,500, a preview that failed), with only
     **Back**.
3. **Back** has the focus, so Enter does nothing harmful at first. **Back** returns to the
   main Settings view with your number of days kept. **Cancel** closes Settings, as every
   [way out](#dialogs) does. To delete, press Tab to **Delete**, then Enter.

If the gateway refuses the deletion (the preview expired or was used, a cleanup is already
running), the step stays and says why in the warning's place; **Delete** stays disabled.
Nothing in the step moves. While the Delete request is on its way, nothing closes the
dialog: **Back**, **Cancel** and every [way out](#dialogs) wait.

The cleanup then runs in the gateway, in the background: on a large store it can take
several minutes. Settings returns to its main view at once, and the Storage section shows how
far it has got ("deleting sessions, 3 of 33 sessions done") until it ends, then what it
deleted. While it
runs, **Preview** and **Delete** wait. Closing the tab does not stop it. A reload, or the
same page in another tab, shows the running cleanup too, and so does a cleanup that
`capture.keep_days` started. The result stays until the next preview.

While a cleanup runs, on every page, a small ring takes the place of the live dot in the
header. It fills as sessions are deleted (before that, a quarter of it turns), and its
tooltip says where the cleanup is; screen readers hear the same through a live status. It
is a status, not a button: a click does nothing and keyboard focus skips it.
When the cleanup ends, the dot is back. The ring is drawn over the dot's own place, so the
header keeps the spacing it had before cleanup existed, and nothing moves when the ring
appears or goes. The page reads the cleanup's status every 5 seconds while none runs (every second
while one does), so a scheduled run shows within about 5 seconds.

With nothing old, the step says **Nothing is older than N days** and offers no
**Delete**. Content that normal use leaves for the cleanup to check (file tracking
replacing its copies) is not offered on its own; the next cleanup checks it. Only a cleanup
that stopped before its end is named, and **Delete** finishes it.

When a cleanup finishes, every open page reloads its data. The gateway tells the pages with
a `pruned` event on the live stream, so nothing you have open keeps showing deleted sessions.

The rules are the same as on the command line: a session goes whole or not at all, by its
last activity, and the space in the database is reused rather than given back. See
[capture.md](capture.md#6-cleanup). There is no way to delete one session here.

The button sends one request, `POST /api/prune`. It is the only route in the UI that changes
data. It works only from the UI's own address, with a JSON body and a one-time token from
the preview. The token expires after 10 minutes. When every check passes, it starts the
cleanup and answers `202 Accepted` at once; `GET /api/prune/status` then reports `idle`,
`running` (phase, sessions done and total, start time), `done` (the result) or `failed`
(why). One cleanup runs at a time; a second gets `409`. Stopping the gateway stops a
cleanup between two transactions, and the next one finishes it. Every other route stays
GET-only.
Any program on this machine can call this route too, as it can read the rest of the UI.
The reasons are in [ADR 0028](decisions/0028-one-write-route-for-cleanup.md).

### Every UI feature and its command

Every feature the UI shows or changes has a command with `--json`, and the rule is in
[ADR 0028](decisions/0028-one-write-route-for-cleanup.md). This table lists each one. A new
feature is added here with its command.

| What the UI shows or changes | Where in the UI | Command |
|---|---|---|
| Delete data older than N days | Settings → Storage → **Preview**, **Delete** (`POST /api/prune`) | `gateway prune --older-than <N>d --dry-run --json` to see the plan, `gateway prune --older-than <N>d --yes --json` to delete. Schema and exit codes: [capture.md](capture.md#gateway-prune---json) |
| The sessions list | Sessions page | `gateway sessions [--since 7d] [--limit N] --json` |
| Tool stats, for a range or one session | Sessions page: **Tools** card. Session page: **Tools** tab | `gateway tools [--since 7d \| --session <id>] --json` |
| Cost by model | Sessions page: **Cost by model** card | `gateway costs [--since 30d] --json` |
| Changed files, and one file's history | **Files** page (`#/files`), **All history** | `gateway files [--since 30d] [--match text] --json`, `gateway files <path> [--diffs] --json` |
| A session's turns | Session page: the turn list | `gateway turns <session-id> --json` |
| Who did what in a session | Session page: the **Agents** view | `gateway agents <session-id> --json` |

The read commands and their options are in [Read commands](#read-commands).

The page's **Export** changes nothing, but its command follows the same rule:
`gateway export --json …` reports a failure as JSON and never reads stdin
([capture.md](capture.md#gateway-export-to-share-one-session)).

## Session page

A session page has three parts: the turns on the left, an overview on top, and tabs below.
For a session that does not exist, the page says **Session not found** with a link back to
the sessions list.

Nothing on the page moves while it loads. A card shaped like the overview holds its place, and
the tabs and the story show together with the real one. When the answer comes within 0.2
seconds, the card is not drawn at all.

### Turns

The **Turns** rail on the left lists each prompt as a turn, with its number, a title, its
duration, how many files it changed and an end marker. A turn started by a background task
is labelled "background task". Press `j` and `k` to step through the turns.

The list holds what you typed and your `!` commands, and nothing else. A turn starts with a
prompt you typed or a `!` command you ran. A `!` command has its own row, marked `!`. A message
from another session keeps its own row. A subagent's report or message is not a turn: it is a
step, "Read the report from <name>" or "Read a message from <name>", in the turn that was open
when it arrived. Text you type after a report starts a new turn. The list's head counts prompts
and `!` commands apart.

**Main agent | Agents.** When a session has subagents, a switch above the list offers **Main
agent** and **Agents N**, where N is the number of subagents. Main agent shows the turns and the
Story. Agents shows one row per subagent in place of the turns, with its state mark and run time,
and a nested subagent is indented. With no subagents there is no switch.

**Turn titles.** The title is the prompt with the wrappers Claude Code adds taken off, and
whitespace collapsed. The full prompt is still in the story. When the prompt is text that
Claude Code added by itself, the title starts with "(system)" and says what it is. The
rule is `PromptTitle` in `internal/clients/claudecode/rules.go`. The titles are:

- `(system) background task` (or the task's own summary line, when it has one)
- `(system) tool loaded`
- `(system) message from another session`
- `(system) skill NAME`, or `(system) skill`
- `(system) compaction request`
- `(system) continued after compaction`
- `(system) web page content`
- `(system) CLAUDE.md context`
- `(system) usage limit reset`
- `(system) slash command` and `(system) local command`, for a command wrapper with no
  readable name. A typed slash command with a name is a real prompt and its title is
  `/name args`.

When real text follows such a block, the real text becomes the title. The session's own title
skips these and takes the first real prompt. A message that holds nothing but such a block starts
no turn; only the JSON export, which keeps the old grouping, still has turns titled this way.

### Overview

At the top of the page:

- The status ("active" shows a pill), then the facts as plain text, each with a quiet label:
  the time span, the folder, the account, each organisation, the models (when there are
  several) and the client. They are not buttons; hover one for its full folder. The account
  reads "Account work · ~/.claude-work" (the name, then its folder), "Account ~/.claude" when
  the folder has no name, or "Account unknown". An organisation reads "Org 3fa2c1".
  See [More than one account](clients/claude-code.md#more-than-one-account).
- **Time**, split into model, tools, waiting and between turns. While a turn runs, Time
  and the turn's own clock tick once a second, even when nothing new has been stored.
- **Agents**, when the session has subagents: their number, then one line each for the main agent
  and for the subagents, with run time and cost. Hover for the calls. Click it to open the Agents
  view.
- **Context**, the tokens in the last call. Click it to open the Context tab.
- **Needs a look**: items worth a second look, each a button that takes you to the place. Up
  to 8 are shown, then "and N more". The kinds are listed in
  [what-gets-recorded.md](what-gets-recorded.md#what-is-recorded). While the session is
  active, the box is always shown ("Nothing so far" when empty), and while a turn runs its
  list stays as it was and changes when the turn ends, so it never moves the story. Secrets
  come first: the item says what was touched and where, never the value. A call on a secret
  file that was blocked or failed is an item of its own, "Tried to read .env (blocked)"
  ([Secret alerts](capture.md#secret-alerts)).
- **API-equivalent cost**. This is what the tokens would cost at the provider's published
  prices, not what you were charged. A partial total reads "≥ $N", or "< $0.01" below one cent,
  and its hover says what was left out. A model with no price is left out, and the cost is never
  an error.
- A **side calls** disclosure: the client's own calls, never a turn and never an error.

### Tabs

**Story**, **Files**, **Commands**, **Sites**, **Tools** and **Context**.

- **Story** is the turns as chapters: the prompt, the model's steps with their tool calls,
  and the answer. Each tool call shows a chip: `✓ ok`, `✗ failed`, `… pending`, `⊘ not run`,
  `? unmatched` or `– no hooks`
  ([claude-code-hooks.md](clients/claude-code-hooks.md#4-match-states)). File changes show
  `Diff` or `View`. Prompts and answers can be shown as **Preview** or **Raw**; the choice is
  kept in the browser. A long prompt, answer or output scrolls inside its box, and the box's
  bottom edge fades out to show there is more. The text you typed is always shown whole; the
  reminders a client adds before it (`+N reminders`) are shortened instead when a message is
  long, and the page says how much it left out. If a stored request holds no typed text,
  the prompt comes from the client's prompt hook, and the page says so. Either way the stored
  request is complete: a call's details show all of it. A subagent that a call started is one
  line on that call: its name, model, calls, run time and cost. The name opens its group in the
  Agents view, where its own steps are.
- **Files** has **Changed**, **Read** and **Searched**, and switches between **By file** and
  **By turn**. Changes show added and removed lines and open a diff. Each changed file has
  **All history**, which opens the file's history on the [Files page](#files-page).
- **Commands** lists the shell commands, with the longest one. **You ran** lists your `!`
  commands, each with its turn. The agent's own commands are under **The agent ran**.
- **Tools** lists each tool's calls, failed calls, and typical, longest and total run time in this
  session, then the same split by agent when there are subagents. A `≈` marks a time measured
  between two hooks. Run times need the hooks: without them the tab says so.
- **Sites** lists hosts that were contacted, with a link to the unassigned connections.
- **Context** shows tokens at the end of each turn, and the token counts: input, output,
  **cache write** and cache read.

Click a call number such as `#3` to open its details: what the model saw, and the response.
The URL changes, so you can share the link.

### Subagents

The **Agents** view is the other side of the switch. Each subagent has a group, in the order its
first call came in, with a parent before its children. A subagent that another subagent started is
nested under that parent's group, up to four levels deep; a deeper one says how deep it is. A group
shows:

- **Its name**: the description of the Agent call that started it. A subagent whose call gives
  no description is named by its type. A subagent with no name at all is named "Subagent" and the
  first four characters of its id, and it is still counted.
- **Its state**: running, done, failed or stopped, with its type and models.
- **A guessed mark**, when its calls did not name their agent. The gateway took them for a
  subagent from what they sent. The mark says so on hover.
- **Its totals**: calls, tool calls, failed calls, run time, model time, tool time and cost.
- **Started in turn N**: a link to the turn it started in. A subagent whose calls end after
  that turn stays with that turn.
- **Its runs.** Run 1 is its task. A new run begins each time it is messaged or resumed. Idle
  time between runs is not counted. Each run lists its steps, as the Story does, and the tool
  calls that only hooks saw.
- **A bar track** on the session's clock, one bar per run. Subagents that ran together show
  bars in the same place, nested ones too: only the words are indented.

The main agent and the subagents add up to the session for calls, tool calls, tokens and cost.
Running time does not add up: subagents run beside each other and beside the main agent.

### `!` commands

A `!` command you ran has its own turn, marked `!` in the list and "! your command" in the turn's
header. The turn shows:

- the command, with a copy button;
- **Output**, and **Errors** when there were any. Output longer than the page shows says how
  many bytes are left out. The stored request is complete;
- **The reply**, when the agent answered it. A command with no reply shows its output and
  no answer;
- the facts "Exit code: not reported" and "Time: not reported". When the command reached the
  agent together with what you typed next, a third fact says so, and its row in the list says
  "before this prompt".

With no reply the turn header says "time not reported"; with one it shows the reply's own time. Several commands and a prompt in one message show one
row per command, then the prompt's turn.

### Content that is not there

If a stored body is missing or cannot be read, that one block shows `[content unavailable]`.
The call is kept, and the rest of the page works. The cause and the fix are in
[observability.md](observability.md#capture-health).

### Session export

The **Export** button under the session title opens a dialog. Choose the format:

- **Markdown** (the default): the session as a Markdown document. It has a **Who did what**
  table, the main agent and each subagent; your `!` commands, with their output and reply; and a
  **Subagents** part with each subagent's runs.
- **JSON**: the same session as structured data, in the format described below. It stays
  version 1, with the grouping it has always had: a subagent's steps stay inside its Agent call.
  Version 2 is on the [roadmap](roadmap.md).

**Include full file diffs** is off by default. Turn it on to add the file diffs. Before the
download, the dialog shows this warning: "The file holds prompts, replies and tool output as
sent, secrets included. Nothing is redacted." Read it first. The same is in
[capture.md](capture.md#3-what-is-redacted-and-what-isnt). **Download** is a plain download
link. **Cancel** closes the dialog, as every [way out](#dialogs) does.

The download comes from `GET /api/sessions/{id}/export?format=markdown|json&diffs=0|1`. Both
parameters are optional; the defaults are `markdown` and `0`. The answer is an attachment:
`Content-Disposition: attachment; filename="session-<client>-<key>-<8 hex>.md"` (or `.json`).
The name holds only letters, digits, `_` and `-`, and is at most 100 bytes. The type is
`text/markdown; charset=utf-8` or `application/json; charset=utf-8`. The answer also sends
`X-Content-Type-Options: nosniff` and `Cache-Control: no-store`. A bad `format` or `diffs`
gets 400, even for an unknown session. An unknown session gets 404. Like the rest of the UI
API, the route accepts GET only.

Both formats carry the account: Markdown has an **Account** row in its overview, and JSON has
`session.overview.account`.

The command line gives the same bytes for the same session and options (see
[capture.md](capture.md#gateway-export-to-share-one-session)). The page and the command share
one rendering path.

**From the sessions list.** A checkbox at the start of each row, and one in the header for
every row on the page, picks sessions. A bar above the list says how many are picked, with
**Export selected** and **Clear**. While nothing is picked the bar is invisible but keeps its
space on the filter row, so ticking a row never moves the list. In a very narrow window the bar
stands at the bottom edge instead, while something is picked. **Export selected** opens the same dialog: one
picked session gives that session's own file, several give one combined file. The pick stays
while you page, filter, or the list updates live, until you clear it. One file holds at most
20 sessions: past 20 the export is off and the bar says so.

Several sessions come from `GET /api/sessions/export?id=<id>&id=<id>…&format=…&diffs=…`, one
`id` per session, in the order given; a repeated id counts once. The answer is one file named
`sessions-<count>-<8 hex>.md` (or `.json`), with the same headers as above. No `id`, more than
20, or a bad option gets 400; an unknown session gets 404 that says which one by place
("session 2 of the export not found"). In Markdown the warning comes once, then each session
as its own export would read after the warning, under a rule and a "Session N of M" line. The
sessions share one diff limit, so a session late in the file may list its changes with the
`limit` status. An export runs for at most 30 seconds.

The JSON for several sessions is `llm-gateway.sessions-export`, version `1`: `format`,
`version`, `warning`, `incomplete` (true when any session is), and `sessions`, a list of
objects with `session_id`, `incomplete`, `session` and `diffs` as described below.

#### JSON format, version 1

The format name is `llm-gateway.session-export`, and `version` is `1`. The file is indented
with two spaces and ends with a newline. Its top-level fields, in order:

- `format`: the format name above.
- `version`: `1`. It changes only when a field is removed or changes its meaning. Adding a
  field does not change it.
- `warning`: the warning above, as plain text.
- `incomplete`: `true` when some stored content could not be read.
- `session_id`: the session's id.
- `session`: the session view, exactly as `GET /api/sessions/{id}/view` serves it, except
  `files.unwatched`. That list comes from the running gateway, so the export leaves it empty.
  It holds [`secrets` and `secret_attempts`](#secrets-in-the-session-view).
- `diffs`: `null` when diffs were not asked for. Otherwise an object with `limit_bytes`
  (4194304, which is 4 MiB), `limit_hit` and `items`.

Each entry in `items` has `effect_id`, `path`, `change`, `at`, `status`, `note`, `diff` and
`truncated`. Every file change has an entry. None is skipped.

#### Secrets in the session view

`secrets` is a list in the session view, so it is in `GET /api/sessions/{id}/view` and, as
`session.secrets`, in the JSON export. It holds every secret the session touched, also those
past the eight items the page shows, ordered by time. It is empty when there is none or the
alerts are off. What counts is in [capture.md](capture.md#secret-alerts). No field ever holds
a value. A field marked "optional" is left out when it has nothing to say.

`secret_attempts`, next to it, holds the tool calls that named a secret file and did not go
through, with the same fields and an `outcome`. None of them is in `secrets`.

| Field | What it holds |
|---|---|
| `kind` | `file` (a secret file was read, searched, written or named) or `value` (a text holds a value in a known key format). |
| `what` | The touch in words: "Read .env", "AWS access key in a tool result". |
| `format` | Optional. The key format of a value: "AWS access key". |
| `path` | Optional. A file's path as the page shows it, or "a secret file" when the path itself holds a secret value. |
| `full_path` | Optional. The whole path. Left out when the path is hidden. |
| `by` | Optional. The tools' names, in the order they ran. Left out for a prompt, or a change with no tool. |
| `where` | The place in words, such as "turn 3". |
| `turn` | Optional. The turn's number. Left out before the first prompt and between turns. |
| `tool_id` | Optional. The first tool call's id. |
| `count` | How many calls or changes the entry stands for. |
| `outcome` | Only in `secret_attempts`: `blocked`, `failed` or `no result yet`. |

#### Diffs

The diffs use the stored copies from before and after each change, with the gateway's existing
diff code. A created file diffs from empty, and a deleted file diffs to empty. A diff is cut
at 2,000 lines, and then `truncated` is `true`. The export's total diff text is capped at
4 MiB, so a very large session cannot run out of memory. A copy over 1 MiB is not read; its
entry says `too_big`.

| `status` | Meaning |
|---|---|
| `ok` | The diff is in `diff`. |
| `no_before` | A modified file with no earlier copy stored, so there is nothing to diff from. |
| `no_copy` | No copy after the change was stored: the file was binary, or over `effects.files.max_copy_bytes` when it was captured. |
| `unreadable` | A stored copy could not be read. The export is marked `incomplete`. |
| `binary` | A copy has a NUL byte or is not valid UTF-8. |
| `too_big` | A copy is over 1 MiB. |
| `limit` | The 4 MiB of diff text is used up. This change and every later one carry this status, and the file says the limit was hit. |

In Markdown, the diffs are in a `## File diffs` section after Sites. Each diff is a fenced
block, with a fence longer than any run of backticks inside it, and line endings are
normalised. Paths are in code spans. Captured text cannot change the structure of the
document.

## Files page

`#/files` lists the files that changed in a range. The **Files** link in the header goes there
from any page. Files are identified by their absolute path, so two project folders with the
same relative path are two files.

- **Range** picks **Today**, **7 days** or **30 days**. It starts at 30 days.
- **Search paths** keeps the files whose path holds the text you type, after a short pause.
  Esc clears it. The range and the search are in the address, so a link comes back to the same
  list: `#/files?range=30d&q=api`.
- **Each row** shows the file's name and folder, its number of changes, the number of sessions
  that saw it, and its last change and time. Rows come first. **Load more** adds the next 100.
- **Opening a row** shows the file's history, at `#/files/<path>`: one line per change, with
  its time, what changed and its size. Open a change to see its diff. A version with no kept copy
  has no diff, and a deleted file says so.
- **Who made each change** is looked up after the rows, and fills in its place: the tool, the
  agent, the turn and the session. A change that two sessions recorded in one folder shows once,
  credited to the session whose tool made it. When no tool is named, the change says what the
  gateway knows: "only one running", "several running", "outside any tool call" or "harness".
- **The page is not live.** It reads again after a cleanup, and when you come back to its tab.
  Your place in the list and the changes you opened are kept.

## Read commands

Six commands read what the pages show, for scripts and agents: `gateway files`, `gateway tools`,
`gateway costs`, `gateway sessions`, `gateway turns` and `gateway agents`. They call the same code
as the pages, so the numbers match.

| Command | Options and defaults | `format` |
|---|---|---|
| `gateway files [--since 30d] [--match text] [--limit N]` | The changed files in the range, 30 days by default. `--match` keeps the paths that hold the text. `--limit` is 100 by default, at most 500. | `llm-gateway.files` |
| `gateway files <path> [--since …] [--limit N] [--diffs]` | One file's history, all time unless `--since`. `--limit` counts changes, 100 by default, at most 500. `--diffs` adds each change's diff. `--match` is not allowed with a path. | `llm-gateway.file-history` |
| `gateway tools [--since 7d]` or `gateway tools --session <id>` | Tool stats of the range, 7 days by default, or of one session. The two cannot be combined. | `llm-gateway.tools` |
| `gateway costs [--since 30d]` | Cost by model, split into main agent and subagents, 30 days by default. | `llm-gateway.costs` |
| `gateway sessions [--since 7d] [--limit N]` | The sessions list, 7 days by default. `--limit` is 50 by default, at most 500. | `llm-gateway.sessions` |
| `gateway turns <session-id>` | One session's turns. | `llm-gateway.turns` |
| `gateway agents <session-id>` | Who did what in one session: the main agent and each subagent. | `llm-gateway.agents` |

Every command also takes `--config <path>`, and `--json`, which is described below.

**Shared rules**

- **Read only.** A command opens the store read-only, so it works while the gateway runs or is
  stopped. It changes nothing, and it never reads stdin.
- **Migrated store.** A store that an older gateway wrote and this one has not migrated is
  refused with `store_old_schema`. Start the gateway once to migrate it.
- **Days.** `--since 7d` counts whole days from local midnight, today being the first, as the
  pages' ranges do. Days go from 1 to 36500. An RFC 3339 time, such as `2026-12-01T00:00:00Z`,
  is also accepted.
- **`--json`** writes one document on stdout. It starts with `format` and `version`, then the
  answer. Every version is 1. The answer's fields are those of the API route the page uses. Without
  `--json`, the output is text for reading. Scripts should use `--json`.
- **Errors** with `--json` are one document, such as
  `{"format":"llm-gateway.error","version":1,"error":{"code":"session_not_found","message":"session not found"}}`.
  Without `--json`, the reason goes to stderr.

| Code | Exit | When |
|---|---|---|
| `usage` | 2 | A bad flag or argument. |
| `config` | 2 | The config or `capture.dir` cannot be used. |
| `store_not_found` | 1 | There is no store in `capture.dir`. |
| `store_unreadable` | 1 | The store cannot be read. |
| `store_old_schema` | 1 | The store is older than this gateway: start the gateway once. |
| `session_not_found` | 1 | The session id names no session. |
| `file_not_found` | 1 | No stored change has that path. |
| `write_failed` | 1 | Writing to stdout failed. No document can be written then, so the reason goes to stderr. |

Codes are never renamed. Exit 0 means success.

**Per command**

- **`files <path>`** takes the path from the current folder and makes it absolute. A path through
  a symbolic link is also tried with the link resolved. Each change has `by`: its tool, agent,
  turn and session, and its added and removed lines when known. It is `null` when nothing is
  recorded for the change. With `--diffs`, one diff holds up to 256 KiB, and all the diffs of one
  answer up to 4 MiB. A diff that is cut, or left out because the answer is full, has
  `diff_truncated: true`. One whose stored copy is gone has `diff_unavailable: true`.
- **`tools --session`** lists the main agent first, with an empty id, then each subagent. When
  `has_hooks` is `false`, the session had no hooks, so its calls have no times.
- **`costs`** counts a model with no price, and its cost is unknown. It is never an error.
- **`sessions`** answers with the rows of the sessions list, in the list's order, and the number
  of sessions in the range. A row with `pending: true` is a session whose data cannot be read.
- **`turns`** lists one row per turn, with its number, kind, title, time, model, tool and wait
  times, counts, and the agents it started.
- **`agents`** lists each agent of the session, with its runs and totals. `split` holds the main
  agent's and the subagents' totals, and is `null` for a session with no subagents. Steps, tool
  lists and hashes are left out: the steps are on the session page.

## Live updates

An active session page updates by itself. New calls, hook events and effects appear without
a reload. Only the text that changed is rewritten: the summary card, its tiles, the "Needs a
look" list and a running turn keep their place, so nothing blinks or jumps, and an open
side-calls list, a chosen chip or a focused control stays as you left it. The sessions list updates the same
way. A dot in the header is green while the connection is up. If it drops, the dot turns
red and the word **reconnecting…** shows beside it. The page then retries by itself, a bit
more slowly each time, up to every 30 seconds. If the live snapshot fails, the dot turns
red and the page shows "Live snapshot failed: …" with the reason. Hovering the dot, or a
screen reader, says what it means: "Live updates connected", "Live updates not connected,
retrying" or "Live updates not connected: the snapshot failed, retrying in 30 s". If the gateway cannot read or
rebuild the session for an update, it closes the page's live connection instead of leaving it
stale, and the reconnect brings the current view. Ended sessions have no live connection. The
Agents view redraws only the subagents that changed, and the Tools tab reads its figures again
once the session has changed.

When you leave the page for another address, its live connection closes, so a tab can be used
for as long as you like. If the Back button shows the page again, it connects again and reads
what it missed; what you saw stays in place until then.

A tab you cannot see (another tab is in front, or the window is minimised) closes its live
connection after 3 seconds, so a quick look at another tab changes nothing. When you see it
again, it connects again and reads its rows and numbers again. The old ones stay on screen until
the new ones arrive, and the page stays where you had scrolled to. A tab opened in the background
connects when you first look at it. If a cleanup deleted the session meanwhile, its page says so.

This is why you can keep any number of tabs open. A browser allows six connections to one
address, over all its tabs, and each live connection uses one. Two cases remain. If you go
through more than six tabs within 3 seconds, the next one waits until the first has closed its
connection. And seven live pages in windows side by side, all in view, are one too many.

## When something fails

- **The gateway is not answering.** If the gateway stops, or a reply is cut off, the page says
  "The gateway is not answering." instead of a browser error. On the sessions list there is a
  **Retry** button. It asks for the same page again.
- **Session page.** While a large session builds, the page says "building session…" where
  "Loading the session…" was, and tries again once by itself. If the load fails for another reason, the page shows the message and
  "Turns not loaded." in the rail. Reload the page to try again.
- **A call that is not in the session.** The page says "No such call in this session."
- **Details.** A dialog that cannot load shows, for example, "Call details unavailable:"
  and the reason.

## Capture-health banner

When the gateway has lost capture data since it started, a banner shows across the header:
"capture degraded: N lost since start", with a short reason and a **details** link to
`/api/health`. The page checks every 15 seconds. The **×** button hides the banner for that
browser tab only. It comes back when the lost count rises or the gateway restarts. A closed
tab or a new tab shows it again. What the counts mean is in
[observability.md](observability.md#capture-health).

## Themes

Two choices, set in **Settings** (the gear in the header):

- **Theme**: **Light** or **Dark**. Dark is the default. The page ignores the operating
  system's setting.
- **Style**: **Lean** (the default; smooth and round) or **Stark** (square corners and
  monospace capital labels).

That gives four looks: Lean dark, Lean light, Stark dark and Stark light. A choice applies at
once. It is saved in the browser's local storage, under the keys `theme` and `style`, and
applied before the page first paints. It is per browser and per address. If storage is
blocked, the choice still works until you reload.

Settings closes from its main view and from the cleanup's step, except while a Delete request
is on its way.

## Dialogs

Every dialog (the details of a tool call, a file or a site, a model call, Settings with its
cleanup step, both exports, the Legend and the shortcuts) closes in the same three ways: its
**×**, Esc, or a click outside it. The focus goes back to what opened it. A click inside never
closes it, and neither does a drag, such as selecting text, that starts inside and ends
outside. When one dialog is open over another, only the top one closes. The three ways are
written once, in `internal/ui/web/modal.js`.

## Keyboard shortcuts

| Page | Keys |
|---|---|
| Sessions | Up and down arrows select, Enter opens, `/` goes to the filter, Esc leaves the box |
| Session | `j` and `k` step through turns, arrow keys move between tabs, Esc closes a dialog |
| Call details | Up and down arrows move between calls, Esc closes |
| Ungrouped list, exchange page | Backspace goes back to Sessions |
| Sessions, ungrouped list, exchange page | `?` shows the shortcuts for the page (not on the session page or in call details) |
