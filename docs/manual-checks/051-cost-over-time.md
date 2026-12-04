# 051: cost and tokens over 7 and 30 days

Covers item #22 (cost and tokens for 7 and 30 days)
(AC11 to AC14): the range picker on the Sessions page tiles. Not yet run. Fill in "Seen"
with the date and the result when it is.

## Setup

1. Never point a check at the running gateway (`llm-gateway.service`, ports 7195–7199) or
   at the real HOME. Never run a gateway, Chrome and a test run at the same time.

2. Copy the store. `sqlite3 <store>/gateway.db ".backup <copy>/gateway.db"`, then
   `cp -a <store>/blobs <copy>/`. Use a store with about 6,000 calls over 3 weeks or more,
   so 30 days is the heavy case.

3. Write a throwaway config: `listen_addr 127.0.0.1:17197`, `ui.listen_addr 127.0.0.1:17199`,
   `effects.network` proxy listeners on 17198 and 17195, effects off, and `capture.dir` set to
   the copy. Run the gateway inside `systemd-run --user --scope -p MemoryMax=4G`.

4. Open `http://127.0.0.1:17199/` in a Chrome with a throwaway profile (DevTools open on the
   Network tab, "Disable cache" off).

5. When done, stop the gateway and the browser, and delete the copy.

## Checks

Each check gives what to do, the expected result, then the result seen.

### 1. Picking each range (AC11)

Click **Today**, **7 days**, **30 days** in turn. After each, read the tiles and the
heading.

Expected: the heading reads "today", "last 7 days", "last 30 days". The numbers grow with
the range (calls, sessions, input, output, cost). For 7 days, the model-calls tile equals
the sum of `daily.calls` in the answer to `GET /api/today?bucket=day&since=...` (DevTools,
Network tab). The sparklines
have one bar per day (7 and 30) and per hour for Today. The request's `since` is local
midnight 6 and 29 days back.

Seen:

### 2. Loading state (never old numbers under a new label)

Throttle the network to "Slow 3G" in DevTools, or restart the gateway and click **30 days**
at once. Watch the tiles right after the click.

Expected: the seven tiles show "…" with no old numbers and no sparklines, until the answer
arrives. The picked button is pressed at once.

Seen:

### 3. Reload keeps the range (AC14)

Pick **7 days**, reload the page (F5). Then pick **Today**, reload.

Expected: after the first reload the 7 days button is pressed, the heading reads "last 7
days" and the tiles show "…" and then the 7-day totals; after the second, Today.

Seen:

### 4. Unpriced model (AC13)

On a store that holds a call of a model with no price (or check the cost tile's hover on
30 days if one exists), hover the cost tile.

Expected: the hover names the model ("left out: no price for ..."); the cost is the sum of
the priced calls (with a "≥" when partial), or "—" when none was priced. No error banner.

Seen:

### 5. Timing (AC12)

In DevTools, read the `today` request's time for each pick.

- Warm: with the gateway already running and the 30 days answered once, click **Today**,
  then **30 days**, three times. Expected: each answer arrives within 250 ms.
- After a restart: stop the gateway, start it, load the page with **30 days** stored (or
  click it as the first request). Expected: the first `today` answer within 2.5 s.

Measured before the build on a copy of a real store (6,117 calls over 22 days): about 71 ms
warm and about 1.95 s on the first request after a restart. The time goes to reading each
call's usage events once; a memo keeps them afterwards.

Seen:

### 6. Daylight-saving week

If the machine's zone has a daylight-saving change within the last 30 days, check the
`daily.starts` of a 30-day answer in DevTools.

Expected: every entry ends at `T00:00:00` and the offset changes at the change; the day of
the change is 23 or 25 hours long.

Seen:
