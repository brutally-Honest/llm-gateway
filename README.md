# LLM Gateway

[![verify](https://github.com/brutally-Honest/llm-gateway/actions/workflows/verify.yml/badge.svg?branch=main)](https://github.com/brutally-Honest/llm-gateway/actions/workflows/verify.yml)

**See what a coding agent actually did to your files and network, next to what the model asked
it to do.** LLM Gateway runs on your own machine, between a coding agent and its model provider, and
passes every call on unchanged. It is not tied to one agent or one provider: each one plugs in as an
adapter. Claude Code with Anthropic is supported today. File changes come from checkpoints of the
project folder, and network connections from what goes through the gateway's own proxy.

![The sessions list with its cost and tool tables, then a session where the agent says that all tests pass, and the diff that shows it changed a test to expect(true).toBe(true) (made-up data)](docs/images/demo.gif)

## Why it is useful

- **Check the work, not the summary.** The changed files with their diffs, the commands and the sites,
  each with its turn and, where the evidence allows, the tool call behind it.
- **See the problems first.** "Needs a look" lists model calls that failed, secret files that were touched,
  and changes made while no tool was running.
- **Know what it costs.** Tokens and API-equivalent cost per session, model and subagent, on a
  subscription too.
- **Agents can use it too.** Almost everything the pages show is
  [also a command with `--json`](docs/reference.md#every-ui-feature-and-its-command), so an agent can
  read its own sessions, costs, file changes and failures.
- **It hardly costs time.** It adds about 0.2 ms to a small call and 0.3 ms to one that carries
  500 KB. This varies with the machine; here is
  [how it is measured](docs/observability.md#what-the-gateway-adds-to-one-call).

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/session-agents-dark.png">
  <img alt="The Subagents view of a session: three subagents, one of them started by another, each with its state, model, calls, times, cost and a bar that shows when it ran" src="docs/images/session-agents-light.png" width="720">
</picture>

## Install

On Linux or macOS, with [Claude Code](https://claude.com/claude-code):

```sh
curl -fsSL https://raw.githubusercontent.com/brutally-Honest/llm-gateway/main/install.sh | sh
```

It shows its plan and asks before it changes anything. With `sh -s -- --dry-run` in place of the last
`sh`, it only shows it. Or build it yourself with Go 1.26.12 or later: `make build && ./bin/gateway install`.
Then open a **new** terminal, run `claude`, and check that it works:

```sh
gateway doctor
```

Your sessions are at <http://127.0.0.1:7199>. `gateway uninstall` removes the service, the `claude`
function and its settings, and keeps your config and data; with `--purge` it deletes those too.

## How it compares

What the linked pages say, read in December 2026. "Not in its docs" means that they do not mention it.

| | LLM Gateway | [Langfuse](https://langfuse.com/integrations/developer-tools/claude-code) ([plugin](https://github.com/langfuse/Claude-Observability-Plugin)) | [LiteLLM](https://docs.litellm.ai/docs/simple_proxy) ([Claude Code](https://docs.litellm.ai/docs/integrations/coding_tools/claude_code)) | [ccusage](https://github.com/ccusage/ccusage) |
|---|---|---|---|---|
| How it gets its data | Sits between the agent and its provider, plus the agent's hooks, folder checkpoints and a proxy | A Claude Code hook reads the transcript after each response | A gateway that your applications send their requests to | Reads the usage data that coding tools keep on your machine |
| Best at | What one session did to your machine, turn by turn | Traces of prompts, tool calls, tokens and cost in a Langfuse project | One endpoint for 100+ providers, with keys, budgets and spend per user and team | Daily, weekly, monthly and session reports of tokens and cost, for 20 coding tools |
| Where the data lives | On your machine | Langfuse Cloud, or a Langfuse you host | On the server you host, with PostgreSQL | On your machine |
| Records file changes and network connections itself | Yes, within the [limits](#limits) below | Not in its docs | Not in its docs | Not in its docs |

- **Langfuse is the better choice** when you want your traces in a hosted service, or already use it.
- **LiteLLM is the better choice** when more than one person or application needs access, with keys
  and budgets, or when you use many providers.
- **ccusage is the better choice** when you only want the numbers, for several coding tools, with
  nothing between them and the provider.

## Privacy

- What it records stays on your machine. Nothing is uploaded: no telemetry and no update check.
  Traces of its own work are off by default; they hold sizes and times, never content.
- It listens on loopback only and **has no login**, so any program on this machine can read it.
- Prompts, files and answers are stored as sent, **with any secret in them**. Auth headers and API keys
  in headers are not stored.

[What gets recorded](docs/what-gets-recorded.md) has the details, and how fast the store grows.

## Limits

- **One agent and one provider today: Claude Code and Anthropic.** The design has room for others, but
  none is built yet.
- **Some things bypass it:** terminals opened before the install, `command claude`, IDE extensions, and
  a few checks Claude Code makes with its provider directly. The Claude desktop app's **Code** tab is
  recorded when you turn it on at install, from its session files; its other chats are not, and nor are
  its network connections ([details](docs/what-gets-recorded.md#what-bypasses-the-gateway)).
- **Files are seen at checkpoints:** the result between two of them, not every write in between.
- **Not all Bash traffic is seen** unless the optional sandbox is on. Without it, only programs that use
  the proxy settings are. HTTPS is never decrypted: you see the host, not the content.

## Three decisions

- **No root needed.** File changes are found by comparing the folder at each hook event, and
  connections by being the proxy they go through. Watching the system itself would see every write, but
  needs different code for each system or admin rights. [ADR 0014](docs/decisions/0014-effect-kind-and-no-root-sensors.md)
- **Recording never slows or breaks a call.** Copies go into a queue of fixed size. When it is full, the
  copy is dropped, logged and counted, and the page says so; the call goes on.
  [ADR 0004](docs/decisions/0004-capture-store.md)
- **It says when it does not know.** A change is tied to a tool call only on evidence. When several calls
  could have made it, all are listed and none is picked. [ADR 0015](docs/decisions/0015-effect-attribution-at-read-time.md)

## Docs

- **Use it:** [getting started](docs/getting-started.md) · [the web UI, page by page](docs/ui.md) ·
  [install, upgrade and troubleshooting](docs/install.md) · [Claude Code](docs/clients/claude-code.md) and
  [its hooks](docs/clients/claude-code-hooks.md)
- **Look it up:** [API, JSON formats and read commands](docs/reference.md) · [the store](docs/capture.md) ·
  [metrics and health](docs/observability.md) · [changelog](CHANGELOG.md)
- **Work on it:** [architecture](docs/architecture.md) · [decisions](docs/decisions/) ·
  [UI design rules](docs/ui-design.md) · [plan](PLAN.md) · [roadmap](docs/roadmap.md) ·
  [how work is done here](AGENTS.md) · [release checklist](docs/release-checklist.md).
  Run `make setup` once, and `make verify` before you push.

## License

[MIT](LICENSE). The Geist font in the web UI is under the [SIL Open Font License](docs/licenses/geist-OFL.txt).
