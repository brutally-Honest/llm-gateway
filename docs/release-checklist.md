# Release checklist

Run these steps before every release, in order. Do not go on while a step is red.
`X.Y.Z` is the release, `N` the release candidate's number (starting at 1), and `<sha>`
the release commit on main. Each build passes `VERSION` explicitly, because the rc and
the final tag end up on the same commit and `git describe` would have to pick one.

## 1. CI is green for the release commit

- [ ] Both `verify` jobs (`ubuntu-latest` and `macos-latest`) passed on `<sha>`, the
      push-to-main run, not only the PR's run:
      `gh run list --workflow verify.yml --commit <sha>`.

### Which jobs CI runs

A push to main always runs both verify jobs, and a newer push never cancels an older one.
A PR runs only what its changed files need (spec 054). The `changes` job reads the diff,
using `.github/scripts/ci-changes.sh`:

| The PR changes | Linux verify | macOS verify |
|---|---|---|
| Only docs: `*.md`, `docs/`, `specs/` | skipped | skipped |
| Anything else | runs | skipped |
| `*.go`, `go.mod`, `go.sum`, `install.sh`, `Makefile`, any `testdata/`, `.github/` | runs | runs |

Docs that a test reads count as code: `docs/install.md` and every file under a `testdata`
directory. A doc file that a new test starts reading belongs in that script's list. A
skipped job still reports its required check (`verify (ubuntu-latest)`, `verify
(macos-latest)`) as skipped, which branch protection accepts. If the `changes` job fails,
both jobs run. A newer push to a PR cancels its older run. Dependabot PRs follow the same
rules.

## 2. Release candidate

- [ ] On a clean checkout of `<sha>`, `make dist VERSION=vX.Y.Z-rc.N` builds exactly five
      files: `llm-gateway_X.Y.Z-rc.N_linux_amd64.tar.gz`, `…_linux_arm64.tar.gz`,
      `…_darwin_amd64.tar.gz`, `…_darwin_arm64.tar.gz` and `SHA256SUMS`, which lists all
      four (`docs/install.md` "Releases").
- [ ] Sign the checksums with the release key, then verify: `make dist-sign` signs
      `dist/SHA256SUMS` into `dist/SHA256SUMS.sig` and checks it with the same command
      install.sh runs, against the key embedded in `install.sh` (the private half is held off
      the release host; ADR 0023). It fails, and removes the signature, if the key is not that
      one. Do it for every rc and for the final release, because install.sh refuses a release
      without the signature. Run it after `make dist`, which rewrites `SHA256SUMS`. The key
      defaults to `~/.ssh/llm-gateway-release`; `SIGNING_KEY=<path>` overrides it.
- [ ] `tar -xzOf dist/llm-gateway_X.Y.Z-rc.N_<os>_<arch>.tar.gz gateway > /tmp/gw && chmod +x /tmp/gw && /tmp/gw --version`
      for this machine prints `gateway vX.Y.Z-rc.N`.
- [ ] `git tag vX.Y.Z-rc.N <sha> && git push origin vX.Y.Z-rc.N`, then
      `gh release create vX.Y.Z-rc.N --prerelease --verify-tag --title vX.Y.Z-rc.N --notes-file <notes> dist/*`.
- [ ] The pre-release holds exactly the five files and `SHA256SUMS.sig`. A pre-release is never "latest", so
      the plain curl line still installs the last full release (spec 026 D8).

## 3. Smoke test on a real Linux machine and a real Mac

Use the real curl line, pinned to the rc with install.sh's version argument. Do not use
`gh` or `LLM_GATEWAY_BASE_URL`, so this is the same path a user takes.

```sh
curl -fsSL https://raw.githubusercontent.com/brutally-Honest/llm-gateway/main/install.sh | sh -s -- vX.Y.Z-rc.N --check
```

On each machine:
- [ ] The line above (`--check`): the preflight table only, and every required row is `✓`.
- [ ] The same line without `--check` (`… | sh -s -- vX.Y.Z-rc.N`): installs and starts
      the gateway.
- [ ] `gateway doctor`: every check passes, version `vX.Y.Z-rc.N`.
- [ ] In a new terminal, `claude -p "say hi"` answers.
- [ ] The UI (`http://127.0.0.1:7199`) shows that session with its call.
- [ ] Install again over it: the same line, over the running gateway. Then
      `gateway doctor` is green and the UI still shows the session.

## 4. Full manual Mac check (only when needed)

Run the full Mac check (`docs/manual-checks/macos-v1.md`) against the rc only when the
release changes one of these areas. CI does not cover them, because it runs no real
launchd, systemd, sandbox or Claude Code:
- **install, uninstall, doctor** (B2: a reinstall over a running gateway failed and left
  it stopped. B3: doctor said "installed, not running" when the agent was not loaded.
  B13: without lsof, the gateway's own ports read as foreign.)
- **launchd or systemd units** (B15: back-to-back reinstalls left the gateway down 8–9 s
  under launchd's throttle. 025 AC5: the crash-loop backoff.)
- **file effects** (B1: git changes were dropped when the watched folder's path had a
  symlink.)
- **network effects or the sandbox** (B4: the gateway recorded its own hook traffic as
  network effects. B5: Node's fetch failed with the sandbox on.)
- **shutdown and ports** (024's fast shutdown and port checks. B13 above.)

To find out: `git diff --stat <previous tag>..<sha>` touches `internal/install/`,
`internal/effects/`, `internal/netproxy/`, `internal/startup/`, `install.sh`, or the
shutdown and listen code in `cmd/gateway/`. The launchd and systemd units are in
`internal/install/service.go`.

- [ ] Not needed (say why), or done with its result written under
      `docs/manual-checks/`.

## 5. If anything fails

- [ ] Fix it on a branch and merge it through a PR with CI green. The fix's merge
      commit is the new `<sha>`.
- [ ] Make `rc.N+1` from step 1 on. Leave the failed rc's tag and pre-release as they
      are, as the record of what was tested.

## 6. The release

Once an rc is clean:
- [ ] `git tag vX.Y.Z <sha>` on the clean rc's commit, then `git push origin vX.Y.Z`.
- [ ] `make dist VERSION=vX.Y.Z` on that commit. This is a rebuild, not the rc's files:
      the archive names and the binary's version string carry the version, so the rc's
      archives would fail install.sh's version check for `vX.Y.Z` and would report
      themselves as the rc. The code is the same commit, so only the version differs
      (spec 026 D9).
- [ ] Sign and verify `dist/SHA256SUMS` as in step 2 (the rebuild wrote a new one, so the
      rc's `.sig` does not apply): `dist/SHA256SUMS.sig` exists and verifies.
- [ ] `gh release create vX.Y.Z --draft --verify-tag --title vX.Y.Z --notes-file <notes> dist/*`.
- [ ] Check the draft: exactly the five files and `SHA256SUMS.sig`, the four archives named
      `llm-gateway_X.Y.Z_*`, and `SHA256SUMS` matching them.
- [ ] I publish the draft myself, in the GitHub UI or with `gh release edit vX.Y.Z --draft=false`.
- [ ] After publishing, the plain curl line with `--check` and no version
      (`… | sh -s -- --check`) downloads `X.Y.Z`.

## README screenshots

`docs/images/sessions-{light,dark}.png` and `docs/images/session-{light,dark}.png` are made
from seeded demo data only, never from a real store. Retake them when the sessions list or
the session page changes how it looks:

```sh
docs/manual-checks/demo-screenshots.sh
```

It also makes `docs/images/session-turn-{light,dark}.png`, one turn of a session in full. It
needs go, git, node 22.12+ and Chrome or Chromium (`CHROME=/path/to/chrome` picks one), and
takes about six minutes. It builds the gateway and starts a throwaway one on ports
17395–17399 (`DEMO_PORT_BASE` moves them) with a temp config copied from
`config.example.yaml` and a fresh store in a temp folder. Everything goes to a local stub
upstream, so nothing reaches a provider or the internet. It seeds five sessions:

- `~/shop-api` with `docs/manual-checks/seed-session.mjs --offline --no-unassigned --model
  claude-sonnet-5-5`: eight turns, with "Needs a look" items;
- `~/notes-app`, `~/billing-service` and `~/queue-worker` with
  `docs/manual-checks/seed-demo.mjs`: finished sessions, one clean, one with file changes
  and a site (`docs.localhost`, a local server), one read only;
- `~/export-cli`, seeded after a 5-minute wait so it is the only active session.

Then `docs/manual-checks/screenshots.mjs` (headless Chrome over the DevTools protocol, no
packages) takes the sessions list and the shop-api page at 1440×900 and billing-service's
turn at 1440×1480 with its steps opened, each in light and dark. Last, it stops that gateway and deletes its
store and the demo home. The seeds' scratch repos live in `data/demo-home` (git-ignored;
the gateway never watches a temp folder), and the gateway runs with `HOME` set there, so the
pages show `~/shop-api` and no real path. Your real config, store, ports and service are
never touched. Each PNG must stay under 300 KB (`ls -l docs/images`).
