# 073: the new pages

Two checks for the human, one paste block each. Both use [073-check.py](073-check.py), print the
page's address and the same 6 things to look at. Neither block needs a file edit.

## Check 1: Linux, before the merge

**Proves:** the new pages work with your own data, before anything is installed.

```sh
cd ~/Desktop/Projects/Llm-Gateway && git switch feat/073-ui-polish && python3 docs/manual-checks/073-check.py linux
```

About five minutes, all of it looking. The script:

- serves the pages of this checkout on a free port of 127.0.0.1, and passes their reads on to the
  installed gateway at 127.0.0.1:7199, live updates included. No copy of the store is made;
- refuses every request that is not a read, so the pages cannot delete anything: **Delete** in a
  cleanup's dialog says so;
- uses made-up sessions instead when the installed gateway is stopped or too old, and says so in
  one line. It builds a throwaway gateway in `~/.cache/llmgw-073-demo` for that, and removes it at
  the end (this needs `go` and `node`, and about a minute);
- stops when you press Enter.

It never changes the installed gateway, its config, its service or its store.

## Check 2: Mac, after the merge

**Replaced by check 2 of [074](074-docs-and-fixes.md)**, which covers both pull requests: do that one.

**Proves:** the merged build installs over the one that runs there, and its pages work.

```sh
cd ~/Desktop/Workshop/Llm-Gateway && python3 docs/manual-checks/073-check.py mac
```

About two minutes, then the same 6 things. The script switches to main, pulls it, builds it, runs
`gateway install --yes` and `gateway doctor`, and prints the address. The store's schema does not
change in 073, so no backup is needed if 1.2.0 already runs there. If an older version runs there,
do the Mac check of [070](070-agents-files-tools.md) first: it makes the backup.
