#!/usr/bin/env python3
"""Buttons of a player that did nothing: in the linked (4-deck) layout, and after the other player restarted.

"Shift + Eject" ejects the active layer's track. The official module asks the unnamed deck group which deck that is; with Show Linked Player on,
Engine has no such group on a player (#49), and the press unloaded nothing: Engine was asked for /Engine/Deck/TryUnload. The pack's module
asks the player's own deck group. tools/az01-packer/restart-keys-probe.qml and tools/shadow-twin/check_restart_keys.py press it in the real
Engine.

The knob after a linked player restarts while its drive is browsed: the job reading that drive's list may never end, and the official focus page keeps
an empty track list among the knob's places while one "is updating". The Source screen opens by itself; closed with BACK, the knob went back into the
empty list and did nothing there. It belongs on the sidebar. All of it fails on the code before.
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
SPEC = importlib.util.spec_from_file_location("ui_mod_build_packs_restart_keys", ROOT / "tools/ui-mod/build_packs.py")
bp = importlib.util.module_from_spec(SPEC)
assert SPEC.loader is not None
SPEC.loader.exec_module(bp)
sys.path.insert(0, str(ROOT / "tools/az01-packer"))
import legacy_names as legacy  # noqa: E402

QRC = Path(os.environ.get("ENGINEX_QRC", str(Path(legacy.LAB) / "5.4.0/qrc")))
MEDIA = "ControlSurfaceModules/ControlSurfaceModules/Media.qml"


def eject_path(page: str, world: str) -> str:
    """What "Eject Active Layer Track" asks Engine for, by the page's own lines, run by node in a given world."""
    body = re.search(r"^    readonly property string activeLayerIndex: (.*?)(?=^\s*$|^    (?:readonly )?property )", page, re.S | re.M)
    target = re.search(r'"Eject Active Layer Track": (`[^`]*`)', page)
    assert body and target, "the module no longer has these lines"
    script = world + "\nconst activeLayerIndex = (%s)\nconsole.log(JSON.stringify(%s))" % (body.group(1).strip(), target.group(1))
    r = subprocess.run(["node", "-e", script], capture_output=True, text=True, timeout=30)
    if r.returncode:
        raise AssertionError(r.stderr)
    return json.loads(r.stdout)


# The unnamed group of a stock player has a deck; in the linked layout there is none. The player's own group, deckConfig, always has one.
STOCK = 'const pActiveLayer = {translator: {string: "2"}}; const deckConfig = {activeDeckIndex: "2"};'
LINKED = 'const pActiveLayer = {translator: null}; const deckConfig = {activeDeckIndex: "4"};'  # role 2+4, layer B
ALL_IN_ONE = 'const pActiveLayer = {translator: {string: "1"}};'  # its deck groups are inside a Repeater: no deckConfig here


@unittest.skipUnless((QRC / MEDIA).is_file() and shutil.which("node"), "requires the official 5.4.0 QML (build host) and node")
class EjectActiveLayerTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        import packs_once
        cls._tmp = tempfile.mkdtemp(prefix="restart-keys-")
        out = Path(cls._tmp) / "packs"
        packs_once.run([sys.executable, str(ROOT / "tools/ui-mod/build_packs.py"), "--qrc", str(QRC), "--out", str(out)], check=True, stdout=subprocess.DEVNULL)
        built = out / "en" / MEDIA
        cls.page = (built if built.is_file() else QRC / MEDIA).read_text(encoding="utf-8")  # a module the pack leaves alone runs as official

    @classmethod
    def tearDownClass(cls):
        shutil.rmtree(cls._tmp, ignore_errors=True)

    def test_a_linked_player_ejects_the_track_of_its_own_deck(self):
        self.assertEqual(eject_path(self.page, LINKED), "/Engine/Deck4/TryUnload")

    def test_a_player_without_the_linked_layout_is_as_before(self):
        self.assertEqual(eject_path(self.page, STOCK), "/Engine/Deck2/TryUnload")

    def test_an_all_in_one_is_as_before(self):
        self.assertEqual(eject_path(self.page, ALL_IN_ONE), "/Engine/Deck1/TryUnload")

    def test_the_official_module_still_asks_the_unnamed_group(self):  # when this fails, look again: ours may have to change or can go
        official = (QRC / MEDIA).read_text(encoding="utf-8")
        self.assertEqual(eject_path(official, LINKED), "/Engine/Deck/TryUnload")


FOCUS_AREA = "Skins/Embedded/StateNodes/EmbeddedFocusAreaStateProperty.qml"
FOCUS_MEMORY = "Skins/Common/StateNodes/Basic/BasicFocusAreaStateProperty.qml"
NAMES = ["Craylist", "Preparelist", "History", "Files", "Search", "StreamingPlaylists", "StreamingFiles", "StreamingSearch", "RemoteHostScreenPlaylists"]


def js_function(text: str, name: str) -> str:
    m = re.search(r"^([ \t]*)function " + name + r"\([^\n]*\{\n.*?^\1\}\n", text, re.S | re.M)
    assert m, name
    return m.group(0)


def knob_place(page: str, memory: str, collection: str, device: bool, updating: bool, songs: int, was: str = "Tracklist", refreshing: bool = False,
               role: str = "13", streaming: bool = False) -> dict:
    """Where the knob is once the library is open again, by the pages' own lines: the Source screen took it away (no places), BACK, BACK bring the
    library back with `was` as the place it had."""
    expr = re.search(r"readonly property bool trackListAvailable: (.*?)\n[ \t]*\n", page, re.S)
    assert expr, "the page no longer has this property"
    gone = re.search(r"readonly property bool scDriveGone: (.*?)(?=\n[ \t]*readonly property )", page, re.S)  # ours
    world = "".join("const CollectionName%s = %s;\n" % (n, json.dumps(n)) for n in NAMES)
    world += "".join("const FocusArea%s = %s;\n" % (n, json.dumps(n)) for n in ("CollectionNavigation", "Collections", "Tracklist", "SearchField", "Prepare"))
    world += """
const currentCollection = %s, hasDeviceSelected = %s, trackListEmpty = %s
const collectionController = {isUpdating: %s}
const Planck = {librarianController: {streamingInterfaceController: {isRefreshingTracklist: %s},
                                      streamingCollectionController: %s ? collectionController : {}}}
const root = {dialogOpen: false, scFourDeckRole: %s}, messageBoxView = {visible: false}, browseViewVisible = true, showSingleLibraryView = false, hybridModeHeaderIsSelectable = false
const Qt = {inputMethod: {visible: false}}, PlanckGUI = {activeFocusItem: null}
class TextInput {}
const scDriveGone = !!(%s)
const trackListAvailable = !!(%s)
let previousFocusArea = %s, chosen = null
const rememberPreviousFocusArea = false, currentFocusArea = ""
const translator = {entries: [], setQStringListWithIndex(list, index) { chosen = {areas: list, knob: list[index]} }}
""" % (json.dumps(collection), json.dumps(device), json.dumps(songs == 0), json.dumps(updating), json.dumps(refreshing), json.dumps(streaming), json.dumps(role),
       gone.group(1) if gone else "false", expr.group(1), json.dumps(was))
    script = world + js_function(page, "assembleBrowseViewFocusAreas") + js_function(memory, "setFocusAreas") + \
        "setFocusAreas(assembleBrowseViewFocusAreas())\nconsole.log(JSON.stringify(chosen))"
    r = subprocess.run(["node", "-e", script], capture_output=True, text=True, timeout=30)
    if r.returncode:
        raise AssertionError(r.stderr)
    return json.loads(r.stdout)


@unittest.skipUnless((QRC / FOCUS_AREA).is_file() and shutil.which("node"), "requires the official 5.4.0 QML (build host) and node")
class GoneDriveTest(unittest.TestCase):
    """The knob after the drive it was browsing has gone with its player."""

    @classmethod
    def setUpClass(cls):
        import packs_once
        cls._tmp = tempfile.mkdtemp(prefix="restart-keys-gone-")
        out = Path(cls._tmp) / "packs"
        packs_once.run([sys.executable, str(ROOT / "tools/ui-mod/build_packs.py"), "--qrc", str(QRC), "--out", str(out)], check=True, stdout=subprocess.DEVNULL)
        built = out / "en" / FOCUS_AREA
        cls.page = (built if built.is_file() else QRC / FOCUS_AREA).read_text(encoding="utf-8")
        cls.memory = (QRC / FOCUS_MEMORY).read_text(encoding="utf-8")

    @classmethod
    def tearDownClass(cls):
        shutil.rmtree(cls._tmp, ignore_errors=True)

    def place(self, **kw):
        return knob_place(self.page, self.memory, **kw)

    def test_the_knob_is_on_the_sidebar_when_the_drive_has_gone_and_its_list_still_says_updating(self):
        for name in ("Craylist", "History", "Files"):
            self.assertEqual(self.place(collection=name, device=False, updating=True, songs=0),
                             {"areas": ["CollectionNavigation"], "knob": "CollectionNavigation"}, name)
        self.assertEqual(self.place(collection="Preparelist", device=False, updating=True, songs=0, was="Prepare")["knob"], "CollectionNavigation")

    def test_a_drive_that_is_being_read_keeps_the_knob_in_its_list(self):
        self.assertEqual(self.place(collection="Craylist", device=True, updating=True, songs=0)["knob"], "Tracklist")

    def test_streaming_lists_the_search_and_a_list_with_songs_are_as_official(self):
        for name in ("StreamingPlaylists", "StreamingFiles", "StreamingSearch", "Search"):
            self.assertEqual(self.place(collection=name, device=False, updating=True, songs=0)["knob"], "Tracklist", name)
        self.assertEqual(self.place(collection="Preparelist", device=False, updating=True, songs=0, was="Prepare", streaming=True)["knob"], "Prepare")
        self.assertEqual(self.place(collection="Craylist", device=False, updating=False, songs=0, refreshing=True)["knob"], "Tracklist")
        self.assertEqual(self.place(collection="Craylist", device=False, updating=False, songs=2)["knob"], "Tracklist")

    def test_an_all_in_one_and_a_player_without_the_linked_layout_are_as_official(self):
        self.assertEqual(self.place(collection="Craylist", device=False, updating=True, songs=0, role="")["knob"], "Tracklist")

    def test_the_official_page_still_leaves_the_knob_in_the_empty_list(self):  # when this fails, look again: ours may be able to go
        official = (QRC / FOCUS_AREA).read_text(encoding="utf-8")
        self.assertEqual(knob_place(official, self.memory, collection="Craylist", device=False, updating=True, songs=0)["knob"], "Tracklist")


class ButtonFileTest(unittest.TestCase):
    def test_the_start_script_names_the_group_that_the_module_reads(self):
        # deckConfig's deck is right in the linked layout only because the player's copy of its button file names that group Left or Right.
        guard = (ROOT / "rootfs-overlay/etc/enginex/engine-ui-guard").read_text(encoding="utf-8")
        self.assertIn('print "        name: Config.device.isPlayer ? \\"\\" : " group', guard)


if __name__ == "__main__":
    unittest.main()
