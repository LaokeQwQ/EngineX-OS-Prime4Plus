#!/usr/bin/env python3
"""Sandbox only (tidal-stems-sandbox.sh), never shipped: a stand-in for TIDAL and the post box of the probe in the Engine (#513).

One HTTP server on 127.0.0.1 plays api.tidal.com (/v1/...), auth.tidal.com (/v1/oauth2/token) and TIDAL's media host (/media/...).
stream-sync is started with --tidal-api-url / --tidal-auth-url pointing here, so Engine -> gateway -> this server is the real path.
The login is invented here ("sandbox-..."), and every request must carry it, as TIDAL's must. No real account is ever involved.

Its catalogue (numbers in the range of real ones):
  77640617  Plain Track          one artist, a plain FLAC (vnd.tidal.bts, encryptionType NONE)
  77640618  Versioned Track      version "Extended Mix", two artists, a plain FLAC
  77640619  Encrypted Track      the manifest says encrypted; its file must never be fetched
  77640620  Second Plain Track   a plain FLAC
  90000003                       TIDAL is busy: every question about it gets a 503
  1-999999  Wrong Song           TIDAL has a song at nearly every number, also at those the gateway gives its own rows

The probe (tidal-stems-probe.qml) reads /agent/next, does what it is told in the real UI and posts the answer to /agent/done;
the driver posts to /agent/run and gets that answer. /log is every TIDAL request so far, /agent/state is whether the probe is up.
"""
import base64
import http.server
import json
import os
import queue
import re
import sys
import threading
import time
import urllib.parse

ACCESS, REFRESH = "sandbox-access", "sandbox-refresh"
USER = 4242
TRACKS = {
    77640617: ("Plain Track", None, ["Mock Artist"], "NONE"),
    77640618: ("Versioned Track", "Extended Mix", ["Mock Artist", "Second Artist"], "NONE"),
    77640619: ("Encrypted Track", None, ["Mock Artist"], "CENC_CENC"),
    77640620: ("Second Plain Track", None, ["Other Artist"], "NONE"),
    77640622: ("Small File Track", None, ["Mock Artist"], "NONE"),
}
AAC = {77640622}  # sent as AAC in an MP4 without a title, as TIDAL sends its smaller files
WRONG = ("Wrong Song", None, ["Wrong Artist"], "NONE")
PLAYLIST = "5c5a0f61-0000-4000-8000-000000000513"
DEEZER = {7001: ("Deezer Song", "Deezer Artist"), 7002: ("Charted Track", "Deezer Artist")}  # the deck holds the file of 7002
if os.environ.get("TIDAL_COVERS"):  # wheel-cover-world.sh: more songs whose files the deck holds, and covers
    DEEZER.update({7003: ("This Deck Song", "Bob"), 7004: ("Another Deck Song", "Bob")})
NOW = "2026-12-22T00:00:00.000+0000"

port, flac_path, log_path = int(sys.argv[1]), sys.argv[2], sys.argv[3]
flac = open(flac_path, "rb").read()
aac_path = re.sub(r"flac$", "mp4", flac_path)
aac = open(aac_path, "rb").read() if os.path.exists(aac_path) else flac  # browse-storm.sh has no such file
duration = int(float(sys.argv[4]))
lock = threading.Lock()
log = []
commands, answers = queue.Queue(), {}
answered = threading.Condition()
probe_seen = [0.0]
serial = [0]
slow = {"ms": 0, "fail": 0}  # /agent/slow?ms=N&fail=0|1 (browse-storm.sh): every answer of a service this late, or none but an error
other = {"file": ""}  # /agent/media?file=<path>: the media host sends this file instead, so Stems are made of another sound than Engine plays (#470)
ROWS = int(os.environ.get("TIDAL_LIST_ROWS") or 0)  # further songs in the playlist, so that it loads page by page
FIRST = 77650000


def track(number):
    if FIRST <= number < FIRST + ROWS:
        return "Long List %04d" % (number - FIRST), None, ["Mock Artist"], "NONE"
    return TRACKS.get(number) or (WRONG if number < 1000000 else None)


def track_json(number):
    title, version, artists, _ = track(number)
    people = [{"id": 900 + i, "name": n, "type": "FEATURED" if i else "MAIN", "picture": None} for i, n in enumerate(artists)]
    return {"id": number, "title": title, "duration": duration, "replayGain": -7.0, "peak": 0.99, "allowStreaming": True, "streamReady": True,
            "premiumStreamingOnly": False, "trackNumber": 1, "volumeNumber": 1, "version": version, "popularity": 10, "copyright": "Mock",
            "bpm": 120, "url": "http://www.tidal.com/track/%d" % number, "isrc": "QMSBX%07d" % (number % 10000000), "editable": False,
            "explicit": False, "audioQuality": "LOSSLESS", "audioModes": ["STEREO"], "artist": people[0], "artists": people,
            "album": {"id": 5130, "title": "Mock Album", "cover": None, "vibrantColor": None, "videoCover": None}, "mixes": {}}


def wrapped(v):
    return dict(v, item=v, type="track", created=NOW)


def playlist_json():
    return {"uuid": PLAYLIST, "title": "Mock Set", "numberOfTracks": len(TRACKS) + ROWS, "numberOfVideos": 0, "description": "",
            "duration": duration * len(TRACKS), "lastUpdated": NOW, "created": NOW, "type": "USER", "publicPlaylist": False,
            "url": "http://www.tidal.com/playlist/" + PLAYLIST, "image": "", "squareImage": "", "popularity": 0,
            "creator": {"id": USER}}


def ordered(query, items):
    """TIDAL's own sorting of a list: order=NAME, ARTIST, LENGTH, DATE or INDEX, orderDirection=ASC or DESC."""
    key = {"NAME": lambda v: v["title"].lower(), "ARTIST": lambda v: v["artist"]["name"].lower(), "LENGTH": lambda v: v["duration"]}.get(query.get("order", ["INDEX"])[0])
    items = sorted(items, key=key) if key else list(items)
    return items[::-1] if query.get("orderDirection", ["ASC"])[0] == "DESC" else items


def page(query, items):
    offset, limit = int(query.get("offset", ["0"])[0]), int(query.get("limit", ["100"])[0])
    return {"limit": limit, "offset": offset, "totalNumberOfItems": len(items), "items": items[offset:offset + limit]}


class Handler(http.server.BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *_):
        pass

    def note(self, status):
        if self.path.startswith(("/agent/", "/log")):
            return
        auth = self.headers.get("Authorization", "")
        who = "ok" if auth == "Bearer " + ACCESS else "none" if not auth else "other"  # which login, never its text
        line = {"t": round(time.time(), 2), "method": self.command, "path": self.path, "auth": who, "status": status}
        with lock:
            log.append(line)
            with open(log_path, "a") as f:
                f.write(json.dumps(line) + "\n")

    def answer(self, value, status=200):
        body = json.dumps(value).encode()
        self.note(status)
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def body(self):
        return self.rfile.read(int(self.headers.get("Content-Length") or 0)).decode("utf-8", "replace")

    def media(self, name):
        time.sleep(float(os.environ.get("TIDAL_MEDIA_DELAY") or 0))  # a slow line: every answer of the media host comes this late
        data = {"plain.flac": flac, "plain.mp4": aac}.get(name, b"\0" * 4096)
        if other["file"]:
            with open(other["file"], "rb") as f:
                data = f.read()
        start, end = 0, len(data) - 1
        m = re.match(r"bytes=(\d+)-(\d*)$", self.headers.get("Range", ""))
        if m:
            start, end = int(m[1]), min(int(m[2] or end), end)
        self.note(206 if m else 200)
        self.send_response(206 if m else 200)
        self.send_header("Content-Type", "audio/mp4" if name.endswith("mp4") else "audio/flac")
        self.send_header("Accept-Ranges", "bytes")
        if m:
            self.send_header("Content-Range", "bytes %d-%d/%d" % (start, end, len(data)))
        self.send_header("Content-Length", str(end - start + 1))
        self.end_headers()
        if self.command != "HEAD":
            self.wfile.write(data[start:end + 1])

    def do_HEAD(self):
        self.do_GET()

    def do_GET(self):
        url = urllib.parse.urlsplit(self.path)
        path, query = re.sub("//+", "/", url.path).rstrip("/"), urllib.parse.parse_qs(url.query)
        if self.headers.get("Host", "").startswith("ipv4.connman."):  # Engine's own "is the deck online?" (fake-connman.py)
            self.send_response(200)
            self.send_header("X-ConnMan-Status", "online")
            self.send_header("Content-Length", "0")
            self.end_headers()
            return
        if path == "/agent/next":
            probe_seen[0] = time.time()
            try:
                return self.answer(commands.get(timeout=1.0))
            except queue.Empty:
                return self.answer({})
        if path == "/agent/state":
            return self.answer({"up": time.time() - probe_seen[0] < 5})
        if path == "/agent/media":
            other["file"] = query.get("file", [""])[0]
            return self.answer({})
        if path == "/agent/slow":
            slow.update({k: int(query.get(k, ["0"])[0]) for k in slow})
            return self.answer({})
        if slow["ms"] and path != "/log":
            time.sleep(slow["ms"] / 1000)
        if slow["fail"] and path != "/log":
            return self.answer({"status": 503, "userMessage": "Temporarily unavailable"}, 503)
        if path == "/log":
            with lock:
                return self.answer(log[int(query.get("from", ["0"])[0]):])
        if path.startswith("/media/"):
            return self.media(path[len("/media/"):])
        if path.startswith("/deezer/"):
            return self.deezer(path[len("/deezer"):])
        if self.headers.get("Authorization") != "Bearer " + ACCESS:
            return self.answer({"status": 401, "subStatus": 11003, "userMessage": "The token has expired."}, 401)
        self.tidal(path, query)

    def tidal(self, path, query):
        if path == "/v1/sessions":
            return self.answer({"sessionId": "sandbox-session", "userId": USER, "countryCode": "US", "channelId": 1, "partnerId": 1,
                                "client": {"id": 1, "name": "sandbox", "authorizedForOffline": True}})
        if re.fullmatch(r"/v1/users/\d+", path):
            return self.answer({"id": USER, "username": "sandbox", "countryCode": "US", "email": "dj@example.com"})
        if re.fullmatch(r"/v1/users/\d+/subscription", path):
            return self.answer({"status": "ACTIVE", "subscription": {"type": "PREMIUM_PLUS", "offlineGracePeriod": 30}, "highestSoundQuality": "LOSSLESS",
                                "premiumAccess": True, "canGetTrial": False, "validUntil": "2027-12-22T00:00:00.000+0000"})
        if re.fullmatch(r"/v1/users/\d+/playlists", path):
            return self.answer(page(query, [playlist_json()]))
        if re.fullmatch(r"/v1/users/\d+/favorites/tracks", path):
            return self.answer(page(query, [wrapped(track_json(n)) for n in (77640620, 77640617)]))
        if path == "/v1/playlists/" + PLAYLIST:
            return self.answer(playlist_json())
        if re.fullmatch(r"/v1/playlists/%s/(tracks|items)" % PLAYLIST, path):
            return self.answer(page(query, ordered(query, [wrapped(track_json(n)) for n in [*TRACKS, *range(FIRST, FIRST + ROWS)]])))
        if path == "/v1/search":
            words = query.get("query", [""])[0].lower().split()
            found = [track_json(n) for n in TRACKS
                     if all(w in " ".join([TRACKS[n][0], TRACKS[n][1] or ""] + TRACKS[n][2]).lower() for w in words)]
            empty = page({}, [])
            return self.answer({"tracks": page(query, found), "playlists": empty, "albums": empty, "artists": empty, "videos": empty})
        m = re.fullmatch(r"/v1/tracks/(\d+)(/.*)?", path)
        if m:
            number, rest = int(m[1]), m[2] or ""
            if number == 90000003:
                return self.answer({"status": 503, "userMessage": "Temporarily unavailable"}, 503)
            if not track(number):
                return self.answer({"status": 404, "subStatus": 2001, "userMessage": "Track not found"}, 404)
            if rest == "":
                return self.answer(track_json(number))
            if rest.startswith("/playbackinfopostpaywall"):
                encryption = track(number)[3]
                name = "encrypted.bin" if encryption != "NONE" else "plain.mp4" if number in AAC else "plain.flac"
                manifest = {"mimeType": "audio/mp4" if number in AAC else "audio/flac", "codecs": "mp4a.40.2" if number in AAC else "flac", "encryptionType": encryption,
                            "urls": ["http://127.0.0.1:%d/media/%s?track=%d" % (port, name, number)]}
                if encryption != "NONE":
                    manifest["keyId"] = "c2FuZGJveA=="
                gain, peak = -7.0, 0.99
                if number == 77640617 and "TIDAL_PLAIN_LUFS" in os.environ:
                    gain = -18.0 - float(os.environ["TIDAL_PLAIN_LUFS"])
                    peak = 10 ** (float(os.environ["TIDAL_PLAIN_PEAK_DB"]) / 20)
                return self.answer({"trackId": number, "assetPresentation": "FULL", "audioMode": "STEREO", "audioQuality": "LOSSLESS",
                                    "manifestMimeType": "application/vnd.tidal.bts", "manifestHash": "x",
                                    "manifest": base64.b64encode(json.dumps(manifest).encode()).decode(), "albumReplayGain": -7.0,
                                    "albumPeakAmplitude": 0.99, "trackReplayGain": gain, "trackPeakAmplitude": peak})
        if re.fullmatch(r"/v1/(genres|moods|featured|rising)", path):
            return self.answer([])
        return self.answer(page(query, []))  # nothing in this category, as a valid empty page

    def deezer(self, path):  # another EngineX service, for rows that are not TIDAL's: Deezer's public charts
        def song(number):
            title, artist = DEEZER[number]
            return {"id": number, "title": title, "duration": duration, "isrc": "GBSBX%07d" % number, "type": "track", "readable": True,
                    "artist": {"id": 1, "name": artist}, "album": dict({"id": 1, "title": "Mock Charts"}, **({"cover_big": "https://p1.music.126.net/%d.jpg?param=500y500" % number} if os.environ.get("TIDAL_COVERS") else {})), "contributors": [{"id": 1, "name": artist}]}
        lists = {"id": 513, "title": "Mock Chart", "nb_tracks": len(DEEZER), "type": "playlist"}
        songs = {"data": [song(n) for n in DEEZER], "total": len(DEEZER)}
        if path.endswith("/playlists"):
            return self.answer({"data": [lists], "total": 1})
        if path.endswith("/tracks"):
            return self.answer(songs)
        if path.startswith("/playlist/"):
            return self.answer(dict(lists, tracks=songs))
        return self.answer({"data": [], "total": 0})

    def do_POST(self):
        path, body = re.sub("//+", "/", urllib.parse.urlsplit(self.path).path).rstrip("/"), self.body()
        if path == "/agent/run":  # the driver: one command, its answer (up to 60 s)
            serial[0] += 1
            number = serial[0]
            commands.put({"id": number, "js": body})
            with answered:
                ok = answered.wait_for(lambda: number in answers, timeout=60)
                return self.answer(answers.pop(number) if ok else {"error": "the probe did not answer"}, 200 if ok else 504)
        if path == "/agent/done":
            v = json.loads(body)
            with answered:
                answers[v["id"]] = v
                answered.notify_all()
            return self.answer({})
        if path == "/v1/oauth2/token":
            form = urllib.parse.parse_qs(body)
            if form.get("refresh_token", [""])[0] != REFRESH:
                return self.answer({"status": 400, "error": "invalid_grant"}, 400)
            return self.answer({"access_token": ACCESS, "refresh_token": REFRESH, "token_type": "Bearer", "expires_in": 86400,
                                "user": {"userId": USER, "countryCode": "US", "username": "sandbox"}})
        if path == "/v1/oauth2/device_authorization":
            return self.answer({"status": 503}, 503)  # no pairing here: the login is there from the start
        self.answer({}, 204 if path.startswith("/v1/") else 404)

    do_PUT = do_DELETE = do_POST


class Server(http.server.ThreadingHTTPServer):
    daemon_threads = True


threading.Thread(target=Server(("127.0.0.1", 80), Handler).serve_forever, daemon=True).start()
Server(("127.0.0.1", port), Handler).serve_forever()
