# 070: agents, files and tools

Two checks for the human, one paste block each. Both run
[070-check.py](070-check.py), which starts one short real Claude session with one subagent
(`claude -p`, the haiku model, one `echo two`), reads it back with `gateway sessions`,
`gateway agents` and `gateway tools`, and prints one line per check and then `PASS` or `FAIL`.
Neither block needs a file edit.

## Check 1: Linux, before the merge

**Proves:** a real Claude Code session with a real subagent is captured and split correctly by
this branch's build.

```sh
cd ~/Desktop/Projects/Llm-Gateway && git switch feat/070-agents-files-tools && python3 docs/manual-checks/070-check.py linux
```

About one minute, then up to three more to look at the page. The script:

- builds this checkout into `~/.cache/llmgw-070/check`;
- starts that build on the store copy in `~/.cache/llmgw-070/store`, on ports 17397 and 17399,
  and stops before anything else if the copy is missing or a port is in use;
- runs the real `claude` program, not your shell's `claude` function, with settings of its own,
  so nothing of this session reaches the installed gateway;
- prints the page's address and 3 things to look at;
- stops its own gateway when you press Enter, or after 3 minutes.

It never reads or changes the installed gateway, its config, its service or its store.

## Check 2: Mac, after the merge

**Proves:** on a real Mac the upgrade keeps the store, launchd runs the new build, and a real
Claude Code session shows its subagent, the hint setting and a tool time from a real hook.

Close every running `claude` first: the gateway stops for the backup.

```sh
cd ~/Desktop/Workshop/Llm-Gateway && git switch main && git pull --ff-only && python3 docs/manual-checks/070-check.py mac
```

About two minutes with a store of a few hundred MB. The script:

- builds main, before it touches anything;
- backs the store up as [capture.md](../capture.md#7-back-up-the-store) says: stops the service,
  waits until it has really exited, copies the folder and checks the copy. If the copy is not
  `ok`, it starts the old gateway again, installs nothing and stops;
- runs `gateway install --yes` of the new build, then `gateway doctor`;
- runs the session through the `claude` function of a new zsh, as you would;
- prints the page's address and 3 things to look at.

The backup stays in your home folder (`llm-gateway-backup-` and the time), and the throwaway
project in `~/llmgw-070-throwaway`. Delete both when you no longer need them.

**What it covers of [macos-v1.md](macos-v1.md).** These parts changed here, and the macOS job in
CI cannot test them, because it has no login session, no launchd service and no Claude account:

- step 4 "launchd" and step 5 "doctor": launchd runs the installed gateway, and doctor is green;
- step 8 "Install again": a new build over an older install, here with the store's upgrade;
- step 6 "Session" and "Tool calls": a real session through the `claude` function, now with its
  subagent and a tool time;
- the settings file that `claude` loads, which now asks for the hint headers.
