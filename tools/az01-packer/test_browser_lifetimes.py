"""The browser screens never use something of Engine's after Engine let go of it (restarts when a drive was changed or pulled).

Each test plays the moment itself: what the screen keeps, what Engine does meanwhile, what the screen does then. The stand-ins throw
where the real Engine reads freed memory or dies."""
import importlib.util
import re
import shutil
import subprocess
import sys
import unittest
from pathlib import Path

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
from legacy_names import LAB  # noqa: E402

spec = importlib.util.spec_from_file_location("build_packs_lifetimes", HERE.parent / "ui-mod/build_packs.py")
bp = importlib.util.module_from_spec(spec)
spec.loader.exec_module(bp)

QRC = Path(LAB) / "5.4.0/qrc"
VIEWS = bp.ROOT + "Views/"
# The lines of stock's files the patches go into, and what stock does there, for a host without the firmware lab.
STOCK = {
    bp.ROOT + "Items/MessageBoxes/RekordBoxImportDialog.qml": """Item {
    Connections {
        function onRequestChanged(devicePath) {
            let wasRekordBoxDatabaseImportedBefore = false
        }
    }
}
""",
    VIEWS + "BrowseView/Components/Craylist.qml": """BreadcrumbView {
    onSwipedLeft: index => {
        controller.removeList(index)
    }
    Connections {
        function onRowsAboutToBeRemoved(parent, first, last) {
        }
    }
    onDropped: info => {
        if (info.matchingKeys.includes(TouchDragReorderLists)) {
            controller.moveList(controller.getListPath(info.payload), controller.getListPath(info.targetIndex))
        }
        else {
            controller.addTracksToList(info.targetIndex, Object.values(info.payload).map(track => track.uniqueID))
        }
    }
}
""",
    # This one does not listen to its rows.
    VIEWS + "BrowseView/Components/Historylist.qml": """BreadcrumbView {
    onSwipedLeft: index => {
        controller.removeList(index)
    }
    onSongEditModeChanged: {
    }
}
""",
}


def patched(rel):
    whole = (QRC / rel).is_file()
    text = (QRC / rel).read_text() if whole else STOCK[rel]
    for old, new in bp.edits(False).get(rel, []):
        if whole or old.strip() in STOCK[rel].replace("    ", "\t"):
            text = bp.patch(text, old, new, rel)
    return text


def block(text, marker):
    """The braces after marker, with them."""
    start = text.index("{", text.index(marker))
    depth = 0
    for at in range(start, len(text)):
        depth += {"{": 1, "}": -1}.get(text[at], 0)
        if depth == 0:
            return text[start:at + 1]
    raise ValueError(marker)


@unittest.skipUnless(shutil.which("node"), "Node is required to run the screens' JavaScript")
class BrowserLifetimesTest(unittest.TestCase):
    def node(self, script):
        r = subprocess.run(["node", "-e", script], capture_output=True, text=True)
        self.assertEqual(r.returncode, 0, r.stderr)

    def test_a_rekordbox_stick_is_answered_after_engine_took_it_in(self):
        """Engine asks "import?" while it takes the stick in, often before the stick's playlists are there. Two sticks at once: both."""
        text = patched(bp.ROOT + "Items/MessageBoxes/RekordBoxImportDialog.qml")
        body = block(text, "function onRequestChanged(devicePath)")
        self.node("""
const assert = require('node:assert/strict');
let inside = false, later = [], did = [];
const call = what => { if (inside) throw new Error(what + ' from inside the signal'); did.push(what) };
// Qt.callLater: a function that already waits is not queued again.
const Qt = {callLater: f => { if (later.indexOf(f) < 0) later.push(f) }};
const Prompt = {}, PlanckGUI = {views: {prompts: {post: () => { throw new Error('the import prompt') }}}};
const Planck = {librarianController: {allowDeviceForNfs: p => call('allow ' + p), devicesController: {triggerDeviceAutoSelection: () => call('select')}}};
function onRequestChanged(devicePath) BODY
for (const p of ['/media/RB 1', '/media/RB 2']) { inside = true; onRequestChanged(p); inside = false }
assert.deepEqual(did, []);
for (const f of later.splice(0)) f();
assert.deepEqual(did, ['allow /media/RB 1', 'select', 'allow /media/RB 2', 'select']);
""".replace("BODY", body))
        self.assertEqual((HERE.parent / "ui-mod/build_packs.py").read_text().count("triggerDeviceAutoSelection()"), 1, "one answer for every pack")

    def test_no_list_is_removed_when_its_drive_went(self):
        """"Yes" to "Remove Playlist?", and the drive goes while "Removed" still slides over the row: Engine dies on a list that is none."""
        for name in ("Craylist", "Historylist"):
            with self.subTest(list=name):
                body = block(patched(VIEWS + "BrowseView/Components/" + name + ".qml"), "onSwipedLeft: index =>")
                self.node("""
const assert = require('node:assert/strict');
const did = [];
const controller = {removeList: i => { if (!i || !i.valid) throw new Error('removeList without a list'); did.push(i.row) }};
const removed = index => BODY;
for (const index of [{valid: false, row: -1}, null, undefined, {valid: true, row: 3}]) removed(index);
assert.deepEqual(did, [3]);
""".replace("BODY", body))

    def test_a_dragged_playlist_is_let_go_when_its_drive_goes(self):
        """The drag handle has a copy of the row. Its drive goes, the finger lifts: Engine dies on the copy, which still calls itself valid."""
        text = patched(VIEWS + "BrowseView/Components/Craylist.qml")
        name = "function scLetGoOfDragged(parent, first, last)"
        let_go = block(text, name) if name in text else "{}"
        gone, dropped = block(text, "function onRowsAboutToBeRemoved(parent, first, last)"), block(text, "onDropped: info =>")
        self.node("""
const assert = require('node:assert/strict');
const none = {valid: false, row: -1}; none.parent = none;
const row = (n, parent) => ({valid: true, row: n, parent});
const usbA = row(0, none), usbB = row(1, none), folder = row(2, usbA), list = row(4, folder), other = row(4, row(2, usbB));
const model = {index: () => none}, currentTracklistModelIndex = none, songEditMode = true, editMode = true;
let ignoreEditModeForNextSelect = false, dead = null;
const TouchDragTracksToList = 1, TouchDragReorderLists = 2, TouchDragListToList = 3, TouchDragListToStemsList = 4, TouchDragTracksToStemsList = 5;
const AIRTouchEnums = {Above: 1}, InsertListOptions = {Before: 1};
const used = [], controller = {getListPath: i => { if (dead && i === dead) throw new Error('a row of a drive that went'); used.push(i); return 'path' },
    moveList: () => {}, addTracksToList: (i, tracks) => used.push(tracks.join())};
const handle = {objectName: 'DragHandle', isDragged: true, payload: null}, children = [{objectName: 'Craylist_Footer'}, handle];
function scLetGoOfDragged(parent, first, last) LETGO
function onRowsAboutToBeRemoved(parent, first, last) GONE
const drop = info => DROPPED;
const lift = () => drop({matchingKeys: [TouchDragReorderLists], payload: handle.payload, targetIndex: usbB, dropType: 1});
// The drive, the folder or the playlist itself goes: nothing is left in the hand.
for (const [parent, n] of [[none, 0], [usbA, 2], [folder, 4]]) {
    handle.payload = list; dead = null;
    onRowsAboutToBeRemoved(parent, n, n); dead = list;
    assert.equal(handle.payload.valid, false); lift();
}
assert.equal(used.length, 0);
// Something else goes: the other drive, a neighbour, the same place in another folder. The drag goes on.
dead = null; handle.payload = list;
for (const [parent, a, b] of [[none, 1, 1], [folder, 5, 9], [folder, 0, 3], [other.parent, 4, 4], [usbA, 3, 9]]) onRowsAboutToBeRemoved(parent, a, b);
assert.equal(handle.payload, list); lift(); assert.deepEqual(used, [list, usbB]);
// No finger down: the last payload is not looked at, it can be an old one. Dragged tracks are no row and arrive as before.
handle.isDragged = false; handle.payload = {get valid() { throw new Error('an old payload') }};
onRowsAboutToBeRemoved(none, 0, 0);
drop({matchingKeys: [TouchDragTracksToList], payload: {7: {uniqueID: 7}}, targetIndex: usbB});
assert.equal(used.pop(), '7');
""".replace("LETGO", let_go).replace("GONE", gone).replace("DROPPED", dropped))

    def test_a_dragged_history_list_is_let_go_when_its_drive_goes(self):
        """The same handle in the History view, whose stock file does not listen to its rows at all."""
        text = patched(VIEWS + "BrowseView/Components/Historylist.qml")
        name, listens = "function scLetGoOfDragged(parent, first, last)", "function onRowsAboutToBeRemoved(parent, first, last)"
        self.node("""
const assert = require('node:assert/strict');
const none = {valid: false, row: -1}; none.parent = none;
const row = (n, parent) => ({valid: true, row: n, parent});
const usbA = row(0, none), usbB = row(1, none), evening = row(3, usbA);
const model = {index: () => none}, handle = {objectName: 'DragHandle', isDragged: true, payload: evening}, children = [{}, handle];
let dead = null;
const deepSelect = i => { for (; i && i.valid; i = i.parent) if (i === dead) throw new Error('a row of a drive that went') }; // what lifting the finger does
function scLetGoOfDragged(parent, first, last) LETGO
function onRowsAboutToBeRemoved(parent, first, last) GONE
onRowsAboutToBeRemoved(none, 1, 1); assert.equal(handle.payload, evening);      // the other drive
onRowsAboutToBeRemoved(usbA, 0, 2); assert.equal(handle.payload, evening);      // other evenings
onRowsAboutToBeRemoved(none, 0, 0); dead = usbA; deepSelect(handle.payload);
assert.equal(handle.payload.valid, false);
""".replace("LETGO", block(text, name) if name in text else "{}").replace("GONE", block(text, listens) if listens in text else "{}"))

    def test_the_search_menu_outlives_its_search_page(self):
        """The page goes with the drive or the browser, its menu of search fields stays open: a tap there finds no page."""
        new = "\n".join(new for _old, new in bp.edits(False)[VIEWS + "BrowseView/Components/Search.qml"])
        body = block(new, "dialog.searchConstraintChanged.connect(function ()")
        self.node("""
const assert = require('node:assert/strict');
const dialog = {searchConstraint: {song: true}};
let search = {scSyncingSearchFields: false}, searchConstraints = {}, saved = [];
const root = {scSaveSearchFields: f => saved.push(f)};
const changed = () => BODY;
changed();
assert.deepEqual(saved, [['song']]);
search = null;  // what the id is once the page is gone
changed();
assert.equal(saved.length, 1);
""".replace("BODY", body))

    def test_my_playlists_of_a_drive_is_not_opened_for_a_service(self):
        """A service was tapped and the pack looks for its "My Playlists" for up to 2.4 s. The DJ goes to a USB drive that has such a list too."""
        main = bp.SERVICES_MAIN
        tick = block(main[main.index("id: scEnterTimer"):], "onTriggered:").replace("@TIDAL_PAIRING@", "")
        name = "function scStreamingChosen()"
        chosen = name + (block(main, name) if name in main else "{}")
        self.node("""
const assert = require('node:assert/strict');
let category = 'Planck', opened = [], looked = 0, running = false, selected = 0;
const row = where => ({objectName: 'Browser_Collection_StackView_ViewDelegate', visible: true, modelData: {display: 'My Playlists'}, push() { opened.push(where) }});
const list = (name, child) => ({get objectName() { looked++; return name }, children: child ? [child] : []});
const localRow = row('USB'), serviceRow = row('service');
const local = list('Browser_Craylists', localRow), service = list('Browser_Streaming_Playlists', serviceRow);
const uiContainer = list('uiContainer', null); uiContainer.children = [local, service];
const show = () => { localRow.visible = category === 'Planck'; serviceRow.visible = category === 'Streaming' };
const Planck = {getProperty: p => ({translator: {string: category}}), librarianController: {streamingInterfaceController: {selectedProviderName: 'TIDAL'}}};
var scEnterTries, scEnterSeen, scSelectPending = false, scStreamingLists = service;
const scSelectTidal = () => { selected++; return true };
function scFindMyPlaylists(item) FIND
CHOSEN
function stop() { running = false }
function tick() TICK
const tap = from => { category = from; scEnterTries = 8; scEnterSeen = false; running = true; opened = []; looked = 0; show() };
const run = (n, turn) => { for (let i = 0; i < n && running; i++) { if (turn) turn(i); show(); tick() } };
// Engine shows the service a moment later: its list is opened, once, and nothing else is looked through.
tap('Planck'); run(9, i => { if (i === 2) category = 'Streaming' });
assert.deepEqual(opened, ['service']); assert.equal(running, false); assert.equal(looked, 1);
// The DJ is on the drive again before the service's list was there: nothing is opened, the search ends at once.
tap('Planck'); serviceRow.enabled = false; run(3, i => { category = i === 1 ? 'Streaming' : 'Planck' });
assert.deepEqual(opened, []); assert.equal(running, false);
// The service never comes up: the drive's list stays closed, and the search still ends by itself.
tap('Planck'); run(20);
assert.deepEqual(opened, []); assert.equal(running, false); assert.equal(looked, 0);
// A choice that was still waiting is not made any more after the DJ has left.
tap('Streaming'); serviceRow.enabled = false; run(1); selected = 0; scSelectPending = true; category = 'Planck'; run(5);
assert.equal(selected, 0); assert.equal(scSelectPending, false);
// No service's list is there (yet).
scStreamingLists = null; tap('Streaming'); run(20);
assert.deepEqual(opened, []); assert.equal(running, false);
""".replace("FIND", block(main, "function scFindMyPlaylists(item)")).replace("CHOSEN", chosen).replace("TICK", tick))
        signs_in = "\n".join(new for _old, new in bp.edits(False).get(VIEWS + "Streaming/StreamingPlaylists.qml", []))
        self.assertIn("root.scStreamingLists = scLists", signs_in)
        self.assertEqual(main.count("scEnterTries = 8"), main.count("scEnterSeen = false\n"))


if __name__ == "__main__":
    unittest.main()
