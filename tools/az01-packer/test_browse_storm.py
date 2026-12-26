"""browse-storm.sh's reader, probe and dead-object finder. Run: python3 -m unittest test_browse_storm (the crash test needs gcc)."""
import importlib.util
import json
import platform
import re
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path

HERE = Path(__file__).resolve().parent
spec = importlib.util.spec_from_file_location("browse_storm", HERE / "browse_storm.py")
bs = importlib.util.module_from_spec(spec)
spec.loader.exec_module(bs)

STATE = {"in": ["BIG", "SMALL"], "device": "BIG", "collection": "Playlists", "browsing": True}
CRASH = """GONE CRASH signal 11 at address 0xf0000004, 90000 ms after the start, pc libQt6Qml.so.6.7.2+0x1ca5bc _ZN3QV414QObjectWrapper4wrapEPNS_15ExecutionEngineEP7QObject+0x18
GONE OBJECT 0x1234: destroyed objects noted 9, looking at the last 9
GONE DESTROYED 0x1234 class=10ProxyModel 633 ms before (at 1 ms, #1 from the end) tid=4
GONE JS stack=[frame={level="0",func="scDetachItem",file="qrc:/Skins/Embedded/BreadcrumbStackView.qml",fullname="x",line="79",language="js"}]
"""


def act(n, a):
    return "UIMK ACT|%d|%s|%s" % (n, json.dumps(a), json.dumps(STATE))


class Reader(unittest.TestCase):
    def setUp(self):
        self.root = Path(tempfile.mkdtemp())
        self.addCleanup(shutil.rmtree, self.root)
        self.arm = self.root / "enginex-storm"
        self.arm.mkdir()

    def run_of(self, n, texts, why="done", rc="0", kind="storm", seconds="60", crash=""):
        (self.arm / ("qt-%d.tsv" % n)).write_text("".join("%d\tW\tSceneGraph\tdefault\t%s\n" % (i, t.replace("\\", "\\\\")) for i, t in enumerate(texts)))
        with open(self.arm / "runs.tsv", "a") as f:
            f.write("\t".join((str(n), kind, "7", why, rc, seconds, "")) + "\n")
        if crash:
            (self.arm / ("crash-%d.txt" % n)).write_text(crash)

    def report(self):
        out = []
        return bs.report([self.root], out.append), "\n".join(out)

    BEGIN = "UIMK START|JP07|enginex|storm|"

    def test_a_quiet_run_is_no_finding(self):
        self.run_of(1, [self.BEGIN, act(1, ["back", 0])])
        rc, text = self.report()
        self.assertEqual(rc, 0, text)
        self.assertIn("JP07 enginex 0.02 1 0", text)

    def test_a_crash_is_named_by_place_object_and_line_and_its_replay_is_told(self):
        self.run_of(1, [self.BEGIN, act(1, ["open", 0.5, 0.4, 20]), act(2, ["back", 30])], "exit", "139", crash=CRASH)
        self.run_of(2, [self.BEGIN, act(1, ["back", 30])], "exit", "139", "replay", crash=CRASH)
        rc, text = self.report()
        self.assertEqual(rc, 1)
        self.assertRegex(text, r"1 x crash libQt6Qml:QV4::QObjectWrapper::wrap, gone ProxyModel, BreadcrumbStackView.qml:79 scDetachItem")
        self.assertIn("again in the replay", text)

    def test_a_crash_in_a_run_of_nothing_but_replays_is_a_finding(self):  # STORM_REPLAY=
        self.run_of(1, [self.BEGIN, act(1, ["back", 30])], "done", "137", "replay")
        self.run_of(2, [self.BEGIN, act(1, ["back", 30])], "exit", "139", "replay", crash=CRASH)
        rc, text = self.report()
        self.assertEqual(rc, 1, text)
        self.assertIn("JP07 enginex 0.03 2 1", text)

    def test_no_run_at_all_is_a_finding(self):
        self.assertEqual(self.report()[0], 1)

    def test_an_abort_is_named_by_who_asked_for_it(self):
        text = "GONE CRASH signal 6 at address 0x6d, 9 ms after the start, pc libc.so.6+0x81934\nGONE   #11 libc.so.6+0x36138 gsignal+0x18\n" \
               "GONE   #63 libQt6Core.so.6.7.2+0x95ba8 _ZNK14QMessageLogger5fatalEPKcz+0x40\nGONE   #79 libQt6Test.so.6.7.2+0x116c0 _ZN5QTest10asciiToKeyEc+0x898\n"
        self.run_of(1, [self.BEGIN, act(1, ["back", 0])], "exit", "134", crash=text)
        self.assertIn("1 x crash libQt6Test:QTest::asciiToKey\n", self.report()[1])

    def test_a_crash_without_a_trace_still_counts(self):
        self.run_of(1, [self.BEGIN, act(1, ["back", 0]), "UIMK CRASH|11|pc=Engine+0x5bcce4|lr=Engine+0x1|SceneGraph"], "exit", "139")
        self.run_of(2, [self.BEGIN, act(1, ["back", 0])], "exit", "134")
        rc, text = self.report()
        self.assertEqual(rc, 1)
        self.assertIn("crash 11, pc=Engine+0x5bcce4" if "crash 11," in text else "pc=Engine+0x5bcce4", text)
        self.assertIn("without a trace, status 134", text)

    def test_a_regular_quit_is_no_crash_and_a_storm_that_never_began_is_a_finding(self):
        self.run_of(1, [self.BEGIN, act(1, ["back", 0])], "exit", "0")
        self.assertEqual(self.report()[0], 0)
        self.run_of(2, [self.BEGIN], "exit", "0")
        self.assertIn("never began", self.report()[1])

    def test_frozen_stuck_dead_and_hanging_screens(self):
        self.run_of(1, [self.BEGIN, act(1, ["back", 0]), "UIMK FREEZE|7000|x", "UIMK STUCK|storm 40|Dialog", "UIMK DEAD|storm 40|no"], "hang", "137")
        rc, text = self.report()
        self.assertEqual(rc, 1)
        for want in ("stood still", "cannot be closed: Dialog", "does not open", "1 x hang"):
            self.assertIn(want, text)

    def test_script_errors_are_listed_but_are_no_finding(self):
        late = "qrc:/a.qml:5: TypeError: Cannot read property 'x' of null"
        self.run_of(1, [self.BEGIN, act(1, ["back", 0]), late, late])
        rc, text = self.report()
        self.assertEqual(rc, 0, text)
        self.assertIn("2 x enginex " + late, text)

    def test_a_freeze_on_an_overloaded_host_says_so(self):
        for load, want in (("3.10", False), ("58.60", True)):
            shutil.rmtree(self.arm)
            self.arm.mkdir()
            self.run_of(1, [self.BEGIN, act(1, ["back", 0]), "UIMK FREEZE|7000|x"])
            (self.arm / "memory.tsv").write_text("seconds\trun\tkB\tload\n5\t1\t400000\t%s\n" % load)
            rc, text = self.report()
            self.assertEqual((rc, "load was up to" in text), (1, want), text)

    def test_memory_is_judged_on_long_runs_only(self):
        for rate, want in ((20000, 1), (500, 0)):
            shutil.rmtree(self.arm)
            self.arm.mkdir()
            self.run_of(1, [self.BEGIN, act(1, ["back", 0])], seconds="1200")
            (self.arm / "memory.tsv").write_text("seconds\trun\tkB\n" + "".join("%d\t1\t%d\n" % (s, 400000 + s * rate // 60) for s in range(0, 1200, 10)))
            self.assertEqual(self.report()[0], want, rate)
        self.assertIsNone(bs.growth(self.arm, {"n": "2"}))

    def test_the_last_actions_and_the_state_before_them(self):
        self.run_of(1, [act(n, ["back", n]) for n in range(1, 31)] + ['UIMK ACT|31|["ba'])
        got = bs.last(self.arm / "qt-1.tsv", 20)
        self.assertEqual([a[1] for a in got["acts"]], list(range(11, 31)))
        self.assertEqual(got["start"], STATE)
        self.assertEqual(got["states"], [STATE] * 20)


class Probe(unittest.TestCase):
    def test_every_placeholder_is_filled(self):
        with tempfile.TemporaryDirectory() as tmp:
            out, replay = Path(tmp) / "p.qml", Path(tmp) / "r.json"
            replay.write_text(json.dumps({"start": STATE, "acts": [["type", "é\"", 1, 20]]}))
            bs.probe(HERE / "ui-monkey-probe.qml", HERE / "browse-storm-probe.qml.inc", out, str(replay),
                     dict(BOARD="JP07", UI="enginex", MODE="storm", SEED="3", SECONDS="9", BURST="0", PAGES="", SHOTS="0", LOADS="0"))
            text = out.read_text(encoding="utf-8")
        self.assertEqual(re.findall(r"@[A-Z]+@", text), [])
        self.assertEqual(text.count("function stormMore("), 1)
        self.assertEqual(text.count("{"), text.count("}"))

    def test_the_guest_fills_the_same_names(self):
        guest = (HERE / "browse-storm-guest.sh").read_text()
        both = (HERE / "ui-monkey-probe.qml").read_text(encoding="utf-8") + (HERE / "browse-storm-probe.qml.inc").read_text(encoding="utf-8")
        for name in set(re.findall(r"@([A-Z]+)@", both)) - {"STORM", "REPLAY"}:
            self.assertRegex(guest, r"\b%s=" % name)


@unittest.skipUnless(shutil.which("gcc") and platform.machine() in ("aarch64", "armv7l"), "needs gcc on an ARM host: qobject-poison.c reads ARM's registers")
class Poison(unittest.TestCase):
    """qobject-poison.c on a stand-in Qt: a use after the end faults, and the report names the object's class."""

    def test_a_use_after_the_end_is_named(self):
        qt = """
#include <cstdlib>
struct QObject { virtual ~QObject(); void *d; };
QObject::~QObject() {}
"""
        user = """
#include <cstdio>
#include <signal.h>
#include <cstdlib>
struct QObject { virtual ~QObject(); void *d; };
struct ProxyModel : QObject { void *source[8]; virtual void data(); };
void ProxyModel::data() {}
extern "C" void uimk_crash_more(FILE *, int, siginfo_t *, void *) __attribute__((weak));
static void crashed(int sig, siginfo_t *i, void *c) { uimk_crash_more(stdout, sig, i, c); fflush(stdout); _Exit(3); }
int main() {
    struct sigaction a = {}; a.sa_sigaction = crashed; a.sa_flags = SA_SIGINFO; sigaction(SIGSEGV, &a, 0); sigaction(SIGBUS, &a, 0);
    ProxyModel *volatile m = new ProxyModel; m->data(); delete m;
    m->data(); puts("survived"); return 0;
}
"""
        with tempfile.TemporaryDirectory() as tmp:
            d = Path(tmp)
            (d / "qt.cpp").write_text(qt)
            (d / "user.cpp").write_text(user)
            for cmd in (["g++", "-O1", "-shared", "-fPIC", "-o", d / "libqt.so", d / "qt.cpp"],
                        ["g++", "-O1", "-rdynamic", "-o", d / "user", d / "user.cpp", d / "libqt.so", "-Wl,-rpath," + tmp],
                        ["gcc", "-O2", "-fno-omit-frame-pointer", "-Wall", "-Wextra", "-Werror", "-shared", "-fPIC", "-o", d / "poison.so", HERE / "qobject-poison.c", "-ldl", "-lpthread"]):
                subprocess.run([str(c) for c in cmd], check=True)
            r = subprocess.run([str(d / "user")], env={"LD_PRELOAD": str(d / "poison.so"), "UIMK_POISON": "1"}, capture_output=True, text=True, timeout=30)
        self.assertEqual(r.returncode, 3, r.stdout + r.stderr)
        self.assertRegex(r.stdout, r"GONE DESTROYED 0x[0-9a-f]+ class=10ProxyModel")


if __name__ == "__main__":
    unittest.main()
