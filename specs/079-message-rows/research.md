# 079: research

## Decisions
- **D1** (2027-01-01) — The design, one full list and shares of it, was chosen by the human. Sharing with
  the call before takes 0.02 GiB instead of 0.27 but reads 3.5 times slower. → ADR-0034
- **D2** (2027-01-01) — "The last few full lists of the session" are those that its last 64 calls have or
  share, at most eight. Counted by when a list was stored, a main conversation would lose its list while
  subagents make new ones, and a session of many short calls would be searched from end to end.
- **D3** (2027-01-01) — A call shares only from a call that started at the same time or earlier. Deleting
  newest first is then right by itself; the check that nothing shares from a call stays as well.
- **D4** (2027-01-01) — Lists are compared by a sha256 of each row, kept in memory for the last full lists
  (16 MiB at most). Calls of one session arrive one after the other, so the rows are read from disk only
  after a start.
- **D5** (2027-01-01) — How many rows of their own the sharing calls have is read from the rows at each
  write (one lookup a call), not kept in memory, so it is right after a start and after a cleanup.
- **D6** (2027-01-01) — A call that must go while another still shares from it gives that call its own rows
  first. Recording never makes this case; without it such a cleanup would never end.
- **D7** (2027-01-01) — A trigger refuses to delete a shared row. A gateway from before the upgrade that
  still runs would delete rows first and meet the foreign key only at the call itself.
- **D8** (2027-01-01) — The upgrade renames the old table and builds the new one under its real name, so
  it runs the same code as recording, and the schema text is that of a new store.
- **D9** (2027-01-01) — "Still to do" for the file is a column of `prune_state`, set in the transaction of
  step 1, so it cannot be lost or be there without it.
- **D10** (2027-01-01) — The upgrade holds a lock (`flock`) on the store's folder. The system ends it with
  the process, so nothing is left over. Not on the database file: closing any handle of that file ends
  SQLite's own locks on it.
- **D11** (2027-01-01) — `gateway prune` never upgrades a store: it can run beside a gateway, and would
  hold the write lock for minutes. It says that the store is not upgraded yet.
- **D12** (2027-01-01) — The space for the upgrade is estimated from the lengths of the lists. A wrong
  guess costs a run that stops on a full disk with the store unchanged.

- **D13** (2027-01-01) — Install upgrades the store before it writes any file — the binary of before is then
  still there, and it is the only one that can open a store whose upgrade failed. Turned round, a failed upgrade
  would leave a new binary on an old store.
- **D14** (2027-01-01) — With `--no-service`, install does not upgrade: it cannot know whether a gateway started
  by hand still writes to the store. It says that the next start does it.
- **D15** (2027-01-01) — Ctrl+C while the file is made smaller does not stop the install: the store is already of
  the new form, which the old gateway cannot open, so the only good end is the new gateway.
- **D16** (2027-01-01) — The wait for the new gateway does not count time in which the store's folder is locked by
  an upgrade: a start that tries the rewrite again can take longer than 30 s.

## Notes
- **Temporary files:** SQLite takes `SQLITE_TMPDIR`, `TMPDIR`, `/var/tmp`, then `/tmp`. `PRAGMA
  temp_store_directory` comes before them and is for the whole process. On Linux the file is
  opened with `O_TMPFILE` and never has a name; elsewhere it is unlinked as soon as it is open, so a stop
  leaves a name only when it falls between the two.
- **`VACUUM` and rowids:** SQLite may give new rowids to a table with no `INTEGER PRIMARY KEY`, such as
  `exchanges`. It keeps them when the table has an index, which this one does; a test holds it to that.
- **Measured** (made-up store: 17,650 calls, 4.0 million rows, 2,312 MiB): the upgrade took 45 s (sharing
  25 s, comparing 12 s, removing 4 s, rewriting 4 s) with at most 51 MiB of memory. The file is 371 MiB
  after it, with 0.62 million rows. Recording a call of 2,473 rows, median: 9 ms against 107 ms before.
  Reading every list of the longest session (698,154 rows): 1.5 to 1.6 s against 1.5 to 2.0 s.
- **Temporary file, measured** (2027-01-01): the gateway in a container with a read-only root and 1 MB each for
  `/tmp` and `/var/tmp` rewrote a 371 MiB store; its open file was `/data/#… (deleted)`, in the store's folder.
