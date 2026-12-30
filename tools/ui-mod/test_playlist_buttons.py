#!/usr/bin/env python3
"""#601: three Playlist Bank buttons A B C at the top of the library, for the models that have none.

The official software has the whole Playlist Bank; the buttons only press the official properties. This runs the buttons' own
JavaScript in node: what a tap, a hold, SHIFT, a finger that slides off, a recall that runs (or never ends) and a missing controller do, which button
shows as open, and what the setting does. In the real 5.4.0 Engine: tools/shadow-twin/check_playlist_buttons.py.
"""

from __future__ import annotations

import json
import re
import shutil
import subprocess
import unittest
from pathlib import Path

from test_dual_column import LAB, block_after, pack_module

NODE = unittest.skipUnless(shutil.which("node"), "node runs the pack's QML JavaScript")
STOCK = unittest.skipUnless((LAB / "5.4.0/qrc").is_dir(), "needs the stock 5.4.0 QML of the firmware lab")
BOARDS = ["JP07", "JP08", "JP13", "JP14", "JP11", "JP11S", "JC11", "JC11S", "JC16", "JP20", "JP21", "NH08", "NH08S", "NH10"]
BANK_KEYS = ["JP24", "RMZ2"]  # PRIME 4 G2 and SYSTEM ONE have the buttons themselves


def node(script: str, *args) -> object:
    r = subprocess.run(["node", "-e", script, *(json.dumps(a) for a in args)], capture_output=True, text=True, timeout=30)
    if r.returncode:
        raise AssertionError(r.stderr)
    return json.loads(r.stdout)


def function(text: str, name: str) -> str:
    head = f"function {name}("
    start = text.index(head)
    return text[start:text.index("{", start)] + block_after(text[start:], head)


def handler(text: str, name: str) -> str:
    """The statement of a `name: ...` handler on one line."""
    m = re.search(rf"^\s*{name}: (.+?)(?: //.*)?$", text, re.M)
    if not m:
        raise AssertionError(f"no {name}")
    return m.group(1)


# The buttons as node runs them: the pack's functions and pointer handlers, over the official properties as they were measured.
# A pointer is what Qt's MouseArea does: pressed; pressAndHold after the time, also if the finger has left (the handler has to say no);
# clicked only when it is let go inside.
HARNESS = r"""
const [src, cases] = process.argv.slice(1).map(a => JSON.parse(a))
for (const n of ["Craylist", "Preparelist", "History", "Files"]) globalThis["CollectionName" + n] = n
console.log(JSON.stringify(cases.map(c => {
    const calls = [], flashes = []
    const scController = {playlistBankRecallInProgress: !!c.running}
    const tags = {craylistController: {lastSelectedBankTag: 0}, preparelistController: {lastSelectedBankTag: 0}, historylistsController: {lastSelectedBankTag: 0}}
    const Planck = {librarianController: tags, getProperty: path => c.noProperty ? null : {translator: {trigger: () => calls.push(path.split("/").pop())}}}
    let wide = !!c.wide
    const PlanckGUI = {views: {browseViewController: {get showExtendedTrackList() { return wide }, set showExtendedTrackList(v) { wide = v; calls.push(v ? "wide" : "leave wide") }}}}
    const root = {scShiftHeld: false}
    const row = {scController, scView: "Craylist", scOpen: c.open || 0, scAsked: 0, scSaved: bank => flashes.push(bank)}
    row.scOpenBank = new Function("Planck", "return " + src.scOpenBank)(Planck)
    row.scRead = new Function("scBankRow", "return " + src.scRead)(row)
    row.scGesture = new Function("return " + src.scGesture)()
    row.scBankDo = new Function("scBankRow", "Planck", "PlanckGUI", "return " + src.scBankDo)(row, Planck, PlanckGUI)
    row.scBankMoved = new Function("scBankRow", "return " + src.scBankMoved)(row)
    const button = {bank: c.bank || 2, saved: !!c.saved, shift: false, held: false}
    const area = {containsMouse: true}
    const run = body => new Function("scBank", "scBankRow", "root", "containsMouse", body)(button, row, root, area.containsMouse)
    for (const step of c.steps) {
        if (step === "press") { root.scShiftHeld = !!c.shift; area.containsMouse = true; run(src.onPressed) }
        else if (step === "leave") area.containsMouse = false
        else if (step === "hold") run(src.onPressAndHold)
        else if (step === "let go of shift") root.scShiftHeld = false
        else if (step === "release") { if (area.containsMouse) run(src.onClicked) }
        else if (step === "bankChanged") { if (c.tag !== undefined) tags.craylistController.lastSelectedBankTag = c.tag; row.scBankMoved() }
    }
    return {calls, flashes, open: row.scOpen}
})))
"""

TAP, HOLD = ["press", "release"], ["press", "hold", "release"]
CASES = [  # name, case, what is pressed
    ("a tap opens what is saved", {"saved": True, "steps": TAP}, ["RecallB"]),
    ("a tap on an empty button asks stock, which says that it is unassigned", {"saved": False, "steps": TAP}, ["RecallB"]),
    ("holding an empty button saves", {"saved": False, "steps": HOLD}, ["StoreB"]),
    ("holding a full one saves over it", {"saved": True, "steps": HOLD}, ["StoreB"]),
    ("SHIFT and a tap on an empty one saves", {"saved": False, "shift": True, "steps": TAP}, ["StoreB"]),
    ("SHIFT and a tap on a full one clears it", {"saved": True, "shift": True, "steps": TAP}, ["RemoveB"]),
    ("SHIFT held long on an empty one saves once", {"saved": False, "shift": True, "steps": HOLD}, ["StoreB"]),
    ("SHIFT held long on a full one clears once", {"saved": True, "shift": True, "steps": HOLD}, ["RemoveB"]),
    ("SHIFT is what it was when the finger came down", {"saved": True, "shift": True, "steps": ["press", "let go of shift", "release"]}, ["RemoveB"]),
    ("a finger that slides off does nothing", {"saved": True, "steps": ["press", "leave", "release"]}, []),
    ("nor when it stays off past the hold time", {"saved": True, "steps": ["press", "leave", "hold", "release"]}, []),
    ("nor with SHIFT", {"saved": True, "shift": True, "steps": ["press", "leave", "hold", "release"]}, []),
    # The official flag can stay on for good (an empty Prepare list recalled from another drive), and the hardware buttons never ask it.
    ("a tap while a recall runs is passed on, as on the hardware button", {"saved": True, "running": True, "steps": TAP}, ["RecallB"]),
    ("so is a hold", {"saved": True, "running": True, "steps": HOLD}, ["StoreB"]),
    ("so is SHIFT", {"saved": True, "shift": True, "running": True, "steps": TAP}, ["RemoveB"]),
    ("a property that is not there is not triggered", {"saved": True, "noProperty": True, "steps": TAP}, []),
    ("each button has its own properties", {"bank": 1, "saved": True, "steps": TAP}, ["RecallA"]),
    ("and the third", {"bank": 3, "saved": False, "steps": HOLD}, ["StoreC"]),
    # Stock does not open a list of another drive while the list fills the screen (it opens that drive's Collection).
    ("a recall leaves the full-width list first", {"saved": True, "wide": True, "steps": TAP}, ["leave wide", "RecallB"]),
    ("not for the list that is on the screen", {"saved": True, "wide": True, "open": 2, "steps": TAP}, ["RecallB"]),
    ("not for an empty button", {"saved": False, "wide": True, "steps": TAP}, ["RecallB"]),
    ("not to save", {"saved": True, "wide": True, "steps": HOLD}, ["StoreB"]),
    ("not to clear", {"saved": True, "wide": True, "shift": True, "steps": TAP}, ["RemoveB"]),
]


class PlaylistButtonsTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.bp = pack_module("5.4.0")
        cls.qml = getattr(cls.bp, "PLAYLIST_BUTTONS", None)
        cls.main = cls.bp.SERVICES_MAIN

    def buttons(self) -> str:
        self.assertIsNotNone(self.qml, "the pack has no playlist buttons")
        return self.qml

    def source(self) -> dict:
        qml = self.buttons()
        out = {n: function(qml, n) for n in ("scOpenBank", "scRead", "scGesture", "scBankDo", "scBankMoved")}
        out["onPressed"] = block_after(qml, "onPressed:")[1:-1]
        out["onPressAndHold"] = handler(qml, "onPressAndHold")
        out["onClicked"] = handler(qml, "onClicked")
        return out

    def run_cases(self, cases):
        return node(HARNESS, self.source(), cases)

    @NODE
    def test_every_gesture_presses_what_it_should(self):
        for (name, _, want), got in zip(CASES, self.run_cases([c for _, c, _ in CASES])):
            with self.subTest(name):
                self.assertEqual(got["calls"], want)

    def test_the_hold_is_as_long_as_on_the_hardware_button(self):
        self.assertEqual(handler(self.buttons(), "pressAndHoldInterval"), "500")  # ComboActionOutput.holdTimer
        if (LAB / "5.4.0/qrc").is_dir():
            combo = (LAB / "5.4.0/qrc/airAssignments/InputAssignment/ComboActionOutput.qml").read_text(encoding="utf-8")
            self.assertIn("id: holdTimer\n        interval: 500\n", combo)

    @NODE
    def test_a_save_is_shown_when_the_software_has_done_it_and_only_then(self):
        saved, again, refused, recall, other = self.run_cases([
            {"saved": False, "tag": 2, "steps": HOLD + ["bankChanged"]},
            {"saved": True, "tag": 2, "steps": HOLD + ["bankChanged", "bankChanged"]},  # stock says it twice
            {"saved": False, "tag": 0, "steps": HOLD},  # refused: stock changes nothing and tells nobody that a bank changed
            {"saved": True, "tag": 2, "steps": TAP + ["bankChanged"]},
            {"saved": True, "shift": True, "tag": 0, "steps": TAP + ["bankChanged"]},
        ])
        self.assertEqual((saved["flashes"], saved["open"]), ([2], 2))
        self.assertEqual(again["flashes"], [2])
        self.assertEqual(refused["flashes"], [])
        self.assertEqual(recall["flashes"], [])
        self.assertEqual(other["flashes"], [])
        qml = self.buttons()
        for signal in ("onUnsupportedPlaylistStored", "onRejectedPlaylistBankAssignment"):
            self.assertIn(f"function {signal}() {{ scBankRow.scAsked = 0 }}", qml)

    @NODE
    def test_the_open_list_is_known_by_the_official_tag_of_the_view(self):
        script = """
const [fn, cases] = process.argv.slice(1).map(a => JSON.parse(a))
for (const n of ["Craylist", "Preparelist", "History", "Files"]) globalThis["CollectionName" + n] = n
const l = {craylistController: {lastSelectedBankTag: 1}, preparelistController: {lastSelectedBankTag: 3}, historylistsController: {}}
const open = new Function("Planck", "return " + fn)({librarianController: l})
console.log(JSON.stringify(cases.map(open)))
"""
        views = ["Craylist", "Preparelist", "History", "Files", "StreamingPlaylists", ""]
        self.assertEqual(node(script, function(self.buttons(), "scOpenBank"), views), [1, 3, 0, 0, 0, 0])

    def test_it_is_read_again_on_the_official_signals_and_never_polled(self):
        qml = self.buttons()
        for signal in ("onBankChanged", "onSelectedPathChanged", "onLastSelectedIndexChanged", "onTrackCollectionComplete",
                       "onCurrentDeviceChanged", "onDeviceRemoved", "onScViewChanged"):
            self.assertIn(signal, qml)
        for cost in ("Timer", "setInterval", "running: true", "XMLHttpRequest"):
            self.assertNotIn(cost, qml)
        self.assertNotIn("createProperty", qml)  # nothing of our own remembers a list

    @NODE
    def test_there_only_with_the_switch_on_a_model_without_the_buttons_and_with_a_controller(self):
        qml = self.buttons()
        active = handler(qml, "active")
        keys = re.search(r"readonly property bool scHasBankKeys: (.+)\n", self.main).group(1)
        script = """
const [active, keys, cases] = process.argv.slice(1).map(a => JSON.parse(a))
console.log(JSON.stringify(cases.map(([board, on, controller]) => {
    const root = {scPlaylistButtons: on, scHasBankKeys: new Function("scBoard", "return " + keys)(board)}
    return new Function("root", "Planck", "return !!(" + active + ")")(root, {librarianController: {playlistBankController: controller ? {} : null}})
})))
"""
        cases = [(b, True, True) for b in BOARDS + BANK_KEYS] + [("JC11", False, True), ("JC11", True, False)]
        got = node(script, active, keys, cases)
        self.assertEqual(got, [True] * len(BOARDS) + [False, False] + [False, False])
        self.assertIn("visible: active\n", qml)

    def test_the_states_can_be_told_apart(self):
        qml = self.buttons()
        self.assertIn("Elements.BankTag {", qml)  # stock's own letters
        self.assertIn("colour: scBank.open ? Style.active01Color : scBank.saved ? Style.icon02Color : Style.disabled01Color", qml)
        self.assertIn('Planck.getProperty("/Client/Librarian/PlaylistBank/Loaded" + "ABC"[index])', qml)
        self.assertIn("readonly property bool open: saved && scBankRow.scOpen === bank", qml)
        self.assertIn('objectName: "EngineX_PlaylistButtonOpen"', qml)  # a bar under the letter, not the colour alone
        self.assertIn("width: Math.floor((scBankLoader.width - 2) / 3)", qml)
        self.assertEqual(handler(qml, "Layout.preferredWidth"), "170")  # 56 each
        self.assertEqual(handler(qml, "Layout.minimumWidth"), "122")    # 40 each where the bar is full

    def test_the_setting_is_off_as_delivered_and_live(self):
        main = self.main
        self.assertIn("\tproperty bool scPlaylistButtons: false\n", main)
        self.assertIn('\t\t\telse if (key === "playlistButtons") scPlaylistButtons = on\n', main)  # the switch's own call
        self.assertIn("\t\t\tif (v.playlistButtons !== undefined) scPlaylistButtons = !!v.playlistButtons\n", main)  # stream-sync's answer
        self.assertIn("\t\troot.scPlaylistButtons = false\n", main[main.index("function scParseSettingsConf("):])

    @NODE
    def test_the_deck_reads_settings_conf_as_go_does(self):
        m = re.search(r'else if \(key === "playlist_buttons"\) root\.scPlaylistButtons = (.+)\n', self.main)
        self.assertIsNotNone(m)
        values = ["1", "true", "TRUE", "0", "false", "yes", "", " 1"]
        script = "const [e, v] = process.argv.slice(1).map(a => JSON.parse(a)); console.log(JSON.stringify(v.map(raw => new Function('val', 'return !!(' + e + ')')(raw.trim()))))"
        self.assertEqual(node(script, m.group(1), values), [v.strip() == "1" or v.strip().lower() == "true" for v in values])

    def test_the_switch_stands_with_the_library_settings_and_says_what_it_is(self):
        entry = self.bp.LIBRARY_ENTRIES
        self.assertIn('text: "Playlist Buttons (A B C)"\n\t\t\tvisible: !root.scHasBankKeys\n', entry)
        self.assertIn('onClicked: root.scCall("playlistButtons=" + (root.scPlaylistButtons ? 0 : 1))', entry)
        said = "Playlist Bank at the top of the library: tap opens, hold saves, SHIFT + tap clears"
        self.assertIn(f'text: "{said}"', entry)
        rows = self.bp.load_dict()
        for english in ("Playlist Buttons (A B C)", said):
            for lang in ("zh-Hans", "zh-Hant", "es"):
                self.assertNotIn(rows[english].get(lang), (None, "", english), f"{english} in {lang}")
                if "Playlist Bank" in english:
                    self.assertIn("Playlist Bank", rows[english][lang])  # the official name stays

    @STOCK
    def test_in_the_built_bar_of_the_library_and_nowhere_else(self):
        bp = pack_module("5.4.0")
        bp.ROOT = "Skins/Embedded/"
        rel = "Skins/Embedded/Views/StatusBar/LegacyStatusBar.qml"
        text = (LAB / "5.4.0/qrc" / rel).read_text(encoding="utf-8")
        for old, new in bp.edits(False)[rel]:
            text = bp.patch(text, old, new, rel)
        self.assertEqual(text.count('objectName: "EngineX_PlaylistButtons"'), 1)
        bar = block_after(text, "id: browserViewLeft\n")  # the landscape library; not portrait, hybrid or search
        self.assertIn('objectName: "EngineX_PlaylistButtons"', bar)
        order = [bar.index(s) for s in ("CollectionControl", "SearchControl {}", "EngineX_PlaylistButtons", "ListName {")]
        self.assertEqual(order, sorted(order))
        self.assertIn("ListName { clip: scBankLoader.active }", bar)  # a long name is cut with the buttons on, as stock without
        hybrid = block_after(text, "id: browserViewLeftHybridMode\n")
        self.assertNotIn("clip:", hybrid)                               # the list of a linked computer keeps stock's name
        self.assertEqual(text.count("ListName { clip:"), 1)


if __name__ == "__main__":
    unittest.main()
