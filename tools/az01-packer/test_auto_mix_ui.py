"""Auto Mix (#578): when, on which deck and with which song, and how it lets go. The page's own functions (tools/ui-mod/auto_mix.qml) run in node against a
simulated unit (auto_mix_sim.js). What Engine really does is proven in the real Engine (auto-mix-driver.py)."""
import importlib.util
import re
import shutil
import subprocess
import unittest
from pathlib import Path

HERE = Path(__file__).resolve().parent
PAGE = HERE.parent / "ui-mod/auto_mix.qml"
spec = importlib.util.spec_from_file_location("build_packs_578", HERE.parent / "ui-mod/build_packs.py")
bp = importlib.util.module_from_spec(spec)
spec.loader.exec_module(bp)


@unittest.skipUnless(shutil.which("node"), "node required")
class AutoMix(unittest.TestCase):
    def sim(self, script):
        script = 'const mixes = u => u.fades.filter(f => f[2] === "in" || f[2] === "out").length;\n' + script
        run = subprocess.run(["node", str(HERE / "auto_mix_sim.js"), str(PAGE)], input=script, capture_output=True, text=True, timeout=120)
        self.assertEqual(run.returncode, 0, run.stdout + run.stderr)

    LIST = "const list = [song(1, 120, 80000), song(2, 124, 75000), song(3, 118, 90000), song(4, 122, 70000), song(5, 126, 60000)];\n"

    def test_the_songs_of_a_list_one_after_the_other(self):
        self.sim(self.LIST + """
const u = make({list}); u.begin(1, 0)
u.until(s => s.starts.length === 4)
u.until(s => s.root.scAm.phase === "wait"); u.run(200)
assert.deepEqual(u.starts.map(s => s[2]), [2, 3, 4, 5], "the order of the list")
assert.ok(u.starts.every(s => s[3] === "mix"))
assert.ok(u.fades.every(f => !f[4]), "on the same beat")
assert.equal(u.most, 2)
assert.ok(!(u.longestQuiet > 0), "a hole of " + u.longestQuiet)
assert.ok(u.over < 4 * 8600, "two songs over each other for " + u.over) // 4 bars at 118 BPM are 8.1 s
for (const [at, , , kind] of u.starts) assert.ok(u.fades.some(f => f[2] === "silent" && f[0] < at - 50), "silent before it starts")
for (const p of u.pairs) assert.ok(Math.abs(p[1] - Math.round(p[1])) < 0.12, "beats " + p[1]) // the unit's own SYNC does the rest
assert.ok(u.deck.every(d => !d || d.gain === 1), "every deck is back at its full level")
""")

    def test_the_last_song_ends_as_with_continue(self):
        # one song left that is on no deck: none. Engine finds nothing, and nothing is started or stopped by us.
        self.sim("""
const list = [song(1, 120, 60000), song(2, 120, 60000)]
const u = make({list}); u.begin(1, 0)
u.until(s => s.starts.length === 1)
u.run(120000)
assert.deepEqual(u.starts.map(s => s[2]), [2])
assert.equal(u.said("end").length, 1, "the second song plays to its end by itself")
assert.deepEqual(u.said("stop"), ["stop 1"])
""")

    def test_off_asks_nothing(self):
        self.sim(self.LIST + """
const u = make({list}); u.root.scAutoMixOn = false; u.frozen = true; u.begin(1, 0)
u.root.scAmSwitched()
u.run(100000)
assert.deepEqual([u.log.filter(l => !l[1].startsWith("end")).length, u.fades.length, u.requests.length], [0, 0, 0])
assert.deepEqual(u.starts.map(s => [s[1], s[2], s[3]]), [[1, 2, "continue"]], "Continue as it is")
""")

    def test_every_touch_lets_go_and_stops_nothing(self):
        self.sim(self.LIST + """
const touches = {
  "volume of the old deck": u => u.touchMixer(1, "Volume/Level", 0.2),
  "volume of the new deck": u => u.touchMixer(2, "Volume/Level", 0.9),
  "EQ": u => u.touchMixer(2, "Equalizer/EqLow", 0.1),
  "filter": u => u.touchMixer(1, "SweepFx/Value", 0.7),
  "EQ of a unit whose knobs are the channel strip's": u => u.touchMixer(1, "ChannelStrip/Level2", 0.1),
  "crossfader": u => u.touchMixer(0, "x", 0.1),
  "jog wheel": u => { u.deck[2].touch = true },
  "pitch fader": u => { u.deck[1].hand = 0.62 },
  "Key Lock": u => { u.deck[2].key = true },
  "loop": u => { u.deck[1].loop = true },
  "a Stems pad": u => { u.deck[1].stems = false },
  "a hot cue": u => { u.deck[1].pos -= 20000 },
  "a jump on the new deck": u => { u.deck[2].pos += 5000 },
  "a nudge": u => { u.deck[2].nudge = true },
  "SYNC off": u => { u.deck[2].sync = "Off" },
}
for (const name in touches) {
  const u = make({list}); u.begin(1, 0)
  u.until(s => s.root.scAm.phase === "mix"); u.run(4000)
  assert.equal(u.root.scAm.phase, "mix", name)
  touches[name](u); const at = u.now, stops = u.said("stop").length
  u.until(s => s.root.scAm.phase === "wait", 400)
  u.run(120)
  assert.ok(u.now - at < 500, name)
  assert.deepEqual([u.deck[1].gain, u.deck[2].gain], [1, 1], name + ": both at their full level")
  assert.deepEqual([u.deck[1].plays, u.deck[2].plays], [true, true], name + ": both play on")
  assert.equal(u.said("stop").length, stops, name)
}
// SYNC in a plain fade, on either deck: it is not ours, so it is the DJ's
for (const d of [1, 2]) {
  const u = make({list}); u.root.scAutoMixSync = false; u.begin(1, 0)
  u.until(s => s.root.scAm.phase === "mix"); u.run(3000); assert.equal(u.root.scAm.inTime, false)
  u.deck[d].sync = "BeatOrBarSync"; u.run(200)
  assert.equal(u.root.scAm.phase, "wait", "SYNC on deck " + d); assert.deepEqual([u.deck[1].gain, u.deck[2].gain], [1, 1])
}
// PLAY and CUE: the DJ stops one, the other one is there at once
for (const d of [1, 2]) {
  const u = make({list}); u.begin(1, 0)
  u.until(s => s.root.scAm.phase === "mix"); u.run(4000)
  u.deck[d].plays = false
  u.run(300)
  assert.equal(u.root.scAm.phase, "wait"); assert.equal(u.deck[3 - d].gain, 1); assert.ok(u.deck[3 - d].plays)
}
// LOAD: another song on one of the two
{
  const u = make({list, others: [song(77, 100, 90000)]}); u.begin(1, 0)
  u.until(s => s.root.scAm.phase === "mix"); u.run(3000)
  u.deck[2].song = song(77, 100, 90000); u.run(300)
  assert.equal(u.root.scAm.phase, "wait"); assert.equal(u.deck[1].gain, 1)
}
""")

    def test_a_deck_comes_back_when_the_service_was_away_at_that_moment(self):
        self.sim(self.LIST + """
// stream-sync starts anew just when something ends: what was asked of it is lost, and the hook would go on with what it was told last
{ // a hand in the middle of a mix: the old song would go on being faded out
  const u = make({list}); u.begin(1, 0); u.until(s => s.root.scAm.phase === "mix"); u.run(4000)
  u.away = true; u.touchMixer(2, "Equalizer/EqLow", 0.1); u.run(2500); u.away = false; u.run(700)
  assert.equal(u.root.scAm.phase, "wait"); assert.deepEqual([u.deck[1].gain, u.deck[2].gain], [1, 1], "a hand")
}
{ // switched off in the middle of it
  const u = make({list}); u.begin(1, 0); u.until(s => s.root.scAm.phase === "mix"); u.run(4000)
  u.away = true; u.root.scAutoMixOn = false; u.root.scAmSwitched(); u.run(2500); u.away = false; u.run(700)
  assert.deepEqual([u.deck[1].gain, u.deck[2].gain], [1, 1], "switched off"); const asked = u.requests.length
  u.run(20000); assert.equal(u.requests.length, asked, "and then nothing is asked any more")
}
{ // the free deck, silent while its song is loaded: the DJ takes it for another one
  const u = make({list, others: [song(77, 120, 200000)]}); u.begin(1, 0); u.until(s => s.root.scAm.phase === "load" && s.root.scAm.pressed)
  u.away = true; u.until(s => s.root.scAm.phase === "ready"); assert.equal(u.deck[2].gain, 0); u.run(1500); u.away = false; u.run(700)
  assert.equal(u.deck[2].gain, 1, "as soon as the service is there again")
}
{ // it never comes back: nobody asks for the silence any more, so it ends
  const u = make({list, loadMs: 9000}); u.begin(1, 0); u.until(s => s.root.scAm.phase === "load" && s.root.scAm.pressed); u.run(3000)
  u.away = true; const at = u.now; u.until(s => s.deck[2].gain === 1); assert.ok(u.now - at <= 12500, "silent for " + (u.now - at))
}
{ // a song that takes long to come: silent all the while, as before
  const u = make({list, loadMs: 30000}); u.begin(1, 0); u.until(s => s.root.scAm.phase === "load" && s.root.scAm.pressed); u.run(100)
  let least = 0; u.run(28000, s => { least = Math.max(least, s.deck[2].gain) }); assert.equal(least, 0)
  u.until(s => s.starts.length === 1); assert.equal(u.starts[0][3], "mix")
}
""")

    def test_the_units_own_sync_mode_is_there_again_when_it_is_switched_off(self):
        # Engine writes its settings down at the end, and only then: "Beat" would have stayed the unit's Sync Mode.
        at_the_end = re.search(r"Connections \{ target: root; function onIsQuittingChanged\(\) \{ (.*) \} \}", PAGE.read_text())
        self.sim(self.LIST + "const end = root => new Function('root', `with (root) { %s }`)(root)\n" % at_the_end.group(1) + """
for (const phase of ["ready", "armed", "mix"]) {
  const u = make({list, syncMode: 2}); assert.equal(u.syncMode.string, "Tempo"); u.begin(1, 0)
  u.until(s => s.root.scAm.phase === phase && (phase !== "ready" || s.root.scAm.soon) && (phase !== "armed" || s.root.scAm.set)); if (phase === "mix") u.run(3000)
  assert.equal(u.syncMode.string, phase === "ready" ? "Tempo" : "Beat", phase); const gains = [u.deck[1].gain, u.deck[2].gain]
  u.root.isQuitting = true; end(u.root); u.run(40); assert.equal(u.syncMode.string, "Tempo", phase); u.run(2500)
  assert.equal(u.syncMode.string, "Tempo", phase + ": and nothing puts it on Beat again")
  if (phase === "mix") assert.ok(u.deck[1].gain < gains[0], "no jump to the full level just before the end")
}
""")

    def test_after_a_hand_the_old_song_ends_and_continue_does_not_start_a_third(self):
        self.sim(self.LIST + """
const u = make({list}); u.begin(1, 0)
u.until(s => s.root.scAm.phase === "mix"); u.run(3000)
u.touchMixer(1, "Volume/Level", 0.1); u.run(12000)
assert.equal(u.deck[1].plays, false); assert.equal(u.said("end").length, 0, "stopped a moment before its end")
assert.ok(u.deck[2].plays); assert.equal(u.most, 2)
// and the next song comes by itself again, on the deck that is free
u.until(s => s.starts.length === 2)
assert.deepEqual(u.starts.map(s => [s[2], s[3]]), [[2, "mix"], [3, "mix"]])
""")

    def test_a_song_of_the_djs_own_stays(self):
        self.sim(self.LIST + """
// two decks: the other one holds a song that was loaded by hand and never played, even the next one of the list
for (const mine of [song(50, 120, 90000), list[1]]) {
  const u = make({decks: 2, list, others: [song(50, 120, 90000)]}); u.begin(1, 0); u.run(1000)
  u.deck[2].song = mine
  u.run(100000)
  assert.equal(u.deck[2].song, mine); assert.equal(u.deck[2].plays, false)
  assert.equal(u.starts[0][3], "continue"); assert.equal(u.starts[0][1], 1)
  assert.equal(mixes(u), 0)
}
// four decks: the next free one is taken
const u = make({list}); u.begin(1, 0); u.run(1000); u.deck[2].song = song(50, 120, 90000)
u.until(s => s.starts.length === 1)
assert.deepEqual(u.starts[0].slice(1), [4, 2, "mix"]); assert.equal(u.deck[2].song.id, 50)
// one that has been played is free: not in the first seconds after the DJ has touched it
const v = make({decks: 2, list, others: [song(50, 120, 200000)]}); v.begin(1, 0)
v.deck[2].song = song(50, 120, 200000); v.deck[2].plays = true; v.run(22000); v.deck[2].plays = false
v.until(s => s.starts.length === 2) // the first one is that song itself
assert.deepEqual(v.starts[1].slice(1), [2, 2, "mix"])
""")

    def test_a_channel_that_is_shut_is_no_free_deck(self):
        self.sim(self.LIST + """
// the fader of the other deck is down: the music would stop with the transition. Continue does it, on the same deck
let u = make({decks: 2, list}); u.touchMixer(2, "Volume/Level", 0.02); u.begin(1, 0); u.until(s => s.starts.length === 1)
assert.deepEqual(u.starts[0].slice(1), [1, 2, "continue"]); assert.equal(mixes(u), 0)
// four decks: the next one whose fader is up
u = make({list}); u.touchMixer(2, "Volume/Level", 0); u.begin(1, 0); u.until(s => s.starts.length === 1)
assert.deepEqual(u.starts[0].slice(1), [4, 2, "mix"])
// the crossfader stands all the way on the other side of it; in the middle, or with the channel on neither side, it is fine
for (const [side, x, kind] of [["SendRight", 0.02, "continue"], ["SendRight", 0.5, "mix"], ["SendLeft", 0.98, "continue"], ["SendLeft", 0.02, "mix"], ["none", 0.02, "mix"]]) {
  u = make({decks: 2, list}); u.touchMixer(0, "x", x); u.mixer["2Crossfader/" + side] = true; u.begin(1, 0); u.until(s => s.starts.length === 1)
  assert.equal(u.starts[0][3], kind, side + " " + x)
}
// a unit that can turn its faders round (SYSTEM ONE): down is loud there
for (const [level, kind] of [[1, "continue"], [0, "mix"]]) {
  u = make({decks: 2, list}); u.touchMixer(2, "Volume/Level", level); u.mixer["2Volume/Reverse"] = true; u.begin(1, 0); u.until(s => s.starts.length === 1); assert.equal(u.starts[0][3], kind, "turned round, " + level)
}
// it is pulled down when the song is on the deck already: that song is taken off again, and Continue plays it and not the one after it
u = make({decks: 2, list}); u.begin(1, 0); u.until(s => s.root.scAm.phase === "ready"); u.run(3000); u.touchMixer(2, "Volume/Level", 0)
u.until(s => s.starts.length === 1); assert.deepEqual(u.starts[0].slice(1), [1, 2, "continue"]); assert.equal(mixes(u), 0)
// a player does not know the faders of the mixer it stands beside
u = make({player: true, list}); u.touchMixer(2, "Volume/Level", 0); u.begin(1, 0); u.until(s => s.starts.length === 1); assert.equal(u.starts[0][3], "mix")
""")

    def test_a_dj_who_scrolls_is_not_pulled_away(self):
        self.sim(self.LIST + """
// NextTrack moves the browser's row. Between 45 and 25 s before the transition the DJ goes through the list: the song is loaded when the row rests
const long = [song(1, 120, 120000), ...list.slice(1)], left = u => 110200 - u.deck[1].pos
let u = make({list: long}); u.browse = true; u.begin(1, 0); let turned = 0, pressed = 0
u.until(s => { if (left(s) < 45000 && left(s) > 25000 && s.now - turned >= 500) { turned = s.now; s.row = (s.row + 1) % 5 }
  if (!pressed && s.said("press Track/NextTrack").length) pressed = left(s); return s.starts.length === 1 })
assert.ok(pressed < 21000 && pressed > 17000, "pressed " + pressed + " ms before"); assert.equal(u.starts[0][3], "mix")
// they never stop: there is a next song all the same
u = make({list: long}); u.browse = true; u.begin(1, 0); turned = pressed = 0
u.until(s => { if (s.now - turned >= 500) { turned = s.now; s.row = (s.row + 1) % 5 }
  if (!pressed && s.said("press Track/NextTrack").length) pressed = left(s); return s.starts.length === 1 })
assert.ok(pressed > 14000 && pressed < 16000, "pressed " + pressed); assert.equal(u.starts[0][3], "mix")
// the browser is shut: at once
u = make({list: long}); u.begin(1, 0); u.until(s => s.said("press Track/NextTrack").length); assert.ok(left(u) > 39000)
""")

    def test_the_song_that_was_taken_off_that_deck_is_the_next_one(self):
        self.sim(self.LIST + """
// deck 2 was emptied, and Engine still has the path of its last song: the next one, which is that same song, has come all the same
const u = make({decks: 2, list}); u.begin(1, 0); u.deck[2].song = list[1]; u.run(1000); u.deck[2].song = null
u.until(s => s.starts.length === 1)
assert.deepEqual(u.starts[0].slice(1), [2, 2, "mix"])
""")

    def test_a_deck_that_was_emptied_while_it_played(self):
        self.sim(self.LIST + """
// Engine keeps PLAY lit there and starts the next song that comes by itself, also when PLAY was switched off on the empty deck. It is not heard, and it waits
for (const off of [false, true]) {
  const u = make({decks: 2, list}); u.begin(1, 0); u.deck[2].song = song(50, 120, 90000); u.deck[2].plays = u.deck[2].was = true; u.run(100)
  u.root.scPress("/Engine/Deck2/Unload"); u.run(100); if (off) u.deck[2].plays = false
  u.until(s => s.root.scAm.phase === "ready"); u.run(300)
  assert.equal(u.starts[0][3], "by itself"); assert.ok(!u.blip, "heard for " + u.blip + " ms"); assert.equal(u.deck[2].plays, false); assert.equal(u.deck[2].gain, 1)
  u.until(s => s.starts.length === 2); assert.deepEqual(u.starts[1].slice(1), [2, 2, "mix"]); assert.ok(u.deck[2].pos < 1000, "from its first bar")
}
// one that comes only after we have given up is stopped as well, and does not play over Continue's song
const u = make({decks: 2, list: [list[0], song(2, 124, 75000, {loadMs: 60000}), list[2]]}); u.begin(1, 0); u.deck[2].song = song(50, 120, 90000); u.deck[2].plays = u.deck[2].was = true; u.run(100)
u.root.scPress("/Engine/Deck2/Unload"); u.until(s => s.starts.length === 2); u.run(600)
assert.deepEqual(u.starts.map(s => s[3]), ["continue", "by itself"]); assert.equal(u.deck[2].plays, false); assert.ok(!(u.blip > 300), "heard for " + u.blip)
""")

    def test_a_song_that_is_analysed_while_it_plays(self):
        self.sim("""
// played for the first time: its bars and the end of its sound are known 15 s after it began, or only when the next song is on its deck already
for (const at of [15000, 45000]) {
  const list = [song(1, 120, 80000, {end: 70000, knownAt: 1e6 + at}), song(2, 124, 75000), song(3, 118, 90000)]
  const u = make({list}); u.begin(1, 0); u.until(s => s.starts.length === 1)
  assert.equal(u.root.scAm.inTime, true, at + ""); assert.ok(u.deck[1].pos < 63000, "with the end of the sound, not of the file: " + u.deck[1].pos)
}
// never known: it is asked for now and then, not all the time
const list = [song(1, 120, 80000, {unknown: true}), song(2, 124, 75000)], u = make({list}); u.begin(1, 0); u.until(s => s.starts.length === 1)
assert.equal(u.root.scAm.inTime, false); const n = u.requests.filter(r => r[1] === "song").length; assert.ok(n > 3 && n < 14, n + " requests")
""")

    def test_our_own_stop_is_no_hand(self):
        self.sim(self.LIST + """
// two decks: the one whose song has just gone out is free at once, also with its pitch put back. The DJ skips to near the end of the new song right away
const u = make({decks: 2, list}); u.begin(1, 0); u.until(s => s.starts.length === 1); u.until(s => s.root.scAm.phase === "wait"); u.run(1000)
u.deck[2].pos = 74000 - 8000 - 7000; const n = u.said("press Track/NextTrack").length; u.run(1500)
assert.equal(u.said("press Track/NextTrack").length, n + 1); u.until(s => s.starts.length === 2); assert.equal(u.starts[1][3], "mix")
// a hand on that deck a moment later still counts
const v = make({decks: 2, list}); v.begin(1, 0); v.until(s => s.starts.length === 1); v.until(s => s.root.scAm.phase === "wait"); v.run(2500); v.deck[1].pos = 5000
v.deck[2].pos = 40000; const m = v.said("press Track/NextTrack").length; v.run(6000); assert.equal(v.said("press Track/NextTrack").length, m); v.run(3000); assert.equal(v.said("press Track/NextTrack").length, m + 1)
""")

    def test_a_song_that_is_loaded_again_by_hand_stays(self):
        self.sim(self.LIST + """
// deck 2 has played it to the end; the DJ takes it from the list once more, to play it again: it is theirs now
const again = song(50, 120, 200000), u = make({decks: 2, list, others: [again]}); u.begin(1, 0); u.deck[1].pos = 1000
u.deck[2].song = again; u.deck[2].plays = true; u.run(22000); u.deck[2].plays = false; u.run(300); u.deck[2].song = null; u.run(300); u.deck[2].song = again
u.until(s => s.starts.length === 2); assert.deepEqual(u.starts[1].slice(1), [1, 2, "continue"]); assert.equal(u.deck[2].song, again)
""")

    def test_from_auto_mix_to_continue_no_song_is_left_out(self):
        self.sim(self.LIST + """
for (const phase of ["ready", "armed"]) {
  const u = make({list}); u.begin(1, 0); u.until(s => s.root.scAm.phase === phase); u.run(300)
  u.root.scAutoMixOn = false; u.root.scAmSwitched(); u.frozen = true; u.run(100)
  assert.equal(u.deck[2].song, null, phase + ": taken off again"); assert.equal(u.deck[2].sync, "Off")
  u.until(s => s.starts.length === 1); assert.deepEqual(u.starts[0].slice(1), [1, 2, "continue"], phase); assert.equal(u.deck[2].gain, 1)
}
""")

    def test_a_copy_a_record_and_a_cd_player_are_not_free(self):
        self.sim(self.LIST + """
let u = make({decks: 4, list, copies: [2]}); u.begin(1, 0); u.root.scDvsOn = [false, false, false, false, true]; u.until(s => s.starts.length === 1)
assert.equal(u.starts[0][1], 3)
u = make({decks: 2, list}); u.deck[2].line = true; u.begin(1, 0); u.until(s => s.starts.length === 1)
assert.deepEqual(u.starts[0].slice(1), [1, 2, "continue"]); assert.equal(mixes(u), 0)
u = make({player: true, list}); u.begin(2, 0); u.until(s => s.starts.length === 1) // a player has its two layers
assert.deepEqual(u.starts[0].slice(1), [1, 2, "mix"])
""")

    def test_dvs_that_comes_on_takes_the_deck_away_at_once(self):
        """#333: a deck that a control record steers is nobody else's, whichever input it comes on: Deck 1 on AUX, Deck 2 on the microphone inputs. Also when DVS
        is switched on after this has chosen the deck, in every phase, and while the tempo of a deck goes back."""
        self.sim(self.LIST + """
for (const steered of [1, 2]) for (const [from, to] of [[1, 2], [2, 1]]) for (const phase of ["load", "ready", "armed", "mix"]) {
  const what = "Deck " + steered + ", a transition from " + from + " to " + to + ", " + phase
  const u = make({decks: 2, list}); u.begin(from, 0); u.until(s => s.root.scAm.phase === phase && (phase !== "mix" || s.now - s.root.scAm.at > 1500)); if (phase === "ready") u.run(300)
  const D = u.deck, n = {log: u.log.length, speeds: (u.speeds || []).length, fades: u.fades.length}
  u.root.scDvsOn = [false, steered === 1, steered === 2, false, false]
  u.cont = false; u.run(120000)
  const did = u.log.slice(n.log).map(e => e[1]).filter(e => !e.startsWith("end") && e.endsWith(" " + steered)), rest = did.filter(e => e !== "press UnSync " + steered)
  assert.deepEqual(rest, [], what); assert.ok(did.length < 2, what)
  assert.deepEqual((u.speeds || []).slice(n.speeds).filter(w => w[1] === steered), [], what + ": its tempo")
  assert.deepEqual(u.fades.slice(n.fades).filter(f => f[2] !== "free"), [], what + ": the sound")
  assert.ok(D[1].gain === 1 && D[2].gain === 1, what + ": both at full level"); assert.equal(u.root.scAm.phase, "wait", what); assert.equal(u.root.scAmSyncWas, -1, what)
}
for (const steered of [1, 2]) { // the glide after a transition in time
  const u = make({decks: 2, list}); u.begin(3 - steered, 0); u.until(s => s.root.scAm.glide && s.root.scAm.glide.from >= 0 && s.now - s.root.scAm.glide.at > 3000)
  const at = u.deck[steered].speed; assert.notEqual(at, 0.5)
  u.root.scDvsOn = [false, steered === 1, steered === 2, false, false]; u.run(300); const n = u.speeds.length; u.run(20000)
  assert.equal(u.speeds.length, n, "Deck " + steered + ": its tempo is left alone"); assert.equal(u.root.scAm.glide, null)
}
""")

    def test_without_an_answer_of_the_hook_nothing_starts(self):
        self.sim(self.LIST + """
let u = make({list, hook: false}); u.begin(1, 0); u.until(s => s.starts.length === 1)
assert.deepEqual(u.starts[0].slice(1), [1, 2, "continue"], "Continue goes on, with the song it would have taken")
assert.equal(u.said("play").length, 0)
u = make({list, hookDies: 3}); u.begin(1, 0) // it answers until the new song is set up and then no more: the old song plays on
u.until(s => s.root.scAm.phase === "mix"); u.run(400)
assert.equal(u.root.scAm.phase, "wait"); assert.ok(u.deck[1].plays)
""")

    def test_a_song_that_does_not_come(self):
        self.sim("""
const list = [song(1, 120, 80000), song(2, 124, 75000, {loadMs: 300000}), song(3, 118, 90000)]
const u = make({decks: 2, list}); u.begin(1, 0)
u.until(s => s.said("end").length === 1)
assert.equal(mixes(u), 0); assert.ok(!(u.longestQuiet > 0))
u.until(s => s.starts.length === 1, 5000)
assert.equal(u.starts[0][3], "continue")
// it comes long after we have given up: it is ours, and the next time it is taken instead of a new one
const late = make({decks: 2, list: [song(1, 120, 80000), song(2, 124, 75000, {loadMs: 60000}), song(3, 118, 90000)]}); late.begin(1, 0)
late.until(s => s.starts.length === 2)
assert.deepEqual(late.starts.map(s => [s[2], s[3]]), [[3, "continue"], [2, "mix"]])
""")

    def test_wild_grid_and_a_tempo_out_of_reach_are_plain_fades(self):
        self.sim("""
for (const [b, sync] of [[song(2, 124, 75000, {wild: true}), true], [song(2, 150, 75000), true], [song(2, 124, 75000), false], [song(2, 124, 75000, {unknown: true}), true]]) {
  const u = make({list: [song(1, 120, 80000), b, song(3, 118, 90000)]}); u.root.scAutoMixSync = sync; u.begin(1, 0)
  u.until(s => s.starts.length === 1); assert.equal(u.starts[0][3], "mix"); assert.equal(u.root.scAm.inTime, false)
  u.until(s => s.root.scAm.phase === "wait")
  assert.equal(u.said("press Sync").length, 0); assert.equal(u.deck[u.starts[0][1]].speed, 0.5, "its own tempo")
  assert.equal(u.root.scAm.glide, null)
  for (const f of u.fades.filter(f => f[2] === "in" || f[2] === "out")) assert.ok(f[4], "songs beside each other need the curve of equal power")
}
""")

    def test_the_units_sync_mode(self):
        self.sim(self.LIST + """
// Tempo matches the speed only. The setting stands on Beat while the transition runs, because every change of it switches SYNC off everywhere, and is Tempo again after it
let u = make({list, syncMode: 2}); u.begin(1, 0)
u.until(s => s.starts.length === 1); const d = u.starts[0][1]
assert.equal(u.root.scAm.inTime, true); assert.equal(u.deck[d].sync, "BeatOrBarSync")
u.run(3000); assert.equal(u.root.scAm.phase, "mix"); assert.equal(u.deck[d].sync, "BeatOrBarSync"); assert.equal(u.syncMode.string, "Beat")
u.until(s => s.root.scAm.phase === "wait"); u.run(100)
assert.equal(u.syncMode.string, "Tempo"); assert.equal(u.deck[d].sync, "Off"); assert.ok(u.deck[d].plays); assert.equal(u.root.scAmKeepSpeed, d, "Restore BPM on Sync Off must not jump there")
// the DJ takes over: the same at once, and the tempo stays
u = make({list, syncMode: 2}); u.begin(1, 0); u.until(s => s.root.scAm.phase === "mix"); u.run(3000); const e = u.starts[0][1], speed = u.deck[e].speed
u.touchMixer(1, "Volume/Level", 0.1); u.run(200)
assert.equal(u.syncMode.string, "Tempo"); assert.equal(u.deck[e].speed, speed); assert.equal(u.root.scAmKeepSpeed, e)
for (const mode of [0, 1]) { // Bar and Beat stay as they are
  u = make({list, syncMode: mode}); u.begin(1, 0)
  u.until(s => { assert.equal(s.syncMode.index, mode); return s.root.scAm.phase === "close" }); assert.equal(u.root.scAm.inTime, true)
}
// a SYNC that is not taken: a plain fade, and the setting is what it was
u = make({list, syncMode: 2, syncDead: true}); u.begin(1, 0); u.until(s => s.starts.length === 1)
assert.equal(u.root.scAm.inTime, false); assert.equal(u.syncMode.index, 2); u.run(5000); assert.equal(u.root.scAm.phase, "mix")
// the DJ stops the song in that very moment
u = make({list, syncMode: 2, syncDead: true}); u.begin(1, 0); u.until(s => s.syncMode.index === 1); u.deck[1].plays = false; u.run(200)
assert.equal(u.syncMode.index, 2); assert.equal(u.root.scAm.phase, "wait")
// the old song follows another player: it would lose that. A plain fade
u = make({player: true, list, led: true, syncMode: 2}); u.begin(1, 0); u.deck[1].sync = "TempoSync"
u.until(s => { assert.equal(s.syncMode.index, 2); return s.starts.length === 1 }); assert.equal(u.root.scAm.inTime, false); assert.equal(u.deck[1].sync, "TempoSync")
""")

    def test_back_to_its_own_tempo_without_a_jump(self):
        self.sim("""
const list = [song(1, 120, 80000), song(2, 126, 200000), song(3, 118, 90000)]
const u = make({list}); u.begin(1, 0)
u.until(s => s.root.scAm.glide)
const d = u.starts[0][1]
assert.ok(Math.abs(u.bpm(d) - 120) < 0.01)
u.speeds = []; u.until(s => !s.root.scAm.glide)
assert.equal(u.deck[d].speed, 0.5); assert.equal(u.deck[d].sync, "Off")
const s = u.speeds; assert.ok(s.length > 300)
for (let i = 1; i < s.length; i++) assert.ok(Math.abs(s[i][2] - s[i - 1][2]) * 16 < 0.05, "a step of " + Math.abs(s[i][2] - s[i - 1][2]) * 16 + " %")
assert.ok(s[s.length - 1][0] - s[0][0] > 31000 && s[s.length - 1][0] - s[0][0] < 33000, "16 bars at 120")
// a hand on the pitch fader takes the tempo
for (const bars of [4, 8, 16]) for (const own of [126, 113]) { // the DJ's choice, for two songs that are far apart: so many bars of the song that is heard
  const y = make({list: [song(1, 120, 80000), song(2, own, 200000), song(3, 118, 90000)]}); y.root.scAutoMixReturnBars = bars; y.begin(1, 0)
  y.until(x => x.root.scAm.glide && x.root.scAm.glide.from >= 0); y.speeds = []
  const at = y.starts[0][1]; let beats = 0, was = y.now, tempo = y.bpm(at)
  y.until(x => { beats += (x.now - was) * (tempo + x.bpm(at)) / 2 / 60000; was = x.now; tempo = x.bpm(at); return !x.root.scAm.glide })
  assert.ok(Math.abs(beats / 4 - bars) < bars * 0.01 + 0.06, bars + " bars back to " + own + " were " + beats / 4); assert.equal(y.deck[at].speed, 0.5)
}
const v = make({list}); v.begin(1, 0); v.until(x => x.root.scAm.glide); v.run(6000)
const e = v.starts[0][1]; v.deck[e].speed = v.deck[e].hand = 0.7; v.run(3000)
assert.equal(v.deck[e].speed, 0.7); assert.equal(v.root.scAm.glide, null)
// not wanted: the tempo of the transition stays
const w = make({list}); w.root.scAutoMixReturn = false; w.begin(1, 0); w.until(x => x.starts.length === 1); w.run(40000)
assert.ok(Math.abs(w.bpm(w.starts[0][1]) - 120) < 0.01)
""")

    def test_a_deck_gets_its_own_pitch_back_when_its_song_is_over(self):
        self.sim("""
// 126 came in at 120 and stays there. 150 is out of reach, and 127 comes next on the deck of the 126: at its own tempo, not 5 % slower
const list = [song(1, 120, 80000), song(2, 126, 80000), song(3, 150, 80000), song(4, 127, 80000)]
let u = make({decks: 2, list}); u.root.scAutoMixReturn = false; u.begin(1, 0)
u.until(s => s.starts.length === 1); u.run(20000); assert.ok(Math.abs(u.bpm(2) - 120) < 0.01)
u.until(s => s.starts.length === 3); assert.deepEqual(u.starts[2].slice(1), [2, 4, "mix"]); assert.equal(u.deck[2].speed, 0.5); assert.equal(u.bpm(2), 127)
// a transition that is called off when SYNC has set the tempo already: the next one finds the deck's own pitch
u = make({decks: 2, list}); u.root.scAutoMixReturn = false; u.begin(1, 0); u.until(s => s.root.scAm.phase === "armed" && s.deck[2].sync !== "Off"); u.run(100)
u.deck[2].speed = 0.2; u.deck[1].pos -= 30000; u.until(s => s.root.scAm.phase === "wait"); u.root.scAutoMixSync = false
u.until(s => s.starts.length === 1); assert.equal(u.deck[2].speed, 0.5)
// the DJ's own pitch, 1 % up, is what comes back
u = make({decks: 2, list}); u.root.scAutoMixReturn = false; u.deck[2].speed = u.deck[2].hand = 0.5625; u.begin(1, 0)
u.until(s => s.starts.length === 3); assert.equal(u.deck[2].speed, 0.5625)
// a hand on the pitch fader after the transition: that is the deck's pitch now
u = make({decks: 2, list}); u.root.scAutoMixReturn = false; u.begin(1, 0); u.until(s => s.starts.length === 1); u.run(20000); u.deck[2].speed = u.deck[2].hand = 0.45
u.until(s => s.starts.length === 3); assert.equal(u.deck[2].speed, 0.45)
""")

    def test_switched_on_late_and_off_in_the_middle(self):
        self.sim(self.LIST + """
let u = make({list}); u.begin(1, 0); u.deck[1].pos = 65000 // 15 s are left, the place for four bars is 8 s away
u.until(s => s.starts.length === 1); assert.equal(u.starts[0][3], "mix")
u = make({list}); u.begin(1, 0); u.deck[1].pos = 72500 // behind it: a short plain fade
u.until(s => s.starts.length === 1, 60000); assert.equal(u.starts[0][3], "continue")
u = make({list}); u.begin(1, 0); u.until(s => s.root.scAm.phase === "mix"); u.run(3000)
u.root.scAutoMixOn = false; u.root.scAmSwitched(); u.run(200)
assert.deepEqual([u.deck[1].gain, u.deck[2].gain, u.deck[1].plays, u.deck[2].plays], [1, 1, true, true])
""")

    def test_master_is_not_taken_from_a_linked_player(self):
        self.sim(self.LIST + """
let u = make({player: true, list, led: true}); u.begin(1, 0); u.until(s => s.starts.length === 1)
assert.equal(u.root.scAm.inTime, false); assert.equal(u.said("press RequestMaster").length, 0); assert.equal(u.said("press Sync").length, 0)
u = make({player: true, list, led: true}); u.begin(1, 0); u.deck[1].sync = "BeatOrBarSync"; u.until(s => s.starts.length === 1) // it follows the leader: so can the next one
assert.equal(u.root.scAm.inTime, true); assert.equal(u.said("press RequestMaster").length, 0)
u = make({player: true, role: "34", list, copies: [1, 2]}); u.begin(3, 0); u.until(s => s.starts.length === 1) // four decks on the screen, 3 and 4 are its own
assert.deepEqual(u.starts[0].slice(1), [4, 2, "mix"])
""")

    def test_going_back_gives_time_again(self):
        self.sim(self.LIST + """
const u = make({decks: 2, list}); u.begin(1, 0); u.deck[1].pos = 76500; u.run(1000)
assert.ok(u.root.scAm.none); u.deck[1].pos = 20000
u.until(s => s.starts.length === 1); assert.equal(u.starts[0][3], "mix")
""")

    def test_a_frozen_screen_leaves_no_deck_silent(self):
        self.sim(self.LIST + """
const u = make({list}); u.begin(1, 0); u.until(s => s.root.scAm.phase === "mix"); u.frozen = true
u.run(40000)
assert.ok(u.deck.every(d => !d || d.gain === 1))
""")

    def test_a_screen_that_stands_still_for_a_moment_is_no_hand(self):
        self.sim(self.LIST + """
// a busy unit: no look for a second, and the first one after it sees old places, a deck that has not started yet, no answer of the hook
for (const ms of [600, 1200, 2500]) for (const when of [0, 40, 3000]) {
  const u = make({list}); u.begin(1, 0); u.until(s => s.root.scAm.phase === "mix"); u.run(when); u.stall(ms)
  u.run(300); assert.equal(u.root.scAm.phase, "mix", ms + " ms, " + when + " ms after its beginning: " + u.root.scAm.why)
  u.until(s => s.root.scAm.phase === "wait"); u.run(200)
  assert.equal(u.root.scAm.why, ""); assert.deepEqual(u.said("stop"), ["stop 1"]); assert.equal(u.deck[2].gain, 1)
}
// it stands still when the new song should start: that one comes in the same number of beats later, on the bar
const v = make({list}); v.begin(1, 0); v.until(s => s.root.scAm.phase === "armed" && s.deck[1].pos > s.root.scAm.plan.fromMs - 300); v.stall(1800)
v.until(s => s.root.scAm.phase === "mix" && s.root.scAm.last.plays); v.run(1000)
{ const bars = (v.beat(1) - v.beat(2)) / 4; assert.ok(Math.abs(bars - Math.round(bars)) < 0.07, "bars " + bars) }
// a jump that a hand makes stays, and is seen within three tenths
const u = make({list}); u.begin(1, 0); u.until(s => s.root.scAm.phase === "mix"); u.run(3000)
u.deck[1].pos -= 2000; u.run(280); assert.equal(u.root.scAm.phase, "wait"); assert.equal(u.root.scAm.why, "a jump on the old deck")
""")

    def test_the_three_choices_and_the_official_switch(self):
        self.sim("""
const u = make({list: []}), r = u.root, calls = () => u.log.splice(0).map(l => l[1])
const run = (name, src) => new Function("root", "with (root) { return (" + src + ") }")(r)
const line = name => new RegExp("property (?:bool|int) " + name + ": (.*?)(?: // .*)?$", "m").exec(source)[1]
const mode = () => run("", line("scContinueMode")), on = () => run("", line("scAutoMixOn"))
r.scAmContinue = {state: false}; r.scAutoMix = false; r.scAutoMixMod = false
delete r.scAutoMixOn
const tap = m => { r.scContinueChoose(m); for (const c of calls()) { assert.match(c, /^call autoMix=[01]$/); r.scAutoMix = c.endsWith("1") } }
assert.deepEqual([mode(), on()], [0, false])
tap(1); assert.deepEqual([mode(), r.scAmContinue.state, r.scAutoMix, on()], [1, true, false, false], "Continue as it always was")
tap(2); assert.deepEqual([mode(), r.scAmContinue.state, r.scAutoMix, on()], [2, true, true, true])
r.scAmContinue.state = false; assert.deepEqual([mode(), on()], [0, false], "Continue switched off anywhere else")
r.scAmContinue.state = true; tap(0); assert.deepEqual([mode(), r.scAmContinue.state, r.scAutoMix], [0, false, false])
tap(2); r.scAutoMixMod = true; assert.deepEqual([mode(), on()], [1, false], "the Mod Automix DJ is on: ours stays out of the way")
r.scAutoMix = false; tap(2); assert.equal(r.scAutoMix, false)
""")

    def test_restore_bpm_on_sync_off_leaves_our_deck_alone(self):
        # that setting (#289) brings the tempo back in one jump when SYNC goes off with the fader in the middle; here it would be heard
        src = bp.SMART_SYNC_MAIN
        at = src.index("function scUnsyncRestoreBpm(d) {")
        fn = src[at:src.index("\n\t}\n", at) + 3]
        script = """
const assert = require("node:assert/strict"), speed = {value: 0.4, softValue: 0.5}
const p = {"Track/SongLoaded": {state: true}, SyncMode: {string: "Off"}, DeckIsMaster: {state: false}, Speed: speed}
var scRestoreBpmOnUnsync = true, scFourDeckRole = "", scBpmRestoreZone = 0.005
const scGlideOn = {}; // Glide to Original Tempo (#581): none runs
const root = {scAmKeepSpeed: 2, scTr: path => p[path.replace("/Engine/Deck2/", "")]}
""" + fn + """
scUnsyncRestoreBpm(2); assert.equal(speed.value, 0.4, "the end of a transition: no jump"); assert.equal(root.scAmKeepSpeed, 0, "once")
scUnsyncRestoreBpm(2); assert.equal(speed.value, 0.5, "the DJ's own SYNC off, as before")
root.scAmKeepSpeed = 2; scRestoreBpmOnUnsync = false; scUnsyncRestoreBpm(2); assert.equal(root.scAmKeepSpeed, 0, "nothing is left of it when the setting is off")
"""
        run = subprocess.run(["node", "-e", script], capture_output=True, text=True)
        self.assertEqual(run.returncode, 0, run.stderr)

    def test_where_the_choice_stands(self):
        edits = bp.edits(False)
        tab = next(v for k, v in edits.items() if k.endswith("ControlCenter/Tabs/ControlCenterTab.qml"))
        old, tile = next(e for e in tab if e[0] == "        CCContinue {}\n")
        self.assertIn("CCContinue { visible: root.scMinimalVisuals }", tile, "the official tile stays there for Minimal Visuals")
        self.assertIn('model: ["Off", "Continue", "Auto Mix"]', tile)
        self.assertRegex(tile, r"width: 256\n\t\t\theight: 104\n", "the size of every official tile")
        page = "".join(new for k, v in edits.items() if k.endswith("Preferences/PlaybackTabContent.qml") for _, new in v)
        for name in ("EngineX_Continue", "EngineX_AutoMixHint"):
            self.assertEqual(page.count('"%s"' % name), 1)
        for text, shown in (("Auto Mix in Time", "root.scContinueMode === 2"), ("Auto Mix Length", "root.scContinueMode === 2"),
                            ("Back to Own BPM", "root.scContinueMode === 2 && root.scAutoMixSync")):
            row = page[page.index('text: "%s"' % text):]
            self.assertEqual(re.search(r"visible: (.*)", row).group(1), shown, text)
        words = {ln.split("\t")[0]: ln.rstrip("\n").split("\t") for ln in (HERE.parent / "ui-mod/i18n.tsv").read_text(encoding="utf-8").splitlines()}
        for text in ["Continue", "Auto Mix", "Off", "2 Bars", "4 Bars", "8 Bars", "16 Bars", "Auto Mix in Time", "Auto Mix Length", "Back to Own BPM"] + \
                re.findall(r'"((?:Automix DJ|The next song)[^"]+)"', page):
            self.assertEqual(len([w for w in words.get(text, []) if w]), 4, text)

    def test_the_requests_have_their_addresses(self):
        page = bp.share_requests(PAGE.read_text(encoding="utf-8"))
        self.assertNotIn("new XMLHttpRequest()", page)
        self.assertIn('"http://127.0.0.1:8080/v1/enginex/automix/fade?', page, "answered from memory: it must never wait behind a slow stick")
        self.assertIn('"%s?bars=' % bp.OWN_ADDRESS["automix/song"].rstrip("/") if bp.OWN_ADDRESS["automix/song"].endswith("song") else '"%sautomix/song?bars=' % bp.OWN_ADDRESS["automix/song"], page)


if __name__ == "__main__":
    unittest.main()
