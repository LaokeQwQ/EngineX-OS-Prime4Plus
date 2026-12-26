#!/usr/bin/env python3
"""Sandbox only (preview-sound-sandbox.sh), never shipped: the DJ's stick for the "tap to sound" check.

Writes <dir>/Engine Library/Database2/m.db (made from the Demo library of the stock image, so the schema and the performance data of the
analysed rows are Engine's own) and <dir>/Music/*: one test tone per track, so the sound card's trace tells which track is heard. (No raw .aac:
Engine 5.4.0 takes such a file neither for a preview nor on a deck.)
Arguments: the Demo library's m.db, the directory to fill.
"""
import array
import math
import os
import shutil
import sqlite3
import subprocess
import sys
import uuid
import wave

demo, out = sys.argv[1], sys.argv[2]
RATE = 44100
# title, its tone in Hz, kind, seconds, analysed by Engine before
TRACKS = [
    ("Wav One", 500, "wav", 60, True), ("Wav Two", 700, "wav", 60, True), ("Wav Three", 900, "wav", 60, False), ("Mp3 One", 1100, "mp3", 240, True),
    ("Mp3 Two", 1300, "mp3", 240, False), ("Flac Big", 1500, "flac", 240, True), ("Flac New", 1700, "flac", 240, False), ("M4a One", 1900, "m4a", 240, True),
    ("M4a New", 2100, "m4a", 240, False), ("Missing", 2300, "", 60, True), ("Deck Song", 2500, "wav", 240, True), ("Aif One", 2900, "aif", 60, True),
    ("Ogg One", 3100, "ogg", 240, True), ("Wav Last", 2700, "wav", 60, True),
]
CODEC = {"mp3": ["-c:a", "libmp3lame", "-b:a", "320k"], "m4a": ["-c:a", "aac", "-b:a", "256k"], "ogg": ["-c:a", "libvorbis"],
         "aif": ["-c:a", "pcm_s16be", "-f", "aiff"],
         # high resolution with a noise floor: about 40 MB, as a real 24-bit file, which does not shrink like a pure tone
         "flac": ["-af", "aresample=96000,aeval=val(0)+0.002*(random(0)-0.5)|val(1)+0.002*(random(1)-0.5)", "-ar", "96000", "-sample_fmt", "s32", "-c:a", "flac"]}


def tone(path, hz, seconds):
    one = array.array("h")
    for i in range(RATE):  # whole Hz: one second repeats without a step
        v = int(12000 * math.sin(2 * math.pi * hz * i / RATE))
        one.append(v)
        one.append(v)
    with wave.open(path, "wb") as w:
        w.setnchannels(2)
        w.setsampwidth(2)
        w.setframerate(RATE)
        for _ in range(seconds):
            w.writeframes(one.tobytes())


def main():
    music, db = out + "/Music", out + "/Engine Library/Database2/m.db"
    os.makedirs(music, exist_ok=True)
    os.makedirs(os.path.dirname(db), exist_ok=True)
    shutil.copyfile(demo, db)
    jobs = []
    for title, hz, kind, seconds, _ in TRACKS:
        if not kind:
            continue
        base = music + "/" + title.replace(" ", "-").lower()
        tone(base + ".wav", hz, seconds)
        if kind != "wav":
            jobs.append((base, subprocess.Popen(["ffmpeg", "-v", "error", "-y", "-i", base + ".wav", *CODEC[kind], base + "." + kind])))
    for base, job in jobs:
        if job.wait():
            raise SystemExit("ffmpeg failed on " + base)
        os.unlink(base + ".wav")
    c = sqlite3.connect(db)
    names = [r[1] for r in c.execute("PRAGMA table_info(PerformanceData)") if r[1] != "trackId"]
    perf = c.execute("SELECT %s FROM PerformanceData WHERE length(overviewWaveFormData) > 100 LIMIT 1" % ",".join(names)).fetchone()
    for table in ("PlaylistEntity", "Playlist", "PerformanceData", "Track", "AlbumArt", "Pack", "sqlite_sequence"):
        c.execute("DELETE FROM " + table)
    own = str(uuid.uuid4())
    c.execute("UPDATE Information SET uuid = ?", (own,))
    ids = []
    for n, (title, hz, kind, seconds, analysed) in enumerate(TRACKS, 1):
        name = title.replace(" ", "-").lower() + "." + (kind or "wav")
        size = os.path.getsize(music + "/" + name) if kind else 10000000
        row = {"playOrder": n, "length": seconds, "bpm": 120, "bpmAnalyzed": 120.0 if analysed else None, "year": 0, "path": "../Music/" + name, "filename": name,
               "bitrate": 1411, "fileBytes": size, "title": title, "artist": "Tone %d" % hz, "key": 1, "rating": 0, "isPlayed": 0, "fileType": kind or "wav",
               "isAnalyzed": int(analysed), "isAvailable": 1, "isMetadataOfPackedTrackChanged": 0, "isPerfomanceDataOfPackedTrackChanged": 0, "isMetadataImported": 1, "dateAdded": 1790000000,
               "isBeatGridLocked": 0, "streamingFlags": 0, "explicitLyrics": 0}
        i = c.execute("INSERT INTO Track(%s) VALUES(%s)" % (",".join(row), ",".join("?" * len(row))), list(row.values())).lastrowid
        ids.append(i)
        if analysed:
            c.execute("INSERT OR IGNORE INTO PerformanceData(trackId) VALUES(?)", (i,))
            c.execute("UPDATE PerformanceData SET %s WHERE trackId = ?" % ",".join(k + " = ?" for k in names), (*perf, i))
    playlist = c.execute("INSERT INTO Playlist(title, parentListId, isPersisted, nextListId, lastEditTime, isExplicitlyExported) "
                         "VALUES('Tones', 0, 1, 0, datetime('now'), 1)").lastrowid
    after = 0
    for i in reversed(ids):
        after = c.execute("INSERT INTO PlaylistEntity(listId, trackId, databaseUuid, nextEntityId, membershipReference) VALUES(?, ?, ?, ?, 0)", (playlist, i, own, after)).lastrowid
    c.commit()
    c.execute("PRAGMA journal_mode = DELETE")
    c.close()


if __name__ == "__main__":
    main()
