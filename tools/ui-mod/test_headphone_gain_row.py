#!/usr/bin/env python3
"""#540: the unit's own Headphone Gain row stands right after the official one, on the models that have ours, and a dragged slider saves its value."""
import importlib.util
import json
import re
import shutil
import subprocess
import unittest
from pathlib import Path

HERE = Path(__file__).resolve().parent
spec = importlib.util.spec_from_file_location("build_packs", HERE / "build_packs.py")
bp = importlib.util.module_from_spec(spec)
spec.loader.exec_module(bp)
bp.ROOT = "Skins/Embedded/"
EDITS = bp.edits(False)
MIXER = next(rel for rel in EDITS if rel.endswith("Preferences/MixerTabContent.qml"))


class HeadphoneGainRow(unittest.TestCase):
    def test_the_row(self):
        new = [b for a, b in EDITS[MIXER] if a == "HeadphoneGain {},"]
        self.assertEqual(len(new), 1)
        self.assertTrue(new[0].startswith("HeadphoneGain {},\n"), "the official row stays, for the models that have it")
        for line in ('text: "Headphone Gain"', "visible: root.scHasHeadphoneGain", "from: -10", "to: 10", "stepSize: 1", "sliderValue: root.scHeadphoneGain",
                     "sliderValueText: root.scDb(root.scHeadphoneGain)", 'root.scSlide("headphoneGain", Math.round(value))'):
            self.assertIn(line, new[0])
        self.assertTrue(new[0].rstrip().endswith("},"), "the next official row follows")

    @unittest.skipUnless(shutil.which("node"), "needs node")
    def test_where_it_is_and_what_the_slider_does(self):
        text = bp.SERVICES_MAIN
        shown = re.search(r"readonly property bool scHasHeadphoneGain: (.*)", text)[1]
        slide = text[text.index("\tfunction scSlide(key, value) {"):text.index("\tfunction scSlideFlush() {")]
        program = f"""
const out = []
for (const [scBoard, official, off] of [["JP11", false, ""], ["JP11", true, ""], ["JP11", false, "dsp-guards"], ["JC11", true, ""], ["JC11S", true, ""], ["JP07", false, ""], ["", false, ""]]) {{
  const Config = {{ ui: {{ preferences: {{ hasHeadphoneGain: official }} }} }}, scOff = name => name === off
  out.push({shown})
}}
let scHeadphoneGain = 0, scOutputEqLow = 0, scOutputEqMid = 0, scOutputEqHigh = 0, scMicFxAmount = 50, scMic2FxAmount = 50, saves = 0
const scSlidePending = {{}}, scSlideSave = {{ restart() {{ saves++ }} }}
{slide.replace(chr(9) + "function ", chr(9) + "var ").replace("var scSlide(key, value) {", "var scSlide = function(key, value) {").replace("var scSlideValue(key) {", "var scSlideValue = function(key) {")}
const root = {{ scSlideValue }}
scSlide("headphoneGain", 4); scSlide("headphoneGain", 4); scSlide("headphoneGain", -10)
console.log(JSON.stringify([out, scHeadphoneGain, scSlidePending, saves, scOutputEqLow]))
"""
        got = subprocess.run(["node", "-e", program], capture_output=True, text=True, timeout=60)
        self.assertEqual(got.returncode, 0, got.stderr)
        self.assertEqual(json.loads(got.stdout), [[True, False, False, False, False, False, False], -10, {"headphoneGain": -10}, 2, 0])

    def test_the_value_comes_back_from_the_service(self):
        for line in ('else if (key === "headphoneGain") scHeadphoneGain = parseInt(val) || 0', "scHeadphoneGain = v.headphoneGain || 0"):
            self.assertEqual(bp.SERVICES_MAIN.count(line), 1, line)


if __name__ == "__main__":
    unittest.main()
