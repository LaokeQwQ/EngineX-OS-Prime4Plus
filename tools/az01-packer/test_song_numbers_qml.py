"""The ticked songs of a list are the songs the DJ ticked, at every library number (tools/ui-mod/build_packs.py).

Engine's number of a song in a list is library number x 2^48 + the song's own number; a page's script holds it as a double. A drive is library 16
at its first insertion and 4 higher at each further one, so from the fifth insertion on a row reads as a neighbouring song's number: the ticked
song's neighbour went into the playlist. The stand-in Engine here rounds as Engine does (Number() of the exact digits) and answers its selection
with the exact text. The pages' own code, patched as the pack patches it, runs in node."""
import importlib.util
import os
import re
import shutil
import subprocess
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
BUILD_PACKS = Path(os.environ.get("SONGNUMBERS_BUILD_PACKS", ROOT / "tools/ui-mod/build_packs.py"))  # for a run on the code before
spec = importlib.util.spec_from_file_location("build_packs_song_numbers", BUILD_PACKS)
bp = importlib.util.module_from_spec(spec)
spec.loader.exec_module(bp)

COMPONENTS = bp.ROOT + "Views/BrowseView/Components/"

# Only what the patches go into, and what the official page does there.
SELECT = """Item {
    property bool visualUpdateOnly: false

    onCheckedChanged: {
        if (visualUpdateOnly) {
            return
        }
        if (!dragHandle.payload) {
            dragHandle.payload = {}
        }
        const trackId = String(row.modelData.trackId)
        if (trackId === "" || trackId === "undefined" || trackId === "null") {
            return
        }
        if (checked) {
            dragHandle.payload[trackId] = {
                index: index,
                uniqueID: row.modelData.trackId,
            }
        } else {
            delete dragHandle.payload[trackId]
        }
        trackList.updateSelected()
    }
}
"""
TRACKLIST = """Item {
                function syncSongEditSelectionFromPayload() {
                    const payloadKey = String(row.modelData.trackId)
                    const isSelected = dragHandle.payloadContains(row.modelData.trackId)
                    if (isSelected && index >= 0 && dragHandle.payload && dragHandle.payload[payloadKey]) {
                        dragHandle.payload[payloadKey].index = index
                    }
                    if (songEditCheck.checked !== isSelected) {
                        songEditCheck.visualUpdateOnly = true
                        songEditCheck.setChecked(isSelected)
                        songEditCheck.visualUpdateOnly = false
                    }
                }
        function payloadContains(trackId) {
            if (!payload) {
                return false
            }
            return payload[String(trackId)] !== undefined
        }
}
"""


def block(text: str, head: str) -> str:
    """From `head` to the brace that closes its first one."""
    start = text.index(head)
    depth = 0
    for at in range(text.index("{", start), len(text)):
        depth += {"{": 1, "}": -1}.get(text[at], 0)
        if not depth:
            return text[start:at + 1]
    raise AssertionError(head)


def pages() -> dict:
    """The JavaScript of the two pages, patched as the pack patches them."""
    changes = bp.edits(False)
    select, track_list = SELECT, TRACKLIST
    for old, new in changes.get(COMPONENTS + "Components/Select.qml", []):
        select = bp.patch(select, old, new, "Select.qml")
    for old, new in changes[COMPONENTS + "TrackList.qml"]:
        if "payloadKey" in old or "function payloadContains" in old:
            track_list = bp.patch(track_list, old, new, "TrackList.qml")
    helper = re.search(r"\n\tfunction scExactId\([\s\S]*?\n\t\}", bp.SERVICES_MAIN)  # not there on the code before
    keep = re.search(r"\n\tfunction scExactKeep\([\s\S]*?\n\t\}", bp.SERVICES_MAIN)
    return {
        "HELPER": "const scExactUris = {}, scExactKeys = [];" + keep.group(0) + helper.group(0) if helper and keep else "",
        "UNTICK": block(select, "function scUntick") if "function scUntick" in select else "undefined",
        "CHANGED": block(select, "onCheckedChanged:").partition(":")[2],
        "SYNC": block(track_list, "function syncSongEditSelectionFromPayload"),
        "KEY": block(track_list, "function payloadKey(") if "function payloadKey(" in track_list else "",
        "CONTAINS": block(track_list, "function payloadContains"),
    }


ENGINE = r"""
const assert = require('node:assert/strict');
const STRIDE = 1n << 48n;
const exact = (library, song) => String(BigInt(library) * STRIDE + BigInt(song));
let asked = 0, later = [], broken = '';
const Qt = { callLater: f => later.push(f) };
const settle = () => { const run = later; later = []; run.forEach(f => f()) };
HELPER
const root = typeof scExactId === 'function' ? { scExactId } : {};

// Engine: a list's rows hold exact numbers; a page reads them as doubles, the selection answers with the digits.
function controller(songs) {
    let selected = [];
    const at = row => ({ row, valid: row >= 0 && row < songs.length });
    const selection = {
        get selectedIndexes() { return selected.slice() },
        select(index, how) {
            if (broken === 'nothing') return;
            if (how & 1) selected = [];
            if (how & 2 && !selected.some(i => i.row === index.row)) selected.push(at(index.row));
        },
        isSelected(index) { return selected.some(i => i.row === index.row) },
        clearSelection() { selected = [] },
    };
    return {
        songs, collectionSelectionModel: selection, collectionModel: { index: at },
        getSelectedTrackUniversalIds() {
            asked++;
            if (broken === 'gone') return '';
            return selected.map(i => songs[i.row]).join(';');
        },
        rows() { return selected.map(i => i.row) },
    };
}

// The list on the screen: a delegate per row, made anew as after scrolling.
function screen(c) {
    const trackList = { collectionController: c, updateSelected() {} };
    const dragHandle = { payload: undefined };
    dragHandle.payloadContains = id => { with (dragHandle) { return contains(id) } };
    function contains(trackId) { const payload = dragHandle.payload; CONTAINS; return payloadContains(trackId) }
    dragHandle.payloadKey = (trackId, rowIndex) => { const payload = dragHandle.payload; KEY; return payloadKey(trackId, rowIndex) };
    function delegate(index) {
        const row = { modelData: { trackId: Number(c.songs[index]) } };
        const box = {
            checked: false, visualUpdateOnly: false,
            setChecked(value) { if (value !== this.checked) { this.checked = value; changed() } },
        };
        with (box) { box.scUntick = UNTICK }  // the page's own function, in the checkbox's scope
        const changed = () => { with (box) { (function () CHANGED).call(box) } };
        const songEditCheck = box;
        SYNC
        syncSongEditSelectionFromPayload();
        return { box, sync: syncSongEditSelectionFromPayload };
    }
    return {
        dragHandle, delegate,
        tick(index, on = true) { const d = delegate(index); d.box.setChecked(on); settle(); return d },
        shown() { return c.songs.map((_, i) => delegate(i).box.checked ? i : -1).filter(i => i >= 0) },
        dragged() { return Object.values(dragHandle.payload || {}).sort((a, b) => a.index - b.index).map(t => t.uniqueID) },
    };
}
"""

SCENARIOS = r"""
// every library number a drive can come to: the ticked songs, and only they, are handed on
for (const library of [16, 31, 32, 40, 64, 200]) {
    const songs = [1, 2, 3, 4, 5, 6, 7, 8].map(n => exact(library, n));
    const c = controller(songs), s = screen(c);
    c.collectionSelectionModel.select({ row: 6 }, 1 | 2);
    asked = 0;
    for (const row of [2, 3, 4]) s.tick(row);
    const high = library >= 32;
    assert.deepEqual(s.dragged(), [2, 3, 4].map(i => high ? songs[i] : Number(songs[i])), `three neighbours at library ${library}`);
    assert.deepEqual(s.shown(), [2, 3, 4], `the ticks at library ${library}`);
    if (!high) assert.equal(asked, 0, `nothing is asked at library ${library}`);
    assert.deepEqual(c.rows(), [6], 'the selection is what it was');
    s.tick(3, true);
    s.delegate(3).box.setChecked(false);  // scrolled away and back: a new delegate takes the tick off
    assert.deepEqual(s.dragged(), [2, 4].map(i => high ? songs[i] : Number(songs[i])), `untick at library ${library}`);
    assert.deepEqual(s.shown(), [2, 4]);
}
// one song in the library, a neighbour that does not exist, two drives in one list, several rows selected before
{
    const songs = [exact(33, 1), exact(36, 3), exact(36, 4), exact(36, 7)];
    const c = controller(songs), s = screen(c);
    c.collectionSelectionModel.select({ row: 1 }, 1 | 2);
    c.collectionSelectionModel.select({ row: 2 }, 2);
    for (const row of [0, 1, 3]) s.tick(row);
    assert.deepEqual(s.dragged(), [songs[0], songs[1], songs[3]]);
    assert.deepEqual(s.shown(), [0, 1, 3]);
    assert.deepEqual(c.rows(), [1, 2], 'both rows stay selected');
    const empty = controller(songs), e = screen(empty);
    e.tick(0);
    assert.deepEqual(empty.rows(), [], 'nothing selected stays nothing');
}
// Engine does not answer: no tick and nothing to drag, never the rounded number
for (const how of ['gone', 'nothing']) {
    const songs = [exact(40, 1), exact(40, 2), exact(40, 3)];
    const c = controller(songs), s = screen(c);
    c.collectionSelectionModel.select({ row: 0 }, 1 | 2);
    broken = how;
    const d = s.tick(2);
    assert.deepEqual(s.dragged(), [], how);
    assert.equal(d.box.checked, false, 'no half-ticked row');
    assert.equal(d.box.visualUpdateOnly, false);
    broken = '';
    assert.deepEqual(c.rows(), [0]);
}
// ... and a tick that was there comes off without an answer, its neighbour's stays
{
    const songs = [exact(40, 3), exact(40, 4)];  // both read ...244
    const c = controller(songs), s = screen(c);
    s.tick(0); s.tick(1);
    const d = s.delegate(1);
    assert.equal(d.box.checked, true);
    broken = 'gone';
    d.box.setChecked(false); settle();
    broken = '';
    assert.deepEqual(s.dragged(), [songs[0]]);
}
"""


# --- what of ours starts, deletes or analyses a song --------------------------------------------------------------------

def function(name: str) -> str:
    """One function of the pack's root item; empty on a build that has none, which then fails where it is called."""
    one = re.search(r"\n\tfunction " + name + r"\([^\n]*\}(?=\n)", bp.SERVICES_MAIN)
    if one and one.group(0).count("{") == one.group(0).count("}"):
        return one.group(0)
    many = re.search(r"\n\tfunction " + name + r"\([^)]*\)\s*\{[\s\S]*?\n\t\}", bp.SERVICES_MAIN)
    return many.group(0) if many else ""


FUNCTIONS = ("scExactId", "scExactKeep", "scExactUri", "scExactParts", "scExactAddress", "scReParse", "scReUri", "scReRoute", "scReNorm",
             "scStemState", "scStemPlace", "scOfficialUri", "scFileOfId", "scStemStream", "scReRemoved", "scStemByComputer", "scStemSrcTag", "scStemSlot",
             "scFirstAnswer", "scSlotSongs", "scHighSlot", "scExactText", "scHighSlots", "scHighRowId", "scStemRowId", "scMgrIs", "scMgrPinOf", "scMgrPinned", "scMgrMaps")

# Engine as it is: exact numbers inside, a double wherever a script asks by number; its selection alone answers in text.
DECK = r"""
const assert = require('node:assert/strict');
const STRIDE = 1n << 48n;
const exact = (library, song) => String(BigInt(library) * STRIDE + BigInt(song));
const UUID = {usb: '11111111-2222-3333-4444-555555555555', sd: '66666666-7777-8888-9999-000000000000'};
let drives = {};  // library number -> {name, uuid, songs: Set of the drive's own numbers}
const address = (library, song) => {
    const d = drives[library];
    return d && d.songs.has(song) ? `file://${encodeURI(`/media/${d.name}/Music/${d.name}-${song}.mp3`).replace(/#/g, '%23')}?databaseUuid=${d.uuid}&trackId=${song}%20${d.uuid}&uri=#` : '';
};
const split = id => [Number(BigInt(id) / STRIDE), Number(BigInt(id) % STRIDE)];
let selected = [], list = [], selectionFails = false, byNumber = 0, numbers = 0, answers = 0;
const scLibraryLine = /^file:\/\/(\/media\/[^\/]+\/)[^?#]*\?databaseUuid=([0-9a-f-]+)&trackId=([1-9]\d*)/i;
let scLibraryAt = {};
const at = row => ({row, valid: row >= 0 && row < list.length});
const controller = {
    collectionModel: {index: at},
    collectionSelectionModel: {
        get selectedIndexes() { return selected.slice() },
        select(index, how) { if (how & 1) selected = []; if (how & 2) selected.push(at(index.row)) },
        isSelected(index) { return selected.some(i => i.row === index.row) },
        clearSelection() { selected = [] },
    },
    getSelectedTrackUniversalIds() { return selectionFails ? '' : selected.map(i => list[i.row]).join(';') },
    getSelectedTrackUris() { return selected.map(i => address(...split(list[i.row]))).join('\n') },
    getTrackUrisFromUniversalIds(ids) {
        byNumber++;
        const found = ids.map(id => address(...split(BigInt(Number(id))))).filter(a => a);
        numbers += ids.length; answers += found.length;  // what a press costs: Engine works for every song it finds
        return found.join('\n');
    },
};
let notices = [], asked = [], renders = [], removals = [];
const Planck = {librarianController: {collectionController: controller, stemsQueueManager: {startRenderTracks: ids => renders.push(ids)}}};
let scScope = '', scTidalLoggedIn = false, scTidalSynthetic = false, scStemRows = {}, scStemTotal = 1, scStemDone = 0, scStemOfficialIds = {}, scStemFileKeys = {};
let scReFlow = null, scReOpenAt = {}, scReStaleUid = '', scStemSlots = {}, scStemMade = null, scStemSrc = {}, scStemSrcVer = 0;
let scExactUris = {}, scExactKeys = [], scPerfBlocksOptional = false;
const finished = [];
function scReFinishRemoval(f) { finished.push(f.uid) }
function scReAsk(uid, render) { asked.push([uid, render]); return true }
function scReNotice(text) { notices.push(text) }
function scReChanged() { notices.push('changed') }
function scPausedText() { return 'paused' }
function scStemHand() {}
function scStemPending() { return {} }
"""

ON_THE_DECK = r"""
const root = {scScope: '', scExactId, scExactUri, scReRoute, scStemStream, scOfficialUri, scStemOfficial: () => false, scFileList: () => false,
    scStemFile: () => false, scReNotice, scT: s => s, scReStreamed: uri => asked.push(['streamed', uri])};
// a row of the list on the screen
const row = (i, more) => Object.assign({index: i, isStreamingTrack: false, streamingProviderName: '', absolutePath: '', stemState: 0,
    scExactNumber: () => scExactId(controller, i, Number(list[i])),
    modelData: {trackId: Number(list[i]), uri: '', stems: 0}}, more);
function put(library, songs, rows) {
    drives = {[library]: {name: 'USB', uuid: UUID.usb, songs: new Set(songs)}};
    list = (rows || songs).map(song => exact(library, song));
    selected = []; selectionFails = false; asked = []; renders = []; removals = []; notices = [];
}
"""

PINS = r"""
// the two halves, against BigInt
for (const library of [32, 33, 40, 63, 64, 127, 200, 1000, 65535]) for (const song of [1, 2, 3, 4095, 123456789, 281474976710655])
    assert.deepEqual(scExactParts(exact(library, song)), {slot: library, tid: song}, `${library} ${song}`);
for (const none of ['', 'x', '12x', 'gid:3']) assert.equal(scExactParts(none), null);

// what is deleted is what the row is: odd and even songs, at every step a double can be apart
for (const library of [32, 40, 63, 64, 200, 1000]) {
    put(library, [1, 2, 3, 4, 5, 6, 7, 8, 16, 24, 32, 40]);
    for (let i = 0; i < 8; i++) {
        const id = scExactId(controller, i, Number(list[i]));
        assert.equal(id, list[i]);
        const pin = scReParse(id);
        assert.ok(pin, `library ${library} row ${i}`);
        assert.deepEqual([pin.uid, pin.tid, pin.uuid, pin.root, pin.uri],
            [list[i], i + 1, UUID.usb, '/media/USB/Engine Library', `/media/USB/Music/USB-${i + 1}.mp3`]);
    }
}

// never a neighbour: a rounded number names no song, also when the neighbour it reads like has been read from its row
put(40, [2, 3, 4, 8]);
scExactUris = {};
assert.ok(scReParse(scExactId(controller, 2, Number(list[2]))), 'song four, read from its row');
assert.equal(Number(list[1]), Number(list[2]), 'three and four read alike');
assert.equal(scReParse(Number(list[1])), null);
assert.equal(scReParse(exact(40, 3)), null, 'a text nobody read from a row');

// the drive is gone between the question and the answer: nothing
put(40, [1, 2, 3, 4]);
let id = scExactId(controller, 2, Number(list[2]));
assert.ok(scReParse(id));
drives = {};
assert.equal(scReParse(id), null);
drives = {40: {name: 'USB', uuid: UUID.sd, songs: new Set([1, 2, 3, 4])}};
assert.equal(scReParse(id), null, 'another library under that number');
drives = {44: {name: 'USB', uuid: UUID.usb, songs: new Set([1, 2, 3, 4])}};
assert.equal(scReParse(id), null, 'the same drive put in again has another number');

// a witness far from the song (only the first ones are near a double), and none at all
put(40, [2, 100001], [100001]);
assert.ok(scReParse(scExactId(controller, 0, Number(list[0]))), 'one of the first songs speaks for the library');
put(40, [1], [1]);
assert.equal(scReParse(scExactId(controller, 0, Number(list[0]))), null, 'no song of this library a double holds: refused');
put(200, [3, 5, 800], [3]);
assert.ok(scReParse(scExactId(controller, 0, Number(list[0]))));
"""

STARTS = r"""
// the swipe: exactly this song's text goes to the queue
for (const library of [40, 200]) {
    put(library, [1, 2, 3, 4, 5, 6, 7, 8]);
    for (const i of [2, 4, 6]) swipe(row(i));
    assert.deepEqual(renders, [list[2], list[4], list[6]], `library ${library}`);
    assert.deepEqual(notices, []);
}
// below the limit as it always was, and nothing is asked
put(31, [1, 2, 3]);
swipe(row(2));
assert.deepEqual(renders, [String(Number(list[2]))]);
assert.deepEqual(selected, []);
// Engine does not say which song it is: nothing starts, and the DJ is told
put(40, [1, 2, 3, 4]);
selectionFails = true;
swipe(row(2));
assert.deepEqual(renders, []);
assert.deepEqual(notices, ['This track changed or could not be checked. Open it again from the list and try again.']);

// a song with its Stems: Re-analyze asks about this very song
put(40, [1, 2, 3, 4]);
swipe(row(2, {stemState: 3, modelData: {trackId: Number(list[2]), uri: '', stems: 3}}));
assert.deepEqual(asked, [[list[2], undefined]]);
assert.deepEqual(renders, []);
// ... and a row that cannot say is refused, not guessed
put(40, [1, 2, 3, 4]);
assert.equal(scReRoute({stemState: 3, modelData: {trackId: Number(list[2]), stems: 3}}, false, false), true);
assert.deepEqual([asked, notices], [[], ['changed']]);
// an exact text that comes in (the Folder view, a streamed song's copy) stays as it is
put(31, [3]);
scReRoute({stemState: 3, modelData: {trackId: list[0], stems: 3}}, false, false);
assert.deepEqual(asked, [[list[0], false]]);

// Engine's tracksRemoved carries rounded numbers: above the limit they name no song
put(40, [3, 4]);
scReFlow = {uid: list[0]};
scReRemoved([Number(list[1])]);
scReRemoved([Number(list[0])]);
assert.deepEqual(finished, []);
scReRemoved([list[0]]);
assert.deepEqual(finished, [list[0]]);
scReFlow = {uid: exact(3, 3)};
scReRemoved([Number(exact(3, 3))]);
assert.deepEqual(finished, [list[0], exact(3, 3)]);

// marks and labels of a row drawn while scrolling: none is better than a neighbour's, and nothing is asked
put(40, [2, 3, 4]);
scStemRows = {77: 1}; scStemSrcVer = 1; scStemSrc = {[UUID.usb]: {2: 'htdemucs', 4: 'hpss'}}; scStemMade = {[UUID.usb]: {4: true}};
drives[40].songs.add(4);
byNumber = 0;
assert.equal(scStemState(Number(list[1])), '');
assert.equal(scStemSrcTag(Number(list[1])), '');
assert.equal(scStemByComputer(Number(list[1])), false);
assert.equal(scOfficialUri(Number(list[1])), '');
assert.equal(scFileOfId(Number(list[1])), '');
assert.equal(byNumber, 0);
// with the song's exact text its address is the one read from the row
const three = scExactId(controller, 1, Number(list[1]));
assert.equal(scFileOfId(three), '/media/USB/Music/USB-3.mp3');
"""


def analyze_row_id() -> str:
    """scAnalyzeRowId of the Analyze Playlist button, as the pack writes it."""
    for change in bp.edits(False).values():
        for text in ([change] if isinstance(change, str) else [new for _, new in change]):
            found = re.search(r"function scAnalyzeRowId\(.*?\n    \}", text, re.S)
            if found:
                return found.group(0)
    raise AssertionError("no scAnalyzeRowId")


# --- the Folder view and the Stems Manager: no row to read the number from ----------------------------------------------

FOUND = r"""
const controllerOf = rows => { list = rows; selected = []; return controller; };
// the text of a number above 2^53, against BigInt
for (const slot of [32, 33, 63, 127, 500, 1023, 65535]) for (const song of [1, 7, 9999999, 10000000, 123456789, 281474976710655])
    assert.equal(scExactText(slot, song), exact(slot, song), `${slot} ${song}`);
assert.equal(scExactText(0, 42), '42');

const file = song => `/media/USB/Music/USB-${song}.mp3`;
const places = song => [{root: '/media/OTHER/Engine Library', uri: '/media/OTHER/x.mp3'}, {root: '/media/USB/Engine Library', uri: file(song)}];
const request = song => ({libraryUuid: UUID.usb, trackId: song, pin: {libraryUuid: UUID.usb, trackId: song, places: [{root: '/media/USB/Engine Library', file: file(song)}]}});
function world(libraries) {
    drives = {};
    for (const [library, name, uuid, songs] of libraries) drives[library] = {name, uuid, songs: new Set(songs)};
    scExactUris = {}; scExactKeys = []; scLibraryAt = {};
}
// every library number up to 1023, odd and even songs, beside an internal library and another drive
for (const library of [32, 40, 64, 200, 1000]) for (const song of [1, 2, 3, 8, 4001]) {
    world([[0, 'data', 'int', [1, 2, 3]], [16, 'SD', UUID.sd, [1, 2, 3, 8]], [library, 'USB', UUID.usb, [1, 2, 3, 4, 8, 64, 4001]]]);
    const want = exact(library, song);
    for (const given of [file(song), places(song)]) {
        const found = scStemRowId(UUID.usb, song, given);
        assert.ok(found, `library ${library} song ${song}`);
        assert.deepEqual([found.uid, found.pin.tid, found.pin.uuid, found.pin.root, found.pin.uri], [want, song, UUID.usb, '/media/USB/Engine Library', file(song)]);
    }
    const hit = scMgrMaps(request(song));
    assert.equal(hit.uid, want, `the Stems Manager's request at library ${library}`);
    assert.equal(hit.pin.uri, file(song));
}
// A folder file on another drive skips a stale low-slot copy and finds the matching drive.
world([[16, 'OLD', UUID.usb, [1, 2, 3]], [40, 'USB', UUID.usb, [1, 2, 3]]]);
assert.equal(scStemRowId(UUID.usb, 3, '/media/USB/Music/USB-3.mp3').uid, exact(40, 3));
// Unit storage has no /media mount and keeps the low-slot answer.
world([[16, 'USB', UUID.usb, [1, 2, 3]]]);
assert.equal(scStemRowId(UUID.usb, 3).uid, String(Number(exact(16, 3))));
assert.equal(scMgrMaps(request(3)).uid, String(Number(exact(16, 3))));
// refused: the library twice, not there, no song of it a double holds, a file on another drive, no file at all
world([[40, 'USB', UUID.usb, [1, 2, 3, 4]], [44, 'USB2', UUID.usb, [1, 2, 3, 4]]]);
assert.equal(scStemRowId(UUID.usb, 3, file(3)), null);
assert.deepEqual(scMgrMaps(request(3)), {why: 'identity'});
world([[40, 'SD', UUID.sd, [1, 2, 3, 4]]]);
assert.equal(scStemRowId(UUID.usb, 3, file(3)), null);
assert.deepEqual(scMgrMaps(request(3)), {why: 'identity'});
// a library with gaps: nothing near the song and nothing of its first three, a song further on speaks for it
world([[40, 'USB', UUID.usb, [1, 14, 4001]]]);
assert.equal(scStemRowId(UUID.usb, 4001, file(4001)).uid, exact(40, 4001));
world([[40, 'USB', UUID.usb, [1]]]);
assert.equal(scStemRowId(UUID.usb, 1, file(1)), null);
world([[40, 'MY STICK', UUID.usb, [1, 2, 3, 4]]]);
assert.equal(scStemRowId(UUID.usb, 3, '/media/MY STICK/Music/MY STICK-3.mp3').uid, exact(40, 3));
world([[40, 'Björk #1', UUID.usb, [1, 2, 3, 4]]]);
assert.equal(scStemRowId(UUID.usb, 3, '/media/Björk #1/Music/Björk #1-3.mp3').uid, exact(40, 3));
const nfd = 'Björk #1'.normalize('NFD');
assert.equal(scStemRowId(UUID.usb, 3, `/media/${nfd}/Music/song.mp3`).uid, exact(40, 3));
world([[16, 'az01-internal', UUID.usb, [1, 2, 3]]]);
assert.equal(scStemRowId(UUID.usb, 3, '/media/az01-internal/Music/song.mp3').uid, exact(16, 3));
world([[40, 'USB', UUID.usb, [1, 2, 3, 4]]]);
assert.equal(scStemRowId(UUID.usb, 3, '/media/OTHER/Music/x.mp3'), null);
assert.equal(scStemRowId(UUID.usb, 3, [{root: '/media/OTHER/Engine Library', uri: '/media/OTHER/x.mp3'}]), null);
assert.equal(scStemRowId(UUID.usb, 3), null);

// what a press costs on a big drive: Engine works about half a millisecond on a build host for every song it finds, so the common press
// asks for a handful (at most 40 numbers for an identity check, at most 1500 for a search), and one answer ends it
const big = Array.from({length: 3000}, (_, i) => i + 1);
const cost = run => { numbers = answers = 0; run(); return [numbers, answers] };
for (const library of [32, 40, 124, 200]) {
    world([[library, 'USB', UUID.usb, big]]);
    let first = cost(() => assert.ok(scStemRowId(UUID.usb, 501, file(501))));
    // the numbers of the first 28 insertions (below 128) are the common ones; beyond them the second range is asked, too
    assert.ok(first[0] <= (library < 128 ? 1500 : 3000) && first[1] <= 40, `library ${library}, the first press: ${first}`);
    let again = cost(() => assert.ok(scStemRowId(UUID.usb, 503, file(503))));
    assert.ok(again[0] <= 60 && again[1] <= 12, `library ${library}, the next press: ${again}`);
    const id = scStemRowId(UUID.usb, 505, file(505)).uid;
    let check = cost(() => assert.ok(scReParse(id)));
    assert.ok(check[0] <= 40 && check[1] <= 8, `library ${library}, an identity check: ${check}`);
}
world([[40, 'USB', UUID.usb, big]]);
const id = scStemRowId(UUID.usb, 505, file(505)).uid;
drives = {44: drives[40]};  // out and in again: another number, the old one answers nothing
assert.equal(scReParse(id), null);
assert.equal(scStemRowId(UUID.usb, 505, file(505)).uid, exact(44, 505));
// a song whose neighbours are deleted is still found, by more songs
world([[40, 'USB', UUID.usb, [...Array.from({length: 40}, (_, i) => i + 1), 4000]]]);
assert.equal(scStemRowId(UUID.usb, 4000, file(4000)).uid, exact(40, 4000));
world([[40, 'USB', UUID.usb, [3800, 4000]]]);  // only the widest look finds another song of it
assert.ok(scReParse(scExactId(controllerOf([exact(40, 4000)]), 0, Number(exact(40, 4000)))));
world([[40, 'SD', UUID.sd, big]]);  // the wanted library is not there, another big one is
let none = cost(() => assert.equal(scStemRowId(UUID.usb, 501, file(501)), null));
assert.ok(none[0] <= 10000 && none[1] <= 80, `nothing to find: ${none}`);
"""


@unittest.skipUnless(shutil.which("node"), "Node is required to run the screens' JavaScript")
class Found(unittest.TestCase):
    def test_the_folder_view_and_the_stems_manager_find_a_song_at_every_library_number(self):
        source = "\n".join([DECK, *(function(n) for n in FUNCTIONS), "function scStemOriginOf() { return null }", FOUND])
        result = subprocess.run(["node", "-e", source], capture_output=True, text=True)
        self.assertEqual(result.returncode, 0, result.stderr[-3000:])


@unittest.skipUnless(shutil.which("node"), "Node is required to run the screens' JavaScript")
class OurStarts(unittest.TestCase):
    def node(self, script: str):
        source = "\n".join([DECK, *(function(n) for n in FUNCTIONS), ON_THE_DECK, script])
        result = subprocess.run(["node", "-e", source], capture_output=True, text=True)
        self.assertEqual(result.returncode, 0, result.stderr[-3000:])

    def test_a_deletion_is_about_exactly_the_song_of_the_row_above_the_limit(self):
        self.node(PINS)

    def test_the_swipe_and_what_it_starts(self):
        for side in ("Left", "Right"):
            name = side.lower() + "Actions"
            body = next(new for _, new in bp.edits(False)[COMPONENTS + f"Components/Swipe{side}Item.qml"] if "root.scStemStream(row.modelData.trackId)" in new)
            swipe = """
function swipe(row) {
    const scLabel = s => s, scStem = true, scStemLabel = 'Stems', scStemsRow = false, scDeck = 0;
    const %s = [], actionIndex = 0, actionCommitMessages = ['Stems'];
    let scStemBusy = false, textCommitValid;
%s
}
""" % (name, body)
            with self.subTest(side=side):
                self.node(swipe + STARTS)

    def test_analyze_playlist_and_the_track_screen_send_the_exact_number(self):
        track_list = "\n".join(new for _, new in bp.edits(False)[COMPONENTS + "TrackList.qml"])
        number = re.search(r"function scExactNumber\(\) \{[^\n]*\}", track_list)
        self.assertTrue(number, "a list row cannot say its exact number")
        screen = "\n".join(t if isinstance(t, str) else "\n".join(new for _, new in t) for t in bp.edits(False).values())
        stream = block(screen, "function scStemsStreamAt(index)")
        self.node(analyze_row_id() + "\n" + stream + r"""
put(40, [1, 2, 3, 4]);
const delegate = i => { const modelData = {trackId: Number(list[i])}, index = i, trackList = {collectionController: controller};
""" + number.group(0) + r"""
    return {objectName: 'EmbeddedTracklistRowDelegate', modelData, scExactNumber, children: []} };
assert.equal(scAnalyzeRowId({children: [delegate(2)]}, 0), list[2]);
selectionFails = true;
assert.equal(scAnalyzeRowId({children: [delegate(2)]}, 0), '');
selectionFails = false;
// the held streamed song's screen
const showTrackInfoFromList = true, showTrackInfoFromDeck = false, AbstractCollectionModel = {IsStreamingTrack: 1, ProviderName: 2, TrackId: 3};
const currentCollectionController = controller, collectionModel = {data: (index, role) => role === 3 ? Number(list[index.row]) : role === 1};
Planck.librarianController.devicesController = {};
scExactUris = {}; drives = {};
const asked_ = [];
root.scOfficialUri = id => { asked_.push(id); return 'streaming://TIDAL/Track/7' };
assert.equal(scStemsStreamAt({row: 2}), 'streaming://TIDAL/Track/7');
assert.deepEqual(asked_, [list[2]]);
""")


@unittest.skipUnless(shutil.which("node"), "Node is required to run the screens' JavaScript")
class TickedSongs(unittest.TestCase):
    def test_the_ticked_songs_are_handed_on_at_every_library_number(self):
        script = ENGINE
        for name, code in pages().items():
            script = script.replace(name, code)
        result = subprocess.run(["node", "-e", script + SCENARIOS], capture_output=True, text=True)
        self.assertEqual(result.returncode, 0, result.stderr[-3000:])


if __name__ == "__main__":
    unittest.main()
