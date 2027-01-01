# 078: research

## Decisions
- **D1** (2027-01-01) — Deltas use zstd `SpeedBetterCompression` with the full copy as raw dictionary. The
  default level keeps 128 K positions, so it forgets most of a large dictionary: a 5.4 MB body gave a
  2.17 MB delta there and 35 KB here, in 25 ms against 39 ms for a whole copy. Up to 1 MiB for both together the
  default level is used: there it is as small, in half the time (1.25 MB body: 37 KB in 7 ms, 33 KB in
  11 ms).
- **D2** (2027-01-01) — A full copy and a body above 16 MiB together are not paired; the body is stored
  whole. The window is then 16 MiB at most and one encode allocates about 24 MB. Above that this level
  forgets too (12 MB body: 779 KB) and the window doubles. One recording encode runs at a time.
- **D3** (2027-01-01) — "The delta is not smaller than half" is judged on the delta that was just
  written: it is stored, and the next body is stored whole. To judge it before storing would encode the
  body twice, which the design forbids.
- **D4** (2027-01-01) — A full copy is usable when its common start and common end with the new body cover
  at least half of the shorter one. A client puts the same tools and system prompt at the end, so the
  start alone would refuse good copies of short conversations.
- **D5** (2027-01-01) — A delta file is `<hash>.<hash of the full copy>.delta`. Two writers can choose
  different full copies for one body at the same time; with one name for both, the row could name one
  and the file need the other.
- **D6** (2027-01-01) — Migration 10 also adds the small table `whole_bodies`: request bodies that stay
  whole, by the rules, as the full copy of deltas, or because the conversion could not make them smaller.
  Without it nothing says "looked at", and the conversion would try such bodies at every start. What is
  left is the request bodies in a file with no base and no row there.
- **D7** (2027-01-01) — The switch of a row commits with `synchronous = FULL`. The store runs on NORMAL,
  where a power failure can take back the last commits; the old file would then be gone for a row that
  still wants it.
- **D8** (2027-01-01) — The old file goes in a write transaction of its own that looks at the row again. A
  call sent again in between could have made the body whole again.
- **D9** (2027-01-01) — The group's size is counted from the rows and files at each write (at most 25
  lookups), not kept in memory, so two processes and the conversion cannot disagree about it.
- **D10** (2027-01-01) — A row whose delta or full copy is missing is healed by storing the body whole
  when it is sent again.
- **D11** (2027-01-01) — The sweep of a cleanup also removes temporary files older than ten minutes: a
  stop in the middle of a write left them for good. The conversion runs the same sweep when it starts.

## Notes
- SQLite: the store's transactions are deferred, so the first statement must be a write. A read first can
  fail with "busy" when another process writes in between, and no timeout helps.
- Only `gateway dump` and the page's raw body view read request bodies. Session pages and exports read
  parsed content, so a rebuild costs nothing there.
- Measured on made-up conversations (base and body differ by 5 messages of 16 KB):

  | Body | Whole | Delta | Encode | Decode |
  |---|---|---|---|---|
  | 0.5 MB | 198 KB | 35 KB | 9 ms | 0.4 ms |
  | 2.8 MB | 1.1 MB | 34 KB | 14 ms | 1.1 ms |
  | 5.4 MB | 2.2 MB | 36 KB | 25 ms | 1.9 ms |
  | 7.5 MB | 3.0 MB | 39 KB | 35 ms | 5.1 ms |
  | 12.8 MB | 5.1 MB | 779 KB | 77 ms | 7.3 ms |
