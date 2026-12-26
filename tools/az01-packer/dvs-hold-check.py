"""A hand holds the control record at the first beat, for as long as it likes, and lets go: is the first beat whole? By the sound of the real Engine (#506, discussion 565).

    [HOLD=first|quick|long|load|runs|spin|slip|creep] [SBX_KEYLOCK=1] SBX_NO_DRAW=1 SBX_REC_S=260 SBX_REC=/tmp/feel.rec SBX_ASK=tools/az01-packer/dvs-hold-check.py \\
        tools/az01-packer/dvs-sandbox.sh <dir> serato_2a

The song is one tone on both channels, a quarter turn apart, that rises by 10 Hz with every second: its angle says where the song is at every sample, and its pitch which second
that is. A hand draws the record back to where the track begins (Track start 10 s), holds it, and lets go; it is up to speed after 30 to 300 ms, as the slipmat takes it along.
For each start:
  shift     how far the song is beside its record afterwards, against before the hand came: a cue sticker is wrong by that much from then on
  squeezed  how much of the song was played faster than the record went (the deck came late and hurried after it): that much of the first beat is not what it should be
  right     how long after the hand let go the song is where it belongs, for good
first: at the first beat, held for 0.5 to 10 s. quick: three of them. long: for 60 s. load: another song is loaded while the hand holds. runs: another song is loaded while the record runs: how
long is it silent? spin: held right after a spin back. creep: the hand moves the record a little
while it holds, as real hands do. slip: SLIP is on, and the song has to go on where it would have been without the hand.
"""
import os
import threading
import time
import wave

import numpy as np
from dvs_ask import RATE, UP, record_clock, steady

KEYLOCK = os.environ.get("SBX_KEYLOCK") == "1"
LEAD, BASE, RISE, BEAT = 10.0, 300.0, 5.0, 10.1  # s of the record: where the track begins, and where the hand holds it; the tone at the beginning, Hz; Hz a second, twice that
PART, PROFILE = os.environ.get("HOLD") or "first", os.environ.get("HOLD_RECORD") or "serato_2a"
MOST = {"shift": 2.0, "squeezed": 4.0, "right": 30.0, "silent": 5.0}  # ms; a spin back at six times the speed costs the deck some more, held or not


def song(path, seconds=150):
    x = np.arange(int(seconds * RATE)) / RATE
    a = 2 * np.pi * (BASE * x + RISE * x * x); size = 13000 * (0.45 + 0.55 * np.exp(-(x % 0.5) / 0.06))  # 120 BPM, so that Engine has beats to count
    with wave.open(path, "wb") as w:
        w.setnchannels(2); w.setsampwidth(2); w.setframerate(RATE); w.writeframes(np.stack([size * np.cos(a), size * np.sin(a)], 1).round().astype("<i2").tobytes())


def place_of(turns):
    """Where the song is, s, when its tone has made so many turns since the beginning."""
    return (np.sqrt(np.maximum(BASE * BASE + 4 * RISE * turns, 0.0)) - BASE) / (2 * RISE)


def go(up):
    """A hand lets go: up to speed in so many s."""
    n = int(up * RATE)
    return (np.arange(n) + 0.5) / n if n else np.zeros(0)


def stop(seconds=0.04):
    n = int(seconds * RATE)
    return 1 - (np.arange(n) + 0.5) / n


def way(distance, seconds):
    """A hand moves the record by so many s of it and holds it there."""
    n = int(seconds * RATE); v = np.sin(np.pi * (np.arange(n) + 0.5) / n) ** 2
    return v * (distance * RATE / v.sum())


class Plan:
    def __init__(self, start):
        self.v, self.start, self.cases, self.does, self.hand = [], start, [], [], None

    def now(self):
        return sum(map(len, self.v)) / RATE

    def place(self):
        return self.start + sum(x.sum() for x in self.v) / RATE

    def add(self, *v):
        self.v += v

    def hold(self, name, seconds, up, run=1.6, to=BEAT, back=0.6, **more):
        """Stopped, drawn back to `to`, held, let go."""
        a = self.now(); self.add(stop())
        if to is not None:
            self.add(way(to - self.place(), back))
        for at, what in more.pop("does", ()):
            self.does.append((self.now() + at, what))
        self.add(more.pop("held", None) if "held" in more else steady(0, seconds))
        b = self.now(); self.add(go(up), steady(1, run)); self.cases.append(dict(name=name, a=a, b=b, up=up, end=self.now(), **more))


def plan(hand):
    p = Plan(LEAD - 1.0); p.hand = hand; p.add(steady(1, 3.0))
    name = lambda s, up: "held %4.1f s, up to speed in %3.0f ms" % (s, up * 1000)
    if PART == "quick":
        for s, up in ((0.5, 0.15), (3, 0.15), (3, 0.03)):
            p.hold(name(s, up), s, up)
    elif PART == "first":
        for s, up in ((0.5, 0.15), (0.5, 0.03), (3, 0.03), (3, 0.08), (3, 0.15), (3, 0.3), (10, 0.15), (10, 0.08)):
            p.hold(name(s, up), s, up)
    elif PART == "long":
        for s, up in ((0.5, 0.15), (60, 0.15)):
            p.hold(name(s, up), s, up)
    elif PART == "load":
        for s, up in ((4.5, 0.15), (4.5, 0.08), (8, 0.15), (8, 0.03)):
            p.hold("another song, " + name(s, up), s, up, load=True, does=((0.8 if s < 5 else 3.0, hand.other),))
    elif PART == "spin":
        for s, up in ((0.5, 0.15), (3, 0.15), (3, 0.08), (10, 0.15)):
            a = p.now(); p.add(steady(1, 1.0), stop(), way(LEAD + 0.5 - p.place(), 0.7)) # up to six times as fast as it plays
            p.hold("after a spin back, " + name(s, up), s, up, back=0.12)
            p.cases[-1]["a"] = a + 1.0
    elif PART == "runs":
        for n in range(5):
            p.does.append((p.now(), hand.other)); p.add(steady(1, 3.7))
    elif PART == "creep":
        for s, up in ((6, 0.15), (12, 0.15), (12, 0.08)):  # 3 ms to and fro every second or so, and a small slide now and then
            rng = np.random.default_rng(int(s * 100 + up * 1000)); held = [steady(0, 2.6)]
            while sum(map(len, held)) < s * RATE:
                d = float(rng.uniform(0.0005, 0.006)); held += [way(d, 0.09), steady(0, float(rng.uniform(0.2, 1.2))), way(-d, 0.07), steady(0, float(rng.uniform(0.3, 1.6)))]
            held.append(steady(0, 0.6))
            p.hold("moved a little, " + name(s, up), s, up, held=np.concatenate(held))
    elif PART == "slip":
        for s, up in ((1, 0.15), (3, 0.15), (10, 0.15), (10, 0.08), (30, 0.15)):
            p.hold("SLIP, " + name(s, up), s, up, to=None, run=3.0, slip=True)
    p.add(steady(1, 0.5))
    return p


class Hand:
    def __init__(self, ask):
        self.ask, self.p, self.n = ask, "/Engine/Deck%d" % ask.deck, 0
        self.asked = []

    def other(self):
        self.n += 1; self.asked.append(self.ask.heard())
        self.ask.js('tr("/Client/Librarian/AddToDatabaseAndLoadToDeck%d").url = "file:///data/music/hold-%d.wav"' % (self.ask.deck, self.n % 2))


def beside(seen):
    """How far the song is beside its record, s, by Engine's place and the decoder's: one number for each time the record runs (more than half a second at its own speed)."""
    out, run, last = [], [], None
    for pos, at, _, pitch, _, wall in seen:
        if np.isnan(at) or not 0.97 < pitch < 1.03:
            continue
        if last is not None and wall - last > 300:
            out.append(run); run = []
        run.append(pos - at); last = wall
    return [float(np.median(r[len(r) // 3:])) for r in out + [run] if len(r) > 15]


def judge(ask, p, rec, rate, clock, seen):
    """rec: what came out, (L, R). clock: from s of the output to s of the record."""
    z = rec[:, 0] + 1j * rec[:, 1]; level = np.abs(z); loud = 0.12 * np.percentile(level, 90)
    turn = np.concatenate([[0.0], np.angle(z[1:] * np.conj(z[:-1])) / (2 * np.pi)])  # turns a sample
    t = clock(np.arange(len(z)) / rate); lay = p.start + np.concatenate([[0.0], np.cumsum(np.concatenate(p.v))]) / RATE
    record = lambda s: np.interp(np.asarray(s) * RATE, np.arange(len(lay)), lay)
    at = lambda s: int(np.searchsorted(t, s))

    def where(a, b):
        """The song's place at sample a of a stretch in which it runs at one speed: by its pitch, and then by its angle."""
        n = np.arange(b - a); c = np.polyfit(n / rate, np.cumsum(turn[a:b]), 2)
        # d/dt of BASE x + RISE x x at the speed v: v (BASE + 2 RISE x); v from how fast it rises
        hz = 2 * c[0] * 0.0 + c[1]; x = (hz - BASE) / (2 * RISE)  # the records of this check run at one speed exactly
        want = np.angle(z[a]) / (2 * np.pi); turns = BASE * x + RISE * x * x
        turns += want - turns - round(want - turns)
        return turns

    def follow(a, turns, b):
        """The song's place at every sample from a to b (b may lie before a), as long as it is heard."""
        if b >= a:
            return place_of(turns + np.concatenate([[0.0], np.cumsum(turn[a + 1:b])]))
        back = np.cumsum(turn[a:b:-1]); return place_of(turns - np.concatenate([[0.0], back]))[::-1]

    if PART == "runs":
        for i, a in enumerate(p.hand.asked):
            end = p.hand.asked[i + 1] if i + 1 < len(p.hand.asked) else a + 3.4
            on = np.nonzero(level[at(a):at(end)] > loud)[0]; quiet = np.diff(on)  # the old song, a gap, the new one from its beginning
            gap = 1000 * float(quiet.max()) / rate if len(quiet) else 1e4
            ask.check(gap < 600, "another song while the record runs: silent for %.0f ms (with the time that Engine needs to load it)" % gap)
        return
    late, rows = None, []
    for c in p.cases:
        r = {}
        steady_a, steady_b = at(c["b"] + c["up"] + 0.55), at(c["end"] - 0.05)
        mid = steady_a; turns = where(mid, min(steady_b, mid + int(0.6 * rate)))
        first = at(c["b"] - 0.02); x = follow(mid, turns, first); s = t[first + 1:first + 1 + len(x)] if len(x) else t[:0]
        n = min(len(x), len(s)); x, s = x[:n], s[:n]
        heard = level[first + 1:first + 1 + n] > loud
        r["x"], r["t"], r["heard"] = x, s, heard
        before = at(c["a"] - 0.5)
        r["before"] = float(place_of(where(before, at(c["a"] - 0.03))) - record(t[before])) if not c.get("load") else None
        r["after"] = float(place_of(turns) - record(t[mid]))
        rows.append((c, r))
    # how late the output is behind the record, from the starts that the hand held for less than two seconds: there the deck never left its record
    def misfit(delay, c, r):
        m = r["heard"] & (r["t"] < c["b"] + c["up"] + 0.5); e = r["x"] - (record(r["t"] - delay) + r["after"] + delay)
        return float(np.sqrt(np.mean(e[m] ** 2))) if m.any() else 1.0
    delays = np.arange(-0.005, 0.06, 0.00025); quick = [(c, r) for c, r in rows if "held  0.5" in c["name"]] or rows
    late = float(np.median([delays[int(np.argmin([misfit(d, c, r) for d in delays]))] for c, r in quick]))
    ask.say("     the output is %.1f ms behind the record" % (late * 1000))
    for c, r in rows:
        x, s, heard = r["x"], r["t"], r["heard"]
        if c.get("slip"):  # the song has to have gone on at the record's speed in all of that time
            stood = (c["end"] - c["a"]) - float(record(c["end"]) - record(c["a"])); r["shift"] = 1000 * (r["after"] - r["before"] - stood)
            ask.check(abs(r["shift"]) < 30, "%s: the song is %+.0f ms from where it would have been" % (c["name"], r["shift"]))
            continue
        want = record(s - late) + r["after"] + late
        r["shift"] = 1000 * (r["after"] - (r["before"] if r["before"] is not None else -float(record(c["b"])) - late)) # another song: it began where the record stood
        k = max(1, int(0.001 * rate)); m = len(x) - k
        dx, dr = x[k:] - x[:m], record(s[k:] - late) - record(s[:m] - late)  # in a millisecond
        fast = heard[:m] & (dx > 1.3 * dr + 0.00005)
        r["squeezed"] = 1000 * float((dx[fast] / k).sum())
        bad = np.nonzero(heard & (np.abs(x - want) > 0.001))[0]
        r["right"] = 1000 * float(s[bad[-1]] - late - c["b"]) if len(bad) else 0.0
        f = np.nonzero(heard & (s > c["b"]))[0]; r["sound"] = 1000 * float(s[f[0]] - late - c["b"]) if len(f) else -1.0
        # So much of the beat is not heard at all: what is right and not hurried can still be missing. The song can rest a moment before its own beginning (it came to its record a
        # little late, on a busy host): then there is nothing to hear until it gets there.
        silent = 1000 * (float(record(c["b"] + r["sound"] / 1000) - record(c["b"])) + min(0.0, float(record(c["b"])) + r["after"] + late)) if len(f) else 1e4
        ok = r["squeezed"] < MOST["squeezed"] and silent < MOST["silent"] and (KEYLOCK or abs(r["shift"]) < MOST["shift"] * (15 if PART == "spin" else 1) and r["right"] < MOST["right"] + 250 * c["up"])
        ask.check(ok, "%s: shift %+6.1f ms, squeezed %5.1f ms, right after %4.0f ms (first sound after %3.0f ms, the record had gone %.1f ms by then)" % (
            c["name"], r["shift"], r["squeezed"], r["right"], r["sound"], silent))
        if not ok:
            for t, what in ask.notes:
                if c["b"] - 0.6 < t < c["b"] + 0.8:
                    ask.say("         %+5.0f ms from the start: %s" % (1000 * (t - c["b"]), what))
    if KEYLOCK:  # the stretched sound is made of pieces that overlap: its angle does not say where the song is, to some 0.08 s, held or not. This ruler is good to 0.02 s
        by = 1000 * np.array(beside(seen)); ask.check(len(by) > len(p.cases) and by.max() - by.min() < 25, "with Key Lock, by Engine's own place: the song is beside its record by %s ms" % " ".join("%.1f" % b for b in by))
    return rows, late


def run(ask):
    d, p, hand = ask.deck, "/Engine/Deck%d" % ask.deck, Hand(ask)
    for n in ("hold-1.wav", "hold-0.wav") if PART in ("load", "runs") else ("hold-0.wav",):
        song(ask.root + "/data/music/" + n)
        ask.js('tr("/Client/Librarian/AddToDatabaseAndLoadToDeck%d").url = "file:///data/music/%s"' % (d, n)); time.sleep(1.0)
        ask.until('opt("%s/Track/SongLoaded").state && opt("%s/Track/SongAnalyzed").state && ms(%d, "TrackLength") > 1000' % (p, p, d), 90)
    ask.js('tr("%s/Track/KeyLock").state = %s; tr("%s/Speed").value = 0.5; tr("%s/Track/SlipMode").state = %s' % (p, "true" if os.environ.get("SBX_KEYLOCK") == "1" else "false", p, p, "true" if PART == "slip" else "false"))
    ask.js('tr("%s/Play").state = false' % p); ask.seek(d, 0); time.sleep(0.5)
    e = plan(hand); v = np.concatenate(e.v)
    ask.record(PROFILE, [(e.start, v), (UP, 1.0)])
    ask.js("""fz = []; [%d].forEach(n => { const p = "/Engine/Deck" + n, note = (t, w, f) => { const s = t[w]; if (s) s.connect(() => fz.push([Date.now(), f(t)])) }
        note(tr(p + "/ExternalScratchWheelTouch"), "stateChanged", t => "the page's touch: " + t.state); note(tr(p + "/Track/SetSongPosition"), "valueChanged", t => "a jump to " + Math.round(t.value * ms(n, "TrackLength")) + " ms")
        note(tr(p + "/PlayState"), "stateChanged", t => "plays: " + t.state); note(tr("/GUI/Scripted/EngineXRecordHolds" + n), "stateChanged", t => "a record holds the deck: " + t.state) }); 1""" % d)
    told, over = [], threading.Event()

    def listen():
        while not over.is_set():
            told.append((time.time(), ask.heard())); time.sleep(0.004)
    ask.js("watch(%d)" % d); ask.start(); threading.Thread(target=listen, daemon=True).start()
    for at, what in sorted(e.does, key=lambda x: x[0]):
        ask.at(at, 200); what()
    ask.at(len(v) / RATE + 0.3, 300)
    for _ in range(600):  # the recording is written when the whole record has been heard
        if os.path.exists(ask.root + "/tmp/feel.rec") and os.path.getsize(ask.root + "/tmp/feel.rec"):
            break
        time.sleep(0.1)
    time.sleep(1.0); over.set(); rows = ask.js("watchEnd()"); wall = np.array(told); ask.notes = [(float(np.interp(t / 1000, wall[:, 0], wall[:, 1])), w) for t, w in ask.js("fz")]; ask.stop(1.0)
    last = None
    for r in rows:  # and what the service said: where the needle is, and how often one was put down
        if (r[2], r[1] is None) != last:
            last = (r[2], r[1] is None); ask.notes.append((float(np.interp(r[5] / 1000, wall[:, 0], wall[:, 1])), "needle %d, %s, the song at %.0f ms" % (r[2], "not read" if r[1] is None else "read at %.0f ms" % (1000 * r[1]), 1000 * r[0])))
    ask.notes.sort()
    seen = np.array([[x if x is not None else np.nan for x in r] for r in rows], float); np.save(ask.work + "/hold-rows.npy", seen)
    np.save(ask.work + "/hold-plan.npy", v)
    rec = np.fromfile(ask.root + "/tmp/feel.rec", "<i4").reshape(-1, 2) / 2.0 ** 31; rate = ask.input_rate()
    clock = record_clock(ask.root + "/tmp/feel.rec.idx", rate)
    ask.say("%s, %s, Key Lock %s: %.1f s, the host moved the clock by %.0f ms" % (PART, PROFILE, "on" if os.environ.get("SBX_KEYLOCK") == "1" else "off", len(rec) / rate, clock.moved * 1000))
    judge(ask, e, rec, rate, clock, seen)


if __name__ == "__main__":  # once more from the files of an earlier run: HOLD=first python3 dvs-hold-check.py <work dir>
    import sys

    class Say:
        def say(self, *w): print(*w)
        def check(self, ok, w): print("ok  " if ok else "FAIL", w); return ok
        deck, notes = 1, []
    work = sys.argv[1]; out = np.fromfile(work + "/feel.rec", "<i4").reshape(-1, 2) / 2.0 ** 31
    judge(Say(), plan(Hand(Say())), out, RATE, record_clock(work + "/feel.rec.idx", RATE), np.load(work + "/hold-rows.npy"))
