# 051: first run

Covers the first-run help of the UI: the guided empty sessions page and the Legend for
on-screen terms. Not run yet; each check gives what to do and what to expect, and the result
is filled in when it is run.

## Setup

1. Never point a check at the running gateway (`llm-gateway.service`, ports 7195-7199) or at
   the real HOME. Run a throwaway gateway with its own `capture.dir`, on ports such as 17197
   and 17199.
2. Start with an empty `capture.dir`. When done, stop the gateway and delete the directory.

## Checks

### 1. Empty store (AC2, AC3, AC4)

Open the UI on a gateway whose store has no sessions.

Expected: "No sessions captured yet." with three steps (open a new terminal, run your LLM client,
reload this page), a line such as "Gateway up since 14:02 · capture ok", and "Still empty?
Run `gateway doctor` in a terminal." In DevTools, block `/api/health` (Network, Block request URL) and
reload: the steps stay and the line reads "The health check
could not be read." Seed one session, then type a search that matches nothing: the page shows
the filtered-empty note with its Clear button, not the steps.

Seen: not run.

### 2. First call (AC2)

With the empty page open, run `claude -p hi` through the gateway, then reload the page.

Expected: the session is listed and the steps are gone. If the call carried no session id,
the page stays empty and the line says calls were seen but none belongs to a session yet,
while the "ungrouped" link shows below.

Seen: not run.

### 3. Legend and hover help (AC5, AC6)

Seed a session known only from hooks plus one with an unmatched and a no-hooks tool chip
(`seed-session.mjs`, or a copy of a real store). Hover "hooks only" on the list and on a turn
in the session page's turn list, "Seen by hooks only" in a story, the `? unmatched` and
`– no hooks` chips, and the "Unassigned connections" heading. Then click the **?** button (named
**Help**) in the header, on the sessions page and on a session page.

Expected: each hover shows a one-line plain explanation. The Legend lists each label with the
same words, is identical on both pages, and closes with Esc and with its Close button.

Seen: not run.
