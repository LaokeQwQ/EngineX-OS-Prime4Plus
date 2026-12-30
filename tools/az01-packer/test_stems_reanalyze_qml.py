"""Deck-side "analyze again" for Stems (lane stems-reanalyze).

Tapping Stems on a track that already has them used to do nothing. The deck now asks, then uses Engine's own
removeStemsFromDrive -> tracksRemoved -> startRenderTracks for that one track. These tests run the generated QML
functions (extracted from tools/ui-mod/build_packs.py) in Node against mocks of Engine's properties, prompts and queue.
"""
import os
import re
import shutil
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

REPO = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(REPO / "tools/ui-mod"))
import build_packs as bp  # noqa: E402
import legacy_names as legacy  # noqa: E402

BUILD_PACKS = REPO / "tools/ui-mod/build_packs.py"
QRC_540 = Path(os.environ.get("ENGINEX_QRC", str(Path(legacy.LAB) / "5.4.0" / "qrc")))
FUNCS = ["scReUri", "scReNorm", "scReParse", "scStemOriginOf", "scRePin", "scReSame", "scReQueueMatches", "scReEsc", "scReQueueLog", "scReChanged",
         "scReOccupancy", "scReNotice", "scReRoute", "scReCheck", "scReAsk",
         "scReConfirm", "scReBegin", "scReRemoved", "scReRenderFailed", "scReQueued", "scReRenderConfirmed", "scReRenderLate",
         "scStemOriginFetch", "scReWarning", "scReStartRender", "scReVerified", "scReJobState", "scReFinishRemoval"]


def extract_fn(src, name):
    m = re.search(rf"\tfunction {re.escape(name)}\([^\)]*\) \{{", src)
    assert m is not None, f"missing function {name}"
    depth, i = 0, m.end() - 1
    while i < len(src):
        if src[i] == "{":
            depth += 1
        elif src[i] == "}":
            depth -= 1
            if depth == 0:
                return src[m.start():i + 1]
        i += 1
    raise AssertionError(f"unterminated function {name}")


def timer_body(src):
    m = re.search(r"id: scReTimeout\n\t\tinterval: (\d+)\n\t\tonTriggered: \{\n(.*?)\n\t\t\}\n", src, re.S)
    assert m is not None, "missing scReTimeout timer"
    return m.group(2)


def present_functions(names, src=None):
    """The listed functions that exist in the pack source: a test of a newer function then fails on its assertions, not on a
    missing name, when it runs against older production code."""
    src = bp.SERVICES_MAIN if src is None else src
    return "\n".join(extract_fn(src, f) for f in names if re.search(rf"\tfunction {re.escape(f)}\(", src))


PRELUDE = r"""
const assert = require('node:assert/strict');
const Prompt = {Info: 1, Warning: 2, Ok: 4, RejectRole: 10, AcceptRole: 12};
let scReFlow = null, scReFlowPin = null;
let scPerfBlocksOptional = false;   // root property: Performance Mode Standard, nothing paused (scReRoute checks it first)
let scReRender = null, scReAsking = '', scReAskSeq = 0, scReOpenAt = {}, scReStaleUid = '';
let timerArmed = false, renderTimerArmed = false;
const scReTimeout = {restart() { timerArmed = true; }, stop() { timerArmed = false; }};
const scReRenderTimeout = {restart() { renderTimerArmed = true; }, stop() { renderTimerArmed = false; }};
const dropped = [];        // prompt ids dropped before a new post
const log = [];            // queue calls, in order
const prompts = [];        // posted prompts
const decks = {};          // d -> {loaded, loading, uri, id}; a missing deck has no properties
let listed = [1, 2];
let rowUri = 'file:///media/USB/Music/Song.flac';
let rowDb = 'file:///x/m.db', rowUuid = 'u';   // where Engine says the track's library is, and its database UUID
let removeThrows = false, renderThrows = false;
function prop(v) { return {translator: {state: !!v, string: String(v === undefined ? '' : v)}}; }
const Planck = {
  getProperty(path) {
    const m = /^\/Engine\/Deck(\d)\/Track\/(\w+)$/.exec(path);
    const d = m && decks[m[1]];
    if (!d) return null;
    const k = m[2];
    if (k === 'SongLoaded') return prop(d.loaded);
    if (k === 'SongLoading') return prop(d.loading);
    if (k === 'TrackUri') return {translator: {string: d.uri}};
    if (k === 'TrackNetworkPath') return {translator: {string: d.net}};
    if (k === 'TrackId') return {translator: {string: d.id}};
    return null;
  },
  librarianController: {collectionController: {
    getTrackUrisFromUniversalIds: ids => rowUri ? (rowDb + '?databaseUuid=' + rowUuid + '&trackId=' + ids[0] + '&uri=' + rowUri + '#' + encodeURIComponent(rowUri)) : ''
  }},
};
const PlanckGUI = {views: {prompts: {drop(id) { dropped.push(id); }, post(msg) {
  const p = {msg, message: '', finished: {connect(fn) { p.cb = fn; }}};
  prompts.push(p);
  return p;
}}}};
const queue = {
  removeStemsFromDrive(ids) { log.push(['remove', ids]); if (removeThrows) throw new Error('boom'); },
  startRenderTracks(ids) { log.push(['render', ids]); if (renderThrows) throw new Error('boom'); },
  continueStemsFileRemoval(v) { log.push(['continue', v]); },
};
const root = {
  // Isolate the native queue state machine. The full player handshake is exercised in test_stems_manager_qml.
  scRePrepare: (u, r, p) => scReBegin(u, r, "", p),
  scStemQueue: queue,
  scDeckList: () => listed,
  scReConfirm: (u, r, p) => scReConfirm(u, r, p),   // the real root passes the question's kind and its pinned track on
};
function scT(s) { return s; }
// Properties of the root in QML: one storage for root.x and x, as there.
Object.assign(root, {scStemOrigin: {}, scStemSrc: {}, scStemSrcVer: 0, scStemSrcEpoch: ''});
for (const k of ['scStemOrigin', 'scStemSrc', 'scStemSrcVer', 'scStemSrcEpoch'])
  Object.defineProperty(globalThis, k, {get: () => root[k], set: v => { root[k] = v; }, configurable: true});
function idle() { for (const d of [1, 2, 3, 4]) decks[d] = {loaded: false, loading: false, uri: '', id: ''}; }
idle();
const row = (stems, extra) => Object.assign({index: 5, stemState: stems, isStreamingTrack: false, streamingProviderName: '',
  modelData: {trackId: 42, stems}}, extra || {});
// A notice has one acknowledgement: Prompt.Ok, or (since Performance Mode's translated buttons) one OK button.
const isNotice = o => o === Prompt.Ok || (Array.isArray(o) && o.length === 1 && o[0].role === Prompt.AcceptRole && o[0].text === 'OK');
const notices = () => prompts.filter(p => isNotice(p.msg.options)).map(p => p.msg.message);
const asks = () => prompts.filter(p => p.msg.id === 'EngineXAnalyzeAgain');
"""


def run_node(body, funcs_src=None):
    src = funcs_src or present_functions(FUNCS)
    script = PRELUDE + src + "\n" + body
    chk = subprocess.run(["node", "--check", "-"], input=script, capture_output=True, text=True)
    assert chk.returncode == 0, chk.stderr
    return subprocess.run(["node", "-"], input=script, capture_output=True, text=True)


@unittest.skipUnless(shutil.which("node"), "Node is required")
class StemsReanalyzeLogicTest(unittest.TestCase):
    def js(self, body):
        res = run_node(body)
        self.assertEqual(res.returncode, 0, res.stderr[-3000:])

    def test_not_analyzed_track_is_left_to_the_stock_path(self):
        self.js(r"""
assert.equal(scReRoute(row(0), false), false);        // no Stems: nothing here, the stock render runs
assert.equal(scReRoute(row(1), false), false);        // queued
assert.equal(scReRoute(row(2), false), false);        // rendering
assert.equal(scReRoute(row(3), 'busy'), 'busy');      // an answered tap stays answered
assert.equal(scReRoute(row(3), true), true);
assert.equal(scReRoute(row(3, {isStreamingTrack: true}), false), false);       // streamed rows keep their own path
assert.equal(scReRoute(row(3, {streamingProviderName: 'TIDAL'}), false), false);
rowUri = 'streaming://TIDAL/Track/9';
assert.equal(scReRoute(row(3), false), false);
assert.deepEqual(log, []); assert.equal(prompts.length, 0); assert.equal(scReFlow, null);
""")

    def test_analyzed_track_asks_and_cancel_does_nothing(self):
        self.js(r"""
assert.equal(scReRoute(row(3), false), true);
assert.equal(asks().length, 1);
assert.deepEqual(log, []);                              // nothing removed before the user confirms
assert.equal(scReFlow, null);
asks()[0].cb(Prompt.RejectRole);
assert.deepEqual(log, []); assert.equal(scReFlow, null); assert.equal(timerArmed, false);
""")

    def test_confirm_removes_then_renders_only_on_the_exact_removed_id(self):
        self.js(r"""
scReRoute(row(3), false);
asks()[0].cb(Prompt.AcceptRole);
assert.deepEqual(log, [['remove', '42']]);
assert.deepEqual(scReFlow, {uid: '42', warned: false});
assert.equal(timerArmed, true);
// Unrelated or partial ids never advance the flow.
for (const ids of [[], [4], [2], [142], [420], ['4'], ['42x'], [43, 41], '42', 42, null, undefined, {length: 1}, [[42]]]) scReRemoved(ids);
assert.deepEqual(log, [['remove', '42']]);
assert.notEqual(scReFlow, null);
scReRemoved([7, 42]);                                   // Engine names this track
assert.deepEqual(log, [['remove', '42'], ['render', '42']]);
assert.equal(scReFlow, null); assert.equal(timerArmed, false);
scReRemoved([42]);                                      // a repeated signal does not render twice
assert.equal(log.filter(c => c[0] === 'render').length, 1);
assert.deepEqual(notices(), []);
""")

    def test_signal_without_a_flow_is_ignored(self):
        self.js(r"""
scReRemoved([42]);
scReWarning();
assert.deepEqual(log, []);
""")

    def test_loaded_on_any_deck_is_refused(self):
        self.js(r"""
const cases = [
  [1, {loaded: true, uri: 'file:///media/USB/Music/Song.flac'}],
  [2, {loaded: true, uri: 'file:///media/USB/Music/Song.flac'}],
  [3, {loaded: true, uri: 'file:///media/USB/Music/Song.flac'}],
  [4, {loaded: true, uri: 'file:///media/USB/Music/Song.flac'}],
  [4, {loaded: true, uri: 'file:///media/USB/Music/Song.flac', id: '7'}],
  [2, {loaded: true, uri: 'file:///media/USB/Music/Other.flac', id: '42'}],   // same local id: refuse
  [2, {loaded: true, uri: 'file%3A%2F%2F%2Fmedia%2FUSB%2FMusic%2FSong.flac'}], // another spelling of the same path
];
for (const [d, st] of cases) {
  idle(); Object.assign(decks[d], st);
  prompts.length = 0;
  assert.equal(scReRoute(row(3), false), true);
  assert.equal(asks().length, 0, JSON.stringify([d, st]));
  assert.equal(notices().length, 1);
  assert.match(notices()[0], /loaded on a deck/);
}
assert.deepEqual(log, []);
// The same refusal after the user confirmed (the track was loaded while the prompt was open).
idle(); prompts.length = 0;
scReRoute(row(3), false);
decks[3].loaded = true; decks[3].uri = 'file:///media/USB/Music/Song.flac';
asks()[0].cb(Prompt.AcceptRole);
assert.deepEqual(log, []); assert.equal(scReFlow, null);
assert.match(notices()[0], /loaded on a deck/);
""")

    def test_loaded_decks_with_only_the_native_network_path(self):
        self.js(r"""
idle(); listed = [1, 3];
rowUri = 'file:///media/USB/Music/Caf%C3%A9%201.flac';
decks[1] = {loaded:true, loading:false, uri:'', net:'net://device/a123/Music/Other.flac'};
decks[2] = {loaded:true, loading:false, uri:'', net:'net://peer/b123/Music/Else.flac'};
assert.equal(scReOccupancy('42'), '');
decks[3] = {loaded:true, loading:false, uri:'', net:'net://player/c123/Music/Cafe\u0301%201.flac'};
assert.equal(scReOccupancy('42'), 'loaded');
for (const net of ['net://device/vol', 'no path', 'net://a/b/../other', 'net://a/b/']) {
  decks[3].net = net;
  assert.equal(scReOccupancy('42'), 'unknown', net);
}
rowUri = 'file:///data/music/sample1.wav';
decks[3].net = 'net://11e89023-6723-40ab-bb13-fdcbee75e4ef/c54d975471d04323/music/sample1.wav';
assert.equal(scReOccupancy('42'), 'loaded');
decks[3].net = 'net://device/vol/music/sample2.wav';
assert.equal(scReOccupancy('42'), '');
decks[3].loading = true;
assert.equal(scReOccupancy('42'), 'unknown');
""")

    def test_unknown_deck_state_fails_closed(self):
        self.js(r"""
const bad = [
  () => { delete decks[1]; },                                   // a listed deck without properties
  () => { decks[2].loading = true; },                           // a deck mid-load
  () => { decks[2].loaded = true; decks[2].uri = ''; },         // loaded, identity unreadable
  () => { rowUri = ''; },                                       // this track's own path cannot be read
  () => { listed = [1, 3]; delete decks[3]; },                  // four-deck role
];
for (const f of bad) {
  idle(); listed = [1, 2]; rowUri = 'file:///media/USB/Music/Song.flac';
  f();
  prompts.length = 0;
  assert.equal(scReRoute(row(3), false), true);
  assert.equal(asks().length, 0);
  assert.match(notices()[0], /unknown/);
}
assert.deepEqual(log, []);
// A deck the unit does not have reads as idle; another track loaded there is fine.
idle(); listed = [1, 2]; rowUri = 'file:///media/USB/Music/Song.flac'; delete decks[3]; delete decks[4];
decks[1].loaded = true; decks[1].uri = 'file:///media/USB/Music/Other.flac'; decks[1].id = '9';
prompts.length = 0;
assert.equal(scReRoute(row(3), false), true);
assert.equal(asks().length, 1);
""")

    def test_timeout_only_ends_with_a_message_and_never_renders(self):
        body = timer_body(bp.SERVICES_MAIN)
        self.assertNotIn("startRenderTracks", body)
        self.assertNotIn("scReRemoved", body)
        self.js(r"""
scReRoute(row(3), false); asks()[0].cb(Prompt.AcceptRole);
// root.scReNotice / scReFlow are properties of the QML root: bridge them to the globals.
const bridge = {get scReFlow() { return scReFlow; }, set scReFlow(v) { scReFlow = v; }, scReNotice};
(function() { const root = bridge; %s })();
""".replace("%s", body) + r"""
assert.equal(scReFlow, null);
assert.deepEqual(log, [['remove', '42']]);              // no render
assert.match(notices()[0], /did not finish/);
scReRemoved([42]);                                      // Engine answering late changes nothing
assert.deepEqual(log, [['remove', '42']]);
""")

    def test_removal_warning_is_accepted_only_for_this_flows_own_removal(self):
        self.js(r"""
scReWarning();                                          // nothing pending: someone else's removal
assert.deepEqual(log, []);
scReRoute(row(3), false); asks()[0].cb(Prompt.AcceptRole);
scReWarning(); scReWarning();                           // once per flow
assert.deepEqual(log, [['remove', '42'], ['continue', true]]);
scReRemoved([42]);
scReWarning();                                          // flow over: not accepted
assert.equal(log.filter(c => c[0] === 'continue').length, 1);
""")

    def test_render_that_cannot_start_leaves_a_plain_not_analyzed_track(self):
        self.js(r"""
scReRoute(row(3), false); asks()[0].cb(Prompt.AcceptRole);
renderThrows = true;
scReRemoved([42]);
assert.equal(scReFlow, null); assert.equal(timerArmed, false);
assert.match(notices().pop(), /could not start\. The track keeps its old Stems/);
// Engine's own state is now "no Stems": the next tap is the stock path.
assert.equal(scReRoute(row(0), false), false);
// The track was loaded on a deck between removal and render: no render, same message.
renderThrows = false; log.length = 0; prompts.length = 0;
scReRoute(row(3), false); asks()[0].cb(Prompt.AcceptRole);
decks[1].loaded = true; decks[1].uri = 'file:///media/USB/Music/Song.flac';
scReRemoved([42]);
assert.deepEqual(log, [['remove', '42']]);
assert.match(notices().pop(), /could not start/);
// A removal call that throws ends the flow at once.
idle(); log.length = 0; prompts.length = 0; removeThrows = true;
scReRoute(row(3), false); asks()[0].cb(Prompt.AcceptRole);
assert.equal(scReFlow, null); assert.equal(timerArmed, false);
assert.match(notices().pop(), /did not finish/);
""")

    def test_second_tap_while_a_flow_runs_is_refused(self):
        self.js(r"""
scReRoute(row(3), false); asks()[0].cb(Prompt.AcceptRole);
prompts.length = 0;
assert.equal(scReRoute(row(3, {modelData: {trackId: 43, stems: 3}}), false), true);
assert.equal(asks().length, 0);
assert.match(notices()[0], /already running/);
assert.deepEqual(log, [['remove', '42']]);
// A removal naming only the other track does not finish this one.
scReRemoved([43]);
assert.deepEqual(log, [['remove', '42']]);
assert.deepEqual(scReFlow, {uid: '42', warned: false});
""")

    def test_missing_native_api_is_refused_not_ignored(self):
        self.js(r"""
delete queue.removeStemsFromDrive;
assert.equal(scReRoute(row(3), false), true);
assert.equal(asks().length, 0);
assert.match(notices()[0], /not available/);
""")

    def test_every_new_string_is_translated_in_all_languages(self):
        keys = set(re.findall(r'scT\("([^"]+)"\)', present_functions(FUNCS)))
        keys |= set(re.findall(r'scReNotice\("([^"]+)"\)', bp.SERVICES_MAIN))
        keys |= set(re.findall(r'(?:p\.message = scT)\("([^"]+)"\)', bp.SERVICES_MAIN))
        self.assertGreaterEqual(len(keys), 9, keys)
        rows = {}
        for line in (REPO / "tools/ui-mod/i18n.tsv").read_text(encoding="utf-8").splitlines():
            parts = line.split("\t")
            if line and not line.startswith("#"):
                rows[parts[0]] = parts[1:]
        for k in keys | {"Analyze Again?", "Analyze Again"}:
            self.assertIn(k, rows, f"i18n.tsv misses {k!r}")
            self.assertEqual(len(rows[k]), 3, k)
            for lang, v in zip(("zh-Hans", "zh-Hant", "es"), rows[k]):
                self.assertTrue(v.strip() and (v != k or k == "Stems"), f"{k!r} untranslated in {lang}")

    def test_swipe_edit_wraps_only_the_stems_answer(self):
        src = BUILD_PACKS.read_text(encoding="utf-8")
        self.assertIn("const scReAsked = !scStemmed && !!root.scReRoute && !!root.scReRoute(row, false)", src)
        self.assertEqual(src.count("root.scReRoute(row, false)"), 1)  # the one swipe call site
        self.assertNotIn("EngineXManageStems", src)  # lane D's manager prompt is not part of this


@unittest.skipUnless(shutil.which("node"), "Node is required")
class StemsReanalyzeFixRoundTest(unittest.TestCase):
    """Fix round after the QA verdict (S2, S5, S8, S9, S10 and the small batch): every interruption ends with a message,
    the decks are looked at again right before Engine deletes, unreadable values are not idle."""

    def js(self, body):
        res = run_node(body)
        self.assertEqual(res.returncode, 0, res.stderr[-3000:])

    def test_S2a_occupancy_lookup_that_throws_after_the_removal_is_not_silent(self):
        self.js(r"""
scReRoute(row(3), false); asks()[0].cb(Prompt.AcceptRole);
Planck.librarianController.collectionController.getTrackUrisFromUniversalIds = () => { throw new Error('collection gone'); };
scReRemoved([42]);                                      // must not throw out of the signal handler
assert.deepEqual(log, [['remove', '42']]);              // nothing rendered
assert.equal(scReFlow, null); assert.equal(timerArmed, false); assert.equal(renderTimerArmed, false);
assert.match(notices().pop(), /could not start\. The track keeps its old Stems/);
""")

    def test_S2b_render_the_engine_refuses_without_naming_a_track_ends_with_a_message(self):
        self.js(r"""
scReRoute(row(3), false); asks()[0].cb(Prompt.AcceptRole);
scReRemoved([42]);
assert.deepEqual(log, [['remove', '42'], ['render', '42']]);
assert.equal(renderTimerArmed, true);                   // startRenderTracks returned: wait for Engine to name the track
assert.deepEqual(notices(), []);
scReQueued('/data/AppDataUser/AIR Music Technology/Engine/Engine Library/43 u');   // another track's job: not ours
assert.equal(renderTimerArmed, true);
scReQueued('/data/AppDataUser/AIR Music Technology/Engine/Engine Library/142 u'); // a longer id is another track
scReQueued('/data/AppDataUser/AIR Music Technology/Engine/Engine Library/42x u');
assert.equal(renderTimerArmed, true);
scReRenderLate();                                       // 10 s without Engine naming the track (the timer fired)
assert.equal(scReRender, null);
assert.equal(notices().length, 1);
assert.match(notices()[0], /could not start\. The track keeps its old Stems/);
scReRenderLate(); scReQueued('lib/42 u');               // late repeats change nothing
assert.equal(notices().length, 1);
""")

    def test_S2c_engine_naming_the_exact_track_confirms_the_render_without_a_notice(self):
        self.js(r"""
rowDb = 'file:///media/USB/Engine%20Library/Database2/m.db'; rowUuid = '0a1b2c3d';   // the track is on the USB stick
scReRoute(row(3), false); asks()[0].cb(Prompt.AcceptRole);
scReRemoved([42]);
scReQueued('/media/USB/Engine Library/42 0a1b2c3d');    // a USB library: the same shape
assert.equal(renderTimerArmed, false); assert.equal(scReRender, null);
scReRenderLate();                                       // the stopped timer never fires; a stray call is harmless
assert.deepEqual(notices(), []);
// Engine may name the track inside startRenderTracks itself.
idle(); log.length = 0; prompts.length = 0;
queue.startRenderTracks = id => { log.push(['render', id]); scReQueued('/media/USB/Engine Library/' + id + ' 0a1b2c3d'); };
scReRoute(row(3), false); asks()[0].cb(Prompt.AcceptRole);
scReRemoved([42]);
assert.deepEqual(log, [['remove', '42'], ['render', '42']]);
assert.equal(renderTimerArmed, false); assert.equal(scReRender, null);
assert.deepEqual(notices(), []);
""")

    def test_S2d_a_render_waiting_for_engine_blocks_the_next_flow(self):
        self.js(r"""
scReRoute(row(3), false); asks()[0].cb(Prompt.AcceptRole);
scReRemoved([42]);                                      // render started, not confirmed yet
prompts.length = 0;
assert.equal(scReRoute(row(3, {modelData: {trackId: 43, stems: 3}}), false), true);
assert.equal(asks().length, 0);
assert.match(notices()[0], /already running/);
""")

    def test_S2e_render_call_that_throws_still_says_so_and_stops_the_timer(self):
        self.js(r"""
scReRoute(row(3), false); asks()[0].cb(Prompt.AcceptRole);
renderThrows = true;
scReRemoved([42]);
assert.equal(renderTimerArmed, false); assert.equal(scReRender, null);
assert.match(notices().pop(), /could not start/);
""")

    def test_S5_warning_is_declined_when_a_deck_loaded_the_track_meanwhile(self):
        self.js(r"""
scReRoute(row(3), false); asks()[0].cb(Prompt.AcceptRole);
decks[1].loaded = true; decks[1].uri = 'file:///media/USB/Music/Song.flac';   // loaded after the removal was asked
scReWarning();
assert.deepEqual(log, [['remove', '42'], ['continue', false]]);               // never continue(true)
assert.equal(scReFlow, null); assert.equal(timerArmed, false);
assert.match(notices().pop(), /loaded on a deck/);
scReRemoved([42]);                                                            // a late answer starts nothing
assert.equal(log.filter(c => c[0] === 'render').length, 0);
// An unreadable deck state is declined too.
idle(); log.length = 0; prompts.length = 0;
scReRoute(row(3), false); asks()[0].cb(Prompt.AcceptRole);
decks[2].loading = true;
scReWarning();
assert.deepEqual(log, [['remove', '42'], ['continue', false]]);
assert.match(notices().pop(), /unknown/);
// A lookup that throws is declined as unknown.
idle(); log.length = 0; prompts.length = 0;
scReRoute(row(3), false); asks()[0].cb(Prompt.AcceptRole);
Planck.librarianController.collectionController.getTrackUrisFromUniversalIds = () => { throw new Error('gone'); };
scReWarning();
assert.deepEqual(log, [['remove', '42'], ['continue', false]]);
""")

    def test_S8_unreadable_deck_values_are_not_idle(self):
        self.js(r"""
Planck.getProperty = path => {
  const m = /^\/Engine\/Deck(\d)\/Track\/(\w+)$/.exec(path);
  if (!m) return null;
  if (m[1] === '2' && m[2] === 'SongLoaded') return {translator: {state: undefined, string: ''}};
  if (m[2] === 'SongLoaded' || m[2] === 'SongLoading') return {translator: {state: false, string: ''}};
  return null;
};
assert.equal(scReOccupancy('42'), 'unknown');
Planck.getProperty = path => /SongLoading$/.test(path) ? {translator: {state: 'false', string: ''}} : {translator: {state: false, string: ''}};
assert.equal(scReOccupancy('42'), 'unknown');           // a string is not a boolean
""")

    def test_S9_a_string_or_scalar_is_not_a_removal_list(self):
        self.js(r"""
scReBegin('1', true, '');
scReRemoved('912');                                     // one character of the string is not the id
scReRemoved(1);
assert.deepEqual(log, [['remove', '1']]);
assert.notEqual(scReFlow, null);
scReRemoved([1]);                                       // the real signal's shape
assert.deepEqual(log, [['remove', '1'], ['render', '1']]);
""")

    def test_S10_deck_uri_spellings_compare_as_the_same_file(self):
        self.js(r"""
const nfc = 'file:///media/USB/Music/Caf\u00e9.flac', nfd = 'file:///media/USB/Music/Cafe\u0301.flac';
assert.notEqual(nfc, nfd);
rowUri = nfc;                                                                   // the library line: NFC
decks[1] = {loaded: true, loading: false, uri: nfd, id: '7'};                   // the deck: NFD
assert.equal(scReOccupancy('42'), 'loaded', 'NFD deck uri against NFC library uri');
decks[1].uri = nfc + '\r';                                                      // a trailing CR
assert.equal(scReOccupancy('42'), 'loaded', 'trailing CR');
decks[1].uri = ' ' + nfd + ' ';
assert.equal(scReOccupancy('42'), 'loaded', 'surrounding blanks');
decks[1].uri = 'file:///media/USB/Music/Other.flac';
assert.equal(scReOccupancy('42'), '');
""")

    def test_small_only_the_newest_prompt_can_start_a_flow(self):
        self.js(r"""
scReRoute(row(3), false);
const first = asks()[0];
scReRoute(row(3, {modelData: {trackId: 43, stems: 3}}), false);
assert.deepEqual(dropped, ['EngineXAnalyzeAgain', 'EngineXAnalyzeAgain']);      // the older prompt is dropped before each post
first.cb(Prompt.AcceptRole);                                                    // the old prompt's accept: not the open question
assert.deepEqual(log, []); assert.equal(scReFlow, null);
asks()[1].cb(Prompt.AcceptRole);
assert.deepEqual(log, [['remove', '43']]);
asks()[1].cb(Prompt.AcceptRole);                                                // a prompt answers once
assert.deepEqual(log, [['remove', '43']]);
// A cancelled prompt leaves nothing armed.
const roots = () => scReAsking;
scReRemoved([43]); scReRenderLate(); idle(); log.length = 0; prompts.length = 0;
scReRoute(row(3), false); asks()[0].cb(Prompt.RejectRole);
assert.equal(roots(), '');
asks()[0].cb(Prompt.AcceptRole);
assert.deepEqual(log, []);
""")

    def test_small_stale_answer_of_a_timed_out_flow_does_not_start_the_next_flows_render(self):
        body = timer_body(bp.SERVICES_MAIN)
        self.js(r"""
scReRoute(row(3), false); asks()[0].cb(Prompt.AcceptRole);
const bridge = {get scReFlow() { return scReFlow; }, set scReFlow(v) { scReFlow = v; }, scReNotice};
(function() { const root = bridge; %s })();                     // flow 1 times out
assert.equal(scReFlow, null);
prompts.length = 0;
scReRoute(row(3), false); asks()[0].cb(Prompt.AcceptRole);      // the user taps again: flow 2, removal #2
assert.equal(log.filter(c => c[0] === 'remove').length, 2);
scReRemoved([42]);                                              // the late answer of removal #1
assert.equal(log.filter(c => c[0] === 'render').length, 0);
assert.notEqual(scReFlow, null);                                // flow 2 is still waiting for its own answer
scReRemoved([42]);                                              // removal #2's answer
assert.equal(log.filter(c => c[0] === 'render').length, 1);
assert.equal(scReFlow, null);
""".replace("%s", body))

    def test_small_a_clean_second_flow_is_not_mistaken_for_a_stale_one(self):
        self.js(r"""
scReRoute(row(3), false); asks()[0].cb(Prompt.AcceptRole);
scReRemoved([42]); scReQueued('lib/42 u');
prompts.length = 0; log.length = 0;
scReRoute(row(3), false); asks()[0].cb(Prompt.AcceptRole);
scReRemoved([42]);                                              // the first answer of a clean flow counts
assert.deepEqual(log, [['remove', '42'], ['render', '42']]);
""")

    def test_small_a_late_answer_with_no_flow_waiting_is_spent_and_does_not_poison_the_retry(self):
        body = timer_body(bp.SERVICES_MAIN)
        self.js(r"""
scReRoute(row(3), false); asks()[0].cb(Prompt.AcceptRole);
const bridge = {get scReFlow() { return scReFlow; }, set scReFlow(v) { scReFlow = v; }, scReNotice};
(function() { const root = bridge; %s })();                     // flow 1 times out: Engine was only slow
assert.equal(scReFlow, null);
scReRemoved([42]);                                              // its answer comes after the timeout, with no flow waiting
assert.equal(log.filter(c => c[0] === 'render').length, 0);     // nothing to run for it
prompts.length = 0;
scReRoute(row(3), false); asks()[0].cb(Prompt.AcceptRole);      // the DJ retries within the minute: flow 2
scReRemoved([42]);                                              // flow 2's own, first answer
assert.equal(log.filter(c => c[0] === 'render').length, 1);     // the render starts: the spent late answer is not waited for
assert.equal(scReFlow, null);
""".replace("%s", body))

    def test_small_tapping_the_same_track_again_keeps_the_newest_prompt_alive(self):
        self.js(r"""
scReRoute(row(3), false);
const first = asks()[0];
scReRoute(row(3), false);                                       // the DJ taps the same track again: the first prompt is dropped
const second = asks()[1];
assert.deepEqual(dropped, ['EngineXAnalyzeAgain', 'EngineXAnalyzeAgain']);
first.cb(Prompt.RejectRole);                                    // Engine reports the dropped prompt as finished, late
second.cb(Prompt.AcceptRole);                                   // the newest prompt's accept must still start the flow
assert.deepEqual(log, [['remove', '42']]);
assert.notEqual(scReFlow, null);
""")

    def test_small_spanish_eject_text_has_no_typo(self):
        text = (REPO / "tools/ui-mod/i18n.tsv").read_text(encoding="utf-8")
        self.assertNotIn("Exprúlsala", text)
        self.assertIn("Expúlsala", text)


@unittest.skipUnless(shutil.which("node"), "Node is required")
class StemsReanalyzeBuiltQmlTest(unittest.TestCase):
    def test_built_swipe_commit_keeps_the_stock_path_for_unanalyzed_tracks(self):
        if not QRC_540.is_dir():
            self.skipTest(f"{QRC_540} not found")
        with tempfile.TemporaryDirectory() as tmp:
            out = Path(tmp) / "packs"
            built = subprocess.run([sys.executable, "-I", str(BUILD_PACKS), "--qrc", str(QRC_540), "--out", str(out)],
                                   capture_output=True, text=True)
            self.assertEqual(built.returncode, 0, built.stderr[-2000:])
            for side in ("Left", "Right"):
                qml = (out / "en/Skins/Embedded/Views/BrowseView/Components/Components" / f"Swipe{side}Item.qml").read_text(encoding="utf-8")
                self.assertIn("root.scReRoute(row, false)", qml)
            qml = (out / "en/Skins/Embedded/Views/BrowseView/Components/Components/SwipeLeftItem.qml").read_text(encoding="utf-8")
            commit = qml.split("onCommit: (actionIndex, viaButton) => {", 1)[1].split("swipedLeft(", 1)[0]
            body = r"""
const trackList = {pCurrentIndex: {translator: {unnormalized: -1}}};
let scStemBusy = false, textCommitValid = '';
const scDeck = 0;
const scStemsRow = false;                   // an ordinary list row: the Stems list's own actions are not in play
const leftActions = [{display: {label: 'Prepare', commitMessage: 'p'}, trigger: i => log.push(['stock', i])}];
const actionCommitMessages = ['p', 'Stems'];
const streamCalls = [];
root.scStemStream = id => { streamCalls.push(id); return false; };
root.scReRoute = (r, base) => scReRoute(r, base);
Planck.librarianController.stemsQueueManager = queue;
function tap(row) { %s }
// Not analyzed: Engine's own render for the track, no prompt, no removal (byte-for-byte the stock calls).
const actionIndex = 1;
tap(row(0));
assert.deepEqual(streamCalls, [42]);
assert.deepEqual(log, [['render', '42']]);
assert.equal(prompts.length, 0);
// Analyzed: no render, no removal until confirmed; a prompt is shown.
log.length = 0; streamCalls.length = 0;
tap(row(3));
assert.deepEqual(log, []);
assert.equal(asks().length, 1);
asks()[0].cb(Prompt.AcceptRole);
assert.deepEqual(log, [['remove', '42']]);
""" % commit
            res = run_node(body)
            self.assertEqual(res.returncode, 0, (res.stderr or res.stdout)[-3000:])


if __name__ == "__main__":
    unittest.main()
