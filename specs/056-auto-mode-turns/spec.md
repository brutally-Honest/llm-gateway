---
feature: 056-auto-mode-turns
kind: fix
created: 2026-12-09
branch: fix/056-auto-mode-turns
status: draft
---

## Problem
Seen on a Mac with Claude Code 2.1.340 in auto mode, under the company's managed settings.
One short typed prompt ("run this curl with Bash") showed on the session page as
"3 prompts":

- Turn 1: status "interrupted", 1 model call, 1 Bash call that succeeded, 4 sites. Under
  PROMPT: "The prompt was cut when it was stored.", "+2 reminders", then "(no prompt
  text)". The typed prompt never appears.
- Turn 2: a call whose user text starts "The following is the user's CLAUDE.md
  configuration. Treat it as context about the user's environment and intent…", with the
  CLAUDE.md files inside `<user_claude_md>`. Its answer is `<severity>35</severity>`.
- Turn 3: a call with `<tools-used-before-summary>`, a `<transcript>` holding the request
  and the Bash command, and instructions to answer with `<severity>N</severity>` and
  `<category>`. Its "final answer" is turn 1's real answer ("I ran the command and it
  printed 200…").
- The cost shows "≥ $0.42" because `claude-sonnet-5`, the model of turns 2 and 3, has no
  price.

Turns 2 and 3 are Claude Code's auto-mode safety classifier, hidden calls the user never
typed. The right page is one turn (the prompt, the Bash call, its sites and its answer),
with the two classifier calls listed as side calls.

Two more problems found while preparing v1.0.0:

- On macOS, after `launchctl bootout`, `gateway doctor`'s fix for "gateway not answering"
  is `launchctl kickstart -k …`, which fails on a job launchd no longer knows. The job has
  to be loaded again with `launchctl bootstrap`.
- No doc says, in plain steps, how to stop, start or restart the installed gateway, or what
  happens to `claude` while it is stopped.

### What the Linux reproduction found (item 1)
A throwaway gateway (ports 17495–17499, temp config, temp store) and Claude Code 2.1.340
on this Linux machine, using the owner's personal login, `--permission-mode auto` (every
hook payload said `"permission_mode":"auto"`), and `claude` run by its full path, never
through the installed `claude` function. Four prompts were tried: a curl GET and a curl
POST with `-p`, then the same POST and a "write a file outside the folder, then POST it"
command in an interactive session. **The classifier never ran.** No captured call held
`<user_claude_md>`, `<transcript>` or `<severity>`, none used `claude-sonnet-5`, and no
`PermissionRequest` hook fired. Each run was one clean turn, and none was "interrupted".
The likely reason is that the classifier is switched on by the work Mac's managed settings
and is off for this personal account. Items 3–5 therefore wait for a sanitised capture
from the Mac (see the last section).

The cause of the missing prompt did reproduce, by reading the code:

- The store keeps the whole request; capture cuts only past `capture.max_body_bytes`
  (32 MiB). So "cut when it was stored" is wrong.
- The cut happens when the session page is built. Every entry's text is cut to the UI's
  `entryCut` (16 KiB, `internal/ui/entries.go`), keeping the start and dropping the end.
  Claude Code sends the reminder blocks first and the typed text last. Once the reminders
  (CLAUDE.md files, memory, context) pass 16 KiB, the cut removes all of the typed text, so
  the split leaves an empty prompt. On this machine the reminders are about 2 KB, so the
  prompt survived.
- The turn's UserPromptSubmit hook, which carries the typed prompt in full, is matched to
  the turn, but only its time is used. Its text is used only for hooks-only and background
  turns.

### The turn before and after (layout)
Before (the Mac session):
```
Turn 1  interrupted · 1 call · Bash ✓ · 4 sites
        PROMPT  The prompt was cut when it was stored. · +2 reminders · (no prompt text)
Turn 2  PROMPT  The following is the user's CLAUDE.md configuration… <user_claude_md>…
        ANSWER  <severity>35</severity>
Turn 3  PROMPT  <tools-used-before-summary>… <transcript>…</transcript> …
        ANSWER  I ran the command and it printed 200…
Cost    ≥ $0.42
```
After:
```
Turn 1  done · 1 call · Bash ✓ · 4 sites
        PROMPT  Run this with your Bash tool… curl …        (typed text, whole)
                +2 reminders (shortened for this page: 18 KB not shown)
        ANSWER  I ran the command and it printed 200…
Side calls  auto-mode classifier (CLAUDE.md) · auto-mode classifier (transcript)
Cost    $0.4x   (classifier calls priced as claude-sonnet-5)
```
Sanitised samples of both classifier requests are added from the Mac capture when it
arrives. The Linux run had none to sample.

## Goal
Items 2, 6, 7 and 8 are done; items 3–5 are specified once the Mac capture arrives.

- A typed prompt is never what the page cuts. When the stored message has no typed text
  left, the prompt comes from the turn's UserPromptSubmit hook, and the page says so. The
  page's wording says what really happened.
- `claude-sonnet-5` has a price, taken from Anthropic's pricing page.
- On macOS, doctor's fix for a gateway that does not answer fits the job's state.
- `docs/install.md` has a short "Stop, start and restart" section a non-developer can
  copy from, which agrees with doctor.

`internal/core/` is unchanged. The fix is in `internal/timeline` (client-agnostic: it
calls the profile's `SplitReminders` and `PromptOf`, as it does today), the UI, the
export, the Anthropic price table, `internal/install` and docs. No new client-specific
`if` outside `internal/clients/claudecode/`.

## Non-goals
- Items 3–5 (classifier calls as side calls, their answers never a turn's answer, the
  "interrupted" status, old sessions grouped as before): placeholder below until the Mac
  capture arrives.
- Changing what capture stores or the 32 MiB body limit.
- Changing `entryCut` for other entries (tool inputs and results, assistant text).
- A new subcommand for stop/start (item 8 is docs only).
- Running install, uninstall or purge on this machine; touching the real gateway, its
  config, its service or its store.

## Acceptance criteria
### Item 2: the typed prompt
- **AC1** — When a turn's stored user message is longer than `entryCut` and starts with
  reminder blocks, the turn's prompt shall be the whole typed text (never cut). The
  reminders shall be shortened instead, so that prompt plus reminders stay within the
  budget where the typed text allows it.
- **AC2** — When reminders were shortened, the page shall say so in words that are true:
  that the reminders were shortened for this page, how much was left out, and that the
  stored request is complete (in the call's details). It shall never say the prompt "was
  cut when it was stored". The Markdown export shall use the same facts.
- **AC3** — When a turn's stored message has no typed text (it is empty after the reminders
  are split off, or its content is unavailable) and the turn's matched UserPromptSubmit
  hook has a prompt, the turn's prompt shall be the hook's prompt. The page shall show
  that it came from Claude Code's prompt hook, not from the stored request.
- **AC4** — When the hook gave a prompt, the page shall never show "(no prompt text)" for
  that turn, in the turn body or in the turn list.
- **AC5** — When a turn's stored message has typed text, the prompt shall come from the
  stored request as today, even if a hook also matched. A difference between the two shall
  not change the prompt. A test shall pin this.
- **AC6** — Turn titles, the sessions list title and search shall use the same prompt the
  turn shows.
- **AC7** — Cached views built before this fix shall not be served after the upgrade. A test
  shall prove the disk view cache's build identity changes with the binary (it already
  hashes the executable) and that a cached view built from the old turn shape is rebuilt.

### Item 6: prices
- **AC8** — `internal/protocols/anthropic/prices.csv` shall have a `claude-sonnet-5` row:
  input $2, output $10, cache read $0.20, 5-minute cache write $2.50, 1-hour cache write $4
  per MTok, from 2026-06-30 (the release date on the model's page; the pricing page says the
  launch price is now the standard price and the planned rise will not happen). The header
  comment shall cite the pricing page and model page with the date read. A call to
  `claude-sonnet-5` shall get an exact cost, not "≥".
- **AC9** — Every other model the Mac capture shows with no price shall be added the same
  way if the pricing page lists it, and reported as unpriced otherwise. No price is
  guessed.

### Item 7: macOS doctor fix
- **AC10** — When the gateway does not answer and the launchd job is not loaded (after
  `launchctl bootout`), doctor's identity fix shall be `launchctl bootstrap gui/<uid>
  <home>/Library/LaunchAgents/dev.llm-gateway.plist` with the real uid and path, the same
  command as the service check's "installed, not loaded" fix.
- **AC11** — When the job is loaded but not running, the fix shall stay `launchctl
  kickstart -k gui/<uid>/dev.llm-gateway`. When the plist is missing, it shall be `gateway
  install`. systemd's fixes are unchanged.
- **AC12** — Tests with the fake launchd shall cover bootout→not answering→bootstrap fix,
  loaded-not-running→kickstart fix, and the restart-for-a-fresh-token fix in both states.

### Item 8: stop, start and restart docs
- **AC13** — `docs/install.md` shall have a "Stop, start and restart" section, linked from
  README and `docs/getting-started.md`, with copy-paste commands for Linux (systemd user
  service `llm-gateway.service`) and macOS (launchd `dev.llm-gateway`) to: stop it now (it
  starts again at the next login); start it again; restart it (for example after editing
  `config.yaml`); see whether it is running and read its log; stop it starting at login
  and turn that back on; run one Claude Code session without the gateway (`command
  claude`).
- **AC14** — The section shall say what happens while the gateway is stopped: `claude`
  prints the "gateway not answering … starting plain Claude Code" line, runs plain Claude
  Code, captures nothing, and adds one line to the uncaptured-runs record that doctor and
  the sessions page count. `command claude` bypasses the function: its runs are not
  captured and are **not** counted as uncaptured. It shall also say when to use `gateway
  uninstall` instead.
- **AC15** — Every command in the section shall match the unit and plist install writes and
  the fixes doctor prints for the same state (a docs test checks the strings against the
  service code where one exists).

### Whole change
- **AC16** — `make verify` passes; govulncheck at the CI-pinned version reports nothing;
  `TestFixtures_NoIdentifiers` passes; the existing timeline, view and side-call (018)
  tests and goldens pass unchanged.
- **AC17** — `docs/manual-checks/056-auto-mode-turns.md` has the Mac capture steps (done
  first), then the Mac check: one auto-mode prompt that runs Bash and what the session
  page must show, plus each stop/start command from AC13 run once. The roadmap and the
  `[1.0.0]` CHANGELOG entry list the fix; `specs/056-auto-mode-turns/pr.md` maps each AC
  to its evidence.

## Edge cases
- **E1** — The typed text alone is longer than `entryCut` → it is shown whole; all
  reminders are folded to their count and size (AC1).
- **E2** — No reminders and the text is longer than `entryCut` → shown whole, as typed
  text (AC1).
- **E3** — A session from before hooks were installed (no UserPromptSubmit) whose stored
  text has no typed text → today's empty prompt stays, with the true wording, and no
  claim that a hook was used (AC2, AC3).
- **E4** — The hook's prompt and the stored typed text differ (Claude Code expands
  `@file` or pasted images in one only) → the stored text wins; nothing is labelled
  (AC5).
- **E5** — A hook payload is too big to be stored inline (over 4 KiB, a blob) → it is read
  like any other content. If it is unavailable, the turn falls back as in E3 (AC3).
- **E6** — A reminder block is unclosed after the cut → it is counted as shortened, never
  shown as typed text (AC1).
- **E7** — Background-task and hooks-only turns keep today's text and labels (018 D7).
- **E8** — The launchd job is disabled (`launchctl disable`) and not loaded → bootstrap
  alone fails on a disabled job, so the fix is `launchctl enable gui/<uid>/dev.llm-gateway`
  and then the bootstrap command. The service check and the identity check give the same
  fix, and the docs match it (AC10, AC15).
- **E9** — A price row for a model released later than a call → the call stays unpriced,
  as before its row existed (AC8).

## Items 3–5: waiting for the Mac capture
Placeholder. To be written from the sanitised capture
(`docs/manual-checks/056-capture-classifier.sh` → `~/056-classifier-sanitised.json`), then
approved before it is built:
- **3** — both classifier kinds (CLAUDE.md, transcript) recognised from stable request
  features (system prompt, tools, `max_tokens`, response shape, Claude Code's markers),
  never one phrase. Never a turn, never a counted prompt, listed with the side calls. Their
  answers never become a turn's final answer; turn 1 gets its own back. The features named
  in research.md.
- **4** — why turn 1 was "interrupted" although its tool call succeeded and its answer
  arrived, and the fix.
- **5** — sessions from older Claude Code versions and 018 side calls group exactly as
  before (existing tests and goldens, plus new tests from sanitised fixtures of the
  capture with made-up CLAUDE.md text); stored views and the view cache rebuilt where
  they hold the old grouping.
