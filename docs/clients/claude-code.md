# Claude Code

Claude Code speaks the Anthropic Messages protocol. The gateway serves it under the
`/anthropic` prefix and forwards every request to `api.anthropic.com` (or the
configured `upstreams.anthropic.base_url`) as sent.

## 1. Setup

Start the gateway (`make run`, or the native install in
[docs/install.md](../install.md)). It listens on `127.0.0.1:7197`.

Then point Claude Code at it in the shell you start `claude` from:

```sh
export ANTHROPIC_BASE_URL=http://127.0.0.1:7197/anthropic
```

Keep the `/anthropic` path: Claude Code keeps the prefix on every request, and the
gateway strips it before forwarding.

Both auth modes work. The gateway forwards the credential untouched and never stores
it.

- **API-key mode.** Set the key as usual, then start Claude Code:

  ```sh
  export ANTHROPIC_API_KEY=<your key>
  claude
  ```

  Messages requests are logged with `auth: api_key`.

- **Subscription mode (claude.ai login).** Make sure no API key is set, start Claude
  Code and log in once with `/login`:

  ```sh
  unset ANTHROPIC_API_KEY
  claude        # then run /login with your claude.ai account
  ```

  Messages requests are logged with `auth: bearer`.

To go direct again, unset `ANTHROPIC_BASE_URL` (or run
`env -u ANTHROPIC_BASE_URL claude`).

### Gateway key for rate limits

With `ratelimit.enabled: true` in the gateway config, every model call must carry a
gateway key. The key names this client in the config's `ratelimit.keys` block. Claude
Code sends it as a custom header, set with `ANTHROPIC_CUSTOM_HEADERS` in the same shell
as `ANTHROPIC_BASE_URL`:

```sh
export ANTHROPIC_CUSTOM_HEADERS="x-gateway-key: <name>"
```

`<name>` is the key from `ratelimit.keys` (for example `alice`). It is matched exactly as
sent. Claude Code sends this header on every `/v1/messages` call, including subagent and
side calls, so each one counts against the same key. The header is an identity label, not a
secret; the gateway strips it before forwarding and never stores it. A request without a
known key gets a 403 when limiting is on, and a call over a limit gets a 429 with
`retry-after`, which Claude Code backs off and retries.

### More than one account

Claude Code keeps one config folder per account: `~/.claude`, or the folder that
`CLAUDE_CONFIG_DIR` names. The gateway labels each session with that folder. It reads it from
the transcript path (`<config folder>/projects/…`) that Claude Code sends with its hook
events, so [harness hooks](#5-harness-hooks) must be on. `gateway install` turns them on in
the gateway's own settings file. If you added the hooks by hand, add them to each account's
`settings.json`.

To show a name instead of the folder, set it in the gateway's config file and restart. There
is no environment variable for it.

```yaml
ui:
  accounts:
    ~/.claude: work
    ~/.claude-personal: personal
```

A folder is absolute or starts with `~/`. A name is at most 40 characters and not "unknown".
A new name applies to old sessions too. Two folders with the same name count as one account.

The gateway also keeps an **org** label for a session, such as `org 3fa2c1`. It stands for the organisation
Anthropic billed, taken from the response's `Anthropic-Organization-Id` header. It is six
digits of a hash of that id, so it never shows the id or a part of it. The same organisation
always gets the same label. A session billed to two organisations has both. You see the label
when you hover the client or the account on the session page. (The header
itself is still stored and shown with the call's other headers, as sent.)

The account is "unknown" when the gateway has no hook event that names a folder for the
session: hooks are off, or none arrived. The org label is still there.

## 2. Known limits

Some Claude Code traffic never reaches the gateway, by design of the client, not as a
gateway bug. The list lives in one place:
[PLAN.md §3, "Known client limits"](../../PLAN.md#3-client-support) (the Claude Code
entry).

## 3. Smoke checklist

Run this to check Claude Code through the gateway, once per auth mode.

Setup, once:

- Terminal A: `make run 2>&1 | tee /tmp/llmgw-smoke.log`. The log is JSON lines after
  make's own output, so steps 5 and 6 keep only lines that start with `{`.
- Terminal B, in a scratch directory that holds a few files:
  `export ANTHROPIC_BASE_URL=http://127.0.0.1:7197/anthropic`.

Then, in terminal B, run the same seven steps for each mode:

1. **Set the mode.**
   - API key: `export ANTHROPIC_API_KEY=<your key>`.
   - Subscription: `unset ANTHROPIC_API_KEY`, start `claude`, run `/login` with the
     claude.ai account, then `/exit`.
2. **Tool-call turn.** Run
   `claude -p "Use the Bash tool to run ls and tell me how many entries there are." --allowedTools Bash`.
   It exits `0`, runs the tool and answers correctly.
3. **Streamed turn.** Start `claude`, then ask `Write 200 words about lighthouses.`
   The text appears as it is generated, not in one lump at the end. Then `/exit`.
4. **Direct baseline.** Repeat steps 2 and 3 once with `env -u ANTHROPIC_BASE_URL claude …`
   and check that they behave the same (same success, same streaming).
5. **Session start.**
   `grep '^{' /tmp/llmgw-smoke.log | jq -c 'select(.msg=="request" and .method=="HEAD")'`.
   An interactive session shows one line for `/anthropic/api/hello`, with upstream's
   status and `client: unknown` (`-p` mode may not send it).
6. **Messages lines.**
   `grep '^{' /tmp/llmgw-smoke.log | jq -c 'select(.msg=="request" and (.path|endswith("/v1/messages"))) | {path,status,protocol,client,auth,stream,ttfb_ms}'`.
   Every line shows `protocol: anthropic` and `client: claude-code`; `auth` is
   `api_key` in API-key mode and `bearer` in subscription mode; `stream: true` for
   the streamed turn.
7. **Secrets.** `grep -c "$ANTHROPIC_API_KEY" /tmp/llmgw-smoke.log` (API-key mode) and
   `grep -ci 'sk-ant\|bearer ' /tmp/llmgw-smoke.log` (both modes) print `0`.

What to record, per mode: the gateway sha (`git rev-parse --short HEAD`); one line for
step 2 and one for step 3, each saying what happened and that it matches the direct
run; the output of steps 5 and 6; the counts from step 7. Never paste a key or token.
If a step fails, do not work around it: record it as an open query in the feature's
`research.md`.

## 4. Shutdown

On a stop signal the gateway stops accepting connections at once. Open proxy tunnels
and the web UI's live pages are closed straight away (a tunnel is stored as closed
early; the page reconnects once the gateway is back). In-flight model calls get a
grace period, **10 seconds** by default (`shutdown_timeout`), to finish; a call still
running then is cut, and its capture says the gateway cut it (`gateway_error:
gateway_shutdown`). Claude Code retries a cut call. Captures then finish storing, and the
gateway waits up to 5 seconds for the web UI's background work, which is usually done at
once, so a stop with nothing in flight takes well under a second.

- **`make run`:** the first Ctrl-C starts the stop. A **second Ctrl-C stops the gateway
  at once**, cutting any open streams.

## 5. Harness hooks

Optional: Claude Code can also report its tool calls and permission checks to the gateway,
so the web UI shows which asked-for tools ran. Install, coexistence with project hooks,
removal and the match states are in [claude-code-hooks.md](claude-code-hooks.md).

## 6. Files and network (014)

The gateway can also show what a session did beside its model calls: the files that changed
in its folders, the files Claude's own Read, Grep and Glob tools looked at, and the network
connections it made. Files are checked at **checkpoints** run on each stored hook event (git,
or a folder walk without git), at most two at a time across all sessions, so several sessions
on large folders take turns; connections go through the gateway's **forward proxy** (HTTP
on `127.0.0.1:7198`, SOCKS5 on `127.0.0.1:7195`). Everything is configured under `effects`
in `config.example.yaml`; why it works this way is in
[ADR 0014](../decisions/0014-effect-kind-and-no-root-sensors.md).

`gateway install` ([install.md](../install.md)) does every step of this section for you:
the binary, the config, the settings file, the login service and the `claude` function.
The steps below are the same setup by hand.

This needs the gateway **on the host**, where it can see your project folders and your
programs.

### Build and configure

```sh
make build
install -m 0755 bin/gateway ~/.local/bin/gateway      # any folder on your PATH
mkdir -p ~/.config/llm-gateway
cp config.example.yaml ~/.config/llm-gateway/config.yaml   # edit as needed
```

To pick up new gateway changes later, see [Updating the service](#updating-the-service).

### Save the printed settings file

`gateway hooks print` prints one Claude Code settings document: the hooks, an `env` block
(`ANTHROPIC_BASE_URL`, `HTTPS_PROXY`, `HTTP_PROXY`, `NO_PROXY`, and `NODE_USE_ENV_PROXY=1` so
Node 22.21+ or 24+ uses the proxy too: see [Known limits](../install.md#known-limits), and
`CLAUDE_CODE_GATEWAY_HINT_HEADERS=1`, which makes Claude Code send the headers that label its
subagents and helper calls; `gateway install` sets it too, and `gateway doctor` reports it when
it is missing) and a
`sandbox` block, which turns the sandbox on only with `effects.network.sandbox: true` (see
[The sandbox](#the-sandbox-optional)).
It writes no file; save it as a file of its own, not in `~/.claude/settings.json`:

```sh
gateway hooks print -config ~/.config/llm-gateway/config.yaml \
  > ~/.config/llm-gateway/claude-settings.json
```

Print it again whenever `listen_addr`, a proxy address or `effects.network.sandbox` changes.
With `effects.network.enabled: false` the output is the hooks and their address in the
`sandbox` block.

### The sandbox (optional)

`effects.network.sandbox` is `false` by default. Set it to `true` and reprint the settings
file to turn on Claude Code's Bash sandbox and point it at the proxy ports, so every Bash command's traffic goes through the gateway or not at all: the
sandbox also points git's ssh at the SOCKS port, and a program that ignores the proxy
variables (Node without `NODE_USE_ENV_PROXY` support, see [install.md](../install.md#known-limits), many database clients) fails instead of going
direct. Without it, only programs that honour `HTTPS_PROXY` / `HTTP_PROXY` are seen.

**If you turned the sandbox on yourself**, in your own Claude Code settings, and
`effects.network.sandbox` is `false`, the sandbox filters the network on its own: commands'
connections are blocked or not seen. `gateway doctor` and `gateway install` warn about it
([Sandbox setting](../install.md#check-user-sandbox)). The hooks still arrive. Claude Code sends
them through the sandbox's filter too, so the settings file always allows the gateway's own
address there, with its port (`sandbox.network.allowedDomains: ["127.0.0.1:7197"]`). That entry
does not turn a sandbox on, and Claude Code adds it to the hosts you allow. Up to 1.1.0 it was
missing: with a sandbox of your own on, every hook was refused and `claude -p` ended with
`SessionEnd hook … failed: HTTP 403`.

- **Linux needs both `bubblewrap` and `socat`.** If either is missing, Claude Code quietly
  runs commands without the sandbox: nothing fails, and traffic from programs that ignore
  `HTTPS_PROXY` is not seen.
- **Ubuntu 24.04 and later:** Claude Code's sandbox currently fails every Bash command with
  `apply-seccomp: write /proc/self/setgroups (nested userns is capability-restricted)`. This
  is a known Claude Code bug
  ([anthropics/claude-code#43454](https://github.com/anthropics/claude-code/issues/43454)).
  An untested workaround is adding `"allowAllUnixSockets": true` under `sandbox.network` in
  the saved settings file (`sandbox.network.allowAllUnixSockets`); otherwise leave the
  sandbox off. `gateway install` keeps that key when it rewrites the file: it only
  rewrites the keys it owns.

### Run the gateway as a login service

So it is up whenever you are, and comes back by itself if it dies.

**Linux (systemd, user unit)** — `~/.config/systemd/user/llm-gateway.service`:

```ini
[Unit]
Description=LLM gateway

[Service]
ExecStart=%h/.local/bin/gateway -config %h/.config/llm-gateway/config.yaml -token-file %h/.local/state/llm-gateway/gateway-token
Restart=on-failure
# Room for shutdown_timeout (10s), the tunnel cut and the capture drain; systemd's default is 90s.
TimeoutStopSec=35

[Install]
WantedBy=default.target
```

```sh
systemctl --user daemon-reload
systemctl --user enable --now llm-gateway
journalctl --user -u llm-gateway -f      # its JSON log
```

**macOS (launchd)** — `~/Library/LaunchAgents/dev.llm-gateway.plist`, with your user name in
the paths:

```xml
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>dev.llm-gateway</string>
  <key>ProgramArguments</key>
  <array>
    <string>/Users/you/.local/bin/gateway</string>
    <string>-config</string>
    <string>/Users/you/.config/llm-gateway/config.yaml</string>
    <string>-token-file</string>
    <string>/Users/you/.local/state/llm-gateway/gateway-token</string>
  </array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key>
  <dict>
    <key>SuccessfulExit</key><false/>
  </dict>
  <key>ExitTimeOut</key><integer>35</integer>
  <key>ThrottleInterval</key><integer>1</integer>
  <key>StandardOutPath</key><string>/Users/you/Library/Logs/llm-gateway/gateway.log</string>
  <key>StandardErrorPath</key><string>/Users/you/Library/Logs/llm-gateway/gateway.log</string>
</dict>
</plist>
```

```sh
mkdir -p ~/Library/Logs/llm-gateway
launchctl load -w ~/Library/LaunchAgents/dev.llm-gateway.plist
```

`-token-file` is where the gateway writes its identity token at start. The `claude` shell
function below reads the same file; without it the function always starts plain Claude Code.

### Updating the service

The service keeps running the binary it started with. After you pull new gateway changes,
it runs the old one until you rebuild it, copy it into place and restart the service. Copy
with `install`, not `cp`: `cp` fails with `Text file busy` while the old binary is running.

Run these from the root of your clone of the repo.

**Linux:**

```sh
git switch main && git pull
make build
install -m 0755 bin/gateway ~/.local/bin/gateway
systemctl --user restart llm-gateway
```

**macOS:**

```sh
git switch main && git pull
make build
install -m 0755 bin/gateway ~/.local/bin/gateway
launchctl kickstart -k gui/$(id -u)/dev.llm-gateway
```

### The `claude` shell function

Put this in the startup file of the shell you actually use: `~/.zshrc` for zsh, `~/.bashrc`
for bash (`echo $SHELL` tells you which). In the wrong file it is never defined, `claude`
runs plain Claude Code, and nothing is captured. It loads the gateway settings only when the
real gateway proves who it is, so a stopped gateway, or another program that took its port,
means plain Claude Code, never a broken or a leaking one. The proof is `gateway probe`: it
reads the token file the gateway wrote at start (`-token-file`), sends a fresh random nonce
to `GET /api/identity` and accepts only the matching HMAC-SHA256 answer, within 1 second.
A replayed answer fails because the nonce is new each time, and no route returns the token.
The function calls the installed binary by its path, not `gateway` from PATH:

```sh
claude() {
  local why
  if [ ! -x "$HOME/.local/bin/gateway" ]; then
    why="gateway binary missing"
  elif why=$("$HOME/.local/bin/gateway" probe -url 'http://127.0.0.1:7197' -token-file '/home/you/.local/state/llm-gateway/gateway-token' 2>&1 >/dev/null); then
    (
      file=$(exec "$HOME/.local/bin/gateway" launch-settings -dir '/home/you/.local/state/llm-gateway/launches' -settings "$HOME/.config/llm-gateway/claude-settings.json") ||
        { [ $? -eq 1 ] || echo "llm-gateway: this launch is not tagged; run gateway doctor" >&2; file="$HOME/.config/llm-gateway/claude-settings.json"; }
      exec env claude --settings "$file" "$@"
    )
    local code=$?
    "$HOME/.local/bin/gateway" launch-settings -dir '/home/you/.local/state/llm-gateway/launches' -sweep >/dev/null 2>&1 || :
    return $code
  fi
  echo "llm-gateway: ${why:-identity check failed}, starting plain Claude Code; run gateway doctor" >&2
  command claude "$@"
}
```

The line on stderr says why the run is plain. The reason is what `gateway probe` printed:
`gateway not answering`; `token file refused (missing)`, `(not a regular file)`, `(not owned
by you)`, `(readable by group or others)`, `(wrong size)`, `(its folder is not owned by you)`
or `(its folder is writable by group or others)`; `identity check failed (wrong answer)`,
`(the gateway has no token)`, `(status <code>)`, `(unreadable answer)`. A reason never holds
the token or a path. `gateway doctor` shows the same text in its
[identity check](../install.md#check-identity).

`gateway install` writes one more line before the last `command claude`. It adds the time to
a small record file each time a run misses the gateway:

```sh
  ( umask 077; mkdir -p '/home/you/.local/state/llm-gateway' && date +%s >>'/home/you/.local/state/llm-gateway/uncaptured-runs' ) 2>/dev/null || :
```

If that write fails, nothing is printed and Claude Code still starts. `gateway doctor` and the
sessions page count these lines (see [Check: uncaptured](../install.md#check-uncaptured)). A
function you add by hand can leave the line out; nothing else depends on it.

#### One settings file per launch

So that several sessions at once each show their own network connections, every launch gets a
settings file of its own. `gateway launch-settings` copies the installed one and adds a random
launch id, such as `launch-4acf2f0719fc93e4`, in three places: as the user name in the proxy
URLs, in a header of the gateway's hooks (`X-LLM-Gateway-Launch`), and in git's setting to send
that user name. The hooks tell the gateway which session the launch is in, and each connection
goes to that session. The design is [ADR 0030](../decisions/0030-launch-tags.md).

- **Where.** `~/.local/state/llm-gateway/launches` (mode 0700), one file of mode 0600 per
  running launch, named after its process. It is deleted when `claude` ends. If the terminal was
  closed or `claude` was killed or suspended meanwhile, the next launch or the next start of the
  gateway deletes it.
- **When it cannot be written.** `claude` starts with the installed settings file, as in earlier
  versions, and one line on stderr says why. `gateway doctor` shows it too
  ([Check: launches](../install.md#check-launches)).
- **Privacy.** The id is no secret and gives no access. The gateway never logs, stores or
  forwards it; it keeps only the session it leads to. A command that prints its environment, such
  as `env`, does show it in that session's captured output.
- **An older function**, or one you wrote by hand, keeps working without a tag. Run `gateway
  install` and open a new terminal to get the new one.

Change the address if `listen_addr` is not the default. Claude Code started from an IDE
extension or the Claude app does not run this function, so those sessions are not captured.

### Remove the old setup

The settings file now carries everything the shell exports and user-scope hooks used to:

- Remove `export ANTHROPIC_BASE_URL=…` (and any `HTTPS_PROXY` you set for the gateway) from
  your shell profile.
- Remove the gateway's hooks from `~/.claude/settings.json`: every entry whose `url` is
  `http://127.0.0.1:7197/_gateway/hooks/claude-code`. Leave your own hooks as they are.
  Keeping both would send every event twice.

### What is and is not seen

- Files: the result at each checkpoint, not every write; the session's starting folder, the
  `additionalDirectories` of Claude Code's settings, folders learned from Claude's write and
  read paths, and `effects.files.extra_dirs`. Never `/tmp`, the home folder or `/`.
- Big folders without git: a folder walk is limited by `effects.files.max_files` (10000
  files) and `effects.files.scan_budget` (2s). Past either, the folder is "too big to watch"
  for that session: its file changes are not recorded, it is not scanned again, and the
  Files tab and `gateway doctor` say so. Git folders are not limited. The first snapshot of
  a folder is saved `effects.files.batch_size` rows (2000) to a transaction so capture
  writes are never held up behind it. The mark is kept in memory, so a restart starts over.
- Reads: Claude's own Read, Grep and Glob only, not `cat` or scripts.
- Network: traffic through the gateway's proxy only. HTTPS shows host, port, bytes, timing
  and outcome; it is never decrypted. With the sandbox on, all Bash commands; MCP servers
  only if they use the proxy setting.
- A connection of a tagged launch is linked to that launch's session. One without a tag is
  linked only when exactly one session is active; else it is not tied to a session: see the
  line under the sessions list. The rule, and what carries no tag, is in
  [what-gets-recorded.md](../what-gets-recorded.md#several-sessions-at-once).
- Copies of changed text files, `.env` included, are stored as-is (ADR 0005).

The full list of accepted limits is in `specs/014-file-and-network-effects/research.md`.
