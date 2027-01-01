# The web UI

The web UI shows what the gateway has recorded: your sessions, their turns, tool calls, changed
files, sites, tokens and cost. It only reads. The one exception is deleting old data, which you
start yourself in [Settings](#storage-and-cleanup).

If you want the same things in a terminal or a script, see [reference.md](reference.md).

## Open it

Open <http://127.0.0.1:7199> in a browser on the same machine. That is the default address
(`ui.listen_addr` in the config). It works only from this machine.

The UI is there when capture is on (`capture.enabled`) and `ui.enabled` is on, which is the
default. Right after an install or an upgrade, details can take a few seconds to fill in.

There is no login. Anyone who can use this machine's ports can read what you see here.

## The top bar

- The logo takes you to Sessions.
- **Sessions**, **Files**, **Help** and **Settings** are the four pages.
- On the right, **Live** means the page is connected to the gateway. **Reconnecting** means it lost the
  gateway and keeps trying. While old data is being deleted, you see how far that is.
- A red banner under the bar says that something was not recorded. See
  [When something fails](#when-something-fails).

## Sessions

This is the first page. A session is one conversation with your coding agent.

### Range and totals

Pick **Today**, **7 days** or **30 days**. A range starts at local midnight, and today counts as
one of its days. Your pick is remembered in this browser.

The strip under the title shows the range's totals: API-equivalent cost, sessions, model calls,
files changed, and tokens in and out.

At its end, **Where the time went** says how long your agent worked on your turns, and splits that
time into three parts that add up to all of it:

- **Model:** a model call was running.
- **Tools:** a tool was running and no model call was.
- **Waiting:** the rest of the turn, such as approvals, hooks and the agent's own work.

It counts the turns that started in the range. Sessions that run side by side each count, so a day
can hold more than 24 hours. The time between turns is not in it. Hover a part for its share. A
window narrower than 960 pixels leaves this chart out; `gateway time` prints the same numbers.

The first look at a long range on a large store takes a while, because the gateway reads every
session once: 30 days with 65,000 calls took 80 seconds on a test store, and one second after
that. The totals are there sooner. Until all is read the chart says "reading…". No number is shown
before it is complete.

**API-equivalent cost** is what the tokens would cost at the published API price. It is not your
bill. "≥" means at least this much: something was left out, and the hover says what.

If you ran your agent while the gateway was down, a line beside the title says so, such as
"2 runs not captured: the gateway was down".

### One account

The account list is left of the range. It is there when the gateway knows more than one account,
see [More than one account](clients/claude-code.md#more-than-one-account). Pick one, and the whole
page is about it: the totals, the chart, both tables and the list. They all change at the same
moment.

A session belongs to one account, so the sessions of all accounts add up to those of **All
accounts**, and so do their turns and files. Model calls that are tied to no session have no account:
they, their tokens and their cost count under **All accounts** only.

### All, Terminal or App

Sessions that ran in the Claude desktop app's **Code** tab are listed with the ones from a terminal.
The switch in the title row, **All**, **Terminal** or **App**, picks which ones the whole page is about.
Like the account, it changes the totals, the time chart, both tables and the list together, with
no flash, and the choice is in the address, so a link keeps it.

The switch is shown only when an app session exists, or when you have picked one of the other two.
Its place does not move when it appears. Terminal and App add up to All. The exception is what is
tied to no session: that counts under All only.

Recording the app's sessions has to be turned on at install; see [Claude app sessions](install.md#claude-app-sessions).

### Tools and cost cards

Your agent reports each tool it runs to the gateway. These reports are called
[hooks](clients/claude-code-hooks.md), and the word shows up in a few places on the pages.

Two tables show the same range. In a window of 1400 pixels or more they stand to the right of the
list and are as high as it is. In a narrower one they are under the list. Each scrolls inside.

- **Cost by model** shows each model's calls and cost, split into main agent and subagents. A
  subagent call that carries no agent id counts as main agent. A model with no price is left out
  of the amounts, and the heading says so. **All models** at the end of the box adds them up.
- **Tools** shows each tool's calls, failed calls, and its typical, longest and total run time.
  "≈" marks a time measured from outside, which can include your approval. The tool that starts
  a subagent is called **Subagent** and has no time. Sessions that sent no hook reports are not
  counted here, and the heading says how many.

### Search and filters

- **Search sessions** looks at the client, session key, id, folder, title and model names.
  Capitals do not matter.
- **All**, **Needs a look**, **Active** and **No model calls** narrow the list. A session is
  active when it did something in the last 5 minutes. "No model calls" means only the hooks
  reported it: the gateway saw no request to the model. An app session is not listed there only
  because its session file has not been read yet.

The search and these filters change the list only. The numbers above it and the tables stay those of
the range and the account.

The old rows stay on screen until the new answer is here. If nothing matches, the page says so
and offers a button to clear the search or show all sessions.

### The list

One row per session, the most recently active first.

| Column | What it shows |
|---|---|
| (box) | Picks the session for export. |
| **Session** | The title (the one your agent gave the session, else your first real prompt), the folder and the model. If you have several accounts and picked none, the account comes first. An app session has **App** first in this second line, in plain text; when the switch is on App, the rows do not repeat it. The first model named is the main agent's. |
| **Needs a look** | "✗ failed", "! secrets" and "! to check" counts, or "No model calls". |
| **What it did** | Prompts, `!` commands and subagents, then files changed, commands and sites. |
| **Cost** | API-equivalent cost, with tokens in and out below. |
| **Time** | How long the session took. |
| **Last active** | When it last did something, or **Active**. |

Hover a cell for more, such as the exact token counts. Click a row to open the session. A narrow
window leaves out **What it did** and **Time**.

The list shows 50 sessions a page. New rows can show before their details are ready. If the
details do not come, **Try again** reads them again. The page, the filter, the account and the
search are in the address, so a link or a reload comes back to the same view.

### Picking sessions to export

Tick one or more rows, or the box in the header for the whole page. Then press **Export
selected**. One session gives its own file, several give one combined file. The pick stays while
you page, search or filter, until you press **Clear**. One file holds at most 20 sessions.

### What is not tied to a session

Sometimes the gateway records something but cannot tell which session it belongs to. A line under
the list says so: "Not tied to a session: …". It is about all accounts, also when you picked one,
and then says so.

- **Model calls** opens a list of those calls. Most are single requests sent without a session
  id. Click one to see the call.
- **Connections** opens the network connections, one row per host and port. Click a row to see
  its connections. The agent's own traffic is hidden until you press **Show them**. File changes
  that no session claims are listed below.

Why this happens:
[Several sessions at once](what-gets-recorded.md#several-sessions-at-once).

### The first run

Before any session is recorded, the page shows three steps, each command with a **Copy** button:

1. Open a new terminal.
2. Start your agent (`claude`) and ask it something.
3. If nothing shows after a minute, run `gateway doctor`.

It also shows whether the gateway is **Recording**, and since when. The page turns into the list
by itself when the first session arrives.

## A session

Click a session in the list. Under the title is one line: when it ran, the folder, the models,
the client, and the account if you have several. **Active** beside the title means it is still
going. An active session updates by itself.

### The strip

| Item | What it tells you |
|---|---|
| Cost | API-equivalent cost, side calls included. |
| **Needs a look** | What is worth a second look. |
| Time | The session's length. Hover for model, tool, waiting and between-turns time. |
| Prompts | How many you typed, and your `!` commands. |
| Subagents | How many, and their cost. Click to see them. |
| Context | The tokens in the last call. Click to open the **Context** tab. |

### From the Claude app

A session from the desktop app's Code tab has one quiet line on its page:

> From the Claude app. Answers and tokens are read from Claude's session file; network is not recorded.

Its answers come from the session file, which Claude Code writes, so they can arrive a little after
the prompt. Until the file is read, an answer may show its text without its tokens and cost. They
are added when a later read finds the call. If the file's format is one the gateway does not know,
the session still shows its actions, with a line that says the answers and cost are missing and
which Claude Code version the gateway last tested. No token count or cost is then guessed.

The Claude Code version that the session ran with is kept with the session. The Claude app brings its
own copy of Claude Code, so this can differ from the one in your terminal. The tested versions are
listed in [clients/claude-desktop.md](clients/claude-desktop.md).

A call from the app shows its request **rebuilt** from the session file. The page says so, and that
the headers, the user id and Claude Code's billing line are not in it, so it is not the exact bytes
sent. A call whose request cannot be rebuilt has no request, and the page says why. Headers and HTTP
status are shown as not known when the file does not hold them.

### Needs a look

Click **Needs a look** in the strip to open its list. Each item has a button that takes you to
the place. Secrets come first. An item says what was touched and where, never the value. Up to 8
items are shown, then "and N more". While a turn runs, the list does not change until the turn ends.
What goes on it: [what-gets-recorded.md](what-gets-recorded.md#what-is-recorded). A failed tool
call is not on it: its turn marks it, and the **Tools** tab counts it and opens it. A change that
cannot be tied to one tool call stands in its step, under "Not tied to one tool call".

### Turns

A turn is a prompt, a `!` command you ran or a message from another session, and everything done
about it. The list on the left and the story show the newest turn first. Click a turn in the
list, or press `j` and `k`. A very narrow window has no list, only the story.

A turn's title is its prompt. A subagent's report or message and the result of a background
command are not turns. They are lines in the turn that was open when they arrived. Text that the
agent added by itself starts no turn either, and has no line in the story.

A file that changed between two turns has a card of its own in the story, "Seen between turns 7
and 8". Most likely you changed it yourself.

### The story

Each turn is a card with your prompt, the steps and the answer. A step is one model call with
the tool calls it asked for.

- Press **Show all steps**, or one of the counts, such as "2 tool calls".
- Each tool call has a mark: `✓ ok`, `✗ failed`, `… pending`, `⊘ not run`, `? unmatched` or
  `– no hooks`. See [Match states](clients/claude-code-hooks.md#4-match-states).
- A short turn also draws its calls and tools as boxes, in order. Click a box to open it.
- **Diff** or **View** opens a file change. The mark beside a change or a connection says how it was
  tied to a tool: "named" (the tool's input names it), "only one running", "several running" (it may
  be any of them), "outside any tool call" or, for a connection, "the agent's own traffic".
- A subagent that a call started is one line with its name, model, calls, time and cost. Click
  the name to see its work.
- **Formatted** and **Raw** switch how prompts and answers are shown.
- What you typed is shown whole. When the stored call does not hold it, it comes from the agent's
  own report, and the page says so. Reminders the agent added before it fold into
  "+N reminders". When the page leaves text out, it says so.

### `!` commands

A `!` command you ran is a turn of its own, marked `!`. It shows the command with a copy button,
its **Output**, any **Errors**, and the agent's reply if there was one. Exit code and time read
"not reported", because the agent does not send them. A command that reached the agent together
with your next prompt says "before this prompt".

### Tabs

- **Story**: the turns.
- **Files**: files **Changed**, **Read** and **Searched**. When the changes come from more
  than one turn, Changed can be **By file** or **By turn**. **Details** shows the diffs, and
  **All history** opens that file on the [Files page](#files-page).
  A long list shows its first rows and **Show all N**, here and in the other tabs.
- **Commands**: **You ran** lists your `!` commands. **The agent ran** lists its own.
- **Sites**: hosts that were contacted.
- **Tools**: calls, failures and run times for each tool, and the same for each agent. Run times
  need the hooks.
- **Context**: how big the context was at the end of each turn, each call's tokens, the
  session's token totals, and the side calls. A side call is one the agent makes for itself,
  such as naming the session. It counts in the cost.

### Subagents

When a session has subagents, a switch above the turns offers **Main agent** and
**Subagents N**. A subagent is a helper that an agent started for one task.

The list shows each subagent, followed by the ones it started. Click one to open its card. A
subagent with no description is named by its type, or "Subagent" and the first four characters of
its id. A card has:

- its name, state (running, done, failed or stopped), type and models;
- "Started in turn N", or "Started by <name>", with a link there;
- totals: calls, tool calls, failures, run time, model time, tool time and cost;
- bars that show when it ran, on the session's clock;
- its runs. Run 1 is its task. A new run starts each time it is messaged or resumed.
  The time between two runs does not count as run time.

A **guessed** mark means its calls did not name their agent, and the gateway worked it out from
what they sent.

The main agent and the subagents add up to the session for calls, tool calls, tokens and cost.
Run time does not add up, because they can run at the same time.

A call that never reached the provider counts as a call, and as a failed one.

### Call details

Click a call number, such as `#3`, to see what the model saw and what it answered. The panel
opens on the right. **Previous** and **Next**, or the up and down arrows, move between calls.
Esc closes it. The address changes, so you can keep the link. Where text is cut short, a link
opens the stored request or response itself. **Everything about this call**, at the end, opens the
call's own page, with its headers and stored bodies.

### Session export

Press **Export** beside the title, and choose:

- **Markdown**: readable text. It has a "Who did what" table, your `!` commands and each
  subagent's runs.
- **JSON**: for other tools. It keeps a subagent's steps inside the call that started it. The
  format is in [reference.md](reference.md#json-format-version-1).

**Include full file diffs** is off by default.

**The file holds prompts, replies and tool output as sent, secrets included. Nothing is
redacted.** Read [what is redacted](capture.md#3-what-is-redacted-and-what-isnt) before you share
it. **Download** saves the file.

If a stored text is missing or cannot be read, that block shows `[content unavailable]`. The
rest of the page works. The causes and the fix are in
[install.md](install.md#troubleshooting).

## Files page

**Files** in the top bar lists the files that changed while your agent was working.

### The list of files

- Pick **Today**, **7 days** or **30 days**. It starts at 30 days.
- **Search paths** keeps the files whose path holds what you type.
- Each row shows the file, its number of changes, how many sessions saw it, what the last change
  was and when.

Files are told apart by their full path, so the same name in two projects is two files.

### One file's history

Click a file. You see one line per change, with its time, session, turn, who made it, the tool
and the lines added and removed. **Show** opens the diff. "No copy of this version is kept, so
there is no diff" means the gateway did not store that version's content.

Who made a change fills in after the rows. "Only one running" beside a tool means that no other
tool ran then, but its input does not name the file. When no tool can be named, it says so, such as
"several running" or "outside any tool call". A change that two sessions recorded in one folder
shows once, credited to the session whose tool made it.

This page does not update live. It reads again when you come back to its tab, and after old data
is deleted.

## Help

**Help** explains how the gateway works, the words and marks used on screen, how cost is worked
out, what is not recorded, the keys and a few commands. Pressing `?` on any page opens it. Many
words and marks also explain themselves when you hover them.

## Settings

### Theme and style

Under **Look**:

- **Theme**: **Dark** (the default) or **Light**. Your system's setting is ignored.
- **Style**: **Lean** (the default, rounded) or **Stark** (square, with capital labels).

A choice applies at once and is saved in this browser.

### Storage and cleanup

**Storage** shows how much disk the recorded data uses, and what takes it: the database, larger
content kept as files, and free space the database can reuse.

After an upgrade, the gateway makes the calls stored before it take less space, in the background.
While it does, also while it waits, the line of the total reads "6.2 GB used on disk · making older
calls smaller, 1,240 of 5,300" and follows along by itself. When it is done, the line says only
"used on disk". `gateway storage` gives the same in a terminal
([reference](reference.md#the-storage-command)).

Under **Clean up** there are two rows. They use the same columns, and their buttons have the same
width.

- **Keep data** sets how long data is kept. Pick **Forever** (nothing is deleted by itself) or
  **For a time**, type the days, and press **Save**. If the new number would delete something,
  a dialog shows what would go, with **Cancel** and **Save and delete**. **Cancel** saves
  nothing. When nothing would go, **Save** saves at once and says **Saved**. A saved number is
  used at once, with no restart. The line under the row says when the next cleanup runs, or
  **Nothing is deleted by itself.** When `GATEWAY_CAPTURE_KEEP_DAYS` is set, or the config file
  cannot be changed from the page, the row is disabled and says why.
- **Delete now, older than** deletes once and leaves the number as it is. Type the days and
  press **Preview**:

1. Type a number of days in **Delete now, older than … days**.
2. Press **Preview**. A dialog says what would go: sessions, calls and about how much space
   comes back. If nothing is that old, it says so. An earlier cleanup that stopped before its
   end is named, and **Delete** finishes it.
3. Press **Delete** to do it, or **Cancel**. **Cancel** has the focus, so Enter deletes nothing.

This cannot be undone. A session goes whole or not at all, by its last activity, and cannot be
brought back. Newer sessions stay. You cannot delete one session by itself.

The cleanup runs in the background and can take several minutes on a large store. You can close
the page. The top bar and Settings show how far it is, on every page and tab, also for a
scheduled cleanup. When it ends, open pages read their data again.

The number is the one the command and the config file set. More:
[Cleanup](capture.md#6-cleanup).

## Live updates

Sessions and an active session page update by themselves. What you have open or focused stays as
you left it. If the connection drops, the top bar says **Reconnecting** and the page keeps
trying.

A tab you cannot see stops updating after a few seconds, and catches up when you look at it
again. So you can keep many tabs open. Seven or more live pages side by side, all in view, are
too many for a browser.

## When something fails

- **"Could not load …"** comes with **Try again**. If the gateway did not answer, the message
  asks whether it is running. Run `gateway doctor`.
- **"building session…"** means a large session is still being put together. The page tries
  again by itself once.
- **"This session is not here"** means a cleanup deleted it, or the address is wrong.
- **"capture degraded: N lost since start"** is the red banner. The gateway still passes your
  calls on, but could not record everything. **details** shows the counts. **×** hides the
  banner in this tab until more is lost or the gateway restarts. See
  [Capture health](observability.md#capture-health).

## Keyboard shortcuts

| Keys | What they do |
|---|---|
| `/` | Jump to the search box, on Sessions and Files. |
| Up and down arrows, then Enter | Pick a session and open it. |
| `j` and `k` | Next and previous turn on a session page. |
| Left and right arrows | Move between a session's tabs, when one has the focus. |
| Up and down arrows | Previous and next call, while a call is open. |
| Esc | Close a dialog or an open call, or clear and leave a search box. |
| Backspace | Go to Sessions, from any page but Sessions and a session. |
| `?` | Open Help. |

Every dialog closes with its **×**, Esc or a click outside it.
