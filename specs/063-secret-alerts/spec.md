---
feature: 063-secret-alerts
kind: feat
created: 2026-12-24
branch: feat/063-secret-alerts
status: done
---

## Problem
An agent can read a `.env` file or an ssh key, or print a cloud key in a command's output,
in the middle of a long session. The gateway stores all of it as sent (ADR 0005), but
nothing points it out: the user has to read every tool call to notice that a secret went to
a provider and now sits in the store.

## Goal
A session that touched a secret says so under "Needs a look": what was touched and where,
never the value. It covers secret files (by path) and secret-looking values (by key format)
in prompts and tool output, for new sessions and for the ones already stored.

`internal/core/` is unchanged. What a Claude Code tool call names is read in the Claude Code
profile, through optional interfaces the timeline owns.

## Non-goals
- Redacting, blocking or deleting anything. Capture still stores and forwards everything as
  sent (ADR 0005), and text the page already showed (a prompt, a command, a tool's output)
  is shown as before. This only adds a pointer to it.
- Generic rules such as `password=`, or entropy scores: they flag code and docs all day.
- Values in model replies, system prompts or tool inputs.
- Checking whether a key is live. Nothing is sent anywhere.
- A store migration, a new dependency, or a new page.

## Acceptance criteria
- **AC1** — When a file or search tool (Read, Grep, Glob, Edit, Write and the like) names a
  secret file, the session's "Needs a look" shall have an item of kind `secret_touched`, tone
  warn, that says the tool, the path and the turn: "Read .env", "turn 3".
- **AC2** — When a file effect on a secret file is not covered by such a tool item in the
  same place, the list shall have an item for the effect. A path gives one item per tool and
  turn, with a count.
- **AC3** — When a Bash command names a secret file, the list shall have an item that names
  the file, never the command.
- **AC4** — The secret files known without any setting shall be: `.env` and `.env.*` (not
  `.env.example`, `.env.sample`, `.env.template`), `*.pem`, `*.key`, `*.p12`, `*.pfx`,
  `*.keystore`, `id_rsa*`, `id_ed25519*`, `id_ecdsa*`, `.aws/credentials`, `.netrc`, `.npmrc`,
  `.pypirc`, `.git-credentials`, `kubeconfig`, `.kube/config`, `credentials.json` and
  `service-account*.json`.
- **AC5** — When the user's prompt or a tool's output holds a value in a known format
  (Anthropic, OpenAI, GitHub, GitLab, Slack, Stripe and AWS keys, private key blocks, JWTs),
  the list shall have an item with the format and the place: "AWS access key in a tool
  result", "turn 5". The same value in a model's reply shall give none.
- **AC6** — No part of a detected value, masked or not, shall be in anything this feature
  adds: the alert on the page, in the API, in the export, in the view cache, or a log line. A
  path that itself holds such a value is shown as "a secret file".
- **AC7** — When the config sets `capture.secret_alerts`, its switch, extra paths, ignored
  paths and extra patterns shall apply; a bad path or pattern shall stop the start with an
  error that names the key and the line, never the value.
- **AC8** — With no config the alerts shall be on. With `enabled: false` no text is scanned
  and no item is made.
- **AC9** — When the gateway starts after an upgrade or a settings change, sessions already
  stored shall get their alerts from the existing background pass, or when first opened if
  that is sooner. The sessions list shall not get slower: measured on 500 sessions, list and
  first view build, before and after.
- **AC10** — The session API and the JSON export shall carry `secrets`, every touch of the
  session, also those past the eight items the page shows.
- **AC11** — The sessions list shall count the items in a row's "needs a look" words, and
  the "Needs a look" filter shall find such a session.
- **AC12** — The false-alarm rate on the repo's testdata and seeded sessions shall be
  recorded in `research.md`.
- **AC13** — When a tool call that names a secret file was denied, was blocked by a sandbox or
  failed, the session shall not list the file as touched. It shall have an item of kind
  `secret_attempt`, tone info, "Tried to read .env (blocked)", counted apart from the secrets
  touched, and an entry in `secret_attempts` in the API and the JSON export. A value found in
  the output of such a call shall still count as touched.

## Edge cases
- **E1** — A pipe hides that its first command was blocked (`cat .env | head`) → an attempt,
  when the output says that this file was not allowed (AC13).
- **E8** — A call with no result yet → an attempt, "(no result yet)", until it ends (AC13).
- **E9** — A failed command that changed the file first → the change was seen, so it counts as
  a touch, next to the attempt (AC2, AC13).
- **E2** — More than eight items → secret items come first, so other kinds cannot push them
  out of the list (AC1).
- **E3** — A tool whose result no captured call carried → its output is read from the
  tool's end hook (AC5).
- **E4** — A text over the size an entry keeps → it is scanned whole, before the cut (AC5).
- **E5** — Code in a here-document (`event.key`) or a `jq '.key'` filter → no item (AC3).
- **E6** — AWS's documented example keys (`…EXAMPLE`) → no item (AC5).
- **E7** — The client is unknown, with no profile → values in prompts and tool results are
  still found; files need a profile that says what a tool call names (AC1, AC5).
