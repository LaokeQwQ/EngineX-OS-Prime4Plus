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
        mix = (UI / "performance_mix.qml").read_text(encoding="utf-8")
        for name in ("scMixTrackId", "scMixStreamId"):
            helper = re.search(r"^    function " + name + r"\(.*?^    \}", mix, re.S | re.M)
            self.assertIsNotNone(helper, name)
            funcs.append(helper.group(0))
            names.append(name)
        script = "\n".join(funcs) + STUBS + "\nObject.assign(root, {" + ",".join(names) + "});\n" + checks
        result = subprocess.run(["node", "-"], input=script, encoding="utf-8", capture_output=True, timeout=15)
        self.assertEqual(result.returncode, 0, result.stderr)

    def test_preview_uses_same_visible_only_clock_and_each_rows_real_length(self):
        preview = (UI / "performance_radar_rows.qml").read_text(encoding="utf-8")
        self.assertIn("root.scControlCenterOpen && root.scGuidePanels > 0", QML)
        self.assertIn("(root.scGuideEnabled && root.scGuideViewers > 0) || root.scGuidePreview", QML)
        self.assertIn("root.scGuideWatching ? root.scGuidePair() : null", QML)
        self.assertIn("active: visible", preview)
        self.assertIn("root.scGuidePanels++", preview)
        self.assertIn("root.scGuidePanels--", preview)
        self.assertIn("root.scGuideStatus(radarRow.deck)", preview)
        self.assertIn("root.scGuideColor(radarRow.deck, index)", preview)
        self.assertNotRegex(preview, r"Timer|XMLHttpRequest|MouseArea|TapHandler|scCall\(")
        cap = bp.cue_capsule("", "fixture.deckIndex", 22, 16, badge=True)
        self.assertIn("root.scGuideColor(scGuideSlot.deckNo, index)", cap)
        self.assertIn("width >= 50 && width < 68 && configured && root.scVocalRadar", cap)
        self.assertIn("text: root.scGuideText(scGuideSlot.deckNo, scGuideSlot.compactRadar)", cap)
        self.assertIn('hasHint: hint.text !== "" || (scGuideSlot.compactRadar && voice.length > 0)', cap)

    def test_remote_display_churn_does_not_reset_local_session(self):
        # Qt notifies dependents only when these typed bindings change value.
        # Run their real expressions and fail on any direct shadow read in the pair.
        bindings = []
        for name in ("scGuideWatching", "scGuideShadowA", "scGuideShadowB"):
            expr = re.search(r"readonly property bool " + name + r": (.+)$", QML, re.M)
            self.assertIsNotNone(expr)
            bindings.append(f"root.{name} = {expr.group(1)};")
        self.js("function updateInputs() {\n" + "\n".join(bindings) + r"""
}
root.scVocalRadar = true;
root.scRadarBars = 8;
root.scGuideEnabled = true;
root.scGuideViewers = 1;
let remote = {3:true};
function update() {
    root.scShadowVisible = d => !!remote[d];
    const old = [root.scGuideWatching, root.scGuideShadowA, root.scGuideShadowB];
    updateInputs();
    root.scShadowVisible = () => assert.fail("session subscribed to the shared shadow map");
    if (old[0] !== root.scGuideWatching || old[1] !== root.scGuideShadowA || old[2] !== root.scGuideShadowB)
        root.scGuideSession = root.scGuideWatching ? scGuidePair() : null;
}
update();
scGuideTick();
const pair = root.scGuideSession;
root.scGuideViewers = 2;
remote = {4:true};
update();
assert.equal(root.scGuideSession, pair);
calls[0].answer(response(8));
assert.equal(root.scGuideRadar.overlap, 8);
remote = {1:true, 4:true};
update();
assert.equal(root.scGuideSession.a.reason, "local");
assert.equal(root.scGuideSession.b.reason, "");
remote = {2:true};
update();
assert.equal(root.scGuideSession.a.reason, "");
assert.equal(root.scGuideSession.b.reason, "local");
remote = {1:true, 2:true};
update();
assert.equal(root.scGuideSession, null);
""")

    def test_paused_single_deck_preview_works_in_both_directions_without_cues(self):
        self.js(r"""
root.scVocalRadar = root.scGuidePreview = true;
root.scRadarBars = 8;
root.scGuideCueA = root.scGuideCueB = 2;
a.PlayState.state = false;
b["Track/SongLoaded"].state = false;
a.CurrentBPM.unnormalized = 0; // paused Engine can publish speed without CurrentBPM
a.SpeedState = {string:"+2.00%"};
root.scGuideSession = scGuidePair();
scGuideTick();
assert.equal(root.scGuideDrop, "");
assert.equal(calls.length, 1);
assert.equal(root.scGuideQuery.stamp.speedA, 1.02);
calls[0].answer({ready:false, at:now, a:1, b:2, bars:8, trackA:1, positionA:2, playingA:false,
                 reasonB:"stale", voiceA:[0, 30, 65], delayBars:2});
assert.equal(scGuideText(1), "VOX 3 bars");
assert.equal(scGuideText(2), "");
assert.equal(scGuideStatus(1), "3/8 bars · Teal: voice");
assert.equal(scGuideStatus(2), "Optional: load a track to compare");
assert.equal(root.scGuideRadar.delayBars, 0);
assert.notEqual(scGuideColor(1, 0), "transparent"); // valid silence is known, not absent
assert.notEqual(scGuideColor(1, 2), scGuideColor(1, 1));
assert.equal(scGuideColor(1, 3), "transparent");
assert.equal(scGuideColor(2, 0), "transparent");
assert.deepEqual(scGuideVoice(2), []);
a["Track/SongLoaded"].state = false;
root.scGuideSession = scGuidePair();
assert.equal(root.scGuideSession, null);
scGuideTick();
assert.equal(calls.length, 1);
b["Track/SongLoaded"].state = true;
root.scGuideSession = scGuidePair();
now += 1500; scGuideTick();
calls[1].answer({ready:false, at:now, a:1, b:2, bars:8, trackB:2, playingB:false, positionB:2,
                 voiceB:Array(8).fill(33), reasonA:"stale"});
assert.equal(scGuideText(2), "VOX 8 bars");
assert.equal(scGuideText(1), "");
assert.equal(scGuideStatus(1), "Optional: load a track to compare");
b["Track/SongLoaded"].state = false;
root.scGuideSession = scGuidePair();
root.scGuideRadar = null;
for (const [lang, msg] of [["zh-Hans", "请载入曲目 · 可单盘预览"], ["zh-Hant", "請載入曲目 · 可單盤預覽"], ["es", "Carga una pista · basta un deck"]]) {
    root.scLang = lang;
    assert.equal(scGuideStatus(1), msg);
}
""")

    def test_partial_rows_do_not_extend_clashes_or_authorize_delay(self):
        self.js(r"""
root.scVocalRadar = true;
root.scDropGuide = false;
root.scRadarBars = 8;
root.scGuideSession = scGuidePair();
scGuideTick();
const stamp = root.scGuideQuery.stamp;
const partial = {...response(8), ready:false, playingA:true, playingB:false,
                 voiceA:[16,63,72], voiceB:[40,70], clash:[15,45], reasonA:"short", delayBars:3};
calls[0].answer(partial);
assert.equal(scGuideText(2), "VOX × 1/2");
assert.equal(scGuideStatus(2), "2/8 bars · Teal: voice · Red: overlap 1/2");
assert.equal(root.scGuideRadar.delayBars, 0);
assert.equal(scGuideColor(1, 1), "#ff6849");
assert.equal(scGuideColor(2, 1), "#ff6849");
assert.notEqual(scGuideColor(1, 2), "#ff6849");
assert.equal(scGuideColor(2, 2), "transparent");
for (const bad of [{ready:true}, {clash:[40]}, {clash:[40,50,20]}, {playingB:true},
                   {voiceA:[1,99,101]}, {voiceB:[null,1]}, {voiceB:Array(9).fill(1)},
                   {positionB:1.3}, {trackA:99}, {liveIdB:42}]) {
    assert.equal(scGuideReadRadar(stamp, {...partial, ...bad}), null);
}
a["Track/TrackPosition"].unnormalized += 96000;
now += 100; scGuideTick();
assert.equal(root.scGuideRadar, null); // even a short row must disappear on seek
""")

    def test_native_meter_is_separate_from_forecasts_and_adapts_the_shared_clock(self):
        self.js(r"""
root.scVocalRadar = true;
root.scDropGuide = false;
root.scRadarBars = 8;
a["Track/Stemmed"] = {state:true};
a["Stems/VocalState"] = {state:false}; // File ready before the availability lamp
a["Stems/VocalBackgroundActive"] = {state:true};
root.scGuideSession = scGuidePair();
root.scGuideSince = now;
scGuideTick();
const stamp = root.scGuideQuery.stamp;
const sample = {ready:false, a:1, b:2, at:now, feedAt:now, bars:8, trackA:1, trackB:2,
                playingA:true, playingB:false, positionA:2, positionB:2, reasonA:"native", nowA:0,
                voiceB:[0,75,10], reasonB:"short", delayBars:4};
for (const bad of [{nowA:-1}, {nowA:101}, {nowA:"3"}, {nowA:1.5}, {nowA:null}, {reasonA:"missing"},
                   {reasonA:"muted"}, {playingA:false}, {playingA:undefined}, {voiceA:[20],clash:[20]},
                   {liveIdA:99}, {trackA:5}, {positionA:45}, {feedAt:now-1}, {feedAt:undefined}, {feedAt:now+251}])
    assert.equal(scGuideReadRadar(stamp, {...sample, ...bad}), null);
calls[0].answer(sample);
assert.equal(scGuideNow(1), 0);
assert.equal(scGuideNow(2), -1);
assert.equal(scGuideNow(3), -1);
assert.equal(scGuideText(1), "VOX NOW 0");
assert.equal(scGuideText(1, true), "NOW 0");
assert.equal(scGuideText(2), "VOX 3 bars");
assert.equal(scGuideText(2, true), ""); // compact forecasts use just the strip
assert.deepEqual(scGuideVoice(1), []);
assert.equal(scGuideColor(1, 0), "transparent");
assert.equal(scGuideColor(2, 1), "#56e8d8");
assert.equal(root.scGuideRadar.overlap, 0);
assert.equal(root.scGuideRadar.delayBars, 0);
assert.deepEqual(root.scGuideRadar.clash, []);
for (const [lang, msg] of [["en","Vocals now 0/100"], ["zh-Hans","当前人声 0/100"],
                           ["zh-Hant","目前人聲 0/100"], ["es","Voz ahora 0/100"]]) {
    root.scLang = lang;
    assert.ok(scGuideStatus(1).includes(msg));
}
root.scLang = "en";
advance(499); scGuideTick();
assert.equal(calls.length, 1);
advance(1); scGuideTick();
assert.equal(calls.length, 2);
advance(500); scGuideTick(); // stale level, valid partner and a pending request
assert.equal(scGuideNow(1), -1);
assert.equal(scGuideText(1), "");
assert.equal(scGuideText(2), "VOX 3 bars");
assert.equal(calls.length, 2);
calls[1].answer({...sample, nowA:undefined, positionA:3, at:now, feedAt:now});
assert.match(scGuideStatus(1), /no forecast/i);
advance(999); scGuideTick();
assert.equal(calls.length, 2);
advance(1); scGuideTick();
assert.equal(calls.length, 3); // 1.5 seconds since the last dispatch without a reading
advance(751);
calls[2].answer({...sample, nowA:90, at:now-751, feedAt:now-751, positionA:4});
assert.equal(scGuideNow(1), -1); // late reply cannot restart the meter
assert.equal(scGuideText(2), "VOX 3 bars"); // independent, still valid forecast
""")

    def test_two_native_levels_clear_on_transport_and_identity_changes(self):
        self.js(r"""
root.scVocalRadar = root.scGuidePreview = true;
root.scRadarBars = 8;
b.PlayState.state = true;
for (const deck of [a,b]) {
    deck["Track/Stemmed"] = {state:true};
    deck["Stems/VocalBackgroundActive"] = {state:true};
}
root.scGuideSession = scGuidePair();
scGuideTick();
const sample = {ready:false, a:1, b:2, at:now, feedAt:now, bars:8, trackA:1, trackB:2,
                playingA:true, playingB:true, positionA:2, positionB:2, reasonA:"native", reasonB:"native",
                nowA:64, nowB:100};
calls[0].answer(sample);
assert.equal(scGuideText(1), "VOX NOW 64");
assert.equal(scGuideText(2), "VOX NOW 100");
assert.deepEqual(scGuideVoice(2), []);
assert.equal(root.scGuideRadar.ready, false);
assert.equal(root.scGuideRadar.overlap, 0);
b["Track/TrackPosition"].unnormalized += 44100; // a seek ends the snapshot
scGuideTick();
assert.equal(root.scGuideRadar, null);
b["Track/TrackPosition"].unnormalized -= 44100;
for (const [key,value] of [["Stems/VocalBackgroundActive",false], ["Track/Stemmed",false],
                           ["Track/SongLoading",true], ["Track/SongLoaded",false], ["PlayState",false]]) {
    const old = b[key];
    b[key] = {state:value};
    const pair = scGuidePair();
    const stamp = {pair, at:now, posA:2, posB:2, speedA:1, speedB:1.25};
    assert.equal(scGuideReadRadar(stamp, {...sample}), null, key);
    if (key === "Stems/VocalBackgroundActive") assert.equal(pair.b.reason, "muted");
    b[key] = old;
}
advance(500);
b["Track/TrackPosition"].unnormalized += 44100 * .625;
scGuideTick();
assert.equal(calls.length, 2);
b["Track/TrackNetworkPath"] = {string:"net://bbb/library/different.wav"};
root.scGuideSession = scGuidePair(); // track ID and position match, volume changed
calls[1].answer({...sample, at:now, feedAt:now, positionA:2.5, positionB:2.625});
assert.equal(root.scGuideRadar, null);
""")

    def test_missing_analysis_is_not_a_clear_voice_strip(self):
        self.js(r"""
root.scVocalRadar = true;
root.scDropGuide = false;
root.scRadarBars = 16;
root.scGuideSession = scGuidePair();
scGuideTick();
calls[0].answer({ready:false, at:now, a:1, b:2, bars:16, reasonA:"analysis", reasonB:"rendering"});
assert.equal(root.scGuideRadar, null);
assert.match(scGuideStatus(1), /vocal analysis/i);
assert.match(scGuideStatus(2), /live Stems/i);
assert.equal(scGuideText(1), "");
assert.equal(scGuideColor(1, 0), "transparent");
a["Stems/VocalState"] = {state:true};
a["Stems/VocalBackgroundActive"] = {state:false};
root.scGuideSession = scGuidePair();
advance(1500); scGuideTick();
calls[1].answer({ready:false, at:now, a:1, b:2, bars:16, reasonA:"muted",
                 trackB:2, positionB:2, voiceB:Array(16).fill(64)});
assert.equal(scGuideStatus(1), "Unmute vocals");
assert.equal(scGuideText(1), "");
assert.equal(scGuideText(2), "VOX 16 bars");
""")

    def test_pair_identity_matches_mix_feed_and_rejects_prior_stream(self):
        self.js(r"""
root.scVocalRadar = true;
root.scDropGuide = false;
root.scRadarBars = 8;
a["Track/TrackUri"].string = "file:///x?trackId=711%20db-a&databaseUuid=db-a";
a["Track/TrackId"].string = "42"; // URI key is authoritative
b["Track/TrackUri"].string = "streaming://TIDAL/Track/102";
root.scGuideSession = scGuidePair();
scGuideTick();
const stamp = root.scGuideQuery.stamp;
root.scGuideSince = now - 200;
const frame = {...response(8), trackA:711, liveIdB:102, feedAt:now-100};
assert.equal(scGuideReadRadar(stamp, {...frame, feedAt:now-250}), null); // identical ID, prior drive
assert.equal(scGuideReadRadar(stamp, {...frame, feedAt:undefined}), null);
assert.equal(scGuideReadRadar(stamp, frame).overlap, 8);
assert.equal(scGuideReadRadar(stamp, {...frame, trackA:42}), null);
assert.equal(scGuideReadRadar(stamp, {...frame, liveIdB:101}), null);
assert.equal(scGuideReadRadar(stamp, {...frame, liveIdB:undefined}), null);
assert.ok(!calls[0].url.includes("TIDAL") && !calls[0].url.includes("file:"));
""")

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
