# Research: network per session (065)

Tested on Claude Code 2.1.357 on Linux, 2026-12-24. The lab: a stub that answers as the
Anthropic API and receives the hooks, a logging HTTP proxy and a logging SOCKS5 proxy, all on
loopback, with a made-up key, a config folder of its own and `.invalid` host names. One real
call was made through a temporary gateway with its own config and store, deleted afterwards;
only names were read from it. "Tag" is a launch id used as the user name in the proxy URL:
`http://launch-aaa111:x@127.0.0.1:<port>`.

## Decisions
The design below was approved on 2026-12-24 with conditions: the file is private and deleted
when `claude` ends, launches that no longer run are swept at the start, a failed write starts
`claude` as today with one line, nothing of the tag is logged or stored.

- **D1** (2026-12-24) — One settings file per launch, a launch id as proxy user name and hook
  header, and a map in memory. Installed functions depend on the command, the header and the
  user name → ADR-0030.
- **D2** (2026-12-24) — The function starts `claude` in a subshell that turns into it
  (`exec env claude`), and asks for the file with `$(exec gateway launch-settings …)`. So the
  command's parent pid is `claude`'s own, and the file is named after it: a sweep knows exactly
  whether the launch runs, suspended included. The shell's own pid would have kept files as
  long as the terminal is open. Rejected: `exec claude`, which in zsh calls the function again,
  and `command exec`, which zsh takes for a program.
- **D3** (2026-12-24) — After `claude` ends the function runs the sweep instead of `rm` with the
  path. In bash a function goes on when its program is suspended, so an `rm` there would delete
  the file of a running session. The sweep keeps it.
- **D4** (2026-12-24) — "No longer running" is: no such process, or another user's, or one that
  started after the file was written (`ps -o etime`, so a pid that was given out again after a
  restart does not keep a file). When `ps` does not answer, the file stays. The sweep runs at
  each launch, after it, and when the gateway starts.
- **D5** (2026-12-24) — The header's name is the gateway's, in `internal/launch`, not Claude
  Code's: the hook route reads it for any client. The profile only knows where Claude Code's
  settings file holds a proxy URL and a hook header.
- **D6** (2026-12-24) — No user name over SOCKS. Nothing sends one: the settings name the SOCKS
  proxy for the sandbox only, by port. The gateway would have to take a login method no program
  here uses. The same holds for sandboxed commands over HTTP; the Mac check shows what they send.
- **D7** (2026-12-24) — A launch that never sends a hook event follows today's rule, as approved.
  So the connections of a second window left idle at its first prompt for over 5 minutes can
  land on the one active session, as they do today.
- **D8** (2026-12-24) — `launch-settings` prints the reason of a failed write itself and exits 1.
  For any other failure (a gateway without the command, a crash) the function prints a plain
  line. So there is always one line, and never two.
- **D9** (2026-12-24) — Only a proxy URL on this machine without a user name is tagged. A proxy
  set by hand, a company's say, never gets credentials it does not expect.

- **D10** (2026-12-25) — The gateway's settings allow `<listen_addr>` in
  `sandbox.network.allowedDomains`, host and port. Claude Code joins these lists over all its
  files, so it works beside the user's own list, and it does nothing while no sandbox is on.
  What it opens: a sandboxed command can also reach the gateway's API port, which gives it no
  key. Rejected: always writing `httpProxyPort`, which would switch off the user's own list of
  allowed hosts without asking, and `127.0.0.1` without a port, which would open the web page
  and every other local service too.
- **D11** (2026-12-25) — Doctor and install only warn about the user's sandbox; they never edit
  the user's file, nor turn the gateway's sandbox on. With it on, the gateway's proxy lets every
  host through, and that is the user's choice.
- **D12** (2026-12-25) — Which files count follows Claude Code's order. Doctor looks at the home
  folder and the folder it runs in, so a sandbox turned on with `/sandbox` in another project is
  not seen, nor are policies from an MDM profile or from Anthropic's console.

## What works

| Question | Result |
|---|---|
| Does a tag in `HTTPS_PROXY`/`HTTP_PROXY` reach the proxy (sandbox off)? | Yes, as `Proxy-Authorization: Basic`, from Claude Code's own requests, curl, Node `fetch`, Node `https` and Python. In the real call all 12 connections carried it. |
| git? | Only with `GIT_HTTP_PROXY_AUTHMETHOD=basic` **and** a password in the URL (any text, `x`). Without the variable git sends no credentials; with it and no password git fails ("could not read Password"). |
| Settings `env` or the shell's own environment? | Settings `env` wins. A tag set only by the shell is lost, because today's settings file sets the proxy variables. |
| `$VAR` or `${VAR}` in settings `env`? | Not expanded; sent as it is written. |
| A second `--settings`? | Only the last one counts, file or JSON. The first is dropped whole, so a second one cannot add to the gateway's. |
| `--settings` with JSON text? | Works. |
| A settings file made for one launch, with the tag written in? | Works: every connection (git too) and every hook carried the tag. It still worked when the file was deleted 2.5 s after the start. |
| How can a hook name its launch? | An http hook's `headers` can hold the launch id, written in, or from an env var named in `allowedEnvVars`. It arrived on UserPromptSubmit, PreToolUse and SessionEnd. |
| SessionStart? | Never arrived as an http hook, in the lab or in the real call. The first link comes with the first prompt. |
| `/clear` in one launch | Two session ids, one after the other, under one launch id. SessionEnd arrives for the first. |
| `--resume` in a new launch | The same session id under a new launch id. |
| Sub-agents | Their hooks carry the parent's session id and launch id (plus `agent_id`), and their connections carry the tag. |
| Does today's gateway accept a tagged connection? | Yes. It ignores the credentials, removes every `Proxy-*` header before forwarding, and stores none. |

## What does not work, or is not known
- **Sandbox on.** Sandboxed Bash cannot run on this machine (`apply-seccomp`: nested user
  namespaces are restricted), so a sandboxed command's traffic was not seen. Claude Code's
  own connections stay tagged. The sandbox sets its own proxy variables for commands, so
  they probably reach the gateway without a tag. The Mac check has to show it.
- **SOCKS.** The settings name the SOCKS proxy for the sandbox only, and no run sent it
  anything. The gateway's SOCKS proxy takes no user name today. A tag over SOCKS is unproven.
- With `httpProxyPort` set, Claude Code sends its hook posts through the proxy too, without
  credentials. The gateway already leaves its own addresses out.
- Programs that ignore the proxy variables are not seen at all, as today.

## Proposed design
1. **The function asks the gateway for this launch's settings.** `claude` runs
   `gateway launch-settings`, which makes a random launch id, reads the installed settings
   file, and writes a copy (0600, in the state folder) with the tag in the proxy URLs,
   `GIT_HTTP_PROXY_AUTHMETHOD=basic`, and the launch id in the hooks' headers. It prints the
   copy's path, the function passes that to `--settings` in place of the installed file, and
   removes it when `claude` ends. The gateway sweeps copies older than a day. If the command
   fails, the function uses the installed file, as today.
2. **The gateway learns launch → session from the hooks.** Every hook event with the header
   sets "this launch is now in this session". The map is in memory, bounded, and heals after
   a restart with the next hook event.
3. **A connection takes the session its launch was in when it opened.** So a connection that
   outlives a `/clear` stays with the session that made it. One that ends before the launch's
   first hook waits in memory (bounded, a few minutes) and is linked when the hook comes.
4. **Anything else falls back to today's rule**: no credentials, credentials that are not a
   launch id, or a launch that never sent a hook. The proxy never asks for credentials.
5. The user name is read, checked against the id's form and dropped. `Proxy-Authorization` is
   never logged, stored or forwarded, as today. The tag is not a secret and gives no access.

Step 1's file layout and the header's name are Claude Code's and stay in its profile; the
proxy only gets a function that turns a user name into a session.

- **For:** it works for everything tested, needs no store change, and leaves the installed
  settings file as it is, so an old function keeps working.
- **Against:** a listener per launch would need no credentials, so it could cover the sandbox
  and SOCKS too, but the gateway would have to open and close ports for every launch, and a
  restart would cut them. A tag in the shell's environment would be simpler still, but the
  settings file overrides it, and moving the proxy variables out of that file would take the
  proxy away from every old function.
- **What would change the choice:** if the Mac check shows that sandboxed commands lose the
  tag and that is where most traffic is, a listener per launch is worth its cost.

### What an old install sees
- New gateway, old function or a hand-made setup: nothing changes; no tag, today's rule.
- New function, old gateway: `launch-settings` is unknown, so the function uses the installed
  file, as today.
- To get tags: run `gateway install` again and open a new shell. `gateway doctor` says when
  the function is the old one.

### Risks
- A program that does not understand credentials in a proxy URL would fail where it worked
  before. None of the five tested did, with the password `x` and the git variable set.
- The tagged URL shows in `env` output inside a session, so it can land in captured text. It
  says nothing but the launch id.
- Another program on this machine could send a made-up tag and put a connection on the wrong
  session. It could only mislabel, and it can already use the proxy today.
- A crash leaves a copy of the settings file behind until the sweep. It holds what the
  installed file holds.

## Notes
- (2026-12-24) The tests used Claude Code's binary directly, never the shell's `claude`
  function, and an environment cleared of the gateway's own variables.
- (2026-12-24) In the real call the 12 connections went to three hosts: the Anthropic API, an MCP proxy of Anthropic's and a Datadog intake host.
- (2026-12-24) Tried on a terminal in bash 5.3 and zsh 5.9, with a stand-in for `claude`: exit
  status, Ctrl-C status (130), suspend by the program and by the terminal, `fg`, and the signals
  `claude` starts with are the same as with the old function.
- (2026-12-24) After the build, with Claude Code 2.1.357/2.1.358, a stub provider, a made-up key and `.invalid`
  hosts: three `claude -p` at once, two with the new function (bash and zsh) and one with the
  old. Each new one had its own curl, Node and git connections on its page; the old one's three
  were unassigned. No launch id in the log or the store. Both files were gone afterwards.
- (2026-12-24) The new command takes about 6 ms, and about 22 ms when it has to ask `ps` about
  other running launches. It runs twice per launch.
- (2026-12-24) Limit: a permission rule you added to the installed settings file that starts
  with a single `/` may be read relative to the file's folder, which differs for the copy. Not
  tested; use `//` for an absolute path or `~/`.
- (2026-12-25) From the first Mac check, step 5: both sessions were sandboxed although the
  gateway's sandbox was off, and each ended with `SessionEnd hook … failed: HTTP 403`. The
  user's own `~/.claude/settings.json` had the sandbox on. Reproduced on Linux with Claude Code
  2.1.358, a stub provider and a made-up key: with a sandbox on, Claude Code sends each http
  hook through the sandbox's own proxy ("via sandbox proxy" in its debug log), and that proxy
  answers 403 for a host nobody allowed. So **every** hook was lost, not only SessionEnd; that
  one is the only one whose failure `claude -p` prints. The gateway saw none of them.
  Hooks that arrived, of 3: without a sandbox 3, on v1.1.0 and on 065; with the user's sandbox
  on 0, on both; with `127.0.0.1:<port>` allowed 3, launch header included; with another port
  allowed 0.
  Without hooks no launch is linked either, so 065 could not have worked there. With the
  gateway's sandbox on (`httpProxyPort`) the hooks go through the gateway's proxy and arrive.
