"""EXLS v1, without network access, model downloads or a vendor executable."""
import io
import os
from pathlib import Path
import struct
import subprocess
import sys
import threading
from types import SimpleNamespace
import unittest
from unittest import mock

import numpy as np

import worker


HERE = Path(__file__).resolve().parent
REQUEST = struct.Struct('<4sHHQqqIHHIIII')
RESPONSE = struct.Struct('<4sHHQqIIHBBI')
PCM = np.array([[17, -18], [-32768, 32767], [8192, -16384], [-555, 311],
                [33, -44], [361, 999]], dtype='<i2')
GEN = (1 << 64) - 3
START = (1 << 32) + 12


def header(generation=GEN, start=START, rate=48000, channels=2,
           left=1, right=2, core=3, total=START + 5):
    return REQUEST.pack(b'EXLS', 1, 0, generation, start, total, rate,
                        channels, 0, left, right, core, 0)


def separate(x, rate):
    return np.stack([x * gain for gain in (.5, .25, .125, .125)])


def quantized(planes):
    return np.rint(np.clip(planes, -1, 1) * 32767).astype('<i2')


class LiveStemsTests(unittest.TestCase):
    def test_stereo_layout_context_and_residual(self):
        self.assertEqual((REQUEST.size, RESPONSE.size), (56, 40))
        source = io.BytesIO(header() + PCM.tobytes())
        out = io.BytesIO()
        model = mock.Mock(side_effect=separate)
        worker.serve_segments(source, out, model)
        model.assert_called_once()
        x, rate = model.call_args[0]
        self.assertEqual((x.dtype, rate), (np.float32, 48000))
        np.testing.assert_array_equal(x, PCM.T.astype(np.float32) / 32768.)
        raw = out.getvalue()
        self.assertEqual(raw[:40], RESPONSE.pack(b'EXLR', 1, 0, GEN, START, 3, 48000,
                                                 2, 3, 0, 36))
        planes = np.frombuffer(raw[40:], '<i2').reshape(3, 3, 2)
        core = PCM[1:4].astype(np.float32) / 32768.
        np.testing.assert_array_equal(planes, quantized(np.stack([core*.5, core*.25, core*.125])))
        # Compare the reconstructed fourth stem to the known fourth plane, not
        # just to the same residual algebra used on the deck.
        melody = core - planes.astype(np.float32).sum(axis=0) / 32768.
        np.testing.assert_allclose(melody, core*.125, atol=3/32768., rtol=0)
        np.testing.assert_allclose(planes.sum(axis=0) + quantized(core*.125),
                                   PCM[1:4], atol=3, rtol=0)

    def test_mono_large_segment_single_call_clip_and_order(self):
        n = 8000 * 9
        req = header(start=0, total=n, left=0, right=0, core=n, channels=1, rate=8000)
        pcm = np.zeros(n, dtype='<i2')
        pcm[:3] = [-32768, 32767, 8192]
        model = mock.Mock(side_effect=lambda x, rate: np.stack([2*x, -2*x, x]))
        out = io.BytesIO()
        worker.serve_segments(io.BytesIO(req + pcm.tobytes()), out, model)
        model.assert_called_once()
        raw = out.getvalue()
        self.assertEqual(RESPONSE.unpack(raw[:40]), (b'EXLR', 1, 0, GEN, 0, n, 8000,
                                                      1, 3, 0, n * 6))
        np.testing.assert_array_equal(np.frombuffer(raw[40:], '<i2').reshape(3, n)[:, :3],
                                      [[-32767, 32767, 16384], [32767, -32767, -16384],
                                       [-32767, 32766, 8192]])

    def test_malformed_header_rejected_before_pcm(self):
        serve = worker.serve_segments
        base = REQUEST.unpack(header())
        wrong = [(0, b'BAD!'), (1, 2), (2, 1), (4, -1), (4, 0), (5, 0),
                 (5, START+2), (5, START+4), (6, 7999), (6, 192001),
                 (7, 0), (7, 3), (8, 1), (11, 0), (12, 1)]
        invalid = [REQUEST.pack(*base[:idx], val, *base[idx+1:]) for idx, val in wrong]
        invalid.extend([
            header(total=START+12000000, left=0, right=0, core=48000*60+1),
            header(total=START+12000000, rate=192000, left=0, right=0, core=3000000),
            header(total=START+12000000, rate=192000, left=9000000, right=0, core=4),
            header(total=(1 << 63)-1, left=2**32-1, right=2**32-1, core=2**32-1),
        ])
        model = mock.Mock()
        for raw in invalid:
            with self.subTest(fields=REQUEST.unpack(raw)):
                src, out = io.BytesIO(raw + b'untouched'), io.BytesIO()
                with self.assertRaises(ValueError):
                    serve(src, out, model)
                self.assertEqual(src.tell(), 56)
                resp = RESPONSE.unpack(out.getvalue())
                self.assertEqual(resp[:2], (b'EXLR', 1))
                self.assertNotEqual(resp[2], 0)
                self.assertEqual(resp[-1], 0)
        model.assert_not_called()

    def test_truncated_header_or_payload_not_clean_eof(self):
        serve = worker.serve_segments
        model = mock.Mock()
        out = io.BytesIO()
        serve(io.BytesIO(), out, model)
        self.assertEqual(out.getvalue(), b'')
        with self.assertRaises(ValueError):
            serve(io.BytesIO(header()[:-1]), out, model)
        self.assertEqual(out.getvalue(), b'')
        with self.assertRaises(ValueError):
            serve(io.BytesIO(header() + PCM.tobytes()[:-1]), out, model)
        resp = RESPONSE.unpack(out.getvalue())
        self.assertEqual(resp[3:5], (GEN, START))
        self.assertNotEqual(resp[2], 0)
        self.assertEqual(resp[-1], 0)
        model.assert_not_called()

    def test_model_failure_is_framed_and_next_request_recovers(self):
        class Fragments(io.BytesIO):
            def read(self, size):
                return super().read(min(size, 3))

        x = PCM.T.astype('f4') / 32768.
        model = mock.Mock(side_effect=[RuntimeError('busy'), np.zeros((4, 2, 5)),
                                       np.full((4, 2, 6), np.nan), separate(x, 48000)])
        raw = b''.join(header(generation=i) + PCM.tobytes() for i in range(4))
        out = io.BytesIO()
        worker.serve_segments(Fragments(raw), out, model)
        out.seek(0)
        for i in range(4):
            resp = RESPONSE.unpack(out.read(40))
            self.assertEqual(resp[3:5], (i, START))
            self.assertEqual(resp[2] == 0, i == 3)
            self.assertEqual(resp[-1], 36 if i == 3 else 0)
        self.assertEqual(len(out.read()), 36)

    def test_cli_rejects_explicit_and_resolved_hpss(self):
        for args in ([str(HERE / 'worker.py'), '--backend', 'hpss'],
                     ['-c', 'import worker; worker.available_engine=lambda:None; '
                      'raise SystemExit(worker.main())', '--backend', 'auto']):
            with self.subTest(backend=args[-1]):
                p = subprocess.run([sys.executable, *args, '--segment-server'], cwd=HERE,
                                   input=b'', capture_output=True, timeout=15)
                self.assertEqual(p.returncode, 1, p.stderr)
                self.assertIn(b'hpss', p.stderr.lower())
                self.assertIn(b'external', p.stderr.lower())
                self.assertEqual(p.stdout, b'')

    def test_cli_warm_model_flush_before_eof_and_generation_echo(self):
        # Cross real pipes. Deliberately print in the loader: even its startup
        # messages must not leak into binary stdout.
        code = """
import worker, numpy as np
def load():
    print('loaded once')
    return lambda x, rate: np.stack([x, x*.5, x*.25, x*.125])
worker.load_demucs = load
worker.available_engine = lambda: 'torch'
raise SystemExit(worker.main())
"""
        cmd = [sys.executable, '-c', code, '--segment-server', '--backend', 'demucs']
        with subprocess.Popen(cmd, cwd=HERE, stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                              stderr=subprocess.PIPE) as p:
            watchdog = threading.Timer(15, p.kill)
            watchdog.start()
            try:
                for gen in (GEN, 0):
                    p.stdin.write(header(generation=gen) + PCM.tobytes())
                    p.stdin.flush()
                    reply = p.stdout.read(40)
                    self.assertEqual(reply, RESPONSE.pack(b'EXLR', 1, 0, gen, START, 3,
                                                         48000, 2, 3, 0, 36))
                    core = PCM[1:4].astype('f4') / 32768.
                    expected = quantized(np.stack([core, core*.5, core*.25])).tobytes()
                    self.assertEqual(p.stdout.read(36), expected)
                p.stdin.close()
                self.assertEqual(p.wait(timeout=10), 0)
                self.assertEqual(p.stdout.read(), b'')
                self.assertEqual(p.stderr.read().count(b'loaded once'), 1)
            finally:
                watchdog.cancel()
                if p.poll() is None:
                    p.kill()

    def test_mlx_adapter_load_once_and_split_boundary(self):
        # Exercise the real worker adapter with only the model itself stubbed.
        rate = 44100
        limit = int(7.8 * rate) - rate // 2  # leave room for the training shift
        calls = []

        class Model:
            def __init__(self, **kwargs):
                self.model = SimpleNamespace(segment=7.8)
                self.samplerate = rate
                self.split = kwargs['split']
                calls.append('loaded')

            def update_parameter(self, *, split):
                self.split = split

            def separate_tensor(self, mix):
                calls.append((mix.shape, self.split))
                return mix, {name: mix * .25 for name in ('bass', 'drums', 'vocals')}

        # Large contexts with one output frame, so no whole-track chunking.
        raw = b''.join(header(generation=i, rate=rate, start=0, total=n,
                              left=0, right=n-1, core=1) + bytes(4*n)
                       for i, n in enumerate((limit, limit+1, limit)))
        dst = io.BytesIO()
        argv = ['worker.py', '--segment-server', '--backend', 'auto']
        with mock.patch.object(sys, 'argv', argv), \
                mock.patch.object(sys, 'stdin', SimpleNamespace(buffer=io.BytesIO(raw))), \
                mock.patch.object(sys, 'stdout', SimpleNamespace(buffer=dst)), \
                mock.patch.dict(os.environ, {'STEMS_DEMUCS_ENGINE': 'mlx'}, clear=True), \
                mock.patch.dict(sys.modules, {'demucs_mlx.api': SimpleNamespace(Separator=Model)}), \
                mock.patch.object(worker, 'demucs_mlx_available', return_value=True), \
                mock.patch.object(worker, '_model', None), \
                mock.patch.object(worker.load_demucs, 'device', None, create=True):
            self.assertEqual(worker.main(), 0)
        self.assertEqual(calls, ['loaded', ((2, limit), False), ((2, limit+1), True),
                                 ((2, limit), False)])
        self.assertEqual(dst.getvalue(), b''.join(
            RESPONSE.pack(b'EXLR', 1, 0, i, 0, 1, rate, 2, 3, 0, 12) + bytes(12)
            for i in range(3)))

    def test_native_interrupt_reaps_child(self):
        load = worker._load_engine_segment
        cmd = [sys.executable, '-c', 'import time; time.sleep(10)']
        children = []
        spawn = subprocess.Popen

        def start(*args, **kwargs):
            child = spawn(*args, **kwargs)
            children.append(child)
            return child

        with mock.patch.object(worker, 'find_engine_stems_bin', return_value=sys.executable), \
                mock.patch.object(worker._official_mod(), 'launch_command', return_value=cmd), \
                mock.patch.object(subprocess, 'Popen', side_effect=start), \
                mock.patch.object(worker, 'header_read', side_effect=KeyboardInterrupt):
            model = load(None, None, None)
            with self.assertRaises(KeyboardInterrupt):
                model(np.zeros((2, 65000), np.float32), 44100)
        self.assertEqual(len(children), 1)
        self.assertIsNotNone(children[0].returncode)
        self.assertNotEqual(children[0].returncode, 0)

    def test_native_four_planes_short_and_failed_segment(self):
        # A local child exercises planar block I/O, lookahead ticks, drain,
        # the fourth plane (not a residual), short output and nonzero exit.
        load = worker._load_engine_segment
        code = """
import sys
sys.path.insert(0, sys.argv[1])
from worker import header_read, header_write, read_exact, np
src, dst = sys.stdin.buffer, sys.stdout.buffer
header_write(dst, session='stub')
init = header_read(src)
c = int(init[b'numChannels'])
rate = int(init[b'sampleRate'])
assert int(init[b'maxBlockSize']) == 1024
header_write(dst, preparing='started')
header_write(dst, numReturnChannels=c*4)
while True:
    h = header_read(src)
    if h[b'action'] == b'done':
        break
    n = int(h[b'numSamples'])
    x = np.frombuffer(read_exact(src, n*c*4), '<f4').reshape(c, n)
    header_write(dst, returnFrames=0)
    if rate != 32000:
        header_write(dst, returnFrames=n)
        dst.write(np.stack([x, -x, x*.5, x*.25]).astype('<f4').tobytes())
header_write(dst, done=1)
sys.exit(7 if rate == 44100 else 0)
"""
        cmd = [sys.executable, '-c', code, str(HERE)]
        with mock.patch.object(worker, 'find_engine_stems_bin', return_value=sys.executable) as find, \
                mock.patch.object(worker._official_mod(), 'launch_command', return_value=cmd):
            model = load(None, None, None)
            pcm = np.tile(PCM, (200, 1))
            src = b''.join(header(generation=i, core=len(pcm)-3, total=START+len(pcm),
                                  rate=rate) + pcm.tobytes()
                           for i, rate in enumerate((32000, 44100, 48000)))
            out = io.BytesIO()
            worker.serve_segments(io.BytesIO(src), out, model, 4)
            find.assert_called_once()
        out.seek(0)
        for i in range(3):
            reply = RESPONSE.unpack(out.read(40))
            self.assertEqual(reply[3], i)
            self.assertEqual(reply[2] == 0, i == 2)
            self.assertEqual(reply[8], 4)
            self.assertEqual(reply[-1], 16*(len(pcm)-3) if i == 2 else 0)
        core = pcm[1:-2].astype(np.float32)/32768.
        self.assertEqual(out.read(), quantized(np.stack([core, -core, core*.5, core*.25])).tobytes())


if __name__ == '__main__':
    unittest.main()
