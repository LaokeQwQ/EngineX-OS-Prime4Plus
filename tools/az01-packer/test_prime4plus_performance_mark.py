"""Session marks in the PRIME 4+ browser: reuse rows and keep their controls intact."""

import re
import shutil
import subprocess
import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "ui-mod"))
import build_packs as bp  # noqa: E402

ART = "Skins/Embedded/Views/BrowseView/Components/Components/AlbumArt.qml"


def art(board):
    return "\n".join(new for _, new in bp.edits(False, board=board)[ART])


class PrimeGigMark(unittest.TestCase):
    def test_uses_the_active_skin_prefix(self):
        previous = bp.ROOT
        try:
            for root in ("Skins/Embedded/", "Embedded/"):
                bp.ROOT = root
                key = root + "Views/BrowseView/Components/Components/AlbumArt.qml"
                for dev in (False, True):
                    with self.subTest(root=root, dev=dev):
                        edits = bp.edits(dev, board="JC11S")[key]
                        self.assertEqual(sum(new.count('objectName: "scGigDot"') for _, new in edits), 1)
        finally:
            bp.ROOT = previous

    def test_only_prime_rows_get_one_noninteractive_dot(self):
        qml = art("JC11S")
        self.assertEqual(qml.count('objectName: "scGigDot"'), 1)
        self.assertNotIn("scGigDot", art("JP07"))
        self.assertIn('objectName: "albumArt_placeholder"', qml)
        self.assertIn("root.scRowArt(", qml)
        self.assertLess(qml.index("albumArt_placeholder"), qml.index("scGigDot"))
        marker = qml.split('objectName: "scGigDot"', 1)[1].split("\n    }", 1)[0]
        self.assertIn("visible: scGigKind >= 1 && scGigKind <= 3", marker)
        self.assertNotRegex(marker, r"MouseArea|TapHandler|Timer|XMLHttpRequest|Canvas|Text\s*\{")

    @unittest.skipUnless(shutil.which("node"), "requires Node")
    def test_recycled_row_reads_new_song_and_ignores_hidden_or_unloaded_rows(self):
        m = re.search(r"readonly property int scGigKind: (\{.*?\n        \})", art("JC11S"), re.S)
        self.assertIsNotNone(m)
        script = "function lookup(root, row, parent) " + m[1] + r"""
const assert = require('node:assert/strict');
let calls = 0;
const root = {scGigMemory:true, scGigMark(title, artist) {
    calls++;
    assert.equal(artist, "DJ");
    return title === "P" ? 1 : title === "P (Edit)" ? 2 : 3;
}};
const row = {modelData:{song:"P", artist:"DJ"}};
const image = {visible:true, width:50, height:50};
const get = () => lookup(root, row, image);
assert.equal(get(), 1);
row.modelData = {song:"P (Edit)", artist:"DJ"};
assert.equal(get(), 2);
row.modelData.song = "Q";
assert.equal(get(), 3);
root.scGigMemory = false;
assert.equal(get(), 0);
root.scGigMemory = true;
image.visible = false;
assert.equal(get(), 0);
image.visible = true;
row.modelData.artist = "";
assert.equal(get(), 0);
row.modelData = null;
assert.equal(get(), 0);
assert.equal(calls, 3);
"""
        subprocess.run(["node", "-"], input=script, text=True, timeout=10, check=True)


if __name__ == "__main__":
    unittest.main()
