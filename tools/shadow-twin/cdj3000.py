#!/usr/bin/env python3
"""A CDJ-3000 on the network cable of a simulated unit: it says hello, takes a player number, looks for a stick in the unit, opens it, browses,
loads a song, reads its file, and listens to what the unit says about its own decks. One line per finding: PASS or FAIL.

It is there to disagree with pkg/prolink, so it was written from public descriptions only: Deep Symmetry's DJ Link Ecosystem Analysis, beat-link,
crate-digger (NFS), and the recorded session of a real CDJ-3000 of the rbxport project (which requests it makes, in which form and order).
Standard library only. check_cdj.py runs it in the network of the other unit.
"""

from __future__ import annotations

import argparse
import hashlib
import json
import socket
import struct
import sys
import threading
import time

MAGIC = b"Qspt1WmJOL"
USB, SD = 3, 2
DB_MAGIC = 0x872349AE
PATIENCE = 5.0  # seconds a DJ looks at "Waiting.."


class Gone(Exception):
    """The unit hung up or says nothing: a CDJ shows "Waiting.." now."""


class Report:
    def __init__(self):
        self.failed = 0

    def say(self, ok: bool, text: str, more="") -> bool:
        print(f"{'PASS' if ok else 'FAIL'} {text}{'' if ok and not more else '  ' + (more if isinstance(more, str) else json.dumps(more, ensure_ascii=False))}", flush=True)
        self.failed += not ok
        return ok


# --- the link: who is there, who plays what -----------------------------------------------------------------------------------------------


class Link:
    """UDP 50000 to 50002 as a CDJ-3000 uses them."""

    def __init__(self, ip: str, broadcast: str, number: int):
        self.ip, self.broadcast, self.number = ip, broadcast, number
        self.name = b"CDJ-3000".ljust(20, b"\0")
        self.mac = bytes((0xC8, 0x3D, 0xFC, 0x12, 0x34, 0x56))
        self.socks = {}
        for port in (50000, 50001, 50002):
            s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
            s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
            s.setsockopt(socket.SOL_SOCKET, socket.SO_BROADCAST, 1)
            s.bind(("", port))
            s.settimeout(0.2)
            self.socks[port] = s
        self.units: dict[int, dict] = {}  # by player number, from the keep-alives
        self.status: dict[int, bytes] = {}  # the newest status of each player
        self.seen: dict[int, list[tuple[float, bytes]]] = {}  # port 50002 and 50001, everything of the others
        self.beats: list[tuple[float, bytes]] = []
        self.exact: list[tuple[float, bytes]] = []
        self.media: list[bytes] = []
        self.said: list[tuple[float, bytes]] = []  # port 50001, neither beat nor position
        self.master = False
        self.beat = 1
        self.count = 0
        self.playing = False
        self.track = (0, 0, 0)  # from which player, slot, number
        self.handing = 0xFF
        self.stop = threading.Event()
        self.threads = [threading.Thread(target=f, daemon=True) for f in (self.hear_50000, self.hear_50001, self.hear_50002)]

    def packet(self, kind: int, head: bytes, body: bytes = b"") -> bytes:
        """On port 50000 the name begins one byte later than on the other two."""
        return MAGIC + bytes([kind, 0]) + self.name + head + body

    def join(self) -> None:
        for t in self.threads:
            t.start()
        send = lambda b: self.socks[50000].sendto(b, (self.broadcast, 50000))  # noqa: E731
        for _ in range(3):
            send(self.packet(0x0A, bytes([1, 4, 0, 0x26, 1, 0x40])))
            time.sleep(0.3)
        for n in range(1, 4):
            send(self.packet(0x00, bytes([1, 3, 0, 0x2C, n, 1]) + self.mac))
            time.sleep(0.3)
        for n in range(1, 4):
            send(self.packet(0x02, bytes([1, 3, 0, 0x32]) + socket.inet_aton(self.ip) + self.mac + bytes([self.number, n, 1, 1])))
            time.sleep(0.3)
        for n in range(1, 4):
            send(self.packet(0x04, bytes([1, 3, 0, 0x26, self.number, n])))
            time.sleep(0.3)
        threading.Thread(target=self.live, daemon=True).start()

    def live(self) -> None:
        n = 0
        while not self.stop.is_set():
            if n % 7 == 0:
                b = self.packet(0x06, bytes([1, 3, 0, 0x36, self.number, 1]) + self.mac + socket.inet_aton(self.ip) + bytes([2, 0, 0, 0, 1, 0x64]))
                self.socks[50000].sendto(b, (self.broadcast, 50000))
            for unit in {u["ip"] for u in self.units.values()}:
                self.socks[50002].sendto(self.my_status(), (unit, 50002))
            n += 1
            self.stop.wait(0.2)

    def my_status(self) -> bytes:
        """The documented status of 0x200 bytes: no stick of our own, the song from `track`."""
        b = bytearray(0x200)
        b[:10] = MAGIC
        b[10] = 0x0A
        b[11:31] = self.name
        b[0x1F:0x22] = bytes([1, 6, self.number])
        struct.pack_into(">H", b, 0x22, 0x200 - 0x24)
        b[0x24] = self.number
        b[0x26] = b[0x27] = 1
        source, slot, song = self.track
        b[0x28], b[0x29], b[0x2A] = source, slot, 1 if song else 0
        struct.pack_into(">I", b, 0x2C, song)
        b[0x6A] = b[0x6B] = 4
        b[0x6F] = b[0x73] = 4  # no USB stick, no SD card in this player
        b[0x75] = 1
        b[0x7B] = 3 if self.playing else 5 if song else 0
        b[0x7C:0x80] = b"3.20"
        self.count += 1
        flags = 0x84 | (0x40 if self.playing else 0) | (0x20 if self.master else 0) | 0x08
        b[0x89] = flags
        b[0x8B] = 0xFA if self.playing else 0xFE
        for at in (0x8C, 0x98, 0xC0, 0xC4):
            struct.pack_into(">I", b, at, 0x100000)
        struct.pack_into(">HH", b, 0x90, 0x8000 if song else 0x7FFF, 12800 if song else 0xFFFF)
        b[0x9E] = 1 if self.master else 0
        b[0x9F] = self.handing
        struct.pack_into(">I", b, 0xA0, self.beat if song else 0xFFFFFFFF)
        struct.pack_into(">H", b, 0xA4, 0x1FF)
        b[0xA6] = (self.beat - 1) % 4 + 1 if song else 0
        b[0xB6] = b[0xB7] = 1
        struct.pack_into(">I", b, 0xC8, self.count)
        b[0xCC] = 0x1F
        return bytes(b)

    def hear(self, port: int):
        while not self.stop.is_set():
            try:
                b, (ip, _) = self.socks[port].recvfrom(65536)
            except (TimeoutError, socket.timeout):
                continue
            except OSError:
                return
            if ip != self.ip and b[:10] == MAGIC and len(b) > 0x24:
                yield time.monotonic(), ip, b

    def hear_50000(self) -> None:
        for t, ip, b in self.hear(50000):
            if b[10] == 6 and len(b) >= 0x36:
                self.units[b[0x24]] = {"ip": socket.inet_ntoa(b[0x2C:0x30]), "from": ip, "name": b[12:32].rstrip(b"\0").decode("ascii", "replace"), "model": b[0x35], "seen": t, "length": len(b)}

    def hear_50001(self) -> None:
        for t, ip, b in self.hear(50001):
            if b[10] == 0x28:
                self.beats.append((t, b))
            elif b[10] == 0x0B:
                self.exact.append((t, b))
            else:
                self.said.append((t, b))
                if b[10] == 0x26 and self.master:  # another player wants to be MASTER
                    self.handing = b[0x21]
                    self.tell(ip, 0x27, bytes([0, self.number, 0, 8, 0, 0, 0, self.number, 0, 0, 0, 1]))

    def hear_50002(self) -> None:
        for t, ip, b in self.hear(50002):
            if b[10] == 0x0A and len(b) >= 0xD0:
                n = b[0x21]
                self.status[n] = b
                self.seen.setdefault(n, []).append((t, b))
                if self.master and self.handing == n and b[0x89] & 0x20:
                    self.master, self.handing = False, 0xFF
            elif b[10] == 6:
                self.media.append(b)

    def tell(self, ip: str, kind: int, tail: bytes) -> None:
        self.socks[50001].sendto(MAGIC + bytes([kind]) + self.name + b"\1" + tail, (ip, 50001))

    def ask_media(self, unit: dict, number: int, slot: int, patience: float = PATIENCE) -> bytes | None:
        self.media.clear()
        body = MAGIC + b"\5" + self.name + bytes([1, 0, self.number, 0, 0x0C]) + socket.inet_aton(self.ip) + bytes([0, 0, 0, number, 0, 0, 0, slot])
        until = time.monotonic() + patience
        while time.monotonic() < until:
            self.socks[50002].sendto(body, (unit["ip"], 50002))
            for _ in range(10):
                if self.media:
                    return self.media[0]
                time.sleep(0.05)
        return None


def shown(b: bytes) -> dict:
    """What a CDJ reads out of a player's status."""
    flags = b[0x89]
    return {"player": b[0x21], "plays": bool(flags & 0x40), "master": bool(flags & 0x20), "sync": bool(flags & 0x10), "from": b[0x28], "slot": b[0x29], "type": b[0x2A],
            "song": struct.unpack_from(">I", b, 0x2C)[0], "usb": b[0x6F], "sd": b[0x73], "mode": b[0x7B], "tempo": struct.unpack_from(">H", b, 0x92)[0] / 100,
            "pitch": round(struct.unpack_from(">I", b, 0x8C)[0] / 0x100000 - 1, 4), "beat": struct.unpack_from(">I", b, 0xA0)[0], "bar": b[0xA6], "length": len(b)}


# --- the library: the conversation over TCP -----------------------------------------------------------------------------------------------


class Library:
    def __init__(self, ip: str, me: int, slot: int = USB):
        self.me, self.slot, self.tx = me, slot, 0x17E
        with socket.create_connection((ip, 12523), PATIENCE) as s:
            s.settimeout(PATIENCE)
            s.sendall(b"\0\0\0\x0fRemoteDBServer\0")
            port = struct.unpack(">H", self.exactly(s, 2, "where the library is"))[0]
        self.s = socket.create_connection((ip, port), PATIENCE)
        self.s.settimeout(PATIENCE)
        self.s.sendall(b"\x11\0\0\0\1")
        if self.exactly(self.s, 5, "the greeting") != b"\x11\0\0\0\1":
            raise Gone("the greeting came back changed")
        # A CDJ-3000 introduces itself with two numbers, its own and 0x14.
        kind, args = self.ask(0x0000, me, 0x14, tx=0xFFFFFFFE)
        self.host = args[0] if args else 0
        self.hello = (kind, args)

    @staticmethod
    def exactly(s: socket.socket, n: int, what: str) -> bytes:
        out = b""
        while len(out) < n:
            try:
                more = s.recv(n - len(out))
            except (TimeoutError, socket.timeout) as e:
                raise Gone(f"no answer to {what}") from e
            except OSError as e:
                raise Gone(f"{what}: {e}") from e
            if not more:
                raise Gone(f"the unit hung up at {what}")
            out += more
        return out

    def place(self, menu: int) -> int:
        return self.me << 24 | menu << 16 | self.slot << 8 | 1

    @staticmethod
    def field(a) -> tuple[int, bytes]:
        if isinstance(a, int):
            return 6, b"\x11" + struct.pack(">I", a)
        if isinstance(a, str):
            u = (a + "\0").encode("utf-16-be")
            return 2, b"\x26" + struct.pack(">I", len(u) // 2) + u
        return 3, b"\x14" + struct.pack(">I", len(a)) + a if a else b""

    def send(self, kind: int, *args, tx: int | None = None) -> int:
        if tx is None:
            self.tx += 1
            tx = self.tx
        kinds, body = zip(*(self.field(a) for a in args)) if args else ((), ())
        self.s.sendall(b"\x11" + struct.pack(">I", DB_MAGIC) + b"\x11" + struct.pack(">I", tx) + b"\x10" + struct.pack(">H", kind) + bytes([0x0F, len(args)])
                       + b"\x14" + struct.pack(">I", len(args)) + bytes(kinds) + b"".join(body))
        return tx

    def answer(self, what: str) -> tuple[int, int, list]:
        """One message: its transaction, its kind, its fields. Every rule of the form is checked."""
        need = lambda n: self.exactly(self.s, n, what)  # noqa: E731
        head = need(5)
        if head != b"\x11" + struct.pack(">I", DB_MAGIC):
            raise Gone(f"{what}: this is no message: {head.hex()}")
        if need(1) != b"\x11":
            raise Gone(f"{what}: no transaction")
        tx = struct.unpack(">I", need(4))[0]
        if need(1) != b"\x10":
            raise Gone(f"{what}: no kind")
        kind = struct.unpack(">H", need(2))[0]
        if need(1) != b"\x0f":
            raise Gone(f"{what}: no number of fields")
        count = need(1)[0]
        if need(1) != b"\x14":
            raise Gone(f"{what}: no list of fields")
        kinds = need(struct.unpack(">I", need(4))[0])
        if len(kinds) < count:
            raise Gone(f"{what}: {count} fields, {len(kinds)} kinds")
        args = []
        for i in range(count):
            # A blob of no bytes is left off: the number before it says so.
            if kinds[i] == 3 and args and args[-1] == 0:
                args.append(b"")
                continue
            tag = need(1)[0]
            if tag == 0x11 and kinds[i] == 6:
                args.append(struct.unpack(">I", need(4))[0])
            elif tag == 0x26 and kinds[i] == 2:
                raw = need(struct.unpack(">I", need(4))[0] * 2)
                if raw[-2:] != b"\0\0":
                    raise Gone(f"{what}: a text without its end")
                args.append(raw[:-2].decode("utf-16-be"))
            elif tag == 0x14 and kinds[i] == 3:
                args.append(need(struct.unpack(">I", need(4))[0]))
            else:
                raise Gone(f"{what}: field {i + 1} is a {tag:#x}, announced as {kinds[i]}")
        return tx, kind, args

    def ask(self, kind: int, *args, tx: int | None = None) -> tuple[int, list]:
        tx = self.send(kind, *args, tx=tx)
        got, reply, fields = self.answer(f"{kind:#06x}")
        if got != tx:
            raise Gone(f"{kind:#06x}: the answer belongs to another request")
        return reply, fields

    def menu(self, kind: int, *args, place: int = 1, step: int = 25, limit: int = 1 << 30) -> list[list]:
        """A list and its rows, as a CDJ-3000 gets them: how many, then a screen at a time."""
        reply, fields = self.ask(kind, self.place(place), *args)
        if reply != 0x4000 or len(fields) < 2 or fields[0] != kind:
            raise Gone(f"{kind:#06x} is answered with {reply:#06x} {fields}")
        total = fields[1]
        if total == 0xFFFFFFFF:
            return []
        rows: list[list] = []
        while len(rows) < min(total, limit):
            tx = self.send(0x3000, self.place(place), len(rows), min(step, total - len(rows)), 0, total, 0x0C, 1, 0)
            what = f"the rows of {kind:#06x} from {len(rows)}"
            got, reply, head = self.answer(what)
            if (got, reply) != (tx, 0x4001):
                raise Gone(f"{what}: {reply:#06x} instead of a head")
            if len(head) > 1 and head[1] != len(rows):
                raise Gone(f"{what}: the head says from {head[1]}")
            new = 0
            while True:
                got, reply, row = self.answer(what)
                if got != tx:
                    raise Gone(f"{what}: a row of another request")
                if reply == 0x4201:
                    break
                if reply != 0x4101 or len(row) != 16:
                    raise Gone(f"{what}: {reply:#06x} with {len(row)} fields, a CDJ-3000 reads rows of 16")
                rows.append(row)
                new += 1
            if not new:
                raise Gone(f"{what}: no rows, {total} were announced")
        return rows

    def close(self) -> None:
        self.s.close()


# --- the file: NFS over UDP -------------------------------------------------------------------------------------------------------------------


class Files:
    def __init__(self, ip: str):
        self.ip, self.xid = ip, 0x1000
        self.s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
        self.s.settimeout(1.0)
        self.asked: list[float] = []
        self.mount_port = self.port(100005, 1)
        self.nfs_port = self.port(100003, 2)

    def call(self, port: int, program: int, version: int, procedure: int, body: bytes, what: str) -> bytes:
        # A player signs as "unix" with an empty name.
        self.xid += 1
        cred = struct.pack(">II", 1, 20) + struct.pack(">IIIII", 0x967B8703, 0, 0, 0, 0)
        m = struct.pack(">IIIIII", self.xid, 0, 2, program, version, procedure) + cred + struct.pack(">II", 0, 0) + body
        t0 = time.monotonic()
        for _ in range(3):
            self.s.sendto(m, (self.ip, port))
            try:
                while True:
                    b, _ = self.s.recvfrom(1 << 17)
                    if struct.unpack_from(">I", b)[0] == self.xid:
                        break
            except (TimeoutError, socket.timeout):
                continue
            self.asked.append(time.monotonic() - t0)
            kind, state, _, size = struct.unpack_from(">IIII", b, 4)
            at = 20 + size
            accepted = struct.unpack_from(">I", b, at)[0]
            if (kind, state, accepted) != (1, 0, 0):
                raise Gone(f"{what}: refused ({kind}, {state}, {accepted})")
            return b[at + 4:]
        raise Gone(f"no answer to {what} (UDP {port})")

    def port(self, program: int, version: int) -> int:
        n = struct.unpack(">I", self.call(111, 100000, 2, 3, struct.pack(">IIII", program, version, 17, 0), f"where program {program} is"))[0]
        if not n:
            raise Gone(f"program {program} is not there")
        return n

    @staticmethod
    def text(s: str) -> bytes:
        b = s.encode("utf-16-le")
        return struct.pack(">I", len(b)) + b + b"\0" * (-len(b) % 4)

    def mount(self, path: str) -> bytes:
        b = self.call(self.mount_port, 100005, 1, 1, self.text(path), f"mounting {path}")
        if struct.unpack_from(">I", b)[0]:
            raise Gone(f"{path} cannot be mounted: {struct.unpack_from('>I', b)[0]}")
        return b[4:36]

    def find(self, folder: bytes, name: str) -> tuple[bytes, int]:
        b = self.call(self.nfs_port, 100003, 2, 4, folder + self.text(name), f"looking for {name}")
        if struct.unpack_from(">I", b)[0]:
            raise Gone(f"{name} is not found: {struct.unpack_from('>I', b)[0]}")
        return b[4:36], struct.unpack_from(">I", b, 36 + 20)[0]

    def open(self, root: bytes, path: str) -> tuple[bytes, int]:
        handle, size = root, 0
        for name in path.strip("/").split("/"):
            handle, size = self.find(handle, name)
        return handle, size

    def read(self, handle: bytes, at: int, count: int) -> bytes:
        b = self.call(self.nfs_port, 100003, 2, 6, handle + struct.pack(">III", at, count, count), f"reading at {at}")
        if struct.unpack_from(">I", b)[0]:
            raise Gone(f"reading at {at}: {struct.unpack_from('>I', b)[0]}")
        n = struct.unpack_from(">I", b, 72)[0]
        return b[76:76 + n]

    def whole(self, handle: bytes, size: int, step: int) -> bytes:
        """As a player reads a song: its last bytes, its beginning, the middle, then all of it."""
        self.read(handle, max(size - 160, 0), 160)
        self.read(handle, 0, 2048)
        self.read(handle, size // 2, 2048)
        out = b""
        while len(out) < size:
            b = self.read(handle, len(out), min(step, size - len(out)))
            if not b:
                raise Gone(f"the file ends at {len(out)} of {size}")
            out += b
        return out


# --- an evening ---------------------------------------------------------------------------------------------------------------------------------


def number_of(name: str, back: bool = True) -> int:
    """A section of the analysis is named as a number, its letters backwards."""
    return int.from_bytes(name.encode().ljust(4, b"\0")[::-1] if back else name.encode(), "big")


def browse(r: Report, unit: dict, number: int, slot: int, args) -> dict | None:
    """Opens the medium and walks through it. The song that was loaded, None when it came to nothing."""
    try:
        lib = Library(unit["ip"], args.number, slot)
    except (Gone, OSError) as e:
        r.say(False, "the CDJ opens the stick", f'"Waiting.." for ever: {e}')
        return None
    r.say(lib.hello[0] == 0 and len(lib.hello[1]) == 2 and lib.host == number, "the CDJ opens the stick", {"answer": f"{lib.hello[0]:#06x}", "fields": lib.hello[1]})
    song: dict | None = None
    step = "the first question after the introduction"
    try:
        kind, got = lib.ask(0x3007, lib.place(8), 0)
        r.say((kind, got) == (0x4000, [0x3007, 0]), step, f"{kind:#06x} {got}")
        step = "the categories"
        root = lib.menu(0x1000, 0, 0x05CFFFFF)
        words = [row[3].strip("\ufffa\ufffb") for row in root]
        r.say(any(row[6] & 0xFF == 0x84 for row in root), step, words)
        step = "the sort menu"
        sorts = lib.menu(0x1400, 0, place=5)
        r.say(len(sorts) > 2, step, [row[3].strip("\ufffa\ufffb") for row in sorts])
        step = "every category opens"
        opened = {}
        for row in root:
            ask = {0x81: 0x1002, 0x82: 0x1003, 0x83: 0x1004, 0x8B: 0x1014, 0x95: 0x1012, 0x85: 0x1006, 0x86: 0x1007, 0x80: 0x1001, 0x8C: 0x1015, 0x90: 0x1011}.get(row[6] & 0xFF)
            if ask:
                t = time.monotonic()
                opened[row[3].strip("\ufffa\ufffb")] = [len(lib.menu(ask, 0, limit=60)), round(time.monotonic() - t, 2)]
        r.say(True, step, opened)
        step = "the playlists"
        lists: list[tuple[str, int]] = []

        def walk(folder: int, path: str) -> None:
            for row in lib.menu(0x1105, 0, folder, 1):
                if row[6] & 0xFF == 1:
                    walk(row[1], f"{path}{row[3]}/")
                else:
                    lists.append((path + row[3], row[1]))
        walk(0, "")
        r.say(bool(lists), step, [n for n, _ in lists][:12])
        step = "the songs of a list"
        name, at = next(((n, i) for n, i in lists if n.endswith(args.list)), lists[0])
        t = time.monotonic()
        rows = lib.menu(0x1105, 0, at, 0)
        r.say(len(rows) >= args.songs, step, f"{name}: {len(rows)} songs in {time.monotonic() - t:.2f} s: {[row[3] for row in rows[:4]]}")
        for by, word in ((1, "title"), (4, "tempo"), (2, "artist"), (0xC, "key")):
            step = f"the list sorted by {word}"
            again = lib.menu(0x1105, by, at, 0)
            r.say(sorted(x[1] for x in again) == sorted(x[1] for x in rows), step, [row[3] for row in again[:3]] + [again[0][5] if again else ""])
        step = "nothing is found"
        look = lambda word: lib.menu(0x1300, 0, 2 * len(word) + 2, word, 0)  # noqa: E731 (the word's bytes with its end, the word)
        r.say(look("ZZZQ") == [], step)
        step = "a word is found"
        found = look(rows[0][3][:5].upper())
        r.say(rows[0][1] in [x[1] for x in found], step, [x[3] for x in found[:4]])
        step = "the small waveform and the cover of every row"
        small = covers = 0
        for row in rows[:12]:
            if row[8]:
                kind, got = lib.ask(0x2003, lib.place(8), row[8], 1)
                covers += kind == 0x4002 and got[-1][:3] == b"\xff\xd8\xff"
            kind, got = lib.ask(0x2C04, lib.place(8), row[1], number_of("PWV4"), number_of("EXT"))
            small += kind == 0x4F02 and len(got) > 3 and b"PWV4" in got[3]
        bare = sum(row[3] in args.bare for row in rows[:12])
        r.say(small == len(rows[:12]) - bare or bool(args.patient), step, f"{small} waveforms, {covers} covers of {len(rows[:12])} rows, {bare} of them never analysed")

        # The song itself: tapped in the list, then loaded.
        row = next((x for x in rows if x[3] == args.song), rows[0])
        song = {"id": row[1], "title": row[3]}
        step = f"the song's information ({row[3]})"
        facts = lib.menu(0x2002, song["id"], place=2)
        kinds = {x[6] & 0xFF: x for x in facts}
        r.say(4 in kinds and kinds[4][3] == row[3], step, {f"{k:#04x}": v[3] or v[1] for k, v in kinds.items()})
        song["tempo"] = kinds.get(0x0D, [0, 0])[1] / 100
        step = "where the file is"
        info = lib.menu(0x2102, song["id"], place=8)
        song["path"] = next((x[3] for x in info if "/" in x[3]), "")
        r.say(bool(song["path"]), step, [x[3] or x[1] for x in info])
        step = "cues"
        kind, got = lib.ask(0x2B04, lib.place(8), song["id"], 0)
        r.say(kind == 0x4E02 and len(got) == 5, step, {"kind": f"{kind:#06x}", "bytes": got[2] if len(got) > 2 else None, "cues": got[4] if len(got) > 4 else None})
        since = time.monotonic()

        def soon(good, *ask) -> tuple[int, list, str]:
            """A player asks once; here it asks until it is there, to see how long a song takes that nothing has analysed yet."""
            while True:
                kind, got = lib.ask(*ask)
                took = time.monotonic() - since
                if len(got) > 3 and good(got[3]) or took > args.patient:
                    return kind, got, f", {took:.1f} s after the load" if args.patient else ""
                time.sleep(0.2)
        step = "beat grid"
        kind, got, when = soon(lambda b: len(b) > 340, 0x2204, lib.place(8), song["id"])
        grid = got[3] if kind == 0x4602 and len(got) > 3 else b""
        beats = [struct.unpack_from("<HHI", grid, i) for i in range(20, len(grid) - 7, 16)]
        r.say(len(beats) > 20 and all(b[0] in (1, 2, 3, 4) for b in beats), step, f"{len(beats)} beats, the first {beats[:2]}{when}")
        song["beats"] = beats
        for tag, file in (("PWV5", "EXT"), ("PWV7", "2EX"), ("PWV6", "2EX"), ("PWV4", "EXT")):
            step = f"waveform {tag}"
            kind, got, when = soon(lambda b: tag.encode() in b[:16], 0x2C04, lib.place(8), song["id"], number_of(tag), number_of(file))
            r.say(kind == 0x4F02 and len(got) > 3 and got[2] == len(got[3]) and tag.encode() in got[3][:16], step, f"{len(got[3]) if len(got) > 3 else 0} bytes{when}")
        step = "phrases, which this song has not"
        kind, got = lib.ask(0x2C04, lib.place(8), song["id"], number_of("PSSI"), number_of("EXT"))
        r.say(kind == 0x4F02, step, f"{kind:#06x}")
        step = "the question after every load"
        kind, got = lib.ask(0x3006, lib.place(8), song["id"])
        r.say(kind == 0x4D02, step, f"{kind:#06x}")
        step = "a question nobody knows"
        kind, got = lib.ask(0x1A77, lib.place(1), 0)
        r.say(kind in (0x4000, 0x4003), step, f"{kind:#06x} {got}")

        # The file.
        step = "the song's file"
        files = Files(unit["ip"])
        handle, size = files.open(files.mount({USB: "/C/", SD: "/B/"}[slot]), song["path"])
        t = time.monotonic()
        data = files.whole(handle, size, args.step)
        took = time.monotonic() - t
        digest = hashlib.sha256(data).hexdigest()
        song["sha256"], song["size"] = digest, size
        wanted = args.sha256.get(song["path"].rpartition("/")[2]) if args.sha256 else None
        r.say(wanted in (None, digest), step, f"{size} bytes in {took:.1f} s, {size / took / 1e6:.1f} MB/s, slowest answer {max(files.asked) * 1000:.0f} ms{'' if wanted else ', not compared'}")
        if args.idle:
            step = f"the CDJ stands untouched for {args.idle} s, then the DJ goes on in the same list"
            time.sleep(args.idle)
            r.say(len(lib.menu(0x1105, 0, at, 0)) == len(rows), step)
    except (Gone, OSError, struct.error, IndexError) as e:
        r.say(False, step, f'"Waiting..": {type(e).__name__} {e}')
    finally:
        lib.close()
    return song


def listen(r: Report, link: Link, number: int, unit: dict, args) -> None:
    """What the CDJ shows of a song that plays on the unit."""
    time.sleep(args.settle)
    link.beats.clear()
    link.exact.clear()
    for n in link.seen:
        link.seen[n] = []
    time.sleep(args.listen)
    states = {n: [shown(b) for _, b in list] for n, list in link.seen.items() if list}
    r.say(bool(states), "the unit says what its decks do", {n: len(s) for n, s in states.items()})
    playing = [(n, s[-1]) for n, s in states.items() if s and s[-1]["plays"]]
    if not r.say(bool(playing), "a CDJ sees that the unit plays", {n: s[-1] for n, s in states.items()}):
        return
    n, now = playing[0]
    r.say(now["song"] != 0 and now["slot"] in (USB, SD) and now["type"] == 1, "a CDJ can ask for the song that plays", now)
    if args.tempo:
        r.say(abs(now["tempo"] * (1 + now["pitch"]) - args.tempo) < 0.06, f"its tempo is {args.tempo}", now)
    masters = sorted({s["player"] for list in states.values() for s in list if s["master"]})
    r.say(len(masters) <= 1, "never two MASTERs", masters)
    try:
        lib = Library(unit["ip"], args.number, now["slot"])
        facts = {x[6] & 0xFF: x for x in lib.menu(0x2002, now["song"], place=2)}
        title = facts.get(4, [0, 0, 0, ""])[3]
        r.say(title == args.playing if args.playing else bool(title), "title of the song that plays", title)
        kind, got = lib.ask(0x2C04, lib.place(8), now["song"], number_of("PWV7"), number_of("2EX"))
        r.say(kind == 0x4F02 and len(got) > 3 and len(got[3]) > 1000, "waveform of the song that plays", f"{len(got[3]) if len(got) > 3 else 0} bytes")
        kind, got = lib.ask(0x2204, lib.place(8), now["song"])
        grid = got[3] if len(got) > 3 else b""
        lib.close()
    except (Gone, OSError, struct.error) as e:
        r.say(False, "the CDJ asks about the song that plays", str(e))
        grid = b""
    mine = [(t, b) for t, b in link.beats if b[0x21] == n]
    gaps = [b - a for (a, _), (b, _) in zip(mine, mine[1:])]
    beat = 60 / (now["tempo"] * (1 + now["pitch"])) if now["tempo"] else 0
    r.say(len(mine) > 3 and beat > 0 and all(abs(g - beat) < 0.05 for g in gaps), "one beat packet for every beat",
          {"beats": len(mine), "expected": round(args.listen / beat, 1) if beat else 0, "gaps ms": [round(g * 1000) for g in gaps[:6]], "in bar": [b[0x5C] for _, b in mine[:9]]})
    if args.exact:
        where = [(t, struct.unpack_from(">II", b, 0x24)) for t, b in link.exact if b[0x21] == n]
        r.say(len(where) > 10, "its position, many times a second", {"packets": len(where), "length and place ms": where[-1][1] if where else None})
        # The place at the moment of a beat packet has to be a beat of the grid that the CDJ has just been given.
        at = [struct.unpack_from("<I", grid, i + 4)[0] for i in range(20, len(grid) - 7, 16)]
        off = []
        for t, _ in mine:
            near = [(p + (t - when) * 1000 * (1 + now["pitch"])) for when, (_, p) in where if abs(when - t) < 0.1]
            if near and at:
                place = near[len(near) // 2]
                off.append(min((place - x for x in at), key=abs))
        r.say(bool(off) and max(map(abs, off)) < args.off, f"a beat packet comes on a beat of the grid, {args.off:.0f} ms at the most", {"off by ms": [round(x, 1) for x in off[:12]]})


def main() -> int:
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--ip", required=True)
    ap.add_argument("--broadcast", required=True)
    ap.add_argument("--number", type=int, default=1)
    ap.add_argument("--slot", choices=("usb", "sd"), default="usb")
    ap.add_argument("--list", default="", help="name (or its end) of the playlist to open")
    ap.add_argument("--song", default="", help="title of the song to load")
    ap.add_argument("--songs", type=int, default=1, help="so many songs are in the list")
    ap.add_argument("--sha256", type=json.loads, default={}, help='{"file name": "checksum"}')
    ap.add_argument("--bare", action="append", default=[], help="title of a song without an analysis")
    ap.add_argument("--step", type=int, default=32768, help="bytes per read (a CDJ-2000 takes 2048)")
    ap.add_argument("--idle", type=float, default=0)
    ap.add_argument("--no-browse", action="store_true")
    ap.add_argument("--patient", type=float, default=0, help="so many seconds the song's analysis may take after the load")
    ap.add_argument("--listen", type=float, default=0, help="so many seconds of what the unit says about its decks")
    ap.add_argument("--settle", type=float, default=0, help="so many seconds on the link before it listens")
    ap.add_argument("--playing", default="", help="title of the song that plays on the unit")
    ap.add_argument("--tempo", type=float, default=0)
    ap.add_argument("--exact", action="store_true", help="the unit sends its position as CDJ-3000s do (type 0x0b)")
    ap.add_argument("--off", type=float, default=15, help="so many ms may a beat packet lie beside the beat")
    args = ap.parse_args()
    r = Report()
    link = Link(args.ip, args.broadcast, args.number)
    link.join()
    until = time.monotonic() + 15
    while time.monotonic() < until and not link.units:
        time.sleep(0.1)
    if not r.say(bool(link.units), "the unit is on the link", {n: f"{u['name']}, {u['length']} bytes, model {u['model']:#x}" for n, u in link.units.items()}):
        return 1
    slot = {"usb": USB, "sd": SD}[args.slot]
    while time.monotonic() < until and not any(b[{USB: 0x6F, SD: 0x73}[slot]] == 0 for b in link.status.values()):
        time.sleep(0.1)
    host = [n for n, b in link.status.items() if b[{USB: 0x6F, SD: 0x73}[slot]] == 0]
    if not r.say(bool(host), f"a CDJ sees a {args.slot.upper()} medium in the unit", {n: shown(b) for n, b in link.status.items()}):
        return 1
    number = host[0]
    unit = link.units.get(number) or next(iter(link.units.values()))
    r.say(number != args.number, "it has a player number of its own", number)
    m = link.ask_media(unit, number, slot)
    r.say(m is not None and len(m) == 0xC0 and m[0x27] == number and m[0x2B] == slot, "the medium's name and size",
          {"name": m[0x2C:0x6C].decode("utf-16-be").strip("\0"), "songs": struct.unpack_from(">H", m, 0xA6)[0], "lists": struct.unpack_from(">H", m, 0xAE)[0]} if m and len(m) >= 0xC0 else "no answer")
    if not args.no_browse:
        song = browse(r, unit, number, slot, args)
        if song:
            link.track, link.playing = (number, slot, song["id"]), True
            time.sleep(1)
    if args.listen:
        listen(r, link, number, unit, args)
    link.stop.set()
    print("RESULT", "FAILED" if r.failed else "all passed", flush=True)
    return 1 if r.failed else 0


if __name__ == "__main__":
    sys.exit(main())
