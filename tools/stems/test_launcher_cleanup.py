"""Run the real launcher with local executable stand-ins only (no sockets or installs)."""
import os
from pathlib import Path
import signal
import subprocess
import sys
import tempfile
import time
import unittest


@unittest.skipUnless(os.name == 'posix', 'POSIX launcher')
class LauncherCleanup(unittest.TestCase):
    def test_worker_exit_stops_the_helper_and_preserves_status(self):
        script = Path(__file__).resolve().with_name('run-home-worker.sh')
        # Cloudflare's program is started and ended by enginex-stemsd itself (internal/stemsd, tunnel_test.go).
        for helper, rc in [('enginex-relay', 7), ('enginex-relay', 0)]:
            with self.subTest(helper=helper), tempfile.TemporaryDirectory() as td:
                home = Path(td)
                bindir = home / 'venv' / 'bin'
                bindir.mkdir(parents=True)
                # No actual package initialization, tunnel, or audio processing.
                (bindir / 'python3').write_text('#!/bin/sh\nexit 0\n')
                (bindir / helper).write_text(f'''#!{sys.executable}
from pathlib import Path
import signal, time
def stop(*args):
    Path("stopped").touch()
    raise SystemExit
signal.signal(signal.SIGTERM, stop)
Path("ready").touch()
time.sleep(10)
''')
                (bindir / 'stemsd').write_text(f'''#!{sys.executable}
from pathlib import Path
import time
for _ in range(300):
    if Path("ready").exists():
        raise SystemExit({rc})
    time.sleep(.01)
raise SystemExit(88)
''')
                for p in bindir.iterdir():
                    p.chmod(0o755)
                env = dict(PATH=f'{bindir}:/usr/bin:/bin', HOME=td,
                           ENGINEX_STEMS_HOME=td, ENGINEX_STEMS_SESSIONS='1',
                           ENGINEX_RELAY=str(bindir / 'enginex-relay'),
                           ENGINEX_STEMSD=str(bindir / 'stemsd'))
                p = subprocess.Popen(['sh', str(script), '--with-tunnel', 'hpss'],
                                     env=env, cwd=td, start_new_session=True,
                                     stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
                try:
                    self.assertEqual(p.wait(timeout=6), rc)
                    self.assertTrue((home / 'ready').exists())
                    for _ in range(100):
                        if (home / 'stopped').exists():
                            break
                        time.sleep(.01)
                    self.assertTrue((home / 'stopped').exists(), 'launcher left helper running')
                finally:
                    try:
                        os.killpg(p.pid, signal.SIGKILL)
                    except ProcessLookupError:
                        pass
                    p.wait(timeout=3)
