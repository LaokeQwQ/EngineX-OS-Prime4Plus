"""#507: the Stems quality choice in the worker (Standard htdemucs, High htdemucs_ft). No trained weights needed."""
import io
import os
import subprocess
import sys
from pathlib import Path
from types import ModuleType, SimpleNamespace
import unittest
from unittest import mock

import numpy as np
import worker

WORKER_PY = str(Path(__file__).with_name('worker.py'))


class ModelChoiceTests(unittest.TestCase):
    def test_model_from_the_environment_with_standard_as_the_default(self):
        for env, want in (({}, 'htdemucs'), ({'STEMS_DEMUCS_MODEL': ''}, 'htdemucs'),
                          ({'STEMS_DEMUCS_MODEL': 'htdemucs_ft'}, 'htdemucs_ft'),
                          ({'STEMS_DEMUCS_MODEL': ' htdemucs_ft '}, 'htdemucs_ft'),
                          ({'STEMS_DEMUCS_MODEL': 'mdx_extra'}, 'htdemucs'),
                          ({'STEMS_DEMUCS_MODEL': '../evil'}, 'htdemucs')):
            with self.subTest(env=env), mock.patch.dict(os.environ, env, clear=True), \
                    mock.patch.object(sys, 'stderr', io.StringIO()):
                self.assertEqual(worker.demucs_model(), want)

    def test_shifts_allow_zero_and_the_bag_defaults_to_zero(self):
        for env, model, want in (({}, 'htdemucs', 1), ({}, 'htdemucs_ft', 0),
                                 ({'STEMS_DEMUCS_SHIFTS': '0'}, 'htdemucs', 0),
                                 ({'STEMS_DEMUCS_SHIFTS': '2'}, 'htdemucs_ft', 2),
                                 ({'STEMS_DEMUCS_SHIFTS': '-3'}, 'htdemucs', 0),
                                 ({'STEMS_DEMUCS_SHIFTS': '9'}, 'htdemucs', 5)):
            with self.subTest(env=env, model=model), mock.patch.dict(os.environ, env, clear=True):
                self.assertEqual(worker.demucs_shifts_for(model), want)


def mlx_separator(seen, bag):
    class Sep:
        def __init__(self, **kw):
            seen.append(dict(kw))
            members = [SimpleNamespace(segment=7.8)] * 4 if bag else None
            self.model = SimpleNamespace(segment=None if bag else 7.8, models=members)
            self.samplerate = 44100
            self.split = kw['split']

        def update_parameter(self, *, split):
            seen.append({'split': split})
            self.split = split

        def separate_tensor(self, mix):
            seen.append({'separated_split': self.split})
            return mix, {k: mix * 0.25 for k in ('vocals', 'bass', 'drums')}
    return Sep


class MLXTests(unittest.TestCase):
    def test_high_loads_the_bag_without_shifts_and_always_splits(self):
        seen = []
        x = np.zeros((2, 44100), np.float32)  # 1 s: htdemucs alone would not split this
        with mock.patch.dict(os.environ, {'STEMS_DEMUCS_ENGINE': 'mlx', 'STEMS_DEMUCS_MODEL': 'htdemucs_ft'}, clear=True), \
                mock.patch.dict(sys.modules, {'demucs_mlx.api': SimpleNamespace(Separator=mlx_separator(seen, True))}), \
                mock.patch.object(worker, '_model', None):
            sep = worker.load_demucs_mlx()
            sep(x, 44100)
        self.assertEqual(seen[0]['model'], 'htdemucs_ft')
        self.assertEqual(seen[0]['shifts'], 0)
        self.assertIn({'separated_split': True}, seen)
        self.assertEqual(worker.load_demucs.model, 'htdemucs_ft')

    def test_standard_keeps_its_split_rule_and_shift(self):
        seen = []
        x = np.zeros((2, 44100), np.float32)
        with mock.patch.dict(os.environ, {'STEMS_DEMUCS_ENGINE': 'mlx'}, clear=True), \
                mock.patch.dict(sys.modules, {'demucs_mlx.api': SimpleNamespace(Separator=mlx_separator(seen, False))}), \
                mock.patch.object(worker, '_model', None):
            sep = worker.load_demucs_mlx()
            sep(x, 44100)
        self.assertEqual(seen[0]['model'], 'htdemucs')
        self.assertEqual(seen[0]['shifts'], 1)
        self.assertIn({'separated_split': False}, seen)

    def test_a_cached_separator_of_the_other_model_is_replaced(self):
        seen = []
        cls = mlx_separator(seen, False)
        with mock.patch.dict(os.environ, {'STEMS_DEMUCS_ENGINE': 'mlx'}, clear=True), \
                mock.patch.dict(sys.modules, {'demucs_mlx.api': SimpleNamespace(Separator=cls)}), \
                mock.patch.object(worker, '_model', None):
            worker.load_demucs_mlx()
            os.environ['STEMS_DEMUCS_MODEL'] = 'htdemucs_ft'
            worker.load_demucs_mlx()
        self.assertEqual([s['model'] for s in seen if 'model' in s], ['htdemucs', 'htdemucs_ft'])


class TorchTests(unittest.TestCase):
    def test_torch_loads_the_chosen_model(self):
        names = []

        def get_model(name):
            names.append(name)
            raise RuntimeError('stop after the name')  # nothing else is needed from torch here
        pretrained = ModuleType('demucs.pretrained')
        pretrained.get_model = get_model
        with mock.patch.dict(os.environ, {'STEMS_DEMUCS_MODEL': 'htdemucs_ft'}, clear=True), \
                mock.patch.dict(sys.modules, {'demucs.pretrained': pretrained, 'huggingface_hub': None}):
            self.assertRaises(RuntimeError, worker.cached_htdemucs, get_model, worker.demucs_model())
        self.assertEqual(names, ['htdemucs_ft'])


def fake_torch(hub_calls):
    hub = ModuleType('torch.hub')

    def download_url_to_file(url, dst, *a, **k):
        hub_calls.append(url)
    hub.download_url_to_file = download_url_to_file
    torch = ModuleType('torch')
    torch.hub = hub
    return torch, hub


class OfflineProbeTests(unittest.TestCase):
    def probe(self, get_model):
        calls = []
        torch, hub = fake_torch(calls)
        pretrained = ModuleType('demucs.pretrained')
        pretrained.get_model = get_model(hub)
        with mock.patch.dict(os.environ, {}, clear=True), \
                mock.patch.dict(sys.modules, {'torch': torch, 'torch.hub': hub, 'demucs': ModuleType('demucs'),
                                              'demucs.pretrained': pretrained,
                                              'huggingface_hub': None}), \
                mock.patch.object(worker, 'available_engine', return_value='torch'), \
                mock.patch.object(sys, 'stderr', io.StringIO()) as err:
            got = worker.offline_model_available('htdemucs_ft')
            offline = os.environ.get('HF_HUB_OFFLINE')
        self.assertTrue(got or 'download refused' in err.getvalue(), err.getvalue())
        return got, calls, offline

    def test_missing_weights_are_never_downloaded_by_the_probe(self):
        got, calls, offline = self.probe(lambda hub: lambda name: hub.download_url_to_file('https://example.invalid/' + name, '/tmp/x'))
        self.assertFalse(got)
        self.assertEqual(calls, [])
        self.assertEqual(offline, '1')

    def test_cached_weights_offer_high(self):
        got, calls, _ = self.probe(lambda hub: lambda name: SimpleNamespace(name=name))
        self.assertTrue(got)
        self.assertEqual(calls, [])

    def test_the_mlx_probe_refuses_downloads_too(self):
        calls = []
        torch, hub = fake_torch(calls)

        class Sep:
            def __init__(self, **kw):
                import torch.hub as h
                h.download_url_to_file('https://example.invalid/htdemucs_ft.th', '/tmp/x')
        with mock.patch.dict(os.environ, {}, clear=True), \
                mock.patch.dict(sys.modules, {'torch': torch, 'torch.hub': hub,
                                              'demucs_mlx.api': SimpleNamespace(Separator=Sep)}), \
                mock.patch.object(worker, 'available_engine', return_value='mlx'), \
                mock.patch.object(sys, 'stderr', io.StringIO()) as err:
            self.assertFalse(worker.offline_model_available('htdemucs_ft'))
        self.assertEqual(calls, [])
        self.assertIn('download refused', err.getvalue())
        self.assertIn('htdemucs_ft is not installed on this computer', err.getvalue())

    def test_a_refused_download_is_not_reported_as_a_broken_conversion(self):
        # demucs-mlx 1.6.1 with torch and demucs installed and no cached weights: its hub download is off (HF_HUB_OFFLINE), so it
        # converts, and the checkpoint loader wraps our refusal. The reporter read that as "couldn't convert htdemucs_ft".
        restricted = 'Restricted Demucs checkpoint load failed for %r; no unrestricted fallback was attempted'

        def probe(error):
            torch, hub = fake_torch([])

            class Sep:
                def __init__(self, **kw):
                    error()
            with mock.patch.dict(os.environ, {}, clear=True), \
                    mock.patch.dict(sys.modules, {'torch': torch, 'torch.hub': hub,
                                                  'demucs_mlx.api': SimpleNamespace(Separator=Sep)}), \
                    mock.patch.object(worker, 'available_engine', return_value='mlx'), \
                    mock.patch.object(sys, 'stderr', io.StringIO()) as err:
                self.assertFalse(worker.offline_model_available('htdemucs_ft'))
            return err.getvalue()

        def refused():
            import torch.hub as h
            try:
                h.download_url_to_file('https://example.invalid/f7e0c4bc.th', '/tmp/x')
            except OSError as exc:
                raise RuntimeError(restricted % 'https://example.invalid/f7e0c4bc.th') from exc

        def no_torch():  # demucs-mlx alone: its own words for a cache miss with downloads off
            raise ImportError("No MLX weights for 'htdemucs_ft' in /x. Download failed or was skipped (downloading is disabled), and "
                              "local conversion needs the conversion extra")

        def broken():
            raise RuntimeError(restricted % 'x') from ValueError('Demucs checkpoint is missing required keys')

        for error in (refused, no_torch):
            text = probe(error)
            self.assertIn('htdemucs_ft is not installed on this computer', text)
            self.assertIn('--high-quality', text)
            self.assertNotIn('Restricted', text)
        self.assertIn('missing required keys', probe(broken), 'a real failure names its cause')

    def test_qualities(self):
        with mock.patch.object(worker, 'available_engine', return_value=None):
            self.assertEqual(worker.available_qualities(), ['standard'])
        with mock.patch.object(worker, 'available_engine', return_value='torch'), \
                mock.patch.object(worker, 'offline_model_available', return_value=True) as avail:
            self.assertEqual(worker.available_qualities(), ['standard', 'high'])
            avail.assert_called_once_with('htdemucs_ft')
        with mock.patch.object(worker, 'available_engine', return_value='torch'), \
                mock.patch.object(worker, 'offline_model_available', return_value=False):
            self.assertEqual(worker.available_qualities(), ['standard'])

    def test_hpss_worker_prints_standard_only(self):
        out = subprocess.run([sys.executable, WORKER_PY, '--backend', 'hpss', '--print-qualities'],
                             capture_output=True, text=True, timeout=60)
        self.assertEqual(out.returncode, 0, out.stderr)
        self.assertEqual(out.stdout.strip(), 'standard')


class SegmentServerTests(unittest.TestCase):
    def test_live_seeks_always_use_the_standard_model(self):
        seen = []
        args = SimpleNamespace(backend='htdemucs', engine_stems_bin=None, hv=None, pv=None)
        with mock.patch.dict(os.environ, {'STEMS_DEMUCS_MODEL': 'htdemucs_ft'}, clear=True), \
                mock.patch.object(worker, 'resolve_backend', return_value='htdemucs'), \
                mock.patch.object(worker, 'load_demucs', lambda: seen.append(os.environ['STEMS_DEMUCS_MODEL'])), \
                mock.patch.object(worker, 'serve_segments', lambda *a: None), \
                mock.patch.object(sys, 'stdout', SimpleNamespace(buffer=io.BytesIO())):
            self.assertEqual(worker._segment_main(args), 0)
        self.assertEqual(seen, ['htdemucs'])


if __name__ == '__main__':
    unittest.main()
