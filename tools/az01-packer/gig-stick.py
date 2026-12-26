#!/usr/bin/env python3
"""Sandbox only (gig-driver.py), never shipped: the songs of the set as analysed tracks on a drive: gig-stick.py <Engine Library/Database2/m.db>
Takes a row of an analysed track as the pattern. Each song gets its grid and eight hot cues, four bars apart."""
import sqlite3
import struct
import sys
import zlib

SONGS = {1: (120, 52, 440, 4000), 2: (124, 67, 607, 5500), 3: (126, 83, 829, 7500), 4: (128, 101, 1129, 10000)}  # gig-songs.py
RATE, SECONDS = 44100, 330


def packed(raw):
    return struct.pack(">I", len(raw)) + zlib.compress(bytes(raw))


def blobs(bpm):
    n, step = RATE * SECONDS, RATE * 60.0 / bpm
    track = struct.pack(">dQI3d3d", float(RATE), n, 0, 0.3, 0.3, 0.3, 0, 0, 0)
    view = struct.pack(">QQd", 1024, 1024, n / 1024.0) + bytes((180, 120, 60)) * 1024 + bytes((180, 120, 60))
    count = int(n / step)
    grid = struct.pack(">Q", count) + b"".join(struct.pack("<dqII", i * step, i, int(i + 1 < count), 0) for i in range(count))
    cues = struct.pack(">Q", 8)
    for i in range(8):
        name = b"Cue %d" % (i + 1)
        cues += bytes([len(name)]) + name + struct.pack(">d", (32 + 16 * i) * step) + bytes((255, 30 * i, 200, 255 - 30 * i))
    cues += struct.pack(">dBd", 0.0, 0, 0.0)
    return packed(track), packed(view), packed(struct.pack(">ddB", float(RATE), float(n), 1) + grid * 2 + b"\0"), packed(cues)


c = sqlite3.connect(sys.argv[1])
c.execute("PRAGMA journal_mode=DELETE")
cur = c.execute("SELECT * FROM Track WHERE isAnalyzed=1 LIMIT 1")
names = [d[0] for d in cur.description]
pattern = dict(zip(names, cur.fetchone()))
loops = c.execute("SELECT loops FROM PerformanceData WHERE trackId=?", (pattern["id"],)).fetchone()[0]
c.execute("DELETE FROM Track WHERE filename LIKE 'gig-%'")
at = c.execute("SELECT max(id) FROM Track").fetchone()[0]
for n, song in SONGS.items():
    for copy in "ab":
        at += 1
        name = "gig-%d%s.wav" % (n, copy)
        row = dict(pattern, id=at, path="../music/" + name, filename=name, title=name, bpm=song[0], bpmAnalyzed=float(song[0]), length=SECONDS, bitrate=1411,
                   fileBytes=RATE * SECONDS * 4 + 44, originTrackId=at, key=n, isPlayed=0, timeLastPlayed=None)
        c.execute("INSERT INTO Track(%s) VALUES(%s)" % (",".join(names), ",".join("?" * len(names))), [row[k] for k in names])
        c.execute("INSERT OR IGNORE INTO PerformanceData(trackId) VALUES(?)", (at,))
        c.execute("UPDATE PerformanceData SET trackData=?,overviewWaveFormData=?,beatData=?,quickCues=?,loops=? WHERE trackId=?", (*blobs(song[0]), loops, at))
c.commit()
print(c.execute("SELECT id,filename,bpmAnalyzed,isAnalyzed FROM Track").fetchall())
