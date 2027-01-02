"""Exercise emitted JC11S Shift+ROLL routing, lamps and screen in one Planck fixture."""
import json
import re
import shutil
import subprocess
import unittest

if __package__:  # CI: python -m unittest tools/az01-packer/test_....py
    from .test_prime4plus_performance_pads import SETUP, bp, function
else:  # direct execution or discovery in the packer directory
    from test_prime4plus_performance_pads import SETUP, bp, function


def _binding(source, key):
    m = re.search(r"^    readonly property \w+ " + key + r": (\{\n[\s\S]*?^    \}|[^\n]+)$", source, re.M)
    if not m:
        raise AssertionError(key)
    return m.group(1)


def _handler(source, key):
    m = re.search(r"^    " + key + r": (\{\n[\s\S]*?^    \}|[^\n]+)$", source, re.M)
    if not m:
        raise AssertionError(key)
    return "function () { " + m.group(1) + " }"


def _functions(source, names):
    return {name: function(source, name) for name in names.split()}


@unittest.skipUnless(shutil.which("node"), "requires Node")
class ShiftRollLayer(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        edits = bp.edits(False, board="JC11S")
        cs, gui = "ControlSurfaceModules/ControlSurfaceModules/", "Skins/Embedded/"

        def emitted(path):
            return "\n".join(change[1] for change in edits[path + ".qml"])

        config = emitted(cs + "GlobalAssignmentConfig")
        actions = emitted(cs + "ActionPads")
        modes = emitted(cs + "PadModeSelect")
        tiles = emitted(gui + "Items/Pads/Pads")
        main = emitted(gui + "EmbeddedMain")
        cls.led = emitted(cs + "private/ActionPadRGBLed")
        cls.tiles, cls.config, cls.modes, cls.main = tiles, config, modes, main

        # The vendor singleAction has just these two triggers. Apply the actual
        # generator edits over both branches, rather than calling the new helper directly.
        action = """function () {
                        if (globalConfig.shift) {
                            Planck.getProperty(
                                `${deckConfig.activeDeckPath}PadModeButton${model.index}ShiftPressed`
                            ).translator.trigger()
                        } else {
                            Planck.getProperty(
                                `${deckConfig.activeDeckPath}PadModeButton${model.index}Pressed`
                            ).translator.trigger()
                        }
                    }"""
        for old, new in edits[cs + "PadModeSelect.qml"]:
            if old in action:
                action = action.replace(old, new, 1)
        if "scRollModePress" not in action or "scPadModeSlot" not in action:
            raise AssertionError("physical mode assignment not patched")
        led = re.search(r"readonly property bool lit: ([\s\S]+?)\n            readonly property bool flash:", modes)
        cls.fx = dict(
            config=_functions(config, "scRollModePress scRollButtonIndex scIsRollLayer scLeaveRollLayer scRollLayerJob "
                               "scRollInput scRollInputReady scRollLayerStop "
                              "scBeatJumpBit scDeckSlotFromPath scIsKeyShift scSetKeyShift scSetBeatJump scIsCustomBeatJump "
                              "scSetCustomBeatJump scIsCustomPads scSetCustomPads scCustomToken scPadTranslator scPadModeSlot "
                              "scPadJob scPadJobOf scPadJobPress scPadJobRelease scStemRollGrid scStemRollStart scStemRollSend "
                              "scStemRollSet scStemRollHeld scStemRollDown scStemRollUp scStemRollTick"),
            events={name: _handler(config, name) for name in (
                "onShiftChanged", "onScRollLayerDecksChanged", "onScRollShiftLayerChanged", "onScRollShiftReadyChanged")},
            bindings={key: _binding(config, key) for key in ("scRollShiftLayer", "scRollShiftReady", "scRollLayerDecks")},
            main=_functions(main, "scStemRollLit scPublishRollShift"),
            ready=re.search(r"readonly property bool scRollShiftLayerOn: ([\s\S]*?)\n\s*readonly property", main).group(1),
            reload=function(modes.split('"Track/SongLoaded"', 1)[1], "onStateChanged"),
            modes=_functions(modes, "scLeaveCustomPads scEndRollLayer onActiveDeckPathChanged onPadsModeChanged"),
            action=action, modeLit=led.group(1), modeOn=_binding(modes, "scRollLayerOn"),
            slots=json.loads(_binding(config, "scPadModeSlotAll")),
            pads=_functions(actions, "setValue"), tiles=_functions(tiles, "scPadTile scRollLayerTile scRollInput scRollInputReady"),
            screenOn=_binding(tiles, "scRollLayerOn"),
            led={name: _binding(cls.led, name) for name in ("scJob", "pScJobEnabled", "scPadsEnabled")},
            stop={name: function(modes.split('deckConfig.activeDeckPath + "' + name + '") : null', 1)[1],
                                 "onStateChanged") for name in ("Track/Stemmed", "PlayState", "Stems/VocalState",
                                                                "Stems/DrumsState", "Stems/VocalBackgroundActive",
                                                                "Stems/DrumsBackgroundActive")},
            screenShift=re.search(r"readonly property bool scShiftHeld: ([^\n]+)", main).group(1),
            select=next(new for old, new in edits[gui + "Items/Pads/PadModeSelectDialogue.qml"]
                        if "padViewMode = model.identifier" in old and "EngineXRollLayerDeck" in new),
        )

    def run_js(self, body):
        src = "const input = " + json.dumps(self.fx, ensure_ascii=False) + ";\n" + SETUP + FIXTURE + body
        result = subprocess.run(["node", "-"], input=src, encoding="utf-8", capture_output=True, timeout=20)
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)

    def test_wiring_and_board_scope(self):
        self.assertIn("active: pads.scRollLayerOn || pads.scCustomPads", self.tiles)
        self.assertIn("model: pads.scRollLayerOn ? 8 :", self.tiles)
        self.assertIn("!pads.scCustomPads && !pads.scRollLayerOn", self.tiles)
        self.assertIn("module.scRollLayerOn ? model.index === globalConfig.scRollButtonIndex()", self.modes)
        self.assertIn("scRollLayerOn ? globalConfig.scPadTranslator", self.modes)
        self.assertIn("Component.onDestruction: module.scEndRollLayer()", self.modes)
        for field in ("Track/SongLoaded", "Track/SongLoading", "Track/TrackNetworkPath", "Track/TrackUri"):
            self.assertIn(field, self.modes)
        self.assertIn("globalConfig.scPadJob(deckConfig, padIndex)", self.led)
        self.assertIn("globalConfig.scStemRollHeld(deckConfig.activeDeckPath, scJob)", self.led)
        self.assertIn("scRollLayerDeckRefs", self.main)
        for key in ("EngineXRollShiftLayer", "EngineXRollShiftReady", "EngineXRollLayerDeck"):
            self.assertIn(key, self.main)
            self.assertIn(key, self.config)
        other = bp.edits(False, board="JC11")
        for path in ("GlobalAssignmentConfig", "ActionPads", "PadModeSelect"):
            changes = other["ControlSurfaceModules/ControlSurfaceModules/" + path + ".qml"]
            self.assertNotIn("scRollLayer", "\n".join(new for _, new in changes))

    def test_original_mode_and_explicit_custom_mapping(self):
        self.run_js(r"""
press(2, true);
press(2, false);
assert.deepEqual(native, [path(1)+'PadModeButton2ShiftPressed',path(1)+'PadModeButton2Pressed']);
assert.equal(g.scRollLayerDecks,0);
hit(1,1); hit(1,0); assert.deepEqual(stock,[[1,1],[1,0]]);
enable();
press(3,true);
assert.equal(native.at(-1),path(1)+'PadModeButton3ShiftPressed');
g.scPadModeSlots[2]='CUSTOM';
press(2,false);
assert.ok(g.scIsCustomPads(path(1)));
const saved = JSON.stringify([g.scPadModeSlots,g.scCustomPads]);
press(2,true);
assert.equal(g.scCustomPadDecks,0);
assert.equal(g.scRollLayerDecks,2);
assert.deepEqual(buttons.map(b=>b.lit),[false,false,true,false]);
press(2,false);
assert.equal(g.scRollLayerDecks,0);
assert.ok(g.scIsCustomPads(path(1)));
assert.equal(JSON.stringify([g.scPadModeSlots,g.scCustomPads]),saved);
assert.equal(native.length,3);
Config.device.primaryPadModes=['CUES','LOOPS','SLICER','ROLL'];
press(3,true);
assert.deepEqual(buttons.map(b=>b.lit),[false,false,false,true]);
press(3,true); assert.equal(g.scRollLayerDecks,0);
Config.device.primaryPadModes=undefined;
press(2,true); assert.equal(g.scRollLayerDecks,2);
press(0,true); assert.ok(g.scIsKeyShift(path(1)));
assert.equal(g.scRollLayerDecks,0);
press(2,true); assert.equal(g.scKeyShiftDecks,0);
assert.equal(g.scRollLayerDecks,2);
assert.deepEqual(sent,[]);
""")

    def test_exiting_layer_reselects_lit_native_button_without_toggling(self):
        self.run_js(r"""
enable();
deckConfig.padsMode='ROLL';
prop(path(1)+'PadModeButton2Lit').state=true;
press(2,true); hit(1,1);
assert.equal(g.scStemRollCount,1);
press(2,false); hit(1,0);
assert.equal(g.scRollLayerDecks,0);
assert.equal(g.scStemRollCount,0);
assert.deepEqual(sent.map(m=>m.op),['down','up']);
assert.deepEqual(stock,[]);
const roll=path(1)+'PadModeButton2Pressed';
assert.deepEqual(native,[path(1)+'PadModeButton3Pressed',roll]);
press(2,false); // ordinary repeat still reaches the native secondary mode
press(2,true); press(0,false); // an unlit button needs no intermediate press
assert.deepEqual(native.slice(2),[roll,path(1)+'PadModeButton0Pressed']);
""")

    def test_physical_presses_screen_and_fixed_durations_with_echo_off(self):
        self.run_js(r"""
enable(); press(2,true);
assert.equal(view.scRollLayerOn,true);
assert.equal(g.scStemsFx,false);
assert.equal(g.scPadJobOf('VOCAL_ROLL_1/8',path(1)).mode,'NONE');
assert.equal(g.scPadJob({activeDeckPath:path(2)},1),null);
assert.equal(g.scStemRollCount,0);
for(let n=1;n<=8;n++) {
    const drum=n>4, div=[8,4,2,1][(n-1)%4], label=div===1?'1':'1/'+div;
    const job=g.scPadJob(deckConfig,n);
    assert.deepEqual([job.mode,job.part,job.div],['STEM_ROLL',drum?2:0,div]);
    assert.equal(view.scPadTile(n-1).text,(drum?'Drums ':'Vocal ')+label);
    assert.equal(view.scPadTile(n-1).note,'');
    hit(n,1); hit(n,1);
    assert.equal(view.scPadTile(n-1).out,true);
    assert.equal(g.scStemRollHeld(path(1),job),true);
    const down=sent.at(-1);
    assert.deepEqual([down.op,down.deck,down.part,down.div,down.start],['down','1',drum?'2':'0',String(div),'-1']);
    hit(n,0);
    assert.equal(view.scPadTile(n-1).out,false);
    assert.deepEqual([sent.at(-1).op,sent.at(-1).id],['up',down.id]);
}
assert.equal(sent.length,16);
prop('/Engine/Master/QuantizeEnabled').state=true;
prop('/Client/Preferences/Profile/Application/QuantizeToGrid').string='1/2';
prop(path(1)+'BeatNumber').unnormalized=2.375;
hit(1,1); hit(6,1); hit(2,1); hit(1,0);
assert.equal(sent.at(-1).start,'99000');
assert.equal(g.scStemRollCount,2);
g.scStemRollTick(true,false,true); // editing an unrelated Custom job
g.scStemRollTick(false,true);
assert.deepEqual(sent.slice(-2).map(m=>m.op),['keep','keep']);
assert.equal(g.scStemRollCount,2);
press(2,true);
assert.equal(g.scStemRollCount,0);
assert.deepEqual(sent.slice(-2).map(m=>m.op),['up','up']);
hit(2,0); hit(6,0);
assert.deepEqual([stock,native,writes],[[],[],[]]);
""")

    def test_shift_lower_row_builds_with_the_saved_curve_space_and_quantize(self):
        self.run_js(r"""
const saved=JSON.stringify([g.scPadModeSlots,g.scCustomPads]);
let binds=0;
g.scPerformanceReady=false;
g.scBindPerformance=()=>{g.scPerformanceReady=true; binds++};
enable(); press(2,true);
assert.equal(binds,1);
assert.equal(g.scStemsFx,false);
prop('/Engine/Master/QuantizeEnabled').state=true;
prop('/Client/Preferences/Profile/Application/QuantizeToGrid').string='1/2';
prop(path(1)+'BeatNumber').unnormalized=2.375;
g.shift=true;
assert.equal(view.scPadTile(0).text,'Vocal 1/8');
for(const [curve,name] of ['even','late','early'].entries()) for(const space of [false,true]) {
    g.scBuildCurve=name; g.scBuildSpace=space;
    for(const [column,beats] of [4,8,16,32].entries()) {
        const n=5+column, div=0x1000+(curve+(space?8:0))*256+beats;
        const job=g.scPadJob(deckConfig,n), tile=view.scPadTile(n-1);
        assert.deepEqual([job.mode,job.part,job.div,job.lamp],['STEM_ROLL',2,div,33+column]);
        assert.equal(job.light,'#ff9b42');
        assert.deepEqual([tile.text,tile.light,tile.out],['AutoBuildUp '+beats,job.light,false]);
        assert.equal(g.scPadJobOf('AUTO_BUILD_UP_'+beats,path(1)).mode,'NONE'); // custom still needs its switch
        hit(n,1); hit(n,1);
        const down=sent.at(-1);
        assert.deepEqual([down.op,down.deck,down.part,down.div,down.start],['down','1','2',String(div),'99000']);
        assert.equal(view.scPadTile(n-1).out,true);
        assert.equal(g.scStemRollHeld(path(1),job),true);
        hit(n,0);
        assert.deepEqual([sent.at(-1).op,sent.at(-1).id],['up',down.id]);
        assert.equal(view.scPadTile(n-1).out,false);
    }
}
assert.equal(sent.length,48);
assert.equal(JSON.stringify([g.scPadModeSlots,g.scCustomPads]),saved);
assert.deepEqual([stock,native,writes],[[],[],[]]);
""")

    def test_shift_transitions_keep_the_held_pad_and_do_not_release_a_newer_press(self):
        self.run_js(r"""
enable(); press(2,true); hit(1,1);
g.shift=true; hit(6,1);
const build=sent.at(-1);
g.shift=false;
assert.equal(g.scStemRollHeld(path(1),g.scPadJob(deckConfig,6)),true);
assert.equal(view.scPadTile(5).text,'AutoBuildUp 8');
assert.equal(view.scPadTile(5).out,true);
assert.equal(view.scPadTile(4).text,'Drums 1/8');
assert.equal(view.scPadTile(0).out,true);
g.scStemRollTick(false,true);
assert.deepEqual([sent.at(-1).op,sent.at(-1).id],['keep',build.id]);
hit(6,0);
assert.deepEqual([sent.at(-1).op,sent.at(-1).id],['up',build.id]);
assert.equal(view.scPadTile(5).text,'Drums 1/4');
hit(7,1); g.shift=true; // no re-trigger when Shift goes down after a plain drum hold
assert.equal(g.scStemRollHeld(path(1),g.scPadJob(deckConfig,7)),true);
assert.equal(view.scPadTile(6).text,'Drums 1/2');
assert.equal(view.scPadTile(6).out,true);
assert.equal(view.scPadTile(4).text,'AutoBuildUp 4');
hit(5,1); const newer=sent.at(-1);
assert.equal(newer.op,'down');
hit(7,0);
assert.equal(sent.at(-1).id,newer.id);
assert.equal(view.scPadTile(4).out,true);
assert.equal(view.scPadTile(6).out,false);
assert.equal(g.scStemRollCount,2);
mod.reload(); hit(5,0); hit(1,0);
assert.equal(g.scStemRollCount,0);
assert.deepEqual(sent.slice(-2).map(m=>m.id),[sent[0].id,newer.id]);
assert.deepEqual(sent.slice(-2).map(m=>m.op),['up','up']);
assert.deepEqual([stock,native,writes],[[],[],[]]);
""")

    def test_build_requires_the_layer_and_a_playing_unmuted_drum(self):
        self.run_js(r"""
enable(); g.shift=true;
assert.equal(g.scPadJob(deckConfig,5),null);
assert.equal(g.scPadJobOf('LAST_WORD_1',path(1),true).mode,'NONE');
press(2,true); g.shift=true;
g.scPerformanceReady=false; hit(5,1); hit(5,0); g.scPerformanceReady=true;
g.leftParameter=true; hit(6,1); hit(6,0); g.leftParameter=false;
const play=prop(path(1)+'PlayState');
play.state=false;
assert.equal(view.scPadTile(0).note,'');
assert.equal(view.scPadTile(6).note,'');
assert.equal(view.scPadTile(6).text,'AutoBuildUp 16');
hit(7,1); play.state=true; hit(7,1); hit(7,0);
const muted=prop(path(1)+'Stems/DrumsBackgroundActive');
muted.state=false;
assert.equal(view.scPadTile(7).note,'Unmute drums');
hit(8,1); muted.state=true; hit(8,0);
g.scStemsFx=true;
const custom=g.scPadJobOf('AUTO_BUILD_UP_8',path(1));
assert.equal(custom.mode,'STEM_ROLL');
assert.equal(g.scPadJobPress(custom,path(1),{},0,1,123),false); // Shift is not a custom shortcut
g.scStemsFx=false;
assert.deepEqual(sent,[]);
hit(5,1);
assert.equal(g.scStemRollCount,1);
root.scRollShiftLayer=false; root.scPublishRollShift(); g.shift=false; hit(5,0);
assert.equal(g.scStemRollCount,0);
assert.deepEqual(sent.map(m=>m.op),['down','up']);
assert.deepEqual([stock,native,writes],[[],[],[]]);
""")

    def test_engine_stems_can_play_before_part_state_and_drop_independently(self):
        self.run_js(r"""
const p=path(1), file=prop(p+'Track/Stemmed');
file.state=true;
prop(p+'Stems/VocalState').state=false;
const get=Planck.getProperty;
Planck.getProperty=k=>k===p+'Stems/DrumsState'?null:get(k); // late registration
enable(); press(2,true);
for (const n of [2,7]) {
    assert.equal(lamp(n).scPadsEnabled,true);
    assert.equal(lamp(n).scJob.state,p+'Track/Stemmed');
    assert.equal(view.scPadTile(n-1).note,'');
    hit(n,1);
    assert.equal(view.scPadTile(n-1).out,true);
    assert.equal(g.scStemRollHeld(p,lamp(n).scJob),true);
}
assert.deepEqual(sent.map(x=>[x.op,x.part,x.div]),[['down','0','4'],['down','2','2']]);
const [voice,drum]=sent;
change('Stems/VocalState',true); // per-part readiness arriving is not a new press
assert.equal(lamp(2).scJob.state,p+'Stems/VocalState');
assert.equal(sent.length,2);
change('Stems/VocalBackgroundActive',false);
assert.equal(lamp(2).scPadsEnabled,false);
assert.equal(view.scPadTile(1).note,'Unmute vocal');
assert.deepEqual([sent.at(-1).op,sent.at(-1).id],['up',voice.id]);
assert.equal(g.scStemRollCount,1);
assert.equal(view.scPadTile(6).out,true);
change('Stems/VocalBackgroundActive',true); hit(2,0);
assert.equal(sent.length,3);
g.shift=true; hit(6,1); g.shift=false;
const build=sent.at(-1);
assert.deepEqual([build.op,build.part,+build.div&255,+build.div>>12],['down','2',8,1]);
assert.equal(view.scPadTile(5).text,'AutoBuildUp 8');
assert.equal(view.scPadTile(5).out,true);
hit(7,0); // release of the superseded drum pad does not end the build
assert.equal(sent.at(-1).id,build.id);
change('Stems/DrumsBackgroundActive',false);
assert.equal(lamp(6).scPadsEnabled,false);
assert.deepEqual([sent.at(-1).op,sent.at(-1).id],['up',build.id]);
assert.equal(g.scStemRollCount,0);
hit(6,0);
Planck.getProperty=get;
hit(1,1); change('Stems/VocalState',false);
assert.equal(g.scStemRollCount,0);
hit(1,0);
hit(1,1); change('Track/Stemmed',false);
assert.equal(g.scStemRollCount,0);
assert.equal(view.scPadTile(0).note,'Need stems');
assert.equal(lamp(1).scPadsEnabled,false);
hit(1,0);
assert.deepEqual([stock,native,writes],[[],[],[]]);
""")

    def test_native_fallback_is_track_bound_and_never_assumes_audibility(self):
        self.run_js(r"""
const p=path(1), get=Planck.getProperty;
const uri=prop(p+'Track/TrackUri'), net=prop(p+'Track/TrackNetworkPath');
prop(p+'Track/Stemmed').state=true;
prop(p+'Stems/DrumsState').state=false;
enable(); press(2,true); g.shift=true;
for (const [key,value] of [['Track/SongLoading',true],['Track/SongLoaded',false],
        ['Track/Stemmed',false],['Stems/DrumsBackgroundActive',false]]) {
    const t=prop(p+key), old=t.state;
    t.state=value;
    assert.equal(lamp(5).scPadsEnabled,false,key);
    assert.ok(view.scPadTile(4).note,key);
    hit(5,1); t.state=old; hit(5,0);
}
Planck.getProperty=k=>k===p+'Stems/DrumsBackgroundActive'?null:get(k);
assert.equal(view.scPadTile(4).note,'Unmute drums');
assert.equal(lamp(5).scPadsEnabled,false);
hit(5,1); hit(5,0);
Planck.getProperty=get;
uri.string=''; net.string='';
assert.equal(view.scPadTile(4).note,'Need stems');
hit(5,1); hit(5,0);
net.string='net://local/usb/one.wav';
assert.equal(view.scPadTile(4).note,'');
prop(p+'Track/CueAction').value=1;
prop(p+'PlayState').state=false;
hit(5,1); hit(5,0);
assert.equal(view.scPadTile(4).note,''); // no "Play track", but no preview transport
prop(p+'Track/CueAction').value=0;
prop(p+'PlayState').state=true;
const stale=g.scPadJob(deckConfig,5);
net.string='net://local/usb/two.wav';
assert.equal(g.scPadJobPress(stale,p,{},0,1,123),false);
assert.deepEqual(sent,[]);
for (const lose of [()=>uri.string='file:///other.wav',()=>net.string='net://local/usb/three.wav',
        ()=>prop(p+'Track/SongLoading').state=true,()=>prop(p+'Track/SongLoaded').state=false,
        ()=>prop(p+'Track/Stemmed').state=false]) {
    hit(5,1);
    const down=sent.at(-1);
    assert.equal(down.op,'down');
    lose(); g.scStemRollTick(false,true);
    assert.equal(g.scStemRollCount,0);
    assert.deepEqual([sent.at(-1).op,sent.at(-1).id],['up',down.id]);
    hit(5,0);
    prop(p+'Track/SongLoading').state=false;
    prop(p+'Track/SongLoaded').state=true;
    prop(p+'Track/Stemmed').state=true;
}
hit(5,1); change('PlayState',false); hit(5,0);
assert.equal(g.scStemRollCount,0);
assert.deepEqual(sent.map(x=>x.op),Array(6).fill(['down','up']).flat());
prop(p+'PlayState').state=true; g.shift=false;
g.scStemsFx=true;
const custom=g.scPadJobOf('AUTO_BUILD_UP_8',p);
assert.equal(custom.mode,'STEM_ROLL');
assert.equal(g.scPadJobPress(custom,p,{},0,1,123),false); // custom's per-part gate is unchanged
assert.deepEqual([stock,native,writes],[[],[],[]]);
""")

    def test_no_stock_trigger_or_orphan_up_when_not_ready(self):
        self.run_js(r"""
enable();
root.scOff=key=>key==='dsp-guards'; root.scPublishRollShift();
assert.equal(raw.state,true); assert.equal(ready.state,false);
press(2,true);
assert.equal(view.scPadTile(0).note,'Check stems / DSP');
hit(1,1); hit(1,0); root.scOff=()=>false; root.scPublishRollShift();
for (const [name,n,note] of [['Stems/VocalState',1,'Need stems'],['Stems/DrumsState',5,'Need stems'],
      ['Stems/DrumsBackgroundActive',6,'Unmute drums'],['Stems/VocalBackgroundActive',4,'Unmute vocal'],['PlayState',8,'']]) {
    const t=prop(path(1)+name); t.state=false;
    assert.equal(view.scPadTile(n-1).note,note);
    hit(n,1); t.state=true; hit(n,1); hit(n,0);
}
g.shift=true;
hit(3,1); g.shift=false; press(0,false); hit(3,0);
assert.equal(g.scRollLayerDecks,0);
assert.deepEqual([sent,stock,writes],[[],[],[]]);
assert.deepEqual(native,[path(1)+'PadModeButton0Pressed']);
hit(4,1); press(2,true); hit(4,0);
assert.deepEqual(stock,[[4,1],[4,0]]); // stock down predates the bank
assert.deepEqual(sent,[]);
""")

    def test_two_decks_have_independent_handles(self):
        self.run_js(r"""
enable(); press(2,true); hit(1,1);
g.shift=true; assert.equal(g.scRollModePress(path(2),2),true); g.shift=false;
const other={}, job=g.scPadJob({activeDeckPath:path(2)},8);
assert.ok(g.scPadJobPress(job,path(2),other,0,1,123));
assert.equal(g.scRollLayerDecks,6);
assert.equal(g.scStemRollCount,2);
mod.reload(); hit(1,0);
assert.equal(g.scRollLayerDecks,4);
assert.equal(g.scStemRollCount,1);
assert.deepEqual([sent.at(-1).op,sent.at(-1).deck],['up','1']);
assert.ok(g.scStemRollHeld(path(2),job));
g.scPadJobRelease(other,0,true,124);
assert.deepEqual([sent.at(-1).op,sent.at(-1).deck],['up','2']);
assert.equal(g.scStemRollCount,0);
""")

    def test_cancel_on_disable_screen_deck_and_reload(self):
        self.run_js(r"""
enable(); press(2,true);
hit(7,1); ready.state=false;
assert.equal(g.scStemRollCount,0); hit(7,0);
assert.equal(view.scPadTile(6).note,'Check stems / DSP');
ready.state=true; hit(2,1);
root.scRollShiftLayer=false; root.scPublishRollShift(); hit(2,0);
assert.equal(g.scStemRollCount,0); assert.equal(g.scRollLayerDecks,0);
enable(); assert.equal(g.scRollLayerDecks,0);
press(2,true); hit(1,1);
const dialog = {padModeSelect:{deckIndex:1,padViewDeckModeSelect:{}},model:{identifier:'CUES'},Planck};
bind(dialog,{choose:'function () {'+input.select+'}'},{});
dialog.choose(); hit(1,0); assert.equal(g.scStemRollCount,0);
press(2,true); hit(4,1);
deckConfig.activeDeckPath=path(3);
mod.onActiveDeckPathChanged(); hit(4,0);
assert.equal(g.scStemRollCount,0); assert.equal(g.scRollLayerDecks,0);
press(2,true); hit(8,1); assert.equal(sent.at(-1).deck,'3');
mod.reload(); hit(8,0);
assert.equal(g.scStemRollCount,0);
assert.deepEqual(sent.map(m=>m.op),Array(5).fill(['down','up']).flat());
assert.deepEqual([stock,native,writes],[[],[],[]]);
""")


FIXTURE = r"""
const native=[], stock=[];
const scripted = name=>prop('/GUI/Scripted/EngineX'+name);
const raw=scripted('RollShiftLayer'), ready=scripted('RollShiftReady');
function enable() { root.scRollShiftLayer=true; root.scPerformanceMode="standard"; root.scPublishRollShift(); }
Config.device.primaryPadModes=['CUES','LOOPS','ROLL','SLICER'];
Object.assign(g,{scKeyShiftDecks:0,scCustomPadDecks:0,scCustomPads:Array(16).fill('CUE1'),scStemsFx:false,
    scBeatJumpDecks:0,scCustomBeatJumpDecks:0,scRollShiftRef:null,scRollReadyRef:null,scRollDeckRefs:[],
    scPadModeSlots:Array(4).fill('Default'),scPadModeSlotAll:input.slots,shift:false,leftParameter:false});
Object.assign(deckConfig,{name:'Left',padsMode:'CUES',padIndexOffset:4,performanceModesEnabled:true});
for (let i=1;i<=4;i++) {
    prop(path(i)+'Track/SongLoaded').state=true;
    prop(path(i)+'Track/SongLoading').state=false;
    prop(path(i)+'Track/TrackUri').string='file:///track-'+i+'.wav';
}
Object.assign(mod,{scLastDeckPath:path(1),scRollOwnerPath:'',scCustomOwnerIndex:-1});
Object.defineProperty(mod,'scCustomPadsOn',{get:()=>g.scIsCustomPads(deckConfig.activeDeckPath)});
function getter(obj,key,src,context) {
    const body=src.startsWith('{')?src:'{return ('+src+')}';
    const read=Function('ctx','obj','with(ctx){with(obj){return (function () '+body+')}}')(context,obj);
    Object.defineProperty(obj,key,{get:read});
}
for(const [key,src] of Object.entries(input.bindings)) getter(g,key,src,ctx);
bind(g,input.events,ctx);
let shiftHeld=false;
Object.defineProperty(g,'shift',{get(){return shiftHeld},set(value){shiftHeld=value; g.onShiftChanged()}});
root.scShiftProp=Planck.getProperty('/GUI/Scripted/EngineXShift');
getter(root,'scShiftHeld',input.screenShift,{root,Planck});
bind(mod,{...input.modes,reload:input.reload},{...ctx,module:mod});
getter(mod,'scRollLayerOn',input.modeOn,{...ctx,module:mod});
function link(t,name) {
    const old=Object.getOwnPropertyDescriptor(t,'state');
    Object.defineProperty(t,'state',{get:old.get,set(value){
        if(value===old.get()) return;
        old.set(value);
        g[name]();
    }});
}
link(raw,'onScRollShiftLayerChanged'); link(ready,'onScRollShiftReadyChanged');
for(let n=1;n<=4;n++) link(scripted('RollLayerDeck'+n),'onScRollLayerDecksChanged');
const buttons=[0,1,2,3].map(index=>{
    const button={pLit:Planck.getProperty(path(1)+'PadModeButton'+index+'Lit')};
    const context={...ctx,module:mod,button,model:{index},pLit:button.pLit};
    bind(button,{press:input.action},context);
    getter(button,'lit',input.modeLit,context);
    for(const verb of ['Pressed','ShiftPressed']) {
        const p=path(1)+'PadModeButton'+index+verb;
        prop(p).trigger=()=>native.push(p);
    }
    return button;
});
function press(index,shift) { g.shift=shift; buttons[index].press(); g.shift=false; }
Object.assign(root,{scT:s=>s,scBoard:'JC11S',scRollLayerDeckRefs:Array(4).fill(true),scStemRollHeldPropRefs:Array(4).fill(true),
    scRollShiftSynced:false,scRollShiftLayer:false,scRollShiftRef:true,scRollReadyRef:true,scUiLoaded:true,scOff:key=>false});
getter(root,'scRollShiftLayerOn',input.ready,{root,Planck});
const view={deckIndex:1};
getter(view,'scRollLayerOn',input.screenOn,{root,Planck});
bind(view,input.tiles,{root,Planck});
const outputs=Array.from({length:8},(_,i)=>{
    const output={scRollLayerHeld:false,scStockHeld:false,scLoopHeld:false,scJobHeld:false,scKeyHeldCue:null,
                  scStemsFxHeld:false,scJobOut:{scRoll:null},scStock:{setValue(c,v){stock.push([i+1,v])}}};
    bind(output,input.pads,{...ctx,module:mod,actionPad:{padIndex:i+1}});
    return output;
});
function hit(n,v) { outputs[n-1].setValue(0,v,true,88); }
function lamp(number) {
    const light={padIndex:number};
    for (const [key,src] of Object.entries(input.led)) getter(light,key,src,ctx);
    return light;
}
function change(name,state) {
    const connection={target:prop(deckConfig.activeDeckPath+name)};
    bind(connection,{changed:input.stop[name]},{...ctx,module:mod});
    connection.target.state=state;
    connection.changed();
}
"""


if __name__ == "__main__":
    unittest.main()
