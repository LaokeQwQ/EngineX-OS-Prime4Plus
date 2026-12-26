#!/usr/bin/env python3
"""Sandbox only: four short WAV files (a 120 BPM kick, so Engine's analysis finishes and the deck shows time, key and BPM) with long
names (hdr-<n>-<title>.wav), for doc-shots.sh DOC_SHOT_DECK_HEADER=1. The probe puts the long title and artist where the stock deck
reads them (the sandbox library has no tags for these files). Usage: deck-header-fixture.py <new dir>"""
import array, math, sys, wave
from pathlib import Path

TITLES = [
    "Extraordinarily Long Track Title Number One",
    "Another Remarkably Lengthy Song Name That Keeps Going",
    "Third Deck Track With A Title Far Longer Than Any Header",
    "Fourth Track Of The Evening Also Quite Long Indeed",
]

def main():
    out = Path(sys.argv[1]); out.mkdir(parents=True)
    rate, seconds = 44100, 24
    for i, title in enumerate(TITLES, 1):
        buf = array.array("h", [0] * (rate * seconds * 2))
        for beat in range(int(seconds * 2)):
            s = int(beat * 0.5 * rate)
            for n in range(rate // 8):
                v = int(12000 * math.exp(-n / 900.0) * math.sin(2 * math.pi * (55 + 40 * math.exp(-n / 500.0)) * n / rate))
                buf[(s + n) * 2] = v; buf[(s + n) * 2 + 1] = v
        with wave.open(str(out / f"hdr-{i}-{title.replace(' ', '-')}.wav"), "wb") as w:
            w.setnchannels(2); w.setsampwidth(2); w.setframerate(rate); w.writeframes(buf.tobytes())

if __name__ == "__main__":
    main()
