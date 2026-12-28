#!/usr/bin/env python3
"""#542: the previous / next arrows beside the track name (#146, units without such buttons) leave the whole line to the name while the deck plays, and are
never there with the Web Console's switch off. The conditions are taken out of the packs' edits and worked out with node."""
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
# Exercise the runtime gates in a pack containing the controls. The JC11S pack omits them entirely.
EDITS = bp.edits(False, board="JP11")
HEADERS = {"deck view": "Skins/EngineOS/UI/CompositeControls/Deck/DeckItem/ArtistSong.qml", "older header": "Skins/Embedded/Views/MainView/ArtistSong.qml"}
WITHOUT_KEYS = ["JP11", "JP11S", "NH08", "NH08S", "NH10"]


def lines(rel):
    return "\n".join(new for _, new in EDITS[rel])


def value(text, name):
    return re.search(rf"readonly property bool {name}: (.*)", text)[1]


@unittest.skipUnless(shutil.which("node"), "needs node")
class TrackArrowsTest(unittest.TestCase):
    def test_when_they_are_there(self):
        for where, rel in HEADERS.items():
            with self.subTest(where):
                text = lines(rel)
                row = text[text.index("id: scSkipKeys\n"):]
                visible = re.search(r"\n\s+visible: (.*)", row)[1]
                program = f"""
const run = (board, playsOn, setting, copy) => {{
  const Config = {{ device: {{ name: board }} }}, root = setting === undefined ? undefined : {{ scTrackArrows: setting }};
  const scNoSkipKeys = {value(text, "scNoSkipKeys")}, scPlaysOn = playsOn;
  const artistSong = {{ scNoSkipKeys, scPlaysOn, scSkipKeysOn: {value(text, "scSkipKeysOn")}, deckIndex: 1, scHead: copy ? {{ title: "x" }} : null }};
  return !!({visible}) }};
const all = ["JP07", "JC11", "JP21", "JC11S", "JP24", "RMZ2", "JP11", "JP11S", "NH08", "NH08S", "NH10"];
console.log(JSON.stringify({{
  stopped: all.filter(b => run(b, false, true)), playing: all.filter(b => run(b, true, true)), off: all.filter(b => run(b, false, false) || run(b, true, false)),
  early: all.filter(b => run(b, false, undefined)), copy: all.filter(b => run(b, false, true, true)) }}));"""
                out = json.loads(subprocess.run(["node", "-e", program], check=True, capture_output=True, text=True).stdout)
                self.assertEqual(out["stopped"], WITHOUT_KEYS, "only units without such buttons, while the deck stands")
                self.assertEqual(out["playing"], [], "a deck that plays has the whole line for the name")
                self.assertEqual(out["off"], [], "switched off they are never there")
                self.assertEqual(out["early"], WITHOUT_KEYS, "before the settings are read: as by default")
                if where == "deck view":
                    self.assertEqual(out["copy"], [], "a lane that shows another player's deck has none")

    def test_a_tap_on_cue_moves_nothing(self):
        """The line changes only after a whole second in the new state, both ways: a short play keeps the arrows, a short stop does not bring them back."""
        for where, rel in HEADERS.items():
            with self.subTest(where):
                timer = re.search(r"Timer \{\n\s+interval: (\d+)\n\s+running: (.*)\n\s+onTriggered: (.*)\n", lines(rel))
                program = f"""
const run = (steps) => {{ const artistSong = {{ scNoSkipKeys: true, scPlaysOn: false, scPlaying: false }}, seen = []; let since = null;
  for (let ms = 0; ms <= 9000; ms += 50) {{
    for (const [at, plays] of steps) if (at === ms) artistSong.scPlaying = plays;
    const running = {timer[2]};
    if (!running) since = null; else if (since === null) since = ms;
    if (running && ms - since >= {timer[1]}) {{ {timer[3]}; since = null; seen.push([ms, artistSong.scPlaysOn]); }}
  }} return seen }};
console.log(JSON.stringify([run([[1000, true], [1600, false], [2200, true], [2900, false]]), run([[1000, true], [5000, false], [5500, true], [7000, false]])]));"""
                stabs, song = json.loads(subprocess.run(["node", "-e", program], check=True, capture_output=True, text=True).stdout)
                self.assertEqual(stabs, [], "cue stabs")
                self.assertEqual(song, [[2000, True], [8000, False]], "gone after a second of playing, back a second after the real stop")

    def test_the_arrows_still_do_nothing_while_the_deck_plays(self):
        for where, rel in HEADERS.items():
            with self.subTest(where):
                row = lines(rel)[lines(rel).index("id: scSkipKeys\n"):]
                self.assertRegex(row, r"onClicked: \{\n\s+if \(artistSong\.scPlaying")
                self.assertIn("opacity: artistSong.scPlaying ? 0.3 : 1\n", row, "in the first second they are dimmed, as before")

    def test_the_setting_reaches_the_screen(self):
        main = bp.SERVICES_MAIN
        self.assertIn("property bool scTrackArrows: true ", main)
        self.assertIn("if (v.trackArrows !== undefined) scTrackArrows = !!v.trackArrows\n", main)
        self.assertIn("\t\troot.scTrackArrows = true\n", main, "a settings.conf without the key means on")
        self.assertIn('else if (key === "track_arrows") root.scTrackArrows = val !== "0" && val.toLowerCase() !== "false"\n', main)


if __name__ == "__main__":
    unittest.main()
