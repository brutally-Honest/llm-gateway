# Capture

The gateway copies every exchange it proxies on the side: the request and the
response, streams included. It redacts auth from the copy, stores it, and parses it
into canonical events (`request`, `message`, `tool_call`, `tool_result`, `usage`,
`error`). The forwarded traffic is never changed, and capture never fails or delays a
request.

## 1. Where the store lives

The store is one directory, `capture.dir` (env `GATEWAY_CAPTURE_DIR`). It must be an
absolute path: a relative one fails at startup with `invalid value`.

When `capture.dir` is not set, the gateway uses, in this order:

1. `$XDG_DATA_HOME/llm-gateway`, if `XDG_DATA_HOME` is set to an absolute path. A
   relative `XDG_DATA_HOME` is ignored, as the XDG Base Directory spec requires.
2. `$HOME/.local/share/llm-gateway`.

If neither can be resolved, the gateway exits with `invalid value` for `capture.dir`.

The directory is created `0700`, and every file in it is `0600`. The other capture
settings (on or off, queue size, workers, body cap, memory limit) are listed with
their defaults and env names in [`config.example.yaml`](../config.example.yaml).
With `capture.enabled: false` nothing is copied or stored, and the gateway only
proxies.

## 2. What is in it

```
<capture.dir>/
  gateway.db            SQLite database (WAL mode), with gateway.db-wal and -shm
  blobs/ab/<62 hex>     content over 4 KiB, zstd-compressed, named by its sha256
  blobs/ab/<62 hex>.<64 hex>.delta
                        a request body stored as a delta (schema 10, below), named by its
                        sha256 and the sha256 of its full copy
```

`gateway.db` holds three capture tables, listed below. The others, which this page does not
cover, are `hook_events`, `effects` and `effect_snapshots`; `event_content` and
`content_links`, which index the content each call uses; and `prune_marks`, `prune_pending`
and `prune_state`, the cleanup's own. `event_shares`, which says which rows of a call are another call's, is
described with schema 11 below.

- **`exchanges`:** one row per proxied request, keyed by `request_id`, the gateway's
  request ID. It is the `request_id` field of the `request` access line and the
  `X-Request-Id` response header. The row holds the principal (`local`), protocol,
  client and auth kind; the origin (`proxy`, or `session_file` for a call read from a Claude app
  session's file, see the store schema note below); method, path (prefix stripped)
  and query; request and response
  headers as JSON; status; `started_at` and `ended_at` (Unix nanoseconds); `ttfb_ns`,
  the time to first byte as a duration in nanoseconds since `started_at` (not a
  timestamp), NULL when no response headers arrived; the flags `stream`, `truncated`,
  `request_incomplete`, `client_disconnected`, `upstream_aborted` and `gateway_error`;
  the two bodies by content hash; and the parse status `parse`: `ok`, `partial`,
  `skipped`, `unsupported_encoding` or `failed`. `parse` is NULL until the exchange's
  events are stored. It is written with them in one transaction, so it stays NULL, with
  no events, if that write failed (a `capture_failed` line with `stage: store`, see §5);
  the row and raw bodies are still there. A non-streamed reply cut mid-body (the client
  left, or upstream dropped the connection) is `partial`, with the events read before the
  cut, not `failed`.
- **`events`:** the canonical events parsed from each exchange, in `seq` order, with
  their kind, `source` (`request_history` or `response`), `tool_call_id`, content hash
  and a JSON `payload`. Every message in the request history is an event, so each
  exchange shows its full conversation. From schema 11 a call can take its first rows from an
  earlier call of its session instead of storing them again (below, and
  [reading a whole list](#reading-a-whole-list)).
- **`content`:** every stored item, keyed by its sha256 hash. Content of 4 KiB or less
  is inline in the `data` column (`location = 'inline'`); larger content is a blob file
  (`location = 'blob'`).

Two kinds of content share that table:

- **Raw bodies,** exactly as they went over the wire. A gzip body is stored, and
  hashed, still gzip. A body larger than `capture.max_body_bytes` is stored up to that
  cap and the exchange is flagged `truncated`; the client still gets the whole body.
- **Parsed content:** message blocks, tool inputs, tool results, and the system and
  tools arrays. It is hashed in a canonical JSON form, so a message resent on every
  turn, or an unchanged system prompt, is stored once.

Raw request bodies are stored as small deltas against an earlier body of their session (schema 10,
below). Raw response bodies are stored whole.
Nothing is deleted on its own unless you choose how long data is kept. You can also delete old
data by hand; see [section 6](#6-cleanup).

**The store schema is version 11** (`PRAGMA user_version`). Version 11 stores the messages that a call
repeats once. A client sends its whole conversation with every call, so the request history of a call is
often the same as the one of an earlier call of its session. Now a call either has a full list of its own,
or shares rows 1 to `up_to` of one earlier call, named in `event_shares.source`, and keeps only its own rows:
the request (`seq` 0), the answer, usage and everything after the shared run. Only request history that is
equal in every column except `request_id` is shared, and a share is never taken from a call that shares
itself. The source call keeps those rows until the sharing call is deleted or has its own copy. What a call
reads is the same as before ([reading a whole list](#reading-a-whole-list)). The rule for choosing the source,
and the measurements, are in [ADR 0034](decisions/0034-message-rows-stored-once.md). A store from before is
brought to this form by the upgrade in [section 8](#8-upgrading-to-schema-11).

A gateway older than this one cannot open the store after the upgrade. A gateway that knows schema 10 says
`schema newer than gateway (database version 11, gateway knows 10)`. Back up the store first
([section 7](#7-back-up-the-store)), then start the new version, and do not run an older one against the
store again.

**The store schema is version 10** (`PRAGMA user_version`). Version 10 stores a request body over
4 KiB as a delta where it can. A delta is zstd data that needs one earlier full copy of the same
session as its dictionary. Its file is `blobs/ab/<62 hex>.<64 hex>.delta`: the body's hash, then
the full copy's. The row's `content.base` names the full copy, and it is NULL for a full copy,
which keeps the plain file name. `content.hash` is still the sha256 of the whole body, and
`content.size` its whole size. Migration 10 rewrites no row. It adds the table `whole_bodies`, which
lists the request bodies that are, or stay, whole, so the conversion does not look at them again.
The rule for choosing a full copy, and why a body is stored whole, are in
[ADR 0033](decisions/0033-request-bodies-as-deltas.md).

Request bodies stored before the upgrade are converted in the background, newest sessions first,
one at a time, while the gateway serves calls. Progress is in `gateway storage`, in Settings →
Storage, and in the **Older calls** line of `gateway doctor`. Nothing needs to be done by hand.
The job stops cleanly at shutdown and goes on at the next start, because the rows say what is left.
When less than 1 GiB is free, or a write runs out of space, it waits and looks again a minute later,
and logs that once. After any other error it tries again in an hour.

A gateway that knows only schema 9 cannot open the store after this upgrade. Version 1.3.0, which
knows schema 9, logs `cannot open store` with the reason `cannot open or migrate`. Its read
commands, such as `gateway sessions`, say `schema newer than gateway (database version 10, gateway
knows 9)`. Back up the store first ([section 7](#7-back-up-the-store)), then start the new version,
and do not run an older one against the store again.

**The store schema is version 9** (`PRAGMA user_version`). Version 9 adds an `origin` to each
call, `proxy` for a call that went through the gateway or `session_file` for a call read from a
Claude app session's file (see [architecture.md](architecture.md#a-claude-app-session)). Calls stored
before 1.3.0 are all `proxy`, and nothing else in them changes. Version 9 also adds the
provider's reply id, which keeps one call from being stored twice, and two tables for the app
sessions: how far each session file was read, and when a cleanup last removed a session's calls.
A call that a cleanup removed does not come back from its file. The change is made when the
gateway starts. A gateway older than 1.3.0 cannot open the store after this upgrade. It
does not start: version 1.3.0 and older say only `cannot open or migrate` in the log, later ones say
that a newer gateway wrote the store, which schema it has, which they know and what to do, in the log
and in `gateway doctor`. The read commands, such as `gateway sessions`, say `schema newer than gateway`. Back up the store first
([section 7](#7-back-up-the-store)), then start the new version, and do not run an older one
against the store again.

**The store schema was version 8** (`PRAGMA user_version`). Version 8 adds
`hook_events.duration_ms`, the run time a hook reports for a tool call. It is NULL on rows
stored before 1.2.0 and on hooks that send none. It also adds a partial index on
`effects` for file changes, which a file's history across sessions reads. The change is made
when the gateway starts. A gateway older than 1.2.0 cannot open the store after this upgrade: it
refuses with `schema newer than gateway`. Back up the store first
([section 7](#7-back-up-the-store)), then start the new version, and do not run an older one
against the store again.

**Who sent a call.** Each call's agent is read from its stored request headers when a view is
built. `X-Claude-Code-Agent-Id` names the subagent that sent it, and
`X-Claude-Code-Parent-Agent-Id` the subagent it was started under. Nothing new is written for
this, so sessions stored before 1.2.0 are split too. A call with no such header, from an older
Claude Code, follows the older text rules, and a subagent found that way is marked as guessed.
With `CLAUDE_CODE_GATEWAY_HINT_HEADERS=1` (set by `gateway install`, see
[claude-code.md](clients/claude-code.md#save-the-printed-settings-file)), Claude Code also
sends `X-Claude-Code-Request-Class`. The gateway reads that class: `main`, `subagent` and
`workflow` for an agent's own calls, and `auxiliary` (a helper call) or `compaction` for side
calls. A class decides a side call before the text rules do. The variable also makes Claude
Code send the agent type, the prompt id and the previous tool durations. The gateway stores
those headers as sent and does not read them. Without the variable, side calls are recognised
by their text alone.

**`!` commands.** A `!` command you ran reaches the gateway as text inside a request, with its
output. Claude Code does not send its exit code, its start time or its duration, so the gateway
never stores them. The pages and the commands say "not reported" for each.

### Connections not tied to a session

A network connection that no session claims is kept with no session. The web UI groups
these by host and port. The mark for the client's own traffic (`harness` in the API) is worked out
when a page is read, from the client profile's attribution rules. It is never stored, so
changing a rule changes the label on rows already captured. How the page shows them is in
[ui.md](ui.md#what-is-not-tied-to-a-session). The rule that links a connection to a session is in
[what-gets-recorded.md](what-gets-recorded.md#several-sessions-at-once).

## 3. What is redacted, and what isn't

Redacted in the stored copy (the value becomes `[REDACTED]`, the header name is kept):

- the headers `Authorization`, `Proxy-Authorization`, `Cookie`, `Set-Cookie` and
  `X-Gateway-Key`, in both directions;
- the headers each protocol adapter declares: Anthropic declares `x-api-key`;
- the query parameters each protocol adapter declares as secret. Anthropic declares
  none.

Not redacted: request and response **bodies** are stored as sent. A secret inside a
prompt, a tool input or a tool result (an agent that read a `.env` file, say) is in the
store in plain text, protected only by the `0700`/`0600` permissions. Anyone who can
read `capture.dir`, a backup of it or a `gateway dump` output can read it. The
decision and its reasons: [ADR 0005](decisions/0005-secrets-in-captured-content.md).
The session page points out many such captures under "Needs a look": see
[Secret alerts](#secret-alerts).

No log line carries a header value, a body or a query string.

### Secret alerts

A session that touched a secret says so under "Needs a look", with what it was and where:
"Read .env", "turn 3". These items come first in the list. They only add a pointer. They
change nothing about what is stored, forwarded or shown elsewhere
([ADR 0005](decisions/0005-secrets-in-captured-content.md)): a prompt, a command or a tool's
output is shown as before. An alert never shows a value, or any part of one. A path that
itself holds a secret value is shown as "a secret file".

**Secret files**, by path:

- `.env` and `.env.*`, but not `.env.example`, `.env.sample` or `.env.template`
- `*.pem`, `*.key`, `*.p12`, `*.pfx`, `*.keystore`
- `id_rsa*`, `id_ed25519*`, `id_ecdsa*`
- `.aws/credentials`, `.netrc`, `.npmrc`, `.pypirc`, `.git-credentials`
- `kubeconfig`, `.kube/config`
- `credentials.json`, `service-account*.json`

`id_rsa*`, `id_ed25519*` and `id_ecdsa*` also match the `.pub` half, which is not secret.
To stop that, set `ignore_paths: ["*.pub"]`.

A file is pointed out when a file or search tool names it, when a Bash command names it (the
item shows the file, never the command), or when a file change or read is seen on it. Files
are found only for a client whose tool calls the gateway can read (Claude Code today).

**Attempts.** A tool call that did not go through touched nothing. It is listed on its own, as
information: "Tried to read .env (blocked)". The sessions list counts it in its "! secrets" mark, and
the hover names it apart from a secret touched. The word at the end says why:

- `blocked`: the call was denied or never ran, or its output says the file was not allowed
  ("cat: .env: Operation not permitted"), as a sandboxed command's does. This also holds when
  the command as a whole succeeded, as in `cat .env | head`.
- `failed`: the call ran and ended in an error, for example because the file does not exist.
- `no result yet`: nothing says how the call ended.

For a Bash command the item always says "read", whatever the command does with the file. A
change seen on the file still counts as a touch, also when the command then failed. A sandbox
that hides a file without an error looks like a normal run, so that is listed as a touch.

**Secret values**, by key format, in your prompts and in tool output: Anthropic, OpenAI,
GitHub, GitLab, Slack, Stripe and AWS keys, private key blocks, and JWTs. AWS's documented
example keys (ending `EXAMPLE`) are left out. Values are found for any client. A value in tool
output always counts, also when the call was blocked or failed.

**Not pointed out:**

- a value in a model's reply, a system prompt or a tool's input;
- a subagent's prompt, which the model wrote (its tool results are still checked);
- generic rules such as `password=`, or random-looking text;
- whether a key is live. Nothing is sent anywhere to check.

So no alert does not mean no secret.

**Settings** are under `capture.secret_alerts`. The alerts are on without any.

| Setting | What it does |
|---|---|
| `enabled` | `false` turns the alerts off: no text is scanned and no item is made. |
| `extra_paths` | More secret files. |
| `ignore_paths` | Paths never to point out. They win over every other rule. |
| `extra_patterns` | More key formats: a name to show (up to 40 characters) and an RE2 expression that does not match the empty text. |

A path is written in one of these forms. `secrets.yaml` or `*.vault` is a name, matched in
any folder. `a/b` matches the end of a path. `/abs/path` and `~/path` match that path.
`private/`, with a slash at the end, means every file under that folder. A path cannot hold
a comma.

```yaml
capture:
  secret_alerts:
    extra_paths: ["secrets.yaml", "private/"]
    ignore_paths: ["*.pub"]
    extra_patterns:
      Acme token: 'acme_[A-Za-z0-9]{32}'
```

The first three can also be set by environment variables, named in
[config.example.yaml](../config.example.yaml); `extra_patterns` is set in the file only. A
bad path or pattern stops the start, with an error that names the key and the line, never
the value.

**Old sessions.** After an upgrade, or a change to these settings and a restart, sessions
already stored get their alerts from a background pass after the next start, or when a
session is opened, if that is sooner.

## 4. How to inspect it

### `gateway dump` first

`gateway dump` prints one exchange. It finds the store through the same config file
and env vars as the gateway, and it only reads: it never creates the store and never
writes `gateway.db` or a blob. It works while the gateway is running.

```sh
make build
bin/gateway dump -last                 # the most recent exchange
bin/gateway dump <request-id>          # one exchange, by its request ID
bin/gateway dump -raw <request-id>     # bodies as stored, still encoded
bin/gateway dump -config ./config.yaml -last
```

The output is, in order:

1. the exchange row, as one JSON line;
2. `== request body` and `== response body`. A body sent with `Content-Encoding`
   (`gzip`, `deflate`, `br`, `zstd`) is decoded unless `-raw` is given, and the header
   line says what was decoded. An encoding the gateway can't decode is printed raw,
   with a notice on the header line;
3. `== events`, then one JSON line per canonical event, content hashes included.

A missing store or an unknown request ID exits `1` with the reason.

### `gateway export` to share one session

`gateway dump` shows one exchange. To hand over or archive a whole session without the
store, `gateway export` writes it as Markdown. It is built from the same server-side
session view the web page shows, so its turns, tool calls, file effects and network rows
match the page. It holds the story only: no raw request or response bodies. Like `dump`,
it opens the store read-only and works while the gateway is running.

```sh
bin/gateway export <session-id>                  # Markdown to stdout
bin/gateway export -o session.md <session-id>    # to a file
bin/gateway export -config ./config.yaml -o session.md <session-id>
bin/gateway export -format json -o session.json <session-id>
bin/gateway export -diffs -o session.md <session-id>
bin/gateway export -o three.md <id-1> <id-2> <id-3>   # several sessions in one file
```

Several ids (up to 20; a repeated id counts once) give one file with every session, in the
order given: the same file the sessions list's **Export selected** downloads. With one id
the output is the single-session export, unchanged. More than 20 ids is a usage error.

`-format` is `markdown` (the default) or `json`; any other value is a usage error. `-diffs`
adds the file diffs, and is off by default. With neither flag the output is byte-identical
to the Markdown the command wrote before these flags existed. The page's **Export**
button and the command share one rendering path, so the same session and options give the
same bytes.

With `-diffs`, the export reads the stored copies from before and after each file change
and writes a diff for each. A copy that is missing, binary or too big is written into the
file with the reason, so no change is skipped silently. The diff text is capped at 4 MiB per
export, and the file says when the cap was hit. The statuses and the limits are in
[reference.md](reference.md#diffs), the JSON layout (format `llm-gateway.session-export`, version 1)
under [JSON format, version 1](reference.md#json-format-version-1).

The session id is the one in the page's address, `#/sessions/<id>`. Flags may come
before or after it. With `-o` the file is created with mode `0600` and the command
refuses, exit `1`, if the file already exists; it never overwrites. An unknown id exits
`1` and names the id. A model with no price shows its cost as `unknown`. The command's
own messages go to stderr, so `> file` holds only the document. If some stored content
could not be read (a blob that is gone), the export says so near the top, a warning is
logged, and the exit code is still `0`.

The file opens with a warning because it holds prompts, replies and tool output as sent,
secrets included. Nothing is redacted (ADR 0005), so treat it like the store itself.

The command never reads stdin, so it never waits for input, with or without a terminal.
For a script or an agent, `--json` reports a failure as one JSON document on one line on
stdout, and keeps the log line on stderr; a success writes the export exactly as without it.

```json
{"schema":"llm-gateway.export-error","version":1,"error":{"code":"session_not_found","message":"session not found","session":"<id>"}}
```

| Exit | `error.code` | When |
|---|---|---|
| 0 | none | The export was written. |
| 2 | `usage` | A bad flag or `-format`, no id, or more than 20 ids. |
| 2 | `config` | The config or `capture.dir` is not usable; the reason is on stderr. |
| 1 | `store_not_found` | No store in `capture.dir`. |
| 1 | `store_unreadable` | The store cannot be read. |
| 1 | `session_not_found` | An id names no session; `error.session` is that id. |
| 1 | `file_exists` | `-o` names a file that exists. Nothing is overwritten. |
| 1 | `write_failed` | The `-o` file cannot be created or written. |

### `sqlite3` second

Open the database read-only. The gateway can keep running. Use your `capture.dir`:

```sh
sqlite3 -readonly /path/to/capture.dir/gateway.db
```

If `capture.dir` is set in neither the config file nor the environment, this resolves
the default from §1 (it assumes `XDG_DATA_HOME` is unset or absolute):

```sh
sqlite3 -readonly "${GATEWAY_CAPTURE_DIR:-${XDG_DATA_HOME:-$HOME/.local/share}/llm-gateway}/gateway.db"
```

The last 20 exchanges, newest first:

```sql
select request_id,
       datetime(started_at / 1000000000, 'unixepoch') as started,
       method, path, status, client, stream, truncated, parse
from exchanges
order by started_at desc
limit 20;
```

Tool calls and their results, in order, with who ran each tool:

```sql
select request_id, seq, kind, source, tool_call_id,
       json_extract(payload, '$.executed_by') as executed_by
from events
where kind in ('tool_call', 'tool_result')
order by request_id, seq;
```

The query above lists each stored row under the call that stores it. A call that shares rows (schema 11) finds
the others under its source call; [reading a whole list](#reading-a-whole-list) gives all of a call's rows.

A hash in `content_hash`, `request_body` or `response_body` points at a `content`
row. Inline content is in its `data` column; a blob is at
`blobs/<first two hex digits>/<the rest>`, and `zstd -dc <file>` prints it. A delta (a file named
`<hash>.<hash>.delta`, whose row has a `base`) needs its full copy as dictionary, so `zstd -dc` cannot
print it. `gateway dump` reads it.

### Reading a whole list

The conversation of one call, in `seq` order, is what `gateway dump` and the pages read. This query gives
it, shared rows included, for the call `'<request-id>'`:

```sql
select seq, kind, source, tool_call_id, content_hash, payload
from events
where request_id = (select source from event_shares where request_id = '<request-id>')
  and seq between 1 and (select up_to from event_shares where request_id = '<request-id>')
union all
select seq, kind, source, tool_call_id, content_hash, payload
from events
where request_id = '<request-id>'
order by seq;
```

A call that shares nothing has no rows in the first part, and the second part gives all of its rows.

## 5. When the store fails

Capture never fails a request. What happens depends on when the store fails:

- **At startup.** If the store can't be created, opened or migrated, the gateway
  exits `1` before it listens, with a `cannot open store` line that names the path and
  a reason (for example `permission denied` or `not a directory`). When a newer gateway wrote
  the store, the reason has both schema numbers: install the newer version again, or put a copy
  from before the upgrade back ([section 7](#7-back-up-the-store)). An upgrade can stop the start too; its
  reasons are in [section 8](#8-upgrading-to-schema-11). The gateway never starts with
  capture silently off; set `capture.enabled: false` to run without it.
- **At runtime.** A failed write (a locked or read-only database, a full disk) is
  logged per exchange as `capture_failed` with the `request_id` and `stage: store`.
  A body that can't be parsed is logged the same way with `stage: parse`, and its raw
  bodies stay stored. The request is unaffected either way.
- **Deleted or replaced database.** If `gateway.db` is deleted or replaced while the
  gateway runs, it logs `store file deleted or replaced; restart the gateway to resume
  capture` once, with the path. Capture stays off for the rest of the run: every later
  exchange gets a `capture_failed` line, and the gateway never recreates or reopens
  the database. **Restart the gateway to resume capture.**
- **Unreadable directory.** If the gateway can no longer check the database file (for
  example after `chmod 000` on `capture.dir`), it logs one `store file unreadable`
  warning and keeps trying each write; writes that need a new blob file fail with
  `capture_failed`.

The `request` access line says what happened to each exchange's copy in its `capture`
field: `queued`, `dropped_queue_full` (the queue was full), `dropped_memory` (the
in-flight copies hit `capture.memory_limit`) or `off`. On shutdown the queue is drained
on a budget of its own (another `shutdown_timeout`) once in-flight calls have finished
or been cut, and one `capture stopped` line reports what was left undrained, every drop
and failure count, and `memory_peak_bytes`.

## 6. Cleanup

The store keeps everything until a cleanup deletes it. A cleanup deletes whole sessions older
than N whole days, with the calls, hook events, effects and content that go with them. It is
safe to run while the gateway runs, and capture keeps working during it.

**How long data is kept.** One key, `capture.keep_days` in the config file, holds the number.
Without it, nothing is deleted: that is forever, and it is the default. Three ways set the
number. Each one writes that same key:

- **Settings page.** Under **Clean up**, pick **For a time** and a number of days, then press
  **Save**. **Forever** turns the cleanup off. See [ui.md](ui.md#storage-and-cleanup).
- **Command.** `gateway keep-days 30` sets it, and `gateway keep-days forever` turns it off.
  It works while the gateway runs or is stopped. See
  [the keep-days command](reference.md#the-keep-days-command).
- **By hand.** Set `keep_days` under `capture:` in the config file, a whole number from 1 to
  36500. Any other value is a config error. Put a `#` in front of the line to keep everything.

Install asks for the number when it writes a new config. Enter takes 30. An existing config is
never changed by install. See [install.md](install.md#keeping-data).

**When a change takes effect.**

- **Save and delete** on the page deletes at once. The progress shows in the top bar.
- A number saved on the page is used at once. A number from the command, or from a change by
  hand, is used by the running gateway within about a minute. It deletes at the next daily
  cleanup, not at once. A stopped gateway uses the number when it starts.
- The daily cleanup reads the number again just before it runs. A change that is only seconds
  old can stop it, or make it delete less, but never more.
- **Forever** puts a `#` in front of the line (`# keep_days: 30`). The number stays in the file,
  so the next number takes the same line back.

**A file that does not count.** A file that is missing, empty, cut off in the middle of the
number, or not valid never counts as a new number. The gateway keeps the last good number, and
its log says why. If there has never been a good number, nothing is deleted. A change by hand
that would start deleting is logged with its number.

**End the last line.** When the file ends right after the number, with no line ending, the number
may be cut off: `3` can be the start of `30`. Such a number never starts a deletion and never makes
one bigger, also when the gateway starts on it. `gateway keep-days` then shows the problem. Press
Enter at the end of that line, or save the number with the page or the command, which end the line.

**A clock that jumps ahead.** When the computer's clock is set ahead by more than 5 minutes while
the gateway runs, every session looks old. The daily cleanup then waits, and the log says so. It
goes on when the clock is right again, or after 24 hours with the new time. A clock that is
already wrong when the gateway starts is not noticed.

**The variable wins.** When `GATEWAY_CAPTURE_KEEP_DAYS` is set, the number is the variable's.
The page and the command change nothing, and the page's row says why. Change the variable where
it is set, and restart the gateway.

**An upgrade never starts deleting.** An install with no `keep_days` keeps everything until a
person picks a number.

**Deleting is final.** A session goes whole, by its last activity, and cannot be brought back.
Every way below uses the same rules.

**Running a cleanup.** There are three ways to run one:

- **Command line.** `gateway prune --older-than 30d` prints the cutoff and what would go,
  then asks `Delete? [y/N]`. Add `--dry-run` to see the plan and change nothing, or `--yes`
  to skip the question. Without a terminal it refuses at once, and never waits for input,
  unless you give `--yes` or `--dry-run`. After a cleanup it prints what was deleted, the
  space given back to the disk, the space free inside the database, and the time taken.
  `--json` gives the same as one JSON document, for scripts and agents (see
  [below](#gateway-prune---json)).
- **Web UI.** The **Clean up** section of the Settings page previews and deletes the same way. See [ui.md](ui.md#storage-and-cleanup).
- **On a schedule.** The gateway runs the cleanup for the number in use: one minute after it
  starts, then every 24 hours, and it logs what it deleted. With forever, or no number, nothing
  runs on a schedule.

**What goes.** The rules are the same in all three ways.

- A session goes whole or not at all. Its last activity decides: its latest call, hook
  event, or file or network change. A session that started long ago but was active after
  the cutoff stays whole, with its old calls.
- Activity exactly at the cutoff stays.
- A call, hook event, or file or network change with no session goes by its own time.
- Shared text (prompts, replies, file copies) is deleted only when nothing left refers to
  it. A prompt that a kept session still uses stays.
- A call whose rows a kept call still shares stays until that call is gone. Within a session
  the newer calls go first.
- A call that a cleanup removed from a Claude app session does not come back when that
  session's file is read again, even though the file still holds it.
- You choose only the age. There is no way to delete one session by name.

**Space.**

- Blob files (large bodies and file copies) are deleted at once, so their space goes back
  to the disk right away. The exception is a full copy that a kept call's delta still needs: it stays
  until its last delta goes, and goes with it.
- The database file does not shrink. Freed pages stay inside it, and new captures reuse
  them. The command and the UI report this as "free inside the database".
- Deleted text is overwritten with zeros in the database pages the cleanup writes. Older
  copies can remain in the WAL file until SQLite overwrites that part of it. Blob file
  blocks stay on the disk until the file system reuses them.
- The WAL file may stay large until SQLite checkpoints it.
- To shrink the database file, stop the gateway, wait until it is gone (steps 1 and 2 of
  [Back up the store](#7-back-up-the-store)) and run
  `sqlite3 <capture.dir>/gateway.db VACUUM`. This is optional. The cleanup never does it,
  because it would lock the store for a long time.

**Sessions of any size go, and never show half deleted.** The cleanup first hides an old
session in one short step. From then on no page, total, search, export or dump shows any of
it, and the cleanup deletes its rows in small steps while capture goes on. If the session is
used again after it was hidden, its new calls are kept and shown, and they share no rows with the
hidden calls; only its old rows go.

**A stop in the middle is safe.** After a crash or Ctrl-C, a hidden session stays hidden.
The store opens as before, and the next cleanup, with any N, finishes the job.

**Upgrading to schema 7.** Schema 7 (spec 061) added indexes, and small tables for the cleanup.
It only changes the schema, so the gateway starts as fast as before
(14 ms on a 4 GB store). About 10 seconds after start, the gateway indexes the calls it
stored before the upgrade, in the background and in short steps, while it serves: about 3
minutes for 3,500 long calls, adding under 1% to the database. Until that is done, a cleanup
preview says how many calls its space estimate leaves out, and a cleanup indexes them first.
Once this version has opened a store, an older gateway refuses to open it, with
`schema newer than gateway`. Restart the gateway after upgrading, before you clean up:
while an older gateway from before the upgrade still runs, the cleanup refuses and says so.

### `gateway prune --json`

For a script or an agent. `--json` writes exactly one JSON document, on one line, on stdout,
whatever happens: the plan of a dry run, the result of a real run, or the error (the example
below is wrapped to fit). Log lines
still go to stderr. `--json` never asks: a real run needs `--yes`, with or without a
terminal, and without it the command refuses at once.

```sh
gateway prune --older-than 30d --dry-run --json   # the plan; nothing changes
gateway prune --older-than 30d --yes --json       # delete, then the result
```

```json
{"schema":"llm-gateway.prune","version":1,"dry_run":true,"days":30,
 "cutoff":"2026-11-21T10:00:00.123456789Z","store":"/home/me/.local/share/llm-gateway/capture",
 "store_found":true,
 "plan":{"sessions":6,"calls":1011,"hook_events":3,"effects":0,"blob_files":0,"blob_bytes":0,
         "inline_bytes":562380,"unindexed":0,"interrupted":false},
 "result":null,"error":null}
```

| Field | Meaning |
|---|---|
| `schema`, `version` | Always `llm-gateway.prune` and `1`. The version changes only if a field changes meaning or goes; new fields may be added. |
| `dry_run` | `--dry-run` was given. |
| `days`, `cutoff` | The age asked for, and the cutoff it gives (RFC 3339, UTC): activity before it goes. Absent if the flags were refused. |
| `store`, `store_found` | The capture folder, and whether it holds a store. No store is not an error: nothing to clean up, exit 0. |
| `plan` | What would go: `sessions`, `calls`, `hook_events`, `effects`, `blob_files`, `blob_bytes` (back to the disk), `inline_bytes` (freed inside the database), `unindexed` (calls the byte estimate leaves out), `interrupted` (an earlier cleanup stopped before its end; this one finishes it). `null` if the command stopped before counting. All zero and `interrupted` false: nothing older, exit 0. |
| `result` | What was deleted: `sessions`, `calls`, `hook_events`, `effects`, `content_rows`, `blob_files`, `blob_bytes`, `inline_bytes`, `free_bytes` (free inside the database after the run), `duration_ms`. `null` for a dry run, for nothing older, and when the run did not start. A run that stopped part way has both a `result` (what is deleted) and an `error`. |
| `error` | `null` on success, else `{"code": …, "message": …}`. Match on `code`; the message is for people. |

Exit codes and error codes:

| Exit | `error.code` | When |
|---|---|---|
| 0 | none | Success: deleted, dry run, nothing older, or no store. |
| 2 | `usage` | A bad flag or `--older-than`. Nothing was read or changed. |
| 2 | `confirmation_required` | A real run without `--yes`, with no terminal or with `--json`. Nothing was read or changed. |
| 2 | `config` | The config or `capture.dir` is not usable; the reason is on stderr. |
| 1 | `store_unreadable` | The store is there but cannot be read or opened. |
| 1 | `plan_failed` | Counting what would go failed. Nothing was changed. |
| 1 | `prune_running` | Another cleanup runs on this store (the page's, the schedule's or another command's). Try again when it ends. |
| 1 | `older_writer` | A gateway older than this one still writes to the store. Restart it with this version. |
| 1 | `interrupted` | Stopped (Ctrl-C, SIGTERM) between two steps. `result` says what is deleted; run the same command again to finish. |
| 1 | `prune_failed` | The cleanup stopped on an error. `result` says what is deleted; no session is half deleted, and the next run finishes the rest. |

Without `--json` the exit codes are the same, and the text goes to stdout and stderr as
described above.

## 7. Back up the store

Make a copy before every upgrade of the store. Neither install nor the gateway makes one for you, and
the upgrade to schema 11 ([section 8](#8-upgrading-to-schema-11)) cannot be undone by the gateway.

A copy is whole only if nothing writes to the store while it is made. Close every `claude`
started through the gateway first: its calls fail while the gateway is stopped. Then run these
steps in one terminal.

1. **Stop the gateway.**

   ```sh
   systemctl --user stop llm-gateway.service         # Linux
   launchctl bootout gui/$(id -u)/dev.llm-gateway    # macOS
   ```

2. **Wait until it is gone** (Linux and macOS). On macOS the stop command returns while the
   gateway is still writing its last captures. This waits up to 60 seconds:

   ```sh
   for i in $(seq 60); do pgrep -u "$(id -u)" -x gateway >/dev/null || break; sleep 1; done
   pgrep -u "$(id -u)" -x gateway && echo "still running: do not copy yet" || echo "stopped: go on"
   ```

   On "still running", the number above it is the process id: another gateway or a `gateway`
   command that still works. Stop it, or let it finish, and run this step again.

3. **Copy the whole folder**, not only `gateway.db`: the newest rows can still be in
   `gateway.db-wal`. Set `STORE` to your `capture.dir` if you changed it:

   ```sh
   STORE="${GATEWAY_CAPTURE_DIR:-${XDG_DATA_HOME:-$HOME/.local/share}/llm-gateway}"
   BACKUP="$HOME/llm-gateway-backup-$(date +%Y%m%d-%H%M%S)"
   cp -Rp "$STORE" "$BACKUP"
   ```

4. **Check the copy.** It must print `ok`; on a store of several GB this can take minutes.
   It checks the database, not the blob files. On anything else, delete the copy and start
   again from step 2:

   ```sh
   sqlite3 "$BACKUP/gateway.db" "PRAGMA integrity_check"
   ```

5. **Start the gateway again.**

   ```sh
   systemctl --user start llm-gateway.service                                       # Linux
   launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/dev.llm-gateway.plist    # macOS
   ```

The backup holds your prompts and replies as plain text, like the store itself. To go back to
it, do steps 1 and 2, move `capture.dir` aside, copy the backup into its place and start the
gateway.

## 8. Upgrading to schema 11

A store of schema 10 or older is upgraded the first time a gateway of this version opens it. `gateway install`
does this before it writes any file, with the service stopped ([install.md](install.md#upgrading-the-store)).
If you install with `--no-service`, the gateway's start does it instead, before the gateway listens, and
its log shows the progress. It first looks whether its address is free: with another gateway on it, it stops
and leaves the store alone, because the running one would lose calls meanwhile. A new store has nothing to upgrade. Make a copy first ([section 7](#7-back-up-the-store)).

**What it does.** Four steps. The progress says which one it is on, how far, and the time so far, for example
"step 2 of 4, comparing every call with its old form, 40%, 12s so far".

1. **Storing repeated messages once.** Each call's list is stored again, session by session in time order,
   by the rules of [ADR 0034](decisions/0034-message-rows-stored-once.md).
2. **Comparing every call with its old form.** The whole list of every call is read back and compared, column
   by column, with the rows it had. A difference stops the upgrade, names the call, and changes nothing.
3. **Removing the old copies.** When every call is the same, the old rows are removed. Steps 1 to 3 are one
   transaction: a stop before its end leaves the store as it was.
4. **Making the file smaller.** The database is written again into a new file, which is then put in place. This
   gives back the space of the old rows. It comes after steps 1 to 3 and can fail or stop without harm: the store
   is then upgraded, the file is still large, and the next start tries again.

**Free space.** The upgrade checks the free space on the store's disk before each large step. Before step 1 it
needs about the size of the new rows, plus twice the size of the database after the upgrade and 16 MiB. Step 4
needs about twice the size of the database, plus 16 MiB. The figures are a guess on the safe side. With too little
space the upgrade does not start, the store is not changed, and the message says how much is needed. Install
checks the first figure before it stops anything, and asks for 64 MiB more for the files it writes after.

**Temporary files.** While the upgrade runs, SQLite's temporary files are in the store's folder, not in `/tmp`,
because `/tmp` can be a small disk or a memory disk. Leftovers of a stopped upgrade are removed at the next start.

**Stops.** Ctrl+C, a shutdown, a crash or a full disk during steps 1 to 3 leaves the store as it was. The next
start does the upgrade again from the beginning. During step 4 the store is already upgraded, and the next start
finishes the file. A second program that opens the store waits for the upgrade, and the commands that read it
say that it is being upgraded ([reference.md](reference.md#the-store-during-an-upgrade)).

**Time.** On a made-up store of 4.0 million rows, the upgrade took 45 to 54 seconds on the test machine. The figures
are in [ADR 0034](decisions/0034-message-rows-stored-once.md).

**Afterwards.** The rows a call reads are the same as before ([reading a whole list](#reading-a-whole-list)), and
the file is smaller. An older gateway cannot open the store ([section 2](#2-what-is-in-it)).
