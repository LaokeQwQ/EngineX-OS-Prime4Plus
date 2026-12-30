#!/usr/bin/env python3
"""#579: the beat that a CDJ on the link gets belongs to the place of the deck. Engine's beat counter is mostly one sound block older than its position."""

from __future__ import annotations

import importlib.util
import shutil
import subprocess
import sys
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "tools/az01-packer"))
SPEC = importlib.util.spec_from_file_location("ui_mod_build_packs_beat_place", ROOT / "tools/ui-mod/build_packs.py")
bp = importlib.util.module_from_spec(SPEC)
assert SPEC.loader is not None
SPEC.loader.exec_module(bp)


def function(name: str) -> str:
    """One function of the main page, up to its closing brace."""
    src = bp.SERVICES_MAIN
    at = src.index("\tfunction " + name + "(")
    return src[at:src.index("\n\t}\n", at) + 3]


@unittest.skipUnless(shutil.which("node"), "node is not here")
class BeatPlaceTests(unittest.TestCase):
    def run_js(self, body: str, *more: str) -> None:
        code = 'const assert = require("node:assert/strict")\nvar scBeatPairs = {}\n' + "".join(function(n) for n in ("scBeatAt", "scBeatWanted", *more)) + body
        res = subprocess.run(["node", "-e", code], capture_output=True, text=True, timeout=30)
        self.assertEqual(res.returncode, 0, res.stderr[-1500:])

    def test_the_beat_belongs_to_the_place_beside_it(self):
        # As it was read from the real Engine: the beat is one block of 9.4 ms older than the place, one time in six it is not.
        self.run_js(r"""
const bpm = 124, block = 9.375, off = (v, want) => ((v - want + 6) % 4 - 2) * 60000 / bpm
let now = 1e6, worst = 0, pos = 2000, n = 0
const step = (net, ms, late, grid) => {
	now += 100; pos += ms
	const beat = (((pos - late) * bpm / 60000 + grid) % 4 + 4) % 4, at = pos + 7.3
	return off(scBeatAt(1, net, beat, bpm, pos, at, now), ((at * bpm / 60000 + grid) % 4 + 4) % 4)
}
for (let i = 0; i < 600; i++) { const e = step("a", 100, i % 6 === 4 ? 0 : block, 1.3); if (i > 8) worst = Math.max(worst, Math.abs(e)) }
assert.ok(worst < 0.01, "a song: " + worst)
// A jump, with one read of which the beat is from before it.
pos += 40000 + 7
step("a", 100, 13, 1.3); worst = 0
for (let i = 0; i < 100; i++) worst = Math.max(worst, Math.abs(step("a", 100, i % 6 === 4 ? 0 : block, 1.3)))
assert.ok(worst < 0.01, "after a jump: " + worst)
// Another song with another grid is not measured by the last one.
pos = 0
let e = step("b", 100, 0, 2.9); assert.ok(Math.abs(e) < 0.01, "another song: " + e)
// A grid whose tempo is said a little wrong runs away from the place, slowly: the count follows it.
pos = 0; now += 10000; worst = 0
for (let i = 0; i < 2400; i++) {
	now += 100; pos += 100
	const real = pos * 124.004 / 60000, beat = ((pos - (i % 6 === 4 ? 0 : block)) * 124.004 / 60000) % 4
	const e = off(scBeatAt(2, "c", beat, bpm, pos, pos, now), real % 4)
	if (i > 8) worst = Math.max(worst, Math.abs(e))
}
assert.ok(worst < 0.5, "a tempo that is rounded: " + worst)
// A song without a grid: the count stands still, and nothing is made of it.
for (let i = 0; i < 100; i++) { now += 100; scBeatAt(4, "e", 0, bpm, i * 100, i * 100, now); assert.equal(scBeatPairs[4].agreed, 0) }
assert.equal(scBeatWanted(2, "c", bpm, scBeatPairs[2].now + 100), false); assert.equal(scBeatWanted(2, "c", bpm, scBeatPairs[2].now + 400), true)
assert.equal(scBeatWanted(2, "d", bpm, now + 100), true); assert.equal(scBeatWanted(3, "c", bpm, now), true)
""")

    def test_the_place_is_the_one_that_is_drawn(self):
        self.run_js(r"""
const root = globalThis, posts = []
var scDeckClock = true, scFourDeckRole = "", scShadowEmptyObject = {}, scDeckClockRequest = null, scDeckClockProps = {}, scDeckClockProbeAt = {}, scDeckClockPrevPos = {},
	scDeckClockPrevCue = {}, scDeckClockPrevLoaded = {}, scDeckClockPrevLen = {}, scDeckClockOut = [], scDeckClockPostAt = 0, scDeckClockSig = "", scDeckClockWasActive = false, scDeckClockDirty = false
var scDeckClockNetCache = {};
const scDeckClockTimer = {interval: 100}, scDeckClockConfirmTimer = {stop() {}, restart() {}}
class XMLHttpRequest { constructor() { this.readyState = 0 } open() { this.readyState = 1 } send(body) { this.readyState = 4; posts.push(JSON.parse(body)) } abort() { this.readyState = 0 } }
const place = {unnormalized: 48000 * 10}, beat = {unnormalized: 0}, touch = {state: false}, play = {state: true}, loading = {state: false}
const deck = {"/PlayState": play, "/Track/SongLoaded": {state: true}, "/Track/SongLoading": loading, "/Track/TrackLength": {unnormalized: 48000 * 200}, "/Track/CueLEDState": {state: false},
	"/DeckIsMaster": {state: true}, "/OriginalBPM": {unnormalized: 120}, "/CurrentBPM": {unnormalized: 120}, "/BeatNumber": beat, "/Track/TrackPosition": place, "/Track/SampleRate": {value: 48000},
	"/ExternalScratchWheelTouch": touch}
root.scTr = p => p.startsWith("/Engine/Deck1") ? deck[p.slice(13)] || null : null
let line = null
root.scWaveformPositionOf = d => d === 1 ? line : null
let t = 1e6; Date.now = () => t
const said = () => { t += 100; scDeckClockTick(); return posts[posts.length - 1][0] }
const near = (a, b, what) => assert.ok(Math.abs(a - b) < 1e-6, `${what}: ${a}, not ${b}`)
line = {currentPosition: place.unnormalized + 480} // 10 ms further than the property says
near(said().positionMs, 10010, "the place that is drawn"); near(said().beat, 0.02, "and the beat that is there")
line.currentPosition = place.unnormalized + 48000 // still the line of another song, or of before a jump
near(said().positionMs, 10000, "a line that is somewhere else"); near(said().beat, 0, "its beat")
line = null; near(said().positionMs, 10000, "no line")
line = {currentPosition: place.unnormalized + 480}
touch.state = true; near(said().positionMs, 10000, "a hand on the wheel"); touch.state = false
loading.state = true; near(said().positionMs, 10000, "a song is being loaded"); loading.state = false
play.state = false; near(said().positionMs, 10000, "the deck stands")
// The Share Decks reporter gives the estimator the same track by URI. Its samples must survive the clock post.
play.state = true;
const uri = "file:///media/Test/Take.wav";
deck["/Track/TrackUri"] = {string: uri};
scDeckClockNetCache = {}; // the track load invalidates the clock's cached path
for (let i = 0; i < 50; i++) {
    place.unnormalized += 4800;
    line.currentPosition = place.unnormalized + 480;
    const pos = place.unnormalized / 48;
    beat.unnormalized = (pos / 500) % 4;
    scBeatAt(1, uri, beat.unnormalized, 120, pos, pos, t + 99);
    said();
    assert.equal(scBeatPairs[1].net, uri, "clock post reset the shared track identity");
}
assert.ok(scBeatPairs[1].sure, "both reporters reach a calibrated estimate");

""", "scDeckClockDeckProps", "scDeckClockTick", "scDeckClockTrackNet")

if __name__ == "__main__":
    unittest.main()
