#!/usr/bin/env python3
"""Unit tests of store-shrink-check.py: python3 -I docs/manual-checks/store_shrink_check_test.py

They touch only a temp folder and build no gateway. The tests of the message lists build the small
programs that read and upgrade a store, and run them on the store of 1.3.0 in cmd/gateway/testdata.
TestStoreShrinkCheckScript in internal/install runs this file, in CI on Linux and macOS.
"""
import contextlib
import errno
import hashlib
import importlib.util
import io
import os
import pathlib
import resource
import signal
import sqlite3
import sys
import tarfile
import tempfile
import time
import unittest
import unittest.mock

HERE = pathlib.Path(__file__).resolve().parent
sys.dont_write_bytecode = True
spec = importlib.util.spec_from_file_location("store_shrink_check", HERE / "store-shrink-check.py")
ssc = importlib.util.module_from_spec(spec)
spec.loader.exec_module(ssc)

A, B = "a" * 64, "b" * 64
SCHEMA = "CREATE TABLE content (hash TEXT PRIMARY KEY, location TEXT, base TEXT)"


def tree(root):
    return {str(p.relative_to(root)): (p.read_bytes(), p.stat().st_mtime_ns) for p in root.rglob("*") if p.is_file()}


class Case(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.tmp = pathlib.Path(tmp.name).resolve()
        self.src, self.dst = self.tmp / "src", self.tmp / "dst"
        self.src.mkdir()
        self.dst.mkdir()

    def database(self, folder, *rows):
        db = sqlite3.connect(folder / "gateway.db")
        db.execute("PRAGMA journal_mode = WAL")
        db.execute(SCHEMA)
        db.executemany("INSERT INTO content VALUES (?, 'blob', ?)", rows)
        db.commit()
        db.close()

    def blob(self, folder, digest, base=None, data=b"x"):
        path = folder / ssc.blob_path(digest, base)
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_bytes(data)
        return path


class Verdict(Case):
    """What makes the run PASS or FAIL: the check of the bodies."""

    def check(self, before, after):
        run = ssc.Run(None)
        run.copy, run.before, run.after = self.dst, before, after
        return ssc.check_bodies(run)

    def test_same(self):
        ok, detail = self.check({A: ssc.SAME, B: ssc.SAME}, {A: ssc.SAME, B: ssc.SAME})
        self.assertTrue(ok)
        self.assertIn("2 of 2", detail)

    def test_every_way_to_fail(self):
        for name, before, after in (
                ("lost", ssc.SAME, ssc.UNREADABLE), ("wrong", ssc.SAME, ssc.WRONG),
                ("not asked again", ssc.SAME, None), ("no answer after", ssc.SAME, ssc.NO_ANSWER),
                ("hidden after", ssc.SAME, ssc.HIDDEN), ("no answer before", ssc.NO_ANSWER, ssc.SAME),
                ("wrong after unreadable", ssc.UNREADABLE, ssc.WRONG), ("wrong after hidden", ssc.HIDDEN, ssc.WRONG)):
            with self.subTest(name):
                ok, _ = self.check({A: ssc.SAME, B: before}, {A: ssc.SAME, B: after})
                self.assertFalse(ok)

    def test_nothing_read_is_no_pass(self):
        self.assertFalse(self.check({}, {})[0])
        self.assertFalse(self.check({A: ssc.UNREADABLE}, {A: ssc.UNREADABLE})[0])

    def test_unreadable_before_is_told_apart(self):
        self.blob(self.dst, B)
        ok, detail = self.check({A: ssc.SAME, B: ssc.UNREADABLE}, {A: ssc.SAME, B: ssc.UNREADABLE})
        self.assertTrue(ok)
        self.assertIn("1 of them with a file", detail)
        ok, detail = self.check({A: ssc.SAME, B: ssc.WRONG}, {A: ssc.SAME, B: ssc.WRONG})
        self.assertTrue(ok)
        self.assertIn("other bytes before the conversion already", detail)

    def test_a_copy_that_stays_is_a_failure(self):
        out = io.StringIO()

        def stays(run):
            return False

        def nothing(run):
            pass

        def make(run):
            run.folder = self.dst

        with unittest.mock.patch.multiple(ssc.Run, plan=nothing, make=make, work=nothing, report=lambda run: 0, clear=stays), \
                unittest.mock.patch.object(ssc.signals, "listen"), unittest.mock.patch.object(ssc.signals, "ignore"), \
                contextlib.redirect_stdout(out):
            self.assertEqual(ssc.main(["--yes"]), 1)
        self.assertNotIn("the copy is removed", out.getvalue())
        self.assertIn("1 FAILED", out.getvalue())


class Judge(unittest.TestCase):
    def verdict(self, body, printed=None, code=0):
        printed = body if printed is None else printed
        newline = b"" if not printed or printed.endswith(b"\n") else b"\n"
        out = b'{"request_id":"r"}\n== request body\n' + printed + newline + b"== response body\nhi\n"
        return ssc.judge(code, out, hashlib.sha256(body).hexdigest(), len(body))

    def test_exact_bytes(self):
        for body in (b"", b"{}", b"{}\n", b"\x1f\x8b\x00\n== response body\n\xff"):
            self.assertEqual(self.verdict(body), ssc.SAME, body)

    def test_other_bytes(self):
        self.assertEqual(self.verdict(b"abc", b"abd"), ssc.WRONG)
        self.assertEqual(self.verdict(b"abc", b"abcd"), ssc.WRONG)
        self.assertEqual(self.verdict(b"abc", b"ab"), ssc.WRONG)

    def test_no_body(self):
        out = b"{}\n== request body (content unavailable)\n== response body\n"
        self.assertEqual(ssc.judge(0, out, A, 3), ssc.UNREADABLE)
        self.assertEqual(ssc.judge(1, b"dump failed: exchange not found", A, 3), ssc.HIDDEN)
        self.assertEqual(ssc.judge(1, b"dump failed: cannot read store", A, 3), ssc.NO_ANSWER)
        self.assertEqual(ssc.judge(0, b"", A, 3), ssc.NO_ANSWER)


class Copy(Case):
    def test_source_is_left_as_it_is(self):
        self.database(self.src, (A, None), (B, None))  # B's file is missing already
        self.blob(self.src, A)
        before = tree(self.src)
        ssc.copy_database(self.src, self.dst)
        files = ssc.Files(self.src, self.dst)
        self.assertEqual(ssc.copy_blobs(files), 1)
        self.assertEqual(ssc.catch_up(files), (0, 0))
        self.assertEqual(tree(self.src), before)
        copy = self.dst / ssc.blob_path(A)
        self.assertEqual(copy.read_bytes(), b"x")
        self.assertFalse(os.path.samefile(copy, self.src / ssc.blob_path(A)), "a hard link")
        self.assertFalse(files.copy(ssc.blob_path("c" * 64)), "a file that is gone is not an error")

    def test_open_database(self):
        self.database(self.src)
        writer = sqlite3.connect(self.src / "gateway.db")
        self.addCleanup(writer.close)
        writer.execute("INSERT INTO content VALUES (?, 'blob', NULL)", (A,))
        writer.commit()  # in the -wal only
        ssc.copy_database(self.src, self.dst)
        db = sqlite3.connect(self.dst / "gateway.db")
        self.addCleanup(db.close)
        self.assertEqual(db.execute("SELECT hash FROM content").fetchall(), [(A,)])

    def test_made_smaller_meanwhile(self):
        self.database(self.dst, (A, None), (B, None))  # the copy still asks for B whole
        self.blob(self.dst, A)
        self.database(self.src, (A, None), (B, A))
        self.blob(self.src, A)
        self.blob(self.src, B, A)
        self.assertEqual(ssc.catch_up(ssc.Files(self.src, self.dst)), (1, 0))
        self.assertTrue((self.dst / ssc.blob_path(B, A)).is_file())

    def test_the_delta_came_with_the_files(self):
        self.database(self.dst, (A, None), (B, None))
        self.blob(self.dst, A)
        self.blob(self.dst, B, A)  # copied with the other files, after the conversion
        self.database(self.src, (A, None), (B, A))
        self.blob(self.src, A)
        self.blob(self.src, B, A)
        self.assertEqual(ssc.catch_up(ssc.Files(self.src, self.dst)), (1, 0))

    def test_a_file_that_did_not_come(self):
        self.database(self.src, (A, None))
        self.database(self.dst, (A, None), (B, None))  # B: gone from the source, so not missed
        self.blob(self.src, A)
        self.assertEqual(ssc.catch_up(ssc.Files(self.src, self.dst)), (0, 1))


class Find(Case):
    class Service:
        def __init__(self, pid, files):
            self.number, self.files = pid, files

        def pid(self):
            return self.number

        def open_files(self, _):
            return self.files

    def test_the_open_database(self):
        open_files = {"/x/gateway.db", "/x/gateway.db-wal", "/y/log"}
        self.assertEqual(ssc.find_store(self.Service(7, open_files)), pathlib.Path("/x"))

    def test_no_guess(self):
        for service in (self.Service(0, set()), self.Service(7, set()),
                        self.Service(7, {"/x/gateway.db", "/y/gateway.db"})):
            with self.assertRaises(ssc.Stop):
                ssc.find_store(service)


class Command(Case):
    def test_nothing_is_made_without_an_answer(self):
        self.database(self.src)
        stdin, sys.stdin = sys.stdin, io.StringIO()
        try:
            with contextlib.redirect_stdout(io.StringIO()) as out:
                code = ssc.main(["--store", str(self.src), "--work", str(self.dst)])
        finally:
            sys.stdin = stdin
        self.assertEqual(code, 2)
        self.assertIn("--yes", out.getvalue())
        self.assertEqual(list(self.dst.iterdir()), [])


SEED = HERE.parents[1] / "cmd/gateway/testdata/store_v1_3_0.tar.gz"
# What gateway 078 added to a store of 1.3.0 when it opened it.
TO_078 = """ALTER TABLE content ADD COLUMN base TEXT REFERENCES content(hash);
CREATE INDEX content_base ON content(base) WHERE base IS NOT NULL;
CREATE TABLE whole_bodies (hash TEXT PRIMARY KEY REFERENCES content(hash) ON DELETE CASCADE) WITHOUT ROWID;
PRAGMA user_version = 10;"""


class WholeRun(Case):
    """main() from start to end on a seeded store. The full gateway is not built and no body is
    converted: those parts take a minute and are what the 078 tests above are about."""

    def setUp(self):
        super().setUp()
        with tarfile.open(SEED) as t:
            t.extractall(self.src, **({"filter": "data"} if hasattr(tarfile, "data_filter") else {}))
        self.work = self.dst
        self.seen = {}

        def keep(run):
            self.seen["shares"] = ssc.uc.ask_db(run.copy, "SELECT count(*) FROM event_shares")[0][0]
            return True, ""

        checks = [c for c in ssc.CHECKS if c[1] in (ssc.check_database, ssc.check_smaller, ssc.check_lists)]
        for p in (unittest.mock.patch.object(ssc.Gateway, "build", lambda g: None),
                  unittest.mock.patch.object(ssc, "read_bodies", lambda *a: {}),
                  unittest.mock.patch.object(ssc, "convert", lambda *a: ""),
                  unittest.mock.patch.object(ssc, "CHECKS", checks + [("shares", keep)])):
            p.start()
            self.addCleanup(p.stop)
        handlers = [(n, signal.getsignal(n)) for n in ssc.uc.ENDING]
        self.addCleanup(lambda: [signal.signal(n, h) for n, h in handlers])

    def patch(self, *args, **kw):
        p = unittest.mock.patch.object(*args, **kw)
        p.start()
        self.addCleanup(p.stop)

    def main(self):
        """(exit status, output); the store and the work folder must be left as they were."""
        ssc.signals.__init__()
        before = tree(self.src)
        with contextlib.redirect_stdout(io.StringIO()) as out:
            code = ssc.main(["--store", str(self.src), "--work", str(self.work), "--yes"])
        after = tree(self.src)
        after = {k: v for k, v in after.items() if not k.endswith(("-shm", "-wal"))}
        self.assertEqual(after, before, out.getvalue())
        self.assertEqual(list(self.work.iterdir()), [], out.getvalue())
        return code, out.getvalue()


class Lists(WholeRun):
    """The upgrade of the copy, with the real programs."""

    def passes(self):
        db = sqlite3.connect(self.src / "gateway.db")
        calls = db.execute("SELECT count(*) FROM exchanges").fetchone()[0]
        db.close()
        code, out = self.main()
        self.assertEqual(code, 0, out)
        # Every call is read, also one whose id has spaces and quotes, and none is hidden here.
        self.assertIn(f"pass  every call has the same list of messages as before the upgrade: {calls:,} of {calls:,} "
                      "calls are the same", out)
        self.assertNotIn("removed by a cleanup", out)
        self.assertGreater(self.seen["shares"], 0, "the seeded store has no repeated messages to share")
        for words in ("storing repeated messages once", "comparing every call", "making the file smaller",
                      "after the upgrade", "reading every list with the old code"):
            self.assertIn(words, out)

    def test_a_store_of_1_3_0(self):
        self.passes()

    def test_a_store_of_078(self):
        db = sqlite3.connect(self.src / "gateway.db")
        db.executescript(TO_078)
        db.close()
        self.passes()

    def test_a_list_that_reads_differently_fails(self):
        real = ssc.ListCode.upgrade

        def spoil(code, copy):
            done = real(code, copy)
            db = sqlite3.connect(copy / "gateway.db")
            db.execute("UPDATE events SET payload = payload || ' ' WHERE seq = 0 AND request_id = "
                       "(SELECT request_id FROM exchanges ORDER BY started_at DESC LIMIT 1)")
            db.commit()
            db.close()
            return done
        self.patch(ssc.ListCode, "upgrade", spoil)
        code, out = self.main()
        self.assertEqual(code, 1, out)
        self.assertIn("FAIL  every call has the same list of messages", out)
        self.assertIn("different, such as ", out)

    def test_a_disk_that_is_full_during_the_upgrade(self):
        real = ssc.ListCode.upgrade

        def full(code, copy):
            # No file can grow past this, as on a full disk.
            limit = resource.getrlimit(resource.RLIMIT_FSIZE)
            handler = signal.signal(signal.SIGXFSZ, signal.SIG_IGN)
            resource.setrlimit(resource.RLIMIT_FSIZE, (128 << 10, limit[1]))
            try:
                return real(code, copy)
            finally:
                resource.setrlimit(resource.RLIMIT_FSIZE, limit)
                signal.signal(signal.SIGXFSZ, handler)
        self.patch(ssc.ListCode, "upgrade", full)
        code, out = self.main()
        self.assertEqual(code, 1, out)
        self.assertIn("FAIL  the upgrade of the copy failed", out)

    def test_ctrl_c_at_each_step_of_the_upgrade(self):
        for step in ("share", "compare", "finish", "rewrite"):
            stop = (f'if p.Step == "{step}" {{ me, _ := os.FindProcess(os.Getppid()); _ = me.Signal(os.Interrupt); '
                    'time.Sleep(time.Minute) }')
            with self.subTest(step), unittest.mock.patch.object(ssc, "UPGRADE_GO", ssc.UPGRADE_GO.replace("//stop-here", stop)):
                began = time.monotonic()
                code, out = self.main()
                self.assertEqual(code, 130, out)
                self.assertIn("interrupted", out)
                self.assertLess(time.monotonic() - began, 50, "the program that upgrades was waited for, not ended")


def interrupt():
    os.kill(os.getpid(), signal.SIGINT)
    time.sleep(5)


def disk_full():
    raise OSError(errno.ENOSPC, os.strerror(errno.ENOSPC), "/a/path/that/is/not/printed")


class EveryStep(WholeRun):
    """Ctrl+C and a full disk after each step of the script. The programs are stood in for."""

    def setUp(self):
        super().setUp()
        self.patch(ssc.ListCode, "build_new", lambda c: None)
        self.patch(ssc.ListCode, "build_old", lambda c, v: None)
        self.patch(ssc.ListCode, "read", lambda c, program, copy, calls: {})
        self.patch(ssc.ListCode, "upgrade", lambda c, copy: {"steps": [], "still_to_shrink": 0})
        self.patch(ssc, "catch_up", lambda files: (0, 0))
        self.patch(ssc, "CHECKS", [])

    STEPS = ((ssc.Gateway, "build"), (ssc.ListCode, "build_new"), (ssc, "copy_database"), (ssc.ListCode, "build_old"),
             (ssc, "copy_blobs"), (ssc.ListCode, "read"), (ssc.ListCode, "upgrade"), (ssc, "catch_up"),
             (ssc, "read_bodies"), (ssc, "convert"))

    def at_each_step(self, fail, want, words):
        for owner, name in self.STEPS:
            real = getattr(owner, name)
            ran = []

            def step(*a, real=real):
                ran.append(real(*a))
                fail()
            with self.subTest(name), unittest.mock.patch.object(owner, name, step):
                code, out = self.main()
                self.assertTrue(ran, "the step did not run")
                self.assertEqual(code, want, out)
                self.assertIn(words, out)
                self.assertNotIn("/a/path", out)

    def test_ctrl_c(self):
        self.at_each_step(interrupt, 130, "interrupted")

    def test_a_full_disk(self):
        self.at_each_step(disk_full, 1, "FAIL  stopped: " + os.strerror(errno.ENOSPC))

    def test_no_room_for_the_copy_and_its_upgrade(self):
        database = os.path.getsize(self.src / "gateway.db")
        blobs = ssc.sizes(self.src)[0]
        usage = ssc.shutil.disk_usage(self.work)
        # Room for the copy, but not for its upgrade.
        self.patch(ssc.shutil, "disk_usage", lambda p: usage._replace(free=blobs + database + ssc.uc.SPARE))
        code, out = self.main()
        self.assertEqual(code, 2, out)
        self.assertIn("not enough room", out)


if __name__ == "__main__":
    unittest.main()
