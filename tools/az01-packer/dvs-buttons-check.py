"""A DJ's buttons on a deck that a control record drives, with Key Lock off and on (#333), in the real Engine.

    [SBX_ONLY=play|loops|songs|two] SBX_ASK=tools/az01-packer/dvs-buttons-check.py tools/az01-packer/dvs-sandbox.sh <dir> serato_2a

Whatever a DJ does with a button while the record turns has the same result with Key Lock on as with Key Lock off, which is how it always was. Engine treats a deck
that plays by itself differently from one that a hand holds: "Lock Playing Deck" (Profile, Safety; on in a new profile) refuses it a new song, CUE goes back instead of
setting the cue, a hot cue goes on instead of being held, and one that is neither played nor held is not calculated at all. Every button is pressed by itself, on
a deck whose record runs and has kept the key for a while; then both ways are compared. A deck that plays by itself stays locked.
"""
import json
import os
import time

import numpy as np
from dvs_ask import MICS, beats, steady

LOCK = "/Client/Preferences/Profile/Application/LockPlayingDeck"
DEMO = """(function () { const b = Planck.librarianController.browserSourceControllerPtr(), m = b.availableSourceModel()
    for (let i = 0; i < m.rowCount(); i++) for (let r = 256; r < 260; r++) if (String(m.data(m.index(i, 0), r)) === "Demo Tracks") { b.select(m.index(i, 0)); return true } return false })()"""
MAY = "(function () { const a = Planck.librarianController.trackLoadArbitrator; return a.canLoad(a.deckToFlag(%d)) !== 0 })()"  # Engine's own answer for LOAD
SPEED, NEAR = 1.04, 0.3  # s: when a question is answered varies by that much on a busy host


def place(s):
    """How far the track is from its record, and where it is, s; and when that was."""
    return s["pos"] / 1000 - (s["dvs"]["rec"] / 1000 if s["dvs"] and s["dvs"]["rec"] > 0 else 0), s["pos"] / 1000, s["at"] / 1000


class Moved:
    """What a press did to the place of the track: by how much against the record, and where it would have been without the time since the press. A beat jump is
    the same by the first, a hot cue by the second: how long after the start of a round a button is pressed is the host's affair, and so is how often a loop
    goes round before the next press."""
    def __init__(self, before, after, loop=0.0):
        self.by, self.loop = after[0] - before[0], loop
        self.to = self.by + before[1]

    def near(self, other):
        if not isinstance(other, Moved):
            return False
        by, to = self.by - other.by, self.to - other.to
        return min(abs(by - self.loop * round(by / self.loop) if self.loop else by), abs(to)) < NEAR

    def __repr__(self):
        return "by %+.2f s to %.1f s" % (self.by, self.to)


class Deck:
    def __init__(self, ask, d):
        self.ask, self.d, self.p = ask, d, "/Engine/Deck%d" % d
        self.first = self.last = None  # the place of the track at the first press since the start of a button, and at the last one

    def do(self, code):
        """Where the track is and the press in one go: between two questions a busy host lets half a second pass."""
        self.last = place(self.ask.js("(function () { const s = look(%d); %s; return s })()" % (self.d, code)))
        self.first = self.first or self.last

    def set(self, what, v):
        self.do('tr("%s/%s").state = %s' % (self.p, what, "true" if v else "false"))

    def press(self, what, hold=0.0):
        if hold:
            self.set(what, True); time.sleep(hold); self.set(what, False)
        else:
            self.do('press("%s/%s")' % (self.p, what))

    def put(self, name):
        self.ask.js('tr("/Client/Librarian/AddToDatabaseAndLoadToDeck%d").url = "file:///data/music/%s.wav"' % (self.d, name))

    def has(self, name="", seconds=30):
        code = 'opt("%s/Track/SongLoaded").state && opt("%s/Track/SongAnalyzed").state && String(opt("%s/Track/FileName").string).indexOf("%s") >= 0' % (self.p, self.p, self.p, name)
        try:
            return bool(self.ask.until(code, seconds))
        except RuntimeError:
            return False

    def name(self):
        return self.ask.js('opt("%s/Track/SongLoaded").state ? String(opt("%s/Track/FileName").string) : ""' % (self.p, self.p))

    def place(self):
        return place(self.ask.state(self.d))

    def look(self):
        """PLAY as it is and as its button stands, loop, SYNC, SLIP; how fast the track goes (None: it goes round a loop); its place."""
        rows = []
        for _ in range(10):
            s = self.ask.state(self.d); rows.append((s["pos"] / 1000, s["at"] / 1000, (s["dvs"] or {}).get("rec")))
            time.sleep(0.12)
        b = rows[-1]; t = np.array([r[1] for r in rows])
        v = float(np.polyfit(t - t[0], [r[0] for r in rows], 1)[0])
        if not s["loop"] and abs(v) > 0.05 and abs(v - SPEED) > 0.075:  # what it saw: is it the song, or a page that answered late?
            self.ask.say("     a look that says %.2f: %s" % (v, ", ".join("%.2f s: song %.2f, record %s" % (r[1] - t[0], r[0], "-" if r[2] is None else "%.2f" % (r[2] / 1000)) for r in rows)))
        slip = self.ask.js('!!(opt("%s/Track/SlipModeActive") || {}).state' % self.p)
        place = (b[0] - b[2] / 1000, b[0]) if b[2] and b[2] > 0 else None
        return [bool(s["play"]), bool(self.ask.js('!!opt("%s/Play").state' % self.p)), s["loop"], str(s["sync"]), slip,
                None if s["loop"] else v, place]


def near(a, b, by):
    if isinstance(a, Moved):
        return a.near(b)
    return a == b if a is None or b is None or isinstance(a, bool) else abs(a - b) < by


def same(a, b):
    """The same, but for what a busy host makes of it. [what the press said, the deck after it]"""
    (said, x), (says, y) = a, b
    if (said is None) != (says is None) or said and (len(said) != len(says) or not all(near(m, n, NEAR) if not isinstance(m, str) else m == n for m, n in zip(said, says))):
        return False
    return len(x) == len(y) and x[:5] == y[:5] and (len(x) < 6 or near(x[5], y[5], 0.08)) and (len(x) < 7 or near(x[6], y[6], NEAR))


def show(v):
    if isinstance(v, (list, tuple)):
        return "[%s]" % ", ".join(show(x) for x in v)
    return "%.2f" % v if isinstance(v, float) else str(v)


def play_buttons(ask, k, new):
    """name: (what to do, what to undo). new: the number of a hot cue that is not there yet"""
    toggle = lambda: ask.js('(function () { const t = tr("%s/Play"); t.state = !t.state })()' % k.p)
    def held(what, seconds):
        def f():
            k.set(what, True); was = k.last; time.sleep(seconds); now = k.place(); play = bool(ask.state(k.d)["play"]); k.set(what, False); time.sleep(0.4)
            return [play, Moved(was, now)]
        return f
    return {
        "PLAY": (toggle, None), "PLAY on, and off": (lambda: (toggle(), time.sleep(1.0), toggle()) and None, None),
        "PLAY on and off at once": (lambda: (toggle(), time.sleep(0.05), toggle()) and None, None),
        "CUE, a short press": (held("Track/CueAction", 0.1), None), "CUE, held and let go": (held("Track/CueAction", 1.2), None),
        "a hot cue is set": (lambda: (k.press("Track/QuickCue%d" % new), time.sleep(0.3)) and [ask.js('!!opt("%s/Track/QuickCue%dExists").state' % (k.p, new))], None),
        "a hot cue, a short press": (held("Track/QuickCue1", 0.1), None), "a hot cue, held and let go": (held("Track/QuickCue1", 1.2), None),
        "PLAY, then a hot cue": (lambda: (toggle(), time.sleep(0.3)) and held("Track/QuickCue1", 0.1)(), None),
        "PLAY, then CUE": (lambda: (toggle(), time.sleep(0.3)) and held("Track/CueAction", 0.2)(), None),
    }


def loop_buttons(ask, k, o):
    def pad(view, n, hold):
        def f():
            ask.js('tr("%s/Pads/View").string = "%s"' % (k.p, view)); time.sleep(0.3)
            k.set("Pads/Pad%d/Action" % n, True); was = k.last; time.sleep(hold); loops = ask.state(k.d)["loop"]; k.set("Pads/Pad%d/Action" % n, False); time.sleep(0.4)
            now = k.place()
            if view == "ROLL":  # it leaves the song where it would have been (#506)
                ask.check(abs(now[0] - was[0]) < NEAR, "a loop roll by pad %d for %.1f s: the song is %+.2f s from where it would have been" % (n, hold, now[0] - was[0]))
            return [str(ask.js('String(opt("%s/Pads/View").string)' % k.p)), loops, Moved(was, now)]
        return f
    out = {
        "beat jump forward": (lambda: k.press("Track/BeatJump/JumpForward"), None), "beat jump back": (lambda: k.press("Track/BeatJump/JumpBack"), None),
        "LOOP IN and OUT": (lambda: (k.press("Track/LoopIn"), time.sleep(1.0), k.press("Track/LoopOut"), time.sleep(0.4)) and None, lambda: k.set("Track/LoopEnableState", False)),
        "a loop, and out of it": (lambda: (k.press("Track/AutoLoopEnable"), time.sleep(1.2), k.press("Track/AutoLoopEnable"), time.sleep(0.4)) and None, lambda: k.set("Track/LoopEnableState", False)),
        "auto loop": (lambda: k.press("Track/AutoLoopEnable"), lambda: k.set("Track/LoopEnableState", False)),
        "SLIP on": (lambda: k.set("Track/SlipMode", True), lambda: k.set("Track/SlipMode", False)),
        "SLIP, a hot cue, SLIP off": (lambda: (k.set("Track/SlipMode", True), time.sleep(0.8), setattr(k, "first", None), k.press("Track/QuickCue1", 0.5), time.sleep(0.4), k.set("Track/SlipMode", False)) and None, None),
        "SYNC to a deck that plays": (lambda: (o.set("Play", True), time.sleep(1.0), k.press("Sync"), time.sleep(1.0)) and None, lambda: (k.press("UnSync"), o.set("Play", False))),
        "SYNC on and off": (lambda: (o.set("Play", True), time.sleep(1.0), k.press("Sync"), time.sleep(0.8), k.press("UnSync"), o.set("Play", False)) and None, None),
        "the fader": (lambda: ask.js('tr("%s/Speed").value = 0.8' % k.p), lambda: ask.js('tr("%s/Speed").value = 0.5' % k.p)),
    }
    def stays(name, before, what, after):
        """With all this the song is afterwards where it would have been without it (#506)."""
        def f():
            before(); was = k.place(); what(); time.sleep(0.5); now = k.place(); after(); k.first = None
            ask.check(abs(now[0] - was[0]) < NEAR - 0.1, "%s: the song is %+.2f s from where it would have been" % (name, now[0] - was[0]))
        return f, None
    slip = lambda on: (k.set("Track/SlipMode", on), time.sleep(0.5))
    for name, button, hold in (("SLIP, PLAY on and off", "Play", 0.8), ("SLIP, CUE held", "Track/CueAction", 1.0)):
        out[name] = stays(name, lambda: slip(True), lambda button=button, hold=hold: k.press(button, hold), lambda: slip(False))
    out["SYNC, a loop roll of 8 s"] = stays("SYNC, a loop roll of 8 s", lambda: (o.set("Play", True), time.sleep(1.0), k.press("Sync"), time.sleep(1.0), ask.js('tr("%s/Pads/View").string = "ROLL"' % k.p)),
                                            lambda: k.press("Pads/Pad5/Action", 8.0), lambda: (k.press("UnSync"), o.set("Play", False), time.sleep(0.5)))
    out["loop roll, a pad held and let go"] = (pad("ROLL", 5, 1.5), None)
    out["loop roll, a short press"] = (pad("ROLL", 3, 0.2), None)
    out["a hot cue by its pad"] = (pad("CUES", 1, 0.2), None)
    return out


SONGS = ("Engine lets a song in", "LOAD", "LOAD, the next one", "a tap on a song", "the same song once more", "Instant Double", "a tap after it", "the deck is emptied",
         "a song on the empty deck", "the end of the song")  # where a new song begins is Engine's own affair


def song_buttons(ask, k, o):
    def load(row):
        """The LOAD button, with this row of the list chosen. Returns whether another song came in."""
        was = k.name()
        ask.js('tr("/GUI/ShowBrowseView").state = true; tr("/Client/Librarian/Collection/CurrentIndex").unnormalized = %d' % row); time.sleep(0.4)
        ask.js('press("/Client/Librarian/LoadToDeck%d")' % k.d); time.sleep(2.0)
        return [k.name() not in (was, ""), k.has("", 20)]
    def double():
        ask.js('tr("%s/Track/SetSongPosition").value = 0.4; tr("%s/Play").state = true' % (o.p, o.p)); time.sleep(0.6)
        k.press("InstantDouble/Sync"); time.sleep(1.5)
        got = [k.has("two", 20)]; o.set("Play", False)
        return got
    def tap(name):
        def do():
            was = ask.state(k.d)["pos"] if name in k.name() else 0
            k.put(name); k.has(name)
            if was > 1000:  # the same song: its name is there before Engine has loaded it anew, and the look at its speed came in the middle of that
                ask.until("look(%d).pos < %d" % (k.d, was - 500), 20)
            return [k.has(name, 1)]
        return do
    def layer():
        """The other layer on this side of the unit, and back again."""
        go = """(function (a, b) { const q = opt("/GUI/Decks/Deck/ActiveDeck")
            if (q) { q.string = String(b); return [q.string === String(b)] }
            const t = tr("/GUI/Decks/ActiveDecks"), e = Array.from(t.entries).map(function (x) { return String(x) === String(a) ? String(b) : String(x) }); t.entries = e
            return [Array.from(t.entries).map(String).indexOf(String(b)) >= 0] })(%d, %d)"""
        there = ask.js(go % (k.d, k.d + 2)); time.sleep(1.0); back = ask.js(go % (k.d + 2, k.d))
        if not all(there + back):
            ask.say("     NOT RUN: the other layer, Engine did not change it", there, back)
        return there + back
    def end():
        ask.seek(k.d, 177); time.sleep(4.5)
        return [178 < ask.state(k.d)["pos"] / 1000 < 181]
    return {
        "Engine lets a song in": (lambda: [ask.js(MAY % k.d)], None), "LOAD": (lambda: load(0), None), "LOAD, the next one": (lambda: load(1), None),
        "a tap on a song": (tap("one"), None), "the same song once more": (tap("one"), None), "Instant Double": (double, None), "a tap after it": (tap("one"), None),
        "the deck is emptied": (lambda: (k.press("Track/Unload"), time.sleep(1.0)) and [k.name()], lambda: (k.put("one"), k.has("one"))), "a song on the empty deck": (tap("two"), None),
        "the other layer and back": (layer, None), "the end of the song": (end, lambda: ask.seek(k.d, 60)),
    }


def one_round(ask, k, o, group, lock):
    """Every button of a group, one after the other, each from the same start: [what the press said, the deck half a second later]."""
    k.put("one"); assert k.has("one", 90)
    k.set("Track/KeyLock", lock)
    ask.seek(k.d, 60); time.sleep(0.3)
    todo = play_buttons(ask, k, 3 if lock else 2) if group == "play" else loop_buttons(ask, k, o) if group == "loops" else song_buttons(ask, k, o)
    ask.record("serato_2a", [(40.0, steady(SPEED, 20 + 16 * len(todo)))]); ask.start(); ask.at(3.0)
    out = {"the record alone": [None, k.look()[:6]]}
    for name, (do, undo) in todo.items():
        k.first, was = None, k.place(); said = do(); said = said if isinstance(said, list) else None; time.sleep(0.5); now = k.look()
        out[name] = [said, now[:6] + [None if now[2] or now[6] is None or name in SONGS or "roll" in name else Moved(k.first or was, now[6], loop=2.0 if name == "a loop, and out of it" else 0.0)]]
        if undo:
            undo()
        k.set("Play", False)
        if name not in SONGS or name == "the end of the song":
            ask.seek(k.d, 60)
        time.sleep(1.4)  # the key is held again
    out["at the end"] = [None, k.look()[:6]]
    ask.stop(3.0)
    out["the record is gone"] = [None, k.look()[:4]]
    return out


def two_decks(ask, a, b):
    """Two records, Key Lock on both: a button of one deck does nothing to the other."""
    a.put("one"); b.put("two"); assert a.has("one", 90) and b.has("two", 90)
    ask.settings(dvs_deck1="auto", dvs_deck2="auto", dvs_start1=0, dvs_start2=0)
    a.set("Track/KeyLock", True); b.set("Track/KeyLock", True)
    ask.record("traktor_a", [(50.0, steady(0.97, 110))], "/tmp/dvs-pair3.wav"); ask.record("serato_2a", [(50.0, steady(SPEED, 110))]); ask.start(); ask.at(5.0)
    was, apart = (a.look(), b.look()), lambda x: x[6] and x[6][0]  # None: its record was not heard in that moment
    ask.check(all(x[0] is False and abs(x[5] - v) < 0.035 for x, v in zip(sorted(was, key=lambda x: -x[5]), (SPEED, 0.97))), "two records: %s" % show(was))
    for name, do in (("PLAY on and off", lambda: (a.set("Play", True), time.sleep(0.5), a.set("Play", False))), ("CUE", lambda: a.press("Track/CueAction", 0.3)), ("another song", lambda: (a.put("two"), a.has("two")))):
        do(); time.sleep(0.8); now = a.look(), b.look()
        ask.check(same([None, now[1][:6] + [apart(now[1])]], [None, was[1][:6] + [apart(was[1])]]) and abs(now[0][5] - was[0][5]) < 0.06 and not now[0][0], "%s on one deck: both go on with their records: %s" % (name, show(now)))
    # What goes on underneath belongs to one deck: a loop roll and, with SLIP on, a held hot cue. Afterwards both songs are where they would have been (#506).
    ask.js('tr("%s/Pads/View").string = "ROLL"' % a.p); a.set("Track/SlipMode", True); a.press("Track/QuickCue1"); time.sleep(1.5)  # the new song has no hot cue yet: this sets it
    for name, what in (("a loop roll", "Pads/Pad5/Action"), ("SLIP, a held hot cue", "Track/QuickCue1")):
        was = a.place(), b.place(); a.set(what, True); time.sleep(1.3); under = [ask.js('!!(opt("%s/Track/SlipModeActive") || {}).state' % x.p) for x in (a, b)]; a.set(what, False); time.sleep(0.5); now = a.place(), b.place()
        ask.check(under == [True, False] and all(abs(x[0] - y[0]) < NEAR for x, y in zip(was, now)), "%s on one deck: both songs are where they would have been: %s" % (name, show([y[0] - x[0] for x, y in zip(was, now)])))
    ask.stop(3.0)


def run(ask):
    k, o, only = Deck(ask, ask.deck), Deck(ask, 1 if ask.deck != 1 else 2), os.environ.get("SBX_ONLY", "")
    for name, bpm in (("one", 120), ("two", 126)):
        beats(ask.root + "/data/music/%s.wav" % name, bpm, 180)
    o.put("two"); assert o.has("two", 90)
    ask.say("     a new profile: Lock Playing Deck is", ask.js('opt("%s").string' % LOCK)); ask.js('tr("%s").string = "On"' % LOCK)
    ask.check(ask.js(DEMO), "the demo tracks are in the list")
    ask.until("Planck.librarianController.currentCollectionController.collectionModel.rowCount() >= 2", 30)
    k.put("one"); assert k.has("one", 90)
    ask.seek(k.d, 20); time.sleep(0.5); k.press("Track/QuickCue1"); time.sleep(0.5)  # it is not there yet: this sets it, and the song keeps it
    ask.check(ask.js('!!opt("%s/Track/QuickCue1Exists").state' % k.p), "a hot cue at 20 s"); k.set("Play", False)
    for group in ("play", "loops", "songs"):
        if only and only != group:
            continue
        off, on = one_round(ask, k, o, group, False), one_round(ask, k, o, group, True)
        for name in off:
            ask.check(same(off[name], on[name]), "%-26s Key Lock off %s, on %s" % (name, show(off[name]), show(on[name])))
        if group == "songs":
            ask.check(all(on[n][0][0] for n in ("Engine lets a song in", "LOAD", "LOAD, the next one", "a tap on a song", "Instant Double")), "a new song comes onto a deck whose record runs, with Lock Playing Deck and Key Lock on")
            k.put("one"); k.has("one"); ask.seek(k.d, 40); k.set("Play", True); time.sleep(1.0); was = k.name()
            ask.js('tr("/Client/Librarian/Collection/CurrentIndex").unnormalized = 0; press("/Client/Librarian/LoadToDeck%d")' % k.d); time.sleep(2.0)
            ask.check(not ask.js(MAY % k.d) and k.name() == was and ask.state(k.d)["play"], "a deck that plays by itself keeps its song when LOAD is pressed")
            k.set("Play", False)
    if only in ("", "two") and ask.board in ("JC11", "JC11S", *MICS):
        two_decks(ask, k, o)
