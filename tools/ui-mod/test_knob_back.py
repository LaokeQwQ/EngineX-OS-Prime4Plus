#!/usr/bin/env python3
"""The browse knob and BACK work on every window.

The panel's knob, its press and BACK go to the first page of a list (StateNodes/ControlFocusNode.qml) that says it is on the screen. The official 5.3.0 and
5.4.0 have windows that this list does not know, and there all three did nothing until the window was closed with a finger, with VIEW or by a restart:
  - the Instant Double list of a player. Two quick presses of the knob on the deck view open it; with nothing to double it is an empty black page. Its rule is
    written (States/RemoteDeckState.qml), no list names it, and it knows nothing of a turn;
  - recording, lighting, Engine Connect, the streaming sign-in pages, the Engine profile, the sort menu and Sweep FX; and our own sign-in page.

First what the changes themselves say (every machine), then the pages that build_packs.py writes from the official ones (a machine with the lab).
tools/shadow-twin/check_instant_double_knob.py plays the list with the real panel messages in the real Engine. All of it fails on the code before.
"""

from __future__ import annotations

import importlib.util
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
SPEC = importlib.util.spec_from_file_location("ui_mod_build_packs_knob", ROOT / "tools/ui-mod/build_packs.py")
bp = importlib.util.module_from_spec(SPEC)
assert SPEC.loader is not None
SPEC.loader.exec_module(bp)
sys.path.insert(0, str(ROOT / "tools/az01-packer"))
import legacy_names as legacy  # noqa: E402

QRC = Path(os.environ.get("ENGINEX_QRC", str(Path(legacy.LAB) / "5.4.0/qrc")))
S = "Skins/Embedded/"
FOCUS, NODE = S + "StateNodes/ControlFocusNode.qml", S + "StateNodes/EmbeddedControlFocusNode.qml"
LIST = S + "Views/RemoteDeckPicker/RemoteDeckPicker.qml"


def edits(board="JC11S"):
    old = bp.ROOT
    try:
        bp.ROOT = S
        return bp.edits(False, board=board)
    finally:
        bp.ROOT = old


def node(script):
    r = subprocess.run(["node", "-e", script], capture_output=True, text=True, timeout=30)
    if r.returncode:
        raise AssertionError(r.stderr)
    return json.loads(r.stdout)


def js_function(text, name):
    m = re.search(r"^([ \t]*)function " + name + r"\([^\n]*\{\n.*?^\1\}\n", text, re.S | re.M)
    assert m, name
    return m.group(0)


@unittest.skipUnless(shutil.which("node"), "node runs the pages' JavaScript")
class CloseWindowTest(unittest.TestCase):
    """root.scCloseWindow: BACK on a window without a place in the list presses the X that the window shows."""

    WORLD = r"""
        const log = [];
        const item = (name, more, children) => Object.assign({objectName: name, visible: true, width: 220, children: children || []}, more || {});
        const cross = (name, does, more) => item(name, Object.assign({clicked() { log.push("X"); does && does() }}, more || {}));
        const root = {currentOverlay: null, closeDialogs() { log.push("closeDialogs") }};
        const open = (children, more) => root.currentOverlay = Object.assign(item("Overlay", {hide() { log.push("hide") }}, children), more || {});
        let scServerTyping = false, scServerDlgs = [], scLogin = "", scLoginOpen = "", scLoginReqGen = 4;
    """

    def run_js(self, body):
        return node(self.WORLD + js_function(bp.SERVICES_MAIN, "scCloseWindow") + body + "\nconsole.log(JSON.stringify(log));")

    def test_the_x_of_the_window_is_pressed_wherever_it_stands(self):
        self.assertEqual(self.run_js("""
            open([item("Header", {}, [item("Loader", {}, [cross("Dialog_CloseButton")])]), item("Content", {}, [item("List")])]);
            scCloseWindow();"""), ["X"])
        for name in ("RecordingView_CloseButton", "OverlayHeaderCloseButton"):  # the other two kinds of the official pages
            self.assertEqual(self.run_js("open([item('Page', {}, [cross(%s)])]); scCloseWindow();" % json.dumps(name)), ["X"], name)

    def test_the_x_may_do_more_than_close(self):
        # The Engine profile: the X gives the pairing up and brings the source before it back; on its Wi-Fi page it goes back to the page before.
        self.assertEqual(self.run_js("""
            open([cross("OverlayHeaderCloseButton", () => log.push("cancelPairing", "restorePreviouslySelectedSource"))]);
            scCloseWindow();"""), ["X", "cancelPairing", "restorePreviouslySelectedSource"])

    def test_an_x_that_does_not_show_is_none(self):
        # Lighting: its frame has an X of no size, the page draws its own inside. "Waiting for confirmation" has a CANCEL that hides the page.
        for hidden in ('{width: 0}', '{visible: false}'):
            self.assertEqual(self.run_js("open([cross('Dialog_CloseButton', null, %s)]); scCloseWindow();" % hidden), ["hide"], hidden)
        self.assertEqual(self.run_js("open([item('Header', {visible: false}, [cross('Dialog_CloseButton')])]); scCloseWindow();"), ["hide"])

    def test_menus_that_are_no_window_close_as_they_listen(self):
        self.assertEqual(self.run_js("scCloseWindow();"), ["closeDialogs"])

    def test_our_sign_in_closes_as_with_not_now(self):
        self.assertEqual(self.run_js("""
            open([cross("Dialog_CloseButton")]); scLogin = "netease"; scLoginOpen = "netease";
            scCloseWindow(); log.push(scLogin, scLoginOpen, scLoginReqGen);"""), ["", "", 5])

    def test_typing_an_address_is_not_given_up(self):
        for typing in ("scServerTyping = true", "scServerDlgs = [{}]"):
            self.assertEqual(self.run_js("open([cross('Dialog_CloseButton')]); scLogin = 'x'; %s; scCloseWindow(); log.push(scLogin);" % typing), ["x"])


@unittest.skipUnless(shutil.which("node"), "node runs the pages' JavaScript")
class PickMarkedTest(unittest.TestCase):
    """The knob's press on the Instant Double list takes the marked row, every time."""

    def test_the_marked_row_is_taken_and_no_other(self):
        text = "".join(new for _old, new in edits("JP07")[LIST])
        out = node("""
            let selectionIndex = 0, players = [];
            const taken = [], getPlayers = () => players;
            const row = (name, visible, globalIndex) => ({visible, globalIndex, triggerSelection() { taken.push(name) }});
            const player = (rows, count) => ({deckCount: count, getDeck: i => rows[i] || null});
            %s
            // this unit's two decks, a page without decks, the other unit's four: rows 0, 1 and 2 are on the screen
            players = [player([row("own 1", false, -1), row("own 2", true, 0)], 2), {}, player([row("A 1", true, 1), row("A 2", false, -1), row("A 3", true, 2)], undefined)];
            for (const n of [0, 1, 2, 2, 7, -1]) { selectionIndex = n; scPickMarked(); taken.push("|") }
            console.log(JSON.stringify(taken));
        """ % js_function(text, "scPickMarked"))
        self.assertEqual(out, ["own 2", "|", "A 1", "|", "A 3", "|", "A 3", "|", "|", "|"])


class PlacesTest(unittest.TestCase):
    """What the changes put into the list, and who hears the two buttons."""

    def test_the_players_list_has_its_place_with_turn_press_and_back(self):
        new = "".join(n for _o, n in edits()[FOCUS])
        state = re.search(r'State \{\n\s*name: "ScRemoteDeckPicker"\n(.*?)\n        \},\n', new, re.S)
        self.assertIsNotNone(state)
        self.assertIn('when: Planck.getProperty("/GUI/ShowRemoteDeckPicker").translator.state\n', state.group(1))
        self.assertIn("target: node.redirectedProperties\n", state.group(1))
        self.assertEqual(dict(re.findall(r'^ *(index|action|back|forward): "([^"]+)"$', state.group(1), re.M)), {
            "index": "/Client/Librarian/DevicesController/RemoteDeckPickerSelectionIndex",
            "action": "/Qml/ControlFocus/ScPickDeck", "back": "/Qml/CloseCurrentDialog", "forward": "/Qml/CloseCurrentDialog"})

    def test_any_other_window_has_back_but_not_while_a_recording_is_made_louder(self):
        new = "".join(n for _o, n in edits()[FOCUS])
        state = re.search(r'State \{\n\s*name: "ScAnyWindow"\n(.*?)\n        \}\n', new, re.S).group(1)
        self.assertIn("when: root.dialogOpen && !node.scRecordingLouder\n", state)
        self.assertEqual(re.findall(r'^ *(\w+): "([^"]+)"$', state, re.M), [("back", "/Qml/ControlFocus/ScCloseWindow"), ("forward", "/Qml/ControlFocus/ScCloseWindow")])
        self.assertIn("Planck.recordingViewController.state === RecordingViewStateController.Normalising", new)

    def test_both_presses_exist_and_are_heard(self):
        node_new = "".join(n for _o, n in edits()[NODE])
        for name in ("ScPickDeck", "ScCloseWindow"):
            self.assertEqual(node_new.count('name: "%s"\n' % name), 1, name)
        self.assertRegex(node_new, r'prop: Planck\.getProperty\("/Qml/ControlFocus/ScCloseWindow"\)\s+onChanged: root\.scCloseWindow\(\)')
        self.assertNotIn(LIST, edits("JC11S"))
        self.assertRegex("".join(n for _o, n in edits("JP07")[LIST]),
                         r'prop: Planck\.getProperty\("/Qml/ControlFocus/ScPickDeck"\)\s+enabled: selectionDialog\.shown\s+onChanged: selection\.scPickMarked\(\)')


@unittest.skipUnless((QRC / FOCUS).is_file(), "requires the official 5.4.0 QML (build host)")
class BuiltPagesTest(unittest.TestCase):
    """The pages as they go onto a unit."""

    @classmethod
    def setUpClass(cls):
        import packs_once
        cls._tmp = tempfile.mkdtemp(prefix="knob-back-")
        out = Path(cls._tmp) / "packs"
        packs_once.run([sys.executable, str(ROOT / "tools/ui-mod/build_packs.py"), "--qrc", str(QRC), "--out", str(out)], check=True, stdout=subprocess.DEVNULL)
        cls.pages = {rel: (out / "en" / rel).read_text(encoding="utf-8") for rel in (FOCUS, NODE)}
        # The console pack intentionally leaves the player-only picker at stock.
        # Apply the real player edit list to the same official QRC for the knob test.
        text = (QRC / LIST).read_text(encoding="utf-8")
        for old, new in edits("JP07")[LIST]:
            text = bp.patch(text, old, new, LIST)
        cls.pages[LIST] = text
        cls.main = (out / "en" / S / "EmbeddedMain.qml").read_text(encoding="utf-8")

    @classmethod
    def tearDownClass(cls):
        shutil.rmtree(cls._tmp, ignore_errors=True)

    @staticmethod
    def order(text):
        """The entries of the list from top to bottom, by name."""
        body = text[text.index("    states: ["):]
        return [m.group(2) or m.group(1) for m in re.finditer(r'^        (\w+) \{\n(?:\s*name: "(\w+)")?', body, re.M)]

    def test_the_list_keeps_the_official_order_and_has_two_more(self):
        official, ours = self.order((QRC / FOCUS).read_text(encoding="utf-8")), self.order(self.pages[FOCUS])
        self.assertEqual([n for n in ours if n not in ("ScRemoteDeckPicker", "ScAnyWindow")], official)
        self.assertEqual(ours.index("ScRemoteDeckPicker"), ours.index("DeckPickerState") + 1)
        self.assertEqual(ours[-1], "ScAnyWindow")  # the first that is on the screen wins: this one only when no other is
        self.assertLess(ours.index("MessageBoxViewState"), ours.index("ScRemoteDeckPicker"))

    def test_the_official_list_still_forgets_it(self):  # when this fails, the official software has repaired it: ours can go (docs/OFFICIAL-BUGS.md)
        self.assertNotIn("RemoteDeckState", self.order((QRC / FOCUS).read_text(encoding="utf-8")))

    def test_every_official_x_is_found_by_its_name(self):
        # scCloseWindow looks for "...CloseButton". A new window with an X of another name would only be hidden.
        named = set()
        for rel in ("Items/OverlayWithHeader.qml", "Items/Base/OverlayHeader.qml", "Views/RecordingView/RecordingView.qml"):
            text = (QRC / S / rel).read_text(encoding="utf-8")
            found = re.findall(r'DialogCloseButton \{\n(?:\s*id: \w+\n)?\s*objectName: "(\w+)"', text)
            self.assertTrue(found, rel)
            named.update(found)
        self.assertEqual(named, {"Dialog_CloseButton", "OverlayHeaderCloseButton", "RecordingView_CloseButton"})

    def test_back_reaches_the_window(self):
        self.assertIn("function scCloseWindow() {", self.main)
        self.assertIn('name: "ScCloseWindow"', self.pages[NODE])
        self.assertIn("function scPickMarked() {", self.pages[LIST])


if __name__ == "__main__":
    unittest.main()
