#!/usr/bin/env python3
"""Documentation only: a USB stick with an Engine library and Stems files made by EngineX, by the deck and by Engine DJ Desktop.

doc-shots.sh runs it in the sandbox (DOC_SHOT_STEMS_FIXTURE=1) before stream-sync starts, so the Web Console's Stems Manager
lists these rows. Usage: doc-shots-stems-fixture.py <sandbox root>. The tracks are made up; the Stems files hold a few bytes.
"""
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


def main(root):
    lib = os.path.join(root, "media", "DJ-STICK", "Engine Library")
    stems_dir = os.path.join(lib, "Stems")
    os.makedirs(os.path.join(lib, "Database2"), exist_ok=True)
    os.makedirs(stems_dir, exist_ok=True)
    db = sqlite3.connect(os.path.join(lib, "Database2", "m.db"))
    db.execute("CREATE TABLE Information (id INTEGER PRIMARY KEY, uuid TEXT)")
    db.execute("CREATE TABLE Track (id INTEGER PRIMARY KEY, path TEXT, filename TEXT, title TEXT, artist TEXT, album TEXT, "
               "originTrackId INTEGER, originDatabaseUuid TEXT)")
    db.execute("INSERT INTO Information(id, uuid) VALUES(1, ?)", (LIB_UUID,))
    now = int(time.time())
    receipts = []
    for tid, fname, title, artist, who, hours in TRACKS:
        origin_id, origin_uuid = (88, DESKTOP_UUID) if who == "desktop" else (tid, LIB_UUID)
        db.execute("INSERT INTO Track VALUES(?,?,?,?,?,?,?,?)",
                   (tid, "../Music/" + fname, fname, title, artist, "", origin_id, origin_uuid))
        path = os.path.join(stems_dir, "%d %s.stems" % (origin_id, origin_uuid))
        with open(path, "wb") as f:
            f.write(b"stems" * 2000)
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
    main(sys.argv[1])
