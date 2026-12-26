#!/usr/bin/env python3
"""A track list sorted by Comment shows the comment (Engine forum 72065, PRIME GO, stock 5.4.0).

Stock's column beside the artist is 180 px whatever the row and the text, and a longer text runs through it at 3.6 ms per
px of its doubled text. This applies the pack's patches to the stock files of the 5.4.0 qrc and runs the patched width
binding in node: a short text keeps stock's 180 px, a longer one gets the width it needs up to 40 % of the row, and beside
the track list's waveform the column stays stock's. The qrc is on the build host (ENGINEX_LAB, as in test_ui_mod.py).
"""

from __future__ import annotations

import json
import re
import shutil
import subprocess
import unittest

from test_dual_column import LAB, VERSIONS, pack_module

LAYOUTS = "Views/BrowseView/Components/LayoutStates/%sLayoutDelegateState.qml"
SORT_ROLE = "Views/BrowseView/Components/Components/SortRole.qml"

# row width, width of the text, waveform in the list -> column width
CASES = [
    (840, 0, False, 180), (840, 60, False, 180), (840, 176, False, 180), (840, 250.4, False, 255),
    (840, 332, False, 336), (840, 900, False, 336), (1240, 900, False, 496), (400, 900, False, 180), (840, 900, True, 180),
]


def patched(bp, version: str, rel: str) -> tuple[str, str]:
    stock = (LAB / version / "qrc" / rel).read_text(encoding="utf-8")
    text = stock
    for old, new in bp.edits(False).get(rel, []):
        text = bp.patch(text, old, new, rel)
    return stock, text


def binding(text: str, name: str) -> str:
    m = re.search(r"property real " + name + r": (.*(?:\n\s+[?:].*)*)", text)
    if not m:
        raise AssertionError(f"SortRole.qml has no {name}: the column keeps one width for every text")
    return m.group(1)


class CommentColumnTest(unittest.TestCase):
    def files(self, rel):
        for version, root in VERSIONS:
            if not (LAB / version / "qrc" / root).is_dir():
                self.skipTest(f"{LAB / version / 'qrc'} not found (run on the build host)")
            bp = pack_module(version)
            bp.ROOT = root
            yield patched(bp, version, root + rel)

    @unittest.skipUnless(shutil.which("node"), "node runs the patched QML JavaScript")
    def test_the_column_is_as_wide_as_the_comment_needs(self):
        script = ("const [b, cases] = JSON.parse(process.argv[1]); console.log(JSON.stringify(cases.map(c => { const row = {width: c[0]}, "
                  "scTextSize = {advanceWidth: c[1]}, trackList = {showOverView: c[2]}; return eval(b) })))")
        for _, text in self.files(SORT_ROLE):
            r = subprocess.run(["node", "-e", script, json.dumps([binding(text, "scWidth"), CASES])], capture_output=True, text=True, timeout=30)
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(json.loads(r.stdout), [c[3] for c in CASES])

    @unittest.skipUnless(shutil.which("node"), "node runs the patched QML JavaScript")
    def test_only_the_first_line_of_a_comment_is_measured(self):
        # The row shows one line. Measuring all of a comment with line breaks gave "128..." 40 % of the row, and the artist less.
        said = ["", "warm-up", "128\nwarm up for the late set", "128\r\nwarm up", "128\rwarm up", "128\u2028warm up", "\nsecond line only"]
        script = "const [b, said] = JSON.parse(process.argv[1]); console.log(JSON.stringify(said.map(displayData => eval(b))))"
        for _, text in self.files(SORT_ROLE):
            measured = re.search(r"TextMetrics \{.*?\btext: (.+) \}$", text, re.M).group(1)
            r = subprocess.run(["node", "-e", script, json.dumps([measured, said])], capture_output=True, text=True, timeout=30)
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(json.loads(r.stdout), ["", "warm-up", "128", "128", "128", "128", ""])

    def test_both_layouts_that_show_the_column_use_that_width(self):
        for layout in ("Default", "Comfortable"):
            for stock, text in self.files(LAYOUTS % layout):
                with self.subTest(layout=layout):
                    block = r"target: sortRoleItem\n(?:(?!\n    \}).)*?\n\s+width: ([^\n]+)"
                    self.assertEqual(re.search(block, stock, re.S).group(1), "180")
                    self.assertEqual(re.search(block, text, re.S).group(1), "sortRoleItem.scWidth")

    def test_the_file_imports_the_type_that_measures(self):
        for _, text in self.files(SORT_ROLE):  # with stock's "import QtQuick 2.0" no screen at all comes up
            self.assertIn("TextMetrics {", text)
            major, minor = map(int, re.search(r"^import QtQuick (\d+)\.(\d+)$", text, re.M).groups())
            self.assertGreaterEqual((major, minor), (2, 4))

    def test_a_longer_comment_runs_at_a_pace_one_can_read(self):
        for stock, text in self.files(SORT_ROLE):
            self.assertNotIn("speedMultiplier", stock)  # ScrollableText.qml's own 3.6
            self.assertEqual(re.findall(r"speedMultiplier: ([\d.]+)", text), ["7.8"])
            self.assertEqual(re.findall(r"pauseDuration: (\d+)", text), ["2000"])


if __name__ == "__main__":
    unittest.main()
