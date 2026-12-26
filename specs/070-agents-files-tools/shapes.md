# JSON shapes of spec 070

The contract the lanes build against. `samples/` holds one example of each. A field written
`x?` is left out when empty. Times are RFC 3339 UTC, durations are milliseconds, `null` means
unknown, never 0. Numbers are computed by the server; the browser only formats.

## Session view (`GET /api/sessions/{id}/view`), additions only
All are left out when a session has none, and always left out of the JSON export (version 1).

`View.agents?: Agent[]`, in order of first call, a parent before its children.

`Agent`: `id`, `hash` (changes when anything in it does), `name`, `type?`, `models?`, `parent?`
(agent id; none = the main agent), `depth` (0 for a child of main), `guessed?`, `tool_id?` (the
Agent call that started it), `turn?` (the turn holding that call), `state` (Mark: running, done,
failed), `from`, `to`, `totals: Totals`, `runs: Run[]`, `hook_tools?: ToolLine[]`.

`Run`: `n` (from 1), `kind` (`task` or `message`), `turn?` (the turn open when it began), `from`,
`to`, `offset_ms` (from the session's start), `run_ms`, `model_ms`, `tool_ms`, `calls`,
`tool_calls`, `failed`, `prompt?` (cut), `answer?` (cut), `prompt_omitted_bytes?`,
`answer_omitted_bytes?`, `steps?: Step[]`.

`Totals`: `calls`, `tool_calls`, `failed`, `run_ms`, `model_ms`, `tool_ms`, `tokens` (the
overview's token line: `input`, `output`, `cache_write`, `cache_read`, `incomplete`, `cost`).

`Overview.split?`: `{ main: Totals, subagents: Totals, agents: number }`; main + subagents is the
session. `Overview.prompts?` counts typed prompts, `Overview.user_commands?` counts `!` commands,
and `Overview.turns` is both together.

`Turn` additions: `kind?` (`command` for a `!` command; `message` for a separate session's
message; none for a typed prompt), `command?: UserCommand`, `agents?: string[]` (ids of the
agents started in it). Steps and counts of a turn are the main agent's only.

`UserCommand`: `text`, `stdout?`, `stderr?`, `waited?` (it reached the agent with what was typed
next; the page says "before this prompt" when that is a prompt), `replied?` (the agent answered
it), `omitted_bytes?` (output the page leaves out). There is no exit code or time: the page says
"not reported".

`Step.reads?: { kind: "report" | "message", agent, name, text }[]`; `text` is the line to show.
`agent` is "" for the notice of a background command. `SideCall.agent?` is the name of the
subagent the call was made for.

`ToolLine.spawned?`: `{ id, name, model?, calls, tool_calls, run_ms, state, cost }` on an Agent
call whose subagent is known. `ToolLine.sub` is no longer set in the view.

`EffectLine.agent?` and `SearchItem.agent?`: the subagent's name.
`CommandsList.yours?: { turn, text, stdout?, stderr? }[]`: the "You ran" list.

The live `view` event gains `agents_order: string[]` and `agents: Agent[]` (only the changed
ones, all when `full`), as `order` and `turns` do.

## Sessions list (`GET /api/sessions`), additions
`list.prompts` counts typed prompts only. `list.user_commands?`, `list.subagents?`.

## Files
- `GET /api/files?since=&q=&limit=&after=` → `{ since, items: FileRow[], total, next_after }`
  `FileRow`: `path` (absolute), `name`, `folder` (home as `~`), `changes`, `sessions`, `last_at`,
  `last_change`. Newest change first, then path.
- `GET /api/files/history?path=&since=&limit=&after=` → `{ path, folder, name, items: Change[],
  next_after }`. `Change`: `effect_id`, `at`, `change`, `size`, `has_diff`, `has_copy`,
  `session_id`, `also_ids?` (the same change as other sessions recorded it). Newest first. The
  diff of a row is the existing `GET /api/effects/{effect_id}/diff`; once `By` is known, that of
  its `credit_id`, which its line counts are of.
- `GET /api/files/by?path=&ids=1,2` (at most 50 ids) → `{ items: By[], pending?: number[] }`.
  `pending` are the ids whose session is still being read: ask for them again. `By`: `effect_id`
  (as asked), `credit_id` (the effect of the session whose tool made it), `label` (the attribution
  label), `session: { id, title }`, `turn?`, `agent?: { id, name }`, `tool?: { id, name }`,
  `added`, `removed`, `lines` (added and removed are known), `has_diff` (`credit_id` has a diff).

## Tools
- `GET /api/tools?since=` → `{ since, sessions, sessions_without_hooks, items: ToolStat[] }`
- `GET /api/sessions/{id}/tools` → `{ session_id, has_hooks, items: ToolStat[], agents:
  { id, name, items: ToolStat[] }[] }`; the first agent has id `""` and is the main agent, and
  the agents add up to `items`.

`ToolStat`: `name`, `kind`, `calls`, `failed`, `timed` (calls with a known time), `approx` (timed
from the gap between hooks), `median_ms`, `longest_ms`, `total_ms` (all three `null` when `timed`
is 0, and for the Agent tool). Most calls first, then name.

## Costs
`GET /api/costs?since=` → `{ since, items: { model, main: Cell, subagents: Cell, total: Cell }[],
total: { main, subagents, total } }`. `Cell`: `calls`, `input`, `output`, `cache_write`,
`cache_read` (the usage counters), `cost` (the usual cost total). Highest cost first, then model.
`total.total` equals `GET /api/today` for the same `since`.

## Commands
With `--json`, one document on stdout: the API's answer with `format` and `version` in front.

| Command | `format` | Body |
|---|---|---|
| `gateway files [--since 30d] [--match text] [--limit N]` | `llm-gateway.files` | `/api/files` |
| `gateway files <path> [--diffs]` | `llm-gateway.file-history` | `/api/files/history`, each item with `by`, and with `--diffs` `diff?`, `diff_truncated?`, `diff_unavailable?` |
| `gateway tools [--since 7d \| --session <id>]` | `llm-gateway.tools` | `/api/tools` or the session's |
| `gateway costs [--since 30d]` | `llm-gateway.costs` | `/api/costs` |
| `gateway sessions [--since 7d] [--limit N]` | `llm-gateway.sessions` | `{ since, items, total }`, items as `/api/sessions`; `pending` marks a row whose facts cannot be read |
| `gateway turns <session-id>` | `llm-gateway.turns` | `{ session_id, title, items: TurnRow[] }` |
| `gateway agents <session-id>` | `llm-gateway.agents` | `{ session_id, title, split, items }`, `split` is `null` when there are no subagents; items as `View.agents` without `steps`, `hook_tools` and `hash` |

`TurnRow`: `n`, `kind`, `title`, `at`, `clock_ms`, `model_ms`, `tool_ms`, `wait_ms`, `counts`,
`agents`, `running`; all from the view's turn.

Every version is 1. `--since` takes whole days (`7d`) or an RFC 3339 time. Errors:
`{ "format": "llm-gateway.error", "version": 1, "error": { "code", "message" } }`, codes `usage`
and `config` (exit 2), `store_not_found`, `store_unreadable`, `store_old_schema`,
`session_not_found`, `file_not_found`, `write_failed` (exit 1). A code is never renamed.
