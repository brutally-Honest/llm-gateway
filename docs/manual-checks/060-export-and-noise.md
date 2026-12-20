# 060: export and unassigned noise

Checks the export from the session page and from the sessions list, and the grouped
unassigned connections, against a temp gateway with made-up data. It never touches your real
gateway: no real ports, store, config or service. Run the commands from the repo root, in zsh
or bash. Use one terminal for the whole check, since the cleanup uses the `$T` it sets.

## Start a temp gateway

```sh
git fetch origin && git switch feat/060-export-and-noise
T=$(mktemp -d)
go build -o "$T/gateway" ./cmd/gateway
LLMGW_SEED_060="$T/store" go test ./cmd/gateway -run TestSeed060 -count=1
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
effects:
  enabled: false
EOF
(cd "$T" && env -i PATH="$PATH" HOME="$T" ./gateway -config "$T/config.yaml" >"$T/gateway.log" 2>&1 &)
sleep 1; echo "open http://127.0.0.1:$UI"
```

What each part does:

- `git fetch` and `git switch` put the branch's code in your working tree. Build and seed
  run from it.
- `env -i` starts the temp gateway with an empty environment, so your shell's `GATEWAY_*`
  settings do not reach it. Only `PATH` and `HOME` are kept, and `HOME` is the temp folder.
- `effects: enabled: false` means the temp gateway opens no proxy listeners, so no traffic
  from your machine goes through it.
- The store is made-up data in `$T/store`, written by the seed test.

## What to look at

Open the URL that `sleep 1` printed. Each item is a step to do, then what you should see.

1. **Sessions page.** Find "Unassigned connections (10000)". It lists about 31 groups, not
   10,000 rows, and says "9000 connections from claude-code's own traffic hidden" with a
   **Show them** button.
2. **Show them.** Click it. `api.anthropic.com:443` with the ⚙ harness label appears near the
   top. Then click **Hide them**, and reload the page. The traffic is hidden again.
3. **All unassigned connections.** Click the "All 10000 unassigned connections" link. If the
   harness groups are hidden, click **Show them** first. You should see a groups table and a
   list of 3 file effects. Focus `api.anthropic.com:443` and press Enter. It opens its
   connections: 200 rows, and a **Show more** button. A host written as `<b>evil</b>.example`
   shows as plain text, with the tags visible, not bold.
4. **Export dialog.** Open the session whose title starts with three backticks (type `s060`
   or the title in **Filter sessions**). Click **Export…** under the title. The dialog shows
   Markdown checked, JSON, **Include full file diffs** off, and the warning "The file holds
   prompts, replies and tool output as sent, secrets included. Nothing is redacted." above
   **Download**. Press Esc. The dialog closes and focus is back on the Export button.
5. **Markdown download with diffs.** Open the dialog again, turn on **Include full file
   diffs**, and click **Download** (Markdown). The file goes to `~/Downloads`, with a name
   like `session-claude-code-etc-passwd-x-md-<8 hex>.md`. Open it in a text editor. It has a
   `## File diffs` section. `image.bin` says binary, and `missing-before.txt` says there is no
   earlier version. Nothing from the captured text became a heading, a list or a link. (The
   `s060-big` session, exported the same way, ends its diff with "diff truncated": it is cut
   at 2,000 lines.)
6. **JSON matches the command line.** Download the JSON with **Include full file diffs** on.
   Copy the session id from the address bar, `#/sessions/<id>`, and decode any `%` escapes.
   Then run this, with the id in place of the placeholder:

   ```sh
   env -i PATH="$PATH" HOME="$T" "$T/gateway" export -config "$T/config.yaml" -format json -diffs '<session id>' > "$T/cli.json"
   cmp "$T/cli.json" ~/Downloads/<file>.json && echo same
   ```

   `cmp` prints nothing and "same" shows when the bytes match. Replace `<file>.json` with the
   name the browser saved.
7. **Export from the list.** Go back to the sessions page. Rows have no Export button. Above
   the list, right of the filter (under it on a narrow window), there is an empty space and no
   bar; Tab from the filter buttons goes past it to the table. Tick one row's checkbox: a bar
   appears in that space saying "1 selected", and nothing on the page moves. Click **Export selected…**: the dialog
   says "Export this session", and the session does not open. Close it and untick the row.
   Tick two rows' checkboxes. The bar says "2 selected" with **Export selected…** and
   **Clear**. Click **Export selected…**: the dialog says "Export 2 sessions". Download it: the
   file is named `sessions-2-<8 hex>.md` and holds "Session 1 of 2" and "Session 2 of 2" in the
   list's order. Click **Clear**: no row stays ticked.
8. **Themes and width.** In **Settings** (the gear), switch between light and dark. Check the
   unassigned section on the sessions page and the export dialog in both. Then make the browser
   window about 420 px wide (or use the browser's device mode). The text should wrap, and
   nothing should be cut off or overlap.

Keyboard: Tab and Shift+Tab reach the **Show them** button, the group buttons, the row
checkboxes and the Export buttons (session page and selection bar). Enter or Space activates them. Esc closes the dialog.

## If something looks wrong

Note the step number and what you saw, then stop there. Do not try to fix the temp gateway.

## Cleanup

```sh
pkill -f "$T/config.yaml" ; rm -rf "$T"
```

The temp gateway runs as `./gateway -config $T/config.yaml` (it is started from inside `$T`),
so `pkill -f` matches the full path of its config file, which only this temp gateway has on
its command line. A pattern of `$T/gateway` would match nothing.

The files you downloaded to `~/Downloads` hold only made-up data. You can delete them.
