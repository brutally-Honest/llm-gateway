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

## Notes
- The full race run over the touched packages found D14; the related tests alone had not.
