"""Key Lock on a deck that a control record drives (#333: "Key Lock / Master Tempo does not work during DVS playback"), by the sound at the output of the real Engine.

    SBX_REC=/tmp/feel.rec SBX_ASK=tools/az01-packer/dvs-keylock-check.py tools/az01-packer/dvs-sandbox.sh <dir> serato_2a

The song has a steady tone of 440 Hz on the left and a tick every half second on the right. PLAY is off, as with most DJs who play records, and stays off. While the record runs
the tone keeps its key, whatever the slider does; a hand that stops, scratches or lets go of the record is heard at once and as without Key Lock, without a gap; and
after all that the ticks are where they were on the record. Then Key Lock goes off, and the tone goes with the record again. At last another song is loaded while the
record runs, with Key Lock on: it keeps its key as well.
Engine fades from Key Lock to the plain song within a millisecond, and that has a small edge on a pure tone. How large it is in the official software is heard first: no
record yet, the deck plays by itself with Key Lock on, and its own platter is touched and let go. With the record it must be no larger. (SYSTEM ONE's motor does not
turn in the sandbox, so its deck does not play by itself; it is held to what the four other units have.)
"""
import os
import time
import wave

import numpy as np
from dvs_ask import RATE, UP, beats, ramp, steady

TONE, START, TICK, OWN = 440.0, 100.0, 0.5, 8.0  # OWN: s without a record
OWN_EDGE = -31  # dB, the official change between Key Lock and scratch on PRIME 4, PRIME 4+, PRIME 4 G2 and SC LIVE 4


def song(path, seconds=240):
    beats(path, 120, seconds)  # so that Engine finds its tempo
    with wave.open(path) as w:
        pcm = np.frombuffer(w.readframes(w.getnframes()), "<i2").reshape(-1, 2).copy()
    t, a = np.arange(len(pcm)) / RATE, 30 * RATE
    pcm[a:, 0] = (11000 * np.sin(2 * np.pi * TONE * t)).astype("<i2")[a:]
    n = int(0.004 * RATE)
    tick = 16000 * np.sin(2 * np.pi * 2500 * np.arange(n) / RATE) * np.hanning(n)
    right = np.zeros(len(pcm))
    for k in range(int(30 / TICK), int(seconds / TICK) - 1):
        i = int(round(k * TICK * RATE))
        right[i - n // 2:i - n // 2 + n] = tick
    pcm[a:, 1] = right[a:].astype("<i2")
    with wave.open(path, "wb") as w:
        w.setnchannels(2); w.setsampwidth(2); w.setframerate(RATE); w.writeframes(pcm.tobytes())


def next_song(path, seconds=120):
    """The tone on the left from the first second on, the beat on the right."""
    beats(path, 120, seconds)
    with wave.open(path) as w:
        pcm = np.frombuffer(w.readframes(w.getnframes()), "<i2").reshape(-1, 2).copy()
    pcm[:, 0] = (11000 * np.sin(2 * np.pi * TONE * np.arange(len(pcm)) / RATE)).astype("<i2")
    with wave.open(path, "wb") as w:
        w.setnchannels(2); w.setsampwidth(2); w.setframerate(RATE); w.writeframes(pcm.tobytes())


def tone(x, rate):
    """Every 5 ms: [frame, Hz, level] of the 15 ms around it."""
    n, out = int(rate * 0.015), []
    win = np.hanning(n)
    for i in range(0, len(x) - n, int(rate * 0.005)):
        s = x[i:i + n]
        f = np.abs(np.fft.rfft(s * win, 16384)); k = int(np.argmax(f[1:-1])) + 1
        a, b, c = np.log(f[k - 1:k + 2] + 1e-12)
        out.append((i + n // 2, (k + 0.5 * (a - c) / (a - 2 * b + c + 1e-12)) * rate / 16384, float(np.sqrt(np.mean(s ** 2)))))
    return np.array(out)


def run(ask):
    d = ask.deck
    name, other = "/data/music/keylock.wav", "/data/music/keylock-next.wav"
    next_song(ask.root + other); song(ask.root + name)
    load = lambda what: ask.js('tr("/Client/Librarian/AddToDatabaseAndLoadToDeck%d").url = "file://%s"' % (d, what))
    for what, seconds in ((other, 120), (name, 240)):
        load(what)
        ask.until('opt("/Engine/Deck%d/Track/SongLoaded").state && opt("/Engine/Deck%d/Track/SongAnalyzed").state && Math.abs(ms(%d, "TrackLength") - %d) < 1000' % (d, d, d, seconds * 1000), 90)
    ask.seek(d, 60); time.sleep(0.5)
    ask.js('tr("/Engine/Deck%d/Track/KeyLock").state = true' % d)
    hand = lambda v, hold=0.3: np.concatenate([ramp(v, 0, 0.05), steady(0, hold), ramp(0, v, 0.08)])
    t = np.arange(RATE) / RATE
    parts = [("start", steady(1.03, 6)), ("a hand stops it", hand(1.03)), ("again", steady(1.03, 3)), ("scratched", 2.5 * np.sin(2 * np.pi * 2.5 * t)), ("let go", ramp(0, 1.03, 0.08)), ("third", steady(1.03, 2.5)),
             ("slider", ramp(1.03, 1.08, 0.8)), ("+8 %", steady(1.08, 2.5))] + [("hand %d" % k, np.concatenate([hand(1.08, 0.1 + 0.03 * k), steady(1.08, 1.0)])) for k in range(8)] + \
            [("last", steady(1.08, 3)), ("Key Lock off", steady(1.08, 3)), ("another song", steady(1.08, 9))]
    speed, begins, at = np.concatenate([np.zeros(int(OWN * RATE))] + [p for _, p in parts]), {}, int(OWN * RATE)
    for what, p in parts:
        begins[what] = at / RATE; at += len(p)
    place = START + np.cumsum(speed) / RATE
    ask.record("serato_2a", [(UP, OWN), (START, speed[int(OWN * RATE):])])
    ask.js('tr("/Engine/Deck%d/Speed").value = 0.6875; tr("/Engine/Deck%d/Play").state = true' % (d, d))  # +3 %
    ask.start()
    touches = []
    for k in range(6):
        ask.at(1.0 + 0.9 * k)
        touches.append(ask.heard()); ask.js('tr("/Engine/Deck%d/ExternalScratchWheelScratchEnable").state = true; tr("/Engine/Deck%d/ExternalScratchWheelTouch").state = true' % (d, d))
        ask.at(1.35 + 0.9 * k); ask.js('tr("/Engine/Deck%d/ExternalScratchWheelTouch").state = false' % d)
    ask.at(OWN - 1.0)
    ask.js('tr("/Engine/Deck%d/Play").state = false; tr("/Engine/Deck%d/Speed").value = 0.5' % (d, d))
    ask.at(OWN + 3.0)
    ask.check(not ask.state(d)["play"] and ask.state(d)["held"], "PLAY stays off, the deck is held")
    ask.at(begins["Key Lock off"]); ask.js('tr("/Engine/Deck%d/Track/KeyLock").state = false' % d)
    ask.at(begins["another song"]); load(other); ask.js('tr("/Engine/Deck%d/Track/KeyLock").state = true' % d)
    ask.at(begins["another song"] + 5.0); before = ask.state(d); time.sleep(3.0); after = ask.state(d)
    ask.at(len(speed) / RATE - 0.02); time.sleep(1.5)
    ask.stop(3.0)
    s = ask.state(d)
    ask.check(not s["held"] and not s["play"], "the record is gone: the deck stands, and its platter is the DJ's")

    rec = np.fromfile(ask.root + "/tmp/feel.rec", "<i4").reshape(-1, 2) / 2.0 ** 31
    idx = np.fromfile(ask.root + "/tmp/feel.rec.idx", "<u8").reshape(-1, 2).astype(int)
    shift, rate = int(np.median(idx[:, 0] - idx[:, 1])), ask.input_rate()
    rows = tone(rec[:, 0], rate)
    when = (rows[:, 0] + shift) / rate
    begin = begins["start"]
    usual = np.median(rows[(when > begin + 3.5) & (when < begin + 5.9), 2])
    held = when[(when > begin + 0.2) & (when < begin + 5) & (np.abs(rows[:, 1] / TONE - 1) < 0.01)]
    ask.check(len(held) and held[0] < begin + 3, "Key Lock holds %.1f s after the needle came down" % (held[0] - begin if len(held) else -1))
    v = np.interp(when, np.arange(len(speed)) / RATE, speed)
    for what, a, b, hz in (("record at +3 %", begin + 3.5, begin + 5.95, 1), ("after the hand", begins["again"] + 1.2, begins["scratched"] - 0.05, 1), ("after the scratch", begins["third"] + 1.2, begins["slider"] - 0.05, 1),
                           ("while the slider moves", begins["slider"], begins["+8 %"], 1), ("record at +8 %", begins["+8 %"], begins["hand 0"] - 0.05, 1), ("Key Lock off", begins["Key Lock off"] + 0.6, begins["another song"] - 0.05, 1.08),
                           ("another song", begins["another song"] + 5.0, len(speed) / RATE - 0.3, 1)):
        w = (when > a) & (when < b)
        ask.check(abs(np.median(rows[w, 1]) / TONE / hz - 1) < (0.005 if what == "while the slider moves" else 0.003) and  # the key follows 60 ms behind the slider: 7 cents at 5 % in 0.8 s
                  np.percentile(np.abs(rows[w, 1] / TONE / hz - 1), 95) < 0.01 and
                  np.percentile(rows[w, 2], 2 if what == "another song" else 0) > 0.75 * usual,  # at a loud beat on the other side the stretcher dips for 10 ms, by itself as well
                  "%-24s the tone is at %.1f Hz (%.0f wanted; without Key Lock %.0f), level %.2f to %.2f" % (what, np.median(rows[w, 1]), TONE * hz, TONE * np.median(v[w]), rows[w, 2].min() / usual, rows[w, 2].max() / usual))
    ask.check(not after["play"] and 1000 < before["pos"] < after["pos"] < 15000, "the other song came in while the record ran, and follows it: %.1f s, then %.1f s" % (before["pos"] / 1000, after["pos"] / 1000))
    # The hand's moment: the tone goes with the record. 20 ms at the most for the hand to be noticed, 15 ms for the measurement, and the way through Engine.
    heard = lambda x: np.interp(x, np.arange(len(speed)) / RATE, np.abs(speed))
    for what in ["a hand stops it", "scratched"] + ["hand %d" % k for k in range(8)]:
        a = begins[what]
        if what != "scratched":
            w = (when > a - 0.02) & (when < a + 0.07)
            half = when[w][rows[w, 1] < 0.5 * TONE * speed[int(a * RATE) - 100]]
            ask.check(len(half) and half[0] - a < 0.045, "%-24s the tone falls with it, to half after %.0f ms (the record: 25): %s" % (what, (half[0] - a) * 1000 if len(half) else -1, " ".join("%.0f" % h for h in rows[w, 1][::2])))
        w = (when > a - 0.02) & (when < a + (1.0 if what == "scratched" else 0.06)) & (heard(when - 0.02) > 0.6) & (heard(when + 0.01) > 0.6)
        ask.check(rows[w, 2].min() > 0.7 * usual, "%-24s no gap: level %.2f at the least" % ("", rows[w, 2].min() / usual))
    # The edges: what lies above 3 kHz, 2 ms at a time, in dB under the tone.
    n = 255
    low = np.sinc(2 * 3000 / rate * (np.arange(n) - n // 2)) * np.hamming(n); low /= -low.sum(); low[n // 2] += 1
    k = int(rate * 0.002)
    edge = 10 * np.log10(np.convolve(np.convolve(rec[:, 0], low, "same") ** 2, np.ones(k) / k, "same") / usual ** 2 + 1e-12)
    t_out = (np.arange(len(edge)) + shift) / rate
    part = lambda a, b: edge[(t_out > a) & (t_out < b)].max()
    own = [part(t - 0.05, t + 0.6) for t in touches]
    ours = [part(begins[w] - 0.05, begins[w] + 1.3) for w in ["a hand stops it", "let go"] + ["hand %d" % k for k in range(8)]]
    ask.check(max(ours) < (max(own) if max(own) > -100 else OWN_EDGE) + 3, "edges, in dB under the tone: Engine's own, at its platter %s; with the record %s; in between %.0f"
              % (" ".join("%.0f" % v for v in own), " ".join("%.0f" % v for v in ours), np.median(edge[(t_out > begin + 3.5) & (t_out < begin + 5.9)])))
    # The ticks: where on the record each one is heard. While the deck is free, before the first hand and after the last.
    right = np.abs(rec[:, 1]); k = int(rate * 0.004)
    env = np.convolve(right, np.hanning(k) / np.hanning(k).sum(), "same")
    def ticks(a, b):
        i0, i1 = np.searchsorted(t_out, [a, b]); out = []
        while i0 < i1:
            j = i0 + int(np.argmax(env[i0:min(i1, i0 + int(0.4 * rate))]))
            if env[j] > 0.3 * env[(t_out > begin + 2) & (t_out < begins["Key Lock off"])].max() and j + k < i1:
                g = np.arange(j - k, j + k); c = float((g * env[g]).sum() / env[g].sum())
                out.append(np.interp((c + shift) / rate, np.arange(len(place)) / RATE, place) % TICK); i0 = j + int(0.3 * rate)
            else:
                i0 += int(0.1 * rate)
        return np.array(out)
    first, last = ticks(begin + 3.5, begin + 5.95), ticks(begins["last"] + 0.8, begins["Key Lock off"] - 0.05)
    turn = lambda x: (x - first[0] + TICK / 2) % TICK - TICK / 2
    drift = (np.median(turn(last)) - np.median(turn(first))) * 1000
    ask.check(len(first) >= 3 and len(last) >= 3 and abs(drift) < 3, "after ten hands the song is where it was on the record: %+.2f ms (%d and %d ticks, spread %.2f and %.2f ms)"
              % (drift, len(first), len(last), np.ptp(turn(first)) * 1000, np.ptp(turn(last)) * 1000))
    np.save(ask.work + "/keylock-rows.npy", np.column_stack([when, rows[:, 1], rows[:, 2] / usual, v]))
