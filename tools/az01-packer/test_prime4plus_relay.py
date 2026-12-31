"""PRIME 4+ Stem Relay: drive the actual generated QML controller and Custom tiles."""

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
    m = re.search(r"^([ \t]*)function " + re.escape(name) + r"\(.*?(?:\}$|\n[\s\S]*?^\1\})", text, re.M)
    if not m:
        raise AssertionError(name)
    return m.group().strip()


class RelayPads(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        edits = bp.edits(False, board="JC11S")
        cs, gui = "ControlSurfaceModules/ControlSurfaceModules/", "Skins/Embedded/"

        def inserted(path):
            return "\n".join(change[1] for change in edits[path + ".qml"])

        config = inserted(cs + "GlobalAssignmentConfig")
        cls.config = config
        cls.output = inserted(cs + "ActionPads")
        cls.led = inserted(cs + "private/ActionPadRGBLed")
        names = ("scBeatJumpBit scDeckSlotFromPath scPadTranslator scPadJobOf scPadJobPress scPadJobRelease "
                 "scIsCustomPads scStemRollGrid scStemsFxMask scStemsFxIsOut").split()
        names.extend(re.findall(r"^[ \t]*function (scRelay\w+)\(", config, re.M))
        cls.source = dict(controller={n: function(config, n) for n in names},
                          screen=function(inserted(gui + "EmbeddedMain"), "scRelayTile"),
                          tile=function(inserted(gui + "Items/Pads/Pads"), "scPadTile"))

    def test_wiring(self):
        self.assertIn("scRelayAway", self.output)
        self.assertIn("scRelayCancel(scJobOutput)", self.output)
        self.assertIn("scRelayHeld(", self.led)
        self.assertIn("scRelayBusy(", function(self.config, "scStemRollDown"))
        self.assertIn("running: !!scGlobalConfig.scRelaySession", self.config)
        for part in ("VOCAL", "MELODY", "BASS", "DRUMS", "MASHUP"):
            self.assertIn("STEM_RELAY_" + part, bp.PAD_JOBS)

    def run_js(self, body):
        if not shutil.which("node"):
            self.skipTest("requires Node")
        code = "const source = " + json.dumps(self.source) + ";\n" + STUBS + body
        result = subprocess.run(["node", "-"], input=code, encoding="utf-8", capture_output=True, timeout=20)
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)

    def test_direction_and_restore(self):
        self.run_js(r"""
assert.equal(g.scPadJobOf('STEM_VOCAL', path(1)).mode, 'STEMS');
assert.equal(job(3, 'BASS').mode, 'NONE');
assert.equal(job(1, 'INVALID').mode, 'NONE');
for (const [i, p] of parts.entries()) {
    const key = p.toUpperCase(), a = (i % 2) + 1, b = 3 - a;
    setup();
    set(b, i, false);
    set(a, (i+1)%4, false);
    const prev = status(), t = tile(a, key), j = job(a, key);
    assert.equal(t.text, j.text);
    assert.equal(t.light, j.light);
    assert.equal(t.on, j.state);
    assert.ok(down(a, key));
    assert.deepEqual(writes, [b+p, a+p]); // bring in the replacement before dropping the current part
    assert.ok(tile(a, key).out && g.scRelayHeld(path(a), j));
    assert.equal(tile(b, key).out, false);
    assert.equal(g.scRelayBusy(path(b), 0), i === 0);
    assert.equal(g.scRelayBusy(path(a), 2), i === 3);
    assert.ok(!down(b, key, {}));
    up();
    assert.equal(status(), prev);
    assert.deepEqual(writes, [b+p, a+p, a+p, b+p]);
    assert.ok(!tile(a, key).out);
}
g.scGuideA = root.scGuideA = 3;
g.scGuideB = root.scGuideB = 4;
assert.ok(!tile(1, 'DRUMS').text);
assert.ok(down(4, 'DRUMS'));
assert.equal(active(4,3).state, false);
up();
""")

    def test_mashup_manual_edits_and_reload(self):
        self.run_js(r"""
set(1, 0, false); set(1, 2, false); set(2, 1, false);
const orig = status();
assert.ok(down(1, 'MASHUP'));
assert.equal(status(), '1000:0111');
assert.ok(g.scRelayBusy(path(2), 0) && g.scRelayBusy(path(1), 2));
up();
assert.equal(status(), orig);
setup();
assert.ok(down(1, 'MASHUP'));
set(2, 3, false); // untouched by Relay: leave the user's new mute alone
set(1, 1, true);  // the DJ has already re-opened this one
writes.length = 0;
g.scRelayTick();
assert.equal(status(), '1111:1110');
assert.equal(g.scRelaySession, null);
assert.ok(!writes.includes('1Melody') && !writes.includes('2Drums'));
up();
setup();
set(2, 0, false);
assert.ok(down(1, 'VOCAL'));
tr(path(1)+'Track/TrackNetworkPath').string = '/new-track';
writes.length = 0;
g.scRelayTick();
assert.deepEqual(writes, ['2Vocal']); // the old track must not unmute the new one
up();
setup();
props.set(path(1)+'Track/TrackUri', {string:'stream:1'});
assert.ok(down(1, 'MELODY'));
tr(path(1)+'Track/TrackUri').string = 'stream:2'; // same local spool path
up();
assert.deepEqual(writes, ['1Melody']);
""")

    def test_fail_closed_and_ordered_rollback(self):
        self.run_js(r"""
for (const deny of [
    () => tr(path(1)+'PlayState').state = false,
    () => tr(path(2)+'Track/SongLoading').state = true,
    () => props.delete('/Engine/Master/QuantizeEnabled'),
    () => tr(path(2)+'Track/TrackNetworkPath').string = '',
    () => tr(path(2)+'Stems/VocalState').state = false,
    () => tr(path(1)+'Stems/Vocal').editable = false,
    () => props.delete(path(2)+'Stems/VocalBackgroundActive'),
    () => tr(path(2)+'BeatNumber').unnormalized = 0.2,
    () => tr(path(2)+'CurrentBPM').unnormalized = 121,
    () => tr(path(1)+'ExternalScratchWheelTouch').state = true,
    () => tr(mixer(2)+'Crossfader/PostCrossfadeLevel').value = 0,
    () => props.delete(mixer(1)+'Crossfader/PostCrossfadeLevel'),
    () => tr(mixer(2)+'Line').state = true,
    () => tr('/GUI/Scripted/EngineXStemRollEnabled').state = false,
    () => g.scStemRollSlots[2] = {},
    () => g.pStemsFxOut[0].translator.value = 1/16,
    () => g.scGuideB = 1,
    () => Config.device.name = 'JC11',
]) {
    setup();
    deny();
    assert.ok(!down(1, 'VOCAL'), String(deny));
    assert.deepEqual(writes, []);
}
setup();
set(2, 0, false);
tr(path(1)+'Stems/Vocal').refuse = true;
assert.equal(down(1, 'VOCAL'), false);
assert.equal(status(), '1111:0111');
assert.deepEqual(writes, ['2Vocal', '1Vocal', '2Vocal']);
assert.equal(g.scRelaySession, null);
setup();
set(2, 0, false);
tr(path(2)+'Stems/Vocal').refuse = true;
assert.equal(down(1, 'VOCAL'), false);
assert.deepEqual(writes, ['2Vocal']);
""")

    def test_latch_layer_and_stale_release(self):
        self.run_js(r"""
g.scRelayLatch = true;
assert.ok(down(2, 'BASS'));
up();
assert.ok(g.scRelayLive);
assert.ok(!down(2, 'BASS', {}));
assert.ok(g.scRelayLive);
assert.ok(!down(2, 'BASS'));
assert.equal(status(), '1111:1111');
assert.equal(owner.scRelayPath, '');
g.scRelayLatch = false;
assert.ok(down(1, 'DRUMS'));
const old = owner.scRelay;
g.scRelayCancel(owner); // layer switch
assert.equal(status(), '1111:1111');
up();
assert.ok(down(1, 'DRUMS'));
g.scRelayUp(old);
assert.ok(g.scRelayLive);
g.scCustomPadDecks = 0;
g.scRelayModeChanged();
assert.equal(status(), '1111:1111');
up();
""")

    def test_whole_bar_seek_cancels_on_either_deck(self):
        self.run_js(r"""
for (const d of [1,2]) for (const bars of [-2,-1,1,2]) {
    setup();
    tr('/Engine/Master/QuantizeEnabled').state = true;
    beat(3.75);
    assert.ok(down(1, 'VOCAL'));
    beat(3.92);
    g.scRelayTick();
    assert.ok(g.scRelaySession);
    beat(0.01);
    frames(d, bars * 4); // BeatNumber and the other deck's phase still match
    g.scRelayTick();
    assert.equal(g.scRelaySession, null);
    assert.deepEqual(writes, []);
    assert.equal(tr('/GUI/Scripted/EngineXRelayHeld').value, 0);
    up();
}
""")

    def test_pending_requires_source_clocks_and_accepts_a_late_position(self):
        self.run_js(r"""
for (const d of [1,2]) {
    for (const bad of [
        () => props.delete(path(d)+'Track/TrackPosition'),
        () => tr(path(d)+'Track/SampleRate').value = 0,
        () => tr(path(d)+'OriginalBPM').unnormalized = NaN,
    ]) {
        setup();
        tr('/Engine/Master/QuantizeEnabled').state = true;
        beat(0.8);
        bad();
        assert.equal(down(1, 'VOCAL'), false);
        assert.equal(g.scRelaySession, null);
        assert.deepEqual(writes, []);
    }
    for (const late of [true,false]) {
        setup();
        tr('/Engine/Master/QuantizeEnabled').state = true;
        beat(0.8);
        assert.ok(down(1, 'DRUMS'));
        const pos = tr(path(d)+'Track/TrackPosition'), first = pos.unnormalized;
        beat(1.01);
        const next = pos.unnormalized;
        pos.unnormalized = first; // Planck delivered BeatNumber first
        g.scRelayTick();
        assert.deepEqual(writes, []);
        assert.ok(g.scRelaySession);
        if (late) {
            pos.unnormalized = next;
            g.scRelayTick();
            assert.deepEqual(writes, ['1Drums']);
        } else {
            beat(1.2);
            pos.unnormalized = first; // a frozen position cannot authorize a cut
            g.scRelayTick();
            assert.equal(g.scRelaySession, null);
            assert.deepEqual(writes, []);
        }
        up();
    }
}
""")

    def test_distinct_source_tempos_and_frame_first_readback(self):
        self.run_js(r"""
tr('/Engine/Master/QuantizeEnabled').state = true;
tr('/Client/Preferences/Profile/Application/QuantizeToGrid').string = '4';
beat(1.5);
assert.ok(down(1, 'BASS'));
for (const next of [1.9, 2.3, 2.7, 3.1, 3.5, 3.9]) {
    beat(next);
    g.scRelayTick();
    assert.ok(g.scRelaySession); // different native BPM and sample rates, synced playback
}
for (const d of [1,2]) frames(d, 0.11);
g.scRelayTick();
assert.deepEqual(writes, []);
for (const d of [1,2]) tr(path(d)+'BeatNumber').unnormalized = 0.01;
g.scRelayTick();
assert.deepEqual(writes, ['1Bass']);
up();
""")

    def test_quantize_clock_and_short_tap(self):
        self.run_js(r"""
tr('/Engine/Master/QuantizeEnabled').state = true;
tr('/Client/Preferences/Profile/Application/QuantizeToGrid').string = '1/2';
beat(3.72);
assert.ok(down(1, 'MELODY'));
assert.equal(writes.length, 0);
assert.ok(tile(1, 'MELODY').text.endsWith('…'));
up();
beat(0);
g.scRelayTick();
assert.equal(writes.length, 0);
beat(3.72);
assert.ok(down(1, 'MELODY'));
beat(3.92);
g.scRelayTick();
assert.equal(writes.length, 0);
beat(0.01);
g.scRelayTick();
assert.deepEqual(writes, ['1Melody']);
assert.ok(tile(1, 'MELODY').out);
up();
writes.length = 0;
beat(1.24);
assert.ok(down(1, 'MELODY'));
set(2,1,false); // manual change before the cut cancels it
beat(1.51);
g.scRelayTick();
assert.deepEqual(writes, []);
assert.equal(g.scRelaySession, null);
""")

STUBS = r"""
const assert = require('node:assert/strict');
const parts = ['Vocal','Melody','Bass','Drums'];
const path = d => '/Engine/Deck'+d+'/', mixer = d => '/Engine/Mixer/Channel'+d+'/';
const props = new Map(), tr = p => props.get(p), writes = [];
const Config = {device:{name:'JC11S'}}, Planck = {getProperty(p){return tr(p) ? {translator: tr(p)} : null}};
const g = {Planck, Config, scStemsFx:true, scGuideA:1, scGuideB:2, scRelayLatch:false, scCustomPadDecks:30,
           scRelaySession:null, scRelaySerial:0, scRelayLive:false}, owner = {};
g.scGlobalConfig = g;
const root = {Planck, scBoard:'JC11S', scGuideA:1, scGuideB:2, scStemRollEnabled:true, scRelayHeldRef:true};
root.root = root;
function bind(scope, code) {
    return new Function('scope', 'with(scope) { return ('+code+') }')(scope);
}
for (const [k,v] of Object.entries(source.controller)) g[k] = bind(g, v);
root.scRelayTile = bind(root, source.screen);
function tile(d, key) {
    root.scCustomPadsNow = ['STEM_RELAY_'+key];
    return bind({root, Planck, scRightDeck:false, scPadPage:0, deckIndex:d}, source.tile)(0);
}
const job = (d,key) => g.scPadJobOf('STEM_RELAY_'+key, path(d));
function down(d,key,o=owner) {
    const j = job(d,key);
    return j.mode !== 'NONE' && g.scPadJobPress(j,path(d),o,0,127,0);
}
function up() {g.scPadJobRelease(owner,0,true,0)}
function active(d,i) {return tr(path(d)+'Stems/'+parts[i]+'BackgroundActive')}
function set(d,i,on) {active(d,i).state = on}
function status() {
    return [1,2].map(d => parts.map((_,i) => Number(active(d,i).state)).join('')).join(':');
}
function frames(d, beats) {
    const rate = tr(path(d)+'Track/SampleRate').value;
    const original = tr(path(d)+'OriginalBPM').unnormalized;
    tr(path(d)+'Track/TrackPosition').unnormalized += beats * rate * 60 / original;
}
function beat(value) {
    for (const d of [1,2]) {
        const b = tr(path(d)+'BeatNumber');
        frames(d, (value - b.unnormalized + 4) % 4);
        b.unnormalized = value;
    }
}
function setup() {
    props.clear();
    writes.length = 0;
    Config.device.name = 'JC11S';
    g.scGuideB = 2;
    g.scStemRollSlots = [];
    g.pStemsFxOut = [1,2,3,4].map(() => ({translator:{value:0}}));
    props.set('/Engine/Master/QuantizeEnabled',{state:false});
    props.set('/Client/Preferences/Profile/Application/QuantizeToGrid',{string:'1'});
    props.set('/GUI/Scripted/EngineXStemRollEnabled',{state:true});
    props.set('/GUI/Scripted/EngineXRelayHeld',{value:0});
    for (let d=1; d<=4; ++d) {
        const put = (suffix,v) => props.set(path(d)+suffix,v);
        put('Track/SongLoaded',{state:true});
        put('Track/SongLoading',{state:false});
        put('Track/TrackNetworkPath',{string:'/song'+d});
        put('PlayState',{state:true});
        put('CurrentBPM',{unnormalized:120});
        put('OriginalBPM',{unnormalized:d === 1 ? 100 : 150});
        put('Track/SampleRate',{value:d === 1 ? 44100 : 48000});
        put('Track/TrackPosition',{unnormalized:960000});
        put('BeatNumber',{unnormalized:0});
        put('ExternalScratchWheelTouch',{state:false});
        props.set(mixer(d)+'Line',{state:false});
        props.set(mixer(d)+'Crossfader/PostCrossfadeLevel',{value:.7});
        for (const [i,name] of parts.entries()) {
            const stem = 'Stems/'+name;
            put(stem+'State',{state:true});
            put(stem+'BackgroundActive',{state:true});
            put(stem,{editable:true,set state(v){
                assert.equal(v,true);
                writes.push(d+name);
                if(!this.refuse) set(d,i,!active(d,i).state);
            }});
        }
    }
}
setup();
"""


if __name__ == "__main__":
    unittest.main()
