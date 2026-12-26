"""SLIP and loop rolls on a deck that a control record drives (#506: "with SLIP on nothing goes on underneath"), by the sound at the output of the real Engine.

    [SBX_SPEED=1.08] [SBX_KEYLOCK=1] [SBX_SLIDER=0.7] SBX_REC_S=170 SBX_REC=/tmp/feel.rec SBX_ASK=tools/az01-packer/dvs-slip-check.py tools/az01-packer/dvs-sandbox.sh <dir> serato_2a

The song has a tick every quarter of a second, and the pitch of each tick is part of a code: a second of the output says where the song is, to a millisecond. After a loop roll,
and with SLIP on after a held hot cue and a scratch, the song has to be where it would be if nothing had been. First the deck does all of it while it plays by itself: what it
does then is the yardstick, also for what SLIP does not do (a loop). Then the same with a record, which swings as a real one does, and all eight loop rolls; a hand
scratches it, holds it, pushes it at the edge. With SLIP off a scratch leaves the song with the record, as always. Then the record is taken away while SLIP is on: the
deck stands, and nothing goes on. At last, with SLIP on, the needle comes down elsewhere: nothing takes the song back from there.
"""
import os
import time
import wave

import numpy as np
from dvs_ask import RATE, UP, beats, ramp, turning

LEAD = 10.0  # s of a control vinyl before the track begins
TICK, LOW, STEP, TONES = 0.25, 900.0, 1.25, 10
CODE = np.random.default_rng(506).integers(0, TONES, 2000)
ALONE, SPEED = 47.0, float(os.environ.get("SBX_SPEED") or 1.0)  # s that the deck plays by itself; the record's speed
SLIDER = float(os.environ.get("SBX_SLIDER") or 0.5)  # where the deck's own speed slider stands while the record drives it; 0.5: its middle
ROLLS, SLIP = ALONE + 5.0, ALONE + 47.6  # when the loop rolls begin, and when SLIP is on
HANDS, END = {"scratch": ALONE + 68.0, "hold": ALONE + 75.0, "push": ALONE + 81.0, "plain": ALONE + 87.0}, ALONE + 94.0  # when a hand is on the record; when the record is lifted


def song(path, seconds=240):
    """The code on the left, a beat on the right so that Engine finds the tempo."""
    beats(path, 120, seconds)
    with wave.open(path) as w:
        pcm = np.frombuffer(w.readframes(w.getnframes()), "<i2").reshape(-1, 2).copy()
    n = int(0.012 * RATE); left = np.zeros(len(pcm))
    for k in range(1, int(seconds / TICK) - 1):
        i = int(round(k * TICK * RATE)) - n // 2
        left[i:i + n] = 15000 * np.sin(2 * np.pi * LOW * STEP ** CODE[k] * np.arange(n) / RATE) * np.hanning(n)
    pcm[:, 0] = left.astype("<i2")
    with wave.open(path, "wb") as w:
        w.setnchannels(2); w.setsampwidth(2); w.setframerate(RATE); w.writeframes(pcm.tobytes())


def ticks(x, rate, pitch):
    """[(s, which of the tones)] of every tick in x."""
    k = int(rate * 0.006); env = np.convolve(np.abs(x), np.hanning(k) / np.hanning(k).sum(), "same"); high = 0.35 * np.percentile(env, 99.7)
    out, i = [], 0
    while i < len(x):
        if env[i] < high:
            i += 8; continue
        j = i + int(np.argmax(env[i:i + int(0.02 * rate)])); g = np.arange(max(0, j - 2 * k), min(len(x), j + 2 * k)); c = float((g * env[g] ** 2).sum() / (env[g] ** 2).sum())
        s = x[max(0, j - k):j + k]; f = np.abs(np.fft.rfft(s * np.hanning(len(s)), 8192)); hz = (int(np.argmax(f[8:])) + 8) * rate / 8192 / pitch
        out.append((c / rate, int(round(np.log(hz / LOW) / np.log(STEP))))); i = j + int(0.03 * rate)
    return out


def apart(heard, place, a, b):
    """How far the song is ahead of `place` between a and b (s), by the code; ticks that say so, of how many; and how far they lie from each other, ms."""
    seen = [(place(t), c) for t, c in heard if a < t < b]
    best = (0, 0.0, 0.0)
    for p, c in seen[:4]:
        for k in np.nonzero(CODE == c)[0]:
            at = k * TICK - p; off = []
            for q, e in seen:
                n = int(round((q + at) / TICK))
                if 0 <= n < len(CODE) and CODE[n] == e and abs(n * TICK - q - at) < 0.03:
                    off.append(n * TICK - q)
            if len(off) > best[0]:
                best = (len(off), float(np.median(off)), float(np.ptp(off)) * 1000)
    return best[1], best[0], len(seen), best[2]


def run(ask):
    d, p, name = ask.deck, "/Engine/Deck%d" % ask.deck, "/data/music/slip.wav"
    song(ask.root + name)
    ask.js('tr("/Client/Librarian/AddToDatabaseAndLoadToDeck%d").url = "file://%s"' % (d, name))
    ask.until('opt("%s/Track/SongLoaded").state && opt("%s/Track/SongAnalyzed").state && ms(%d, "TrackLength") > 1000' % (p, p, d), 90)
    lock = os.environ.get("SBX_KEYLOCK") == "1"
    state = lambda what, v: ask.js('tr("%s/%s").state = %s' % (p, what, "true" if v else "false"))
    active = lambda: ask.js('!!(opt("%s/Track/SlipModeActive") || {}).state' % p)
    state("Track/KeyLock", lock)
    ask.js('tr("%s/Speed").value = 0.5; tr("%s/Track/SlipMode").state = false' % (p, p)); ask.seek(d, 20); time.sleep(0.4)
    ask.js('press("%s/Track/QuickCue1")' % p); time.sleep(0.4); state("Play", False)
    ask.check(ask.js('!!opt("%s/Track/QuickCue1Exists").state' % p), "a hot cue at 20 s")
    ask.seek(d, 60); time.sleep(0.4)

    even = turning(SPEED, END - ALONE + 1.0); speed, without = even.copy(), even.copy()
    scratch = lambda v: np.concatenate([ramp(v, 0, 0.05), np.zeros(int(0.5 * RATE)), 1.8 * np.sin(2 * np.pi * 2.0 * np.arange(RATE) / RATE), ramp(0, v, 0.2)])
    hold = lambda v: np.concatenate([ramp(v, 0, 0.03), np.zeros(int(0.9 * RATE)), ramp(0, v, 0.08)])
    push = lambda v: np.concatenate([ramp(v, 1.04 * v, 0.1), np.full(int(0.4 * RATE), 1.04 * v), ramp(1.04 * v, v, 0.1)])
    hands = {}
    for what, h in (("scratch", scratch), ("hold", hold), ("push", push), ("plain", scratch)):
        i = int((HANDS[what] - ALONE) * RATE); moved = h(speed[i]); speed[i:i + len(moved)] = moved; hands[what] = HANDS[what] + len(moved) / RATE
        if what == "push":  # a finger at the edge moves the song, SLIP or not
            without[i:i + len(moved)] = moved
    # SLIP still on: the needle comes down elsewhere, is lifted for a moment and put down elsewhere again, and then skips two grooves.
    drops, t = [], END + 6.0
    for where, up in ((60.0, 0.6), (120.0, 0.0), (120.0 + 5.0 * SPEED + 3.6, 1.0)):
        drops.append((where, t)); t += 5.0 + up
    ask.record("serato_2a", [(UP, ALONE), (100.0, speed), (UP, 5.0), (drops[0][0], turning(SPEED, 5.0)), (UP, 0.6), (drops[1][0], turning(SPEED, 5.0)), (drops[2][0], turning(SPEED, 5.0)), (UP, 1.0)])
    lay = lambda v: (lambda s: lambda t: float(np.interp(t - ALONE, np.arange(len(s)) / RATE, s)))(np.cumsum(v) / RATE)  # where a record of these speeds is
    ask.start()
    log = []  # what, on a record, from, to, does the song go on underneath, where the record is that counts, what the screen says, and said before

    def do(what, at, hold, on, off, record, kept=True):
        ask.at(at); was, a = active(), ask.heard(); on(); ask.at(max(at + hold, ask.heard() + hold / 2))
        shown = ask.js('[!!(opt("%s/Track/SlipModeActive") || {}).state, ms(%d, "TrackPosition"), ms(%d, "SlipModePosition")]' % (p, d, d)); off()
        log.append((what, record, a, ask.heard(), kept, None, shown, was))

    def pad(n):
        path = "Pads/Pad%d/Action" % n
        return lambda: state(path, True), lambda: state(path, False)
    loop = lambda: ask.js('press("%s/Track/AutoLoopEnable")' % p)
    cue = lambda: state("Track/QuickCue1", True), lambda: state("Track/QuickCue1", False)
    wheel = lambda: ask.js('tr("%s/ExternalScratchWheelScratchEnable").state = true; tr("%s/ExternalScratchWheelTouch").state = true' % (p, p)), lambda: state("ExternalScratchWheelTouch", False)

    view = lambda v: ask.js('tr("%s/Pads/View").string = "%s"' % (p, v))
    view("ROLL"); state("Play", True)
    do("a loop roll, pad 5", 3.0, 1.3, *pad(5), False)
    do("a loop roll, pad 3", 7.0, 0.7, *pad(3), False)
    ask.at(10.0); view("SLICER")
    do("a slicer pad", 11.5, 1.1, *pad(4), False, None)
    ask.at(15.0); view("ROLL"); state("Track/SlipMode", True)
    do("SLIP, a held hot cue", 16.5, 1.2, *cue, False)
    do("SLIP, a loop and out of it", 21.0, 3.2, loop, loop, False, None)
    do("SLIP, a hand on the platter", 27.5, 1.0, *wheel, False)
    ask.at(ask.heard() + 4.0); state("Track/SlipMode", False); state("Play", False); time.sleep(0.5); ask.seek(d, 60)
    ask.js('tr("%s/Speed").value = %f' % (p, SLIDER))  # the record counts, wherever it stands

    ask.check(ask.heard() < ALONE - 0.5, "the host was quick enough: the deck is ready at %.1f s, the record comes at %.1f s" % (ask.heard(), ALONE))
    for n in range(1, 9):
        do("a loop roll, pad %d" % n, ROLLS + 4.6 * (n - 1), 1.1, *pad(n), True)
    ask.at(ROLLS + 35.4); view("SLICER")
    do("a slicer pad", ROLLS + 36.8, 1.1, *pad(4), True, None)
    ask.at(SLIP - 1.4); view("ROLL"); state("Track/SlipMode", True)
    do("SLIP, a held hot cue", SLIP + 0.5, 1.2, *cue, True)
    do("SLIP, a loop and out of it", SLIP + 5.0, 3.2, loop, loop, True, None)
    ask.check(ask.heard() < HANDS["scratch"] - 3.5, "the host was quick enough: all buttons are done at %.1f s, the first hand comes at %.1f s" % (ask.heard(), HANDS["scratch"]))
    for what, words, place, kept in (("scratch", "SLIP, a scratch", lay(without), True), ("hold", "SLIP, a hand holds it", lay(without), True), ("push", "SLIP, a push at its edge", lay(without), True)):
        ask.at(HANDS[what] - 0.8); was = active(); ask.at(HANDS[what] + (0.3 if what == "push" else 0.7)); shown = active(); log.append((words, True, HANDS[what], hands[what], kept, place, [shown, 0, 0], was))
    ask.at(HANDS["plain"] - 1.0); state("Track/SlipMode", False)
    ask.at(HANDS["plain"] + 0.9); log.append(("SLIP off, a scratch", True, HANDS["plain"], hands["plain"], True, lay(speed), [active(), 0, 0], False))
    ask.at(END); state("Track/SlipMode", True); ask.at(END + 0.95); time.sleep(2.2)
    a = ask.state(d); time.sleep(1.0); b = ask.state(d)  # the needle is up for 5 s: read before it comes down again
    ask.check(not b["held"] and abs(b["pos"] - a["pos"]) < 1 and not active(), "the record is gone, SLIP is on: the deck stands (%.0f and %.0f ms), nothing goes on underneath" % (a["pos"], b["pos"]))
    ask.at(t - 0.5)
    for _ in range(300):  # the recording is written when the whole record has been heard
        if os.path.exists(ask.root + "/tmp/feel.rec"):
            break
        time.sleep(0.1)
    ask.stop(1.0)

    rec = np.fromfile(ask.root + "/tmp/feel.rec", "<i4").reshape(-1, 2) / 2.0 ** 31; idx = np.fromfile(ask.root + "/tmp/feel.rec.idx", "<u8").reshape(-1, 2).astype(int)
    shift, rate = int(np.median(idx[:, 0] - idx[:, 1])), ask.input_rate()
    here = int(ALONE * rate) - shift
    heard = [(t + (shift + start) / rate, c) for start, x, pitch in ((0, rec[:here, 0], 1.0), (here, rec[here:, 0], 1.0 if lock else SPEED)) for t, c in ticks(x, rate, pitch)]
    for (where, at), words in zip(drops, ("the needle comes down elsewhere", "lifted for 0.6 s, and elsewhere", "it skips two grooves")):
        off = apart(heard, lambda t: where - LEAD + SPEED * (t - at), at + 1.5, at + 4.95)
        ask.check(off[1] >= 8 and abs(off[0]) < 0.35, "record    SLIP on, %-31s the song is %+.0f ms from the place that belongs to it, and stays there (ticks %d of %d)" % (words + ":", off[0] * 1000, off[1], off[2]))
    own = {}
    ask.say("heard %.1f s, %d ticks" % (len(rec) / rate, len(heard)))
    for what, record, a, b, kept, place, shown, was in log:
        place = place or (lay(speed) if record else lambda t: t)
        before, after = apart(heard, place, a - 2.4, a - 0.05), apart(heard, place, b + 0.9, b + 3.1)
        moved = (after[0] - before[0]) * 1000
        if not record:
            own[what] = moved, shown[0]
        slips = own[what][1] if kept is None else what[:8] != "SLIP off" and "push" not in what
        ok = min(before[1], after[1]) >= 5 and not was and shown[0] == slips
        near = 25 if record and what in ("SLIP, a scratch", "SLIP, a hand holds it") else 8 if lock else 5
        if kept is None:  # what the deck does by itself counts; the loop is two seconds long, and how often it goes round is the host's affair
            ok = ok and (not record or abs((moved - own[what][0] + 1000) % 2000 - 1000) < near + 5)
        else:
            ok = ok and abs(moved) < near
        ask.check(ok, "%-9s %-28s the song is %+.1f ms from where it would have been%s (ticks %d of %d and %d of %d); on the screen: SLIP %s, underneath %+.2f s%s"
                  % ("record" if record else "by itself", what, moved, "" if kept is not None else ", by itself %+.1f" % own[what][0], before[1], before[2], after[1], after[2],
                     "goes on" if shown[0] else "rests", (shown[2] - shown[1]) / 1000, " BEFORE IT ALREADY" if was else ""))
