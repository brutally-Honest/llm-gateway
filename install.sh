#!/bin/sh
# llm-gateway installer (docs/install.md). It checks what it needs itself, downloads the
# gateway for this machine from a GitHub release, verifies the signature on SHA256SUMS and
# the archive's SHA256, and hands over to `gateway install`, which shows its plan and asks
# before it changes anything.
#
#   curl -fsSL https://raw.githubusercontent.com/brutally-Honest/llm-gateway/main/install.sh | sh
#   … | sh -s -- --check            preflight only; installs nothing (the archive is fetched
#                                    to a temporary folder for the check and removed)
#   … | sh -s -- --dry-run          show every file it would write; writes nothing
#   … | sh -s -- --install-deps     also install missing dependencies without asking
#   … | sh -s -- 0.3.0 --yes        a given release, no questions
#
# Every flag after an optional version is passed to `gateway install` (gateway install
# --help lists them). LLM_GATEWAY_BASE_URL replaces the release URL: the folder that
# holds SHA256SUMS, SHA256SUMS.sig and the archives (for testing against a local server).
# LLM_GATEWAY_SKIP_SIGNATURE=1 goes on without the signature check when ssh-keygen cannot
# verify one (OpenSSH before 8.1); the checksum alone then proves nothing about who made
# the release. Nothing swaps the trusted key below (ADR 0023).
set -eu

REPO="brutally-Honest/llm-gateway"
DOCS="https://github.com/$REPO/blob/main/docs/install.md"

# The release signing key (public half). SHA256SUMS is signed with the private half using
# `ssh-keygen -Y sign -n llm-gateway-release`; a signature for another namespace or made
# by another key does not verify here. Tests run a copy of this script with this line
# replaced; there is no variable or flag that swaps it.
RELEASE_KEY="ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIJ1gdjZP/9OfeuKeFoHWJisfj+ZcC8fhMnj8uEe4Cpll llm-gateway release signing"
SIGNER="release@llm-gateway"
SIG_NAMESPACE="llm-gateway-release"

# The terminal the hand-over reads its answers from when stdin is this script (under
# `curl … | sh`). Tests run a copy with this line replaced by a file, as they do
# RELEASE_KEY; nothing in the environment changes it.
TTY=/dev/tty

die() {
	printf 'install.sh: %s\n' "$*" >&2
	exit 1
}

version=""
case "${1-}" in
"" | -*) ;;
*)
	version=${1#v}
	shift
	;;
esac

# --- how the output looks ----------------------------------------------------------------
# On a terminal (stdout is one and NO_COLOR is unset or empty): a boxed banner, coloured
# marks and a spinner while a step runs. Anywhere else (a pipe, a file, NO_COLOR): one
# plain line per step, no escape codes.
fancy=0
if [ -t 1 ] && [ -z "${NO_COLOR-}" ]; then
	fancy=1
fi
green="" yellow="" red="" reset="" clear=""
if [ "$fancy" = 1 ]; then
	esc=$(printf '\033')
	green="${esc}[32m"
	yellow="${esc}[33m"
	red="${esc}[31m"
	reset="${esc}[0m"
	clear=$(printf '\r\033[K')
fi

spin_pid=""
tmp=""
cur_n=""
cur_label=""

spin() { # n label: runs in the background until the step ends
	while :; do
		for frame in ⠋ ⠙ ⠹ ⠸ ⠼ ⠴ ⠦ ⠧ ⠇ ⠏; do
			printf '\r%s [%s/4] %s' "$frame" "$1" "$2"
			sleep 0.1
		done
	done
}

stop_spin() {
	if [ -n "$spin_pid" ]; then
		kill "$spin_pid" 2>/dev/null || true
		wait "$spin_pid" 2>/dev/null || true
		spin_pid=""
	fi
}

# On exit: stop the spinner and remove the temporary folder (spec 024 AC7).
trap 'stop_spin; if [ -n "$tmp" ]; then rm -rf "$tmp"; fi' EXIT
trap 'exit 130' INT TERM

step_begin() { # n label
	cur_n=$1
	cur_label=$2
	if [ "$fancy" = 1 ]; then
		spin "$1" "$2" &
		spin_pid=$!
	fi
}

step_end() { # color mark suffix: the step's final line, rewritten over the spinner
	stop_spin
	printf '%s%s%s%s [%s/4] %s%s\n' "$clear" "$1" "$2" "$reset" "$cur_n" "$cur_label" "$3"
}

fail_step() { # reason: the step failed; the reason goes to stderr
	step_end "$red" "✗" ""
	die "$*"
}

banner="llm-gateway installer · ${version:-latest release}"
if [ "$fancy" = 1 ]; then
	# The box is as wide as the text plus one space each side; "llm-gateway installer · "
	# is 24 columns, and the version part is plain ASCII.
	text_cols=$((24 + ${#version}))
	if [ -z "$version" ]; then
		text_cols=$((24 + 14))
	fi
	bar=""
	i=0
	while [ "$i" -lt $((text_cols + 2)) ]; do
		bar="${bar}─"
		i=$((i + 1))
	done
	printf '┌%s┐\n│ %s │\n└%s┘\n' "$bar" "$banner" "$bar"
else
	printf '%s\n' "$banner"
fi

if [ -n "${LLM_GATEWAY_BASE_URL-}" ]; then
	base=${LLM_GATEWAY_BASE_URL%/}
	printf 'Release URL: %s (LLM_GATEWAY_BASE_URL)\n' "$base"
elif [ -n "$version" ]; then
	base="https://github.com/$REPO/releases/download/v$version"
else
	base="https://github.com/$REPO/releases/latest/download"
fi
printf '\n'

# --- [1/4] the tools this script needs before the gateway binary exists ------------------
step_begin 1 "Checking tools"
nl='
'
missing=""
found=""
os=$(uname -s)
arch=$(uname -m)
case "$os" in
Linux) os=linux ;;
Darwin) os=darwin ;;
*) os="" ;;
esac
case "$arch" in
x86_64 | amd64) arch=amd64 ;;
aarch64 | arm64) arch=arm64 ;;
*) arch="" ;;
esac
if [ -z "$os" ] || [ -z "$arch" ]; then
	missing="$missing    OS and CPU: $(uname -s)/$(uname -m) is not supported."
	missing="$missing The gateway runs on Linux and macOS, on amd64 or arm64$nl"
fi

pkg_hint() { # package
	if [ "$os" = darwin ]; then
		printf 'Install it (with Homebrew: brew install %s), then run this again' "$1"
	else
		printf 'Install the %s package with your package manager (for example: sudo apt-get install %s), then run this again' "$1" "$1"
	fi
}
have() { # tool: records it in the list the step prints
	found=${found:+$found, }$1
}
lack() { # tool package
	missing="$missing    $1: not found. $(pkg_hint "$2")$nl"
}

fetcher=""
if command -v curl >/dev/null 2>&1; then
	fetcher=curl
elif command -v wget >/dev/null 2>&1; then
	fetcher=wget
fi
if [ -n "$fetcher" ]; then
	have "$fetcher"
else
	lack "curl or wget" curl
fi

if command -v tar >/dev/null 2>&1; then
	have tar
else
	lack tar tar
fi

sumtool=""
if command -v sha256sum >/dev/null 2>&1; then
	sumtool=sha256sum
elif command -v shasum >/dev/null 2>&1; then
	sumtool=shasum
fi
if [ -n "$sumtool" ]; then
	have "$sumtool"
else
	lack "sha256sum or shasum" coreutils
fi

# ssh-keygen is judged in step 2: without it the signature cannot be checked.
if command -v ssh-keygen >/dev/null 2>&1; then
	have ssh-keygen
fi

if [ -n "$missing" ]; then
	step_end "$red" "✗" ""
	printf '%s' "$missing"
	die "a requirement above is missing; nothing was downloaded. Requirements: $DOCS#requirements"
fi
step_end "$green" "✓" " ($found)"

# --- [2/4] the signature on SHA256SUMS ---------------------------------------------------
# `ssh-keygen -Y verify` exists from OpenSSH 8.1. Probe it instead of parsing a version
# string (distributions patch those): run it with no other arguments. A build that has it
# answers with a complaint about the missing arguments that names "verify"; an older one
# fails on the option itself ("unknown option -- Y", "illegal option") or on the
# operation ("unsupported"). Either way the probe runs nothing and reads no key.
can_verify_sig() {
	command -v ssh-keygen >/dev/null 2>&1 || return 1
	probe=$(LC_ALL=C ssh-keygen -Y verify 2>&1 </dev/null || true)
	if printf '%s' "$probe" | grep -i -q -e 'unknown option' -e 'illegal option' -e 'invalid option' -e 'unsupported'; then
		return 1
	fi
	printf '%s' "$probe" | grep -i -q 'verify'
}

fetch() { # url file
	if [ "$fetcher" = curl ]; then
		curl -fsSL -o "$2" "$1"
	else
		wget -q -O "$2" "$1"
	fi
}

sha256() { # file
	if [ "$sumtool" = sha256sum ]; then
		sha256sum "$1" | cut -d ' ' -f 1
	else
		shasum -a 256 "$1" | cut -d ' ' -f 1
	fi
}

step_begin 2 "Verifying release signature"
check_signature=1
if ! can_verify_sig; then
	if [ "${LLM_GATEWAY_SKIP_SIGNATURE-}" = 1 ]; then
		check_signature=0
	else
		fail_step "cannot verify the release signature: ssh-keygen with 'ssh-keygen -Y verify' (OpenSSH 8.1 or later) is needed. Update OpenSSH, or set LLM_GATEWAY_SKIP_SIGNATURE=1 to go on with the checksum only, which proves nothing about who made the release. Nothing was downloaded. See $DOCS#requirements"
	fi
fi

tmp=$(mktemp -d 2>/dev/null || mktemp -d -t llm-gateway)

fetch "$base/SHA256SUMS" "$tmp/SHA256SUMS" || fail_step "cannot download $base/SHA256SUMS"

# SHA256SUMS is trusted only once its signature verifies; nothing is read from it before.
if [ "$check_signature" = 1 ]; then
	fetch "$base/SHA256SUMS.sig" "$tmp/SHA256SUMS.sig" || fail_step "cannot download $base/SHA256SUMS.sig: this release is not signed, so it is not installed"
	printf '%s namespaces="%s" %s\n' "$SIGNER" "$SIG_NAMESPACE" "$RELEASE_KEY" >"$tmp/allowed_signers"
	ssh-keygen -Y verify -f "$tmp/allowed_signers" -I "$SIGNER" -n "$SIG_NAMESPACE" \
		-s "$tmp/SHA256SUMS.sig" <"$tmp/SHA256SUMS" >/dev/null 2>&1 ||
		fail_step "the signature on SHA256SUMS does not verify against the release key; nothing was downloaded or installed"
	step_end "$green" "✓" " ($SIG_NAMESPACE)"
else
	step_end "$yellow" "–" ": skipped (LLM_GATEWAY_SKIP_SIGNATURE=1)"
	printf 'WARNING: ssh-keygen cannot verify signatures here, and LLM_GATEWAY_SKIP_SIGNATURE=1 is set.\n' >&2
	printf 'WARNING: the checksum alone proves nothing about who made this release; continuing without the signature check.\n' >&2
fi

# --- [3/4] the archive, named by the verified SHA256SUMS ---------------------------------
# Its name: llm-gateway_<version>_<os>_<arch>.tar.gz.
step_begin 3 "Downloading"
line=$(grep "_${os}_${arch}\.tar\.gz\$" "$tmp/SHA256SUMS" | head -n 1 || true)
[ -n "$line" ] || fail_step "this release has no build for $os/$arch"
want=${line%% *}
file=${line##* }
file=${file#\*}
case "$file" in
llm-gateway_*_"${os}_${arch}".tar.gz) ;;
*) fail_step "unexpected file name in SHA256SUMS: $file" ;;
esac
got_version=${file#llm-gateway_}
got_version=${got_version%_"${os}_${arch}".tar.gz}
if [ -n "$version" ] && [ -z "${LLM_GATEWAY_BASE_URL-}" ] && [ "$got_version" != "$version" ]; then
	fail_step "asked for $version, the release holds $got_version"
fi

fetch "$base/$file" "$tmp/$file" || fail_step "cannot download $base/$file"
size=$(wc -c <"$tmp/$file" | LC_ALL=C awk '{ printf "%.1f", $1 / 1000000 }')
cur_label="Downloading $got_version"
step_end "$green" "✓" " ($os/$arch, $size MB)"

# --- [4/4] the archive's checksum --------------------------------------------------------
step_begin 4 "Verifying checksum"
got=$(sha256 "$tmp/$file")
[ "$got" = "$want" ] || fail_step "checksum mismatch for $file (want $want, got $got); nothing was installed"
step_end "$green" "✓" " (sha256)"
printf '\n'

mkdir "$tmp/x"
tar -xzf "$tmp/$file" -C "$tmp/x" gateway || die "cannot unpack $file"
chmod 0755 "$tmp/x/gateway"

# --- hand over -------------------------------------------------------------------------
# `gateway install` copies itself to ~/.local/bin as the first step of its plan, so
# --check, --dry-run or a "no" at its question leave nothing behind. Its questions need
# the terminal: under `curl … | sh` this script's stdin is the script itself.
status=0
# Tells gateway install that this script already printed the banner.
LLM_GATEWAY_FROM_INSTALL_SH=1
export LLM_GATEWAY_FROM_INSTALL_SH
if [ -t 0 ]; then
	"$tmp/x/gateway" install "$@" || status=$?
elif (: <"$TTY") 2>/dev/null; then
	"$tmp/x/gateway" install "$@" <"$TTY" || status=$?
else
	"$tmp/x/gateway" install "$@" </dev/null || status=$?
fi
# The archive went to $tmp, which the EXIT trap removes (spec 024 AC7).
for arg in "$@"; do
	if [ "$arg" = "--check" ]; then
		echo "The archive was downloaded to a temporary folder for the check and removed."
		break
	fi
done
exit "$status"
