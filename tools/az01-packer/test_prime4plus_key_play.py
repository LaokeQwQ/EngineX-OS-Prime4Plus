"""Exercise the PRIME 4+ Key Play patches with real generated methods and mock Planck I/O."""
import json
import re
import shutil
import subprocess
import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "ui-mod"))
import build_packs as bp  # noqa: E402


def methods(qml, names):
    names = set(names.split()) | set(re.findall(r"function (scKeyPlay\w+)\(", qml))
    result = {}
    for name in sorted(names):
        m = re.search(r"^([ \t]*)function " + re.escape(name) + r"\(.*?(?:\}$|\n[\s\S]*?^\1\})", qml, re.M)
        if not m:
            raise AssertionError(name)
        result[name] = m.group().strip()
    return result


@unittest.skipUnless(shutil.which("node"), "requires Node")
class KeyPlay(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        edits = bp.edits(False, board="JC11S")

        def inserted(path):
            return "\n".join(change[1] for change in edits[path + ".qml"])

        cs = "ControlSurfaceModules/ControlSurfaceModules/"
        cfg = inserted(cs + "GlobalAssignmentConfig")
        ap = inserted(cs + "ActionPads")
        gui = inserted("Skins/Embedded/EmbeddedMain")
        tiles = inserted("Skins/Embedded/Items/Pads/Pads")
        cls.qml = (ap, tiles)
        cls.fx = dict(
            config=methods(cfg, "scDeckSlotFromPath scBeatJumpBit scIsKeyShift scGetKeyShiftBank "
                                "scStepKeyShiftBank scKeyShiftSemitones scPadTranslator scBindKeyPlay "
                                "scStemRollSet scStemRollDown scStemRollUp scStemRollTick"),
            main=methods(gui, "scDeckBit scIsKeyShiftDeck scGetKeyShiftBank scStepKeyShiftBank "
                              "scKeyShiftSemitones scApplyDeckKeySemitone scKeyShiftNativeCue"),
            pads=methods(ap, "scKeyShiftTargetSemi scKeyShiftPadPress scKeyShiftPadRelease"),
        )

    def run_js(self, body):
        code = "const source = " + json.dumps(self.fx) + ";\n" + SETUP + body
        proc = subprocess.run(["node", "-"], input=code, encoding="utf-8", capture_output=True, timeout=20)
        self.assertEqual(proc.returncode, 0, proc.stdout + proc.stderr)

    def test_scales_latch_and_repeated_transport_reset(self):
        self.run_js(r"""
mode(false, false, 'off', 'major');
for (const [name, pitches] of [['major',[0,2,4,5,7,9,11,12]], ['minor',[0,2,3,5,7,8,10,12]]]) {
    g.scKeyPlayScale = root.scKeyPlayScale = name;
    for (let bank = 0; bank < 4; ++bank) {
        assert.deepEqual(g.scKeyShiftSemitones(bank), pitches);
        assert.deepEqual(root.scKeyShiftSemitones(bank), pitches);
    }
    g.scStepKeyShiftBank(p, 1);
    root.scStepKeyShiftBank(1, 1);
    assert.equal(g.scKeyShiftBanks, 0);
    assert.equal(root.scKeyShiftBanksMask, 0);
    const token = pad.scKeyShiftPadPress(8, false);
    pad.scKeyShiftPadRelease(token);
    assert.equal(offset.unnormalized, 12);
    const cue = {value: 1};
    root.scKeyShiftNativeCue(1, cue);
    assert.equal(offset.unnormalized, 0); // repeated reset with only hardware activity in between
    assert.equal(cue.value, 1);
    assert.equal(g.scKeyPlayInterval, 0);
}
""")

    def test_touch_and_hardware_share_owner_and_cue(self):
        ap, tiles = self.qml
        self.assertIn("globalConfig.scKeyPlayStop(scPreviousKeyDeck)", ap)
        self.assertIn("root.scKeyPlayTouchDown(pads.deckIndex, parent.index, parent.semi)", tiles)
        self.assertIn("onCanceled: scReleaseCue()", tiles)
        self.run_js(r"""
mode(true, false, 'off', 'chromatic');
g.scKeyShiftCue = 2;
for (const first of ['hardware', 'touch']) {
    const a = pad.scKeyShiftPadPress(8, false);
    assert.equal(offset.unnormalized, 4);
    const b = root.scKeyPlayTouchDown(1, 0, -3);
    assert.equal(offset.unnormalized, -3);
    if (first === 'hardware') pad.scKeyShiftPadRelease(a); else root.scKeyPlayTouchUp(b);
    assert.equal(offset.unnormalized, first === 'hardware' ? -3 : 4);
    assert.equal(hot.value, 1);
    g.scKeyShiftCue = 3;
    if (first === 'hardware') root.scKeyPlayTouchUp(b); else pad.scKeyShiftPadRelease(a);
    assert.equal(hot.value, 0);
    assert.equal(offset.unnormalized, 2);
    assert.equal(lock.state, false);
    assert.equal(g.scKeyPlayInterval, 0);
    g.scKeyShiftCue = 2;
}
const old = pad.scKeyShiftPadPress(8, false);
g.scKeyPlayStop(p); // layer switch, then a late pad up on the old layer
assert.equal(offset.unnormalized, 2);
const live = pad.scKeyShiftPadPress(1, false);
pad.scKeyShiftPadRelease(old);
assert.equal(offset.unnormalized, -3);
assert.equal(hot.value, 1);
tr(base + 'TrackUri').string = 'next';
g.scKeyPlayTick();
pad.scKeyShiftPadRelease(live);
assert.equal(hot.value, 0);
assert.equal(offset.unnormalized, -3); // do not restore into a new track
""")

    def test_glides_and_manual_changes(self):
        self.run_js(r"""
mode(true, false, 'short', 'chromatic');
const a = g.scKeyPlayDown(p, 10, 0);
assert.equal(g.scKeyPlayInterval, 16);
advance(60);
assert.equal(offset.unnormalized, 6);
g.scKeyPlayUp(a);
advance(60);
assert.equal(offset.unnormalized, 4);
advance(60);
assert.equal(offset.unnormalized, 2);
assert.equal(lock.state, false);
assert.equal(g.scKeyPlayInterval, 0);
mode(false, false, 'long', 'chromatic');
g.scKeyPlayUp(g.scKeyPlayDown(p, 10, 0));
advance(180);
assert.equal(offset.unnormalized, 6);
offset.unnormalized = 8;
advance(180);
assert.equal(offset.unnormalized, 8);
assert.equal(g.scKeyPlayInterval, 0);
mode(true, false, 'off', 'chromatic');
const b = g.scKeyPlayDown(p, -2, 0);
offset.unnormalized = -4;
g.scKeyPlayUp(b);
assert.equal(offset.unnormalized, -4);
const c = g.scKeyPlayDown(p, 3, 0);
lock.state = false;
g.scKeyPlayUp(c);
assert.equal(offset.unnormalized, 3);
// A quick tap before the Planck echo must queue the inverse action.
deferred = true;
const d = g.scKeyPlayDown(p, 4, 0);
g.scKeyPlayUp(d);
assert.deepEqual(writes.slice(-2), ['IncrementKey', 'DecrementKey']);
assert.equal(g.scKeyPlayInterval, 0);
""")

    def test_vocal_is_exclusive_and_never_moves_the_track(self):
        self.run_js(r"""
mode(true, true, 'short', 'chromatic');
g.scKeyShiftCue = 2;
const active = tr(p + 'Stems/VocalBackgroundActive');
active.state = false;
pad.scKeyShiftPadRelease(pad.scKeyShiftPadPress(8, false));
assert.equal(hot.value, 0);
assert.equal(sent.length, 0);
active.state = true;
g.scRelayBusy = () => true;
pad.scKeyShiftPadRelease(pad.scKeyShiftPadPress(8, false));
assert.equal(sent.length, 0);
g.scRelayBusy = () => false;
const a = pad.scKeyShiftPadPress(8, false);
assert.equal(hot.value, 0); // vocal-only never seeks, even with a designated cue
const b = root.scKeyPlayTouchDown(1, 0, -3);
assert.equal(hot.value, 0);
g.shift = true;
g.leftParameter = true;
root.scKeyPlayTouchUp(b); // a held note must return even while a modifier is down
pad.scKeyShiftPadRelease(pad.scKeyShiftPadPress(4, false)); // a new press is still blocked
g.shift = false;
g.leftParameter = false;
g.scStemRollTick(true, false, true); // changing Custom layout must not clear Key Play
assert.equal(g.scStemRollCount, 1);
assert.deepEqual(sent.map(h => h.div), [0x3110, 0x3109, 0x3110]);
assert.ok(sent.every(h => h.op === 'down' && h.part === 0 && h.start === -1 && h.keyPlay));
assert.ok(sent[0].id < sent[1].id && sent[1].id < sent[2].id);
assert.equal(root.scKeyPlayCurrent(1), 4);
assert.equal(g.scKeyPlayCurrent(p), 4);
g.scStemRollTick(false, true);
assert.equal(sent.at(-1).op, 'keep');
pad.scKeyShiftPadRelease(a);
assert.equal(sent.at(-1).op, 'up');
assert.equal(hot.value, 0);
assert.equal(root.scKeyPlayCurrent(1), 0);
mode(false, true, 'long', 'major');
pad.scKeyShiftPadRelease(pad.scKeyShiftPadPress(8, false));
assert.equal(sent.at(-1).div, 0x3218);
assert.equal(g.scStemRollCount, 1);
root.scKeyShiftNativeCue(1, {value: 1});
assert.equal(g.scStemRollCount, 0);
assert.equal(sent.at(-1).op, 'up');
g.scKeyPlayVocal = false; // setting in flight: discard a mismatched GUI command
root.scKeyPlayTouchDown(1, 7, 12);
assert.equal(hot.value, 0);
assert.equal(offset.unnormalized, 2);
assert.equal(lock.state, false);
assert.deepEqual(writes, []);
""")


SETUP = r"""
const assert = require('node:assert/strict');
const p = '/Engine/Deck1/', base = p + 'Track/';
const props = new Map(), sent = [], writes = [];
let deferred = false;
function tr(path) {
    if (!props.has(path)) props.set(path, {
        state: /SongLoaded|QuickCue2Exists|VocalState|BackgroundActive|PlayState|StemRollEnabled/.test(path),
        unnormalized: 0, value: 0, string: ''
    });
    return props.get(path);
}
const offset = tr(base + 'KeyOffset'), lock = tr(base + 'KeyLock'), hot = tr(p + 'Pads/Pad2/Action');
offset.unnormalized = 2;
tr(base + 'TrackUri').string = 'first';
for (const [action, step] of [['KeyReset', 0], ['IncrementKey', 1], ['DecrementKey', -1]]) {
    Object.defineProperty(tr(base + action), 'state', {set(on) {
        if (!on) return;
        writes.push(action);
        if (!deferred) offset.unnormalized = step ? offset.unnormalized + step : 0;
    }});
}
const Planck = {getProperty(path){ return {translator: tr(path)} }};
let clock = 10000;
function advance(ms) { clock += ms; g.scKeyPlayTick() }
const g = {
    scKeyShiftPads:true, scKeyShiftDecks:2, scKeyShiftCue:0, scKeyShiftBanks:0, scStemsFx:true,
    scKeyPlayVoices:[null,null,null,null], scKeyPlayInterval:0, scKeyPlayBridges:[], scKeyPlaySeen:[0,0,0,0],
    scStemRollSlots:[], scStemRollSerial:0, scStemRollCount:0, scIsCustomPads(){ return false },
    scStemRollSend(h, op){ h.sent=true; sent.push({...h, op}); return true }
};
const root = {scTr:tr, scKeyShiftPads:true, scKeyShiftDecksMask:2, scKeyShiftBanksMask:0,
              scKeyPlayTouches:[[],[],[],[]], scKeyPlayEdges:[0,0,0,0]};
const deckConfig = {activeDeckPath:p, activeDeckTrackPath:base}, pad = {};
const ctx = {scGlobalConfig:g, globalConfig:g, root, Planck, deckConfig, Date:{now:()=>clock}};
function bind(obj, methods) {
    for (const [name, src] of Object.entries(methods)) {
        obj[name] = Function('obj','ctx','with(ctx){with(obj){return (' + src + ')}}')(obj,ctx);
    }
}
bind(g, source.config);
bind(root, source.main);
bind(pad, source.pads);
function mode(hold, vocal, glide, scale) {
    for (const x of [g,root]) Object.assign(x, {
        scKeyPlayActive:true, scKeyPlayVocal:vocal, scKeyPlayHold:hold, scKeyPlayGlide:glide, scKeyPlayScale:scale
    });
}
g.scBindKeyPlay();
let last = 0;
Object.defineProperty(g.scKeyPlayBridges[0], 'value', {
    get(){return last}, set(v) {
        assert.ok(v >= 0 && v < 1);
        if (last === v) return;
        last = v;
        g.scKeyPlayTouch(1, Math.round(v * 1048576));
    }
});
"""


if __name__ == "__main__":
    unittest.main()
