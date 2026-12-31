# 076: a session in the Claude app's Code tab

One check for the human, one paste block on each machine, before the merge. It runs
[076-check.py](076-check.py).

**Proves:** a real session in the Code tab is recorded with its hooks, answers, tokens, cost,
requests and subagent, and no call twice.

Linux:

```sh
cd ~/Desktop/Projects/Llm-Gateway && git switch feat/076-code-tab && python3 docs/manual-checks/076-check.py
```

macOS, in a new clone of its own:

```sh
git clone --branch feat/076-code-tab https://github.com/brutally-Honest/llm-gateway.git ~/llmgw-076-check && cd ~/llmgw-076-check && python3 docs/manual-checks/076-check.py
```

About three minutes. The script:

- builds this checkout into a temporary folder and starts it there, with its own store and free ports;
- makes the folder `~/code-tab-check`, whose own settings hand that folder's hooks to this gateway. It
  stops if a folder with that name is there already and is not its own;
- prints one prompt to send in the app, waits for the session, then prints one line per check,
  `PASS` or the number that failed, and the row for the table in
  [claude-desktop.md](../clients/claude-desktop.md);
- prints the page's address, so you can look at the session;
- stops its gateway and removes what it made when you press Enter.

It needs `go` and `python3`. It reads the session file of that one session, and touches neither the
installed gateway nor `~/.claude/settings.json`.
