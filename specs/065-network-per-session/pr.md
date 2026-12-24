## What

With several `claude` sessions at once, each one's network connections are now shown on its own page. Until now they all landed under "Unassigned connections" (spec [065](specs/065-network-per-session/spec.md), [ADR 0030](docs/decisions/0030-launch-tags.md)).

- **How.** The `claude` function asks `gateway launch-settings` for a settings file for this launch: the installed one plus a random launch id, as the proxy's user name and in a header of the gateway's hooks. The hooks tell the gateway which session the launch is in; a connection goes to the session its launch was in when it opened.
- **The file** is in `~/.local/state/llm-gateway/launches` (0700), mode 0600, named after `claude`'s own pid. It is deleted when `claude` ends. Each launch, and each start of the gateway, deletes the files of launches that no longer run.
- **If the file cannot be written**, for any reason, `claude` starts exactly as today, with one line on stderr.
- **Without a tag** today's rule decides: the one active session, else unassigned. A function from an earlier install keeps working unchanged until you reinstall.
- **`gateway doctor`** has a new check, Launch tags: whether the installed function tags launches, and whether their files can be written. `gateway uninstall` deletes the files.
- **Privacy.** The launch id and the proxy credentials are never logged, stored or forwarded; only the session they lead to is kept.
- `internal/core/` is unchanged. No new dependency, no store change, no change to the page or the API. The connections were already in the session view, the exports and the API; they are now under the right session.

The first commit is the rule you asked for in `AGENTS.md`: a permission rule or tool denial is never worked around. The older line that allowed Read, Edit and Write when a Bash command was blocked contradicted it, so it now names repo hooks only.

## Acceptance criteria

| AC | Evidence |
|---|---|
| AC1 the copy | `TestTagSettings`, `TestTagSettings_NothingToTag` |
| AC2 hook and connection name the launch | `TestHandler_LaunchHeader`, `TestNetProxy_ClaimDecidesSession` |
| AC3 several sessions | `TestTracker_TwoLaunches`, `TestRun_ConnectionsPerLaunch`, the run below |
| AC4 `/clear` | `TestTracker_SessionAtOpen` |
| AC5 before the first hook event | `TestTracker_BeforeFirstHook`, `TestTracker_WaitIsBounded`, `TestRun_ConnectionsPerLaunch` |
| AC6 today's rule as the fallback | `TestTracker_OnlyLaunchIDs`, `TestNetProxy_ClaimDecidesSession`, `TestRun_ConnectionsPerLaunch` |
| AC7 the function, bash and zsh | `TestShellFunc_LaunchFile`, `TestShellFuncReturnsClaudeStatus`, `TestBinary_LaunchSettings` |
| AC8 0600 in 0700 | `TestWrite_PrivateFile`, `TestBinary_LaunchSettings` |
| AC9 a failed write | `TestShellFunc_NoLaunchFile`, `TestWrite_Failures`, `TestBinary_LaunchSettings` |
| AC10 deleted, swept | `TestSweep_RemovesEndedLaunches`, `TestSweep_ReusedPid`, `TestRun_SweepsLaunchesAtStart`, `TestBinary_LaunchSettings` |
| AC11 doctor | `TestDoctorLaunches` |
| AC12 uninstall | `TestUninstallLaunches` |
| AC13 nothing logged, stored, forwarded | `TestRun_ConnectionsPerLaunch` (reads the log and every file of the store), `TestHandler_LaunchHeader`, `TestNetProxy_PlainHTTPRecordsURL` |
| AC14 an old function | `TestRun_ConnectionsPerLaunch` (`old`), the run below |

**With the real Claude Code** (2.1.358, Linux, a stub provider, a made-up key, `.invalid` hosts): three `claude -p` at once, two with the new function (bash and zsh), one with the old. Each new one had its own curl, Node and git connections on its page, and the old one's three were unassigned. While they ran there were two files of mode 0600; afterwards none.

On a terminal, in bash 5.3 and zsh 5.9: Ctrl-C, suspend and `fg`, and the exit status are the same as with today's function.

## What it changes on your machine

This changes install, so the function reaches you only when you run `gateway install` again and open a new terminal.

**Mac check, for you to run:** `docs/manual-checks/065-network-per-session.md`. Two sessions at once with the sandbox off and on, curl, Node, git, SOCKS, and an old function. No `$` in its commands.

**Parts of the full Mac check (`macos-v1.md`) that apply:** step 3 (`--check`, `--dry-run`), steps 4 and 5 (install, doctor), step 6's "Network effects" and "Unassigned" rows, step 7's sandbox rows with V1 and V3, and step 8's "Install again", "Uninstall from plain session" and "doctor after uninstall". Not needed: the release archives, `shasum`, Gatekeeper and launchd setup, cost and file changes, `kickstart` and `kill -9`, and the Prometheus, Grafana and Jaeger stack. `install.sh` is unchanged.

## Not tested, and known limits

- **Sandbox on.** Sandboxed commands cannot run on this machine. They probably carry no tag, since the sandbox gives them proxy settings of its own, and then today's rule holds for them. The Mac check finds out.
- **SOCKS** carries no tag: nothing sends a user name over it. Today's rule holds.
- **bash 3.2**, macOS's own, only through CI and the Mac check.
- A connection made before the first prompt is listed nowhere until that prompt, or until 5 minutes after it ended. If no prompt comes by then, today's rule decides, so it can land on the one other active session, as it does today.
- In bash, a session that was suspended and resumed leaves its file until the next launch or gateway start. So does a killed one, in both shells.
- `env` run inside a session prints the launch id, so it can be in that session's captured output. It is no secret.
