# Release checklist

The steps for a release, in order, written for v1.3.0, which upgrades v1.2.0. For a later release,
replace `1.3.0` everywhere (in the `awk` line of step 7 it is `1\.3\.0`), and `1.2.0` with the
release before it. Do not go on while a step is red. Every command runs from
the repository root unless the step says otherwise.

Who runs what: steps marked **(by hand)** are yours alone, because they use the release
key, create the tag or publish the release. Everything else can be run by anyone, an agent
included, and changes nothing outside the machine it runs on.

## 1. CI is green on main

```sh
git switch main && git pull --ff-only
gh run list --workflow verify.yml --commit "$(git rev-parse HEAD)"
```

- [ ] Both `verify` jobs (`ubuntu-latest` and `macos-latest`) passed on that commit, in a run
      on main, not only the PR's run.

A merge to main starts no run, so unless the nightly run tested this very commit, start a full
run on main and wait for it:

```sh
gh workflow run verify.yml --ref main
```

### Which jobs CI runs

A PR runs only what its changed files need (specs 054, 067). A merge to main runs nothing. The
`changes` job reads the diff, using
`.github/scripts/ci-jobs.sh` and `ci-changes.sh`:

| The change | Linux verify | macOS verify |
|---|---|---|
| Only docs: `*.md`, `docs/`, `specs/` | skipped | skipped |
| Anything else | runs | skipped |
| `*.go`, `go.mod`, `go.sum`, `install.sh`, `Makefile`, any `testdata/`, `.github/` | runs | runs |

Docs that a test reads count as code: `docs/install.md` and every file under a `testdata`
directory. A doc file that a new test starts reading belongs in that script's list. A
skipped job still reports its check (`verify (ubuntu-latest)`, `verify (macos-latest)`) as
skipped, which branch protection accepts. If the `changes` job fails, both jobs run. A newer push to a PR cancels its older run; runs on main never cancel or wait
for each other. Dependabot PRs follow the same rules.

Branch protection requires the Linux check only, and a branch that is up to date with main. A PR
can merge before its macOS job ends, so look at that result too.

Both also run once a night on main. That run saves the Go caches PRs read. GitHub stops the schedule after 60 days
without a commit; the Actions page then has a button to turn it on again.

The macOS job runs on `macos-26`; its check is still called `verify (macos-latest)`, the name
the `verify-retry` workflow looks for.

**No Mac available.** GitHub cancels a macOS job that got no machine in 15 minutes. Nobody has
to restart it: the `verify-retry` workflow does, up to 12 times, and fails if there is still
no machine. A test that failed is never restarted.

## 2. Smoke test on main

Both machines test the commit from step 1. Nothing is tagged yet.

### 2a. Linux, in the test container

Never on your own machine: install, uninstall and purge change HOME and start a login
service. Follow [manual-checks/053-container.md](manual-checks/053-container.md) steps 1–6
(build the image, `make build`, `make dist VERSION=v0.9.9-test`, sign it **(by hand)**,
start the container, enter it as `gw`, start the local release server). Then, inside the
container:

```sh
cat ~/install.sh | LLM_GATEWAY_BASE_URL=http://127.0.0.1:8765 sh -s -- --check
```

- [ ] The preflight table only, and every required row is `✓`.

```sh
cat ~/install.sh | LLM_GATEWAY_BASE_URL=http://127.0.0.1:8765 sh
```

- [ ] It verifies the signature, installs, and starts the gateway.

```sh
exec zsh
~/.local/bin/gateway doctor
~/.local/bin/gateway --version
```

- [ ] Every doctor check passes; the version is `0.9.9-test` (no leading `v`).

```sh
cat ~/install.sh | LLM_GATEWAY_BASE_URL=http://127.0.0.1:8765 sh
~/.local/bin/gateway doctor
```

- [ ] The reinstall over the running gateway lists every file as unchanged, does not
      restart the service (ADR 0027), and doctor is still green.

```sh
~/.local/bin/gateway uninstall --yes --purge; rm -f ~/.local/bin/gateway; ls -A ~/.config ~/.local/state ~/.local/share 2>/dev/null
```

- [ ] Uninstall removes everything install made. Then, on the host: `docker rm -f llmgw-053`.

**The upgrade from the last release.** On the host. It starts and removes a container of its own
and takes about five minutes:

```sh
make build
test/container/upgrade.sh 1.2.0 bin/gateway
```

- [ ] The last line starts with `PASS upgrade`. It covers the released 1.2.0 with a session in its
      store, the upgrade, app sessions on and off, 1.2.0 refusing the upgraded store, the way back
      with a copy, and `uninstall --purge`. The header of the script says what each check proves.

### 2b. Your own machines, Linux and macOS

1.3.0 changes the store, so the machines you work on are upgraded with a script that backs the store
up first. Close every `claude`, then run this from a clean checkout of the step-1 commit, on each
machine:

```sh
python3 docs/manual-checks/upgrade-check.py
```

It asks once before it changes anything. At the end it asks for one prompt in a new terminal and one
in the Claude app.

- [ ] The last result is `PASS` on each machine. Keep the backup it names until you are sure you do
      not go back to 1.2.0.

### 2c. macOS, on a real Mac

On the Mac, from a clean checkout of the step-1 commit:

```sh
git switch main && git pull --ff-only
make build && ./bin/gateway install
```

- [ ] It installs and starts the gateway under launchd. After 2b nothing has changed, so it leaves
      the running gateway alone.
- [ ] Also run `sh install.sh --check` from the checkout in a real terminal window (not
      piped, not over a non-tty session): install.sh's fancy output runs only on a
      terminal, and `./bin/gateway install` never runs install.sh.

Open a new terminal, then:

```sh
gateway doctor
claude -p "say hi"
open http://127.0.0.1:7199
```

- [ ] Every doctor check passes, `claude` answers, and the UI shows that session with its
      call.

**SOCKS (7195), never exercised on a Mac (014).** Start `claude` and ask it to run this
command with its Bash tool:

```sh
curl -sS -o /dev/null -w '%{http_code}\n' --socks5-hostname 127.0.0.1:7195 https://example.com
```

- [ ] It prints `200`, and the session page shows `example.com:443` via `socks` under that
      Bash call (Sites tab).

**A reinstall during a long streaming request (052, research D22).** In one terminal,
start a long answer:

```sh
claude -p "Write a 1500-word story about a lighthouse keeper, one paragraph at a time."
```

While it streams, in a second terminal:

```sh
./bin/gateway install --yes
gateway doctor
```

- [ ] With nothing changed, install does not restart the gateway and the story finishes.
      Doctor is green.
- [ ] Repeat with a restart forced: add `shutdown_timeout: 20s` to
      `~/.config/llm-gateway/config.yaml`, start the story again, and run
      `./bin/gateway install --yes` while it streams. Install waits for the old job to stop
      (up to the old limit plus 5 s), the gateway comes back, and `gateway doctor` is green.
      The story either finishes or shows as cut in the UI; the gateway is never left down.
      Remove the `shutdown_timeout` line afterwards and run `./bin/gateway install --yes`
      once more.

**The full Mac check, only when needed.** Run
[manual-checks/macos-v1.md](manual-checks/macos-v1.md) too when the release changes
install, uninstall, doctor, the launchd or systemd units, file or network effects, the
sandbox, or shutdown and ports. To find out, compare with the last release:

```sh
git diff --stat v1.2.0..HEAD -- internal/install internal/effects internal/netproxy internal/startup install.sh cmd/gateway
```

For 1.3.0 the product changes there are the app sessions: install, uninstall and doctor handle their
hooks, and `cmd/gateway` has the `app-hook` command and the session file reader. The service files,
the effects, the proxies and `install.sh` are as in 1.2.0. 2b runs the install and the hooks on the
Mac; uninstall it does not run.

- [ ] Not needed (say why), or done, with its result written under `docs/manual-checks/`.

## 3. Date the changelog

The changelog has the entry `## [1.3.0] - 2026-12-31`. If you publish on another day, change the date
in a small docs PR from main and merge it. It changes only a doc, so the smoke test still holds; its
merge commit is the release commit. For a later release, that PR turns `## [Unreleased]` into
`## [X.Y.Z] - YYYY-MM-DD` with an empty `## [Unreleased]` above it, and updates the links at the
bottom of the file.

```sh
git switch main && git pull --ff-only
grep -n '^## \[1.3.0\]' CHANGELOG.md
```

- [ ] The line shows the day you publish, and `git status` is clean.

## 4. Tag (by hand)

A signed tag if you have a signing key set up for git, else an annotated one:

```sh
git tag -s v1.3.0 -m "v1.3.0"
```

or

```sh
git tag -a v1.3.0 -m "v1.3.0"
```

then:

```sh
git push origin v1.3.0
```

## 5. Build the release

```sh
make dist VERSION=v1.3.0
ls dist
```

- [ ] Exactly five files: `llm-gateway_1.3.0_linux_amd64.tar.gz`, `…_linux_arm64.tar.gz`,
      `…_darwin_amd64.tar.gz`, `…_darwin_arm64.tar.gz` and `SHA256SUMS`, which lists all
      four (`docs/install.md` "Releases").

```sh
tar -xzOf "dist/llm-gateway_1.3.0_$(uname -s | tr A-Z a-z)_$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/').tar.gz" gateway > dist/gateway-check && chmod +x dist/gateway-check && dist/gateway-check --version && rm dist/gateway-check
```

- [ ] It prints `gateway 1.3.0`.

## 6. Sign the checksums (by hand)

```sh
make dist-sign
```

It signs `dist/SHA256SUMS` into `dist/SHA256SUMS.sig` with the release key and checks the
signature the way install.sh does, against the key embedded in `install.sh` (ADR 0023). It
fails, and removes the signature, if the key is not that one. The key defaults to
`~/.ssh/llm-gateway-release`; `SIGNING_KEY=<path>` overrides it. Run it after `make dist`,
which rewrites `SHA256SUMS`.

- [ ] It prints `Signed …/dist/SHA256SUMS.sig and verified it with the release key in …/install.sh`.

## 7. Publish the release (by hand)

The release notes are the changelog's 1.3.0 entry:

```sh
awk '/^## \[1\.3\.0\]/{p=1; next} /^## \[/{p=0} /^\[1\.3\.0\]:/{p=0} p' CHANGELOG.md | sed 's#](docs/#](https://github.com/brutally-Honest/llm-gateway/blob/v1.3.0/docs/#g' > dist/notes-v1.3.0.md
cat dist/notes-v1.3.0.md
```

The changelog links to `docs/…`, which does not resolve on a release page, so the `sed` makes
those links absolute, at the release tag.

- [ ] `grep -nE '\]\([^h]' dist/notes-v1.3.0.md` prints nothing: every link is absolute.

Create it as a draft, check it, then publish:

```sh
gh release create v1.3.0 --draft --verify-tag --title v1.3.0 --notes-file dist/notes-v1.3.0.md dist/llm-gateway_1.3.0_*.tar.gz dist/SHA256SUMS dist/SHA256SUMS.sig
gh release view v1.3.0
```

- [ ] The draft holds exactly six files: the four `llm-gateway_1.3.0_*` archives,
      `SHA256SUMS` and `SHA256SUMS.sig`, and its notes are the changelog entry.

```sh
gh release edit v1.3.0 --draft=false --latest
```

## 8. Install from the real release

The plain curl line, exactly as a user runs it: no `LLM_GATEWAY_BASE_URL`, no `gh`. First
anywhere:

```sh
curl -fsSL https://raw.githubusercontent.com/brutally-Honest/llm-gateway/main/install.sh | sh -s -- --check
```

- [ ] It downloads `1.3.0`, verifies the signature and the checksum, and prints the
      preflight table with every required row `✓`.

Then a real install, on Linux in a fresh test container
([053-container.md](manual-checks/053-container.md) steps 1, 4 and 5; no local release
server) and on the Mac after `gateway uninstall --yes` there:

```sh
curl -fsSL https://raw.githubusercontent.com/brutally-Honest/llm-gateway/main/install.sh | sh
gateway --version
gateway doctor
```

- [ ] `gateway 1.3.0`, and every doctor check passes.

## If anything fails

- Before step 4: fix it on a branch, merge it through a PR with CI green, and start again
  at step 1 on the new commit.
- After the tag, before publishing: delete the draft (`gh release delete v1.3.0`) and the
  tag (`git push origin :refs/tags/v1.3.0 && git tag -d v1.3.0`), fix it as above, and start
  again at step 1. A tag nobody has installed from can be reused.
- After publishing: never move the tag. Fix it and release `v1.3.1` from step 1.

## README screenshots

The pictures in `docs/images`, the README's `demo.gif` among them, are made from seeded demo
data only, never from a real store. Retake them when the sessions list or the session page
changes how it looks:

```sh
docs/manual-checks/demo-screenshots.sh   # the pictures, about six minutes
docs/manual-checks/demo-gif.sh           # demo.gif, about seven minutes
```

The first makes the sessions list (`sessions-*`), a session (`session-*`), one of its turns in
full (`session-turn-*`) and the Subagents view (`session-agents-*`), each in light and dark. Both
need go, git, node 22.12+ and Chrome or Chromium (`CHROME=/path/to/chrome` picks one), and
`demo-gif.sh` needs `ffmpeg` too. Each builds the gateway and starts a throwaway one on ports the
system picks, with a temp config copied from `config.example.yaml` and a fresh store in a temp
folder. Everything goes to a local stub upstream (port 17396; `DEMO_PORT_BASE` moves it), so
nothing reaches a provider or the internet. `demo-screenshots.sh` seeds six sessions:

- `~/shop-api` with `docs/manual-checks/seed-session.mjs --offline --no-unassigned --model
  claude-sonnet-5-5`: eight turns, with "Needs a look" items;
- `~/notes-app`, `~/billing-service` and `~/queue-worker` with
  `docs/manual-checks/seed-demo.mjs`: finished sessions, one clean, one with file changes
  and a site (`docs.localhost`, a local server), one read only;
- `agents-demo`, in the `~/notes-app` folder, with the same script: two parallel subagents, a
  nested one and a `!` command;
- `~/export-cli`, seeded after a 5-minute wait so it is the only active session.

Then `docs/manual-checks/screenshots.mjs` (headless Chrome over the DevTools protocol, no
packages) takes the sessions list and the shop-api page at 1440×900, billing-service's
turn at 1440×1480 with its steps opened, and agents-demo's Subagents view at 1440×920, each in
light and dark.

`demo-gif.sh` seeds eight silly sessions of its own, from `docs/manual-checks/demo-gif-stories.mjs`.
`docs/manual-checks/demo-gif.mjs` then films them at 1440×810, where the two tables stand beside
the list: the list, the chart, both tables, the session "make the tests pass", its third turn
and the diff of the test that turn changed. That is about 20 seconds, 10 pictures a second, put
together by ffmpeg.

Last, each script stops its gateway and deletes its store and the demo home. The seeds' scratch
repos live in `data/demo-home` (git-ignored; the gateway never watches a temp folder), and the
gateway runs with `HOME` set there, so the pages show `~/shop-api` and no real path. Your real
config, store, ports and service are never touched. Each PNG must stay under 300 KB and
the GIF under 3 MB (`ls -l docs/images`).
