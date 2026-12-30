"""#506: the CUE lights of the PRIME 4 and PRIME 4+ (mixer_cue_files in engine-ui-guard), without an Engine.

The guard changes the two official mixer files (here: the lines it looks for, and as much around them as it takes to be QML). What it puts into the device
file is then run in node against a model of the unit: Engine and the mixer hardware keep a CUE state each and turn it over at every press they hear.
The model of the hardware is what its own program does; the real Engine is cue-light-driver.py's part."""
import hashlib
import json
import os
import re
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path

REPO = Path(__file__).resolve().parents[2]
GUARD = REPO / "rootfs-overlay/etc/enginex/engine-ui-guard"
DEVICE = '''import Device 0.1

Device {
    id: device

    function sysExToIntList(sysExString) {
        return []
    }

    function sysEx(sysExString) {
        const cueStateResponse = [0xf0, 0x00, 0x02, 0x0b, 0x00, 0x08, 0x4d]
        if (valueList[6] === cueStateResponse[6]) {
            let cueInfo = valueList[9]
            for (let j = 0; j < 4; j++) {
                let state = Boolean(cueInfo & (1 << j))
                Planck.getProperty("/Engine/Deck%1/PFL".arg(j + 1)).translator.state = state
            }
        }
    }
}
'''
ASSIGNMENTS = '''import OutputAssignment 0.1

MidiAssignment {
    Repeater {
        id: pflRepeater
        model: 4

        ValueNoteAssignment {
            note: 13
            output: QtObject {
                function setValue(channel, value, assignmentEnabled) {
                    Planck.getProperty("/Engine/Deck%1/PFL".arg(index + 1)).translator.state = Boolean(value)
                }
            }
        }
    }

    Component.onCompleted: {
        Midi.sendSysEx("F0 00 02 0B 00 08 64 00 01 01 F7")
    }
}
'''
MODEL = r'''
const CASE = %s, CODE = %s;
let seed = CASE.seed; const rnd = () => (seed = (seed * 1103515245 + 12345) %% 2147483648) / 2147483648;
let now = 0, queue = [], serial = 0;
const at = (ms, f) => { const e = {t: now + ms, n: ++serial, f}; queue.push(e); return e; };
const upto = end => { for (;;) { queue.sort((a, b) => a.t - b.t || a.n - b.n); if (!queue.length || queue[0].t > end) break; const e = queue.shift(); now = e.t; e.f(); } now = end; };
let solo = false, chip = CASE.chip, pressed = 0;
const turn = (bits, ch) => { bits ^= 1 << ch; return solo && bits >> ch & 1 ? 1 << ch : bits; };
const engine = [0, 1, 2, 3].map(() => { let v = false; return {translator: {get state() { return v; }, set state(x) { x = !!x; if (x !== v) { v = x; at(1, check); } }}}; });
const bits = () => engine.reduce((s, e, k) => s | (e.translator.state ? 1 << k : 0), 0);
const press = ch => { const b = turn(bits(), ch); engine.forEach((e, k) => { e.translator.state = !!(b >> k & 1); }); };
String.prototype.arg = function (v) { return this.replace(/%%\d/, v); };
const line = CASE.line || 0; // the channels on LINE, bit 0 for CH1
const Planck = {getProperty: p => { const l = /^\/Engine\/Mixer\/Channel(\d)\/Line$/.exec(p); if (l) return {translator: {state: !!(line >> (l[1] - 1) & 1)}};
  const m = /^\/Engine\/Mixer\/Channel(\d)\/PFL$/.exec(p); return m ? engine[m[1] - 1] : null; }};
let answer = () => {}, check = () => {};
const Midi = {
  sendSysEx: () => at(2 + rnd() * 5, () => { const b = chip; at(2 + rnd() * 30, () => { try { answer(b); } catch (e) {} }); }),
  sendNoteOn: (ch, n, v) => { if (n === 13 && v) { pressed++; at(2, () => { chip = turn(chip, ch); at(3, () => check()); }); } },
};
if (CODE) { const f = new Function('Planck', 'Midi', 'at', CODE + '\nreturn {scCueAnswer, scCueCheck};')(Planck, Midi, at); answer = f.scCueAnswer; check = f.scCueCheck; }
else answer = b => { for (let j = 0; j < 4; j++) Planck.getProperty('/Engine/Deck%%1/PFL'.arg(j + 1)).translator.state = !!(b & 1 << j); }; // the official one
Midi.sendSysEx(); upto(200);
const start = [bits(), chip];
const did = {
  press: ch => { at(rnd() * 40, () => press(ch)); at(rnd() * 8, () => { chip = turn(chip, ch); if (CASE.tells) at(3, () => check()); }); },   // both hear it, at different times
  shift: ch => { chip = turn(chip, ch); at(2, () => check()); },                                                                                // the Stems levels; the hardware knows no Shift
  auto: ch => { engine[ch].translator.state = !engine[ch].translator.state; },                                                                   // Engine chooses
  solo: () => { solo = !solo; },
};
for (const [what, ch, wait] of CASE.steps) { did[what](ch); upto(now + wait); }
const want = CASE.want === undefined ? null : CASE.want;
upto(now + 3000);
console.log(JSON.stringify({start, engine: bits(), chip, pressed, want}));
'''


@unittest.skipUnless(shutil.which("sh") and shutil.which("awk"), "needs a shell")
class CueLight(unittest.TestCase):
    def setUp(self):
        self.dir = tempfile.TemporaryDirectory()
        self.addCleanup(self.dir.cleanup)
        self.w = Path(self.dir.name)
        (self.w / "bin").mkdir()
        for name in ("mount", "umount"):
            self.tool(name, 'echo "%s $*" >> "$W/log"' % name)
        self.tool("mountpoint", 'grep -qx "$2" "$W/bound" 2>/dev/null')
        (self.w / "log").touch()

    def tool(self, name, body):
        p = self.w / "bin" / name
        p.write_text("#!/bin/sh\n%s\n" % body)
        p.chmod(0o755)

    def guard(self, board, device=DEVICE, assignments=ASSIGNMENTS, known=(DEVICE, ASSIGNMENTS)):
        d = self.w / "assign" / board
        d.mkdir(parents=True, exist_ok=True)
        for kind, text in (("Device", device), ("Assignments", assignments)):
            f = d / ("%s_Mixer_%s.qml" % (board, kind))
            f.write_text(text)
            os.utime(f, (1_600_000_000, 1_600_000_000))
        (self.w / "code").write_text(board + "\0")
        r = subprocess.run(["sh", str(GUARD), "mixer-cue"], capture_output=True, text=True, env={**os.environ, "W": str(self.w), "PATH": "%s:%s" % (self.w / "bin", os.environ["PATH"]),
                           "ENGINEX_MIGRATION": str(REPO / "rootfs-overlay/usr/libexec/enginex-migration"), "ENGINEX_PRODUCT_CODE_FILE": str(self.w / "code"),
                           "ENGINEX_ASSIGNMENT_DIR": str(self.w / "assign"), "ENGINEX_ASSIGNMENT_PATCHED": str(self.w / "patched"), "ENGINEX_UI_DIR": str(self.w / "ui"),
                           "ENGINEX_MIXER_CUE_KNOWN": " ".join(hashlib.sha256(t.encode()).hexdigest() for t in known)})
        self.assertEqual(r.returncode, 0, r.stderr)
        self.said = r.stderr
        return {k: self.w / "patched" / ("%s_Mixer_%s.qml" % (board, k)) for k in ("Device", "Assignments")}

    def test_both_files_of_the_two_models(self):
        for board in ("JC11", "JC11S"):
            out = self.guard(board)
            device, assignments = out["Device"].read_text(), out["Assignments"].read_text()
            self.assertNotIn("/Engine/Deck%1/PFL", device + assignments, "the path that Engine does not have")
            self.assertEqual((device.count("scCueAnswer(cueInfo)"), assignments.count("device.scCueCheck()")), (1, 2))
            self.assertEqual(device.count("{"), device.count("}"))
            self.assertEqual(assignments.count("{"), assignments.count("}"))
            for f in out.values():
                self.assertEqual(f.stat().st_mtime, 1_600_000_000 - 660, "the same at every start, and not the official file's")
        self.assertEqual((self.w / "log").read_text().count("mount --bind"), 4)

    def test_no_other_model(self):
        for board in ("JC16", "JP11", "JP21", "JP24", "JP07"):
            self.assertFalse(self.guard(board)["Device"].exists(), board)
        self.assertEqual((self.w / "log").read_text(), "")

    def test_a_file_we_do_not_know_stays_and_so_does_the_other(self):
        for device, assignments in ((DEVICE.replace("Deck%1/PFL", "Mixer/Channel%1/PFL"), ASSIGNMENTS), (DEVICE, ASSIGNMENTS.replace("Deck%1/PFL", "Mixer/Channel%1/PFL"))):
            out = self.guard("JC11", device, assignments)
            self.assertFalse(out["Device"].exists() or out["Assignments"].exists())
            self.assertIn("not the one we know", self.said)
        self.assertEqual((self.w / "log").read_text(), "")

    def test_a_later_official_file_that_keeps_the_two_places(self):  # known by its whole content, not by the two lines we change
        changed = [(DEVICE + "// and one line more\n", ASSIGNMENTS), (DEVICE, ASSIGNMENTS + "// and one line more\n")]
        for board in ("JC11", "JC11S"):
            for device, assignments in changed:
                out = self.guard(board, device, assignments)
                self.assertFalse(out["Device"].exists() or out["Assignments"].exists())
                self.assertEqual(self.said.count("not the one we know"), 1, self.said)
            self.guard(board, known=())  # the lines of the test are not the official files either
            self.assertIn("not the one we know", self.said)
        self.assertEqual((self.w / "log").read_text(), "", "nothing is bound")
        self.guard("JC11")
        self.guard("JC11", *changed[0])
        self.assertFalse((self.w / "patched/JC11_Mixer_Device.qml").exists(), "the copy of an earlier start stays behind")

    def test_the_two_places_are_looked_for_all_the_same(self):  # a sum we know by mistake
        device = DEVICE.replace("Deck%1/PFL", "Mixer/Channel%1/PFL")
        out = self.guard("JC11", device, known=(device, ASSIGNMENTS))
        self.assertFalse(out["Device"].exists() or out["Assignments"].exists())
        self.assertIn("not the one we know", self.said)

    def test_a_bind_that_fails_takes_the_other_back(self):
        self.tool("mount", 'echo "mount $*" >> "$W/log"; case $3 in *Assignments*) exit 1;; esac; echo "$3" >> "$W/bound"')
        self.guard("JC11")
        self.assertIn("umount %s" % (self.w / "assign/JC11/JC11_Mixer_Device.qml"), (self.w / "log").read_text())

    def test_a_second_start_begins_with_the_official_files(self):
        self.guard("JC11")
        files = [self.w / "assign/JC11" / ("JC11_Mixer_%s.qml" % k) for k in ("Device", "Assignments")]
        (self.w / "bound").write_text("".join("%s\n" % f for f in files))
        (self.w / "log").write_text("")
        self.guard("JC11")
        self.assertEqual((self.w / "log").read_text().splitlines()[:2], ["umount %s" % f for f in files])

    def code(self):
        text = self.guard("JC11")["Device"].read_text()
        js = text[text.index("    // EngineX #506"):text.index("    function sysExToIntList(")]
        js, n = re.subn(r"    property Timer (\w+): Timer \{\n        interval: (\d+)\n        onTriggered: (.*)\n    \}",
                        r"let \1_ = null; const \1 = {restart() { if (\1_) \1_.f = () => {}; \1_ = at(\2, () => { \3; }); }};", js)
        self.assertEqual(n, 1)
        return re.sub(r"    property \w+ (\w+): (.*)", r"let \1 = \2;", js)

    def play(self, code, **case):
        case = {"seed": 1, "chip": 0, "tells": True, "steps": [], **case}
        r = subprocess.run(["node", "-e", MODEL % (json.dumps(case), json.dumps(code))], capture_output=True, text=True, timeout=60)
        self.assertEqual(r.returncode, 0, r.stderr[-600:])
        *journal, result = r.stdout.splitlines()
        return {**json.loads(result), "journal": journal}

    @unittest.skipUnless(shutil.which("node"), "needs node")
    def test_the_journal_says_when_cue_of_a_channel_on_line_changes(self):
        ours = self.code()
        r = self.play(ours, line=8, steps=[["press", 3, 500], ["press", 2, 500], ["press", 3, 500]])  # CH4 is on LINE, CH3 on USB
        self.assertEqual(r["journal"], ["EngineX mixer: CUE of a channel on LINE: CH4", "EngineX mixer: CUE of a channel on LINE: none"])
        self.assertEqual(self.play(ours, steps=[["press", 3, 500]])["journal"], [])  # nothing on LINE, nothing to say

    @unittest.skipUnless(shutil.which("node"), "needs node")
    def test_the_light_and_the_headphones_agree(self):
        ours = self.code()
        cases = {  # steps, CUE states of the hardware at the start, what CUE has to be at the end
            "a press": ([["press", 3, 500]], 0, 8),
            "twice, quickly": ([["press", 3, 30], ["press", 3, 500]], 0, 0),
            "Shift + CUE: the Stems levels, and CUE stays": ([["press", 3, 500], ["shift", 3, 500]], 0, 8),
            "Shift + CUE with CUE off": ([["shift", 3, 500]], 0, 0),
            "Engine chooses CUE by itself": ([["auto", 2, 500]], 0, 4),
            "Engine starts anew, and CH3 and CH4 are in the headphones": ([], 12, 12),
            "Cue Solo": ([["solo", 0, 10], ["press", 0, 400], ["shift", 3, 400]], 0, 1),
            "Cue Solo, and Engine has three: the hardware cannot": ([["press", 0, 400], ["press", 2, 400], ["press", 3, 400], ["solo", 0, 10], ["shift", 1, 1500]], 0, None),
        }
        for name, (steps, chip, want) in cases.items():
            with self.subTest(name):
                r = self.play(ours, steps=steps, chip=chip)
                self.assertEqual((r["engine"], r["chip"]), (want, want) if want is not None else (r["chip"], r["chip"]))
                self.assertLessEqual(r["pressed"], 8, "it must come to an end")
        for name in ("Shift + CUE with CUE off", "Engine chooses CUE by itself", "Engine starts anew, and CH3 and CH4 are in the headphones"):  # what the official files do
            r = self.play(None, steps=cases[name][0], chip=cases[name][1])
            self.assertNotEqual(r["engine"], r["chip"], name)

    @unittest.skipUnless(shutil.which("node"), "needs node")
    def test_a_press_that_both_hear_is_never_undone(self):
        ours = self.code()
        for seed in range(1, 25):
            r = self.play(ours, seed=seed, tells=seed % 2 == 0, steps=[["press", (seed + k) % 4, 1 + (seed * 37 + k * 53) % 260] for k in range(12)])
            want = 0
            for k in range(12):
                want ^= 1 << (seed + k) % 4
            self.assertEqual((r["engine"], r["chip"]), (want, want), "seed %d: %s" % (seed, r))

    @unittest.skipUnless(shutil.which("node"), "needs node")
    def test_a_hardware_that_does_not_listen(self):  # the light goes by what is heard, and it is not pressed for ever
        r = self.play(self.code().replace("Midi.sendNoteOn(j, 13, 127)", "Midi.sendNoteOn(j, 99, 127)"), steps=[["shift", 3, 500]])
        self.assertEqual((r["engine"], r["chip"]), (8, 8))

    @unittest.skipUnless(shutil.which("node"), "needs node")
    def test_anything_at_all_ends_in_agreement(self):
        ours = self.code()
        for seed in range(1, 40):
            steps, x = [], seed
            for _ in range(20):
                x = (x * 1103515245 + 12345) % 2147483648
                steps.append([("press", "press", "shift", "auto", "solo")[x >> 8 & 3 if x >> 12 & 7 else 4], x >> 16 & 3, 1 + (x >> 20) % 300])
            r = self.play(ours, seed=seed, chip=seed % 16, tells=seed % 3 > 0, steps=steps)
            self.assertEqual(r["engine"], r["chip"], "seed %d: %s" % (seed, r))
            self.assertLess(r["pressed"], 60, "seed %d" % seed)


if __name__ == "__main__":
    unittest.main()
