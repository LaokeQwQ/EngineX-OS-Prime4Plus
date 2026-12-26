#!/usr/bin/env python3
"""Sandbox only (wheel-cover-world.sh), never shipped: a cover server that answers as NetEase's does.  wheel-cover-server.py <cert> <key> <log>
/<n>.jpg?param=500y500 or 120y120: n odd a JPEG, n even a PNG, and all are called image/jpg; ?imageView&thumbnail=500y500&type=jpg: a JPEG."""
import io
import re
import ssl
import sys
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

import numpy as np
from PIL import Image


def picture(n, size):
    rng = np.random.default_rng(n)
    noise = 60 if n % 4 == 0 else 12  # every second PNG is larger than 512 KB, as two of the fifteen were
    a = np.full((size, size, 3), rng.integers(60, 190, 3)) + rng.integers(-noise, noise + 1, (size, size, 3))
    return Image.fromarray(a.clip(0, 255).astype(np.uint8))


class Covers(BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def do_GET(self):
        n, size = int(re.match(r"/(\d+)", self.path)[1]), int(re.search(r"=(\d+)y", self.path)[1])
        kind = "JPEG" if "type=jpg" in self.path or n % 2 else "PNG"
        out = io.BytesIO()
        picture(n, size).save(out, kind)
        self.send_response(200)
        self.send_header("Content-Type", "image/jpg")
        self.send_header("Content-Length", str(len(out.getvalue())))
        self.end_headers()
        self.wfile.write(out.getvalue())
        with open(sys.argv[3], "a") as f:
            print(self.path, kind, len(out.getvalue()), file=f)


server = ThreadingHTTPServer(("127.0.0.1", 443), Covers)
tls = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
tls.load_cert_chain(sys.argv[1], sys.argv[2])
server.socket = tls.wrap_socket(server.socket, server_side=True)
server.serve_forever()
