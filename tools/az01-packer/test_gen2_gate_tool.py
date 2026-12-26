"""Tests of gen2_gate_tool.py, the helper of release-gate-gen2.sh (pure Python, no root, no rootfs)."""
import contextlib
import gzip
import hashlib
import io
import json
import os
import sys
import tarfile
import tempfile
import unittest
from pathlib import Path
import legacy_names as legacy

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import gen2_gate_tool as tool

NEEDLE = 'Description=EngineX Stream Sync & Audio Analyzer Console\nAfter=local-fs.target\n'
TOP = 'SCLIVE4-9.9.9.9-EngineX-OS-Data-Bundle'


def elf(machine):
    return b'\x7fELF' + bytes(14) + machine.to_bytes(2, 'little') + bytes(8)


def make_image(path, machine=40, version='9.9.9.9', needle=True):
    files = {
        'bin/enginex-suite': elf(machine),
        'boot-activate.sh': ('#!/bin/sh\ncat <<EOF > /run/systemd/system/x.service\n[Unit]\n' + (NEEDLE if needle else '') + 'EOF\n').encode(),
        'version.txt': version.encode() + b'\n', 'model': b'SCLIVE4\n', 'release-tag': b'v' + version.encode() + b'\n',
    }
    files['SHA256SUMS'] = ''.join('%s  %s\n' % (hashlib.sha256(d).hexdigest(), n) for n, d in sorted(files.items())).encode()
    buf = io.BytesIO()
    with gzip.GzipFile(filename='', fileobj=buf, mode='wb', mtime=0) as gz, tarfile.open(fileobj=gz, mode='w') as tar:
        for d in (TOP, TOP + '/bin'):
            info = tarfile.TarInfo(d)
            info.type = tarfile.DIRTYPE
            tar.addfile(info)
        for n, d in sorted(files.items()):
            info = tarfile.TarInfo('%s/%s' % (TOP, n))
            info.size = len(d)
            tar.addfile(info, io.BytesIO(d))
    tool.write_image(path, buf.getvalue(), {'prefix': 'SCLIVE4', 'version': version})


def run(argv):
    out = io.StringIO()
    with contextlib.redirect_stdout(out):
        rc = tool.main(argv)
    return rc, out.getvalue()


class ImageTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.img = os.path.join(self.tmp.name, 'a-Update.img')
        make_image(self.img)

    def tearDown(self):
        self.tmp.cleanup()

    def info(self, path):
        rc, out = run(['image', path])
        self.assertEqual(rc, 0)
        return json.loads(out)

    def test_good_image(self):
        j = self.info(self.img)
        self.assertTrue(j['payload_sha256_ok'])
        self.assertEqual((j['header']['prefix'], j['header']['version'], j['model'], j['version']), ('SCLIVE4', '9.9.9.9', 'SCLIVE4', '9.9.9.9'))
        self.assertEqual((j['manifest_mismatch'], j['unlisted'], j['elf_machines']), ([], [], {'bin/enginex-suite': 40}))

    def test_corrupt_is_caught_by_the_header_digest(self):
        bad = os.path.join(self.tmp.name, 'bad.img')
        self.assertEqual(run(['break-image', self.img, bad, 'corrupt'])[0], 0)
        self.assertFalse(self.info(bad)['payload_sha256_ok'])

    def test_requires_fixture_is_well_formed_but_hard_requires_a_stock_unit(self):
        bad = os.path.join(self.tmp.name, 'req.img')
        self.assertEqual(run(['break-image', self.img, bad, 'requires'])[0], 0)
        j = self.info(bad)
        # Every digest is right: only the unit text differs, so only the audit can notice it.
        self.assertTrue(j['payload_sha256_ok'])
        self.assertEqual((j['manifest_mismatch'], j['unlisted']), ([], []))
        _, payload = tool.read_image(bad)
        files, _ = tool.bundle_files(payload)
        self.assertIn(b'Requires=var.mount\n', files['boot-activate.sh'])

    def test_retag_image_is_a_well_formed_same_version_re_release(self):
        """What the -rN dry run feeds the gate: same version, same programs, only the release-tag (and its digest line) differ."""
        rn = os.path.join(self.tmp.name, 'r2.img')
        self.assertEqual(run(['retag-image', self.img, rn, 'v9.9.9.9-r2'])[0], 0)
        j, old = self.info(rn), self.info(self.img)
        self.assertEqual((j['release_tag'], old['release_tag']), ('v9.9.9.9-r2', 'v9.9.9.9'))
        self.assertTrue(j['payload_sha256_ok'])
        self.assertEqual((j['manifest_mismatch'], j['unlisted'], j['version'], j['elf_machines']),
                         ([], [], '9.9.9.9', {'bin/enginex-suite': 40}))
        self.assertNotEqual(tool.read_image(rn)[1], tool.read_image(self.img)[1])
        for bad in ('v9.9.9.9', '9.9.9.9-r2', 'v9.9.9.9-rX'):
            with self.assertRaises(SystemExit):
                run(['retag-image', self.img, os.path.join(self.tmp.name, 'x.img'), bad])

    def test_requires_fixture_refuses_a_bundle_without_the_unit_it_edits(self):
        plain = os.path.join(self.tmp.name, 'plain.img')
        make_image(plain, needle=False)
        with self.assertRaises(SystemExit):
            run(['break-image', plain, os.path.join(self.tmp.name, 'o.img'), 'requires'])


class UnitTests(unittest.TestCase):
    def test_env_and_exec_with_a_dropin_reset(self):
        with tempfile.TemporaryDirectory() as d:
            base, drop = Path(d, 'a.service'), Path(d, '99.conf')
            base.write_text('[Service]\nExecStart=/old --x\nEnvironment=A=1\n')
            drop.write_text('[Service]\nExecStart=\nExecStart=/new "q" \\\n  --y\nEnvironment="B=two words" C=3\nEnvironmentFile=-/nope\nExecStartPre=-/bin/true\n')
            rc, out = run(['unit-exec', str(base), str(drop), '--key', 'ExecStart'])
            self.assertEqual(out.split('\n')[0], '/new "q"    --y')
            rc, out = run(['unit-exec', str(base), str(drop), '--key', 'ExecStartPre'])
            self.assertEqual(out.strip(), '-/bin/true')
            out = io.StringIO()
            with contextlib.redirect_stdout(out):
                tool.cmd_unit_env(type('A', (), {'files': [str(base), str(drop)], 'root': d})())
            self.assertEqual(out.getvalue().split('\0')[:-1], ['A=1', 'B=two words', 'C=3'])


class AuditTests(unittest.TestCase):
    def tree(self, unit_lines):
        d = tempfile.TemporaryDirectory()
        self.addCleanup(d.cleanup)
        r = Path(d.name)
        for p in ('usr/lib/systemd/system', 'run/systemd/system', 'bin', 'data/enginex/bundle/bin', 'etc'):
            (r / p).mkdir(parents=True)
        (r / 'usr/lib/systemd/system/engine.service').write_text('[Service]\nExecStart=/bin/true\n')
        (r / 'bin/sh').write_text('#!/bin/sh\n')
        (r / 'bin/true').write_text('')
        (r / 'data/enginex/bundle/bin/stream-sync').write_text('#!/bin/sh\n')
        (r / 'run/systemd/system/enginex-stream-sync.service').write_text(
            '[Unit]\n%s\n[Service]\nExecStart=/data/enginex/bundle/bin/stream-sync --listen :8080\n' % unit_lines)
        return str(r)

    def test_soft_dependencies_on_stock_units_pass(self):
        rc, out = run(['audit', self.tree('After=engine.service local-fs.target\nWants=engine.service')])
        self.assertEqual((rc, [l for l in out.splitlines() if l.startswith('FAIL')]), (0, []), out)

    def test_hard_requires_on_a_stock_unit_fails(self):
        rc, out = run(['audit', self.tree('Requires=engine.service')])
        self.assertEqual(rc, 1)
        self.assertIn('is a vendor unit', out)

    def test_hard_requires_on_a_missing_unit_fails(self):
        rc, out = run(['audit', self.tree('Requires=var.mount')])
        self.assertEqual(rc, 1)
        self.assertTrue([l for l in out.splitlines() if l.startswith('FAIL')], out)

    def test_missing_exec_command_fails(self):
        root = self.tree('After=engine.service')
        os.remove(os.path.join(root, 'data/enginex/bundle/bin/stream-sync'))
        rc, out = run(['audit', root])
        self.assertEqual(rc, 1)
        self.assertIn('not found', out)

    def test_bundle_scripts_may_call_the_bundles_own_programs_but_not_missing_stock_tools(self):
        root = self.tree('After=engine.service')
        script = Path(root, 'data/enginex/bundle/boot-activate.sh')
        script.write_text('#!/bin/sh\n"$(dirname "$0")/bin/stream-sync" --x\nexec "$d"/bin/stream-sync.\n')
        rc, out = run(['audit', root])
        self.assertEqual((rc, [l for l in out.splitlines() if l.startswith('FAIL')]), (0, []), out)
        script.write_text('#!/bin/sh\n/usr/bin/no-such-stock-tool --x\n')
        rc, out = run(['audit', root])
        self.assertEqual(rc, 1)
        self.assertIn('no-such-stock-tool', out)

    def test_a_tool_the_stock_engine_script_names_without_shipping_it_is_not_a_failure(self):
        # AZ04 base: the stock UpdateFromUrl branch calls /usr/bin/planck-remote-screen, which the base lacks, and
        # the bundle's boot-activate.sh only carries a sed pattern for that line.
        root = self.tree('After=engine.service')
        engine = Path(root, 'usr/Engine/Scripts/engine')
        engine.parent.mkdir(parents=True)
        engine.write_text('#!/bin/sh\n/usr/bin/planck-remote-screen --update "$F"\n')
        script = Path(root, 'data/enginex/bundle/boot-activate.sh')
        script.write_text('#!/bin/sh\nsed -i -E "s|/usr/bin/planck-remote-screen|x|" /usr/Engine/Scripts/engine\n')
        rc, out = run(['audit', root])
        self.assertEqual((rc, [l for l in out.splitlines() if l.startswith('FAIL')]), (0, []), out)
        script.write_text('#!/bin/sh\n/usr/bin/no-such-stock-tool --x\n')
        self.assertEqual(run(['audit', root])[0], 1)

    def test_nothing_generated_is_a_failure(self):
        root = self.tree('After=engine.service')
        os.remove(os.path.join(root, 'run/systemd/system/enginex-stream-sync.service'))
        self.assertEqual(run(['audit', root])[0], 1)


class IdentityFixtureTests(unittest.TestCase):
    """cc-fit-identity.c (sandbox-only LD_PRELOAD) must carry a site for every armhf Gen-2 Engine build the gate boots."""
    SOURCE = (HERE / 'cc-fit-identity.c').read_text()
    # build id -> (predicate offset, first two original words), as in the table of the C file
    BUILDS = {
        'b946c3b8d99d32998c8197d5dc905a6bddaa5d2f': (0x3a6794, (0xe16d42f4, 0xe3031e54)),
        '1e672e735deaef5f96f66a89bd0c22fc7942f47a': (0x3d6df4, (0xe16d42f4, 0xe3011971)),
    }

    def test_source_lists_every_build_with_its_own_site_and_instructions(self):
        compact = ''.join(self.SOURCE.split())
        for build_id, (site, words) in self.BUILDS.items():
            bytes_c = ','.join('0x%02x' % b for b in bytes.fromhex(build_id))
            self.assertIn(bytes_c, compact, build_id)
            self.assertIn('0x%x,{0x%08x,0x%08x}' % (site, *words), compact, build_id)
        # What an unknown build, a changed instruction or a restored page do is tested by running the fixture: test_gen2_gate_guards.py

    def test_sites_match_the_real_engine_when_one_is_given(self):
        """GATE_ENGINE_BINARIES=<5.3.0-sclive4 Engine>:<5.4.0 armhf Engine> (either may be empty) checks the live bytes."""
        spec = os.environ.get('GATE_ENGINE_BINARIES') or str(legacy.lab_engine('sclive4') or '')
        if not spec:
            self.skipTest('no lab Engine on this host and GATE_ENGINE_BINARIES not set')
        checked = 0
        for path in filter(None, spec.split(':')):
            data = Path(path).read_bytes()
            build_id = None
            # PT_NOTE scan is overkill; the build id is a 20-byte GNU note, find it by the known ids.
            for candidate in self.BUILDS:
                if bytes.fromhex(candidate) in data[:4096]:
                    build_id = candidate
            self.assertIsNotNone(build_id, '%s is not a known armhf Gen-2 Engine build' % path)
            site, words = self.BUILDS[build_id]
            got = tuple(int.from_bytes(data[site + 4 * i:site + 4 * i + 4], 'little') for i in range(2))
            self.assertEqual(got, words, '%s: bytes at 0x%x' % (path, site))
            checked += 1
        self.assertGreater(checked, 0)


if __name__ == '__main__':
    unittest.main()
