"""start-stems.sh, the launcher that asks (by jacekruf, #597): what it hands to run-home-worker.sh for each way through its questions, with keys typed into a
real terminal. A stand-in takes the helper's place: nothing is installed and no Stems are made."""
import os
from pathlib import Path
import platform
import select
import shutil
import subprocess
import tempfile
import time
import unittest

SCRIPT = Path(__file__).resolve().with_name('start-stems.sh')
SHELLS = sorted({s for s in ('/bin/bash', shutil.which('bash')) if s and os.path.exists(s)})  # a Mac's own one is version 3.2


@unittest.skipUnless(os.name == 'posix' and SHELLS, 'a POSIX launcher')
class StartStems(unittest.TestCase):
    def setUp(self):
        t = tempfile.TemporaryDirectory()
        self.addCleanup(t.cleanup)
        self.top = Path(t.name).resolve()
        self.stems = self.top / 'the package' / 'stems'
        self.stems.mkdir(parents=True)
        shutil.copy(SCRIPT, self.stems)
        (self.stems / 'drive_stems.py').write_text('')
        self.said = self.top / 'said'
        (self.stems / 'run-home-worker.sh').write_text('#!/bin/sh\n{ echo "--"; for a in "$@"; do printf "%%s\\n" "$a"; done; } >> "%s"\necho HELPER\n' % self.said)
        self.plain, self.space = self.top / 'PLAIN', self.top / 'MY STICK'
        for d in (self.plain, self.space, self.top / 'home'):
            d.mkdir()

    def go(self, *keys, shell=None, term='xterm', extra_env=None, script=None):
        """Types each of `keys` once the script is waiting; returns (exit code, screen, the calls of the helper)."""
        import pty
        self.said.unlink(missing_ok=True)
        boss, end = pty.openpty()
        env = {'PATH': '/usr/bin:/bin', 'HOME': str(self.top / 'home'), 'TERM': term}
        if extra_env:
            env.update(extra_env)
        p = subprocess.Popen([shell or SHELLS[-1], script or str(self.stems / SCRIPT.name)], cwd=self.top, stdin=end, stdout=end, stderr=end, start_new_session=True,
                             env=env)
        os.close(end)
        out, asked = b'', 0

        def read(done, most):
            nonlocal out
            until = time.monotonic() + most
            while time.monotonic() < until and not done():
                if select.select([boss], [], [], 0.05)[0]:
                    try:
                        b = os.read(boss, 4096)
                    except OSError:
                        return
                    if not b:
                        return
                    out += b
        for k in keys:
            read(lambda: out[asked:].rstrip(b'\x1b[?2004h').endswith((b': ', b':')) or p.poll() is not None, 10)
            asked = len(out)
            try:
                for part in k.split('\t'):  # after TAB the shell needs a moment
                    os.write(boss, part.encode())
                    if part is not k.split('\t')[-1]:
                        os.write(boss, b'\t')
                        time.sleep(0.3)
            except OSError:
                break
            time.sleep(0.05)
        read(lambda: False, 10)
        try:
            rc = p.wait(10)
        except subprocess.TimeoutExpired:
            p.kill()
            p.wait()
            rc = None
        os.close(boss)
        calls = [c.strip('\n').split('\n') for c in self.said.read_text().split('--\n')[1:]] if self.said.exists() else []
        return rc, out.decode(errors='replace'), calls

    def test_list_and_copy(self):
        for shell in SHELLS:
            with self.subTest(shell):
                rc, out, calls = self.go('2\n', f'{self.plain}\n', shell=shell)
                self.assertEqual((rc, calls), (0, [['--drive', str(self.plain), '--list']]), out)
                rc, out, calls = self.go('3\n', f'{self.plain}\n', f'{self.space}/\n', 'Y\n', shell=shell)
                self.assertEqual((rc, calls), (0, [['--drive', str(self.plain), '--join', str(self.space)]]), out)

    def test_a_folder_with_a_space_however_it_is_written(self):
        # As it was sent, TAB led to "Drive path does not exist": a shell puts a backslash before the space, and macOS Terminal puts a space behind a dragged folder.
        for typed in ('MY\t\n', "'%s'\n" % self.space, '"%s" \n' % self.space, str(self.space).replace(' ', '\\ ') + '\n',
                      str(self.space).replace(' ', '\\ ') + ' \n', f'{self.space}\n'):
            for shell in SHELLS:
                with self.subTest(typed=typed, shell=shell):
                    rc, out, calls = self.go('2\n', typed, shell=shell)
                    self.assertEqual((rc, calls), (0, [['--drive', str(self.space), '--list']]), out)
        rc, out, calls = self.go('2\n', f'{self.plain} \n')
        self.assertEqual((rc, calls), (0, [['--drive', str(self.plain), '--list']]), out)
        trailing = self.top / 'STICK '
        trailing.mkdir()
        for typed in (str(trailing).replace(' ', '\\ ') + '\n', str(trailing).replace(' ', '\\ ') + ' \n'):
            with self.subTest(typed=typed):
                rc, out, calls = self.go('2\n', typed)
                self.assertEqual((rc, calls), (0, [['--drive', str(trailing), '--list']]), out)
        (self.top / 'home' / 'usb').mkdir()
        rc, out, calls = self.go('2\n', '~/usb\n')
        self.assertEqual((rc, calls), (0, [['--drive', str(self.top / 'home' / 'usb'), '--list']]), out)

    def test_a_wrong_answer_is_asked_again(self):
        rc, out, calls = self.go('\n', '4\n', '2\n', 'nowhere\n', '\n', f'{self.plain}\n')
        self.assertEqual((rc, calls), (0, [['--drive', str(self.plain), '--list']]), out)
        self.assertIn('There is no such folder: nowhere', out)

    def test_the_same_drive_twice(self):
        rc, out, calls = self.go('3\n', f'{self.plain}\n', f'{self.plain}/\n')
        self.assertEqual((rc, calls), (1, []), out)
        self.assertIn('must be different', out)

    def test_everything_it_asks_for_new_stems(self):
        for shell in SHELLS:
            with self.subTest(shell):
                rc, out, calls = self.go('1\n', f'{self.space}\n', '2\n', '2\n', 'y\n', '12, x\n', '12, 15\n', '3\n', 'y\n', shell=shell)
                self.assertEqual(rc, 0, out)
                self.assertEqual(calls, [['--drive', str(self.space), '--engine', 'torch', '--list'],
                                         ['--drive', str(self.space), '--engine', 'torch', '--quality', 'high', '--high-quality', '--better', '--playlists', '12, 15', '--part', '2/2']], out)
        rc, out, calls = self.go('1\n', f'{self.plain}\n', '1\n', '1\n', ' \n', '1\n', 'yes\n')
        self.assertEqual((rc, calls), (0, [['--drive', str(self.plain), '--engine', 'auto', '--list'],
                                           ['--drive', str(self.plain), '--engine', 'auto', '--quality', 'standard', '--part', '1/1']]), out)

    def test_every_part(self):
        for key, part in enumerate(('1/1', '1/2', '2/2', '1/3', '2/3', '3/3'), 1):
            rc, out, calls = self.go('1\n', f'{self.plain}\n', '1\n', '1\n', '\n', f'{key}\n', 'y\n')
            self.assertEqual((rc, calls[-1][-2:]), (0, ['--part', part]), out)

    def test_no_and_the_end_of_input_start_nothing(self):
        rc, out, calls = self.go('1\n', f'{self.plain}\n', '1\n', '1\n', '\n', '1\n', 'n\n')
        self.assertEqual((rc, len(calls)), (0, 1), out)  # the list only
        self.assertIn('Nothing was started', out)
        rc, out, calls = self.go('\x04')
        self.assertEqual((rc, calls), (0, []), out)

    def test_a_terminal_that_cannot_be_cleared(self):
        # As it was sent it ended there without a word.
        rc, out, calls = self.go('2\n', f'{self.plain}\n', term='dumb')
        self.assertEqual((rc, len(calls)), (0, 1), out)

    def test_mlx_is_offered_on_apple_silicon_only(self):
        rc, out, calls = self.go('1\n', f'{self.plain}\n', '3\n', '\x04')
        mac = platform.system() == 'Darwin' and platform.machine() == 'arm64'
        self.assertEqual('MLX' in out, mac)
        self.assertEqual('Please type a number from 1 to 2.' in out, not mac, out)

    def test_cdpath_does_not_divert_relative_paths(self):
        elsewhere = self.top / 'elsewhere'
        (elsewhere / 'the package' / 'stems').mkdir(parents=True)
        (elsewhere / 'PLAIN').mkdir(parents=True)
        for shell in SHELLS:
            with self.subTest(shell):
                rc, out, calls = self.go('2\n', 'PLAIN\n', shell=shell, extra_env={'CDPATH': f'{elsewhere}:.'}, script='the package/stems/start-stems.sh')
                self.assertEqual((rc, calls), (0, [['--drive', str(self.plain), '--list']]), out)

    def test_not_in_a_terminal(self):
        r = subprocess.run([SHELLS[-1], str(self.stems / SCRIPT.name)], stdin=subprocess.DEVNULL, capture_output=True, text=True, timeout=20)
        self.assertEqual(r.returncode, 1)
        self.assertIn('interactive Terminal', r.stdout)


if __name__ == '__main__':
    unittest.main()
