"""Issue #8: a Web Console Stems request acts only on the very track the server verified.

The server pins the track when the request is made (library UUID, track number, library folder, audio file) and carries the pin
in the request (stemsPin in pkg/webui/stems_manager.go). The deck keeps that identity with the universal id it finds
(scMgrMaps) and gives it to scReBegin, which resolves the slot again right before removeStemsFromDrive; the flow compares it once
more before startRenderTracks. A slot that now holds another library, or a drive that reuses the library UUID and track number
with another folder or file, is refused with "changed" and nothing is removed.

The generated QML functions of tools/ui-mod/build_packs.py run in Node against the Engine mocks of test_stems_manager_qml.py.
"""
import shutil
import unittest

from test_stems_manager_qml import SLOTS, run

# Slot 0 holds the internal library, slot 1 a USB stick (see SLOTS). `flip` swaps what Engine says after the deck verified the
# request: the first read of a deck's state (the occupancy check, between scMgrMaps and scReBegin) changes the slot's library.
PIN = r"""
const flipAt = {armed: false, done: false, change: null};
const realGet = Planck.getProperty;
Planck.getProperty = path => {
  if (flipAt.armed && !flipAt.done) { flipAt.done = true; flipAt.change(); }
  return realGet(path);
};
const flip = change => Object.assign(flipAt, {armed: true, done: false, change});
const usb = (id, action, extra) => Object.assign(slotReq(id, action, 'usb-uuid', 42, 1), extra || {});
const clean = () => { log.length = 0; sent.length = 0; scReFlow = null; scReFlowPin = null; scReRender = null; scReOpenAt = {}; scReStaleUid = '';
  timerArmed = false; renderTimerArmed = false; flipAt.armed = false; slotUuid[1] = 'usb-uuid'; };
scStemSlots = {1: {uuid: 'usb-uuid', base: U, at: 0}};
"""


@unittest.skipUnless(shutil.which("node"), "Node is required")
class ConsolePinTest(unittest.TestCase):
    def js(self, body):
        res = run(SLOTS + PIN + body)
        self.assertEqual(res.returncode, 0, res.stderr[-3000:])

    def test_a_usb_track_delete_and_recalculate_run_when_nothing_changed_and_only_then(self):
        self.js(r"""
// Delete: Engine's removal for the stick's own universal id, the pinned folder and file carried into the flow, then done.
clean();
scMgrStart(usb('d1', 'delete'));
assert.deepEqual(log, [['remove', String(U + 42)]]);
assert.equal(scReFlowPin.root, '/lib1'); assert.equal(scReFlowPin.uri, '/media/S1/Song42.flac'); assert.equal(scReFlowPin.uuid, 'usb-uuid');
scReRemoved([U + 42]);
assert.deepEqual(sent, [{id: 'd1', status: 'done', reason: ''}]);
// Recalculate: removal, render, and Engine naming the track confirm it.
clean();
scMgrStart(usb('r1', 'recalculate'));
scReRemoved([U + 42]);
assert.deepEqual(log, [['remove', String(U + 42)], ['render', String(U + 42)]]);
scReQueued('/lib1/42 usb-uuid');
assert.deepEqual(sent, [{id: 'r1', status: 'done', reason: 'render_started'}]);
// The same requests pinned to another audio file of that library and number: refused, nothing removed.
for (const action of ['delete', 'recalculate']) {
  clean();
  const req = usb('x', action); req.pin.places[0].file = '/media/S1/Other.flac';
  scMgrStart(req);
  assert.deepEqual(log, [], action);
  assert.deepEqual(sent, [{id: 'x', status: 'failed', reason: 'changed'}], action);
  assert.equal(scReFlow, null);
}
""")

    def test_a_slot_remapped_to_another_library_after_verification_is_refused_and_nothing_is_removed(self):
        self.js(r"""
for (const action of ['delete', 'recalculate']) {
  clean();
  flip(() => { slotUuid[1] = 'replacement-uuid'; });          // the slot now answers replacement-uuid/42
  scMgrStart(usb('m', action));
  assert.equal(flipAt.done, true, 'the slot changed between the check and the removal');
  assert.deepEqual(log, [], action + ': no removal call');
  assert.deepEqual(sent, [{id: 'm', status: 'failed', reason: 'changed'}], action);
  assert.equal(scReFlow, null); assert.equal(timerArmed, false);
  assert.equal(prompts.length, 0);                              // a console request never pops a prompt on the deck
}
""")

    def test_a_replacement_drive_with_the_copied_uuid_and_track_42_but_another_file_or_folder_is_refused(self):
        self.js(r"""
const variants = [
  ['another audio file', {file: '/media/S1/Music/Original.flac'}],
  ['another library folder', {root: '/media/OTHER/Engine Library'}],
  ['both', {root: '/media/USB/Engine Library', file: '/media/USB/Music/Song.flac'}],
];
for (const action of ['delete', 'recalculate']) {
  for (const [name, place] of variants) {
    // Engine names usb-uuid/42 in /lib1 with /media/S1/Song42.flac: the request was verified on another stick.
    clean();
    const req = usb('c', action); Object.assign(req.pin.places[0], place);
    scMgrStart(req);
    assert.deepEqual(log, [], action + ' / ' + name);
    assert.deepEqual(sent, [{id: 'c', status: 'failed', reason: 'changed'}], action + ' / ' + name);
  }
  // The same drive, but after verification another stick with a copy of that library takes the slot: same uuid and number,
  // another file.
  clean();
  const real = Planck.librarianController.collectionController.getTrackUrisFromUniversalIds;
  flip(() => { Planck.librarianController.collectionController.getTrackUrisFromUniversalIds = ids => real(ids).replace('/Song42.flac', '/Copy/Song42.flac'); });
  scMgrStart(usb('s', action));
  Planck.librarianController.collectionController.getTrackUrisFromUniversalIds = real;
  assert.deepEqual(log, [], action + ' / swapped stick');
  assert.deepEqual(sent, [{id: 's', status: 'failed', reason: 'changed'}], action + ' / swapped stick');
}
""")

    def test_a_pin_is_compared_in_one_unicode_spelling_and_any_listed_place_counts(self):
        self.js(r"""
// A macOS-written name arrives decomposed from the drive; Engine's is composed: the same file.
slotUuid[1] = 'usb-uuid';
const realUris = Planck.librarianController.collectionController.getTrackUrisFromUniversalIds;
Planck.librarianController.collectionController.getTrackUrisFromUniversalIds = ids => realUris(ids).replace('/Song42.flac', '/Caf%C3%A9.flac');
clean();
const req = usb('n', 'delete'); req.pin.places[0].file = '/media/S1/Café.flac';
scMgrStart(req);
assert.deepEqual(log, [['remove', String(U + 42)]]);
// The internal library listed under two mount paths: the second spelling is the one Engine uses.
Planck.librarianController.collectionController.getTrackUrisFromUniversalIds = realUris;
clean();
const two = usb('t', 'delete'); two.pin.places.unshift({root: '/media/az01-internal/x', file: '/media/az01-internal/x.flac'});
scMgrStart(two);
assert.deepEqual(log, [['remove', String(U + 42)]]);
""")

    def test_a_request_without_a_usable_pin_is_never_acted_on(self):
        self.js(r"""
const bad = [
  ['no pin', r => { delete r.pin; }],
  ['pin of another library', r => { r.pin.libraryUuid = 'other'; }],
  ['pin of another track', r => { r.pin.trackId = 43; }],
  ['no places', r => { r.pin.places = []; }],
  ['places not a list', r => { r.pin.places = {root: '/lib1', file: '/media/S1/Song42.flac'}; }],
  ['empty folder', r => { r.pin.places[0].root = ''; }],
];
for (const [name, edit] of bad) {
  clean();
  const req = usb('p', 'recalculate'); edit(req);
  scMgrStart(req);
  assert.deepEqual(log, [], name);
  assert.deepEqual(sent, [{id: 'p', status: 'failed', reason: 'identity'}], name);
}
// scReBegin itself refuses a console request handed to it without a pin.
clean();
scReBegin(String(U + 42), false, 'q', null, null);
assert.deepEqual(log, []);
assert.deepEqual(sent, [{id: 'q', status: 'failed', reason: 'identity'}]);
""")



@unittest.skipUnless(shutil.which("node"), "Node is required")
class ConsoleVerifyBeforeRenderTest(unittest.TestCase):
    """Issue #12: QML cannot read the drive's mount or the audio file's content, so before the render of a Console Recalculate (after
    Engine removed the Stems) the deck asks the server to verify the request again (POST /v1/enginex/stems/requests/verify), and
    renders only on a clear yes."""

    def js(self, body):
        res = run(SLOTS + PIN + body)
        self.assertEqual(res.returncode, 0, res.stderr[-3000:])

    def test_a_usb_recalculate_renders_only_after_the_server_verified_it(self):
        self.js(r"""
clean(); verifies.length = 0; verifyReply = {ok: true};
scMgrStart(usb('r1', 'recalculate'));
assert.deepEqual(verifies, [], 'nothing is asked before the removal');
scReRemoved([U + 42]);
assert.deepEqual(verifies, ['r1']);
assert.deepEqual(log, [['remove', String(U + 42)], ['render', String(U + 42)]]);
scReQueued('/lib1/42 usb-uuid');
assert.deepEqual(sent, [{id: 'r1', status: 'done', reason: 'render_started'}]);
// A Delete never renders and so asks nothing.
clean(); verifies.length = 0;
scMgrStart(usb('d1', 'delete')); scReRemoved([U + 42]);
assert.deepEqual(verifies, []);
assert.deepEqual(sent, [{id: 'd1', status: 'done', reason: ''}]);
""")

    def test_a_request_the_server_no_longer_verifies_is_not_rendered(self):
        self.js(r"""
for (const [name, reply] of [['changed', {ok: false, reason: 'changed'}], ['server error', 'error'], ['no ok field', {reason: ''}]]) {
  clean(); verifies.length = 0; verifyReply = reply;
  scMgrStart(usb('r2', 'recalculate'));
  scReRemoved([U + 42]);
  assert.deepEqual(verifies, ['r2'], name);
  assert.deepEqual(log, [['remove', String(U + 42)]], name + ': no render');
  assert.deepEqual(sent, [{id: 'r2', status: 'failed', reason: 'render_not_started'}], name);
  assert.equal(scReRender, null, name); assert.equal(renderTimerArmed, false, name);
}
verifyReply = {ok: true};
""")

    def test_a_verify_that_never_answers_ends_with_the_render_timer_and_a_late_yes_renders_nothing(self):
        self.js(r"""
clean(); verifies.length = 0; verifyReply = null; verifyHeld = null;
scMgrStart(usb('r3', 'recalculate'));
scReRemoved([U + 42]);
assert.equal(renderTimerArmed, true, 'the wait is bounded');
// While the server is asked, the deck takes no other request and Engine's names are not this flow's.
pollReply = usb('r4', 'delete'); scMgrPoll();
assert.equal(gets.length, 0);
scMgrStart(usb('r5', 'delete'));
assert.deepEqual(sent, [{id: 'r5', status: 'failed', reason: 'busy'}]);
scReQueued('/lib1/42 usb-uuid');
sent.length = 0;
scReRenderLate();
assert.deepEqual(log, [['remove', String(U + 42)]]);
assert.deepEqual(sent, [{id: 'r3', status: 'failed', reason: 'render_not_started'}]);
assert.equal(scReRender, null);
verifyHeld({ok: true});
assert.deepEqual(log, [['remove', String(U + 42)]], 'a yes after the end starts nothing');
assert.equal(sent.length, 1);
verifyReply = {ok: true};
""")

    def test_a_track_loaded_or_renamed_while_the_server_answered_is_not_rendered(self):
        self.js(r"""
clean(); verifies.length = 0; verifyReply = null; verifyHeld = null;
scMgrStart(usb('r6', 'recalculate')); scReRemoved([U + 42]);
decks[2] = {loaded: true, loading: false, uri: 'file:///media/S1/Song42.flac', id: ''};
verifyHeld({ok: true});
assert.deepEqual(log, [['remove', String(U + 42)]]);
assert.deepEqual(sent, [{id: 'r6', status: 'failed', reason: 'render_not_started'}]);
idle();
clean(); verifies.length = 0; verifyHeld = null;
scMgrStart(usb('r7', 'recalculate')); scReRemoved([U + 42]);
slotUuid[1] = 'replacement-uuid';
verifyHeld({ok: true});
assert.deepEqual(log, [['remove', String(U + 42)]]);
assert.deepEqual(sent, [{id: 'r7', status: 'failed', reason: 'render_not_started'}]);
verifyReply = {ok: true};
""")


# Engine 5.4.0 on JP07 and JC11. The USB library occupied slot 9. These are
# unwrapped single-id responses, not the database URLs of the older mocks.
NATIVE = r"""
const inside = 'file:///data/music/inside.wav?databaseUuid=22a2c187-b59b-4733-8551-0daf9149fbd6&trackId=1%2022a2c187-b59b-4733-8551-0daf9149fbd6&uri=#';
const outside = 'file:///media/URIUSB/music/outside.wav?databaseUuid=0adf86f2-1759-4841-a208-701c540a7ee4&trackId=1%200adf86f2-1759-4841-a208-701c540a7ee4&uri=#';
const intUUID = '22a2c187-b59b-4733-8551-0daf9149fbd6', usbUUID = '0adf86f2-1759-4841-a208-701c540a7ee4';
const base = 9 * 281474976710656;
const lib = '/data/AppDataUser/AIR Music Technology/Engine/Engine Library';
const usbLib = '/media/URIUSB/Engine Library';
const lines = {1: inside, [base+1]: outside};
Planck.librarianController.collectionController.getTrackUrisFromUniversalIds = ids => lines[ids[0]] || '';
const request = (external, action) => {
  const uuid = external ? usbUUID : intUUID;
  return {id:'req', action, libraryUuid:uuid, trackId:1, pin:pinOf(uuid,1,external ? usbLib : lib,
      external ? '/media/URIUSB/music/outside.wav' : '/data/music/inside.wav')};
};
"""


@unittest.skipUnless(shutil.which("node"), "Node is required")
class FirstStemsTest(unittest.TestCase):
    """#549: a Console request for a song that has no Stems. Nothing is removed; the rest is a Recalculate's way after its removal."""

    def js(self, body):
        res = run(SLOTS + PIN + body)
        self.assertEqual(res.returncode, 0, res.stderr[-3000:])

    def test_it_renders_after_the_servers_last_look_and_removes_nothing(self):
        self.js(r"""
clean(); verifies.length = 0; verifyReply = null; verifyHeld = null;
scMgrStart(usb('n1', 'render'));
assert.deepEqual(verifies, ['n1']); assert.deepEqual(log, [], 'not before the server has answered');
assert.equal(scReFlow, null); assert.ok(scReRender);
scMgrStart(usb('n2', 'render')); assert.deepEqual(sent, [{id: 'n2', status: 'failed', reason: 'busy'}]); sent.length = 0;
verifyHeld({ok: true});
assert.deepEqual(log, [['render', String(U + 42)]]);
scReQueued('/lib1/43 usb-uuid'); assert.deepEqual(sent, []);
scReQueued('/lib1/42 usb-uuid'); assert.deepEqual(sent, [{id: 'n1', status: 'done', reason: 'render_queued'}]);
assert.equal(scReRender, null); assert.equal(renderTimerArmed, false);
// Exported by the computer: Engine names the song's origin.
clean(); verifyReply = {ok: true};
scMgrStart(usb('n3', 'render', {originTrackId: 501, originUuid: 'Desk-UUID'}));
scReQueued('/lib1/501 other-uuid'); assert.deepEqual(sent, []);
scReQueued('/lib1/501 desk-uuid'); assert.deepEqual(sent, [{id: 'n3', status: 'done', reason: 'render_queued'}]);
// A Recalculate after it says its own words again.
clean(); scMgrStart(usb('r1', 'recalculate')); scReRemoved([U + 42]); scReQueued('/lib1/42 usb-uuid');
assert.deepEqual(sent, [{id: 'r1', status: 'done', reason: 'render_started'}]);
""")

    def test_what_keeps_it_back_has_a_reason_of_its_own_and_never_speaks_of_old_stems(self):
        self.js(r"""
verifyReply = {ok: true};
// Engine takes no song it cannot do: it names none, and the wait ends.
clean(); scMgrStart(usb('a', 'render')); assert.ok(renderTimerArmed); scReRenderLate();
assert.deepEqual(sent, [{id: 'a', status: 'failed', reason: 'not_taken'}]); assert.equal(scReRender, null);
// The server sees another song, or Stems, by now.
clean(); verifyReply = {ok: false, reason: 'has_stems'}; scMgrStart(usb('b', 'render'));
assert.deepEqual(log, []); assert.deepEqual(sent, [{id: 'b', status: 'failed', reason: 'changed'}]);
verifyReply = {ok: true};
// Another file under that number.
clean(); const req = usb('c', 'render'); req.pin.places[0].file = '/media/S1/Other.flac'; scMgrStart(req);
assert.deepEqual(log, []); assert.deepEqual(sent, [{id: 'c', status: 'failed', reason: 'changed'}]);
// Loaded while the server looked.
clean(); verifyReply = null; verifyHeld = null; scMgrStart(usb('d', 'render'));
const was = scReOccupancy; scReOccupancy = () => 'loaded'; verifyHeld({ok: true}); scReOccupancy = was;
assert.deepEqual(log, []); assert.deepEqual(sent, [{id: 'd', status: 'skipped', reason: 'loaded'}]);
verifyReply = {ok: true};
// An Engine without its removal can still make them; one without the render cannot.
clean(); const q = root.scStemQueue, remove = q.removeStemsFromDrive, render = q.startRenderTracks;
q.removeStemsFromDrive = undefined; scMgrStart(usb('e', 'render')); assert.deepEqual(log, [['render', String(U + 42)]]); q.removeStemsFromDrive = remove;
clean(); q.startRenderTracks = undefined; scMgrStart(usb('f', 'render')); q.startRenderTracks = render;
assert.deepEqual(sent, [{id: 'f', status: 'failed', reason: 'unavailable'}]);
""")


@unittest.skipUnless(shutil.which("node"), "Node is required")
class NativeTrackURITest(unittest.TestCase):
    def js(self, body):
        res = run(NATIVE + body)
        self.assertEqual(res.returncode, 0, res.stderr[-3000:])

    # #538: two sticks whose track numbers collide, beside the internal library's same number, none of their rows drawn
    # (scStemSlots is empty): Engine answers for a drive's slot all the same.
    TWO = r"""
const cardUUID = '2d50abbe-75ba-4021-94c1-b9398b3434f3';
const card = outside.replaceAll(usbUUID, cardUUID).replace('URIUSB', 'CARD');
lines[10*281474976710656+1] = card;
const onCard = action => ({id:'card', action, libraryUuid:cardUUID, trackId:1,
  pin:pinOf(cardUUID, 1, '/media/CARD/Engine Library', '/media/CARD/music/outside.wav')});
"""

    def test_a_drive_whose_rows_were_never_drawn_is_found_and_only_it(self):
        self.js(self.TWO + r"""
assert.deepEqual(scStemSlots, {});
for (const [q, uid] of [[request(true,'delete'), base+1], [onCard('delete'), 10*281474976710656+1], [request(false,'delete'), 1]]) {
  scMgrStart(q);
  assert.deepEqual(log.splice(0), [['remove', String(uid)]], q.libraryUuid);
  scReRemoved([uid]);
  assert.equal(sent.pop().status, 'done');
}
// The highest slot a universal id can hold.
lines[31*281474976710656+1] = lines[base+1]; delete lines[base+1];
assert.equal(scMgrMaps(request(true,'delete')).uid, String(31*281474976710656+1));
""")

    def test_colliding_numbers_never_reach_the_other_drive(self):
        self.js(self.TWO + r"""
const q = request(true, 'delete');
// The asked-for stick is gone: the card and the internal library have the same number, and neither is touched.
delete lines[base+1];
scMgrStart(q);
assert.deepEqual(log, []);
assert.equal(sent.pop().reason, 'identity');
// Another stick with this library and number but another folder (a copy): refused.
lines[10*281474976710656+1] = outside.replace('URIUSB', 'COPY');
scMgrStart(q);
assert.deepEqual(log, []);
assert.equal(sent.pop().reason, 'changed');
// The same library in two slots, both never drawn: they cannot be told apart.
lines[base+1] = outside;
scMgrStart(q);
assert.deepEqual(log, []);
assert.equal(sent.pop().reason, 'identity');
""")

    def test_internal_and_vfat_same_number_different_slots(self):
        self.js(r"""
assert.equal(scMgrMaps(request(true,'delete')).uid, String(base+1)); // found without a drawn row (#538)
assert.equal(scStemSlot(base+1).uuid, usbUUID);
for (const external of [false,true]) for (const action of ['recalculate','delete']) {
  const uid=String((external?base:0)+1), q=request(external,action);
  scMgrStart(q);
  assert.deepEqual(log.splice(0), [['remove',uid]]);
  scReRemoved([Number(uid)]);
  if (action==='recalculate') {
    assert.equal(verifies.pop(),q.id);
    assert.deepEqual(log.splice(0), [['render',uid]]);
    scReQueued(q.pin.places[0].root+'/1 '+q.libraryUuid);
  }
  assert.equal(sent.pop().status,'done');
}
""")

    def test_escaped_paths_and_occupancy(self):
        self.js(r"""
lines[2]='file:///data/music/Caf%C3%A9%20&%20%23%25.wav?databaseUuid=be40f986-9726-42b6-8884-233572f79810&trackId=2%20be40f986-9726-42b6-8884-233572f79810&uri=#';
lines[base+2]='file:///media/URIUSB/music/Name%20&%20%23%25.wav?databaseUuid=2d50abbe-75ba-4021-94c1-b9398b3434f3&trackId=2%202d50abbe-75ba-4021-94c1-b9398b3434f3&uri=#';
assert.equal(scRePin('2').uri,'/data/music/Café & #%.wav');
assert.equal(scRePin(String(base+2)).uri,'/media/URIUSB/music/Name & #%.wav');
decks[1]={loaded:true,loading:false,id:'99',uri:'file:///data/music/Cafe\u0301%20&%20%23%25.wav'};
assert.equal(scReOccupancy('2'),'loaded');
assert.equal(scReOccupancy(String(base+2)),'');
lines[2]=lines[2].replace('Caf%C3%A9%20&%20%23%25','%2520');
assert.equal(scRePin('2').uri,'/data/music/%20.wav'); // never decode twice
""")

    def test_mismatches_and_malformed_answers_never_remove(self):
        self.js(r"""
scStemSlot(base+1);
const q=request(true,'delete');
assert.equal(scMgrMaps(q).uid,String(base+1));
for(const bad of [
  outside.replaceAll(usbUUID,intUUID), outside.replace(usbUUID,intUUID),
  outside.replace('%20'+usbUUID,'%20'+intUUID), outside.replace('trackId=1','trackId=2'),
  outside.replace('trackId=1','trackId=01'), outside.replace('URIUSB','COPY'),
  outside.replace('outside','another'), outside.replace('outside','%2e%2e/outside'),
  outside.replace('/music/','%2Fmusic/'), outside.replace('outside','bad%XX'),
  outside.replace('&uri=', '&trackId=2&uri='), outside.replace('&uri=', '&uri=file:///data/other'),
  outside+'\n'+inside
]) {
  lines[base+1]=bad;
  scMgrStart(q);
  assert.deepEqual(log, [], bad);
  assert.equal(sent.pop().status,'failed',bad);
}
lines[base+1]=outside;
q.pin.places[0].root='/media/COPY/Engine Library';
scMgrStart(q);
assert.deepEqual(log,[]);
assert.equal(sent.pop().reason,'changed');
lines[1]=outside; // an external volume cannot be the internal slot
assert.equal(scRePin('1'),null);
""")

    def test_swap_while_verify_is_pending_still_blocks_render(self):
        self.js(r"""
scStemSlot(base+1);
verifyReply=null;
scMgrStart(request(true,'recalculate'));
scReRemoved([base+1]);
assert.equal(typeof verifyHeld,'function');
lines[base+1]=outside.replace('URIUSB','COPY');
verifyHeld({ok:true});
assert.deepEqual(log,[['remove',String(base+1)]]);
assert.equal(sent.pop().reason,'render_not_started');
""")



    def test_only_positive_removal_proof_completes_a_silent_console_removal(self):
        self.js(r"""
const req = request(false,'recalculate');
scMgrStart(req);
assert.deepEqual(log,[['remove','1']]);
for (const reply of [{ok:true},{removed:true},{ok:false,removed:true},{ok:true,removed:false},'error']) {
  verifyReply=reply;
  scMgrCheckRemoved();
  assert.ok(scReFlow);
  assert.equal(sent.length,0);
  assert.equal(log.length,1);
}
verifyReply={ok:true,removed:true};
scMgrCheckRemoved();
assert.deepEqual(log,[['remove','1'],['render','1']]);
assert.equal(scReFlow,null);
scReRemoved([1]);
assert.equal(log.length,2);
scReQueued(lib+'/1 '+intUUID);
assert.equal(sent.pop().status,'done');
scMgrStart(request(false,'delete'));
scMgrCheckRemoved();
assert.deepEqual(log.pop(),['remove','1']);
assert.equal(sent.pop().status,'done');
""")

    def test_delayed_proof_never_follows_a_different_song_or_flow(self):
        self.js(r"""
const req=request(false,'recalculate');
scMgrStart(req);
verifyReply=null;
scMgrCheckRemoved();
const first=verifyHeld;
scMgrCheckRemoved();
assert.equal(verifies.length,1);
scReFlow=null; // the 20s timer ended it
scReOpenAt={};
scMgrStart(Object.assign(request(false,'recalculate'),{id:'new'}));
first({ok:true,removed:true});
assert.equal(scReFlow.reqId,'new');
assert.deepEqual(sent,[]);
scMgrCheckRemoved();
lines[1]=inside.replace('/inside.wav','/other.wav');
verifyHeld({ok:true,removed:true});
assert.deepEqual(log,[['remove','1'],['remove','1']]);
assert.equal(sent.pop().reason,'render_not_started');
""")


if __name__ == "__main__":
    unittest.main()
