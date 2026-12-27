"""The two checks of docs/manual-checks/074-docs-and-fixes.md.

    python3 docs/manual-checks/074-check.py linux   before the merge: reads the installed gateway,
                                                    then shows made-up sessions on this branch
    python3 docs/manual-checks/074-check.py mac     after the merge: pulls main, builds and installs it

Run it from the repository root. The installed gateway gets GET requests only. The demo gateway, its
folder and what installs main are those of 073-check.py.
"""

import datetime
import importlib.util
import json
import os
import select
import signal
import sys
import time
import urllib.parse

HERE = os.path.dirname(os.path.abspath(__file__))
_spec = importlib.util.spec_from_file_location("check073", os.path.join(HERE, "073-check.py"))
c073 = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(c073)

LONGEST = 60  # seconds to wait for the totals of one range
LIST_LONGEST = 120  # seconds to wait for the sessions that are still being read

LINUX_THINGS = """Look at 5 things:
1. Sessions: click "Needs a look", then "All". The rows change at once and nothing turns grey.
2. Settings: type 1, press Preview. The answer opens at once, and the button does not flicker.
3. Open "Check settings with two agents", then Subagents: "Check the theme hook" says who started it.
4. Sessions, window 1400 or wider: Cost by model and Tools are right of the list. The list and Tools end
   on one line. Scroll inside Tools. "Where the time went" names Model, Tools and Waiting.
5. Pick 7 days: the numbers, the chart and both tables change at once, and nothing moves."""

MAC_THINGS = """Look at 6 things:
1. The bar names four pages and says Live. Every page opens from it, and Back works.
2. Sessions, window 1400 or wider: Cost by model and Tools stand right of the list, end where it ends, and
   scroll inside. "Needs a look" is its own column; cost comes first. With two accounts, pick one: the
   whole page is about it.
3. Open a long session: the turns and the tabs start on the first screen, and a turn reads
   Prompt, Steps, Answer. Click "Needs a look" in the row of numbers: the list opens in place.
4. Files: pick 30 days, go to the next page and back, open a file, show a diff.
5. Help (or the "?" key): read one section. Then Settings: try Stark and Dark on a session.
6. Make the window as narrow as it goes: nothing is cut off with no way to read it. The two tables
   are now under the list."""

KINDS = {
    "secret_touched": "secrets touched",
    "secret_attempt": "tries on a secret file",
    "failed_tool": "failed tool calls",
    "failed_call": "failed model calls",
    "outside_change": "changes with no tool running",
    "unpinned": "effects not tied to one tool call",
    "hooks_only_turn": "turns with no model calls",
    "unmatched": "tools no captured call asked for",
}


def midnight(days):
    """The start of a range of so many days, today being the first, as the pages count them."""
    day = datetime.datetime.now().replace(hour=0, minute=0, second=0, microsecond=0)
    return (day - datetime.timedelta(days=days - 1)).astimezone()


def times(gateway):
    """Prints how long the totals of each range take, asking again as the page does."""
    print("How long the totals take (/api/today):")
    for name, days in (("today", 1), ("7 days", 7), ("30 days", 30)):
        query = {"since": midnight(days).isoformat()}
        if days > 1:
            query["bucket"] = "day"
        start, asked, status = time.monotonic(), 0, 504
        while status == 504 and time.monotonic() - start < LONGEST:
            asked += 1
            status = c073.ask(gateway, "/api/today?" + urllib.parse.urlencode(query))[0]
        took = "%.2f s" % (time.monotonic() - start)
        if status == 200:
            print("  %-8s %s%s" % (name, took, "" if asked == 1 else ", asked %d times" % asked))
        elif status == 504:
            print("  %-8s no numbers after %s, asked %d times" % (name, took, asked))
        else:
            print("  %-8s this gateway cannot say (%s)" % (name, "status %d" % status if status else "no answer"))
    print()


def rows(gateway, since, until):
    """The sessions list from since on, newest first; None when the gateway does not give it. A row
    the gateway has not read yet is "pending"."""
    found, after = [], ""
    while True:
        status, body = c073.ask(gateway, "/api/sessions?limit=50" + ("&after=" + urllib.parse.quote(after) if after else ""))
        if status == 504 and time.monotonic() < until:
            continue  # out of time on a large store: what it read is kept
        if status != 200:
            return None
        page = json.loads(body)
        for i in page.get("items") or []:
            last = datetime.datetime.fromisoformat(i["last_at"][:19] + "+00:00")
            if last < since:
                return found
            found.append(i)
        after = page.get("next_after")
        if not after:
            return found


def needs_a_look(gateway):
    """Prints how many "Needs a look" items of each kind the last 30 days hold."""
    print('"Needs a look", sessions of the last 30 days (up to 2 minutes on a large store):', flush=True)
    until = time.monotonic() + LIST_LONGEST
    found = rows(gateway, midnight(30), until)
    while found and any(i.get("pending") for i in found) and time.monotonic() < until:
        time.sleep(1)
        found = rows(gateway, midnight(30), until)
    if found is None:
        print("  this gateway cannot say: it gives no sessions list\n")
        return
    kinds, told, some = {}, 0, 0
    for i in found:
        looks = (i.get("list") or {}).get("look_kinds")
        if looks is None:
            continue
        told += 1
        some += bool(looks)
        for k in looks:
            n = kinds.setdefault(k["kind"], [0, 0])
            n[0] += k["count"]
            n[1] += 1
    if found and not told:
        print("  this gateway is too old to say the kinds\n")
        return
    if kinds:
        print("  %-32s %6s %9s" % ("", "items", "sessions"))
    for kind, n in sorted(kinds.items(), key=lambda k: -k[1][0]):
        print("  %-32s %6d %9d" % (KINDS.get(kind, kind), *n))
    print("  sessions with at least one: %d of %d" % (some, told))
    if told < len(found):
        print("  sessions that could not be read: %d" % (len(found) - told))
    print()


def linux(installed):
    if c073.ask(installed, "/api/health")[0]:
        print("The gateway at %s, read only.\n" % installed)
        times(installed)
        needs_a_look(installed)
    else:
        print("No gateway answers at %s, so there are no numbers of yours.\n" % installed)
    demo = c073.Demo()
    demo.dir = os.path.join(c073.HOME, ".cache", "llmgw-074-demo")
    try:
        at = demo.start()
        print("\nOpen %s (made-up sessions, this branch)\n\n%s" % (at, LINUX_THINGS))
        print("\nThen read " + os.path.join(c073.REPO, "README.md"))
        print("\nPress Enter to stop. Nothing of this stays behind.", flush=True)
        if sys.stdin.isatty():
            sys.stdin.readline()
        else:
            select.select([sys.stdin], [], [], 600)
    finally:
        demo.close()


def mac(installed):
    c073.install_main()
    print()
    times(installed)
    print("Open " + installed + "\n\n" + MAC_THINGS)


if __name__ == "__main__":
    which = {"linux": linux, "mac": mac}.get(sys.argv[1] if len(sys.argv) in (2, 3) else "")
    if not which:
        print(__doc__)
        sys.exit(2)
    if (sys.platform == "darwin") != (which is mac):
        c073.stop("this check is for the other system")
    source = sys.argv[2] if len(sys.argv) == 3 else c073.INSTALLED  # another gateway, to test this script
    if urllib.parse.urlsplit(source).hostname != "127.0.0.1":
        c073.stop("the gateway must be on 127.0.0.1")
    for s in (signal.SIGTERM, signal.SIGHUP):  # end as Ctrl-C does, so the demo gateway goes too
        signal.signal(s, lambda n, _: sys.exit(128 + n))
    try:
        which(source)
    except KeyboardInterrupt:
        print()
