---
status: accepted
date: 2026-12-05
---

# 0025 — Install writes the service's capture folder into the config

## Context
Install used to leave an existing `config.yaml` untouched. When `capture.dir` was unset,
the gateway and the CLI each resolved the data folder from their own environment. The
service doesn't read `~/.zshrc`, so a shell `XDG_DATA_HOME` made `uninstall --purge`
delete a folder the service never used, and leave the real captures (spec 052, #3, I2).

## Decision
When `capture.dir` is unset, install writes the folder the service will use into
`config.yaml`, resolved from the service manager's environment (systemd
`show-environment`, launchd `getenv`), else `$HOME/.local/share/llm-gateway`, never from
the shell. A store already at that path wins. A `capture.dir` the user set is never
changed. The edit is a text edit that keeps comments and order, checked by reloading the
result; when the file's form can't be edited safely, install leaves it and prints the line
to add. Purge deletes the folder the config names and prints it first.

## Alternatives
- **Purge asks the service where it stores.** Correct only while the service runs, and
  it needs a new route; a stopped service would leave purge guessing again.
- **Resolve the same way in both places without writing.** The two environments differ by
  nature; any rule that reads the environment twice can disagree.
- **Re-encode the YAML.** Simpler code, but it drops the user's comments and order.

## Consequences
- The starter config's promise "install never overwrites it" now has one exception, said
  in the file's header and in docs/install.md.
- Every later reader (purge, doctor, the gateway) agrees on one folder.
- Cost of reversing: stop writing the key; configs that already carry it keep working.
