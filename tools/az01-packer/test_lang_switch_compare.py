#!/usr/bin/env python3
"""lang_switch_compare.py, the gate of doc-shots.sh DOC_SHOT_LANG_SWITCH (review of 0e5a54730: the check logged the texts but
never compared the live switch with a fresh start, so a broken switch could pass)."""
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

HERE = Path(__file__).resolve().parent
TOOL = HERE / "lang_switch_compare.py"
sys.path.insert(0, str(HERE))
import lang_switch_compare as lsc  # noqa: E402

PAD = " " * 40 + "[2026-12-20T06:19:22.983Z] [EMain          ] [qml                     ]"


def log(records):
    """An Engine log as the sandbox writes it: one padded, time-stamped line per probe record."""
    lines = ["[W] LANGSW-PROBE START board=JP07 pack-lang=en to=en" + PAD]
    for view, text in records:
        lines.append(f"[W] LANGSW-PROBE TXT {view}|{text}{PAD}")
    lines.append("[W] LANGSW-PROBE DONE switched=true touched=true lang=en stale=0 fails=0 before=0" + PAD)
    return "\n".join(lines) + "\n"


# What a fresh English start shows (excerpt of the real JP07 run of 0e5a54730: sidebar, tab and History hint).
FRESH = [(v, t) for v in lsc.VIEWS for t in ("Source", "Playlists", "Prepare", "History", "Folder")]
FRESH += [("Settings > Device", "Device"), ("Settings > Device", "Language"), ("after History", "Select a year or month folder, or a history list to view history content.")]


class LangSwitchCompareTest(unittest.TestCase):
    def run_tool(self, switched, fresh):
        with tempfile.TemporaryDirectory() as tmp:
            a, b = Path(tmp) / "switch.log", Path(tmp) / "fresh.log"
            a.write_text(log(switched), encoding="utf-8")
            b.write_text(log(fresh), encoding="utf-8")
            p = subprocess.run([sys.executable, "-I", str(TOOL), str(a), str(b), "en"], capture_output=True, text=True)
            return p.returncode, p.stdout

    def test_a_switch_that_reads_as_a_fresh_start_passes(self):
        rc, out = self.run_tool(FRESH + [("before Playlists", "歌单")], FRESH)
        self.assertEqual(rc, 0, out)
        self.assertIn("differences=0", out)
        self.assertIn("LANGSW-COMPARE PASS", out)

    def test_the_old_pack_fails_with_the_differing_strings_named(self):
        # Release head 31e9d6cd5 after zh-Hans -> en: the sidebar kept 歌单 / 准备 / 文件夹, the tab read Devices, the hint stayed Chinese.
        old = []
        for view, text in FRESH:
            text = {"Playlists": "歌单", "Prepare": "准备", "Folder": "文件夹", "Device": "Devices",
                    "Select a year or month folder, or a history list to view history content.": "选择年份或月份文件夹，或历史记录列表，以查看历史内容。"}.get(text, text)
            old.append((view, text))
        rc, out = self.run_tool(old, FRESH)
        self.assertEqual(rc, 1, out)
        self.assertIn("LANGSW-COMPARE DIFF after Playlists | only after the switch: 歌单", out)
        self.assertIn("LANGSW-COMPARE DIFF after Playlists | only after a fresh start: Playlists", out)
        self.assertIn("LANGSW-COMPARE DIFF Settings > Device | only after the switch: Devices", out)
        self.assertIn("LANGSW-COMPARE DIFF after History | only after the switch: 选择年份", out)
        self.assertIn("LANGSW-COMPARE FAIL", out)

    def test_a_wrong_but_valid_word_fails_even_with_no_stale_text(self):
        # SEARCH and Search are both English rows: the stale scan cannot see it, the comparison does.
        rc, out = self.run_tool(FRESH + [("after Search", "SEARCH")], FRESH + [("after Search", "Search")])
        self.assertEqual(rc, 1, out)
        self.assertIn("only after the switch: SEARCH", out)
        self.assertIn("only after a fresh start: Search", out)

    def test_a_missing_or_empty_view_fails(self):
        rc, out = self.run_tool([r for r in FRESH if r[0] != "Sources"], FRESH)
        self.assertEqual(rc, 1, out)
        self.assertIn("LANGSW-COMPARE MISSING Sources | no text seen after the switch", out)
        rc, out = self.run_tool([], [])
        self.assertEqual(rc, 1, out)
        self.assertEqual(out.count("MISSING"), 2 * len(lsc.VIEWS))

    def test_records_are_read_from_the_padded_engine_lines(self):
        with tempfile.TemporaryDirectory() as tmp:
            p = Path(tmp) / "e.log"
            p.write_text(log([("after Files", "A | B"), ("after Files", "  Folder ")]) + "unrelated line\n", encoding="utf-8")
            self.assertEqual(lsc.texts(p), {"after Files": {"A | B", "Folder"}})


if __name__ == "__main__":
    unittest.main()
