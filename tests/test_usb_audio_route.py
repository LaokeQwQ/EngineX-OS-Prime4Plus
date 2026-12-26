"""The long-lived DAC loop must not hold the Web Console request's pipes open."""
from pathlib import Path
import subprocess
import tempfile
import time
import unittest


class RouteDescriptors(unittest.TestCase):
    def test_apply_returns_while_loop_is_running(self):
        script = Path(__file__).resolve().parents[1] / 'rootfs-overlay/usr/sbin/enginex-usb-audio'
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            for name, cmd in [('modprobe', 'exit 0'),
                              ('alsaloop', 'touch running; i=0; '
                               'while [ ! -f done ] && [ "$i" -lt 250 ]; do '
                               'i=$((i+1)); sleep .02; done; touch stopped')]:
                f = root / name
                f.write_text('#!/bin/sh\n' + cmd + '\n')
                f.chmod(0o755)
            env = dict(PATH=f'{td}:/usr/bin:/bin', ENGINEX_USB_AUDIO_PIDFILE=str(root / 'pid'))
            # Like exec.Command(...).CombinedOutput in pkg/broadcast/usbaudio.go.
            p = subprocess.Popen(['sh', str(script), 'route-dac', 'hw:2,0'], cwd=td, env=env,
                                 stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
            try:
                self.assertEqual(p.wait(timeout=3), 0)
                self.assertTrue((root / 'pid').is_file())
                for _ in range(100):
                    if (root / 'running').exists():
                        break
                    time.sleep(.01)
                self.assertTrue((root / 'running').exists())
                try:
                    text, _ = p.communicate(timeout=1)
                except subprocess.TimeoutExpired:
                    self.fail("background alsaloop inherited the request pipe")
                self.assertIn('Routed loopback', text)
            finally:
                (root / 'done').touch()
                p.communicate(timeout=3)
                for _ in range(100):
                    if (root / 'stopped').exists():
                        break
                    time.sleep(.01)
