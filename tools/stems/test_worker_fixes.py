import io
import os
import threading
import unittest
from unittest import mock

import numpy as np
import worker


class _FailingStream:
    def __init__(self, first_chunk):
        self._first = first_chunk
        self._calls = 0

    def read(self, n):
        self._calls += 1
        if self._calls == 1:
            return self._first
        raise OSError('simulated stdin failure')


class WorkerFixesTests(unittest.TestCase):
    def test_readahead_propagates_pump_error(self):
        ra = worker.ReadAhead(_FailingStream(b'hello\n'), limit=4096)
        self.assertEqual(ra.readline(64), b'hello\n')
        with self.assertRaises(OSError):
            ra.read(16)

    def test_partial_writes_preserve_inline_packet_flush(self):
        class Partial(io.BytesIO):
            def write(self, data):
                return super().write(data[:3])

        out = Partial()
        with mock.patch.object(out, 'flush') as flush:
            worker.header_write(out, flush=False, aac=8)
            worker.write_all(out, b'12345678')
            flush.assert_not_called()
            worker.header_write(out, returnFrames=0)
            flush.assert_called_once_with()
        self.assertEqual(out.getvalue(), b'aac=8\n\n12345678returnFrames=0\n\n')

    def test_threaded_encoder_broken_pipe_does_not_deadlock(self):
        class _FakeEncoder:
            def session(self):
                return b'S' + b'\x00' * 39

            def encode(self, chunk):
                return [b'P' + b'\x00' * 23]

            def finish(self):
                return [b'E' + b'\x00' * 15]

        class _BrokenDst:
            def __init__(self):
                self._writes = 0

            def write(self, data):
                self._writes += 1
                if self._writes > 10:
                    raise BrokenPipeError('simulated broken pipe')
                return len(data)

            def flush(self):
                pass

        req = bytearray(b'numChannels=2\nsampleRate=44100\nmaxBlockSize=1024\n\n')
        block = np.zeros((2, 1024), dtype='<f4').tobytes()
        for _ in range(8):
            req += b'action=block\nnumSamples=1024\n\n' + block
        req += b'action=done\n\n'

        err_box = []

        def run():
            try:
                with mock.patch.dict(os.environ, {'ENGINEX_STEMS_AAC': '1', 'STEMS_ENCODE_THREAD': '1'}), \
                        mock.patch.object(worker, 'engine_encoder', lambda rate, ch: _FakeEncoder()):
                    worker.serve(worker.Input(io.BytesIO(bytes(req))), _BrokenDst(), 'hpss')
            except Exception as exc:
                err_box.append(exc)

        t = threading.Thread(target=run, daemon=True)
        t.start()
        t.join(timeout=5.0)
        self.assertFalse(t.is_alive(), 'threaded encoder deadlocked on BrokenPipeError')
        self.assertTrue(err_box and isinstance(err_box[0], BrokenPipeError), f'got {err_box}')


if __name__ == '__main__':
    unittest.main()
