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
            # A QML object starts with all declared properties. A plain
            # JS "with" object would otherwise leak assignments onto globalThis.
            defaults={k: json.loads(v) for k, v in re.findall(
                r'^\s*property (?:int|bool|string) (sc(?:KeyPlay|Build|Word|Relay|MixMemory|GigMemory|DropGuide|VocalRadar|Guide|RadarBars|PerformanceSynced|StreamStemsAuto|RollShiftLayer)\w*): (true|false|\d+|"[^"]*")\s*$',
                main, re.M)},
            performance=functions(main, "scReadPerformance scPackPerformance scPublishPerformance scStemRollLit scDeckClockTrackNet"),
            controller=dict(re.findall(r"readonly property (?:int|bool|string) (sc\w+): (.+)", bp.PERFORMANCE_CONTROL)),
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

    def test_performance_settings_are_one_coherent_controller_word(self):
        self.run_js(r"""
root.scBoard="JC11S"; root.scPerformanceRef=true;
bind(root,input.performance,{...ctx,root});
function read() {
    root.scPerformanceWord=root.scPackPerformance();
    root.scPublishPerformance();
    assert.equal(root.scPerformanceSynced,true);
    g.scPerformanceRef=prop('/GUI/Scripted/EngineXPerformance');
    g.scPerformanceRef.value=Math.fround(g.scPerformanceRef.value);
    for (const [key,expr] of Object.entries(input.controller))
        g[key]=Function('g','Config','with(g){return ('+expr+')}')(g, Config);
    assert.equal(g.scPerformanceReady,true);
    assert.equal(g.scPerformanceWord,root.scPerformanceWord);
    for (const name of ['KeyPlayHold','KeyPlayScale','KeyPlayGlide','KeyPlayVocal','BuildCurve','BuildSpace','WordPitch','WordDecay','RelayLatch','GuideA','GuideB'])
        assert.equal(g['sc'+name],root['sc'+name],name);
}
root.scReadPerformance({},true); read();
assert.deepEqual([g.scGuideA,g.scGuideB,g.scKeyPlayScale,g.scWordPitch,root.scRadarBars,root.scMixMemory,root.scGigMemory],
    [1,2,'chromatic',0,16,true,true]);
assert.equal(root.scRollShiftLayer,false);
root.scReadPerformance({roll_shift_layer:'1',guide_a:'4',guide_b:'3',guide_cue_a:'8',guide_cue_b:'7',key_play_hold:'1',key_play_vocal:'1',
    key_play_scale:'minor',key_play_glide:'long',build_curve:'early',build_space:'1',word_pitch:'-5',word_decay:'1',
    relay_latch:'1',radar_bars:'32',gig_memory:'0',mix_memory:'0',drop_guide:'1',vocal_radar:'1'},true); read();
assert.deepEqual([g.scKeyPlayScale,g.scKeyPlayGlide,g.scKeyPlayVocal,g.scKeyPlayHold,g.scWordDecay,g.scBuildSpace,
    g.scRelayLatch,g.scGuideA,g.scGuideB,root.scGuideCueA,root.scGuideCueB,root.scRadarBars,root.scDropGuide,root.scVocalRadar,root.scGigMemory,root.scMixMemory],
    ['minor','long',true,true,true,true,true,4,3,8,7,32,true,true,false,false]);
assert.equal(root.scRollShiftLayer,true);
root.scReadPerformance({guideA:3,guideB:4,keyPlayGlide:'short',keyPlayScale:'major',wordPitch:12,wordDecay:false},false); read();
assert.deepEqual([g.scGuideA,g.scGuideB,g.scWordPitch,g.scWordDecay,g.scKeyPlayScale],[3,4,12,false,'major']);
assert.equal(root.scRollShiftLayer,true);
root.scReadPerformance({rollShiftLayer:false,guideA:4,wordPitch:8,keyPlayScale:'no'},false); read();
assert.equal(root.scRollShiftLayer,false);
assert.deepEqual([g.scGuideA,g.scGuideB,g.scWordPitch,g.scKeyPlayScale],[3,4,12,'major']);
root.scReadPerformance({},true); read();
assert.deepEqual([g.scBuildSpace,g.scGuideA,g.scGuideB,root.scMixMemory],[false,1,2,true]);
""")

    def test_build_and_last_word_share_only_their_own_voice(self):
        self.run_js(r"""
g.scPerformanceReady=true;
Object.assign(root,{scBoard:"JC11S", scStemsFxOn:true,scStemRollEnabled:true,scT:s=>s,
    scStemRollHeldPropRefs:[true,true,true,true],scCustomPadsNow:[]});
bind(root,input.performance,{...ctx,root});
const view={};
bind(view,{scPadTile:input.tile},{...ctx,root,scRightDeck:false,scPadPage:0,deckIndex:1});
const led=prop('/GUI/Scripted/EngineXStemRollHeld1');
const press=(job,o)=>g.scPadJobPress(job,path(1),o,0,1,77);
const up=o=>g.scPadJobRelease(o,0,false,78);
for (const [kind,part,base,lengths] of [['AUTO_BUILD_UP',2,0x1000,['4','8','16','32']],['LAST_WORD',0,0x2000,['1/4','1/2','1','2','3','4']]]) {
    const options=part?['even','late','early']:[0,12,-12,7,-5];
    for (const [i,length] of lengths.entries()) for (const [k,option] of options.entries()) for (const extra of [false,true]) {
        const token=kind+'_'+length;
        root.scCustomPadsNow[0]=token;
        if (part) {g.scBuildCurve=option;g.scBuildSpace=extra} else {g.scWordPitch=option;g.scWordDecay=extra}
        const job=g.scPadJobOf(token,path(1)), out={};
        const expected=base+(extra?0x800:0)+256*k+(part?+length:[1,2,4,8,12,16][i]);
        assert.deepEqual([job.mode,job.part,job.div,job.lamp],['STEM_ROLL',part,expected,(part?33:37)+i],token);
        assert.equal(view.scPadTile(0).text,job.text);
        assert.ok(press(job,out));
        assert.equal(+sent.at(-1).div,expected);
        assert.equal(view.scPadTile(0).out,true);
        assert.equal(Math.round(led.value*4096),job.lamp*(part?64:1));
        if (part) g.scBuildSpace = !extra; else g.scWordDecay = !extra;
        const next = g.scPadJobOf(token,path(1));
        assert.notEqual(next.div,job.div);
        assert.equal(g.scStemRollHeld(path(1),next),true); // same button; options apply next time
        up(out);
        assert.equal(led.value,0);
    }
}
const drum=g.scPadJobOf('AUTO_BUILD_UP_4',path(1)),word=g.scPadJobOf('LAST_WORD_4',path(1));
g.scRelayBusy=(p,part)=>part===2;
assert.equal(press(drum,{}),false);
const a={},b={};
assert.ok(press(word,a));g.scRelayBusy=()=>false;
assert.ok(press(drum,b));
assert.equal(Math.round(led.value*4096),42+64*33);
up(a);assert.equal(Math.round(led.value*4096),64*33);up(b);
assert.deepEqual(writes,[]);
g.scPerformanceReady=false;
assert.equal(g.scPadJobOf('LAST_WORD_1',path(1)).mode,'NONE');
assert.equal(g.scPadJobOf('VOCAL_ROLL_1',path(1)).mode,'STEM_ROLL');
""")

    def test_failed_expired_and_out_of_order_pad_acknowledgments(self):
        self.run_js(r"""
const q=XMLHttpRequest.defer=[];
const down=()=>{
    const job=g.scPadJobOf("DRUM_ROLL_1/4",path(1)),out={};
    assert.ok(g.scPadJobPress(job,path(1),out,0,1,77));
    return out;
};
const a=down();
g.scStemRollTick(false,true);
assert.equal(sent.length,1); // no keep before the first ack
const b=down();
q.shift()(503,'');
assert.equal(g.scStemRollCount,1);
assert.equal(g.scStemRollSlots[1].id,b.scRoll.id); // stale failure must not release the replacement
q.shift()(200,'{"ok":true}');
g.scStemRollTick(false,true);
assert.equal(sent.at(-1).op,'keep');
q.shift()(200,'{"ok":false}');
assert.equal(g.scStemRollCount,0);
assert.equal(sent.at(-1).op,'up');
down(); q.shift()(503,'');
assert.equal(g.scStemRollCount,0);
down(); q.shift()(200,'not JSON');
assert.equal(g.scStemRollCount,0);
const stale=down(); stale.scRoll.until=0;
g.scStemRollTick(false,true);
assert.equal(g.scStemRollCount,0);
q.shift()(200,'{"ok":true}');
assert.equal(g.scStemRollCount,0);
""")

    def test_stream_uri_changes_without_a_length_or_path_change(self):
        self.run_js(r"""
const watchers=[];
const uri={string:'streaming://TIDAL/Track/71',stateChanged:{connect:f=>watchers.push(f)}};
Object.assign(root,{scDeckClockNetCache:{},scTr:p=>p.endsWith('TrackUri')?uri:null});
bind(root,input.performance,{...ctx,root});
for (let n=71;n<90;n++) {
    uri.string='streaming://TIDAL/Track/'+n;
    watchers.forEach(f=>f());
    assert.equal(root.scDeckClockTrackNet(1,true,123),'');
    assert.equal(root.scDeckClockNetCache[1].uri,uri.string);
}
assert.equal(watchers.length,1);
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
for (const [label, size] of [['1/8',.125],['1 / 4',.25],['½ 拍',.5],['1 Beat',1],['4 Beats',4],
                           ['1／16',1/16],['1⁄32',1/32],['0,125 tiempos',.125],['0.0625 拍',.0625],['2 Beats',2]]) {
    grid.string = label;
    assert.equal(g.scStemRollGrid(grid), size);
    beat.unnormalized = size * 0.75;
    assert.equal(g.scStemRollStart(path(1)), Math.round(96000 + size * 6000));
}
assert.equal(g.scStemRollGrid({entries:['4','1/2'], index:0}), 4);
grid.string = '1';
beat.unnormalized = 2.05;
assert.equal(g.scStemRollStart(path(1)), 94800);
beat.unnormalized = 2.2;
assert.equal(g.scStemRollStart(path(1)), 91200);
grid.string = '1/4';
assert.equal(g.scStemRollStart(path(1)), 97200);
q.state = false;
assert.equal(g.scStemRollStart(path(1)), -1);
q.state = true;
const bpm = prop(path(1)+'OriginalBPM'), at = prop(path(1)+'Track/TrackPosition');
bpm.unnormalized = 0;
assert.equal(g.scStemRollStart(path(1)), -1);
bpm.unnormalized = 120;
at.unnormalized = 500;
grid.string = '1';
assert.equal(g.scStemRollStart(path(1)), 19700); // previous point predates the track
at.unnormalized = 96000;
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
    abort() {this.readyState = 0}
    send() {
        this.readyState = 1;
        const cb = this.onreadystatechange;
        const finish=(status,body)=>{this.readyState=4;this.status=status;this.responseText=body; if(cb)cb()};
        if (cb && XMLHttpRequest.defer) XMLHttpRequest.defer.push(finish);
        else finish(200,'{"ok":true}');
    }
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
const root = {...input.defaults, scKeyShiftPads:true, scKeyShiftDecksMask:6, scKeyShiftBanksMask:0};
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
