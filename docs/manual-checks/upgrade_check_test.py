#!/usr/bin/env python3
"""Unit tests of upgrade-check.py: python3 -I docs/manual-checks/upgrade_check_test.py

One test upgrades the seeded store of 1.3.0 in cmd/gateway/testdata and goes back from it. They
touch only a temp folder. The tools of macOS (launchctl, lsof, ps) are fakes that keep a small
state, so those parts are tested on any system; the copy uses the real file system. The whole script
runs in test/container/upgrade-check.sh, on Linux. TestUpgradeCheckScript in internal/install runs
this file, in CI on Linux and macOS.
"""
import contextlib
import errno
import fcntl
import importlib.util
import io
import json
import os
import pathlib
import plistlib
import re
import signal
import sqlite3
import subprocess
import sys
import tarfile
import tempfile
import time
import unittest
from unittest import mock

HERE = pathlib.Path(__file__).resolve().parent
sys.dont_write_bytecode = True
spec = importlib.util.spec_from_file_location("upgrade_check", HERE / "upgrade-check.py")
uc = importlib.util.module_from_spec(spec)
spec.loader.exec_module(uc)

OLD_START, NEW_START = "Thu Dec 31 10:00:00 2026", "Thu Dec 31 11:00:00 2026"


class FakeMac:
    """launchd, lsof and ps with one job. After a bootout the job stays for `linger` looks, and its
    process for `drain` looks, as on a Mac where bootout returns early."""

    def __init__(self, store, plist, linger=2, drain=4, refuse=0):
        self.store, self.plist = store, plist
        self.loaded, self.pid, self.started = True, 501, OLD_START
        self.linger, self.drain, self.refuse = linger, drain, refuse
        self.leaving, self.others, self.calls = False, [], []

    def look(self):
        if self.leaving:
            self.linger -= 1
            self.drain -= 1
            if self.linger <= 0:
                self.loaded = False
            if self.drain <= 0:
                self.pid = 0

    def __call__(self, args, timeout=120, show=False, env=None, cwd=None):
        args = [str(a) for a in args]
        self.calls.append(" ".join([os.path.basename(args[0])] + args[1:]))
        self.look()
        ok, no = uc.Done(0, "", ""), uc.Done(113, "", "Could not find service")
        name, verb = os.path.basename(args[0]), args[1]
        if name == "lsof" and args[1:3] == ["-w", "-nP"]:
            verb = args[3]
        if name == "ps":
            return uc.Done(0, self.started + "\n", "") if self.pid and args[-1] == str(self.pid) else uc.Done(1, "", "")
        if name == "lsof" and verb == "-t":
            pids = [str(p) for p in self.others + ([self.pid] if self.pid else [])]
            return uc.Done(0, "\n".join(pids) + "\n", "") if pids else uc.Done(1, "", "")
        if name == "lsof":
            return uc.Done(0, f"p501\nfcwd\nn/\nf6\nn/caf\\xc3\\xa9\nf7u\nn{self.store}/gateway.db\nf8u\nn{self.store}/gateway.db-wal\nf9\nnlocalhost:7197\n", "")
        if verb == "print":
            state = f"\tstate = running\n\tpid = {self.pid}\n" if self.pid else "\tstate = not running\n"
            return uc.Done(0, "gui/501/dev.llm-gateway = {\n" + state + "}\n", "") if self.loaded else no
        if verb == "bootout":
            self.leaving = True
            return ok
        if verb == "bootstrap":
            if self.refuse > 0 or self.loaded:
                self.refuse -= 1
                return uc.Done(5, "", "Bootstrap failed: 5: Input/output error")
            self.loaded, self.leaving, self.pid, self.started = True, False, 777, NEW_START
            return ok
        if verb == "kickstart":
            self.pid, self.started = 778, NEW_START
            return ok
        raise AssertionError(args)


class Temp(unittest.TestCase):
    def setUp(self):
        t = tempfile.TemporaryDirectory()
        self.addCleanup(t.cleanup)
        self.dir = pathlib.Path(os.path.realpath(t.name))
        for p in (mock.patch.object(uc, "HOME", self.dir), mock.patch.object(uc, "INSTALLED", self.dir / ".local/bin/gateway"),
                  mock.patch.object(uc, "tool", lambda n: "/fake/" + n), mock.patch.object(uc, "signals", uc.Signals())):
            p.start()
            self.addCleanup(p.stop)
        self.said = []
        self.patch(uc, "say", lambda text="": self.said.append(str(text)))

    def patch(self, *args, **kw):
        p = mock.patch.object(*args, **kw)
        self.addCleanup(p.stop)
        return p.start()

    def text(self):
        return "\n".join(self.said)

    def make_store(self, name="store"):
        store = self.dir / name
        (store / "blobs/ab").mkdir(parents=True)
        (store / "blobs/ab/one").write_bytes(b"1" * 1000)
        (store / "blobs/ab/two").write_bytes(os.urandom(3 << 20))
        db = sqlite3.connect(store / "gateway.db")
        db.execute("CREATE TABLE exchanges (request_id TEXT, principal_id TEXT, client TEXT, session_key TEXT, started_at INTEGER)")
        db.execute("CREATE TABLE hook_events (principal_id TEXT, client TEXT, session_key TEXT, phase TEXT)")
        db.execute("INSERT INTO exchanges VALUES ('r1', 'local', 'c', 'k', 1)")
        db.commit()
        db.close()
        return store


class MacTest(Temp):
    def setUp(self):
        super().setUp()
        self.patch(time, "sleep", lambda s: None)
        self.store = self.make_store()
        self.service = uc.Launchd()
        self.service.plist.parent.mkdir(parents=True)
        self.args = [str(uc.INSTALLED), "-config", str(self.dir / "with space/config.yaml")]
        self.service.plist.write_bytes(plistlib.dumps({"Label": "dev.llm-gateway", "ProgramArguments": self.args}))

    def fake(self, **kw):
        return self.patch(uc, "run", FakeMac(self.store, self.service.plist, **kw))

    def test_reads_the_running_job(self):
        self.fake()
        self.assertEqual(self.service.process(), (501, OLD_START))
        self.assertEqual(self.service.command(501), self.args)
        self.assertEqual(self.service.open_files(501), {"/", "/café", f"{self.store}/gateway.db", f"{self.store}/gateway.db-wal"})
        self.assertEqual(uc.Check(self.service).find_store(501), self.store)

    def test_waits_until_job_and_process_are_gone(self):
        for linger, drain in ((1, 6), (6, 1)):
            mac = self.fake(linger=linger, drain=drain)
            old = self.service.process()
            self.service.stop()
            self.assertTrue(self.service.wait_gone(old, 60))
            self.assertFalse(mac.loaded or mac.pid)

    def test_a_process_that_stays_is_not_gone(self):
        self.fake(linger=1, drain=10**9)
        old = self.service.process()
        self.service.stop()
        self.assertFalse(self.service.wait_gone(old, 0.05))

    def test_a_reused_process_number_is_not_the_old_process(self):
        mac = self.fake()
        old = self.service.process()
        mac.started = NEW_START
        self.assertFalse(self.service.alive(old))

    def test_another_user_of_the_store_stops_the_copy(self):
        mac = self.fake()
        check = uc.Check(self.service)
        check.store, check.old, mac.others = self.store, self.service.process(), [900]
        with self.assertRaisesRegex(uc.Stop, "another program uses the store: process 900"):
            check.stop_gateway()
        self.assertTrue(check.stopped)

    def test_an_lsof_that_fails_is_not_nobody(self):
        self.patch(uc, "run", lambda *a, **k: uc.Done(1, "", "lsof: status error"))
        with self.assertRaises(uc.Stop):
            self.service.holders(self.store / "gateway.db")

    def test_start_tries_again_while_launchd_refuses(self):
        mac = self.fake(refuse=3)
        mac.loaded, mac.pid = False, 0
        self.assertTrue(self.service.start())
        self.assertEqual(mac.pid, 777)
        self.assertEqual(sum("bootstrap" in c for c in mac.calls), 4)

    def test_start_kicks_a_loaded_job_that_does_not_run(self):
        mac = self.fake()
        mac.pid = 0
        self.assertTrue(self.service.start())
        self.assertEqual(mac.pid, 778)

    def test_start_leaves_a_running_job_alone(self):
        mac = self.fake()
        self.assertTrue(self.service.start())
        self.assertFalse([c for c in mac.calls if "kickstart" in c or "bootstrap" in c])

    def test_recovery_after_a_stop(self):
        mac = self.fake()
        check = uc.Check(self.service)
        check.store, check.old, check.old_version = self.store, self.service.process(), "1.2.0"
        check.start_line, check.stopped = self.service.start_line(), True
        self.patch(check, "answers", lambda limit=0: mac.loaded and mac.pid != 0)
        self.patch(check, "version", lambda b: "1.2.0")
        self.patch(uc.signals, "ignore")
        check.recover()
        self.assertEqual(mac.pid, 777)  # stopped for good first, then one new process
        self.assertIn("Gateway 1.2.0 runs.", self.text())
        self.assertIn(f"The store is as it was, at {self.store}", self.text())

    def test_the_line_that_starts_it(self):
        mac = self.fake()
        self.assertIn(" kickstart -k ", self.service.start_line())  # bootstrap fails on a loaded job
        mac.loaded = False
        self.assertIn(" bootstrap ", self.service.start_line())

    def test_the_way_back(self):
        self.fake()
        check = uc.Check(self.service)
        check.store, check.backup, check.old_version = self.store, self.dir / "a copy", "1.2.0"
        (self.dir / "store-upgraded").mkdir()
        check.backup.mkdir()
        text = check.way_back()
        lines = [x.strip() for x in text.splitlines()]
        uid = os.getuid()
        self.assertEqual(lines[-5:], [
            f"{uc.INSTALLED} install --yes --no-app-sessions",
            f"/fake/launchctl bootout gui/{uid}/dev.llm-gateway",
            f"while /fake/pgrep -u {uid} -x gateway; do /fake/sleep 1; done",
            f"/fake/mv {self.store} {self.dir}/store-upgraded-2 && [ ! -e {self.store} ] && "
            f"/fake/cp -Rp '{self.dir}/a copy' {self.store} && '{self.dir}/a copy-program' install --yes",
            f"{uc.INSTALLED} doctor"])
        self.assertNotIn("$", text)


class CopyTest(Temp):
    def copier(self, store):
        self.backup = uc.new_folder(self.dir / "copy")
        return uc.Copier(store, self.backup, uc.scan(store))

    def same(self, store):
        a, b = uc.scan(store), uc.scan(self.backup)
        self.assertEqual({k: v[:2] for k, v in a.items()}, {k: v[:2] for k, v in b.items()})
        for k, v in a.items():
            if v[0] == "file":
                self.assertEqual((store / k).read_bytes(), (self.backup / k).read_bytes(), k)
                self.assertEqual((store / k).stat().st_mode, (self.backup / k).stat().st_mode, k)

    def test_copy_with_what_the_file_system_has(self):
        self.patch(uc, "FLOOR", 0)
        store = self.make_store()
        os.chmod(store / "gateway.db", 0o600)
        c = self.copier(store)
        c.run()
        self.same(store)
        if sys.platform == "darwin":  # the temp folder of a Mac is on APFS
            self.assertTrue(c.clones)
        # A copy of its own: a write to the store does not reach it.
        (store / "blobs/ab/one").write_bytes(b"2" * 1000)
        self.assertEqual((self.backup / "blobs/ab/one").read_bytes(), b"1" * 1000)

    def test_plain_copy(self):
        self.patch(uc, "FLOOR", 0)
        self.patch(uc, "clone", lambda a, b: False)
        store = self.make_store()
        c = self.copier(store)
        c.run()
        self.same(store)
        self.assertEqual(c.done, uc.total(uc.scan(store))[1])

    def test_a_disk_that_fills_up_ends_the_copy(self):
        self.patch(uc, "clone", lambda a, b: False)
        self.patch(uc, "free_space", mock.Mock(side_effect=[10 * uc.GB, uc.FLOOR - 1]))
        store = self.make_store()
        before = uc.scan(store)
        c = self.copier(store)
        c.measured = 64 << 20  # the next block is measured
        with self.assertRaisesRegex(uc.Stop, "left on the disk"):
            c.run()
        self.assertEqual(uc.scan(store), before)

    def test_a_link_in_the_store_is_refused(self):
        store = self.make_store()
        (store / "blobs/link").symlink_to(self.dir)
        with self.assertRaises(uc.Stop):
            uc.scan(store)

    def test_names_that_are_taken(self):
        want = self.dir / "b"
        want.mkdir()
        (self.dir / "b-2").symlink_to(self.dir / "nowhere")
        (self.dir / "b-3-program").write_text("mine")
        self.assertEqual(uc.new_folder(want), self.dir / "b-4")
        self.assertEqual((self.dir / "b-3-program").read_text(), "mine")

    def check(self):
        self.patch(uc, "FLOOR", 0)
        self.patch(uc, "SPARE", 0)
        c = uc.Check(mock.Mock())
        c.store, c.old_version = self.make_store(), "v1.2.0 made/up"
        uc.INSTALLED.parent.mkdir(parents=True)
        uc.INSTALLED.write_text("the old program")
        self.patch(c, "version", lambda b: c.old_version)
        self.patch(uc.Check, "way_back", lambda c: "THE STEPS")
        return c

    def test_the_whole_copy_step(self):
        c = self.check()
        c.copy()
        self.assertEqual(c.backup, self.dir / "llm-gateway-backup-v1.2.0-made-up")
        self.assertEqual((c.backup.with_name(c.backup.name + "-program")).read_text(), "the old program")
        self.assertEqual((c.backup.with_name(c.backup.name + "-way-back.txt")).read_text(), "THE STEPS\n")
        self.assertTrue(c.copied)
        self.assertEqual(c.failed, 0)

    def test_a_store_that_changes_meanwhile(self):
        c = self.check()
        real = uc.Copier.run

        def run(copier):
            real(copier)
            (c.store / "blobs/ab/three").write_text("late")
        self.patch(uc.Copier, "run", run)
        with self.assertRaisesRegex(uc.Stop, "changed while"):
            c.copy()
        self.assertFalse(c.copied)

    def test_a_file_that_is_missing_or_short_in_the_copy(self):
        for name, cut in (("blobs/ab/one", None), ("gateway.db-wal", None), ("gateway.db-wal", 5)):
            with self.subTest(name=name, cut=cut):
                self.lose(name, cut)

    def lose(self, name, cut):
        uc.shutil.rmtree(self.dir / "store", ignore_errors=True)
        uc.shutil.rmtree(self.dir / ".local", ignore_errors=True)
        c = self.check()
        (c.store / "gateway.db-wal").write_bytes(b"not merged yet")
        real = uc.Copier.run

        def run(copier):
            real(copier)
            if cut is None:
                os.unlink(os.path.join(copier.dst, name))
            else:
                os.truncate(os.path.join(copier.dst, name), cut)
        with mock.patch.object(uc.Copier, "run", run), self.assertRaisesRegex(uc.Stop, "same files"):
            c.copy()
        self.assertFalse(c.copied)

    def test_a_damaged_database(self):
        c = self.check()
        with open(c.store / "gateway.db", "r+b") as f:
            f.seek(4096)
            f.write(b"\xff" * 4096)
        with self.assertRaises((uc.Stop, sqlite3.DatabaseError)):
            c.copy()
        self.assertFalse(c.copied)

    def test_room(self):
        c = self.check()
        self.patch(uc, "SPARE", 2 * uc.GB)
        self.patch(uc, "free_space", lambda p: 2 * uc.GB)
        with self.assertRaisesRegex(uc.Stop, "not enough room"):
            c.need_room()
        self.patch(uc, "free_space", lambda p: 3 * uc.GB)
        c.need_room()


class SettingsTest(unittest.TestCase):
    HOOK = {"type": "command", "command": "'/a b/gateway' app-hook -url 'http://127.0.0.1:7197' -token-file '/t'", "timeout": 5}

    def same(self, before, after):
        return uc.without_ours(before) == uc.without_ours(json.dumps(after).encode())

    def test_only_our_hooks_may_differ(self):
        mine = {"hooks": [{"type": "command", "command": "true"}]}
        group = {"hooks": [self.HOOK]}
        before = b'{"model": "opus",\n "hooks": {"Stop": [{"hooks": [{"type": "command", "command": "true"}]}]}}'
        self.assertTrue(self.same(before, {"model": "opus", "hooks": {"Stop": [mine, group], "SessionEnd": [group]}}))
        self.assertTrue(self.same(None, {"hooks": {"Stop": [group]}}))
        self.assertTrue(self.same(b"{}", {"hooks": {"Stop": [group]}}))
        self.assertFalse(self.same(before, {"model": "opus", "hooks": {"Stop": [group]}}), "my hook is gone")
        self.assertFalse(self.same(before, {"model": "sonnet", "hooks": {"Stop": [mine, group]}}))
        self.assertFalse(self.same(before, {"hooks": {"Stop": [mine, group]}, "model": "opus"}), "the order changed")
        self.assertFalse(self.same(None, {"hooks": {"Stop": [group]}, "extra": 1}))

    def test_what_is_ours(self):
        self.assertTrue(uc.ours(self.HOOK))
        for command in ("gateway install", "other app-hook", "echo gateway app-hook", "gateway 'app-hook", ""):
            self.assertFalse(uc.ours({"type": "command", "command": command}), command)


class RunTest(Temp):
    """main() and its ways to end, with the steps replaced."""

    def main(self, step):
        def run(check, work):
            check.start_line, check.stopped = "START", True
            step(check)
        self.patch(uc.Check, "run", run)
        recover = self.patch(uc.Check, "recover")
        self.patch(uc.Check, "summary")
        old = [(s, signal.getsignal(s)) for s in uc.ENDING]
        try:
            with mock.patch.object(sys, "argv", ["upgrade-check.py"]):
                return uc.main(), recover.call_count
        finally:
            for s, h in old:
                signal.signal(s, h)

    def test_ends(self):
        def fails(e):
            def step(check):
                raise e
            return step
        self.assertEqual(self.main(lambda c: None), (0, 0))
        self.assertEqual(self.main(lambda c: c.line(False, "x")), (1, 1))
        for e in (uc.Stop("why"), OSError(errno.ENOSPC, "x"), KeyError("k"), ZeroDivisionError(), EOFError()):
            self.assertEqual(self.main(fails(e)), (1, 1), repr(e))
        self.assertIn("the disk is full", self.text())

    def test_signals(self):
        for s in uc.ENDING:
            self.assertEqual(self.main(lambda c, s=s: os.kill(os.getpid(), s) or time.sleep(5)), (130, 1))
            uc.signals.__init__()

    def test_a_second_ctrl_c_changes_nothing(self):
        def step(check):
            try:
                os.kill(os.getpid(), signal.SIGINT)
                time.sleep(5)
            finally:
                os.kill(os.getpid(), signal.SIGINT)
                time.sleep(0.01)
                self.said.append("cleared up")
        self.assertEqual(self.main(step), (130, 1))
        self.assertIn("cleared up", self.text())

    def test_ctrl_c_waits_for_a_step_that_must_end(self):
        def step(check):
            with uc.signals:
                os.kill(os.getpid(), signal.SIGINT)
                time.sleep(0.01)
                self.said.append("installed")
            self.said.append("not reached")
        self.assertEqual(self.main(step), (130, 1))
        self.assertIn("installed", self.said)
        self.assertNotIn("not reached", self.said)

    def test_an_install_that_never_replaced_the_program(self):
        check = uc.Check(mock.Mock())
        check.stopped = check.install_began = check.copied = True
        check.store, check.backup, check.built, check.steps = self.dir / "s", self.dir / "b", self.dir / "new", "THE STEPS"
        uc.INSTALLED.parent.mkdir(parents=True)
        for p, text in ((uc.INSTALLED, "old"), (uc.program_of(check.backup), "old"), (check.built, "new")):
            p.write_text(text)
        self.patch(uc.signals, "ignore")
        self.patch(check, "start_again")
        check.recover()
        self.assertIn("nothing to go back from", self.text())
        self.assertNotIn("THE STEPS", self.text())
        uc.INSTALLED.write_text("new")
        check.recover()
        self.assertIn("THE STEPS", self.text())

    def test_the_summary_always_names_the_copy(self):
        check = uc.Check(mock.Mock())
        check.copied, check.backup = True, self.dir / "gone"
        check.summary()
        self.assertIn(f"The copy of the store: {self.dir}/gone, size unknown", self.text())

    def test_nothing_was_stopped(self):
        check = uc.Check(mock.Mock())
        self.patch(uc.signals, "ignore")
        check.recover()
        self.assertIn("Nothing was changed", self.text())
        check.service.start.assert_not_called()

    def test_recovery_goes_on_when_it_fails_itself(self):
        check = uc.Check(mock.Mock())
        check.stopped = check.install_began = check.copied = True
        check.start_line, check.store, check.backup, check.old_version = "START", self.dir / "s", self.dir / "b", "1.2.0"
        check.steps = "To go back to 1.2.0"
        self.patch(uc.signals, "ignore")
        self.patch(check, "answers", mock.Mock(side_effect=OSError("odd")))
        check.recover()
        self.assertIn("START", self.text())
        self.assertIn("To go back to 1.2.0", self.text())


class CopyFirstTest(Temp):
    """--copy-first: the check of a copy comes before anything of the install is touched."""

    STEPS = ("look", "explain", "check_copy", "wait_for_claudes", "build", "remember", "stop_gateway", "copy",
             "install", "check_install", "check_again", "check_store", "prompt")

    def run_main(self, fail_at=None, fail=None):
        """main() with every step replaced; (exit status, the steps that ran, the questions asked)."""
        ran, asked = [], []

        def step(name):
            def run(check, *a):
                ran.append(name)
                if name == "stop_gateway":
                    check.stopped = True
                if name == "install":
                    check.install_began = True
                if name == fail_at:
                    fail()
                return 0
            return run
        uc.signals.__init__()
        old = [(s, signal.getsignal(s)) for s in uc.ENDING]
        service = mock.Mock()
        try:
            patches = [mock.patch.object(uc.Check, n, step(n)) for n in self.STEPS]
            patches += [mock.patch.object(uc.Check, "recover"), mock.patch.object(uc.Check, "summary"),
                        mock.patch.object(uc, "Systemd", lambda: service), mock.patch.object(uc, "Launchd", lambda: service),
                        mock.patch.object(sys, "argv", ["upgrade-check.py", "--copy-first"]),
                        mock.patch("builtins.input", lambda q: asked.append(q) or "y")]
            for p in patches:
                p.start()
            try:
                return uc.main(), ran, asked
            finally:
                for p in reversed(patches):
                    p.stop()
        finally:
            for s, h in old:
                signal.signal(s, h)

    def test_asks_once_and_checks_the_copy_first(self):
        code, ran, asked = self.run_main()
        self.assertEqual((code, len(asked)), (0, 1), self.text())
        self.assertLess(ran.index("check_copy"), ran.index("wait_for_claudes"))
        self.assertLess(ran.index("check_copy"), ran.index("stop_gateway"))

    def test_ctrl_c_and_a_full_disk_at_each_step(self):
        def interrupt():
            os.kill(os.getpid(), signal.SIGINT)
            time.sleep(5)

        def full():
            raise OSError(errno.ENOSPC, "x")
        for name in self.STEPS:
            with self.subTest(name):
                code, ran, _ = self.run_main(name, interrupt)
                self.assertEqual((code, ran[-1]), (130, name), "nothing runs after it")
                self.said.clear()
                code, ran, _ = self.run_main(name, full)
                before = self.STEPS.index(name) < self.STEPS.index("stop_gateway")
                self.assertEqual((code, ran[-1]), (2 if before else 1, name))
                self.assertIn("the disk is full", self.text())

    def test_what_the_check_of_the_copy_ends_with(self):
        service = mock.Mock()
        service.process.return_value = (9, "now")
        check = uc.Check(service, copy_first=True)
        check.store = self.dir / "store"
        for status, error in ((0, None), (1, uc.Stop), (2, uc.Stop), (130, uc.Interrupted)):
            ran = self.patch(uc, "run_script", mock.Mock(return_value=status))
            if error:
                self.assertRaises(error, check.check_copy)
            else:
                check.check_copy()
                self.assertEqual(check.old, (9, "now"))
            args = [str(a) for a in ran.call_args.args[0]]
            self.assertTrue(args[2].endswith("store-shrink-check.py"), args)
            self.assertEqual(args[3:], ["--store", str(check.store), "--yes"])
        service.stop.assert_not_called()

    def test_a_check_that_cannot_start_touches_nothing(self):
        check = uc.Check(mock.Mock(), copy_first=True)
        check.store = self.dir / "no store here"
        with self.assertRaisesRegex(uc.Stop, "were not touched"):
            check.check_copy()
        check.service.stop.assert_not_called()
        self.assertFalse(check.stopped)

    def test_an_interrupt_lets_the_script_clean_up(self):
        script, ready, cleaned = self.dir / "child.py", self.dir / "ready", self.dir / "cleaned"
        script.write_text("import pathlib, time\n"
                          "try:\n"
                          f"    pathlib.Path({str(ready)!r}).touch()\n"
                          "    time.sleep(60)\n"
                          "except KeyboardInterrupt:\n"
                          "    pass\n"
                          "finally:\n"
                          "    time.sleep(0.2)\n"
                          f"    pathlib.Path({str(cleaned)!r}).touch()\n")
        real = subprocess.Popen.wait
        fired = []

        def wait(p, timeout=None):
            if not fired:
                fired.append(True)
                while not ready.exists():
                    time.sleep(0.01)
                raise uc.Interrupted
            return real(p, timeout)
        with mock.patch.object(subprocess.Popen, "wait", wait), self.assertRaises(uc.Interrupted):
            uc.run_script([sys.executable, script])
        self.assertTrue(cleaned.exists())


class UpgradedStoreTest(Temp):
    """A store of 1.3.0 that the new code has upgraded, and the way back from it."""

    def unpack(self, folder):
        with tarfile.open(HERE.parents[1] / "cmd/gateway/testdata/store_v1_3_0.tar.gz") as t:
            t.extractall(folder, **({"filter": "data"} if hasattr(tarfile, "data_filter") else {}))

    def test_the_way_back_brings_the_old_store_back(self):
        sys.modules.pop("store_shrink_check", None)
        spec = importlib.util.spec_from_file_location("store_shrink_check", HERE / "store-shrink-check.py")
        ssc = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(ssc)
        store, backup, built = self.dir / "store", self.dir / "backup", self.dir / "built"
        self.unpack(store)
        self.unpack(backup)
        (self.dir / "build").mkdir()
        code = ssc.ListCode(self.dir / "build", None)
        code.build_new()
        code.upgrade(store)
        self.assertEqual((uc.schema_of(store), uc.schema_of(backup)), (11, 9))
        uc.INSTALLED.parent.mkdir(parents=True)
        for program in (uc.INSTALLED, uc.program_of(backup)):
            program.write_text("#!/bin/sh\n")  # the program of before: install did not get to replace it
            program.chmod(0o755)
        built.write_text("new")
        check = uc.Check(mock.Mock())
        check.store, check.backup, check.built, check.old_version = store, backup, built, "1.3.0"
        check.stopped = check.install_began = check.copied = True
        self.assertTrue(check.program_is_old())
        self.assertFalse(check.never_ran(), "the store was upgraded")
        check.service.stop_line.return_value = "true"
        check.settings_before = {self.dir / "settings.json": None}
        self.patch(uc.signals, "ignore")
        self.patch(check, "start_again")
        check.recover()
        self.assertIn("the gateway from before\ncannot open it", self.text())
        self.assertNotIn("--no-app-sessions", check.steps, "the old program cannot run that on an upgraded store")
        self.assertIn(check.steps, uc.steps_of(backup).read_text())
        restore = next(x.strip() for x in check.steps.splitlines() if " -Rp " in x)
        restore = restore.replace("/fake/", "")  # the tools, as the shell finds them
        subprocess.run(["sh", "-c", restore], check=True)
        self.assertEqual(uc.schema_of(store), 9)
        self.assertEqual(uc.schema_of(store.with_name("store-upgraded")), 11)
        self.assertTrue(check.never_ran())


class UpgradeWaitTest(Temp):
    """The waits for a gateway that upgrades its store before it answers."""

    def setUp(self):
        super().setUp()
        self.now = 0.0
        self.patch(time, "monotonic", lambda: self.now)
        self.patch(time, "sleep", self.sleep)
        self.store = self.make_store()
        self.lock = None
        self.until = 0

    def sleep(self, seconds):
        self.now += seconds
        if self.lock is not None and self.now >= self.until:
            os.close(self.lock)
            self.lock = None

    def upgrade_for(self, seconds):
        self.lock, self.until = os.open(self.store, os.O_RDONLY), self.now + seconds
        fcntl.flock(self.lock, fcntl.LOCK_EX)

    def check(self, answers_at):
        check = uc.Check(mock.Mock())
        check.store = self.store
        self.patch(check, "doctor", lambda: [] if self.now >= answers_at else None)
        return check

    def test_a_long_upgrade_does_not_count(self):
        self.upgrade_for(20 * 60)
        self.assertTrue(self.check(answers_at=20 * 60 + 5).answers(uc.START_WAIT))
        self.assertIn("upgrading its store", self.text())

    def test_also_with_no_wait_asked(self):
        self.upgrade_for(10 * 60)
        self.assertTrue(self.check(answers_at=10 * 60 + 5).answers())

    def test_without_an_upgrade_the_wait_ends(self):
        self.assertFalse(self.check(answers_at=20 * 60).answers(uc.START_WAIT))
        self.assertLess(self.now, uc.START_WAIT + 2)

    def test_a_lock_that_stays_ends_too(self):
        self.upgrade_for(10 * uc.UPGRADE_WAIT)
        self.patch(uc, "UPGRADE_WAIT", 600)
        self.assertFalse(self.check(answers_at=10 ** 9).answers(uc.START_WAIT))
        self.assertLess(self.now, 600 + uc.START_WAIT + 2)

    def test_install_has_time_for_it(self):
        check = uc.Check(mock.Mock())
        check.built = self.dir / "gateway"
        ran = self.patch(uc, "run", mock.Mock(return_value=uc.Done(0, "", "")))
        check.install()
        self.assertEqual(ran.call_args.args[1], uc.UPGRADE_WAIT)


class OldSessionTest(Temp):
    """Which session "an old session opens" is checked with."""

    def check(self, rows, turns):
        """rows: (session, started_at, has a prompt). turns: what the new gateway shows."""
        store = self.make_store()
        db = sqlite3.connect(store / "gateway.db")
        db.execute("DELETE FROM exchanges")
        for key, at, prompt in rows:
            db.execute("INSERT INTO exchanges VALUES (?, 'local', 'c', ?, ?)", ("r-" + key, key, at))
            db.execute("INSERT INTO hook_events VALUES ('local', 'c', ?, 'session_start')", (key,))
            if prompt:
                db.execute("INSERT INTO hook_events VALUES ('local', 'c', ?, 'prompt')", (key,))
        db.commit()
        db.close()
        config = self.dir / "config.yaml"
        config.write_text("capture:\n  # keep_days: 30\n")
        check = uc.Check(None)
        check.store, check.backup, check.config = store, store, config
        asked = []
        self.patch(uc.Check, "ask", lambda _, *args: asked.append(args[2]) or {"items": [{}] * turns})
        check.check_store()
        return check, asked

    def test_a_window_opened_and_closed_is_passed_over(self):
        check, asked = self.check([("older", 1, True), ("real", 2, True), ("empty-window", 3, False)], 2)
        self.assertEqual(asked, [uc.id_of(("local", "c", "real"))])
        self.assertEqual(check.failed, 0)
        self.assertIn("pass  an old session opens: 2 turns", self.text())

    def test_a_session_with_a_prompt_and_no_turns_fails(self):
        check, _ = self.check([("real", 2, True)], 0)
        self.assertEqual(check.failed, 1)
        self.assertIn("FAIL  an old session opens: 0 turns", self.text())

    def test_no_session_with_a_prompt_is_skipped(self):
        check, asked = self.check([("empty-window", 3, False)], 0)
        self.assertEqual((check.failed, asked), (0, []))
        self.assertIn("skip  an old session opens: there was none with a prompt", self.text())


class ReadTest(Temp):
    def test_a_program_out_of_reach_of_ctrl_c_and_a_time_limit(self):
        done = uc.run([sys.executable, "-c", "import os, sys; print(os.getsid(0) == os.getpid()); sys.exit(3)"])
        self.assertEqual((done.code, done.out.strip()), (3, "True"))
        self.assertEqual(uc.run([sys.executable, "-c", "import time; time.sleep(60)"], 0.3).code, -1)

    def test_the_environment(self):
        with mock.patch.dict(os.environ, {"GATEWAY_CAPTURE_DIR": "x", "ANTHROPIC_BASE_URL": "x", "XDG_DATA_HOME": "x", "KEEP": "1"}):
            env = uc.child_env()
        self.assertEqual(env.get("KEEP"), "1")
        self.assertFalse({"GATEWAY_CAPTURE_DIR", "ANTHROPIC_BASE_URL", "XDG_DATA_HOME"} & set(env))

    def test_open_claudes(self):
        uid, home = os.getuid(), "/Users/a"
        ps = (f"  10 {uid} ttys001 claude --settings {home}/.config/llm-gateway/claude-settings.json -p secret words\n"
              f"  11 {uid} ttys002 /x/claude --settings {home}/.local/state/llm-gateway/launches/1.json\n"
              f"  12 {uid} ?? /Applications/Claude.app/Contents/MacOS/Claude\n"
              f"  13 {uid + 1} ttys003 claude --settings {home}/.config/llm-gateway/claude-settings.json\n")
        self.patch(uc, "run", lambda *a, **k: uc.Done(0, ps, ""))
        self.assertEqual(uc.Check(mock.Mock()).claudes(), [(10, "ttys001"), (11, "ttys002")])

    def test_no_words_of_the_user_are_printed(self):
        out = io.StringIO()
        with mock.patch("sys.stdout", out):
            self.test_open_claudes()
        self.assertNotIn("secret", out.getvalue() + self.text())

    def test_ids_and_times(self):
        self.assertEqual(uc.json_id(uc.id_of(("local", "claude-code", "k-é"))), ["local", "claude-code", "k-é"])
        self.assertEqual(uc.id_of(("local", "claude-code", "x")), "WyJsb2NhbCIsImNsYXVkZS1jb2RlIiwieCJd")
        self.assertEqual(uc.seconds("1970-01-01T00:01:00.123456789Z"), 60)

    def test_store_counts(self):
        store = self.make_store()
        self.assertEqual(uc.ask_db(store, uc.COUNTS), [(1, 1)])
        with self.assertRaises(sqlite3.OperationalError):
            uc.ask_db(store, "DELETE FROM exchanges")

    def test_a_long_question_can_be_interrupted(self):
        store = self.make_store()
        old = signal.signal(signal.SIGALRM, uc.signals.got)
        self.addCleanup(signal.signal, signal.SIGALRM, old)
        signal.setitimer(signal.ITIMER_REAL, 0.2)
        with self.assertRaises(uc.Interrupted):
            uc.ask_db(store, "WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n) SELECT count(*) FROM n")

    def test_it_builds_this_checkout(self):
        check = uc.Check(mock.Mock())
        check.go = uc.shutil.which("go")
        self.assertTrue(check.go, "go is needed")
        self.patch(check, "ask")
        check.build(self.dir)
        self.assertTrue(check.built.is_file())
        self.assertTrue(re.fullmatch(r"\S+", check.new_version) and check.new_version != "unknown", check.new_version)


if __name__ == "__main__":
    unittest.main()
