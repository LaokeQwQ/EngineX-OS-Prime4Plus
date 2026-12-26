"""The packs archive holds English whole and every other language as its differences (pack_delta.py); nobody may see that."""
import os
import platform
import shutil
import subprocess
import sys
import tarfile
import tempfile
import unittest
from pathlib import Path

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
sys.path.insert(0, str(HERE.parent / "az01-packer"))
import legacy_names as legacy
import pack_delta as pd
import packs_once

QRC = Path(os.environ.get("ENGINEX_QRC") or Path(legacy.LAB) / "5.4.0/qrc")
LANGUAGES = ("en", "zh-Hans", "zh-Hant", "es")

ENGLISH = {"A/Main.qml": b'x: 1\ntext: "Hello"\ny: "Off", "On"\n', "A/Same.qml": b"same\n", "B.qml": "é 1\nold\n".encode()}
SPANISH = {"A/Main.qml": 'x: 1\ntext: "¡Hola!"\ny: "No", "Sí"\n'.encode(), "A/Same.qml": b"same\n", "B.qml": "è 1\nmás\nlíneas\n".encode(),
           "C/Own.qml": b"solo\n"}


class DeltaTests(unittest.TestCase):
    def test_a_language_comes_back_byte_for_byte(self):
        slim = pd.make(ENGLISH, SPANISH)
        self.assertEqual(set(slim), {pd.NAME, "C/Own.qml"})   # what English does not have stays a file
        self.assertEqual({**pd.expand(ENGLISH, slim[pd.NAME]), "C/Own.qml": b"solo\n"}, SPANISH)
        self.assertNotIn(b"Same.qml", slim[pd.NAME])

    def test_edits_at_every_edge(self):
        for old, new in ((b"abc", b"abc"), (b"abc", b"xbc"), (b"abc", b"abx"), (b"aaa", b"aa"), (b"aa", b"aaa"), (b"a\nb\n", b"a\nb"),
                         (b"a", b"b\nc\n"), (b"abab\ncdcd\n", b"ab\ncdcdcd\n")):
            with self.subTest(old=old, new=new):
                self.assertEqual(pd.expand({"f": old}, pd.make({"f": old}, {"f": new})[pd.NAME]), {"f": new})

    def test_a_file_missing_in_the_language_stops_the_build(self):
        with self.assertRaises(SystemExit) as e:
            pd.make(ENGLISH, {k: v for k, v in SPANISH.items() if k != "A/Same.qml"})
        self.assertIn("A/Same.qml", str(e.exception))

    def test_another_english_file_is_noticed(self):
        slim = pd.make(ENGLISH, SPANISH)[pd.NAME]
        with self.assertRaises(ValueError):
            pd.expand({**ENGLISH, "A/Main.qml": ENGLISH["A/Main.qml"].replace(b"x: 1", b"x: 2")}, slim)
        with self.assertRaises(KeyError):
            pd.expand({k: v for k, v in ENGLISH.items() if k != "A/Main.qml"}, slim)

    def test_the_gates_count_is_the_same_for_both_ways_to_stand(self):
        with tempfile.TemporaryDirectory() as tmp:
            packs = Path(tmp)
            slim = pd.make(ENGLISH, SPANISH)
            for lang, files in (("en", ENGLISH), ("es", slim), ("whole", SPANISH)):
                for rel, data in {**files, ".pack.bin": b"index", "Skins/Common/Items/QmlWarnings.qml": b"probe"}.items():
                    (packs / lang / rel).parent.mkdir(parents=True, exist_ok=True)
                    (packs / lang / rel).write_bytes(data)
            for lang, n in (("en", 3), ("es", 4), ("whole", 4)):
                r = subprocess.run([sys.executable, "-I", str(HERE / "pack_delta.py"), "count", tmp, lang], capture_output=True, text=True)
                self.assertEqual((lang, r.stdout.strip()), (lang, str(n)), r.stderr)


class ShippedPackTests(unittest.TestCase):
    """The real packs: what build_packs.py makes and what its archive holds."""

    @classmethod
    def setUpClass(cls):
        if not QRC.is_dir():
            raise unittest.SkipTest(f"{QRC} not found (run on the build host)")
        cls.tmp = Path(tempfile.mkdtemp(prefix="pack-delta-"))
        cls.addClassCleanup(shutil.rmtree, cls.tmp, ignore_errors=True)
        cls.out = cls.tmp / "packs"
        r = packs_once.run(["python3", str(HERE / "build_packs.py"), "--qrc", str(QRC), "--out", str(cls.out)], capture_output=True, text=True)
        assert r.returncode == 0, r.stderr
        cls.archive = cls.out.with_suffix(".tar.gz")

    def test_the_archive_is_the_whole_packs(self):
        whole = {}
        for path in self.out.rglob("*"):
            rel = path.relative_to(self.out).as_posix()
            if path.is_file():
                whole[rel if rel.startswith(("icons/", "keyboard_layouts/")) else "packs/" + rel] = path.read_bytes()
        got = pd.read_archive(self.archive)
        self.assertEqual(sorted(got), sorted(whole))
        self.assertEqual([n for n in whole if whole[n] != got[n]], [])

    def test_the_screen_files_stand_once(self):
        with tarfile.open(self.archive) as t:
            members = t.getmembers()
        self.assertEqual([m.name for m in members if not (m.isfile() or m.isdir())], [])   # older installers refuse links
        blocks = {lang: sum((m.size + 4095) // 4096 for m in members if m.isfile() and m.name.startswith(f"packs/{lang}/")) for lang in LANGUAGES}
        self.assertGreater(blocks["en"], 1000)
        for lang in LANGUAGES[1:]:
            self.assertLess(blocks[lang], blocks["en"] // 20, f"{lang} takes {blocks[lang] * 4} KiB, nearly a pack of its own")
            self.assertIn(f"packs/{lang}/{pd.NAME}", [m.name for m in members])

    @unittest.skipUnless(platform.machine() == "aarch64" and shutil.which("gcc"), "the hook builds on ARM")
    def test_the_hook_gives_every_file_of_every_language(self):
        """The hook's own code over what the archive holds, loose and as its index, against the whole pack."""
        stand = self.tmp / "stand"
        with tarfile.open(self.archive) as t:
            t.extractall(stand, filter="data")
        program = self.tmp / "pack_index"
        subprocess.run(["gcc", "-O2", "-w", "-o", str(program), str(HERE / "pack_index.c"), "-ldl", "-lpthread", "-lm"], check=True)
        for lang in LANGUAGES:
            with self.subTest(lang=lang):
                files = pd.tree(self.out / lang)
                want = [f"/{rel} {len(files[rel])} {pd.content_stamp(files[rel])}" for rel in sorted(files, key=str.encode)]
                for how in ("loose", "index"):
                    r = subprocess.run([str(program), how, str(stand / "packs" / lang), "-"], input="".join(f"/{rel}\n" for rel in sorted(files, key=str.encode)),
                                       capture_output=True, text=True)
                    self.assertEqual(r.returncode, 0, r.stderr)
                    self.assertEqual(r.stdout.splitlines(), want, how)


if __name__ == "__main__":
    unittest.main()
