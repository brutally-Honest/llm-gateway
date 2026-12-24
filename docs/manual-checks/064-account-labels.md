# 064: account labels

Checks the account label on the sessions list and the session page, and the account filter,
against a temp gateway with made-up data. It never touches your real gateway: no real ports,
store, config or service. Run the commands from the repo root, in zsh or bash. Use one
terminal for the whole check, since the cleanup uses the `$T` it sets.

## Start a temp gateway

```sh
git switch feat/064-account-labels   # or main, once it is merged
T=$(mktemp -d)
go build -o "$T/gateway" ./cmd/gateway
LLMGW_SEED_064="$T/store" LLMGW_SEED_HOME="$T" go test ./cmd/gateway -run TestSeed064 -count=1
read API UI < <(python3 -c 'import socket
s=[socket.socket() for _ in range(2)]
[x.bind(("127.0.0.1",0)) for x in s]
print(*[x.getsockname()[1] for x in s])')
cat > "$T/config.yaml" <<EOF
listen_addr: 127.0.0.1:$API
capture:
  dir: $T/store
ui:
  listen_addr: 127.0.0.1:$UI
  accounts:
    ~/.claude-personal: personal
effects:
  enabled: false
EOF
(cd "$T" && env -i PATH="$PATH" HOME="$T" ./gateway -config "$T/config.yaml" >"$T/gateway.log" 2>&1 &)
sleep 1; echo "open http://127.0.0.1:$UI"
```

`env -i` starts the temp gateway with an empty environment, so your shell's settings do not
reach it. `HOME` is the temp folder, and the seed's account folders are under it, so they show
as `~/.claude` and `~/.claude-personal`. Only the second has a name.

## What to look at

1. **The list.** Seven sessions. The line under each title names the account after the folder:
   "account ~/.claude", "account personal", or "account unknown" (two sessions, with no folder). Hover a line:
   the full folder and an `org` label.
2. **The filter.** **Account** offers "All accounts", `personal`, `~/.claude` and `unknown`.
   Pick `personal`: two sessions, `account=personal` in the address bar. The old rows stay until
   the new ones replace them, with no "Loading sessions…" between, and nothing moves. Reload:
   the page comes back with the two rows in place. Then click **Needs a look** and search `zzz`: the empty list names all three.
   **Clear** resets them.
3. **Session page.** Open "Move the invoice job to the side account." Under the title is
   one item of plain text per fact: the time, the folder, "Account ~/.claude", two organisations and the
   client. Open "Tidy up my shell aliases.": "Account
   personal · ~/.claude-personal" and one organisation. Its **Export** in Markdown has an Account row.
4. **A new name.** Add `~/.claude: work` under `accounts` in `$T/config.yaml`, stop the temp
   gateway with `pkill -f "$T/config.yaml"`, and run the `env -i` line again. After a reload
   the old sessions say `work`, and their session page still shows `~/.claude`.
5. **Themes and width.** Check the list and a session page in light and dark, and at about
   420 px wide. The filter row and the facts wrap, the facts never look like the **Export**
   button below them, and the page does not scroll sideways.

## If something looks wrong

Note the step number and what you saw, then stop there. Do not try to fix the temp gateway.

## Cleanup

```sh
pkill -f "$T/config.yaml" ; rm -rf "$T"
```

`pkill -f` matches the full path of the temp gateway's config file, which only it has on its
command line.
