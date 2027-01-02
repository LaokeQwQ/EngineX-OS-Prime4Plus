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
                              "scBeatJumpBit scDeckSlotFromPath scIsKeyShift scSetKeyShift scSetBeatJump scIsCustomBeatJump "
                              "scSetCustomBeatJump scIsCustomPads scSetCustomPads scCustomToken scPadTranslator scPadModeSlot "
                              "scPadJob scPadJobOf scPadJobPress scPadJobRelease scStemRollGrid scStemRollStart scStemRollSend "
                              "scStemRollSet scStemRollHeld scStemRollDown scStemRollUp scStemRollTick"),
            events={name: _handler(config, name) for name in (
                "onScRollLayerDecksChanged", "onScRollShiftLayerChanged", "onScRollShiftReadyChanged")},
            bindings={key: _binding(config, key) for key in ("scRollShiftLayer", "scRollShiftReady", "scRollLayerDecks")},
            main=_functions(main, "scStemRollLit scPublishRollShift"),
            ready=re.search(r"readonly property bool scRollShiftLayerOn: ([\s\S]*?)\n\s*readonly property", main).group(1),
            reload=function(modes.split('"Track/SongLoaded"', 1)[1], "onStateChanged"),
            modes=_functions(modes, "scLeaveCustomPads scEndRollLayer onActiveDeckPathChanged onPadsModeChanged"),
            action=action, modeLit=led.group(1), modeOn=_binding(modes, "scRollLayerOn"),
            slots=json.loads(_binding(config, "scPadModeSlotAll")),
            pads=_functions(actions, "setValue"), tiles=_functions(tiles, "scPadTile scRollLayerTile"),
            screenOn=_binding(tiles, "scRollLayerOn"),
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

    def test_no_stock_trigger_or_orphan_up_when_not_ready(self):
        self.run_js(r"""
enable();
root.scOff=key=>key==='dsp-guards'; root.scPublishRollShift();
assert.equal(raw.state,true); assert.equal(ready.state,false);
press(2,true);
assert.equal(view.scPadTile(0).note,'Check stems / DSP');
hit(1,1); hit(1,0); root.scOff=()=>false; root.scPublishRollShift();
for (const [name,n,note] of [['Stems/VocalState',1,'Need stems'],['Stems/DrumsState',5,'Need stems'],
      ['Stems/DrumsBackgroundActive',6,'Unmute drums'],['Stems/VocalBackgroundActive',4,'Unmute vocal'],['PlayState',8,'Play track']]) {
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
Object.assign(deckConfig,{name:'Left',padsMode:'CUES',padIndexOffset:4});
Object.assign(mod,{scLastDeckPath:path(1),scRollOwnerPath:'',scCustomOwnerIndex:-1});
Object.defineProperty(mod,'scCustomPadsOn',{get:()=>g.scIsCustomPads(deckConfig.activeDeckPath)});
function getter(obj,key,src,context) {
    const body=src.startsWith('{')?src:'{return ('+src+')}';
    const read=Function('ctx','obj','with(ctx){with(obj){return (function () '+body+')}}')(context,obj);
    Object.defineProperty(obj,key,{get:read});
}
for(const [key,src] of Object.entries(input.bindings)) getter(g,key,src,ctx);
bind(g,input.events,ctx);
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
"""


if __name__ == "__main__":
    unittest.main()
