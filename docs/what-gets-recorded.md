# What gets recorded

This page says what the gateway keeps, what it misses, and the limits you should know
about. Each topic has one owning page; this one only points to it.

## What is recorded

- **Sessions and turns.** Every model call that goes through the gateway is copied and
  stored. Calls are grouped into sessions by the id the client sends, and into turns by
  the prompts you typed. If a client sends no session id, the call is still stored but is
  not part of a session. Seen on the Sessions page and the session page of the web UI.
  Detail: [capture.md](capture.md#2-what-is-in-it).
- **Tool calls.** The tools the model asked for, their inputs and results, as they
  appear in the conversation. With Claude Code's hooks on, the gateway also stores what
  Claude Code reports about each tool (it ran, failed, was denied). Seen on the session
  page. Detail: [claude-code-hooks.md](clients/claude-code-hooks.md).
- **File and network effects.** File changes found at checkpoints, files Claude's own
  Read, Grep and Glob tools read, and network connections made through the gateway's
  proxy. HTTPS shows host, port, bytes, timing and outcome; it is never decrypted.
  Detail: [claude-code.md](clients/claude-code.md#what-is-and-is-not-seen).
- **Subagents and `!` commands.** Each call belongs to the main agent or to one
  subagent, and a subagent's calls are kept apart from the turns you typed. A subagent's
  report or message to the main agent is a line in the turn that was open when it arrived,
  not a turn of its own. A `!` command you ran is a turn of its own, with its output and
  the reply. The exit code, start time and duration of a `!` command are never sent, so
  they are never stored; the pages and the commands say "not reported". Detail:
  [capture.md](capture.md#2-what-is-in-it).
- **"Needs a look".** A list on the session page of things worth a second look. An item
  goes there when it is one of these:
  - [a secret file touched, or a secret in a prompt or in tool output](capture.md#secret-alerts);
  - a tool call on a secret file that was blocked or failed;
  - a model call that failed;
  - a file changed while no tool was running;
  - a turn with no model calls captured (only hook events);
  - a tool that ran with no captured model call asking for it.

  A failed tool call and a file or network effect that cannot be tied to one tool call are
  not on the list. The turn shows both where they happened, and failed tool calls are also
  counted on the **Tools** tab.

  The page lists the first 8 and says "and N more". The Sessions page can filter to
  sessions that have such items.
- **API-equivalent cost.** What a call would cost at the provider's published API
  prices, worked out from the token counts in the captured response and a table of
  prices shipped with the gateway. It is not what you were charged. It needs no API key,
  so it works on a subscription plan too. A model that is not in the table (or a call
  priced differently, such as fast mode) shows its cost as unknown, never as an error.
- **The gateway's own health.** The gateway counts what it failed to keep: hook events
  and captures dropped, store writes and blob writes that failed. If any count is above
  zero since the last start, the gateway is "degraded". It still proxies normally. You
  see this in `GET /healthz`, `GET /api/health`, a banner in the web UI, `gateway doctor`
  and the Prometheus metrics. Detail:
  [observability.md](observability.md#capture-health).

Copies of changed text files, `.env` included, are stored as they are. See
[Privacy](#privacy).

## What bypasses the gateway

The gateway only sees what is sent through it.

- **`command claude`.** `gateway install` adds a shell function named `claude` to your
  shell's startup file. The function starts Claude Code with the gateway's settings, but
  only when the gateway proves who it is (`gateway probe`). `command claude` skips shell functions,
  so it runs plain Claude Code and nothing is captured. The same happens when the gateway
  is not running (the function then prints the reason and starts plain Claude Code).
- **Terminals opened before the install.** The `claude` function exists only in shells
  started after `gateway install`. An older terminal runs plain Claude Code, and nothing is
  captured. Open a new terminal.
- **The identity check runs once.** When `claude` starts, the function asks the gateway to
  prove it is the real one (a challenge answered with a secret, ADR 0024). It does not ask
  again. If the gateway stops or is replaced while that run is going, the run is not
  re-checked. See [ADR 0024](decisions/0024-gateway-identity-challenge.md).
- **Non-interactive shells.** The function lives in `~/.zshrc` (or `$ZDOTDIR/.zshrc`), or
  in `~/.bashrc` on Linux and `~/.bash_profile` on macOS. Those are the files of
  interactive shells. A script, a cron job or any shell that does not read that file
  never defines the function. For fish, ksh and other shells the installer does not edit
  a file; it prints the lines for you to add.
- **The Claude desktop app.** Sessions in its **Code** tab are recorded, if you turn that
  on when you install (or later, with `gateway install --app-sessions`). The app does not
  send its model calls through the gateway, so the gateway works another way: small hook
  commands tell it what happens, and the answers and token counts are read from the session
  file that Claude Code writes. How this works, and what it still misses, is in
  [install.md](install.md#claude-app-sessions) and
  [architecture.md](architecture.md#a-claude-app-session). Nothing else in the app is
  recorded: its normal chats, Cowork, and SSH, WSL and cloud sessions are not recorded.
  The network connections of app sessions are not recorded either.
- **Sessions from before the app recording was turned on.** Only what happens after
  that is recorded. Calls made while the gateway is stopped are read from the session
  file when it starts again.
- **IDE extensions.** The installer adds only the shell function, and nothing else
  configures these clients, so their sessions are not captured. This was not tested for
  every client version.
- **Inherent client limits.** Some Claude Code traffic goes straight to Anthropic by
  design of the client: fast-mode checks, the WebFetch domain check, and claude.ai
  connectors. The list is kept in one place:
  [PLAN.md section 3](../PLAN.md#3-client-support).

## Several accounts on one machine

Sessions from several Claude accounts are stored together, and each is labelled with its
account, which the Sessions page can filter by. See
[More than one account](clients/claude-code.md#more-than-one-account).

## Several sessions at once

Model calls, file effects and network connections stay with their own session. For
connections this works because the `claude` function tags each launch
([how](clients/claude-code.md#one-settings-file-per-launch)):

- A connection with a tag goes to the session its launch was in when the connection opened. One
  made before the first prompt waits for it, up to 5 minutes after the connection ended, and is
  not listed anywhere meanwhile.
- A connection without a tag is linked to a session only when exactly one session has had a hook
  event in the last 10 minutes (`effects.network.active_window`) and has not ended. With two or
  more such sessions, or none, it is not tied to a session. Such connections are not shown under
  any session: a line under the sessions list leads to them.

These have no tag:

- **Commands in Claude Code's sandbox.** The sandbox gives them proxy settings of its own. Claude
  Code's own connections keep the tag.
- **SOCKS connections.**
- **A `claude` function from before this version**, or one written by hand. `gateway doctor` says
  so; `gateway install` replaces it.
- **Programs that drop the user name** from the proxy setting. curl, git, Node and Python send it.

A launch whose session is not known, because no hook event came, follows the rule for
connections without a tag. The design is in [ADR 0030](decisions/0030-launch-tags.md).

## Node version

To see a Node program's network calls, you need Node 22.21 or later in the 22 line, or
Node 24 or later. The settings file the gateway writes sets `NODE_USE_ENV_PROXY=1`, which
makes Node use the proxy variables; older Node ignores it. On older Node, with the Claude
Code sandbox off, the program's calls go direct and are not seen. With the sandbox on,
they fail. Details and the `http`/`https` minimums are in
[install.md](install.md#known-limits). The check is a note printed by `gateway install`.
Nothing in the gateway checks your Node version.

## AppArmor on Ubuntu

On some Ubuntu systems (24.04 and later), AppArmor restricts unprivileged user
namespaces. That stops `bwrap`, so Claude Code's sandbox is off and Bash runs without it.
`gateway doctor` warns about this. The fix is a `bwrap` AppArmor profile, then run
`gateway install` again: see [install.md](install.md#check-apparmor).

Separately, Claude Code's sandbox can fail Bash commands on these systems. The setting
`sandbox.network.allowAllUnixSockets` is the relevant one, and it is untested. See
[claude-code.md](clients/claude-code.md#the-sandbox-optional). The gateway's sandbox option
is off by default. Further investigation of the sandbox is deferred until after v1.

## Privacy

- **Secrets in content are stored.** Prompts, tool results and request and response
  bodies are stored as sent. A secret an agent read (a `.env` file, say) is in the store
  in plain text. [ADR 0005](decisions/0005-secrets-in-captured-content.md) explains why.
- **Auth headers are redacted.** In the stored copy, headers such as `Authorization`,
  `Proxy-Authorization`, `Cookie`, `Set-Cookie`, `X-Gateway-Key` and `x-api-key` are
  replaced with `[REDACTED]`. Details:
  [capture.md](capture.md#3-what-is-redacted-and-what-isnt).
- **Log lines and refusals never hold a gateway key.** The rate limiter's log lines and
  its 429 replies name an `X-Gateway-Key` by a fingerprint (the first 8 hex characters of
  its SHA-256), or `absent`; its 403 replies don't name the key at all. So a real API key
  pasted into that header by mistake stays out of the journal, `gateway.log` and the
  client's own logs.
- **Nothing is uploaded.** The gateway has no telemetry, update check or analytics, and
  its web page loads nothing from other hosts. While it runs, its own outbound traffic is
  your requests to the provider you configured, forwarded as sent (minus `X-Gateway-Key`),
  through your `HTTP_PROXY` or `HTTPS_PROXY` if you set one. Two more things reach other
  hosts. The network sensor's proxies (`effects.network`, on by default, listening on
  loopback only) forward the connections a local client such as Claude Code opens through
  them, to the host that client names. `gateway install` can download and run Claude Code's
  installer or a package manager, only after showing the command and asking, or with
  `--install-deps`. Tracing is off by default.
  If you turn it on, spans (sizes, timings, status, model, exchange id; no content or
  headers) go to `tracing.otlp_endpoint`, which defaults to a Jaeger on `127.0.0.1`. That
  setting also accepts an `https` address elsewhere, so check it if you change it. See
  [observability.md](observability.md#traces-off-by-default).
- **Loopback only.** Every listener (API, UI, proxies) must be `127.0.0.0/8`, `::1` or
  `localhost`. Any other address stops the gateway at start. There is no override. This
  is about what the gateway listens on; "Nothing is uploaded" above covers what it
  connects to.
- **One user, no login.** The gateway is for one person on one machine. The web UI has no
  login and no accounts, so any program or user on this machine that can reach its
  loopback port can read what is stored.
- **File permissions.** The capture folder is `0700` and every file in it is `0600`. The
  config folder and file the installer writes are `0700` and `0600`.

## Day charts and daylight saving

On the Sessions page, the 7 and 30 day ranges draw the small chart in the strip of totals
per local day.
Hooks are counted by the hour, each in the day that holds the start of its hour. In a time
zone whose daylight-saving shift is 30 minutes (Lord Howe Island, for one), a hook in that
half hour can land in the next day's bar. The totals are exact.

## Disk growth

The store grows without limit. For heavy use, expect very roughly hundreds of MB a day.
It varies a lot with how you work. Nothing deletes old sessions on its own, unless you set how long data is
kept (the Settings page, `gateway keep-days`, or `capture.keep_days`; see [capture.md](capture.md#6-cleanup)).
To delete data older than a number of days, run `gateway prune
--older-than <N>d`, or use the **Clean up** section of the Settings page in the web UI; see
[capture.md](capture.md#6-cleanup). (Only the saved file baselines used for change detection
are cleaned up, at session end or after 7 days.)

Almost all of the growth is conversation history. Claude Code resends the whole
conversation on every call, so each call's request body is a little larger than the last.

The blob store is content-addressed: a blob is named by the SHA-256 of its bytes and
compressed with zstd, so identical content is stored once. Most of the saving comes from
three places:

- Parsed pieces (each message, tool result, the system prompt and tools list) are hashed
  one by one, so a message resent on every turn is stored once.
- Compression shrinks everything.
- A raw request body that has grown by a few messages is stored as the difference from an
  earlier body of its session, so it costs about what is new. A whole copy is stored instead
  when the session has none, after every 25 calls, or when the deltas grow to the copy's size.
  [capture.md](capture.md#2-what-is-in-it) has the details.

Raw response bodies are stored whole, so they still grow with every reply.

The data lives in `capture.dir`. By default that is `$XDG_DATA_HOME/llm-gateway` if
`XDG_DATA_HOME` is an absolute path, otherwise `~/.local/share/llm-gateway`. To see its
size, run `du -sh` on that folder. The folder also holds a disposable `view-cache` the UI
trims itself. Where the store lives and what is in it:
[capture.md](capture.md#1-where-the-store-lives).

## Upgrading to store schema 10

Version 10 of the store keeps request bodies as deltas. Calls stored before the upgrade are made
smaller in the background while the gateway serves them. A gateway older than this release cannot open the
store after the upgrade, so back up the store first. The steps are in
[Back up the store](capture.md#7-back-up-the-store), and the progress is in
[capture.md](capture.md#2-what-is-in-it).

## Upgrading to store schema 9

Version 9 of the store records where each call came from, so that calls read from the app's
session files are kept apart. A gateway older than 1.3.0 cannot open the store after the upgrade,
so back up the store before you upgrade, as for version 8 below. The steps are in [capture.md](capture.md#2-what-is-in-it) and [Back up the store](capture.md#7-back-up-the-store).

## Upgrading to store schema 8

Version 8 of the store adds a run time for hook events and an index for file changes. A
gateway older than 1.2.0 cannot open the store after the upgrade, so back up the store before
you upgrade and do not run an older gateway against it. The steps and the reason are in
[capture.md](capture.md#2-what-is-in-it) and [Back up the store](capture.md#7-back-up-the-store).
