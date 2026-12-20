---
feature: 060-export-and-noise
kind: feat
created: 2026-12-19
branch: feat/060-export-and-noise
status: done
---

## Problem
`gateway export <id>` (spec 051 #26) writes a session as Markdown, but only from the
command line: someone reading a session in the UI has to leave it, find the session id and
run the CLI. The export has no machine-readable form and never carries what the files
actually looked like before and after a change, although the store keeps both copies.

The sessions page lists the first 10 unassigned connections and the unassigned page lists
every row, one per connection: 2,419 rows on the owner's machine, almost all the client's
own traffic (labelled `harness` at read time). The few connections worth a look are buried,
and the full page reads every row at once (36 ms and 2.7 MB of JSON at 10,000 rows).

This change touches no provider, client or protocol axis; `internal/core/` is unchanged.
Harness labels keep coming from the client profile's attribution rules at read time.

## Goal
A session exports from its page or the CLI, as Markdown or a versioned JSON format, with
file diffs on request, through one rendering path. Unassigned connections are grouped by
host and port with the client's own traffic hidden by default, always counted, and one
click away.

## Non-goals
- Redaction of any kind (ADR 0005). The export warns instead.
- An export of the unassigned connections, or a zip of separate files.
- A store migration, a new index or a new dependency.
- Changing the session page's own "Unassigned: N connections seen while the session ran"
  note: it counts the connections inside one session's time range, not the store's total.
- Hiding harness traffic anywhere but the unassigned views, or storing any label.

## Acceptance criteria

### Export
- **AC1** — When the user presses Export on a session page, the UI shall open a dialog
  with a format choice (Markdown, JSON; Markdown selected), an "Include full file diffs"
  checkbox (off), and the warning that prompts, replies and tool output are included as
  sent, secrets too, before any download starts.
- **AC2** — When the dialog's Download is used, the browser shall download
  `GET /api/sessions/{id}/export?format=<markdown|json>&diffs=<0|1>`; both parameters are
  optional (defaults `markdown`, `0`).
- **AC3** — When that route answers 200, the response shall carry
  `Content-Disposition: attachment` with a file name of only ASCII letters, digits, `-`
  and `_` plus the extension (`.md` or `.json`), at most 100 bytes, never starting with a
  dot; `Content-Type` `text/markdown; charset=utf-8` or `application/json; charset=utf-8`;
  `X-Content-Type-Options: nosniff`; and `Cache-Control: no-store`.
- **AC4** — When the session id names no session, the route shall answer 404; when
  `format` or `diffs` has any other value, 400 (checked before the store is read).
- **AC5** — When `gateway export` runs with `-format markdown|json` and `-diffs`, it shall
  write the same bytes the route returns for the same session and options. With neither
  flag its output stays byte-identical to the output before this change. A bad `-format`
  is a usage error (exit code as for any other bad flag).
- **AC6** — The route and the CLI shall render through one function in `internal/ui`, so
  the same session and options give the same bytes (a test compares them).
- **AC7** — When the format is JSON, the file shall be the documented format
  `llm-gateway.session-export` version 1 (docs/ui.md): the warning, the incomplete flag,
  the session id, the session view as `/api/sessions/{id}/view` serves it, and the diffs
  (`null` when not requested).
- **AC8** — When diffs are requested, every file change of the session shall get an entry,
  in the order of the Files list: its diff from the stored before and after copies through
  `effects.Diff` (a created file diffs from empty, a deleted one to empty), or a status
  saying why there is none: no earlier copy stored, no copy stored (binary or over
  `max_copy_bytes`), copy unreadable, binary, too big, or not shown because the export's
  diff limit was hit. No change is skipped without an entry.
- **AC9** — The diffs shall stay within a fixed budget: each copy read is at most a fixed
  size, and once the diff text reaches the export limit the remaining changes get the
  "limit" status; the file says when the limit was hit and what it is.
- **AC10** — When a copy cannot be read, the export shall carry the incomplete note (and
  `incomplete: true` in JSON), as it does today for other unreadable content.
- **AC19** — Removed (2026-12-20) at the owner's request: the per-row Export button is gone,
  as the selection bar covers it (one ticked row exports the single-session file). The
  session page keeps its Export… button. See research D25.
- **AC20** — When the user ticks rows on the sessions list (or the page's select-all), the
  UI shall show how many are selected with "Export selected…" and "Clear" (at 0 the bar is
  invisible but keeps its space, and nothing moves as the count changes, D24, D26); the selection
  survives paging, filtering and live updates; more than 20 selected disables the export
  and says why.
- **AC21** — `GET /api/sessions/export?id=<id>&id=<id>…&format=…&diffs=…` shall return one
  file holding 1 to 20 distinct sessions in the order given (a repeated id counts once):
  Markdown with the warning once and each session's export after it, or JSON
  `llm-gateway.sessions-export` version 1 holding each session's id, incomplete flag, view
  and diffs. Headers and file name rules as AC3 (`sessions-<n>-<hash>`). No id, more than
  20, or a bad option is 400; an unknown session is 404.
- **AC22** — When diffs are asked for several sessions, the sessions shall share one diff
  budget (AC9), and the file says where it was hit.
- **AC23** — `gateway export` shall take several session ids and write the same bytes as
  the route for them; with one id its output is the single-session export, unchanged.
- **AC11** — Captured text in a diff or a diff heading shall not break the Markdown
  structure: paths are code spans, other inline text is escaped, and a diff is a fenced
  block whose fence is longer than any backtick run in it, with every line break
  normalised (the rules at the top of `internal/export/markdown.go`).

### Unassigned noise
- **AC12** — `GET /api/effects/unassigned/groups` shall return the unassigned connections
  grouped by host and port: per group the count, bytes up, bytes down, last seen, whether
  the group is the client's own traffic (labelled at read time from the profiles'
  attribution rules) and which client; plus totals: `connections`, `harness` and `files`
  (unassigned effects that are not connections).
- **AC13** — `GET /api/effects/unassigned?host=&port=` shall list one group's connections,
  paged with `after` and `limit` as today; `?kind=file` lists only the unassigned
  effects that are not connections. A bad port or kind is 400. With no new parameter the
  route answers as before.
- **AC14** — The sessions page's unassigned section and the unassigned page shall show
  groups, not rows, sorted as research D-entry says, and a group on the unassigned page
  shall expand to its individual rows.
- **AC15** — Both places shall hide harness groups by default, always show how many
  connections are hidden, and offer a control that shows them. When nothing is hidden,
  no control shows.
- **AC16** — Every place that shows the store's unassigned connection count (the list's
  section heading, the unassigned page, the live update, `unassigned_connections` in the
  sessions list) shall count the same thing: connections with no session, harness
  included; the hidden count is the harness part of it.
- **AC17** — Unassigned file effects shall still show on the unassigned page as they do
  today.
- **AC18** — With 10,000 unassigned rows, the sessions list's API shall be no slower than
  before, and the before and after timings of the list, its section and the unassigned
  page are recorded in research.md.

## Edge cases
- **E1** — A session id, path, host or title holding Markdown, HTML, backticks, line
  breaks or control characters → escaped or fenced in Markdown, plain text in the UI, and
  a file name of safe characters only. (AC3, AC11, AC14)
- **E2** — A change whose before copy is gone from the blob store → status "unreadable",
  incomplete set, the export still written. (AC8, AC10)
- **E3** — A session with no file changes and diffs on → a diffs section that says so
  (Markdown) or an empty list (JSON). (AC8)
- **E4** — A store with only harness connections → the section and the page say how many
  are hidden and show the control, never "No unassigned connections". (AC15)
- **E5** — A host with no harness rule in any profile (or a client with no attribution
  rules) → shown, never hidden. (AC12, AC15)
- **E6** — An unassigned connection stored while a page is open → the live count moves and
  the groups reload, as the list does today. (AC16)
- **E8** — The same id ticked twice or sent twice → exported once. (AC21)
- **E7** — A diff larger than `effects.DiffMaxLines` → cut by `effects.Diff` and marked
  truncated. (AC8)
