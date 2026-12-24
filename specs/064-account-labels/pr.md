## What

Each session is labelled with the Claude account it came from (spec [064](specs/064-account-labels/spec.md)).

- **Folder.** The label is the Claude config folder, read from `transcript_path` in the session's hook events: `~/.claude`, `~/.claude-personal`. With no hook data it is "unknown".
- **Name.** `ui.accounts` in the config file maps a folder to a name you choose. Old sessions show a new name after a restart, without being rebuilt.
- **Organisation.** A short label such as `org 3fa2c1`, also for sessions with no hook data.
- **Where.** On each row of the sessions list ("~/shop-api · account ~/.claude · claude-sonnet-5"), as plain items under the session page's title (facts, so they do not look like the buttons), in the Markdown and JSON exports, and in the API (`overview.account`, `list.account`).
- **Filter.** An **Account** list next to the other filters. It combines with them and the search, and is kept in the URL. The rows on screen stay until the picked account's rows are read, then change in one step. `GET /api/sessions` takes `account` and answers with the known `accounts`.
- `internal/core/` is unchanged. No new dependency, no store change. The folder is read in the Claude Code profile and the organisation in the Anthropic adapter.

## What a real call showed

One real call was made through a temporary gateway; only names and shapes were read, and its store was deleted.

- Anthropic's responses carry an `Anthropic-Organization-Id` header.
- The request's `metadata.user_id` has an `account_uuid` field.

The label is made from the header: "org " and six hex digits of a SHA-256 of the id. The id is a random UUID, so it cannot be read or guessed from the label. The header itself was already stored and shown with a call's headers, as sent; that does not change.

## Acceptance criteria

| AC | Evidence |
|---|---|
| AC1 folder from the hook | `TestAccountFolder`, `TestBuildView_Account` |
| AC2 name, folder still visible | `TestAccount_Named`, `webtest/accounts.test.js` (`theSessionPageNamesTheAccountAndItsFolder`) |
| AC3 unknown | `TestAccountFolder_None`, `TestBuildView_Account`, `webtest/accounts.test.js` |
| AC4 organisation label | `TestOrgLabel`, `TestOrgLabel_NoHeader`, `TestOrgLabelByProtocol`, `TestAccounts_TwoOrganisations` |
| AC5 page and list | `TestAccounts_ViewListAndExport`, `webtest/accounts.test.js` |
| AC6 filter | `TestAccounts_Filter`, `TestAccounts_PendingRows`, `webtest/accounts.test.js`, `webtest/filters.test.js`, `webtest/route.test.js` |
| AC7 API and exports | `TestAccounts_ViewListAndExport`, `TestAccounts_ListOfKnown`, `TestExport_ShowsTheAccount` |
| AC8 new name, no rebuild | `TestAccounts_RenameNeedsNoRebuild`, `TestAccounts_ServingDoesNotChangeTheCache` |
| AC9 config checks | `TestLoad_AccountsErrors`, `TestLoad_AccountsHomeFolder` |
| AC10 no store change, list speed | the table below |
| AC11 rows stay while another account is read | `webtest/app-list.test.js` (`aPickedAccountKeepsTheRowsUntilItsAnswerReplacesThemAtOnce`, `theLastOfTwoQuickPicksWins`, `aFailedPickShowsTheErrorAndRetryReadsThePickedAccount`, `theFirstAnswerOrAnotherPageEndsTheHeldFirstPaint`), `webtest/theme.test.js`, the page check below |
| AC12 facts, "account" in a row | `webtest/accounts.test.js` (`everyFactOfTheHeaderIsAnItemWithAQuietLabel`, `theFactsDoNotLookLikeButtons`, `aRowShowsTheAccountAfterTheFolder`), the page check below |

**Deviation, AC10:** the list is about 1% slower. 500 sessions of 20 calls and 20 hook events each, medians of 3 runs:

| | main | this branch |
|---|---|---|
| List, everything cached | 16.30 ms | 16.50 ms |
| List, nothing cached | 17.25 ms | 17.46 ms |
| First view of one session | 4.35 ms | 4.44 ms |

## Page check

Headless Chrome at 1400, 760 and 420 px, dark and light, on seeded data. Nothing covers the sticky header, the page does not scroll sideways, and picking an account moves nothing.

Recorded frame by frame with a delay on every request: picking an account keeps the old rows until the new ones replace them, and a reload with the account in the URL goes from the page's plain background straight to the rows, with no loader between. That background still shows for a moment (about 50 to 70 ms locally, as before), since a reload starts the page again. The list no longer moves on load (layout shift 0.013 to 0.018 on main, 0 here). The session page already moves on load on main, when its overview arrives. At 1400 px that is unchanged (0.16); at 420 px it is slightly more than on main, because the facts under the title wrap to more lines.

One existing web test changed: `pending-rows.test.js` pinned that an empty line under the title is hidden while a row loads. Every loaded row now has that line, so it keeps its height instead.

Steps to look at it yourself: `docs/manual-checks/064-account-labels.md`.

## Known limits

- An account first seen by a live update can be missing from the filter until the list is read again.
- Two accounts of one organisation have the same organisation label; the folder tells them apart.
