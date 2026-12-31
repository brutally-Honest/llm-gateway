---
status: accepted
date: 2026-12-06
---

# 0026 — Install owns only its own keys in the client's settings file

Amended 2026-12-25: `CLAUDE_CODE_GATEWAY_HINT_HEADERS=1` is one of the client's owned env keys
(spec 070, AC19), so install writes it, upgrades a file without it, and removes it with the file.
Unlike the other owned keys, a missing or changed value is a doctor warning, not a failure, and
doctor's `settings-hint` check names it: it only improves what is recorded, so one gap must not
turn doctor red. The rest of this record stands.

Amended 2026-12-31 (spec 076): when the user says yes to recording app sessions, install also edits
a second file, the user's own `~/.claude/settings.json` (or the one in `CLAUDE_CONFIG_DIR`). There it
owns only the hook entries whose command is a gateway binary's `app-hook`. Since that file is the
user's and not the gateway's, it is edited as text, not decoded and written again: key order,
formatting, link and mode stay, and uninstall gives back the same bytes. A file that is not valid
JSON, or changed since the plan was shown, is left alone and the lines are printed. "Sorted keys"
and "install replaces it" below are about the gateway's own file only.

## Context
`gateway install` wrote `claude-settings.json` from the config on every run. Keys the user
added were dropped without a word, including `sandbox.network.allowAllUnixSockets`, which
`docs/clients/claude-code.md` tells Ubuntu 24.04 users to add (spec 053 #4, #22; seen in
phase 3's manual checks). Doctor already compared only the keys install writes, so it never
noticed the loss.

## Decision
Install owns only the keys it writes: the client's env keys (for Claude Code,
`ANTHROPIC_BASE_URL` and the proxy variables), its hooks (entries whose URL is the gateway's
hooks route, at any address), and the sandbox keys it writes when the sandbox is on. On each
install it rewrites those keys, removes owned keys the config no longer gives, and keeps every
other key at any depth. When the user changed an owned key, install's value wins and the Plan
shows the diff. Which keys are owned is the client's knowledge, so the merge lives in the
client's package and reaches `internal/install` through `Client.MergeSettings`. The merged file
is written with sorted keys; the first install that reorders a file says so once in Notes.

## Alternatives
- Keep rewriting, and make the workaround a config key: every new user key would need a
  config key, and the loss stays silent for the rest.
- Never touch an existing file, only report drift: the gateway's own keys (a moved port, the
  sandbox turned off) would then go stale, which is the failure doctor's settings check exists
  to catch.
- Preserve the user's key order: needs a hand-written JSON editor for a cosmetic gain; the
  human accepted sorted keys at spec approval.

## Consequences
A user's additions survive upgrades. An owned key edited by hand is still overwritten, and the
Plan shows it. A file that is not valid JSON cannot be merged: install replaces it and keeps a
`.bak`. Adding a key install writes means adding it to the client's owned set, or a stale
value will linger after the config stops giving it. Going back to a full rewrite is a one-line
change, but would drop users' keys again.
