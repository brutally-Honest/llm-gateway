---
status: accepted
date: 2026-12-05
---

# 0023 — Release checksums are signed with ssh-keygen

## Context
`install.sh` checks the archive against `SHA256SUMS` downloaded from the same release
(spec 052, #28). Whoever can replace the archive can also replace the checksums, so the
check catches a broken download but not a swapped one. A signature made with a key held
off the release host closes that gap. The tool has to be on users' machines already, or
it becomes a new requirement for installing.

## Decision
`SHA256SUMS` is signed at release with `ssh-keygen -Y sign -n llm-gateway-release`, using
a key the human holds. The signature ships as `SHA256SUMS.sig`. `install.sh` embeds the
public key and runs `ssh-keygen -Y verify` before it trusts any checksum. The namespace
`llm-gateway-release` means a signature made with that key for anything else does not
verify here.

When `ssh-keygen` is missing or has no `-Y verify` (OpenSSH before 8.1), `install.sh`
stops by default and says which OpenSSH it needs. `LLM_GATEWAY_SKIP_SIGNATURE=1` goes on
with the checksum alone, after a warning that the checksum proves nothing about who made
the release. There is no variable that swaps the trusted key; tests run a copy of the
script with the key line replaced.

## Alternatives
- **minisign.** Small and made for this, but users would have to install it first, and
  few have it.
- **cosign (keyless, Sigstore).** No long-lived key to hold, but it is a large tool,
  needs network access to a transparency log, and would be a new requirement for users.
- **GPG.** Widely installed, but its keyring handling is heavy for a one-key check, and
  its output is hard for a POSIX script to read reliably.
- **Skip silently when ssh-keygen can't verify.** No machine would be refused, but an
  attacker could rely on that path, so the signature would add little.

## Consequences
- OpenSSH 8.1 or later (2019) is needed to install with the check, which macOS and
  current Linux distributions ship.
- The release checklist gains a signing step. A release without `SHA256SUMS.sig` cannot
  be installed with `install.sh`; the opt-out applies only on a machine whose
  `ssh-keygen` cannot verify.
- Known limit: the signature doesn't bind `SHA256SUMS` to a version. Whoever controls the
  download location can serve an older, properly signed release on the "latest" path or
  with `LLM_GATEWAY_BASE_URL`, and it installs. Signing a manifest that names the version
  would close this; not done here.
- Losing or rotating the key means a new `install.sh` with the new public key; installs
  from an older script then refuse new releases. Rotating is a release-notes event.
- Cost of reversing: remove the verify step and the embedded key from `install.sh`, its
  tests, and the checklist step.
