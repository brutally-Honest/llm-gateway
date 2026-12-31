---
status: accepted
date: 2026-12-31
---

# 0031 — The client's session file is a second source of calls

## Context
The Claude desktop app sets `ANTHROPIC_BASE_URL` itself, so the model calls of its Code tab cannot
come through the proxy (spec 076). Hooks tell what such a session did, but not its answers, tokens
or cost. Claude Code writes all of that to a session file on disk. The file is not documented and
can change with any version. A session file is also private: a gateway that opens whatever path it
is told about would read more than it should.

## Decision
For a session whose hooks say it runs in the app, the gateway reads the session file after each
hook has had its answer, and stores each call as a normal exchange with the origin `session_file`.
`internal/sessionfile` knows paths, limits, places and retries; what a line means is known only to
the client's own package, behind `sessionfile.Format`. The protocol's own parser makes the events,
so every reader keeps its one path.

- What the file does not say (headers, HTTP status, first byte) is stored as not known.
- A request is rebuilt only when every piece is there and has the hash the file gives it. Else the
  call has no request, with the reason. It is never called the exact bytes.
- A call is stored once, by its own id and the provider's message id, whatever its source.
- Only regular files under `projects/` of `~/.claude`, of the service's `CLAUDE_CONFIG_DIR` and of
  the folders in `ui.accounts` are read. A hook's path never adds a folder.
- No call depends on one certain event. Any event of a session has its file and its subagents' files
  read, found by their ids when the event names none or a wrong one. A last reply is taken when the
  event's text is found, or when the file has rested and the reply says itself that it is whole.
- No call that began while recording was off is taken. `gateway install` notes when it was turned on or
  off beside the identity token, and the gateway looks at that note before it opens a file.
- A cleanup raises a time, kept in `session_sources`, before which no call of that session is taken
  again. That row stays after the cleanup and has no content.

## Alternatives
- Intercept the app's traffic with a certificate of our own: breaks the trust of the machine, and
  is far more than a local observer should do.
- Hooks only: no answers beyond the last text, no tokens, no cost.
- Parse the file when a page is opened and store nothing: the numbers would change or vanish when
  Claude Code deletes old files, and every reader would need a second path.
- Store the raw lines and leave the parsing for later: a copy of the file, with none of the
  gateway's search, cost or cleanup.

## Consequences
App sessions have the same story, cost, search, export and cleanup as proxied ones. A new Claude
Code version can break the reading: the session then says so and shows no number, doctor names the
last seen and the last tested version, and `docs/clients/claude-desktop.md` says how to check again.
Schema 9 is not readable by an older gateway. Turning the reader off is one line in the server; the
stored calls stay valid.
