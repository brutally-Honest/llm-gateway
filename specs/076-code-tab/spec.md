---
feature: 076-code-tab
kind: feat
created: 2026-12-31
branch: feat/076-code-tab
status: done
---

## Problem
People who use Claude Code in the Claude desktop app's Code tab, not in a terminal, see nothing of
their sessions in the gateway. The app sets `ANTHROPIC_BASE_URL` itself, so its model calls cannot
come through the proxy. With the user's own sandbox on, http hooks are lost too.

## Goal
App sessions are in the gateway like terminal ones: prompts, tool calls, file changes, answers,
tokens and cost, on Linux and macOS, with the user's sandbox on or off. Hooks run a small command,
and answers and tokens are read from the session file Claude Code writes.

## Non-goals
- Normal chats, Cowork, SSH, WSL and cloud sessions.
- Network connections of app sessions.
- Sessions, and parts of sessions, from before app recording was turned on.
- Any change to the user's sandbox settings or to `install.sh`.

`internal/core/` names no client. It gains neutral fields only: an exchange's origin, the
provider's message id, who sent a call when no header says it, and why a request is missing.

## Limits
- One line of a session file: 32 MiB. A longer line is passed over; a call that needs it has no
  request, or is reported as not understood.
- One read: 64 MiB, then other sessions get their turn. A file over 1 GiB is not read.
- After an event a file is read again until it has not grown for 3 seconds, and for about 6 seconds at
  least when the text the event had is not there. A file that rests in the middle of a turn is looked
  at every 5 seconds, for 10 minutes since it last grew.
- Files are read only below `projects/` of `~/.claude`, of the service's `CLAUDE_CONFIG_DIR` and of
  the folders named in `ui.accounts`, after symlinks are resolved.

## Acceptance criteria
### Hook command
- **AC1** — When `gateway app-hook` gets an event and the entrypoint is `claude-desktop`, the system
  shall hand it to the hooks endpoint marked as from the app, after the gateway proved its identity.
- **AC2** — When the entrypoint is another one, or `ANTHROPIC_BASE_URL` points at the gateway, it
  shall do nothing.
- **AC3** — Whatever happens, it shall exit 0 within 1 second, with nothing on stdout or stderr.

### Install
- **AC4** — `gateway install` shall ask once whether to record app sessions, after saying what is
  added, what is read and what is not recorded. A flag gives the answer; `--yes` alone never turns
  it on; a later install keeps the answer.
- **AC5** — When install or uninstall changes `~/.claude/settings.json`, it shall show the diff, keep
  a backup, keep key order, formatting, symlink and mode, write in one step, and own only its own
  entries. After uninstall the file is byte for byte what it was.
- **AC6** — When the file is not valid JSON, install shall change nothing and print the lines.
- **AC7** — Doctor shall check the entries, name the last seen and the last tested version, and say
  in one line, not a warning, that app recording is off.

### Session file
- **AC8** — After every hook but PreToolUse the system shall read what is new in the session's file and
  in those of its subagents, after the hook has its answer. No call shall depend on one certain hook.
- **AC9** — One model call shall be stored once, by the provider's message id, with its tokens
  counted once, whether it came from the proxy or from the file, also after a restart, a moved,
  replaced or shortened file.
- **AC10** — When the answer has not come after the last read, the turn shall show the text of the
  Stop event without tokens, and the full call when a later read finds it.
- **AC11** — When every piece of a call's request is there and matches its hash, the call shall have
  the rebuilt request, marked as rebuilt. Otherwise it has none, with the reason.
- **AC12** — A call or session that a cleanup removed shall not come back.
- **AC13** — The calls of a subagent shall belong to that subagent. Its file shall be found by session
  and agent id in any project folder of the allowed ones, and its last call taken also when its end has
  no event, or it ends after the main agent's turn.
- **AC14** — A path from a hook that leaves the allowed folders, by itself or through a symlink, or
  is no regular file, shall not be read.
- **AC15** — When the lines are not understood, the session shall show its actions and one line that
  names the Claude Code version and the last tested one, and no token count or cost.
- **AC25** — A reply shall never be taken while its blocks are still being written.
- **AC26** — No call that began while recording was off shall be stored, in an old or a new session,
  also after a restart, an upgrade or a file read again from its start; and no session file shall be read
  while it is off. A second install shall not move the time recording was turned on. An install that
  leaves recording off, asked or not, shall turn it off whatever was there before.
- **AC27** — A reminder tag with an id shall read as the plain one does, and end only at the closing tag
  with the same id. A subagent's report in one shall be a step of the open turn (070 AC7).

### Store
- **AC16** — A 1.2.0 store shall open with every old row's origin `proxy` and nothing else changed.
- **AC17** — What the file does not say (headers, HTTP status, time to first byte) shall be stored
  and shown as not known.

### Page and commands
- **AC18** — When an app session exists, Sessions shall have a switch All, Terminal, App for the whole
  page, kept in the address, which moves nothing when it appears or is used, at every width.
- **AC19** — Terminal and App shall add up to All, except for what is tied to no session.
- **AC20** — A row of an app session shall have "App" first in its second line, unless App is picked.
- **AC21** — An app session's page shall say where its answers come from and what is not recorded.
- **AC22** — "No model calls" and "Needs a look" shall not list an app session only because its file
  was not read yet.
- **AC23** — The read commands that take `--account` shall take `--source terminal|app`; without it
  their output is as before. The JSON export stays version 1.

### Tested versions
- **AC24** — `docs/clients/claude-desktop.md` shall have a row for the last tested versions in the
  code, which a test checks.

## Edge cases
- **E1** — A session begun in a terminal through the gateway and gone on with in the app → one session,
  shown as App; its earlier calls are not stored again (AC9, AC19).
- **E2** — A `claude` started inside an app session → recorded once: by the proxy when it goes through
  the gateway, else as an app session (AC2, AC9).
- **E3** — The gateway was stopped for part of a session → the calls of that time come from the file at
  the next event; their tool calls have no hooks (AC8).
- **E4** — Two app sessions, or a terminal and an app session, at once → each keeps its own (AC9).
- **E5** — A half-written last line → left for the next read (AC9).
- **E6** — A failed call (`<synthetic>`) → a failed call with its error, not priced (AC9).
