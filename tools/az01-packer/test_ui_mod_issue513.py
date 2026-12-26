"""#513 (Mixstream Pro Go, v5.4.0.4-r3): "on the very first track I tested I saw the stems option but it disappeared" (stock Apple Music
and TIDAL), and Stems offered on Engine's own offline TIDAL tracks, where the tap did nothing.

Stock 5.4.0 never offers Stems on a streamed row (its own action only flashes while the row's data is on its way) and gives nobody the
file. The maintainer's rule (2026-12-22): Stems on official streaming rows too, with every Stems target (this deck, LAN Computer,
Server). EngineX gets the same recording from a service the DJ is signed in to (pkg/webui/stems_official.go), renders it, and loads the
stemmed copy when the official track is loaded. Runs the generated code of both swipe sides and of the shared functions in Node."""

import importlib.util
import json
import re
import subprocess
import unittest
from pathlib import Path

REPO = Path(__file__).resolve().parents[2]
spec = importlib.util.spec_from_file_location("build_packs_issue513", REPO / "tools/ui-mod/build_packs.py")
bp = importlib.util.module_from_spec(spec)
spec.loader.exec_module(bp)


def node(script, data=None):
    r = subprocess.run(["node", "-e", script], input=json.dumps(data), capture_output=True, text=True)
    if r.returncode:
        raise AssertionError(r.stderr[-1800:])
    return json.loads(r.stdout or "null")


def swipe_text(side):
    return "\n".join(new for _, new in bp.edits(False)[bp.ROOT + f"Views/BrowseView/Components/Components/Swipe{side}Item.qml"])


def swipe_functions(text):
    names = ("scRowActions", "scRowStreamUri", "scRealTidalRow", "scOfficialRow")
    found = [re.search(r"    function " + n + r"\([a-z]*\) \{[\s\S]*?\n    \}\n", text) for n in names]
    return "".join(m.group(0) for m in found if m)


class StreamedRowStemsTest(unittest.TestCase):
    HARNESS = r"""
const {fns, stem, cases} = JSON.parse(require('node:fs').readFileSync(0, 'utf8')), out = {};
for (const [name, c] of Object.entries(cases)) {
    const row = c.row, trackList = c.list, root = Object.assign({scStemOfficial: () => true}, c.root), scRowScope = c.root.scScope;
    const CollectionCategoryOfflineLibrary = 'offline';
    const Planck = {librarianController: {devicesController: {isCurrentDeviceNetworkDrive: false},
                                          collectionController: {getTrackUrisFromUniversalIds: () => ''}}};
    out[name] = eval(fns + `;(() => {
        // 5.4.0 DefaultActionGroup on a board that renders Stems: Stem only when the row is not streamed and has none yet
        const stock = ['Deck 1', 'Prepare'].concat(!row.isStreamingTrack && !row.stemState ? ['Stem'] : []);
        const actions = (typeof scRowActions === 'function' ? scRowActions : l => l)(stock.map(label => ({display: {label}})));
        const leftActions = actions, rightActions = actions;
        return [actions.map(a => a.display.label), ${stem}, typeof scOfficialRow === 'function' && scOfficialRow()];
    })()`);
}
console.log(JSON.stringify(out));
"""

    def test_official_and_enginex_rows_offer_stems_and_stocks_dead_action_never_shows(self):
        def row(uri="", provider="", flags=0, streaming=None, track=77, stems=0, song="Song"):
            return {"isStreamingTrack": bool(flags) if streaming is None else streaming, "streamingProviderName": provider, "stemState": stems,
                    "modelData": {"trackId": track, "uri": uri, "providerName": provider, "streamingFlags": flags, "stems": stems, "song": song}}
        stream = {"isStemsList": False, "isStreamingCollection": True, "currentCollectionCategory": "streaming"}
        offline = {"isStemsList": False, "isStreamingCollection": False, "currentCollectionCategory": "offline"}
        local = {"isStemsList": False, "isStreamingCollection": False, "currentCollectionCategory": "collection"}
        root = lambda scope, signed_in=True, loaded=True, target="official": {"scStemsTarget": target, "scScope": scope, "scTidalLoggedIn": signed_in, "scUiLoaded": loaded}
        tidal = row("streaming://TIDAL/Track/99", "TIDAL", 1)
        apple = row("streaming://AppleMusic/Track/5", "AppleMusic", 1)
        empty = {"isStreamingTrack": False, "streamingProviderName": "", "stemState": 0, "modelData": {}}
        # name -> (row, list, root, ours offered, goes the official way)
        cases = {
            "Apple Music row whose data is on its way": (empty, stream, root("deezer"), False, False),
            "Apple Music row": (apple, stream, root("deezer"), True, True),
            "Apple Music row, LAN": (apple, stream, root("deezer", target="lan"), True, True),
            "Apple Music row, Server": (apple, stream, root("deezer", target="server"), True, True),
            "Apple Music row not yet counted as streamed": (dict(apple, isStreamingTrack=False), stream, root("deezer"), True, True),
            "SoundCloud row": (row("streaming://SoundCloud/Track/5", "SoundCloud", 1), stream, root(""), True, True),
            "Amazon Music row": (row("", "Amazon Music", 1), stream, root(""), True, True),
            "real TIDAL row": (tidal, stream, root("tidal"), True, True),
            "real TIDAL row, on-deck": (tidal, stream, root("tidal", target="local"), True, True),
            "real TIDAL row before the deck knows the account": (tidal, stream, root("tidal", False, False), False, False),
            "Engine's offline TIDAL row after Apple Music (EngineX)": (tidal, offline, root("applemusic"), True, True),
            "Engine's offline TIDAL row in the TIDAL scope": (tidal, offline, root("tidal"), True, True),
            "EngineX Deezer row": (tidal, stream, root("deezer"), True, False),
            "EngineX row, TIDAL not signed in": (tidal, stream, root("tidal", False), True, False),
            "Dropbox file": (row("streaming://Dropbox/Track/66", "Dropbox", 1), stream, root("deezer"), False, False),
            "local track": (row(), local, root("tidal"), False, False),  # stock's own action, relabelled
            "local track that has Stems": (row(stems=3), local, root("tidal"), True, False),
        }
        for side in ("Left", "Right"):
            text = swipe_text(side)
            stem = re.search(r"readonly property bool scStem: (.*)\n", text).group(1)
            got = node(self.HARNESS, {"fns": swipe_functions(text), "stem": stem, "cases": {k: {"row": c[0], "list": c[1], "root": c[2]} for k, c in cases.items()}})
            for name, (stock, own, official) in got.items():
                with self.subTest(side=side, row=name):
                    self.assertEqual("Stem" in stock, name == "local track", stock)
                    self.assertEqual(stock[:2], ["Deck 1", "Prepare"], "only the Stems action may go")
                    self.assertEqual((bool(own), official), cases[name][3:5])

    def test_the_tap_goes_the_official_way_and_never_ends_in_silence(self):
        for side in ("Left", "Right"):
            text = swipe_text(side)
            actions = "leftActions" if side == "Left" else "rightActions"
            path = bp.ROOT + f"Views/BrowseView/Components/Components/Swipe{side}Item.qml"
            commit = next(new for old, new in bp.edits(False)[path] if old == f"        {actions}[actionIndex].trigger(row.index)\n")
            script = r"""
const {fns, commit, actions, answers} = JSON.parse(require('node:fs').readFileSync(0, 'utf8')), out = [];
for (const [name, provider, uri, lib, scope, answer] of answers) {
    const calls = [], CollectionCategoryOfflineLibrary = 'offline', trackList = {}, scRowScope = scope, scStemsRow = false, scDeck = 0, actionCommitMessages = ['a', 'm'];
    const root = {scStemsTarget: 'lan', scScope: scope, scTidalLoggedIn: true, scT: s => s, scReRoute: () => false, scReNotice: s => calls.push(['notice', s]),
        scStemOfficial: (...a) => { calls.push(['official', ...a]); return answer }, scStemStream: id => { calls.push(['import', id]); return true }};
    const row = {index: 4, isStreamingTrack: true, streamingProviderName: provider, modelData: {trackId: 77, uri, song: 'Song', artist: 'A', length: '3:20'}};
    const Planck = {librarianController: {collectionController: {getTrackUrisFromUniversalIds: () => lib}, stemsQueueManager: {startRenderTracks: id => calls.push(['render', id])}}};
    let scStemBusy = false, textCommitValid = '';
    const leftActions = [{display: {label: 'Deck 1'}, trigger: () => calls.push(['stock'])}], rightActions = leftActions, actionIndex = 1;
    eval(fns + commit);
    out.push([name, calls, scStemBusy]);
}
console.log(JSON.stringify(out));
"""
            got = node(script, {"fns": swipe_functions(text), "commit": commit, "actions": actions, "answers": [
                ["Apple Music", "AppleMusic", "streaming://AppleMusic/Track/5", "", "deezer", True],
                ["uri only in the library", "AppleMusic", "", "uri=streaming://AppleMusic/Track/6#x", "deezer", True],
                ["real TIDAL", "TIDAL", "streaming://TIDAL/Track/99", "", "tidal", "busy"],
                ["no address", "AppleMusic", "", "", "deezer", False],
                ["EngineX row", "TIDAL", "streaming://TIDAL/Track/99", "", "deezer", True]]})
            self.assertEqual(got, [
                ["Apple Music", [["official", "streaming://AppleMusic/Track/5", "Song", "A", "3:20"]], False],
                ["uri only in the library", [["official", "streaming://AppleMusic/Track/6", "Song", "A", "3:20"]], False],
                ["real TIDAL", [["official", "streaming://TIDAL/Track/99", "Song", "A", "3:20"]], True],
                ["no address", [["official", "", "Song", "A", "3:20"], ["notice", "Download failed"]], False],
                ["EngineX row", [["import", 77]], False]], side)


class OfficialStemsFlowTest(unittest.TestCase):
    PRELUDE = r"""
const assert = require('node:assert/strict');
String.prototype.arg = function(v) { return this.replace('%1', v) };
const xhrs = [], notices = [], loads = [], uris = {}, library = {};
class XMLHttpRequest { open(m, u) { this.url = u } setRequestHeader() {} getResponseHeader() { return null } send() { xhrs.push(this) }
    answer(status, body) { this.readyState = 4; this.status = status; this.responseText = body === undefined ? '' : JSON.stringify(body); this.onreadystatechange() } }
let playing = false, scStemRows = {}, scStemTotal = 0, scStemDone = 0, scStemOfficialIds = {};
console.warn = () => {};
const Planck = {librarianController: {collectionController: {getTrackUrisFromUniversalIds: ids => library[ids[0]] || ''}},
    getProperty: p => ({translator: /TrackUri$/.test(p) ? {string: uris[p.match(/Deck(\d)/)[1]]} : /PlayState$/.test(p) ? {state: playing}
        : new Proxy({}, {set: (o, k, v) => { loads.push([p, v]); return true }})})};
const root = {scScope: 'tidal', scTidalLoggedIn: true, scTidalSynthetic: false, scPerfBlocksOptional: false, scStemMax: 3, scLoadSeq: {}, scFourDeckRole: '',
    scPausedText: () => 'paused', scT: s => s, scReNotice: s => notices.push(s), scStemPending: () => pending, scStemAsk: () => 1, scStemAnswered: () => true,
    scStemMark: (ids, mark) => { for (const i of ids) scStemRows[i] = mark }, scStemHand: (id, rows) => handed.push([id, rows]), scNoteService: () => {},
    scServiceOf: x => x.service || '', scPrioritizeTrack: () => {},
    get scStemOfficialIds() { return scStemOfficialIds }, set scStemOfficialIds(v) { scStemOfficialIds = v }, get scStemRows() { return scStemRows }};
let pending = {}; const handed = [];
"""

    def run_js(self, body):
        names = {"scStemPlace": "mark, total, done", "scStemState": "uid", "scOfficialUri": "uid", "scStemDropped": "info",
                 "scStemOfficial": "uri, title, artist, length", "scStemStream": "uid", "scSwapStemmed": "deck, uri", "scSwapOfficial": "deck, uri, load"}
        fns = []
        for name, args in names.items():
            m = re.search(r"\tfunction " + name + r"\(" + re.escape(args) + r"\) \{[\s\S]*?\n\t\}", bp.SERVICES_MAIN)
            self.assertIsNotNone(m, name)
            fns.append(m.group(0) + f"\nroot.{name} = {name};")
        r = subprocess.run(["node", "-e", self.PRELUDE + "\n".join(fns) + body], capture_output=True, text=True)
        self.assertEqual(r.returncode, 0, r.stderr[-1800:])

    def test_a_tap_asks_for_the_recording_marks_its_row_and_hands_it_to_the_queue(self):
        self.run_js(r"""
library.u1 = 'x?uri=streaming://TIDAL/Track/99#streaming%3A%2F%2FTIDAL%2FTrack%2F99';
assert.equal(scStemOfficial('streaming://TIDAL/Track/99', 'A & B?', 'Ä', '3:20'), true);
let u = new URL(xhrs[0].url);
assert.equal(u.pathname, '/v1/enginex/stems/official');
assert.deepEqual([...u.searchParams], [['uri', 'streaming://TIDAL/Track/99'], ['title', 'A & B?'], ['artist', 'Ä'], ['length', '3:20']]);
xhrs[0].answer(200, {id: 700});
assert.ok(xhrs[1].url.endsWith('/v1/enginex/stems/source?id=700'), xhrs[1].url);
assert.equal(scStemState('u1'), 'wait', 'the tapped official row shows its Stems on their way');
xhrs[1].answer(200, {path: '/data/x.flac', row: 12, trackId: 42});
assert.deepEqual(handed, [[42, ['700', '12']]], 'rendered by the queue, so by the selected Stems target');
// The mark belongs to this service's track only.
library.u2 = 'uri=streaming://TIDAL/Track/100'; library.u3 = 'uri=streaming://AppleMusic/Track/99';
assert.equal(scStemState('u2'), ''); assert.equal(scStemState('u3'), '');
// A track no service has: the row says so.
scStemOfficial('streaming://TIDAL/Track/100', 'T', 'A', '3:20'); xhrs[2].answer(200, {id: 701}); 
globalThis.scStemFailed = {running: true};
xhrs[3].answer(502); assert.equal(scStemState('u2'), 'fail');
// Refused address, full queue, a Performance Mode that pauses Stems: always an answer, never silence.
scStemOfficial('streaming://AppleMusic/Track/7', 'T', 'A', '3:20'); xhrs[4].answer(400); assert.deepEqual(notices, ['Download failed']);
pending = {1: 1, 2: 1, 3: 1}; assert.equal(scStemOfficial('streaming://AppleMusic/Track/7', 'T', 'A', ''), 'busy'); pending = {};
root.scPerfBlocksOptional = true; assert.equal(scStemOfficial('streaming://AppleMusic/Track/7', 'T', 'A', ''), true); assert.equal(notices.pop(), 'paused'); root.scPerfBlocksOptional = false;
for (const bad of ['', 'file:///a.mp3', 'streaming://Dropbox/Track/6']) assert.equal(scStemOfficial(bad, 'T', 'A', ''), false, bad);
assert.equal(xhrs.length, 5);
""")

    def test_rows_dropped_on_the_stems_list(self):
        self.run_js(r"""
library.a = 'uri=streaming://AppleMusic/Track/5'; library.t = 'uri=streaming://TIDAL/Track/9'; library.l = '/Music/a.mp3?trackId=3';
const info = id => ({uniqueID: id, trackName: 'T', artist: 'A', trackLength: '3:20'});
assert.equal(scStemDropped(info('a')), true); assert.equal(scStemDropped(info('t')), true); assert.equal(scStemDropped(info('l')), false);
root.scScope = 'deezer'; assert.equal(scStemDropped(info('t')), false, 'an EngineX row keeps the EngineX import');
assert.equal(xhrs.length, 2);
""")

    def test_loading_the_official_track_loads_its_stemmed_copy(self):
        self.run_js(r"""
const load = (deck, uri) => { const n = xhrs.length; uris[deck] = uri; scSwapStemmed(deck, uri); return xhrs.slice(n) };
const byUri = list => list.find(x => x.url.includes('?uri='));
const copy = {path: '/data/Stems/A - Song #1.flac', ready: true}, want = ['/Client/Librarian/AddToDatabaseAndLoadToDeck1', 'file:///data/Stems/A%20-%20Song%20%231.flac'];
let x = byUri(load(1, 'streaming://AppleMusic/Track/5'));
assert.equal(new URL(x.url).searchParams.get('uri'), 'streaming://AppleMusic/Track/5');
x.answer(200, copy); assert.deepEqual(loads.pop(), want);
// Real TIDAL: by its uri, and the gateway's own track of the same number is still never used.
let both = load(1, 'streaming://TIDAL/Track/9');
both.find(x => x.url.includes('?id=9')).answer(200, {path: '/data/other.flac', ready: true}); assert.equal(loads.length, 0);
byUri(both).answer(200, copy); assert.deepEqual(loads.pop(), want);
// TIDAL's offline library while another service is open: no gateway row of that number, so its uri is asked.
root.scScope = 'deezer';
let n = xhrs.length, first = load(1, 'streaming://TIDAL/Track/77')[0]; assert.ok(first.url.includes('?id=77'));
first.answer(404); byUri(xhrs.slice(n)).answer(200, copy); assert.deepEqual(loads.pop(), want);
// An EngineX row without a copy is answered with its service: no second question.
n = xhrs.length; first = load(1, 'streaming://TIDAL/Track/5')[0]; first.service = 'deezer'; first.answer(404); assert.equal(xhrs.length, n + 1);
// Not ready yet, a playing deck, a newer load, no copy: the official track stays.
byUri(load(1, 'streaming://AppleMusic/Track/5')).answer(200, {path: '/x', ready: false});
x = byUri(load(1, 'streaming://AppleMusic/Track/5')); playing = true; x.answer(200, copy); playing = false;
x = byUri(load(1, 'streaming://AppleMusic/Track/5')); load(1, 'file:///media/USB/a.mp3'); x.answer(200, copy);
byUri(load(1, 'streaming://AppleMusic/Track/5')).answer(404);
assert.deepEqual(loads, []);
""")


class StreamedRowMarkTest(unittest.TestCase):
    """"I see a stem icon on the top bar once it's loaded but no stem icon in the library window ... it makes it impossible to see if a tidal
    track has been stem processed without loading it onto a deck" (r4): stream-sync names the streamed rows that have Stems, and those rows
    show the icon and what made the Stems. Engine is asked for a row's uri only when the row's title is among them."""

    PRELUDE = r"""
const assert = require('node:assert/strict');
const library = {}, xhrs = [];
let asked = 0, scStreamStems = null, scStemSrcBusy = false, scStemSrcVer = 0, scStemSrcEpoch = '';
const StreamingTrackFlags = {IsStreamingTrack: 1};
const Planck = {librarianController: {collectionController: {getTrackUrisFromUniversalIds: ids => { asked++; return library[ids[0]] || '' }}}};
globalThis.XMLHttpRequest = class { open(m, url) { this.url = url } send() { xhrs.push(this) }
    answer(status, body) { this.readyState = 4; this.status = status; this.responseText = JSON.stringify(body); this.onreadystatechange() } };
const root = {get scStreamStems() { return scStreamStems }, set scStreamStems(v) { scStreamStems = v }, set scStemSrcBusy(v) { scStemSrcBusy = v },
    set scStemSrcVer(v) { scStemSrcVer = v }, set scStemSrcEpoch(v) { scStemSrcEpoch = v }, get scStemRows() { return {} }, scMinimalVisuals: false,
    scStemSrcLabel: uid => 'library row ' + uid};
const scT = s => s;
"""

    def run_js(self, body):
        fns = []
        for name in ("scOfficialUri", "scStreamStem", "scStemSrcName", "scStemSrcPoll"):
            m = re.search(r"\tfunction " + name + r"\([a-z, ]*\) \{[\s\S]*?\n\t\}", bp.SERVICES_MAIN)
            self.assertIsNotNone(m, name)
            fns.append(m.group(0) + f"\nroot.{name} = {name};")
        r = subprocess.run(["node", "-e", self.PRELUDE + "\n".join(fns) + body], capture_output=True, text=True)
        self.assertEqual(r.returncode, 0, r.stderr[-1800:])

    @staticmethod
    def expressions():
        edits = bp.edits(False)
        parts = bp.ROOT + "Views/BrowseView/Components/"
        rows = "".join(new for _, new in edits[parts + "TrackList.qml"])
        icon = "".join(new for _, new in edits[parts + "Components/StemsIcon.qml"])
        return {
            "mark": re.search(r"readonly property var scStreamStem: (.*)\n", rows).group(1),
            "state": re.search(r"readonly property int stemState: (.*)\n", rows).group(1),
            "stems": re.search(r"readonly property int scStems: (.*)\n", icon).group(1),
            "stemmed": re.search(r"readonly property bool isStemmed: (.*)\n", icon).group(1),
            "visible": re.search(r"&& (\(scStems !== 0.*?\))", icon).group(1),
            "label": re.search(r"readonly property string scSrcText: (.*)\n", icon).group(1),
        }

    def test_only_the_streamed_rows_that_have_stems_show_the_icon(self):
        self.run_js("const e = " + json.dumps(self.expressions()) + r""";
const uri = (service, id) => 'x?databaseUuid=1&trackId=2&uri=streaming://' + service + '/Track/' + id + '#streaming%3A%2F%2F' + service + '%2FTrack%2F' + id;
Object.assign(library, {1: uri('TIDAL', 77640617), 2: uri('TIDAL', 1700000009), 3: uri('AppleMusic', 5), 4: uri('Amazon%20Music', 'B0.x'), 5: uri('TIDAL', 5),
    6: '/Music/a.mp3?trackId=3', 7: uri('SoundCloud', 77640617)});
const show = (trackId, song, streaming, scStem, stems) => {
    const isStreamingTrack = streaming !== false, modelData = {trackId, song, stems};
    scStem = scStem || '';
    const stemState = eval(e.state), scStreamStem = eval(e.mark), row = {modelData, stemState, scStreamStem};
    const scStems = eval(e.stems), isStemmed = eval(e.stemmed);
    return [isStemmed, eval(e.visible), eval(e.label)];
};
const yes = label => [true, true, label], YES = yes(''), NO = [false, false, ''];
// Nothing has Stems: no row asks Engine for anything.
assert.deepEqual(show(1, 'Baby One'), NO); assert.equal(asked, 0);
scStreamStems = JSON.parse('{"Baby One": {"tidal-77640617": "htdemucs:htdemucs_ft"}, "Song": {"1700000009": "stock", "applemusic-5": "", "amazonmusic-B0.x": "engine"}, "constructor": "x"}');
assert.deepEqual(show(9, 'Another title'), NO); assert.deepEqual(show(9, ''), NO); assert.deepEqual(show(9, undefined), NO);
for (const odd of ['constructor', 'toString', '__proto__', 'hasOwnProperty']) assert.deepEqual(show(1, odd), NO, odd);
assert.deepEqual(show(6, 'Song', false), NO); assert.equal(asked, 0, 'a row whose title is not among them, or a local one, asks nothing');
assert.deepEqual(show(1, 'Baby One'), yes('HTDemucs ft')); assert.deepEqual(show(1, ' Baby One '), yes('HTDemucs ft'));
assert.deepEqual(show(2, 'Song'), yes('Deck'), "a gateway row by its number"); assert.deepEqual(show(4, 'Song'), yes('Engine'));
assert.deepEqual(show(3, 'Song'), YES, 'what made them is not known: only the icon');
assert.deepEqual(show(5, 'Song'), NO, "TIDAL's own number 5 is not Apple Music's");
assert.deepEqual(show(7, 'Baby One'), NO, "another service's track of the same number"); assert.deepEqual(show(8, 'Baby One'), NO, 'a row Engine knows no uri of');
// On its way, rendering, failed: the row says that, and a local row keeps Engine's own state.
assert.deepEqual(show(1, 'Baby One', true, 'wait'), [false, true, '']); assert.deepEqual(show(1, 'Baby One', true, 'render'), [false, true, '']);
assert.deepEqual(show(6, 'Song', false, '', 3), yes('library row 6')); assert.deepEqual(show(6, 'Song', false, '', 1), [false, true, '']);
root.scMinimalVisuals = true; assert.deepEqual(show(1, 'Baby One'), YES, 'Stock-like performance: the icon only, as on every row');
""")

    def test_the_rows_state_for_swipes_is_as_before(self):
        # stemState drives the row's actions too: a streamed row with Stems keeps its own (no "Analyze Again" and no "Delete Stems" for it).
        self.assertNotIn("scStreamStem", self.expressions()["state"])

    def test_the_answer_of_stream_sync_is_taken_and_goes_again(self):
        self.run_js(r"""
const poll = (body, status) => { scStemSrcPoll(); xhrs.at(-1).answer(status || 200, body) };
const some = {"Baby One": {"tidal-1": "stock"}};
poll({version: 3, ready: true, libraries: {}, streams: some}); assert.deepEqual(scStreamStems, some); assert.equal(scStemSrcVer, 3);
poll({version: 4, ready: false, libraries: {}, streams: null}); assert.deepEqual(scStreamStems, some, 'not ready: as it was');
poll(null, 204); assert.deepEqual(scStreamStems, some, 'unchanged');
for (const none of [undefined, null, {}, 'x', 7]) {
    scStreamStems = some;
    poll({version: 5, ready: true, libraries: {}, streams: none});
    assert.equal(scStreamStems, null, String(none));
}
""")

    def test_a_render_that_ends_asks_soon(self):
        timer = re.search(r"\tTimer \{\n\t\tid: scStreamSoon\n[\s\S]*?\n\t\}\n", bp.SERVICES_MAIN).group(0)
        self.assertIn("interval: 2000", timer)
        body = re.search(r"onTriggered: \{\n([\s\S]*?)\n\t\t\}", timer).group(1)
        changed = re.search(r"\tonScStemCountChanged: \{([\s\S]*?)\n\t\}", bp.SERVICES_MAIN).group(1)
        got = node(r"""
const [body, changed] = JSON.parse(require('node:fs').readFileSync(0, 'utf8'));
let running = false, left = 0, polls = 0;
const root = {scStemSrcPoll: () => polls++}, Qt = {callLater: () => {}}, scStemSettle = null, scStemCount = 0, scStemTotal = 1, scStemProgress = 1, scStemRows = {};
const scStreamSoon = {set left(v) { left = v }, restart: () => { running = true }};
console.warn = () => {};
eval(changed);
let ticks = 0;
while (running && ticks < 20) { ticks++; eval(body) }
console.log(JSON.stringify([ticks, polls, running]));
""", [body, changed])
        self.assertEqual(got, [3, 3, False])


class OfficialStemsNeverSilentTest(unittest.TestCase):
    """Review of the UI pack after r3: a tap or a drop that came to nothing showed nothing."""

    def test_a_row_shows_its_download_and_its_failure_while_nothing_renders(self):
        # A download, and its failure, happen with Engine's render queue empty.
        rows = [new for fixes in [bp.edits(False)[bp.ROOT + "Views/BrowseView/Components/TrackList.qml"]] for _, new in fixes]
        expr = re.search(r"readonly property string scStem: (.*)\n", "".join(rows)).group(1)
        marked = re.search(r"\treadonly property bool scStemMarked: (.*)\n", bp.SERVICES_MAIN)
        script = r"""
const {expr, marked} = JSON.parse(require('node:fs').readFileSync(0, 'utf8')), out = [];
for (const [total, rows] of [[0, {}], [0, {700: 'wait'}], [0, {700: 'fail'}], [2, {700: 1}]]) {
    let asked = 0;
    const scStemRows = rows, modelData = {trackId: 1};
    const root = {scStemTotal: total, scStemMarked: marked ? eval(marked) : undefined, scStemState: () => { asked++; return rows[700] || '' }};
    out.push([eval(expr), asked]);
}
console.log(JSON.stringify(out));
"""
        got = node(script, {"expr": expr, "marked": marked and marked.group(1)})
        # Idle with no mark, no row asks the library for anything.
        self.assertEqual(got, [["", 0], ["wait", 1], ["fail", 1], [1, 1]])

    def run_js(self, body):
        fns = []
        for name in ("scStemSay", "scStemDropped", "scStemOfficial", "scStemStream", "scOfficialUri"):
            m = re.search(r"\tfunction " + name + r"\([a-zA-Z, ]*\) \{[\s\S]*?\n\t\}", bp.SERVICES_MAIN)
            if m:
                fns.append(m.group(0) + f"\nroot.{name} = {name};")
        many = re.search(r"\treadonly property string scStemTooMany: (.*)\n", bp.SERVICES_MAIN)
        setup = f"\nlet scStemSaidAt = {{}}; const scReNotice = s => notices.push(s); root.scStemTooMany = {many.group(1) if many else 'undefined'};\n"
        r = subprocess.run(["node", "-e", OfficialStemsFlowTest.PRELUDE + setup + "\n".join(fns) + body], capture_output=True, text=True)
        self.assertEqual(r.returncode, 0, r.stderr[-1800:])

    def test_rows_over_the_limit_are_not_dropped_in_silence(self):
        # Four official rows at once, room for three: each passes the check before the first answer is back.
        self.run_js(r"""
root.scStemAsk = g => { pending[g] = true; return 1 };
for (let i = 1; i <= 5; i++) assert.equal(scStemOfficial('streaming://AppleMusic/Track/' + i, 'T', 'A', ''), true);
xhrs.slice(0, 5).forEach((x, i) => x.answer(200, {id: 700 + i}));
assert.equal(Object.keys(pending).length, 3);
assert.deepEqual(notices, ['Too many tracks at once. Add the rest again when these are done.'], 'said once');
// A row dropped on the Stems list when the limit is reached.
library.a = 'uri=streaming://AppleMusic/Track/9'; scStemSaidAt = {};
assert.equal(scStemDropped({uniqueID: 'a', trackName: 'T'}), true);
assert.equal(notices.length, 2);
""")
        drop = next(new for fixes in bp.edits(False).values() if not isinstance(fixes, str) for old, new in fixes if "scStemDropped(trackInfo)" in new)
        script = r"""
const {body} = JSON.parse(require('node:fs').readFileSync(0, 'utf8')), said = [], rendered = [];
const root = {scStemTooMany: 'many', scStemSay: s => said.push(s), scStemDropped: () => false, scStemStream: id => id === 1 ? 'busy' : id === 2};
const Planck = {librarianController: {stemsQueueManager: {startRenderTracks: t => rendered.push(t)}}};
const info = {payload: {1: {uniqueID: 1}, 2: {uniqueID: 2}, 3: {uniqueID: 3}}};
eval('var tracks = []; for (var key in info.payload) {' + body.slice(body.indexOf('var trackInfo'), body.indexOf('if (tracks.length)')) + '');
console.log(JSON.stringify([said, tracks]));
"""
        self.assertEqual(node(script, {"body": drop}), [["many"], [3]])

    def test_an_official_row_no_service_has_says_what_to_check(self):
        text = "No signed-in service could get this track. Check the network and Settings > Services."
        self.run_js(r"""
globalThis.scStemFailed = {running: true};
assert.equal(scStemStream('gid:700'), true); xhrs[0].answer(502);
assert.equal(scStemRows['700'], 'fail');
assert.deepEqual(notices, [""" + json.dumps(text) + r"""]);
// An EngineX row keeps its own message on the row only.
library.g = 'uri=streaming://TIDAL/Track/5'; root.scScope = 'deezer';
assert.equal(scStemStream('g'), true); xhrs[1].answer(502); assert.equal(notices.length, 1);
""")
        rows = {l.split("\t")[0]: l.split("\t")[1:] for l in (REPO / "tools/ui-mod/i18n.tsv").read_text(encoding="utf-8").splitlines()}
        for key in (text, "Too many tracks at once. Add the rest again when these are done."):
            self.assertEqual(len([v for v in rows.get(key, []) if v]), 3, key)

    def test_an_encrypted_tidal_track_says_so(self):
        # Not the network and not a missing sign-in: nothing the DJ does under Settings would help.
        text = "TIDAL sends this track encrypted, so EngineX cannot make its Stems."
        self.run_js(r"""
globalThis.scStemFailed = {running: true};
assert.equal(scStemStream('gid:700'), true);
xhrs[0].answer(502, {error: 'TIDAL sends this track encrypted, and no other service you are signed in to under Settings > Services has it'});
assert.equal(scStemRows['700'], 'fail');
assert.deepEqual(notices, [""" + json.dumps(text) + r"""]);
""")
        rows = {l.split("\t")[0]: l.split("\t")[1:] for l in (REPO / "tools/ui-mod/i18n.tsv").read_text(encoding="utf-8").splitlines()}
        self.assertEqual(len([v for v in rows.get(text, []) if v]), 3)

    def test_a_tidal_login_that_ended_says_so(self):
        # The words are errTidalSignIn's (pkg/webui/stems_tidal.go). Without them the deck sent the DJ to the network or to Settings.
        go = (REPO / "pkg/webui/stems_tidal.go").read_text(encoding="utf-8")
        said = re.search(r'errTidalSignIn\s+= errors\.New\("([^"]+)"\)', go).group(1)
        text = "TIDAL needs you to sign in again. Open TIDAL on this deck, then try again."
        self.run_js(r"""
globalThis.scStemFailed = {running: true};
const said = """ + json.dumps(said) + r""";
assert.equal(scStemStream('gid:700'), true); xhrs[0].answer(502, {error: said + ', and no other service has it'});
assert.equal(scStemRows['700'], 'fail');
assert.equal(scStemOfficial('streaming://TIDAL/Track/99', 'Song', 'A', '3:20'), true); xhrs[1].answer(502, {error: said});
assert.equal(scStemOfficial('streaming://TIDAL/Track/98', 'Song', 'A', '3:20'), true); xhrs[2].answer(502, {error: 'x'});
assert.deepEqual(notices, [""" + json.dumps(text) + ", " + json.dumps(text) + r""", 'Download failed']);
""")
        rows = {l.split("\t")[0]: l.split("\t")[1:] for l in (REPO / "tools/ui-mod/i18n.tsv").read_text(encoding="utf-8").splitlines()}
        self.assertEqual(len([v for v in rows.get(text, []) if v]), 3)

    def test_the_rating_makes_room_for_the_rows_message(self):
        # Seen in the real Engine: "Download failed" was drawn over the stars. Stock hides them while it renders a row.
        fixes = bp.edits(False).get(bp.ROOT + "Views/BrowseView/Components/Components/BrowseViewRating.qml", [])
        stock = """!(trackList.isFileSystemList) &&
        !row.isDownloading &&
        !row.isRenderingStems &&
        !row.isOfflineDownloading"""
        for old, new in fixes:
            stock = stock.replace(old, new)
        got = node("const expr = JSON.parse(require('node:fs').readFileSync(0, 'utf8')), trackList = {};"
                   "console.log(JSON.stringify(['', 'wait', 'render', 'fail'].map(scStem => { const row = {scStem}; return eval(expr) })))", stock)
        self.assertEqual(got, [True, False, False, False])

    def test_the_metadata_keyboard_title_names_the_field_in_the_dj_language(self):
        code = "".join(new for fixes in bp.edits(False).values() if not isinstance(fixes, str) for _, new in fixes if "function scOpenMetadata" in new)
        fn = re.search(r"    function scOpenMetadata\(field, value\) \{[\s\S]*?\n    \}\n", code).group(0)
        script = r"""
const {fn} = JSON.parse(require('node:fs').readFileSync(0, 'utf8'));
String.prototype.arg = function(v) { return this.replace('%1', v) };
let scEditField, scMetadataDialogTitle, scMetadataDialogLabel, scMetadataDialogText, scEditMetadataTrack, scMetadataDialogOpen;
const scMetadataEditable = true, scMetadataDialog = {}, scMetadataTrack = () => 'x';
const root = {scT: s => ({'Edit %1': 'Editar %1', Genre: 'Género'})[s] || s, openDialogComponent: () => {}};
eval(fn + "scOpenMetadata('Genre', 'House')");
console.log(JSON.stringify([scMetadataDialogTitle, scMetadataDialogLabel]));
"""
        self.assertEqual(node(script, {"fn": fn}), ["Editar Género", "Género"])


class TidalSlotRowOnAnyListTest(unittest.TestCase):
    """A TIDAL track in a playlist, History, Prepare or a search on the deck, while another EngineX service was opened last, was taken for a
    row of that service: "Download failed". And with TIDAL open, a Deezer row there was fetched from TIDAL by its number: another song.
    Both read streaming://TIDAL/Track/N; the gateway tells them apart (pkg/webui rowOfTidalSlot), so every such row asks it."""

    def test_such_a_row_asks_the_gateway_whatever_is_open(self):
        row = {"isStreamingTrack": True, "streamingProviderName": "TIDAL", "stemState": 0,
               "modelData": {"trackId": 77, "uri": "streaming://TIDAL/Track/99", "providerName": "TIDAL", "streamingFlags": 1, "stems": 0, "song": "Song"}}
        def lists(kind):  # as the real Engine names them; Prepare and History beside a streaming source are "Streaming" to it as well
            if isinstance(kind, str):
                return {"isStemsList": False, "isStreamingCollection": True, "currentCollectionCategory": "Streaming", "currentCollection": kind}
            return {"isStemsList": False, "isStreamingCollection": kind, "currentCollectionCategory": "x"}
        def root(scope, signed_in, pending=0):
            return {"scScope": scope, "scTidalLoggedIn": signed_in, "scUiLoaded": True, "scScopePending": pending}
        # name -> (streaming browser, root, goes to the gateway's question)
        cases = {
            "a playlist, Deezer open": (False, root("deezer", True), True),
            "a playlist, TIDAL open": (False, root("tidal", True), True),
            "a playlist, a source is opening": (False, root("tidal", True, 1), True),
            "a playlist, no TIDAL login": (False, root("deezer", False), False),
            "Deezer's own browser": (True, root("deezer", True), False),
            "TIDAL's own browser": (True, root("tidal", True), True),
            "Prepare beside Deezer": ("Preparelist", root("deezer", True), True),
            "History beside Deezer": ("History", root("deezer", True), True),
            "Prepare beside TIDAL": ("Preparelist", root("tidal", True), True),
            "Prepare beside Deezer, no TIDAL login": ("Preparelist", root("deezer", False), False),
            "Deezer's playlist by name": ("StreamingPlaylists", root("deezer", True), False),
            "a search on Deezer": ("StreamingSearch", root("deezer", True), False),
        }
        for side in ("Left", "Right"):
            text = swipe_text(side)
            stem = re.search(r"readonly property bool scStem: (.*)\n", text).group(1)
            got = node(StreamedRowStemsTest.HARNESS, {"fns": swipe_functions(text), "stem": stem,
                                                      "cases": {k: {"row": row, "list": lists(c[0]), "root": c[1]} for k, c in cases.items()}})
            for name, (_, own, official) in got.items():
                with self.subTest(side=side, row=name):
                    self.assertEqual((own, official), (True, cases[name][2]))

    def test_a_dropped_row_asks_the_gateway_too(self):
        names = ("scOfficialUri", "scStemDropped", "scStemAnyRow", "scStemOfficial", "scStemStream")
        found = [(n, re.search(r"\tfunction " + n + r"\([a-zA-Z, ]*\) \{[\s\S]*?\n\t\}", bp.SERVICES_MAIN)) for n in names]
        fns = "\n".join(m.group(0) + f"\nroot.{n} = {n};" for n, m in found if m)
        handler = next(new for fixes in bp.edits(False).values() if not isinstance(fixes, str) for _, new in fixes if "scStemDropped(trackInfo)" in new)
        body = handler[handler.index("var trackInfo"):handler.index("if (tracks.length)")]
        script = OfficialStemsFlowTest.PRELUDE + "root.scStemSay = s => notices.push(s);\n" + fns + r"""
const tracks = [], drop = id => { const info = {payload: {k: {uniqueID: id, trackName: 'T', artist: 'A', trackLength: '3:20'}}};
    eval('for (const key in info.payload) {' + """ + json.dumps(body) + r"""); return xhrs.splice(0) };
library.t = 'uri=streaming://TIDAL/Track/9'; library.l = '/Music/a.mp3?trackId=3';
root.scScope = 'deezer';
let x = drop('t');
assert.equal(x.length, 1);
const u = new URL(x[0].url);
assert.equal(u.pathname, '/v1/enginex/stems/official');
assert.deepEqual([...u.searchParams], [['uri', 'streaming://TIDAL/Track/9'], ['title', 'T'], ['artist', 'A'], ['length', '3:20']]);
x[0].answer(200, {id: 9}); // the gateway's own row: the EngineX import, by the same id
assert.ok(xhrs[0].url.endsWith('/v1/enginex/stems/source?id=9'), xhrs[0].url);
xhrs.length = 0; scStemRows = {};
root.scTidalLoggedIn = false; // no TIDAL login: it can only be the gateway's
x = drop('t'); assert.equal(x.length, 1); assert.ok(x[0].url.endsWith('/v1/enginex/stems/source?id=9'), x[0].url);
drop('l'); assert.deepEqual(tracks, ['l'], 'a local track is rendered by Engine');
"""
        r = subprocess.run(["node", "-e", script], capture_output=True, text=True)
        self.assertEqual(r.returncode, 0, r.stderr[-1800:])


class SameTrackLoadedAgainTest(unittest.TestCase):
    def test_a_track_loaded_again_on_the_deck_that_holds_it_asks_for_its_stems(self):
        # Seen in the real Engine: load a TIDAL track, tap Stems on its row, load it again on the same deck, and the deck had no Stems.
        # The events below are the ones Engine 5.4.0 sent (watched on its deck properties); a reload never signals TrackUri.
        def body(name):
            m = re.search(r"\t\t\t" + name + r": \{\n([\s\S]*?)\n\t\t\t\}", bp.SERVICES_MAIN)
            return m.group(1) if m else ""
        script = r"""
const {uriChanged, loadedChanged} = JSON.parse(require('node:fs').readFileSync(0, 'utf8')), asked = [], deckIdx = 1;
const root = {scFxMarkTrackLoad: () => {}, scSwapStemmed: (d, u) => asked.push(u)};
let uri = '', songLoaded = false, scUriNew = false;
const onUri = eval('(function() {' + uriChanged + '})'), onLoaded = eval('(function() {' + loadedChanged + '})');
const set = u => { if (u !== uri) { uri = u; onUri() } }, load = v => { songLoaded = v; onLoaded() };
const out = [], step = f => { f(); out.push(asked.splice(0)) };
step(() => { set('streaming://TIDAL/Track/9'); load(true) });          // a first load
step(() => { load(false); load(true) });                               // the same track again
step(() => { load(false); load(true) });                               // and again
step(() => { load(false); set('streaming://TIDAL/Track/10'); load(true) }); // another track: once
step(() => { load(false); set(''); load(true) });                      // the stemmed copy, a local file
step(() => { load(false); load(true) });                               // that file again: nothing to look for
console.log(JSON.stringify(out));
"""
        got = node(script, {"uriChanged": body("onUriChanged"), "loadedChanged": body("onSongLoadedChanged")})
        nine, ten = "streaming://TIDAL/Track/9", "streaming://TIDAL/Track/10"
        self.assertEqual(got, [[nine], [nine], [nine], [ten], [""], []])


if __name__ == "__main__":
    unittest.main()
