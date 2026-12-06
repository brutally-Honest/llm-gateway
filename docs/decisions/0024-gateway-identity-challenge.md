---
status: accepted
date: 2026-12-05
---

# 0024 — The claude function checks the gateway's identity by challenge-response

## Context
The `claude` shell function routed Claude Code through the gateway whenever something
answered 200 on the API port (spec 052, #29, issue I8). On a shared machine another user
can bind that port while the gateway is stopped, and Claude Code then sends credentials and
prompts to that program. A fixed marker in the answer doesn't help, since a squatter can
copy it, and a token returned by a route can be read by anyone who can reach the route.

## Decision
- At each start the gateway writes 32 random bytes to a token file of mode 0600 (folder
  0700). Install resolves the file's absolute path once and passes it to the service as
  `-token-file`, and writes it into the shell block, as with the uncaptured-runs record
  (spec 051 D8, D9).
- `GET /api/identity?nonce=<hex>` on the API listener answers HMAC-SHA256 under the token,
  over the listen address (host:port) and the nonce. Binding the address means a gateway on
  another address holding the same token can't answer for a squatter that relays the
  nonce. No route returns the token.
- `gateway probe` reads the token file and trusts it only when it is a regular file, not a
  link, owned by the user, not readable by others, in a folder only the user can write. It
  sends a fresh random nonce and exits 0 only when the answer matches, within 1 s. The
  gateway refuses to write its token into a folder others can write, and then answers
  "unknown". The shell function calls the installed binary by its path and falls back to
  plain `claude` on any other result, recording the uncaptured run.

## Alternatives
- **Return the token from the health route and compare in the shell.** Simple, but anyone
  who can reach the route reads the token, and a squatter replays it.
- **Do the HMAC in the shell with openssl.** No new subcommand, but `openssl` becomes a
  runtime dependency, and its flags differ between LibreSSL and OpenSSL.
- **Check the port's owner (lsof, ss).** Not available everywhere, and the owner of a
  socket on another user's process is often hidden.

## Consequences
- The shell function no longer runs `curl`; each launch runs the gateway binary once
  (a few milliseconds).
- A gateway started by hand without `-token-file` is never trusted by the function; the
  run goes to plain `claude` and is counted as uncaptured.
- Shell blocks from before this change keep their `curl` check until the next install.
- Known limit: the check runs once, when `claude` starts. If the gateway stops after a
  passing check and another program takes the port, that session's later requests go to
  it. Closing this needs the client to check every connection, which this gateway can't
  do for a client it does not run.
- Cost of reversing: the route, the subcommand and the flag are removed and the shell block
  goes back to `curl`; every user must re-run install to pick up the new block.
