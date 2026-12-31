# 076 research

## Decisions
- **D1** (2026-12-31) — The request is rebuilt and stored: 13 of 13 real requests matched (Notes, "Can
  the request be rebuilt?").
- **D2** (2026-12-31) — A rebuilt request needs every message to match the SHA-256 the file gives for it.
  One that does not match is a missing piece, and the call has no request.
- **D3** (2026-12-31) — `internal/sessionfile` reads files (paths, limits, offsets, retries) and knows no
  client; what a line means is in `internal/clients/claudecode/`. → ADR-0031
- **D4** (2026-12-31) — A call from a file becomes a `core.Exchange` and goes through the protocol's own
  parser, so there is one way from a body to events. Its origin is `session_file`. → ADR-0031
- **D5** (2026-12-31) — An app session is one with a row in `session_sources`, written with its first app
  hook. A session that ran in both is App: each session counts once, so Terminal and App add up.
- **D6** (2026-12-31) — A cleanup raises a time in `session_sources` before which no call of that session
  is taken from its file. The row stays after the cleanup: a session id and times, no content.
- **D7** (2026-12-31) — "Before the install" is before the first app hook this store ever got. Calls made
  while the gateway was stopped are after it, so they are taken from the file.
- **D8** (2026-12-31) — A call is taken only when it is whole: a later request or call follows it, or the
  turn has ended. Its blocks are written one by one while its first tools already run.
- **D9** (2026-12-31) — The allowed folders come from the gateway's own setup, not from the hook's path.
- **D10** (2026-12-31) — How far a file was read is kept by session and agent, not by path, with a hash
  of the bytes before that place: a moved file goes on, a replaced one starts again.
- **D11** (2026-12-31) — A missing HTTP status is stored as 0, which readers already show as "—".
- **D12** (2026-12-31) — The request and response of a file call are kept as JSON bodies like any other,
  so search, export, dump and cleanup need no second way.

## Notes
### Can the request be rebuilt? (2026-12-31)
Yes, in content. Claude Code 2.1.358 on Linux x86_64, run with `claude -p` through a throwaway gateway
and compared with the bodies it captured: first calls, calls after a tool result, second and third
prompts of a resumed session, and subagents. 13 of 13 are equal as JSON after what is listed here.

- A request is `shape` (`system`, `tools`), `params` without `betas`, and as messages the first `keep`
  of the request `base` followed by `tail`. `keep` counts all messages of the base, its own kept ones
  included.
- `hash` is SHA-256 of the message as compact JSON with sorted keys. `shapeHash` is the same of `shape`.
- **Not every hash has an `api-request-blob`.** The others are the ordinary lines: a `user` line's
  message, as it is or with its string as one text block; the `assistant` lines of one message id
  joined, with each tool input from `wireToolInputs`.
- `cacheControl` gives paths into the recorded `system` and into `messages`.
- `params.betas` equals the `anthropic-beta` header.

What the file does not have:
- the first `system` block, `x-anthropic-billing-header: ...`;
- `metadata` (user id) and `stream`;
- all other headers;
- whether a message of one text block was sent as a plain string.

`requestDigest`: what it covers was not found (over 500 combinations of the pieces tried). It is not used.

The `code-tab-check` session of the app: all 7 requests resolve with no missing piece. Its requests
have `thread: {type: create|continue, previous_message_id}`, the proxied ones `none`. So the app may
send only the new messages and name the earlier ones; that cannot be checked from here. The page shows
the whole conversation a request stands for, and the docs say so.

### Lines and hooks seen
- `assistant` lines of one message can have a tool result between them: the first tool runs while the
  later blocks are still written.
- A subagent has its own file, `<session>/subagents/agent-<id>.jsonl`; every line has `agentId`.
  SubagentStop has `agent_transcript_path`.
- A failed call: model `<synthetic>`, `isApiErrorMessage`, `apiErrorStatus`, `apiErrorType`,
  `apiErrorParams.server_message`. Its hook is StopFailure, not Stop.
- Retries write one `api-request` line each, with an empty `tail` and the base before them.
- With `CLAUDE_CODE_ENTRYPOINT=claude-desktop` the hooks of `claude -p` have the same value, and
  `ANTHROPIC_BASE_URL` is in their environment.
