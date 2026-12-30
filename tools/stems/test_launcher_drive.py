"""#576: run-home-worker.sh with a drive: what reaches drive_stems.py, and when it asks. Stand-ins only: nothing is installed, no model, no port."""
import os
from pathlib import Path
import select
import subprocess
import tempfile
import time
import unittest

SCRIPT = Path(__file__).resolve().with_name('run-home-worker.sh')


@unittest.skipUnless(os.name == 'posix', 'POSIX launcher')
class LauncherDrive(unittest.TestCase):
    def setUp(self):
        t = tempfile.TemporaryDirectory()
        self.addCleanup(t.cleanup)
        self.home = Path(t.name)
        self.bin = self.home / 'venv' / 'bin'
        self.bin.mkdir(parents=True)
        self.said = self.home / 'said'
        # The venv's Python: every check it is asked for is fine; drive_stems.py notes its arguments, one a line.
        self.program(self.bin / 'python3', 'case "$1" in */drive_stems.py) shift; printf "%%s\\n" "$@" > "%s" ;; esac' % self.said)
        self.env = dict(PATH='%s:/usr/bin:/bin' % (self.home / 'first'), HOME=str(self.home), ENGINEX_STEMS_HOME=str(self.home), ENGINEX_STEMS_ENGINE='torch')
        (self.home / 'first').mkdir()

    def program(self, path, text):
        path.write_text('#!/bin/sh\n%s\n' % text)
        path.chmod(0o755)

    def answers(self, *lines):
        """The computer's own Python, which asks the question (drive_stems.py --offer, test_drive_stems.py): what the DJ chose."""
        self.program(self.home / 'first' / 'python3', 'echo "$2" >> "%s/asked"\n' % self.home + '\n'.join("echo '%s'" % x for x in lines))

    def run_it(self, *args, keys=None):
        if keys is None:
            r = subprocess.run(['sh', str(SCRIPT), *args], env=self.env, cwd=self.home, stdin=subprocess.DEVNULL, capture_output=True, text=True, timeout=30)
            return r.returncode, r.stdout + r.stderr
        import pty
        boss, end = pty.openpty()
        p = subprocess.Popen(['sh', str(SCRIPT), *args], env=self.env, cwd=self.home, stdin=end, stdout=end, stderr=end, start_new_session=True)
        os.close(end)
        os.write(boss, keys.encode())
        out, until = b'', time.monotonic() + 30
        while time.monotonic() < until:
            if select.select([boss], [], [], 0.1)[0]:
                try:
                    b = os.read(boss, 4096)
                except OSError:
                    break
                if not b:
                    break
                out += b
            elif p.poll() is not None:
                break
        rc = p.wait(timeout=5)
        os.close(boss)
        return rc, out.decode(errors='replace')

    def got(self):
        return self.said.read_text().splitlines() if self.said.exists() else None

    def test_every_word_reaches_the_program_in_any_order(self):
        rc, out = self.run_it('--better', '--drive', '/Volumes/MY STICK', '--playlists', '12 15', '--part', '1/2', '--quality', 'high', '--high-quality')
        self.assertEqual((rc, self.got()), (0, ['--drive', '/Volumes/MY STICK', '--better', '--quality', 'high', '--part', '1/2', '--playlists', '12 15']), out)
        rc, out = self.run_it('--drive', '/a', '--join', '/b c', '--list')
        self.assertEqual((rc, self.got()), (0, ['--drive', '/a', '--join', '/b c', '--list']), out)
        self.assertNotIn('LAN Stems worker', out)

    def test_words_that_do_not_fit(self):
        for args, words in ((['--better'], 'need --drive'), (['--part', '1/2'], 'need --drive'), (['--playlists', '3'], 'need --drive'), (['--drive'], 'missing value for --drive'),
                            (['hpss', '--drive', '/a'], 'made with demucs, not with hpss')):
            rc, out = self.run_it(*args)
            self.assertEqual((rc, self.got()), (2, None), args)
            self.assertIn(words, out)

    def test_the_question(self):
        self.answers('--drive', '/Volumes/MY STICK', '--better')
        for args in ([], ['--switch']):  # by hand in a terminal, and by a double click on the Mac
            self.said.unlink(missing_ok=True)
            rc, out = self.run_it(*args, keys='')
            self.assertEqual((rc, self.got()), (0, ['--drive', '/Volumes/MY STICK', '--better']), out)
            self.assertNotIn('Choose Stems mode', out)
        self.assertEqual((self.home / 'asked').read_text(), '--offer\n--offer\n')
        for words in (['--better', '--playlists', '3,12'], ['--playlists', '7'], []):  # discussion 554
            self.said.unlink(missing_ok=True)
            self.answers('--drive', '/Volumes/MY STICK', *words)
            rc, out = self.run_it(keys='')
            self.assertEqual((rc, self.got()), (0, ['--drive', '/Volumes/MY STICK', *words]), out)

    def test_ctrl_c_at_the_question(self):
        self.program(self.bin / 'enginex-stemsd', 'touch "%s/service"' % self.home)
        self.env['ENGINEX_STEMSD'] = str(self.bin / 'enginex-stemsd')
        for code, end in ((130, 130), (1, 0)):  # 1: the question itself did not work, the units are helped as always
            self.program(self.home / 'first' / 'python3', 'exit %d' % code)
            rc, out = self.run_it(keys='')
            self.assertEqual((rc, self.got(), (self.home / 'service').exists()), (end, None, code == 1), out)

    def test_as_always_without_a_drive_or_without_anybody(self):
        self.program(self.bin / 'enginex-stemsd', 'printf "%%s\\n" "$@" > "%s/service"' % self.home)
        self.env['ENGINEX_STEMSD'] = str(self.bin / 'enginex-stemsd')
        self.answers()  # no drive, or "help the units"
        rc, out = self.run_it('--switch', keys='2\n')
        self.assertEqual((rc, self.got()), (0, None), out)
        self.assertIn('Choose Stems mode', out)
        self.assertIn('-listen', (self.home / 'service').read_text())
        (self.home / 'asked').unlink()
        self.answers('--drive', '/x')
        for args, keys in (([], None), (['demucs'], '')):  # started by another program; or told what to do
            rc, out = self.run_it(*args, keys=keys)
            self.assertEqual((rc, self.got()), (0, None), out)
        self.assertFalse((self.home / 'asked').exists(), 'nobody is asked')

    def test_drive_only_never_starts_the_network_worker(self):
        self.program(self.bin / 'enginex-stemsd', 'touch "%s/service"' % self.home)
        self.env['ENGINEX_STEMSD'] = str(self.bin / 'enginex-stemsd')
        self.program(self.home / 'first' / 'python3', 'echo "$*" >> "%s/asked"\necho "Every song on STICK already has Stems." >&2\n' % self.home)
        rc, out = self.run_it('--drive-only', keys='\n')
        self.assertEqual((rc, self.got(), (self.home / 'service').exists()), (0, None, False), out)
        self.assertIn('already has Stems', out)
        self.assertNotIn('Choose Stems mode', out)
        self.assertIn('--offer --drive-only', (self.home / 'asked').read_text())


if __name__ == '__main__':
    unittest.main()
