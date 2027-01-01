"""PRIME 4+: exercise the same form, settings parser and live controller used by the unit."""
import json
import re
import shutil
import subprocess
import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "ui-mod"))
import build_packs as bp  # noqa: E402


def method(src, name):
    m = re.search(r"^([ \t]*)function " + re.escape(name) + r"\(.*?(?:\}$|\n[\s\S]*?^\1\})", src, re.M)
    if not m:
        raise AssertionError(name)
    return m.group().strip()


class PerformancePage(unittest.TestCase):
    profile = "Skins/Embedded/Views/ControlCenter/Tabs/Preferences/PlaybackTabContent.qml"

    @classmethod
    def setUpClass(cls):
        edits = bp.edits(False, board="JC11S")

        def inserted(path):
            return "\n".join(new for _, new in edits[path])

        cls.screen = inserted("Skins/Embedded/EmbeddedMain.qml")
        cls.controller = inserted("ControlSurfaceModules/ControlSurfaceModules/GlobalAssignmentConfig.qml")
        cls.page = inserted(cls.profile)
        cls.actions = inserted("ControlSurfaceModules/ControlSurfaceModules/ActionPads.qml")
        cls.mode = inserted("ControlSurfaceModules/ControlSurfaceModules/PadModeSelect.qml")

    def test_first_row_on_prime4plus_only_and_deferred_actions(self):
        page = self.page
        self.assertIn('objectName: "EngineX_PerformanceTools"', page)
        self.assertLess(page.index("EngineX_PerformanceTools"), page.index("MotorizedPlatterStart {}"))
        self.assertNotRegex(page, r"\bproperty\s+\w+\s+(?:right|left|top|bottom|anchors|children)\s*:")
        self.assertIn('text: "Performance tools"', page)
        self.assertIn('buttonText: expanded ? "Collapse" : root.scT("Open")', page)
        self.assertIn("editor.selectedSlot = editor.slot", page)
        self.assertIn("root.scKeyPlayVocal && root.scHasStemsFx", page)
        self.assertIn('onClicked: expanded = !expanded', page)
        self.assertIn("active: scPerformanceTools.expanded", page)
        self.assertNotIn("scCall(", page[:page.index("active: scPerformanceTools.expanded")])
        for name in ("Section", "Slot", "Assign", "Key", "FX", "Pair", "Memory"):
            self.assertIn('objectName: "EngineX_Performance' + name + '"', page)
        for slow in ("Timer {", "XMLHttpRequest", "Component.onCompleted", "Connections {"):
            self.assertNotIn(slow, page[:page.index("MotorizedPlatterStart {}")])
        for board in ("JC11", "JP07", "JP24", "RMZ2"):
            entries = bp.edits(False, board=board)[self.profile]
            self.assertNotIn("EngineX_PerformanceTools", "".join(after for _, after in entries))
        self.assertIn("EngineX_Continue", page)
        self.assertIn('text: "Stems FX Pads"', page)
        self.assertIn("scPerfSettingsUnsaved", self.screen)
        self.assertIn("scPerfSettingsUnsaved", page)

    def test_choices_and_translations(self):
        rows = bp.load_dict()
        self.assertEqual(rows["Performance tools"]["zh-Hans"], "演出助手")
        self.assertEqual(rows["Performance tools"]["zh-Hant"], "演出助手")
        self.assertTrue(rows["Performance tools"]["es"])
        # The real selector uses labels for presentation and immutable job IDs for transport.
        groups = self.catalog()
        tokens = [job for group in groups for job in group["jobs"]]
        self.assertCountEqual(tokens, bp.PAD_JOBS)
        for group in groups:
            self.assertIn(group["name"], rows)
            self.assertEqual(len(group["labels"]), len(group["jobs"]))
            self.assertIn(group["initial"], group["jobs"])
        self.assertEqual(groups[0]["initial"], "AUTO_BUILD_UP_8")
        for field in ("keyShiftPads", "keyShiftCue", "keyPlayHold", "keyPlayScale", "keyPlayGlide", "keyPlayVocal",
                      "buildCurve", "buildSpace", "wordPitch", "wordDecay", "relayLatch", "dropGuide", "vocalRadar",
                      "guideA", "guideB", "guideCueA", "guideCueB", "radarBars", "mixMemory", "gigMemory",
                      "streamStemsAuto", "stemsFx", "customPadsSplit"):
            self.assertIn(field + "=", self.page, field)

    def catalog(self):
        return json.loads(re.search(r"readonly property var catalog: (.+)", self.page)[1])

    def run_node(self, js):
        if not shutil.which("node"):
            self.skipTest("requires Node")
        data = {}
        for src, names in (
            (self.screen, "scApplyQuery scReadPerformance scSameItems scTakeCustomPads"),
            (self.page, "assignPad chooseDeck"),
            (self.controller, "scSyncPadModeSlotsFromState scTakePolledPadModes scRefreshPressedPad scBeatJumpBit scSetCustomPads scLeaveCustomPads"),
        ):
            for name in names.split():
                data[name] = method(src, name)
        init = {k: json.loads(v) for k, v in re.findall(
            r'^\s*property (?:int|bool|string) (sc\w+): (true|false|-?\d+|"[a-zA-Z0-9_-]*")\s*$',
            self.screen, re.M)}
        args = {"fn": data, "initial": init, "jobs": bp.PAD_JOBS, "modes": bp.PAD_MODE_SLOT_IDS}
        result = subprocess.run(["node", "-e", SETUP + js], text=True, input=json.dumps(args), capture_output=True)
        self.assertEqual(result.returncode, 0, result.stderr)

    def test_selection_side_and_optimistic_updates(self):
        self.run_node(r"""
const original = root.scCustomPads.slice();
const draft = {slot:3, pad:0, editRight:false, target:"AUTO_BUILD_UP_8"};
const assign = bind("assignPad", draft);
assert.deepEqual(sent, []);
assign();
assert.deepEqual(sent, ["customPad1=AUTO_BUILD_UP_8&padModeSlot4=CUSTOM"]);
assert.deepEqual(root.scPadModeSlots, ["Default","Default","Default","CUSTOM"]);
assert.deepEqual(root.scCustomPads, ["AUTO_BUILD_UP_8",...original.slice(1)]);
draft.pad=1; draft.target="VOCAL_ROLL_1/4"; assign();
assert.equal(sent[1],"customPad2=VOCAL_ROLL_1%2F4");
assert.deepEqual(root.scCustomPads.slice(0,2), ["AUTO_BUILD_UP_8","VOCAL_ROLL_1/4"]);
root.scApplyQuery("customPadsSplit=1");
draft.editRight=true; draft.pad=7; draft.target="STEM_RELAY_BASS"; assign();
assert.equal(sent[2],"customPad16=STEM_RELAY_BASS");
assert.equal(root.scCustomPads[15],"STEM_RELAY_BASS");
root.scApplyQuery("customPadsSplit=0");
draft.target="LAST_WORD_1/2"; assign();
assert.equal(sent[3],"customPad8=LAST_WORD_1%2F2");
assert.equal(root.scCustomPads[15],"STEM_RELAY_BASS");
const snapshot=root.scCustomPads.slice();
for(const bad of ["customPad0=CUE1","customPad17=CUE1","customPad1=INVALID","customPad9=NONE"])
    root.scApplyQuery(bad);
assert.deepEqual(root.scCustomPads,snapshot);
draft.target="UNKNOWN"; assign(); assert.equal(sent.length,4);
root.scApplyQuery("padModeSlots=Default%2CCUSTOM%2CROLL%2CDefault");
assert.deepEqual(root.scPadModeSlots, ["Default","CUSTOM","ROLL","Default"]);
""")

    def test_pair_swap_is_one_write_and_streaming_flag_persists(self):
        self.run_node(r"""
const choose = bind("chooseDeck",{});
choose(true,2);
assert.deepEqual([root.scGuideA,root.scGuideB], [2,1]);
assert.deepEqual(sent,["guideA=2&guideB=1"]);
choose(false,4);
assert.deepEqual([root.scGuideA,root.scGuideB], [2,4]);
choose(false,2);
assert.deepEqual([root.scGuideA,root.scGuideB], [4,2]);
choose(false,2); choose(true,9);
assert.equal(sent.length,3);
root.scApplyQuery("streamStemsAuto=0&wordPitch=-5&customPadsSplit=1");
assert.deepEqual([root.scStreamStemsAuto,root.scWordPitch,root.scCustomPadsSplit], [false,-5,true]);
root.scReadPerformance({stream_stems_auto:"1",guide_a:"1",guide_b:"4"},true);
assert.deepEqual([root.scStreamStemsAuto,root.scGuideA,root.scGuideB], [true,1,4]);
root.scReadPerformance({streamStemsAuto:false},false);
assert.equal(root.scStreamStemsAuto,false);
root.scReadPerformance({},true);
assert.equal(root.scStreamStemsAuto,true);
""")

    def test_custom_slot_removal_releases_echo_on_owning_decks_only(self):
        self.assertIn("else scLeaveCustomPads()", self.controller)
        self.assertIn('if (scCustomPadDecks & (1 << n)) scSetCustomPads("/Engine/Deck" + n + "/", false)', self.controller)
        self.run_node(r"""
const seen=[];
const scope={scCustomPadDecks:10,scCustomPads:["STEMFX_DRUMS"],scStemsFx:true,
    Planck:{getProperty(path){return {translator:{set state(value){seen.push([path,value])}}}}}};
for(const name of ["scBeatJumpBit","scSetCustomPads","scLeaveCustomPads"]) scope[name]=bind(name,scope);
scope.scLeaveCustomPads();
assert.equal(scope.scCustomPadDecks,0);
assert.deepEqual(seen,[[1, true],[3,true]].map(([n,v])=>["/Engine/Deck"+n+"/Stems/InstrumentalEcho",v]));
scope.scLeaveCustomPads();
assert.equal(seen.length,2);
""")

    def test_physical_press_uses_the_new_assignment_before_next_slow_poll(self):
        self.assertLess(self.mode.index("globalConfig.scSyncPadModeSlotsFromState()"),
                        self.mode.rindex("globalConfig.scPadModeSlot(model.index)"))
        self.assertLess(self.actions.index("globalConfig.scRefreshPressedPad(deckConfig, actionPad.padIndex)"),
                        self.actions.index("globalConfig.scPadJob(deckConfig, actionPad.padIndex)"))
        self.run_node(r"""
let changes=0;
const pads=Array.from({length:16},()=>({translator:{value:(1+input.jobs.indexOf("CUE1"))/128}}));
const g={pCustomPads:pads,scCustomPads:Array(16).fill("CUE1"),scPadJobAll:input.jobs,
    scIsCustomPads:path=>path==="/Engine/Deck2/",scSyncCustomPadsFromState(){changes++}};
g.scRefreshPressedPad=bind("scRefreshPressedPad",g);
const deck={name:"Right",activeDeckPath:"/Engine/Deck2/"};
g.scRefreshPressedPad(deck, 3);
pads[10].translator.value=(1+input.jobs.indexOf("AUTO_BUILD_UP_8"))/128;
g.scRefreshPressedPad({...deck,name:"Left"},3);
g.scRefreshPressedPad({...deck,activeDeckPath:"/Engine/Deck4/"},3);
assert.equal(changes,0);
g.scRefreshPressedPad(deck,3);
assert.equal(changes,1);
""")

    def test_late_http_cannot_clear_live_slot(self):
        self.assertIn("scGlobalConfig.scTakePolledPadModes(j.padModeSlots)", self.controller)
        self.run_node(r"""
const old=["Default","Default","Default","Default"];
const live=["Default","CUSTOM","Default","BEAT_JUMP"];
const g={scPerformanceRequired:true,scCustomBeatJumpDecks:1,scPadModeSlots:old.slice(),scPadModeSlotAll:input.modes,
    pPadModeSlots:live.map(x=>({translator:{value:(1+input.modes.indexOf(x))/16}}))};
const ctl={scGlobalConfig:g,Planck:{getProperty:()=>null}};
for(const name of ["scSyncPadModeSlotsFromState","scTakePolledPadModes"]) g[name]=bind(name,ctl);
g.scTakePolledPadModes(old);
assert.deepEqual(g.scPadModeSlots,live);
assert.equal(g.scCustomBeatJumpDecks,1);
g.pPadModeSlots[0].translator.value=0;
g.scTakePolledPadModes(old);
assert.deepEqual(g.scPadModeSlots,old);
assert.equal(g.scCustomBeatJumpDecks,0);
g.scPerformanceRequired=false; g.pPadModeSlots[0].translator.value=1/16;
g.scTakePolledPadModes(old);
assert.deepEqual(g.scPadModeSlots,old);
""")

SETUP = r"""
const assert = require("node:assert/strict"), input = JSON.parse(require("fs").readFileSync(0,"utf8"));
const root = {...input.initial, scBoard:"JC11S",scUiLoaded:true,scPadModeSlotAll:input.modes,scPadJobAll:input.jobs,
    scPadModeSlots:Array(4).fill("Default"), scCustomPads:Array(16).fill("CUE1"),scCustomPadsSplit:false};
const sent=[];
function bind(name,ctx) {return Function("root","ctx","with(root){with(ctx){return ("+input.fn[name]+")}}")(root,ctx);}
for(const name of ["scReadPerformance","scApplyQuery","scSameItems","scTakeCustomPads"]) root[name]=bind(name,{});
root.scCall=q=>{sent.push(q);root.scApplyQuery(q)};
root.scReadPerformance({},true);
"""


if __name__ == "__main__":
    unittest.main()
