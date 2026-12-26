#!/usr/bin/env python3
"""Never shipped: the rekordbox drive of the demo films, our songs with artists, albums, keys, covers, playlists, beat grids, waveforms and
coloured hot cues.

  clip_rekordbox_drive.py <songs made by clip_music.py: *.wav, *.json> <library folder of clip_music.py --pack> <new folder>
Built on tools/shadow-twin/rb_stick.py: everything is computed from the audio, no rekordbox file is used.
"""
import glob
import json
import os
import shutil
import struct
import sys
from concurrent.futures import ProcessPoolExecutor
from pathlib import Path

import numpy as np
from PIL import Image
from scipy.io import wavfile

music, library, out = map(Path, sys.argv[1:4])
tracks, covers = library / "tracks", library / "covers"
sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "shadow-twin"))
import rb_stick as rb  # noqa: E402

_slow = rb.band_peaks


def band_peaks(pcm, per_second):
    """The same figures; a length without large prime factors takes a tenth of the time."""
    n = m = len(pcm)
    while True:
        k = m
        for f in (2, 3, 5):
            while k % f == 0:
                k //= f
        if k == 1:
            break
        m += 1
    return _slow(np.pad(pcm, (0, m - n)), per_second)[: int(np.ceil(n / rb.RATE * per_second))]


rb.band_peaks = band_peaks

# hot cue: slot, section, name, colour code of rekordbox and its RGB
CUES = [(1, 0, "Intro", (0x15, 0x28, 0xE2, 0x14)), (2, 2, "Groove", (0x01, 0x30, 0x5A, 0xFF)), (3, 4, "Break", (0x38, 0xB4, 0x32, 0xFF)),
        (4, 6, "Drop", (0x2A, 0xE6, 0x28, 0x28))]
LOOP = (5, 6, 16, "Loop", (0x20, 0xE0, 0x64, 0x1B))
PLAYLISTS = [  # folder or list: name, indexes of the songs
    ("Sets", None, [("Friday Warm-Up", [2, 13, 8, 1, 6, 16]), ("Peak Time", [3, 15, 1, 12, 10, 9, 5]), ("Sunrise", [8, 1, 14, 9, 13])]),
    ("House & Disco", [1, 2, 6, 8, 13, 16], None),
    ("Techno & Electro", [3, 15, 12, 10], None),
    ("Bass Music", [4, 5, 10], None),
    ("Slow Tempo", [7, 14, 11], None),
    ("All Tracks", list(range(1, 17)), None),
]


def text(s):
    u = s.encode("utf-16-le")
    return b"\x90" + struct.pack("<HB", 4 + len(u), 0) + u


def cue_sections(m, delay_ms):
    beat = 60000.0 / m["bpm"]
    at = lambda sec: round(m["sections"][sec][1] * 1000 + delay_ms)
    rows = [(slot, at(sec), 0xFFFFFFFF, name, col) for slot, sec, name, col in CUES]
    slot, sec, beats, name, col = LOOP
    rows.append((slot, at(sec) + round(32 * beat), at(sec) + round((32 + beats) * beat), name, col))
    old, new = [], []
    for slot, ms, end, name, (code, r, g, b) in rows:
        loop = end != 0xFFFFFFFF
        if slot <= 3:
            old.append(b"PCPT" + struct.pack(">IIIIIHHBBHII", 28, 56, slot, 4 if loop else 1, 0x10000, 0xFFFF, 0xFFFF, 2 if loop else 1, 0, 1000, ms, end) + b"\0" * 16)
        comment = (name + "\0").encode("utf-16-be")
        body = struct.pack(">IBBHIIBB", slot, 2 if loop else 1, 0, 1000, ms, end, 0, 0) + b"\0" * 6
        body += struct.pack(">HH", 4, 1) if loop else struct.pack(">HH", 0, 0)
        body += struct.pack(">I", len(comment)) + comment + bytes((code, r, g, b)) + b"\0" * 20
        new.append(b"PCP2" + struct.pack(">II", 16, 12 + len(body)) + body)
    pcob = rb.section(b"PCOB", struct.pack(">IHHI", 1, 0, len(old), 0xFFFFFFFF), b"".join(old)) + rb.section(b"PCOB", struct.pack(">IHHI", 0, 0, 0, 0xFFFFFFFF), b"")
    pco2 = rb.section(b"PCO2", struct.pack(">IHH", 1, len(new), 0), b"".join(new)) + rb.section(b"PCO2", struct.pack(">IHH", 0, 0, 0), b"")
    return pcob, pco2


def fine_grid(m, beats, first_ms):
    """PQT2 of the .EXT file: what the whole milliseconds of the .DAT file's grid leave out, in microseconds."""
    step = 60000.0 / m["bpm"]
    left = [min(999, max(0, round((first_ms + i * step) * 1000) - 1000 * int(first_ms + i * step))) for i in range(beats)]
    body = b"".join(struct.pack(">H", v) for v in left)
    end = first_ms + (beats - 1) * step
    check = sum(i % 4 + 1 + m["bpm"] * 100 + int(first_ms + i * step) for i in range(beats))
    ends = struct.pack(">HHI", 1, m["bpm"] * 100, int(first_ms)) + struct.pack(">HHI", (beats - 1) % 4 + 1, m["bpm"] * 100, int(end))
    return rb.section(b"PQT2", struct.pack(">III", 0, 0x01000002, 0) + ends + struct.pack(">IIII", beats, check & 0xFFFFFFFF, 0, 0), body)


def one(i, m):
    rate, x = wavfile.read(music / (m["file"] + ".wav"))
    pcm = (x.astype(np.float32).mean(1) / 32768.0)
    name = "%s - %s" % (m["artist"], m["title"])
    s = rb.Spec(name, "mp3", bpm=float(m["bpm"]), seconds=len(pcm) / rate, first_beat_ms=0.0, cue_ms=0, title=m["title"], id=i)
    s.rel = "Contents/%s/%s/%s.mp3" % (m["artist"], m["album"], name)
    s.anlz_path = "/PIONEER/USBANLZ/P%03X/%08X/ANLZ0000.DAT" % (i, 0x1000 + i)
    dst = out / s.rel
    dst.parent.mkdir(parents=True, exist_ok=True)
    shutil.copyfile(tracks / (name + ".mp3"), dst)
    s.size = dst.stat().st_size
    files = rb.anlz_files(pcm, s, "/" + s.rel)
    pcob, pco2 = cue_sections(m, 1000 * rb.DELAY["mp3"] / rb.RATE)
    # The .DAT grid in whole milliseconds, cut off as rekordbox does it, so that the .EXT file's part adds up with it.
    first_ms = 1000 * rb.DELAY["mp3"] / rb.RATE
    step = 60000.0 / m["bpm"]
    beats = int(len(pcm) / rb.RATE * 1000 / step)
    grid = b"".join(struct.pack(">HHI", k % 4 + 1, m["bpm"] * 100, int(first_ms + k * step)) for k in range(beats))
    pqtz = rb.section(b"PQTZ", struct.pack(">III", 0, 0x80000, beats), grid)
    empty = rb.section(b"PCOB", struct.pack(">IHHI", 1, 0, 0, 0xFFFFFFFF), b"")
    assert empty in files["DAT"]
    dat = files["DAT"][28:files["DAT"].index(empty)]
    at = dat.index(b"PQTZ")
    dat = dat[:at] + pqtz + dat[at + struct.unpack_from(">I", dat, at + 8)[0]:]
    files["DAT"] = rb.pmai(dat, pcob)
    files["EXT"] = rb.pmai(files["EXT"][28:], pcob, fine_grid(m, beats, first_ms), pco2)
    d = (out / s.anlz_path.lstrip("/")).parent
    d.mkdir(parents=True, exist_ok=True)
    for ext, b in files.items():
        (d / ("ANLZ0000." + ext)).write_bytes(b)
    art = out / ("PIONEER/Artwork/%05d" % (1 + i // 20))
    art.mkdir(parents=True, exist_ok=True)
    im = Image.open(covers / (m["file"] + ".jpg"))
    im.resize((80, 80), Image.LANCZOS).save(art / ("a%d.jpg" % i), quality=92)
    im.resize((240, 240), Image.LANCZOS).save(art / ("a%d_m.jpg" % i), quality=92)
    return s


def pdb(songs, specs):
    page = 4096
    ids = {}

    def look(kind, name):
        t = ids.setdefault(kind, {})
        return t.setdefault(name, len(t) + 1)

    rows = {0: [], 1: [], 2: [], 3: [], 5: [], 7: [], 8: [], 13: []}
    for i, m in sorted(songs.items()):
        s = specs[i]
        key = m["key"].replace("A#m", "Bbm")
        row = bytearray(136)
        for off, v in ((8, rb.RATE), (16, s.size), (28, i), (32, look("key", key)), (48, 320), (56, m["bpm"] * 100), (60, look("genre", m["genre"])),
                       (64, look("album", m["album"])), (68, look("artist", m["artist"])), (72, i)):
            struct.pack_into("<I", row, off, v)
        struct.pack_into("<HHH", row, 80, m["year"], 16, round(s.seconds))
        row[89] = (4, 5, 3)[i % 3]
        strings = {10: "2026-11-%02d" % (i + 3), 14: s.anlz_path, 15: "2026-11-%02d" % (i + 3), 17: m["title"], 19: Path(s.rel).name, 20: "/" + s.rel}
        for j in range(21):
            struct.pack_into("<H", row, 94 + 2 * j, len(row))
            row += text(strings.get(j, ""))
        rows[0].append(bytes(row))
        rows[13].append(struct.pack("<I", i) + text("/PIONEER/Artwork/%05d/a%d.jpg" % (1 + i // 20, i)))
    for n, i in ids["genre"].items():
        rows[1].append(struct.pack("<I", i) + text(n))
    for n, i in ids["artist"].items():
        rows[2].append(struct.pack("<HHIBB", 0x60, 0, i, 3, 10) + text(n))
    for n, i in ids["album"].items():
        rows[3].append(struct.pack("<HHIIIIBB", 0x80, 0, 0, 0, i, 0, 3, 22) + text(n))
    for n, i in ids["key"].items():
        rows[5].append(struct.pack("<II", i, i) + text(n))
    pid = 0

    def add(name, members, parent, order):
        nonlocal pid
        pid += 1
        mine = pid
        rows[7].append(struct.pack("<IIIII", parent, 0, order, mine, 0 if members is not None else 1) + text(name))
        for k, t in enumerate([t for t in members or [] if t in songs], 1):
            rows[8].append(struct.pack("<III", k, t, mine))
        return mine

    for order, (name, members, kids) in enumerate(PLAYLISTS, 1):
        me = add(name, members, 0, order)
        for k, (n, mm) in enumerate(kids or [], 1):
            add(n, mm, me, k)
    data = bytearray(page)
    tables = sorted(rows.items())
    struct.pack_into("<II", data, 4, page, len(tables))
    for index, (kind, left) in enumerate(tables):
        left, first = list(left), len(data) // page
        while left:
            p = bytearray(page)
            struct.pack_into("<II", p, 4, len(data) // page, kind)
            at, count = 40, 0
            while count < len(left) and at + len(left[count]) + 3 + (count + 16) // 16 * 36 <= page:
                r = left[count]
                p[at:at + len(r)] = r
                base = page - count // 16 * 36
                struct.pack_into("<H", p, base - 6 - 2 * (count % 16), at - 40)
                struct.pack_into("<H", p, base - 4, struct.unpack_from("<H", p, base - 4)[0] | 1 << count % 16)
                at += (len(r) + 3) & ~3
                count += 1
            struct.pack_into("<H", p, 24, count)
            p[27] = 0x24
            struct.pack_into("<H", p, 30, at - 40)
            left = left[count:]
            if left:
                struct.pack_into("<I", p, 12, len(data) // page + 1)
            data += p
        struct.pack_into("<IIII", data, 28 + 16 * index, kind, 0, first, len(data) // page - 1)
    struct.pack_into("<I", data, 12, len(data) // page)
    return bytes(data)


def main():
    songs = {}
    for j in sorted(glob.glob(str(music / "*.json"))):
        m = json.load(open(j))
        songs[int(m["file"][:2])] = m
    with ProcessPoolExecutor(2) as pool:
        specs = dict(zip(songs, pool.map(one, songs, songs.values())))
    d = out / "PIONEER/rekordbox"
    d.mkdir(parents=True, exist_ok=True)
    (d / "export.pdb").write_bytes(pdb(songs, specs))
    print(len(songs), "songs,", os.path.getsize(d / "export.pdb"), "bytes of export.pdb")


if __name__ == "__main__":
    main()
