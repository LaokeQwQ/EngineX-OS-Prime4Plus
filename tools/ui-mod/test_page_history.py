"""The screens of the released versions, as a unit needs them to carry a Mod over to the version of today (page_history.py). The Go side
(pkg/mods, carry_test.go) reads the file that is made here."""
import gzip
import io
import json
import subprocess
import sys
import tarfile
import tempfile
import unittest
import zlib
from pathlib import Path

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import page_history as h

DATA = HERE.parents[1] / "pkg/mods/testdata/pages"
TAGS = ("v5.4.0.1", "v5.4.0.5-r2")


def official(page):
    file = DATA / "official" / page
    return file.read_text() if file.is_file() else None


class PageHistoryTest(unittest.TestCase):
    def setUp(self):
        self.dir = Path(self.enterContext(tempfile.TemporaryDirectory()))

    def versions(self):
        return {t: h.read_pages(DATA / "versions" / t) for t in TAGS}

    def test_the_file_the_go_tests_read_is_the_one_made_here(self):
        made = h.make(h.read_pages(DATA / "en"), self.versions(), official)
        self.assertEqual(json.loads(gzip.decompress((DATA / h.NAME).read_bytes())), made,
                         f"pkg/mods/testdata/pages/{h.NAME} is an old one: write it again with page_history.make and page_history.write")

    def test_every_version_of_a_page_comes_back_and_each_text_is_there_once(self):
        a, b, c = "Item {\n}\n", "Item {\n    x: 1\n}\n", "Item {\n    x: 2\n    y: 3\n}"
        made = h.make({"P.qml": c}, {"v5.4.0.10": {"P.qml": b}, "v5.4.0.5-r2": {"P.qml": a}, "v5.4.0.5": {"P.qml": b}, "v5.4.0.4": {"P.qml": a}}, lambda page: a)
        old = made["pages"]["P.qml"]["old"]
        self.assertEqual([o["v"] for o in old], ["official", "5.4.0.5"])
        self.assertEqual([h.apply(c, o["e"]) for o in old], [a, b])
        self.assertEqual([o["sum"] for o in old], [zlib.crc32(a.encode()), zlib.crc32(b.encode())])
        self.assertNotIn("now", made["pages"]["P.qml"])

    def test_versions_stand_in_the_order_of_their_release(self):
        tags = ["v5.4.0.10", "v5.4.0.5-r10", "v5.4.0.5", "v5.4.0.5-r2", "v5.4.0.4-r5"]
        self.assertEqual(sorted(tags, key=h.order), ["v5.4.0.4-r5", "v5.4.0.5", "v5.4.0.5-r2", "v5.4.0.5-r10", "v5.4.0.10"])
        self.assertEqual(h.name("v5.4.0.5-r10"), "5.4.0.5 r10")

    def test_a_page_of_engines_own_has_its_text_when_it_was_ours_once_or_a_mod_wants_it(self):
        stock = {"A.qml": "Item { a: 1 }\n", "B.qml": "Item { b: 1 }\n", "C.qml": "Item { c: 1 }\n"}
        made = h.make({}, {"v5.4.0.1": {"A.qml": "Item { a: 2 }\n"}}, stock.get, ["B.qml", "Gone.qml"])["pages"]
        self.assertEqual(sorted(made), ["A.qml", "B.qml"])
        self.assertEqual((made["A.qml"]["now"], [o["v"] for o in made["A.qml"]["old"]]), (stock["A.qml"], ["5.4.0.1"]))
        self.assertEqual(made["B.qml"], {"old": [], "now": stock["B.qml"]})

    def test_the_archive_grows_by_a_release_and_keeps_every_text_once(self):
        archive = self.dir / "page-history.tar.xz"
        page = "Skins/View/Bar.qml"
        for tag in TAGS:
            run = subprocess.run([sys.executable, h.__file__, "add", archive, tag, DATA / "versions" / tag], capture_output=True, text=True)
            self.assertEqual(run.returncode, 0, run.stderr)
        packs = self.dir / "ui-packs.tar"  # as an image has it
        with tarfile.open(packs, "w") as t:
            for name, text in ((f"packs/en/{page}", self.versions()[TAGS[0]][page]), ("packs/es/X.qml", "no"), ("packs/en/img/a.png", "no")):
                info = tarfile.TarInfo(name)
                info.size = len(text)
                t.addfile(info, io.BytesIO(text.encode()))
        run = subprocess.run([sys.executable, h.__file__, "add", archive, "v5.4.0.6", packs], capture_output=True, text=True)
        self.assertEqual(run.returncode, 0, run.stderr)
        have = h.read_archive(archive)
        self.assertEqual(have, {**self.versions(), "v5.4.0.6": {page: self.versions()[TAGS[0]][page]}})
        with tarfile.open(archive) as t:
            self.assertEqual([m.name for m in t if m.islnk()], [f"v5.4.0.6/{page}"])
        for wrong in (["add", archive, "5.4.0.6", packs], ["add", archive, "v5.4.0.6", self.dir / "nothing"], []):
            self.assertNotEqual(subprocess.run([sys.executable, h.__file__, *wrong], capture_output=True).returncode, 0, wrong)

    def test_a_release_that_was_forgotten_is_found(self):
        file = self.dir / h.NAME
        h.write(file, h.make(h.read_pages(DATA / "en"), {TAGS[0]: self.versions()[TAGS[0]]}, official))
        self.assertEqual(h.check(file, DATA / "en", DATA / "versions" / TAGS[0]), [])
        self.assertEqual(h.check(file, DATA / "en", DATA / "versions" / TAGS[1]), ["Skins/View/Bar.qml"])
        self.assertEqual(h.check(file, DATA / "en", DATA / "en"), [])

    def test_the_pages_the_mods_of_the_hub_change_are_known(self):
        pages = h.hub_pages(HERE.parents[1] / "docs/mods/packages")
        self.assertIn("Skins/Embedded/Views/StatusBar/Indicators/TimeIndicator.qml", pages)  # two Mods change this one
        self.assertFalse([p for p in pages if p.startswith(("EngineXMods/", "keyboard_layouts/"))])


if __name__ == "__main__":
    unittest.main()
