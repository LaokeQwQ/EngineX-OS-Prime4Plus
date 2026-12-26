"""Contract tests for the apply_model shift/split order; no trained weights needed."""
from contextlib import nullcontext
import os
import sys
from types import SimpleNamespace
import unittest
from unittest import mock

import numpy as np
import worker


class ShiftWindowTests(unittest.TestCase):
    rate = 44100
    training = 343980
    names = ['drums', 'bass', 'other', 'vocals']

    def adapter(self, backend, offset, calls):
        # Both engines shift first, then recursively apply the split flag. A
        # worst-case legal offset of zero adds half a second to the call.
        def model_call(mix, split, shifts):
            self.assertEqual(shifts, 1)
            frames = mix.shape[-1]
            shifted = frames + self.rate // 2 - offset
            calls.append((frames, split))
            if shifted > self.training and not split:
                raise ValueError(f'Given length {shifted} is longer than training length {self.training}')
            return {k: mix * gain for k, gain in zip(self.names, (.1, .2, .3, .4))}

        self.addCleanup(mock.patch.stopall)
        mock.patch.object(worker, '_model', None).start()
        mock.patch.dict(os.environ, {'STEMS_DEMUCS_ENGINE': backend}, clear=True).start()
        model = SimpleNamespace(samplerate=self.rate, segment=7.8, sources=self.names)
        if backend == 'mlx':
            class MlxSeparator:
                def __init__(self_, **kw):
                    self_.split, self_.shifts = kw['split'], kw['shifts']
                    self_.model, self_.samplerate = model, model.samplerate

                def update_parameter(self_, *, split):
                    self_.split = split

                def separate_tensor(self_, mix):
                    return mix, model_call(mix, self_.split, self_.shifts)
            mock.patch.dict(sys.modules, {'demucs_mlx.api': SimpleNamespace(Separator=MlxSeparator)}).start()
            return worker.load_demucs_mlx()

        class Tensor(np.ndarray):
            def cpu(self):
                return self

            def numpy(self):
                return np.asarray(self)

        def apply(_, mix, *, split, shifts, **kwargs):
            stems = model_call(mix[0], split, shifts)
            return np.stack([stems[n] for n in self.names])[None].view(Tensor)

        def resample(x, a, b):
            # Exercise real band-limited PCM resampling; model julius's default
            # floor length here, not scipy's ceil.
            return worker._resample_np(x, a, b)[..., :x.shape[-1]*b//a].view(Tensor)

        # SciPy asks a loaded torch for its Tensor, to tell torch's arrays from numpy's: none of these is one.
        torch = SimpleNamespace(from_numpy=lambda x: x.view(Tensor), no_grad=nullcontext, Tensor=type('Tensor', (), {}))
        mock.patch.dict(sys.modules, {'torch': torch, 'demucs.apply': SimpleNamespace(apply_model=apply),
                                     'demucs.pretrained': SimpleNamespace(get_model=None),
                                     'julius': SimpleNamespace(resample_frac=resample)}).start()
        mock.patch.object(worker, 'configure_torch_threads').start()
        mock.patch.object(worker, 'pick_device', return_value='cpu').start()
        mock.patch.object(worker, 'torch_demucs_available', return_value=True).start()
        mock.patch.object(worker, '_model', model).start()
        return worker.load_demucs()

    def stream(self, backend):
        for rate in (44100, 48000):
            for offset in (0, 13635, 15322):
                with self.subTest(backend=backend, rate=rate, offset=offset):
                    calls = []
                    separate = self.adapter(backend, offset, calls)
                    # An explicit, previously supported 7.8-s chunk must
                    # remain safe even if the out-of-box default is smaller.
                    stream = worker.DemucsSeparator(2, rate, separate=separate, chunk=7.8)
                    x = np.random.default_rng(714).uniform(-.2, .2, (2, 2*stream.size+117)).astype('f4')
                    ys = [stream.feed(x[:, i:i+16384]) for i in range(0, x.shape[-1], 16384)]
                    ys += [stream.drain(), stream.drain()]
                    y = np.concatenate(ys, axis=-1)
                    self.assertEqual(y.shape, (4, 2, x.shape[-1]))
                    np.testing.assert_allclose(y.sum(axis=0), x, atol=2e-6)
                    self.assertGreaterEqual(len(calls), 3)  # full windows and final padded drain
                    self.assertTrue(all(split for _, split in calls))
                    # No gratuitous inner split on short windows; check the
                    # exact native-rate boundary as well as one frame above it.
                    limit = self.training - self.rate // 2
                    for n, want in ((limit, False), (limit + 1, True)):
                        separate(np.ones((2, n), np.float32), self.rate)
                        self.assertEqual(calls[-1], (n, want))

    def test_mlx_shift_before_split_with_streaming_and_drain(self):
        self.stream('mlx')

    def test_torch_shift_before_split_with_streaming_and_drain(self):
        self.stream('torch')
