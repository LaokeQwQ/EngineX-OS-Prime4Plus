"""Deck side of the Web Console Stems Manager (lane stems-manager).

The console posts Recalculate / Delete requests to the WebUI server's in-memory list. The deck UI polls that list
while it is idle and runs each request through the existing analyze-again flow (removeStemsFromDrive -> tracksRemoved
-> startRenderTracks). These tests run the generated QML functions from tools/ui-mod/build_packs.py in Node against the
same Engine mocks as test_stems_reanalyze_qml.py, plus a mock XMLHttpRequest that records the answers the deck sends.
"""
import re
import shutil
import subprocess
import unittest

from test_stems_reanalyze_qml import PRELUDE, bp, extract_fn, present_functions, timer_body  # noqa: E402  (also puts tools/ui-mod on sys.path)

FUNCS = ["scRePrepare", "scReUri", "scReNorm", "scReParse", "scStemOriginOf", "scRePin", "scReSame", "scReQueueMatches", "scReEsc", "scReQueueLog",
         "scReChanged", "scReOccupancy", "scReNotice", "scReCheck", "scReConfirm", "scReBegin", "scReRemoved",
         "scReRenderFailed", "scReQueued", "scReRenderConfirmed", "scReRenderLate", "scStemOriginFetch", "scReWarning",
         "scFirstAnswer", "scSlotSongs", "scHighSlot", "scExactText", "scHighSlots", "scHighRowId", "scExactUri", "scExactKeep",  # above library number 31
         "scMgrIs", "scMgrPinOf", "scMgrPinned", "scMgrMaps", "scMgrStart", "scMgrReport", "scMgrPoll",
         "scReStartRender", "scReVerified", "scReJobState", "scMgrVerify", "scStemSlot", "scMgrCheckRemoved", "scReFinishRemoval"]

EXTRA = r"""
const sent = [];            // answers the deck POSTed: {id, status, reason}
const gets = [];            // polls
let pollReply = null;
// Issue #12: before the render of a Console Recalculate the deck asks the server to verify the request again. The mock answers at
// once with verifyReply (the server's {"ok": true} unless a test says otherwise; 'error' is an HTTP 500), or holds the answer in
// verifyHeld when verifyReply is null.
const verifies = [];        // request ids the deck asked the server to verify
let verifyReply = {ok: true}, verifyHeld = null;
let scMgrPolling = false;
let scStemTotal = 0, scStemCount = 0; // Engine's own Stems queue: tracks of this run, and how many are left
let pendingPlayer = null;
const scRePrepareTimeout = {restart(){}, stop(){}};
let scStemSlots = {};        // root.scStemSlots: universal-id library slot -> {uuid, base, at}, learned from drawn rows
function XMLHttpRequest() {
  this.open = (m, u) => { this.m = m; this.u = u; };
  this.setRequestHeader = () => {};
  this.send = body => {
    if (/\/requests\/player$/.test(this.u)) {
      pendingPlayer = {body: JSON.parse(body), reply: request => {
        this.readyState = 4; this.status = 200; this.responseText = JSON.stringify({request}); this.onreadystatechange();
      }};
      return;
    }
    if (this.m === 'POST' && /\/v1\/enginex\/stems\/requests\/verify$/.test(this.u)) {
      verifies.push(JSON.parse(body).id);
      const answer = r => { this.readyState = 4; this.status = r === 'error' ? 500 : 200; this.responseText = r === 'error' ? 'oops' : JSON.stringify(r); this.onreadystatechange(); };
      if (verifyReply !== null) answer(verifyReply); else verifyHeld = answer;
      return;
    }
    if (this.m === 'POST') { assert.match(this.u, /\/v1\/enginex\/stems\/requests\/result$/); sent.push(JSON.parse(body)); return; }
    gets.push(this.u);
    this.readyState = 4; this.status = 200; this.responseText = JSON.stringify({request: pollReply});
    this.onreadystatechange();
  };
}
root.scMgrStart = r => scMgrStart(r);
root.scReVerified = (r, ok) => scReVerified(r, ok);
// Issue #8: every request the server queues carries the track it verified (stemsPin): library, number, the library's folder and
// the audio file. The mocks' library is a USB stick's, so Engine names its folder (Database2/m.db) as the server does.
rowDb = 'file:///media/USB/Engine%20Library/Database2/m.db';
const pinOf = (uuid, tid, root, file) => ({libraryUuid: uuid, trackId: tid, places: [{root: root || '/media/USB/Engine Library', file: file || '/media/USB/Music/Song.flac'}]});
const recalc = () => ({id: 'r1', action: 'recalculate', libraryUuid: 'U', trackId: 42, pin: pinOf('U', 42)});
const del = () => ({id: 'r2', action: 'delete', libraryUuid: 'u', trackId: 42, pin: pinOf('u', 42)});
"""


def run(body):
    src = present_functions(FUNCS)
    script = PRELUDE + EXTRA + src + "\n" + body
    chk = subprocess.run(["node", "--check", "-"], input=script, capture_output=True, text=True)
    assert chk.returncode == 0, chk.stderr
    return subprocess.run(["node", "-"], input=script, capture_output=True, text=True)


@unittest.skipUnless(shutil.which("node"), "Node is required")
class StemsManagerDeckTest(unittest.TestCase):
    def js(self, body):
        res = run(body)
        self.assertEqual(res.returncode, 0, res.stderr[-3000:])

    def test_player_waits_for_exact_file_and_confirms_silent_removal(self):
        for render in ("true", "false"):
            self.js(r"""
const render = RENDER;
root.scRePrepare = scRePrepare;
const req = {...(render ? recalc() : del()), id: 'player-99', status:'running'};
scReConfirm('42', render, scRePin('42'));
assert.deepEqual(log, []);
assert.equal(pendingPlayer.body.file, '/media/USB/Music/Song.flac');
assert.equal(pendingPlayer.body.action, req.action);
pendingPlayer.reply(req);
assert.deepEqual(log, [['remove','42']]);
verifyReply = {ok:true};
scMgrCheckRemoved();
assert.ok(scReFlow);
verifyReply = {ok:true, removed:true};
scMgrCheckRemoved();
assert.equal(scReFlow,null);
if (render) {
  assert.deepEqual(log, [['remove','42'],['render','42']]);
  scReQueued('/media/USB/Engine Library/42 u');
} else {
  assert.deepEqual(log, [['remove','42']]);
  assert.ok(notices().some(x=>x.includes('deleted')));
}
assert.equal(sent[0].status, 'done');
""".replace("RENDER", render))

    def test_player_rechecks_decks_and_record_after_prepare(self):
        self.js(r"""
root.scRePrepare = scRePrepare;
const req = {...del(), id:'player-1', status:'running'};
scReConfirm('42',false,scRePin('42'));
pendingPlayer.reply({...req, pin:pinOf('u',42,'/media/OTHER/Engine Library')});
assert.deepEqual(log, []);
scReConfirm('42',false,scRePin('42'));
decks[3] = {loaded:true,loading:false,uri:'',net:'net://deck/drive/Music/Song.flac'};
pendingPlayer.reply(req);
assert.deepEqual(log, []);
assert.equal(sent[1].reason,'loaded');
""")

    def test_recalculate_removes_then_renders_only_on_the_exact_removed_id(self):
        self.js(r"""
scMgrStart(recalc());
assert.deepEqual(log, [['remove', '42']]);            // removal first, nothing rendered yet
assert.equal(scReFlow.render, true);
assert.deepEqual(sent, []);
scReRemoved([7]);                                     // another track's removal answer: ignored
scReRemoved([]);
assert.deepEqual(log, [['remove', '42']]);
assert.notEqual(scReFlow, null);
scReRemoved([42]);
assert.deepEqual(log, [['remove', '42'], ['render', '42']]);
assert.deepEqual(sent, []);                           // the render call returned: that is not "done" yet
scReQueued('/data/AppDataUser/AIR Music Technology/Engine/Engine Library/42 u');   // Engine names the track
assert.deepEqual(sent, [{id: 'r1', status: 'done', reason: 'render_started'}]);
assert.equal(scReFlow, null);
assert.equal(prompts.length, 0);                      // a console request never pops a prompt on the deck
""")

    def test_delete_never_renders(self):
        self.js(r"""
scMgrStart(del());
assert.equal(scReFlow.render, false);
scReRemoved([42]);
assert.deepEqual(log, [['remove', '42']]);
assert.deepEqual(sent, [{id: 'r2', status: 'done', reason: ''}]);
assert.equal(scReFlow, null);
scReRemoved([42]);                                    // a late repeat changes nothing
assert.deepEqual(log, [['remove', '42']]); assert.equal(sent.length, 1);
""")

    def test_S2_occupancy_lookup_that_throws_after_the_removal_reports_failed(self):
        self.js(r"""
scMgrStart(recalc());
Planck.librarianController.collectionController.getTrackUrisFromUniversalIds = () => { throw new Error('gone'); };
scReRemoved([42]);
assert.deepEqual(log, [['remove', '42']]);
assert.deepEqual(sent, [{id: 'r1', status: 'failed', reason: 'render_not_started'}]);
assert.equal(scReFlow, null); assert.equal(scReRender, null);
""")

    def test_S2_a_render_engine_refuses_without_naming_a_track_is_not_reported_done(self):
        self.js(r"""
scMgrStart(recalc());
scReRemoved([42]);
assert.deepEqual(log, [['remove', '42'], ['render', '42']]);
assert.deepEqual(sent, []);                           // no "done" while nothing confirms the render
scReQueued('lib/43 u');                               // another track's job does not confirm it
assert.deepEqual(sent, []);
scReRenderLate();                                     // 10 s, Engine never named the track
assert.deepEqual(sent, [{id: 'r1', status: 'failed', reason: 'render_not_started'}]);
scReQueued('lib/42 u'); scReRenderLate();             // late repeats change nothing
assert.equal(sent.length, 1);
""")

    def test_S2_a_render_call_that_throws_reports_failed_once(self):
        self.js(r"""
renderThrows = true;
scMgrStart(recalc());
scReRemoved([42]);
assert.deepEqual(sent, [{id: 'r1', status: 'failed', reason: 'render_not_started'}]);
assert.equal(renderTimerArmed, false);
""")

    def test_S3_delete_still_reports_plain_done(self):
        self.js(r"""
scMgrStart(del());
scReRemoved([42]);
assert.deepEqual(sent, [{id: 'r2', status: 'done', reason: ''}]);
assert.equal(renderTimerArmed, false);
""")

    def test_S5_delete_warning_with_the_track_loaded_meanwhile_is_declined_and_skipped(self):
        self.js(r"""
scMgrStart(del());
decks[2] = {loaded: true, loading: false, uri: rowUri, id: ''};  // loaded after the removal was asked
scReWarning();
assert.deepEqual(log, [['remove', '42'], ['continue', false]]);
assert.deepEqual(sent, [{id: 'r2', status: 'skipped', reason: 'loaded'}]);
assert.equal(scReFlow, null); assert.equal(timerArmed, false);
// Recalculate with a deck in an unknown state: declined, failed.
idle(); log.length = 0; sent.length = 0;
scMgrStart(recalc());
decks[1].loading = true;
scReWarning();
assert.deepEqual(log, [['remove', '42'], ['continue', false]]);
assert.deepEqual(sent, [{id: 'r1', status: 'failed', reason: 'deck_unknown'}]);
""")

    def test_S10_identity_reads_only_the_fields_before_the_path(self):
        self.js(r"""
const lookup = Planck.librarianController.collectionController;
lookup.getTrackUrisFromUniversalIds = ids => 'file:///x/m.db?databaseUuid=u&trackId=' + ids[0] + 'abc&uri=file:///a#x';
scMgrStart(recalc());                                            // trackId=42abc is not the exact id 42
assert.deepEqual(log, []); assert.equal(sent.pop().reason, 'identity');
lookup.getTrackUrisFromUniversalIds = ids => 'file:///x/m.db?databaseUuid=u&uri=/media/a&trackId=' + ids[0] + '#x';
scMgrStart(recalc());                                            // the id only appears inside the file's path
assert.deepEqual(log, []); assert.equal(sent.pop().reason, 'identity');
lookup.getTrackUrisFromUniversalIds = ids => 'file:///media/USB/Engine%20Library/Database2/m.db?databaseUuid=u&trackId=' + ids[0] + '&uri=file:///media/USB/Music/Song.flac#x';
scMgrStart(recalc());                                            // a complete field before &uri= is fine
assert.deepEqual(log, [['remove', '42']]);
""")

    def test_polling_and_new_requests_wait_while_a_render_is_unconfirmed(self):
        self.js(r"""
scMgrStart(recalc()); scReRemoved([42]);
pollReply = recalc(); scMgrPoll();
assert.equal(gets.length, 0);                                    // no request is asked for while a render awaits Engine
scMgrStart({id: 'r9', action: 'delete', libraryUuid: 'u', trackId: 43, pin: pinOf('u', 43)});
assert.deepEqual(sent, [{id: 'r9', status: 'failed', reason: 'busy'}]);
assert.deepEqual(log, [['remove', '42'], ['render', '42']]);
""")

    def test_every_reason_the_deck_sends_is_a_known_code(self):
        src = (bp.SERVICES_MAIN)
        reasons = set(re.findall(r'scMgrReport\([^,()]+, "(?:done|failed|skipped)", "([a-z_]+)"\)', src))
        reasons |= set(re.findall(r'"(?:done|failed|skipped)", "([a-z_]+)"', src))
        self.assertTrue({"render_started", "render_queued", "not_taken", "render_not_started", "no_answer", "loaded", "deck_unknown"} <= reasons, reasons)

    def test_track_loaded_on_any_deck_is_skipped(self):
        self.js(r"""
for (const d of [1, 2, 3, 4]) {
  idle(); log.length = 0; sent.length = 0;
  decks[d] = {loaded: true, loading: false, uri: 'file:///media/USB/Music/Song.flac', id: ''};
  scMgrStart(recalc());
  assert.deepEqual(log, [], 'deck ' + d);
  assert.deepEqual(sent, [{id: 'r1', status: 'skipped', reason: 'loaded'}]);
  assert.equal(scReFlow, null);
}
""")

    def test_unknown_deck_state_fails_closed(self):
        self.js(r"""
decks[3] = {loaded: true, loading: false, uri: '', id: ''};      // loaded but its track cannot be told
scMgrStart(del());
assert.deepEqual(log, []);
assert.deepEqual(sent, [{id: 'r2', status: 'failed', reason: 'deck_unknown'}]);
idle(); sent.length = 0; decks[2].loading = true;                // a track is still loading
scMgrStart(del());
assert.deepEqual(log, []); assert.equal(sent[0].reason, 'deck_unknown');
idle(); sent.length = 0; delete decks[1];                        // a listed deck with no properties
scMgrStart(del());
assert.deepEqual(log, []); assert.equal(sent[0].reason, 'deck_unknown');
""")

    def test_only_the_exact_library_and_track_is_accepted(self):
        self.js(r"""
scMgrStart({id: 'x1', action: 'delete', libraryUuid: 'other-library', trackId: 42, pin: pinOf('other-library', 42)});
scMgrStart({id: 'x2', action: 'delete', libraryUuid: '', trackId: 42, pin: pinOf('', 42)});
scMgrStart({id: 'x3', action: 'delete', libraryUuid: 'u', trackId: 0, pin: pinOf('u', 0)});
assert.deepEqual(log, []);
assert.deepEqual(sent.map(s => [s.id, s.status, s.reason]), [['x1', 'failed', 'identity'], ['x2', 'failed', 'identity'], ['x3', 'failed', 'identity']]);
rowUri = '';                                                     // Engine cannot say who this id is
sent.length = 0; scMgrStart(del());
assert.deepEqual(log, []); assert.equal(sent[0].reason, 'identity');
sent.length = 0; rowUri = 'file:///media/USB/Music/Song.flac';
scMgrStart({id: 'x4', action: 'purge', libraryUuid: 'u', trackId: 42, pin: pinOf('u', 42)});
assert.deepEqual(log, []); assert.equal(sent[0].reason, 'bad_action');
""")

    def test_timeout_reports_failed_and_never_renders(self):
        body = timer_body(bp.SERVICES_MAIN)
        self.assertNotIn("startRenderTracks", body)
        self.js(r"""
scMgrStart(recalc());
const bridge = {get scReFlow() { return scReFlow; }, set scReFlow(v) { scReFlow = v; }, scReNotice, scMgrReport};
(function() { const root = bridge; %s })();
""".replace("%s", body) + r"""
assert.equal(scReFlow, null);
assert.deepEqual(sent, [{id: 'r1', status: 'failed', reason: 'no_answer'}]);
scReRemoved([42]);                                               // Engine answering late changes nothing
assert.deepEqual(log, [['remove', '42']]); assert.equal(sent.length, 1);
assert.equal(prompts.length, 0);
""")

    def test_593_the_request_ends_with_what_the_last_removal_check_said(self):
        # #593: our service said why the removal did not count, the deck threw it away and after 20 s reported "no_answer".
        body = timer_body(bp.SERVICES_MAIN)
        for reply, reason in (("{ok: false, reason: 'still_present', at: 'stems_folder'}", "still_present"),
                              ("{ok: false, reason: 'changed', at: 'second_library_same_uuid'}", "changed"),
                              ("'error'", "no_answer")):
            self.js(r"""
const said = []; console.warn = (...a) => said.push(a.join(' '));
scMgrStart(recalc());
verifyReply = REPLY;
scMgrCheckRemoved();
assert.ok(scReFlow);                                             // the deck still waits: Engine may remove them yet
const bridge = {get scReFlow() { return scReFlow; }, set scReFlow(v) { scReFlow = v; }, scReNotice, scMgrReport};
(function() { const root = bridge; BODY })();
assert.deepEqual(sent, [{id: 'r1', status: 'failed', reason: 'REASON'}]);
assert.ok(said.some(x => x.startsWith('EngineX stems remove request=r1 removed=no reason=REASON')), said.join('\n'));
assert.deepEqual(log, [['remove', '42']]);                       // nothing is rendered
""".replace("REPLY", reply).replace("REASON", reason).replace("BODY", body))

    def test_593_a_second_try_at_once_still_asks_whether_the_files_are_gone(self):
        # #593, seen on the real Engine: within a minute of a request that timed out, the next one on the same song never asked our
        # service. Engine sends no tracksRemoved on the SC LIVE 4 family, so it could not succeed although Engine had removed the file.
        body = timer_body(bp.SERVICES_MAIN)
        self.js(r"""
console.warn = () => {};
const bridge = {get scReFlow() { return scReFlow; }, set scReFlow(v) { scReFlow = v; }, scReNotice, scMgrReport};
scMgrStart(recalc());
verifyReply = {ok: false, reason: 'still_present'};
scMgrCheckRemoved();
(function() { const root = bridge; BODY })();
sent.length = 0; log.length = 0; verifies.length = 0;
scMgrStart({...recalc(), id: 'r7'});                              // the DJ taps again
assert.deepEqual(log, [['remove', '42']]);
verifyReply = {ok: true, removed: true};                         // Engine has removed them
scMgrCheckRemoved();
assert.equal(verifies[0], 'r7');
assert.deepEqual(log, [['remove', '42'], ['render', '42']]);
scReRemoved([42]);                                               // a late signal of either removal renders nothing more
assert.deepEqual(log, [['remove', '42'], ['render', '42']]);
""".replace("BODY", body))

    # #593: Engine's jobs as the screen reads them: /Jobs/AllJobs and /Jobs/RunningJobs hold ids, /Jobs/<id>/Name Engine's words.
    JOBS = r"""
const said = []; console.warn = (...a) => said.push(a.join(' '));
const jobController = {suspended: false}; Planck.librarianController.jobController = jobController;
let allJobs = [], runningJobs = [], jobNames = {};
const realGet = Planck.getProperty.bind(Planck);
Planck.getProperty = path => {
  if (path === '/Jobs/AllJobs') return {translator: {entries: allJobs}};
  if (path === '/Jobs/RunningJobs') return {translator: {entries: runningJobs}};
  const m = /^\/Jobs\/(.+)\/Name$/.exec(path);
  return m ? {translator: {string: jobNames[m[1]] || ''}} : realGet(path);
};
"""

    def test_593_engines_job_controller_is_only_read(self):
        # With jobController.suspended Engine takes a removal and never runs it. Only its own Turn Off sets that, so a removal of ours
        # leaves the switch as it is, whatever it says, and the line after an unanswered removal shows it.
        for quitting in ("true", "false"):
            for suspended in ("true", "false"):
                self.js(self.JOBS + r"""
root.isQuitting = QUIT; let writes = 0; const was = SUSP;
Object.defineProperty(jobController, 'suspended', {get: () => was, set: () => { ++writes; }});
scMgrStart(recalc());
assert.equal(writes, 0);
assert.deepEqual(log, [['remove', '42']]);
assert.deepEqual(said, []);
assert.ok(scReJobState().startsWith('suspended=SUSP '), scReJobState());
""".replace("QUIT", quitting).replace("SUSP", suspended))

    def test_593_the_line_and_the_request_say_what_engine_was_doing(self):
        body = timer_body(bp.SERVICES_MAIN)
        self.js(self.JOBS + r"""
scMgrStart(recalc());
allJobs = ['Job_7', 'Job_8', 'Job_9', 'Job_10']; runningJobs = ['Job_8'];
jobNames = {Job_7: 'Remove Stems', Job_8: 'Reading Playlists', Job_9: 'Reading Playlists', Job_10: '/media/STICK/Somebody - A Song.mp3'};
const bridge = {get scReFlow() { return scReFlow; }, set scReFlow(v) { scReFlow = v; }, scReNotice, scMgrReport};
(function() { const root = bridge; BODY })();
const state = 'suspended=false running=1(Reading Playlists) jobs=4(Remove Stems, Reading Playlists x2, other)';
assert.ok(said.some(x => x.startsWith('EngineX stems remove request=r1 removed=no reason=no_answer')), said.join('\n'));
assert.ok(said.includes('EngineX stems engine: ' + state), said.join('\n'));
assert.deepEqual(sent, [{id: 'r1', status: 'failed', reason: 'no_answer', detail: state}]);
""".replace("BODY", body))

    def test_593_the_unit_says_that_engine_left_the_old_stems(self):
        body = timer_body(bp.SERVICES_MAIN)
        for render in ("true", "false"):
            self.js(r"""
console.warn = () => {};
root.scRePrepare = scRePrepare;
const req = {...(RENDER ? recalc() : del()), id: 'player-99', status: 'running'};
scReConfirm('42', RENDER, scRePin('42'));
pendingPlayer.reply(req);
verifyReply = {ok: false, reason: 'still_present', at: 'stems_folder'};
scMgrCheckRemoved();
const bridge = {get scReFlow() { return scReFlow; }, set scReFlow(v) { scReFlow = v; }, scReNotice, scMgrReport};
(function() { const root = bridge; BODY })();
assert.equal(sent[0].reason, 'still_present');
assert.ok(notices().includes('Engine did not remove the old Stems. Nothing was changed.'), JSON.stringify(notices()));
""".replace("RENDER", render).replace("BODY", body))

    def test_track_loaded_while_removing_is_not_rendered(self):
        self.js(r"""
scMgrStart(recalc());
decks[1] = {loaded: true, loading: false, uri: rowUri, id: ''};  // the DJ loaded it meanwhile
scReRemoved([42]);
assert.deepEqual(log, [['remove', '42']]);
assert.deepEqual(sent, [{id: 'r1', status: 'failed', reason: 'render_not_started'}]);
""")

    def test_removal_failure_and_missing_api_are_reported(self):
        self.js(r"""
removeThrows = true;
scMgrStart(recalc());
assert.deepEqual(sent, [{id: 'r1', status: 'failed', reason: 'remove_failed'}]);
assert.equal(scReFlow, null); assert.equal(timerArmed, false);
removeThrows = false; sent.length = 0;
queue.startRenderTracks = undefined;
scMgrStart(recalc());
assert.deepEqual(sent, [{id: 'r1', status: 'failed', reason: 'unavailable'}]);
""")

    def test_a_console_delete_needs_only_engines_removal(self):
        """Issue #5: a Console Delete failed `unavailable` when Engine lacked startRenderTracks, although a Delete never
        renders (the deck's own Delete needs only removeStemsFromDrive). Recalculate still needs both."""
        self.js(r"""
queue.startRenderTracks = undefined;
scMgrStart(del());
assert.deepEqual(log, [['remove', '42']]);
assert.deepEqual(sent, []);
scReRemoved([42]);
assert.deepEqual(log, [['remove', '42']]);
assert.deepEqual(sent, [{id: 'r2', status: 'done', reason: ''}]);
assert.equal(scReFlow, null);
sent.length = 0; log.length = 0;
scMgrStart(recalc());                                 // Recalculate without the render call: refused, nothing removed
assert.deepEqual(log, []);
assert.deepEqual(sent, [{id: 'r1', status: 'failed', reason: 'unavailable'}]);
sent.length = 0;
queue.removeStemsFromDrive = undefined;               // and a Delete without the removal call is refused too
scMgrStart(del());
assert.deepEqual(log, []);
assert.deepEqual(sent, [{id: 'r2', status: 'failed', reason: 'unavailable'}]);
""")

    def test_a_request_while_another_runs_is_refused(self):
        self.js(r"""
scMgrStart(recalc());
scMgrStart({id: 'r9', action: 'delete', libraryUuid: 'u', trackId: 43, pin: pinOf('u', 43)});
assert.deepEqual(log, [['remove', '42']]);
assert.deepEqual(sent, [{id: 'r9', status: 'failed', reason: 'busy'}]);
assert.equal(scReFlow.uid, '42');
""")

    def test_polling_runs_a_request_only_when_idle(self):
        self.js(r"""
pollReply = null; scMgrPoll();
assert.equal(gets.length, 1); assert.deepEqual(log, []);
pollReply = recalc(); scMgrPoll();
assert.deepEqual(log, [['remove', '42']]);
assert.equal(scMgrPolling, false);
scMgrPoll();                                                     // a flow is running: no request is even asked for
assert.equal(gets.length, 2);
""")

    def test_polling_says_how_many_tracks_engine_still_has_to_make(self):
        """#549: the server hands the next Recalculate over only when Engine is nearly through, so it has to know."""
        self.js(r"""
pollReply = null;
for (const [total, count] of [[0, 0], [1, 0], [1, 1], [3, 2], [200, 200], [0, 1]]) { scStemTotal = total; scStemCount = count; scMgrPoll(); }
assert.deepEqual(gets.map(u => /\/requests\/next\?left=(\d+)$/.exec(u)[1]), ['0', '1', '1', '2', '200', '0']); // Engine names the total first, and forgets it first
""")

    def test_the_deck_flow_still_asks_the_dj_for_its_own_taps(self):
        self.js(r"""
scReConfirm('42', true, scRePin('42'));                          // the deck's own "Analyze Again" path: its question's pinned track comes with it
assert.deepEqual(scReFlow, {uid: '42', warned: false});    // no request id: nothing is reported
scReRemoved([42]);
assert.deepEqual(log, [['remove', '42'], ['render', '42']]);
assert.deepEqual(sent, []);                                      // nothing reported to the console
""")

    def test_no_go_side_file_deletion_or_journal_in_the_deck_code(self):
        src = present_functions(FUNCS)
        for word in ("unlink", "journal", "replay"):
            self.assertNotIn(word, src.lower())


SLOTS = r"""
// Engine's universal id is (library slot << 48) | the library's own track number. Slot 0 holds the internal library, slot 1 a USB stick.
const U = 281474976710656;
const slotUuid = {0: 'int-uuid', 1: 'usb-uuid'};
const asked = [];
Planck.librarianController.collectionController.getTrackUrisFromUniversalIds = ids => {
  asked.push(String(ids[0]));
  const id = Number(ids[0]), slot = Math.floor(id / U), tid = id - slot * U;
  if (!slotUuid[slot]) return '';
  return 'file:///lib' + slot + '/Database2/m.db?databaseUuid=' + slotUuid[slot] + '&trackId=' + tid + '&uri=file:///media/S' + slot + '/Song' + tid + '.flac';
};
// The track the server pinned: this slot's library folder and audio file.
const slotReq = (id, action, uuid, tid, slot) => ({id, action, libraryUuid: uuid, trackId: tid, pin: pinOf(uuid, tid, '/lib' + slot, '/media/S' + slot + '/Song' + tid + '.flac')});
"""


@unittest.skipUnless(shutil.which("node"), "Node is required")
class StemsManagerSlotTest(unittest.TestCase):
    """Issue #2 review: a request names the library's own track number; on a USB stick that is not Engine's universal id."""

    def js(self, body):
        res = run(SLOTS + body)
        self.assertEqual(res.returncode, 0, res.stderr[-3000:])

    def test_a_usb_track_is_found_in_its_slot_and_deleted(self):
        self.js(r"""
scStemSlots = {1: {uuid: 'usb-uuid', base: U, at: 0}};
scMgrStart(slotReq('r7', 'delete', 'USB-UUID', 42, 1));
assert.deepEqual(log, [['remove', String(U + 42)]]);    // the stick's own universal id, not track 42 of the internal library
scReRemoved([U + 42]);
assert.deepEqual(sent, [{id: 'r7', status: 'done', reason: ''}]);
""")

    def test_a_usb_track_recalculates_with_its_own_universal_id(self):
        self.js(r"""
scStemSlots = {1: {uuid: 'usb-uuid', base: U, at: 0}};
scMgrStart(slotReq('r8', 'recalculate', 'usb-uuid', 42, 1));
scReRemoved([U + 42]);
assert.deepEqual(log, [['remove', String(U + 42)], ['render', String(U + 42)]]);
scReQueued('/media/S1/Engine Library/42 usb-uuid');
assert.deepEqual(sent, [{id: 'r8', status: 'done', reason: 'render_started'}]);
""")

    def test_the_internal_library_still_uses_the_plain_number(self):
        self.js(r"""
scStemSlots = {1: {uuid: 'usb-uuid', base: U, at: 0}};
scMgrStart(slotReq('r9', 'delete', 'int-uuid', 42, 0));
assert.deepEqual(log, [['remove', '42']]);
""")

    def test_an_undrawn_slot_is_found_and_a_remembered_one_proves_nothing(self):
        self.js(r"""
// The deck has not drawn the stick's rows: every slot is asked all the same (#538).
scMgrStart(slotReq('a', 'delete', 'usb-uuid', 42, 1));
assert.deepEqual(log.splice(0), [['remove', String(U + 42)]]);
scReRemoved([U + 42]);
sent.length = 0;
// A memory of a stick that is gone: Engine's answer decides, not the memory.
scStemSlots = {1: {uuid: 'old-stick', base: U, at: 0}};
scMgrStart(slotReq('b', 'delete', 'old-stick', 42, 1));
assert.deepEqual(log, []);
assert.deepEqual(sent.map(x => [x.id, x.status, x.reason]), [['b', 'failed', 'identity']]);
// Only whole slots are ever asked, the 32 a universal id can hold.
assert.ok(asked.every(x => Number(x) % U === 42 && Number(x) < 32 * U), asked.join());
""")

    def test_one_library_in_two_slots_is_refused(self):
        self.js(r"""
slotUuid[2] = 'usb-uuid';                              // the same library answers in slots 1 and 2
scStemSlots = {1: {uuid: 'usb-uuid', base: U, at: 0}, 2: {uuid: 'usb-uuid', base: 2 * U, at: 0}};
scMgrStart(slotReq('r', 'delete', 'usb-uuid', 42, 1));
assert.deepEqual(log, []);
assert.deepEqual(sent, [{id: 'r', status: 'failed', reason: 'identity'}]);
""")

if __name__ == "__main__":
    unittest.main()
