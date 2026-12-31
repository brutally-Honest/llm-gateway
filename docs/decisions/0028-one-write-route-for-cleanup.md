---
status: accepted
date: 2026-12-20
---

# 0028 — One write route in the web UI, for cleanup by age

## Context
ADR 0009 made the web UI's API GET-only: nothing it serves writes, deletes or edits
captured data. Spec 061 adds "Delete data older than N days" to the UI, which has to change
the store. The UI has no login. It answers only loopback hosts and origins, sends no CORS
header, and its listener is reachable from this machine only. A write route without login
is new attack surface for two kinds of caller: a web page in the user's browser (cross-site
request forgery, DNS rebinding), and any program running on the same machine.

## Decision
The UI gets exactly one route that deletes data: `POST /api/prune` (a second write route was added
later, below). Every other route stays
GET-only (405 for any other method, HEAD included), as ADR 0009 says. The route deletes only when all of these hold:

- **Host check kept.** The Host header names a loopback address, as on every route (this
  stops DNS rebinding).
- **Origin required and same-origin.** The `Origin` header must be present and equal to the
  UI's own origin (`http://<the Host header>`). A missing Origin is refused: browsers send it
  on every POST, and a refused request costs the user nothing.
- **JSON only.** `Content-Type` must be `application/json`. An HTML form cannot send it, and a
  cross-site `fetch` with it needs a CORS preflight, which the UI never answers.
- **One-time token tied to the cutoff.** The token comes from `GET /api/prune/preview`, which
  shows what would be deleted. It is random (32 bytes), single use, expires after 10 minutes,
  and is bound to the exact cutoff (in nanoseconds) the preview computed. The POST body must
  carry that same cutoff. A reused, expired or unknown token, or a different cutoff, deletes
  nothing. So the user always confirms the numbers they saw, and a stale tab cannot delete
  more than its preview showed.
- **Narrow scope.** The route deletes only by age (whole sessions older than the cutoff,
  and loose calls and effects by their own time). There is no route to delete one session
  or anything chosen by id.
- **Runs in the background** (amended 2026-12-20, second review of PR #103). A cleanup of a
  large store takes minutes, longer than a browser keeps a request open. Once every check
  above holds, the route starts the cleanup and answers `202 Accepted` with its status.
  `GET /api/prune/status` reports it: `idle`, `running` (phase, sessions done and total,
  start time), `done` (the result) or `failed` (the same codes and messages the route gave
  when it waited). It reports a run `capture.keep_days` started the same way. One cleanup
  runs at a time (`409`); the run is detached from the request, so a closed tab does not
  stop it, and the server's shutdown stops it between transactions. The status is a read,
  GET like every other route.

**Every UI write has a command** (amended 2026-12-21, round 5 of PR #103). Every change the
UI can make must also be possible from the command line, with the same checks, and usable by
an agent that has no terminal:

- **Same checks.** The command calls the same code the route does (`ui.Pruner`: the same
  cutoff rule, the same plan, the same one-cleanup-at-a-time lock and older-writer check). The
  route's token and Origin checks exist only to stop a browser page; a command run on this
  machine does not need them, as it can already open the store.
- **No prompt it cannot answer.** With no terminal on stdin, a command that would ask is
  refused at once with a clear error (exit 2) naming the flag that confirms (`--yes`); it
  never waits for input. `--json` never asks, terminal or not.
- **Machine-readable.** `--json` writes one JSON document on stdout for every outcome, the
  plan of a dry run, the result of a real run, and every error with a stable `code`. The
  schema and the exit codes are documented (`docs/capture.md`, section 6).
- **Listed.** `docs/reference.md` lists each UI write and its command. A new UI write ships with its
  command, or it does not ship.

**Every UI feature has a command** (amended 2026-12-25, spec 070). The rule above covers reads
too. Every feature the UI shows or changes has a command with `--json`, reads included: `gateway
files`, `tools`, `costs`, `sessions`, `turns` and `agents`, beside `prune` and `export`. The same
checks apply. A read command opens the store read-only, so it works with the gateway running or
stopped, and it never reads stdin. Its `--json` document carries `format` and `version`, and a
failure is one error document with a stable `code`. `docs/reference.md` lists each feature and its
command.

**A second write route: how long data is kept** (amended 2026-12-31, spec 075).
`POST /api/keep-days` sets one key of the config file, `capture.keep_days`, and with "Save and
delete" starts the cleanup its preview showed. It is the only route that writes the config, and it
can write nothing else in it. All of the guards above hold for it, and these too:

- **The token is tied to the number, its cutoff and the file.** `GET /api/keep-days/preview` issues it,
  "forever" included. Another number, another cutoff or a config file with other content than the
  preview was made on is refused, and a token of one route is worth nothing on the other.
- **What goes is confirmed.** When the preview found something to delete, the request must say that the
  person confirmed it, else nothing is saved.
- **Saved first, deleted second.** The one cleanup is reserved, the number is saved, then the cleanup
  starts. With a cleanup running nothing is saved, and when saving fails nothing is deleted.
- **The careful write.** `internal/configedit` changes the one line, loads the result with the real
  loader, checks that nothing else differs and puts it in place in one step. A form it cannot edit
  safely, a file changed meanwhile, or `GATEWAY_CAPTURE_KEEP_DAYS` in the environment is refused.

Its command is `gateway keep-days`, which sets the file only: a running gateway takes the number up
within a minute, and the next daily cleanup uses it. Any local program can call this route too. That
adds nothing to what it could do: it can already call the cleanup, and edit the file if it runs
as the user.

The writes are the cleanup, `POST /api/prune` and `gateway prune`, and the number of days,
`POST /api/keep-days` and `gateway keep-days`. `gateway export`
writes no data, but it is what the page's Export does, so it follows the same rule for its
errors (`--json`) and never reads stdin.

**Plainly: any local program can call this route.** Anything running on this machine that
can reach the loopback port can GET a preview, read its token and POST it, under any user
account. The checks above stop browsers and remote callers, not local programs. That is the
same trust boundary the UI already has: such a program can read every captured prompt
through the GET routes today, and can delete the capture folder directly if it runs as the
user.

## Alternatives
- **Wait for the cleanup in the POST.** Simpler, and the answer is the result. Rejected
  after review: 4–11 minutes on a realistic store, with the dialog locked, and a browser or
  proxy may drop the request while the cleanup goes on.
- **CLI only, no UI route.** Keeps ADR 0009 whole. Rejected: the user asked for it in the UI,
  and the CLI does not show what is on screen.
- **The gateway token as a login for this route.** The UI has no login, so the browser would
  need the token in the page or typed in; it adds a secret to handle without changing what a
  local program can do (it can read the config).
- **A custom header in place of the JSON content type.** Equivalent against browsers; the
  JSON body is needed anyway for the cutoff and the token.
- **Origin optional (allow when absent).** Some non-browser clients send none. Rejected: the
  route exists for the page, which always sends it.

## Consequences
- **Easier:** cleanup from the page, with the same numbers in the preview and the deletion.
- **Harder:** the UI is no longer read-only. The middleware must keep every other route on
  GET; a test asserts it for every route.
- **Commits us to:** treating the UI's listener as trusted by everything local. A route
  reachable from outside localhost would need the gateway token (AGENTS.md hard rules); this
  one is not.
- **Reversing:** removing the route and its handler; the store's cleanup stays reachable from
  the CLI and the schedule.
