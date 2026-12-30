#!/usr/bin/env python3
"""How close our Pro DJ Link beats are to the sound, and MASTER handed over both ways (SBX_ASK=<this> dvs-sandbox.sh, #579).

The real Engine plays songs with a click on every beat; dvs-sandbox-fixture.c writes down when each click is heard (SBX_CLICKS=/tmp/clicks). A CDJ-3000 made of
software sits behind a network cable of its own (a veth pair and a network namespace) and notes when our beat, position and status packets arrive.

    SBX_CLICKS=/tmp/clicks SBX_ASK=tools/az01-packer/link-beat-check.py enginex-run exclusive -- bash tools/az01-packer/dvs-sandbox.sh <work dir> serato_cd

LINK_SONGS=128,90,150: the tempos. LINK_ONLY=first: only the first beats after a hot cue, a seek, PLAY and a CDJ that comes. LINK_LONG=<seconds>: how long the first one plays on by itself.
LINK_SETTINGS=four_deck_waveform=1,four_deck_role=13: more lines for settings.conf, here a player with the four-deck layout (SBX_BOARD=JP13).
LINK_ONLY=loads: our deck plays on while the CDJ opens the lists of a music server in its network (a small WebDAV server, 2 MB a second, one list of LINK_MANY=3000 songs) on the
card of our player and loads songs that are not on the unit: the beats and the sound go on, the song comes at once, waveform and grid a little after it. SBX_BG=1 with it is closer to a unit.
LINK_ONLY=sync: the CDJ is MASTER at 128, our decks play songs of LINK_SONGS=124,120 with SYNC on: how far their sound is from the CDJ's beats, also when its tempo changes, when
the other deck takes the lead and after SYNC is off.
With --cdj it is that player (it is started by the check).
"""
import json
import os
import socket
import struct
import subprocess
import sys
import threading
import time
import urllib.request
import wave

OURS, THEIRS = "10.77.0.1", "10.77.0.2"
NUMBER, MAGIC, NAME = 2, b"Qspt1WmJOL", b"CDJ-3000"
SO_TIMESTAMPNS = 35


# --- a CDJ that loads a song, and a music server ------------------------------------------------------------------------------------------------------------
class Lists:
    """One connection of a CDJ to the lists of our player's card (dbserver)."""

    def __init__(self):
        with socket.create_connection((OURS, 12523), 5) as s:
            s.sendall(struct.pack(">I", 15) + b"RemoteDBServer\0"); port = struct.unpack(">H", self.exact(s, 2))[0]
        self.s, self.tx = socket.create_connection((OURS, port), 5), 0
        self.s.settimeout(20); self.s.sendall(b"\x11\0\0\0\1"); self.exact(self.s, 5); self.ask(0, NUMBER, 0x14)

    @staticmethod
    def exact(s, n):
        b = b""
        while len(b) < n:
            more = s.recv(n - len(b))
            if not more:
                raise OSError("our player hung up")
            b += more
        return b

    def ask(self, kind, *args):
        self.tx += 1
        b = bytes.fromhex("11872349ae11") + struct.pack(">I", self.tx if kind else 0xfffffffe) + b"\x10" + struct.pack(">H", kind) + bytes([0x0f, len(args), 0x14, 0, 0, 0, 12]) + bytes([6] * len(args) + [0] * (12 - len(args)))
        self.s.sendall(b + b"".join(b"\x11" + struct.pack(">I", a) for a in args))
        return self.hear()

    def hear(self):
        def field():
            t = self.exact(self.s, 1)[0]
            if t in (0x0f, 0x10, 0x11):
                return int.from_bytes(self.exact(self.s, {0x0f: 1, 0x10: 2, 0x11: 4}[t]), "big")
            n = struct.unpack(">I", self.exact(self.s, 4))[0]
            return self.exact(self.s, n) if t == 0x14 else self.exact(self.s, 2 * n).decode("utf-16-be").rstrip("\0")
        field(); field(); kind = field(); n = field(); kinds = field(); out = []
        for i in range(n):
            out.append(b"" if i and kinds[i] == 3 and out[i - 1] == 0 else field())  # a blob of no bytes is not on the wire at all
        return kind, out

    def rows(self, kind, where, *args):
        k, a = self.ask(kind, where, *args)
        if k != 0x4000 or a[1] in (0, 0xffffffff):
            return []
        k, _ = self.ask(0x3000, where, 0, a[1], 0, a[1], 0xc, 1, 0); out = []
        while True:
            k, a = self.hear()
            if k != 0x4101:
                return out
            out.append(a)

    MENU, LOAD = NUMBER << 24 | 1 << 16 | 2 << 8 | 1, NUMBER << 24 | 8 << 16 | 2 << 8 | 1

    def open(self, *names):
        at, rows = 0, self.rows(0x1105, self.MENU, 0, 0, 1)
        for i, name in enumerate(names):
            at = next((r[1] for r in rows if r[3] == name), None)
            if at is None:
                return {}
            rows = self.rows(0x1105, self.MENU, 0, at, int(i < len(names) - 1))
        return {r[3]: r[1] for r in rows}


class Files:
    """The files of the card, as a CDJ reads them (NFS 2)."""

    def __init__(self):
        self.s, self.xid, self.slowest, self.again = socket.socket(socket.AF_INET, socket.SOCK_DGRAM), 0, 0.0, 0
        self.s.setsockopt(socket.SOL_SOCKET, socket.SO_RCVBUF, 1 << 20); self.s.settimeout(1.2)
        port = lambda prog, v: struct.unpack(">I", self.call(111, 100000, 2, 3, struct.pack(">4I", prog, v, 17, 0)))[0]
        self.nfs, mount = port(100003, 2), port(100005, 1)
        b = self.call(mount, 100005, 1, 1, self.name("/B/"))
        if b[:4] != b"\0\0\0\0":
            raise OSError("no card")
        self.root = b[4:36]

    @staticmethod
    def name(n):
        b = n.encode("utf-16-le"); return struct.pack(">I", len(b)) + b + b"\0" * (-len(b) % 4)

    def call(self, port, prog, vers, proc, args):
        self.xid += 1; b = struct.pack(">10I", self.xid, 0, 2, prog, vers, proc, 0, 0, 0, 0) + args; start = time.time()
        for _ in range(4):
            self.s.sendto(b, (OURS, port))
            try:
                while True:
                    r = self.s.recv(65536)
                    if struct.unpack_from(">I", r)[0] == self.xid:
                        self.slowest = max(self.slowest, time.time() - start); return r[24:]
            except socket.timeout:
                self.again += 1
        raise OSError("no answer to a file request")

    def find(self, path):
        h = self.root
        for n in path.strip("/").split("/"):
            r = self.call(self.nfs, 100003, 2, 4, h + self.name(n))
            if r[:4] != b"\0\0\0\0":
                raise OSError("%s is not there: state %d" % (n, struct.unpack_from(">I", r)[0]))
            h = r[4:36]
        return h

    def read(self, h, size, first):
        n = 0
        while n < size:
            r = self.call(self.nfs, 100003, 2, 6, h + struct.pack(">3I", n, 32 << 10, 0)); st = struct.unpack_from(">I", r)[0]
            got = struct.unpack_from(">I", r, 72)[0] if st == 0 else 0
            if not got:
                raise OSError("the song stops at %d of %d: state %d" % (n, size, st))
            n += got
            if n == got:
                first()


def load(names, song, say):
    """What a CDJ does from the tap on a song to its sound, and then what it asks for its screen."""
    out = dict(load=song)
    try:
        lists = Lists()
        for out["opened"] in range(1, 7):  # a list that is new to the unit takes a moment, and the DJ opens it again
            rows = lists.open(*names)
            if song in rows:
                break
            time.sleep(2)
        else:
            raise OSError("no %r in %s" % (song, " > ".join(names)))
        start = time.time(); took = lambda: round(1000 * (time.time() - start))
        k, a = lists.ask(0x2102, Lists.LOAD, rows[song])
        if k != 0x4000:
            raise OSError("cannot be loaded")
        lists.ask(0x3000, Lists.LOAD, 0, a[1], 0, a[1], 0xc, 1, 0); info = []
        while True:
            k, a = lists.hear()
            if k == 0x4201:
                break
            info.append(a)
        path, size = next((r[3], r[0]) for r in info if str(r[3]).startswith("/Contents/")); out["known"] = took()
        files = Files(); h = files.find(path); files.read(h, size, lambda: out.update(first=took())); out.update(whole=took(), size=size, slowest=round(1000 * files.slowest), again=files.again); say(**out)
        word = lambda t: int.from_bytes(t, "little")
        out = dict(screen=song); seen = time.time()
        while time.time() - seen < 120 and "grid" not in out:
            k, a = lists.ask(0x2c04, Lists.LOAD, rows[song], word(b"PWV7"), word(b"2EX\0"))
            if "wave" not in out and k == 0x4f02 and len(a) > 3 and len(a[3]) > 1000:
                out["wave"] = took()
            k, a = lists.ask(0x2204, Lists.LOAD, rows[song])
            if k == 0x4602 and len(a) > 3 and len(a[3]) > 640:
                out["grid"] = took()
            time.sleep(0.2)
    except Exception as e:
        out["error"] = "%s: %s" % (type(e).__name__, e)
    say(**out)


def server(folder, rate, many):
    """A music server of the DJ's own (WebDAV): the folder Sets with songs, and a long one."""
    import http.server
    import urllib.parse
    songs = {"/music/Sets/" + n: os.path.join(folder, n) for n in sorted(os.listdir(folder))}
    dirs = {"/music/": ["/music/Sets/", "/music/Many/"], "/music/Sets/": list(songs), "/music/Many/": ["/music/Many/Song number %d.mp3" % i for i in range(many)]}

    class Answer(http.server.BaseHTTPRequestHandler):
        def log_message(self, *a): pass

        def send(self, code, kind, b, **head):
            self.send_response(code); self.send_header("Content-Type", kind); self.send_header("Content-Length", str(len(b)))
            for k, v in head.items():
                self.send_header(k.replace("_", "-"), v)
            self.end_headers(); start = time.time()
            for at in range(0, len(b), 16384):
                self.wfile.write(b[at:at + 16384])
                if len(b) > 1 << 20:
                    time.sleep(max(0, start + at / rate - time.time()))

        def do_PROPFIND(self):
            self.rfile.read(int(self.headers.get("Content-Length") or 0)); at = urllib.parse.unquote(self.path)
            at = at if at.endswith("/") or at in songs else at + "/"
            if at not in dirs:
                return self.send(404, "text/plain", b"")
            row = lambda p: "<D:response><D:href>%s</D:href><D:propstat><D:prop><D:displayname>%s</D:displayname><D:resourcetype>%s</D:resourcetype><D:getcontentlength>%d</D:getcontentlength></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>" % (
                urllib.parse.quote(p), p.strip("/").rsplit("/", 1)[-1], "<D:collection/>" if p in dirs else "", os.path.getsize(songs[p]) if p in songs else 0 if p in dirs else 9000000)
            self.send(207, "application/xml", ('<?xml version="1.0" encoding="utf-8"?><D:multistatus xmlns:D="DAV:">' + "".join(row(p) for p in [at] + dirs[at]) + "</D:multistatus>").encode())

        def do_GET(self):
            path = songs.get(urllib.parse.unquote(self.path))
            if not path:
                return self.send(404, "text/plain", b"")
            b = open(path, "rb").read(); part = self.headers.get("Range", ""); kind = "audio/mpeg" if path.endswith("mp3") else "audio/wav"
            if part.startswith("bytes="):
                x, y = part[6:].split("-"); x, y = (int(x), min(int(y or len(b) - 1), len(b) - 1)) if x else (len(b) - int(y), len(b) - 1)
                return self.send(206, kind, b[x:y + 1], Content_Range="bytes %d-%d/%d" % (x, y, len(b)))
            self.send(200, kind, b)
    http.server.ThreadingHTTPServer((THEIRS, 4533), Answer).serve_forever()


# --- the player -----------------------------------------------------------------------------------------------------------------------------------------------
def packet(kind, size, name_at, number):
    b = bytearray(size)
    b[:10], b[10] = MAGIC, kind
    b[name_at:name_at + len(NAME)] = NAME
    b[name_at + 20] = 1
    if name_at == 12:
        b[0x21] = 2; struct.pack_into(">H", b, 0x22, size); b[0x24] = number
    else:
        b[0x21] = number; struct.pack_into(">H", b, 0x22, size - 0x24)
    return b


def cdj():
    """Orders on stdin, one JSON a line: {"play": bpm} (beats and status of a playing deck; 0: stopped), {"master": bool} (it says so itself),
    {"off": bool} (it is off the network), {"ask": player} (it asks that player for MASTER). Everything it hears goes to stdout, one JSON a line."""
    mac = json.loads(subprocess.run(["ip", "-j", "link", "show", "c0"], capture_output=True, check=True).stdout)[0]["address"]
    mac, socks = bytes.fromhex(mac.replace(":", "")), {}
    for port in (50000, 50001, 50002):
        s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
        s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1); s.setsockopt(socket.SOL_SOCKET, socket.SO_BROADCAST, 1)
        s.setsockopt(socket.SOL_SOCKET, SO_TIMESTAMPNS, 1)
        s.bind(("", port)); socks[port] = s
    st = {"play": 0.0, "master": False, "to": 0xff, "sync": 0, "n": 0, "beat": 0, "asked": 0, "off": False}
    out, lock = sys.stdout, threading.Lock()

    def say(**kv):
        with lock:
            out.write(json.dumps(kv) + "\n"); out.flush()

    def alive():
        while True:
            b = packet(6, 54, 12, NUMBER); b[0x25] = 1; b[0x26:0x2c] = mac; b[0x2c:0x30] = socket.inet_aton(THEIRS); b[0x30] = 2; b[0x34] = 1; b[0x35] = 0x64
            if not st["off"]:
                socks[50000].sendto(bytes(b), ("10.77.0.255", 50000))
            time.sleep(0.3 if st["off"] else 1.5)

    def status():
        while True:
            b = packet(0x0a, 0x200, 11, NUMBER); st["n"] += 1
            b[0x20], b[0x24], b[0x7b], b[0x6a], b[0x6b], b[0x73], b[0x75] = 6, NUMBER, 3 if st["play"] else 5, 4, 4, 4, 1
            b[0x7c:0x80] = b"3.22"
            b[0x89] = 0x84 | (0x40 if st["play"] else 0) | (0x20 if st["master"] else 0)
            b[0x8b] = 0xfa if st["play"] else 0xfe
            for off in (0x8c, 0x98, 0xc0, 0xc4):
                struct.pack_into(">I", b, off, 0x100000)
            struct.pack_into(">H", b, 0x90, 0x8000); struct.pack_into(">H", b, 0x92, int(st["play"] * 100))
            struct.pack_into(">I", b, 0x84, st["sync"]); b[0x9e] = 1 if st["master"] else 0; b[0x9f] = st["to"]
            struct.pack_into(">I", b, 0xa0, st["beat"]); b[0xa6] = st["beat"] % 4 + 1; struct.pack_into(">I", b, 0xc8, st["n"]); b[0xb6] = 1
            if not st["off"]:
                socks[50002].sendto(bytes(b), (OURS, 50002))
            time.sleep(0.2)

    def beats():
        next_at = 0
        while True:
            if not st["play"]:
                time.sleep(0.01); next_at = 0; continue
            step = 60 / st["play"]; next_at = next_at + step if next_at else time.time()
            time.sleep(max(0, next_at - time.time())); st["beat"] += 1
            b = packet(0x28, 0x60, 11, NUMBER); struct.pack_into(">6I", b, 0x24, *(int(step * 1000 * n) for n in (1, 2, 4 - st["beat"] % 4, 4, 8 - st["beat"] % 4, 8)))
            b[0x3c:0x54] = b"\xff" * 24; struct.pack_into(">I", b, 0x54, 0x100000); struct.pack_into(">H", b, 0x5a, int(st["play"] * 100)); b[0x5c] = st["beat"] % 4 + 1; b[0x5f] = NUMBER
            socks[50001].sendto(bytes(b), ("10.77.0.255", 50001)); say(own=time.time_ns(), bar=st["beat"] % 4 + 1)

    def hand(kind, size):
        b = packet(kind, size, 11, NUMBER); b[0x27] = NUMBER; b[0x20] = 0
        if kind == 0x27:
            b[0x2b] = 1
        return bytes(b)

    def listen(port):
        while True:
            b, extra, _, who = socks[port].recvmsg(2048, 256)
            at = time.time_ns()
            for level, kind, data in extra:
                if level == socket.SOL_SOCKET and kind == SO_TIMESTAMPNS:
                    s, n = struct.unpack("ll", data); at = s * 10 ** 9 + n
            if who[0] != OURS or b[:10] != MAGIC:
                continue
            k = b[10]
            if port == 50000:
                if k == 6:
                    say(at=at, kind="alive", number=b[0x24], name=b[12:32].split(b"\0")[0].decode())
            elif port == 50001:
                if k == 0x28:
                    say(at=at, kind="beat", number=b[0x21], next=struct.unpack_from(">6I", b, 0x24), pitch=struct.unpack_from(">I", b, 0x54)[0] / 0x100000, bpm=struct.unpack_from(">H", b, 0x5a)[0] / 100, bar=b[0x5c])
                elif k == 0x0b:
                    say(at=at, kind="place", number=b[0x21], ms=struct.unpack_from(">I", b, 0x28)[0], pitch=struct.unpack_from(">i", b, 0x2c)[0] / 100, bpm=struct.unpack_from(">I", b, 0x38)[0] / 10)
                elif k == 0x26:  # we are asked for MASTER: a player says yes and names the one it goes to
                    say(at=at, kind="asked", by=b[0x21]); st["to"] = b[0x21]; socks[50001].sendto(hand(0x27, 0x2c), (OURS, 50001))
                elif k == 0x27:
                    say(at=at, kind="answer", by=b[0x21], yes=b[0x2b]); st["asked"] = b[0x21]
            elif port == 50002 and k == 0x0a and len(b) >= 0xd0:
                v = dict(at=at, kind="status", number=b[0x21], play=bool(b[0x89] & 0x40), master=bool(b[0x89] & 0x20), to=b[0x9f], bpm=struct.unpack_from(">H", b, 0x92)[0] / 100, pitch=struct.unpack_from(">I", b, 0x8c)[0] / 0x100000,
                         beat=struct.unpack_from(">I", b, 0xa0)[0], bar=b[0xa6], sync=struct.unpack_from(">I", b, 0x84)[0], song=struct.unpack_from(">I", b, 0x2c)[0])
                say(**v)
                if st["to"] == v["number"] and v["master"]:  # it has it now
                    st["master"], st["to"] = False, 0xff
                if st["asked"] == v["number"] and v["to"] == NUMBER:  # it names us: we are the master from here on
                    st["master"], st["asked"], st["sync"] = True, 0, v["sync"] + 1

    for f, a in ((alive, ()), (status, ()), (beats, ()), (listen, (50000,)), (listen, (50001,)), (listen, (50002,))):
        threading.Thread(target=f, args=a, daemon=True).start()
    say(ready=1)
    for line in sys.stdin:
        q = json.loads(line)
        if "serve" in q:
            threading.Thread(target=server, args=(q["serve"], q["rate"], q["many"]), daemon=True).start()
        if "load" in q:
            threading.Thread(target=load, args=(q["from"], q["load"], say), daemon=True).start()
        if "ask" in q:
            socks[50001].sendto(hand(0x26, 0x28), (OURS, 50001))
        for k in ("play", "master", "off"):
            if k in q:
                st[k] = q[k]
        if q.get("master"):
            st["sync"] += 1


# --- the check -----------------------------------------------------------------------------------------------------------------------------------------------
def song(path, bpm, seconds):
    """A click on every beat, at full level from its first sample; the first of four is longer."""
    import numpy as np
    n = int(seconds * 44100); out = np.zeros(n); t = np.arange(int(0.12 * 44100)) / 44100; step = 60 / bpm * 44100
    clicks = [np.cos(2 * np.pi * 200 * t) * np.exp(-t * fall) for fall in (28, 110)]
    for k in range(int(n / step)):
        a = int(round(k * step)); m = min(len(t), n - a); out[a:a + m] += 0.9 * clicks[k % 4 != 0][:m]
    with wave.open(path, "wb") as w:
        w.setnchannels(2); w.setsampwidth(2); w.setframerate(44100); w.writeframes(np.repeat((np.clip(out, -1, 1) * 20000).astype("<i2"), 2).tobytes())


def run(ask):
    import numpy as np
    here = os.path.abspath(__file__)
    subprocess.run(["ip", "link", "add", "l0", "type", "veth", "peer", "name", "c0"], check=True)
    player = subprocess.Popen(["unshare", "-n", sys.executable, "-u", "-c", "import subprocess,sys,os\nsys.stdin.readline()\nfor a in (['addr','add','%s/24','brd','+','dev','c0'],['link','set','c0','up'],['link','set','lo','up']): subprocess.run(['ip',*a],check=True)\nsys.argv=[%r,'--cdj']\nexec(compile(open(%r).read(),%r,'exec'))" % (THEIRS, here, here, here)],
                              stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=open(ask.work + "/cdj.err", "w"), text=True)
    time.sleep(0.5)
    subprocess.run(["ip", "link", "set", "c0", "netns", str(player.pid)], check=True)
    for a in (["addr", "add", OURS + "/24", "brd", "+", "dev", "l0"], ["link", "set", "l0", "up"]):
        subprocess.run(["ip", *a], check=True)
    heard, told = [], []

    def tap():  # what the screen tells stream-sync about the decks (deckClockPost), as it goes over the loopback
        s = socket.socket(socket.AF_PACKET, socket.SOCK_RAW, socket.ntohs(3)); s.bind(("lo", 0))
        while True:
            b, who = s.recvfrom(65536)
            if who[2] == socket.PACKET_OUTGOING and b'"beat":' in b and b'"positionMs":' in b:
                try:
                    told.append([time.time_ns(), json.loads(b[b.index(b"[{"):])])
                except ValueError:
                    pass
    threading.Thread(target=tap, daemon=True).start()

    def read():
        for line in player.stdout:
            heard.append(json.loads(line))
    threading.Thread(target=read, daemon=True).start()

    def tell(**kv):
        player.stdin.write(json.dumps(kv) + "\n"); player.stdin.flush()
    player.stdin.write("go\n"); player.stdin.flush()

    def last(kind, since=1.5):
        now = time.time_ns()
        return next((h for h in reversed(heard) if h.get("kind") == kind and now - h["at"] < since * 1e9), None)

    def wait(what, seconds, f):
        end = time.time() + seconds
        while time.time() < end:
            if f():
                return ask.check(True, what)
            time.sleep(0.05)
        return ask.check(False, what)

    with open(ask.conf + ".new", "w") as f:
        f.write("lang=en\nprolink_share=1\n" + os.environ.get("LINK_SETTINGS", "").replace(",", "\n") + "\n")
    role = [v.split("=")[1] for v in os.environ.get("LINK_SETTINGS", "").split(",") if v.startswith("four_deck_role=")]
    if role:  # what engine-ui-guard writes when it gives a player its decks
        os.makedirs(ask.root + "/run/enginex-assignments", exist_ok=True)
        open(ask.root + "/run/enginex-assignments/role", "w").write(role[0] + "\n")
    os.rename(ask.conf + ".new", ask.conf)
    songs = [float(v) for v in os.environ.get("LINK_SONGS", "128,90,150").split(",")]
    for d, bpm in enumerate(songs, 1):
        name = "/data/music/link-%g.wav" % bpm
        song(ask.root + name, bpm, 150 if d == 1 else 60)
        ask.js('tr("/Client/Librarian/AddToDatabaseAndLoadToDeck%d").url = "file://%s"' % (d, name))
        ask.until('opt("/Engine/Deck%d/Track/SongLoaded").state && opt("/Engine/Deck%d/Track/SongAnalyzed").state && ms(%d, "TrackLength") > 1000' % (d, d, d), 120)
        ask.js('tr("/Engine/Deck%d/Track/KeyLock").state = false' % d)
    if not wait("the CDJ sees a player of this unit", 25, lambda: last("alive", 4)):
        return player.kill()
    ask.say("     ", last("alive", 4), last("status"))
    moves = []

    def play(d, on=True):
        ask.js('tr("/Engine/Deck%d/Play").state = %s' % (d, "true" if on else "false"))

    def span(what, seconds, settle=0.5):
        time.sleep(settle); a = time.time_ns(); time.sleep(seconds); moves.append((what, a, time.time_ns()))

    def begin(what, do, seconds=3.2):  # from the very moment: a beat may be missing, none may be wrong
        a = time.time_ns(); do(); time.sleep(seconds); moves.append((what, a, time.time_ns(), "first beats"))

    def fader(d, percent):  # the range of the fader is 8 % (or what the unit has); asked for in Engine's own numbers
        ask.js('(function () { const t = tr("/Engine/Deck%d/Speed"); t.value = 0.5 + %f / 100 / 2 / 0.08 })()' % (d, percent)); time.sleep(0.3)
        ask.say("      deck %d: %s" % (d, ask.state(d)["bpm"]))

    first = 1
    if os.environ.get("LINK_ONLY") == "loads":
        loads(ask, play, span, tell, heard); return finish(ask, player, moves, heard, told)
    if os.environ.get("LINK_ONLY") == "plays":
        for i in range(12):
            play(1, False); time.sleep(0.8 + i * 0.013); play(1); span("PLAY %d" % (i + 1), 4, 1.5)
        return finish(ask, player, moves, heard, told)
    if os.environ.get("LINK_ONLY") == "sync":
        follows(ask, play, tell, moves, songs, heard); time.sleep(0.5); return finish(ask, player, moves, heard, told)
    play(first); time.sleep(4); ask.js('press("/Engine/Deck%d/Track/QuickCue1")' % first); time.sleep(2)
    cue = lambda: ask.js('press("/Engine/Deck%d/Track/QuickCue1")' % first)
    begin("a hot cue", cue); begin("a hot cue again", cue)
    begin("a seek", lambda: ask.seek(first, 61.7)); begin("a seek back", lambda: ask.seek(first, 20.3))
    play(first, False); time.sleep(1.2); begin("PLAY", lambda: play(first)); play(first, False); time.sleep(1.2); begin("PLAY again", lambda: play(first))
    tell(off=True); time.sleep(12.5); begin("the CDJ comes while it plays", lambda: tell(off=False), 5)
    time.sleep(1.5)
    for still in (150, 400, 900):  # a list that scrolls, a cover: the deck ran evenly, and so do its beats
        a = time.time_ns(); time.sleep(1.2)
        ask.js("(function () { const t = Date.now(); while (Date.now() - t < %d); })()" % still)
        time.sleep(2.0); moves.append(("the screen stands still %d ms" % still, a, time.time_ns(), "even"))
    if os.environ.get("LINK_ONLY") == "first":
        songs = songs[:1]; time.sleep(0.5); return finish(ask, player, moves, heard, told)
    # In the four-deck layout each deck is a player, and the last status is often the one of a deck that stands.
    wait("the CDJ sees that our deck plays", 12, lambda: any(h.get("kind") == "status" and h["play"] and time.time_ns() - h["at"] < 0.5e9 for h in heard[-60:]))
    span("%g BPM" % songs[0], 12, 2)
    fader(first, 8); span("%g BPM, fader up" % songs[0], 7)
    fader(first, -8); span("%g BPM, fader down" % songs[0], 7)
    fader(first, 0); span("%g BPM, fader back" % songs[0], 4)
    for i in range(4):
        ask.seek(first, 40 + i * 13.37); span("after a seek, %d" % (i + 1), 2.5, 0.45)
    ask.js('press("/Engine/Deck%d/Track/QuickCue1")' % first); time.sleep(3)
    for i in range(3):
        ask.js('press("/Engine/Deck%d/Track/QuickCue1")' % first); span("after a hot cue, %d" % (i + 1), 2.5, 0.45)
    ask.js('press("/Engine/Deck%d/Track/AutoLoopEnable")' % first); span("in a loop", 5); ask.js('press("/Engine/Deck%d/Track/AutoLoopEnable")' % first)
    span("after the loop", 4)
    a = time.time_ns()
    for i in range(80):
        ask.js('tr("/Engine/Deck%d/Speed").value = %f' % (first, 0.5 + 0.4 * i / 80)); time.sleep(0.05)
    moves.append(("while the fader moves", a, time.time_ns())); ask.js('tr("/Engine/Deck%d/Speed").value = 0.5' % first)
    span("a long time by itself", float(os.environ.get("LINK_LONG", "10")))
    # MASTER to the CDJ and back. In the four-deck layout each of our decks is a player of its own.
    def claims():  # our players that say they are MASTER, by the last status of each
        now, said = time.time_ns(), {}
        for h in reversed(heard):
            if "at" in h and now - h["at"] > 0.45e9:
                break
            if h.get("kind") == "status":
                said.setdefault(h["number"], h["master"])
        return [n for n, m in said.items() if m] if said else None
    n = (claims() or [0])[0]
    ask.check(claims() and len(claims()) == 1, "our playing deck is MASTER on the link, and it alone: %s" % claims())
    tell(play=100.0); time.sleep(1.0)
    tell(ask=n); wait("the CDJ asks for MASTER, gets it and we no longer say we have it", 3, lambda: claims() == [])
    time.sleep(1.5)
    ask.check(claims() == [], "and it stays so while our deck plays on")
    t = time.time(); ask.js('press("/Engine/Deck%d/RequestMaster")' % first)
    wait("MASTER pressed on our deck takes it back from the CDJ", 4, lambda: len(claims() or []) == 1)
    ask.say("      after %.2f s; the CDJ was asked: %s" % (time.time() - t, bool(last("asked", 5))))
    tell(play=0.0)
    play(first, False); time.sleep(0.5)
    for d, bpm in list(enumerate(songs, 1))[1:]:
        play(d); span("%g BPM" % bpm, 8, 2); play(d, False); time.sleep(0.5)
    time.sleep(0.5)
    finish(ask, player, moves, heard, told)


def follows(ask, play, tell, moves, songs, heard):
    """SYNC on our decks beside a CDJ that is MASTER."""
    how = lambda d: ask.js('JSON.stringify({sync: opt("/Engine/Deck%d/SyncMode").string, master: opt("/Engine/Deck%d/DeckIsMaster").state, speed: opt("/Engine/Deck%d/Speed").value, range: opt("/Engine/Deck%d/SpeedRange").string,'
                           ' bpm: opt("/Engine/Deck%d/CurrentBPM").unnormalized, does: opt("/Client/Preferences/Profile/Application/SyncMode").string})' % ((d,) * 5))
    sync = lambda d, on=True: ask.js('press("/Engine/Deck%d/%s")' % (d, "Sync" if on else "UnSync"))

    def span(what, seconds, kind, settle=0.0):
        time.sleep(settle); a = time.time_ns(); time.sleep(seconds); moves.append((what, a, time.time_ns(), kind)); ask.say("      %s: deck 1 %s; deck 2 %s" % (what, how(1), how(2)))
    tell(play=128.0, master=True); time.sleep(2)
    play(1); span("no SYNC", 6, "apart", 2)
    sync(1); span("SYNC is pressed", 4, "lands")
    span("SYNC on", 20, "together", 2)
    tell(play=130.0); span("the CDJ goes to 130", 4, "lands"); span("beside 130", 10, "together", 1)
    ask.seek(1, 31.3); span("our deck is moved", 4, "lands"); span("after it was moved", 8, "together", 1)
    play(1, False); time.sleep(1.5); play(1); span("PLAY with SYNC on", 4, "lands"); span("after PLAY", 8, "together", 1)
    mixed = os.environ.get("SBX_BOARD") not in ("JP07", "JP13", "SC5000", "SC6000")  # a player has a socket of its own for each deck, and only Deck 1's is listened to
    if len(songs) > 1:
        play(2); time.sleep(1); sync(2); span("our second deck too", 10, "together", 3)
        ask.check(abs(ask.state(2)["bpm"] - 130) < 0.7, "the second deck has the CDJ's tempo: %s" % ask.state(2)["bpm"])
        play(1, False); span("the second one alone", 10, "together" if mixed else "told", 4)
        ask.check(abs(ask.state(2)["bpm"] - 130) < 0.7, "and keeps it when it is alone: %s" % ask.state(2)["bpm"])
        play(2, False); sync(2, False); play(1); time.sleep(4)

    def ours():  # what our players say of MASTER now; in the four-deck layout there are two
        now = time.time_ns(); said = {h["number"]: h["master"] for h in heard if h.get("kind") == "status" and now - h["at"] < 0.6e9}
        return any(said.values()) if said else None

    def even(what, seconds, want):  # the tempo stands still, and where it is
        end, seen = time.time() + seconds, []
        while time.time() < end:
            seen.append(ask.state(1)["bpm"]); time.sleep(0.2)
        ask.check(max(seen) - min(seen) < 0.02 and abs(seen[-1] - want) < 0.7, "%s: from %.2f to %.2f BPM" % (what, min(seen), max(seen)))
    ask.check(ours() is False, "the CDJ is MASTER, and we do not say that we are")
    was = ask.state(1)["bpm"]
    tell(off=True, play=0.0); time.sleep(2); even("the CDJ is switched off, our deck goes on", 10, was)
    tell(off=False, master=False); time.sleep(3)
    ask.check(ours() is True, "MASTER is ours when the CDJ is there again without it")
    even("and the tempo is as it was", 3, was)
    tell(play=126.0); time.sleep(2); tell(ask=next((h["number"] for h in reversed(heard) if h.get("kind") == "status" and h["master"]), 0)); time.sleep(2)
    ask.check(ours() is False, "MASTER pressed on the CDJ: it has it")
    span("it is MASTER again, at 126", 10, "together", 3)
    ask.js('press("/Engine/Deck1/RequestMaster")'); time.sleep(3)
    ask.check(ours() is True, "MASTER pressed on our deck, SYNC is on: it is ours"); was = ask.state(1)["bpm"]
    tell(play=122.0); even("the CDJ goes to 122 and our deck leads", 5, was)
    tell(ask=next((h["number"] for h in reversed(heard) if h.get("kind") == "status" and h["master"]), 0)); span("the CDJ has MASTER again, at 122", 8, "together", 5)
    if len(songs) > 1:  # with Lock Playing Deck on: the deck that follows stays free to be moved, and its double lies on the beat as well
        lock = 'tr("/Client/Preferences/Profile/Application/LockPlayingDeck")'
        old = ask.js(lock + ".string"); ask.js(lock + '.string = "On"'); ask.seek(1, 40.2); span("our deck is moved, Lock Playing Deck is on", 6, "lands"); span("and is on the beat", 5, "together", 1)
        ask.js('press("/Engine/Deck2/InstantDouble/Sync")'); time.sleep(5)
        name = lambda d: ask.js('opt("/Engine/Deck%d/Track/TrackName").string' % d)
        ask.check(name(1) == name(2) and abs(ask.state(1)["bpm"] - ask.state(2)["bpm"]) < 0.7, "Instant Double: %s at %.2f, %s at %.2f" % (name(1), ask.state(1)["bpm"], name(2), ask.state(2)["bpm"]))
        span("both play", 6, "together", 1); play(2, False); ask.js(lock + ".string = %s" % json.dumps(old))
    sync(1, False); time.sleep(1); was = ask.state(1)["bpm"]
    tell(play=128.0); even("SYNC off: our deck keeps its tempo", 5, was)


def loads(ask, play, span, tell, heard):
    """A CDJ takes songs from a music server while our deck plays."""
    folder, many = ask.work + "/server", int(os.environ.get("LINK_MANY", "3000")); os.makedirs(folder, exist_ok=True)
    for name, bpm in (("Ebb", 126), ("High", 124), ("Low", 122), ("Neap", 121), ("Rip", 119)):  # the order of the list
        wav = "%s/%s Tide.wav" % (folder, name); song(wav, bpm, 240)
        if subprocess.run(["ffmpeg", "-v", "error", "-y", "-i", wav, "-b:a", "320k", wav[:-4] + ".mp3"]).returncode == 0:
            os.remove(wav)
    tell(serve=folder, rate=2_000_000, many=many); conf = os.path.dirname(ask.conf) + "/nas.json"
    with open(conf + ".new", "w") as f:
        json.dump({"webdav": [{"name": "My Server", "url": "http://%s:4533/music" % THEIRS, "enabled": True}]}, f)
    os.rename(conf + ".new", conf); tell(off=True); time.sleep(4); tell(off=False)
    r = urllib.request.Request("http://%s:4533/music/Sets/" % THEIRS, method="PROPFIND")
    ask.check(b"Rip" in urllib.request.urlopen(r, timeout=5).read(), "the music server answers")
    play(1); time.sleep(20); span("before", 8)

    def take(name, seconds, *where):
        n = len(heard); tell(load=name, **{"from": where}); span("a CDJ loads %s" % name, seconds)
        got = next((h for h in heard[n:] if h.get("load") == name), {})
        ask.check("first" in got and "error" not in got and got["first"] < 1500 and got["again"] == 0, "%s: %s" % (name, " ".join("%s %s" % (k, v) for k, v in got.items() if k != "load") or "no answer"))
        return got
    take("Rip Tide", 24, "My Server", "Sets")   # none of the first three, which are fetched ahead
    span("its songs are analysed", 20)
    tell(load="Song number 5", **{"from": ("My Server", "Many")}); span("it opens a list of %d songs, and a song that does not come" % many, 14)
    bad = next((h for h in reversed(heard) if h.get("load") == "Song number 5"), {})
    ask.check("cannot be loaded" in bad.get("error", ""), "a song that the server does not have: %s" % (bad or "no answer"))
    take("Neap Tide", 24, "My Server", "Sets")  # with the long list on the card
    take("Low Tide", 12, "My Server", "Sets")   # fetched ahead
    for h in heard:
        if "screen" in h:
            ask.say("     ", h)


def finish(ask, player, moves, heard, told):
    import numpy as np
    clicks = np.array([[float(v) for v in l.split()] for l in open(ask.root + "/tmp/clicks")]); json.dump({"moves": moves, "clicks": clicks.tolist(), "heard": heard, "told": told}, open(ask.work + "/link.json", "w"))
    report(ask, moves, clicks, heard)
    player.kill()


def report(ask, moves, clicks, heard):
    import numpy as np
    for what, a, b, *first in moves:
        c = clicks[(clicks[:, 0] > a - 1e9) & (clicks[:, 0] < b + 2e9)]
        own = c[(c[:, 0] > a) & (c[:, 0] < b)]
        beats = [h for h in heard if h.get("kind") == "beat" and a + 3e7 < h["at"] < b - 3e7]
        if first and first[0] in ("apart", "lands", "together", "told"):
            lead = np.array([h["own"] for h in heard if "own" in h and a - 2e9 < h["own"] < b + 2e9])
            off = np.array([(t - lead[int(np.argmin(abs(lead - t)))]) / 1e6 for t in own[:, 0]]) if len(lead) else np.array([])
            line = "%-28s %3d clicks beside %3d beats of the CDJ" % (what, len(own), len(lead))
            if len(off):
                line += "; ours come %+.1f ms after its beat in the middle (from %+.1f to %+.1f): %s" % (np.median(off), off.min(), off.max(), " ".join("%+.0f" % v for v in off[:24]))
            ask.check(first[0] != "together" or len(off) > 3 and abs(np.median(off)) < 8 and np.percentile(abs(off), 95) < 15, line)
            continue
        if first == ["even"]:
            got = [h["at"] for h in heard if h.get("kind") == "beat" and a < h["at"] < b]
            near = [int(np.argmin(abs(c[:, 0] - t))) for t in got]
            off = np.array([(t - c[i, 0]) / 1e6 for t, i in zip(got, near)])
            gone, twice = [i for i in range(min(near), max(near)) if i not in near] if near else ["all"], len(near) - len(set(near))
            ask.check(near and not gone and not twice and abs(off).max() <= 15, "%-28s %d beats, %d missing, %d doubled; %s ms beside the sound" % (what, len(near), len(gone), twice, " ".join("%+.0f" % v for v in off)))
            continue
        if first:
            got = [h["at"] for h in heard if h.get("kind") == "beat" and a + 3.5e8 < h["at"] < b]  # the screen tells of the move up to 0.3 s after it: until then the old beats go on
            off, when = np.array([(t - c[int(np.argmin(abs(c[:, 0] - t))), 0]) / 1e6 for t in got]), [(t - a) / 1e9 for t in got]
            ask.check(len(off) >= len(own) - 4 and len(off) and abs(off).max() < 20, "%-28s first beats: %d for %d clicks, the first after %.2f s; %s ms beside the sound" % (what, len(off), len(own), when[0] if when else -1, " ".join("%+.0f" % v for v in off)))
            continue
        if len(own) < 3 or not beats:
            ask.check(False, "%-28s %d clicks, %d beat packets" % (what, len(own), len(beats))); continue
        long = own[:, 1] > (own[:, 1].min() + own[:, 1].max()) / 2
        off, bars, ahead = [], [], []
        for h in beats:
            i = int(np.argmin(abs(c[:, 0] - h["at"]))); off.append((h["at"] - c[i, 0]) / 1e6)
            j = np.nonzero(c[:, 0] > c[i, 0] + 1e8)[0]
            if len(j):
                ahead.append(h["next"][0] / h["pitch"] - (c[j[0], 0] - h["at"]) / 1e6)
            near = np.nonzero(own[:, 0] == c[i, 0])[0]
            if len(near):
                bars.append(bool(long[near[0]]) == (h["bar"] == 1))
        off, ahead = np.array(off), np.array(ahead)
        ask.check(abs(np.median(off)) < 6 and np.percentile(abs(off), 95) < 12 and abs(len(beats) - len(own)) <= 1 and np.mean(bars) > 0.9,
                  "%-28s %3d beats for %3d clicks; the packet comes %+.1f ms after the sound (from %+.1f to %+.1f, spread %.1f); the next beat it names is %+.1f ms off; beat 1 right %d of %d; %.2f BPM, pitch %.4f"
                  % (what, len(beats), len(own), np.median(off), off.min(), off.max(), off.std(), np.median(ahead), sum(bars), len(bars), beats[-1]["bpm"], beats[-1]["pitch"]))


if __name__ == "__main__" and "--cdj" in sys.argv:
    cdj()
