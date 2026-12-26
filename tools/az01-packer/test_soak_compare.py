"""soak_compare.py: two browser evenings made by hand next to each other."""
import contextlib
import io
import sys
import tempfile
import unittest
from pathlib import Path

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import soak_compare  # noqa: E402


def evening(root, label, rounds, objects):
    """One run folder: each round rests and opens a folder; objects(round) are alive after every second round."""
    folder = Path(root) / (label + "-JP07-browse") / "enginex-storm"
    folder.mkdir(parents=True)
    lines, wall, cpu, n = [], 5_000_000, 1_000_000, 0
    for r in range(rounds + 1):
        if r % 2 == 0:
            lines.append("c\tr%d\tms=1\tvmsize=900000\tvmlck=800000\trss=800000\tused=300000\theld=300000\tobjects=%d\tgui=1\tconnections=100\thandlers=10"
                         % (r, objects(r)))
        if r < rounds:
            for kind in ("rest.closed", "folder"):
                n += 1
                lines.append("t\t%d\t%d\t0\t0\t%d\tb|%s|%d" % (wall, cpu, 7 * n - 7, kind, n))
                lines.append("t\t%d\t%d\t0\t0\t0\ts|%s|%d" % (wall + 100_000, cpu + 50_000, kind, n))
                lines.append("t\t%d\t%d\t0\t0\t%d\te|%s|%d" % (wall + 350_000, cpu + 100_000, 7 * n, kind, n))
                wall, cpu = wall + 400_000, cpu + 100_000
    (folder / "marks-1.tsv").write_text("\n".join(lines) + "\n")
    (folder / "qt-1.tsv").write_text("1\tw\t-\t-\tUIMK DONE|rounds=%d\n" % rounds)


class SoakCompareTest(unittest.TestCase):
    def compare(self, base, later):
        with tempfile.TemporaryDirectory() as d:
            evening(d, "r4", *base)
            evening(d, "r5", *later)
            out = io.StringIO()
            with contextlib.redirect_stdout(out):
                rc = soak_compare.main([d, "r4", "r5"])
            return rc, out.getvalue()

    def test_what_grows_only_in_the_later_build_is_named(self):
        rc, out = self.compare((40, lambda r: 1000), (40, lambda r: 1000 + 9 * r))
        self.assertEqual(rc, 2, out)
        self.assertIn("r5 JP07 browse: live objects grows +900.0 per 100", out)

    def test_the_same_growth_in_both_is_not_the_later_builds_own(self):
        rc, out = self.compare((40, lambda r: 1000 + 9 * r), (40, lambda r: 1000 + 9 * r))
        self.assertEqual(rc, 0, out)
        self.assertIn("- nothing", out)

    def test_a_curve_that_levels_off_later_is_not_more_growth(self):
        # Both end at the same place; the later build's last steps fall into the second half, so its slope there is steeper.
        rc, out = self.compare((40, lambda r: 1000 + min(r, 20) * 30), (40, lambda r: 1000 + min(r, 40) * 14))
        self.assertEqual(rc, 0, out)

    def test_a_shorter_run_is_compared_over_its_own_length(self):
        rc, out = self.compare((40, lambda r: 1000 + 10 * min(r, 20)), (20, lambda r: 1000 + 10 * r))
        self.assertEqual(rc, 0, out)
        self.assertIn("compared up to round 20", out)

    def test_a_missing_run_is_no_result(self):
        with tempfile.TemporaryDirectory() as d:
            evening(d, "r4", 40, lambda r: 1000)
            with contextlib.redirect_stdout(io.StringIO()):
                self.assertEqual(soak_compare.main([d, "r4", "r5"]), 1)


if __name__ == "__main__":
    unittest.main()
