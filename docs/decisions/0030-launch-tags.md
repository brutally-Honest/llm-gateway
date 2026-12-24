---
status: accepted
date: 2026-12-24
---

# 0030 — A launch tags its connections with a settings file of its own

## Context
A proxied connection says nothing about who opened it. The gateway linked it to a session only
when exactly one session was active, so two sessions at once lost all their connections to
"unassigned". Something in the connection has to name its launch, and something else has to
say which session that launch is in. The settings file `gateway install` writes is shared by all
launches, it overrides the shell's own environment, and Claude Code reads only the last
`--settings` (spec 065 research).

## Decision
- Each launch has a random id, `launch-` and 16 hex digits. `gateway launch-settings` writes a
  copy of the installed settings file for it: the id is the user name in the proxy URLs and the
  value of the header `X-LLM-Gateway-Launch` on the gateway's hooks. The shell function passes
  that copy to `claude`.
- The gateway learns launch → session from the hook events, in memory, and gives a connection
  the session its launch was in when it opened. Without a usable id the old rule decides.
- The copy is private (0600 in a 0700 folder), named after the pid of `claude`, and deleted when
  that process is gone. The id is not a secret and gives no access. It is never logged, stored
  or forwarded.

## Alternatives
- **A proxy listener per launch.** Needs no user name, so it would also cover the sandbox and
  SOCKS. The gateway would open and close ports for every launch, and a restart would cut them.
- **A tag in the shell's environment.** Simpler, but the settings file overrides it. Taking the
  proxy variables out of that file would take the proxy away from every function installed
  before.
- **Finding the program that owns the socket.** Needs `lsof` or `/proc`, differs per system, and
  a child program's parents are not always known.

## Consequences
- Several sessions at once each show their own connections. Sandboxed commands and SOCKS carry
  no id and keep the old rule.
- The command's name and flags, the header and the user name's form are used by functions and
  files on users' machines. A later version has to keep accepting them, or treat them as absent,
  which gives the old rule. That is what makes this decision costly to change.
- Install must be run again to get the new function. `gateway doctor` says when it is the old
  one, which keeps working.
- What would change the choice: if most traffic turns out to come from sandboxed commands, a
  listener per launch is worth its cost.
