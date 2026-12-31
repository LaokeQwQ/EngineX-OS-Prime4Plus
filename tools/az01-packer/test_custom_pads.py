"""#573: the pad mode "Custom", in the generated controller files, run in Node with the official ActionOutput.

Every job is compared with the table of the job's own pad mode (OWN, read from the real Engine: custom-pads-driver.py presses both there). Then a pad that
is held while everything changes around it, the pages, the lists that three programs share, and that nothing is different while no button has the mode.
"""
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

HERE = Path(__file__).resolve().parent
REPO = HERE.parents[1]
BUILD_PACKS = REPO / "tools/ui-mod/build_packs.py"
sys.path[:0] = [str(HERE), str(BUILD_PACKS.parent)]
import build_packs as bp  # noqa: E402
import legacy_names as legacy  # noqa: E402
import packs_once  # noqa: E402

QRC = Path(os.environ.get("ENGINEX_QRC", str(Path(legacy.LAB) / "5.4.0" / "qrc")))
CS = "ControlSurfaceModules/ControlSurfaceModules/"
PARTS = {"VOCAL": "Vocal", "MELODY": "Melody", "BASS": "Bass", "DRUMS": "Drums"}
ROLLS = ["1/8", "1/4T", "1/4", "1/2T", "1/2", "1T", "1", "2"]  # Engine's eight, and those of Hide Roll Triplets
STRAIGHT = ["1/32", "1/16", "1/8", "1/4", "1/2", "1", "2", "4"]
STEM_ROLL_LENGTHS = ["1/32", "1/16", "1/8", "1/4", "1/2", "1"]
STEM_ROLL_JOBS = [part + "_ROLL_" + beat for part in ("VOCAL", "DRUM") for beat in STEM_ROLL_LENGTHS]
PERFORMANCE_JOBS = (["AUTO_BUILD_UP_" + n for n in ("4", "8", "16", "32")]
                    + ["LAST_WORD_" + n for n in ("1/4", "1/2", "1", "2", "3", "4")]
                    + ["STEM_RELAY_" + p for p in ("VOCAL", "DRUMS", "BASS", "MELODY", "MASHUP")])


def function(src, name):
    m = re.search(r"^[ \t]*function %s\(.*\}$|^([ \t]*)function %s\(.*\n[\s\S]*?^\1\}" % (name, name), src, re.M)
    assert m, name
    return m.group(0).strip()


SCRIPT = r"""
const assert = require('node:assert/strict'), IN = %s;
function fn(scopes, src) {
    let code = 'return (' + src.replace(/^function\s+\w+/, 'function') + ')';
    for (let i = 0; i < scopes.length; i++) code = 'with (s' + i + ') { ' + code + ' }';
    return new Function(...scopes.map((_, i) => 's' + i), code)(...scopes);
}
let writes = [];
const props = {}, hold = /\/(QuickCue\d|QuickLoop\d|Pads\/Pad\d\/Action)$/;
const missing = new Set(); // what this Engine does not have
function tr(path) {
    if (missing.has(path)) return null;
    return props[path] || (props[path] = { _v: 0, _i: 0, _s: '', editable: true, valueType: hold.test(path) ? 'HoldAction' : /ActiveOnLoad$/.test(path) ? 'TwoStateValue' : 'Action',
        get state() { return this._v > 0 }, set state(v) { this._v = v && this.valueType !== 'Action' ? 1 : 0; writes.push(path + '=' + v) },
        get value() { return this._v }, set value(v) { if (v !== this._v) writes.push(path + '=' + v); this._v = v },
        get index() { return this._i }, set index(v) { if (v !== this._i) writes.push(path + ' index ' + v); this._i = v },
        get string() { return this._s }, trigger() { writes.push(path + '!') } });
}
const Planck = { getProperty: path => ({ path, get translator() { return tr(path) } }) };
const Config = { device: { name: 'JC11S', hardwarePadsCount: 8 } };
const g = { shift: false, leftParameter: false, scStemsFx: false, scCustomPadDecks: 2, scBeatJumpDecks: 0, scCustomBeatJumpDecks: 0, scHasCustomPads: true, scCustomPads: [], pCustomPads: [], pStemsFxOut: [1, 2, 3, 4].map(n => Planck.getProperty('/GUI/Scripted/EngineXStemsFxOut' + n)), scPadJobAll: eval(IN.all) };
for (const [name, src] of Object.entries(IN.functions)) g[name] = fn([g, { Planck, Config, scGlobalConfig: g }], src);
const deckConfig = { name: 'Left', padIndexOffset: 0, activeDeckPath: '/Engine/Deck1/', activeDeckTrackPath: '/Engine/Deck1/Track/' };
const T = '/Engine/Deck1/Track/', S = '/Engine/Deck1/Stems/', LENGTHS = IN.lengths;
LENGTHS.forEach((x, i) => tr(T + 'AutoLoopLabel' + (i + 1))._s = x);
const rolls = list => list.forEach((x, i) => tr(T + 'Loop/QuickLoop' + (i + 1) + 'Label')._s = x);
rolls(IN.rolls);
tr(T + 'Loop/PadsEnabled')._v = 1;
for (const p of ['Vocal', 'Melody', 'Bass', 'Drums']) missing.add(S + p + 'Fx');
function output(pathOf) { // the official ActionOutput on a path
    const o = { target: { get(channel, value) { return tr(pathOf()) }, getPropertyPath() { return pathOf() } }, behaviour: 0, alwaysTrigger: false, debug: false,
        privatePart: { enabledTargets: {}, heldPropertyPath: '' }, force: { auto: 0, action: 1, hold: 2, twoState: 3 } };
    for (const src of IN.output) o[/^function (\w+)/.exec(src)[1]] = fn([o, { Planck }], src);
    return o;
}
const pads = [1, 2, 3, 4, 5, 6, 7, 8].map(n => {
    const scJobOut = { path: '' }, o = { scJobOut, scJobHeld: false, scStockHeld: false, scLoopHeld: false, scStemsFxHeld: false };
    scJobOut.press = output(() => scJobOut.path);
    o.scStock = output(() => deckConfig.activeDeckPath + 'Pads/Pad' + n + '/' + (g.shift ? 'ShiftAction' : 'Action'));
    o.setValue = fn([o, { module: {}, actionPad: { padIndex: n }, deckConfig, globalConfig: g, Planck }], IN.setValue);
    return v => o.setValue(0, v, true, 0);
});
const did = f => { writes = []; f(); return writes };
const tap = (n, shift) => did(() => { g.shift = !!shift; pads[n - 1](1); pads[n - 1](0); g.shift = false });
const put = (...jobs) => { g.scCustomPads = [...jobs, ...Array(16).fill('NONE')].slice(0, 16) };
%s
console.log('ok');
"""


class StemRollContractTest(unittest.TestCase):
    def test_job_numbers_and_settings_order(self):
        # Job numbers are sent over the pad bus. Do not insert new jobs among the original 68.
        lengths = STRAIGHT + ["8", "16", "32", "64"]
        original = ["NONE"] + [f"CUE{n}" for n in range(1, 9)] + ["LOOP_" + n for n in lengths]
        original += ["ROLL_" + n for n in ["1/32", "1/16", *ROLLS, "4"]]
        original += ["JUMP_BACK", "JUMP_FWD"] + [kind + n for kind in ("JUMP_BACK_", "JUMP_FWD_") for n in lengths]
        original += ["STEM_" + p for p in [*PARTS, "ACAPELLA", "INSTRUMENTAL"]] + ["STEMFX_" + p for p in PARTS]
        self.assertEqual(len(original), 68)
        self.assertEqual(list(bp.PAD_JOBS), original + STEM_ROLL_JOBS + PERFORMANCE_JOBS)
        self.assertEqual(len(bp.PAD_JOBS), 95)

        go = (REPO / "pkg/webui/ui_settings.go").read_text(encoding="utf-8")
        beats = re.search(r"uiPadStemRolls\s*=\s*\[\]string\{([^}]+)\}", go).group(1)
        self.assertEqual(re.findall('"([^"]+)"', beats), STEM_ROLL_LENGTHS)
        tail = go.split('with("STEMFX_", parts)', 1)[1].split("return jobs", 1)[0]
        self.assertEqual(re.findall(r'with\("([^"]+)", uiPadStemRolls\)', tail), ["VOCAL_ROLL_", "DRUM_ROLL_"])

    @unittest.skipUnless(shutil.which("node"), "requires Node")
    def test_editor_names_and_choices(self):
        page = (REPO / "pkg/webui/index.html").read_text(encoding="utf-8")
        js = page[page.index("const PAD_LENGTHS="):page.index("const PAD_SETS=")]
        proc = subprocess.run(["node", "-e", js + "\nconsole.log(JSON.stringify(PAD_KINDS.slice(8)))"],
                              capture_output=True, text=True, check=True, timeout=10)
        groups = json.loads(proc.stdout)
        self.assertEqual([row[0] for row in groups], ["cpVocalRoll", "cpDrumRoll", "cpBuildUp", "cpLastWord", "cpRelay"])
        self.assertEqual([pair for row in groups for pair in row[2]], [[job, job.split("_")[-1]] for job in STEM_ROLL_JOBS + PERFORMANCE_JOBS])
        self.assertEqual([row[3] for row in groups], ["VOCAL_ROLL_1/2", "DRUM_ROLL_1/2",
                                                        "AUTO_BUILD_UP_8", "LAST_WORD_1", "STEM_RELAY_VOCAL"])
        for row, title in zip(groups, ("Vocal Roll", "Drum Roll", "AutoBuildUp", "Last Word", "Stem Relay")):
            labels = re.search(r"^" + row[0] + r":\[(.*)\],", page, re.M).group(1)
            names = re.findall(r"'([^']+)'", labels)
            self.assertEqual(len(names), 4)
            self.assertEqual(names[0], title)


@unittest.skipUnless((QRC / CS / "ActionPads.qml").is_file(), "requires the official 5.4.0 QML (build host)")
class CustomPadsTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        tmp = tempfile.mkdtemp(prefix="custom-pads-")
        cls.addClassCleanup(shutil.rmtree, tmp, True)
        packs_once.run([sys.executable, str(BUILD_PACKS), "--qrc", str(QRC), "--out", tmp + "/packs"], check=True, stdout=subprocess.DEVNULL)
        cls.pack = Path(tmp) / "packs/en"
        cls.config = (cls.pack / CS / "GlobalAssignmentConfig.qml").read_text(encoding="utf-8")
        cls.main = (cls.pack / "Skins/Embedded/EmbeddedMain.qml").read_text(encoding="utf-8")

    def run_js(self, body, pads="ActionPads.qml"):
        names = ["scBeatJumpBit", "scIsCustomPads", "scSetCustomPads", "scTakeCustomPads", "scCustomToken", "scCustomPage2", "scPadJob", "scPadLength", "scPadJobOf", "scPadTranslator",
                 "scPadJobPress", "scPadJobRelease", "scPadCueIsLoop", "scStemsFxMask", "scStemsFxIsOut", "scStemsFxPlays", "scStemsFxWent"]
        official = (QRC / "airAssignments/InputAssignment/ActionOutput.qml").read_text(encoding="utf-8")
        out = (self.pack / CS / pads).read_text(encoding="utf-8")
        given = {"functions": {n: function(self.config, n) for n in names}, "all": re.search(r"scPadJobAll: (.*)", self.config).group(1), "lengths": bp.PAD_LENGTHS, "rolls": ROLLS,
                 "straight": STRAIGHT, "stemRolls": STEM_ROLL_JOBS, "performance": PERFORMANCE_JOBS,
                 "output": [function(official, n) for n in ("hold", "setValue", "storePropertyPath", "resetStoredPropertyValue")],
                 "setValue": function(out[out.index("output: QtObject {"):], "setValue")}
        p = subprocess.run(["node", "-e", SCRIPT % (json.dumps(given), body)], capture_output=True, text=True, timeout=60)
        self.assertEqual(p.returncode, 0, p.stdout + p.stderr)

    def test_each_job_gives_the_command_of_its_own_mode(self):
        self.run_js(r"""
const on = (path, s = '') => [path + '=1', path + '=0'];
const own = {}; // job: [the pad, with Shift]
for (let n = 1; n <= 8; n++) own['CUE' + n] = [on(T + 'QuickCue' + n), [T + 'DeleteQuickCue' + n + '=true']];
LENGTHS.forEach((x, i) => { own['LOOP_' + x] = [[T + 'SetAutoLoop' + (i + 1) + '=true'], []] });
IN.rolls.forEach((x, i) => { own['ROLL_' + x] = [on(T + 'Loop/QuickLoop' + (i + 1)), on(T + 'Loop/QuickLoop' + (i + 1))] });
for (const [a, p] of [['VOCAL', 'Vocal'], ['MELODY', 'Melody'], ['BASS', 'Bass'], ['DRUMS', 'Drums'], ['ACAPELLA', 'Acapella'], ['INSTRUMENTAL', 'Instrumental']]) own['STEM_' + a] = [[S + p + '=true'], []];
own.NONE = [[], []];
for (const token of IN.stemRolls.concat(IN.performance)) own[token] = [[], []]; // Stems FX Pads off, even with Shift
const B = T + 'BeatJump/';
tr(B + 'BeatJumpIndex')._i = 7;
for (const [a, p] of [['JUMP_BACK', 'JumpBack'], ['JUMP_FWD', 'JumpForward']]) {
    own[a] = [[B + p + '=true'], []];
    LENGTHS.forEach((x, i) => { const go = B + p + '=true'; own[a + '_' + x] = [i === 7 ? [go] : [B + 'BeatJumpIndex index ' + i, go, B + 'BeatJumpIndex index 7'], []] });
}
for (const [job, [plain, shift]] of Object.entries(own)) {
    put('NONE', job);
    assert.deepEqual(tap(2), plain, job);
    assert.deepEqual(tap(2, true), shift, 'Shift + ' + job);
}
assert.deepEqual(tap(1), [], 'the pad beside it has nothing to do');
// Every job of the list is one of these, a roll this Engine does not have now, or a Stems FX.
assert.deepEqual(g.scPadJobAll.filter(x => !own[x]), ['ROLL_1/32', 'ROLL_1/16', 'ROLL_4', 'STEMFX_VOCAL', 'STEMFX_MELODY', 'STEMFX_BASS', 'STEMFX_DRUMS']);
put('ROLL_4', 'ROLL_1/4T'); assert.deepEqual(tap(1), []);
rolls(IN.straight); // Hide Roll Triplets: the length counts, not Engine's number
assert.deepEqual(tap(1), on(T + 'Loop/QuickLoop8')); assert.deepEqual(tap(2), []);
tr(T + 'Loop/PadsEnabled')._v = 0; assert.deepEqual(tap(1), [], 'no rolls now, as in the Roll mode');
// Stems FX: EngineX's while its setting is on, Engine's own on the 64-bit models.
put('STEMFX_BASS'); assert.deepEqual(tap(1), []);
g.scStemsFx = true; assert.deepEqual(tap(1), [S + 'AcapellaEcho=true', S + 'Bass=true']); assert.deepEqual(tap(1, true), []);
put('STEM_BASS'); assert.deepEqual(tap(1, true), [], 'eight pads: the FX have pads of their own');
Config.device.hardwarePadsCount = 4; assert.deepEqual(tap(1, true), [S + 'AcapellaEcho=true', S + 'Bass=true'], 'four pads: Shift, as in the Stems mode'); assert.deepEqual(tap(1), [S + 'Bass=true']);
// A part that such a pad took out is known (#511), and only that.
const bass = tr(S + 'BassBackgroundActive'), went = () => g.scStemsFxIsOut('/Engine/Deck1/', 3), sw = (n, shift) => { tap(n, shift); return went() };
bass._v = 1;
Object.defineProperty(tr(S + 'Bass'), 'state', { get: () => false, set(v) { if (v) bass._v = 1 - bass._v } });
put('STEM_BASS', 'STEMFX_BASS');
assert.deepEqual([sw(1), sw(1), sw(1, true), sw(1), bass._v], [false, false, true, true, 1], 'the plain pad; Shift and it; back, which the screen writes down (scStemsFxBack)');
assert.deepEqual([sw(2, false), sw(2), sw(2), bass._v], [true, false, true, 0], 'a pad with the FX job');
delete props[S + 'Bass'];
Config.device.hardwarePadsCount = 8; put('STEMFX_BASS');
missing.delete(S + 'BassFx'); assert.deepEqual(tap(1), [S + 'BassFx=true']);
// Parameter + a cue pad: load that saved loop with the song, as in the Hot Cue mode.
put('CUE6', 'LOOP_4'); g.leftParameter = true;
assert.deepEqual(tap(1), [T + 'LoopRegion6ActiveOnLoad=true']); assert.deepEqual(tap(2), []); g.leftParameter = false;
// A hot cue with a saved loop at the same place starts the loop (#381).
for (const p of ['QuickCue6Exists', 'LoopRegionFilled6']) tr(T + p)._v = 1;
tr(T + 'QuickCue6Position')._v = 90000; tr(T + 'LoopRegionInPosition6')._v = 90100;
assert.deepEqual(tap(1), [T + 'LoopRegionActivate6!']);
""")

    def test_stem_roll_jobs_and_tiles(self):
        tiles = (self.pack / "Skins/Embedded/Items/Pads/Pads.qml").read_text(encoding="utf-8")
        self.run_js(r"""
const root = { scT: s => s };
const tile = fn([{ root, scRightDeck: false, scPadPage: 0, deckIndex: 1, Planck }], %s);
for (const [board, on] of [['JC11S', false], ['NH08', true], ['JC11S', true]]) {
    root.scBoard = Config.device.name = board;
    root.scStemsFxOn = root.scStemsFx = g.scStemsFx = on;
    for (const token of IN.stemRolls) {
        put(token);
        root.scCustomPadsNow = g.scCustomPads;
        const job = g.scPadJobOf(token, deckConfig.activeDeckPath), pad = tile(0);
        if (!on || board !== 'JC11S') {
            assert.deepEqual([job.mode, job.text, pad.text], ['NONE', '', ''], token);
            assert.deepEqual(tap(1), [], token);
            assert.deepEqual(tap(1, true), [], 'Shift + ' + token);
            continue;
        }
        const [part, , beat] = token.split('_'), vocal = part === 'VOCAL';
        const label = part + ' ROLL ' + beat, div = Number(beat.split('/').pop());
        assert.deepEqual([job.mode, job.part, job.div, job.state],
                         ['STEM_ROLL', vocal ? 0 : 2, div, S + (vocal ? 'VocalState' : 'DrumsState')], token);
        assert.deepEqual([job.text, pad.text], [label, label], token);
        assert.ok(job.light, token);
    }
}
""" % json.dumps(function(tiles, "scPadTile")))

    def test_what_is_held_is_let_go(self):
        for pads in ("ActionPads.qml", "private/QuadPadsXYMode.qml"):
            src = (self.pack / CS / pads).read_text(encoding="utf-8")
            quad = pads != "ActionPads.qml"
            with self.subTest(pads):
                if quad:
                    self.assertIn("Component.onDestruction: if (scJobHeld) globalConfig.scPadJobRelease(", src)
                self.run_js((r"""for (let n = 1; n <= 8; n++) pads[n - 1] = (() => { const scJobOut = { path: '' }, o = { scJobOut, scJobHeld: false, scStockHeld: false, scLoopHeld: false };
    scJobOut.press = output(() => scJobOut.path); o.scStock = output(() => deckConfig.activeDeckPath + 'Pads/Pad' + n + '/Action');
    o.setValue = fn([o, { quadPad: { padIndex: n }, deckConfig, globalConfig: g, Planck }], IN.setValue); return (v, on = true) => o.setValue(0, v, on, 0) })();
""" if quad else "") + r"""
const changes = { 'the mode is left': () => { g.scCustomPadDecks = 0 }, 'the layer changes': () => { deckConfig.activeDeckPath = '/Engine/Deck3/'; deckConfig.activeDeckTrackPath = '/Engine/Deck3/Track/' },
    'the pad gets another job': () => put('LOOP_4', 'NONE'), 'Shift goes down': () => { g.shift = true }, 'the page changes': () => { deckConfig.padIndexOffset = 4 },
    'the rolls are others': () => rolls(IN.straight), 'the song is taken off': () => { for (const p of ['QuickCue3', 'Loop/QuickLoop5']) tr(T + p).editable = false } };
for (const [what, change] of Object.entries(changes)) for (const [n, path] of [[1, T + 'QuickCue3'], [2, T + 'Loop/QuickLoop5']]) {
    put('CUE3', 'ROLL_1/2');
    assert.deepEqual(did(() => pads[n - 1](1)), [path + '=1']);
    change();
    assert.deepEqual(did(() => pads[n - 1](0)), [path + '=0'], path + ' held while ' + what);
    assert.equal(tr(path).state, false);
    assert.deepEqual(did(() => pads[n - 1](0)), g.scCustomPadDecks && deckConfig.activeDeckPath === '/Engine/Deck1/' ? [] : did(() => {}), 'once');
    g.scCustomPadDecks = 2; g.shift = false; deckConfig.padIndexOffset = 0; deckConfig.activeDeckPath = '/Engine/Deck1/'; deckConfig.activeDeckTrackPath = T; rolls(IN.rolls);
    for (const p of ['QuickCue3', 'Loop/QuickLoop5']) tr(T + p).editable = true;
}
// A pad of Engine's own mode that is held when Custom comes on is let go there.
g.scCustomPadDecks = 0;
assert.deepEqual(did(() => pads[0](1)), ['/Engine/Deck1/Pads/Pad1/Action=1']);
g.scCustomPadDecks = 2;
assert.deepEqual(did(() => pads[0](0)), ['/Engine/Deck1/Pads/Pad1/Action=0']);
""", pads)

    def test_pages_and_sides(self):
        self.run_js(r"""
g.scCustomPads = ['CUE1', 'CUE2', 'CUE3', 'CUE4', 'CUE5', 'CUE6', 'CUE7', 'CUE8', 'LOOP_1', 'LOOP_2', 'NONE', 'NONE', 'NONE', 'NONE', 'NONE', 'NONE'];
const job = (n, side = 'Left', page = 0) => g.scPadJob({ name: side, padIndexOffset: page, activeDeckPath: '/Engine/Deck1/' }, n).text;
assert.deepEqual([job(1), job(8), job(1, 'Right'), job(1, '')], ['CUE 1', 'CUE 8', 'LOOP 1', 'CUE 1']); // a player's one deck has no name
assert.equal(job(2, 'Left', 4), 'CUE 2', 'eight pads have no pages');
Config.device.hardwarePadsCount = 4;
assert.deepEqual([job(2), job(2, 'Left', 4)], ['CUE 2', 'CUE 6']);
assert.deepEqual([g.scCustomPage2('Left'), g.scCustomPage2('Right')], [true, false]);
assert.equal(g.scPadJob({ name: 'Left', padIndexOffset: 0, activeDeckPath: '/Engine/Deck2/' }, 1), null, 'each deck has the mode for itself');
g.scTakeCustomPads(['CUE1']); g.scTakeCustomPads(Array(16).fill('CUE9')); assert.equal(g.scCustomPads[8], 'LOOP_1', 'a list that is none is not taken');
g.scBeatJumpDecks = g.scCustomBeatJumpDecks = 6; g.scSetCustomPads('/Engine/Deck1/', true); assert.deepEqual([g.scBeatJumpDecks, g.scCustomBeatJumpDecks, g.scCustomPadDecks], [4, 4, 2]);
g.scStemsFx = true; assert.deepEqual(did(() => g.scSetCustomPads('/Engine/Deck1/', false)), []);
g.scCustomPadDecks = 2; put('STEMFX_BASS'); assert.deepEqual(did(() => g.scSetCustomPads('/Engine/Deck1/', false)), [S + 'InstrumentalEcho=true'], 'no echo goes on, as when the Stems mode is left');
""")

    def test_the_lists_are_the_same_everywhere(self):
        go = (REPO / "pkg/webui/ui_settings.go").read_text(encoding="utf-8")
        for name, want in (("uiPadLengths", bp.PAD_LENGTHS), ("uiPadRolls", bp.PAD_ROLLS)):
            self.assertEqual(re.findall('"([^"]+)"', re.search(name + r"\s+= \[\]string\{(.*)\}", go).group(1)), list(want))
        jobs = [re.search(r"scPadJobAll: (.*)", x).group(1) for x in (self.main, self.config)]
        self.assertEqual(jobs[0], jobs[1])
        out = subprocess.run(["node", "-e", "console.log(JSON.stringify(%s))" % jobs[0]], capture_output=True, text=True, check=True).stdout
        self.assertEqual(json.loads(out), list(bp.PAD_JOBS))
        self.assertLess(len(bp.PAD_JOBS), 128)  # they travel as n / 128
        first = json.loads(re.search(r"scCustomPadsDefault: (.*)", self.main).group(1))
        self.assertEqual(first, re.findall('"([^"]+)"', re.search(r"uiCustomPadDefaults = slices.Repeat\(\[\]string\{(.*)\}, 2\)", go).group(1)) * 2)
        slots = re.search(r"uiPadModeSlotChoices\s+= \[\]string\{(.*)\}", go).group(1)
        self.assertEqual(re.findall('"([^"]+)"', slots), list(bp.PAD_MODE_SLOT_IDS))
        self.assertEqual(len(bp.PAD_MODE_SLOT_IDS), len(bp.PAD_MODE_SLOT_LABELS))

    def test_the_screen_writes_the_jobs_only_while_a_button_has_the_mode(self):
        has = re.search(r"readonly property bool scHasCustomPads: (.*)", self.main).group(1)
        running = re.search(r"interval: 250; running: (root\.scUiLoaded && root\.scHasCustomPads && .*?);", self.main).group(1)
        self.assertIn("onScHasCustomPadsChanged: scSyncCustomPads()", self.main)
        self.run_js(r"""
const root = { scUiLoaded: true, scPadModeSlots: ['Default', 'STEMS', 'Default', 'BEAT_JUMP'], scPadJobAll: g.scPadJobAll, scCustomPadsNow: Array(16).fill('CUE2'), scCustomPadsSynced: false };
Object.defineProperty(root, 'scHasCustomPads', { get: fn([root], 'function () { return ' + %s + ' }') });
const sync = fn([root, { Planck }], %s), runs = fn([root, { root }], 'function () { return ' + %s + ' }');
assert.deepEqual(did(sync), []); assert.equal(runs(), false, 'no timer');
root.scPadModeSlots = ['Default', 'STEMS', 'CUSTOM', 'BEAT_JUMP'];
assert.equal(runs(), true); assert.deepEqual(did(sync), Array.from({ length: 16 }, (_, i) => '/GUI/Scripted/EngineXCustomPad' + i + '=' + 3 / 128)); assert.equal(runs(), false, 'done');
root.scPadModeSlots = ['Default', 'STEMS', 'Default', 'BEAT_JUMP']; root.scCustomPadsNow = Array(16).fill('CUE3');
assert.deepEqual(did(sync), []); assert.equal(runs(), false);
// Return to Custom. Only the twelve changed pads are written; the other four still hold CUE2.
root.scPadModeSlots[2] = 'CUSTOM';
root.scCustomPadsNow = IN.stemRolls.concat(Array(4).fill('CUE2'));
assert.deepEqual(did(sync), IN.stemRolls.map((_, i) => '/GUI/Scripted/EngineXCustomPad' + i + '=' + (69 + i) / 128));
root.scCustomPadsNow = IN.performance.concat('CUE2');
assert.deepEqual(did(sync), IN.performance.map((_, i) => '/GUI/Scripted/EngineXCustomPad' + i + '=' + (81 + i) / 128));
""" % (json.dumps(has), json.dumps(function(self.main, "scSyncCustomPads")), json.dumps(running)))

    def test_nothing_is_other_while_no_button_has_the_mode(self):
        """The mode is a choice nobody has made: no deck can be in it, so every pad, light and display takes the way it had."""
        self.assertIn("property int scCustomPadDecks: 0", self.config)
        self.assertIn("else scCustomPadDecks = 0 }", re.search(r"onScHasCustomPadsChanged: .*", self.config).group(0))
        self.run_js(r"""
g.scCustomPadDecks = 0;
for (let n = 1; n <= 8; n++) for (const shift of [false, true]) {
    assert.equal(g.scPadJob(deckConfig, n), null);
    const way = '/Engine/Deck1/Pads/Pad' + n + '/' + (shift ? 'ShiftAction' : 'Action');
    assert.deepEqual(tap(n, shift), shift ? [way + '=true'] : [way + '=1', way + '=0']);
}
""")
        for name in ("ActionPadRGBLed.qml", "ActionPadSimpleLed.qml", "QuadPadRGBLed.qml"):
            led = (self.pack / CS / "private" / name).read_text(encoding="utf-8")
            self.assertIn("scPadsMode: scJob ? scJob.mode : deckConfig.padsMode", led)
            self.assertIn("scPadsEnabled: !scJob ? deckConfig.padsEnabled :", led)
            self.assertIn("return !scJob ? Planck.getProperty(padPath + name) :", led)


if __name__ == "__main__":
    unittest.main()
