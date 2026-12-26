"""Engine selection: worker/launcher policy without installing either neural backend."""
from contextlib import redirect_stderr, redirect_stdout
import io
import os
from pathlib import Path
import subprocess
import sys
import tempfile
from types import SimpleNamespace
import unittest
from unittest import mock

import numpy as np
import worker


class EngineChoiceTests(unittest.TestCase):
    def test_cli_overrides_environment_and_reports_selected_engine(self):
        for requested, mlx, torch, expected in (
                ('auto', True, True, 'mlx'), ('auto', False, True, 'torch'),
                ('torch', True, True, 'torch'), ('mlx', True, False, 'mlx')):
            with self.subTest(requested=requested, mlx=mlx, torch=torch), \
                 mock.patch.object(worker, 'demucs_mlx_available', return_value=mlx), \
                 mock.patch.object(worker, 'torch_demucs_available', return_value=torch), \
                 mock.patch.dict(os.environ, {'STEMS_DEMUCS_ENGINE': 'off'}, clear=True), \
                 mock.patch.object(sys, 'argv', ['worker', '--engine', requested, '--print-engine']), \
                 redirect_stdout(io.StringIO()) as out:
                self.assertEqual(worker.main(), 0)
                self.assertEqual(out.getvalue().strip(), expected)

    def test_worker_explicit_unavailable_engine_never_selects_another(self):
        for requested, mlx, torch in (('mlx', False, True), ('torch', True, False),
                                      ('OFF', True, False)):
            with self.subTest(requested=requested), \
                 mock.patch.object(worker, 'demucs_mlx_available', return_value=mlx), \
                 mock.patch.object(worker, 'torch_demucs_available', return_value=torch), \
                 mock.patch.dict(os.environ, {'STEMS_DEMUCS_ENGINE': requested}, clear=True):
                for backend in ('auto', 'demucs'):
                    with self.assertRaises(ValueError):
                        worker.resolve_backend(backend)

    def test_intel_macos_does_not_advertise_mlx(self):
        with mock.patch.object(sys, 'platform', 'darwin'), \
             mock.patch('platform.machine', return_value='x86_64'), \
             mock.patch('importlib.util.find_spec', return_value=object()):
            self.assertFalse(worker.demucs_mlx_available())

    def test_launcher_uses_only_prepared_engine(self):
        # Stubs cover Darwin/ARM64 provisioning even on Linux; the simulated
        # MLX error is during weights initialization, not module discovery.
        script = Path(__file__).with_name('run-home-worker.sh')
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            bin_dir = root / 'venv' / 'bin'
            bin_dir.mkdir(parents=True)
            programs = {
                'uname': '#!/bin/sh\ncase "$1" in -s) echo Darwin;; -m) echo arm64;; esac\n',
                'python3': """#!/bin/sh
case "$*" in
 *'from demucs_mlx.api'*) echo mlx >> "$TRACE"; exit "$MLX_RC" ;;
 *'from demucs.pretrained'*) echo torch >> "$TRACE"; exit "$TORCH_RC" ;;
 *'--print-backend'*) echo htdemucs ;;
esac
""",
                'stemsd': """#!/bin/sh
printf 'daemon %s %s\\n' "$STEMS_DEMUCS_ENGINE" "$*" >> "$TRACE"
"""}
            for name, code in programs.items():
                p = bin_dir / name
                p.write_text(code)
                p.chmod(0o755)
            log = root / 'trace'
            env = dict(os.environ, PATH=f'{bin_dir}:/usr/bin:/bin', TRACE=str(log),
                       ENGINEX_STEMS_HOME=td, ENGINEX_STEMSD=str(bin_dir/'stemsd'),
                       ENGINEX_STEMS_SESSIONS='1')
            for engine, mlx_rc, torch_rc, expected, daemon in (
                    ('auto', '0', '0', ['mlx'], 'auto'),
                    ('auto', '1', '0', ['mlx','torch'], 'torch'),
                    ('mlx', '1', '0', ['mlx'], None),
                    ('torch', '0', '0', ['torch'], 'torch'),
                    ('torch', '0', '1', ['torch'], None)):
                with self.subTest(engine=engine, mlx=mlx_rc, torch=torch_rc):
                    log.write_text('')
                    res = subprocess.run(['sh', str(script), 'auto', '--engine', engine],
                                         env=dict(env, MLX_RC=mlx_rc, TORCH_RC=torch_rc),
                                         capture_output=True, text=True, timeout=10)
                    lines = log.read_text().splitlines()
                    self.assertEqual([s for s in lines if not s.startswith('daemon ')], expected)
                    self.assertEqual(res.returncode == 0, daemon is not None, res.stderr)
                    if daemon is not None:
                        self.assertTrue(lines[-1].startswith('daemon ' + daemon + ' '), lines)
                        self.assertIn('-backend auto', lines[-1])
                    else:
                        self.assertFalse(any(s.startswith('daemon ') for s in lines), lines)

    def test_high_quality_on_apple_silicon_uses_the_ready_made_model(self):
        # #507: demucs-mlx downloads its ready-made htdemucs_ft; a version without that download could only convert, and a
        # failure left the user with "could not be prepared" and no next step.
        script = Path(__file__).with_name('run-home-worker.sh')
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            bin_dir = root / 'venv' / 'bin'
            bin_dir.mkdir(parents=True)
            for name, code in {
                'uname': '#!/bin/sh\ncase "$1" in -s) echo Darwin;; -m) echo arm64;; esac\n',
                'python3': """#!/bin/sh
case "$*" in
 *'htdemucs_ft'*) echo high >> "$TRACE"; exit "$HIGH_RC" ;;
 *'from demucs_mlx.api'*) echo standard >> "$TRACE" ;;
 *'import demucs_mlx.hub'*) exit "$HUB_RC" ;;
 *'pip install -q --upgrade demucs-mlx'*) echo upgrade >> "$TRACE" ;;
 *'--print-backend'*) echo htdemucs ;;
esac
""",
                'stemsd': '#!/bin/sh\necho daemon >> "$TRACE"\n'}.items():
                (bin_dir / name).write_text(code)
                (bin_dir / name).chmod(0o755)
            log = root / 'trace'
            env = dict(os.environ, PATH=f'{bin_dir}:/usr/bin:/bin', HOME=td, TRACE=str(log), ENGINEX_STEMS_HOME=td,
                       ENGINEX_STEMSD=str(bin_dir / 'stemsd'), ENGINEX_STEMS_SESSIONS='1')
            env.pop('DEMUCS_MLX_CACHE_DIR', None)
            for hub_rc, high_rc, expected in (('0', '0', ['standard', 'high', 'daemon']),
                                              ('1', '0', ['standard', 'upgrade', 'high', 'daemon']),
                                              ('0', '1', ['standard', 'high', 'daemon'])):
                with self.subTest(hub=hub_rc, high=high_rc):
                    log.write_text('')
                    res = subprocess.run(['sh', str(script), 'auto', '--high-quality'],
                                         env=dict(env, HUB_RC=hub_rc, HIGH_RC=high_rc), capture_output=True, text=True, timeout=10)
                    self.assertEqual(res.returncode, 0, res.stderr)
                    self.assertEqual(log.read_text().split(), expected)
                    command = f'-m demucs_mlx.hub download htdemucs_ft --output-dir "{td}/.cache/demucs-mlx"'
                    if high_rc == '0':
                        self.assertIn('High Stems quality (htdemucs_ft) is ready', res.stderr)
                        self.assertNotIn(command, res.stderr)
                    else:
                        self.assertIn('decks get Standard', res.stderr)
                        self.assertIn(command, res.stderr)

    def test_stems_mlx_legacy_env_alias(self):
        with mock.patch.dict(os.environ, {'STEMS_MLX': '0'}, clear=True):
            self.assertEqual(worker.preferred_engine(), 'torch')
        with mock.patch.dict(os.environ, {'STEMS_MLX': '1'}, clear=True):
            self.assertEqual(worker.preferred_engine(), 'auto')
        with mock.patch.dict(os.environ, {'STEMS_DEMUCS_ENGINE': 'mlx', 'STEMS_MLX': '0'}, clear=True):
            self.assertEqual(worker.preferred_engine(), 'mlx')

    def test_mlx_attention_precision_env_and_signature_guard(self):
        seen = []

        class AttnSeparator:
            def __init__(self, model='htdemucs', shifts=1, overlap=0.25, split=False,
                         progress=False, attention_precision=None):
                seen.append(attention_precision)
                self.model = SimpleNamespace(segment=7.8)
                self.samplerate = 44100
                self.split = split

            def update_parameter(self, *, split):
                self.split = split

            def separate_tensor(self, mix):
                return mix, {k: mix * 0.25 for k in ('vocals', 'bass', 'drums')}

        class LegacySeparator:
            def __init__(self, model='htdemucs', shifts=1, overlap=0.25, split=False, progress=False):
                seen.append('legacy')
                self.model = SimpleNamespace(segment=7.8)
                self.samplerate = 44100
                self.split = split

            def update_parameter(self, *, split):
                self.split = split

            def separate_tensor(self, mix):
                return mix, {k: mix * 0.25 for k in ('vocals', 'bass', 'drums')}

        for env, cls, want in (
            ({}, AttnSeparator, 'fp32'),
            ({'STEMS_MLX_ATTN': 'fp16'}, AttnSeparator, 'fp16'),
            ({'STEMS_MLX_ATTN': 'default'}, AttnSeparator, None),
            ({'STEMS_MLX_ATTN': 'fp32'}, LegacySeparator, 'legacy'),
        ):
            seen.clear()
            with self.subTest(env=env, cls=cls.__name__), \
                 mock.patch.dict(os.environ, env, clear=True), \
                 mock.patch.dict(sys.modules, {'demucs_mlx.api': SimpleNamespace(Separator=cls)}), \
                 mock.patch.object(worker, '_model', None):
                worker.load_demucs_mlx()
                self.assertEqual(seen, [want])

    def test_mlx_stem_array_normalizes_batched_and_transposed_outputs(self):
        class OddShapeSeparator:
            def __init__(self, **kw):
                self.model = SimpleNamespace(segment=7.8)
                self.samplerate = 44100
                self.split = kw['split']

            def update_parameter(self, *, split):
                self.split = split

            def separate_tensor(self, mix):
                # vocals: batched (1, 2, n); bass: channel-last (n, 2); drums: batched channel-last (1, n, 2)
                return mix, {
                    'vocals': (mix * 0.2)[None, :, :],
                    'bass': (mix * 0.3).T,
                    'drums': (mix * 0.1).T[None, :, :],
                }

        x = np.linspace(-0.5, 0.5, 2 * 64, dtype=np.float32).reshape(2, 64)
        with mock.patch.dict(os.environ, {'STEMS_DEMUCS_ENGINE': 'mlx'}, clear=True), \
             mock.patch.dict(sys.modules, {'demucs_mlx.api': SimpleNamespace(Separator=OddShapeSeparator)}), \
             mock.patch.object(worker, '_model', None):
            sep = worker.load_demucs_mlx()
            y = sep(x, 44100)
        self.assertEqual(y.shape, (4, 2, 64))
        self.assertEqual(y.dtype, np.float32)
        np.testing.assert_allclose(y[0], x * 0.2, atol=1e-6)
        np.testing.assert_allclose(y[1], x * 0.3, atol=1e-6)
        np.testing.assert_allclose(y[2], x * 0.1, atol=1e-6)
        np.testing.assert_allclose(y.sum(axis=0), x, atol=1e-6)

    def test_a_graphics_chip_that_took_too_long_gets_the_window_once_more_in_shorter_pieces(self):
        # As GitHub's rented Mac said it, 2026-12-25: the song was left out, though nothing was wrong with it.
        gave_up = '[METAL] Command buffer execution failed: Caused GPU Timeout Error (00000002:kIOGPUCommandBufferCallbackErrorTimeout).'
        for late, works, word in ((1, True, gave_up), (2, False, gave_up), (1, False, '[METAL] Insufficient Memory')):
            splits = []

            class LateSeparator:
                def __init__(self, **kw):
                    self.model = SimpleNamespace(segment=7.8)
                    self.samplerate = 44100
                    self.split = kw['split']

                def update_parameter(self, *, split):
                    self.split = split

                def separate_tensor(self, mix):
                    splits.append(self.split)
                    if len(splits) <= late:
                        raise RuntimeError(word)
                    return mix, {k: mix * 0.2 for k in ('vocals', 'bass', 'drums')}

            x, err = np.ones((2, 32), dtype=np.float32), io.StringIO()
            with self.subTest(late=late, word=word), \
                 mock.patch.dict(os.environ, {'STEMS_DEMUCS_ENGINE': 'mlx'}, clear=True), \
                 mock.patch.dict(sys.modules, {'demucs_mlx.api': SimpleNamespace(Separator=LateSeparator)}), \
                 mock.patch.object(worker, '_model', None), \
                 redirect_stderr(err):
                sep = worker.load_demucs_mlx(allow_torch_fallback=False)
                if works:
                    np.testing.assert_allclose(sep(x, 44100)[0], x * 0.2, atol=1e-6)
                    sep(x, 44100)
                    self.assertEqual(splits, [False, True, True])  # and it stays with short pieces
                    self.assertEqual(err.getvalue().count('took too long'), 1)
                else:
                    with self.assertRaisesRegex(RuntimeError, 'METAL'):
                        sep(x, 44100)
                    self.assertEqual(len(splits), late)

    def test_mlx_runtime_window_failure_falls_back_to_torch_in_auto_mode(self):
        mlx_calls = []
        torch_calls = []

        class FlakyMlxSeparator:
            def __init__(self, **kw):
                self.model = SimpleNamespace(segment=7.8)
                self.samplerate = 44100
                self.split = kw['split']

            def update_parameter(self, *, split):
                self.split = split

            def separate_tensor(self, mix):
                mlx_calls.append(mix.shape)
                if len(mlx_calls) >= 2:
                    raise RuntimeError('metal kernel failed')
                return mix, {k: mix * 0.2 for k in ('vocals', 'bass', 'drums')}

        def fake_torch_loader():
            worker.load_demucs.device = 'cpu'
            def sep(x, rate):
                torch_calls.append((x.shape, rate))
                y = np.stack([x * 0.1, x * 0.2, x * 0.3]).astype(np.float32)
                return np.concatenate((y, (x - y.sum(axis=0))[None]))
            return sep

        x = np.ones((2, 32), dtype=np.float32)
        err = io.StringIO()
        with mock.patch.dict(os.environ, {}, clear=True), \
             mock.patch.dict(sys.modules, {'demucs_mlx.api': SimpleNamespace(Separator=FlakyMlxSeparator)}), \
             mock.patch.object(worker, 'demucs_mlx_available', return_value=True), \
             mock.patch.object(worker, 'torch_demucs_available', return_value=True), \
             mock.patch.object(worker, '_load_demucs_torch', side_effect=fake_torch_loader) as torch_loader, \
             mock.patch.object(worker, '_model', None), \
             redirect_stderr(err):
            sep = worker.load_demucs()
            y1 = sep(x, 44100)
            y2 = sep(x, 44100)
            y3 = sep(x, 44100)
        self.assertEqual(len(mlx_calls), 2)
        self.assertEqual(torch_loader.call_count, 1)
        self.assertEqual(len(torch_calls), 2)
        np.testing.assert_allclose(y1[0], x * 0.2, atol=1e-6)
        np.testing.assert_allclose(y2[0], x * 0.1, atol=1e-6)
        np.testing.assert_allclose(y3[0], x * 0.1, atol=1e-6)
        self.assertIn('demucs-mlx failed (metal kernel failed); using PyTorch', err.getvalue())

    def test_mlx_runtime_window_failure_raises_when_explicit_mlx(self):
        class BrokenMlxSeparator:
            def __init__(self, **kw):
                self.model = SimpleNamespace(segment=7.8)
                self.samplerate = 44100
                self.split = kw['split']

            def update_parameter(self, *, split):
                self.split = split

            def separate_tensor(self, mix):
                raise RuntimeError('metal kernel failed')

        x = np.ones((2, 32), dtype=np.float32)
        with mock.patch.dict(os.environ, {'STEMS_DEMUCS_ENGINE': 'mlx'}, clear=True), \
             mock.patch.dict(sys.modules, {'demucs_mlx.api': SimpleNamespace(Separator=BrokenMlxSeparator)}), \
             mock.patch.object(worker, 'demucs_mlx_available', return_value=True), \
             mock.patch.object(worker, 'torch_demucs_available', return_value=True), \
             mock.patch.object(worker, '_model', None):
            sep = worker.load_demucs()
            with self.assertRaisesRegex(RuntimeError, 'metal kernel failed'):
                sep(x, 44100)
