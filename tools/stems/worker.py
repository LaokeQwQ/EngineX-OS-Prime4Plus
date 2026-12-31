#!/usr/bin/env python3
"""Engine 5.0.4 child protocol + bounded, causal spectral approximation.

The default backend (hpss) is NOT a neural/semantic vocal separator. A
center-panned harmonic mask approximates vocals; HPSS estimates drums, a
low-band mask estimates bass, and the remainder is melody. Masks sum to one;
the stems sum back to the input.

--backend demucs (or auto, when torch + demucs are installed) runs the
htdemucs neural model instead on CUDA, Apple mps or CPU, in overlapping
chunks; melody is the remainder there too, so the wire protocol is unchanged.
"""
import importlib.util
import inspect
import argparse
import ctypes
import io
import math
import os
import platform
import queue
import select
import signal
import struct
import sys
import threading
import time
from collections import deque

os.environ.setdefault('OPENBLAS_NUM_THREADS', '4')
os.environ.setdefault('OMP_NUM_THREADS', '4')
import numpy as np
from numpy.lib.stride_tricks import sliding_window_view

MAX_HEADER = 8192
MAX_BLOCK = 65536
MAX_RATE = 192000
BATCH = 64  # blocks separated together when they are already waiting
AAC2_BATCH_FRAMES = 32768  # native Engine replies are encoded in large PyAV batches
HISTORY = 17


def _fd_waiting(fd):
    if os.name == 'nt':
        try:
            import msvcrt
            handle = msvcrt.get_osfhandle(fd)
            avail = ctypes.c_ulong(0)
            if ctypes.windll.kernel32.PeekNamedPipe(
                ctypes.c_void_p(handle), None, 0, None, ctypes.byref(avail), None
            ):
                return avail.value > 0
        except (ImportError, AttributeError, OSError, ValueError):
            pass
    try:
        return bool(select.select([fd], [], [], 0)[0])
    except (OSError, ValueError):
        return False


class Input:
    """Buffered input that can tell whether more bytes are already waiting."""

    def __init__(self, stream):
        self.stream, self.buf, self.pos = stream, bytearray(), 0
        try:
            self.fd = stream.fileno()
        except (AttributeError, OSError, io.UnsupportedOperation):
            self.fd = None

    def _fill(self):
        if self.pos:
            del self.buf[:self.pos]
            self.pos = 0
        chunk = os.read(self.fd, 1 << 20) if self.fd is not None else self.stream.read(1 << 20)
        self.buf += chunk
        return bool(chunk)

    def waiting(self):
        if self.pos < len(self.buf) or self.fd is None:
            return True
        return _fd_waiting(self.fd)

    def readline(self, limit):
        while True:
            end = self.buf.find(b'\n', self.pos, self.pos + limit)
            if end >= 0 or len(self.buf) - self.pos >= limit or not self._fill():
                break
        n = end + 1 - self.pos if end >= 0 else min(len(self.buf) - self.pos, limit)
        line = bytes(self.buf[self.pos:self.pos + n])
        self.pos += n
        return line

    def read(self, count):
        if self.pos == len(self.buf):
            self._fill()
        chunk = bytes(self.buf[self.pos:self.pos + count])
        self.pos += len(chunk)
        return chunk


class ReadAhead(Input):
    """Input that a thread of its own keeps reading while the worker separates.

    The deck uploads faster than a window is separated, and a plain Input reads only when the worker asks,
    so the pipe (64 KB, about 0.2 s of audio) filled up while a window was separated and the sender stalled
    behind every window (#197). The thread takes what arrives into memory, up to `limit` bytes (about 90 s
    of stereo audio at the default); beyond that it waits, so a slow renderer still pushes back.
    """

    def __init__(self, stream, limit=32 << 20):
        super().__init__(stream)
        self._cond = threading.Condition()
        self._chunks, self._queued, self._eof, self._limit = deque(), 0, False, limit
        self._error = None
        self._need_more = False
        threading.Thread(target=self._pump, daemon=True).start()

    def _pump(self):
        try:
            while True:
                chunk = os.read(self.fd, 1 << 20) if self.fd is not None else self.stream.read(1 << 20)
                with self._cond:
                    if not chunk:
                        break
                    self._chunks.append(chunk)
                    self._queued += len(chunk)
                    self._need_more = False
                    self._cond.notify_all()
                    while self._queued >= self._limit and not self._need_more:
                        self._cond.wait()
        except Exception as exc:
            with self._cond:
                self._error = exc
        finally:
            with self._cond:
                self._eof = True
                self._cond.notify_all()

    def _release(self, n):
        if n > 0:
            with self._cond:
                self._queued = max(0, self._queued - n)
                self._cond.notify_all()

    def _fill(self):
        if self.pos:
            del self.buf[:self.pos]
            self.pos = 0
        with self._cond:
            while not self._chunks and not self._eof:
                self._need_more = True
                self._cond.notify_all()
                self._cond.wait()
            self._need_more = False
            if not self._chunks:
                # Deliver all buffered input first, just as a plain Input would.
                if self._error is not None:
                    raise self._error
                return False
            while self._chunks:
                self.buf += self._chunks.popleft()
        return True

    def readline(self, limit):
        line = super().readline(limit)
        self._release(len(line))
        return line

    def read(self, count):
        chunk = super().read(count)
        self._release(len(chunk))
        return chunk

    def waiting(self):
        with self._cond:
            return self.pos < len(self.buf) or bool(self._chunks)


def header_read(stream):
    fields = {}
    used = 0
    while True:
        line = stream.readline(MAX_HEADER + 1)
        if not line:
            if not fields:
                return None
            raise ValueError('truncated header')
        used += len(line)
        if used > MAX_HEADER or not line.endswith(b'\n'):
            raise ValueError('header too large or unterminated')
        line = line.rstrip(b'\r\n')
        if not line:
            return fields
        key, sep, value = line.partition(b'=')
        if not sep or not key or key in fields:
            raise ValueError('invalid or duplicate header field')
        fields[key] = value


def write_all(stream, data):
    if not data:
        return
    n = stream.write(data)
    if n == len(data):
        return
    if not n or n < 0:
        raise BrokenPipeError('short write')
    view = memoryview(data)[n:]
    while view:
        n = stream.write(view)
        if not n or n < 0:
            raise BrokenPipeError('short write')
        view = view[n:]


def header_write(stream, flush=True, **fields):
    write_all(stream, b''.join(str(k).encode() + b'=' + str(v).encode() + b'\n'
                               for k, v in fields.items()) + b'\n')
    if flush:
        stream.flush()


def read_exact(stream, count):
    result = bytearray()
    while len(result) < count:
        chunk = stream.read(count - len(result))
        if not chunk:
            raise ValueError('truncated PCM payload')
        result.extend(chunk)
    return result


class Separator:
    """Streaming WOLA, 2048-point Hann/512 hop; at most 2047 frames latency."""
    size, hop = 2048, 512

    def __init__(self, channels, sample_rate):
        self.channels = channels
        n, h = self.size, self.hop
        self.window = np.hanning(n).astype(np.float32)
        self.pending = np.zeros((channels, n-h), np.float32)
        self.ola = np.zeros((4, channels, n), np.float32)
        self.norm = np.zeros(n, np.float32)
        self.history = np.empty((0, n//2+1), np.float32)
        self.skip = n-h
        self.received = self.returned = 0
        self.finished = False
        from scipy.fft import rfft, irfft
        from scipy.ndimage import median_filter
        self._rfft, self._irfft, self._median_filter = rfft, irfft, median_filter
        self.workers = int(os.environ.get('STEMS_WORKERS', '4'))
        f = np.fft.rfftfreq(n, 1/sample_rate)
        self.low = (1 / (1 + (f/220)**6)).astype(np.float32)
        self.vocal_band = ((1/(1+(180/np.maximum(f, 1))**6)) *
                           (1/(1+(f/5000)**6))).astype(np.float32)

    def _harmonic(self, mag):
        """Median over each frame's last HISTORY magnitudes, as one streaming deque would."""
        hist = np.concatenate((self.history, mag))
        start = len(self.history)
        out = np.empty_like(mag)
        early = max(0, min(len(mag), HISTORY - 1 - start))
        for i in range(early):  # only the first frames of a session
            out[i] = np.median(hist[max(0, start+i+1-HISTORY):start+i+1], axis=0)
        if early < len(mag):
            # One 1-D median over every bin's history laid end to end: scipy's 1-D
            # path is far faster than np.median over windows or an n-D filter.
            # origin ends each window at its own frame; the outputs kept never
            # reach into the neighbouring bin.
            seg = np.ascontiguousarray(hist[start+early+1-HISTORY:].T)
            flat = self._median_filter(seg.ravel(), size=HISTORY, origin=HISTORY//2, mode='nearest')
            out[early:] = flat.reshape(seg.shape)[:, HISTORY-1:].T
        self.history = hist[-HISTORY:]
        return out

    def _process(self, x):
        self.pending = np.concatenate((self.pending, x), axis=1)
        n, h = self.size, self.hop
        count = (self.pending.shape[1] - n) // h + 1 if self.pending.shape[1] >= n else 0
        if not count:
            return np.empty((4, self.channels, 0), np.float32)
        # Every complete window at once: (channels, frames, n).
        frames = sliding_window_view(self.pending, n, axis=1)[:, :count*h:h]
        z = self._rfft(frames*self.window, workers=self.workers)
        mag = np.mean(abs(z), axis=0)
        harmonic = self._harmonic(mag)
        # Each frame's median across frequency, as one 1-D pass: 15 edge copies on
        # both sides of every row are exactly mode='nearest' for a 31-bin window.
        padded = np.pad(mag, ((0, 0), (15, 15)), mode='edge')
        percussive = self._median_filter(padded.ravel(), size=31, mode='nearest').reshape(padded.shape)[:, 15:-15]
        p_mask = percussive**2 / (harmonic**2 + percussive**2 + 1e-20)
        h_mask = 1-p_mask
        bass_mask = h_mask*self.low
        if self.channels == 2:
            # Mid/side coherence favors centered material; this also leaks
            # centered instruments and cannot identify a singer semantically.
            mid = abs((z[0]+z[1])*0.5)
            side = abs((z[0]-z[1])*0.5)
            center = np.clip((mid-side)/(mid+side+1e-10), 0, 1)
        else:
            center = np.ones_like(mag)
        vocal_mask = h_mask*(1-self.low)*self.vocal_band*center*0.8
        melody_mask = 1-p_mask-bass_mask-vocal_mask
        # Canonical worker order; native output mapping is documented in PROTOCOL.md.
        masks = np.stack((vocal_mask, bass_mask, p_mask, melody_mask))
        waves = self._irfft(masks[:, None]*z[None], n=n, workers=self.workers)*self.window
        pieces = []
        for i in range(count):
            self.ola += waves[:, :, i]
            self.norm += self.window**2
            out = self.ola[:, :, :h] / np.maximum(self.norm[:h], 1e-12)
            self.ola[:, :, :-h] = self.ola[:, :, h:]
            self.ola[:, :, -h:] = 0
            self.norm[:-h] = self.norm[h:]
            self.norm[-h:] = 0
            if self.skip:
                take = min(self.skip, h)
                out = out[:, :, take:]
                self.skip -= take
            if out.shape[-1]:
                pieces.append(out.copy())
        self.pending = self.pending[:, count*h:]
        if not pieces:
            return np.empty((4, self.channels, 0), np.float32)
        return np.concatenate(pieces, axis=2).astype(np.float32)

    def feed(self, x):
        if self.finished:
            raise ValueError('PCM after drain')
        if not np.isfinite(x).all():
            raise ValueError('non-finite PCM')
        self.received += x.shape[1]
        out = self._process(x)
        self.returned += out.shape[-1]
        return out

    def drain(self):
        if self.finished:
            return np.empty((4, self.channels, 0), np.float32)
        left = self.received-self.returned
        out = self._process(np.zeros((self.channels, self.size+self.hop), np.float32))
        out = out[:, :, :left]
        self.returned += out.shape[-1]
        self.finished = True
        if self.returned != self.received:
            raise ValueError('drain frame accounting mismatch')
        return out


# Leave headroom for the half-second random shift on a standard 7.8 s HTDemucs
# model so the common case needs only one inference per overlap-add window.
CHUNK, OVERLAP = 7.0, 0.75  # seconds: htdemucs window and crossfade


def demucs_mlx_available():
    return (sys.platform == 'darwin' and platform.machine().lower() in ('arm64', 'aarch64')
            and all(_module_available(m) for m in ('demucs_mlx', 'mlx')))


def torch_demucs_available():
    return all(_module_available(m) for m in ('torch', 'demucs', 'julius'))


def _module_available(name):
    if name in sys.modules:
        return sys.modules[name] is not None
    return importlib.util.find_spec(name) is not None


def preferred_engine():
    name = os.environ.get('STEMS_DEMUCS_ENGINE', '').strip().lower()
    if not name:
        legacy = os.environ.get('STEMS_MLX', '').strip().lower()
        if legacy in ('0', 'false', 'off', 'no'):
            return 'torch'
        return 'auto'
    if name in ('0', 'false', 'off', 'no'):
        name = 'torch'
    if name not in ('auto', 'mlx', 'torch'):
        raise ValueError('STEMS_DEMUCS_ENGINE must be auto, torch or mlx')
    return name


def available_engine():
    name = preferred_engine()
    if name in ('auto', 'mlx') and demucs_mlx_available():
        return 'mlx'
    if name in ('auto', 'torch') and torch_demucs_available():
        return 'torch'
    if name != 'auto':
        raise ValueError(f'requested HTDemucs engine {name} is not available')
    return None


def torch_cuda_indexes(compute_caps):
    """PyTorch wheel indexes to try, in order, for this machine's NVIDIA GPUs, from
    `nvidia-smi --query-gpu=compute_cap --format=csv,noheader` ("12.0" per GPU).
    Blackwell and newer (10.0 and up, an RTX 50 series is 12.0) run only on CUDA
    12.8 builds; older cards keep the 12.6 build, then 12.4. A driver too old to
    report the capability belongs to an older card."""
    majors = []
    for word in str(compute_caps or '').replace(',', ' ').split():
        try:
            majors.append(int(float(word)))
        except ValueError:
            pass
    return ['cu128'] if majors and max(majors) >= 10 else ['cu126', 'cu124']


def cuda_check():
    """'ok' when PyTorch runs a CUDA op here, else why not, in one line. A build
    for an older CUDA can report the device and still have no kernel for it."""
    try:
        import torch
    except ImportError:
        return 'PyTorch is not installed'
    if not torch.version.cuda:
        return 'PyTorch %s is a CPU-only build' % torch.__version__
    if not torch.cuda.is_available():
        return 'PyTorch %s (CUDA %s) finds no usable CUDA device' % (torch.__version__, torch.version.cuda)
    try:
        (torch.ones(1, device='cuda') + 1).item()
    except Exception as exc:
        # The GPU's capability, when a broken CUDA context still answers.
        try:
            gpu = ' (sm_%d%d)' % torch.cuda.get_device_capability(0)
        except Exception:
            gpu = ''
        return 'PyTorch %s (CUDA %s) cannot run on this GPU%s: %s' % (
            torch.__version__, torch.version.cuda, gpu, (str(exc).splitlines() or [''])[0])
    return 'ok'


def resolve_backend(name):
    """auto|hpss|demucs|htdemucs -> hpss or htdemucs."""
    if name in ('engine', 'official'):
        if not find_engine_stems_bin():
            raise ValueError('official Engine stems-processor was not found; install Engine DJ Desktop Stems or pass --engine-stems-bin')
        return 'engine'
    if name == 'hpss':
        return 'hpss'
    if not available_engine():
        if name == 'auto':
            return 'hpss'
        raise ValueError('HTDemucs needs PyTorch + demucs, or demucs-mlx on Apple Silicon')
    return 'htdemucs'


_model = None
_model_name = None

# #507: the separator model. Standard is htdemucs; High is htdemucs_ft, Demucs' fine-tuned bag of four models (cleaner
# stems, about four times the work per window). enginex-stemsd sets STEMS_DEMUCS_MODEL for each render from what the deck
# asked for; a worker run on its own may set it too. Anything else is Standard.
DEMUCS_MODELS = ('htdemucs', 'htdemucs_ft')
QUALITY_MODELS = {'standard': 'htdemucs', 'high': 'htdemucs_ft'}


def demucs_model():
    name = os.environ.get('STEMS_DEMUCS_MODEL', '').strip()
    if not name:
        return 'htdemucs'
    if name not in DEMUCS_MODELS:
        print('STEMS_DEMUCS_MODEL=%s is not one of %s; using htdemucs' % (name, ', '.join(DEMUCS_MODELS)), file=sys.stderr)
        return 'htdemucs'
    return name


def demucs_shifts_for(model_name):
    """Random-shift passes. 0 is allowed (#507): one shift has nothing to average with, so it adds time and
    randomness but no quality. htdemucs keeps its default of 1; the four-model bag defaults to 0 (repeatable,
    about half the time on demucs-mlx)."""
    return _env_int('STEMS_DEMUCS_SHIFTS', 0 if model_name == 'htdemucs_ft' else 1, 0, 5)


def is_model_bag(model):
    return bool(getattr(model, 'models', None))


def _env_float(name, default, minimum, maximum):
    try:
        value = float(os.environ.get(name, default))
    except (TypeError, ValueError):
        value = default
    return min(maximum, max(minimum, value))


def _env_int(name, default, minimum, maximum):
    try:
        value = int(os.environ.get(name, default))
    except (TypeError, ValueError):
        value = default
    return min(maximum, max(minimum, value))


def _cpu_thread_default():
    try:
        available = len(os.sched_getaffinity(0))
    except (AttributeError, OSError):
        available = os.cpu_count() or 1
    return min(8, max(1, available))


def _omp_thread_default():
    raw = os.environ.get('OMP_NUM_THREADS', '')
    try:
        return int(raw.split(',', 1)[0].strip())
    except (TypeError, ValueError):
        return _cpu_thread_default()


def configure_torch_threads(torch):
    stems_threads = os.environ.get('STEMS_TORCH_THREADS')
    if stems_threads is not None and stems_threads.strip():
        default = _omp_thread_default() if 'OMP_NUM_THREADS' in os.environ else _cpu_thread_default()
        torch.set_num_threads(_env_int('STEMS_TORCH_THREADS', default, 1, 128))
    elif 'OMP_NUM_THREADS' in os.environ:
        threads = min(128, max(1, _omp_thread_default()))
        torch.set_num_threads(threads)
    interop = _env_int('STEMS_TORCH_INTEROP_THREADS', 0, 0, 128)
    if interop:
        try:
            torch.set_num_interop_threads(interop)
        except RuntimeError:
            pass


def pick_device(torch, need=2 << 30):
    """#197 round 3: a CUDA card only when it has the memory for htdemucs (it has its own); Apple's GPU shares the
    computer's memory, which enginex-stemsd checked before the render started; else the CPU."""
    if torch.cuda.is_available():
        try:
            free = torch.cuda.mem_get_info()[0]
        except Exception:
            free = need
        if free >= need:
            return 'cuda'
        print('htdemucs on the CPU: the GPU has %.1f GB free' % (free / 2**30), file=sys.stderr)
    if torch.backends.mps.is_available():
        return 'mps'
    return 'cpu'


def peak_memory():
    """The worker's peak memory for the timing line: resident, and Metal's on Apple's GPU."""
    try:
        import resource
    except ImportError:  # Windows
        return ''
    rss = resource.getrusage(resource.RUSAGE_SELF).ru_maxrss * (1 if sys.platform == 'darwin' else 1024)
    mps = 0
    if getattr(load_demucs, 'device', '') == 'mps':
        try:  # Metal keeps its cache for the whole render, so at the end this is its peak
            import torch
            mps = torch.mps.driver_allocated_memory()
        except Exception:
            mps = 0
    return ', peak memory %.1f GB%s' % (rss / 2**30, ', mps %.1f GB' % (mps / 2**30) if mps else '')


def cached_htdemucs(get_model, name='htdemucs'):
    """#197 round 3: htdemucs from the local Hugging Face cache without asking the hub (demucs 4.1 fetches its
    weights there; every render used to ask online and log an unauthenticated-request warning). A missing or
    partial cache, or an older demucs without the hub, loads as before. `name` is htdemucs or htdemucs_ft (#507)."""
    try:
        from huggingface_hub import constants
    except ImportError:
        return get_model(name)
    online = constants.HF_HUB_OFFLINE
    constants.HF_HUB_OFFLINE = True
    try:
        return get_model(name)
    except Exception:
        pass
    finally:
        constants.HF_HUB_OFFLINE = online
    return get_model(name)


def offline_model_available(name):
    """#507: True when `name`'s weights load from this computer's caches alone, with every download refused
    (Hugging Face offline, torch.hub's downloader replaced). enginex-stemsd offers High only then, so a render
    never starts by fetching four checkpoints. Runs in a probe process of its own."""
    os.environ['HF_HUB_OFFLINE'] = '1'
    refused = []

    def refuse(*_args, **_kwargs):
        refused.append(name)
        raise OSError('download refused: %s is not installed' % name)
    try:
        try:  # demucs and a demucs-mlx conversion both fetch through torch.hub
            import torch.hub
            torch.hub.download_url_to_file = refuse
        except ImportError:
            pass
        if available_engine() == 'mlx':
            from demucs_mlx.api import Separator as MLXSeparator
            MLXSeparator(model=name, shifts=0, overlap=0.1, split=True, progress=False)
            return True
        from demucs.pretrained import get_model
        cached_htdemucs(get_model, name)
        return True
    except Exception as exc:
        # demucs-mlx words our own refusal as "Restricted Demucs checkpoint load failed", which reads like a conversion that
        # broke (#507): say what is missing and how to get it.
        if refused or 'downloading is disabled' in str(exc):
            print('%s is not installed on this computer (download refused by this check), so decks get Standard Stems quality. To add High, start the worker '
                  'once with --high-quality (-HighQuality on Windows): it downloads the model.' % name, file=sys.stderr)
        else:
            cause = exc.__cause__ or exc
            print('%s is not available offline: %s' % (name, (str(cause).splitlines() or [''])[0]), file=sys.stderr)
        return False


def available_qualities():
    """Stems qualities this worker can render now: always standard; high when htdemucs_ft is installed."""
    if available_engine() is None:
        return ['standard']
    return ['standard', 'high'] if offline_model_available(QUALITY_MODELS['high']) else ['standard']


def model_segment(model):
    """Native segment length in seconds for an htdemucs model or BagOfModels."""
    seg = getattr(model, 'segment', None)
    if seg is None:
        models = getattr(model, 'models', None)
        if models:
            seg = getattr(models[0], 'segment', None)
    try:
        seg = float(seg)
    except (TypeError, ValueError):
        return CHUNK
    return seg if seg > 0 else CHUNK


def _demucs_needs_split(frames, segment_frames, model_rate, shifts):
    # apply_model in demucs and demucs-mlx shifts BEFORE applying split.
    # Each shifted invocation extends its own input by at most 0.5 seconds
    # (not 0.5 seconds times the number of shifts).
    return frames + (int(model_rate * 0.5) if shifts else 0) > segment_frames


def _resample_np(x, src_rate, dst_rate):
    """Resample (..., n) float32 NumPy audio without requiring PyTorch."""
    src_rate, dst_rate = int(round(src_rate)), int(round(dst_rate))
    if src_rate == dst_rate:
        return x
    from scipy.signal import resample_poly
    g = math.gcd(src_rate, dst_rate)
    return resample_poly(x, dst_rate // g, src_rate // g, axis=-1).astype(np.float32, copy=False)


def _mlx_attention_precision():
    # demucs-mlx defaults attention layers to fp16; default to fp32 for PyTorch parity
    # (set STEMS_MLX_ATTN=fp16 for faster fp16 attention or STEMS_MLX_ATTN=default for library default).
    raw = os.environ.get('STEMS_MLX_ATTN', 'fp32').strip().lower()
    return raw if raw in ('fp32', 'fp16') else None


def _mlx_stem_array(value, channels):
    a = np.asarray(value, dtype=np.float32)
    while a.ndim > 2:
        a = a[0]
    if a.ndim == 2 and a.shape[0] != channels and a.shape[-1] == channels:
        a = a.T
    return a


def _graphics_gave_up(exc):
    """macOS ends a job of the graphics chip that takes too long: "[METAL] Command buffer execution failed: Caused GPU Timeout Error"."""
    text = str(exc).lower()
    return 'timeout' in text and ('metal' in text or 'gpu' in text)


class _DemucsOutput:
    """Share one estimate between the two wire formats.

    Live requests send only vocals, bass and drums. The deck reconstructs
    melody from its own mix, so don't materialize a fourth plane (including
    the context on both sides) just to discard it in _segment_pcm.
    """
    def __init__(self, predict):
        self.predict = predict

    def three(self, x, rate):
        channels, n = x.shape
        y = self.predict(x, rate)[:3, :, :n]
        if y.shape[-1] < n:
            y = np.pad(y, ((0, 0), (0, 0), (0, n - y.shape[-1])))
        if channels == 1:
            y = y.mean(axis=1, keepdims=True)
        return y

    def __call__(self, x, rate):
        # Whole-track renderers still expect four stems summing to the mix.
        y = self.three(x, rate)
        result = np.empty((4,) + x.shape, dtype=np.result_type(x, y))
        result[:3] = y
        np.sum(y, axis=0, out=result[3])
        np.subtract(x, result[3], out=result[3])
        return result


def load_demucs_mlx(allow_torch_fallback=None):
    """Pure open-source Apple Silicon MLX htdemucs separator (demucs-mlx)."""
    global _model, _model_name
    from demucs_mlx.api import Separator as MLXSeparator
    name = demucs_model()
    demucs_overlap = _env_float('STEMS_DEMUCS_OVERLAP', 0.25, 0.0, 0.5)
    shifts = demucs_shifts_for(name)
    if _model is None or not isinstance(_model, MLXSeparator) or _model_name != name:
        kwargs = dict(model=name, shifts=shifts,
                      overlap=demucs_overlap, split=False, progress=False)
        attn = _mlx_attention_precision()
        if attn is not None:
            try:
                if 'attention_precision' in inspect.signature(MLXSeparator.__init__).parameters:
                    kwargs['attention_precision'] = attn
            except (TypeError, ValueError):
                pass
        _model = MLXSeparator(**kwargs)
        _model_name = name
    sep = _model
    load_demucs.device = 'mlx'
    load_demucs.model = name
    seg_samples = int(model_segment(sep.model) * sep.samplerate)
    # #507: a model bag always splits. Unsplit, each 7 s window became one long Metal job per model; on an 8 GB M1
    # macOS stopped it with a GPU timeout, and it was far slower (44 s against 3.2 s per window, measured by the reporter).
    always_split = is_model_bag(sep.model)
    if allow_torch_fallback is None:
        allow_torch_fallback = preferred_engine() == 'auto' and torch_demucs_available()
    fallback = {'torch': None, 'short': False}

    def separate(x, rate):
        global _model
        if fallback['torch'] is not None:
            return fallback['torch'](x, rate)
        try:
            try:
                y = on_graphics(x, rate)
            except Exception as exc:
                # A Mac that is busy with something else is late once; the song is fine (GitHub's rented Mac left one out, 2026-12-25).
                if fallback['short'] or not _graphics_gave_up(exc):
                    raise
                print('The graphics chip took too long. Once more, in shorter pieces from here on.', file=sys.stderr, flush=True)
                fallback['short'] = True
                y = on_graphics(x, rate)
        except Exception as exc:
            if not allow_torch_fallback:
                raise
            print('demucs-mlx failed (%s); using PyTorch' % (str(exc).splitlines() or [''])[0], file=sys.stderr)
            _model = None
            other = _load_demucs_torch()
            # Stay on the raw estimator: cropping, mono and the residual
            # are handled by this adapter already.
            fallback['torch'] = other.predict if isinstance(other, _DemucsOutput) else other
            return fallback['torch'](x, rate)
        return y

    def on_graphics(x, rate):
        mix = np.ascontiguousarray(x, dtype=np.float32)
        rate_i = int(round(rate))
        if rate_i != sep.samplerate:
            mix = _resample_np(mix, rate_i, sep.samplerate)
        if x.shape[0] == 1:
            mix = np.repeat(mix, 2, axis=0)
        use_split = always_split or fallback['short'] or _demucs_needs_split(mix.shape[-1], seg_samples, sep.samplerate, shifts)
        if sep.split != use_split:
            sep.update_parameter(split=use_split)
        _, stems = sep.separate_tensor(mix)
        y = np.stack([_mlx_stem_array(stems[s], 2) for s in ('vocals', 'bass', 'drums')])
        if rate_i != sep.samplerate:
            y = _resample_np(y, sep.samplerate, rate_i)
        return y

    return _DemucsOutput(separate)


def _use_cuda_fp16(torch, device):
    if device != 'cuda':
        return False
    mode = os.environ.get('STEMS_FP16', 'auto').strip().lower()
    if mode in ('0', 'false', 'no', 'off'):
        return False
    if mode in ('1', 'true', 'yes', 'on'):
        return True
    try:
        return torch.cuda.get_device_capability(0)[0] >= 7
    except Exception:
        return False


def _load_demucs_torch():
    global _model, _model_name
    os.environ.setdefault('PYTORCH_ENABLE_MPS_FALLBACK', '1')
    import torch
    from demucs.apply import apply_model
    from demucs.pretrained import get_model
    from julius import resample_frac
    device = pick_device(torch)
    configure_torch_threads(torch)
    name = demucs_model()
    if _model is None or not hasattr(_model, 'sources') or _model_name != name:
        _model = cached_htdemucs(get_model, name).to(device).eval()
        _model_name = name
    use_fp16 = _use_cuda_fp16(torch, device)
    load_demucs.device = 'cuda-fp16' if use_fp16 else device
    load_demucs.model = name
    model = _model
    order = [model.sources.index(s) for s in ('vocals', 'bass', 'drums')]
    seg_samples = int(model_segment(model) * model.samplerate)
    default_overlap = 0.1 if device == 'cpu' else 0.25
    demucs_overlap = _env_float('STEMS_DEMUCS_OVERLAP', default_overlap, 0.0, 0.5)
    demucs_shifts = demucs_shifts_for(name)

    def separate(x, rate):
        channels, n = x.shape
        mix = torch.from_numpy(np.ascontiguousarray(x))
        rate = int(round(rate))
        if rate != model.samplerate:
            mix = resample_frac(mix, rate, model.samplerate)
        if channels == 1:
            mix = mix.repeat(2, 1)
        mix_len = mix.shape[-1] if hasattr(mix, 'shape') else int(round(n * model.samplerate / rate))
        use_split = _demucs_needs_split(mix_len, seg_samples, model.samplerate, demucs_shifts)
        with torch.no_grad():
            if use_fp16:
                with torch.amp.autocast('cuda', dtype=torch.float16):
                    y = apply_model(model, mix[None], device=device, split=use_split,
                                    overlap=demucs_overlap, shifts=demucs_shifts,
                                    progress=False)[0][order]
                y = y.float()
            else:
                y = apply_model(model, mix[None], device=device, split=use_split,
                                overlap=demucs_overlap, shifts=demucs_shifts,
                                progress=False)[0][order]
        if rate != model.samplerate:
            y = resample_frac(y, model.samplerate, rate)
        y = y.cpu().numpy().astype(np.float32, copy=False)
        if device == 'mps' and os.environ.get('STEMS_MPS_EMPTY_CACHE') == '1':
            # #197 round 4: off. Round 3 emptied Metal's cache after every chunk; with it the 8 GB Mac mini stopped
            # for over 30 s a few chunks into two renders in a row, and the deck gave up. Kept only to repeat that test.
            torch.mps.empty_cache()
        return y
    return _DemucsOutput(separate)


def load_demucs():
    """Returns separate(x (channels, n) float32, rate) -> (4, channels, n)."""
    global _model
    if available_engine() == 'mlx':
        try:
            return load_demucs_mlx()
        except Exception as exc:
            if preferred_engine() != 'auto' or not torch_demucs_available():
                raise
            _model = None
            print('demucs-mlx unavailable, falling back to PyTorch: %s' % exc, file=sys.stderr)
    return _load_demucs_torch()


class DemucsSeparator:
    """Chunked neural separation: windows of CHUNK seconds overlap by OVERLAP
    seconds and are crossfaded linearly. Output frame k is always input frame
    k's stems (latency is one window), as the deck's melody rebuild needs."""

    def __init__(self, channels, sample_rate, separate=None, chunk=CHUNK, overlap=OVERLAP):
        self.channels, self.rate = channels, sample_rate
        self.separate = separate or load_demucs()
        chunk = _env_float('STEMS_DEMUCS_CHUNK', chunk, 1.0, 60.0)
        overlap = _env_float('STEMS_DEMUCS_CROSSFADE', overlap, 0.0, chunk / 2)
        self.size = max(2, int(chunk*sample_rate))
        self.overlap = min(int(overlap*sample_rate), self.size//2)
        self.fade = ((np.arange(self.overlap)+0.5)/max(self.overlap, 1)).astype(np.float32)
        self.fade_out = 1 - self.fade
        # Fill a single contiguous model window. Concatenating every small
        # pipe block recopied the entire prefix, quadratic in blocks/window.
        self.window = np.empty((channels, self.size), np.float32)
        self.filled = 0
        self.tail = None
        self.received = self.returned = 0
        self.finished = False

    def _run(self):
        y = self.separate(self.window, self.rate)
        # The encoder can still be reading one result when we refill the
        # window. A stand-in returning a view must not leak our scratch space.
        if not y.flags.writeable or np.may_share_memory(y, self.window):
            y = y.copy()
        if self.tail is not None:
            head = y[:, :, :self.overlap]
            head *= self.fade
            head += self.tail
        return y

    def feed(self, x):
        if self.finished:
            raise ValueError('PCM after drain')
        if x.ndim != 2 or x.shape[0] != self.channels:
            raise ValueError('wrong PCM dimensions')
        if not np.isfinite(x).all():
            raise ValueError('non-finite PCM')
        self.received += x.shape[1]
        hop, pieces = self.size - self.overlap, []
        while x.shape[1]:
            n = min(self.size - self.filled, x.shape[1])
            self.window[:, self.filled:self.filled+n] = x[:, :n]
            self.filled += n
            x = x[:, n:]
            if self.filled < self.size:
                break
            y = self._run()
            pieces.append(y[:, :, :hop])
            if self.overlap:
                # Store just the outgoing side of the fade, not a view that
                # would pin a whole model result through the next inference.
                if self.tail is None:
                    self.tail = np.empty_like(y[:, :, hop:])
                np.multiply(y[:, :, hop:], self.fade_out, out=self.tail)
                self.window[:, :self.overlap] = self.window[:, hop:]
            self.filled = self.overlap
        if not pieces:
            return np.empty((4, self.channels, 0), np.float32)
        out = pieces[0] if len(pieces) == 1 else np.concatenate(pieces, axis=2)
        self.returned += out.shape[-1]
        return out

    def drain(self):
        if self.finished:
            return np.empty((4, self.channels, 0), np.float32)
        self.finished = True
        left = self.filled
        out = np.empty((4, self.channels, 0), np.float32)
        if left:
            self.window[:, left:] = 0
            out = self._run()[:, :, :left]
        self.returned += left
        if self.returned != self.received:
            raise ValueError('drain frame accounting mismatch')
        return out


AAC_WINDOW_LEN = 2
AAC_WINDOW_MAX = 15
AAC_ACTIVE_POWER = 3e-5  # 50% safety margin above deck aac.go's 2e-5 threshold


class _ActiveWindowTracker:
    """Tracks the first active 2 s window within [0, 15 s) for aac2 pcm=0 switching.

    Matches internal/stems/aac.go's active() rule with a 1.5x power margin and a 1 s
    post-window safety tail so the deck is guaranteed to find and verify the check window
    before PCM bytes stop. Quiet intros with no active 2 s window in the first 15 s keep
    sending full PCM for the whole track.
    """

    def __init__(self, sample_rate, channels):
        self.rate = max(1, int(round(sample_rate)))
        self.nplanes = 4 * channels
        self.max_frames = AAC_WINDOW_MAX * self.rate
        self.buckets = np.zeros((AAC_WINDOW_MAX, self.nplanes), dtype=np.float64)
        self.lpf_tail = np.zeros((self.nplanes, 8), dtype=np.float64)
        self.frames = 0
        self.checked_sec = 0
        self.win_end = None
        self.pcm_stop = None

    def feed(self, chunk):
        if self.win_end is not None or self.frames >= self.max_frames or chunk.shape[-1] == 0:
            return
        flat = chunk.reshape(self.nplanes, -1).astype(np.float64, copy=False)
        # Apply the same 8-tap moving-average low-pass filter as stems_encode.h se_check()
        # so bright fs/8 intros whose low-pass power is zero are not selected.
        ext = np.concatenate((self.lpf_tail, flat), axis=1)
        cs = np.cumsum(ext, axis=1)
        lpf = (cs[:, 8:] - cs[:, :-8]) / 8.0
        self.lpf_tail = ext[:, -8:].copy()
        pos, total = 0, lpf.shape[1]
        while pos < total and self.frames < self.max_frames:
            sec = self.frames // self.rate
            rem = self.rate - (self.frames % self.rate)
            take = min(total - pos, rem, self.max_frames - self.frames)
            seg = lpf[:, pos:pos + take]
            self.buckets[sec] += np.sum(seg * seg, axis=1)
            pos += take
            self.frames += take
            while self.checked_sec + AAC_WINDOW_LEN <= self.frames // self.rate:
                w = self.checked_sec
                power = self.buckets[w:w + AAC_WINDOW_LEN].sum(axis=0)
                if int(np.sum(power > AAC_ACTIVE_POWER * AAC_WINDOW_LEN * self.rate)) >= 2:
                    self.win_end = (w + AAC_WINDOW_LEN) * self.rate
                    self.pcm_stop = (w + AAC_WINDOW_LEN + 1) * self.rate
                    return
                self.checked_sec += 1

    def can_omit_pcm(self, sent_frames, encoder_last_end):
        return (self.pcm_stop is not None and sent_frames >= self.pcm_stop
                and encoder_last_end >= self.win_end)


def _aac_mode():
    val = os.environ.get('ENGINEX_STEMS_AAC', '').strip()
    if val == '2':
        return 2
    if val == '1':
        return 1
    return 0


def engine_encoder(rate, channels, packed_stems=3):
    """#197: Engine's stems encode on this computer when the deck asked for it (ENGINEX_STEMS_AAC=1|2), else None."""
    if _aac_mode() == 0:
        return None
    try:
        sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
        from engine_aac import EngineEncoder
        encoder = EngineEncoder(rate, channels, packed_stems=4) if packed_stems == 4 else EngineEncoder(rate, channels)
    except Exception as e:  # no PyAV, a mono track, an unknown FFmpeg layout: the deck encodes as before
        print('AAC packets for the deck: off (%s)' % e, file=sys.stderr)
        return None
    print('AAC packets for the deck: on (aac%d)' % _aac_mode(), file=sys.stderr)
    return encoder


def _official_mod():
    here = os.path.dirname(os.path.abspath(__file__))
    if here not in sys.path:
        sys.path.insert(0, here)
    import official
    return official



def _engine_exe_name():
    return _official_mod().exe_name()


def _engine_candidates(home=None):
    return _official_mod().candidate_paths(home=home)


def find_engine_stems_bin(explicit=None):
    """Find a user-supplied official stems-processor without downloading it."""
    return _official_mod().find_official_processor(explicit=explicit)


def _header_raw(stream):
    raw = bytearray()
    fields = {}
    while True:
        line = stream.readline(MAX_HEADER + 1)
        if not line:
            if not fields:
                return None, b''
            raise ValueError('truncated native header')
        raw.extend(line)
        if len(raw) > MAX_HEADER or not line.endswith(b'\n'):
            raise ValueError('native header too large or unterminated')
        line = line.rstrip(b'\r\n')
        if not line:
            return fields, bytes(raw)
        key, sep, value = line.partition(b'=')
        if not sep or not key or key in fields:
            raise ValueError('invalid native header')
        fields[key] = value


def _native_env(native_bin):
    env = os.environ.copy()
    directory = os.path.dirname(os.path.abspath(native_bin))
    if os.name == 'nt':
        env['PATH'] = directory + os.pathsep + env.get('PATH', '')
    else:
        env['LD_LIBRARY_PATH'] = directory + os.pathsep + env.get('LD_LIBRARY_PATH', '')
    return env


class _MixFIFO:
    def __init__(self, channels):
        self.channels = channels
        self._lock = threading.Lock()
        self._chunks = deque()
        self._off = 0
        self._frames = 0

    def push(self, x):
        if x.size:
            with self._lock:
                self._chunks.append(x)
                self._frames += x.shape[1]

    def pop(self, frames):
        with self._lock:
            frames = min(frames, self._frames)
            out = np.empty((self.channels, frames), np.float32)
            copied = 0
            while copied < frames:
                chunk = self._chunks[0]
                take = min(frames - copied, chunk.shape[1] - self._off)
                out[:, copied:copied + take] = chunk[:, self._off:self._off + take]
                copied += take
                self._off += take
                self._frames -= take
                if self._off == chunk.shape[1]:
                    self._chunks.popleft()
                    self._off = 0
            return out


def _rewrite_num_threads(raw, threads):
    """Replace or add numThreads while preserving every other init line byte-for-byte."""
    lines = raw.splitlines(keepends=True)
    if not lines or lines[-1].strip(b'\r\n'):
        raise ValueError('native init header is not terminated')
    blank = lines.pop()
    replaced = False
    for i, line in enumerate(lines):
        if line.startswith(b'numThreads='):
            newline = b'\r\n' if line.endswith(b'\r\n') else b'\n'
            lines[i] = b'numThreads=' + str(threads).encode() + newline
            replaced = True
    if not replaced:
        newline = b'\r\n' if any(line.endswith(b'\r\n') for line in lines) else b'\n'
        lines.append(b'numThreads=' + str(threads).encode() + newline)
    return b''.join(lines) + blank


def _engine_threads():
    raw = os.environ.get('ENGINEX_ENGINE_STEMS_THREADS', '').strip()
    if not raw:
        return min(4, os.cpu_count() or 1)
    try:
        return max(0, int(raw))
    except ValueError:
        return min(4, os.cpu_count() or 1)


def serve_engine_native(native_bin, src, dst, hv=None, pv=None):
    """Relay Engine's stream to a user-installed official stems processor."""
    import subprocess
    off = _official_mod()
    native_bin = find_engine_stems_bin(native_bin) or native_bin
    if not native_bin or not os.path.isfile(native_bin):
        raise ValueError('official Engine stems-processor was not found; install Engine DJ Desktop Stems or pass --engine-stems-bin')
    ok, reason = off.check_binary_compatible(native_bin)
    if not ok:
        raise ValueError(reason)
    hv = off.clean_version(hv if hv is not None else os.environ.get('ENGINEX_STEMS_HV'), '1.0.0')
    pv = off.clean_version(pv if pv is not None else os.environ.get('ENGINEX_STEMS_PV'), '1.6.0')
    packed_stems = 4 if os.environ.get('ENGINEX_STEMS_PACKED_STEMS', '').strip() == '4' else 3
    cmd = off.launch_command(native_bin, ['-s', '-hv', hv, '-pv', pv])
    proc = subprocess.Popen(cmd, stdin=subprocess.PIPE,
                            stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, bufsize=1 << 20,
                            env=_native_env(native_bin))
    started = time.monotonic()
    prep_done_at = None
    state = {
        'channels': 0,
        'sample_rate': 0.0,
        'max_block': 0,
        'blocks_in': 0,
        'frames_in': 0,
        'input_done': False,
        'mix': None,
        'init_ready': threading.Event(),
        'input_error': [],
    }
    output_lock = threading.Lock()
    encoder_lock = threading.Lock()
    encoder = None
    encoder_thread = None
    encoder_jobs = None
    encoder_flush = object()
    encoder_failed = False
    encoder_last_end = [-1024]
    flushing = [True]
    aac_mode = _aac_mode()
    active_window = None
    pcm_omitted = False
    pcm_omitted_at = 0.0
    input_thread = None

    def write_output(data, flush=True):
        with output_lock:
            write_all(dst, data)
            if flush:
                dst.flush()

    def record(message, flush=False):
        nonlocal encoder_last_end
        with output_lock:
            if len(message) >= 24 and message[0] == ord('P'):
                pts, dur = struct.unpack_from('<qq', message, 8)
                with encoder_lock:
                    encoder_last_end[0] = pts + dur
            header_write(dst, aac=len(message))
            write_all(dst, message)
            if flush or flushing[0]:
                dst.flush()

    def disable_encoder():
        nonlocal encoder, encoder_failed
        with encoder_lock:
            encoder = None
            encoder_failed = True
        flushing[0] = True

    def encode_batch(batch):
        if batch is None or batch.shape[-1] == 0:
            return
        with encoder_lock:
            current = encoder
        if current is None:
            return
        try:
            messages = current.encode(batch)
            for message in messages:
                record(message)
            with output_lock:
                dst.flush()
        except Exception as exc:
            print('AAC packets for the deck stopped: %s' % exc, file=sys.stderr)
            try:
                record(struct.pack('<cBHIQ', b'E', 0, 0, 0, 0), flush=True)
            finally:
                disable_encoder()

    encoder_stopped = threading.Event()

    def encoder_loop():
        pending = []
        pending_frames = 0
        pending_replies = deque()  # (mode, chunk, raw_header, end_frame)

        def drain_replies(force_all=False):
            if not pending_replies:
                return
            with encoder_lock:
                ok = encoder is not None and not encoder_failed
                last_end = encoder_last_end[0]
            buf = bytearray()
            while pending_replies:
                mode_r, chunk_r, raw_r, end_r = pending_replies[0]
                if not force_all and ok and end_r > last_end:
                    break
                pending_replies.popleft()
                n_r = chunk_r.shape[-1]
                if mode_r == 'nopcm' and ok:
                    buf.extend(b'returnFrames=' + str(n_r).encode() + b'\npcm=0\n\n')
                else:
                    buf.extend(raw_r)
                    buf.extend(chunk_r.astype('<f4', copy=False).tobytes(order='C'))
            if buf:
                write_output(bytes(buf), flush=True)

        def flush_pending(force_all=False):
            nonlocal pending, pending_frames
            if pending:
                with encoder_lock:
                    ok = encoder is not None and not encoder_failed
                if ok:
                    encode_batch(np.concatenate(pending, axis=2))
                pending, pending_frames = [], 0
            drain_replies(force_all=force_all)

        try:
            while True:
                try:
                    item = encoder_jobs.get(timeout=0.05 if pending else None)
                except queue.Empty:
                    flush_pending()
                    continue
                try:
                    if item is None:
                        flush_pending(force_all=False)
                        with encoder_lock:
                            current = encoder
                            failed = encoder_failed
                        if current is not None and not failed:
                            try:
                                for message in current.finish():
                                    record(message)
                                with output_lock:
                                    dst.flush()
                            except Exception as exc:
                                print('AAC packets for the deck stopped: %s' % exc, file=sys.stderr)
                                try:
                                    record(struct.pack('<cBHIQ', b'E', 0, 0, 0, 0), flush=True)
                                finally:
                                    disable_encoder()
                        drain_replies(force_all=True)
                        return
                    if isinstance(item, tuple) and len(item) == 2 and item[0] is encoder_flush:
                        flush_pending()
                        item[1].set()
                        continue
                    mode, chunk_item, raw_item, end_frame = item
                    with encoder_lock:
                        failed = encoder_failed or encoder is None
                    pending_replies.append((mode, chunk_item, raw_item, end_frame))
                    if failed:
                        # Encoder already failed: emit in strict FIFO order without re-encoding.
                        pending, pending_frames = [], 0
                        drain_replies(force_all=True)
                    else:
                        pending.append(chunk_item)
                        pending_frames += chunk_item.shape[-1]
                        if pending_frames >= AAC2_BATCH_FRAMES:
                            flush_pending()
                finally:
                    encoder_jobs.task_done()
        except BaseException as exc:
            print('AAC encoder thread exited unexpectedly: %s' % exc, file=sys.stderr)
            disable_encoder()
            try:
                drain_replies(force_all=True)
            except Exception:
                pass
            while True:
                try:
                    rem = encoder_jobs.get_nowait()
                except queue.Empty:
                    break
                try:
                    if isinstance(rem, tuple) and len(rem) == 2 and rem[0] is encoder_flush:
                        rem[1].set()
                    elif isinstance(rem, tuple) and len(rem) == 4:
                        _, chunk_r, raw_r, _ = rem
                        try:
                            write_output(raw_r + chunk_r.astype('<f4', copy=False).tobytes(order='C'), flush=True)
                        except Exception:
                            pass
                finally:
                    encoder_jobs.task_done()
        finally:
            encoder_stopped.set()

    def put_encoder_job(item):
        while True:
            if encoder_stopped.is_set() or (encoder_thread is not None and not encoder_thread.is_alive()):
                return False
            try:
                encoder_jobs.put(item, timeout=0.2)
                return True
            except queue.Full:
                continue

    def wait_encoder_flush():
        ev = threading.Event()
        if not put_encoder_job((encoder_flush, ev)):
            return
        while not ev.wait(0.2):
            if encoder_stopped.is_set() or (encoder_thread is not None and not encoder_thread.is_alive()):
                break

    def start_encoder():
        nonlocal encoder, encoder_thread, encoder_jobs, active_window
        if encoder_thread is not None or aac_mode == 0 or state['channels'] != 2:
            return
        try:
            current = engine_encoder(state['sample_rate'], state['channels'], packed_stems=packed_stems)
        except TypeError:
            # Allow test stubs matching the legacy 2-arg engine_encoder(rate, channels) signature.
            current = engine_encoder(state['sample_rate'], state['channels'])
        if current is None:
            return
        encoder = current
        record(current.session(), flush=True)
        flushing[0] = False
        encoder_stopped.clear()
        encoder_jobs = queue.Queue(maxsize=256)
        encoder_thread = threading.Thread(target=encoder_loop, daemon=True)
        encoder_thread.start()
        if aac_mode == 2:
            active_window = _ActiveWindowTracker(state['sample_rate'], state['channels'])

    def stop_encoder():
        if encoder_thread is None:
            return
        if not encoder_stopped.is_set() and encoder_thread.is_alive():
            put_encoder_job(None)
        encoder_thread.join(timeout=10)

    def pump_in():
        blocks_since_flush = 0
        try:
            fields, raw = _header_raw(src)
            while fields == {}:  # stray blank lines before init (#38)
                fields, raw = _header_raw(src)
            if fields is None:
                return
            channels = int(fields[b'numChannels'])
            sample_rate = float(fields[b'sampleRate'])
            max_block = int(fields[b'maxBlockSize'])
            if channels not in (1, 2) or not 8000 <= sample_rate <= MAX_RATE:
                raise ValueError('unsupported channel count or sample rate')
            if not 1 <= max_block <= MAX_BLOCK:
                raise ValueError('unsupported block size')
            threads = _engine_threads()
            init_out = _rewrite_num_threads(raw, threads) if threads > 0 else raw
            state.update(channels=channels, sample_rate=sample_rate, max_block=max_block,
                         mix=_MixFIFO(channels))
            proc.stdin.write(init_out)
            proc.stdin.flush()
            state['init_ready'].set()
            while True:
                fields, raw = _header_raw(src)
                if fields is None:
                    break
                action = fields.get(b'action')
                proc.stdin.write(raw)
                if action == b'block':
                    count = int(fields[b'numSamples'])
                    if count < 0 or count > max_block:
                        raise ValueError('invalid PCM frame count')
                    payload = read_exact(src, count * channels * 4) if count else b''
                    state['blocks_in'] += 1
                    state['frames_in'] += count
                    if payload:
                        if packed_stems != 4:
                            state['mix'].push(np.frombuffer(payload, dtype='<f4').reshape(channels, count))
                        proc.stdin.write(payload)
                    blocks_since_flush += 1
                if action == b'done':
                    state['input_done'] = True
                if action == b'done' or blocks_since_flush >= 16 or not src.waiting():
                    proc.stdin.flush()
                    blocks_since_flush = 0
                if action == b'done':
                    break
        except Exception as exc:
            state['input_error'].append(exc)
        finally:
            state['init_ready'].set()
            try:
                proc.stdin.close()
            except OSError:
                pass

    try:
        input_thread = threading.Thread(target=pump_in, daemon=True)
        input_thread.start()
        return_channels = 0
        sent_frames = 0
        replies_out = 0
        pending_zero = False
        renderer_done = False
        returned_frames = 0  # every frame the child answered, whatever its reply carried
        while True:
            fields, raw = _header_raw(proc.stdout)
            if fields is None:
                break
            is_done = b'done' in fields
            if (b'error' in fields or fields.get(b'preparing') == b'failed'
                    or fields.get(b'done') in (b'0', b'false', b'failed')):
                raise ValueError('native processor rejected')
            has_width = b'numReturnChannels' in fields
            if has_width:
                if not state['init_ready'].wait(30):
                    raise TimeoutError('official stems processor did not receive init')
                if state['input_error']:
                    raise state['input_error'][0]
                return_channels = int(fields[b'numReturnChannels'])
                if return_channels != state['channels'] * 4:
                    raise ValueError('official stems processor returned an unsupported channel count')
                prep_done_at = time.monotonic()
            if b'returnFrames' not in fields:
                if not is_done:
                    # Control headers (session, preparing, numReturnChannels) must be flushed
                    # BEFORE start_encoder() emits 'S' so the deck pipeline has p.planes ready.
                    write_output(raw, flush=True)
                if has_width:
                    start_encoder()
                renderer_done = renderer_done or is_done
                continue
            if has_width:
                start_encoder()
            n = int(fields[b'returnFrames'])
            if return_channels <= 0:
                raise ValueError('official stems processor returned PCM before numReturnChannels')
            if n < 0 or n > state['max_block']:
                raise ValueError('official stems processor returned an invalid frame count')
            returned_frames += n
            pcm = fields.get(b'pcm') != b'0'
            payload = b'' if not pcm or n == 0 else read_exact(proc.stdout, n * return_channels * 4)
            chunk = None
            if n and pcm and return_channels:
                arr = np.frombuffer(payload, dtype='<f4').reshape(return_channels, n).copy()
                if return_channels == state['channels'] * 4:
                    chunk = arr.reshape(4, state['channels'], n)
                    if packed_stems != 4:
                        mix_n = state['mix'].pop(n)
                        if mix_n.shape[1] != n:
                            raise ValueError('official stems processor returned frames before input was queued')
                        chunk[3] = mix_n - chunk[:3].sum(axis=0)
                        payload = chunk.astype('<f4', copy=False).tobytes(order='C')
                sent_frames += n
            if n == 0:
                if is_done:
                    pending_zero = True
                else:
                    # Forward mid-stream returnFrames=0 immediately (official lookahead ticks).
                    write_output(raw, flush=True)
                    replies_out += 1
                renderer_done = renderer_done or is_done
                continue
            if chunk is not None and encoder_thread is not None:
                if active_window is not None and not pcm_omitted:
                    if active_window.pcm_stop is not None and sent_frames - n >= active_window.pcm_stop:
                        wait_encoder_flush()
                        with encoder_lock:
                            last_end = encoder_last_end[0]
                            current = encoder
                        if current is not None and active_window.can_omit_pcm(sent_frames - n, last_end):
                            pcm_omitted = True
                            pcm_omitted_at = (sent_frames - n) / max(state['sample_rate'], 1.0)
                    if not pcm_omitted:
                        active_window.feed(chunk)
                with encoder_lock:
                    enc_ok = encoder is not None and not encoder_failed
                mode = 'nopcm' if (pcm_omitted and enc_ok) else 'pcm'
                # Always keep replies on the single FIFO encoder queue while encoder_thread is running
                # so encoder failure mid-batch can never reorder replies on stdout.
                if not put_encoder_job((mode, chunk, raw, sent_frames)):
                    encoder_thread.join(timeout=1)
                    write_output(raw + (payload if payload else b''), flush=True)
            else:
                write_output(raw + (payload if payload else b''), flush=True)
            replies_out += 1
            renderer_done = renderer_done or is_done
        input_thread.join(timeout=10)
        if state['input_error']:
            raise state['input_error'][0]
        # Bound the wait after stdout EOF (a child that closed stdout and keeps working must not hold the
        # bridge): the same 2 s terminate/kill policy as the cleanup below. Once the child has closed its output
        # the accounting below decides whether the render is whole, so our own termination is not a failure.
        # The exit status is kept: only a status that is our own TERM/KILL ending the child (a negative one, or one
        # still unknown after the waits) counts as success. A positive status the child reports itself, even
        # from its TERM handler, is its own failure (107 round 2).
        try:
            rc = proc.wait(timeout=2)
        except subprocess.TimeoutExpired:
            proc.terminate()
            try:
                rc = proc.wait(timeout=2)
            except subprocess.TimeoutExpired:
                proc.kill()
                try:
                    rc = proc.wait(timeout=2)
                except subprocess.TimeoutExpired:
                    rc = None
            # Windows has no SIGKILL and reports positive process exit codes.
            # Only forgive actual POSIX signal statuses after our bounded reap.
            reap_signals = (-signal.SIGTERM, -signal.SIGKILL) if os.name == 'posix' else ()
            if rc is None or rc in reap_signals:
                rc = 0
        if rc != 0:
            raise ValueError('official stems processor exited with status %d' % rc)
        # The input was complete (Engine sent done) but the child answered fewer frames: this is a short render,
        # never a success. Raise before any padding or the final zero reply, so the deck's pipeline sees the
        # renderer end without its final reply and finishes the session itself.
        if state['input_done'] and returned_frames < state['frames_in']:
            raise ValueError('official stems processor returned %d of %d frames' % (returned_frames, state['frames_in']))
        stop_encoder()
        if return_channels > 0 and (renderer_done or pending_zero or sent_frames > 0):
            # pipeline.go marks p.final when returnFrames=0 arrives with replies > blocks.
            while replies_out < state['blocks_in']:
                write_output(b'returnFrames=0\n\n', flush=True)
                replies_out += 1
            write_output(b'returnFrames=0\n\n', flush=True)
    finally:
        if proc.poll() is None:
            proc.terminate()
            try:
                proc.wait(timeout=2)
            except subprocess.TimeoutExpired:
                proc.kill()
                proc.wait(timeout=2)
        if input_thread is not None and input_thread.is_alive():
            input_thread.join(timeout=1)
        if encoder_thread is not None and encoder_thread.is_alive():
            try:
                put_encoder_job(None)
                encoder_thread.join(timeout=5)
            except Exception:
                pass
        for stream in (proc.stdin, proc.stdout):
            try:
                if stream and not stream.closed:
                    stream.close()
            except OSError:
                pass
        now = time.monotonic()
        prep = (prep_done_at - started) if prep_done_at is not None else 0.0
        elapsed = now - started
        print('render: engine prep=%.3f run=%.3f aac2_at=%.3f packed_stems=%d frames=%d' %
              (prep, elapsed, pcm_omitted_at, packed_stems, sent_frames), file=sys.stderr)

def serve(src, dst, backend='hpss'):
    if backend == 'engine':
        return serve_engine_native(os.environ.get('ENGINEX_ENGINE_STEMS_BIN') or os.environ.get('ENGINEX_STEMS_OFFICIAL_BIN') or os.environ.get('ENGINEX_NATIVE_STEMS_BIN'), src, dst)
    # The original parent treats initReply/ack/feedback/reply as log labels;
    # they are not required keys on the wire.
    header_write(dst, session='FFFFFFFFFFFFFFFF')
    init = header_read(src)
    while init == {}:  # stray blank lines before the init header (#38)
        init = header_read(src)
    if init is None:
        return
    missing = [k.decode() for k in (b'numChannels', b'sampleRate', b'maxBlockSize') if k not in init]
    if missing:
        raise ValueError('init header lacks ' + ', '.join(missing))
    channels = int(init[b'numChannels'])
    sample_rate = float(init[b'sampleRate'])
    max_block = int(init[b'maxBlockSize'])
    if channels not in (1, 2) or not 8000 <= sample_rate <= MAX_RATE:
        raise ValueError('unsupported channel count or sample rate')
    if not 1 <= max_block <= MAX_BLOCK:
        raise ValueError('unsupported block size')
    # #197 round 3: one timing line per render (where the time goes: the deck, the model, separation, encode, send)
    clock = dict.fromkeys(('wait', 'model', 'separate', 'encode', 'send'), 0.0)
    started, received = time.monotonic(), 0

    def timed(part, fn, *args):
        t = time.monotonic()
        try:
            return fn(*args)
        finally:
            clock[part] += time.monotonic() - t

    if backend == 'htdemucs':
        separator = timed('model', DemucsSeparator, channels, sample_rate)
        device = getattr(load_demucs, 'device', '?')
        # #507: the model goes into the timing line, so a receipt and a log say which quality made the Stems.
        label = '%s, model %s' % (device, getattr(load_demucs, 'model', 'htdemucs'))
    else:
        separator, device = Separator(channels, sample_rate), 'hpss'
        label = device
    queued = np.empty((4, channels, 0), np.float32)

    def enqueue(ready):
        nonlocal queued
        # Demucs often emits nothing while we send replies from the last
        # window. Never copy all of its remaining stems to append zero frames.
        if not queued.shape[-1]:
            queued = ready
        elif ready.shape[-1]:
            queued = np.concatenate((queued, ready), axis=2)

    aac_mode = _aac_mode()
    encoder = engine_encoder(sample_rate, channels)
    header_write(dst, preparing='ready')
    header_write(dst, preparing='ready', numReturnChannels=channels*4)
    lock = threading.Lock()  # the stems replies and the encoder's records share dst

    flushing = [True]  # the encoder thread flushes its own records; inline, reply() flushes once per reply
    encoder_last_end = [-1024]

    def record(message):
        # #197: one Engine-encoder message for the deck (engine_aac.py); enginex-stemsd passes it on beside the stems
        with lock:
            if len(message) >= 24 and message[0] == ord('P'):
                pts, dur = struct.unpack_from('<qq', message, 8)
                encoder_last_end[0] = pts + dur
            header_write(dst, flush=False, aac=len(message))
            write_all(dst, message)
            if flushing[0]:
                dst.flush()

    if encoder:
        record(encoder.session())  # before the first stems: the deck knows at once that packets will come

    def encoded_packets(chunk):
        nonlocal encoder
        try:
            yield from (encoder.finish() if chunk is None else encoder.encode(chunk))
        except Exception as e:  # the deck then encodes the rest itself
            print('AAC packets for the deck stopped: %s' % e, file=sys.stderr)
            encoder = None
            yield struct.pack('<cBHIQ', b'E', 0, 0, 0, 0)

    def encode(chunk):
        """Engine's encode of one reply's stems (chunk None: the tail and the end message)."""
        if encoder is None:
            return
        t = time.monotonic()
        # A codec error can fall back to PCM. A failed transport cannot.
        for message in encoded_packets(chunk):
            record(message)
        clock['encode'] += time.monotonic() - t

    def write_reply_bytes(chunk, omit_pcm):
        t = time.monotonic()
        with lock:
            if omit_pcm:
                header_write(dst, flush=False, returnFrames=chunk.shape[-1], pcm=0)
            else:
                header_write(dst, flush=False, returnFrames=chunk.shape[-1])
                write_all(dst, chunk.astype('<f4', copy=False).tobytes(order='C'))
            if flushing[0]:
                dst.flush()
        clock['send'] += time.monotonic() - t

    # On GPUs (cuda/mps/mlx), GPU inference and C PyAV encoding overlap across threads;
    # on CPU-only hosts inline stays the default unless STEMS_ENCODE_THREAD is set explicitly.
    jobs = queue.Queue(maxsize=256)

    encoder_error = None
    failed = threading.Event()

    def encoding():
        nonlocal encoder_error
        try:
            while True:
                item = jobs.get()
                try:
                    if item is None:
                        encode(None)
                        return
                    mode, chunk = item
                    if mode == 'barrier':
                        chunk.set()
                    elif mode == 'zero':
                        write_reply_bytes(chunk, False)
                    else:
                        encode(chunk)
                        if mode == 'nopcm':
                            write_reply_bytes(chunk, encoder is not None)
                finally:
                    jobs.task_done()
        except BaseException as exc:
            encoder_error = exc
            failed.set()

    def check_encoder():
        if failed.is_set():
            raise encoder_error

    def submit(item):
        while True:
            check_encoder()
            try:
                jobs.put(item, timeout=0.1)
                return
            except queue.Full:
                pass

    def wait_for_packets():
        # A FIFO marker waits only for work submitted so far. Unlike Queue.join,
        # it also lets us observe the encoder dying with unprocessed jobs.
        done = threading.Event()
        submit(('barrier', done))
        while not done.wait(0.1):
            check_encoder()

    env_thread = os.environ.get('STEMS_ENCODE_THREAD')
    if env_thread is not None and env_thread.strip():
        threaded = encoder is not None and env_thread.strip() == '1'
    else:
        threaded = encoder is not None and backend == 'htdemucs' and device not in ('cpu', 'hpss')
    encoder_thread = threading.Thread(target=encoding, daemon=True) if threaded else None
    if encoder_thread:
        encoder_thread.start()
    flushing[0] = threaded

    win_tracker = _ActiveWindowTracker(sample_rate, channels) if (aac_mode == 2 and encoder is not None) else None
    sent_frames = 0
    pcm_omitted = False
    pcm_omitted_at = None
    win_flushed = False

    def reply(frames):
        nonlocal queued, sent_frames, pcm_omitted, pcm_omitted_at, win_flushed
        check_encoder()
        chunk = queued[:, :, :frames]
        queued = queued[:, :, frames:]
        n = chunk.shape[-1]
        if n == 0:
            if pcm_omitted and encoder_thread and encoder_thread.is_alive():
                submit(('zero', chunk))
                return
            write_reply_bytes(chunk, False)
            if not encoder_thread:
                t = time.monotonic()
                dst.flush()
                clock['send'] += time.monotonic() - t
            return
        if win_tracker is not None and not pcm_omitted and win_tracker.win_end is not None:
            if encoder_thread and not win_flushed and sent_frames >= win_tracker.win_end:
                wait_for_packets()  # flush check-window AAC packets 1s before pcm_stop so the deck verifies early
                win_flushed = True
            if win_tracker.pcm_stop is not None and sent_frames >= win_tracker.pcm_stop:
                if encoder_thread:
                    wait_for_packets()  # ensure packets through win_end are flushed before switching to pcm=0
                with lock:
                    last_end = encoder_last_end[0]
                if encoder is not None and win_tracker.can_omit_pcm(sent_frames, last_end):
                    pcm_omitted = True
                    pcm_omitted_at = sent_frames / sample_rate
        if pcm_omitted:
            if encoder_thread:
                submit(('nopcm', chunk))
            else:
                encode(chunk)
                write_reply_bytes(chunk, encoder is not None)
                t = time.monotonic()
                dst.flush()
                clock['send'] += time.monotonic() - t
            sent_frames += n
            return
        if win_tracker is not None and not pcm_omitted:
            win_tracker.feed(chunk)
        write_reply_bytes(chunk, False)
        if encoder:
            if encoder_thread:
                submit(('pcm', chunk))
            else:
                encode(chunk)
        if not encoder_thread:
            # #197 round 4: as in round 2, the stems and their packets leave together, in one flush per reply (round
            # 3 flushed the stems first and then every packet on its own)
            t = time.monotonic()
            dst.flush()
            clock['send'] += time.monotonic() - t
        sent_frames += n

    fields = timed('wait', header_read, src)
    while fields is not None:
        # Blocks already waiting (a pipelining client sends ahead) are separated
        # together; each still gets its own reply. A client that waits for every
        # reply leaves nothing waiting, so it is served block by block.
        blocks, pcm = 0, []
        while True:
            action = fields.get(b'action')
            if action == b'done':
                break
            if action != b'block':
                raise ValueError('unsupported action')
            count = int(fields[b'numSamples'])
            if not 0 <= count <= max_block:
                raise ValueError('invalid PCM frame count')
            if count:
                raw = timed('wait', read_exact, src, count*channels*4)
                pcm.append(np.frombuffer(raw, dtype='<f4').reshape(channels, count))
                received += count
            blocks += 1
            if blocks >= BATCH or not src.waiting():
                fields = {}
                break
            fields = timed('wait', header_read, src)
            if fields is None:
                break
        if pcm:
            enqueue(timed('separate', separator.feed, pcm[0] if len(pcm) == 1 else np.concatenate(pcm, axis=1)))
        for _ in range(blocks):
            reply(max_block)
        if fields is not None and fields.get(b'action') == b'done':
            enqueue(timed('separate', separator.drain))
            while queued.shape[-1]:
                reply(max_block)
            if encoder_thread:
                submit(None)  # the tail and the end message, after every packet
                encoder_thread.join()
                check_encoder()
            else:
                encode(None)
            reply(0)
            pcm_note = ', aac2 pcm=off after %.1fs' % pcm_omitted_at if pcm_omitted_at is not None else ''
            print('render: %.1f s of audio in %.1f s: waiting for the deck %.1f s, model %.1f s, separate %.1f s, '
                  'encode %.1f s%s, send %.1f s (%s%s)%s'
                  % (received / sample_rate, time.monotonic() - started, clock['wait'], clock['model'],
                     clock['separate'], clock['encode'], ' (beside the separation)' if encoder_thread else '',
                     clock['send'], label, pcm_note, peak_memory()), file=sys.stderr)
            return
        if fields is not None:
            fields = timed('wait', header_read, src)


# Live seek/slide processing (#197). Unlike a whole-track stream, each request
# owns its context: never retain PCM, overlap or a crossfade across generations.
_SEGMENT_REQUEST = struct.Struct('<4sHHQqqIHHIIII')
_SEGMENT_REPLY = struct.Struct('<4sHHQqIIHBBI')
_SEGMENT_LIMIT = 32 << 20


def _load_engine_segment(explicit, hv, pv):
    """Resolve once. A native 'done' ends the session, so start a short one
    per segment. EXLS has no deck handshake: as in render.py use standalone
    mode only. A processor requiring a deck, or a short render, is an error.
    """
    import subprocess
    native_bin = find_engine_stems_bin(explicit)
    if not native_bin:
        raise ValueError('no compatible official stems-processor found')
    off = _official_mod()
    hv = off.clean_version(hv or os.environ.get('ENGINEX_STEMS_HV'), '1.0.0')
    pv = off.clean_version(pv or os.environ.get('ENGINEX_STEMS_PV'), '1.6.0')
    cmd = off.launch_command(native_bin, ['-s', '-hv', hv, '-pv', pv])
    env = _native_env(native_bin)
    block = 1024

    def separate(x, rate):
        channels, frames = x.shape
        stems = np.empty((4, channels, frames), np.float32)
        errors = []

        def send():
            # Drain replies concurrently: a segment exceeds the OS pipe size.
            try:
                with proc.stdin as stream:
                    header_write(stream, version=pv, time=int(time.time()),
                                 numChannels=channels, sampleRate=rate, maxBlockSize=block,
                                 highQuality=1, residual=0, numThreads=_engine_threads() or 1,
                                 session='FFFFFFFFFFFFFFFF')
                    for i in range(0, frames, block):
                        chunk = x[:, i:i+block]
                        header_write(stream, action='block', numSamples=chunk.shape[1])
                        stream.write(chunk.astype('<f4', copy=False).tobytes())
                    header_write(stream, action='done')
            except Exception as exc:
                errors.append(exc)

        with subprocess.Popen(cmd, stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                              stderr=subprocess.DEVNULL, env=env) as proc:
            writer = threading.Thread(target=send, daemon=True)
            watchdog = threading.Timer(30, proc.kill)
            try:
                watchdog.start()
                writer.start()
                ready = False
                received = 0
                while True:
                    fields = header_read(proc.stdout)
                    if fields is None:
                        break
                    if (b'error' in fields or fields.get(b'preparing') == b'failed'
                            or fields.get(b'done') in (b'0', b'false', b'failed')):
                        raise ValueError('native segment rejected')
                    if b'numReturnChannels' in fields:
                        if int(fields[b'numReturnChannels']) != channels * 4:
                            raise ValueError('bad native segment channel count')
                        ready = True
                    if b'returnFrames' not in fields:
                        continue
                    n = int(fields[b'returnFrames'])
                    if (not ready or not 0 <= n <= block or received + n > frames
                            or (n and fields.get(b'pcm') == b'0')):
                        raise ValueError('invalid native segment PCM')
                    data = read_exact(proc.stdout, n * channels * 4 * 4)
                    stems[:, :, received:received+n] = np.frombuffer(data, '<f4').reshape(4, channels, n)
                    received += n
                rc = proc.wait()
                writer.join()
                if errors or rc or received != frames:
                    raise ValueError('native segment failed: exit %d, %d/%d frames' %
                                     (rc, received, frames))
                return stems
            finally:
                watchdog.cancel()
                if proc.poll() is None:
                    proc.kill()
                if writer.is_alive():
                    writer.join()

    return separate


def _segment_pcm(separate, pcm, rate, channels, left, core, packed):
    x = np.frombuffer(pcm, '<i2').reshape(-1, channels).T.astype(np.float32, order='C')
    x *= 1.0 / 32768.0
    # Use the loaded callable directly, not the whole-track chunker. Both
    # implementations already check _demucs_needs_split after resampling.
    y = np.asarray(separate(x, rate))
    if y.ndim != 3 or y.shape[0] not in (packed, 4) or y.shape[1:] != x.shape:
        raise ValueError('wrong segment dimensions')
    planes = y[:packed, :, left:left+core]
    # Quantize only the core, in channel-major order. One scratch slab for
    # all parts; interleave on the final little-endian wire buffer write.
    result = np.empty((packed, core, channels), '<i2')
    slab = min(core, 32768)
    scratch = np.empty((channels, slab), np.result_type(planes, np.float32))
    for plane, dst in zip(planes, result):
        for pos in range(0, core, slab):
            source = plane[:, pos:pos+slab]
            if not np.isfinite(source).all():
                raise ValueError('non-finite segment')
            chunk = scratch[:, :source.shape[1]]
            np.clip(source, -1, 1, out=chunk)
            chunk *= 32767.0
            np.rint(chunk, out=dst[pos:pos+slab].T, casting='unsafe')
    return memoryview(result).cast('B')


def serve_segments(src, dst, separate, packed_stems=3):
    """One EXLR per complete EXLS header. Only a fully consumed request
    permits recovery; never guess where the next header starts in PCM.
    """
    while True:
        first = src.read(1)
        if not first:
            return
        try:
            raw = first + read_exact(src, _SEGMENT_REQUEST.size - 1)
        except ValueError as exc:
            raise ValueError('truncated EXLS header') from exc
        (magic, version, flags, generation, start, total, rate, channels,
         reserved, left, right, core, reserved2) = _SEGMENT_REQUEST.unpack(raw)

        def reply(status, data=b''):
            head = _SEGMENT_REPLY.pack(b'EXLR', 1, status, generation, start, core,
                                       rate, channels, packed_stems, 0, len(data))
            for buf in (head, data):
                view = memoryview(buf)
                while view:  # unbuffered "python -u" pipes can write short
                    n = dst.write(view)
                    if not n or n < 0:
                        raise BrokenPipeError('short segment write')
                    view = view[n:]
            dst.flush()

        frames = left + core + right
        size = frames * channels * 2
        try:
            if (magic != b'EXLS' or version != 1 or flags or reserved or reserved2
                    or channels not in (1, 2) or not 8000 <= rate <= MAX_RATE
                    or not core or start < left or start + core + right > total
                    or frames > 60 * rate or size > _SEGMENT_LIMIT
                    or core * channels * packed_stems * 2 > _SEGMENT_LIMIT):
                raise ValueError('invalid or oversized EXLS segment')
            pcm = read_exact(src, size)
        except ValueError:
            reply(1)
            raise
        try:
            data = _segment_pcm(separate, pcm, rate, channels, left, core, packed_stems)
        except Exception as exc:
            print('stems segment:', str(exc), file=sys.stderr)
            reply(2)
        else:
            reply(0, data)
            del data
        del pcm  # Keep the model warm, not the last request or its samples.


def _segment_main(args):
    from contextlib import redirect_stdout
    dst = sys.stdout.buffer
    try:
        # Keep diagnostics from model imports/loading off the binary pipe.
        with redirect_stdout(sys.stderr):
            if args.backend in ('engine', 'official'):
                separate = _load_engine_segment(args.engine_stems_bin, args.hv, args.pv)
                packed = 4
            else:
                if args.backend == 'hpss' or resolve_backend(args.backend) != 'htdemucs':
                    raise ValueError('segment server requires external neural or official compute, not hpss')
                # #507: live seeks stay real time: always the standard model, whatever a render was asked for.
                os.environ['STEMS_DEMUCS_MODEL'] = 'htdemucs'
                separate = load_demucs()  # Includes MLX selection and PyTorch fallback.
                if isinstance(separate, _DemucsOutput):
                    separate = separate.three
                packed = 3
            serve_segments(sys.stdin.buffer, dst, separate, packed)
    except KeyboardInterrupt:
        return 130
    except Exception as exc:
        print('stems segment server:', str(exc), file=sys.stderr)
        return 1
    return 0


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('-s', action='store_true')
    parser.add_argument('-hv')
    parser.add_argument('-pv')
    parser.add_argument('--segment-server', action='store_true',
                        help='serve EXLS v1 segments on stdio (neural or official only)')
    parser.add_argument('--backend', default=os.environ.get('ENGINEX_STEMS_BACKEND', 'hpss'),
                        choices=('auto', 'hpss', 'demucs', 'htdemucs', 'engine', 'official'))
    parser.add_argument('--engine-stems-bin', '--official-bin', dest='engine_stems_bin',
                        help='path to a user-installed official stems-processor')
    parser.add_argument('--print-engine-bin', action='store_true', help='print the detected official stems-processor path')
    parser.add_argument('--extract-official', metavar='PATH_OR_URL',
                        help='extract official stems-processor from a user-supplied package/installer/image/URL into --official-dest and print the path')
    parser.add_argument('--official-dest', metavar='DIR',
                        help='destination directory for --extract-official (default ~/.enginex-stems/official)')
    parser.add_argument('--official-sha256', metavar='HEX',
                        help='optional expected SHA-256 hex digest for --extract-official')
    parser.add_argument('--engine', choices=('auto', 'torch', 'mlx'),
                        help='HTDemucs implementation; overrides STEMS_DEMUCS_ENGINE')
    parser.add_argument('--print-engine', action='store_true', help='print the available HTDemucs engine and exit')
    parser.add_argument('--print-backend', action='store_true', help='print hpss or htdemucs and exit')
    parser.add_argument('--print-qualities', action='store_true',
                        help='print the Stems qualities this computer can render now (standard[,high]) and exit; never downloads')
    parser.add_argument('--torch-index', metavar='CAPS',
                        help="print the PyTorch CUDA wheel indexes for nvidia-smi's compute_cap output and exit")
    parser.add_argument('--cuda-check', action='store_true',
                        help="print 'ok' or, in one line, why PyTorch cannot use CUDA; exit 0")
    args = parser.parse_args()
    if args.engine is not None:
        os.environ['STEMS_DEMUCS_ENGINE'] = args.engine
    if args.segment_server:
        return _segment_main(args)
    if args.torch_index is not None:
        print(' '.join(torch_cuda_indexes(args.torch_index)))
        return 0
    if args.cuda_check:
        try:
            print(cuda_check())
        except Exception as exc:
            print('the CUDA check failed: %s' % (str(exc).splitlines() or [''])[0])
        return 0
    try:
        if args.extract_official:
            installed = _official_mod().extract_official_processor(
                args.extract_official, dest_dir=args.official_dest,
                expected_sha256=args.official_sha256)
            print(installed)
            return 0
        if args.print_engine_bin:
            path = find_engine_stems_bin(args.engine_stems_bin)
            if not path:
                raise ValueError('official Engine stems-processor was not found; install Engine DJ Desktop Stems or pass --engine-stems-bin')
            print(path)
            return 0
        if args.print_engine:
            engine = available_engine()
            if engine is None:
                raise ValueError('no HTDemucs engine is available')
            print(engine)
            return 0
        if args.engine_stems_bin:
            os.environ['ENGINEX_ENGINE_STEMS_BIN'] = args.engine_stems_bin
        if args.backend == 'official':
            args.backend = 'engine'
        backend = resolve_backend(args.backend)
        if args.print_backend:
            print(backend)
            return 0
        if args.print_qualities:
            print(','.join(available_qualities() if backend == 'htdemucs' else ['standard']))
            return 0
        serve(ReadAhead(sys.stdin.buffer), sys.stdout.buffer, backend)
    except (ValueError, KeyError, BrokenPipeError, OSError) as exc:
        print('stems worker:', str(exc), file=sys.stderr)
        return 1
    return 0


if __name__ == '__main__':
    sys.exit(main())
