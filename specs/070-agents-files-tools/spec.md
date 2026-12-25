---
feature: 070-agents-files-tools
kind: feat
created: 2026-12-25
branch: feat/070-agents-files-tools
status: draft
---

## Problem
Claude Code now runs subagents in parallel, nested and in the background, and it tells the
gateway which subagent sent each call. The gateway ignores that. A finished subagent shows as
two odd rows, its progress calls show as turns, and nothing says which agent did what, how long
it ran or what it cost. A `!` command the user ran is invisible. A file's history across
sessions, tool run times and cost by model cannot be seen at all, on the page or from a command.

## Goal
Every call belongs to the main agent or to one named subagent, and the two add up to the
session. The turns list holds only what the user typed. File history, tool stats and cost by
model have a page or a card, and each has a read-only command with `--json`.

## Non-goals
- The JSON export does not change: it stays version 1, with today's grouping. Version 2 is on
  the roadmap.
- No agent column in the store and no rewrite of stored rows: ownership is read from the stored
  request headers.
- `internal/core/` names no client. It gains one neutral field, `HarnessEvent.Duration`, and the
  optional interfaces a profile implements to read an agent from headers and texts.
- `install.sh` does not change.
- Nothing is run, stopped or edited for the user: every new route and command only reads.

## Acceptance criteria
### Who did what
- **AC1** — When a call has the agent id header, the system shall give it to that subagent,
  nested under the parent header's agent when there is one.
- **AC2** — When a call has no agent id header and today's rules say subagent, the system shall
  give it to a subagent marked `guessed`. A hook's agent type without an agent id shall not count.
- **AC3** — When neither holds, the call shall belong to the main agent. A side call keeps its
  owner, and a request class header, when present, decides side calls before the text rules.
- **AC4** — For every session, main plus all subagents shall equal the session total exactly, for
  calls, tool calls, tokens and cost.
- **AC5** — Each subagent shall have a name (the Agent call's description, linked by finish
  notice, else Agent result, else matching prompt; with no link "Subagent " and the first four
  characters of its id), a type, a model, and its running, model and tool time.
- **AC6** — Each subagent shall have one run for its task and one more each time it is messaged
  or resumed; idle gaps between runs shall not count as running time.

### Turns
- **AC7** — Only a typed prompt or a `!` command shall start a turn. A finished subagent's report
  or message shall be a main-agent step in the turn open at that time ("Read the report from
  <name>", "Read a message from <name>"). Text typed after a report still starts a turn.
- **AC8** — A message from a separate session shall keep its own row, as today.
- **AC9** — When several `!` commands and a prompt arrive in one message, the system shall show
  one row per command, then the prompt's turn. Exit code, start time and duration of a `!`
  command shall read "not reported".
- **AC10** — Live updates shall give the same view as a full build, and no typed prompt shall
  appear twice.
- **AC11** — The JSON export shall stay version 1 and byte-identical to main for every fixture.

### Pages
- **AC12** — When a session has subagents, a switch above the turns list shall offer Main agent
  and Agents N, and change the list and the Story; with none there shall be no switch.
- **AC13** — `#/files` shall list the files changed in a range with a path search, and one file's
  history with session, turn, agent, tool, lines and diff. Rows come first; who made each change
  fills in after. A change two sessions recorded in one folder shows once, credited to the
  session whose tool made it.
- **AC14** — The Sessions page shall show a tool card and a cost card for the chosen range, loaded
  after the rows; each row shall show true prompt counts and "N subagents". The session page
  shall have a Tools tab.
- **AC15** — Tool stats shall give calls, failed, typical (median), longest and total time, none
  for the Agent tool, count a duplicate hook delivery once, and say how many sessions had no hooks.
- **AC16** — No page shall move while it loads or updates (the 066 rules), in light and dark.

### Commands
- **AC17** — `gateway files`, `tools`, `costs`, `sessions`, `turns` and `agents` shall be
  read-only, call the code the UI calls, work with the gateway running or stopped, never read
  stdin, and with `--json` write one document with `format`, `version` and a fixed order, or one
  error document with a stable code.

### Store, install and speed
- **AC18** — Migration 8 shall add `hook_events.duration_ms` and an index for file changes. Time
  comes from the hook's own duration when it has one, else from the gap between hooks, marked
  approximate.
- **AC19** — `gateway install` shall set `CLAUDE_CODE_GATEWAY_HINT_HEADERS=1` in the gateway's own
  Claude settings file, and `gateway doctor` shall report it missing.
- **AC20** — On a real store the sessions list and the first open of a session shall be at most 5%
  slower than on main, and each new card or page shall load in under 300 ms for 30 days.
- **AC21** — An upgrade from v1.1.0 in a clean container shall keep the old sessions readable, be
  green in doctor, and leave nothing after `uninstall --purge`.

## Edge cases
- **E1** — An agent id with no link to an Agent call → named by its id, still totalled (AC5).
- **E2** — A session captured before agent ids existed → today's rules, marked guessed (AC2).
- **E3** — A session started with `--agent` (type, no id) → all main agent (AC2).
- **E4** — A subagent whose calls end after its turn → it stays with the turn that started it (AC5).
- **E5** — A `!` command with no reply → a row with its output and no answer (AC9).
- **E6** — `<agent-message>` from an id the session does not know → a separate session (AC8).
- **E7** — A subagent message and typed text in one message → a step, then a turn (AC7).
- **E8** — A cleanup is deleting sessions → no new query shows a row it marked (AC13, AC15).
- **E9** — The store has an older schema → the command says so with a stable code (AC17).
- **E10** — A model with no price → counted, its cost `unknown`, never an error (AC14).
