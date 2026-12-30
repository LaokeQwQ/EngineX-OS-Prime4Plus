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
  "EQ of a unit whose knobs are the channel strip's": u => u.touchMixer(1, "ChannelStrip/Level2", 0.1),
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

    def test_sweep_fx_and_the_crossfader_do_not_end_it(self):
        # #578: they are played over a mix. The knobs of every channel, the effect a button chooses or lights, and the crossfader.
        self.sim(self.LIST + """
const played = {
  "Sweep FX knob of the old deck": u => u.touchMixer(1, "SweepFx/Value", 0.9),
  "Sweep FX knob of the new deck": u => u.touchMixer(2, "SweepFx/Value", 0.1),
  "Sweep FX knobs of the others": u => { u.touchMixer(3, "SweepFx/Value", 0.9); u.touchMixer(4, "SweepFx/Value", 0.1) },
  "Sweep FX buttons": u => { for (let d = 1; d <= 4; d++) { u.mixer[d + "SweepFx/Type"] = 2; u.mixer[d + "SweepFx/Enabled"] = true } },
  "crossfader": u => u.touchMixer(0, "x", 0.2),
  "crossfader over to the new song": u => { u.mixer["2Crossfader/SendRight"] = true; u.mixer["1Crossfader/SendLeft"] = true; u.touchMixer(0, "x", 0.98) },
}
for (const name in played) for (const phase of ["ready", "armed", "mix"]) {
  const what = name + ", " + phase, u = make({list}); u.begin(1, 0)
  u.until(s => s.root.scAm.phase === phase); if (phase === "mix") u.run(2000)
  played[name](u)
  if (phase === "mix") { u.run(1500); assert.equal(u.root.scAm.phase, "mix", what + ": " + u.root.scAm.why); assert.ok(u.deck[1].gain < 1 && u.deck[2].gain < 1, what + ": it goes on fading") }
  u.until(s => s.starts.length === 1); u.until(s => s.root.scAm.phase === "wait"); u.run(200)
  assert.equal(u.root.scAm.why, "", what); assert.deepEqual(u.starts[0].slice(1), [2, 2, "mix"], what); assert.deepEqual(u.said("stop"), ["stop 1"], what)
  assert.equal(u.deck[2].gain, 1, what)
}
// Before it: a hand on them does not hold a deck off as a touched one, so the next song comes at once
for (const name in played) {
  const u = make({decks: 2, list}); u.begin(1, 0); u.run(1000); u.until(s => (s.deck[1].pos > 80000 - 400 - 8000 - 40000 - 3000)); played[name](u)
  u.until(s => s.starts.length === 1); assert.deepEqual(u.starts[0].slice(1), [2, 2, "mix"], name + " before it")
}
""")

    def test_a_crossfader_that_is_over_on_the_other_side_is_said_and_waited_for(self):
        # #578: it is never moved by us and it ends nothing. Where the next song cannot be heard because of it, one line says so.
        self.sim(self.LIST + """
const shut = u => { u.mixer["2Crossfader/SendRight"] = true; u.touchMixer(0, "x", 0.02) }, open = u => u.touchMixer(0, "x", 0.5)
// moved there with the song loaded already, and back in time: the mix, on the beat
let u = make({decks: 2, list}); u.begin(1, 0); u.until(s => s.root.scAm.phase === "ready"); shut(u)
u.until(s => s.root.scAmWhyShown); assert.equal(u.root.scAmWhy, "Auto Mix: move the crossfader toward Deck 2"); assert.equal(u.root.scAm.phase, "ready", "it waits")
u.run(1500); assert.equal(u.deck[2].plays, false); assert.ok(u.deck[2].song, "the song stays"); open(u)
u.until(s => s.starts.length === 1); assert.deepEqual(u.starts[0].slice(1), [2, 2, "mix"])
// moved back only when its place is past: a shorter, plain one, as long as there is time for it (8 bars here)
u = make({decks: 2, list}); u.root.scAutoMixBars = 8; u.begin(1, 0); u.until(s => s.root.scAm.phase === "ready"); const from = u.root.scAm.plan.fromMs; shut(u); u.until(s => s.deck[1].pos > from + 1500); open(u)
u.until(s => s.starts.length === 1); assert.deepEqual(u.starts[0].slice(1), [2, 2, "mix"]); assert.equal(u.root.scAm.inTime, false)
// never: the song is taken off again, and Continue plays it on the deck that could be heard
u = make({decks: 2, list}); u.begin(1, 0); u.until(s => s.root.scAm.phase === "ready"); shut(u)
u.until(s => s.starts.length === 1); assert.deepEqual(u.starts[0].slice(1), [1, 2, "continue"]); assert.equal(mixes(u), 0); assert.ok(!(u.longestQuiet > 1500), "quiet for " + u.longestQuiet)
// in the middle of the mix: it goes on. A cut and back says nothing, staying there says one line
u = make({decks: 2, list}); u.begin(1, 0); u.until(s => s.root.scAm.phase === "mix"); u.run(1000)
shut(u); u.run(600); open(u); u.run(600); assert.equal(u.root.scAmWhyShown, false, "a cut is no reason for a line")
shut(u); u.run(2600); assert.equal(u.root.scAmWhyShown, true); assert.equal(u.root.scAm.phase, "mix")
open(u); u.run(300); assert.equal(u.root.scAmWhyShown, false)
u.until(s => s.root.scAm.phase === "wait"); assert.equal(u.root.scAm.why, ""); assert.deepEqual(u.said("stop"), ["stop 1"])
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
        # It stays on its deck: it is not loaded over and not taken off. And it is the next song (it used to be waited past, and Continue went on).
        self.sim(self.LIST + """
for (const mine of [song(50, 120, 90000), list[1]]) {
  const u = make({decks: 2, list, others: [song(50, 120, 90000)]}); u.begin(1, 0); u.run(1000)
  u.deck[2].song = mine
  u.until(s => s.starts.length === 1)
  assert.deepEqual(u.starts[0].slice(1), [2, mine.id, "mix"]); assert.equal(u.deck[2].song, mine)
  assert.equal(u.said("press Track/NextTrack").length, 0, "nothing was loaded over it"); assert.equal(u.said("press Unload").length, 0)
}
// four decks: the next one too, before a deck that stands empty
const u = make({list}); u.begin(1, 0); u.run(1000); u.deck[3].song = song(50, 120, 90000); u.row = 0
u.until(s => s.starts.length === 1)
assert.deepEqual(u.starts[0].slice(1), [3, 50, "mix"]); assert.equal(u.said("press Track/NextTrack").length, 0)
// one that has been played is free: not in the first seconds after the DJ has touched it
const v = make({decks: 2, list, others: [song(50, 120, 200000)]}); v.begin(1, 0)
v.deck[2].song = song(50, 120, 200000); v.deck[2].plays = true; v.run(22000); v.deck[2].plays = false
v.until(s => s.starts.length === 2) // the first one is that song itself
assert.deepEqual(v.starts[1].slice(1), [2, 2, "mix"])
""")

    def test_the_song_the_dj_has_prepared_comes_in_from_where_they_left_it(self):
        self.sim(self.LIST + """
const long = [song(1, 120, 120000), ...list.slice(1)], mine = () => song(50, 120, 200000, {cue: 2000})
const run = (more, opts) => { const u = make(Object.assign({decks: 2, list: long, others: [mine()]}, opts)); u.begin(1, 0); u.run(1000)
  u.deck[2].song = mine(); u.deck[2].pos = 2000; u.run(3000); if (more) more(u); return u }
const seeks = u => u.said("seek 2").map(x => Number(x.split(" ")[2]))
// not touched after loading: its Cue point, as ever
let u = run(); u.until(s => s.starts.length === 1)
assert.deepEqual(u.starts[0].slice(1), [2, 50, "mix"]); assert.equal(seeks(u).pop(), 2000); assert.equal(u.asked, undefined)
// the jog wheel, a hot cue, a beat jump: from there, the first beat at it or behind it
u = run(u => { u.deck[2].pos = 30130 }); u.until(s => s.starts.length === 1)
assert.deepEqual(u.starts[0].slice(1), [2, 50, "mix"]); assert.equal(seeks(u).pop(), 30200); // beats at 200 ms and every half second
 assert.ok(u.asked.every(a => a[1] === 30130), "" + u.asked)
assert.equal(u.said("press Track/NextTrack").length, 0); assert.equal(u.said("press Unload").length, 0)
// afterwards the list goes on behind its last song, and no song twice
u.until(s => s.starts.length === 2); assert.deepEqual(u.starts[1].slice(1), [1, 2, "mix"])
""")

    def test_a_deck_the_dj_is_still_at_is_not_thrown_into_the_room(self):
        self.sim(self.LIST + """
const long = [song(1, 120, 120000), ...list.slice(1)], mine = () => song(50, 120, 200000)
const set = () => { const u = make({decks: 2, list: long, others: [mine()]}); u.begin(1, 0); u.run(1000); u.deck[2].song = mine(); return u }
const at = 110200 // where the transition begins
const jog = (u, until) => { let turned = 0; u.until(s => { if (s.deck[1].pos < until && s.now - turned >= 2000) { turned = s.now; s.deck[2].pos += 700 } return s.deck[1].pos >= until }) }
// they let go 9 s before it: the transition as planned
let u = set(); jog(u, at - 9500); u.until(s => s.starts.length === 1); assert.deepEqual(u.starts[0].slice(1), [2, 50, "mix"]); assert.equal(u.said("press Sync").length, 1)
// still at it when it should begin: it waits, and fades later as long as there is time
u = set(); jog(u, at - 6000); u.until(s => s.deck[1].pos > at); assert.equal(u.starts.length, 0, "not at its time"); u.until(s => s.starts.length === 1)
assert.deepEqual(u.starts[0].slice(1), [2, 50, "mix"]); assert.ok(u.fades.filter(f => f[2] === "in").every(f => f[4] && f[5] === "late"), "a plain fade")
// still at it until the end: as today, Continue, and the deck keeps its song
u = set(); jog(u, 119000); u.until(s => s.starts.length === 1); assert.equal(u.starts[0][3], "continue"); assert.equal(u.starts[0][1], 1)
assert.equal(u.deck[2].song.id, 50); assert.equal(u.deck[2].plays, false); assert.equal(mixes(u), 0)
// a touch while it is being set up for the transition: back off, nothing heard
u = set(); u.until(s => s.root.scAm.phase === "armed"); u.deck[2].touch = true; u.run(500); assert.equal(u.deck[2].plays, false); assert.notEqual(u.root.scAm.phase, "mix")
""")

    def test_our_next_song_becomes_the_djs_when_they_move_it(self):
        # Our own writes move what the deck's pitch fader is said to stand at (the sim does as the real Engine there): they are no hand.
        self.sim(self.LIST + """
const long = [song(1, 120, 120000), ...list.slice(1)], others = [song(50, 120, 200000)]
const u = make({decks: 2, list: long, others}); u.begin(1, 0); u.run(500); u.deck[2].song = others[0]; u.deck[2].speed = u.deck[2].hand = 0.7
u.root.scAmPitch[2] = {was: 0.5, now: 0.7} // a tempo that an earlier transition left there: put back when the deck is set up
u.until(s => s.starts.length === 1); assert.deepEqual(u.starts[0].slice(1), [2, 50, "mix"]); assert.ok(u.fades.filter(f => f[2] === "in").every(f => !f[4]), "in time")
""")
        # The way the reporter works (#578): Auto Mix has loaded the next song, the DJ brings it to the place with the jog wheel.
        self.sim(self.LIST + """
const long = [song(1, 120, 120000), ...list.slice(1)]
const u = make({decks: 2, list: long}); u.begin(1, 0); u.until(s => s.root.scAm.phase === "ready"); u.run(3000)
u.deck[2].pos = 20000; u.until(s => s.starts.length === 1)
assert.deepEqual(u.starts[0].slice(1), [2, 2, "mix"]); assert.equal(u.said("press Track/NextTrack").length, 1); assert.equal(u.said("press Unload").length, 0)
assert.equal(u.said("seek 2").map(x => Number(x.split(" ")[2])).pop(), 20039) // the first beat of a 124 BPM grid at or behind it
""")

    def test_another_song_that_the_dj_gets_ready_takes_ours_place(self):
        self.sim(self.LIST + """
const long = [song(1, 120, 120000), ...list.slice(1)], mine = () => song(50, 120, 200000)
// on the deck where our next one waits
let u = make({decks: 2, list: long, others: [mine()]}); u.begin(1, 0); u.until(s => s.root.scAm.phase === "ready"); u.run(1000); u.deck[2].song = mine()
u.until(s => s.starts.length === 1); assert.deepEqual(u.starts[0].slice(1), [2, 50, "mix"]); assert.equal(u.deck[2].song.id, 50)
// on another deck: ours is taken off again and comes after theirs
u = make({list: long, others: [mine()]}); u.begin(1, 0); u.until(s => s.root.scAm.phase === "ready"); u.run(1000); u.deck[3].song = mine(); u.row = 1
u.until(s => s.starts.length === 1); assert.deepEqual(u.starts[0].slice(1), [3, 50, "mix"]); assert.equal(u.deck[2].song, null)
u.until(s => s.starts.length === 2); assert.equal(u.starts[1][2], 2, "not left out")
// a shut layer holds an old song: nothing waits for it
u = make({list: long, others: [mine()]}); u.touchMixer(3, "Volume/Level", 0); u.begin(1, 0); u.deck[3].song = mine(); u.until(s => s.starts.length === 1)
assert.deepEqual(u.starts[0].slice(1), [2, 2, "mix"])
""")

    def test_two_prepared_songs_and_a_shut_fader(self):
        self.sim(self.LIST + """
const long = [song(1, 120, 120000), ...list.slice(1)], others = () => [song(50, 120, 200000), song(51, 120, 200000)]
let u = make({list: long, others: others()}); u.begin(1, 0); u.run(500); u.deck[3].song = others()[1]; u.deck[2].song = others()[0]
u.until(s => s.starts.length === 1); assert.deepEqual(u.starts[0].slice(1), [2, 50, "mix"], "the other side first")
// its fader is down: it is waited for, and said; up in time, it comes in
u = make({decks: 2, list: long, others: others()}); u.touchMixer(2, "Volume/Level", 0); u.begin(1, 0); u.deck[2].song = others()[0]
u.until(s => s.deck[1].pos > 80000); assert.equal(u.root.scAmWhy, "Auto Mix: raise the fader of Deck 2"); assert.equal(u.said("press Track/NextTrack").length, 0)
u.touchMixer(2, "Volume/Level", 0.8); u.until(s => s.starts.length === 1); assert.deepEqual(u.starts[0].slice(1), [2, 50, "mix"])
// listened to in the headphones for half a minute, fader down: it has not been played, and it is not loaded over
u = make({decks: 2, list: long, others: others()}); u.touchMixer(2, "Volume/Level", 0); u.begin(1, 0); u.deck[2].song = others()[0]; u.run(500)
u.deck[2].plays = true; u.run(30000); u.deck[2].plays = false; u.run(500); u.deck[2].pos = 4000; u.run(500); u.touchMixer(2, "Volume/Level", 0.8)
u.until(s => s.starts.some(x => x[3] === "mix")); assert.deepEqual(u.starts.filter(x => x[3] === "mix")[0].slice(1), [2, 50, "mix"]); assert.equal(u.said("press Track/NextTrack").length, 0)
""")

    # #590 and #578: 100 and 126 BPM never came in on the beat within 8 %. Auto Mix Range gives the deck that comes in a wider one for the mix.
    FAR = """const list = [song(1, 100, 80000), song(2, 126, 120000), song(3, 122, 90000)]
const go = (range, more, opts) => { const u = make(Object.assign({decks: 2, list}, opts)); u.root.scAutoMixRange = range; if (more) more(u); u.begin(1, 0); return u }
const bpm = u => u.bpm(2), jumps = (u, ms) => { let was = bpm(u), most = 0; u.run(ms, s => { if (s.deck[2].plays && was > 0) most = Math.max(most, Math.abs(bpm(s) - was)); was = bpm(s) }); return most }
"""

    def test_auto_mix_range_brings_in_what_the_decks_own_range_does_not_reach(self):
        self.sim(self.FAR + """
// As the Deck: as it was, a plain fade
let u = go(0); u.until(s => s.starts.length === 1); assert.ok(u.fades.filter(f => f[2] === "in").every(f => f[4] && f[5] === "range")); assert.equal(u.deck[2].range, 8)
// ±20 % is not enough for these two either: 100 is 20.6 % under 126
u = go(20); u.until(s => s.starts.length === 1); assert.ok(u.fades.filter(f => f[2] === "in").every(f => f[4])); assert.equal(u.deck[2].range, 8)
// ±50 %: on the beat, at the old song's tempo; the way back without a jump, and the deck has its own range again at its end
u = go(50); u.until(s => s.starts.length === 1); assert.ok(u.fades.filter(f => f[2] === "in").every(f => !f[4])); assert.equal(u.deck[2].range, 50)
assert.ok(Math.abs(bpm(u) - 100) < 0.2, "" + bpm(u))
u.until(s => !s.root.scAm.glide && s.root.scAm.phase === "wait" && s.deck[2].speed === 0.5); u.run(1000)
assert.equal(u.deck[2].range, 8); assert.ok(Math.abs(bpm(u) - 126) < 0.01); assert.equal(u.deck[2].hand, 0.5)
assert.deepEqual(u.ranges.map(r => r[2]), [50, 8])
u = go(50); u.until(s => s.starts.length === 1); assert.ok(jumps(u, 50000) < 0.5, "a jump"); assert.equal(u.deck[2].range, 8)
// two tempos within the deck's own range: its range is not touched
u = make({decks: 2, list: [song(1, 120, 80000), song(2, 124, 75000)]}); u.root.scAutoMixRange = 50; u.begin(1, 0); u.until(s => s.starts.length === 1)
assert.equal(u.ranges, undefined)
// 20 is enough for 120 and 132
u = make({decks: 2, list: [song(1, 120, 80000), song(2, 132, 75000)]}); u.root.scAutoMixRange = 20; u.begin(1, 0); u.until(s => s.starts.length === 1)
assert.equal(u.deck[2].range, 20); assert.ok(u.fades.filter(f => f[2] === "in").every(f => !f[4]))
""")

    def test_the_djs_own_range_is_back_whatever_happens(self):
        self.sim(self.FAR + """
// the DJ's pitch fader is not in its middle on the deck that comes in: 3 % up, and there again when its song is over
const up = u => { u.deck[2].speed = u.deck[2].hand = 0.5 + 3 / 16 }
let u = go(50, up); u.until(s => s.root.scAm.phase === "mix"); assert.equal(u.deck[2].range, 50)
// Back to Own BPM off: as wide as needed until the song is over, then the DJ's range and their 3 %
u = go(50, u => { up(u); u.root.scAutoMixReturn = false }); u.until(s => s.starts.length === 1); u.run(30000)
assert.equal(u.deck[2].range, 50); assert.ok(Math.abs(bpm(u) - 100) < 0.2)
u.deck[2].plays = false; u.run(500); u.deck[2].song = null; u.run(2000)
assert.equal(u.deck[2].range, 8); assert.ok(Math.abs(u.deck[2].speed - (0.5 + 3 / 16)) < 1e-6, "" + u.deck[2].speed)
// taken over in the middle: far outside their range it stays until the song is over
u = go(50); u.until(s => s.root.scAm.phase === "mix"); u.run(2000); u.deck[2].touch = true; u.run(2000); assert.equal(u.root.scAm.phase, "wait")
assert.equal(u.deck[2].range, 50); assert.ok(Math.abs(bpm(u) - 100) < 0.2, "no jump")
u.deck[2].plays = false; u.run(500); u.deck[2].song = null; u.run(2000); assert.equal(u.deck[2].range, 8); assert.equal(u.deck[2].speed, 0.5)
// taken over, and the tempo is within their range: at once, and the tempo stays
u = make({decks: 2, list: [song(1, 115, 80000), song(2, 126, 75000)]}); u.root.scAutoMixRange = 20; u.begin(1, 0); u.until(s => s.root.scAm.phase === "mix")
assert.equal(u.deck[2].range, 20); u.deck[2].speed = u.deck[2].hand = 0.5 - 7 / 40; u.run(1000); assert.equal(u.deck[2].range, 8)
assert.ok(Math.abs(bpm(u) - 126 * 0.93) < 0.01)
// the DJ sets a range themselves: it is theirs
u = go(50); u.until(s => s.root.scAm.phase === "mix"); u.run(500); u.deck[2].range = 100; u.deck[2].speed = 0.5 + (u.deck[2].speed - 0.5) / 2
u.until(s => s.starts.length === 1); u.run(60000); assert.equal(u.deck[2].range, 100)
// Auto Mix switched off while the tempo is on its way back
u = go(50); u.until(s => s.root.scAm.glide && s.root.scAm.glide.from >= 0); u.run(3000); u.root.scAutoMixOn = false; u.root.scAmSwitched(); u.run(1000)
assert.equal(u.deck[2].range, 50, "the tempo is still far out"); u.deck[2].plays = false; u.run(500); u.deck[2].song = null; u.run(2000); assert.equal(u.deck[2].range, 8)
// the unit is switched off: Engine writes its settings down with the DJ's range
u = go(50); u.until(s => s.root.scAm.phase === "mix"); u.root.scAmRangesNow(); assert.ok(u.deck[2].range <= 50); u.deck[2].plays = false
// emptied during the way back
u = go(50); u.until(s => s.root.scAm.glide && s.root.scAm.glide.from >= 0); u.run(3000); u.deck[2].plays = false; u.run(300); u.deck[2].song = null; u.run(2000)
assert.equal(u.deck[2].range, 8); assert.equal(u.deck[2].speed, 0.5)
""")

    def test_a_song_played_before_auto_mix_was_chosen_is_over(self):
        # #590, a unit with two decks: "it works, but no automatic sync is applied", and it worked once the free deck was empty before Auto Mix was chosen.
        self.sim(self.LIST + """
const others = [song(77, 121, 200000)]
const set = (ms, more) => { // a set by hand: song 77 on deck 1, then song 1 of the list on deck 2, deck 1 stopped; now Auto Mix
  const u = make({decks: 2, list, others}); u.root.scAutoMixOn = false
  u.deck[1].song = others[0]; u.deck[1].plays = true; u.run(ms)
  u.begin(2, 0); u.run(5000); u.deck[1].plays = false; u.run(1000)
  if (more) more(u)
  u.root.scAutoMixOn = true; u.root.scAmSwitched(); u.until(s => s.starts.some(x => x[1] !== 2 || x[2] !== 1) && s.starts[s.starts.length - 1][2] === 2)
  return u.starts[u.starts.length - 1].slice(1)
}
assert.deepEqual(set(90000), [1, 2, "mix"], "the deck of the song that was mixed out before is free")
assert.deepEqual(set(30000), [2, 2, "continue"], "heard for half a minute and not to its end: neither over nor the next one, it stays")
assert.deepEqual(set(90000, u => { u.deck[1].song = null; u.run(50); u.deck[1].song = others[0]; u.run(1000) }), [2, 2, "mix"], "loaded again by hand: it comes in first, then the list goes on")
// three quarters of a minute, a stop, and half a minute more
const u = make({decks: 2, list, others}); u.root.scAutoMixOn = false
u.deck[1].song = others[0]; u.deck[1].plays = true; u.run(45000); u.deck[1].plays = false; u.run(9000); assert.equal(u.root.scAmWasPlayed(1, u.root.scAmLook(1).song), false)
u.deck[1].plays = true; u.run(30000); u.deck[1].plays = false; u.run(100); assert.equal(u.root.scAmWasPlayed(1, u.root.scAmLook(1).song), true)
// a short one, or one that was played faster, to its end
const v = make({decks: 2, list, others: [song(78, 120, 40000)]}); v.root.scAutoMixOn = false; v.cont = false
v.deck[1].song = song(78, 120, 40000); v.deck[1].plays = true; v.run(39000); assert.equal(v.root.scAmWasPlayed(1, v.root.scAmLook(1).song), false)
v.run(2000); assert.equal(v.deck[1].plays, false); assert.equal(v.root.scAmWasPlayed(1, v.root.scAmLook(1).song), true)
""")
        page = PAGE.read_text()
        for deck in "1234":
            for name in ("PlayState", "Track/SongLoaded"):
                self.assertIn('Connections { target: root.scTr("/Engine/Deck%s/%s"); ignoreUnknownSignals: true; function onStateChanged() { root.scAmBeforeTold(%s, Date.now()) } }' % (deck, name, deck), page)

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

    def test_auto_mix_explains_a_closed_fader_once_and_not_on_players(self):
        self.sim(self.LIST + """
// A mixer unit can fix the reason while the plan is still waiting. The line is short,
// temporary, names the deck that matters, and is not repeated for the same song.
let u = make({decks: 2, list}); u.touchMixer(2, "Volume/Level", 0.02); u.begin(1, 0)
u.until(s => s.root.scAmWhyShown)
assert.equal(u.root.scAmWhy, "Auto Mix: raise the fader of Deck 2")
assert.equal(u.root.scAmWhySaid, u.root.scAm.song + "|fader|2")
u.run(16000)
assert.equal(u.root.scAmWhyShown, false, "the line goes away by itself")
const said = u.root.scAmWhySaid; u.run(30000)
assert.equal(u.root.scAmWhySaid, said, "one line for the song")

// Done as told: the line goes with the next look, and the song that was waited for is mixed in.
u = make({decks: 2, list}); u.touchMixer(2, "Volume/Level", 0); u.begin(1, 0); u.until(s => s.root.scAmWhyShown); u.run(2000)
u.touchMixer(2, "Volume/Level", 1); u.run(300); assert.equal(u.root.scAmWhyShown, false, "the fader is up: nothing more to say")
u.until(s => s.starts.length === 1); assert.deepEqual(u.starts[0].slice(1), [2, 2, "mix"]); assert.equal(u.root.scAmWhyShown, false)

// The same line names a crossfader that sends this deck to the shut side.
u = make({decks: 2, list}); u.touchMixer(0, "x", 0.02); u.mixer["2Crossfader/SendRight"] = true; u.begin(1, 0)
u.until(s => s.root.scAmWhyShown)
assert.equal(u.root.scAmWhy, "Auto Mix: move the crossfader toward Deck 2")

// A song loaded by hand is deliberately left alone: it is the DJ's next song,
// so Auto Mix must not nag them to eject it.
u = make({decks: 2, list, others: [song(77, 120, 90000)]}); u.deck[2].song = u.deck[2].song || null; u.begin(1, 0)
u.deck[2].song = song(77, 120, 90000); u.touchMixer(2, "Volume/Level", 0.02); u.run(50000)
assert.equal(u.root.scAmWhyShown, false)

// If the deck becomes unusable after Auto Mix has loaded it, the reason is
// still explained at the point where the plan gives up.
u = make({list}); u.begin(1, 0); u.until(s => s.root.scAm.phase === "ready"); u.touchMixer(2, "Volume/Level", 0.02)
u.until(s => s.root.scAmWhyShown)
assert.equal(u.root.scAmWhy, "Auto Mix: raise the fader of Deck 2")

// A player has no knowledge of the mixer beside it, so it must not tell the DJ
// to move a fader that is not on this unit.
u = make({player: true, list}); u.touchMixer(2, "Volume/Level", 0.02); u.begin(1, 0)
u.until(s => s.starts.length === 1)
assert.equal(u.root.scAmWhyShown, false)
assert.equal(u.root.scAmWhy, "")
""")

    def test_auto_mix_why_has_a_passive_translated_banner(self):
        banner = bp.USB_PREPARING_BANNER
        self.assertIn('objectName: "EngineX_AutoMixWhyBanner"', banner)
        self.assertIn('enabled: false', banner)
        self.assertIn('visible: root.scAmWhyShown && root.scAutoMixOn && root.scAmWhy !== "" && !root.messageBoxOpen', banner)
        self.assertIn('text: root.scAmWhy', banner)
        # The song on the deck ends in half a minute: its time and its tempo, from y = 80 on, stay in sight on every wide screen.
        self.assertIn('y: parent.width > parent.height ? 18 :', banner)
        rows = {line.split("\t")[0]: line.rstrip("\n").split("\t") for line in (HERE.parent / "ui-mod/i18n.tsv").read_text(encoding="utf-8").splitlines()}
        for text in ("Auto Mix: raise the fader of Deck %1", "Auto Mix: move the crossfader toward Deck %1"):
            self.assertEqual(len(rows[text]), 4, text)
            self.assertEqual(len(set(rows[text])), 4, text)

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
u.until(s => s.starts.length === 2); assert.deepEqual(u.starts[1].slice(1), [2, 50, "mix"]); assert.equal(u.deck[2].song, again)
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

    def test_eq_style_sends_where_the_basses_change_hands(self):
        # #578: in each song the frame on the bar line in the middle of the transition, or so many beats later as the new song is without bass.
        self.sim("""
const places = (opts, more) => { const u = make(opts); u.root.scAutoMixStyle = "eq"; if (more) more(u); u.begin(1, 0)
  u.until(s => s.fades.some(f => f[2] === "in")); const out = u.fades.find(f => f[2] === "out"), into = u.fades.find(f => f[2] === "in"); return [out[7], into[7], out, into] }
const next = bassLate => song(2, 124, 75000, {bassLate}), at = ms => Math.round(ms * 44100 / 1000)
// 4 bars at 120 BPM in the old song: they end on the bar line at 78200, the middle is 4 s before; 4 s after the first beat in the new one, at 124
let [out, into] = places({list: [song(1, 120, 80000), next(0), song(3, 118, 90000)]})
assert.deepEqual(out, [at(74200), 44100]); assert.deepEqual(into, [at(200 + 8 * 60000 / 124), 44100])
;[out, into] = places({list: [song(1, 120, 80000), next(4), song(3, 118, 90000)]}) // no bass in the bar after the middle: one bar later, each in its own tempo
assert.deepEqual(out, [at(74200 + 4 * 500), 44100]); assert.deepEqual(into, [at(200 + 12 * 60000 / 124), 44100])
// the length is changed when the next song was asked for already: both places still follow the song that goes, on one bar line
{ const u = make({list: [song(1, 120, 80000), next(0), song(3, 118, 90000)]}); u.root.scAutoMixStyle = "eq"; u.begin(1, 0)
  u.until(s => s.root.scAm.phase === "ready" && s.root.scAm.next); u.root.scAutoMixBars = 8; u.until(s => s.fades.some(f => f[2] === "in"))
  assert.deepEqual([u.fades.find(f => f[2] === "out")[7], u.fades.find(f => f[2] === "in")[7]], [[at(74200), 44100], [at(200 + 8 * 60000 / 124), 44100]]) }
// EQ Light: the same places, and a 1 behind them
;[out, into] = places({list: [song(1, 120, 80000), next(0), song(3, 118, 90000)]}, u => { u.root.scAutoMixStyle = "light" })
assert.deepEqual(out, [at(74200), 44100, 1]); assert.deepEqual(into, [at(200 + 8 * 60000 / 124), 44100, 1])
// Fade, a song that cannot be in time, in time off: no places, the plain fade
for (const [opts, more] of [[{}, u => { u.root.scAutoMixStyle = "fade" }], [{wild: true}], [{range: 1}], [{}, u => { u.root.scAutoMixSync = false }]]) {
  const u = make({range: opts.range || 8, list: [song(1, 120, 80000), song(2, 124, 75000, {wild: opts.wild}), song(3, 118, 90000)]}); u.root.scAutoMixStyle = "eq"; if (more) more(u); u.begin(1, 0)
  u.until(s => s.fades.some(f => f[2] === "in")); assert.deepEqual(u.fades.filter(f => f[2] === "in" || f[2] === "out").map(f => f[7]), [[], []])
}
""")

    def test_wild_grid_and_a_tempo_out_of_reach_are_plain_fades(self):
        self.sim("""
for (const [b, sync, why] of [[song(2, 124, 75000, {wild: true}), true, "new-grid"], [song(2, 150, 75000), true, "range"], [song(2, 124, 75000), false, "off"], [song(2, 124, 75000, {unknown: true}), true, "new-unknown"]]) {
  const u = make({list: [song(1, 120, 80000), b, song(3, 118, 90000)]}); u.root.scAutoMixSync = sync; u.begin(1, 0)
  u.until(s => s.starts.length === 1); assert.equal(u.starts[0][3], "mix"); assert.equal(u.root.scAm.inTime, false)
  u.until(s => s.root.scAm.phase === "wait")
  assert.equal(u.said("press Sync").length, 0); assert.equal(u.deck[u.starts[0][1]].speed, 0.5, "its own tempo")
  assert.equal(u.root.scAm.glide, null)
  for (const f of u.fades.filter(f => f[2] === "in" || f[2] === "out")) assert.ok(f[4], "songs beside each other need the curve of equal power")
  const mix = u.fades.filter(f => f[2] === "in")[0]; assert.deepEqual([mix[5], mix[6]], [why, "120.0:" + b.bpm + ".0"], "the log says why (#590)")
}
""")

    def test_every_plain_fade_says_why_and_the_service_knows_the_word(self):
        # #590: "no automatic sync is applied". The log had nothing about it; now every transition has a line with the reason.
        self.sim("""
const why = (opts, more) => { const u = make(opts); u.begin(1, 0); if (more) more(u); u.until(s => s.fades.some(f => f[2] === "in")); const f = u.fades.filter(f => f[2] === "in")[0]; return [f[4], f[5]] }
const next = song(2, 124, 75000), last = song(3, 118, 90000)
assert.deepEqual(why({list: [song(1, 120, 80000), next, last]}), [false, ""])
assert.deepEqual(why({list: [song(1, 120, 80000, {wild: true}), next, last]}), [true, "old-grid"])
assert.deepEqual(why({list: [song(1, 120, 80000, {unknown: true}), next, last]}), [true, "old-unknown"])
assert.deepEqual(why({list: [song(1, 120, 80000), next, last]}, u => { u.root.scAutoMixBars = 8; u.deck[1].pos = 65000 }), [true, "late"]) // the place for it is behind it already
assert.deepEqual(why({list: [song(1, 120, 80000), next, last], syncDead: true}), [true, "not-taken"])
assert.deepEqual(why({list: [song(1, 120, 80000), next, last], player: true, led: true}), [true, "led"])
assert.deepEqual(why({list: [song(1, 120, 80000), next, last], player: true, led: true, syncMode: 2}, u => { u.deck[1].sync = "TempoSync" }), [true, "led"])
""")
        said = set(re.findall(r'(?:return|\?|:|unfit =) "([a-z-]+)"', re.search(r"function scAmUnfit\(.*?\n\t\}", PAGE.read_text(), re.S).group(0)))
        said |= set(re.findall(r'scAm\.unfit = "([a-z-]+)"', PAGE.read_text()))
        service = (HERE.parents[1] / "pkg/webui/auto_mix.go").read_text()
        known = set(re.findall(r'^\t"([a-z-]+)":\s+"', re.search(r"var autoMixApart = .*?\n\}", service, re.S).group(0), re.M))
        self.assertEqual(said, known)
        self.assertEqual(len(known), 9)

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
for (const bars of [2, 4, 8, 16]) for (const own of [126, 113]) { // the DJ's choice, for two songs that are far apart: so many bars of the song that is heard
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

    def test_a_way_back_that_does_not_end_leaves_no_tempo_behind(self):
        # #578, since r8: a deck that was emptied, or got another song, on the way back kept the in-between tempo, and the next song loaded by hand played
        # that far off (84.9 for 90 BPM in the real Engine, `back` after `tempo`).
        self.sim("""
const list = [song(1, 120, 80000), song(2, 126, 200000), song(3, 118, 90000)], other = song(77, 100, 300000)
const midway = (more) => { const u = make({decks: 2, list, others: [other]}); if (more) more(u); u.begin(1, 0)
  u.until(s => s.root.scAm.glide && s.root.scAm.glide.from >= 0); u.run(5000); const d = u.starts[0][1], D = u.deck[d]; return [u, d, D, D.speed] }
const after = (u, what) => { what(); u.run(600) }
let [u, d, D, at] = midway(); assert.ok(Math.abs(at - 0.5) > 0.02, "on its way: " + at)
after(u, () => { D.song = null }); assert.equal(D.speed, 0.5, "emptied while it played")
;[u, d, D, at] = midway(); after(u, () => { D.plays = false }); assert.equal(D.speed, at, "paused: the song is there, nothing moves")
after(u, () => { D.song = null }); assert.equal(D.speed, 0.5, "stopped, then emptied")
;[u, d, D, at] = midway(); after(u, () => { D.plays = false }); after(u, () => { D.song = other; D.pos = 0 }); assert.equal(D.speed, 0.5, "another song")
after(u, () => { D.plays = true }); assert.equal(u.bpm(d), 100, "at its own tempo")
// the deck had a pitch of its own before the transition: that one is there again
;[u, d, D, at] = midway(x => { x.deck[2].speed = x.deck[2].hand = 0.5625 }); after(u, () => { D.plays = false }); after(u, () => { D.song = null })
assert.equal(D.speed, 0.5625)
// the DJ's hand meanwhile: the pitch fader, or the tempo itself. Theirs stays
for (const [what, hand] of [["the fader", D => { D.hand = 0.62 }], ["the fader, taking effect", D => { D.hand = D.speed = 0.7 }], ["the tempo", D => { D.speed = 0.31 }]]) {
  ;[u, d, D, at] = midway(); after(u, () => { D.plays = false }); hand(D); u.run(300); const theirs = D.speed; after(u, () => { D.song = null })
  assert.equal(D.speed, theirs, what)
}
// SYNC that the DJ lights on the way has the tempo from then on
;[u, d, D, at] = midway(); Object.assign(u.deck[3 - d], {song: list[2], plays: true, master: true}); D.sync = "BeatOrBarSync"; D.master = false; u.run(600); const held = D.speed
assert.equal(u.root.scAm.glide, null); after(u, () => { D.song = null }); assert.equal(D.speed, held, "a follower of SYNC")
// a song that plays there at once, as Continue does it: no jump, the way goes on to where the tempo stood
;[u, d, D, at] = midway(); u.speeds = []; D.song = other; D.pos = 0; u.run(600); assert.ok(u.speeds.length && Math.abs(u.speeds[0][2] - at) < 0.002, "no jump: " + u.speeds[0] + " from " + at)
u.until(s => !s.root.scAm.glide); assert.equal(D.speed, 0.5)
for (let i = 1; i < u.speeds.length; i++) assert.ok(Math.abs(u.speeds[i][2] - u.speeds[i - 1][2]) * 16 < 0.1, "a step of " + Math.abs(u.speeds[i][2] - u.speeds[i - 1][2]) * 16 + " %")
// a way back that has ended leaves nothing in mind, and a deck under a control record is left alone
;[u, d, D, at] = midway(); u.until(s => !s.root.scAm.glide); assert.deepEqual(Object.keys(u.root.scAm.ways), [])
;[u, d, D, at] = midway(); after(u, () => { D.plays = false }); u.root.scDvsOn = [false, d === 1, d === 2, false, false]; const n = u.speeds.length; after(u, () => { D.song = null }); assert.equal(u.speeds.length, n)
""")

    def test_back_to_own_bpm_on_auto_takes_as_long_as_it_is_far(self):
        # #578: 4 bars for each BPM of difference, never fewer than 8 and never more than 64.
        self.sim("""
for (const [own, range, bars] of [[120.5, 8, 8], [122, 8, 8], [123, 8, 12], [126, 8, 24], [113, 8, 28], [150, 50, 64], [97, 50, 64]]) {
  const u = make({range, list: [song(1, 120, 200000), song(2, own, 400000), song(3, 118, 90000)]}); u.root.scAutoMixReturnBars = u.root.scAmBackBars("auto"); u.begin(1, 0)
  u.until(x => x.root.scAm.glide && x.root.scAm.glide.from >= 0); const at = u.starts[0][1]; let beats = 0, was = u.now, tempo = u.bpm(at)
  assert.ok(Math.abs(tempo - 120) < 0.01, own + " comes in at 120, not " + tempo)
  u.until(x => { beats += (x.now - was) * (tempo + x.bpm(at)) / 2 / 60000; was = x.now; tempo = x.bpm(at); return !x.root.scAm.glide })
  assert.ok(Math.abs(beats / 4 - bars) < bars * 0.01 + 0.06, own + ": " + bars + " bars were " + beats / 4); assert.equal(u.deck[at].speed, 0.5)
}
const r = make({list: []}).root
assert.deepEqual(["auto", "2", 4, "8", "16", "3", "", undefined, "Auto", 0].map(v => r.scAmBackBars(v)), [0, 2, 4, 8, 16, 16, 16, 16, 16, 16])
""")

    def test_a_sync_the_dj_has_lit_stays_lit_and_the_tempo_goes_back_all_the_same(self):
        # #590: "if sync is on, no return to the initial tempo"
        self.sim("""
const list = [song(1, 120, 80000), song(2, 126, 200000), song(3, 118, 200000)]
const lit = (opts, more) => { const u = make(Object.assign({decks: 2, list}, opts)); for (let d = 1; d <= 2; d++) u.deck[d].sync = "BeatOrBarSync"; u.begin(1, 0); if (more) more(u); return u }
let u = lit()
for (const [n, bpm] of [[1, 126], [2, 118]]) { // the first one comes in on deck 2, the second on deck 1
  u.until(s => s.starts.length === n && s.root.scAm.phase === "wait")
  const d = u.starts[n - 1][1]; assert.equal(u.root.scAm.inTime, true)
  assert.ok(Math.abs(u.bpm(d) - bpm) > 5, "it came in at the other one's tempo"); assert.ok(u.root.scAm.glide)
  u.speeds = []; u.until(s => !s.root.scAm.glide)
  assert.equal(u.deck[d].speed, 0.5, "back at its own tempo"); assert.equal(u.bpm(d), bpm)
  assert.equal(u.deck[d].sync, "BeatOrBarSync", "and SYNC is as the DJ has left it")
  assert.equal(u.said("press Sync").length, n, "off and on again before each transition"); assert.equal(u.said("press UnSync").length, n)
  for (let i = 1; i < u.speeds.length; i++) assert.ok(Math.abs(u.speeds[i][2] - u.speeds[i - 1][2]) * 16 < 0.05)
}
// the DJ moves the song that plays while the next one stands ready: Engine's beat clock for that deck stays where it was until SYNC goes off and on
u = lit({}, x => x.until(s => s.root.scAm.phase === "ready" && s.deck[2].song && !s.deck[2].coming)); u.move(1, 45000); assert.ok(u.deck[2].adrift)
u.until(s => s.starts.length === 1); assert.deepEqual(u.beside, [], "it starts on the beat"); assert.equal(u.root.scAm.inTime, true); assert.equal(u.deck[2].sync, "BeatOrBarSync")
// the song that plays is taken off in just that moment: SYNC is lit again
u = lit(); u.until(s => s.said("press UnSync").length === 1); assert.equal(u.deck[2].sync, "Off"); u.deck[1].plays = false; u.run(300)
assert.equal(u.root.scAm.phase, "wait"); assert.equal(u.deck[2].sync, "BeatOrBarSync"); assert.equal(u.starts.length, 0)
// another player leads: the deck is bound to that one, and its tempo is not ours
u = lit({player: true, led: true}); u.until(s => s.starts.length === 1 && s.root.scAm.phase === "wait"); u.speeds = []; u.run(10000)
assert.equal(u.root.scAm.glide, null); assert.deepEqual(u.speeds, [])
// MASTER goes to another deck or player on the way back: the rest of the way is not ours either
u = lit(); u.until(s => s.root.scAm.glide && s.root.scAm.glide.from >= 0); u.run(5000)
Object.assign(u.deck[1], {song: list[2], plays: true, master: true}); u.deck[2].master = false; u.run(100); const there = u.deck[2].speed; assert.equal(u.root.scAm.glide, null); u.run(3000); assert.equal(u.deck[2].speed, there)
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
// it stands still when SYNC has just been pressed: the deck has taken it, and the first look after it cannot see that yet (a unit with a stream to load)
for (const lit of [false, true]) for (const ms of [600, 1100, 1400, 2000, 3000]) for (const after of [0, 20, 60, 400]) {
  const w = make({list}), what = ms + " ms, " + after + " ms after SYNC" + (lit ? ", lit before" : "")
  w.begin(1, 0); w.until(s => s.root.scAm.phase === "ready" && s.root.scAm.next); if (lit) w.deck[2].sync = "BeatOrBarSync"
  w.until(s => s.said("press Sync").length > 0); w.run(after); w.stall(ms)
  w.until(s => s.root.scAm.phase === "mix"); assert.deepEqual([w.root.scAm.inTime, w.root.scAm.unfit], [true, ""], what)
  w.until(s => s.root.scAm.last.plays); w.run(1000)
  const bars = (w.beat(1) - w.beat(2)) / 4; assert.ok(Math.abs(bars - Math.round(bars)) < 0.07, what + ": bars " + bars)
}
// a jump that a hand makes stays, and is seen within three tenths
const u = make({list}); u.begin(1, 0); u.until(s => s.root.scAm.phase === "mix"); u.run(3000)
u.deck[1].pos -= 2000; u.run(280); assert.equal(u.root.scAm.phase, "wait"); assert.equal(u.root.scAm.why, "a jump on the old deck")
""")

    def test_a_screen_that_stands_still_at_any_moment_of_a_transition(self):
        # Its first look afterwards sees the decks as they were before. Seen in the real Engine with a screen that takes two seconds for a look: SYNC was
        # taken for not taken, and at the end the old song ran out and Continue put another one beside the one that had just come in, for good.
        self.sim(self.LIST + """
const marks = {load: s => s.root.scAm.phase === "load", soon: s => s.root.scAm.phase === "ready" && s.deck[1].pos > s.root.scAm.plan.fromMs - 2000, armed: s => s.root.scAm.phase === "armed", sync: s => s.said("press Sync").length > 0, mix: s => s.root.scAm.phase === "mix",
  ending: s => s.root.scAm.phase === "mix" && s.deck[1].pos > s.root.scAm.plan.toMs - 500, close: s => s.root.scAm.phase === "close"}
const steps = (from, to, by) => { const v = []; for (let x = from; x <= to; x += by) v.push(x); return v }
const hits = {sync: [0, 10], armed: [40, 50, 60], mix: [440, 450, 460, 470, 480], close: [0, 10, 20], ending: [], load: [], soon: [300]} // where the older page went wrong
let ran = 0
for (const name in marks) for (const ms of [450, 1700, 2600]) for (const after of hits[name].concat(steps(0, 600, 120))) {
  const u = make({list}), what = "still for " + ms + " ms, " + after + " ms after " + name
  u.begin(1, 0); u.until(marks[name]); u.run(after); u.stall(ms)
  let beside = 0
  const listen = s => { if (s.deck[1].song.id !== 1 && s.deck[1].plays && s.deck[1].gain > 0.02) beside += 10; return false }
  u.until(s => listen(s) || (s.deck[2].plays && !s.deck[1].plays && s.root.scAm.phase === "wait")); u.run(6000, listen)
  const mixed = u.fades.filter(f => f[2] === "in" || f[2] === "out")
  assert.deepEqual([mixed.length, mixed[0] && mixed[0][4], mixed[0] && mixed[0][5]], [2, false, ""], what + ": one transition, on the beat")
  assert.deepEqual([u.deck[1].plays, u.deck[2].plays, u.deck[1].gain, u.deck[2].gain, beside], [false, true, 1, 1, 0], what + ": one song is heard and no deck stays silent")
  assert.equal(u.root.scAm.why, "", what); assert.ok(u.root.scAm.glide, what + ": back to its own tempo")
  if (u.deck[1].song.id === 1) continue
  ran++; assert.equal(u.deck[1].song.id, 3, what); assert.ok(u.deck[1].pos < 5, what + ": from its beginning, " + u.deck[1].pos)
  u.until(s => s.starts.length === 3 && s.root.scAm.phase === "wait"); u.run(300)
  assert.deepEqual([u.root.scAm.out, u.deck[1].song.id, u.root.scAm.why], [1, 3, ""], what + ": the song that Continue had put there is the next one")
}
assert.ok(ran >= 5, "Continue came in " + ran + " cases")
// switched off while that song still comes: it does not start beside the other one, and no deck stays silent
const v = make({list}); v.begin(1, 0); v.until(marks.ending); v.stall(2600); v.until(s => s.root.scAm.hush); v.run(400)
v.root.scAutoMixOn = false; v.root.scAmSwitched(); v.run(200); assert.deepEqual([v.deck[1].gain, v.root.scAm.hush], [1, null])
// a DJ who puts a song of their own there and plays it a second later is not stopped
const w = make({list}); w.begin(1, 0); w.until(s => s.root.scAm.phase === "close"); w.run(300); w.load(1, list[4], false); w.until(s => s.deck[1].song.id === 5); w.run(1200)
w.root.scTr("/Engine/Deck1/Play").state = true; w.run(3000); assert.ok(w.deck[1].plays && w.deck[2].plays && w.deck[1].gain === 1)
""")

    def test_a_screen_that_stands_still_is_no_hand_on_the_song_the_dj_has_ready(self):
        # SYNC moves what the deck's pitch fader is said to stand at. Seen only when 0.8 s were over, that was the DJ's hand on it: nothing was mixed.
        self.sim("""
const list = [song(1, 120, 120000), song(2, 124, 75000), song(3, 118, 90000)], mine = () => song(50, 124, 200000, {cue: 2000})
let apart = null // the beats between the two songs in a transition without a pause: the DJ's place need not be on a bar line, and it is the same after one
{ const u = make({decks: 2, list, others: [mine()]}); u.begin(1, 0); u.run(1000); u.deck[2].song = mine(); u.deck[2].pos = 2000; u.run(3000); u.deck[2].pos = 30130
  u.until(s => s.starts.length === 1); u.run(1000); apart = u.beat(1) - u.beat(2) }
assert.ok(Math.abs(apart - Math.round(apart)) < 0.2, "beats " + apart)
for (const lit of [false, true]) for (const [name, mark] of [["soon", s => s.root.scAm.phase === "ready" && s.deck[1].pos > s.root.scAm.plan.fromMs - 2000], ["armed", s => s.root.scAm.phase === "armed"],
  ["sync", s => s.said("press Sync").length > 0], ["mix", s => s.root.scAm.phase === "mix"]]) for (const ms of [450, 1100, 1700, 2600]) for (const after of [0, 20, 60, 200, 460]) {
  const u = make({decks: 2, list, others: [mine()]}), what = "still for " + ms + " ms, " + after + " ms after " + name + (lit ? ", SYNC lit before" : "")
  u.begin(1, 0); u.run(1000); u.deck[2].song = mine(); u.deck[2].pos = 2000; u.run(3000); u.deck[2].pos = 30130; if (lit) u.deck[2].sync = "BeatOrBarSync"
  u.until(mark); u.run(after); u.stall(ms)
  u.until(s => s.starts.length === 1); assert.deepEqual(u.starts[0].slice(1), [2, 50, "mix"], what); u.run(1000)
  assert.ok(Math.abs(u.beat(1) - u.beat(2) - apart) < 0.25, what + ": " + (u.beat(1) - u.beat(2) - apart) + " beats beside where it belongs")
  u.until(s => s.root.scAm.phase === "wait"); assert.equal(u.root.scAm.why, "", what)
  assert.ok(u.fades.filter(f => f[2] === "in" || f[2] === "out").every(f => !f[4]), what + ": on the beat")
}
""")

    def test_a_song_whose_analysis_ends_on_the_waiting_deck_is_not_moved_by_a_hand(self):
        # Recorded in the real Engine: 50 ms after the analysis of a new streamed song has ended, Engine puts it on its first beat.
        self.sim("""
for (const fresh of [1700, 8000, 20000, 28000]) {
  const list = [song(1, 120, 120000), song(2, 124, 75000, {fresh}), song(3, 118, 90000)]
  const u = make({decks: 2, list}); u.begin(1, 0); const seen = {}
  u.run(200000, s => { seen[s.root.scAm.why] = 1; return s.starts.length === 1 })
  assert.deepEqual(Object.keys(seen), [""], "analysed for " + fresh); assert.deepEqual(u.starts[0].slice(1), [2, 2, "mix"]); assert.equal(u.root.scAm.theirs, false)
  assert.ok(u.fades.filter(f => f[2] === "in" || f[2] === "out").every(f => !f[4]), "analysed for " + fresh + ": on the beat")
}
// moved by hand while it was still analysed, or a second after it: the DJ's, from there
for (const at of [4000, 9000]) {
  const list = [song(1, 120, 120000), song(2, 124, 75000, {fresh: 6000}), song(3, 118, 90000)]
  const u = make({decks: 2, list}); u.begin(1, 0); u.until(s => s.root.scAm.phase === "ready"); u.run(at); u.deck[2].pos = 20000
  u.until(s => s.starts.length === 1); assert.deepEqual(u.starts[0].slice(1), [2, 2, "mix"]); assert.equal(u.root.scAm.theirs, true)
  assert.equal(u.said("seek 2").map(x => Number(x.split(" ")[2])).pop(), 20039, at + " ms after the load")
}
""")

    def test_a_song_loaded_where_another_one_ran_out_has_not_been_played(self):
        # Recorded in the real Engine: a song that has just been loaded stands at the last one's place for a moment. Where that one had run to its very end
        # the new one counted as played to its end: Auto Mix loaded the next song of the list over it, or left it out.
        self.sim(self.LIST + """
const long = [song(1, 120, 120000), ...list.slice(1)], mine = () => song(50, 120, 200000), old = () => song(60, 120, 30000)
const u = make({decks: 2, list: long, others: [mine(), old()]}); u.cont = false; u.root.scAutoMixOn = false // switched on afterwards
u.deck[2].song = old(); u.deck[2].plays = u.deck[2].was = true; u.run(31000); assert.equal(u.deck[2].plays, false); assert.equal(u.root.scAmWasPlayed(2, u.root.scAmLook(2).song), true, "that one was")
u.cont = true; u.begin(1, 0); u.root.scAutoMixOn = true; u.run(1000); u.load(2, mine(), false); u.run(4000)
assert.equal(u.root.scAmWasPlayed(2, u.root.scAmLook(2).song), false)
u.until(s => s.starts.some(x => x[3] === "mix")); assert.deepEqual(u.starts.filter(x => x[3] === "mix")[0].slice(1), [2, 50, "mix"], "the DJ's own is the next one")
assert.equal(u.said("press Track/NextTrack").length, 0, "nothing was loaded over it")
""")

    def test_our_own_seek_is_no_hand(self):
        # Continue's song that is stopped behind a transition is put back to its beginning by us, and it stays ours.
        self.sim(self.LIST + """
for (const more of [0, 700, 2000]) {
  const u = make({list}); u.begin(1, 0); u.until(s => s.root.scAm.phase === "mix" && s.deck[1].pos > s.root.scAm.plan.toMs - 500); u.stall(2600)
  u.until(s => s.root.scAm.hush); u.until(s => !s.root.scAm.hush); if (more) u.stall(more); u.run(2000)
  assert.equal(u.deck[1].song.id, 3); assert.equal(u.root.scAm.ours[1], u.root.scAmLook(1).song, "still for " + more); assert.equal(u.root.scAm.heard[1].moved, false)
}
""")

    def test_a_song_the_dj_has_cued_before_choosing_auto_mix_comes_in_from_there(self):
        # It came in from its Cue point: the page began its book of the deck with the first look, when the DJ's move was over.
        self.sim(self.LIST + """
const long = [song(1, 120, 170000), ...list.slice(1)], mine = more => song(50, 120, 200000, Object.assign({cue: 2000}, more))
const seeks = u => u.said("seek 2").map(x => Number(x.split(" ")[2]))
const set = (s, before) => { const u = make({decks: 2, list: long, others: [s]}); u.begin(1, 0); u.root.scAutoMixOn = false; u.run(1000); if (before) before(u); return u }
const on = u => { u.starts.length = 0; u.root.scAutoMixOn = true; u.root.scAmSwitched(); u.until(x => x.starts.length === 1); assert.deepEqual(u.starts[0].slice(1), [2, 50, "mix"]) }
// loaded and cued with the jog wheel while Auto Mix was off
let s = mine(), u = set(s); u.load(2, s, false); u.run(5000); u.deck[2].pos = 30130; u.run(10000); on(u); assert.equal(seeks(u).pop(), 30200)
// left where the load has put it: its Cue point, and nobody is told of a place
u = set(s = mine()); u.load(2, s, false); u.run(15000); on(u); assert.equal(seeks(u).pop(), 2000); assert.equal(u.asked, undefined)
// chosen at once, while the deck still says the last song's place
u = set(s = mine()); u.deck[2].pos = 90000; u.load(2, s, false); u.until(x => x.deck[2].song === s); on(u); assert.equal(u.asked, undefined)
// a new song: it stands on its first beat only when its analysis has ended, which is no hand; a move after that is one
u = set(s = mine({cue: 0, fresh: 6000})); u.load(2, s, false); u.run(12000); on(u); assert.equal(u.asked, undefined)
u = set(s = mine({cue: 0, fresh: 6000})); u.load(2, s, false); u.run(12000); u.deck[2].pos = 30130; u.run(1000); on(u); assert.equal(seeks(u).pop(), 30200)
// listened to and paused, Auto Mix off all the while: a preview puts no song anywhere, its Cue point as with Auto Mix on
const preview = (u, ms) => { u.deck[2].plays = true; u.run(ms); u.deck[2].plays = false; u.run(3000) }
for (const after of [3000, 100]) { u = set(s = mine()); u.load(2, s, false); u.until(x => x.deck[2].song === s); u.run(after); preview(u, 12000); on(u); assert.equal(seeks(u).pop(), 2000, "PLAY " + after + " ms after the load"); assert.equal(u.asked, undefined) }
// and moved after that: the DJ's
u = set(s = mine()); u.load(2, s, false); u.run(3000); preview(u, 12000); u.deck[2].pos = 30130; u.run(3000); on(u); assert.equal(seeks(u).pop(), 30200)
// moved first and listened to from there: from where it was paused
u = set(s = mine()); u.load(2, s, false); u.run(3000); u.deck[2].pos = 30130; u.run(2000); preview(u, 10000); on(u); assert.equal(seeks(u).pop(), 40200)
// Auto Mix was on before, switched off, another song loaded and cued, on again
u = set(s = mine()); u.root.scAutoMixOn = true; u.run(1000); u.root.scAutoMixOn = false; u.root.scAmSwitched()
u.load(2, s, false); u.run(5000); u.deck[2].pos = 30130; u.run(5000); on(u); assert.equal(seeks(u).pop(), 30200)
""")
        page = PAGE.read_text()
        for deck in "1234":
            self.assertIn('Connections { target: root.scTr("/Engine/Deck%s/Track/SongAnalyzed"); ignoreUnknownSignals: true; function onStateChanged() { scAmPlaceTimer.restart() } }' % deck, page)

    def test_a_song_listened_to_in_the_headphones_for_over_a_minute_is_still_the_next_one(self):
        # It counted as played after a minute, fader down or not, and the next song of the list was loaded over it.
        self.sim(self.LIST + """
const long = [song(1, 120, 170000), ...list.slice(1)], mine = () => song(50, 120, 200000, {cue: 2000})
const set = (shut, ms, opts) => { const u = make(Object.assign({decks: 2, list: long, others: [mine()]}, opts)); u.begin(1, 0); u.run(1000); shut(u)
  u.deck[2].song = mine(); u.run(3000); u.deck[2].plays = true; u.run(ms); u.deck[2].plays = false; u.run(1000); return u }
const down = u => u.touchMixer(2, "Volume/Level", 0), across = u => { u.mixer["2Crossfader/SendRight"] = true; u.touchMixer(0, "x", 0.02) }
for (const [shut, open] of [[down, u => u.touchMixer(2, "Volume/Level", 1)], [across, u => u.touchMixer(0, "x", 0.5)]]) {
  const u = set(shut, 65000); open(u); u.until(x => x.root.scAm.phase === "mix"); assert.equal(u.deck[2].song.id, 50); assert.equal(u.said("press Track/NextTrack").length, 0)
}
// heard in the room for over a minute and then faded out, still playing: played
let u = set(u => {}, 1); u.deck[2].plays = true; u.run(70000); down(u); u.run(30000); u.deck[2].plays = false; u.run(1000)
assert.equal(u.root.scAmWasPlayed(2, u.root.scAmLook(2).song), true)
// to its very end in the headphones: over, whoever heard it
u = set(down, 1); u.cont = false; u.deck[2].pos = 190000; u.deck[2].plays = true; u.run(12000); assert.equal(u.deck[2].plays, false)
assert.equal(u.root.scAmWasPlayed(2, u.root.scAmLook(2).song), true)
// a player does not know the mixer's faders: a minute is played, as before
u = set(down, 65000, {player: true}); assert.equal(u.root.scAmWasPlayed(2, u.root.scAmLook(2).song), true)
""")

    def test_the_headphones_do_not_count_while_auto_mix_is_off_either(self):
        # Listened to for over a minute with the fader down, Auto Mix chosen after that: it counted as played, and the next song of the list was loaded over it.
        self.sim(self.LIST + """
const long = [song(1, 120, 400000), ...list.slice(1)], mine = () => song(50, 120, 300000, {cue: 2000})
const down = u => u.touchMixer(2, "Volume/Level", 0), up = u => u.touchMixer(2, "Volume/Level", 0.8)
const away = u => { u.mixer["2Crossfader/SendRight"] = true; u.touchMixer(0, "x", 0.02) }, back = u => u.touchMixer(0, "x", 0.5)
const set = (opts) => { const u = make(Object.assign({decks: 2, list: long, others: [mine()]}, opts)); u.root.scAutoMixOn = false; u.begin(1, 0); u.run(1000); return u }
const put = u => { u.load(2, u.mine = mine(), false); u.run(4000) }, play = (u, ms) => { u.deck[2].plays = true; u.run(ms) }, stop = u => { u.deck[2].plays = false; u.run(1000) }
const on = u => { u.root.scAutoMixOn = true; u.root.scAmSwitched(); u.run(1000) }, played = u => u.root.scAmWasPlayed(2, u.root.scAmLook(2).song)
for (const [shut, open] of [[down, up], [away, back]]) {
  const u = set(); shut(u); put(u); play(u, 65000); stop(u); open(u); on(u); assert.equal(played(u), false)
  u.until(x => x.starts.some(e => e[3] === "mix")); assert.deepEqual(u.starts.filter(e => e[3] === "mix")[0].slice(1), [2, 50, "mix"]); assert.equal(u.said("press Track/NextTrack").length, 0)
}
// chosen in the middle of it, and switched off and on again in the middle
let u = set(); down(u); put(u); play(u, 50000); on(u); u.run(20000); stop(u); assert.equal(played(u), false, "switched on meanwhile")
u = set(); down(u); put(u); on(u); play(u, 40000); u.root.scAutoMixOn = false; u.root.scAmSwitched(); u.run(40000); stop(u); on(u); assert.equal(played(u), false, "switched off meanwhile")
// How a DJ mixes by hand: started with the fader down, brought in, taken out again, stopped. The room has heard it: played, and its deck is free
u = set(); down(u); put(u); play(u, 10000); up(u); u.run(80000); down(u); u.run(5000); stop(u); on(u); assert.equal(played(u), true, "mixed by hand")
u = set(); away(u); put(u); play(u, 10000); back(u); u.run(80000); away(u); u.run(5000); stop(u); on(u); assert.equal(played(u), true, "by the crossfader")
// ... also when the fader was up for half a minute only and the rest was heard in the headphones: neither played nor new
u = set(); down(u); put(u); play(u, 50000); up(u); u.run(30000); down(u); u.run(2000); stop(u); on(u); assert.equal(played(u), false); assert.equal(u.root.scAmPrepared(2, u.root.scAmLook(2)), false)
""")
        page = PAGE.read_text()
        for deck in "1234":
            self.assertIn('Connections { target: root.scTr("/Engine/Mixer/Channel%s/Volume/Level"); ignoreUnknownSignals: true; function onValueChanged() { root.scAmFaderTold(%s) } }' % (deck, deck), page)

    def test_what_the_dj_starts_long_after_a_transition_is_not_stopped(self):
        # The old song had run to its end and Continue had no other one: for three minutes the next song on that deck was taken for a late one of Continue, and stopped.
        self.sim("""
const two = [song(1, 120, 80000), song(2, 124, 400000)], mine = () => song(50, 118, 90000)
const quietly = more => { const u = make({decks: 2, list: two, others: [mine()], loadMs: 100}); u.begin(1, 0); u.until(s => s.root.scAm.phase === "mix" && s.deck[1].pos > s.root.scAm.plan.toMs - 500); u.stall(2600)
  u.until(s => s.root.scAm.hush); u.until(s => !s.root.scAm.hush); u.run(more); return u }
for (const [more, theirs] of [[25000, true], [100000, true], [1000, false]]) {
  const u = quietly(more); u.load(1, mine(), true); u.run(1500)
  assert.equal(u.deck[1].plays, theirs, more + " ms later"); assert.equal(u.root.scAm.ours[1] === undefined, theirs)
}
""")
        # Continue had begun to load one, and it did not come (a stream that failed): what the DJ starts there a minute later is theirs, too.
        self.sim("""
const two = [song(1, 120, 80000), song(2, 124, 400000), song(3, 122, 90000, {loadMs: 1e9})], mine = () => song(50, 118, 90000)
for (const [fails, more, theirs] of [[4000, 40000, true], [25000, 40000, true], [25000, 1000, false]]) {
  const what = "failed after " + fails + " ms, " + more + " ms later", u = make({decks: 2, list: two, others: [mine()], loadMs: 100}); u.begin(1, 0)
  u.until(s => s.root.scAm.phase === "mix" && s.deck[1].pos > s.root.scAm.plan.toMs - 500); u.stall(2600); u.until(s => s.root.scAm.hush && s.deck[1].coming); u.run(fails)
  u.deck[1].coming = null; u.deck[1].song = null; if (theirs) u.until(s => !s.root.scAm.hush); u.run(more)
  u.load(1, mine(), true); u.run(2500); assert.equal(u.deck[1].plays, theirs, what)
}
""")
        # Continue is only slow: its song is held back as ever.
        self.sim(self.LIST + """
const u = make({decks: 2, list: list.map(s => Object.assign({}, s, {loadMs: s.id === 3 ? 30000 : 1000}))}); u.begin(1, 0)
u.until(s => s.root.scAm.phase === "mix" && s.deck[1].pos > s.root.scAm.plan.toMs - 500); u.stall(2600)
u.until(s => s.deck[1].song && s.deck[1].song.id === 3); u.run(2000); assert.equal(u.deck[1].plays, false); assert.equal(u.root.scAm.ours[1], u.root.scAmLook(1).song)
""")

    def test_a_channel_switched_to_line_takes_the_deck_away_at_once(self):
        # As with DVS: chosen before that, the deck was still faded and started, with a CD player on its channel.
        self.sim(self.LIST + """
for (const line of [1, 2]) for (const [from, to] of [[1, 2], [2, 1]]) for (const phase of ["load", "ready", "armed", "mix"]) {
  const what = "Line on Deck " + line + ", a transition from " + from + " to " + to + ", " + phase
  const u = make({decks: 2, list, syncMode: 2}); u.begin(from, 0); u.until(s => s.root.scAm.phase === phase && (phase !== "mix" || s.now - s.root.scAm.at > 1500) && (phase !== "armed" || s.syncMode.string === "Beat"))
  const n = {log: u.log.length, fades: u.fades.length}, was = [u.deck[1].plays, u.deck[2].plays]
  u.deck[line].line = true; u.cont = false; u.run(300)
  assert.equal(u.root.scAm.phase, "wait", what); assert.deepEqual([u.deck[1].plays, u.deck[2].plays], was, what); assert.deepEqual([u.deck[1].gain, u.deck[2].gain], [1, 1], what)
  assert.equal(u.syncMode.string, "Tempo", what); u.run(5000)
  assert.deepEqual(u.fades.slice(n.fades).filter(f => f[2] !== "free"), [], what)
  assert.deepEqual(u.log.slice(n.log).map(e => e[1]).filter(e => /^(play|stop|seek|press Track|press Unload)/.test(e)), [], what)
}
""")

    def test_a_song_the_dj_loads_in_the_last_moment_is_not_brought_in(self):
        # Between the deck's setting-up and the start nobody looked at what lies on it: PLAY was pressed on the DJ's own song, while it was still loading.
        self.sim(self.LIST + """
const mine = () => song(50, 118, 200000)
for (const loadMs of [300, 3000]) for (const at of [0, 400, 1100]) {
  const u = make({decks: 2, list, others: [mine()]}); u.begin(1, 0); u.until(s => s.root.scAm.phase === "armed"); u.run(at); const n = u.log.length
  u.load(2, Object.assign(mine(), {loadMs}), false); u.run(loadMs + 700); const what = loadMs + " ms, " + at + " ms into it"
  assert.deepEqual(u.log.slice(n).map(e => e[1]).filter(e => e.startsWith("play")), [], what); assert.equal(u.deck[2].plays, false, what)
  assert.equal(u.deck[2].song.id, 50, what); assert.deepEqual([u.deck[1].gain, u.deck[2].gain], [1, 1], what); assert.equal(u.deck[1].plays, true, what)
}
// taken off in that moment: Continue, as ever, and the deck is not left silent
const u = make({decks: 2, list}); u.begin(1, 0); u.until(s => s.root.scAm.phase === "armed"); u.run(400); u.deck[2].song = null; u.run(400)
assert.equal(u.root.scAm.phase, "wait"); assert.equal(u.deck[2].gain, 1); assert.deepEqual(u.said("play"), [])
""")

    def test_a_song_left_close_to_its_end_comes_in_from_its_cue_point(self):
        # The DJ had listened to how it ends: it came in from there and was over before the transition was.
        self.sim(self.LIST + """
const long = [song(1, 120, 120000), ...list.slice(1)], mine = () => song(50, 120, 200000, {cue: 2000})
for (const [left, from] of [[500, 2000], [12000, 2000], [60000, 140200]]) {
  const u = make({decks: 2, list: long, others: [mine()]}); u.begin(1, 0); u.run(1000); u.load(2, mine(), false); u.run(5000); u.deck[2].pos = 200000 - left + 130
  u.until(s => s.starts.length === 1); assert.deepEqual(u.starts[0].slice(1), [2, 50, "mix"]); assert.equal(Number(u.said("seek 2").pop().split(" ")[2]), from, left + " ms before its end")
  u.until(s => s.root.scAm.phase === "wait"); assert.equal(u.root.scAm.why, ""); assert.ok(u.deck[2].plays)
}
""")

    def test_a_slow_transition_needs_more_of_the_next_song(self):
        # At half its speed the old song needs twice the time for the same bars: what was left of the next one counted as enough, and it ended in the middle.
        self.sim(self.LIST + """
const long = [song(1, 120, 200000), ...list.slice(1)], mine = () => song(50, 60, 200000, {cue: 2000})
const u = make({decks: 2, list: long, range: 100, others: [mine()]}); u.root.scAutoMixBars = 16; u.begin(1, 0); u.deck[1].speed = u.deck[1].hand = 0.25; u.run(1000)
u.load(2, mine(), false); u.run(5000); u.deck[2].pos = 155000
u.until(s => s.starts.length === 1); assert.equal(Number(u.said("seek 2").pop().split(" ")[2]), 2000); u.until(s => s.root.scAm.phase === "wait"); assert.ok(u.deck[2].plays)
""")

    def test_a_crossfader_held_on_the_old_side_to_the_end_leaves_no_silence(self):
        # The old song was stopped at the end of the transition although nobody could hear the new one: silence, until the crossfader was moved.
        self.sim(self.LIST + """
const shut = u => { u.mixer["2Crossfader/SendRight"] = true; u.touchMixer(0, "x", 0.02) }, open = u => u.touchMixer(0, "x", 0.5)
const heard = u => u.deck.some((x, d) => x && x.plays && x.gain > 0.9 && u.root.scAmOpen(d))
for (const after of [0, 3000]) {
  const u = make({decks: 2, list}); u.begin(1, 0); u.until(s => s.root.scAm.phase === "mix"); u.run(after); shut(u); u.until(s => s.root.scAm.phase === "wait")
  assert.equal(u.root.scAm.why, "the crossfader is on the other side"); assert.deepEqual(u.said("stop"), [], "nothing is stopped"); u.run(100); assert.ok(heard(u), "the old song is back")
  let quiet = 0, most = 0; u.run(20000, s => { quiet = heard(s) ? 0 : quiet + 10; most = Math.max(most, quiet); return false })
  assert.ok(most < 2500, "no longer than Continue needs: " + most); assert.equal(u.deck[1].song.id, 3, "Continue goes on where it is heard"); assert.ok(u.deck[1].plays)
}
// a cut just at the end, or back in time: the transition as ever
for (const cut of [u => { u.until(s => s.now - s.root.scAm.at > s.root.scAm.ms - 400); shut(u) }, u => { u.run(1000); shut(u); u.run(3000); open(u) }]) {
  const u = make({decks: 2, list}); u.begin(1, 0); u.until(s => s.root.scAm.phase === "mix"); cut(u)
  u.until(s => s.root.scAm.phase === "wait"); assert.equal(u.root.scAm.why, ""); assert.deepEqual(u.said("stop"), ["stop 1"])
}
""")

    def test_a_hand_on_the_pitch_fader_right_after_a_mix_keeps_its_tempo(self):
        # The way back began a second after the mix and noted the tempo only then: what the DJ had set meanwhile was where it began, and it went back.
        self.sim("""
const list = [song(1, 120, 80000), song(2, 126, 200000), song(3, 118, 90000)]
for (const lit of [false, true]) for (const after of [0, 100, 500, 900]) {
  const u = make({decks: 2, list}); u.root.scAutoMixReturnBars = 2; u.begin(1, 0); if (lit) u.deck[2].sync = "BeatOrBarSync"
  u.until(s => s.root.scAm.glide); u.run(after); u.deck[2].hand = u.deck[2].speed = 0.7; const theirs = u.bpm(2); u.run(8000)
  assert.equal(u.bpm(2), theirs, after + " ms after the mix" + (lit ? ", SYNC lit" : "")); assert.equal(u.root.scAm.glide, null); assert.deepEqual(Object.keys(u.root.scAm.ways), [])
}
// while the old song is being stopped
const u = make({decks: 2, list}); u.root.scAutoMixReturnBars = 2; u.begin(1, 0); u.until(s => s.root.scAm.phase === "close"); u.deck[2].hand = u.deck[2].speed = 0.7; u.run(8000)
assert.equal(u.deck[2].speed, 0.7)
// hands off: back as ever
const v = make({decks: 2, list}); v.root.scAutoMixReturnBars = 2; v.begin(1, 0); v.until(s => s.root.scAm.glide); v.run(8000); assert.equal(v.deck[2].speed, 0.5)
""")

    def test_a_mix_that_is_broken_off_leaves_the_waiting_deck_at_its_own_tempo(self):
        # Paused just before the mix: SYNC was taken off, and the song that waited started by hand at the other one's 100 BPM, the range still at 50 %.
        self.sim(self.FAR + """
const armed = (range, after, more, opts) => { const u = go(range, more, opts); u.until(s => s.root.scAm.phase === "armed" && s.deck[2].sync === "BeatOrBarSync"); u.run(after); return u }
const own = (u, speed, what) => { u.run(2500); assert.equal(u.root.scAm.phase, "wait", what); assert.ok(!u.deck[2].plays, what)
  assert.equal(u.deck[2].sync, "Off", what); assert.equal(u.deck[2].speed, speed, what); assert.equal(u.deck[2].range, 8, what) }
const by_hand = (u, speed, what) => { u.deck[2].plays = true; u.run(500); assert.ok(Math.abs(u.bpm(2) - 126 * (1 + (speed - 0.5) * 0.16)) < 1e-6, what + ": " + u.bpm(2)) }
for (const after of [0, 100, 600]) {
  let u = armed(50, after); u.deck[1].plays = false; own(u, 0.5, "paused " + after + " ms after SYNC"); by_hand(u, 0.5, "PLAY")
  u = armed(50, after); u.root.scAutoMixOn = false; u.root.scAmSwitched(); own(u, 0.5, "switched off " + after + " ms after SYNC")
  assert.equal(u.deck[2].song, null) // ours is taken off again
}
// the unit's Sync Mode on Tempo, and a pitch of the DJ's own on the deck that waited
let u = armed(50, 100, null, {syncMode: 2}); u.deck[1].plays = false; own(u, 0.5, "Sync Mode Tempo")
u = armed(50, 100, x => { x.deck[2].speed = x.deck[2].hand = 0.5625 }); u.deck[1].plays = false; own(u, 0.5625, "their own +1 %"); by_hand(u, 0.5625, "their own +1 %")
// their hand on that pitch fader, on our next song: theirs
u = armed(50, 300); u.deck[2].speed = u.deck[2].hand = 0.4; u.run(100); u.deck[1].plays = false; u.run(2500); assert.equal(u.deck[2].speed, 0.4)
// SYNC follows the other deck's pitch fader meanwhile: still SYNC's, and the deck's own tempo comes back
u = armed(50, 100); u.deck[2].speed = u.deck[2].hand = 0.5 + (101 / 126 - 1); u.deck[1].speed = u.deck[1].hand = 0.5 + 1 / 16; u.run(200); u.deck[1].plays = false; own(u, 0.5, "it followed")
// it plays already: no jump in what is heard
u = armed(50, 100); const at = u.bpm(2); u.deck[2].plays = true; u.run(2500); assert.equal(u.root.scAm.phase, "wait"); assert.ok(Math.abs(u.bpm(2) - at) < 1e-6)
""")

    def test_a_tempo_set_by_hand_after_a_wide_mix_stays_when_the_next_song_is_loaded(self):
        # The way back stepped aside for the hand, and the DJ's range came back with the pitch from before the mix all the same.
        self.sim(self.FAR + """
const next = u => { u.deck[2].plays = false; u.run(500); u.deck[2].song = list[2]; u.deck[2].pos = 0; u.run(1000) }
const stays = (u, what) => { next(u); assert.equal(u.deck[2].speed, 0.65, what); assert.equal(u.deck[2].range, 50, what)
  u.deck[2].plays = true; u.run(500); assert.ok(Math.abs(u.bpm(2) - 140.3) < 0.01, what + ": " + u.bpm(2))
  // back within their own range by hand: the range is theirs again, and the tempo stays
  u.deck[2].speed = u.deck[2].hand = 0.52; u.run(1000); assert.equal(u.deck[2].range, 8, what); assert.ok(Math.abs(u.bpm(2) - 122 * 1.02) < 0.01, what) }
const set = u => { u.deck[2].speed = u.deck[2].hand = 0.65; u.run(500) }
// paused on the way back
let u = go(50); u.until(s => s.root.scAm.glide && s.root.scAm.glide.from >= 0); u.run(1000); u.deck[2].plays = false; u.run(500); set(u); stays(u, "paused")
// on the way back, the song playing
u = go(50); u.until(s => s.root.scAm.glide && s.root.scAm.glide.from >= 0); u.run(1000); set(u); stays(u, "on the way back")
// right after the mix, before the way back has begun
u = go(50); u.until(s => s.root.scAm.glide); u.run(300); set(u); stays(u, "right after the mix")
// Back to Own BPM off
u = go(50, x => { x.root.scAutoMixReturn = false }); u.until(s => s.starts.length === 1 && s.root.scAm.phase === "wait"); u.run(5000); set(u); stays(u, "way back off")
// with the pitch fader, the mix is taken over
u = go(50); u.until(s => s.root.scAm.phase === "mix"); u.run(2000); set(u); u.deck[1].plays = false; u.run(500); assert.equal(u.root.scAm.phase, "wait"); stays(u, "taken over")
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
                            ("Auto Mix Style", "root.scContinueMode === 2 && root.scAutoMixSync"), ("Back to Own BPM", "root.scContinueMode === 2 && root.scAutoMixSync")):
            row = page[page.index('text: "%s"' % text):]
            self.assertEqual(re.search(r"visible: (.*)", row).group(1), shown, text)
        words = {ln.split("\t")[0]: ln.rstrip("\n").split("\t") for ln in (HERE.parent / "ui-mod/i18n.tsv").read_text(encoding="utf-8").splitlines()}
        for text in ["Continue", "Auto Mix", "Off", "Auto", "2 Bars", "4 Bars", "8 Bars", "16 Bars", "Auto Mix in Time", "Auto Mix Length", "Auto Mix Style", "Fade", "EQ", "Back to Own BPM"] + \
                re.findall(r'"((?:Automix DJ|The next song)[^"]+)"', page):
            self.assertEqual(len([w for w in words.get(text, []) if w]), 4, text)

    def test_the_requests_have_their_addresses(self):
        page = bp.share_requests(PAGE.read_text(encoding="utf-8"))
        self.assertNotIn("new XMLHttpRequest()", page)
        self.assertIn('"http://127.0.0.1:8080/v1/enginex/automix/fade?', page, "answered from memory: it must never wait behind a slow stick")
        self.assertIn('"%s?bars=' % bp.OWN_ADDRESS["automix/song"].rstrip("/") if bp.OWN_ADDRESS["automix/song"].endswith("song") else '"%sautomix/song?bars=' % bp.OWN_ADDRESS["automix/song"], page)


if __name__ == "__main__":
    unittest.main()
