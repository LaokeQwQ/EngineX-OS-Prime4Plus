"""Delete Stems for a held streamed song of every service (#545, discussion 554).

A streamed song's Stems belong to the copy Engine imported. The held-row screen asks stream-sync whether this song has Stems
(stems/streamed), and Delete Stems there asks the usual question for that copy's library row: Engine's own removal, refused while a
deck holds the song or its copy. These tests run the functions of the UI pack in Node against mocks.
"""
import json
import re
import shutil
import subprocess
import unittest

from test_stems_reanalyze_qml import FUNCS, PRELUDE, bp, present_functions  # noqa: E402  (puts tools/ui-mod on sys.path)
from test_stems_track_screen_qml import block, function, tap  # noqa: E402

MINE = ["scStreamedCopy", "scReStreamed"]
LOADED = "This track is loaded on a deck. Eject it from every deck before deleting its Stems."

# The copy is library row 42 (rowUri is its file). root.scStreamedCopy is what stream-sync answers, `answer` of the test.
FLOW = r"""
const STREAM = 'streaming://TIDAL/Track/1922156800';
let answer = {trackId: 42, uuid: 'u', onDeck: false}, askedFor = [];
root.scStreamedCopy = (uri, done) => { askedFor.push(uri); done(answer); };
root.scStemRowId = (uuid, tid) => uuid === 'u' && tid === 42 ? {uid: '42'} : null;
"""


@unittest.skipUnless(shutil.which("node"), "Node is required")
class StreamedDeleteStemsTest(unittest.TestCase):
    def node(self, script):
        res = subprocess.run(["node", "-"], input=script, capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr[-3000:])

    def flow(self, body):
        self.node(PRELUDE + present_functions(FUNCS + MINE) + "\n" + FLOW + body)

    def test_a_streamed_row_of_any_service_is_asked_about_and_no_other_row(self):
        self.node(PRELUDE + r"""
const AbstractCollectionModel = {Stems: 1, TrackId: 2, ProviderName: 3, IsStreamingTrack: 4};
let showTrackInfoFromList = true, showTrackInfoFromDeck = false;
Planck.librarianController.devicesController = {isCurrentDeviceNetworkDrive: false};
const uris = {1: 'streaming://TIDAL/Track/77640617', 2: 'streaming://AppleMusic/Track/5', 3: 'streaming://SoundCloud/Track/6',
  4: 'streaming://Amazon Music/Track/B1', 5: 'streaming://Dropbox/Track/a.mp3', 6: 'streaming://eaas/Track/7', 7: '', 8: 'file:///media/a.flac'};
root.scOfficialUri = id => uris[id] || '';
const rows = [{2: 1, 4: true}, {2: 2, 4: true}, {2: 3, 3: 'SoundCloud'}, {2: 4, 4: true}, {2: 5, 4: true}, {2: 6, 4: true}, {2: 7, 4: true},
  {2: 8, 4: false}, {2: 0, 4: true}];
let collectionModel = {data: (index, role) => rows[index.row][role]};
""" + function("scStemsStreamAt") + r"""
const at = r => scStemsStreamAt({row: r});
assert.equal(at(0), uris[1]); assert.equal(at(1), uris[2]); assert.equal(at(2), uris[3]); assert.equal(at(3), uris[4]);
for (const r of [4, 5, 6, 7, 8]) assert.equal(at(r), '', 'row ' + r);
showTrackInfoFromDeck = true; assert.equal(at(0), ''); showTrackInfoFromDeck = false;
showTrackInfoFromList = false; assert.equal(at(0), ''); showTrackInfoFromList = true;
Planck.librarianController.devicesController.isCurrentDeviceNetworkDrive = true; assert.equal(at(0), '');
""")

    def test_the_button_shows_only_once_stream_sync_says_the_song_has_stems(self):
        self.node("const assert = require('node:assert/strict');\n" + r"""
let visible = true, scStemsStream = '', currentModelIndex = 0, held = null;
const scStemsStreamAt = i => ['streaming://TIDAL/Track/1', 'streaming://TIDAL/Track/2', ''][i];
const trackInfo = {scStemsStreamAt, get visible() { return visible; }, get currentModelIndex() { return currentModelIndex; },
  set scStemsStream(v) { scStemsStream = v; }};
const root = {scStreamedCopy: (uri, done) => { held = {uri, done}; }};
""" + function("scStemsStreamAsk") + r"""
scStemsStreamAsk(); assert.equal(scStemsStream, '', 'no button before the answer');
held.done({trackId: 1}); assert.equal(scStemsStream, 'streaming://TIDAL/Track/1');
currentModelIndex = 1; scStemsStreamAsk(); held.done(null); assert.equal(scStemsStream, '', 'a song without Stems has no button');
currentModelIndex = 0; scStemsStreamAsk(); const late = held; currentModelIndex = 1; late.done({trackId: 1});
assert.equal(scStemsStream, '', "another row is held now: the last one's answer does not count");
currentModelIndex = 0; held = null; visible = false; scStemsStreamAsk(); assert.equal(held, null, 'a closed screen asks nothing');
visible = true; currentModelIndex = 2; scStemsStreamAsk(); assert.equal(held, null);
""")

    def test_the_tap_on_a_streamed_row_goes_to_its_copy(self):
        self.node("const assert = require('node:assert/strict');\nconst log = [];\n"
                  "const trackInfo = {scStemsTrack: null, scStemsStream: 'streaming://TIDAL/Track/1'};\n"
                  "const root = {scReRoute: () => log.push('local'), scReStreamed: uri => log.push(uri)};\n"
                  "const press = () => {\n" + tap() + "\n};\npress();\nassert.deepEqual(log, ['streaming://TIDAL/Track/1']);\n")

    def test_question_then_engine_s_removal_of_the_copy(self):
        self.flow(r"""
scReStreamed(STREAM);
assert.deepEqual(askedFor, [STREAM]);
assert.deepEqual(log, [], 'nothing before the answer to the question');
assert.equal(asks().length, 1);
assert.equal(asks()[0].msg.title, 'Delete Stems?');
asks()[0].cb(Prompt.AcceptRole);
assert.deepEqual(log, [['remove', '42']]);
let soon = 0; globalThis.scStreamSoon = {left: 0, restart() { soon++; }}; root.scStreamedDeleted = 0;
scReRemoved([42]);
assert.deepEqual(log, [['remove', '42']], 'nothing is made again');
assert.deepEqual(notices(), ['The Stems were deleted.']);
assert.equal(root.scStreamedDeleted, 1, 'the held-row screen is told');
assert.equal(soon, 1, 'the lists ask for their marks now'); assert.equal(scStreamSoon.left, 3);
""")

    def test_no_stems_a_deck_or_no_library_row_end_without_a_question(self):
        self.flow(r"""
answer = null; scReStreamed(STREAM);
answer = {trackId: 42, uuid: 'u', onDeck: true}; scReStreamed(STREAM);
answer = {trackId: 7, uuid: 'other', onDeck: false}; scReStreamed(STREAM);
assert.equal(asks().length, 0); assert.deepEqual(log, []);
assert.equal(notices()[1], '""" + LOADED + r"""');
assert.equal(notices().length, 3);
""")

    def test_a_deck_that_takes_the_streamed_song_meanwhile_refuses_it(self):
        self.flow(r"""
scReStreamed(STREAM);
decks[2] = {loaded: true, loading: false, uri: STREAM, id: ''}; // the stream itself, not the copy
asks()[0].cb(Prompt.AcceptRole);
assert.deepEqual(log, []);
assert.deepEqual(notices(), ['""" + LOADED + r"""']);
idle();
decks[1] = {loaded: true, loading: false, uri: 'streaming://TIDAL/Track/5', id: ''}; // another song does not
scReStreamed(STREAM); asks()[1].cb(Prompt.AcceptRole);
assert.deepEqual(log, [['remove', '42']]);
""")

    def test_a_deck_that_takes_the_streamed_song_after_the_answer_refuses_it_too(self):
        # Engine asks once more right before it deletes. That last look asked for the copy alone, not for the streamed song it belongs to.
        for uri, last in (("STREAM", False), ("'streaming://TIDAL/Track/5'", True)):
            self.flow(r"""
scReStreamed(STREAM);
asks()[0].cb(Prompt.AcceptRole);
assert.deepEqual(log, [['remove', '42']]);
decks[2] = {loaded: true, loading: false, uri: %s, id: ''};
scReWarning();
assert.deepEqual(log, [['remove', '42'], ['continue', %s]]);
""" % (uri, str(last).lower()))

    def test_stream_sync_is_told_what_the_decks_stream(self):
        self.node(PRELUDE + r"""
const sent = [];
let reply = [200, '{"trackId":3,"uuid":"u","onDeck":false}'];
class XMLHttpRequest { open(m, u) { this.url = u; } send() { sent.push(this.url); this.readyState = 4; [this.status, this.responseText] = reply; this.onreadystatechange(); } }
""" + present_functions(MINE) + r"""
idle();
decks[1] = {loaded: true, loading: false, uri: 'streaming://TIDAL/Track/5', id: ''};
decks[2] = {loaded: true, loading: false, uri: 'file:///media/USB/a.flac', id: ''};
decks[3] = {loaded: false, loading: false, uri: 'streaming://TIDAL/Track/6', id: ''};
const got = [];
scStreamedCopy('streaming://TIDAL/Track/9', c => got.push(c));
assert.equal(sent[0], 'http://127.0.0.1:8080/v1/enginex/stems/streamed?uri=' + encodeURIComponent('streaming://TIDAL/Track/9') + '&deck=' + encodeURIComponent('streaming://TIDAL/Track/5'));
assert.equal(got[0].trackId, 3);
for (reply of [[404, 'not found'], [503, '{"trackId":3,"uuid":"u"}'], [200, 'junk'], [200, '{}']]) scStreamedCopy('x', c => got.push(c));
assert.deepEqual(got.slice(1), [null, null, null, null]);
""")


def swipe(side):
    """The expressions and the trigger of one side's swipe, as the pack builds them."""
    edits = bp.edits(False)
    path = next(p for p in edits if p.endswith("Swipe%sItem.qml" % side))
    joined = "".join(new for _, new in edits[path])
    lines = dict(re.findall(r"readonly property (?:bool|string|list<\w+>) (scStem|scStemsRow|scServiceStems|scStemLabel|actionLabels|actionCommitMessages|actionColors): (.*)", joined))
    start = joined.index("        if (actionIndex < %sActions.length && " % side.lower())
    body = joined[start:joined.index("        } else if (scDeck > 0 && ", start)] + "        }\n"
    return lines, body


@unittest.skipUnless(shutil.which("node"), "Node is required")
class ServiceStemsListSwipeTest(unittest.TestCase):
    """The swipe in a service's own Stems list: to the right, Delete Stems stands where "Stems" would only queue the song again."""

    HARNESS = r"""
const {lines, body, left} = JSON.parse(require('node:fs').readFileSync(0, 'utf8'));
const assert = require('node:assert/strict');
const Style = {systemBlue01Color: 'blue', systemRed01Color: 'red'};
const CollectionCategoryOfflineLibrary = 'offline';
const Planck = {librarianController: {devicesController: {isCurrentDeviceNetworkDrive: false}, collectionController: {getTrackUrisFromUniversalIds: () => ''},
  stemsQueueManager: {startRenderTracks: () => calls.push('render')}}};
let calls = [], scStemBusy = false, textCommitValid = '', listPath = '';
const root = {scUiLoaded: true, scScope: 'deezer', scTidalLoggedIn: false, scT: s => s, scSwipeDeck: () => 0,
  scInServiceStems: () => /(^|\x01)enginex-stems-[^\x01]*$/.test(listPath),
  scOfficialUri: id => 'streaming://TIDAL/Track/' + id, scReStreamed: uri => calls.push('delete ' + uri), scReRoute: () => { calls.push('local'); return true; },
  scStemStream: () => { calls.push('queue'); return true; }, scStemOfficial: () => { calls.push('official'); return true; }, scReNotice: () => {}};
const scOfficialRow = () => false, scStockStreamRow = () => false, scRowStreamUri = () => '';
const trackList = {isStemsList: false, currentCollection: 'StreamingPlaylists', currentCollectionCategory: 'Streaming'};
const scDeck = 0, scLabel = s => s;
function run(stemmed, path) {
  calls = []; listPath = path;
  const row = {index: 0, isStreamingTrack: true, streamingProviderName: '', scStreamStem: stemmed ? '' : undefined, stemState: 0, absolutePath: '',
    modelData: {trackId: 7, song: 'S', uri: 'streaming://TIDAL/Track/7', stems: 0}};
  const leftActions = [{display: {label: 'Deck 1', commitMessage: 'Deck 1', color: 'g'}, trigger: () => calls.push('load')}];
  const rightActions = leftActions;
  const scServiceStems = lines.scServiceStems ? eval(lines.scServiceStems) : undefined; // the left side has none
  const scStem = eval(lines.scStem), scStemsRow = eval(lines.scStemsRow);
  const scStemLabel = eval(lines.scStemLabel);
  const labels = eval(lines.actionLabels), messages = eval(lines.actionCommitMessages), colors = eval(lines.actionColors);
  const actionCommitMessages = messages, actionIndex = labels.length - 1;
  eval(body);
  return {labels, colors, calls, message: textCommitValid};
}
let r = run(true, 'Collection\x01My Playlists\x01enginex-stems-deezer');
if (left) {
  assert.deepEqual(r.labels, ['Deck 1', 'Stems']); assert.ok(!r.calls.some(c => c.startsWith('delete')));
} else {
  assert.deepEqual(r.labels, ['Deck 1', 'Delete Stems']);
  assert.deepEqual(r.colors, ['g', 'red']);
  assert.deepEqual(r.calls, ['delete streaming://TIDAL/Track/7'], 'the question, and nothing is queued or made');
  assert.equal(r.message, 'Delete Stems');
  assert.deepEqual(run(true, 'Collection\x01My Playlists\x01enginex-stems-jellyfin-3').labels, ['Deck 1', 'Delete Stems']);
}
for (const [stemmed, path] of [[false, 'Collection\x01My Playlists\x01enginex-stems-deezer'], [true, 'Collection\x01My Playlists\x01Stems'], [true, 'Collection\x01My Playlists\x01Mock Chart'], [true, 'Collection\x01Stems of 2020'], [true, '']]) {
  r = run(stemmed, path);
  assert.deepEqual(r.labels, ['Deck 1', 'Stems'], stemmed + ' ' + path);
  assert.deepEqual(r.colors, ['g', 'blue']);
  assert.ok(!r.calls.some(c => c.startsWith('delete')), r.calls.join());
}
"""

    def test_delete_stems_stands_to_the_right_of_a_stemmed_row_of_that_list_only(self):
        for side in ("Left", "Right"):
            with self.subTest(side=side):
                lines, body = swipe(side)
                self.assertEqual("scServiceStems" in lines, side == "Right")
                res = subprocess.run(["node", "-e", self.HARNESS], input=json.dumps({"lines": lines, "body": body, "left": side == "Left"}),
                                     capture_output=True, text=True)
                self.assertEqual(res.returncode, 0, res.stderr[-3000:])

    def test_the_list_is_known_by_the_playlist_on_the_screen(self):
        script = ("const assert = require('node:assert/strict');\nlet scStreamingLists = null;\n" + present_functions(["scInServiceStems"]) + r"""
assert.equal(scInServiceStems(), false);
for (const [path, want] of [['Collection\x01My Playlists\x01enginex-stems-tidal', true], ['Collection\x01enginex-stems-deezer', true], ['Collection\x01My Playlists\x01Stems', false],
  ['Collection\x01My Playlists\x01Old enginex-stems-x', false], ['Collection\x01My Playlists\x01enginex-stems-deezer\x01More', false], ['Collection\x01My Playlists', false], ['', false]]) {
  scStreamingLists = {currentListPath: path};
  assert.equal(scInServiceStems(), want, path);
}
""")
        res = subprocess.run(["node", "-"], input=script, capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr[-3000:])


class StreamedDeleteStemsPackTest(unittest.TestCase):
    def test_the_screen_asks_again_after_a_delete_and_after_new_stems(self):
        src = block("property string scStemsStream")
        for part in ("function onScStreamedDeletedChanged()", "function onScStreamStemsChanged()", "function onCurrentModelIndexChanged()",
                     "function onVisibleChanged()", "scStemsStreamSoon"):
            self.assertIn(part, src)
        self.assertIn("property int scStreamedDeleted", bp.SERVICES_MAIN)

    def test_the_new_question_has_its_own_address(self):
        self.assertTrue(any("stems/streamed" in group for group in bp.WAITING))


if __name__ == "__main__":
    unittest.main()
