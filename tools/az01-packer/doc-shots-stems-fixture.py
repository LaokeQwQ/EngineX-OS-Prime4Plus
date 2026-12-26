#!/usr/bin/env python3
"""Documentation only: a USB stick with an Engine library and Stems files made by EngineX, by the deck and by Engine DJ Desktop.

doc-shots.sh runs it in the sandbox (DOC_SHOT_STEMS_FIXTURE=1) before stream-sync starts, so the Web Console's Stems Manager
lists these rows. Usage: doc-shots-stems-fixture.py <sandbox root> [<drive name> <songs folder of clip_service.py>]. The tracks are made
up; the Stems files hold a few bytes. With a songs folder (clip-console.sh) the drive holds those songs in a whole Engine library
(pkg/enginedb/schema.sql), nine of them with Stems.
"""
import glob
import json
import os
import sqlite3
import sys
import time

LIB_UUID = "0a1b2c3d-4e5f-4a6b-8c7d-9e0f1a2b3c4d"
DESKTOP_UUID = "f0e1d2c3-b4a5-4968-8786-a5b4c3d2e1f0"
# id, file, title, artist, who made the Stems ("htdemucs", "hpss", "stock", "desktop"), hours ago
TRACKS = [
    (1, "Night Drive.flac", "Night Drive", "Aurora Lane", "htdemucs", 2),
    (2, "Glass Rooms.flac", "Glass Rooms", "Tide Pool", "htdemucs", 5),
    (3, "Low Orbit.mp3", "Low Orbit", "Kestrel", "stock", 26),
    (4, "Paper Planes.wav", "Paper Planes", "Moss & Ember", "desktop", 50),
    (5, "Slow Burn.flac", "Slow Burn", "Aurora Lane", "stock", 74),
    (6, "Harbor Lights.mp3", "Harbor Lights", "Tide Pool", "hpss", 100),
]


def our_songs(folder):
    makers = ["htdemucs", "htdemucs", "stock", "htdemucs", None, "desktop", "stock", None, "htdemucs", None, "hpss", None, "htdemucs"]
    rows = []
    for i, name in enumerate(sorted(glob.glob(folder + "/songs/*.json"))):
        with open(name, encoding="utf-8") as f:
            m = json.load(f)
        rows.append((i + 1, "%s - %s.mp3" % (m["artist"], m["title"]), m["title"], m["artist"], makers[i] if i < len(makers) else None, 2 + 9 * i))
    return rows


def main(root, drive="DJ-STICK", songs=None):
    lib = os.path.join(root, "media", drive, "Engine Library")
    stems_dir = os.path.join(lib, "Stems")
    os.makedirs(os.path.join(lib, "Database2"), exist_ok=True)
    os.makedirs(stems_dir, exist_ok=True)
    db = sqlite3.connect(os.path.join(lib, "Database2", "m.db"))
    if songs:
        with open(os.path.join(os.path.dirname(os.path.abspath(__file__)), "../../pkg/enginedb/schema.sql"), encoding="utf-8") as f:
            db.executescript(f.read())
        db.execute("INSERT INTO Information VALUES(1, ?, 3, 0, 3, 1, 0)", (LIB_UUID,))
    else:
        db.execute("CREATE TABLE Information (id INTEGER PRIMARY KEY, uuid TEXT)")
        db.execute("CREATE TABLE Track (id INTEGER PRIMARY KEY, path TEXT, filename TEXT, title TEXT, artist TEXT, album TEXT, "
                   "originTrackId INTEGER, originDatabaseUuid TEXT)")
        db.execute("INSERT INTO Information(id, uuid) VALUES(1, ?)", (LIB_UUID,))
    now = int(time.time())
    receipts = []
    for tid, fname, title, artist, who, hours in our_songs(songs) if songs else TRACKS:
        origin_id, origin_uuid = (88, DESKTOP_UUID) if who == "desktop" else (tid, LIB_UUID)
        db.execute("INSERT INTO Track(id,path,filename,title,artist,album,originTrackId,originDatabaseUuid) VALUES(?,?,?,?,?,?,?,?)",
                   (tid, "../Music/" + fname, fname, title, artist, "", origin_id, origin_uuid))
        if not who:
            continue
        path = os.path.join(stems_dir, "%d %s.stems" % (origin_id, origin_uuid))
        with open(path, "wb") as f:
            f.write(b"stems" * 2000)
            if songs:
                f.truncate(31_000_000 + 1_370_000 * (tid * 7 % 11))  # the size of a real one; the rest of the file is a hole
        mtime = now - hours * 3600
        os.utime(path, (mtime, mtime))
        if who == "htdemucs":
            receipts.append({"engine": "htdemucs", "backend": "htdemucs", "model": "htdemucs", "target": "lan", "host": "studio-pc",
                             "startedAt": mtime - 40, "completedAt": mtime})
        elif who == "hpss":
            receipts.append({"engine": "hpss", "backend": "local-stft", "model": "local-stft", "target": "local", "host": "deck",
                             "startedAt": mtime - 90, "completedAt": mtime})
    db.commit()
    db.close()
    state = os.path.join(root, "data", "enginex", "state")
    os.makedirs(state, exist_ok=True)
    with open(os.path.join(state, "stems-render-history.json"), "w", encoding="utf-8") as f:
        json.dump(receipts, f)


if __name__ == "__main__":
    main(*sys.argv[1:])
