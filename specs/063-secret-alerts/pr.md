## What

A session now says when a secret was touched (spec [063](specs/063-secret-alerts/spec.md)).

- **Files.** "Needs a look" gets an item when Read, Grep, Glob, Edit or Write names a secret file, when a file effect touches one, and when a Bash command names one: "Read .env", "turn 3".
- **Text.** It gets one when a prompt or a tool result holds an Anthropic, OpenAI, GitHub, GitLab, Slack, Stripe or AWS key, a private key block or a JWT: "AWS access key in a tool result", "turn 5". Model replies are not scanned.
- **Attempts.** A call that was denied, blocked by a sandbox or failed touched nothing. It is an info item of its own, "Tried to read .env (blocked)", counted as "1 secret attempt" and listed in `secret_attempts`. A value in the output of such a call still counts as a secret touched. The last word is `blocked` when a hook or the output says it was not allowed, `failed` for any other error, and `no result yet` when nothing says how the call ended.
- **Never the value.** Only the kind and the place are kept. A path that itself holds a key is shown as "a secret file". Capture still stores everything as sent (ADR 0005).
- **API and export.** `secrets` in the session view and the JSON export lists every touch, also those past the eight items the page shows.
- **Settings.** `capture.secret_alerts`: on by default, with `extra_paths`, `ignore_paths` and `extra_patterns`, checked when the config is loaded.
- `internal/core/` is unchanged. No new dependency, no store change. What a tool call names is read in the Claude Code profile only.

## Old sessions

Alerts are worked out when a session's view is built, and kept with the cached view. The rules are part of the cache's identity, so after an upgrade or a changed setting the background pass that already runs after a start builds stored sessions again. A session opened before that gets its alerts then.

500 sessions of 20 calls with 8 KiB of tool output each (`BenchmarkSecretAlerts500`, medians of 5 runs):

| | Off | On |
|---|---|---|
| List, everything cached | 7.32 ms | 7.73 ms |
| List, nothing cached | 8.32 ms | 8.22 ms |
| First view of one session | 8.42 ms | 10.15 ms |
| One session's list facts, in the background | 13.44 ms | 14.09 ms |

"Off" is this branch with the switch off. The list differences are within the spread of the runs. A first view takes about 20% longer. **An earlier version of this text said 8%; that was wrong:** the benchmark's store left out the history, so no tool output was scanned. It now sends it as a client does, and fails unless the planted secrets are found.

## False alarms

- Key formats: 0 hits in the repo's 897 tracked files (9.4 MB of recorded traffic, docs and source). None of them holds a real key.
- Commands: 21 lines of the repo's scripts and docs had a hit when read as commands, and each does name a secret file.
- Seeded sessions: the 7 alerts and 3 attempts they were made for, and no other.
- Not measured: a rate on real sessions, since no real store was read. A made-up JWT or a throwaway private key is still reported.

## Acceptance criteria

| AC | Evidence |
|---|---|
| AC1 file and search tools | `TestViewSecrets_FileAndSearchTools`, `TestViewSecrets_LargeToolInput`, `TestProfile_ToolTargets`, `webtest/secret-alerts.test.js` |
| AC2 file effects | `TestViewSecrets_EffectWithNoToolItem`, `TestViewSecrets_EffectCoveredByTool`, `TestViewSecrets_OutsideChange`, `TestViewSecrets_SeveralCallsOnePath` |
| AC3 Bash commands | `TestViewSecrets_BashCommand`, `TestCommandFiles` |
| AC4 default files | `TestSecretFile_Defaults` |
| AC5 values in text | `TestFind_EachFormat`, `TestFind_LooksLikeAKey`, `TestViewSecrets_ValueInPromptAndResult`, `TestViewSecrets_ValueInReply`, `TestViewSecrets_SubAgent` |
| AC6 never the value | `TestSecretAlerts_NoPartOfTheValueAnywhere` (page data, API, export, view cache, log), `TestViewSecrets_NoPartOfTheValue`, `TestViewSecrets_PathHoldingAValue`, `TestFind_NamesOnly` |
| AC7 settings | `TestLoad_SecretAlertsFile`, `TestLoad_SecretAlertsEnv`, `TestLoad_SecretAlertsErrors`, `TestViewSettings_SecretAlertsSettingsApply`, `TestRun_BadSecretAlertsStopsTheStart` |
| AC8 the switch | `TestLoad_SecretAlertsDefaults`, `TestViewSettings_SecretAlertsSwitch`, `TestViewSecrets_Off` |
| AC9 old sessions, speed | `TestSecretAlerts_CachedSessionFollowsTheSettings`, `TestSecretAlerts_LiveSessionGainsAnAlert`, `TestSecretAlerts_IncrementalEqualsFull`, `BenchmarkSecretAlerts500` |
| AC10 API and export | `TestSecretAlerts_ViewAndExportCarryTheSame`, `TestViewSecrets_AllTouchesListed` |
| AC11 list and filter | `TestSecretAlerts_ListAndFilter`, `webtest/secret-alerts.test.js` |
| AC13 attempts | `TestViewSecrets_Attempts` (a denied Read, a sandbox-blocked `cat .env`, a failed command that printed a key, and 11 more), `TestViewSecrets_EffectsOfAnAttempt`, `TestViewSecrets_TouchedAfterAnAttempt`, `TestSecretAlerts_BlockedAttempt` (view, export, list), `TestProfile_RefusedLines` |
| AC12 false alarms | `TestFind_NoFalseAlarmInTheRepo`, `research.md` (Notes) |

## Page check

Headless Chrome at 1400, 760 and 420 px, dark and light, on seeded data. Nothing covers the sticky header and the page does not scroll sideways. No page code changed.

The sessions list moves on load exactly as on main (layout shift 0.013 to 0.018). The session page already moves on load on main, when its overview arrives. A session with five alerts has a taller overview, so it moves more at 1400 px (0.16 to 0.20) and 760 px (0.32 to 0.41), and about the same at 420 px (0.36 to 0.35).

Steps to look at it yourself: `docs/manual-checks/063-secret-alerts.md`.

## Known limits

- The page, the API and the export still show the captured text itself, as before; the alert only points to it.
- An attempt by a Bash command always says "read", whatever the command does with the file.
- A sandbox that hides a file without an error looks like a normal run, so that is listed as a touch.
- A file named through a shell variable, or read by a script the command runs, is found only if a file effect shows it.
