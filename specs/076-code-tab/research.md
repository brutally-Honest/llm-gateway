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
- **D13** (2026-12-31) — Lines with another entrypoint than the app's are never stored as calls: a session
  that also ran in a terminal has those calls from the proxy already. They still help to rebuild.
- **D14** (2026-12-31) — A session whose file is refused (outside the folders, not a regular file, too
  large) says so on its page and names `ui.accounts`, since else its answers would be missing in silence.
- **D15** (2026-12-31) — A call's own id is made from the client and the provider's message id, not from
  the session: reading a file again, or a file that repeats an earlier session's lines, makes the same
  call. A failed call without a message id uses its line's id.
- **D16** (2026-12-31) — After a start the gateway reads on in the files of app sessions with a hook in the
  last 24 hours, so calls made while it was down are taken without a new hook.
  The last reply is taken once the file has not changed for a minute, since its Stop hook may be lost.
- **D17** (2026-12-31) — Until a turn's last call is stored, its answer is the text of its Stop hook, marked
  as such; the call takes its place. Nothing about it is stored twice.
- **D18** (2026-12-31) — Once a session's file is not understood, the session shows no token or cost total,
  also when earlier calls were read: a sum of those would be a partial number. Each earlier call keeps its
  own, and the totals of a range still count them.
- **D19** (2026-12-31) — `app-hook` always reads stdin to its end, so the app never writes to a closed pipe;
  it has 900 ms for the work and leaves after 950 ms. All 16 events of the http hooks are used, not async.
- **D20** (2026-12-31) — The user's settings file is edited as text. Install changes nothing when it is not
  valid JSON, has a key twice or a wrong type, is a broken or read-only link, or changed since the plan.
  → ADR-0026
- **D21** (2026-12-31) — When install's own state is lost but the hooks are there, recording counts as on.
  Uninstall then leaves the emptied lists, since it cannot know who made them.
- **D22** (2026-12-31) — Doctor: missing hooks are a failure, off is a pass, and the version line never fails.
- **D23** (2026-12-31) — The hooks are of type command, for the app only. → ADR-0032
- **D24** (2026-12-31) — A turn's end closes the calls up to its own reply, never a later one: the next
  prompt can be in the file already. A reply that stopped to use a tool ends no turn.
- **D25** (2026-12-31) — Whether a file was understood is kept for each file, and the session has the worst.
  The place stays at the first reply that was not understood, so a later version reads it again.
- **D26** (2026-12-31) — A call that is left out is found before anything is written, so its content never
  reaches the store.
- **D27** (2026-12-31) — A rebuilt request over 64 MiB is not made: a hash can be named many times, so a
  small file could ask for a huge one.
- **D28** (2026-12-31) — Install writes its state before it adds hooks to the user's file, so a run that is
  stopped between the two still knows what is its own.
- **D29** (2026-12-31) — With Terminal or App picked, what is tied to no session is left out of the page and
  of the list's JSON; runs that missed the gateway are shown under every pick.
- **D30** (2026-12-31) — A session or turn whose calls are not read yet says so and never "No model calls":
  the gateway does not know that there were none.
- **D31** (2026-12-31) — Below 1400 px the switch wraps with the account and the range. Its place is kept
  while it is unseen, like the account's, so nothing moves with the first app session.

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
