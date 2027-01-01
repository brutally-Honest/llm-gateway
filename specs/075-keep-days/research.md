# 075 research

## Decisions
- **D1** (2026-12-31) — The text editor is `internal/configedit`, used by install for `capture.dir` and by the
  gateway and the command for `keep_days`. install keeps its own refusals (CRLF, symlink): it rewrites the
  file through its plan, not through the one-step write.
- **D2** (2026-12-31) — "Forever" turns the key's line into a comment (`# keep_days: 30`) instead of removing it,
  and a later number takes that same line back. The person's own comment beside the key stays.
- **D3** (2026-12-31) — The file that was checked is the file that is put in place: the new text goes to a
  temporary file beside the config, is loaded with the real loader from there, then renamed over it.
- **D4** (2026-12-31) — Two checks that only `keep_days` differs: the loaded configs, and the raw YAML trees. An
  environment variable can hide a change from the first one, never from the second.
- **D5** (2026-12-31) — The gateway and the command take a lock on the config's folder while they write, so two
  of them never interleave. A person's editor takes no lock: the file is compared again right before the
  rename. What is left is the instant between that compare and the rename.
- **D6** (2026-12-31) — A hand-made change counts once the file has rested for 5 seconds. An empty file is never
  an answer. A number at the very end of the file, with no line ending, that is the beginning of the number
  in use ("3" of "30") is taken for a cut-off write until the line is ended.
- **D7** (2026-12-31) — Just before a scheduled run the larger of the number in use and the number in the file is
  taken, so a change that is seconds old can stop or shrink a cleanup and never start or grow one.
- **D8** (2026-12-31) — The daily time does not move when the number changes: a number set by the command or by
  hand deletes at the next daily cleanup. Only "Save and delete" starts one at once.
- **D9** (2026-12-31) — The schedule follows the wall clock, so a laptop that slept does not make the shown time
  wrong. A cleanup that was due during sleep runs shortly after the wake-up.
- **D10** (2026-12-31) — Every save needs a token from a preview, "Forever" too: one way in, one set of checks. The
  token also holds a hash of the file, so a file changed after the preview is not overwritten.
- **D11** (2026-12-31) — "Save and delete" reserves the one cleanup before it writes. When one is running, nothing
  is saved and the answer says so; when saving fails, the reservation is given back.
- **D12** (2026-12-31) — `/healthz` carries `keep_days`, its source and the next cleanup, so the command and doctor
  can ask a running gateway also when the UI is off.
- **D13** (2026-12-31) — An attribute a tag may carry is `name="value"` on the tag's own line. Words without
  quotes after a tag's name are a person's text about the tag, so they are left as typed.
- **D14** (2026-12-31) — The title of a message sent "while you were working:" is now "(system) message from another
  session" in the JSON export too, with the turn's hash. Two golden files changed in those two lines
  only; turns, calls and their order are the same, so the export stays version 1.
- **D15** (2026-12-31) — `upgrade-check.py` finds a session with a prompt by the prompt hook in the copy, never by asking
  the new gateway: a gateway that showed no turns at all would else be skipped, not failed.
- **D16** (2026-12-31) — Install over a store with data asks for a yes even when nothing would go today (Enter is yes
  then, no when something would go). A `gateway.db` behind a symlink, or one that cannot be looked at,
  counts as data. When the plan cannot be made, the new config keeps data forever.
- **D17** (2026-12-31) — The command asked for the number the file already has changes nothing and exits 0. It checks that
  the file can be edited before it counts or asks.
- **D18** (2026-12-31) — Exit codes of `gateway keep-days`: 2 for what the person can change (`usage`, `config`,
  `environment_set`, `no_config_file`, `config_not_editable`, `confirmation_required`, `store_unknown`),
  1 for what went wrong (`config_changed`, `config_busy`, `save_failed`, `store_unreadable`).
- **D19** (2026-12-31) — The command saves a number of days only when it counted on the store the gateway cleans.
  `/healthz` gives a hash of the real store folder (`keep.store`), not its path; without a gateway the
  config file must name `capture.dir`. Else it is refused (`store_unknown`): a preview of another store
  would break R3. Forever is always allowed.
- **D20** (2026-12-31) — The command and install count read-only (`store.PlanDir`) and refuse a store of another
  schema. `prune` opens for writing and so upgrades the store; a preview must not, an older gateway
  may be running on it.
- **D21** (2026-12-31) — Doctor's `keep-days` line is information and always passes. It shows the running gateway's number
  when that comes from its environment.
- **D22** (2026-12-31) — With an invalid number Save is off and the line under the row says what to enter; Enter in the
  box says it in the dialog Preview uses. "Saved" and save errors stand by the schedule line.
- **D23** (2026-12-31) — A row changed, or a page left, while the preview is on its way saves nothing, also when nothing
  would go. When the answer to the save is lost, the page says it does not know whether it was saved.
- **D24** (2026-12-31) — Equal halves are one CSS class that also keeps room for the bold label, so a choice moves no
  edge. Theme and Style share a column and are a little wider than in the picture. Below 640 px the
  label and the switch take their own lines.
- **D25** (2027-01-01) — A clock that runs more than 5 minutes ahead of the computer's uptime is not believed: the
  scheduled cleanup waits up to 24 hours, then takes the new time as right. Limits: a clock that is wrong at
  the start, or stays ahead for over 24 hours, is believed. That macOS moves `kern.boottime` along when the
  clock is set is not tested; if it does not, the guard does nothing there. A cleanup that a person
  starts is not held back: they see what would go.
- **D26** (2027-01-01) — Changes D6: a number at the very end of the file, with no line ending, never starts a
  deletion or makes one bigger, whatever the number in use is, at the start too. It may delete less. A save
  ends the line. Cost: a 1.3.0 config that ends that way stops deleting after the upgrade until its line is
  ended; the log and the command say so.
- **D27** (2027-01-01) — Changes D6: the 5 seconds count from when the gateway first saw the content, not from the
  file's own time, which a copy can bring along. A due cleanup that finds no answer in the file looks again
  4 times, then uses the last good number.
- **D28** (2027-01-01) — The command refuses to write a file the running gateway does not read (`other_config`),
  forever included: "Saved" would be untrue, and R4 broken. `/healthz` has `keep.file` for this, a hash.
- **D29** (2027-01-01) — Changes D19: a store that is not there is refused (`store_unknown`), not counted as empty; its
  disk may not be connected. Install takes a symlink that leads nowhere as data for the same reason. An
  empty mount point with no symlink cannot be told from a new folder there.
- **D30** (2027-01-01) — The hashes in `/healthz` can confirm a guessed path. Accepted: only programs on this computer
  reach it, and they can read more than that from the UI.
- **D31** (2027-01-01) — Install with `--keep-days N`, no terminal and no `--yes` takes N over a store when nothing would
  go now. When something would, data is kept forever, as before.
- **D32** (2027-01-01) — Saving forever does not stop a cleanup that is running; the command says so.

## Notes
- The review on `f1b9abf` found 13 points; 12 are fixed or said in the text (D25 to D29, D31, D32), one is
  accepted (D30). The group of a config in a folder with its own group was one of them: the new file is
  now compared with the config itself.
- The full race run over the touched packages found D14; the related tests alone had not.
