#!/usr/bin/env python3
"""Sandbox only (clip-recorder.sh), never shipped: a stand-in for a streaming service, with invented music, for the film of the streaming page.

It speaks the part of SoundCloud's web interface that stream-sync reads (profile, playlists, search, a track and its MP3), so that everything
from Engine to the service's answers is the real path. No account, no real artist and no real song is involved.

  clip_service.py <port> <folder with songs/*.json, tracks/*.mp3, covers/*.jpg> <log> [<certificate> <key>]
With a certificate the covers are served on 127.0.0.1:443 too: stream-sync takes covers from https addresses only.
"""
import glob
import http.server
import json
import os
import re
import ssl
import sys
import threading
import urllib.parse

port, root, log_path = int(sys.argv[1]), sys.argv[2], sys.argv[3]
BASE = "http://127.0.0.1:%d/sc" % port
USER = {"id": 5405001, "username": "Harbour Nights", "kind": "user", "avatar_url": None, "permalink": "harbour-nights"}
FIRST = 540500100
songs = {}
for path in sorted(glob.glob(root + "/songs/*.json")):
    with open(path) as f:
        m = json.load(f)
    number = FIRST + int(m["file"][:2])
    m["mp3"] = "%s/tracks/%s - %s.mp3" % (root, m["artist"], m["title"])
    songs[number] = m
SETS = [("Friday Warm-Up", [2, 13, 8, 1, 6, 16, 14]), ("Peak Time", [3, 15, 1, 12, 10, 9, 5]), ("Harbour Nights: Residents", [1, 3, 5, 15, 2, 9]),
        ("Sunrise Terrace", [8, 1, 14, 9, 13, 11]), ("Basement Electro", [12, 10, 3, 15]), ("Slow Sundays", [7, 14, 11, 6])]
LIKES = [1, 6, 4, 9, 16, 8]


def song(number):
    m = songs[number]
    return {"id": number, "kind": "track", "title": m["title"], "duration": int(m["seconds"] * 1000), "full_duration": int(m["seconds"] * 1000), "bpm": m["bpm"],
            "key_signature": m["key"], "access": "playable", "policy": "ALLOW", "downloadable": False, "genre": m["genre"], "track_authorization": "sandbox",
            "artwork_url": "https://i1.sndcdn.com/artworks-%s-large.jpg" % m["file"], "user": {"id": number, "username": m["artist"], "avatar_url": None},
            "media": {"transcodings": [{"url": "%s/media/%d/stream" % (BASE, number), "preset": "mp3_0_1", "snipped": False, "quality": "sq",
                                        "format": {"protocol": "progressive", "mime_type": "audio/mpeg"}}]}}


def members(k):
    return [FIRST + i for i in SETS[k][1] if FIRST + i in songs]


def playlist(k, full=False):
    v = {"id": 77001 + k, "kind": "playlist", "title": SETS[k][0], "track_count": len(members(k)), "user": USER}
    if full:
        v["tracks"] = [song(n) for n in members(k)]
    return v


def answer(path, q):
    """The JSON for a path below /sc, or None."""
    if path == "/me" or path == "/users/%d" % USER["id"] or path == "/resolve":
        return USER
    if re.fullmatch(r"/(me|users/\d+)/playlists", path):
        return {"collection": [playlist(k) for k in range(len(SETS))], "next_href": None}
    if re.fullmatch(r"/(me|users/\d+)/track_likes", path):
        return {"collection": [{"track": song(FIRST + i)} for i in LIKES if FIRST + i in songs], "next_href": None}
    m = re.fullmatch(r"/playlists/(\d+)", path)
    if m and 0 <= int(m[1]) - 77001 < len(SETS):
        return playlist(int(m[1]) - 77001, True)
    if path == "/tracks":
        return [song(int(n)) for n in q.get("ids", [""])[0].split(",") if n.isdigit() and int(n) in songs]
    m = re.fullmatch(r"/tracks/(\d+)", path)
    if m and int(m[1]) in songs:
        return song(int(m[1]))
    m = re.fullmatch(r"/media/(\d+)/stream", path)
    if m and int(m[1]) in songs:
        return {"url": "http://127.0.0.1:%d/file/%s.mp3" % (port, m[1])}
    words = q.get("q", [""])[0].lower().split()
    if path == "/search/tracks":
        hits = [n for n, s in songs.items() if words and all(w in ("%(title)s %(artist)s %(album)s %(genre)s" % s).lower() for w in words)]
        return {"collection": [song(n) for n in hits], "next_href": None}
    if path == "/search/playlists":
        return {"collection": [playlist(k) for k, (name, _) in enumerate(SETS) if words and all(w in name.lower() for w in words)], "next_href": None}
    if re.fullmatch(r"/.*(playlist_likes|albums|/search/.*)", path):
        return {"collection": [], "next_href": None}
    return None


class Handler(http.server.BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *_):
        pass

    def send(self, data, kind, status=200):
        start, end = 0, len(data) - 1
        m = re.match(r"bytes=(\d+)-(\d*)$", self.headers.get("Range", ""))
        if m and status == 200:
            start, end, status = int(m[1]), min(int(m[2] or end), end), 206
        with open(log_path, "a") as f:
            f.write("%d %s %s%s\n" % (status, self.command, self.headers.get("Host", ""), self.path))
        self.send_response(status)
        self.send_header("Content-Type", kind)
        self.send_header("Accept-Ranges", "bytes")
        if status == 206:
            self.send_header("Content-Range", "bytes %d-%d/%d" % (start, end, len(data)))
        self.send_header("Content-Length", str(end - start + 1))
        self.end_headers()
        if self.command != "HEAD":
            self.wfile.write(data[start:end + 1])

    def do_HEAD(self):
        self.do_GET()

    def do_GET(self):
        url = urllib.parse.urlsplit(self.path)
        path, q = url.path, urllib.parse.parse_qs(url.query)
        if self.headers.get("Host", "").startswith("ipv4.connman."):  # Engine's own "is the unit online?" (fake-connman.py)
            self.send_response(200)
            self.send_header("X-ConnMan-Status", "online")
            self.send_header("Content-Length", "0")
            self.end_headers()
            return
        m = re.fullmatch(r"/artworks-([\w-]+)-t?(\w+)\.jpg", path)
        if m:
            small = "%s/covers-small/%s.jpg" % (root, m[1])
            name = small if m[2] != "500x500" and os.path.exists(small) else "%s/covers/%s.jpg" % (root, m[1])
            return self.send(open(name, "rb").read(), "image/jpeg") if os.path.exists(name) else self.send(b"", "text/plain", 404)
        m = re.fullmatch(r"/file/(\d+)\.mp3", path)
        if m:
            return self.send(open(songs[int(m[1])]["mp3"], "rb").read(), "audio/mpeg")
        if path in ("/sc", "/sc/"):
            return self.send(b'<html><script crossorigin src="%s/app.js"></script></html>' % BASE.encode(), "text/html")
        if path == "/sc/app.js":
            return self.send(b'var a={client_id:"%s"};' % (b"sandbox0" * 4), "text/javascript")
        value = answer(path[3:], q) if path.startswith("/sc/") else None
        if value is None:
            return self.send(b'{"errors":[]}', "application/json", 404)
        self.send(json.dumps(value).encode(), "application/json")


class Server(http.server.ThreadingHTTPServer):
    daemon_threads = True


if __name__ == "__main__":
    if len(sys.argv) > 5:
        tls = Server(("127.0.0.1", 443), Handler)
        ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        ctx.load_cert_chain(sys.argv[4], sys.argv[5])
        tls.socket = ctx.wrap_socket(tls.socket, server_side=True)
        threading.Thread(target=tls.serve_forever, daemon=True).start()
        threading.Thread(target=Server(("127.0.0.1", 80), Handler).serve_forever, daemon=True).start()
    Server(("127.0.0.1", port), Handler).serve_forever()
