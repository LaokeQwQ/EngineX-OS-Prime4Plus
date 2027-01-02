import sys
from pathlib import Path
sys.path.insert(0, str(Path(__file__).resolve().parents[2] / 'tools/az01-packer'))
import legacy_names as legacy
import hashlib
import importlib.util
import io
import json
import os
import platform
import re
import shlex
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



def dynamic_elf64(machine=183):
    """A 64-bit ELF with one PT_INTERP program header: a dynamically linked program."""
    head = bytearray(64)
    head[:6] = b'\x7fELF\x02\x01'
    head[18:20] = machine.to_bytes(2, 'little')
    head[32:40] = (64).to_bytes(8, 'little')
    head[54:56] = (56).to_bytes(2, 'little')
    head[56:58] = (1).to_bytes(2, 'little')
    return bytes(head) + (3).to_bytes(4, 'little') + bytes(52)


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
        # The activator stops the suite processes that pgrep finds with the shell's own kill, which no shim sees:
        # with the machine's pgrep it stopped stream-sync in every other sandbox running there. Find nothing.
        for name in ('pgrep', 'pidof'):
            shim = shim_bin / name
            shim.write_text('#!/bin/sh\nexit 1\n')
            shim.chmod(0o755)
        self.shim_bin = shim_bin
        # boot-activate.sh fails closed without a readable 5.4.0 Engine; hand every test a fake SC LIVE 4 one.
        self.engine_540 = self.tmp / 'Engine-540'
        self.engine_540.write_bytes(fake_engine_build_id('1e672e735deaef5f96f66a89bd0c22fc7942f47a'))
        self.pid1_non_systemd = self.tmp / 'pid1-non-systemd'
        self.pid1_non_systemd.write_text('sh\n')
        self.env = {'PATH': f"{shim_bin}:{os.environ.get('PATH', '/usr/bin:/bin')}",
                    'HOST_COMMAND_LOG': str(self.host_commands),
                    'ENGINEX_ENGINE_BIN': str(self.engine_540),
                    # Keep tests hermetic on a systemd build host. Tests that exercise
                    # systemd explicitly pass pid1_systemd() in their subprocess env.
                    'ENGINEX_PID1_COMM': str(self.pid1_non_systemd)}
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

    def test_generated_scripts_cannot_reach_processes_of_the_machine(self):
        """A run of this file stopped stream-sync in other sandboxes of the build host (12-22)."""
        for name in ('pgrep', 'pidof', 'pkill', 'killall', 'systemctl'):
            found = subprocess.run(['sh', '-c', 'command -v ' + name], env=self.env, capture_output=True, text=True)
            self.assertEqual(found.stdout.strip(), str(self.shim_bin / name))
        src = self.extract(self.build())
        for script, kills in (('boot-activate.sh', 1), ('install.sh', 0), ('uninstall.sh', 0)):
            # The one kill stops what pgrep found. Another one here needs a look at how it finds its process.
            self.assertEqual(len(re.findall(r'\bkill (?!-0 )["$-]', (src / script).read_text())), kills, script)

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
        boot = (src / 'boot-activate.sh').read_text()
        self.assertIn('noblock="$noblock systemd-timesyncd.service"', boot)
        self.assertIn('systemctl restart --no-block $noblock', boot)
        self.assertIn('/run/systemd/timesyncd.conf.d/10-enginex-ntp.conf', (src / 'uninstall.sh').read_text())
        self.assertTrue((src / '99-enginex.conf').exists())
        self.assertTrue((src / 'host-install-userdata.py').exists())
        self.assertTrue((src / 'legacy_names.py').exists())
        self.assertEqual((src / 'legacy_names.py').stat().st_mode & 0o777, 0o644)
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
    def test_lklfuse_is_built_once_and_kept_by_everything_it_is_made_of(self):
        """The same Linux tree was fetched and built again for every release. A damaged copy, other sources or another compiler build anew."""
        script = Path(__file__).resolve().parents[2] / 'prototypes/hfs-lkl/build_lklfuse.sh'
        tools, log = self.tmp / 'cross', self.tmp / 'git-was-asked'
        tools.mkdir()
        for name, body in {'fake-gcc': 'echo "gcc ${FAKE_GCC:-14.2}"', 'fake-ld': 'echo "ld 2.44"', 'git': 'echo "$*" >> "$GIT_LOG"; exit 99',
                           'fake-readelf': '[ "$1" = -h ] && echo "  Machine:   ARM"; exit 0'}.items():
            (tools / name).write_text('#!/bin/sh\n' + body + '\n')
            (tools / name).chmod(0o755)
        env = dict(os.environ, PATH='%s:%s' % (tools, os.environ['PATH']), CROSS_COMPILE='fake-', GIT_LOG=str(log), HOME=str(self.tmp),
                   LKLFUSE_CACHE=str(self.tmp / 'kept'), BUILD_ROOT=str(self.tmp / 'build'), OUTPUT_ROOT=str(self.tmp / 'lkl-out'))
        run = lambda what, **more: subprocess.run(['bash', str(script), what], env=dict(env, **more), capture_output=True, text=True)
        key = run('key').stdout.strip()
        self.assertRegex(key, r'^[0-9a-f]{16}$')
        self.assertEqual(len({key, run('key', LKL_REF='another').stdout, run('key', FAKE_GCC='15').stdout, run('key', LIBFUSE_REF='x').stdout}), 4)
        kept = self.tmp / 'kept' / key
        kept.mkdir(parents=True)
        (kept / 'lklfuse').write_bytes(b'the program')
        (kept / 'lklfuse').chmod(0o755)
        (kept / 'SHA256SUMS').write_text(hashlib.sha256(b'the program').hexdigest() + '  lklfuse\n')
        r = run('all')
        self.assertEqual((r.returncode, log.exists()), (0, False), r.stderr)
        self.assertEqual((self.tmp / 'lkl-out/bin/lklfuse').read_bytes(), b'the program')
        for why, more in (('other sources', {'LKL_REF': 'another'}), ('a damaged copy', {})):
            if not more:
                (kept / 'lklfuse').write_bytes(b'the progra')
            self.assertNotEqual(run('all', **more).returncode, 0, why)
            self.assertTrue(log.exists(), why)
            log.unlink()

    def test_lklfuse_from_sources_that_lay_there_is_not_kept(self):
        """fetch takes a tree that is there as it is, whatever it holds: such a program must not go into later releases."""
        script = Path(__file__).resolve().parents[2] / 'prototypes/hfs-lkl/build_lklfuse.sh'
        tools = self.tmp / 'cross'
        tools.mkdir()
        for name, body in {
            'fake-gcc': 'echo gcc', 'fake-ld': 'echo ld', 'fake-strip': ':', 'fake-readelf': '[ "$1" = -h ] && echo "  Machine:   ARM"; exit 0',
            'git': 'for x; do last=$x; done; case " $* " in *" clone "*|*" init "*) mkdir -p "$last/.git" ;; esac',
            'flock': ':', 'meson': ':', 'ninja': 'mkdir -p "$BUILD_ROOT/sysroot-armhf/lib" "$BUILD_ROOT/sysroot-armhf/include/fuse3"; : > "$BUILD_ROOT/sysroot-armhf/lib/libfuse3.a"; : > "$BUILD_ROOT/sysroot-armhf/include/fuse3/fuse.h"',
            'make': 'echo program > "$BUILD_ROOT/out-lkl/tools/lkl/lklfuse"; chmod 755 "$BUILD_ROOT/out-lkl/tools/lkl/lklfuse"',
        }.items():
            (tools / name).write_text('#!/bin/sh\n' + body + '\n')
            (tools / name).chmod(0o755)
        for there, kept in ((False, 1), (True, 0)):
            work = self.tmp / ('there' if there else 'empty')
            if there:
                (work / 'build/src/lkl-linux/.git').mkdir(parents=True)
            env = dict(os.environ, PATH='%s:%s' % (tools, os.environ['PATH']), CROSS_COMPILE='fake-', HOME=str(self.tmp),
                       LKLFUSE_CACHE=str(work / 'kept'), BUILD_ROOT=str(work / 'build'), OUTPUT_ROOT=str(work / 'out'))
            r = subprocess.run(['bash', str(script), 'all'], env=env, capture_output=True, text=True)
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual((work / 'out/bin/lklfuse').read_text(), 'program\n')
            self.assertEqual(len(list(work.glob('kept/*/SHA256SUMS'))), kept, r.stderr)

    def test_apfs_fuse_is_packaged_for_every_gen2_model(self):
        """Read-only APFS: the edisksd hook runs bin/apfs-fuse on 32-bit Gen-2; AZ04 kernels have no FUSE."""
        def elf(machine, cls, dynamic):
            ehsize, phsize = (52, 32) if cls == 1 else (64, 56)
            hdr = bytearray(ehsize + phsize)
            hdr[0:4], hdr[4], hdr[5], hdr[6] = b'\x7fELF', cls, 1, 1
            hdr[16:18] = (2).to_bytes(2, 'little')
            hdr[18:20] = machine.to_bytes(2, 'little')
            if cls == 1:
                hdr[28:32] = ehsize.to_bytes(4, 'little'); hdr[42:44] = phsize.to_bytes(2, 'little'); hdr[44:46] = (1).to_bytes(2, 'little')
            else:
                hdr[32:40] = ehsize.to_bytes(8, 'little'); hdr[54:56] = phsize.to_bytes(2, 'little'); hdr[56:58] = (1).to_bytes(2, 'little')
            hdr[ehsize:ehsize + 4] = (3 if dynamic else 1).to_bytes(4, 'little')  # PT_INTERP vs PT_LOAD
            return bytes(hdr)

        apfs32 = self.tmp / 'apfs-fuse'
        apfs32.write_bytes(elf(bdb.EM_ARM, 1, False))
        for prefix in ('SCLIVE4', 'SCLIVE2', 'PRIME4PLUS', 'PRIMEGOPLUS', 'MIXSTREAMPROPLUS', 'MIXSTREAMPROGO'):
            with self.subTest(prefix=prefix):
                src = self.extract(self.build(f'out-apfs-{prefix}', prefix=prefix))
                self.assertEqual((src / 'bin/apfs-fuse').read_bytes(), apfs32.read_bytes())
                self.assertTrue((src / 'bin/apfs-fuse').stat().st_mode & 0o100)
                self.assertIn('bin/apfs-fuse', (src / 'SHA256SUMS').read_text())
        # The hook looks for it at <bundle>/bin/apfs-fuse.
        hook_c = (bdb.Path(__file__).resolve().parents[1] / 'edisksd-hook/edisksd_hook.c').read_text()
        self.assertIn('"/data/enginex/bundle/bin/apfs-fuse"', hook_c)
        self.assertIn('dest=${ENGINEX_CUSTOM:-/data/enginex}', bdb.INSTALL)
        self.assertIn('for sf_src in bin/* lib/*', bdb.INSTALL)  # extraction stages members one by one
        self.assertIn('cmp_file', bdb.INSTALL)

        h64_dir = self.tmp / 'h64-apfs'
        h64_dir.mkdir()
        suite64, hook64 = h64_dir / 'suite64', h64_dir / 'libengine-ui-hook.so'
        suite64.write_bytes(fake_elf(bdb.EM_AARCH64, b'suite'))
        hook64.write_bytes(fake_elf(bdb.EM_AARCH64, b'hook'))
        apfs64 = h64_dir / 'apfs-fuse'
        apfs64.write_bytes(elf(bdb.EM_AARCH64, 2, False))
        # AZ04 ignores one next to --hook and refuses an explicit one: its kernel has no FUSE.
        for prefix in ('PRIME4G2', 'SYSTEMONE'):
            with self.subTest(prefix=prefix):
                src = self.extract(self.build(f'out-apfs64-{prefix}', prefix=prefix, suite=suite64, hook=hook64))
                self.assertFalse((src / 'bin/apfs-fuse').exists())
                with self.assertRaises(SystemExit):
                    self.build(f'out-apfs64-explicit-{prefix}', prefix=prefix, suite=suite64, hook=hook64, apfs_fuse=apfs64)
        # Wrong architecture, a dynamic binary, or no edisksd hook to run it are refused.
        with self.assertRaises(SystemExit):
            self.build('out-apfs-a64-on-sclive', prefix='SCLIVE4', apfs_fuse=apfs64)
        dyn = self.tmp / 'apfs-dyn'
        dyn.write_bytes(elf(bdb.EM_ARM, 1, True))
        with self.assertRaises(SystemExit):
            self.build('out-apfs-dyn', prefix='SCLIVE4', apfs_fuse=dyn)
        with self.assertRaises(SystemExit):
            self.build('out-apfs-nohook', prefix='SCLIVE4', apfs_fuse=apfs32, no_edisksd_hook=True)
        # build-release.sh gives the Gen-1 armhf build to the 32-bit Gen-2 bundles; AZ04 kernels have no FUSE.
        release_sh = (bdb.Path(__file__).resolve().parent / 'build-release.sh').read_text()
        armhf_line = next(l for l in release_sh.splitlines() if '--require-lklfuse' in l)
        self.assertIn('--apfs-fuse "$APFS_FUSE_PATH"', armhf_line)
        az04_line = next(l for l in release_sh.splitlines() if 'hooks64/libengine-ui-hook.so' in l and '--ui-packs' in l)
        self.assertNotIn('--apfs-fuse', az04_line)
        # Without one next to --hook (or given), the bundle has none, as before.
        apfs32.unlink()
        src = self.extract(self.build('out-apfs-none', prefix='SCLIVE4'))
        self.assertFalse((src / 'bin/apfs-fuse').exists())

    def test_az04_apfs_shadow_is_packaged_only_for_az04_and_only_on_request(self):
        h64_dir = self.tmp / 'h64-shadow'
        h64_dir.mkdir()
        suite64, hook64, ehook64 = h64_dir / 'suite64', h64_dir / 'libengine-ui-hook.so', h64_dir / 'libedisksd-hook.so'
        suite64.write_bytes(fake_elf(bdb.EM_AARCH64, b'suite'))
        hook64.write_bytes(fake_elf(bdb.EM_AARCH64, b'hook'))
        ehook64.write_bytes(fake_elf(bdb.EM_AARCH64, b'ehook'))
        shadow = self.tmp / 'apfs-shadow'
        shadow.write_bytes(fake_elf(bdb.EM_AARCH64, b'shadow'))
        for prefix in ('PRIME4G2', 'SYSTEMONE'):
            with self.subTest(prefix=prefix):
                src = self.extract(self.build(f'out-shadow-{prefix}', prefix=prefix, suite=suite64, hook=hook64, apfs_shadow=shadow))
                self.assertEqual((src / 'bin/apfs-shadow').read_bytes(), shadow.read_bytes())
                self.assertTrue((src / 'bin/apfs-shadow').stat().st_mode & 0o100)
                self.assertIn('bin/apfs-shadow', (src / 'SHA256SUMS').read_text())
                # without the driver the bundle has none: the hook then leaves APFS to the stock mount
                plain = self.extract(self.build(f'out-noshadow-{prefix}', prefix=prefix, suite=suite64, hook=hook64))
                self.assertFalse((plain / 'bin/apfs-shadow').exists())
        # The armhf models use apfs-fuse: an explicit --apfs-shadow is refused, one next to --hook is ignored.
        with self.assertRaises(SystemExit):
            self.build('out-shadow-armhf', prefix='SCLIVE4', apfs_shadow=shadow)
        (self.tmp / 'libedisksd-hook.so').write_bytes(fake_elf(bdb.EM_ARM, b'ehook'))
        self.assertFalse((self.extract(self.build('out-shadow-armhf-ignored', prefix='SCLIVE4')) / 'bin/apfs-shadow').exists())
        (self.tmp / 'libedisksd-hook.so').unlink()
        # Wrong architecture, a dynamic binary and a bundle without the edisksd hook are refused.
        shadow.write_bytes(fake_elf(bdb.EM_ARM, b'shadow'))
        with self.assertRaises(SystemExit):
            self.build('out-shadow-arch', prefix='PRIME4G2', suite=suite64, hook=hook64, apfs_shadow=shadow)
        shadow.write_bytes(dynamic_elf64())
        with self.assertRaises(SystemExit):
            self.build('out-shadow-dyn', prefix='PRIME4G2', suite=suite64, hook=hook64, apfs_shadow=shadow)
        shadow.write_bytes(fake_elf(bdb.EM_AARCH64, b'shadow'))
        ehook64.unlink()
        with self.assertRaises(SystemExit):
            self.build('out-shadow-nohook', prefix='PRIME4G2', suite=suite64, hook=hook64, apfs_shadow=shadow)
        # build-release.sh builds and packages apfs-shadow on the AZ04 line only (off by default at runtime).
        release_sh = (bdb.Path(__file__).resolve().parent / 'build-release.sh').read_text()
        self.assertIn('./cmd/apfs-shadow', release_sh)
        az04_line = next(l for l in release_sh.splitlines() if '--hook "$WORK/hooks64/libengine-ui-hook.so"' in l)
        armhf_line = next(l for l in release_sh.splitlines() if '--hook "$WORK/hooks32/libengine-ui-hook.so"' in l)
        self.assertIn('$APFS_SHADOW_ARG', az04_line)
        self.assertNotIn('APFS_SHADOW', armhf_line)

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

    def test_avdec_is_packaged_for_every_gen2_model(self):
        # All-format streaming analysis runs bin/enginex-avdec next to the suite (tools/avdec).
        dec = self.tmp / 'enginex-avdec'
        dec.write_bytes(fake_elf(bdb.EM_ARM, b'avdec'))
        for prefix in ('SCLIVE4', 'SCLIVE2', 'PRIME4PLUS', 'PRIMEGOPLUS', 'MIXSTREAMPROPLUS', 'MIXSTREAMPROGO'):
            with self.subTest(prefix=prefix):
                src = self.extract(self.build(f'out-avdec-{prefix}', prefix=prefix))
                self.assertEqual((src / 'bin/enginex-avdec').read_bytes(), dec.read_bytes())
                self.assertTrue((src / 'bin/enginex-avdec').stat().st_mode & 0o100)
                self.assertIn('bin/enginex-avdec', (src / 'SHA256SUMS').read_text())
        h64_dir = self.tmp / 'h64-avdec'
        h64_dir.mkdir()
        suite64, hook64 = h64_dir / 'suite64', h64_dir / 'libengine-ui-hook.so'
        suite64.write_bytes(fake_elf(bdb.EM_AARCH64, b'suite'))
        hook64.write_bytes(fake_elf(bdb.EM_AARCH64, b'hook'))
        (h64_dir / 'enginex-avdec').write_bytes(fake_elf(bdb.EM_AARCH64, b'avdec64'))
        for prefix in ('PRIME4G2', 'SYSTEMONE'):
            with self.subTest(prefix=prefix):
                src = self.extract(self.build(f'out-avdec-{prefix}', prefix=prefix, suite=suite64, hook=hook64))
                self.assertEqual((src / 'bin/enginex-avdec').read_bytes(), (h64_dir / 'enginex-avdec').read_bytes())
        with self.assertRaises(SystemExit):
            self.build('out-avdec-wrong', prefix='PRIME4G2', suite=suite64, hook=hook64, avdec=dec)
        with self.assertRaises(SystemExit):
            self.build('out-avdec-missing', prefix='SCLIVE4', avdec=self.tmp / 'nonexistent')
        release_sh = (bdb.Path(__file__).resolve().parent / 'build-release.sh').read_text()
        self.assertIn('--avdec "$WORK/hooks32/enginex-avdec"', release_sh)
        self.assertIn('--avdec "$WORK/hooks64/enginex-avdec"', release_sh)
        self.assertIn('"$STAGE/usr/local/lib/enginex/enginex-avdec"', release_sh)

    def test_avdec_stereo_modes_ship_in_every_avdec_build(self):
        """Track Gain on Load measures loudness on the stereo mix (--stereo, --framed-stereo). Every avdec that ships (Gen-1
        rootfs, Gen-2 armhf bundle, AZ04 bundle) is built from the one source by tools/avdec/build.sh, so the modes are in all of
        them; fails if a build path stops using that source, or the source loses a mode the analyzer asks for."""
        root = bdb.Path(__file__).resolve().parents[2]
        src = (root / 'tools/avdec/enginex-avdec.c').read_text()
        for mode in ('--stereo', '--framed-stereo', '--framed'):
            self.assertIn('"%s"' % mode, src)
        build_sh = (root / 'tools/avdec/build.sh').read_text()
        self.assertIn('-o "$out" enginex-avdec.c', build_sh)
        release_sh = (bdb.Path(__file__).resolve().parent / 'build-release.sh').read_text()
        self.assertEqual(release_sh.count('sh tools/avdec/build.sh'), 2)     # armhf once (Gen-1 and Gen-2 armhf), aarch64 once (AZ04)
        self.assertIn('OUT=$WORK/enginex-avdec sh tools/avdec/build.sh', release_sh)
        self.assertIn('OUT=$WORK/hooks64/enginex-avdec sh tools/avdec/build.sh', release_sh)
        self.assertIn('cp "$WORK/enginex-avdec" "$WORK/hooks32/enginex-avdec"', release_sh)   # the armhf one is the Gen-2 armhf bundle's too
        analyzer = (root / 'pkg/analyzer/avdec.go').read_text()
        self.assertIn('"--framed-stereo"', analyzer)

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
        # The image says of which release it is, with two digits (discussion 554); the bundle inside keeps its name.
        self.assertEqual(Path(r['image']).name, 'SCLIVE4-5.3.0.1.1-EngineX-OS-Denon-SC-LIVE-4-JP21-r02-Update.img')
        self.assertEqual(Path(self.build(out='r12', release_tag='v5.3.0.1.1-r12')['image']).name,
                         'SCLIVE4-5.3.0.1.1-EngineX-OS-Denon-SC-LIVE-4-JP21-r12-Update.img')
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

    def test_prime4plus_fallback_card_is_installed_on_device_and_offline(self):
        r = self.build(prefix='PRIME4PLUS')
        src = self.extract(r)
        card = (HERE.parents[1] / 'tools/ui-mod/icons/splash/clips/prime4plus-boot-error.mp4').read_bytes()
        digest = hashlib.sha256(card).hexdigest()
        self.assertIn(f"{digest}  boot-error.mp4\n", (src / 'SHA256SUMS').read_text())
        self.assertIn('engine-ui-guard" stock-card', (src / 'boot-activate.sh').read_text())
        dest = self.tmp / 'data/enginex'
        self.sh(src / 'install.sh', dest, alsa_dest=self.tmp / 'data/system/var/overlay/lib/alsa/conf.d')
        self.assertEqual(hashlib.sha256((dest / 'bundle/boot-error.mp4').read_bytes()).hexdigest(), digest)
        for tool in ('debugfs', 'mkfs.ext4'):
            if not shutil.which(tool):
                self.skipTest(f'{tool} not installed on this host')
        img = self.tmp / 'userdata.img'
        with img.open('wb') as f:
            f.truncate(32 << 20)
        subprocess.run(['mkfs.ext4', '-F', str(img)], check=True, capture_output=True)
        spec = importlib.util.spec_from_file_location('host_install_userdata', HERE / 'host-install-userdata.py')
        host = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(host)
        host.inject(img, r['bundle'])
        data = subprocess.run(['debugfs', '-R', 'cat /enginex/bundle/boot-error.mp4', str(img)],
                              check=True, capture_output=True).stdout
        self.assertEqual(hashlib.sha256(data).hexdigest(), digest)

    def test_prime4plus_release_helpers_and_usb_audio(self):
        source = HERE.parents[1] / 'rootfs-overlay/usr/sbin/enginex-usb-audio'
        original = self.extract(self.build(prefix='PRIME4PLUS'))
        self.assertEqual((original / 'bin/enginex-usb-audio').read_bytes(), source.read_bytes())
        generic = self.extract(self.build(out='generic'))
        self.assertFalse((generic / 'bin/enginex-usb-audio').exists())
        self.assertFalse((generic / 'boot-error.mp4').exists())
        with self.assertRaisesRegex(SystemExit, 'only supported for PRIME4PLUS'):
            self.build(out='other-model', usb_audio=source)
        with self.assertRaisesRegex(SystemExit, 'missing or empty enginex-usb-audio'):
            self.build(out='no-usb', prefix='PRIME4PLUS', usb_audio=self.tmp / 'missing')

        script = self.tmp / 'usb audio'
        script.write_bytes(b'#!/bin/sh\nexit 0\n')
        args = [sys.executable, '-I', str(HERE / 'build-data-bundle.py'), '5.4.0.5',
                '--suite', str(self.suite), '--hook', str(self.hook), '--prefix', 'PRIME4PLUS',
                '--release-tag', 'v5.4.0.5-r11', '--usb-audio', str(script), '--ui-packs', str(self.ui),
                '--out', str(self.tmp / 'cli')]
        helpers = {'--avdec': 'enginex-avdec', '--dvsd': 'enginex-dvsd',
                   '--bootvid': 'enginex-bootvid', '--fsck-hfsplus': 'fsck.hfsplus'}
        for flag, name in helpers.items():
            path = self.tmp / name
            path.write_bytes(fake_elf(bdb.EM_ARM, name.encode()))
            args.extend([flag, str(path)])
        result = subprocess.run(args, capture_output=True, text=True, env=self.env)
        self.assertEqual(result.returncode, 0, result.stderr)
        src = self.extract(json.loads(result.stdout))
        self.assertEqual((src / 'release-tag').read_text(), 'v5.4.0.5-r11\n')
        self.assertEqual((src / 'bin/enginex-usb-audio').read_bytes(), script.read_bytes())
        boot = (src / 'boot-activate.sh').read_text()
        self.assertNotRegex(boot, r'@[A-Z_]{4,}@')
        self.assertEqual(boot, bdb.boot_activate(prefix='PRIME4PLUS'))
        self.assertIn('AllowedCPUs=2\n', boot)
        self.assertIn('CPUAffinity=2\n', boot)
        self.assertNotIn('CPUAffinity=3\n', boot)
        self.assertEqual(boot.count('--cpu 2'), 2)  # systemd unit and the direct fallback
        syntax = subprocess.run(['sh', '-n', str(src / 'boot-activate.sh')], capture_output=True, text=True)
        self.assertEqual(syntax.returncode, 0, syntax.stderr)
        manifest = (src / 'SHA256SUMS').read_text().splitlines()
        for name in [*helpers.values(), 'enginex-usb-audio']:
            packed = src / 'bin' / name
            self.assertTrue(packed.stat().st_mode & 0o100, name)
            self.assertIn(f'{hashlib.sha256(packed.read_bytes()).hexdigest()}  bin/{name}', manifest)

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
        self.assertIn('ExecStart=-$bin_dir/enginex-sd-highspeed boot', boot)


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

    def test_install_upgrade_clears_stale_qml_cache_markers_and_version_upgrade_mods_overlay(self):
        dest, engine, alsa = self.tmp / 'custom', self.tmp / 'engine', self.tmp / 'alsa'
        src_old = self.extract(self.build(version='5.3.0.5', out='v530'))
        env = {**self.env, 'ENGINEX_CUSTOM': str(dest), 'ENGINEX_ALSA_OVERLAY': str(alsa),
               'ENGINEX_ENGINE_DATA_DIR': str(engine)}
        subprocess.run(['sh', str(src_old / 'install.sh')], env=env, capture_output=True, text=True, check=True)

        for p in (dest / 'ui/qml-cache/stale.qmlc', engine / '.cache/qml/old.qmlc',
                  dest / 'ui/mods-overlay/OldMod.qml', dest / 'ui/fx-selector.request',
                  dest / 'ui/fx-selector.ack', dest / 'ui/.rgb-prune-fp', dest / 'ui/.mp3-guard-fp',
                  dest / 'ui/settings.conf', dest / 'ui-scale.env', dest / 'mods/m/mod.json',
                  dest / 'authorized_keys'):
            p.parent.mkdir(parents=True, exist_ok=True)
            p.write_bytes(b'seed-' + p.name.encode())

        ui_new = self.ui_tar({'packs/a/Main.qml': b'Item { property int v: 2 }', 'icons/x.svg': b'<svg/>'}, name='packs540.tar.gz')
        src_new = self.extract(self.build(version='5.4.0.1', out='v540', ui_packs=ui_new))
        subprocess.run(['sh', str(src_new / 'install.sh')], env=env, capture_output=True, text=True, check=True)

        for stale in (dest / 'ui/qml-cache', engine / '.cache/qml', dest / 'ui/mods-overlay',
                      dest / 'ui/fx-selector.request', dest / 'ui/fx-selector.ack',
                      dest / 'ui/.rgb-prune-fp', dest / 'ui/.mp3-guard-fp'):
            self.assertFalse(stale.exists(), f'{stale} must be cleared on version upgrade (#421)')
        for keep_path in (dest / 'ui/settings.conf', dest / 'ui-scale.env', dest / 'mods/m/mod.json', dest / 'authorized_keys'):
            self.assertEqual(keep_path.read_bytes(), b'seed-' + keep_path.name.encode(), str(keep_path))

        # Same-version reinstall clears qml-cache while preserving mods-overlay.
        for p in (dest / 'ui/qml-cache/stale.qmlc', dest / 'ui/mods-overlay/Compat.qml'):
            p.parent.mkdir(parents=True, exist_ok=True)
            p.write_bytes(b'compat')
        subprocess.run(['sh', str(src_new / 'install.sh')], env=env, capture_output=True, text=True, check=True)
        self.assertFalse((dest / 'ui/qml-cache').exists())
        self.assertTrue((dest / 'ui/mods-overlay/Compat.qml').exists())

    def test_uninstall_keeps_packs_installed_by_someone_else(self):
        src = self.extract(self.build())
        dest = self.tmp / 'custom'
        alsa = self.tmp / 'alsa'
        self.sh(src / 'install.sh', dest, alsa_dest=alsa)
        (dest / 'ui/.pack-id').write_text('image\n')  # the image's prepare unit took over
        self.sh(dest / 'bundle/uninstall.sh', dest, alsa_dest=alsa)
        self.assertTrue((dest / 'ui/packs/a/Main.qml').exists())
        self.assertFalse((dest / 'bundle').exists())

    def run_boot_tidal(self, script, accounts, prelude=''):
        # The real generated account section and its settings guard, without systemd.
        text = script.read_text()
        fragment = text[text.index('# Seed /data/StreamingAccounts.json'):text.index('# #160: record')]
        env = dict(self.env, ENGINEX_STREAMING_ACCOUNTS=str(accounts), ENGINEX_CUSTOM=str(self.tmp))
        shell = 'set -eu\ndest=$ENGINEX_CUSTOM\nsafe_mode() { return 1; }\nhook_off() { return 1; }\n' + prelude + fragment
        subprocess.run(['sh', '-c', shell], env=env, check=True, capture_output=True)

    def test_gen2_boot_tidal_edits_just_one_account(self):
        script = self.extract(self.build()) / 'boot-activate.sh'
        accounts = self.tmp / 'accounts.json'
        other = json.dumps({'provider': 'Other', 'display': 'quote " and } and ,'})
        login = json.dumps({'accessToken': 'real-a'})
        cases = (json.dumps({'Other': other, 'TIDAL': ''}),
                 json.dumps({'Other': login, 'TIDAL': '{}'}),
                 '{"TIDAL":\n   null, "Other": "kept"}',
                 json.dumps({'Other': other}), '{}')
        for doc in cases:
            with self.subTest(document=doc):
                accounts.write_text(doc)
                accounts.chmod(0o600)
                self.run_boot_tidal(script, accounts)
                try:
                    actual = json.loads(accounts.read_text())
                except ValueError:
                    self.fail('invalid top-level account JSON after boot')
                self.assertEqual(json.loads(actual.pop('TIDAL')).get('accessToken'), 'enginex')
                expected = json.loads(doc)
                expected.pop('TIDAL', None)
                self.assertEqual(actual, expected)
                self.assertEqual(accounts.stat().st_mode & 0o777, 0o600)
        for doc in (json.dumps({'TIDAL': login}), json.dumps({'TIDAL': json.dumps({'refreshToken': 'real-r'})}),
                    '{"TIDAL":{"unknown":true}}', '{"TIDAL":null,"TIDAL":""}'):
            with self.subTest(document=doc):
                accounts.write_text(doc)
                self.run_boot_tidal(script, accounts)
                self.assertEqual(accounts.read_text(), doc)

    def test_451_boot_leaves_a_parked_tidal_stand_in_to_the_guard(self):
        """#451: engine-ui-guard parks the stand-in without tokens at a power-off or reboot from the deck
        (ui/.tidal-parked), because the next boot starts the stock Engine first and that Engine would send
        the tokens to TIDAL and sign the account out. boot-activate runs inside that first stock run (the
        ALSA hook) and must not give the tokens back; engine-ui-guard pre does, before the hooked Engine.
        An entry whose tokens a sign-out emptied counts as having none, as in the guard."""
        script = self.extract(self.build()) / 'boot-activate.sh'
        accounts = self.tmp / 'accounts.json'
        compact = lambda o: json.dumps(o, separators=(',', ':'))
        parked = compact({'Beatport': compact({'provider': 'Beatport', 'accessToken': 'real-b'}),
                          'TIDAL': compact({'provider': 'TIDAL', 'providerType': 'TIDAL'})})
        marker = self.tmp / 'ui/.tidal-parked'
        marker.parent.mkdir(parents=True, exist_ok=True)
        marker.touch()
        accounts.write_text(parked)
        self.run_boot_tidal(script, accounts)
        self.assertEqual(accounts.read_text(), parked, 'boot-activate restored the parked stand-in during the stock run')
        self.assertTrue(marker.exists(), 'the marker is the guard\'s to clear')
        marker.unlink()
        for name, tokens in (('empty', {'accessToken': '', 'refreshToken': ''}), ('null', {'accessToken': None, 'refreshToken': None})):
            with self.subTest(emptied=name):
                accounts.write_text(compact({'TIDAL': compact({'provider': 'TIDAL', 'providerType': 'TIDAL', **tokens})}))
                self.run_boot_tidal(script, accounts)
                self.assertEqual(json.loads(json.loads(accounts.read_text())['TIDAL']).get('accessToken'), 'enginex')
        accounts.write_text(parked)  # no marker: a token-less entry is seeded as before
        self.run_boot_tidal(script, accounts)
        self.assertEqual(json.loads(json.loads(accounts.read_text())['TIDAL']).get('accessToken'), 'enginex')

    def test_boot_activate_settings_schema_2_turns_the_old_auto_default_into_official_once(self):
        """clean-state lane: second generation (armhf and AZ04, one boot-activate.sh). 5.3.0.5 to 5.4.0.1 saved
        stems_target=auto, their default, with every save; with it the hook hands Engine's own Stems processor over
        to EngineX's fallback chain. boot-activate turns it into official once (settings schema 2), before the hooked
        Engine, and logs it; an Auto chosen afterwards stays."""
        text = (self.extract(self.build()) / 'boot-activate.sh').read_text()
        fragment = text[text.index('migrate_settings_schema() {'):text.index('# The guard belongs to this invocation')]
        dest = self.tmp / 'schema/enginex'
        ui = dest / 'ui'
        ui.mkdir(parents=True)
        conf = ui / 'settings.conf'
        old = 'lang=en\nstems_target=auto\nplayhead=0.33000001311302185\n'
        conf.write_text(old)
        log_bin = self.tmp / 'logger-bin'
        log_bin.mkdir()
        logged = self.tmp / 'logger.log'
        (log_bin / 'logger').write_text('#!/bin/sh\nprintf "%s\\n" "$*" >> "$LOGGER_LOG"\n')
        (log_bin / 'logger').chmod(0o755)
        env = dict(self.env, ENGINEX_CUSTOM=str(dest), LOGGER_LOG=str(logged), PATH=f"{log_bin}:{self.env['PATH']}")
        run = lambda: subprocess.run(['sh', '-c', 'set -eu\ndest=$ENGINEX_CUSTOM\n' + fragment], env=env,
                                     capture_output=True, text=True, check=True)
        said = 'Stems processing was Auto, the default 5.3.0.5 to 5.4.0.1 saved; now Official (Engine), once (settings schema 2)'
        r = run()
        self.assertEqual(conf.read_text(), old.replace('stems_target=auto', 'stems_target=official'))
        self.assertIn('boot-activate: enginex-settings: ' + said, r.stderr)
        self.assertIn(said, logged.read_text())
        self.assertEqual((ui / '.settings-schema').read_text(), '2\n')
        conf.write_text(old)  # Auto chosen again
        r = run()
        self.assertEqual(conf.read_text(), old)
        self.assertEqual(r.stderr, '')
        (ui / '.settings-schema').unlink()
        conf.write_text(old.replace('auto', 'lan'))
        run()
        self.assertEqual(conf.read_text(), old.replace('auto', 'lan'))

    def test_451_uninstall_removes_a_parked_tidal_stand_in(self):
        """#451: uninstalled while engine-ui-guard had the stand-in parked, the token-less stand-in stayed and
        stock Engine showed an extra TIDAL Profile entry. With the marker it is ours to remove; without the
        marker the same token-less value may be the DJ's own Profile entry and stays."""
        parked = '"TIDAL": "{\\"provider\\":\\"TIDAL\\",\\"providerType\\":\\"TIDAL\\"}"'
        other = '"Beatport": "{\\"provider\\":\\"Beatport\\",\\"accessToken\\":\\"real-b\\"}"'
        text = '{\n    %s,\n    %s\n}\n' % (parked, other)
        src = self.extract(self.build())
        for marked in (True, False):
            with self.subTest(marker=marked):
                root = self.tmp / ('parked-%s' % marked)
                dest, alsa = root / 'enginex', root / 'system/var-lib/alsa/conf.d'
                self.sh(src / 'install.sh', dest, alsa_dest=alsa)
                if marked:
                    (dest / 'ui/.tidal-parked').touch()
                accounts = root / 'StreamingAccounts.json'
                accounts.write_text(text)
                env = {**self.env, 'ENGINEX_CUSTOM': str(dest), 'ENGINEX_ALSA_OVERLAY': str(alsa),
                       'ENGINEX_STREAMING_ACCOUNTS': str(accounts)}
                subprocess.run(['sh', str(dest / 'bundle/uninstall.sh')], env=env, capture_output=True, text=True, check=True)
                if marked:
                    self.assertEqual(set(json.loads(accounts.read_text())), {'Beatport'}, accounts.read_text())
                    self.assertFalse((dest / 'ui/.tidal-parked').exists())
                else:
                    self.assertEqual(accounts.read_text(), text)

    def test_gen2_boot_tidal_short_write_keeps_the_original(self):
        script = self.extract(self.build()) / 'boot-activate.sh'
        accounts = self.tmp / 'accounts.json'
        accounts.write_text('{}')
        self.run_boot_tidal(script, accounts, "printf() { command printf '{'; return 0; }\n")
        self.assertEqual(accounts.read_text(), '{}')
        self.assertEqual(list(self.tmp.glob('accounts.json.tmp*')), [])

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
            'real-prefix': ('{%s,%s}' % (standin.replace('enginex', 'enginex-live'), other), {'TIDAL', 'Beatport'}),
            'split-standin': ('{%s,%s}' % (standin.replace(': ', ':\n '), other), {'Beatport'}),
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
                if name in ('real-login', 'real-prefix', 'no-tidal'):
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
                    (shims / 'cp').write_text('#!/bin/sh\ncase "$FAULT:$1" in copy:-p|metadata:version.txt) exit 17 ;; esac\nexec ' + shutil.which('cp') + ' "$@"\n')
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

    def test_install_extracts_unchanged_members_as_hardlinks(self):
        """The staged generation links an unchanged suite member before the old tree moves.

        The mv shim stops at the old-bundle move, while both names still exist;
        origin/main has no link and fails this assertion.
        """
        first = self.extract(self.build('dedupe-a'))
        dest, alsa = self.tmp / 'dedupe-deck', self.tmp / 'dedupe-alsa'
        self.sh(first / 'install.sh', dest, alsa_dest=alsa)
        second = self.extract(self.build('dedupe-b'))
        marker = self.tmp / 'dedupe-marker'
        failed = self.tmp / 'dedupe-failed'
        real_mv = shutil.which('mv')
        shim_dir = self.tmp / 'dedupe-shim'
        shim_dir.mkdir()
        (shim_dir / 'mv').write_text(
            '#!/bin/sh\n'
            f'case "$1" in {dest}/bundle)\n'
            f'  p=$(find {dest}/.bundle.*/bundle/bin/enginex-suite -type f -print -quit 2>/dev/null)\n'
            f'  if [ -n "$p" ] && [ "$(stat -c %h "$p" 2>/dev/null || echo 0)" -gt 1 ]; then touch {marker}; else touch {failed}; fi\n'
            '  exit 1 ;;\n'
            'esac\n'
            f'exec {real_mv} "$@"\n')
        (shim_dir / 'mv').chmod(0o755)
        env = {**self.env, 'ENGINEX_CUSTOM': str(dest), 'ENGINEX_ALSA_OVERLAY': str(alsa),
               'PATH': str(shim_dir) + ':' + self.env['PATH']}
        res = subprocess.run(['sh', str(second / 'install.sh')], env=env, capture_output=True, text=True)
        self.assertNotEqual(res.returncode, 0)
        self.assertTrue(marker.exists(), res.stderr)
        self.assertFalse(failed.exists(), res.stderr)
        self.assertEqual((dest / 'bundle/version.txt').read_text(), '5.3.0.1.1\n')

    def ui_tar_meta(self, files, name):
        """A UI tarball whose members carry their own (data, mode, mtime)."""
        path = self.tmp / name
        with tarfile.open(path, 'w:gz') as t:
            for n, (data, mode, mtime) in files.items():
                info = tarfile.TarInfo(n)
                info.size, info.mode, info.mtime = len(data), mode, mtime
                t.addfile(info, io.BytesIO(data))
        return path

    def install_pair(self, case, ui_a, ui_b, shims=None, extra_env=None, between=None, **build_b):
        """Install generation A, record its inodes, then run B's install.sh with optional PATH shims."""
        dest, alsa = self.tmp / case, self.tmp / (case + '-alsa')
        self.sh(self.extract(self.build(case + '-a', ui_packs=ui_a)) / 'install.sh', dest, alsa_dest=alsa)
        if between:
            between(dest)
        inodes = {str(q.relative_to(dest)): q.stat().st_ino for q in dest.rglob('*') if q.is_file() and not q.is_symlink()}
        src = self.extract(self.build(case + '-b', **{'version': '5.3.0.2', 'ui_packs': ui_b, **build_b}))
        env = {**self.env, 'ENGINEX_CUSTOM': str(dest), 'ENGINEX_ALSA_OVERLAY': str(alsa), **(extra_env or {})}
        if shims:
            shim_dir = self.tmp / (case + '-shims')
            shim_dir.mkdir()
            for tool, body in shims.items():
                (shim_dir / tool).write_text('#!/bin/sh\n' + body + f'\nexec {shutil.which(tool)} "$@"\n')
                (shim_dir / tool).chmod(0o755)
            env['PATH'] = f"{shim_dir}:{env['PATH']}"
        res = subprocess.run(['sh', str(src / 'install.sh')], env=env, capture_output=True, text=True)
        return dest, inodes, res

    def many_ui(self):
        files = {f'packs/a/f{i:03}.qml': f'Item {{ {i} }}\n'.encode() for i in range(300)}
        files['icons/x.svg'] = b'<svg/>'
        changed = {n: (b'Item { changed }\n' if n.endswith(('0.qml', '5.qml')) else d) for n, d in files.items()}
        return files, changed

    def assert_many_ui(self, dest, inodes, files, changed, linked=True):
        for n, data in changed.items():
            got = dest / 'ui' / n
            self.assertEqual(got.read_bytes(), data, n)
            if not linked:
                continue
            if data == files[n]:
                self.assertEqual(got.stat().st_ino, inodes['ui/' + n], n + ' was rewritten, not linked')
            else:
                self.assertNotEqual(got.stat().st_ino, inodes['ui/' + n], n + ' still the old inode')
        self.assertEqual((dest / 'ui/.pack-version').read_text(), '5.3.0.2\n')

    def test_451_ui_extraction_reads_the_archive_a_bounded_number_of_times(self):
        """#451: the r5 extractor ran tar once or twice per UI member (2,121 on SYSTEM ONE)."""
        files, changed = self.many_ui()
        # With room to spare the pack is one plain extraction (unchanged files are not linked: the old
        # generation is deleted at the commit anyway); short of room it is the chunked link tree.
        for case, env, most in (('whole', {}, 2), ('chunked', {'ENGINEX_UI_CHUNK_BLOCKS': '256'}, 3)):
            with self.subTest(case=case):
                log = self.tmp / f'tar-calls-{case}.log'
                dest, inodes, res = self.install_pair(
                    'tar-' + case, self.ui_tar(files, f'calls-a-{case}.tar.gz'), self.ui_tar(changed, f'calls-b-{case}.tar.gz'),
                    shims={'tar': f'printf "%s\\n" "$*" >> {log}'}, extra_env=env)
                self.assertEqual(res.returncode, 0, res.stderr)
                calls = log.read_text().splitlines()
                # One listing, then one pass for the whole pack, or one per chunk:
                # 301 one-block files make two 256-block chunks.
                self.assertLessEqual(len(calls), most, calls[:6])
                self.assertEqual(any(' -T ' in c for c in calls), case == 'chunked', calls)
                self.assert_many_ui(dest, inodes, files, changed, linked=case == 'chunked')

    def test_451_small_data_extracts_the_ui_in_chunks(self):
        """Without room for the whole pack plus 32 MiB, the extraction goes chunk by chunk."""
        files, changed = self.many_ui()
        log = self.tmp / 'tar-small.log'
        df = 'printf "Filesystem 1024-blocks Used Available Capacity Mounted on\\nscratch 100000 80000 20000 80% /\\n"; exit 0'
        dest, inodes, res = self.install_pair(
            'small', self.ui_tar(files, 'small-a.tar.gz'), self.ui_tar(changed, 'small-b.tar.gz'),
            shims={'tar': f'printf "%s\\n" "$*" >> {log}', 'df': df})
        self.assertEqual(res.returncode, 0, res.stderr)
        calls = log.read_text().splitlines()
        self.assertEqual(sum(' -T ' in c for c in calls), 2, calls)
        self.assert_many_ui(dest, inodes, files, changed)

    def test_451_ui_dedupe_is_exact_across_chunk_boundaries(self):
        """One-block chunks: every file is its own tar pass; links, copies and new files all land right."""
        a = {'packs/a/same.qml': b'same', 'packs/a/gone.qml': b'gone', 'packs/b/edit.qml': b'v1',
             'packs/b/mode.qml': b'mode', 'icons/x.svg': b'<svg/>'}
        b = {'packs/a/same.qml': b'same', 'packs/b/edit.qml': b'v2', 'packs/b/mode.qml': b'mode',
             'packs/c/new.qml': b'new', 'icons/x.svg': b'<svg/>'}
        meta = lambda files, modes={}: {n: (d, modes.get(n, 0o644), 1700000000) for n, d in files.items()}
        dest, inodes, res = self.install_pair(
            'chunks', self.ui_tar_meta(meta(a), 'chunks-a.tar.gz'),
            self.ui_tar_meta(meta(b, {'packs/b/mode.qml': 0o755}), 'chunks-b.tar.gz'),
            extra_env={'ENGINEX_UI_CHUNK_BLOCKS': '1'})
        self.assertEqual(res.returncode, 0, res.stderr)
        ui = dest / 'ui'
        self.assertEqual(sorted(str(q.relative_to(ui)) for q in (ui / 'packs').rglob('*') if q.is_file()),
                         ['packs/a/same.qml', 'packs/b/edit.qml', 'packs/b/mode.qml', 'packs/c/new.qml'])
        for n, data in b.items():
            self.assertEqual((ui / n).read_bytes(), data, n)
        self.assertEqual((ui / 'packs/a/same.qml').stat().st_ino, inodes['ui/packs/a/same.qml'])
        self.assertEqual((ui / 'icons/x.svg').stat().st_ino, inodes['ui/icons/x.svg'])
        # Same bytes, new mode: a fresh file with the archive's mode, never the old inode.
        self.assertNotEqual((ui / 'packs/b/mode.qml').stat().st_ino, inodes['ui/packs/b/mode.qml'])
        self.assertEqual((ui / 'packs/b/mode.qml').stat().st_mode & 0o7777, 0o755)
        self.assertEqual([q.name for q in dest.iterdir() if q.name.startswith(('.bundle.', '.install-'))], [])

    def test_451_failed_link_falls_back_to_a_copy(self):
        """A refused hard link (another filesystem, a link limit) costs space, not the update."""
        log = self.tmp / 'ln-calls.log'
        dest, inodes, res = self.install_pair(
            'no-link', self.ui, self.ui, shims={'ln': f'printf "%s\\n" "$*" >> {log}; exit 1',
                                                'cp': f'case "$1" in -al) printf "cp %s\\n" "$*" >> {log}; exit 1 ;; esac'},
            extra_env={'ENGINEX_UI_CHUNK_BLOCKS': '256'})
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertIn('enginex-suite', log.read_text(), 'no hard link of a bundle member was attempted')
        self.assertIn('cp -al', log.read_text(), 'no UI link tree was attempted')
        self.assertEqual((dest / 'bundle/version.txt').read_text(), '5.3.0.2\n')
        for rel, data in (('bundle/bin/enginex-suite', self.suite_bytes), ('bundle/lib/libengine-ui-hook.so', self.hook_bytes),
                          ('ui/packs/a/Main.qml', b'Item {}'), ('ui/icons/x.svg', b'<svg/>')):
            got = dest / rel
            self.assertEqual(got.read_bytes(), data, rel)
            self.assertNotEqual(got.stat().st_ino, inodes[rel], rel + ' should be a fresh copy')
        self.assertEqual((dest / 'bundle/bin/enginex-suite').stat().st_mode & 0o777, 0o755)

    def test_451_partly_linked_ui_tree_extracts_what_is_missing(self):
        """cp -al that stops halfway: the files it linked stay linked, the rest are extracted."""
        dest, inodes, res = self.install_pair(
            'half-link', self.ui, self.ui,
            shims={'cp': f'case "$1:$2" in -al:*/.bundle.*) ;; -al:*) {shutil.which("cp")} "$@"; find "$3" -name "*.svg" -exec rm -f {{}} +; exit 1 ;; esac'},
            extra_env={'ENGINEX_UI_CHUNK_BLOCKS': '256'})
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertEqual((dest / 'ui/packs/a/Main.qml').stat().st_ino, inodes['ui/packs/a/Main.qml'])
        self.assertNotEqual((dest / 'ui/icons/x.svg').stat().st_ino, inodes['ui/icons/x.svg'])
        self.assertEqual((dest / 'ui/icons/x.svg').read_bytes(), b'<svg/>')

    def test_451_update_with_a_changed_suite_over_an_installed_one(self):
        """Every real update changes enginex-suite; the unchanged hook is linked, the suite copied.

        32e86605c read $? after an if without else (always 0) and failed every such update.
        """
        new_suite = self.tmp / 'enginex-suite-b'
        new_suite.write_bytes(fake_elf(bdb.EM_ARM, b'suite v2'))
        dest, inodes, res = self.install_pair('suite-v2', self.ui, self.ui, suite=new_suite)
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertEqual((dest / 'bundle/bin/enginex-suite').read_bytes(), fake_elf(bdb.EM_ARM, b'suite v2'))
        self.assertEqual((dest / 'bundle/bin/enginex-suite').stat().st_mode & 0o777, 0o755)
        self.assertEqual((dest / 'bundle/lib/libengine-ui-hook.so').stat().st_ino, inodes['bundle/lib/libengine-ui-hook.so'])
        self.assertEqual((dest / 'version.txt').read_text(), '5.3.0.2\n')

    def test_451_ui_link_tree_never_writes_through_installed_symlinks(self):
        """A symlink in the installed UI (file or directory) is replaced by the archive's file, never followed."""
        outside = self.tmp / 'outside'
        (outside / 'dir').mkdir(parents=True)
        (outside / 'Main.qml').write_bytes(b'Item {}')
        (outside / 'dir/x.qml').write_bytes(b'keep me')

        def plant(dest):
            main = dest / 'ui/packs/a/Main.qml'
            main.unlink()
            main.symlink_to(outside / 'Main.qml')
            (dest / 'ui/packs/b').symlink_to(outside / 'dir')
        ui = self.ui_tar({'packs/a/Main.qml': b'Item {}', 'packs/b/x.qml': b'new x', 'icons/x.svg': b'<svg/>'}, 'sym-b.tar.gz')
        for case, env in (('whole', {}), ('linked', {'ENGINEX_UI_CHUNK_BLOCKS': '256'})):
            with self.subTest(case=case):
                dest, _, res = self.install_pair('symlinks-' + case, self.ui, ui, between=plant, extra_env=env)
                self.assertEqual(res.returncode, 0, res.stderr)
                for rel, data in (('packs/a/Main.qml', b'Item {}'), ('packs/b/x.qml', b'new x')):
                    got = dest / 'ui' / rel
                    self.assertFalse(got.is_symlink() or got.parent.is_symlink(), rel)
                    self.assertEqual(got.read_bytes(), data, rel)
                self.assertEqual((outside / 'Main.qml').read_bytes(), b'Item {}')
                self.assertEqual((outside / 'dir/x.qml').read_bytes(), b'keep me')
                self.assertEqual((outside / 'Main.qml').stat().st_nlink, 1)

    def test_451_power_cut_never_publishes_unsynced_files(self):
        """#451: a failed or interrupted SYSTEM ONE update came back as the stock Engine.

        ext4 commits a new file's name within seconds but its data only on writeback, so a power
        cut can leave the rollback copy of the ALSA file, the loader hook, or the new bundle as
        names with no data; the next boot then restores an empty ALSA file or loads an empty hook.
        Each publishing step must come after a sync of what it publishes: the rollback record
        (.install-old), the loader hook the ALSA file is switched to, and the new generation before
        the commit gives up the previous one. 1e4926e27 never syncs.
        """
        log = self.tmp / 'durable.log'
        ui_b = self.ui_tar({'packs/a/Main.qml': b'Item { B }', 'icons/x.svg': b'<svg/>'}, 'durable-b.tar.gz')
        dest, _, res = self.install_pair('durable', self.ui, ui_b, shims={
            'sync': f'echo sync >> {log}',
            'mv': f'echo "mv $*" >> {log}',
            'cp': f'echo "cp $*" >> {log}'})
        self.assertEqual(res.returncode, 0, res.stderr)
        lines = log.read_text().splitlines()

        def first(pred, what):
            for i, line in enumerate(lines):
                if pred(line):
                    return i
            self.fail(f'no {what} in {lines}')
        publish = first(lambda l: l.startswith('mv ') and l.endswith('/.install-old') and '/rollback ' in l, 'rollback publish')
        record = max(i for i, l in enumerate(lines[:publish]) if l.startswith('cp ') and '/rollback/' in l)
        loader = first(lambda l: l.startswith('mv ') and '.libengine-ui-hook.so.new' in l, 'loader publish')
        switch = first(lambda l: l.startswith('mv ') and '.99-enginex.conf.new' in l, 'ALSA switch')
        commit = first(lambda l: l.startswith('mv ') and l.endswith('/.install-done'), 'commit')
        self.assertIn('sync', lines[record + 1:publish], 'rollback record published before it was synced')
        self.assertLess(loader, switch)
        self.assertIn('sync', lines[loader + 1:switch], 'ALSA file switched to a loader hook that was not synced')
        last_write = max(i for i, l in enumerate(lines[:commit]) if l.startswith(('mv ', 'cp ')))
        self.assertIn('sync', lines[last_write + 1:commit], 'committed before the new generation was synced')
        self.assertEqual((dest / 'ui/packs/a/Main.qml').read_bytes(), b'Item { B }')

    def test_451_interrupted_rollback_keeps_a_hook_reachable(self):
        """#451: a failed SYSTEM ONE update came back as the stock Engine.

        A step after the final ALSA write fails (as ENOSPC does), the trap's swap_undo moves the
        new bundle aside, and a power cut or kill lands before the old one is back. On 1e4926e27
        the ALSA file then named <dest>/bundle/lib/libengine-ui-hook.so, which no longer existed:
        Engine loads no hook, boot-activate never runs, the deck is stock. The ALSA file must name
        a hook that exists, and the next boot's swap_undo must bring back generation A.
        """
        root = self.tmp / 'bridge-root'
        data = root / 'data'
        dest, alsa = data / 'enginex', data / 'system/var-lib/alsa/conf.d'
        self.sh(self.extract(self.build('bridge-a')) / 'install.sh', dest, alsa_dest=alsa)
        src = self.extract(self.build('bridge-b', version='5.3.0.2'))
        shims = self.tmp / 'bridge-shims'
        shims.mkdir()
        (shims / 'cp').write_text('#!/bin/sh\ncase "$1:$2" in version.txt:*/ui/.pack-version) echo "No space left on device" >&2; exit 28 ;; esac\n'
                                  f'exec {shutil.which("cp")} "$@"\n')
        (shims / 'mv').write_text('#!/bin/sh\n'
                                  f'if [ "$1" = "{dest}/bundle" ] && [ "$2" = "{dest}/bundle.undo" ]; then\n'
                                  f'    {shutil.which("mv")} "$@"; kill -KILL $PPID; exit 0\n'
                                  'fi\n'
                                  f'exec {shutil.which("mv")} "$@"\n')
        for s in shims.iterdir():
            s.chmod(0o755)
        env = {**self.env, 'ENGINEX_CUSTOM': str(dest), 'ENGINEX_ALSA_OVERLAY': str(alsa), 'PATH': f"{shims}:{self.env['PATH']}"}
        res = subprocess.run(['sh', str(src / 'install.sh')], env=env, capture_output=True, text=True)
        self.assertEqual(res.returncode, -9, res.stderr)
        self.assertFalse((dest / 'bundle').exists(), 'the fault did not land in the rollback gap')

        def hook_named():
            conf = (alsa / '99-enginex.conf').read_text()
            lib = conf.split('lib "', 1)[1].split('"', 1)[0]
            if lib.startswith('/data/enginex/'):
                lib = str(dest) + lib[len('/data/enginex'):]
            return Path(lib)
        lib = hook_named()
        self.assertTrue(lib.is_file() and lib.stat().st_size > 0,
                        f'after the cut the ALSA file names {lib}, which is missing: stock Engine')
        self.assertTrue((dest / '.install-old/bundle/boot-activate.sh').is_file())

        # The next boot: the hook runs .install-old's boot-activate, whose first step is swap_undo.
        boot = self.tmp / 'bridge-boot.sh'
        boot.write_text('set -eu\ndest=$1\nsrc=\n' + bdb.SPACE_HELPERS + '\n' + bdb.SWAP_UNDO + '\nswap_undo\n')
        res = subprocess.run(['sh', str(boot), str(dest)], env=self.env, capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertEqual((dest / 'bundle/version.txt').read_text(), '5.3.0.1.1\n')
        self.assertEqual((dest / 'version.txt').read_text(), '5.3.0.1.1\n')
        self.assertEqual(hook_named(), dest / 'bundle/lib/libengine-ui-hook.so')
        self.assertTrue(hook_named().is_file())
        self.assertEqual(sorted(p.name for p in dest.iterdir() if p.name.startswith(('.install-', '.boot-loader', 'bundle.'))), [])
        self.assertEqual(sorted(p.name for p in alsa.iterdir()), ['99-enginex.conf'])

    def test_451_extracted_ui_files_keep_archive_mode_and_mtime(self):
        """Changed and new UI files come out of the archive with its mode and mtime, not 0644 and now."""
        a = {'packs/a/Main.qml': (b'Item {}', 0o644, 1600000000)}
        b = {'packs/a/Main.qml': (b'Item { B }', 0o600, 1650000000),
             'packs/a/tool.sh': (b'#!/bin/sh\n', 0o755, 1660000000),
             'icons/x.svg': (b'<svg/>', 0o640, 1670000000)}
        for case, env in (('whole', {}), ('linked', {'ENGINEX_UI_CHUNK_BLOCKS': '256'})):
            with self.subTest(case=case):
                dest, _, res = self.install_pair('meta-' + case, self.ui_tar_meta(a, f'meta-a-{case}.tar.gz'),
                                                 self.ui_tar_meta(b, f'meta-b-{case}.tar.gz'), extra_env=env)
                self.assertEqual(res.returncode, 0, res.stderr)
                for n, (data, mode, mtime) in b.items():
                    st = (dest / 'ui' / n).stat()
                    self.assertEqual((dest / 'ui' / n).read_bytes(), data, n)
                    self.assertEqual(oct(st.st_mode & 0o7777), oct(mode), n)
                    self.assertEqual(int(st.st_mtime), mtime, n)

    def test_451_unusual_ui_names_take_the_single_extraction(self):
        """Names xargs or tar -T would split or glob skip the dedupe and still install whole."""
        files = {'packs/a/Main.qml': b'Item {}', 'packs/a/My File [1].qml': b'Item { spaced }', 'icons/x.svg': b'<svg/>'}
        dest, _, res = self.install_pair('names', self.ui_tar(files, 'names-a.tar.gz'), self.ui_tar(files, 'names-b.tar.gz'))
        self.assertEqual(res.returncode, 0, res.stderr)
        for n, data in files.items():
            self.assertEqual((dest / 'ui' / n).read_bytes(), data, n)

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

    def copy_fault_fixture(self, case):
        """Source the unmodified script as $0; ash can bypass PATH shims for cp."""
        dest, alsa = self.tmp / case, self.tmp / (case + '-alsa')
        self.sh(self.extract(self.build(case + '-a')) / 'install.sh', dest, alsa_dest=alsa)
        src = self.extract(self.build(case + '-b', version='5.4.0.3'))
        env = dict(self.env, ENGINEX_CUSTOM=str(dest), ENGINEX_ALSA_OVERLAY=str(alsa))

        def run(fault, **extra):
            shell = 'cp() {\n' + fault + '\ncommand cp "$@"\n}\n. "$0"'
            return subprocess.run(['sh', '-c', shell, src / 'install.sh'], env=dict(env, **extra),
                                  capture_output=True, text=True)
        return dest, alsa, run

    def test_install_interrupted_backup_keeps_live_markers_and_alsa(self):
        """A short backup copy must never itself become the rollback source."""
        for i, name in enumerate(('version.txt', 'ui/.pack-version', 'ui/.pack-id',
                                  'gen2-unlocked', '99-enginex.conf')):
            with self.subTest(name=name):
                dest, alsa, run = self.copy_fault_fixture('short-copy-' + str(i))
                live = (alsa if name == '99-enginex.conf' else dest) / name
                before = live.read_bytes()
                res = run('if [ "$1" = -p ] && [ "$2" = "$FAULT_SRC" ]; then\n'
                          '    printf "partial" > "$3"; echo "copy interrupted" >&2; return 17\n'
                          'fi', FAULT_SRC=str(live))
                self.assertIn('copy interrupted', res.stderr)
                self.assertNotEqual(res.returncode, 0)
                self.assertEqual(live.read_bytes(), before)
                self.assert_generation_a(dest, alsa)

    def test_install_rollback_needs_no_new_alsa_copy(self):
        """After a metadata failure, a second copy may also run out of space."""
        dest, alsa, run = self.copy_fault_fixture('restore')
        original = bdb.ALSA_CONF + '# previous generation\n'
        (alsa / '99-enginex.conf').write_text(original)
        res = run('if [ "$1" = version.txt ]; then echo "metadata failed" >&2; return 17; fi\n'
                  'case "$2" in */.install-old/files/alsa.conf) : > "$3"; return 17 ;; esac')
        self.assertNotEqual(res.returncode, 0)
        self.assertIn('metadata failed', res.stderr)
        self.assertEqual((alsa / '99-enginex.conf').read_text(), original)
        self.assert_generation_a(dest, alsa)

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

    @unittest.skipUnless(platform.machine() in ("aarch64", "armv7l"), "the UI hook has ARM assembly: an ARM machine builds it")
    def test_boot_undoes_an_install_cut_off_mid_bundle_swap(self):
        """#397: a power cut after moving the old bundle to .install-old and before moving the new
        bundle into place must still leave the ALSA boot loader able to roll back to generation A."""
        import re
        import time
        if not shutil.which('gcc'):
            self.skipTest('gcc not available')
        alsa_stock = Path('/usr/share/alsa/alsa.conf')
        if not alsa_stock.exists():
            self.skipTest('alsa.conf not available')
        real_hook = self.tmp / 'libengine-ui-hook.so'
        ui_mod = Path(__file__).resolve().parents[2] / 'tools/ui-mod'
        build_res = subprocess.run(
            ['sh', 'build.sh'],
            cwd=str(ui_mod),
            env={**os.environ, 'CROSS': '', 'OUT': str(real_hook)},
            capture_output=True, text=True,
        )
        self.assertEqual(build_res.returncode, 0, build_res.stderr)

        engine_bin = self.tmp / 'Engine'
        engine_c = self.tmp / 'engine_probe.c'
        engine_c.write_text(
            '#include <dlfcn.h>\n'
            'int main(void) {\n'
            '    void *h = dlopen("libasound.so.2", RTLD_NOW);\n'
            '    if (!h) return 2;\n'
            '    int (*pcm_open)(void **, const char *, int, int) = dlsym(h, "snd_pcm_open");\n'
            '    int (*pcm_close)(void *) = dlsym(h, "snd_pcm_close");\n'
            '    if (!pcm_open) return 3;\n'
            '    void *pcm = 0;\n'
            '    int rc = pcm_open(&pcm, "null", 0, 0);\n'
            '    if (rc == 0 && pcm && pcm_close) pcm_close(pcm);\n'
            '    return rc == 0 ? 0 : 4;\n'
            '}\n'
        )
        cc_res = subprocess.run(['gcc', str(engine_c), '-ldl', '-o', str(engine_bin)], capture_output=True, text=True)
        self.assertEqual(cc_res.returncode, 0, cc_res.stderr)

        dest, alsa = self.tmp / 'gen397', self.tmp / 'gen397-alsa'

        def unpack(result):
            shutil.rmtree(self.tmp / 'x', ignore_errors=True)
            self.extract(result)
            return next((self.tmp / 'x').iterdir())

        suite64 = self.tmp / 'suite64'
        suite64.write_bytes(fake_elf(bdb.EM_AARCH64, b'suite'))
        a = self.build('a397', prefix='PRIME4G2', suite=suite64, hook=real_hook)
        self.sh(unpack(a) / 'install.sh', dest, alsa_dest=alsa)

        b = self.build('b397', version='5.3.0.2', prefix='PRIME4G2', suite=suite64, hook=real_hook,
                       ui_packs=self.ui_tar({'packs/a/Main.qml': b'Item { B }'}, 'b.tar.gz'))
        shims = self.tmp / 'mv-shim-397'
        shims.mkdir(exist_ok=True)
        (shims / 'mv').write_text(
            '#!/bin/sh\n'
            'case "$1" in */.bundle.*/bundle) kill -9 $PPID; exit 1 ;; esac\n'
            f'exec {shutil.which("mv")} "$@"\n'
        )
        (shims / 'mv').chmod(0o755)
        env = {**self.env, 'ENGINEX_CUSTOM': str(dest), 'ENGINEX_ALSA_OVERLAY': str(alsa),
               'PATH': f"{shims}:{self.env['PATH']}"}
        res = subprocess.run(['sh', str(unpack(b) / 'install.sh')], env=env, capture_output=True, text=True)
        self.assertEqual(res.returncode, -9, res.stderr)
        self.assertFalse((dest / 'bundle').exists())
        self.assertTrue((dest / '.install-old/bundle').is_dir())

        conf_text = (alsa / '99-enginex.conf').read_text()
        m = re.search(r'lib\s+"([^"]+)"', conf_text)
        self.assertIsNotNone(m, conf_text)
        self.assertTrue(Path(m.group(1)).is_file(), f'ALSA hook library missing: {m.group(1)}')

        run_dir = self.tmp / 'run397'
        (run_dir / 'systemd/system').mkdir(parents=True)
        done_mark = run_dir / 'boot-done'
        old_activate = dest / '.install-old/bundle/boot-activate.sh'
        old_activate.write_text(
            old_activate.read_text().replace('/run/', f'{run_dir}/')
            + f'\n: > "{done_mark}"\n'
        )

        alsa_cfg = self.tmp / 'alsa397.conf'
        alsa_cfg.write_text(f'{alsa_stock.read_text()}\n<{alsa / "99-enginex.conf"}>\n')

        boot_env = {
            **self.env,
            'HOST_COMMAND_LOG': str(self.tmp / 'boot-host-commands.log'),
            'ALSA_CONFIG_PATH': str(alsa_cfg),
            'ENGINEX_CUSTOM': str(dest),
            'ENGINEX_ALSA_OVERLAY': str(alsa),
            'ENGINEX_RUN_DIR': str(run_dir),
            'ENGINEX_PID1_COMM': str(self.pid1_systemd()),
            'ENGINEX_STREAMING_ACCOUNTS': str(self.tmp / 'StreamingAccounts.json'),
            'ENGINEX_PRODUCT_CODE_FILE': str(self.tmp / 'product-code'),
            'ENGINEX_TIMESYNC_LIB_DIR': str(self.tmp / 'no-lib'),
        }
        eng = subprocess.run([str(engine_bin)], env=boot_env, capture_output=True, text=True)
        # #475: it waited for the activation and made room, with the one code that neither powers the unit off (0) nor means something else.
        self.assertEqual(eng.returncode, 75, eng.stderr)
        self.assertIn('the official Engine makes room', eng.stderr)

        deadline = time.monotonic() + 5.0
        while time.monotonic() < deadline:
            if done_mark.exists() and not (dest / '.install-old').exists() and (dest / 'bundle/version.txt').exists():
                break
            time.sleep(0.05)

        self.assertTrue(done_mark.exists(), 'background boot-activate.sh did not finish')
        self.assert_generation_a(dest, alsa)
        self.assertFalse((dest / '.boot-loader').exists())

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

    def test_restore_tz_keeps_engine_conf_when_the_copy_is_cut_short(self):
        # On a full /data BusyBox awk says 0 although its output was cut: the Gen-1 writer counts the lines of
        # the copy, the Gen-2 one published whatever was there and Engine lost the rest of its settings.
        src = self.extract(self.build())
        root = self.tmp / 'gen2-full'
        dest = root / 'enginex'
        (dest / 'bundle').mkdir(parents=True)
        shutil.copy2(src / 'boot-activate.sh', dest / 'bundle/boot-activate.sh')
        (dest / 'state').mkdir()
        (dest / 'state/timezone').write_text('Europe/Berlin\n')
        conf = root / '.config/jp21.user.settings/AIR Music Technology/Engine.conf'
        conf.parent.mkdir(parents=True)
        text = '[General]\n' + ''.join(f'Setting{i}=value\n' for i in range(300)) + '[TimeDateSettings]\nTZEnvVar=UTC\n'
        conf.write_text(text)
        os.utime(conf, (1000, 1000))
        zdir = self.tmp / 'zoneinfo-full'
        (zdir / 'Europe').mkdir(parents=True)
        (zdir / 'Europe/Berlin').write_bytes(b'TZif2')
        shim = self.tmp / 'short-awk'
        shim.mkdir()
        real = shutil.which('awk')
        (shim / 'awk').write_text(f'#!/bin/sh\ncase "$*" in *tz=*) "{real}" "$@" | head -c 100; exit 0 ;; esac\n'
                                  f'exec "{real}" "$@"\n')
        (shim / 'awk').chmod(0o755)
        env = dict(self.env, ENGINEX_CUSTOM=str(dest), ENGINEX_CONFIG_DIR=str(root / '.config'),
                   ENGINEX_ZONEINFO_DIR=str(zdir), ENGINEX_TZ_NEWER_MARKER=str(root / 'tz-newer'),
                   PATH=f'{shim}:{self.env.get("PATH", os.environ["PATH"])}')
        res = subprocess.run(['sh', str(dest / 'bundle/boot-activate.sh'), '--restore-tz'], env=env, capture_output=True)
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertEqual(conf.read_text(), text)
        self.assertEqual(sorted(x.name for x in conf.parent.iterdir()), ['Engine.conf'])
        # with a whole copy the zone is restored as before
        (shim / 'awk').unlink()
        subprocess.run(['sh', str(dest / 'bundle/boot-activate.sh'), '--restore-tz'], env=env, check=True, capture_output=True)
        self.assertEqual(conf.read_text(), text.replace('TZEnvVar=UTC', 'TZEnvVar=Europe/Berlin'))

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
        self.assertIn('EnvironmentFile=-/data/enginex/cloud.env', ss_text)
        self.assertNotIn('enginex-deemixd.service', ss_text)
        self.assertNotIn('ExecStart=old', ss_text)
        self.assertEqual([p.name for p in (units / 'engine.service.d').iterdir()], ['99-enginex.conf'])
        self.assertEqual((units / 'foreign.service').read_text(), 'not ours\n')
        self.assertTrue((run_dir / 'enginex-boot-converted').exists() and (run_dir / 'enginex-tz-newer').exists())
        self.assertIn(('stop ' + legacy.DEEMIX_UNIT), cmds)
        self.assertIn(('reset-failed ' + legacy.DEEMIX_UNIT), cmds)
        self.assertNotIn('stop enginex-rb-bridge.service', cmds)
        self.assertNotIn('stop enginex-deemixd.service', cmds)
        self.assertNotIn('stop enginex-power-profile.service', cmds)
        self.assertIn('restart --no-block enginex-stream-sync.service engine-guardian.service', cmds)
        self.assertLess(
            cmds.index('stop ' + legacy.DEEMIX_UNIT),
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
        """Activation and a non-empty TZ restore take the lock; only boot recovers."""
        src = self.extract(self.build())
        dest = self.tmp / 'recover' / 'enginex'
        (dest / 'bundle/bin').mkdir(parents=True)
        (dest / 'state').mkdir()
        (dest / 'state/timezone').write_text('UTC\n')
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
        r_cm = subprocess.run(['sh', str(ba), '--convert-mounted'], env=env, capture_output=True, text=True)
        self.assertEqual(r_cm.returncode, 0, r_cm.stderr)
        self.assertFalse(calls.exists(), 'No mounted media must bypass leave activate')
        self.assertFalse(recovered.exists())
        self.assertFalse((run_dir / 'systemd/system/engine.service.d/99-enginex.conf').exists())
        self.assertTrue((self.tmp / 'boot-converted').is_file())
        restored = subprocess.run(['sh', str(ba), '--restore-tz'], env=env, capture_output=True, text=True)
        self.assertEqual(restored.returncode, 0, restored.stderr)
        self.assertFalse(recovered.exists())
        booted = subprocess.run(['sh', str(ba)], env=env, capture_output=True, text=True)
        self.assertEqual(booted.returncode, 0, booted.stderr)
        self.assertEqual(calls.read_text().splitlines(), [f'leave activate {ba} --restore-tz', f'leave activate {ba}'])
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
        start = [i for i, c in enumerate(cmds)
                 if 'systemctl start --no-block ' in c and 'enginex-data-grow.service' in c.split()]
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

    def test_gen2_base_check_error_fails_closed_before_swap(self):
        """#398: an unreadable stock BuildID must stop before replacing the working bundle."""
        root = self.tmp / 'base-check-error'
        dest = root / 'deck'
        (dest / 'bundle').mkdir(parents=True)
        (dest / 'version.txt').write_text('5.3.0.5\n')
        compat = self.tmp / 'compat-check-error'
        compat.write_bytes(b'inmusic,jp21\0')
        engine = self.tmp / 'Engine-check-error'
        engine.write_bytes(fake_elf(bdb.EM_ARM, b'engine'))
        calls = root / 'calls.log'
        az_log = root / 'az.log'
        az_fake = root / 'fake-az01-update'
        az_fake.write_text('#!/bin/sh\nprintf "called\n" >> ' + str(az_log) + '\nexit 9\n')
        az_fake.chmod(0o755)
        src = self.extract(self.build(out='base-check-error-src', prefix='SCLIVE4'))
        suite = src / 'bin/enginex-suite'
        suite.write_text(
            '#!/bin/sh\n'
            '#abcdefg(\n'
            'printf "%s\\n" "$*" >> ' + str(calls) + '\n'
            'if [ "$1" = base-upgrade ] && [ "$2" = --check ]; then echo "cannot read Engine BuildID" >&2; exit 1; fi\n'
            'exit 0\n'
        )
        suite.chmod(0o755)
        digest = hashlib.sha256(suite.read_bytes()).hexdigest()
        (src / 'SHA256SUMS').write_text('\n'.join(
            digest + '  bin/enginex-suite' if line.endswith('  bin/enginex-suite') else line
            for line in (src / 'SHA256SUMS').read_text().splitlines()
        ) + '\n')
        env = {
            **self.env, 'ENGINEX_COMPATIBLE': str(compat), 'ENGINEX_SYSTEM_ELF': str(engine),
            'ENGINEX_CUSTOM': str(dest), 'ENGINEX_ALSA_OVERLAY': str(root / 'alsa'),
            'ENGINEX_BASE_UPGRADE_TEST': '1', 'ENGINEX_BASE_UPGRADE_IMG': str(root / 'az01-update.img'),
            'ENGINEX_AZ01_UPDATE': str(az_fake),
        }
        res = subprocess.run(['sh', str(src / 'install.sh')], env=env, capture_output=True, text=True)
        self.assertNotEqual(res.returncode, 0)
        self.assertIn('cannot identify the stock Engine OS base', res.stderr)
        self.assertIn('cannot read Engine BuildID', res.stderr)
        self.assertEqual((dest / 'version.txt').read_text().strip(), '5.3.0.5')
        self.assertFalse(az_log.exists())
        self.assertFalse((root / 'az01-update.img').exists())

    def base_upgrade_fixture(self, case='firmware'):
        """Two boots in a temp root; neither an updater nor a live Engine runs."""
        root = self.tmp / case
        data, run = root / 'data', root / 'run'
        dest = data / 'enginex'
        alsa = data / bdb.alsa_dir('SCLIVE4')
        (dest / 'bundle/lib').mkdir(parents=True)
        (dest / 'bundle/lib/libengine-ui-hook.so').write_bytes(b'old hook')
        (dest / 'bundle/boot-activate.sh').write_text('exit 0\n')
        (dest / 'version.txt').write_text('5.3.0.5\n')
        alsa.mkdir(parents=True)
        (alsa / '99-enginex.conf').write_text('old config\n')
        (root / 'compatible').write_bytes(b'inmusic,jp21\0')
        (root / 'elf').write_bytes(fake_elf(bdb.EM_ARM, b'engine'))
        (root / 'engine-530').write_bytes(fake_engine_build_id('b946c3b8d99d32998c8197d5dc905a6bddaa5d2f'))
        (root / 'boot-id').write_text('first-boot\n')
        (root / 'az').write_text('#!/bin/sh\n: > "$2.called"\nexit "$FLASH_RC"\n')
        (root / 'az').chmod(0o755)
        src = self.extract(self.build(out='src-' + case, version='5.4.0.3'))
        (src / 'bin/enginex-suite').write_text(
            '#!/bin/sh\n#abcdefg(\n'  # EM_ARM at byte 18
            'case "$2" in --check) exit "$BASE_RC" ;; --stage) echo image > "$3" ;; esac\n')
        # Stop just after the Engine build-ID gate as in boot_activate_gate().
        gate = 'mkdir -p /run/systemd/system/engine.service.d\n'
        for name in ('install.sh', 'boot-activate.sh'):
            script = src / name
            text = script.read_text()
            if name == 'boot-activate.sh':
                self.assertEqual(text.count(gate), 1)
                text = text.replace(gate, gate + 'exit 0\n')
            script.write_text(text.replace('/data', str(data)).replace('/run/', str(run) + '/')
                              .replace('/proc/sys/kernel/random/boot_id', str(root / 'boot-id')))
        sums = src / 'SHA256SUMS'
        sums.write_text(''.join(hashlib.sha256((src / rel).read_bytes()).hexdigest() + '  ' + rel + '\n'
                                for rel in (line.split('  ', 1)[1] for line in sums.read_text().splitlines())))
        env = dict(self.env, ENGINEX_COMPATIBLE=str(root / 'compatible'), ENGINEX_SYSTEM_ELF=str(root / 'elf'),
                   ENGINEX_AZ01_UPDATE=str(root / 'az'), ENGINEX_ALSA_OVERLAY=str(alsa),
                   ENGINEX_LEAVE_LOCKED='1', BASE_RC='0', FLASH_RC='0')
        return src / 'install.sh', root, dest, alsa, env

    def test_pending_base_same_boot_then_reboot(self):
        """A caller immediately invokes boot-activate.sh on the old, still-running base."""
        for caller, check in (('ota', '0'), ('ota', '10'), ('ssh', '0'), ('ssh', '10')):
            with self.subTest(caller=caller, base_check=check):
                install, root, dest, alsa, env = self.base_upgrade_fixture(caller + check)
                subprocess.run(['sh', install], env=env, check=True, capture_output=True)
                boot = dest / 'bundle/boot-activate.sh'
                gate = root / 'run/systemd/system/engine.service.d'
                if caller == 'ssh':
                    # installCmd's post-install writes precede sshRead(version.txt).
                    (dest / 'gen2-unlocked').write_text('1\n')
                    (dest / 'gen2-locked').unlink(missing_ok=True)
                self.assertEqual((dest / 'version.txt').read_text(), '5.4.0.3\n')
                # No services, sockets or deck: both callers end at this no-arg activation.
                old_env = dict(env, ENGINEX_ENGINE_BIN=str(root / 'engine-530'))
                subprocess.run(['sh', boot], env=old_env, check=True, capture_output=True)
                self.assertEqual((dest / 'version.txt').read_text(), '5.4.0.3\n')
                self.assertTrue((dest / '.install-done/bundle').is_dir())
                self.assertTrue((dest / '.base-upgrade-pending').is_file())
                self.assertFalse(gate.exists())
                (root / 'boot-id').write_text('second-boot\n')
                new_env = dict(env, BASE_RC='10') if check == '10' else old_env
                subprocess.run(['sh', boot], env=new_env, check=True, capture_output=True)
                self.assertEqual(gate.exists(), check == '10')
                self.assertFalse((dest / '.base-upgrade-pending').exists())
                self.assertFalse((dest / '.install-done').exists())
                self.assertEqual((root / 'data/az01-update.img').exists(), check == '0')
                expected = '5.4.0.3' if check == '10' else '5.3.0.5'
                self.assertEqual((dest / 'version.txt').read_text().strip(), expected)
                if check == '0':
                    self.assertEqual((alsa / '99-enginex.conf').read_text(), 'old config\n')
                    self.assertEqual((dest / 'bundle/lib/libengine-ui-hook.so').read_bytes(), b'old hook')

    def test_pending_base_second_install_cannot_replace_rollback(self):
        install, root, dest, alsa, env = self.base_upgrade_fixture()
        subprocess.run(['sh', install], env=env, check=True, capture_output=True)
        retry = subprocess.run(['sh', install], env=env, capture_output=True, text=True)
        self.assertNotEqual(retry.returncode, 0)
        self.assertIn('pending', retry.stderr)
        self.assertEqual((dest / '.install-done/bundle/lib/libengine-ui-hook.so').read_bytes(), b'old hook')

    def test_pending_base_failed_flash_preserves_legacy_boot_entry(self):
        install, root, dest, alsa, env = self.base_upgrade_fixture()
        old = root / 'data' / legacy.DATA_NAME
        old.symlink_to(dest.name)
        conf = alsa / legacy.ALSA_FILE
        (alsa / '99-enginex.conf').rename(conf)
        original = f'lib "{old}/bundle/lib/libengine-ui-hook.so"\n'
        conf.write_text(original)
        res = subprocess.run(['sh', install], env=dict(env, FLASH_RC='9'), capture_output=True, text=True)
        self.assertNotEqual(res.returncode, 0)
        self.assertEqual(conf.read_text(), original)
        self.assertTrue(old.is_symlink())
        self.assertEqual((old / 'bundle/lib/libengine-ui-hook.so').read_bytes(), b'old hook')
        self.assertFalse((alsa / '99-enginex.conf').exists())
        self.assertNotIn('5.4.0.3 installed', res.stdout)

    def test_pending_base_unknown_boot_or_base_keeps_both_generations(self):
        for label, value, rc in (('unreadable', None, '0'), ('empty', '', '10'),
                                 ('check-failed', 'next', '1'), ('unrecognized', 'next', '11')):
            with self.subTest(label=label):
                install, root, dest, _, env = self.base_upgrade_fixture(label)
                subprocess.run(['sh', install], env=env, check=True, capture_output=True)
                boot = dest / 'bundle/boot-activate.sh'
                boot_id = root / 'boot-id'
                if value is None:
                    boot_id.unlink()
                else:
                    boot_id.write_text(value)
                res = subprocess.run(['sh', boot], env=dict(env, BASE_RC=rc), capture_output=True)
                self.assertNotEqual(res.returncode, 0)
                self.assertEqual((dest / 'version.txt').read_text().strip(), '5.4.0.3')
                self.assertTrue((dest / '.install-done/bundle').is_dir())
                self.assertTrue((dest / '.base-upgrade-pending').is_file())
                self.assertFalse((root / 'run/systemd/system/engine.service.d').exists())

        # Positive control: an earlier installer left only the pending file
        # and .install-done, so the BuildID check must work without boot_id.
        with self.subTest(label='old-untagged-record'):
            install, root, dest, alsa, env = self.base_upgrade_fixture()
            subprocess.run(['sh', install], env=env, check=True, capture_output=True)
            (dest / '.install-done/flash-boot').unlink(missing_ok=True)
            (root / 'boot-id').unlink()
            subprocess.run(['sh', dest / 'bundle/boot-activate.sh'], env=env, check=True, capture_output=True)
            self.assertEqual((dest / 'version.txt').read_text(), '5.3.0.5\n')
            self.assertEqual((alsa / '99-enginex.conf').read_text(), 'old config\n')

    def test_pending_base_missing_boot_id_refuses_flash(self):
        install, root, dest, alsa, env = self.base_upgrade_fixture()
        (root / 'boot-id').unlink()
        res = subprocess.run(['sh', install], env=env, capture_output=True)
        self.assertNotEqual(res.returncode, 0)
        self.assertEqual((dest / 'version.txt').read_text(), '5.3.0.5\n')
        self.assertEqual((alsa / '99-enginex.conf').read_text(), 'old config\n')
        self.assertFalse((dest / '.base-upgrade-pending').exists())
        self.assertFalse((root / 'data/az01-update.img.called').exists())

    def test_pending_base_confirmed_legacy_activation_migrates_once(self):
        install, root, dest, alsa, env = self.base_upgrade_fixture()
        old = root / 'data' / legacy.DATA_NAME
        old.symlink_to(dest.name)
        (alsa / '99-enginex.conf').rename(alsa / legacy.ALSA_FILE)
        subprocess.run(['sh', install], env=env, check=True, capture_output=True)
        boot = dest / 'bundle/boot-activate.sh'
        subprocess.run(['sh', boot, '--restore-tz'], env=env, check=True, capture_output=True)
        self.assertTrue(old.is_symlink())
        self.assertFalse((alsa / '99-enginex.conf').exists())
        (root / 'boot-id').write_text('next\n')
        subprocess.run(['sh', boot], env=dict(env, BASE_RC='10'), check=True, capture_output=True)
        self.assertFalse(old.is_symlink())
        self.assertEqual((alsa / '99-enginex.conf').read_text(), bdb.ALSA_CONF)
        self.assertFalse((alsa / legacy.ALSA_FILE).exists())
        self.assertFalse((root / 'data/az01-update.img').exists())

    def test_gen2_base_flash_failure_rolls_back_and_keeps_staged_image(self):
        """#396: a stock flash error restores the old generation and leaves the verified image for retry."""
        root = self.tmp / 'base-flash-error'
        dest = root / 'deck'
        (dest / 'bundle').mkdir(parents=True)
        (dest / 'version.txt').write_text('5.3.0.5\n')
        compat = self.tmp / 'compat-flash-error'
        compat.write_bytes(b'inmusic,jp21\0')
        engine = self.tmp / 'Engine-flash-error'
        engine.write_bytes(fake_elf(bdb.EM_ARM, b'engine'))
        calls = root / 'calls.log'
        az_log = root / 'az.log'
        az_fake = root / 'fake-az01-update'
        az_fake.write_text(
            '#!/bin/sh\nprintf "LD=%s ARGS=%s\\n" "${LD_PRELOAD:-}" "$*" >> ' + str(az_log) + '\n'
            'exit 9\n'
        )
        az_fake.chmod(0o755)
        staged_img = root / 'az01-update.img'
        src = self.extract(self.build(out='base-flash-error-src', prefix='SCLIVE4'))
        suite = src / 'bin/enginex-suite'
        suite.write_text(
            '#!/bin/sh\n'
            '#abcdefg(\n'
            'printf "%s\\n" "$*" >> ' + str(calls) + '\n'
            'if [ "$1" = base-upgrade ] && [ "$2" = --check ]; then exit 0; fi\n'
            'if [ "$1" = base-upgrade ] && [ "$2" = --stage ]; then printf OFFICIAL540 > "$3"; exit 0; fi\n'
            'exit 0\n'
        )
        suite.chmod(0o755)
        digest = hashlib.sha256(suite.read_bytes()).hexdigest()
        (src / 'SHA256SUMS').write_text('\n'.join(
            digest + '  bin/enginex-suite' if line.endswith('  bin/enginex-suite') else line
            for line in (src / 'SHA256SUMS').read_text().splitlines()
        ) + '\n')
        env = {
            **self.env, 'ENGINEX_COMPATIBLE': str(compat), 'ENGINEX_SYSTEM_ELF': str(engine),
            'ENGINEX_CUSTOM': str(dest), 'ENGINEX_ALSA_OVERLAY': str(root / 'alsa'),
            'ENGINEX_BASE_UPGRADE_TEST': '1', 'ENGINEX_BASE_UPGRADE_IMG': str(staged_img),
            'ENGINEX_AZ01_UPDATE': str(az_fake), 'LD_PRELOAD': '/fake/hook.so',
        }
        res = subprocess.run(['sh', str(src / 'install.sh')], env=env, capture_output=True, text=True)
        self.assertNotEqual(res.returncode, 0)
        self.assertEqual((dest / 'version.txt').read_text().strip(), '5.3.0.5')
        self.assertTrue((dest / 'bundle').is_dir())
        self.assertTrue(staged_img.exists())
        self.assertNotIn('.base-upgrade-pending', '\n'.join(p.name for p in dest.iterdir()))
        self.assertIn('LD= ARGS=--file', az_log.read_text())

    def test_gen2_base_flash_boundary_recovers_on_boot(self):
        """#396: power loss after the bundle commit leaves a pending record that boot can undo."""
        root = self.tmp / 'base-flash-cut'
        dest = root / 'deck'
        (dest / 'bundle').mkdir(parents=True)
        (dest / 'version.txt').write_text('5.3.0.5\n')
        compat = self.tmp / 'compat-flash-cut'
        compat.write_bytes(b'inmusic,jp21\0')
        engine = self.tmp / 'Engine-flash-cut'
        engine.write_bytes(fake_elf(bdb.EM_ARM, b'engine'))
        az_fake = root / 'fake-az01-update'
        az_fake.write_text('#!/bin/sh\nkill -KILL "$PPID"\n')
        az_fake.chmod(0o755)
        staged_img = root / 'az01-update.img'
        src = self.extract(self.build(out='base-flash-cut-src', prefix='SCLIVE4'))
        suite = src / 'bin/enginex-suite'
        suite.write_text(
            '#!/bin/sh\n'
            '#abcdefg(\n'
            'if [ "$1" = base-upgrade ] && [ "$2" = --check ]; then exit 0; fi\n'
            'if [ "$1" = base-upgrade ] && [ "$2" = --stage ]; then printf OFFICIAL540 > "$3"; exit 0; fi\n'
            'exit 0\n'
        )
        suite.chmod(0o755)
        digest = hashlib.sha256(suite.read_bytes()).hexdigest()
        (src / 'SHA256SUMS').write_text('\n'.join(
            digest + '  bin/enginex-suite' if line.endswith('  bin/enginex-suite') else line
            for line in (src / 'SHA256SUMS').read_text().splitlines()
        ) + '\n')
        env = {
            **self.env, 'ENGINEX_COMPATIBLE': str(compat), 'ENGINEX_SYSTEM_ELF': str(engine),
            'ENGINEX_CUSTOM': str(dest), 'ENGINEX_ALSA_OVERLAY': str(root / 'alsa'),
            'ENGINEX_BASE_UPGRADE_TEST': '1', 'ENGINEX_BASE_UPGRADE_IMG': str(staged_img),
            'ENGINEX_AZ01_UPDATE': str(az_fake),
        }
        res = subprocess.run(['sh', str(src / 'install.sh')], env=env, capture_output=True, text=True)
        self.assertEqual(res.returncode, -9, res.stderr)
        self.assertEqual((dest / 'version.txt').read_text().strip(), '5.3.0.1.1')
        boot_env = {**env, 'ENGINEX_ENGINE_BIN': str(engine)}
        res = subprocess.run(['sh', str(dest / 'bundle/boot-activate.sh')], env=boot_env, capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertEqual((dest / 'version.txt').read_text().strip(), '5.3.0.5')
        self.assertTrue(staged_img.exists())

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

    def boot_run(self, name, *args, safe=None, engine=None):
        """One run of boot-activate.sh under a stand-in systemd: what the waiting official Engine is told, and what systemctl was asked, each with the
        answer that was there at that moment."""
        src = self.extract(self.build(out='out-' + name))
        root = self.tmp / name
        dest, run_dir = root / 'enginex', root / 'run'
        (dest / 'ui').mkdir(parents=True)
        run_dir.mkdir()
        answer = run_dir / 'enginex-start-answer'
        if safe:
            (root / safe).parent.mkdir(parents=True, exist_ok=True)
            (root / safe).touch()
        shims = root / 'shims'
        shims.mkdir()
        (shims / 'systemctl').write_text(f'#!/bin/sh\nprintf "%s|%s\\n" "$*" "$(cat "{answer}" 2>/dev/null)" >> "{root}/asked"\n')
        (shims / 'systemctl').chmod(0o755)
        guard = dest / 'bundle/bin/engine-ui-guard'
        guard.parent.mkdir(parents=True)
        guard.write_text('#!/bin/sh\n')
        guard.chmod(0o755)
        ba = root / 'boot-activate.sh'
        ba.write_text((src / 'boot-activate.sh').read_text().replace('/run/', str(run_dir) + '/')
                      .replace('/usr/Engine/Scripts/engine', str(root / 'no-engine-script')))
        env = dict(self.env, PATH=f"{shims}:{self.env['PATH']}", ENGINEX_CUSTOM=str(dest), ENGINEX_RUN_DIR=str(run_dir), ENGINEX_PID1_COMM=str(self.pid1_systemd()),
                   ENGINEX_GUARD_RUN_DIR=str(root / 'guard'), ENGINEX_ROOT_SSH_DIR=str(root / 'root-ssh'), ENGINEX_CONFIG_DIR=str(root / '.config'),
                   ENGINEX_STREAMING_ACCOUNTS=str(root / 'StreamingAccounts.json'), ENGINEX_TIMESTAMP_FILE=str(root / 'no-ts'),
                   ENGINEX_TIMESYNC_LIB_DIR=str(root / 'timesync'), ENGINEX_PRODUCT_CODE_FILE=str(root / 'no-product-code'), ENGINEX_TZ_NEWER_MARKER=str(root / 'tz'))
        if engine:
            env['ENGINEX_ENGINE_BIN'] = str(engine)
        res = subprocess.run(['sh', str(ba), *args], env=env, capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr)
        asked = (root / 'asked').read_text().splitlines() if (root / 'asked').exists() else []
        return answer.read_text().strip() if answer.exists() else None, asked, run_dir

    def s2_helper_fixture(self):
        dest, run_dir, media = (self.tmp / p for p in ('enginex', 'run', 'media'))
        bundle = dest / 'bundle'
        bindir = bundle / 'bin'
        bindir.mkdir(parents=True)
        run_dir.mkdir()
        media.mkdir()
        calls = self.tmp / 'calls'
        calls.touch()
        suite = bindir / 'enginex-suite'
        suite.write_text('''#!/bin/sh
[ "$1 $2" = 'leave activate' ] || exit 2
printf 'leave %s\\n' "$4" >> "$CALLS"
shift 2
ENGINEX_LEAVE_LOCKED=1 exec sh "$@"
''')
        suite.chmod(0o755)
        script = bundle / 'boot-activate.sh'
        script.write_text((self.extract(self.build()) / 'boot-activate.sh').read_text()
                          .replace('/run/', str(run_dir) + '/'))
        env = dict(self.env, ENGINEX_CUSTOM=str(dest), ENGINEX_LEAVE_ROOT=str(self.tmp),
                   ENGINEX_MEDIA_ROOT=str(media), ENGINEX_CONVERT_MARK=str(run_dir / 'converted'),
                   ENGINEX_COMPUTER_MODE_RUN=str(run_dir / 'computer-mode'),
                   ENGINEX_GUARD_RUN_DIR=str(run_dir / 'guard'),
                   ENGINEX_TZ_NEWER_MARKER=str(run_dir / 'timezone'),
                   ENGINEX_PRODUCT_CODE_FILE=str(self.tmp / 'no-product'),
                   ENGINEX_CONFIG_DIR=str(self.tmp / 'config'), CALLS=str(calls))

        def run(option):
            result = subprocess.run(['sh', str(script), option], env=env, capture_output=True, text=True)
            self.assertEqual(result.returncode, 0, result.stderr)

        return dest, media, run_dir, calls, run

    def test_s2_convert_mounted_early_exit_skips_leave_lock(self):
        dest, media, run_dir, calls, run = self.s2_helper_fixture()
        mark = run_dir / 'converted'
        bridge = dest / 'bundle/bin/rb-bridge'
        bridge.write_text('#!/bin/sh\nprintf "bridge %s\\n" "$*" >> "$CALLS"\n')
        bridge.chmod(0o755)
        stick = media / 'Fresh export'
        (stick / 'PIONEER').mkdir(parents=True)
        with self.subTest('already converted, even with a stick'):
            mark.touch()
            run('--convert-mounted')
            self.assertEqual(calls.read_text(), '')
        mark.unlink()
        calls.write_text('')
        (stick / 'PIONEER').rmdir()
        stick.rmdir()
        with self.subTest('nothing mounted'):
            run('--convert-mounted')
            self.assertTrue(mark.is_file())
            self.assertEqual(calls.read_text(), '')
        mark.unlink()
        calls.write_text('')
        (stick / 'PIONEER').mkdir(parents=True)
        with self.subTest('new stick still converts under the lock'):
            run('--convert-mounted')
            self.assertTrue(mark.is_file())
            self.assertEqual(calls.read_text().splitlines(),
                             ['leave --convert-mounted', f'bridge --mount-path {stick}'])

    def test_s2_early_media_scan_matches_the_bridge_directory_rules(self):
        dest, media, run_dir, calls, run = self.s2_helper_fixture()
        bridge = dest / 'bundle/bin/rb-bridge'
        bridge.write_text('#!/bin/sh\nprintf "bridge %s\\n" "$*" >> "$CALLS"\n')
        bridge.chmod(0o755)
        stick = media / 'Mixed case'
        stick.mkdir()
        mark = run_dir / 'converted'
        for name in ('Pioneer', '.pIoNeEr'):
            with self.subTest(name=name):
                calls.write_text('')
                (stick / name).mkdir()
                run('--convert-mounted')
                self.assertEqual(calls.read_text().splitlines(),
                                 ['leave --convert-mounted', f'bridge --mount-path {stick}'])
                mark.unlink()
                (stick / name).rmdir()
        (stick / 'PIONEER').symlink_to(self.tmp)
        calls.write_text('')
        run('--convert-mounted')
        self.assertTrue(mark.is_file())
        self.assertEqual(calls.read_text(), '')

    def test_s2_restore_tz_early_exit_skips_leave_lock(self):
        dest, _, run_dir, calls, run = self.s2_helper_fixture()
        marker = run_dir / 'timezone'
        marker.touch()
        with self.subTest('nothing saved'):
            run('--restore-tz')
            self.assertFalse(marker.exists())
            self.assertEqual(calls.read_text(), '')
        calls.write_text('')
        marker.touch()
        timezone = dest / 'state/timezone'
        timezone.parent.mkdir()
        timezone.write_text('UTC\n')
        with self.subTest('saved timezone still restores under the lock'):
            run('--restore-tz')
            self.assertFalse(marker.exists())
            self.assertEqual(calls.read_text().splitlines(), ['leave --restore-tz'])

    def test_s2_activates_services_before_sd_and_waits_for_edisksd(self):
        for old_units in (False, True):
            with self.subTest(old_units=old_units):
                first, _, text = self.s2_activation_runs(old_units)
                order = ['daemon-reload|', 'udevadm control --reload-rules|']
                if old_units:
                    order += ['stop enginex-rb-bridge.service enginex-deemixd.service enginex-power-profile.service|']
                order += ['restart --no-block enginex-stream-sync.service engine-guardian.service systemd-timesyncd.service|',
                          'start --no-block enginex-sd-highspeed.service|',
                          'reload-or-restart --no-block systemd-journald.service|']
                self.assertEqual(first[:len(order)], order, first)
                disk = 'restart edisksd.service|'
                self.assertEqual(first.count(disk), 1, first)
                self.assertLess(first.index(disk), first.index('edisksd-ready|'), first)
                self.assertEqual([line for line in first[len(order):] if line != disk],
                                 ['start --no-block enginex-data-grow.service enginex-perf-tune.service sshd.service|',
                                  'start enginex-computer-mode-panel.service|', 'edisksd-ready|',
                                  'restart --no-block engine.service|restart'], first)
                # A late child may log its restart after the start batch. The dispatch order
                # is fixed in the shell; ordering those two log entries is not.
                end = text[text.index('# Sticks mounted before'):]
                dispatch = ['systemctl restart edisksd.service &', 'systemctl start --no-block $start_units',
                            'systemctl start enginex-computer-mode-panel.service', 'if check_gen2_tz_newer;',
                            'wait "$edisksd_pid"', 'start_answer restart']
                offsets = [end.index(line) for line in dispatch]
                self.assertEqual(offsets, sorted(offsets))

    def test_s2_second_activation_does_not_restart_data_grow_or_sshd(self):
        _, second, _ = self.s2_activation_runs(False)
        self.assertEqual(second, ['daemon-reload|', 'udevadm control --reload-rules|',
                                  'restart --no-block enginex-stream-sync.service engine-guardian.service|',
                                  'start --no-block enginex-sd-highspeed.service|',
                                  'start --no-block enginex-data-grow.service enginex-perf-tune.service sshd.service|',
                                  'start enginex-computer-mode-panel.service|',
                                  'restart --no-block engine.service|restart'])

    def s2_activation_runs(self, old_units):
        name = 'upgrade' if old_units else 'cold'
        src = self.extract(self.build(out=name + '-bundle'))
        root = self.tmp / name
        dest, run_dir = root / 'data/enginex', root / 'run'
        bin_dir = dest / 'bundle/bin'
        bin_dir.mkdir(parents=True)
        (dest / 'bundle/lib').mkdir()
        (dest / 'bundle/lib/libedisksd-hook.so').touch()
        (dest / 'authorized_keys').write_text('test public key\n')
        (dest / 'start-computer-mode').write_text('button\n')
        (dest / 'state').mkdir()
        (dest / 'state/timezone').write_text('UTC\n')
        (root / 'config/jp21.user.settings').mkdir(parents=True)
        units = run_dir / 'systemd/system'
        units.mkdir(parents=True)
        if old_units:
            for name in ('enginex-rb-bridge.service', 'enginex-deemixd.service', 'enginex-power-profile.service'):
                (units / name).write_text('[Unit]\n')
        sshd = root / 'sshd'
        for stub in (sshd, bin_dir / 'engine-ui-guard', bin_dir / 'enginex-suite', bin_dir / 'enginex-perf-tune',
                     self.shim_bin / 'logger'):
            stub.write_text('#!/bin/sh\nexit 0\n')
            stub.chmod(0o755)
        keygen = self.shim_bin / 'ssh-keygen'
        keygen.write_text('#!/bin/sh\nexit 1\n')
        keygen.chmod(0o755)
        for path, name in ((self.shim_bin / 'udevadm', 'udevadm'), (bin_dir / 'enginex-sd-highspeed', 'sd-highspeed')):
            path.write_text(f'#!/bin/sh\nprintf \'%s|\\n\' "{name} $*" >> "$ASKED"\n')
            path.chmod(0o755)
        asked, answer, marker = root / 'asked', run_dir / 'enginex-start-answer', run_dir / 'tz-newer'
        (self.shim_bin / 'systemctl').write_text('''#!/bin/sh
printf '%s|%s\n' "$*" "$(cat "$ANSWER" 2>/dev/null)" >> "$ASKED"
case "$*" in
    'restart edisksd.service')
        # Keep disk startup in flight until activation reaches the timezone marker.
        n=0
        while [ ! -e "$TZ_MARKER" ] && [ "$n" -lt 100 ]; do
            sleep .02
            n=$((n + 1))
        done
        if [ ! -e "$TZ_MARKER" ]; then
            printf 'edisksd-timed-out|\n' >> "$ASKED"
            exit 1
        fi
        printf 'edisksd-ready|%s\n' "$(cat "$ANSWER" 2>/dev/null)" >> "$ASKED"
        ;;
    'restart --no-block engine.service')
        if [ ! -e "$TZ_MARKER" ]; then printf 'missing-tz-marker|\n' >> "$ASKED"; fi
        ;;
esac
''')
        script = root / 'boot-activate.sh'
        # Relocate defaults rather than setting ENGINEX_CUSTOM or ENGINEX_UDEV_RUN_DIR:
        # either override would suppress the udev reload we need to observe.
        text = ((src / 'boot-activate.sh').read_text().replace('/data/', str(root / 'data') + '/')
                .replace('/run/', str(run_dir) + '/')
                .replace('/usr/Engine/Scripts/engine', str(root / 'no-engine-script')))
        script.write_text(text)
        env = dict(self.env, ENGINEX_LEAVE_LOCKED='1', ENGINEX_RUN_DIR=str(run_dir),
                   ENGINEX_PID1_COMM=str(self.pid1_systemd()), ENGINEX_SSHD=str(sshd),
                   ENGINEX_ROOT_SSH_DIR=str(root / 'root-ssh'), ENGINEX_SSH_HOST_KEY=str(root / 'stock-host-key'),
                   # S2 needs the default udev path but no deck hosts file. Never read or bind over the runner's /etc/hosts.
                   ENGINEX_HOSTS_FILE=str(root / 'no-hosts'),
                   ENGINEX_CONFIG_DIR=str(root / 'config'), ENGINEX_TIMESTAMP_FILE=str(root / 'no-ts'),
                   ENGINEX_TIMESYNC_LIB_DIR=str(root / 'timesync'), ENGINEX_PRODUCT_CODE_FILE=str(root / 'no-product'),
                   ENGINEX_STREAMING_ACCOUNTS=str(root / 'StreamingAccounts.json'), ENGINEX_TZ_NEWER_MARKER=str(marker),
                   ASKED=str(asked), ANSWER=str(answer), TZ_MARKER=str(marker))
        runs = []
        for _ in range(2):
            answer.unlink(missing_ok=True)
            marker.unlink(missing_ok=True)
            asked.write_text('')
            result = subprocess.run(['sh', str(script)], env=env, capture_output=True, text=True, timeout=10)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual(self.host_commands.read_text(), '')
            self.assertFalse((run_dir / 'enginex/hosts').exists(), 'unexpected hosts overlay in S2 fixture')
            self.assertFalse((units / 'enginex-power-profile.service').exists())
            runs.append(asked.read_text().splitlines())
        return runs[0], runs[1], text

    def test_s2_systemd_fixture_refuses_an_unisolated_command(self):
        text = (HERE / 'test_gen2_systemd_activate.sh').read_text()
        isolation = text.split("<< 'PY'\n", 2)[2].split('\nPY\n', 1)[0]
        activate = self.extract(self.build()) / 'boot-activate.sh'
        dst = self.tmp / 'isolated-boot-activate.sh'
        args = [sys.executable, '-I', '-c', isolation, str(activate), str(dst),
                'enginex-activation-fixture.service', '/run/systemd/system/enginex-activation-fixture.service.d', str(self.tmp)]
        result = subprocess.run(args, capture_output=True, text=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        with activate.open('a') as script:
            script.write('\nsystemctl start bogus.service\n')
        result = subprocess.run(args, capture_output=True, text=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('does not isolate: systemctl start bogus.service', result.stderr)

    def test_the_waiting_official_engine_is_told_what_to_do_475(self):
        """At every start the official Engine waits in our ALSA hook (start_wait in engine_ui_hook.c). Without a word from here it stands still until this
        script has ended, or 10 s; a wrong "restart" would end it with nothing that starts it again."""
        said, asked, run_dir = self.boot_run('plain')
        self.assertEqual(said, 'restart')
        self.assertEqual([a for a in asked if 'engine.service' in a.split('|')[0].split()], ['restart --no-block engine.service|restart'], 'said before systemd is asked')
        self.assertTrue(all(a.endswith('|') for a in asked[:asked.index('restart --no-block engine.service|restart')]), asked)
        # Safe mode, in /data or (with a full /data) in /run: known at once, so nothing is waited for.
        for name, marker in (('safe', 'enginex/ui/safe-mode'), ('volatile', 'guard/safe-mode')):
            said, asked, _ = self.boot_run(name, safe=marker)
            self.assertEqual(said, 'stay', name)
            self.assertTrue(asked and all(a.endswith('|stay') for a in asked), asked)
            self.assertFalse([a for a in asked if 'engine.service' in a.split('|')[0].split()], name)
        other = self.tmp / 'Engine-other'
        other.write_bytes(fake_engine_build_id('00' * 20))
        said, asked, _ = self.boot_run('other-engine', engine=other)
        self.assertEqual(said, 'stay')
        self.assertFalse([a for a in asked if 'engine.service' in a.split('|')[0].split()])
        # The helper runs beside our own Engine say nothing, in safe mode neither.
        for args in (('--restore-tz',), ('--convert-mounted',)):
            self.assertEqual(self.boot_run('helper' + args[0], *args, safe='enginex/ui/safe-mode')[:2], (None, []))
        # Until engine-ui-guard has ended a crash loop, systemd must not give up: the official Engine's start, three crashes, three more without the
        # Mods, and the start in safe mode. At systemd's own 5 starts within 10 s a unit stayed dark.
        limit = int(re.search(r'failures=\$\{ENGINEX_BOOT_CRASH_LIMIT:-(\d+)\}', (HERE.parents[1] / 'rootfs-overlay/etc/enginex/engine-ui-guard').read_text())[1])
        unit = (run_dir / 'systemd/system/engine.service.d/99-enginex.conf').read_text().split('[Service]')[0]
        self.assertGreaterEqual(int(re.search(r'(?m)^StartLimitBurst=(\d+)$', unit)[1]), 1 + 2 * limit + 1)

    def test_boot_volatile_safe_mode_blocks_mount_conversion(self):
        # /data full: only /run/enginex/guard/safe-mode exists. Use the real
        # generated ExecStartPre and check both the bridge and guardian paths.
        ba = self.extract(self.build()) / 'boot-activate.sh'
        dest = self.tmp / 'enginex'
        media = self.tmp / 'media'
        (media / 'RB/PIONEER').mkdir(parents=True)
        (media / 'E/Engine Library/Database2').mkdir(parents=True)
        (media / 'E/Engine Library/Database2/m.db').touch()
        bindir = dest / 'bundle/bin'
        bindir.mkdir(parents=True)
        calls = self.tmp / 'calls'
        for name in ('rb-bridge', 'engine-guardian'):
            app = bindir / name
            app.write_text(f'#!/bin/sh\necho {name} >> "$CALLS"\n')
            app.chmod(0o755)
        marker = self.tmp / 'guard/safe-mode'
        marker.parent.mkdir()
        marker.touch()
        env = dict(self.env, ENGINEX_CUSTOM=str(dest), ENGINEX_MEDIA_ROOT=str(media),
                   ENGINEX_GUARD_RUN_DIR=str(marker.parent), CALLS=str(calls))
        for mode in ('safe', 'normal'):
            env['ENGINEX_CONVERT_MARK'] = str(self.tmp / (mode + '-boot'))
            subprocess.run(['sh', str(ba), '--convert-mounted'], env=env, check=True)
            if mode == 'safe':
                self.assertFalse(calls.exists(), 'converted boot media during runtime-only safe mode')
                marker.unlink()
        self.assertEqual(calls.read_text().splitlines(), ['rb-bridge', 'engine-guardian'])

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
        for conf in ('# all on\n', 'rb-bridge # no Pro DJ Link\n', 'deemixd\n', 'gateway\n'):
            bridge.write_text('[Unit]\n')
            deemix.write_text('[Unit]\n')
            line = boot(conf)
            self.assertFalse(bridge.exists(), f'legacy bridge unit kept under {conf!r}')
            self.assertFalse(deemix.exists(), f'legacy deemixd unit kept under {conf!r}')
            self.assertEqual(line.split()[1:5], ['restart', '--no-block',
                                                'enginex-stream-sync.service', 'engine-guardian.service'])
            self.assertNotIn('enginex-data-grow.service', line.split())
            self.assertNotIn('enginex-rb-bridge.service', line.split())
            self.assertNotIn('enginex-deemixd.service', line.split())
            log = self.host_commands.read_text()
            self.assertIn('start --no-block enginex-data-grow.service', log)
            self.assertIn('stop enginex-rb-bridge.service enginex-deemixd.service', log)
            self.assertNotIn('stop --no-block enginex-rb-bridge.service enginex-deemixd.service', log)
            self.assertLess(
                log.index('stop enginex-rb-bridge.service enginex-deemixd.service'),
                log.index('restart --no-block enginex-stream-sync.service engine-guardian.service'),
                log,
            )
            wants = (units / 'engine.service.d/99-enginex.conf').read_text()
            self.assertIn('Wants=enginex-stream-sync.service engine-guardian.service', wants)
        boot('# neither old unit exists\n')
        self.assertNotIn('systemctl stop ', self.host_commands.read_text())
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
            started = any('systemctl start --no-block ' in c and 'sshd.service' in c.split()
                          for c in self.host_commands.read_text().splitlines())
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

    @unittest.skipUnless(shutil.which('ssh-keygen'), 'needs ssh-keygen')
    def test_boot_activate_serves_a_host_key_of_the_decks_own_494(self):
        """#494 HOSTKEY: boot-activate.sh started the stock sshd with the firmware's host key from its
        read-only /etc/ssh. The sshd it starts now
        reads a key of this deck's own: made once in /data/enginex (0600), bound over the stock pair that
        the stock config names, kept across boots, never in the bundle. Without one SSH still starts."""
        r = self.build()
        with tarfile.open(r['bundle']) as t:
            self.assertFalse([n for n in t.getnames() if 'ssh_host' in n])
        src = self.extract(r)
        root = self.tmp / 'gen2-hostkey'
        dest = root / 'enginex'
        (dest / 'state').mkdir(parents=True)
        etc_ssh = root / 'etc-ssh'
        etc_ssh.mkdir()
        stock = etc_ssh / 'ssh_host_ed25519_key'  # the firmware's pair; never the build host's /etc/ssh
        subprocess.run(['ssh-keygen', '-q', '-t', 'ed25519', '-N', '', '-C', 'firmware', '-f', str(stock)], check=True)
        firmware = Path(str(stock) + '.pub').read_text().split()[:2]
        run_dir = self.tmp / 'run-hostkey'
        ba = self.tmp / 'boot-activate-hostkey.sh'
        ba.write_text((src / 'boot-activate.sh').read_text().replace('/run/', str(run_dir) + '/'))
        sshd = self.tmp / 'fake-sshd'
        sshd.write_text('#!/bin/sh\nexit 0\n')
        sshd.chmod(0o755)
        quiet = self.tmp / 'quiet-bin'  # the warning goes to stderr; never to the build host's journal
        quiet.mkdir()
        (quiet / 'logger').write_text('#!/bin/sh\nexit 0\n')
        (quiet / 'logger').chmod(0o755)
        env = dict(self.env, PATH=f"{quiet}:{self.env['PATH']}", ENGINEX_CUSTOM=str(dest), ENGINEX_SSHD=str(sshd),
                   ENGINEX_PID1_COMM=str(self.pid1_systemd()),
                   ENGINEX_ROOT_SSH_DIR=str(root / 'root-ssh'),
                   ENGINEX_STREAMING_ACCOUNTS=str(root / 'StreamingAccounts.json'),
                   ENGINEX_CONFIG_DIR=str(root / '.config'),
                   ENGINEX_TIMESYNC_LIB_DIR=str(root / 'timesync'),
                   ENGINEX_PRODUCT_CODE_FILE=str(self.tmp / 'no-product-code'),
                   ENGINEX_TZ_NEWER_MARKER=str(run_dir / 'tz-newer'),
                   ENGINEX_SSH_HOST_KEY=str(stock))
        (dest / 'authorized_keys').write_text('ssh-ed25519 AAAA test\n')
        hk, pub = dest / 'ssh_host_ed25519_key', dest / 'ssh_host_ed25519_key.pub'

        def boot(path=None):
            self.host_commands.write_text('')
            res = subprocess.run(['sh', str(ba)], env=dict(env, PATH=path or env['PATH']), capture_output=True, text=True)
            self.assertEqual(res.returncode, 0, res.stderr)
            cmds = self.host_commands.read_text()
            self.host_commands.write_text('')
            return cmds, res.stderr

        def valid():
            p = subprocess.run(['ssh-keygen', '-y', '-P', '', '-f', str(hk)], capture_output=True, text=True)
            return p.returncode == 0 and p.stdout.split()[:2] == pub.read_text().split()[:2]

        cmds, err = boot()
        self.assertTrue(hk.is_file() and pub.is_file(), 'no host key of the deck\'s own')
        self.assertEqual(hk.stat().st_mode & 0o777, 0o600)
        self.assertTrue(valid())
        self.assertNotEqual(pub.read_text().split()[:2], firmware)
        self.assertIn(f'mount --bind {pub} {stock}.pub\n', cmds)
        self.assertIn(f'mount --bind {hk} {stock}\n', cmds)
        self.assertLess(cmds.index(f'{stock}.pub\n'), cmds.index(f'{stock}\n'))  # the public half first
        self.assertRegex(cmds, r'(?m)systemctl start --no-block [^\n]*\bsshd\.service\b')
        self.assertNotIn('warning', err)
        self.assertNotIn(hk.read_text(), cmds + err)
        first = hk.read_bytes()
        # Kept across a reboot, and when its mode was changed by hand.
        boot()
        self.assertEqual(hk.read_bytes(), first)
        hk.chmod(0o644)
        boot()
        self.assertEqual(hk.read_bytes(), first)
        self.assertEqual(hk.stat().st_mode & 0o777, 0o600)
        # A damaged key is made again; a link is never followed.
        hk.write_text('damaged\n')
        boot()
        self.assertNotEqual(hk.read_bytes(), first)
        self.assertTrue(valid())
        outside = self.tmp / 'outside-key'
        outside.write_bytes(hk.read_bytes())
        hk.unlink()
        hk.symlink_to(outside)
        boot()
        self.assertFalse(hk.is_symlink())
        self.assertTrue(valid())
        # No key can be made: SSH still starts, on the firmware's key, and says so.
        hk.unlink()
        pub.unlink()
        failing = self.tmp / 'no-keygen'
        failing.mkdir()
        (failing / 'ssh-keygen').write_text('#!/bin/sh\nexit 1\n')
        (failing / 'ssh-keygen').chmod(0o755)
        cmds, err = boot(f"{failing}:{env['PATH']}")
        self.assertFalse(hk.exists() or pub.exists())
        self.assertNotIn('ssh_host_ed25519_key', cmds)
        self.assertRegex(cmds, r'(?m)systemctl start --no-block [^\n]*\bsshd\.service\b')
        self.assertIn("no SSH host key of this deck's own", err)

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

    def fake_installer_env(self):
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
        return env, go_log

    def test_prime4plus_stages_release_and_revision_filenames(self):
        # Exercise the dedicated client's staging block and the real manifest checker
        # with the same bundle writer as CI, without downloading firmware or compiling.
        env, _ = self.fake_installer_env()
        script = (HERE / 'build-prime4plus.sh').read_text()
        stage = script[script.index('mkdir -p "$OUT"\n'):script.index('# 9. Self-check')]
        version = '5.4.0.6'
        for tag, rev in (('v5.4.0.6', ''), ('v5.4.0.6-r1', '-r01'), ('v5.4.0.6-r14', '-r14')):
            with self.subTest(tag=tag):
                work, out = self.tmp / tag, self.tmp / (tag + '-release')
                self.build(out=work / 'bundle-PRIME4PLUS', prefix='PRIME4PLUS', version=version, release_tag=tag)
                e = dict(env, WORK=str(work), OUT=str(out), TAG=tag, VERSION=version, SKIP_INSTALLERS='0',
                         MODEL_PREFIX='PRIME4PLUS', MODEL_SLUG=bdb.MODEL_NAMES['PRIME4PLUS'])
                stage_result = subprocess.run(['sh', '-ec', 'set -u; log() { :; }\n' + stage],
                                              cwd=HERE.parents[1], env=e, capture_output=True, text=True)
                self.assertEqual(stage_result.returncode, 0, stage_result.stderr)
                image = f'PRIME4PLUS-{version}-EngineX-OS-Denon-PRIME-4-Plus-JC11S{rev}-Update.img'
                bundle = f'PRIME4PLUS-{version}-EngineX-OS-Data-Bundle.tar.gz'
                self.assertTrue((out / image).is_file())
                self.assertTrue((out / bundle).is_file())
                self.assertEqual(len(list(out.glob(f'EngineX-Installer-{version}{rev}-*'))), 4)
                checked = subprocess.run(['sh', str(HERE / 'check-release-manifest.sh'), '--prime4plus', str(out)],
                                         env=env, capture_output=True, text=True)
                self.assertEqual(checked.returncode, 0, checked.stderr)
                self.assertIn(f'7 entries for {tag}', checked.stdout)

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

        env, go_log = self.fake_installer_env()
        res = subprocess.run(['sh', str(HERE / 'build-installer.sh'), '5.4.0.1', str(out_dir)],
                             env=env, capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertEqual(go_log.read_text().count('-X main.installerVersion=5.4.0.1'), 4)
        self.assertEqual(len(list(out_dir.glob('*-Update.img'))), 16)
        self.assertEqual(len(list(out_dir.glob('*-Data-Bundle.tar.gz'))), 0)
        self.assertEqual(len(list(out_dir.glob('EngineX-Installer-5.4.0.1-*'))), 4)
        lines = (out_dir / 'SHA256SUMS.txt').read_text().splitlines()
        self.assertEqual(len(lines), 21, lines)  # the 20 artifacts and RELEASE-TAG.txt
        # A re-release has its number in the installers' names as in those of the images (discussion 554), two digits.
        for tag, name in (('v5.4.0.1-r2', '5.4.0.1-r02'), ('v5.4.0.1-r10', '5.4.0.1-r10'), ('v5.4.0.1', '5.4.0.1'), ('v5.4.0.2', None)):
            again = self.tmp / f'release-out-{tag}'
            again.mkdir()
            (again / 'RELEASE-TAG.txt').write_text(f'{tag}\n')
            (again / 'SC5000-x-Update.img').write_bytes(b'x')
            res2 = subprocess.run(['sh', str(HERE / 'build-installer.sh'), '5.4.0.1', str(again)], env=env, capture_output=True, text=True)
            if name is None:
                self.assertEqual(res2.returncode, 2)
                self.assertIn(f'holds {tag}, not version 5.4.0.1', res2.stderr)
                continue
            self.assertEqual(res2.returncode, 0, res2.stderr)
            self.assertEqual(sorted(p.name for p in again.glob('EngineX-Installer-*')), sorted(
                f'EngineX-Installer-{name}-{t}' for t in ('linux-amd64.tar.gz', 'macos-amd64.zip', 'macos-arm64.zip', 'windows-amd64.zip')))
            self.assertEqual((again / 'SHA256SUMS.txt').read_text().count(f'  EngineX-Installer-{name}-'), 4)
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
        # A file that is there and cannot be read. Root reads mode-000 files, so for root it is one whose
        # read fails: offset 0 of a process's own memory.
        locked = self.tmp / 'Engine-locked'
        if os.geteuid() != 0:
            locked.write_bytes(self.engine_540.read_bytes())
            locked.chmod(0)
        else:
            locked.symlink_to('/proc/self/mem')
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
                        self.assertEqual(tf.getmember('./legacy_names.py').mode & 0o777, 0o644)
                        self.assertEqual(tf.getmember('./host-install-userdata.py').mode & 0o777, 0o755)
                        tf.extractall(d)
                    launcher = d / 'install-enginex.sh'
                else:
                    with zipfile.ZipFile(out_dir / f'EngineX-Installer-5.3.0.4-{t}.zip') as z:
                        self.assertEqual((z.getinfo('legacy_names.py').external_attr >> 16) & 0o777, 0o644)
                        self.assertEqual((z.getinfo('host-install-userdata.py').external_attr >> 16) & 0o777, 0o755)
                        z.extractall(d)
                    for f in ('Install-EngineX.command', 'enginex-installer'):
                        (d / f).chmod(0o755)  # extractall drops the mode bits the zip keeps
                    launcher = d / 'Install-EngineX.command'
                log = self.tmp / f'args-{t}'
                for member in retained:
                    self.assertTrue((d / member).is_file(), member)
                # The helpers import legacy_names at start: without that file in the archive
                # each stops with ModuleNotFoundError before reading its arguments.
                for helper in ('host-install-userdata.py', 'az01_packer.py'):
                    res = subprocess.run([sys.executable, '-I', str(d / helper), '--help'],
                                         cwd=d, capture_output=True, text=True)
                    self.assertEqual(res.returncode, 0, f"{t} {helper}: {res.stderr}")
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
                gui = d / ('enginex-installer-gui.sh' if t.startswith('linux') else 'EngineX-Installer-GUI.command')
                self.assertTrue(gui.is_file())
                res = subprocess.run(['sh', str(gui), '--detect'], env={**env, 'ARGS_LOG': str(log)}, input='\n', capture_output=True, text=True)
                self.assertEqual(res.returncode, 0, res.stderr)
                self.assertEqual(log.read_text().splitlines(), ['--gui', '--detect'])
        with zipfile.ZipFile(out_dir / 'EngineX-Installer-5.3.0.4-windows-amd64.zip') as z:
            bat = z.read('Install-EngineX.bat').decode()
            restore_bat = z.read('Restore-Official-Firmware.bat').decode()
            for member in retained:
                self.assertIn(member, z.namelist())
            self.assertEqual((z.getinfo('legacy_names.py').external_attr >> 16) & 0o777, 0o644)
            self.assertEqual((z.getinfo('host-install-userdata.py').external_attr >> 16) & 0o777, 0o755)
            wd = self.tmp / 'unpacked-windows-amd64'
            z.extractall(wd)
            for helper in ('host-install-userdata.py', 'az01_packer.py'):
                res = subprocess.run([sys.executable, '-I', str(wd / helper), '--help'],
                                     cwd=wd, capture_output=True, text=True)
                self.assertEqual(res.returncode, 0, f"windows-amd64 {helper}: {res.stderr}")
        self.assertIn('\r\nenginex-installer.exe %*\r\n', bat)
        self.assertIn('\r\nenginex-installer.exe --restore-stock %*\r\n', restore_bat)
        with zipfile.ZipFile(out_dir / 'EngineX-Installer-5.3.0.4-windows-amd64.zip') as z:
            gui_bat=z.read('EngineX-Installer-GUI.bat').decode()
            self.assertIn('\r\nenginex-installer.exe --gui %*\r\n', gui_bat)
            self.assertEqual(z.read('EngineX-Installer-GUI.bat').count(b'\n'), z.read('EngineX-Installer-GUI.bat').count(b'\r\n'))

    def test_pr439_data_bundle_ships_legacy_names_standalone_and_in_tarball(self):
        """build-data-bundle.py emits host-install-userdata.py both inside the tarball and
        as a standalone copy; both must ship legacy_names.py so running standalone works."""
        result = self.build(out='standalone-helper-check')
        bundle_path = Path(result['bundle'])
        out_dir = bundle_path.parent
        # 1. Standalone emitted files copied to a fresh isolated directory.
        standalone_iso = self.tmp / 'isolated-standalone'
        standalone_iso.mkdir()
        self.assertTrue((out_dir / 'legacy_names.py').is_file())
        self.assertEqual((out_dir / 'legacy_names.py').stat().st_mode & 0o777, 0o644)
        self.assertEqual((out_dir / 'host-install-userdata.py').stat().st_mode & 0o777, 0o755)
        for name in ('host-install-userdata.py', 'legacy_names.py'):
            shutil.copy2(out_dir / name, standalone_iso / name)
        res = subprocess.run([sys.executable, '-I', str(standalone_iso / 'host-install-userdata.py'), '--help'],
                             cwd=standalone_iso, capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr)
        # 2. Tarball-extracted bundle in its own isolated directory.
        tarball_src = self.extract(result)
        self.assertTrue((tarball_src / 'legacy_names.py').is_file())
        self.assertEqual((tarball_src / 'legacy_names.py').stat().st_mode & 0o777, 0o644)
        res = subprocess.run([sys.executable, '-I', str(tarball_src / 'host-install-userdata.py'), '--help'],
                             cwd=tarball_src, capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr)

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
                   ENGINEX_PRODUCT_CODE_FILE=str(self.tmp / 'no-product-code'), ENGINEX_CPU_PRESENT=str(self.tmp / 'cpus'))
        # Eight cores: the group lets enginex-dvsd go to the fast ones, for Engine's sound output is on core 3 (#506). All else of ours keeps its CPUAffinity.
        (self.tmp / 'cpus').write_text('0-7\n')
        res = subprocess.run(['sh', str(ba)], env=env, capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertIn('\nAllowedCPUs=3-7\n', (units / 'enginex-background.slice').read_text())
        for unit in units.glob('*.service'):
            if 'Slice=enginex-background.slice' in unit.read_text():
                self.assertIn('\nCPUAffinity=3\n', unit.read_text(), unit.name)
        (self.tmp / 'cpus').write_text('0-3\n')
        res = subprocess.run(['sh', str(ba)], env=env, capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr)
        self.host_commands.write_text('')

        self.assertTrue((src / 'bin/enginex-perf-tune').exists())
        self.assertTrue((src / 'bin/enginex-perf-tune').stat().st_mode & 0o100)

        slice_text = (units / 'enginex-background.slice').read_text()
        for line in ('AllowedCPUs=3\n', 'CPUWeight=10', 'IOWeight=10'):
            self.assertIn(line, slice_text)

        eng_dropin = (units / 'engine.service.d/99-enginex.conf').read_text()
        self.assertIn('OOMScoreAdjust=-900', eng_dropin)

        guardian_text = (units / 'engine-guardian.service').read_text()
        for line in (f'Environment="ENGINEX_PERF_TUNE={dest}/bundle/bin/enginex-perf-tune"',
                     'CPUAffinity=3', 'CPUSchedulingPolicy=other', 'Nice=10',
                     'IOSchedulingClass=best-effort', 'IOSchedulingPriority=7', 'LimitCORE=0'):
            self.assertIn(line, guardian_text)

        self.assertFalse((units / 'enginex-power-profile.service').exists())
        self.assertFalse((run_dir / 'udev/rules.d/65-enginex-power.rules').exists())

        perf_text = (units / 'enginex-perf-tune.service').read_text()
        for line in (f'ExecStart={dest}/bundle/bin/enginex-perf-tune',
                     f'Environment="ENGINEX_UI_DIR={dest}/ui"',
                     'CPUAffinity=3', 'Nice=10'):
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
            for line in ('Slice=enginex-background.slice', 'CPUAffinity=3', '--cpu 3', 'Nice=19', 'IOSchedulingClass=idle', 'OOMScoreAdjust=800'):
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
                cpu = 2 if prefix == 'PRIME4PLUS' else 3
                if prefix == 'PRIME4PLUS':
                    self.assertIn('\nAllowedCPUs=2\n', (units / 'enginex-background.slice').read_text())
                sync = (units / 'enginex-stream-sync.service').read_text()
                self.assertIn(f'--cpu {cpu}\n', sync)
                self.assertNotIn('network.target', sync)
                for name in ('engine-guardian.service', 'enginex-stream-sync.service', 'sshd.service.d/50-enginex-background.conf'):
                    self.assertIn(f'\nCPUAffinity={cpu}\n', (units / name).read_text())
                self.assertIn(f'--cpu {cpu} >/dev/null', ba.read_text())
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

class MissingMigrationHelperTest(unittest.TestCase):
    def test_build_fails_closed_without_enginex_migration(self):
        """A damaged checkout must stop the build, not ship empty migration text."""
        here = Path(__file__).resolve().parent
        with tempfile.TemporaryDirectory() as tmp:
            work = Path(tmp) / 'tools/az01-packer'
            work.mkdir(parents=True)
            for name in ('build-data-bundle.py', 'az01_packer.py', 'legacy_names.py'):
                shutil.copy(here / name, work / name)
            r = subprocess.run([sys.executable, '-I', str(work / 'build-data-bundle.py'), '--help'],
                               capture_output=True, text=True)
            self.assertNotEqual(r.returncode, 0)
            self.assertIn('missing migration helper:', r.stderr)
            self.assertIn('enginex-migration', r.stderr)


class UnusableMigrationHelperTest(unittest.TestCase):
    """The helper text selected by the real archive-building path must be real code that defines migrate_data (#106)."""
    FILES = ('tools/az01-packer/build-data-bundle.py', 'tools/az01-packer/az01_packer.py',
             'tools/az01-packer/legacy_names.py', 'tools/az01-packer/host-install-userdata.py',
             'tools/az01-packer/host-install-fastboot.sh', 'tools/az01-packer/host-install-usbupdate.py',
             'rootfs-overlay/etc/enginex/engine-ui-guard', 'rootfs-overlay/usr/local/bin/enginex-sd-highspeed',
             'rootfs-overlay/usr/local/bin/enginex-perf-tune',
             'rootfs-overlay/etc/udev/rules.d/66-enginex-block-tune.rules',
             'rootfs-overlay/etc/udev/rules.d/61-enginex-sd-highspeed.rules',
             'rootfs-overlay/etc/systemd/timesyncd.conf.d/10-enginex-ntp.conf')
    HELPER = 'rootfs-overlay/usr/libexec/enginex-migration'

    def build(self, helper_bytes, env=None):
        repo = Path(__file__).resolve().parents[2]
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        root = Path(tmp.name)
        for name in self.FILES:
            (root / name).parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(repo / name, root / name)
        (root / self.HELPER).parent.mkdir(parents=True, exist_ok=True)
        (root / self.HELPER).write_bytes(helper_bytes)
        (root / 'fake.elf').write_bytes(b'\x7fELF' + bytes(14) + b'\x28\x00' + b'fixture')
        with tarfile.open(root / 'ui.tar', 'w') as t:
            info = tarfile.TarInfo('packs/en/Main.qml')
            body = b'Item {}'
            info.size = len(body)
            t.addfile(info, io.BytesIO(body))
        r = subprocess.run([sys.executable, '-I', 'tools/az01-packer/build-data-bundle.py', '5.4.0.3', '--suite', 'fake.elf',
                            '--hook', 'fake.elf', '--ui-packs', 'ui.tar', '--out', 'out'],
                           cwd=root, capture_output=True, text=True, env={**os.environ, **(env or {})})
        return r, root / 'out'

    def assert_refused(self, data):
        r, out = self.build(data)
        self.assertNotEqual(r.returncode, 0, r.stdout)
        self.assertIn('missing migration helper:', r.stderr)
        self.assertFalse(out.exists() and any(out.iterdir()), 'no artifact may be written')

    def test_whitespace_only_helper_refused(self):
        self.assert_refused(b'\n  \n')

    def test_shebang_only_helper_refused(self):
        self.assert_refused(b'#!/bin/sh\n')

    def test_helper_without_migrate_data_refused(self):
        self.assert_refused(b'#!/bin/sh\nother() { :; }\n')

    def test_truncated_helper_refused(self):
        real = (Path(__file__).resolve().parents[2] / self.HELPER).read_bytes()
        cut = real.index(b'new=/data/enginex\n') + len(b'new=/data/enginex\nif [')
        self.assert_refused(real[:cut])

    def _reflowed(self, old, new):
        real = (Path(__file__).resolve().parents[2] / self.HELPER).read_text()
        self.assertIn(old, real)
        return real.replace(old, new, 1).encode()

    def assert_built(self, data, env=None):
        r, out = self.build(data, env)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertTrue(any(out.iterdir()))

    def test_brace_on_next_line_helper_accepted(self):
        self.assert_built(self._reflowed('migrate_data() {', 'migrate_data()\n{'))

    def test_space_before_parens_helper_accepted(self):
        self.assert_built(self._reflowed('migrate_data() {', 'migrate_data ()\n  {'))

    # `function migrate_data {` is not POSIX. The deck's /bin/sh is BusyBox ash 1.36 (checked on the official 5.4.0 rootfs of
    # SC5000, SC LIVE 4, SYSTEM ONE and PRIME 4 PLUS) and takes it; dash, the build hosts' sh, does not. So the validator must
    # follow the shell it runs, and the deck-side claim is tested with a busybox ash.
    FUNCTION_KEYWORD = ('migrate_data() {', 'function migrate_data {')

    @staticmethod
    def _accepts_function_keyword(*shell):
        r = subprocess.run([*shell, '-n'], input=b'function f {\n :\n}\n', capture_output=True)
        return r.returncode == 0

    def test_function_keyword_helper_follows_the_validating_shell(self):
        data = self._reflowed(*self.FUNCTION_KEYWORD)
        if self._accepts_function_keyword(*shlex.split(os.environ.get('ENGINEX_MIGRATION_SHELL') or 'sh')):
            self.assert_built(data)
        else:
            self.assert_refused(data)  # dash on the build hosts: refused loudly, never shipped unparsed

    def test_function_keyword_helper_accepted_by_the_decks_busybox_ash(self):
        busybox = os.environ.get('DECK_BUSYBOX') or shutil.which('busybox')
        if not busybox or not self._accepts_function_keyword(busybox, 'ash'):
            self.skipTest("needs a busybox ash that takes the function keyword (set DECK_BUSYBOX to the deck's busybox)")
        self.assert_built(self._reflowed(*self.FUNCTION_KEYWORD), {'ENGINEX_MIGRATION_SHELL': f'{busybox} ash'})

    def test_command_group_named_migrate_data_is_not_a_definition(self):
        self.assert_refused(b'#!/bin/sh\nmigrate_data\n{ :; }\n')

    def test_commented_out_definition_refused(self):
        self.assert_refused(b'#!/bin/sh\n# migrate_data() {\n:\n')

    def test_real_helper_is_the_positive_control(self):
        real = (Path(__file__).resolve().parents[2] / self.HELPER).read_bytes()
        r, out = self.build(real)
        self.assertEqual(r.returncode, 0, r.stderr)
        paths = json.loads(r.stdout)
        with tarfile.open(out.parent / paths['bundle']) as t:
            for name in ('install.sh', 'boot-activate.sh', 'uninstall.sh'):
                body = t.extractfile(next(m for m in t.getmembers() if m.name.endswith('/' + name))).read()
                self.assertIn(b'migrate_data() {', body, name)


class ModeCBudgetTest(unittest.TestCase):
    def _make_ui_tar(self, members: dict[str, int]) -> bytes:
        buf = io.BytesIO()
        with tarfile.open(fileobj=buf, mode='w:') as tf:
            for name, size in members.items():
                ti = tarfile.TarInfo(name)
                ti.size = size
                ti.mode = 0o644
                tf.addfile(ti, io.BytesIO(b'\0' * size))
        return buf.getvalue()

    def test_mode_c_budget_fails_when_bundle_exceeds_limit(self):
        # Exceed MODE_C_MAX_ALLOC_BYTES (just under 78 MiB) -> must fail loudly.
        self.assertEqual(bdb.MODE_C_USABLE_BYTES - bdb.MODE_C_MAX_ALLOC_BYTES, 8 << 20)  # what stays free on the deck after mode C
        over_ui = self._make_ui_tar({'packs/en/a.qml': 40 << 20})
        files = {
            'bin/enginex-suite': (b'\0' * (38 << 20), 0o755),
            'ui-packs.tar': (over_ui, 0o644),
        }
        with self.assertRaises(SystemExit) as exc:
            bdb.check_mode_c_budget(files, 'SCLIVE4')
        self.assertIn('Mode-C ext4 allocation', str(exc.exception))

    def test_mode_c_budget_fails_when_compressed_exceeds_ota_cap(self):
        small_ui = self._make_ui_tar({'packs/en/a.qml': 4096})
        files = {'bin/enginex-suite': (b'\0' * (1 << 20), 0o755), 'ui-packs.tar': (small_ui, 0o644)}
        with self.assertRaises(SystemExit) as exc:
            bdb.check_mode_c_budget(files, 'PRIME4G2', compressed_bytes=(65 << 20))
        self.assertIn('OTA download cap', str(exc.exception))

    def test_mode_c_budget_accepts_realistic_gen2_and_az04_with_margin(self):
        # Realistic Gen-2 armhf binaries (38 MiB) + deduplicated v2.1 UI pack (~25 MiB allocated) = ~63 MiB <= 77 MiB.
        ui_tar = self._make_ui_tar({
            'packs/shared/Skins/Embedded/img/SplashScreen.png': 1700000,
            'packs/shared/Skins/Embedded/img/SplashScreen_portrait.png': 1650000,
            'icons/splash/1280x800/bg.jpg': 220000,
            'packs/en/EmbeddedMain.qml': 20 << 20,
        })
        for prefix, bin_mib in (('SCLIVE4', 38), ('PRIME4G2', 32), ('SYSTEMONE', 32)):
            files = {
                'bin/enginex-suite': (b'\0' * (bin_mib << 20), 0o755),
                'ui-packs.tar': (ui_tar, 0o644),
            }
            alloc = bdb.check_mode_c_budget(files, prefix, compressed_bytes=(24 << 20))
            self.assertLessEqual(alloc, bdb.MODE_C_MAX_ALLOC_BYTES)
            self.assertGreaterEqual(bdb.MODE_C_USABLE_BYTES - alloc, bdb.MODE_C_MIN_MARGIN_BYTES)

    def test_bootvid_static_elf_packaging_and_guards(self):
        with tempfile.TemporaryDirectory() as td:
            d = Path(td)
            ui = d / 'packs.tar.gz'
            with tarfile.open(ui, 'w:gz') as tf:
                ti = tarfile.TarInfo('packs/en/a.qml')
                ti.size = 4
                tf.addfile(ti, io.BytesIO(b'x\n\n\n'))
            suite32 = d / 'suite32'
            hook32 = d / 'hook32'
            suite32.write_bytes(fake_elf(bdb.EM_ARM, b'suite32'))
            hook32.write_bytes(fake_elf(bdb.EM_ARM, b'hook32'))
            bv_static = d / 'enginex-bootvid'
            bv_static.write_bytes(fake_elf(bdb.EM_ARM, b'bootvid-static'))
            res = bdb.build('5.4.0.5', suite32, hook32, ui, d / 'out-ok', prefix='SCLIVE4', bootvid=bv_static)
            with tarfile.open(res['bundle']) as tf:
                names = set(tf.getnames())
            self.assertTrue(any(n.endswith('/bin/enginex-bootvid') for n in names))
            # Dynamic ELF (with PT_INTERP) must be rejected.
            bv_dyn = d / 'enginex-bootvid-dyn'
            elf = bytearray(128)
            elf[0:4] = b'\x7fELF'
            elf[4] = 1  # ELFCLASS32
            elf[18:20] = bdb.EM_ARM.to_bytes(2, 'little')
            elf[28:32] = (52).to_bytes(4, 'little')  # phoff
            elf[42:44] = (32).to_bytes(2, 'little')  # phentsize
            elf[44:46] = (1).to_bytes(2, 'little')   # phnum
            elf[52:56] = (3).to_bytes(4, 'little')   # PT_INTERP
            bv_dyn.write_bytes(bytes(elf))
            with self.assertRaises(SystemExit) as exc:
                bdb.build('5.4.0.5', suite32, hook32, ui, d / 'out-dyn', prefix='SCLIVE4', bootvid=bv_dyn)
            self.assertIn('must be statically linked', str(exc.exception))
            # Wrong architecture (AArch64 bootvid in armhf bundle) must be rejected.
            bv_64 = d / 'enginex-bootvid-64'
            bv_64.write_bytes(fake_elf(bdb.EM_AARCH64, b'bootvid64'))
            with self.assertRaises(SystemExit) as exc2:
                bdb.build('5.4.0.5', suite32, hook32, ui, d / 'out-arch', prefix='SCLIVE4', bootvid=bv_64)
            self.assertIn('32-bit ARM ELF', str(exc2.exception))


if __name__ == '__main__':
    unittest.main()
