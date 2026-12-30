#!/usr/bin/env python3
"""A PRIME 4 with DVS on Deck 3, only a CUE is heard, and DVS is switched off: do the headphones keep their level, and do the speakers still come up slowly? (#506, #610)

    enginex-run sandbox -- env SBX_BOARD=JC11 SBX_DECK=3 SBX_ASK=$PWD/tools/az01-packer/dvs-cue-back-check.py SBX_NO_DRAW=1 SBX_LIMIT=600 \\
        bash tools/az01-packer/dvs-sandbox.sh <work dir> serato_2a

With DVS on a deck other than Deck 4 the mixer hardware works its second way: the speakers are 10 dB quieter, the headphones 6. When it goes back, the speakers return as quiet as
they were and come up in six seconds of music, so nobody gets 10 dB at once. The headphones did that with them: 10 dB down, and up only while a speaker plays. A DJ who had only
CUE on heard the next song that quietly for good. Now they begin at their own level and come up by themselves.

Three moments: the CUE plays on while DVS goes off; nothing plays then and the CUE begins afterwards; and the fader is opened after that, for the speakers' own way up.
What is looked at are the sockets (hw.rec: master, booth, headphones, zone, and which way the hardware works). A steady tone, so its level is the level of the output.
"""
import math
import os
import time
import wave

import numpy as np

RATE, WINDOW = 44100, 2205  # 50 ms: 22 periods of the tone


def tone(path, seconds=300):
    x = np.round(0.25 * 32767 * np.sin(2 * np.pi * 440 * np.arange(int(seconds * RATE)) / RATE)).astype("<i2")
    with wave.open(path, "wb") as w:
        w.setnchannels(2); w.setsampwidth(2); w.setframerate(RATE); w.writeframes(np.repeat(x, 2).tobytes())


class Sockets:
    def __init__(self, ask):
        self.path = ask.root + "/tmp/hw.rec"

    def now(self):
        try:
            return os.path.getsize(self.path) // 10
        except OSError:
            return 0

    def read(self, a, b=None):
        with open(self.path, "rb") as f:
            f.seek(a * 10); v = np.frombuffer(f.read(((b or self.now()) - a) * 10), "<i2").reshape(-1, 5)
        return v[:, 0] / 32768.0, v[:, 2] / 32768.0, v[:, 4]

    def wait(self, seconds):
        """That much more sound out of the sockets, however fast the host is."""
        end = self.now() + int(seconds * RATE)
        while self.now() < end:
            time.sleep(0.05)
        return end


def levels(x):
    n = len(x) // WINDOW
    return np.sqrt((x[:n * WINDOW].reshape(n, WINDOW) ** 2).mean(1))


def db(level, usual):
    return 20 * np.log10(np.maximum(level, 1e-9) / usual)


def run(ask):
    out, name = Sockets(ask), "/data/music/cue-tone.wav"
    tone(ask.root + name)
    ask.js('tr("/Client/Librarian/AddToDatabaseAndLoadToDeck4").url = "file://%s"' % name)
    ask.until('opt("/Engine/Deck4/Track/SongLoaded").state && ms(4, "TrackLength") > 1000', 90)
    fader = lambda v: ask.js("tr('/Engine/Mixer/Channel4/Volume/Level').value = %g" % v)
    deck = lambda on: ask.js("tr('/Engine/Deck4/Play').state = %s" % ("true" if on else "false"))
    ask.js("tr('/Engine/Mixer/Channel4/PFL').state = true"); fader(1); ask.seek(4, 5); deck(True)

    def dvs(on):
        """Switches DVS on Deck 3 and gives the frame at which the hardware has changed over."""
        a = out.now(); ask.settings(**({"dvs_deck3": "auto", "dvs_start3": 0} if on else {}))
        for _ in range(200):
            time.sleep(0.1); w = out.read(a)[2]
            if len(w) and (w[-1] == 1) == on:
                return a + int(np.flatnonzero((w == 1) != on)[-1]) + 1 if ((w == 1) != on).any() else a
        ask.check(False, "the mixer hardware changes over when DVS goes %s" % ("on" if on else "off"))
        return a

    out.wait(1); dvs(False); out.wait(8)  # the sandbox starts with DVS on; the speakers need six seconds of music to come up
    a = out.wait(0); out.wait(2); master, phones, way = out.read(a)
    usual = float(np.median(levels(master))), float(np.median(levels(phones)))
    ask.check(min(usual) > 0.02 and not (way == 1).any(), "without DVS the tone is at the speakers and in the headphones (%.3f, %.3f)" % usual)
    fader(0); out.wait(1)

    def looked(what, at, seconds=7.0):
        out.wait(max(0.0, (at + seconds * RATE - out.now()) / RATE)); m, p, w = out.read(at, at + int(seconds * RATE))
        p, m = db(levels(p), usual[1]), db(levels(m), usual[0])
        live = int(np.argmax(p > -20))  # the short gap while the hardware changes over, or until the deck has started
        ask.say("     %s: headphones each second %s dB; speakers at most %.0f dB" % (what, " ".join("%.1f" % v for v in p[live::20]), m.max()))
        return p[live + 1:], m

    at = dvs(True); p, m = looked("DVS on, CUE alone", at, 5)
    during = float(np.median(p[-20:])); ask.check(-7 < during < -5, "with DVS the headphones are 6 dB quieter (%.1f dB)" % during)

    at = dvs(False); p, m = looked("DVS off while the CUE plays", at)
    ask.check(p.min() > during - 0.7, "the CUE is never quieter than it was with DVS (%.1f dB)" % p.min())
    ask.check(abs(p[-20:]).max() < 0.3, "and after six seconds it is as loud as without DVS, though no speaker plays (%.1f dB)" % p[-1])
    ask.check(np.diff(p).max() < 0.5, "it comes up without a step (at most %.2f dB in 50 ms)" % np.diff(p).max())
    ask.check(m.max() < -60, "the speakers stay silent")

    at = dvs(True); out.wait(3); deck(False); out.wait(1)
    at = dvs(False); out.wait(2)
    a = out.now(); deck(True); p, m = looked("DVS off in silence, the CUE begins after it", a)
    ask.check(p.min() > during - 0.7, "the CUE begins at its own level, not 10 dB down (%.1f dB)" % p.min())
    ask.check(abs(p[-20:]).max() < 0.3, "and is as loud as without DVS after six seconds (%.1f dB)" % p[-1])

    a = out.now(); fader(1); out.wait(8); m, p, _ = out.read(a); m, p = db(levels(m), usual[0]), db(levels(p), usual[1])
    live = int(np.argmax(m > -20)); ask.say("     then the fader opened: speakers each second %s dB" % " ".join("%.1f" % v for v in m[live + 1::20]))
    ask.check(m[live + 1:live + 6].max() < -8, "the speakers return quietly (%.1f dB)" % m[live + 1:live + 6].max())
    ask.check(np.diff(m[live + 1:]).max() < 0.5 and abs(m[-10:]).max() < 0.3, "and come up without a step to their own level (%.2f dB in 50 ms, %.1f dB at the end)" % (np.diff(m[live + 1:]).max(), m[-1]))
    ask.check(abs(p).max() < 0.5, "the headphones stay as they are meanwhile (at most %.2f dB)" % abs(p).max())
    assert not math.isnan(m[-1])
