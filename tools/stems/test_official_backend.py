"""Open-source unit tests for official Engine Stems discovery, extraction, and bridge.

Uses synthetic mock binaries/archives only — never depends on proprietary binaries,
model weights, or external URLs.
"""
import http.server
import io
import os
import shutil
import socketserver
import stat
import struct
import subprocess
import sys
import tarfile
import tempfile
import threading
import unittest
import urllib.error
import zipfile
from pathlib import Path
from unittest import mock

import numpy as np

STEMS_DIR = Path(__file__).resolve().parent
if str(STEMS_DIR) not in sys.path:
    sys.path.insert(0, str(STEMS_DIR))

import engine_aac
import official
import worker


def _fake_elf(machine_code, is_64=True):
    ei_class = 2 if is_64 else 1
    e_ident = b'\x7fELF' + bytes([ei_class, 1, 1]) + b'\x00' * 9
    return e_ident + struct.pack('<HH', 3, machine_code) + b'\x00' * 44


def _fake_macho(cputype):
    return b'\xcf\xfa\xed\xfe' + struct.pack('<I', cputype) + b'\x00' * 24


def _fake_macho_fat(cputypes):
    out = b'\xca\xfe\xba\xbe' + struct.pack('>I', len(cputypes))
    for ct in cputypes:
        out += struct.pack('>IIIII', ct, 0, 0x1000, 0x100, 12)
    return out


def _fake_pe(machine_code):
    hdr = bytearray(0x80)
    hdr[0:2] = b'MZ'
    struct.pack_into('<I', hdr, 0x3C, 0x40)
    hdr[0x40:0x44] = b'PE\x00\x00'
    struct.pack_into('<H', hdr, 0x44, machine_code)
    return bytes(hdr)


def _header_read(src):
    fields = {}
    while True:
        line = src.readline()
        if not line:
            return None if not fields else fields
        if line in (b'\n', b'\r\n'):
            return fields
        k, _, v = line.strip().partition(b'=')
        fields[k] = v


def _write_exec(path: Path, data: bytes):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_bytes(data)
    path.chmod(0o755)


class OfficialDiscoveryAndArchTest(unittest.TestCase):
    def test_clean_version(self):
        self.assertEqual(official.clean_version('1.6.0', '0'), '1.6.0')
        self.assertEqual(official.clean_version(' 2.0 ', '0'), '2.0')
        self.assertEqual(official.clean_version('1.0;rm -rf /', '1.6.0'), '1.6.0')
        self.assertEqual(official.clean_version('', '1.0.0'), '1.0.0')

    def test_binary_arch_validation(self):
        with tempfile.TemporaryDirectory() as tmp:
            t = Path(tmp)
            elf_arm64 = t / 'elf-arm64'
            elf_x64 = t / 'elf-x64'
            elf_arm32 = t / 'elf-arm32'
            macho_arm64 = t / 'macho-arm64'
            macho_fat = t / 'macho-fat'
            pe_x64 = t / 'pe-x64.exe'
            script = t / 'mock.sh'

            _write_exec(elf_arm64, _fake_elf(183, is_64=True))
            _write_exec(elf_x64, _fake_elf(62, is_64=True))
            _write_exec(elf_arm32, _fake_elf(40, is_64=False))
            _write_exec(macho_arm64, _fake_macho(0x0100000C))
            _write_exec(macho_fat, _fake_macho_fat([0x01000007, 0x0100000C]))
            _write_exec(pe_x64, _fake_pe(0x8664))
            _write_exec(script, b'#!/bin/sh\nexit 0\n')

            ok, _ = official.check_binary_compatible(str(elf_arm64), 'linux', 'aarch64')
            self.assertTrue(ok)
            ok, msg = official.check_binary_compatible(str(elf_arm64), 'linux', 'x86_64')
            self.assertFalse(ok)
            self.assertIn('--backend demucs', msg)

            ok, _ = official.check_binary_compatible(str(elf_x64), 'linux', 'x86_64')
            self.assertTrue(ok)
            ok, _ = official.check_binary_compatible(str(elf_arm32), 'linux', 'armv7l')
            self.assertTrue(ok)
            ok, _ = official.check_binary_compatible(str(elf_arm32), 'linux', 'x86_64')
            self.assertFalse(ok)

            ok, _ = official.check_binary_compatible(str(macho_arm64), 'darwin', 'arm64')
            self.assertTrue(ok)
            ok, _ = official.check_binary_compatible(str(macho_arm64), 'darwin', 'x86_64')
            self.assertFalse(ok)
            ok, _ = official.check_binary_compatible(str(macho_fat), 'darwin', 'x86_64')
            self.assertTrue(ok)
            ok, _ = official.check_binary_compatible(str(macho_fat), 'darwin', 'arm64')
            self.assertTrue(ok)

            pe_arm64 = t / 'pe-arm64.exe'
            _write_exec(pe_arm64, _fake_pe(0xAA64))
            ok, _ = official.check_binary_compatible(str(pe_x64), 'win32', 'amd64')
            self.assertTrue(ok)
            ok, _ = official.check_binary_compatible(str(pe_x64), 'win32', 'arm64')  # Windows ARM64 x64 emulation
            self.assertTrue(ok)
            ok, _ = official.check_binary_compatible(str(pe_arm64), 'win32', 'amd64')
            self.assertFalse(ok)
            ok, _ = official.check_binary_compatible(str(pe_x64), 'linux', 'x86_64')
            self.assertFalse(ok)

            ok, _ = official.check_binary_compatible(str(script), 'linux', 'aarch64')
            self.assertTrue(ok)

    def test_cross_platform_auto_discovery_and_stems_home_isolation(self):
        with tempfile.TemporaryDirectory() as tmp:
            t = Path(tmp)
            # macOS: ENGINEX_STEMS_HOME must NOT clobber user_home ~/Library/Application Support/...
            mac_home = t / 'mac_home'
            mac_stems_home = t / 'custom_stems_home'
            mac_bin = mac_home / 'Library/Application Support/AIR Music Technology/EnginePrime/bin/stems-processor'
            _write_exec(mac_bin, _fake_macho(0x0100000C))
            found = official.find_official_processor(
                home=str(mac_home),
                stems_home=str(mac_stems_home),
                platform_sys='darwin',
                machine='arm64',
                env={'ENGINEX_STEMS_HOME': str(mac_stems_home)},
            )
            self.assertEqual(found, str(mac_bin))

            # macOS fallback into ~/.enginex-stems/official when Desktop app not installed
            mac_home2 = t / 'mac_home2'
            extracted_mac = mac_home2 / '.enginex-stems/official/stems-processor'
            _write_exec(extracted_mac, _fake_macho_fat([0x01000007, 0x0100000C]))
            found2 = official.find_official_processor(
                home=str(mac_home2),
                platform_sys='darwin',
                machine='x86_64',
                env={},
            )
            self.assertEqual(found2, str(extracted_mac))

            # Windows: %APPDATA% discovery when %LOCALAPPDATA% has nothing
            win_home = t / 'win_home'
            win_local = t / 'win_local'
            win_roaming = t / 'win_roaming'
            win_bin = win_roaming / 'AIR Music Technology/bin/stems-processor.exe'
            _write_exec(win_bin, _fake_pe(0x8664))
            found_win = official.find_official_processor(
                home=str(win_home),
                platform_sys='win32',
                machine='amd64',
                env={'LOCALAPPDATA': str(win_local), 'APPDATA': str(win_roaming)},
            )
            self.assertEqual(found_win, str(win_bin))

            # Explicit incompatible binary must NOT silently fall back to another discovered binary
            bad_bin = t / 'wrong-arch-bin'
            _write_exec(bad_bin, _fake_elf(183))  # Linux ELF on macOS arm64
            self.assertIsNone(
                official.find_official_processor(
                    explicit=str(bad_bin),
                    home=str(mac_home),
                    platform_sys='darwin',
                    machine='arm64',
                    env={},
                )
            )


class OfficialExtractionTest(unittest.TestCase):
    def test_extract_zip_with_siblings_permissions_and_zipslip_rejection(self):
        with tempfile.TemporaryDirectory() as tmp:
            t = Path(tmp)
            zpath = t / 'official.zip'
            with zipfile.ZipFile(zpath, 'w') as zf:
                zf.writestr('Engine/bin/stems-processor', _fake_elf(183))
                zf.writestr('Engine/bin/libNNPredictionDispatcher_on.so', b'fake-so')
                zf.writestr('Engine/bin/readme.md', b'not-a-sidecar')
            dest = t / 'out'
            installed = Path(
                official.extract_official_processor(
                    str(zpath), dest_dir=str(dest), platform_sys='linux', machine='aarch64'
                )
            )
            self.assertEqual(installed, dest / 'stems-processor')
            self.assertTrue(installed.is_file())
            self.assertTrue((dest / 'libNNPredictionDispatcher_on.so').is_file())
            self.assertFalse((dest / 'readme.md').exists())
            mode_bin = stat.S_IMODE(installed.stat().st_mode)
            mode_so = stat.S_IMODE((dest / 'libNNPredictionDispatcher_on.so').stat().st_mode)
            self.assertEqual(mode_bin & 0o755, 0o755)
            self.assertEqual(mode_so & 0o644, 0o644)

            # Reject Zip Slip path traversal
            bad_zip = t / 'evil.zip'
            with zipfile.ZipFile(bad_zip, 'w') as zf:
                zf.writestr('../escape/stems-processor', _fake_elf(183))
            with self.assertRaisesRegex(ValueError, 'path traversal'):
                official.extract_official_processor(
                    str(bad_zip), dest_dir=str(t / 'out2'), platform_sys='linux', machine='aarch64'
                )

    def test_extract_targz_and_tarslip_rejection(self):
        with tempfile.TemporaryDirectory() as tmp:
            t = Path(tmp)
            tgz = t / 'official.tar.gz'
            with tarfile.open(tgz, 'w:gz') as tf:
                for name, data in (
                    ('pkg/stems-processor', _fake_elf(183)),
                    ('pkg/model.onnx', b'weights'),
                ):
                    ti = tarfile.TarInfo(name=name)
                    ti.size = len(data)
                    tf.addfile(ti, io.BytesIO(data))
            dest = t / 'dest'
            installed = Path(
                official.extract_official_processor(
                    str(tgz), dest_dir=str(dest), platform_sys='linux', machine='aarch64'
                )
            )
            self.assertTrue(installed.is_file())
            self.assertTrue((dest / 'model.onnx').is_file())

            bad_tgz = t / 'evil.tar.gz'
            with tarfile.open(bad_tgz, 'w:gz') as tf:
                ti = tarfile.TarInfo(name='../../escape')
                ti.size = 4
                tf.addfile(ti, io.BytesIO(b'evil'))
            with self.assertRaisesRegex(ValueError, 'path traversal'):
                official.extract_official_processor(
                    str(bad_tgz), dest_dir=str(t / 'dest2'), platform_sys='linux', machine='aarch64'
                )

    def test_extract_http_url_and_reject_unsafe_redirect(self):
        with tempfile.TemporaryDirectory() as tmp:
            t = Path(tmp)
            payload = io.BytesIO()
            with zipfile.ZipFile(payload, 'w') as zf:
                zf.writestr('bin/stems-processor', _fake_elf(183))
            zip_bytes = payload.getvalue()

            class Handler(http.server.BaseHTTPRequestHandler):
                def log_message(self, *args):
                    pass

                def do_GET(self):
                    if self.path == '/official.zip':
                        self.send_response(200)
                        self.send_header('Content-Length', str(len(zip_bytes)))
                        self.end_headers()
                        self.wfile.write(zip_bytes)
                    elif self.path == '/bad-redirect':
                        self.send_response(302)
                        self.send_header('Location', 'file:///etc/passwd')
                        self.end_headers()
                    else:
                        self.send_response(404)
                        self.end_headers()

            with socketserver.TCPServer(('127.0.0.1', 0), Handler) as srv:
                port = srv.server_address[1]
                th = threading.Thread(target=srv.serve_forever, daemon=True)
                th.start()
                try:
                    dest = t / 'from-http'
                    installed = Path(
                        official.extract_official_processor(
                            f'http://127.0.0.1:{port}/official.zip',
                            dest_dir=str(dest),
                            platform_sys='linux',
                            machine='aarch64',
                        )
                    )
                    self.assertEqual(installed, dest / 'stems-processor')
                    self.assertTrue(installed.is_file())

                    with self.assertRaises((ValueError, urllib.error.HTTPError)):
                        official.extract_official_processor(
                            f'http://127.0.0.1:{port}/bad-redirect',
                            dest_dir=str(t / 'from-bad'),
                            platform_sys='linux',
                            machine='aarch64',
                        )
                finally:
                    srv.shutdown()

    def test_extract_signed_sqsh_with_azsi_header(self):
        if not shutil.which('mksquashfs') or not shutil.which('unsquashfs'):
            self.skipTest('mksquashfs/unsquashfs not installed')
        with tempfile.TemporaryDirectory() as tmp:
            t = Path(tmp)
            src = t / 'sqsh-src'
            _write_exec(src / 'stems-processor', _fake_elf(183))
            (src / 'libNNPredictionDispatcher_on.so').write_bytes(b'nn-lib')
            raw_sqsh = t / 'raw.sqsh'
            subprocess.run(['mksquashfs', str(src), str(raw_sqsh), '-quiet', '-noappend'], check=True)
            signed = t / 'stems-processor.sqsh.signed'
            signed.write_bytes(b'AZSI' + b'\x00' * 1020 + raw_sqsh.read_bytes())

            dest = t / 'sqsh-out'
            installed = Path(
                official.extract_official_processor(
                    str(signed), dest_dir=str(dest), platform_sys='linux', machine='aarch64'
                )
            )
            self.assertEqual(installed, dest / 'stems-processor')
            self.assertTrue((dest / 'libNNPredictionDispatcher_on.so').is_file())

    def test_extract_az0x_img_without_stems_processor_gives_clear_error(self):
        with tempfile.TemporaryDirectory() as tmp:
            t = Path(tmp)
            # Minimal synthetic AZ01 header pointing to empty rootfs blob
            img = t / 'STOCK-5.4.0.img'
            hdr = bytearray(128)
            hdr[0:4] = b'AZ01'
            img.write_bytes(bytes(hdr))
            with self.assertRaises(ValueError) as ctx:
                official.extract_official_processor(
                    str(img), dest_dir=str(t / 'out'), platform_sys='linux', machine='aarch64'
                )
            self.assertTrue(str(ctx.exception))

    def test_extract_mocked_macos_dmg_and_windows_msi(self):
        with tempfile.TemporaryDirectory() as tmp:
            t = Path(tmp)
            dmg = t / 'EngineDJ.dmg'
            dmg.write_bytes(b'fake-dmg')
            mount_dir = t / 'mounted'
            _write_exec(
                mount_dir / 'Engine DJ.app/Contents/Resources/stems-processor',
                _fake_macho(0x0100000C),
            )
            (mount_dir / 'Engine DJ.app/Contents/Resources/libnn.dylib').write_bytes(b'dylib-data')
            plist_bytes = (
                b'<?xml version="1.0" encoding="UTF-8"?>'
                b'<plist version="1.0"><dict><key>system-entities</key><array>'
                b'<dict><key>mount-point</key><string>' + str(mount_dir).encode() + b'</string></dict>'
                b'</array></dict></plist>'
            )

            def fake_run(cmd, **kwargs):
                prog = os.path.basename(cmd[0])
                if prog == 'hdiutil' and cmd[1] == 'attach':
                    return subprocess.CompletedProcess(cmd, 0, stdout=plist_bytes, stderr=b'')
                if prog == 'hdiutil' and cmd[1] == 'detach':
                    # Real macOS detaches & unmounts the volume immediately!
                    shutil.rmtree(mount_dir, ignore_errors=True)
                    return subprocess.CompletedProcess(cmd, 0, stdout=b'', stderr=b'')
                raise AssertionError(f'unexpected cmd {cmd}')

            with mock.patch.object(official.shutil, 'which', side_effect=lambda x: '/usr/bin/hdiutil' if x == 'hdiutil' else None), \
                 mock.patch.object(official.subprocess, 'run', side_effect=fake_run):
                dest = t / 'mac-out'
                installed = Path(
                    official.extract_official_processor(
                        str(dmg), dest_dir=str(dest), platform_sys='darwin', machine='arm64'
                    )
                )
                self.assertFalse(mount_dir.exists(), 'mock detach must have removed mount_dir')
                self.assertEqual(installed, dest / 'stems-processor')
                self.assertTrue(installed.is_file())
                self.assertTrue((dest / 'libnn.dylib').is_file())

            # Mocked Windows .msi via msiextract (verify stdout is captured so launcher $(...) stays clean)
            msi = t / 'EngineDJ.msi'
            msi.write_bytes(b'fake-msi')

            def fake_win_run(cmd, **kwargs):
                self.assertEqual(kwargs.get('stdout'), subprocess.PIPE)
                out_dir = Path(cmd[cmd.index('-C') + 1])
                _write_exec(out_dir / 'bin/stems-processor.exe', _fake_pe(0x8664))
                (out_dir / 'bin/nn.dll').write_bytes(b'dll')
                return subprocess.CompletedProcess(cmd, 0, stdout=b'msi noise', stderr=b'')

            with mock.patch.object(official.shutil, 'which', side_effect=lambda x: '/usr/bin/msiextract' if x == 'msiextract' else None), \
                 mock.patch.object(official.subprocess, 'run', side_effect=fake_win_run):
                dest_win = t / 'win-out'
                installed_win = Path(
                    official.extract_official_processor(
                        str(msi), dest_dir=str(dest_win), platform_sys='win32', machine='amd64'
                    )
                )
                self.assertEqual(installed_win, dest_win / 'stems-processor.exe')
                self.assertTrue((dest_win / 'nn.dll').is_file())

    def test_official_standalone_cli(self):
        with tempfile.TemporaryDirectory() as tmp:
            t = Path(tmp)
            zpath = t / 'cli.zip'
            with zipfile.ZipFile(zpath, 'w') as zf:
                zf.writestr('stems-processor', b'#!/bin/sh\nexit 0\n')
            dest = t / 'cli-dest'
            r = subprocess.run(
                [sys.executable, str(STEMS_DIR / 'official.py'), '--extract', str(zpath), '--dest', str(dest)],
                capture_output=True, text=True, check=True,
            )
            self.assertEqual(Path(r.stdout.strip()), dest / 'stems-processor')
            self.assertTrue((dest / 'stems-processor').is_file())


class OfficialNativeBridgeRegressionTest(unittest.TestCase):
    def _make_mock_official_child(self, path: Path, *, emit_midstream_zeros=True, non_zero_residual=True, pause_mid=0.0, done_header=b'done=true\n\n'):
        script = f'''#!{sys.executable}
import os, struct, sys, time
import numpy as np

# Record argv to a sidecar file if requested
argv_log = os.environ.get("MOCK_ARGV_LOG")
if argv_log:
    with open(argv_log, "w") as f:
        f.write("\\n".join(sys.argv[1:]) + "\\n")

out = sys.stdout.buffer
inp = sys.stdin.buffer

def read_hdr():
    fields = {{}}
    while True:
        line = inp.readline()
        if not line:
            return None if not fields else fields
        if line in (b"\\n", b"\\r\\n"):
            return fields
        k, _, v = line.strip().partition(b"=")
        fields[k] = v

out.write(b"preparing=initialising\\nsession=CAFEBABE12345678\\n\\n")
out.flush()
init = read_hdr()
assert init.get(b"session") == b"DEADBEEF87654321", f"bad proof: {{init}}"
ch = int(init[b"numChannels"])
out.write(b"preparing=started\\n\\n")
out.flush()
out.write(f"preparing=done\\nnumReturnChannels={{ch * 4}}\\n\\n".encode())
out.flush()

blocks = 0
while True:
    h = read_hdr()
    if h is None:
        break
    act = h.get(b"action")
    if act == b"block":
        n = int(h[b"numSamples"])
        raw = inp.read(n * ch * 4)
        mix = np.frombuffer(raw, dtype="<f4").reshape(ch, n)
        blocks += 1
        if {emit_midstream_zeros!r} and blocks <= 2:
            # Emulate real Engine 5.4.0 lookahead ticks
            out.write(b"returnFrames=0\\n\\n")
            out.flush()
        # 4 distinct stems: if non_zero_residual, sum != mix (real Engine residual=0 behavior!)
        v = mix * 0.25
        b = mix * 0.20
        d = mix * 0.15
        m = (mix * 0.10 + 0.12) if {non_zero_residual!r} else (mix - v - b - d)
        stems = np.concatenate([v, b, d, m], axis=0).astype("<f4")
        out.write(f"returnFrames={{n}}\\n\\n".encode() + stems.tobytes())
        out.flush()
        if {pause_mid!r} > 0 and blocks == 3:
            time.sleep({pause_mid!r})
    elif act == b"done":
        out.write({done_header!r})
        out.flush()
        break
'''
        _write_exec(path, script.encode('utf-8'))

    def _build_session_input(self, n_blocks=6, block_size=1024, rate=44100):
        total = n_blocks * block_size
        t = np.arange(total, dtype=np.float32) / rate
        x = np.stack((0.35 * np.sin(2 * np.pi * 440 * t), 0.25 * np.cos(2 * np.pi * 330 * t))).astype('<f4')
        req = (
            b'version=1.6.0\nnumChannels=2\nsampleRate=%d\nmaxBlockSize=%d\n'
            b'highQuality=1\nresidual=0\nnumThreads=1\nsession=DEADBEEF87654321\n\n'
        ) % (rate, block_size)
        for i in range(0, total, block_size):
            blk = np.ascontiguousarray(x[:, i:i + block_size])
            req += b'action=block\nnumSamples=%d\n\n' % blk.shape[1] + blk.tobytes()
        req += b'action=done\n\n'
        return req, x

    def test_packed4_preserves_nonzero_residual_4th_stem_and_hv_pv_forwarding(self):
        with tempfile.TemporaryDirectory() as tmp:
            t = Path(tmp)
            mock_bin = t / 'stems-processor'
            argv_log = t / 'argv.txt'
            self._make_mock_official_child(mock_bin, emit_midstream_zeros=True, non_zero_residual=True)

            req, x = self._build_session_input(n_blocks=5, block_size=512)
            out = io.BytesIO()
            env = {
                'ENGINEX_STEMS_AAC': '0',
                'ENGINEX_STEMS_PACKED_STEMS': '4',
                'ENGINEX_STEMS_HV': '1.2.3',
                'ENGINEX_STEMS_PV': '1.6.0',
                'MOCK_ARGV_LOG': str(argv_log),
            }
            with mock.patch.dict(os.environ, env):
                worker.serve_engine_native(str(mock_bin), worker.Input(io.BytesIO(req)), out)

            self.assertEqual(argv_log.read_text().splitlines(), ['-s', '-hv', '1.2.3', '-pv', '1.6.0'])

            src = io.BytesIO(out.getvalue())
            # 1. Exact greeting with session challenge
            g = _header_read(src)
            self.assertEqual(g.get(b'session'), b'CAFEBABE12345678')
            # 2. Collect preparing, numReturnChannels, and replies
            replies = 0
            zero_replies = 0
            stems_chunks = []
            saw_width = False
            while (h := _header_read(src)) is not None:
                if b'numReturnChannels' in h:
                    saw_width = True
                    self.assertEqual(int(h[b'numReturnChannels']), 8)
                elif b'returnFrames' in h:
                    replies += 1
                    n = int(h[b'returnFrames'])
                    if n == 0:
                        zero_replies += 1
                    else:
                        raw = src.read(n * 8 * 4)
                        self.assertEqual(len(raw), n * 8 * 4)
                        stems_chunks.append(np.frombuffer(raw, dtype='<f4').reshape(8, n))
            self.assertTrue(saw_width)
            # Bug 2 invariant: replies MUST strictly exceed input blocks (5) so deck sets p.final=true!
            self.assertGreater(replies, 5)
            self.assertGreaterEqual(zero_replies, 1)

            got = np.concatenate(stems_chunks, axis=1)
            self.assertEqual(got.shape, (8, x.shape[1]))
            # Bug 3 invariant: 4th stem (melody = channels 6:8) MUST equal official child's (0.10*x + 0.12),
            # NOT residual (x - 0.25*x - 0.20*x - 0.15*x = 0.40*x)!
            expected_melody = x * 0.10 + 0.12
            np.testing.assert_allclose(got[6:8], expected_melody, atol=1e-5)

            # Verify engine_aac.deck_planes with packed_stems=4 also preserves the 4th stem!
            dp4 = engine_aac.deck_planes(got.reshape(4, 2, -1), packed_stems=4)
            np.testing.assert_allclose(dp4[6:8], expected_melody, atol=1e-3)

    def test_native_completion_markers_and_split_whole_song_writes(self):
        class _PartialDst:
            def __init__(self, limit):
                self.limit = limit
                self.buf = bytearray()
                self.writes = 0

            def write(self, data):
                chunk = bytes(data[:self.limit])
                self.buf.extend(chunk)
                self.writes += 1
                return len(chunk)

            def flush(self):
                pass

        class _ZeroDst:
            def write(self, data):
                return 0

            def flush(self):
                pass

        hdr_dst = _PartialDst(limit=3)
        worker.header_write(hdr_dst, returnFrames=128, pcm=0)
        self.assertEqual(bytes(hdr_dst.buf), b'returnFrames=128\npcm=0\n\n')
        self.assertGreater(hdr_dst.writes, 1)
        with self.assertRaises(BrokenPipeError):
            worker.header_write(_ZeroDst(), returnFrames=0)

        with tempfile.TemporaryDirectory() as tmp:
            t = Path(tmp)
            mock_bin = t / 'stems-processor'
            self._make_mock_official_child(mock_bin, emit_midstream_zeros=False)
            req, _ = self._build_session_input(n_blocks=3, block_size=128)
            env = {'ENGINEX_STEMS_AAC': '0', 'ENGINEX_STEMS_PACKED_STEMS': '4'}
            ref_out = io.BytesIO()
            with mock.patch.dict(os.environ, env):
                worker.serve_engine_native(str(mock_bin), worker.Input(io.BytesIO(req)), ref_out)
            expected = ref_out.getvalue()

            partial = _PartialDst(limit=19)
            with mock.patch.dict(os.environ, env):
                worker.serve_engine_native(str(mock_bin), worker.Input(io.BytesIO(req)), partial)
            self.assertEqual(bytes(partial.buf), expected)
            self.assertGreater(partial.writes, 20)

            with self.assertRaises(BrokenPipeError):
                with mock.patch.dict(os.environ, env):
                    worker.serve_engine_native(str(mock_bin), worker.Input(io.BytesIO(req)), _ZeroDst())

        failure_markers = (
            b'done=failed\n\n',
            b'done=0\n\n',
            b'error=render failed\n\n',
            b'preparing=failed\n\n',
        )
        success_markers = (b'done=1\n\n', b'done=1234\n\n')
        for marker in failure_markers:
            with self.subTest(end_header=marker):
                with tempfile.TemporaryDirectory() as tmp:
                    mock_bin = Path(tmp) / 'stems-processor'
                    self._make_mock_official_child(mock_bin, emit_midstream_zeros=False, done_header=marker)
                    req, _ = self._build_session_input(n_blocks=2, block_size=64)
                    out = io.BytesIO()
                    with self.assertRaises(ValueError):
                        with mock.patch.dict(os.environ, env):
                            worker.serve_engine_native(str(mock_bin), worker.Input(io.BytesIO(req)), out)
                    self.assertNotIn(b'returnFrames=0\n\n', out.getvalue())

        for marker in success_markers:
            with self.subTest(end_header=marker):
                with tempfile.TemporaryDirectory() as tmp:
                    mock_bin = Path(tmp) / 'stems-processor'
                    self._make_mock_official_child(mock_bin, emit_midstream_zeros=False, done_header=marker)
                    req, x = self._build_session_input(n_blocks=2, block_size=64)
                    out = io.BytesIO()
                    with mock.patch.dict(os.environ, env):
                        worker.serve_engine_native(str(mock_bin), worker.Input(io.BytesIO(req)), out)
                    raw = out.getvalue()
                    self.assertNotIn(b'done=', raw)
                    self.assertTrue(raw.endswith(b'returnFrames=0\n\n'))
                    src = io.BytesIO(raw)
                    frames = 0
                    while (header := _header_read(src)) is not None:
                        if b'returnFrames' in header:
                            count = int(header[b'returnFrames'])
                            if count:
                                src.read(count * 8 * 4)
                                frames += count
                    self.assertEqual(frames, x.shape[1])

    def test_aac2_ordering_and_packet_ahead_of_reply_invariant(self):
        class LookaheadFakeEncoder:
            """Simulates PyAV AAC MDCT lookahead: emits packets only after 2048 frames buffered."""
            def __init__(self, fail_after=None):
                self.buffered = 0
                self.emitted_end = 0
                self.fail_after = fail_after
                self.total = 0

            def session(self):
                return b'S' + b'\x01' + b'\x00' * 38

            def encode(self, chunk):
                n = chunk.shape[-1]
                self.total += n
                if self.fail_after is not None and self.total > self.fail_after:
                    raise RuntimeError('boom')
                self.buffered += n
                pkts = []
                while self.buffered >= 2048:
                    pkt = struct.pack('<cBHIqq', b'P', 0, 0, 8, self.emitted_end, 1024) + b'\x55' * 8
                    self.emitted_end += 1024
                    self.buffered -= 1024
                    pkts.append(pkt)
                return pkts

            def finish(self):
                pkts = []
                while self.buffered > 0:
                    dur = min(1024, self.buffered)
                    pkts.append(struct.pack('<cBHIqq', b'P', 0, 0, 8, self.emitted_end, dur) + b'\x55' * 8)
                    self.emitted_end += dur
                    self.buffered -= dur
                pkts.append(struct.pack('<cBHIQ', b'E', 1, 0, 0, self.emitted_end))
                return pkts

        with tempfile.TemporaryDirectory() as tmp:
            t = Path(tmp)
            mock_bin = t / 'stems-processor'
            # Pause 80ms mid-stream to exercise the 50ms burst-idle flush path!
            self._make_mock_official_child(mock_bin, emit_midstream_zeros=True, non_zero_residual=True, pause_mid=0.08)

            # 8 blocks * 1024 frames at 8000 Hz = 1.024s; set AAC2_PCM_SECONDS=0.5s so both PCM and pcm=0 happen
            req, x = self._build_session_input(n_blocks=8, block_size=1024, rate=8000)
            out = io.BytesIO()
            with mock.patch.dict(os.environ, {'ENGINEX_STEMS_AAC': '2', 'ENGINEX_STEMS_PACKED_STEMS': '4'}), \
                 mock.patch.object(worker, 'engine_encoder', return_value=LookaheadFakeEncoder()):
                worker.serve_engine_native(str(mock_bin), worker.Input(io.BytesIO(req)), out)

            src = io.BytesIO(out.getvalue())
            events = []
            aac_end = 0
            replied_frames = 0
            replies_count = 0
            saw_num_ch = False
            saw_session_pkt = False
            while (h := _header_read(src)) is not None:
                if b'numReturnChannels' in h:
                    saw_num_ch = True
                    # Bug 1 invariant: numReturnChannels MUST arrive BEFORE 'S' packet!
                    self.assertFalse(saw_session_pkt, 'AAC session packet S arrived before numReturnChannels')
                    events.append('width')
                elif b'aac' in h:
                    msg = src.read(int(h[b'aac']))
                    if msg[:1] == b'S':
                        self.assertTrue(saw_num_ch, 'S arrived without numReturnChannels')
                        saw_session_pkt = True
                        events.append('S')
                    elif msg[:1] == b'P':
                        _, _, _, _, pts, dur = struct.unpack_from('<cBHIqq', msg, 0)
                        aac_end = max(aac_end, pts + dur)
                elif b'returnFrames' in h:
                    replies_count += 1
                    n = int(h[b'returnFrames'])
                    if n > 0:
                        if h.get(b'pcm') != b'0':
                            raw = src.read(n * 8 * 4)
                            self.assertEqual(len(raw), n * 8 * 4)
                        replied_frames += n
                        # Bug 4 invariant: AAC packets MUST already cover every replied frame!
                        self.assertGreaterEqual(
                            aac_end, replied_frames,
                            f'returnFrames ({replied_frames}) overtook AAC encoder ({aac_end})',
                        )
            self.assertEqual(replied_frames, x.shape[1])
            self.assertGreater(replies_count, 8)
            self.assertEqual(events[:2], ['width', 'S'])


class LauncherOfficialIntegrationTest(unittest.TestCase):
    def test_run_home_worker_sh_engine_extracts_package_and_skips_demucs(self):
        with tempfile.TemporaryDirectory() as tmp:
            t = Path(tmp)
            stems_dir = t / 'stems'
            stems_dir.mkdir()
            for name in ('run-home-worker.sh', 'worker.py', 'official.py', 'engine_aac.py'):
                dst = stems_dir / name
                dst.write_text((STEMS_DIR / name).read_text(encoding='utf-8'), encoding='utf-8')
                dst.chmod(0o755)

            # Build a mock official package (.zip) with a runnable script mock
            pkg_zip = t / 'official-pkg.zip'
            with zipfile.ZipFile(pkg_zip, 'w') as zf:
                zf.writestr('Engine/stems-processor', b'#!/bin/sh\nexit 0\n')
                zf.writestr('Engine/libmock.so', b'so')

            # Wire venv python3 directly to current sys.executable (has numpy) so no pip/network is used
            home_dir = t / 'home'
            venv_bin = home_dir / 'venv/bin'
            venv_bin.mkdir(parents=True)
            py_wrapper = venv_bin / 'python3'
            pip_log = t / 'pip.log'
            py_wrapper.write_text(
                f'#!/bin/sh\n'
                f'case "$*" in *"-m pip"*) echo "$*" >> {str(pip_log)!r}; exit 0 ;; esac\n'
                f'exec {sys.executable!r} "$@"\n',
                encoding='utf-8',
            )
            py_wrapper.chmod(0o755)

            stemsd_log = t / 'stemsd.log'
            stemsd_mock = stems_dir / 'enginex-stemsd'
            stemsd_mock.write_text(f'#!/bin/sh\nprintf "%s\\n" "$@" > {str(stemsd_log)!r}\nexit 0\n', encoding='utf-8')
            stemsd_mock.chmod(0o755)

            env = {k: v for k, v in os.environ.items() if not k.startswith('ENGINEX_')}
            env['ENGINEX_STEMS_HOME'] = str(home_dir)
            r = subprocess.run(
                ['/bin/sh', str(stems_dir / 'run-home-worker.sh'), 'engine', '--engine-stems-package', str(pkg_zip)],
                env=env, capture_output=True, text=True,
            )
            self.assertEqual(r.returncode, 0, r.stderr)
            installed = home_dir / 'official/stems-processor'
            self.assertTrue(installed.is_file(), f'expected extracted binary at {installed}')
            self.assertTrue((home_dir / 'official/libmock.so').is_file())
            if pip_log.exists():
                pip_calls = pip_log.read_text()
                self.assertNotIn('demucs', pip_calls)
                self.assertNotIn('torch', pip_calls)
            args = stemsd_log.read_text().splitlines()
            self.assertIn('-backend', args)
            self.assertEqual(args[args.index('-backend') + 1], 'engine')
            self.assertIn('-engine-stems-bin', args)
            self.assertEqual(Path(args[args.index('-engine-stems-bin') + 1]), installed)




class OfficialSecurityAndRobustnessTest(unittest.TestCase):
    def test_tar_symlink_chain_escape_poc_rejected(self):
        """P1 regression: exact 3-entry chain (x/a -> .., y -> x/a/.., y/evil.txt) must raise ValueError."""
        with tempfile.TemporaryDirectory() as tmp:
            t = Path(tmp)
            tar_path = t / 'symlink-chain.tar'
            with tarfile.open(tar_path, 'w') as tf:
                ti1 = tarfile.TarInfo('x/a')
                ti1.type = tarfile.SYMTYPE
                ti1.linkname = '..'
                tf.addfile(ti1)

                ti2 = tarfile.TarInfo('y')
                ti2.type = tarfile.SYMTYPE
                ti2.linkname = 'x/a/..'
                tf.addfile(ti2)

                ti3 = tarfile.TarInfo('y/evil.txt')
                data = b'pwned'
                ti3.size = len(data)
                tf.addfile(ti3, io.BytesIO(data))

            extract_root = t / 'extract'
            extract_root.mkdir()
            with self.assertRaises(ValueError):
                official._extract_tar(str(tar_path), str(extract_root))
            self.assertFalse((t / 'evil.txt').exists(), 'symlink-chain wrote outside extraction root!')

            # Also verify _extract_tar_zst re-raises security errors without falling back to system tar!
            with mock.patch.object(official, '_decompress_zstd', side_effect=lambda s, d, **kw: shutil.copyfile(tar_path, d)), \
                 mock.patch.object(official.subprocess, 'run') as mock_run:
                with self.assertRaises(ValueError):
                    official._extract_tar_zst(str(tar_path), str(t / 'zst-out'), str(t))
                mock_run.assert_not_called()

    def test_tar_hardlink_safe_copy_and_escape_rejection(self):
        with tempfile.TemporaryDirectory() as tmp:
            t = Path(tmp)
            good_tar = t / 'good-hardlink.tar'
            with tarfile.open(good_tar, 'w') as tf:
                data = _fake_elf(183)
                ti1 = tarfile.TarInfo('bin/real-proc')
                ti1.size = len(data)
                tf.addfile(ti1, io.BytesIO(data))
                ti2 = tarfile.TarInfo('bin/stems-processor')
                ti2.type = tarfile.LNKTYPE
                ti2.linkname = 'bin/real-proc'
                tf.addfile(ti2)
            dest = t / 'out-good'
            installed = Path(
                official.extract_official_processor(
                    str(good_tar), dest_dir=str(dest), platform_sys='linux', machine='aarch64'
                )
            )
            self.assertTrue(installed.is_file())
            self.assertFalse(installed.is_symlink())

            bad_tar = t / 'bad-hardlink.tar'
            with tarfile.open(bad_tar, 'w') as tf:
                ti = tarfile.TarInfo('bin/stems-processor')
                ti.type = tarfile.LNKTYPE
                ti.linkname = '../../../etc/passwd'
                tf.addfile(ti)
            with self.assertRaises(ValueError):
                official._extract_tar(str(bad_tar), str(t / 'out-bad'))

    def test_https_only_downgrade_block_and_sha256_pinning(self):
        import hashlib
        # Non-loopback plain HTTP must be rejected by default
        with self.assertRaisesRegex(ValueError, 'insecure http://'):
            official._validate_download_url('http://example.com/official.zip')

        # HTTPS -> HTTP downgrade redirect must be rejected
        handler = official._make_redirect_handler('https', allow_insecure_http=False)
        req = official.urllib.request.Request('https://example.com/official.zip')
        with self.assertRaisesRegex(ValueError, 'downgrade'):
            handler.redirect_request(req, None, 302, 'Found', {}, 'http://example.com/official.zip')

        # SHA-256 verification on local file and loopback HTTP download
        with tempfile.TemporaryDirectory() as tmp:
            t = Path(tmp)
            zpath = t / 'pinned.zip'
            with zipfile.ZipFile(zpath, 'w') as zf:
                zf.writestr('stems-processor', _fake_elf(183))
            good_sha = hashlib.sha256(zpath.read_bytes()).hexdigest()
            bad_sha = '0' * 64

            installed = Path(
                official.extract_official_processor(
                    str(zpath), dest_dir=str(t / 'ok'), platform_sys='linux', machine='aarch64',
                    expected_sha256=good_sha,
                )
            )
            self.assertTrue(installed.is_file())

            with self.assertRaisesRegex(ValueError, 'SHA-256 mismatch'):
                official.extract_official_processor(
                    str(zpath), dest_dir=str(t / 'bad'), platform_sys='linux', machine='aarch64',
                    expected_sha256=bad_sha,
                )

    def test_post_extraction_symlink_skip_in_tree_and_siblings(self):
        with tempfile.TemporaryDirectory() as tmp:
            t = Path(tmp)
            secret = t / 'secret.txt'
            secret.write_text('do-not-copy', encoding='utf-8')
            tree = t / 'extracted'
            (tree / 'a').mkdir(parents=True)
            (tree / 'b').mkdir(parents=True)
            # First directory has a malicious symlink named stems-processor -> secret
            os.symlink(str(secret), str(tree / 'a/stems-processor'))
            # Second directory has a real stems-processor + a malicious symlink sibling libevil.so -> secret
            _write_exec(tree / 'b/stems-processor', _fake_elf(183))
            os.symlink(str(secret), str(tree / 'b/libevil.so'))
            (tree / 'b/libreal.so').write_bytes(b'real-so')

            dest = t / 'dest'
            installed = Path(
                official.extract_official_processor(
                    str(tree), dest_dir=str(dest), platform_sys='linux', machine='aarch64'
                )
            )
            self.assertEqual(installed.read_bytes(), _fake_elf(183))
            self.assertTrue((dest / 'libreal.so').is_file())
            self.assertFalse((dest / 'libevil.so').exists(), 'symlink sibling must never be copied!')

    def test_decompression_bomb_byte_and_file_count_limits(self):
        with tempfile.TemporaryDirectory() as tmp:
            t = Path(tmp)
            zpath = t / 'big.zip'
            with zipfile.ZipFile(zpath, 'w', compression=zipfile.ZIP_DEFLATED) as zf:
                zf.writestr('stems-processor', b'A' * 4096)
            with self.assertRaisesRegex(ValueError, 'safety limit'):
                official._extract_zip(str(zpath), str(t / 'zout'), max_bytes=1024)

            tpath = t / 'many.tar'
            with tarfile.open(tpath, 'w') as tf:
                for i in range(5):
                    ti = tarfile.TarInfo(f'f{i}.bin')
                    ti.size = 4
                    tf.addfile(ti, io.BytesIO(b'1234'))
            with self.assertRaisesRegex(ValueError, 'maximum file count'):
                official._extract_tar(str(tpath), str(t / 'tout'), max_files=3)

            # Streaming zstd bomb check via mocked zstd stdout stream
            class _FakeProc:
                def __init__(self):
                    self.stdout = io.BytesIO(b'Z' * 4096)
                    self.returncode = 0
                    self.killed = False
                def kill(self):
                    self.killed = True
                def wait(self, timeout=None):
                    return 0
                def communicate(self, timeout=None):
                    return (b'', b'')

            fp = _FakeProc()
            zst_file = t / 'bomb.tar.zst'
            zst_file.write_bytes(official.ZSTD_MAGIC + b'\x00' * 16)
            with mock.patch.dict(sys.modules, {'compression': None, 'zstandard': None}), \
                 mock.patch.object(official.shutil, 'which', side_effect=lambda x: '/usr/bin/zstd' if x == 'zstd' else None), \
                 mock.patch.object(official.subprocess, 'Popen', return_value=fp):
                with self.assertRaisesRegex(ValueError, 'safety limit'):
                    official._decompress_zstd(str(zst_file), str(t / 'out.tar'), max_bytes=1024)
            self.assertTrue(fp.killed)
            self.assertFalse((t / 'out.tar').exists())

    def test_encoder_failure_preserves_strict_reply_order_and_thread_death_never_deadlocks(self):
        """P2-2 + P2-3 regression: mid-batch encoder error preserves strict FIFO order; fatal thread death never hangs."""
        import time

        def make_tagged_child(path: Path):
            script = fr'''#!{sys.executable}
import sys
import numpy as np
out, inp = sys.stdout.buffer, sys.stdin.buffer
def read_hdr():
    fields = {{}}
    while True:
        line = inp.readline()
        if not line:
            return None if not fields else fields
        if line in (b"\n", b"\r\n"):
            return fields
        k, _, v = line.strip().partition(b"=")
        fields[k] = v

out.write(b"preparing=initialising\nsession=1111222233334444\n\n")
out.flush()
init = read_hdr()
ch = int(init[b"numChannels"])
out.write(f"preparing=done\nnumReturnChannels={{ch * 4}}\n\n".encode())
out.flush()
idx = 0
while True:
    h = read_hdr()
    if h is None:
        break
    if h.get(b"action") == b"block":
        n = int(h[b"numSamples"])
        inp.read(n * ch * 4)
        idx += 1
        # Encode exact 1-based block index into channel 0 so any reordering is caught immediately!
        stems = np.full((ch * 4, n), float(idx) * 0.05, dtype="<f4")
        out.write(f"returnFrames={{n}}\n\n".encode() + stems.tobytes())
        out.flush()
    elif h.get(b"action") == b"done":
        out.write(b"done=true\n\n")
        out.flush()
        break
'''
            _write_exec(path, script.encode('utf-8'))

        class FailingOrderEncoder:
            """Delays first batch then raises RuntimeError (or BaseException when fatal=True)."""
            def __init__(self, fatal=False):
                self.fatal = fatal
                self.calls = 0

            def session(self):
                return b'S' + b'\x01' + b'\x00' * 38

            def encode(self, chunk):
                self.calls += 1
                time.sleep(0.06)
                if self.fatal:
                    raise SystemExit('simulated fatal encoder thread crash')
                raise RuntimeError('simulated mid-batch encoder failure')

            def finish(self):
                return []

        with tempfile.TemporaryDirectory() as tmp:
            t = Path(tmp)
            mock_bin = t / 'stems-processor'
            make_tagged_child(mock_bin)

            n_blocks = 12
            block_size = 512
            req = b'version=1.6.0\nnumChannels=2\nsampleRate=8000\nmaxBlockSize=512\nresidual=0\nsession=AAAA\n\n'
            zeros = np.zeros((2, block_size), dtype='<f4').tobytes()
            for _ in range(n_blocks):
                req += b'action=block\nnumSamples=512\n\n' + zeros
            req += b'action=done\n\n'

            for fatal in (False, True):
                with self.subTest(fatal=fatal):
                    out = io.BytesIO()
                    t0 = time.monotonic()
                    with mock.patch.dict(os.environ, {'ENGINEX_STEMS_AAC': '2', 'ENGINEX_STEMS_PACKED_STEMS': '4'}), \
                         mock.patch.object(worker, 'AAC2_BATCH_FRAMES', 1024), \
                         mock.patch.object(worker, 'engine_encoder', return_value=FailingOrderEncoder(fatal=fatal)):
                        worker.serve_engine_native(str(mock_bin), worker.Input(io.BytesIO(req)), out)
                    elapsed = time.monotonic() - t0
                    self.assertLess(elapsed, 5.0, 'serve_engine_native hung after encoder thread exit')

                    src = io.BytesIO(out.getvalue())
                    seen_tags = []
                    while (h := _header_read(src)) is not None:
                        if b'aac' in h:
                            src.read(int(h[b'aac']))
                        elif b'returnFrames' in h:
                            n = int(h[b'returnFrames'])
                            if n > 0:
                                self.assertNotEqual(h.get(b'pcm'), b'0')
                                raw = src.read(n * 8 * 4)
                                arr = np.frombuffer(raw, dtype='<f4').reshape(8, n)
                                tag = int(round(float(arr[0, 0]) / 0.05))
                                seen_tags.append(tag)
                    self.assertEqual(seen_tags, list(range(1, n_blocks + 1)),
                                     f'replies reordered or lost (fatal={fatal}): {seen_tags}')



    def test_inroot_soname_symlinks_materialized_and_explicit_local_symlink_allowed(self):
        """P2-2: valid in-root SONAME symlinks materialize as regular copies; explicit local symlink works."""
        with tempfile.TemporaryDirectory() as tmp:
            t = Path(tmp)
            # 1. Tar with valid SONAME symlinks (same-dir, ../lib relative, and 2-hop leaf chain)
            soname_tar = t / 'soname.tar'
            with tarfile.open(soname_tar, 'w') as tf:
                lib_bytes = b'REAL-SO-PAYLOAD-1.2.3'
                proc_bytes = _fake_elf(183)
                for name, data in (
                    ('lib/libx.so.1.2.3', lib_bytes),
                    ('bin/stems-processor', proc_bytes),
                ):
                    ti = tarfile.TarInfo(name)
                    ti.size = len(data)
                    tf.addfile(ti, io.BytesIO(data))
                for name, linkname in (
                    ('lib/libx.so.1', 'libx.so.1.2.3'),
                    ('bin/libx.so.1', '../lib/libx.so.1.2.3'),
                    ('bin/libx.so', 'libx.so.1'),
                ):
                    ti = tarfile.TarInfo(name)
                    ti.type = tarfile.SYMTYPE
                    ti.linkname = linkname
                    tf.addfile(ti)

            dest = t / 'dest-soname'
            installed = Path(
                official.extract_official_processor(
                    str(soname_tar), dest_dir=str(dest), platform_sys='linux', machine='aarch64'
                )
            )
            self.assertEqual(installed.read_bytes(), proc_bytes)
            for lib_name in ('libx.so.1', 'libx.so'):
                p = dest / lib_name
                self.assertTrue(p.is_file(), f'missing materialized SONAME {lib_name}')
                self.assertFalse(p.is_symlink(), f'{lib_name} should be materialized as regular file')
                self.assertEqual(p.read_bytes(), lib_bytes)

            # Verify SONAME materialization respects MAX_EXTRACT_BYTES bomb cap!
            with self.assertRaisesRegex(ValueError, 'safety limit'):
                official._extract_tar(str(soname_tar), str(t / 'dest-cap'), max_bytes=len(proc_bytes) + len(lib_bytes) + 5)

            # 2. Explicit user-chosen local symlink (e.g. /opt/homebrew/bin/stems-processor -> Cellar/bin/stems-processor)
            cellar = t / 'cellar/bin'
            brew_bin = t / 'homebrew/bin'
            brew_bin.mkdir(parents=True)
            _write_exec(cellar / 'stems-processor', _fake_macho(0x0100000C))
            (cellar / 'libnn.dylib').write_bytes(b'cellar-dylib')
            brew_link = brew_bin / 'stems-processor'
            os.symlink(str(cellar / 'stems-processor'), str(brew_link))

            dest_brew = t / 'dest-brew'
            installed_brew = Path(
                official.extract_official_processor(
                    str(brew_link), dest_dir=str(dest_brew), platform_sys='darwin', machine='arm64'
                )
            )
            self.assertTrue(installed_brew.is_file())
            self.assertFalse(installed_brew.is_symlink())
            self.assertEqual((dest_brew / 'libnn.dylib').read_bytes(), b'cellar-dylib')

    def test_stalled_child_on_failing_dst_cleans_up_promptly(self):
        """P2-1: stalled child blocked on stdout is terminated BEFORE closing pipes when dst fails."""
        import time

        with tempfile.TemporaryDirectory() as tmp:
            t = Path(tmp)
            stalled_bin = t / 'stems-processor'
            script = fr'''#!{sys.executable}
import sys
out, inp = sys.stdout.buffer, sys.stdin.buffer
out.write(b"preparing=initialising\nsession=AAAABBBBCCCCDDDD\n\n")
out.flush()
while True:
    line = inp.readline()
    if not line or line in (b"\n", b"\r\n"):
        break
out.write(b"preparing=done\nnumReturnChannels=8\n\n")
out.flush()
# Spam stdout continuously (would fill pipe buffer and block if parent didn't terminate child first!)
chunk = b"returnFrames=1024\n\n" + (b"\x00" * (1024 * 8 * 4))
while True:
    out.write(chunk)
    out.flush()
'''
            _write_exec(stalled_bin, script.encode('utf-8'))

            class BrokenDst:
                def __init__(self):
                    self.writes = 0
                def write(self, data):
                    self.writes += 1
                    if self.writes >= 3:
                        raise BrokenPipeError('simulated disconnected deck')
                    return len(data)
                def flush(self):
                    pass

            req = b'version=1.6.0\nnumChannels=2\nsampleRate=44100\nmaxBlockSize=1024\nsession=1111\n\naction=done\n\n'
            t0 = time.monotonic()
            with mock.patch.dict(os.environ, {'ENGINEX_STEMS_AAC': '0', 'ENGINEX_STEMS_PACKED_STEMS': '4'}):
                with self.assertRaises(BrokenPipeError):
                    worker.serve_engine_native(str(stalled_bin), worker.Input(io.BytesIO(req)), BrokenDst())
            elapsed = time.monotonic() - t0
            self.assertLess(elapsed, 3.0, f'cleanup after BrokenPipeError took {elapsed:.2f}s (stalled child not terminated promptly)')

    def test_child_ignoring_sigterm_is_killed_within_two_second_wait(self):
        """The existing stalled-child test passes on the old order too (SIGPIPE ends that child once the pipes
        close). A child that ignores SIGTERM and SIGPIPE only dies by the kill after terminate's wait, so the
        cleanup time is bounded by that wait: 2 s now, 5 s before (plus the pipe-close steps)."""
        import time

        with tempfile.TemporaryDirectory() as tmp:
            stubborn_bin = Path(tmp) / 'stems-processor'
            script = fr'''#!{sys.executable}
import signal, sys, time
signal.signal(signal.SIGTERM, signal.SIG_IGN)
signal.signal(signal.SIGPIPE, signal.SIG_IGN)
out, inp = sys.stdout.buffer, sys.stdin.buffer
out.write(b"preparing=initialising\nsession=AAAABBBBCCCCDDDD\n\n")
out.flush()
while True:
    line = inp.readline()
    if not line or line in (b"\n", b"\r\n"):
        break
out.write(b"preparing=done\nnumReturnChannels=8\n\n")
out.flush()
chunk = b"returnFrames=1024\n\n" + (b"\x00" * (1024 * 8 * 4))
try:
    for _ in range(4):
        out.write(chunk)
        out.flush()
except BaseException:
    pass  # a closed pipe (EPIPE) must not end this child: only the kill may
while True:
    time.sleep(60)
'''
            _write_exec(stubborn_bin, script.encode('utf-8'))

            class BrokenDst:
                def __init__(self):
                    self.writes = 0

                def write(self, data):
                    self.writes += 1
                    if self.writes >= 3:
                        raise BrokenPipeError('simulated disconnected deck')
                    return len(data)

                def flush(self):
                    pass

            req = b'version=1.6.0\nnumChannels=2\nsampleRate=44100\nmaxBlockSize=1024\nsession=1111\n\naction=done\n\n'
            t0 = time.monotonic()
            with mock.patch.dict(os.environ, {'ENGINEX_STEMS_AAC': '0', 'ENGINEX_STEMS_PACKED_STEMS': '4'}):
                with self.assertRaises(BrokenPipeError):
                    worker.serve_engine_native(str(stubborn_bin), worker.Input(io.BytesIO(req)), BrokenDst())
            elapsed = time.monotonic() - t0
            self.assertLess(elapsed, 4.0, f'cleanup took {elapsed:.2f}s: terminate must wait 2 s, then kill')


    def _run_bridge_with_child(self, frames, post_exit_sleep=0.0, in_blocks=2, block=4, tail=None):
        """Run serve_engine_native against a mock child that reads all input, answers `frames` frames in replies of at most one block, closes stdout and then sleeps post_exit_sleep seconds. Returns (output, elapsed, error)."""
        import time

        with tempfile.TemporaryDirectory() as tmp:
            child = Path(tmp) / 'stems-processor'
            script = f'''#!{sys.executable}
import os, sys, time
from struct import pack
sys.stdin.buffer.read()
a = sys.stdout.buffer
a.write(b"preparing=done\\nnumReturnChannels=8\\n\\n")
left = {frames}
while left > 0:
    n = min(left, {block})
    a.write(b"returnFrames=%d\\n\\n" % n + pack("<f", 0.25) * (n * 8))
    left -= n
a.flush()
os.close(1)
{tail if tail is not None else 'time.sleep(%r)' % post_exit_sleep}
'''
            _write_exec(child, script.encode('utf-8'))
            packet = b'action=block\nnumSamples=%d\n\n' % block + struct.pack('<%df' % (2 * block), *([0.25] * (2 * block)))
            req = (b'numChannels=2\nsampleRate=44100\nmaxBlockSize=%d\n\n' % block) + packet * in_blocks + b'action=done\n\n'
            out = io.BytesIO()
            err = None
            t0 = time.monotonic()
            with mock.patch.dict(os.environ, {'ENGINEX_STEMS_AAC': '0', 'ENGINEX_STEMS_PACKED_STEMS': '4'}):
                try:
                    worker.serve_engine_native(str(child), worker.Input(io.BytesIO(req)), out)
                except Exception as exc:  # the test inspects it
                    err = exc
            return out.getvalue(), time.monotonic() - t0, err

    def test_short_render_with_exit_zero_is_not_reported_as_success(self):
        """107 P1: a child that read 8 frames, answered 4 and exited 0 must not get padded replies and a final
        zero (which tell the deck the render is whole). The bridge fails; the Go side then falls back."""
        out, _, err = self._run_bridge_with_child(frames=4)
        self.assertIsInstance(err, ValueError)
        self.assertIn('4 of 8 frames', str(err))
        self.assertNotIn(b'returnFrames=0\n\n', out, 'no padding or final reply for a short render')

    def test_native_bridge_without_sigkill(self):
        """Windows exposes SIGTERM but not SIGKILL. Keep both real child exit paths."""
        signals = mock.Mock(spec=['SIGTERM'], SIGTERM=15)
        # Run the synthetic processor via Python; Windows cannot execute its shebang.
        with mock.patch.object(worker, 'signal', signals), \
                mock.patch.object(official, 'launch_command', lambda path, args: [sys.executable, path]):
            out, _, err = self._run_bridge_with_child(frames=8)
            self.assertIsNone(err)
            self.assertTrue(out.endswith(b'returnFrames=0\n\n'))
            out, _, err = self._run_bridge_with_child(frames=8, tail='os._exit(37)')
            self.assertIsInstance(err, ValueError)
            self.assertIn('status 37', str(err))
            self.assertFalse(out.endswith(b'returnFrames=0\n\n'))

    def test_complete_render_still_ends_with_its_final_reply(self):
        """Control for the short-render test: 8 of 8 frames answered is a success with the final zero."""
        out, _, err = self._run_bridge_with_child(frames=8)
        self.assertIsNone(err)
        self.assertTrue(out.endswith(b'returnFrames=0\n\n'))

    def test_child_that_closes_stdout_then_keeps_working_is_bounded(self):
        """107 P2: after stdout EOF the bridge waited without a bound for the child (3.06 s for a child working
        3 s). It now waits 2 s, then terminates, as the cleanup does."""
        out, elapsed, err = self._run_bridge_with_child(frames=8, post_exit_sleep=6.0)
        self.assertIsNone(err)
        self.assertLess(elapsed, 3.5, f'bridge held for {elapsed:.2f}s after stdout EOF')
        self.assertTrue(out.endswith(b'returnFrames=0\n\n'))

    def test_complete_render_then_exit_status_from_term_handler_is_reported(self):
        """107 round 2, P2: a child that wrote all 8 frames, closed stdout and then reports status 37 from its TERM
        handler failed on the baseline and must not be turned into a success by the bounded wait."""
        tail = 'import signal\nsignal.signal(signal.SIGTERM, lambda *a: os._exit(37))\ntime.sleep(30)'
        out, elapsed, err = self._run_bridge_with_child(frames=8, tail=tail)
        self.assertIsInstance(err, ValueError)
        self.assertIn('status 37', str(err))
        self.assertLess(elapsed, 4.5)
        self.assertFalse(out.endswith(b'returnFrames=0\n\n'), 'no final reply after a failing child')

    def test_complete_render_then_natural_exit_37_after_the_first_wait_is_reported(self):
        """107 round 2, P2: the child ignores TERM and exits 37 by itself 3 s after closing stdout (inside the wait
        that follows TERM): its own status, not our reap."""
        tail = 'import signal\nsignal.signal(signal.SIGTERM, signal.SIG_IGN)\ntime.sleep(3)\nos._exit(37)'
        out, elapsed, err = self._run_bridge_with_child(frames=8, tail=tail)
        self.assertIsInstance(err, ValueError)
        self.assertIn('status 37', str(err))

    def test_complete_render_reaped_by_our_term_or_kill_is_still_a_success(self):
        """Control: our own TERM (default handler) or KILL (TERM ignored) ending a complete, lingering child is the
        bounded cleanup, not a failure."""
        out, _, err = self._run_bridge_with_child(frames=8, post_exit_sleep=30.0)
        self.assertIsNone(err)
        self.assertTrue(out.endswith(b'returnFrames=0\n\n'))
        tail = 'import signal\nsignal.signal(signal.SIGTERM, signal.SIG_IGN)\ntime.sleep(30)'
        out, _, err = self._run_bridge_with_child(frames=8, tail=tail)
        self.assertIsNone(err)
        self.assertTrue(out.endswith(b'returnFrames=0\n\n'))


if __name__ == '__main__':
    unittest.main()
