#!/usr/bin/env python3
"""The measuring half of check_link_phase.py: two recordings that are a known time apart have to be found that far apart. Needs numpy (build host)."""

import struct
import sys
import tempfile
import unittest
from pathlib import Path

import numpy as np

sys.path.insert(0, str(Path(__file__).resolve().parent))
import check_link_phase as mod  # noqa: E402

BLOCK, START = 450, 5_000_000_000


def song(seconds: float, at: float) -> np.ndarray:
    """What check_link_phase.make_song() plays, at 48 kHz, from the second `at` on: a mark on every beat of 128 BPM, and noise that never repeats."""
    n = int(seconds * mod.RATE)
    t = np.arange(n) / mod.RATE + at
    beat = 60 / 128
    since = t - np.floor(t / beat) * beat
    x = np.where(since < 0.006, 0.4 * np.sin(2 * np.pi * (3000 * since + 500000 * since ** 2)) * np.sin(np.pi * since / 0.006) ** 2, 0.0)
    slow = np.interp(t, np.arange(0, 60, 1 / 6000), np.random.default_rng(5).standard_normal(60 * 6000))
    return x + 0.05 * slow


class LinkPhaseTest(unittest.TestCase):
    def setUp(self):
        self.folder = tempfile.TemporaryDirectory()
        self.addCleanup(self.folder.cleanup)

    def player(self, name: str, at: float, ppm: float = 0.0, pair: int = 0) -> mod.Recording:
        """A player that has the second `at` of the song in the room at the moment START, on a card that runs ppm millionths too fast."""
        d = Path(self.folder.name) / name
        d.mkdir()
        x = np.zeros((10 * mod.RATE // BLOCK * BLOCK, 4))
        x[:, 2 * pair] = x[:, 2 * pair + 1] = song(len(x) / mod.RATE, at)
        (d / "pcm.raw").write_bytes((x * 2147483647).astype("<i4").tobytes())
        rate = mod.RATE * (1 + ppm / 1e6)
        (d / "pcm.raw.t").write_bytes(b"".join(struct.pack("<3Q", i, BLOCK, int(START + (i + BLOCK) / rate * 1e9)) for i in range(0, len(x), BLOCK)))
        r = mod.Recording(d, 4)
        r.pair = pair
        return r

    def test_beats_are_found_as_far_apart_as_they_are(self):
        a = self.player("a", 10.0)
        for i, late in enumerate((0.0, 0.25, 9.375, -7.4)):
            b = self.player(f"b{i}", 10.0 - late / 1000 + 4 * 60 / 128, pair=1)  # another bar of the song: only its beats are compared
            got = mod.beats_apart(a, b, START + 5e9)
            self.assertAlmostEqual(got[0], late, delta=0.03)
            self.assertLess(got[1], 0.05)
            self.assertGreaterEqual(got[2], 4)

    def test_the_same_place_is_found_and_another_one_is_not(self):
        a = self.player("a", 10.0)
        got = mod.behind(a, self.player("near", 10.0 - 0.0094), START + 5e9)
        self.assertAlmostEqual(got[0], 9.4, delta=0.03)
        self.assertGreater(got[1], 0.95)
        self.assertLess(mod.behind(a, self.player("far", 10.0 + 8 * 60 / 128), START + 5e9)[1], 0.8)

    def test_a_faster_sound_card_is_no_shift_at_the_moment_of_the_look(self):
        """The times of the blocks say when a frame is heard: 40 millionths over five seconds are 0.2 ms, and they show."""
        a, b = self.player("a", 10.0), self.player("b", 10.0, ppm=40)
        self.assertAlmostEqual(mod.beats_apart(a, b, START + 5e9)[0], -0.2, delta=0.03)

    def test_silence_is_no_result(self):
        a, b = self.player("a", 10.0), self.player("b", 10.0)
        b.pair = 1
        self.assertIsNone(mod.beats_apart(a, b, START + 5e9))
        self.assertIsNone(mod.behind(a, b, START + 5e9))


if __name__ == "__main__":
    unittest.main()
