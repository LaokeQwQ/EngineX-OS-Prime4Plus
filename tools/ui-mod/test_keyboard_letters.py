#!/usr/bin/env python3
"""The letters behind a key of the on-screen keyboard, held down (#596).   python3 tools/ui-mod/test_keyboard_letters.py"""
import importlib.util
import re
import sys
import unittest
from pathlib import Path

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE.parent / "az01-packer"))
import legacy_names as legacy  # noqa: E402

STOCK = "QtQuick/VirtualKeyboard/content/layouts/EngineOS/en_US/main.qml"
QRC = Path(legacy.LAB) / "5.4.0" / "qrc" / STOCK
CZECH = "áčďéěíňóřšťúůýž"


def behind(text):
    return dict(re.findall(r'text: "(\w)"\s*\n\s*alternativeKeys: "([^"]*)"', text))


class Letters(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        s = importlib.util.spec_from_file_location("bp_letters", HERE / "build_packs.py")
        bp = importlib.util.module_from_spec(s)
        s.loader.exec_module(bp)
        cls.edits = dict(bp.edits(False)).get(STOCK, [])
        cls.copy = (HERE / "keyboard_layouts/en_US/main.qml").read_text(encoding="utf-8")

    def test_every_czech_letter_is_behind_its_plain_one(self):
        keys = behind(self.copy)
        for letter, plain in zip(CZECH, "acdeeinorstuuyz"):
            self.assertIn(letter, keys[plain], plain)
        for plain, letters in keys.items():  # the plain letter is marked in the row, and none is there twice
            self.assertIn(plain, letters)
            self.assertEqual(len(set(letters)), len(letters), plain)

    def test_engines_own_layout_gets_them_too(self):
        # Our copy lies on every unit and is used only beside a keyboard Mod: changing that alone would have changed nothing for the DJ who asked.
        self.assertEqual({new for _, new in self.edits}, {'alternativeKeys: "ěêëèeé"', 'alternativeKeys: "ůűūũûuüúù"'})
        for _, new in self.edits:
            self.assertEqual(self.copy.count(new), 1)

    @unittest.skipUnless(QRC.is_file(), "the official layout is in the lab")
    def test_nothing_else_differs_from_the_official_layout(self):
        text = QRC.read_text(encoding="utf-8")
        for old, new in self.edits:
            self.assertEqual(text.count(old), 1, old)
            text = text.replace(old, new)
        self.assertEqual(behind(text), behind(self.copy))
        self.assertEqual(text.replace("HandwritingModeKey {", "ChangeLanguageKey {"), self.copy)


if __name__ == "__main__":
    unittest.main()
