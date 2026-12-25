# 065: network per session, on a Mac

Checks on a real Mac that several `claude` sessions at once each show their own network
connections. You run it yourself: it installs this version over your gateway, and it makes a few
short real calls with your login. About 20 minutes. Your captured data and your config are kept.

No command here uses a shell variable, so each can be pasted as it is. Everything the check
makes is in `/tmp/llmgw-065`, except step 9, which says what it moves. Run every `claude`
command from that folder: it has no settings of its own, so nothing of a project's mixes in.

**If you stopped at step 5 on 2026-12-25** (both sessions sandboxed, `SessionEnd hook … HTTP
403`): run `git pull` in the checkout, then redo steps **4 and 5** and go on with **6 to 11**.
Steps 1 to 3 stay done, except step 1 if your Mac restarted since: that empties `/tmp`.

You need `node` 22.21 or later (or 24 or later) and `git`, and a clean checkout of this branch
(or of main, once it is merged). Commands marked **repo** run in that checkout.

## 1. Prepare two sets of hosts

Each session asks hosts of its own, so the page shows whose connection it is.

```sh
mkdir -p /tmp/llmgw-065
cat > /tmp/llmgw-065/a.sh <<'EOF'
curl -s -m 10 -o /dev/null -w 'curl %{http_code}\n' https://example.com
node -e "fetch('https://www.iana.org').then(r => console.log('node', r.status), e => console.log('node failed', e.cause && e.cause.code))"
git ls-remote https://github.com/octocat/Hello-World HEAD
curl -s -m 10 -o /dev/null -w 'socks %{http_code}\n' --socks5-hostname 127.0.0.1:7195 https://www.example.com
sleep 25
EOF
cat > /tmp/llmgw-065/b.sh <<'EOF'
curl -s -m 10 -o /dev/null -w 'curl %{http_code}\n' https://example.org
node -e "fetch('https://nodejs.org').then(r => console.log('node', r.status), e => console.log('node failed', e.cause && e.cause.code))"
git ls-remote https://gitlab.com/gitlab-org/gitlab-test.git HEAD
curl -s -m 10 -o /dev/null -w 'socks %{http_code}\n' --socks5-hostname 127.0.0.1:7195 https://www.example.org
sleep 25
EOF
```

If you moved the SOCKS port in your config, change 7195 in both files.

## 2. Keep an old function

Open a terminal, call it **Old**, and run this in it. Leave it open: it keeps the function of
your current install in memory.

```sh
typeset -f claude | grep -c launch-settings
```

- [ ] It prints `0`.

## 3. Doctor names the old function (**repo**)

```sh
make build
./bin/gateway doctor
```

- [ ] **Launch tags** is a warning: the function does not tag launches, run `gateway install`.

## 4. Install (**repo**)

```sh
make build
./bin/gateway install --dry-run
./bin/gateway install
```

- [ ] The dry run shows what changes: in the settings file, `127.0.0.1:7197` under
      `allowedDomains`; and the first time the new `claude` function, with `launch-settings` in
      it. Nothing else you did not expect.
- [ ] Install finishes and the gateway answers.

Open two new terminals, **A** and **B**. In both:

```sh
cd /tmp/llmgw-065
```

In A:

```sh
typeset -f claude | grep -c launch-settings
~/.local/bin/gateway doctor
```

- [ ] The first prints `2`. In doctor, **Launch tags** passes, and so does everything that passed
      before. **Sandbox setting** may warn; the next step is about that.

## 5. Sandbox off, two sessions at once

Open `~/.config/llm-gateway/config.yaml` and set `sandbox: false` under `effects`, `network`
(add the keys if they are not there). Then, in A:

```sh
~/.local/bin/gateway install --yes
~/.local/bin/gateway doctor
grep -n -A 8 '"sandbox"' ~/.claude/settings.json
```

The last command shows the sandbox setting of your own. Claude Code adds it to the gateway's, so
`"enabled": true` there keeps the sandbox on whatever the gateway's config says. If it prints
nothing, or `"enabled": false`, go on at "Both sandboxes are off". If it shows `"enabled": true`:

- [ ] Install printed a warning that the sandbox is on in `~/.claude/settings.json`, and doctor
      says the same under **Sandbox setting**.

While it is still on, in A:

```sh
claude -p "say hi"
```

- [ ] It answers, with no line `SessionEnd hook … failed`.

Then turn it off: open `~/.claude/settings.json` and change `"enabled": true` under `"sandbox"`
to `"enabled": false`. Leave the rest as it is. Step 6 says when to change it back.

**Both sandboxes are off.** In A:

```sh
~/.local/bin/gateway doctor
```

- [ ] **Sandbox setting** passes. If it still warns, it names the file that turns the sandbox on.

Now start both within a few seconds. In A:

```sh
claude -p "Run this with Bash and tell me what it printed: sh /tmp/llmgw-065/a.sh" --allowedTools Bash
```

In B:

```sh
claude -p "Run this with Bash and tell me what it printed: sh /tmp/llmgw-065/b.sh" --allowedTools Bash
```

While both run, in a third terminal:

```sh
ls -l ~/.local/state/llm-gateway/launches
```

- [ ] Two files, each `-rw-------`.
- [ ] Both sessions report `curl 200`, `node 200` and a commit id from git, and no line
      `SessionEnd hook … failed`.

When both are done, run the same `ls` again and open <http://127.0.0.1:7199>.

- [ ] The folder is empty.
- [ ] A's session, **Sites**: `example.com` (curl), `www.iana.org` (Node), `github.com` (git), and
      none of B's hosts.
- [ ] B's session, **Sites**: `example.org`, `nodejs.org`, `gitlab.com`, and none of A's.
- [ ] **Unassigned connections** on the Sessions page: `www.example.com` and `www.example.org`.
      SOCKS carries no tag, so with two sessions these stay unassigned.

## 6. The old function

In **Old** and in B, again within a few seconds. In Old, first `cd /tmp/llmgw-065`, then:

```sh
claude -p "Run this with Bash and tell me what it printed: sh /tmp/llmgw-065/a.sh" --allowedTools Bash
```

In B:

```sh
claude -p "Run this with Bash and tell me what it printed: sh /tmp/llmgw-065/b.sh" --allowedTools Bash
```

If you closed Old, its function is gone. This does what it did, in any terminal:

```sh
command claude --settings ~/.config/llm-gateway/claude-settings.json -p "Run this with Bash and tell me what it printed: sh /tmp/llmgw-065/a.sh" --allowedTools Bash
```

- [ ] Both answer. Nothing about tags is printed in Old.
- [ ] B's new session has its own sites. Old's hosts are under **Unassigned connections**, as in
      earlier versions.

Now, with no other `claude` session running, run the Old command alone.

- [ ] Its hosts, SOCKS included, are on its own session page: with one active session the old
      rule finds it.

**Your own sandbox back on:** if you changed `~/.claude/settings.json` in step 5, change
`"enabled"` back to `true` now.

## 7. Sandbox on, two sessions at once

Set `sandbox: true` in the config, run `~/.local/bin/gateway install --yes`, and repeat the two
commands of step 5.

- [ ] Both sessions answer, with `curl 200` and `node 200` in what they printed, and no line
      `SessionEnd hook … failed`.
- [ ] Doctor's **Sandbox setting** passes, with your own sandbox on as well.
- [ ] Neither page shows the other's hosts.
- [ ] **Write down** where `example.com`, `www.iana.org` and `github.com` are: on A's page, or
      under Unassigned. This could not be tested on the build machine. Unassigned is what the
      docs say; on A's page would be better, and the docs then need a change.

If your own sandbox is on, leave `sandbox: true`: with `false`, commands' network traffic is
blocked or not seen, and doctor says so. Else set it back to what it was and run
`~/.local/bin/gateway install --yes` once more.

## 8. Suspend, resume, close

In A, start `claude` (it may ask whether you trust the folder: yes), type `say hi`, and wait
for the answer. Press **Ctrl-Z**, run the `ls` of
step 5, then `fg`.

- [ ] The file is still there while `claude` is suspended, and `claude` goes on after `fg`.

Now close terminal A's window while `claude` runs. In B, run `claude -p "say hi"`, then `ls`.

- [ ] The folder is empty: B's start removed the file A left behind.

## 9. When the file cannot be written

This moves the launches folder away and puts a file in its place.

```sh
mv ~/.local/state/llm-gateway/launches ~/.local/state/llm-gateway/launches-065
touch ~/.local/state/llm-gateway/launches
claude -p "say hi"
~/.local/bin/gateway doctor
```

- [ ] `claude` prints one line, `llm-gateway: this launch is not tagged (…); run gateway doctor`,
      and answers. The session is on the Sessions page.
- [ ] Doctor warns under **Launch tags** and says why.

Put it back:

```sh
rm ~/.local/state/llm-gateway/launches
mv ~/.local/state/llm-gateway/launches-065 ~/.local/state/llm-gateway/launches
```

## 10. Nothing in the log

```sh
grep -c -E 'launch-[0-9a-f]{16}' ~/Library/Logs/llm-gateway/gateway.log
```

- [ ] It prints `0`.

## 11. bash

macOS has bash 3.2. If you use zsh only, this is still worth one try, with the function pasted in:

```sh
sed -n '/^claude() {/,/^}/p' ~/.zshrc > /tmp/llmgw-065/function.sh
/bin/bash --norc -i
```

In that bash:

```sh
. /tmp/llmgw-065/function.sh
claude -p "say hi"
exit
```

- [ ] It answers without a line about tags, and the launches folder is empty afterwards.

## Which parts of the full Mac check apply

This changes install, uninstall, doctor and network effects, so these parts of
[macos-v1.md](macos-v1.md) apply again:

- step 3: `--check` and `--dry-run`;
- steps 4 and 5: install and doctor (steps 3 and 4 above cover them);
- step 6, the rows "Network effects" and "Unassigned" (steps 5 to 7 above);
- step 7: the sandbox rows, V1 and V3 (step 7 above);
- step 8: "Install again", "Uninstall from plain session" and "doctor after uninstall". Uninstall
  must also remove `~/.local/state/llm-gateway/launches`.

These do not: the release archives, `shasum`, Gatekeeper and the launchd setup (steps 2 and 4),
cost, file changes and tool calls (step 6), `kickstart` and `kill -9` (step 8), and the
Prometheus, Grafana and Jaeger stack (step 9). `install.sh` is unchanged.

## If something looks wrong

Note the step and what you saw, then stop there. The gateway works without the tag: at worst,
connections are unassigned as before.

## Cleanup

```sh
rm -r /tmp/llmgw-065
```
