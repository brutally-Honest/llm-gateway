# 061: cleanup of old data

Checks the cleanup by age (the Storage section of Settings, the `gateway prune` command) against a temp gateway
with made-up data. It never touches your real gateway: no real ports, store, config or service.
Run the commands from the repo root, in zsh or bash. Use one terminal for the whole check, since
the commands use the `$T` it sets.

## Start a temp gateway

```sh
git switch main && git pull --ff-only
T=$(mktemp -d)
go build -o "$T/gateway" ./cmd/gateway
LLMGW_SEED_061="$T/store" go test ./cmd/gateway -run TestSeed061 -count=1  # about 2 minutes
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

- `git switch` puts the branch's code in your working tree. Build and seed run from it.
- `env -i` starts the temp gateway with an empty environment, so your shell's `GATEWAY_*`
  settings do not reach it. Only `PATH` and `HOME` are kept, and `HOME` is the temp folder.
- `effects: enabled: false` means the temp gateway opens no proxy listeners, so no traffic
  from your machine goes through it.
- The store is made-up data in `$T/store`, written by the seed test. Its sessions are dated
  by age from the moment you run the seed:

| Session | Last activity | What it is for |
|---|---|---|
| `today-1`, `today-2` | within the last hour | must stay |
| `ten-days-1`, `ten-days-2` | 10 days ago | must stay. `ten-days-1` shares its long system prompt with the 40- and 90-day sessions |
| `forty-days-1` (3 calls, 1 hook event), `forty-days-2` (2 calls) | 40 days ago | must go |
| `ninety-days-1`, `ninety-days-2` | 90 days ago | must go |
| `old-but-active` | 2 days ago (it started 90 days ago) | must stay whole |
| `long-sixty-days`, `long-fifty-days` (500 calls and 1 hook event each) | 60 and 50 days ago | must go. Each call resends the whole conversation so far, as Claude Code does; with two of them a 30-day cleanup takes over a minute, so its progress can be watched |

Also 3 calls with no session: from today, 40 days ago and 90 days ago. The 40- and 90-day
ones must go; today's stays.

## What to look at

Open the URL that `sleep 1` printed. Each item is a step to do, then what you should see.

1. **Storage in Settings.** The sessions page has no Storage area at its bottom any more.
   Click the gear in the header. Below **Theme** and **Style**, a **Storage** section shows
   the database, its WAL, the blob files and the free space inside the database. Close
   Settings. In the header there is no empty space between the live dot and the **?**
   button: the gap is the same as between **?** and the gear. Hover the dot: the tooltip
   says "Live updates connected". Tab from **?** goes straight to the gear.
2. **Errors in the step.** In **Delete data older than [N] days**, type `0` and press Enter.
   No second dialog opens: Settings swaps its content to a step titled "Check the number of
   days", with only **Back**, which has the focus. The dialog keeps its size. Press Enter:
   the main Settings view is back, still showing `0`, and the focus is on **Preview**.
3. **Preview with 30 days, by keyboard.** Type `30`. Click **Preview**. While it counts, the
   Storage line says "Looking…" and **Preview** is disabled. Settings then swaps to a step
   titled "Delete data older than 30 days?", in the same box (no jump, no second dialog), and
   **Back** has the focus. It
   should say **6 sessions** and **1,011 calls** (1,009 in the six old sessions and 2 with
   no session), with a rough size that comes back to the disk and the cutoff. If it counts the
   loose calls differently, write down what it says. Today's and the 10-day sessions must not be
   in the count. Press Tab several times: the focus goes round **Back**, **Cancel** and
   **Delete** and never leaves the dialog or goes into the hidden main view. Press Enter on
   **Back**: the main view is back with `30` kept, nothing is deleted, and the focus is on
   **Preview**. Click **Preview** again and press Esc: Settings closes. Open it again: it
   shows the main view. Click **Preview** again and click the dimmed page outside the
   dialog: Settings closes, as with Esc. Open it again and click outside it from the main
   view: it closes too. A click on the dialog's own blank space closes nothing. Click
   **Preview** again. Press Tab until **Delete** has the focus, then press Enter. While
   "Starting the cleanup…" shows (it is short), a click outside, Esc, **Back** and
   **Cancel** do nothing.
4. **While it runs.** Settings returns to its main view at once. The Storage section says "A cleanup is running
   since <time>: …", first getting ready, then hiding the old sessions, then "deleting
   sessions, N of 6 sessions done", then freeing space. Nothing in Settings moves as the line
   changes. **Preview** is disabled, and **Delete** is gone. In the header a small ring
   shows where the live dot was, and the dot is gone: a quarter of the ring turns until
   sessions are counted, then it fills as they go. Nothing in the header moves when it
   appears: **?** and the gear stay where they were. Hover it: the tooltip says the same as
   the Storage line. Close Settings and click the ring: nothing happens. Press Tab from the
   page's start: the focus goes from the breadcrumbs to **?**, skipping the ring. Open the same address in a second tab:
   it shows the same ring and the same running cleanup in Settings. Reload the first tab: it
   still does. The six old sessions leave the list as soon as they are hidden, before their
   rows are deleted.
5. **After Delete.** After a minute or two the Storage line says what was deleted, the ring in
   the header goes and the live dot is back in its place (nothing moves), and the list
   reloads by itself. No reload by hand. The result stays after a reload, until the next preview.
   `long-sixty-days` and `long-fifty-days` are gone whole: at no point did the list show
   either with fewer than its 500 calls. Only these sessions remain:
   `today-1`, `today-2`, `ten-days-1`, `ten-days-2` and `old-but-active`. (Use **Filter
   sessions** to find each one. The 7- and 30-day ranges may hide a session that is older than
   the range.) Open `ten-days-1`: its first prompt reads "prompt from 10 days ago, call 1", and
   its second reads "call 2". Both are whole, so the system prompt it shares with the deleted
   sessions is still there. On that page click **Export**, then click the dimmed page outside
   the export dialog: it closes, as with **Cancel** or Esc, and the focus is back on
   **Export**.
6. **Second preview.** Type `30` again and click **Preview**. The step titled "Nothing to
   delete" says "Nothing is older than 30 days." with only **Back**, which has the focus.
   Press Enter: the main view is back. The last result is gone from the Storage line, in the other tab too after a
   reload.
7. **Command line dry run.** In the same terminal, run:

   ```sh
   env -i PATH="$PATH" HOME="$T" "$T/gateway" prune --older-than 5d --dry-run -config "$T/config.yaml"
   ```

   It prints the cutoff and what would go: **2 sessions** (the two from 10 days ago), their
   **4 calls** and **1 hook event**, and asks nothing. Nothing is deleted: the sessions page still
   lists the same five sessions.

   Then the same for an agent, with no terminal (`</dev/null`):

   ```sh
   env -i PATH="$PATH" HOME="$T" "$T/gateway" prune --older-than 5d --dry-run --json -config "$T/config.yaml" </dev/null; echo "exit $?"
   env -i PATH="$PATH" HOME="$T" "$T/gateway" prune --older-than 5d -config "$T/config.yaml" </dev/null; echo "exit $?"
   ```

   The first prints one line of JSON (`"dry_run":true`, a `plan` with 2 sessions and 4
   calls, `"error":null`) and `exit 0`. The second returns at once, without waiting, saying
   to pass `--yes` or `--dry-run`, with `exit 2`. Nothing is deleted.
8. **Themes and width.** In **Settings** (the gear), switch between light and dark. Check the
   Storage section, the header's ring and the cleanup step in both. Then make the browser
   window about 1400 px, 760 px and 420 px wide (or use the browser's device mode). At each
   width the Storage line and its controls wrap inside Settings, the step keeps the dialog's
   size, nothing is cut off, nothing overlaps, and the header keeps its layout with the ring
   shown or the dot.

Keyboard: in Settings, Tab and Shift+Tab reach the input and **Preview**; in the step they go
round **Back**, **Cancel** and **Delete** and never leave the dialog. Enter or Space activates
them. Esc closes Settings, but not while Delete is being sent.

## If something looks wrong

Note the step number and what you saw, then stop there. Do not try to fix the temp gateway.

## Cleanup

```sh
pkill -f "$T/config.yaml" ; rm -rf "$T"
```

The temp gateway runs as `./gateway -config $T/config.yaml` (it is started from inside `$T`),
so `pkill -f` matches the full path of its config file, which only this temp gateway has on
its command line. A pattern of `$T/gateway` would match nothing.
