#!/usr/bin/env python3
"""The Instant Stems switch in Settings > Services on the deck (#197)."""

from __future__ import annotations

import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import test_shadow_loops as loops

bp = loops.bp
SOURCE = Path(bp.__file__).read_text(encoding="utf-8")


class InstantStemsSwitchTest(unittest.TestCase):
    def test_row_is_directly_under_stems_processing(self):
        entries = bp.SERVICES_ENTRIES
        row = entries.index('text: "Instant Stems"')
        self.assertEqual(entries.count('text: "Instant Stems"'), 1)
        self.assertLess(entries.index('text: "Stems Processing"'), row)
        self.assertLess(row, entries.index('text: "Live Stream"'))
        block = entries[row : entries.index("},", row)]
        self.assertIn("EntryBase.SwitchEntry", entries[entries.rindex("EntryBase.", 0, row) : row])
        self.assertIn("checkedExternally: !!root.scInstantStems", block)
        self.assertIn('onClicked: root.scCall("instantStems=" + (root.scInstantStems ? 0 : 1))', block)
        # only with a route that can compute them
        self.assertIn('visible: ["lan", "server", "auto"].indexOf(root.scStemsTarget) >= 0', block)

    def test_off_by_default_and_follows_what_stream_sync_saved(self):
        self.assertEqual(SOURCE.count("\tproperty bool scInstantStems: false\n"), 1)
        self.assertNotIn("scInstantStems: true", SOURCE)
        self.assertEqual(SOURCE.count("\t\tscInstantStems = !!v.instantStems\n"), 1)
        self.assertEqual(SOURCE.count('\t\t\telse if (key === "instantStems") scInstantStems = on\n'), 1)
        # the setting lives in instant-stems.json, never in settings.conf
        self.assertNotIn('"instant_stems"', SOURCE)

    def test_translated(self):
        rows = [l.split("\t") for l in (Path(bp.__file__).parent / "i18n.tsv").read_text(encoding="utf-8").splitlines()]
        row = [r for r in rows if r[0] == "Instant Stems"]
        self.assertEqual(len(row), 1)
        self.assertEqual(len(row[0]), 4)
        self.assertTrue(all(row[0]))


if __name__ == "__main__":
    unittest.main()
