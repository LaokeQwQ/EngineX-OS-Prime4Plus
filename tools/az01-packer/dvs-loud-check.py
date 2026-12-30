#!/usr/bin/env python3
"""A PRIME 4 with DVS on Deck 3 and the channel's gain turned up: is the master still the song? (#506)

    enginex-run sandbox -- env SBX_BOARD=JC11 SBX_DECK=3 SBX_ASK=$PWD/tools/az01-packer/dvs-loud-check.py SBX_NO_DRAW=1 SBX_LIMIT=900 \\
        bash tools/az01-packer/dvs-sandbox.sh <work dir> serato_2a

LOUD_DVS=0: without DVS only, for a run with SBX_HOOK_OFF="dsp-guards song-sound ..." beside one with everything on: is it ours or Engine's? LOUD_TEMPO=1.03 with
SBX_KEYLOCK=1 plays the songs that much faster, Key Lock on.

With DVS on a deck other than Deck 4 the mixer hardware works its second way, 20 dB quieter. mixer_inputs.h gives the master 10 of them back, which leaves 5 dB above a
song at full level, and the headphones 14: 1 dB. Engine alone has 15. The same seconds of a loud song, one deck and two, are played at five places of the gain knob without DVS and with it, and
what comes out of the sockets (hw.rec) is laid over what each deck gives alone, without DVS and with the knob in the middle. What is left over is no longer the song.
"""
import math
import os
import time
import wave

import numpy as np

RATE = 44100
KNOB = (64, 76, 89, 102, 127)  # 12, 1, 2, 3 o'clock and the end
LEDS = (-41.31, -31.29, -27.27, -25.27, -21.27, -17.27, -15.27, -13.27, -11.27, -2.27)  # of the channel's meter, dB in Engine (JC11_Controller_Assignments.qml)


def loud_song(path, bpm, seconds, seed):
    """As loud as records are mastered: full scale, and only about 9 dB between the peaks and the whole."""
    n = int(seconds * RATE); t = np.arange(n) / RATE; beat = 60.0 / bpm; at = t % beat; rng = np.random.default_rng(seed)
    kick = np.sin(2 * np.pi * (48 * at + 5 * (1 - np.exp(-at * 45)))) * np.exp(-at * 9)
    bass = np.sign(np.sin(2 * np.pi * 55 * (1 + seed % 3 / 4) * t)) * 0.25 * np.minimum(1, at * 12)
    chord = sum(np.sin(2 * np.pi * f * (1 + seed % 2 / 5) * t + i) for i, f in enumerate((220, 277.2, 329.6, 440, 554.4))) * 0.09 * np.minimum(1, at * 6)
    hat = np.convolve(rng.normal(size=n), [1, -1], "same") * np.exp(-((t + beat / 2) % beat) * 40) * 0.12
    x = np.tanh(2.2 * np.stack([kick + bass + chord + hat, kick + bass + np.roll(chord, 211) - hat * 0.6], 1)); x *= 0.985 / np.abs(x).max()
    with wave.open(path, "wb") as w:
        w.setnchannels(2); w.setsampwidth(2); w.setframerate(RATE); w.writeframes(np.round(x * 32767).astype("<i2").tobytes())


def frames(ask):
    try:
        return os.path.getsize(ask.root + "/tmp/hw.rec") // 10
    except OSError:
        return 0


def heard(ask, a, b):
    """What the sockets gave from frame a to b: master, headphones, and the way the hardware worked in."""
    with open(ask.root + "/tmp/hw.rec", "rb") as f:
        f.seek(a * 10); v = np.frombuffer(f.read((b - a) * 10), "<i2").reshape(-1, 5)
    return v[:, 0] / 32768.0, v[:, 2] / 32768.0, v[:, 4]


def play(ask, knob, seconds=8.0):
    """The same seconds of the songs again, on decks that stand at the same place."""
    for k in (127, knob):  # the middle is not quite the same from below and from above
        ask.js("for (const d of %s) { tr('/Engine/Deck' + d + '/Play').state = false; tr('/Engine/Mixer/Channel' + d + '/Trim/Knob').unnormalized = %d }" % (ask.decks, k)); time.sleep(0.3)
    for d in ask.decks:
        ask.seek(d, 20)
    time.sleep(0.6); a = frames(ask)
    ask.js("for (const d of %s) tr('/Engine/Deck' + d + '/Play').state = true" % ask.decks)
    top, end = -99.0, time.time() + seconds + 1.0
    while time.time() < end:
        v = ask.js("(opt('/Engine/Mixer/Channel3/Meter/Volume') || {}).unnormalized"); top = max(top, v if v is not None else -99.0); time.sleep(0.1)
    ask.js("for (const d of %s) tr('/Engine/Deck' + d + '/Play').state = false" % ask.decks); time.sleep(0.4)
    return heard(ask, a, frames(ask)) + (top,)


def laid_over(x, refs):
    """How much of x is none of refs (each deck by itself, without DVS), dB below x; how loud they are in it against alone, dB; and how much that moves within half a
    second, dB. Two decks never start in the very same sample, so each one is laid where it is."""
    n, start = 1 << 18, []
    for ref in refs:
        lag = int(np.argmax(np.fft.irfft(np.fft.rfft(x[:n], 2 * n) * np.conj(np.fft.rfft(ref[:n], 2 * n)))))
        start.append(lag - (2 * n if lag > n else 0))
    live = max(s + np.nonzero(np.abs(ref) > 0.001)[0][0] for s, ref in zip(start, refs)) + 3 * RATE  # up to 3 dB too much are the limiter's until the beat has come again
    n = min(4 * RATE, len(x) - live, *(len(ref) - (live - s) for s, ref in zip(start, refs)))
    x, a = x[live:live + n], np.stack([ref[live - s:live - s + n] for s, ref in zip(start, refs)], 1)
    w = RATE // 20; k, at = np.hanning(w)[:, None], np.arange(0, n - w, w // 2)
    g = np.array([np.linalg.lstsq(a[i:i + w] * k, x[i:i + w] * k[:, 0], rcond=None)[0] for i in at])
    e = x - sum(np.interp(np.arange(n), at + w / 2, g[:, c]) * a[:, c] for c in range(len(refs)))
    loud = np.array([(x[i:i + w] ** 2).sum() / (a[i:i + w].sum(1) ** 2).sum() for i in at]); db = 10 * np.log10(np.maximum(loud, 1e-9))
    return 10 * math.log10((e ** 2).sum() / (x ** 2).sum() + 1e-12), float(np.median(db)), float(np.median([np.ptp(db[i:i + 20]) for i in range(0, len(db) - 20, 5)]))


def run(ask):
    for d, bpm in ((3, 124), (4, 124)):
        name = "/data/music/loud-%d.wav" % d
        loud_song(ask.root + name, bpm, 60, d)
        ask.js('tr("/Client/Librarian/AddToDatabaseAndLoadToDeck%d").url = "file://%s"' % (d, name))
        ask.until('opt("/Engine/Deck%d/Track/SongLoaded").state && opt("/Engine/Deck%d/Track/SongAnalyzed").state && ms(%d, "TrackLength") > 1000' % (d, d, d), 90)
        ask.js("tr('/Engine/Deck%d/Track/KeyLock').state = KEYLOCK; tr('/Engine/Mixer/Channel%d/Volume/Level').value = 1; tr('/Engine/Mixer/Channel%d/PFL').state = true".replace("KEYLOCK", "true" if os.environ.get("SBX_KEYLOCK") == "1" else "false") % (d, d, d))
        if "LOUD_TEMPO" in os.environ:
            ask.js("tr('/Engine/Deck%d/Speed').value = %f" % (d, 0.5 + (float(os.environ["LOUD_TEMPO"]) - 1) / 0.16))  # the slider goes 8 % either way
            ask.say("     deck %d plays at %.2f BPM, Key Lock %s" % (d, ask.js("num('/Engine/Deck%d/CurrentBPM')" % d), ask.js("tr('/Engine/Deck%d/Track/KeyLock').state" % d)))
    alone, usual = {}, {}
    for d in (3, 4):
        ask.decks = [d]; alone[d] = play(ask, 64)[:2]
    for decks in ([3], [3, 4]):
        ask.decks = decks
        for on in (False, True) if os.environ.get("LOUD_DVS", "1") == "1" else (False,):
            ask.settings(**({"dvs_deck3": "auto", "dvs_start3": 0} if on else {}))
            play(ask, KNOB[0], 3.0 if on else 13.0)  # not looked at: the hardware changes over, and the decks come up slowly after the way with CH3
            for knob in KNOB:
                *out, way, top = play(ask, knob)
                name, got = "%d deck%s, DVS %s, gain knob at %3d" % (len(decks), "s" if len(decks) > 1 else "", "on" if on else "off", knob), []
                for k, what in enumerate(("master", "headphones")):
                    bent, loud, moves = laid_over(out[k], [alone[d][k] for d in decks])
                    against = loud - usual.setdefault((len(decks), knob, k), loud)
                    got.append((what, bent, against, moves))
                    # Engine itself is full at the end of the knob
                    ask.check(knob == 127 or bent < -40, "%s: the %s is the song" % (name, what))
                    ask.check(knob == 127 or not on or moves < base[k] + 0.5, "%s: the %s does not pump" % (name, what))
                    if on and knob == 64 and len(decks) == 1:
                        ask.check(abs(against + (10, 6)[k]) < 0.5, "%s: the %s is %d dB down: %.1f dB" % (name, what, (10, 6)[k], against))
                if not on:
                    base = [m for _, _, _, m in got]
                ask.say("     %s: channel meter %5.1f dB, %2d of 10 lights; %s; way %s" % (name, top, sum(top >= v for v in LEDS), "; ".join(
                    "%s: not the song %6.1f dB, %5.1f dB against without DVS, moves %.1f dB" % v for v in got), sorted(set(way.tolist()))))
