"""The starter and the computer's Python: the newest one is often newer than some package of the model. The real run-home-worker.sh with stand-ins:
nothing is installed or downloaded."""
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest

SCRIPT = Path(__file__).resolve().with_name('run-home-worker.sh')

# One program for the computer's Pythons and those of the venv: what pip can install is told by the version it plays.
PYTHON = '''#!%s
import json, os, sys, time
version = os.path.basename(os.path.realpath(sys.argv[0]))[6:]
state, args = os.environ['STATE'], sys.argv[1:]
here = os.path.dirname(os.path.dirname(os.path.abspath(sys.argv[0])))
have = os.path.join(here, 'has')
def note(words):
    with open(state, 'a') as f:
        f.write(version + ' ' + words + '\\n')
def installed():
    return open(have).read().split() if os.path.exists(have) else []
if args[:2] == ['-m', 'venv']:
    os.makedirs(os.path.join(args[2], 'bin'))
    os.symlink(os.path.realpath(sys.argv[0]), os.path.join(args[2], 'bin', 'python3'))
    note('venv ' + os.path.basename(args[2]))
    with open(os.path.join(args[2], 'has'), 'w') as f:
        f.write('pip ')
elif args[:3] == ['-m', 'pip', 'index']:
    sys.exit(os.environ.get('OFFLINE') == '1')
elif args[:3] == ['-m', 'pip', 'install']:
    want = [a for a in args[3:] if a[0] != '-' and a != 'sphn,lameenc']
    note('pip ' + ' '.join(args[4:]))
    time.sleep(float(os.environ.get('SLOW', 0)))
    if os.environ.get('OFFLINE') == '1' and set(want) - {'numpy', 'scipy', 'av'}:
        sys.exit('no network')
    ready = json.loads(os.environ['READY'])[version]  # packages that are not ready-made for this version
    need = set(want) | ({'sphn', 'lameenc', 'torch'} if 'demucs' in want and '--no-deps' not in args else set())
    if need & set(ready):
        sys.exit('Failed to build installable wheels: ' + ' '.join(need & set(ready)))
    with open(have, 'a') as f:
        f.write(' '.join(sorted(need) + (['julius'] if 'demucs' in want and '--no-deps' not in args else [])) + ' ')
elif args[0] == '-c':
    code = args[1]
    if code.startswith('import sys; print('):
        print(version)
    elif code.startswith('import ') and '\\n' not in code:
        sys.exit(not set(code[7:].replace(' ', '').split(',')) <= set(installed()))
    elif 'get_model' in code:
        note('model ' + os.path.basename(here))
elif args[0].endswith('drive_stems.py'):
    note('program ' + os.path.basename(here))
''' % sys.executable


@unittest.skipUnless(os.name == 'posix', 'POSIX launcher')
class LauncherPython(unittest.TestCase):
    def launch(self, ready, offline=False, start='3.15', keep=False, windows=1, slow=0, extra=()):
        if not keep:
            t = tempfile.TemporaryDirectory()
            self.addCleanup(t.cleanup)
            self.home = Path(t.name)
            (self.home / 'bin').mkdir()
            for v in ready:
                (self.home / 'bin' / ('python' + v)).write_text(PYTHON)
                (self.home / 'bin' / ('python' + v)).chmod(0o755)
            (self.home / 'bin' / 'python3').symlink_to('python' + start)
            # Only the programs the starter needs: this machine's own Pythons would be tried as well, and would install the real model.
            for tool in ('sh', 'cat', 'cut', 'dirname', 'mkdir', 'mv', 'ps', 'rm', 'sed', 'sleep', 'tr', 'uname'):
                (self.home / 'bin' / tool).symlink_to(shutil.which(tool, path='/bin:/usr/bin'))
        state = self.home / 'state'
        state.write_text('')
        env = dict(PATH=str(self.home / 'bin'), HOME=str(self.home), ENGINEX_STEMS_HOME=str(self.home / 'home'), ENGINEX_STEMS_ENGINE='torch', SSL_CERT_FILE='/x',
                   STATE=str(state), READY=json.dumps(ready), OFFLINE='1' if offline else '0', SLOW=str(slow))
        (self.home / 'home').mkdir(exist_ok=True)
        started = [subprocess.Popen(['/bin/sh', str(SCRIPT), '--drive', '/a', *extra], env=env, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                                    text=True) for _ in range(windows)]
        ended = [subprocess.CompletedProcess(p.args, None, *p.communicate(timeout=60)) for p in started]
        for p, r in zip(started, ended):
            r.returncode = p.returncode
        return ended[0] if windows == 1 else ended, state.read_text().splitlines()

    def test_a_python_that_everything_is_ready_made_for(self):
        r, did = self.launch({'3.14': []}, start='3.14')
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(did, ['3.14 venv venv', '3.14 pip numpy scipy', '3.14 pip av', '3.14 pip demucs --only-binary sphn,lameenc', '3.14 model venv', '3.14 program venv'])
        self.assertEqual(self.launch({'3.14': []}, keep=True)[1], ['3.14 model venv', '3.14 program venv'], 'and nothing is installed twice')

    def test_the_newest_python_does_without_the_two_packages(self):
        # python.org's 3.15 of the end of 2026: one of them was built from its sources, which failed, and there was no helper at all.
        r, did = self.launch({'3.15': ['sphn'], '3.13': []})
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(did[3:], ['3.15 pip demucs --only-binary sphn,lameenc', '3.15 pip torch einops huggingface-hub julius pyyaml safetensors tqdm',
                                   '3.15 pip demucs --no-deps', '3.15 model venv', '3.15 program venv'])

    def test_another_python_that_is_there_when_the_newest_one_cannot(self):
        r, did = self.launch({'3.16': ['sphn', 'torch'], '3.13': ['sphn'], '3.12': []}, start='3.16')
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertIn('trying Python 3.13', r.stderr)
        self.assertIn('3.13 venv venv.new', did)
        self.assertEqual(did[-2:], ['3.13 model venv', '3.13 program venv'])
        self.assertEqual(os.listdir(self.home / 'home'), ['venv'], 'neither the old one nor the turn stays behind')

    def test_the_newest_python_has_not_even_the_basics(self):
        # The start ended there, before any other Python was tried.
        r, did = self.launch({'3.16': ['scipy'], '3.14': ['scipy'], '3.13': []}, start='3.16')
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual([x for x in did if ' venv ' in x], ['3.16 venv venv', '3.14 venv venv.new', '3.13 venv venv.new'])
        self.assertEqual(did[-3:], ['3.13 pip demucs --only-binary sphn,lameenc', '3.13 model venv', '3.13 program venv'])
        self.assertEqual(os.listdir(self.home / 'home'), ['venv'])

    def test_two_windows_at_once_install_once(self):
        both, did = self.launch({'3.14': []}, start='3.14', windows=2, slow=0.7)
        for r in both:
            self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(sorted('another window' in r.stderr for r in both), [False, True])
        self.assertEqual([x for x in did if ' venv ' in x or ' pip ' in x],
                         ['3.14 venv venv', '3.14 pip numpy scipy', '3.14 pip av', '3.14 pip demucs --only-binary sphn,lameenc'])
        self.assertEqual(did.count('3.14 program venv'), 2)

    def test_only_one_of_two_gets_the_turn_whatever_mkdir_says(self):
        # Ubuntu 26.04's mkdir says "done" to two programs at the same moment. The lock must not lean on it.
        self.launch({'3.14': []}, start='3.14')
        (self.home / 'bin/mkdir').unlink()
        (self.home / 'bin/mkdir').write_text('#!/bin/sh\n/bin/mkdir "$@" 2>/dev/null\nexit 0\n')
        (self.home / 'bin/mkdir').chmod(0o755)
        shutil.rmtree(self.home / 'home')
        both, did = self.launch({'3.14': []}, keep=True, windows=2, slow=0.3)
        self.assertEqual([r.returncode for r in both], [0, 0], both)
        self.assertEqual([x for x in did if ' venv ' in x], ['3.14 venv venv'])

    def test_the_turn_of_a_window_that_was_closed_is_nobodys(self):
        self.launch({'3.14': []}, start='3.14')
        gone = subprocess.Popen(['true'])
        gone.wait()
        for owner in (str(gone.pid), str(os.getpid())):     # nobody, and a program that has the number now
            (self.home / 'home/installing').write_text(owner + '\n')
            r, did = self.launch({'3.14': []}, keep=True)
            self.assertEqual((r.returncode, did, r.stderr.count('another window')), (0, ['3.14 model venv', '3.14 program venv'], 0), r.stderr)
            self.assertEqual(os.listdir(self.home / 'home'), ['venv'])

    def test_a_folder_whose_python_does_not_work_any_more_is_made_again(self):
        # Half-made by a start that was closed; or its Python was updated away: every start failed until somebody deleted the folder by hand.
        for harm in ('half', 'gone'):
            self.launch({'3.14': []}, start='3.14')
            if harm == 'half':
                (self.home / 'home/venv/has').unlink()
            else:
                (self.home / 'home/venv/bin/python3').unlink()
                (self.home / 'home/venv/bin/python3').symlink_to('/nowhere/python3.12')
            r, did = self.launch({'3.14': []}, keep=True)
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual((did[0], did[-1]), ('3.14 venv venv', '3.14 program venv'))

    def test_none_that_can_is_said_in_plain_words_and_what_was_there_stays(self):
        r, did = self.launch({'3.16': ['torch'], '3.12': ['torch']}, start='3.16')
        self.assertNotEqual(r.returncode, 0)
        self.assertIn('install Python 3.13', r.stderr)
        self.assertFalse([x for x in did if ' program' in x])
        self.assertEqual(sorted(os.listdir(self.home / 'home')), ['installing', 'venv'])     # its owner is gone: the next start takes the turn
        self.assertTrue(os.path.realpath(self.home / 'home/venv/bin/python3').endswith('python3.16'))

    def test_no_network_is_not_the_pythons_fault(self):
        r, did = self.launch({'3.14': [], '3.13': []}, start='3.14', offline=True)
        self.assertNotEqual(r.returncode, 0)
        self.assertIn('cannot reach pypi.org', r.stderr)
        self.assertFalse([x for x in did if x.startswith('3.13')])

    def test_listing_playlists_needs_no_engine(self):
        r, did = self.launch({'3.16': ['torch']}, start='3.16', offline=True, extra=('--list',))
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertFalse([x for x in did if 'demucs' in x or ' model ' in x], did)
        self.assertIn('3.16 program venv', did)

    def test_listing_playlists_fetches_nothing(self):
        # Not even the two packages the sound is worked with: without internet the list ended before it had begun.
        r, did = self.launch({'3.16': ['scipy']}, start='3.16', offline=True, extra=('--list',))
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertFalse([x for x in did if 'pip' in x], did)
        self.assertIn('3.16 program venv', did)


if __name__ == '__main__':
    unittest.main()
