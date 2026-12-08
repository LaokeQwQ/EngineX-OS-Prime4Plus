import sys
from pathlib import Path
sys.path.insert(0, str(Path(__file__).resolve().parents[2] / 'tools/az01-packer'))
import legacy_names as legacy
import hashlib
import importlib.util
import io
import json
import os
import shutil
import subprocess
import tarfile
import tempfile
import unittest
import zipfile
from unittest import mock

HERE = Path(__file__).resolve().parent
spec = importlib.util.spec_from_file_location('build_data_bundle', HERE / 'build-data-bundle.py')
bdb = importlib.util.module_from_spec(spec)
spec.loader.exec_module(bdb)

TOP = 'SCLIVE4-5.3.0.1.1-EngineX-OS-Data-Bundle'
# Stock engine scripts of second-generation decks, as kept in the build host's lab:
# SC LIVE 4 (armhf) and SYSTEM ONE (AZ04).
LAB = legacy.lab_path(os.environ.get('ENGINEX_LAB_DIR', legacy.LAB))
STOCK_GEN2 = [LAB / 'sclive4-rea61-followup/rootfs/usr/Engine/Scripts/engine',
              LAB / 'systemone-analysis/rootfs/usr/Engine/Scripts/engine']


def fake_elf(machine, tag):
    return b'\x7fELF' + bytes(14) + machine.to_bytes(2, 'little') + tag



def fake_engine_build_id(build_id, offset=0x1f0):
    """An Engine head with the little-endian GNU BuildID note where the real 5.4.0 ELFs keep it."""
    head = bytearray(b'\x7fELF' + b'\x00' * (offset - 4))
    return bytes(head) + bytes.fromhex('040000001400000003000000474e5500' + build_id) + b'\x00' * 64

class DataBundleTest(unittest.TestCase):
    def test_no_partial_iw_applet_over_stock(self):
        self.assertNotIn('iw', bdb.APPLETS)  # #309: stock iw supports more than power_save.

    def setUp(self):
        self.tmp = Path(tempfile.mkdtemp())
        self.host_commands = self.tmp / 'host-commands.log'
        self.host_commands.touch()
        shim_bin = self.tmp / 'safe-bin'
        shim_bin.mkdir()
        for name in ('systemctl', 'pkill', 'killall', 'reboot', 'mount', 'umount', 'ip'):
            shim = shim_bin / name
            shim.write_text('#!/bin/sh\nprintf "%s\\n" "$0 $*" >> "$HOST_COMMAND_LOG"\nexit 0\n')
            shim.chmod(0o755)
        # boot-activate.sh fails closed without a readable 5.4.0 Engine; hand every test a fake SC LIVE 4 one.
        self.engine_540 = self.tmp / 'Engine-540'
        self.engine_540.write_bytes(fake_engine_build_id('1e672e735deaef5f96f66a89bd0c22fc7942f47a'))
        self.env = {'PATH': f"{shim_bin}:{os.environ.get('PATH', '/usr/bin:/bin')}",
                    'HOST_COMMAND_LOG': str(self.host_commands),
                    'ENGINEX_ENGINE_BIN': str(self.engine_540)}
        self.suite = self.tmp / 'enginex-suite'
        self.suite_bytes = fake_elf(bdb.EM_ARM, b'suite')
        self.suite.write_bytes(self.suite_bytes)
        self.hook = self.tmp / 'libengine-ui-hook.so'
        self.hook_bytes = fake_elf(bdb.EM_ARM, b'hook')
        self.hook.write_bytes(self.hook_bytes)
        self.ui = self.ui_tar({'packs/a/Main.qml': b'Item {}', 'icons/x.svg': b'<svg/>'})

    def tearDown(self):
        try:
            self.assertEqual(self.host_commands.read_text(), '', 'test called a host command')
        finally:
            shutil.rmtree(self.tmp)

    def ui_tar(self, files, name='packs.tar.gz'):
        path = self.tmp / name
        with tarfile.open(path, 'w:gz') as t:
            for n, data in files.items():
                info = tarfile.TarInfo(n)
                info.size = len(data)
                t.addfile(info, io.BytesIO(data))
        return path

    def build(self, out='out', **kw):
        args = dict(version='5.3.0.1.1', suite=self.suite, hook=self.hook, ui_packs=self.ui, out=self.tmp / out)
        args.update(kw)
        return bdb.build(**args)

    def extract(self, result):
        dest = self.tmp / 'x'
        shutil.rmtree(dest, ignore_errors=True)
        with tarfile.open(result['bundle']) as t:
            if hasattr(tarfile, 'data_filter'):
                t.extractall(dest, filter='data')
            else:
                t.extractall(dest)
        return dest / Path(result['bundle']).name[:-len('.tar.gz')]

    def test_bundle_layout_and_manifest(self):
        r = self.build()
        bundle = Path(r['bundle'])
        self.assertEqual(bundle.name, TOP + '.tar.gz')
        self.assertEqual((bundle.parent / 'SHA256SUMS.txt').read_text(),
                         f"{hashlib.sha256(bundle.read_bytes()).hexdigest()}  {bundle.name}\n")
        src = self.extract(r)
        self.assertEqual((src / 'version.txt').read_text(), '5.3.0.1.1\n')
        self.assertEqual((src / 'bin/enginex-suite').read_bytes(), self.suite_bytes)
        self.assertEqual((src / 'lib/libengine-ui-hook.so').read_bytes(), self.hook_bytes)
        for applet in bdb.APPLETS:
            self.assertIn(f'enginex-suite" {applet} ', (src / 'bin' / applet).read_text())
            self.assertTrue((src / 'bin' / applet).stat().st_mode & 0o100)

        self.assertTrue((src / 'boot-activate.sh').exists())
        self.assertTrue((src / 'boot-activate.sh').stat().st_mode & 0o100)
        self.assertIn('Environment="QT_LOGGING_CONF=/data/logging.ini"',
                      (src / 'boot-activate.sh').read_text())
        self.assertIn('Environment=HOME=/tmp/enginex-engine-home MESA_SHADER_CACHE_MAX_SIZE=32M',
                      (src / 'boot-activate.sh').read_text())
        self.assertIn('Environment=QML_DISABLE_DISK_CACHE=1',
                      (src / 'boot-activate.sh').read_text())
        self.assertIn('ExecStartPre=/bin/mkdir -p -m 0700 /tmp/enginex-engine-home',
                      (src / 'boot-activate.sh').read_text())
        self.assertIn('EnvironmentFile=-/data/enginex/ui-scale.env',
                      (src / 'boot-activate.sh').read_text())
        self.assertIn('enginex-stream-sync.service',
                      (src / 'boot-activate.sh').read_text())
        self.assertIn('Wants=enginex-stream-sync.service',
                      (src / 'boot-activate.sh').read_text())
        overlay_ntp = (HERE.parents[1] / 'rootfs-overlay/etc/systemd/timesyncd.conf.d/10-enginex-ntp.conf').read_text()
        self.assertIn('/run/systemd/timesyncd.conf.d/10-enginex-ntp.conf', (src / 'boot-activate.sh').read_text())
        self.assertIn(overlay_ntp, (src / 'boot-activate.sh').read_text())
        self.assertIn('systemctl restart --no-block systemd-timesyncd.service', (src / 'boot-activate.sh').read_text())
        self.assertIn('/run/systemd/timesyncd.conf.d/10-enginex-ntp.conf', (src / 'uninstall.sh').read_text())
        self.assertTrue((src / '99-enginex.conf').exists())
        self.assertTrue((src / 'host-install-userdata.py').exists())
        self.assertTrue((src / 'host-install-fastboot.sh').exists())
        self.assertTrue((src / 'host-install-usbupdate.py').stat().st_mode & 0o100)
        code = [l for l in (src / 'boot-activate.sh').read_text().splitlines() if not l.lstrip().startswith('#')]
        self.assertFalse([l for l in code if 'KillMode' in l])  # #116
        listed = {}
        for line in (src / 'SHA256SUMS').read_text().splitlines():
            digest, name = line.split('  ')
            listed[name] = digest
            self.assertEqual(hashlib.sha256((src / name).read_bytes()).hexdigest(), digest, name)
        files = {str(p.relative_to(src)) for p in src.rglob('*') if p.is_file()}
        self.assertEqual(set(listed) | {'SHA256SUMS'}, files)

    def test_mixstream_gen2_stems_processor_delivery(self):
        # The read-only root's /usr/local/bin/stems-processor request is
        # redirected by the UI hook to bundle/bin/stems-processor.
        for prefix in ('MIXSTREAMPROPLUS', 'MIXSTREAMPROGO'):
            with self.subTest(prefix=prefix):
                result = self.build(out=prefix, prefix=prefix)
                top = f'{prefix}-5.3.0.1.1-EngineX-OS-Data-Bundle'
                with tarfile.open(result['bundle']) as bundle:
                    wrapper = bundle.getmember(f'{top}/bin/stems-processor')
                    self.assertEqual(wrapper.mode, 0o755)
                    self.assertEqual(bundle.extractfile(wrapper).read(),
                                     bdb.WRAPPER.format('stems-processor').encode())
                    self.assertEqual(bundle.extractfile(f'{top}/bin/enginex-suite').read(), self.suite_bytes)

    def test_gen2_img_wraps_the_bundle_and_installs_with_unlock(self):
        r = self.build()
        img = Path(r['image'])
        self.assertEqual(img.name, 'SCLIVE4-5.3.0.1.1-EngineX-OS-Denon-SC-LIVE-4-JP21-Update.img')
        raw = img.read_bytes()
        bundle = Path(r['bundle']).read_bytes()
        self.assertEqual(raw[128:], bundle)
        lines = raw[:128].rstrip(b'\x00').decode().split('\n')
        self.assertEqual(lines[:4], ['ENGINEX_DATA_BUNDLE_IMG_V1', hashlib.sha256(bundle).hexdigest(), 'SCLIVE4', '5.3.0.1.1'])
        for prefix in bdb.PREFIXES:
            self.assertIn(prefix, bdb.MODEL_NAMES)
        dest = self.tmp / 'data/enginex'
        alsa = self.tmp / 'data/system/var/overlay/lib/alsa/conf.d'
        env = {**self.env, 'ENGINEX_CUSTOM': str(dest), 'ENGINEX_ALSA_OVERLAY': str(alsa)}
        # install.sh <img>, run from a copy of the bundle's own install.sh
        src = self.extract(r)
        run = lambda p: subprocess.run(['sh', str(src / 'install.sh'), str(p)], env=env, capture_output=True, text=True)
        out = run(img)
        self.assertEqual(out.returncode, 0, out.stderr)
        self.assertEqual((dest / 'gen2-unlocked').read_text(), '1\n')
        self.assertEqual((dest / 'version.txt').read_text(), '5.3.0.1.1\n')
        self.assertEqual([p.name for p in dest.glob('.img-install.*')], [])  # scratch dir removed
        # BH2-A7-8: what an install that lost power left behind goes with the next install;
        # a link of that name is not followed.
        stale = dest / '.img-install.AbCdEf'
        (stale / 'SCLIVE4-old/bin').mkdir(parents=True)
        (stale / 'SCLIVE4-old/bin/enginex-suite').write_bytes(b'x' * 4096)
        keep = self.tmp / 'not-ours'
        keep.mkdir()
        (keep / 'file').write_text('stays')
        (dest / '.img-install.link').symlink_to(keep)
        out = run(img)
        self.assertEqual(out.returncode, 0, out.stderr)
        self.assertEqual(sorted(p.name for p in dest.glob('.img-install.*')), ['.img-install.link'])
        self.assertEqual((keep / 'file').read_text(), 'stays')
        (dest / '.img-install.link').unlink()
        # a flipped byte in the payload and a truncated image install nothing
        shutil.rmtree(dest)
        bad = self.tmp / 'bad.img'
        bad.write_bytes(raw[:-1] + bytes([raw[-1] ^ 1]))
        self.assertNotEqual(run(bad).returncode, 0)
        bad.write_bytes(raw[:len(raw) // 2])
        self.assertNotEqual(run(bad).returncode, 0)
        self.assertFalse((dest / 'version.txt').exists())

    def test_edisksd_hook_is_packaged_and_activated(self):
        self.assertFalse((self.extract(self.build('none')) / 'lib/libedisksd-hook.so').exists())
        shutil.rmtree(self.tmp / 'x')
        edisksd = self.tmp / 'libedisksd-hook.so'  # found next to --hook
        edisksd.write_bytes(fake_elf(bdb.EM_ARM, b'edisksd'))
        src = self.extract(self.build('out-edisksd'))
        self.assertEqual((src / 'lib/libedisksd-hook.so').read_bytes(), edisksd.read_bytes())
        self.assertTrue((src / 'lib/libedisksd-hook.so').stat().st_mode & 0o100)
        self.assertIn('libedisksd-hook.so', (src / 'SHA256SUMS').read_text())
        boot = (src / 'boot-activate.sh').read_text()
        self.assertIn('edisksd.service.d/99-enginex.conf', boot)
        self.assertIn('systemctl restart edisksd.service', boot)  # blocking, only when the drop-in changed
        self.assertIn('cmp -s', boot)
        self.assertIn('--mount-path "$m"', boot)
        self.assertIn('edisksd.service.d/99-enginex.conf', (src / 'uninstall.sh').read_text())
        edisksd.write_bytes(fake_elf(bdb.EM_AARCH64, b'edisksd'))
        with self.assertRaises(SystemExit):
            self.build('out-wrong-arch')

    def test_az04_static_fsck_hfsplus_is_packaged(self):
        # Construct minimal valid 64-bit static vs dynamic (PT_INTERP) ELF images.
        def elf64(machine, dynamic=False):
            hdr = bytearray(64 + 56)
            hdr[0:4] = b'\x7fELF'
            hdr[4], hdr[5], hdr[6] = 2, 1, 1  # ELF64, LE, v1
            hdr[16:18] = (2).to_bytes(2, 'little')
            hdr[18:20] = machine.to_bytes(2, 'little')
            hdr[32:40] = (64).to_bytes(8, 'little')  # e_phoff
            hdr[54:56] = (56).to_bytes(2, 'little')  # e_phentsize
            hdr[56:58] = (1).to_bytes(2, 'little')   # e_phnum
            hdr[64:68] = (3 if dynamic else 1).to_bytes(4, 'little')  # PT_INTERP vs PT_LOAD
            return bytes(hdr)

        h64_dir = self.tmp / 'h64'
        h64_dir.mkdir()
        suite64 = h64_dir / 'suite64'
        hook64 = h64_dir / 'libengine-ui-hook.so'
        fsck64 = h64_dir / 'fsck.hfsplus'
        suite64.write_bytes(fake_elf(bdb.EM_AARCH64, b'suite'))
        hook64.write_bytes(fake_elf(bdb.EM_AARCH64, b'hook'))
        fsck64.write_bytes(elf64(bdb.EM_AARCH64, dynamic=False))
        src = self.extract(self.build('out-az04-fsck', prefix='SYSTEMONE', suite=suite64, hook=hook64))
        self.assertEqual((src / 'bin/fsck.hfsplus').read_bytes(), fsck64.read_bytes())
        self.assertTrue((src / 'bin/fsck.hfsplus').stat().st_mode & 0o100)
        self.assertIn('bin/fsck.hfsplus', (src / 'SHA256SUMS').read_text())
        # Dynamic AArch64 ELF (PT_INTERP) and wrong-arch ARMv7 ELF must both be rejected.
        fsck64.write_bytes(elf64(bdb.EM_AARCH64, dynamic=True))
        with self.assertRaises(SystemExit):
            self.build('out-az04-dyn-fsck', prefix='SYSTEMONE', suite=suite64, hook=hook64)
        fsck64.write_bytes(elf64(bdb.EM_ARM, dynamic=False))
        with self.assertRaises(SystemExit):
            self.build('out-az04-arm32-fsck', prefix='SYSTEMONE', suite=suite64, hook=hook64)
        # Gen-2 armhf does not auto-pick fsck.hfsplus next to --hook.
        fsck_next = self.tmp / 'fsck.hfsplus'
        fsck_next.write_bytes(elf64(bdb.EM_AARCH64, dynamic=False))
        src32 = self.extract(self.build('out-sclive4-no-fsck', prefix='SCLIVE4'))
        self.assertFalse((src32 / 'bin/fsck.hfsplus').exists())

    def test_gen2_armhf_lklfuse_is_packaged(self):
        lkl = self.tmp / 'lklfuse'
        lkl.write_bytes(fake_elf(bdb.EM_ARM, b'lklfuse'))
        for prefix in ('SCLIVE4', 'SCLIVE2', 'PRIME4PLUS', 'PRIMEGOPLUS', 'MIXSTREAMPROPLUS', 'MIXSTREAMPROGO'):
            with self.subTest(prefix=prefix):
                src = self.extract(self.build(f'out-lkl-{prefix}', prefix=prefix))
                self.assertEqual((src / 'bin/lklfuse').read_bytes(), lkl.read_bytes())
                self.assertTrue((src / 'bin/lklfuse').stat().st_mode & 0o100)
                self.assertIn('bin/lklfuse', (src / 'SHA256SUMS').read_text())

        # AZ04 ignores lklfuse next to --hook and rejects explicit --lklfuse.
        h64_dir = self.tmp / 'h64-lkl'
        h64_dir.mkdir()
        suite64 = h64_dir / 'suite64'
        hook64 = h64_dir / 'libengine-ui-hook.so'
        suite64.write_bytes(fake_elf(bdb.EM_AARCH64, b'suite'))
        hook64.write_bytes(fake_elf(bdb.EM_AARCH64, b'hook'))
        (h64_dir / 'lklfuse').write_bytes(fake_elf(bdb.EM_AARCH64, b'lkl64'))
        src64 = self.extract(self.build('out-az04-no-lkl', prefix='PRIME4G2', suite=suite64, hook=hook64))
        self.assertFalse((src64 / 'bin/lklfuse').exists())
        with self.assertRaises(SystemExit):
            self.build('out-az04-bad-lkl', prefix='PRIME4G2', suite=suite64, hook=hook64, lklfuse=lkl)

        # Wrong architecture or dynamic libfuse3 must be rejected; --require-lklfuse fails when missing.
        lkl.write_bytes(fake_elf(bdb.EM_AARCH64, b'lkl64'))
        with self.assertRaises(SystemExit):
            self.build('out-bad-arch-lkl', prefix='SCLIVE4')
        lkl.write_bytes(fake_elf(bdb.EM_ARM, b'lklfuse\x00libfuse3.so.3'))
        with self.assertRaises(SystemExit):
            self.build('out-dyn-lkl', prefix='SCLIVE4')
        lkl.unlink()
        with self.assertRaises(SystemExit):
            self.build('out-req-lkl', prefix='SCLIVE4', require_lklfuse=True)

        # build-release.sh wires lklfuse and fsck.hfsplus for armhf Gen-2 and fails fast on missing LKLFUSE.
        release_sh = (bdb.Path(__file__).resolve().parent / 'build-release.sh').read_text()
        self.assertIn('prototypes/hfs-lkl/build_lklfuse.sh', release_sh)
        self.assertIn('--require-lklfuse', release_sh)
        self.assertIn('--fsck-hfsplus "$FSCK"', release_sh)
        bad_env = dict(os.environ, LKLFUSE=str(self.tmp / 'nonexistent-lklfuse'))
        r = subprocess.run(['sh', str(bdb.Path(__file__).resolve().parent / 'build-release.sh'),
                            '5.3.0.5', str(self.tmp), 'none', '/bin/true', str(self.tmp / 'rel-out')],
                           env=bad_env, capture_output=True, text=True)
        self.assertNotEqual(r.returncode, 0)
        self.assertIn('LKLFUSE', r.stderr)
    def test_aacenc_is_packaged_for_every_gen2_model(self):
        # The live stream's SHOUTcast mode runs bin/enginex-aacenc next to the suite (tools/aacenc).
        enc = self.tmp / 'enginex-aacenc'
        enc.write_bytes(fake_elf(bdb.EM_ARM, b'aacenc'))
        for prefix in ('SCLIVE4', 'SCLIVE2', 'PRIME4PLUS', 'PRIMEGOPLUS', 'MIXSTREAMPROPLUS', 'MIXSTREAMPROGO'):
            with self.subTest(prefix=prefix):
                src = self.extract(self.build(f'out-aac-{prefix}', prefix=prefix))
                self.assertEqual((src / 'bin/enginex-aacenc').read_bytes(), enc.read_bytes())
                self.assertTrue((src / 'bin/enginex-aacenc').stat().st_mode & 0o100)
                self.assertIn('bin/enginex-aacenc', (src / 'SHA256SUMS').read_text())
        h64_dir = self.tmp / 'h64-aac'
        h64_dir.mkdir()
        suite64, hook64 = h64_dir / 'suite64', h64_dir / 'libengine-ui-hook.so'
        suite64.write_bytes(fake_elf(bdb.EM_AARCH64, b'suite'))
        hook64.write_bytes(fake_elf(bdb.EM_AARCH64, b'hook'))
        (h64_dir / 'enginex-aacenc').write_bytes(fake_elf(bdb.EM_AARCH64, b'aac64'))
        for prefix in ('PRIME4G2', 'SYSTEMONE'):
            with self.subTest(prefix=prefix):
                src = self.extract(self.build(f'out-aac-{prefix}', prefix=prefix, suite=suite64, hook=hook64))
                self.assertEqual((src / 'bin/enginex-aacenc').read_bytes(), (h64_dir / 'enginex-aacenc').read_bytes())
        # A 32-bit encoder in a 64-bit bundle (or the reverse) is refused.
        with self.assertRaises(SystemExit):
            self.build('out-aac-wrong', prefix='PRIME4G2', suite=suite64, hook=hook64, aacenc=enc)
        with self.assertRaises(SystemExit):
            self.build('out-aac-missing', prefix='SCLIVE4', aacenc=self.tmp / 'nonexistent')
        release_sh = (bdb.Path(__file__).resolve().parent / 'build-release.sh').read_text()
        self.assertIn('--aacenc "$WORK/hooks32/enginex-aacenc"', release_sh)
        self.assertIn('--aacenc "$WORK/hooks64/enginex-aacenc"', release_sh)
        self.assertIn('"$STAGE/usr/local/lib/enginex/enginex-aacenc"', release_sh)

    def test_no_edisksd_hook_option_leaves_the_mount_hook_out(self):
        edisksd = self.tmp / 'libedisksd-hook.so'  # would be found next to --hook
        edisksd.write_bytes(fake_elf(bdb.EM_ARM, b'edisksd'))
        src = self.extract(self.build('out-no-mount-hook', no_edisksd_hook=True))
        self.assertFalse((src / 'lib/libedisksd-hook.so').exists())
        self.assertNotIn('libedisksd-hook.so', (src / 'SHA256SUMS').read_text())
        with self.assertRaises(SystemExit):
            self.build('out-both', edisksd_hook=edisksd, no_edisksd_hook=True)

    def test_rebuild_is_identical(self):
        a, b = self.build('a'), self.build('b')
        self.assertEqual(a['sha256'], b['sha256'])

    def test_second_generation_prefixes(self):
        # These run SC LIVE 4's Engine on signed AZ0x firmware (#68, #69).
        for prefix in ('PRIME4PLUS', 'PRIMEGOPLUS', 'SCLIVE2', 'MIXSTREAMPROPLUS', 'MIXSTREAMPROGO'):
            with self.subTest(prefix=prefix):
                r = self.build(out=f'out-{prefix}', prefix=prefix)
                self.assertTrue(os.path.basename(r['bundle']).startswith(f'{prefix}-5.3.0.1.1-EngineX-OS-Data-Bundle'))
                with tarfile.open(r['bundle']) as t:
                    self.assertTrue(all(n.startswith(f'{prefix}-5.3.0.1.1-EngineX-OS-Data-Bundle') for n in t.getnames()))
                    top = f'{prefix}-5.3.0.1.1-EngineX-OS-Data-Bundle'
                    readme = t.extractfile(f'{top}/README-INSTALL.txt').read().decode()
                    self.assertIn(bdb.MODELS[prefix], readme)
                    self.assertIn(f'tar -xzf {top}.tar.gz', readme)

    def test_az04_bundle_is_64_bit_with_var_lib_alsa(self):
        # PRIME 4 G2 / SYSTEM ONE (#76): AArch64 Engine, /var/lib bound from /data/system/var-lib.
        a64 = {'suite': self.tmp / 'suite64', 'hook': self.tmp / 'hook64'}
        a64['suite'].write_bytes(fake_elf(bdb.EM_AARCH64, b'suite'))
        a64['hook'].write_bytes(fake_elf(bdb.EM_AARCH64, b'hook'))
        for prefix in bdb.AZ04:
            with self.subTest(prefix=prefix):
                with self.assertRaises(SystemExit):  # armhf parts
                    self.build(out=f'bad-{prefix}', prefix=prefix)
                r = self.build(out=f'out-{prefix}', prefix=prefix, **a64)
                top = f'{prefix}-5.3.0.1.1-EngineX-OS-Data-Bundle'
                with tarfile.open(r['bundle']) as t:
                    self.assertEqual(t.extractfile(f'{top}/alsa-dir').read(), b'system/var-lib/alsa/conf.d\n')
                    readme = t.extractfile(f'{top}/README-INSTALL.txt').read().decode()
                self.assertIn('/data/system/var-lib/alsa/conf.d/99-enginex.conf', readme)
                self.assertIn('64-bit (AZ04)', readme)
        with self.assertRaises(SystemExit):  # 64-bit parts in an armhf bundle
            self.build(out='bad-sclive4', **a64)
        src = self.extract(self.build())
        self.assertEqual((src / 'alsa-dir').read_text(), 'system/var/overlay/lib/alsa/conf.d\n')
        self.assertNotIn('64-bit', (src / 'README-INSTALL.txt').read_text())

    def test_install_uses_bundle_alsa_dir(self):
        hook64 = self.tmp / 'hook64'
        hook64.write_bytes(fake_elf(bdb.EM_AARCH64, b'hook'))
        suite64 = self.tmp / 'suite64'
        suite64.write_bytes(fake_elf(bdb.EM_AARCH64, b'suite'))
        r = self.build(prefix='PRIME4G2', suite=suite64, hook=hook64)
        dest = self.tmp / ('root/' + legacy.DATA_NAME)  # no /data on the test host: relative to dest
        with tarfile.open(r['bundle']) as t:
            t.extractall(self.tmp / 'x', **({'filter': 'data'} if hasattr(tarfile, 'data_filter') else {}))
        src = self.tmp / 'x/PRIME4G2-5.3.0.1.1-EngineX-OS-Data-Bundle'
        if Path('/data').is_dir():
            self.skipTest('/data exists on this host')
        self.sh(src / 'install.sh', dest)
        conf = self.tmp / 'root/system/var-lib/alsa/conf.d/99-enginex.conf'
        self.assertTrue(conf.exists())
        self.sh(dest / 'bundle/uninstall.sh', dest)
        self.assertFalse(conf.exists())

    def test_refuses_bad_input(self):
        (self.tmp / 'taken').mkdir()
        for kw in ({'version': '5.3'}, {'version': '5.3.0-x'}, {'out': 'taken'},
                   {'suite': self.tmp / 'packs.tar.gz'},
                   {'ui_packs': self.ui_tar({'icons/x.svg': b''}, 'nopacks.tar.gz')},
                   {'ui_packs': self.ui_tar({'packs/x': b'', '../evil': b''}, 'evil.tar.gz')},
                   {'prefix': 'PRIME4'}, {'prefix': '../x'}):
            with self.subTest(kw=kw), self.assertRaises(SystemExit):
                self.build(**kw)

    def sh(self, script, dest, alsa_dest=None, check=True):
        env = {**self.env, 'ENGINEX_CUSTOM': str(dest)}
        if alsa_dest:
            env['ENGINEX_ALSA_OVERLAY'] = str(alsa_dest)
        return subprocess.run(['sh', str(script)], env=env,
                              capture_output=True, text=True, check=check)

    def test_234_scripts_take_the_env_names_of_older_updaters(self):
        """Older updater environment names remain readable; current names take precedence."""
        src = self.extract(self.build())
        dest, alsa = self.tmp / 'old-env/enginex', self.tmp / 'old-env-alsa'
        old = {**self.env, (legacy.CUSTOM_ENV): str(dest), (legacy.ALSA_ENV): str(alsa)}
        res = subprocess.run(['sh', str(src / 'install.sh')], env=old, capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertEqual((dest / 'version.txt').read_text(), '5.3.0.1.1\n')
        self.assertTrue((alsa / '99-enginex.conf').is_file())
        self.assertFalse((self.tmp / 'data').exists())  # never the default /data of a deck
        res = subprocess.run(['sh', str(dest / 'bundle/uninstall.sh')], env=old, capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertFalse((alsa / '99-enginex.conf').exists())
        both = {**old, 'ENGINEX_CUSTOM': str(self.tmp / 'new-env'), 'ENGINEX_ALSA_OVERLAY': str(self.tmp / 'new-env-alsa')}
        res = subprocess.run(['sh', str(src / 'install.sh')], env=both, capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertTrue((self.tmp / 'new-env/version.txt').is_file() and (self.tmp / 'new-env-alsa/99-enginex.conf').is_file())
        self.assertFalse((dest / 'bundle').exists())

    def test_install_refuses_a_bundle_for_another_cpu_or_model(self):
        """BH-G2-1: install.sh checked only SHA256SUMS, so an intact SYSTEM ONE (arm64) bundle
        installed on an SC LIVE 4 (armhf) and replaced working binaries with ones it cannot run."""
        compat = self.tmp / 'compatible'
        compat.write_bytes(b'inmusic,jp21\0rockchip,rk3288\0')
        engine = self.tmp / 'Engine'
        engine.write_bytes(fake_elf(bdb.EM_ARM, b'engine'))
        aarch64 = self.tmp / 'suite64'
        aarch64.write_bytes(fake_elf(bdb.EM_AARCH64, b'suite'))
        hook64 = self.tmp / 'hook64.so'
        hook64.write_bytes(fake_elf(bdb.EM_AARCH64, b'hook'))
        # The deck's BusyBox od knows -b but not GNU's -A/-t: a GNU-only call refused every bundle.
        shims = self.tmp / 'busybox-shims'
        shims.mkdir()
        od = shims / 'od'
        od.write_text('#!/bin/sh\nfor a; do case $a in -b) ;; -*) echo "od: invalid option $a" >&2; exit 1 ;; esac; done\n'
                      f'exec {shutil.which("od")} "$@"\n')
        od.chmod(0o755)
        deck = {'ENGINEX_COMPATIBLE': str(compat), 'ENGINEX_SYSTEM_ELF': str(engine),
                'PATH': f"{shims}:{self.env.get('PATH', os.environ['PATH'])}"}

        def install(result, name):
            shutil.rmtree(self.tmp / 'x', ignore_errors=True)
            self.extract(result)
            src = next((self.tmp / 'x').iterdir())  # <PREFIX>-<VERSION>-EngineX-OS-Data-Bundle
            env = {**self.env, **deck, 'ENGINEX_CUSTOM': str(self.tmp / name), 'ENGINEX_ALSA_OVERLAY': str(self.tmp / (name + '-alsa'))}
            return subprocess.run(['sh', str(src / 'install.sh')], env=env, capture_output=True, text=True)

        res = install(self.build(out='sys1', prefix='SYSTEMONE', suite=aarch64, hook=hook64), 'd1')
        self.assertNotEqual(res.returncode, 0)
        self.assertIn('another CPU', res.stderr)
        self.assertFalse((self.tmp / 'd1/bundle').exists())
        res = install(self.build(out='live2', prefix='SCLIVE2'), 'd2')
        self.assertNotEqual(res.returncode, 0)
        self.assertIn('bundle is for SCLIVE2', res.stderr)
        self.assertFalse((self.tmp / 'd2/bundle').exists())
        res = install(self.build(out='live4', prefix='SCLIVE4'), 'd3')
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertEqual((self.tmp / 'd3/bundle/model').read_text(), 'SCLIVE4\n')

    def test_install_uninstall_does_not_call_host_commands(self):
        src = self.extract(self.build())
        dest = self.tmp / 'custom'
        alsa = self.tmp / 'alsa'
        self.sh(src / 'install.sh', dest, alsa_dest=alsa)
        self.sh(dest / 'bundle/uninstall.sh', dest, alsa_dest=alsa)
        self.assertFalse((dest / 'bundle').exists())
        self.assertEqual(self.host_commands.read_text(), '')

    def test_release_tag_is_baked_in_and_reaches_the_deck_by_both_install_paths(self):
        # Same-version re-release: version.txt stays, the tag says which release this build is.
        src = self.extract(self.build())
        self.assertEqual((src / 'release-tag').read_text(), 'v5.3.0.1.1\n')
        r = self.build(out='r2', release_tag='v5.3.0.1.1-r2')
        with tarfile.open(r['bundle']) as t:
            names = t.getnames()
            tag = t.extractfile(f'{TOP}/release-tag').read()
            sums = t.extractfile(f'{TOP}/SHA256SUMS').read().decode()
            install = t.extractfile(f'{TOP}/install.sh').read()
        self.assertEqual(tag, b'v5.3.0.1.1-r2\n')
        self.assertIn(f'{hashlib.sha256(tag).hexdigest()}  release-tag\n', sums)
        self.assertIn(f'{TOP}/version.txt', names)
        for bad in ('v5.3.0.2', '5.3.0.1.1-r2', 'v5.3.0.1.1-r0', 'v5.3.0.1.1-rc1', 'v5.3.0.1.1-r2 '):
            with self.subTest(bad=bad), self.assertRaises(SystemExit):
                self.build(out='bad', release_tag=bad)
        # install.sh (on-device, OTA bundle and bundle-carrying *-Update.img)
        shutil.rmtree(self.tmp / 'x')
        src = self.extract(r)
        self.assertEqual((src / 'install.sh').read_bytes(), install)
        dest = self.tmp / ('data/' + legacy.DATA_NAME)
        self.sh(src / 'install.sh', dest, alsa_dest=self.tmp / 'data/system/var/overlay/lib/alsa/conf.d')
        self.assertEqual((dest / 'bundle/release-tag').read_text(), 'v5.3.0.1.1-r2\n')
        self.assertEqual((dest / 'version.txt').read_text(), '5.3.0.1.1\n')
        # host-install-userdata.py (EngineX-Installer writing the data partition)
        for tool in ('debugfs', 'mkfs.ext4'):
            if subprocess.run(['which', tool], capture_output=True).returncode != 0:
                self.skipTest(f'{tool} not installed on this host')
        img = self.tmp / 'userdata.img'
        subprocess.run(['dd', 'if=/dev/zero', f'of={img}', 'bs=1M', 'count=32'], check=True, capture_output=True)
        subprocess.run(['mkfs.ext4', '-F', str(img)], check=True, capture_output=True)
        hspec = importlib.util.spec_from_file_location('host_install_userdata', HERE / 'host-install-userdata.py')
        hmod = importlib.util.module_from_spec(hspec)
        hspec.loader.exec_module(hmod)
        hmod.inject(img, r['bundle'])
        cat = subprocess.run(['debugfs', '-R', 'cat /enginex/bundle/release-tag', str(img)], capture_output=True, text=True).stdout
        self.assertEqual(cat, 'v5.3.0.1.1-r2\n')

    def test_same_version_revision_tag_upgrade_clears_safe_mode_while_reinstall_keeps_it(self):
        r2 = self.build(out='rev-r2', release_tag='v5.3.0.1.1-r2')
        r3 = self.build(out='rev-r3', release_tag='v5.3.0.1.1-r3')
        src_r2 = self.extract(r2)
        dest = self.tmp / ('data-rev/' + legacy.DATA_NAME)
        alsa_dest = self.tmp / 'data-rev/system/var/overlay/lib/alsa/conf.d'

        # 1. Install v5.3.0.1.1-r2, then simulate engine-ui-guard falling back to persistent safe-mode.
        self.sh(src_r2 / 'install.sh', dest, alsa_dest=alsa_dest)
        for marker, val in (('safe-mode', 'ui-ready-timeout\n'), ('boot-failures', '3\n'),
                            ('mods-quarantined', ''), ('last-crash', '')):
            (dest / 'ui' / marker).write_text(val)

        # 2. Reinstalling the exact same v5.3.0.1.1-r2 preserves safe-mode fallback.
        self.sh(src_r2 / 'install.sh', dest, alsa_dest=alsa_dest)
        self.assertTrue((dest / 'ui/safe-mode').exists(), 'same-release reinstall must preserve safe-mode')
        self.assertTrue((dest / 'ui/boot-failures').exists(), 'same-release reinstall must preserve boot-failures')

        # 3. Upgrading to v5.3.0.1.1-r3 (same version.txt, new release-tag) clears safe-mode & crash markers.
        shutil.rmtree(self.tmp / 'x')
        src_r3 = self.extract(r3)
        self.sh(src_r3 / 'install.sh', dest, alsa_dest=alsa_dest)
        self.assertEqual((dest / 'bundle/release-tag').read_text(), 'v5.3.0.1.1-r3\n')
        for marker in ('safe-mode', 'boot-failures', 'mods-quarantined', 'last-crash'):
            self.assertFalse((dest / 'ui' / marker).exists(), f'-rN upgrade must clear ui/{marker}')

        # 4. Also verify host-install-userdata.py backup injection recovery.
        for tool in ('debugfs', 'mkfs.ext4'):
            if subprocess.run(['which', tool], capture_output=True).returncode != 0:
                return
        img = self.tmp / 'userdata-rev.img'
        subprocess.run(['dd', 'if=/dev/zero', f'of={img}', 'bs=1M', 'count=32'], check=True, capture_output=True)
        subprocess.run(['mkfs.ext4', '-F', str(img)], check=True, capture_output=True)
        hspec = importlib.util.spec_from_file_location('host_install_userdata_rev', HERE / 'host-install-userdata.py')
        hmod = importlib.util.module_from_spec(hspec)
        hspec.loader.exec_module(hmod)
        hmod.inject(img, r2['bundle'])
        flag = self.tmp / 'safe-flag'
        flag.write_text('ui-ready-timeout\n')
        subprocess.run(
            ['debugfs', '-w', '-R', f'write "{flag}" "/enginex/ui/safe-mode"', str(img)],
            check=True, capture_output=True, text=True,
        )
        # Re-injecting r2 over r2 keeps safe-mode; injecting r3 over r2 clears it.
        hmod.inject(img, r2['bundle'])
        self.assertEqual(hmod.image_kind(img, 'enginex/ui/safe-mode'), 'regular')
        hmod.inject(img, r3['bundle'])
        self.assertIsNone(hmod.image_kind(img, 'enginex/ui/safe-mode'))

    def test_sd_high_speed_script_is_packaged_and_wired_at_boot(self):
        src = self.extract(self.build())
        script = src / 'bin/enginex-sd-highspeed'
        self.assertTrue(script.is_file())
        self.assertTrue(script.stat().st_mode & 0o100)
        self.assertEqual(
            script.read_bytes(),
            (HERE.parents[1] / 'rootfs-overlay/usr/local/bin/enginex-sd-highspeed').read_bytes(),
        )
        self.assertIn('bin/enginex-sd-highspeed', (src / 'SHA256SUMS').read_text())
        boot = (src / 'boot-activate.sh').read_text()
        self.assertIn('enginex-sd-highspeed.service', boot)
        self.assertIn('Wants=sys-kernel-debug.mount', boot)
        self.assertIn('61-enginex-sd-highspeed.rules', boot)
        self.assertIn('systemctl start --no-block enginex-sd-highspeed.service', boot)
        self.assertNotIn('ExecStartPre=-$bin_dir/enginex-sd-highspeed boot', boot)
        self.assertNotIn('"$bin_dir/enginex-sd-highspeed" boot', boot)


    def test_install_then_uninstall_keeps_user_data(self):
        src = self.extract(self.build())
        dest = self.tmp / ('data/' + legacy.DATA_NAME)
        alsa_dest = self.tmp / 'data/system/var/overlay/lib/alsa/conf.d'
        dest.mkdir(parents=True)
        (dest / 'authorized_keys').write_text('ssh-ed25519 AAAA test\n')
        (dest / 'ui').mkdir()
        (dest / 'ui/safe-mode').write_text('1')
        self.sh(src / 'install.sh', dest, alsa_dest=alsa_dest)
        self.assertEqual((dest / 'bundle/bin/enginex-suite').read_bytes(), self.suite_bytes)
        self.assertEqual((dest / 'ui/packs/a/Main.qml').read_bytes(), b'Item {}')
        self.assertTrue((dest / 'ui/icons/x.svg').exists())
        self.assertFalse((dest / 'ui/safe-mode').exists())
        self.assertTrue((dest / 'bundle/boot-activate.sh').exists())
        self.assertTrue((dest / 'bundle/boot-activate.sh').stat().st_mode & 0o100)
        self.assertTrue((dest / 'bundle/99-enginex.conf').exists())
        self.assertTrue((alsa_dest / '99-enginex.conf').exists())
        self.assertEqual((dest / 'version.txt').read_text(), '5.3.0.1.1\n')
        self.assertEqual(oct(dest.stat().st_mode & 0o777), '0o700')
        self.assertEqual([p.name for p in dest.glob('.bundle.*')], [])
        self.sh(src / 'install.sh', dest, alsa_dest=alsa_dest)  # reinstall over itself
        self.sh(dest / 'bundle/uninstall.sh', dest, alsa_dest=alsa_dest)
        self.assertEqual(sorted(p.name for p in dest.iterdir()), ['authorized_keys', 'ui'])
        self.assertEqual(list((dest / 'ui').iterdir()), [])
        self.assertFalse((alsa_dest / '99-enginex.conf').exists())
        self.assertNotEqual(self.sh(src / 'uninstall.sh', dest, alsa_dest=alsa_dest, check=False).returncode, 0)

    def test_uninstall_removes_qml_bytecode_without_changing_user_data(self):
        src = self.extract(self.build())
        dest, engine, alsa = self.tmp / 'custom', self.tmp / 'engine', self.tmp / 'alsa'
        self.sh(src / 'install.sh', dest, alsa_dest=alsa)
        private, shared = dest / 'ui/qml-cache', engine / '.cache/qml'
        for cache in (private, shared):
            cache.mkdir(parents=True)
            (cache / 'bad.qmlc').write_bytes(b'corrupt bytecode')
        keep = {engine / 'State/PlanckClientState.json': b'player settings',
                engine / 'Engine Library/Database2/m.db': b'library',
                engine / '.cache/artwork/cover.jpg': b'artwork',
                dest / 'cache/music.flac': b'music'}
        for path, data in keep.items():
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_bytes(data)
        env = {**self.env, 'ENGINEX_CUSTOM': str(dest), 'ENGINEX_ALSA_OVERLAY': str(alsa),
               'ENGINEX_ENGINE_DATA_DIR': str(engine)}
        subprocess.run(['sh', str(dest / 'bundle/uninstall.sh')], env=env,
                       capture_output=True, text=True, check=True)
        self.assertFalse(private.exists())
        self.assertFalse(shared.exists())
        for path, data in keep.items():
            self.assertEqual(path.read_bytes(), data, str(path))

    def test_uninstall_keeps_packs_installed_by_someone_else(self):
        src = self.extract(self.build())
        dest = self.tmp / 'custom'
        alsa = self.tmp / 'alsa'
        self.sh(src / 'install.sh', dest, alsa_dest=alsa)
        (dest / 'ui/.pack-id').write_text('image\n')  # the image's prepare unit took over
        self.sh(dest / 'bundle/uninstall.sh', dest, alsa_dest=alsa)
        self.assertTrue((dest / 'ui/packs/a/Main.qml').exists())
        self.assertFalse((dest / 'bundle').exists())

    def test_uninstall_removes_the_stand_in_tidal_account_and_both_alsa_files(self):
        # BH2-A7-11: boot-activate.sh's stand-in TIDAL account stayed in /data/StreamingAccounts.json
        # (stock Engine then shows TIDAL signed in and every request fails), and so did the ALSA
        # file in the directory this model does not use (the installer's image carries both).
        standin = ('"TIDAL": "{\\"provider\\":\\"TIDAL\\",\\"providerType\\":\\"TIDAL\\",'
                   '\\"accessToken\\":\\"enginex\\",\\"refreshToken\\":\\"enginex\\"}"')
        other = '"Beatport": "{\\"provider\\":\\"Beatport\\",\\"accessToken\\":\\"real-b\\"}"'
        third = '"SoundCloud": "{\\"provider\\":\\"SoundCloud\\",\\"accessToken\\":\\"real-s\\"}"'
        real = standin.replace('enginex', 'a-real-token')
        cases = {
            'only': ('{\n    %s\n}\n' % standin, {}),
            'first': ('{\n    %s,\n    %s\n}\n' % (standin, other), {'Beatport'}),
            'last': ('{\n    %s,\n    %s\n}\n' % (other, standin), {'Beatport'}),
            'middle': ('{\n    %s,\n    %s,\n    %s\n}\n' % (other, standin, third), {'Beatport', 'SoundCloud'}),
            # what boot-activate.sh makes of a one-line file
            'one-line': ('{\n    %s,%s}\n' % (standin, other), {'Beatport'}),
            'compact': ('{%s,%s}' % (other, standin.replace('": "', '":"')), {'Beatport'}),
            'real-login': ('{\n    %s,\n    %s\n}\n' % (real, other), {'TIDAL', 'Beatport'}),
            'no-tidal': ('{\n    %s\n}\n' % other, {'Beatport'}),
        }
        import json
        src = self.extract(self.build())
        for name, (text, want) in cases.items():
            with self.subTest(accounts=name):
                root = self.tmp / ('data-' + name)
                dest = root / 'enginex'
                used = root / 'system/var/overlay/lib/alsa/conf.d'
                unused = root / 'system/var-lib/alsa/conf.d'
                self.sh(src / 'install.sh', dest, alsa_dest=used)
                unused.mkdir(parents=True)
                shutil.copy(used / '99-enginex.conf', unused / '99-enginex.conf')
                accounts = root / 'StreamingAccounts.json'
                accounts.write_text(text)
                env = {**self.env, 'ENGINEX_CUSTOM': str(dest), 'ENGINEX_ALSA_OVERLAY': str(used),
                       'ENGINEX_STREAMING_ACCOUNTS': str(accounts)}
                subprocess.run(['sh', str(dest / 'bundle/uninstall.sh')], env=env, capture_output=True, text=True, check=True)
                left = json.loads(accounts.read_text())
                self.assertEqual(set(left), set(want), accounts.read_text())
                if name == 'real-login':
                    self.assertIn('a-real-token', left['TIDAL'])
                if name in ('real-login', 'no-tidal'):
                    self.assertEqual(accounts.read_text(), text)
                self.assertFalse((used / '99-enginex.conf').exists())
                self.assertFalse((unused / '99-enginex.conf').exists(), 'the ALSA file of the unused directory stayed')
                self.assertFalse((root / 'StreamingAccounts.json.tmp').exists())
        self.assertEqual(self.host_commands.read_text(), '')

    def test_damaged_bundle_installs_nothing(self):
        src = self.extract(self.build())
        (src / 'bin/enginex-suite').write_bytes(b'\x7fELF tampered')
        dest = self.tmp / 'custom'
        r = self.sh(src / 'install.sh', dest, alsa_dest=self.tmp / 'alsa', check=False)
        self.assertNotEqual(r.returncode, 0)
        self.assertIn('SHA256SUMS mismatch', r.stderr)
        self.assertFalse(dest.exists())

    def test_host_install_userdata(self):
        if subprocess.run(['which', 'debugfs'], capture_output=True).returncode != 0:
            self.skipTest('debugfs not installed on this host')
        if subprocess.run(['which', 'mkfs.ext4'], capture_output=True).returncode != 0:
            self.skipTest('mkfs.ext4 not installed on this host')
        r = self.build()
        img = self.tmp / 'userdata.img'
        subprocess.run(['dd', 'if=/dev/zero', f'of={img}', 'bs=1M', 'count=32'], check=True, capture_output=True)
        subprocess.run(['mkfs.ext4', '-F', str(img)], check=True, capture_output=True)

        # Pre-seed an existing user file in userdata.img
        subprocess.run(['debugfs', '-w', '-R', 'mkdir /Music', str(img)], check=True, capture_output=True)
        subprocess.run(['debugfs', '-w', '-R', 'write /etc/hosts /Music/my_track.mp3', str(img)], check=True, capture_output=True)

        hspec = importlib.util.spec_from_file_location('host_install_userdata', HERE / 'host-install-userdata.py')
        hmod = importlib.util.module_from_spec(hspec)
        hspec.loader.exec_module(hmod)

        res = hmod.inject(img, r['bundle'])
        self.assertEqual(res['status'], 'ok')

        fsck = subprocess.run(['e2fsck', '-f', '-y', str(img)], capture_output=True, text=True)
        self.assertIn(fsck.returncode, (0, 1, 2))

        stat_out = subprocess.run(['debugfs', '-R', 'stat /Music/my_track.mp3', str(img)], capture_output=True, text=True).stdout
        self.assertIn('regular', stat_out)

        hook_out = subprocess.run(['debugfs', '-R', 'stat /system/var/overlay/lib/alsa/conf.d/99-enginex.conf', str(img)], capture_output=True, text=True).stdout
        self.assertIn('regular', hook_out)
        self.assertIn('0644', hook_out)

        suite_out = subprocess.run(['debugfs', '-R', 'stat /enginex/bundle/bin/enginex-suite', str(img)], capture_output=True, text=True).stdout
        self.assertIn('0755', suite_out)
        # Fresh images write only the current data and ALSA paths.
        out = subprocess.run(['debugfs', '-R', 'stat /' + legacy.DATA_NAME, str(img)], capture_output=True, text=True).stdout
        self.assertNotIn('Type:', out)
        out = subprocess.run(['debugfs', '-R', 'stat /enginex/bundle/lib/libengine-ui-hook.so', str(img)], capture_output=True, text=True).stdout
        self.assertIn('Type: regular', out)

        # AZ04 (#76): the ALSA file goes where its var-lib.mount reads /var/lib from.
        for part in ('suite64', 'hook64'):
            (self.tmp / part).write_bytes(fake_elf(bdb.EM_AARCH64, part.encode()))
        r64 = self.build('out64', prefix='SYSTEMONE', suite=self.tmp / 'suite64', hook=self.tmp / 'hook64')
        img64 = self.tmp / 'userdata64.img'
        subprocess.run(['dd', 'if=/dev/zero', f'of={img64}', 'bs=1M', 'count=32'], check=True, capture_output=True)
        subprocess.run(['mkfs.ext4', '-F', str(img64)], check=True, capture_output=True)
        hmod.inject(img64, r64['bundle'])
        hook_out = subprocess.run(['debugfs', '-R', 'stat /system/var-lib/alsa/conf.d/99-enginex.conf', str(img64)], capture_output=True, text=True).stdout
        self.assertIn('regular', hook_out)

        # #116: --ssh-key lands as /enginex/authorized_keys, 0600; a missing or empty key injects nothing.
        self.assertNotIn('Type: regular', subprocess.run(['debugfs', '-R', 'stat /enginex/authorized_keys', str(img64)],
                                                          capture_output=True, text=True).stdout)
        key = self.tmp / 'id_ed25519.pub'
        key.write_text('ssh-ed25519 AAAAtest user@host\n')
        hmod.inject(img64, r64['bundle'], ssh_key=key)
        st = subprocess.run(['debugfs', '-R', 'stat /enginex/authorized_keys', str(img64)], capture_output=True, text=True).stdout
        self.assertIn('Mode:  0600', st)
        got = subprocess.run(['debugfs', '-R', 'cat /enginex/authorized_keys', str(img64)], capture_output=True, text=True).stdout
        self.assertEqual(got, key.read_text())
        (self.tmp / 'empty.pub').write_text('\n')
        for bad in (self.tmp / 'empty.pub', self.tmp / 'missing.pub'):
            with self.assertRaises(SystemExit):
                hmod.inject(img64, r64['bundle'], ssh_key=bad)

        # #215: host-install-userdata.py also accepts *-Update.img directly, clears gen2-locked, and rejects corrupt payload.
        subprocess.run(['debugfs', '-w', '-R', 'write /etc/hosts /enginex/gen2-locked', str(img64)], check=True, capture_output=True)
        hmod.inject(img64, r64['image'])
        self.assertNotIn('Type: regular', subprocess.run(['debugfs', '-R', 'stat /enginex/gen2-locked', str(img64)],
                                                         capture_output=True, text=True).stdout)
        self.assertIn('Type: regular', subprocess.run(['debugfs', '-R', 'stat /enginex/gen2-unlocked', str(img64)],
                                                      capture_output=True, text=True).stdout)
        raw_img = Path(r64['image']).read_bytes()
        bad_img = self.tmp / 'corrupt-update.img'
        bad_img.write_bytes(raw_img[:-1] + bytes([raw_img[-1] ^ 1]))
        with self.assertRaises(SystemExit):
            hmod.inject(img64, bad_img)

    def test_host_install_keeps_a_legacy_dir_for_the_first_boot_to_rename(self):
        for tool in ('debugfs', 'mkfs.ext4'):
            if subprocess.run(['which', tool], capture_output=True).returncode != 0:
                self.skipTest(f'{tool} not installed on this host')
        r = self.build()
        img = self.tmp / 'legacy.img'
        subprocess.run(['dd', 'if=/dev/zero', f'of={img}', 'bs=1M', 'count=32'], check=True, capture_output=True)
        subprocess.run(['mkfs.ext4', '-F', str(img)], check=True, capture_output=True)
        subprocess.run(['debugfs', '-w', '-R', ('mkdir /' + legacy.DATA_NAME), str(img)], check=True, capture_output=True)
        hspec = importlib.util.spec_from_file_location('host_install_userdata', HERE / 'host-install-userdata.py')
        hmod = importlib.util.module_from_spec(hspec)
        hspec.loader.exec_module(hmod)
        hmod.inject(img, r['bundle'])
        stat = lambda rel: subprocess.run(['debugfs', '-R', f'stat {rel}', str(img)], capture_output=True, text=True).stdout
        self.assertIn('Type: directory', stat('/' + legacy.DATA_NAME))
        self.assertNotIn('Type:', stat('/' + legacy.DATA_NAME + '/version.txt'))
        self.assertIn('Type: regular', stat('/enginex/version.txt'))

    def test_host_install_fails_when_a_write_did_not_land(self):
        """BH-G2-3: debugfs exits 0 when a write fails and the readback only looked at three files,
        so an image without (or with a cut) UI hook was reported ok and flashed."""
        for tool in ('debugfs', 'mkfs.ext4'):
            if subprocess.run(['which', tool], capture_output=True).returncode != 0:
                self.skipTest(f'{tool} not installed on this host')
        r = self.build()
        hspec = importlib.util.spec_from_file_location('host_install_userdata', HERE / 'host-install-userdata.py')
        hmod = importlib.util.module_from_spec(hspec)
        hspec.loader.exec_module(hmod)
        short = self.tmp / 'short.so'
        short.write_bytes(b'\x7fELF')
        shims = self.tmp / 'debugfs-shim'
        shims.mkdir()
        # Only the batch write is altered: the UI hook's write reads another source, as when the
        # image fills up or a path is wrong; every other command runs on the real debugfs.
        (shims / 'debugfs').write_text(r'''#!/bin/sh
if [ "$1" = -w ] && [ "$2" = -f ]; then
    sed -i "s|^write \"[^\"]*/libengine-ui-hook.so\"|write \"$HOOK_SRC\"|" "$3"
fi
exec REAL "$@"
'''.replace('REAL', shutil.which('debugfs')))
        (shims / 'debugfs').chmod(0o755)
        for name, src in (('missing', '/nonexistent/libengine-ui-hook.so'), ('truncated', str(short))):
            with self.subTest(name):
                img = self.tmp / f'{name}.img'
                subprocess.run(['dd', 'if=/dev/zero', f'of={img}', 'bs=1M', 'count=32'], check=True, capture_output=True)
                subprocess.run(['mkfs.ext4', '-F', str(img)], check=True, capture_output=True)
                env = {'PATH': f"{shims}:{os.environ['PATH']}", 'HOOK_SRC': src}
                with mock.patch.dict(os.environ, env):
                    with self.assertRaises(SystemExit) as cm:
                        hmod.inject(img, r['bundle'])
                self.assertIn('libengine-ui-hook.so', str(cm.exception))
        img = self.tmp / 'good.img'  # unaltered: every file and the compat link read back
        subprocess.run(['dd', 'if=/dev/zero', f'of={img}', 'bs=1M', 'count=32'], check=True, capture_output=True)
        subprocess.run(['mkfs.ext4', '-F', str(img)], check=True, capture_output=True)
        self.assertEqual(hmod.inject(img, r['bundle'])['status'], 'ok')

    def test_r5_loader_survives_refused_and_interrupted_upgrades(self):
        result = self.build(version='5.3.0.5')
        old_func = legacy.PROJECT + '_alsa_boot_hook'
        for layout in ('alias', 'directory'):
            for fault in ('checksum', 'copy', 'metadata', 'power-cut'):
                with self.subTest(layout=layout, fault=fault), tempfile.TemporaryDirectory(dir=self.tmp) as tmp:
                    root = Path(tmp); data = root / 'data'
                    current, previous = data / 'enginex', data / legacy.DATA_NAME
                    live = current if layout == 'alias' else previous
                    (live / 'bundle/lib').mkdir(parents=True)
                    (live / 'ui/packs').mkdir(parents=True)
                    (live / 'version.txt').write_text('5.3.0.4\n')
                    hook = live / 'bundle/lib/libengine-ui-hook.so'
                    hook.write_bytes(fake_elf(bdb.EM_ARM, old_func.encode()))
                    (live / 'bundle/boot-activate.sh').write_text('exit 0\n')
                    if layout == 'alias': previous.symlink_to('enginex')
                    alsa = data / 'system/var/overlay/lib/alsa/conf.d'
                    alsa.mkdir(parents=True)
                    config = alsa / legacy.ALSA_FILE
                    original = 'lib "' + str(previous / 'bundle/lib/libengine-ui-hook.so') + '"\nfunc ' + old_func + '\n'
                    config.write_text(original)
                    source = root / 'source'
                    with tarfile.open(result['bundle']) as archive:
                        archive.extractall(source, **({'filter': 'data'} if hasattr(tarfile, 'data_filter') else {}))
                    source = next(source.iterdir())
                    script = source / 'install.sh'
                    script.write_text(script.read_text().replace('/data', str(data)))
                    sums = source / 'SHA256SUMS'
                    sums.write_text(''.join((hashlib.sha256(script.read_bytes()).hexdigest() + '  install.sh'
                                            if line.endswith('  install.sh') else line) + '\n'
                                           for line in sums.read_text().splitlines()))
                    if fault == 'checksum': (source / 'version.txt').write_text('damaged\n')
                    shims = root / 'bin'; shims.mkdir()
                    (shims / 'cp').write_text('#!/bin/sh\ncase "$FAULT:$1" in copy:-R|metadata:version.txt) exit 17 ;; esac\nexec ' + shutil.which('cp') + ' "$@"\n')
                    (shims / 'mv').write_text('#!/bin/sh\nif [ "$FAULT" = power-cut ]; then case "$1" in */.bundle.*/ui/packs) kill -KILL "$PPID"; exit 1 ;; esac; fi\nexec ' + shutil.which('mv') + ' "$@"\n')
                    for shim in shims.iterdir(): shim.chmod(0o755)
                    env = {**self.env, 'PATH': str(shims) + ':' + self.env['PATH'], 'FAULT': fault}
                    proc = subprocess.run(['sh', str(script)], env=env, capture_output=True, text=True)
                    self.assertNotEqual(proc.returncode, 0, proc.stdout)
                    if fault != 'checksum': self.assertNotIn('SHA256SUMS mismatch', proc.stderr)
                    if fault == 'power-cut':
                        self.assertEqual(proc.returncode, -9, proc.stderr)
                        self.assertTrue((current / '.install-old').is_dir())
                        recovery = root / 'recover.sh'
                        recovery.write_text((source / 'boot-activate.sh').read_text().replace('/data', str(data))
                                            .replace('/run', str(root / 'run'))
                                            .replace('/var/lib', str(root / 'var-lib'))
                                            .replace('/etc/enginex', str(root / 'etc-current'))
                                            .replace(legacy.IMAGE_DIR, str(root / 'etc-previous'))
                                            .replace('/usr/Engine/Scripts/engine', str(root / 'no-engine-script')))
                        proc = subprocess.run(['sh', str(recovery)], env={**env, 'ENGINEX_LEAVE_LOCKED': '1'}, capture_output=True, text=True)
                        self.assertEqual(proc.returncode, 0, proc.stderr)
                    self.assertEqual(config.read_text() if config.exists() else '', original)
                    self.assertTrue((previous / 'bundle/lib/libengine-ui-hook.so').is_file())
                    self.assertEqual((previous / 'bundle/lib/libengine-ui-hook.so').read_bytes(), fake_elf(bdb.EM_ARM, old_func.encode()))
                    if layout == 'alias': self.assertEqual(os.readlink(previous), 'enginex')
                    else: self.assertTrue(previous.is_dir() and not previous.is_symlink())

    def install_ab(self, mv_on_packs):
        """Install version A, then version B with an mv that does `mv_on_packs` (shell) when B's staged
        ui/packs is moved into place, i.e. after B's bundle is already active (BH-G2-4)."""
        dest, alsa = self.tmp / 'gen', self.tmp / 'gen-alsa'

        def unpack(result):  # extract() names the default version's directory
            shutil.rmtree(self.tmp / 'x', ignore_errors=True)
            self.extract(result)
            return next((self.tmp / 'x').iterdir())
        self.sh(unpack(self.build('a')) / 'install.sh', dest, alsa_dest=alsa)
        b = self.build('b', version='5.3.0.2', ui_packs=self.ui_tar({'packs/a/Main.qml': b'Item { B }'}, 'b.tar.gz'))
        shims = self.tmp / 'mv-shim'
        shims.mkdir(exist_ok=True)
        (shims / 'mv').write_text(
            '#!/bin/sh\n'
            f'case "$1" in */.bundle.*/ui/packs) {mv_on_packs} ;; esac\n'
            f'exec {shutil.which("mv")} "$@"\n')
        (shims / 'mv').chmod(0o755)
        env = {**self.env, 'ENGINEX_CUSTOM': str(dest), 'ENGINEX_ALSA_OVERLAY': str(alsa),
               'PATH': f"{shims}:{self.env['PATH']}"}
        src = unpack(b)
        self.assertIn('5.3.0.2', src.name)
        res = subprocess.run(['sh', str(src / 'install.sh')], env=env, capture_output=True, text=True)
        return dest, alsa, res

    def assert_generation_a(self, dest, alsa):
        self.assertEqual((dest / 'bundle/version.txt').read_text(), '5.3.0.1.1\n')
        self.assertEqual((dest / 'ui/packs/a/Main.qml').read_bytes(), b'Item {}')
        self.assertEqual((dest / 'ui/icons/x.svg').read_bytes(), b'<svg/>')
        self.assertEqual((dest / 'ui/.pack-version').read_text(), '5.3.0.1.1\n')
        self.assertEqual((dest / 'version.txt').read_text(), '5.3.0.1.1\n')
        self.assertEqual((dest / 'gen2-unlocked').read_text(), '1\n')
        self.assertTrue((alsa / '99-enginex.conf').is_file())
        left = sorted(str(p.relative_to(dest)) for p in dest.rglob('*')
                      if p.name.startswith(('.install-', '.bundle.')) or p.name.endswith(('.replaced', '.undo')))
        self.assertEqual(left, [])

    def test_install_failure_keeps_the_previous_generation(self):
        """BH-G2-4: install.sh deleted the old bundle before the UI packs were in place, so a failure
        after that left B's bundle with no packs (A's parked in packs.replaced) and A's markers."""
        dest, alsa, res = self.install_ab('echo "mv: cannot move" >&2; exit 1')
        self.assertNotEqual(res.returncode, 0)
        self.assert_generation_a(dest, alsa)

    def test_boot_undoes_an_install_cut_off_half_way(self):
        """BH-G2-4: a power cut between swapping the bundle and the UI packs; the next boot puts the
        previous generation back and runs its activator instead of starting a half-installed B."""
        dest, alsa, res = self.install_ab('kill -9 $PPID; exit 1')
        self.assertNotEqual(res.returncode, 0)
        self.assertEqual((dest / 'bundle/version.txt').read_text(), '5.3.0.2\n')  # cut off half-way
        self.assertFalse((dest / 'ui/packs').exists())
        # The generation that comes back records that its own activator ran; the /run paths of the
        # activator that finds the half-done install stay in this test's scratch dir.
        mark = self.tmp / 'activated'
        for a in (dest / '.install-old/bundle/boot-activate.sh',):
            if a.exists():
                a.write_text(f'#!/bin/sh\necho "$0" > {mark}\n')
        run_dir = self.tmp / 'run'
        (run_dir / 'systemd/system').mkdir(parents=True)
        b_activate = dest / 'bundle/boot-activate.sh'
        b_activate.write_text(b_activate.read_text().replace('/run/', f'{run_dir}/'))
        env = {**self.env, 'ENGINEX_CUSTOM': str(dest), 'ENGINEX_ALSA_OVERLAY': str(alsa),
               'ENGINEX_PID1_COMM': str(self.pid1_systemd()),
               'ENGINEX_STREAMING_ACCOUNTS': str(self.tmp / 'StreamingAccounts.json'),
               'ENGINEX_PRODUCT_CODE_FILE': str(self.tmp / 'product-code'),
               'ENGINEX_TIMESYNC_LIB_DIR': str(self.tmp / 'no-lib')}
        res = subprocess.run(['sh', str(b_activate)], env=env, capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assert_generation_a(dest, alsa)
        self.assertEqual(mark.read_text().strip(), str(dest / 'bundle/boot-activate.sh'))

    def migrate(self, legacy_files, new_files=None):
        """Run the bundle's install.sh with /data pointed at a scratch dir."""
        src = self.extract(self.build())
        data = self.tmp / 'data'
        for name, files in (((legacy.DATA_NAME), legacy_files), ('enginex', new_files)):
            for rel, text in (files or {}).items():
                (data / name / rel).parent.mkdir(parents=True, exist_ok=True)
                (data / name / rel).write_text(text)
        script = src / 'install.sh'
        script.write_text(script.read_text().replace('/data', str(data)))
        sums = src / 'SHA256SUMS'  # install.sh is listed: re-seal it after the path swap
        sums.write_text(''.join(
            (hashlib.sha256(script.read_bytes()).hexdigest() + '  install.sh\n') if l.endswith(' install.sh') or l.endswith('  install.sh') else l + '\n'
            for l in sums.read_text().splitlines()))
        env = self.env
        r = subprocess.run(['sh', str(script)], env=env, capture_output=True, text=True)
        self.assertEqual(r.returncode, 0, r.stderr)
        return data

    def test_install_migrates_legacy_dir_without_a_symlink(self):
        data = self.migrate({'authorized_keys': 'key', 'Stream/song.flac': 'x', 'settings.conf': 's'})
        old, new = data / (legacy.DATA_NAME), data / 'enginex'
        self.assertFalse(os.path.lexists(old))
        self.assertEqual((new / 'authorized_keys').read_text(), 'key')
        self.assertEqual((new / 'Stream/song.flac').read_text(), 'x')
        self.assertTrue((new / 'bundle/boot-activate.sh').exists())
        self.assertEqual((new / 'version.txt').read_text(), '5.3.0.1.1\n')

    def test_install_merges_when_both_dirs_are_real_and_loses_nothing(self):
        data = self.migrate({'authorized_keys': 'old', 'a.txt': 'A', 'ui/x': 'old-ui'},
                            {'authorized_keys': 'new'})
        new = data / 'enginex'
        self.assertFalse(os.path.lexists(data / legacy.DATA_NAME))
        self.assertEqual((new / 'authorized_keys').read_text(), 'new')  # enginex wins
        self.assertEqual((new / 'a.txt').read_text(), 'A')
        leftovers = list(new.glob('legacy-data.*'))
        self.assertEqual(len(leftovers), 1)
        self.assertEqual((leftovers[0] / 'authorized_keys').read_text(), 'old')

    def test_fresh_install_creates_only_current_paths(self):
        data = self.migrate({})
        self.assertTrue((data / 'enginex/bundle').is_dir())
        self.assertFalse(os.path.lexists(data / legacy.DATA_NAME))

    def test_boot_activate_skips_missing_lib_uses_execstartpre_restore_tz_and_respects_newer_conf(self):
        r = self.build()
        src = self.extract(r)
        ba_text = (src / 'boot-activate.sh').read_text()

        # Never call 'systemctl stop engine.service' from boot-activate.sh (which runs in engine.service's cgroup);
        # restore Engine.conf via engine.service drop-in ExecStartPre=-.../boot-activate.sh --restore-tz + restart --no-block!
        self.assertNotIn('systemctl stop engine.service', ba_text)
        self.assertIn('ExecStartPre=-$bundle_dir/boot-activate.sh --restore-tz', ba_text)
        self.assertIn('systemctl restart --no-block engine.service', ba_text)

        root = self.tmp / 'gen2-boot'
        dest = root / 'enginex'
        (dest / 'bundle').mkdir(parents=True)
        shutil.copy2(src / 'boot-activate.sh', dest / 'bundle/boot-activate.sh')
        (dest / 'state').mkdir(parents=True)
        tz_state = dest / 'state/timezone'
        tz_state.write_text('America/New York\n')
        os.utime(tz_state, (1000, 1000))

        ts = self.tmp / 'timestamp'
        ts.write_text('20261030114129\n')
        build_epoch = 1793360489
        os.utime(ts, (build_epoch, build_epoch))

        zdir = self.tmp / 'zoneinfo'
        for rel in ('America/New_York', 'Europe/London', 'UTC'):
            (zdir / rel).parent.mkdir(parents=True, exist_ok=True)
            (zdir / rel).write_bytes(b'TZif2')

        pcode = self.tmp / 'product-code'
        pcode.write_text('JP21\n')

        run_dir = self.tmp / 'run'
        (run_dir / 'systemd/system').mkdir(parents=True)
        ba_relocated = self.tmp / 'boot-activate-reloc.sh'
        ba_relocated.write_text(ba_text.replace('/run/', str(run_dir) + '/'))
        ba_relocated.chmod(0o755)
        marker = run_dir / 'enginex-tz-newer'
        lib_dir = root / 'system/var/overlay/lib'
        env = dict(self.env,
                   ENGINEX_CUSTOM=str(dest),
                   ENGINEX_TIMESTAMP_FILE=str(ts),
                   ENGINEX_TIMESYNC_LIB_DIR=str(lib_dir),
                   ENGINEX_CONFIG_DIR=str(root / '.config'),
                   ENGINEX_ZONEINFO_DIR=str(zdir),
                   ENGINEX_PRODUCT_CODE_FILE=str(pcode),
                   ENGINEX_TZ_NEWER_MARKER=str(marker),
                   # The host's PID 1 and /data stay out of it (a sandbox has neither).
                   ENGINEX_PID1_COMM=str(self.pid1_systemd()),
                   ENGINEX_STREAMING_ACCOUNTS=str(self.tmp / 'StreamingAccounts.json'))

        # 1. Missing lib_dir must NOT be created; ExecStartPre (--restore-tz) writes America/New_York.
        res = subprocess.run(['sh', str(ba_relocated)], env=env, capture_output=True)
        self.assertEqual(res.returncode, 0, res.stderr)
        cmds = self.host_commands.read_text()
        self.assertNotIn('stop engine.service', cmds)
        self.host_commands.write_text('')
        self.assertFalse(lib_dir.exists())

        res = subprocess.run(['sh', str(ba_relocated), '--restore-tz'], env=env, capture_output=True)
        self.assertEqual(res.returncode, 0, res.stderr)
        conf = root / '.config/jp21.user.settings/AIR Music Technology/Engine.conf'
        self.assertEqual(conf.read_text(), '[TimeDateSettings]\nTZEnvVar=America/New_York\n')

        # 2. Existing lib_dir gets clock seeded to build_epoch; newer Engine.conf (Europe/London) is preserved.
        lib_dir.mkdir(parents=True)
        conf.write_text('[TimeDateSettings]\nTZEnvVar=Europe/London\n')
        os.utime(conf, (2000, 2000))
        res = subprocess.run(['sh', str(ba_relocated)], env=env, capture_output=True)
        self.assertEqual(res.returncode, 0, res.stderr)
        self.host_commands.write_text('')
        res = subprocess.run(['sh', str(ba_relocated), '--restore-tz'], env=env, capture_output=True)
        self.assertEqual(res.returncode, 0, res.stderr)
        clock = lib_dir / 'systemd/timesync/clock'
        self.assertEqual(int(clock.stat().st_mtime), build_epoch)
        self.assertEqual(conf.read_text(), '[TimeDateSettings]\nTZEnvVar=Europe/London\n')

        # 3. Newer state/timezone (user chose UTC) sets marker before stop; even if old Engine destructor
        #    bumps Engine.conf mtime during stop, --restore-tz consumes marker and writes UTC!
        tz_state.write_text('UTC\n')
        os.utime(tz_state, (3000, 3000))
        res = subprocess.run(['sh', str(ba_relocated)], env=env, capture_output=True)
        self.assertEqual(res.returncode, 0, res.stderr)
        self.host_commands.write_text('')
        # Simulate unhooked Engine destructor writing stale Europe/London at t=4000 during restart teardown
        conf.write_text('[TimeDateSettings]\nTZEnvVar=Europe/London\n')
        os.utime(conf, (4000, 4000))
        res = subprocess.run(['sh', str(ba_relocated), '--restore-tz'], env=env, capture_output=True)
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertEqual(conf.read_text(), '[TimeDateSettings]\nTZEnvVar=UTC\n')
        self.assertFalse(marker.exists())

    def test_234_boot_activate_over_an_older_releases_run(self):
        """#234: an update in place from a release before 5.3.0.5 (its updater ends its daemons by name
        and runs this boot-activate.sh; its installer runs it over SSH) leaves that release's units,
        drop-ins and runtime files in /run. Activation takes them out: every daemon has one unit, under
        its new name, the old deemixd unit is stopped and forgotten, and nothing outside /run moves."""
        src = self.extract(self.build())
        root = self.tmp / 'inplace'
        dest = root / 'enginex'
        res = subprocess.run(['sh', str(src / 'install.sh')], env={**self.env, 'ENGINEX_CUSTOM': str(dest),
                             'ENGINEX_ALSA_OVERLAY': str(root / 'alsa')}, capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr)
        run_dir = self.tmp / 'run-inplace'
        units = run_dir / 'systemd/system'
        r4 = {  # what r4's boot-activate.sh left loaded
            ('systemd/system/' + legacy.DEEMIX_UNIT): ('[Service]\nExecStart=/data/enginex/bundle/bin/' + legacy.DEEMIX + '\n'),
            'systemd/system/enginex-stream-sync.service': '[Service]\nExecStart=old\n',
            ('systemd/system/engine.service.d/' + legacy.DROPIN): ('[Service]\nEnvironment=' + legacy.UI_HOOK_ENV + '=x\n'),
            ('systemd/system/edisksd.service.d/' + legacy.DROPIN): '[Service]\nEnvironment=LD_PRELOAD=x\n',
            'systemd/system/foreign.service': 'not ours\n',
            (legacy.ENGINE_SCRIPT): '#!/bin/sh\n', (legacy.ASSIGNMENTS + '/role'): '13\n', (legacy.PROJECT + '/version.txt'): '5.3.0.4\n',
            (legacy.BOOT_CONVERTED): '', (legacy.TZ_NEWER): '',
        }
        for name, text in r4.items():
            (run_dir / name).parent.mkdir(parents=True, exist_ok=True)
            (run_dir / name).write_text(text)
        ba = self.tmp / 'boot-activate-inplace.sh'
        ba.write_text((src / 'boot-activate.sh').read_text().replace('/run/', str(run_dir) + '/')
                      .replace('/usr/Engine/Scripts/engine', str(self.tmp / 'no-engine-script')))
        env = dict(self.env, ENGINEX_CUSTOM=str(dest), ENGINEX_TIMESTAMP_FILE=str(self.tmp / 'no-ts'),
                   ENGINEX_CONFIG_DIR=str(root / '.config'), ENGINEX_PID1_COMM=str(self.pid1_systemd()),
                   ENGINEX_STREAMING_ACCOUNTS=str(self.tmp / 'StreamingAccounts.json'))
        res = subprocess.run(['sh', str(ba)], env=env, capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr)
        cmds = self.host_commands.read_text()
        self.host_commands.write_text('')
        for gone in (('systemd/system/' + legacy.DEEMIX_UNIT), ('systemd/system/engine.service.d/' + legacy.DROPIN),
                     ('systemd/system/edisksd.service.d/' + legacy.DROPIN), (legacy.ENGINE_SCRIPT), (legacy.ASSIGNMENTS),
                     (legacy.PROJECT), (legacy.BOOT_CONVERTED), (legacy.TZ_NEWER)):
            self.assertFalse(os.path.lexists(run_dir / gone), gone)
        self.assertEqual(sorted(p.name for p in units.glob('enginex-*.service')),
                         ['enginex-data-grow.service', 'enginex-perf-tune.service',
                          'enginex-sd-highspeed.service', 'enginex-stream-sync.service'])
        ss_text = (units / 'enginex-stream-sync.service').read_text()
        self.assertIn('Environment=GOMEMLIMIT=48MiB', ss_text)
        self.assertIn('Environment=GOGC=50', ss_text)
        self.assertNotIn('enginex-deemixd.service', ss_text)
        self.assertNotIn('ExecStart=old', ss_text)
        self.assertEqual([p.name for p in (units / 'engine.service.d').iterdir()], ['99-enginex.conf'])
        self.assertEqual((units / 'foreign.service').read_text(), 'not ours\n')
        self.assertTrue((run_dir / 'enginex-boot-converted').exists() and (run_dir / 'enginex-tz-newer').exists())
        self.assertIn(('stop ' + legacy.DEEMIX_UNIT), cmds)
        self.assertIn(('reset-failed ' + legacy.DEEMIX_UNIT), cmds)
        self.assertIn('stop enginex-rb-bridge.service enginex-deemixd.service enginex-power-profile.service', cmds)
        self.assertIn('restart --no-block enginex-stream-sync.service engine-guardian.service', cmds)
        self.assertLess(
            cmds.index('stop enginex-rb-bridge.service enginex-deemixd.service enginex-power-profile.service'),
            cmds.index('restart --no-block enginex-stream-sync.service engine-guardian.service'),
        )
        drop = (units / 'engine.service.d/99-enginex.conf').read_text()
        self.assertNotIn((legacy.PROJECT), drop.replace((legacy.DATA_DIR), ''))
        self.assertIn('Wants=enginex-stream-sync.service engine-guardian.service', drop)
        for var, prog in (
            ('ENGINEX_ENGINE_GUARDIAN', 'engine-guardian'),
            ('ENGINEX_RB_BRIDGE', 'rb-bridge'),
            ('ENGINEX_STREAM_SYNC', 'stream-sync'),
            ('ENGINEX_PERF_TUNE', 'enginex-perf-tune'),
        ):
            self.assertIn(f'Environment="{var}={dest}/bundle/bin/{prog}"', drop)
        # Downgrade restoration is retired; no leave script is emitted.
        self.assertFalse((run_dir / 'enginex/leave.sh').exists())
        # A second run (the next boot) has nothing old left to stop.
        res = subprocess.run(['sh', str(ba)], env=env, capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertNotIn(('enginex-' + legacy.DEEMIX), self.host_commands.read_text())
        self.host_commands.write_text('')

    def test_234_boot_activation_uses_the_upgrade_lock(self):
        """Boot activation delegates to the blocking guard; Engine-start helpers bypass leave activate."""
        src = self.extract(self.build())
        dest = self.tmp / 'recover' / 'enginex'
        (dest / 'bundle/bin').mkdir(parents=True)
        calls = self.tmp / 'recover.calls'
        recovered = self.tmp / 'recovered'
        suite = dest / 'bundle/bin/enginex-suite'
        suite.write_text(f'#!/bin/sh\necho "$*" >> {calls}\n'
                         '[ "$1 $2" = "leave activate" ] || exit 19\n'
                         f'[ "$#" != 3 ] || touch {recovered}\n'
                         'shift 2\nENGINEX_LEAVE_LOCKED=1 exec sh "$@"\n')
        suite.chmod(0o755)
        run_dir = self.tmp / 'run-recover'
        ba = dest / 'bundle/boot-activate.sh'
        ba.write_text((src / 'boot-activate.sh').read_text().replace('/run/', str(run_dir) + '/'))
        env = dict(self.env, ENGINEX_CUSTOM=str(dest), ENGINEX_LEAVE_ROOT=str(self.tmp / 'recover'),
                   ENGINEX_PID1_COMM=str(self.pid1_systemd()), ENGINEX_CONFIG_DIR=str(self.tmp / 'recover/.config'),
                   ENGINEX_TIMESTAMP_FILE=str(self.tmp / 'no-ts'), ENGINEX_PRODUCT_CODE_FILE=str(self.tmp / 'no-product-code'),
                   ENGINEX_CONVERT_MARK=str(self.tmp / 'boot-converted'), ENGINEX_MEDIA_ROOT=str(self.tmp / 'no-media'))
        r_tz = subprocess.run(['sh', str(ba), '--restore-tz'], env=env, capture_output=True, text=True)
        self.assertEqual(r_tz.returncode, 0, r_tz.stderr)
        r_cm = subprocess.run(['sh', str(ba), '--convert-mounted'], env=env, capture_output=True, text=True)
        self.assertEqual(r_cm.returncode, 0, r_cm.stderr)
        self.assertFalse(calls.exists(), 'Engine-start helpers must bypass leave activate')
        self.assertFalse(recovered.exists())
        self.assertFalse((run_dir / 'systemd/system/engine.service.d/99-enginex.conf').exists())
        subprocess.run(['sh', str(ba)], env=env, capture_output=True, text=True)
        self.assertEqual(calls.read_text().splitlines(), [f'leave activate {ba}'])
        self.assertTrue(recovered.exists())
        self.assertTrue((run_dir / 'systemd/system/engine.service.d/99-enginex.conf').exists())
        self.host_commands.write_text('')  # the boot run's systemctl calls went to the safe-bin stand-in

    def test_234_fallback_restarts_only_suite_service_applets(self):
        # The owner and a waiter both run "leave activate"; neither is a service to restart.
        commands = {
            101: ['enginex-suite', 'leave', 'activate', 'boot-activate.sh'],
            102: ['enginex-suite', 'leave', 'activate', 'boot-activate.sh'],
            103: ['enginex-suite', 'leave', 'install', 'stream-sync'],
            104: ['/data/EngineX copy/enginex-suite', 'stream-sync', '--listen', ':8080'],
            105: ['enginex-suite', 'rb-bridge', '--prolink'],
            106: ['enginex-suite', 'enginex-deemixd', '-state-dir', '/data/enginex/state'],
            107: [(legacy.SUITE), (legacy.DEEMIX)],
            108: ['enginex-suite', 'engine-guardian'],
            109: ['enginex-suite', 'stems-processor'],
            110: ['enginex-suite'],
            111: [],
            112: [(legacy.SUITE), 'leave', 'activate', 'boot-activate.sh'],
        }
        proc = self.tmp / 'proc'
        for pid, argv in commands.items():
            (proc / str(pid)).mkdir(parents=True)
            (proc / str(pid) / 'cmdline').write_bytes(b'\0'.join(a.encode() for a in argv))
        killed = self.tmp / 'killed'
        killed.touch()
        fallback = bdb.BOOT_ACTIVATE.rsplit('\nelse\n', 1)[1].rsplit('\nfi\n', 1)[0]
        fallback = fallback.replace('/proc/', str(proc) + '/')
        script = '''set -eu
restore_gen2_timezone() { :; }
convert_mounted() { :; }
pgrep() { printf '%s\\n' $TEST_PIDS; }
kill() { printf '%s\\n' "$1" >> "$KILLED"; }
pkill() { printf 'pkill %s\\n' "$*" >> "$KILLED"; }
''' + bdb.LEGACY_SHELL + fallback
        env = dict(self.env, ssh_start='', leave_pid='101', bin_dir=str(self.tmp / 'no-bin'),
                   TEST_PIDS=' '.join(map(str, commands)) + ' 113', KILLED=str(killed))
        res = subprocess.run(['sh', '-c', script], env=env, capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertEqual(killed.read_text().splitlines(), ['104', '105', '106', '107'])

    def test_234_systemd_fixture_still_isolates_the_generated_activator(self):
        """Validate the real-systemd fixture without running a host service."""
        src = self.extract(self.build())
        fixture = (HERE / 'test_gen2_systemd_activate.sh').read_text()
        start = fixture.index('import pathlib, re, sys\nsrc, dst, unit, dropin_dir, tmp = sys.argv[1:]')
        code = fixture[start:fixture.index('\nPY\n', start)]
        out = self.tmp / 'isolated-activate.sh'
        unit = 'enginex-fixture-test.service'
        dropin = '/run/systemd/system/' + unit + '.d'
        result = subprocess.run(
            [sys.executable, '-I', '-', str(src / 'boot-activate.sh'), str(out),
             unit, dropin, str(self.tmp)], input=code, capture_output=True, text=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        text = out.read_text()
        self.assertNotIn('\nleave_old_names\n', text)
        self.assertIn('systemctl restart --no-block ' + unit, text)
        self.assertIn(str(self.tmp / 'units'), text)
        self.assertIn(dropin, text)

    def test_234_explicit_data_paths_share_the_activation_lock(self):
        suite = self.tmp / 'bin/enginex-suite'
        suite.parent.mkdir()
        calls = self.tmp / 'activation.calls'
        suite.write_text(f'#!/bin/sh\necho "$1 $2" >> {calls}\n')
        suite.chmod(0o755)
        ba = self.tmp / 'boot-activate.sh'
        # Stop before any migration even when the guard is broken.
        ba.write_text(bdb.BOOT_ACTIVATE.split('@MIGRATE_IF_DEFAULT@', 1)[0] + 'exit 29\n')
        for variable, dest in [('ENGINEX_CUSTOM', '/data/enginex'),
                               ((legacy.CUSTOM_ENV), (legacy.DATA_DIR))]:
            with self.subTest(variable=variable):
                calls.unlink(missing_ok=True)
                res = subprocess.run(['sh', str(ba)], env={**self.env, variable: dest},
                                     capture_output=True, text=True)
                self.assertEqual(res.returncode, 0, res.stderr)
                self.assertEqual(calls.read_text().strip(), 'leave activate')

    def test_234_a_failed_recovery_stops_the_boot_run_before_activation(self):
        """#234 review round 3: when the upgrade guard reports a metadata error, the boot run stops
        there and says why: no migration, no Engine drop-in, no unit started. The deck keeps the
        generation it has and the journal stays for the next boot."""
        src = self.extract(self.build())
        dest = self.tmp / 'recover-fails' / 'enginex'
        (dest / 'bundle/bin').mkdir(parents=True)
        suite = dest / 'bundle/bin/enginex-suite'
        suite.write_text('#!/bin/sh\necho "leave: recover: input/output error" >&2\nexit 17\n')
        suite.chmod(0o755)
        run_dir = self.tmp / 'run-recover-fails'
        ba = dest / 'bundle/boot-activate.sh'
        ba.write_text((src / 'boot-activate.sh').read_text().replace('/run/', str(run_dir) + '/'))
        env = dict(self.env, ENGINEX_CUSTOM=str(dest), ENGINEX_LEAVE_ROOT=str(self.tmp / 'recover-fails'),
                   ENGINEX_PID1_COMM=str(self.pid1_systemd()), ENGINEX_CONFIG_DIR=str(self.tmp / 'recover-fails/.config'),
                   ENGINEX_TIMESTAMP_FILE=str(self.tmp / 'no-ts'), ENGINEX_PRODUCT_CODE_FILE=str(self.tmp / 'no-product-code'))
        res = subprocess.run(['sh', str(ba)], env=env, capture_output=True, text=True)
        self.assertNotEqual(res.returncode, 0)
        self.assertIn('input/output error', res.stderr)
        self.assertFalse((run_dir / 'systemd/system/engine.service.d/99-enginex.conf').exists())
        self.assertFalse(run_dir.exists() and any(run_dir.rglob('*.service')))
        self.assertEqual(self.host_commands.read_text(), '')

    def test_234_no_downgrade_script_is_written(self):
        src = self.extract(self.build())
        self.assertNotIn('/run/enginex/leave.sh.new', (src / 'boot-activate.sh').read_text())

    def test_244_data_grows_to_its_partition_at_boot_and_before_a_deck_install(self):
        """#244: EngineX-Installer's mode C writes a 64 MiB /data to PRIME 4 G2 / SYSTEM ONE and the
        stock boot never grows it, so the deck refused every update for lack of space. The boot run
        hands the growing to the suite's data-grow applet in its own unit, in the background, at the
        lowest priorities; install.sh on a deck grows /data before it stages the second copy."""
        src = self.extract(self.build())
        root = self.tmp / 'grow'
        dest = root / 'enginex'
        res = subprocess.run(['sh', str(src / 'install.sh')], env={**self.env, 'ENGINEX_CUSTOM': str(dest),
                             'ENGINEX_ALSA_OVERLAY': str(root / 'alsa')}, capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr)
        run_dir = self.tmp / 'run-grow'
        (run_dir / 'systemd/system').mkdir(parents=True)
        ba = self.tmp / 'boot-activate-grow.sh'
        ba.write_text((src / 'boot-activate.sh').read_text().replace('/run/', str(run_dir) + '/')
                      .replace('/usr/Engine/Scripts/engine', str(self.tmp / 'no-engine-script')))
        env = dict(self.env, ENGINEX_CUSTOM=str(dest), ENGINEX_TIMESTAMP_FILE=str(self.tmp / 'no-ts'),
                   ENGINEX_CONFIG_DIR=str(root / '.config'), ENGINEX_PID1_COMM=str(self.pid1_systemd()),
                   ENGINEX_STREAMING_ACCOUNTS=str(self.tmp / 'StreamingAccounts.json'))
        res = subprocess.run(['sh', str(ba)], env=env, capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr)
        cmds = self.host_commands.read_text().splitlines()
        self.host_commands.write_text('')
        unit = (run_dir / 'systemd/system/enginex-data-grow.service').read_text()
        for line in ('Type=oneshot', f'ExecStart={dest}/bundle/bin/enginex-suite data-grow /data', 'Nice=19',
                     'IOSchedulingClass=best-effort', 'IOSchedulingPriority=7'):
            self.assertIn(line + '\n', unit)
        # Started once the units are loaded, without waiting; nothing waits for it, Engine included.
        start = [i for i, c in enumerate(cmds) if c.endswith('systemctl start --no-block enginex-data-grow.service')]
        reload = [i for i, c in enumerate(cmds) if c.endswith('systemctl daemon-reload')]
        self.assertEqual(len(start), 1, cmds)
        self.assertTrue(reload and reload[0] < start[0], cmds)
        self.assertNotIn('[Install]', unit)
        drop = (run_dir / 'systemd/system/engine.service.d/99-enginex.conf').read_text()
        self.assertNotIn('data-grow', drop)
        # install.sh: only a deck's own /data/enginex grows /data, before the copy is staged.
        inst = (src / 'install.sh').read_text()
        line = '[ "$dest" != /data/enginex ] || "$src/bin/enginex-suite" data-grow /data || :'
        self.assertIn(line, inst)
        self.assertLess(inst.index('bundle is for $(cat model)'), inst.index(line))
        self.assertLess(inst.index(line), inst.index('stage=$(mktemp -d "$dest/.bundle.XXXXXX")'))
        # On a deck (an inmusic board and its CPU) installing anywhere but /data/enginex, the suite is
        # never run: in the unpacked bundle, a stand-in suite whose 19th byte is the ARM ELF machine
        # (all install.sh reads of it) records any call.
        calls = self.tmp / 'suite.calls'
        compat = self.tmp / 'compatible'
        compat.write_bytes(b'inmusic,jp21\0rockchip,rk3288\0')
        engine = self.tmp / 'Engine'
        engine.write_bytes(fake_elf(bdb.EM_ARM, b'engine'))
        src2 = self.extract(self.build(out='grow-deck', prefix='SCLIVE4'))
        stand_in = src2 / 'bin/enginex-suite'
        stand_in.write_text('#!/bin/sh\n#abcdefg(\nprintf "%s\\n" "$*" >> ' + str(calls) + '\n')
        stand_in.chmod(0o755)
        digest = hashlib.sha256(stand_in.read_bytes()).hexdigest()
        sums = [digest + '  bin/enginex-suite' if l.endswith('  bin/enginex-suite') else l
                for l in (src2 / 'SHA256SUMS').read_text().splitlines()]
        self.assertIn(digest + '  bin/enginex-suite', sums)
        (src2 / 'SHA256SUMS').write_text('\n'.join(sums) + '\n')
        res = subprocess.run(['sh', str(src2 / 'install.sh')], env={
            **self.env, 'ENGINEX_COMPATIBLE': str(compat), 'ENGINEX_SYSTEM_ELF': str(engine),
            'ENGINEX_CUSTOM': str(root / 'deck'), 'ENGINEX_ALSA_OVERLAY': str(root / 'deck-alsa')},
            capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertTrue((root / 'deck/bundle/bin/enginex-suite').is_file())
        self.assertFalse(calls.exists(), calls.read_text() if calls.exists() else '')

    def test_244_data_grows_when_activation_is_skipped(self):
        """#244: the installer allows official 5.4.0 or newer before mode C, but activation runs only on
        the 5.4.0 BuildIDs. On any other stock Engine the boot run left the gate before data-grow, so
        stock kept mode C's 64 MiB /data: its Folder view listed folders but no tracks (fsm.db sits in
        /data's Engine Library), updates and Stems failed. The skipped boot still grows /data."""
        src = self.extract(self.build())
        root = self.tmp / 'grow-skip'
        dest = root / 'enginex'
        res = subprocess.run(['sh', str(src / 'install.sh')], env={**self.env, 'ENGINEX_CUSTOM': str(dest),
                             'ENGINEX_ALSA_OVERLAY': str(root / 'alsa')}, capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr)
        self.host_commands.write_text('')
        run_dir = self.tmp / 'run-grow-skip'
        (run_dir / 'systemd/system').mkdir(parents=True)
        ba = self.tmp / 'boot-activate-grow-skip.sh'
        ba.write_text((src / 'boot-activate.sh').read_text().replace('/run/', str(run_dir) + '/')
                      .replace('/usr/Engine/Scripts/engine', str(self.tmp / 'no-engine-script')))
        newer = self.tmp / 'Engine-newer'  # an official Engine that is not 5.4.0, e.g. a later release
        newer.write_bytes(fake_engine_build_id('55005500550055005500550055005500550055ab'))
        env = dict(self.env, ENGINEX_CUSTOM=str(dest), ENGINEX_TIMESTAMP_FILE=str(self.tmp / 'no-ts'),
                   ENGINEX_CONFIG_DIR=str(root / '.config'), ENGINEX_PID1_COMM=str(self.pid1_systemd()),
                   ENGINEX_STREAMING_ACCOUNTS=str(self.tmp / 'StreamingAccounts.json'), ENGINEX_ENGINE_BIN=str(newer))
        res = subprocess.run(['sh', str(ba)], env=env, capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertIn('is not 5.4.0; skipping EngineX OS activation', res.stderr)
        self.assertFalse((run_dir / 'systemd/system/engine.service.d').exists())  # still no activation
        unit = (run_dir / 'systemd/system/enginex-data-grow.service').read_text()
        self.assertIn(f'ExecStart={dest}/bundle/bin/enginex-suite data-grow /data\n', unit)
        cmds = self.host_commands.read_text().splitlines()
        start = [i for i, c in enumerate(cmds) if c.endswith('systemctl start --no-block enginex-data-grow.service')]
        reload = [i for i, c in enumerate(cmds) if c.endswith('systemctl daemon-reload')]
        self.assertEqual(len(start), 1, cmds)
        self.assertTrue(reload and reload[0] < start[0], cmds)
        self.assertFalse([c for c in cmds if 'restart' in c or 'engine.service' in c], cmds)
        # Without systemd as PID 1 (a chroot) nothing is started.
        self.host_commands.write_text('')
        pid1 = self.tmp / 'pid1-other'
        pid1.write_text('sh\n')
        res = subprocess.run(['sh', str(ba)], env=dict(env, ENGINEX_PID1_COMM=str(pid1)), capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertEqual(self.host_commands.read_text(), '')

    def test_gen2_automatic_base_upgrade_stage_before_swap_and_apply_after_commit(self):
        """Existing Gen-2 5.3.0.x OTA upgrades stage & verify official 5.4.0 BEFORE swapping /data/enginex,
        so a staging failure keeps the prior install intact, and apply via stock az01-update (no LD_PRELOAD)
        after committing the new bundle."""
        root = self.tmp / 'base-upg'
        dest = root / 'deck'
        alsa = root / 'alsa'
        compat = self.tmp / 'compat-sclive4'
        compat.write_bytes(b'inmusic,jp21\0')
        engine = self.tmp / 'Engine-arm'
        engine.write_bytes(b'\x7fELF' + b'\0' * 14 + bytes([40]) + b'\0' * 64)

        # Seed a prior 5.3.0.5 installation.
        (dest / 'bundle').mkdir(parents=True)
        (dest / 'version.txt').write_text('5.3.0.5\n')

        calls = root / 'calls.log'
        az_log = root / 'az.log'
        az_fake = root / 'fake-az01-update'
        az_fake.write_text(
            '#!/bin/sh\n'
            'printf "LD=%s ARGS=%s\\n" "${LD_PRELOAD:-}" "$*" >> ' + str(az_log) + '\n'
            '[ -f "$2" ] || exit 9\n'
        )
        az_fake.chmod(0o755)
        staged_img = root / 'az01-update.img'

        def make_src(name, stage_ok):
            src = self.extract(self.build(out=name, prefix='SCLIVE4'))
            st = src / 'bin/enginex-suite'
            st.write_text(
                '#!/bin/sh\n'
                '#abcdefg(\n'  # byte 18 = 40 (EM_ARM)
                'printf "%s\\n" "$*" >> ' + str(calls) + '\n'
                'if [ "$1" = base-upgrade ] && [ "$2" = --check ]; then exit 0; fi\n'
                'if [ "$1" = base-upgrade ] && [ "$2" = --stage ]; then\n'
                + ('  printf "OFFICIAL540" > "$3"; exit 0\n' if stage_ok else '  echo "offline" >&2; exit 1\n')
                + 'fi\n'
                'exit 0\n'
            )
            st.chmod(0o755)
            d = hashlib.sha256(st.read_bytes()).hexdigest()
            sums = [d + '  bin/enginex-suite' if l.endswith('  bin/enginex-suite') else l
                    for l in (src / 'SHA256SUMS').read_text().splitlines()]
            (src / 'SHA256SUMS').write_text('\n'.join(sums) + '\n')
            return src

        # 1. Stage failure aborts BEFORE modifying /data/enginex (5.3.0.5 preserved).
        src_fail = make_src('bu-fail', stage_ok=False)
        env = {
            **self.env, 'ENGINEX_COMPATIBLE': str(compat), 'ENGINEX_SYSTEM_ELF': str(engine),
            'ENGINEX_CUSTOM': str(dest), 'ENGINEX_ALSA_OVERLAY': str(alsa),
            'ENGINEX_BASE_UPGRADE_TEST': '1', 'ENGINEX_BASE_UPGRADE_IMG': str(staged_img),
            'ENGINEX_AZ01_UPDATE': str(az_fake), 'LD_PRELOAD': '/fake/hook.so',
        }
        r1 = subprocess.run(['sh', str(src_fail / 'install.sh')], env=env, capture_output=True, text=True)
        self.assertNotEqual(r1.returncode, 0)
        self.assertEqual((dest / 'version.txt').read_text().strip(), '5.3.0.5')
        self.assertFalse(az_log.exists())

        # 2. Stage success commits new bundle and runs az01-update --file with LD_PRELOAD unset.
        src_ok = make_src('bu-ok', stage_ok=True)
        r2 = subprocess.run(['sh', str(src_ok / 'install.sh')], env=env, capture_output=True, text=True)
        self.assertEqual(r2.returncode, 0, r2.stderr)
        self.assertEqual((dest / 'version.txt').read_text().strip(), '5.3.0.1.1')
        self.assertTrue(az_log.exists())
        self.assertEqual(az_log.read_text().strip(), f'LD= ARGS=--file {staged_img}')

    def pid1_systemd(self):
        comm = self.tmp / 'pid1-comm'
        comm.write_text('systemd\n')
        return comm

    def test_boot_sticks_are_converted_between_stock_and_hooked_engine(self):
        """BH-F52-6: boot-activate converted a rekordbox stick present at boot while the stock Engine
        ran (and could have the stick open, or the DJ load from it), then restarted Engine under the
        DJ. The conversion now runs once per boot from the hooked Engine's ExecStartPre."""
        src = self.extract(self.build())
        root = self.tmp / 'gen2-convert'
        dest = root / 'enginex'
        (dest / 'bundle/bin').mkdir(parents=True)
        (dest / 'state').mkdir()
        calls = self.tmp / 'rb-bridge.calls'
        bridge = dest / 'bundle/bin/rb-bridge'
        bridge.write_text(f'#!/bin/sh\necho "$*" >> {calls}\n')
        bridge.chmod(0o755)
        gcalls = self.tmp / 'guardian.calls'
        guardian = dest / 'bundle/bin/engine-guardian'
        guardian.write_text(f'#!/bin/sh\necho "$*" >> {gcalls}\n')
        guardian.chmod(0o755)
        media = self.tmp / 'media'
        (media / 'STICK/PIONEER').mkdir(parents=True)
        (media / 'ENGINE_STICK/Engine Library/Database2').mkdir(parents=True)
        (media / 'ENGINE_STICK/Engine Library/Database2/m.db').write_bytes(b'')
        (media / 'PLAIN').mkdir()
        run_dir = self.tmp / 'run-convert'
        ba = self.tmp / 'boot-activate-convert.sh'
        ba.write_text((src / 'boot-activate.sh').read_text().replace('/run/', str(run_dir) + '/'))
        env = dict(self.env, ENGINEX_CUSTOM=str(dest), ENGINEX_MEDIA_ROOT=str(media),
                   ENGINEX_CONVERT_MARK=str(run_dir / 'boot-converted'),
                   ENGINEX_PID1_COMM=str(self.pid1_systemd()),
                   ENGINEX_ROOT_SSH_DIR=str(root / 'root-ssh'),
                   ENGINEX_STREAMING_ACCOUNTS=str(root / 'StreamingAccounts.json'),
                   ENGINEX_CONFIG_DIR=str(root / '.config'),
                   ENGINEX_TIMESYNC_LIB_DIR=str(root / 'timesync'),
                   ENGINEX_PRODUCT_CODE_FILE=str(self.tmp / 'no-product-code'),
                   ENGINEX_TZ_NEWER_MARKER=str(run_dir / 'tz-newer'))
        res = subprocess.run(['sh', str(ba)], env=env, capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertIn('restart --no-block engine.service', self.host_commands.read_text())
        self.assertFalse(calls.exists(), 'converted while the stock Engine was still running')
        self.assertFalse(gcalls.exists(), 'fixed MP3 grids while the stock Engine was still running')
        self.host_commands.write_text('')
        dropin = (run_dir / 'systemd/system/engine.service.d/99-enginex.conf').read_text().splitlines()
        pre = dropin.index(next(l for l in dropin if l.endswith('engine-ui-guard pre')))
        self.assertTrue(dropin[pre + 1].startswith('ExecStartPre=-') and dropin[pre + 1].endswith('boot-activate.sh --convert-mounted'),
                        dropin)
        for _ in range(2):  # the hooked Engine's first start converts; a later restart does not repeat it
            res = subprocess.run(['sh', str(ba), '--convert-mounted'], env=env, capture_output=True, text=True)
            self.assertEqual(res.returncode, 0, res.stderr)
        self.assertEqual(calls.read_text().splitlines(), [f'--mount-path {media}/STICK'])
        self.assertEqual(gcalls.read_text().splitlines(),
                         [f'--heal-mount {media}/ENGINE_STICK --fix-mp3-grids --timeout 5s'])

    def test_mount_hook_off_in_hook_disable_conf(self):
        """hook-disable.conf naming mount-hook: no edisksd preload (a drop-in from an earlier run is
        removed), and sticks present at boot are not converted; other names leave it on."""
        src = self.extract(self.build())
        root = self.tmp / 'gen2-mount-hook'
        dest = root / 'enginex'
        (dest / 'bundle/bin').mkdir(parents=True)
        (dest / 'bundle/lib').mkdir()
        (dest / 'state').mkdir()
        (dest / 'bundle/lib/libedisksd-hook.so').write_bytes(fake_elf(bdb.EM_ARM, b'edisksd'))
        calls = self.tmp / 'rb-bridge-off.calls'
        bridge = dest / 'bundle/bin/rb-bridge'
        bridge.write_text(f'#!/bin/sh\necho "$*" >> {calls}\n')
        bridge.chmod(0o755)
        media = self.tmp / 'media-off'
        (media / 'STICK/PIONEER').mkdir(parents=True)
        run_dir = self.tmp / 'run-mount-hook'
        ba = self.tmp / 'boot-activate-mount-hook.sh'
        ba.write_text((src / 'boot-activate.sh').read_text().replace('/run/', str(run_dir) + '/'))
        env = dict(self.env, ENGINEX_CUSTOM=str(dest), ENGINEX_MEDIA_ROOT=str(media),
                   ENGINEX_CONVERT_MARK=str(run_dir / 'boot-converted'),
                   ENGINEX_PID1_COMM=str(self.pid1_systemd()),
                   ENGINEX_ROOT_SSH_DIR=str(root / 'root-ssh'),
                   ENGINEX_STREAMING_ACCOUNTS=str(root / 'StreamingAccounts.json'),
                   ENGINEX_CONFIG_DIR=str(root / '.config'),
                   ENGINEX_TIMESYNC_LIB_DIR=str(root / 'timesync'),
                   ENGINEX_PRODUCT_CODE_FILE=str(self.tmp / 'no-product-code'),
                   ENGINEX_TZ_NEWER_MARKER=str(run_dir / 'tz-newer'))
        dropin = run_dir / 'systemd/system/edisksd.service.d/99-enginex.conf'

        (dest / 'hook-disable.conf').write_text('# keep the hook\nstems, zoom30\n')
        res = subprocess.run(['sh', str(ba)], env=env, capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertIn('LD_PRELOAD=', dropin.read_text())
        self.assertIn('restart edisksd.service', self.host_commands.read_text())
        self.host_commands.write_text('')

        (dest / 'hook-disable.conf').write_text('gateway\nmount-hook # no conversion, no heal\n')
        (run_dir / 'boot-converted').unlink(missing_ok=True)
        res = subprocess.run(['sh', str(ba)], env=env, capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertFalse(dropin.exists(), 'mount-hook off must remove the edisksd preload')
        self.assertIn('restart edisksd.service', self.host_commands.read_text())  # back to stock mounting
        self.host_commands.write_text('')
        res = subprocess.run(['sh', str(ba), '--convert-mounted'], env=env, capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertFalse(calls.exists(), 'a stick present at boot was converted with mount-hook off')
        self.host_commands.write_text('')

    def test_service_features_off_in_hook_disable_conf(self):
        """With 3-in-1 consolidation, boot-activate.sh runs only enginex-stream-sync.service
        and engine-guardian.service, removes/stops legacy enginex-rb-bridge/enginex-deemixd
        units across upgrades, and leaves CLI wrappers in bin/."""
        src = self.extract(self.build())
        root = self.tmp / 'gen2-services'
        dest = root / 'enginex'
        (dest / 'bundle/bin').mkdir(parents=True)
        (dest / 'bundle/lib').mkdir()
        (dest / 'state').mkdir()
        for applet in ('rb-bridge', 'enginex-deemixd', 'stream-sync'):
            exe = dest / 'bundle/bin' / applet
            exe.write_text('#!/bin/sh\nexit 0\n')
            exe.chmod(0o755)
        run_dir = self.tmp / 'run-services'
        ba = self.tmp / 'boot-activate-services.sh'
        ba.write_text((src / 'boot-activate.sh').read_text().replace('/run/', str(run_dir) + '/'))
        env = dict(self.env, ENGINEX_CUSTOM=str(dest), ENGINEX_MEDIA_ROOT=str(self.tmp / 'media-services'),
                   ENGINEX_CONVERT_MARK=str(run_dir / 'boot-converted'),
                   ENGINEX_PID1_COMM=str(self.pid1_systemd()),
                   ENGINEX_ROOT_SSH_DIR=str(root / 'root-ssh'),
                   ENGINEX_STREAMING_ACCOUNTS=str(root / 'StreamingAccounts.json'),
                   ENGINEX_CONFIG_DIR=str(root / '.config'),
                   ENGINEX_TIMESYNC_LIB_DIR=str(root / 'timesync'),
                   ENGINEX_PRODUCT_CODE_FILE=str(self.tmp / 'no-product-code'),
                   ENGINEX_TZ_NEWER_MARKER=str(run_dir / 'tz-newer'))
        units = run_dir / 'systemd/system'
        bridge, deemix = units / 'enginex-rb-bridge.service', units / 'enginex-deemixd.service'

        def boot(conf):
            (dest / 'hook-disable.conf').write_text(conf)
            self.host_commands.write_text('')
            res = subprocess.run(['sh', str(ba)], env=env, capture_output=True, text=True)
            self.assertEqual(res.returncode, 0, res.stderr)
            restart = [l for l in self.host_commands.read_text().splitlines() if 'restart --no-block enginex-stream-sync' in l]
            self.assertEqual(len(restart), 1, self.host_commands.read_text())
            return restart[0]

        units.mkdir(parents=True, exist_ok=True)
        bridge.write_text('[Unit]\n')
        deemix.write_text('[Unit]\n')
        for conf in ('# all on\n', 'rb-bridge # no Pro DJ Link\n', 'deemixd\n', 'gateway\n'):
            line = boot(conf)
            self.assertFalse(bridge.exists(), f'legacy bridge unit kept under {conf!r}')
            self.assertFalse(deemix.exists(), f'legacy deemixd unit kept under {conf!r}')
            self.assertEqual(' '.join([os.path.basename(line.split()[0]), *line.split()[1:]]),
                             'systemctl restart --no-block enginex-stream-sync.service engine-guardian.service')
            log = self.host_commands.read_text()
            self.assertIn('stop enginex-rb-bridge.service enginex-deemixd.service', log)
            self.assertNotIn('stop --no-block enginex-rb-bridge.service enginex-deemixd.service', log)
            self.assertLess(
                log.index('stop enginex-rb-bridge.service enginex-deemixd.service'),
                log.index('restart --no-block enginex-stream-sync.service engine-guardian.service'),
                log,
            )
            wants = (units / 'engine.service.d/99-enginex.conf').read_text()
            self.assertIn('Wants=enginex-stream-sync.service engine-guardian.service', wants)
        self.assertTrue((dest / 'bundle/bin/rb-bridge').exists() and (dest / 'bundle/bin/enginex-deemixd').exists())
        self.host_commands.write_text('')

    def test_boot_activate_follows_console_ssh_settings(self):
        """BH-GC2-9 / BH-GF4-15: boot-activate.sh started sshd whenever a key was stored, even
        after the console turned SSH off, never without a key (a root password set in the
        console did not survive a reboot), and always on port 22 (the console's port drop-in
        lives in /run)."""
        src = self.extract(self.build())
        root = self.tmp / 'gen2-ssh'
        dest = root / 'enginex'
        (dest / 'state').mkdir(parents=True)
        run_dir = self.tmp / 'run-ssh'
        ba = self.tmp / 'boot-activate-ssh.sh'
        ba.write_text((src / 'boot-activate.sh').read_text().replace('/run/', str(run_dir) + '/')
                      .replace('/etc/shadow', str(root / 'shadow')))
        (root / 'shadow').write_text('root:!:20000:0:99999:7:::\n')
        sshd = self.tmp / 'fake-sshd'
        sshd.write_text('#!/bin/sh\nexit 0\n')
        sshd.chmod(0o755)
        env = dict(self.env, ENGINEX_CUSTOM=str(dest), ENGINEX_SSHD=str(sshd),
                   ENGINEX_PID1_COMM=str(self.pid1_systemd()),
                   ENGINEX_ROOT_SSH_DIR=str(root / 'root-ssh'),
                   ENGINEX_STREAMING_ACCOUNTS=str(root / 'StreamingAccounts.json'),
                   ENGINEX_CONFIG_DIR=str(root / '.config'),
                   ENGINEX_TIMESYNC_LIB_DIR=str(root / 'timesync'),
                   ENGINEX_PRODUCT_CODE_FILE=str(self.tmp / 'no-product-code'),
                   ENGINEX_TZ_NEWER_MARKER=str(run_dir / 'tz-newer'))
        dropin = run_dir / 'systemd/system/sshd.service.d/51-port.conf'
        cfg = dest / 'state/ssh-config.json'
        key = dest / 'authorized_keys'

        def boot(key_text, config):
            if key_text:
                key.write_text(key_text)
            elif key.exists():
                key.unlink()
            if config is None:
                cfg.unlink(missing_ok=True)
            else:
                cfg.write_text(json.dumps(config, indent=2))
            if dropin.exists():
                dropin.unlink()
            self.host_commands.write_text('')
            res = subprocess.run(['sh', str(ba)], env=env, capture_output=True)
            self.assertEqual(res.returncode, 0, res.stderr)
            started = 'start --no-block sshd.service' in self.host_commands.read_text()
            self.host_commands.write_text('')
            return started

        k = 'ssh-ed25519 AAAA test\n'
        self.assertTrue(boot(k, None))  # #116: a key alone, no console settings: as before
        self.assertFalse(dropin.exists())
        self.assertFalse(boot(None, None))  # #46: no key, no SSH
        self.assertFalse(boot(k, {'enabled': False, 'port': 22}))  # turned off in the console
        self.assertTrue(boot(k, {'enabled': True, 'port': 2222}))
        self.assertIn('-p 2222', dropin.read_text())
        # A legacy flag alone cannot enable stock root password authentication (#299).
        self.assertFalse(boot(None, {'enabled': True, 'port': 22, 'hasPassword': True}))
        (dest / 'ssh-shadow').write_text('root:$6$fixture:20000:0:99999:7:::\n')
        self.assertTrue(boot(None, {'enabled': True, 'port': 22, 'hasPassword': True}))
        self.assertIn('PasswordAuthentication=yes', dropin.read_text())
        self.assertIn('PermitRootLogin=yes', dropin.read_text())
        self.assertTrue(boot(None, {'enabled': True, 'port': 2222, 'hasPassword': True}))
        self.assertIn('-p 2222', dropin.read_text())
        self.assertFalse(boot(k, {'enabled': False, 'port': 2222, 'hasPassword': True}))
        self.assertFalse(boot(None, {'enabled': True, 'port': 2222, 'hasPassword': False}))
        self.assertFalse(dropin.exists())
        self.assertEqual((root / 'root-ssh/authorized_keys').read_text(), k)

    @unittest.skipUnless(all(p.is_file() for p in STOCK_GEN2), 'needs the second-generation stock rootfs of the build-host lab')
    def test_boot_activate_guards_the_stock_update_file_step(self):
        # The stock scripts themselves: a base whose line no longer matches fails here instead of
        # silently keeping the stock step (an image on an HFS+ stick would then not install again).
        src = self.extract(self.build())
        dest = self.tmp / 'gen2-update-file' / 'enginex'
        (dest / 'bundle/bin').mkdir(parents=True)
        shutil.copy2(src / 'bin/engine-ui-guard', dest / 'bundle/bin/engine-ui-guard')
        run_dir = self.tmp / 'run-update-file'
        (run_dir / 'systemd/system').mkdir(parents=True)
        engine_script = self.tmp / 'stock-engine-script'
        ba = self.tmp / 'boot-activate-update-file.sh'
        ba.write_text((src / 'boot-activate.sh').read_text().replace('/run/', str(run_dir) + '/')
                      .replace('/usr/Engine/Scripts/engine', str(engine_script)))
        env = dict(self.env, ENGINEX_CUSTOM=str(dest), ENGINEX_TIMESTAMP_FILE=str(self.tmp / 'no-ts'),
                   ENGINEX_CONFIG_DIR=str(dest.parent / '.config'))
        guarded = (f'\tUPDATE_FILE=$({dest}/bundle/bin/engine-ui-guard update-file >/dev/null 2>&1; '
                   'cat /tmp/update-file-path)\n')
        for stock in STOCK_GEN2:
            with self.subTest(stock=str(stock)):
                text = stock.read_text()
                self.assertEqual(text.count('UPDATE_FILE=$(cat /tmp/update-file-path)'), 1)
                engine_script.write_text(text)
                res = subprocess.run(['sh', str(ba)], env=env, capture_output=True, text=True)
                self.assertEqual(res.returncode, 0, res.stderr)
                self.host_commands.write_text('')  # the recorded bind of the rewritten script
                rewritten = (run_dir / 'enginex-engine-script').read_text()
                self.assertNotIn('UPDATE_FILE=$(cat /tmp/update-file-path)', rewritten)
                self.assertEqual(rewritten.count(guarded), 1)

    def test_boot_activate_wraps_engine_and_updaters_and_marks_gen2_unlocked(self):
        r = self.build()
        src = self.extract(r)
        ba_text = (src / 'boot-activate.sh').read_text()

        root = self.tmp / 'gen2-preload'
        dest = root / 'enginex'
        (dest / 'bundle/bin').mkdir(parents=True)
        shutil.copy2(src / 'bin/engine-ui-guard', dest / 'bundle/bin/engine-ui-guard')
        run_dir = self.tmp / 'run-preload'
        (run_dir / 'systemd/system').mkdir(parents=True)
        engine_script = self.tmp / 'vendor-engine-script'
        stock_script = (
            '#!/bin/sh\n'
            '/usr/bin/az01-ethernet-speed 100\n'
            'while [ 1 ]\n'
            'do\n'
            '\t/usr/Engine/Engine -d0 -loggerOptions "Type, Message, Thread, Category, SplitLongLines"\n'
            '\t\t\tUPDATE_FILE=$(cat /tmp/update-file-path)\n'
            '\t\t/usr/sbin/az01-update --file "$UPDATE_FILE"\n'
            '\t\t/usr/bin/planck-remote-screen --update "$UPDATE_FILE"\n'
            '\t\taz01-update --erase-data\n'
            'done\n'
        )
        engine_script.write_text(stock_script)
        engine_script.chmod(0o755)

        ba_reloc = self.tmp / 'boot-activate-preload.sh'
        ba_reloc.write_text(
            ba_text.replace('/run/', str(run_dir) + '/')
                   .replace('/usr/Engine/Scripts/engine', str(engine_script))
        )
        ba_reloc.chmod(0o755)
        env = dict(self.env,
                   ENGINEX_CUSTOM=str(dest),
                   ENGINEX_TIMESTAMP_FILE=str(self.tmp / 'no-ts'),
                   ENGINEX_CONFIG_DIR=str(root / '.config'))

        # 1. Explicit gen2-locked must prevent boot-activate.sh from creating gen2-unlocked.
        (dest / 'gen2-locked').write_text('1\n')
        res = subprocess.run(['sh', str(ba_reloc)], env=env, capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertFalse((dest / 'gen2-unlocked').exists())
        self.host_commands.write_text('')

        stage = run_dir / 'enginex-engine-script'
        rewritten = stage.read_text()
        lib_hook = f'{dest}/bundle/lib/libengine-ui-hook.so'
        self.assertIn(f'\t{dest}/bundle/bin/engine-ui-guard launch /usr/Engine/Engine -d0', rewritten)
        self.assertIn(f'\t\t\tUPDATE_FILE=$({dest}/bundle/bin/engine-ui-guard update-file >/dev/null 2>&1; '
                      'cat /tmp/update-file-path)\n', rewritten)
        self.assertIn(f'\t\tenv LD_PRELOAD="{lib_hook}" /usr/sbin/az01-update --file "$UPDATE_FILE"\n', rewritten)
        self.assertIn(f'\t\tenv LD_PRELOAD="{lib_hook}" /usr/bin/planck-remote-screen --update "$UPDATE_FILE"\n', rewritten)
        self.assertIn(f'\t\tenv LD_PRELOAD="{lib_hook}" /usr/sbin/az01-update --erase-data\n', rewritten)
        # BH-GC2-6: Gigabit stays Gigabit, as on first-generation images.
        self.assertIn('\n/usr/bin/az01-ethernet-speed 1000\n', rewritten)
        self.assertNotIn('az01-ethernet-speed 100\n', rewritten)

        # 2. Removing gen2-locked lets boot-activate.sh mark gen2-unlocked; re-running on bound script is idempotent.
        (dest / 'gen2-locked').unlink()
        engine_script.write_text(rewritten)
        res = subprocess.run(['sh', str(ba_reloc)], env=env, capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertEqual((dest / 'gen2-unlocked').read_text(), '1\n')
        self.assertEqual(engine_script.read_text(), rewritten)
        self.assertNotIn('mount --bind', self.host_commands.read_text())
        self.host_commands.write_text('')

        # 3. Live upgrade from an earlier 5.3.0.4 script (Engine wrapped, updaters still unwrapped) wraps updaters cleanly.
        legacy_5304 = stock_script.replace(
            '/usr/Engine/Engine ',
            f'{dest}/bundle/bin/engine-ui-guard launch /usr/Engine/Engine ',
        )
        engine_script.write_text(legacy_5304)
        res = subprocess.run(['sh', str(ba_reloc)], env=env, capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertEqual(stage.read_text(), rewritten)
        self.host_commands.write_text('')

        # 4. Leading 'exec ' before updaters is preserved; missing /usr/sbin/az01-update emits a diagnostic warning.
        exec_script = (
            '#!/bin/sh\n'
            '\t/usr/Engine/Engine -d0\n'
            '\t\texec /usr/sbin/az01-update --file "$UPDATE_FILE"\n'
            '\t\texec /usr/bin/planck-remote-screen --update "$UPDATE_FILE"\n'
        )
        engine_script.write_text(exec_script)
        res = subprocess.run(['sh', str(ba_reloc)], env=env, capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertIn(f'\t\texec env LD_PRELOAD="{lib_hook}" /usr/sbin/az01-update --file "$UPDATE_FILE"\n', stage.read_text())
        self.assertIn(f'\t\texec env LD_PRELOAD="{lib_hook}" /usr/bin/planck-remote-screen --update "$UPDATE_FILE"\n', stage.read_text())
        self.host_commands.write_text('')

        logger_shim = self.tmp / 'logger-bin'
        logger_shim.mkdir()
        (logger_shim / 'logger').write_text('#!/bin/sh\nexit 0\n')
        (logger_shim / 'logger').chmod(0o755)
        engine_script.write_text('#!/bin/sh\n\t/usr/Engine/Engine -d0\n')
        res = subprocess.run(['sh', str(ba_reloc)],
                             env={**env, 'PATH': f"{logger_shim}:{env['PATH']}"},
                             capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertIn('/usr/sbin/az01-update preload hook missing', res.stderr)
        self.host_commands.write_text('')

    def test_release_scripts_emit_20_artifacts_and_sha256sums(self):
        rel_sh = (HERE / 'build-release.sh').read_text()
        self.assertNotIn('-Data-Bundle.tar.gz"', rel_sh)
        # RELEASE-TAG.txt (#239) is listed too: it is how the signed list names its release tag.
        self.assertIn('sha256sum *-Update.img RELEASE-TAG.txt > SHA256SUMS.txt', rel_sh)

        out_dir = self.tmp / 'release-out'
        out_dir.mkdir()
        gen1 = (
            ('SC5000', 'Denon-SC5000-Prime-JP07'),
            ('SC5000M', 'Denon-SC5000M-Prime-JP08'),
            ('PRIMEGO', 'Denon-PRIME-GO-JP11'),
            ('SC6000', 'Denon-SC6000-Prime-JP13'),
            ('SC6000M', 'Denon-SC6000M-Prime-JP14'),
            ('PRIME4', 'Denon-PRIME-4-JC11'),
            ('PRIME2', 'Denon-PRIME-2-JC16'),
            ('MIXSTREAMPRO', 'Numark-Mixstream-Pro-NH08'),
        )
        for pfx, model in gen1:
            (out_dir / f'{pfx}-5.4.0.1-EngineX-OS-{model}-Update.img').write_bytes(f'gen1-{pfx}'.encode())
        for pfx, model in bdb.MODEL_NAMES.items():
            (out_dir / f'{pfx}-5.4.0.1-EngineX-OS-{model}-Update.img').write_bytes(f'gen2-img-{pfx}'.encode())
        (out_dir / 'RELEASE-TAG.txt').write_text('v5.4.0.1\n')

        fake_bin = self.tmp / 'fake-go-bin'
        fake_bin.mkdir()
        fake_go = fake_bin / 'go'
        fake_go.write_text(
            '#!/bin/sh\nprintf "%s\\n" "$*" >> "$GO_ARGS_LOG"\nout=""\nwhile [ $# -gt 0 ]; do\n'
            '  if [ "$1" = "-o" ]; then out="$2"; shift 2; else shift; fi\n'
            'done\nprintf "#!/bin/sh\\nexit 0\\n" > "$out"\nchmod 755 "$out"\n'
        )
        fake_go.chmod(0o755)
        go_log = self.tmp / 'go-args'
        env = {**self.env, 'PATH': f"{fake_bin}:{self.env['PATH']}", 'GO_ARGS_LOG': str(go_log)}
        res = subprocess.run(['sh', str(HERE / 'build-installer.sh'), '5.4.0.1', str(out_dir)],
                             env=env, capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertEqual(go_log.read_text().count('-X main.installerVersion=5.4.0.1'), 4)
        self.assertEqual(len(list(out_dir.glob('*-Update.img'))), 16)
        self.assertEqual(len(list(out_dir.glob('*-Data-Bundle.tar.gz'))), 0)
        self.assertEqual(len(list(out_dir.glob('EngineX-Installer-5.4.0.1-*'))), 4)
        lines = (out_dir / 'SHA256SUMS.txt').read_text().splitlines()
        self.assertEqual(len(lines), 21, lines)  # the 20 artifacts and RELEASE-TAG.txt
        self.assertIn('RELEASE-TAG.txt', [line.split('  ')[1] for line in lines])
        for line in lines:
            digest, fname = line.split('  ')
            self.assertEqual(hashlib.sha256((out_dir / fname).read_bytes()).hexdigest(), digest, fname)

    def test_boot_activate_skips_stock_530_build_id(self):
        src = self.extract(self.build(prefix='SCLIVE4'))
        boot_sh = (src / 'boot-activate.sh').read_text()
        self.assertIn('cc223c8741b465a49a983619bae9fab0bc132958', boot_sh)
        self.assertIn('1e672e735deaef5f96f66a89bd0c22fc7942f47a', boot_sh)
        self.assertIn('aa7f6cc4b06396d69a498e5e0228649ad58f9729', boot_sh)
        fake_engine = self.tmp / 'Engine-530'
        fake_engine.write_bytes(fake_engine_build_id('be537e908121e76164ddbbf9730d472ba0b8f9d4'))
        skip_run = self.tmp / 'skip-530-run'
        skip_run.mkdir()
        ba = skip_run / 'boot-activate.sh'
        ba.write_text(boot_sh.replace('/run/', str(skip_run) + '/'))
        env = {**self.env, 'ENGINEX_LEAVE_LOCKED': '1', 'ENGINEX_ENGINE_BIN': str(fake_engine),
               'ENGINEX_CUSTOM': str(self.tmp / 'skip-530-dest')}
        res = subprocess.run(['sh', str(ba)], env=env, capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertIn('is not 5.4.0; skipping EngineX OS activation', res.stderr)

    def boot_activate_gate(self, engine, path=None):
        """Runs only the BuildID gate: the script relocated so that passing it writes a marker drop-in dir."""
        if not hasattr(self, 'gate_src'):  # build() refuses a second run in the same test
            self.gate_src = self.extract(self.build(prefix='SCLIVE4'))
        src = self.gate_src
        run_dir = self.tmp / f'gate-run-{len(list(self.tmp.glob("gate-run-*")))}'
        run_dir.mkdir()
        ba = run_dir / 'boot-activate.sh'
        gate_end = 'mkdir -p /run/systemd/system/engine.service.d\n'
        text = (src / 'boot-activate.sh').read_text()
        self.assertEqual(text.count(gate_end), 1)
        # Stop right after the gate: the rest of activation is covered elsewhere and touches /data.
        ba.write_text(text.replace(gate_end, gate_end + 'exit 0\n').replace('/run/', str(run_dir) + '/'))
        env = {**self.env, 'ENGINEX_LEAVE_LOCKED': '1', 'ENGINEX_ENGINE_BIN': str(engine),
               'ENGINEX_CUSTOM': str(self.tmp / 'gate-dest')}
        if path is not None:
            env['PATH'] = path
        res = subprocess.run(['sh', str(ba)], env=env, capture_output=True, text=True)
        return res, (run_dir / 'systemd/system/engine.service.d').exists()

    def test_boot_activate_fails_closed_without_readable_engine(self):
        """P2-2: a missing or unreadable Engine let activation inject 5.4.0 QML unproven."""
        res, activated = self.boot_activate_gate(self.tmp / 'no-such-Engine')
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertFalse(activated)
        self.assertIn('(unknown) is not 5.4.0; skipping', res.stderr)
        if os.geteuid() != 0:  # root reads mode-000 files, so the unreadable case only holds for non-root
            locked = self.tmp / 'Engine-locked'
            locked.write_bytes(self.engine_540.read_bytes())
            locked.chmod(0)
            res, activated = self.boot_activate_gate(locked)
            self.assertFalse(activated)
            self.assertIn('skipping EngineX OS activation', res.stderr)

    def test_boot_activate_reads_build_id_without_od_A(self):
        """P0: BusyBox 1.36.1 od rejects -A, so every Gen-2 deck skipped activation. hexdump must be used,
        and the od fallback must still work where hexdump is missing."""
        for build_id in ('1e672e735deaef5f96f66a89bd0c22fc7942f47a', 'aa7f6cc4b06396d69a498e5e0228649ad58f9729'):
            engine = self.tmp / f'Engine-{build_id[:8]}'
            engine.write_bytes(fake_engine_build_id(build_id, offset=0x2d0))
            for tool in ('hexdump', 'od'):
                bin_dir = self.tmp / f'gate-bin-{build_id[:8]}-{tool}'
                bin_dir.mkdir()
                if tool == 'hexdump':
                    if not shutil.which('hexdump'):
                        continue
                    # BusyBox 1.36.1's od: hexdump must win over it.
                    (bin_dir / 'od').write_text("#!/bin/sh\necho \"od: invalid option -- 'A'\" >&2\nexit 1\n")
                    (bin_dir / 'od').chmod(0o755)
                    path = f"{bin_dir}:{self.env['PATH']}"
                else:
                    # A host without hexdump: every tool on PATH except it, so the od fallback runs.
                    for d in self.env['PATH'].split(':'):
                        for exe in (Path(d).iterdir() if Path(d).is_dir() else ()):
                            if exe.name != 'hexdump' and not os.path.lexists(bin_dir / exe.name):
                                (bin_dir / exe.name).symlink_to(exe)
                    path = str(bin_dir)
                res, activated = self.boot_activate_gate(engine, path=path)
                self.assertNotIn('is not 5.4.0', res.stderr, (build_id, tool))
                self.assertTrue(activated, (build_id, tool, res.stderr))

    def test_installer_launchers_pass_their_arguments_on(self):
        """BH-G2-8: the macOS and Windows launchers started the installer without arguments, so
        `Install-EngineX.command --uninstall` ran an install."""
        out_dir = self.tmp / 'launchers'
        out_dir.mkdir()
        fake_bin = self.tmp / 'launcher-go-bin'
        fake_bin.mkdir()
        (fake_bin / 'go').write_text(
            '#!/bin/sh\nout=""\nwhile [ $# -gt 0 ]; do\n'
            '  if [ "$1" = "-o" ]; then out="$2"; shift 2; else shift; fi\n'
            'done\nprintf \'#!/bin/sh\\nprintf "%%s\\\\n" "$@" > "$ARGS_LOG"\\n\' > "$out"\nchmod 755 "$out"\n')
        (fake_bin / 'go').chmod(0o755)
        env = {**self.env, 'PATH': f"{fake_bin}:{self.env['PATH']}"}
        res = subprocess.run(['sh', str(HERE / 'build-installer.sh'), '5.3.0.4', str(out_dir)],
                             env=env, capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr)
        args = ['--uninstall', '--image', 'my deck.img']
        retained = ('az01_packer.py', 'legacy_names.py', 'host-install-userdata.py', 'host-install-fastboot.sh',
                    'third_party/installer/GO-LICENSE',
                    'third_party/installer/xz/LICENSE', 'third_party/installer/purego/LICENSE')
        for t in ('linux-amd64', 'macos-arm64', 'macos-amd64'):
            with self.subTest(t):
                d = self.tmp / f'unpacked-{t}'
                if t.startswith('linux'):
                    d.mkdir()
                    with tarfile.open(out_dir / f'EngineX-Installer-5.3.0.4-{t}.tar.gz') as tf:
                        tf.extractall(d)
                    launcher = d / 'install-enginex.sh'
                else:
                    with zipfile.ZipFile(out_dir / f'EngineX-Installer-5.3.0.4-{t}.zip') as z:
                        z.extractall(d)
                    for f in ('Install-EngineX.command', 'enginex-installer'):
                        (d / f).chmod(0o755)  # extractall drops the mode bits the zip keeps
                    launcher = d / 'Install-EngineX.command'
                log = self.tmp / f'args-{t}'
                for member in retained:
                    self.assertTrue((d / member).is_file(), member)
                if t == 'linux-amd64':
                    for tool in ('az01_packer.py', 'host-install-userdata.py'):
                        hr = subprocess.run([sys.executable, '-I', str(d / tool), '--help'],
                                            cwd=str(d), capture_output=True, text=True)
                        self.assertEqual(hr.returncode, 0, f'{tool}: {hr.stderr}')
                res = subprocess.run(['sh', str(launcher), *args], env={**env, 'ARGS_LOG': str(log)},
                                     input='\n', capture_output=True, text=True)
                self.assertEqual(res.returncode, 0, res.stderr)
                self.assertEqual(log.read_text().splitlines(), args)
                restore = d / ('Restore-Official-Firmware.sh' if t.startswith('linux') else 'Restore-Official-Firmware.command')
                self.assertTrue(restore.is_file())
                image_args = ['--image', 'official deck.img']
                res = subprocess.run(['sh', str(restore), *image_args], env={**env, 'ARGS_LOG': str(log)},
                                     input='\n', capture_output=True, text=True)
                self.assertEqual(res.returncode, 0, res.stderr)
                self.assertEqual(log.read_text().splitlines(), ['--restore-stock', *image_args])
        with zipfile.ZipFile(out_dir / 'EngineX-Installer-5.3.0.4-windows-amd64.zip') as z:
            bat = z.read('Install-EngineX.bat').decode()
            restore_bat = z.read('Restore-Official-Firmware.bat').decode()
            for member in retained:
                self.assertIn(member, z.namelist())
        self.assertIn('\r\nenginex-installer.exe %*\r\n', bat)
        self.assertIn('\r\nenginex-installer.exe --restore-stock %*\r\n', restore_bat)

    def test_236_gen2_background_slice_affinity_and_uninstall(self):
        src = self.extract(self.build())
        root = self.tmp / 'gen2-iso'
        dest = root / 'enginex'
        res = subprocess.run(['sh', str(src / 'install.sh')],
                             env={**self.env, 'ENGINEX_CUSTOM': str(dest),
                                  'ENGINEX_ALSA_OVERLAY': str(root / 'alsa')},
                             capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr)
        run_dir = self.tmp / 'run-gen2-iso'
        units = run_dir / 'systemd/system'
        ba = self.tmp / 'ba-236.sh'
        ba.write_text((src / 'boot-activate.sh').read_text().replace('/run/', str(run_dir) + '/')
                      .replace('/usr/Engine/Scripts/engine', str(self.tmp / 'no-engine-script')))
        env = dict(self.env, ENGINEX_CUSTOM=str(dest), ENGINEX_TIMESTAMP_FILE=str(self.tmp / 'no-ts'),
                   ENGINEX_CONFIG_DIR=str(root / '.config'), ENGINEX_PID1_COMM=str(self.pid1_systemd()),
                   ENGINEX_STREAMING_ACCOUNTS=str(self.tmp / 'StreamingAccounts.json'),
                   ENGINEX_PRODUCT_CODE_FILE=str(self.tmp / 'no-product-code'))
        res = subprocess.run(['sh', str(ba)], env=env, capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr)
        self.host_commands.write_text('')

        self.assertTrue((src / 'bin/enginex-perf-tune').exists())
        self.assertTrue((src / 'bin/enginex-perf-tune').stat().st_mode & 0o100)

        slice_text = (units / 'enginex-background.slice').read_text()
        for line in ('AllowedCPUs=2', 'CPUWeight=10', 'IOWeight=10', 'MemoryHigh=160M', 'MemoryMax=240M'):
            self.assertIn(line, slice_text)

        eng_dropin = (units / 'engine.service.d/99-enginex.conf').read_text()
        self.assertIn('OOMScoreAdjust=-900', eng_dropin)

        guardian_text = (units / 'engine-guardian.service').read_text()
        for line in (f'Environment="ENGINEX_PERF_TUNE={dest}/bundle/bin/enginex-perf-tune"',
                     'CPUAffinity=2', 'CPUSchedulingPolicy=other', 'Nice=10',
                     'IOSchedulingClass=best-effort', 'IOSchedulingPriority=7', 'LimitCORE=0'):
            self.assertIn(line, guardian_text)

        self.assertFalse((units / 'enginex-power-profile.service').exists())
        self.assertFalse((run_dir / 'udev/rules.d/65-enginex-power.rules').exists())

        perf_text = (units / 'enginex-perf-tune.service').read_text()
        for line in (f'ExecStart={dest}/bundle/bin/enginex-perf-tune',
                     f'Environment="ENGINEX_UI_DIR={dest}/ui"',
                     'CPUAffinity=2', 'Nice=10'):
            self.assertIn(line, perf_text)

        block_rule = run_dir / 'udev/rules.d/66-enginex-block-tune.rules'
        self.assertTrue(block_rule.exists())
        block_rule_text = block_rule.read_text()
        for frag in (
            'ATTRS{idVendor}=="152d", ATTRS{idProduct}=="0578"',
            'TEST=="queue/add_random", ATTR{queue/add_random}="0"',
            'TEST=="queue/rq_affinity", ATTR{queue/rq_affinity}="2"',
            'ATTR{queue/rotational}=="0", TEST=="queue/iosched/low_latency", ATTR{queue/iosched/low_latency}="1"',
            'ATTR{queue/rotational}=="0", TEST=="queue/iosched/slice_idle", ATTR{queue/iosched/slice_idle}="0"',
        ):
            self.assertIn(frag, block_rule_text)
        self.assertNotIn('RUN+=', block_rule_text)

        sd_rule = run_dir / 'udev/rules.d/61-enginex-sd-highspeed.rules'
        self.assertTrue(sd_rule.exists())
        self.assertIn('enginex-sd-highspeed.service', sd_rule.read_text())

        for svc in ('enginex-stream-sync.service',):
            txt = (units / svc).read_text()
            for line in ('Slice=enginex-background.slice', 'CPUAffinity=2', '--cpu 2', 'Nice=19', 'IOSchedulingClass=idle', 'OOMScoreAdjust=800'):
                self.assertIn(line, txt, f'{svc} missing {line}')

        uninst = self.tmp / 'uninstall-236.sh'
        uninst_text = (src / 'uninstall.sh').read_text()
        uninst_text = (uninst_text
                       .replace('/run/', str(run_dir) + '/')
                       .replace('/data/enginex', str(dest))
                       .replace('/data/', str(root) + '/'))
        uninst.write_text(uninst_text)
        uninst_env = {k: v for k, v in env.items() if k != 'ENGINEX_CUSTOM'}
        uninst_env.update({'ENGINEX_ALSA_OVERLAY': str(root / 'alsa'),
                           'ENGINEX_ENGINE_DATA_DIR': str(root / 'engine-data')})
        res = subprocess.run(['sh', str(uninst)],
                             env=uninst_env,
                             capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr)
        cmds = self.host_commands.read_text()
        self.assertIn('stop enginex-background.slice', cmds)
        self.assertIn('stop enginex-perf-tune.service', cmds)
        self.assertIn('stop enginex-sd-highspeed.service', cmds)
        self.assertIn('stop enginex-power-profile.service', cmds)
        self.assertIn('reload-or-restart --no-block systemd-journald.service', cmds)
        self.host_commands.write_text('')
        self.assertFalse((units / 'enginex-background.slice').exists())
        self.assertFalse((units / 'engine-guardian.service').exists())
        self.assertFalse((units / 'enginex-perf-tune.service').exists())
        self.assertFalse((units / 'enginex-sd-highspeed.service').exists())
        self.assertFalse((units / 'enginex-power-profile.service').exists())
        self.assertFalse((run_dir / 'systemd/journald.conf.d/enginex.conf').exists())
        self.assertFalse((units / 'connman.service.d/disable_dhcp_retries.conf').exists())
        self.assertFalse((units / 'connman.service.d/zz-enginex-dhcp-retries.conf').exists())
        self.assertFalse(block_rule.exists())
        self.assertFalse(sd_rule.exists())

    def test_gen2_boot_units_decouple_network_and_skip_stamped_mp3_grids(self):
        src = self.extract(self.build())
        root = self.tmp / 'gen2-fast'
        dest = root / 'enginex'
        (dest / 'bundle/bin').mkdir(parents=True)
        (dest / 'state').mkdir()
        (dest / 'ui').mkdir()
        gcalls = self.tmp / 'g-fast.calls'
        guardian = dest / 'bundle/bin/engine-guardian'
        guardian.write_text(f'#!/bin/sh\necho "$*" >> {gcalls}\n')
        guardian.chmod(0o755)
        stream = dest / 'bundle/bin/stream-sync'
        stream.write_text('#!/bin/sh\nexit 0\n')
        stream.chmod(0o755)
        deemix = dest / 'bundle/bin/enginex-deemixd'
        deemix.write_text('#!/bin/sh\nexit 0\n')
        deemix.chmod(0o755)
        media = self.tmp / 'media-fast'
        (media / 'STAMPED/Engine Library/Database2').mkdir(parents=True)
        hdr1 = bytearray(100)
        hdr1[:16] = b'SQLite format 3\x00'
        (media / 'STAMPED/Engine Library/Database2/m.db').write_bytes(hdr1)
        (media / 'STAMPED/Engine Library/Database2/.enginex-mp3-grid-stamp').write_text('v1 candidates=0 corrected=0 unchanged=0 skipped=0\n')
        (media / 'UNSTAMPED/Engine Library/Database2').mkdir(parents=True)
        (media / 'UNSTAMPED/Engine Library/Database2/m.db').write_bytes(hdr1)
        run_dir = self.tmp / 'run-fast'
        ba = self.tmp / 'ba-fast.sh'
        ba.write_text((src / 'boot-activate.sh').read_text().replace('/run/', str(run_dir) + '/'))
        env = dict(self.env, ENGINEX_CUSTOM=str(dest), ENGINEX_MEDIA_ROOT=str(media),
                   ENGINEX_CONVERT_MARK=str(run_dir / 'boot-converted'),
                   ENGINEX_PID1_COMM=str(self.pid1_systemd()),
                   ENGINEX_CONFIG_DIR=str(root / '.config'),
                   ENGINEX_TIMESYNC_LIB_DIR=str(root / 'timesync'),
                   ENGINEX_STREAMING_ACCOUNTS=str(root / 'StreamingAccounts.json'),
                   ENGINEX_PRODUCT_CODE_FILE=str(self.tmp / 'no-product-code'),
                   ENGINEX_TZ_NEWER_MARKER=str(run_dir / 'tz-newer'))
        res = subprocess.run(['sh', str(ba)], env=env, capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr)
        self.host_commands.write_text('')
        units = run_dir / 'systemd/system'
        self.assertNotIn('network.target', (units / 'enginex-stream-sync.service').read_text())
        self.assertFalse((units / 'enginex-deemixd.service').exists())
        self.assertFalse((units / 'enginex-rb-bridge.service').exists())
        # First --convert-mounted binds STAMPED's m.db identity into state/mp3-grid-mounts.fp.
        res = subprocess.run(['sh', str(ba), '--convert-mounted'], env=env, capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertEqual(sorted(gcalls.read_text().splitlines()), sorted([
            f'--heal-mount {media}/STAMPED --fix-mp3-grids --timeout 5s',
            f'--heal-mount {media}/UNSTAMPED --fix-mp3-grids --timeout 5s',
        ]))
        self.assertTrue((dest / 'state/mp3-grid-mounts.fp').is_file())
        # Next boot with unchanged STAMPED DB skips STAMPED while still checking UNSTAMPED.
        gcalls.write_text('')
        (run_dir / 'boot-converted').unlink(missing_ok=True)
        res = subprocess.run(['sh', str(ba), '--convert-mounted'], env=env, capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertEqual(gcalls.read_text().splitlines(),
                         [f'--heal-mount {media}/UNSTAMPED --fix-mp3-grids --timeout 5s'])
        # Replacing STAMPED/m.db with an OLDER mtime while keeping v1 stamp forces engine-guardian to re-run (P1 #2).
        gcalls.write_text('')
        (run_dir / 'boot-converted').unlink(missing_ok=True)
        hdr2 = bytearray(hdr1)
        hdr2[24] = 9
        stamped_db = media / 'STAMPED/Engine Library/Database2/m.db'
        stamped_db.write_bytes(hdr2)
        os.utime(stamped_db, (1_577_836_800, 1_577_836_800))
        res = subprocess.run(['sh', str(ba), '--convert-mounted'], env=env, capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertEqual(sorted(gcalls.read_text().splitlines()), sorted([
            f'--heal-mount {media}/STAMPED --fix-mp3-grids --timeout 5s',
            f'--heal-mount {media}/UNSTAMPED --fix-mp3-grids --timeout 5s',
        ]))

    def test_all_gen2_and_az04_models_boot_activate_matrix(self):
        model_meta = {
            'SCLIVE4': ('JP21', 'inmusic,jp21', 'rk3288'),
            'SCLIVE2': ('JP20', 'inmusic,jp20', 'rk3288'),
            'PRIME4PLUS': ('JC11S', 'inmusic,jc11s', 'rk3288'),
            'PRIMEGOPLUS': ('JP11S', 'inmusic,jp11s', 'rk3288'),
            'MIXSTREAMPROPLUS': ('NH08S', 'inmusic,nh08s', 'rk3288'),
            'MIXSTREAMPROGO': ('NH10', 'inmusic,nh10', 'rk3288'),
            'PRIME4G2': ('JP24', 'inmusic,jp24', 'rk3588'),
            'SYSTEMONE': ('RMZ2', 'inmusic,rmz2', 'rk3588'),
        }
        self.assertEqual(set(model_meta), set(bdb.PREFIXES))
        suite64 = self.tmp / 'suite64'
        hook64 = self.tmp / 'hook64'
        suite64.write_bytes(fake_elf(bdb.EM_AARCH64, b'suite64'))
        hook64.write_bytes(fake_elf(bdb.EM_AARCH64, b'hook64'))
        hdr1 = bytearray(100)
        hdr1[:16] = b'SQLite format 3\x00'
        hdr2 = bytearray(hdr1)
        hdr2[24] = 9

        for prefix in bdb.PREFIXES:
            code, compat, soc = model_meta[prefix]
            self.assertTrue(bdb.MODEL_NAMES[prefix].endswith('-' + code))
            with self.subTest(prefix=prefix, code=code):
                is_az04 = prefix in bdb.AZ04
                res = self.build(
                    out=f'out-{prefix}',
                    prefix=prefix,
                    suite=suite64 if is_az04 else self.suite,
                    hook=hook64 if is_az04 else self.hook,
                )
                src = self.extract(res)
                root = self.tmp / f'root-{prefix}'
                dest = root / 'enginex'
                (dest / 'bundle/bin').mkdir(parents=True)
                (dest / 'state').mkdir()
                (dest / 'ui').mkdir()
                gcalls = self.tmp / f'g-{prefix}.calls'
                guardian = dest / 'bundle/bin/engine-guardian'
                guardian.write_text(f'#!/bin/sh\necho "$*" >> {gcalls}\n')
                guardian.chmod(0o755)
                for exe in ('stream-sync', 'enginex-deemixd'):
                    p = dest / 'bundle/bin' / exe
                    p.write_text('#!/bin/sh\nexit 0\n')
                    p.chmod(0o755)
                media = self.tmp / f'media-{prefix}'
                stamped_db2 = media / 'STAMPED/Engine Library/Database2'
                stamped_db2.mkdir(parents=True)
                stamped_db = stamped_db2 / 'm.db'
                stamped_db.write_bytes(hdr1)
                (stamped_db2 / '.enginex-mp3-grid-stamp').write_text('v1\n')
                run_dir = self.tmp / f'run-{prefix}'
                pcode = self.tmp / f'pcode-{prefix}'
                pcode.write_text(code + '\n')
                compat_file = self.tmp / f'compat-{prefix}'
                compat_file.write_bytes(f'{compat}\0rockchip,{soc}\0'.encode())
                ba = self.tmp / f'ba-{prefix}.sh'
                ba.write_text((src / 'boot-activate.sh').read_text().replace('/run/', str(run_dir) + '/'))
                env = dict(
                    self.env,
                    ENGINEX_CUSTOM=str(dest),
                    ENGINEX_MEDIA_ROOT=str(media),
                    ENGINEX_CONVERT_MARK=str(run_dir / 'boot-converted'),
                    ENGINEX_PID1_COMM=str(self.pid1_systemd()),
                    ENGINEX_CONFIG_DIR=str(root / '.config'),
                    ENGINEX_TIMESYNC_LIB_DIR=str(root / 'timesync'),
                    ENGINEX_STREAMING_ACCOUNTS=str(root / 'StreamingAccounts.json'),
                    ENGINEX_PRODUCT_CODE_FILE=str(pcode),
                    ENGINEX_TZ_NEWER_MARKER=str(run_dir / 'tz-newer'),
                )
                r0 = subprocess.run(['sh', str(ba)], env=env, capture_output=True, text=True)
                self.assertEqual(r0.returncode, 0, r0.stderr)
                self.host_commands.write_text('')
                units = run_dir / 'systemd/system'
                self.assertNotIn('network.target', (units / 'enginex-stream-sync.service').read_text())
                self.assertFalse((units / 'enginex-deemixd.service').exists())
                self.assertFalse((units / 'enginex-rb-bridge.service').exists())
                eng_conf = (units / 'engine.service.d/99-enginex.conf').read_text()
                self.assertIn('LimitCORE=0', eng_conf)
                self.assertNotIn('enginex-sd-highspeed boot', eng_conf)
                for pre in ('--restore-tz', 'engine-ui-guard pre', '--convert-mounted'):
                    self.assertIn(pre, eng_conf)

                # First --convert-mounted binds m.db identity; second skips; older-mtime mutated m.db re-runs.
                r1 = subprocess.run(['sh', str(ba), '--convert-mounted'], env=env, capture_output=True, text=True)
                self.assertEqual(r1.returncode, 0, r1.stderr)
                self.assertEqual(gcalls.read_text().splitlines(), [f'--heal-mount {media}/STAMPED --fix-mp3-grids --timeout 5s'])
                gcalls.write_text('')
                (run_dir / 'boot-converted').unlink(missing_ok=True)
                r2 = subprocess.run(['sh', str(ba), '--convert-mounted'], env=env, capture_output=True, text=True)
                self.assertEqual(r2.returncode, 0, r2.stderr)
                self.assertEqual(gcalls.read_text(), '')
                stamped_db.write_bytes(hdr2)
                os.utime(stamped_db, (1_577_836_800, 1_577_836_800))
                (run_dir / 'boot-converted').unlink(missing_ok=True)
                r3 = subprocess.run(['sh', str(ba), '--convert-mounted'], env=env, capture_output=True, text=True)
                self.assertEqual(r3.returncode, 0, r3.stderr)
                self.assertEqual(gcalls.read_text().splitlines(), [f'--heal-mount {media}/STAMPED --fix-mp3-grids --timeout 5s'])

                # Bundled enginex-sd-highspeed boot handles each model SoC deterministically.
                sd_run = self.tmp / f'sdrun-{prefix}'
                sd_sys = self.tmp / f'sdsys-{prefix}'
                sd_dbg = self.tmp / f'sddbg-{prefix}'
                (sd_sys / 'class/mmc_host/mmc1/device/of_node').mkdir(parents=True)
                (sd_sys / 'class/mmc_host/mmc1/device/of_node/cd-gpios').write_bytes(b'')
                (sd_dbg / 'mmc1').mkdir(parents=True)
                (sd_dbg / 'mmc1/caps').write_text('0x80000001\n')
                (sd_dbg / 'mmc1/ios').write_text('timing spec:\t0 (legacy)\n')
                dmesg = self.tmp / f'dmesg-{prefix}'
                dmesg.write_text('#!/bin/sh\nexit 0\n')
                dmesg.chmod(0o755)
                sd_env = dict(
                    self.env,
                    ENGINEX_RUN_ROOT=str(sd_run),
                    ENGINEX_SYS_ROOT=str(sd_sys),
                    ENGINEX_DEBUGFS_ROOT=str(sd_dbg),
                    ENGINEX_UI_DIR=str(dest / 'ui'),
                    ENGINEX_DT_COMPAT=str(compat_file),
                    ENGINEX_DMESG_CMD=str(dmesg),
                    ENGINEX_MMC_AUTOSUSPEND_WAIT='0',
                    ENGINEX_MMC_SETTLE_WAIT='0',
                )
                rsd = subprocess.run(['sh', str(src / 'bin/enginex-sd-highspeed'), 'boot'],
                                     env=sd_env, capture_output=True, text=True)
                self.assertEqual(rsd.returncode, 0, rsd.stderr)
                want_state = 'skip' if is_az04 else 'off'
                self.assertEqual((sd_run / 'sd-highspeed.state').read_text().strip(), want_state)
                self.assertTrue((sd_run / 'sd-highspeed.boot-done').is_file())

    def test_round1_enospc_truncation_sigterm_sshd_slice_and_userdata_safety(self):
        # 1. legacy_names.py is shipped in both bundle and output directory so host-install-userdata.py runs standalone.
        bundle = self.build()
        bundle_out = Path(bundle['bundle']).parent
        self.assertTrue((bundle_out / 'legacy_names.py').is_file())
        r_help = subprocess.run([sys.executable, '-I', str(bundle_out / 'host-install-userdata.py'), '--help'],
                                cwd=str(bundle_out), capture_output=True, text=True)
        self.assertEqual(r_help.returncode, 0, r_help.stderr)

        src = self.extract(bundle)
        self.assertTrue((src / 'legacy_names.py').is_file())

        # 2. Gen-2 boot-activate.sh writes sshd 50-enginex-background.conf and uninstall.sh cleans it up.
        root = self.tmp / 'r1-sshd-slice'
        dest = root / 'enginex'
        alsa = root / 'alsa'
        self.sh(src / 'install.sh', dest, alsa_dest=alsa)
        run_dir = root / 'run'
        (run_dir / 'systemd/system').mkdir(parents=True)
        ba = root / 'boot-activate.sh'
        ba.write_text((dest / 'bundle/boot-activate.sh').read_text().replace('/run/', str(run_dir) + '/'))
        env = dict(self.env, ENGINEX_CUSTOM=str(dest), ENGINEX_PID1_COMM=str(self.pid1_systemd()),
                   ENGINEX_TIMESTAMP_FILE=str(self.tmp / 'no-ts'), ENGINEX_CONFIG_DIR=str(root / '.config'),
                   ENGINEX_STREAMING_ACCOUNTS=str(root / 'StreamingAccounts.json'),
                   ENGINEX_PRODUCT_CODE_FILE=str(self.tmp / 'no-prod'), ENGINEX_SSHD=str(self.tmp / 'no-sshd'))
        r_ba = subprocess.run(['sh', str(ba)], env=env, capture_output=True, text=True)
        self.assertEqual(r_ba.returncode, 0, r_ba.stderr)
        bg_dropin = run_dir / 'systemd/system/sshd.service.d/50-enginex-background.conf'
        self.assertTrue(bg_dropin.is_file(), 'Gen-2 boot-activate must isolate sshd.service into enginex-background.slice')
        self.assertIn('Slice=enginex-background.slice', bg_dropin.read_text())
        self.assertIn('CPUAffinity=2', bg_dropin.read_text())
        self.assertIn('/run/systemd/system/sshd.service.d/50-enginex-background.conf', (dest / 'bundle/uninstall.sh').read_text())
        self.host_commands.write_text('')

        # 3. BusyBox-style awk exiting 0 with truncated output must never corrupt StreamingAccounts.json or Engine.conf.
        trunc_bin = root / 'trunc-bin'
        trunc_bin.mkdir()
        real_awk = shutil.which('awk')
        (trunc_bin / 'awk').write_text(
            '#!/bin/sh\n'
            f'out=$("{real_awk}" "$@")\n'
            'if [ -p /dev/stdout ]; then\n'
            '  printf "%s\\n" "$out"\n'
            'else\n'
            '  printf "%s" "$out" | head -c 12\n'
            'fi\n'
            'exit 0\n'
        )
        (trunc_bin / 'awk').chmod(0o755)
        trunc_env = {**env, 'PATH': f"{trunc_bin}:{env['PATH']}"}
        orig_accounts = '{\n    "Deezer": "{\\"accessToken\\":\\"keep-me\\"}"\n}\n'
        (root / 'StreamingAccounts.json').write_text(orig_accounts)
        (dest / 'state').mkdir(parents=True, exist_ok=True)
        (dest / 'state/timezone').write_text('America/New_York\n')
        eng_conf = root / '.config/jp21.user.settings/AIR Music Technology/Engine.conf'
        eng_conf.parent.mkdir(parents=True)
        orig_conf = '[General]\nKeep=1\n[TimeDateSettings]\nTZEnvVar=UTC\n'
        eng_conf.write_text(orig_conf)
        os.utime(eng_conf, (1000, 1000))
        os.utime(dest / 'state/timezone', (2000, 2000))
        r_trunc = subprocess.run(['sh', str(ba)], env=trunc_env, capture_output=True, text=True)
        self.assertEqual(r_trunc.returncode, 0, r_trunc.stderr)
        self.assertEqual((root / 'StreamingAccounts.json').read_text(), orig_accounts)
        self.assertFalse((root / 'StreamingAccounts.json.tmp').exists())
        r_tz = subprocess.run(['sh', str(ba), '--restore-tz'], env=trunc_env, capture_output=True, text=True)
        self.assertEqual(r_tz.returncode, 0, r_tz.stderr)
        self.assertEqual(eng_conf.read_text(), orig_conf)
        self.assertEqual(list(eng_conf.parent.glob('Engine.conf.tmp.*')), [])
        self.host_commands.write_text('')

        # Uninstall with truncated awk must also leave StreamingAccounts.json intact.
        standin_accounts = (
            '{\n'
            '    "TIDAL": "{\\"provider\\":\\"TIDAL\\",\\"accessToken\\":\\"enginex\\"}",\n'
            '    "Deezer": "{\\"accessToken\\":\\"keep-me\\"}"\n'
            '}\n'
        )
        (root / 'StreamingAccounts.json').write_text(standin_accounts)
        r_un = subprocess.run(
            ['sh', str(dest / 'bundle/uninstall.sh')],
            env={**trunc_env, 'ENGINEX_ALSA_OVERLAY': str(alsa)},
            capture_output=True, text=True,
        )
        self.assertEqual(r_un.returncode, 0, r_un.stderr)
        self.assertEqual((root / 'StreamingAccounts.json').read_text(), standin_accounts)
        self.assertFalse((root / 'StreamingAccounts.json.tmp').exists())

        # 4. SIGTERM during install.sh swap triggers swap_undo and cleans $stage.
        sig_root = self.tmp / 'r1-sigterm'
        sig_dest = sig_root / 'enginex'
        sig_alsa = sig_root / 'alsa'
        self.sh(src / 'install.sh', sig_dest, alsa_dest=sig_alsa)
        self.assertEqual((sig_dest / 'version.txt').read_text().strip(), '5.3.0.1.1')
        sig_bin = sig_root / 'sig-bin'
        sig_bin.mkdir()
        real_cp = shutil.which('cp')
        (sig_bin / 'cp').write_text(
            '#!/bin/sh\n'
            'case "$*" in *99-enginex.conf*) kill -TERM "$PPID"; sleep 2 ;; esac\n'
            f'exec "{real_cp}" "$@"\n'
        )
        (sig_bin / 'cp').chmod(0o755)
        bundle2 = self.build(out='out-sig2', version='5.3.0.2')
        src2 = self.extract(bundle2)
        r_sig = subprocess.run(
            ['sh', str(src2 / 'install.sh')],
            env={**self.env, 'PATH': f"{sig_bin}:{self.env['PATH']}", 'ENGINEX_CUSTOM': str(sig_dest), 'ENGINEX_ALSA_OVERLAY': str(sig_alsa)},
            capture_output=True, text=True,
        )
        self.assertNotEqual(r_sig.returncode, 0)
        self.assertEqual((sig_dest / 'version.txt').read_text().strip(), '5.3.0.1.1')
        self.assertTrue((sig_dest / 'bundle/version.txt').is_file())
        self.assertEqual((sig_dest / 'bundle/version.txt').read_text().strip(), '5.3.0.1.1')
        self.assertFalse((sig_dest / '.install-old').exists())
        self.assertEqual(list(sig_dest.glob('.bundle.*')), [])

        # 5. host-install-userdata.py quotes paths with spaces and rejects absolute / .. SHA256SUMS paths.
        hspec = importlib.util.spec_from_file_location('host_install_userdata_r1', HERE / 'host-install-userdata.py')
        hiu = importlib.util.module_from_spec(hspec)
        hspec.loader.exec_module(hiu)
        script = hiu.generate_debugfs_script(
            [(Path('/tmp/my src/a b.txt'), Path('enginex/my dir/a b.txt'), 0o100644)],
            [Path('enginex/my dir')],
            links=[('/enginex/my link', '/data/my target')],
            removes=[Path('enginex/old file')],
        )
        self.assertIn('mkdir "/enginex/my dir"', script)
        self.assertIn('rm "/enginex/old file"', script)
        self.assertIn('write "/tmp/my src/a b.txt" "/enginex/my dir/a b.txt"', script)
        self.assertIn('set_inode_field "/enginex/my dir/a b.txt" mode 0100644', script)
        self.assertIn('symlink "/enginex/my link" "/data/my target"', script)

        for bad_rel in ('../outside.txt', '/etc/passwd'):
            with self.subTest(bad_rel=bad_rel):
                bad_tar = self.tmp / f'bad-{abs(hash(bad_rel))}.tar.gz'
                with tarfile.open(bad_tar, 'w:gz') as tf:
                    top_dir = 'SCLIVE4-5.3.0.1-EngineX-OS-Data-Bundle'
                    sums_data = f'{"0" * 64}  {bad_rel}\n'.encode()
                    ti = tarfile.TarInfo(f'{top_dir}/SHA256SUMS')
                    ti.size = len(sums_data)
                    tf.addfile(ti, io.BytesIO(sums_data))
                fake_img = self.tmp / 'dummy.img'
                fake_img.write_bytes(b'\x00' * 4096)
                with self.assertRaises(SystemExit) as cm:
                    hiu.inject(fake_img, bad_tar, check=False)
                self.assertIn('unsafe path in SHA256SUMS', str(cm.exception))

    def test_prime4plus_apfs_fuse_usb_audio_and_gen2_runtime_fixes(self):
        """PRIME 4+ Gen-2 bundle packages apfs-fuse & enginex-usb-audio and activates CPU 2 isolation,
        LimitCORE=0, volatile journald, telemetry hosts bind-mount, ConnMan retries, Gigabit eth0,
        non-blocking perf-tune/sd-highspeed, and hotplug 66-enginex-block-tune.rules."""
        apfs_bin = self.tmp / 'apfs-fuse'
        apfs_bytes = fake_elf(bdb.EM_ARM, b'apfs-static')
        apfs_bin.write_bytes(apfs_bytes)
        apfs_bin.chmod(0o755)
        custom_usb_audio = self.tmp / 'custom-usb-audio'
        custom_usb_audio.write_text('#!/bin/sh\necho custom-usb-audio\n')
        custom_usb_audio.chmod(0o755)

        # Dynamic ELF apfs-fuse must be refused.
        dyn_elf = bytearray(64 + 32)
        dyn_elf[0:4] = b'\x7fELF'
        dyn_elf[4] = 1  # ELFCLASS32
        dyn_elf[18:20] = bdb.EM_ARM.to_bytes(2, 'little')
        dyn_elf[28:32] = (52).to_bytes(4, 'little')  # e_phoff
        dyn_elf[42:44] = (32).to_bytes(2, 'little')  # e_phentsize
        dyn_elf[44:46] = (1).to_bytes(2, 'little')   # e_phnum
        dyn_elf[52:56] = (3).to_bytes(4, 'little')   # PT_INTERP
        dyn_apfs = self.tmp / 'dyn-apfs-fuse'
        dyn_apfs.write_bytes(bytes(dyn_elf))
        with self.assertRaises(SystemExit) as cm:
            self.build(out='out-dyn-apfs', prefix='PRIME4PLUS', apfs_fuse=dyn_apfs)
        self.assertIn('must be statically linked', str(cm.exception))

        # Valid static apfs-fuse + default usb-audio are packaged into bundle/bin/.
        res_default = self.build(out='out-p4p-default', prefix='PRIME4PLUS', apfs_fuse=apfs_bin)
        src = self.extract(res_default)
        self.assertEqual((src / 'bin/apfs-fuse').read_bytes(), apfs_bytes)
        self.assertTrue((src / 'bin/apfs-fuse').stat().st_mode & 0o100)
        self.assertEqual(
            (src / 'bin/enginex-usb-audio').read_bytes(),
            (HERE.parents[1] / 'rootfs-overlay/usr/sbin/enginex-usb-audio').read_bytes(),
        )
        self.assertTrue((src / 'bin/enginex-usb-audio').stat().st_mode & 0o100)
        sums = (src / 'SHA256SUMS').read_text()
        self.assertIn('bin/apfs-fuse', sums)
        self.assertIn('bin/enginex-usb-audio', sums)

        # Run boot-activate.sh with full PRIME 4+ fixtures: eth0 speed, hosts, journald, connman, udev, LimitCORE.
        root = self.tmp / 'p4p-act'
        dest = root / 'enginex'
        self.sh(src / 'install.sh', dest, alsa_dest=root / 'alsa')

        # Explicit --usb-audio override via CLI works cleanly.
        cli_out = self.tmp / 'out-p4p-cli'
        r_cli = subprocess.run([
            sys.executable, str(HERE / 'build-data-bundle.py'), '5.4.0.1',
            '--prefix', 'PRIME4PLUS', '--suite', str(self.suite), '--hook', str(self.hook),
            '--ui-packs', str(self.ui), '--apfs-fuse', str(apfs_bin),
            '--usb-audio', str(custom_usb_audio), '--out', str(cli_out),
        ], capture_output=True, text=True)
        self.assertEqual(r_cli.returncode, 0, r_cli.stderr)
        cli_src = self.extract(json.loads(r_cli.stdout))
        self.assertEqual((cli_src / 'bin/enginex-usb-audio').read_text(), '#!/bin/sh\necho custom-usb-audio\n')
        run_dir = root / 'run'
        units = run_dir / 'systemd/system'
        udev_dir = run_dir / 'udev/rules.d'
        udev_dir.mkdir(parents=True)
        # Seed stale battery files from older release to verify upgrade cleanup.
        (units).mkdir(parents=True)
        (units / 'enginex-power-profile.service').write_text('[Unit]\n')
        (udev_dir / '65-enginex-power.rules').write_text('# stale\n')

        hosts_file = root / 'hosts'
        hosts_file.write_text('127.0.0.1\tlocalhost\n0.0.0.0 inmusicbrands.com\n')
        eth_log = root / 'eth.log'
        eth_bin = root / 'az01-ethernet-speed'
        eth_bin.write_text(f'#!/bin/sh\nprintf "%s\\n" "$*" >> "{eth_log}"\n')
        eth_bin.chmod(0o755)
        eng_script = root / 'engine'
        eng_script.write_text(
            '#!/bin/sh\n'
            '\taz01-ethernet-speed   100 2>/dev/null\n'
            '\t/usr/bin/az01-ethernet-speed 100; echo ok\n'
            '\t/usr/Engine/Engine -d0\n'
            '\t/usr/sbin/az01-update --file "$UPDATE_FILE"\n'
        )
        ba = root / 'ba-p4p.sh'
        ba.write_text(
            (dest / 'bundle/boot-activate.sh').read_text()
            .replace('/run/', str(run_dir) + '/')
            .replace('/usr/Engine/Scripts/engine', str(eng_script))
        )
        env = dict(
            self.env,
            ENGINEX_CUSTOM=str(dest),
            ENGINEX_PID1_COMM=str(self.pid1_systemd()),
            ENGINEX_TIMESTAMP_FILE=str(self.tmp / 'no-ts'),
            ENGINEX_CONFIG_DIR=str(root / '.config'),
            ENGINEX_STREAMING_ACCOUNTS=str(root / 'StreamingAccounts.json'),
            ENGINEX_PRODUCT_CODE_FILE=str(self.tmp / 'no-prod'),
            ENGINEX_HOSTS_FILE=str(hosts_file),
            ENGINEX_ETH_SPEED_BIN=str(eth_bin),
        )
        r_ba = subprocess.run(['sh', str(ba)], env=env, capture_output=True, text=True)
        self.assertEqual(r_ba.returncode, 0, r_ba.stderr)
        cmds = self.host_commands.read_text()
        self.host_commands.write_text('')

        # Gigabit Ethernet: broadened sed + direct boot invocation.
        rewritten = (run_dir / 'enginex-engine-script').read_text()
        self.assertIn('\taz01-ethernet-speed   1000 2>/dev/null\n', rewritten)
        self.assertIn('\t/usr/bin/az01-ethernet-speed 1000; echo ok\n', rewritten)
        self.assertNotRegex(rewritten, r'az01-ethernet-speed\s+100([\s;&|]|$)')
        self.assertEqual(eth_log.read_text().splitlines(), ['1000'])

        # LimitCORE=0 and OOMScoreAdjust=-900 on engine.service drop-in; LimitCORE=0 on engine-guardian.service.
        self.assertIn('LimitCORE=0', (units / 'engine.service.d/99-enginex.conf').read_text())
        self.assertIn('OOMScoreAdjust=-900', (units / 'engine.service.d/99-enginex.conf').read_text())
        self.assertIn('LimitCORE=0', (units / 'engine-guardian.service').read_text())

        # Journald volatile cap + reload/restart.
        jconf = (run_dir / 'systemd/journald.conf.d/enginex.conf').read_text()
        self.assertIn('Storage=volatile', jconf)
        self.assertIn('RuntimeMaxUse=16M', jconf)
        self.assertIn('reload-or-restart --no-block systemd-journald.service', cmds)

        # Telemetry hosts bind-mount (never blocking inmusicbrands.com apex).
        hosts_out = (run_dir / 'enginex/hosts').read_text()
        self.assertIn('0.0.0.0 logstash.inmusicbrands.com', hosts_out)
        self.assertIn('0.0.0.0 posthog.com', hosts_out)
        self.assertIn('0.0.0.0 us.i.posthog.com', hosts_out)
        self.assertNotIn('0.0.0.0 inmusicbrands.com', hosts_out)
        self.assertIn(f'mount --bind {run_dir}/enginex/hosts {hosts_file}', cmds)

        # ConnMan DHCP retries drop-ins.
        for cm in ('disable_dhcp_retries.conf', 'zz-enginex-dhcp-retries.conf'):
            self.assertIn('CONNMAN_DISCOVER_RETRIES=5', (units / 'connman.service.d' / cm).read_text())

        # Early non-blocking perf-tune + sd-highspeed units, hotplug udev rules, stale battery unit/rule removed.
        self.assertFalse((units / 'enginex-power-profile.service').exists())
        self.assertFalse((udev_dir / '65-enginex-power.rules').exists())
        self.assertIn('stop enginex-rb-bridge.service enginex-deemixd.service enginex-power-profile.service', cmds)
        self.assertIn('start --no-block enginex-perf-tune.service', cmds)
        self.assertIn('start --no-block enginex-sd-highspeed.service', cmds)
        self.assertIn('Wants=sys-kernel-debug.mount', (units / 'enginex-sd-highspeed.service').read_text())
        self.assertNotIn('RemainAfterExit=', (units / 'enginex-sd-highspeed.service').read_text())
        self.assertIn('152d', (udev_dir / '66-enginex-block-tune.rules').read_text())
        self.assertIn('0578', (udev_dir / '66-enginex-block-tune.rules').read_text())
        self.assertIn('enginex-sd-highspeed.service', (udev_dir / '61-enginex-sd-highspeed.rules').read_text())

        # Uninstall restores step_wise kernel fan policy on cpu-thermal/gpu-thermal (skips reserve-thermal).
        mock_sys = root / 'sys'
        for idx, ztype in ((0, 'reserve-thermal'), (1, 'cpu-thermal'), (2, 'gpu-thermal')):
            zdir = mock_sys / f'class/thermal/thermal_zone{idx}'
            zdir.mkdir(parents=True)
            (zdir / 'type').write_text(ztype + '\n')
            (zdir / 'policy').write_text('user_space\n')
        r_un = subprocess.run(
            ['sh', str(dest / 'bundle/uninstall.sh')],
            env={**env, 'ENGINEX_ALSA_OVERLAY': str(root / 'alsa'), 'ENGINEX_SYS_ROOT': str(mock_sys)},
            capture_output=True, text=True,
        )
        self.assertEqual(r_un.returncode, 0, r_un.stderr)
        self.assertEqual((mock_sys / 'class/thermal/thermal_zone1/policy').read_text().strip(), 'step_wise')
        self.assertEqual((mock_sys / 'class/thermal/thermal_zone2/policy').read_text().strip(), 'step_wise')
        self.assertEqual((mock_sys / 'class/thermal/thermal_zone0/policy').read_text().strip(), 'user_space')

    def test_post_flash_cache_purge_and_settings_sanitization(self):
        """Every install/upgrade purges stale qml-cache, browse-v1, FX handshake temp files,
        and rb-stage dirs; cross-version upgrades also sanitize dead/corrupt settings.conf lines."""
        src1 = self.extract(self.build(out='out-pf1', version='5.4.0.1', prefix='PRIME4PLUS'))
        root = self.tmp / 'post-flash'
        dest = root / 'enginex'
        alsa = root / 'alsa'
        self.sh(src1 / 'install.sh', dest, alsa_dest=alsa)

        # Seed stale caches, FX handshake files, rb-stage temp dir, and legacy/corrupt settings.conf.
        (dest / 'ui/qml-cache').mkdir(parents=True)
        (dest / 'ui/qml-cache/stale.qmlc').write_bytes(b'x' * 256)
        (dest / 'ui/qml-cache/.warm').write_text('old-pack\n')
        (dest / 'ui/mods-overlay/qml-cache').mkdir(parents=True)
        (dest / 'ui/mods-overlay/qml-cache/mod.qmlc').write_bytes(b'm' * 256)
        (dest / 'cache/browse-v1').mkdir(parents=True)
        (dest / 'cache/browse-v1/entry.json').write_text('{}\n')
        (dest / 'rb-stage/.rb-src-1234').mkdir(parents=True)
        (dest / 'rb-stage/.rb-src-1234/tmp').write_text('stale')
        for fn in ('fx-selector.request', 'fx-selector.ack', 'fx-selector.ack.tmp', 'fx-selector.ready'):
            (dest / 'ui' / fn).write_text('stale\n')
        (dest / 'ui/settings.conf').write_bytes(
            b'# user settings\n'
            b'lang=zh-Hans\n'
            b'pioneer_fx=spiral\n'
            b'color_fx_slot=reverb\n'
            b'four_deck_waveform=1\n'
            b'four_deck_role=12\n'
            b'phono_a=1\n'
            b'mixstream_fx=1\n'
            b'fan_mode=cool\n'
            b'perf_profile=performance\n'
            b'corrupt_line_without_equals\n'
            b'led_brightness=80\x00\n'
        )

        # Upgrade to 5.4.0.2 -> must wipe all stale caches/temp files and sanitize settings.conf.
        src2 = self.extract(self.build(out='out-pf2', version='5.4.0.2', prefix='PRIME4PLUS'))
        self.sh(src2 / 'install.sh', dest, alsa_dest=alsa)
        for gone in (
            dest / 'ui/qml-cache',
            dest / 'ui/mods-overlay/qml-cache',
            dest / 'cache/browse-v1',
            dest / 'rb-stage/.rb-src-1234',
            dest / 'ui/fx-selector.request',
            dest / 'ui/fx-selector.ack',
            dest / 'ui/fx-selector.ack.tmp',
            dest / 'ui/fx-selector.ready',
        ):
            self.assertFalse(gone.exists(), f'stale artifact survived install: {gone}')
        cleaned = (dest / 'ui/settings.conf').read_text()
        for keep in ('# user settings', 'lang=zh-Hans', 'pioneer_fx=spiral', 'fan_mode=cool',
                     'perf_profile=performance', 'led_brightness=80'):
            self.assertIn(keep, cleaned)
        for drop in ('color_fx_slot=reverb', 'four_deck_waveform', 'four_deck_role',
                     'phono_a', 'mixstream_fx', 'corrupt_line_without_equals'):
            self.assertNotIn(drop, cleaned)
        self.assertNotIn('\x00', cleaned)

        # Same-version reinstall STILL wipes qml-cache / browse-v1 / fx-selector temp files AND sanitizes settings.conf.
        (dest / 'ui/qml-cache').mkdir(parents=True)
        (dest / 'ui/qml-cache/stale2.qmlc').write_bytes(b'y' * 256)
        (dest / 'ui/fx-selector.request').write_text('stale\n')
        (dest / 'ui/settings.conf').write_bytes(
            b'lang=en\ncolor_fx_slot=reverb\nphono_a=1\nled_brightness=70\x00\n'
        )
        self.sh(src2 / 'install.sh', dest, alsa_dest=alsa)
        self.assertFalse((dest / 'ui/qml-cache').exists())
        self.assertFalse((dest / 'ui/fx-selector.request').exists())
        cleaned2 = (dest / 'ui/settings.conf').read_text()
        self.assertIn('lang=en', cleaned2)
        self.assertIn('led_brightness=70', cleaned2)
        self.assertNotIn('color_fx_slot=reverb', cleaned2)
        self.assertNotIn('phono_a=1', cleaned2)
        self.assertNotIn('\x00', cleaned2)

    def test_safe_mode_boot_skips_and_removes_runtime_ntp_dropin(self):
        src = self.extract(self.build())
        root = self.tmp / 'gen2-safemode-ntp'
        dest = root / 'enginex'
        (dest / 'bundle/bin').mkdir(parents=True)
        (dest / 'ui').mkdir(parents=True)
        (dest / 'state').mkdir(parents=True)
        (dest / 'ui/safe-mode').write_text('crash-loop\n')
        guard = dest / 'bundle/bin/engine-ui-guard'
        guard.write_text('#!/bin/sh\nexit 0\n')
        guard.chmod(0o755)
        run_dir = self.tmp / 'run-safemode-ntp'
        (run_dir / 'systemd/timesyncd.conf.d').mkdir(parents=True)
        stale_ntp = run_dir / 'systemd/timesyncd.conf.d/10-enginex-ntp.conf'
        stale_ntp.write_text('[Time]\nNTP=ntp.aliyun.com\n')
        ba = self.tmp / 'boot-activate-safemode-ntp.sh'
        ba.write_text((src / 'boot-activate.sh').read_text().replace('/run/', str(run_dir) + '/'))
        env = dict(self.env, ENGINEX_CUSTOM=str(dest), ENGINEX_PID1_COMM=str(self.pid1_systemd()),
                   ENGINEX_ROOT_SSH_DIR=str(root / 'root-ssh'),
                   ENGINEX_STREAMING_ACCOUNTS=str(root / 'StreamingAccounts.json'),
                   ENGINEX_CONFIG_DIR=str(root / '.config'),
                   ENGINEX_TIMESYNC_LIB_DIR=str(root / 'timesync'),
                   ENGINEX_PRODUCT_CODE_FILE=str(self.tmp / 'no-product-code'),
                   ENGINEX_TZ_NEWER_MARKER=str(run_dir / 'tz-newer'))
        self.host_commands.write_text('')
        res = subprocess.run(['sh', str(ba)], env=env, capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertFalse(stale_ntp.exists(), 'safe-mode boot must remove stale 10-enginex-ntp.conf')
        self.assertIn('restart --no-block systemd-timesyncd.service', self.host_commands.read_text())
        self.host_commands.write_text('')

    def test_convert_mounted_case_insensitive_pioneer_and_generated_export_heal(self):
        src = self.extract(self.build())
        root = self.tmp / 'gen2-case-pioneer'
        dest = root / 'enginex'
        (dest / 'bundle/bin').mkdir(parents=True)
        (dest / 'state').mkdir()
        calls = self.tmp / 'rb-case.calls'
        bridge = dest / 'bundle/bin/rb-bridge'
        bridge.write_text(f'#!/bin/sh\necho "$*" >> {calls}\n')
        bridge.chmod(0o755)
        gcalls = self.tmp / 'guard-case.calls'
        guardian = dest / 'bundle/bin/engine-guardian'
        guardian.write_text(f'#!/bin/sh\necho "$*" >> {gcalls}\n')
        guardian.chmod(0o755)

        media = self.tmp / 'media-case'
        # 1. Lowercase pioneer/ with real exportLibrary.db -> rb-bridge runs, engine-guardian skipped.
        (media / 'LOWER_RB/pioneer/RekordBox').mkdir(parents=True)
        (media / 'LOWER_RB/pioneer/RekordBox/exportLibrary.db').write_bytes(b'db')
        (media / 'LOWER_RB/Engine Library/Database2').mkdir(parents=True)
        (media / 'LOWER_RB/Engine Library/Database2/m.db').write_bytes(b'')
        # 2. Settings-only Pioneer/ dir + Engine Library -> engine-guardian MUST heal.
        (media / 'SETTINGS_ONLY/Pioneer/Setting').mkdir(parents=True)
        (media / 'SETTINGS_ONLY/Pioneer/Setting/DEVSETTING.DAT').write_bytes(b'cfg')
        (media / 'SETTINGS_ONLY/Engine Library/Database2').mkdir(parents=True)
        (media / 'SETTINGS_ONLY/Engine Library/Database2/m.db').write_bytes(b'')
        # 3. EngineX .enginex-generated CDJ-link export.pdb + Engine Library -> engine-guardian MUST heal.
        (media / 'GEN_EXPORT/PIONEER/rekordbox').mkdir(parents=True)
        pdb = media / 'GEN_EXPORT/PIONEER/rekordbox/export.pdb'
        pdb.write_bytes(b'generated-pdb-data')
        st = pdb.stat()
        (pdb.parent / '.enginex-generated').write_text(f'{st.st_size}:{st.st_mtime_ns}')
        (media / 'GEN_EXPORT/Engine Library/Database2').mkdir(parents=True)
        (media / 'GEN_EXPORT/Engine Library/Database2/m.db').write_bytes(b'')
        # 4. Hidden .pioneer/rekordbox/export.pdb (even with .enginex-generated) -> treated as real RB, skip heal.
        (media / 'HIDDEN_RB/.pioneer/rekordbox').mkdir(parents=True)
        hpdb = media / 'HIDDEN_RB/.pioneer/rekordbox/export.pdb'
        hpdb.write_bytes(b'real-hidden-pdb')
        hst = hpdb.stat()
        (hpdb.parent / '.enginex-generated').write_text(f'{hst.st_size}:{hst.st_mtime_ns}')
        (media / 'HIDDEN_RB/Engine Library/Database2').mkdir(parents=True)
        (media / 'HIDDEN_RB/Engine Library/Database2/m.db').write_bytes(b'')

        run_dir = self.tmp / 'run-case'
        run_dir.mkdir(parents=True)
        ba = self.tmp / 'boot-activate-case.sh'
        ba.write_text((src / 'boot-activate.sh').read_text().replace('/run/', str(run_dir) + '/'))
        env = dict(self.env, ENGINEX_CUSTOM=str(dest), ENGINEX_MEDIA_ROOT=str(media),
                   ENGINEX_CONVERT_MARK=str(run_dir / 'boot-converted'))
        res = subprocess.run(['sh', str(ba), '--convert-mounted'], env=env, capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr)
        rb_mounts = set(calls.read_text().splitlines())
        self.assertIn(f'--mount-path {media}/LOWER_RB', rb_mounts)
        self.assertIn(f'--mount-path {media}/HIDDEN_RB', rb_mounts)
        healed = set(gcalls.read_text().splitlines())
        self.assertEqual(healed, {
            f'--heal-mount {media}/SETTINGS_ONLY --fix-mp3-grids --timeout 5s',
            f'--heal-mount {media}/GEN_EXPORT --fix-mp3-grids --timeout 5s',
        })

    def test_enospc_run_dir_safe_mode_honored_across_boot_activate(self):
        """Round 3 P1 #3: ENGINEX_GUARD_RUN_DIR/safe-mode (without $dest/ui/safe-mode) must gate
        convert_mounted, NTP drop-in removal, StreamingAccounts.json seeding, and engine.service restart."""
        src = self.extract(self.build())
        root = self.tmp / 'gen2-enospc-safemode'
        dest = root / 'enginex'
        (dest / 'bundle/bin').mkdir(parents=True)
        (dest / 'ui').mkdir(parents=True)
        (dest / 'state').mkdir(parents=True)

        # Safe-mode exists ONLY in ENGINEX_GUARD_RUN_DIR (ENOSPC on /data), NOT in $dest/ui/safe-mode.
        guard_run = root / 'guard-run'
        guard_run.mkdir(parents=True)
        (guard_run / 'safe-mode').write_text('ui-ready-timeout\n')

        rb_calls = root / 'rb.calls'
        g_calls = root / 'guardian.calls'
        guard_calls = root / 'ui-guard.calls'
        for name, logf in (('rb-bridge', rb_calls), ('engine-guardian', g_calls), ('engine-ui-guard', guard_calls)):
            p = dest / 'bundle/bin' / name
            p.write_text(f'#!/bin/sh\necho "$*" >> "{logf}"\n')
            p.chmod(0o755)

        media = root / 'media'
        (media / 'USB1/PIONEER/rekordbox').mkdir(parents=True)
        (media / 'USB1/PIONEER/rekordbox/export.pdb').write_bytes(b'pdb')
        (media / 'USB2/Engine Library/Database2').mkdir(parents=True)
        (media / 'USB2/Engine Library/Database2/m.db').write_bytes(b'm')

        accounts = root / 'StreamingAccounts.json'
        accounts.write_text('{}\n')

        run_dir = self.tmp / 'run-enospc-safemode'
        (run_dir / 'systemd/timesyncd.conf.d').mkdir(parents=True)
        stale_ntp = run_dir / 'systemd/timesyncd.conf.d/10-enginex-ntp.conf'
        stale_ntp.write_text('[Time]\nNTP=ntp.aliyun.com\n')

        ba = self.tmp / 'boot-activate-enospc-safemode.sh'
        ba.write_text((src / 'boot-activate.sh').read_text().replace('/run/', str(run_dir) + '/'))
        env = dict(
            self.env,
            ENGINEX_CUSTOM=str(dest),
            ENGINEX_GUARD_RUN_DIR=str(guard_run),
            ENGINEX_MEDIA_ROOT=str(media),
            ENGINEX_CONVERT_MARK=str(run_dir / 'boot-converted'),
            ENGINEX_PID1_COMM=str(self.pid1_systemd()),
            ENGINEX_ROOT_SSH_DIR=str(root / 'root-ssh'),
            ENGINEX_STREAMING_ACCOUNTS=str(accounts),
            ENGINEX_CONFIG_DIR=str(root / '.config'),
            ENGINEX_TIMESYNC_LIB_DIR=str(root / 'timesync'),
            ENGINEX_PRODUCT_CODE_FILE=str(self.tmp / 'no-product-code'),
            ENGINEX_TZ_NEWER_MARKER=str(run_dir / 'tz-newer'),
        )

        # 1. --convert-mounted must skip rb-bridge and engine-guardian.
        res_cm = subprocess.run(['sh', str(ba), '--convert-mounted'], env=env, capture_output=True, text=True)
        self.assertEqual(res_cm.returncode, 0, res_cm.stderr)
        self.assertFalse(rb_calls.exists(), 'convert_mounted ran rb-bridge during ENOSPC safe-mode')
        self.assertFalse(g_calls.exists(), 'convert_mounted ran engine-guardian during ENOSPC safe-mode')

        # 2. Full systemd boot-activate must remove NTP drop-in, leave StreamingAccounts.json untouched,
        #    NOT restart engine.service, and invoke engine-ui-guard pre instead.
        self.host_commands.write_text('')
        res = subprocess.run(['sh', str(ba)], env=env, capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertFalse(stale_ntp.exists(), 'ENOSPC safe-mode must remove stale 10-enginex-ntp.conf')
        self.assertEqual(accounts.read_text(), '{}\n', 'ENOSPC safe-mode must not mutate StreamingAccounts.json')
        cmds = self.host_commands.read_text()
        self.assertIn('restart --no-block systemd-timesyncd.service', cmds)
        self.assertNotIn('restart --no-block engine.service', cmds)
        self.assertNotIn('restart engine.service', cmds)
        self.assertEqual(guard_calls.read_text().splitlines(), ['pre'])
        self.host_commands.write_text('')


if __name__ == '__main__':
    unittest.main()
