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

Found by Part B of the Mac check (2026-12-16, Claude Code 2.1.341, this branch's build
`f668be6`): one auto-mode prompt that ran Bash showed "2 prompts". Turn 2 was right. Turn 1
was Claude Code's title-generation call in a newer format: its prompt opened with
`<tools-used-before-summary>`, then the conversation in `<session>…</session>`, then "Write
the title in the predominant language of the session…"; its answer was
`{"title":"HTTP status code for example.com"}`. 018 recognises only a user text that starts
with `<session>`, so the call became a turn, and its prompt became the session's title in
the sessions list (item 9).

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
The Mac capture (Claude Code 2.1.341) and the layouts it gives are under "Items 3–5" below.

## Goal
Items 2 to 9 are done.

- An auto-mode prompt that runs a Bash command is one turn: its prompt, the Bash call and
  its own answer. The classifier calls are side calls, named as such, and never a turn, a
  counted prompt or a turn's answer.
- Claude Code's title-generation call is a side call in both its formats, the 018 one and
  the newer one (item 9). Its `{"title": …}` answer is the session's title; its prompt is
  never a session title or a turn's prompt.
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
- Showing a classifier call's grade or category on the turn it judged. It is listed with
  the side calls and opens in the call details like any side call.
- Recognising the classifier from its system prompt or `max_tokens` (see items 3–5).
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

### Items 3–5: auto-mode classifier calls
- **AC18** — The classifier's markers are two structures of a Claude Code request's user
  texts, both required: a closed `<transcript>…</transcript>` block, and a last user text
  that asks for `<severity>N</severity>`. When a request has both markers and its answer
  is a grade (`<severity>N</severity>` first, after an optional `<thinking>` block), the
  call shall be a side call named "auto-mode classifier (CLAUDE.md)" when its request
  holds the `<user_claude_md>` block, else "auto-mode classifier (transcript)". It shall
  never start a turn, never count as a prompt or a main call, and never be a turn's prompt
  or answer.
- **AC19** — When a request has both markers but the call is not sure to be the
  classifier (no answer yet, a failed call, or, with no tools offered, an answer that is
  not a grade), it shall be a side call named "possible auto-mode classifier (…)": listed
  with the side calls, never hidden, never a turn's prompt or answer.
- **AC20** — A request with both markers that offers tools and answers with anything but a
  grade is not the classifier: a typed prompt that pastes the classifier's text stays the
  turn's prompt (as 018's turn quoting both markers does). Until its answer arrives it is
  a possible classifier (AC19).
- **AC21** — With the classifier calls apart, the turn they interrupted gets back the
  calls that follow it: the main call that answers after the Bash result joins turn 1,
  which ends "done" with its own answer, not "interrupted" (item 4).
- **AC22** — The sessions list row, the session title and search read the same grouping:
  one prompt, the main calls, and the classifier calls counted as side calls.
- **AC23** — The rule shall be in the Claude Code profile only, reading what the timeline
  hands any client's rules: each request's user texts, how many tools it offered, whether
  it was answered and the answer's text. `internal/core/` is unchanged, and the
  timeline names no client.
- **AC24** — Sessions with no classifier call (older Claude Code versions, the 018 side
  calls, the committed session fixture) shall group as before: the existing tests and
  goldens pass unchanged, and the 018 end-to-end test still finds its three turns and two
  side calls.
- **AC25** — Request fixtures for both layouts below, made from the capture's shape with
  made-up text, shall go through the gateway end to end and give the "After" layouts.
  Cached views built before the fix are not served (AC7, research D12).

### Item 9: the title-generation call's newer format
- **AC26** — The newer format's markers are two parts of a Claude Code request's last user
  text, both required: a closed `<session>…</session>` block, and, after its
  `</session>`, text that asks for a title (holds the word "title"). When a request has
  both markers, offers no tools, and its answer is a JSON object with a non-empty string
  `title`, the call shall be a side call named "title generation". 018's rule (a user text
  that starts with `<session>` and holds "Write the title") stays as it is.
- **AC27** — When a request has both markers but the call is not sure to be title
  generation (no answer yet, a failed call, or, with no tools offered, an answer that is
  not a title object), it shall be a side call named "possible title generation": listed
  with the side calls, never hidden, never a turn's prompt or answer. A title object with
  tools offered is still title generation. A request with both markers that offers tools
  and answers with anything but a title object is a typed prompt quoting the format, and
  stays a turn.
- **AC28** — The title-generation call's `{"title": …}` answer shall be the session's
  title in the sessions list, the session page and search, as for 018's format. The call's
  prompt shall never be a session title or a turn's prompt. A "possible" title call gives
  no title, so the first typed prompt names the session.
- **AC29** — A request that offers an empty list of tools (`"tools": []`) shall count as
  offering no tools in the call's shape; a list whose tools have no names still counts as
  offering tools. This is read from canonical events in `internal/timeline`, which names no
  client; `internal/core/` and capture are unchanged.
- **AC30** — Sessions captured before the fix shall regroup: the disk view cache's
  `diskFormat` goes from 2 to 3, and a test proves that a view cached at format 2 is
  rebuilt, not served.
- **AC31** — Made-up fixtures for 018's title format, the newer one, and a session with
  both classifier kinds and the newer title call shall go through the gateway end to end:
  one turn, the title call listed as "title generation", the generated title as the
  session's title. Sessions without the newer format group as before (AC24's oracle).
- **AC32** — `research.md` says whether the other Claude Code side calls (prompt
  suggestion, away summary, compaction) have moved to the same shape, from the captures.
  A kind the captures show in the new shape is handled the same way; the others are known
  limits. Part B of the Mac check, `pr.md` and the CHANGELOG line cover item 9.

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
- **E10** — A classifier call still in flight (no answer yet) → a "possible auto-mode
  classifier" side call, which takes its full name when the answer lands (AC19).
- **E11** — A classifier call that fails (429, 5xx, a broken stream) → a "possible"
  side call with its error status, like any failed side call; it raises nothing in "needs
  a look" (AC19, 018 AC6).
- **E12** — A classifier answer with a `<category>` line after the grade, or a
  `<thinking>` block before it → still a grade (AC19).
- **E13** — A session that runs the classifier before the first typed prompt's main call
  → the classifier is a side call and the turn starts at the main call (AC18).
- **E14** — A typed prompt that quotes the classifier's markers (the request offers
  tools, the answer is a reply or a tool call) → a normal turn (AC20). If that call fails
  with no answer, it is a possible classifier side call (AC19): the safer outcome.
- **E15** — A request with only one marker (a `<transcript>` block but no grade asked, or
  the grade asked with no transcript) → not the classifier (AC18).
- **E16** — A newer-format title call that fails (429, 5xx, a broken stream) or is still
  in flight → a "possible title generation" side call; the session is named by its first
  typed prompt (AC27, AC28).
- **E17** — A newer-format title call whose answer is not a JSON object with a non-empty
  `title` (empty title, bad JSON, prose) and that offers no tools → "possible title
  generation", no title (AC27).
- **E18** — A typed prompt that pastes a `<session>…</session>` block and asks for a
  title (the request offers tools, the answer is a reply or a tool call) → a normal turn
  (AC27).
- **E19** — An unclosed `<session>` block, a title asked only before the block, or the
  block in an earlier user text but not the last → not the newer format (AC26). 018's
  rule still applies to a text that starts with `<session>`.
- **E20** — A request with no `tools` member and one with `"tools": []` both offer no
  tools; one with tools that have no `name` offers tools (AC29).

## Items 3–5: what the Mac capture shows
Captured with `docs/manual-checks/056-capture-classifier.sh` on the Mac, Claude Code
2.1.341, auto mode, one typed prompt that ran one Bash `curl`, sanitised on the Mac
(`~/056-classifier-sanitised.json`, kept outside the repo). Six calls and six hook events
(UserPromptSubmit, PreToolUse, PostToolUse, PostToolBatch, Stop, SessionEnd):

| # | at | model | max_tokens | tools | what it is |
|---|---|---|---|---|---|
| 1 | +0.0 s | claude-opus-5-5 | 1 | 0 | quota probe (429), side call |
| 2 | +13.5 s | claude-opus-5-5 | 128000 | 0 | title generation, side call |
| 3 | +13.5 s | claude-opus-5-5 | 128000 | 20 | main: the typed prompt; asks for Bash (`tool_use`) |
| 4 | +15.0 s | claude-sonnet-5 | 64 | 0 | the auto-mode classifier (CLAUDE.md kind) |
| 5 | +16.8 s | claude-opus-5-5 | 128000 | 20 | main: the Bash result → the answer (`end_turn`) |
| 6 | +18.0 s | claude-opus-5-5 | 128000 | 20 | prompt suggestion, side call (client hung up) |

Call 4, the classifier: a separate thread (no message shared with the main calls); three
system blocks (the billing line, a 129 KB "security monitor" prompt, a short session
context); thinking disabled; not streamed; no tools. Two user messages: first the
CLAUDE.md files in `<user_claude_md>` after Claude Code's fixed opening; then
`<tools-used-before-summary>`, a `<transcript>` holding the typed request and the Bash
command as JSON lines, `</transcript>`, and a closing instruction asking for
`<severity>N</severity>` only. Its answer: `<severity>3</severity>`, `end_turn`.

Only this kind ran. The other kind, from the first Mac session, was seen only on the
session page: its user text holds `<tools-used-before-summary>`, the `<transcript>` and an
instruction asking for `<severity>N</severity>` and `<category>`, with no CLAUDE.md block.
Its model was `claude-sonnet-5` and its answer started with `<severity>`. Its system
prompt, `max_tokens` and tools are unknown; it is taken to be of call 4's family
(research D13).

**Item 4, why turn 1 was "interrupted":** the classifier's request holds user text, so it
counted as a main-thread call with a prompt and started a turn. Call 5, which answers after
the Bash result, then joined the open turn, the classifier's. Turn 1 was left with call 3
only, which stopped to ask for Bash, so it had no answer; the session was over, so it
showed "interrupted". In the first session the second classifier call opened a third turn
and took call 5's answer. The fix is item 3: with the classifier calls apart, call 5 joins
turn 1.

### This session (2.1.341) before and after
Before:
```
Turn 1  interrupted · 1 call · Bash ✓
        PROMPT  Run this with your Bash tool and tell me what it printed: curl …
Turn 2  done · 2 calls
        PROMPT  (system) CLAUDE.md context   The following is the user's CLAUDE.md …
        ANSWER  It printed `200`. …                                (call 5's answer)
Side calls  quota probe · title generation · prompt suggestion
List    2 prompts
```
After:
```
Turn 1  done · 2 calls · Bash ✓
        PROMPT  Run this with your Bash tool and tell me what it printed: curl …
        ANSWER  It printed `200`. …
Side calls  quota probe · title generation · auto-mode classifier (CLAUDE.md) ·
            prompt suggestion
List    1 prompt · 2 main calls · 4 side calls
```

### The first Mac session (2.1.340, both kinds) before and after
Before: as under "The turn before and after" above (three turns, turn 1 interrupted,
turn 2's answer `<severity>35</severity>`, turn 3 holding turn 1's answer).
After:
```
Turn 1  done · 2 calls · Bash ✓ · 4 sites
        PROMPT  Run this with your Bash tool… curl …
        ANSWER  I ran the command and it printed 200…
Side calls  … · auto-mode classifier (CLAUDE.md) · auto-mode classifier (transcript) · …
List    1 prompt
```
If the second kind turns out to offer tools, its grade still makes it a side call
(AC18); the manual check (Part B) looks at its row in the side calls.

## Item 9: what the Mac check and the Linux repro show
On the Mac (Part B, 2026-12-16, Claude Code 2.1.341, build `f668be6`) the title call was a
turn ("Turn 1", `claude-opus-5-5`, 0.9 s, 1 call, no tools) and the sessions list was
titled by its prompt. Reproduced on Linux the same day with Claude Code 2.1.348, the same
throwaway setup as item 1 (ports 17495–17499, temp config and store, `--settings`, one
short prompt): 2 prompts, the same list title. The captured title request:

| field | value |
|---|---|
| model, `max_tokens`, stream | `claude-opus-5-5`, 128000, streamed |
| tools | `"tools": []` (an empty list; stored as `has_tools: true`, no tool names) |
| output format | `output_config.format`: a JSON schema, object with a required string `title` |
| system | the billing line, the Claude Code line, a title-naming prompt |
| messages | one user message, one text block, below |
| answer | `{"title":"…"}`, `end_turn`, 18 output tokens |

```
<tools-used-before-summary>unreadable-tools-used-before-summary</tools-used-before-summary>
<session>
<the typed prompt>
</session>

Write the title in the predominant language of the session — …
```

018's format, still in the 2026-12-10 Mac capture (2.1.341): the user text starts with
`<session>`, no tools member. The same client version sent both formats on different
days, so the format is not tied to a version. The output schema is not in the canonical
events, so the rule reads the user text, the tools and the answer (AC26).
