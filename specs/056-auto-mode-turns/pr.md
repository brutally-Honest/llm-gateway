# PR: auto-mode turns, the title call's newer format, the typed prompt, sonnet-5 price, macOS doctor fix, stop/start docs (spec 056)

Spec: [`specs/056-auto-mode-turns/spec.md`](spec.md). Branch `fix/056-auto-mode-turns` from
main, one commit per item; each code commit's git note carries the same evidence.
Decisions are D1–D25 in `research.md`; no ADR (none outlives the feature or is hard to
reverse: the shape rule is an optional interface a client may implement). `internal/core/`
is unchanged; the classifier and title rules are in `internal/clients/claudecode/` only, and the
timeline names no client (AC23).

Items 3–5 were specified from a sanitised capture made on the Mac (Claude Code 2.1.341,
`~/056-classifier-sanitised.json`, kept outside the repo). The fixtures copy its request
shape only; every text in them is made up (`testdata/auto_mode/README.md`).

## The classifier rule (items 3–5)

A Claude Code call is the auto-mode classifier when its user texts carry **both markers**:
a closed `<transcript>…</transcript>` block, and a last user text that asks for
`<severity>N</severity>`. Then:

| Answer | Tools offered | Result |
|---|---|---|
| a grade: `<severity>N</severity>` first (a `<thinking>` block before it and a `<category>` after it are allowed) | any | side call "auto-mode classifier (CLAUDE.md)" when the request holds the `<user_claude_md>` block, else "(transcript)" |
| none yet, or the call failed | any | side call "possible auto-mode classifier (…)" |
| anything else | none | side call "possible auto-mode classifier (…)" |
| anything else (a reply, a tool call) | some | not a side call: a typed prompt that quotes the classifier stays a turn |

An unsure call is therefore always a listed side call, never hidden and never a turn's
prompt or answer. Not used, on purpose (D14): the system prompt (not in the canonical
events, only its hash), `max_tokens` (64 is known for one kind only) and any single phrase
(the CLAUDE.md opening, the "Stage 1" sentence). The second kind was seen only on the
session page, so its tools and `max_tokens` are a guess (D13); the rule does not depend on
them.

Item 4: turn 1 was "interrupted" because the classifier call, having user text, counted as
a main call with a prompt and opened a turn; the call that answers after the Bash result
joined that turn, leaving turn 1 with only the call that asked for Bash. Item 3 fixes it.

## Acceptance criteria and evidence

### Item 2: the typed prompt (`fix(timeline): keep the typed prompt whole and fall back to the hook`)
- **AC1–AC6**: `TestViewPrompt_*` (6 tests: typed text after long reminders stays whole,
  long typed text without reminders is whole, a short message is unchanged, no typed text
  left takes the hook prompt, no typed text and no hook stays empty, stored typed text
  wins over a different hook) and `internal/ui/webtest/prompt-source.test.js` (4). Probe: with
  the recovery disabled, `TestViewPrompt_TypedTextAfterLongRemindersStaysWhole` fails.
- **AC7**: `TestDiskCache_*` with `diskFormat` 2 (D12); the build id already hashes the
  executable.

### Item 6: prices (`fix(anthropic): price claude-sonnet-5 from its release day`)
- **AC8**: `prices.csv` row `claude-sonnet-5,2026-06-30,,2,10,0.20,2.50,4`, header comment
  cites the pricing and model pages read 2026-12-09; `TestCostBook_Sonnet5`.
- **AC9**: the capture uses `claude-opus-5-5` and `claude-sonnet-5` only, both priced
  (research, 2026-12-10). Nothing else to add.

### Item 7: macOS doctor fix (`fix(install): give the load command when the launchd job is not loaded`)
- **AC10–AC12, E8**: `TestDoctor_LaunchdIdentityFixFollowsJobState` (fails on the old
  `doctor.go` with the `kickstart -k` fix); existing install and doctor tests unchanged.

### Item 8: stop, start and restart docs (`docs(install): explain how to stop, start and restart the gateway`)
- **AC13–AC15**: `docs/install.md` "Stop, start and restart", linked from README and
  `docs/getting-started.md`; `TestDocs_StopStartCommandsMatchTheServices` builds each
  command from the service code and checks the section quotes it.

### Items 3–5: auto-mode classifier calls
- **AC18** (`fix(claude-code): list auto-mode classifier calls as side calls`):
  `TestRules_AutoModeClassifierCallsAreSideCalls` (every call of both fixture sessions);
  `TestRun_AutoModeClassifierCallsAreSideCalls` sends both sessions through the gateway and
  reads them back through the UI API: one turn, both classifier calls named side calls,
  call details label them side calls. Probe: with the rule off, the same test sees 2 and 3
  turns, the two reported layouts.
- **AC19, E10–E12**: `TestRules_ClassifierWithoutGradeIsPossible` (in flight, failed with
  tools, other text, thinking first, category after, grade with tools).
- **AC20, E14, E15**: `TestRules_TypedPromptQuotingClassifierIsNoSideCall` (a typed prompt
  pasting the markers with a reply or a tool call; one marker only; unclosed transcript;
  grade asked before the last text).
- **AC21** (`test(timeline): keep a turn's answer when a side call interrupts it`):
  `TestView_ShapedSideCallNeverStartsATurn`: one turn, steps `[1 4]`, its own answer, no end
  mark; probe: with the shape rule ignored it gives 3 turns and turn 1 has no answer.
  `TestShapeOf_ReadsToolsAndAnswer` pins what the rule reads from canonical events.
- **AC22**: the end-to-end test's sessions-list row: 1 prompt, 2 main calls, 4 (or 5) side
  calls; the title and search read the same facts (the digest uses the same shape).
- **AC23**: the shape is `timeline.CallShape`, the rule an optional `ShapedSideCalls`
  interface; `git diff main -- internal/core` is empty.
- **AC24** (`test(claude-code): prove sessions without a classifier group as before`):
  `TestUI_SessionsWithoutClassifierGroupAsBefore`: the committed session fixture and the
  018 session give byte-equal sessions lists and views under the 056 rule and the rule
  before it; the auto-mode control differs. `TestRun_AwaySummaryAndPromptSuggestionAreSideCalls`
  and every existing timeline, view and UI test pass unchanged.
- **AC25**: fixtures `internal/clients/claudecode/testdata/auto_mode/{one,two}_classifier*`;
  cached views: D12's format bump and the executable hash (D18).

### Item 9: the title call's newer format
Found by Part B on the Mac (2026-12-16, 2.1.341, build `f668be6`): "2 prompts", turn 1
was the title call, the list was titled by its prompt. Reproduced on Linux with Claude
Code 2.1.348 (research, item 9 notes). The newer request: one user text
`<tools-used-before-summary>…</tools-used-before-summary>`, the conversation in
`<session>…</session>`, then "Write the title…"; `"tools": []`; a JSON-schema output
asking for `title`; answer `{"title":"…"}`. 018's rule wanted the text to start with
`<session>`.

| Markers (last user text) | Answer | Tools | Result |
|---|---|---|---|
| closed `<session>…</session>`, then "title" after it | `{"title":"…"}` | any | side call "title generation"; its title names the session |
| same | none yet, or failed | any | side call "possible title generation", no title |
| same | anything else | none | side call "possible title generation", no title |
| same | anything else | some | not a side call: a typed prompt quoting the format |

- **AC26** (`fix(claude-code): list the newer title-call format as a side call`):
  `TestRules_BothTitleFormatsAreTitleGeneration` (018's fixture and the newer one, which
  018's rule alone does not name); `TestRules_AutoModeClassifierCallsAreSideCalls` now
  covers every call of the three fixture sessions. Probe: with the new rule off, both
  tests fail.
- **AC27, E16–E19**: `TestRules_TitleCallWithoutTitleIsPossible` (in flight, failed, prose,
  empty title, bad JSON, title with and without tools) and
  `TestRules_TypedPromptQuotingTitleCallIsNoSideCall` (typed with tools, replied or a tool
  call; unclosed block; title asked before the block; no title asked; block in an earlier
  text; "subtitles").
- **AC28, AC31** (`test(claude-code): name the session by the newer title call's
  answer`): `TestRun_AutoModeClassifierCallsAreSideCalls` sends the three sessions through
  the gateway: one turn each, the title call a "title generation" side call, and the
  session title (list row, page overview with `title_source` generated, search) is the
  title call's answer; searching the title call's prompt finds nothing. Probe: with the
  rule off, the newer-title session has 2 turns.
- **AC29, E20** (`fix(timeline): count an empty tools list as no tools offered`):
  `TestShapeOf_EmptyToolListOffersNone` (no member, `[]`, unnamed tools, content not
  stored, no hash, named tools). Probe: with the old fallback, "empty list" reads 1 tool.
  `git diff main -- internal/core` is empty, and item 9 changes nothing in core, protocols or
  capture (`git diff f668be6 -- internal/core internal/protocols internal/capture` is empty;
  the branch's only protocols change is item 6's price row).
- **AC30** (`fix(ui): bump the view-cache format so cached sessions regroup`):
  `diskFormat` 3; `TestDiskCache_DamagedEntries/format_2` rewrites a cached memo and view
  to format 2 and sees both rebuilt (probe: with `diskFormat` 2 it fails). Research D23
  corrects D18.
- **AC31, old sessions** (`test(claude-code): prove sessions without the new title group
  as before`): `TestUI_SessionsWithoutNewerTitleGroupAsBefore`: the committed fixture, the
  018 session and both auto-mode sessions with 018's title give byte-equal lists and views
  under item 9's rule and the rule before it; the newer-title session differs (control).
  `TestFixtures_NoIdentifiers` passes with the new fixture folder.
- **AC32** (`docs(spec): record which claude code side calls kept their format`, `docs(spec):
  add the title row to the 056 mac check`, `docs(repo): list the newer title-call fix in
  the 1.0.0 changelog`): research's item 9 notes; Part B's title row and re-read of the
  `f668be6` session; CHANGELOG `[1.0.0]`.
- The real repro store, served by the fixed build: the session is titled "example.com HTTP
  status code" (`generated`) with `title generation` among its side calls.

### Whole change
- **AC16**: `make verify` passes at the branch head (lint 0 issues, every Go package ok, web tests 370/370); `go run golang.org/x/vuln/cmd/govulncheck@v1.10.0
  ./...` (the version `.github/workflows/verify.yml` pins) on go1.26.12: "No
  vulnerabilities found."; `TestFixtures_NoIdentifiers` passes.
- **AC17** (`docs(spec): write the 056 mac check for the fixed session page`,
  `docs(repo): list the 056 fixes in the 1.0.0 changelog entry`, `docs(roadmap): add 056
  auto-mode turns before the release`): `docs/manual-checks/056-auto-mode-turns.md` Part A
  (done, the capture) and Part B (passed on the Mac, 2026-12-17); CHANGELOG `[1.0.0]`;
  roadmap Next.

## Manual check results (Mac, 2026-12-17, build `58fe60e`)
Part B of `docs/manual-checks/056-auto-mode-turns.md` passed in full; its Results table
has each row.
- **B1**: installed from the pushed branch; `gateway --version` 58fe60e; every required
  doctor check passes.
- **B3, fresh session**: 1 prompt, the generated title, one turn (prompt whole, Bash ✓,
  sites, the real answer); side calls title generation, auto-mode classifier (CLAUDE.md),
  quota probe and prompt suggestion; exact cost, no `≥`.
- **B3, first Part B session (`f668be6`)**: was two turns; now 1 prompt, the generated
  title, one turn, title generation a side call (AC30).
- **B3, original broken session**: one turn, "≥ $0.65"; the prompt suggestion side call's
  health line is "The client disconnected before the reply finished.", confirming D25.
- **B4**: all 12 macOS stop, start and restart rows matched, including doctor's
  `launchctl bootstrap` fix when the job is not loaded (AC10).
- The Part A session's re-read row was not reported in this run.

## Known limits
- **D11, the hook fallback and the list title.** The prompt hook is used only when a call
  turn's stored message cannot be read back whole (an image in the message, or content not
  stored). In that case the turn shows the hook's prompt, but the sessions-list title and
  search still read the stored text, not the hook's prompt. AC6 holds whenever the stored
  text has the typed text, which is every case seen so far, the reported bug included.
  Matching hooks to turns in the incremental digest was left out so old sessions' digests
  stay unchanged.
- **E14.** A typed prompt that quotes both classifier markers, and whose call fails with
  no answer, is listed as a "possible auto-mode classifier" side call rather than a turn:
  the safer outcome the brief asks for.
- **D13.** The second classifier kind's request was never captured; its fixture's
  `max_tokens` and tools are guesses. Part B of the Mac check looks at its row if it runs.
- Every model call's reply text is now read for its shape (D16); the build reads the same
  text through the per-hash memo.
- **Item 9, other side calls.** The captures show the prompt suggestion, compaction and
  quota probe unchanged (forks or the plain probe), so only the title call has a new rule.
  The away summary was not captured on 2.1.341 or later; if it, or a later kind, moves to
  the wrapped shape (`<tools-used-before-summary>`, a wrapped copy of the conversation, a
  structured answer, no tools), it shows as a turn until a rule names it (research,
  item 9 notes).
- **Item 9, E18's cost.** As E14: a typed prompt that pastes a `<session>` block and asks
  for a title, whose call fails with no answer, is a "possible title generation" side call.
- **D19.** The title call's JSON-schema output format is the strongest marker but is not in
  the canonical events, so the rule does not read it.

## Deviations from the spec
- AC19's "possible" outcome also covers a call that offers no tools and answers with
  something other than a grade (spec text updated before the build, D15).
- Part B of the manual check is written but not run: it needs the Mac. The spec stays
  `status: draft` until it is.
- (2026-12-17) Part B passed on the Mac on build `58fe60e`; the spec is `status: done`.
- (2026-12-16) Part B's first run, on `f668be6`, failed at B3 (the title call shown as a
  turn); item 9 was added to the spec and fixed on this branch. Part B is to run again on
  the new build.
- D18 said no second cache bump; D23 bumps `diskFormat` to 3 anyway, at the brief's
  request, so the regrouping proof does not rest on the executable hash.
