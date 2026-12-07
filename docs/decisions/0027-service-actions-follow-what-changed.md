---
status: accepted
date: 2026-12-06
---

# 0027 — Install's service actions follow what changed

## Context
Every `gateway install` ran daemon-reload, enable and restart (launchd: bootout, bootstrap,
kickstart), even when nothing had changed, and the restart cut in-flight sessions (spec 053
#15). `--no-service` over an install with a service dropped the unit from install-state.json
but left it on disk, enabled and running, so uninstall could no longer remove it (#13).

## Decision
Install acts on the service only for what the service reads: the binary, the unit or plist,
and the config. A changed unit is reloaded; a changed binary or config restarts the service;
with nothing changed a running service is left alone and a stopped one is started; a service
not enabled at login is enabled. A binary with the same bytes as the installed one is not
copied. The client's settings file and the shell block never restart the service. With
`--no-service`, install stops, disables and removes a service it installed, puts back a
user's own file it had replaced, and writes install-state.json without it.

## Alternatives
- Always restart (the old way): simple, but a reinstall interrupts every running session.
- Never restart, and tell the user to: an upgrade would keep running the old binary.
- `--no-service` leaves the service alone and keeps it in the state: then the flag means
  nothing on an existing install, and a later uninstall still sees it.

## Consequences
A reinstall with nothing to change is safe during a session. Install must know what the
running service reads; a new input (say, an env file) has to join that list or a change to it
will not restart the service. `--no-service` is now a removal on an existing install, and asks
first when the current session runs through the gateway.
