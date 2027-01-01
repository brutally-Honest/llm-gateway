# Reference: API, export and commands

This page holds what a script or a developer needs about the web UI: its API, the JSON export
format and the read commands. It also lists every UI feature with its command. For the pages
themselves, see [ui.md](ui.md).

- [The web UI's API](#the-web-uis-api)
- [Session export](#session-export)
- [JSON format, version 1](#json-format-version-1)
- [Secrets in the session view](#secrets-in-the-session-view)
- [Diffs](#diffs)
- [Read commands](#read-commands)
- [The keep-days command](#the-keep-days-command)
- [Every UI feature and its command](#every-ui-feature-and-its-command)

## The web UI's API

The API is on the UI's listener (`ui.listen_addr`, `127.0.0.1:7199` by default). It accepts only
GET requests, except `POST /api/prune` and `POST /api/keep-days` ([ADR 0028](decisions/0028-one-write-route-for-cleanup.md)).

### Range totals

The browser asks `GET /api/today?since=<RFC 3339>`. A range over two days adds
`bucket=day`, and the answer carries a `daily` series (`start`, `starts`, `calls`,
`sessions`, `peak_calls`, `peak_sessions`) in place of `hourly`, one entry per local day
of the gateway process's time zone. Each day starts at local midnight, so a day across a
daylight-saving change is 23 or 25 hours long. At most 366 days are returned.

### Runs not captured

The browser reads
the count of runs that missed the gateway from `GET /api/uncaptured?since=<RFC 3339>`, which answers
`{"known": true, "count": 2}`. If you installed before this feature, or started the gateway by
hand, the gateway doesn't know where the record is. It then answers `"known": false`, as it
does when the record cannot be read, and the
page shows no line, rather than a 0 it can't back up. See
[Check: uncaptured](install.md#check-uncaptured) for where the record lives.

### Where the time went

`GET /api/time?since=<RFC 3339>` adds up the turns that started in the range: `sessions` and `turns`
are their numbers, and `clock_ms` is their time, which is `model_ms` + `tools_ms` + `waiting_ms`.
`model_ms` is the time at least one model call ran, `tools_ms` the time a tool ran and no model call
did, `waiting_ms` the rest. Turn, model and waiting times are those of the session page. Its tool time
is larger where a tool ran beside a model call. The numbers of a session that is still going can be
20 seconds old, and older when reading it takes long.

### A range that is still being read

`GET /api/today` and `GET /api/costs` read the calls of a range in the background and keep them in
memory. `GET /api/time`, and any of these with an `account`, read every session of the range, and
keep what they read on disk too. On a large store, a long range can take longer than a request
has. The answer is then status `504` with the error code `still_reading`: there is no answer with
a part of the range. The gateway reads on, so ask again. The page does this by itself.
`GET /api/tools` does not read these calls, but can give the same answer while that reading goes on. If
one session of the range cannot be read, the answer is status `500` with the code
`session_unreadable` and names it, because a sum without it would be too low. It is tried again after
20 seconds.

### Search and the account filter

`GET /api/sessions` takes a search in `q`. The page sends the first 200 bytes you type; the API
answers 400 to more.

For the account filter, `GET /api/sessions` takes `account`, which is a label, or the account's
folder (whole or from `~`). A value that matches nothing gives an empty list. Like `kind` and `q`,
it cannot be combined with `offset`. `GET /api/today`, `/api/costs`, `/api/tools` and `/api/time`
take the same `account`, and then count only the sessions of that account. A call or a connection
tied to no session is in the answers without `account` only. The list answer's `accounts` holds
the labels the list offers: the names in `ui.accounts` and those of the sessions read since the
gateway started, with "unknown" last. Each item's `list.account`, and `overview.account` in a
session's view, hold `label`, `name`, `folder`, `folder_full` and `orgs`.

### Tools and cost

The Sessions page's **Tools** table reads `GET /api/tools?since=`. The **Cost by model** table
reads `GET /api/costs?since=`. A hook that arrives twice is counted once.

### Clients

`GET /api/clients` answers `items`, one for each client the gateway has words for: `id`, `name`,
`command` (what starts it in a terminal) and `tool_labels` (tool names the page words
differently, such as `Agent` as `Subagent`). It is wording for the page, not captured data, so
it has no command.

### Connections and files not tied to a session

`GET /api/effects/unassigned/groups` returns `connections`, `harness`,
`files` and `groups`. Each group has `host`, `port`, `count`, `up`, `down`, `last`,
`harness` and, for harness groups, `client`. `GET /api/effects/unassigned?host=H&port=P`
returns one group's connections, paged with `after` and `limit`; `port` is 0 to 65535.
`?kind=file` returns only the file effects. A bad mix of these parameters gets 400. Without
`host`, `port` or `kind` it lists the connections and files that are tied to no session. All three
are paged with `after` and `limit` (500 by default, at most 5000). The groups answer is kept until another effect is stored or a cleanup runs.

### Cleanup

The page takes 1 to 36,500 days. The **Delete** button sends one request, `POST /api/prune`. It is
one of the two routes in the UI that change data; the other saves the number of days, see
[How long data is kept](#how-long-data-is-kept). It works only from the UI's own address, with a
JSON body and a one-time token from
the preview. The token expires after 10 minutes. When every check passes, it starts the
cleanup and answers `202 Accepted` at once; `GET /api/prune/status` then reports `idle`,
`running` (phase, sessions done and total, start time), `done` (the result) or `failed`
(why). One cleanup runs at a time; a second gets `409`. Stopping the gateway stops a
cleanup between two transactions, and the next one finishes it. Every other route stays
GET-only.
Any program on this machine can call this route too, as it can read the rest of the UI.
The reasons are in [ADR 0028](decisions/0028-one-write-route-for-cleanup.md).

When a cleanup finishes, every open page reloads its data. The gateway tells the pages with
a `pruned` event on the live stream, so nothing you have open keeps showing deleted sessions.

### How long data is kept

The number is kept in the config file. These routes read it and save it; the Settings page and
the [keep-days command](#the-keep-days-command) use them.

- `GET /api/keep-days` says the number in use. `days` is 0 for forever, and `source` is `file`,
  `environment` or `not_set`. `editable` is false when the page cannot change the file: then
  `code` and `reason` say why, and `under` and `line` give the line to add by hand.
  `next_cleanup` is null when nothing is deleted by itself. `rev` names the file's content, and
  a save gives it back.
- `GET /api/keep-days/preview?days=<N>|forever&rev=<rev>` says what that number would delete now.
  It has the fields of the prune preview, plus `forever`, `deletes` (false when nothing would go)
  and a one-time `token` that expires after 10 minutes. A `rev` that no longer matches the file is
  refused with `config_changed`.
- `POST /api/keep-days` saves the number. The body is JSON with `days`, `cutoff` and `token` from
  the preview, and `delete`, which is true for **Save and delete**. The checks are those of
  `POST /api/prune`. The token is tied to the number, the cutoff and the file's content, and it is
  used up whatever the answer. A number that deletes needs `delete: true`; forever deletes
  nothing. The answer has `keep`, the number as `GET` gives it, and `cleanup`, which is null unless
  the save started a cleanup. It answers `202 Accepted` when it did, and `200` otherwise.

| Status | Code | When |
|---|---|---|
| 400 | `bad_request`, `bad_content_type` | The body is not JSON, the content type is not `application/json`, or `days` is not a number of days. |
| 403 | `bad_origin` | The Origin is not the UI's own. |
| 403 | `bad_token` | The preview expired, was used already, or was for another number or cutoff. |
| 409 | `confirmation_required` | The number deletes data and `delete` is not true. |
| 409 | `prune_running` | A cleanup is running. Nothing was saved. |
| 409 | `config_changed`, `config_busy` | The file changed since it was read, or another writer holds it. Nothing was saved. |
| 409 | `environment_set`, `no_config_file`, `config_not_editable` | The page cannot change the file. `GET` gives the reason. |
| 500 | `save_failed` | The file could not be written. Nothing was saved or deleted. |

`GET /healthz` has a `keep` object when the gateway can clean up: `days`, `source`, `next_cleanup`
(null when nothing is deleted by itself), `store`, a hash of the real folder of the open store, and
`file`, a hash of the config file's real path (`""` with no config file). The paths themselves are
not given. The keep-days command reads both, to check that it counts on the store the gateway cleans
and writes the file the gateway reads.

## Session export

A session's download comes from `GET /api/sessions/{id}/export?format=markdown|json&diffs=0|1`. Both
parameters are optional; the defaults are `markdown` and `0`. The answer is an attachment:
`Content-Disposition: attachment; filename="session-<client>-<key>-<8 hex>.md"` (or `.json`).
The name holds only letters, digits, `_` and `-`, and is at most 100 bytes. The type is
`text/markdown; charset=utf-8` or `application/json; charset=utf-8`. The answer also sends
`X-Content-Type-Options: nosniff` and `Cache-Control: no-store`. A bad `format` or `diffs`
gets 400, even for an unknown session. An unknown session gets 404. Like the rest of the UI
API, the route accepts GET only.

Both formats carry the account: Markdown has an **Account** row in its overview, and JSON has
`session.overview.account`.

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

The command line gives the same bytes for the same session and options:
[gateway export](capture.md#gateway-export-to-share-one-session).

## JSON format, version 1

The format name is `llm-gateway.session-export`, and `version` is `1`. The file is indented
with two spaces and ends with a newline. Its top-level fields, in order:

- `format`: the format name above.
- `version`: `1`. It changes only when a field is removed or changes its meaning. Adding a
  field does not change it.
- `warning`: a warning in plain text that nothing is redacted.
- `incomplete`: `true` when some stored content could not be read.
- `session_id`: the session's id.
- `session`: the session view, exactly as `GET /api/sessions/{id}/view` serves it, except
  `files.unwatched`. That list comes from the running gateway, so the export leaves it empty.
  It holds [`secrets` and `secret_attempts`](#secrets-in-the-session-view).
- `diffs`: `null` when diffs were not asked for. Otherwise an object with `limit_bytes`
  (4194304, which is 4 MiB), `limit_hit` and `items`.

Each entry in `items` has `effect_id`, `path`, `change`, `at`, `status`, `note`, `diff` and
`truncated`. Every file change has an entry. None is skipped.

## Secrets in the session view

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

## Diffs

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

## Read commands

Eight commands read what the pages show, for scripts and agents: `gateway files`, `gateway tools`,
`gateway costs`, `gateway time`, `gateway sessions`, `gateway turns`, `gateway agents` and
`gateway storage`. They call the same code as the pages, so the numbers match.

| Command | Options and defaults | `format` |
|---|---|---|
| `gateway files [--since 30d] [--match text] [--limit N]` | The changed files in the range, 30 days by default. `--match` keeps the paths that hold the text. `--limit` is 100 by default, at most 500. | `llm-gateway.files` |
| `gateway files <path> [--since …] [--limit N] [--diffs]` | One file's history, all time unless `--since`. `--limit` counts changes, 100 by default, at most 500. `--diffs` adds each change's diff. `--match` is not allowed with a path. | `llm-gateway.file-history` |
| `gateway tools [--since 7d] [--account <name>] [--source terminal\|app]` or `gateway tools --session <id>` | Tool stats of the range, 7 days by default, or of one session. `--session` cannot be combined with the other two. | `llm-gateway.tools` |
| `gateway costs [--since 30d] [--account <name>] [--source terminal\|app]` | Cost by model, split into main agent and subagents, 30 days by default. | `llm-gateway.costs` |
| `gateway time [--since 7d] [--account <name>] [--source terminal\|app]` | Where the time inside turns went: model, tools and waiting, 7 days by default. | `llm-gateway.time` |
| `gateway sessions [--since 7d] [--limit N] [--account <name>] [--source terminal\|app]` | The sessions list, 7 days by default. `--limit` is 50 by default, at most 500. | `llm-gateway.sessions` |
| `gateway turns <session-id>` | One session's turns. | `llm-gateway.turns` |
| `gateway agents <session-id>` | Who did what in one session: the main agent and each subagent. | `llm-gateway.agents` |
| `gateway storage` | What Settings → Storage shows: the disk space the store takes, what takes it, and how far making older calls smaller is. See [The storage command](#the-storage-command). | `llm-gateway.storage` |

Every command also takes `--config <path>`, and `--json`, which is described below.

**Shared rules**

- **Read only.** A command opens the store read-only, so it works while the gateway runs or is
  stopped. It changes nothing, and it never reads stdin.
- **Migrated store.** A store that an older gateway wrote and this one has not migrated is
  refused with `store_old_schema`. Start the gateway once, or run `gateway install`, to upgrade it.
  While the upgrade runs, the answer says so ([the store during an upgrade](#the-store-during-an-upgrade)).
  `gateway storage` is the exception: it still gives the sizes, with the progress `unknown`.
- **Days.** `--since 7d` counts whole days from local midnight, today being the first, as the
  pages' ranges do. Days go from 1 to 36500. An RFC 3339 time, such as `2026-12-01T00:00:00Z`,
  is also accepted.
- **`--account`** keeps the sessions of one account: its name in `ui.accounts`, its folder, or
  `unknown`. A name that no session has gives an empty answer, not an error.
- **`--source terminal|app`** keeps the sessions that ran in a terminal, or those that ran in the
  Claude desktop app (see [Claude app sessions](install.md#claude-app-sessions)). A session that ran
  in both counts as `app`. Without it, the answer covers both, as before. The four commands above
  that take `--account` take it too. Terminal and app together add up to the answer without it,
  except for what is tied to no session. The `--json` format stays version 1.
- **`--json`** writes one document on stdout. It starts with `format` and `version`, then the
  answer. Every version is 1. Its rows have the fields of the page's own API answers. Without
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
- **`tools`** in text output calls the tool that starts a subagent `Subagent`, as the page does.
  With `--json` it keeps the client's name, `Agent`.
- **`costs`** counts a model with no price, and its cost is unknown. It is never an error.
- **`time`**, and `tools` and `costs` with `--account`, read every session of the range anew each
  time: a command keeps nothing on disk. 30 days with 63,000 calls took about a minute on a test
  store.
- **`sessions`** answers with the rows of the sessions list, in the list's order, and the number
  of sessions in the range. A row with `pending: true` is a session whose data cannot be read.
- **`turns`** lists one row per turn, with its number, kind, title, time, model, tool and wait
  times, counts, and the agents it started.
- **`agents`** lists each subagent of the session, with its runs and totals. `split` holds the main
  agent's and the subagents' totals, and is `null` for a session with no subagents. Steps, tool
  lists and hashes are left out: the steps are on the session page.

### The storage command

With `--json` it writes `database`, `wal`, `blobs`, `blob_files`, `free` and `total`, in bytes, as
`GET /api/storage` does, and `convert`: how far making the request bodies stored before the upgrade
smaller is.

| `convert` field | What it is |
|---|---|
| `state` | `running`: the gateway works on it. `waiting`: it has work and waits; see `waiting`. `not_running`: calls are left and nothing works on them now (the gateway is stopped, has only just started, or left some for its next start). `done`: nothing is left to do. `unknown`: the store is not upgraded yet. |
| `done`, `total` | Request bodies kept in files that are looked at, and all of them. Both are absent when `state` is `unknown`. While a gateway runs the conversion, they are its numbers. |
| `waiting` | With `waiting`: `recording` (a call is being recorded), `cleanup` (a cleanup runs) or `disk` (less than 1 GiB free). |

The command asks a running gateway on `listen_addr` through `/healthz`, and takes its word only when
it works on the same store. `GET /api/storage` holds `convert` only while a conversion runs.
`gateway doctor` says the same in one line, **Older calls**, which is never a failure.

## The keep-days command

`gateway keep-days` shows how long data is kept, or sets it in the config file. It deletes
nothing: the gateway's daily cleanup does, so the command never runs a second cleanup beside a
running one.

```sh
gateway keep-days                   # the number, where it comes from, the next cleanup
gateway keep-days 30 --dry-run      # what 30 days would delete now; nothing changes
gateway keep-days 30 --yes          # set 30 days without asking
gateway keep-days forever --json    # set forever, as one JSON document
```

| Argument or flag | What it does |
|---|---|
| `N` or `forever` | The number to set: a whole number of days from 1 to 36500, or forever. Without it the command only shows |
| `--dry-run` | Shows what the number would delete now, and changes nothing |
| `--yes` | Saves without asking when the number deletes data. Needed with no terminal |
| `--json` | Writes one JSON document on stdout. It never asks |
| `--config <path>` | The config file. Without it: `./config.yaml`, else `~/.config/llm-gateway/config.yaml`, the first that exists |

- **Shows** the number, where it comes from (the file, the environment, or not set), the config
  file and the next cleanup. It works while the gateway runs or is stopped.
- **Sets** the number in the config file only. Saving the number that is already there changes
  nothing and exits 0. Forever never asks.
- **Asks** when the number would delete data now. It prints what would go, with the same numbers
  as the page's dialog, says that the gateway's daily cleanup does the deleting, and asks
  `Save this number? [y/N]`. A running gateway uses the new number within about a minute; see
  [capture.md section 6](capture.md#6-cleanup). A cleanup that is already running still finishes,
  also after `forever`.
- **Refuses** to ask without a terminal, and with `--json`: the save needs `--yes`, or use
  `--dry-run` to see the plan. Saying no at the question exits 0 and saves nothing.
- **Counts on the store the gateway cleans.** A running gateway says which store that is. Without
  one, the config file must name `capture.dir`. Otherwise the command refuses with `store_unknown`,
  because its preview would be of another store. It refuses the same way when there is no store in
  that folder: its disk may not be connected. Forever needs no store.
- **Writes the file the gateway reads.** When a running gateway reads another config file, or none,
  nothing is saved, forever included (`other_config`). Name its file with `--config`.
- **Refuses** when `GATEWAY_CAPTURE_KEEP_DAYS` is set (`environment_set`), and when the file is not
  valid or cannot be changed safely (`config_not_editable`, with the line to add by hand). The file
  is left as it was.
- **Reads the store without changing it,** so an older gateway may keep running on it. A store of
  another schema is refused with `store_unreadable`.

With `--json` it writes one document, with `format` `llm-gateway.keep-days` and `version` 1:

| Field | Meaning |
|---|---|
| `format`, `version` | `llm-gateway.keep-days` and `1`. The version changes only if a field changes meaning or goes. |
| `days` | The number in use after the command. `0` is forever |
| `source` | `file`, `environment` or `not_set` |
| `file` | The config file's path, `""` when there is none |
| `running` | Whether a gateway answered on its listen address |
| `gateway_days` | What a running gateway still uses, when it is not `days`. Absent otherwise |
| `gateway_follows_file` | Whether the running gateway takes up the number in `file` by itself. `false` when it reads another file, takes the number from its environment, or is too old to say: restart an older one. Absent when none is running |
| `problem` | Why the number in the file does not count, as when the file ends right after it. Absent otherwise |
| `next_cleanup` | The next cleanup, RFC 3339 in UTC. `null` when it is not known (the gateway is not running) or nothing is deleted by itself |
| `requested_days` | The number asked for. Absent when the command only shows |
| `dry_run`, `saved` | The flag, and whether the file was written |
| `cutoff` | The cutoff of the plan, when one was made |
| `plan` | What the number would delete now: `sessions`, `calls`, `hook_events`, `effects`, `blob_files`, `blob_bytes`, `inline_bytes`, `unindexed`, `interrupted`. `null` unless it was counted |
| `error` | `null`, or `{"code", "message"}` |

Errors are these codes. Exit 2 is for what the person can change, exit 1 for what went wrong
while saving or reading:

| Code | Exit | When |
|---|---|---|
| `usage` | 2 | A bad number or flag, or more than one argument |
| `config` | 2 | The config file is not valid, or `capture.dir` cannot be used |
| `environment_set` | 2 | `GATEWAY_CAPTURE_KEEP_DAYS` is set, and it wins |
| `no_config_file` | 2 | The gateway runs without a config file. Name one with `--config`, or run `gateway install` |
| `config_not_editable` | 2 | The file cannot be changed safely (a flow style, two `capture:` keys, a link, a read-only file). The message has the line to add by hand |
| `confirmation_required` | 2 | The number deletes data, and there is no terminal or `--json`, and no `--yes` |
| `store_unknown` | 2 | The command cannot tell that its preview is of the store the gateway cleans, or there is no store in the folder |
| `other_config` | 2 | The running gateway reads another config file, or none, so it would not use the number |
| `config_changed` | 1 | The file changed since it was read. Nothing was saved |
| `config_busy` | 1 | Another write holds the file. Try again |
| `save_failed` | 1 | The file could not be written. Nothing was saved |
| `store_unreadable` | 1 | The store cannot be read, or it is of another schema. Nothing was saved |

## The store during an upgrade

How the upgrade of a store from an older gateway works, and how long it takes, is in
[capture.md section 8](capture.md#8-upgrading-to-schema-11). This section says what each part answers
while it runs.

**Commands that read the store** answer with the store's error and exit 1, and nothing is read from a
half-upgraded store:

- The [read commands](#read-commands) give `store_old_schema`, with the words `schema older than gateway:
  it is being upgraded now; try again when that is done`.
- `gateway export` and `gateway dump` fail with their store error (`store_unreadable` for export; for dump
  the same words in the log) and exit 1.
- `gateway prune` never upgrades a store. It refuses with `store_unreadable`, and its message says
  `it is being upgraded now` while the upgrade runs, or `start the gateway once to upgrade it` before it.
- `gateway storage` still gives the sizes, with the progress `unknown`.

**The gateway itself** listens only when the upgrade is done. Until then its API, its UI and `/healthz` do
not answer, and `gateway install` waits for it (see [install.md](install.md#upgrading-the-store)).

### Doctor's Store line

`gateway doctor` has a **Store** line, with the id `store` in `--json`. Its detail starts with the folder,
`writable`, and the size and the free space on its disk. What follows says the state of the store:

| Words after the size and free space | Level | Fix it gives |
|---|---|---|
| none | Pass | none |
| under 1 GiB free | Warn | free some disk space: under 1 GiB left |
| `; an older gateway wrote it` | Warn | run gateway install: it upgrades the store |
| `; it is being upgraded right now` | Warn | wait until that is done: the gateway answers after it |
| `; it is upgraded and complete, but its file is not smaller yet` | Warn | restart the gateway: it tries again before it answers; if the free space is short, free some disk space first, about the size doctor names |

**Older calls** is the other line about the store. It never fails; its words are in
[The storage command](#the-storage-command).

### Log lines

The gateway writes these lines to its log while it opens the store. Install shows the same progress on the
terminal instead.

- `upgrading the store: <step>, <percent>, <time> so far`, at info. A line comes when a step starts, then at
  most one every ten seconds. The steps are `step 1 of 4, storing repeated messages once`, `step 2 of 4,
  comparing every call with its old form`, `step 3 of 4, removing the old copies` and `step 4 of 4, making
  the file smaller`. `waiting for another program that is upgrading it` is said while another program holds
  the store. The percentage is there where the step counts its rows.
- `the store is upgraded and complete, but its file could not be made smaller; the next start tries again`,
  at warn, with a `reason`: the free space needed and the free space there is, or the error. The gateway
  serves anyway.
- `cannot open store`, at error, with `key` (`capture.dir`), `path` and `reason`. The upgrade's reasons are:
  - `upgrading the store needs about <size> of free disk space and <size> is free: free some space, then start
    it again. The store was not changed`;
  - `the upgrade of the store stopped: the new list of call <request id> is not its old one (...); nothing was
    changed`, when the comparison finds a difference (it names the call, and nothing of its content);
  - `stopped while the store was being upgraded: nothing was lost, and the next start does it again`, when the
    gateway is stopped during the upgrade.

## The app hook command and the install flags

`gateway app-hook` is run by the hooks of a Claude desktop app session, not by hand. It reads one
hook event from stdin and passes it to the gateway's hooks endpoint, marked as coming from the app.
It proves that the gateway is the real one first. It does nothing when the session is not in the
app or already goes through the gateway.

```sh
gateway app-hook [-url <api url>] [-token-file <abs path>]
```

- `-url` is the API listener's address. The default is the one in the config.
- `-token-file` is the identity token file, given as an absolute path.

It writes nothing to stdout or stderr, whatever happens, and always exits 0, because its output
could reach the model or the user. It has one second in all. It never logs or stores the event
itself. Install writes the hooks that run it; see [Claude app sessions](install.md#claude-app-sessions).

`gateway install` has two flags for this:

- `--app-sessions` records Claude Code sessions in the desktop app, and adds the hooks to your
  Claude settings file.
- `--no-app-sessions` does not record them, and takes the hooks out again.

Without either, install asks once. With `--yes` alone, it leaves recording off the first time, and
keeps the earlier answer after that. The two flags
cannot be used together.

## Every UI feature and its command

Every feature the UI shows or changes is meant to have a command with `--json`, and the rule is
in [ADR 0028](decisions/0028-one-write-route-for-cleanup.md). This table lists each one, and
says where no command exists yet. A new feature is added here with its command.

| What the UI shows or changes | Where in the UI | Command |
|---|---|---|
| Delete data older than N days | Settings → Clean up → **Preview**, **Delete** (`POST /api/prune`) | `gateway prune --older-than <N>d --dry-run --json` to see the plan, `gateway prune --older-than <N>d --yes --json` to delete. Schema and exit codes: [capture.md](capture.md#gateway-prune---json) |
| How long data is kept | Settings → Clean up → **Keep data**, **Save** (`GET` and `POST /api/keep-days`, see [How long data is kept](#how-long-data-is-kept)) | `gateway keep-days [N\|forever] --json`, with `--yes` to save a number that deletes. See [The keep-days command](#the-keep-days-command) |
| How far a running cleanup is | Top bar, Settings → Clean up | None. A cleanup run by command prints its result when it ends |
| Disk use, and older calls being made smaller | Settings → Storage | `gateway storage --json`. See [The storage command](#the-storage-command). `gateway doctor --json` has the Older calls line |
| Theme and style | Settings → Look | None: kept in the browser only (local storage, keys `theme` and `style`) |
| The sessions list | Sessions page | `gateway sessions [--since 7d] [--limit N] [--account <name>] --json`. It has no search and no flags for the other filters; filter its `items` |
| One account's numbers | Sessions page: the account list | `--account <name>` with `gateway sessions`, `gateway tools`, `gateway costs` and `gateway time` |
| Terminal, App or All sessions | Sessions page: the All / Terminal / App switch in the title row, shown when an app session exists (kept in the address) | `--source terminal` or `--source app` with `gateway sessions`, `gateway tools`, `gateway costs` and `gateway time`, with `--json`. Without it, All |
| Where the time went | Sessions page: the chart in the strip (`GET /api/time`) | `gateway time [--since 7d] [--account <name>] --json` |
| The totals of a range | Sessions page: the strip | No command of its own. `gateway sessions --json`, `gateway costs --json` and `gateway files --json` give parts of it |
| Runs not captured | Sessions page: beside the title | `gateway doctor --json` (the Uncaptured runs check counts since the gateway started) |
| Tool stats, for a range or one session | Sessions page: **Tools**. Session page: **Tools** tab | `gateway tools [--since 7d] [--account <name>] --json`, `gateway tools --session <id> --json` |
| Cost by model | Sessions page: **Cost by model** | `gateway costs [--since 30d] [--account <name>] --json` |
| Changed files, and one file's history | **Files** page (`#/files`), **All history** | `gateway files [--since 30d] [--match text] --json`, `gateway files <path> [--diffs] --json` |
| A session's turns | Session page: the turn list | `gateway turns <session-id> --json` |
| Who did what in a session | Session page: **Subagents** | `gateway agents <session-id> --json` |
| The rest of a session: story, **Files**, **Commands**, **Sites** and **Context** tabs, Needs a look, secrets, side calls, the details of a tool call, file or site | Session page | `gateway export -format json -json <session-id>`, with `-diffs` for the diffs. It keeps version 1's grouping, and `needs_look` holds the eight items the page shows |
| Export one session or several | **Export**, **Export selected** | `gateway export [-format markdown\|json] [-diffs] [-o <file>] -json <session-id>...` |
| One model call | Call details, the call's page | `gateway dump <request-id>`. It has no `--json` |
| Calls not tied to a session | `#/ungrouped` | None. `gateway dump` reads one call by its id |
| Connections and files not tied to a session | `#/effects/unassigned` | None |
| Capture health | The red banner | `gateway doctor --json` (the Capture health check) |
| Help | **Help** page | Words only; `gateway help` lists the commands |

The read commands and their options are in [Read commands](#read-commands).

The page's **Export** changes nothing, but its command follows the same rule:
`gateway export --json …` reports a failure as JSON and never reads stdin
([capture.md](capture.md#gateway-export-to-share-one-session)).
