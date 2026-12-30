#!/usr/bin/env python3
"""Stems from the Folder view works like from a playlist (#592).

A row of the Folder view is a row of Engine's temporary list (fsm.db): the number on the row is no library's. A PRIME 4+ on
5.4.0.5 r10 handed it to the Stems queue, which answered "Could not find track from stems identifier" and showed nothing.
The pack finds the song in the library of its drive by the file instead. Runs the pack's own swipe code and functions in node
against a stand-in Engine; fails on the code before, where the list's number goes to the queue.
"""

from __future__ import annotations

import importlib.util
import json
import re
import shutil
import subprocess
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
SPEC = importlib.util.spec_from_file_location("ui_mod_build_packs_folder_stems", ROOT / "tools/ui-mod/build_packs.py")
bp = importlib.util.module_from_spec(SPEC)
assert SPEC.loader is not None
SPEC.loader.exec_module(bp)

SWIPE = "Skins/Embedded/Views/BrowseView/Components/Components/Swipe{}Item.qml"
# What the flow of a tap uses; the names a build from before does not have are left out, so it runs and fails at the queue.
FUNCTIONS = (
    "scStemMark", "scStemFailSweep", "scStemHand", "scStemSend", "scStemQueued", "scStemSettle", "scStemFinished",
    "scStemPlace", "scStemState", "scReParse", "scReQueueMatches", "scStemOriginOf", "scStemAsk", "scStemAnswered",
    "scStemPending", "scStemTurn", "scStemTurnNext", "scStemSay", "scOfficialUri", "scStemDropped", "scStemSlot",
    "scStemByComputer", "scStemSrcTag", "scFileList", "scFileOfId", "scStemFile", "scStemRowId", "scStemFileSong", "scStemFileNo",
)


def edits() -> dict:
    old = bp.ROOT
    try:
        bp.ROOT = "Skins/Embedded/"
        return bp.edits(False)
    finally:
        bp.ROOT = old


def function(name: str) -> str:
    m = re.search(r"\n\tfunction " + name + r"\([^\n]*\}(?=\n)", bp.SERVICES_MAIN)  # on one line
    if m and m.group(0).count("{") == m.group(0).count("}"):
        return m.group(0)
    m = re.search(r"\n\tfunction " + name + r"\([^)]*\)\s*\{[\s\S]*?\n\t\}", bp.SERVICES_MAIN)
    return m.group(0) if m else ""


def importer() -> tuple[str, str]:
    """The bodies of scStemImport's render and onTriggered."""
    timer = bp.SERVICES_MAIN.split("\t\tid: scStemImport\n", 1)[1]
    render = re.search(r"function render\(([^)]*)\) \{\n([\s\S]*?)\n\t\t\}\n\t\tonTriggered: \{\n([\s\S]*?)\n\t\t\}\n\t\}", timer)
    return "function (%s) { with (scStemImport) {\n%s\n} }" % (render.group(1), render.group(2)), "function () { with (scStemImport) {\n%s\n} }" % render.group(3)


ENGINE = r"""
const assert = require('assert');
String.prototype.arg = function(n) { return this.replace('%1', n); };
console.warn = () => {};
const STRIDE = 281474976710656;
const FSM = '4cc9fed0-14a1-447b-aa29-86bd3d495e00', CARD = 'c7ed0ecb-1412-4b5a-b106-7b4214ea4b0c';
// The card's library sits in slot 16, the temporary list in slot 1. The two number their songs differently: list number 7 is
// one.m4a, which is number 1 in the library, whose number 7 is another song.
const folder = '/media/CARD/Contents/Matrix/';
const library = {1: folder + 'one.m4a', 7: folder + 'seven.wav', 8: folder + 'eight.aiff'};
const list = {7: folder + 'one.m4a', 8: folder + '#2 100% new \u00dc \u66f2.wav', 9: folder + 'broken.mp3'};
const uriOf = (file, uuid, tid) => 'file://' + encodeURI(file).replace(/#/g, '%23') + '?databaseUuid=' + uuid + '&trackId=' + tid + '%20' + uuid + '&uri=#';
function uris(id) {
    const n = Number(id), slot = Math.floor(n / STRIDE), tid = n % STRIDE;
    if (slot === 16 && library[tid]) return uriOf(library[tid], CARD, tid);
    if (slot === 1 && list[tid]) return uriOf(list[tid], FSM, tid);
    return '';
}
let rendered = [], reroutes = [], said = [], requests = [], imports = [], deferred = [], readOnly = false, stemmed = {}, damaged = {}, queued = {};
const Qt = {callLater: fn => { if (!deferred.includes(fn)) deferred.push(fn); }};
function settle() { while (deferred.length) deferred.shift()(); }
const controller = {getTrackUrisFromUniversalIds: ids => ids.map(uris).filter(Boolean).join('\n')};
const Planck = {
    librarianController: {
        collectionController: controller,
        currentCollectionController: {isCurrentCollectionFileSystem: true},
        stemsQueueManager: {startRenderTracks: id => scStemQueue.startRenderTracks(id)},
    },
    getProperty: () => ({translator: {set url(u) { imports.push(u); }}}),
};
// Engine's queue: it names every job "<library folder>/<number> <library uuid>". A number of the temporary list is named with
// the folder of that list, on the unit, and fails ("Could not find track from stems identifier").
const scStemQueue = {
    totalRenderStemsQueueCount: 0, renderStemsQueueCount: 0, renderProgress: 0,
    startRenderTracks(ids) {
        rendered.push(String(ids));
        const slot = Math.floor(Number(ids) / STRIDE), tid = Number(ids) % STRIDE;
        if (slot !== 16 || !library[tid]) return;
        // Engine refuses a song whose file it cannot read, and one that is queued already, alike: its counters stay.
        if (damaged[tid] || queued[tid]) { scStemHeard++; Qt.callLater(scStemSettle); return; }
        queued[tid] = true;
        this.totalRenderStemsQueueCount++; this.renderStemsQueueCount++;
        scStemHeard++;
        Qt.callLater(scStemSettle);
        Qt.callLater(() => scStemQueued('/media/CARD/Engine Library/' + tid + ' ' + CARD));
    },
};
function XMLHttpRequest() {
    const x = this;
    x.readyState = 0;
    x.open = (method, url) => { x.url = url; };
    x.send = () => requests.push(x);
}
// The service's answer for a file: its row in the library of its drive.
function service() {
    while (requests.length) {
        const x = requests.shift();
        const path = decodeURIComponent(x.url.split('?path=')[1]);
        const tid = Number(Object.keys(library).find(k => library[k] === path) || 0);
        x.readyState = 4; x.status = 200;
        x.responseText = JSON.stringify({trackId: tid, uuid: tid ? CARD : undefined, stems: !!stemmed[tid], readOnly: readOnly, drive: true});
        x.onreadystatechange();
    }
    settle();
}
let scStemRows = {}, scStemFailAt = {}, scStemAsked = {}, scStemClaim = null, scStemNext = [], scStemDone = 0, scStemSize = 0, scStemHeard = 0;
let scStemAsking = {}, scStemGen = 0, scStemTurns = [], scStemImportSeq = 0, scStemFileKeys = {}, scStemFileSeq = 0, scStemOrigin = {};
let scStemOfficialIds = {}, scStemSaidAt = {}, scStemSlots = {}, scStemMade = null, scStemSrc = {}, scStemSrcVer = 0, scStemJobs = [];
const scStemMax = 8, scStemAskMs = 120000;
const timer = {interval: 0, restart() {}, stop() {}, running: false};
const scStemRefused = timer, scStemFailed = timer, scStemSteady = timer, scStemExpiry = timer;
function scReNotice(text) { said.push(text); }
function scPausedText() { return 'paused'; }
Object.defineProperty(globalThis, 'scStemTotal', {get: () => scStemQueue.totalRenderStemsQueueCount});
Object.defineProperty(globalThis, 'scStemCount', {get: () => scStemQueue.renderStemsQueueCount});
// Stock's way for a row that has its Stems asks first; every other row gets `base` back.
function scReRoute(row, base) {
    if (base || !(row.stemState === 3 || row.modelData.stems === 3)) return base;
    reroutes.push(row);
    return true;
}
function scStemStream() { return false; }
function scStemOfficial() { return false; }
// The pack's root item: its names are the ones above.
const root = new Proxy({scPerfBlocksOptional: false, scScope: '', scTidalLoggedIn: false, scT: s => s}, {
    get: (own, name) => name in own ? own[name] : eval('typeof ' + String(name)) === 'undefined' ? undefined : eval(String(name)),
    set: (own, name, value) => {
        if (name in own || eval('typeof ' + String(name)) === 'undefined') own[name] = value;
        else eval(String(name) + ' = value');
        return true;
    },
});
const scStemImport = {
    url: '', path: '', tries: 0, answer: 0, looking: null, trackIds: null, rows: [], running: false,
    restart() { this.running = true; }, stop() { this.running = false; Qt.callLater(scStemTurnNext); },
};
const trackList = {isFileSystemList: true, collectionController: {isCurrentCollectionFileSystem: true}};
"""

SCRIPT_ROWS = r"""
const folderRow = (tid) => ({index: 0, isStreamingTrack: false, streamingProviderName: '', absolutePath: list[tid], stemState: 0,
    modelData: {trackId: STRIDE + tid, uri: '', stems: 0}});
const marks = () => Object.values(scStemRows);
function reset() {
    rendered = []; reroutes = []; said = []; requests = []; imports = []; readOnly = false; stemmed = {}; damaged = {}; queued = {}; scStemJobs = [];
    scStemRows = {}; scStemAsked = {}; scStemClaim = null; scStemNext = []; scStemTurns = []; scStemAsking = {}; scStemSaidAt = {};
    scStemImport.running = false; scStemQueue.totalRenderStemsQueueCount = 0; scStemQueue.renderStemsQueueCount = 0;
    delete library[2];
}
const state = (tid) => scStemState(list[tid]);
"""


@unittest.skipUnless(shutil.which("node"), "Node is required")
class FolderViewStems(unittest.TestCase):
    def run_node(self, side: str, script: str, actions: str):
        replacements = edits()[SWIPE.format(side)]
        body = next(new for _, new in replacements if "root.scStemStream(row.modelData.trackId)" in new)
        swipe = """
function swipe(row) {
    const scLabel = s => s, scStem = true, scStemLabel = 'Stems', scStemsRow = false, scDeck = 0;
    const %s = [], actionIndex = 0, actionCommitMessages = ['Stems'];
    let scStemBusy = false, textCommitValid;
%s
    settle();
}
""" % (actions, body)
        render, triggered = importer()
        source = "\n".join([
            ENGINE, "\n".join(function(name) for name in FUNCTIONS), "function scLineKeepUrl" + function("scLineKeepUrl").split("function scLineKeepUrl", 1)[1],
            "scStemImport.render = " + render + ";\nscStemImport.tick = " + triggered + ";", SCRIPT_ROWS, swipe, script])
        r = subprocess.run(["node", "-e", source], capture_output=True, text=True)
        self.assertEqual(r.returncode, 0, r.stderr[-3000:])

    def both(self, script: str):
        for side in ("Left", "Right"):
            with self.subTest(side=side):
                self.run_node(side, script, side.lower() + "Actions")

    def test_a_song_of_the_library_is_rendered_as_the_librarys_row_and_the_folder_row_shows_it(self):
        self.both(r"""
swipe(folderRow(7));
assert.strictEqual(state(7), 'wait');  // the row waits at once
service();
assert.deepStrictEqual(rendered, [String(16 * STRIDE + 1)]);  // the library's number 1, never the list's 7
assert.strictEqual(state(7), 'render');
assert.strictEqual(state(8), '');  // no other row of the folder
assert.deepStrictEqual(imports, []);  // no second row for the same file
assert.deepStrictEqual(said, []);
// A second tap on the same song starts nothing.
swipe(folderRow(7));
assert.strictEqual(requests.length, 0);
assert.strictEqual(rendered.length, 1);
// The marks are written to the journal: no file name in them.
assert.ok(!JSON.stringify(scStemRows).includes('media'));
""")

    def test_a_song_in_no_library_is_brought_in_first_without_a_deck(self):
        self.both(r"""
swipe(folderRow(8));
service();
assert.deepStrictEqual(rendered, []);
assert.strictEqual(imports.length, 1);
assert.strictEqual(imports[0], 'file://' + encodeURI(list[8]).replace(/#/g, '%23') + '#enginex-import-only=' + scStemImportSeq);
assert.strictEqual(state(8), 'wait');
library[2] = list[8];  // Engine has added it to the card's library
scStemImport.tick();
service();
assert.deepStrictEqual(rendered, [String(16 * STRIDE + 2)]);
assert.strictEqual(state(8), 'render');
""")

    def test_what_cannot_be_done_is_said_on_the_screen(self):
        self.both(r"""
// A file Engine does not take into the library.
swipe(folderRow(9));
service();
for (let i = 0; i < 41 && scStemImport.running; i++) { scStemImport.tick(); service(); }
assert.deepStrictEqual(rendered, []);
assert.deepStrictEqual(said, ['This file could not be added to the library, so no Stems can be made for it.']);
assert.deepStrictEqual(marks(), []);
// A read-only drive: no import and no render.
reset();
readOnly = true;
swipe(folderRow(8));
service();
assert.deepStrictEqual([imports, rendered, said], [[], [], ['This drive is read-only, so no Stems can be made for this song.']]);
assert.deepStrictEqual(marks(), []);
""")

    def test_a_song_engine_refuses_is_named_on_the_screen(self):
        self.both(r"""
// A damaged file is in the library once it was tried; Engine takes no job for it.
damaged[1] = true;
swipe(folderRow(7));
service();
assert.deepStrictEqual(said, ['Engine could not read this file, so no Stems can be made for it.']);
assert.deepStrictEqual(marks(), []);
// Queued from a playlist already: refused the same way, and it is not the file.
reset();
scStemQueue.startRenderTracks(String(16 * STRIDE + 1));
settle();
swipe(folderRow(7));
service();
assert.deepStrictEqual(said, ['This song is in the Stems queue already.']);
""")

    def test_a_song_that_has_its_stems_gets_the_playlists_question(self):
        self.both(r"""
stemmed[1] = true;
swipe(folderRow(7));
service();
assert.deepStrictEqual(rendered, []);
assert.deepStrictEqual(reroutes, [{stemState: 3, modelData: {stems: 3, trackId: String(16 * STRIDE + 1)}}]);
assert.deepStrictEqual(marks(), []);
""")

    def test_a_folder_row_dropped_on_the_stems_list_goes_the_same_way(self):
        self.both(r"""
assert.strictEqual(scStemDropped({uniqueID: STRIDE + 7}), true);  // taken: not handed to the queue with its own number
service();
assert.deepStrictEqual(rendered, [String(16 * STRIDE + 1)]);
""")

    def test_rows_of_a_playlist_and_marks_of_other_songs_stay_as_they_were(self):
        self.both(r"""
// A playlist row is its library's row: straight to the queue, no question to the service.
trackList.isFileSystemList = false;
trackList.collectionController.isCurrentCollectionFileSystem = false;
swipe({index: 0, isStreamingTrack: false, streamingProviderName: '', absolutePath: library[7], modelData: {trackId: 16 * STRIDE + 7, uri: '', stems: 0}});
assert.deepStrictEqual(rendered, [String(16 * STRIDE + 7)]);
assert.strictEqual(requests.length, 0);
// The library's number 7 has Stems made by a computer and a source word. The list's number 7 is another song: neither shows there.
scStemMade = {[CARD]: {'7': true}};
scStemSrc = {[CARD]: {'7': 'htdemucs'}}; scStemSrcVer = 1;
assert.strictEqual(scStemByComputer(16 * STRIDE + 7), true);
assert.strictEqual(scStemByComputer(STRIDE + 7), false);
assert.strictEqual(scStemSrcTag(16 * STRIDE + 7), 'htdemucs');
assert.strictEqual(scStemSrcTag(STRIDE + 7), '');
""")

    def test_a_streamed_song_kept_on_a_card_is_queued_as_the_cards_row(self):
        self.both(r"""
// The download of a streamed song lies on a card and was imported there, as its number 8 (stream-sync keeps downloads on an SD card when
// one is mounted): the queue takes Engine's id of that row, never the bare 8, which is a song of the unit's own library.
Object.assign(scStemImport, {rows: ['901', ''], path: library[8], tries: 40, answer: 0});
scStemImport.restart();
scStemImport.tick();
service();
assert.deepStrictEqual(rendered, [String(16 * STRIDE + 8)]);
assert.strictEqual(scStemRows['901'], 1);  // Engine's queue name of the card's library places the row
assert.deepStrictEqual(said, []);
""")

    def test_the_folder_rows_marks_go_by_the_file(self):
        row = "".join(new for _, new in edits()["Skins/Embedded/Views/BrowseView/Components/TrackList.qml"])
        self.assertIn("(root.scFileList && root.scFileList(trackList) ? root.scStemState(absolutePath) : root.scStemState(modelData.trackId))", row)


if __name__ == "__main__":
    unittest.main()
