# Research: secret alerts (063)

## Decisions
- **D1** (2026-12-24) — Alerts are worked out when the timeline and the view are built, not at capture and not in the store — they follow rules that change (the program's and the user's), so a stored label would go stale, and the session caches already hold the result.
- **D2** (2026-12-24) — A text is scanned once, when its entry is built and before it is cut to 16 KiB; the entry keeps only the names of the formats found — a live session's rebuild reuses its entries, so old text is not scanned again.
- **D3** (2026-12-24) — The settings' hash is in the disk cache's identity — changing a path or a pattern rebuilds the cache in the background, the same way an upgrade does.
- **D4** (2026-12-24) — `secret_touched` is first in the order of kinds — the page cuts the list at eight, and a session with eight failed tools must not hide a leaked key.
- **D5** (2026-12-24) — `id_rsa*`, `id_ed25519*` and `id_ecdsa*` also match the `.pub` half, which is not secret — the list is the one the spec was given; `ignore_paths: ["*.pub"]` turns it off.
- **D6** (2026-12-24) — Private keys need the header line and 40 characters of key after it — the header alone is in countless docs and in this repo's own patterns.
- **D7** (2026-12-24) — OpenAI keys need the `T3BlbkFJ` marker in the middle, and a JWT's first part must decode to JSON with `alg` — `sk-` and `eyJ` alone are too common.
- **D8** (2026-12-24) — The package is `internal/secretscan` and holds no provider's or client's logic beyond the key formats' names; reading a tool call's input is the profile's (`ToolTargeter`, `ToolOutputReader` in `internal/timeline`).
- **D9** (2026-12-24) — Extra patterns can be set in the file only, not by an env var — env lists are split at commas, which expressions contain.
- **D10** (2026-12-24) — In a sub-agent's call the "user" text is the model's own instruction, so it is not scanned as a prompt; its tool results are.
- **D11** (2026-12-24) — The JSON export and the API carry every touch in `secrets`, beside the eight items of `needs_look` — an agent needs the whole list. The export's version stays 1: a field was added, none changed.
- **D12** (2026-12-24) — The files a tool call names are read from its whole input when the entry is built, not from the cut copy in the view — a `.env` written with more than 16 KiB of content gave no alert before (found by a test).
- **D13** (2026-12-24) — A bare `name.key` in a command counts only when it stands alone, like an argument — in code given to `node -e` or `jq` it is far more often a field (`item => item.key`). With a slash it always counts.
- **D14** (2026-12-24) — A change to a secret file with no tool running is listed once, as a secret, not also as "changed with no tool running" — two items for one change, and the second would show a path the first one hides.
- **D15** (2026-12-24) — No ADR: nothing is stored, and the switch, the lists or the whole feature can be taken out again without touching a store.

- **D16** (2026-12-24) — A tool call that was denied, blocked or failed is an attempt, not a touch, at the user's request after their check of the PR. This replaces the part of E1 that let a failed Bash command count as a touch "since it may have read the file first". What still tells of a real read then is a value in its output or a change on the disk; both count.
- **D17** (2026-12-24) — The word after an attempt is "blocked" only when something says so: a permission-denied hook, a call that never ran, or an output line that says it was not allowed. Any other error is "failed" — a missing file was not blocked.
- **D18** (2026-12-24) — Which lines say "not allowed" is asked of the client's profile (`RefusedLines`), and the secret files on those lines are found by the rules — the texts differ per client, and only the names of files are kept from them. They are read from the whole output, before the cut, since an error comes last.
- **D19** (2026-12-24) — Attempts are a list of their own, `secret_attempts` — a script that counts `secrets` must not count what never happened.

## Notes
- (2026-12-24) The package was first named after the plain word for what it finds. A folder with that name falls under a common agent deny rule (`Read(**/secrets/**)`), so a reviewer's agent could not have read the code. It is named `secretscan` instead.
- (2026-12-24) **False alarms, key formats:** none. The rules were run over every tracked file of the repo (897 files, 9.4 MB: recorded API traffic, docs, Go and JavaScript source, test data): 0 hits, and none of those files holds a real key. `TestFind_NoFalseAlarmInTheRepo` keeps the recorded traffic and the docs at 0.
- (2026-12-24) **False alarms, commands:** every line of the repo's scripts, Makefile, workflows and docs was read as if it were a command: 21 lines had a hit, and each does name a secret file (`.env`, `id_rsa*`, `kubeconfig` and the like).
- (2026-12-24) **False alarms, seeded sessions:** the three sessions of `TestSeed063` give the 6 alerts they were made for and no other; `.env.example` gives none.
- (2026-12-24) What this does not show: a rate on real sessions. The user's own store was not read. A private key made for a test, or a JWT from a public tutorial, is still reported: the format cannot tell.
- (2026-12-24) **Speed, 500 sessions** of 20 calls with 8 KiB of tool output each (`BenchmarkSecretAlerts500`, medians of 5 runs of 100, a Linux desktop). Off is the code path before this change.

  | | Off | On |
  |---|---|---|
  | List, everything cached | 6.34 ms | 6.30 ms |
  | List, nothing cached | 6.83 ms | 6.83 ms |
  | First view of one session | 4.42 ms | 4.65 ms (+5%) |
  | One session's list facts, built in the background | 5.28 ms | 5.49 ms (+4%) |

  So the background pass over 500 sessions takes about 0.1 s longer, and the list itself does not change.
- (2026-12-24) **Correction to the speed table.** The benchmark first used the Claude Code profile, which `internal/ui` must not name (`TestCore_NoProviderOrClientIdentifiers` caught it). It now uses the neutral client of the other tests there, and these are the figures it gives, measured the same way:

  | | Off | On |
  |---|---|---|
  | List, everything cached | 6.41 ms | 6.31 ms |
  | List, nothing cached | 6.74 ms | 6.78 ms |
  | First view of one session | 4.40 ms | 4.75 ms (+8%) |
  | One session's list facts, built in the background | 5.26 ms | 5.62 ms (+7%) |

  The background pass over 500 sessions takes about 0.2 s longer. The list differences are within the spread of the runs.
- (2026-12-24) **Second correction to the speed table; the two before it are wrong for a first view.** In the benchmark's store each request left out the history, so no tool result joined its call and no tool output was scanned. The store now sends the history again as a client does, and the benchmark fails unless the five `.env` reads and the five keys in tool output are found. 500 sessions of 20 calls with 8 KiB of tool output each, medians of 5 runs of 100:

  | | Off | On |
  |---|---|---|
  | List, everything cached | 7.32 ms | 7.73 ms |
  | List, nothing cached | 8.32 ms | 8.22 ms |
  | First view of one session | 8.42 ms | 10.15 ms (+20%) |
  | One session's list facts, built in the background | 13.44 ms | 14.09 ms (+5%) |

  The list differences are within the spread of the runs (cached: 7.1 to 7.7 off, 6.7 to 8.1 on), as they should be: the list reads what is cached. The background pass over 500 sessions takes about 0.3 s longer. The benchmark's neutral client has no `RefusedLines`; Claude Code's costs about 20 µs per 8 KiB of output on top, 0.4 ms for such a session.
