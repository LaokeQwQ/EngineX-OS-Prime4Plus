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

    def test_direct_controls_on_prime4plus_only(self):
        page = self.page
        self.assertNotRegex(page, r"\bproperty\s+\w+\s+(?:right|left|top|bottom|anchors|children)\s*:")
        self.assertNotIn("EngineX_PerformanceTools", page)
        self.assertNotIn('text: "Performance tools"', page)
        self.assertNotIn("scPerformanceTools.expanded", page)
        self.assertIn("editor.selectedSlot = editor.slot", page)
        self.assertIn("root.scKeyPlayVocal && !root.scStemRollEnabled", page)
        for name in ("Roll", "Pads", "Slot", "Assign", "Key", "FX", "Pair", "Memory", "Stream"):
            self.assertEqual(page.count('objectName: "EngineX_Performance' + name + '"'), 1)
        for name in ("RollMode", "VocalRadar", "RadarPreview"):
            self.assertEqual(page.count('objectName: "EngineX_' + name + '"'), 1)
        self.assertEqual(page.count('text: "Stems FX Pads"'), 1)
        roll = page[page.index("EngineX_PerformanceRoll"):page.index("EngineX_PerformancePads")]
        self.assertIn("rollShiftLayer=", roll)
        for other in ("customPad", "padModeSlot", "stemsFx=", "scStemsFxOn", "onCompleted"):
            self.assertNotIn(other, roll)
        preview = page[page.index("EngineX_RadarPreview"):]
        self.assertIn("visible: root.scVocalRadar", preview)
        self.assertIn("active: visible", preview)
        for slow in ("Timer {", "XMLHttpRequest", "Connections {"):
            self.assertNotIn(slow, page[:page.index("MotorizedPlatterStart {}")])
        for board in ("JC11", "JP07", "JP24", "RMZ2"):
            entries = bp.edits(False, board=board)[self.profile]
            self.assertNotIn("EngineX_PerformanceRoll", "".join(after for _, after in entries))
        self.assertIn("EngineX_Continue", page)
        self.assertIn("scPerfSettingsUnsaved", self.screen)
        self.assertRegex(self.screen, r"roll_shift_layer.*performanceFields\[key\] = val")
        self.assertIn("scPerfSettingsUnsaved", (bp.HERE / "prime4plus_sections.qml").read_text())

    def test_control_center_routes_are_complete_and_do_not_mutate_settings(self):
        menu = bp.prime4plus_menu
        self.assertEqual(set(menu.RUNS), set(menu.SECTIONS))
        routes = [key for items in menu.RUNS.values() for _, key in items]
        self.assertEqual(len(routes), len(set(routes)))
        destinations = [key for page in menu.SECTIONS.values() for names in page.values() for key in names.split()]
        self.assertCountEqual(routes, destinations + list(menu.DUPLICATES))
        self.assertEqual(menu.SECTIONS["Playback"]["Roll"], "roll triplets")
        self.assertEqual(menu.SECTIONS["Layout"]["Custom pads"], "custom")
        self.assertIn("instant auto_stream", menu.SECTIONS["Library"]["Stems"])
        self.assertIn("gain", menu.SECTIONS["Mixer"]["Gain"])
        self.assertEqual(menu.SECTIONS["Mixer"]["EQ"], "eq_type eq")
        self.assertIn("crossfade", menu.SECTIONS["Mixer"]["Faders"])
        self.assertEqual(menu.SECTIONS["Device"]["Date & time"], "clock")
        self.assertIn("jog_cue", menu.SECTIONS["Device"]["Jog wheels"])
        self.assertIn("radar", menu.SECTIONS["Playback"]["A/B Radar"])
        for page, groups in menu.SECTIONS.items():
            names = list(groups)
            self.assertLessEqual(len(names), 8)
            self.assertTrue(menu._nav(page).startswith("scSections: " + json.dumps(names)))
            for labels in zip(*(menu.TITLES[name] for name in names)):
                self.assertEqual(len(labels), len(set(labels)))
                self.assertTrue(all(labels))
        nav = (bp.HERE / "prime4plus_sections.qml").read_text()
        self.assertNotIn("scCall(", nav)
        self.assertNotIn("scRestartCall(", nav)
        self.assertIn("y: flickable.contentY", nav)
        self.assertIn("contentY = originY", nav)
        self.assertIn("scSection = n", nav)
        with self.assertRaises(ValueError):
            menu._collect("Device", ['EntryBase.ListEntry { text: "Language" }'])
        self.assertEqual(menu.organize({}, "", None, bp.qml_split_list), set())

    def test_stock_mixer_and_modified_tabs_import_layouts_once(self):
        menu = bp.prime4plus_menu
        for layouts in ("", "import QtQuick.Layouts 1.12\n"):
            source = ("import QtQuick 2.12\n" + layouts +
                      'import "Base"\nFlickableTabContent {\n    content: [ MasterLimiter {} ]\n}\n')
            start, end, rows = menu._list(source, bp.qml_split_list, "Mixer")
            out = menu._render("Mixer", source, (start, end), [rows], set())
            self.assertEqual(out.count("import QtQuick.Layouts "), 1)
            self.assertLess(out.index("import QtQuick.Layouts"), out.index("FlickableTabContent {"))
            self.assertIn("ColumnLayout {", out)

    def test_choices_and_translations(self):
        rows = bp.load_dict()
        self.assertEqual(rows["Shift layer"]["zh-Hans"], "Shift 二层")
        self.assertEqual(rows["Shift layer"]["zh-Hant"], "Shift 第二層")
        for key in ("ROLL button", "Original", "Shift layer", "Check stems / DSP", "Need stems", "Play track",
                    "Unmute drums", "Unmute vocal", "Vocal Radar", "Off · instant", "Shift: AutoBuildUp",
                    "Hold Shift + pads 5–8 for AutoBuildUp. Release the pad to stop."):
            self.assertTrue(all(rows[key].values()))
        # The real selector uses labels for presentation and immutable job IDs for transport.
        groups = self.catalog()
        tokens = [job for group in groups for job in group["jobs"]]
        self.assertCountEqual(tokens, bp.PAD_JOBS)
        for group in groups:
            self.assertIn(group["name"], rows)
            self.assertEqual(len(group["labels"]), len(group["jobs"]))
            self.assertIn(group["initial"], group["jobs"])
        self.assertEqual(groups[0]["initial"], "AUTO_BUILD_UP_8")
        for field in ("rollShiftLayer", "keyShiftPads", "keyShiftCue", "keyPlayHold", "keyPlayScale", "keyPlayGlide", "keyPlayVocal",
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
const modes = root.scPadModeSlots.slice();
assert.equal(root.scRollShiftLayer,false);
root.scApplyQuery("rollShiftLayer=1");
assert.equal(root.scRollShiftLayer,true);
root.scApplyQuery("rollShiftLayer=bad");
assert.equal(root.scRollShiftLayer,true);
root.scReadPerformance({roll_shift_layer:"0"},true);
assert.equal(root.scRollShiftLayer,false);
assert.deepEqual(root.scPadModeSlots, modes);
assert.deepEqual(root.scCustomPads, original);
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
