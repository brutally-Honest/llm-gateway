#!/usr/bin/env python3
"""The human's check of spec 076: one real session in the Code tab of the Claude desktop app.

It builds this checkout, starts a throwaway gateway with its own ports and store, and makes the
folder ~/code-tab-check, whose own settings call the new `gateway app-hook`. You send one prompt in
the app; it checks what was recorded against Claude's own session file and removes everything it
made when you press Enter. It touches neither the installed gateway nor ~/.claude/settings.json,
and runs no other program than go, the build, and on Linux dpkg-query.
"""
import argparse
import base64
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
WAIT_END = 5 * 60     # and for the session to end its turn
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


def make_folder(folder, binary, api, token):
    if folder.exists() and not (folder / MARKER).exists():
        if not folder.is_dir() or any(folder.iterdir()):
            sys.exit(f"{folder} is there already and is not from this check. Move it away, then run this again.")
    folder.mkdir(exist_ok=True)
    (folder / MARKER).write_text("")
    command = " ".join([shlex.quote(str(binary)), "app-hook", "-url", shlex.quote(api), "-token-file", shlex.quote(str(token))])
    hooks = {e: [{"hooks": [{"type": "command", "command": command, "timeout": 5}]}] for e in EVENTS}
    (folder / ".claude").mkdir(exist_ok=True)
    (folder / ".claude/settings.local.json").write_text(json.dumps({"hooks": hooks}, indent=2))


def session_lines(path):
    out = []
    for line in path.read_text(encoding="utf-8").splitlines():
        try:
            out.append(json.loads(line))
        except ValueError:
            pass
    return out


def expected(paths):
    """What the session files hold, counted without the gateway: calls and tokens by message id."""
    calls, version = {}, ""
    for p in paths:
        for o in session_lines(p):
            m = o.get("message") or {}
            if o.get("type") != "assistant" or m.get("model") == "<synthetic>" or o.get("entrypoint") != "claude-desktop":
                continue
            version = o.get("version") or version
            u = m.get("usage") or {}
            calls[m.get("id")] = tuple(u.get(k) or 0 for k in
                                       ("input_tokens", "output_tokens", "cache_creation_input_tokens", "cache_read_input_tokens"))
    return calls, version


def wait_for_session(ui, folder, gateway):
    deadline, seen = time.monotonic() + WAIT_START, None
    while time.monotonic() < deadline:
        if gateway.poll() is not None:
            sys.exit("the throwaway gateway stopped; run this again")
        for s in get(ui + "/api/sessions")["items"]:
            view = get(ui + "/api/sessions/" + urllib.parse.quote(s["id"]) + "/view")
            if os.path.realpath(view["overview"].get("folder_full") or "") != os.path.realpath(folder):
                continue
            if seen is None:
                seen = s["id"]
                deadline = time.monotonic() + WAIT_END
                print("The prompt is here. Waiting for the end of its turn ...", flush=True)
            turns = view["turns"]
            # The last turn has its answer from a stored call, and the subagent's calls are there.
            if turns and turns[-1].get("answer_call") and view.get("agents"):
                time.sleep(3)  # late lines
                return seen
        time.sleep(1)
    return seen


def check(ui, sid, folder):
    base = ui + "/api/sessions/" + urllib.parse.quote(sid)
    view = get(base + "/view")
    o = view["overview"]
    key = json.loads(base64.urlsafe_b64decode(sid + "=" * (-len(sid) % 4)))[2]
    config = pathlib.Path(os.environ.get("CLAUDE_CONFIG_DIR") or pathlib.Path.home() / ".claude")
    main = list((config / "projects").glob(f"*/{key}.jsonl"))
    subs = list((config / "projects").glob(f"*/{key}/subagents/agent-*.jsonl"))
    want, version = expected(main + subs)

    report(o.get("source") == "app", "hooks: the session came in as one of the app")
    tools = {}
    for turn in view["turns"]:
        for step in turn.get("steps") or []:
            for t in step.get("tools") or []:
                tools[t["id"]] = t["name"]
        for t in turn.get("hook_tools") or []:
            tools[t["id"]] = t["name"]
    report(len(tools) >= 3, "hooks: tool calls", ", ".join(sorted(tools.values())))
    report((folder / "note.txt").exists(), "the prompt's file is there")

    raw = [get(ui + "/api/exchanges/" + urllib.parse.quote(i)) for i in call_ids(view)]
    report(len(raw) == len(want) and len(want) > 0, "no double recording",
           f"{len(raw)} calls stored, {len(want)} in Claude's session file")
    got = [0, 0, 0, 0]
    for x in raw:
        u = x.get("usage") or {}
        for i, k in enumerate(("input", "output", "cache_write", "cache_read")):
            got[i] += value(u.get(k))
    sums = [sum(c[i] for c in want.values()) for i in range(4)]
    report(got == sums, "tokens", f"in, out, cache write, cache read: {got} stored, {sums} in the file")
    answers = [t for t in view["turns"] if t.get("answer")]
    report(bool(answers) and all(t.get("answer_call") for t in answers), "answers")
    c = o["tokens"]["cost"]
    report(c["priced"] == len(want) > 0 and not (c["no_price"] or c["no_usage"] or c["errored"] or c["partial"]), "cost",
           f"${c['usd']} at list prices, {c['priced']} of {len(want)} calls priced")
    missing = [x.get("request_missing") for x in raw if not x["request_body_stored"]]
    report(not missing, "request: rebuilt for every call", "; ".join(sorted({str(m) for m in missing})))
    agents = view.get("agents") or []
    report(len(agents) == len(subs) and len(subs) >= 1, "subagent", f"{len(agents)} shown, {len(subs)} session files")
    report(not o.get("source_trouble"), "the format is known", o.get("source_trouble", ""))
    return version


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
    a = p.parse_args()
    folder = a.folder.expanduser().absolute()
    go = shutil.which("go")
    if not go:
        sys.exit("go is not installed: https://go.dev/doc/install")
    signal.signal(signal.SIGTERM, lambda *_: sys.exit(1))
    work = pathlib.Path(tempfile.mkdtemp(prefix="llmgw-076-check-"))
    gateway, made = None, False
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
        make_folder(folder, binary, "http://" + api, token)
        made = True
        print(f"\n1. In the Claude app, open the Code tab, start a new local session in the folder\n     {folder}\n"
              f"   and trust the folder when it asks.\n2. Send this prompt, and allow what it asks for:\n\n{PROMPT}\n", flush=True)
        sid = wait_for_session(ui, folder, gateway)
        if not sid:
            report(False, "hooks: nothing arrived from the app")
            version = ""
        else:
            version = check(ui, sid, folder)
        print("\n" + ("PASS" if not bad else f"{bad} FAILED"))
        system = {"Darwin": "macOS"}.get(platform.system(), platform.system())
        print("\nThe row for docs/clients/claude-desktop.md:\n"
              f"| {time.strftime('%Y-%m-%d')} | {system} {platform.machine()} | {app_version()} | {version or 'not recorded'} | "
              f"076 branch | hooks, answers, tokens, cost, request, subagent | {'pass' if not bad else 'fail'} |")
        if sid:
            print(f"\nLook at the page: {ui}/#/sessions/{sid}")
        if not a.no_wait:
            input("\nPress Enter to stop the gateway and remove everything this check made. ")
    except (KeyboardInterrupt, EOFError):
        print()
    finally:
        if gateway and gateway.poll() is None:
            gateway.terminate()
            try:
                gateway.wait(15)
            except subprocess.TimeoutExpired:
                gateway.kill()
        shutil.rmtree(work, ignore_errors=True)
        if made and (folder / MARKER).exists():
            shutil.rmtree(folder, ignore_errors=True)
    return 1 if bad else 0


if __name__ == "__main__":
    sys.exit(main())
