"""Synthetic activity only: timing, suppression and the optional MP4 padding used by Vocal Radar."""
import contextlib
import io
import os
import struct
import sys
import tempfile
import unittest
import zlib
from pathlib import Path
from unittest import mock

import drive_stems as d

try:
    import numpy as np
except ImportError:
    np = None


@unittest.skipIf(np is None, 'needs NumPy')
class VocalActivity(unittest.TestCase):
    def test_sample_clock_and_leakage(self):
        for rate in d.RATES:
            with self.subTest(rate=rate):
                edge = lambda i: rate * i // 8
                y = np.zeros((4, 2, edge(4) + 1), dtype=np.float32)
                y[0, :, edge(1):edge(2)] = .1
                y[0, :, edge(2):edge(3)] = .001  # very quiet tail
                y[0, :, edge(3):edge(4)] = .04
                y[2, :, edge(3):edge(4)] = .5    # residual drums, not a lead vocal
                y[0, :, -1] = .1
                original = y.copy()
                radar = d.VocalEnvelope(rate)
                for i in range(0, y.shape[-1], 137):
                    radar.feed(y[:, :, i:i + 137])
                self.assertEqual(radar.finish(y.shape[-1]), bytes([0, 100, 0, 0, 100]))
                np.testing.assert_array_equal(y, original)

    def test_last_frame_after_fractional_boundary(self):
        for rate in d.RATES:
            for n in (rate // 8, rate // 8 + 1):
                radar = d.VocalEnvelope(rate)
                radar.feed(np.zeros((4, 2, n), dtype=np.float32))
                self.assertEqual(len(radar.finish(n)), (n * 8 + rate - 1) // rate)

    def test_no_partial_envelope(self):
        for samples, frames in [(1001, 1001), (999, 1000), (1000, 1000)]:
            radar = d.VocalEnvelope(8000)
            radar.MAX_BINS = 1
            y = np.zeros((4, 2, samples), dtype=np.float32)
            if samples == frames == 1000:
                y[2, 0, -1] = np.nan
            radar.feed(y)
            self.assertEqual(radar.finish(frames), b'')


class RadarPadding(unittest.TestCase):
    @staticmethod
    def file(levels, limit=None):
        out = io.BytesIO()
        writer = d.StemsFile(out, 8000, limit)
        for i in range(3):
            writer.packet(bytes([i + 1]) * 144)
        writer.finish(2000, levels)
        return out.getvalue()

    def test_only_moov_size_changes(self):
        old, new = self.file(b''), self.file(bytes([0, 100]))
        at = 36 + struct.unpack_from('>I', old, 36)[0]
        self.assertEqual(new[:at], old[:at])
        self.assertEqual(new[at + 4:len(old)], old[at + 4:])
        self.assertEqual(struct.unpack_from('>I4s', new, at), (len(new) - at, b'moov'))
        self.assertEqual(struct.unpack_from('>I4s', new, len(old)), (30, b'free'))
        self.assertEqual(new[-22:-20], bytes([0, 100]))
        magic, ms, count, check = struct.unpack_from('>8sIII', new, -20)
        self.assertEqual((magic, ms, count), (b'EXVR0001', 250, 2))
        self.assertEqual(check, zlib.crc32(new[44:76] + new[at-32:at] + struct.pack('>I', at-44) + new[-22:-4]))
        self.assertEqual(self.file(bytes([0, 100]), len(old)), old)
        self.assertEqual(self.file(bytes([0, 101])), old)
        self.assertEqual(self.file(bytes([0])), old)


class RadarSidecars(unittest.TestCase):
    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.root = Path(folder.name)
        self.lib = self.root / 'Engine Library'
        self.ours = self.lib / d.OURS
        self.ours.mkdir(parents=True)
        self.db = self.lib / 'Database2' / 'm.db'
        self.db.parent.mkdir()
        self.db.write_bytes(b'not a database: do not open')
        self.render = self.ours / '18 11111111-AAAA-bbbb-cccc-222222222222.stems'
        self.old = RadarPadding.file(b'')
        self.render.write_bytes(self.old)
        self.side = self.ours / (self.render.name + '.exvr')
        self.levels = bytes([0, 100])
        env = mock.patch.dict(os.environ, ENGINEX_STEMS_HOME=str(self.root / 'home'))
        env.start()
        self.addCleanup(env.stop)

    def test_packet_bound_hint_without_changing_the_render_or_receipt(self):
        receipt = self.ours / 'made.tsv'
        receipt.write_bytes(b'render receipt\n')
        before = {p: (p.stat().st_mtime_ns, p.read_bytes()) for p in (self.db, self.render, receipt)}
        with mock.patch.object(d, '_radar_levels', return_value=self.levels) as decode:
            self.assertEqual(d.radar_drive(self.root), 1)
            self.assertEqual(self.side.read_bytes(), RadarPadding.file(self.levels)[len(self.old):])
            self.assertEqual(d.radar_drive(self.lib), 0)  # already current: do not decode twice
            self.assertEqual(decode.call_count, 1)
            self.assertEqual((self.render.stat().st_mtime_ns, self.render.read_bytes()), before[self.render])
            self.render.write_bytes(self.old[:61] + b'x' + self.old[62:])
            self.assertEqual(d.radar_drive(self.root), 1)
            self.assertNotEqual(self.side.read_bytes(), RadarPadding.file(self.levels)[len(self.old):])
        for p in (receipt, self.db):
            self.assertEqual((p.stat().st_mtime_ns, p.read_bytes()), before[p])
        self.assertEqual(self.render.read_bytes(), self.old[:61] + b'x' + self.old[62:])

    def test_already_annotated_native_owned_or_not_our_old_index(self):
        native = self.lib / 'Stems'
        native.mkdir()
        other = native / self.render.name.lower()
        other.write_bytes(b'prefer the native render')
        with mock.patch.object(d, '_radar_levels') as decode:
            self.assertEqual(d.radar_drive(self.root), 0)
            self.assertEqual(other.read_bytes(), b'prefer the native render')
            other.unlink()
            for blob in (RadarPadding.file(self.levels), self.old + d.box(b'free', b''), self.old[:-1],
                         self.old.replace(d.MARK, b'!' * 16), self.old.replace(b'trak', b'junk'),
                         self.old.replace(b'stco', b'xxxx'), self.old.replace(d.sound_config(8000), d.sound_config(16000))):
                self.render.write_bytes(blob)
                self.assertEqual(d.radar_drive(self.root), 0)
                self.assertFalse(self.side.exists())
            decode.assert_not_called()

    def test_no_links_or_directories(self):
        self.side.mkdir()
        with mock.patch.object(d, '_radar_levels') as decode:
            self.assertEqual(d.radar_drive(self.root), 0)
            self.side.rmdir()
            try:
                self.side.symlink_to(self.db)
            except OSError:
                self.skipTest('links not available')
            self.assertEqual(d.radar_drive(self.root), 0)
            self.assertTrue(self.side.is_symlink())
            self.side.unlink()
            saved = self.ours / 'original'
            self.render.rename(saved)
            self.render.symlink_to(saved)
            self.assertEqual(d.radar_drive(self.root), 0)
            self.assertFalse(self.side.exists())
            decode.assert_not_called()

    def test_path_and_open_handle_can_report_different_windows_ctimes(self):
        def stamp(ctime, **changes):
            fields = dict(st_dev=1, st_ino=2, st_size=3, st_mtime_ns=4, st_birthtime_ns=5, st_ctime_ns=ctime)
            return d._radar_stamp(mock.Mock(**dict(fields, **changes)))

        with mock.patch.object(d, 'os') as platform:
            platform.name = 'nt'
            self.assertEqual(stamp(5), stamp(6))
            for key in ('st_dev', 'st_ino', 'st_size', 'st_mtime_ns', 'st_birthtime_ns'):
                self.assertNotEqual(stamp(5), stamp(6, **{key: 7}), key)
            platform.name = 'posix'
            self.assertNotEqual(stamp(5), stamp(6))

    def test_skip_replacement_and_clean_up_failed_sync(self):
        def change(*_):
            self.render.write_bytes(b'replacement')
            return self.levels
        with mock.patch.object(d, '_radar_levels', change):
            self.assertEqual(d.radar_drive(self.root), 0)
        self.assertEqual(self.render.read_bytes(), b'replacement')
        self.render.write_bytes(self.old)
        with mock.patch.object(d, '_radar_levels', return_value=self.levels), mock.patch.object(d, 'to_the_drive', side_effect=OSError('full')):
            with self.assertRaises(OSError):
                d.radar_drive(self.root)
        self.assertEqual(list(self.ours.iterdir()), [self.render])
        self.assertEqual(self.render.read_bytes(), self.old)

    def test_no_implicit_drive_render_or_download(self):
        with contextlib.redirect_stderr(io.StringIO()), contextlib.redirect_stdout(io.StringIO()):
            with self.assertRaises(SystemExit):
                d.main(['--radar'])
            with self.assertRaises(SystemExit):
                d.main(['--drive', str(self.root), '--radar', '--better'])
            with mock.patch.dict(sys.modules, av=None), mock.patch.object(d, 'ask_worker') as worker:
                self.assertEqual(d.main(['--drive', str(self.root), '--radar']), 1)
                worker.assert_not_called()
        self.assertEqual(list(self.ours.iterdir()), [self.render])

    @unittest.skipIf(np is None, 'needs NumPy')
    def test_aac_delay_final_padding_packet_marker_and_layout(self):
        codec = mock.Mock()
        frame = mock.Mock(sample_rate=8000, samples=1024, is_corrupt=False)
        frame.layout.name = 'octagonal'
        frame.layout.channels = tuple(range(8))
        codec.CodecContext.create.return_value.decode.return_value = [frame]
        packed = mock.Mock()
        # 2,000 frames: no voice for the first 125 ms, then voice; ignore the last 48 samples.
        samples = np.zeros((2048, 8), dtype=np.float32)
        samples[1000:2000, 0] = .25
        packed.to_ndarray.side_effect = [samples[:1024], samples[1024:]]
        codec.AudioResampler.return_value.resample.return_value = [packed]
        with mock.patch.dict(sys.modules, av=codec):
            f = io.BytesIO(self.old)
            rate, frames, sizes, _ = d._radar_index(f)
            self.assertEqual(d._radar_levels(f, rate, frames, sizes), self.levels)
            self.assertEqual(codec.Packet.call_count, 3)
            self.assertEqual(packed.to_ndarray.call_count, 2)
            codec.AudioResampler.assert_called_once_with(format='flt', layout='octagonal', rate=rate)
            frame.layout.name = '8 channels'
            f.seek(44)
            packed.to_ndarray.side_effect = [samples[:1024], samples[1024:]]
            self.assertEqual(d._radar_levels(f, rate, frames, sizes), self.levels)
            codec.AudioResampler.assert_called_with(format='flt', layout='8 channels', rate=rate)
            second = 44 + sizes[0]
            unmarked = io.BytesIO(self.old[:second] + b'?' + self.old[second+1:])
            unmarked.seek(44)
            with self.assertRaisesRegex(d.LeftOut, 'unmarked'):
                d._radar_levels(unmarked, rate, frames, sizes)
            f.seek(44)
            for wrong in ('stereo', '7.1'):
                frame.layout.name = wrong
                with self.assertRaisesRegex(d.LeftOut, 'layout'):
                    d._radar_levels(f, rate, frames, sizes)
                f.seek(44)
            other = mock.Mock(sample_rate=8000, samples=1024, is_corrupt=False)
            other.layout.name = 'octagonal'
            other.layout.channels = frame.layout.channels
            frame.layout.name = '8 channels'
            codec.CodecContext.create.return_value.decode.side_effect = [[frame], [other]]
            with self.assertRaisesRegex(d.LeftOut, 'layout'):
                d._radar_levels(f, rate, frames, sizes)

    @unittest.skipIf(np is None, 'needs NumPy')
    def test_only_the_first_stereo_pair_drives_the_radar(self):
        try:
            from engine_aac import EngineEncoder
            enc = EngineEncoder(44100, 2, packed_stems=4)
        except (ImportError, RuntimeError) as exc:
            self.skipTest(str(exc))
        # Eight consecutive half-second bursts, each on just one different plane.
        n = 44100 // 2
        planes = np.zeros((8, 8 * n), dtype=np.float32)
        burst = .25 * np.sin(np.arange(n) * (2 * np.pi * 410 / 44100))
        for i in range(8):
            planes[i, i * n:(i + 1) * n] = burst
        with self.render.open('wb') as f:
            writer = d.StemsFile(f, 44100)
            for msg in enc.encode(planes.reshape(4, 2, -1)) + enc.finish():
                if msg[:1] == b'P':
                    writer.packet(msg[-struct.unpack_from('<I', msg, 4)[0]:])
            writer.finish(8 * n)
        before = self.render.read_bytes()
        # A skipped drive entry is normally not a CLI error. Exercise the decoder
        # separately so unsupported channel layouts cannot pass as an empty drive.
        with self.render.open('rb') as f:
            rate, frames, sizes, _ = d._radar_index(f)
            decoded = d._radar_levels(f, rate, frames, sizes)
        with contextlib.redirect_stdout(io.StringIO()) as report:
            self.assertEqual(d.main(['--drive', str(self.root), '--radar']), 0)
        self.assertEqual(before, self.render.read_bytes())
        self.assertTrue(self.side.is_file(), report.getvalue())
        levels = self.side.read_bytes()[8:-20]
        self.assertEqual(levels, decoded)
        self.assertEqual(len(levels), 32)
        self.assertEqual(list(levels[2::4]), [100, 100, 0, 0, 0, 0, 0, 0])
