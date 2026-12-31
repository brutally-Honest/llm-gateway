# The Claude desktop app (Code tab)

How the gateway records Claude Code sessions of the desktop app, and which versions that was tested
with. What is recorded is in [What gets recorded](../what-gets-recorded.md); how to turn it on is in
[Install](../install.md). The reasons are in ADRs [0031](../decisions/0031-read-the-clients-session-file.md)
and [0032](../decisions/0032-command-hooks-for-the-desktop-app.md).

Anthropic does not document the session file. A new version can change it without a word, so exact
versions are written down here.

## Tested versions
One row for each test. Add a row, never edit an old one. "Not recorded" means nobody wrote it down.

| Date | OS | Claude app | Claude Code | Gateway | Tested | Result |
|---|---|---|---|---|---|---|
| 2026-12-31 | Linux x86_64 | 20.10192.1 | 2.1.358 | 1.2.0 | hooks, entrypoint, tokens | pass |
| 2026-12-31 | macOS arm64 | not recorded | not recorded | 1.2.0 | hooks, entrypoint, tokens | pass |
| 2026-12-31 | Linux x86_64 | 20.10192.1 | 2.1.358 | 076 branch at 00080fb | hooks, answers, tokens, cost, request, subagent | fail: the subagent's call was not recorded |
| 2026-12-31 | macOS arm64 | 20.10192.1 | 2.1.358 | 076 branch at 00080fb | hooks, answers, tokens, cost, request, subagent | fail: 2 of 5 calls recorded |
| 2026-12-31 | Linux x86_64 | 20.10192.1 | 2.1.358 | 076 branch at f0af9ae | hooks, answers, tokens, cost, request, subagent | pass |
| 2026-12-31 | macOS arm64 | 20.10192.1 | 2.1.358 | 076 branch at f0af9ae | hooks, answers, tokens, cost, request, subagent | pass |

The last tested versions are also in `internal/clients/claudecode/tested.go`. A test fails when this
table has no row for them.

## Hook events and fields
`gateway app-hook` hands on every event as it is. The gateway uses these fields:

| Field | Of | Used for |
|---|---|---|
| `hook_event_name`, `session_id`, `cwd` | all | what happened, in which session and folder |
| `transcript_path` | all | the session file; the newest one counts, since a session can move. When it is not there, the file is looked for by the session's id |
| `prompt` | UserPromptSubmit | the prompt |
| `tool_use_id`, `tool_name`, `tool_input`, `duration_ms` | tool events | the tool call |
| `agent_id`, `agent_type`, `agent_transcript_path` | subagent events | which subagent, and its file; a file no event names is found by the ids in its name |
| `last_assistant_message` | Stop, StopFailure, SubagentStop | the text by which the end of the turn is found at once; without it the calls are taken when the file rests. Shown, without tokens, until then |

The environment has `CLAUDE_CODE_ENTRYPOINT` (`claude-desktop` in the app) and `ANTHROPIC_BASE_URL`.

## Lines and fields of the session file
The session is `<config folder>/projects/<project>/<session>.jsonl`. A subagent has its own file,
`<session>/subagents/agent-<id>.jsonl`. Any line type not listed is passed over.

| Line | Fields read | When something is missing |
|---|---|---|
| `assistant` | `timestamp`, `entrypoint`, `version`, `requestRef`, `wireToolInputs`; in `message`: `id`, `model`, `role`, `content`, `usage`, `stop_reason` | without a time, id, model, content or token counts the format is "not known": no answer, tokens or cost, and the page says so |
| `assistant` with model `<synthetic>` | `isApiErrorMessage`, `apiErrorStatus`, `apiErrorType`, `apiErrorParams` | not an error line: passed over. An error line without a status: a failed call with no status |
| `user` | `timestamp`, `message`, `toolEndsTurn` | the request that needs it is left out. Without `toolEndsTurn` a last reply that is a tool call is taken at the event that ends the turn, or later |
| `api-request` | `id`, `timestamp`, `querySource`, `shapeHash`, `params`, `base`, `keep`, `tail`, `cacheControl` | the call has no request and its start is its last line's time |
| `api-request-shape` | `shapeHash`, `shape` | the request is left out |
| `api-request-blob` | `hash`, `message` | the request is left out |

One reply is several `assistant` lines with the same `message.id`, and each repeats the token
counts: they are one call. Lines with another `entrypoint` than `claude-desktop` are not calls of the
app and are only used to rebuild later requests.

The results of tools that ran at once have a line each and are sent as one message. That message has an
`api-request-blob` line only sometimes; else it is the lines' results joined in their order.

A subagent usually runs in the background: its turn can end after the main agent's, its last reply can
be a call of a tool that hands its report back (`toolEndsTurn`, no text), and its notification can start
another turn. The main agent's last call is then not the one before the first `Stop`.

Text Claude Code adds to a message, a subagent's report among it, is in a reminder tag. The gateway reads
two forms: `<system-reminder>…</system-reminder>` and, with an id that both tags have,
`<system-reminder id="…">…</system-reminder id="…">`.

A rebuilt request does not have what the file leaves out: all headers, the first system block (Claude
Code's billing line), `metadata` and `stream`. The app may also send only the newest messages and
name the rest by an id; the rebuilt request always shows the whole conversation.

## When Claude changes
1. Run the check of [076-code-tab.md](../manual-checks/076-code-tab.md) on each machine. It says pass
   or fail for each part and prints the row for the table above.
2. If a line fails, compare a new session file with the tables above: line types, field names, and
   whether the hashes still match. The made-up file of the last tested version is
   `internal/clients/claudecode/testdata/app-session-<version>.jsonl`; `appsession` in the same folder
   makes it. Never commit a real session file.
3. Change `internal/clients/claudecode/sessionfile.go` and `appsession`, write the new fixture with
   `UPDATE_FIXTURES=1 go test ./internal/clients/claudecode -run Fixture`, and keep the old one readable.
4. Add a row to the table and set the versions in `tested.go`.
