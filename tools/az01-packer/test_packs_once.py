"""The shared pack builds of the tests (packs_once.py): the same result as the command itself, built once."""
import os
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest import mock

import packs_once

BUILDER = """
import sys, tarfile, pathlib
a = sys.argv[1:]
with open(pathlib.Path(__file__).with_name("builds"), "a") as f: f.write("x")
qrc, out = (pathlib.Path(a[a.index(o) + 1]) for o in ("--qrc", "--out"))
if not (qrc / "stock.qml").is_file(): sys.exit(f"{qrc}: no stock.qml")
(out / "en").mkdir(parents=True)
(out / "en/a.qml").write_text((qrc / "stock.qml").read_text() + (" release" if "--release" in a else ""))
with tarfile.open(out.with_suffix(".tar.gz"), "w:gz") as t: t.add(out / "en", arcname="packs/en")
print("en 1 files")
"""


class PacksOnceTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.tmp = Path(tmp.name).resolve()
        for name in ("ui-mod", "lab/qrc", "lab/empty", "elsewhere", "cache"):
            (self.tmp / name).mkdir(parents=True)
        (self.tmp / "ui-mod/build_packs.py").write_text(BUILDER)
        (self.tmp / "lab/qrc/stock.qml").write_text("stock")
        (self.tmp / "elsewhere/stock.qml").write_text("changed by the test")
        for target, value in (("UI_MOD", self.tmp / "ui-mod"), ("place", lambda: self.tmp / "cache"), ("sources", lambda: "v1")):
            patch = mock.patch.object(packs_once, target, value)
            patch.start()
            self.addCleanup(patch.stop)
        patch = mock.patch.object(packs_once.legacy, "LAB", str(self.tmp / "lab"))
        patch.start()
        self.addCleanup(patch.stop)

    def build(self, qrc, out, *extra, **how):
        return packs_once.run(["python3", str(self.tmp / "ui-mod/build_packs.py"), "--qrc", str(qrc), "--out", str(self.tmp / out), *extra],
                              **(how or dict(capture_output=True, text=True)))

    def builds(self):
        return len((self.tmp / "ui-mod/builds").read_text())

    def test_one_build_and_a_copy_for_every_test(self):
        for out in ("one", "two"):
            done = self.build(self.tmp / "lab/qrc", out)
            self.assertEqual((done.returncode, done.stdout, done.stderr), (0, "en 1 files\n", ""))
            self.assertEqual((self.tmp / out / "en/a.qml").read_text(), "stock")
            self.assertTrue((self.tmp / (out + ".tar.gz")).is_file())
            (self.tmp / out / "en/a.qml").write_text("a test may change its copy")
        self.assertEqual(self.builds(), 1)
        self.build(self.tmp / "lab/qrc", "three", "--release")
        self.assertEqual((self.tmp / "three/en/a.qml").read_text(), "stock release")
        self.assertEqual(self.builds(), 2)

    def test_no_archive_is_left_beside_a_temporary_folder(self):
        with mock.patch.object(packs_once.tempfile, "gettempdir", lambda: str(self.tmp)):
            with self.assertRaisesRegex(ValueError, "stays behind"):
                self.build(self.tmp / "lab/qrc", "one")
        self.assertFalse((self.tmp / "one.tar.gz").exists())

    def test_other_sources_are_another_build(self):
        self.build(self.tmp / "lab/qrc", "one")
        with mock.patch.object(packs_once, "sources", lambda: "v2"):
            self.build(self.tmp / "lab/qrc", "one")
        with mock.patch.dict(os.environ, ENGINEX_BUILD_TAG="x"):
            self.build(self.tmp / "lab/qrc", "one")
        self.assertEqual(self.builds(), 3)

    def test_a_failure_is_the_commands_own_and_is_not_kept(self):
        for _ in range(2):
            done = self.build(self.tmp / "lab/empty", "one")
            self.assertEqual(done.returncode, 1)
            self.assertIn("no stock.qml", done.stderr)
        with self.assertRaises(subprocess.CalledProcessError):
            self.build(self.tmp / "lab/empty", "one", check=True)
        self.assertEqual(list((self.tmp / "cache").glob("*[!k]")), [])

    def test_qml_from_outside_the_lab_is_always_built(self):
        for _ in range(2):
            self.build(self.tmp / "elsewhere", "one")
            self.assertEqual((self.tmp / "one/en/a.qml").read_text(), "changed by the test")
        self.assertEqual(self.builds(), 2)


if __name__ == "__main__":
    unittest.main()
