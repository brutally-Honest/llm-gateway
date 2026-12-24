# 063: secret alerts

Checks that a session that touched a secret says so under "Needs a look", with made-up data
and a temp gateway. It never touches your real gateway: no real ports, store, config or
service. Run the commands from the repo root, in zsh or bash. Use one terminal for the whole
check, since later steps use the `$T` and `$GW` it sets.

## Start a temp gateway

```sh
git switch main && git pull --ff-only
T=$(mktemp -d)
go build -o "$T/gateway" ./cmd/gateway
LLMGW_SEED_063="$T/store" go test ./cmd/gateway -run TestSeed063 -count=1
read API UI < <(python3 -c 'import socket
s=[socket.socket() for _ in range(2)]
[x.bind(("127.0.0.1",0)) for x in s]
print(*[x.getsockname()[1] for x in s])')
cat > "$T/config.yaml" <<EOF
listen_addr: 127.0.0.1:$API
ui:
  listen_addr: 127.0.0.1:$UI
effects:
  enabled: false
capture:
  dir: $T/store
EOF
env -i PATH="$PATH" HOME="$T" "$T/gateway" -config "$T/config.yaml" >"$T/gateway.log" 2>&1 &
GW=$!
sleep 1; echo "open http://127.0.0.1:$UI"
```

The store is made-up data in `$T/store`, written by the seed test. The keys in it are made
when the test runs, and none is real. `env -i` keeps your shell's settings away from the
temp gateway, and `effects: enabled: false` means no traffic from your machine goes through
it.

## What to look at

Open the URL that `sleep 1` printed. Each item is a step to do, then what you should see.

1. **Sessions page.** The row of `s063-secrets` (its title is "Start the server with the
   local settings.") says "5 secrets touched". The row of `s063-many` says "1 secret
   touched, 11 failed tool calls". The row of `s063-blocked` ("Read the local settings.") says
   "1 secret touched, 3 secret attempts, 2 failed tool calls". The row of `s063-clean` says
   nothing, and the **Needs a look** filter hides it.
2. **The items.** Open `s063-secrets`. "Needs a look" has, in this order: "Read .env"
   (turn 1), "AWS access key in a tool result" (turn 2 · Bash), "Bash command names
   ~/.aws/credentials" (turn 2), "GitHub token in a prompt" (turn 3) and "Edit
   config/server.pem" (turn 4). Nothing names `.env.example`, and no item shows a key or a part of one.
3. **Open an item.** Click "Read .env". The tool call's dialog opens. Press Esc, then click
   "GitHub token in a prompt". The page moves to turn 3. The prompt is shown as sent, token
   included: an alert hides nothing.
4. **Secrets first.** Open `s063-many`. "Read .env" is the first item, above the failed
   tools, and the list ends with "and 4 more".
5. **Attempts.** Open `s063-blocked`. The first item is "AWS access key in a tool result"
   (turn 3 · Bash): the command failed, but it printed the key. Then come "Tried to read .env
   (blocked)" for the denied Read (turn 1) and for the sandboxed Bash command (turn 2), and
   "Tried to read ~/.aws/credentials (failed)" (turn 3).
6. **Alerts off.** Stop the temp gateway, add the setting and start it again:

   ```sh
   kill "$GW"; wait "$GW"
   printf '  secret_alerts:\n    enabled: false\n' >> "$T/config.yaml"
   env -i PATH="$PATH" HOME="$T" "$T/gateway" -config "$T/config.yaml" >"$T/gateway.log" 2>&1 &
   GW=$!
   ```

   Reload the page. `s063-secrets` has no secret item and its row says nothing about
   secrets. `s063-many` still lists its failed tools.

## If something looks wrong

Note the step number and what you saw, then stop there. Do not try to fix the temp gateway.

## Cleanup

```sh
kill "$GW"; wait "$GW"
rm -r "$T"
```

`$GW` is the process id of the temp gateway this terminal started, so nothing else is
stopped.
