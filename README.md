# LLM Gateway

[![verify](https://github.com/brutally-Honest/llm-gateway/actions/workflows/verify.yml/badge.svg?branch=main)](https://github.com/brutally-Honest/llm-gateway/actions/workflows/verify.yml)

## What it is

An observability-first LLM gateway in Go. It sits between an LLM client and a provider,
passes the traffic through unchanged, and records prompts, responses, tool calls, tokens
and API-equivalent cost. It is not a harness: it never runs agents, executes tools or
edits files. It is built to be client- and provider-agnostic.

Today Claude Code is the only built client and Anthropic Messages is the only built
protocol. Other clients and providers are designed for, not built
([PLAN.md §3](PLAN.md#3-client-support)).

## Who it is for

Someone who runs Claude Code on their own Linux or macOS machine and wants to see what it
does and what it would cost. New to this? Start with [docs/getting-started.md](docs/getting-started.md).

The sessions list, one session's page, one turn of a session in full, and what each subagent
of a session did (demo data, made by `docs/manual-checks/demo-screenshots.sh`; GitHub shows
the light or dark one to match your theme):

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/sessions-dark.png">
  <img alt="The sessions list: tiles for sessions, model calls, files changed, sites, tokens and API-equivalent cost, then one row per session with a box to tick it for export" src="docs/images/sessions-light.png" width="720">
</picture>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/session-dark.png">
  <img alt="A session page: the turn list, the Export button, the session's time and context, and a Needs a look list of a failed edit, a failed call, an edit made outside a tool, changes that cannot be pinned to one tool call and a turn seen only by hooks" src="docs/images/session-light.png" width="720">
</picture>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/session-turn-dark.png">
  <img alt="One turn of a session: the prompt, the commands, the page fetched, the files edited and the answer" src="docs/images/session-turn-light.png" width="720">
</picture>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/session-agents-dark.png">
  <img alt="The Agents view of a session: three subagents, one nested under another, each with its state, model, calls, times, cost and a bar that shows when it ran" src="docs/images/session-agents-light.png" width="720">
</picture>

## What you see in the UI

- A list of sessions, with prompts, subagents, tokens and API-equivalent cost.
- Each session's tool calls, file changes and network connections, and which subagent did what.
- Every file's changes across sessions, and how long each tool takes and what each model costs.
- A "needs a look" list of failures and effects that cannot be pinned to a tool call.
- Live updates while a session runs, and a banner when capture is degraded.

Details: [docs/ui.md](docs/ui.md).

## What it records and what it does not

- Records model calls (prompts and responses), tool calls and results, tokens and cost.
- Records file changes, and network connections made through its proxy. All Bash traffic goes through the proxy only when the optional sandbox is on.
- Stores copies as sent, secrets in prompts and files included. Auth headers and keys are not stored.
- Misses calls that do not go through the gateway, such as Claude Code's direct checks to `api.anthropic.com`.
- Listens on loopback only and has no login.

Details: [docs/what-gets-recorded.md](docs/what-gets-recorded.md).

## Install

```sh
curl -fsSL https://raw.githubusercontent.com/brutally-Honest/llm-gateway/main/install.sh | sh
```

The installer shows its plan and asks before it changes anything. To look first, end that
line with `sh -s -- --check` or `sh -s -- --dry-run`. Every flag is in the
[flags table](docs/install.md#one-line-installer); requirements are in
[docs/install.md](docs/install.md#requirements).

Or build from source (Go 1.26.12 or later), then run the installer from the build:

```sh
make build && ./bin/gateway install
```

When it finishes, open a new terminal and run `claude`.

## Check it works

```sh
gateway doctor
```

Then open <http://127.0.0.1:7199> in a browser on the same machine. Use `claude`, and the
session shows up there.

To stop, start or restart the gateway (for example after editing `config.yaml`), see
[Stop, start and restart](docs/install.md#stop-start-and-restart).

## Uninstall

```sh
gateway uninstall            # removes the service, the claude function and the settings file
gateway uninstall --purge    # also deletes the config folder and the default data folder
```

Plain `uninstall` keeps your config, your recorded data and the `gateway` binary. `--purge` keeps a data folder set with `capture.dir`, on macOS the logs in `~/Library/Logs/llm-gateway`, and the startup-error record under `~/.local/state/llm-gateway`.

## Contributing

`make setup` once, then `make verify` before you push.

## Docs

- [docs/getting-started.md](docs/getting-started.md): install and first use, in plain words.
- [docs/what-gets-recorded.md](docs/what-gets-recorded.md): what is kept, what is missed, privacy, disk growth.
- **Limitations:** [docs/what-gets-recorded.md](docs/what-gets-recorded.md): what the gateway misses and the known limits of v1.
- **Roadmap:** [docs/roadmap.md](docs/roadmap.md): what comes next.
- [CHANGELOG.md](CHANGELOG.md): what each release changed.
- [docs/ui.md](docs/ui.md): the web UI, page by page.
- [docs/architecture.md](docs/architecture.md): how the gateway is built.
- [docs/install.md](docs/install.md): requirements, flags, doctor checks, paths, troubleshooting.
- [docs/capture.md](docs/capture.md): what the capture store holds.
- [docs/observability.md](docs/observability.md): the gateway's own metrics, traces and health.
- [docs/clients/claude-code.md](docs/clients/claude-code.md): how Claude Code connects, and its limits.
- [docs/clients/claude-code-hooks.md](docs/clients/claude-code-hooks.md): Claude Code hook events.
- [docs/release-checklist.md](docs/release-checklist.md): the steps before a release.
- [docs/decisions/](docs/decisions/): ADRs for decisions that are hard to reverse.
- [PLAN.md](PLAN.md): the plan: goals, phases, stack and open questions.
- [AGENTS.md](AGENTS.md): how work is done in this repo: workflow and rules.

## License

The code is under the MIT License: see [LICENSE](LICENSE). The Geist font the web UI uses
is under the SIL Open Font License: see [docs/licenses/geist-OFL.txt](docs/licenses/geist-OFL.txt).
