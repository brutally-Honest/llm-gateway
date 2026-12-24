---
feature: 064-account-labels
kind: feat
created: 2026-12-24
branch: feat/064-account-labels
status: done
---

## Problem
Someone with two Claude accounts keeps a config folder for each (`~/.claude`,
`~/.claude-personal`). All their sessions land in one gateway, and nothing on a session says
which account it used, so work and personal sessions cannot be told apart or listed alone.

## Goal
Every session is labelled with the config folder it came from, under a name the user can
choose, and with a short label of the organisation the provider billed. The session page and
the sessions list show it, and the list can be narrowed to one account.

`internal/core/` is unchanged. The folder is read in the Claude Code profile and the
organisation in the Anthropic adapter, each through an optional interface.

## What Claude Code and Anthropic really send
Checked with a real call (`research.md`, Notes): Anthropic's responses carry an
`Anthropic-Organization-Id` header, and the request's `metadata.user_id` has an
`account_uuid` field. So an organisation label is possible and is part of this change; it is
made from the header.

## Non-goals
- Showing the organisation's or the account's id, or a part of it, in the label. (The raw
  header is already stored and shown with a call's headers, as sent; that does not change.)
- Naming an organisation, or telling two accounts of one organisation apart.
- Costs or totals per account.
- A store migration or a new index.

## Acceptance criteria
- **AC1** — When a session has a hook event whose payload has a `transcript_path`, the
  session shall be labelled with the config folder before the last `/projects/` in it, the
  home folder shown as `~`.
- **AC2** — When the config's `ui.accounts` gives that folder a name, the name shall be the
  label, and the folder shall stay visible on the session page.
- **AC3** — When a session has no hook event that names a folder, its label shall be
  "unknown".
- **AC4** — When a response of the session names an organisation, the session shall also show
  a label made of "org " and six hex digits of a hash of the id: the same id gives the same
  label, and neither the id nor a part of it is in the label.
- **AC5** — The session page and each row of the sessions list shall show the label.
- **AC6** — When an account is picked in the list's filter, the list shall show only that
  account's sessions, "unknown" included; the filter shall combine with the kind and the
  search text, and be kept in the page's URL.
- **AC7** — The session API, the list API and the JSON and Markdown exports shall carry the
  account; `GET /api/sessions` shall take `account` and list the known ones in `accounts`.
- **AC8** — When a name in `ui.accounts` is changed and the gateway restarted, old sessions
  shall show the new name without their cached views being rebuilt.
- **AC9** — When `ui.accounts` holds a folder that is not absolute or from `~/`, a name that
  is empty, longer than 40 characters or "unknown", or one folder twice, the gateway shall
  not start, with an error that names the key and the line, never the value.
- **AC10** — The store shall not change, and the sessions list shall not get slower on 500
  sessions (measured before and after).
- **AC11** — When another account is picked, the rows on screen shall stay until the new ones are
  read and then change in one step, and nothing around them shall move. A reload with an account
  in the URL shall show the list with its rows, not a loader first, unless reading them takes
  longer than a moment (0.4 s).
- **AC12** — The session page shall show each fact under the title as its own item with a quiet
  label, wrapping in a narrow window. An item shall not look like a button in any theme: no
  border, background, shadow, hover or pointer cursor. A list row shall write the account as "account <label>".

## Edge cases
- **E1** — The project's own path holds `/projects/` → the last one counts (AC1).
- **E2** — A session row whose facts are not built yet → the filter counts it as still being
  checked, like "Needs a look" does, and the row shows no account yet (AC6).
- **E3** — Two folders with the same name → one filter entry that finds both (AC6).
- **E4** — A session whose calls name two organisations → both labels, in the order they were
  seen (AC4).
- **E5** — Hooks off, but calls captured → "unknown" and the organisation's label (AC3, AC4).
- **E6** — `account` names nothing known → an empty list, not an error (AC6).
- **E7** — Two accounts are picked quickly → the rows stay until the last pick's answer (AC11).
- **E8** — The picked account cannot be read → the error replaces the old rows (AC11).
