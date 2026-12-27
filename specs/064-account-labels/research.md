# Research: account labels (064)

## Decisions
- **D1** (2026-12-24) — The organisation's label is "org " and 6 hex digits of SHA-256 over a fixed text and the id. The id is a random UUID (122 random bits), so 24 bits of a hash can neither be turned back into it nor be guessed; someone who already has an id could check it against a label, which tells them nothing they could not read from the stored header. Two of a user's organisations share a label once in 16 million.
- **D2** (2026-12-24) — The label is made from the response header, not from `metadata.user_id` — the header names who was billed, and it is there whatever the client is.
- **D3** (2026-12-24) — The folder and the organisation are read when the view is built and kept with the cached view and list row; no store change — one hook payload is read per session, once per build.
- **D4** (2026-12-24) — The user's name for a folder is put on when a view or a row is served, never cached — a changed name needs no rebuild.
- **D5** (2026-12-24) — The names are under `ui.accounts` and can be set in the file only — they change only what is shown, and their keys are paths, which no env var name can hold.
- **D6** (2026-12-24) — The filter takes a label, or the folder in either form — the page sends the label, and a script can use the folder, which does not change with the config.
- **D7** (2026-12-24) — The accounts the filter offers are the named ones and those of the sessions read since the start. The background pass reads every session after a start, so the list is complete soon after; a deleted account's entry stays until the next start.
- **D8** (2026-12-24) — "unknown" cannot be a name — it would be mixed up with sessions that have no hook data.
- **D9** (2026-12-24) — A folder under the home folder is kept as `~/…` when the config is loaded — `~/.claude` and `/home/me/.claude` are one folder, and writing both is reported as a duplicate key.
- **D10** (2026-12-24) — The list shows the account in the line under the title, not in a column of its own — the table is already wider than a narrow window, and a new column would have squeezed the others.
- **D11** (2026-12-24) — No ADR: nothing is stored, and the label can be changed or taken out again without touching a store.
- **D12** (2026-12-24) — When only the account changes, the old rows stay and are swapped with the answer. If the answer takes longer than 0.4 s they fade, so a slow read does not look like a finished one. A change of **Show** or of the search text still shows the loader, as before: the request was about the account.
- **D13** (2026-12-24) — A page that reloads has no old rows to keep, so the sessions list shows nothing until its rows are read, 0.4 s at most, and then the whole page at once. The page's plain background shows for that moment (about 50 to 70 ms on a local gateway), as it did before while the page's own files loaded. Keeping the rows in the browser's storage was rejected: titles and folders would then be stored outside the capture folder, and a deleted session could show again.
- **D14** (2026-12-24) — The two tiles that can have a chart keep its place while there is none. The list used to move down 24 px on load when the charts arrived; the cost is a slightly taller tile on a day with no calls.
- **D15** (2026-12-24) — The facts under a session's title are the page's own `.pill` chips. The time span has no label, since it reads as a time by itself; the organisation's chip takes the "org" of the server's label as its own label, so the word is not there twice.
- **D16** (2026-12-24) — A list row writes "account" before a name as well as before a folder: "personal" alone reads as a folder or a tag.
- **D17** (2026-12-24) — Corrects D15: the facts are plain text with a quiet label, not `.pill` chips. With their border they looked like the Export button under them. A tint with no border was tried first and rejected: in the dark theme it is the same grey as the button's fill (35 against 33 of 255), and the button's border is faint.

## Notes
- (2026-12-24) One real call was made with Claude Code 2.1.357 (`claude -p "say hi"`) through a temporary gateway with its own config and store; only names and shapes were read, and the store was deleted afterwards. Response headers: `Anthropic-Organization-Id` (a UUID) and `Anthropic-Workspace-Id`. Request `metadata.user_id`: a JSON text with `device_id`, `account_uuid`, `session_id` and `cc_entrypoint`.
- (2026-12-24) All three hook payloads of that call (prompt, turn end, session end) had `transcript_path`, in the form `<config folder>/projects/<project>/<session id>.jsonl`. A SessionStart event never arrived as an http hook, so the first prompt's event is the first that can name the folder.
- (2026-12-24) **Speed, 500 sessions** of 20 calls and 20 hook events each (a temporary benchmark run on main and on this branch, medians of 3 runs of 100, a Linux desktop):

  | | main | 064 |
  |---|---|---|
  | List, everything cached | 16.30 ms | 16.50 ms |
  | List, nothing cached | 17.25 ms | 17.46 ms |
  | First view of one session | 4.35 ms | 4.44 ms |

  The difference is 1 to 2% (0.1 to 0.2 ms), so there is no reason for a store change. AC10 says the list does not get slower: it does, by about 1%, and that is noted as a deviation in the PR.
- (2026-12-24) **Page check** in headless Chrome at 1400, 760 and 420 px, dark and light: nothing over the sticky header, no sideways scroll of the page, and no movement when an account is picked. The list moves as much on load as on main. The session page moves on load on main too; at 420 px it moves slightly more (0.32 to 0.34 and 0.33 to 0.37), because the line under the title wraps to more lines there.
- (2026-12-24) **Correction to the page check above**: "no movement when an account is picked" was true, but each pick emptied the list and showed "Loading sessions…" until the answer came. Recorded frame by frame with a 60 ms delay on every request: the old rows now stay until the new ones replace them, at the same position. On a reload the painted frames are the plain background and then the page with its rows; before, a frame with the loader came between them. The list's layout shift on load went from 0.013 to 0.018 down to 0 at all three widths.
