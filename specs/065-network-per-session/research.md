# Research: network per session (065)

Tested on Claude Code 2.1.357 on Linux, 2026-12-24. The lab: a stub that answers as the
Anthropic API and receives the hooks, a logging HTTP proxy and a logging SOCKS5 proxy, all on
loopback, with a made-up key, a config folder of its own and `.invalid` host names. One real
call was made through a temporary gateway with its own config and store, deleted afterwards;
only names were read from it. "Tag" is a launch id used as the user name in the proxy URL:
`http://launch-aaa111:x@127.0.0.1:<port>`.

## Decisions
None yet: the design below is a proposal, and nothing is built before it is approved.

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
