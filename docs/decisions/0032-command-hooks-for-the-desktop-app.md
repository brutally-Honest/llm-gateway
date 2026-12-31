---
status: accepted
date: 2026-12-31
---

# 0032 — App sessions report through command hooks

## Context
Terminal sessions report through http hooks in a settings file only `claude` started by the
gateway's shell function reads. The desktop app reads the user's own `~/.claude/settings.json`
instead. With the user's sandbox on, http hooks do not reach the gateway and the app shows an error,
while command hooks run outside the sandbox. Hooks in that file also run for every other session.

## Decision
The hooks for the app are of type `command` and run `gateway app-hook`, a mode of the installed
binary. It hands one event to the hooks endpoint, marked as from the app, only when
`CLAUDE_CODE_ENTRYPOINT` is `claude-desktop` and `ANTHROPIC_BASE_URL` is not the gateway's, and
only after the gateway proved its identity (ADR 0024). It always exits 0 within a second and never
prints. The hooks are not `async`: file checkpoints need PreToolUse before the tool runs.

## Alternatives
- http hooks plus an exception in the user's sandbox: changes a security setting that is the
  user's.
- A shell script with `curl`: needs `curl`, cannot prove the gateway's identity, and is harder to
  keep silent.
- A plugin for the app: one more thing to install, and not tested to run outside the sandbox.

## Consequences
Every hook of every Claude Code session starts one short process, about 6 ms on the machine it was
measured on. The entries name the binary's path, so doctor checks that it is there. A stopped
gateway costs nothing but the lost event.
