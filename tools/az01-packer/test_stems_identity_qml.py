"""Stems on the player: a confirmation acts on the track it was about, and Engine's queue event must name that very track.

Fix round after the Task 153 review of the merged Stems code (the QA verdict was FAIL on three counts):
  P1  the "Analyze Again?" / "Delete Stems?" question held only a number: if the number pointed to another library's track by the
      time it was accepted (a stick swapped, a slot reused), the other song lost its Stems;
  P2  Engine's queue event for another library's track with the same number stopped the timer and reported "render started";
  P2  (page) a failure of an early row of a 21-song batch was never shown: see test_stems_console_page.py.
The generated QML functions of tools/ui-mod/build_packs.py run in Node against the Engine mocks of test_stems_reanalyze_qml.py.
"""
import json
import shutil
import unittest

from test_stems_manager_qml import run as manager_run
from test_stems_reanalyze_qml import run_node

CHANGED = "This track changed or could not be checked. Open it again from the list and try again."
CHANGED_AFTER = "This track changed after its Stems were removed. Open it again from the list and tap Stems to analyze it."
COULD_NOT_START = "The new analysis could not start. The track keeps its old Stems."

# Every way the number can come to mean another song after the question opened.
CHANGES = [
    ("another library", {"uuid": "v", "uri": "file:///media/OTHER/Music/Different.flac"}),
    ("another library, same file path", {"uuid": "v"}),
    ("same library, another track number", {"tid": "43"}),
    ("same library, another file", {"uri": "file:///media/USB/Music/Other.flac"}),
    ("another folder of a copied library", {"db": "file:///media/COPY/Engine%20Library/Database2/m.db"}),
]


# One mutable description of where Engine says the track is: the resolver of every test below reads it.
WORLD = r"""
const world = {db: 'file:///media/USB/Engine%20Library/Database2/m.db', uuid: 'u', tid: '42', uri: 'file:///media/USB/Music/Song.flac'};
Planck.librarianController.collectionController.getTrackUrisFromUniversalIds = ids =>  // as Engine: one slot holds the track
  world.uri && Number(ids[0]) < 281474976710656 ? (world.db + '?databaseUuid=' + world.uuid + '&trackId=' + world.tid + '&uri=' + world.uri + '#' + encodeURIComponent(world.uri)) : '';
const reset = () => { idle(); log.length = 0; prompts.length = 0; dropped.length = 0; scReFlow = null; scReFlowPin = null; scReRender = null;
  scReAsking = ''; scReOpenAt = {}; scReStaleUid = ''; timerArmed = false; renderTimerArmed = false; scStemOrigin = {};
  Object.assign(world, {db: 'file:///media/USB/Engine%20Library/Database2/m.db', uuid: 'u', tid: '42', uri: 'file:///media/USB/Music/Song.flac'}); };
const CHANGES = %CHANGES%;
// A question opened for the track, accepted later: returns the prompt's accept.
const ask = render => { scReRoute(row(3), false, render); return asks().pop(); };
// The track is accepted, its removal answered: the render is under way.
const startRender = () => { ask(true).cb(Prompt.AcceptRole); scReRemoved([42]); };
"""

WORLD = WORLD.replace("%CHANGES%", json.dumps(CHANGES))


@unittest.skipUnless(shutil.which("node"), "Node is required")
class PinnedTrackTest(unittest.TestCase):
    def js(self, body):
        res = run_node(WORLD + body)
        self.assertEqual(res.returncode, 0, res.stderr[-3000:])

    def test_a_number_that_now_means_another_song_is_not_acted_on_for_either_question(self):
        self.js(r"""
for (const render of [true, false]) {
  for (const [name, change] of CHANGES) {
    reset();
    const q = ask(render);                                   // the question opens for library U, track 42
    assert.ok(q, name);
    Object.assign(world, change);                            // the number now resolves to something else
    q.cb(Prompt.AcceptRole);
    assert.deepEqual(log, [], name + ': nothing is removed');
    assert.equal(scReFlow, null, name); assert.equal(timerArmed, false, name);
    assert.deepEqual(notices(), ['%s'], name);               // the DJ is told to reopen the track
  }
}
""" % CHANGED)

    def test_a_track_engine_cannot_resolve_any_more_is_not_acted_on(self):
        self.js(r"""
reset();
const q = ask(true);
world.uri = '';                                              // Engine no longer says what the number is
q.cb(Prompt.AcceptRole);
assert.deepEqual(log, []);
assert.equal(scReFlow, null);
assert.equal(notices().length, 1);                           // never silent
// ... and a question cannot even open for a track Engine cannot resolve
reset(); world.uri = '';
scReRoute(row(3), false, true);
assert.equal(asks().length, 0); assert.deepEqual(log, []); assert.equal(notices().length, 1);
""")

    def test_the_same_track_still_goes_through_whatever_the_spelling(self):
        self.js(r"""
reset();
world.uri = 'file:///media/USB/Music/Caf\u00e9.flac';              // Engine's own spelling (NFC)
const q = ask(true);
world.uri = 'file:///media/USB/Music/Cafe\u0301.flac';             // macOS spelling of the same name (NFD, #322)
q.cb(Prompt.AcceptRole);
assert.deepEqual(log, [['remove', '42']]);                    // the same file: removal proceeds
assert.notEqual(scReFlow, null);
""")

    def test_a_swap_after_the_accept_declines_engines_removal_warning(self):
        self.js(r"""
for (const [name, change] of CHANGES) {
  reset();
  ask(true).cb(Prompt.AcceptRole);                            // removal asked for U/42
  assert.deepEqual(log, [['remove', '42']], name);
  Object.assign(world, change);                               // before Engine's warning is accepted, the number moves
  prompts.length = 0;
  scReWarning();
  assert.deepEqual(log, [['remove', '42'], ['continue', false]], name);   // declined, never continue(true)
  assert.equal(scReFlow, null, name); assert.equal(timerArmed, false, name);
  assert.deepEqual(notices(), ['%s'], name);
}
// unchanged: the warning is accepted, once
reset();
ask(true).cb(Prompt.AcceptRole);
scReWarning();
assert.deepEqual(log, [['remove', '42'], ['continue', true]]);
""" % CHANGED)

    def test_a_swap_after_the_removal_answer_renders_nothing(self):
        self.js(r"""
for (const [name, change] of CHANGES) {
  reset();
  ask(true).cb(Prompt.AcceptRole);
  Object.assign(world, change);                               // the removal was answered, then the number moved
  scReRemoved([42]);
  assert.deepEqual(log, [['remove', '42']], name);            // no render of the other song
  assert.equal(scReRender, null, name); assert.equal(renderTimerArmed, false, name);
  assert.deepEqual(notices(), ['%s'], name);
}
""" % CHANGED_AFTER)

    def test_a_confirmation_without_its_pinned_track_is_not_acted_on(self):
        self.js(r"""
reset();
scReConfirm('42', true);                                      // no pin: not a question this code opened
scReConfirm('42', true, null);
assert.deepEqual(log, []); assert.equal(scReFlow, null);
assert.deepEqual(notices(), ['%s', '%s']);
""" % (CHANGED, CHANGED))

    def test_a_delete_is_pinned_too_but_never_renders(self):
        self.js(r"""
reset();
const q = ask(false);
world.uuid = 'v';
q.cb(Prompt.AcceptRole);
assert.deepEqual(log, []);
reset();
ask(false).cb(Prompt.AcceptRole);
scReRemoved([42]);
assert.deepEqual(log, [['remove', '42']]);                    // unchanged delete: removed once, no render, as before
""")


@unittest.skipUnless(shutil.which("node"), "Node is required")
class QueueIdentityTest(unittest.TestCase):
    """Engine names each render job "<library folder>/<number> <library uuid>"."""

    def js(self, body):
        res = run_node(WORLD + body)
        self.assertEqual(res.returncode, 0, res.stderr[-3000:])

    def test_another_librarys_event_with_the_same_number_leaves_the_timer_running_and_the_failure_message_comes(self):
        self.js(r"""
reset(); startRender();
assert.deepEqual(log, [['remove', '42'], ['render', '42']]);
assert.equal(renderTimerArmed, true);
scReQueued('/media/OTHER/Engine Library/42 other-library');   // library V's track 42, not ours
assert.equal(renderTimerArmed, true); assert.notEqual(scReRender, null);
assert.deepEqual(notices(), []);
for (const other of ['/media/USB/Engine Library/420 u', '/media/USB/Engine Library/4 u', '/media/USB/Engine Library/142 u',
                     '/media/USB/Engine Library/42x u', '/media/USB/Engine Library/42.stems',
                     '42 v',                                      // no folder at all, another library's uuid
                     '/media/USB/Engine Library/42 v',            // this folder and number, another library's uuid
                     '/media/USB/Engine Library/42 u2']) {         // not the uuid, nor the start of it
  scReQueued(other);
  assert.equal(renderTimerArmed, true, other);
}
scReRenderLate();                                             // 10 s later Engine never named our track
assert.deepEqual(notices(), ['%s']);                          // the existing translated failure still shows
assert.equal(scReRender, null);
""" % COULD_NOT_START)

    def test_every_form_engine_may_print_for_the_job_that_did_start_confirms_it(self):
        # Seen on the shadow twin (2026-11-16): the text can end right after the number because a control character follows it,
        # and the uuid can be missing or cut. A render that did start must never end with the failure message.
        self.js(r"""
const D = '/media/USB/Engine Library/';
const LONG = '0a1b2c3d-1111-2222-3333-444455556666';
const cases = [
  // [world changes, origin map, event, confirms]
  [{}, null, D + '42 u', true],                                 // the documented shape
  [{}, null, D + '42', true],                                   // cut right after the number
  [{}, null, D + '42 ', true],                                  // a separator and no uuid
  [{}, null, D + '42\u0000', true], [{}, null, D + '42\u0001', true], [{}, null, D + '42\u001f', true], [{}, null, D + '42\u007f', true],
  [{}, null, D + '42\u0000u', true],                           // a control character as the separator
  [{}, null, D + '42\u0000u\u0000', true], [{}, null, D + '42\u0000\u0001', true],
  [{}, null, D + '42 u ', true], [{}, null, D + '42 u\n', true], [{}, null, D + '42 u extra', true],
  [{}, null, D + '42 U', true],                                 // a uuid has no case
  [{uuid: LONG}, null, D + '42 ' + LONG, true],
  [{uuid: LONG}, null, D + '42 0a1b2c3d-11', true],             // a cut uuid
  [{uuid: LONG}, null, D + '42\u0000' + LONG.slice(0, 6), true],
  [{uuid: LONG}, null, D + '42 0a1c', false],                   // not the start of it: another library
  [{uuid: LONG}, null, D + '42 ' + LONG + '9', false],
  // the number is exact
  [{}, null, D + '420 u', false], [{}, null, D + '4 u', false], [{}, null, D + '420', false], [{}, null, D + '42x', false],
  [{}, null, D + '042 u', false],
  // without a whole uuid the folder must be exact, and a bare number with no folder tells nothing
  [{}, null, '/media/USB2/Engine Library/42', false], [{}, null, '42', false],
  // a whole uuid names the library by itself, whatever the folder (or none) says
  [{}, null, '/media/USB/Engine Library/sub/42 u', true], [{}, null, '42 u', true],
  // a folder spelled with an escape, a real space, or decomposed accents
  [{db: 'file:///media/A%2520B/Database2/m.db'}, null, '/media/A%20B/42 u', true],
  [{db: 'file:///media/A%2520B/Database2/m.db'}, null, '/media/A B/42 u', true],
  [{db: 'file:///media/Caf%C3%A9/Database2/m.db'}, null, '/media/Cafe\u0301/42', true],
  [{db: 'file:///media/Caf%C3%A9/Database2/m.db'}, null, '/media/Cafe/42', false],
  // no folder known (an address without Database2/m.db): only a readable uuid can tell the library
  [{db: 'file:///x/m.db'}, null, 'lib/42 u', true], [{db: 'file:///x/m.db'}, null, '42 u', true],
  [{db: 'file:///x/m.db'}, null, 'lib/42', false], [{db: 'file:///x/m.db'}, null, '42\u0000', false], [{db: 'file:///x/m.db'}, null, 'lib/42 v', false],
  // an Engine DJ Desktop export: the origin number needs its uuid, which can be cut
  [{}, {u: {'42': '88 desk-uuid'}}, D + '88 desk-uuid', true], [{}, {u: {'42': '88 desk-uuid'}}, D + '88\u0000desk-uuid', true],
  [{}, {u: {'42': '88 desk-uuid'}}, D + '88 desk', true],
  [{}, {u: {'42': '88 desk-uuid'}}, D + '88', false], [{}, {u: {'42': '88 desk-uuid'}}, D + '88 ', false],
  [{}, {u: {'42': '88 desk-uuid'}}, D + '88 other', false], [{}, {u: {'42': '88 desk-uuid'}}, D + '88 u', false],
  [{}, {u: {'42': '88 desk-uuid'}}, D + '42', true],           // the track's own number in its own library is this track too
];
for (const [change, origin, event, confirms] of cases) {
  reset();
  Object.assign(world, change);
  if (origin) scStemOrigin = origin;
  startRender();
  assert.equal(renderTimerArmed, true, 'render started: ' + event);
  scReQueued(event);
  assert.equal(renderTimerArmed, !confirms, JSON.stringify(event) + ' ' + JSON.stringify(change));
  assert.equal(scReRender === null, confirms, JSON.stringify(event));
  assert.deepEqual(notices(), [], JSON.stringify(event));
  if (!confirms) { scReRenderLate(); assert.equal(notices().length, 1, JSON.stringify(event)); }   // and the failure message still ends it
}
""")

    def test_the_full_library_id_names_the_track_whatever_the_folder(self):
        self.js(r"""
const D = '/media/USB/Engine Library/';
// The whole uuid plus the exact number names the library by itself: the folder text (or none) is not checked.
for (const event of ['/media/OTHER/Engine Library/42 u', '42 u', D + 'sub/42 u', 'lib/42 u']) {
  reset(); startRender();
  scReQueued(event);
  assert.equal(renderTimerArmed, false, event);
  assert.equal(scReRender, null, event);
  assert.deepEqual(notices(), [], event);
}
// A different whole uuid is rejected, even with the exact folder.
reset(); startRender();
scReQueued(D + '42 v');
assert.equal(renderTimerArmed, true);
assert.notEqual(scReRender, null);
scReRenderLate();
assert.equal(notices().length, 1);
// Without a whole uuid the folder must be exact.
reset(); startRender();
scReQueued('/media/USB2/Engine Library/42');
assert.equal(renderTimerArmed, true);
scReQueued(D + '42');
assert.equal(renderTimerArmed, false);
assert.equal(scReRender, null);
""")

    def test_origin_map_not_loaded_yet_waits_and_then_confirms(self):
        self.js(r"""
const polls = [], fetches = [], warns = [];
console.warn = (...a) => warns.push(a.join(' '));
root.scReRenderLate = scReRenderLate;                        // the real root exposes the flow's own function
root.scStemSrcPoll = () => polls.push(1);
root.scStemOriginFetch = done => {
  fetches.push(1);
  scStemOrigin = {u: {'42': '88 desk-uuid'}};                // the map arrives with this fetch
  scStemSrcVer = 3;
  done();
};
reset(); scStemSrcVer = 0; scStemOrigin = {};
startRender();
assert.deepEqual(polls, [1]);                                // the question asked for the map that had not arrived
scReQueued('/media/USB/Engine Library/88 desk-uuid');        // a Desktop export named before its map reached the deck
assert.equal(renderTimerArmed, true, 'the name does not match until the map is known');
assert.notEqual(scReRender, null);
scReRenderLate();                                            // the wait ends: fetch the map instead of failing
assert.equal(fetches.length, 1);
assert.equal(renderTimerArmed, false);                       // the name is judged again and confirms
assert.equal(scReRender, null);
assert.deepEqual(notices(), []);                              // never "could not start" over a map still on its way
assert.deepEqual(warns, [
  'EngineX stems queue-name match=no name="/media/USB/Engine Library/88 desk-uuid" want="/media/USB/Engine Library/42 u"',
  'EngineX stems queue-name match=yes name="/media/USB/Engine Library/88 desk-uuid" want="/media/USB/Engine Library/42 u" origin="88 desk-uuid" again=1',
]);
""")

    def test_a_late_answer_of_the_map_request_never_ends_a_newer_render(self):
        self.js(r"""
const pending = [];
root.scReRenderLate = scReRenderLate;
root.scStemSrcPoll = () => {};
root.scStemOriginFetch = done => pending.push(done);         // the map request has not answered yet
reset(); scStemSrcVer = 0; scStemOrigin = {};
startRender();
scReRenderLate();                                            // the wait ends: the map is asked for
assert.equal(pending.length, 1);
assert.equal(renderTimerArmed, true);
scReRenderLate();                                            // the backstop ends that render: could not start
assert.equal(scReRender, null);
assert.deepEqual(notices(), ['%s']);
// The map arrives by the normal poll, and the DJ asks for the same track again.
reset(); scStemSrcVer = 3;
startRender();
const next = scReRender;
assert.notEqual(next, null);
pending[0]();                                                // the old request answers only now
assert.equal(scReRender, next, 'the newer render is still waiting for its own name');
assert.equal(renderTimerArmed, true);
assert.deepEqual(notices(), [], 'no "could not start" for a render that is still under way');
scReQueued('/media/USB/Engine Library/42 u');                // Engine names it: confirmed
assert.equal(scReRender, null);
assert.equal(renderTimerArmed, false);
assert.deepEqual(notices(), []);
""" % COULD_NOT_START)

    def test_scStemOriginFetch_loads_the_map_once_and_calls_done(self):
        self.js(r"""
const reqs = [];
function XMLHttpRequest() {
  this.open = (m, u) => { this.m = m; this.u = u; };
  this.timeout = 5000;
  this.send = () => reqs.push(this);
}
const done = [];
scStemOriginFetch(() => done.push('once'));
assert.equal(reqs.length, 1);
assert.match(reqs[0].u, /\/v1\/enginex\/stems\/sources\?since=0$/);
reqs[0].readyState = 4; reqs[0].status = 200;
reqs[0].responseText = JSON.stringify({ready: true, version: 7, epoch: 'aa', libraries: {u: {'42': 'desktop'}}, origins: {u: {'42': '88 desk-uuid'}}});
reqs[0].onreadystatechange();
assert.deepEqual(done, ['once']);
assert.equal(scStemSrcVer, 7);
assert.equal(scStemSrcEpoch, 'aa');
assert.deepEqual(scStemOrigin, {u: {'42': '88 desk-uuid'}});
// A later failure calls done exactly once and leaves the loaded map alone.
done.length = 0;
scStemOriginFetch(() => done.push('twice'));
reqs[1].readyState = 4; reqs[1].status = 500; reqs[1].responseText = '';
reqs[1].onreadystatechange();
assert.deepEqual(done, ['twice']);
assert.equal(scStemSrcVer, 7);
""")

    def test_each_judged_name_writes_one_journal_line(self):
        self.js(r"""
const warns = [];
console.warn = (...a) => warns.push(a.join(' '));
reset(); startRender();
scReQueued('/media/OTHER/Engine Library/42 other-library');   // no match: one line, the name is kept
scReQueued('/media/USB/Engine Library/42 u');                 // match: one line, the render is confirmed
assert.deepEqual(warns, [
  'EngineX stems queue-name match=no name="/media/OTHER/Engine Library/42 other-library" want="/media/USB/Engine Library/42 u"',
  'EngineX stems queue-name match=yes name="/media/USB/Engine Library/42 u" want="/media/USB/Engine Library/42 u"',
]);
// A control character right after the number is written escaped, never raw.
reset(); warns.length = 0;
startRender();
scReQueued('/media/USB/Engine Library/42\u0000u');
assert.deepEqual(warns, [
  'EngineX stems queue-name match=yes name="/media/USB/Engine Library/42\\u0000u" want="/media/USB/Engine Library/42 u"',
]);
// Quotes, backslashes, a newline, DEL, a C1 control and the Unicode line and paragraph separators: all written escaped,
// so one name is always one line whatever a log viewer treats as a line break.
reset(); warns.length = 0;
startRender();
scReQueued('/media/X/"q\\uote\n\u007f\u0085\u2028\u2029/42 v');
assert.deepEqual(warns, [
  'EngineX stems queue-name match=no name="/media/X/\\"q\\\\uote\\n\\u007f\\u0085\\u2028\\u2029/42 v" want="/media/USB/Engine Library/42 u"',
]);
assert.ok(!/[\u0000-\u001f\u007f-\u009f\u2028\u2029]/.test(warns[0]), 'no raw control or separator character in the line');
""")

    def test_an_engine_dj_desktop_export_is_named_after_its_origin(self):
        self.js(r"""
// The Stems file of library u's track 42 is named "88 desk-uuid.stems": the server's map says so.
for (const [event, confirms] of [['/media/USB/Engine Library/88 desk-uuid', true], ['/media/USB/Engine Library/88 DESK-UUID', true],
                                 ['/media/USB/Engine Library/42 u', true],             // the track's own name is this track as well
                                 ['/media/USB/Engine Library/88 other-uuid', false],   // another library's track 88
                                 ['/media/USB/Engine Library/88 u', false],            // origin number with the wrong library
                                 ['/media/USB/Engine Library/42 desk-uuid', false],
                                 ['/media/OTHER/Engine Library/88 desk-uuid', true]]) {  // the whole origin uuid names it whatever the folder
  reset();
  scStemOrigin = {u: {'42': '88 desk-uuid'}};
  startRender();
  scReQueued(event);
  assert.equal(renderTimerArmed, !confirms, event);
  assert.equal(scReRender === null, confirms, event);
}
// Without the map the origin is unknown: only the track's own name confirms (the timer still ends it with a message).
reset(); startRender();
scReQueued('/media/USB/Engine Library/88 desk-uuid');
assert.equal(renderTimerArmed, true);
// A map that is not a map is no origin.
for (const bad of [null, {u: null}, {u: {'42': 'x'}}, {u: {'42': '88'}}, {u: {'42': '88 a b'}}, {constructor: {'42': '88 z'}}]) {
  reset(); scStemOrigin = bad; startRender();
  scReQueued('/media/USB/Engine Library/88 z');
  assert.equal(renderTimerArmed, true, JSON.stringify(bad));
}
""")


@unittest.skipUnless(shutil.which("node"), "Node is required")
class ConsoleIdentityTest(unittest.TestCase):
    """The same guards for a request that comes from the Web Console."""

    def js(self, body):
        res = manager_run(WORLD + body)
        self.assertEqual(res.returncode, 0, res.stderr[-3000:])

    def test_another_librarys_queue_event_does_not_report_render_started(self):
        self.js(r"""
reset();
scMgrStart(recalc()); scReRemoved([42]);
assert.deepEqual(log, [['remove', '42'], ['render', '42']]);
scReQueued('/media/OTHER/Engine Library/42 other-library');
assert.deepEqual(sent, []);                                   // no false "render started"
assert.equal(renderTimerArmed, true);
scReRenderLate();
assert.deepEqual(sent, [{id: 'r1', status: 'failed', reason: 'render_not_started'}]);
""")

    def test_the_exact_track_confirms_and_so_does_a_desktop_export_by_its_origin(self):
        self.js(r"""
reset();
scMgrStart(recalc()); scReRemoved([42]);
scReQueued('/media/USB/Engine Library/42 u');
assert.deepEqual(sent, [{id: 'r1', status: 'done', reason: 'render_started'}]);
reset(); sent.length = 0;
scMgrStart(Object.assign(recalc(), {originTrackId: 88, originUuid: 'DESK-UUID'})); scReRemoved([42]);
scReQueued('/media/USB/Engine Library/88 other-uuid');
assert.deepEqual(sent, []);
scReQueued('/media/USB/Engine Library/88 desk-uuid');
assert.deepEqual(sent, [{id: 'r1', status: 'done', reason: 'render_started'}]);
// A request without origin fields (the file carries the track's own name) is matched by the track's own name only.
reset(); sent.length = 0;
scMgrStart(recalc()); scReRemoved([42]);
scReQueued('/media/USB/Engine Library/88 desk-uuid');
assert.deepEqual(sent, []);
""")

    def test_a_cut_queue_name_still_confirms_a_console_request(self):
        self.js(r"""
for (const event of ['/media/USB/Engine Library/42', '/media/USB/Engine Library/42\u0000', '/media/USB/Engine Library/42\u0000u', '/media/USB/Engine Library/42 u']) {
  reset(); sent.length = 0;
  scMgrStart(recalc()); scReRemoved([42]);
  scReQueued(event);
  assert.deepEqual(sent, [{id: 'r1', status: 'done', reason: 'render_started'}], JSON.stringify(event));
}
reset(); sent.length = 0;
scMgrStart(recalc()); scReRemoved([42]);
scReQueued('/media/USB/Engine Library/420');
scReQueued('/media/OTHER/Engine Library/42');
assert.deepEqual(sent, []);
""")

    def test_a_console_delete_is_pinned_at_the_warning_and_never_renders(self):
        self.js(r"""
reset();
scMgrStart(del());
assert.deepEqual(log, [['remove', '42']]);
world.uuid = 'v';
scReWarning();
assert.deepEqual(log, [['remove', '42'], ['continue', false]]);
assert.deepEqual(sent, [{id: 'r2', status: 'failed', reason: 'identity'}]);
reset(); sent.length = 0;
scMgrStart(del());
scReWarning();                                                 // unchanged: accepted
assert.deepEqual(log, [['remove', '42'], ['continue', true]]);
scReRemoved([42]);
assert.deepEqual(log, [['remove', '42'], ['continue', true]]);  // a delete never renders
assert.deepEqual(sent, [{id: 'r2', status: 'done', reason: ''}]);
""")

    def test_a_swap_is_reported_at_each_step_and_nothing_is_removed_or_rendered(self):
        self.js(r"""
reset();
scMgrStart(recalc());
assert.deepEqual(log, [['remove', '42']]);
// at Engine's warning
world.uuid = 'v';
scReWarning();
assert.deepEqual(log, [['remove', '42'], ['continue', false]]);
assert.deepEqual(sent, [{id: 'r1', status: 'failed', reason: 'identity'}]);
// after the removal answer
reset(); sent.length = 0;
scMgrStart(recalc());
world.uuid = 'v';
scReRemoved([42]);
assert.deepEqual(log, [['remove', '42']]);                    // never a render of library V's track
assert.deepEqual(sent, [{id: 'r1', status: 'failed', reason: 'render_not_started'}]);
assert.equal(scReRender, null);
""")


if __name__ == "__main__":
    unittest.main()
