"""#507: python.org's Python for macOS has no list of certificate authorities until "Install Certificates.command" was run,
and then no model can be fetched; the launcher takes the list pip brings along. The real launcher with stand-ins only:
nothing is installed or downloaded."""
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

SCRIPT = Path(__file__).resolve().with_name('run-home-worker.sh')

# The venv's python3: runs the launcher's -c programs in a Python that has the lists HAS_* names. A model can only be fetched
# with one of them, or with the one in SSL_CERT_FILE.
PYTHON = '''#!%s
import os, ssl, sys, types

if sys.argv[1:2] != ['-c']:
    raise SystemExit

def module(name, **names):
    sys.modules[name] = types.ModuleType(name)
    sys.modules[name].__dict__.update(names)
    return sys.modules[name]

cafile, capath, certifi = (os.environ[k] for k in ('HAS_CAFILE', 'HAS_CAPATH', 'HAS_CERTIFI'))
paths = ssl.DefaultVerifyPaths(cafile or None, capath or None, 'SSL_CERT_FILE', '/none/cert.pem', 'SSL_CERT_DIR', '/none/certs')
ssl.get_default_verify_paths = lambda: paths
sys.modules['certifi'] = None  # not installed
module('pip')
vendor = module('pip._vendor')
if certifi == 'own':
    module('certifi', where=lambda: os.environ['LIST'])
elif certifi == 'pip':
    vendor.certifi = module('pip._vendor.certifi', where=lambda: os.environ['LIST'])

def fetch(engine, model):
    if not (os.path.isfile(os.environ.get('SSL_CERT_FILE', '')) or cafile or capath and os.listdir(capath)):
        raise SystemExit('<urlopen error [SSL: CERTIFICATE_VERIFY_FAILED] certificate verify failed>')
    with open(os.environ['TRACE'], 'a') as f:
        f.write(engine + ' ' + model + '\\n')

for name in ('numpy', 'scipy', 'av', 'mlx', 'torch', 'julius', 'demucs', 'demucs_mlx', 'demucs_mlx.hub'):
    module(name)
module('demucs_mlx.api', Separator=lambda model: fetch('mlx', model))
module('demucs.pretrained', get_model=lambda model: fetch('torch', model))
exec(sys.argv[2])
''' % sys.executable


@unittest.skipUnless(os.name == 'posix', 'POSIX launcher')
class LauncherCertificates(unittest.TestCase):
    def setUp(self):
        td = tempfile.TemporaryDirectory()
        self.addCleanup(td.cleanup)
        self.root = Path(td.name)
        self.bin = self.root / 'venv' / 'bin'
        self.bin.mkdir(parents=True)
        for name in ('empty', 'full'):
            (self.root / name).mkdir()
        self.list = self.root / 'cacert.pem'
        for f in (self.list, self.root / 'python.pem', self.root / 'mine.pem', self.root / 'full' / '0a1b2c3d.0'):
            f.write_text('a list\n')
        for name, code in {'python3': PYTHON,
                           'uname': '#!/bin/sh\ncase "$1" in -s) echo "${SYSTEM% *}";; -m) echo "${SYSTEM#* }";; esac\n',
                           'stemsd': '#!/bin/sh\necho "worker ${SSL_CERT_FILE:-without}" >> "$TRACE"\n'}.items():
            (self.bin / name).write_text(code)
            (self.bin / name).chmod(0o755)

    def launch(self, *args, system='Darwin arm64', cafile='', capath='', certifi='pip', **more):
        trace = self.root / 'trace'
        trace.write_text('')
        env = dict(PATH=f'{self.bin}:/usr/bin:/bin', HOME=str(self.root), TRACE=str(trace), LIST=str(self.list), SYSTEM=system,
                   HAS_CAFILE=str(cafile), HAS_CAPATH=str(capath), HAS_CERTIFI=certifi, ENGINEX_STEMS_HOME=str(self.root),
                   ENGINEX_STEMSD=str(self.bin / 'stemsd'), ENGINEX_STEMS_SESSIONS='1', **more)
        res = subprocess.run(['sh', str(SCRIPT), *args], env=env, capture_output=True, text=True, timeout=30)
        return res, trace.read_text().splitlines()

    def test_a_python_without_a_list_takes_pips(self):
        for system, engine in (('Darwin arm64', 'mlx'), ('Darwin x86_64', 'torch')):
            for certifi in ('own', 'pip'):
                for capath in ('', self.root / 'empty'):
                    with self.subTest(system=system, certifi=certifi, capath=capath):
                        res, trace = self.launch('--high-quality', system=system, certifi=certifi, capath=capath)
                        self.assertEqual(res.returncode, 0, res.stderr)
                        self.assertEqual(trace, [engine + ' htdemucs', engine + ' htdemucs_ft', f'worker {self.list}'])
                        self.assertIn('High Stems quality (htdemucs_ft) is ready', res.stderr)

    def test_a_list_that_is_there_is_kept(self):
        mine = self.root / 'mine.pem'
        for case, want in ((dict(cafile=self.root / 'python.pem'), 'without'),
                           (dict(capath=self.root / 'full'), 'without'),
                           (dict(SSL_CERT_FILE=str(mine)), str(mine)),
                           (dict(cafile=self.root / 'python.pem', SSL_CERT_DIR=str(self.root / 'full')), 'without')):
            with self.subTest(case=case):
                res, trace = self.launch(**case)
                self.assertEqual(res.returncode, 0, res.stderr)
                self.assertEqual(trace, ['mlx htdemucs', 'worker ' + want])

    def test_no_list_anywhere_is_an_error_not_a_wrong_setting(self):
        res, trace = self.launch(certifi='')
        self.assertEqual(res.returncode, 1, res.stderr)
        self.assertEqual(trace, [])
        self.assertIn('CERTIFICATE_VERIFY_FAILED', res.stderr)

    def test_a_failed_download_is_not_blamed_on_the_mac(self):
        res, _ = self.launch('--engine', 'mlx', certifi='')
        self.assertEqual(res.returncode, 1, res.stderr)
        self.assertIn('the lines above say why', res.stderr)
        self.assertNotIn('requires native Apple Silicon', res.stderr)
        res, _ = self.launch('--engine', 'mlx', system='Linux x86_64')
        self.assertEqual(res.returncode, 1, res.stderr)
        self.assertIn('requires native Apple Silicon macOS', res.stderr)


if __name__ == '__main__':
    unittest.main()
