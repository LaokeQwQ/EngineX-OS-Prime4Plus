#!/usr/bin/env python3
"""Sandbox only (gig-driver.py), never shipped: the four songs of the set. Every song has steady tones of its own and a short burst of its own on each beat,
so that the driver can tell from the mix which deck plays, how loud its lows, mids and highs are, and where its beat is.
and fresh-*.wav, short ones that nobody has analysed.
    gig-songs.py <folder> [seconds] [fresh ones]"""
import sys
import wave

import numpy as np

RATE = 44100
# tempo, lows, mids, the burst on the beat (Hz)
SONGS = {1: (120, 52, 440, 4000), 2: (124, 67, 607, 5500), 3: (126, 83, 829, 7500), 4: (128, 101, 1129, 10000)}


def song(n, seconds):
    bpm, low, mid, high = SONGS[n]
    t = np.arange(int(seconds * RATE)) / RATE
    at = np.mod(t, 60 / bpm)
    hit = np.where(at < 0.002, 0.5 - 0.5 * np.cos(np.pi * at / 0.002), np.exp(-(at - 0.002) / 0.012)) * np.sin(2 * np.pi * high * at)
    x = 0.07 * np.sin(2 * np.pi * low * t) + 0.05 * np.sin(2 * np.pi * mid * t) + 0.09 * hit
    edge = int(0.05 * RATE)
    x[:edge] *= np.linspace(0, 1, edge)
    x[-edge:] *= np.linspace(1, 0, edge)
    return x


def write(path, x):
    with wave.open(path, "wb") as w:
        w.setnchannels(2), w.setsampwidth(2), w.setframerate(RATE)
        w.writeframes(np.repeat(x[:, None], 2, axis=1).tobytes())


if __name__ == "__main__":
    for n in SONGS:
        x = (song(n, float(sys.argv[2]) if len(sys.argv) > 2 else 330) * 32767).round().astype("<i2")
        for copy in "ab":
            write("%s/gig-%d%s.wav" % (sys.argv[1], n, copy), x)
    for i in range(int(sys.argv[3]) if len(sys.argv) > 3 else 12):
        write("%s/fresh-%02d.wav" % (sys.argv[1], i + 1), (song(1 + i % 4, 90) * 32767).round().astype("<i2"))
