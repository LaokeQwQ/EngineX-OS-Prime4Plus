"""Sandbox only (ui-monkey.sh): the drives of the soak arms. RB-C is a rekordbox stick (rb_stick.py), USB-A an Engine drive with the same
audio under other names. Tracks last one to six and a half minutes, as on a DJ's stick: the length decides how much memory a load asks for.
  python3 ui_soak_drives.py <demo m.db> <new folder> [tracks per drive]
"""
import importlib.util
import os
import shutil
import sqlite3
import sys
import uuid
from dataclasses import replace
from pathlib import Path

import numpy as np


def main(demo: str, out: str, count: str = "30") -> None:
    root, n = Path(out), int(count)
    maker = Path(__file__).resolve().parents[1] / "shadow-twin/rb_stick.py"
    spec = importlib.util.spec_from_file_location("rb_stick", maker)
    rb = importlib.util.module_from_spec(spec)
    sys.modules["rb_stick"] = rb
    spec.loader.exec_module(rb)
    slow = rb.band_peaks

    def band_peaks(pcm, per_second):  # the same figures; an FFT of a length without large prime factors takes a tenth of the time
        n, m = len(pcm), len(pcm)
        while True:
            k = m
            for f in (2, 3, 5):
                while k % f == 0:
                    k //= f
            if k == 1:
                break
            m += 1
        return slow(np.pad(pcm, (0, m - n)), per_second)[: int(np.ceil(n / rb.RATE * per_second))]
    rb.band_peaks = band_peaks
    # Six recordings under n names: Engine and the hook know a track by its path, and making the audio is the slow part.
    lengths = (62, 85, 133, 206, 279, 352)
    base = [rb.Spec(f"rb-c-{k:02d}", "mp3", bpm=118 + 3 * k, seconds=lengths[k]) for k in range(min(n, len(lengths)))]
    stick = root / "RB-C"
    rb.write_stick(stick, base)
    specs = list(base)
    for k in range(len(base), n):
        of = base[k % len(base)]
        s = replace(of, id=k + 1, name=f"rb-c-{k:02d}", rel=f"{of.folder}/rb-c-{k:02d}.mp3")
        s.anlz_path = f"/PIONEER/USBANLZ/P{s.id:03X}/{0x1000 + s.id:08X}/ANLZ0000.DAT"
        os.link(stick / of.rel, stick / s.rel)
        shutil.copytree((stick / of.anlz_path.lstrip("/")).parent, (stick / s.anlz_path.lstrip("/")).parent)
        specs.append(s)
    (stick / "PIONEER/rekordbox/export.pdb").write_bytes(rb.device_library(specs))

    engine_drive(demo, stick, root / "USB-A", specs)


def engine_drive(demo: str, stick: Path, drive: Path, specs: list) -> None:
    db_path = drive / "Engine Library/Database2/m.db"
    db_path.parent.mkdir(parents=True)
    (drive / "Music").mkdir()
    shutil.copyfile(demo, db_path)
    db = sqlite3.connect(db_path)
    mine = str(uuid.uuid5(uuid.NAMESPACE_URL, drive.name))
    for table in ("PlaylistEntity", "Playlist", "PerformanceData", "PreparelistEntity", "Track"):
        db.execute(f"DELETE FROM {table}")
    db.execute("UPDATE Information SET uuid=?", (mine,))
    first, = db.execute("SELECT ifnull(max(CAST(seq AS INTEGER)), 0) + 1 FROM sqlite_sequence").fetchone()  # the library refuses an id it has seen
    folder = db.execute("INSERT INTO Playlist(title, parentListId, isPersisted, nextListId, lastEditTime, isExplicitlyExported) VALUES('Soak', 0, 1, 0, 1700000000, 1)").lastrowid
    for k, s in enumerate(specs):
        name = f"usb-a-{k:02d}.mp3"
        os.link(stick / s.rel, drive / "Music" / name)
        db.execute("INSERT INTO Track(id,length,bpm,bpmAnalyzed,path,filename,title,artist,genre,fileType,isAnalyzed,isAvailable,originDatabaseUuid,originTrackId) "
                   "VALUES(?,?,?,?,?,?,?,?,?,'mp3',0,1,?,?)", (first + k, s.seconds, int(s.bpm), s.bpm, f"../Music/{name}", name, f"usb-a-{k:02d}", f"Artist {k % 7}", "House", mine, first + k))
        db.execute("INSERT INTO PlaylistEntity(id,listId,trackId,databaseUuid,nextEntityId,membershipReference) VALUES(?,?,?,?,?,0)",
                   (first + k, folder, first + k, mine, first + k + 1 if k + 1 < len(specs) else 0))
    db.commit()
    db.execute("VACUUM")
    db.close()


if __name__ == "__main__":
    main(*sys.argv[1:])
