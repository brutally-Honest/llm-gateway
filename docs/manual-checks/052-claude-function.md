# 052: the claude function with the gateway up, down and impersonated

Covers spec 052 #29 (AC12-AC16, E14, E15) and its interplay with #24's uncaptured-run record.

Status: **run 2026-12-06**. The tests run the function in bash and zsh with a fake `claude` and a
fake `gateway`. These checks use the real ones and a real service. Fill in "Seen" with the
date and the result when each is run.

## Setup

1. Use a throwaway user or a container with a user service manager. Never run these against
   your own home folder, config, service or capture store, and never stop the gateway your own
   Claude Code session runs through.
2. Build the branch with `make build`, then copy `bin/gateway` to the throwaway user. As that
   user, run `./gateway install --yes` and install Claude Code, which install offers to do.
3. Open a new terminal, so the `claude` function from the shell block is loaded. Check with
   `type claude`: it should show a function that calls `"$HOME/.local/bin/gateway" probe`.
4. When done, run `./gateway uninstall --yes --purge`, then delete the user or the container.

## Checks

Each check gives what to do, the expected result, then the result seen.

### 1. Gateway up: claude goes through it (AC13)

Run `claude -p "say hi"`.

Expected: no "llm-gateway: … starting plain Claude Code" line, and the session appears on the sessions page
(`http://127.0.0.1:7199`). `wc -l ~/.local/state/llm-gateway/uncaptured-runs` doesn't grow.

Seen: 2026-12-06, Ubuntu 24.04 systemd container (Docker, user gw): pass. No fallback line, the capture store grew and `uncaptured-runs` was unchanged.

### 2. A new token at each start, private (AC15)

Run `stat -c '%a %U' ~/.local/state/llm-gateway/gateway-token` (on macOS,
`stat -f '%Lp %Su'`), then `sha256sum` the file. Restart the service with
`systemctl --user restart llm-gateway`, or `launchctl kickstart -k gui/$UID/dev.llm-gateway`
on macOS, and hash the file again.

Expected: mode `600`, owned by the user, and a different hash after the restart. Then run
`curl -s 127.0.0.1:7197/healthz` and `curl -s 127.0.0.1:7199/api/health`: neither body
contains the token's hex, which you can get with `xxd -p -c64` on the file.

Seen: 2026-12-06, Ubuntu 24.04 systemd container (Docker, user gw): pass. Mode `600`, owner `gw`, a new hash after the restart, and the token is in neither the `/healthz` nor the `/api/health` body.

### 3. Gateway down: plain claude, and the run is recorded (AC16, #24)

Stop the service with `systemctl --user stop llm-gateway`, or `launchctl bootout
gui/$UID/dev.llm-gateway` on macOS. Run `claude -p "say hi"`, then time the check:
`time "$HOME/.local/bin/gateway" probe -url http://127.0.0.1:7197 -token-file
~/.local/state/llm-gateway/gateway-token`.

Expected: "llm-gateway: gateway not answering, starting plain Claude Code; run gateway doctor" on stderr, then Claude Code
answers. `uncaptured-runs` gains one line, and `./gateway doctor` counts it. The probe exits 1
in well under a second.

Seen: 2026-12-06, Ubuntu 24.04 systemd container (Docker, user gw): pass. The fallback line was printed, `uncaptured-runs` gained one line, the probe exited 1 in 0.005 s and doctor counts the run.

### 4. Something else on the port: not trusted (AC12, AC14)

With the service still stopped, run a stand-in on the API port that answers like a gateway:
`python3 -m http.server 7197 --bind 127.0.0.1`. In another terminal, run `claude -p "say hi"`.

Expected: the fallback line and plain Claude Code. The stand-in's log shows only
`GET /api/identity?nonce=…` and never a model request. Stop the stand-in and start the service
again.

Seen: 2026-12-06, Ubuntu 24.04 systemd container (Docker, user gw): pass. The stand-in saw only `GET /api/identity`.

### 5. A replayed answer is not trusted (AC14)

With the service up, save one answer:
`curl -s "127.0.0.1:7197/api/identity?nonce=$(head -c32 /dev/urandom | xxd -p -c64)" > /tmp/ans`.
Stop the service and serve that file for every path, for example with a five-line Python
server on 127.0.0.1:7197 that always returns `/tmp/ans` with status 200. Run `claude -p "say hi"`.

Expected: the fallback line. The saved answer doesn't match the new nonce.

Seen: 2026-12-06, Ubuntu 24.04 systemd container (Docker, user gw): pass. The replayed answer was rejected.

### 6. The installed binary missing (E15)

Run `mv ~/.local/bin/gateway ~/.local/bin/gateway.off`, then `claude -p "say hi"`. Move the
binary back when done.

Expected: the fallback line, plain Claude Code and one more uncaptured line. No "command not
found" error stops the run.

Seen: 2026-12-06, Ubuntu 24.04 systemd container (Docker, user gw): pass. Fallback line, no "command not found", and `uncaptured-runs` gained one line.

### 7. A gateway started by hand without -token-file (E14)

Stop the service. Run `./gateway -config ~/.config/llm-gateway/config.yaml`, without
`-token-file`, then run `claude -p "say hi"`.

Expected: the fallback line. The gateway answers `{"known":false}`, so it isn't trusted. With
the command `./gateway install --no-service` prints, which includes `-token-file`, the next
`claude` goes through the gateway.

Seen: 2026-12-06, Ubuntu 24.04 systemd container (Docker, user gw): pass. Without `-token-file` the gateway answered `{"known":false}` and claude fell back; started with it, claude went through the gateway. The `--no-service` command's `ExecStart` has `-token-file`.
