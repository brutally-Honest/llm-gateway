#!/usr/bin/env python3
"""Upgrades the gateway installed on this machine to the build of this checkout, and checks it.

    python3 docs/manual-checks/upgrade-check.py
    python3 docs/manual-checks/upgrade-check.py --copy-first

With --copy-first it first upgrades a copy of the store and compares it (store-shrink-check.py), and
goes on to the real gateway only when every check of the copy passes. It asks once, for both.

The same command on Linux and macOS. It copies the store first, asks once before it changes
anything, and never deletes or moves the store or the copy. When something fails, or you press
Ctrl+C, after the gateway was stopped, it starts a gateway again, says which version runs, and
prints the steps back to the copy. Its output has no prompt, answer or account of yours.

Exit status: 0 all checks passed, 1 a check failed, 2 stopped before anything was changed,
130 ended by Ctrl+C.
"""
import base64
import calendar
import collections
import ctypes
import errno
import fcntl
import json
import os
import pathlib
import platform
import plistlib
import re
import secrets
import select
import shlex
import shutil
import signal
import sqlite3
import stat
import subprocess
import sys
import tempfile
import termios
import time

HOME = pathlib.Path.home()
REPO = pathlib.Path(__file__).resolve().parents[2]
NEEDED = ("#check-service", "#check-listeners", "#check-identity")  # the doctor checks of a gateway that runs
INSTALLED = HOME / ".local/bin/gateway"
SYSTEM_PATH = "/usr/bin:/bin:/usr/sbin:/sbin"  # where the system's own tools are, whatever the shell says
GB = 1 << 30
SPARE = 2 * GB        # free space that must be left beside the copy
FLOOR = GB            # a copy ends when less than this is left on the disk
STOP_WAIT = 120       # seconds for the stopped gateway to be gone
START_WAIT = 90       # and for a started one to answer, not counting the upgrade of its store
UPGRADE_WAIT = 4 * 60 * 60  # the longest an install or a start may take with the upgrade of a large store
CLAUDE_WAIT = 30 * 60
PROMPT_WAIT = 20 * 60  # for you to send a prompt
QUIET_WAIT = 90       # for the rest of its session to arrive


ENDING = (signal.SIGINT, signal.SIGTERM, signal.SIGHUP, signal.SIGQUIT)


class Stop(Exception):
    """Something is wrong; the text says what."""


class Interrupted(BaseException):
    """Ctrl+C, a closed terminal, or a request to end."""


class Signals:
    """Turns a signal into Interrupted, but never inside held()."""

    def __init__(self):
        self.holding = self.pending = self.fired = False

    def listen(self):
        for s in ENDING:
            signal.signal(s, self.got)

    def got(self, *_):
        if self.fired:
            return  # it is ending already: a second Ctrl+C must not stop the clearing up
        self.pending = True
        if self.holding:
            say("  (this step must not be cut off; the script ends when it is done)")
            return
        self.fired = True
        raise Interrupted

    def ignore(self):
        """Nothing may end what comes next: it starts the gateway again."""
        for s in ENDING:
            signal.signal(s, signal.SIG_IGN)

    def __enter__(self):
        self.holding = True

    def __exit__(self, *_):
        self.holding = False
        if self.pending:
            self.fired = True
            raise Interrupted


signals = Signals()


def say(text=""):
    try:
        print(text, flush=True)
    except (OSError, RuntimeError, ValueError):
        pass  # the terminal is gone (or a signal came inside print); the gateway matters more


def size(n):
    return f"{n / GB:.1f} GB" if n >= GB else f"{n / (1 << 20):.0f} MB"


def line_of(*args):
    return " ".join(shlex.quote(str(a)) for a in args)


def tool(name):
    """The system's own program of that name."""
    path = shutil.which(name, path=SYSTEM_PATH)
    if not path:
        raise Stop(f"{name} was not found in {SYSTEM_PATH}")
    return path


def child_env():
    """The environment without what would point a gateway somewhere else than its login service."""
    env = {k: v for k, v in os.environ.items()
           if not k.startswith(("GATEWAY_", "ANTHROPIC_", "CLAUDE_CODE_")) and k not in ("CLAUDECODE", "XDG_DATA_HOME")}
    env["LC_ALL"] = "C"
    return env


Done = collections.namedtuple("Done", "code out err")


def run(args, timeout=120, show=False, env=None, cwd=None):
    """Runs a program without a shell, and out of reach of the terminal's Ctrl+C. When this script is
    interrupted, the program is ended too."""
    with tempfile.TemporaryFile() as out, tempfile.TemporaryFile() as err:
        p = subprocess.Popen([str(a) for a in args], stdin=subprocess.DEVNULL, stdout=None if show else out,
                             stderr=None if show else err, env=env or child_env(), cwd=cwd, start_new_session=True)
        try:
            p.wait(timeout)
        except BaseException as e:
            try:
                os.killpg(p.pid, signal.SIGKILL)
            except OSError:
                pass
            p.wait()
            if isinstance(e, subprocess.TimeoutExpired):
                return Done(-1, "", f"no answer after {timeout} s")
            raise
        out.seek(0)
        err.seek(0)
        return Done(p.returncode, out.read().decode(errors="replace"), err.read().decode(errors="replace"))


def run_script(args):
    """Runs a script that cleans up after itself, with its output shown. When this one is interrupted,
    it is asked to end the same way and waited for."""
    p = subprocess.Popen([str(a) for a in args], stdin=subprocess.DEVNULL, env=child_env(), start_new_session=True)
    try:
        return p.wait()
    except BaseException:
        p.send_signal(signal.SIGINT)
        try:
            p.wait(5 * 60)
        except subprocess.TimeoutExpired:
            os.killpg(p.pid, signal.SIGKILL)
            p.wait()
        raise


def upgrading(store):
    """A gateway holds a lock on the store's folder while it upgrades the store."""
    try:
        fd = os.open(store, os.O_RDONLY)
    except OSError:
        return False
    try:
        fcntl.flock(fd, fcntl.LOCK_SH | fcntl.LOCK_NB)
        return False
    except BlockingIOError:
        return True
    except OSError:
        return False
    finally:
        os.close(fd)  # ends the lock, when it was given


def schema_of(store):
    """The version of the store's database; None when it cannot be read."""
    try:
        return ask_db(store, "PRAGMA user_version")[0][0]
    except (OSError, sqlite3.Error):
        return None


# --- the login service --------------------------------------------------------------------


class Service:
    """What both systems share. A process is known by its number and its start time."""

    def started(self, pid):
        """When the process with this number started; "" when there is none."""
        return run([tool("ps"), "-o", "lstart=", "-p", str(pid)]).out.strip() if pid else ""

    def process(self):
        pid = self.pid()
        return (pid, self.started(pid)) if pid else (0, "")

    def alive(self, process):
        return bool(process[0]) and self.started(process[0]) == process[1]

    def gone(self, process):
        """The process has ended, and the system runs no other in its place."""
        return not self.alive(process) and self.pid() == 0

    def wait_gone(self, process, limit):
        deadline = time.monotonic() + limit
        while not self.gone(process):
            if time.monotonic() > deadline:
                return False
            time.sleep(0.5)
        return True


class Systemd(Service):
    unit = "llm-gateway.service"

    def ctl(self, *args, timeout=120):
        return run([tool("systemctl"), "--user", *args], timeout)

    def pid(self):
        out = self.ctl("show", "-p", "MainPID", "--value", self.unit).out.strip()
        return int(out) if out.isdigit() else 0

    def command(self, pid):
        """The program and arguments of the running gateway."""
        return pathlib.Path(f"/proc/{pid}/cmdline").read_bytes().decode().split("\0")[:-1]

    def open_files(self, pid):
        out = set()
        for fd in pathlib.Path(f"/proc/{pid}/fd").iterdir():
            try:
                out.add(os.readlink(fd))
            except OSError:
                pass  # closed since
        return out

    def holders(self, db):
        """The processes of this user that have the database open."""
        out = []
        for p in pathlib.Path("/proc").iterdir():
            if p.name.isdigit():
                try:
                    if any(f.startswith(str(db)) for f in self.open_files(p.name)):
                        out.append(int(p.name))
                except OSError:
                    pass  # gone, or not ours
        return out

    def stop(self):
        self.ctl("stop", self.unit, timeout=STOP_WAIT)

    def start(self):
        return self.ctl("start", self.unit).code == 0

    def start_line(self):
        return line_of(tool("systemctl"), "--user", "start", self.unit)

    def stop_line(self):
        return line_of(tool("systemctl"), "--user", "stop", self.unit)


def unescape(path):
    """lsof prints the bytes of a letter outside ASCII as \\xNN."""
    return re.sub(rb"\\x([0-9a-f]{2})", lambda m: bytes([int(m.group(1), 16)]), os.fsencode(path)).decode(errors="surrogateescape")


class Launchd(Service):
    label = "dev.llm-gateway"

    def __init__(self):
        self.domain = f"gui/{os.getuid()}"
        self.target = f"{self.domain}/{self.label}"
        self.plist = HOME / "Library/LaunchAgents" / (self.label + ".plist")

    def ctl(self, *args, timeout=120):
        return run([tool("launchctl"), *args], timeout)

    def loaded(self):
        return self.ctl("print", self.target).code == 0

    def pid(self):
        m = re.search(r"^\s*pid = (\d+)\s*$", self.ctl("print", self.target).out, re.M)
        return int(m.group(1)) if m else 0

    def gone(self, process):
        # bootout returns early: the job is gone only when launchd no longer knows it.
        return not self.alive(process) and not self.loaded()

    def command(self, pid):
        with open(self.plist, "rb") as f:
            return plistlib.load(f)["ProgramArguments"]

    def open_files(self, pid):
        # -n and -P: no names are looked up for its network connections. -w: no warnings.
        done = run([tool("lsof"), "-w", "-nP", "-a", "-p", str(pid), "-Fn"])
        if done.code == -1:
            raise Stop("lsof could not say which files the gateway has open: " + done.err)
        return {unescape(x[1:]) for x in done.out.splitlines() if x.startswith("n/")}

    def holders(self, db):
        files = [f for f in (f"{db}", f"{db}-wal", f"{db}-shm") if os.path.exists(f)]
        done = run([tool("lsof"), "-w", "-nP", "-t", "--", *files])
        # lsof says 1 both for "nobody" and for an error; an error has a text.
        if done.code == -1 or (done.code and done.err.strip()):
            raise Stop("lsof could not say who uses the store: " + done.err.strip()[:200])
        return [int(x) for x in done.out.split()]

    def stop(self):
        self.ctl("bootout", self.target)

    def start(self):
        for _ in range(30):  # launchd refuses while it is still removing the old job
            if self.loaded():
                return self.pid() != 0 or self.ctl("kickstart", self.target).code == 0
            if self.ctl("bootstrap", self.domain, str(self.plist)).code == 0:
                return True
            time.sleep(1)
        return False

    def start_line(self):
        if self.loaded():
            return line_of(tool("launchctl"), "kickstart", "-k", self.target)
        return line_of(tool("launchctl"), "bootstrap", self.domain, self.plist)

    def stop_line(self):
        return line_of(tool("launchctl"), "bootout", self.target)


# --- the copy -----------------------------------------------------------------------------


def scan(root):
    """Every entry under root: its path from root, and (kind, size, time of the last change)."""
    out = {}
    for folder, dirs, files in os.walk(root, onerror=raise_it):
        for name in dirs + files:
            path = os.path.join(folder, name)
            st = os.lstat(path)
            rel = os.path.relpath(path, root)
            if stat.S_ISDIR(st.st_mode):
                out[rel] = ("dir", 0, 0)
            elif stat.S_ISREG(st.st_mode):
                out[rel] = ("file", st.st_size, st.st_mtime_ns)
            else:
                raise Stop(f"the store holds {path}, which is neither a file nor a folder; it cannot be copied safely")
    return out


def raise_it(e):
    raise e


def total(entries, under=""):
    """How many files there are, and their size."""
    sizes = [v[1] for k, v in entries.items() if v[0] == "file" and k.startswith(under)]
    return len(sizes), sum(sizes)


def free_space(path):
    return shutil.disk_usage(path).free


def clone(src, dst):
    """Makes dst a copy-on-write clone of src. False when the file system has none."""
    if sys.platform == "darwin":
        libc = ctypes.CDLL(None, use_errno=True)
        return libc.clonefile(os.fsencode(src), os.fsencode(dst), 0) == 0
    with open(src, "rb") as a, open(dst, "xb") as b:
        try:
            fcntl.ioctl(b.fileno(), 0x40049409, a.fileno())  # FICLONE
            return True
        except OSError:
            pass
    os.unlink(dst)  # the empty file made a moment ago
    return False


class Copier:
    """Copies a folder of files into an empty one."""

    def __init__(self, src, dst, entries):
        self.src, self.dst, self.entries = src, dst, entries
        self.size, self.done, self.told, self.measured = total(entries)[1], 0, time.monotonic(), 0
        self.clones = True

    def count(self, n):
        self.done += n
        self.measured += n
        if self.measured >= 64 << 20:
            self.measured = 0
            self.room()
        if time.monotonic() - self.told > 5:
            self.told = time.monotonic()
            say(f"  {size(self.done)} of {size(self.size)}")

    def room(self):
        if free_space(self.dst) < FLOOR:
            raise Stop(f"less than {size(FLOOR)} is left on the disk")

    def file(self, src, dst):
        if self.clones:
            self.clones = clone(src, dst)
            if self.clones:
                shutil.copystat(src, dst)
                return
        with open(src, "rb") as a, open(dst, "xb") as b:
            while block := a.read(4 << 20):
                b.write(block)
                self.count(len(block))
            b.flush()
            os.fsync(b.fileno())
        shutil.copystat(src, dst)

    def run(self):
        self.room()
        folders = [k for k, v in self.entries.items() if v[0] == "dir"]
        for rel in sorted(folders):
            os.mkdir(os.path.join(self.dst, rel), 0o700)
        for rel, v in self.entries.items():
            if v[0] == "file":
                self.file(os.path.join(self.src, rel), os.path.join(self.dst, rel))
        for rel in sorted(folders, reverse=True):
            shutil.copystat(os.path.join(self.src, rel), os.path.join(self.dst, rel))
        os.sync()


def new_folder(wanted):
    """Makes the folder, or the next free name; one that exists is never touched."""
    for n in range(1, 1000):
        path = wanted if n == 1 else wanted.with_name(f"{wanted.name}-{n}")
        if os.path.lexists(program_of(path)) or os.path.lexists(steps_of(path)):
            continue
        try:
            os.mkdir(path, 0o700)
            return path
        except FileExistsError:
            continue
    raise Stop(f"{wanted} and 998 names after it are taken")


def program_of(backup):
    """Where the old gateway program is kept, beside the copy of the store."""
    return backup.with_name(backup.name + "-program")


def steps_of(backup):
    """Where the lines that go back to the copy are written, beside it."""
    return backup.with_name(backup.name + "-way-back.txt")


def kinds(entries):
    return {k: v[:2] for k, v in entries.items()}


def reader(folder):
    """The database of a store, opened so that nothing can be written to it."""
    db = sqlite3.connect((folder / "gateway.db").as_uri() + "?mode=ro", uri=True, timeout=30)
    db.set_progress_handler(lambda: 0, 100000)  # lets Ctrl+C in during a long check
    return db


def ask_db(folder, question, args=()):
    db = reader(folder)
    try:
        return db.execute(question, args).fetchall()
    except sqlite3.OperationalError:
        if signals.fired:
            raise Interrupted from None
        raise
    finally:
        db.close()


COUNTS = """SELECT (SELECT count(*) FROM exchanges),
  (SELECT count(*) FROM (SELECT principal_id, client, session_key FROM exchanges WHERE session_key IS NOT NULL
   UNION SELECT principal_id, client, session_key FROM hook_events))"""

# The newest session with a model call and a prompt. A client window that was opened and closed again
# has a call but no turn, rightly, so it says nothing about the upgrade. The prompt is read from the
# hooks in the copy, never from the gateway that is being checked.
WITH_PROMPT = """SELECT e.principal_id, e.client, e.session_key FROM exchanges e WHERE e.session_key IS NOT NULL
  AND EXISTS (SELECT 1 FROM hook_events h WHERE h.principal_id = e.principal_id AND h.client = e.client
   AND h.session_key = e.session_key AND h.phase = 'prompt')
  ORDER BY e.started_at DESC LIMIT 1"""


# --- the user's settings file ---------------------------------------------------------------


def read_or_none(path):
    try:
        return path.read_bytes()
    except FileNotFoundError:
        return None


def ours(hook):
    """A hook entry that install made: it runs `gateway app-hook`."""
    if not isinstance(hook, dict) or hook.get("type") != "command":
        return False
    try:
        words = shlex.split(str(hook.get("command")))
    except ValueError:
        return False
    return len(words) > 1 and os.path.basename(words[0]) == "gateway" and words[1] == "app-hook"


def without_ours(data):
    """The settings without the gateway's hooks, and without the lists that empties. Order counts."""
    if data is None:
        return []
    doc = json.loads(data) if data.strip() else {}
    if isinstance(doc, dict) and isinstance(doc.get("hooks"), dict):
        events = {}
        for event, groups in doc["hooks"].items():
            kept = []
            for g in groups if isinstance(groups, list) else [groups]:
                if isinstance(g, dict) and isinstance(g.get("hooks"), list) and any(ours(h) for h in g["hooks"]):
                    g = {**g, "hooks": [h for h in g["hooks"] if not ours(h)]}
                    if not g["hooks"]:
                        continue
                kept.append(g)
            if kept:
                events[event] = kept
        doc = {**doc, "hooks": events}
        if not events:
            del doc["hooks"]
    return list(json.loads(json.dumps(doc), object_pairs_hook=list))


def has_ours(data):
    return data is not None and b"app-hook" in data


# --- the check ------------------------------------------------------------------------------


class Check:
    def __init__(self, service, copy_first=False):
        self.service, self.copy_first = service, copy_first
        self.failed = self.skipped = 0
        self.stopped = self.install_began = self.copied = self.closing = False
        self.old = (0, "")
        self.store = self.config = self.backup = self.built = self.settings = None
        self.steps = ""
        self.old_version = self.new_version = "unknown"
        self.settings_before = {}

    def line(self, ok, name, detail=""):
        self.failed += not ok
        say(("pass  " if ok else "FAIL  ") + name + (": " + detail if detail else ""))
        return ok

    # What a gateway says about itself.

    def version(self, binary):
        words = run([binary, "--version"], 20).out.split()
        return words[-1] if words else "unknown"

    def ask(self, binary, *args, timeout=300):
        """The JSON answer of a read command, always about the store that is upgraded."""
        env = {**child_env(), "GATEWAY_CAPTURE_DIR": str(self.store)}
        done = run([binary, args[0], "-config", self.config, *args[1:]], timeout, env=env)
        try:
            doc = json.loads(done.out)
        except ValueError:
            raise Stop(f"gateway {args[0]} gave no answer: {done.err.strip()[-200:]}") from None
        if "error" in doc:
            raise Stop(f"gateway {args[0]}: {doc['error'].get('code')}: {doc['error'].get('message')}")
        return doc

    def doctor(self, binary=INSTALLED):
        """The failed checks of gateway doctor, by name; None when it does not answer."""
        try:
            doc = json.loads(run([binary, "doctor", "--json"], 60).out)
            return [c for c in doc["checks"] if c["level"] == "fail"]
        except (ValueError, KeyError, OSError):
            return None

    def answers(self, limit=0):
        """Waits until the gateway of the login service runs and answers on every address. While it
        upgrades its store it cannot answer, and that time does not count."""
        began = time.monotonic()
        deadline, told = began + limit, False
        while True:
            bad = self.doctor()
            if self.service.pid() and bad is not None and not [c for c in bad if c["link"].endswith(NEEDED)]:
                return True
            now = time.monotonic()
            if self.store and now - began < UPGRADE_WAIT and upgrading(self.store):
                deadline = max(deadline, now + START_WAIT)
                if not told:
                    told = True
                    say("  the gateway is upgrading its store; waiting until that is done")
            elif now >= deadline:
                return False
            time.sleep(1)

    # The steps.

    def look(self):
        """Finds everything out that can be found out without a change."""
        if not sys.stdin.isatty() or not sys.stdout.isatty():
            raise Stop("run this in a terminal, with nothing piped in or out: a pipe that ends would cut off the install")
        if os.geteuid() == 0:
            raise Stop("do not run this as root: the gateway is a service of your own user")
        if os.environ.get("CLAUDECODE"):
            raise Stop("this runs inside a Claude Code session, which the upgrade would cut off; use a plain terminal")
        self.go = shutil.which("go")
        if not self.go:
            raise Stop("go is not installed: https://go.dev/doc/install")
        self.start_line = self.service.start_line()
        self.old = self.service.process()
        if not self.old[0]:
            raise Stop("the gateway's login service does not run. Start it first: " + self.start_line)
        command = self.service.command(self.old[0])
        if not os.path.exists(INSTALLED) or not os.path.samefile(command[0], INSTALLED):
            raise Stop(f"the service runs {command[0]}, not {INSTALLED}; this script only upgrades what `gateway install` made")
        if "-config" not in command[:-1]:
            raise Stop("the service's command names no config file")
        self.config = command[command.index("-config") + 1]
        self.old_version = self.version(INSTALLED)
        self.store = self.find_store(self.old[0])
        for p in (self.store / "gateway.db", self.store / "blobs"):
            if p.is_symlink():
                raise Stop(f"{p} is a link; this script does not copy through links")
        self.need_room()

    def find_store(self, pid):
        """The folder of the database the running gateway has open: no guess from a config."""
        found = {os.path.dirname(f) for f in self.service.open_files(pid) if os.path.basename(f) == "gateway.db"}
        if len(found) != 1:
            raise Stop(f"the running gateway has {len(found)} stores open, not one; is capture on?")
        store = pathlib.Path(found.pop())
        if not (store / "gateway.db").is_file():
            raise Stop(f"the running gateway has a store open that is not at {store}")
        return store

    def need_room(self):
        need, free = total(self.entries())[1] + SPARE, free_space(HOME)
        if free < need:
            raise Stop(f"not enough room in {HOME}: the copy needs {size(need - SPARE)} and {size(SPARE)} must stay free, "
                       f"but only {size(free)} is free")
        if free_space(self.store) < SPARE:
            raise Stop(f"less than {size(SPARE)} is free where the store is, {self.store}")

    def entries(self):
        for _ in range(5):
            try:
                return scan(self.store)
            except FileNotFoundError:
                continue  # the running gateway removed a file meanwhile
        return scan(self.store)

    def claudes(self):
        """The processes of `claude` that send their calls to the gateway: (number, terminal)."""
        out = []
        for x in run([tool("ps"), "-axww", "-o", "pid=,uid=,tty=,command="]).out.splitlines():
            part = x.split(None, 3)
            if len(part) == 4 and part[1] == str(os.getuid()) and "--settings" in part[3] and "llm-gateway/" in part[3]:
                out.append((int(part[0]), part[2]))
        return out

    def explain(self):
        n, amount = total(self.entries())
        first = ("  First it upgrades a COPY of the store and compares what reads from it, while the gateway\n"
                 "  goes on as it is. Only when all of that passes does it go on:\n" if self.copy_first else "")
        say(f"This upgrades the gateway on this machine from {self.old_version} to the build of {REPO}.\n\n"
            f"{first}"
            f"  1. It builds the new gateway.\n"
            f"  2. It stops the gateway and copies the store, {size(amount)} in {n} files, from\n"
            f"       {self.store}\n     to {self.wanted()} (or the next free name).\n"
            f"  3. It installs the new gateway and turns on the recording of Claude app sessions, which\n"
            f"     adds hooks to your Claude settings file.\n"
            f"  4. It checks the result, and asks you for two short prompts.\n\n"
            f"The gateway is down from step 2 until the store is upgraded in step 3, which can take some\n"
            f"minutes. Claude cannot work through it then, so close every `claude` first. After this,\n"
            f"{self.old_version} can no longer open the store; the copy is the way back.")
        for pid, tty in self.claudes():
            say(f"  still open: claude, process {pid}, terminal {tty}")

    def wanted(self):
        return HOME / ("llm-gateway-backup-" + re.sub(r"[^\w.-]", "-", self.old_version))

    def wait_for_claudes(self):
        deadline, told = time.monotonic() + CLAUDE_WAIT, None
        while found := self.claudes():
            if found != told:
                told = found
                say("Waiting until these are closed (Ctrl+C ends this script, nothing is changed yet):\n" +
                    "\n".join(f"  claude, process {pid}, terminal {tty}" for pid, tty in found))
            if time.monotonic() > deadline:
                raise Stop("a claude that runs through the gateway is still open")
            time.sleep(1)

    def build(self, work):
        done = run(["git", "describe", "--tags", "--always", "--dirty"], cwd=REPO) if shutil.which("git") else Done(1, "", "")
        version = done.out.strip() if done.code == 0 and done.out.strip() else "dev"
        self.built = work / "gateway"
        env = {**child_env(), "CGO_ENABLED": "0"}
        if run([self.go, "build", "-trimpath", "-ldflags", "-X main.version=" + version, "-o", self.built, "./cmd/gateway"],
               1800, show=True, env=env, cwd=REPO).code:
            raise Stop("the build failed")
        self.new_version = self.version(self.built)
        if self.new_version == "unknown":
            raise Stop("the new gateway does not run")
        # A build older than the store could never open it.
        try:
            self.ask(self.built, "sessions", "--since", "1d", "--limit", "1", "--json")
        except Stop as e:
            if "store_old_schema" not in str(e):
                raise

    def remember(self):
        """What must be the same after the upgrade."""
        folder = pathlib.Path(os.environ.get("CLAUDE_CONFIG_DIR") or HOME / ".claude")
        files = {folder / "settings.json"}
        if recorded := self.recorded_settings():
            files.add(recorded)
        self.settings_before = {f: read_or_none(f) for f in files}

    def recorded_settings(self):
        """The settings file install put the app hooks in, from its own record."""
        try:
            state = json.loads((pathlib.Path(self.config).parent / "install-state.json").read_text())
            return pathlib.Path(state["app_sessions"]["file"])
        except (OSError, ValueError, KeyError, TypeError):
            return None

    def stop_gateway(self):
        signal.signal(signal.SIGTSTP, signal.SIG_IGN)  # Ctrl+Z would leave everything stopped
        self.stopped = True  # first, so that whatever happens next starts it again
        self.service.stop()
        if not self.service.wait_gone(self.old, STOP_WAIT):
            raise Stop(f"the gateway, process {self.old[0]}, did not end in {STOP_WAIT} seconds")
        if others := self.service.holders(self.store / "gateway.db"):
            raise Stop("another program uses the store: process " + ", ".join(map(str, others)))

    def copy(self):
        self.need_room()  # it may have grown while the gateway still ran
        entries = scan(self.store)
        self.backup = new_folder(self.wanted())
        say(f"  to {self.backup}")
        copier = Copier(self.store, self.backup, entries)
        copier.run()
        shutil.copystat(self.store, self.backup)
        shutil.copy2(INSTALLED, program_of(self.backup))
        say("  copy-on-write clone" if copier.clones else "  plain copy")
        if scan(self.store) != entries:
            raise Stop("the store changed while it was copied")
        # integrity_check does not notice a missing gateway.db-wal, so every file is compared.
        if kinds(scan(self.backup)) != kinds(entries):
            raise Stop("the copy has not the same files with the same sizes as the store")
        a, b = total(entries, "blobs" + os.sep), total(scan(self.backup), "blobs" + os.sep)
        if a != b:
            raise Stop(f"the copy has {b[0]} blob files with {b[1]} bytes, the store {a[0]} with {a[1]}")
        self.line(True, "the copy has every blob file", f"{b[0]} files, {size(b[1])}")
        say("  checking the database of the copy; a large one takes minutes")
        found = ask_db(self.backup, "PRAGMA integrity_check")
        if found != [("ok",)]:
            raise Stop("the copy's database is damaged: PRAGMA integrity_check does not say ok")
        if self.version(program_of(self.backup)) != self.old_version:
            raise Stop(f"the saved program of {self.old_version} does not run")
        self.steps = self.way_back()
        with open(steps_of(self.backup), "x", encoding="utf-8") as f:
            f.write(self.steps + "\n")
        os.sync()
        self.copied = True
        self.line(True, "the copy's database is whole", "integrity_check says ok")

    def install(self):
        """Runs install; Ctrl+C waits until it is done, since half an install helps nobody."""
        with signals:
            self.install_began = True
            # The install upgrades the store itself, which can take long.
            return run([self.built, "install", "--yes", "--app-sessions"], UPGRADE_WAIT, show=True).code

    def check_install(self):
        self.line(self.answers(START_WAIT), "the new gateway answers")
        bad = self.doctor()
        self.line(bad == [], "gateway doctor", "every required check passes" if bad == [] else
                  "no answer" if bad is None else "; ".join(f"{c['name']}: {c['detail']}" for c in bad))
        self.line(self.version(INSTALLED) == self.new_version, "the installed gateway is this build", self.version(INSTALLED))
        pid = self.service.pid()
        self.line(bool(pid) and self.find_store(pid) == self.store, "it uses the same store")
        self.settings = self.recorded_settings()
        if self.line(self.settings in self.settings_before, "install names the settings file it changed", str(self.settings)):
            before, after = self.settings_before[self.settings], read_or_none(self.settings)
            try:
                same = has_ours(after) and without_ours(before) == without_ours(after)
            except (ValueError, TypeError):  # not JSON, or not an object
                same = False
            self.line(same, "your settings file differs only by the gateway's hooks")

    def check_again(self):
        before = self.service.process()
        code = self.install()
        self.line(code == 0 and before[0] != 0 and self.service.process() == before,
                  "a second install restarts nothing", f"process {before[0]}")

    def check_store(self):
        calls, sessions = ask_db(self.backup, COUNTS)[0]
        now_calls, now_sessions = ask_db(self.store, COUNTS)[0]
        # With capture.keep_days set, the gateway itself removes calls older than that.
        keep = re.search(r"^\s*keep_days:\s*(\d+)", pathlib.Path(self.config).read_text(), re.M)
        days = int(keep.group(1)) if keep else 0
        since = int((time.time() - (days - 1) * 86400) * 1e9) if days else 0
        old = {r[0] for r in ask_db(self.backup, "SELECT request_id FROM exchanges WHERE started_at >= ?", (since,))}
        lost = old - {r[0] for r in ask_db(self.store, "SELECT request_id FROM exchanges")}
        self.line(not lost and (days or now_calls >= calls), "every call is there", f"{calls} before, {now_calls} now, {len(lost)} lost" +
                  (f"; capture.keep_days {days} removes older ones" if days else ""))
        self.line(bool(days) or now_sessions >= sessions, "every session is there", f"{sessions} before, {now_sessions} now")
        last = ask_db(self.backup, WITH_PROMPT)
        if not last:
            say("skip  an old session opens: there was none with a prompt")
            return
        try:
            turns = self.ask(INSTALLED, "turns", id_of(last[0]), "--json")["items"]
            self.line(len(turns) > 0, "an old session opens", f"{len(turns)} turns")
        except Stop as e:
            self.line(False, "an old session opens", str(e))

    # The two prompts.

    def prompt(self, where, source):
        word = secrets.choice(["apple", "cherry", "lemon", "mango", "olive", "peach", "plum", "quince"]) + str(secrets.randbelow(9000) + 1000)
        say(f"\nSend this prompt {where}:\n\n    Reply with only this word: {word}\n\nThen wait here. Press Enter to skip it.")
        if sys.stdin.isatty():
            termios.tcflush(sys.stdin, termios.TCIFLUSH)  # an Enter from before is not an answer
        since = time.time()
        found = self.find_prompt(word, since)
        if found is None:
            self.skipped += 1
            say(f"skip  the {source} session")
            return
        deadline = time.monotonic() + QUIET_WAIT
        while not self.whole(found) and time.monotonic() < deadline:
            time.sleep(2)
            found = self.sessions_with(word, since) or found
        self.check_prompt(found, word, source)

    def sessions_with(self, word, since):
        """The new sessions that hold the word in a prompt: (list row, export, turns)."""
        out = []
        for row in self.ask(INSTALLED, "sessions", "--since", "2d", "--limit", "20", "--json")["items"]:
            if seconds(row["last_at"]) < since - 5:
                continue
            doc = self.ask(INSTALLED, "export", "-format", "json", "-json", row["id"])
            if turns := [t for t in doc["session"]["turns"] if word in (t.get("prompt") or "")]:
                out.append((row, doc["session"], turns, word))
        return out

    def find_prompt(self, word, since):
        deadline = time.monotonic() + PROMPT_WAIT
        while time.monotonic() < deadline:
            try:
                if found := self.sessions_with(word, since):
                    say("  it is here; waiting for the rest of it")
                    return found
            except Stop as e:
                self.line(False, "the store can be read", str(e))
                return None
            if enter_pressed(2):
                return None
        say("  nothing came")
        return None

    @staticmethod
    def whole(found):
        _, session, turns, word = found[0]
        cost = session["overview"]["tokens"]["cost"]
        return word in (turns[0].get("answer") or "") and bool(turns[0].get("answer_call")) and cost["priced"] > 0

    def check_prompt(self, found, word, source):
        row, session, turns, _ = found[0]
        o = session["overview"]
        principal, client, key = json_id(row["id"])
        calls = ask_db(self.store, "SELECT origin, response_id FROM exchanges WHERE principal_id = ? AND client = ? AND session_key = ?",
                       (principal, client, key))
        ids = [r[1] for r in calls if r[1]]
        self.line(len(found) == 1 and len(turns) == 1 and len(calls) > 0 and len(ids) == len(set(ids)), f"{source}: recorded once",
                  f"{len(found)} session, {len(turns)} prompt, {len(calls)} calls, {len(ids) - len(set(ids))} twice")
        self.line(word in (turns[0].get("answer") or ""), f"{source}: the answer is there")
        t = o["tokens"]
        self.line((number(t["input"]) + number(t["cache_read"]) + number(t["cache_write"])) > 0 and number(t["output"]) > 0,
                  f"{source}: tokens", f"{number(t['input'])} in, {number(t['output'])} out")
        c = t["cost"]
        self.line(c["priced"] > 0, f"{source}: cost", f"${c['usd']} at list prices" +
                  (f"; {c['no_price']} calls of a model without a known price" if c["no_price"] else ""))
        origin = {"terminal": "proxy", "app": "session_file"}[source]
        self.line((row.get("source") or "terminal") == source and {r[0] for r in calls} == {origin}, f"{source}: the source is right",
                  f"{row.get('source') or 'terminal'}, calls from {', '.join(sorted({r[0] for r in calls})) or 'nowhere'}")

    # When it went wrong.

    def recover(self):
        """Starts a gateway again and says which. Nothing can interrupt it."""
        signals.ignore()
        if not self.stopped:
            say("Nothing was changed: the gateway was not stopped.")
            return
        say("\nMaking sure that a gateway runs ...")
        try:
            self.start_again()
        except Exception as e:  # whatever it is, the lines below must be printed
            say(f"It is not known whether a gateway runs ({e}). Start it with\n  {self.start_line}")
        if not self.install_began:
            say(f"The store is as it was, at {self.store}")
        elif self.never_ran():
            say(f"The new gateway was not installed, so there is nothing to go back from. The store is as it was, at {self.store}")
        elif self.copied:
            if self.program_is_old():
                say("The store was upgraded, but the new program was not installed: the gateway from before\n"
                    "cannot open it. Run this script again, or go back with the lines below.")
                self.steps = self.way_back(program_is_old=True)
                try:
                    steps_of(self.backup).write_text(self.steps + "\n", encoding="utf-8")
                except OSError:
                    pass  # they are printed here
            say("\n" + self.steps)

    def program_is_old(self):
        try:
            return INSTALLED.read_bytes() == program_of(self.backup).read_bytes() != self.built.read_bytes()
        except (OSError, AttributeError):
            return False

    def never_ran(self):
        """The program is still the old one and the store still has its old form: install upgrades the
        store before it writes the program."""
        return self.program_is_old() and schema_of(self.store) == schema_of(self.backup)

    def start_again(self):
        if not self.install_began:
            self.service.stop()  # when the first one was cut off
        if not self.install_began and not self.service.wait_gone(self.old, STOP_WAIT) and self.service.alive(self.old):
            say(f"The old gateway {self.old_version}, process {self.old[0]}, still runs: it was asked to stop and has not.\n"
                f"Nothing was installed. When that process has ended, start the gateway with\n  {self.start_line}")
        else:
            up = self.answers()
            if not up:
                self.service.start()
                up = self.answers(START_WAIT)
            version = self.version(INSTALLED)
            say(f"Gateway {version} runs." if up else
                f"NO GATEWAY RUNS. Version {version} is installed and does not answer. Try to start it with\n  {self.service.start_line()}")

    def way_back(self, program_is_old=False):
        aside = self.store.with_name(self.store.name + "-upgraded")
        n = 2
        while os.path.lexists(aside):
            aside, n = self.store.with_name(f"{self.store.name}-upgraded-{n}"), n + 1
        steps = []
        # The new program takes out the hooks it added. The old one cannot open an upgraded store, so
        # when it is still the installed one there is a line for that only if hooks are there.
        added = not any(has_ours(b) for b in self.settings_before.values())
        if added and (not program_is_old or any(has_ours(read_or_none(f)) for f in self.settings_before)):
            steps.append(line_of(INSTALLED, "install", "--yes", "--no-app-sessions"))
        steps += [self.service.stop_line(),
                  f"while {line_of(tool('pgrep'), '-u', os.getuid(), '-x', 'gateway')}; do {tool('sleep')} 1; done",
                  # One line, so that nothing is copied or started when the part before it failed.
                  line_of(tool("mv"), self.store, aside) + " && [ ! -e " + line_of(self.store) + " ] && " +
                  line_of(tool("cp"), "-Rp", self.backup, self.store) + " && " + line_of(program_of(self.backup), "install", "--yes"),
                  line_of(INSTALLED, "doctor")]
        return (f"To go back to {self.old_version} and the copy, close every claude and run these lines one by one.\n"
                f"If one fails, stop there: the copy stays whole, and so does the upgraded store.\n"
                f"Up to {size(total(scan(self.backup))[1])} must be free on the disk. "
                f"What was recorded since the upgrade stays in\n{aside}\n\n  " + "\n  ".join(steps))

    def summary(self):
        try:
            now = self.version(INSTALLED)
        except OSError:
            now = "unknown"
        say(f"\nVersions: {self.old_version} before, {now} now")
        if not self.backup:
            return
        try:
            amount = size(total(scan(self.backup))[1])
        except (OSError, Stop):
            amount = "size unknown"
        say(f"The {'copy' if self.copied else 'UNFINISHED copy'} of the store: {self.backup}, {amount}")
        if self.copied:
            say(f"The lines that go back to it: {steps_of(self.backup)}")
        extra = [p for p in (self.backup, program_of(self.backup), steps_of(self.backup)) if os.path.lexists(p)]
        say(("When you are sure you do not go back to it, remove it with" if self.copied else "Remove it with") +
            "\n  " + line_of(tool("rm"), "-r", *extra))

    def check_copy(self):
        """store-shrink-check.py on a copy of the store. It changes nothing of the real install."""
        say("\nFirst: the check of a copy of the store")
        code = run_script([sys.executable, "-I", REPO / "docs/manual-checks/store-shrink-check.py",
                           "--store", self.store, "--yes"])
        if code == 130:
            raise Interrupted
        if code:
            raise Stop("the check of the copy did not pass, see above; the installed gateway and its store were not touched")
        self.old = self.service.process()  # it may have been started again meanwhile
        if not self.old[0]:
            raise Stop("the gateway's login service does not run any more. Start it first: " + self.start_line)

    def run(self, work):
        self.look()
        self.explain()
        if input("\nGo on? [y/N] ").strip().lower() not in ("y", "yes"):
            raise Stop("you did not say yes")
        if self.copy_first:
            self.check_copy()
        self.wait_for_claudes()
        say("\n[1/7] Building the new gateway")
        self.build(work)
        self.remember()
        self.wait_for_claudes()
        say(f"\n[2/7] Stopping gateway {self.old_version}")
        self.stop_gateway()
        say("\n[3/7] Copying the store")
        self.copy()
        say(f"\n[4/7] Installing gateway {self.new_version}")
        if code := self.install():
            raise Stop(f"gateway install failed with exit status {code}; its output is above")
        self.check_install()
        say("\n[5/7] Installing it again")
        self.check_again()
        say("\n[6/7] Comparing the store with the copy")
        self.check_store()
        say("\n[7/7] Two prompts of yours")
        self.prompt("in a NEW terminal, to a new session started with `claude`", "terminal")
        self.prompt("in the Claude app, to a new local session in the Code tab", "app")


def number(v):
    return (v.get("value") if isinstance(v, dict) else v) or 0


def seconds(text):
    """An RFC 3339 time as seconds. Python before 3.11 does not read the Z or nine digits."""
    return calendar.timegm(time.strptime(text[:19], "%Y-%m-%dT%H:%M:%S"))


def json_id(sid):
    return json.loads(base64.urlsafe_b64decode(sid + "=" * (-len(sid) % 4)))


def id_of(session):
    """The page's id of a session: its principal, client and key."""
    text = json.dumps(list(session), separators=(",", ":"), ensure_ascii=False)
    return base64.urlsafe_b64encode(text.encode()).decode().rstrip("=")


def enter_pressed(wait):
    if not select.select([sys.stdin], [], [], wait)[0]:
        return False
    sys.stdin.readline()  # an input that has ended counts as Enter
    return True


def main():
    if sys.argv[1:] not in ([], ["--copy-first"]):
        print(__doc__)
        return 2
    if sys.platform not in ("linux", "darwin"):
        say(f"This runs on Linux and macOS, not on {platform.system()}.")
        return 2
    check = Check(Launchd() if sys.platform == "darwin" else Systemd(), copy_first=bool(sys.argv[1:]))
    work = pathlib.Path(tempfile.mkdtemp(prefix="llmgw-upgrade-"))
    problem, code = None, 0
    # Two levels, so that a signal while the inner one catches something is caught as well.
    try:
        try:
            signals.listen()
            check.run(work)
        except Exception as e:  # any: a stopped gateway must be started again
            problem = e
        signals.ignore()
    except Interrupted:
        signals.ignore()
        code = 130
    if code:
        say("\nEnded by you.")
    elif problem:
        why = "the disk is full" if getattr(problem, "errno", None) == errno.ENOSPC else str(problem) or type(problem).__name__
        check.failed += 1
        say(f"\n{'FAIL  ' if check.stopped else 'Stopped: '}{why}")
        code = 1 if check.stopped else 2
    elif check.failed:
        code = 1
    if code:
        check.recover()
    shutil.rmtree(work, ignore_errors=True)
    if check.stopped:
        check.summary()
        say("\n" + (f"{check.failed} FAILED" if check.failed else "ENDED EARLY" if code == 130 else
                    "PASS" + (f", {check.skipped} of the 2 prompts skipped" if check.skipped else "")))
    return code


if __name__ == "__main__":
    sys.exit(main())
