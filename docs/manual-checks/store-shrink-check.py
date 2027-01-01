#!/usr/bin/env python3
"""Upgrades a copy of your store with the code of this checkout, and checks what reads from it.

    python3 docs/manual-checks/store-shrink-check.py

The same command on Linux and macOS. It finds the store the installed gateway has open (or takes
--store), copies it, and does two things to the copy:

1. It upgrades the copy, so that repeated messages are stored once. The list of messages of every
   call is read before that with the code that wrote the store (taken from git) and after it with the
   code of this checkout, and the two must be the same for each call.
2. It builds a gateway from this checkout and runs it on the copy with its own config, ports and HOME
   until the old request bodies are stored as deltas. Then it compares the sha256 of every request
   body with what it was.

It writes nothing in the store it copies and does not touch the installed gateway. The copy is removed
at the end, also after a failure or Ctrl+C. It prints the sizes before and after and the time of each
step. Its output has no prompt, answer, project path or account of yours.

A copy that takes long lets the -wal file of the store grow for that time; the gateway shrinks it again.
Only a kill -9 of this script leaves the copy and its gateway behind: the folder is named llm-gateway-store-check-*.

Options: --store DIR (the folder that holds gateway.db), --work DIR (the copy is made in a new
folder inside it; the default is beside the store), --yes (do not ask).

Exit status: 0 all checks passed, 1 a check failed, 2 stopped before anything was copied,
130 ended by Ctrl+C.
"""
import argparse
import collections
import concurrent.futures
import contextlib
import hashlib
import importlib.util
import json
import os
import pathlib
import re
import shutil
import signal
import sqlite3
import subprocess
import sys
import tempfile
import time

HERE = pathlib.Path(__file__).resolve().parent
REPO = HERE.parents[1]


def load_upgrade_check():
    """The upgrade check beside this file: it already knows the login service, the copy-on-write
    clone and how to end cleanly on a signal."""
    sys.dont_write_bytecode = True
    spec = importlib.util.spec_from_file_location("upgrade_check", HERE / "upgrade-check.py")
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


uc = load_upgrade_check()
Stop, Interrupted, say, size, signals = uc.Stop, uc.Interrupted, uc.say, uc.size, uc.signals

PREFIX = "llm-gateway-store-check-"
STALL = 10 * 60       # seconds without one more body before the wait is given up
SETTLED = 10          # seconds with nothing left, for a gateway that had nothing to say
TELL = 5              # seconds between two lines of progress
NOT_LOOKED_AT = """SELECT COUNT(*), COALESCE(SUM(c.base IS NULL AND NOT EXISTS
  (SELECT 1 FROM whole_bodies w WHERE w.hash = c.hash)), 0) FROM
  (SELECT DISTINCT request_body AS hash FROM exchanges WHERE request_body IS NOT NULL) b
  JOIN content c ON c.hash = b.hash WHERE c.location = 'blob'"""
BLOB = re.compile(r"[0-9a-f]{62}(\.[0-9a-f]{64}\.delta)?")

# What reading one body can say.
SAME, UNREADABLE, WRONG, HIDDEN, NO_ANSWER = "same", "unreadable", "wrong", "hidden", "no answer"

Body = collections.namedtuple("Body", "size calls")  # calls: some request ids that sent it


def short(path):
    """A path with the home folder written as ~."""
    home = str(pathlib.Path.home())
    text = str(path)
    return "~" + text[len(home):] if text == home or text.startswith(home + os.sep) else text


# --- the store and the copy ---------------------------------------------------------------


def find_store(service=None):
    """The folder of the database the installed gateway has open. No guess from a config or a
    default place: either could name another store without a word."""
    hint = "; start it, or name the store with --store"
    try:
        service = service or (uc.Launchd() if sys.platform == "darwin" else uc.Systemd())
        pid = service.pid()
        if not pid:
            raise Stop("the installed gateway's login service does not run" + hint)
        found = {os.path.dirname(f) for f in service.open_files(pid) if os.path.basename(f) == "gateway.db"}
    except OSError as e:
        raise Stop(f"the installed gateway could not be asked for its store ({e.strerror}){hint}") from None
    if len(found) != 1:
        raise Stop(f"the installed gateway has {len(found)} stores open, not one; name the store with --store")
    return pathlib.Path(found.pop())


def walk_blobs(store):
    """(path from the store, size) of every file of blobs/. A file or folder that goes away while
    this looks is left out: a cleanup or the conversion of a running gateway removes files."""
    todo = ["blobs"]
    while todo:
        folder = todo.pop()
        try:
            with os.scandir(os.path.join(store, folder)) as entries:
                for e in entries:
                    rel = os.path.join(folder, e.name)
                    try:
                        if e.is_symlink():
                            raise Stop("the store's blobs folder holds a link; this script does not copy through links")
                        if e.is_dir():
                            todo.append(rel)
                        else:
                            yield rel, e.stat().st_size
                    except FileNotFoundError:
                        pass
        except FileNotFoundError:
            pass


def size_of(path):
    try:
        return os.path.getsize(path)
    except FileNotFoundError:
        return 0


def sizes(store):
    """(bytes of the blob files, bytes of the database with its -wal)."""
    return (sum(n for _, n in walk_blobs(store)),
            size_of(os.path.join(store, "gateway.db")) + size_of(os.path.join(store, "gateway.db-wal")))


def copy_database(src, dst):
    """SQLite's backup of src/gateway.db to dst/gateway.db.

    The source is opened mode=ro: no statement can write it. On a store in WAL mode a reader still
    notes its place in gateway.db-shm, and may make that file and an empty -wal when they are not
    there. When there is no -wal at all, no process has the database open and all of it is in
    gateway.db, so it is opened immutable=1, which creates nothing; if a gateway started meanwhile,
    the copy is made again the ordinary way.
    """
    db, wal = src / "gateway.db", src / "gateway.db-wal"
    if not wal.exists():
        before = os.stat(db)
        backup(db, dst / "gateway.db", source_query(src))
        after = os.stat(db)
        if not wal.exists() and (before.st_mtime_ns, before.st_size) == (after.st_mtime_ns, after.st_size):
            return
        os.unlink(dst / "gateway.db")
    backup(db, dst / "gateway.db", "?mode=ro")


def source_query(store):
    """How to open the source's database so that as little as can be is written: see
    copy_database."""
    return "?mode=ro" if (store / "gateway.db-wal").exists() else "?mode=ro&immutable=1"


def backup(src, dst, query):
    a = sqlite3.connect(src.as_uri() + query, uri=True, timeout=60, isolation_level=None)
    b = None
    try:
        # The read transaction holds one state of the database for the whole backup, so the writes
        # of a running gateway do not start it again from the first page.
        a.execute("BEGIN")
        a.execute("SELECT count(*) FROM sqlite_master").fetchone()
        b = sqlite3.connect(str(dst))
        told = [time.monotonic()]

        def progress(_, remaining, pages):
            if time.monotonic() - told[0] > TELL:
                told[0] = time.monotonic()
                say(f"  database: {100 * (pages - remaining) // max(pages, 1)} %")

        a.backup(b, pages=2000, progress=progress)
    finally:
        if b:
            b.close()
        a.close()
    os.chmod(dst, 0o600)


class Files:
    """Copies files of the source, as clones where the file system can. Never a hard link: the
    copy must share nothing that either side can change."""

    def __init__(self, src, dst):
        self.src, self.dst, self.clones = src, dst, True

    def copy(self, rel):
        """False when the source file is not there (any more)."""
        a, b = os.path.join(self.src, rel), os.path.join(self.dst, rel)
        if os.path.exists(b):
            return True
        os.makedirs(os.path.dirname(b), mode=0o700, exist_ok=True)
        try:
            if self.clones:
                if uc.clone(a, b):
                    return True
                self.clones = not os.path.exists(a)  # gone says nothing about clones
            with open(a, "rb") as f, open(b, "xb") as g:
                shutil.copyfileobj(f, g, 4 << 20)
        except FileNotFoundError:
            return False
        return True


def copy_blobs(files):
    entries = list(walk_blobs(files.src))
    total, done, told = sum(n for _, n in entries), 0, time.monotonic()
    os.makedirs(os.path.join(files.dst, "blobs"), mode=0o700, exist_ok=True)
    for i, (rel, n) in enumerate(entries):
        files.copy(rel)
        done += n
        if i % 100 == 0 and shutil.disk_usage(files.dst).free < uc.FLOOR:
            raise Stop(f"less than {size(uc.FLOOR)} is left on the disk")
        if time.monotonic() - told > TELL:
            told = time.monotonic()
            say(f"  files: {size(done)} of {size(total)}")
    return len(entries)


def blob_path(digest, base=None):
    name = digest[2:] + (f".{base}.delta" if base else "")
    return os.path.join("blobs", digest[:2], name)


def catch_up(files):
    """A gateway that runs on the source may have made a body smaller, or been upgraded, between
    the copy of the database and that of its files: a row of the copy still asks for the whole
    file, which is gone. Such a row is brought to the source's present form. The copy must have
    this checkout's schema. Returns how many rows that were, and how many bodies the source has a
    file for that the copy could not be given."""
    copy = sqlite3.connect(os.path.join(files.dst, "gateway.db"))
    source, converted = None, False
    moved = short = 0
    try:
        wanted = copy.execute("SELECT hash, base FROM content WHERE location = 'blob'").fetchall()
        for digest, base in wanted:
            if os.path.exists(os.path.join(files.dst, blob_path(digest, base))):
                continue
            if not source:  # opened only when a file is missing
                source = sqlite3.connect((files.src / "gateway.db").as_uri() + source_query(files.src),
                                         uri=True, timeout=30)
                converted = "base" in [r[1] for r in source.execute("PRAGMA table_info(content)")]
            now = source.execute("SELECT base FROM content WHERE hash = ?", (digest,)).fetchone() \
                if converted else (None,)
            if not now:
                continue  # a cleanup removed it from the source
            full = now[0] and blob_path(now[0])
            if (full and copy.execute("SELECT 1 FROM content WHERE hash = ? AND base IS NULL", (now[0],)).fetchone()
                    and (os.path.exists(os.path.join(files.dst, full)) or files.copy(full))
                    and files.copy(blob_path(digest, now[0]))):
                copy.execute("UPDATE content SET base = ? WHERE hash = ?", (now[0], digest))
                moved += 1
            elif os.path.exists(os.path.join(files.src, blob_path(digest, now[0]))):
                short += 1
        copy.commit()
    finally:
        if source:
            source.close()
        copy.close()
    return moved, short


# --- the bodies ---------------------------------------------------------------------------


def list_bodies(copy):
    """Every request body a call of the copy names, and the calls (request id to body)."""
    bodies, calls = {}, {}
    rows = uc.ask_db(copy, "SELECT e.request_id, e.request_body, c.size FROM exchanges e "
                           "LEFT JOIN content c ON c.hash = e.request_body WHERE e.request_body IS NOT NULL "
                           "ORDER BY e.started_at DESC")
    for call, digest, n in rows:
        calls[call] = digest
        body = bodies.setdefault(digest, Body(n, []))
        if len(body.calls) < 5:
            body.calls.append(call)
    return bodies, calls


def judge(code, out, digest, n):
    """What the output of `gateway dump -raw` says about the request body."""
    if code != 0:
        return HIDDEN if b"exchange not found" in out else NO_ANSWER
    start = out.find(b"\n") + 1  # after the line of the call
    end = out.find(b"\n", start)
    title = out[start:end]
    if not start or end < 0 or not title.startswith(b"== request body"):
        return NO_ANSWER
    if title == b"== request body (content unavailable)":
        return UNREADABLE
    if n is None:
        return NO_ANSWER
    body, rest = out[end + 1:end + 1 + n], out[end + 1 + n:]
    after = b"== response body"
    if not (rest.startswith(b"\n" + after) or (rest.startswith(after) and (not body or body.endswith(b"\n")))):
        return WRONG
    return SAME if hashlib.sha256(body).hexdigest() == digest else WRONG


def read_body(gateway, digest, body):
    result = HIDDEN
    for call in body.calls:
        done = subprocess.run([*gateway.command("dump"), "-raw", call], env=gateway.env, cwd=gateway.folder,
                              stdin=subprocess.DEVNULL, capture_output=True, timeout=300, start_new_session=True)
        result = judge(done.returncode, done.stdout, digest, body.size)
        if result != HIDDEN:  # a call a cleanup has marked: another one may have the same body
            break
    return result


def read_bodies(gateway, bodies, when):
    """Reads every body through `gateway dump -raw`, the one command that gives the exact bytes
    of a stored body, a few at a time. Only the verdict of each is kept."""
    results, told = {}, time.monotonic()
    pool = concurrent.futures.ThreadPoolExecutor(min(4, os.cpu_count() or 1))
    try:
        jobs = {pool.submit(read_body, gateway, d, b): d for d, b in bodies.items()}
        for job in concurrent.futures.as_completed(jobs):
            try:
                results[jobs[job]] = job.result()
            except subprocess.TimeoutExpired:
                results[jobs[job]] = NO_ANSWER
            if time.monotonic() - told > TELL:
                told = time.monotonic()
                say(f"  read {when}: {len(results):,} of {len(bodies):,}")
    finally:
        pool.shutdown(wait=True, cancel_futures=True)
    return results


# --- the lists of messages ----------------------------------------------------------------
#
# `Events` of a call is read through two small Go programs, built for this run: one with the code
# that wrote the store, one with this checkout's. Each writes one hash for each call.

LISTS_SCHEMA = 11  # from this version on, a store keeps repeated messages once
# The version of a store, and the last code that writes it.
OLD_CODE = {6: ("1.0.0", "7a377cf0e3dcc07c7f97dd0ec42099377a64a209"),
            7: ("1.1.0", "136da7166ac8caaa9c64d3cb33468954b4d8242c"),
            8: ("1.2.0", "0e04deb4590cd6bca6ffdda921e26d0d74dffdc7"),
            9: ("1.3.0", "61fa09624f1f0847c4d834bfafb16c6a379493e1"),
            10: ("the build before this one (97bd084)", "97bd0843bf147ff0fc89c3178b0f2f3bb338fe35")}
LIST_PACKAGE = "cmd/zz-list-check"  # exists only in a build of this script
UPGRADE_WAIT = 4 * 60 * 60

HASHES_GO = """package main

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/store"
)

var commands = map[string]func(args []string) error{"hashes": hashes}

func main() {
	if err := commands[os.Args[1]](os.Args[2:]); err != nil {
		_ = os.WriteFile(os.Args[len(os.Args)-1]+".error", []byte(err.Error()), 0o600)
		os.Exit(1)
	}
}

// hashes STORE IDS OUT writes, for each call of IDS, the hash of its whole list and its number of rows.
func hashes(args []string) error {
	ids, err := os.ReadFile(args[1])
	if err != nil {
		return err
	}
	r, err := store.OpenReader(args[0])
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	var all []string
	if err := json.Unmarshal(ids, &all); err != nil {
		return err
	}
	out := map[string][2]any{}
	told := time.Now()
	for i, id := range all {
		rows, err := r.Events(id)
		if errors.Is(err, store.ErrNotFound) {
			out[id] = [2]any{"hidden", 0}
			continue
		}
		if err != nil {
			return err
		}
		h := sha256.New()
		var b []byte
		text := func(s string) {
			b = binary.AppendUvarint(b, uint64(len(s)))
			b = append(b, s...)
		}
		for _, e := range rows {
			b = b[:0]
			text(e.RequestID)
			b = binary.AppendVarint(b, int64(e.Seq))
			text(e.Kind)
			b = binary.AppendVarint(b, int64(e.SchemaVersion))
			text(e.PrincipalID)
			text(e.Source)
			text(fmt.Sprint(e.Partial))
			text(e.ContentHash)
			text(e.ToolCallID)
			text(string(e.Payload))
			h.Write(b)
		}
		out[id] = [2]any{fmt.Sprintf("%x", h.Sum(nil)), len(rows)}
		if time.Since(told) > 5*time.Second {
			told = time.Now()
			fmt.Printf("  %d of %d calls\\n", i+1, len(all))
		}
	}
	doc, err := json.Marshal(out)
	if err != nil {
		return err
	}
	return os.WriteFile(args[2], doc, 0o600)
}
"""

UPGRADE_GO = """package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/store"
)

func init() { commands["upgrade"] = upgrade }

type step struct {
	Name    string
	Seconds float64
}

// upgrade STORE OUT upgrades the store as a gateway does at its start, and times each step.
func upgrade(args []string) error {
	var steps []step
	var at, told time.Time
	end := func() {
		if n := len(steps); n > 0 {
			steps[n-1].Seconds = time.Since(at).Seconds()
		}
	}
	progress := func(p store.UpgradeProgress) {
		if n := len(steps); n == 0 || steps[n-1].Name != p.Step {
			end()
			steps, at = append(steps, step{Name: p.Step}), time.Now()
		} else if time.Since(told) < 5*time.Second {
			return
		}
		told = time.Now()
		fmt.Println("  " + p.Words())
		//stop-here
	}
	s, err := store.OpenWith(context.Background(), args[0], zap.NewNop(), store.OpenOptions{Progress: progress})
	end()
	if err != nil {
		var noRoom *store.NoRoomError
		if errors.As(err, &noRoom) {
			return errors.New(noRoom.Reason())
		}
		return err
	}
	if err := s.Close(); err != nil {
		return err
	}
	r, err := store.OpenReader(args[0])
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	still, err := r.WithContext(context.Background()).FileToShrink()
	if err != nil {
		return err
	}
	out, err := json.Marshal(map[string]any{"steps": steps, "still_to_shrink": still})
	if err != nil {
		return err
	}
	return os.WriteFile(args[1], out, 0o600)
}
"""

STEP_NAMES = {"share": "storing repeated messages once", "compare": "comparing every call with its old form",
              "finish": "removing the old rows", "rewrite": "making the file smaller",
              "wait": "waiting for another program"}


def schema_of(folder):
    return uc.ask_db(folder, "PRAGMA user_version")[0][0]


class ListCode:
    """The two programs, built in folder and run there."""

    def __init__(self, folder, env):
        self.folder, self.env = folder, env
        self.new, self.old = folder / "lists-new", folder / "lists-old"
        self.go = shutil.which("go")

    def build(self, out, cwd, *more):
        done = uc.run([self.go, "build", "-trimpath", *more, "-o", out, "./" + LIST_PACKAGE], 1800, cwd=cwd)
        if done.code:
            raise Stop("the build of the program that reads the lists failed:\n" + done.err.strip()[-2000:])

    def build_new(self):
        """With this checkout's working tree; the overlay adds the program without writing in it."""
        replace = {}
        for name, text in (("main.go", HASHES_GO), ("upgrade.go", UPGRADE_GO)):
            path = self.folder / name
            path.write_text(text)
            replace[str(REPO / LIST_PACKAGE / name)] = str(path)
        overlay = self.folder / "overlay.json"
        overlay.write_text(json.dumps({"Replace": replace}))
        self.build(self.new, REPO, "-overlay", str(overlay))

    def build_old(self, version):
        if version not in OLD_CODE:
            raise Stop(f"the store has version {version}, which no gateway from 1.0.0 on writes")
        name, commit = OLD_CODE[version]
        say(f"building the reader of gateway {name}, which wrote this store")
        git = shutil.which("git")
        if not git:
            raise Stop("git is not installed")
        have = [git, "cat-file", "-e", commit + "^{commit}"]
        if uc.run(have, cwd=REPO).code:
            say("  getting its code from origin")
            shallow = uc.run([git, "rev-parse", "--is-shallow-repository"], cwd=REPO).out.strip() == "true"
            uc.run([git, "fetch", "--quiet", "--no-tags", *(["--depth=1"] if shallow else []), "origin", commit], 600, cwd=REPO)
            if uc.run(have, cwd=REPO).code:
                raise Stop(f"the code of gateway {name} is not in this checkout; run `git fetch origin --tags` and try again")
        tree, tar = self.folder / "old", self.folder / "old.tar"
        tree.mkdir()
        if uc.run([git, "archive", "--format=tar", "-o", tar, commit], cwd=REPO).code \
                or uc.run([uc.tool("tar"), "-xf", tar, "-C", tree]).code:
            raise Stop(f"the code of gateway {name} could not be taken out of git")
        (tree / LIST_PACKAGE).mkdir(parents=True)
        (tree / LIST_PACKAGE / "main.go").write_text(HASHES_GO)
        self.build(self.old, tree)

    def ran(self, program, args, out):
        done = uc.run([program, *args, out], UPGRADE_WAIT, show=True, env=self.env, cwd=self.folder)
        if done.code:
            try:
                why = pathlib.Path(str(out) + ".error").read_text().replace(str(self.folder / "store"), "the copy")
            except OSError:
                why = done.err or f"exit status {done.code}"
            raise Stop(why)

    def read(self, program, copy, calls):
        """Call id to (hash of its list, number of rows)."""
        ids, out = self.folder / "calls.json", self.folder / (program.name + ".json")
        ids.write_text(json.dumps(calls))
        self.ran(program, ["hashes", copy, ids], out)
        return {call: tuple(v) for call, v in json.loads(out.read_text()).items()}

    def upgrade(self, copy):
        out = self.folder / "upgrade.json"
        try:
            self.ran(self.new, ["upgrade", copy], out)
        except Stop as e:
            raise Stop(f"the upgrade of the copy failed: {e}") from None
        return json.loads(out.read_text())


# --- the throwaway gateway ----------------------------------------------------------------


class Gateway:
    """The checkout's gateway with a config and a HOME of its own, in folder."""

    def __init__(self, folder, copy):
        self.folder, self.copy = folder, copy
        self.binary, self.config = folder / "gateway", folder / "config.yaml"
        self.log = folder / "gateway.log"
        self.process = None
        for name in ("home", "tmp"):
            (folder / name).mkdir(mode=0o700)
        # Nothing of this shell's environment: no GATEWAY_*, XDG_* or ANTHROPIC_*.
        self.env = {"HOME": str(folder / "home"), "TMPDIR": str(folder / "tmp"), "PATH": uc.SYSTEM_PATH, "LC_ALL": "C"}
        # Port 0 is a free port. No page, no effect sensors, no cleanup by age, and an upstream
        # that nothing listens on: this gateway has no work but the store.
        self.config.write_text(
            'listen_addr: "127.0.0.1:0"\n'
            "upstreams:\n  anthropic:\n    base_url: \"http://127.0.0.1:9\"\n"
            f"capture:\n  dir: {json.dumps(str(copy))}\n"
            "ui:\n  enabled: false\n"
            "effects:\n  enabled: false\n")

    def build(self):
        say("building the gateway of this checkout")
        go = shutil.which("go")
        if not go:
            raise Stop("go is not installed: https://go.dev/doc/install")
        done = uc.run([go, "build", "-o", self.binary, "./cmd/gateway"], 900, cwd=REPO)
        if done.code:
            raise Stop("the build failed; `go build ./cmd/gateway` in this checkout says why")

    def command(self, name):
        return [str(self.binary), name, "-config", str(self.config)]

    def start(self):
        with open(self.log, "ab") as log, signals:  # no signal between the start and the note of it
            self.process = subprocess.Popen([str(self.binary), "-config", str(self.config)], env=self.env,
                                            cwd=self.folder, stdin=subprocess.DEVNULL, stdout=log,
                                            stderr=log, start_new_session=True)

    def lines(self):
        """The messages of its log: fixed texts of the gateway, and their levels."""
        out = []
        try:
            with open(self.log, "rb") as f:
                for line in f:
                    try:
                        entry = json.loads(line)
                        out.append((entry.get("level"), entry.get("msg", "")))
                    except (ValueError, AttributeError):
                        pass
        except FileNotFoundError:
            pass
        return out

    def stop(self):
        p = self.process
        if not p or p.poll() is not None:
            return
        p.terminate()
        try:
            p.wait(60)
        except subprocess.TimeoutExpired:
            p.kill()
            p.wait()


def convert(gateway, stall):
    """Runs the gateway until the conversion is over. Returns how it ended, "" when well."""
    say("starting it on the copy; the conversion begins 45 s after the start")
    gateway.start()
    best, moved, told, settled = -1, time.monotonic(), time.monotonic(), None
    waits_disk = False
    try:
        while True:
            lines = [msg for _, msg in gateway.lines()]
            try:
                total, left = uc.ask_db(gateway.copy, NOT_LOOKED_AT)[0]
            except sqlite3.OperationalError:
                if signals.fired:
                    raise Interrupted from None
                total, left = 0, -1  # busy
            now = time.monotonic()
            if left >= 0 and total - left > best:
                best, moved = total - left, now
            if any(m == "older calls were made smaller" for m in lines):
                return ""
            if any(m.startswith("making older calls smaller stopped") for m in lines):
                return "the gateway gave the conversion up"
            if gateway.process.poll() is not None:
                errors = [msg for level, msg in gateway.lines() if level in ("error", "fatal")]
                return "the gateway ended by itself" + (": " + errors[-1] if errors else "")
            if left == 0:
                settled = settled or now
                if now - settled > SETTLED:
                    return ""
            if not waits_disk and any(m.startswith("making older calls smaller waits: the disk") for m in lines):
                waits_disk = True
                say("  it waits for disk: less than 1 GiB is free")
            if now - moved > stall:
                why = " while it waited for disk space" if waits_disk else ""
                return f"no progress in {stall:.0f} s{why}, at {max(best, 0):,} of {total:,}"
            if now - told > TELL and left >= 0:
                told = now
                say(f"  made smaller: {total - left:,} of {total:,}" + ("" if best > 0 else " (not begun)"))
            time.sleep(0.5)
    finally:
        gateway.stop()


# --- the checks ---------------------------------------------------------------------------
# One function each: it gets what the run found and returns (passed, detail). A new check is a
# new function and a line in CHECKS.


def check_database(run):
    answer = uc.ask_db(run.copy, "PRAGMA quick_check")
    return answer == [("ok",)], "quick_check " + ("is ok" if answer == [("ok",)] else "found faults")


def check_copy(run):
    if run.short:
        return False, f"{run.short:,} files of the store did not come with it; run the check again"
    return True, "every file the store has for a body came with it"


def check_conversion(run):
    total, left = uc.ask_db(run.copy, NOT_LOOKED_AT)[0]
    deltas = uc.ask_db(run.copy, "SELECT count(*) FROM content WHERE base IS NOT NULL")[0][0]
    detail = f"{total - left:,} of {total:,} bodies in files looked at, {deltas:,} are deltas"
    if run.conversion:
        detail = f"{run.conversion}; {detail}"
    return not run.conversion and left == 0, detail


def check_bodies(run):
    before, after = run.before, run.after
    readable = [d for d, r in before.items() if r == SAME]
    lost = [d for d in readable if after.get(d) != SAME]
    # A body that reads as other bytes is worse than one that does not read, whatever it was before.
    wrong = [d for d, r in before.items() if r not in (SAME, WRONG) and after.get(d) == WRONG]
    unasked = sum(r == NO_ANSWER for r in before.values())
    counts = collections.Counter(before.values())
    detail = f"{len(readable) - len(lost):,} of {len(readable):,} read the same"
    if counts[UNREADABLE]:
        kept = sum(r == UNREADABLE and (run.copy / blob_path(d)).exists() for d, r in before.items())
        detail += f"; {counts[UNREADABLE]:,} could not be read before either (not counted)"
        if kept:
            detail += f", {kept:,} of them with a file, which is damaged or which this version cannot read"
    if counts[WRONG]:
        detail += f"; {counts[WRONG]:,} held other bytes before the conversion already (not counted)"
    if counts[HIDDEN]:
        detail += f"; {counts[HIDDEN]:,} belong to calls a cleanup is removing (not counted)"
    if unasked:
        detail += f"; {unasked:,} could not be asked for"
    if lost:
        detail += f"; {len(lost):,} lost, such as " + ", ".join(d[:12] for d in lost[:3])
    if wrong:
        detail += f"; {len(wrong):,} read as other bytes now, such as " + ", ".join(d[:12] for d in wrong[:3])
    nothing = not readable
    if nothing:
        detail += "; no body could be read, so nothing was checked"
    return not lost and not wrong and not unasked and not nothing, detail


def check_calls(run):
    _, calls = list_bodies(run.copy)
    changed = sum(calls.get(c) != d for c, d in run.calls.items())
    return not changed, f"{len(run.calls) - changed:,} of {len(run.calls):,}"


def check_deltas(run):
    bad = uc.ask_db(run.copy, "SELECT count(*) FROM content d LEFT JOIN content f ON f.hash = d.base "
                              "WHERE d.base IS NOT NULL AND (f.hash IS NULL OR f.base IS NOT NULL)")[0][0]
    return not bad, f"{bad:,} deltas lean on something else" if bad else "none leans on a delta"


def check_smaller(run):
    still = run.upgraded["still_to_shrink"]
    if still:
        return False, f"nothing is lost, but the file could not be made smaller; that needs about {size(still)} of free space"
    return True, "the database file needs no more work"


def check_lists(run):
    if run.lists is None:
        return True, "the store was in the new form already, so there is no old list to compare"
    before, after = run.lists
    changed = sorted(c for c in before.keys() | after.keys() if before.get(c) != after.get(c))
    rows = sum(n for _, n in before.values())
    detail = f"{len(before) - len(changed):,} of {len(before):,} calls are the same, {rows:,} rows"
    hidden = sum(d == "hidden" for d, _ in before.values())
    if hidden:
        detail += f"; {hidden:,} of the calls are being removed by a cleanup and show nothing, before and after"
    if changed:
        detail += "; different, such as " + ", ".join(changed[:3])
    return not changed, detail


CHECKS = [
    ("the copy of the database is sound", check_database),
    ("every call has the same list of messages as before the upgrade", check_lists),
    ("the upgrade made the file of the database smaller", check_smaller),
    ("the copy is whole", check_copy),
    ("the old request bodies were made smaller", check_conversion),
    ("every request body reads the same", check_bodies),
    ("every call still names its body", check_calls),
    ("every delta stands on a full copy", check_deltas),
]


# --- the run ------------------------------------------------------------------------------


class Run:
    def __init__(self, args):
        self.args = args
        self.store = self.folder = self.copy = self.gateway = None
        self.calls, self.before, self.after = {}, {}, {}
        self.conversion = ""
        self.short = 0
        self.lists = self.upgraded = None  # the lists: (before, after), each call id to (hash, rows)
        self.times = []

    @contextlib.contextmanager
    def timed(self, name):
        began = time.monotonic()
        yield
        self.times.append((name, time.monotonic() - began))

    def plan(self):
        """Everything that can be found out before anything is made."""
        store = self.args.store or find_store()
        self.store = pathlib.Path(store).resolve()
        if not (self.store / "gateway.db").is_file():
            raise Stop(f"there is no gateway.db in {short(self.store)}")
        if (self.store / "gateway.db").is_symlink() or (self.store / "blobs").is_symlink():
            raise Stop("the store's database or blobs folder is a link; this script does not copy through links")
        parent = self.args.work or self.store.parent
        if not self.args.work and not os.access(parent, os.W_OK):
            parent = pathlib.Path.home()
        self.parent = pathlib.Path(parent).resolve()
        if self.parent == self.store or self.store in self.parent.parents:
            raise Stop("the folder for the copy is inside the store")
        if not self.parent.is_dir():
            raise Stop(f"{short(self.parent)} is not a folder")
        blobs, database = sizes(self.store)
        # Upgrading the copy takes, for a while, up to the size of its database once more.
        copy = blobs + 2 * database
        need, free = copy + uc.SPARE, shutil.disk_usage(self.parent).free
        if free < need:
            raise Stop(f"not enough room in {short(self.parent)}: the copy and its upgrade need {size(copy)} and "
                       f"{size(uc.SPARE)} must stay free, but only {size(free)} is free")
        say(f"store: {short(self.store)} ({size(blobs + database)})")
        say(f"It will copy it into a new folder in {short(self.parent)}, build the gateway of this checkout,")
        say("upgrade the copy and compare the messages of every call, run the new gateway on it until the")
        say("old request bodies are smaller, compare every request body, and remove the copy.")
        say("The store itself and the installed gateway are left alone.")
        self.ask()

    def ask(self):
        if self.args.yes:
            return
        if not sys.stdin.isatty():
            raise Stop("there is no terminal to ask in: pass --yes to go on without asking")
        try:
            answer = input("Go on? [y/N] ")
        except EOFError:
            answer = ""
        if answer.strip().lower() not in ("y", "yes"):
            raise Stop("nothing was done")

    def make(self):
        with signals:  # no signal between the making of the folder and the note of it
            self.folder = pathlib.Path(tempfile.mkdtemp(prefix=PREFIX, dir=self.parent))

    def work(self):
        self.copy = self.folder / "store"
        self.copy.mkdir(mode=0o700)
        self.gateway = Gateway(self.folder, self.copy)
        code = ListCode(self.folder, self.gateway.env)
        with self.timed("building this checkout"):  # first: a checkout that does not build costs no copy
            self.gateway.build()
            code.build_new()
        say("copying the database")
        with self.timed("copying the database"):
            copy_database(self.store, self.copy)
        version = schema_of(self.copy)
        if version < LISTS_SCHEMA:
            with self.timed("building the old reader"):
                code.build_old(version)
        say("copying the files")
        files = Files(self.store, self.copy)
        with self.timed("copying the files"):
            copy_blobs(files)
        self.size_before = sizes(self.copy)
        calls = [r[0] for r in uc.ask_db(self.copy, "SELECT request_id FROM exchanges ORDER BY started_at")]
        before = None
        if version < LISTS_SCHEMA:
            say(f"reading the messages of {len(calls):,} calls with the old code")
            with self.timed("reading every list with the old code"):
                before = code.read(code.old, self.copy, calls)
        say("upgrading the copy")
        with self.timed("upgrading the copy, all of it"):
            self.upgraded = code.upgrade(self.copy)
        self.size_upgraded = sizes(self.copy)
        if before is not None:
            say("reading them again with the code of this checkout")
            with self.timed("reading every list with the new code"):
                self.lists = (before, code.read(code.new, self.copy, calls))
        moved, self.short = catch_up(files)
        say("copied, " + ("as copy-on-write clones" if files.clones else "byte by byte")
            + (f"; {moved:,} bodies were made smaller by the running gateway meanwhile" if moved else ""))
        bodies, self.calls = list_bodies(self.copy)
        say(f"reading {len(bodies):,} request bodies as they are now")
        with self.timed("reading every request body"):
            self.before = read_bodies(self.gateway, bodies, "before")
        with self.timed("making the old request bodies smaller"):
            self.conversion = convert(self.gateway, self.args.stall)
        self.size_after = sizes(self.copy)
        say("reading them again")
        with self.timed("reading every request body again"):
            self.after = read_bodies(self.gateway, bodies, "after")

    def report(self):
        failed = 0
        say()
        for name, check in CHECKS:
            ok, detail = check(self)
            failed += not ok
            say(("pass  " if ok else "FAIL  ") + f"{name}: {detail}")
        for what, i in (("files", 0), ("database", 1)):
            say(f"{what}: {size(self.size_before[i])} before, {size(self.size_upgraded[i])} after the upgrade, "
                f"{size(self.size_after[i])} at the end")
        say("time of each step:")
        for name, seconds in self.times:
            say(f"  {seconds:8.1f} s  {name}")
            if name == "upgrading the copy, all of it":
                for step in self.upgraded["steps"] or []:
                    say(f"  {step['Seconds']:8.1f} s    of it {STEP_NAMES.get(step['Name'], step['Name'])}")
        return failed

    def clear(self):
        if self.gateway:
            self.gateway.stop()
        if self.folder:
            shutil.rmtree(self.folder, ignore_errors=True)
            if self.folder.exists():
                say(f"FAIL  the copy could not be removed: remove {short(self.folder)} yourself")
                return False
        return True


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__.split("\n")[0])
    parser.add_argument("--store", type=pathlib.Path, help="the folder that holds gateway.db")
    parser.add_argument("--work", type=pathlib.Path, help="the copy is made in a new folder inside this one")
    parser.add_argument("--yes", action="store_true", help="do not ask")
    parser.add_argument("--stall", type=float, default=STALL, help="seconds without progress before it gives up")
    run = Run(parser.parse_args(argv))
    signals.listen()
    started, code, failed = time.monotonic(), 0, 0
    try:
        run.plan()
        run.make()
        run.work()
        failed = run.report()
        code = 1 if failed else 0
    except BaseException as e:  # whatever ends it, the copy goes
        code = 1 if run.folder else 2
        if isinstance(e, (Interrupted, KeyboardInterrupt)) or signals.fired:
            code = 130
            say("\ninterrupted")
        elif isinstance(e, Stop):
            failed = 1 if run.folder else 0
            say(("FAIL  " if run.folder else "") + str(e))
        elif isinstance(e, (OSError, sqlite3.Error)):
            failed = 1
            # The number and the text of the system, never the path it names.
            say("FAIL  stopped: " + (getattr(e, "strerror", None) or str(e)))
        else:
            raise
    finally:
        signals.ignore()
        removed = run.clear()
        if not removed:
            code = code or 1
            failed += 1
    if run.folder:
        say(f"time: {(time.monotonic() - started) / 60:.1f} minutes" + ("; the copy is removed" if removed else ""))
        if code != 130:
            say("PASS" if code == 0 else f"{max(failed, 1)} FAILED")
    return code


if __name__ == "__main__":
    sys.exit(main())
