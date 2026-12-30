"""Offline controls for the optional release-gate round trip."""
import contextlib
import importlib.util
import io
import socket
import struct
import sys
import time
import subprocess
from pathlib import Path
import tempfile
import unittest

HERE = Path(__file__).resolve().parent
spec = importlib.util.spec_from_file_location("wayback", HERE / "gate_wayback.py")
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)


class WayBack(unittest.TestCase):
    def test_round_trip_opt_in(self):
        for gate in ["release-gate.sh", "release-gate-gen2.sh"]:
            text = (HERE / gate).read_text()
            self.assertIn('[ "${GATE_BACK:-0}" != 1 ] || wayback_round_trip', text)
            self.assertGreater(text.index("|| wayback_round_trip"), text.index("--phase boot2"))

    @unittest.skipUnless(sys.platform.startswith("linux"), "AZ04 gate runs on Linux")
    def test_splash_accepts_shutdown_packets(self):
        with tempfile.TemporaryDirectory() as d:
            path = Path(d) / "az0x-splash-control"
            with subprocess.Popen([sys.executable, str(HERE / "gate_wayback.py"), d, "splash", d],
                                  stdout=subprocess.PIPE, text=True) as server:
                try:
                    for _ in range(100):
                        if path.is_socket():
                            break
                        time.sleep(0.02)
                    with socket.socket(socket.AF_UNIX, socket.SOCK_SEQPACKET) as client:
                        client.connect(str(path))
                        client.sendall(b"test")
                    import select
                    self.assertTrue(select.select([server.stdout], [], [], 3)[0])
                    self.assertEqual(server.stdout.readline().strip(), "splash received 4 bytes")
                finally:
                    server.terminate()

    def test_settings_corruption(self):
        with tempfile.TemporaryDirectory() as d:
            p = Path(d) / "settings.conf"
            p.write_text("lang=en\nupfader_echo=1\n")
            saved = module.settings(p)
            for damaged in ["", "lang=en\n", "lang=en\nupfader_echo=0\n", "lang=en\nupfader_echo=1\nlang=fr\n"]:
                p.write_text(damaged)
                with self.assertRaises(ValueError):
                    module.compare(saved, p)

    def test_same_count_cannot_mask_lost_data(self):
        expected = [[1, 80, "cue A"], [2, 20, "cue B"]]
        self.assertEqual(module.row_difference(expected, [(2, 20, "cue B"), (1, 80, "cue A")]), [])
        self.assertEqual(module.row_difference(expected, [(1, 80, ""), (2, 0, "cue B")]), [1, 2])
        self.assertEqual(module.row_difference(expected, [(1, 80, "cue A"), (3, 20, "cue B")]), [2, 3])
        with self.assertRaises(ValueError):
            module.row_difference(expected, [expected[0], expected[0]])

    def test_opt_in_phase_whitelist(self):
        for flag in ["", "0", "1", "yes"]:
            proc = subprocess.run(["bash", "-eu", "-c", """
                source "$1"
                GATE_BACK=$2
                for name in old new boot2 leave back forward; do
                    if wayback_phase; then echo "$name"; fi
                done
            """, "test", str(HERE / "gate-wayback.sh"), flag], check=True, capture_output=True, text=True)
            self.assertEqual(proc.stdout.split(), ["leave", "back", "forward"] if flag == "1" else [])

    def test_recording_with_silence_or_one_spike_fails(self):
        with tempfile.TemporaryDirectory() as d, contextlib.redirect_stdout(io.StringIO()):
            base = Path(d)
            pcm = base / "record.raw"
            signal = struct.pack("<ii", 1 << 28, -(1 << 28))
            for data, want in [(bytes(40000), "FAIL"), (signal + bytes(40000), "FAIL"), (signal * 2000, "PASS")]:
                pcm.write_bytes(data)
                module.audio(base, pcm, "back")
                line = (base / "results.txt").read_text().splitlines()[-1]
                self.assertTrue(line.startswith(want + " back: PCM"), line)

    def test_new_qml_error_in_an_otherwise_familiar_log(self):
        first = "[W] qrc:/Settings.qml:17: TypeError: was already here\n"
        after = first + "[W] qrc:/Track.qml:2: ReferenceError: missing\n"
        self.assertEqual(module.errors(first) - module.errors(first), set())
        self.assertEqual(len(module.errors(after) - module.errors(first)), 1)
