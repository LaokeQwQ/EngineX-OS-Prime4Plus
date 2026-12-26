#!/usr/bin/env python3
"""#579: a list that is sorted at its top shows its new first songs and has the first one selected; further down it follows the selected song, as Engine does.

The handlers of the list are taken from the files build_packs.py writes and run in Node. Around them stands what Engine does after a sort: it moves the
selection to the row where the song is now, and asks the list to show it, at once or when a streamed list has come again.
list-top-driver.py does the same in the real Engine."""
import json
import re
import shutil
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

import packs_once
import test_ui_mod as ui

QRC = ui.LAB / "5.4.0/qrc"
VIEWS = "Skins/Embedded/Views/BrowseView/Components/"
LIBRARY = "Skins/UIKit/Compounds/Library/ContentListPane.qml"
binding, function = ui.PlayerBeatJumpPadModeTest.binding, ui.PlayerBeatJumpPadModeTest.function

SCRIPT = r"""
const assert = require('node:assert/strict'), Q = @Q@;
function fn(scopes, src) {
    let code = 'return (' + src.replace(/^function\s+\w+/, 'function') + ')';
    for (let i = 0; i < scopes.length; i++) code = 'with (s' + i + ') { ' + code + ' }';
    return new Function(...scopes.map((_, i) => 's' + i), code)(...scopes);
}
const none = 'function () {}', body = src => src ? 'function () ' + src : none;
let later = [];
const Qt = { callLater: (f, ...x) => { if (!later.some(l => l[0] === f)) later.push([f, x]) } };
const settle = () => { while (later.length) { const l = later; later = []; for (const [f, x] of l) f(...x) } };
const root = { scListLoads: false };
const streaming = { isRefreshingTracklist: false }, Planck = { librarianController: { streamingInterfaceController: streaming } };
const HEIGHT = 94, SHOWN = 6;
let order, moved = 0; // the songs in the order Engine has them now
const makeList = n => { order = Array.from({ length: n }, (_, i) => i) };
const reversed = l => l.slice().reverse();
@BODY@
console.log('ok');
"""

TRACKS = r"""
const row = { _v: 0, get unnormalized() { return this._v }, set unnormalized(v) { if (v !== this._v) { this._v = v; indexChanged() } } };
const view = { _row: 0, contentY: 0, rowHeight: 92, activeFocus: true, updateTranslator: true, browseScrollHasReachedEnd: false, checkScrollForFooter() { return false }, forceActiveFocus() {}, scrollPage() {},
    get rowCount() { return order.length }, get currentIndex() { return row.unnormalized },
    get currentRowIndex() { return this._row }, set currentRowIndex(v) { if (v !== this._row) { this._row = v; rowChanged() } },
    positionViewAtIndex(i) { const most = Math.max(0, order.length - SHOWN) * HEIGHT; this.contentY = Math.min(most, Math.max(0, i * HEIGHT < this.contentY ? i * HEIGHT : i * HEIGHT > this.contentY + (SHOWN - 1) * HEIGHT ? (i - SHOWN + 1) * HEIGHT : this.contentY)) } };
const collectionController = { isCollectionJobRunning: false };
const trackList = { visible: true, collectionController, activeFocus: true, updating: false, scStaysTop: false, scTopTurns: 0, scTopQuiet: 0, scHasKnob: false, focusArea: 'Tracklist', get currentFocusArea() { return focus.string }, pCurrentIndex: { translator: row }, previewController: { stopPreview() {} },
    trackListView: view, get rowCount() { return order.length }, get currentRowIndex() { return view.currentRowIndex }, forceActiveFocus() {} };
const focus = { _s: 'Tracklist', get string() { return this._s }, set string(v) { if (v !== this._s) { this._s = v; focusChanged() } } };
trackList.pFocusArea = { translator: focus };
const timer = { on: false, restart() { this.on = true } };
const ids = { trackList, stop() { timer.on = false }, trackListView: view, scTopEnds: timer, root, Qt, Planck };
Object.assign(trackList, { scTop: fn([trackList, ids], Q.top || none), scMoves: fn([trackList, ids], Q.moves || none), positionViewAtIndex: fn([trackList, ids], Q.position), positionViewAtCurrentIndex: fn([trackList, ids], Q.positionCurrent) });
const inView = [view, trackList, ids];
const rowChanged = fn(inView, body(Q.rowChanged)), indexChanged = fn(inView, Q.indexChanged), turned = fn(inView, Q.turned);
const sorts = fn([trackList, ids], Q.sorts || none), once = () => { if (timer.on) fn([trackList, ids], body(Q.tick))(); settle() }, focusChanged = fn([trackList, ids], body(Q.focus));
const tick = () => { for (let i = 0; i < 7; i++) once() }; // 0.7 s
const key = down => { turned(); view.currentRowIndex += down ? 1 : -1 }; // the browse knob: ControlFocus says so, then the row moves
const engineSorts = next => { const song = order[row.unnormalized]; order = next; row.unnormalized = order.indexOf(song); Qt.callLater(trackList.positionViewAtCurrentIndex) };
const sort = (next = reversed(order)) => { sorts(); engineSorts(next); settle() };
const at = () => [row.unnormalized, view.currentRowIndex, view.contentY / HEIGHT, order[row.unnormalized]];
"""


@unittest.skipUnless(shutil.which("node") and (QRC / VIEWS / "TrackList.qml").is_file(), "requires Node and the official 5.4.0 QML")
class ListTopTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        tmp = tempfile.mkdtemp(prefix="list-top-")
        cls.addClassCleanup(shutil.rmtree, tmp, True)
        packs_once.run([sys.executable, str(ui.BUILD_PACKS), "--qrc", str(QRC), "--out", tmp + "/packs"], check=True, stdout=subprocess.DEVNULL)
        cls.pack = Path(tmp) / "packs/en"

    def text(self, name):
        have = self.pack / name
        return (have if have.is_file() else QRC / name).read_text(encoding="utf-8")

    def run_js(self, parts, body):
        p = subprocess.run(["node", "-e", SCRIPT.replace("@Q@", json.dumps(parts)).replace("@BODY@", body)], capture_output=True, text=True, timeout=60)
        self.assertEqual(p.returncode, 0, p.stdout + p.stderr)
        self.assertIn("ok", p.stdout)

    @staticmethod
    def new(text):
        """What the list did not have before; nothing, on older code."""
        if "function onScListSorts() {" not in text:
            return {}
        return {"top": function(text, "scTop"), "moves": re.search(r"function scMoves\(\) .*?\}", text).group(0), "sorts": function(text, "onScListSorts"), "tick": binding(text[text.index("id: scTopEnds"):], "onTriggered")}

    def tracks(self, body):
        t = self.text(VIEWS + "TrackList.qml")
        moved = t[t.index("target: trackList.pCurrentIndex ? trackList.pCurrentIndex.translator : null"):]
        knob = t[t.index("target: trackListView.pBrowseEncoderClick.translator"):]
        self.run_js({**self.new(t), "position": function(t, "positionViewAtIndex"), "positionCurrent": function(t, "positionViewAtCurrentIndex"),
                     "focus": binding(t, "onCurrentFocusAreaChanged") if "onCurrentFocusAreaChanged" in t else "", "rowChanged": binding(t, "onCurrentRowIndexChanged"), "indexChanged": function(moved, "onStateChanged"), "turned": function(knob, "onStateChanged")}, TRACKS + body)

    def test_sorted_at_its_top_it_shows_the_new_first_songs(self):
        self.tracks(r"""
makeList(100);
sort(); assert.deepEqual(at(), [0, 0, 0, 99], 'turned round: song 100 stands first and is selected');
key(true); key(true); assert.deepEqual(at(), [2, 2, 0, 97], 'the knob goes on from there');
tick(); assert.equal(trackList.scStaysTop, false);
row.unnormalized = 0; view.contentY = 0;
sort(order.slice(50).concat(order.slice(0, 50))); assert.deepEqual(at().slice(0, 3), [0, 0, 0], 'by another column');
tick(); tick(); assert.equal(timer.on, false, 'nothing runs on');
engineSorts(reversed(order)); settle(); assert.notEqual(row.unnormalized, 0, 'what Engine does later by itself is its own affair');
""")

    def test_further_down_it_follows_the_selected_song(self):
        self.tracks(r"""
makeList(100);
row.unnormalized = 20; const song = order[20];
assert.ok(view.contentY > 0);
sort(); assert.deepEqual(at(), [79, 79, at()[2], song]); assert.ok(view.contentY <= 79 * HEIGHT && view.contentY > 70 * HEIGHT, 'and shows it');
tick(); assert.deepEqual(at()[0], 79);
// Scrolled down with a finger, the first song still selected: that one is followed too.
row.unnormalized = 0; view.contentY = 3 * HEIGHT; sort(); assert.equal(at()[0], 99);
""")

    def test_a_list_that_comes_again_stays_at_its_top(self):
        """A streamed playlist and one of a CDJ: Engine sorts what it has, then the list is asked for again and Engine puts the selection back once it is here."""
        self.tracks(r"""
makeList(60);
root.scListLoads = true; sort(); assert.deepEqual(at().slice(0, 3), [0, 0, 0]);
for (let i = 0; i < 5; i++) tick(); assert.equal(trackList.scStaysTop, true, 'the answer is on its way');
root.scListLoads = false; streaming.isRefreshingTracklist = true; const songs = order; order = []; tick(); tick(); assert.equal(trackList.scStaysTop, true);
order = songs; row.unnormalized = 41; Qt.callLater(trackList.positionViewAtCurrentIndex); settle(); assert.deepEqual(at().slice(0, 3), [0, 0, 0], 'the list is here');
streaming.isRefreshingTracklist = false; tick(); assert.equal(trackList.scStaysTop, false);
// Engine takes the knob away from the empty list, and leaves it at the playlists.
const comesAgain = () => { root.scListLoads = true; sort(); const songs = order; order = []; focus.string = 'Collections'; tick(); order = songs; root.scListLoads = false; };
comesAgain(); once(); assert.equal(focus.string, 'Tracklist', 'the knob is back with the songs'); assert.deepEqual(at().slice(0, 3), [0, 0, 0]); tick();
focus.string = 'Collections'; comesAgain(); tick(); assert.equal(focus.string, 'Collections', 'it was not here when the list was sorted');
focus.string = 'Tracklist'; root.scListLoads = true; sort(); focus.string = 'Collections'; root.scListLoads = false; tick(); assert.equal(focus.string, 'Collections', 'the DJ went to the playlists');
focus.string = 'Tracklist'; row.unnormalized = 30; comesAgain(); tick(); assert.equal(focus.string, 'Tracklist', 'further down the list too'); row.unnormalized = 0; view.contentY = 0;
// The DJ goes on while it loads: that counts.
root.scListLoads = true; sort(); key(true); key(true); key(true); tick(); settle(); assert.deepEqual(at().slice(0, 2), [3, 3]);
""")

    def test_engine_sorts_in_the_background(self):
        """Seen in the real Engine: the sort is a job, and the row moves when it is done, on a busy unit after more than a second."""
        self.tracks(r"""
makeList(60);
const starts = () => { sorts(); collectionController.isCollectionJobRunning = true; settle() };
const lands = () => { engineSorts(reversed(order)); collectionController.isCollectionJobRunning = false; settle() };
starts(); tick(); tick(); tick(); lands(); assert.deepEqual(at().slice(0, 3), [0, 0, 0], 'the sort took its time');
tick(); assert.equal(trackList.scStaysTop, false);
starts(); key(true); key(true); lands(); tick(); assert.deepEqual(at().slice(0, 3), [0, 0, 0], 'the knob before it was done: the rows were the old ones');
key(true); assert.deepEqual(at().slice(0, 2), [1, 1]);
starts(); collectionController.isCollectionJobRunning = true; tick(); tick(); tick(); assert.equal(trackList.scStaysTop, true);
key(true); settle(); assert.equal(trackList.scStaysTop, false, 'another job that takes long does not hold the knob'); collectionController.isCollectionJobRunning = false;
""")

    def test_each_sort_control_says_so_before_engine_sorts(self):
        def before(text, first, then):
            self.assertIn(first, text)
            self.assertLess(text.index(first), text.index(then))
        before(function(self.text(VIEWS + "SortMenu/SortMenu.qml"), "toggleDirection"), "root.scListSorts()", "collectionController.sortColumn(")
        clicked = binding(self.text(VIEWS + "SortMenu/SortMenuDialog.qml"), "onClicked")
        before(clicked, "if (!cell.active && !hybridMode && typeof root", "collectionController.sortColumn(")
        before(self.text("Skins/UIKit/Elements/StatusBar/SortOrderButton.qml"), "root.scListSorts()", "sortViewModel.toggleOrder()")
        before(self.text("Skins/UIKit/Compounds/Library/SearchScreen.qml"), "root.scListSorts()", "searchScreen.sortViewModel.toggleOrder()")
        before(self.text("Skins/UIKit/Elements/StatusBar/SortMenuDialog.qml"), "root.scListSorts()", "sortMenuDialog.sortViewModel.selectField(modelData.field)")
        self.assertIn("signal scListSorts()", self.text("Skins/Embedded/EmbeddedMain.qml"))
        # No other place of the screen sorts a list for the DJ.
        found = {p.relative_to(QRC).as_posix() for p in (QRC / "Skins").rglob("*.qml") if re.search(r"\.(toggleOrder|selectField)\(|sortColumn\((?!\"bpm\")", p.read_text(encoding="utf-8"))}
        self.assertEqual(found, {VIEWS + "SortMenu/SortMenu.qml", VIEWS + "SortMenu/SortMenuDialog.qml", "Skins/UIKit/Elements/StatusBar/SortOrderButton.qml",
                                 "Skins/UIKit/Compounds/Library/SearchScreen.qml", "Skins/UIKit/Elements/StatusBar/SortMenuDialog.qml"})

    def test_one_library_does_the_same(self):
        t = self.text(LIBRARY)
        asked = t[t.index("function onPositionViewAtCurrentIndexRequested"):]
        self.assertIn("contentListView.showCurrentRow", asked[:200])
        self.run_js({**self.new(t), "moved": binding(t[t.index("id: contentListView\n"):], "onCurrentIndexChanged"), "show": function(t, "showCurrentRow")}, r"""
const model = { _v: 0, get currentIndex() { return this._v }, set currentIndex(v) { if (v !== this._v) { this._v = v; changed() } } };
const ListView = { Contain: 1 }, verticalScrollBar = { flash() {} };
const view = { contentY: 0, originY: 0, paging: false, get count() { return order.length }, get currentIndex() { return model.currentIndex }, contentListViewModel: model,
    positionViewAtIndex(i) { this.contentY = Math.max(0, i - SHOWN + 1) * HEIGHT }, positionViewAtBeginning() { this.contentY = 0 } };
const contentListPane = { visible: true, scStaysTop: false, scTopTurns: 0, scTopQuiet: 0, rowHeight: 88, awaitingRows: false, contentListView: view, contentListViewModel: model };
const timer = { on: false, restart() { this.on = true } }, ids = { stop() {}, contentListPane, contentListView: view, scTopEnds: timer, root, Qt, Planck, ListView, verticalScrollBar };
contentListPane.scTop = fn([contentListPane, ids], Q.top || none); contentListPane.scMoves = fn([contentListPane, ids], Q.moves || none); model.isReady = true; model.isLoading = false;
const changed = fn([view, contentListPane, ids], body(Q.moved)), show = fn([view, contentListPane, ids], Q.show), sorts = fn([contentListPane, ids], Q.sorts || none);
const sort = () => { sorts(); const song = order[model.currentIndex]; order = reversed(order); model.currentIndex = order.indexOf(song); Qt.callLater(show); settle() };
makeList(50);
sort(); assert.deepEqual([model.currentIndex, view.contentY], [0, 0]);
for (let i = 0; i < 7; i++) fn([contentListPane, ids], body(Q.tick))(); assert.equal(contentListPane.scStaysTop, false);
model.currentIndex = 30; sort(); assert.equal(model.currentIndex, 19); assert.ok(view.contentY > 0);
""")


if __name__ == "__main__":
    unittest.main()
