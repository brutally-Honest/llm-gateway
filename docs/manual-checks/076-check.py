#!/usr/bin/env python3
"""The human's check of spec 076: one real session in the Code tab of the Claude desktop app.

It builds this checkout, starts a throwaway gateway with its own ports and store, and makes the
folder ~/code-tab-check, whose own settings call the new `gateway app-hook`. You send one prompt in
the app; it waits until the session is quiet, checks what was recorded against Claude's own session
files, and removes everything it made when you press Enter. When a line fails it prints a diagnosis
without any text of the session, and keeps its store and log. It touches neither the installed
gateway nor ~/.claude/settings.json, and runs no other program than go, the build, Python for its
own note of each hook, git for the commit, and on Linux dpkg-query.
"""
import argparse
import base64
import datetime
import hashlib
import json
import os
import pathlib
import platform
import plistlib
import shlex
import shutil
import signal
import socket
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.parse
import urllib.request

REPO = pathlib.Path(__file__).resolve().parents[2]
PROMPT = ("Do these three things, then say done. 1. Make a file note.txt with the word hello in it. "
          "2. Run the command: echo two. 3. Start one subagent (type Explore) that only answers with "
          "the word three.")
EVENTS = ["UserPromptSubmit", "PreToolUse", "PostToolUse", "PostToolUseFailure", "Stop", "StopFailure",
          "SubagentStart", "SubagentStop", "SessionStart", "SessionEnd"]
WAIT_START = 15 * 60  # seconds for you to send the prompt
WAIT_END = 10 * 60    # and for the session to become quiet
QUIET = 10            # no session file has grown for this long
QUIET_QUEUED = 30     # and for this long when a notification was queued last: it may start a turn
COMPARE = 30          # how long a call may still come after that
MARKER = ".made-by-076-check"

# No proxy of the environment: every address here is this machine.
opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
bad = 0


def report(ok, name, detail=""):
    global bad
    bad += not ok
    print(("pass  " if ok else "FAIL  ") + name + (": " + detail if detail else ""), flush=True)


def get(url):
    with opener.open(url, timeout=20) as r:
        return json.load(r)


def free_port():
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


def app_version():
    """The desktop app's version, or "not recorded"."""
    if sys.platform == "darwin":
        for base in (pathlib.Path("/Applications"), pathlib.Path.home() / "Applications"):
            try:
                with open(base / "Claude.app/Contents/Info.plist", "rb") as f:
                    return str(plistlib.load(f)["CFBundleShortVersionString"])
            except (OSError, KeyError, plistlib.InvalidFileException):
                continue
        return "not recorded"
    try:
        out = subprocess.run(["dpkg-query", "-W", "-f=${Version}", "claude-desktop"], capture_output=True, text=True)
    except OSError:
        return "not recorded"
    return out.stdout.strip() if out.returncode == 0 and out.stdout.strip() else "not recorded"


def commit():
    try:
        out = subprocess.run(["git", "rev-parse", "--short", "HEAD"], cwd=REPO, capture_output=True, text=True)
    except OSError:
        return ""
    return " at " + out.stdout.strip() if out.returncode == 0 and out.stdout.strip() else ""


def pick_folder(folder):
    """The folder, emptied of what an earlier run left; the next free name when it holds anything else."""
    for n in range(1, 100):
        f = folder if n == 1 else folder.with_name(f"{folder.name}-{n}")
        if not f.exists():
            return f
        if not f.is_dir() or f.is_symlink():
            continue
        if (f / MARKER).exists():
            for name in ("note.txt", ".claude/settings.local.json", MARKER):
                (f / name).unlink(missing_ok=True)
            if (f / ".claude").is_dir() and not any((f / ".claude").iterdir()):
                (f / ".claude").rmdir()
        if not any(f.iterdir()):
            return f
    sys.exit(f"{folder} and 98 names after it are taken")


def make_folder(folder, binary, api, token, events):
    folder.mkdir(exist_ok=True)
    (folder / MARKER).write_text("")
    command = " ".join([shlex.quote(str(binary)), "app-hook", "-url", shlex.quote(api), "-token-file", shlex.quote(str(token))])
    note = " ".join(shlex.quote(str(x)) for x in (sys.executable, "-I", pathlib.Path(__file__).resolve(), "--note", events))
    hooks = {e: [{"hooks": [{"type": "command", "command": c, "timeout": 5} for c in (command, note)]}] for e in EVENTS}
    (folder / ".claude").mkdir(exist_ok=True)
    (folder / ".claude/settings.local.json").write_text(json.dumps({"hooks": hooks}, indent=2))


def squeeze(text):
    return hashlib.sha256("".join(text.split()).encode()).hexdigest()


def note_hook(path):
    """Runs as a hook: what the event was, never what it said."""
    try:
        o = json.loads(sys.stdin.buffer.read())
        text = o.get("last_assistant_message")
        line = {"at": time.time(), "event": o.get("hook_event_name"), "fields": sorted(o), "agent": o.get("agent_id"),
                "main": o.get("transcript_path"), "sub": o.get("agent_transcript_path"),
                "text": squeeze(text) if isinstance(text, str) else None,
                "there": {k: bool(o.get(k)) and os.path.exists(o[k]) for k in ("transcript_path", "agent_transcript_path")}}
        with open(path, "a", encoding="utf-8") as f:
            f.write(json.dumps(line) + "\n")
    except (OSError, ValueError, TypeError, AttributeError):
        pass
    return 0


def session_lines(path):
    out = []
    for line in path.read_text(encoding="utf-8").splitlines():
        try:
            out.append(json.loads(line))
        except ValueError:
            pass
    return out


class Session:
    """The files Claude wrote for one session, read without the gateway."""

    def __init__(self, key):
        config = pathlib.Path(os.environ.get("CLAUDE_CONFIG_DIR") or pathlib.Path.home() / ".claude")
        self.main = sorted((config / "projects").glob(f"*/{key}.jsonl"))
        self.subs = sorted((config / "projects").glob(f"*/{key}/subagents/agent-*.jsonl"))
        self.files = self.main + self.subs
        self.lines = {p: session_lines(p) for p in self.files}
        self.grew = max((p.stat().st_mtime for p in self.files), default=0)

    def calls(self):
        """By message id: tokens (in, out, cache write, cache read) and who made it."""
        out = {}
        for p in self.files:
            who = "main agent" if p in self.main else "subagent " + p.stem.removeprefix("agent-")[:6]
            mine = {}
            for o in self.lines[p]:
                m = o.get("message") or {}
                if o.get("type") != "assistant" or m.get("model") == "<synthetic>" or o.get("entrypoint") != "claude-desktop":
                    continue
                u = m.get("usage") or {}
                mine[m.get("id")] = tuple(u.get(k) or 0 for k in
                                          ("input_tokens", "output_tokens", "cache_creation_input_tokens", "cache_read_input_tokens"))
            for n, (i, tokens) in enumerate(mine.items(), 1):
                place = "its only call" if len(mine) == 1 else f"call {n} of {len(mine)}" + \
                    (", the first" if n == 1 else ", the last" if n == len(mine) else "")
                out.setdefault(i, (tokens, f"{who}, {place}"))
        return out

    def tools(self):
        """The ids of the main agent's tool calls."""
        return {b.get("id") for p in self.main for o in self.lines[p] if o.get("type") == "assistant"
                for b in (o.get("message") or {}).get("content") or [] if isinstance(b, dict) and b.get("type") == "tool_use"}

    def version(self):
        found = [o["version"] for p in self.files for o in self.lines[p] if o.get("version") and o.get("type") == "assistant"]
        return found[-1] if found else ""

    def ended(self, path):
        """Whether the last line of the conversation in a file ends a turn."""
        last = None
        for o in self.lines[path]:
            if o.get("type") in ("assistant", "user") and o.get("message") and not o.get("isMeta"):
                last = o
        if last is None:
            return False
        if last["type"] == "user":
            return bool(last.get("toolEndsTurn"))
        return (last["message"].get("stop_reason") or "tool_use") != "tool_use"

    def queued(self):
        """Whether the last thing the queue did was to take a notification in."""
        ops = [o.get("operation") for p in self.main for o in self.lines[p] if o.get("type") == "queue-operation"]
        return bool(ops) and ops[-1] == "enqueue"

    def texts(self, path):
        """The hashes of the replies in a file, whole and block by block."""
        out, whole = set(), {}
        for o in self.lines.get(path, []):
            m = o.get("message") or {}
            if o.get("type") != "assistant" or not isinstance(m.get("content"), list):
                continue
            for b in m["content"]:
                if isinstance(b, dict) and b.get("type") == "text":
                    out.add(squeeze(b.get("text", "")))
                    whole[m.get("id")] = whole.get(m.get("id"), "") + b.get("text", "")
        return out | {squeeze(t) for t in whole.values()}


def read_events(path):
    try:
        return session_lines(path)
    except OSError:
        return []


class Stored:
    """The calls the gateway stored of a session, by the provider's message id."""

    def __init__(self, ui, sid):
        self.ui, self.base, self.ids, self.raw = ui, ui + "/api/sessions/" + urllib.parse.quote(sid), {}, {}
        self.view = None

    def read(self):
        self.view = get(self.base + "/view")
        now = call_ids(self.view)
        for i in now:
            if i not in self.ids:
                quoted = self.ui + "/api/exchanges/" + urllib.parse.quote(i)
                self.raw[i] = get(quoted)
                try:
                    self.ids[i] = get(quoted + "/body?part=response").get("id") or i
                except (urllib.error.HTTPError, ValueError, AttributeError):
                    self.ids[i] = i
        return [self.ids[i] for i in now]


def key_of(sid):
    return json.loads(base64.urlsafe_b64decode(sid + "=" * (-len(sid) % 4)))[2]


def wait_for_session(ui, folder, gateway):
    deadline = time.monotonic() + WAIT_START
    while time.monotonic() < deadline:
        if gateway.poll() is not None:
            sys.exit("the throwaway gateway stopped; run this again")
        for s in get(ui + "/api/sessions")["items"]:
            view = get(ui + "/api/sessions/" + urllib.parse.quote(s["id"]) + "/view")
            if os.path.realpath(view["overview"].get("folder_full") or "") == os.path.realpath(folder):
                print("The prompt is here. Waiting until the session is quiet ...", flush=True)
                return s["id"]
        time.sleep(1)
    return None


def wait_until_quiet(sid, stored, events, gateway):
    """Waits until every subagent and every turn has ended and no file grows; then up to COMPARE
    seconds for the last call. Says how long after the last line all calls were there, or None."""
    deadline, said, whole_at, quiet_at = time.monotonic() + WAIT_END, 0.0, None, None
    while True:
        if gateway.poll() is not None:
            sys.exit("the throwaway gateway stopped; run this again")
        files, now = Session(key_of(sid)), time.time()
        have = stored.read()
        want = files.calls()
        whole = bool(want) and set(want) <= set(have)
        whole_at = (whole_at or now) if whole else None
        seen = read_events(events)
        begun = {e["agent"] for e in seen if e.get("event") == "SubagentStart"}
        over = {e["agent"] for e in seen if e.get("event") == "SubagentStop"}
        over |= {p.stem.removeprefix("agent-") for p in files.subs if files.ended(p)}
        busy = begun - over
        ended = bool(files.main) and all(files.ended(p) for p in files.main) and not busy
        rest = now - files.grew
        if ended and rest >= (QUIET_QUEUED if files.queued() else QUIET):
            quiet_at = quiet_at or time.monotonic()
        else:
            quiet_at = None
        if quiet_at and (whole or time.monotonic() - quiet_at > COMPARE):
            return files, max(0.0, whole_at - files.grew) if whole else None
        if time.monotonic() > deadline:
            print("The session did not become quiet; it is compared as it is.", flush=True)
            return files, max(0.0, whole_at - files.grew) if whole else None
        if time.monotonic() - said > 30:
            said = time.monotonic()
            print(f"  {len(want)} calls in Claude's files, {len(set(want) & set(have))} stored"
                  + (f", {len(busy)} subagent(s) at work" if busy else ""), flush=True)
        time.sleep(1)


def check(stored, files, folder, took):
    have = stored.read()
    view = stored.view
    o = view["overview"]
    want = files.calls()

    report(o.get("source") == "app", "hooks: the session came in as one of the app")
    tools = {}
    for turn in view["turns"]:
        for step in turn.get("steps") or []:
            for t in step.get("tools") or []:
                tools[t["id"]] = t["name"]
        for t in turn.get("hook_tools") or []:
            tools[t["id"]] = t["name"]
    asked = files.tools()
    report(bool(asked) and asked <= set(tools), "hooks: tool calls",
           ", ".join(sorted(tools.values())) + ("" if asked <= set(tools) else f"; not shown: {len(asked - set(tools))}"))
    report((folder / "note.txt").exists(), "the prompt's file is there")

    missing = [who for i, (_, who) in want.items() if i not in have]
    twice, unknown = len(have) - len(set(have)), len(set(have) - set(want))
    detail = f"{len(have)} stored, {len(want)} in Claude's session files"
    if took is not None:
        detail += f"; all were there {took:.0f} s after the last line of the files"
    detail += f"; stored twice: {twice}" if twice else ""
    detail += f"; stored but not in the files: {unknown}" if unknown else ""
    detail += "; missing: " + " / ".join(missing) if missing else ""
    report(bool(want) and not missing and not twice and not unknown, "every call recorded once", detail)
    raw = [stored.raw[i] for i in call_ids(view)]
    got = [0, 0, 0, 0]
    for x in raw:
        u = x.get("usage") or {}
        for i, k in enumerate(("input", "output", "cache_write", "cache_read")):
            got[i] += value(u.get(k))
    sums = [sum(c[0][i] for c in want.values()) for i in range(4)]
    report(got == sums, "tokens", f"in, out, cache write, cache read: {got} stored, {sums} in the files")
    answers = [t for t in view["turns"] if t.get("answer")]
    report(bool(answers) and all(t.get("answer_call") for t in answers), "answers")
    c = o["tokens"]["cost"]
    report(c["priced"] == len(want) > 0 and not (c["no_price"] or c["no_usage"] or c["errored"] or c["partial"]), "cost",
           f"${c['usd']} at list prices, {c['priced']} of {len(want)} calls priced")
    without = [x.get("request_missing") for x in raw if not x["request_body_stored"]]
    report(not without, "request: rebuilt for every call", "; ".join(sorted({str(m) for m in without})))
    agents = view.get("agents") or []
    report(len(agents) == len(files.subs) >= 1, "subagent", f"{len(agents)} shown, {len(files.subs)} session files")
    report(not o.get("source_trouble"), "the format is known", o.get("source_trouble", ""))


def yes(v):
    return "yes" if v else "no"


def clock(t):
    return datetime.datetime.fromtimestamp(t, datetime.timezone.utc).strftime("%H:%M:%S.%f")[:-3]


def diagnose(files, events, log):
    """What to paste when a line failed: times, names of fields and yes or no; no text, no path."""
    print("\n--- diagnosis: paste from here ---\nHook events (UTC):")
    named = {"main": {p.resolve() for p in files.main} if files else set(), "sub": {p.resolve() for p in files.subs} if files else set()}
    for e in read_events(events):
        parts = [clock(e["at"]), str(e["event"]), "agent " + str(e["agent"])[:6] if e.get("agent") else "main"]
        for kind, field in (("main", "transcript_path"), ("sub", "agent_transcript_path")):
            if e.get(kind):
                real = pathlib.Path(e[kind]).resolve()
                parts.append(f"{field}: there then {yes(e['there'][field])}, now {yes(real.exists())}, is the real file {yes(real in named[kind])}")
        if e.get("text"):
            if e.get("agent") and files:
                of = [p for p in files.subs if p.stem == "agent-" + e["agent"]]
            else:
                of = files.main if files else []
            parts.append("text matches the file: " + yes(any(e["text"] in files.texts(p) for p in of)))
        print("  " + "; ".join(parts) + "\n    fields: " + ", ".join(e["fields"]))
    print("Session files:")
    for p in files.files if files else []:
        kind = "main" if p in files.main else "subagent " + p.stem.removeprefix("agent-")[:6]
        where = ""
        if p in files.subs:
            beside = any(p.parent.parent == m.with_suffix("") for m in files.main)
            where = ", beside the main file" if beside else ", in another project folder than the main file"
        print(f"  {kind}{where}: {len(files.lines[p])} lines, last grew {clock(p.stat().st_mtime)}, ends a turn {yes(files.ended(p))}, "
              f"moved lines {sum('relocated' in json.dumps(list(o) + [o.get('type')]) for o in files.lines[p])}")
        last = {}
        for o in files.lines[p]:
            m = o.get("message") or {}
            if o.get("type") == "assistant":
                kinds = [b.get("type") for b in m.get("content") or [] if isinstance(b, dict)]
                old = last.get(m.get("id"), (o.get("timestamp"), None, None, []))
                last[m.get("id")] = (old[0], o.get("timestamp"), m.get("stop_reason"), old[3] + kinds)
        for first, end, stop, kinds in last.values():
            print(f"    reply {str(first)[11:23]} to {str(end)[11:23]}, stop_reason {stop}, blocks {', '.join(map(str, kinds))}")
    print("Warnings of the gateway:")
    for o in session_lines(log):
        if o.get("level") in ("warn", "error"):
            print("  " + str(o.get("level")) + " " + str(o.get("msg")))
    print("--- to here ---")


def call_ids(view):
    ids = []
    for t in view["turns"]:
        ids += [s["exchange_id"] for s in t.get("steps") or []]
    for a in view.get("agents") or []:
        for r in a.get("runs") or []:
            ids += [s["exchange_id"] for s in r.get("steps") or []]
    ids += [s["exchange_id"] for s in view.get("side_calls") or []]
    return list(dict.fromkeys(ids))


def value(v):
    if isinstance(v, dict):
        v = v.get("value")
    return v or 0


def main():
    p = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    p.add_argument("--folder", type=pathlib.Path, default=pathlib.Path.home() / "code-tab-check", help="the folder to open in the app")
    p.add_argument("--no-wait", action="store_true", help="do not wait for Enter at the end")
    p.add_argument("--note", type=pathlib.Path, help=argparse.SUPPRESS)
    a = p.parse_args()
    if a.note:
        return note_hook(a.note)
    folder = a.folder.expanduser().absolute()
    go = shutil.which("go")
    if not go:
        sys.exit("go is not installed: https://go.dev/doc/install")
    signal.signal(signal.SIGTERM, lambda *_: sys.exit(1))
    work = pathlib.Path(tempfile.mkdtemp(prefix="llmgw-076-check-"))
    gateway, made, keep = None, False, False
    events = work / "events"
    try:
        print("Building this checkout ...", flush=True)
        binary = work / "gateway"
        if subprocess.run([go, "build", "-o", str(binary), "./cmd/gateway"], cwd=REPO).returncode:
            sys.exit("the build failed")
        api, ui = f"127.0.0.1:{free_port()}", f"127.0.0.1:{free_port()}"
        token = work / "identity" / "token"
        token.parent.mkdir(mode=0o700)
        (work / "config.yaml").write_text(
            f"listen_addr: {api}\ncapture:\n  dir: {json.dumps(str(work / 'store'))}\nui:\n  listen_addr: {ui}\n"
            "effects:\n  network:\n    enabled: false\n")
        env = {k: v for k, v in os.environ.items() if not k.startswith(("GATEWAY_", "ANTHROPIC_", "CLAUDE_CODE_"))}
        with open(work / "log", "wb") as log:
            gateway = subprocess.Popen([str(binary), "-config", str(work / "config.yaml"), "-token-file", str(token)],
                                       cwd=work, env=env, stdin=subprocess.DEVNULL, stdout=log, stderr=log)
        ui = "http://" + ui
        for _ in range(100):
            try:
                get(ui + "/api/sessions")
                break
            except (urllib.error.URLError, OSError):
                if gateway.poll() is not None:
                    sys.exit("the throwaway gateway did not start:\n" + (work / "log").read_text(errors="replace")[-2000:])
                time.sleep(0.1)
        else:
            sys.exit("the throwaway gateway does not answer")
        folder = pick_folder(folder)
        made = True
        make_folder(folder, binary, "http://" + api, token, events)
        print(f"\n1. In the Claude app, open the Code tab, start a new local session in the folder\n     {folder}\n"
              f"   and trust the folder when it asks.\n2. Send this prompt, and allow what it asks for:\n\n{PROMPT}\n", flush=True)
        sid = wait_for_session(ui, folder, gateway)
        if not sid:
            report(False, "hooks: nothing arrived from the app")
            version, files = "", None
        else:
            stored = Stored(ui, sid)
            files, took = wait_until_quiet(sid, stored, events, gateway)
            check(stored, files, folder, took)
            version = files.version()
        if bad:
            keep = True
            diagnose(files, events, work / "log")
        print("\n" + ("PASS" if not bad else f"{bad} FAILED"))
        system = {"Darwin": "macOS"}.get(platform.system(), platform.system())
        print("\nThe row for docs/clients/claude-desktop.md:\n"
              f"| {time.strftime('%Y-%m-%d')} | {system} {platform.machine()} | {app_version()} | {version or 'not recorded'} | "
              f"076 branch{commit()} | hooks, answers, tokens, cost, request, subagent | {'pass' if not bad else 'fail'} |")
        if sid:
            print(f"\nLook at the page: {ui}/#/sessions/{sid}")
        if not a.no_wait:
            input("\nPress Enter to stop the gateway and remove " +
                  ("what this check made, but not its store and log. " if keep else "everything this check made. "))
    except (KeyboardInterrupt, EOFError):
        print()
    finally:
        if gateway and gateway.poll() is None:
            gateway.terminate()
            try:
                gateway.wait(15)
            except subprocess.TimeoutExpired:
                gateway.kill()
        if keep:
            print(f"\nThe store and the log are kept in\n  {work}\nTo remove them:\n  rm -r {shlex.quote(str(work))}")
        else:
            shutil.rmtree(work, ignore_errors=True)
        if made and (folder / MARKER).exists():
            shutil.rmtree(folder, ignore_errors=True)
    return 1 if bad else 0


if __name__ == "__main__":
    sys.exit(main())
