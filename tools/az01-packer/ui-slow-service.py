#!/usr/bin/env python3
"""Sandbox only, never shipped: stands before stream-sync and lets what can wait on a deck wait (ui-monkey.sh, UIMONKEY_PAGES=wait).

Usage: ui-slow-service.py <port> <port of stream-sync> <log>
GET /slow/<seconds> says how long the requests of SLOW wait from now on (they then get 503), 0 passes them on. The log has a line for every
request: when it came, when it was answered, the address it was sent to and its path.
"""
import http.client
import http.server
import re
import sys
import threading
import time

SLOW = re.compile(r"/v1/enginex/(stems/(source|official)|update|rekordbox/priority|library/analyze|preview/read|line-keep)\b")
port, behind, log = int(sys.argv[1]), int(sys.argv[2]), open(sys.argv[3], "a", buffering=1)
wait = 0.0
lock = threading.Lock()


class Handler(http.server.BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def answer(self):
        global wait
        came = time.time()
        body = self.rfile.read(int(self.headers.get("Content-Length") or 0))
        if self.path.startswith("/slow/"):
            wait, status, head, data = float(self.path[6:]), 200, [], b"{}"
        elif wait and SLOW.match(self.path):
            time.sleep(wait)
            status, head, data = 503, [], b"{}"
        else:
            up = http.client.HTTPConnection("127.0.0.1", behind, timeout=90)
            try:
                up.request(self.command, self.path, body or None, {k: v for k, v in self.headers.items() if k.lower() not in ("connection", "content-length")})
                r = up.getresponse()
                status, data = r.status, r.read()
                head = [(k, v) for k, v in r.getheaders() if k.lower() not in ("connection", "content-length", "transfer-encoding", "date", "server")]
            except OSError:
                status, head, data = 502, [], b"{}"
            up.close()
        try:
            self.send_response(status)
            for k, v in head:
                self.send_header(k, v)
            if status != 204:
                self.send_header("Content-Length", str(len(data)))
            self.end_headers()
            if status != 204:
                self.wfile.write(data)
        except OSError:
            status = 0  # the asker has gone
        with lock:
            log.write(f"{came:.3f}\t{time.time() - came:.3f}\t{self.connection.getsockname()[0]}\t{status}\t{self.command}\t{self.path[:80]}\n")

    do_GET = do_POST = do_DELETE = answer

    def log_message(self, *a):
        pass


class Server(http.server.ThreadingHTTPServer):
    daemon_threads = True
    request_queue_size = 64


Server(("", port), Handler).serve_forever()
