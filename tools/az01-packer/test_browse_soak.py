"""browse_soak.py: the report of an evening in the browser, on marks made by hand."""
import collections
import re
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import browse_soak  # noqa: E402


def evening(directory, rounds, cost, alive):
    """marks-1.tsv: each round rests, then opens a folder in cost(round) ms; alive(round) models after every fourth round."""
    lines, wall, cpu, n = [], 5_000_000, 1_000_000, 0
    def thing(kind, ms):
        nonlocal wall, cpu, n
        n += 1
        lines.append("t\t%d\t%d\t0\t0\t%d\tb|%s|%d" % (wall, cpu, 7 * n - 7, kind, n))
        wall += ms * 1000
        lines.append("t\t%d\t%d\t0\t0\t0\ts|%s|%d" % (wall, cpu + ms * 500, kind, n))
        wall, cpu = wall + 250_000, cpu + ms * 1000
        lines.append("t\t%d\t%d\t0\t0\t%d\te|%s|%d" % (wall, cpu, 7 * n, kind, n))
    for r in range(rounds + 1):
        if r % 4 == 0:
            lines.append("g\t%d\t%d\t%d" % (wall, 20_000 + 1000 * r, 21_000 + 1000 * r))
            lines.append("c\tr%d\tms=%d\tvmsize=900000\tobjects=%d" % (r, wall // 1000, 1000 + alive(r)))
            lines.append("k\tr%d\t%d\tHierarchyFilterModel < AIRTouchList" % (r, alive(r)))
            lines.append("k\tr%d\t70\tTimer < Item" % r)
        if r < rounds:
            thing("rest.closed", 1)
            thing("folder", cost(r))
    (Path(directory) / "marks-1.tsv").write_text("\n".join(lines) + "\n")


class BrowseSoakReportTest(unittest.TestCase):
    def report(self, cost, alive):
        with tempfile.TemporaryDirectory() as d:
            evening(d, 40, cost, alive)
            out = []
            self.assertEqual(browse_soak.report([d], out.append), 0)
            return out

    def test_what_grows_is_named_with_its_slope(self):
        out = self.report(lambda r: 100 + 3 * r, lambda r: 9 * r)
        folder = next(x for x in out if x.startswith("folder"))
        self.assertIn("+300", folder)  # 3 ms a round are 300 in a hundred
        self.assertIn("grows: live objects HierarchyFilterModel < AIRTouchList: 36 > 180 > 360 (9.0 a round)", "\n".join(out))
        self.assertNotIn("grows: live objects Timer", "\n".join(out))
        self.assertIn("median pause 22.0 ms in the first fifth, 58.0 ms in the last", "\n".join(out))

    def test_one_slow_moment_of_the_host_is_no_slope(self):
        out = self.report(lambda r: 4000 if r == 37 else 100, lambda r: 50)
        folder = next(x for x in out if x.startswith("folder")).split("|")
        self.assertIn("+0", folder[1])
        self.assertFalse([x for x in out if x.startswith("grows")])

    def test_a_run_without_marks_is_no_result(self):
        with tempfile.TemporaryDirectory() as d:
            self.assertEqual(subprocess.run([sys.executable, "-I", str(HERE / "browse_soak.py"), d], capture_output=True).returncode, 1)


class BrowseSoakProbeTest(unittest.TestCase):
    def test_the_probe_with_the_storm_and_the_evening_declares_no_name_twice(self):
        # One QML object holds all three: a name declared twice and Engine loads no probe at all.
        text = "".join((HERE / n).read_text() for n in ("ui-monkey-probe.qml", "browse-storm-probe.qml.inc", "browse-soak-probe.qml.inc"))
        names = collections.Counter(re.findall(r"^    (?:(?:readonly )?property [\w<>]+ |function )(\w+)", text, re.M))
        self.assertEqual(sorted(n for n, times in names.items() if times > 1), [])


if __name__ == "__main__":
    unittest.main()
