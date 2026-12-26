"""The two checks of docs/manual-checks/073-ui-polish.md.

    python3 docs/manual-checks/073-check.py linux   before the merge, on the installed gateway's data
    python3 docs/manual-checks/073-check.py mac     after the merge, on the installed gateway

Run it from the repository root. "linux" shows this checkout's pages with the data of the installed
gateway. It only reads: every request that is not a GET is refused here and never sent on, so the
new pages cannot delete anything. "mac" pulls main, builds and installs it.
"""

import http.client
import http.server
import json
import mimetypes
import os
import select
import shutil
import signal
import socket
import subprocess
import sys
import threading
import time
import urllib.parse

HOME = os.path.expanduser("~")
REPO = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
WEB = os.path.join(REPO, "internal", "ui", "web")
INSTALLED = "http://127.0.0.1:7199"
# what the pages read; a gateway that knows no such route (404) is older than the pages
READS = ("health", "today", "sessions", "files", "tools", "costs", "storage")
# the pages' own policy, as the gateway sends it (internal/ui/middleware.go)
CSP = ("default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; "
       "connect-src 'self'; frame-ancestors 'none'; base-uri 'none'")

THINGS = """Look at 6 things:
1. The bar names four pages and says Live. Every page opens from it, and Back works.
2. Sessions: about ten rows fit; "Needs a look" is its own column; cost comes first.
3. Open a long session: the turns and the tabs start on the first screen, and a turn reads
   Prompt, Steps, Answer. Click "Needs a look" in the row of numbers: the list opens in place.
4. Files: pick 30 days, go to the next page and back, open a file, show a diff.
5. Help (or the "?" key): read one section. Then Settings: try Stark and Dark on a session.
6. Make the window as narrow as it goes: nothing is cut off with no way to read it."""


def stop(msg):
    """Ends the check before anything was tested."""
    print("STOPPED: " + msg)
    sys.exit(2)


def run(args, **kw):
    return subprocess.run(args, capture_output=True, text=True, stdin=subprocess.DEVNULL, **kw)


def ask(upstream, path):
    """The status and body of one read from a gateway; (0, b"") when it does not answer."""
    u = urllib.parse.urlsplit(upstream)
    c = http.client.HTTPConnection(u.hostname, u.port, timeout=20)
    try:
        c.request("GET", path)
        r = c.getresponse()
        return r.status, r.read()
    except (OSError, http.client.HTTPException):
        return 0, b""
    finally:
        c.close()


def why_not(upstream):
    """Why the gateway at upstream cannot serve these pages; "" when it can."""
    if not ask(upstream, "/api/health")[0]:
        return "no gateway answers at " + upstream
    old = [p for p in READS if ask(upstream, "/api/" + p)[0] in (0, 404)]
    return "the gateway at %s is too old for these pages (no %s)" % (upstream, ", ".join(old)) if old else ""


# --- the page server ---------------------------------------------------------------------

class Pages(http.server.BaseHTTPRequestHandler):
    """Serves internal/ui/web from this checkout and passes reads of /api/ on, the live stream
    included. Set upstream before use."""

    upstream = ""

    def log_message(self, *_):
        pass

    def refuse(self, status, message):
        body = json.dumps({"error": {"code": "check_only_reads", "message": message}}).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def __getattr__(self, name):
        # http.server looks up do_<METHOD>: every method but GET ends here, whatever its name
        if name.startswith("do_"):
            return lambda: self.refuse(405, "this check only reads; nothing was sent to the gateway")
        raise AttributeError(name)

    def do_GET(self):
        # only this address: a page elsewhere cannot read the data through a name of its own
        if self.headers.get("Host") != "127.0.0.1:%d" % self.server.server_port:
            return self.refuse(421, "unknown host")
        path = urllib.parse.unquote(urllib.parse.urlsplit(self.path).path)
        if path.startswith("/api/"):
            return self.pass_on()
        return self.page_file("index.html" if path == "/" else path.lstrip("/"))

    def page_file(self, name):
        full = os.path.realpath(os.path.join(WEB, name))
        if not full.startswith(os.path.realpath(WEB) + os.sep) or not os.path.isfile(full):
            return self.refuse(404, "no such file")
        with open(full, "rb") as f:
            body = f.read()
        kind = "text/javascript" if full.endswith(".js") else mimetypes.guess_type(full)[0] or "application/octet-stream"
        self.send_response(200)
        self.send_header("Content-Type", kind)
        self.send_header("Content-Length", str(len(body)))
        self.send_header("Content-Security-Policy", CSP)
        self.send_header("Cache-Control", "no-store")
        self.end_headers()
        self.wfile.write(body)

    def pass_on(self):
        u = urllib.parse.urlsplit(self.upstream)
        stream = self.path.split("?")[0].endswith("/stream")
        c = http.client.HTTPConnection(u.hostname, u.port, timeout=None if stream else 60)
        try:
            keep = {k: v for k, v in self.headers.items() if k.lower() in ("accept", "accept-encoding", "last-event-id")}
            c.request("GET", self.path, headers=keep)
            r = c.getresponse()
            self.send_response(r.status)
            for k, v in r.getheaders():
                if k.lower() not in ("connection", "transfer-encoding", "date", "server"):
                    self.send_header(k, v)
            self.end_headers()
            self.wfile.flush()
            while True:
                part = r.read1(65536)
                if not part:
                    break
                self.wfile.write(part)
                self.wfile.flush()
        except (BrokenPipeError, ConnectionResetError):
            pass  # the tab was closed or went to another page
        except (OSError, http.client.HTTPException):
            self.close_connection = True
        finally:
            c.close()


# --- the demo gateway --------------------------------------------------------------------

class Demo:
    """A throwaway gateway with made-up sessions, in a folder of its own that close removes."""

    def __init__(self):
        self.dir = os.path.join(HOME, ".cache", "llmgw-073-demo")
        self.proc = None

    def start(self):
        for tool in ("go", "node", "git"):
            if not shutil.which(tool):
                stop(tool + " is needed for the demo gateway")
        if os.path.exists(self.dir):
            stop(self.dir + " is left from an earlier run; look at it, remove it and start again")
        home = os.path.join(self.dir, "home")
        os.makedirs(home)
        print("building a demo gateway (about half a minute)", flush=True)
        gateway = os.path.join(self.dir, "gateway")
        if subprocess.run(["go", "build", "-o", gateway, "./cmd/gateway"], cwd=REPO).returncode:
            stop("the build failed")
        ports = free_ports(5)
        at = ["127.0.0.1:%d" % p for p in ports]
        env = {"PATH": os.environ["PATH"], "HOME": home,
               "GATEWAY_LISTEN_ADDR": at[0], "GATEWAY_UI_LISTEN_ADDR": at[1],
               "GATEWAY_CAPTURE_DIR": os.path.join(self.dir, "data"),
               "GATEWAY_EFFECTS_NETWORK_HTTP_PROXY_ADDR": at[2], "GATEWAY_EFFECTS_NETWORK_SOCKS_PROXY_ADDR": at[3],
               "GATEWAY_UPSTREAMS_ANTHROPIC_BASE_URL": "http://" + at[4]}
        config = os.path.join(self.dir, "config.yaml")
        shutil.copy(os.path.join(REPO, "config.example.yaml"), config)
        with open(os.path.join(self.dir, "gateway.log"), "w") as log:
            self.proc = subprocess.Popen([gateway, "-config", config], env=env, cwd=self.dir,
                                         stdin=subprocess.DEVNULL, stdout=log, stderr=log)
        for _ in range(100):
            if ask("http://" + at[1], "/api/health")[0] == 200:
                break
            if self.proc.poll() is not None:
                stop("the demo gateway ended at start")
            time.sleep(0.1)
        seed = ["--gateway", "http://" + at[0], "--http-proxy", at[2], "--stub-port", str(ports[4])]
        checks = os.path.join(REPO, "docs", "manual-checks")
        for args in (["seed-session.mjs", "--fast", "--offline", "--no-unassigned", "--dir", os.path.join(home, "shop-api"), "--ui", "http://" + at[1]],
                     ["seed-demo.mjs", "--home", home, "--sessions", "notes-app,billing-service,queue-worker,agents-demo"]):
            p = run(["node", os.path.join(checks, args[0])] + args[1:] + seed, env=env, cwd=self.dir)
            if p.returncode:
                stop("the demo sessions could not be made: " + (p.stderr or p.stdout).strip()[-300:])
        return "http://" + at[1]

    def close(self):
        if self.proc:
            self.proc.terminate()
            try:
                self.proc.wait(20)
            except subprocess.TimeoutExpired:
                self.proc.kill()
                self.proc.wait()
            shutil.rmtree(self.dir)
            print("the demo gateway is stopped and its folder removed")


def free_ports(n):
    """n loopback ports that are free now; all are held until the last one is found."""
    held = [socket.socket() for _ in range(n)]
    try:
        for s in held:
            s.bind(("127.0.0.1", 0))
        return [s.getsockname()[1] for s in held]
    finally:
        for s in held:
            s.close()


# --- Linux, before the merge -------------------------------------------------------------

def linux(upstream):
    demo = Demo()
    server = None
    try:
        why = why_not(upstream)
        if why:
            print(why + "; made-up sessions are shown instead")
            upstream = demo.start()
        Pages.upstream = upstream
        server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Pages)
        server.daemon_threads = True
        threading.Thread(target=server.serve_forever, daemon=True).start()
        me = "http://127.0.0.1:%d" % server.server_port
        for path in ("/", "/api/sessions?limit=1"):
            if ask(me, path)[0] != 200:
                stop("the pages do not load through " + me)
        print("Pages of %s, data of %s, read only.\n" % (run(["git", "log", "-1", "--format=%h"], cwd=REPO).stdout.strip(), upstream))
        print("Open " + me + "\n\n" + THINGS)
        print("\nPress Enter to stop. Nothing of this stays behind.", flush=True)
        if sys.stdin.isatty():
            sys.stdin.readline()
        else:
            select.select([sys.stdin], [], [], 600)
    finally:
        if server:
            server.shutdown()
        demo.close()


# --- Mac, after the merge ----------------------------------------------------------------

def install_main():
    """Pulls main, builds and installs it, and prints a green doctor. Also used by 074-check.py."""
    if run(["git", "status", "--porcelain", "--untracked-files=no"], cwd=REPO).stdout.strip():
        stop("this checkout has changes that are not committed; nothing was changed")
    for args in (["git", "switch", "main"], ["git", "pull", "--ff-only"]):
        if subprocess.run(args, cwd=REPO).returncode:
            stop(" ".join(args) + " failed; nothing was installed")
    print("building " + run(["git", "log", "-1", "--format=%h %s"], cwd=REPO).stdout.strip(), flush=True)
    if subprocess.run(["make", "build"], cwd=REPO, stdout=subprocess.DEVNULL).returncode:
        stop("the build failed; nothing was installed")
    p = run([os.path.join(REPO, "bin", "gateway"), "install", "--yes"], cwd=REPO)
    if p.returncode:
        print((p.stdout + p.stderr)[-2000:])
        stop("gateway install failed; send the lines above")
    installed = os.path.join(HOME, ".local", "bin", "gateway")
    for _ in range(30):  # launchd needs a moment to start it
        doctor = run([installed, "doctor"])
        if doctor.returncode == 0:
            break
        time.sleep(1)
    print(doctor.stdout.strip())
    if doctor.returncode:
        stop("gateway doctor is not green; send the lines above")


def mac(_):
    install_main()
    print("\nOpen " + INSTALLED + "\n\n" + THINGS)


if __name__ == "__main__":
    which = {"linux": linux, "mac": mac}.get(sys.argv[1] if len(sys.argv) in (2, 3) else "")
    if not which:
        print(__doc__)
        sys.exit(2)
    if (sys.platform == "darwin") != (which is mac):
        stop("this check is for the other system")
    source = sys.argv[2] if len(sys.argv) == 3 else INSTALLED  # another gateway, to test this script
    if urllib.parse.urlsplit(source).hostname != "127.0.0.1":
        stop("the gateway must be on 127.0.0.1")
    for s in (signal.SIGTERM, signal.SIGHUP):  # end as Ctrl-C does, so the demo gateway goes too
        signal.signal(s, lambda n, _: sys.exit(128 + n))
    try:
        which(source)
    except KeyboardInterrupt:
        print()
