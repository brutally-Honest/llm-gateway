# 051 research

## Progress
- [x] 2026-12-02 branch feat/051-phase2-first-run-and-features from origin/main @ c4e4daa;
  spec and research created
- [ ] wave 1: #5, #4, #13, #26
- [ ] wave 2: #22, #32, #31
- [ ] wave 3: #24
- [ ] git notes, docs, roadmap, pr.md, govulncheck, final make verify

## Decisions
- **D1** (2026-12-02) — One PR for the whole phase, one commit per item, ACs numbered AC1..AC21
  across the phase and tagged with their item. Item code is written by subagents in isolated
  worktrees and cherry-picked here in the order #5, #4, #13, #26, #22, #32, #31, #24 — the
  human's phase-2 prompt. #25 (PR-10) stays out: it waits on the human's IDE test.
- **D2** (2026-12-02) — #26: Markdown only. HTML, a GET download route and a Download link are
  left for later — the human's call; Markdown covers sharing and archiving, and a second
  format doubles the tests before anyone has used the first.
- **D3** (2026-12-02) — #26: the story only, no raw bodies — raw bodies are provider wire
  formats, which the export must not read (agnosticism), and they make the file huge.
  `gateway dump` already prints one exchange's bodies when someone needs them.
- **D4** (2026-12-02) — #26: file effects and network rows are included — they are what the
  session did on the machine, which is most of why someone shares a session.
- **D5** (2026-12-02) — #26: the file opens with the secrets warning (ADR 0005: bodies are
  stored as sent) and is created with mode 0600. An existing `-o` file is refused, not
  overwritten: overwriting would keep the old file's mode, which may be wider than 0600.
- **D6** (2026-12-02) — #26: export builds the same server-side session view the UI shows
  (ADR 0016) and renders that, so it reads only canonical events and matches the page.
- **D7** (2026-12-02) — #22: day buckets start at local midnight, in the gateway process's
  time zone (`time.Local`). The browser and the gateway run on the same machine, so they agree;
  the browser sends the range start it computed at its own local midnight.
- **D8** (2026-12-02) — #24, a change from the plan. The plan had the shell function read
  `$XDG_STATE_HOME` at run time. The service does not read `~/.zshrc` (the same mismatch as
  I2), so the shell and the service could see different folders. Instead, install resolves
  the file's absolute path once (`$XDG_STATE_HOME/llm-gateway/uncaptured-runs`, else
  `~/.local/state/llm-gateway/uncaptured-runs`, as `startup.Path` does), writes it into the
  shell block, and records it where doctor and the gateway read it — the human's phase-2
  prompt.
- **D9** (2026-12-02) — #24: how the gateway learns the path. Install passes it in the service
  unit's command line (`-uncaptured-runs <path>`), and records it in install-state.json for
  doctor.
  - For: install already owns and rewrites the unit and the state file; the user's
    config.yaml stays untouched.
  - Against: a config key would keep every setting in one place and also work for a gateway
    started by hand (`make run`).
  - Choice: the flag. A gateway started without it shows no count (E14), which is honest.
  - What would flip it: if #3 (I2) writes the resolved `capture.dir` into config.yaml at
    install, move this path into the config next to it.
- **D10** (2026-12-02) — #24: each line is `date +%s` (Unix seconds): it works the same in
  bash and zsh, on Linux and macOS. The write runs in a subshell with `umask 077`, errors go
  to /dev/null, and `|| :` makes sure a failure never stops the launch.
- **D11** (2026-12-02) — #24: the file only grows, by one short line per run that missed the
  gateway. Accepted: it stays tiny. Uninstall keeps it, as it keeps the startup-error record
  next to it, and lists it among the files kept.

## Notes
