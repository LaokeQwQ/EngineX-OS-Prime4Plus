"""Exercise the PRIME 4+ guide's actual QML helpers against Planck and HTTP stubs."""
import re
import shutil
import subprocess
import sys
import unittest
from pathlib import Path

UI = Path(__file__).resolve().parents[1] / "ui-mod"
sys.path.insert(0, str(UI))
import build_packs as bp  # noqa: E402

QML = (UI / "performance_guide.qml").read_text(encoding="utf-8")


class PrimePerformanceGuide(unittest.TestCase):
    def test_reuses_slot_and_sleeps_when_hidden(self):
        main = "\n".join(new for _, new in bp.edits(False, board="JC11S")["Skins/Embedded/EmbeddedMain.qml"])
        self.assertEqual(main.count("function scGuidePair("), 1)
        self.assertIn('root.scBoard === "JC11S"', QML)
        self.assertIn("root.scGuideEnabled && root.scGuideViewers > 0", QML)
        self.assertIn("running: !!root.scGuideSession", QML)
        self.assertNotRegex(QML, r"\.(?:state|value|unnormalized)\s*=(?!=)|\.open\(\"POST\"")
        cap = bp.cue_capsule("", "fixture.deckIndex", 22, 16, badge=True)
        self.assertEqual(cap.count("id: scGuideSlot"), 1)
        self.assertEqual(cap.count("&& !scGuideSlot.visible"), 2)
        self.assertEqual(cap.count("Layout.preferredWidth: 112"), 1)
        self.assertNotIn("scGuideSlot", bp.cue_capsule("", "fixture.deckIndex", 22, 16))
        slot = cap.split("id: scGuideSlot", 1)[1]
        self.assertIn("active: parent.visible && width >= 68", slot)
        self.assertIn("visible: active && !!item && item.hasHint", slot)
        self.assertNotRegex(slot, r"MouseArea|TapHandler|Timer|Layout\.|XMLHttpRequest")

    def js(self, checks):
        if not shutil.which("node"):
            self.skipTest("requires Node")
        funcs = re.findall(r"^\tfunction scGuide\w+\(.*?^\t\}", QML, re.S | re.M)
        names = re.findall(r"^\tfunction (scGuide\w+)\(", QML, re.M)
        self.assertEqual(len(funcs), len(names))
        script = "\n".join(funcs) + STUBS + "\nObject.assign(root, {" + ",".join(names) + "});\n" + checks
        result = subprocess.run(["node", "-"], input=script, encoding="utf-8", capture_output=True, timeout=15)
        self.assertEqual(result.returncode, 0, result.stderr)

    def test_guidance_uses_both_tempos_and_selected_hot_cues(self):
        self.js(r"""
const hint = () => scGuideTiming(scGuidePair());
assert.equal(hint(), "D2 in 8b"); // A 24 beats away, B 16; different source tempos and sample rates
a.CurrentBPM.unnormalized = 150;
assert.equal(hint(), "D2 in 4b");
a.CurrentBPM.unnormalized = 120;
b.CurrentBPM.unnormalized = 80;
assert.equal(hint(), "D2 NOW");
b.PlayState.state = true;
assert.equal(hint(), "D2 SYNC");
b.CurrentBPM.unnormalized = 60;
assert.equal(hint(), "D2 late 8b");
b.CurrentBPM.unnormalized = 120;
assert.equal(hint(), "D2 early 8b");
a.PlayState.state = false;
assert.equal(hint(), "D1 late 8b");
root.scLang = "zh-Hans";
a["Track/TrackPosition"].unnormalized += 8 * 48000;
assert.equal(hint(), "D1 8拍后");
a["Track/TrackPosition"].unnormalized = 15 * 48000;
assert.equal(hint(), ""); // passed, never cue back
a["Track/TrackPosition"].unnormalized = 0;
a.BeatNumber.unnormalized = -1;
assert.equal(hint(), "");
a.BeatNumber.unnormalized = 0;
a.CurrentBPM.unnormalized = 0;
assert.equal(hint(), "");
a.CurrentBPM.unnormalized = 120;
for (const key of ["Track/LoopEnableState", "Track/SlipModeActive", "ExternalScratchWheelTouch", "Track/SongLoading"]) {
    b[key] = {state: true};
    assert.equal(scGuidePair(), null);
    b[key].state = false;
}
root.scGuideCueB = 4;
assert.equal(scGuidePair(), null);
root.scGuideCueB = 3;
b.PlayState.state = false;
assert.equal(scGuidePair(), null);
""")

    def test_radar_rejects_stale_feed_after_pre_request_hot_cue_seek(self):
        self.js(r"""
root.scVocalRadar = true;
root.scRadarBars = 8;
root.scGuideSession = scGuidePair();
// Track IDs, URIs and request-to-response positions are all valid. Only the
// forecast origin exposes that the server has not seen the jump yet.
a["Track/TrackPosition"].unnormalized += 48000 * 4;
scGuideTick();
calls[0].answer({...response(8), positionA:2});
assert.equal(root.scGuideRadar, null);
advance(1500);
b["Track/TrackPosition"].unnormalized += 44100 * 2;
scGuideTick();
calls[1].answer({...response(8), positionB:2});
assert.equal(root.scGuideRadar, null);
// The server's prediction is made 800 ms after dispatch, delivered 400 ms
// later. A moves at 1.5x. B first stays paused, then plays at 1.25x.
a.CurrentBPM.unnormalized = 180;
for (const playing of [false, true]) {
    b.PlayState.state = playing;
    root.scGuideSession = scGuidePair();
    now += 1500;
    scGuideTick();
    const origin = response(8);
    origin.at += 800;
    origin.positionA += 1.2;
    if (playing) origin.positionB += 1;
    now += 1200;
    a["Track/TrackPosition"].unnormalized += 48000 * 1.8;
    if (playing) b["Track/TrackPosition"].unnormalized += 44100 * 1.5;
    calls[calls.length-1].answer(origin);
    assert.equal(root.scGuideRadar.overlap, 8);
}
""")

    def test_radar_unknown_is_not_safe_and_only_one_request_runs(self):
        self.js(r"""
root.scVocalRadar = true;
for (const n of [8, 32, 16]) {
    root.scRadarBars = n;
    const stamp = {pair:scGuidePair(), at:now, posA:2, posB:2, speedA:1, speedB:1.25};
    assert.equal(scGuideReadRadar(stamp, response(n)).overlap, n);
    assert.equal(scGuideReadRadar(stamp, {...response(n), clash: []}), null);
    assert.equal(scGuideReadRadar(stamp, {...response(n), trackB: 99}), null);
    assert.equal(scGuideReadRadar(stamp, {...response(n), bars: n + 1}), null);
    for (const bad of [{at:now-1}, {at:now+1}, {at:undefined}, {positionA:"2"}, {positionB:null}]) {
        assert.equal(scGuideReadRadar(stamp, {...response(n), ...bad}), null);
    }
}
root.scGuideSession = scGuidePair();
scGuideTick();
assert.equal(calls.length, 1);
assert.match(calls[0].url, /\/performance\/radar\?a=1&b=2&bars=16$/);
advance(1550);
scGuideTick();
assert.equal(calls.length, 1);
calls[0].answer({ready:false, reason:"pending"});
assert.equal(root.scGuideRadar, null);
assert.equal(scGuideText(1), root.scGuideDrop);
scGuideTick();
calls[1].answer(response(16));
assert.equal(scGuideText(2), "VOX +4 bars");
assert.equal(scGuideText(1), root.scGuideDrop);
advance(1500);
scGuideTick();
b["Track/TrackPosition"].unnormalized += 44100;
calls[2].answer(response(16)); // reply from before a seek
assert.equal(root.scGuideRadar, null);
advance(1500);
scGuideTick();
b["Track/TrackUri"].string = "other";
root.scGuideSession = scGuidePair();
calls[3].answer(response(16)); // late for an old URI, even if the same numeric id
assert.equal(root.scGuideRadar, null);
advance(1500);
scGuideTick();
advance(3000);
scGuideTick();
assert.ok(calls[4].aborted);
assert.equal(calls.length, 6);
calls[5].answer({...response(16), delayBars: 0, clash: Array(16).fill(29)});
assert.equal(root.scGuideRadar.overlap, 0);
root.scGuideDrop = "";
assert.equal(scGuideText(2), "VOX × 0/16");
root.scGuideRadar = null;
assert.equal(scGuideText(2), "");
""")


STUBS = r"""
const assert = require("node:assert/strict");
const calls = [];
let now = 1000;
Date.now = () => now;
class XMLHttpRequest {
    open(method, url) { assert.equal(method, "GET"); this.url = url; }
    send() { calls.push(this); }
    abort() { this.aborted = true; }
    answer(body) {
        this.status = 200; this.readyState = 4; this.responseText = JSON.stringify(body);
        this.onreadystatechange();
    }
}
function deck(d, hz, own, cue, mark) {
    return {
        "Track/SongLoaded": {state:true}, "Track/SongAnalyzed": {state:true},
        "Track/TrackUri": {string:"song" + d}, "Track/TrackId": {string:String(d)},
        "Track/TrackPosition": {unnormalized:2 * hz}, "Track/SampleRate": {value:hz},
        "Track/TrackLength": {unnormalized:100 * hz}, PlayState:{state:d === 1},
        BeatNumber:{unnormalized:0}, OriginalBPM:{unnormalized:own}, CurrentBPM:{unnormalized:120},
        ["Track/QuickCue" + cue + "Exists"]:{state:true},
        ["Track/QuickCue" + cue + "Position"]:{value:mark * hz}
    };
}
const a = deck(1, 48000, 120, 8, 14), b = deck(2, 44100, 96, 3, 12);
const response = bars => ({
    at: now, positionA: a["Track/TrackPosition"].unnormalized / 48000, positionB: b["Track/TrackPosition"].unnormalized / 44100,
    ready: true, a: 1, b: 2, trackA: 1, trackB: 2, bars, delayBars: 4,
    voiceA: Array(bars).fill(60), voiceB: Array(bars).fill(90), clash: Array(bars).fill(30)
});
function advance(ms) { now += ms; a["Track/TrackPosition"].unnormalized += ms * 48; }
const root = {
    scDropGuide:true, scVocalRadar:false, scGuideA:1, scGuideB:2, scGuideCueA:8, scGuideCueB:3,
    scGuideDrop:"", scGuideRadar:null, scGuideNextRadar:0, scLang:"en", scNothing(){},
    scShadowVisible(){ return false; },
    scTr(path) {
        const [, d, key] = /^\/Engine\/Deck([12])\/(.+)$/.exec(path);
        return (d === "1" ? a : b)[key] || null;
    }
};
"""


if __name__ == "__main__":
    unittest.main()
