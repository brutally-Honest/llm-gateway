# 076: a session in the Claude app's Code tab

One check for the human, one paste block on each machine, before the merge. It runs
[076-check.py](076-check.py).

**Proves:** a real session in the Code tab is recorded with its hooks, answers, tokens, cost,
requests and subagent, and no call twice.

Linux:

```sh
cd ~/Desktop/Projects/Llm-Gateway && git switch feat/076-code-tab && python3 docs/manual-checks/076-check.py
```

macOS, in a clone of its own, which a later run uses again:

```sh
[ -d ~/llmgw-076-check/.git ] || git clone https://github.com/brutally-Honest/llm-gateway.git ~/llmgw-076-check; cd ~/llmgw-076-check && git fetch origin feat/076-code-tab && git switch --detach FETCH_HEAD && python3 docs/manual-checks/076-check.py
```

About four minutes. The script:

- builds this checkout into a temporary folder and starts it there, with its own store and free ports;
- makes the folder `~/code-tab-check`, whose own settings hand that folder's hooks to this gateway. What
  an earlier run left there is used again; a folder with anything else in it is left alone, and the
  next free name (`~/code-tab-check-2`) is used;
- prints one prompt to send in the app and waits until the session is quiet: every subagent and every
  turn has ended, a turn started by a notification too, and no session file has grown for 10 seconds
  (30 when a notification was queued last). Then it compares, for up to 30 seconds more;
- prints one line per check, `PASS` or the number that failed, and the row for the table in
  [claude-desktop.md](../clients/claude-desktop.md);
- prints the page's address, so you can look at the session;
- stops its gateway and removes what it made when you press Enter.

When a line fails, it also prints a diagnosis to paste: the hook events with their times and field
names, whether each named file is there and has the event's text, where the subagent's file is, and the
gateway's warnings. It has no prompt, answer, path, account or user name. The store and the log are
then kept; the script prints where, and the command that removes them. They do hold the session.

It needs `go` and `python3`. It reads the session file of that one session, and touches neither the
installed gateway nor `~/.claude/settings.json`.
