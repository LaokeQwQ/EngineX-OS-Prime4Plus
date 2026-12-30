#!/usr/bin/env python3
import io
import tempfile
import unittest
from pathlib import Path
from contextlib import redirect_stdout

import growth


class GrowthTest(unittest.TestCase):
    def write(self, text: str) -> str:
        f = tempfile.NamedTemporaryFile("w", delete=False)
        f.write(text)
        f.close()
        self.addCleanup(lambda: Path(f.name).unlink(missing_ok=True))
        return f.name

    def test_growing_program_reports_ten_minute_value_slope_and_projection(self):
        # P layout: kind, seconds, side, name, pid, then longwatch's seven values.
        path = self.write(
            "P\t0\tA\tengine\t10\t100\t50\t200\t0\t4\t10\t1\n"
            "P\t600\tA\tengine\t10\t160\t80\t260\t0\t4\t12\t2\n"
            "P\t1200\tA\tengine\t10\t230\t110\t320\t0\t4\t14\t3\n"
        )
        rows = growth.summarise(growth.read_samples(path))
        rss = next(row for row in rows if row["metric"] == "rss_kb")
        self.assertEqual(rss["value_at_10m"], 160.0)
        self.assertAlmostEqual(rss["slope_per_hour"], 420.0)
        self.assertAlmostEqual(rss["projected_24h"], 10240.0)
        self.assertGreaterEqual(rss["slope_spread"], 0.0)

    def test_constant_series_has_zero_growth(self):
        path = self.write(
            "D\t0\tA\t/tmp\t100\t2\n"
            "D\t600\tA\t/tmp\t100\t2\n"
            "D\t1200\tA\t/tmp\t100\t2\n"
        )
        rows = growth.summarise(growth.read_samples(path))
        bytes_row = next(row for row in rows if row["metric"] == "bytes")
        self.assertEqual(bytes_row["value_at_10m"], 100.0)
        self.assertAlmostEqual(bytes_row["slope_per_hour"], 0.0)
        self.assertAlmostEqual(bytes_row["slope_spread"], 0.0)
        self.assertAlmostEqual(bytes_row["projected_24h"], 100.0)

    def test_cli_json_is_readable(self):
        path = self.write("F\t600\tB\t/var/log/x\t42\n")
        out = io.StringIO()
        with redirect_stdout(out):
            self.assertEqual(growth.main([path, "--json"]), 0)
        self.assertIn('"projected_24h": null', out.getvalue())


if __name__ == "__main__":
    unittest.main()
