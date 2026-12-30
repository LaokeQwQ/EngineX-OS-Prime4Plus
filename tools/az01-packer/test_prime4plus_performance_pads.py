"""Exercise the PRIME 4+ controller and screen edits themselves, without a vendor QRC."""
import json
import re
import shutil
import subprocess
import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "ui-mod"))
import build_packs as bp  # noqa: E402


def function(text, name):
    # Match a named function through its own indent, not the next object's binding.
    match = re.search(r"^([ \t]*)function " + re.escape(name) + r"\(.*?(?:\}$|\n[\s\S]*?^\1\})", text, re.M)
    if not match:
        raise AssertionError(name)
    return match.group().strip()


@unittest.skipUnless(shutil.which("node"), "requires Node")
class PrimePerformancePads(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        edits = bp.edits(False, board="JC11S")
        cs = "ControlSurfaceModules/ControlSurfaceModules/"
        gui = "Skins/Embedded/"

        def inserted(path):
            return "\n".join(change[1] for change in edits[path + ".qml"])

        def functions(text, names):
            return {n: function(text, n) for n in names.split()}

        config = inserted(cs + "GlobalAssignmentConfig")
        main = inserted(gui + "EmbeddedMain")
        pads = inserted(cs + "ActionPads")
        cls.tiles = inserted(gui + "Items/Pads/Pads")
        cls.knob = inserted(cs + "Parameter")
        cls.led = inserted(cs + "private/ActionPadRGBLed")
        cls.main = main
        cls.fx = dict(
            config=functions(config, "scBeatJumpBit scDeckSlotFromPath scIsKeyShift scGetKeyShiftBank scStepKeyShiftBank "
                                     "scKeyShiftSemitones scPadTranslator scIsCustomPads scPadJobOf scPadJobPress scPadJobRelease "
                                     "scStemRollGrid scStemRollStart scStemRollSend scStemRollSet scStemRollHeld scStemRollDown "
                                     "scStemRollUp scStemRollTick"),
            main=functions(main, "scDeckBit scIsKeyShiftDeck scGetKeyShiftBank scReadKeyShiftBanksFromState scStepKeyShiftBank "
                                 "scKeyShiftSemitones scApplyDeckKeySemitone scTriggerKeyShiftCue scKeyShiftNativeCue"),
            pads=functions(pads, "scKeyShiftTargetSemi scKeyShiftPadPress scKeyShiftPadRelease setValue"),
            tile=function(cls.tiles, "scPadTile"),
            all=[re.search(r"scPadJobAll: (.*)", src).group(1) for src in (config, main)],
            jobs=list(bp.PAD_JOBS),
        )

    def run_js(self, body):
        code = "const input = " + json.dumps(self.fx, ensure_ascii=False) + ";\n" + SETUP + body
        proc = subprocess.run(["node", "-"], input=code, encoding="utf-8", capture_output=True, timeout=20)
        self.assertEqual(proc.returncode, 0, proc.stdout + proc.stderr)

    def test_four_key_banks_and_transport_cue(self):
        self.assertIn('model.direction === "Left" ? -1 : 1', self.knob)
        self.assertIn("scKeyShiftColor", self.led)
        self.assertIn('scKeyShiftBank === 3 ? "0..+8"', self.tiles)
        self.assertIn('scKeyShiftBank === 3 ? "CUE 0"', self.tiles)
        for d in range(1, 5):
            self.assertIn(f'root.scTr("/Engine/Deck{d}/Track/CueAction") : null', self.main)
            self.assertIn(f'root.scKeyShiftNativeCue({d}, target)', self.main)
        self.run_js(r"""
for (const [i, row] of [[0, [-3,-2,-1,0,1,2,3,4]], [1, [-7,-6,-5,-4,-3,-2,-1,0]],
                         [2, [0,1,2,3,4,5,6,7]], [3, [1,2,3,4,5,6,7,8]]]) {
    assert.deepEqual(root.scKeyShiftSemitones(i), row);
    assert.deepEqual(g.scKeyShiftSemitones(i), row);
}
const banks = prop('/GUI/Scripted/EngineXKeyShiftBanks');
g.pKeyShiftBanks = root.scKeyShiftBanksProp = {translator: banks};
for (let n = 1; n <= 4; n++) {
    for (const dir of [-1,-1,1,1,1,1]) g.scStepKeyShiftBank(path(n), dir);
    root.scReadKeyShiftBanksFromState();
    assert.equal(root.scGetKeyShiftBank(n), 3);
    assert.equal(g.scGetKeyShiftBank(path(n)), 3);
}
assert.equal(banks.value, 255/256);
root.scStepKeyShiftBank(2, -1);
assert.deepEqual([1,2,3,4].map(d => root.scGetKeyShiftBank(d)), [3,2,3,3]);
const native = {value:1};
root.scKeyShiftNativeCue(2, native); // not this bank
root.scKeyShiftNativeCue(3, native); // not in Key Shift
root.scKeyShiftNativeCue(1, {value:0}); // key up
assert.equal(writes.length, 0);
root.scKeyShiftNativeCue(1, native);
assert.deepEqual(writes, [path(1)+'Track/KeyReset']);
assert.equal(native.value, 1);
for (let n = 1; n <= 8; n++) {
    writes.length = 0;
    prop(path(1)+'Track/KeyOffset').unnormalized = 0;
    pad.padIndex = n;
    out.setValue(0, 1, true, 0);
    out.setValue(0, 0, true, 1);
    assert.deepEqual(writes, Array(n).fill(path(1)+'Track/IncrementKey'));
}
const held = prop(path(1)+'Pads/Pad2/Action');
prop(path(1)+'Track/QuickCue2Exists').state = true;
g.scKeyShiftCue = 2;
out.setValue(0, 1, true, 2);
assert.equal(held.value, 1);
g.scKeyShiftCue = 4;
deckConfig.activeDeckPath = path(3);
g.scKeyShiftDecks = 0;
out.setValue(0, 0, false, 3);
assert.equal(held.value, 0);
assert.equal(prop(path(3)+'Pads/Pad4/Action').value, 0);
""")

    def test_fixed_lengths_quantize_and_held_owners(self):
        self.run_js(r"""
for (const list of input.all) assert.deepEqual(eval(list), input.jobs);
const vocal = g.scPadJobOf('VOCAL_ROLL_1/8', path(1));
const drum = g.scPadJobOf('DRUM_ROLL_1/2', path(1));
const q = prop('/Engine/Master/QuantizeEnabled');
const grid = prop('/Client/Preferences/Profile/Application/QuantizeToGrid');
const beat = prop(path(1)+'BeatNumber');
beat.unnormalized = 1.71;
q.state = false;
assert.equal(g.scStemRollStart(path(1)), -1);
q.state = true;
for (const [label, size] of [['1/8',.125],['1 / 4',.25],['½ 拍',.5],['1 Beat',1],['4 Beats',4]]) {
    grid.string = label;
    assert.equal(g.scStemRollGrid(grid), size);
    beat.unnormalized = size * 0.75;
    assert.equal(g.scStemRollStart(path(1)), 96000 + size * 6000);
}
assert.equal(g.scStemRollGrid({entries:['4','1/2'], index:0}), 4);
grid.string = '1';
beat.unnormalized = 2.05;
assert.equal(g.scStemRollStart(path(1)), 94800);
beat.unnormalized = -1;
assert.equal(g.scStemRollStart(path(1)), -1);
beat.unnormalized = 2.5;
const press = (job, o, n=1) => g.scPadJobPress(job, path(n), o, 0, 1, 123);
const release = o => g.scPadJobRelease(o, 0, false, 124);
const a={}, b={}, c={}, other={};
const voice = prop(path(1)+'Stems/VocalBackgroundActive');
voice.state = false;
assert.equal(press(vocal,a), false);
voice.state = true;
g.shift = true;
assert.equal(press(vocal,a), false);
g.shift = false;
assert.equal(sent.length, 0);
assert.ok(press(vocal,a));
assert.ok(press(drum,b));
assert.deepEqual(sent.map(s=>[s.op,s.deck,s.part,s.div,s.start]), [
    ['down','1','0','8','108000'], ['down','1','2','2','108000']]);
assert.ok(press(g.scPadJobOf('VOCAL_ROLL_1', path(3)), other, 3));
assert.ok(press(g.scPadJobOf('VOCAL_ROLL_1/32', path(1)), c));
assert.ok(+sent[3].id > +sent[0].id);
assert.equal(g.scStemRollHeld(path(1), vocal), false);
assert.equal(g.scStemRollHeld(path(1), drum), true);
release(a);
assert.equal(sent.length, 4); // older press cannot stop new voice
assert.equal(g.scStemRollCount, 3);
g.scStemRollTick(false, true);
assert.equal(sent.filter(s=>s.op==='keep').length, 3);
assert.ok(sent.slice(4).every(s=>!s.div && !s.start));
deckConfig.activeDeckPath = path(4);
release(b);
assert.equal(sent.at(-1).id, sent[1].id);
assert.equal(sent.at(-1).op, 'up');
g.scCustomPadDecks = 2;
g.scStemRollTick(false, false);
assert.equal(sent.at(-1).id, sent[2].id);
assert.equal(sent.at(-1).op, 'up');
voice.state = false;
g.scStemRollTick(false, true);
assert.equal(sent.at(-1).id, sent[3].id);
assert.equal(g.scStemRollCount, 0);
assert.equal(prop('/GUI/Scripted/EngineXStemRollHeld1').value, 0);
release(c); release(other);
assert.deepEqual(sent.map(s=>s.op), ['down','down','down','down','keep','keep','keep','up','up','up']);
assert.deepEqual(writes, []); // no native whole-deck loops or mute actions
""")


SETUP = r"""
const assert = require('node:assert/strict');
const path = n => '/Engine/Deck'+n+'/';
const props = new Map(), sent=[], writes=[];
function prop(p) {
    if (!props.has(p)) {
        let on = /KeyLock|VocalState|DrumsState|BackgroundActive|PlayState|StemRollEnabled/.test(p);
        props.set(p,{get state(){return on}, set state(v){on=v; if (/KeyReset|IncrementKey|DecrementKey/.test(p)) writes.push(p)},
            value: p.endsWith('SampleRate') ? 48000 : 0,
            unnormalized: p.endsWith('KeyOffset') ? 4 : p.endsWith('OriginalBPM') ? 120 : 96000});
    }
    return props.get(p);
}
const Planck = {getProperty(p){return {translator:prop(p)}}};
const Config = {device:{name:'JC11S',hardwarePadsCount:8}};
String.prototype.arg = function(n) {return this.replace(/%\d+/, String(n))};
class XMLHttpRequest {
    static DONE = 4;
    open(method, address) {
        assert.equal(method,'POST');
        const url = new URL(address);
        assert.equal(url.origin+url.pathname,'http://127.0.0.1:8080/v1/enginex/stem-roll');
        sent.push(Object.fromEntries(url.searchParams));
    }
    send() {this.readyState = 4}
}
function bind(target, methods, ctx) {
    for (const [name, src] of Object.entries(methods))
        target[name] = Function('obj','ctx','with(ctx){with(obj){return ('+src+')}}')(target,ctx);
}
const deckConfig = {activeDeckPath:path(1), get activeDeckTrackPath(){return this.activeDeckPath+'Track/'}};
const g = {scKeyShiftDecks:2, scKeyShiftBanks:0, scKeyShiftPads:true, scKeyShiftCue:0, scStemsFx:true,
    scCustomPadDecks:10, scStemRollSlots:[], scStemRollRequests:{}, scStemRollCount:0, scStemRollSerial:0};
const ctx = {scGlobalConfig:g, globalConfig:g, deckConfig, Config, Planck, XMLHttpRequest};
bind(g,input.config,ctx);
const root = {scKeyShiftPads:true, scKeyShiftDecksMask:6, scKeyShiftBanksMask:0};
bind(root,input.main,{...ctx,root});
const pad = {padIndex:1};
const mod = {get scKeyShiftOn(){return g.scIsKeyShift(deckConfig.activeDeckPath)}};
const out = {scKeyHeldCue:null, scStockHeld:false, scJobHeld:false};
const {setValue, ...helpers} = input.pads;
bind(mod,helpers,ctx);
bind(out,{setValue},{...ctx,module:mod,actionPad:pad});
"""


if __name__ == "__main__":
    unittest.main()
