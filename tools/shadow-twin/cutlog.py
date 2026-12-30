#!/usr/bin/env python3
"""The write log of a card (dm-log-writes) and the card as it is after a power cut at any point of it.

A card mounted through `dmsetup create X --table "0 N log-writes <card> <log>"` has every write kept in <log>, in the
order it reached the card, with the flushes between them. The card after a power cut is the card as it was before, plus
the writes up to one point of the log: all of them, not only some at random delays. With the card's own exFAT structures
each write is named by the file it went into.

check_power_cut.py records and judges; this file only reads the log and the file system."""
from __future__ import annotations

import os
import struct
from dataclasses import dataclass
from pathlib import Path

MAGIC = 0x6A736677736872
FLUSH, FUA, DISCARD, MARK, METADATA = 1, 2, 4, 8, 16


@dataclass
class Entry:
    index: int
    sector: int
    sectors: int
    flags: int
    data_at: int  # byte position of the data in the log
    size: int     # bytes of data
    mark: str = ""

    @property
    def write(self) -> bool:
        return self.size > 0 or bool(self.flags & DISCARD)


def read_log(path: Path) -> tuple[list[Entry], int]:
    """(entries, sector size) of a log whose device has been removed."""
    with open(path, "rb") as f:
        magic, version, count, size = struct.unpack("<QQQI", f.read(28))
        assert magic == MAGIC and version == 1, f"not a write log: {magic:x} v{version}"
        out, at = [], size
        for i in range(count):
            f.seek(at)
            head = f.read(size)
            sector, sectors, flags, data_len = struct.unpack_from("<QQQQ", head)
            at += size
            mark = head[32:32 + data_len].decode(errors="replace") if flags & MARK else ""
            payload = 0 if flags & (DISCARD | MARK) else sectors * size
            out.append(Entry(i, sector * size // 512, sectors * size // 512, flags, at, payload, mark))
            at += payload
    return out, size


class Card:
    """A card image that the log's writes are put on one after the other."""

    def __init__(self, image: Path, log: Path):
        self.fd = os.open(image, os.O_RDWR)
        self.log = os.open(log, os.O_RDONLY)

    def data(self, e: Entry) -> bytes:
        return os.pread(self.log, e.size, e.data_at)

    def put(self, e: Entry, part: tuple[int, int] | None = None) -> None:
        """part: only these sectors of the write (first, count): a write that the power cut in two."""
        if e.flags & DISCARD:
            return  # what a card holds in discarded sectors is not promised; keeping the old bytes is one of the allowed outcomes
        if e.size:
            first, count = part or (0, e.sectors)
            os.pwrite(self.fd, os.pread(self.log, count * 512, e.data_at + first * 512), (e.sector + first) * 512)

    def close(self) -> None:
        os.close(self.fd)
        os.close(self.log)


class ExFAT:
    """Which file every sector of an exFAT card belongs to, read from the image itself."""

    def __init__(self, image: Path):
        self.f = open(image, "rb")
        boot = self.f.read(512)
        assert boot[3:11] == b"EXFAT   ", "not exFAT"
        self.fat_at, self.fat_len, self.heap_at, self.clusters, self.root = struct.unpack_from("<IIIII", boot, 80)
        self.bps, self.spc = 1 << boot[108], 1 << boot[109]
        self.owner: dict[int, str] = {}  # cluster -> path
        self.files: dict[str, tuple[int, int]] = {}  # path -> (first cluster, bytes)
        self.bad: list[str] = []
        self.walk(self.root, None, False, "")

    def chain(self, first: int, size: int | None, contiguous: bool) -> list[int]:
        per = self.bps * self.spc
        if contiguous:
            return list(range(first, first + ((size or 0) + per - 1) // per))
        out, c, seen = [], first, set()
        while 2 <= c < self.clusters + 2 and c not in seen:
            out.append(c)
            seen.add(c)
            self.f.seek(self.fat_at * self.bps + c * 4)
            c = struct.unpack("<I", self.f.read(4))[0]
        return out

    def read(self, clusters: list[int]) -> bytes:
        per = self.bps * self.spc
        out = []
        for c in clusters:
            self.f.seek(self.heap_at * self.bps + (c - 2) * per)
            out.append(self.f.read(per))
        return b"".join(out)

    def walk(self, first: int, size: int | None, contiguous: bool, path: str) -> None:
        clusters = self.chain(first, size, contiguous)
        for c in clusters:
            self.owner[c] = f"dir {path or '/'}"
        data = self.read(clusters)
        i = 0
        while i + 32 <= len(data):
            kind = data[i]
            if kind == 0:
                break
            if kind in (0x81, 0x82):  # the allocation bitmap and the upcase table
                c, n = struct.unpack_from("<IQ", data, i + 20)
                for x in self.chain(c, n, False):
                    self.owner[x] = "allocation bitmap" if kind == 0x81 else "upcase table"
            if kind == 0x85 and i + 64 <= len(data) and data[i + 32] == 0xC0:
                n_second, attributes = data[i + 1], struct.unpack_from("<H", data, i + 4)[0]
                flags, name_len = data[i + 33], data[i + 35]
                c, = struct.unpack_from("<I", data, i + 52)
                n, = struct.unpack_from("<Q", data, i + 56)
                raw = b"".join(data[i + 32 * k + 2:i + 32 * k + 32] for k in range(2, 1 + n_second) if i + 32 * k + 32 <= len(data) and data[i + 32 * k] == 0xC1)
                name = raw.decode("utf-16-le", "replace")[:name_len]
                sub = f"{path}/{name}"
                if c >= 2:
                    if attributes & 0x10:
                        self.walk(c, n, bool(flags & 2), sub)
                    else:
                        self.files[sub] = (c, n)
                        for x in self.chain(c, n, bool(flags & 2)):
                            if x in self.owner and self.owner[x] != sub:
                                self.bad.append(f"cluster {x} belongs to {self.owner[x]} and {sub}")
                            self.owner[x] = sub
                else:
                    self.files[sub] = (0, 0)
                i += 32 * (1 + n_second)
                continue
            i += 32

    def name(self, sector: int) -> str:
        s = sector * 512 // self.bps
        if s < self.fat_at:
            return "boot sector"
        if s < self.fat_at + self.fat_len:
            return "FAT"
        if s < self.heap_at:
            return "before the data"
        return self.owner.get(2 + (s - self.heap_at) // self.spc, "free space")


def names_of_writes(start: Path, log: Path, work: Path) -> dict[int, str]:
    """For every write of the log the file it went into. The file system is read at each flush, so that a journal that
    is emptied again right after still has its name; a place no file holds then is looked up in the reading before."""
    import shutil
    import subprocess
    entries, _ = read_log(log)
    image = work / "names.img"
    subprocess.run(["cp", "--sparse=always", str(start), str(image)], check=True)
    card = Card(image, log)
    out: dict[int, str] = {}
    group: list[Entry] = []
    before = ExFAT(image)

    def settle() -> None:
        nonlocal before
        if not group:
            return
        now = ExFAT(image)
        for e in group:
            name = now.name(e.sector)
            if name == "free space":
                name = before.name(e.sector)
            out[e.index] = name
        group.clear()
        before = now

    for e in entries:
        if e.write:
            card.put(e)
            group.append(e)
        if e.flags & (FLUSH | FUA | MARK):
            settle()
    settle()
    card.close()
    image.unlink()
    del shutil
    return out
