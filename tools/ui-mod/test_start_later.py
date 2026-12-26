#!/usr/bin/env python3
"""Start speed: what a start need not show is not built before Engine takes commands.

Stock 5.4.0 builds the whole screen before its first picture: the waveforms of both directions, of all decks, and each of them twice.
These tests hold the rules of the places that wait (build_packs.later_loader) on the real QML of the firmware lab, and run them in node."""

from __future__ import annotations

import importlib.util
import json
import re
import shutil
import subprocess
import sys
import tarfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
SPEC = importlib.util.spec_from_file_location("ui_mod_build_packs", ROOT / "tools/ui-mod/build_packs.py")
bp = importlib.util.module_from_spec(SPEC)
assert SPEC.loader is not None
SPEC.loader.exec_module(bp)
sys.path.insert(0, str(ROOT / "tools/az01-packer"))
import legacy_names as legacy  # noqa: E402

LAB = Path(legacy.LAB) / "5.4.0/qrc"
WAVES = "Skins/EngineOS/UI/CompositeControls/Waveforms/"
_EDITS = {}


def patched(rel: str) -> str:
    if not _EDITS:
        _EDITS.update(bp.edits(False))
    text = (LAB / rel).read_text(encoding="utf-8")
    for old, new in _EDITS.get(rel, []):
        text = bp.patch(text, old, new, rel)
    return text


def node(script: str):
    r = subprocess.run(["node", "-e", script], capture_output=True, text=True, timeout=30)
    if r.returncode:
        raise AssertionError(r.stderr)
    return json.loads(r.stdout)


def loader(text: str, name: str) -> dict:
    """The four rules of one waiting Loader, as JavaScript expressions."""
    part = text[text.index(f"id: {name}\n"):]
    part = part[:part.index("sourceComponent:")]
    lines = re.sub(r"\n +(?=[^\n]*)", " ", part)
    want = {}
    for key, stop in (("readonly property bool scShown: ", " asynchronous: "), ("asynchronous: ", " onScShownChanged: "), (" active: ", " visible: ")):
        i = lines.index(key) + len(key)
        want[key.strip().rstrip(":").split()[-1]] = lines[i:lines.index(stop, i)].strip()
    return want


@unittest.skipUnless(LAB.is_dir(), "needs the stock 5.4.0 QML of the firmware lab")
class StartLaterTest(unittest.TestCase):
    def test_the_waveform_of_the_other_direction_is_never_built(self):
        for name, direction in (("VerticalWaveforms", "Vertical"), ("HorizontalWaveforms", "Horizontal")):
            self.assertEqual(re.findall(r"waveformOrientation: (Qt\.\w+)", (LAB / (WAVES + name + ".qml")).read_text(encoding="utf-8")),
                             [f"Qt.{direction}"] * (2 if name[0] == "V" else 1), "a container's direction is a constant")
        text = patched("Skins/EngineOS/UI/CompositeControls/Waveform/Waveform.qml")
        self.assertEqual(re.findall(r"Loader \{\n            anchors\.fill: parent\n            active: waveform\.waveformOrientation === (Qt\.\w+)\n", text),
                         ["Qt.Horizontal", "Qt.Vertical"])
        self.assertNotIn("visible: waveform.waveformOrientation", text)
        self.assertEqual(text.count("{"), text.count("}"))

    def test_the_latch_is_not_set_from_inside_the_load(self):
        """A property `active` depends on, set in onLoaded, is a binding loop whenever the content is built at once."""
        lines = bp.later_loader("shown", "wanted", "")
        self.assertIn("onScShownChanged: if (scShown) scBuilt = true\n", lines)
        self.assertNotIn("onLoaded", lines)

    def test_the_rest_waits_for_the_event_loop_and_the_unlocked_engine(self):
        main = patched("Skins/Embedded/EmbeddedMain.qml")
        self.assertEqual([main.count(f"property bool {p}: false") for p in ("scLater", "scLast")], [1, 1])
        timer = main[main.index("property bool scLater: false"):]
        self.assertIn("interval: 100; repeat: true; running: !root.scLast", timer[:400])
        body = re.search(r"onTriggered: (\{.*?\n        \})", timer, re.S).group(1)
        out = node(f"""
const run = (unlockAt, missing, foreign) => {{ let ticks = 0, first = 0; const root = {{ scLater: false, scLast: false, scOwnTimes: !foreign }};
  for (let t = 1; t <= 200; t++) {{
    const PlanckGUI = missing ? {{ views: null }} : {{ views: {{ splashScreenController: {{ viewModel: {{ isUnlocked: t >= unlockAt }} }} }} }};
    (() => {body})();
    if (root.scLater && !first) first = t;
    if (root.scLast) return [first, t - first];
  }} return -1 }};
console.log(JSON.stringify([run(1), run(7), run(1000), run(1, true), run(7, false, true)]));""")
        self.assertEqual(out[4], [1, 0], "a Mod's own TimeInfo.qml: everything at the first tick, as stock builds it")
        self.assertEqual(out[:4], [[1, 15], [7, 15], [100, 15], [100, 15]], "at the first tick after the unlock, after ten seconds whatever happens; menus and pages after the decks")

    @unittest.skipUnless(shutil.which("node"), "needs node")
    def test_a_waveform_out_of_sight_waits_and_one_in_sight_never_does(self):
        for name, ids, direction in (("Vertical", ("leftWaveformLoader", "rightWaveformLoader"), 2), ("Horizontal", ("waveformLoader",), 1)):
            text = patched(WAVES + name + "Waveforms.qml")
            for i in ids:
                rules = loader(text, i)
                out = node(f"""
const Qt = {{ Horizontal: 1, Vertical: 2 }}, planckQuickView = {{ screenLocation: 0 }};
const run = (s) => {{
  const Config = {{ device: {{ name: s.board || "JC11", isPlayer: !!s.player }} }}, root = {{ scLater: !!s.later, scOwnTimes: !s.foreign }};
  const waveformView = s.none ? null : {{ visible: !!s.visible, isActiveOnScreen: () => true }}, scBuilt = !!s.built;
  const control = {{ waveformOrientation: s.direction }}, verticalWaveforms = {{ control, isPortrait: false, deckStyle: 0 }}, horizontalWaveforms = verticalWaveforms;
  const scShown = {rules["scShown"]}; const asynchronous = {rules["asynchronous"]}; const active = {rules["active"]};
  return [!!active, !!asynchronous];
}};
const mine = {direction}, other = 3 - mine;
console.log(JSON.stringify([
  run({{ direction: mine, visible: true }}), run({{ direction: mine, visible: false }}), run({{ direction: other, visible: true }}),
  run({{ direction: mine, visible: false, later: true }}), run({{ direction: other, visible: true, later: true }}),
  run({{ direction: mine, visible: false, built: true }}), run({{ direction: mine, visible: true, none: true, later: true }}),
  run({{ direction: 1, visible: true, board: "JP07", later: true }}), run({{ direction: mine, visible: false, later: true, foreign: true }}) ]));""")
                self.assertEqual(out[0], [True, False], "what is shown is built at once, whole")
                self.assertEqual([out[1][0], out[2][0]], [False, False], "the other layer and the other direction are not built before the start is over")
                self.assertEqual([out[3], out[4]], [[True, True], [True, True]], "afterwards they are, between two pictures")
                self.assertEqual(out[5][0], True, "what is built stays")
                self.assertEqual(out[6][0], False, "stock's own condition holds")
                self.assertEqual(out[7][0], direction == 1, "four-player view: no hidden vertical bank (#461)")
                self.assertEqual(out[8], [True, False], "with a Mod's own TimeInfo.qml it is built whole")

    @unittest.skipUnless(shutil.which("node"), "needs node")
    def test_decks_and_pads_out_of_sight_wait(self):
        """EngineX keeps both layers' headers and pads for quick layer changes: ready soon, not before the first picture."""
        text = patched("Skins/EngineOS/UI/CompositeControls/DeckTrackData/DeckTrackData.qml")
        for i, own, other in (("mainLoader", 1, 2), ("miniLoader", 2, 1)):
            rules = loader(text, i)
            out = node(f"""
const PerformanceViewDeckInterface = {{ Main: 1, Mini: 2 }};
const run = (visible, scSizeMode, later, built, foreign) => {{ const root = {{ scLater: later, scOwnTimes: !foreign }}, scBuilt = built;
  const control = {{ visible, scSizeMode, scGrouped: true, scSplit: false, scCanMini: true }};
  const scShown = {rules["scShown"]}; return [!!({rules["active"]}), {rules["asynchronous"]}]; }};
console.log(JSON.stringify([run(true, {own}, false, false), run(false, {own}, false, false), run(true, {other}, false, false), run(false, {own}, true, false), run(false, {other}, false, true), run(false, {own}, true, false, true)]));""")
            self.assertEqual(out, [[True, False], [False, True], [False, True], [True, True], [True, True], [True, False]])
        self.assertIn("readonly property bool scShown: deck.visible\n", patched("Skins/EngineOS/UI/CompositeControls/Deck/Deck.qml"))
        pads = patched("Skins/EngineOS/UI/CompositeControls/DeckPads/DeckPads.qml")
        self.assertIn("readonly property bool scShown: visible\n", pads)
        self.assertIn("sourceComponent: Pads { deckIndex: scDeckNum }\n", pads)

    @unittest.skipUnless(shutil.which("node"), "needs node")
    def test_the_grid_editor_waits_and_the_other_dialogs_stay_as_stock_has_them(self):
        """A dialog built after the start may do what it does while it is made: the mixer menu of a PRIME 4 G2 opened by itself."""
        text = patched("Skins/Embedded/Items/Base/Overlay.qml")
        self.assertIn("property bool scWaits: false", text)
        part = text[text.rindex("Loader {", 0, text.index("sourceComponent: OverlayContent {")):]
        shown = re.search(r"readonly property bool scShown: (.*)\n", part).group(1)
        active = re.search(r"\n +active: (.*)\n", part).group(1)
        slices = re.search(r"\n +asynchronous: (.*)\n", part).group(1)
        inner = re.search(r"\n +scSlices: (.*)\n", part).group(1)
        out = node(f"""
const run = (scWaits, shown, scLast, scBuilt, foreign) => {{ const dialog = {{ scWaits, shown }}, root = {{ scLast, scOwnTimes: !foreign }}, scShown = {shown}; return [!!({active}), {slices}, {inner}] }};
console.log(JSON.stringify([run(false, false, false, false), run(true, false, false, false), run(true, true, false, false), run(true, false, true, false), run(true, false, false, true), run(true, false, true, false, true)]));""")
        self.assertEqual(out, [[True, False, False], [False, True, True], [True, False, False], [True, True, True], [True, True, True], [True, False, False]],
                         "stock: at once and whole; one that waits: not at the start, at once when it is shown, in slices afterwards, and it stays; whole with a Mod's own TimeInfo.qml")
        self.assertEqual(patched("Skins/Embedded/Items/Base/OverlayContent.qml").count("asynchronous: scSlices\n"), 2)
        waits = [rel for rel, pairs in sorted(_EDITS.items()) if "scWaits: true" in repr(pairs)]
        self.assertEqual(waits, ["Skins/Embedded/Views/Common/BeatGridEditView/BeatGridEditView.qml"])
        self.assertIn("/GUI/TouchFxViewEnabled", patched("Skins/Embedded/Views/TouchFx/TouchFxViewLoader.qml"))
        self.assertIn('pShow: Planck.getProperty("/GUI/TouchFxViewEnabled")', (LAB / "Skins/Embedded/Views/TouchFx/TouchFxView.qml").read_text(encoding="utf-8"))

    @unittest.skipUnless(shutil.which("node"), "needs node")
    def test_a_time_display_shows_one_side_in_whatever_order_its_parts_come(self):
        text = patched("Skins/Embedded/Items/TimeInfo.qml")
        turn = re.search(r"onSideChanged: (\{.*?\n        \})", text, re.S).group(1)
        front, back = re.findall(r"onItemChanged: (if \(item\) .*)", text)
        out = node(f"""
const Flipable = {{ Front: 0, Back: 1 }}, Qt = {{ binding: f => f() }};
const run = order => {{
  let side = 0, implicitHeight, implicitWidth; const flipable = {{ get side() {{ return side }} }};
  const front = {{ item: null, implicitHeight: 10, implicitWidth: 1 }}, back = {{ item: null, implicitHeight: 20, implicitWidth: 2 }};
  const born = (l, code) => {{ l.item = {{ showing: false }}; const item = l.item; code(item) }};
  for (const what of order) {{
    if (what === "front") born(front, item => {{ {front} }});
    if (what === "back") born(back, item => {{ {back} }});
    if (what === "turn") {{ side = 1 - side; (() => {turn})() }}
  }}
  return [front.item.showing, back.item.showing, implicitHeight];
}};
console.log(JSON.stringify([run(["front", "back", "turn"]), run(["turn", "front", "back"]), run(["front", "turn", "back"]), run(["front", "back", "turn", "turn"])]));""")
        self.assertEqual(out, [[False, True, 20], [False, True, 20], [False, True, 20], [True, False, 10]])

    def test_only_our_own_time_display_lets_anything_be_built_in_slices(self):
        """The XDJ-AZ theme (3.0.0, 3.1.3) replaces TimeInfo.qml with a copy that turns its sides over blindly, like stock: built in slices, the time
        beside the deck's name in Touch FX faced away from the DJ for good, and one TypeError was in the log. A Mod's copy says nothing, so nothing is."""
        says = "root.scOwnTimes = true\n"
        main = patched("Skins/Embedded/EmbeddedMain.qml")
        self.assertEqual(main.count("property bool scOwnTimes: false"), 1)
        self.assertEqual(patched("Skins/Embedded/Items/TimeInfo.qml").count(says), 1)
        self.assertEqual([rel for rel, pairs in _EDITS.items() if says in repr(pairs).replace("\\n", "\n")], ["Skins/Embedded/Items/TimeInfo.qml"])
        for rel in sorted(_EDITS):   # every slice asks for it
            if not (LAB / rel).is_file() or not any(w in repr(_EDITS[rel]) for w in ("scBuilt", "scSlices")):
                continue
            for line in re.findall(r"\n +(?:asynchronous|scSlices): (.*)", patched(rel)):
                self.assertTrue(line == "scSlices" or line.endswith("root.scOwnTimes"), f"{rel}: {line}")
        for package in sorted((ROOT / "docs/mods/packages").glob("*.tar.gz")):   # a Mod that builds on ours must not carry the word along with stock's turning
            with tarfile.open(package) as t:
                for m in t.getmembers():
                    text = t.extractfile(m).read().decode("utf-8", "replace") if m.name.endswith("TimeInfo.qml") else ""
                    if "showing = !front.item.showing" in text:
                        self.assertNotIn("scOwnTimes", text, f"{package.name}: {m.name}")


if __name__ == "__main__":
    unittest.main()
