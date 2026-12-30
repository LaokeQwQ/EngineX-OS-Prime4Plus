#!/usr/bin/env python3
"""#579: SYNC on a deck of ours beside a CDJ that is MASTER. stream-sync says what the deck has to do (pkg/webui/link_follow.go), the screen does it."""

from __future__ import annotations

import importlib.util
import shutil
import subprocess
import sys
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "tools/az01-packer"))
SPEC = importlib.util.spec_from_file_location("ui_mod_build_packs_link_follow", ROOT / "tools/ui-mod/build_packs.py")
bp = importlib.util.module_from_spec(SPEC)
assert SPEC.loader is not None
SPEC.loader.exec_module(bp)


def function(name: str) -> str:
    """One function of the main page, up to its closing brace."""
    src = bp.SERVICES_MAIN
    at = src.index("\tfunction " + name + "(")
    return src[at:src.index("\n\t}\n", at) + 3]


HARNESS = r"""
const assert = require("node:assert/strict")
const root = globalThis
const scShadowEmptyObject = {}
const deck = (o) => Object.assign({
	"/Track/TrackNetworkPath": {string: "/media/Card/fixture.mp3"},
	"/SyncMode": {string: "BeatOrBarSync"}, "/DeckIsMaster": {state: true}, "/PlayState": {state: true}, "/Track/SongLoading": {state: false},
	"/Track/TrackLength": {unnormalized: 44100 * 200}, "/Track/SampleRate": {value: 44100}, "/Track/SetSongPosition": {value: 0},
	"/SpeedRange": {i: 0, entries: ["8%", "16%", "50%"], get string() { return this.entries[this.i] }, set index(v) { this.i = v }, get index() { return this.i }},
	"/Speed": {value: 0.5, writes: 0},
}, o || {})
let decks = {1: deck(), 2: deck()}
root.scTr = p => { const m = /^\/Engine\/Deck(\d)(\/.*)$/.exec(p); return m && decks[m[1]] ? decks[m[1]][m[2]] : null }
let pref = {string: "Beat"}
var scSyncPref = {translator: pref}, scSyncGuardPct = 0, scGlideOn = {}, scDvsOn = {}, scLinkFollowJump = 0
var scLiveStemsMask = 0
function scSyncLiveStemsMask() {}
function scSyncStemsEqChannel() {}
const presses = []
function scPress(path) { presses.push(path) }
var scLinkFollowDeck = 0, scLinkLeads = "", scLinkFollowSpeed = -1, scLinkFollowTimer = {restart() {}}
const follow = o => scLinkFollow(Object.assign({leads: "CDJ 1"}, o), [{deck: o.deck, net: "/media/Card/fixture.mp3"}]) // as stream-sync says it while the CDJ is MASTER
const near = (a, b, by, what) => assert.ok(Math.abs(a - b) <= by, `${what}: ${a}, not ${b}`)
"""


@unittest.skipUnless(shutil.which("node"), "node is not here")
class LinkFollowTests(unittest.TestCase):
    def run_js(self, body: str) -> None:
        functions = "".join(function(n) for n in ("scSyncTo", "scLinkFollow", "scApplyLiveStemsReply"))
        res = subprocess.run(["node", "-e", HARNESS + functions + body], capture_output=True, text=True, timeout=30)
        self.assertEqual(res.returncode, 0, res.stderr[-1500:])

    def test_what_sync_does(self):
        self.run_js(r"""
assert.equal(scSyncTo({string: "Off"}), 0)
assert.equal(scSyncTo({}), 0)
assert.equal(scSyncTo(null), 0)
root.scAutoMixOn = true; assert.equal(scSyncTo({string: "BeatOrBarSync"}), 0, "Auto Mix is on"); root.scAutoMixOn = false
assert.equal(scSyncTo({string: "BeatOrBarSync"}), 2)
pref.string = "Bar"; assert.equal(scSyncTo({string: "BeatOrBarSync"}), 3)
assert.equal(scSyncTo({string: "TempoSync"}), 1, "a hand on the platter takes the beat, the tempo stays")
pref.string = "Tempo"; assert.equal(scSyncTo({string: "BeatOrBarSync"}), 1)
""")

    def test_the_deck_gets_the_pitch(self):
        self.run_js(r"""
scApplyLiveStemsReply(JSON.stringify({ok: true, liveStemsMask: 0, follow: {deck: 1, pitch: 3.2258, leads: "CDJ 1"}}))
near(decks[1]["/Speed"].value, 0.5 + 3.2258 / 16, 1e-9, "the fader's place")
assert.equal(decks[2]["/Speed"].value, 0.5, "the other deck is left alone")
assert.equal(decks[1]["/Track/SetSongPosition"].value, 0, "no jump was asked for")
// Further than the range goes: the next one that has it. Never one that has not.
follow({deck: 1, pitch: -12})
assert.equal(decks[1]["/SpeedRange"].string, "16%")
near(decks[1]["/Speed"].value, 0.5 - 12 / 32, 1e-9, "in the wider range")
const was = decks[1]["/Speed"].value
follow({deck: 1, pitch: 60})
assert.equal(decks[1]["/Speed"].value, was, "no range goes so far")
// The same again writes nothing.
let writes = 0, v = decks[1]["/Speed"].value
Object.defineProperty(decks[1]["/Speed"], "value", {get: () => v, set: x => { writes++; v = x }})
follow({deck: 1, pitch: -12}); follow({deck: 1, pitch: -12.0005})
assert.equal(writes, 0)
""")

    def test_the_deck_jumps_once_and_to_where_it_has_to_be_now(self):
        self.run_js(r"""
const set = decks[1]["/Track/SetSongPosition"], now = Date.now
let t = 1000000; Date.now = () => t
const order = {deck: 1, pitch: 5, jump: 1, positionMs: 60000, at: t - 40}
follow(order)
near(set.value * 200000, 60000 + 40 * 1.05, 0.01, "the answer took 40 ms")
set.value = 0.9
follow(order)
assert.equal(set.value, 0.9, "the same order is not obeyed twice")
follow({deck: 1, pitch: 5, jump: 2, positionMs: 199990, at: t - 40})
assert.equal(set.value, 0.9, "not beyond the end")
follow({deck: 1, pitch: 5, jump: 3, positionMs: -30, at: t})
assert.equal(set.value, 0.9, "nor before the start")
""")

    def test_the_live_deck_can_veto_a_delayed_seek(self):
        self.run_js(r"""
const original = "/media/Card/Deck track.mp3"
let tag = 10
const unwanted = []
for (const [key, value] of [
    ["/Track/LoopEnableState", {state: true}],
    ["/ExternalScratchWheelTouch", {state: true}],
    ["/PlatterUserAction", {state: true}],
    ["/SyncMode", {string: "TempoSync"}],
    ["/Track/TrackNetworkPath", {string: "/media/Card/Another song.mp3"}],
]) {
    decks = {1: deck({"/Track/TrackNetworkPath": {string: original}}), 2: deck()}
    const tracksAtPost = [{deck: 1, net: original}]
    const reply = JSON.stringify({follow: {deck: 1, pitch: 3, leads: "CDJ 1", jump: ++tag, positionMs: 60000, at: Date.now()}})
    const here = decks[1]["/Track/SetSongPosition"], previous = decks[1][key]
    decks[1][key] = value // changed after the report went out, before its response
    scApplyLiveStemsReply(reply, tracksAtPost)
    if (here.value !== 0) unwanted.push(key + ": stale jump was applied")
    if (key === "/SyncMode") near(decks[1]["/Speed"].value, 0.5 + 3 / 16, 1e-9, "the live tempo-only mode still takes the pitch")
    here.value = 0
    decks[1][key] = previous
    scApplyLiveStemsReply(reply, tracksAtPost)
    if (here.value !== 0) unwanted.push(key + ": skipped jump was replayed")
}
assert.deepEqual(unwanted, [])
const fresh = {deck: 1, pitch: 3, leads: "CDJ 1", jump: ++tag, positionMs: 60000, at: Date.now()}
scApplyLiveStemsReply(JSON.stringify({follow: fresh}), [{deck: 1, net: original}])
near(decks[1]["/Track/SetSongPosition"].value, 0.3, 0.002, "an unchanged deck still takes a fresh seek")
// A four-deck full post (and its heartbeats) put TrackUri before TrackNetworkPath.
const uri = "streaming://fixture?trackId=1"
decks[1]["/Track/TrackUri"] = {string: uri}
scApplyLiveStemsReply(JSON.stringify({follow: {...fresh, jump: ++tag, positionMs: 70000, at: Date.now()}}), [{deck: 1, net: uri}], true)
near(decks[1]["/Track/SetSongPosition"].value, 0.35, 0.002, "the matching streamed four-deck report still takes a seek")
""")

    def test_a_jump_of_the_dj_since_the_report_stays(self):
        # The answer to a report from before a hot cue took the deck back to where it had been.
        self.run_js(r"""
let now = 1000000; Date.now = () => now
const set = decks[1]["/Track/SetSongPosition"], at = decks[1]["/Track/TrackPosition"] = {unnormalized: 0}
const sent = [{deck: 1, net: "/media/Card/fixture.mp3", positionMs: 10000, at: now}]
const answer = n => scApplyLiveStemsReply(JSON.stringify({follow: {deck: 1, pitch: 3, leads: "CDJ 1", jump: n, positionMs: 10120, at: now}}), sent, false)
now += 100
at.unnormalized = (10000 + 103 + 80) * 44.1 // where it plays; the two lines Engine has may lie 80 ms apart
answer(1); near(set.value * 200000, 10120, 0.01, "nobody has moved it")
set.value = 0.45; at.unnormalized = 90000 * 44.1
answer(2); assert.equal(set.value, 0.45, "a hot cue at 90 s")
near(decks[1]["/Speed"].value, 0.5 + 3 / 16, 1e-9, "it keeps the tempo")
answer(2); assert.equal(set.value, 0.45, "and the order is not kept for later")
""")

    def test_the_last_word(self):
        # SYNC went off, or the CDJ is not MASTER any more, while the tempo was a little off to bring the beat back (seen: 140.51 beside 140).
        self.run_js(r"""
follow({deck: 1, pitch: 3.6}); assert.equal(scLinkFollowDeck, 1); assert.equal(scLinkLeads, "CDJ 1")
decks[1]["/SyncMode"].string = "Off"
scLinkFollow({deck: 1, pitch: 3.2}); near(decks[1]["/Speed"].value, 0.5 + 3.2 / 16, 1e-9, "the CDJ's tempo stays")
assert.equal(scLinkFollowDeck, 0, "the header says LEAD again")
// The DJ's fader, or the song's own tempo that was restored, was faster.
decks[1]["/SyncMode"].string = "BeatOrBarSync"; follow({deck: 1, pitch: 3.6}); decks[1]["/Speed"].value = 0.5
scLinkFollow({deck: 1, pitch: 3.2}); assert.equal(decks[1]["/Speed"].value, 0.5, "somebody else moved it")
""")

    def test_the_header_names_who_leads(self):
        old = bp.ROOT
        try:
            bp.ROOT = "Skins/Embedded/"
            edits = bp.edits(False)[bp.ROOT + "Views/MainView/Components/JP07SyncIndicator.qml"]
        finally:
            bp.ROOT = old
        self.assertTrue(any('text: syncIndicator.scLeads || "LEAD"' in new for _, new in edits))
        self.assertTrue(any("scLinkFollowDeck === deckIndex ? root.scLinkLeads" in new for _, new in edits))

    def test_a_second_deck_goes_along(self):
        # Seen in the real Engine: the leader is moved, the other deck leads, and the first one keeps the tempo alone.
        self.run_js(r"""
const jump = n => follow({deck: 1, pitch: 3, jump: n, positionMs: 60000, at: Date.now()})
jump(1); assert.deepEqual(presses, ["/Engine/Deck1/RequestMaster"])
decks[2]["/PlayState"].state = false; jump(2); assert.equal(presses.length, 1, "it stands")
decks[2]["/PlayState"].state = true; decks[2]["/SyncMode"].string = "Off"; jump(3); assert.equal(presses.length, 1, "its SYNC is off")
decks[2]["/SyncMode"].string = "TempoSync"; jump(4); assert.equal(presses.length, 1, "it has the tempo alone")
decks[2]["/SyncMode"].string = "BeatOrBarSync"; follow({deck: 1, pitch: 3}); assert.equal(presses.length, 1, "no jump")
""")

    def test_only_a_deck_that_leads_plays_and_has_sync_on(self):
        self.run_js(r"""
for (const [what, o, g] of [
	["SYNC off", {"/SyncMode": {string: "Off"}}],
	["another deck leads", {"/DeckIsMaster": {state: false}}],
	["paused", {"/PlayState": {state: false}}],
	["a song is being loaded", {"/Track/SongLoading": {state: true}}],
	["Glide to Original Tempo", {}, () => { scGlideOn = {1: {}} }],
	["a control record", {}, () => { scDvsOn = {1: true} }],
	["Sync Guard", {}, () => { scSyncGuardPct = 10 }],
]) {
	decks = {1: deck(o)}; scGlideOn = {}; scDvsOn = {}; scSyncGuardPct = 0; scLinkFollowDeck = 0
	if (g) g()
	follow({deck: 1, pitch: 12, jump: 9, positionMs: 60000, at: Date.now()})
	assert.equal(decks[1]["/Speed"].value, 0.5, what); assert.equal(decks[1]["/Track/SetSongPosition"].value, 0, what)
	assert.equal(scLinkFollowDeck, 0, what)
}
decks = {1: deck()}
for (const bad of [{deck: 0, pitch: 3}, {deck: 5, pitch: 3}, {deck: 1}, {deck: 1, pitch: null}]) follow(bad)
assert.equal(decks[1]["/Speed"].value, 0.5)
""")

    def test_both_reports_say_what_sync_does(self):
        self.assertEqual(bp.SERVICES_MAIN.count("o.syncTo = "), 2)


if __name__ == "__main__":
    unittest.main()
