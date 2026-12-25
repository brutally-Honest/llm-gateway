---
feature: 065-network-per-session
kind: feat
created: 2026-12-24
branch: feat/065-network-per-session
status: done
---

## Problem
A network connection is linked to a session only when exactly one session is active. Someone
who runs two `claude` windows side by side gets neither's connections on its page: they all
land under "Unassigned".

## Goal
Each `claude` launch is tagged, so its proxied connections name their session, however many
sessions run at once. Today's rule stays for every connection without a usable tag.

`internal/core/` stays unchanged. What is specific to Claude Code, its settings file and its
shell function, stays in its profile; the proxy and the hook route only know a launch id.

## Non-goals
- Reading or decrypting anything inside a connection.
- Asking for a password on the proxy, or refusing a connection without a tag.
- Telling a sub-agent's connections from its session's.
- A tag for commands in Claude Code's sandbox, or for SOCKS. Their connections follow today's
  rule (research D6).

## Acceptance criteria
- **AC1** — When a launch gets its settings file, the file shall be the installed one plus a
  random launch id: in the proxy URLs, in the headers of the gateway's hooks, and git told to
  send it. Every other key, the user's own included, shall be unchanged.
- **AC2** — When a hook event names a launch, the gateway shall note that this launch is now in
  the event's session, and when a proxied connection names it, look that session up.
- **AC3** — When two or more tagged sessions run at once, each connection shall be stored under
  its own session.
- **AC4** — When a launch moves to another session (`/clear`), a connection shall stay with the
  session its launch was in when the connection opened.
- **AC5** — When a connection opens before its launch's first hook event, it shall be stored
  under that event's session, if the event comes within 5 minutes of the connection's end.
- **AC6** — When a connection has no tag, a user name that is not a launch id, or a launch with
  no hook event, today's rule shall decide: the one active session, else unassigned. The proxy
  shall never ask for credentials or refuse a connection for them.
- **AC7** — When `claude` starts through the installed function, in bash or zsh, it shall run
  with the launch's own file and return its own exit status.
- **AC8** — The launch's file shall have mode 0600, in a folder of mode 0700.
- **AC9** — When the file cannot be written for any reason, `claude` shall start as today, with
  one line on stderr.
- **AC10** — When `claude` ends, its file shall be deleted. When a launch or the gateway starts,
  the files of launches that no longer run shall be deleted, and no other.
- **AC11** — `gateway doctor` shall say whether the installed function tags launches, and
  whether their files can be written.
- **AC12** — `gateway uninstall` shall delete the launches' files, and keep and name the folder
  when it holds anything else.
- **AC13** — The launch id and the proxy credentials shall be in no log line, no stored record
  and no forwarded request.
- **AC14** — A function from an earlier install shall work unchanged with the new gateway.
- **AC15** — When the user's own settings turn Claude Code's sandbox on, the gateway's hooks
  shall still arrive: the settings the gateway writes shall allow its own address and port in the
  sandbox's network filter, and nothing else, and shall not turn a sandbox on.
- **AC16** — When a settings file of the user's or their organization's turns the sandbox on
  while `effects.network.sandbox` is false, `gateway doctor` and `gateway install` shall warn,
  naming the file and what to set. The other way round is no conflict.

## Edge cases
- **E1** — Network effects are off, so the installed settings name no proxy → no copy is made;
  the installed file is used, without a message (AC7).
- **E2** — The proxy variables were changed by hand to another machine's proxy, or already hold a
  user name → left as they are, not tagged (AC1).
- **E3** — `/clear` starts a new session in the same launch → later connections go to the new
  session once its first hook event came (AC4).
- **E4** — `--resume` in a new launch → the same session under a new launch id; both work (AC2).
- **E5** — The gateway restarts while sessions run → a launch is known again with its next hook
  event; connections wait for it as in AC5.
- **E6** — More than 256 launches, or 1024 ended connections waiting → the launch unused longest
  is forgotten, further connections do not wait; both follow today's rule (AC6).
- **E7** — A connection to the gateway's own address → not recorded, as today.
- **E8** — The pid in a file's name now belongs to another program → that program started after
  the file was written, so the file is deleted (AC10).
- **E9** — `claude` is suspended (Ctrl-Z) → its file stays. In bash the function is over then, so
  the file of a launch that ends after `fg` goes with the next launch or gateway start (AC10).
- **E10** — The terminal is closed, or `claude` is killed → the same (AC10).
- **E11** — `listen_addr` moves → the next install puts the new address in place of the old one
  and keeps the hosts the user allowed (AC15).
- **E12** — The user's file turns the sandbox on, the organization's managed file turns it off →
  no warning: the managed one decides (AC16).
- **E13** — A settings file is missing or not valid JSON → it turns nothing on, as in Claude Code
  (AC16).
