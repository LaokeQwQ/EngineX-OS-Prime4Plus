#!/usr/bin/env python3
"""Mixed-frame decoder regression: AVDEC points to a helper with compatible libav.
FFmpeg/ffprobe are used to create/check synthetic fixtures and reference PCM.
"""
import array
import os
import pathlib
import shlex
import struct
import subprocess
import tempfile
import unittest
import wave


def run(cmd, *args):
    return subprocess.run(cmd + list(args), stdout=subprocess.PIPE, stderr=subprocess.PIPE)


class MixedFrames(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        if not os.environ.get("AVDEC"):
            raise unittest.SkipTest("set AVDEC to a helper with compatible libav")
        cls.cmd = shlex.split(os.environ["AVDEC"])
        p = run(cls.cmd, "--check")
        if p.returncode != 0:
            raise RuntimeError(p.stderr.decode())

    def test_changes_rate_and_layout(self):
        with tempfile.TemporaryDirectory() as d:
            paths = []
            for i, (rate, channels) in enumerate(((44100, 1), (48000, 2))):
                path = pathlib.Path(d) / f"{i}.mp3"
                subprocess.run(["ffmpeg", "-v", "error", "-f", "lavfi", "-i",
                                f"sine=frequency=1000:sample_rate={rate}:duration=2",
                                "-ac", str(channels), "-c:a", "libmp3lame",
                                "-write_xing", "0", "-id3v2_version", "0", str(path)], check=True)
                paths.append(path)
            mixed = pathlib.Path(d) / "mixed.mp3"
            mixed.write_bytes(b"".join(p.read_bytes() for p in paths))
            ref = subprocess.check_output(["ffmpeg", "-v", "error", "-i", str(mixed),
                                           "-ac", "1", "-ar", "22050", "-f", "f32le", "-"])
            # Test CLI and worker (EXA2) paths on actual decoder frames.
            p = run(self.cmd, str(mixed), "22050")
            path = os.fsencode(mixed)
            req = b"REQ1" + struct.pack("<III", 0, 22050, len(path)) + path
            worker = subprocess.run(self.cmd + ["--worker"], input=req, stdout=subprocess.PIPE, stderr=subprocess.PIPE)
            self.assertEqual(worker.returncode, 0, worker.stderr)
            self.assertEqual(worker.stdout[:8], b"EXW1\x01\x00\x00\x00")
            payload, pos, types = b"", 8, []
            while pos < len(worker.stdout):
                t, n = struct.unpack_from("<cI", worker.stdout, pos)
                pos += 5
                if t == b"D":
                    payload += worker.stdout[pos:pos+n]
                types.append(t)
                pos += n
            self.assertEqual(types[-1], b"E")
            self.assertEqual(p.returncode, 0, p.stderr)
            self.assertEqual(payload, p.stdout)
            values = array.array("f", p.stdout)
            print("mixed decoded samples:", len(values), "reference:", len(ref)//4)
            # FFmpeg 4.4 and host FFmpeg may differ by a small number of edge samples.
            self.assertLessEqual(abs(len(values) - len(ref)//4), 128)
            for start in (5000, 55000):
                section = values[start:start+22050]
                hz = sum(a <= 0 < b for a, b in zip(section, section[1:]))
                print("positive crossings per second at", start, ":", hz)
                self.assertLessEqual(abs(hz - 1000), 2)
            # A native-rate request also leaves the fast path on change.
            native = run(self.cmd, str(mixed), "0")
            self.assertEqual(native.returncode, 0, native.stderr)
            native_ref = subprocess.check_output(["ffmpeg", "-v", "error", "-i", str(mixed),
                                                  "-ac", "1", "-ar", "44100", "-f", "f32le", "-"])
            self.assertLessEqual(abs(len(native.stdout) - len(native_ref))//4, 256)

    def test_regular_slice(self):
        with tempfile.TemporaryDirectory() as d:
            path = os.path.join(d, "normal.wav")
            data = struct.pack("<hh", 1000, -1000) * (6 * 44100)
            with wave.open(path, "wb") as wav:
                wav.setparams((2, 2, 44100, 0, "NONE", "not compressed"))
                wav.writeframes(data)
            for start in (0, 1234, 150000, 263000):
                p = run(self.cmd, "--slice", path, str(start), "2000")
                self.assertEqual(p.returncode, 0, p.stderr)
                expected = min(2000, 6*44100-start)
                self.assertEqual(p.stdout, b"EXS1" + struct.pack("<III", 44100, 2, expected)
                                 + data[start*4:(start+expected)*4])

    def test_slice_range_overflow(self):
        p = run(self.cmd, "--slice", "not-opened.wav", str(2**63-2), "2")
        self.assertEqual(p.returncode, 2, p.stderr)
        self.assertIn(b"invalid slice range", p.stderr)


if __name__ == "__main__":
    unittest.main()
