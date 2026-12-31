"""Synthetic activity only: timing, suppression and the optional MP4 padding used by Vocal Radar."""
import io
import struct
import unittest
import zlib

import drive_stems as d

try:
    import numpy as np
except ImportError:
    np = None


@unittest.skipIf(np is None, 'needs NumPy')
class VocalActivity(unittest.TestCase):
    def test_sample_clock_and_leakage(self):
        for rate in d.RATES:
            with self.subTest(rate=rate):
                edge = lambda i: rate * i // 8
                y = np.zeros((4, 2, edge(4) + 1), dtype=np.float32)
                y[0, :, edge(1):edge(2)] = .1
                y[0, :, edge(2):edge(3)] = .001  # very quiet tail
                y[0, :, edge(3):edge(4)] = .04
                y[2, :, edge(3):edge(4)] = .5    # residual drums, not a lead vocal
                y[0, :, -1] = .1
                original = y.copy()
                radar = d.VocalEnvelope(rate)
                for i in range(0, y.shape[-1], 137):
                    radar.feed(y[:, :, i:i + 137])
                self.assertEqual(radar.finish(y.shape[-1]), bytes([0, 100, 0, 0, 100]))
                np.testing.assert_array_equal(y, original)

    def test_last_frame_after_fractional_boundary(self):
        for rate in d.RATES:
            for n in (rate // 8, rate // 8 + 1):
                radar = d.VocalEnvelope(rate)
                radar.feed(np.zeros((4, 2, n), dtype=np.float32))
                self.assertEqual(len(radar.finish(n)), (n * 8 + rate - 1) // rate)

    def test_no_partial_envelope(self):
        for samples, frames in [(1001, 1001), (999, 1000), (1000, 1000)]:
            radar = d.VocalEnvelope(8000)
            radar.MAX_BINS = 1
            y = np.zeros((4, 2, samples), dtype=np.float32)
            if samples == frames == 1000:
                y[2, 0, -1] = np.nan
            radar.feed(y)
            self.assertEqual(radar.finish(frames), b'')


class RadarPadding(unittest.TestCase):
    @staticmethod
    def file(levels, limit=None):
        out = io.BytesIO()
        writer = d.StemsFile(out, 8000, limit)
        for i in range(3):
            writer.packet(bytes([i + 1]) * 144)
        writer.finish(2000, levels)
        return out.getvalue()

    def test_only_moov_size_changes(self):
        old, new = self.file(b''), self.file(bytes([0, 100]))
        at = 36 + struct.unpack_from('>I', old, 36)[0]
        self.assertEqual(new[:at], old[:at])
        self.assertEqual(new[at + 4:len(old)], old[at + 4:])
        self.assertEqual(struct.unpack_from('>I4s', new, at), (len(new) - at, b'moov'))
        self.assertEqual(struct.unpack_from('>I4s', new, len(old)), (30, b'free'))
        self.assertEqual(new[-22:-20], bytes([0, 100]))
        magic, ms, count, check = struct.unpack_from('>8sIII', new, -20)
        self.assertEqual((magic, ms, count), (b'EXVR0001', 250, 2))
        self.assertEqual(check, zlib.crc32(new[44:76] + new[at-32:at] + struct.pack('>I', at-44) + new[-22:-4]))
        self.assertEqual(self.file(bytes([0, 100]), len(old)), old)
        self.assertEqual(self.file(bytes([0, 101])), old)
        self.assertEqual(self.file(bytes([0])), old)
