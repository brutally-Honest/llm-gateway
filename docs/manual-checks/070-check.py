"""The two checks of docs/manual-checks/070-agents-files-tools.md.

    python3 docs/manual-checks/070-check.py linux   before the merge, on the store copy
    python3 docs/manual-checks/070-check.py mac     after the merge, on the installed gateway

Run it from the repository root. Both run one short real Claude session with one subagent and
print PASS or FAIL as their last result line. "linux" never touches the installed gateway, its
config or its store. "mac" installs this checkout after it has backed the store up.
"""

import datetime
import json
import os
import re
import select
import shutil
import signal
import socket
import subprocess
import sys
import tempfile
import time
import urllib.request

HOME = os.path.expanduser("~")
REPO = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

# The subagent runs one shell command, so a tool other than Agent has a time.
PROMPT = (
    "Use the Agent tool exactly once, in the foreground, with the description 'Count to two' and "
    "this prompt: Run the shell command 'echo two' with the Bash tool and reply with its output. "
    "When it returns, reply with the word done and nothing else."
)
CONFIG = ""  # the installed gateway's config; "" for the test gateway, which has none
CLAUDE_FLAGS = ["--model", "haiku", "--allowedTools", "Agent", "Bash(echo:*)"]


def stop(msg):
    """Ends the check before anything was tested."""
    print("STOPPED: " + msg)
    sys.exit(2)


def run(args, **kw):
    return subprocess.run(args, capture_output=True, text=True, stdin=subprocess.DEVNULL, **kw)


def own_env():
    """The shell's variables without its gateway settings, which the installed gateway never sees."""
    return {k: v for k, v in os.environ.items()
            if not k.startswith(("GATEWAY_", "ANTHROPIC_BASE", "CLAUDE_CODE_GATEWAY"))
            and k.upper() not in ("CLAUDECODE", "XDG_DATA_HOME", "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY")}


def run_claude(c, args, **kw):
    """Runs the one Claude session and checks that it ended well. After 150 s it is ended, with
    what it started. Its output goes to a file: a helper that a shell's startup files leave
    running would keep a pipe open."""
    with tempfile.TemporaryFile("w+", errors="replace") as out:
        p = subprocess.Popen(args, stdin=subprocess.DEVNULL, stdout=out, stderr=out, start_new_session=True, **kw)
        try:
            p.wait(150)
            out.seek(0)
            why = "" if p.returncode == 0 else ": " + out.read().strip()[-300:]
        except subprocess.TimeoutExpired:
            why = ": no answer after 150 s"
        finally:
            if p.poll() is None:
                os.killpg(p.pid, signal.SIGKILL)
                p.wait()
    return c.line(why == "", "claude ended well" + why)


class Checks:
    """Prints one line per check and remembers whether one failed."""

    def __init__(self):
        self.failed = 0

    def line(self, ok, text):
        self.failed += not ok
        print(("ok    " if ok else "FAIL  ") + text)
        return ok

    def result(self):
        print("\nPASS" if self.failed == 0 else "\nFAIL: %d of the lines above" % self.failed)
        return self.failed == 0


def read(gateway, env, *args):
    """One read command's JSON document, or an exception with its reason."""
    if CONFIG:
        args += ("--config", CONFIG)
    p = run([gateway] + list(args) + ["--json"], env=env, timeout=120)
    doc = json.loads(p.stdout)
    if "error" in doc:
        raise RuntimeError(args[0] + ": " + doc["error"]["message"])
    return doc


def now():
    return datetime.datetime.now(datetime.timezone.utc)


def newest(gateway, env, folder, since):
    """The session that folder got after since. An earlier run of this check used it too."""
    rows = read(gateway, env, "sessions", "--since", "1d", "--limit", "20")["items"]
    here = [r for r in rows if os.path.realpath((r.get("list") or {}).get("folder_full") or "/") == folder
            and r["first_at"][:19] >= since.strftime("%Y-%m-%dT%H:%M:%S")]
    if not here:
        raise RuntimeError("no new session of " + folder)
    return max(here, key=lambda r: r["last_at"])


def check_session(c, gateway, env, folder, since):
    """Checks the session folder got after since and returns its id, or "" when there is none."""
    folder = os.path.realpath(folder)
    row = agents = tools = None
    why = "no answer"
    for _ in range(30):  # the last hooks may land a moment after claude has ended
        try:
            row = newest(gateway, env, folder, since)
            agents = read(gateway, env, "agents", row["id"])
            tools = read(gateway, env, "tools", "--session", row["id"])
            timed = [t for t in tools["items"] if t["name"] != "Agent" and t["timed"]]
            if agents["split"] and timed:
                break
            why = "no subagent or no tool time yet"
        except (RuntimeError, ValueError, KeyError, subprocess.TimeoutExpired) as e:
            why = str(e)
        time.sleep(1)
    if row is None or agents is None or tools is None:
        c.line(False, "the session was captured: " + why)
        return ""
    subs, split = agents["items"], agents["split"]
    if not c.line(bool(split) and len(subs) == 1, "it has exactly one subagent (found %d)" % len(subs)):
        return row["id"]
    m, s, u = split["main"], split["subagents"], row["usage"]
    c.line(subs[0]["totals"]["calls"] > 0, "the subagent '%s' has %d calls" % (subs[0]["name"], subs[0]["totals"]["calls"]))
    c.line(not subs[0].get("guessed"), "its calls name their agent (the header, not a guess)")
    c.line(m["calls"] + s["calls"] == u["calls"], "calls add up: main %d + subagent %d = %d" % (m["calls"], s["calls"], u["calls"]))
    c.line(m["tool_calls"] + s["tool_calls"] == row["tool_calls"],
           "tool calls add up: main %d + subagent %d = %d" % (m["tool_calls"], s["tool_calls"], row["tool_calls"]))
    for k in ("input", "output", "cache_write", "cache_read"):
        whole = u[k]["value"] or 0
        c.line(m["tokens"][k] + s["tokens"][k] == whole, k + " tokens add up to %d" % whole)
    timed = [t for t in tools["items"] if t["name"] != "Agent" and t["timed"]]
    c.line(bool(timed), "a tool has a run time" + (": %s, %d ms" % (timed[0]["name"], timed[0]["median_ms"]) if timed else ""))
    c.line(bool(timed) and timed[0]["approx"] == 0, "that time came from the hook itself, not from a gap")
    return row["id"]


def look(ui, sid):
    print("\nOpen " + ui + "/#/sessions/" + sid + " and look at 3 things:")
    print("1. Above the turns list: Main agent | Agents 1. Agents 1 shows 'Count to two' with one run.")
    print("2. The Tools tab: Bash has a time, the Agent tool has none.")
    print("3. " + ui + "/ : the newest row says 1 prompt and 1 subagent, and the two cards below the list are filled.")


# --- Linux, before the merge -------------------------------------------------------------

def linux():
    base = os.path.join(HOME, ".cache", "llmgw-070")
    store, work = os.path.join(base, "store"), os.path.join(base, "check")
    gateway, folder = os.path.join(work, "gateway"), os.path.join(work, "project")
    api, ui = 17397, 17399
    if not os.path.isfile(os.path.join(store, "gateway.db")):
        stop("there is no store copy at " + store)
    for port in (api, ui):
        with socket.socket() as s:
            s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
            try:
                s.bind(("127.0.0.1", port))
            except OSError:
                stop("port %d is in use" % port)
    claude = shutil.which("claude")
    if not claude:
        stop("claude is not on the PATH")
    os.makedirs(folder, exist_ok=True)
    print("building " + run(["git", "log", "-1", "--format=%h %s"], cwd=REPO).stdout.strip())
    if subprocess.run(["go", "build", "-o", gateway, "./cmd/gateway"], cwd=REPO).returncode:
        stop("the build failed")
    env = own_env()
    env.update(GATEWAY_CAPTURE_DIR=store, GATEWAY_LISTEN_ADDR="127.0.0.1:%d" % api,
               GATEWAY_UI_LISTEN_ADDR="127.0.0.1:%d" % ui, GATEWAY_EFFECTS_ENABLED="false")
    printed = run([gateway, "hooks", "print"], env=env, cwd=work)
    if printed.returncode:
        stop("hooks print failed: " + printed.stderr.strip()[-300:])
    settings = os.path.join(work, "claude-settings.json")
    doc = json.loads(printed.stdout)  # the hooks; with network tracking off it has no "env"
    doc["env"] = {"ANTHROPIC_BASE_URL": "http://127.0.0.1:%d/anthropic" % api, "CLAUDE_CODE_GATEWAY_HINT_HEADERS": "1"}
    with open(settings, "w") as f:
        json.dump(doc, f)
    with open(os.path.join(work, "gateway.log"), "w") as log:
        proc = subprocess.Popen([gateway], env=env, cwd=work, stdin=subprocess.DEVNULL, stdout=log, stderr=log)
    direct = urllib.request.build_opener(urllib.request.ProxyHandler({}))  # not through the shell's proxy
    try:
        for _ in range(120):
            try:
                direct.open("http://127.0.0.1:%d/healthz" % api, timeout=2).close()
                break
            except OSError:
                if proc.poll() is not None:
                    stop("the test gateway ended at start; see " + log.name)
                time.sleep(0.5)
        else:
            stop("the test gateway did not answer in a minute; see " + log.name)
        print("running one short Claude session (about half a minute)")
        c, since = Checks(), now()
        run_claude(c, [claude, "-p", PROMPT, "--settings", settings] + CLAUDE_FLAGS, env=env, cwd=folder)
        sid = check_session(c, gateway, env, folder, since)
        good = c.result()
        if sid:
            look("http://127.0.0.1:%d" % ui, sid)
        print("\nPress Enter to stop the test gateway. It stops by itself in 3 minutes.", flush=True)
        if sys.stdin.isatty():
            select.select([sys.stdin], [], [], 180)
        return good
    finally:
        proc.terminate()
        try:
            proc.wait(20)
        except subprocess.TimeoutExpired:
            proc.kill()
            proc.wait()
        print("the test gateway is stopped")


# --- Mac, after the merge ----------------------------------------------------------------

def store_dir(config):
    """capture.dir as the installed gateway reads it: from its config, never from this shell.
    "gateway install" writes it there as a plain block. Any other way to write it ends the check,
    since backing up another folder than the one that is upgraded would be worse than none."""
    try:
        with open(config) as f:
            lines = [line.rstrip() for line in f if line.strip() and not line.lstrip().startswith("#")]
    except OSError:
        lines = []
    if not any("capture" in line for line in lines):
        return os.path.realpath(os.path.join(HOME, ".local", "share", "llm-gateway"))
    indent = None  # of the keys right under "capture:"; None outside that block
    for line in lines:
        depth = len(line) - len(line.lstrip())
        if depth == 0:
            indent = 0 if line.split(" #")[0].rstrip() == "capture:" else None
            continue
        if indent is None:
            continue
        indent = indent or depth
        key = re.match(r"""dir:\s+(?:"([^"\\]+)"|'([^']+)'|([^\s"'#&*!|>{\[][^#]*?))\s*(?:\s#.*)?$""", line.strip())
        if depth == indent and key:
            return os.path.realpath(os.path.expanduser(key.group(1) or key.group(2) or key.group(3)))
    stop("capture.dir could not be read from " + config + "; nothing was changed")


def backup(store, label):
    """docs/capture.md, "Back up the store", steps 1 to 4. Ends the check unless the copy is ok."""
    run(["launchctl", "bootout", label])
    for _ in range(60):
        if run(["pgrep", "-u", str(os.getuid()), "-x", "gateway"]).returncode == 1:  # none; 2 and 3 are errors
            break
        time.sleep(1)
    else:
        stop("a gateway still runs after 60 s; nothing was copied or installed")
    copy = os.path.join(HOME, "llm-gateway-backup-" + datetime.datetime.now().strftime("%Y%m%d-%H%M%S"))
    copied = run(["cp", "-Rp", store, copy])
    said = run(["sqlite3", os.path.join(copy, "gateway.db"), "PRAGMA integrity_check"]).stdout.strip()
    if copied.returncode or said != "ok":
        stop("the copy at " + copy + " is not ok, so nothing was installed")
    print("backup ok: " + copy)


def start_again(domain, label, plist):
    """Starts the installed gateway again after a stop that was not planned. Nothing may end this
    half way: not a second Ctrl-C, and not the terminal being closed, so it prints last."""
    for s in (signal.SIGINT, signal.SIGTERM, signal.SIGHUP):
        signal.signal(s, signal.SIG_IGN)
    command = ["launchctl", "bootstrap", domain, plist]
    up = False
    for _ in range(60):  # launchd refuses while it is still removing the old job
        if run(command).returncode == 0:
            up = True
            break
        time.sleep(1)
    # an install that failed late may have started it already
    up = up or "state = running" in run(["launchctl", "print", label]).stdout
    try:
        print("the installed gateway runs again" if up else
              "THE GATEWAY IS STILL STOPPED. Start it with: " + " ".join(command), flush=True)
    except OSError:
        pass  # the terminal is gone


def mac():
    global CONFIG
    config = os.path.join(HOME, ".config", "llm-gateway", "config.yaml")
    settings = os.path.join(HOME, ".config", "llm-gateway", "claude-settings.json")
    plist = os.path.join(HOME, "Library", "LaunchAgents", "dev.llm-gateway.plist")
    installed = os.path.join(HOME, ".local", "bin", "gateway")
    built = os.path.join(REPO, "bin", "gateway")
    domain = "gui/%d" % os.getuid()
    label = domain + "/dev.llm-gateway"
    folder = os.path.join(HOME, "llmgw-070-throwaway")
    store = store_dir(config)
    CONFIG = config if os.path.isfile(config) else ""
    if not os.path.isfile(os.path.join(store, "gateway.db")):
        stop("there is no store at " + store + "; nothing was changed")
    if run(["git", "branch", "--show-current"], cwd=REPO).stdout.strip() != "main":
        stop("this checkout is not on main; nothing was changed")
    print("building " + run(["git", "log", "-1", "--format=%h %s"], cwd=REPO).stdout.strip())
    if subprocess.run(["make", "build"], cwd=REPO, stdout=subprocess.DEVNULL).returncode:
        stop("the build failed; nothing was changed")

    env = own_env()
    try:
        backup(store, label)
        p = run([built, "install", "--yes"], cwd=REPO, env=env)
        if p.returncode:
            print((p.stdout + p.stderr)[-2000:])
            stop("gateway install failed; the backup above is whole. Send the lines above")
    except BaseException:  # Ctrl-C too: Claude Code cannot work while the gateway is stopped
        start_again(domain, label, plist)
        raise
    c = Checks()
    for _ in range(30):
        doctor = run([installed, "doctor"], env=env)
        if doctor.returncode == 0:
            break
        time.sleep(1)
    if not c.line(doctor.returncode == 0, "gateway doctor is green"):
        print(doctor.stdout[-2000:])
    job = run(["launchctl", "print", label]).stdout
    c.line("state = running" in job and installed in job, "launchd runs " + installed)
    ours, theirs = run([built, "--version"]).stdout, run([installed, "--version"]).stdout
    c.line(bool(ours) and ours == theirs, "the installed gateway is this build: " + theirs.strip())
    with open(settings) as f:
        hints = json.load(f).get("env") or {}
    c.line(hints.get("CLAUDE_CODE_GATEWAY_HINT_HEADERS") == "1", "Claude's settings ask for the hint headers")
    os.makedirs(folder, exist_ok=True)
    print("running one short Claude session through the claude function (about half a minute)")
    words = ["claude", "-p", PROMPT] + CLAUDE_FLAGS
    line = " ".join("'" + w.replace("'", "'\\''") + "'" if w != "claude" else w for w in words)
    since = now()
    # without "monitor" zsh keeps claude in its own process group, so both can be ended together
    run_claude(c, ["zsh", "-ic", "unsetopt monitor; " + line], cwd=folder)
    sid = check_session(c, installed, env, folder, since)
    good = c.result()
    if sid:
        look("http://127.0.0.1:7199", sid)
    return good


if __name__ == "__main__":
    which = {"linux": linux, "mac": mac}.get(sys.argv[1] if len(sys.argv) == 2 else "")
    if not which:
        print(__doc__)
        sys.exit(2)
    if (sys.platform == "darwin") != (which is mac):
        stop("this check is for the other system")
    for s in (signal.SIGTERM, signal.SIGHUP):  # end as Ctrl-C does: nothing of this check stays behind
        signal.signal(s, lambda n, _: sys.exit(128 + n))
    sys.exit(0 if which() else 1)
