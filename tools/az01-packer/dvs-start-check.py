"""Track start (#506) in the real Engine, by the sound at its output: the track begins where the record is so many seconds in, and before that nothing is heard.

    START=grid  SBX_REC_S=620 SBX_LIMIT=1200 SBX_REC=/tmp/feel.rec SBX_ASK=tools/az01-packer/dvs-start-check.py tools/az01-packer/dvs-sandbox.sh <dir> serato_2a
    START=hands SBX_REC_S=200 ... the same
    START=place SBX_REC_S=200 ... the same
    START=slides SBX_REC_S=120 ... the same: only a needle that slides over the beginning of the track and back, eight times

grid: every choice from 0 to 30 s with the needle put down in seven places, after 0.3 to 5 s in the hand, on a deck that stands or plays by itself. hands: the needle slides
along the first grooves, hops, a hand stops the record, turns it back or pushes it while the track waits; PLAY, a hot cue and another song meanwhile; and the first beat is
scrubbed, back over the beginning, as ever. place: a needle whose first second nobody can read, before second N and further in, and PLAY meanwhile; DVS off and on again with
the track at its beginning; a deck that played by itself; and a record that a hand holds at the first beat and lets go: the track runs on at once (dvs-hold-check.py measures how whole that first beat is, also after two seconds, when the deck was the DJ's again). SBX_KEYLOCK=1 and SBX_SLIP=1: the same with Key Lock and with SLIP.
The song has a tick at its very first moment and then every quarter of a second, and the pitch of each is part of a code: a second of the output says where the song is.
"""
import importlib.util
import os
import threading
import time
import wave

import numpy as np
from dvs_ask import RATE, UP, record_clock, steady

spec = importlib.util.spec_from_file_location("slip", os.path.join(os.path.dirname(os.path.abspath(__file__)), "dvs-slip-check.py"))
slip = importlib.util.module_from_spec(spec); spec.loader.exec_module(slip)

CHOICES, NEEDLES, LIFTS = (10, 0, 5, 15, 20, 30), (4, 1, 8, 12, 18, 25, 35), (0.3, 1.0, 2.6, 5.0)
LATE = 0.35  # s: how late a very busy host (load 20 on 4 CPUs) carries a needle to the deck; about 0.05 s on an idle one


def song(path, seconds):
    slip.song(path, seconds)
    with wave.open(path) as w:
        pcm = np.frombuffer(w.readframes(w.getnframes()), "<i2").reshape(-1, 2).copy()
    n = int(0.012 * RATE)
    pcm[:n, 0] = (15000 * np.sin(2 * np.pi * slip.LOW * slip.STEP ** slip.CODE[0] * np.arange(n) / RATE) * np.minimum(1, np.arange(n)[::-1] / 200)).astype("<i2")
    with wave.open(path, "wb") as w:
        w.setnchannels(2); w.setsampwidth(2); w.setframerate(RATE); w.writeframes(pcm.tobytes())


class Evening:
    """What is done with the record, one after the other; and what the DJ does at the deck meanwhile."""
    def __init__(self):
        self.moves, self.t, self.does, self.cases, self.unread = [], 0.0, [], [], []

    def up(self, seconds):
        self.moves.append((UP, seconds)); self.t += seconds

    def down(self, start, *speeds):
        """Returns when the needle came down, and where the record is at every sample from then on."""
        v = np.concatenate(speeds); at = self.t
        self.moves.append((start, v)); self.t += len(v) / RATE
        return at, start + np.cumsum(v) / RATE

    def do(self, after, what):
        """after: seconds from here."""
        self.does.append((self.t + after, what))

    def case(self, name, begins, at, place, **more):
        """The track begins where the record is `begins` seconds in. at, place: from down()."""
        self.cases.append(dict(name=name, begins=begins, at=at, place=place, **more))


def grid(e, act, deck):
    n = 0
    for choice in CHOICES:
        if n:
            e.do(0.1, lambda c=choice: act.choose(c)); e.up(11.0)
        for p in NEEDLES:
            lift = LIFTS[(n + n // 7) % 4] if n % 7 else 0.0; plays = lift == 5.0 and n % 2 == 1
            if plays:
                e.do(3.0, act.play)
            if lift:
                e.up(lift)
            at, place = e.down(p, steady(1, max(choice - p, 0) + 2.2))
            e.case("%2d s, needle at %2d s, %s%s" % (choice, p, "%.1f s in the hand" % lift if lift else "a new choice" if n else "the first record of the evening", ", the deck played by itself" if plays else ""), choice, at, place, plays=plays)
            n += 1


def hands(e, act, deck):
    e.down(40, steady(1, 2)); e.up(1.0)
    for slides in ((8.8, 10.6, 6.1, 5.4, 4.3, 3.3), (3.2, 2.8, 1.5, 3.9)):
        for p in slides[:-1]:
            at, place = e.down(p, steady(1, 0.7))
            if p < 9:
                e.case("it slides, %.1f s for a moment" % p, 10, at, place)
        at, place = e.down(slides[-1], steady(1, 12.2 - slides[-1])); e.case("and stays at %.1f s" % slides[-1], 10, at, place); e.up(1.0)
    at, place = e.down(5, steady(1, 1), steady(0, 3), steady(1, 6)); e.case("a hand stops the record for 3 s", 10, at, place); e.up(1.0)
    at, place = e.down(5, steady(1, 1), steady(-1, 1.5), steady(3, 1), steady(1, 4.7)); e.case("turned back and pushed on", 10, at, place); e.up(0.5)
    e.down(4, steady(1, 1)); at, place = e.down(3.2, steady(1, 9)); e.case("a groove skipped while it waits", 10, at, place); e.up(1.0)
    at, place = e.down(8, steady(1, 3.2), steady(-1, 2.4), steady(1, 4)); e.case("the first beat scrubbed, back over the beginning", 10, at, place, back=(3.2, 5.6)); e.up(1.0)
    e.do(2.0, act.play); at, place = e.down(3, steady(1, 5)); e.case("PLAY after two seconds: at once", None, at, place, after=2.0, place0=0.0); e.up(1.0)
    e.do(2.0, act.cue); at, place = e.down(3, steady(1, 5)); e.case("a hot cue after two seconds: at once", None, at, place, after=2.0, place0=20.0); e.up(3.0)
    e.do(1.5, act.other); at, place = e.down(2, steady(1, 10.5)); e.case("another song meanwhile: it waits as well", 10, at, place, load=1.5); e.up(1.0)


def slides(e, act, deck):
    """The needle slides over the place where the track begins, and back before it: the track has begun by then, and waits again."""
    e.down(40, steady(1, 2)); e.up(1.0)
    for n in range(8):
        for p in (8.8, 10.6, 6.1):
            at, place = e.down(p, steady(1, 0.7))
        at, place = e.down(7.3, steady(1, 4.4)); e.case("%d. it slides over the beginning and back, and stays at 7.3 s" % (n + 1), 10, at, place); e.up(1.0 if n % 2 else 3.0)


def places(e, act, deck):
    e.down(40, steady(1, 2))
    for start, seconds, begins in ((3, 1.0, 10), (8, 0.3, 10), (30, 1.0, 10)):
        e.do(2.7, act.beginning); e.up(3.6); e.unread.append((e.t, seconds))  # a new song, or back to the start of this one
        at, where = e.down(start, steady(1, max(begins - start, 0) + 3.2)); e.case("nobody can read the first %.1f s, needle at %d s" % (seconds, start), begins, at, where, unread=seconds)
    e.do(2.7, act.beginning); e.up(3.6); e.unread.append((e.t, 1.5)); e.do(0.7, act.play)
    at, where = e.down(3, steady(1, 5)); e.case("the same, and PLAY after 0.7 s: at once", None, at, where, after=0.7, place0=0.0)
    for start, paused in ((6.5, False), (4, True)):  # with SLIP on the song goes on underneath a pause, and must not come up there
        e.do(2.4, act.play)
        if paused:
            e.do(3.4, act.beginning)
        e.up(4.4)
        at, where = e.down(start, steady(1, 13.2 - start)); e.case("the deck played by itself%s, needle at %.1f s" % (", PAUSE and back to the start" if paused else "", start), 10, at, where)
    e.do(0.1, act.off); e.do(3.0, act.play); e.up(9.0); e.do(-1.0, act.beginning); e.do(0.3, lambda: act.choose(30))
    at, where = e.down(1, steady(1, 32)); e.case("DVS on again, 30 s chosen, the record on its way", 30, at, where); e.do(0.1, lambda: act.choose(10)); e.up(11.0)
    for stands in (1.0, 3.0, 6.0):
        at, where = e.down(9, steady(1, 1.4), steady(0, stands), steady(1, 3)); e.case("a hand holds it at the first beat for %.0f s and lets go" % stands, 10, at, where, stood=(1.4, 1.4 + stands)); e.up(2.6)


def unreadable(ask, spans):
    """The tone of the record goes on there, and what is written into its loudness is gone: as a worn or dirty groove."""
    path, rate = ask.root + "/tmp/dvs-scenario.wav", ask.input_rate()
    with wave.open(path) as w:
        pcm = np.frombuffer(w.readframes(w.getnframes()), "<i2").reshape(-1, 2).astype(float)
    for at, seconds in spans:
        a, b = int(at * rate), int((at + seconds) * rate); x = pcm[a:b]; size = np.maximum(np.hypot(x[:, 0], x[:, 1]), 1.0)
        pcm[a:b] = x * (np.median(size) / size)[:, None]
    with wave.open(path + ".new", "wb") as w:
        w.setnchannels(2); w.setsampwidth(2); w.setframerate(RATE); w.writeframes(np.clip(np.rint(pcm), -32768, 32767).astype("<i2").tobytes())
    os.rename(path + ".new", path)


class Hand:
    def __init__(self, ask, mode):
        self.ask, self.d, self.mode, self.p = ask, ask.deck, mode, "/Engine/Deck%d" % ask.deck

    def choose(self, seconds):
        self.ask.settings(**{"dvs_deck%d" % self.d: self.mode, "dvs_start%d" % self.d: seconds})
        self.ask.say("     Track start %d s, chosen when the unit had heard %.1f s" % (seconds, self.ask.heard()))

    def off(self):
        self.ask.settings(**{"dvs_start%d" % self.d: 10})
        self.ask.say("     DVS off when the unit had heard %.1f s" % self.ask.heard())

    def beginning(self):
        self.ask.js('tr("%s/Play").state = false' % self.p); self.ask.seek(self.d, 0)

    def play(self):
        self.ask.js('tr("%s/Play").state = true' % self.p)

    def cue(self):
        self.ask.js('press("%s/Track/QuickCue1")' % self.p)

    def other(self):
        self.ask.js('tr("/Client/Librarian/AddToDatabaseAndLoadToDeck%d").url = "file:///data/music/start-b.wav"' % self.d)


def first_place(heard, where, behind, a, b):
    """The same as slip.apart(), for the one or two ticks of the first beat: the song is within a tenth of a second of its place."""
    off = [k * slip.TICK - (where(t) - behind) for t, c in heard if a - 0.05 < t < b for k in [round((where(t) - behind) / slip.TICK)] if 0 <= k and slip.CODE[k] == c]
    return float(np.median(off)) if off else float("nan")


def run(ask):
    d, p, part = ask.deck, "/Engine/Deck%d" % ask.deck, os.environ.get("START") or "grid"
    mode = next(line.strip().split("=")[1] for line in open(ask.conf) if line.startswith("dvs_deck%d=" % d))
    hand = Hand(ask, mode)
    e = Evening(); {"grid": grid, "hands": hands, "place": places, "slides": slides}[part](e, hand, d)
    lock = os.environ.get("SBX_KEYLOCK") == "1"
    for name in ("start-b.wav", "start-a.wav") if part == "hands" else ("start-a.wav",):
        song(ask.root + "/data/music/" + name, 90)
        ask.js('tr("/Client/Librarian/AddToDatabaseAndLoadToDeck%d").url = "file:///data/music/%s"' % (d, name)); time.sleep(1.0)
        ask.until('opt("%s/Track/SongLoaded").state && opt("%s/Track/SongAnalyzed").state && ms(%d, "TrackLength") > 1000' % (p, p, d), 90)
    ask.js('tr("%s/Track/KeyLock").state = %s; tr("%s/Speed").value = 0.5' % (p, "true" if lock else "false", p))
    if part == "hands":
        ask.seek(d, 20); time.sleep(0.4); hand.cue(); time.sleep(0.4)
        ask.check(ask.js('!!opt("%s/Track/QuickCue1Exists").state' % p), "a hot cue at 20 s")
    ask.js('tr("%s/Play").state = false' % p); ask.seek(d, 0); time.sleep(0.5)
    hand.choose(CHOICES[0])
    ask.record("serato_2a", e.moves + [(UP, 1.0)])
    if e.unread:
        unreadable(ask, e.unread)
    ask.js("""fz = {starts: [], waits: []}; [%d].forEach(n => { const t = tr("/Engine/Deck" + n + "/ExternalScratchWheelTouch"); t.stateChanged.connect(() => { const st = pack()["scDvsAt"][n], q = pack()["scDvsSnap"][n]
        if (!st || !q) return; const pos = ms(n, "TrackPosition")
        if (t.state) fz.starts.push([Date.now(), st.recMs, Date.now() - st.placeAt, q.locked ? q.positionMs : -1])
        else { const was = [st.needleApart, st.needleIs.map(x => Math.round(x)).join("/"), st.trip ? 1 : 0, q.needleMs, q.needleSkipMs || 0]; Qt.callLater(() => fz.waits.push([Date.now(), st.wait, pos].concat(was))) } }) }); 1""" % d)
    told, over = [], threading.Event()

    def listen():
        while not over.is_set():
            told.append((time.time(), ask.heard())); time.sleep(0.004)
    ask.js("watch(%d)" % d); ask.start(); threading.Thread(target=listen, daemon=True).start()
    for at, what in sorted(e.does, key=lambda x: x[0]):
        ask.at(at, 200); what()
        if ask.heard() > at + (10.0 if part == "grid" and what is not hand.play else 1.0):
            ask.say("     (the host was slow: asked for at %.1f s, done at %.1f s)" % (at, ask.heard()))
    ask.at(e.t + 0.3, 200)
    for _ in range(600):  # the recording is written when the whole record has been heard
        if os.path.exists(ask.root + "/tmp/feel.rec") and os.path.getsize(ask.root + "/tmp/feel.rec"):
            break
        time.sleep(0.1)
    time.sleep(1.0); over.set(); rows = ask.js("watchEnd()"); notes = ask.js("fz"); ask.stop(1.0)

    rec = np.fromfile(ask.root + "/tmp/feel.rec", "<i4").reshape(-1, 2)[:, 0] / 2.0 ** 31
    rate = ask.input_rate(); clock = record_clock(ask.root + "/tmp/feel.rec.idx", rate); back = lambda t: t - (float(clock(t)) - t)  # s of the output for s of the record
    heard, full = [(float(clock(t)), c) for t, c in slip.ticks(rec, rate, 1.0)], np.percentile(np.abs(rec), 99.9)
    ask.say("heard %.1f s, %d ticks, the host moved the clock by %.0f ms, Key Lock %s, SLIP %s" % (len(rec) / rate, len(heard), clock.moved * 1000, "on" if lock else "off", "on" if os.environ.get("SBX_SLIP") == "1" else "off"))
    # What the page believed when it let the track go on: where the record was, against where it was in truth, and how old its last reading was.
    wall = np.array(told) if len(told) else np.zeros((0, 2)); beliefs = [(float(np.interp(b[0] / 1000, wall[:, 0], wall[:, 1])), b[1], b[2], b[3]) for b in notes["starts"]] if len(wall) else []
    for c in e.cases:
        for t, rec_ms, age, src in beliefs:
            if c["at"] < t < c["at"] + len(c["place"]) / RATE and rec_ms >= 0:
                truth = 1000 * float(np.interp((t - c["at"]) * RATE, np.arange(len(c["place"])), c["place"]))
                ask.say("     %s: at %.2f s the page takes the deck and has the record at %.0f ms, it is at %.0f (%+.0f); its last reading is %.0f ms old, and the service's own word was %.0f" % (c["name"], t - c["at"], rec_ms, truth, rec_ms - truth, age, src))
    for b in notes["waits"] if part == "slides" and len(wall) else []:
        ask.say("     at %.2f s the track is let go of and waits for %.0f ms; the song was at %.0f, the needle at %.0f, a skip of %.0f; before that the song belonged %.0f behind (%s)%s" % (float(np.interp(b[0] / 1000, wall[:, 0], wall[:, 1])), b[1], b[2], b[6], b[7], -(b[3] or 0), b[4], ", on its way there" if b[5] else ""))
    sound = lambda a, b: rec[max(0, int(back(a) * rate)):max(0, int(back(b) * rate))]
    worst = 0.0
    for c in e.cases:
        at, place, begins = c["at"], c["place"], c["begins"]; end = len(place) / RATE
        where = lambda t, at=at, place=place: float(np.interp((t - at) * RATE, np.arange(len(place)), place))  # the record at t
        loud = np.nonzero(np.abs(sound(at, at + end - 0.05)) > 0.02 * full)[0] / rate
        if begins is None:
            goes = c["after"]
        else:
            there = np.nonzero(place >= begins)[0]; goes = there[0] / RATE if len(there) else end
        behind = begins if begins is not None else 3 + c["after"] - c["place0"]
        rest = loud[loud < min(goes, 0.8)] if goes > 0.02 else loud[:0]  # what is still heard of before, until the deck stands
        rest = rest.max() if len(rest) else 0.0
        early = loud[(loud > min(0.8, goes)) & (loud < goes - 0.03)]
        ok, words = len(early) == 0 and rest < LATE, "silence"
        if goes > 0.02:
            words += " after %.0f ms" % (rest * 1000) if rest else ""
            if len(early):
                words = "NO SILENCE, sound at %.2f s" % early[0]
        else:
            words = "at once"
        if goes < end - 1.0:
            first = loud[loud >= goes - 0.03]; first = first[0] - goes if len(first) else 99.0
            a, b = at + goes + (0.02 if goes > 0.02 else LATE + c.get("unread", 0.0)), at + (c["back"][0] if "back" in c else end) - 0.02
            if "stood" in c:
                a = at + c["stood"][1] + 0.05
            off = slip.apart(heard, lambda t: where(t) - behind, a, b)
            ok = ok and abs(first) < LATE + (c.get("unread", 0.0) if goes < 0.02 else 0.0) and off[1] >= min(3, off[2]) and off[2] >= 3 and abs(off[0]) < LATE and off[2] <= off[1] + 1
            words += ", due at %.2f s, first sound %+.0f ms from that, then %+.0f ms from its place (ticks %d of %d)" % (goes, first * 1000, off[0] * 1000, off[1], off[2])
            worst = max(worst, abs(off[0]))
            if goes > 0.02 and off[1]:  # from its very first moment: nothing of the beginning is missing
                ok = ok and first < 0.05 + max(0.0, -off[0]); words += "" if first < 0.05 + max(0.0, -off[0]) else ", THE BEGINNING IS MISSING"
        if "stood" in c:  # the ticks before the hand came, and after it let go: nothing lost
            lost = (off[0] - first_place(heard, where, behind, at + goes + 0.02, at + c["stood"][0])) * 1000
            ok = ok and abs(lost) < 80; words += "; the hand cost %+.0f ms" % lost
        if "back" in c:
            t0, t1 = at + c["back"][0], at + c["back"][1]
            would = 2 * (t1 - t0) if os.environ.get("SBX_SLIP") == "1" else 0.0  # with SLIP the song is where it would be if no hand had been
            off = slip.apart(heard, lambda t: where(t) - behind + would, t1 + 1.5, at + end)
            low = [r[0] for r in rows if r[1] is not None and r[0] < 0]
            ok = ok and off[1] >= 3 and abs(off[0]) < LATE and bool(low); words += "; then back to %.2f s before the beginning, and on again%s %+.0f ms (ticks %d of %d)" % (-min(low) if low else 0, " as if no hand had been" if would else "", off[0] * 1000, off[1], off[2])
        ask.check(ok, "%s: %s" % (c["name"], words))
    ask.say("     farthest from its place: %.0f ms" % (worst * 1000))
