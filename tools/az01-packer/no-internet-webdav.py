#!/usr/bin/env python3
"""Sandbox only (no-internet-world.sh), never shipped: a small WebDAV server of the DJ's own network, one song under two names, and in every kind
of file. no-internet-webdav.py <address> <port> <song file> <log>: one line per request: time, method, path, status."""
import http.server
import os
import subprocess
import sys
import time
import urllib.parse

address, port, song, log = sys.argv[1], int(sys.argv[2]), open(sys.argv[3], "rb").read(), open(sys.argv[4], "a", buffering=1)
KINDS = {"Alac Song.m4a": ["-c:a", "alac"], "Vorbis Song.ogg": ["-c:a", "libvorbis"], "Aiff Song.aiff": ["-c:a", "pcm_s16be"], "Aac Song.m4a": ["-c:a", "aac"],
         "Wav Song.wav": ["-c:a", "pcm_s16le"], "Deep Wav.wav": ["-c:a", "pcm_s24le"], "Mp3 Song.mp3": ["-c:a", "libmp3lame"]}
made = {}
for name, how in KINDS.items():
    path = "%s.%s" % (sys.argv[4], name.replace(" ", "-"))
    subprocess.run(["ffmpeg", "-loglevel", "error", "-y", "-i", sys.argv[3], "-map_metadata", "-1", *how, path], check=True)
    made["Kinds/" + name] = open(path, "rb").read()
    os.unlink(path)
TREE = {"": ["House/", "Kinds/", "Loose Intro.flac"], "House": ["Home Song.flac"], "Kinds": sorted(KINDS)}


class Handler(http.server.BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *_):
        pass

    def where(self):
        return urllib.parse.unquote(self.path)[len("/dav"):].strip("/")

    def start(self, status, kind, size, extra=()):
        log.write("%.2f %s %s %d\n" % (time.time(), self.command, self.where(), status))
        self.send_response(status)
        for name, value in [("Content-Type", kind), ("Content-Length", str(size)), *extra]:
            self.send_header(name, value)
        self.end_headers()

    def do_PROPFIND(self):
        self.rfile.read(int(self.headers.get("Content-Length") or 0))
        p = self.where()
        if p not in TREE:
            return self.start(404, "text/plain", 0)
        rows = []
        for name in ["", *TREE[p]]:
            folder = name == "" or name.endswith("/")
            href = urllib.parse.quote(("/dav/" + p + "/" + name).replace("//", "/"))
            rows.append("<D:response><D:href>%s</D:href><D:propstat><D:prop><D:resourcetype>%s</D:resourcetype>%s</D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>"
                        % (href, "<D:collection/>" if folder else "", "" if folder else "<D:getcontentlength>%d</D:getcontentlength>" % len(made.get(p + "/" + name, song))))
        body = ('<?xml version="1.0"?><D:multistatus xmlns:D="DAV:">' + "".join(rows) + "</D:multistatus>").encode()
        self.start(207, "application/xml", len(body))
        self.wfile.write(body)

    def do_GET(self):
        data = made.get(self.where(), song)
        a, b, asked = 0, len(data) - 1, self.headers.get("Range")
        if asked:
            x, y = asked.split("=")[1].split("-")
            a, b = int(x or 0), min(int(y or b), b)
        self.start(206 if asked else 200, "application/octet-stream", b - a + 1, [("Content-Range", "bytes %d-%d/%d" % (a, b, len(data)))] if asked else [])
        if self.command == "GET":
            self.wfile.write(data[a:b + 1])

    do_HEAD = do_GET


http.server.ThreadingHTTPServer((address, port), Handler).serve_forever()
