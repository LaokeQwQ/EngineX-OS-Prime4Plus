"""Deterministic worker framing tests; NumPy only, no models or audio files."""
from contextlib import redirect_stderr
import io
import os
from statistics import median
import sys
import time
from types import SimpleNamespace
import unittest
from unittest import mock

import numpy as np

import worker


def estimate(x, rate):
    # Deliberately disagree across overlapping windows to expose fade errors.
    y = np.stack((x * 0.25, x * 0.5, x[:, :1] - x * 0.125))
    return np.concatenate((y, (x - y.sum(axis=0))[None]))


def reference(blocks, size, overlap):
    """Previous accumulating/overlap-add path, also used as the benchmark baseline."""
    hop = size - overlap
    fade = ((np.arange(overlap) + 0.5) / max(1, overlap)).astype(np.float32)
    tail = None
    pending = np.empty((blocks[0].shape[0], 0), np.float32)
    pieces = []

    def run(window):
        y = estimate(window, size)
        if tail is not None:
            y[:, :, :overlap] = tail * (1 - fade) + y[:, :, :overlap] * fade
        return y

    for x in blocks:
        if not np.isfinite(x).all():
            raise ValueError('non-finite PCM')
        pending = np.concatenate((pending, x), axis=1)
        while pending.shape[1] >= size:
            y = run(pending[:, :size])
            pieces.append(y[:, :, :hop])
            tail = y[:, :, hop:]
            pending = pending[:, hop:]
    left = pending.shape[1]
    if left:
        pieces.append(run(np.pad(pending, ((0, 0), (0, size - left))))[:, :, :left])
    return np.concatenate(pieces, axis=2)


class StreamingTests(unittest.TestCase):
    @mock.patch.dict(os.environ, {}, clear=True)
    def test_samples_at_window_and_drain_boundaries(self):
        rng = np.random.default_rng(32)
        for channels, size in ((1, 31), (2, 32)):
            for overlap in (0, 7, size // 2):
                for length in (1, size - 1, size, size + 1, size * 5 + 3):
                    with self.subTest(channels=channels, overlap=overlap, frames=length):
                        x = rng.normal(size=(channels, length)).astype(np.float32)
                        blocks = np.split(x, [1, 1, size - 2, size + 1], axis=1)
                        expected = reference(blocks, size, overlap)
                        s = worker.DemucsSeparator(channels, size, estimate, 1, overlap / size)
                        pieces = []
                        for block in blocks:
                            buf = block.copy()
                            pieces.append(s.feed(buf))
                            buf[:] = np.nan  # Caller is free to recycle its pipe buffer.
                        pieces.append(s.drain())
                        np.testing.assert_array_equal(np.concatenate(pieces, axis=2), expected)
                        self.assertEqual(s.drain().shape[-1], 0)
                        with self.assertRaises(ValueError):
                            s.feed(x)

    @mock.patch.dict(os.environ, {}, clear=True)
    def test_input_window_is_reused_but_results_do_not_alias_it(self):
        windows = []

        def views(x, rate):
            windows.append(x)
            return np.broadcast_to(x, (4,) + x.shape)

        s = worker.DemucsSeparator(2, 32, views, 1, 0.25)
        x = np.arange(192, dtype=np.float32).reshape(2, -1)
        first = s.feed(x[:, :32])
        self.assertFalse(np.shares_memory(first, s.tail))
        self.assertEqual(s.tail.nbytes, 4 * 2 * 8 * 4)
        y = np.concatenate((first, s.feed(x[:, 32:]), s.drain()), axis=2)
        self.assertGreater(len(windows), 2)
        self.assertTrue(all(w is windows[0] and w.flags.c_contiguous for w in windows))
        np.testing.assert_allclose(y, np.broadcast_to(x, y.shape), atol=1e-5)

    def test_three_plane_and_residual_paths(self):
        rng = np.random.default_rng(37)
        for channels in (1, 2):
            x = rng.normal(size=(channels, 73)).astype(np.float32)
            for n in (70, 73, 77):
                raw = rng.normal(size=(3, 2, n)).astype(np.float32)
                model = worker._DemucsOutput(lambda mix, rate: raw)
                expected = np.pad(raw[:, :, :73], ((0, 0), (0, 0), (0, max(0, 73 - n))))
                if channels == 1:
                    expected = expected.mean(axis=1, keepdims=True)
                np.testing.assert_array_equal(model.three(x, 44100), expected)
                full = np.concatenate((expected, (x - expected.sum(axis=0))[None]))
                np.testing.assert_array_equal(model(x, 44100), full)

    def test_live_uses_three_planes_without_making_the_residual(self):
        args = SimpleNamespace(backend='htdemucs')
        x = np.ones((2, 64), dtype=np.float32)
        model = worker._DemucsOutput(lambda mix, rate: np.broadcast_to(mix, (3,) + mix.shape))

        def serve(src, dst, separate, packed):
            self.assertEqual(packed, 3)
            self.assertEqual(separate(x, 44100).shape, (3, 2, 64))

        with mock.patch.dict(os.environ, {}, clear=True), \
                mock.patch.object(sys, 'stdout', SimpleNamespace(buffer=io.BytesIO())), \
                mock.patch.object(sys, 'stdin', SimpleNamespace(buffer=io.BytesIO())), \
                mock.patch.object(worker, 'resolve_backend', return_value='htdemucs'), \
                mock.patch.object(worker, 'load_demucs', return_value=model), \
                mock.patch.object(worker, 'serve_segments', side_effect=serve) as server:
            self.assertEqual(worker._segment_main(args), 0)
            server.assert_called_once()

    def test_live_core_matches_wire_bytes_even_across_slab_boundary(self):
        rng = np.random.default_rng(48)
        core, left = 65537, 7
        for channels in (1, 2):
            for parts in (3, 4):
                y = rng.normal(size=(parts, channels, left + core + 3)).astype(np.float32)
                y[:, :, :left] = np.nan  # unused context
                y[:, :, left:left+5] = [-1.25, -0.5, 0, 0.5, 1.25]
                pcm = bytes(y.shape[2] * channels * 2)
                args = (lambda mix, rate: y, pcm, 48000, channels, left, core, parts)
                core_samples = y[:, :, left:left+core].transpose(0, 2, 1)
                want = np.rint(np.clip(core_samples, -1, 1) * 32767.0).astype('<i2').tobytes()
                got = worker._segment_pcm(*args)
                self.assertEqual(len(got), len(want))
                self.assertEqual(bytes(got), want)
                y[-1, -1, left+core-1] = np.inf
                with self.assertRaisesRegex(ValueError, 'non-finite segment'):
                    worker._segment_pcm(*args)

    def test_small_pipe_blocks_do_not_recopy_queued_windows_or_start_cpu_thread(self):
        src = io.BytesIO(b'numChannels=2\nsampleRate=8000\nmaxBlockSize=1000\n\n' +
                         (b'action=block\nnumSamples=1000\n\n' + bytes(8000)) * 14 +
                         b'action=done\n\n')
        src = worker.Input(src)
        src.waiting = lambda: False
        dst, log = io.BytesIO(), io.StringIO()
        model = mock.Mock(device='cpu', model='htdemucs',
                          return_value=lambda x, r: np.repeat(x[None], 4, axis=0))
        encoder = mock.Mock()
        encoder.session.return_value = b'S'
        encoder.encode.return_value = encoder.finish.return_value = []
        env = {'STEMS_DEMUCS_CHUNK': '1', 'STEMS_DEMUCS_CROSSFADE': '0.25',
               'ENGINEX_STEMS_AAC': '1'}
        with mock.patch.dict(os.environ, env, clear=True), redirect_stderr(log), \
                mock.patch.object(worker, 'load_demucs', model), \
                mock.patch.object(worker, 'engine_encoder', return_value=encoder), \
                mock.patch.object(worker.threading, 'Thread', side_effect=AssertionError('cpu')), \
                mock.patch.object(np, 'concatenate', wraps=np.concatenate) as join:
            worker.serve(src, dst, 'htdemucs')
        self.assertIn('cpu, model htdemucs', log.getvalue())
        self.assertEqual(encoder.encode.call_count, 14)
        # Only the final drain overlaps a non-empty queue.
        self.assertEqual(join.call_count, 1)
        self.assertEqual([a.shape[-1] for a in join.call_args[0][0]], [5000, 2000])


def benchmark():
    """Isolate framing and OLA, not neural inference or codec performance."""
    rate, size, overlap = 44100, 7 * 44100, 33075
    x = np.random.default_rng(64).normal(size=(2, 8 * rate)).astype(np.float32)
    blocks = [x[:, p:p+1024] for p in range(0, x.shape[1], 1024)]

    def streaming():
        s = worker.DemucsSeparator(2, rate, estimate, 7, overlap / rate)
        return np.concatenate([s.feed(b) for b in blocks] + [s.drain()], axis=2)

    def old():
        return reference(blocks, size, overlap)

    with mock.patch.dict(os.environ, {}, clear=True):
        np.testing.assert_array_equal(old(), streaming())
        print('Synthetic 8 s stereo, 44.1 kHz, 1024 frames/block; mock model, no codec')
        for label, fn in [('reference', old), ('streaming', streaming)]:
            samples = []
            for _ in range(5):
                start = time.perf_counter()
                fn()
                samples.append(time.perf_counter() - start)
            print('%s: %.2f ms median' % (label, median(samples) * 1000))


if __name__ == '__main__':
    if sys.argv[1:] == ['--benchmark']:
        benchmark()
    else:
        unittest.main()
