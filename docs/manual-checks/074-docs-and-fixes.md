# 074: the fixes, the README and the docs

Two checks for the human, one paste block each. Both use [074-check.py](074-check.py). Neither block
needs a file edit.

## Check 1: Linux, before the merge

**Proves:** the fixes work, and gives the numbers of your own store that the next plan needs.

```sh
cd ~/Desktop/Projects/Llm-Gateway && git switch fix/074-docs-and-fixes && python3 docs/manual-checks/074-check.py linux
```

About five minutes, most of it reading the README. The script:

- sends only GET requests to the installed gateway at 127.0.0.1:7199, and changes nothing there. It
  prints how long the totals of today, 7 days and 30 days take, and for the last 30 days how many
  "Needs a look" items of each kind there are, in how many sessions. Please send these lines back;
- says so when the installed gateway is too old to answer one of these, and goes on;
- builds a throwaway gateway with made-up sessions in `~/.cache/llmgw-074-demo` (this needs `go` and
  `node`, and about a minute) and prints its address with 4 things to look at;
- prints the path of the README to read;
- stops when you press Enter, and removes that folder.

## Check 2: Mac, after the merge

**Proves:** the merged build installs over the one that runs there, and its pages work. It is the
only Mac check for 073 and 074.

```sh
cd ~/Desktop/Workshop/Llm-Gateway && git switch main && git pull --ff-only && python3 docs/manual-checks/074-check.py mac
```

About two minutes, then 6 things to look at. The script pulls main, builds it, runs
`gateway install --yes` and `gateway doctor`, times the same three ranges and prints the address. The
store's schema does not change in 073 or 074, so no backup is needed if 1.2.0 already runs there. If
an older version runs there, do the Mac check of [070](070-agents-files-tools.md) first: it makes the
backup.
