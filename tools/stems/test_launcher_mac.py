"""The three files that a DJ double-clicks on a Mac (STEMS-LAN, STEMS-SD, STEMS-REMOTE, given by Andrea Piccione, discussion 554): each starts the
helper beside it with its own words, keeps the Mac awake, and finds the newest installer when it was copied to the Desktop. Stand-ins only."""
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest

HERE = Path(__file__).resolve().parent
WANT = {'LAN': 'demucs --high-quality', 'SD': '--drive-only', 'REMOTE': '--high-quality --with-tunnel'}
ARCH = 'arm64' if (os.uname().machine in ('arm64', 'aarch64') or
                   (os.uname().sysname == 'Darwin' and
                    subprocess.run(['/usr/sbin/sysctl', '-n', 'hw.optional.arm64'], capture_output=True, text=True).stdout.strip() == '1')) else 'amd64'
OTHER_ARCH = 'amd64' if ARCH == 'arm64' else 'arm64'


@unittest.skipUnless(os.name == 'posix', 'POSIX launcher')
class LauncherMac(unittest.TestCase):
    def setUp(self):
        t = tempfile.TemporaryDirectory()
        self.addCleanup(t.cleanup)
        self.home = Path(t.name) / 'a home'  # with a space, as many have one
        self.home.mkdir()
        self.said = self.home / 'said'
        self.awake = self.home / 'caffeinate'
        self.awake.write_text('#!/bin/sh\necho "awake $1 $2 $3" >> "%s"\nshift 2\nexec "$@"\n' % self.said)
        self.awake.chmod(0o755)
        self.volumes = self.home / 'Volumes'
        self.volumes.mkdir()

    def helper(self, folder, name):
        folder.mkdir(parents=True)
        (folder / 'run-home-worker.command').write_text('#!/bin/sh\necho "%s $*" >> "%s"\n' % (name, self.said))
        return folder

    def start(self, name, where, keys='', env_extra=None):
        text = (HERE / ('STEMS-%s.command' % name)).read_text()
        self.assertEqual(text.count('/usr/bin/caffeinate -i -s /bin/sh "$SCRIPT"'), 1)
        where.mkdir(parents=True, exist_ok=True)
        f = where / ('STEMS-%s.command' % name)
        f.write_text(text.replace('/usr/bin/caffeinate', '"%s"' % self.awake).replace('/Volumes/*', '"%s"/*' % self.volumes))
        self.said.unlink(missing_ok=True)
        env = {'HOME': str(self.home), 'PATH': '/usr/bin:/bin'}
        if env_extra:
            env.update(env_extra)
        r = subprocess.run(['/bin/sh', str(f)], input=keys, env=env, cwd='/', capture_output=True, text=True, timeout=20)
        return r.returncode, r.stdout, self.said.read_text().splitlines() if self.said.exists() else []

    def test_each_starts_the_helper_beside_it_with_its_own_words(self):
        package = self.helper(self.home / 'EngineX (1)' / 'stems', 'beside')
        self.helper(self.home / 'Downloads' / 'EngineX-Installer-9.9.9.9-macos-arm64' / 'stems', 'another one')
        for name, words in WANT.items():
            with self.subTest(name):
                rc, out, said = self.start(name, package)
                self.assertEqual((rc, said), (0, ['awake -i -s /bin/sh', ('beside ' + words)]), out)
                self.assertIn('Keep this window open', out)

    def test_a_copy_on_the_desktop_finds_the_newest_installer(self):
        for where, name, dt in ((f'Downloads/EngineX-Installer-5.4.0.6-macos-{ARCH}/stems', 'old', 0),
                                (f'Documents/EngineX-Installer-5.4.0.8-macos-{ARCH}/EngineX-Installer-5.4.0.8-macos-{ARCH}/stems', 'newest', 200),
                                (f'Downloads/EngineX-Installer-5.4.0.7-macos-{ARCH}/stems', 'newer', 100),
                                (f'Downloads/EngineX-Installer-5.4.0.9-macos-{OTHER_ARCH}/stems', 'wrong-cpu', 300),
                                ('Downloads/EngineX-Installer-5.4.0.9-linux-amd64/stems', 'linux', 400),
                                ('Desktop/EngineX-Installer-5.4.0.9-windows-amd64/stems', 'windows', 500)):
            f = self.helper(self.home / where, name) / 'run-home-worker.command'
            t = 1_700_000_000 + dt
            os.utime(f, (t, t))
        for name, words in WANT.items():
            with self.subTest(name):
                rc, out, said = self.start(name, self.home / 'Desktop')
                self.assertEqual((rc, said[-1:]), (0, ['newest ' + words]), out)
        for p in (self.home / f'Downloads/EngineX-Installer-5.4.0.6-macos-{ARCH}',
                  self.home / f'Documents/EngineX-Installer-5.4.0.8-macos-{ARCH}',
                  self.home / f'Downloads/EngineX-Installer-5.4.0.7-macos-{ARCH}'):
            shutil.rmtree(p)
        if ARCH == 'arm64':
            for name, words in WANT.items():
                with self.subTest(rosetta=name):
                    rc, out, said = self.start(name, self.home / 'Desktop')
                    self.assertEqual((rc, said[-1:]), (0, ['wrong-cpu ' + words]), out)
            shutil.rmtree(self.home / 'Downloads/EngineX-Installer-5.4.0.9-macos-amd64')
        for name in WANT:
            with self.subTest(only_foreign=name):
                rc, out, said = self.start(name, self.home / 'Desktop', '\n')
                self.assertEqual((rc, said), (1, []), out)

    def test_intel_mac_never_picks_arm64_installer(self):
        bin_dir = self.home / 'fake-bin'
        bin_dir.mkdir()
        uname = bin_dir / 'uname'
        uname.write_text('#!/bin/sh\ncase "$1" in -m) echo x86_64;; -s) echo Darwin;; *) /usr/bin/uname "$@";; esac\n')
        uname.chmod(0o755)
        self.helper(self.home / 'Downloads/EngineX-Installer-5.4.0.9-macos-arm64/stems', 'arm64')
        self.helper(self.home / 'Downloads/EngineX-Installer-5.4.0.9-linux-amd64/stems', 'linux')
        self.helper(self.home / 'Downloads/EngineX-Installer-5.4.0.9-windows-amd64/stems', 'windows')
        env = {'PATH': str(bin_dir) + ':/usr/bin:/bin'}
        for name in WANT:
            with self.subTest(only_arm64=name):
                rc, out, said = self.start(name, self.home / 'Desktop', '\n', env)
                self.assertEqual((rc, said), (1, []), out)
        self.helper(self.home / 'Downloads/EngineX-Installer-5.4.0.8-macos-amd64/stems', 'rosetta')
        for name, words in WANT.items():
            with self.subTest(rosetta=name):
                rc, out, said = self.start(name, self.home / 'Desktop', '', env)
                self.assertEqual((rc, said[-1:]), (0, ['rosetta ' + words]), out)

    def test_without_an_installer_it_says_where_to_get_one(self):
        for name in WANT:
            with self.subTest(name):
                rc, out, said = self.start(name, self.home / 'Desktop', '\n')
                self.assertEqual((rc, said), (1, []))
                self.assertIn('enginexdj.com', out)
                self.assertIn('Press Enter to close', out)

    def test_the_card_is_asked_for_only_when_none_is_there(self):
        package = self.helper(self.home / 'x' / 'stems', 'beside')
        for there in (False, True):
            with self.subTest(there=there):
                (self.volumes / 'Macintosh HD').mkdir(exist_ok=True)
                if there:
                    (self.volumes / 'DJ STICK' / 'Engine Library').mkdir(parents=True)
                rc, out, said = self.start('SD', package, '\n')
                self.assertEqual((rc, said[-1:]), (0, ['beside --drive-only']))
                self.assertEqual('then press Enter' in out, not there)

    def test_the_three_look_for_the_helper_the_same_way(self):
        texts = [(HERE / ('STEMS-%s.command' % n)).read_text() for n in WANT]
        parts = {t[t.index('PATH='):t.index('echo "EngineX Stems: $SCRIPT"')] for t in texts}
        self.assertEqual(len(parts), 1)
        for n in WANT:
            self.assertTrue(os.access(HERE / ('STEMS-%s.command' % n), os.X_OK), n)
            self.assertTrue((HERE / 'icons' / ('STEMS-%s.png' % n)).read_bytes().startswith(b'\x89PNG'))


if __name__ == '__main__':
    unittest.main()
