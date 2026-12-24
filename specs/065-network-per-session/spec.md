---
feature: 065-network-per-session
kind: feat
created: 2026-12-24
branch: feat/065-network-per-session
status: draft
---

## Problem
A network connection is linked to a session only when exactly one session is active. Someone
who runs two `claude` windows side by side gets neither's connections on its page: they all
land under "Unassigned".

## Goal
Each `claude` launch is tagged, so its proxied connections name their session, however many
sessions run at once. Today's rule stays for every connection without a usable tag.

Not built yet: this is the research step. `research.md` has what was tested and the proposed
design; the acceptance criteria are written when the build is approved. `internal/core/`
stays unchanged, and what is specific to Claude Code stays in its profile.

## Non-goals
- Reading or decrypting anything inside a connection.
- Asking for a password on the proxy, or refusing a connection without a tag.
- Telling a sub-agent's connections from its session's.
