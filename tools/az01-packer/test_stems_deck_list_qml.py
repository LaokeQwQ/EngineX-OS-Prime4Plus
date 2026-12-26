"""Player-side Stems (lane deck-stems): Analyze Again and Delete Stems in the player's own Stems list, the Stems Processing
setting repeated in Profile -> Library, and the small "which model made these Stems" label on every stemmed row.

The generated QML functions are extracted from tools/ui-mod/build_packs.py and run in Node against the same Engine mocks as
test_stems_reanalyze_qml.py, so these tests check behaviour, not source text, wherever a behaviour exists.
"""
import re
import shutil
import subprocess
import unittest
from pathlib import Path

from test_stems_reanalyze_qml import FUNCS as RE_FUNCS, PRELUDE, REPO, bp, extract_fn, present_functions, timer_body  # noqa: E402  (puts tools/ui-mod on sys.path)

I18N = REPO / "tools/ui-mod/i18n.tsv"
SWIPE = "Views/BrowseView/Components/Components/Swipe{}Item.qml"


def i18n_rows():
    rows = {}
    for line in I18N.read_text(encoding="utf-8").splitlines():
        parts = line.split("\t")
        if line and not line.startswith("#"):
            rows[parts[0]] = parts[1:]
    return rows


def run_js(funcs, body, extra=""):
    src = present_functions(funcs)
    script = PRELUDE + extra + src + "\n" + body
    chk = subprocess.run(["node", "--check", "-"], input=script, capture_output=True, text=True)
    assert chk.returncode == 0, chk.stderr
    return subprocess.run(["node", "-"], input=script, capture_output=True, text=True)


DELETE_PRELUDE = r"""
root.scReConfirm = (u, r, p) => scReConfirm(u, r, p);   // the real root passes the question's kind and its pinned track on
const asksDeleteRow = () => scReRoute(row(3), false, false);
"""


@unittest.skipUnless(shutil.which("node"), "Node is required")
class DeleteStemsFlowTest(unittest.TestCase):
    """Delete Stems from the Stems list: the same flow and guards as Analyze Again, without the render."""

    def js(self, body, timer=False):
        extra = DELETE_PRELUDE
        if timer:
            extra += "const scReTimeoutBody = function(root) { const scReFlow = root.scReFlow; " + "};\n"
        res = run_js(RE_FUNCS, body, extra)
        self.assertEqual(res.returncode, 0, res.stderr[-3000:])

    def test_delete_asks_its_own_question_and_cancel_removes_nothing(self):
        self.js(r"""
assert.equal(asksDeleteRow(), true);
assert.equal(asks().length, 1);
const q = asks()[0];
assert.equal(q.msg.title, 'Delete Stems?');
assert.deepEqual(q.msg.options.map(o => o.text), ['Cancel', 'Delete Stems']);
assert.equal(q.message, 'Delete the Stems of this track? They are not analyzed again.');
assert.deepEqual(log, []);                              // nothing removed before the DJ accepts
q.cb(Prompt.RejectRole);
assert.deepEqual(log, []); assert.equal(scReFlow, null); assert.equal(timerArmed, false);
assert.deepEqual(notices(), []);
""")

    def test_analyze_again_keeps_its_own_question(self):
        self.js(r"""
scReRoute(row(3), false);                               // the swipe's old call: no third argument
const q = asks()[0];
assert.equal(q.msg.title, 'Analyze Again?');
assert.deepEqual(q.msg.options.map(o => o.text), ['Cancel', 'Analyze Again']);
assert.equal(q.message, 'This track already has Stems. Analyze it again? The old ones are replaced when the new ones are ready.');
q.cb(Prompt.AcceptRole);
assert.deepEqual(scReFlow, {uid: '42', warned: false});  // the deck flow object is unchanged
scReRemoved([42]);
assert.deepEqual(log, [['remove', '42'], ['render', '42']]);
""")

    def test_delete_removes_exactly_this_track_never_renders_and_says_so(self):
        self.js(r"""
asksDeleteRow();
asks()[0].cb(Prompt.AcceptRole);
assert.deepEqual(log, [['remove', '42']]);
assert.deepEqual(scReFlow, {uid: '42', warned: false, render: false});
assert.equal(timerArmed, true);
for (const ids of [[], [4], [2], [142], ['4'], '42', null, undefined, {length: 1}, [[42]], [43, 41]]) scReRemoved(ids);
assert.notEqual(scReFlow, null);                        // an answer for another track never ends this flow
assert.deepEqual(notices(), []);
scReRemoved([7, 42]);                                   // Engine names this track
assert.deepEqual(log, [['remove', '42']]);              // no render, ever
assert.equal(scReFlow, null); assert.equal(scReRender, null); assert.equal(timerArmed, false); assert.equal(renderTimerArmed, false);
assert.deepEqual(notices(), ['The Stems were deleted.']);
const done = prompts.find(p => p.msg.message === 'The Stems were deleted.');
assert.equal(done.msg.type, Prompt.Info);               // good news is not a warning
scReRemoved([42]);                                      // a repeated signal says nothing twice
assert.equal(notices().length, 1);
""")

    def test_delete_is_refused_while_any_deck_holds_the_track(self):
        self.js(r"""
for (const d of [1, 2, 3, 4]) {
  idle(); prompts.length = 0; log.length = 0;
  Object.assign(decks[d], {loaded: true, uri: 'file:///media/USB/Music/Song.flac'});
  assert.equal(asksDeleteRow(), true);
  assert.equal(asks().length, 0);
  assert.deepEqual(notices(), ['This track is loaded on a deck. Eject it from every deck before deleting its Stems.']);
  assert.deepEqual(log, []);
}
// Loaded while the question was open: refused at the accept, nothing removed.
idle(); prompts.length = 0;
asksDeleteRow();
decks[2].loaded = true; decks[2].uri = 'file:///media/USB/Music/Song.flac';
asks()[0].cb(Prompt.AcceptRole);
assert.deepEqual(log, []); assert.equal(scReFlow, null);
assert.match(notices()[0], /before deleting its Stems/);
// An unreadable deck fails closed with the shared message.
idle(); prompts.length = 0;
decks[1].loading = true;
assert.equal(asksDeleteRow(), true);
assert.equal(asks().length, 0);
assert.match(notices()[0], /unknown/);
""")

    def test_delete_is_refused_while_another_removal_runs_or_without_the_queue(self):
        self.js(r"""
asksDeleteRow(); asks()[0].cb(Prompt.AcceptRole);       // one flow in flight
prompts.length = 0;
assert.equal(asksDeleteRow(), true);
assert.deepEqual(notices(), ['Delete Stems is already running. Wait for it to finish.']);
assert.equal(asks().length, 0);
scReFlow = null; prompts.length = 0; log.length = 0;
root.scStemQueue = {};                                  // Engine without a removal call
assert.equal(asksDeleteRow(), true);
assert.deepEqual(notices(), ['Delete Stems is not available.']);
// Delete needs no render call: an Engine with only the removal still deletes.
root.scStemQueue = {removeStemsFromDrive(id) { log.push(['remove', id]); }, continueStemsFileRemoval() {}};
prompts.length = 0;
asksDeleteRow();
assert.equal(asks().length, 1);
asks()[0].cb(Prompt.AcceptRole);
assert.deepEqual(log, [['remove', '42']]);
// Analyze Again still needs both calls.
scReFlow = null; prompts.length = 0; log.length = 0;
assert.equal(scReRoute(row(3), false), true);
assert.deepEqual(notices(), ['Analyze again is not available.']);
""")

    def test_delete_that_cannot_start_or_never_finishes_is_never_silent(self):
        self.js(r"""
removeThrows = true;
asksDeleteRow(); asks()[0].cb(Prompt.AcceptRole);
assert.equal(scReFlow, null); assert.equal(timerArmed, false);
assert.deepEqual(notices(), ['Deleting the Stems did not finish. Check the track in the Stems list.']);
removeThrows = false; prompts.length = 0; log.length = 0;
asksDeleteRow(); asks()[0].cb(Prompt.AcceptRole);
assert.notEqual(scReFlow, null);
""")
        # The 20 s timer says the same thing for a Delete and keeps the Analyze Again text for the other flow.
        body = timer_body(bp.SERVICES_MAIN)
        res = run_js(RE_FUNCS, DELETE_PRELUDE + r"""
const Timerroot = {scMgrReport() { throw new Error('no console request here'); }};
function fire(flow) {
  root.scReFlow = flow; scReFlow = flow;
  prompts.length = 0;
  (function() {
    const root2 = Object.assign(Object.create(root), {scReFlow: flow, scReNotice: scReNotice});
    BODY
  }).call(null);
}
""".replace("BODY", body.replace("root.scReFlow = null", "scReFlow = null").replace("root.", "root2.")) + r"""
fire({uid: '42', warned: false, render: false});
assert.deepEqual(notices(), ['Deleting the Stems did not finish. Check the track in the Stems list.']);
fire({uid: '42', warned: false});
assert.deepEqual(notices(), ['Analyze again did not finish. If the track shows no Stems, tap Stems to analyze it.']);
""")
        self.assertEqual(res.returncode, 0, res.stderr[-3000:])

    def test_native_warning_with_the_track_loaded_meanwhile_is_declined_with_the_delete_text(self):
        self.js(r"""
asksDeleteRow(); asks()[0].cb(Prompt.AcceptRole);
decks[1].loaded = true; decks[1].uri = 'file:///media/USB/Music/Song.flac';
prompts.length = 0;
scReWarning();
assert.deepEqual(log, [['remove', '42'], ['continue', false]]);   // never continue(true)
assert.equal(scReFlow, null); assert.equal(timerArmed, false);
assert.deepEqual(notices(), ['This track is loaded on a deck. Eject it from every deck before deleting its Stems.']);
// With every deck idle the warning is accepted, once.
idle(); log.length = 0; prompts.length = 0;
asksDeleteRow(); asks()[0].cb(Prompt.AcceptRole);
scReWarning(); scReWarning();
assert.deepEqual(log, [['remove', '42'], ['continue', true]]);
""")

    def test_console_delete_still_reports_to_the_console_not_the_screen(self):
        self.js(r"""
const sent = [];
function scMgrReport(id, status, reason) { sent.push([id, status, reason]); }
scReBegin('42', false, 'req-1', scRePin('42'));                 // a console request always comes with its pinned track (issue #8)
assert.deepEqual(scReFlow, {uid: '42', warned: false, render: false, reqId: 'req-1'});
scReRemoved([42]);
assert.deepEqual(sent, [['req-1', 'done', '']]);
assert.deepEqual(notices(), []);                         // the console request has its own end, not a screen notice
""")

    def test_a_question_that_cannot_be_asked_is_said_for_both_kinds_and_removes_nothing(self):
        self.js(r"""
const realPost = PlanckGUI.views.prompts.post;
for (const [render, text] of [[true, 'Analyze again is not available.'], [false, 'Delete Stems is not available.']]) {
  for (const broken of ['throws', 'no-finished']) {
    prompts.length = 0; dropped.length = 0; log.length = 0;
    PlanckGUI.views.prompts.post = function(msg) {
      if (msg.id !== 'EngineXAnalyzeAgain') return realPost(msg);       // the notice itself still works
      if (broken === 'throws') throw new Error('no prompt layer');
      return {msg, message: ''};                                        // a prompt without a finished signal
    };
    assert.equal(scReRoute(row(3), false, render), true, text + broken);
    assert.deepEqual(notices(), [text], text + broken);                 // never silent
    assert.deepEqual(log, [], broken);                                  // nothing removed, nothing rendered
    assert.equal(scReFlow, null); assert.equal(scReAsking, ''); assert.equal(timerArmed, false);
    assert.ok(dropped.length >= 2, 'a half-posted question is taken off the screen: ' + dropped);
  }
}
PlanckGUI.views.prompts.post = realPost;
""")

    def test_the_newest_question_wins_whichever_kind_asked_it(self):
        self.js(r"""
// Delete asked first, then Analyze Again: only the second one's accept starts a flow, and it renders afterwards.
asksDeleteRow();
const first = asks()[0];
scReRoute(row(3), false, true);
const second = asks()[1];
assert.equal(second.msg.title, 'Analyze Again?');
assert.ok(dropped.includes('EngineXAnalyzeAgain'));
first.cb(Prompt.AcceptRole);
assert.deepEqual(log, []); assert.equal(scReFlow, null);                // the dropped question cannot start anything
second.cb(Prompt.AcceptRole);
assert.deepEqual(scReFlow, {uid: '42', warned: false});
scReRemoved([42]);
assert.deepEqual(log, [['remove', '42'], ['render', '42']]);
// Analyze Again asked first, then Delete: the Delete never renders.
idle(); log.length = 0; prompts.length = 0; scReFlow = null; scReRender = null; scReAsking = ''; scReOpenAt = {}; scReStaleUid = '';
scReRoute(row(3), false, true);
const a = asks()[0];
asksDeleteRow();
const d = asks()[1];
a.cb(Prompt.AcceptRole);
assert.deepEqual(log, []); assert.equal(scReFlow, null);
d.cb(Prompt.AcceptRole);
assert.deepEqual(scReFlow, {uid: '42', warned: false, render: false});
scReRemoved([42]);
assert.deepEqual(log, [['remove', '42']]);
assert.equal(scReRender, null);
""")

    def test_every_deck_string_of_this_lane_is_translated_in_all_languages(self):
        funcs = present_functions(RE_FUNCS)
        keys = set(re.findall(r'scReNotice\("([^"\n]+)"(?:, true)?\)', funcs + bp.SERVICES_MAIN))
        keys |= set(re.findall(r'scT\("([^"\n]+)"\)', funcs))
        keys |= {"Delete Stems", "Delete Stems?", "Analyze Again", "Analyze Again?", "The Stems were deleted.", "Stems Processing",
                 "HTDemucs", "Engine", "HPSS", "Deck", "Desktop"}
        keys = {k for k in keys if not k.startswith("EngineX")}
        rows = i18n_rows()
        for text in ("Delete Stems is already running. Wait for it to finish.", "Delete Stems is not available.",
                     "Deleting the Stems did not finish. Check the track in the Stems list.",
                     "This track is loaded on a deck. Eject it from every deck before deleting its Stems.",
                     "Delete the Stems of this track? They are not analyzed again."):
            self.assertIn(text, keys | set(re.findall(r'scT\("([^"\n]+)"\)', funcs)), text)
        self.assertGreaterEqual(len(keys), 14, keys)
        for k in sorted(keys):
            self.assertIn(k, rows, f"i18n.tsv misses {k!r}")
            self.assertEqual(len(rows[k]), 3, k)
            for lang, v in zip(("zh-Hans", "zh-Hant", "es"), rows[k]):
                self.assertTrue(v.strip(), f"{k!r} empty in {lang}")
                if k not in ("Stems", "HTDemucs", "HPSS", "Engine", "Desktop", "Deck"):
                    self.assertNotEqual(v, k, f"{k!r} untranslated in {lang}")
        # Proper names stay; the label words that are ordinary words are translated.
        self.assertEqual(rows["Deck"], ["本机", "本機", "Deck"])
        # The deck's own words for the Stems list are used in the new messages (i18n.tsv: "Stems List").
        for key, row in rows.items():
            if "Stems list" in key:
                self.assertIn("Stems 分轨列表", row[0], key)
                self.assertIn("Stems 分軌列表", row[1], key)
                self.assertIn("lista de Stems", row[2], key)
        self.assertNotIn("Stems Analysis", rows)               # one setting, one name: the Library row is "Stems Processing"


@unittest.skipUnless(shutil.which("node"), "Node is required")
class StemsListSwipeTest(unittest.TestCase):
    """Settings of the built swipe items: a stemmed local row of Engine's Stems list gets Re-analyze (left) and Delete Stems
    (right); every other row keeps what it had."""

    @classmethod
    def setUpClass(cls):
        old = bp.ROOT
        bp.ROOT = "Skins/Embedded/"
        try:
            edits = bp.edits(False)
        finally:
            bp.ROOT = old
        cls.qml = {}
        for side in ("left", "right"):
            cls.qml[side] = "".join(new for _, new in edits["Skins/Embedded/" + SWIPE.format(side.title())])

    def expr(self, side, name):
        m = re.search(r"readonly property [^\n]+? " + name + r": (.*)", self.qml[side])
        self.assertIsNotNone(m, name)
        return m.group(1)

    HARNESS = r"""
const assert = require('node:assert/strict');
const EXPR = EXPRESSIONS;
const STOCK = ['Load Deck 1', 'Prepare List'];
function run(opts = {}) {
  const calls = [];
  const row = {index: 7, modelData: Object.assign({trackId: 42, stems: opts.stems === undefined ? 3 : opts.stems}, opts.uri ? {uri: opts.uri} : {}),
               isStreamingTrack: !!opts.streaming, streamingProviderName: opts.provider || ''};
  const trackList = {isStemsList: opts.stemsList !== false};
  const root = {scT: s => s,
                scReRoute: (r, base, render) => { calls.push(['route', r === row, base, render]); return opts.reroute === undefined ? true : opts.reroute; },
                scStemStream: id => { calls.push(['stream', id]); return opts.stream === undefined ? true : opts.stream; }};
  const Planck = {librarianController: {devicesController: {isCurrentDeviceNetworkDrive: !!opts.link},
                                        stemsQueueManager: {startRenderTracks: id => calls.push(['render', id])},
                                        collectionController: {getTrackUrisFromUniversalIds: () => ''}}};
  const Style = {systemBlue01Color: 'blue', systemRed01Color: 'red'};
  const scDeck = 0;
  let scStemBusy = false;
  const scStem = !!opts.scStem;
  function scLabel(s) { return s; }
  function scStockStreamRow() { return !!opts.stockStream; }
  const actions = (opts.labels || STOCK).map((label, i) => ({display: {label, commitMessage: label, color: 'stock' + i}, trigger: index => calls.push(['stock', i, index])}));
  const SIDEActions = actions;
  const scStemsRow = eval(EXPR.scStemsRow), scStemLabel = eval(EXPR.scStemLabel);
  const labels = eval(EXPR.actionLabels), messages = eval(EXPR.actionCommitMessages), colors = eval(EXPR.actionColors);
  const actionCommitMessages = messages;
  let textCommitValid = '';
  if (opts.commit !== undefined) {
    const actionIndex = opts.commit;
    COMMIT
  }
  return {scStemsRow, labels, messages, colors, calls, textCommitValid};
}
"""

    def script(self, side, body):
        qml = self.qml[side]
        # The edit that replaces the stock trigger line is the whole commit body this lane and the stock-Stems patch share.
        commit = qml[qml.index(f"        if (actionIndex < {side}Actions.length && /stem/i.test("):].split("    textSwipeInvalid:", 1)[0]
        names = ("scStemsRow", "scStemLabel", "actionLabels", "actionCommitMessages", "actionColors")
        exprs = "{" + ", ".join(f"{n}: {self.expr(side, n)!r}" for n in names) + "}"
        h = self.HARNESS.replace("EXPRESSIONS", exprs).replace("SIDEActions", f"{side}Actions").replace("COMMIT", commit)
        h = h.replace("const scStem = !!opts.scStem;", "const scStem = !!opts.scStem;")
        full = h + body
        chk = subprocess.run(["node", "--check", "-"], input=full, capture_output=True, text=True)
        self.assertEqual(chk.returncode, 0, chk.stderr[-1500:])
        return subprocess.run(["node", "-"], input=full, capture_output=True, text=True)

    def test_left_swipe_offers_analyze_again_on_a_stemmed_stems_list_row(self):
        res = self.script("left", r"""
const r = run();
assert.equal(r.scStemsRow, true);
assert.deepEqual(r.labels, [...STOCK, 'Re-analyze']);
assert.deepEqual(r.messages, [...STOCK, 'Re-analyze']);
assert.deepEqual(r.colors, ['stock0', 'stock1', 'blue']);
const c = run({commit: 2});
assert.deepEqual(c.calls, [['route', true, false, true]]);     // asks first (render = true); nothing stock is triggered
assert.equal(c.textCommitValid, 'Re-analyze');
assert.deepEqual(run({commit: 0}).calls, [['stock', 0, 7]]);    // the primary stock actions are untouched
assert.deepEqual(run({commit: 1}).calls, [['stock', 1, 7]]);
""")
        self.assertEqual(res.returncode, 0, res.stderr[-3000:])

    def test_right_swipe_offers_delete_stems_with_a_red_button(self):
        res = self.script("right", r"""
const r = run();
assert.deepEqual(r.labels, [...STOCK, 'Delete Stems']);
assert.deepEqual(r.messages, [...STOCK, 'Delete Stems']);
assert.deepEqual(r.colors, ['stock0', 'stock1', 'red']);
const c = run({commit: 2});
assert.deepEqual(c.calls, [['route', true, false, false]]);    // render = false: Delete never analyzes again
""")
        self.assertEqual(res.returncode, 0, res.stderr[-3000:])

    def test_other_rows_keep_exactly_what_they_had(self):
        for side in ("left", "right"):
            res = self.script(side, r"""
for (const opts of [
  {stems: 0}, {stems: 1}, {stems: 2},                         // not stemmed yet
  {stemsList: false},                                          // an ordinary list: the "Stems" action is the other patch's
  {streaming: true}, {provider: 'TIDAL'},                      // streamed rows
  {uri: 'streaming://TIDAL/Track/9'},                          // a streamed row that shows neither flag, only its address
  {link: true},                                                // the other player's drive over Link
  {labels: [...STOCK, 'Stems']},                               // stock already offers a Stems action
  {labels: [...STOCK, 'Remove Stems']},
]) {
  const r = run(opts);
  assert.equal(r.scStemsRow, false, JSON.stringify(opts));
  assert.deepEqual(r.labels, opts.labels || STOCK, JSON.stringify(opts));
  assert.equal(r.colors.length, (opts.labels || STOCK).length, JSON.stringify(opts));
}
for (const stock of [true, false]) {
  const base = {stemsList: false, labels: stock ? [...STOCK, 'Stems'] : STOCK, scStem: !stock};
  for (const opts of [{}, {stems: 0}, {stems: 2}, {link: true}, {streaming: true}, {provider: 'TIDAL'}, {uri:'streaming://TIDAL/Track/9'}]) {
    const result = run({...base, ...opts});
    const expected = [...STOCK, Object.keys(opts).length ? 'Stems' : 'Re-analyze'];
    assert.deepEqual(result.labels, expected);
    assert.deepEqual(result.messages, expected);
  }
}
""")
            self.assertEqual(res.returncode, 0, f"{side}: {res.stderr[-3000:]}")

    def test_folder_markers_select_the_native_list_on_the_same_drive(self):
        edits = bp.edits(False)
        q = "".join(new for key in edits if key.endswith("/Craylist.qml") for _, new in edits[key])
        self.assertIn("controller.select(scStemsSelection(currentModelIndex, updateIndexOnly)", q)
        fn = re.search(r"    function scStemsSelection\(.*?\n    \}", q, re.S).group(0)
        res = subprocess.run(["node", "-"], input=fn + r"""
const assert = require("node:assert/strict");
const ListsModel = {Stemslist:5}, rootModelIndex = {}, native = ['®©Stems©®',5], ordinary = ['Stems',1];
const rows = [ordinary, native], marker = ['Stems\u2060',5];
const model = {rowCount:p => p === rootModelIndex ? rows.length : 0,
  index:(i,c,p) => p===rootModelIndex && !c ? rows[i] : null,
  data:(idx,r) => idx[r===0 ? 0 : r===11 ? 1 : -1]};
assert.equal(scStemsSelection(marker,false), native);
assert.equal(scStemsSelection(marker,true), marker);
for (const idx of [native, ordinary, ['Stems',5], ['Stems\u2060',1]]) assert.equal(scStemsSelection(idx,false), idx);
rows.pop();
assert.equal(scStemsSelection(marker,false), marker);
""", capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr)

    def test_the_extra_action_never_renders_and_never_takes_the_stock_stream_path(self):
        for side in ("left", "right"):
            res = self.script(side, r"""
for (const reroute of [true, false, undefined]) {
  const c = run({commit: 2, reroute});
  assert.equal(c.calls.filter(x => x[0] === 'render' || x[0] === 'stream').length, 0, 'reroute=' + reroute);   // no render, no stock stream
  assert.equal(c.calls.filter(x => x[0] === 'route').length, 1);                                                // exactly one question
  assert.equal(c.textCommitValid, c.labels[2]);                                                                // the swipe still shows its own label
}
""")
            self.assertEqual(res.returncode, 0, f"{side}: {res.stderr[-3000:]}")

    def test_the_stock_stems_action_keeps_the_stream_render_path(self):
        # The shared branch must still do what it did for the stock Stems action: stream first, ask about a stemmed local
        # track, and render a local track that has no Stems.
        for side in ("left", "right"):
            res = self.script(side, r"""
const base = {scStem: true, stemsList: false, commit: 2};
assert.deepEqual(run({...base}).calls, [['stream', 42]]);                                          // streamed and started: done
assert.deepEqual(run({...base, stream: false}).calls, [['stream', 42], ['route', true, false, undefined]]);   // stemmed local track: asks
assert.deepEqual(run({...base, stream: false, reroute: false}).calls,
                 [['stream', 42], ['route', true, false, undefined], ['render', '42']]);           // not stemmed: Engine renders it
""")
            self.assertEqual(res.returncode, 0, f"{side}: {res.stderr[-3000:]}")

    def test_the_new_action_comes_after_however_many_stock_actions_a_side_has(self):
        for side, label, colour, render in (("left", "Re-analyze", "blue", "true"), ("right", "Delete Stems", "red", "false")):
            res = self.script(side, r"""
const three = ['Load Deck 1', 'Prepare List', 'Add to Playlist'], one = ['Load Deck 1'];
for (const stock of [three, one]) {
  const n = stock.length;
  const r = run({labels: stock});
  assert.deepEqual(r.labels, [...stock, 'LABEL']);
  assert.deepEqual(r.messages, [...stock, 'LABEL']);
  assert.equal(r.colors.length, n + 1);
  assert.equal(r.colors[n], 'COLOUR');
  for (let i = 0; i < n; i++) assert.deepEqual(run({labels: stock, commit: i}).calls, [['stock', i, 7]], 'stock action ' + i);
  assert.deepEqual(run({labels: stock, commit: n}).calls, [['route', true, false, RENDER]]);
}
""".replace("LABEL", label).replace("COLOUR", colour).replace("RENDER", render))
            self.assertEqual(res.returncode, 0, f"{side}: {res.stderr[-3000:]}")

    def test_the_stock_stems_branch_and_its_single_call_site_are_untouched(self):
        for side in ("left", "right"):
            q = self.qml[side]
            self.assertIn('.concat(scStem ? [root.scT(scStemLabel)] : [])', q)
            self.assertIn(".concat(scStem ? [Style.systemBlue01Color] : [])", q)
            self.assertEqual(q.count("root.scReRoute(row, false)"), 1)
            self.assertIn(f"actionIndex >= {side}Actions.length || /stem/i.test(", q)


class StemsProcessingRowInLibraryTest(unittest.TestCase):
    """Profile -> Library -> Stems Processing is the Services row's own setting, under the same name, not a second one."""

    def rows(self, text):
        block = re.search(r'text: "Stems Processing"\n.*?\n\t\t\}', text, re.S)
        return re.search(r"ids: (\[[^\]]*\])", block.group(0)).group(1), re.search(r"values: (\[[^\]]*\])", block.group(0)).group(1)

    def test_same_choices_same_wording_same_property_as_stems_processing(self):
        self.assertEqual(self.rows(bp.STEMS_ANALYSIS_ENTRY), self.rows(bp.QUALITY_ENTRY))
        self.assertIn('root.scCall("stemsTarget=" + ids[index])', bp.STEMS_ANALYSIS_ENTRY)
        self.assertIn("root.scStemsTarget", bp.STEMS_ANALYSIS_ENTRY)
        self.assertIn("EngineX_StemsProcessingLibrary", bp.STEMS_ANALYSIS_ENTRY)
        # Same name in both places: one setting must not read as two (and the docs call it Stems Processing).
        self.assertEqual(bp.STEMS_ANALYSIS_ENTRY.count('text: "Stems Processing"'), 1)
        self.assertEqual(bp.QUALITY_ENTRY.count('text: "Stems Processing"'), 1)
        self.assertNotIn("Stems Analysis", bp.STEMS_ANALYSIS_ENTRY)

    def test_every_choice_is_a_value_the_server_accepts_and_has_four_languages(self):
        ids = re.findall(r'"(\w+)"', self.rows(bp.STEMS_ANALYSIS_ENTRY)[0])
        self.assertEqual(ids, ["official", "auto", "lan", "server", "local"])
        go = (REPO / "pkg/webui/ui_settings.go").read_text(encoding="utf-8")
        self.assertIn('uiStemsTargets   = []string{"official", "auto", "lan", "server", "local"}', go)
        rows = i18n_rows()
        for v in re.findall(r'"([^"]+)"', self.rows(bp.STEMS_ANALYSIS_ENTRY)[1]) + ["Stems Processing"]:
            self.assertIn(v, rows)
            self.assertEqual(len(rows[v]), 3)
            self.assertTrue(all(c.strip() for c in rows[v]), v)

    def test_the_row_sits_next_to_show_stems_list_and_the_lan_line_still_follows_the_list(self):
        old = bp.ROOT
        bp.ROOT = "Skins/Embedded/"
        try:
            edits = bp.edits(False)
        finally:
            bp.ROOT = old
        lib = edits["Skins/Embedded/Views/ControlCenter/Tabs/Preferences/LibraryTabContent.qml"]
        text = "".join(new for _, new in lib)
        self.assertIn('import "Entries/Base" as EntryBase', text)
        stems = text.index("StemsList {},")
        self.assertLess(text.index('text: "Stems Processing"'), stems)           # in front of "Show Stems List"
        self.assertLess(stems, text.index("scLanStemsLine"))
        # The LAN renderer line is still the item right after the list (the AZ04 gate test finds it that way).
        self.assertRegex(text, r"StemsList \{\},\s*Text \{\s*visible:")
        self.assertEqual(text.count('text: "Stems Processing"'), 1)
        # The Services row is still there, unchanged.
        self.assertIn('text: "Stems Processing"', bp.QUALITY_ENTRY)


@unittest.skipUnless(shutil.which("node"), "Node is required")
class StemsSourceLabelTest(unittest.TestCase):
    """The label of each stemmed row reads memory only: one cached map, one Engine lookup per library."""

    FUNCS = ["scStemSrcPoll", "scReNorm", "scReParse", "scStemSlot", "scStemSrcTag", "scStemSrcLabel", "scStemSrcName"]
    EXTRA = r"""
// QML functions read and write these as root properties, plain or as root.x: the same storage here.
root.scStemSrc = {}; root.scStemSrcVer = 0; root.scStemSrcEpoch = ''; root.scStemSlots = {}; root.scStemSrcBusy = false;
for (const k of ['scStemSrc', 'scStemSrcVer', 'scStemSrcEpoch', 'scStemSlots', 'scStemSrcBusy'])
  Object.defineProperty(globalThis, k, {get: () => root[k], set: v => { root[k] = v; }, configurable: true});
let lookups = 0, now = 1000000;
const realNow = Date.now; Date.now = () => now;
const libs = {};                                           // slot -> {uuid, base}
Planck.librarianController.collectionController.getTrackUrisFromUniversalIds = ids => {
  lookups++;
  const id = Number(ids[0]);
  const slot = Math.floor(id / 281474976710656);
  const lib = libs[slot];
  if (!lib) return '';
  return 'file:///x/m.db?databaseUuid=' + lib.uuid.toUpperCase() + '&trackId=' + (id - lib.base) + '&uri=file:///media/x/' + (id - lib.base) + '.mp3#x';
};
libs[0] = {uuid: 'aaaa-internal', base: 0};
libs[1] = {uuid: 'bbbb-usb', base: 281474976710656};
const U = 281474976710656;
const apply = (map, ver) => { root.scStemSrc = map; root.scStemSrcVer = ver; };
// the label function translates through scT and reads these as plain globals
const reqs = [];
function XMLHttpRequest() {
  this.open = (m, u) => { this.m = m; this.u = u; };
  this.send = () => { reqs.push(this); };
  this.reply = (status, text) => { this.readyState = 4; this.status = status; this.responseText = text; this.onreadystatechange(); };
}
const scStemSrcPoll_ = () => scStemSrcPoll();
"""

    def js(self, body):
        res = run_js(self.FUNCS, body, self.EXTRA)
        self.assertEqual(res.returncode, 0, res.stderr[-3000:])

    def test_tags_become_short_names_with_the_model_after_them(self):
        self.js(r"""
apply({'aaaa-internal': {'42': 'htdemucs', '43': 'engine', '44': 'hpss', '45': 'stock', '46': 'desktop', '47': 'htdemucs:ft',
                         '48': 'mystery', '49': 'constructor', '50': '__proto__', '51': 'htdemucs:averyverylongmodelname',
                         '52': 'htdemucs:htdemucs_ft'}}, 1);
assert.equal(scStemSrcLabel('42'), 'HTDemucs');
assert.equal(scStemSrcLabel('43'), 'Engine');
assert.equal(scStemSrcLabel('44'), 'HPSS');
assert.equal(scStemSrcLabel('45'), 'Deck');
assert.equal(scStemSrcLabel('46'), '');                     // #462 item 2: Desktop Stems keep the stock icon with no extra word
assert.equal(scStemSrcLabel('47'), 'HTDemucs ft');
assert.equal(scStemSrcLabel('51'), 'HTDemucs averyveryl');   // a model name is cut to 10 characters
assert.equal(scStemSrcLabel('52'), 'HTDemucs ft');           // #507: the High quality's model, not "HTDemucs htdemucs_f"
for (const id of ['48', '49', '50', '999', '0', '-1', 'abc', '', undefined, null]) assert.equal(scStemSrcLabel(id), '', String(id));
""")

    def test_a_usb_library_is_told_apart_by_its_slot_and_found_by_its_own_track_id(self):
        self.js(r"""
apply({'aaaa-internal': {'42': 'stock'}, 'bbbb-usb': {'42': 'htdemucs', '7': 'engine'}}, 3);
assert.equal(scStemSrcLabel('42'), 'Deck');                     // internal library, track 42
assert.equal(scStemSrcLabel(String(U + 42)), 'HTDemucs');       // USB library, its own track 42
assert.equal(scStemSrcLabel(String(U + 7)), 'Engine');
assert.equal(scStemSrcLabel(String(U + 8)), '');
assert.equal(scStemSrcLabel(String(2 * U + 42)), '');           // a slot Engine does not know
""")

    def test_engine_is_asked_once_per_library_never_per_row(self):
        self.js(r"""
const map = {'aaaa-internal': {}, 'bbbb-usb': {}};
for (let i = 1; i <= 3000; i++) { map['aaaa-internal'][String(i)] = 'stock'; map['bbbb-usb'][String(i)] = 'htdemucs'; }
apply(map, 5);
let hits = 0;
for (let pass = 0; pass < 3; pass++) {                           // scrolling the same rows again and again
  for (let i = 1; i <= 3000; i++) {
    if (scStemSrcLabel(String(i)) === 'Deck') hits++;
    if (scStemSrcLabel(String(U + i)) === 'HTDemucs') hits++;
  }
}
assert.equal(hits, 3 * 6000);
assert.equal(lookups, 2);                                        // one lookup for each of the two libraries, nothing per row
// A new map from the server needs no new lookup either.
apply(map, 6);
scStemSrcLabel('5'); scStemSrcLabel(String(U + 5));
assert.equal(lookups, 2);
""")

    def test_an_unknown_library_is_retried_only_after_thirty_seconds(self):
        self.js(r"""
apply({'cccc-late': {'9': 'hpss'}}, 1);
const lateId = String(2 * U + 9);
assert.equal(scStemSrcLabel(lateId), '');                       // Engine cannot say yet
const first = lookups;
for (let i = 0; i < 50; i++) assert.equal(scStemSrcLabel(lateId), '');
assert.equal(lookups, first);                                    // not asked again for every row
libs[2] = {uuid: 'cccc-late', base: 2 * U};
now += 31000;
assert.equal(scStemSrcLabel(lateId), 'HPSS');                    // asked again later, and now it knows
assert.equal(lookups, first + 1);
""")

    def test_no_label_before_the_server_has_answered(self):
        self.js(r"""
assert.equal(scStemSrcLabel('42'), '');
assert.equal(lookups, 0);                                        // not even a lookup before there is a map
""")

    def test_poll_asks_with_its_version_and_keeps_the_old_map_on_anything_odd(self):
        self.js(r"""
scStemSrcPoll();
assert.equal(reqs.length, 1);
assert.match(reqs[0].u, /^http:\/\/127\.0\.0\.1:8080\/v1\/enginex\/stems\/sources\?since=0$/);
scStemSrcPoll();                                                  // one request at a time
assert.equal(reqs.length, 1);
reqs[0].reply(200, JSON.stringify({version: 0, ready: false, libraries: {}}));   // the server is still scanning
assert.equal(scStemSrcVer, 0); assert.equal(scStemSrcBusy, false);
scStemSrcPoll();
reqs[1].reply(200, JSON.stringify({version: 4, ready: true, libraries: {'aaaa-internal': {'42': 'stock'}}}));
assert.equal(scStemSrcVer, 4);
assert.equal(scStemSrcLabel('42'), 'Deck');
scStemSrcPoll();
assert.match(reqs[2].u, /since=4$/);
reqs[2].reply(204, '');                                           // unchanged: nothing is parsed or replaced
assert.equal(scStemSrcVer, 4); assert.equal(scStemSrcLabel('42'), 'Deck');
for (const [status, text] of [[500, '{}'], [0, ''], [200, 'not json'], [200, '{"ready":true,"version":9}'],
                              [200, '{"ready":true,"version":9,"libraries":"x"}'], [200, '{"ready":"yes","version":9,"libraries":{}}']]) {
  scStemSrcPoll();
  reqs[reqs.length - 1].reply(status, text);
  assert.equal(scStemSrcVer, 4, text); assert.equal(scStemSrcBusy, false, text);
  assert.equal(scStemSrcLabel('42'), 'Deck');
}
scStemSrcPoll();
reqs[reqs.length - 1].reply(200, JSON.stringify({version: 5, ready: true, libraries: {'aaaa-internal': {'42': 'htdemucs'}}}));
assert.equal(scStemSrcLabel('42'), 'HTDemucs');                    // a changed map replaces the old one
""")

    def test_a_restarted_server_with_the_same_version_number_replaces_the_labels(self):
        self.js(r"""
scStemSrcPoll();
assert.match(reqs[0].u, /since=0$/);                              // nothing known yet: no epoch is sent
reqs[0].reply(200, JSON.stringify({version: 1, epoch: 'aa11', ready: true, libraries: {'aaaa-internal': {'42': 'htdemucs'}}}));
assert.equal(scStemSrcLabel('42'), 'HTDemucs');
scStemSrcPoll();
assert.match(reqs[1].u, /since=1&epoch=aa11$/);                   // the next question names the server it got the map from
// The server restarted: its first map is version 1 again, with different labels. The deck takes it.
reqs[1].reply(200, JSON.stringify({version: 1, epoch: 'bb22', ready: true, libraries: {'aaaa-internal': {'42': 'engine'}}}));
assert.equal(scStemSrcVer, 1); assert.equal(scStemSrcEpoch, 'bb22');
assert.equal(scStemSrcLabel('42'), 'Engine');
scStemSrcPoll();
assert.match(reqs[2].u, /since=1&epoch=bb22$/);
reqs[2].reply(204, '');                                             // unchanged under the same epoch: nothing replaced
assert.equal(scStemSrcLabel('42'), 'Engine'); assert.equal(scStemSrcEpoch, 'bb22');
// An answer without an epoch (an older server) is asked by version alone again.
scStemSrcPoll();
reqs[3].reply(200, JSON.stringify({version: 2, ready: true, libraries: {'aaaa-internal': {'42': 'hpss'}}}));
assert.equal(scStemSrcEpoch, '');
scStemSrcPoll();
assert.match(reqs[4].u, /since=2$/);
""")

    def test_a_found_library_slot_is_checked_again_so_a_swapped_stick_is_not_mislabelled(self):
        self.js(r"""
apply({'bbbb-usb': {'42': 'htdemucs'}, 'dddd-other': {'42': 'engine'}}, 1);
const id = String(U + 42);
assert.equal(scStemSrcLabel(id), 'HTDemucs');
const asked = lookups;
// The stick is pulled and another one gets the same slot.
libs[1] = {uuid: 'dddd-other', base: U};
now += 9000;
assert.equal(scStemSrcLabel(id), 'HTDemucs');                      // inside 10 s nothing is asked again
assert.equal(lookups, asked);
now += 2000;
assert.equal(scStemSrcLabel(id), 'Engine');                        // after 10 s the slot is looked up again and found to be another stick
assert.equal(lookups, asked + 1);
for (let i = 0; i < 100; i++) scStemSrcLabel(id);                  // and it is not asked again for every row
assert.equal(lookups, asked + 1);
// A lookup that now fails does not keep labelling with the stick that was there before.
libs[1] = undefined;
now += 11000;
assert.equal(scStemSrcLabel(id), '');
""")

    def test_the_poll_runs_on_a_timer_only_while_engine_has_a_stems_queue(self):
        m = re.search(r"id: scStemSrcTimer\n\t\tinterval: (\d+)\n\t\trepeat: true\n\t\ttriggeredOnStart: true\n\t\trunning: (.*)\n\t\tonTriggered: (.*)\n", bp.SERVICES_MAIN)
        self.assertIsNotNone(m)
        self.assertGreaterEqual(int(m.group(1)), 10000)           # a local request, not a busy loop
        self.assertEqual(m.group(2), "!!root.scStemQueue")
        self.assertEqual(m.group(3), "root.scStemSrcPoll()")


class StemsIconLabelPatchTest(unittest.TestCase):
    """The label lives inside the Stems icon item, so every layout state (which anchors the title to stemsIcon.right) moves over."""

    @classmethod
    def setUpClass(cls):
        old = bp.ROOT
        bp.ROOT = "Skins/Embedded/"
        try:
            cls.edits = bp.edits(False)
        finally:
            bp.ROOT = old
        cls.icon = cls.edits["Skins/Embedded/Views/BrowseView/Components/Components/StemsIcon.qml"]

    def test_the_icon_item_widens_with_its_label_and_the_icon_stays_at_the_left(self):
        text = "".join(new for _, new in self.icon)
        self.assertIn("width: 24 + (scLabel.visible ? scLabel.width + 5 : 0)", text)
        self.assertEqual(text.count("anchors.verticalCenter: parent.verticalCenter\n        visible: isStemmed || inStemsQueue"), 1)
        self.assertEqual(text.count("anchors.verticalCenter: parent.verticalCenter\n        visible: renderingInProgress"), 1)
        self.assertNotIn("anchors.centerIn: parent", text)       # both stock centerIn lines were replaced
        self.assertIn('objectName: "EngineX_StemsSource"', text)
        self.assertIn("visible: isStemmed && text !== \"\"", text)  # only a finished stem set shows it
        self.assertIn("root.scStemSrcLabel(row.modelData.trackId)", text)
        self.assertIn("elide: Text.ElideRight", text)
        self.assertIn("width: Math.min(implicitWidth, 84)", text)

    def test_every_replacement_target_is_in_the_stock_file_text(self):
        stock = (
            "import QtQuick 2.0\nimport Planck 1.0\nimport EngineOS.UI.Style 1.0\nimport \"../../../../Items\"\n\nItem {\n"
            "    readonly property bool isStemmed: row.modelData.stems === 3\n"
            "    readonly property bool renderingInProgress: row.modelData.stems === 2\n"
            "    readonly property bool inStemsQueue: row.modelData.stems === 1\n"
            "    width: 24\n    height: 24\n    visible: (Planck.hasStemsPreRenderedPlayback() ||\n"
            "            (!!row.modelData.isDemoTrack && Config.device.hasDemoContentPreRenderedStems)) &&\n        row.modelData.stems !== 0\n\n"
            "    ColoredImage {\n        id: image\n        objectName: \"StemsIcon\"\n        width: 24\n        height: 24\n"
            "        anchors.centerIn: parent\n        visible: isStemmed || inStemsQueue\n"
            "        color: isStemmed ? Style.icon01Color : Style.disabled01Color\n"
            "        source: Qt.resolvedUrl(\"../img/icon_stems_rendered.png\")\n    }\n\n"
            "    Spinner {\n        id: spinner\n        width: 24\n        height: 24\n        anchors.centerIn: parent\n"
            "        visible: renderingInProgress\n        running: renderingInProgress\n    }\n}\n"
        )
        text = stock
        for old, new in self.icon:
            text = bp.patch(text, old, new, "StemsIcon.qml")   # the real matcher: layout-insensitive, exactly one match
        self.assertEqual(text.count("Text {"), 1)
        # braces stay balanced, so the file still parses as QML
        self.assertEqual(text.count("{"), text.count("}"))


@unittest.skipUnless(shutil.which("node"), "Node is required")
class StemsListSwitchTest(unittest.TestCase):
    """Settings > Profile > Library > Stems List off: Engine takes its own Stems row away, and ours at the top of each rekordbox folder goes with it (maintainer, 2026-12-24)."""

    def js(self, body):
        old_root = bp.ROOT
        try:
            bp.ROOT = "Skins/Embedded/"
            edits = bp.edits(False)["Skins/Embedded/Views/BrowseView/Components/BreadcrumbView/BreadcrumbStackView.qml"]
        finally:
            bp.ROOT = old_root
        text = "\n".join(new for _old, new in edits)
        parts = {}
        for name, start in (("hidden", r"readonly property bool scNoStems: \{"), ("moved", r"function scRowMoved\(\) \{"), ("show", r"function scShowRow\(\) \{"),
                            ("page", r"function scScrollPage\(up\) \{"), ("stay", r"function scStay\(\) \{")):
            m = re.search(start + r"\n(.*?)\n\t\t\t\}\n", text, re.S)
            self.assertIsNotNone(m, "the playlist column has no " + name)
            parts[name] = m.group(1)
        self.assertIn("topMargin: scNoStems ? -rowHeight : 0", text)  # the list begins one row lower,
        self.assertIn("onScNoStemsChanged: scShowRow()", text)  # and stands there at once
        self.assertIn("readonly property bool scHidden: contentView.scNoStems && rowIndex === 0 ||", text)  # pulled down: the row does not show, and takes no touch
        self.assertIn('scStemsSwitch: Planck.getProperty("/Client/Preferences/Profile/Application/ShowStemsList")', text)
        self.assertIn("onCurrentRowIndexChanged: scRowMoved()", text)
        self.assertIn("anchors.topMargin: contentView.scNoStems && ", text)  # the scroll bar starts at the top of what there is
        self.assertIn("contentView.scScrollPage(contentView.pScrollPage.translator.value < 0)", text)  # Shift + knob
        self.assertIn("onContentYChanged: {\n\t\t\t\tscStay()\n", text)
        self.assertIn("onMovingVerticallyChanged: scStay()", text)
        self.assertIn("Qt.Key_PageUp) {\n\t\t\t\t\tif (currentRowIndex === (scNoStems ? 1 : 0)) {", text)  # a USB keyboard
        self.assertIn("\t\t\t\t\t\tscScrollPage(true)\n", text)
        script = """
const assert = require('assert');
const parts = %s;
const S = 5, P = 0, ListsModel = {Stemslist: S}; // a Stems list, a playlist
function column(types, on, more = {}) {
    const v = {ListsModel, rowCount: types.length, rowHeight: 54, y: 0, movingVertically: false, scLastRow: -1, scPaging: false, scModelRev: 0, children: 0, row: -1,
               model: {roles: () => ({typeRole: 11}), index: r => r, data: (r, role) => role === 11 ? types[r] : null},
               stackView: {scStemsSwitch: {translator: {state: on}}}, breadcrumbView: {isStreamingContent: false}, updateHasChildren: () => v.children++, ...more};
    v.contentView = v;
    const run = code => new Function('s', 'with (s) {' + code + '}')(v);
    v.positionViewAtIndex = i => { if (i >= 0) v.contentY = Math.max(Math.min(v.contentY, i * 54), i * 54 + 54 - 540); };
    Object.defineProperty(v, 'scNoStems', {get: () => run(parts.hidden)});
    v.scStay = () => run(parts.stay);
    Object.defineProperty(v, 'contentY', {get: () => v.y, set(to) { if (to !== v.y) { v.y = to; v.scStay(); } }});
    v.scShowRow = () => run(parts.show);
    v.scrollPage = up => { v.currentRowIndex = Math.max(0, Math.min(types.length - 1, v.currentRowIndex + (up ? -9 : 9))); if (up) v.contentY = Math.max(0, v.contentY - 9 * 54); }; // Engine's
    v.page = up => { v.up = up; run(parts.page); };
    Object.defineProperty(v, 'currentRowIndex', {get: () => v.row, set(i) { if (i !== v.row) { v.row = i; run(parts.moved); } }});
    v.scShowRow();
    return v;
}
const folder = [S, P, P, P, P, P, P, P, P, P, P, P, P, P];
""" % __import__("json").dumps(parts) + body
        res = subprocess.run(["node", "-"], input=script, capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr[-3000:])

    def test_the_row_is_out_of_sight_and_the_knob_goes_past_it(self):
        self.js("""
const c = column(folder, false);
assert.equal(c.scNoStems, true);
assert.equal(c.contentY, 54);                                       // the first playlist stands at the top as soon as the folder is open
c.currentRowIndex = 0; assert.equal(c.currentRowIndex, 1);          // from the folder's name down: the first playlist
c.currentRowIndex = 2; c.currentRowIndex = 1; c.currentRowIndex = 0;
assert.equal(c.currentRowIndex, -1);                                // and up again: the folder's name
for (let i = 1; i < folder.length; i++) c.currentRowIndex = i;
assert.ok(c.contentY > 54);
for (let i = folder.length - 2; i >= 1; i--) { c.currentRowIndex = i; assert.ok(i * 54 >= c.contentY); } // the chosen row is never behind the edge
assert.equal(c.contentY, 54);
assert.ok(c.children > 20);
""")

    def test_a_page_up_ends_at_the_first_playlist(self):
        """Shift + knob: it went on to the folder's name, came down again with the next one, and left an empty row at the top."""
        self.js("""
const c = column(folder, false);
c.currentRowIndex = 1; c.currentRowIndex = 2;
c.page(false); assert.equal(c.currentRowIndex, 11);
c.page(true); assert.equal(c.currentRowIndex, 2);
for (let i = 0; i < 3; i++) { c.page(true); assert.deepEqual([c.currentRowIndex, c.contentY], [1, 54]); }
c.currentRowIndex = 0; assert.equal(c.currentRowIndex, -1);         // the knob alone still goes to the folder's name
c.currentRowIndex = 0; assert.equal(c.currentRowIndex, 1);
const on = column(folder, true);
on.currentRowIndex = 5; on.page(true); on.page(true); assert.deepEqual([on.currentRowIndex, on.contentY], [0, 0]);
""")

    def test_no_scrolling_of_engines_own_shows_the_place_of_the_row(self):
        """Edit mode, a playlist held at the top edge: Engine scrolls to 0. An empty row stood there from then on, and the playlist lay over the row nobody sees."""
        self.js("""
const c = column(folder, false);
c.contentY = 200; c.contentY = 0; assert.equal(c.contentY, 54);
c.movingVertically = true; c.contentY = 20; assert.equal(c.contentY, 20); // a finger may pull it down, Engine takes it back when it lets go
c.breadcrumbView.containsDrag = true; c.contentY = 0; assert.equal(c.contentY, 54); // a playlist is held there: Engine says that the list moves
c.breadcrumbView.containsDrag = false; c.contentY = 0; c.movingVertically = false; c.scStay(); assert.equal(c.contentY, 54); // let go while it moves
const on = column(folder, true);
on.contentY = 200; on.contentY = 0; assert.equal(on.contentY, 0);
""")

    def test_with_the_switch_on_the_row_is_a_row(self):
        self.js("""
const c = column(folder, true);
assert.equal(c.scNoStems, false);
assert.equal(c.contentY, 0);
c.currentRowIndex = 0; assert.equal(c.currentRowIndex, 0);
c.currentRowIndex = 1; c.currentRowIndex = 0; assert.equal(c.currentRowIndex, 0);
""")

    def test_other_lists_are_left_alone(self):
        self.js("""
for (const c of [column([P, P, P], false), column([P, S, P], false), column([], false), column(folder, false, {breadcrumbView: {isStreamingContent: true}}),
                 column(folder, false, {model: {index: r => r, data: () => S}}), column(folder, undefined, {stackView: {scStemsSwitch: null}})]) {
    assert.equal(c.scNoStems, false);
    assert.equal(c.contentY, 0);
    c.currentRowIndex = 0; assert.equal(c.currentRowIndex, 0);
}
const only = column([S], false);                                    // a folder with nothing but our row
only.currentRowIndex = 0; assert.equal(only.currentRowIndex, -1);
""")


if __name__ == "__main__":
    unittest.main()
