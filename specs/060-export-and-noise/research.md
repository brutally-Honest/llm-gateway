# 060 research

## Decisions
- **D1** (2026-12-19) — Export renders through `ui.Export(ctx, reader, rules, skew, id, opts)`, used by both the route and `gateway export`. It builds the view with `SessionView` (the full build, no memos), not the handler's cached view, so the CLI and the UI cannot drift apart; an export is rare, so the cost of the full build is fine.
- **D2** (2026-12-19) — `internal/export` stays store-free: `ui.Export` reads the before and after copies and hands `export` a list of finished diff entries. The package keeps rendering only canonical view data plus those entries.
- **D3** (2026-12-19) — Options are checked before the store is read, so `?format=pdf` on an unknown session is 400, not 404. Unknown query keys are ignored, as on every other UI route.
- **D4** (2026-12-19) — Diff budget: each copy read is at most 1 MiB (`exportCopyMax`; a larger copy is "too big"), and the diff text of one export is at most 4 MiB (`exportDiffBudget`). After the budget every remaining change gets status `limit`. Per-diff lines stay at `effects.DiffMaxLines`. Peak memory is about two copies plus the budget.
- **D5** (2026-12-19) — A created file with no before copy diffs from empty, a deleted file to empty: the user asked for full file diffs, and an all-added diff is the honest view of a new file. A modified file with no before copy is `no_before`.
- **D6** (2026-12-19) — Binary means a NUL byte or invalid UTF-8 in either copy, the same test `utf8.Valid` the content route already reports.
- **D7** (2026-12-19) — Markdown diffs are fenced blocks (info string `diff`) with a backtick fence one longer than the longest backtick run, at least three, and CRLF and lone CR turned into LF first. A block quote (the rule for prompts) would render a diff of a Markdown file as headings and lists; inside a fence nothing renders, which is the stricter reading of the markdown.go rules.
- **D8** (2026-12-19) — File name: `session-<client>-<key>` with every run of characters outside `[A-Za-z0-9_-]` turned into one `-`, trimmed, the key part cut to 60 bytes, then `-<first 8 hex of sha256(id)>` so two keys that clean to the same text still get different names. The id is opaque and may hold anything.
- **D9** (2026-12-19) — JSON export version 1 embeds the session view exactly as `/api/sessions/{id}/view` serves it, rather than a second schema. The version moves when the wrapper changes or a view field is removed or renamed; added view fields do not move it.
- **D10** (2026-12-19) — Group sort: groups with a non-harness connection first, then by last seen, newest first, then by count (largest first), then host and port. The user opens this list to ask "what just talked to the network that no session explains?", so recency beats volume; harness groups are last because they are hidden by default and are the noise this feature exists to push down.
- **D11** (2026-12-19) — Grouping runs in SQL (`GROUP BY client, host, port` over the unassigned connections) and the harness label is computed in Go per group from the host, so no host list reaches the store or the browser. `harnessLookup` gives the same yes/no for every row of a host, whatever the row's client, so a group's label is the label of each of its rows.
- **D12** (2026-12-19) — The store's count (`unassigned_connections` on the sessions list and the live event) keeps its meaning, harness included, and is only the trigger to reload the groups; the numbers shown come from the groups response, which carries `connections` (same query family) and `harness`. One source on screen, one definition everywhere (AC16).
- **D13** (2026-12-19) — Groups expand to their rows only on the unassigned page; the list's section shows the first 10 visible groups and a link to the page, as it did with rows. Expanding in the section would put paging inside the sessions list.
- **D14** (2026-12-19) — The "show harness" choice is in memory, shared by the section and the page, and not saved: a saved choice would make the default no longer the default on the next visit.

## Notes
- Baseline on main (42214be), `BenchmarkUnassigned10k`, 500 sessions + 10,000 unassigned connections (9 in 10 to the harness host), `-benchtime 20x`, Ryzen 5 5600G:
  - sessions list (`/api/sessions?limit=50`): 9.43 ms/op
  - list's section (`/api/effects/unassigned?limit=10`): 0.16 ms/op, 2.7 KB
  - unassigned page (three pages of 5000): 36.1 ms/op, 2.73 MB of JSON, 35.8 MB allocated
- `effects_session` is `(principal_id, client, session_key, id)`; no index helps `session_key IS NULL`, so the count, the groups and a group's rows are scans of `effects`. No index is added (no migration).
- `/api/effects/unassigned` with no parameter returns file effects too; the count counts only `net_conn`.
- After (branch, same benchmark, `-count 3`, steady runs; the first run of each benchmark process is ~9 ms for the list in both, a warm-up):
  - sessions list: before 6.41–6.46 ms, after 6.42–6.64 ms. Unchanged: the list still runs the one `COUNT(*)`.
  - list's section (`/api/effects/unassigned/groups`): before 0.14–0.18 ms (10 rows), after 0.036–0.039 ms when nothing new was stored (D16) and 10.2–10.4 ms for the first read after a new effect (one scan and a `GROUP BY` over 10,000 rows; the grouping alone is 8 ms in `sqlite3`).
  - unassigned page: before 35.4–35.9 ms and 2.73 MB of JSON; after 0.93–0.95 ms memoised, 11.3–11.4 ms after a new effect, 1.6 KB of JSON. An opened group reads its rows: 0.87 ms for 200 rows of the 9,000-row harness group.
- Seed for the manual check: `internal/ui/seed060_test.go` (`LLMGW_SEED_060=<new dir>`). The store's foreign key from `effects.before_hash` to `content` refuses a before copy that was never stored, so a missing before copy is made in the manual check by deleting its blob file, as `api_export_test.go` does.

## Decisions (continued)
- **D4a** (2026-12-19) — Correction to D4: the budget is checked before each change, so the change that crosses 4 MiB is still written whole. One export can pass the budget by at most one diff (≤ `effects.DiffMaxLines` lines of copies ≤ `max_copy_bytes`, 256 KiB by default). The per-copy size check before reading uses the effect's stored size, which is the after copy's; a before copy is read and then dropped when over 1 MiB, so it is bounded by `max_copy_bytes` at capture.
- **D15** (2026-12-19) — `?port=` on the unassigned list accepts 0..65535: a connection stored with no port groups under port 0, and its group must still open.
- **D16** (2026-12-19) — The groups answer is memoised on `MAX(id)` of `effects`. Effects are only inserted (the store has no UPDATE or DELETE on the table), so an unchanged largest id means an unchanged answer; a new effect of any session reads again. The first read after a change still scans (10 ms at 10,000 rows); there is no index to make it cheaper without a migration.
- **D17** (2026-12-19) — The unassigned page opens its own live stream (the list's stream is stopped on every route change) and reads the groups again when the live count differs from what it shows. A count that arrives during a read triggers one more read, so the last change is not dropped. New groups close every opened group.
- **D18** (2026-12-19) — Group rows on the unassigned page read 200 at a time, with Show more.
