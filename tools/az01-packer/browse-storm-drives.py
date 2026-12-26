#!/usr/bin/env python3
"""Sandbox only (browse-storm.sh), never shipped: fills the three drives of the storm.

    python3 -I browse-storm-drives.py <Demo library m.db> <directory with BIG, RB and SMALL> <tools/shadow-twin> [soak]

BIG    an Engine library as a working DJ has it: 3000 tracks (the first 24 have a file), playlist folders four levels deep, 90 lists
RB     a rekordbox drive (export.pdb, ANLZ files): 8 tracks with files, 400 more rows
SMALL  6 tracks, two lists and an empty folder
With "soak" (an evening, STORM_SOAK) BIG has 10,000 tracks with covers, 64 lists of 50 to 2,000 tracks in folders three deep and one of
10,000, each with its number of tracks in its name (" #150"), all numbers different; RB has 1,500 rows, SMALL three lists named so.
Nothing here is licensed audio: every file is a tone made on the spot."""
import os
import shutil
import sqlite3
import subprocess
import sys
import uuid
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path


def library(demo, out, tracks, files, seed, covers=0, analysed=200):
    """An Engine library under out with `tracks` rows, the first `files` of them with a file. Returns (database, track ids)."""
    music, folder = out / "Music", out / "Engine Library/Database2"
    music.mkdir(parents=True)
    folder.mkdir(parents=True)
    shutil.copyfile(demo, folder / "m.db")
    os.chmod(folder / "m.db", 0o644)
    def tone(n):
        subprocess.run(["ffmpeg", "-v", "error", "-y", "-f", "lavfi", "-i", "sine=frequency=%d:duration=40" % (200 + 40 * n + seed), "-ac", "2",
                        "-c:a", "libmp3lame", "-b:a", "128k", str(music / ("t%05d.mp3" % n))], check=True)

    with ThreadPoolExecutor(3) as pool:  # the build host is shared
        list(pool.map(tone, range(files)))
    db = sqlite3.connect(folder / "m.db")
    names = [r[1] for r in db.execute("PRAGMA table_info(PerformanceData)") if r[1] != "trackId"]
    perf = db.execute("SELECT %s FROM PerformanceData WHERE length(overviewWaveFormData) > 100 LIMIT 1" % ",".join(names)).fetchone()
    for table in ("PlaylistEntity", "Playlist", "PerformanceData", "Track", "AlbumArt", "Pack", "sqlite_sequence"):
        db.execute("DELETE FROM " + table)
    db.execute("UPDATE Information SET uuid = ?", (str(uuid.UUID(int=0x5700 + seed)),))
    pictures = [None]
    for n in range(covers):
        jpg = (out.parent / ("cover%d.jpg" % (n % 40))).read_bytes()
        pictures.append(db.execute("INSERT INTO AlbumArt(hash, albumArt) VALUES(?, ?)", ("soak%05d" % n, jpg + b"%05d" % n)).lastrowid)
    ids = []
    artists = ["Ada", "Bruno", "Çelik", "Dvořák", "Émile", "Fumi", "Guo", "Hana", "Ívar", "Jun"]
    genres = ["House", "Techno", "Drum & Bass", "Garage", "Ambient", "Disco"]
    for n in range(tracks):
        name = "t%05d.mp3" % n
        row = {"playOrder": n + 1, "length": 40, "bpm": 90 + n % 90, "bpmAnalyzed": 90.0 + n % 90, "year": 1980 + n % 46, "path": "../Music/" + name, "filename": name,
               "bitrate": 128, "fileBytes": 640000, "title": "%s %05d %s" % (out.name.title(), n, "Extended Mix" if n % 3 else "with a title much longer than any row is wide"),
               "artist": "%s %d" % (artists[n % 10], n % 37), "album": "Album %d" % (n % 211), "genre": genres[n % 6], "key": n % 24, "rating": 20 * (n % 6), "isPlayed": 0, "fileType": "mp3",
               "isAnalyzed": 1, "isAvailable": 1, "isMetadataOfPackedTrackChanged": 0, "isPerfomanceDataOfPackedTrackChanged": 0, "isMetadataImported": 1,
               "dateAdded": 1700000000 + n * 977, "isBeatGridLocked": 0, "streamingFlags": 0, "explicitLyrics": 0}
        if covers:
            row["albumArtId"] = pictures[1 + n % 211 % covers]
        i = db.execute("INSERT INTO Track(%s) VALUES(%s)" % (",".join(row), ",".join("?" * len(row))), list(row.values())).lastrowid
        ids.append(i)
        if n < analysed:
            db.execute("INSERT OR IGNORE INTO PerformanceData(trackId) VALUES(?)", (i,))
            db.execute("UPDATE PerformanceData SET %s WHERE trackId = ?" % ",".join(k + " = ?" for k in names), (*perf, i))
    return db, ids


def playlist(db, title, parent, tracks=()):
    own, = db.execute("SELECT uuid FROM Information").fetchone()
    i = db.execute("INSERT INTO Playlist(title, parentListId, isPersisted, nextListId, lastEditTime, isExplicitlyExported) VALUES(?, ?, 1, 0, 1700000000, 1)", (title, parent)).lastrowid
    after = 0
    for t in reversed(list(tracks)):
        after = db.execute("INSERT INTO PlaylistEntity(listId, trackId, databaseUuid, nextEntityId, membershipReference) VALUES(?, ?, ?, ?, 0)", (i, t, own, after)).lastrowid
    return i


def big(demo, out):
    db, ids = library(demo, out, 3000, 24, 1)
    for a in range(6):
        top = playlist(db, "Folder %d" % (a + 1), 0, ids[a * 20:a * 20 + 30])
        for b in range(4):
            mid = playlist(db, "Set %d-%d" % (a + 1, b + 1), top, ids[b * 6:b * 6 + 12])
            if b < 2:
                low = playlist(db, "Night %d-%d" % (a + 1, b + 1), mid, ids[a:a + 40])
                playlist(db, "Hour %d-%d" % (a + 1, b + 1), low, ids[a * 100:a * 100 + 200])
    for n in range(18):
        playlist(db, "List %02d" % (n + 1), 0, ids[n * 2:n * 2 + (600 if n == 0 else 25)])
    db.commit()
    db.execute("PRAGMA journal_mode = DELETE")
    db.close()


def soak(demo, out):
    subprocess.run(["ffmpeg", "-v", "error", "-y", "-f", "lavfi", "-i", "testsrc2=size=300x300:rate=1:duration=40", "-q:v", "5", "-start_number", "0",
                    str(out.parent / "cover%d.jpg")], check=True)
    db, ids = library(demo, out, 10000, 24, 1, covers=211, analysed=2000)
    lists = 0

    def leaf(parent, name, size):  # begins with a track that has a file, so that it can be loaded
        nonlocal lists
        lists += 1
        own = [ids[lists % 24]] + [t for t in ids[lists * 97 % 7000:] + ids if t != ids[lists % 24]]
        playlist(db, "%s #%d" % (name, size), parent, own[:size])

    for a in range(6):
        top = playlist(db, "Crate %d" % (a + 1), 0, ids[a * 20:a * 20 + 30 + a])
        for b in range(3):
            mid = playlist(db, "Set %d-%d" % (a + 1, b + 1), top, ids[a * 40 + b * 6:a * 40 + b * 6 + 12 + 6 * a + b])
            for c in range(3):
                leaf(mid, "Hour %d-%d-%d" % (a + 1, b + 1, c + 1), 50 + 7 * (a * 9 + b * 3 + c))
    for n, size in enumerate((500, 600, 700, 800, 900, 1000, 1200, 1500, 2000, 10000)):
        leaf(0, "Main %02d" % (n + 1), size)
    db.commit()
    db.execute("PRAGMA journal_mode = DELETE")
    db.close()
    for p in out.parent.glob("cover*.jpg"):
        p.unlink()


def small(demo, out, counted=False):
    db, ids = library(demo, out, 6, 6, 900)
    playlist(db, "Openers" + " #4" * counted, 0, ids[:4])
    playlist(db, "Closers" + (" #3" if counted else ""), 0, ids[3 if counted else 2:])
    if counted:
        playlist(db, "All #6", 0, ids)
    playlist(db, "Empty", 0)
    db.commit()
    db.execute("PRAGMA journal_mode = DELETE")
    db.close()


def rekordbox(out, twin, rows=400):
    sys.path.insert(0, twin)
    import rb_stick
    specs = [rb_stick.Spec("rb-%d" % n, "mp3", bpm=118 + n, seconds=40, title="Rekordbox %d" % n) for n in range(8)]
    rb_stick.write_stick(out, specs)
    (out / "PIONEER/rekordbox/export.pdb").write_bytes(rb_stick.device_library(specs + rb_stick.more_rows(specs, rows)))


root = Path(sys.argv[2])
evening = sys.argv[4:] == ["soak"]
(soak if evening else big)(sys.argv[1], root / "BIG")
small(sys.argv[1], root / "SMALL", evening)
rekordbox(root / "RB", sys.argv[3], 1492 if evening else 400)
