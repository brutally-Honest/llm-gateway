"""Made-up Claude Code sessions for the scripts in test/container, and what the gateway stored of them.

  session.py terminal <key> <marker> [model]   one session as `claude` in a terminal makes it: a
        model call through the gateway, the hooks of the gateway's settings file, and the hooks of
        the user's own ~/.claude/settings.json with a terminal's environment
  session.py app <key> <marker>                one session as the Claude app makes it: the hooks of
        ~/.claude/settings.json with the app's environment, and a session file with two calls
  session.py long <key> <marker>               a terminal session of several turns, each call sending all
        that came before: a tool call that fails, and two at once that change a file
  session.py export-diff <old> <new>           exits 1 unless <new> is <old> byte for byte, or is <old>
        without the two kinds of "Needs a look" that spec 078 dropped; prints which it dropped
  session.py id|view <key>                     its id, or its view from the UI API
        PROMPT in the environment is the prompt of either; the answer then ends with its last word
  session.py facts <key>                       "source calls input output prompts tools" of the view
"""
import difflib
import hashlib
import json
import os
import pathlib
import subprocess
import sys
import time
import urllib.parse
import urllib.request

HOME = pathlib.Path.home()
UI = os.environ.get("UI", "http://127.0.0.1:7199")
CWD = HOME / "made-up-project"
MODEL = "claude-haiku-5-5"
# Large and not repeating, so the store keeps the request in a blob file.
SYSTEM = "".join(hashlib.sha256(b"%d" % n).hexdigest() for n in range(8000))
opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))


def get(path):
    with opener.open(UI + path, timeout=20) as r:
        return json.load(r)


def find(key):
    for s in get("/api/sessions")["items"]:
        if s.get("session_key") == key:
            return s["id"]
    sys.exit(3)


def view(key):
    return get("/api/sessions/" + urllib.parse.quote(find(key), safe="") + "/view")


def facts(key):
    v = view(key)
    o, t = v["overview"], v["overview"]["tokens"]
    tools = {x["id"] for turn in v["turns"] for s in turn.get("steps") or [] for x in s.get("tools") or []}
    tools |= {x["id"] for turn in v["turns"] for x in turn.get("hook_tools") or []}
    n = [t[k]["value"] if isinstance(t[k], dict) else t[k] for k in ("input", "output")]
    print(o.get("source") or "terminal", o["calls"], n[0], n[1], len(v["turns"]), len(tools))


def post(url, body, headers):
    q = urllib.request.Request(url, json.dumps(body).encode(), {"Content-Type": "application/json", **headers})
    with opener.open(q, timeout=20) as r:
        return json.loads(r.read() or b"null")


class Client:
    """Runs hooks as Claude Code does: every entry of an event, http or command."""

    def __init__(self, key, files, entrypoint, more_env):
        self.key, self.entrypoint, self.more_env = key, entrypoint, more_env
        self.hooks = [json.loads(p.read_text())["hooks"] for p in files if p.exists() and "hooks" in json.loads(p.read_text())]

    def event(self, name, **more):
        body = {"session_id": self.key, "cwd": str(CWD), "hook_event_name": name, **more}
        env = {**os.environ, "CLAUDE_CODE_ENTRYPOINT": self.entrypoint, **self.more_env}
        for hooks in self.hooks:
            for h in [h for g in hooks.get(name, []) for h in g["hooks"]]:
                if h["type"] == "http":
                    post(h["url"], body, {})
                    continue
                p = subprocess.run(["sh", "-c", h["command"]], input=json.dumps(body).encode(), env=env, capture_output=True, timeout=10)
                if p.returncode or p.stderr:
                    sys.exit(f"the hook of {name} failed: {p.returncode} {p.stderr[:300]}")


def terminal(key, marker, model="claude-fake-1"):
    ours = HOME / ".config/llm-gateway/claude-settings.json"
    base = json.loads(ours.read_text())["env"]["ANTHROPIC_BASE_URL"]
    c = Client(key, [ours, HOME / ".claude/settings.json"], "cli", {"ANTHROPIC_BASE_URL": base})
    text = os.environ.get("PROMPT") or marker + " asks for a made-up summary"
    c.event("SessionStart")
    c.event("UserPromptSubmit", prompt=text)
    post(base + "/v1/messages", {"model": model, "max_tokens": 64, "system": SYSTEM, "messages": [{"role": "user", "content": text}]},
         {"anthropic-version": "2023-06-01", "User-Agent": "claude-cli/2.1.358 (external, cli)", "X-Claude-Code-Session-Id": key})
    tool = {"tool_name": "Bash", "tool_use_id": "toolu_" + marker, "tool_input": {"command": "echo made-up"}}
    c.event("PreToolUse", **tool)
    c.event("PostToolUse", **tool, duration_ms=12)
    c.event("Stop")


def long(key, marker):
    ours = HOME / ".config/llm-gateway/claude-settings.json"
    base = json.loads(ours.read_text())["env"]["ANTHROPIC_BASE_URL"]
    c = Client(key, [ours, HOME / ".claude/settings.json"], "cli", {"ANTHROPIC_BASE_URL": base})
    messages = []

    def call():
        reply = post(base + "/v1/messages", {"model": "claude-fake-1", "max_tokens": 64, "system": SYSTEM, "messages": messages},
                     {"anthropic-version": "2023-06-01", "User-Agent": "claude-cli/2.1.358 (external, cli)", "X-Claude-Code-Session-Id": key})
        messages.append({"role": "assistant", "content": reply["content"]})
        return [b for b in reply["content"] if b["type"] == "tool_use"]

    def turn(text, fail=False, write=False):
        c.event("UserPromptSubmit", prompt=text)
        messages.append({"role": "user", "content": text})
        tools = [{"tool_name": b["name"], "tool_use_id": b["id"], "tool_input": b["input"]} for b in call()]
        for t in tools:
            c.event("PreToolUse", **t)
        if tools:
            if write:
                (CWD / (marker + ".txt")).write_text("made-up\n")
            for t in tools:
                if fail:
                    c.event("PostToolUseFailure", **t, error="Exit code 1", duration_ms=3)
                else:
                    c.event("PostToolUse", **t, duration_ms=12)
            messages.append({"role": "user", "content": [
                {"type": "tool_result", "tool_use_id": t["tool_use_id"], "content": "made-up", "is_error": fail} for t in tools]})
            call()
        c.event("Stop")

    c.event("SessionStart")
    turn(marker + " asks for a made-up plan")
    turn(f"{marker} runs one that fails TOOLS:toolu_{marker}_f", fail=True)
    turn(f"{marker} runs two at once TOOLS:toolu_{marker}_a,toolu_{marker}_b", write=True)
    for n in range(4):
        turn(f"{marker} asks question number {n}")


def export_diff(old, new):
    was, now = pathlib.Path(old).read_bytes(), pathlib.Path(new).read_bytes()
    if was == now:
        print("same")
        return

    def written(doc):  # as Go writes an export
        s = json.dumps(doc, indent=2, ensure_ascii=False)
        for c in "<>&\u2028\u2029":
            s = s.replace(c, "\\u%04x" % ord(c))
        return (s + "\n").encode()

    doc = json.loads(was)
    if written(doc) != was:
        sys.exit("cannot write the old export again byte for byte")
    gone = ("failed_tool", "unpinned")
    o = doc["session"]["overview"]
    if o["more_look"]:
        sys.exit("the session has more items than are listed: make it smaller")
    dropped = sorted({i["kind"] for i in o["needs_look"] or [] if i["kind"] in gone})
    for name in ("needs_look", "look_kinds"):
        left = [i for i in o[name] or [] if i["kind"] not in gone]
        if left != (o[name] or []):
            o[name] = left
    if written(doc) != now:
        sys.stdout.writelines(difflib.unified_diff(was.decode().splitlines(True), now.decode().splitlines(True), old, new))
        sys.exit("the exports differ in more than what spec 078 changed")
    print("dropped", *dropped)


def packed(v):
    return json.dumps(v, sort_keys=True, separators=(",", ":"), ensure_ascii=False)


def digest(v):
    return hashlib.sha256(packed(v).encode()).hexdigest()


class SessionFile:
    """The lines Claude Code 2.1.358 writes, as internal/clients/claudecode/appsession has them."""

    def __init__(self, key):
        self.key, self.n, self.sent, self.last, self.messages, self.out = key, 0, 0, None, [], []
        self.at = time.time()

    def line(self, **v):
        self.out.append(packed({"sessionId": self.key, "version": "2.1.358", **v}))

    def id(self, kind):
        self.n += 1
        return f"{kind}-{self.key}-{self.n:04d}"

    def tick(self):
        self.at += 0.05
        return time.strftime("%Y-%m-%dT%H:%M:%S", time.gmtime(self.at)) + f".{int(self.at % 1 * 1000):03d}Z"

    def talk(self, kind, message, **more):
        self.line(type=kind, uuid=self.id("line"), timestamp=self.tick(), message=message, entrypoint="claude-desktop",
                  isSidechain=False, cwd=str(CWD), userType="external", **more)

    def prompt(self, text):
        self.talk("user", {"role": "user", "content": text})
        self.messages.append(digest({"role": "user", "content": [{"type": "text", "text": text}]}))

    def call(self, id, block, tokens, result=None):
        shape = {"system": [{"type": "text", "text": "You are a made-up assistant."}],
                 "tools": [{"name": "Bash", "description": "Run a command", "input_schema": {"type": "object"}}]}
        if self.last is None:
            self.line(type="api-request-shape", shapeHash=digest(shape), shape=shape)
        ref = self.id("req")
        base = {"base": self.last} if self.last else {}
        self.line(type="api-request", id=ref, timestamp=self.tick(), querySource="sdk", shapeHash=digest(shape), keep=self.sent,
                  tail=self.messages[self.sent:], thread={"type": "create"}, echoWireToolInputs=True,
                  params={"model": MODEL, "max_tokens": 32000}, cacheControl=[], requestDigest=digest(ref), **base)
        self.last, self.sent = ref, len(self.messages)
        wire = {"wireToolInputs": {block["id"]: block["input"]}} if result else {}
        self.talk("assistant", {"id": id, "type": "message", "role": "assistant", "model": MODEL, "content": [block],
                                "stop_reason": "tool_use" if result else "end_turn",
                                "usage": {"input_tokens": tokens[0], "output_tokens": tokens[1], "cache_read_input_tokens": 0,
                                          "cache_creation_input_tokens": 0}},
                  requestRef=ref, requestId="req_made_up_" + id, apiBlockIndex=0, **wire)
        self.messages.append(digest({"role": "assistant", "content": [block]}))
        if result:
            m = {"role": "user", "content": [{"type": "tool_result", "tool_use_id": block["id"], "content": result}]}
            self.talk("user", m)
            self.messages.append(digest(m))

    def write(self, path):
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text("\n".join(self.out) + "\n")


def app(key, marker):
    path = HOME / ".claude/projects/made-up-project" / (key + ".jsonl")
    c = Client(key, [HOME / ".claude/settings.json"], "claude-desktop", {})
    text = os.environ.get("PROMPT") or marker + " asks the app"
    answer = "Done by the app. " + text.split()[-1]
    more = {"transcript_path": str(path)}
    c.event("SessionStart", **more)
    c.event("UserPromptSubmit", prompt=text, **more)
    tool = {"tool_name": "Bash", "tool_use_id": "toolu_" + marker, "tool_input": {"command": "echo made-up"}}
    f = SessionFile(key)
    f.prompt(text)
    f.call("msg_1_" + marker, {"type": "tool_use", "id": tool["tool_use_id"], "name": "Bash", "input": tool["tool_input"]}, (100, 10), "made-up")
    c.event("PreToolUse", **tool, **more)
    c.event("PostToolUse", **tool, **more, duration_ms=5)
    f.call("msg_2_" + marker, {"type": "text", "text": answer}, (7, 3))
    f.write(path)
    # Twice, as when a session is read again: nothing may be stored twice.
    c.event("Stop", last_assistant_message=answer, **more)
    time.sleep(2)
    c.event("Stop", last_assistant_message=answer, **more)


mode, args = sys.argv[1], sys.argv[2:]
if mode == "id":
    print(find(*args))
elif mode == "view":
    print(json.dumps(view(*args), ensure_ascii=False))
else:
    {"terminal": terminal, "long": long, "app": app, "facts": facts, "export-diff": export_diff}[mode](*args)
