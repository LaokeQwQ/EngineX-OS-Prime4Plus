"""High tones on a deck that a control record drives, with Key Lock on (#333), at the output of the real Engine.

    SBX_REC=/tmp/feel.rec SBX_ASK=tools/az01-packer/dvs-treble-check.py tools/az01-packer/dvs-sandbox.sh <dir> serato_2a

No record runs exactly evenly, so the place that is read lies nearly always between two samples of the stretcher's sound. Engine draws a straight line there and goes on at a whole
sample at every new speed: a tone of 5 kHz then has a rough edge, 18 to 34 dB under it. The song has 440 Hz on the left and 5 kHz on the right. What is heard beside the
5 kHz has to be about as little as with Key Lock off (-45 dB) on a usual record; on one whose hole is off its centre the stretcher gets another speed for every block, which
costs a few dB. And the tone keeps its key.
"""
import time
import wave

import numpy as np
from dvs_ask import RATE, UP, beats, turning

LOW, HIGH, SPEED = 440.0, 5000.0, 1.04


def song(path, seconds=200):
    beats(path, 120, seconds)  # so that Engine finds its tempo
    with wave.open(path) as w:
        pcm = np.frombuffer(w.readframes(w.getnframes()), "<i2").reshape(-1, 2).copy()
    t, a = np.arange(len(pcm)) / RATE, 30 * RATE
    for side, hz in enumerate((LOW, HIGH)):
        pcm[a:, side] = (11000 * np.sin(2 * np.pi * hz * t)).astype("<i2")[a:]
    with wave.open(path, "wb") as w:
        w.setnchannels(2); w.setsampwidth(2); w.setframerate(RATE); w.writeframes(pcm.tobytes())


def judge(x, rate, hz):
    """What lies more than 1 % beside the tone, in dB under it, and how far the tone is from its key, in cents."""
    f = np.abs(np.fft.rfft(x * np.hanning(len(x)))) ** 2; hzs = np.fft.rfftfreq(len(x), 1 / rate)
    tone = np.abs(hzs - hz) < 0.01 * hz; beside = (hzs > hz * 0.5) & (hzs < hz * 1.5) & ~tone
    z = np.convolve(x * np.exp(-2j * np.pi * hz * np.arange(len(x)) / rate), np.hanning(int(rate * 0.004)), "valid"); step = int(rate * 0.005)
    turn = np.median(np.angle(z[step::step] * np.conj(z[:-step:step][:len(z[step::step])]))) / (2 * np.pi * 0.005)
    return 10 * np.log10(f[beside].sum() / f[tone].sum()), 1200 * np.log2(1 + turn / hz)


def run(ask):
    d, name = ask.deck, "/data/music/treble.wav"
    song(ask.root + name)
    ask.js('tr("/Client/Librarian/AddToDatabaseAndLoadToDeck%d").url = "file://%s"' % (d, name))
    ask.until('opt("/Engine/Deck%d/Track/SongLoaded").state && opt("/Engine/Deck%d/Track/SongAnalyzed").state && ms(%d, "TrackLength") > 1000' % (d, d, d), 90)
    ask.seek(d, 60); time.sleep(0.4)
    ask.js('tr("/Engine/Deck%d/Track/KeyLock").state = true' % d)
    off_centre = SPEED * (1 + 0.006 * np.sin(2 * np.pi * np.arange(9 * RATE) / RATE / 1.8))
    ask.record("serato_2a", [(100.0, turning(SPEED, 9)), (UP, 0.0001), (120.0, off_centre), (UP, 0.0001), (140.0, turning(SPEED, 6))])
    ask.start(); ask.at(18.0); ask.js('tr("/Engine/Deck%d/Track/KeyLock").state = false' % d); ask.at(23.9); time.sleep(0.6); ask.stop(1.0)
    rec = np.fromfile(ask.root + "/tmp/feel.rec", "<i4").reshape(-1, 2) / 2.0 ** 31; idx = np.fromfile(ask.root + "/tmp/feel.rec.idx", "<u8").reshape(-1, 2).astype(int)
    shift, rate = int(np.median(idx[:, 0] - idx[:, 1])), ask.input_rate()
    for what, a, b, key, most in (("Key Lock off", 19.5, 23.5, SPEED, -40), ("a usual record", 3.0, 8.8, 1.0, -40), ("a record off its centre", 12.0, 17.5, 1.0, -35)):
        i, j = (int(x * rate) - shift for x in (a, b))
        (low, low_cents), (high, cents) = judge(rec[i:j, 0], rate, LOW * key), judge(rec[i:j, 1], rate, HIGH * key)
        ask.check(high < most and abs(cents) < 6 and abs(low_cents) < 6, "%-24s beside 5 kHz: %.1f dB; beside 440 Hz: %.1f dB; off the key by %+.1f and %+.1f cents" % (what, high, low, cents, low_cents))
