"""Settings copy keeps native USB consent and explicitly confirms Engine restarts."""
import sys
from pathlib import Path
sys.path.insert(0, str(Path(__file__).resolve().parent))
import legacy_names as legacy
import importlib.util
import json
from pathlib import Path
import re
import shutil
import subprocess
import tempfile
import unittest

REPO = Path(__file__).resolve().parents[2]
UI = REPO / "tools/ui-mod/settings_copy.qml"
BUILD = REPO / "tools/ui-mod/build_packs.py"
LAB = legacy.lab_path() / '5.4.0/qrc'


def js_function(name):
    text = UI.read_text()
    start = text.index("function " + name + "(")
    brace = text.index("{", start)
    depth, end = 1, brace + 1
    while depth:
        depth += (text[end] == "{") - (text[end] == "}")
        end += 1
    return text[start:end]


def with_extras(name):
    """The function with what it uses since the prompt offers saved views and MIDI mappings (#205)."""
    return ("let scCopyViews = false, scCopyMidi = false, scCopyViewsFound = 0, scCopyMidiFound = 0; const scCopyExtrasChecks = {};\n"
            + js_function("scCopyOfferExtras") + "\n" + js_function(name))


class SettingsCopyUI(unittest.TestCase):
    @unittest.skipUnless(shutil.which("node"), "Node is required")
    def test_deck_share_poll_uses_declared_state_and_single_flight(self):
        # Run the actual poll, not the stub used for the profile-copy tests.
        script = r'''
"use strict";
const assert = require("assert");
let scShareStatusBusy = false, scShareLastRaw = "", scShareState = {};
const calls = [];
function scShareRequest(body, cb) { assert.strictEqual(body, null); calls.push(cb); }
POLL
scSharePoll(); scSharePoll();
assert.strictEqual(calls.length, 1);
const first = {undo: true}, raw = JSON.stringify(first);
calls.shift()(first, "", 200, raw);
assert.strictEqual(scShareState, first);
scSharePoll(); calls.shift()({undo: true}, "", 200, raw);
assert.strictEqual(scShareState, first);
scSharePoll(); calls.shift()(null, "timeout");
assert.strictEqual(scShareStatusBusy, false);
scShareLastRaw = "";
scSharePoll(); calls.shift()({undo: true}, "", 200, raw);
assert.notStrictEqual(scShareState, first);
'''.replace("POLL", js_function("scSharePoll"))
        subprocess.run(["node", "-e", script], check=True)
        for name in ("scShareSubmit", "scShareUndo"):
            self.assertIn('scShareLastRaw = ""', js_function(name))

    @unittest.skipUnless(shutil.which("node"), "Node is required")
    def test_restart_requires_accept_and_refuses_playback(self):
        script = r'''
const assert = require('assert');
let playing = false, posted = [], finished, requests = [], quits = 0;
const Prompt = {Cancel: 1, Ok: 2, AcceptRole: 3};
const QuitReasons = {AnalyticsChange: 12};
const Planck = {quit: (reason, force) => {assert.equal(reason, 12); assert.equal(force, true); quits++;}};
const PlanckGUI = {views:{prompts:{post: p => {posted.push(p); return {finished:{connect:f => {finished=f}}};}}}};
const scT = s => s, scCopyEscape = s => s;
const scCopyPlaying = () => playing;
const scCopyNotice = s => posted.push(s);
const scCopyCapture = () => ({native:{DisplayFileName:{type:1,state:false}},entries:{DisplayFileName:[]}});
const scCopyCurrentDrive = () => '/media/Test';
const scCopySummary = () => 'Display: 1';
const scCopyRequest = (action, body, callback) => {requests.push({action,body}); callback({ok:true});};
FUNCTION
playing = true; scCopyConfirm(null,false,false);
assert.equal(requests.length,0); assert.equal(quits,0);
playing = false; scCopyConfirm(null,false,false);
assert(posted.at(-1).message.includes('Engine will restart and playback will stop.'));
finished(0); assert.equal(quits,0); assert.equal(requests.at(-1).action,'cancel');
scCopyConfirm(null,false,false); finished(Prompt.AcceptRole);
assert.equal(quits,1); assert.equal(requests.at(-1).action,'apply');
assert.equal(requests.at(-1).body.confirmed,true); assert.equal(requests.at(-1).body.playing,false);
playing = false; scCopyConfirm(null,true,false); playing = true; finished(Prompt.AcceptRole);
assert.equal(quits,1);
'''.replace("FUNCTION", with_extras("scCopyConfirm"))
        subprocess.run(["node", "-e", script], check=True, capture_output=True, text=True)

    @unittest.skipUnless(shutil.which("node"), "Node is required")
    def test_selecting_a_drive_never_opens_the_settings_copy_dialog(self):
        script = r'''
const assert = require('assert');
const Prompt = {No: 1, Yes: 2, AcceptRole: 3};
let notices, posts, reqs, cb, warned, answer, state;
const scCopyEscape = s => s, scCopySummary = () => 'Stock preferences: 1', scCopyCapture = () => ({native: {}});
const scCopyCurrentDrive = () => '/media/Stick';
const scCopyNotice = m => notices.push(m);
const scCopyRequest = (action, body, callback) => { reqs.push(action); cb = callback; };
const PlanckGUI = {views: {prompts: {post: p => { posts.push(p); return {finished: {connect: f => { answer = f; }}}; }}}};
console.warn = m => warned.push(m);
let scCopyState, scCopyReturning = false, scCopyReturnUntil = 0, scCopyUSBLoading = false;
FUNCTION
function drive(operation) {
    notices = []; posts = []; reqs = []; warned = []; scCopyState = {operation: operation || {}};
    state = {show: {translator: {state: true}}, done: {translator: {state: false}}, dialog: {messageText: 'Load drive profile?'}, loads: 0};
    scCopyUSBPrompt(state.dialog, state.show, state.done, () => state.loads++, null);
}
// Engine raised its stock "drive has a profile" prompt and the preview request fails: nothing may be shown.
drive(); assert.deepEqual(reqs, ['usb-preview']);
cb(null, 'Settings request failed');
assert.equal(notices.length, 0); assert.equal(posts.length, 0); assert.equal(warned.length, 1);
assert.equal(state.show.translator.state, false); assert.equal(state.done.translator.state, true); assert.equal(state.loads, 0);
// A preview that works still asks, and No changes nothing.
drive(); cb({includeEngineXAvailable: false});
assert.equal(posts.length, 1); assert.equal(posts[0].id, 'LoadPreferencesDialog'); assert.equal(notices.length, 0);
answer(Prompt.No); assert.deepEqual(reqs, ['usb-preview']); assert.equal(state.loads, 0); assert.equal(state.show.translator.state, false);
// Yes starts an import: a failure after that is the user's own action and is still reported.
drive(); cb({includeEngineXAvailable: false, profileHash: 'h'}); answer(Prompt.AcceptRole);
assert.deepEqual(reqs, ['usb-preview', 'usb-prepare']);
cb(null, 'drive profile changed'); assert.deepEqual(notices, ['drive profile changed']);
// The deck's own staged load is not a user selection and asks nothing.
drive({phase: 'load'}); assert.deepEqual(reqs, []); assert.equal(state.show.translator.state, false);
'''.replace("FUNCTION", with_extras("scCopyUSBPrompt"))
        subprocess.run(["node", "-e", script], check=True, capture_output=True, text=True)

    @unittest.skipUnless(shutil.which("node"), "Node is required")
    def test_a_drive_changed_while_its_profile_is_asked_about_is_not_loaded(self):
        """Engine loads the profile of the drive that is current at that moment. The preview and the DJ's answer take time: with another
        drive selected meanwhile, Yes to stick A loaded stick B's profile."""
        script = r'''
const assert = require('assert');
const Prompt = {No: 1, Yes: 2, AcceptRole: 3};
let posts = [], reqs = [], cbs = [], answers = [], loads = 0, current = '/media/A';
const scCopyEscape = s => s, scCopySummary = () => '', scCopyCapture = () => ({native: {}}), scCopyNotice = m => { throw Error(m); };
const scCopyCurrentDrive = () => current;
const scCopyRequest = (action, body, callback) => { reqs.push(action + ' ' + body.drive); cbs.push(callback); };
const PlanckGUI = {views: {prompts: {post: p => { posts.push(p); return {finished: {connect: f => answers.push(f)}}; }}}};
console.warn = () => {};
let scCopyState = {operation: {}}, scCopyReturning = false, scCopyReturnUntil = 0, scCopyUSBLoading = false, scCopyAutoUSB = false;
FUNCTION
function start() {
    posts = []; reqs = []; cbs = []; answers = []; loads = 0; current = '/media/A';
    const show = {translator: {state: true}}, done = {translator: {state: false}};
    scCopyUSBPrompt({messageText: 'Load?'}, show, done, () => loads++, null);
    return show;
}
const preview = {includeEngineXAvailable: false, profileHash: 'h'};
// Another drive before the preview is there: the question is about that one, never about A.
let show = start(); current = '/media/B'; cbs[0](preview);
assert.deepEqual([posts.length, reqs], [0, ['usb-preview /media/A', 'usb-preview /media/B']]);
cbs[1](preview); answers[0](Prompt.AcceptRole);
assert.equal(reqs.at(-1), 'usb-prepare /media/B'); cbs[2]({ok: true}); assert.equal(loads, 1);
// Another drive while the question is open: Yes loads nothing, B is asked about; it has no profile, so all is over.
show = start(); cbs[0](preview); current = '/media/B'; answers[0](Prompt.AcceptRole);
assert.deepEqual(reqs, ['usb-preview /media/A', 'usb-preview /media/B']); assert.equal(loads, 0);
cbs[1](null, 'no profile'); assert.deepEqual([posts.length, loads, show.translator.state], [1, 0, false]);
// The drive was pulled and none is left: the same end.
show = start(); current = ''; cbs[0](preview); cbs[1](null, 'no drive');
assert.deepEqual([posts.length, loads, show.translator.state], [0, 0, false]);
'''.replace("FUNCTION", with_extras("scCopyUSBPrompt"))
        subprocess.run(["node", "-e", script], check=True, capture_output=True, text=True)

    @unittest.skipUnless(shutil.which("node"), "Node is required")
    def test_profile_load_mode_answers_through_stock_load_path(self):
        script = r'''
const assert = require('assert');
const Prompt = {No: 1, Yes: 2, AcceptRole: 3};
let posts, reqs, cb, answer, state, mode;
const scCopyEscape = s => s, scCopySummary = () => 'Stock preferences: 1', scCopyCapture = () => ({native: {}});
const scCopyCurrentDrive = () => '/media/Stick';
const scCopyNotice = m => { throw Error(m); };
const scCopyRequest = (action, body, callback) => { reqs.push(action); cb = callback; };
const PlanckGUI = {views: {prompts: {post: p => { posts.push(p); return {finished: {connect: f => { answer = f; }}}; }}}};
let scCopyState, scCopyReturning = false, scCopyReturnUntil = 0, scCopyUSBLoading = false, scCopyAutoUSB = false;
const root = {scProfileLoadMode: mode};
FUNCTION
function drive(nextMode, preview) {
    mode = nextMode; root.scProfileLoadMode = nextMode;
    posts = []; reqs = []; cb = null; answer = null;
    scCopyState = {operation: {}};
    state = {show: {translator: {state: true}}, done: {translator: {state: false}}, dialog: {messageText: 'Load drive profile?'}, loads: 0};
    scCopyUSBPrompt(state.dialog, state.show, state.done, () => state.loads++, null);
    if (preview !== false) {
        assert.deepEqual(reqs, ['usb-preview']);
        cb({includeEngineXAvailable: false, profileHash: 'h'});
    }
    return state;
}
// #487: Always No must dismiss immediately without calling usb-preview or blocking on stream-sync.
let no = drive('always_no', false);
assert.equal(posts.length, 0); assert.deepEqual(reqs, []); assert.equal(no.loads, 0);
assert.equal(no.show.translator.state, false); assert.equal(no.done.translator.state, true);
let yes = drive('always_yes');
assert.equal(posts.length, 0); assert.deepEqual(reqs, ['usb-preview', 'usb-prepare']); cb({ok:true});
assert.equal(yes.loads, 1); assert.equal(yes.show.translator.state, false); assert.equal(scCopyAutoUSB, true);
let ask = drive('ask');
assert.equal(posts.length, 1); assert.equal(posts[0].options, Prompt.No | Prompt.Yes); assert.equal(ask.loads, 0);
'''.replace("FUNCTION", with_extras("scCopyUSBPrompt"))
        subprocess.run(["node", "-e", script], check=True, capture_output=True, text=True)

    @unittest.skipUnless(shutil.which("node"), "Node is required")
    def test_profile_load_mode_always_yes_silent_and_ultra_completes_issue487(self):
        qml = UI.read_text(encoding="utf-8")
        self.assertIn("property bool scCopyAutoUSB: false", qml)
        self.assertIn('running: root.scPerformanceMode !== "ultra" || root.scCopyUSBLoading || root.scCopyLoadStage > 0', qml)
        script = r'''
const assert = require('assert');
const Prompt = {No: 1, Yes: 2, AcceptRole: 3};
let notices = [], posts = [], reqs = [], bodies = [], sharePolls = 0, captures = 0, cb = null, answer = null;
const scT = s => s, scCopyEscape = s => s, scCopySummary = () => 'Stock preferences: 1';
const scCopyCapture = () => { captures++; return {native: {}}; };
const scCopyCurrentDrive = () => '/media/Stick';
const scCopyNotice = m => notices.push(m);
const scCopyRequest = (action, body, callback) => { reqs.push(action); bodies.push(body); cb = callback; };
const scSharePoll = () => { sharePolls++; };
const Planck = {getProperty: () => ({translator: {state: false}})};
const PlanckGUI = {views: {prompts: {post: p => { posts.push(p); return {finished: {connect: f => { answer = f; }}}; }}}};
let scCopyState = {operation: {}}, scCopyRequests = [], scCopyStatusBusy = false, scCopyPeerBusy = false;
let scCopyPreviewAsked = false, scCopySeenIncoming = '', scCopySeenDone = '', scCopyNativeID = '';
let scCopyLoadStage = 0, scCopyLoadDeadline = 0, scCopyLoadStarted = 0, scCopyUSBLoading = false, scCopyAutoUSB = false;
let scCopyReturning = false, scCopyReturnUntil = 0, scCopyClearedUSBID = '', scCopyLastRaw = '';
const root = {scProfileLoadMode: 'always_no', scPerformanceMode: 'standard'};
PROMPT_FN
POLL_FN

// 1) Always No skips scCopyCapture and usb-preview completely.
let show = {translator: {state: true}}, done = {translator: {state: false}}, loads = 0;
scCopyUSBPrompt({messageText: 'Load?'}, show, done, () => loads++, null);
assert.equal(captures, 0); assert.deepEqual(reqs, []); assert.equal(show.translator.state, false); assert.equal(done.translator.state, true); assert.equal(loads, 0);

// 2) Always Yes runs silently through completion with zero blocking "Settings copied" notice,
// and imports stock application settings ONLY (never EngineX companion settings silently,
// even when includeEngineXAvailable is true on the drive).
root.scProfileLoadMode = 'always_yes';
show = {translator: {state: true}}; done = {translator: {state: false}};
const autoDialog = {messageText: 'Load?'};
scCopyUSBPrompt(autoDialog, show, done, () => loads++, null);
cb({includeEngineXAvailable: true, profileHash: 'h1'});
assert.equal(reqs.at(-1), 'usb-prepare');
assert.equal(bodies.at(-1).includeEngineX, false, 'Always Yes must not silently import EngineX companion settings');
cb({ok: true});
assert.equal(loads, 1); assert.equal(scCopyAutoUSB, true); assert.equal(scCopyUSBLoading, true);
scCopyPoll();
cb({operation: {id: 'op-auto', phase: 'usb-load', operation: 'usb'}}, null, '{"id":"1"}');
assert.equal(scCopyLoadStage, 2);
scCopyPoll();
cb({operation: {id: 'op-auto', phase: 'done', operation: 'usb'}}, null, '{"id":"2"}');
assert.deepEqual(notices, [], 'Always Yes must not pop a blocking Settings copied modal');
assert.equal(scCopyAutoUSB, false);

// 3) Explicit Ask + Yes honours the prompt checkbox (checked -> true, unchecked -> false) and shows "Settings copied".
root.scProfileLoadMode = 'ask';
scCopyUSBLoading = false; scCopyLoadStage = 0;
const askDialogOn = {messageText: 'Load?'};
scCopyUSBPrompt(askDialogOn, {translator: {state: true}}, {translator: {state: false}}, () => loads++, null);
cb({includeEngineXAvailable: true, profileHash: 'h2'});
assert.equal(askDialogOn.scCopyInclude, true);
answer(Prompt.AcceptRole);
assert.equal(reqs.at(-1), 'usb-prepare');
assert.equal(bodies.at(-1).includeEngineX, true, 'Explicit Ask + Yes with box checked must include EngineX settings');
cb({ok: true});
assert.equal(scCopyAutoUSB, false);
scCopyPoll();
cb({operation: {id: 'op-ask', phase: 'usb-load', operation: 'usb'}}, null, '{"id":"3"}');
scCopyPoll();
cb({operation: {id: 'op-ask', phase: 'done', operation: 'usb'}}, null, '{"id":"4"}');
assert.deepEqual(notices, ['Settings copied']);

scCopyUSBLoading = false; scCopyLoadStage = 0;
const askDialogOff = {messageText: 'Load?'};
scCopyUSBPrompt(askDialogOff, {translator: {state: true}}, {translator: {state: false}}, () => loads++, null);
cb({includeEngineXAvailable: true, profileHash: 'h3'});
askDialogOff.scCopyInclude = false;
answer(Prompt.AcceptRole);
assert.equal(reqs.at(-1), 'usb-prepare');
assert.equal(bodies.at(-1).includeEngineX, false, 'Explicit Ask + Yes with box unchecked must skip EngineX settings');
cb({ok: true});

// 4) Ultra mode stays silent while idle, but still finishes an active USB profile load without calling scSharePoll.
root.scPerformanceMode = 'ultra';
reqs = []; sharePolls = 0; scCopyUSBLoading = false; scCopyLoadStage = 0;
scCopyPoll();
assert.deepEqual(reqs, [], 'Ultra idle must not poll');
scCopyUSBLoading = true; scCopyAutoUSB = true;
scCopyPoll();
assert.deepEqual(reqs, [''], 'Ultra mode must poll active USB load');
assert.equal(sharePolls, 0, 'Ultra mode must not poll deck share');
cb({operation: {id: 'op-ultra', phase: 'usb-load', operation: 'usb'}}, null, '{"id":"5"}');
assert.equal(scCopyLoadStage, 2);
'''.replace("PROMPT_FN", with_extras("scCopyUSBPrompt")).replace("POLL_FN", js_function("scCopyPoll"))
        subprocess.run(["node", "-e", script], check=True, capture_output=True, text=True)

    @unittest.skipUnless(shutil.which("node"), "Node is required")
    def test_source_allows_only_after_its_own_prompt(self):
        script = r'''
const assert=require('assert'); let finish, actions=[], captured=0, scCopySeenIncoming='';
const Prompt={No:1,Yes:2,AcceptRole:3};
const scT=x=>x, scCopyEscape=x=>x;
const PlanckGUI={views:{prompts:{post:p=>({finished:{connect:f=>finish=f}})}}};
const scCopyCapture=()=>{captured++;return {native:{DisplayFileName:{type:1,state:false}}}};
const scCopyRequest=(action,body,callback)=>{actions.push({action,body});callback({ok:true})};
const scCopyNotice=()=>{};
FUNCTION
scCopySourcePrompt({token:'request',peer:'192.0.2.20'});
assert.equal(actions.length,0);assert.equal(captured,0);
finish(0);assert.equal(actions.at(-1).action,'deny');assert.equal(captured,0);
scCopySourcePrompt({token:'next',peer:'192.0.2.20'});finish(Prompt.AcceptRole);
assert.equal(actions.at(-1).action,'allow');assert.equal(captured,1);
'''.replace("FUNCTION", js_function("scCopySourcePrompt"))
        subprocess.run(["node", "-e", script], check=True, capture_output=True, text=True)

    @unittest.skipUnless(LAB.is_dir(), "native QML fixture is on the ARM host")
    def test_native_dialog_and_all_languages(self):
        with tempfile.TemporaryDirectory() as tmp:
            out = Path(tmp) / "packs"
            subprocess.run(["python3", str(BUILD), "--qrc", str(LAB), "--out", str(out)], check=True, capture_output=True, text=True)
            for language in ("en", "zh-Hans", "zh-Hant"):
                base = out / language / "Skins/Embedded/Views/ControlCenter/Tabs/Preferences"
                dialog = (base / "Entries/LoadPreferencesDialog.qml").read_text()
                device = (base / "DeviceTabContent.qml").read_text()
                self.assertIn("root.scCopyUSBPrompt", dialog)
                self.assertIn("Prompt.No | Prompt.Yes", dialog)
                self.assertIn("if (role === Prompt.AcceptRole)", dialog)
                self.assertIn("loadPreferences()", dialog)
                self.assertIn("CheckBox", dialog)
                self.assertIn("scCopyIncludeAvailable", dialog)
                self.assertIn('objectName: "EngineX_CopySettings"', device)
                self.assertIn('objectName: "EngineX_UndoSettings"', device)
                main = (out / language / "Skins/Embedded/EmbeddedMain.qml").read_text()
                self.assertIn('body.confirmed = true; body.playing = false', main)
                self.assertIn('Planck.quit(QuitReasons.AnalyticsChange, true)', main)
