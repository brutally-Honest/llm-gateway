---
feature: 075-keep-days
kind: feat
created: 2026-12-31
branch: feat/075-keep-days
status: draft
---

## Problem
Only `capture.keep_days` in the config file limits how long data stays (spec 061). A person who does
not know the key keeps everything, and one who does must edit a file and restart the gateway.

## Goal
A person can say how long the gateway keeps data without editing a file. A new install asks. Settings
and one command change it later. `capture.keep_days` stays the only place where the number is kept.

## Non-goals
- No store change and no migration. Making the database file smaller is the next PR.
- No other rule than age, and no other key that the page or the command can write.
- Nothing in `install.sh`. `internal/core/` is unchanged.

## The four rules
Deleting is final, so these come before everything else:
- **R1** — An upgrade never starts deleting. An existing install keeps everything until a person picks a number.
- **R2** — A config that is missing, half written, unreadable or not valid never counts as a new
  number. The last good answer stays; if there is none, nothing is deleted.
- **R3** — When a new number would delete something, the person sees what would go before it is saved.
- **R4** — The number in the file, on the page and from the command is always the same.

## Acceptance criteria
### Install
- **AC1** — When install writes a new config, it shall ask how many days to keep, with 30 suggested, and
  say that older sessions are deleted for good. Enter takes 30; 1 to 36500 or "forever" can be typed;
  after three wrong answers forever is taken and install says so.
- **AC2** — When a config exists, install shall ask nothing and change nothing about it, and say what is
  set and how to change it. `--keep-days` then changes nothing and names the command.
- **AC3** — With `--yes`, a dry run or no terminal, nothing shall be asked and data kept forever, which
  install says. `--keep-days N|forever` answers without a terminal.
- **AC4** — A new config that keeps data forever shall hold the key as a comment.
- **AC5** — When the store already holds data, the question shall say how much, and a number shall not
  be written before a preview of what would go and a yes.
- **AC6** — Doctor shall show the number, or "forever".

### Settings
- **AC7** — Clean up shall have "Keep data" (a switch "Forever" and "For a time", days, Save), a line
  that says when the next cleanup runs or "Nothing is deleted by itself.", and "Delete now, older than"
  (days, Preview), in the same columns. Nothing moves when the switch is changed.
- **AC8** — Save shall be off until something changed. When the number would delete something it shall
  open the dialog with what would go, Cancel and "Save and delete"; else it saves at once and says
  "Saved". "Forever" is saved without a dialog.
- **AC9** — A saved number shall be used without a restart, and "Save and delete" starts the cleanup.
- **AC10** — When the number cannot be changed from the page, the row shall show it, be disabled and
  say why, with the line to add by hand and where.
- **AC11** — The Theme and Style switches, and their halves, shall have one width in Lean and Stark.

### The write
- **AC12** — A write shall change `keep_days` alone and keep every other line, comment, line ending, the
  mode and a symlink; the result is loaded with the real loader and written in one step, or refused.
- **AC13** — `POST /api/keep-days` shall have every guard of `POST /api/prune` and a one-time token tied to
  the previewed number and cutoff.
- **AC14** — When the file changed since it was read, nothing shall be written and the page says so.
- **AC15** — The number shall be saved before the cleanup starts; when saving fails nothing is deleted.
- **AC16** — A change by the command or by hand shall be used within a minute, and one by hand that would
  start deleting shall be logged with the number.
- **AC17** — The scheduled cleanup shall read the number again just before it runs.

### Command
- **AC18** — `gateway keep-days` shall show the number, where it comes from and the next cleanup.
- **AC19** — `gateway keep-days N|forever` shall set it, in the file only, with the same preview and question
  as the page; without a terminal it exits 2 unless `--yes` is given; `--dry-run` changes nothing.
- **AC20** — `--json` shall write one document with `format`, `version` and stable error codes.

### Also
- **AC21** — Tags that decide where a turn starts, or whether a subagent has ended, shall be read when they
  carry attributes the gateway does not know. Text the user typed or quoted is handled as before.
- **AC22** — When a newer gateway wrote the store, the log and doctor shall say so, with both schema
  numbers and what to do.
- **AC23** — `upgrade-check.py` shall check the newest old session that has a prompt, or print `skip`.

## Edge cases
- **E1** — `GATEWAY_CAPTURE_KEEP_DAYS` is set → it wins; page and command refuse to change the file (AC10).
- **E2** — The gateway runs without a config file → the row is disabled and names the line (AC10).
- **E3** — Flow style, two `capture:` keys, anchors, tabs → refused, with the line to add by hand (AC12).
- **E4** — Full disk, read-only folder or file → refused, the file is as it was (AC12, AC15).
- **E5** — The gateway stops in the middle of "Save and delete" → the number is saved, no session is half
  deleted, and the next start finishes it (AC15).
- **E6** — A file that shrinks to nothing, or is cut in the middle of the number → not an answer (R2).
- **E7** — An app session whose old calls were deleted → its session file does not bring them back.
