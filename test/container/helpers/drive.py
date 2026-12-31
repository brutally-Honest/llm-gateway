"""Runs upgrade-check.py in a terminal of its own and does what a human would, for test/container/upgrade-check.sh.

  drive.py <script> [--say-no] [--skip] [--wrong] [--interrupt TEXT] [--at TEXT COMMAND]...

It says yes, and sends each of the two prompts: from a terminal, then from the app. --skip presses Enter
instead; --wrong sends the app's prompt from a terminal. --interrupt presses Ctrl+C twice when TEXT is
printed, --at runs a shell command then. It exits as the script does.
"""
import argparse
import os
import pty
import re
import select
import subprocess
import sys
import time
import uuid

p = argparse.ArgumentParser()
p.add_argument("script")
p.add_argument("--say-no", action="store_true")
p.add_argument("--skip", action="store_true")
p.add_argument("--wrong", action="store_true")
p.add_argument("--interrupt", default="")
p.add_argument("--key", default="\\x03", help="what --interrupt presses, first")
p.add_argument("--then", default="\\x03", help="and half a second later")
p.add_argument("--at", nargs=2, action="append", default=[])
a = p.parse_args()

pid, tty = pty.fork()
if pid == 0:
    os.execvp("python3", ["python3", a.script])
seen, asked, prompts, deadline = "", False, 0, time.monotonic() + 600
waiting = list(a.at)
while time.monotonic() < deadline:
    if not select.select([tty], [], [], 1)[0]:
        continue
    try:
        data = os.read(tty, 65536)
    except OSError:
        break
    if not data:
        break
    text = data.decode(errors="replace").replace("\r", "")
    sys.stdout.write(text)
    sys.stdout.flush()
    seen += text
    if a.interrupt and a.interrupt in seen:
        a.interrupt = ""
        os.write(tty, a.key.encode().decode("unicode_escape").encode())
        time.sleep(0.3)
        os.write(tty, a.then.encode().decode("unicode_escape").encode())
    for w in [w for w in waiting if w[0] in seen]:
        waiting.remove(w)
        subprocess.Popen(["sh", "-c", w[1]])
    if "Go on? [y/N]" in seen and not asked:
        asked = True
        os.write(tty, b"n\n" if a.say_no else b"y\n")
    if len(re.findall(r"Press Enter to skip it\.", seen)) > prompts:
        words = re.findall(r"Reply with only this word: \w+", seen)
        prompts += 1
        time.sleep(1)
        if a.skip:
            os.write(tty, b"\n")
            continue
        mode = ["app", "claude-haiku-5-5"] if prompts == 2 and not a.wrong else ["terminal", "claude-haiku-5-5"]
        key = str(uuid.uuid4())
        args = [mode[0], key, "PROMPT-" + key[:4]] + ([mode[1]] if mode[0] == "terminal" else [])
        subprocess.Popen(["python3", "-I", os.path.join(os.path.dirname(os.path.abspath(__file__)), "session.py"), *args],
                         env={**os.environ, "PROMPT": words[-1]})
else:
    print("drive.py: the script did not end in 10 minutes")
    os.kill(pid, 9)
sys.exit(os.waitstatus_to_exitcode(os.waitpid(pid, 0)[1]) % 256)
