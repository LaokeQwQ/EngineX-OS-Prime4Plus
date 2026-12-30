"""Key Lock on a control record that is not clean (#506: "a very quick pitch shift glitch every now and then, as if I quickly disengaged key lock, then turned it back on again"), by
the sound at the output of the real Engine.

    SBX_BOARD=JC11 SBX_DECK=4 SBX_NO_DRAW=1 SBX_REC=/tmp/feel.rec SBX_ASK=tools/az01-packer/dvs-dusty-key-check.py tools/az01-packer/dvs-sandbox.sh <dir> serato_2b

The song has a steady tone of 440 Hz. The turntable's slider stands at +3 %, Key Lock is on, nobody touches the record: the tone is at 440 Hz all the time, and at 453 without the key.
12 s of a clean record, then dust, pops, and a small scratch that comes again with every turn, the kinds of tools/dvs/tc_dirt.h. How often and for how long is the song without its
key? r10: half a second and more for nearly every one of the stronger clicks. DUSTY_COUNT=1 only counts (for an older hook, SBX_HOOK).
And then a hand stops the record, a scratch, let go: they are heard at once and without the key, as ever.
At last the motor is switched off, and the record runs down evenly, 12 s from full speed to a stand (#333), with a loud pop every second: the key stays until half the speed.
r10 lost it at the first pop, for the rest of the way.
"""
import os
import time
import wave

import numpy as np
from dvs_ask import RATE, beats, ramp, steady, turning

TONE, START, SLIDER = 440.0, 60.0, 1.03
KINDS = (("clean", 0.0, 0.0), ("grains of dust", 2.0, 1.6), ("pops", 1.0, 1.6), ("pops, loud", 2.0, 1.6), ("a scratch, once a turn", 2.0, 1.8 / SLIDER))
SECONDS = 12.0
DOWN, LAST = 12.0, 0.45  # s from full speed to a stand; and how far it is listened to


def song(path, seconds=240):
    beats(path, 120, seconds)
    with wave.open(path) as w:
        pcm = np.frombuffer(w.readframes(w.getnframes()), "<i2").reshape(-1, 2).copy()
    t = np.arange(len(pcm)) / RATE
    pcm[30 * RATE:] = (11000 * np.sin(2 * np.pi * TONE * t)).astype("<i2")[30 * RATE:, None]
    with wave.open(path, "wb") as w:
        w.setnchannels(2); w.setsampwidth(2); w.setframerate(RATE); w.writeframes(pcm.tobytes())


def dirty(path, begins, off, seconds):
    """Puts the dirt on the record's sound; returns when. off: the motor is, for so many seconds."""
    with wave.open(path) as w:
        p, x = w.getparams(), np.frombuffer(w.readframes(w.getnframes()), "<i2").reshape(-1, 2).astype(float)
    level, rng, when = np.percentile(np.abs(x), 99), np.random.default_rng(506), []
    for (name, size, every), at, last in [(*kind, SECONDS) for kind in zip(KINDS, begins)] + [(("pops, the motor off", 2.0, 1.0), off, seconds)]:
        t = at + 0.7
        while size and t < at + last - 1.2:
            tilt = rng.uniform(0, 2 * np.pi)
            if name.startswith("grains"):
                hz, fade = rng.uniform(1500, 7000), rng.uniform(0.00008, 0.0004)
            elif name.startswith("pops"):
                hz, fade = rng.uniform(200, 1200), rng.uniform(0.0006, 0.0025)
            else:
                hz, fade = 1100.0, 0.0005
            s = np.arange(int(0.02 * RATE)) / RATE
            a, i = size * level * (rng.uniform(0.5, 1.5) if name[0] != "a" else 1.0), int(t * RATE)
            click = a * np.exp(-s / fade) * np.sin(2 * np.pi * hz * s)
            x[i:i + len(s)] += np.stack([click * np.cos(tilt), click * np.sin(tilt)], 1)
            when.append((name, t)); t += every * (rng.uniform(0.6, 1.4) if name[0] != "a" else 1.0)
    with wave.open(path + ".new", "wb") as w:
        w.setparams(p); w.writeframes(np.clip(x, -32768, 32767).astype("<i2").tobytes())
    os.rename(path + ".new", path)
    return when


def pitch(x, rate):
    """Every 5 ms: [frame, Hz] of the 25 ms around it."""
    n, out = int(rate * 0.025), []
    win = np.hanning(n)
    for i in range(0, len(x) - n, int(rate * 0.005)):
        f = np.abs(np.fft.rfft(x[i:i + n] * win, 16384)); k = int(np.argmax(f[1:-1])) + 1
        a, b, c = np.log(f[k - 1:k + 2] + 1e-12)
        out.append((i + n // 2, (k + 0.5 * (a - c) / (a - 2 * b + c + 1e-12)) * rate / 16384))
    return np.array(out)


def run(ask):
    d, name = ask.deck, "/data/music/dusty.wav"
    song(ask.root + name)
    ask.js('tr("/Client/Librarian/AddToDatabaseAndLoadToDeck%d").url = "file://%s"' % (d, name))
    ask.until('opt("/Engine/Deck%d/Track/SongLoaded").state && opt("/Engine/Deck%d/Track/SongAnalyzed").state && ms(%d, "TrackLength") > 200000' % (d, d, d), 90)
    ask.settings(**{"dvs_deck%d" % d: "auto", "dvs_start%d" % d: 0})
    ask.seek(d, 40)
    ask.js('tr("/Engine/Deck%d/Track/KeyLock").state = true' % d)
    lead, t = 4.0, np.arange(RATE) / RATE
    begins = [lead + k * SECONDS for k in range(len(KINDS))]
    hands = begins[-1] + SECONDS
    speed = [turning(SLIDER, hands), ramp(SLIDER, 0, 0.05), steady(0, 0.4), ramp(0, SLIDER, 0.08), steady(SLIDER, 2.5), 2.5 * np.sin(2 * np.pi * 2.5 * t), ramp(0, SLIDER, 0.08), steady(SLIDER, 3)]
    motor = sum(len(v) for v in speed) / RATE
    speed = np.concatenate(speed + [np.arange(SLIDER, LAST, -1 / DOWN / RATE)])
    ask.record("serato_2b", [(START, speed)])
    when = dirty(ask.root + "/tmp/dvs-scenario.wav", begins, motor, len(speed) / RATE - motor)
    ask.start(); ask.at(len(speed) / RATE - 0.02)
    for _ in range(60):  # the recording is written when the record is over
        time.sleep(0.5)
        if os.path.exists(ask.root + "/tmp/feel.rec.idx"):
            break
    time.sleep(1.0); ask.stop(3.0)

    rec = np.fromfile(ask.root + "/tmp/feel.rec", "<i4").reshape(-1, 2) / 2.0 ** 31
    idx = np.fromfile(ask.root + "/tmp/feel.rec.idx", "<u8").reshape(-1, 2).astype(int)
    shift, rate = int(np.median(idx[:, 0] - idx[:, 1])), ask.input_rate()
    rows = pitch(rec[:, 0], rate)
    at, hz = (rows[:, 0] + shift) / rate, rows[:, 1]
    off = 1200 * np.log2(np.maximum(hz, 1) / TONE)
    np.save(ask.work + "/dusty-rows.npy", np.column_stack([at, hz]))
    gone = np.array([np.median(off[max(0, i - 4):i + 5]) > 25 for i in range(len(off))])  # without its key for 25 ms and more; a click itself is over sooner
    only = os.environ.get("DUSTY_COUNT") == "1"
    for (kind, size, every), a in zip(KINDS, begins):
        w = (at > a + (0.5 if size else 0.0)) & (at < a + SECONDS - 0.1)
        times = int(np.sum(np.diff(np.concatenate([[0], gone[w].astype(int)])) == 1)); wrong = float(gone[w].sum() * 5)
        clicks = sum(n == kind for n, _ in when)
        ask.say("     %-24s %2d clicks in %d s: without its key %2d times, %5.0f ms in all; the tone at %.1f Hz" % (kind, clicks, SECONDS, times, wrong, np.median(hz[w])))
        if not only:
            ask.check(abs(np.median(hz[w]) / TONE - 1) < 0.003 and wrong <= 60 * max(1, clicks) * (kind == "pops, loud") + 60 * (size > 0), "%s: the song keeps its key" % kind)
    w = (at > motor) & (at < motor + (SLIDER - 0.53) * DOWN)  # half the speed as the hook sees it, a quarter of a second later
    without = np.array([np.median(off[max(0, i - 4):i + 5]) < -60 for i in range(len(off))])
    first = at[w][without[w]]
    ask.say("     the motor is off, %d loud pops: without its key for %5.0f ms of %.0f s%s" % (sum(n == "pops, the motor off" for n, _ in when), without[w].sum() * 5, w.sum() * 0.005,
                                                                                         ", from %.2f of the speed on" % (SLIDER - (first[0] - motor) / DOWN) if len(first) else ""))
    if not only:
        ask.check(without[w].sum() * 5 <= 400, "with its motor off the record runs down, and the song keeps its key until half the speed")
    stopped, scratched = hands, hands + 0.05 + 0.4 + 0.08 + 2.5
    w = (at > stopped - 0.02) & (at < stopped + 0.09)
    half = at[w][hz[w] < 0.5 * TONE * SLIDER]
    ask.check(len(half) and half[0] - stopped < 0.05, "a hand stops the record: the tone falls with it, to half after %.0f ms (the record: 25)" % ((half[0] - stopped) * 1000 if len(half) else -1))
    w = (at > scratched) & (at < scratched + 1)
    want = np.interp(at[w] - 0.004, np.arange(len(speed)) / RATE, np.abs(speed)) * TONE
    fast = want > 1.5 * TONE
    ask.check(np.median(np.abs(hz[w][fast] / want[fast] - 1)) < 0.06, "a scratch sounds as fast as the hand is: %.1f %% beside it" % (100 * np.median(np.abs(hz[w][fast] / want[fast] - 1))))
