"""wheel_display.py: what a jog wheel's display was sent, read back from the fixture's log."""
import importlib.util
import os
from pathlib import Path
import struct
import tempfile
import unittest

HERE = Path(__file__).resolve().parent
spec = importlib.util.spec_from_file_location("wheel_display", HERE / "wheel_display.py")
wheel_display = importlib.util.module_from_spec(spec)
spec.loader.exec_module(wheel_display)


def record(which, t, message):
    return struct.pack("<BQI", which, round(t * 1e6), len(message)) + message


def piece(slot, n, colour):
    return bytes((0xF0, 0, 2, 0x0B, 0x10, 8, 0x0C, 1, 0, slot, 0, n, 0, 0, 0, 0)) + bytes([colour]) * 60 + b"\xF7"


def shown(parts, cover):
    return bytes((0xF0, 0, 2, 0x0B, 0x10, 8, 0x0A, 0, 4, parts, 0, cover, 13, 0xF7))


class WheelDisplayTest(unittest.TestCase):
    def test_covers_and_what_is_shown(self):
        log = record(1, 0.5, shown(2, 0)) + record(0, 1, shown(3, 0))
        for start, colour in ((1.1, 5), (1.2, 6), (1.3, 5)):  # one right after the other
            log += b"".join(record(0, start + k / 100, piece(1, k, colour)) for k in range(4))
        log += record(0, 1.4, shown(1, 1)) + b"\0\1\2"  # and a record that is still being written
        with tempfile.TemporaryDirectory() as d:
            path = os.path.join(d, "log")
            Path(path).write_bytes(log)
            wheels = wheel_display.read(path)
        left, right = wheels[0], wheels[1]
        self.assertEqual([c["pieces"] for c in left.covers], [4, 4, 4])
        sums = [c["sum"].hexdigest() for c in left.covers]
        self.assertTrue(sums[0] == sums[2] != sums[1])
        self.assertEqual(left.cover(), 1)
        self.assertEqual((right.covers, right.cover(), right.logo), ([], 0, True))


if __name__ == "__main__":
    unittest.main()
