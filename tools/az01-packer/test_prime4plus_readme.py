"""Keep both edition guides alongside (not underneath) the synced catalog."""

from pathlib import Path
import re
import unittest

ROOT = Path(__file__).resolve().parents[2]
CATALOG = '<a id="upstream-catalog"></a>'
LATEST = "https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus/releases/latest"


class EditionReadme(unittest.TestCase):
    def test_edition_precedes_complete_folded_catalog(self):
        front, folded = (ROOT / "README.md").read_text(encoding="utf-8").split(CATALOG)
        self.assertIn("PRIME 4+ 专属定制版", front)
        self.assertIn("首次安装可能清空", front)
        self.assertNotIn("Cd1s/EngineX-OS/releases/download/", front)
        self.assertTrue(folded.lstrip().startswith("<details>"))
        self.assertTrue(folded.rstrip().endswith("</details>"))
        self.assertEqual(folded.count("<details>"), folded.count("</details>"))
        for block in ("readme", "install", "support", "give", "licence"):
            self.assertIn(f"<!-- intro:begin {block} -->", folded)
        for lang in ("zh-CN", "zh-TW"):
            catalog = (ROOT / f"README.{lang}.md").read_text(encoding="utf-8")
            self.assertIn("](./README.md#upstream-catalog)", catalog)
            self.assertIn("](./README.md)", catalog[:1200])
            self.assertIn("](./PRIME4PLUS-performance.zh-CN.md)", catalog[:1200])

    def test_current_controls_and_original_edition_gallery(self):
        for name in ("README.md", "README.en.md"):
            with self.subTest(name=name):
                page = (ROOT / name).read_text(encoding="utf-8").split(CATALOG)[0]
                for term in (LATEST, "Key Shift", "Drum Roll", "Vocal Roll", "DreamSkin",
                             "StageLinQ", "ARMv7", "Output EQ", "SHA256SUMS.txt.sig",
                             "AutoBuildUp", "Last Word", "Stem Relay", "Key Play",
                             "Vocal Radar", "Mix Memory", "Next Track"):
                    self.assertIn(term, page)
                guide = "PRIME4PLUS-performance." + ("zh-CN" if name == "README.md" else "en") + ".md"
                self.assertIn(f"](./{guide})", page)
                self.assertTrue((ROOT / guide).is_file(), guide)
                pictures = set(re.findall(r"\]\(\./(docs/assets/prime4plus-[\w-]+\.jpg)\)", page))
                self.assertGreaterEqual(len(pictures), 6)
                for path in pictures:
                    self.assertTrue((ROOT / path).is_file(), path)
                for anchor in re.findall(r"\]\(#([a-z0-9-]+)\)", page):
                    self.assertIn(f'<a id="{anchor}"></a>', page + CATALOG)


if __name__ == "__main__":
    unittest.main()
