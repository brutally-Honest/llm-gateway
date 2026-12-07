# 053: the install look, through `cat install.sh | sh`

Covers spec 053 section F (AC31-AC39) and #16. The goldens pin the plain bytes; these checks
look at the real terminal: the box, colours and spinner, `/dev/tty` prompts under a pipe, and
the plain form under a pipe and `NO_COLOR`.

Status: **run 2026-12-07** (2026-12-06 and 2026-12-07, in the container of 053-container.md,
Claude Code stub). Findings F1-F8 are fixed on this branch; 053-recheck.md re-runs them.

Setup: `053-container.md` steps 1-6 (image, `make dist VERSION=v0.9.9-test`, the signed
release, the container, a gw shell, and the release server on 127.0.0.1:8765). Commands below
run inside the container as gw unless they say "host". Reset with step 7 when a check says so.

## 1. A fresh install through the pipe, on a terminal

Reset, then:

```sh
cat ~/install.sh | LLM_GATEWAY_BASE_URL=http://127.0.0.1:8765 sh
```

Answer `y` at `Proceed? [Y/n]`.

Expected:
- The version is `0.9.9-test`, with no leading `v`, in the banner, step 3 and the Installed
  box (if the banner line says `llm-gateway installer · latest release` because no version is
  passed, that is fine).
- The banner `llm-gateway installer · latest release` in a thin box, then
  `Release URL: http://127.0.0.1:8765 (LLM_GATEWAY_BASE_URL)`.
- Four steps, each with a spinner while it runs, then a green ✓:
  `[1/4] Checking tools (curl, tar, sha256sum, ssh-keygen)`,
  `[2/4] Verifying release signature (llm-gateway-release)`,
  `[3/4] Downloading 0.9.9-test (linux/amd64, … MB)`, `[4/4] Verifying checksum (sha256)`.
- No second banner from gateway install.
- Under Preflight, bwrap and socat give only their own cause if missing, and the consequence is
  said once. With bubblewrap and socat installed they are ✓ now; only the AppArmor row may be
  –, on an Ubuntu host kernel, with `→ the restriction stops bwrap until it has a profile`,
  followed once by `→ Until bwrap, socat and AppArmor (bwrap) all pass, Claude Code runs Bash
  unsandboxed: its traffic that ignores HTTPS_PROXY is not seen.`
- Bold headings; ✓ green, – yellow; the lines under a row are dim; the `log:` command is not.
- The Plan's shell row reads `~/.zshrc: adds the claude function (15 lines)` with
  `see the lines: gateway install --dry-run` under it, and no diff.
- `Proceed?` waits for your answer although stdin is the pipe (it reads `/dev/tty`).
- A spinner, then `✓ Gateway answers on 127.0.0.1:7197`.
- The last section is a box titled `Installed` with `Version 0.9.9-test`, the UI address and
  `Open a new terminal, then run claude.`; no command is inside the box.
- Compare the words with the host's `internal/install/testdata/install-fresh.txt` (the paths,
  versions and Notes differ).

Seen: 2026-12-07, pass: the box, the four steps in the new order, one banner, `Proceed?` read
/dev/tty under the pipe, the one-line shell row, `Gateway answers`, the Installed box. Found F1
(`--yes` still asks the dependency offers: `Run it now? [y/N]` for bwrap and socat), F2 (the
version is `0.9.9-test` in step 3 but `v0.9.9-test` in the banner and the Installed box) and F3
(`no sandbox` is said in the bwrap, socat and AppArmor rows).

## 2. The same words without colour

```sh
cat ~/install.sh | LLM_GATEWAY_BASE_URL=http://127.0.0.1:8765 sh -s -- --dry-run | cat > /tmp/plain.txt; grep -c "$(printf '\033')" /tmp/plain.txt; LC_ALL=C.UTF-8 grep -c '[┌│└]' /tmp/plain.txt; head -8 /tmp/plain.txt
```

```sh
cat ~/install.sh | NO_COLOR=1 LLM_GATEWAY_BASE_URL=http://127.0.0.1:8765 sh -s -- --dry-run
```

Expected: the first command prints `0`, `0`, then the banner and the four steps as plain lines
(`✓ [1/4] …`). The second, on the terminal, shows no colour, no box and no spinner, and the same
words.

Seen: 2026-12-07, pass: 0 escape codes; the box-character count of 18 was a false positive from
grep in a C locale (it counted ✓ – → ·); plain banner and steps.

## 3. No terminal at all

```sh
setsid -w sh -c 'cat ~/install.sh | LLM_GATEWAY_BASE_URL=http://127.0.0.1:8765 sh' </dev/null; echo "exit $?"
```

Expected: the steps run, then gateway install stops before Preflight with `No terminal to
answer questions on: run again with --yes to install without questions, or with --check or
--dry-run to look first.` and `exit 1`. Nothing is written:
`ls ~/.config/llm-gateway 2>&1` says no such file (after a reset).

Seen: 2026-12-07, pass: no terminal stops before Preflight with the --yes message, exit 1,
nothing written.

## 4. A no-change reinstall

After check 1 (installed and running):

```sh
systemctl --user show -p MainPID --value llm-gateway.service; ~/.local/bin/gateway install --yes; systemctl --user show -p MainPID --value llm-gateway.service
```

Expected (#15, #16, #17):
- Ports: `7195, 7197, 7198, 7199 on 127.0.0.1: held by the running gateway (pid N), reused`,
  where N is the first MainPID printed.
- Every Plan row is `keep`, the binary row included; under the service row
  `running; nothing it reads changed, so it is not restarted`; no `run` row.
- The box reads `Version 0.9.9-test (unchanged)`, with no `Open a new terminal`.
- Both MainPID lines print the same number: the service was not restarted.

Seen: 2026-12-07, pass: pid 247 credited, every row keep, not restarted, MainPID unchanged,
`(unchanged)`.

## 5. An upgrade

```sh
~/gateway install --yes; systemctl --user show -p MainPID --value llm-gateway.service
```

`~/gateway` is `make build`'s binary, whose version is `git describe`'s, not `0.9.9-test`.

Expected: the Plan copies the binary and runs only `systemctl --user restart
llm-gateway.service`; the box reads `Version <git describe> (was 0.9.9-test)`; MainPID is new.

Seen: 2026-12-07, pass: only the restart ran, `6a5c274 (was v0.9.9-test)`, a new MainPID.

## 6. A release whose signature does not verify

```sh
rm -rf ~/dist-bad && cp -r ~/dist ~/dist-bad && printf '\n' >> ~/dist-bad/SHA256SUMS
(cd ~/dist-bad && python3 -m http.server 8766 --bind 127.0.0.1 2>~/dist-bad.log) & sleep 1
cat ~/install.sh | LLM_GATEWAY_BASE_URL=http://127.0.0.1:8766 sh; echo "exit $?"; kill %1; grep -c tar.gz ~/dist-bad.log
```

Expected: `✓ [1/4]`, then a red `✗ [2/4] Verifying release signature`, then
`install.sh: the signature on SHA256SUMS does not verify against the release key; nothing was
downloaded or installed`, `exit 1`, and `0`: the archive was never requested.

Seen: 2026-12-07, pass: ✗ at step 2, exit 1, the archive never requested.
